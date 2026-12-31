package coldpack

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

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
