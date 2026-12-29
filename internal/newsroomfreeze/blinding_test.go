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
	packet, key, err := BuildBlindPacket(m, canon, arms, salt)
	if err != nil {
		t.Fatalf("BuildBlindPacket failed: %v", err)
	}
	if err := VerifyBlindPacketIsolation(packet, key); err != nil {
		t.Fatalf("VerifyBlindPacketIsolation failed: %v", err)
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
		{BlindItemID: bBase1, LabelerID: "ann-1", IncidentID: "inc-geneva-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", SecondarySections: []string{"europe"}, CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		{BlindItemID: bBase1, LabelerID: "ann-2", IncidentID: "inc-geneva-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", SecondarySections: []string{"europe"}, CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},

		// pub-base-2: dispute on separate_angle_valid, resolved BEFORE unblinding as false (redundant opening).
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

	report, err := AuditBlindLabels(m, canon, packet, key, sub)
	if err != nil {
		t.Fatalf("AuditBlindLabels failed: %v", err)
	}
	if err := VerifyLabelAuditReport(report, m); err != nil {
		t.Fatalf("VerifyLabelAuditReport failed: %v", err)
	}
	// DeepSeek #4 regression: lowering MinInformativeSample or altering Rubric after freeze MUST fail!
	alteredRubricSub := sub
	alteredRubricSub.Rubric.MinInformativeSample = 99
	if _, err := AuditBlindLabels(m, canon, packet, key, alteredRubricSub); err == nil {
		t.Fatal("AuditBlindLabels accepted submission whose rubric differs from frozen manifest rubric")
	}
	if !report.SampleAdequate || report.TotalLeadWorthyIncidents != 1 || report.MinLabelersPerItemObserved != 2 {
		t.Fatalf("unexpected report header: %+v", report)
	}
	if report.DisputesResolved != 1 || report.UnresolvedDisputes != 0 {
		t.Fatalf("disputes resolved=%d unresolved=%d, want 1/0", report.DisputesResolved, report.UnresolvedDisputes)
	}
	baseMetrics := report.Arms["b"]
	if baseMetrics.RedundantOpenings != 1 || baseMetrics.SameEditionDuplicateOpenings != 1 || baseMetrics.PrimarySectionErrors != 1 || baseMetrics.DistinctCorrectlyCoveredIncidents != 1 {
		t.Fatalf("unexpected baseline metrics: %+v", baseMetrics)
	}
	candMetrics := report.Arms["arm-candidate-beta"]
	// Same StoryID across two editions = 0 redundant openings, and distinct LeadWorthyIncidentsInTop10 = 1 (NOT 2!).
	if candMetrics.RedundantOpenings != 0 || candMetrics.SameEditionDuplicateOpenings != 0 || candMetrics.LeadWorthyIncidentsInTop10 != 1 || candMetrics.DistinctCorrectlyCoveredIncidents != 1 {
		t.Fatalf("unexpected candidate metrics: %+v", candMetrics)
	}

	// Salt-invariance across 20 distinct salts with 2 labelers per item.
	for i := 0; i < 20; i++ {
		altSalt := "fedcba9876543210fedcba98765432" + string([]byte{'0' + byte(i/10), '0' + byte(i%10)})
		p2, k2, err := BuildBlindPacket(m, canon, arms, altSalt)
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
			{"1", true, true, []string{"europe"}},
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
		rep2, err := AuditBlindLabels(m, canon, p2, k2, sub2)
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
	pkt, key, err := BuildBlindPacket(m, canon, arms, "0123456789abcdef0123456789abcdef")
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
				SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true),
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
	rep, err := AuditBlindLabels(m, canon, pkt, key, sub)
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
	if _, _, err := BuildBlindPacket(tamperedM, canon, []ArmEditionOutput{{
		ArmID: "arm-a", EditionID: "ed-day-1",
		Items: []ArmStoryItem{{ItemKey: "k-future", PlacementRank: 1, PrimarySection: "world", Title: "T", Body: "B", CitedCaptures: []string{"cap-d7-a"}}},
	}}, "0123456789abcdef0123456789abcdef"); err == nil {
		t.Fatal("BuildBlindPacket accepted tampered manifest edition digests")
	}

	packet, key, err := BuildBlindPacket(m, canon, arms, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("BuildBlindPacket failed: %v", err)
	}
	bid := packet.Items[0].BlindItemID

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
			{BlindItemID: bid, LabelerID: "a1", IncidentID: "inc-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		},
	}
	if _, err := AuditBlindLabels(m, canon, packet, key, singleLabelerSub); err == nil {
		t.Fatal("AuditBlindLabels accepted single-labeler submission")
	}

	// 3. Blocker #5 regression: disagreement on secondary_sections MUST trigger a dispute!
	secDisputeSub := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels: []BlindLabel{
			{BlindItemID: bid, LabelerID: "a1", IncidentID: "inc-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", SecondarySections: []string{"sports"}, CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			{BlindItemID: bid, LabelerID: "a2", IncidentID: "inc-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", SecondarySections: []string{"europe"}, CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		},
	}
	if rep, err := AuditBlindLabels(m, canon, packet, key, secDisputeSub); err == nil || rep.UnresolvedDisputes != 1 {
		t.Fatalf("AuditBlindLabels failed to detect secondary_sections dispute: err=%v rep=%+v", err, rep)
	}

	// 4. Unresolved dispute blocks unblinding.
	unresolvedSub := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels: []BlindLabel{
			{BlindItemID: bid, LabelerID: "a1", IncidentID: "inc-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			{BlindItemID: bid, LabelerID: "a2", IncidentID: "inc-2", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		},
	}
	if _, err := AuditBlindLabels(m, canon, packet, key, unresolvedSub); err == nil {
		t.Fatal("AuditBlindLabels unblinded with unresolved dispute")
	}

	// 5. Dispute resolved AFTER unblinding must be refused.
	lateResolveSub := unresolvedSub
	lateResolveSub.Resolutions = []DisputeResolution{{
		BlindItemID: bid, ResolvedBy: "adj", ResolvedAt: "2026-12-28T13:00:00Z",
		ResolvedBeforeUnblinding: true, Rationale: "late",
		IncidentID: "inc-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true),
		PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
	}}
	if _, err := AuditBlindLabels(m, canon, packet, key, lateResolveSub); err == nil {
		t.Fatal("AuditBlindLabels accepted dispute resolved after unblinded_at")
	}

	// 6. Inadequate informative sample cannot pass (frozen rubric with min=5).
	sMin5 := makeValid7DayIntake(t)
	sMin5.Rubric.MinInformativeSample = 5
	mMin5, canonMin5, err := FreezeIntake(sMin5)
	if err != nil {
		t.Fatalf("FreezeIntake(min5): %v", err)
	}
	pMin5, kMin5, err := BuildBlindPacket(mMin5, canonMin5, arms, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("BuildBlindPacket(min5): %v", err)
	}
	bid5 := pMin5.Items[0].BlindItemID
	smallSampleSub := BlindLabelSubmission{
		PacketSHA256: pMin5.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       mMin5.Rubric,
		Labels: []BlindLabel{
			{BlindItemID: bid5, LabelerID: "a1", IncidentID: "inc-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			{BlindItemID: bid5, LabelerID: "a2", IncidentID: "inc-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		},
	}
	if _, err := AuditBlindLabels(mMin5, canonMin5, pMin5, kMin5, smallSampleSub); err == nil {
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
	rep, err := AuditBlindLabels(m, canon, packet, key, missingSub)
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
	if _, _, err := BuildBlindPacket(m, canon, badArms, "0123456789abcdef0123456789abcdef"); err == nil {
		t.Fatal("BuildBlindPacket accepted item citing future capture past edition cutoff")
	}

	// 9. Unsolicited dispute resolution on a non-disputed item is refused.
	unsolicitedSub := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels: []BlindLabel{
			{BlindItemID: bid, LabelerID: "a1", IncidentID: "inc-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			{BlindItemID: bid, LabelerID: "a2", IncidentID: "inc-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		},
		Resolutions: []DisputeResolution{{
			BlindItemID: bid, ResolvedBy: "adj", ResolvedAt: "2026-12-28T10:00:00Z",
			ResolvedBeforeUnblinding: true, Rationale: "override without dispute",
			IncidentID: "inc-2", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(false),
			PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
		}},
	}
	if _, err := AuditBlindLabels(m, canon, packet, key, unsolicitedSub); err == nil {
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
	if _, err := AuditBlindLabels(m, canon, packet, key, conflictMissing); err == nil {
		t.Fatal("AuditBlindLabels accepted missing_observation with observed incident_id")
	}
}
