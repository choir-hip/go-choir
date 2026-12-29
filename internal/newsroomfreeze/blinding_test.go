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
	_ = canon

	arms := []ArmEditionOutput{
		{
			ArmID:     "arm-baseline-alpha",
			EditionID: "ed-day-1",
			Items: []ArmStoryItem{
				{
					ItemKey:        "pub-base-1",
					PlacementRank:  1,
					IsLead:         true,
					PrimarySection: "world",
					Title:          "Geneva talks open after morning dispatch",
					Body:           "Independent report from Geneva on opening talks.",
					CitedCaptures:  []string{"cap-d1-a"},
					ModelVersion:   "iceman-contributor-free",
				},
				{
					ItemKey:        "pub-base-2",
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
	}

	salt := "0123456789abcdef0123456789abcdef"
	packet, key, err := BuildBlindPacket(m, arms, salt)
	if err != nil {
		t.Fatalf("BuildBlindPacket failed: %v", err)
	}
	if err := VerifyBlindPacketIsolation(packet, key); err != nil {
		t.Fatalf("VerifyBlindPacketIsolation failed: %v", err)
	}
	// Packet JSON must NEVER contain arm names, item keys, model versions, or placement ranks.
	packetRaw, _ := json.Marshal(packet)
	packetStr := string(packetRaw)
	for _, secret := range []string{
		"arm-baseline-alpha", "arm-candidate-beta", "pub-base-1", "pub-base-2", "pub-cand-1",
		"iceman-contributor-free", "claude-haiku", "placement_rank", "is_lead",
	} {
		if strings.Contains(packetStr, secret) {
			t.Fatalf("blind packet leaked %q: %s", secret, packetStr)
		}
	}
	if len(packet.Items) != 3 {
		t.Fatalf("blind items = %d, want 3", len(packet.Items))
	}

	// Build blind labels with 2 independent labelers, one dispute resolved BEFORE unblinding,
	// and verify factual arm metrics after unblinding.
	var labels []BlindLabel
	var disputes []DisputeResolution
	itemByKey := map[string]string{}
	for _, entry := range key.Entries {
		itemByKey[entry.ItemKey] = entry.BlindItemID
	}

	// pub-base-1: agreed by both labelers.
	bBase1 := itemByKey["pub-base-1"]
	labels = append(labels,
		BlindLabel{
			BlindItemID: bBase1, LabelerID: "ann-1", IncidentID: "inc-geneva-1",
			SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true),
			PrimarySection: "world", SecondarySections: []string{"europe"},
			CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
		},
		BlindLabel{
			BlindItemID: bBase1, LabelerID: "ann-2", IncidentID: "inc-geneva-1",
			SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true),
			PrimarySection: "world", SecondarySections: []string{"europe"},
			CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
		},
	)
	// pub-base-2: dispute on separate_angle_valid, resolved BEFORE unblinding as false (redundant opening).
	bBase2 := itemByKey["pub-base-2"]
	labels = append(labels,
		BlindLabel{
			BlindItemID: bBase2, LabelerID: "ann-1", IncidentID: "inc-geneva-1",
			SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(false),
			PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
		},
		BlindLabel{
			BlindItemID: bBase2, LabelerID: "ann-2", IncidentID: "inc-geneva-1",
			SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(false),
			PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
		},
	)
	disputes = append(disputes, DisputeResolution{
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
	})
	// pub-cand-1: agreed by both labelers.
	bCand1 := itemByKey["pub-cand-1"]
	labels = append(labels,
		BlindLabel{
			BlindItemID: bCand1, LabelerID: "ann-1", IncidentID: "inc-geneva-1",
			SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true),
			PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
		},
		BlindLabel{
			BlindItemID: bCand1, LabelerID: "ann-2", IncidentID: "inc-geneva-1",
			SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true),
			PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
		},
	)

	sub := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric: LabelRubric{
			RubricVersion:        "k27-dev-rubric-v1",
			MinInformativeSample: 1,
			AllowedSections:      []string{"world", "sports", "europe"},
		},
		Labels:      labels,
		Resolutions: disputes,
	}

	report, err := AuditBlindLabels(packet, key, sub)
	if err != nil {
		t.Fatalf("AuditBlindLabels failed: %v", err)
	}
	if !report.SampleAdequate {
		t.Fatalf("expected SampleAdequate=true, got false")
	}
	if report.DisputesResolved != 1 || report.UnresolvedDisputes != 0 {
		t.Fatalf("disputes resolved=%d unresolved=%d, want 1/0", report.DisputesResolved, report.UnresolvedDisputes)
	}
	baseMetrics := report.Arms["arm-baseline-alpha"]
	if baseMetrics.RedundantOpenings != 1 || baseMetrics.PrimarySectionErrors != 1 || baseMetrics.DistinctIncidentsCovered != 1 {
		t.Fatalf("unexpected baseline metrics: %+v", baseMetrics)
	}
	candMetrics := report.Arms["arm-candidate-beta"]
	if candMetrics.RedundantOpenings != 0 || candMetrics.PrimarySectionErrors != 0 || candMetrics.LeadWorthyInTop10 != 1 {
		t.Fatalf("unexpected candidate metrics: %+v", candMetrics)
	}

	// Salt-invariance check across 20 distinct salts: redundant openings and all
	// arm metrics must be identical regardless of blind_item_id sort order.
	for i := 0; i < 20; i++ {
		altSalt := "fedcba9876543210fedcba98765432" + string([]byte{'0' + byte(i/10), '0' + byte(i%10)})
		p2, k2, err := BuildBlindPacket(m, arms, altSalt)
		if err != nil {
			t.Fatalf("salt %d BuildBlindPacket: %v", i, err)
		}
		remap := map[string]string{}
		for _, e := range k2.Entries {
			remap[e.ItemKey] = e.BlindItemID
		}
		sub2 := BlindLabelSubmission{
			PacketSHA256: p2.PacketSHA256,
			UnblindedAt:  "2026-12-28T12:00:00Z",
			Rubric:       sub.Rubric,
			Labels: []BlindLabel{
				{BlindItemID: remap["pub-base-1"], LabelerID: "ann-1", IncidentID: "inc-geneva-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
				{BlindItemID: remap["pub-base-2"], LabelerID: "ann-1", IncidentID: "inc-geneva-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(false), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
				{BlindItemID: remap["pub-cand-1"], LabelerID: "ann-1", IncidentID: "inc-geneva-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			},
		}
		rep2, err := AuditBlindLabels(p2, k2, sub2)
		if err != nil {
			t.Fatalf("salt %d AuditBlindLabels: %v", i, err)
		}
		if rep2.Arms["arm-baseline-alpha"] != baseMetrics || rep2.Arms["arm-candidate-beta"] != candMetrics {
			t.Fatalf("salt %d changed arm metrics: got %+v vs want %+v / %+v", i, rep2.Arms, baseMetrics, candMetrics)
		}
	}
}

func TestBlindLabelRefusals(t *testing.T) {
	stream := makeValid7DayIntake(t)
	m, _, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("FreezeIntake failed: %v", err)
	}
	arms := []ArmEditionOutput{
		{
			ArmID: "arm-a", EditionID: "ed-day-1",
			Items: []ArmStoryItem{{ItemKey: "k1", PlacementRank: 1, IsLead: true, PrimarySection: "world", Title: "Title", Body: "Body", CitedCaptures: []string{"cap-d1-a"}}},
		},
	}
	packet, key, err := BuildBlindPacket(m, arms, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("BuildBlindPacket failed: %v", err)
	}
	bid := packet.Items[0].BlindItemID

	// 1. Strict parser refuses unblinded arm/placement contamination in label JSON.
	if _, err := ParseBlindLabelsJSON([]byte(`{"packet_sha256":"x","labels":[{"blind_item_id":"` + bid + `","arm_id":"arm-a"}]}`)); err == nil {
		t.Fatal("ParseBlindLabelsJSON accepted unblinded arm_id field")
	}

	// 2. Unresolved dispute blocks unblinding.
	unresolvedSub := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       LabelRubric{RubricVersion: "v1", MinInformativeSample: 1, AllowedSections: []string{"world", "sports"}},
		Labels: []BlindLabel{
			{BlindItemID: bid, LabelerID: "a1", IncidentID: "inc-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			{BlindItemID: bid, LabelerID: "a2", IncidentID: "inc-2", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		},
	}
	if _, err := AuditBlindLabels(packet, key, unresolvedSub); err == nil {
		t.Fatal("AuditBlindLabels unblinded with unresolved dispute")
	}

	// 3. Dispute resolved AFTER unblinding must be refused.
	lateResolveSub := unresolvedSub
	lateResolveSub.Resolutions = []DisputeResolution{{
		BlindItemID: bid, ResolvedBy: "adj", ResolvedAt: "2026-12-28T13:00:00Z",
		ResolvedBeforeUnblinding: true, Rationale: "late",
		IncidentID: "inc-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true),
		PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
	}}
	if _, err := AuditBlindLabels(packet, key, lateResolveSub); err == nil {
		t.Fatal("AuditBlindLabels accepted dispute resolved after unblinded_at")
	}

	// 4. Inadequate informative sample cannot pass.
	smallSampleSub := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       LabelRubric{RubricVersion: "v1", MinInformativeSample: 5, AllowedSections: []string{"world"}},
		Labels: []BlindLabel{
			{BlindItemID: bid, LabelerID: "a1", IncidentID: "inc-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		},
	}
	if _, err := AuditBlindLabels(packet, key, smallSampleSub); err == nil {
		t.Fatal("AuditBlindLabels passed with informative sample below minimum")
	}

	// 5. Missing observation must be explicitly reported, never coerced to false.
	missingSub := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       LabelRubric{RubricVersion: "v1", MinInformativeSample: 1, AllowedSections: []string{"world"}},
		Labels: []BlindLabel{
			{BlindItemID: bid, LabelerID: "a1", MissingObservation: true, MissingReason: "source body unavailable offline"},
		},
	}
	// With 0 informative incidents and min=1, must fail sample gate while reporting MissingObservations=1.
	rep, err := AuditBlindLabels(packet, key, missingSub)
	if err == nil {
		t.Fatal("expected sample gate refusal when only observation is missing")
	}
	if rep.MissingObservations != 1 {
		t.Fatalf("missing observations = %d, want 1", rep.MissingObservations)
	}

	// 6. Citing a capture that was not available at that edition must be refused when building blind packet.
	badArms := []ArmEditionOutput{
		{
			ArmID: "arm-a", EditionID: "ed-day-1",
			Items: []ArmStoryItem{{ItemKey: "k-future", PlacementRank: 1, PrimarySection: "world", Title: "T", Body: "B", CitedCaptures: []string{"cap-d7-a"}}},
		},
	}
	if _, _, err := BuildBlindPacket(m, badArms, "0123456789abcdef0123456789abcdef"); err == nil {
		t.Fatal("BuildBlindPacket accepted item citing future capture past edition cutoff")
	}

	// 7. Unsolicited dispute resolution on a non-disputed item is refused.
	unsolicitedSub := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       LabelRubric{RubricVersion: "v1", MinInformativeSample: 1, AllowedSections: []string{"world"}},
		Labels: []BlindLabel{
			{BlindItemID: bid, LabelerID: "a1", IncidentID: "inc-1", SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		},
		Resolutions: []DisputeResolution{{
			BlindItemID: bid, ResolvedBy: "adj", ResolvedAt: "2026-12-28T10:00:00Z",
			ResolvedBeforeUnblinding: true, Rationale: "override without dispute",
			IncidentID: "inc-2", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(false),
			PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
		}},
	}
	if _, err := AuditBlindLabels(packet, key, unsolicitedSub); err == nil {
		t.Fatal("AuditBlindLabels accepted dispute resolution on non-disputed item")
	}

	// 8. Missing observation with conflicting observed fields is refused.
	conflictMissing := BlindLabelSubmission{
		PacketSHA256: packet.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       LabelRubric{RubricVersion: "v1", MinInformativeSample: 1, AllowedSections: []string{"world"}},
		Labels: []BlindLabel{
			{BlindItemID: bid, LabelerID: "a1", MissingObservation: true, MissingReason: "missing", IncidentID: "inc-1"},
		},
	}
	if _, err := AuditBlindLabels(packet, key, conflictMissing); err == nil {
		t.Fatal("AuditBlindLabels accepted missing_observation with observed incident_id")
	}
}
