package newsroomfreeze

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// VerifiedCustodyAnchor is the independent external custody authority's
// verified attestation for an anchored digest. Timestamps and append-only log
// ordering come from the external authority, not from self-asserted offline
// JSON fields.
type VerifiedCustodyAnchor struct {
	AuthorityID   string
	AnchorID      string
	SubjectKind   string
	SubjectSHA256 string
	AnchoredAt    time.Time
	LogIndex      int64
}

// CustodyAnchorVerifier checks an ExternalCustodyAnchor against an independent
// append-only external custody authority (such as a signed transparency log,
// RFC 3161 TSA, or isolated evaluator custody store). Offline file bundles
// alone NEVER satisfy this boundary; passing nil withholds eligibility.
type CustodyAnchorVerifier interface {
	VerifyCustodyAnchor(anchor ExternalCustodyAnchor) (VerifiedCustodyAnchor, error)
}

func sealAcceptanceReport(rep AcceptanceReport) (AcceptanceReport, error) {
	rep.AcceptanceSHA256 = ""
	raw, err := json.Marshal(rep)
	if err != nil {
		return AcceptanceReport{}, fmt.Errorf("marshal acceptance report: %w", err)
	}
	rep.AcceptanceSHA256 = sha256Hex(raw)
	return rep, nil
}

// validateAcceptanceReportShape verifies structural shape, required fields,
// and self-digest of an AcceptanceReport. It is private because a serialized
// report must NEVER be trusted without recomputing from source inputs and an
// independent external custody authority via VerifyAcceptanceReport.
func validateAcceptanceReportShape(rep AcceptanceReport, manifest Manifest) error {
	if rep.Schema != AcceptanceReportSchema {
		return fmt.Errorf("acceptance report schema = %q, want %q", rep.Schema, AcceptanceReportSchema)
	}
	if !rep.AcceptanceEligible {
		return fmt.Errorf("acceptance report is not eligible (%s)", rep.NonAcceptanceReason)
	}
	if rep.NonAcceptanceReason != "" {
		return fmt.Errorf("eligible acceptance report must not set non_acceptance_reason %q", rep.NonAcceptanceReason)
	}
	if rep.Scope != manifest.Scope || rep.ManifestSHA256 != manifest.ManifestSHA256 || rep.CostScheduleSHA256 != manifest.CostScheduleSHA256 {
		return fmt.Errorf("acceptance report does not match frozen manifest")
	}
	if !isValidHexSHA(rep.AcceptanceSHA256, 64) ||
		!isValidHexSHA(rep.DecisionTranscriptSHA256, 64) ||
		!isValidHexSHA(rep.UsageLedgerSHA256, 64) ||
		!isValidHexSHA(rep.DecisionAuditSHA256, 64) ||
		!isValidHexSHA(rep.LabelAuditSHA256, 64) ||
		!isValidHexSHA(rep.CommitmentSHA256, 64) ||
		!isValidHexSHA(rep.LabelReceiptSHA256, 64) {
		return fmt.Errorf("acceptance report has missing or malformed digests")
	}
	if rep.CommitmentAnchor == nil || rep.LabelReceiptAnchor == nil || rep.DecisionAudit == nil || rep.LabelAudit == nil || rep.UsageReport == nil {
		return fmt.Errorf("acceptance report is missing required verified sub-artifacts or external anchor attestations")
	}
	if rep.UsageReport.PerCorrectlyCoveredIncident == nil || rep.UsageReport.PerCorrectlyCoveredIncident.DistinctCorrectlyCoveredIncidents <= 0 {
		return fmt.Errorf("acceptance report usage missing positive blind-verified denominator")
	}
	unsigned := rep
	unsigned.AcceptanceSHA256 = ""
	raw, err := json.Marshal(unsigned)
	if err != nil {
		return err
	}
	if sha256Hex(raw) != rep.AcceptanceSHA256 {
		return fmt.Errorf("acceptance report digest mismatch")
	}
	return nil
}

