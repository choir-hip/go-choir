package actorruntime

import (
	"context"
	"testing"
	"time"
)

// The disarm consumes exactly the durable occurrence its arguments scheduled.
func TestCellTerminalDeadlineDisarmConsumesTheScheduledWake(t *testing.T) {
	ctx := context.Background()
	env := newAdapterTestEnv(t)
	adapter := env.adapter
	due := time.Now().Add(time.Hour)
	for _, content := range []string{`{"cell":"a"}`, `{"cell":"b"}`} {
		if err := adapter.schedule(ctx, "owner", "computer", "agent", "cell_terminal_deadline", content, "traj", "", due); err != nil {
			t.Fatal(err)
		}
	}
	if err := adapter.disarm(ctx, "owner", "computer", "agent", "cell_terminal_deadline", `{"cell":"a"}`, "traj", ""); err != nil {
		t.Fatal(err)
	}
	left, err := adapter.log.Unprocessed(ctx, scopedActorMailboxID("owner", "computer", "agent"))
	if err != nil || len(left) != 1 || left[0].Content != `{"cell":"b"}` {
		t.Fatalf("unprocessed = %+v, %v; want only cell b", left, err)
	}
}
