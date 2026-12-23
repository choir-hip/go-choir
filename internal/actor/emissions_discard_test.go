package actor

import (
	"context"
	"testing"
)

// A wake armed and disarmed inside one activation never reaches the log.
func TestEmissionBufferDiscard(t *testing.T) {
	ctx, buf := withEmissions(context.Background())
	EmissionsFromCtx(ctx).Add(Update{UpdateID: "a"})
	EmissionsFromCtx(ctx).Add(Update{UpdateID: "b"})
	if !EmissionsFromCtx(ctx).Discard("a") || EmissionsFromCtx(ctx).Discard("a") {
		t.Fatal("Discard must report exactly the one removal")
	}
	if got := buf.drain(); len(got) != 1 || got[0].UpdateID != "b" {
		t.Fatalf("drained = %+v; want only b", got)
	}
}
