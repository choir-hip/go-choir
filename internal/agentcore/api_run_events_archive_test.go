package agentcore

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/historyread"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

type fakeRunHistory struct {
	calls   int
	page    historyread.RunHistoryPage
	err     error
	lastRun string
	lastLim int
}

func (f *fakeRunHistory) ReadRunEvents(ctx context.Context, auth historycatalog.Authz, runID string, after int64, limit int, throughHead uint64, headDigest string) (historyread.RunHistoryPage, error) {
	f.calls++
	f.lastRun = runID
	f.lastLim = limit
	if f.err != nil {
		return historyread.RunHistoryPage{}, f.err
	}
	return f.page, nil
}

// TestRunEventsRouteUsesArchiveReaderWithFallbackAndVisibleRefusal covers the
// reader-first rollout seam: contiguous coverage serves sealed tape, missing
// coverage falls back to the complete hot store, and unavailable/corrupt
// archive data is a visible 500 rather than an empty page or silent fallback.
func TestRunEventsRouteUsesArchiveReaderWithFallbackAndVisibleRefusal(t *testing.T) {
	rt, handler := testAPISetup(t)
	ctx := context.Background()
	run, err := rt.createRunWithMetadata(ctx, "archive run", "user-alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	appendTestRunEvents(t, rt, run, 3)
	// The test runtime has no tape appender, so seed the projection head row
	// that a real computer has; the handler reads it to name the verified head.
	rawDB, err := sql.Open("sqlite", store.StateDBPath(rt.cfg.StorePath))
	if err != nil {
		t.Fatal(err)
	}
	h := strings.Repeat("a", 64)
	if _, err := rawDB.Exec(`INSERT INTO computer_event_projection_heads
		(computer_id, sequence, canonical_event_head, desired_event_head, effective_event_head, pending_transition_ref,
		 desired_state_commitment, effective_state_commitment, reducer_version, credential_revocation_epoch, updated_at)
		VALUES (?,?,?,?,?,NULL,?,?,?,?,?)
		ON CONFLICT(computer_id) DO UPDATE SET sequence=excluded.sequence, canonical_event_head=excluded.canonical_event_head`,
		rt.cfg.ComputerID, 4, h, h, h, h, h, 7, 129, "2026-12-27T12:00:00Z"); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}
	all, err := rt.Store().ListEventsAfter(ctx, run.RunID, 0, 100)
	if err != nil || len(all) < 3 {
		t.Fatalf("seed events = %d, %v", len(all), err)
	}
	fake := &fakeRunHistory{page: historyread.RunHistoryPage{Events: all[:1], NextAfter: all[0].Seq}}
	rt.SetRunHistoryReader(fake)
	code, page, body := getRunEventsPage(t, handler, fmt.Sprintf("/api/runs/%s/events?limit=1", run.RunID), "user-alice")
	if code != http.StatusOK {
		t.Fatalf("archive page status=%d body=%s", code, body)
	}
	if fake.calls != 1 || fake.lastLim != 1 || len(page.Events) != 1 || page.NextAfter != all[0].Seq {
		t.Errorf("archive page = %+v calls=%d limit=%d", page, fake.calls, fake.lastLim)
	}
	// Incomplete coverage falls back to the hot store (complete truth).
	fake.err = fmt.Errorf("%w: no coverage yet", historycatalog.ErrIncomplete)
	code, page, body = getRunEventsPage(t, handler, fmt.Sprintf("/api/runs/%s/events?limit=100", run.RunID), "user-alice")
	if code != http.StatusOK || fake.calls != 2 || len(page.Events) != len(all) {
		t.Fatalf("fallback page code=%d calls=%d events=%d body=%s", code, fake.calls, len(page.Events), body)
	}
	// A covered page that is empty is authoritative (does not hit the store).
	fake.err = nil
	fake.page = historyread.RunHistoryPage{Events: []types.EventRecord{}}
	code, page, body = getRunEventsPage(t, handler, fmt.Sprintf("/api/runs/%s/events?after=999999", run.RunID), "user-alice")
	if code != http.StatusOK || len(page.Events) != 0 || fake.calls != 3 {
		t.Fatalf("empty archive page code=%d calls=%d body=%s", code, fake.calls, body)
	}
	// At the maximum size the archive cannot return an extra row.
	fake.page = historyread.RunHistoryPage{Events: make([]types.EventRecord, maxRunEventsLimit), NextAfter: maxRunEventsLimit}
	for i := range fake.page.Events {
		fake.page.Events[i].Seq = int64(i + 1)
	}
	code, page, _ = getRunEventsPage(t, handler, fmt.Sprintf("/api/runs/%s/events?limit=1000", run.RunID), "user-alice")
	if code != http.StatusOK || page.NextAfter != maxRunEventsLimit {
		t.Errorf("lost full-page cursor: %d", page.NextAfter)
	}
	// Unavailable/corrupt archive is a visible refusal, not an empty list.
	fake.err = fmt.Errorf("%w: tape missing", historycatalog.ErrUnavailable)
	code, _, body = getRunEventsPage(t, handler, fmt.Sprintf("/api/runs/%s/events", run.RunID), "user-alice")
	if code != http.StatusInternalServerError {
		t.Fatalf("unavailable archive code=%d body=%s", code, body)
	}
	// An inexact/malformed projection head is never presented to the archive
	// as a coverage target; the hot store remains authoritative.
	rawDB, err = sql.Open("sqlite", store.StateDBPath(rt.cfg.StorePath))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.Exec(`UPDATE computer_event_projection_heads SET canonical_event_head='not-a-sha256' WHERE computer_id=?`, rt.cfg.ComputerID); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}
	callsBeforeInvalidHead := fake.calls
	fake.err = fmt.Errorf("%w: must not be called with an inexact head", historycatalog.ErrUnavailable)
	code, page, body = getRunEventsPage(t, handler, fmt.Sprintf("/api/runs/%s/events?limit=100", run.RunID), "user-alice")
	if code != http.StatusOK || len(page.Events) != len(all) || fake.calls != callsBeforeInvalidHead {
		t.Fatalf("invalid head fallback code=%d calls=%d events=%d body=%s", code, fake.calls, len(page.Events), body)
	}
}
