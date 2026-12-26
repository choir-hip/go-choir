package podcastworker

// Failure list for worker front pagination, written before the implementation:
//
//   PW1. Client.Front(ctx, 250) stops after page 1, fails to follow next_cursor,
//        duplicates an overlapping route across pages, or exceeds limit (250).
//   PW2. Client.Front fails on empty next_cursor (legacy server) or loops
//        indefinitely when the server repeats the same next_cursor.
//   PW3. Matcher.Run passes hardcoded 100 instead of limit (default 2000 or
//        explicit m.Stories) to B.Front, or fails to match a story at index >100.
//   PW4. Repairer.Run passes hardcoded 100 instead of defaultMatchStories (2000)
//        to B.Front.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/podcastmatch"
)

func makeFrontStory(i int, updated time.Time) FrontStory {
	var st FrontStory
	st.Title = fmt.Sprintf("Story %03d", i)
	st.Dek = fmt.Sprintf("Harbor reopening story %03d", i)
	st.UpdatedAt = updated
	st.LatestRevision = 1
	st.Route.Bare = fmt.Sprintf("/pub/texture/story-%03d", i)
	return st
}

func mustNewFrontClient(t *testing.T, baseURL string) *Client {
	t.Helper()
	c, err := NewClient(baseURL, "k")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

func TestClientFrontPaginatesDedupsAndStopsAtLimit(t *testing.T) { // PW1
	now := time.Date(2026, 12, 25, 20, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	var cursors []string
	var limits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/platform/publications/front" {
			http.NotFound(w, r)
			return
		}
		cursor := r.URL.Query().Get("cursor")
		mu.Lock()
		cursors = append(cursors, cursor)
		limits = append(limits, r.URL.Query().Get("limit"))
		mu.Unlock()

		var stories []FrontStory
		next := ""
		switch cursor {
		case "":
			for i := 0; i < 100; i++ {
				stories = append(stories, makeFrontStory(i, now.Add(-time.Duration(i)*time.Minute)))
			}
			next = "cur-1"
		case "cur-1":
			// Overlap story-099 to verify deduplication across pages.
			for i := 99; i < 199; i++ {
				stories = append(stories, makeFrontStory(i, now.Add(-time.Duration(i)*time.Minute)))
			}
			next = "cur-2"
		case "cur-2":
			for i := 199; i < 299; i++ {
				stories = append(stories, makeFrontStory(i, now.Add(-time.Duration(i)*time.Minute)))
			}
			next = "cur-3"
		default:
			t.Fatalf("unexpected cursor %q", cursor)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"stories":     stories,
			"next_cursor": next,
		})
	}))
	defer srv.Close()

	c := mustNewFrontClient(t, srv.URL)
	got, err := c.Front(context.Background(), 250)
	if err != nil {
		t.Fatalf("Client.Front(250): %v", err)
	}
	if len(got) != 250 {
		t.Fatalf("got %d stories, want 250", len(got))
	}
	seen := map[string]bool{}
	for i, st := range got {
		want := fmt.Sprintf("/pub/texture/story-%03d", i)
		if st.Route.Bare != want {
			t.Fatalf("story[%d] route = %s, want %s", i, st.Route.Bare, want)
		}
		if seen[st.Route.Bare] {
			t.Fatalf("duplicate route %s", st.Route.Bare)
		}
		seen[st.Route.Bare] = true
	}
	if len(cursors) != 3 || cursors[0] != "" || cursors[1] != "cur-1" || cursors[2] != "cur-2" {
		t.Fatalf("cursors = %v, want ['', 'cur-1', 'cur-2']", cursors)
	}
	for i, lim := range limits {
		if lim != "100" {
			t.Fatalf("page %d limit = %q, want 100", i, lim)
		}
	}
}

func TestClientFrontEmptyAndStuckCursor(t *testing.T) { // PW2
	now := time.Date(2026, 12, 25, 20, 0, 0, 0, time.UTC)
	t.Run("empty_cursor", func(t *testing.T) {
		calls := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"stories": []FrontStory{makeFrontStory(0, now)},
			})
		}))
		defer srv.Close()
		got, err := mustNewFrontClient(t, srv.URL).Front(context.Background(), 200)
		if err != nil || len(got) != 1 || calls != 1 {
			t.Fatalf("got=%d calls=%d err=%v, want 1, 1, nil", len(got), calls, err)
		}
	})

	t.Run("stuck_cursor", func(t *testing.T) {
		calls := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"stories":     []FrontStory{makeFrontStory(calls, now)},
				"next_cursor": "stuck",
			})
		}))
		defer srv.Close()
		got, err := mustNewFrontClient(t, srv.URL).Front(context.Background(), 400)
		if err != nil {
			t.Fatalf("stuck cursor err=%v", err)
		}
		if calls != 2 || len(got) != 2 {
			t.Fatalf("stuck cursor: calls=%d got=%d, want 2 and 2", calls, len(got))
		}
	})
}

type recordingFrontMatchBackend struct {
	fakeMatchBackend
	limits []int
}

