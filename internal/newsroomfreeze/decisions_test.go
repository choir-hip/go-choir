package newsroomfreeze

import (
	"os"
	"path/filepath"
	"testing"
)

func loadDevFixtureManifest(t *testing.T) (Manifest, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "newsroom", "testdata", "sports_geography.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	stream, err := LoadIntakeFromNewsroomScenario(raw)
	if err != nil {
		t.Fatalf("load fixture: %v", err)
	}
	m, canon, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("freeze fixture: %v", err)
	}
	return m, canon
}

func exampleDecisions() []ModelDecision {
	return []ModelDecision{
		{
			ID:           "s1",
			Desk:         "sports",
			Edition:      0,
			Previous:     "",
			Basis:        []string{"cap-sports-1", "cap-sports-2", "cap-geo-1"},
			Change:       "Two reports agree on the result while a venue closure report conflicts with access.",
			Significance: "Game score and public venue access require separate verification.",
			Prediction:   "An independent outlet will confirm the venue reopened.",
			P:            0.6,
			Due:          "2026-12-27T12:40:00Z",
			Response:     "Ask investigation desk to reconcile venue timeline.",
			Nominate:     []string{"game", "arena"},
			Settle:       map[string]Settlement{},
			UsageIDs:     []string{"u-s1"},
		},
		{
			ID:           "f1",
			Desk:         "front",
			Edition:      0,
			Previous:     "",
			Basis:        []string{"cap-geo-1"},
			Change:       "One closure report with unclear duration.",
			Significance: "Completed game is better corroborated than the single closure report.",
			Prediction:   "Another outlet will report an extension of the closure.",
			P:            0.6,
			Due:          "2026-12-27T12:40:00Z",
			Response:     "Revisit the lead if access remains affected.",
			Nominations:  []string{"s1"},
			Order:        []string{"game"},
			Omitted:      map[string]string{"arena": "Challenge sports beat on venue timing."},
			Settle:       map[string]Settlement{},
			UsageIDs:     []string{"u-f1"},
		},
		{
			ID:           "s2",
			Desk:         "sports",
			Edition:      1,
			Previous:     "s1",
			Basis:        []string{"cap-geo-2"},
			Change:       "Closure extension reported; reopening remains unresolved.",
			Significance: "Attendees still need venue access information.",
			Prediction:   "The team will publish an access bulletin.",
			P:            0.6,
			Due:          "2026-12-27T13:20:00Z",
			Response:     "Revise the venue account.",
			Nominate:     []string{"arena", "game"},
			Settle: map[string]Settlement{
				"s1": {Outcome: "unknown", Witness: ""},
			},
			UsageIDs: []string{"u-s2"},
		},
		{
			ID:           "f2",
			Desk:         "front",
			Edition:      1,
			Previous:     "f1",
			Basis:        []string{"cap-geo-2"},
			Change:       "Second independent outlet confirms extended closure.",
			Significance: "Active public disruption overtakes finished game lead.",
			Prediction:   "State bulletin will clarify evening duration.",
			P:            0.6,
			Due:          "2026-12-27T13:20:00Z",
			Response:     "Promote closure to lead and keep game on agenda.",
			Nominations:  []string{"s2"},
			Order:        []string{"arena", "game"},
			Omitted:      map[string]string{},
			Settle: map[string]Settlement{
				"f1": {Outcome: "met", Witness: "cap-geo-2"},
			},
			UsageIDs: []string{"u-f2"},
		},
	}
}

func exampleDecisionUsage(m Manifest) *UsageLedger {
	return &UsageLedger{
		Schema:         UsageLedgerSchema,
		ManifestSHA256: m.ManifestSHA256,
		ArmID:          "candidate",
		Records: []UsageRecord{
			{
				RecordID: "u-s1", ArmID: "candidate", OccurredAt: "2026-12-27T12:29:00Z",
				Stage: StageBeatDecision, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5",
				ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusSucceeded, Attempt: 1,
				InputTokens: 1200, OutputTokens: 300, LatencyMS: 640, DecisionID: "s1", EditionID: "edition-1",
			},
			{
				RecordID: "u-f1", ArmID: "candidate", OccurredAt: "2026-12-27T12:29:30Z",
				Stage: StageFrontDecision, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5",
				ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusSucceeded, Attempt: 1,
				InputTokens: 1400, OutputTokens: 350, LatencyMS: 710, DecisionID: "f1", EditionID: "edition-1",
			},
			{
				RecordID: "u-s2", ArmID: "candidate", OccurredAt: "2026-12-27T12:39:00Z",
				Stage: StageBeatDecision, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5",
				ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusSucceeded, Attempt: 1,
				InputTokens: 1500, OutputTokens: 320, LatencyMS: 690, DecisionID: "s2", EditionID: "edition-2",
			},
			{
				RecordID: "u-f2", ArmID: "candidate", OccurredAt: "2026-12-27T12:39:30Z",
				Stage: StageFrontDecision, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5",
				ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusSucceeded, Attempt: 1,
				InputTokens: 1600, OutputTokens: 360, LatencyMS: 730, DecisionID: "f2", EditionID: "edition-2",
			},
		},
	}
}

