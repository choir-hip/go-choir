package platform

import (
	"bytes"
	"context"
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

	"github.com/yusefmosiah/go-choir/internal/bundle"
	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/s3cold"
	"github.com/yusefmosiah/go-choir/internal/tapestore"
)

type platformMockS3 struct {
	mu      sync.Mutex
	bucket  string
	objects map[string][]byte
}

func (m *platformMockS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
		http.Error(w, "missing auth", http.StatusForbidden)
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

type platformColdAdapter struct {
	*s3cold.Client
}

func (a platformColdAdapter) HeadObject(ctx context.Context, key string) (tapestore.ColdObjectMeta, error) {
	m, err := a.Client.HeadObject(ctx, key)
	if err != nil {
		return tapestore.ColdObjectMeta{}, err
	}
	return tapestore.ColdObjectMeta{
		Exists: m.Exists,
		Size:   m.Size,
		SHA256: m.SHA256,
		ETag:   m.ETag,
	}, nil
}

func TestCorpusdColdTierReadThroughAndHealthStats(t *testing.T) {
	f := newWriteFixture(t, "write", true)
	const cid = "computer-cold-corpusd"
	payload := projectionPayload("cold-tiered-event-body")
	chain := f.pinChain(t, cid, computerevent.EventProjectionBatchRecorded, computerevent.ProjectionBatchMediaType, payload)

	// Seal the open segment and age it past 14 days.
	if err := f.service.tapeAppender().Seal(cid); err != nil {
		t.Fatalf("Seal: %v", err)
	}
	segFile := filepath.Join(f.root, tapestore.SegDirName, cid, tapestore.SegmentFileName(1))
	old := time.Now().Add(-15 * 24 * time.Hour)
	if err := os.Chtimes(segFile, old, old); err != nil {
		t.Fatal(err)
	}

	// Start mock S3 server and configure s3cold.Client via CHOIR_S3_SECRETS_DIR.
	const bucket = "choir-platform-cold-test"
	s3Srv := httptest.NewServer(&platformMockS3{bucket: bucket, objects: map[string][]byte{}})
	defer s3Srv.Close()

	secretsDir := t.TempDir()
	endpoint := strings.TrimPrefix(s3Srv.URL, "http://")
	if err := os.WriteFile(filepath.Join(secretsDir, "s3-repository"),
		[]byte("RESTIC_REPOSITORY=s3:http://"+endpoint+"/"+bucket+"/restic\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secretsDir, "s3-credentials"),
		[]byte("AWS_ACCESS_KEY_ID=AKIAPLATFORMTEST\nAWS_SECRET_ACCESS_KEY=PlatformSecret123\nAWS_REGION=us-east-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(s3cold.EnvSecretsDir, secretsDir)

	coldClient, err := s3cold.OpenFromEnv()
	if err != nil {
		t.Fatalf("s3cold.OpenFromEnv: %v", err)
	}

	// Tier the sealed segment to S3 and verify local .seg is evicted while .idx remains.
	rep, err := tapestore.TierSealedSegments(context.Background(), f.root, platformColdAdapter{coldClient}, tapestore.TierOptions{})
	if err != nil || rep.Tiered != 1 {
		t.Fatalf("TierSealedSegments failed: rep=%+v err=%v", rep, err)
	}
	if _, err := os.Stat(segFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected local seg evicted, err=%v", err)
	}

	// Before SetTapeColdFetcher, FetchPayload fails closed (unavailable).
	if _, err := f.artifacts.FetchPayload(cid, computerevent.DigestBytes(payload)); err == nil {
		t.Fatal("expected FetchPayload to fail before SetTapeColdFetcher")
	}

	// Attach cold fetcher (as cmd/corpusd does at startup).
	f.service.SetTapeColdFetcher(coldClient)

	// FetchPayload and ValidateEventPins transparently read from S3 and populate bounded cache.
	gotPayload, err := f.artifacts.FetchPayload(cid, computerevent.DigestBytes(payload))
	if err != nil || !bytes.Equal(gotPayload, payload) {
		t.Fatalf("FetchPayload after tiering failed: err=%v len=%d", err, len(gotPayload))
	}
	if err := f.artifacts.ValidateEventPins(context.Background(), chain.request); err != nil {
		t.Fatalf("ValidateEventPins over tiered segment failed: %v", err)
	}

	// Verify /health surfaces cold_hits and cold_cache_hits under tape.reader.
	rec := httptest.NewRecorder()
	NewHandler(f.service).HandleHealth(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d", rec.Code)
	}
	var health struct {
		Tape *struct {
			Reader struct {
				SegmentHits     uint64 `json:"segment_hits"`
				ColdHits        uint64 `json:"cold_hits"`
				ColdCacheHits   uint64 `json:"cold_cache_hits"`
				ColdFetchErrors uint64 `json:"cold_fetch_errors"`
			} `json:"reader"`
		} `json:"tape"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil || health.Tape == nil {
		t.Fatalf("unmarshal health failed: err=%v body=%s", err, rec.Body.String())
	}
	if health.Tape.Reader.ColdHits != 1 || health.Tape.Reader.ColdCacheHits < 1 || health.Tape.Reader.ColdFetchErrors != 1 {
		t.Fatalf("unexpected cold stats in /health: %+v", health.Tape.Reader)
	}
	cacheSeg := filepath.Join(f.root, "cold-cache", tapestore.SegDirName, cid, tapestore.SegmentFileName(1))
	if _, err := os.Stat(cacheSeg); err != nil {
		t.Fatalf("expected segment cached at %s: %v", cacheSeg, err)
	}
}

func TestBundleExportWithColdTieredSegment(t *testing.T) {
	const cid = "computer-cold-bundle"
	dc := newDrillComputer(t, cid)
	dc.appendEvent(computerevent.EventGenesisImported, "", nil)
	dc.appendEvent(computerevent.EventProjectionBatchRecorded, computerevent.ProjectionBatchMediaType, projectionPayload("cold-bundle-batch"))

	if err := dc.service.tapeAppender().Seal(cid); err != nil {
		t.Fatalf("Seal: %v", err)
	}
	segFile := filepath.Join(dc.root, tapestore.SegDirName, cid, tapestore.SegmentFileName(1))
	old := time.Now().Add(-15 * 24 * time.Hour)
	if err := os.Chtimes(segFile, old, old); err != nil {
		t.Fatal(err)
	}

	const bucket = "choir-bundle-cold-test"
	s3Srv := httptest.NewServer(&platformMockS3{bucket: bucket, objects: map[string][]byte{}})
	defer s3Srv.Close()
	secretsDir := t.TempDir()
	endpoint := strings.TrimPrefix(s3Srv.URL, "http://")
	if err := os.WriteFile(filepath.Join(secretsDir, "s3-repository"),
		[]byte("RESTIC_REPOSITORY=s3:http://"+endpoint+"/"+bucket+"/restic\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secretsDir, "s3-credentials"),
		[]byte("AWS_ACCESS_KEY_ID=AKIABUNDLE\nAWS_SECRET_ACCESS_KEY=BundleSecret123\nAWS_REGION=us-east-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(s3cold.EnvSecretsDir, secretsDir)

	coldClient, err := s3cold.OpenFromEnv()
	if err != nil {
		t.Fatalf("s3cold.OpenFromEnv: %v", err)
	}
	rep, err := tapestore.TierSealedSegments(context.Background(), dc.root, platformColdAdapter{coldClient}, tapestore.TierOptions{})
	if err != nil || rep.Tiered != 1 {
		t.Fatalf("TierSealedSegments failed: rep=%+v err=%v", rep, err)
	}
	dc.service.SetTapeColdFetcher(coldClient)

	// Without Reader, bundle.Export fails closed with ErrColdStoreUnavailable.
	if _, err := bundle.Export(context.Background(), dc.service.store.db, dc.root, bundle.ExportOptions{
		ComputerID: cid, Out: t.TempDir(), FromSeq: 0,
	}); !errors.Is(err, tapestore.ErrColdStoreUnavailable) {
		t.Fatalf("expected ErrColdStoreUnavailable without Reader, got %v", err)
	}

	// With Reader=service.tapeReader() (as HandleTapeFollowBundle passes), bundle.Export succeeds!
	outGood := t.TempDir()
	m, err := bundle.Export(context.Background(), dc.service.store.db, dc.root, bundle.ExportOptions{
		ComputerID: cid, Out: outGood, FromSeq: 0, Reader: dc.service.tapeReader(),
	})
	if err != nil {
		t.Fatalf("bundle.Export with cold Reader failed: %v", err)
	}
	if m.Counts.Events != 2 || m.Counts.Payloads != 1 {
		t.Fatalf("unexpected exported bundle counts: %+v", m.Counts)
	}
}
