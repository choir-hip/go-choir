package store

// Failure list for K23-B2 last completed drain census
// (docs/problems/b2-texture-source-set-retire-observability-gap-2026-12-30.md,
// claim 20261230T0605Z-k23-b2-retire-observability; written before code):
//   - B2C1 (Absent vs zero distinction): Nil store panics or returns non-nil;
//     fresh store before any drain conflates "no drain completed yet" with a
//     completed zero-retired drain instead of returning Wakes=0, LastDrain=nil.
//   - B2C2 (Completed/stopped drain counters without extra SQL): Completing a
//     drain (no_tape, keys_not_validated, end with retired=0, doc_too_large, or
//     active retired>0) fails to record exact Wakes, UTC timestamps, enum
//     Stopped, Passes, Ops, Scanned, Retired, and Spared counts, or requires an
//     open SQLite DB to read the census.
//   - B2C3 (Strict redaction & bounded cardinality): Unknown stop tokens, raw
//     error strings, canonical/document IDs, or >64 spared entries leak into
//     the census instead of coercing to fixed vocabulary ("error"/"other") and
//     capping cardinality.
//   - B2C4 (Defensive copy immutability): Mutating the returned census struct,
//     LastDrain, or Spared slice corrupts internal store state.
//   - B2C5 (Close/Reopen safety & stale generation guard): Reading census on a
//     closed store fails or blocks; Reopen leaks pre-Reopen census into the
//     adopted store; or a stale pre-Reopen drain completion overwrites
//     post-Reopen census state.
//   - B2C6 (Concurrency under -race): Concurrent RetireTextureSourceSetsBacklog
//     drains and TextureSourceSetRetireCensus reads race or expose torn state.

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

func TestTextureSourceSetRetireCensusTapeBoundStates(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	a, b := projectedEntity("src-a", "https://example.com/a"), projectedEntity("src-b", "https://example.com/b")
	_, _ = textureRetireSeedRevision(t, s, start, caller, "rev-census-1", "Census.", []texturedoc.SourceEntity{a, b},
		[]string{"src-b", "src-a", "src-b"}, caller.RunID, nil)

	// 1. Before derived-key validation: stopped=keys_not_validated, wakes=1, retired=0.
	if ops, passes, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, nil); err != nil || ops != 0 || passes != 1 {
		t.Fatalf("unvalidated drain = (%d,%d,%v)", ops, passes, err)
	}
	c1 := s.TextureSourceSetRetireCensus()
	if c1 == nil || c1.Wakes != 1 || c1.LastDrain == nil || c1.LastDrain.Stopped != "keys_not_validated" || c1.LastDrain.Retired != 0 {
		t.Fatalf("B2C2 keys_not_validated census = %+v", c1)
	}
	if len(c1.LastDrain.Spared) != 1 || c1.LastDrain.Spared[0].Reason != "keys_not_validated" || c1.LastDrain.Spared[0].Count != 1 {
		t.Fatalf("B2C2 keys_not_validated spared = %+v", c1.LastDrain.Spared)
	}

	// 2. Validate keys, set doc cap to 2 (<3 refs): doc_too_large recorded, retired=0.
	validateTextureRetireDerivedKeys(t, s)
	origMaxDoc := textureSourceSetRetireMaxDocRefs
	textureSourceSetRetireMaxDocRefs = 2
	t.Cleanup(func() { textureSourceSetRetireMaxDocRefs = origMaxDoc })
	if ops, _, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, nil); err != nil || ops != 0 {
		t.Fatalf("doc_too_large drain = (%d,%v)", ops, err)
	}
	c2 := s.TextureSourceSetRetireCensus()
	if c2.Wakes != 2 || c2.LastDrain == nil || c2.LastDrain.Retired != 0 {
		t.Fatalf("B2C2 doc_too_large census = %+v", c2)
	}
	foundTooLarge := false
	for _, sp := range c2.LastDrain.Spared {
		if sp.Reason == "doc_too_large" && sp.Count >= 1 {
			foundTooLarge = true
		}
	}
	if !foundTooLarge {
		t.Fatalf("B2C2 expected doc_too_large in spared, got %+v", c2.LastDrain.Spared)
	}

	// 3. Restore doc cap and clear cursor: active drain retires the revision (ops=1, retired=1, stopped=end).
	textureSourceSetRetireMaxDocRefs = origMaxDoc
	s.textureSourceSetRetire.clearCursor()
	if ops, _, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, nil); err != nil || ops != 1 {
		t.Fatalf("active drain = (%d,%v)", ops, err)
	}
	c3 := s.TextureSourceSetRetireCensus()
	if c3.Wakes != 3 || c3.LastDrain == nil || c3.LastDrain.Stopped != "end" || c3.LastDrain.Ops != 1 || c3.LastDrain.Retired != 1 || c3.LastDrain.Scanned < 1 {
		t.Fatalf("B2C2 active drain census = %+v", c3)
	}
}

