package newsroomfreeze

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// testCustodyAuthority is an isolated test-only append-only external custody
// log signed with a secret key the offline bundle does not possess. It records
// anchored digests in append-only order and never allows retroactive rewrites.
type testCustodyAuthority struct {
	authorityID string
	secret      []byte
	nextIndex   int64
	entries     map[string]VerifiedCustodyAnchor
}

func newTestCustodyAuthority(authorityID string) *testCustodyAuthority {
	return &testCustodyAuthority{
		authorityID: authorityID,
		secret:      []byte("independent-test-custody-authority-secret-v1"),
		nextIndex:   1,
		entries:     map[string]VerifiedCustodyAnchor{},
	}
}

func (a *testCustodyAuthority) sign(anchorID, kind, sha string, at time.Time, idx int64) string {
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(a.authorityID))
	mac.Write([]byte{0})
	mac.Write([]byte(anchorID))
	mac.Write([]byte{0})
	mac.Write([]byte(kind))
	mac.Write([]byte{0})
	mac.Write([]byte(sha))
	mac.Write([]byte{0})
	mac.Write([]byte(canonicalTime(at)))
	mac.Write([]byte{0})
	mac.Write([]byte(fmt.Sprintf("%d", idx)))
	return hex.EncodeToString(mac.Sum(nil))
}

func (a *testCustodyAuthority) Anchor(t *testing.T, subjectKind, subjectSHA, atRFC3339 string) ExternalCustodyAnchor {
	t.Helper()
	at, err := parseStrictTime(atRFC3339)
	if err != nil {
		t.Fatalf("parse anchor time: %v", err)
	}
	idx := a.nextIndex
	a.nextIndex++
	id := fmt.Sprintf("anc-%04d", idx)
	proof := a.sign(id, subjectKind, subjectSHA, at, idx)
	a.entries[id] = VerifiedCustodyAnchor{
		AuthorityID:   a.authorityID,
		AnchorID:      id,
		SubjectKind:   subjectKind,
		SubjectSHA256: subjectSHA,
		AnchoredAt:    at,
		LogIndex:      idx,
	}
	return ExternalCustodyAnchor{
		AnchorID:      id,
		AuthorityID:   a.authorityID,
		SubjectKind:   subjectKind,
		SubjectSHA256: subjectSHA,
		AnchoredAt:    canonicalTime(at),
		LogIndex:      idx,
		Proof:         proof,
	}
}

func (a *testCustodyAuthority) VerifyCustodyAnchor(anchor ExternalCustodyAnchor) (VerifiedCustodyAnchor, error) {
	if anchor.AuthorityID != a.authorityID {
		return VerifiedCustodyAnchor{}, fmt.Errorf("unknown authority %q", anchor.AuthorityID)
	}
	rec, ok := a.entries[anchor.AnchorID]
	if !ok {
		return VerifiedCustodyAnchor{}, fmt.Errorf("anchor %q not found in append-only authority log", anchor.AnchorID)
	}
	wantProof := a.sign(rec.AnchorID, rec.SubjectKind, rec.SubjectSHA256, rec.AnchoredAt, rec.LogIndex)
	if !hmac.Equal([]byte(anchor.Proof), []byte(wantProof)) {
		return VerifiedCustodyAnchor{}, fmt.Errorf("anchor %q invalid proof", anchor.AnchorID)
	}
	if anchor.SubjectKind != rec.SubjectKind || anchor.SubjectSHA256 != rec.SubjectSHA256 || anchor.LogIndex != rec.LogIndex {
		return VerifiedCustodyAnchor{}, fmt.Errorf("anchor %q fields do not match immutable authority log entry", anchor.AnchorID)
	}
	return rec, nil
}

