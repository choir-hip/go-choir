package agentcore

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/buildinfo"
	"github.com/yusefmosiah/go-choir/internal/persistentdisk"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Guest compact telemetry (docs/design/choir-desk-rlm-api-v0-2026-12-22.md,
// "Live Choir-in-Choir telemetry (proposed choir.telemetry.v0)").
//
// GET/HEAD /api/runtime/telemetry returns a small fixed-schema reading built
// only from in-memory counters and cheap O(1) cursor, disk and WAL reads. It
// never loads the event history, runs a metadata scan, or includes any
// secret, token, email, prompt, capture title or Texture text: only fixed
// status tokens, timestamps and numbers leave the guest.

const (
	guestTelemetryStatusOK       = "ok"
	guestTelemetryStatusDegraded = "degraded"
	guestTelemetryStatusBroken   = "broken"

	// Bounds for the two store-backed reads; a slow store leaves the field
	// unmeasured (-1) rather than holding the compact route.
	guestTelemetryDiskProbeBudget = time.Second
	guestTelemetryPendingBudget   = time.Second
	guestTelemetryPendingMax      = int64(1 << 30)
)

// guestTelemetryCompact is the guest's choir.telemetry.v0 compact reading.
// Every field is a fixed token, an RFC3339 UTC timestamp or a number.
type guestTelemetryCompact struct {
	MeasuredAt    string              `json:"measured_at"`
	Commit        string              `json:"commit"`
	Status        string              `json:"status"`
	LastFlushAt   string              `json:"last_flush_at"`
	PendingRoutes int64               `json:"pending_routes"`
	DiskUsedPct   float64             `json:"disk_used_pct"`
	WALMiB        float64             `json:"wal_mib"`
	WMQueue       WMCaptureQueueStats `json:"wm_queue"`
}

// HandleGuestTelemetry handles GET/HEAD /api/runtime/telemetry for the guest's
// owner (the same runtime auth middleware as /api/runtime/observability).
func (h *APIHandler) HandleGuestTelemetry(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeAPIJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	ownerID, err := authenticateUser(r)
	if err != nil {
		writeAPIJSON(w, http.StatusUnauthorized, apiError{Error: "authentication required"})
		return
	}
	var rt *Runtime
	if h != nil {
		rt = h.rt
	}
	resp := buildGuestTelemetryCompact(r.Context(), rt, ownerID, time.Now().UTC())
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		return
	}
	writeAPIJSON(w, http.StatusOK, resp)
}

func buildGuestTelemetryCompact(ctx context.Context, rt *Runtime, ownerID string, now time.Time) guestTelemetryCompact {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	resp := guestTelemetryCompact{
		MeasuredAt:    now.UTC().Format(time.RFC3339),
		Commit:        strings.TrimSpace(buildinfo.Commit),
		Status:        guestTelemetryStatusDegraded,
		PendingRoutes: -1,
		DiskUsedPct:   -1,
		WALMiB:        -1,
	}
	if resp.Commit == "" {
		resp.Commit = strings.TrimSpace(buildinfo.Snapshot("autoputer").Commit)
	}
	if rt == nil {
		return resp
	}
	if at := rt.lastEventFlushCompleted(); !at.IsZero() {
		resp.LastFlushAt = at.UTC().Format(time.RFC3339)
	}
	resp.WMQueue = rt.WMCaptureQueueStats()
	resp.PendingRoutes = rt.pendingCaptureRoutes(ctx, ownerID)

	diskAvailable := false
	diskWarning, diskCritical := false, false
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, guestTelemetryDiskProbeBudget)
	if usage, ok := rt.persistentDiskForHealth(probeCtx, filepath.Dir(filepath.Clean(rt.cfg.StorePath))); ok {
		status := persistentdisk.StatusFromGuestUsage(usage)
		resp.DiskUsedPct = status.UsedPercent
		diskWarning, diskCritical = status.Warning, status.Critical
		diskAvailable = true
	}
	cancel()
	if rt.store != nil {
		resp.WALMiB = float64(rt.store.WALStats().WALBytes) / (1024 * 1024)
	}

	health := rt.HealthState()
	switch {
	case health == types.HealthFailed || diskCritical:
		resp.Status = guestTelemetryStatusBroken
	case health != types.HealthReady || diskWarning || !diskAvailable:
		resp.Status = guestTelemetryStatusDegraded
	default:
		resp.Status = guestTelemetryStatusOK
	}
	return resp
}

// pendingCaptureRoutes reads the capture-router inbox head and reader cursor
// as two O(1) point reads and returns their difference, bounded. -1 means the
// store or identity was unavailable.
func (rt *Runtime) pendingCaptureRoutes(ctx context.Context, ownerID string) int64 {
	if rt == nil || rt.store == nil {
		return -1
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID := strings.TrimSpace(rt.TextureComputerID())
	if ownerID == "" || computerID == "" {
		return -1
	}
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, guestTelemetryPendingBudget)
	defer cancel()
	readCtx := withKernelReader(probeCtx)
	inbox := captureRouterInbox(ownerID)
	cursor, err := rt.store.ReaderCursor(readCtx, ownerID, computerID, learningSystemSender, inbox)
	if err != nil {
		return -1
	}
	head, err := rt.store.InboxHead(readCtx, ownerID, computerID, inbox)
	if err != nil {
		return -1
	}
	if head <= cursor {
		return 0
	}
	pending := head - cursor
	if pending > guestTelemetryPendingMax {
		pending = guestTelemetryPendingMax
	}
	return pending
}
