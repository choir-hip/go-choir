package store

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

func cursorEntry(runID, ownerID, agentID, channelID string, cursor any) types.RunMemoryEntry {
	return types.RunMemoryEntry{
		RunID:   runID,
		OwnerID: ownerID,
		AgentID: agentID,
		Kind:    types.RunMemoryEntryKind("rlm_inbox_cursor"),
		Summary: "rlm inbox cursor",
		Details: map[string]any{"channel_id": channelID, "desk_agent_id": agentID, "cursor": cursor},
	}
}

func appendCursorEntry(t *testing.T, s *Store, runID, ownerID, agentID, channelID string, cursor any) {
	t.Helper()
	if _, err := s.AppendRunMemoryEntry(context.Background(), cursorEntry(runID, ownerID, agentID, channelID, cursor)); err != nil {
		t.Fatalf("append cursor %v on %s/%s/%s: %v", cursor, ownerID, agentID, channelID, err)
	}
}

// Failure list:
//   - old cache/cursor scan ignores owner scoping and leaks another owner's
//     cursor into the answer (owners must be isolated);
//   - the empty-owner query (all owners for the agent) misses writes recorded
//     under a named owner, or a write after it was cached does not advance it;
//   - non-cursor entries with a cursor-shaped details payload count;
//   - a lower later cursor overwrites a higher one.
func TestMaxInboxCursorForAgentScopesOwnersAgentsAndChannels(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	appendCursorEntry(t, s, "run-a", "owner-1", "agent-a", "ch-1", int64(5))
	appendCursorEntry(t, s, "run-b", "owner-1", "agent-a", "ch-1", uint64(9))
	appendCursorEntry(t, s, "run-b", "owner-1", "agent-a", "ch-2", float64(3))
	appendCursorEntry(t, s, "run-a", "owner-1", "agent-a", "ch-1", int64(2))
	appendCursorEntry(t, s, "run-c", "owner-1", "agent-b", "ch-1", int64(99))
	appendCursorEntry(t, s, "run-d", "owner-2", "agent-a", "ch-1", int64(77))
	appendCursorEntry(t, s, "run-e", "owner-3", "agent-a", "ch-1", json.Number("42"))
	if _, err := s.AppendRunMemoryEntry(ctx, types.RunMemoryEntry{
		RunID: "run-a", OwnerID: "owner-1", AgentID: "agent-a", Kind: types.RunMemoryEntryCellFate,
		Details: map[string]any{"channel_id": "ch-1", "cursor": int64(500)},
	}); err != nil {
		t.Fatalf("append non-cursor entry: %v", err)
	}

	check := func(ownerID, agentID, channelID string, want uint64) {
		t.Helper()
		got, err := s.MaxInboxCursorForAgent(ctx, ownerID, agentID, channelID)
		if err != nil {
			t.Fatalf("MaxInboxCursorForAgent(%q,%q,%q): %v", ownerID, agentID, channelID, err)
		}
		if got != want {
			t.Fatalf("MaxInboxCursorForAgent(%q,%q,%q) = %d, want %d", ownerID, agentID, channelID, got, want)
		}
	}
	check("owner-1", "agent-a", "ch-1", 9)
	check("owner-1", "agent-a", "ch-2", 3)
	check("owner-1", "agent-a", "ch-3", 0)
	check("owner-1", "agent-b", "ch-1", 99)
	check("owner-2", "agent-a", "ch-1", 77)
	check("owner-3", "agent-a", "ch-1", 42)
	check("owner-1", "", "ch-1", 0)
	check("owner-1", "   ", "ch-1", 0)
	// Empty owner means all owners for that agent (the old query's scoping),
	// the same answer every lookup and updated when any owner advances.
	check("", "agent-a", "ch-1", 77)
	appendCursorEntry(t, s, "run-f", "owner-4", "agent-a", "ch-1", int64(88))
	check("", "agent-a", "ch-1", 88)
	check("owner-4", "agent-a", "ch-1", 88)
	check("owner-1", "agent-a", "ch-1", 9)
	appendCursorEntry(t, s, "run-a", "owner-1", "agent-a", "ch-1", int64(12))
	check("owner-1", "agent-a", "ch-1", 12)
	check("", "agent-a", "ch-1", 88)
	appendCursorEntry(t, s, "run-g", "", "agent-a", "ch-1", int64(95))
	check("", "agent-a", "ch-1", 95)
	check("owner-1", "agent-a", "ch-1", 12)
}

