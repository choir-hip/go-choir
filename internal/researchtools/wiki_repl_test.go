package researchtools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/toolregistry"
)

// rewriteTransport sends every request to one test server, so a query for
// https://en.wikipedia.org never leaves the machine.
type rewriteTransport struct{ target *url.URL }

func (rt rewriteTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c := r.Clone(r.Context())
	c.URL.Scheme, c.URL.Host = rt.target.Scheme, rt.target.Host
	c.Header.Set("X-Original-Host", r.URL.Host)
	return http.DefaultTransport.RoundTrip(c)
}

func resetWikiPacer() {
	wikiPacer.Lock()
	wikiPacer.until, wikiPacer.backoff = time.Time{}, 0
	wikiPacer.Unlock()
}

func wikiDeps(t *testing.T, h http.HandlerFunc) Dependencies {
	t.Helper()
	resetWikiPacer()
	t.Cleanup(resetWikiPacer)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	return Dependencies{HTTP: &http.Client{Transport: rewriteTransport{u}}}
}

func callWiki(t *testing.T, deps Dependencies, site string, params map[string]any) (string, error) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"site": site, "params": params})
	return deps.egressToolTable()["wiki_query"](context.Background(), raw)
}

func TestWikiQueryURLAdmitsOnlyReadOnlyActionsOnWikimediaSites(t *testing.T) {
	for _, tc := range []struct {
		site   string
		params map[string]any
		want   string // a substring of the URL, or "" for a refusal
	}{
		{"wikipedia", map[string]any{"action": "query", "titles": "Ada Lovelace"}, "https://en.wikipedia.org/w/api.php?"},
		{"commons", map[string]any{"action": "query", "list": "search", "srsearch": "harbor"}, "https://commons.wikimedia.org/w/api.php?"},
		{"wikidata", map[string]any{"action": "wbgetentities", "ids": []any{"Q42", "Q1"}}, "ids=Q42%7CQ1"},
		{"de.wikipedia", map[string]any{"action": "parse", "page": "Berlin"}, "https://de.wikipedia.org/w/api.php?"},
		{"fr.wikipedia.org", map[string]any{"action": "opensearch", "search": "Paris"}, "action=opensearch"},
		{"wikipedia", map[string]any{"action": "query", "exintro": true, "explaintext": false}, "exintro="},
		// refusals
		{"wikipedia", map[string]any{"action": "edit", "title": "X", "text": "y"}, ""},
		{"wikipedia", map[string]any{"action": "login"}, ""},
		{"wikidata", map[string]any{"action": "wbeditentity"}, ""},
		{"wikipedia", map[string]any{"titles": "no action"}, ""},
		{"wikipedia", map[string]any{"action": "wbgetentities", "ids": "Q1"}, ""},
		{"example.com", map[string]any{"action": "query"}, ""},
		{"evil.wikipedia.org.example.com", map[string]any{"action": "query"}, ""},
		{"wikipedia.org@evil.example", map[string]any{"action": "query"}, ""},
		{"wikipedia", map[string]any{"action": "query", "a b": "x"}, ""},
		{"wikipedia", map[string]any{"action": "query", "x": map[string]any{"nested": 1}}, ""},
		{"wikipedia", map[string]any{"action": "query", "x": strings.Repeat("a", wikiQueryMaxValue+1)}, ""},
	} {
		got, err := wikiQueryURL(tc.site, tc.params)
		if tc.want == "" {
			if err == nil {
				t.Errorf("%s %v was admitted: %s", tc.site, tc.params, got)
			}
			continue
		}
		if err != nil || !strings.Contains(got, tc.want) {
			t.Errorf("%s %v: %q, %v (want %q)", tc.site, tc.params, got, err, tc.want)
		}
		if err == nil && (!strings.Contains(got, "format=json") || strings.Contains(got, "explaintext=")) {
			t.Errorf("%s: format not forced or a false flag sent: %s", tc.site, got)
		}
	}
	// A cell cannot pick the output format.
	got, err := wikiQueryURL("wikipedia", map[string]any{"action": "query", "format": "php", "formatversion": 1})
	if err != nil || strings.Contains(got, "format=php") || !strings.Contains(got, "format=json") || !strings.Contains(got, "formatversion=2") {
		t.Errorf("format override: %q, %v", got, err)
	}
}

