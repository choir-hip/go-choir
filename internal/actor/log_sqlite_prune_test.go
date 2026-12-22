package actor

// Processed-content pruning (PruneProcessedContent). Ways it can fail, written
// before the code:
//
//   - C1: a row is deleted, so a resend of the same update_id is delivered
//     again, or RedriveFamilyStatus counts a smaller family and re-mints a
//     consumed redrive id;
//   - C2: an unprocessed row, or one processed inside the retention age, loses
//     its content;
//   - C3: one call writes more than batchLimit rows, or a drain never ends;
//   - C4: rows that mature, or that lie behind an earlier batch, are never
//     reached by a later pass;
//   - C5: the drain ignores its context.

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func pruneSeed(t *testing.T, l *SQLiteLog, id string, processedAt time.Time) {
	t.Helper()
	ctx := context.Background()
	if _, err := l.Append(ctx, Update{UpdateID: id, ToAgentID: "a1", Content: "body-" + id, CreatedAt: time.Now().UTC().Add(-60 * 24 * time.Hour)}); err != nil {
		t.Fatalf("append %s: %v", id, err)
	}
	if processedAt.IsZero() {
		return
	}
	if _, err := l.db.ExecContext(ctx, `UPDATE actor_updates SET processed_at = ? WHERE update_id = ?`, processedAt.UTC(), id); err != nil {
		t.Fatalf("mark %s: %v", id, err)
	}
}

func contents(t *testing.T, l *SQLiteLog) map[string]string {
	t.Helper()
	rows, err := l.db.Query(`SELECT update_id, content FROM actor_updates`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, c string
		if err := rows.Scan(&id, &c); err != nil {
			t.Fatal(err)
		}
		out[id] = c
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPruneProcessedContentKeepsRowsDedupAndRedriveFamily(t *testing.T) {
	_, _, l := openLogReadPoolFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.Add(-8 * 24 * time.Hour)
	pruneSeed(t, l, "u1", old)
	pruneSeed(t, l, "u1#redrive-1", old)
	pruneSeed(t, l, "u1#redrive-2", time.Time{})
	pruneSeed(t, l, "u2", old)

	type family struct {
		size    int
		pending bool
	}
	status := func() map[string]family {
		out := map[string]family{}
		for _, id := range []string{"u1", "u2"} {
			size, pending, err := l.RedriveFamilyStatus(ctx, "a1", id)
			if err != nil {
				t.Fatal(err)
			}
			out[id] = family{size, pending}
		}
		return out
	}
	before := status()
	n, err := l.PruneProcessedContent(ctx, now.Add(-7*24*time.Hour), 100)
	if err != nil || n != 3 {
		t.Fatalf("prune = %d, %v; want 3", n, err)
	}
	for id, f := range status() {
		if f != before[id] {
			t.Fatalf("redrive family of %s: %+v before, %+v after", id, before[id], f)
		}
	}
	for _, id := range []string{"u1", "u1#redrive-1", "u2"} {
		appended, err := l.Append(ctx, Update{UpdateID: id, ToAgentID: "a1", Content: "resent", CreatedAt: now})
		if err != nil || appended {
			t.Fatalf("resend of pruned %s: appended=%v err=%v; the row must still deduplicate", id, appended, err)
		}
		if exists, processed, err := l.UpdateStatus(ctx, "a1", id); err != nil || !exists || !processed {
			t.Fatalf("status of %s: %v %v %v", id, exists, processed, err)
		}
		if got := contents(t, l)[id]; got != "" {
			t.Fatalf("%s content %q, want blank", id, got)
		}
	}
}

func TestPruneProcessedContentKeepsUnprocessedAndRecent(t *testing.T) {
	_, _, l := openLogReadPoolFixture(t)
	ctx := context.Background()
	cutoff := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	pruneSeed(t, l, "unprocessed", time.Time{})
	pruneSeed(t, l, "at-cutoff", cutoff)
	pruneSeed(t, l, "just-after", cutoff.Add(time.Nanosecond))
	pruneSeed(t, l, "recent", cutoff.Add(3*24*time.Hour))
	// Stored times are text: a whole second and a fraction of the same second
	// must compare as times.
	pruneSeed(t, l, "just-before", cutoff.Add(-time.Nanosecond))
	pruneSeed(t, l, "old", cutoff.Add(-30*24*time.Hour))

	if n, err := l.PruneProcessedContent(ctx, cutoff, 100); err != nil || n != 2 {
		t.Fatalf("prune = %d, %v; want 2", n, err)
	}
	got := contents(t, l)
	for id, want := range map[string]string{
		"unprocessed": "body-unprocessed", "at-cutoff": "body-at-cutoff",
		"just-after": "body-just-after", "recent": "body-recent",
		"just-before": "", "old": "",
	} {
		if got[id] != want {
			t.Fatalf("%s content %q, want %q", id, got[id], want)
		}
	}
	if backlog, err := l.Unprocessed(ctx, "a1"); err != nil || len(backlog) != 1 || backlog[0].Content != "body-unprocessed" {
		t.Fatalf("backlog after prune: %+v, %v", backlog, err)
	}
}

func TestPruneProcessedContentIsBoundedAndIdempotent(t *testing.T) {
	_, _, l := openLogReadPoolFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	cutoff := now.Add(-7 * 24 * time.Hour)
	for i := 0; i < 7; i++ {
		pruneSeed(t, l, fmt.Sprintf("u%d", i), now.Add(-10*24*time.Hour))
	}
	pruneSeed(t, l, "later", cutoff.Add(time.Hour))
	for i, want := range []int64{3, 3, 1, 0, 0} {
		n, err := l.PruneProcessedContent(ctx, cutoff, 3)
		if err != nil || n != want {
			t.Fatalf("call %d = %d, %v; want %d", i, n, err, want)
		}
	}
	// A row that matures behind the rows already walked is reached later.
	if n, err := l.PruneProcessedContent(ctx, cutoff.Add(2*time.Hour), 3); err != nil || n != 1 {
		t.Fatalf("matured row: %d, %v; want 1", n, err)
	}
	if _, err := l.PruneProcessedContent(ctx, cutoff, 0); err == nil {
		t.Fatal("a batch limit of 0 was accepted")
	}
}

func TestDrainProcessedContent(t *testing.T) {
	_, _, l := openLogReadPoolFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for i := 0; i < 10; i++ {
		pruneSeed(t, l, fmt.Sprintf("u%d", i), now.Add(-10*24*time.Hour))
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if n, err := l.DrainProcessedContent(cancelled, now.Add(-7*24*time.Hour), 3, time.Millisecond); err == nil || n != 0 {
		t.Fatalf("cancelled drain = %d, %v", n, err)
	}
	n, err := l.DrainProcessedContent(ctx, now.Add(-7*24*time.Hour), 3, time.Millisecond)
	if err != nil || n != 10 {
		t.Fatalf("drain = %d, %v; want 10", n, err)
	}
	for id, c := range contents(t, l) {
		if c != "" {
			t.Fatalf("%s not drained", id)
		}
	}
}
