package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/tapestore"
)

type cliMockS3 struct {
	mu      sync.Mutex
	bucket  string
	objects map[string][]byte
}

func (m *cliMockS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
		http.Error(w, "unauthorized", http.StatusForbidden)
		return
	}
	prefix := "/" + m.bucket + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	key := strings.TrimPrefix(r.URL.Path, prefix)
	switch r.Method {
	case http.MethodPut:
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		sum := sha256.Sum256(raw)
		sumHex := hex.EncodeToString(sum[:])
		if r.Header.Get("X-Amz-Meta-Sha256") != sumHex ||
			r.Header.Get("X-Amz-Checksum-Sha256") != base64.StdEncoding.EncodeToString(sum[:]) {
			http.Error(w, "checksum mismatch", http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		m.objects[key] = raw
		m.mu.Unlock()
		w.Header().Set("ETag", `"`+sumHex[:32]+`"`)
		w.WriteHeader(http.StatusOK)
	case http.MethodHead:
		if r.Header.Get("X-Amz-Checksum-Mode") != "ENABLED" {
			http.Error(w, "missing checksum mode", http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		raw, ok := m.objects[key]
		m.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		sum := sha256.Sum256(raw)
		sumHex := hex.EncodeToString(sum[:])
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
		w.Header().Set("X-Amz-Checksum-Sha256", base64.StdEncoding.EncodeToString(sum[:]))
		w.Header().Set("X-Amz-Meta-Sha256", sumHex)
		w.Header().Set("ETag", `"`+sumHex[:32]+`"`)
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		m.mu.Lock()
		raw, ok := m.objects[key]
		m.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func TestChoirColdTierCLIDryRunAndApply(t *testing.T) {
	root := t.TempDir()
	cid := "computer-cli-test"
	app := tapestore.NewAppender(root)
	if err := app.Append(cid, tapestore.Item{NS: tapestore.NSEvent, Body: []byte("cli-sealed-event-body")}); err != nil {
		t.Fatal(err)
	}
	if err := app.Seal(cid); err != nil {
		t.Fatal(err)
	}
	segPath := filepath.Join(root, tapestore.SegDirName, cid, tapestore.SegmentFileName(1))
	old := time.Now().Add(-15 * 24 * time.Hour)
	if err := os.Chtimes(segPath, old, old); err != nil {
		t.Fatal(err)
	}

	const bucket = "choir-cli-bucket"
	s3 := &cliMockS3{bucket: bucket, objects: map[string][]byte{}}
	srv := httptest.NewServer(s3)
	defer srv.Close()

	secrets := t.TempDir()
	endpoint := strings.TrimPrefix(srv.URL, "http://")
	if err := os.WriteFile(filepath.Join(secrets, "repository"),
		[]byte("RESTIC_REPOSITORY=s3:http://"+endpoint+"/"+bucket+"/restic\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secrets, "s3-credentials"),
		[]byte("AWS_ACCESS_KEY_ID=AKIACLI123\nAWS_SECRET_ACCESS_KEY=SecretCLI123\nAWS_REGION=us-east-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Dry-run first.
	var stdout, stderr bytes.Buffer
	rc := run([]string{
		"tape-seg",
		"--artifacts-root", root,
		"--min-age", "336h",
		"--computer", cid,
		"--max-files", "1",
		"--secrets-dir", secrets,
		"--dry-run",
	}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("dry-run rc=%d stderr=%s", rc, stderr.String())
	}
	var dryRep tapestore.TierReport
	if err := json.Unmarshal(stdout.Bytes(), &dryRep); err != nil {
		t.Fatalf("decode dry-run json: %v (%s)", err, stdout.String())
	}
	if dryRep.WouldTier != 1 || dryRep.Tiered != 0 {
		t.Fatalf("unexpected dry-run report: %+v", dryRep)
	}
	if _, err := os.Stat(segPath); err != nil {
		t.Fatalf("dry-run removed local segment: %v", err)
	}

	// Real tiering run.
	stdout.Reset()
	stderr.Reset()
	rc = run([]string{
		"tape-seg",
		"--artifacts-root", root,
		"--min-age", "336h",
		"--computer", cid,
		"--max-files", "1",
		"--secrets-dir", secrets,
	}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("apply rc=%d stderr=%s", rc, stderr.String())
	}
	var rep tapestore.TierReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("decode apply json: %v (%s)", err, stdout.String())
	}
	if rep.Tiered != 1 || rep.Errors != 0 {
		t.Fatalf("unexpected apply report: %+v", rep)
	}
	if _, err := os.Stat(segPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected local segment removed, err=%v", err)
	}
	if _, err := os.Stat(tapestore.TieredSidecarPath(segPath)); err != nil {
		t.Fatalf("expected sidecar present: %v", err)
	}
	if len(s3.objects) != 1 {
		t.Fatalf("expected 1 object uploaded to S3, got %d", len(s3.objects))
	}

	// Rehydrate dry-run + active restore brings .seg back locally and removes sidecar.
	stdout.Reset()
	stderr.Reset()
	rc = run([]string{
		"rehydrate",
		"--artifacts-root", root,
		"--computer", cid,
		"--secrets-dir", secrets,
		"--dry-run",
	}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("rehydrate dry-run rc=%d stderr=%s", rc, stderr.String())
	}
	var dryReh tapestore.RehydrateReport
	if err := json.Unmarshal(stdout.Bytes(), &dryReh); err != nil || dryReh.WouldRehydrate != 1 {
		t.Fatalf("unexpected rehydrate dry-run report: %+v err=%v", dryReh, err)
	}

	stdout.Reset()
	stderr.Reset()
	rc = run([]string{
		"rehydrate",
		"--artifacts-root", root,
		"--computer", cid,
		"--secrets-dir", secrets,
	}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("rehydrate apply rc=%d stderr=%s", rc, stderr.String())
	}
	var reh tapestore.RehydrateReport
	if err := json.Unmarshal(stdout.Bytes(), &reh); err != nil || reh.Rehydrated != 1 || reh.Errors != 0 {
		t.Fatalf("unexpected rehydrate apply report: %+v err=%v", reh, err)
	}
	if _, err := os.Stat(segPath); err != nil {
		t.Fatalf("expected local segment restored: %v", err)
	}
	if _, err := os.Stat(tapestore.TieredSidecarPath(segPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected sidecar removed after rehydrate: err=%v", err)
	}
	plain := tapestore.NewReader(root)
	sum := sha256.Sum256([]byte("cli-sealed-event-body"))
	if got, _, err := plain.Read(cid, tapestore.NSEvent, hex.EncodeToString(sum[:])); err != nil || string(got) != "cli-sealed-event-body" {
		t.Fatalf("plain reader after rehydrate failed: got=%q err=%v", got, err)
	}
}