func TestWikiQueryReadsJSONAndBoundsTheAnswer(t *testing.T) {
	var big atomic.Bool
	deps := wikiDeps(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" || !strings.Contains(r.Header.Get("User-Agent"), "Choir") {
			t.Errorf("user agent = %q", r.Header.Get("User-Agent"))
		}
		if r.Header.Get("X-Original-Host") != "en.wikipedia.org" || r.URL.Query().Get("action") != "query" {
			t.Errorf("request: host %q query %v", r.Header.Get("X-Original-Host"), r.URL.Query())
		}
		if big.Load() {
			_, _ = w.Write([]byte(`{"x":"` + strings.Repeat("a", wikiQueryMaxBytes) + `"}`))
			return
		}
		_, _ = w.Write([]byte(`{"query":{"pages":[{"title":"Ada Lovelace"}]}}`))
	})
	out, err := callWiki(t, deps, "wikipedia", map[string]any{"action": "query", "titles": "Ada Lovelace"})
	if err != nil || !strings.Contains(out, "Ada Lovelace") {
		t.Fatalf("answer: %q, %v", out, err)
	}
	big.Store(true)
	if _, err := callWiki(t, deps, "wikipedia", map[string]any{"action": "query", "titles": "X"}); err == nil || !strings.Contains(err.Error(), "narrow") {
		t.Fatalf("an answer over the bound was read: %v", err)
	}
}

func TestWikiQueryBacksOffAfterProviderRefusalWithoutAQuota(t *testing.T) {
	var calls atomic.Int32
	var refuse atomic.Bool
	refuse.Store(true)
	deps := wikiDeps(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if refuse.Load() {
			w.Header().Set("Retry-After", "90")
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	_, err := callWiki(t, deps, "wikipedia", map[string]any{"action": "query", "titles": "A"})
	if err == nil || !strings.Contains(err.Error(), "wait") || calls.Load() != 1 {
		t.Fatalf("first: %v, calls %d", err, calls.Load())
	}
	// Backed off: no request is made.
	if _, err := callWiki(t, deps, "wikipedia", map[string]any{"action": "query", "titles": "B"}); err == nil || calls.Load() != 1 {
		t.Fatalf("during backoff: %v, calls %d", err, calls.Load())
	}
	// Past the wait, calls go through, and many of them: there is no quota.
	resetWikiPacer()
	refuse.Store(false)
	for i := 0; i < 30; i++ {
		if _, err := callWiki(t, deps, "wikipedia", map[string]any{"action": "query", "titles": "C"}); err != nil {
			t.Fatalf("call %d after the wait: %v", i, err)
		}
	}
}

func TestWikiQueryRedirectOffWikimediaIsNotFollowed(t *testing.T) {
	deps := wikiDeps(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example/steal", http.StatusFound)
	})
	if out, err := callWiki(t, deps, "wikipedia", map[string]any{"action": "query", "titles": "A"}); err == nil {
		t.Fatalf("a redirect off Wikimedia was followed: %q", out)
	}
}

type fakeEntitySink struct {
	CaptureSink
	got map[string]any
}

func (f *fakeEntitySink) EntityVisualCall(_ context.Context, body any) (json.RawMessage, error) {
	f.got = body.(map[string]any)
	return json.RawMessage(`{"entity":"x","status":"ready"}`), nil
}

func TestEntityVisualToolScopesToTheRunsOwnerAndComputer(t *testing.T) {
	sink := &fakeEntitySink{}
	deps := Dependencies{Captures: sink}
	fn := deps.egressToolTable()["entity_visual"]
	if fn == nil {
		t.Fatal("entity_visual is not in the egress table")
	}
	ctx := toolregistry.WithExecutionContext(context.Background(), toolregistry.ExecutionContext{OwnerID: "o1", ComputerID: "c1"})
	if _, err := fn(ctx, json.RawMessage(`{"entity":"wd:Q42","owner_id":"someone-else"}`)); err != nil {
		t.Fatal(err)
	}
	if sink.got["owner_id"] != "o1" || sink.got["computer_id"] != "c1" || sink.got["entity"] != "wd:Q42" {
		t.Fatalf("request: %v", sink.got)
	}
	if _, err := fn(context.Background(), json.RawMessage(`{"entity":"wd:Q42"}`)); err == nil {
		t.Fatal("a call with no run named an owner")
	}
	if _, err := fn(ctx, json.RawMessage(`{"entity":"  "}`)); err == nil {
		t.Fatal("an empty entity was accepted")
	}
	bare := &Dependencies{}
	if _, err := bare.egressToolTable()["entity_visual"](ctx, json.RawMessage(`{"entity":"x"}`)); err == nil {
		t.Fatal("no capture store should refuse")
	}
}
