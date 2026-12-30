package agentcore

// Failure list before implementation:
// - A draft, a wire duplicate, a wrong-kind ID or one unverified/private
//   member leaks into the feed, including via unchecked headlines or labels.
// - The proxy rejects a missing binding, or the next generation loses its head.
// - Failed publication leaks a story, beat or entity from a private draft.
// - A refusal spins, a transient error loses the update, or a stalled POST
//   blocks routing, grows an unbounded queue or prevents shutdown.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func projectionFixture() projectionJob {
	j := projectionJob{owner: "owner", computer: "paper", meta: map[string]routerCaptureMeta{}}
	for i, url := range []string{"https://www.bbc.co.uk/news/1", "https://www.dw.com/en/2"} {
		id, _ := objectgraph.BuildCanonicalID("choir.web_capture", j.owner, fmt.Sprint(i))
		if i == 0 {
			j.event = eventID(j.computer, id)
		}
		j.members = append(j.members, store.EventMembership{EventID: j.event, OwnerID: j.owner, ComputerID: j.computer, CaptureID: id, URL: url, CapturedAt: time.Unix(int64(100+i), 0)})
		j.meta[id] = routerCaptureMeta{Verified: true, Public: true, CaptureID: id, URL: url, Title: "Harbor", Lead: "Port opens", Labels: types.LabelSet{types.LabelWorldUntrusted}}
	}
	return j
}

func TestEventProjectionExport(t *testing.T) {
	var calls atomic.Int32
	hash := "sha256:" + strings.Repeat("a", 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req types.EventProjectionRequest
		if r.Method != "POST" || r.URL.Path != types.EventProjectionPath || json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Error("bad request")
		}
		e := req.Projection
		if types.ValidateEventProjection(e) != nil || req.OwnerID != "owner" ||
			req.ComputerID != "paper" || e.ComputerID != "paper" || e.EventID != projectionFixture().event ||
			e.Title != "Harbor" || e.Summary != "Port opens" || e.BeatSlug != "offbeats" || e.Status != "developing" ||
			len(e.StoryDocumentIDs) != 0 || e.OutletCount != 2 || len(e.SourceCaptureIDs) != 2 || len(e.ProvenanceLabels) != 1 ||
			e.FirstSeenAt.Unix() != 100 || e.UpdatedAt.Unix() != 101+int64(calls.Load()) || e.FirstSeenAt.Location() != time.UTC {
			t.Errorf("payload %+v", req)
		}
		n := calls.Add(1)
		if n == 1 && e.PredecessorID != "" || n == 2 && e.PredecessorID != hash {
			t.Error("bad predecessor")
		}
		fmt.Fprintf(w, `{"event_id":%q,"projection_id":%q}`, e.EventID, hash)
	}))
	defer srv.Close()
	rt := &Runtime{}
	p := NewHTTPStoryPublisher("", srv.URL).(*httpStoryPublisher)
	heads := map[string]string{}
	j := projectionFixture()
	j.story = "unpublished"
	rt.exportProjection(t.Context(), p, j, heads)
	j.members[1].CapturedAt = time.Unix(102, 0)
	rt.exportProjection(t.Context(), p, j, heads)
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
}

func TestEventProjectionRejectsUnsafeEvidence(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unsafe POST") }))
	defer srv.Close()
	p := NewHTTPStoryPublisher("", srv.URL).(*httpStoryPublisher)
	for _, bad := range []string{"private", "unknown", "label", "title", "summary", "wire", "tentative", "kind", "identity", "missing", "scope"} {
		t.Run(bad, func(t *testing.T) {
			j := projectionFixture()
			m := &j.members[1]
			meta := j.meta[m.CaptureID]
			switch bad {
			case "private":
				meta.Public = false
			case "unknown":
				meta.Verified = false
			case "label":
				meta.Labels = []string{"publisher:OWNER_PRIVATE:secret"}
			case "title":
				meta.Title = "owner_private:secret"
			case "summary":
				meta.Lead = "owner_private:secret"
			case "wire":
				m.Origin = "wire:x"
				j.members[0].Origin = m.Origin
			case "tentative":
				m.Tentative = true
			case "kind":
				m.CaptureID = strings.Replace(m.CaptureID, "web_capture", "publication", 1)
				meta.CaptureID = m.CaptureID
			case "identity":
				meta.CaptureID = "other"
			case "missing":
				meta = routerCaptureMeta{}
			case "scope":
				m.OwnerID = "other"
			}
			j.meta[m.CaptureID] = meta
			(&Runtime{}).exportProjection(t.Context(), p, j, map[string]string{})
		})
	}
}