// VerifyAcceptanceReport enforces the SINGLE trust boundary for serialized
// AcceptanceReports: it reruns EvaluateAcceptance(in, authority) from verified
// source inputs and the independent external custody authority, then requires
// canonical byte-for-byte equality with the recomputed AcceptanceReport.
func VerifyAcceptanceReport(rep AcceptanceReport, in AcceptanceInputs, authority CustodyAnchorVerifier) error {
	recomputed, err := EvaluateAcceptance(in, authority)
	if err != nil {
		return fmt.Errorf("verify acceptance report via EvaluateAcceptance: %w", err)
	}
	if err := validateAcceptanceReportShape(rep, in.Manifest); err != nil {
		return err
	}
	if rep.AcceptanceSHA256 != recomputed.AcceptanceSHA256 {
		return fmt.Errorf("acceptance report digest %s does not match recomputed %s", rep.AcceptanceSHA256, recomputed.AcceptanceSHA256)
	}
	gotRaw, err := json.Marshal(rep)
	if err != nil {
		return fmt.Errorf("marshal acceptance report: %w", err)
	}
	wantRaw, err := json.Marshal(recomputed)
	if err != nil {
		return fmt.Errorf("marshal recomputed acceptance report: %w", err)
	}
	if !bytes.Equal(gotRaw, wantRaw) {
		return fmt.Errorf("acceptance report does not match canonical recomputed report")
	}
	return nil
}

