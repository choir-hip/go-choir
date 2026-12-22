package worldmachine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// listRefusingStore counts and refuses every listing. It embeds the Store
// interface only, so a full-scope load has no other way in.
type listRefusingStore struct {
	objectgraph.Store
	lists int
}

func (s *listRefusingStore) ListObjects(context.Context, objectgraph.ListFilter) ([]objectgraph.Object, error) {
	s.lists++
	return nil, errors.New("listing refused")
}

// Failure list (written before the fix): reading one event loads or lists the
// whole world-machine scope (the Paper VM stalls); a missing event is an error
// or a zero event reported as present.
func TestGetEventIsAPointRead(t *testing.T) {
	ctx := context.Background()
	og, scope := newEgressSQLStore(t)
	event := Event{Envelope: EventEnvelope{ID: "wm:texture_rev:r1", AuthorEntityID: "entity:a",
		TopicTags: []string{"document:write", "doc:d1"}, CreatedAt: time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)}}
	writer := NewStore(og, scope)
	obj, err := writer.marshalObject(KindEvent, event.Envelope.ID, event, nil, event.Envelope.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := og.PutObject(ctx, obj); err != nil {
		t.Fatal(err)
	}

	refusing := &listRefusingStore{Store: og}
	wm := NewStore(refusing, scope)
	got, ok, err := wm.GetEvent(ctx, " wm:texture_rev:r1 ")
	if err != nil || !ok || got.Envelope.ID != event.Envelope.ID || len(got.Envelope.TopicTags) != 2 {
		t.Fatalf("GetEvent = %+v, %v, %v", got, ok, err)
	}
	got, ok, err = wm.GetEvent(ctx, "wm:texture_rev:absent")
	if err != nil || ok || got.Envelope.ID != "" {
		t.Fatalf("GetEvent(absent) = %+v, %v, %v", got, ok, err)
	}
	if refusing.lists != 0 {
		t.Fatalf("GetEvent listed %d times; want 0", refusing.lists)
	}
}