func TestTextureSourceSetRetireCensusAbsentVsZeroAndClosedStore(t *testing.T) {
	// B2C1: nil store returns nil (absent).
	var nilStore *Store
	if got := nilStore.TextureSourceSetRetireCensus(); got != nil {
		t.Fatalf("B2C1: nil store census = %+v, want nil", got)
	}

	s, err := Open(filepath.Join(t.TempDir(), "b2-census.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	// B2C1: Fresh store before any drain -> Wakes=0, LastDrain=nil (last_drain omitted in JSON).
	before := s.TextureSourceSetRetireCensus()
	if before == nil || before.Wakes != 0 || before.LastDrain != nil {
		t.Fatalf("B2C1: fresh census = %+v, want Wakes=0 LastDrain=nil", before)
	}
	rawBefore, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawBefore), "last_drain") {
		t.Fatalf("B2C1: fresh census JSON must omit last_drain: %s", rawBefore)
	}

	// B2C2: Completed drain with zero retired (no_tape) -> Wakes=1, LastDrain non-nil.
	ctx := context.Background()
	ops, passes, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, nil)
	if err != nil || ops != 0 || passes != 1 {
		t.Fatalf("RetireTextureSourceSetsBacklog(no_tape) = (%d, %d, %v), want (0, 1, nil)", ops, passes, err)
	}
	after := s.TextureSourceSetRetireCensus()
	if after == nil || after.Wakes != 1 || after.LastDrain == nil {
		t.Fatalf("B2C2: after no_tape census = %+v", after)
	}
	d := after.LastDrain
	if d.Stopped != "no_tape" || d.Passes != 1 || d.Ops != 0 || d.Scanned != 0 || d.Retired != 0 {
		t.Fatalf("B2C2: unexpected drain summary: %+v", d)
	}
	if d.StartedAt.IsZero() || d.FinishedAt.IsZero() || d.FinishedAt.Before(d.StartedAt) {
		t.Fatalf("B2C2: invalid timestamps: start=%v finish=%v", d.StartedAt, d.FinishedAt)
	}
	if d.Spared == nil || len(d.Spared) != 0 {
		t.Fatalf("B2C2: expected empty non-nil Spared slice, got %#v", d.Spared)
	}

	// B2C4: Mutating returned census does not corrupt internal state.
	after.Wakes = 999
	after.LastDrain.Stopped = "mutated"
	after.LastDrain.Spared = append(after.LastDrain.Spared, TextureSourceSetRetireSparedCount{Reason: "doc_too_large", Count: 42})
	check := s.TextureSourceSetRetireCensus()
	if check.Wakes != 1 || check.LastDrain.Stopped != "no_tape" || len(check.LastDrain.Spared) != 0 {
		t.Fatalf("B2C4: caller mutation leaked into store census: %+v", check)
	}

	// B2C5: Reading census on a closed store executes zero SQL and succeeds cleanly.
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	closed := s.TextureSourceSetRetireCensus()
	if closed == nil || closed.Wakes != 1 || closed.LastDrain == nil || closed.LastDrain.Stopped != "no_tape" {
		t.Fatalf("B2C5: closed-store census = %+v", closed)
	}
}

