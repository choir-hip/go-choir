package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/coldpack"
	ce "github.com/yusefmosiah/go-choir/internal/computerevent"
	og "github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func TestGuestPacksPlan(t *testing.T) {
	now := time.Unix(123, 0).UTC()
	o := og.Object{ObjectKind: "choir.source_ref", OwnerID: "o", ComputerID: "pc", VersionID: "v", Metadata: []byte("{}"), Body: []byte("{}"), CreatedAt: now, UpdatedAt: now}
	o.ContentHash = og.ContentHash(o.ObjectKind, o.Body, o.Metadata)
	objects := make([]og.Object, 513)
	for i := range objects {
		objects[i] = o
		objects[i].CanonicalID, _ = og.BuildCanonicalID(o.ObjectKind, "o", fmt.Sprint(i))
	}
	sort.Slice(objects, func(i, j int) bool { return objects[i].CanonicalID < objects[j].CanonicalID })
	pack, m, err := coldpack.BuildPack(objects, "head")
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
	if json.Unmarshal(out.Bytes(), &plan) != nil || plan.Manifest != m || len(plan.Batches) != 3 {
		t.Fatal("bad JSON plan")
	}
	path := filepath.Join(dir, "plan")
	source := args[1:]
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
	t.Run("apply", func(t *testing.T) { testApplyGuestPlan(t, path, source, plan) })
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

// Failures: dry runs mutating the guest, accepting a bad final batch after
// sending the first, leaking credentials, redirecting, or miscounting chunks.
func testApplyGuestPlan(t *testing.T, path string, source []string, plan coldpack.RetirePlan) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(calls.Add(1)) - 1
		if r.Method != "POST" || r.URL.Path != "/internal/runtime/storage/retire-cold-pack" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-Internal-Caller") != "true" ||
			r.Header.Get("X-Internal-Token") != "" || r.Header.Get("X-Choir-Internal-Token") != "" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected request")
		}
		var req struct {
			Computer string                        `json:"computer_id"`
			Batches  []ce.ColdPackRetireProjection `json:"batches"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Computer != "pc" || i > 1 {
			t.Error("bad request", err)
			w.WriteHeader(400)
			return
		}
		want, _ := json.Marshal(plan.Batches[2*i : min(2*i+2, 3)])
		got, _ := json.Marshal(req.Batches)
		if !bytes.Equal(got, want) {
			t.Error("wrong chunk")
		}
		fmt.Fprintf(w, `{"batches":%d,"candidate_items":%d,"reclaimed_pages":7}`, len(req.Batches), []int{512, 1}[i])
	}))
	defer srv.Close()
	apply := func(ok bool, args ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		rc := run(append([]string{"apply-guest-pack-plan"}, args...), &out, &stderr)
		if (rc == 0) != ok {
			t.Fatalf("exit %d: %s", rc, stderr.String())
		}
		return out.String()
	}
	for _, args := range [][]string{append([]string{"--dry-run"}, source...), {"--dry-run", "--plan", path, "--guest-url", srv.URL}} {
		var summary applyGuestSummary
		if err := json.Unmarshal([]byte(apply(true, args...)), &summary); err != nil || !summary.DryRun || summary.Requests != 0 || summary.Batches != 3 || summary.CandidateItems != 513 || summary.ReclaimedPages != 0 {
			t.Fatal(summary, err)
		}
	}
	apply(false, append([]string{"--dry-run", "--plan", path}, source...)...)
	apply(false, "--plan", path)
	apply(false, "--dry-run")
	for _, arg := range []string{"--timeout=0", "--max-batches-per-request=0", "--max-batches-per-request=65", "--guest-url=http://8.8.8.8", "--guest-url=http://example.org", "--guest-url=https://127.0.0.1", "--guest-url=http://user@127.0.0.1", "--guest-url=http://127.0.0.1/path"} {
		apply(false, "--plan", path, "--dry-run", arg)
	}
	raw, _ := json.Marshal(plan)
	bad := filepath.Join(t.TempDir(), "invalid")
	for _, data := range []string{string(raw) + "{}", `{"unknown":1,` + string(raw[1:]), strings.Replace(string(raw), plan.SchemaVersion, "wrong", 1), strings.ReplaceAll(string(raw), plan.ManifestSHA256, "bad"), strings.Replace(string(raw), plan.Batches[2].Items[0].CanonicalID, "bad", 1)} {
		if err := os.WriteFile(bad, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		apply(false, "--plan", bad, "--guest-url", srv.URL, "--max-batches-per-request", "2")
	}
	for _, status := range []int{307, 500, 200} {
		badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", srv.URL)
			w.WriteHeader(status)
			if status == 200 {
				fmt.Fprint(w, "{} trailing")
			} else {
				fmt.Fprint(w, `{"batches":3,"candidate_items":513,"reclaimed_pages":1}`)
			}
		}))
		apply(false, "--plan", path, "--guest-url", badSrv.URL)
		badSrv.Close()
	}
	if calls.Load() != 0 {
		t.Fatal("unexpected POST")
	}
	var summary applyGuestSummary
	err := json.Unmarshal([]byte(apply(true, "--plan", path, "--guest-url", srv.URL, "--max-batches-per-request", "2")), &summary)
	if err != nil || calls.Load() != 2 || summary.DryRun || summary.Requests != 2 || summary.Batches != 3 || summary.CandidateItems != 513 || summary.ReclaimedPages != 14 {
		t.Fatal(summary, err)
	}
}
