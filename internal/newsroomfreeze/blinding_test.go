package newsroomfreeze

import (
	"encoding/json"
	"strings"
	"testing"
)

func boolPtr(v bool) *bool { return &v }

func TestBlindPacketIsolationAndLabelAudit(t *testing.T) {
	stream := makeValid7DayIntake(t)
	m, canon, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("FreezeIntake failed: %v", err)
	}

	arms := []ArmEditionOutput{
		{
			ArmID:     "b", // Blocker #7 regression: short ArmID "b" must NOT fail isolation!
			EditionID: "ed-day-1",
			Items: []ArmStoryItem{
				{
					ItemKey:        "1", // Blocker #7 regression: short ItemKey "1" must NOT fail isolation!
					StoryID:        "story-base-geneva",
					PlacementRank:  1,
					IsLead:         true,
					PrimarySection: "world",
					Title:          "Geneva talks open after morning dispatch",
					Body:           `Verified quote from report: {"score": 112, "arm_id": "literal-in-prose"}`, // Blocker #7: prose quoting JSON must NOT fail!
					CitedCaptures:  []string{"cap-d1-a"},
					ModelVersion:   "iceman-contributor-free",
				},
				{
					ItemKey:        "pub-base-2",
					StoryID:        "story-base-geneva-dup",
					PlacementRank:  11,
					IsLead:         false,
					PrimarySection: "sports",
					Title:          "Duplicate Geneva morning dispatch",
					Body:           "Redundant opening on the same Geneva event.",
					CitedCaptures:  []string{"cap-d1-a"},
					ModelVersion:   "iceman-contributor-free",
				},
			},
		},
		{
			ArmID:     "arm-candidate-beta",
			EditionID: "ed-day-1",
			Items: []ArmStoryItem{
				{
					ItemKey:        "pub-cand-1",
					StoryID:        "story-cand-geneva",
					PlacementRank:  1,
					IsLead:         true,
					PrimarySection: "world",
					Title:          "Geneva talks open with continuing account",
					Body:           "Continuing beat account citing morning dispatch.",
					CitedCaptures:  []string{"cap-d1-a"},
					ModelVersion:   "us.anthropic.claude-haiku-5-5",
				},
			},
		},
		{
			// Secondary #1 regression: continuing revision of the SAME StoryID on day 2
			// must NOT be counted as a redundant opening!
			ArmID:     "arm-candidate-beta",
			EditionID: "ed-day-2",
			Items: []ArmStoryItem{
				{
					ItemKey:        "pub-cand-1-rev2",
					StoryID:        "story-cand-geneva",
					PlacementRank:  1,
					IsLead:         true,
					PrimarySection: "world",
					Title:          "Geneva talks enter second day",
					Body:           "Continuing revision updating Geneva account.",
					CitedCaptures:  []string{"cap-d1-a", "cap-d2-a"},
					ModelVersion:   "us.anthropic.claude-haiku-5-5",
				},
			},
		},
	}

	salt := "0123456789abcdef0123456789abcdef"
	packet, key, commitment, err := BuildBlindPacket(m, canon, arms, salt)
	if err != nil {
		t.Fatalf("BuildBlindPacket failed: %v", err)
	}
	if err := VerifyBlindPacketIsolation(packet, key); err != nil {
		t.Fatalf("VerifyBlindPacketIsolation failed: %v", err)
	}
	if err := VerifyBlindCustodyCommitment(commitment, m, packet, key); err != nil {
		t.Fatalf("VerifyBlindCustodyCommitment failed: %v", err)
	}
	// Packet JSON must NOT carry arm/placement/model metadata fields.
	packetRaw, _ := json.Marshal(packet)
	packetStr := string(packetRaw)
	for _, secret := range []string{
		"arm-candidate-beta", "pub-base-2", "pub-cand-1",
		"iceman-contributor-free", "claude-haiku", `"placement_rank"`, `"is_lead"`, `"primary_section"`,
	} {
		if strings.Contains(packetStr, secret) {
			t.Fatalf("blind packet leaked %q: %s", secret, packetStr)
		}
	}
	if len(packet.Items) != 4 {
		t.Fatalf("blind items = %d, want 4", len(packet.Items))
	}

	itemByKey := map[string]string{}
	for _, entry := range key.Entries {
		itemByKey[entry.ItemKey] = entry.BlindItemID
	}

	bBase1 := itemByKey["1"]
	bBase2 := itemByKey["pub-base-2"]
	bCand1 := itemByKey["pub-cand-1"]
	bCand2 := itemByKey["pub-cand-1-rev2"]

	labels := []BlindLabel{
		// Main story on inc-geneva-1 (separate_angle_valid: false).
		{BlindItemID: bBase1, LabelerID: "ann-1", IncidentID: "inc-geneva-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", SecondarySections: []string{"europe"}, CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		{BlindItemID: bBase1, LabelerID: "ann-2", IncidentID: "inc-geneva-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", SecondarySections: []string{"europe"}, CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},

		// pub-base-2: dispute on separate_angle_valid, resolved BEFORE sealing/unblinding as false (redundant opening).
		{BlindItemID: bBase2, LabelerID: "ann-1", IncidentID: "inc-geneva-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(false), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		{BlindItemID: bBase2, LabelerID: "ann-2", IncidentID: "inc-geneva-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(false), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},

		// pub-cand-1 & pub-cand-1-rev2: continuing story across day 1 & day 2 (same StoryID).
		{BlindItemID: bCand1, LabelerID: "ann-1", IncidentID: "inc-geneva-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		{BlindItemID: bCand1, LabelerID: "ann-2", IncidentID: "inc-geneva-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		{BlindItemID: bCand2, LabelerID: "ann-1", IncidentID: "inc-geneva-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		{BlindItemID: bCand2, LabelerID: "ann-2", IncidentID: "inc-geneva-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
	}
	disputes := []DisputeResolution{{
		BlindItemID:              bBase2,
		ResolvedBy:               "adjudicator-1",
		ResolvedAt:               "2026-12-28T10:00:00Z",
		ResolvedBeforeUnblinding: true,
		Rationale:                "Repeats the same morning dispatch with no new angle.",
		IncidentID:               "inc-geneva-1",
		SeparateAngleValid:       boolPtr(false),
		LeadWorthy:               boolPtr(false),
		PrimarySection:           "world",
		CitationSupported:        boolPtr(true),
		FalseMerge:               boolPtr(false),
	}}

	sub := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels:       labels,
		Resolutions:  disputes,
	}
	receipt, err := SealBlindLabels(m, canon, packet, commitment, sub, "2026-12-28T11:00:00Z")
	if err != nil {
		t.Fatalf("SealBlindLabels failed: %v", err)
	}

	report, err := AuditBlindLabels(m, canon, packet, key, commitment, receipt, sub)
	if err != nil {
		t.Fatalf("AuditBlindLabels failed: %v", err)
	}
	if err := VerifyLabelAuditReport(report, m); err != nil {
		t.Fatalf("VerifyLabelAuditReport failed: %v", err)
	}
	// DeepSeek #4 regression: lowering MinInformativeSample or altering Rubric after freeze MUST fail!
	alteredRubricSub := sub
	alteredRubricSub.Rubric.MinInformativeSample = 99
	if _, err := AuditBlindLabels(m, canon, packet, key, commitment, receipt, alteredRubricSub); err == nil {
		t.Fatal("AuditBlindLabels accepted submission whose rubric differs from frozen manifest rubric")
	}
	if !report.SampleAdequate || report.TotalLeadWorthyIncidents != 1 || report.MinLabelersPerItemObserved != 2 {
		t.Fatalf("unexpected report header: %+v", report)
	}
	if report.DisputesResolved != 1 || report.UnresolvedDisputes != 0 {
		t.Fatalf("disputes resolved=%d unresolved=%d, want 1/0", report.DisputesResolved, report.UnresolvedDisputes)
	}
	baseMetrics := report.Arms["b"]
	// Arm "b" has 1 clean item + 1 wrong-section duplicate on inc-geneva-1 -> clean-only=0, ever-clean=1!
	if baseMetrics.RedundantOpenings != 1 || baseMetrics.SameEditionDuplicateOpenings != 1 || baseMetrics.PrimarySectionErrors != 1 || baseMetrics.DistinctCorrectlyCoveredIncidents != 0 || baseMetrics.DistinctEverCleanIncidents != 1 || baseMetrics.LeadChoicesCount != 1 || baseMetrics.LeadChoicesWorthyCount != 1 {
		t.Fatalf("unexpected baseline metrics: %+v", baseMetrics)
	}
	candMetrics := report.Arms["arm-candidate-beta"]
	// Same StoryID across two editions = 0 redundant openings, distinct LeadWorthyIncidentsInTop10 = 1, clean-only = 1.
	if candMetrics.RedundantOpenings != 0 || candMetrics.SameEditionDuplicateOpenings != 0 || candMetrics.LeadWorthyIncidentsInTop10 != 1 || candMetrics.DistinctCorrectlyCoveredIncidents != 1 || candMetrics.DistinctEverCleanIncidents != 1 || candMetrics.LeadChoicesCount != 2 || candMetrics.LeadChoicesWorthyCount != 2 {
		t.Fatalf("unexpected candidate metrics: %+v", candMetrics)
	}

	// Salt-invariance across 20 distinct salts with 2 labelers per item.
	for i := 0; i < 20; i++ {
		altSalt := "fedcba9876543210fedcba98765432" + string([]byte{'0' + byte(i/10), '0' + byte(i%10)})
		p2, k2, c2, err := BuildBlindPacket(m, canon, arms, altSalt)
		if err != nil {
			t.Fatalf("salt %d BuildBlindPacket: %v", i, err)
		}
		remap := map[string]string{}
		for _, e := range k2.Entries {
			remap[e.ItemKey] = e.BlindItemID
		}
		var lbls2 []BlindLabel
		for _, pair := range []struct {
			k   string
			sep bool
			lw  bool
			sec []string
		}{
			{"1", false, true, []string{"europe"}},
			{"pub-base-2", false, false, nil},
			{"pub-cand-1", false, true, nil},
			{"pub-cand-1-rev2", false, true, nil},
		} {
			for _, ann := range []string{"ann-1", "ann-2"} {
				lbls2 = append(lbls2, BlindLabel{
					BlindItemID: remap[pair.k], LabelerID: ann, IncidentID: "inc-geneva-1",
					SeparateAngleValid: boolPtr(pair.sep), LeadWorthy: boolPtr(pair.lw),
					PrimarySection: "world", SecondarySections: pair.sec,
					CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
				})
			}
		}
		sub2 := BlindLabelSubmission{
			PacketSHA256: p2.PacketSHA256,
			UnblindedAt:  "2026-12-28T12:00:00Z",
			Rubric:       sub.Rubric,
			Labels:       lbls2,
		}
		rcpt2, err := SealBlindLabels(m, canon, p2, c2, sub2, "2026-12-28T11:00:00Z")
		if err != nil {
			t.Fatalf("salt %d SealBlindLabels: %v", i, err)
		}
		rep2, err := AuditBlindLabels(m, canon, p2, k2, c2, rcpt2, sub2)
		if err != nil {
			t.Fatalf("salt %d AuditBlindLabels: %v", i, err)
		}
		if rep2.Arms["b"] != baseMetrics || rep2.Arms["arm-candidate-beta"] != candMetrics {
			t.Fatalf("salt %d changed arm metrics: got %+v vs want %+v / %+v", i, rep2.Arms, baseMetrics, candMetrics)
		}
	}
}

func TestCorrectlyCoveredDenominatorExcludesFalseMergesUnsupportedAndWrongSection(t *testing.T) {
	// Blocker #4 regression: false_merge, citation_supported=false, or wrong primary_section
	// must NEVER increment DistinctCorrectlyCoveredIncidents.
	stream := makeValid7DayIntake(t)
	m, canon, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("FreezeIntake: %v", err)
	}
	arms := []ArmEditionOutput{
		{
			ArmID: "arm-bad", EditionID: "ed-day-1",
			Items: []ArmStoryItem{
				{ItemKey: "k-false-merge", StoryID: "s-fm", PlacementRank: 1, IsLead: true, PrimarySection: "world", Title: "FM", Body: "Merged two incidents", CitedCaptures: []string{"cap-d1-a"}},
				{ItemKey: "k-unsupp", StoryID: "s-unsupp", PlacementRank: 2, PrimarySection: "world", Title: "Unsupp", Body: "Unsupported claim", CitedCaptures: []string{"cap-d1-a"}},
				{ItemKey: "k-wrong-sec", StoryID: "s-sec", PlacementRank: 3, PrimarySection: "sports", Title: "WrongSec", Body: "Filed under sports", CitedCaptures: []string{"cap-d1-a"}},
				{ItemKey: "k-good", StoryID: "s-good", PlacementRank: 4, PrimarySection: "world", Title: "Good", Body: "Correctly covered", CitedCaptures: []string{"cap-d1-a"}},
			},
		},
	}
	pkt, key, comm, err := BuildBlindPacket(m, canon, arms, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("BuildBlindPacket: %v", err)
	}
	byKey := map[string]string{}
	for _, e := range key.Entries {
		byKey[e.ItemKey] = e.BlindItemID
	}
	var lbls []BlindLabel
	addBoth := func(key, inc string, sup, fm bool) {
		for _, ann := range []string{"a1", "a2"} {
			lbls = append(lbls, BlindLabel{
				BlindItemID: byKey[key], LabelerID: ann, IncidentID: inc,
				SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true),
				PrimarySection: "world", CitationSupported: boolPtr(sup), FalseMerge: boolPtr(fm),
			})
		}
	}
	addBoth("k-false-merge", "inc-1", true, true)
	addBoth("k-unsupp", "inc-2", false, false)
	addBoth("k-wrong-sec", "inc-3", true, false)
	addBoth("k-good", "inc-4", true, false)

	sub := BlindLabelSubmission{
		PacketSHA256: pkt.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels:       lbls,
	}
	rcpt, err := SealBlindLabels(m, canon, pkt, comm, sub, "2026-12-28T11:00:00Z")
	if err != nil {
		t.Fatalf("SealBlindLabels: %v", err)
	}
	rep, err := AuditBlindLabels(m, canon, pkt, key, comm, rcpt, sub)
	if err != nil {
		t.Fatalf("AuditBlindLabels: %v", err)
	}
	got := rep.Arms["arm-bad"]
	if got.DistinctIncidentsPublished != 4 {
		t.Fatalf("DistinctIncidentsPublished = %d, want 4", got.DistinctIncidentsPublished)
	}
	if got.DistinctCorrectlyCoveredIncidents != 1 {
		t.Fatalf("DistinctCorrectlyCoveredIncidents = %d, want 1 (only inc-4)", got.DistinctCorrectlyCoveredIncidents)
	}
	if got.LeadWorthyCorrectlyCoveredInTop10 != 1 {
		t.Fatalf("LeadWorthyCorrectlyCoveredInTop10 = %d, want 1", got.LeadWorthyCorrectlyCoveredInTop10)
	}
}

