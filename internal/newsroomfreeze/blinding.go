package newsroomfreeze

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

func computeBlindItemID(salt []byte, armID, editionID, itemKey string) string {
	mac := hmac.New(sha256.New, salt)
	mac.Write([]byte(armID))
	mac.Write([]byte{0})
	mac.Write([]byte(editionID))
	mac.Write([]byte{0})
	mac.Write([]byte(itemKey))
	return "blind-" + hex.EncodeToString(mac.Sum(nil)[:12])
}

func isValidBlindItemID(id string) bool {
	if !strings.HasPrefix(id, "blind-") {
		return false
	}
	return isValidHexSHA(strings.TrimPrefix(id, "blind-"), 24)
}

// BuildBlindPacket verifies manifest against canonicalIntake, builds a
// labeler-safe BlindPacket stripped of arm, placement, score, story_id, model,
// desk, and trajectory metadata, binds the pre-frozen rubric, produces a
// separate sealed UnblindKey, and produces an external BlindCustodyCommitment
// pinning KeySHA256 and PacketSHA256 before labeling begins.
func BuildBlindPacket(manifest Manifest, canonicalIntake []byte, arms []ArmEditionOutput, saltHex string) (BlindPacket, UnblindKey, BlindCustodyCommitment, error) {
	if err := VerifyManifest(manifest, canonicalIntake); err != nil {
		return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("verify manifest for blind packet: %w", err)
	}
	saltHex = strings.ToLower(strings.TrimSpace(saltHex))
	if len(saltHex) < 32 {
		return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("blind salt must be at least 32 hex characters (16 bytes)")
	}
	salt, err := hex.DecodeString(saltHex)
	if err != nil {
		return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("invalid hex salt: %w", err)
	}
	if len(arms) == 0 {
		return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("at least one arm edition output is required")
	}

	seenArmEd := map[string]bool{}
	seenBlindID := map[string]bool{}
	var items []BlindItem
	var keyEntries []UnblindKeyEntry

	for _, arm := range arms {
		armID := strings.TrimSpace(arm.ArmID)
		edID := strings.TrimSpace(arm.EditionID)
		if armID == "" || edID == "" {
			return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("arm_id and edition_id are required")
		}
		aeKey := armID + "\x00" + edID
		if seenArmEd[aeKey] {
			return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("duplicate arm/edition output (%s, %s)", armID, edID)
		}
		seenArmEd[aeKey] = true

		_, visibleDigests, edClock, err := manifestVisibleCaptureDigestsAt(manifest, edID)
		if err != nil {
			return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, err
		}
		seenItemKey := map[string]bool{}
		seenStoryID := map[string]bool{}
		seenRank := map[int]bool{}
		for _, it := range arm.Items {
			itemKey := strings.TrimSpace(it.ItemKey)
			if itemKey == "" || seenItemKey[itemKey] {
				return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("arm %q edition %q: empty or duplicate item_key %q", armID, edID, it.ItemKey)
			}
			seenItemKey[itemKey] = true
			storyID := strings.TrimSpace(it.StoryID)
			if storyID == "" {
				storyID = itemKey
			}
			if seenStoryID[storyID] {
				return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("arm %q edition %q: duplicate story_id %q within the same edition", armID, edID, storyID)
			}
			seenStoryID[storyID] = true
			if it.PlacementRank <= 0 || seenRank[it.PlacementRank] {
				return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("arm %q edition %q item %q: placement_rank must be positive and unique", armID, edID, itemKey)
			}
			seenRank[it.PlacementRank] = true
			if strings.TrimSpace(it.Title) == "" || strings.TrimSpace(it.Body) == "" || strings.TrimSpace(it.PrimarySection) == "" {
				return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("arm %q edition %q item %q: title, body, and primary_section are required", armID, edID, itemKey)
			}
			for _, cid := range it.CitedCaptures {
				if !visibleDigests[captureVisibilityDigest(manifest.Scope, cid)] {
					return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("arm %q edition %q item %q: cited capture %q is not visible at edition cutoff %s", armID, edID, itemKey, cid, edClock)
				}
			}

			bid := computeBlindItemID(salt, armID, edID, itemKey)
			if seenBlindID[bid] {
				return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("blind item id collision %q", bid)
			}
			seenBlindID[bid] = true

			cited := append([]string{}, it.CitedCaptures...)
			items = append(items, BlindItem{
				BlindItemID:   bid,
				EditionID:     edID,
				EditionClock:  edClock,
				Title:         it.Title,
				Body:          it.Body,
				CitedCaptures: cited,
			})
			keyEntries = append(keyEntries, UnblindKeyEntry{
				BlindItemID:    bid,
				ArmID:          armID,
				EditionID:      edID,
				ItemKey:        itemKey,
				StoryID:        storyID,
				PlacementRank:  it.PlacementRank,
				IsLead:         it.IsLead,
				PrimarySection: strings.ToLower(strings.TrimSpace(it.PrimarySection)),
			})
		}
	}

	if len(items) == 0 {
		return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("arm outputs contain zero items")
	}

	// Deterministic salted ordering by blind_item_id breaks arm and placement order.
	sort.Slice(items, func(i, j int) bool { return items[i].BlindItemID < items[j].BlindItemID })
	sort.Slice(keyEntries, func(i, j int) bool { return keyEntries[i].BlindItemID < keyEntries[j].BlindItemID })

	packet := BlindPacket{
		Schema:         BlindPacketSchema,
		Scope:          manifest.Scope,
		ManifestSHA256: manifest.ManifestSHA256,
		Rubric:         manifest.Rubric,
		RubricSHA256:   manifest.RubricSHA256,
		Items:          items,
	}
	pRaw, err := json.Marshal(packet)
	if err != nil {
		return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("marshal blind packet: %w", err)
	}
	packet.PacketSHA256 = sha256Hex(pRaw)

	key := UnblindKey{
		Schema:         UnblindKeySchema,
		Scope:          manifest.Scope,
		ManifestSHA256: manifest.ManifestSHA256,
		PacketSHA256:   packet.PacketSHA256,
		SaltSHA256:     sha256Hex(salt),
		Entries:        keyEntries,
	}
	kRaw, err := json.Marshal(key)
	if err != nil {
		return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("marshal unblind key: %w", err)
	}
	key.KeySHA256 = sha256Hex(kRaw)

	commitment := BlindCustodyCommitment{
		Schema:         BlindCommitmentSchema,
		Scope:          manifest.Scope,
		ManifestSHA256: manifest.ManifestSHA256,
		RubricSHA256:   manifest.RubricSHA256,
		PacketSHA256:   packet.PacketSHA256,
		KeySHA256:      key.KeySHA256,
		ItemCount:      len(packet.Items),
	}
	cRaw, err := json.Marshal(commitment)
	if err != nil {
		return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, fmt.Errorf("marshal blind commitment: %w", err)
	}
	commitment.CommitmentSHA256 = sha256Hex(cRaw)

	if err := verifyBlindPacketAgainstVerifiedManifest(manifest, packet, key); err != nil {
		return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, err
	}
	if err := VerifyBlindCustodyCommitment(commitment, manifest, packet, key); err != nil {
		return BlindPacket{}, UnblindKey{}, BlindCustodyCommitment{}, err
	}
	return packet, key, commitment, nil
}

