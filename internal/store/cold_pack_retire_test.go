package store_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/coldpack"
	ce "github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/computerversion"
	og "github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/s3cold"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

type archive map[string][]byte

func (s archive) Prefix() string { return "choir-cold" }
func (s archive) HeadObject(_ context.Context, k string) (s3cold.ObjectMeta, error) {
	b, ok := s[k]
	return s3cold.ObjectMeta{Exists: ok, Size: int64(len(b)), SHA256: fmt.Sprintf("%x", sha256.Sum256(b))}, nil
}
func (s archive) PutFile(_ context.Context, k, path, _ string, _ int64) error {
	b, e := os.ReadFile(path)
	s[k] = b
	return e
}
func (s archive) GetToFile(_ context.Context, k, path, _ string) (int64, error) {
	return int64(len(s[k])), os.WriteFile(path, s[k], 0600)
}

func TestColdPackRetireReplay(t *testing.T) {
	testColdPackRetireReplay(t, "v")
}

func TestColdPackRetireEmptyVersion(t *testing.T) {
	testColdPackRetireReplay(t, "")
}

func testColdPackRetireReplay(t *testing.T, version string) {
	t.Helper()
	for _, kind := range []string{"choir.source_ref", "choir.source_entity", "choir.wm_backing", "choir.wm_citation", "choir.web_capture",
		"choir.capture_label", "choir.inbox_command", "choir.citation_check", "choir.support_verdict", "choir.decision_record", "choir.lifecycle_command", "choir.management_task", "choir.texture_revision", "choir.run"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			s, path, replay := store.ColdPackTestHarness(t)
			db := s.ReadDB()
			count := func(query string) int {
				t.Helper()
				var n int
				if err := db.QueryRow(query).Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			snapshot := func(db *sql.DB) string {
				t.Helper()
				e := computerversion.SQLiteStateExtractor{DB: db, Database: "texture", LogicalTables: og.WitnessLogicalTables()}
				d, err := e.Digests(ctx)
				if err != nil || d.Tables["og_objects"] == "" {
					t.Fatal(err)
				}
				var keys string
				if err := db.QueryRow(`SELECT json_group_array(json_array(canonical_id,key_name,key_value,owner_id,updated_at,content_hash,derive_ok)) FROM (SELECT * FROM og_key_index WHERE canonical_id LIKE 'obj:%' ORDER BY canonical_id,key_name)`).Scan(&keys); err != nil {
					t.Fatal(err)
				}
				return d.Tables["og_objects"] + keys
			}
			put := func(o og.Object) {
				t.Helper()
				raw, err := json.Marshal(o)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.AppendProjectionOps(ctx, []ce.ProjectionOp{{Kind: ce.ProjectionOpObject, CanonicalID: o.CanonicalID, Body: raw}}); err != nil {
					t.Fatal(err)
				}
			}
			var objs []og.Object
			at := time.Unix(123, 0).UTC()
			ids := []string{"a", "b", "c"}
			if kind == "choir.run" {
				ids = append(ids, "d", "e")
			}
			for _, id := range ids {
				o := og.Object{ObjectKind: og.ObjectKind(kind), OwnerID: "o", ComputerID: "pc", VersionID: version, Metadata: []byte(`{"doc_id":"doc"}`), Body: []byte(`{"x":1}`), CreatedAt: at, UpdatedAt: at}
				switch kind {
				case "choir.run":
					o.Metadata = []byte(fmt.Sprintf(`{"run_id":%q,"agent_id":"a","trajectory_id":"tr","state":"completed"}`, id))
					o.Body = []byte(fmt.Sprintf(`{"loop_id":%q,"agent_id":"a","trajectory_id":"tr","state":"completed"}`, id))
				case "choir.management_task":
					o.Metadata = []byte(fmt.Sprintf(`{"task_id":%q,"state":"closed"}`, id))
					o.Body = o.Metadata
				case "choir.lifecycle_command":
					o.Metadata = []byte(fmt.Sprintf(`{"command_id":%q,"trajectory_id":"tr","kind":"start"}`, id))
					o.Body = o.Metadata
				case "choir.texture_revision":
					o.Metadata = []byte(fmt.Sprintf(`{"revision_id":%q,"doc_id":"doc"}`, id))
					o.Body = o.Metadata
				case "choir.capture_label":
					o.Metadata = []byte(fmt.Sprintf(`{"capture_id":%q}`, id))
				case "choir.citation_check":
					v := o
					v.ObjectKind = "choir.support_verdict"
					v.CanonicalID, _ = og.BuildCanonicalID(v.ObjectKind, "o", id)
					v.ContentHash = og.ContentHash(v.ObjectKind, v.Body, v.Metadata)
					put(v)
				case string(worldmachine.KindBacking):
					o.Body = []byte(fmt.Sprintf(`{"source_id":%q,"event_id":"event"}`, id))
				case string(worldmachine.KindCitation):
					o.Body = []byte(fmt.Sprintf(`{"from_event_id":%q,"to_event_id":"event","kind":"cites"}`, id))
				}
				o.CanonicalID, _ = og.BuildCanonicalID(o.ObjectKind, "o", id)
				o.ContentHash = og.ContentHash(o.ObjectKind, o.Body, o.Metadata)
				put(o)
				objs = append(objs, o)
			}
			before := snapshot(db)
			key := map[string]string{"choir.run": og.KeyRunAgentID, "choir.texture_revision": og.KeyTextureRevisionDependency}[kind]
			if key != "" && count("SELECT count(*) FROM og_key_index WHERE key_name='"+key+"' AND derive_ok=1") != len(ids) {
				t.Fatal("fixture missing derived keys")
			}
			if kind == "choir.source_ref" && count("SELECT count(*) FROM og_key_index WHERE canonical_id LIKE 'obj:%'") == 0 {
				t.Fatal("missing fixture keys")
			}
			remote := archive{}
			r, err := coldpack.ExportAgedGuestKindPacks(ctx, path, remote, coldpack.ExportOptions{Computer: "pc", Kind: kind, Before: at.Add(time.Hour), MaxObjects: 256})
			if err != nil || r.Objects != 3 {
				t.Fatal(r, err)
			}
			if len(r.PackIDs) != 1 {
				t.Fatal("exported pack IDs", r.PackIDs)
			}
			id := r.PackIDs[0]
			pack := remote[coldpack.Prefix(remote, "pc", kind)+id+".pack.zst"]
			if len(pack) == 0 || id != fmt.Sprintf("%x", sha256.Sum256(pack)) {
				t.Fatal("reported ID differs from exported pack digest", id)
			}
			plan, err := coldpack.BuildRetirePlan(ctx, remote, "pc", kind, id)
			if err != nil {
				t.Fatal(err)
			}
			retire := func() {
				t.Helper()
				report, err := s.RetireColdPackBatches(ctx, plan.Batches)
				if err != nil || report.Batches != 1 || report.CandidateItems != 3 {
					t.Fatal(report, err)
				}
			}
			wmSnapshot := func(st *store.Store) *worldmachine.Snapshot {
				t.Helper()
				snap, err := st.WorldMachine("o", "pc").Snapshot(ctx)
				if err != nil {
					t.Fatal(err)
				}
				return snap
			}
			isWM := kind == string(worldmachine.KindBacking) || kind == string(worldmachine.KindCitation)
			warm := wmSnapshot(s)
			if isWM {
				if len(warm.Backings)+len(warm.Citations) != len(objs) {
					t.Fatal("missing warm relations")
				}
			}
			retire()
			if !isWM {
				_, release, ok := s.WorldMachine("o", "pc").TryAcquireSharedSnapshot()
				if !ok {
					t.Fatal("unrelated retirement invalidated warm WorldMachine cache")
				}
				release()
			} else {
				live := wmSnapshot(s)
				if len(live.Backings)+len(live.Citations) != 0 {
					t.Fatalf("retired relations still cached: %d backings, %d citations", len(live.Backings), len(live.Citations))
				}
				if !reflect.DeepEqual(live, wmSnapshot(replay())) {
					t.Fatal("post-retirement snapshot differs from replay")
				}
			}
			survivors, keys := 0, 0
			if kind == "choir.run" {
				survivors, keys = 2, 2
			}
			if count("SELECT count(*) FROM og_key_index k LEFT JOIN og_objects h USING(canonical_id) WHERE h.obj_id IS NULL AND k.canonical_id LIKE 'obj:%'") != 0 {
				t.Fatal("orphan keys")
			}
			if kind == "choir.citation_check" {
				survivors = 3
			}
			for q, want := range map[string]int{"SELECT count(*) FROM og_objects": survivors, "SELECT count(*) FROM og_bodies": survivors, "SELECT count(*) FROM og_key_index WHERE canonical_id LIKE 'obj:%'": keys} {
				if got := count(q); got != want {
					t.Fatalf("%s = %d, want %d", q, got, want)
				}
			}
			empty := snapshot(db)
			retire()
			if snapshot(db) != empty {
				t.Fatal("repeat changed graph")
			}
			rebuilt := replay().ReadDB()
			if snapshot(rebuilt) != empty {
				t.Fatal("replayed witness or derived keys differ")
			}
			var bodies int
			if err := rebuilt.QueryRow("SELECT count(*) FROM og_bodies").Scan(&bodies); err != nil || bodies != survivors {
				t.Fatal("replayed bodies", bodies, err)
			}
			// Rehydrate only a disposable copy, keeping the live tape authoritative.
			offline := t.TempDir() + "/offline.db"
			if _, err := s.DB().ExecContext(ctx, "VACUUM INTO ?", offline); err != nil {
				t.Fatal(err)
			}
			if _, err := coldpack.RehydratePack(ctx, offline, remote, "pc", kind, id, false); err != nil {
				t.Fatal(err)
			}
			restored, err := sql.Open("sqlite", "file:"+offline+"?_time_format=sqlite")
			if err != nil {
				t.Fatal(err)
			}
			defer restored.Close()
			if snapshot(restored) != before {
				t.Fatal("restored witness or keys differ")
			}
			for _, o := range objs {
				got, err := og.NewSQLStore(restored).GetObject(og.WithReader(ctx, og.WriterStore), o.CanonicalID)
				if err != nil || !reflect.DeepEqual(o, got) {
					t.Fatalf("restored %#v want %#v: %v", got, o, err)
				}
			}
			objs[0].VersionID = "v2"
			objs[1].Body = []byte(`{"x":2}`)
			objs[1].ContentHash = og.ContentHash(objs[1].ObjectKind, objs[1].Body, objs[1].Metadata)
			for _, o := range objs {
				put(o)
			}
			retire()
			if count("SELECT count(*) FROM og_objects") != 2+survivors {
				t.Fatal("CAS count")
			}
			for _, o := range objs[:2] {
				got, err := og.NewSQLStore(db).GetObject(og.WithReader(ctx, og.WriterStore), o.CanonicalID)
				if err != nil || !reflect.DeepEqual(o, got) {
					t.Fatal("CAS survivor", got, err)
				}
			}
			replay()
		})
	}
}

