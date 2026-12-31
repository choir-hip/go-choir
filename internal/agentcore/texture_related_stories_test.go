package agentcore

// Failure list, before implementation:
// 1. A private opening, draft or tainted run reaches corpus search.
// 2. Search snippets, self, duplicate, opinion or unverified routes become quotes.
// 3. A slow or unavailable corpus stalls the frame or erases WM context.
// 4. The permalink, exact text, date or world label disappears in rendering.
// 5. A typed transclusion validates but fails the live story publish gate.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/quotematch"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func relatedFixture(t *testing.T, mode string) (*Runtime, *types.RunRecord, textureFrameBase) {
	t.Helper()
	f := newPublishAutoFixture(t, "related", 62878)
	f.putSchedule(t, "rss:harbor", "req-harbor")
	f.arrival(t, "rss:harbor", "cap-harbor")
	id := f.openStory(t, agentprofile.Management+":"+f.owner, mode, []string{"cap-harbor"}, nil, types.CommitmentEmitterAgent)
	doc, err := f.rt.store.GetLifecycleDocument(context.Background(), f.owner, f.computer, id)
	if err != nil {
		t.Fatal(err)
	}
	doc.Title = "Never send a private edit"
	return f.rt, &types.RunRecord{OwnerID: f.owner, ComputerID: f.computer, RunID: "run-related"}, textureFrameBase{doc: doc, rev: types.Revision{Content: "Never send a draft"}}
}

func TestTextureFrameRelatedStories(t *testing.T) {
	for _, mode := range []string{"search", "related", "empty", "private", "tainted", "error", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			publish := types.CastPublishAuto
			if mode == "private" {
				publish = ""
			}
			rt, rec, b := relatedFixture(t, publish)
			if mode == "tainted" {
				rt.taintRun(rec.RunID, types.NewLabelSet(types.OwnerPrivateLabel("mail")))
			}
			const own = "/pub/texture/today"
			const prior = "/pub/texture/yesterday"
			const quote = "The harbor reopened at dawn."
			pub := types.StoryPublicationID(rec.OwnerID, "prior")
			self := types.StoryPublicationID(rec.OwnerID, b.doc.DocID)
			if mode == "related" || mode == "empty" {
				rt.storeCachedStoryRoute(rec.OwnerID, b.doc.DocID, own)
			}
			var calls, search, related atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				q := r.URL.Query()
				switch r.URL.Path {
				case "/internal/platform/publications/related":
					related.Add(1)
					if q.Get("route") != own || q.Get("limit") != "5" {
						t.Errorf("related %v", q)
					}
					if mode == "empty" {
						w.Write([]byte(`{"links":[]}`))
						return
					}
					w.Write([]byte(`{"links":[{"publication_id":"` + pub + `","route":{"bare":"` + prior + `","permalink":"` + prior + `/v2"}}]}`))
				case "/internal/platform/published/search":
					search.Add(1)
					if q.Get("q") != "Harbor reopens" || q.Get("limit") != "5" {
						t.Errorf("search %v", q)
					}
					if mode == "error" {
						http.Error(w, "offline", 503)
						return
					}
					if mode == "timeout" {
						<-r.Context().Done()
						return
					}
					json.NewEncoder(w).Encode(researchtools.PublishedAnswer{Pieces: []researchtools.PublishedPiece{
						{Kind: "story", PublicationID: self, RoutePath: own}, {Kind: "opinion", PublicationID: pub, RoutePath: prior},
						{Kind: "story", PublicationID: pub, RoutePath: "https://outside.example/pub/texture/no"},
						{Kind: "story", PublicationID: pub, RoutePath: prior, Snippet: "Do not quote this snippet"}, {Kind: "story", PublicationID: pub, RoutePath: prior}}})
				case "/internal/platform/published/story":
					if q.Get("publication_id") == self {
						http.NotFound(w, r)
						return
					}
					if q.Get("route") != prior {
						t.Errorf("unexpected lookup %v", q)
						http.NotFound(w, r)
						return
					}
					json.NewEncoder(w).Encode(researchtools.PublishedStoryResult{SourceKind: "publication_version", PublicationID: pub, PublicationVersionID: "obj:choir.publication_version:paper:abc", RoutePath: prior, PermalinkPath: prior + "/v2", Revision: 2, Title: "Earlier report", PublishedAt: "2026-12-30T02:00:00Z", Blocks: []researchtools.PublishedStoryBlock{{Kind: "heading", Text: "Earlier report"}, {Kind: "paragraph", Text: quote}}})
				default:
					t.Errorf("unexpected %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			rt.researchDeps = &researchtools.Dependencies{Captures: researchtools.NewCorpusdCaptureSink(srv.URL)}
			start := time.Now()
			frame := rt.buildTextureFrame(context.Background(), rec, b)
			if time.Since(start) > 3*time.Second {
				t.Fatal("frame exceeded deadline")
			}
			if mode == "private" || mode == "tainted" {
				if calls.Load() != 0 {
					t.Fatal("private egress")
				}
				return
			}
			if (related.Load() == 1) != (mode == "related" || mode == "empty") || (search.Load() == 1) != (mode != "related") {
				t.Fatalf("related=%d search=%d", related.Load(), search.Load())
			}
			if mode == "error" || mode == "timeout" {
				if len(frame.RelatedStories) != 0 {
					t.Fatal("unexpected results")
				}
				return
			}
			if len(frame.RelatedStories) != 1 || !rt.runLabelSet(rec.RunID).Has(types.LabelWorldUntrusted) {
				t.Fatalf("stories or labels: %+v %v", frame.RelatedStories, rt.runLabelSet(rec.RunID))
			}
			_, section := texturewrite.BoundFrameRelated(texturewrite.FrameRelatedHeader, frame.RelatedStories)
			for _, want := range []string{"https://choir.news" + prior + "/v2", pub, "Earlier report", "2026-12-30", quote, "cited_stories", "transclusion"} {
				if !strings.Contains(section, want) {
					t.Errorf("missing %q in %s", want, section)
				}
			}
		})
	}
}

