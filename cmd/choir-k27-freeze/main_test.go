package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	for _, path := range []string{canonPath, manifestPath, cutPath} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0600 {
			t.Errorf("%s mode %o, want 0600", filepath.Base(path), got)
		}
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
	commitmentPath := filepath.Join(tmp, "commitment.json")
	receiptPath := filepath.Join(tmp, "receipt.json")
	labelsPath := filepath.Join(tmp, "labels.json")
	labelsAuditPath := filepath.Join(tmp, "labels-audit.json")
	usageReportPath := filepath.Join(tmp, "usage-report.json")
	usageDiagPath := filepath.Join(tmp, "usage-diag.json")

	decisions := []newsroomfreeze.ModelDecision{
		{
			ID: "s1", Desk: "sports", Edition: 0, Previous: "",
			Basis:  []string{"cap-sports-1", "cap-sports-2", "cap-geo-1"},
			Change: "Game finished while closure reported.", Significance: "Verify access.",
			Prediction: "Venue update arrives.", P: 0.6, Due: "2026-12-27T12:40:00Z",
			Response: "Ask investigation.", Nominate: []string{"game", "arena"},
			Settle: map[string]newsroomfreeze.Settlement{}, UsageIDs: []string{"u-s1"},
		},
		{
			ID: "f1", Desk: "front", Edition: 0, Previous: "",
			Basis:  []string{"cap-geo-1"},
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

	saltFilePath := filepath.Join(tmp, "salt.hex")
	if err := os.WriteFile(saltFilePath, []byte("0123456789abcdef0123456789abcdef\n"), 0o600); err != nil {
		t.Fatalf("write salt file: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"blind-pack", "--manifest", manifestPath, "--intake", canonPath, "--arms", armsPath,
		"--salt-file", saltFilePath,
		"--packet-out", packetPath, "--key-out", keyPath, "--commitment-out", commitmentPath,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("blind-pack exit %d stderr=%s", code, stderr.String())
	}
	// Secondary #5 / DeepSeek #2 regression: UnblindKey file must be written with 0600 permissions!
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
				SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true),
				PrimarySection: "sports", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
			},
			{
				BlindItemID: pkt.Items[0].BlindItemID, LabelerID: "ann-2", IncidentID: "inc-game",
				SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true),
				PrimarySection: "sports", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false),
			},
		},
	}
	writeJSON(labelsPath, labelsSub)

	// External pre-unblinding label custody sealing (takes ZERO key file!).
	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"seal-labels", "--manifest", manifestPath, "--intake", canonPath,
		"--packet", packetPath, "--commitment", commitmentPath, "--labels", labelsPath,
		"--sealed-at", "2026-12-28T11:00:00Z", "--receipt-out", receiptPath,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("seal-labels exit %d stderr=%s", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"audit-labels", "--manifest", manifestPath, "--intake", canonPath,
		"--packet", packetPath, "--key", keyPath, "--commitment", commitmentPath,
		"--receipt", receiptPath, "--labels", labelsPath, "--out", labelsAuditPath,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("audit-labels exit %d stderr=%s", code, stderr.String())
	}

	// DeepSeek #5: account-usage without blind inputs MUST fail closed!
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"account-usage", "--manifest", manifestPath, "--intake", canonPath, "--usage", usagePath}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("account-usage unexpectedly succeeded without blind label inputs or --diagnostic-without-labels")
	}

	// Explicit non-acceptance diagnostic mode MUST emit UsageDiagnosticSchema with acceptance_eligible=false!
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"account-usage", "--manifest", manifestPath, "--intake", canonPath, "--usage", usagePath, "--diagnostic-without-labels", "--out", usageDiagPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("account-usage --diagnostic-without-labels exit %d stderr=%s", code, stderr.String())
	}
	rawDiagRep, _ := os.ReadFile(usageDiagPath)
	var diagRep newsroomfreeze.UsageReport
	if err := json.Unmarshal(rawDiagRep, &diagRep); err != nil {
		t.Fatalf("decode diag report: %v", err)
	}
	if diagRep.Schema != newsroomfreeze.UsageDiagnosticSchema || diagRep.AcceptanceEligible || diagRep.NonAcceptanceReason == "" || diagRep.PerCorrectlyCoveredIncident != nil {
		t.Fatalf("unexpected diagnostic CLI usage report: %+v", diagRep)
	}

	// Offline usage accounting with blind inputs MUST still withhold AcceptanceEligible (single acceptance boundary rule!).
	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"account-usage", "--manifest", manifestPath, "--intake", canonPath, "--usage", usagePath,
		"--packet", packetPath, "--key", keyPath, "--commitment", commitmentPath,
		"--receipt", receiptPath, "--labels", labelsPath, "--out", usageReportPath,
	}, &stdout, &stderr)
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
	if usageRep.Schema != newsroomfreeze.UsageReportSchema || usageRep.AcceptanceEligible || usageRep.NonAcceptanceReason == "" || usageRep.Totals.Calls != 2 || usageRep.PerCorrectlyCoveredIncident == nil || usageRep.PerCorrectlyCoveredIncident.DistinctCorrectlyCoveredIncidents != 1 {
		t.Fatalf("unexpected CLI offline usage report: %+v", usageRep)
	}

	// Single acceptance boundary CLI subcommand: MUST refuse development fixture AND withhold eligibility!
	acceptOutPath := filepath.Join(tmp, "acceptance.json")
	if err := os.WriteFile(acceptOutPath, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(acceptOutPath, 0644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"evaluate-acceptance", "--manifest", manifestPath, "--intake", canonPath,
		"--decisions", decisionsPath, "--usage", usagePath,
		"--packet", packetPath, "--key", keyPath, "--commitment", commitmentPath,
		"--receipt", receiptPath, "--labels", labelsPath, "--out", acceptOutPath,
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("evaluate-acceptance unexpectedly succeeded on development fixture / offline CLI")
	}
	for _, path := range []string{packetPath, keyPath, commitmentPath, receiptPath, labelsAuditPath, usageReportPath, usageDiagPath, acceptOutPath} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0600 {
			t.Errorf("%s mode %o, want 0600", filepath.Base(path), got)
		}
	}
	rawAcc, err := os.ReadFile(acceptOutPath)
	if err != nil {
		t.Fatalf("read withheld acceptance report: %v", err)
	}
	var accRep newsroomfreeze.AcceptanceReport
	if err := json.Unmarshal(rawAcc, &accRep); err != nil {
		t.Fatalf("decode acceptance report: %v", err)
	}
	if accRep.AcceptanceEligible || accRep.NonAcceptanceReason == "" {
		t.Fatalf("expected withheld acceptance report, got: %+v", accRep)
	}

	// Secondary #5 regression: strict JSON decoding refuses unknown fields in manifest/usage.
	badUsagePath := filepath.Join(tmp, "bad-usage.json")
	_ = os.WriteFile(badUsagePath, []byte(`{"schema":"choir.k27-n0-usage-ledger.v1","unexpected_field":123}`), 0o644)
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"account-usage", "--manifest", manifestPath, "--intake", canonPath, "--usage", badUsagePath, "--diagnostic-without-labels"}, &stdout, &stderr)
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
	if len(gaps) < 8 {
		t.Fatalf("gaps len = %d, want >= 8", len(gaps))
	}
}

