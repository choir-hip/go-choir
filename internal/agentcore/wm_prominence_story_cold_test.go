package agentcore

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Pause the first loader at the graph reader check. Other callers share
// its pending snapshot but retain their own contexts for point reads.
type pausedProminenceReader struct {
	context.Context
	pause func()
}

func (p pausedProminenceReader) Value(key any) any {
	p.pause()
	return p.Context.Value(key)
}

func TestStoryRevisionProminenceCold(t *testing.T) {
	rt, _ := testRuntime(t)
	owner, computer, doc := "cold", rt.cfg.ComputerID, "story"
	wm := rt.store.WorldMachine(owner, computer)
	now := time.Now().UTC()
	wctx := objectgraph.WithWriter(t.Context(), objectgraph.WriterTexture)
	if err := rt.store.CreateDocument(wctx, types.Document{OwnerID: owner, ComputerID: computer, DocID: doc, Title: "Story", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	rev := wm6StoryRevision("custom", doc, "Story")
	rev.OwnerID, rev.AuthorKind, rev.CreatedAt = owner, types.AuthorUser, now
	rev.Metadata = []byte(`{"prominence_horizons":[{"horizon_hours":6,"probability":0.75}]}`)
	if err := rt.store.CreateRevision(wctx, rev); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"canonical", "custom", "default", "private"} {
		in := worldmachine.StoryProminenceInput{
			StoryDocID: doc, RevisionKey: id, AuthorEntityID: worldmachine.NewsroomStoryEntityID(doc),
			CreatedAt: now, TopicalEntities: []string{"ent:grid"}, ValueProvenance: worldmachine.ProminenceValueDeclared,
			Items: []worldmachine.ProminenceForecastItem{{HorizonHours: 24, Probability: .5}},
		}
		switch id {
		case "custom":
			in.Items[0] = worldmachine.ProminenceForecastItem{HorizonHours: 6, Probability: .75}
		case "default":
			in.ValueProvenance = worldmachine.ProminenceValueDefault
		case "private":
			in.ProvenanceLabels = []string{worldmachine.OwnerPrivateCaptureLabel}
		}
		if _, err := worldmachine.RecordStoryProminenceForecasts(wmKernelContext(t.Context()), wm, in); err != nil {
			t.Fatal(err)
		}
	}
	warm, err := wm.Snapshot(wmKernelContext(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	rt.store.ResetWorldMachineSnapshotCacheForTests()
	defer pauseProminenceSnapshot(t, wm)()
	for _, tc := range []struct {
		id    string
		score float64
	}{{"canonical", .5}, {"custom", .75}, {"default", 0}, {"private", 0}, {"undeclared", 0}, {"", 0}} {
		t.Run(tc.id, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			want := worldmachine.StoryRevisionProminenceScore(warm, doc, tc.id, now)
			if tc.id == "" {
				want = worldmachine.StoryProminenceSummary{StoryDocID: doc}
			}
			start := time.Now()
			got, err := rt.StoryRevisionProminenceScore(ctx, owner, computer, doc, tc.id, now)
			if elapsed := time.Since(start); err != nil || elapsed >= time.Second || got.HasProminence != (tc.score > 0) || !reflect.DeepEqual(got, want) {
				t.Fatalf("after %v: %+v, %v, want %+v", elapsed, got, err, want)
			}
			if tc.score > 0 && (len(got.Horizons) != 1 || got.Horizons[0].Probability != tc.score) {
				t.Fatalf("wrong forecast: %+v", got)
			}
		})
	}
}

func pauseProminenceSnapshot(t *testing.T, wm *worldmachine.Store) func() {
	t.Helper()
	entered, resume, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	loader := pausedProminenceReader{wmKernelContext(t.Context()), sync.OnceFunc(func() { close(entered); <-resume })}
	go func() {
		_, release, err := wm.AcquireSharedSnapshot(loader)
		release()
		done <- err
	}()
	finish := func() {
		close(resume)
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	select {
	case <-entered:
		return finish
	case <-time.After(3 * time.Second):
		close(resume)
		t.Fatal("snapshot did not start")
		return nil
	}
}