func makeCompleteAcceptanceFixture(t *testing.T) (AcceptanceInputs, *testCustodyAuthority) {
	t.Helper()
	stream := makeValid7DayIntake(t)
	m, canon, err := FreezeIntake(stream)
	if err != nil {
		t.Fatalf("FreezeIntake: %v", err)
	}
	ledger := makeComplete7DayUsage(t, m)

	// Build real continuing beat & front decisions matching every beat_decision /
	// front_decision usage record in makeComplete7DayUsage:
	//   - ed-day-1 (idx 0): d1-beat (add usage u-d1-beat) + d1-front (rec-front-d1)
	//   - ed-day-3 (idx 2): d3-beat (rec-fail-d3 + rec-retry-d3) + d3-front (add usage u-d3-front)
	ledger.Records = append(ledger.Records,
		UsageRecord{
			RecordID: "u-d1-beat", ArmID: "candidate", OccurredAt: "2026-12-20T05:30:00Z",
			Stage: StageBeatDecision, Provider: "bedrock",
			RequestedModel: "us.anthropic.claude-haiku-5-5", ServedModel: "us.anthropic.claude-haiku-5-5",
			Status: StatusSucceeded, Attempt: 1,
			InputTokens: 1100, OutputTokens: 200, LatencyMS: 450,
			DecisionID: "d1-beat", EditionID: "ed-day-1",
		},
		UsageRecord{
			RecordID: "u-d3-front", ArmID: "candidate", OccurredAt: "2026-12-22T06:00:00Z",
			Stage: StageFrontDecision, Provider: "bedrock",
			RequestedModel: "us.anthropic.claude-haiku-5-5", ServedModel: "us.anthropic.claude-haiku-5-5",
			Status: StatusSucceeded, Attempt: 1,
			InputTokens: 1300, OutputTokens: 260, LatencyMS: 520,
			DecisionID: "d3-front", EditionID: "ed-day-3",
		},
	)

	decisions := []ModelDecision{
		{
			ID: "d1-beat", Desk: "world", Edition: 0, Previous: "",
			Basis: []string{"cap-d1-a"}, Change: "Initial Geneva report arrived.",
			Significance: "Public diplomacy update.", Prediction: "Follow-up arrives by day 2.",
			P: 0.6, Due: "2026-12-21T12:00:00Z", Response: "Nominate Geneva update.",
			Nominate: []string{"geneva"}, Settle: map[string]Settlement{},
			UsageIDs: []string{"u-d1-beat"},
		},
		{
			ID: "d1-front", Desk: "front", Edition: 0, Previous: "",
			Basis: []string{"cap-d1-a"}, Change: "World beat nominated Geneva.",
			Significance: "Top morning public development.", Prediction: "Second wire corroborates by day 2.",
			P: 0.65, Due: "2026-12-21T12:00:00Z", Response: "Lead with Geneva.",
			Nominations: []string{"d1-beat"}, Order: []string{"geneva"},
			Omitted: map[string]string{}, Settle: map[string]Settlement{},
			UsageIDs: []string{"rec-front-d1"},
		},
		{
			ID: "d3-beat", Desk: "world", Edition: 2, Previous: "d1-beat",
			Basis: []string{"cap-d2-a", "cap-d3-a"}, Change: "Day-2 and day-3 dispatches arrived.",
			Significance: "Continuing Geneva development.", Prediction: "Further update by day 4.",
			P: 0.6, Due: "2026-12-23T12:00:00Z", Response: "Keep Geneva on beat.",
			Nominate: []string{"geneva"},
			Settle:   map[string]Settlement{"d1-beat": {Outcome: "met", Witness: "cap-d2-a"}},
			UsageIDs: []string{"rec-fail-d3", "rec-retry-d3"},
		},
		{
			ID: "d3-front", Desk: "front", Edition: 2, Previous: "d1-front",
			Basis: []string{"cap-d2-a", "cap-d3-a"}, Change: "World beat renewed Geneva nomination.",
			Significance: "Sustained verified coverage.", Prediction: "Ongoing day-4 developments.",
			P: 0.6, Due: "2026-12-23T12:00:00Z", Response: "Maintain Geneva lead.",
			Nominations: []string{"d3-beat"}, Order: []string{"geneva"},
			Omitted:  map[string]string{},
			Settle:   map[string]Settlement{"d1-front": {Outcome: "met", Witness: "cap-d2-a"}},
			UsageIDs: []string{"u-d3-front"},
		},
	}

	blindIn := makeVerifiedBlindInputs(t, m, canon, "candidate")
	// Add a real disputed item resolved AFTER commitment anchor (2026-12-27T13:00Z) and BEFORE sealedAt (2026-12-28T11:00Z).
	auth := newTestCustodyAuthority("ext-log-prod-1")
	commAnchor := auth.Anchor(t, AnchorSubjectBlindCommitment, blindIn.Commitment.CommitmentSHA256, "2026-12-27T13:00:00Z")
	rcptAnchor := auth.Anchor(t, AnchorSubjectLabelCustodyReceipt, blindIn.Receipt.ReceiptSHA256, "2026-12-28T11:05:00Z")

	return AcceptanceInputs{
		Manifest:           m,
		CanonicalIntake:    canon,
		Decisions:          decisions,
		UsageLedger:        ledger,
		BlindInputs:        &blindIn,
		CommitmentAnchor:   &commAnchor,
		LabelReceiptAnchor: &rcptAnchor,
	}, auth
}

