package main

import (
	"bytes"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerversion"
	og "github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func TestGuestPacksCLI(t *testing.T) {
	ctx := t.Context()
	mock := &cliMockS3{bucket: "bucket", objects: map[string][]byte{}}
	var puts atomic.Int32
	var denyList atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" {
			puts.Add(1)
		}
		if r.URL.Query().Get("list-type") == "2" && r.Header.Get("Authorization") != "" {
			if denyList.Load() {
				http.Error(w, "ExampleSecret123 ExampleKey123", http.StatusForbidden)
				return
			}
			mock.mu.Lock()
			defer mock.mu.Unlock()
			fmt.Fprint(w, "<ListBucketResult>")
			var keys []string
			for key := range mock.objects {
				keys = append(keys, key)
			}
			slices.Sort(keys)
			// A single object per page exercises continuation even for one pack.
			var matches []string
			for _, key := range keys {
				if strings.HasPrefix(key, r.URL.Query().Get("prefix")) && key > r.URL.Query().Get("continuation-token") {
					matches = append(matches, key)
				}
			}
			fmt.Fprintf(w, "<IsTruncated>%t</IsTruncated>", len(matches) > 1)
			if len(matches) > 0 {
				fmt.Fprintf(w, "<Contents><Key>%s</Key></Contents>", matches[0])
				if len(matches) > 1 {
					fmt.Fprintf(w, "<NextContinuationToken>%s</NextContinuationToken>", matches[0])
				}
			}
			fmt.Fprint(w, "</ListBucketResult>")
			return
		}
		mock.ServeHTTP(w, r)
	}))
	defer srv.Close()
	dir := t.TempDir()
	for name, v := range map[string]string{"repository": "RESTIC_REPOSITORY=s3:" + srv.URL + "/bucket/restic\n", "s3-credentials": "AWS_ACCESS_KEY_ID=ExampleKey123\nAWS_SECRET_ACCESS_KEY=ExampleSecret123\nAWS_REGION=us-east-1\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	open := func(path string) *sql.DB {
		db, err := sql.Open("sqlite", "file:"+path+"?_time_format=sqlite")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		if err := og.NewSQLStore(db).EnsureSchema(ctx); err != nil {
			t.Fatal(err)
		}
		return db
	}
	src, dst := filepath.Join(dir, "src.db"), filepath.Join(dir, "dst.db")
	s, d := open(src), open(dst)
	add := func(db *sql.DB, id string, age time.Duration, version string) {
		now := time.Now().Add(-age).UTC()
		o := og.Object{ObjectKind: "choir.source_ref", OwnerID: "owner", ComputerID: "pc", VersionID: version, Metadata: []byte(`{ "doc_id": "doc" }`), Body: []byte(`{"text":"` + strings.Repeat("logical ", 200) + `"}`), CreatedAt: now, UpdatedAt: now, Tombstone: id == "b", SupersededBy: "next"}
		o.CanonicalID, _ = og.BuildCanonicalID(o.ObjectKind, o.OwnerID, id)
		o.ContentHash = og.ContentHash(o.ObjectKind, o.Body, o.Metadata)
		if _, err := og.WriteObjectTx(ctx, db, o); err != nil {
			t.Fatal(err)
		}
	}
	add(s, "a", 800*time.Hour, "v")
	add(s, "b", 800*time.Hour, "v")
	witness := func(db *sql.DB) string {
		e := computerversion.SQLiteStateExtractor{DB: db, Database: "texture", LogicalTables: og.WitnessLogicalTables()}
		x, err := e.Digests(ctx)
		if err != nil || x.Tables["og_objects"] == "" {
			t.Fatal(err)
		}
		return x.Tables["og_objects"]
	}
	want, empty := witness(s), witness(d)
	add(s, "fresh", time.Hour, "v")
	before := witness(s)
	call := func(rc int, sub, path string, args ...string) {
		t.Helper()
		var out, stderr bytes.Buffer
		got := run(append([]string{sub, "--db", path, "--computer", "pc", "--kind", "choir.source_ref", "--secrets-dir", dir}, args...), &out, &stderr)
		for _, v := range []string{"ExampleKey123", "ExampleSecret123"} {
			if strings.Contains(out.String()+stderr.String(), v) {
				t.Fatal("leaked credential")
			}
		}
		if got != rc {
			t.Fatalf("rc %d want %d %s %s", got, rc, out.String(), stderr.String())
		}
	}
	const export, restore = "guest-packs", "rehydrate-guest-packs"
	call(0, export, src, "--dry-run")
	if puts.Load() != 0 {
		t.Fatal("dry run put")
	}
	call(0, export, src)
	call(0, export, src)
	if puts.Load() != 2 || witness(s) != before {
		t.Fatal("export not idempotent")
	}
	var key string
	mock.mu.Lock()
	for k := range mock.objects {
		if strings.HasSuffix(k, ".pack.zst") {
			key = k
		}
	}
	mock.mu.Unlock()
	const base = "choir-cold/guest-packs/pc/choir.source_ref/"
	if !strings.HasPrefix(key, base) {
		t.Fatal(key)
	}
	id := strings.TrimSuffix(strings.TrimPrefix(key, base), ".pack.zst")
	denyList.Store(true)
	call(1, restore, dst, "--dry-run")
	denyList.Store(false)
	call(0, restore, dst, "--dry-run")
	if witness(d) != empty {
		t.Fatal("dry-run changed target")
	}
	conflict := filepath.Join(dir, "conflict.db")
	c := open(conflict)
	add(c, "b", 900*time.Hour, "other")
	old := witness(c)
	call(1, restore, conflict, "--pack", id)
	if witness(c) != old {
		t.Fatal("partial restore")
	}
	schemaVersion := func(db *sql.DB) int {
		var v int
		if err := db.QueryRow("PRAGMA schema_version").Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	version := schemaVersion(d)
	call(0, restore, dst, "--pack", id)
	call(0, restore, dst)
	if witness(d) != want || schemaVersion(d) != version {
		t.Fatal("logical witness changed")
	}
	var n int
	if err := d.QueryRow("SELECT count(*) FROM og_key_index WHERE key_name=? AND key_value='doc' AND derive_ok=1", og.KeySourceRefDocID).Scan(&n); err != nil || n != 2 {
		t.Fatal("derived keys", n, err)
	}
	mock.mu.Lock()
	manifest := base + id + ".manifest.json"
	saved := mock.objects[manifest]
	mock.objects[manifest] = append(bytes.Clone(saved), ' ')
	mock.mu.Unlock()
	call(1, restore, dst, "--pack", id)
	mock.mu.Lock()
	delete(mock.objects, manifest)
	mock.mu.Unlock()
	call(0, export, src)
	if puts.Load() != 3 {
		t.Fatal("did not repair pack-only upload")
	}
	mock.mu.Lock()
	mock.objects[key][0] ^= 1
	mock.mu.Unlock()
	call(1, restore, dst, "--pack", id)
	call(1, export, src)
	call(0, export, src, "--prefix", "bounded", "--max-objects-per-pack", "1", "--max-packs", "1")
	if puts.Load() != 5 {
		t.Fatal("pack limit")
	}
	call(0, export, src, "--prefix", "pages", "--max-objects-per-pack", "1")
	paged := filepath.Join(dir, "paged.db")
	pageDB := open(paged)
	call(0, restore, paged, "--prefix", "pages")
	if witness(pageDB) != want {
		t.Fatal("lost a page")
	}
	// A missing body row must not disappear from the eligible result.
	broken := filepath.Join(dir, "broken.db")
	brokenDB := open(broken)
	add(brokenDB, "lost", 800*time.Hour, "v")
	if _, err := brokenDB.Exec("DELETE FROM og_bodies"); err != nil {
		t.Fatal(err)
	}
	call(1, export, broken, "--dry-run")
	call(2, export, src, "--kind", "choir.event")
	call(2, export, src, "--max-objects-per-pack", "0")
}

func TestGuestPacksHistoricalAgeFloor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guest.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := og.NewSQLStore(db).EnsureSchema(t.Context()); err != nil {
		t.Fatal(err)
	}
	for kind, floor := range map[string]int{"choir.capture_label": 168, "choir.inbox_command": 168, "choir.citation_check": 168, "choir.support_verdict": 168, "choir.decision_record": 168, "choir.management_task": 336, "choir.texture_revision": 336, "choir.lifecycle_command": 720, "choir.run": 720} {
		for age, want := range map[string]int{"0": 2, fmt.Sprintf("%dh", floor-1): 2, fmt.Sprintf("%dh", floor): 0, "721h": 0} {
			var out, stderr bytes.Buffer
			if got := runGuest("guest-packs", []string{"--db", path, "--computer", "pc", "--kind", kind, "--dry-run", "--min-age", age}, &out, &stderr); got != want {
				t.Errorf("%s age %s: exit %d want %d: %s", kind, age, got, want, stderr.String())
			}
		}
	}
}
