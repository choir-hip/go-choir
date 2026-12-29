package agentcore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/historyread"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list, written before implementation:
//   - a runtime archive reader error that visibly refuses known corruption
//     (ErrCorrupt, including a catalog known unreadable step) silently falls
//     back to the hot store for run-event, trajectory, owner-event, run-memory
//     and recovery/cursor reads;
//   - ordinary ErrIncomplete coverage stops falling back to the complete hot
//     store.
type allShapeFakeHistory struct {
	calls int
	err   error
}

func (f *allShapeFakeHistory) ReadRunEvents(context.Context, historycatalog.Authz, string, int64, int, uint64, string) (historyread.RunHistoryPage, error) {
	f.calls++
	return historyread.RunHistoryPage{}, f.err
}

func (f *allShapeFakeHistory) ReadRunEventsOfKind(context.Context, historycatalog.Authz, string, string, uint64, string) ([]types.EventRecord, error) {
	f.calls++
	return nil, f.err
}

func (f *allShapeFakeHistory) ReadTrajectoryEvents(context.Context, historycatalog.Authz, string, int, uint64, string) ([]types.EventRecord, error) {
	f.calls++
	return nil, f.err
}

func (f *allShapeFakeHistory) ReadOwnerEventsAfter(context.Context, historycatalog.Authz, string, int64, int, uint64, string) ([]types.EventRecord, error) {
	f.calls++
	return nil, f.err
}

func (f *allShapeFakeHistory) ReadOwnerEventsNewest(context.Context, historycatalog.Authz, string, int, uint64, string) ([]types.EventRecord, error) {
	f.calls++
	return nil, f.err
}

func (f *allShapeFakeHistory) ReadRunMemoryEntries(context.Context, historycatalog.Authz, string, string, uint64, string) ([]types.RunMemoryEntry, error) {
	f.calls++
	return nil, f.err
}

func (f *allShapeFakeHistory) ReadRunMemoryEntriesForAgent(context.Context, historycatalog.Authz, string, string, []string, uint64, string) ([]types.RunMemoryEntry, error) {
	f.calls++
	return nil, f.err
}