func TestAcceptanceBoundaryPassesWhenAllFivePillarsVerified(t *testing.T) {
	in, auth := makeCompleteAcceptanceFixture(t)
	rep, err := EvaluateAcceptance(in, auth)
	if err != nil {
		t.Fatalf("EvaluateAcceptance failed: %v", err)
	}
	if rep.Schema != AcceptanceReportSchema || !rep.AcceptanceEligible || rep.NonAcceptanceReason != "" {
		t.Fatalf("unexpected acceptance report header: %+v", rep)
	}
	if err := VerifyAcceptanceReport(rep, in, auth); err != nil {
		t.Fatalf("VerifyAcceptanceReport failed: %v", err)
	}
	if rep.CommitmentAnchor == nil || rep.LabelReceiptAnchor == nil || rep.CommitmentAnchor.LogIndex != 1 || rep.LabelReceiptAnchor.LogIndex != 2 {
		t.Fatalf("unexpected external anchor attestations: comm=%+v rcpt=%+v", rep.CommitmentAnchor, rep.LabelReceiptAnchor)
	}
	if rep.DecisionAudit == nil || rep.DecisionAudit.LinkedUsageRecords != 5 {
		t.Fatalf("unexpected embedded decision audit: %+v", rep.DecisionAudit)
	}
	if rep.UsageReport == nil || rep.UsageReport.PerCorrectlyCoveredIncident == nil || rep.UsageReport.PerCorrectlyCoveredIncident.DistinctCorrectlyCoveredIncidents != 2 {
		t.Fatalf("unexpected embedded usage report: %+v", rep.UsageReport)
	}

	// Single trust boundary for serialized reports:
	// 1. Rehashed report modifying nested UsageReport MUST fail VerifyAcceptanceReport!
	rehashedUsage := rep
	modUsage := *rep.UsageReport
	modUsage.Totals.SpendUSD = 0.000001
	rehashedUsage.UsageReport = &modUsage
	rehashedUsage.AcceptanceSHA256 = ""
	rawRehashedUsage, _ := json.Marshal(rehashedUsage)
	rehashedUsage.AcceptanceSHA256 = sha256Hex(rawRehashedUsage)
	if err := VerifyAcceptanceReport(rehashedUsage, in, auth); err == nil {
		t.Fatal("VerifyAcceptanceReport accepted rehashed report with tampered nested usage!")
	}

	// 2. Rehashed report modifying nested CommitmentAnchor MUST fail VerifyAcceptanceReport!
	rehashedAnchor := rep
	modAnchor := *rep.CommitmentAnchor
	modAnchor.LogIndex = 999
	rehashedAnchor.CommitmentAnchor = &modAnchor
	rehashedAnchor.AcceptanceSHA256 = ""
	rawRehashedAnchor, _ := json.Marshal(rehashedAnchor)
	rehashedAnchor.AcceptanceSHA256 = sha256Hex(rawRehashedAnchor)
	if err := VerifyAcceptanceReport(rehashedAnchor, in, auth); err == nil {
		t.Fatal("VerifyAcceptanceReport accepted rehashed report with tampered nested anchor!")
	}

	// 3. Valid serialized report verified with missing authority (nil) MUST fail!
	if err := VerifyAcceptanceReport(rep, in, nil); err == nil {
		t.Fatal("VerifyAcceptanceReport accepted serialized report with nil authority!")
	}

	// 4. Valid serialized report verified against changed source inputs MUST fail!
	changedIn := in
	changedIn.UsageLedger.Records = append([]UsageRecord(nil), in.UsageLedger.Records...)
	changedIn.UsageLedger.Records[0].LatencyMS += 10
	if err := VerifyAcceptanceReport(rep, changedIn, auth); err == nil {
		t.Fatal("VerifyAcceptanceReport accepted serialized report against modified source inputs!")
	}
}