func TestTextureSourceSetRetireCensusReopenResetAndStaleGenGuard(t *testing.T) {
	dir := t.TempDir()
	path1 := filepath.Join(dir, "store1.db")
	path2 := filepath.Join(dir, "store2.db")

	s, err := Open(path1)
	if err != nil {
		t.Fatalf("Open 1: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	// Capture generation before drain + Reopen.
	staleGen := s.textureSourceSetRetire.currentGen()
	if _, _, err := s.RetireTextureSourceSetsBacklog(context.Background(), time.Now().UTC(), time.Millisecond, nil); err != nil {
		t.Fatal(err)
	}
	if got := s.TextureSourceSetRetireCensus(); got.Wakes != 1 || got.LastDrain == nil {
		t.Fatalf("pre-reopen census = %+v", got)
	}

	// Close & Reopen onto a new DB: census MUST reset to absent (Wakes=0, LastDrain=nil).
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Reopen(path2); err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	reopened := s.TextureSourceSetRetireCensus()
	if reopened == nil || reopened.Wakes != 0 || reopened.LastDrain != nil {
		t.Fatalf("B2C5: post-Reopen census = %+v, want Wakes=0 LastDrain=nil", reopened)
	}

	// Late completion from pre-Reopen generation MUST be ignored.
	now := time.Now().UTC()
	s.textureSourceSetRetire.recordDrain(staleGen, now, now, "end", 1, 1, 5, 5, nil)
	stillClean := s.TextureSourceSetRetireCensus()
	if stillClean.Wakes != 0 || stillClean.LastDrain != nil {
		t.Fatalf("B2C5: stale generation overwrote post-Reopen census: %+v", stillClean)
	}
}

func TestTextureSourceSetRetireCensusRedactionAndBounds(t *testing.T) {
	var st textureSourceSetRetireState
	gen := st.currentGen()
	now := time.Now().UTC()

	// Feed raw error string, secret IDs, SQL text, and >64 synthetic bad keys.
	spared := map[textureRetireSpareReason]int{
		textureRetireSpareDocTooLarge:      3,
		textureRetireSpareKeysNotValidated: 1,
		"ref_field_metadata_doc_id":        2,
		"secret_doc_12345_SELECT_FROM":     7,
		"obj:choir.source_ref:secret:999":  4,
	}
	for i := 0; i < 80; i++ {
		spared[textureRetireSpareReason(fmt.Sprintf("unknown_leak_%d", i))] = 1
	}
	st.recordDrain(gen, now, now.Add(time.Second), "SQL error: SELECT * FROM og_objects WHERE canonical_id='secret'", 2, 0, 10, 0, spared)

	got := st.censusSnapshot()
	if got == nil || got.Wakes != 1 || got.LastDrain == nil {
		t.Fatalf("B2C3: unexpected census: %+v", got)
	}
	if got.LastDrain.Stopped != "error" {
		t.Fatalf("B2C3: raw error stop string not coerced to 'error': %q", got.LastDrain.Stopped)
	}
	if len(got.LastDrain.Spared) > textureRetireCensusSparedMax {
		t.Fatalf("B2C3: Spared len=%d exceeds cap %d", len(got.LastDrain.Spared), textureRetireCensusSparedMax)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"SELECT", "og_objects", "secret", "canonical_id", "unknown_leak_"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("B2C3: census JSON leaked %q:\n%s", forbidden, raw)
		}
	}
	// Known closed-vocabulary reasons preserved; unknown ones folded into "other".
	byReason := map[string]int{}
	for _, item := range got.LastDrain.Spared {
		byReason[item.Reason] = item.Count
	}
	if byReason["doc_too_large"] != 3 || byReason["keys_not_validated"] != 1 || byReason["ref_field_metadata_doc_id"] != 2 {
		t.Fatalf("B2C3: valid reasons distorted: %v", byReason)
	}
	if byReason["other"] != 7+4+80 {
		t.Fatalf("B2C3: unknown reasons folded into other=%d, want %d", byReason["other"], 7+4+80)
	}
}

func TestTextureSourceSetRetireCensusConcurrentAccess(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "b2-race.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	ctx := context.Background()
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					c := s.TextureSourceSetRetireCensus()
					if c == nil {
						t.Errorf("B2C6: non-nil store returned nil census")
						return
					}
					if c.Wakes > 0 && c.LastDrain == nil {
						t.Errorf("B2C6: torn census: wakes=%d LastDrain=nil", c.Wakes)
						return
					}
				}
			}
		}()
	}
	for i := 0; i < 8; i++ {
		if _, _, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, nil); err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("drain %d: %v", i, err)
		}
	}
	close(stop)
	wg.Wait()

	final := s.TextureSourceSetRetireCensus()
	if final.Wakes != 8 || final.LastDrain == nil || final.LastDrain.Stopped != "no_tape" {
		t.Fatalf("B2C6: final census = %+v, want Wakes=8 stopped=no_tape", final)
	}
}

func TestTextureSourceSetRetireCensusResetPreservesPlanner(t *testing.T) {
	for _, skip := range []bool{false, true} {
		var st textureSourceSetRetireState
		st.add("spared")
		st.setCursor("doc", "revision")
		if skip {
			st.setCursorSkipDoc("doc")
		}
		doc, id, skipping, set := st.cursor()
		st.resetCensusForReopen()
		if d, i, s, ok := st.cursor(); d != doc || i != id || s != skipping || ok != set {
			t.Errorf("census reset changed planner cursor (skip=%v)", skip)
		}
		if _, ok := st.snapshot()["spared"]; !ok || len(st.order) != 1 || st.order[0] != "spared" {
			t.Errorf("census reset changed planner spares (skip=%v)", skip)
		}
	}
}

// Exercise overflow after sanitization, with and without an existing "other".
func TestTextureSourceSetRetireCensusAllowedOverflow(t *testing.T) {
	counts := map[textureRetireSpareReason]int{}
	for suffix := range allowedTextureRetireFieldSuffixes {
		for _, prefix := range []textureRetireSpareReason{textureRetireSpareRefFieldPrefix, textureRetireSpareEntityFieldPrefix} {
			counts[prefix+textureRetireSpareReason(suffix)] = 1
		}
	}
	n := len(counts)
	if n <= 64 {
		t.Fatal("fixture no longer exercises overflow")
	}
	for _, extra := range []int{0, 100} {
		if extra > 0 {
			counts["unknown"] = extra
		}
		got := boundedTextureRetireSpared(counts)
		total, other := 0, 0
		seen := map[string]bool{}
		for _, item := range got {
			if seen[item.Reason] {
				t.Fatalf("duplicate reason %q", item.Reason)
			}
			seen[item.Reason] = true
			total += item.Count
			if item.Reason == "other" {
				other = item.Count
			}
		}
		if len(got) > 64 || total != n+extra || other != total-(len(got)-1) || other <= extra {
			t.Fatalf("entries=%d total=%d other=%d inputs=%d extra=%d", len(got), total, other, n, extra)
		}
	}
}
