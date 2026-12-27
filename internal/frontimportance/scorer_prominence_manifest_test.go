package frontimportance

// Prominence scorer correction failure list:
//
//	PM1 The scorer's front request does not opt into current manifest values,
//	    so its input can still be the scores-file overlay it wrote earlier.
//	PM2 A same-revision cache row whose cached prominence differs from an
//	    explicit manifest value is not repaired when the classifier asks no
//	    questions, or the skip path asks Jev again.
//	PM3 An explicit prominence of 0 is treated as absent, or an absent value
//	    clears a previously valid score.
//	PM4 scores.json writes 0 the same way as an omitted prominence.
//
// Existing absence policy, kept and documented by these tests: an absent (nil)
// incoming prominence preserves an existing valid score on a row that is kept,
// deferred or failed; a fresh row with absent incoming has no score; an invalid
// incoming value preserves an existing valid score; an invalid existing score
// is dropped when no valid incoming value replaces it.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const scorerManifestHeader = "X-Choir-Front-Manifest-Only"

func TestScorerRequestsManifestOnlyFrontInput(t *testing.T) { // PM1
	seen := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Caller") != "true" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		seen <- r.Header.Get(scorerManifestHeader)
		_ = json.NewEncoder(w).Encode(map[string]any{"stories": []frontStory{
			{PublicationID: "pub-a", Title: "A", LatestRevision: 1, Prominence: pfloat(0.3)},
		}})
	}))
	t.Cleanup(srv.Close)
	path := filepath.Join(t.TempDir(), "scores.json")
	if _, err := run(context.Background(), testConfig(srv.URL, path), srv.Client(), &fakeJev{}, time.Now); err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := <-seen; got != "1" {
		t.Fatalf("%s = %q, want 1 so the scorer reads current manifest values, not the scores overlay", scorerManifestHeader, got)
	}
}

func TestScorerRepairsSameRevisionProminenceOnClassifierSkip(t *testing.T) { // PM2 PM3
	for _, tc := range []struct {
		name string
		want float64
	}{
		{"nonzero", 0.3},
		{"explicit-zero", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "scores.json")
			old := fullRow(2, false)
			old.Prominence = pfloat(0.8)
			if err := writeScores(path, scoresFile{Version: 1, Scores: map[string]scoreRow{"pub-a": old}}); err != nil {
				t.Fatal(err)
			}
			jev := &fakeJev{}
			srv := frontServer(t, http.StatusOK, []frontStory{
				{PublicationID: "pub-a", Title: "A", LatestRevision: 2, Prominence: pfloat(tc.want)},
			})
			stats, err := run(context.Background(), testConfig(srv.URL, path), srv.Client(), jev, time.Now)
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if len(jev.calls) != 0 || stats.Kept != 1 || stats.Scored != 0 {
				t.Fatalf("classifier skip calls=%v stats=%+v, want no Jev call and one kept row", jev.calls, stats)
			}
			row := readScores(path).Scores["pub-a"]
			if row.Revision != 2 || row.Prominence == nil || *row.Prominence != tc.want {
				t.Fatalf("row = %+v, want revision 2 prominence %g repaired on skip", row, tc.want)
			}
		})
	}
}

func TestScorerPreservesExistingProminenceWhenManifestAbsent(t *testing.T) { // PM3 existing absence policy
	path := filepath.Join(t.TempDir(), "scores.json")
	old := fullRow(2, false)
	old.Prominence = pfloat(0.8)
	if err := writeScores(path, scoresFile{Version: 1, Scores: map[string]scoreRow{"pub-a": old}}); err != nil {
		t.Fatal(err)
	}
	jev := &fakeJev{}
	srv := frontServer(t, http.StatusOK, []frontStory{
		{PublicationID: "pub-a", Title: "A", LatestRevision: 2},
	})
	stats, err := run(context.Background(), testConfig(srv.URL, path), srv.Client(), jev, time.Now)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(jev.calls) != 0 || stats.Kept != 1 {
		t.Fatalf("calls=%v stats=%+v, want cached row kept without Jev", jev.calls, stats)
	}
	row := readScores(path).Scores["pub-a"]
	if row.Prominence == nil || *row.Prominence != 0.8 {
		t.Fatalf("row = %+v, want existing valid 0.8 preserved for an absent manifest value", row)
	}
}

func TestApplyStoryProminenceExplicitZeroAndAbsent(t *testing.T) { // PM3 PM4
	row := applyStoryProminence(scoreRow{Revision: 2, Prominence: pfloat(0.8)}, frontStory{Prominence: pfloat(0)})
	if row.Prominence == nil || *row.Prominence != 0 {
		t.Fatalf("explicit 0 = %v, want a present 0 score", row.Prominence)
	}
	row = applyStoryProminence(scoreRow{Revision: 2, Prominence: pfloat(0.8)}, frontStory{})
	if row.Prominence == nil || *row.Prominence != 0.8 {
		t.Fatalf("absent incoming = %+v, want existing valid 0.8 preserved", row)
	}
	row = applyStoryProminence(scoreRow{Revision: 2}, frontStory{})
	if row.Prominence != nil {
		t.Fatalf("fresh row with absent incoming = %+v, want no prominence", row)
	}
	zero, err := json.Marshal(scoreRow{Revision: 2, Prominence: pfloat(0)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(zero), `"prominence":0`) {
		t.Fatalf("scores row for explicit 0 = %s, want prominence present as 0", zero)
	}
	absent, err := json.Marshal(scoreRow{Revision: 2})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(absent), `"prominence"`) {
		t.Fatalf("scores row for absent prominence = %s, want the field omitted", absent)
	}
}