func TestCLIRejectsExistingKeyAndSymlinkAndHandlesNumericEditionID(t *testing.T) {
	tmp := t.TempDir()
	fixture := filepath.Join("..", "..", "internal", "newsroom", "testdata", "sports_geography.json")
	manifestPath := filepath.Join(tmp, "manifest.json")
	canonPath := filepath.Join(tmp, "canonical-intake.json")
	armsPath := filepath.Join(tmp, "arms.json")

	var stdout, stderr bytes.Buffer
	if code := run([]string{"freeze", "--dev-scenario", fixture, "--out", manifestPath, "--canonical-out", canonPath}, &stdout, &stderr); code != 0 {
		t.Fatalf("freeze failed: %s", stderr.String())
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
	rawArms, _ := json.Marshal(arms)
	_ = os.WriteFile(armsPath, rawArms, 0o644)

	// 1. Pre-existing 0644 key file MUST be REFUSED (never overwritten, no orphan packet/commitment created)!
	existingKeyPath := filepath.Join(tmp, "existing-key.json")
	orphanPkt1 := filepath.Join(tmp, "orphan-pkt-1.json")
	orphanComm1 := filepath.Join(tmp, "orphan-comm-1.json")
	if err := os.WriteFile(existingKeyPath, []byte("preexisting-0644"), 0o644); err != nil {
		t.Fatalf("seed 0644 key file: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	code := run([]string{
		"blind-pack", "--manifest", manifestPath, "--intake", canonPath, "--arms", armsPath,
		"--salt", "0123456789abcdef0123456789abcdef",
		"--packet-out", orphanPkt1, "--key-out", existingKeyPath, "--commitment-out", orphanComm1,
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("blind-pack unexpectedly overwrote pre-existing key output")
	}
	if raw, _ := os.ReadFile(existingKeyPath); string(raw) != "preexisting-0644" {
		t.Fatalf("existing key file was modified: %q", string(raw))
	}
	if _, err := os.Stat(orphanPkt1); !os.IsNotExist(err) {
		t.Fatalf("blind-pack left orphan packet behind on existing key refusal")
	}
	if _, err := os.Stat(orphanComm1); !os.IsNotExist(err) {
		t.Fatalf("blind-pack left orphan commitment behind on existing key refusal")
	}

	// 1b. Pre-existing --commitment-out MUST NOT be overwritten or removed (even if --packet-out would fail)!
	preCommPath := filepath.Join(tmp, "preexisting-comm.json")
	if err := os.WriteFile(preCommPath, []byte("preexisting-commitment-content"), 0o644); err != nil {
		t.Fatalf("seed preexisting commitment: %v", err)
	}
	preCommKey := filepath.Join(tmp, "precomm-key.json")
	preCommPkt := filepath.Join(tmp, "precomm-pkt.json")
	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"blind-pack", "--manifest", manifestPath, "--intake", canonPath, "--arms", armsPath,
		"--salt", "0123456789abcdef0123456789abcdef",
		"--packet-out", preCommPkt, "--key-out", preCommKey, "--commitment-out", preCommPath,
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("blind-pack unexpectedly overwrote pre-existing --commitment-out")
	}
	if raw, err := os.ReadFile(preCommPath); err != nil || string(raw) != "preexisting-commitment-content" {
		t.Fatalf("pre-existing --commitment-out was modified or removed: err=%v content=%q", err, string(raw))
	}
	if _, err := os.Lstat(preCommKey); !os.IsNotExist(err) {
		t.Fatalf("blind-pack created --key-out despite pre-existing --commitment-out")
	}
	if _, err := os.Lstat(preCommPkt); !os.IsNotExist(err) {
		t.Fatalf("blind-pack created --packet-out despite pre-existing --commitment-out")
	}

	// 1c. Pre-existing --packet-out MUST NOT be overwritten or removed!
	prePktPath := filepath.Join(tmp, "preexisting-pkt.json")
	if err := os.WriteFile(prePktPath, []byte("preexisting-packet-content"), 0o644); err != nil {
		t.Fatalf("seed preexisting packet: %v", err)
	}
	prePktKey := filepath.Join(tmp, "prepkt-key.json")
	prePktComm := filepath.Join(tmp, "prepkt-comm.json")
	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"blind-pack", "--manifest", manifestPath, "--intake", canonPath, "--arms", armsPath,
		"--salt", "0123456789abcdef0123456789abcdef",
		"--packet-out", prePktPath, "--key-out", prePktKey, "--commitment-out", prePktComm,
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("blind-pack unexpectedly overwrote pre-existing --packet-out")
	}
	if raw, err := os.ReadFile(prePktPath); err != nil || string(raw) != "preexisting-packet-content" {
		t.Fatalf("pre-existing --packet-out was modified or removed: err=%v content=%q", err, string(raw))
	}
	if _, err := os.Lstat(prePktKey); !os.IsNotExist(err) {
		t.Fatalf("blind-pack created --key-out despite pre-existing --packet-out")
	}
	if _, err := os.Lstat(prePktComm); !os.IsNotExist(err) {
		t.Fatalf("blind-pack created --commitment-out despite pre-existing --packet-out")
	}

	// 1d. Stale account-usage help text must NOT claim account-usage produces acceptance reports!
	stdout.Reset()
	stderr.Reset()
	_ = run([]string{"account-usage", "--help"}, &stdout, &stderr)
	if strings.Contains(stderr.String(), "required for acceptance report") {
		t.Fatalf("account-usage --help still carries stale acceptance-report wording:\n%s", stderr.String())
	}

	// 2. Existing symlink (even dangling!) at --key-out MUST be REFUSED and target untouched!
	danglingTarget := filepath.Join(tmp, "dangling-target.json")
	symlinkKeyPath := filepath.Join(tmp, "symlink-key.json")
	if err := os.Symlink(danglingTarget, symlinkKeyPath); err != nil {
		t.Fatalf("create symlink: %v", err)
	}
	orphanPkt2 := filepath.Join(tmp, "orphan-pkt-2.json")
	orphanComm2 := filepath.Join(tmp, "orphan-comm-2.json")
	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"blind-pack", "--manifest", manifestPath, "--intake", canonPath, "--arms", armsPath,
		"--salt", "0123456789abcdef0123456789abcdef",
		"--packet-out", orphanPkt2, "--key-out", symlinkKeyPath, "--commitment-out", orphanComm2,
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("blind-pack unexpectedly followed symlink key output")
	}
	if _, err := os.Stat(danglingTarget); !os.IsNotExist(err) {
		t.Fatal("blind-pack created file through dangling symlink")
	}

	// 3. Missing parent dir for --key-out MUST NOT leave --packet-out or --commitment-out behind!
	orphanPkt3 := filepath.Join(tmp, "orphan-pkt-3.json")
	orphanComm3 := filepath.Join(tmp, "orphan-comm-3.json")
	badKeyPath := filepath.Join(tmp, "no-such-dir", "key.json")
	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"blind-pack", "--manifest", manifestPath, "--intake", canonPath, "--arms", armsPath,
		"--salt", "0123456789abcdef0123456789abcdef",
		"--packet-out", orphanPkt3, "--key-out", badKeyPath, "--commitment-out", orphanComm3,
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("blind-pack unexpectedly succeeded with missing key parent dir")
	}
	if _, err := os.Stat(orphanPkt3); !os.IsNotExist(err) {
		t.Fatalf("blind-pack left orphan packet file behind when key write failed (err=%v)", err)
	}
	if _, err := os.Stat(orphanComm3); !os.IsNotExist(err) {
		t.Fatalf("blind-pack left orphan commitment file behind when key write failed (err=%v)", err)
	}

	// 3b. Partial failure when --packet-out link fails (e.g. existing directory at --packet-out)
	// MUST clean up BOTH --key-out AND --commitment-out so retry on the same --key-out succeeds!
	packetDirCollision := filepath.Join(tmp, "packet-is-dir")
	if err := os.Mkdir(packetDirCollision, 0o755); err != nil {
		t.Fatalf("mkdir packet collision: %v", err)
	}
	rollbackKeyPath := filepath.Join(tmp, "rollback-key.json")
	rollbackCommPath := filepath.Join(tmp, "rollback-comm.json")
	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"blind-pack", "--manifest", manifestPath, "--intake", canonPath, "--arms", armsPath,
		"--salt", "0123456789abcdef0123456789abcdef",
		"--packet-out", packetDirCollision, "--key-out", rollbackKeyPath, "--commitment-out", rollbackCommPath,
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("blind-pack unexpectedly succeeded when --packet-out is a directory")
	}
	if _, err := os.Lstat(rollbackKeyPath); !os.IsNotExist(err) {
		t.Fatalf("blind-pack left orphan --key-out behind on packet-out link failure (err=%v)", err)
	}
	if _, err := os.Lstat(rollbackCommPath); !os.IsNotExist(err) {
		t.Fatalf("blind-pack left orphan --commitment-out behind on packet-out link failure (err=%v)", err)
	}
	// Retrying with the same --key-out and a valid --packet-out MUST now succeed!
	retryPacketPath := filepath.Join(tmp, "retry-packet.json")
	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"blind-pack", "--manifest", manifestPath, "--intake", canonPath, "--arms", armsPath,
		"--salt", "0123456789abcdef0123456789abcdef",
		"--packet-out", retryPacketPath, "--key-out", rollbackKeyPath, "--commitment-out", rollbackCommPath,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("blind-pack retry after partial failure rollback failed (exit %d): %s", code, stderr.String())
	}

	for _, collision := range []string{"alias", "race"} {
		t.Run(collision, func(t *testing.T) {
			d := t.TempDir()
			key, comm, pkt := filepath.Join(d, "key"), filepath.Join(d, "comm"), filepath.Join(d, "packet")
			if collision == "alias" {
				pkt = key
			} else {
				original := linkFile
				defer func() { linkFile = original }()
				linkFile = func(src, dst string) error {
					if dst == pkt {
						if err := os.WriteFile(pkt, []byte("other"), 0600); err != nil {
							t.Fatal(err)
						}
					}
					return original(src, dst)
				}
			}
			if run([]string{"blind-pack", "--manifest", manifestPath, "--intake", canonPath, "--arms", armsPath, "--salt", "0123456789abcdef0123456789abcdef", "--packet-out", pkt, "--key-out", key, "--commitment-out", comm}, &stdout, &stderr) == 0 {
				t.Error("collision succeeded")
			}
			if collision == "race" {
				if b, err := os.ReadFile(pkt); err != nil || string(b) != "other" {
					t.Fatal("competing output replaced")
				}
			}
			for _, out := range []string{key, comm} {
				if _, err := os.Lstat(out); !os.IsNotExist(err) {
					t.Error("orphan", out)
				}
			}
		})
	}
	// 3c. Injected mid-commit link failure on the final --packet-out link AFTER
	// --key-out and --commitment-out succeeded MUST roll back BOTH --key-out AND
	// --commitment-out, leave zero temp files, and allow immediate retry!
	injDir := t.TempDir()
	injKey := filepath.Join(injDir, "inj-key.json")
	injComm := filepath.Join(injDir, "inj-comm.json")
	injPkt := filepath.Join(injDir, "inj-pkt.json")
	origLink := linkFile
	linkFile = func(oldpath, newpath string) error {
		if newpath == injPkt {
			return fmt.Errorf("injected packet link I/O error")
		}
		return origLink(oldpath, newpath)
	}
	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"blind-pack", "--manifest", manifestPath, "--intake", canonPath, "--arms", armsPath,
		"--salt", "0123456789abcdef0123456789abcdef",
		"--packet-out", injPkt, "--key-out", injKey, "--commitment-out", injComm,
	}, &stdout, &stderr)
	linkFile = origLink
	if code == 0 {
		t.Fatal("blind-pack unexpectedly succeeded despite injected packet link error")
	}
	entries, err := os.ReadDir(injDir)
	if err != nil {
		t.Fatalf("readdir injDir: %v", err)
	}
	if len(entries) != 0 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("blind-pack left orphan files after injected final link failure: %s", strings.Join(names, ", "))
	}
	// Immediate retry on the exact same paths MUST succeed!
	stdout.Reset()
	stderr.Reset()
	code = run([]string{
		"blind-pack", "--manifest", manifestPath, "--intake", canonPath, "--arms", armsPath,
		"--salt", "0123456789abcdef0123456789abcdef",
		"--packet-out", injPkt, "--key-out", injKey, "--commitment-out", injComm,
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("blind-pack retry after injected rollback failed (exit %d): %s", code, stderr.String())
	}

	// 4. runCut must match exact numeric EditionID before falling back to zero-based integer index!
	var canonStream newsroomfreeze.IntakeStream
	rawCanon, _ := os.ReadFile(canonPath)
	if err := json.Unmarshal(rawCanon, &canonStream); err != nil {
		t.Fatalf("unmarshal canon: %v", err)
	}
	canonStream.Editions[0].EditionID = "1"
	canonStream.Editions[1].EditionID = "2"
	canonStream.Editions[2].EditionID = "3"
	canonStream.Editions[3].EditionID = "4"
	numIntakePath := filepath.Join(tmp, "num-intake.json")
	numManifestPath := filepath.Join(tmp, "num-manifest.json")
	numCanonPath := filepath.Join(tmp, "num-canon.json")
	rawNumIn, _ := json.Marshal(canonStream)
	_ = os.WriteFile(numIntakePath, rawNumIn, 0o644)
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"freeze", "--intake", numIntakePath, "--out", numManifestPath, "--canonical-out", numCanonPath}, &stdout, &stderr); code != 0 {
		t.Fatalf("freeze numeric editions failed: %s", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"cut", "--intake", numCanonPath, "--manifest", numManifestPath, "--edition", "1"}, &stdout, &stderr); code != 0 {
		t.Fatalf("cut --edition 1 failed: %s", stderr.String())
	}
	var numCut newsroomfreeze.DeskCut
	if err := json.Unmarshal(stdout.Bytes(), &numCut); err != nil {
		t.Fatalf("decode numeric cut: %v", err)
	}
	if numCut.EditionID != "1" || numCut.EditionIndex != 0 {
		t.Fatalf("cut --edition 1 resolved to EditionID=%q EditionIndex=%d, want EditionID=\"1\" EditionIndex=0", numCut.EditionID, numCut.EditionIndex)
	}
}