// Failure list:
//   - the first lookup scans the 250 cursor rows more than once (concurrent
//     loaders or a miss after a write);
//   - repeated lookups, including other channels of the same (owner, agent),
//     scan again;
//   - a write-through AdvanceRunMemoryEntry / AppendRunMemoryEntry cursor is
//     missed by the cache, forcing a rescan or returning the old value.
func TestMaxInboxCursorForAgentCachesCursorAndWriteThrough(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	const ownerID, agentID = "owner-1", "agent-desk"
	for i := 1; i <= 250; i++ {
		channel := fmt.Sprintf("ch-%d", i%5)
		appendCursorEntry(t, s, "run-seed", ownerID, agentID, channel, uint64(i))
	}

	callsBefore := s.RunMemoryAgentListCalls()
	loadsBefore := s.inboxCursorCacheLoads()
	want := map[string]uint64{"ch-0": 250, "ch-1": 246, "ch-2": 247, "ch-3": 248, "ch-4": 249}
	for channel, value := range want {
		got, err := s.MaxInboxCursorForAgent(ctx, ownerID, agentID, channel)
		if err != nil || got != value {
			t.Fatalf("MaxInboxCursorForAgent(%s) = %d, %v; want %d", channel, got, err, value)
		}
	}
	if delta := s.RunMemoryAgentListCalls() - callsBefore; delta != 1 {
		t.Fatalf("cold cursor lookups ran ListRunMemoryEntriesForAgent %d times, want 1", delta)
	}
	if delta := s.inboxCursorCacheLoads() - loadsBefore; delta != 1 {
		t.Fatalf("cold cursor lookups ran %d scans, want 1", delta)
	}

	for i := 0; i < 100; i++ {
		got, err := s.MaxInboxCursorForAgent(ctx, ownerID, agentID, "ch-0")
		if err != nil || got != 250 {
			t.Fatalf("repeat lookup %d = %d, %v; want 250", i, got, err)
		}
	}
	if delta := s.RunMemoryAgentListCalls() - callsBefore; delta != 1 {
		t.Fatalf("repeated lookups ran ListRunMemoryEntriesForAgent %d times, want 1", delta)
	}
	if delta := s.inboxCursorCacheLoads() - loadsBefore; delta != 1 {
		t.Fatalf("repeated lookups ran %d scans, want 1", delta)
	}

	// Write-through: an appended cursor is served without another scan.
	appendCursorEntry(t, s, "run-seed", ownerID, agentID, "ch-0", int64(999))
	appendCursorEntry(t, s, "run-seed", ownerID, agentID, "ch-new", int64(1000))
	for channel, value := range map[string]uint64{"ch-0": 999, "ch-new": 1000} {
		got, err := s.MaxInboxCursorForAgent(ctx, ownerID, agentID, channel)
		if err != nil || got != value {
			t.Fatalf("after write-through MaxInboxCursorForAgent(%s) = %d, %v; want %d", channel, got, err, value)
		}
	}
	if delta := s.RunMemoryAgentListCalls() - callsBefore; delta != 1 {
		t.Fatalf("write-through lookups ran ListRunMemoryEntriesForAgent %d times, want 1", delta)
	}
	if delta := s.inboxCursorCacheLoads() - loadsBefore; delta != 1 {
		t.Fatalf("write-through lookups ran %d scans, want 1", delta)
	}

	// A different agent is a separate cold key.
	if got, err := s.MaxInboxCursorForAgent(ctx, ownerID, "agent-other", "ch-0"); err != nil || got != 0 {
		t.Fatalf("other agent = %d, %v; want 0", got, err)
	}
	if delta := s.RunMemoryAgentListCalls() - callsBefore; delta != 2 {
		t.Fatalf("new agent lookup ran ListRunMemoryEntriesForAgent %d times total, want 2", delta)
	}
}

