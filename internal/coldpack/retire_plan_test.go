package coldpack

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	og "github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/s3cold"
)

type planArchive map[string][]byte

func (s planArchive) Prefix() string { return "choir-cold" }
func (s planArchive) HeadObject(_ context.Context, k string) (s3cold.ObjectMeta, error) {
	b, ok := s[k]
	return s3cold.ObjectMeta{Exists: ok, Size: int64(len(b)), SHA256: digest(b)}, nil
}
func (s planArchive) PutFile(_ context.Context, k, path, _ string, _ int64) error {
	b, e := os.ReadFile(path)
	s[k] = b
	return e
}
func (s planArchive) GetToFile(_ context.Context, k, path, _ string) (int64, error) {
	return int64(len(s[k])), os.WriteFile(path, s[k], 0600)
}

func TestBuildRetirePlan(t *testing.T) {
	ctx := t.Context()
	s := planArchive{}
	var objs []og.Object
	for i := 0; i < 513; i++ {
		o := fixture(t, fmt.Sprintf("%04d", i))
		o.VersionID = ""
		objs = append(objs, o)
	}
	p, m, err := BuildPack(objs, "head")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := publish(ctx, s, p, m); err != nil {
		t.Fatal(err)
	}
	build := func() (RetirePlan, error) {
		return BuildRetirePlan(ctx, s, m.ComputerID, string(m.ObjectKind), m.PackID)
	}
	plan, err := build()
	if err != nil {
		t.Fatal(err)
	}
	again, err := build()
	if err != nil || !reflect.DeepEqual(plan, again) {
		t.Fatal("unstable plan", err)
	}
	raw, _ := json.Marshal(m)
	if plan.SchemaVersion != "choir.guest_cold_retire_plan.v1" || plan.Manifest != m || plan.ManifestSHA256 != digest(raw) || len(plan.Batches) != 3 {
		t.Fatal("plan header")
	}
	n := 0
	for i, b := range plan.Batches {
		if err := b.Validate(); err != nil || len(b.Items) != []int{256, 256, 1}[i] || b.ManifestSHA256 != digest(raw) || b.PackID != m.PackID || b.CanonicalIDsSHA256 != m.CanonicalIDsSHA256 || b.UncompressedSHA256 != m.UncompressedSHA256 {
			t.Fatal(i, err)
		}
		for _, item := range b.Items {
			o := objs[n]
			if item.CanonicalID != o.CanonicalID || item.VersionID != o.VersionID || item.ContentHash != o.ContentHash {
				t.Fatal(n)
			}
			n++
		}
	}
	for k, data := range s {
		delete(s, k)
		if _, err := build(); err == nil {
			t.Fatal("missing", k)
		}
		s[k] = append(append([]byte(nil), data...), ' ')
		if _, err := build(); err == nil {
			t.Fatal("changed", k)
		}
		s[k] = data
	}
}

func TestReportPackIDs(t *testing.T) {
	var r Report
	r.Add(Manifest{})
	raw, err := json.Marshal(r)
	if err != nil || strings.Contains(string(raw), "pack_ids") {
		t.Fatal(string(raw), err)
	}
	for _, id := range []string{digest([]byte("first")), digest([]byte("second"))} {
		r.Add(Manifest{PackID: id})
	}
	raw, err = json.Marshal(r)
	var got struct {
		IDs []string `json:"pack_ids"`
	}
	if err != nil || json.Unmarshal(raw, &got) != nil || !reflect.DeepEqual(got.IDs, []string{digest([]byte("first")), digest([]byte("second"))}) {
		t.Fatal(string(raw), err)
	}
}