func TestAuditDecisionsValidAndUsageLinkage(t *testing.T) {
	m, canon := loadDevFixtureManifest(t)
	audit, err := AuditDecisions(m, canon, exampleDecisions(), exampleDecisionUsage(m))
	if err != nil {
		t.Fatalf("AuditDecisions failed: %v", err)
	}
	if audit.Heads["sports"] != "s2" || audit.Heads["front"] != "f2" {
		t.Fatalf("unexpected heads: %+v", audit.Heads)
	}
	if audit.Settled["f1"] != "met" || audit.Settled["s1"] != "unknown" {
		t.Fatalf("unexpected settlements: %+v", audit.Settled)
	}
	if len(audit.Agenda) != 2 || audit.Agenda[0] != "arena" || audit.Agenda[1] != "game" {
		t.Fatalf("unexpected agenda: %+v", audit.Agenda)
	}
	if audit.LinkedUsageRecords != 4 {
		t.Fatalf("linked usage records = %d, want 4", audit.LinkedUsageRecords)
	}
}

func TestAuditDecisionsRefusesViolations(t *testing.T) {
	m, canon := loadDevFixtureManifest(t)

	if _, err := ParseDecisionsJSON([]byte(`[{"id":"f1","desk":"front","reader_taste":"sports"}]`)); err == nil {
		t.Fatal("ParseDecisionsJSON accepted unknown private preference field reader_taste")
	}

	cases := []struct {
		name   string
		mutate func([]ModelDecision, *UsageLedger) []ModelDecision
	}{
		{name: "cites_future_capture", mutate: func(d []ModelDecision, _ *UsageLedger) []ModelDecision { d[0].Basis = []string{"cap-geo-3"}; return d }},
		{name: "unknown_desk", mutate: func(d []ModelDecision, _ *UsageLedger) []ModelDecision { d[0].Desk = "reader"; return d }},
		{name: "borrows_other_desk_memory", mutate: func(d []ModelDecision, _ *UsageLedger) []ModelDecision { d[2].Previous = "f1"; return d }},
		{name: "probability_out_of_range", mutate: func(d []ModelDecision, _ *UsageLedger) []ModelDecision { d[2].P = 1.1; return d }},
		{name: "silent_prior_lead_drop", mutate: func(d []ModelDecision, _ *UsageLedger) []ModelDecision {
			d[2].Nominate = []string{"arena"}
			d[3].Order = []string{"arena"}
			d[3].Omitted = map[string]string{}
			return d
		}},
		{name: "settle_on_old_evidence", mutate: func(d []ModelDecision, _ *UsageLedger) []ModelDecision {
			d[3].Settle["f1"] = Settlement{Outcome: "met", Witness: "cap-geo-1"}
			return d
		}},
		{name: "settle_other_desk_forecast", mutate: func(d []ModelDecision, _ *UsageLedger) []ModelDecision {
			d[3].Settle["s1"] = Settlement{Outcome: "met", Witness: "cap-geo-2"}
			return d
		}},
		{name: "miss_without_witness", mutate: func(d []ModelDecision, _ *UsageLedger) []ModelDecision {
			d[3].Settle["f1"] = Settlement{Outcome: "miss", Witness: ""}
			return d
		}},
		{name: "decision_after_edition_closed", mutate: func(d []ModelDecision, _ *UsageLedger) []ModelDecision { d[3].Edition = 0; return d }},
		{name: "unfinished_edition_pending_beat", mutate: func(d []ModelDecision, _ *UsageLedger) []ModelDecision { return d[:3] }},
		{name: "unlinked_usage_when_ledger_provided", mutate: func(d []ModelDecision, _ *UsageLedger) []ModelDecision {
			d[0].UsageIDs = []string{"u-does-not-exist"}
			return d
		}},

		// Secondary #2 regression: cross-edition pending nomination (beat at edition 0, front skips to edition 1).
		{name: "cross_edition_pending_nomination_refused", mutate: func(d []ModelDecision, u *UsageLedger) []ModelDecision {
			d[1].Edition = 1
			d[1].Due = "2026-12-27T13:20:00Z"
			u.Records[1].EditionID = "edition-2"
			return d[:2]
		}},

		// Blocker #8 regressions: cross-decision hijacking, cross-edition mismatch, duplicate usage ID, pre-window usage, mixed ArmID.
		{name: "usage_hijacked_across_decisions", mutate: func(d []ModelDecision, _ *UsageLedger) []ModelDecision {
			d[0].UsageIDs = []string{"u-s2"}
			d[2].UsageIDs = []string{"u-s1"}
			return d
		}},
		{name: "usage_duplicate_in_same_decision", mutate: func(d []ModelDecision, _ *UsageLedger) []ModelDecision {
			d[0].UsageIDs = []string{"u-s1", "u-s1"}
			return d
		}},
		{name: "usage_shared_across_two_decisions", mutate: func(d []ModelDecision, u *UsageLedger) []ModelDecision {
			u.Records[0].DecisionID = ""
			u.Records[0].EditionID = ""
			d[2].UsageIDs = []string{"u-s1", "u-s2"}
			return d
		}},
		{name: "usage_edition_mismatch", mutate: func(d []ModelDecision, u *UsageLedger) []ModelDecision {
			u.Records[0].EditionID = "edition-2"
			return d
		}},
		{name: "usage_before_window_start", mutate: func(d []ModelDecision, u *UsageLedger) []ModelDecision {
			u.Records[0].OccurredAt = "2026-12-27T11:49:59Z"
			return d
		}},
		{name: "usage_mixed_arm_id", mutate: func(d []ModelDecision, u *UsageLedger) []ModelDecision {
			u.Records[0].ArmID = "other-arm"
			return d
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := exampleDecisionUsage(m)
			d := tc.mutate(exampleDecisions(), u)
			if _, err := AuditDecisions(m, canon, d, u); err == nil {
				t.Fatalf("expected AuditDecisions to refuse %s", tc.name)
			}
		})
	}
}