// EvaluateAcceptance is the SINGLE K27 N0 acceptance boundary.
//
// Offline bundles alone NEVER produce AcceptanceEligible=true. Eligibility is
// granted ONLY when ALL FIVE pillars pass atomically in one invocation:
//  1. Certified 7-day holdout manifest reconstructed from exact canonical intake
//     (rejects development fixtures and uncertified windows).
//  2. Exact-provider repository-authorized CostSchedule (including exact
//     UnresolvedActiveModels inventory and exact-provider validation of BOTH
//     JudgeVersions and ModelVersions; zero invented rates).
//  3. Model-driven decision transcript audited against the EXACT SAME usage
//     ledger (every beat_decision/front_decision record mapped 1-to-1 to a real
//     audited decision in its edition window).
//  4. Blind labeling isolation, pre-frozen rubric, independent labelers,
//     pre-sealing dispute resolution, and clean-only incident denominator
//     reconstructed directly from verified BlindLabelInputs.
//  5. Two independent external custody anchors (BlindCustodyCommitment and
//     BlindLabelCustodyReceipt) verified by a non-nil CustodyAnchorVerifier
//     authority with strict append-only sequence and verified chronology:
//     maxEditionClock < commitmentAnchor < disputeResolutions < sealedAt <= receiptAnchor < unblindedAt.
//
// Whenever authority is nil, eligibility is explicitly withheld
// (AcceptanceEligible=false, non-nil error) with zero invented local trust.
func EvaluateAcceptance(in AcceptanceInputs, authority CustodyAnchorVerifier) (AcceptanceReport, error) {
	withheld := func(reason string, decAudit *DecisionAudit, lblAudit *LabelAuditReport, usageRep *UsageReport, err error) (AcceptanceReport, error) {
		rep := AcceptanceReport{
			Schema:              AcceptanceReportSchema,
			AcceptanceEligible:  false,
			NonAcceptanceReason: reason,
			Scope:               in.Manifest.Scope,
			ArmID:               in.UsageLedger.ArmID,
			ManifestSHA256:      in.Manifest.ManifestSHA256,
			CostScheduleSHA256:  in.Manifest.CostScheduleSHA256,
			DecisionAudit:       decAudit,
			LabelAudit:          lblAudit,
			UsageReport:         usageRep,
		}
		if decAudit != nil {
			rep.DecisionAuditSHA256 = decAudit.AuditSHA256
		}
		if lblAudit != nil {
			rep.LabelAuditSHA256 = lblAudit.ReportSHA256
			rep.CommitmentSHA256 = lblAudit.CommitmentSHA256
			rep.LabelReceiptSHA256 = lblAudit.LabelReceiptSHA256
		}
		sealed, sealErr := sealAcceptanceReport(rep)
		if sealErr != nil {
			return rep, err
		}
		return sealed, err
	}

	// Pillar 1 & 2: Certified 7-day holdout + exact-provider authorized catalog
	// (including JudgeVersions, ModelVersions, and exact UnresolvedActiveModels).
	if err := CertifyHoldoutManifest(in.Manifest, in.CanonicalIntake); err != nil {
		return withheld("uncertified_holdout_or_unauthorized_catalog", nil, nil, nil, fmt.Errorf("acceptance refused (holdout/catalog): %w", err))
	}

	// Pillar 3: Decision transcript audited against the EXACT SAME usage ledger.
	if len(in.Decisions) == 0 {
		return withheld("missing_decision_transcript", nil, nil, nil, fmt.Errorf("acceptance refused: non-empty model decision transcript is required"))
	}
	decAudit, err := AuditDecisions(in.Manifest, in.CanonicalIntake, in.Decisions, &in.UsageLedger)
	if err != nil {
		return withheld("decision_audit_failed", nil, nil, nil, fmt.Errorf("acceptance refused (decision audit): %w", err))
	}

	// Pillar 4: Blind labeling isolation + clean-only denominator + full usage
	// accounting reconstructed directly from verified raw inputs.
	if in.BlindInputs == nil {
		return withheld("missing_blind_label_inputs", &decAudit, nil, nil, fmt.Errorf("acceptance refused: verified blind label inputs and custody precommitments are required"))
	}
	lblAudit, err := AuditBlindLabels(
		in.Manifest,
		in.CanonicalIntake,
		in.BlindInputs.Packet,
		in.BlindInputs.Key,
		in.BlindInputs.Commitment,
		in.BlindInputs.Receipt,
		in.BlindInputs.Submission,
	)
	if err != nil {
		return withheld("blind_label_audit_failed", &decAudit, nil, nil, fmt.Errorf("acceptance refused (blind label audit): %w", err))
	}
	usageRep, err := AccountUsage(in.Manifest, in.CanonicalIntake, in.UsageLedger, in.BlindInputs)
	if err != nil {
		return withheld("usage_accounting_failed", &decAudit, &lblAudit, nil, fmt.Errorf("acceptance refused (usage accounting): %w", err))
	}

	// Pillar 5: Independent external custody anchor authority & verified chronology.
	if authority == nil {
		return withheld(
			"external_custody_anchor_authority_unavailable",
			&decAudit,
			&lblAudit,
			&usageRep,
			fmt.Errorf("acceptance eligibility withheld: independent external custody anchor authority unavailable (offline bundles alone never assert eligibility)"),
		)
	}
	if in.CommitmentAnchor == nil || in.LabelReceiptAnchor == nil {
		return withheld(
			"missing_external_custody_anchors",
			&decAudit,
			&lblAudit,
			&usageRep,
			fmt.Errorf("acceptance refused: both commitment_anchor and label_receipt_anchor are required"),
		)
	}

	verifiedComm, err := authority.VerifyCustodyAnchor(*in.CommitmentAnchor)
	if err != nil {
		return withheld("commitment_anchor_verification_failed", &decAudit, &lblAudit, &usageRep, fmt.Errorf("acceptance refused (commitment anchor): %w", err))
	}
	verifiedRcpt, err := authority.VerifyCustodyAnchor(*in.LabelReceiptAnchor)
	if err != nil {
		return withheld("label_receipt_anchor_verification_failed", &decAudit, &lblAudit, &usageRep, fmt.Errorf("acceptance refused (label receipt anchor): %w", err))
	}

	if err := validateExternalCustodyChronology(in.Manifest, in.BlindInputs, verifiedComm, verifiedRcpt); err != nil {
		return withheld("external_custody_chronology_failed", &decAudit, &lblAudit, &usageRep, fmt.Errorf("acceptance refused (custody chronology): %w", err))
	}

	commAtt := &AcceptanceAnchorAttestation{
		AuthorityID:   verifiedComm.AuthorityID,
		AnchorID:      verifiedComm.AnchorID,
		SubjectKind:   verifiedComm.SubjectKind,
		SubjectSHA256: verifiedComm.SubjectSHA256,
		AnchoredAt:    canonicalTime(verifiedComm.AnchoredAt),
		LogIndex:      verifiedComm.LogIndex,
	}
	rcptAtt := &AcceptanceAnchorAttestation{
		AuthorityID:   verifiedRcpt.AuthorityID,
		AnchorID:      verifiedRcpt.AnchorID,
		SubjectKind:   verifiedRcpt.SubjectKind,
		SubjectSHA256: verifiedRcpt.SubjectSHA256,
		AnchoredAt:    canonicalTime(verifiedRcpt.AnchoredAt),
		LogIndex:      verifiedRcpt.LogIndex,
	}

	// Bind the complete typed inputs, including fields absent from aggregate summaries.
	decisionsJSON, err := json.Marshal(in.Decisions)
	if err != nil {
		return AcceptanceReport{}, err
	}
	ledgerJSON, err := json.Marshal(in.UsageLedger)
	if err != nil {
		return AcceptanceReport{}, err
	}
	rep := AcceptanceReport{
		DecisionTranscriptSHA256: sha256Hex(decisionsJSON),
		UsageLedgerSHA256:        sha256Hex(ledgerJSON),

		Schema:              AcceptanceReportSchema,
		AcceptanceEligible:  true,
		Scope:               in.Manifest.Scope,
		ArmID:               usageRep.ArmID,
		ManifestSHA256:      in.Manifest.ManifestSHA256,
		CostScheduleSHA256:  in.Manifest.CostScheduleSHA256,
		DecisionAuditSHA256: decAudit.AuditSHA256,
		LabelAuditSHA256:    lblAudit.ReportSHA256,
		CommitmentSHA256:    lblAudit.CommitmentSHA256,
		LabelReceiptSHA256:  lblAudit.LabelReceiptSHA256,
		CommitmentAnchor:    commAtt,
		LabelReceiptAnchor:  rcptAtt,
		DecisionAudit:       &decAudit,
		LabelAudit:          &lblAudit,
		UsageReport:         &usageRep,
	}
	sealed, err := sealAcceptanceReport(rep)
	if err != nil {
		return AcceptanceReport{}, err
	}
	if err := validateAcceptanceReportShape(sealed, in.Manifest); err != nil {
		return AcceptanceReport{}, err
	}
	return sealed, nil
}