func cliHoldoutFixture() (newsroomfreeze.IntakeStream, []newsroomfreeze.BacklogSample, []newsroomfreeze.UsageRecord) {
	start := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	end := start.Add(7 * 24 * time.Hour)

	var arrivals []newsroomfreeze.ArrivalRecord
	var editions []newsroomfreeze.EditionCutoff
	var monitoring []newsroomfreeze.DayMonitoringStatus
	var backlog []newsroomfreeze.BacklogSample
	var usageRecs []newsroomfreeze.UsageRecord

	for day := 0; day < 7; day++ {
		dayStart := start.Add(time.Duration(day) * 24 * time.Hour)
		dayStr := dayStart.Format("2006-01-02")
		monitoring = append(monitoring, newsroomfreeze.DayMonitoringStatus{
			Day: dayStr, Status: newsroomfreeze.MonitoringObserved,
		})
		arrived := dayStart.Add(2 * time.Hour)
		avail := arrived.Add(5 * time.Minute)
		arrivals = append(arrivals, newsroomfreeze.ArrivalRecord{
			DeliveryID: fmt.Sprintf("del-d%d", day+1), CaptureID: fmt.Sprintf("cap-d%d", day+1),
			SourceID: "rss:wire-alpha", PublisherKey: "alpha.example",
			URL:   fmt.Sprintf("https://alpha.example/story-%d", day+1),
			Title: fmt.Sprintf("Day %d report", day+1), Body: fmt.Sprintf("Verified public report for day %d.", day+1),
			Entities: []string{"entity:city:geneva"}, Labels: []string{"world_untrusted"},
			EvidenceVerified: true, AttributionStatus: "resolved", RelayKind: "original",
			SourceStatus: "registered", SearchProvenanceKnown: true,
			ArrivedAt: arrived.Format(time.RFC3339), AvailableAt: avail.Format(time.RFC3339),
		})
		editions = append(editions, newsroomfreeze.EditionCutoff{
			EditionID: fmt.Sprintf("ed-day-%d", day+1),
			Clock:     dayStart.Add(12 * time.Hour).Format(time.RFC3339),
		})
		backlog = append(backlog, newsroomfreeze.BacklogSample{
			At: dayStart.Add(3 * time.Hour).Format(time.RFC3339), QueueDepth: 1, QueueWaitMS: 120,
		})
		usageRecs = append(usageRecs, newsroomfreeze.UsageRecord{
			RecordID: fmt.Sprintf("u-emb-d%d", day+1), ArmID: "candidate",
			OccurredAt: dayStart.Add(3 * time.Hour).Format(time.RFC3339),
			Stage:      newsroomfreeze.StageEmbedding, Provider: "local",
			RequestedModel: "embeddinggemma-2", ServedModel: "embeddinggemma-2",
			Status: newsroomfreeze.StatusSucceeded, Attempt: 1, InputTokens: 500, LatencyMS: 40,
		})
	}
	usageRecs = append(usageRecs,
		newsroomfreeze.UsageRecord{
			RecordID: "u-b1", ArmID: "candidate", OccurredAt: "2026-12-20T05:00:00Z",
			Stage: newsroomfreeze.StageBeatDecision, Provider: "bedrock",
			RequestedModel: "us.anthropic.claude-haiku-5-5", ServedModel: "us.anthropic.claude-haiku-5-5",
			Status: newsroomfreeze.StatusSucceeded, Attempt: 1, InputTokens: 1000, OutputTokens: 200, LatencyMS: 400,
			DecisionID: "b1", EditionID: "ed-day-1",
		},
		newsroomfreeze.UsageRecord{
			RecordID: "u-f1", ArmID: "candidate", OccurredAt: "2026-12-20T06:00:00Z",
			Stage: newsroomfreeze.StageFrontDecision, Provider: "bedrock",
			RequestedModel: "us.anthropic.claude-haiku-5-5", ServedModel: "us.anthropic.claude-haiku-5-5",
			Status: newsroomfreeze.StatusSucceeded, Attempt: 1, InputTokens: 1200, OutputTokens: 250, LatencyMS: 450,
			DecisionID: "f1", EditionID: "ed-day-1",
		},
	)

	intake := newsroomfreeze.IntakeStream{
		Schema: newsroomfreeze.IntakeSchema,
		Scope: newsroomfreeze.FreezeScope{
			Environment: "staging-holdout-fixture", ComputerID: "computer-paper", OwnerScope: "public-autopaper",
		},
		WindowClass: newsroomfreeze.WindowHoldout7D,
		WindowStart: start.Format(time.RFC3339), WindowEnd: end.Format(time.RFC3339),
		BaselineSHA:   "7233599a9e3b4d17453fba419cb8b0675db59261",
		PrivacyStatus: newsroomfreeze.PrivacySanitizedPublic,
		JudgeVersions: map[string]string{"event_join": "~typesafe/jev-1.14"},
		ModelVersions: map[string]string{
			"baseline":  "opencode-go/iceman-contributor-free",
			"candidate": "bedrock/us.anthropic.claude-haiku-5-5",
		},
		Beats:        []newsroomfreeze.BeatSpec{{Slug: "world", Label: "World"}},
		CostSchedule: newsroomfreeze.DefaultAuthorizedCostSchedule(),
		Rubric: newsroomfreeze.LabelRubric{
			RubricVersion: "k27-holdout-rubric-v1", MinInformativeSample: 1, MinLabelersPerItem: 2,
			AllowedSections: []string{"world"}, UncertaintyMethod: "bootstrap-1000-cluster-by-incident",
		},
		DayMonitoring: monitoring, Arrivals: arrivals, Editions: editions,
	}

	return intake, backlog, usageRecs
}

