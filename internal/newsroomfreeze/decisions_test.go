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

func TestAuditDecisionsValidAndUsageLinkage(t *testing.T) {
	m, canon := loadDevFixtureManifest(t)
	decisions := exampleDecisions()

	ledger := &UsageLedger{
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

	audit, err := AuditDecisions(m, canon, decisions, ledger)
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

	// Private reader preference field in raw JSON must be refused by strict parser.
	if _, err := ParseDecisionsJSON([]byte(`[{"id":"f1","desk":"front","reader_taste":"sports"}]`)); err == nil {
		t.Fatal("ParseDecisionsJSON accepted unknown private preference field reader_taste")
	}

	cases := []struct {
		name   string
		mutate func([]ModelDecision) []ModelDecision
	}{
		{
			name: "cites_future_capture",
			mutate: func(d []ModelDecision) []ModelDecision {
				d[0].Basis = []string{"cap-geo-3"}
				return d
			},
		},
		{
			name: "unknown_desk",
			mutate: func(d []ModelDecision) []ModelDecision {
				d[0].Desk = "reader"
				return d
			},
		},
		{
			name: "borrows_other_desk_memory",
			mutate: func(d []ModelDecision) []ModelDecision {
				d[2].Previous = "f1"
				return d
			},
		},
		{
			name: "probability_out_of_range",
			mutate: func(d []ModelDecision) []ModelDecision {
				d[2].P = 1.1
				return d
			},
		},
		{
			name: "silent_prior_lead_drop",
			mutate: func(d []ModelDecision) []ModelDecision {
				d[2].Nominate = []string{"arena"}
				d[3].Order = []string{"arena"}
				d[3].Omitted = map[string]string{}
				return d
			},
		},
		{
			name: "settle_on_old_evidence",
			mutate: func(d []ModelDecision) []ModelDecision {
				d[3].Settle["f1"] = Settlement{Outcome: "met", Witness: "cap-geo-1"}
				return d
			},
		},
		{
			name: "settle_other_desk_forecast",
			mutate: func(d []ModelDecision) []ModelDecision {
				d[3].Settle["s1"] = Settlement{Outcome: "met", Witness: "cap-geo-2"}
				return d
			},
		},
		{
			name: "miss_without_witness",
			mutate: func(d []ModelDecision) []ModelDecision {
				d[3].Settle["f1"] = Settlement{Outcome: "miss", Witness: ""}
				return d
			},
		},
		{
			name: "decision_after_edition_closed",
			mutate: func(d []ModelDecision) []ModelDecision {
				d[3].Edition = 0
				return d
			},
		},
		{
			name: "unfinished_edition_pending_beat",
			mutate: func(d []ModelDecision) []ModelDecision {
				return d[:3]
			},
		},
		{
			name: "unlinked_usage_when_ledger_provided",
			mutate: func(d []ModelDecision) []ModelDecision {
				d[0].UsageIDs = []string{"u-does-not-exist"}
				return d
			},
		},
	}

	ledger := &UsageLedger{
		Schema:         UsageLedgerSchema,
		ManifestSHA256: m.ManifestSHA256,
		ArmID:          "candidate",
		Records: []UsageRecord{
			{RecordID: "u-s1", ArmID: "candidate", OccurredAt: "2026-12-27T12:29:00Z", Stage: StageBeatDecision, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5", ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusSucceeded, Attempt: 1, InputTokens: 100, OutputTokens: 20, LatencyMS: 100},
			{RecordID: "u-f1", ArmID: "candidate", OccurredAt: "2026-12-27T12:29:30Z", Stage: StageFrontDecision, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5", ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusSucceeded, Attempt: 1, InputTokens: 100, OutputTokens: 20, LatencyMS: 100},
			{RecordID: "u-s2", ArmID: "candidate", OccurredAt: "2026-12-27T12:39:00Z", Stage: StageBeatDecision, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5", ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusSucceeded, Attempt: 1, InputTokens: 100, OutputTokens: 20, LatencyMS: 100},
			{RecordID: "u-f2", ArmID: "candidate", OccurredAt: "2026-12-27T12:39:30Z", Stage: StageFrontDecision, Provider: "bedrock", RequestedModel: "us.anthropic.claude-haiku-5-5", ServedModel: "us.anthropic.claude-haiku-5-5", Status: StatusSucceeded, Attempt: 1, InputTokens: 100, OutputTokens: 20, LatencyMS: 100},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := tc.mutate(exampleDecisions())
			if _, err := AuditDecisions(m, canon, d, ledger); err == nil {
				t.Fatalf("expected AuditDecisions to refuse %s", tc.name)
			}
		})
	}
}
