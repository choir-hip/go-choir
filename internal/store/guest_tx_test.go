package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestGuestTxTrajectoryIdentity(t *testing.T) {
	ctx := context.Background()
	s := openFreshSharingStore(t)
	in := types.TrajectoryRecord{TrajectoryID: "trajectory-a", OwnerID: "owner", ComputerID: "computer"}
	tx := s.BeginGuestTx(in.OwnerID, in.ComputerID)
	saved, err := tx.CreateTrajectoryIfAbsent(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	later := saved.CreatedAt.Add(time.Hour)
	cases := map[string]func(*types.TrajectoryRecord){
		"rule":      func(r *types.TrajectoryRecord) { r.SettlementRule.RequiredSubjectRefs = []string{"published"} },
		"version":   func(r *types.TrajectoryRecord) { r.LifecycleVersion++ },
		"sequence":  func(r *types.TrajectoryRecord) { r.ReducerSeq++ },
		"terminal":  func(r *types.TrajectoryRecord) { r.TerminalArtifactHeadRef = "other" },
		"created":   func(r *types.TrajectoryRecord) { r.CreatedAt = later },
		"updated":   func(r *types.TrajectoryRecord) { r.UpdatedAt = later },
		"settled":   func(r *types.TrajectoryRecord) { r.SettledAt = &later },
		"cancelled": func(r *types.TrajectoryRecord) { r.CancelledAt = &later },
	}
	for _, phase := range []string{"staged", "committed"} {
		if phase == "committed" {
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			tx = s.BeginGuestTx(in.OwnerID, in.ComputerID)
		}
		for name, mutate := range cases {
			changed := saved
			mutate(&changed)
			if _, err := tx.CreateTrajectoryIfAbsent(ctx, changed); !errors.Is(err, ErrConcurrentStateChange) {
				t.Errorf("%s %s: got %v, want content conflict", phase, name, err)
			}
		}
		got, err := tx.CreateTrajectoryIfAbsent(ctx, in)
		if err != nil || !got.CreatedAt.Equal(saved.CreatedAt) || !got.UpdatedAt.Equal(saved.UpdatedAt) {
			t.Fatalf("%s retry: %+v %v", phase, got, err)
		}
	}
}
