package actor

import (
	"context"
	"strings"
	"testing"
	"time"
)

// RedriveFamilyStatus reads one update identity and its "#redrive-" family. It
// must return what the earlier OR/LIKE form meant (exact, case-sensitive, no
// wildcard reading of the identity) and must seek the primary key, never walk
// every processed row of the recipient.
func TestRedriveFamilyStatusExactFamily(t *testing.T) {
	ctx := context.Background()
	_, _, log := openLogReadPoolFixture(t)

	add := func(updateID, agentID string, processed bool) {
		t.Helper()
		if _, err := log.Append(ctx, Update{UpdateID: updateID, ToAgentID: agentID, CreatedAt: time.Now().UTC()}); err != nil {
			t.Fatalf("append %q: %v", updateID, err)
		}
		if processed {
			if _, err := log.db.ExecContext(ctx, `UPDATE actor_updates SET processed_at = ? WHERE update_id = ?`, time.Now().UTC(), updateID); err != nil {
				t.Fatalf("mark %q processed: %v", updateID, err)
			}
		}
	}
	add("u1", "a", true)
	add("u1#redrive-1", "a", true)
	add("u1#redrive-2", "a", false)
	add("u1#redrive-3", "other", false)
	// Neighbours of the range bounds and unrelated identities.
	add("u1#redrive", "a", false)
	add("u1#redrive.1", "a", false)
	add("u1#redrive,1", "a", false)
	add("u10", "a", false)
	add("u10#redrive-1", "a", false)
	add("U1#redrive-9", "a", false)
	// LIKE wildcards in an identity are literal characters.
	add("w_%", "a", true)
	add("wXY#redrive-1", "a", false)
	add("done", "a", true)
	add("done#redrive-1", "a", true)

	for _, tc := range []struct {
		agent, id string
		size      int
		pending   bool
	}{
		{"a", "u1", 3, true},
		{"other", "u1", 1, true},
		{"nobody", "u1", 0, false},
		{"a", "u1#redrive-1", 1, false},
		{"a", "w_%", 1, false},
		{"a", "done", 2, false},
		{"a", "missing", 0, false},
	} {
		size, pending, err := log.RedriveFamilyStatus(ctx, tc.agent, tc.id)
		if err != nil {
			t.Fatalf("family %s/%s: %v", tc.agent, tc.id, err)
		}
		if size != tc.size || pending != tc.pending {
			t.Errorf("family %s/%s = (%d, %v), want (%d, %v)", tc.agent, tc.id, size, pending, tc.size, tc.pending)
		}
	}
}

func TestRedriveFamilyStatusSeeksThePrimaryKey(t *testing.T) {
	ctx := context.Background()
	writeDB, _, _ := openLogReadPoolFixture(t)
	rows, err := writeDB.QueryContext(ctx, "EXPLAIN QUERY PLAN "+redriveFamilySQL, "u", "a", "u#redrive-", "u#redrive.", "a")
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer rows.Close()
	var searches int
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		t.Log(detail)
		if strings.Contains(detail, "SCAN actor_updates") {
			t.Errorf("plan scans actor_updates: %s", detail)
		}
		if strings.Contains(detail, "SEARCH actor_updates USING INDEX sqlite_autoindex_actor_updates_1 (update_id") {
			searches++
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if searches != 2 {
		t.Fatalf("primary-key seeks = %d, want 2 (exact identity and prefix range)", searches)
	}
}