func TestCLIEvaluateAcceptanceValid7DayHoldoutWithheldWithoutAuthority(t *testing.T) {
	tmp := t.TempDir()
	intake, backlog, usageRecs := cliHoldoutFixture()
	monitoring := intake.DayMonitoring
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

	intakePath := filepath.Join(tmp, "intake.json")
	manifestPath := filepath.Join(tmp, "manifest.json")
	canonPath := filepath.Join(tmp, "canon.json")
	decisionsPath := filepath.Join(tmp, "decisions.json")
	usagePath := filepath.Join(tmp, "usage.json")
	armsPath := filepath.Join(tmp, "arms.json")
	packetPath := filepath.Join(tmp, "packet.json")
	keyPath := filepath.Join(tmp, "key.json")
	commitmentPath := filepath.Join(tmp, "commitment.json")
	labelsPath := filepath.Join(tmp, "labels.json")
	receiptPath := filepath.Join(tmp, "receipt.json")
	acceptOutPath := filepath.Join(tmp, "acceptance.json")

	writeJSON(intakePath, intake)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"freeze", "--intake", intakePath, "--out", manifestPath, "--canonical-out", canonPath}, &stdout, &stderr); code != 0 {
		t.Fatalf("freeze 7d holdout failed: %s", stderr.String())
	}
	rawM, _ := os.ReadFile(manifestPath)
	m, err := newsroomfreeze.ParseManifestJSON(rawM)
	if err != nil {
		t.Fatalf("parse manifest: %v", err)
	}

	decisions := []newsroomfreeze.ModelDecision{
		{
			ID: "b1", Desk: "world", Edition: 0, Previous: "", Basis: []string{"cap-d1"},
			Change: "Day 1 report.", Significance: "Public update.", Prediction: "Follow-up arrives.",
			P: 0.6, Due: "2026-12-21T12:00:00Z", Response: "Nominate Geneva.",
			Nominate: []string{"geneva"}, Settle: map[string]newsroomfreeze.Settlement{}, UsageIDs: []string{"u-b1"},
		},
		{
			ID: "f1", Desk: "front", Edition: 0, Previous: "", Basis: []string{"cap-d1"},
			Change: "World nominated Geneva.", Significance: "Top story.", Prediction: "Corroboration arrives.",
			P: 0.6, Due: "2026-12-21T12:00:00Z", Response: "Lead Geneva.",
			Nominations: []string{"b1"}, Order: []string{"geneva"}, Omitted: map[string]string{},
			Settle: map[string]newsroomfreeze.Settlement{}, UsageIDs: []string{"u-f1"},
		},
	}
	usage := newsroomfreeze.UsageLedger{
		Schema: newsroomfreeze.UsageLedgerSchema, ManifestSHA256: m.ManifestSHA256, ArmID: "candidate",
		SourceCoverage: newsroomfreeze.AllCompleteSourceCoverage(), DayMonitoring: monitoring,
		BacklogSamples: backlog, Records: usageRecs,
	}
	arms := []newsroomfreeze.ArmEditionOutput{{
		ArmID: "candidate", EditionID: "ed-day-1",
		Items: []newsroomfreeze.ArmStoryItem{{
			ItemKey: "k1", StoryID: "s1", PlacementRank: 1, IsLead: true, PrimarySection: "world",
			Title: "Geneva talks", Body: "Verified report.", CitedCaptures: []string{"cap-d1"},
		}},
	}}
	writeJSON(decisionsPath, decisions)
	writeJSON(usagePath, usage)
	writeJSON(armsPath, arms)

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{
		"blind-pack", "--manifest", manifestPath, "--intake", canonPath, "--arms", armsPath,
		"--salt", "0123456789abcdef0123456789abcdef",
		"--packet-out", packetPath, "--key-out", keyPath, "--commitment-out", commitmentPath,
	}, &stdout, &stderr); code != 0 {
		t.Fatalf("blind-pack 7d failed: %s", stderr.String())
	}
	rawPkt, _ := os.ReadFile(packetPath)
	pkt, _ := newsroomfreeze.ParseBlindPacketJSON(rawPkt)
	labelsSub := newsroomfreeze.BlindLabelSubmission{
		PacketSHA256: pkt.PacketSHA256, UnblindedAt: "2026-12-28T12:00:00Z", Rubric: m.Rubric,
		Labels: []newsroomfreeze.BlindLabel{
			{BlindItemID: pkt.Items[0].BlindItemID, LabelerID: "ann-1", IncidentID: "inc-geneva", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			{BlindItemID: pkt.Items[0].BlindItemID, LabelerID: "ann-2", IncidentID: "inc-geneva", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "world", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		},
	}
	writeJSON(labelsPath, labelsSub)

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{
		"seal-labels", "--manifest", manifestPath, "--intake", canonPath,
		"--packet", packetPath, "--commitment", commitmentPath, "--labels", labelsPath,
		"--sealed-at", "2026-12-28T11:00:00Z", "--receipt-out", receiptPath,
	}, &stdout, &stderr); code != 0 {
		t.Fatalf("seal-labels 7d failed: %s", stderr.String())
	}

	// Valid certified 7-day holdout + audited decisions + blind inputs via offline CLI
	// MUST pass all offline checks and STILL withhold eligibility specifically because
	// no independent external custody anchor authority is available!
	stdout.Reset()
	stderr.Reset()
	code := run([]string{
		"evaluate-acceptance", "--manifest", manifestPath, "--intake", canonPath,
		"--decisions", decisionsPath, "--usage", usagePath,
		"--packet", packetPath, "--key", keyPath, "--commitment", commitmentPath,
		"--receipt", receiptPath, "--labels", labelsPath, "--out", acceptOutPath,
	}, &stdout, &stderr)
	if code == 0 {
		t.Fatal("evaluate-acceptance unexpectedly exited 0 without external custody anchor authority")
	}
	rawAcc, err := os.ReadFile(acceptOutPath)
	if err != nil {
		t.Fatalf("read withheld acceptance report: %v", err)
	}
	acc, err := newsroomfreeze.ParseAcceptanceReportJSON(rawAcc)
	if err != nil {
		t.Fatalf("parse withheld acceptance report: %v", err)
	}
	if acc.Schema != newsroomfreeze.AcceptanceReportSchema ||
		acc.AcceptanceEligible ||
		acc.NonAcceptanceReason != "external_custody_anchor_authority_unavailable" ||
		acc.DecisionAudit == nil || acc.LabelAudit == nil || acc.UsageReport == nil ||
		acc.UsageReport.PerCorrectlyCoveredIncident == nil ||
		acc.UsageReport.PerCorrectlyCoveredIncident.DistinctCorrectlyCoveredIncidents != 1 {
		t.Fatalf("unexpected withheld 7-day acceptance report: %+v", acc)
	}
}
