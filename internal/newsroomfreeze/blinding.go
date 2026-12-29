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

// BuildBlindPacket builds a labeler-safe BlindPacket stripped of arm,
// placement, score, model, desk, and trajectory metadata, alongside a separate
// sealed UnblindKey. Every cited capture is checked against the manifest's
// visibility at that edition cutoff so future citations are refused.
func BuildBlindPacket(manifest Manifest, arms []ArmEditionOutput, saltHex string) (BlindPacket, UnblindKey, error) {
	if manifest.Schema != ManifestSchema || !isValidHexSHA(manifest.ManifestSHA256, 64) {
		return BlindPacket{}, UnblindKey{}, fmt.Errorf("invalid manifest for blind packet")
	}
	saltHex = strings.ToLower(strings.TrimSpace(saltHex))
	if len(saltHex) < 32 {
		return BlindPacket{}, UnblindKey{}, fmt.Errorf("blind salt must be at least 32 hex characters (16 bytes)")
	}
	salt, err := hex.DecodeString(saltHex)
	if err != nil {
		return BlindPacket{}, UnblindKey{}, fmt.Errorf("invalid hex salt: %w", err)
	}
	if len(arms) == 0 {
		return BlindPacket{}, UnblindKey{}, fmt.Errorf("at least one arm edition output is required")
	}

	seenArmEd := map[string]bool{}
	seenBlindID := map[string]bool{}
	var items []BlindItem
	var keyEntries []UnblindKeyEntry

	for _, arm := range arms {
		armID := strings.TrimSpace(arm.ArmID)
		edID := strings.TrimSpace(arm.EditionID)
		if armID == "" || edID == "" {
			return BlindPacket{}, UnblindKey{}, fmt.Errorf("arm_id and edition_id are required")
		}
		aeKey := armID + "\x00" + edID
		if seenArmEd[aeKey] {
			return BlindPacket{}, UnblindKey{}, fmt.Errorf("duplicate arm/edition output (%s, %s)", armID, edID)
		}
		seenArmEd[aeKey] = true

		_, visibleDigests, edClock, err := manifestVisibleCaptureDigestsAt(manifest, edID)
		if err != nil {
			return BlindPacket{}, UnblindKey{}, err
		}
		seenItemKey := map[string]bool{}
		seenRank := map[int]bool{}
		for _, it := range arm.Items {
			itemKey := strings.TrimSpace(it.ItemKey)
			if itemKey == "" || seenItemKey[itemKey] {
				return BlindPacket{}, UnblindKey{}, fmt.Errorf("arm %q edition %q: empty or duplicate item_key %q", armID, edID, it.ItemKey)
			}
			seenItemKey[itemKey] = true
			if it.PlacementRank <= 0 || seenRank[it.PlacementRank] {
				return BlindPacket{}, UnblindKey{}, fmt.Errorf("arm %q edition %q item %q: placement_rank must be positive and unique", armID, edID, itemKey)
			}
			seenRank[it.PlacementRank] = true
			if strings.TrimSpace(it.Title) == "" || strings.TrimSpace(it.Body) == "" || strings.TrimSpace(it.PrimarySection) == "" {
				return BlindPacket{}, UnblindKey{}, fmt.Errorf("arm %q edition %q item %q: title, body, and primary_section are required", armID, edID, itemKey)
			}
			for _, cid := range it.CitedCaptures {
				if !visibleDigests[captureVisibilityDigest(manifest.Scope, cid)] {
					return BlindPacket{}, UnblindKey{}, fmt.Errorf("arm %q edition %q item %q: cited capture %q is not visible at edition cutoff %s", armID, edID, itemKey, cid, edClock)
				}
			}

			bid := computeBlindItemID(salt, armID, edID, itemKey)
			if seenBlindID[bid] {
				return BlindPacket{}, UnblindKey{}, fmt.Errorf("blind item id collision %q", bid)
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
				PlacementRank:  it.PlacementRank,
				IsLead:         it.IsLead,
				PrimarySection: strings.ToLower(strings.TrimSpace(it.PrimarySection)),
			})
		}
	}

	if len(items) == 0 {
		return BlindPacket{}, UnblindKey{}, fmt.Errorf("arm outputs contain zero items")
	}

	// Deterministic salted ordering by blind_item_id breaks arm and placement order.
	sort.Slice(items, func(i, j int) bool { return items[i].BlindItemID < items[j].BlindItemID })
	sort.Slice(keyEntries, func(i, j int) bool { return keyEntries[i].BlindItemID < keyEntries[j].BlindItemID })

	packet := BlindPacket{
		Schema:         BlindPacketSchema,
		Scope:          manifest.Scope,
		ManifestSHA256: manifest.ManifestSHA256,
		Items:          items,
	}
	pRaw, err := json.Marshal(packet)
	if err != nil {
		return BlindPacket{}, UnblindKey{}, fmt.Errorf("marshal blind packet: %w", err)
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
		return BlindPacket{}, UnblindKey{}, fmt.Errorf("marshal unblind key: %w", err)
	}
	key.KeySHA256 = sha256Hex(kRaw)

	if err := VerifyBlindPacketIsolation(packet, key); err != nil {
		return BlindPacket{}, UnblindKey{}, err
	}
	return packet, key, nil
}

