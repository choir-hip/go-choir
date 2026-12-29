package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/newsroomfreeze"
)

func boolPtr(v bool) *bool { return &v }

func TestCLIDevFixtureFreezeCutBlindingUsageAndStrictness(t *testing.T) {
	tmp := t.TempDir()
	fixture := filepath.Join("..", "..", "internal", "newsroom", "testdata", "sports_geography.json")
	manifestPath := filepath.Join(tmp, "manifest.json")
	canonPath := filepath.Join(tmp, "canonical-intake.json")
	cutPath := filepath.Join(tmp, "cut2.json")

	// 1. Freeze development fixture and emit exact canonical intake bytes.
	var stdout, stderr bytes.Buffer
	code := run([]string{"freeze", "--dev-scenario", fixture, "--out", manifestPath, "--canonical-out", canonPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("freeze exit %d stderr=%s", code, stderr.String())
	}
	rawManifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	m, err := newsroomfreeze.ParseManifestJSON(rawManifest)
	if err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	if m.WindowClass != newsroomfreeze.WindowDevelopment {
		t.Fatalf("window class = %q, want development", m.WindowClass)
	}

	// 2. Certify must REFUSE development fixture as holdout_7d (and requires intake bytes).
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"certify-holdout", "--manifest", manifestPath, "--intake", canonPath}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("certify-holdout unexpectedly succeeded on development fixture")
	}

	// Secondary #5 regression: non-canonical --intake (extra trailing space) MUST be refused by cut!
	nonCanonPath := filepath.Join(tmp, "non-canon.json")
	rawCanon, _ := os.ReadFile(canonPath)
	_ = os.WriteFile(nonCanonPath, append(append([]byte(nil), rawCanon...), ' '), 0o644)
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"cut", "--intake", nonCanonPath, "--manifest", manifestPath, "--edition", "2"}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("cut accepted non-canonical --intake bytes instead of failing on InputSHA256")
	}

	// 3. Cut edition 2 from exact canonical intake bytes.
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"cut", "--intake", canonPath, "--manifest", manifestPath, "--edition", "2", "--out", cutPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cut exit %d stderr=%s", code, stderr.String())
	}
	rawCut, err := os.ReadFile(cutPath)
	if err != nil {
		t.Fatalf("read cut: %v", err)
	}
	var cut newsroomfreeze.DeskCut
	if err := json.Unmarshal(rawCut, &cut); err != nil {
		t.Fatalf("decode cut: %v", err)
	}
	if len(cut.Captures) != 10 {
		t.Fatalf("cut 2 captures = %d, want 10", len(cut.Captures))
	}

	// 4. Audit decisions + blind-pack + audit-labels + account-usage end-to-end.
	decisionsPath := filepath.Join(tmp, "decisions.json")
	usagePath := filepath.Join(tmp, "usage.json")
	armsPath := filepath.Join(tmp, "arms.json")
	packetPath := filepath.Join(tmp, "packet.json")
	keyPath := filepath.Join(tmp, "key.json")
	labelsPath := filepath.Join(tmp, "labels.json")
	labelsAuditPath := filepath.Join(tmp, "labels-audit.json")
	usageReportPath := filepath.Join(tmp, "usage-report.json")

	decisions := []newsroomfreeze.ModelDecision{
		{
			ID: "s1", Desk: "sports", Edition: 0, Previous: "",
			Basis: []string{"cap-sports-1", "cap-sports-2", "cap-geo-1"},
			Change: "Game finished while closure reported.", Significance: "Verify access.",
			Prediction: "Venue update arrives.", P: 0.6, Due: "2026-12-27T12:40:00Z",
			Response: "Ask investigation.", Nominate: []string{"game", "arena"},
			Settle: map[string]newsroomfreeze.Settlement{}, UsageIDs: []string{"u-s1"},
		},
		{
			ID: "f1", Desk: "front", Edition: 0, Previous: "",
			Basis: []string{"cap-geo-1"},
			Change: "One closure report.", Significance: "Game better supported.",
			Prediction: "Closure extends.", P: 0.6, Due: "2026-12-27T12:40:00Z",
			Response: "Revisit lead.", Nominations: []string{"s1"},
			Order: []string{"game"}, Omitted: map[string]string{"arena": "Need confirmation."},
			Settle: map[string]newsroomfreeze.Settlement{}, UsageIDs: []string{"u-f1"},
		},
	}
	usage := newsroomfreeze.UsageLedger{
		Schema:         newsroomfreeze.UsageLedgerSchema,
		ManifestSHA256: m.ManifestSHA256,
		ArmID:          "candidate",
		SourceCoverage: newsroomfreeze.AllCompleteSourceCoverage(),
		DayMonitoring: []newsroomfreeze.DayMonitoringStatus{
			{Day: "2026-12-27", Status: newsroomfreeze.MonitoringObserved},
		},
		BacklogSamples: []newsroomfreeze.BacklogSample{
			{At: "2026-12-27T12:30:00Z", QueueDepth: 2, QueueWaitMS: 200},
		},
		Records: []newsroomfreeze.UsageRecord{
			{
				RecordID: "u-s1", ArmID: "candidate", OccurredAt: "2026-12-27T12:29:00Z",
				Stage: newsroomfreeze.StageBeatDecision, Provider: "bedrock",
				RequestedModel: "us.anthropic.claude-haiku-5-5", ServedModel: "us.anthropic.claude-haiku-5-5",
				Status: newsroomfreeze.StatusSucceeded, Attempt: 1,
				InputTokens: 1000, OutputTokens: 200, LatencyMS: 500, DecisionID: "s1", EditionID: "edition-1",
			},
			{
				RecordID: "u-f1", ArmID: "candidate", OccurredAt: "2026-12-27T12:29:30Z",
				Stage: newsroomfreeze.StageFrontDecision, Provider: "bedrock",
				RequestedModel: "us.anthropic.claude-haiku-5-5", ServedModel: "us.anthropic.claude-haiku-5-5",
				Status: newsroomfreeze.StatusSucceeded, Attempt: 1,
				InputTokens: 1200, OutputTokens: 250, LatencyMS: 550, DecisionID: "f1", EditionID: "edition-1",
			},
		},
	}
	writeJSON := func(p string, v any) {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal %s: %v", p, err)
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	writeJSON(decisionsPath, decisions)
	writeJSON(usagePath, usage)

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"audit-decisions", "--intake", canonPath, "--manifest", manifestPath, "--decisions", decisionsPath, "--usage", usagePath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("audit-decisions exit %d stderr=%s", code, stderr.String())
	}

	arms := []newsroomfreeze.ArmEditionOutput{
		{
			ArmID: "candidate", EditionID: "edition-1",
			Items: []newsroomfreeze.ArmStoryItem{
				{
					ItemKey: "story-1", StoryID: "pub-1", PlacementRank: 1, IsLead: true, PrimarySection: "sports",
					Title: "Lakers beat Celtics 112-108", Body: "Corroborated final score.",
					CitedCaptures: []string{"cap-sports-1", "cap-sports-2"},
				},
			},
		},
	}
	writeJSON(armsPath, arms)

	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"blind-pack", "--manifest", manifestPath, "--intake", canonPath, "--arms", armsPath,
		"--salt", "0123456789abcdef0123456789abcdef",
		"--packet-out", packetPath, "--key-out", keyPath,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("blind-pack exit %d stderr=%s", code, stderr.String())
	}
	// Secondary #5 regression: UnblindKey file must be written with 0600 permissions!
	st, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat key: %v", err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("unblind key mode = %o, want 0600", st.Mode().Perm())
	}

	var pkt newsroomfreeze.BlindPacket
	rawPkt, _ := os.ReadFile(packetPath)
	_ = json.Unmarshal(rawPkt, &pkt)

	labelsSub := newsroomfreeze.BlindLabelSubmission{
		PacketSHA256: pkt.PacketSHA256,
		UnblindedAt:  "2026-12-28T12:00:00Z",
		Rubric:       m.Rubric,
		Labels: []newsroomfreeze.BlindLabel{
			{
				BlindItemID: pkt.Items[0].BlindItemID, LabelerID: "ann-1", IncidentID: "inc-game",
				SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true),
				PrimarySection: "sports", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
			},
			{
				BlindItemID: pkt.Items[0].BlindItemID, LabelerID: "ann-2", IncidentID: "inc-game",
				SeparateAngleValid: boolPtr(true), LeadWorthy: boolPtr(true),
				PrimarySection: "sports", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
			},
		},
	}
	writeJSON(labelsPath, labelsSub)

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"audit-labels", "--manifest", manifestPath, "--intake", canonPath, "--packet", packetPath, "--key", keyPath, "--labels", labelsPath, "--out", labelsAuditPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("audit-labels exit %d stderr=%s", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{"account-usage", "--manifest", manifestPath, "--intake", canonPath, "--usage", usagePath, "--packet", packetPath, "--key", keyPath, "--labels", labelsPath, "--out", usageReportPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("account-usage exit %d stderr=%s", code, stderr.String())
	}
	rawUsageRep, err := os.ReadFile(usageReportPath)
	if err != nil {
		t.Fatalf("read usage report: %v", err)
	}
	var usageRep newsroomfreeze.UsageReport
	if err := json.Unmarshal(rawUsageRep, &usageRep); err != nil {
		t.Fatalf("decode usage report: %v", err)
	}
	if usageRep.Totals.Calls != 2 || usageRep.PerCorrectlyCoveredIncident == nil || usageRep.PerCorrectlyCoveredIncident.DistinctCorrectlyCoveredIncidents != 1 {
		t.Fatalf("unexpected CLI usage report: %+v", usageRep)
	}

	// Secondary #5 regression: strict JSON decoding refuses unknown fields in manifest/usage.
	badUsagePath := filepath.Join(tmp, "bad-usage.json")
	_ = os.WriteFile(badUsagePath, []byte(`{"schema":"choir.k27-n0-usage-ledger.v1","unexpected_field":123}`), 0o644)
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"account-usage", "--manifest", manifestPath, "--intake", canonPath, "--usage", badUsagePath}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("account-usage accepted unknown field in usage JSON")
	}

	// 5. Gaps subcommand emits structured production gap report.
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"gaps"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("gaps exit %d stderr=%s", code, stderr.String())
	}
	var gaps []newsroomfreeze.ProductionSourceGap
	if err := json.Unmarshal(stdout.Bytes(), &gaps); err != nil {
		t.Fatalf("decode gaps JSON: %v", err)
	}
	if len(gaps) < 6 {
		t.Fatalf("gaps len = %d, want >= 6", len(gaps))
	}
}
