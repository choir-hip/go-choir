package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/search"
	"github.com/yusefmosiah/go-choir/internal/store"
)

// Failure list, written before the code:
//  1. a result about another event, ranked first, is read and ends the search
//  2. no result reports the event, and a page is read all the same
//  3. a reprint of the event's own report is taken for a second outlet
//  4. each result costs a call of its own
//  5. an outlet the event already has is judged or read
//  6. Jev fails or answers nothing, and the search is lost
//  7. a weak "same" is read

type pickAnswer struct {
	choice  string
	p       float64
	noProbs bool
}

// pickJudge answers the results by title, and counts its calls.
type pickJudge struct {
	answers map[string]pickAnswer
	err     error
	calls   []map[string]any
}

func (j *pickJudge) Judge(_ context.Context, stateRaw json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	var state map[string]any
	if err := json.Unmarshal(stateRaw, &state); err != nil {
		return nil, err
	}
	j.calls = append(j.calls, state)
	if j.err != nil {
		return nil, j.err
	}
	results, _ := state["results"].(map[string]any)
	answers := map[string]any{}
	for name := range questions {
		entry, _ := results[name].(map[string]any)
		title, _ := entry["title"].(string)
		if a, ok := j.answers[title]; ok {
			entry := map[string]any{"choice": a.choice}
			if !a.noProbs {
				entry["probabilities"] = map[string]float64{a.choice: a.p}
			}
			answers[name] = entry
		}
	}
	return json.Marshal(map[string]any{"model": "fake", "answers": answers})
}

func TestCorroborationReadsTheResultThatReportsTheEvent(t *testing.T) {
	results := []search.Result{
		{Title: "Own page", URL: "https://www.bbc.co.uk/news/quake"},
		{Title: "Other story", URL: "https://www.cnn.com/other"},
		{Title: "Reprint", URL: "https://dnyuz.com/reprint"},
		{Title: "Weak match", URL: "https://www.reuters.com/weak"},
		{Title: "Same event", URL: "https://www.lemonde.fr/seisme"},
	}
	other := pickAnswer{choice: corroborationPickOther, p: 0.9}
	for _, tc := range []struct {
		name     string
		judge    *pickJudge
		wantRead string // host of the one page read, "" for none
	}{
		{"the matching result is read, not the first", &pickJudge{answers: map[string]pickAnswer{
			"Other story": other, "Reprint": {choice: corroborationPickCopy, p: 0.8}, "Weak match": {choice: corroborationPickSame, p: 0.4}, "Same event": {choice: corroborationPickSame, p: 0.9},
		}}, "www.lemonde.fr"},
		{"nothing is read when nothing matches", &pickJudge{answers: map[string]pickAnswer{
			"Other story": other, "Reprint": {choice: corroborationPickCopy, p: 0.8}, "Weak match": {choice: corroborationPickSame, p: 0.4}, "Same event": other,
		}}, ""},
		{"a failed call leaves the search's order", &pickJudge{err: errors.New("no decision model")}, "www.cnn.com"},
		{"an empty answer leaves the search's order", &pickJudge{}, "www.cnn.com"},
		{"same without probabilities falls back to search order", &pickJudge{answers: map[string]pickAnswer{
			"Other story": {choice: corroborationPickSame, noProbs: true},
		}}, "www.cnn.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
			t.Cleanup(rt.stopEventLayer)
			rt.candidateJudge = tc.judge
			var read []string
			page := routerPageHTTP("A page", "The ground shook for a minute, and the mayor said that no one was hurt.")
			rt.researchDeps = &researchtools.Dependencies{
				Search:   &routerSearchClient{results: results},
				Captures: corpusdCaptureSink{newRouterCaptureSink()},
				HTTP: &http.Client{Transport: routerRoundTrip(func(req *http.Request) (*http.Response, error) {
					if !strings.HasSuffix(req.URL.Path, "robots.txt") {
						read = append(read, req.URL.Host)
					}
					return page.Transport.RoundTrip(req)
				})},
			}
			_, origins, _, captured, err := rt.dispatchCorroborationSearch(context.Background(), owner, computer, "search:pick", "Quake",
				corroborationSubject{Headline: "Quake", Outlets: []string{"bbc.com"}}, map[string]bool{"bbc.com": true}, map[string]bool{"bbc.com": true})
			if err != nil {
				t.Fatal(err)
			}
			want := 1
			if tc.wantRead == "" {
				want = 0
			}
			if len(read) != want || len(captured) != want || len(origins) != want || (want == 1 && read[0] != tc.wantRead) {
				t.Fatalf("read %v, captured %d, origins %v; want %q", read, len(captured), origins, tc.wantRead)
			}
			if len(tc.judge.calls) != 1 {
				t.Fatalf("%d calls for one search; want 1", len(tc.judge.calls))
			}
			if offered := tc.judge.calls[0]["results"].(map[string]any); len(offered) != 4 {
				t.Fatalf("offered %d results; want the 4 from other outlets", len(offered))
			}
		})
	}
}

