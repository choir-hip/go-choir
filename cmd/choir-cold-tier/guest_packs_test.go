package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/coldpack"
	og "github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func TestGuestPacksPlan(t *testing.T) {
	now := time.Unix(123, 0).UTC()
	o := og.Object{ObjectKind: "choir.source_ref", OwnerID: "o", ComputerID: "pc", VersionID: "v", Metadata: []byte("{}"), Body: []byte("{}"), CreatedAt: now, UpdatedAt: now}
	o.CanonicalID, _ = og.BuildCanonicalID(o.ObjectKind, "o", "a")
	o.ContentHash = og.ContentHash(o.ObjectKind, o.Body, o.Metadata)
	pack, m, err := coldpack.BuildPack([]og.Object{o}, "head")
	if err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(m)
	key := "choir-cold/guest-packs/pc/choir.source_ref/" + m.PackID
	mock := &cliMockS3{bucket: "bucket", objects: map[string][]byte{key + ".pack.zst": pack, key + ".manifest.json": manifest}}
	srv := httptest.NewServer(mock)
	defer srv.Close()
	dir := t.TempDir()
	for name, v := range map[string]string{"repository": "RESTIC_REPOSITORY=s3:" + srv.URL + "/bucket/restic\n", "s3-credentials": "AWS_ACCESS_KEY_ID=fixture\nAWS_SECRET_ACCESS_KEY=fixture\nAWS_REGION=us-east-1\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"guest-packs-plan", "--computer", "pc", "--kind", "choir.source_ref", "--secrets-dir", dir, "--pack", m.PackID}
	var out, stderr bytes.Buffer
	if rc := run(args, &out, &stderr); rc != 0 {
		t.Fatal(rc, stderr.String())
	}
	var plan coldpack.RetirePlan
	if json.Unmarshal(out.Bytes(), &plan) != nil || plan.Manifest != m || len(plan.Batches) != 1 {
		t.Fatal("bad JSON plan")
	}
	path := filepath.Join(dir, "plan")
	args = append(args, "--out", path)
	if rc := run(args, &bytes.Buffer{}, &stderr); rc != 0 {
		t.Fatal(rc, stderr.String())
	}
	check := func() {
		b, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(b, out.Bytes()) {
			t.Fatal("output mismatch", err)
		}
	}
	check()
	for _, suffix := range []string{".manifest.json", ".pack.zst"} {
		mock.mu.Lock()
		old := mock.objects[key+suffix]
		mock.objects[key+suffix] = []byte("broken")
		mock.mu.Unlock()
		if rc := run(args, &bytes.Buffer{}, &stderr); rc == 0 {
			t.Fatal("accepted", suffix)
		}
		check()
		mock.mu.Lock()
		mock.objects[key+suffix] = old
		mock.mu.Unlock()
	}
}
