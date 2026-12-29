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
// desk, and trajectory metadata, binds the pre-frozen rubric, and produces a
// separate sealed UnblindKey. Every cited capture is checked against verified
// visibility at that edition cutoff so future citations are refused.
func BuildBlindPacket(manifest Manifest, canonicalIntake []byte, arms []ArmEditionOutput, saltHex string) (BlindPacket, UnblindKey, error) {
	if err := VerifyManifest(manifest, canonicalIntake); err != nil {
		return BlindPacket{}, UnblindKey{}, fmt.Errorf("verify manifest for blind packet: %w", err)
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
			storyID := strings.TrimSpace(it.StoryID)
			if storyID == "" {
				storyID = itemKey
			}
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
				StoryID:        storyID,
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
		Rubric:         manifest.Rubric,
		RubricSHA256:   manifest.RubricSHA256,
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

// VerifyBlindPacketIsolation checks packet/key digests, rubric digest, exact
// blind_item_id format, strict blind-ID sorting, and 1-to-1 bijection without
// running false-positive substring checks on article prose or short IDs.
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
	if !isValidHexSHA(packet.PacketSHA256, 64) || !isValidHexSHA(key.KeySHA256, 64) || !isValidHexSHA(packet.RubricSHA256, 64) {
		return fmt.Errorf("missing or malformed packet/key/rubric digest")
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
	// Structural schema check: re-decoding with DisallowUnknownFields guarantees
	// no forbidden metadata keys (arm_id, placement_rank, score, etc.) exist.
	if _, err := ParseBlindPacketJSON(pRaw); err != nil {
		return fmt.Errorf("blind packet failed strict schema verification: %w", err)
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
	for i := range packet.Items {
		bid := packet.Items[i].BlindItemID
		if !isValidBlindItemID(bid) {
			return fmt.Errorf("invalid blind_item_id format %q", bid)
		}
		if i > 0 && bid <= packet.Items[i-1].BlindItemID {
			return fmt.Errorf("blind packet items are not strictly ordered by blind_item_id")
		}
		entry := key.Entries[i]
		if bid != entry.BlindItemID {
			return fmt.Errorf("blind packet / unblind key mismatch at index %d", i)
		}
		if strings.TrimSpace(entry.ArmID) == "" || strings.TrimSpace(entry.ItemKey) == "" || strings.TrimSpace(entry.StoryID) == "" || strings.TrimSpace(entry.EditionID) == "" {
			return fmt.Errorf("unblind key entry %q has missing identity fields", bid)
		}
		if entry.PlacementRank <= 0 {
			return fmt.Errorf("unblind key entry %q has non-positive placement_rank", bid)
		}
		rk := fmt.Sprintf("%s\x00%s\x00%d", entry.ArmID, entry.EditionID, entry.PlacementRank)
		if seenKeyRank[rk] {
			return fmt.Errorf("unblind key has duplicate placement rank for arm %q edition %q", entry.ArmID, entry.EditionID)
		}
		seenKeyRank[rk] = true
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
	if !isValidHexSHA(report.ReportSHA256, 64) {
		return fmt.Errorf("label audit report_sha256 is missing or malformed")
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

// AuditBlindLabels verifies manifest+intake, packet/key isolation, and strict
// pre-frozen rubric binding, enforces >= MinLabelersPerItem independent
// annotators per item and pre-unblinding dispute resolution (including
// secondary_sections), reports missing observations explicitly, enforces the
// minimum informative sample gate, and computes trustworthy factual per-arm
// counts and continuing-story lineage without any synthetic editorial scorer.
func AuditBlindLabels(manifest Manifest, canonicalIntake []byte, packet BlindPacket, key UnblindKey, sub BlindLabelSubmission) (LabelAuditReport, error) {
	if err := VerifyManifest(manifest, canonicalIntake); err != nil {
		return LabelAuditReport{}, fmt.Errorf("verify manifest for label audit: %w", err)
	}
	if err := VerifyBlindPacketIsolation(packet, key); err != nil {
		return LabelAuditReport{}, err
	}
	if packet.ManifestSHA256 != manifest.ManifestSHA256 || packet.Scope != manifest.Scope {
		return LabelAuditReport{}, fmt.Errorf("blind packet does not match frozen manifest")
	}
	if packet.RubricSHA256 != manifest.RubricSHA256 {
		return LabelAuditReport{}, fmt.Errorf("blind packet rubric does not match frozen manifest rubric")
	}
	if sub.PacketSHA256 != packet.PacketSHA256 {
		return LabelAuditReport{}, fmt.Errorf("submission packet_sha256 %q does not match packet %q", sub.PacketSHA256, packet.PacketSHA256)
	}
	unblindedAt, err := parseStrictTime(sub.UnblindedAt)
	if err != nil {
		return LabelAuditReport{}, fmt.Errorf("unblinded_at: %w", err)
	}
	normSubRubric, err := normalizeRubric(sub.Rubric, manifest.WindowClass == WindowHoldout7D)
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

	allowedSections := map[string]bool{}
	for _, s := range manifest.Rubric.AllowedSections {
		allowedSections[s] = true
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
	// Group observed items by (arm, incident, story_id) for continuing-story
	// lineage, and by (arm, edition, incident) for same-edition duplicate counts,
	// ensuring every metric is strictly invariant to blind_item_id salt order.
	allInformativeIncidents := map[string]bool{}
	allLeadWorthyIncidents := map[string]bool{}

	type storyAngleSummary struct {
		anyValidSeparateAngle bool
	}
	armIncidentStories := map[string]map[string]map[string]*storyAngleSummary{}
	armEditionIncident := map[string]map[string]map[string][]resolvedJudgment{}
	armCorrectIncidents := map[string]map[string]bool{}
	armLeadWorthyCovered := map[string]map[string]bool{}
	armLeadWorthyTop10 := map[string]map[string]bool{}
	armLeadWorthyCorrectTop10 := map[string]map[string]bool{}
	armMetrics := map[string]*ArmLabelMetrics{}

	for _, e := range key.Entries {
		m := armMetrics[e.ArmID]
		if m == nil {
			m = &ArmLabelMetrics{ArmID: e.ArmID}
			armMetrics[e.ArmID] = m
			armIncidentStories[e.ArmID] = map[string]map[string]*storyAngleSummary{}
			armEditionIncident[e.ArmID] = map[string]map[string][]resolvedJudgment{}
			armCorrectIncidents[e.ArmID] = map[string]bool{}
			armLeadWorthyCovered[e.ArmID] = map[string]bool{}
			armLeadWorthyTop10[e.ArmID] = map[string]bool{}
			armLeadWorthyCorrectTop10[e.ArmID] = map[string]bool{}
		}
		m.PublicationsCount++
		j := finalByItem[e.BlindItemID]
		if j.missing {
			m.MissingObservations++
			continue
		}
		allInformativeIncidents[j.incidentID] = true
		if armIncidentStories[e.ArmID][j.incidentID] == nil {
			armIncidentStories[e.ArmID][j.incidentID] = map[string]*storyAngleSummary{}
		}
		stSum := armIncidentStories[e.ArmID][j.incidentID][e.StoryID]
		if stSum == nil {
			stSum = &storyAngleSummary{}
			armIncidentStories[e.ArmID][j.incidentID][e.StoryID] = stSum
		}
		if j.separateAngleValid {
			stSum.anyValidSeparateAngle = true
		}

		if armEditionIncident[e.ArmID][e.EditionID] == nil {
			armEditionIncident[e.ArmID][e.EditionID] = map[string][]resolvedJudgment{}
		}
		armEditionIncident[e.ArmID][e.EditionID][j.incidentID] = append(armEditionIncident[e.ArmID][e.EditionID][j.incidentID], j)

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

		correctlyCovered := !j.falseMerge && j.citationSupported && sectionMatch
		if correctlyCovered {
			armCorrectIncidents[e.ArmID][j.incidentID] = true
		}

		if j.leadWorthy {
			allLeadWorthyIncidents[j.incidentID] = true
			armLeadWorthyCovered[e.ArmID][j.incidentID] = true
			if e.PlacementRank <= 10 {
				armLeadWorthyTop10[e.ArmID][j.incidentID] = true
				if correctlyCovered {
					armLeadWorthyCorrectTop10[e.ArmID][j.incidentID] = true
				}
			}
		}
	}

	armsOut := make(map[string]ArmLabelMetrics, len(armMetrics))
	for armID, m := range armMetrics {
		incMap := armIncidentStories[armID]
		m.DistinctIncidentsPublished = len(incMap)
		m.DistinctCorrectlyCoveredIncidents = len(armCorrectIncidents[armID])
		m.LeadWorthyIncidentsCovered = len(armLeadWorthyCovered[armID])
		m.LeadWorthyIncidentsInTop10 = len(armLeadWorthyTop10[armID])
		m.LeadWorthyCorrectlyCoveredInTop10 = len(armLeadWorthyCorrectTop10[armID])

		// Continuing-story lineage: multiple editions of the same StoryID count
		// as one story (0 redundant openings); distinct StoryIDs on the same
		// incident without valid separate angles count as redundant openings.
		for _, stories := range incMap {
			if len(stories) <= 1 {
				continue
			}
			validAngles := 0
			invalidAngles := 0
			for _, st := range stories {
				if st.anyValidSeparateAngle {
					validAngles++
				} else {
					invalidAngles++
				}
			}
			if validAngles == 0 {
				m.RedundantOpenings += len(stories) - 1
			} else {
				m.RedundantOpenings += invalidAngles
			}
		}

		// Same-edition duplicates: multiple items for the same incident within
		// one edition without valid separate angles.
		for _, edIncMap := range armEditionIncident[armID] {
			for _, group := range edIncMap {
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
					m.SameEditionDuplicateOpenings += len(group) - 1
				} else {
					m.SameEditionDuplicateOpenings += invalidAngles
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