func TestRelatedStoriesMergeWorldMachine(t *testing.T) {
	old := []texturewrite.FrameRelated{{DocID: "prior", EventID: "event", Relation: "overlap"}, {DocID: "other"}}
	fresh := []texturewrite.FrameRelated{{PublicationID: types.StoryPublicationID("owner", "prior"), Route: "/pub/texture/prior/v2", Lead: "Earlier news."}}
	got := mergeTextureRelated("owner", old, fresh)
	if len(got) != 2 || got[0].EventID != "event" || got[0].Lead != "Earlier news." || got[1].DocID != "other" {
		t.Fatalf("%+v", got)
	}
}

func TestTransclusionPublishContract(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	slug := "earlier-" + shortPubIDSuffix(types.StoryPublicationID("owner", "prior"))
	route := "/pub/texture/" + slug + "/v2"
	const quote = "The harbor reopened at dawn."
	rev := wm6StoryRevision("rev-new", "new", "Harbor traffic resumes", "a", "b", "prior")
	base, entities, err := texturewrite.Base(rev)
	if err != nil {
		t.Fatal(err)
	}
	entities[2].Target = texturedoc.SourceTarget{Kind: "publication_span", URI: "pub:" + route}
	captures := wm6FakeCaptures{byKey: map[string]texturewrite.Capture{}}
	for id, u := range map[string]string{"a": "https://reuters.com/news", "b": "https://apnews.com/news", "prior": "https://choir.news" + route} {
		captures.byKey[id] = texturewrite.Capture{Doc: id, URL: u, Blocks: []quotematch.Block{{ID: "p", Text: quote}}}
	}
	rt.SetTextureCaptures(captures)
	base.Doc.Content[1].Content[0].Text = strings.Repeat("The port authority reopened the harbor after the storm and ships began returning to the docks. ", 30)
	rev.BodyDoc, _ = json.Marshal(base)
	rev.SourceEntities, _ = json.Marshal(entities)
	doc := types.Document{DocID: rev.DocID, ComputerID: rt.cfg.ComputerID}
	if eval := rt.evaluateStoryPublish(ctx, "owner", doc, rev); eval.Held != "" || len(eval.Outlets) != 2 {
		t.Fatalf("inline publish: %+v", eval)
	}
	typed, err := texturewrite.ConvertV1(base, entities)
	if err != nil {
		t.Fatal(err)
	}
	ref := texturedoc.Ref{SourceEntityID: "se-c"}
	typed.Doc.Content = append(typed.Doc.Content, texturedoc.BlockV2{Transclusion: &texturedoc.Transclusion{Type: texturedoc.BlockTransclusion, ID: "prior-block", Ref: ref, Quote: quote, DerivedFrom: []texturedoc.Ref{ref}}})
	if err := texturedoc.ValidateV2(typed, entities); err != nil {
		t.Fatal(err)
	}
	rev.BodyDoc, err = json.Marshal(typed)
	if err != nil {
		t.Fatal(err)
	}
	if held := qualityHold(texturedoc.TextBlocks(rev.BodyDoc), 1, false); held != "" {
		t.Fatal(held)
	}
	// Typed choir.texture_doc.v2 with BlockTransclusion and two independent
	// external sources must pass evaluateStoryPublish cleanly without hold.
	if eval := rt.evaluateStoryPublish(ctx, "owner", doc, rev); eval.Held != "" || len(eval.Outlets) != 2 {
		t.Fatalf("typed v2 transclusion publish held or wrong outlets: %+v", eval)
	}
	cited, err := types.ValidateTextureCitedRefs("cited_stories", []string{route})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	wm := rt.store.WorldMachine("owner", doc.ComputerID)
	for _, id := range []string{"prior", "new"} {
		tags := []string{"document:write", "doc:" + id}
		if id == "prior" {
			tags = append(tags, "slug:"+slug, "version:v2")
		}
		err := wm.Call(ctx, worldmachine.Event{Envelope: worldmachine.EventEnvelope{
			ID: wmTextureRevEventID("rev-" + id), AuthorEntityID: wmStoryDeskEntityID(id),
			Stroke: worldmachine.StrokeOutcome, Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline, CreatedAt: now, JoinedEntities: []string{"doc:" + id, "ent:harbor"}, TopicTags: tags,
		}, Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{Probability: 1, TargetKind: "texture_revision", Summary: id}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	rt.emitTextureRevisionCitations(ctx, wm, "owner", doc.ComputerID, "new", wmTextureRevEventID("rev-new"), wmStoryDeskEntityID("new"), &rev, nil, cited, nil, now)
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, edge := range snap.Citations {
		if edge.Kind == worldmachine.CiteTranscludes && edge.FromEventID == wmTextureRevEventID("rev-new") && edge.ToEventID == wmTextureRevEventID("rev-prior") {
			return
		}
	}
	t.Fatal("missing CiteTranscludes from explicit versioned cited_stories")
}

// A production router opening carries a generic objective and the capture
// label floor. Search the public evidence headline, never that instruction.
func TestRelatedStoriesRouterOpening(t *testing.T) {
	ctx := context.Background()
	f := newPublishAutoFixture(t, "related-router", 62879)
	const headline = "Harbor reopens after the storm"
	const capture = `{"source_id":"rss:port","labels":[],"title":"Harbor reopens after the storm","url":"https://port.example/h","blocks":[{"kind":"paragraph","text":"Ships returned today."}]}`
	f.rt.researchDeps = &researchtools.Dependencies{Captures: &storedCaptures{raw: map[string]string{"port": capture, "wire": capture}}}
	view := eventShadowView{EventID: "ev-related", Headline: headline, OpenedBy: "port", Members: []store.EventMembership{
		{CaptureID: "port", Title: headline, URL: "https://port.example/h", Outlet: "port.example", Origin: "port.example", SourceID: "rss:port"},
		{CaptureID: "wire", Title: headline, URL: "https://wire.example/h", Outlet: "wire.example", Origin: "wire.example", SourceID: "rss:wire"},
	}}
	id, opened, err := f.rt.openStoryFromRouter(ctx, f.owner, f.computer, view, captureRouteDecision{DecisionID: "d-related"}, nil)
	if err != nil || !opened {
		t.Fatalf("router opening: %v %v", opened, err)
	}
	doc, err := f.rt.store.GetLifecycleDocument(ctx, f.owner, f.computer, id)
	if err != nil {
		t.Fatal(err)
	}
	var searches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/platform/captures/port", "/internal/platform/captures/wire":
			w.Write([]byte(capture))
		case "/internal/platform/published/search":
			searches.Add(1)
			if !strings.HasPrefix(r.URL.Query().Get("q"), headline) {
				t.Errorf("search query %q", r.URL.Query().Get("q"))
			}
			w.Write([]byte(`{"pieces":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	f.rt.researchDeps = &researchtools.Dependencies{Captures: researchtools.NewCorpusdCaptureSink(srv.URL)}
	f.rt.buildTextureFrame(ctx, &types.RunRecord{RunID: "router-frame", OwnerID: f.owner, ComputerID: f.computer, Labels: captureReadLabels.Strings()}, textureFrameBase{doc: doc})
	if searches.Load() != 1 {
		t.Fatalf("searches=%d", searches.Load())
	}
}
