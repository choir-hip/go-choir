package actorruntime

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/actor"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
)

// Slice 3: Texture wakes have their own dispatcher lane so a story's draft or
// feed never starves behind slow research runs in the shared slots.
// Failure list:
//   - L1 the dispatcher options lose the Texture lane or make it too narrow;
//   - L2 with every shared slot held by slow research runs, a Texture wake
//     does not start.

func TestKernelDispatcherHasDedicatedTextureLane(t *testing.T) {
	wantPrefix := deskmanifest.DocumentCustodianName() + ":"
	for _, lane := range kernelDispatcherOptions("sink").Lanes {
		if lane.Prefix == wantPrefix {
			if lane.MaxConcurrent < 8 {
				t.Fatalf("Texture lane MaxConcurrent = %d, want at least 8", lane.MaxConcurrent)
			}
			return
		}
	}
	t.Fatalf("the dispatcher has no %q lane: %+v", wantPrefix, kernelDispatcherOptions("sink").Lanes)
}

func TestTextureWakeStartsWhileSlowDesksHoldEverySharedSlot(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "actor.db")+"?_pragma=busy_timeout(60000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	l, err := actor.NewSQLiteLog(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	now := time.Now().UTC()
	const slow = 40
	for i := 0; i < slow; i++ {
		to := scopedActorMailboxID("owner", "computer", fmt.Sprintf("research:r%d", i))
		if _, err := l.Append(ctx, actor.Update{UpdateID: fmt.Sprintf("r%d", i), ToAgentID: to, FromAgentID: "test", Kind: "k", Content: "c", CreatedAt: now.Add(-time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	texture := scopedActorMailboxID("owner", "computer", deskmanifest.DocumentInbox("story-doc-1"))
	if _, err := l.Append(ctx, actor.Update{UpdateID: "tex-1", ToAgentID: texture, FromAgentID: "test", Kind: "k", Content: "c", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	textureStarted := make(chan struct{}, 1)
	var mu sync.Mutex
	startedSlow := 0
	h := actor.HandlerFunc(func(ctx context.Context, agentID string, u actor.Update, mem []byte) ([]byte, error) {
		if strings.HasPrefix(agentID, deskmanifest.DocumentCustodianName()+":") || strings.Contains(agentID, deskmanifest.DocumentCustodianName()+":") {
			select {
			case textureStarted <- struct{}{}:
			default:
			}
			return mem, nil
		}
		mu.Lock()
		startedSlow++
		mu.Unlock()
		select {
		case <-release:
		case <-ctx.Done():
		}
		return mem, nil
	})
	opts := kernelDispatcherOptions("sink")
	opts.PollInterval = 10 * time.Millisecond
	d := actor.NewDispatcher(l, h, opts)
	go d.Run(ctx)
	defer d.Stop()
	defer close(release)
	select {
	case <-textureStarted:
	case <-time.After(5 * time.Second):
		mu.Lock()
		n := startedSlow
		mu.Unlock()
		t.Fatalf("Texture wake did not start while %d slow desks held the shared slots", n)
	}
}
