package actorruntime

import (
	"context"
	"errors"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/actor"
	"github.com/yusefmosiah/go-choir/internal/agentcore"
)

func TestDeskWakeDeliveryDisposition(t *testing.T) {
	env := newAdapterTestEnv(t)
	h := &actorHandler{rt: env.adapter.Runtime}
	update := actor.Update{ToAgentID: scopedActorMailboxID("owner", "autoputer-test", "research:test"), Content: agentcore.DeskWakePrefix + "missing"}
	if _, err := h.handleInboxRecord(env.ctx, update, nil); !errors.Is(err, actor.ErrDurableInvalid) || errors.Is(err, actor.ErrDeferUnprocessed) {
		t.Fatalf("missing durable request: %v", err)
	}
	ctx, cancel := context.WithCancel(env.ctx)
	cancel()
	if _, err := h.handleInboxRecord(ctx, update, nil); !errors.Is(err, actor.ErrDeferUnprocessed) {
		t.Fatalf("interrupted store read: %v", err)
	}
}
