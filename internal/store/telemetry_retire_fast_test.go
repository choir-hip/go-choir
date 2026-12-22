package store

import (
	"context"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list (written before the fix):
//  1. RetireTelemetry probes every empty hour between distant old rows
//     (months of empty slices -> a 10-minute CPU/json_each storm on the paper).
//  2. retireMatchExists binds the giant cited-id JSON array into json_each(?)
//     even for a slice with no matching rows.
//  3. retireNextSliceStart ignores the group's kinds or phase, or does not
//     come back to the next matching row.
func TestRetireTelemetryJumpsEmptyGapsWithoutPerHourProbes(t *testing.T) {
	ctx := context.Background()
	withRetireKnobs(t)
	wasPause := telemetryRetireEmptyPause
	telemetryRetireEmptyPause = 0
	t.Cleanup(func() { telemetryRetireEmptyPause = wasPause })
	clearRetireWatermarks()
	h := newTapeHarness(t)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	day0 := time.Date(2026, 8, 1, 3, 15, 0, 0, time.UTC)
	retireSeed(t, h, []retireEvent{
		{id: "cell-a", kind: types.EventDeskCell, at: day0},
		{id: "cell-a-t", kind: types.EventDeskCell, at: day0.Add(time.Minute), stamped: true},
		{id: "cell-b", kind: types.EventDeskCell, at: day0.Add(100 * 24 * time.Hour)},
		{id: "cell-b-t", kind: types.EventDeskCell, at: day0.Add(100*24*time.Hour + time.Minute), stamped: true},
	})

	var probes []time.Time
	retireProbeHook = func(_ computerevent.ObjectRetireProjection, _ bool) {
		probes = append(probes, time.Now())
	}
	t.Cleanup(func() { retireProbeHook = nil })
	ops, err := h.store.RetireTelemetry(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if ops != 2 {
		t.Fatalf("ops = %d, want 2 (one per hour containing matching rows)", ops)
	}
	// The trace group is "trace kinds" (desk.cell, desk.egress): two non-empty
	// hours, so at most a couple of probes. The old hourly walk would probe
	// ~2,400 empty hours.
	if len(probes) > 6 {
		t.Fatalf("probe count = %d across a 100-day gap; want the gap jumped, not per-hour probes", len(probes))
	}
	if left := retireIDs(t, h.store); len(left) != 0 {
		t.Fatalf("remaining = %v, want all trace rows retired", left)
	}

	// Direct: retireNextSliceStart returns the next matching row's time and
	// zero when none remains, filtering by phase.
	g := telemetryRetireGroups[1] // phaseless loop.progress
	from := day0.Add(-time.Hour)
	cutoff := day0.Add(200 * 24 * time.Hour)
	next, err := h.store.retireNextSliceStart(ctx, g, from, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if !next.IsZero() {
		t.Fatalf("next = %v, want zero when no phaseless loop.progress rows exist", next)
	}
	// Seed a matching row and check the jump lands on it, not the older gap.
	retireSeed(t, h, []retireEvent{
		{id: "prog-none-a", kind: types.EventRunProgress, at: day0.Add(40 * 24 * time.Hour)},
		{id: "prog-none-b", kind: types.EventRunProgress, at: day0.Add(90 * 24 * time.Hour)},
	})
	next, err = h.store.retireNextSliceStart(ctx, g, from, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if !next.Equal(day0.Add(40 * 24 * time.Hour)) {
		t.Fatalf("next = %v, want the first phaseless row", next)
	}
	afterFirst := day0.Add(40*24*time.Hour + time.Hour)
	next, err = h.store.retireNextSliceStart(ctx, g, afterFirst, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if !next.Equal(day0.Add(90 * 24 * time.Hour)) {
		t.Fatalf("next after first = %v, want the row 50 days later", next)
	}
}

func TestRetireMatchExistsSkipsCitedJSONWhenSliceEmpty(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	p := retireP([]string{"tool.result"}, retireBase, retireBase.Add(time.Hour), "")
	p.KeepCited = computerevent.ObjectRetireKeepRunAcceptance
	// Bind a cited-id snapshot; the empty slice must be answered by the
	// cheap header-only probe, without running the cited-exclusion query.
	cited := `["event:not-in-this-slice"]`
	h.store.retireCited.Store(&cited)
	t.Cleanup(func() { h.store.retireCited.Store(nil) })

	var probes []bool
	retireProbeHook = func(_ computerevent.ObjectRetireProjection, unfiltered bool) {
		probes = append(probes, unfiltered)
	}
	t.Cleanup(func() { retireProbeHook = nil })

	found, err := h.store.retireMatchExists(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatal("empty slice reported a matching row")
	}
	if len(probes) != 1 || !probes[0] {
		t.Fatalf("probes = %v; want only the cheap unfiltered probe for an empty slice", probes)
	}

	// With an uncited matching row, the probe sees the unfiltered check and
	// then runs the cited-exclusion query; it reports the row exists.
	retireSeed(t, h, []retireEvent{{id: "res-live", kind: types.EventToolResult, at: retireBase.Add(time.Minute)}})
	probes = nil
	found, err = h.store.retireMatchExists(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("uncited row not found")
	}
	if len(probes) < 2 || !probes[0] {
		t.Fatalf("probes = %v; want unfiltered probe then cited-exclusion probe", probes)
	}

	// A slice whose only row is cited is skipped (cheap probe passes, cited
	// query finds nothing).
	retireSeed(t, h, []retireEvent{{id: "res-cited-only", kind: types.EventToolResult, at: retireBase.Add(2 * time.Hour)}})
	cited = `["res-cited-only"]`
	p2 := retireP([]string{"tool.result"}, retireBase.Add(2*time.Hour-time.Minute), retireBase.Add(3*time.Hour), "")
	p2.KeepCited = computerevent.ObjectRetireKeepRunAcceptance
	found, err = h.store.retireMatchExists(ctx, p2)
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatal("a slice containing only cited rows reported a row to retire")
	}
}

func TestRetireTelemetryAdvancesPastManyCitedHours(t *testing.T) {
	ctx := context.Background()
	withRetireKnobs(t)
	wasPause := telemetryRetireEmptyPause
	telemetryRetireEmptyPause = 0
	t.Cleanup(func() { telemetryRetireEmptyPause = wasPause })
	clearRetireWatermarks()

	h := newTapeHarness(t)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	base := time.Date(2026, 12, 1, 0, 15, 0, 0, time.UTC)

	const citedHours = 70
	events := make([]retireEvent, 0, citedHours+1)
	citedIDs := make([]string, 0, citedHours)
	for i := 0; i < citedHours; i++ {
		id := "res-cited-" + time.Duration(i).String()
		citedIDs = append(citedIDs, id)
		events = append(events, retireEvent{
			id:   id,
			kind: types.EventToolResult,
			at:   base.Add(time.Duration(i) * time.Hour),
		})
	}
	// One uncited tool.result strictly past the 70 cited-only hours.
	events = append(events, retireEvent{
		id:   "res-uncited-after-70",
		kind: types.EventToolResult,
		at:   base.Add((citedHours + 2) * time.Hour),
	})
	retireSeed(t, h, events)
	refs := make([]types.RunAcceptanceEvidenceRef, 0, len(citedIDs))
	for _, id := range citedIDs {
		refs = append(refs, types.RunAcceptanceEvidenceRef{
			RefID:   "event:" + id,
			Kind:    "tool.result",
			EventID: id,
		})
	}
	if _, err := h.store.UpsertRunAcceptance(ctx, types.RunAcceptanceRecord{
		OwnerID:         "owner-1",
		TargetMissionID: "mission-cited-backlog",
		TrajectoryID:    "traj-cited-backlog",
		EvidenceRefs:    refs,
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate a fresh process (in-memory watermark cleared) so retirement must
	// walk past all 70 cited-only hours in a single wake without stalling.
	clearRetireWatermarks()
	ops, err := h.store.RetireTelemetry(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if ops != 1 {
		t.Fatalf("ops = %d, want 1 (retire the uncited row past 70 cited hours)", ops)
	}
	remaining := retireIDs(t, h.store)
	if len(remaining) != citedHours {
		t.Fatalf("remaining count = %d, want %d cited rows only", len(remaining), citedHours)
	}
	for _, id := range remaining {
		if id == "res-uncited-after-70" {
			t.Fatal("uncited tool.result past 70 cited-only hours was not retired")
		}
	}
}
