package agentcore

// Failure list for K23-B2 retirement observability on GET /api/runtime/observability
// (docs/problems/b2-texture-source-set-retire-observability-gap-2026-12-30.md,
// claim 20261230T0605Z-k23-b2-retire-observability; written before code):
//   - B2O1 (Absent before first drain): Fresh runtime observability either
//     omits texture_source_set_retirement entirely or fabricates a last_drain
//     entry before any B2 drain has completed.
//   - B2O2 (Completed drain surfaced): After a completed B2 drain (e.g.,
//     keys_not_validated / no_tape / end), observability fails to surface
//     wakes>=1 and last_drain with stopped, timestamps, passes, ops, scanned,
//     retired, and spared counts.
//   - B2O3 (Redaction at HTTP boundary): HTTP JSON leaks raw errors, canonical
//     IDs, document IDs, or SQL text.
//   - B2O4 (Reopen reset & nil store safety): Reopening the store fails to
//     reset last_drain back to absent; a nil store panics or emits a bogus
//     texture_source_set_retirement object.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readB2RetireObservability(t *testing.T, rt *Runtime) (json.RawMessage, bool) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/runtime/observability", nil)
	req.Header.Set("X-Authenticated-User", "owner-telemetry")
	rec := httptest.NewRecorder()
	(&APIHandler{rt: rt}).HandleGuestObservability(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("observability status = %d: %s", rec.Code, rec.Body.String())
	}
	var obs map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &obs); err != nil {
		t.Fatalf("unmarshal observability: %v", err)
	}
	raw, ok := obs["texture_source_set_retirement"]
	return raw, ok
}

func TestObservabilityB2TextureSourceSetRetireCensus(t *testing.T) {
	rt := telemetryRuntime(t, "computer-b2-obs")

	// B2O1: Fresh runtime before any B2 drain -> wakes=0 and last_drain absent.
	raw, ok := readB2RetireObservability(t, rt)
	if !ok {
		t.Fatal("B2O1: expected texture_source_set_retirement on fresh runtime")
	}
	if strings.Contains(string(raw), "last_drain") {
		t.Fatalf("B2O1: fresh runtime must omit last_drain before first drain: %s", raw)
	}
	var before struct {
		Wakes int64 `json:"wakes"`
	}
	if err := json.Unmarshal(raw, &before); err != nil || before.Wakes != 0 {
		t.Fatalf("B2O1: fresh payload = %s (err=%v)", raw, err)
	}

	// B2O2: Run one real B2 backlog drain (no_tape or keys_not_validated on test store).
	if _, _, err := rt.store.RetireTextureSourceSetsBacklog(context.Background(), time.Now().UTC(), time.Millisecond, nil); err != nil {
		t.Fatalf("RetireTextureSourceSetsBacklog: %v", err)
	}
	rawAfter, ok := readB2RetireObservability(t, rt)
	if !ok {
		t.Fatal("B2O2: missing texture_source_set_retirement after drain")
	}
	var after struct {
		Wakes     int64 `json:"wakes"`
		LastDrain *struct {
			StartedAt  time.Time `json:"started_at"`
			FinishedAt time.Time `json:"finished_at"`
			Stopped    string    `json:"stopped"`
			Passes     int       `json:"passes"`
			Ops        int       `json:"ops"`
			Scanned    int       `json:"scanned"`
			Retired    int       `json:"retired"`
			Spared     []struct {
				Reason string `json:"reason"`
				Count  int    `json:"count"`
			} `json:"spared"`
		} `json:"last_drain"`
	}
	if err := json.Unmarshal(rawAfter, &after); err != nil {
		t.Fatalf("B2O2 unmarshal %s: %v", rawAfter, err)
	}
	if after.Wakes != 1 || after.LastDrain == nil {
		t.Fatalf("B2O2: expected wakes=1 and non-nil last_drain, got %s", rawAfter)
	}
	if after.LastDrain.Stopped != "no_tape" && after.LastDrain.Stopped != "keys_not_validated" && after.LastDrain.Stopped != "end" {
		t.Fatalf("B2O2: unexpected stopped enum %q in %s", after.LastDrain.Stopped, rawAfter)
	}
	if after.LastDrain.Passes != 1 || after.LastDrain.StartedAt.IsZero() || after.LastDrain.FinishedAt.IsZero() {
		t.Fatalf("B2O2: incomplete drain fields: %s", rawAfter)
	}
	// B2O3: No SQL or raw IDs in payload.
	upper := strings.ToUpper(string(rawAfter))
	for _, kw := range []string{"SELECT ", "FROM ", "WHERE ", "OBJ:CHOIR."} {
		if strings.Contains(upper, kw) {
			t.Fatalf("B2O3: observability payload leaked %q: %s", kw, rawAfter)
		}
	}

	// B2O4: Close + Reopen resets last_drain back to absent (wakes=0).
	if err := rt.store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := rt.store.Reopen(filepath.Join(t.TempDir(), "reopened.db")); err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	rawReopened, ok := readB2RetireObservability(t, rt)
	if !ok || strings.Contains(string(rawReopened), "last_drain") {
		t.Fatalf("B2O4: post-Reopen payload should reset to absent last_drain: ok=%v raw=%s", ok, rawReopened)
	}

	// B2O4: Nil store omits texture_source_set_retirement cleanly.
	origStore := rt.store
	rt.store = nil
	defer func() { rt.store = origStore }()
	if rawNil, hasNil := readB2RetireObservability(t, rt); hasNil {
		t.Fatalf("B2O4: nil store must omit texture_source_set_retirement, got %s", rawNil)
	}
}