func TestEventProjectionRefusals(t *testing.T) {
	for _, status := range []int{400, 403, 409, 408, 429, 502, 503, 504} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var calls atomic.Int32
			j := projectionFixture()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) < 3 || status == 504 {
					w.WriteHeader(status)
					return
				}
				fmt.Fprintf(w, `{"event_id":%q,"projection_id":"sha256:%s"}`, j.event, strings.Repeat("b", 64))
			}))
			defer srv.Close()
			heads := map[string]string{}
			(&Runtime{}).exportProjection(t.Context(), NewHTTPStoryPublisher("", srv.URL).(*httpStoryPublisher), j, heads)
			want := int32(3)
			if status == 400 || status == 403 || status == 409 {
				want = 1
			}
			if calls.Load() != want || (len(heads) == 1) != (want == 3 && status != 504) {
				t.Fatal(calls.Load(), heads)
			}
		})
	}
}

func TestEventProjectionPublishedPin(t *testing.T) {
	rt, s := testRuntime(t)
	ctx := t.Context()
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	o, c := "newsroom-test", rt.cfg.ComputerID
	if _, err := rt.RegisterNewsroomBeat(ctx, o, c, worldmachine.NewsroomBeatSpec{Slug: "world", Label: "World", BeatOrigin: worldmachine.BeatOriginOwnerSeed}, time.Now()); err != nil {
		t.Fatal(err)
	}
	doc := seedStory(t, s, o, c, "world", "Harbor", "Port opens.", mustCanonicalJSON(map[string]any{"topical_entities": []string{"wd:Q42", "wd:Q42", "bad value", "owner_private:x"}}))
	if _, err := rt.RegisterNewsroomStory(ctx, o, c, doc, "world", "Harbor", time.Now()); err != nil {
		t.Fatal(err)
	}
	j := projectionJob{owner: o, computer: c, story: doc}
	var e types.EventProjection
	rt.linkProjectionStory(ctx, j, &e)
	if len(e.StoryDocumentIDs) != 0 {
		t.Fatal("draft linked")
	}
	if err := rt.assignPublication(ctx, &newsroomPublisher{}, StoryVersion{o, c, doc, "rev-" + doc, 1}); err != nil {
		t.Fatal(err)
	}
	rt.linkProjectionStory(ctx, j, &e)
	if len(e.StoryDocumentIDs) != 1 || !strings.HasPrefix(e.StoryDocumentIDs[0], "obj:choir.publication_version:") || e.Status != "published" || e.BeatSlug != "world" || strings.Join(e.EntityIDs, ",") != "wd:Q42" {
		t.Fatalf("%+v", e)
	}
}

func TestEventProjectionRouterBackpressure(t *testing.T) {
	started, release := make(chan struct{}, 1), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
	}))
	defer srv.Close()
	defer close(release)
	rt, o, c := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{"Second report of the quake": {target: "First report of the quake"}}})
	rt.SetStoryPublisher(NewHTTPStoryPublisher("", srv.URL))
	defer rt.projections.stop()
	sink := rt.researchDeps.Captures.(*routerCaptureSink)
	var inputs []eventInput
	for i, m := range projectionFixture().members {
		id, _ := objectgraph.BuildCanonicalID("choir.web_capture", o, fmt.Sprint(i))
		title := []string{"First report of the quake", "Second report of the quake"}[i]
		var item sourcegraph.CaptureItem
		item.URL, item.Title = m.URL, title
		sink.items[id] = item
		inputs = append(inputs, capItem(id, title, m.URL, ""))
	}
	done := make(chan error, 1)
	go func() { _, err := rt.resolveEvents(t.Context(), o, c, inputs); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("router stalled")
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no live export")
	}
	queued := make(chan struct{})
	go func() {
		j := projectionFixture()
		for range 1000 {
			rt.enqueueProjection(j.owner, j.computer, eventShadowView{EventID: j.event, Members: j.members, Origins: map[string]bool{"a": true, "b": true}, Publishers: map[string]bool{"a": true, "b": true}}, "", j.meta)
		}
		close(queued)
	}()
	select {
	case <-queued:
	case <-time.After(time.Second):
		t.Fatal("queue blocked")
	}
	if len(rt.projections.jobs) != cap(rt.projections.jobs) {
		t.Fatal("queue not full")
	}
}

func TestEventProjectionNoPlatform(t *testing.T) {
	rt := &Runtime{}
	rt.SetStoryPublisher(NewHTTPStoryPublisher("http://proxy.invalid", ""))
	j := projectionFixture()
	rt.enqueueProjection(j.owner, j.computer, eventShadowView{EventID: j.event, Members: j.members, Origins: map[string]bool{"a": true, "b": true}, Publishers: map[string]bool{"a": true, "b": true}}, "", j.meta)
	if rt.projections.jobs != nil {
		t.Fatal("started worker without platform URL")
	}
}

func TestEventProjectionNetworkAndWrongAck(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			panic(http.ErrAbortHandler)
		}
		fmt.Fprintf(w, `{"event_id":"wrong","projection_id":"sha256:%s"}`, strings.Repeat("f", 64))
	}))
	defer srv.Close()
	heads := map[string]string{}
	(&Runtime{}).exportProjection(t.Context(), NewHTTPStoryPublisher("", srv.URL).(*httpStoryPublisher), projectionFixture(), heads)
	if calls.Load() != 2 || len(heads) != 0 {
		t.Fatal(calls.Load(), heads)
	}
}
