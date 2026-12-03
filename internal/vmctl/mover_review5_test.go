package vmctl

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Round 4 follow-up of the follow-up: the health probe never takes a lock an
// operator needs; the divergence mark lands on the recovering row and says
// diverged in the log.

func TestHealthsProbeNeverTakesTheLockAnOperatorNeeds(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.hook = func(s string) error {
		if s == StepRouteLag {
			return errCrashed // a dead move: moving, no mark, no lock
		}
		return nil
	}
	_, _ = w.move()
	w.mover.hook = nil
	ctx, stop := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for ctx.Err() == nil {
			_ = w.mover.StuckMoves(context.Background())
		}
	}()
	busy := 0
	for i := 0; i < 200; i++ {
		lk, err := w.store.LockComputer(context.Background(), testComputer)
		if errors.Is(err, placement.ErrComputerLocked) {
			busy++
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		lk.Unlock()
	}
	stop()
	wg.Wait()
	if busy != 0 {
		t.Fatalf("the health probe held the computer's lock %d times in 200 tries", busy)
	}
	if n := len(w.mover.StuckMoves(context.Background())); n != 1 {
		t.Fatalf("a dead move is not counted (%d)", n)
	}
}

func TestTheDivergenceMarkLandsOnTheRecoveringRowAndTheLogSaysDiverged(t *testing.T) {
	w := newMoveWorld(t)
	row := w.stuckAtStart()
	var mu sync.Mutex
	var logs []string
	m := w.newMover()
	m.Logf = func(f string, a ...any) {
		mu.Lock()
		logs = append(logs, strings.ToLower(sprintf(f, a...)))
		mu.Unlock()
	}
	w.wrapped["node-a"] = &faultEndpoint{MoveEndpoint: w.client, onStop: func() { w.tape.head = "head-2" }}
	_, _ = m.Abandon(context.Background(), testComputer, row.Epoch)
	p := w.row()
	if p.State != placement.StateRecovering || p.Stuck != placement.StuckMark(placement.StuckDiverged, "abandon") {
		t.Fatalf("row = %+v, want recovering diverged@abandon", p)
	}
	mu.Lock()
	defer mu.Unlock()
	found := false
	for _, l := range logs {
		if strings.Contains(l, "diverged") {
			found = true
		}
		if strings.Contains(l, "tape_ahead") {
			t.Fatalf("the log calls the divergence tape_ahead: %s", l)
		}
	}
	if !found {
		t.Fatalf("no log line says diverged: %v", logs)
	}
}

func sprintf(f string, a ...any) string { return fmt.Sprintf(f, a...) }
