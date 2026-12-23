package agentcore

import (
	"context"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list for Paper Pass #2 Wave P2, the cell deadline wake, written
// before the fix:
//
//	D1  a cell that records its terminal fate leaves its deadline wake armed;
//	D2  the disarm names another occurrence than the arm (the run record moved
//	    on), so the wake still fires;
//	D3  a cell with no terminal fate loses its wake and is never closed.
func TestCellTerminalDeadlineDisarmedOnlyByTerminalFate(t *testing.T) {
	for _, terminal := range []string{"commit", "abort", "none"} {
		t.Run(terminal, func(t *testing.T) {
			rt, _ := testRuntime(t)
			rt.kernelMode = true
			var armed, disarmed []string
			rt.scheduleActor = func(_ context.Context, o, c, a, kind, content, tr, from string, _ time.Time) error {
				armed = append(armed, o+"|"+c+"|"+a+"|"+kind+"|"+content+"|"+tr+"|"+from)
				return nil
			}
			rt.SetDisarmActor(func(_ context.Context, o, c, a, kind, content, tr, from string) error {
				disarmed = append(disarmed, o+"|"+c+"|"+a+"|"+kind+"|"+content+"|"+tr+"|"+from)
				return nil
			})
			scope := testReductionScope()
			scope.ComputerID = rt.TextureComputerID()
			scope.CellID = "cell-disarm-" + terminal
			now := time.Now().UTC()
			rec := &types.RunRecord{
				RunID: scope.RunID, OwnerID: scope.OwnerID, ComputerID: scope.ComputerID,
				AgentID: scope.FromAgentID, ChannelID: scope.ChannelID, State: types.RunPassivated,
				CreatedAt: now, UpdatedAt: now,
			}
			if err := rt.store.CreateRun(context.Background(), *rec); err != nil {
				t.Fatal(err)
			}
			reduction := &rlmCallReduction{active: true, rec: rec, scope: scope, st: rt.store, ledger: rt.store}
			ctx, cancel := context.WithDeadline(context.Background(), now.Add(time.Minute))
			defer cancel()
			rt.armCellTerminalDeadline(ctx, reduction)
			if len(armed) != 1 {
				t.Fatalf("armed = %v", armed)
			}
			rec.UpdatedAt = now.Add(time.Second) // the run record moved on
			switch terminal {
			case "commit":
				if err := reduction.commit(context.Background(), nil); err != nil {
					t.Fatal(err)
				}
			case "abort":
				if err := reduction.abort(context.Background(), cellFateFailure, "boom"); err != nil {
					t.Fatal(err)
				}
			}
			if terminal != "none" {
				if len(disarmed) != 1 || disarmed[0] != armed[0] {
					t.Fatalf("disarmed = %v; want the armed occurrence %v", disarmed, armed)
				}
				return
			}
			if len(disarmed) != 0 {
				t.Fatalf("disarmed without a terminal fate: %v", disarmed)
			}
			content, err := encodeCellTerminalDeadline(rec, scope)
			if err != nil {
				t.Fatal(err)
			}
			if err := rt.HandleCellTerminalDeadline(context.Background(), rec.OwnerID, rec.ComputerID, rec.AgentID, content); err != nil {
				t.Fatal(err)
			}
			fate, found, err := CellFate(context.Background(), rt.store, scope.OwnerID, scope.RunID, scope.CellID)
			if err != nil || !found || fate != cellFateTimeout {
				t.Fatalf("fate = %q found=%t err=%v; want the deadline to close the cell", fate, found, err)
			}
		})
	}
}
