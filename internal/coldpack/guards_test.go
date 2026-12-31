package coldpack

import (
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	og "github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func TestGuardedExports(t *testing.T) {
	ctx := t.Context()
	path := t.TempDir() + "/guest.db"
	db, err := sql.Open("sqlite", "file:"+path+"?_time_format=sqlite")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := og.NewSQLStore(db).EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(123, 0).UTC()
	put := func(kind, id, body, meta string) string {
		t.Helper()
		if meta == "" {
			meta = body
		}
		o := og.Object{OwnerID: "o", ComputerID: "pc", ObjectKind: og.ObjectKind("choir." + kind), CreatedAt: at, UpdatedAt: at, Body: []byte(body), Metadata: []byte(meta)}
		o.CanonicalID, err = og.BuildCanonicalID(o.ObjectKind, "o", id)
		if err != nil {
			t.Fatal(err)
		}
		o.ContentHash = og.ContentHash(o.ObjectKind, o.Body, o.Metadata)
		if _, err := og.WriteObjectTx(ctx, db, o); err != nil {
			t.Fatal(err)
		}
		return o.CanonicalID
	}
	export := func(kind string) ([]string, error) {
		a := planArchive{}
		opt := ExportOptions{Computer: "pc", Kind: "choir." + kind, Before: at.Add(time.Hour), MaxObjects: 100}
		r, err := ExportAgedGuestKindPacks(ctx, path, a, opt)
		if err != nil {
			return nil, err
		}
		var ids []string
		for _, id := range r.PackIDs {
			plan, err := BuildRetirePlan(ctx, a, "pc", opt.Kind, id)
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range plan.Batches {
				for _, item := range b.Items {
					ids = append(ids, item.CanonicalID)
				}
			}
		}
		return ids, nil
	}
	check := func(kind string, want ...string) {
		t.Helper()
		got, err := export(kind)
		slices.Sort(want)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s got %v want %v: %v", kind, got, want, err)
		}
	}
	for _, state := range []string{"queued", "running", "closed"} {
		id := put("management_task", state, fmt.Sprintf(`{"task_id":%q,"state":%q}`, state, state), "")
		if state == "closed" {
			check("management_task", id)
		}
	}
	run := func(id, agent, tr, state string) string {
		fields := fmt.Sprintf(`"agent_id":%q,"trajectory_id":%q,"state":%q}`, agent, tr, state)
		return put("run", id, fmt.Sprintf(`{"loop_id":%q,`, id)+fields, fmt.Sprintf(`{"run_id":%q,`, id)+fields)
	}
	for _, state := range []string{"running", "blocked", "passivated", "pending"} {
		run(state, "a", "live", state)
	}
	run("active", "a", "live", "completed")
	run("worker", "a", "live", "failed")
	old := run("old", "a", "live", "cancelled")
	put("run", "activation", `{"loop_id":"activation","agent_id":"a","trajectory_id":"live","state":"completed","created_at":"2026-12-30T00:00:00Z"}`, `{"run_id":"activation","agent_id":"a","trajectory_id":"live","state":"completed"}`)
	for _, id := range []string{"z1", "z2"} {
		run(id, "a", "other", "completed")
		run("y"+id, "other", "live", "completed")
	}
	// Each pair is third or older in the opposite grouping.
	for _, id := range []string{"zz1", "zz2"} {
		run(id, "other", "other", "completed")
	}
	put("agent", "a", `{"agent_id":"a","active_run_id":"active"}`, "")
	put("worker_update", "w", `{"update_id":"w","source_run_id":"worker"}`, "")
	check("run", old)
	cmd := func(id, tr string) string {
		return put("lifecycle_command", id, fmt.Sprintf(`{"command_id":%q,"trajectory_id":%q,"kind":"start","stored_result":{"revision_id":"pin"}}`, id, tr), "")
	}
	cmd("busy", "live")
	cmd("assigned", "bound")
	cmd("report", "other")
	cmd("step", "other")
	settled := cmd("settled", "done")
	put("co_super_assignment", "a", `{"assignment_id":"a","disposition":"bound","binding":{"trajectory_id":"bound"},"capsule_fate_history":[{"command_id":"step"}]}`, `{"assignment_id":"a","trajectory_id":"bound","disposition":"bound"}`)
	put("co_super_assignment_report", "r", `{"assignment_id":"a","report_id":"r","trajectory_id":"bound","record_command_id":"report"}`, "")
	check("lifecycle_command", settled)
	for _, id := range []string{"head", "terminal", "parent", "prior", "wake", "pin", "old"} {
		parent := map[string]string{"head": "parent", "terminal": "prior", "parent": "old"}[id]
		rev := put("texture_revision", id, fmt.Sprintf(`{"revision_id":%q,"doc_id":"d","parent_revision_id":%q}`, id, parent), "")
		if id == "old" {
			old = rev
		}
	}
	put("texture_document", "d", `{"doc_id":"d","current_revision_id":"head"}`, "")
	put("trajectory", "t", `{"trajectory_id":"t","terminal_artifact_head_ref":"terminal"}`, "")
	put("actor_wake_outbox", "w", `{"update_id":"w","kind":"owner_revision","content":"{\"revision_id\":\"wake\"}"}`, "")
	check("texture_revision", old)
	remove := func(id string) {
		t.Helper()
		if _, err := db.Exec("DELETE FROM og_objects WHERE canonical_id=?", id); err != nil {
			t.Fatal(err)
		}
	}
	// The ordinary story above releases its grandparent. A notebook needs
	// every user edit back through the desk's original revision.
	for i, author := range []string{"desk", "user", "user"} {
		parent := ""
		if i > 0 {
			parent = fmt.Sprintf("R%d", i)
		}
		id := fmt.Sprintf("R%d", i+1)
		put("texture_revision", id, fmt.Sprintf(`{"doc_id":"n","revision_id":%q,"parent_revision_id":%q,"author_kind":%q}`, id, parent, author), "")
	}
	put("texture_document", "n", `{"doc_id":"n","title":"My notebook","current_revision_id":"R3"}`, "")
	check("texture_revision", old)
	for _, id := range []string{"subject", "beat", "front"} {
		put("texture_revision", id, fmt.Sprintf(`{"doc_id":"d","revision_id":%q}`, id), "")
	}
	put("commitment_record", "assignment", `{"record_id":"assignment","subject_refs":{"revision_id":"subject"}}`, "")
	put("commitment_record", "beat", `{"record_id":"beat","report":{"beat_decision":{"ordered_entries":[{"revision_id":"beat"}]}}}`, "")
	put("commitment_record", "front", `{"record_id":"front","report":{"front_decision":{"entries":[{"revision_id":"front"}]}}}`, "")
	check("texture_revision", old)
	event := put("lifecycle_event", "e", `{"event_id":"e","artifact_refs":["d","old"]}`, "")
	legacy := func(event string) string {
		return put("lifecycle_command", "legacy", fmt.Sprintf(`{"command_id":"legacy","trajectory_id":"t","kind":"commit_artifact_head","result_event_refs":[%q]}`, event), "")
	}
	receipt := legacy(event)
	check("texture_revision")
	remove(receipt)
	check("texture_revision", old)
	badEvent := put("lifecycle_event", "broken", `{`, `{"event_id":"broken"}`)
	receipt = legacy(badEvent)
	if _, err := export("texture_revision"); err == nil {
		t.Fatal("accepted malformed result event")
	}
	remove(badEvent)
	if _, err := export("texture_revision"); err == nil {
		t.Fatal("accepted missing result event")
	}
	remove(receipt)
	check("texture_revision", old)
	badHead := put("texture_revision", "broken", `{"revision_id":"broken","doc_id":"b","parent_revision_id":"missing"}`, "")
	badNotebook := put("texture_document", "b", `{"doc_id":"b","title":"My edition","current_revision_id":"broken"}`, "")
	if _, err := export("texture_revision"); err == nil {
		t.Fatal("accepted missing notebook ancestor")
	}
	for _, body := range []string{`{`, `{"doc_id":"b","revision_id":"missing","parent_revision_id":"broken"}`} {
		ancestor := put("texture_revision", "missing", body, `{"doc_id":"b","revision_id":"missing"}`)
		if _, err := export("texture_revision"); err == nil {
			t.Fatal("accepted malformed or cyclic notebook ancestry")
		}
		remove(ancestor)
	}
	remove(badNotebook)
	remove(badHead)
	badDoc := put("texture_document", "missing", `{"doc_id":"missing"}`, `{"doc_id":"missing","current_revision_id":"old"}`)
	if _, err := export("texture_revision"); err == nil {
		t.Fatal("accepted missing body head with indexed head")
	}
	if _, err := db.Exec("DELETE FROM og_objects WHERE canonical_id=?", badDoc); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ kind, ref, body string }{
		{"texture_revision", "commitment_record", `{`},
		{"texture_revision", "actor_wake_outbox", `{"update_id":"bad","kind":"owner_revision","content":"{"}`},
		{"run", "worker_update", `{}`},
		{"lifecycle_command", "co_super_assignment", `{`},
		{"management_task", "management_task", `{"task_id":"bad","state":"queued"}`},
	} {
		bad := put(tc.ref, "bad", tc.body, `{"state":"closed","task_id":"bad"}`)
		if _, err := export(tc.kind); err == nil {
			t.Errorf("%s allowed invalid %s", tc.kind, tc.ref)
		}
		remove(bad)
	}
}