// VerifyBlindPacketIsolation checks packet/key digests, rubric digest, exact
// blind_item_id format, strict blind-ID sorting, packet-to-key EditionID
// binding, and per-(arm, edition) uniqueness of item_key, story_id, and
// placement_rank. Raw-JSON unknown-field rejection is enforced at the
// ParseBlindPacketJSON / ParseUnblindKeyJSON / ParseBlindLabelsJSON boundary.
func VerifyBlindPacketIsolation(packet BlindPacket, key UnblindKey) error {
	if packet.Schema != BlindPacketSchema {
		return fmt.Errorf("blind packet schema = %q, want %q", packet.Schema, BlindPacketSchema)
	}
	if key.Schema != UnblindKeySchema {
		return fmt.Errorf("unblind key schema = %q, want %q", key.Schema, UnblindKeySchema)
	}
	if _, err := validateScope(packet.Scope); err != nil {
		return err
	}
	if !isValidHexSHA(packet.ManifestSHA256, 64) || !isValidHexSHA(packet.PacketSHA256, 64) || !isValidHexSHA(key.KeySHA256, 64) || !isValidHexSHA(packet.RubricSHA256, 64) || !isValidHexSHA(key.SaltSHA256, 64) {
		return fmt.Errorf("missing or malformed manifest/packet/key/rubric/salt digest")
	}
	unsignedP := packet
	unsignedP.PacketSHA256 = ""
	pRaw, err := json.Marshal(unsignedP)
	if err != nil {
		return err
	}
	if sha256Hex(pRaw) != packet.PacketSHA256 {
		return fmt.Errorf("blind packet digest mismatch")
	}
	rRaw, err := json.Marshal(packet.Rubric)
	if err != nil {
		return err
	}
	if sha256Hex(rRaw) != packet.RubricSHA256 {
		return fmt.Errorf("blind packet rubric digest mismatch")
	}
	unsignedK := key
	unsignedK.KeySHA256 = ""
	kRaw, err := json.Marshal(unsignedK)
	if err != nil {
		return err
	}
	if sha256Hex(kRaw) != key.KeySHA256 {
		return fmt.Errorf("unblind key digest mismatch")
	}
	if key.PacketSHA256 != packet.PacketSHA256 || key.ManifestSHA256 != packet.ManifestSHA256 || key.Scope != packet.Scope {
		return fmt.Errorf("unblind key does not match blind packet")
	}
	if len(packet.Items) == 0 || len(packet.Items) != len(key.Entries) {
		return fmt.Errorf("blind packet items (%d) != unblind key entries (%d)", len(packet.Items), len(key.Entries))
	}

	seenKeyRank := map[string]bool{}
	seenKeyItem := map[string]bool{}
	seenKeyStory := map[string]bool{}
	for i := range packet.Items {
		it := packet.Items[i]
		bid := it.BlindItemID
		if !isValidBlindItemID(bid) {
			return fmt.Errorf("invalid blind_item_id format %q", bid)
		}
		if i > 0 && bid <= packet.Items[i-1].BlindItemID {
			return fmt.Errorf("blind packet items are not strictly ordered by blind_item_id")
		}
		if strings.TrimSpace(it.EditionID) == "" || strings.TrimSpace(it.Title) == "" || strings.TrimSpace(it.Body) == "" {
			return fmt.Errorf("blind item %q has missing edition_id, title, or body", bid)
		}
		if _, err := parseStrictTime(it.EditionClock); err != nil {
			return fmt.Errorf("blind item %q edition_clock: %w", bid, err)
		}
		entry := key.Entries[i]
		if bid != entry.BlindItemID {
			return fmt.Errorf("blind packet / unblind key mismatch at index %d", i)
		}
		if it.EditionID != entry.EditionID {
			return fmt.Errorf("blind item %q edition_id %q != unblind key edition_id %q", bid, it.EditionID, entry.EditionID)
		}
		if strings.TrimSpace(entry.ArmID) == "" || strings.TrimSpace(entry.ItemKey) == "" || strings.TrimSpace(entry.StoryID) == "" || strings.TrimSpace(entry.EditionID) == "" {
			return fmt.Errorf("unblind key entry %q has missing identity fields", bid)
		}
		normSec := strings.ToLower(strings.TrimSpace(entry.PrimarySection))
		if normSec == "" || entry.PrimarySection != normSec {
			return fmt.Errorf("unblind key entry %q has invalid primary_section %q", bid, entry.PrimarySection)
		}
		if entry.PlacementRank <= 0 {
			return fmt.Errorf("unblind key entry %q has non-positive placement_rank", bid)
		}
		rk := fmt.Sprintf("%s\x00%s\x00%d", entry.ArmID, entry.EditionID, entry.PlacementRank)
		if seenKeyRank[rk] {
			return fmt.Errorf("unblind key has duplicate placement rank for arm %q edition %q", entry.ArmID, entry.EditionID)
		}
		seenKeyRank[rk] = true
		ik := entry.ArmID + "\x00" + entry.EditionID + "\x00" + entry.ItemKey
		if seenKeyItem[ik] {
			return fmt.Errorf("unblind key has duplicate item_key %q for arm %q edition %q", entry.ItemKey, entry.ArmID, entry.EditionID)
		}
		seenKeyItem[ik] = true
		sk := entry.ArmID + "\x00" + entry.EditionID + "\x00" + entry.StoryID
		if seenKeyStory[sk] {
			return fmt.Errorf("unblind key has duplicate story_id %q for arm %q edition %q", entry.StoryID, entry.ArmID, entry.EditionID)
		}
		seenKeyStory[sk] = true
	}
	return nil
}

func verifyBlindPacketShapeAndManifest(manifest Manifest, packet BlindPacket) error {
	if packet.Schema != BlindPacketSchema {
		return fmt.Errorf("blind packet schema = %q, want %q", packet.Schema, BlindPacketSchema)
	}
	if _, err := validateScope(packet.Scope); err != nil {
		return err
	}
	if !isValidHexSHA(packet.ManifestSHA256, 64) || !isValidHexSHA(packet.PacketSHA256, 64) || !isValidHexSHA(packet.RubricSHA256, 64) {
		return fmt.Errorf("missing or malformed manifest/packet/rubric digest")
	}
	unsignedP := packet
	unsignedP.PacketSHA256 = ""
	pRaw, err := json.Marshal(unsignedP)
	if err != nil {
		return err
	}
	if sha256Hex(pRaw) != packet.PacketSHA256 {
		return fmt.Errorf("blind packet digest mismatch")
	}
	rRaw, err := json.Marshal(packet.Rubric)
	if err != nil {
		return err
	}
	if sha256Hex(rRaw) != packet.RubricSHA256 {
		return fmt.Errorf("blind packet rubric digest mismatch")
	}
	if packet.ManifestSHA256 != manifest.ManifestSHA256 || packet.Scope != manifest.Scope {
		return fmt.Errorf("blind packet does not match frozen manifest")
	}
	if packet.RubricSHA256 != manifest.RubricSHA256 {
		return fmt.Errorf("blind packet rubric does not match frozen manifest rubric")
	}
	if len(packet.Items) == 0 {
		return fmt.Errorf("blind packet contains zero items")
	}
	edClockByID := make(map[string]string, len(manifest.Editions))
	visibleByEdID := make(map[string]map[string]bool, len(manifest.Editions))
	runningVis := map[string]bool{}
	for _, ed := range manifest.Editions {
		for _, dig := range ed.NewVisibleCaptureDigests {
			runningVis[dig] = true
		}
		snap := make(map[string]bool, len(runningVis))
		for dig := range runningVis {
			snap[dig] = true
		}
		edClockByID[ed.EditionID] = ed.Clock
		visibleByEdID[ed.EditionID] = snap
	}
	for i, it := range packet.Items {
		if !isValidBlindItemID(it.BlindItemID) {
			return fmt.Errorf("invalid blind_item_id format %q", it.BlindItemID)
		}
		if i > 0 && it.BlindItemID <= packet.Items[i-1].BlindItemID {
			return fmt.Errorf("blind packet items are not strictly ordered by blind_item_id")
		}
		if strings.TrimSpace(it.EditionID) == "" || strings.TrimSpace(it.Title) == "" || strings.TrimSpace(it.Body) == "" {
			return fmt.Errorf("blind item %q has missing edition_id, title, or body", it.BlindItemID)
		}
		if _, err := parseStrictTime(it.EditionClock); err != nil {
			return fmt.Errorf("blind item %q edition_clock: %w", it.BlindItemID, err)
		}
		wantClock, ok := edClockByID[it.EditionID]
		if !ok {
			return fmt.Errorf("blind item %q references unknown edition_id %q", it.BlindItemID, it.EditionID)
		}
		if it.EditionClock != wantClock {
			return fmt.Errorf("blind item %q edition_clock %q does not match manifest edition %q clock %q", it.BlindItemID, it.EditionClock, it.EditionID, wantClock)
		}
		vis := visibleByEdID[it.EditionID]
		for _, cid := range it.CitedCaptures {
			if strings.TrimSpace(cid) == "" || !vis[captureVisibilityDigest(manifest.Scope, cid)] {
				return fmt.Errorf("blind item %q cites capture %q not visible at edition %q (%s)", it.BlindItemID, cid, it.EditionID, wantClock)
			}
		}
	}
	return nil
}

