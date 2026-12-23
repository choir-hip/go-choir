package store

// Actor wake outbox retirement as a tape operation (actor_wake_retire.go).
// Failure list, written before the code:
//
//   - A1: a row that a production reader still needs is retired: an
//     unprojected wake of any age, a projected wake inside the 7-day window
//     (including one exactly at the cutoff), a wake with fate
//     dispatch_exhausted or interrupted_by_restart (ListExhaustedActorWakes
//     reads the former, the crash rule the latter), a tombstoned wake, or
//     another object kind with the same metadata shape;
//   - A2: a delivered, projected, no-fate wake older than 7 days is kept, or
//     its body survives the delete;
//   - A3: live apply and tape replay disagree about what was removed (the
//     emitter read the wall clock into the op, or the slice is not recorded
//     explicitly in the body), field for field or in the full witness;
//   - A4: an orphan row of og_key_index (actor_wake_outbox.projected) is left
//     behind after retirement, or ValidateDerivedKeys fails;
//   - A5: any slice/probe/row-bound query goes through a scan or sort instead
//     of idx_og_objects_actor_wake_outbox_updated;
//   - A6: the dry run deletes rows; an invalid body, unknown/other kind,
//     zero/reversed/over-a-day slice is accepted or reaches the tape; a v1
//     batch carries the op;
//   - A7: a store with no bound tape retires rows, which replay would not
//     see, or a nil store panics;
//   - A8: the emitter does not bound a dense slice at about 5,000 rows or
//     does not jump an empty gap between distant rows.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

const (
	actorWakeRetireTestOwner    = "owner-awr"
	actorWakeRetireTestComputer = "computer-awr"
)

// actorWakeRetireTestObject mints a real choir.actor_wake_outbox object through
// the lifecycle writer, then applies the test's projected/fate/tombstone state
// and timestamp.
func actorWakeRetireTestObject(t *testing.T, key string, at time.Time, projected bool, fate string, tombstone bool) objectgraph.Object {
	t.Helper()
	source := objectgraph.Object{
		OwnerID: actorWakeRetireTestOwner, ComputerID: actorWakeRetireTestComputer,
		CreatedAt: at, UpdatedAt: at,
	}
	_, obj, err := actorWakeOutbox(source, "src-"+key, "texture:doc-"+key, "traj-"+key, "agent-"+key,
		"coagent_result", "content-"+key, time.Time{}, "wake-"+key)
	if err != nil {
		t.Fatalf("mint actor wake %s: %v", key, err)
	}
	var meta map[string]any
	if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
		t.Fatal(err)
	}
	meta["projected"] = projected
	if fate != "" {
		meta["fate"] = fate
	}
	obj.Metadata, err = objectgraph.NormalizeMetadata(meta)
	if err != nil {
		t.Fatal(err)
	}
	obj.CreatedAt, obj.UpdatedAt, obj.Tombstone = at.UTC(), at.UTC(), tombstone
	obj.ContentHash = objectgraph.ContentHash(obj.ObjectKind, obj.Body, obj.Metadata)
	return obj
}

func actorWakeRetireOtherKindObject(t *testing.T, key string, at time.Time) objectgraph.Object {
	t.Helper()
	body := json.RawMessage(`{"note":"kept"}`)
	meta := json.RawMessage(`{"projected":true}`)
	obj := objectgraph.Object{
		CanonicalID: "obj:choir.note:" + actorWakeRetireTestOwner + ":" + key,
		ObjectKind:  "choir.note",
		OwnerID:     actorWakeRetireTestOwner,
		ComputerID:  actorWakeRetireTestComputer,
		ContentHash: objectgraph.ContentHash("choir.note", body, meta),
		Body:        body,
		Metadata:    meta,
		CreatedAt:   at.UTC(),
		UpdatedAt:   at.UTC(),
	}
	return obj
}

func actorWakeRetireObjectOp(t *testing.T, obj objectgraph.Object) computerevent.ProjectionOp {
	t.Helper()
	body, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	return computerevent.ProjectionOp{
		Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: body,
	}
}

func actorWakeRetireProjection(from, before time.Time) computerevent.ActorWakeRetireProjection {
	return computerevent.ActorWakeRetireProjection{
		ObjectKind:    computerevent.ActorWakeRetireKindOutbox,
		UpdatedFrom:   from.UTC().Format(time.RFC3339Nano),
		UpdatedBefore: before.UTC().Format(time.RFC3339Nano),
		Reason:        "test actor wake outbox retirement",
	}
}