func (b *recordingFrontMatchBackend) Front(_ context.Context, limit int) ([]FrontStory, error) {
	b.mu.Lock()
	b.limits = append(b.limits, limit)
	b.reqs++
	b.mu.Unlock()
	return b.front, nil
}

func TestMatcherRunRequestsLimitAndMatchesPast100(t *testing.T) { // PW3
	now := matchNow
	front := make([]FrontStory, 130)
	for i := 0; i < 130; i++ {
		st := makeFrontStory(i, now.Add(-time.Duration(i+1)*time.Minute))
		st.Title = fmt.Sprintf("Unrelated dispatch %03d", i)
		st.Dek = "Routine weather note."
		front[i] = st
	}
	base := newFakeMatch()
	ferry := base.front[0]
	ferry.Route.Bare = front[115].Route.Bare
	front[115] = ferry
	b := &recordingFrontMatchBackend{
		fakeMatchBackend: fakeMatchBackend{
			front:       front,
			eps:         base.eps,
			transcripts: base.transcripts,
		},
	}
	m := &Matcher{B: b, Params: podcastmatch.DefaultParams, Now: func() time.Time { return now }}
	rep, err := m.Run(context.Background())
	if err != nil {
		t.Fatalf("Matcher.Run: %v", err)
	}
	if len(b.limits) != 1 || b.limits[0] != defaultMatchStories {
		t.Fatalf("Front limits = %v, want [%d]", b.limits, defaultMatchStories)
	}
	if rep.Stories != 130 {
		t.Fatalf("rep.Stories = %d, want 130", rep.Stories)
	}
	if rep.Written == 0 {
		t.Fatalf("expected clip written for story 115, rep=%+v", rep)
	}
	if b.puts[0][0].StoryRoute != front[115].Route.Bare {
		t.Fatalf("wrote clip for %s, want %s", b.puts[0][0].StoryRoute, front[115].Route.Bare)
	}
}

type recordingFrontRepairBackend struct {
	fakeRepair
	limits []int
}

func (f *recordingFrontRepairBackend) Front(_ context.Context, limit int) ([]FrontStory, error) {
	f.limits = append(f.limits, limit)
	return f.front, nil
}

func TestRepairerRunRequestsDefaultMatchStories(t *testing.T) { // PW4
	b := &recordingFrontRepairBackend{}
	r := &Repairer{B: b, Now: func() time.Time { return matchNow }}
	if _, err := r.Run(context.Background()); err != nil {
		t.Fatalf("Repairer.Run: %v", err)
	}
	if len(b.limits) != 1 || b.limits[0] != defaultMatchStories {
		t.Fatalf("Repairer Front limits = %v, want [%d]", b.limits, defaultMatchStories)
	}
}

func TestClientClipsRequestsLimit300And50Routes(t *testing.T) {
	var seenLimit string
	var seenRoutes int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/platform/podcast-clips" {
			http.NotFound(w, r)
			return
		}
		seenLimit = r.URL.Query().Get("limit")
		seenRoutes = len(r.URL.Query()["route"])
		_ = json.NewEncoder(w).Encode(map[string]any{"clips": []any{}})
	}))
	defer srv.Close()

	routes := make([]string, 50)
	for i := range routes {
		routes[i] = fmt.Sprintf("/pub/texture/story-%02d", i)
	}
	if _, err := mustNewFrontClient(t, srv.URL).Clips(context.Background(), routes); err != nil {
		t.Fatalf("Client.Clips: %v", err)
	}
	if seenLimit != "300" || seenRoutes != 50 {
		t.Fatalf("Client.Clips query: limit=%q routes=%d, want '300' and 50", seenLimit, seenRoutes)
	}
}

// Failures: ten pages truncate the front, stale defaults exclude late episodes,
// or old fingerprints keep stories from being matched again.
func TestMultiDayFront(t *testing.T) {
	var cfg ServeConfig
	cfg.defaults()
	if cfg.Since != 336*time.Hour || StoryWindow != 168*time.Hour || episodesAfterStory != StoryWindow || episodesBeforeStory != 48*time.Hour || defaultMatchStories != 2000 || matcherAlgoVersion != "full-segment-v6" {
		t.Error("multi-day defaults out of sync")
	}
	now := time.Now()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var start int
		if c := r.URL.Query().Get("cursor"); c != "" {
			if _, err := fmt.Sscan(c, &start); err != nil {
				http.Error(w, "cursor", 400)
				return
			}
		}
		var stories []FrontStory
		for i := start; i < start+100; i++ {
			stories = append(stories, makeFrontStory(i, now))
		}
		json.NewEncoder(w).Encode(map[string]any{"stories": stories, "next_cursor": fmt.Sprint(start + 100)})
	}))
	defer srv.Close()
	got, err := mustNewFrontClient(t, srv.URL).Front(context.Background(), 2000)
	if err != nil || len(got) != 2000 || got[1999].Route.Bare != "/pub/texture/story-1999" {
		t.Fatalf("front got %d, want through story 1999, err=%v", len(got), err)
	}
}