func TestAcceptanceBoundaryWithholdsEligibilityWithoutExternalAuthority(t *testing.T) {
	in, _ := makeCompleteAcceptanceFixture(t)
	rep, err := EvaluateAcceptance(in, nil)
	if err == nil {
		t.Fatal("EvaluateAcceptance succeeded with nil external custody authority")
	}
	if rep.AcceptanceEligible {
		t.Fatal("EvaluateAcceptance set AcceptanceEligible=true with nil external custody authority")
	}
	if rep.NonAcceptanceReason != "external_custody_anchor_authority_unavailable" {
		t.Fatalf("non_acceptance_reason = %q, want external_custody_anchor_authority_unavailable", rep.NonAcceptanceReason)
	}
	if err := VerifyAcceptanceReport(rep, in, nil); err == nil {
		t.Fatal("VerifyAcceptanceReport accepted withheld report with nil authority")
	}
}

func TestAcceptanceBoundaryRefusesCoordinatedFullBundleRewrite(t *testing.T) {
	in, auth := makeCompleteAcceptanceFixture(t)

	// Coordinated attacker rewrites UnblindKey (changing arm/section/rank),
	// recomputes KeySHA256, rewrites BlindCustodyCommitment, rewrites
	// BlindLabelSubmission, and recomputes BlindLabelCustodyReceipt so EVERY
	// offline SHA-256 hash matches internally!
	rewritten := *in.BlindInputs
	rewritten.Key.Entries = append([]UnblindKeyEntry(nil), in.BlindInputs.Key.Entries...)
	rewritten.Key.Entries[0].PlacementRank = 9
	rewritten.Key.KeySHA256 = ""
	kRaw, _ := json.Marshal(rewritten.Key)
	rewritten.Key.KeySHA256 = sha256Hex(kRaw)

	rewritten.Commitment.KeySHA256 = rewritten.Key.KeySHA256
	rewritten.Commitment.CommitmentSHA256 = ""
	cRaw, _ := json.Marshal(rewritten.Commitment)
	rewritten.Commitment.CommitmentSHA256 = sha256Hex(cRaw)

	rewritten.Receipt.KeySHA256 = rewritten.Key.KeySHA256
	rewritten.Receipt.CommitmentSHA256 = rewritten.Commitment.CommitmentSHA256
	rewritten.Receipt.ReceiptSHA256 = ""
	rRaw, _ := json.Marshal(rewritten.Receipt)
	rewritten.Receipt.ReceiptSHA256 = sha256Hex(rRaw)

	// Sanity check: offline AuditBlindLabels alone CANNOT detect a coordinated full-bundle rewrite.
	if _, err := AuditBlindLabels(in.Manifest, in.CanonicalIntake, rewritten.Packet, rewritten.Key, rewritten.Commitment, rewritten.Receipt, rewritten.Submission); err != nil {
		t.Fatalf("expected rewritten offline bundle to be internally consistent, got: %v", err)
	}

	// Single acceptance boundary MUST REFUSE coordinated rewrite against the external authority!
	inRewritten := in
	inRewritten.BlindInputs = &rewritten
	if rep, err := EvaluateAcceptance(inRewritten, auth); err == nil || rep.AcceptanceEligible {
		t.Fatalf("EvaluateAcceptance accepted coordinated full-bundle rewrite against original anchors! rep=%+v", rep)
	}

	// Even if attacker also forges ExternalCustodyAnchor JSON with rewritten hashes and bogus proof,
	// the independent CustodyAnchorVerifier MUST reject it!
	forgedCommAnchor := *in.CommitmentAnchor
	forgedCommAnchor.SubjectSHA256 = rewritten.Commitment.CommitmentSHA256
	forgedRcptAnchor := *in.LabelReceiptAnchor
	forgedRcptAnchor.SubjectSHA256 = rewritten.Receipt.ReceiptSHA256
	inRewritten.CommitmentAnchor = &forgedCommAnchor
	inRewritten.LabelReceiptAnchor = &forgedRcptAnchor
	if rep, err := EvaluateAcceptance(inRewritten, auth); err == nil || rep.AcceptanceEligible {
		t.Fatalf("EvaluateAcceptance accepted forged external custody anchors! rep=%+v", rep)
	}
}

