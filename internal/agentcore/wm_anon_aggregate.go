package agentcore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/yusefmosiah/go-choir/internal/owneract"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// K9 Station WM8: Owner-act opt-in consent on the tape and opt-in anonymous
// aggregate report builder/submitter.
//
// Consent is modeled strictly as an append-only owner act on the computer's
// event tape (choir.commitment_record with CommitmentEmitterOwner and an
// owner_private label) — NEVER as a config switch or feature flag. Default is
// opted-out (opted_in: false). An opted-out personal computer NEVER builds or
// transmits an anonymous aggregate report.

const (
	wmAnonConsentRecordKind   = "worldmachine.anon_aggregate_consent"
	wmAnonConsentRecordPrefix = "wm-anon-consent:"
	wmAnonConsentLabelAtom    = "worldmachine_consent"
	wmAnonConsentReadCap      = 500
	wmAnonConsentMaxBodyBytes = 4 << 10
)

// WMAnonAggregateConsent is the current folded consent state for one computer
// from its append-only owner-act records on the tape.
type WMAnonAggregateConsent struct {
	OptedIn    bool   `json:"opted_in"`
	MinK       int    `json:"min_k"`
	ComputerID string `json:"computer_id"`
	UpdatedAt  string `json:"updated_at,omitempty"`
	RecordID   string `json:"record_id,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// AnonAggregateConsent reads the latest owner-act consent record on the tape
// for (ownerID, computerID). Defaults strictly to opted_in=false when absent.
func (rt *Runtime) AnonAggregateConsent(ctx context.Context, ownerID, computerID string) (WMAnonAggregateConsent, error) {
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	out := WMAnonAggregateConsent{
		OptedIn:    false,
		MinK:       worldmachine.DefaultAnonAggregateMinK,
		ComputerID: computerID,
	}
	if rt == nil || rt.store == nil {
		return out, fmt.Errorf("worldmachine consent: store unavailable")
	}
	if ownerID == "" || computerID == "" {
		return out, fmt.Errorf("worldmachine consent: owner_id and computer_id are required")
	}
	recs, _, _, err := rt.store.ListCommitmentRecordsBySubjectRefOfComputer(
		wmKernelContext(ctx), ownerID, computerID, "record_kind", wmAnonConsentRecordKind, wmAnonConsentReadCap,
	)
	if err != nil {
		return out, err
	}
	if len(recs) == 0 {
		return out, nil
	}
	var latest types.CommitmentRecord
	var hasLatest bool
	for _, rec := range recs {
		if rec.EmitterKind != types.CommitmentEmitterOwner {
			continue
		}
		if !hasLatest ||
			rec.Provenance.CommittedAt > latest.Provenance.CommittedAt ||
			(rec.Provenance.CommittedAt == latest.Provenance.CommittedAt && rec.RecordID > latest.RecordID) {
			latest = rec
			hasLatest = true
		}
	}
	if !hasLatest {
		return out, nil
	}
	action := strings.TrimSpace(latest.SubjectRefs["action"])
	out.OptedIn = action == "opt_in"
	if rawK := strings.TrimSpace(latest.SubjectRefs["min_k"]); rawK != "" {
		if k, convErr := strconv.Atoi(rawK); convErr == nil && k >= worldmachine.MinAnonAggregateK {
			out.MinK = k
		}
	}
	out.UpdatedAt = latest.Provenance.CommittedAt
	out.RecordID = latest.RecordID
	if latest.Directive != nil {
		out.Reason = strings.TrimSpace(latest.Directive.Body)
	}
	return out, nil
}

// SetAnonAggregateConsent appends an explicit owner-act consent record
// (opt_in or opt_out) onto the computer's event tape. Fails closed if minK is
// explicitly set below worldmachine.MinAnonAggregateK (5).
func (rt *Runtime) SetAnonAggregateConsent(ctx context.Context, ownerID, computerID string, optIn bool, minK int, reason string) (WMAnonAggregateConsent, error) {
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	reason = strings.TrimSpace(reason)
	if rt == nil || rt.store == nil {
		return WMAnonAggregateConsent{}, fmt.Errorf("worldmachine consent: store unavailable")
	}
	if ownerID == "" || computerID == "" {
		return WMAnonAggregateConsent{}, fmt.Errorf("worldmachine consent: owner_id and computer_id are required")
	}
	if minK == 0 {
		minK = worldmachine.DefaultAnonAggregateMinK
	}
	if minK < worldmachine.MinAnonAggregateK {
		return WMAnonAggregateConsent{}, fmt.Errorf("%w: min_k %d must be >= %d", worldmachine.ErrInvalidInput, minK, worldmachine.MinAnonAggregateK)
	}
	now := time.Now().UTC()
	action := "opt_out"
	objective := "owner opted out of anonymous world-machine aggregates"
	if optIn {
		action = "opt_in"
		objective = "owner opted in to anonymous world-machine aggregates"
	}
	id, err := uuid.NewV7()
	if err != nil {
		return WMAnonAggregateConsent{}, fmt.Errorf("worldmachine consent: record id: %w", err)
	}
	recordID := wmAnonConsentRecordPrefix + id.String()
	committedAt := now.Format(time.RFC3339Nano)
	rec := types.CommitmentRecord{
		SchemaID:    types.CommitmentRecordSchemaV1,
		RecordID:    recordID,
		Kind:        types.CommitmentKindDirective,
		Discrepancy: types.DiscrepancyUnresolved,
		Directive: &types.CommitmentDirective{
			Subtype:   types.CommitmentDirectiveNotice,
			Objective: objective,
			Body:      reason,
		},
		Provenance: types.CommitmentProvenance{
			AgentID:     "owner:" + ownerID,
			CommittedAt: committedAt,
			Labels:      types.NewLabelSet(types.OwnerPrivateLabel(wmAnonConsentLabelAtom)).Strings(),
		},
		EmitterKind: types.CommitmentEmitterOwner,
		ComputerID:  computerID,
		SubjectRefs: map[string]string{
			"record_kind": wmAnonConsentRecordKind,
			"action":      action,
			"min_k":       strconv.Itoa(minK),
			"computer_id": computerID,
		},
	}
	if _, err := rt.store.AppendCommitmentRecord(wmKernelContext(ctx), ownerID, computerID, rec); err != nil {
		return WMAnonAggregateConsent{}, err
	}
	return WMAnonAggregateConsent{
		OptedIn:    optIn,
		MinK:       minK,
		ComputerID: computerID,
		UpdatedAt:  committedAt,
		RecordID:   recordID,
		Reason:     reason,
	}, nil
}

// BuildOptInAnonAggregateReport checks the computer's tape-recorded owner-act
// consent and, ONLY when opted_in is true, computes a strictly k-anonymous,
// zero-PII worldmachine.AnonAggregateReport from the computer's world-machine
// snapshot. An opted-out computer NEVER builds a report (returns nil, false, nil).
func (rt *Runtime) BuildOptInAnonAggregateReport(ctx context.Context, ownerID, computerID string, now time.Time) (*worldmachine.AnonAggregateReport, bool, error) {
	consent, err := rt.AnonAggregateConsent(ctx, ownerID, computerID)
	if err != nil {
		return nil, false, err
	}
	if !consent.OptedIn {
		return nil, false, nil
	}
	snap, release, err := rt.store.WorldMachine(ownerID, computerID).AcquireSharedSnapshot(wmKernelContext(ctx))
	if err != nil {
		return nil, false, err
	}
	defer release()
	report, err := worldmachine.AnonAggregate(snap, worldmachine.AnonAggregateParams{
		Now:  now,
		MinK: consent.MinK,
	})
	if err != nil {
		return nil, false, err
	}
	if len(report.DeskClasses) == 0 && report.CorpusBrierSkill == nil && report.LearnedCarryWeight == nil {
		return nil, false, nil
	}
	return &report, true, nil
}

// SubmitOptInAnonAggregate builds and submits one k-anonymous report to
// targetBaseURL + types.WorldMachineAnonAggregatesPath ONLY when the owner has
// actively opted in on the tape and at least one metric passes k-anonymity.
// Opted-out computers emit nothing and make zero network calls.
func (rt *Runtime) SubmitOptInAnonAggregate(ctx context.Context, ownerID, computerID, targetBaseURL string, client *http.Client, now time.Time) (*worldmachine.AnonAggregateReport, bool, error) {
	return rt.SubmitOptInAnonAggregateWithReceipt(ctx, ownerID, computerID, targetBaseURL, "", client, now)
}

// SubmitOptInAnonAggregateWithReceipt is SubmitOptInAnonAggregate attaching a
// host-minted owneract.ActAnonAggregateSubmit receipt in owneract.Header when
// provided (required by proxy:8082 for personal computers).
func (rt *Runtime) SubmitOptInAnonAggregateWithReceipt(ctx context.Context, ownerID, computerID, targetBaseURL, ownerActReceipt string, client *http.Client, now time.Time) (*worldmachine.AnonAggregateReport, bool, error) {
	report, ok, err := rt.BuildOptInAnonAggregateReport(ctx, ownerID, computerID, now)
	if err != nil || !ok {
		return nil, false, err
	}
	base := strings.TrimRight(strings.TrimSpace(targetBaseURL), "/")
	if base == "" {
		return report, false, fmt.Errorf("worldmachine anon aggregate: target URL is required")
	}
	raw, err := json.Marshal(report)
	if err != nil {
		return report, false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+types.WorldMachineAnonAggregatesPath, bytes.NewReader(raw))
	if err != nil {
		return report, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	if hdr := strings.TrimSpace(ownerActReceipt); hdr != "" {
		req.Header.Set(owneract.Header, hdr)
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return report, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return report, false, fmt.Errorf("worldmachine anon aggregate submit returned HTTP %d", resp.StatusCode)
	}
	return report, true, nil
}