func TestColdPackRetireRefusals(t *testing.T) {
	ctx := t.Context()
	for _, s := range []*store.Store{nil, {}} {
		if _, err := s.RetireColdPackBatches(ctx, nil); err == nil {
			t.Fatal("unbound")
		}
	}
	s, _, _ := store.ColdPackTestHarness(t)
	sha := strings.Repeat("1", 64)
	a := ce.ColdPackRetireItem{CanonicalID: "obj:choir.source_ref:bw:a", VersionID: "v", ContentHash: "h"}
	b := a
	b.CanonicalID += "b"
	p := ce.ColdPackRetireProjection{OwnerID: "o", ComputerID: "pc", ObjectKind: "choir.source_ref", PackID: sha, ManifestSHA256: sha, CanonicalIDsSHA256: sha, UncompressedSHA256: sha, ProofVersion: 1, Items: []ce.ColdPackRetireItem{a, b}}
	for i := range 5 {
		q := p
		switch i {
		case 0:
			q.ComputerID = "other"
		case 1:
			q.ObjectKind = "choir.control"
		case 2:
			q.Items = make([]ce.ColdPackRetireItem, 257)
		case 3:
			q.Items = []ce.ColdPackRetireItem{b, a}
		case 4:
			q.PackID = "bad"
		}
		if r, err := s.RetireColdPackBatches(ctx, []ce.ColdPackRetireProjection{p, q}); err == nil || r.Batches != 0 {
			t.Fatal(i, r, err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.RetireColdPackBatches(canceled, []ce.ColdPackRetireProjection{p}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestColdPackCaptureLabelVersions(t *testing.T) {
	ctx := t.Context()
	s, path, _ := store.ColdPackTestHarness(t)
	before := time.Unix(10000, 0).UTC()
	old := before.Add(-time.Hour)
	put := func(id string, at time.Time) int {
		t.Helper()
		v, err := s.AppendCaptureLabel(ctx, store.CaptureLabel{OwnerID: "o", ComputerID: "pc", CaptureID: id, LabelledAt: at})
		if err != nil {
			t.Fatal(err)
		}
		return v.Version
	}
	put("A", old)
	put("A", before)
	put("B", old)
	put("B", old)
	remote := archive{}
	opt := coldpack.ExportOptions{Computer: "pc", Kind: "choir.capture_label", Before: before, MaxObjects: 2}
	r, err := coldpack.ExportAgedGuestKindPacks(ctx, path, remote, opt)
	if err != nil || r.Objects != 2 || len(r.PackIDs) != 1 {
		t.Fatal(r, err)
	}
	plan, err := coldpack.BuildRetirePlan(ctx, remote, "pc", opt.Kind, r.PackIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RetireColdPackBatches(ctx, plan.Batches); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.LatestCaptureLabel(ctx, "o", "pc", "B"); err != nil || found {
		t.Fatal(found, err)
	}
	if v := put("B", before); v != 1 {
		t.Fatal(v)
	}
	if v, found, err := s.LatestCaptureLabel(ctx, "o", "pc", "A"); err != nil || !found || v.Version != 2 {
		t.Fatal(v, found, err)
	}
}

func TestColdPackCommandRetirementReleasesRevision(t *testing.T) {
	ctx := t.Context()
	s, path, replay := store.ColdPackTestHarness(t)
	at := time.Unix(123, 0).UTC()
	for kind, body := range map[og.ObjectKind]string{
		"choir.lifecycle_command": `{"command_id":"c","trajectory_id":"tr","kind":"start","stored_result":{"revision_id":"r"}}`,
		"choir.texture_revision":  `{"revision_id":"r","doc_id":"d"}`,
	} {
		o := og.Object{ObjectKind: kind, OwnerID: "o", ComputerID: "pc", Metadata: []byte(body), Body: []byte(body), CreatedAt: at, UpdatedAt: at}
		o.CanonicalID, _ = og.BuildCanonicalID(kind, "o", "id")
		o.ContentHash = og.ContentHash(kind, o.Body, o.Metadata)
		raw, err := json.Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.AppendProjectionOps(ctx, []ce.ProjectionOp{{Kind: ce.ProjectionOpObject, CanonicalID: o.CanonicalID, Body: raw}}); err != nil {
			t.Fatal(err)
		}
	}
	a := archive{}
	export := func(kind string, want int) []string {
		t.Helper()
		r, err := coldpack.ExportAgedGuestKindPacks(ctx, path, a, coldpack.ExportOptions{Computer: "pc", Kind: kind, Before: at.Add(time.Hour), MaxObjects: 1})
		if err != nil || len(r.PackIDs) != want {
			t.Fatalf("%s: %+v %v", kind, r, err)
		}
		return r.PackIDs
	}
	export("choir.texture_revision", 0)
	id := export("choir.lifecycle_command", 1)[0]
	plan, err := coldpack.BuildRetirePlan(ctx, a, "pc", "choir.lifecycle_command", id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RetireColdPackBatches(ctx, plan.Batches); err != nil {
		t.Fatal(err)
	}
	export("choir.texture_revision", 1)
	replay()
}