func TestAcceptanceBoundaryRefusesChronologyViolations(t *testing.T) {
	cases := []struct {
		name      string
		commAt    string
		rcptAt    string
		swapOrder bool
	}{
		// Commitment anchored before latest edition clock (ed-day-1 is 2026-12-20T12:00Z).
		{name: "commitment_before_edition_clock", commAt: "2026-12-20T11:59:59Z", rcptAt: "2026-12-28T11:05:00Z"},
		// Label receipt anchored BEFORE its own sealed_at (2026-12-28T11:00Z).
		{name: "receipt_anchor_before_sealed_at", commAt: "2026-12-27T13:00:00Z", rcptAt: "2026-12-28T10:59:59Z"},
		// Label receipt anchored AT or AFTER unblinded_at (2026-12-28T12:00Z).
		{name: "receipt_anchor_after_unblinded_at", commAt: "2026-12-27T13:00:00Z", rcptAt: "2026-12-28T12:00:00Z"},
		// Reversed log sequence (receipt anchored in log before commitment).
		{name: "reversed_log_sequence", commAt: "2026-12-27T13:00:00Z", rcptAt: "2026-12-28T11:05:00Z", swapOrder: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, _ := makeCompleteAcceptanceFixture(t)
			auth := newTestCustodyAuthority("ext-log-chron")
			var commA, rcptA ExternalCustodyAnchor
			if tc.swapOrder {
				rcptA = auth.Anchor(t, AnchorSubjectLabelCustodyReceipt, in.BlindInputs.Receipt.ReceiptSHA256, tc.rcptAt)
				commA = auth.Anchor(t, AnchorSubjectBlindCommitment, in.BlindInputs.Commitment.CommitmentSHA256, tc.commAt)
			} else {
				commA = auth.Anchor(t, AnchorSubjectBlindCommitment, in.BlindInputs.Commitment.CommitmentSHA256, tc.commAt)
				rcptA = auth.Anchor(t, AnchorSubjectLabelCustodyReceipt, in.BlindInputs.Receipt.ReceiptSHA256, tc.rcptAt)
			}
			in.CommitmentAnchor = &commA
			in.LabelReceiptAnchor = &rcptA
			if rep, err := EvaluateAcceptance(in, auth); err == nil || rep.AcceptanceEligible {
				t.Fatalf("expected EvaluateAcceptance to refuse chronology case %s", tc.name)
			}
		})
	}
}

