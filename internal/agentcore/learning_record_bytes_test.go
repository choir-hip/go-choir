package agentcore

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// TestLearningRecordBytesPerRoutedCapture measures the serialized
// LearningRecord bytes (forecast + outcome) each Capture Router action writes
// per routed capture, using production-shaped canonical capture ids and a
// fixed timestamp so the byte counts are exact across runs. It prints one
// line per action for the Paper disk-impact estimate; the assertions only
// require that each action produced a forecast and an outcome.
func TestLearningRecordBytesPerRoutedCapture(t *testing.T) {
	ctx := context.Background()
	const owner = "owner-learning-bytes"
	const computer = "autoputer-test"
	fixedAt := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	const fixedCreatedAt = "2026-12-22T00:00:00.000000000Z"
	canonicalCapture := func(key string) string {
		id, err := objectgraph.BuildCanonicalID(objectgraph.WebCaptureObjectKind, owner,
			objectgraph.StableSuffixFromKey("autopaper:capture:https://wire.example/"+key+"#sha256:0000000000000000000000000000000000000000000000000000000000000000"))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	member := func(id, url, outlet, origin string) store.EventMembership {
		return store.EventMembership{
			CaptureID: id, URL: url, Title: "Harbor quake report", Outlet: outlet, Origin: origin,
			SourceID: "rss:wire", CapturedAt: fixedAt, ResolvedAt: fixedAt, P: 0.95,
		}
	}
	newView := func(eventID, headline string, members ...store.EventMembership) eventShadowView {
		origins, publishers := map[string]bool{}, map[string]bool{}
		for _, m := range members {
			pub, origin := eventMembershipCountedOrigin(m)
			if pub != "" {
				publishers[pub] = true
			}
			if origin != "" {
				origins[origin] = true
			}
		}
		return eventShadowView{
			EventID: eventID, Headline: headline, OpenedBy: members[0].CaptureID,
			Origins: origins, Publishers: publishers, Members: members,
			CountedMembers: len(members), LastSeen: fixedAt,
		}
	}
	c1 := canonicalCapture("bbc-1")
	c2 := canonicalCapture("dw-2")
	measure := func(t *testing.T, action string, captures int, setup func(*Runtime)) {
		t.Helper()
		rt, _ := testRuntime(t)
		rt.SetCandidateJudge(&eventJudge{answers: map[string]eventAnswer{}})
		sink := newRouterCaptureSink()
		rt.researchDeps = &researchtools.Dependencies{Captures: sink}
		if setup != nil {
			setup(rt)
		}
		recs, err := rt.LearningRecords(ctx, owner, computer)
		if err != nil {
			t.Fatal(err)
		}
		if len(recs) != 0 {
			t.Fatalf("%s: setup wrote learning records: %+v", action, recs)
		}
		// Route the scenario's event through the production router.
		switch action {
		case captureRoutePark:
			rt.routeTouchedEvents(ctx, owner, computer, []eventShadowView{
				newView("ev-bytes-park", "Harbor quake report", member(c1, "https://www.bbc.co.uk/news/1", "bbc.com", "bbc.com")),
			})
		case captureRouteAttachQuiet:
			seedStoryFeedDisposition(t, rt, owner, computer, c1, "story-bytes-quiet")
			rt.routeTouchedEvents(ctx, owner, computer, []eventShadowView{
				newView("ev-bytes-quiet", "Harbor quake report", member(c1, "https://www.bbc.co.uk/news/1", "bbc.com", "bbc.com")),
			})
		case captureRouteOpen:
			rt.routeTouchedEvents(ctx, owner, computer, []eventShadowView{
				newView("ev-bytes-open", "Harbor quake report",
					member(c1, "https://www.bbc.co.uk/news/1", "bbc.com", "bbc.com"),
					member(c2, "https://www.dw.com/en/2", "dw.com", "dw.com")),
			})
		case captureRouteFeed:
			seedStoryFeedDisposition(t, rt, owner, computer, c1, "story-bytes-feed")
			rt.routeTouchedEvents(ctx, owner, computer, []eventShadowView{
				newView("ev-bytes-feed", "Harbor quake report",
					member(c1, "https://www.bbc.co.uk/news/1", "bbc.com", "bbc.com"),
					member(c2, "https://www.dw.com/en/2", "dw.com", "dw.com")),
			})
		case captureRouteSearch1Source:
			rt.researchDeps.Search = &routerSearchClient{}
			rt.routeTouchedEvents(ctx, owner, computer, []eventShadowView{
				newView("ev-bytes-search", "Harbor quake report", member(c1, "https://www.bbc.co.uk/news/1", "bbc.com", "bbc.com")),
			})
		default:
			t.Fatalf("unknown action %s", action)
		}
		if action == captureRouteSearch1Source {
			waitRouterSearchOutcomeRecorded(t, rt, owner, computer)
			waitPaperPipelineIdle(t, rt)
		}
		recs, err = rt.LearningRecords(ctx, owner, computer)
		if err != nil {
			t.Fatal(err)
		}
		expectedAction := action
		if action == captureRouteOpen || action == captureRouteFeed {
			// K27 Research-first routes corroborated opens and material story
			// deltas through subbeat Research ("investigate") before Texture.
			expectedAction = captureRouteResearch
		}
		var forecastBytes, outcomeBytes int
		for i := range recs {
			rec := recs[i]
			if rec.Action != expectedAction {
				t.Fatalf("%s: unexpected action %s (want %s) record %+v", action, rec.Action, expectedAction, rec)
			}
			// CreatedAt is a wall-clock RFC3339Nano string; pin it to a
			// 30-character timestamp so the measurement is exact and stable.
			rec.CreatedAt = fixedCreatedAt
			raw, err := json.Marshal(rec)
			if err != nil {
				t.Fatal(err)
			}
			switch rec.Stroke {
			case types.LearningStrokeForecast:
				forecastBytes = len(raw)
			case types.LearningStrokeOutcome:
				outcomeBytes = len(raw)
			}
		}
		if forecastBytes == 0 || outcomeBytes == 0 {
			t.Fatalf("%s: missing forecast (%d) or outcome (%d) record: %+v", action, forecastBytes, outcomeBytes, recs)
		}
		total := forecastBytes + outcomeBytes
		perCapture := float64(total) / float64(captures)
		t.Logf("action=%s captures=%d forecast=%dB outcome=%dB total=%dB bytes_per_capture=%.1f",
			action, captures, forecastBytes, outcomeBytes, total, perCapture)
	}
	t.Run(captureRoutePark, func(t *testing.T) { measure(t, captureRoutePark, 1, nil) })
	t.Run(captureRouteAttachQuiet, func(t *testing.T) { measure(t, captureRouteAttachQuiet, 1, nil) })
	t.Run(captureRouteOpen, func(t *testing.T) { measure(t, captureRouteOpen, 2, nil) })
	t.Run(captureRouteFeed, func(t *testing.T) { measure(t, captureRouteFeed, 2, nil) })
	t.Run(captureRouteSearch1Source, func(t *testing.T) { measure(t, captureRouteSearch1Source, 1, nil) })
}
