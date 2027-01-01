package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The open set is a per-computer projection. It contains only live Cast IDs,
// never results or resumable work. Its size depends on physical admission,
// not on the age of the computer or the volume of the judge ledger.
const invocationHeadKind = objectgraph.ObjectKind("choir.invocation_head")

type invocationHead map[string]string // Cast ID -> invocation ID

// Reports are immutable. A rollback binary could close a Cast without
// knowing about the open set. Recognize that closure only for this Cast.
func matchesInvocationReport(old *types.CommitmentRecord, r *types.InvocationReceipt) bool {
	if old == nil || old.RecordID != r.ReportID || old.ParentID != r.CastID || old.SubCall == nil || old.SubCall.Kind != types.SubCallReport || old.SubCall.CastID != r.CastID {
		return false
	}
	a := old.SubCall.Invocation
	return a == nil || a.CastID == r.CastID && a.ReportID == r.ReportID && a.InvocationID == r.InvocationID &&
		a.OutputDigest == r.OutputDigest && a.Error == r.Error && a.Partial == r.Partial && a.ModelID == r.ModelID &&
		a.Provider == r.Provider && slices.Equal(a.Labels, r.Labels) && slices.Equal(a.Grants, r.Grants)
}

func (s *Store) appendInvocation(ctx context.Context, obj objectgraph.Object, rec types.CommitmentRecord) error {
	b := rec.SubCall
	r := b.Invocation
	opening := b.Kind == types.SubCallCast
	if r.InvocationID == "" || r.CastID == "" || opening && r.CastID != rec.RecordID ||
		!opening && (rec.RecordID != types.SubCallReportRecordID(r.CastID) || rec.ParentID != r.CastID || r.ReportID != rec.RecordID) {
		return fmt.Errorf("invalid invocation identity")
	}
	// Concurrent sibling updates can invalidate the head. Bound contention
	// even if the caller is the uncancelable close or boot sweep.
	const maxAttempts = 64
	for range maxAttempts {
		if err := ctx.Err(); err != nil {
			return err
		}
		head, err := loadInboxCached[invocationHead](ctx, s, invocationHeadKind, obj.OwnerID, obj.ComputerID, "open")
		if err != nil {
			return err
		}
		if head.value == nil {
			head.value = invocationHead{}
		}
		if opening {
			head.value[r.CastID] = r.InvocationID
		} else {
			if head.value[r.CastID] != r.InvocationID {
				// Idempotence never permits a different Report to be adopted.
				old, err := s.GetCommitmentRecord(ctx, obj.OwnerID, obj.ComputerID, rec.RecordID)
				if err != nil {
					return err
				}
				if matchesInvocationReport(old, r) {
					return nil
				}
				return fmt.Errorf("invocation is not open for this report: %w", objectgraph.ErrConflict)
			}
			delete(head.value, r.CastID)
		}
		updated, cas, err := head.write(invocationHeadKind, obj.OwnerID, obj.ComputerID, map[string]any{}, time.Now().UTC())
		if err != nil {
			return err
		}
		err = s.ogStore.PutBatchConditional(ctx, []objectgraph.ObjectCondition{cas, {CanonicalID: obj.CanonicalID}}, objectgraph.Batch{Objects: []objectgraph.Object{obj, updated}})
		if !errors.Is(err, objectgraph.ErrConflict) {
			return err
		}
		old, err := s.GetCommitmentRecord(ctx, obj.OwnerID, obj.ComputerID, rec.RecordID)
		if err != nil {
			return err
		}
		if old == nil {
			continue
		} // A sibling changed the head.
		if opening {
			if old.SubCall != nil && old.SubCall.Kind == types.SubCallCast && old.SubCall.Invocation != nil && old.SubCall.Invocation.InvocationID == r.InvocationID {
				return nil
			}
			return fmt.Errorf("conflicting invocation Cast: %w", objectgraph.ErrConflict)
		}
		if !matchesInvocationReport(old, r) {
			return fmt.Errorf("conflicting invocation Report: %w", objectgraph.ErrConflict)
		}
		// Preserve the immutable Report and remove only this stale entry.
		// A concurrent head edit requires a fresh snapshot.
		err = s.ogStore.PutBatchConditional(ctx, []objectgraph.ObjectCondition{cas, {CanonicalID: obj.CanonicalID, Exists: true}}, objectgraph.Batch{Objects: []objectgraph.Object{updated}})
		if !errors.Is(err, objectgraph.ErrConflict) {
			return err
		}
	}
	return fmt.Errorf("invocation head still contended after %d attempts: %w", maxAttempts, objectgraph.ErrConflict)
}

func (s *Store) OpenInvocationCasts(ctx context.Context, owner, computer string) ([]types.CommitmentRecord, error) {
	head, err := loadInboxCached[invocationHead](ctx, s, invocationHeadKind, owner, computer, "open")
	if err != nil {
		return nil, err
	}
	var casts []types.CommitmentRecord
	for id, inv := range head.value {
		rec, err := s.GetCommitmentRecord(ctx, owner, computer, id)
		if err != nil {
			return casts, err
		}
		if rec == nil || rec.SubCall == nil || rec.SubCall.Kind != types.SubCallCast || rec.SubCall.Invocation == nil || rec.SubCall.Invocation.InvocationID != inv {
			return casts, fmt.Errorf("invalid open invocation %s", inv)
		}
		casts = append(casts, *rec)
	}
	return casts, nil
}