func TestAcceptanceBoundaryRefusesDevelopmentFixtureAndBadDecisionLinkage(t *testing.T) {
	// 1. Development fixture MUST be refused by EvaluateAcceptance even with a valid external authority!
	rawDev, err := os.ReadFile(filepath.Join("..", "newsroom", "testdata", "sports_geography.json"))
	if err != nil {
		t.Fatalf("read dev fixture: %v", err)
	}
	devStream, err := LoadIntakeFromNewsroomScenario(rawDev)
	if err != nil {
		t.Fatalf("load dev fixture: %v", err)
	}
	devM, devCanon, err := FreezeIntake(devStream)
	if err != nil {
		t.Fatalf("freeze dev fixture: %v", err)
	}
	devArms := []ArmEditionOutput{{
		ArmID: "candidate", EditionID: "edition-1",
		Items: []ArmStoryItem{{
			ItemKey: "k1", StoryID: "s1", PlacementRank: 1, IsLead: true, PrimarySection: "sports",
			Title: "Game", Body: "Score", CitedCaptures: []string{"cap-sports-1"},
		}},
	}}
	devPkt, devKey, devComm, err := BuildBlindPacket(devM, devCanon, devArms, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("BuildBlindPacket(dev): %v", err)
	}
	devSub := BlindLabelSubmission{
		PacketSHA256: devPkt.PacketSHA256, UnblindedAt: "2026-12-28T12:00:00Z", Rubric: devM.Rubric,
		Labels: []BlindLabel{
			{BlindItemID: devPkt.Items[0].BlindItemID, LabelerID: "a1", IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "sports", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
			{BlindItemID: devPkt.Items[0].BlindItemID, LabelerID: "a2", IncidentID: "inc-1", SeparateAngleValid: boolPtr(false), LeadWorthy: boolPtr(true), PrimarySection: "sports", CitationSupported: boolPtr(true), FalseMerge: boolPtr(false)},
		},
	}
	devRcpt, err := SealBlindLabels(devM, devCanon, devPkt, devComm, devSub, "2026-12-28T11:00:00Z")
	if err != nil {
		t.Fatalf("SealBlindLabels(dev): %v", err)
	}
	devAuth := newTestCustodyAuthority("ext-log-dev")
	devCommA := devAuth.Anchor(t, AnchorSubjectBlindCommitment, devComm.CommitmentSHA256, "2026-12-27T14:00:00Z")
	devRcptA := devAuth.Anchor(t, AnchorSubjectLabelCustodyReceipt, devRcpt.ReceiptSHA256, "2026-12-28T11:05:00Z")
	devUsage := exampleDecisionUsage(devM)
	devUsage.SourceCoverage = AllCompleteSourceCoverage()
	devUsage.DayMonitoring = []DayMonitoringStatus{{Day: "2026-12-27", Status: MonitoringObserved}}
	devUsage.BacklogSamples = []BacklogSample{{At: "2026-12-27T12:30:00Z", QueueDepth: 1, QueueWaitMS: 100}}
	if rep, err := EvaluateAcceptance(AcceptanceInputs{
		Manifest: devM, CanonicalIntake: devCanon,
		Decisions: exampleDecisions(), UsageLedger: *devUsage,
		BlindInputs:        &BlindLabelInputs{Packet: devPkt, Key: devKey, Commitment: devComm, Receipt: devRcpt, Submission: devSub},
		CommitmentAnchor:   &devCommA,
		LabelReceiptAnchor: &devRcptA,
	}, devAuth); err == nil || rep.AcceptanceEligible {
		t.Fatalf("EvaluateAcceptance accepted WindowDevelopment fixture! rep=%+v", rep)
	}

	// 2. Fabricated DecisionID in UsageLedger (missing from Decisions transcript) MUST be refused!
	in, auth := makeCompleteAcceptanceFixture(t)
	inFakeDec := in
	inFakeDec.UsageLedger.Records = append([]UsageRecord(nil), in.UsageLedger.Records...)
	inFakeDec.UsageLedger.Records = append(inFakeDec.UsageLedger.Records, UsageRecord{
		RecordID: "u-phantom-beat", ArmID: "candidate", OccurredAt: "2026-12-21T06:00:00Z",
		Stage: StageBeatDecision, Provider: "bedrock",
		RequestedModel: "us.anthropic.claude-haiku-5-5", ServedModel: "us.anthropic.claude-haiku-5-5",
		Status: StatusSucceeded, Attempt: 1, InputTokens: 500, OutputTokens: 100, LatencyMS: 300,
		DecisionID: "phantom-decision-never-audited", EditionID: "ed-day-2",
	})
	if rep, err := EvaluateAcceptance(inFakeDec, auth); err == nil || rep.AcceptanceEligible {
		t.Fatalf("EvaluateAcceptance accepted fabricated DecisionID absent from audited Decisions transcript! rep=%+v", rep)
	}

	// 3. Missing Decisions transcript MUST be refused!
	inNoDec := in
	inNoDec.Decisions = nil
	if rep, err := EvaluateAcceptance(inNoDec, auth); err == nil || rep.AcceptanceEligible {
		t.Fatalf("EvaluateAcceptance accepted empty Decisions transcript! rep=%+v", rep)
	}
}

func TestAcceptanceBindsFullInputs(t *testing.T) {
	for _, field := range []string{"prediction", "usage ID"} {
		t.Run(field, func(t *testing.T) {
			in, auth := makeCompleteAcceptanceFixture(t)
			rep, err := EvaluateAcceptance(in, auth)
			if err != nil {
				t.Fatal(err)
			}
			if field == "prediction" {
				in.Decisions[0].Prediction += " Revised."
			} else {
				in.UsageLedger.Records[0].RecordID += "-revised"
			}
			if _, err := EvaluateAcceptance(in, auth); err != nil {
				t.Fatal(err)
			}
			if VerifyAcceptanceReport(rep, in, auth) == nil {
				t.Fatal("different source accepted")
			}
		})
	}
}

func TestHoldoutRejectsLoosePins(t *testing.T) {
	for _, s := range []string{"~typesafe/jev-latest", "openrouter/flint-latest:free", "~typesafe/jev-1.14-anything", "bedrock/us.anthropic.claude-haiku-5-5-anything", "~deepseek/deepseek-v4.1-flash"} {
		if validateHoldoutPinsInSchedule("judge_versions", DefaultAuthorizedCostSchedule(), map[string]string{"judge": s}) == nil {
			t.Errorf("accepted %s", s)
		}
	}
}