// VerifyBlindPacketIsolation checks packet/key digests, 1-to-1 item bijection,
// blind-ID sorting, and ensures no arm ID or item key leaked into packet JSON.
func VerifyBlindPacketIsolation(packet BlindPacket, key UnblindKey) error {
	if packet.Schema != BlindPacketSchema {
		return fmt.Errorf("blind packet schema = %q, want %q", packet.Schema, BlindPacketSchema)
	}
	if key.Schema != UnblindKeySchema {
		return fmt.Errorf("unblind key schema = %q, want %q", key.Schema, UnblindKeySchema)
	}
	if !isValidHexSHA(packet.PacketSHA256, 64) || !isValidHexSHA(key.KeySHA256, 64) {
		return fmt.Errorf("missing or malformed packet/key digest")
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
	if len(packet.Items) != len(key.Entries) {
		return fmt.Errorf("blind packet items (%d) != unblind key entries (%d)", len(packet.Items), len(key.Entries))
	}

	forbiddenPacketKeys := []string{
		`"arm_id":`, `"item_key":`, `"placement_rank":`, `"is_lead":`,
		`"primary_section":`, `"model_version":`, `"desk_id":`, `"trajectory_id":`,
		`"score":`, `"prominence":`,
	}
	fullPacketText := string(pRaw)
	for _, fk := range forbiddenPacketKeys {
		if strings.Contains(fullPacketText, fk) {
			return fmt.Errorf("blind packet leaked forbidden metadata key %s", fk)
		}
	}
	seenKeyRank := map[string]bool{}
	for i := range packet.Items {
		if i > 0 && packet.Items[i].BlindItemID <= packet.Items[i-1].BlindItemID {
			return fmt.Errorf("blind packet items are not strictly ordered by blind_item_id")
		}
		if packet.Items[i].BlindItemID != key.Entries[i].BlindItemID {
			return fmt.Errorf("blind packet / unblind key mismatch at index %d", i)
		}
		if key.Entries[i].PlacementRank <= 0 {
			return fmt.Errorf("unblind key entry %q has non-positive placement_rank", key.Entries[i].BlindItemID)
		}
		rk := fmt.Sprintf("%s\x00%s\x00%d", key.Entries[i].ArmID, key.Entries[i].EditionID, key.Entries[i].PlacementRank)
		if seenKeyRank[rk] {
			return fmt.Errorf("unblind key has duplicate placement rank for arm %q edition %q", key.Entries[i].ArmID, key.Entries[i].EditionID)
		}
		seenKeyRank[rk] = true
		if strings.Contains(packet.Items[i].BlindItemID, key.Entries[i].ArmID) ||
			strings.Contains(packet.Items[i].BlindItemID, key.Entries[i].ItemKey) {
			return fmt.Errorf("blind_item_id %q leaked arm or item identity", packet.Items[i].BlindItemID)
		}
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
		a.citationSupported == b.citationSupported &&
		a.falseMerge == b.falseMerge
}

// AuditBlindLabels validates blind label isolation, enforces pre-unblinding
// dispute resolution, reports missing observations explicitly, enforces the
// minimum informative sample gate, and computes factual per-arm counts strictly
// from resolved blind labels (zero synthetic scoring).
func AuditBlindLabels(packet BlindPacket, key UnblindKey, sub BlindLabelSubmission) (LabelAuditReport, error) {
	if err := VerifyBlindPacketIsolation(packet, key); err != nil {
		return LabelAuditReport{}, err
	}
	if sub.PacketSHA256 != packet.PacketSHA256 {
		return LabelAuditReport{}, fmt.Errorf("submission packet_sha256 %q does not match packet %q", sub.PacketSHA256, packet.PacketSHA256)
	}
	unblindedAt, err := parseStrictTime(sub.UnblindedAt)
	if err != nil {
		return LabelAuditReport{}, fmt.Errorf("unblinded_at: %w", err)
	}
	if strings.TrimSpace(sub.Rubric.RubricVersion) == "" {
		return LabelAuditReport{}, fmt.Errorf("rubric_version is required")
	}
	if sub.Rubric.MinInformativeSample <= 0 {
		return LabelAuditReport{}, fmt.Errorf("rubric min_informative_sample must be >= 1")
	}
	if len(sub.Rubric.AllowedSections) == 0 {
		return LabelAuditReport{}, fmt.Errorf("rubric allowed_sections must be non-empty")
	}
	allowedSections := map[string]bool{}
	for _, s := range sub.Rubric.AllowedSections {
		sn := strings.ToLower(strings.TrimSpace(s))
		if sn == "" {
			return LabelAuditReport{}, fmt.Errorf("rubric allowed_sections contains empty section")
		}
		allowedSections[sn] = true
	}

	keyByBlindID := make(map[string]UnblindKeyEntry, len(key.Entries))
	for _, e := range key.Entries {
		keyByBlindID[e.BlindItemID] = e
	}

	labelsByItem := map[string][]resolvedJudgment{}
	seenPair := map[string]bool{}
	for _, lbl := range sub.Labels {
		if _, ok := keyByBlindID[lbl.BlindItemID]; !ok {
			return LabelAuditReport{}, fmt.Errorf("label references unknown blind_item_id %q", lbl.BlindItemID)
		}
		labeler := strings.TrimSpace(lbl.LabelerID)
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
	}

	resolutionsByItem := map[string]resolvedJudgment{}
	for _, res := range sub.Resolutions {
		if _, ok := keyByBlindID[res.BlindItemID]; !ok {
			return LabelAuditReport{}, fmt.Errorf("dispute resolution references unknown blind_item_id %q", res.BlindItemID)
		}
		if _, dup := resolutionsByItem[res.BlindItemID]; dup {
			return LabelAuditReport{}, fmt.Errorf("duplicate dispute resolution for %q", res.BlindItemID)
		}
		if strings.TrimSpace(res.ResolvedBy) == "" || strings.TrimSpace(res.Rationale) == "" {
			return LabelAuditReport{}, fmt.Errorf("dispute resolution for %q requires resolved_by and rationale", res.BlindItemID)
		}
		if !res.ResolvedBeforeUnblinding {
			return LabelAuditReport{}, fmt.Errorf("dispute for %q was not marked resolved_before_unblinding", res.BlindItemID)
		}
		resAt, err := parseStrictTime(res.ResolvedAt)
		if err != nil {
			return LabelAuditReport{}, fmt.Errorf("dispute resolution for %q resolved_at: %w", res.BlindItemID, err)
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

	for _, it := range packet.Items {
		judgments := labelsByItem[it.BlindItemID]
		if len(judgments) == 0 {
			return LabelAuditReport{}, fmt.Errorf("blind item %q has zero labels", it.BlindItemID)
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
			Schema:              LabelAuditSchema,
			Scope:               packet.Scope,
			ManifestSHA256:      packet.ManifestSHA256,
			PacketSHA256:        packet.PacketSHA256,
			RubricVersion:       sub.Rubric.RubricVersion,
			MinRequiredSample:   sub.Rubric.MinInformativeSample,
			DisputesTotal:       disputesTotal,
			DisputesResolved:    disputesResolved,
			UnresolvedDisputes:  unresolvedDisputes,
			MissingObservations: missingCount,
		}, fmt.Errorf("cannot unblind: %d unresolved inter-labeler dispute(s)", unresolvedDisputes)
	}

	// Unblind only AFTER all disputes are verified resolved before unblinding.
	// Group observed items by (arm, incident) so redundant-opening counts are
	// strictly invariant to blind_item_id salt order.
	allInformativeIncidents := map[string]bool{}
	armIncidentJudgments := map[string]map[string][]resolvedJudgment{}
	armMetrics := map[string]*ArmLabelMetrics{}

	for _, e := range key.Entries {
		m := armMetrics[e.ArmID]
		if m == nil {
			m = &ArmLabelMetrics{ArmID: e.ArmID}
			armMetrics[e.ArmID] = m
			armIncidentJudgments[e.ArmID] = map[string][]resolvedJudgment{}
		}
		m.PublicationsCount++
		j := finalByItem[e.BlindItemID]
		if j.missing {
			m.MissingObservations++
			continue
		}
		allInformativeIncidents[j.incidentID] = true
		armIncidentJudgments[e.ArmID][j.incidentID] = append(armIncidentJudgments[e.ArmID][j.incidentID], j)
		if j.falseMerge {
			m.FalseMergeFlags++
		}
		if j.leadWorthy {
			m.LeadWorthyTotal++
			if e.PlacementRank <= 10 {
				m.LeadWorthyInTop10++
			}
		}
		if e.PrimarySection == j.primarySection {
			m.PrimarySectionMatches++
		} else {
			m.PrimarySectionErrors++
		}
		if j.citationSupported {
			m.CitationSupportedCount++
		} else {
			m.CitationUnsupportedCount++
		}
	}

	armsOut := make(map[string]ArmLabelMetrics, len(armMetrics))
	for armID, m := range armMetrics {
		incMap := armIncidentJudgments[armID]
		m.DistinctIncidentsCovered = len(incMap)
		for _, group := range incMap {
			if len(group) <= 1 {
				continue
			}
			validAngles := 0
			invalidAngles := 0
			for _, j := range group {
				if j.separateAngleValid {
					validAngles++
				} else {
					invalidAngles++
				}
			}
			if validAngles == 0 {
				m.RedundantOpenings += len(group) - 1
			} else {
				m.RedundantOpenings += invalidAngles
			}
		}
		armsOut[armID] = *m
	}

	informative := len(allInformativeIncidents)
	adequate := informative >= sub.Rubric.MinInformativeSample
	report := LabelAuditReport{
		Schema:              LabelAuditSchema,
		Scope:               packet.Scope,
		ManifestSHA256:      packet.ManifestSHA256,
		PacketSHA256:        packet.PacketSHA256,
		RubricVersion:       sub.Rubric.RubricVersion,
		InformativeSample:   informative,
		MinRequiredSample:   sub.Rubric.MinInformativeSample,
		SampleAdequate:      adequate,
		DisputesTotal:       disputesTotal,
		DisputesResolved:    disputesResolved,
		UnresolvedDisputes:  0,
		MissingObservations: missingCount,
		Arms:                armsOut,
	}
	if !adequate {
		return report, fmt.Errorf("inadequate informative sample: got %d distinct observed incidents, minimum required is %d (missing observations: %d)", informative, sub.Rubric.MinInformativeSample, missingCount)
	}
	return report, nil
}
