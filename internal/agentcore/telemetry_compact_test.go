package agentcore

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/persistentdisk"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure-first tests for the guest compact telemetry route
// (GET /api/runtime/telemetry, choir.telemetry.v0 guest side).

func TestTelemetryCompactRequiresAuthAndReturnsFixedShape(t *testing.T) {
	rt, _ := testRuntime(t)
	rt.SetHealth(types.HealthReady)
	// Deterministic disk probe: 12.5% used, no warning.
	rt.persistentDisk.statfsFn = func(string) (persistentdisk.Usage, error) {
		return persistentdisk.Usage{TotalBytes: 8 << 30, UsedBytes: 1 << 30, AvailBytes: 7 << 30}, nil
	}
	rt.wmCaptureWork.counters.ingestDropped.Store(2)
	rt.wmCaptureWork.counters.scoreDropped.Store(1)
	handler := &APIHandler{rt: rt}

	// Signed-out caller: 401.
	req := httptest.NewRequest(http.MethodGet, "/api/runtime/telemetry", nil)
	rec := httptest.NewRecorder()
	handler.HandleGuestTelemetry(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("signed-out telemetry = %d, want 401: %s", rec.Code, rec.Body.String())
	}

	// Authenticated caller: compact fixed shape.
	req = httptest.NewRequest(http.MethodGet, "/api/runtime/telemetry", nil)
	req.Header.Set("X-Authenticated-User", "owner-telemetry")
	rec = httptest.NewRecorder()
	handler.HandleGuestTelemetry(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("telemetry = %d %s", rec.Code, rec.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode telemetry: %v (%s)", err, rec.Body.String())
	}
	wantKeys := []string{"measured_at", "commit", "status", "last_flush_at", "pending_routes", "disk_used_pct", "wal_mib", "wm_queue"}
	if len(raw) != len(wantKeys) {
		t.Fatalf("telemetry keys = %v, want exactly %v", keysOf(raw), wantKeys)
	}
	for _, key := range wantKeys {
		if _, ok := raw[key]; !ok {
			t.Fatalf("telemetry missing key %q: %s", key, rec.Body.String())
		}
	}
	var body struct {
		MeasuredAt    string  `json:"measured_at"`
		Commit        string  `json:"commit"`
		Status        string  `json:"status"`
		LastFlushAt   string  `json:"last_flush_at"`
		PendingRoutes int64   `json:"pending_routes"`
		DiskUsedPct   float64 `json:"disk_used_pct"`
		WALMiB        float64 `json:"wal_mib"`
		WMQueue       struct {
			IngestQueued   int64 `json:"ingest_queued"`
			IngestEnqueued int64 `json:"ingest_enqueued"`
			IngestDropped  int64 `json:"ingest_dropped"`
			ScoreQueued    int64 `json:"score_queued"`
			ScoreEnqueued  int64 `json:"score_enqueued"`
			ScoreDropped   int64 `json:"score_dropped"`
		} `json:"wm_queue"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode telemetry body: %v", err)
	}
	if _, err := time.Parse(time.RFC3339, body.MeasuredAt); err != nil {
		t.Fatalf("measured_at %q is not RFC3339: %v", body.MeasuredAt, err)
	}
	if body.Commit == "" {
		t.Fatal("commit is empty")
	}
	if body.Status != "ok" {
		t.Fatalf("status = %q, want ok", body.Status)
	}
	if body.LastFlushAt != "" {
		t.Fatalf("last_flush_at = %q, want empty before a flush", body.LastFlushAt)
	}
	if body.DiskUsedPct != 12.5 {
		t.Fatalf("disk_used_pct = %v, want 12.5", body.DiskUsedPct)
	}
	if body.WALMiB < 0 {
		t.Fatalf("wal_mib = %v, want >= 0", body.WALMiB)
	}
	if body.PendingRoutes < 0 {
		t.Fatalf("pending_routes = %d, want >= 0 on a fresh store", body.PendingRoutes)
	}
	if body.WMQueue.IngestDropped != 2 || body.WMQueue.ScoreDropped != 1 {
		t.Fatalf("wm_queue = %+v, want ingest_dropped=2 score_dropped=1", body.WMQueue)
	}
	// Safety invariant: fixed tokens, timestamps and numbers only.
	for _, forbidden := range []string{"owner-telemetry", "Bearer", "sk-", "@", "title", "prompt"} {
		if strings.Contains(rec.Body.String(), forbidden) {
			t.Fatalf("telemetry leaked %q: %s", forbidden, rec.Body.String())
		}
	}
}

func TestTelemetryCompactRecordsLastFlushAtAndRejectsNonGet(t *testing.T) {
	rt, _ := testRuntime(t)
	rt.persistentDisk.statfsFn = func(string) (persistentdisk.Usage, error) {
		return persistentdisk.Usage{TotalBytes: 8 << 30, UsedBytes: 1 << 30, AvailBytes: 7 << 30}, nil
	}
	at := time.Date(2026, 12, 22, 21, 0, 0, 0, time.UTC)
	rt.recordEventFlushCompleted(at)

	handler := &APIHandler{rt: rt}
	req := httptest.NewRequest(http.MethodPost, "/api/runtime/telemetry", nil)
	req.Header.Set("X-Authenticated-User", "owner-telemetry")
	rec := httptest.NewRecorder()
	handler.HandleGuestTelemetry(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST telemetry = %d, want 405", rec.Code)
	}

	req = httptest.NewRequest(http.MethodHead, "/api/runtime/telemetry", nil)
	req.Header.Set("X-Authenticated-User", "owner-telemetry")
	rec = httptest.NewRecorder()
	handler.HandleGuestTelemetry(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HEAD telemetry = %d, want 200", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("HEAD telemetry returned a body: %q", rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/runtime/telemetry", nil)
	req.Header.Set("X-Authenticated-User", "owner-telemetry")
	rec = httptest.NewRecorder()
	handler.HandleGuestTelemetry(rec, req)
	var body struct {
		LastFlushAt string `json:"last_flush_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.LastFlushAt != "2026-12-22T21:00:00Z" {
		t.Fatalf("last_flush_at = %q, want 2026-12-22T21:00:00Z", body.LastFlushAt)
	}
}

func keysOf(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestTelemetryExpandedPaperVolume(t *testing.T) {
	rt, _ := testRuntime(t)
	rt.SetHealth(types.HealthReady)
	rt.persistentDisk.statfsFn = func(string) (persistentdisk.Usage, error) {
		return persistentdisk.Usage{TotalBytes: 134951424000, UsedBytes: 105665146880, AvailBytes: 29286277120}, nil
	}
	got := buildGuestTelemetryCompact(t.Context(), rt, "owner-telemetry", time.Now())
	if got.Status != "ok" || got.DiskUsedPct < 78 || got.DiskUsedPct > 79 {
		t.Fatalf("status %s at %.1f%%", got.Status, got.DiskUsedPct)
	}
}