func TestBlindLabelRefusals(t *testing.T) {
	stream := makeValid7DayIntake(t)
	m, canon, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("FreezeIntake failed: %v", err)
	}
	arms := []ArmEditionOutput{
		{
			ArmID: "arm-a", EditionID: "ed-day-1",
			Items: []ArmStoryItem{{ItemKey: "k1", StoryID: "s1", PlacementRank: 1, IsLead: true, PrimarySection: "world", Title: "Title", Body: "Body", CitedCaptures: []string{"cap-d1-a"}}},
		},
	}

	// Blocker #2 regression: tampered manifest edition digests MUST be refused by BuildBlindPacket!
	tamperedM := m
	tamperedEds := append([]ManifestEdition(nil), m.Editions...)
	tamperedEds[0].NewVisibleCaptureDigests = append(append([]string(nil), tamperedEds[0].NewVisibleCaptureDigests...), captureVisibilityDigest(m.Scope, "cap-d7-a"))
	tamperedM.Editions = tamperedEds
	if _, _, _, err := BuildBlindPacket(tamperedM, canon, []ArmEditionOutput{{
		ArmID: "arm-a", EditionID: "ed-day-1",
		Items: []ArmStoryItem{{ItemKey: "k-future", PlacementRank: 1, PrimarySection: "world", Title: "T", Body: "B", CitedCaptures: []string{"cap-d7-a"}}},
	}}, "0123456789abcdef0123456789abcdef"); err == nil {
		t.Fatal("BuildBlindPacket accepted tampered manifest edition digests")
	}

	packet, key, commitment, err := BuildBlindPacket(m, canon, arms, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("BuildBlindPacket failed: %v", err)
	}
	bid := packet.Items[0].BlindItemID
	makeReceiptFor := func(sub BlindLabelSubmission) BlindLabelCustodyReceipt {
		subSHA, _ := ComputeBlindSubmissionSHA256(sub, true)
		r := BlindLabelCustodyReceipt{
			Schema:           LabelCustodySchema,
			Scope:            m.Scope,
			ManifestSHA256:   m.ManifestSHA256,
			PacketSHA256:     packet.PacketSHA256,
			KeySHA256:        commitment.KeySHA256,
			CommitmentSHA256: commitment.CommitmentSHA256,
			SubmissionSHA256: subSHA,
			SealedAt:         "2026-12-28T11:00:00Z",
			LabelCount:       len(sub.Labels),
			ResolutionCount:  len(sub.Resolutions),
		}
		raw, _ := json.Marshal(r)
		r.ReceiptSHA256 = sha256Hex(raw)
		return r
	}

	// 1. Strict parser refuses unblinded arm/placement contamination in label JSON.
	if _, err := ParseBlindLabelsJSON([]byte(`{"packet_sha256":"x","labels":[{"blind_item_id":"` + bid + `","arm_id":"arm-a"}]}`)); err == nil {
		t.Fatal("ParseBlindLabelsJSON accepted unblinded arm_id field")
	}

	// 2. Blocker #6 regression: single-labeler submission MUST be refused!
	singleLabelerSub := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels: []BlindLabel{
			{BlindItemID: bid, LabelerID: "a1", IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		},
	}
	if _, err := SealBlindLabels(m, canon, packet, commitment, singleLabelerSub, "2026-12-28T11:00:00Z"); err == nil {
		t.Fatal("SealBlindLabels accepted single-labeler submission")
	}
	if _, err := AuditBlindLabels(m, canon, packet, key, commitment, makeReceiptFor(singleLabelerSub), singleLabelerSub); err == nil {
		t.Fatal("AuditBlindLabels accepted single-labeler submission")
	}

	// 3. Blocker #5 regression: disagreement on secondary_sections MUST trigger a dispute!
	secDisputeSub := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels: []BlindLabel{
			{BlindItemID: bid, LabelerID: "a1", IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", SecondarySections: []string{"sports"}, CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			{BlindItemID: bid, LabelerID: "a2", IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", SecondarySections: []string{"europe"}, CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		},
	}
	if _, err := SealBlindLabels(m, canon, packet, commitment, secDisputeSub, "2026-12-28T11:00:00Z"); err == nil {
		t.Fatal("SealBlindLabels failed to detect secondary_sections dispute")
	}
	if rep, err := AuditBlindLabels(m, canon, packet, key, commitment, makeReceiptFor(secDisputeSub), secDisputeSub); err == nil || rep.UnresolvedDisputes != 1 {
		t.Fatalf("AuditBlindLabels failed to detect secondary_sections dispute: err=%v rep=%+v", err, rep)
	}

	// 4. Unresolved dispute blocks sealing and unblinding.
	unresolvedSub := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels: []BlindLabel{
			{BlindItemID: bid, LabelerID: "a1", IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			{BlindItemID: bid, LabelerID: "a2", IncidentID: "inc-2", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		},
	}
	if _, err := AuditBlindLabels(m, canon, packet, key, commitment, makeReceiptFor(unresolvedSub), unresolvedSub); err == nil {
		t.Fatal("AuditBlindLabels unblinded with unresolved dispute")
	}

	// 5. Dispute resolved AFTER sealing/unblinding must be refused.
	lateResolveSub := unresolvedSub
	lateResolveSub.Resolutions = []DisputeResolution{{
		BlindItemID: bid, ResolvedBy: "adj", ResolvedAt: "2026-12-28T11:30:00Z",
		ResolvedBeforeUnblinding: true, Rationale: "resolved after sealed_at 11:00Z",
		IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true),
		PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
	}}
	if _, err := AuditBlindLabels(m, canon, packet, key, commitment, makeReceiptFor(lateResolveSub), lateResolveSub); err == nil {
		t.Fatal("AuditBlindLabels accepted dispute resolved after sealed_at")
	}

	// 6. Inadequate informative sample cannot pass (frozen rubric with min=5).
	sMin5 := makeValid7DayIntake(t)
	sMin5.Rubric.MinInformativeSample = 5
	mMin5, canonMin5, err := FreezeIntake(sMin5)
	if err != nil {
		t.Fatalf("FreezeIntake(min5): %v", err)
	}
	pMin5, kMin5, cMin5, err := BuildBlindPacket(mMin5, canonMin5, arms, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("BuildBlindPacket(min5): %v", err)
	}
	bid5 := pMin5.Items[0].BlindItemID
	smallSampleSub := BlindLabelSubmission{
		PacketSHA256: pMin5.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       mMin5.Rubric,
		Labels: []BlindLabel{
			{BlindItemID: bid5, LabelerID: "a1", IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			{BlindItemID: bid5, LabelerID: "a2", IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		},
	}
	rMin5, err := SealBlindLabels(mMin5, canonMin5, pMin5, cMin5, smallSampleSub, "2026-12-28T11:00:00Z")
	if err != nil {
		t.Fatalf("SealBlindLabels(min5): %v", err)
	}
	if _, err := AuditBlindLabels(mMin5, canonMin5, pMin5, kMin5, cMin5, rMin5, smallSampleSub); err == nil {
		t.Fatal("AuditBlindLabels passed with informative sample below minimum")
	}

	// 7. Missing observation must be explicitly reported, never coerced to false.
	missingSub := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels: []BlindLabel{
			{BlindItemID: bid, LabelerID: "a1", MissingObservation: true, MissingReason: "source body unavailable offline"},
			{BlindItemID: bid, LabelerID: "a2", MissingObservation: true, MissingReason: "source body unavailable offline"},
		},
	}
	missingRcpt, err := SealBlindLabels(m, canon, packet, commitment, missingSub, "2026-12-28T11:00:00Z")
	if err != nil {
		t.Fatalf("SealBlindLabels(missing): %v", err)
	}
	rep, err := AuditBlindLabels(m, canon, packet, key, commitment, missingRcpt, missingSub)
	if err == nil {
		t.Fatal("expected sample gate refusal when only observation is missing")
	}
	if rep.MissingObservations != 1 {
		t.Fatalf("missing observations = %d, want 1", rep.MissingObservations)
	}

	// 8. Citing a capture that was not available at that edition must be refused when building blind packet.
	badArms := []ArmEditionOutput{
		{
			ArmID: "arm-a", EditionID: "ed-day-1",
			Items: []ArmStoryItem{{ItemKey: "k-future", PlacementRank: 1, PrimarySection: "world", Title: "T", Body: "B", CitedCaptures: []string{"cap-d7-a"}}},
		},
	}
	if _, _, _, err := BuildBlindPacket(m, canon, badArms, "0123456789abcdef0123456789abcdef"); err == nil {
		t.Fatal("BuildBlindPacket accepted item citing future capture past edition cutoff")
	}

	// 9. Unsolicited dispute resolution on a non-disputed item is refused.
	unsolicitedSub := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels: []BlindLabel{
			{BlindItemID: bid, LabelerID: "a1", IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			{BlindItemID: bid, LabelerID: "a2", IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		},
		Resolutions: []DisputeResolution{{
			BlindItemID: bid, ResolvedBy: "adj", ResolvedAt: "2026-12-28T10:00:00Z",
			ResolvedBeforeUnblinding: true, Rationale: "override without dispute",
			IncidentID: "inc-2", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(false),
			PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
		}},
	}
	if _, err := AuditBlindLabels(m, canon, packet, key, commitment, makeReceiptFor(unsolicitedSub), unsolicitedSub); err == nil {
		t.Fatal("AuditBlindLabels accepted dispute resolution on non-disputed item")
	}

	// 10. Missing observation with conflicting observed fields is refused.
	conflictMissing := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels: []BlindLabel{
			{BlindItemID: bid, LabelerID: "a1", MissingObservation: true, MissingReason: "missing", IncidentID: "inc-1"},
			{BlindItemID: bid, LabelerID: "a2", MissingObservation: true, MissingReason: "missing"},
		},
	}
	if _, err := AuditBlindLabels(m, canon, packet, key, commitment, makeReceiptFor(conflictMissing), conflictMissing); err == nil {
		t.Fatal("AuditBlindLabels accepted missing_observation with observed incident_id")
	}
}