func actorWakeRetireBody(t *testing.T, p computerevent.ActorWakeRetireProjection) json.RawMessage {
	t.Helper()
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func actorWakeRetireOp(t *testing.T, p computerevent.ActorWakeRetireProjection) computerevent.ProjectionOp {
	t.Helper()
	return computerevent.ProjectionOp{Kind: computerevent.ProjectionOpActorWakeRetire, Body: actorWakeRetireBody(t, p)}
}

// actorWakeRetireRowsSnapshot returns every stored field of every actor wake
// outbox row (header and body) as a sorted list of JSON-encoded rows, so two
// stores can be compared field for field.
func actorWakeRetireRowsSnapshot(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(),
		`SELECT CAST(h.canonical_id AS TEXT), CAST(h.object_kind AS TEXT), CAST(h.owner_id AS TEXT),
		        CAST(h.computer_id AS TEXT), CAST(h.version_id AS TEXT), CAST(h.content_hash AS TEXT),
		        CASE WHEN b.body IS NULL THEN '<nil>' ELSE hex(b.body) END,
		        CAST(h.metadata AS TEXT), CAST(h.created_at AS TEXT), CAST(h.updated_at AS TEXT),
		        CAST(h.tombstone AS TEXT), CAST(h.superseded_by AS TEXT),
		        COALESCE(CAST(h.og_rec_claim AS TEXT), '<nil>'), COALESCE(CAST(h.event_phase AS TEXT), '<nil>')
		   FROM og_objects h LEFT JOIN og_bodies b ON b.obj_id = h.obj_id
		  WHERE h.object_kind = ? ORDER BY h.canonical_id`, string(ogKindActorWakeOutbox))
	if err != nil {
		t.Fatalf("actor wake snapshot: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		fields := make([]sql.NullString, 14)
		ptrs := make([]any, len(fields))
		for i := range fields {
			ptrs[i] = &fields[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatalf("actor wake snapshot scan: %v", err)
		}
		vals := make([]string, len(fields))
		for i, f := range fields {
			if !f.Valid {
				vals[i] = "<null>"
			} else {
				vals[i] = f.String
			}
		}
		raw, err := json.Marshal(vals)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(raw))
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("actor wake snapshot rows: %v", err)
	}
	return out
}

func actorWakeRetireIDs(t *testing.T, s *Store) map[string]bool {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(),
		`SELECT canonical_id FROM og_objects WHERE object_kind = ? ORDER BY canonical_id`, string(ogKindActorWakeOutbox))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out[id] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func actorWakeRetireCount(t *testing.T, s *Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// A1, A2, A8: only delivered, projected, no-fate, non-tombstoned outbox rows
// older than 7 days go; unprojected rows, recent rows (including the exact
// cutoff), fated rows, tombstoned rows and other kinds stay. A dense slice is
// cut at actorWakeRetireMaxRows and a distant row is jumped to with MIN.
func TestActorWakeRetireKeepsUnprojectedFateAndRecentRows(t *testing.T) {
	withRetireKnobs(t)
	oldMax := actorWakeRetireMaxRows
	actorWakeRetireMaxRows = 2
	t.Cleanup(func() { actorWakeRetireMaxRows = oldMax })

	ctx := context.Background()
	h := newTapeHarness(t)
	now := time.Now().UTC()
	cutoff := now.Add(-7 * 24 * time.Hour)
	specs := []struct {
		key       string
		at        time.Time
		projected bool
		fate      string
		tombstone bool
		keep      bool
	}{
		{"keep-unprojected-old", now.Add(-30 * 24 * time.Hour), false, "", false, true},
		{"keep-unprojected-recent", now.Add(-time.Hour), false, "", false, true},
		{"keep-projected-recent", now.Add(-6 * 24 * time.Hour), true, "", false, true},
		{"keep-projected-at-cutoff", cutoff, true, "", false, true},
		{"retire-far-old", now.Add(-30 * 24 * time.Hour), true, "", false, false},
		{"retire-old-a", now.Add(-10 * 24 * time.Hour), true, "", false, false},
		{"retire-old-b", now.Add(-9*24*time.Hour - time.Hour), true, "", false, false},
		{"retire-old-c", now.Add(-8 * 24 * time.Hour), true, "", false, false},
		{"retire-just-past", cutoff.Add(-time.Nanosecond), true, "", false, false},
		{"keep-exhausted-old", now.Add(-30 * 24 * time.Hour), true, "dispatch_exhausted", false, true},
		{"keep-interrupted-old", now.Add(-30 * 24 * time.Hour), true, "interrupted_by_restart", false, true},
		{"keep-tombstone-old", now.Add(-8 * 24 * time.Hour), true, "", true, true},
	}
	keepIDs := map[string]bool{}
	retireIDs := map[string]bool{}
	ops := make([]computerevent.ProjectionOp, 0, len(specs)+1)
	for _, sp := range specs {
		obj := actorWakeRetireTestObject(t, sp.key, sp.at, sp.projected, sp.fate, sp.tombstone)
		if sp.keep {
			keepIDs[obj.CanonicalID] = true
		} else {
			retireIDs[obj.CanonicalID] = true
		}
		ops = append(ops, actorWakeRetireObjectOp(t, obj))
	}
	other := actorWakeRetireOtherKindObject(t, "same-shape", now.Add(-30*24*time.Hour))
	ops = append(ops, actorWakeRetireObjectOp(t, other))
	if err := h.store.AppendProjectionOps(ctx, ops); err != nil {
		t.Fatal(err)
	}
	before := actorWakeRetireIDs(t, h.store)
	for id := range keepIDs {
		if !before[id] {
			t.Fatalf("seeded row %s is missing", id)
		}
	}
	for id := range retireIDs {
		if !before[id] {
			t.Fatalf("seeded row %s is missing", id)
		}
	}

	appended, err := h.store.RetireActorWakeOutbox(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if appended < 2 {
		t.Fatalf("appended %d ops, want the dense slice cut into more than one op", appended)
	}
	after := actorWakeRetireIDs(t, h.store)
	for id := range keepIDs {
		if !after[id] {
			t.Errorf("row %s was retired but must stay", id)
		}
	}
	for id := range retireIDs {
		if after[id] {
			t.Errorf("row %s was kept but should be retired", id)
		}
	}
	if n := actorWakeRetireCount(t, h.store, `SELECT COUNT(*) FROM og_objects WHERE canonical_id = ?`, other.CanonicalID); n != 1 {
		t.Error("another object kind with the same metadata shape was retired")
	}
	if n := actorWakeRetireCount(t, h.store,
		`SELECT COUNT(*) FROM og_bodies b LEFT JOIN og_objects o ON o.obj_id = b.obj_id WHERE o.obj_id IS NULL`); n != 0 {
		t.Errorf("%d orphan og_bodies rows after retirement", n)
	}
	if n := actorWakeRetireCount(t, h.store, `SELECT COUNT(*) FROM og_objects WHERE object_kind = ? AND updated_at < ? AND json_valid(metadata) AND json_type(metadata, '$.projected') = 'true' AND json_extract(metadata, '$.fate') IS NULL AND tombstone = 0`, string(ogKindActorWakeOutbox), cutoff); n != 0 {
		t.Errorf("%d retired candidates remain", n)
	}

	// Every recorded op is valid and covers a slice inside the 7-day boundary.
	sawOp := false
	for _, op := range h.tapeOps() {
		if op.Kind != computerevent.ProjectionOpActorWakeRetire {
			continue
		}
		sawOp = true
		p, err := computerevent.DecodeActorWakeRetire(op.Body)
		if err != nil {
			t.Fatalf("recorded op is invalid: %v", err)
		}
		from, before, err := p.Slice()
		if err != nil || !before.After(from) || before.Sub(cutoff) > 0 {
			t.Errorf("recorded op slice [%s,%s) is outside the cutoff", p.UpdatedFrom, p.UpdatedBefore)
		}
	}
	if !sawOp {
		t.Fatal("no actor wake retire op reached the tape")
	}

	// A second pass finds nothing and appends nothing.
	tapeBefore := len(h.tape.snapshot())
	appended, err = h.store.RetireActorWakeOutbox(ctx, now)
	if err != nil || appended != 0 || len(h.tape.snapshot()) != tapeBefore {
		t.Fatalf("second pass appended %d ops (%v), tape %d -> %d", appended, err, tapeBefore, len(h.tape.snapshot()))
	}

	// Unprojected rows of any age and fated rows still read.
	wakes, err := h.store.ListUnprojectedActorWakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(wakes) != 2 {
		t.Fatalf("ListUnprojectedActorWakes returned %d rows, want 2", len(wakes))
	}
	exhausted, err := h.store.ListExhaustedActorWakes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(exhausted) != 1 {
		t.Fatalf("ListExhaustedActorWakes returned %d rows, want 1", len(exhausted))
	}
}

// A3: live apply and tape replay leave the same actor wake rows field for
// field and the same full store witness.
func TestActorWakeRetireReplayEqualsLive(t *testing.T) {
	withRetireKnobs(t)
	oldMax := actorWakeRetireMaxRows
	actorWakeRetireMaxRows = 2
	t.Cleanup(func() { actorWakeRetireMaxRows = oldMax })

	ctx := context.Background()
	h := newWebCaptureReplayHarness(t, "computer-awr-replay")
	s := h.live
	now := time.Now().UTC()
	var seed []computerevent.ProjectionOp
	var retired []string
	var kept []string
	for i, sp := range []struct {
		key       string
		at        time.Time
		projected bool
		fate      string
	}{
		{"keep-open-old", now.Add(-30 * 24 * time.Hour), false, ""},
		{"keep-projected-recent", now.Add(-3 * 24 * time.Hour), true, ""},
		{"keep-exhausted", now.Add(-20 * 24 * time.Hour), true, "dispatch_exhausted"},
		{"keep-interrupted", now.Add(-20 * 24 * time.Hour), true, "interrupted_by_restart"},
		{"retire-1", now.Add(-20 * 24 * time.Hour), true, ""},
		{"retire-2", now.Add(-12 * 24 * time.Hour), true, ""},
		{"retire-3", now.Add(-9 * 24 * time.Hour), true, ""},
		{"retire-4", now.Add(-8 * 24 * time.Hour), true, ""},
		{"retire-5", now.Add(-7*24*time.Hour - time.Hour), true, ""},
	} {
		obj := actorWakeRetireTestObject(t, fmt.Sprintf("%s-%d", sp.key, i), sp.at, sp.projected, sp.fate, false)
		seed = append(seed, actorWakeRetireObjectOp(t, obj))
		if sp.projected && sp.fate == "" && sp.at.Before(now.Add(-7*24*time.Hour)) {
			retired = append(retired, obj.CanonicalID)
		} else {
			kept = append(kept, obj.CanonicalID)
		}
	}
	if err := s.AppendProjectionOps(ctx, seed); err != nil {
		t.Fatal(err)
	}
	appended, err := s.RetireActorWakeOutbox(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if appended < 2 {
		t.Fatalf("appended %d ops, want the dense slices cut", appended)
	}

	replay := openProjectStore(t)
	if err := h.appender.ReconstructInto(ctx, replay); err != nil {
		t.Fatalf("replay tape: %v", err)
	}
	liveRows := actorWakeRetireRowsSnapshot(t, s)
	replayRows := actorWakeRetireRowsSnapshot(t, replay)
	if !reflect.DeepEqual(liveRows, replayRows) {
		t.Fatalf("actor wake rows differ:\nlive   %v\nreplay %v", liveRows, replayRows)
	}
	liveIDs := actorWakeRetireIDs(t, s)
	for _, id := range retired {
		if liveIDs[id] || actorWakeRetireIDs(t, replay)[id] {
			t.Errorf("retired row %s survived live or replay", id)
		}
	}
	for _, id := range kept {
		if !liveIDs[id] || !actorWakeRetireIDs(t, replay)[id] {
			t.Errorf("kept row %s is missing live or on replay", id)
		}
	}

	liveWitness, replayWitness := textureReplayWitness(t, s), textureReplayWitness(t, replay)
	if liveWitness.SchemaHash != replayWitness.SchemaHash || liveWitness.ContentRoot != replayWitness.ContentRoot ||
		!reflect.DeepEqual(liveWitness.Tables, replayWitness.Tables) || !reflect.DeepEqual(liveWitness.TableSchemas, replayWitness.TableSchemas) {
		var differing []string
		for name, want := range liveWitness.Tables {
			if got := replayWitness.Tables[name]; got != want {
				differing = append(differing, name)
			}
		}
		for name, want := range liveWitness.TableSchemas {
			if got := replayWitness.TableSchemas[name]; got != want {
				differing = append(differing, name+"(schema)")
			}
		}
		t.Fatalf("store witness differs: live schema/root %s/%s replay %s/%s differing %v",
			liveWitness.SchemaHash, liveWitness.ContentRoot, replayWitness.SchemaHash, replayWitness.ContentRoot, differing)
	}
}

// A4: retiring an outbox row drops its actor_wake_outbox.projected derived key
// (zero orphans) and a validation pass still passes.
func TestActorWakeRetireDropsDerivedKeysAndValidates(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	h := newTapeHarness(t)
	now := time.Now().UTC()
	var ops []computerevent.ProjectionOp
	var retired []string
	var kept []string
	for i := 0; i < 6; i++ {
		at := now.Add(-8 * 24 * time.Hour)
		projected, fate := true, ""
		switch i {
		case 1, 3:
			at = now.Add(-20 * 24 * time.Hour)
			projected = false
		case 4:
			fate = "dispatch_exhausted"
		case 5:
			fate = "interrupted_by_restart"
		}
		obj := actorWakeRetireTestObject(t, fmt.Sprintf("key-%d", i), at, projected, fate, false)
		ops = append(ops, actorWakeRetireObjectOp(t, obj))
		if projected && fate == "" {
			retired = append(retired, obj.CanonicalID)
		} else {
			kept = append(kept, obj.CanonicalID)
		}
	}

	if err := h.store.AppendProjectionOps(ctx, ops); err != nil {
		t.Fatal(err)
	}
	totalKeyed := actorWakeRetireCount(t, h.store,
		`SELECT COUNT(*) FROM og_key_index WHERE key_name = ?`, objectgraph.KeyActorWakeOutboxProjected)
	if totalKeyed != len(ops) {
		t.Fatalf("seeded %d derived keys, want %d", totalKeyed, len(ops))
	}
	if err := h.store.ValidateDerivedKeys(ctx, objectgraph.DerivedKeyValidation{PageSize: 16}); err != nil {
		t.Fatalf("ValidateDerivedKeys before retirement: %v", err)
	}

	appended, err := h.store.RetireActorWakeOutbox(ctx, now)
	if err != nil || appended == 0 {
		t.Fatalf("RetireActorWakeOutbox = %d, %v", appended, err)
	}
	if len(retired) == 0 {
		t.Fatal("fixture retired no rows")
	}
	for _, id := range retired {
		if n := actorWakeRetireCount(t, h.store,
			`SELECT COUNT(*) FROM og_key_index WHERE canonical_id = ? AND key_name = ?`,
			id, objectgraph.KeyActorWakeOutboxProjected); n != 0 {
			t.Errorf("retired row %s left %d derived key rows", id, n)
		}
	}
	for _, id := range kept {
		if n := actorWakeRetireCount(t, h.store,
			`SELECT COUNT(*) FROM og_key_index WHERE canonical_id = ? AND key_name = ?`,
			id, objectgraph.KeyActorWakeOutboxProjected); n != 1 {
			t.Errorf("kept row %s has %d derived key rows, want 1", id, n)
		}
	}
	// Derived-key mark, cursor and full-pass sentinel rows live in og_key_index
	// with canonical_id '' or 'og_key_index/cursor'; exclude them from the
	// orphan check.
	if n := actorWakeRetireCount(t, h.store,
		`SELECT COUNT(*) FROM og_key_index WHERE key_name = ? AND canonical_id NOT IN ('', 'og_key_index/cursor') AND canonical_id NOT IN (SELECT canonical_id FROM og_objects)`,
		objectgraph.KeyActorWakeOutboxProjected); n != 0 {
		t.Errorf("%d orphan actor_wake_outbox.projected keys remain", n)
	}
	if n := actorWakeRetireCount(t, h.store,
		`SELECT COUNT(*) FROM og_key_index k LEFT JOIN og_objects o ON o.canonical_id = k.canonical_id WHERE o.canonical_id IS NULL AND k.canonical_id NOT IN ('', 'og_key_index/cursor')`); n != 0 {
		t.Errorf("%d orphan og_key_index rows remain", n)
	}
	if err := h.store.ValidateDerivedKeys(ctx, objectgraph.DerivedKeyValidation{PageSize: 16}); err != nil {
		t.Fatalf("ValidateDerivedKeys after retirement: %v", err)
	}
}

// A5: the slice select, EXISTS probe, row-bound cut and MIN gap jump all read
// idx_og_objects_actor_wake_outbox_updated, not a scan or sort.
func TestActorWakeRetirePlanUsesPartialIndex(t *testing.T) {
	s, _ := vocabUpcastOpenStore(t, "awr-plan")
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	before := from.Add(time.Hour)
	where := actorWakeRetireSliceWhere()
	args := []any{from, before}
	cases := []struct {
		name string
		sql  string
		args []any
	}{
		{"select", `SELECT canonical_id FROM ` + actorWakeRetireTable + ` WHERE ` + where + ` ORDER BY updated_at ASC, canonical_id ASC LIMIT ?`, append(append([]any{}, args...), actorWakeRetireMaxRows)},
		{"exists", `SELECT 1 FROM ` + actorWakeRetireTable + ` WHERE ` + where + ` LIMIT 1`, args},
		{"row bound", `SELECT updated_at FROM ` + actorWakeRetireTable + ` WHERE ` + where + ` ORDER BY updated_at LIMIT 1 OFFSET ?`, append(append([]any{}, args...), actorWakeRetireMaxRows)},
		{"oldest", `SELECT MIN(updated_at) FROM ` + actorWakeRetireTable + ` WHERE object_kind = '` + actorWakeRetireKind + `' AND tombstone = 0 AND updated_at < ? AND ` + actorWakeRetireRowPredicate, []any{before}},
		{"next", `SELECT MIN(updated_at) FROM ` + actorWakeRetireTable + ` WHERE ` + where, args},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := s.db.Query(`EXPLAIN QUERY PLAN `+tc.sql, tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var plan []string
			for rows.Next() {
				var id, parent, unused int
				var detail string
				if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
					t.Fatal(err)
				}
				plan = append(plan, detail)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			text := strings.Join(plan, " | ")
			t.Logf("plan: %s", text)
			if !strings.Contains(text, objectgraph.ActorWakeOutboxRetireIndex) {
				t.Errorf("the plan does not use %s: %s", objectgraph.ActorWakeOutboxRetireIndex, text)
			}
			if strings.Contains(strings.ToUpper(text), "TEMP B-TREE") {
				t.Errorf("the plan sorts: %s", text)
			}
		})
	}
}

// A6: the dry run validates and deletes nothing; invalid bodies, kinds and
// slices are refused and never reach the tape; a v1 batch refuses the op.
func TestActorWakeRetireDryRunAndRefusals(t *testing.T) {
	ctx := context.Background()
	h := newTapeHarness(t)
	now := time.Now().UTC()
	old := now.Add(-8 * 24 * time.Hour)
	obj := actorWakeRetireTestObject(t, "dry-run-old", old, true, "", false)
	if err := h.store.AppendProjectionOps(ctx, []computerevent.ProjectionOp{actorWakeRetireObjectOp(t, obj)}); err != nil {
		t.Fatal(err)
	}
	beforeRows := actorWakeRetireRowsSnapshot(t, h.store)
	valid := actorWakeRetireProjection(old.Add(-time.Hour), old.Add(time.Hour))
	batch := &computerevent.ProjectionBatch{
		Version: computerevent.ProjectionBatchV2, ProjectorVersion: computerevent.ProjectorVersionV2,
		ComputerID: h.computerID, EventID: "dry-awr",
		Ops: []computerevent.ProjectionOp{actorWakeRetireOp(t, valid)},
	}
	timed := computerevent.WithEventOccurredAt(ctx, now)
	if err := h.store.DryRunProjectionBatch(ctx, h.computerID, batch); err == nil || !errors.Is(err, computerevent.ErrProjectionBatchInvalid) {
		t.Fatalf("dry run without event occurred_at = %v, want ErrProjectionBatchInvalid", err)
	}
	if err := h.store.DryRunProjectionBatch(timed, h.computerID, batch); err != nil {
		t.Fatalf("dry run of a valid op: %v", err)
	}
	if after := actorWakeRetireRowsSnapshot(t, h.store); !reflect.DeepEqual(beforeRows, after) {
		t.Fatalf("the dry run removed rows:\nbefore %v\nafter  %v", beforeRows, after)
	}

	tapeBefore := len(h.tape.snapshot())
	cases := map[string]func(p *computerevent.ActorWakeRetireProjection){
		"no object kind":    func(p *computerevent.ActorWakeRetireProjection) { p.ObjectKind = "" },
		"other object kind": func(p *computerevent.ActorWakeRetireProjection) { p.ObjectKind = "choir.event" },
		"missing from":      func(p *computerevent.ActorWakeRetireProjection) { p.UpdatedFrom = "" },
		"missing before":    func(p *computerevent.ActorWakeRetireProjection) { p.UpdatedBefore = "" },
		"zero from":         func(p *computerevent.ActorWakeRetireProjection) { p.UpdatedFrom = time.Time{}.Format(time.RFC3339Nano) },
		"zero before": func(p *computerevent.ActorWakeRetireProjection) {
			p.UpdatedBefore = time.Time{}.Format(time.RFC3339Nano)
		},
		"garbled from": func(p *computerevent.ActorWakeRetireProjection) { p.UpdatedFrom = "yesterday" },
		"empty slice":  func(p *computerevent.ActorWakeRetireProjection) { p.UpdatedFrom = p.UpdatedBefore },
		"reversed slice": func(p *computerevent.ActorWakeRetireProjection) {
			p.UpdatedFrom, p.UpdatedBefore = p.UpdatedBefore, p.UpdatedFrom
		},
		"slice over a day": func(p *computerevent.ActorWakeRetireProjection) {
			p.UpdatedFrom = old.Add(-24*time.Hour - time.Second).UTC().Format(time.RFC3339Nano)
			p.UpdatedBefore = old.Add(time.Second).UTC().Format(time.RFC3339Nano)
		},
		"negative max rows": func(p *computerevent.ActorWakeRetireProjection) { p.MaxRows = -1 },
		"max rows over cap": func(p *computerevent.ActorWakeRetireProjection) {
			p.MaxRows = computerevent.ActorWakeRetireMaxRows + 1
		},
	}
	for name, mutate := range cases {
		p := valid
		mutate(&p)
		if err := p.Validate(); err == nil {
			t.Errorf("%s: Validate accepted the body", name)
		}
		err := h.store.AppendProjectionOps(ctx, []computerevent.ProjectionOp{actorWakeRetireOp(t, p)})
		if err == nil {
			t.Errorf("%s: the append was accepted", name)
		} else if !errors.Is(err, computerevent.ErrBatchRefused) && !errors.Is(err, computerevent.ErrProjectionBatchInvalid) {
			t.Errorf("%s: unexpected error class: %v", name, err)
		}
	}
	badBatch := &computerevent.ProjectionBatch{
		Version: computerevent.ProjectionBatchV2, ProjectorVersion: computerevent.ProjectorVersionV2,
		ComputerID: h.computerID, EventID: "dry-awr-bad",
		Ops: []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpActorWakeRetire, Body: json.RawMessage(`not json`)}},
	}
	if err := h.store.DryRunProjectionBatch(ctx, h.computerID, badBatch); err == nil {
		t.Error("the dry run accepted an invalid body")
	}
	if err := h.store.AppendProjectionOps(ctx, badBatch.Ops); err == nil {
		t.Error("a body that is not JSON was accepted")
	}
	v1 := computerevent.ProjectionBatch{
		Version: computerevent.ProjectionBatchV1, ProjectorVersion: computerevent.ProjectorVersionV1,
		ComputerID: "c", EventID: "e", Ops: []computerevent.ProjectionOp{actorWakeRetireOp(t, valid)},
	}
	if err := v1.Validate(); err == nil {
		t.Error("a v1 batch carrying an actor wake retire op validated")
	}
	// Exactly 24 hours is a valid slice.
	day := actorWakeRetireProjection(old, old.Add(24*time.Hour))
	if err := day.Validate(); err != nil {
		t.Errorf("a 24-hour slice was refused: %v", err)
	}
	if got := day.EffectiveMaxRows(); got != computerevent.ActorWakeRetireMaxRows {
		t.Errorf("omitted max_rows applies %d, want %d", got, computerevent.ActorWakeRetireMaxRows)
	}
	bounded := actorWakeRetireProjection(old, old.Add(24*time.Hour))
	bounded.MaxRows = 10
	if err := bounded.Validate(); err != nil {
		t.Errorf("max_rows 10 was refused: %v", err)
	}
	if got := bounded.EffectiveMaxRows(); got != 10 {
		t.Errorf("max_rows 10 applies %d, want 10", got)
	}
	bounded.MaxRows = computerevent.ActorWakeRetireMaxRows
	if err := bounded.Validate(); err != nil {
		t.Errorf("max_rows at the cap was refused: %v", err)
	}
	if got := len(h.tape.snapshot()); got != tapeBefore {
		t.Fatalf("a refused op reached the tape: %d events, was %d", got, tapeBefore)
	}
	if after := actorWakeRetireRowsSnapshot(t, h.store); !reflect.DeepEqual(beforeRows, after) {
		t.Fatalf("a refused op changed rows:\nbefore %v\nafter  %v", beforeRows, after)
	}
}

// A7: a store with no bound projection tape retires nothing; a nil store
// returns without panicking.
func TestActorWakeRetireTapeLessStoreNoOps(t *testing.T) {
	s, _ := vocabUpcastOpenStore(t, "awr-unbound")
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	old := now.Add(-30 * 24 * time.Hour)
	obj := actorWakeRetireTestObject(t, "unbound-old", old, true, "", false)
	projectAt(t, s, 2, actorWakeRetireObjectOp(t, obj))
	before := actorWakeRetireRowsSnapshot(t, s)
	ops, err := s.RetireActorWakeOutbox(context.Background(), now)
	if err != nil || ops != 0 {
		t.Fatalf("unbound store: ops=%d err=%v, want 0, nil", ops, err)
	}
	if after := actorWakeRetireRowsSnapshot(t, s); !reflect.DeepEqual(before, after) {
		t.Fatalf("an unbound store retired rows:\nbefore %v\nafter  %v", before, after)
	}
	var nilStore *Store
	if ops, err := nilStore.RetireActorWakeOutbox(context.Background(), now); err != nil || ops != 0 {
		t.Fatalf("nil store: ops=%d err=%v, want 0, nil", ops, err)
	}
}

// Finding #1 / A8 regression: when more delivered rows than one op's MaxRows
// share one EXACT updated_at, the emitter splits them across bounded ops
// (10 + 10 + 5 for 25 tied rows at MaxRows 10), every op records its MaxRows
// bound, no single transaction deletes more than 10 rows, and live apply
// equals tape replay field for field and in the full store witness.
func TestActorWakeRetireDenseTimestampTieSplitsAcrossBoundedOps(t *testing.T) {
	withRetireKnobs(t)
	oldMax := actorWakeRetireMaxRows
	actorWakeRetireMaxRows = 10
	t.Cleanup(func() { actorWakeRetireMaxRows = oldMax })

	ctx := context.Background()
	h := newWebCaptureReplayHarness(t, "computer-awr-ties")
	s := h.live
	now := time.Now().UTC()
	tiedAt := now.Add(-30 * 24 * time.Hour).Truncate(time.Microsecond).UTC()
	seedOps := make([]computerevent.ProjectionOp, 0, 25)
	tiedIDs := make([]string, 0, 25)
	for i := 0; i < 25; i++ {
		obj := actorWakeRetireTestObject(t, fmt.Sprintf("tie-%02d", i), tiedAt, true, "", false)
		tiedIDs = append(tiedIDs, obj.CanonicalID)
		seedOps = append(seedOps, actorWakeRetireObjectOp(t, obj))
	}
	if err := s.AppendProjectionOps(ctx, seedOps); err != nil {
		t.Fatal(err)
	}
	if n := actorWakeRetireCount(t, s, `SELECT COUNT(DISTINCT updated_at) FROM og_objects WHERE object_kind = ? AND updated_at < ?`, string(ogKindActorWakeOutbox), now.Add(-7*24*time.Hour)); n != 1 {
		t.Fatalf("seeded rows have %d distinct updated_at values, want 1 tie", n)
	}
	if n := actorWakeRetireCount(t, s, `SELECT COUNT(*) FROM og_objects WHERE object_kind = ?`, string(ogKindActorWakeOutbox)); n != 25 {
		t.Fatalf("seeded %d outbox rows, want 25", n)
	}

	appended, err := s.RetireActorWakeOutbox(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if appended != 3 {
		t.Fatalf("RetireActorWakeOutbox appended %d ops, want 3 (10 + 10 + 5 tied rows)", appended)
	}
	liveIDs := actorWakeRetireIDs(t, s)
	for _, id := range tiedIDs {
		if liveIDs[id] {
			t.Errorf("tied row %s survived live retirement", id)
		}
	}
	if len(liveIDs) != 0 {
		t.Fatalf("%d actor wake outbox rows remain live, want 0", len(liveIDs))
	}

	replay := openProjectStore(t)
	if err := h.appender.ReconstructInto(ctx, replay); err != nil {
		t.Fatalf("replay tape: %v", err)
	}
	liveRows := actorWakeRetireRowsSnapshot(t, s)
	replayRows := actorWakeRetireRowsSnapshot(t, replay)
	if !reflect.DeepEqual(liveRows, replayRows) {
		t.Fatalf("actor wake rows differ:\nlive   %v\nreplay %v", liveRows, replayRows)
	}
	if replayIDs := actorWakeRetireIDs(t, replay); len(replayIDs) != 0 {
		t.Fatalf("%d actor wake outbox rows remain on replay, want 0", len(replayIDs))
	}
	liveWitness, replayWitness := textureReplayWitness(t, s), textureReplayWitness(t, replay)
	if liveWitness.SchemaHash != replayWitness.SchemaHash || liveWitness.ContentRoot != replayWitness.ContentRoot ||
		!reflect.DeepEqual(liveWitness.Tables, replayWitness.Tables) || !reflect.DeepEqual(liveWitness.TableSchemas, replayWitness.TableSchemas) {
		var differing []string
		for name, want := range liveWitness.Tables {
			if got := replayWitness.Tables[name]; got != want {
				differing = append(differing, name)
			}
		}
		for name, want := range liveWitness.TableSchemas {
			if got := replayWitness.TableSchemas[name]; got != want {
				differing = append(differing, name+"(schema)")
			}
		}
		t.Fatalf("store witness differs: live schema/root %s/%s replay %s/%s differing %v",
			liveWitness.SchemaHash, liveWitness.ContentRoot, replayWitness.SchemaHash, replayWitness.ContentRoot, differing)
	}
}

// Finding #1 / A8 regression on a recording tape: 25 tied rows at MaxRows 10
// are three recorded ops whose bodies each carry max_rows 10 and the same
// slice, and with one op per pass the store deletes exactly 10, then 10, then
// 5 rows, so no transaction deletes more than MaxRows.
func TestActorWakeRetireDenseTimestampTieRecordsMaxRowsAndPerOpLimit(t *testing.T) {
	withRetireKnobs(t)
	oldMax, oldOps := actorWakeRetireMaxRows, actorWakeRetireMaxOps
	actorWakeRetireMaxRows, actorWakeRetireMaxOps = 10, 1
	t.Cleanup(func() { actorWakeRetireMaxRows, actorWakeRetireMaxOps = oldMax, oldOps })

	ctx := context.Background()
	h := newTapeHarness(t)
	now := time.Now().UTC()
	tiedAt := now.Add(-30 * 24 * time.Hour).Truncate(time.Microsecond).UTC()
	seedOps := make([]computerevent.ProjectionOp, 0, 25)
	for i := 0; i < 25; i++ {
		obj := actorWakeRetireTestObject(t, fmt.Sprintf("tie-%02d", i), tiedAt, true, "", false)
		seedOps = append(seedOps, actorWakeRetireObjectOp(t, obj))
	}
	if err := h.store.AppendProjectionOps(ctx, seedOps); err != nil {
		t.Fatal(err)
	}
	for i, remaining := range []int{15, 5, 0} {
		appended, err := h.store.RetireActorWakeOutbox(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		if appended != 1 {
			t.Fatalf("pass %d appended %d ops, want 1 (one bounded op per pass)", i+1, appended)
		}
		got := actorWakeRetireCount(t, h.store, `SELECT COUNT(*) FROM og_objects WHERE object_kind = ?`, string(ogKindActorWakeOutbox))
		if got != remaining {
			t.Fatalf("after pass %d %d rows remain, want %d (at most MaxRows deleted per transaction)", i+1, got, remaining)
		}
	}
	if appended, err := h.store.RetireActorWakeOutbox(ctx, now); err != nil || appended != 0 {
		t.Fatalf("drained pass appended %d ops (%v), want 0, nil", appended, err)
	}

	var retireOps []computerevent.ActorWakeRetireProjection
	for _, rec := range h.tape.snapshot() {
		for _, op := range h.tape.batchOps(t, rec) {
			if op.Kind != computerevent.ProjectionOpActorWakeRetire {
				continue
			}
			p, err := computerevent.DecodeActorWakeRetire(op.Body)
			if err != nil {
				t.Fatalf("recorded actor wake retire op is invalid: %v", err)
			}
			retireOps = append(retireOps, p)
		}
	}
	if len(retireOps) != 3 {
		t.Fatalf("recorded %d actor wake retire ops, want 3", len(retireOps))
	}
	for i, p := range retireOps {
		if p.MaxRows != 10 || p.EffectiveMaxRows() != 10 {
			t.Errorf("op %d max_rows = %d (effective %d), want 10", i, p.MaxRows, p.EffectiveMaxRows())
		}
		from, before, err := p.Slice()
		if err != nil {
			t.Fatal(err)
		}
		if !from.Equal(tiedAt) || !before.Equal(tiedAt.Add(24*time.Hour)) {
			t.Errorf("op %d slice = [%s,%s), want [%s,%s)", i, from.Format(time.RFC3339Nano), before.Format(time.RFC3339Nano),
				tiedAt.Format(time.RFC3339Nano), tiedAt.Add(24*time.Hour).Format(time.RFC3339Nano))
		}
	}
}

// tapeRecorderHead reports the canonical tape head as seen by the recorder:
// event count, sequence, event id and digest of the last accepted event.
func tapeRecorderHead(t *testing.T, c *tapeRecorder) string {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.events) == 0 {
		return "empty"
	}
	req := c.events[len(c.events)-1].Request
	return fmt.Sprintf("%d|%d|%s|%s", len(c.events), req.Event.Sequence, req.Event.EventID, req.EventDigest)
}

// Finding #2 regression (rev 2): a retire op whose updated_before is inside
// the 7-day retention window of the prepared event's occurred_at is refused
// BEFORE the canonical CAS with ErrProjectionBatchInvalid. The tape head is
// unchanged, no outbox row or derived key is dropped, a missing/zero
// occurred_at is refused closed both pre-CAS and in the apply guard, and a
// subsequent valid append plus full tape replay succeed cleanly (the refusal
// never seals poison onto the tape).
func TestActorWakeRetireRefusesSliceInsideRetentionWindow(t *testing.T) {
	withRetireKnobs(t)
	ctx := context.Background()
	const computerID = "computer-awr-retention"
	h := newWebCaptureReplayHarness(t, computerID)
	s := h.live
	now := time.Now().UTC()
	insideAt := now.Add(-6*24*time.Hour - time.Hour).Truncate(time.Microsecond).UTC()
	oldAt := now.Add(-30 * 24 * time.Hour).Truncate(time.Microsecond).UTC()
	inside := actorWakeRetireTestObject(t, "within-retention-window", insideAt, true, "", false)
	old := actorWakeRetireTestObject(t, "past-retention-window", oldAt, true, "", false)
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{
		actorWakeRetireObjectOp(t, inside),
		actorWakeRetireObjectOp(t, old),
	}); err != nil {
		t.Fatal(err)
	}
	beforeRows := actorWakeRetireRowsSnapshot(t, s)
	beforeKeys := actorWakeRetireCount(t, s, `SELECT COUNT(*) FROM og_key_index WHERE key_name = ?`, objectgraph.KeyActorWakeOutboxProjected)
	if beforeKeys < 2 {
		t.Fatalf("seeded rows have %d actor_wake_outbox.projected derived keys, want at least 2", beforeKeys)
	}
	headBefore, err := s.Head(ctx, computerID)
	if err != nil || headBefore == nil {
		t.Fatalf("head before refusals: %+v, %v", headBefore, err)
	}
	tapeBefore := tapeRecorderHead(t, h.cas)

	assertUnchanged := func(stage string) {
		t.Helper()
		if afterRows := actorWakeRetireRowsSnapshot(t, s); !reflect.DeepEqual(beforeRows, afterRows) {
			t.Fatalf("%s: a refused retire op changed rows:\nbefore %v\nafter  %v", stage, beforeRows, afterRows)
		}
		if afterKeys := actorWakeRetireCount(t, s, `SELECT COUNT(*) FROM og_key_index WHERE key_name = ?`, objectgraph.KeyActorWakeOutboxProjected); afterKeys != beforeKeys {
			t.Errorf("%s: a refused retire op dropped derived keys: %d -> %d", stage, beforeKeys, afterKeys)
		}
		headAfter, herr := s.Head(ctx, computerID)
		if herr != nil || headAfter == nil {
			t.Fatalf("%s: head after refusal: %+v, %v", stage, headAfter, herr)
		}
		if *headAfter != *headBefore {
			t.Fatalf("%s: local projection head changed on refusal: before %+v after %+v", stage, *headBefore, *headAfter)
		}
		if tapeAfter := tapeRecorderHead(t, h.cas); tapeAfter != tapeBefore {
			t.Fatalf("%s: tape head changed on refusal: before %s after %s", stage, tapeBefore, tapeAfter)
		}
	}

	p := actorWakeRetireProjection(insideAt, insideAt.Add(time.Hour))
	if err := p.Validate(); err != nil {
		t.Fatalf("test op body is invalid: %v", err)
	}
	err = s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{actorWakeRetireOp(t, p)})
	if err == nil {
		t.Fatal("a retire op inside the retention window was accepted")
	}
	if !errors.Is(err, computerevent.ErrProjectionBatchInvalid) {
		t.Fatalf("retire op inside the retention window: err = %v, want ErrProjectionBatchInvalid", err)
	}
	if !strings.Contains(err.Error(), "within retention window") {
		t.Errorf("refusal does not explain the retention window: %v", err)
	}
	assertUnchanged("retention window")

	// Missing and zero occurred_at must refuse closed, never bypass the
	// retention age check.
	valid := actorWakeRetireProjection(oldAt, oldAt.Add(time.Hour))
	for _, occurredAt := range []string{"", time.Time{}.Format(time.RFC3339Nano)} {
		eventID, idErr := computerevent.NewEventID()
		if idErr != nil {
			t.Fatal(idErr)
		}
		event := computerevent.Event{
			SchemaVersion:  computerevent.SchemaVersionV1,
			EventID:        eventID,
			ComputerID:     computerID,
			EventKind:      computerevent.EventProjectionBatchRecorded,
			OccurredAt:     occurredAt,
			IdempotencyKey: "idem-" + eventID,
			ActorProfile:   "trusted-core",
			AuthorityRef:   "authority:test",
			PrivacyClass:   "owner",
			ReducerVersion: computerevent.ReducerVersionV1,
		}
		payload, merr := json.Marshal(computerevent.ProjectionBatch{
			Version: computerevent.ProjectionBatchV2, ProjectorVersion: computerevent.ProjectorVersionV2,
			ComputerID: computerID, EventID: eventID,
			Ops: []computerevent.ProjectionOp{actorWakeRetireOp(t, valid)},
		})
		if merr != nil {
			t.Fatal(merr)
		}
		_, _, err := h.appender.AppendNewPayload(ctx, event, computerevent.TransitionInput{}, payload, computerevent.ProjectionBatchMediaType, "owner")
		if err == nil {
			t.Fatalf("retire op with occurred_at %q was accepted", occurredAt)
		}
		if !errors.Is(err, computerevent.ErrProjectionBatchInvalid) {
			t.Fatalf("retire op with occurred_at %q: err = %v, want ErrProjectionBatchInvalid", occurredAt, err)
		}
	}
	// The apply guard also refuses a missing recordedAt.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, applyErr := projectActorWakeRetire(ctx, tx, actorWakeRetireBody(t, valid), nil, time.Time{})
	_ = tx.Rollback()
	if applyErr == nil || !errors.Is(applyErr, computerevent.ErrProjectionBatchInvalid) {
		t.Fatalf("projectActorWakeRetire with zero recordedAt = %v, want ErrProjectionBatchInvalid", applyErr)
	}
	assertUnchanged("missing/zero occurred_at")

	// A subsequent valid append succeeds and full replay from the tape
	// reconstructs the same store cleanly.
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{actorWakeRetireOp(t, valid)}); err != nil {
		t.Fatalf("valid retire op after refusals: %v", err)
	}
	liveIDs := actorWakeRetireIDs(t, s)
	if liveIDs[old.CanonicalID] {
		t.Errorf("valid retire op kept aged row %s", old.CanonicalID)
	}
	if !liveIDs[inside.CanonicalID] {
		t.Errorf("valid retire op retired in-window row %s", inside.CanonicalID)
	}

	replay := openProjectStore(t)
	if err := h.appender.ReconstructInto(ctx, replay); err != nil {
		t.Fatalf("replay tape after refusal and valid append: %v", err)
	}
	liveRows := actorWakeRetireRowsSnapshot(t, s)
	replayRows := actorWakeRetireRowsSnapshot(t, replay)
	if !reflect.DeepEqual(liveRows, replayRows) {
		t.Fatalf("actor wake rows differ after replay:\nlive   %v\nreplay %v", liveRows, replayRows)
	}
	replayIDs := actorWakeRetireIDs(t, replay)
	if replayIDs[old.CanonicalID] {
		t.Errorf("replay kept aged row %s", old.CanonicalID)
	}
	if !replayIDs[inside.CanonicalID] {
		t.Errorf("replay retired in-window row %s", inside.CanonicalID)
	}
}