func verifyBlindPacketAgainstVerifiedManifest(manifest Manifest, packet BlindPacket, key UnblindKey) error {
	if err := VerifyBlindPacketIsolation(packet, key); err != nil {
		return err
	}
	return verifyBlindPacketShapeAndManifest(manifest, packet)
}

// VerifyBlindPacketAgainstManifest verifies manifest against canonicalIntake
// and re-binds every BlindItem's EditionID, EditionClock, CitedCaptures,
// UnblindKey entry, and Rubric against the verified manifest.
func VerifyBlindPacketAgainstManifest(manifest Manifest, canonicalIntake []byte, packet BlindPacket, key UnblindKey) error {
	if err := VerifyManifest(manifest, canonicalIntake); err != nil {
		return fmt.Errorf("verify manifest for blind packet: %w", err)
	}
	return verifyBlindPacketAgainstVerifiedManifest(manifest, packet, key)
}

func verifyBlindCustodyCommitmentWithoutKey(commitment BlindCustodyCommitment, manifest Manifest, packet BlindPacket) error {
	if commitment.Schema != BlindCommitmentSchema {
		return fmt.Errorf("blind commitment schema = %q, want %q", commitment.Schema, BlindCommitmentSchema)
	}
	if !isValidHexSHA(commitment.CommitmentSHA256, 64) || !isValidHexSHA(commitment.KeySHA256, 64) || !isValidHexSHA(commitment.PacketSHA256, 64) || !isValidHexSHA(commitment.ManifestSHA256, 64) || !isValidHexSHA(commitment.RubricSHA256, 64) {
		return fmt.Errorf("blind commitment has missing or malformed digest")
	}
	unsigned := commitment
	unsigned.CommitmentSHA256 = ""
	raw, err := json.Marshal(unsigned)
	if err != nil {
		return err
	}
	if sha256Hex(raw) != commitment.CommitmentSHA256 {
		return fmt.Errorf("blind commitment digest mismatch")
	}
	if commitment.Scope != manifest.Scope ||
		commitment.ManifestSHA256 != manifest.ManifestSHA256 ||
		commitment.RubricSHA256 != manifest.RubricSHA256 ||
		commitment.PacketSHA256 != packet.PacketSHA256 ||
		commitment.ItemCount != len(packet.Items) {
		return fmt.Errorf("blind custody commitment does not match manifest and blind packet")
	}
	return nil
}

// VerifyBlindCustodyCommitment verifies that an external BlindCustodyCommitment
// pins the exact manifest, rubric, BlindPacket, and sealed UnblindKey.
func VerifyBlindCustodyCommitment(commitment BlindCustodyCommitment, manifest Manifest, packet BlindPacket, key UnblindKey) error {
	if err := verifyBlindCustodyCommitmentWithoutKey(commitment, manifest, packet); err != nil {
		return err
	}
	if commitment.KeySHA256 != key.KeySHA256 {
		return fmt.Errorf("unblind key digest %q does not match externally committed key_sha256 %q", key.KeySHA256, commitment.KeySHA256)
	}
	return nil
}

