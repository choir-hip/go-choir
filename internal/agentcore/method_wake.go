package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	y "github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

const DeskWakePrefix = "desk-wake:"

func (rt *Runtime) methodWake(ctx context.Context, role string, e toolregistry.ExecutionContext, raw json.RawMessage) (json.RawMessage, error) {
	inbox := deskAgentForCursor(e)
	if caller(ctx) != nil || !validWakeInbox(role, e.OwnerID, inbox) {
		return nil, fmt.Errorf("Wake requires a persistent desk's own inbox")
	}
	p, id, err := decodeDeskWake(inbox, raw)
	if err != nil {
		return nil, err
	}
	labels, err := rt.runLabelsStrict(ctx, e.OwnerID, e.ComputerID, e.RunID)
	if err != nil {
		return nil, err
	}
	expect := p.Precommit
	if err := types.ValidateTypedQuestions(expect.Questions); err != nil {
		return nil, err
	}
	if expect.Weight != nil && (*expect.Weight < 0 || *expect.Weight > 1) || expect.PSuccess != nil && (*expect.PSuccess < 0 || *expect.PSuccess > 1) {
		return nil, fmt.Errorf("invalid precommitment")
	}
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	rec := types.CommitmentRecord{SchemaID: types.CommitmentRecordSchemaV1, RecordID: id, ComputerID: e.ComputerID, Kind: types.CommitmentKindReport, Addressee: inbox, EmitterKind: types.CommitmentEmitterAgent,
		PSuccess: expect.PSuccess, Weight: expect.Weight, Discrepancy: types.DiscrepancyUnresolved, Prediction: types.CommitmentPrediction{Hypothesis: p.Reason, Questions: expect.Questions, CommittedAt: stamp},
		Report:     &types.CommitmentReport{Claims: []types.ReportClaim{{Text: string(raw)}}, StopReason: "self-continuation"},
		Provenance: types.CommitmentProvenance{AgentID: inbox, RunID: e.RunID, Desk: role, Origin: types.OriginDeskRun, Labels: labels.Strings(), CommittedAt: stamp}}
	if err := types.ValidateRequestRecord(rec); err != nil {
		return nil, err
	}
	if err := rt.store.QueueDeskWake(ctx, e.OwnerID, e.ComputerID, rec, time.Duration(p.AfterSeconds)*time.Second); err != nil {
		return nil, err
	}
	return json.Marshal(y.WakeResult{RecordID: id})
}

func validWakeInbox(role, owner, inbox string) bool {
	d, ok := deskmanifest.Lookup(role)
	return ok && d.HasVerb("Wake") && strings.HasPrefix(inbox, role+":") && len(inbox) > len(role)+1 && (d.Instance != deskmanifest.InstancePerOwner || inbox == role+":"+owner)
}

var ErrInvalidDeskWake = errors.New("invalid desk wake")

// Check the same delay and progress identity on both sides of the tape.
func decodeDeskWake(inbox string, raw json.RawMessage) (y.WakeRequest, string, error) {
	var p y.WakeRequest
	if err := y.DecodeMethodRequest(raw, &p); err != nil {
		return p, "", fmt.Errorf("%w: %v", ErrInvalidDeskWake, err)
	}
	basis, err := normalizedJSON(p.Basis)
	p.Reason = strings.TrimSpace(p.Reason)
	if err != nil || p.Reason == "" || basis == "null" || basis == `""` || p.AfterSeconds < 0 || p.AfterSeconds > math.MaxInt64/int64(time.Second) {
		return p, "", fmt.Errorf("%w: Wake needs reason, basis and a valid delay", ErrInvalidDeskWake)
	}
	// A change of wording, deadline, forecast or run ID is not progress.
	return p, DeskWakePrefix + digestText(inbox+"\x00"+basis), nil
}

// DeliverDeskWake runs from the existing inbox actor, after its restart
// gate. It commits once and returns. The ordinary inbox wake drives the
// next activation, including when the current one has not finished yet.
func (rt *Runtime) DeliverDeskWake(ctx context.Context, owner, computer, inbox, id string) error {
	rec, err := rt.store.GetCommitmentRecord(ctx, owner, computer, id)
	if err != nil {
		var syntax *json.SyntaxError
		var shape *json.UnmarshalTypeError
		if errors.As(err, &syntax) || errors.As(err, &shape) {
			return fmt.Errorf("%w: malformed commitment", ErrInvalidDeskWake)
		}
		return err
	}
	if rec == nil || rec.ComputerID != computer || rec.SchemaID != types.CommitmentRecordSchemaV1 || rec.Kind != types.CommitmentKindReport || rec.Inbox != "" || rec.Provenance.AgentID != inbox || rec.Addressee != inbox || rec.Report == nil || rec.Report.StopReason != "self-continuation" || len(rec.Report.Claims) != 1 {
		return ErrInvalidDeskWake
	}
	p, want, err := decodeDeskWake(inbox, []byte(rec.Report.Claims[0].Text))
	if err != nil {
		return err
	}
	role := rec.Provenance.Desk
	if !validWakeInbox(role, owner, inbox) ||
		rec.EmitterKind != types.CommitmentEmitterAgent || rec.Provenance.Origin != types.OriginDeskRun || rec.Prediction.CommittedAt != rec.Provenance.CommittedAt ||
		want != id || rec.Prediction.Hypothesis != p.Reason || types.ValidateRequestRecord(*rec) != nil || types.ValidateTypedQuestions(rec.Prediction.Questions) != nil {
		return ErrInvalidDeskWake
	}
	created, err := time.Parse(time.RFC3339Nano, rec.Provenance.CommittedAt)
	if err != nil {
		return ErrInvalidDeskWake
	}
	if time.Now().Before(created.Add(time.Duration(p.AfterSeconds) * time.Second)) {
		return fmt.Errorf("desk wake is not due")
	}
	rec.ParentID = id
	rec.RecordID = id + ":delivered"
	rec.Inbox, rec.SenderInbox = inbox, "continuation:"+inbox
	req := types.CommitInboxRecordsRequest{OwnerID: owner, ComputerID: computer, CommandID: rec.RecordID, Records: []types.CommitmentRecord{*rec}}
	req.CommandDigest, err = store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		return err
	}
	_, err = rt.store.CommitInboxRecords(ctx, req)
	if errors.Is(err, store.ErrInboxRefused) || errors.Is(err, store.ErrLifecycleCommandConflict) || errors.Is(err, store.ErrLifecycleInvalidTransition) {
		return fmt.Errorf("%w: %v", ErrInvalidDeskWake, err)
	}
	return err
}