func validateExternalCustodyChronology(
	manifest Manifest,
	blindInputs *BlindLabelInputs,
	comm VerifiedCustodyAnchor,
	rcpt VerifiedCustodyAnchor,
) error {
	if strings.TrimSpace(comm.AuthorityID) == "" || strings.TrimSpace(comm.AnchorID) == "" {
		return fmt.Errorf("verified commitment anchor missing authority_id or anchor_id")
	}
	if strings.TrimSpace(rcpt.AuthorityID) == "" || strings.TrimSpace(rcpt.AnchorID) == "" {
		return fmt.Errorf("verified label receipt anchor missing authority_id or anchor_id")
	}
	if comm.AuthorityID != rcpt.AuthorityID {
		return fmt.Errorf("commitment anchor authority %q != label receipt anchor authority %q", comm.AuthorityID, rcpt.AuthorityID)
	}
	if comm.AnchorID == rcpt.AnchorID {
		return fmt.Errorf("commitment anchor and label receipt anchor must be distinct log entries")
	}
	if comm.SubjectKind != AnchorSubjectBlindCommitment {
		return fmt.Errorf("commitment anchor subject_kind = %q, want %q", comm.SubjectKind, AnchorSubjectBlindCommitment)
	}
	if rcpt.SubjectKind != AnchorSubjectLabelCustodyReceipt {
		return fmt.Errorf("label receipt anchor subject_kind = %q, want %q", rcpt.SubjectKind, AnchorSubjectLabelCustodyReceipt)
	}
	if comm.SubjectSHA256 != blindInputs.Commitment.CommitmentSHA256 {
		return fmt.Errorf("commitment anchor subject_sha256 %q does not match commitment %q", comm.SubjectSHA256, blindInputs.Commitment.CommitmentSHA256)
	}
	if rcpt.SubjectSHA256 != blindInputs.Receipt.ReceiptSHA256 {
		return fmt.Errorf("label receipt anchor subject_sha256 %q does not match receipt %q", rcpt.SubjectSHA256, blindInputs.Receipt.ReceiptSHA256)
	}
	if comm.LogIndex <= 0 || rcpt.LogIndex <= comm.LogIndex {
		return fmt.Errorf("invalid append-only log sequence: commitment log_index=%d, receipt log_index=%d (want 0 < comm < rcpt)", comm.LogIndex, rcpt.LogIndex)
	}
	if comm.AnchoredAt.IsZero() || rcpt.AnchoredAt.IsZero() {
		return fmt.Errorf("external anchor timestamps must be non-zero")
	}
	if !comm.AnchoredAt.Before(rcpt.AnchoredAt) {
		return fmt.Errorf("commitment anchored_at %s must be strictly before label receipt anchored_at %s", canonicalTime(comm.AnchoredAt), canonicalTime(rcpt.AnchoredAt))
	}

	edTimeByID := make(map[string]time.Time, len(manifest.Editions))
	for _, ed := range manifest.Editions {
		t, err := parseStrictTime(ed.Clock)
		if err != nil {
			return fmt.Errorf("manifest edition %q clock: %w", ed.EditionID, err)
		}
		edTimeByID[ed.EditionID] = t
	}
	var maxItemEditionTime time.Time
	for _, it := range blindInputs.Packet.Items {
		t := edTimeByID[it.EditionID]
		if t.After(maxItemEditionTime) {
			maxItemEditionTime = t
		}
	}
	if !comm.AnchoredAt.After(maxItemEditionTime) {
		return fmt.Errorf("commitment anchored_at %s must be strictly after latest packet item edition clock %s", canonicalTime(comm.AnchoredAt), canonicalTime(maxItemEditionTime))
	}

	sealedAt, err := parseStrictTime(blindInputs.Receipt.SealedAt)
	if err != nil {
		return fmt.Errorf("receipt sealed_at: %w", err)
	}
	unblindedAt, err := parseStrictTime(blindInputs.Submission.UnblindedAt)
	if err != nil {
		return fmt.Errorf("submission unblinded_at: %w", err)
	}
	if !comm.AnchoredAt.Before(sealedAt) {
		return fmt.Errorf("commitment anchored_at %s must be strictly before label receipt sealed_at %s", canonicalTime(comm.AnchoredAt), canonicalTime(sealedAt))
	}
	for _, res := range blindInputs.Submission.Resolutions {
		resAt, err := parseStrictTime(res.ResolvedAt)
		if err != nil {
			return fmt.Errorf("dispute %q resolved_at: %w", res.BlindItemID, err)
		}
		if !resAt.After(comm.AnchoredAt) {
			return fmt.Errorf("dispute %q resolved_at %s must be strictly after commitment anchored_at %s", res.BlindItemID, canonicalTime(resAt), canonicalTime(comm.AnchoredAt))
		}
		if !resAt.Before(sealedAt) {
			return fmt.Errorf("dispute %q resolved_at %s must be strictly before receipt sealed_at %s", res.BlindItemID, canonicalTime(resAt), canonicalTime(sealedAt))
		}
	}
	// Label custody receipt must be externally anchored at or after its own
	// sealed_at and strictly before unblinding.
	if rcpt.AnchoredAt.Before(sealedAt) {
		return fmt.Errorf("label receipt anchored_at %s precedes receipt sealed_at %s", canonicalTime(rcpt.AnchoredAt), canonicalTime(sealedAt))
	}
	if !rcpt.AnchoredAt.Before(unblindedAt) {
		return fmt.Errorf("label receipt anchored_at %s must be strictly before unblinded_at %s", canonicalTime(rcpt.AnchoredAt), canonicalTime(unblindedAt))
	}
	return nil
}
