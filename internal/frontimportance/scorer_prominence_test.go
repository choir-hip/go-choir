package frontimportance

// Multi-horizon prominence in scores.json and frontrank. Failure list:
//
//  P1 The host front-importance scorer drops `prominence` from the front row
//     (or from a kept row), rewrites scores.json without it, so frontrank
//     still falls back to recency.
//  P2 An out-of-range prominence is written to scores.json.
//  P3 frontrank ignores the prominence written to scores.json.

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/frontrank"
)

func pfloat(v float64) *float64 { return &v }

func TestScorerWritesProminenceAndFrontRankReadsIt(t *testing.T) { // P1 P3
	dir := t.TempDir()
	path := filepath.Join(dir, "scores.json")
	prev := scoresFile{Version: 1, Scores: map[string]scoreRow{
		"pub-kept": fullRow(1, false),
	}}
	if err := writeScores(path, prev); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	stories := []frontStory{
		{PublicationID: "pub-high", Title: "High", LatestRevision: 1, Prominence: pfloat(0.9)},
		{PublicationID: "pub-low", Title: "Low", LatestRevision: 1, Prominence: pfloat(0.2)},
		{PublicationID: "pub-kept", Title: "Kept", LatestRevision: 1, Prominence: pfloat(0.75)},
	}
	jev := &fakeJev{}
	srv := frontServer(t, http.StatusOK, stories)
	stats, err := run(context.Background(), testConfig(srv.URL, path), srv.Client(), jev, func() time.Time { return now })
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if stats.Scored != 2 || stats.Kept != 1 {
		t.Fatalf("stats = %+v, want 2 scored and 1 kept", stats)
	}
	got := readScores(path)
	for id, want := range map[string]float64{"pub-high": 0.9, "pub-low": 0.2, "pub-kept": 0.75} {
		row, ok := got.Scores[id]
		if !ok || row.Prominence == nil || *row.Prominence != want {
			t.Fatalf("scores[%s] = %+v, want prominence %.2f", id, row, want)
		}
	}
	// The kept story's prominence was refreshed without asking Jev for it.
	for _, title := range jev.calls {
		if title == "Kept" {
			t.Fatal("kept full row was rescored for an unchanged revision")
		}
	}
	// frontrank reads the normalized prominence and ranks by it rather than
	// falling back to recency.
	rows := []frontrank.Row{
		{PublicationID: "pub-low", Title: "Low", UpdatedAt: now.Add(-time.Minute).Format(time.RFC3339), VersionCount: 1, Prominence: got.Scores["pub-low"].Prominence},
		{PublicationID: "pub-high", Title: "High", UpdatedAt: now.Add(-time.Hour).Format(time.RFC3339), VersionCount: 1, Prominence: got.Scores["pub-high"].Prominence},
	}
	scored := frontrank.RankScored(rows)
	if !scored[0].ByProminence || scored[0].Row.PublicationID != "pub-high" {
		t.Fatalf("frontrank scored = %+v, want prominence rank with pub-high first", scored)
	}
}

func TestApplyStoryProminenceDropsInvalidValues(t *testing.T) { // P2
	row := applyStoryProminence(scoreRow{Prominence: pfloat(0.4)}, frontStory{Prominence: pfloat(1.5)})
	if row.Prominence == nil || *row.Prominence != 0.4 {
		t.Fatalf("invalid new prominence replaced the existing score: %+v", row)
	}
	row = applyStoryProminence(scoreRow{Prominence: pfloat(-1)}, frontStory{})
	if row.Prominence != nil {
		t.Fatalf("invalid existing prominence survived: %+v", row)
	}
}
