package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestInvocationRollbackReport(t *testing.T) {
	for _, legacy := range []bool{true, false} {
		s := openTestStore(t)
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		r := types.InvocationReceipt{CastID: "cast", InvocationID: "inv", ReportID: types.SubCallReportRecordID("cast"), OutputDigest: "digest", Labels: []string{"owner_private:mail"}, Grants: []string{"method.call"}, ModelID: "model", Partial: true}
		rec := types.CommitmentRecord{RecordID: r.CastID, ComputerID: storyComputer, Provenance: types.CommitmentProvenance{AgentID: "research:test"}, SubCall: &types.CommitmentSubCall{Kind: types.SubCallCast, Invocation: &r}}
		appendRecord := func() error { _, err := s.AppendCommitmentRecord(ctx, storyOwner, storyComputer, rec); return err }
		if err := appendRecord(); err != nil {
			t.Fatal(err)
		}
		rec.RecordID, rec.ParentID = r.ReportID, r.CastID
		rec.SubCall.Kind, rec.SubCall.CastID = types.SubCallReport, r.CastID
		if legacy {
			rec.SubCall.Invocation = nil
			if err := appendRecord(); err != nil {
				t.Fatal(err)
			}
			rec.SubCall.Invocation = &r
			if rows, err := s.OpenInvocationCasts(ctx, storyOwner, storyComputer); err != nil || len(rows) != 1 {
				t.Fatal(rows, err)
			}
		}
		for range 2 {
			if err := appendRecord(); err != nil {
				t.Fatal(err)
			}
		}
		if rows, err := s.OpenInvocationCasts(ctx, storyOwner, storyComputer); err != nil || len(rows) != 0 {
			t.Fatal(rows, err)
		}
		old, err := s.GetCommitmentRecord(ctx, storyOwner, storyComputer, r.ReportID)
		if err != nil || old == nil || (old.SubCall.Invocation == nil) != legacy {
			t.Fatal(old, err)
		}
		if legacy {
			continue
		}
		for _, change := range []func(*types.InvocationReceipt){
			func(x *types.InvocationReceipt) { x.Labels = nil }, func(x *types.InvocationReceipt) { x.Grants = nil },
			func(x *types.InvocationReceipt) { x.ModelID = "other" }, func(x *types.InvocationReceipt) { x.Partial = false },
			func(x *types.InvocationReceipt) { x.Error = "other" }, func(x *types.InvocationReceipt) { x.OutputDigest = "other" },
			func(x *types.InvocationReceipt) { x.InvocationID = "other" },
		} {
			different := r
			change(&different)
			rec.SubCall.Invocation = &different
			if err := appendRecord(); !errors.Is(err, objectgraph.ErrConflict) {
				t.Fatalf("accepted different report: %+v %v", different, err)
			}
		}
	}
}

func TestDeskWakeCommitmentMetadata(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	rec := types.CommitmentRecord{SchemaID: types.CommitmentRecordSchemaV1, RecordID: "desk-wake:test", ComputerID: storyComputer, Addressee: "research:test", Kind: types.CommitmentKindReport, Discrepancy: types.DiscrepancyUnresolved, Provenance: types.CommitmentProvenance{AgentID: "research:test"}}
	if err := s.QueueDeskWake(ctx, storyOwner, storyComputer, rec, time.Minute); err != nil {
		t.Fatal(err)
	}
	obj, err := s.lifecycleGetObject(ctx, ogKindCommitmentRecord, storyOwner, storyComputer, rec.RecordID)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"addressee": rec.Addressee, "schema_id": rec.SchemaID, "discrepancy": string(rec.Discrepancy)} {
		if meta[key] != want {
			t.Errorf("%s: got %v want %s", key, meta[key], want)
		}
	}
}