// Failure list:
//   - a reader's cold scan snapshots before a writer's commit and then stores
//     that stale snapshot over the write-through value recorded after the
//     commit (a stale lower cursor after AppendRunMemoryEntry returned);
//   - concurrent readers race the cache map (caught by -race);
//   - two readers each run a cold scan (coalescing broken).
func TestMaxInboxCursorForAgentConcurrentAppendsNeverServeStaleCursor(t *testing.T) {
	for _, cold := range []bool{false, true} {
		name := "warm"
		if cold {
			name = "cold"
		}
		t.Run(name, func(t *testing.T) {
			s := openTestStore(t)
			ctx := context.Background()
			const ownerID, agentID, channelID = "owner-1", "agent-race", "ch-race"
			appendCursorEntry(t, s, "run-race", ownerID, agentID, channelID, int64(1))
			if !cold {
				if got, err := s.MaxInboxCursorForAgent(ctx, ownerID, agentID, channelID); err != nil || got != 1 {
					t.Fatalf("warm cache = %d, %v; want 1", got, err)
				}
			}
			const last = 100
			var latest atomic.Uint64
			latest.Store(1)
			writerDone := make(chan struct{})
			writerErr := make(chan error, 1)
			go func() {
				defer close(writerDone)
				for i := uint64(2); i <= last; i++ {
					if _, err := s.AppendRunMemoryEntry(ctx, cursorEntry("run-race", ownerID, agentID, channelID, int64(i))); err != nil {
						writerErr <- err
						return
					}
					latest.Store(i)
				}
			}()

			stop := make(chan struct{})
			readerErr := make(chan string, 8)
			var wg sync.WaitGroup
			for r := 0; r < 4; r++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for {
						select {
						case <-stop:
							return
						default:
						}
						floor := latest.Load()
						got, err := s.MaxInboxCursorForAgent(ctx, ownerID, agentID, channelID)
						if err != nil {
							select {
							case readerErr <- fmt.Sprintf("reader error: %v", err):
							default:
							}
							return
						}
						if got < floor {
							select {
							case readerErr <- fmt.Sprintf("stale cursor %d after append returned floor %d", got, floor):
							default:
							}
							return
						}
						if floor >= last {
							return
						}
					}
				}()
			}
			select {
			case <-writerDone:
			case err := <-writerErr:
				close(stop)
				wg.Wait()
				t.Fatalf("writer: %v", err)
			}
			close(stop)
			wg.Wait()
			select {
			case msg := <-readerErr:
				t.Fatal(msg)
			default:
			}
			if got, err := s.MaxInboxCursorForAgent(ctx, ownerID, agentID, channelID); err != nil || got != last {
				t.Fatalf("final cursor = %d, %v; want %d", got, err, last)
			}
			if got := s.inboxCursorCacheLoads(); got != 1 {
				t.Fatalf("cold cache scans = %d, want 1 (coalesced and never rescanned)", got)
			}
		})
	}
}

// Failure list:
//   - a live projection-tape append (single or batched op) does not advance
//     an already loaded cache;
//   - tape replay (FinalizeReplayBatch / ReconstructInto) does not advance
//     the cache, or clears it and forces a rescan;
//   - a dry run or rolled-back batch advances the cache before commit.
func TestMaxInboxCursorForAgentAdvancesOnProjectionTapeAndReplay(t *testing.T) {
	ctx := context.Background()
	h := newReplayHarness(t, "computer-cursor-replay")
	const ownerID, agentID, channelID = "owner-1", "agent-desk", "ch-1"

	if _, err := h.live.AppendRunMemoryEntry(ctx, cursorEntry("run-tape", ownerID, agentID, channelID, int64(4))); err != nil {
		t.Fatalf("append cursor on live tape: %v", err)
	}
	if got, err := h.live.MaxInboxCursorForAgent(ctx, ownerID, agentID, channelID); err != nil || got != 4 {
		t.Fatalf("live MaxInboxCursorForAgent = %d, %v; want 4", got, err)
	}
	liveLoads := h.live.inboxCursorCacheLoads()
	if _, err := h.live.AppendRunMemoryEntry(ctx, cursorEntry("run-tape", ownerID, agentID, channelID, int64(9))); err != nil {
		t.Fatalf("append second cursor: %v", err)
	}
	if got, err := h.live.MaxInboxCursorForAgent(ctx, ownerID, agentID, channelID); err != nil || got != 9 {
		t.Fatalf("live MaxInboxCursorForAgent after write = %d, %v; want 9", got, err)
	}
	if got := h.live.inboxCursorCacheLoads(); got != liveLoads {
		t.Fatalf("live write-through rescanned: loads %d -> %d", liveLoads, got)
	}
	// Batched op form updates the cache too.
	intent := cursorEntry("run-tape", ownerID, agentID, "ch-batch", int64(11))
	intent.EntryID = ""
	if _, err := h.live.AppendRunMemoryEntries(ctx, []types.RunMemoryEntry{
		intent,
		{RunID: "run-tape", OwnerID: ownerID, AgentID: agentID, Kind: types.RunMemoryEntryMessage},
	}); err != nil {
		t.Fatalf("append batched cursor: %v", err)
	}
	if got, err := h.live.MaxInboxCursorForAgent(ctx, ownerID, agentID, "ch-batch"); err != nil || got != 11 {
		t.Fatalf("batched cursor = %d, %v; want 11", got, err)
	}
	if got := h.live.inboxCursorCacheLoads(); got != liveLoads {
		t.Fatalf("batched write-through rescanned: loads %d -> %d", liveLoads, got)
	}

	// Replay into a store whose cache was already populated (empty): the
	// replayed cursor lands in the loaded cache without another scan.
	replayed := openProjectStore(t)
	if got, err := replayed.MaxInboxCursorForAgent(ctx, ownerID, agentID, "ch-replay"); err != nil || got != 0 {
		t.Fatalf("replayed initial cursor = %d, %v; want 0", got, err)
	}
	replayLoads := replayed.inboxCursorCacheLoads()
	if err := h.appender.ReconstructInto(ctx, replayed); err != nil {
		t.Fatalf("replay tape: %v", err)
	}
	if got, err := replayed.MaxInboxCursorForAgent(ctx, ownerID, agentID, channelID); err != nil || got != 9 {
		t.Fatalf("replayed cursor = %d, %v; want 9", got, err)
	}
	if got, err := replayed.MaxInboxCursorForAgent(ctx, ownerID, agentID, "ch-batch"); err != nil || got != 11 {
		t.Fatalf("replayed batched cursor = %d, %v; want 11", got, err)
	}
	if got := replayed.inboxCursorCacheLoads(); got != replayLoads {
		t.Fatalf("replay advanced cursor but rescanned: loads %d -> %d", replayLoads, got)
	}
}

