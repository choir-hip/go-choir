package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

type podcastDigestSink struct {
	digestSink
	near func(context.Context, string, any) (json.RawMessage, error)
}

func (s podcastDigestSink) CorpusCall(ctx context.Context, route string, body any) (json.RawMessage, error) {
	return s.near(ctx, route, body)
}

func TestResearchDigestPodcastSources(t *testing.T) {
	rt, _, owner, computer, doc, sink := digestFixture(t)
	calls := 0
	rt.researchDeps.Captures = podcastDigestSink{sink, func(ctx context.Context, route string, body any) (json.RawMessage, error) {
		calls++
		deadline, ok := ctx.Deadline()
		b, _ := json.Marshal(body)
		var q map[string]any
		if err := json.Unmarshal(b, &q); err != nil || route != "near" || q["owner_id"] != owner || q["computer_id"] != computer || q["capture_id"] != "c3" || q["text"] != nil || !ok || time.Until(deadline) > researchBriefDeadline {
			t.Fatalf("request %s %s deadline %v", route, b, deadline)
		}
		var rows []yaegikernel.NearPodcastPassage
		for i, show := range []string{"Harbor", " harbor ", "Other", "Port", "Quay", "Dock", "Pier", "Crew", "Overflow"} {
			id := fmt.Sprintf("ep-%d", i)
			if i == 2 {
				id = "ep-0"
			}
			rows = append(rows, yaegikernel.NearPodcastPassage{EpisodeID: id, Show: show, EpisodeTitle: fmt.Sprintf("Talk %d", i), Published: "2026-12-24", StartSec: 1.5, EndSec: 25, Quote: "Witness " + strings.Repeat("界", digestPassageRunes) + "CUT", URL: "podcast:ep:" + id + "#t=1500-25000"})
		}
		return json.Marshal(yaegikernel.CorpusNear{PodcastPassages: rows})
	}}
	d := buildDigest(t, rt, briefRunRecord(owner, computer, doc, "podcast-sources"))
	if calls != 1 || d.kinds["podcasts"] != 6 || !strings.Contains(d.digestLogFields(), " digest_podcasts=6") || d.tokens > d.budget || len(d.captures) != 3 {
		t.Fatalf("calls=%d %s", calls, d.digestLogFields())
	}
	sec := d.sections[len(d.sections)-1]
	if !slices.Equal(sec.labels, worldReadLabels) || !strings.Contains(d.opening, frameDigestSection(worldReadLabels, sec.text)) || !strings.HasPrefix(sec.head, "[Podcast passages near this story]") {
		t.Fatalf("podcast framing %q %v", sec.head, sec.labels)
	}
	for _, want := range []string{"Harbor", "Talk 0", "2026-12-24", "1.500", "25.000", "Witness", "podcast:ep:ep-0#t=1500-25000", "Talk 7"} {
		if !strings.Contains(sec.text, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, bad := range []string{"Talk 1", "Talk 2", "Overflow", "CUT"} {
		if strings.Contains(sec.text, bad) {
			t.Errorf("included %q", bad)
		}
	}
}

func TestDigestPodcastFailureAndBudget(t *testing.T) {
	rt, _, owner, computer, doc, sink := digestFixture(t)
	for _, failure := range []string{"timeout", "invalid", "unavailable"} {
		rt.researchDeps.Captures = podcastDigestSink{sink, func(context.Context, string, any) (json.RawMessage, error) {
			switch failure {
			case "timeout":
				return nil, context.DeadlineExceeded
			case "invalid":
				return json.RawMessage("{"), nil
			default:
				return json.RawMessage(`{"unavailable":"no vector"}`), nil
			}
		}}
		d := buildDigest(t, rt, briefRunRecord(owner, computer, doc, "podcast-"+failure))
		if d.kinds["story"] != 1 || d.kinds["passages"] != 3 || !slices.Contains(d.degraded, "podcasts") || !strings.Contains(d.digestLogFields(), " digest_podcasts=0") {
			t.Fatalf("%s %s", failure, d.digestLogFields())
		}
	}
	calls := 0
	rt.researchDeps.Captures = podcastDigestSink{sink, func(_ context.Context, route string, body any) (json.RawMessage, error) {
		calls++
		b, _ := json.Marshal(body)
		if route != "near" || !strings.Contains(string(b), `"text":"Dock strike"`) || strings.Contains(string(b), "capture_id") {
			t.Fatalf("title query %s %s", route, b)
		}
		return json.RawMessage(`{"podcast_passages":[{"episode_id":"ep-1","show":"Quay","start_sec":0,"end_sec":10,"url":"podcast:ep:ep-1#t=0-10000","quote":"` + strings.Repeat("界", 700) + `"}]}`), nil
	}}
	d := &researchDigest{kinds: map[string]int{}, budget: 100}
	rt.digestPodcastPassages(context.Background(), owner, computer, nil, &types.CastStory{Title: "Dock strike"}, d)
	if calls != 1 || len(d.sections) != 0 || !slices.Contains(d.degraded, "podcasts_budget") {
		t.Fatalf("calls=%d %s", calls, d.digestLogFields())
	}
}

func TestDigestPodcastPartialAndTitleFallback(t *testing.T) {
	rt, _, owner, computer, _, sink := digestFixture(t)
	const passage = `{"episode_id":"ep-1","show":"Quay","start_sec":0,"end_sec":10,"url":"podcast:ep:ep-1#t=0-10000","quote":"We walked out."}`
	const noVector = `{"unavailable":"that capture or story has no vector to ask with"}`
	for _, tc := range []struct {
		name     string
		answers  []string
		calls    int
		shown    int
		degraded string
	}{
		{"partial with passages", []string{`{"state":"partial","partial":"podcast_passages: the index scan did not finish","podcast_passages":[` + passage + `]}`}, 1, 1, "podcasts_partial"},
		{"partial without passages", []string{`{"state":"partial","partial":"podcast_passages: the featured feeds could not be read"}`}, 1, 0, "podcasts_partial"},
		{"seed without a vector", []string{noVector, `{"podcast_passages":[` + passage + `]}`}, 2, 1, ""},
		{"other unavailable", []string{`{"unavailable":"no embedder is configured"}`}, 1, 0, "podcasts"},
	} {
		var bodies []string
		rt.researchDeps.Captures = podcastDigestSink{sink, func(_ context.Context, _ string, body any) (json.RawMessage, error) {
			b, _ := json.Marshal(body)
			bodies = append(bodies, string(b))
			return json.RawMessage(tc.answers[min(len(bodies), len(tc.answers))-1]), nil
		}}
		d := &researchDigest{kinds: map[string]int{}, budget: researchDigestMaxTokens}
		rt.digestPodcastPassages(context.Background(), owner, computer, []string{"c3"}, &types.CastStory{Title: "Dock strike"}, d)
		if len(bodies) != tc.calls || d.requests != tc.calls || d.kinds["podcasts"] != tc.shown {
			t.Fatalf("%s: calls=%v %s", tc.name, bodies, d.digestLogFields())
		}
		if tc.degraded == "" && len(d.degraded) != 0 || tc.degraded != "" && !slices.Equal(d.degraded, []string{tc.degraded}) {
			t.Fatalf("%s: degraded %v", tc.name, d.degraded)
		}
		for i, b := range bodies {
			if !strings.Contains(b, `"podcast_only":true`) || strings.Contains(b, `"text":`) != (i == 1) || strings.Contains(b, `"capture_id":`) != (i == 0) {
				t.Fatalf("%s: request %d %s", tc.name, i, b)
			}
		}
	}
	found, count := observeEgressOutcome(yaegikernel.ActionCorpusNear, json.RawMessage(`{"podcast_passages":[`+passage+`]}`), nil)
	if !found || count != 1 {
		t.Fatalf("a passage-only near answer counted found=%t count=%d", found, count)
	}
}