func TestBlocker1OpeningLineageVsLegitimateSideAngleAndStoryIDEvasion(t *testing.T) {
	stream := makeValid7DayIntake(t)
	m, canon, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("FreezeIntake: %v", err)
	}

	// 1A: Main story (separate_angle_valid=false) + legitimate side angle (separate_angle_valid=true)
	// MUST yield RedundantOpenings=0 and SameEditionDuplicateOpenings=0.
	armsLegit := []ArmEditionOutput{
		{
			ArmID: "arm-legit", EditionID: "ed-day-1",
			Items: []ArmStoryItem{
				{ItemKey: "k-main", StoryID: "s-main", PlacementRank: 1, IsLead: true, PrimarySection: "world", Title: "Main", Body: "Main story", CitedCaptures: []string{"cap-d1-a"}},
				{ItemKey: "k-angle", StoryID: "s-angle", PlacementRank: 2, IsLead: false, PrimarySection: "world", Title: "Side Angle", Body: "Legitimate separate angle", CitedCaptures: []string{"cap-d1-a"}},
			},
		},
	}
	pkt, key, comm, err := BuildBlindPacket(m, canon, armsLegit, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("BuildBlindPacket(legit): %v", err)
	}
	byKey := map[string]string{}
	for _, e := range key.Entries {
		byKey[e.ItemKey] = e.BlindItemID
	}
	var lbls []BlindLabel
	for _, ann := range []string{"ann-1", "ann-2"} {
		lbls = append(lbls,
			BlindLabel{BlindItemID: byKey["k-main"], LabelerID: ann, IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			BlindLabel{BlindItemID: byKey["k-angle"], LabelerID: ann, IncidentID: "inc-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(false), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		)
	}
	subLegit := BlindLabelSubmission{
		PacketSHA256: pkt.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels:       lbls,
	}
	rcptLegit, err := SealBlindLabels(m, canon, pkt, comm, subLegit, "2026-12-28T11:00:00Z")
	if err != nil {
		t.Fatalf("SealBlindLabels(legit): %v", err)
	}
	rep, err := AuditBlindLabels(m, canon, pkt, key, comm, rcptLegit, subLegit)
	if err != nil {
		t.Fatalf("AuditBlindLabels(legit): %v", err)
	}
	got := rep.Arms["arm-legit"]
	if got.RedundantOpenings != 0 || got.SameEditionDuplicateOpenings != 0 {
		t.Fatalf("main + valid side angle falsely penalized: redundant=%d same_ed=%d (want 0/0)", got.RedundantOpenings, got.SameEditionDuplicateOpenings)
	}

	// 1B-1: Same-edition duplicate StoryID MUST be refused by BuildBlindPacket.
	armsDupStory := []ArmEditionOutput{
		{
			ArmID: "arm-evade", EditionID: "ed-day-1",
			Items: []ArmStoryItem{
				{ItemKey: "k1", StoryID: "s1", PlacementRank: 1, IsLead: true, PrimarySection: "world", Title: "T1", Body: "B1", CitedCaptures: []string{"cap-d1-a"}},
				{ItemKey: "k2", StoryID: "s1", PlacementRank: 2, IsLead: false, PrimarySection: "world", Title: "T2", Body: "B2", CitedCaptures: []string{"cap-d1-a"}},
			},
		},
	}
	if _, _, _, err := BuildBlindPacket(m, canon, armsDupStory, "0123456789abcdef0123456789abcdef"); err == nil {
		t.Fatal("BuildBlindPacket accepted duplicate StoryID in same arm/edition")
	}

	// 1B-2: One separate_angle_valid=true in ed-day-1 MUST NOT poison s-angle when ed-day-2 turns false.
	armsPoison := []ArmEditionOutput{
		{
			ArmID: "arm-poison", EditionID: "ed-day-1",
			Items: []ArmStoryItem{
				{ItemKey: "k-main-1", StoryID: "s-main", PlacementRank: 1, IsLead: true, PrimarySection: "world", Title: "Main", Body: "Main", CitedCaptures: []string{"cap-d1-a"}},
				{ItemKey: "k-side-1", StoryID: "s-side", PlacementRank: 2, PrimarySection: "world", Title: "Side 1", Body: "Valid side", CitedCaptures: []string{"cap-d1-a"}},
			},
		},
		{
			ArmID: "arm-poison", EditionID: "ed-day-2",
			Items: []ArmStoryItem{
				{ItemKey: "k-side-2", StoryID: "s-side", PlacementRank: 1, PrimarySection: "world", Title: "Side 2", Body: "Now redundant rewrite", CitedCaptures: []string{"cap-d2-a"}},
			},
		},
	}
	pktP, keyP, commP, err := BuildBlindPacket(m, canon, armsPoison, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("BuildBlindPacket(poison): %v", err)
	}
	byKeyP := map[string]string{}
	for _, e := range keyP.Entries {
		byKeyP[e.ItemKey] = e.BlindItemID
	}
	var lblsP []BlindLabel
	for _, ann := range []string{"ann-1", "ann-2"} {
		lblsP = append(lblsP,
			BlindLabel{BlindItemID: byKeyP["k-main-1"], LabelerID: ann, IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			BlindLabel{BlindItemID: byKeyP["k-side-1"], LabelerID: ann, IncidentID: "inc-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(false), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			BlindLabel{BlindItemID: byKeyP["k-side-2"], LabelerID: ann, IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(false), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		)
	}
	subP := BlindLabelSubmission{
		PacketSHA256: pktP.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels:       lblsP,
	}
	rcptP, err := SealBlindLabels(m, canon, pktP, commP, subP, "2026-12-28T11:00:00Z")
	if err != nil {
		t.Fatalf("SealBlindLabels(poison): %v", err)
	}
	repP, err := AuditBlindLabels(m, canon, pktP, keyP, commP, rcptP, subP)
	if err != nil {
		t.Fatalf("AuditBlindLabels(poison): %v", err)
	}
	if repP.Arms["arm-poison"].RedundantOpenings != 1 {
		t.Fatalf("poisoned story_id history got RedundantOpenings=%d, want 1", repP.Arms["arm-poison"].RedundantOpenings)
	}

	// 1B-3: Reusing an old StoryID across another incident (inc-1 -> inc-2 -> inc-1) breaks continuing lineage.
	armsReuse := []ArmEditionOutput{
		{ArmID: "arm-reuse", EditionID: "ed-day-1", Items: []ArmStoryItem{{ItemKey: "r1", StoryID: "s-reuse", PlacementRank: 1, PrimarySection: "world", Title: "T1", Body: "B1", CitedCaptures: []string{"cap-d1-a"}}}},
		{ArmID: "arm-reuse", EditionID: "ed-day-2", Items: []ArmStoryItem{{ItemKey: "r2", StoryID: "s-reuse", PlacementRank: 1, PrimarySection: "world", Title: "T2", Body: "B2", CitedCaptures: []string{"cap-d2-a"}}}},
		{ArmID: "arm-reuse", EditionID: "ed-day-3", Items: []ArmStoryItem{{ItemKey: "r3", StoryID: "s-reuse", PlacementRank: 1, PrimarySection: "world", Title: "T3", Body: "B3", CitedCaptures: []string{"cap-d3-a"}}}},
	}
	pktR, keyR, commR, err := BuildBlindPacket(m, canon, armsReuse, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("BuildBlindPacket(reuse): %v", err)
	}
	byKeyR := map[string]string{}
	for _, e := range keyR.Entries {
		byKeyR[e.ItemKey] = e.BlindItemID
	}
	var lblsR []BlindLabel
	for _, ann := range []string{"ann-1", "ann-2"} {
		lblsR = append(lblsR,
			BlindLabel{BlindItemID: byKeyR["r1"], LabelerID: ann, IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			BlindLabel{BlindItemID: byKeyR["r2"], LabelerID: ann, IncidentID: "inc-2", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(false), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			BlindLabel{BlindItemID: byKeyR["r3"], LabelerID: ann, IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		)
	}
	subR := BlindLabelSubmission{
		PacketSHA256: pktR.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels:       lblsR,
	}
	rcptR, err := SealBlindLabels(m, canon, pktR, commR, subR, "2026-12-28T11:00:00Z")
	if err != nil {
		t.Fatalf("SealBlindLabels(reuse): %v", err)
	}
	repR, err := AuditBlindLabels(m, canon, pktR, keyR, commR, rcptR, subR)
	if err != nil {
		t.Fatalf("AuditBlindLabels(reuse): %v", err)
	}
	if repR.Arms["arm-reuse"].RedundantOpenings != 1 {
		t.Fatalf("reused StoryID across unrelated incident got RedundantOpenings=%d, want 1", repR.Arms["arm-reuse"].RedundantOpenings)
	}

	// Dissent #1: clean in ed-day-1 then dropped citation in ed-day-2 MUST NOT credit DistinctCorrectlyCoveredIncidents.
	armsDrop := []ArmEditionOutput{
		{ArmID: "arm-drop", EditionID: "ed-day-1", Items: []ArmStoryItem{{ItemKey: "d1", StoryID: "s-drop", PlacementRank: 1, IsLead: true, PrimarySection: "world", Title: "T1", Body: "B1", CitedCaptures: []string{"cap-d1-a"}}}},
		{ArmID: "arm-drop", EditionID: "ed-day-2", Items: []ArmStoryItem{{ItemKey: "d2", StoryID: "s-drop", PlacementRank: 1, IsLead: true, PrimarySection: "world", Title: "T2", Body: "B2", CitedCaptures: []string{"cap-d2-a"}}}},
	}
	pktD, keyD, commD, err := BuildBlindPacket(m, canon, armsDrop, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("BuildBlindPacket(drop): %v", err)
	}
	byKeyD := map[string]string{}
	for _, e := range keyD.Entries {
		byKeyD[e.ItemKey] = e.BlindItemID
	}
	var lblsD []BlindLabel
	for _, ann := range []string{"ann-1", "ann-2"} {
		lblsD = append(lblsD,
			BlindLabel{BlindItemID: byKeyD["d1"], LabelerID: ann, IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			BlindLabel{BlindItemID: byKeyD["d2"], LabelerID: ann, IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(false), FalseMerge: boolPtr(false)},
		)
	}
	subD := BlindLabelSubmission{
		PacketSHA256: pktD.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels:       lblsD,
	}
	rcptD, err := SealBlindLabels(m, canon, pktD, commD, subD, "2026-12-28T11:00:00Z")
	if err != nil {
		t.Fatalf("SealBlindLabels(drop): %v", err)
	}
	repD, err := AuditBlindLabels(m, canon, pktD, keyD, commD, rcptD, subD)
	if err != nil {
		t.Fatalf("AuditBlindLabels(drop): %v", err)
	}
	if repD.Arms["arm-drop"].DistinctCorrectlyCoveredIncidents != 0 || repD.Arms["arm-drop"].DistinctEverCleanIncidents != 1 {
		t.Fatalf("later citation drop got clean=%d ever=%d, want 0/1", repD.Arms["arm-drop"].DistinctCorrectlyCoveredIncidents, repD.Arms["arm-drop"].DistinctEverCleanIncidents)
	}
}

func TestBlocker2PacketKeyManifestBindingAndExternalCustodyPrecommit(t *testing.T) {
	stream := makeValid7DayIntake(t)
	m, canon, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("FreezeIntake: %v", err)
	}
	baseArms := []ArmEditionOutput{
		{
			ArmID: "arm-a", EditionID: "ed-day-1",
			Items: []ArmStoryItem{{ItemKey: "k1", StoryID: "s1", PlacementRank: 1, IsLead: true, PrimarySection: "world", Title: "T", Body: "B", CitedCaptures: []string{"cap-d1-a"}}},
		},
	}
	pkt, key, comm, err := BuildBlindPacket(m, canon, baseArms, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("BuildBlindPacket: %v", err)
	}
	reseal := func(p BlindPacket, k UnblindKey) (BlindPacket, UnblindKey, BlindCustodyCommitment) {
		p.PacketSHA256 = ""
		pRaw, _ := json.Marshal(p)
		p.PacketSHA256 = sha256Hex(pRaw)
		k.PacketSHA256 = p.PacketSHA256
		k.KeySHA256 = ""
		kRaw, _ := json.Marshal(k)
		k.KeySHA256 = sha256Hex(kRaw)
		c := BlindCustodyCommitment{
			Schema: BlindCommitmentSchema, Scope: p.Scope,
			ManifestSHA256: p.ManifestSHA256, RubricSHA256: p.RubricSHA256,
			PacketSHA256: p.PacketSHA256, KeySHA256: k.KeySHA256, ItemCount: len(p.Items),
		}
		cRaw, _ := json.Marshal(c)
		c.CommitmentSHA256 = sha256Hex(cRaw)
		return p, k, c
	}
	makeSubAndReceipt := func(p BlindPacket, c BlindCustodyCommitment) (BlindLabelSubmission, BlindLabelCustodyReceipt) {
		bid := p.Items[0].BlindItemID
		sub := BlindLabelSubmission{
			PacketSHA256: p.PacketSHA256,
			UnblindedAt:  "2026-12-28T12:00:00Z",
			Rubric:       m.Rubric,
			Labels: []BlindLabel{
				{BlindItemID: bid, LabelerID: "ann-1", IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
				{BlindItemID: bid, LabelerID: "ann-2", IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			},
		}
		subSHA, _ := ComputeBlindSubmissionSHA256(sub, true)
		r := BlindLabelCustodyReceipt{
			Schema: LabelCustodySchema, Scope: c.Scope, ManifestSHA256: c.ManifestSHA256,
			PacketSHA256: c.PacketSHA256, KeySHA256: c.KeySHA256, CommitmentSHA256: c.CommitmentSHA256,
			SubmissionSHA256: subSHA, SealedAt: "2026-12-28T11:00:00Z",
			LabelCount: len(sub.Labels), ResolutionCount: len(sub.Resolutions),
		}
		rRaw, _ := json.Marshal(r)
		r.ReceiptSHA256 = sha256Hex(rRaw)
		return sub, r
	}

	// DeepSeek #1A: Modifying UnblindKey (arm/section/rank) and recomputing its own KeySHA256
	// MUST FAIL against the external pre-labeling BlindCustodyCommitment!
	tamperedKey := key
	tamperedKey.Entries = append([]UnblindKeyEntry(nil), key.Entries...)
	tamperedKey.Entries[0].PrimarySection = "sports"
	tamperedKey.KeySHA256 = ""
	tkRaw, _ := json.Marshal(tamperedKey)
	tamperedKey.KeySHA256 = sha256Hex(tkRaw)
	subValid, rcptValid := makeSubAndReceipt(pkt, comm)
	if _, err := AuditBlindLabels(m, canon, pkt, tamperedKey, comm, rcptValid, subValid); err == nil {
		t.Fatal("AuditBlindLabels accepted self-rehashed UnblindKey differing from external BlindCustodyCommitment")
	}

	// DeepSeek #1B: Altering labels AFTER SealBlindLabels MUST FAIL against external BlindLabelCustodyReceipt!
	tamperedSub := subValid
	tamperedSub.Labels = append([]BlindLabel(nil), subValid.Labels...)
	tamperedSub.Labels[0].LeadWorthy = boolPtr(false)
	tamperedSub.Labels[1].LeadWorthy = boolPtr(false)
	if _, err := AuditBlindLabels(m, canon, pkt, key, comm, rcptValid, tamperedSub); err == nil {
		t.Fatal("AuditBlindLabels accepted labels altered after pre-unblinding custody receipt")
	}

	// 2A: Self-hashed packet/key where item.EditionID != entry.EditionID MUST fail.
	p1, k1 := pkt, key
	k1.Entries = append([]UnblindKeyEntry(nil), key.Entries...)
	k1.Entries[0].EditionID = "ed-day-2"
	p1, k1, c1 := reseal(p1, k1)
	s1, r1 := makeSubAndReceipt(p1, c1)
	if err := VerifyBlindPacketIsolation(p1, k1); err == nil {
		t.Fatal("VerifyBlindPacketIsolation accepted mismatched packet/key EditionID")
	}
	if _, err := AuditBlindLabels(m, canon, p1, k1, c1, r1, s1); err == nil {
		t.Fatal("AuditBlindLabels accepted mismatched packet/key EditionID")
	}

	// 2B: Self-hashed packet/key citing future capture cap-d7-a at ed-day-1 MUST fail AuditBlindLabels.
	p2, k2 := pkt, key
	p2.Items = append([]BlindItem(nil), pkt.Items...)
	p2.Items[0].CitedCaptures = []string{"cap-d7-a"}
	p2, k2, c2 := reseal(p2, k2)
	s2, r2 := makeSubAndReceipt(p2, c2)
	if _, err := AuditBlindLabels(m, canon, p2, k2, c2, r2, s2); err == nil {
		t.Fatal("AuditBlindLabels accepted self-hashed packet citing future capture cap-d7-a at ed-day-1")
	}

	// 2C: Self-hashed packet/key with altered EditionClock mismatching manifest MUST fail AuditBlindLabels.
	p3, k3 := pkt, key
	p3.Items = append([]BlindItem(nil), pkt.Items...)
	p3.Items[0].EditionClock = "2026-12-20T12:00:01Z"
	p3, k3, c3 := reseal(p3, k3)
	s3, r3 := makeSubAndReceipt(p3, c3)
	if _, err := AuditBlindLabels(m, canon, p3, k3, c3, r3, s3); err == nil {
		t.Fatal("AuditBlindLabels accepted self-hashed packet with altered EditionClock")
	}

	// 2D: Case-only spoofed LabelerID ("Ann-1" vs "ann-1") MUST fail.
	caseSpoof, _ := makeSubAndReceipt(pkt, comm)
	caseSpoof.Labels[1].LabelerID = "Ann-1"
	if _, err := SealBlindLabels(m, canon, pkt, comm, caseSpoof, "2026-12-28T11:00:00Z"); err == nil {
		t.Fatal("SealBlindLabels accepted case-spoofed duplicate LabelerID")
	}

	// 2E: Dispute resolved by one of the item's own labelers MUST fail.
	selfAdj, _ := makeSubAndReceipt(pkt, comm)
	selfAdj.Labels[1].IncidentID = "inc-2"
	selfAdj.Resolutions = []DisputeResolution{{
		BlindItemID: pkt.Items[0].BlindItemID, ResolvedBy: "ANN-1", ResolvedAt: "2026-12-28T10:00:00Z",
		ResolvedBeforeUnblinding: true, Rationale: "self override",
		IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true),
		PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
	}}
	if _, err := SealBlindLabels(m, canon, pkt, comm, selfAdj, "2026-12-28T11:00:00Z"); err == nil {
		t.Fatal("SealBlindLabels accepted dispute resolved by one of the item's own labelers")
	}

	// 2F: Dispute ResolvedAt before the edition clock MUST fail.
	earlyAdj, _ := makeSubAndReceipt(pkt, comm)
	earlyAdj.Labels[1].IncidentID = "inc-2"
	earlyAdj.Resolutions = []DisputeResolution{{
		BlindItemID: pkt.Items[0].BlindItemID, ResolvedBy: "adjudicator-1", ResolvedAt: "2026-12-19T10:00:00Z",
		ResolvedBeforeUnblinding: true, Rationale: "before edition existed",
		IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true),
		PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
	}}
	if _, err := SealBlindLabels(m, canon, pkt, comm, earlyAdj, "2026-12-28T11:00:00Z"); err == nil {
		t.Fatal("SealBlindLabels accepted ResolvedAt before edition clock")
	}
}