// Failure list:
//   - ListRunMemoryEntriesForAgent (or its MaxInboxCursorForAgent cold load)
//     checks out the single-connection write pool and blocks behind a write
//     transaction instead of reading on the WAL read pool;
//   - read-your-own-writes on the read pool is broken by a stale snapshot.
func TestListRunMemoryEntriesForAgentReadsOnReadPoolWhileWriteConnectionHeld(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	appendCursorEntry(t, s, "run-read-pool", "owner-1", "agent-desk", "ch-1", int64(5))

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin write transaction: %v", err)
	}
	defer tx.Rollback()

	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	start := time.Now()
	entries, err := s.ListRunMemoryEntriesForAgent(readCtx, "owner-1", "agent-desk", []string{"rlm_inbox_cursor"})
	if err != nil {
		t.Fatalf("ListRunMemoryEntriesForAgent blocked or failed while the write pool was held: %v", err)
	}
	if len(entries) != 1 || entries[0].RunID != "run-read-pool" {
		t.Fatalf("ListRunMemoryEntriesForAgent rows = %+v, want the seeded cursor", entries)
	}
	if got, err := s.MaxInboxCursorForAgent(readCtx, "owner-1", "agent-desk", "ch-1"); err != nil || got != 5 {
		t.Fatalf("MaxInboxCursorForAgent while write pool held = %d, %v; want 5", got, err)
	}
	if got, err := s.ListRunMemoryEntries(readCtx, "owner-1", "run-read-pool"); err != nil || len(got) != 1 {
		t.Fatalf("ListRunMemoryEntries while write pool held = %d, %v; want 1", len(got), err)
	}
	if got, err := s.GetRunMemoryEntry(readCtx, "owner-1", entries[0].EntryID); err != nil || got.RunID != "run-read-pool" {
		t.Fatalf("GetRunMemoryEntry while write pool held = %+v, %v", got, err)
	}
	if got, err := s.LatestRunMemoryEntry(readCtx, "run-read-pool"); err != nil || got.RunID != "run-read-pool" {
		t.Fatalf("LatestRunMemoryEntry while write pool held = %+v, %v", got, err)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("run-memory reads waited %s behind the held write connection", elapsed)
	}
}

// Failure list: Reopen adopts a different database (restore/base install) but
// keeps answering the old database's cached cursor.
func TestReopenClearsInboxCursorCache(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	appendCursorEntry(t, s, "run-old", "owner-1", "agent-desk", "ch-1", int64(9))
	if got, err := s.MaxInboxCursorForAgent(ctx, "owner-1", "agent-desk", "ch-1"); err != nil || got != 9 {
		t.Fatalf("old store cursor = %d, %v; want 9", got, err)
	}

	otherPath := filepath.Join(t.TempDir(), "runtime.db")
	other, err := Open(otherPath)
	if err != nil {
		t.Fatalf("open adopted store: %v", err)
	}
	if _, err := other.AppendRunMemoryEntry(ctx, cursorEntry("run-new", "owner-1", "agent-desk", "ch-1", int64(2))); err != nil {
		_ = other.Close()
		t.Fatalf("append cursor in adopted store: %v", err)
	}
	if err := other.Close(); err != nil {
		t.Fatalf("close adopted store: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close store before Reopen: %v", err)
	}
	if err := s.Reopen(otherPath); err != nil {
		t.Fatalf("Reopen adopted store: %v", err)
	}
	if got, err := s.MaxInboxCursorForAgent(ctx, "owner-1", "agent-desk", "ch-1"); err != nil || got != 2 {
		t.Fatalf("adopted store cursor = %d, %v; want 2 (old cache cleared)", got, err)
	}
}