func TestHistoricalPackRoundTrip(t *testing.T) {
	for _, kind := range []string{"choir.capture_label", "choir.inbox_command", "choir.citation_check", "choir.support_verdict", "choir.decision_record"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			open := func(path string) *sql.DB {
				t.Helper()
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
			src, dst := t.TempDir()+"/source.db", t.TempDir()+"/offline.db"
			db, offline := open(src), open(dst)
			o := fixture(t, "old")
			o.ObjectKind = og.ObjectKind(kind)
			if kind == "choir.capture_label" {
				o.Metadata = []byte(`{"capture_id":"old"}`)
			}
			if kind == "choir.citation_check" {
				writeHistorical(t, db, "choir.support_verdict", "old", "", o.UpdatedAt)
			}
			var err error
			o.CanonicalID, err = og.BuildCanonicalID(o.ObjectKind, o.OwnerID, "old")
			if err != nil {
				t.Fatal(err)
			}
			o.ContentHash = og.ContentHash(o.ObjectKind, o.Body, o.Metadata)
			if _, err := og.WriteObjectTx(ctx, db, o); err != nil {
				t.Fatal(err)
			}
			remote := planArchive{}
			report, err := ExportAgedGuestKindPacks(ctx, src, remote, ExportOptions{Computer: o.ComputerID, Kind: kind, Before: o.UpdatedAt.Add(time.Hour), MaxObjects: 256})
			if err != nil || len(report.PackIDs) != 1 {
				t.Fatal(report, err)
			}
			id := report.PackIDs[0]
			// BuildRetirePlan fetches and verifies the entire published pack.
			plan, err := BuildRetirePlan(ctx, remote, o.ComputerID, kind, id)
			if err != nil || len(plan.Batches) != 1 || len(plan.Batches[0].Items) != 1 || plan.Batches[0].Items[0].CanonicalID != o.CanonicalID {
				t.Fatal(plan, err)
			}
			if _, err := RehydratePack(ctx, dst, remote, o.ComputerID, kind, id, false); err != nil {
				t.Fatal(err)
			}
			got, err := og.NewSQLStore(offline).GetObject(og.WithReader(ctx, og.WriterStore), o.CanonicalID)
			if err != nil || !reflect.DeepEqual(got, o) {
				t.Fatalf("restored object differs: %v", err)
			}
		})
	}
}

func writeHistorical(t *testing.T, db *sql.DB, kind, suffix, capture string, at time.Time) string {
	t.Helper()
	o := fixture(t, suffix)
	o.ObjectKind = og.ObjectKind(kind)
	o.Tombstone, o.SupersededBy = false, ""
	o.UpdatedAt = at
	if capture != "" {
		o.Metadata = []byte(fmt.Sprintf(`{"capture_id":%q}`, capture))
	}
	var err error
	o.CanonicalID, err = og.BuildCanonicalID(o.ObjectKind, o.OwnerID, suffix)
	if err != nil {
		t.Fatal(err)
	}
	o.ContentHash = og.ContentHash(o.ObjectKind, o.Body, o.Metadata)
	if _, err := og.WriteObjectTx(t.Context(), db, o); err != nil {
		t.Fatal(err)
	}
	return o.CanonicalID
}

func TestHistoricalExportDependencies(t *testing.T) {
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
	before := time.Unix(10000, 0).UTC()
	old := before.Add(-time.Hour)
	const label = "choir.capture_label"
	const check = "choir.citation_check"
	opt := ExportOptions{Computer: "computer", Kind: label, Before: before, MaxObjects: 2}
	remote := planArchive{}
	put := func(id, capture string, at time.Time) string { return writeHistorical(t, db, label, id, capture, at) }
	put("a1", "A", old)
	put("a2", "A", before)
	lone := put("z0", "0", old)
	b1, b2 := put("b1", "B", old), put("b2", "B", old)
	verify := func(want [][]string) {
		t.Helper()
		r, err := ExportAgedGuestKindPacks(ctx, path, remote, opt)
		if err != nil {
			t.Fatal(err)
		}
		var got [][]string
		for _, id := range r.PackIDs {
			plan, err := BuildRetirePlan(ctx, remote, opt.Computer, opt.Kind, id)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, item := range plan.Batches[0].Items {
				ids = append(ids, item.CanonicalID)
			}
			got = append(got, ids)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("packs %v want %v", got, want)
		}
	}
	verify([][]string{{lone}, {b1, b2}})
	opt.MaxObjects = 3
	verify([][]string{{b1, b2, lone}})
	opt.MaxObjects = 1
	if _, err := ExportAgedGuestKindPacks(ctx, path, remote, opt); err == nil {
		t.Fatal("split oversized chain")
	}
	opt.MaxObjects = 2
	put("missing", "", old)
	if _, err := ExportAgedGuestKindPacks(ctx, path, remote, opt); err == nil {
		t.Fatal("accepted missing capture_id")
	}
	opt.Kind = check
	writeHistorical(t, db, check, "pending", "", old)
	writeHistorical(t, db, check, "recent", "", old)
	writeHistorical(t, db, "choir.support_verdict", "recent", "", before)
	judged := writeHistorical(t, db, check, "judged", "", old)
	writeHistorical(t, db, "choir.support_verdict", "judged", "", old)
	verify([][]string{{judged}})
}