func TestCorroborationFallsBackToNextSameResultWhenBestFetchFails(t *testing.T) {
	results := []search.Result{
		{Title: "Best match", URL: "https://www.reuters.com/blocked"},
		{Title: "Second match", URL: "https://www.lemonde.fr/seisme"},
		{Title: "Other story", URL: "https://www.cnn.com/other"},
	}
	judge := &pickJudge{answers: map[string]pickAnswer{
		"Best match":   {choice: corroborationPickSame, p: 0.95},
		"Second match": {choice: corroborationPickSame, p: 0.72},
		"Other story":  {choice: corroborationPickOther, p: 0.90},
	}}
	rt, owner, computer := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	t.Cleanup(rt.stopEventLayer)
	rt.candidateJudge = judge
	var read []string
	page := routerPageHTTP("A page", "The ground shook for a minute, and the mayor said that no one was hurt.")
	rt.researchDeps = &researchtools.Dependencies{
		Search:   &routerSearchClient{results: results},
		Captures: corpusdCaptureSink{newRouterCaptureSink()},
		HTTP: &http.Client{Transport: routerRoundTrip(func(req *http.Request) (*http.Response, error) {
			if !strings.HasSuffix(req.URL.Path, "robots.txt") {
				read = append(read, req.URL.Host)
				if req.URL.Host == "www.reuters.com" {
					return nil, errors.New("403 forbidden")
				}
			}
			return page.Transport.RoundTrip(req)
		})},
	}
	_, origins, _, captured, err := rt.dispatchCorroborationSearch(context.Background(), owner, computer, "search:fallback", "Quake",
		corroborationSubject{Headline: "Quake", Outlets: []string{"bbc.com"}}, map[string]bool{"bbc.com": true}, map[string]bool{"bbc.com": true})
	if err != nil {
		t.Fatal(err)
	}
	if len(read) != 2 || read[0] != "www.reuters.com" || read[1] != "www.lemonde.fr" {
		t.Fatalf("read order = %v; want [www.reuters.com www.lemonde.fr]", read)
	}
	if len(captured) != 1 || len(origins) != 1 || !origins["lemonde.fr"] {
		t.Fatalf("captured=%d origins=%v; want 1 capture from lemonde.fr", len(captured), origins)
	}
}

func TestCorroborationSubjectOfExcludesPrivateMembers(t *testing.T) {
	rt, _, _ := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	t.Cleanup(rt.stopEventLayer)
	metaCache := map[string]routerCaptureMeta{
		"cap-priv": {CaptureID: "cap-priv", URL: "https://private.example/secret", Lead: "secret note", Verified: true, Public: false},
		"cap-pub":  {CaptureID: "cap-pub", URL: "https://www.bbc.co.uk/news/quake", Lead: "Public lead text.", Verified: true, Public: true},
	}
	view := eventShadowView{
		Members: []store.EventMembership{
			{CaptureID: "cap-priv"},
			{CaptureID: "cap-pub"},
		},
	}
	subj := rt.corroborationSubjectOf(context.Background(), view, "Quake", metaCache)
	if subj.Lead != "Public lead text." {
		t.Fatalf("lead = %q; want only public lead", subj.Lead)
	}
	if len(subj.Outlets) != 1 || subj.Outlets[0] != "bbc.com" {
		t.Fatalf("outlets = %v; want [bbc.com]", subj.Outlets)
	}
}

func TestCorroborationPickSkippedWhenSearchDeadlineIsTight(t *testing.T) {
	rt, _, _ := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{}})
	t.Cleanup(rt.stopEventLayer)
	judge := &pickJudge{answers: map[string]pickAnswer{"Other": {choice: corroborationPickOther, p: 0.9}}}
	rt.candidateJudge = judge
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	in := []researchtools.SearchLeadHit{{Title: "Other", URL: "https://www.cnn.com/other"}}
	got := rt.pickCorroborationResults(ctx, corroborationSubject{Headline: "Quake"}, "search:tight", in)
	if len(judge.calls) != 0 {
		t.Fatalf("called Jev %d times with only 2s left; want 0", len(judge.calls))
	}
	if len(got) != 1 || got[0].URL != in[0].URL {
		t.Fatalf("got %+v; want original results", got)
	}
}