func TestRuntimeHistoryReadersRefuseKnownCorruptionWithoutHotFallback(t *testing.T) {
	rt, _ := testAPISetup(t)
	ctx := context.Background()
	run, err := rt.createRunWithMetadata(ctx, "history corruption refusal", "user-alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	appendTestRunEvents(t, rt, run, 2)
	rawDB, err := sql.Open("sqlite", store.StateDBPath(rt.cfg.StorePath))
	if err != nil {
		t.Fatal(err)
	}
	head := strings.Repeat("c", 64)
	if _, err := rawDB.Exec(`INSERT INTO computer_event_projection_heads
		(computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, pending_transition_ref,
		 desired_state_commitment, effective_state_commitment, reducer_version, credential_revocation_epoch, updated_at)
		VALUES (?,?,?,?,?,NULL,?,?,?,?,?)
		ON CONFLICT(computer_id) DO UPDATE SET sequence=excluded.sequence, canonical_event_head=excluded.canonical_event_head`,
		rt.cfg.ComputerID, 5, head, head, head, head, head, 7, 129, "2026-12-27T12:00:00Z"); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}
	fake := &allShapeFakeHistory{err: fmt.Errorf("%w: catalog knows an unreadable projection batch step", historycatalog.ErrCorrupt)}
	rt.SetRunHistoryReader(fake)
	owner, runID, agentID, trajectory := run.OwnerID, run.RunID, "agent-1", run.TrajectoryID
	calls := []struct {
		name string
		call func() error
	}{
		{"ListRunEvents", func() error {
			_, err := rt.ListRunEvents(ctx, owner, runID, 0, 100)
			return err
		}},
		{"ListRunEventsOfKind", func() error {
			_, err := rt.ListRunEventsOfKind(ctx, owner, runID, types.EventRunStarted)
			return err
		}},
		{"ListTrajectoryEvents", func() error {
			_, err := rt.ListTrajectoryEvents(ctx, owner, trajectory, 100)
			return err
		}},
		{"ListOwnerEventsAfter", func() error {
			_, err := rt.ListOwnerEventsAfter(ctx, owner, 0, 100)
			return err
		}},
		{"ListOwnerEventsNewest", func() error {
			_, err := rt.ListOwnerEventsNewest(ctx, owner, 100)
			return err
		}},
		{"ListRunMemoryEntries", func() error {
			_, err := rt.ListRunMemoryEntries(ctx, owner, runID)
			return err
		}},
		{"ListRunMemoryEntriesForAgent", func() error {
			_, err := rt.ListRunMemoryEntriesForAgent(ctx, owner, agentID, nil)
			return err
		}},
		{"cursorStore.ListRunMemoryEntries", func() error {
			_, err := rt.cursorStore().ListRunMemoryEntries(ctx, owner, runID)
			return err
		}},
		{"cursorStore.ListRunMemoryEntriesForAgent", func() error {
			_, err := rt.cursorStore().ListRunMemoryEntriesForAgent(ctx, owner, agentID, nil)
			return err
		}},
	}
	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			before := fake.calls
			err := tc.call()
			if err == nil || !errors.Is(err, historycatalog.ErrCorrupt) {
				t.Fatalf("%s = %v, want visible ErrCorrupt refusal", tc.name, err)
			}
			if fake.calls <= before {
				t.Fatalf("%s did not consult the installed archive reader", tc.name)
			}
		})
	}

	// An error that names known corruption alongside incomplete coverage stays
	// a visible refusal; only ordinary incomplete coverage may fall back.
	fake.err = fmt.Errorf("%w: %w", historycatalog.ErrIncomplete, historycatalog.ErrCorrupt)
	for _, tc := range calls {
		t.Run("combined/"+tc.name, func(t *testing.T) {
			err := tc.call()
			if err == nil || !errors.Is(err, historycatalog.ErrCorrupt) {
				t.Fatalf("%s combined corruption error = %v, want visible ErrCorrupt refusal", tc.name, err)
			}
		})
	}

	// Ordinary incomplete coverage still falls back to the complete hot store.
	fake.err = fmt.Errorf("%w: catalog behind", historycatalog.ErrIncomplete)
	if events, err := rt.ListRunEvents(ctx, owner, runID, 0, 100); err != nil || len(events) == 0 {
		t.Fatalf("incomplete ListRunEvents = %d events, %v; want hot fallback", len(events), err)
	}
	if _, err := rt.ListRunMemoryEntries(ctx, owner, runID); err != nil {
		t.Fatalf("incomplete ListRunMemoryEntries = %v; want hot fallback", err)
	}
	if _, err := rt.ListRunMemoryEntriesForAgent(ctx, owner, agentID, nil); err != nil {
		t.Fatalf("incomplete ListRunMemoryEntriesForAgent = %v; want hot fallback", err)
	}
}

func TestStartupRefusalWithoutHead(t *testing.T) {
	rt, h := testAPISetup(t)
	ctx := context.Background()
	run, err := rt.createRunWithMetadata(ctx, "startup refusal", "user-alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	rt.SetRunHistoryReader(historyread.NewRefusingHistoryReader(errors.New("tampered")))
	if _, err := rt.ListRunEvents(ctx, "", run.RunID, 0, 10); !errors.Is(err, historycatalog.ErrCorrupt) {
		t.Errorf("missing scope: %v", err)
	}
	if _, err := rt.ListRunMemoryEntries(ctx, run.OwnerID, run.RunID); !errors.Is(err, historycatalog.ErrCorrupt) {
		t.Errorf("missing head: %v", err)
	}
	if code, _, _ := getRunEventsPage(t, h, fmt.Sprintf("/api/runs/%s/events", run.RunID), "user-alice"); code != 500 {
		t.Errorf("HTTP %d", code)
	}
}
