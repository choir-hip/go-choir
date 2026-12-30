package agentcore

import (
	"bytes"
	"context"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// Failure list (written before implementation):
//  1. Omitting prominence_horizons fabricates a synthetic 0.5 default ladder, or an explicit 0.5 declaration is dropped/mislabelled.
//  2. Historical ProminenceValueDefault events leak into StoryProminenceScore / StoryRevisionProminenceScore, or a newer revision without declarations silently inherits an older revision's score.
//  3. The router search_discovered/search_provenance_unknown marks are dropped before the world-machine source.
//  4. Feed polling is not distinguished from a web:read capture, or unknown
//     read provenance becomes independent; false + search_provenance_unknown
//     loses the unknown mark, or search_provenance_known alone invents a mark.
//  5. SweepDueWorldMachineForecasts does not return/log the snapshot aggregate, or logs IDs or raw text.
//  6. The emitted log mixes transition counts into snapshot status totals.

func TestWMProminenceEmissionTagsValueProvenance(t *testing.T) {
	ctx := context.Background()
	rt, _ := testRuntime(t)
	owner, computer := "owner-sweep-prov", "comp-sweep-prov"
	rt.cfg.ComputerID = computer
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	wm := rt.store.WorldMachine(owner, computer)

	// (1a) Omitting ProminenceHorizons must emit zero synthetic default events.
	if err := rt.wmRecordTextureProminence(ctx, wm, worldmachine.NewsroomStoryEntityID("doc-sweep-default"), "doc-sweep-default", "rev-default", []string{"ent:sweep-prov"}, nil, nil, false, "auto default", nil, t0); err != nil {
		t.Fatalf("wmRecordTextureProminence omitted: %v", err)
	}
	// (1b) Explicit writer-declared 0.5 must be recorded and tagged declared.
	if err := rt.wmRecordTextureProminence(ctx, wm, worldmachine.NewsroomStoryEntityID("doc-sweep-declared"), "doc-sweep-declared", "rev-declared", []string{"ent:sweep-prov"}, nil, nil, false, "declared", []types.ProminenceForecastSpec{{HorizonHours: 1, Probability: 0.5, Summary: "declared"}}, t0.Add(time.Minute)); err != nil {
		t.Fatalf("wmRecordTextureProminence declared: %v", err)
	}
	snap, err := wm.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for _, h := range worldmachine.ProminenceHorizonsHours {
		id := worldmachine.ProminenceForecastEventID("doc-sweep-default", "rev-default", h)
		if _, ok := snap.Events[id]; ok {
			t.Fatalf("omitted prominence_horizons fabricated synthetic event %s", id)
		}
	}
	declID := worldmachine.ProminenceForecastEventID("doc-sweep-declared", "rev-declared", 1)
	decl, ok := snap.Events[declID]
	if !ok {
		t.Fatalf("missing declared prominence event %s", declID)
	}
	if got := worldmachine.ProminenceValueProvenance(decl); got != worldmachine.ProminenceValueDeclared {
		t.Fatalf("declared 0.5 provenance = %q, want %q", got, worldmachine.ProminenceValueDeclared)
	}

	// (2a) Historical synthetic default events in the snapshot are excluded from scoring.
	if _, err := worldmachine.RecordStoryProminenceForecasts(ctx, wm, worldmachine.StoryProminenceInput{
		StoryDocID: "doc-historical-default", RevisionKey: "rev-hist-1",
		AuthorEntityID: worldmachine.NewsroomStoryEntityID("doc-historical-default"),
		TopicalEntities: []string{"ent:sweep-prov"}, CreatedAt: t0,
		ValueProvenance: worldmachine.ProminenceValueDefault,
		Items: []worldmachine.ProminenceForecastItem{
			{HorizonHours: 1, Probability: 0.5, Tense: worldmachine.TenseForecast, Summary: "legacy default"},
			{HorizonHours: 24, Probability: 0.5, Tense: worldmachine.TenseForecast, Summary: "legacy default"},
		},
	}); err != nil {
		t.Fatalf("seed historical default: %v", err)
	}
	histSum, err := rt.StoryProminenceScore(ctx, owner, computer, "doc-historical-default", t0.Add(time.Hour))
	if err != nil || histSum.HasProminence {
		t.Fatalf("historical default score = %+v (err=%v), want HasProminence=false", histSum, err)
	}

	// (2b) Revision-exact prominence never inherits an older revision's score.
	rev1Sum, err := rt.StoryRevisionProminenceScore(ctx, owner, computer, "doc-sweep-declared", "rev-declared", t0.Add(time.Hour))
	if err != nil || !rev1Sum.HasProminence {
		t.Fatalf("rev-declared score = %+v (err=%v), want HasProminence=true", rev1Sum, err)
	}
	rev2Sum, err := rt.StoryRevisionProminenceScore(ctx, owner, computer, "doc-sweep-declared", "rev-newer-without-decl", t0.Add(time.Hour))
	if err != nil || rev2Sum.HasProminence {
		t.Fatalf("rev-newer-without-decl inherited score = %+v (err=%v), want HasProminence=false", rev2Sum, err)
	}
}

func TestWMCaptureIngestCarriesSearchProvenanceToSource(t *testing.T) {
	ctx := context.Background()
	rt, _ := testRuntime(t)
	owner, computer := "owner-sweep-meta", "comp-sweep-meta"
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	if err := rt.runWMCaptureIngestBatch(ctx, owner, computer, sourcegraph.ReadSourceID, []sourcegraph.CapturedItem{{
		CaptureID: "cap-sweep-search-known", URL: "https://www.reuters.com/sweep-search-known",
		Title: "Search found a page", Summary: "Search found a page", Metadata: map[string]string{"search_discovered": "true"},
	}}, t0); err != nil {
		t.Fatalf("ingest search known: %v", err)
	}
	if err := rt.runWMCaptureIngestBatch(ctx, owner, computer, sourcegraph.ReadSourceID, []sourcegraph.CapturedItem{{
		CaptureID: "cap-sweep-search-unknown", URL: "https://www.reuters.com/sweep-search-unknown",
		Title: "Search found an uncertain page", Summary: "Search found an uncertain page",
		Metadata: map[string]string{"search_discovered": "true", "search_provenance_unknown": "true"},
	}}, t0); err != nil {
		t.Fatalf("ingest search unknown: %v", err)
	}
	if err := rt.runWMCaptureIngestBatch(ctx, owner, computer, sourcegraph.ReadSourceID, []sourcegraph.CapturedItem{{
		CaptureID: "cap-sweep-search-false-unknown", URL: "https://www.reuters.com/sweep-search-false-unknown",
		Title: "Search false but uncertain", Summary: "Search false but uncertain",
		Metadata: map[string]string{"search_discovered": "false", "search_provenance_unknown": "true"},
	}}, t0); err != nil {
		t.Fatalf("ingest search false unknown: %v", err)
	}
	if err := rt.runWMCaptureIngestBatch(ctx, owner, computer, sourcegraph.ReadSourceID, []sourcegraph.CapturedItem{{
		CaptureID: "cap-sweep-known-only", URL: "https://www.reuters.com/sweep-known-only",
		Title: "Known natural without mark", Summary: "Known natural without mark",
		Metadata: map[string]string{"search_provenance_known": "true"},
	}}, t0); err != nil {
		t.Fatalf("ingest known only: %v", err)
	}
	if err := rt.runWMCaptureIngestBatch(ctx, owner, computer, "rss:reuters", []sourcegraph.CapturedItem{{
		CaptureID: "cap-sweep-feed", URL: "https://www.reuters.com/sweep-feed",
		Title: "Feed page", Summary: "Feed page",
	}}, t0); err != nil {
		t.Fatalf("ingest feed: %v", err)
	}
	if err := rt.runWMCaptureIngestBatch(ctx, owner, computer, sourcegraph.ReadSourceID, []sourcegraph.CapturedItem{{
		CaptureID: "cap-sweep-read-unknown", URL: "https://www.reuters.com/sweep-read-unknown",
		Title: "Read page", Summary: "Read page",
	}}, t0); err != nil {
		t.Fatalf("ingest read unknown: %v", err)
	}

	snap, err := rt.store.WorldMachine(owner, computer).Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	searchKnown, ok := snap.Sources[worldmachine.CaptureSourceID("cap-sweep-search-known")]
	if !ok {
		t.Fatal("missing search-known source")
	}
	if searchKnown.Metadata["search_discovered"] != "true" || searchKnown.Metadata["search_provenance_unknown"] != "" {
		t.Fatalf("search-known metadata = %v, want search_discovered=true without unknown", searchKnown.Metadata)
	}
	searchUnknown, ok := snap.Sources[worldmachine.CaptureSourceID("cap-sweep-search-unknown")]
	if !ok {
		t.Fatal("missing search-unknown source")
	}
	if searchUnknown.Metadata["search_discovered"] != "true" || searchUnknown.Metadata["search_provenance_unknown"] != "true" {
		t.Fatalf("search-unknown metadata = %v, want both marks", searchUnknown.Metadata)
	}
	searchFalseUnknown, ok := snap.Sources[worldmachine.CaptureSourceID("cap-sweep-search-false-unknown")]
	if !ok {
		t.Fatal("missing search-false-unknown source")
	}
	if searchFalseUnknown.Metadata["search_discovered"] != "false" || searchFalseUnknown.Metadata["search_provenance_unknown"] != "true" {
		t.Fatalf("search-false-unknown metadata = %v, want false plus unknown preserved", searchFalseUnknown.Metadata)
	}
	knownOnly, ok := snap.Sources[worldmachine.CaptureSourceID("cap-sweep-known-only")]
	if !ok {
		t.Fatal("missing known-only source")
	}
	if knownOnly.Metadata["search_discovered"] != "" || knownOnly.Metadata["search_provenance_unknown"] != "" {
		t.Fatalf("known-only metadata = %v, want no invented search claim", knownOnly.Metadata)
	}
	feed, ok := snap.Sources[worldmachine.CaptureSourceID("cap-sweep-feed")]
	if !ok {
		t.Fatal("missing feed source")
	}
	if feed.Metadata["search_discovered"] != "" || feed.Metadata["search_provenance_unknown"] != "" {
		t.Fatalf("feed metadata = %v, want no inferred search claim from absent metadata", feed.Metadata)
	}
	readUnknown, ok := snap.Sources[worldmachine.CaptureSourceID("cap-sweep-read-unknown")]
	if !ok {
		t.Fatal("missing read-unknown source")
	}
	if readUnknown.Metadata["search_discovered"] != "" || readUnknown.Metadata["search_provenance_unknown"] != "" {
		t.Fatalf("read-unknown metadata = %v, want no search claim", readUnknown.Metadata)
	}
}

func TestWMHorizonSweepReturnsAggregateAndLogsPrivacySafeLine(t *testing.T) {
	ctx := context.Background()
	rt, _ := testRuntime(t)
	owner, computer := "owner-sweep-emit", "comp-sweep-emit"
	rt.cfg.ComputerID = computer
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	wm := rt.store.WorldMachine(owner, computer)
	evs, err := worldmachine.RecordStoryProminenceForecasts(ctx, wm, worldmachine.StoryProminenceInput{
		StoryDocID: "doc-sweep-emit-canary", RevisionKey: "rev-1",
		AuthorEntityID:  worldmachine.NewsroomStoryEntityID("doc-sweep-emit-canary"),
		TopicalEntities: []string{"ent:sweep-emit-canary"},
		CreatedAt:       t0, GraceBuffer: 5 * time.Minute, ValueProvenance: worldmachine.ProminenceValueDeclared,
		Items: []worldmachine.ProminenceForecastItem{{HorizonHours: 1, Probability: 0.7, Tense: worldmachine.TenseForecast}},
	})
	if err != nil || len(evs) != 1 {
		t.Fatalf("RecordStoryProminenceForecasts: evs=%d err=%v", len(evs), err)
	}

	early, err := rt.SweepDueWorldMachineForecasts(ctx, owner, computer, t0.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("early sweep: %v", err)
	}
	if early.Aggregate.Forecasts != 1 || early.Aggregate.Settled != 0 || early.ProminenceSettled != 0 {
		t.Fatalf("early aggregate = %+v transitions=%d", early.Aggregate, early.ProminenceSettled)
	}
	h := early.Aggregate.Horizons
	if len(h) != 1 || h[0].Pending.Total != 1 || h[0].Pending.Declared != 1 {
		t.Fatalf("early horizons = %+v, want one pending declared 1h", h)
	}

	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(old)
	due, err := rt.SweepDueWorldMachineForecasts(ctx, owner, computer, t0.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("due sweep: %v", err)
	}
	if due.ProminenceSettled != 1 || len(due.Settled) != 1 {
		t.Fatalf("due transitions = %d/%d, want 1/1", due.ProminenceSettled, len(due.Settled))
	}
	if due.Aggregate.Settled != 0 || due.Aggregate.Horizons[0].Pending.Total != 1 {
		t.Fatalf("pre-settle snapshot double-counted transition: %+v", due.Aggregate)
	}
	line := ""
	for _, candidate := range strings.Split(buf.String(), "\n") {
		if strings.Contains(candidate, "prominence sweep") {
			line = candidate
			break
		}
	}
	if line == "" {
		t.Fatalf("sweep emitted no prominence sweep log line: %q", buf.String())
	}
	for _, want := range []string{
		"scope=" + worldmachine.ProminenceSweepScopePreSettle,
		"observed_texture_stories=0", "forecasts=1", "settled=0",
		"transitions_settled_this_call=1", "met_transitions=0",
		"met_transition_witness_own_search_only=0", "met_transition_witness_non_search=0", "met_transition_witness_unknown=0",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("sweep log line missing %q: %s", want, line)
		}
	}
	for _, cannot := range []string{
		owner, computer, "doc-sweep-emit-canary", "ent:sweep-emit-canary", evs[0].Envelope.ID, "wm:prominence",
	} {
		if strings.Contains(line, cannot) {
			t.Fatalf("sweep log line leaked %q: %s", cannot, line)
		}
	}
}