func TestBlocker3StrictDecisionStageAndDownstreamUsageLinkage(t *testing.T) {
	m, canon := loadDevFixtureManifest(t)

	// 3A: Exact Helium repro — untagged beat_decision records escape reverse checking and cross editions.
	uUntagged := exampleDecisionUsage(m)
	uUntagged.Records[0].DecisionID = ""
	uUntagged.Records[0].EditionID = ""
	uUntagged.Records[2].DecisionID = ""
	uUntagged.Records[2].EditionID = ""
	uUntagged.Records = append(uUntagged.Records, UsageRecord{
		RecordID: "u-s0-ed1", ArmID: "candidate", OccurredAt: "2026-12-27T12:28:00Z",
		Stage: StageBeatDecision, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5",
		ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusSucceeded, Attempt: 1,
		InputTokens: 900, OutputTokens: 100, LatencyMS: 400,
	})
	dCross := exampleDecisions()
	dCross[2].UsageIDs = []string{"u-s0-ed1"} // edition-1 decision links an edition-0 timestamp untagged call, omitting u-s2!
	if _, err := AuditDecisions(m, canon, dCross, uUntagged); err == nil {
		t.Fatal("AuditDecisions accepted untagged beat_decision records escaping reverse check and crossing editions")
	}

	// 3B: Edition-1 decision usage occurring before edition-0 clock (even if tagged) MUST be refused.
	uPrePrior := exampleDecisionUsage(m)
	uPrePrior.Records[2].OccurredAt = "2026-12-27T12:29:45Z" // before edition-1 clock 12:30:00Z!
	if _, err := AuditDecisions(m, canon, exampleDecisions(), uPrePrior); err == nil {
		t.Fatal("AuditDecisions accepted edition-1 usage occurring before prior edition clock")
	}

	// 3C: Untagged beat_decision record omitted from UsageIDs MUST be refused.
	uOmitted := exampleDecisionUsage(m)
	uOmitted.Records = append(uOmitted.Records, UsageRecord{
		RecordID: "u-orphan-beat", ArmID: "candidate", OccurredAt: "2026-12-27T12:35:00Z",
		Stage: StageBeatDecision, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5",
		ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusTimedOut, Attempt: 1,
		ErrorClass: "timeout", InputTokens: 500, OutputTokens: 0, LatencyMS: 5000,
	})
	if _, err := AuditDecisions(m, canon, exampleDecisions(), uOmitted); err == nil {
		t.Fatal("AuditDecisions accepted unlinked untagged failed beat_decision record")
	}

	// 3D: Linked failed attempt + succeeded retry for s1 MUST succeed; omitting failed attempt MUST fail.
	uRetry := exampleDecisionUsage(m)
	uRetry.Records = append(uRetry.Records, UsageRecord{
		RecordID: "u-s1-fail", ArmID: "candidate", OccurredAt: "2026-12-27T12:28:30Z",
		Stage: StageBeatDecision, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5",
		ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusTimedOut, Attempt: 1,
		ErrorClass: "timeout", InputTokens: 1200, OutputTokens: 0, LatencyMS: 5000,
		DecisionID: "s1", EditionID: "edition-1",
	})
	dRetry := exampleDecisions()
	dRetry[0].UsageIDs = []string{"u-s1-fail", "u-s1"}
	if audit, err := AuditDecisions(m, canon, dRetry, uRetry); err != nil || audit.LinkedUsageRecords != 5 {
		t.Fatalf("AuditDecisions failed on linked retry+success: err=%v audit=%+v", err, audit)
	}

	// 3E: Downstream research_work/writing records MAY carry valid DecisionID without being in beat/front UsageIDs!
	uDownstream := exampleDecisionUsage(m)
	uDownstream.Records = append(uDownstream.Records, UsageRecord{
		RecordID: "u-write-1", ArmID: "candidate", OccurredAt: "2026-12-27T12:29:45Z",
		Stage: StageWriting, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5",
		ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusSucceeded, Attempt: 1,
		InputTokens: 2000, OutputTokens: 600, LatencyMS: 900,
		DecisionID: "s1", EditionID: "edition-1",
	})
	if _, err := AuditDecisions(m, canon, exampleDecisions(), uDownstream); err != nil {
		t.Fatalf("AuditDecisions rejected valid downstream writing record carrying DecisionID: %v", err)
	}

	// 3F: Downstream writing record with unknown EditionID MUST be refused.
	uBadEd := exampleDecisionUsage(m)
	uBadEd.Records = append(uBadEd.Records, UsageRecord{
		RecordID: "u-write-bad-ed", ArmID: "candidate", OccurredAt: "2026-12-27T12:29:45Z",
		Stage: StageWriting, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5",
		ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusSucceeded, Attempt: 1,
		InputTokens: 2000, OutputTokens: 600, LatencyMS: 900,
		DecisionID: "s1", EditionID: "edition-does-not-exist",
	})
	if _, err := AuditDecisions(m, canon, exampleDecisions(), uBadEd); err == nil {
		t.Fatal("AuditDecisions accepted downstream record with unknown EditionID")
	}

	// 3G: Downstream writing record with empty EditionID occurring before referenced decision's edition window MUST fail.
	uEarlyDownstream := exampleDecisionUsage(m)
	uEarlyDownstream.Records = append(uEarlyDownstream.Records, UsageRecord{
		RecordID: "u-write-too-early", ArmID: "candidate", OccurredAt: "2026-12-27T12:29:45Z",
		Stage: StageWriting, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5",
		ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusSucceeded, Attempt: 1,
		InputTokens: 2000, OutputTokens: 600, LatencyMS: 900,
		DecisionID: "s2", EditionID: "",
	})
	if _, err := AuditDecisions(m, canon, exampleDecisions(), uEarlyDownstream); err == nil {
		t.Fatal("AuditDecisions accepted downstream record with empty EditionID preceding referenced edition-1 decision window")
	}
	uEarlyDownstream.Records[len(uEarlyDownstream.Records)-1].EditionID = "edition-2"
	if _, err := AuditDecisions(m, canon, exampleDecisions(), uEarlyDownstream); err == nil {
		t.Fatal("edition ID hid early downstream usage")
	}
	uEarlyDownstream.Records[len(uEarlyDownstream.Records)-1].DecisionID = "s1"
	if _, err := AuditDecisions(m, canon, exampleDecisions(), uEarlyDownstream); err == nil {
		t.Fatal("early usage claimed later edition")
	}

	// 3H: Whitespace-padded RecordID MUST be refused.
	uPadded := exampleDecisionUsage(m)
	uPadded.Records[0].RecordID = " u-s1 "
	if _, err := AuditDecisions(m, canon, exampleDecisions(), uPadded); err == nil {
		t.Fatal("AuditDecisions accepted whitespace-padded RecordID")
	}
}