// ComputeBlindSubmissionSHA256 computes a canonical SHA-256 over the blind
// submission payload (packet digest, normalized rubric, sorted labels, and
// sorted dispute resolutions) excluding UnblindedAt so the submission can be
// externally committed strictly before unblinding.
func ComputeBlindSubmissionSHA256(sub BlindLabelSubmission, isHoldout bool) (string, error) {
	normRubric, err := normalizeRubric(sub.Rubric, isHoldout)
	if err != nil {
		return "", err
	}
	labels := make([]BlindLabel, len(sub.Labels))
	for i, l := range sub.Labels {
		cp := l
		cp.LabelerID = strings.ToLower(strings.TrimSpace(cp.LabelerID))
		cp.MissingReason = strings.TrimSpace(cp.MissingReason)
		cp.IncidentID = strings.TrimSpace(cp.IncidentID)
		cp.PrimarySection = strings.ToLower(strings.TrimSpace(cp.PrimarySection))
		if len(cp.SecondarySections) > 0 {
			secs := make([]string, len(cp.SecondarySections))
			for j, s := range cp.SecondarySections {
				secs[j] = strings.ToLower(strings.TrimSpace(s))
			}
			sort.Strings(secs)
			cp.SecondarySections = secs
		} else {
			cp.SecondarySections = nil
		}
		labels[i] = cp
	}
	sort.Slice(labels, func(i, j int) bool {
		if labels[i].BlindItemID != labels[j].BlindItemID {
			return labels[i].BlindItemID < labels[j].BlindItemID
		}
		return labels[i].LabelerID < labels[j].LabelerID
	})
	resolutions := make([]DisputeResolution, len(sub.Resolutions))
	for i, r := range sub.Resolutions {
		cp := r
		cp.ResolvedBy = strings.ToLower(strings.TrimSpace(cp.ResolvedBy))
		cp.Rationale = strings.TrimSpace(cp.Rationale)
		cp.MissingReason = strings.TrimSpace(cp.MissingReason)
		cp.IncidentID = strings.TrimSpace(cp.IncidentID)
		cp.PrimarySection = strings.ToLower(strings.TrimSpace(cp.PrimarySection))
		if len(cp.SecondarySections) > 0 {
			secs := make([]string, len(cp.SecondarySections))
			for j, s := range cp.SecondarySections {
				secs[j] = strings.ToLower(strings.TrimSpace(s))
			}
			sort.Strings(secs)
			cp.SecondarySections = secs
		} else {
			cp.SecondarySections = nil
		}
		resolutions[i] = cp
	}
	sort.Slice(resolutions, func(i, j int) bool {
		return resolutions[i].BlindItemID < resolutions[j].BlindItemID
	})
	payload := struct {
		PacketSHA256 string              `json:"packet_sha256"`
		Rubric       LabelRubric         `json:"rubric"`
		Labels       []BlindLabel        `json:"labels"`
		Resolutions  []DisputeResolution `json:"resolutions,omitempty"`
	}{
		PacketSHA256: sub.PacketSHA256,
		Rubric:       normRubric,
		Labels:       labels,
		Resolutions:  resolutions,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return sha256Hex(raw), nil
}

// SealBlindLabels validates a blind label submission and pre-unblinding
// dispute resolutions WITHOUT taking UnblindKey, and produces a sealed
// BlindLabelCustodyReceipt pinning the exact submission digest and SealedAt
// timestamp before unblinding.
func SealBlindLabels(manifest Manifest, canonicalIntake []byte, packet BlindPacket, commitment BlindCustodyCommitment, sub BlindLabelSubmission, sealedAt string) (BlindLabelCustodyReceipt, error) {
	if err := VerifyManifest(manifest, canonicalIntake); err != nil {
		return BlindLabelCustodyReceipt{}, fmt.Errorf("verify manifest for seal-labels: %w", err)
	}
	if err := verifyBlindPacketShapeAndManifest(manifest, packet); err != nil {
		return BlindLabelCustodyReceipt{}, fmt.Errorf("verify blind packet for seal-labels: %w", err)
	}
	if err := verifyBlindCustodyCommitmentWithoutKey(commitment, manifest, packet); err != nil {
		return BlindLabelCustodyReceipt{}, err
	}
	if sub.PacketSHA256 != packet.PacketSHA256 {
		return BlindLabelCustodyReceipt{}, fmt.Errorf("submission packet_sha256 %q does not match packet %q", sub.PacketSHA256, packet.PacketSHA256)
	}
	sealedTime, err := parseStrictTime(sealedAt)
	if err != nil {
		return BlindLabelCustodyReceipt{}, fmt.Errorf("sealed_at: %w", err)
	}
	if sub.UnblindedAt != "" {
		unblindedAt, err := parseStrictTime(sub.UnblindedAt)
		if err != nil {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("unblinded_at: %w", err)
		}
		if !sealedTime.Before(unblindedAt) {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("sealed_at %s must be strictly before unblinded_at %s", canonicalTime(sealedTime), canonicalTime(unblindedAt))
		}
	}
	isHoldout := manifest.WindowClass == WindowHoldout7D
	normSubRubric, err := normalizeRubric(sub.Rubric, isHoldout)
	if err != nil {
		return BlindLabelCustodyReceipt{}, fmt.Errorf("submission rubric: %w", err)
	}
	subRubricRaw, err := json.Marshal(normSubRubric)
	if err != nil {
		return BlindLabelCustodyReceipt{}, err
	}
	if sha256Hex(subRubricRaw) != manifest.RubricSHA256 {
		return BlindLabelCustodyReceipt{}, fmt.Errorf("submission rubric differs from manifest pre-frozen rubric %q", manifest.Rubric.RubricVersion)
	}

	edTimeByID := make(map[string]int64, len(manifest.Editions))
	for _, ed := range manifest.Editions {
		t, err := parseStrictTime(ed.Clock)
		if err != nil {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("manifest edition %q clock: %w", ed.EditionID, err)
		}
		edTimeByID[ed.EditionID] = t.UnixNano()
	}
	itemEdByBlindID := make(map[string]string, len(packet.Items))
	for _, it := range packet.Items {
		if sealedTime.UnixNano() <= edTimeByID[it.EditionID] {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("sealed_at %s must be strictly after edition %q clock", canonicalTime(sealedTime), it.EditionID)
		}
		itemEdByBlindID[it.BlindItemID] = it.EditionID
	}

	allowedSections := map[string]bool{}
	for _, s := range manifest.Rubric.AllowedSections {
		allowedSections[s] = true
	}

	labelsByItem := map[string][]resolvedJudgment{}
	labelersByItem := map[string]map[string]bool{}
	seenPair := map[string]bool{}
	for _, lbl := range sub.Labels {
		if _, ok := itemEdByBlindID[lbl.BlindItemID]; !ok {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("label references unknown blind_item_id %q", lbl.BlindItemID)
		}
		labeler := strings.ToLower(strings.TrimSpace(lbl.LabelerID))
		if labeler == "" {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("label for %q missing labeler_id", lbl.BlindItemID)
		}
		pair := lbl.BlindItemID + "\x00" + labeler
		if seenPair[pair] {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("duplicate label for (%s, %s)", lbl.BlindItemID, labeler)
		}
		seenPair[pair] = true
		j, err := validateLabelFields(
			lbl.BlindItemID, lbl.MissingObservation, lbl.MissingReason,
			lbl.IncidentID, lbl.SeparateAngleValid, lbl.LeadWorthy, lbl.CitationSupported, lbl.FalseMerge,
			lbl.PrimarySection, lbl.SecondarySections, allowedSections,
		)
		if err != nil {
			return BlindLabelCustodyReceipt{}, err
		}
		labelsByItem[lbl.BlindItemID] = append(labelsByItem[lbl.BlindItemID], j)
		if labelersByItem[lbl.BlindItemID] == nil {
			labelersByItem[lbl.BlindItemID] = map[string]bool{}
		}
		labelersByItem[lbl.BlindItemID][labeler] = true
	}

	resolutionsByItem := map[string]resolvedJudgment{}
	for _, res := range sub.Resolutions {
		edID, ok := itemEdByBlindID[res.BlindItemID]
		if !ok {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("dispute resolution references unknown blind_item_id %q", res.BlindItemID)
		}
		if _, dup := resolutionsByItem[res.BlindItemID]; dup {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("duplicate dispute resolution for %q", res.BlindItemID)
		}
		adjudicator := strings.ToLower(strings.TrimSpace(res.ResolvedBy))
		if adjudicator == "" || strings.TrimSpace(res.Rationale) == "" {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("dispute resolution for %q requires resolved_by and rationale", res.BlindItemID)
		}
		if labelersByItem[res.BlindItemID][adjudicator] {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("dispute resolution for %q cannot be adjudicated by one of its own labelers (%q)", res.BlindItemID, res.ResolvedBy)
		}
		if !res.ResolvedBeforeUnblinding {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("dispute for %q was not marked resolved_before_unblinding", res.BlindItemID)
		}
		resAt, err := parseStrictTime(res.ResolvedAt)
		if err != nil {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("dispute resolution for %q resolved_at: %w", res.BlindItemID, err)
		}
		if resAt.UnixNano() <= edTimeByID[edID] {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("dispute for %q resolved_at %s must be strictly after edition %q clock", res.BlindItemID, canonicalTime(resAt), edID)
		}
		if !resAt.Before(sealedTime) {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("dispute for %q resolved_at %s must be strictly before sealed_at %s", res.BlindItemID, canonicalTime(resAt), canonicalTime(sealedTime))
		}
		j, err := validateLabelFields(
			res.BlindItemID, res.MissingObservation, res.MissingReason,
			res.IncidentID, res.SeparateAngleValid, res.LeadWorthy, res.CitationSupported, res.FalseMerge,
			res.PrimarySection, res.SecondarySections, allowedSections,
		)
		if err != nil {
			return BlindLabelCustodyReceipt{}, err
		}
		resolutionsByItem[res.BlindItemID] = j
	}

	for _, it := range packet.Items {
		judgments := labelsByItem[it.BlindItemID]
		if len(judgments) < manifest.Rubric.MinLabelersPerItem {
			return BlindLabelCustodyReceipt{}, fmt.Errorf("blind item %q has %d independent labeler(s), rubric requires at least %d", it.BlindItemID, len(judgments), manifest.Rubric.MinLabelersPerItem)
		}
		disputed := false
		for i := 1; i < len(judgments); i++ {
			if !sameJudgment(judgments[0], judgments[i]) {
				disputed = true
				break
			}
		}
		if disputed {
			if _, ok := resolutionsByItem[it.BlindItemID]; !ok {
				return BlindLabelCustodyReceipt{}, fmt.Errorf("cannot seal labels: unresolved dispute on blind item %q", it.BlindItemID)
			}
		} else {
			if _, ok := resolutionsByItem[it.BlindItemID]; ok {
				return BlindLabelCustodyReceipt{}, fmt.Errorf("dispute resolution supplied for non-disputed item %q", it.BlindItemID)
			}
		}
	}

	subSHA, err := ComputeBlindSubmissionSHA256(sub, isHoldout)
	if err != nil {
		return BlindLabelCustodyReceipt{}, err
	}
	receipt := BlindLabelCustodyReceipt{
		Schema:           LabelCustodySchema,
		Scope:            manifest.Scope,
		ManifestSHA256:   manifest.ManifestSHA256,
		PacketSHA256:     packet.PacketSHA256,
		KeySHA256:        commitment.KeySHA256,
		CommitmentSHA256: commitment.CommitmentSHA256,
		SubmissionSHA256: subSHA,
		SealedAt:         sealedAt,
		LabelCount:       len(sub.Labels),
		ResolutionCount:  len(sub.Resolutions),
	}
	rRaw, err := json.Marshal(receipt)
	if err != nil {
		return BlindLabelCustodyReceipt{}, err
	}
	receipt.ReceiptSHA256 = sha256Hex(rRaw)
	return receipt, nil
}

// VerifyBlindLabelCustodyReceipt verifies an external pre-unblinding label
// custody receipt against the precommitted BlindCustodyCommitment and the
// submitted blind labels/resolutions.
func VerifyBlindLabelCustodyReceipt(receipt BlindLabelCustodyReceipt, commitment BlindCustodyCommitment, sub BlindLabelSubmission, isHoldout bool) error {
	if receipt.Schema != LabelCustodySchema {
		return fmt.Errorf("label custody receipt schema = %q, want %q", receipt.Schema, LabelCustodySchema)
	}
	if !isValidHexSHA(receipt.ReceiptSHA256, 64) || !isValidHexSHA(receipt.SubmissionSHA256, 64) || !isValidHexSHA(receipt.CommitmentSHA256, 64) || !isValidHexSHA(receipt.KeySHA256, 64) || !isValidHexSHA(receipt.PacketSHA256, 64) || !isValidHexSHA(receipt.ManifestSHA256, 64) {
		return fmt.Errorf("label custody receipt has missing or malformed digest")
	}
	unsigned := receipt
	unsigned.ReceiptSHA256 = ""
	raw, err := json.Marshal(unsigned)
	if err != nil {
		return err
	}
	if sha256Hex(raw) != receipt.ReceiptSHA256 {
		return fmt.Errorf("label custody receipt digest mismatch")
	}
	if receipt.Scope != commitment.Scope ||
		receipt.ManifestSHA256 != commitment.ManifestSHA256 ||
		receipt.PacketSHA256 != commitment.PacketSHA256 ||
		receipt.KeySHA256 != commitment.KeySHA256 ||
		receipt.CommitmentSHA256 != commitment.CommitmentSHA256 {
		return fmt.Errorf("label custody receipt does not match blind custody commitment")
	}
	if receipt.LabelCount != len(sub.Labels) || receipt.ResolutionCount != len(sub.Resolutions) {
		return fmt.Errorf("label custody receipt counts (%d/%d) do not match submission (%d/%d)", receipt.LabelCount, receipt.ResolutionCount, len(sub.Labels), len(sub.Resolutions))
	}
	sealedAt, err := parseStrictTime(receipt.SealedAt)
	if err != nil {
		return fmt.Errorf("label custody receipt sealed_at: %w", err)
	}
	unblindedAt, err := parseStrictTime(sub.UnblindedAt)
	if err != nil {
		return fmt.Errorf("submission unblinded_at: %w", err)
	}
	if !sealedAt.Before(unblindedAt) {
		return fmt.Errorf("label custody receipt sealed_at %s is not strictly before unblinded_at %s", canonicalTime(sealedAt), canonicalTime(unblindedAt))
	}
	subSHA, err := ComputeBlindSubmissionSHA256(sub, isHoldout)
	if err != nil {
		return err
	}
	if subSHA != receipt.SubmissionSHA256 {
		return fmt.Errorf("blind submission digest %s does not match pre-unblinding custody receipt %s", subSHA, receipt.SubmissionSHA256)
	}
	return nil
}

// ParseBlindLabelsJSON strictly decodes a BlindLabelSubmission, rejecting any
// unblinded fields (such as arm_id, placement_rank, or score).
func ParseBlindLabelsJSON(raw []byte) (BlindLabelSubmission, error) {
	var sub BlindLabelSubmission
	if err := decodeStrictJSON(raw, &sub); err != nil {
		return BlindLabelSubmission{}, fmt.Errorf("decode blind labels: %w", err)
	}
	return sub, nil
}

type resolvedJudgment struct {
	missing            bool
	incidentID         string
	separateAngleValid bool
	leadWorthy         bool
	primarySection     string
	secondarySections  []string
	citationSupported  bool
	falseMerge         bool
}

func validateLabelFields(
	itemID string,
	missing bool,
	missingReason string,
	incidentID string,
	sepAngle, leadWorthy, citationSupported, falseMerge *bool,
	primarySection string,
	secondarySections []string,
	allowedSections map[string]bool,
) (resolvedJudgment, error) {
	if missing {
		if strings.TrimSpace(missingReason) == "" {
			return resolvedJudgment{}, fmt.Errorf("item %q: missing_observation requires missing_reason", itemID)
		}
		if strings.TrimSpace(incidentID) != "" || sepAngle != nil || leadWorthy != nil || citationSupported != nil || falseMerge != nil || strings.TrimSpace(primarySection) != "" || len(secondarySections) > 0 {
			return resolvedJudgment{}, fmt.Errorf("item %q: missing_observation must not also supply observed label fields", itemID)
		}
		return resolvedJudgment{missing: true}, nil
	}
	inc := strings.TrimSpace(incidentID)
	if inc == "" {
		return resolvedJudgment{}, fmt.Errorf("item %q: incident_id is required when observed", itemID)
	}
	if sepAngle == nil || leadWorthy == nil || citationSupported == nil || falseMerge == nil {
		return resolvedJudgment{}, fmt.Errorf("item %q: separate_angle_valid, lead_worthy, citation_supported, and false_merge must be explicitly set", itemID)
	}
	prim := strings.ToLower(strings.TrimSpace(primarySection))
	if prim == "" || !allowedSections[prim] {
		return resolvedJudgment{}, fmt.Errorf("item %q: primary_section %q is not in rubric allowed_sections", itemID, primarySection)
	}
	secOut := make([]string, 0, len(secondarySections))
	seenSec := map[string]bool{}
	for _, s := range secondarySections {
		sn := strings.ToLower(strings.TrimSpace(s))
		if sn == "" || !allowedSections[sn] || sn == prim || seenSec[sn] {
			return resolvedJudgment{}, fmt.Errorf("item %q: invalid or duplicate secondary_section %q", itemID, s)
		}
		seenSec[sn] = true
		secOut = append(secOut, sn)
	}
	sort.Strings(secOut)
	return resolvedJudgment{
		missing:            false,
		incidentID:         inc,
		separateAngleValid: *sepAngle,
		leadWorthy:         *leadWorthy,
		primarySection:     prim,
		secondarySections:  secOut,
		citationSupported:  *citationSupported,
		falseMerge:         *falseMerge,
	}, nil
}

func sameJudgment(a, b resolvedJudgment) bool {
	return a.missing == b.missing &&
		a.incidentID == b.incidentID &&
		a.separateAngleValid == b.separateAngleValid &&
		a.leadWorthy == b.leadWorthy &&
		a.primarySection == b.primarySection &&
		equalStringSlices(a.secondarySections, b.secondarySections) &&
		a.citationSupported == b.citationSupported &&
		a.falseMerge == b.falseMerge
}

func sealLabelAuditReport(r LabelAuditReport) (LabelAuditReport, error) {
	r.ReportSHA256 = ""
	raw, err := json.Marshal(r)
	if err != nil {
		return LabelAuditReport{}, fmt.Errorf("marshal label audit report: %w", err)
	}
	r.ReportSHA256 = sha256Hex(raw)
	return r, nil
}

// VerifyLabelAuditReport checks a serialized LabelAuditReport's schema, scope,
// manifest/rubric binding, dispute cleanliness, sample adequacy, labeler
// independence floor, and sealed ReportSHA256 digest.
func VerifyLabelAuditReport(report LabelAuditReport, manifest Manifest) error {
	if report.Schema != LabelAuditSchema {
		return fmt.Errorf("label audit schema = %q, want %q", report.Schema, LabelAuditSchema)
	}
	if report.Scope != manifest.Scope {
		return fmt.Errorf("label audit scope mismatch")
	}
	if !isValidHexSHA(report.ManifestSHA256, 64) || report.ManifestSHA256 != manifest.ManifestSHA256 {
		return fmt.Errorf("label audit manifest_sha256 %q does not match manifest %q", report.ManifestSHA256, manifest.ManifestSHA256)
	}
	if !isValidHexSHA(report.RubricSHA256, 64) || report.RubricSHA256 != manifest.RubricSHA256 {
		return fmt.Errorf("label audit rubric_sha256 %q does not match manifest %q", report.RubricSHA256, manifest.RubricSHA256)
	}
	if !isValidHexSHA(report.ReportSHA256, 64) || !isValidHexSHA(report.KeySHA256, 64) || !isValidHexSHA(report.CommitmentSHA256, 64) || !isValidHexSHA(report.LabelReceiptSHA256, 64) {
		return fmt.Errorf("label audit report/key/commitment/receipt digest is missing or malformed")
	}
	unsigned := report
	unsigned.ReportSHA256 = ""
	raw, err := json.Marshal(unsigned)
	if err != nil {
		return err
	}
	if got := sha256Hex(raw); got != report.ReportSHA256 {
		return fmt.Errorf("label audit report_sha256 mismatch")
	}
	if report.UnresolvedDisputes != 0 {
		return fmt.Errorf("label audit has %d unresolved dispute(s)", report.UnresolvedDisputes)
	}
	if report.MinLabelersPerItemObserved < manifest.Rubric.MinLabelersPerItem {
		return fmt.Errorf("label audit observed %d labelers/item, rubric requires %d", report.MinLabelersPerItemObserved, manifest.Rubric.MinLabelersPerItem)
	}
	if !report.SampleAdequate || report.InformativeSample < manifest.Rubric.MinInformativeSample {
		return fmt.Errorf("label audit informative sample %d is below rubric minimum %d", report.InformativeSample, manifest.Rubric.MinInformativeSample)
	}
	return nil
}

// AuditBlindLabels verifies manifest+intake, packet/key/manifest binding,
// external pre-labeling key commitment, external pre-unblinding label custody
// receipt, and strict pre-frozen rubric binding; enforces >= MinLabelersPerItem
// independent annotators per item and pre-sealing dispute resolution; reports
// missing observations explicitly; enforces the minimum informative sample
// gate; and computes trustworthy factual per-arm counts and continuing-story
// lineage without any synthetic editorial scorer.
func AuditBlindLabels(manifest Manifest, canonicalIntake []byte, packet BlindPacket, key UnblindKey, commitment BlindCustodyCommitment, receipt BlindLabelCustodyReceipt, sub BlindLabelSubmission) (LabelAuditReport, error) {
	if err := VerifyBlindPacketAgainstManifest(manifest, canonicalIntake, packet, key); err != nil {
		return LabelAuditReport{}, fmt.Errorf("verify blind packet for label audit: %w", err)
	}
	if err := VerifyBlindCustodyCommitment(commitment, manifest, packet, key); err != nil {
		return LabelAuditReport{}, fmt.Errorf("verify blind custody commitment: %w", err)
	}
	isHoldout := manifest.WindowClass == WindowHoldout7D
	if err := VerifyBlindLabelCustodyReceipt(receipt, commitment, sub, isHoldout); err != nil {
		return LabelAuditReport{}, fmt.Errorf("verify blind label custody receipt: %w", err)
	}
	if sub.PacketSHA256 != packet.PacketSHA256 {
		return LabelAuditReport{}, fmt.Errorf("submission packet_sha256 %q does not match packet %q", sub.PacketSHA256, packet.PacketSHA256)
	}
	sealedAt, err := parseStrictTime(receipt.SealedAt)
	if err != nil {
		return LabelAuditReport{}, fmt.Errorf("receipt sealed_at: %w", err)
	}
	unblindedAt, err := parseStrictTime(sub.UnblindedAt)
	if err != nil {
		return LabelAuditReport{}, fmt.Errorf("unblinded_at: %w", err)
	}
	normSubRubric, err := normalizeRubric(sub.Rubric, isHoldout)
	if err != nil {
		return LabelAuditReport{}, fmt.Errorf("submission rubric: %w", err)
	}
	subRubricRaw, err := json.Marshal(normSubRubric)
	if err != nil {
		return LabelAuditReport{}, err
	}
	if sha256Hex(subRubricRaw) != manifest.RubricSHA256 {
		return LabelAuditReport{}, fmt.Errorf("submission rubric differs from manifest pre-frozen rubric %q", manifest.Rubric.RubricVersion)
	}

	edIndexByID := make(map[string]int, len(manifest.Editions))
	edTimeByID := make(map[string]int64, len(manifest.Editions))
	for _, ed := range manifest.Editions {
		edIndexByID[ed.EditionID] = ed.Index
		t, err := parseStrictTime(ed.Clock)
		if err != nil {
			return LabelAuditReport{}, fmt.Errorf("manifest edition %q clock: %w", ed.EditionID, err)
		}
		edTimeByID[ed.EditionID] = t.UnixNano()
	}

	allowedSections := map[string]bool{}
	for _, s := range manifest.Rubric.AllowedSections {
		allowedSections[s] = true
	}

	keyByBlindID := make(map[string]UnblindKeyEntry, len(key.Entries))
	for _, e := range key.Entries {
		if sealedAt.UnixNano() <= edTimeByID[e.EditionID] {
			return LabelAuditReport{}, fmt.Errorf("receipt sealed_at %s must be strictly after edition %q clock", canonicalTime(sealedAt), e.EditionID)
		}
		if unblindedAt.UnixNano() <= edTimeByID[e.EditionID] {
			return LabelAuditReport{}, fmt.Errorf("unblinded_at %s must be strictly after edition %q clock", canonicalTime(unblindedAt), e.EditionID)
		}
		keyByBlindID[e.BlindItemID] = e
	}

	labelsByItem := map[string][]resolvedJudgment{}
	labelersByItem := map[string]map[string]bool{}
	seenPair := map[string]bool{}
	for _, lbl := range sub.Labels {
		if _, ok := keyByBlindID[lbl.BlindItemID]; !ok {
			return LabelAuditReport{}, fmt.Errorf("label references unknown blind_item_id %q", lbl.BlindItemID)
		}
		labeler := strings.ToLower(strings.TrimSpace(lbl.LabelerID))
		if labeler == "" {
			return LabelAuditReport{}, fmt.Errorf("label for %q missing labeler_id", lbl.BlindItemID)
		}
		pair := lbl.BlindItemID + "\x00" + labeler
		if seenPair[pair] {
			return LabelAuditReport{}, fmt.Errorf("duplicate label for (%s, %s)", lbl.BlindItemID, labeler)
		}
		seenPair[pair] = true
		j, err := validateLabelFields(
			lbl.BlindItemID, lbl.MissingObservation, lbl.MissingReason,
			lbl.IncidentID, lbl.SeparateAngleValid, lbl.LeadWorthy, lbl.CitationSupported, lbl.FalseMerge,
			lbl.PrimarySection, lbl.SecondarySections, allowedSections,
		)
		if err != nil {
			return LabelAuditReport{}, err
		}
		labelsByItem[lbl.BlindItemID] = append(labelsByItem[lbl.BlindItemID], j)
		if labelersByItem[lbl.BlindItemID] == nil {
			labelersByItem[lbl.BlindItemID] = map[string]bool{}
		}
		labelersByItem[lbl.BlindItemID][labeler] = true
	}

	resolutionsByItem := map[string]resolvedJudgment{}
	for _, res := range sub.Resolutions {
		entry, ok := keyByBlindID[res.BlindItemID]
		if !ok {
			return LabelAuditReport{}, fmt.Errorf("dispute resolution references unknown blind_item_id %q", res.BlindItemID)
		}
		if _, dup := resolutionsByItem[res.BlindItemID]; dup {
			return LabelAuditReport{}, fmt.Errorf("duplicate dispute resolution for %q", res.BlindItemID)
		}
		adjudicator := strings.ToLower(strings.TrimSpace(res.ResolvedBy))
		if adjudicator == "" || strings.TrimSpace(res.Rationale) == "" {
			return LabelAuditReport{}, fmt.Errorf("dispute resolution for %q requires resolved_by and rationale", res.BlindItemID)
		}
		if labelersByItem[res.BlindItemID][adjudicator] {
			return LabelAuditReport{}, fmt.Errorf("dispute resolution for %q cannot be adjudicated by one of its own labelers (%q)", res.BlindItemID, res.ResolvedBy)
		}
		if !res.ResolvedBeforeUnblinding {
			return LabelAuditReport{}, fmt.Errorf("dispute for %q was not marked resolved_before_unblinding", res.BlindItemID)
		}
		resAt, err := parseStrictTime(res.ResolvedAt)
		if err != nil {
			return LabelAuditReport{}, fmt.Errorf("dispute resolution for %q resolved_at: %w", res.BlindItemID, err)
		}
		if resAt.UnixNano() <= edTimeByID[entry.EditionID] {
			return LabelAuditReport{}, fmt.Errorf("dispute for %q resolved_at %s must be strictly after edition %q clock", res.BlindItemID, canonicalTime(resAt), entry.EditionID)
		}
		if !resAt.Before(sealedAt) {
			return LabelAuditReport{}, fmt.Errorf("dispute for %q resolved_at %s is not strictly before sealed_at %s", res.BlindItemID, canonicalTime(resAt), canonicalTime(sealedAt))
		}
		if !resAt.Before(unblindedAt) {
			return LabelAuditReport{}, fmt.Errorf("dispute for %q resolved_at %s is not strictly before unblinded_at %s", res.BlindItemID, canonicalTime(resAt), canonicalTime(unblindedAt))
		}
		j, err := validateLabelFields(
			res.BlindItemID, res.MissingObservation, res.MissingReason,
			res.IncidentID, res.SeparateAngleValid, res.LeadWorthy, res.CitationSupported, res.FalseMerge,
			res.PrimarySection, res.SecondarySections, allowedSections,
		)
		if err != nil {
			return LabelAuditReport{}, err
		}
		resolutionsByItem[res.BlindItemID] = j
	}

	finalByItem := make(map[string]resolvedJudgment, len(packet.Items))
	disputesTotal := 0
	disputesResolved := 0
	unresolvedDisputes := 0
	missingCount := 0
	minLabelersObs := -1

	for _, it := range packet.Items {
		judgments := labelsByItem[it.BlindItemID]
		if minLabelersObs < 0 || len(judgments) < minLabelersObs {
			minLabelersObs = len(judgments)
		}
		if len(judgments) < manifest.Rubric.MinLabelersPerItem {
			return LabelAuditReport{}, fmt.Errorf("blind item %q has %d independent labeler(s), rubric requires at least %d", it.BlindItemID, len(judgments), manifest.Rubric.MinLabelersPerItem)
		}
		disputed := false
		for i := 1; i < len(judgments); i++ {
			if !sameJudgment(judgments[0], judgments[i]) {
				disputed = true
				break
			}
		}
		if disputed {
			disputesTotal++
			resolved, ok := resolutionsByItem[it.BlindItemID]
			if !ok {
				unresolvedDisputes++
				continue
			}
			disputesResolved++
			finalByItem[it.BlindItemID] = resolved
		} else {
			if _, ok := resolutionsByItem[it.BlindItemID]; ok {
				return LabelAuditReport{}, fmt.Errorf("dispute resolution supplied for non-disputed item %q", it.BlindItemID)
			}
			finalByItem[it.BlindItemID] = judgments[0]
		}
		if finalByItem[it.BlindItemID].missing {
			missingCount++
		}
	}

	if unresolvedDisputes > 0 {
		return LabelAuditReport{
			Schema:                     LabelAuditSchema,
			Scope:                      packet.Scope,
			ManifestSHA256:             packet.ManifestSHA256,
			PacketSHA256:               packet.PacketSHA256,
			KeySHA256:                  key.KeySHA256,
			CommitmentSHA256:           commitment.CommitmentSHA256,
			LabelReceiptSHA256:         receipt.ReceiptSHA256,
			RubricSHA256:               manifest.RubricSHA256,
			RubricVersion:              manifest.Rubric.RubricVersion,
			MinRequiredSample:          manifest.Rubric.MinInformativeSample,
			MinLabelersRequired:        manifest.Rubric.MinLabelersPerItem,
			MinLabelersPerItemObserved: minLabelersObs,
			DisputesTotal:              disputesTotal,
			DisputesResolved:           disputesResolved,
			UnresolvedDisputes:         unresolvedDisputes,
			MissingObservations:        missingCount,
		}, fmt.Errorf("cannot unblind: %d unresolved inter-labeler dispute(s)", unresolvedDisputes)
	}

	// Unblind only AFTER all disputes are verified resolved before unblinding.
	// Process continuing-story lineage in canonical manifest edition order so
	// every metric is strictly invariant to blind_item_id salt order.
	allInformativeIncidents := map[string]bool{}
	allLeadWorthyIncidents := map[string]bool{}

	type storyAppearance struct {
		editionIdx         int
		incidentID         string
		separateAngleValid bool
	}
	armStoryApps := map[string]map[string][]storyAppearance{}
	armIncidents := map[string]map[string]bool{}
	armEditionIncident := map[string]map[string]map[string][]resolvedJudgment{}
	armIncidentEverClean := map[string]map[string]bool{}
	armIncidentAnyDefect := map[string]map[string]bool{}
	armLeadWorthyCovered := map[string]map[string]bool{}
	armLeadWorthyTop10 := map[string]map[string]bool{}
	armMetrics := map[string]*ArmLabelMetrics{}

	for _, e := range key.Entries {
		m := armMetrics[e.ArmID]
		if m == nil {
			m = &ArmLabelMetrics{ArmID: e.ArmID}
			armMetrics[e.ArmID] = m
			armStoryApps[e.ArmID] = map[string][]storyAppearance{}
			armIncidents[e.ArmID] = map[string]bool{}
			armEditionIncident[e.ArmID] = map[string]map[string][]resolvedJudgment{}
			armIncidentEverClean[e.ArmID] = map[string]bool{}
			armIncidentAnyDefect[e.ArmID] = map[string]bool{}
			armLeadWorthyCovered[e.ArmID] = map[string]bool{}
			armLeadWorthyTop10[e.ArmID] = map[string]bool{}
		}
		m.PublicationsCount++
		j := finalByItem[e.BlindItemID]
		if j.missing {
			m.MissingObservations++
			continue
		}
		allInformativeIncidents[j.incidentID] = true
		armIncidents[e.ArmID][j.incidentID] = true
		armStoryApps[e.ArmID][e.StoryID] = append(armStoryApps[e.ArmID][e.StoryID], storyAppearance{
			editionIdx:         edIndexByID[e.EditionID],
			incidentID:         j.incidentID,
			separateAngleValid: j.separateAngleValid,
		})

		if armEditionIncident[e.ArmID][e.EditionID] == nil {
			armEditionIncident[e.ArmID][e.EditionID] = map[string][]resolvedJudgment{}
		}
		armEditionIncident[e.ArmID][e.EditionID][j.incidentID] = append(armEditionIncident[e.ArmID][e.EditionID][j.incidentID], j)

		if e.IsLead {
			m.LeadChoicesCount++
			if j.leadWorthy {
				m.LeadChoicesWorthyCount++
			} else {
				m.LeadChoicesUnworthyCount++
			}
		}

		sectionMatch := e.PrimarySection == j.primarySection
		if sectionMatch {
			m.PrimarySectionMatches++
		} else {
			m.PrimarySectionErrors++
		}
		if j.citationSupported {
			m.CitationSupportedCount++
		} else {
			m.CitationUnsupportedCount++
		}
		if j.falseMerge {
			m.FalseMergeFlags++
		}

		itemClean := !j.falseMerge && j.citationSupported && sectionMatch
		if itemClean {
			armIncidentEverClean[e.ArmID][j.incidentID] = true
		} else {
			armIncidentAnyDefect[e.ArmID][j.incidentID] = true
		}

		if j.leadWorthy {
			allLeadWorthyIncidents[j.incidentID] = true
			armLeadWorthyCovered[e.ArmID][j.incidentID] = true
			if e.PlacementRank <= 10 {
				armLeadWorthyTop10[e.ArmID][j.incidentID] = true
			}
		}
	}

	armsOut := make(map[string]ArmLabelMetrics, len(armMetrics))
	for armID, m := range armMetrics {
		m.DistinctIncidentsPublished = len(armIncidents[armID])
		m.DistinctEverCleanIncidents = len(armIncidentEverClean[armID])
		cleanOnly := 0
		for incID := range armIncidentEverClean[armID] {
			if !armIncidentAnyDefect[armID][incID] {
				cleanOnly++
			}
		}
		m.DistinctCorrectlyCoveredIncidents = cleanOnly
		m.LeadWorthyIncidentsCovered = len(armLeadWorthyCovered[armID])
		m.LeadWorthyIncidentsInTop10 = len(armLeadWorthyTop10[armID])
		lwCleanTop10 := 0
		for incID := range armLeadWorthyTop10[armID] {
			if armIncidentEverClean[armID][incID] && !armIncidentAnyDefect[armID][incID] {
				lwCleanTop10++
			}
		}
		m.LeadWorthyCorrectlyCoveredInTop10 = lwCleanTop10

		// Continuing-story lineage runs in canonical manifest edition order:
		//  - Same StoryID continuing on the same IncidentID forms one lineage run.
		//  - Switching StoryID to another IncidentID and back starts a new run.
		//  - A run is exempt as a legitimate side angle ONLY if every observed
		//    appearance in the run has separate_angle_valid == true.
		//  - Among non-angle runs on an incident, at most 1 is the primary base
		//    story; redundant openings = max(0, nonAngleRuns - 1).
		nonAngleRunsByIncident := map[string]int{}
		for _, apps := range armStoryApps[armID] {
			sort.Slice(apps, func(i, j int) bool { return apps[i].editionIdx < apps[j].editionIdx })
			var curInc string
			allValid := true
			flushRun := func() {
				if curInc != "" && !allValid {
					nonAngleRunsByIncident[curInc]++
				}
			}
			for _, app := range apps {
				if app.incidentID != curInc {
					flushRun()
					curInc = app.incidentID
					allValid = app.separateAngleValid
				} else if !app.separateAngleValid {
					allValid = false
				}
			}
			flushRun()
		}
		for _, nonAngleRuns := range nonAngleRunsByIncident {
			if nonAngleRuns > 1 {
				m.RedundantOpenings += nonAngleRuns - 1
			}
		}

		// Same-edition duplicate openings: every separate_angle_valid==true item
		// is a legitimate side angle; among non-angle items in the same edition
		// on the same incident, at most 1 is the primary coverage, so duplicates
		// = max(0, nonAngleItems - 1).
		for _, edIncMap := range armEditionIncident[armID] {
			for _, group := range edIncMap {
				nonAngleItems := 0
				for _, j := range group {
					if !j.separateAngleValid {
						nonAngleItems++
					}
				}
				if nonAngleItems > 1 {
					m.SameEditionDuplicateOpenings += nonAngleItems - 1
				}
			}
		}
		armsOut[armID] = *m
	}

	informative := len(allInformativeIncidents)
	adequate := informative >= manifest.Rubric.MinInformativeSample
	report, err := sealLabelAuditReport(LabelAuditReport{
		Schema:                     LabelAuditSchema,
		Scope:                      packet.Scope,
		ManifestSHA256:             packet.ManifestSHA256,
		PacketSHA256:               packet.PacketSHA256,
		KeySHA256:                  key.KeySHA256,
		CommitmentSHA256:           commitment.CommitmentSHA256,
		LabelReceiptSHA256:         receipt.ReceiptSHA256,
		RubricSHA256:               manifest.RubricSHA256,
		RubricVersion:              manifest.Rubric.RubricVersion,
		InformativeSample:          informative,
		MinRequiredSample:          manifest.Rubric.MinInformativeSample,
		MinLabelersRequired:        manifest.Rubric.MinLabelersPerItem,
		MinLabelersPerItemObserved: minLabelersObs,
		TotalLeadWorthyIncidents:   len(allLeadWorthyIncidents),
		SampleAdequate:             adequate,
		DisputesTotal:              disputesTotal,
		DisputesResolved:           disputesResolved,
		UnresolvedDisputes:         0,
		MissingObservations:        missingCount,
		Arms:                       armsOut,
	})
	if err != nil {
		return LabelAuditReport{}, err
	}
	if !adequate {
		return report, fmt.Errorf("inadequate informative sample: got %d distinct observed incidents, minimum required is %d (missing observations: %d)", informative, manifest.Rubric.MinInformativeSample, missingCount)
	}
	return report, nil
}
