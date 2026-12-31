package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/buildinfo"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// Live Choir-in-Choir telemetry (docs/design/choir-desk-rlm-api-v0-2026-12-22.md,
// "Live Choir-in-Choir telemetry (proposed choir.telemetry.v0)").
//
// GET/HEAD /api/desk/choir/telemetry is the host's owner-only aggregate. It
// checks the same platform-operator gate as the operator diagnostics and
// capacity routes, then combines bounded readings from the proxy build, the
// Paper guest's compact route, the vmctl computer inventory and the public
// front page. A missing or failed guest is never reported healthy, unmeasured
// numbers are -1, and no secret, host token or owner email is returned.

const (
	choirTelemetryPath          = "/api/desk/choir/telemetry"
	choirPublicTelemetryPath    = "/api/desk/choir/public-telemetry"
	choirTelemetrySchemaVersion = "choir.telemetry.v0"
	choirTelemetryTierOwner     = "owner"
	choirTelemetryTierPublic    = "public"
)

// choirPublicTelemetryCacheTTL bounds how often unauthenticated callers trigger
// a coarse live paper probe. A var so tests can shrink it.
var choirPublicTelemetryCacheTTL = 15 * time.Second

type choirPublicTelemetryEntry struct {
	body      []byte
	expiresAt time.Time
	inflight  chan struct{}
}

// Staleness bounds match the Exact client's fail-closed ceiling: a reading
// older than ten minutes, dated more than a minute ahead, or missing its
// timestamp is stale.
const (
	choirTelemetryStaleAfter = 10 * time.Minute
	choirTelemetryFutureSkew = time.Minute
)

// choirTelemetrySourceTimeout bounds each source read. A var so tests can
// shorten it.
var choirTelemetrySourceTimeout = 3 * time.Second

// choirTelemetryNow is the handler's clock; a test may replace it.
var choirTelemetryNow = time.Now

type choirTelemetryResponse struct {
	SchemaVersion string                   `json:"schemaVersion"`
	Tier          string                   `json:"tier"`
	MeasuredAt    string                   `json:"measuredAt"`
	Stale         bool                     `json:"stale"`
	Sources       []choirTelemetrySource   `json:"sources"`
	Health        choirTelemetryHealth     `json:"health"`
	Computers     []choirTelemetryComputer `json:"computers"`
	Activity      []choirTelemetryActivity `json:"activity"`
}

type choirTelemetrySource struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	MeasuredAt string `json:"measuredAt"`
	Detail     string `json:"detail"`
}

type choirTelemetryHealth struct {
	Status         string  `json:"status"`
	Summary        string  `json:"summary"`
	NewestStoryMin float64 `json:"newestStoryMin"`
	DiskUsedPct    float64 `json:"diskUsedPct"`
	WALMiB         float64 `json:"walMiB"`
	PendingRoutes  int64   `json:"pendingRoutes"`
	LastFlushAt    string  `json:"lastFlushAt"`
}

type choirTelemetryComputer struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	Role        string  `json:"role"`
	State       string  `json:"state"`
	Commit      string  `json:"commit"`
	RSSGiB      float64 `json:"rssGiB"`
	DiskUsedPct float64 `json:"diskUsedPct"`
}

// choirTelemetryActivity is reserved for the Live tab's activity feed. The
// route returns an empty array in v0.
type choirTelemetryActivity struct{}

// choirTelemetryGuestReading is the Paper guest's compact reading as the host
// consumes it. Numeric fields are pointers so a missing field is unmeasured
// (-1) rather than a healthy zero.
type choirTelemetryGuestReading struct {
	MeasuredAt    string   `json:"measured_at"`
	Commit        string   `json:"commit"`
	Status        string   `json:"status"`
	LastFlushAt   string   `json:"last_flush_at"`
	PendingRoutes *int64   `json:"pending_routes"`
	DiskUsedPct   *float64 `json:"disk_used_pct"`
	WALMiB        *float64 `json:"wal_mib"`
}

type choirTelemetryPaperResult struct {
	source     choirTelemetrySource
	reading    *choirTelemetryGuestReading
	computerID string
}

// HandleChoirPublicTelemetry serves GET/HEAD /api/desk/choir/public-telemetry.
// It returns coarse public paper health (status and rounded newest story age)
// with zero owner diagnostics, build commits, VM/computer IDs, or internal error
// codes. A short singleflight cache bounds fan-out from unauthenticated callers.
func (h *Handler) HandleChoirPublicTelemetry(w http.ResponseWriter, r *http.Request) {
	stripClientSuppliedHeaders(r)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=15")
	body := h.cachedChoirPublicTelemetry(r.Context())
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(body)
}

func (h *Handler) cachedChoirPublicTelemetry(ctx context.Context) []byte {
	now := choirTelemetryNow().UTC()
	for {
		h.choirPublicTelemetryMu.Lock()
		if len(h.choirPublicTelemetryCache.body) > 0 && now.Before(h.choirPublicTelemetryCache.expiresAt) {
			body := h.choirPublicTelemetryCache.body
			h.choirPublicTelemetryMu.Unlock()
			return body
		}
		if ch := h.choirPublicTelemetryCache.inflight; ch != nil {
			h.choirPublicTelemetryMu.Unlock()
			select {
			case <-ch:
				now = choirTelemetryNow().UTC()
				continue
			case <-ctx.Done():
				body, _ := json.Marshal(buildChoirPublicUnavailable(choirTelemetryNow().UTC()))
				return body
			}
		}
		ch := make(chan struct{})
		h.choirPublicTelemetryCache.inflight = ch
		h.choirPublicTelemetryMu.Unlock()

		var body []byte
		var completed bool
		func() {
			defer func() {
				h.choirPublicTelemetryMu.Lock()
				if completed {
					h.choirPublicTelemetryCache.body = body
					h.choirPublicTelemetryCache.expiresAt = choirTelemetryNow().UTC().Add(choirPublicTelemetryCacheTTL)
				}
				h.choirPublicTelemetryCache.inflight = nil
				close(ch)
				h.choirPublicTelemetryMu.Unlock()
			}()
			// Probe with a detached bounded context so one caller cancelling does
			// not fail siblings waiting on the shared flight.
			probeCtx, cancel := context.WithTimeout(context.Background(), choirTelemetrySourceTimeout)
			resp := h.collectChoirPublicTelemetry(probeCtx)
			cancel()
			body, _ = json.Marshal(resp)
			completed = true
		}()
		return body
	}
}

func buildChoirPublicUnavailable(now time.Time) choirTelemetryResponse {
	measuredAt := now.UTC().Format(time.RFC3339)
	return choirTelemetryResponse{
		SchemaVersion: choirTelemetrySchemaVersion,
		Tier:          choirTelemetryTierPublic,
		MeasuredAt:    measuredAt,
		Stale:         true,
		Sources: []choirTelemetrySource{
			{Name: "paper", Status: "unavailable", MeasuredAt: measuredAt, Detail: "Live paper check unavailable."},
			{Name: "front_page", Status: "unavailable", MeasuredAt: measuredAt, Detail: "Live front page unavailable."},
		},
		Health: choirTelemetryHealth{
			Status: "unknown", Summary: "Live paper status is unknown.",
			NewestStoryMin: -1, DiskUsedPct: -1, WALMiB: -1, PendingRoutes: -1, LastFlushAt: "",
		},
		Computers: []choirTelemetryComputer{},
		Activity:  []choirTelemetryActivity{},
	}
}

func (h *Handler) collectChoirPublicTelemetry(ctx context.Context) choirTelemetryResponse {
	if ctx == nil {
		ctx = context.Background()
	}
	now := choirTelemetryNow().UTC()
	measuredAt := now.Format(time.RFC3339)

	var (
		paperRes       choirTelemetryPaperResult
		newestStoryMin = -1.0
	)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		srcCtx, cancel := context.WithTimeout(ctx, choirTelemetrySourceTimeout)
		defer cancel()
		paperRes = h.probeChoirTelemetryPaper(srcCtx, nil, now)
	}()
	go func() {
		defer wg.Done()
		srcCtx, cancel := context.WithTimeout(ctx, choirTelemetrySourceTimeout)
		defer cancel()
		newestStoryMin = h.probeChoirTelemetryFront(srcCtx, now)
	}()
	wg.Wait()

	paperStatus := "unknown"
	paperDetail := "Live paper check unknown."
	healthStatus := "unknown"
	healthSummary := "Live paper status is unknown."
	switch {
	case paperRes.source.Status == "ok" && paperRes.reading != nil:
		if choirTelemetryMeasuredAtStale(paperRes.source.MeasuredAt, now) {
			paperStatus = "stale"
			paperDetail = "Live paper check stale."
			healthStatus = "degraded"
			healthSummary = "Live paper status is stale."
			break
		}
		paperStatus = "ok"
		paperDetail = "Coarse live paper check."
		switch strings.TrimSpace(paperRes.reading.Status) {
		case "ok":
			healthStatus = "ok"
			healthSummary = "Live paper is answering."
		case "degraded":
			healthStatus = "degraded"
			healthSummary = "Live paper is degraded."
		case "broken":
			healthStatus = "broken"
			healthSummary = "Live paper is reporting broken."
		default:
			paperStatus = "unknown"
			paperDetail = "Live paper check unknown."
		}
	case paperRes.source.Status == "unavailable":
		paperStatus = "unavailable"
		paperDetail = "Live paper check unavailable."
		healthStatus = "degraded"
		healthSummary = "Live paper status is unavailable."
	case paperRes.source.Status == "stale":
		paperStatus = "stale"
		paperDetail = "Live paper check stale."
		healthStatus = "degraded"
		healthSummary = "Live paper status is unavailable."
	}

	frontStatus := "unavailable"
	frontDetail := "Live front page unavailable."
	roundedStoryMin := -1.0
	if newestStoryMin >= 0 {
		frontStatus = "ok"
		frontDetail = "Coarse front page age."
		roundedStoryMin = math.Round(newestStoryMin*10) / 10
	}

	paperMeasuredAt := measuredAt
	if paperRes.source.Status == "ok" {
		if at, err := time.Parse(time.RFC3339, strings.TrimSpace(paperRes.source.MeasuredAt)); err == nil {
			paperMeasuredAt = at.UTC().Format(time.RFC3339)
		}
	}

	return choirTelemetryResponse{
		SchemaVersion: choirTelemetrySchemaVersion,
		Tier:          choirTelemetryTierPublic,
		MeasuredAt:    measuredAt,
		Stale:         choirTelemetryMeasuredAtStale(measuredAt, now),
		Sources: []choirTelemetrySource{
			{Name: "paper", Status: paperStatus, MeasuredAt: paperMeasuredAt, Detail: paperDetail},
			{Name: "front_page", Status: frontStatus, MeasuredAt: measuredAt, Detail: frontDetail},
		},
		Health: choirTelemetryHealth{
			Status:         healthStatus,
			Summary:        healthSummary,
			NewestStoryMin: roundedStoryMin,
			DiskUsedPct:    -1,
			WALMiB:         -1,
			PendingRoutes:  -1,
			LastFlushAt:    "",
		},
		Computers: []choirTelemetryComputer{},
		Activity:  []choirTelemetryActivity{},
	}
}

// HandleChoirTelemetry serves GET/HEAD /api/desk/choir/telemetry.
func (h *Handler) HandleChoirTelemetry(w http.ResponseWriter, r *http.Request) {
	stripClientSuppliedHeaders(r)
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	authResult, ok := h.authorizePlatformOperator(w, r)
	if !ok {
		return
	}
	resp := h.collectChoirTelemetry(r.Context(), authResult)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func (h *Handler) collectChoirTelemetry(ctx context.Context, caller *AuthResult) choirTelemetryResponse {
	if ctx == nil {
		ctx = context.Background()
	}
	now := choirTelemetryNow().UTC()
	measuredAt := now.Format(time.RFC3339)

	hostSource := choirTelemetrySource{Name: "host", Status: "ok", MeasuredAt: measuredAt, Detail: "build identity read"}
	info := buildinfo.Snapshot("proxy")
	if commit := strings.TrimSpace(info.Commit); commit == "" {
		hostSource.Status = "unknown"
		hostSource.Detail = "build identity unavailable"
	} else {
		hostSource.Detail = "commit=" + commit
	}

	var (
		paperRes       choirTelemetryPaperResult
		computersSrc   choirTelemetrySource
		computers      []choirTelemetryComputer
		newestStoryMin = -1.0
	)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		srcCtx, cancel := context.WithTimeout(ctx, choirTelemetrySourceTimeout)
		defer cancel()
		paperRes = h.probeChoirTelemetryPaper(srcCtx, caller, now)
	}()
	go func() {
		defer wg.Done()
		srcCtx, cancel := context.WithTimeout(ctx, choirTelemetrySourceTimeout)
		defer cancel()
		computersSrc, computers = h.probeChoirTelemetryComputers(srcCtx, now)
	}()
	go func() {
		defer wg.Done()
		srcCtx, cancel := context.WithTimeout(ctx, choirTelemetrySourceTimeout)
		defer cancel()
		newestStoryMin = h.probeChoirTelemetryFront(srcCtx, now)
	}()
	wg.Wait()

	if paperRes.computerID != "" && paperRes.reading != nil && paperRes.reading.DiskUsedPct != nil {
		for i := range computers {
			if computers[i].ID == paperRes.computerID {
				computers[i].DiskUsedPct = *paperRes.reading.DiskUsedPct
			}
		}
	}
	if computers == nil {
		computers = []choirTelemetryComputer{}
	}
	health := buildChoirTelemetryHealth(hostSource, paperRes.source, computersSrc, paperRes.reading, newestStoryMin)

	return choirTelemetryResponse{
		SchemaVersion: choirTelemetrySchemaVersion,
		Tier:          choirTelemetryTierOwner,
		MeasuredAt:    measuredAt,
		Stale:         choirTelemetryMeasuredAtStale(measuredAt, now),
		Sources:       []choirTelemetrySource{hostSource, paperRes.source, computersSrc},
		Health:        health,
		Computers:     computers,
		Activity:      []choirTelemetryActivity{},
	}
}

// choirTelemetryMeasuredAtStale mirrors the Exact client's fail-closed rule:
// missing, unparseable, future-dated or too-old timestamps are stale.
func choirTelemetryMeasuredAtStale(measuredAt string, now time.Time) bool {
	at, err := time.Parse(time.RFC3339, strings.TrimSpace(measuredAt))
	if err != nil || now.IsZero() {
		return true
	}
	if at.Sub(now) > choirTelemetryFutureSkew {
		return true
	}
	return now.Sub(at) > choirTelemetryStaleAfter
}

func (h *Handler) probeChoirTelemetryPaper(ctx context.Context, caller *AuthResult, now time.Time) choirTelemetryPaperResult {
	measuredAt := now.UTC().Format(time.RFC3339)
	base, ownerID, computerID, failStatus, failDetail := h.choirTelemetryPaperTarget(ctx, caller)
	res := choirTelemetryPaperResult{computerID: computerID}
	if failDetail != "" {
		res.source = choirTelemetrySource{Name: "paper_guest", Status: failStatus, MeasuredAt: measuredAt, Detail: failDetail}
		return res
	}
	status, body, err := h.paperCall(ctx, base, http.MethodGet, "/api/runtime/telemetry", ownerID, nil)
	if err != nil {
		detail := "unreachable"
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			detail = "timeout"
		}
		res.source = choirTelemetrySource{Name: "paper_guest", Status: "unavailable", MeasuredAt: measuredAt, Detail: detail}
		return res
	}
	if status != http.StatusOK {
		res.source = choirTelemetrySource{Name: "paper_guest", Status: "unavailable", MeasuredAt: measuredAt, Detail: fmt.Sprintf("http_%d", status)}
		return res
	}
	var reading choirTelemetryGuestReading
	if err := json.Unmarshal(body, &reading); err != nil {
		res.source = choirTelemetrySource{Name: "paper_guest", Status: "unavailable", MeasuredAt: measuredAt, Detail: "invalid_response"}
		return res
	}
	reading.Status = strings.TrimSpace(reading.Status)
	switch reading.Status {
	case "ok", "degraded", "broken":
	default:
		res.source = choirTelemetrySource{Name: "paper_guest", Status: "unavailable", MeasuredAt: measuredAt, Detail: "invalid_status"}
		return res
	}
	if at, err := time.Parse(time.RFC3339, strings.TrimSpace(reading.MeasuredAt)); err == nil {
		measuredAt = at.UTC().Format(time.RFC3339)
	}
	res.reading = &reading
	res.source = choirTelemetrySource{Name: "paper_guest", Status: "ok", MeasuredAt: measuredAt, Detail: "guest_" + reading.Status}
	return res
}

// choirTelemetryPaperTarget resolves the Paper computer's guest URL without
// waking it. A computer that is not active or has no address is unavailable.
func (h *Handler) choirTelemetryPaperTarget(ctx context.Context, caller *AuthResult) (base, ownerID, computerID, failStatus, failDetail string) {
	if h == nil || h.cfg == nil {
		return "", "", "", "unknown", "not_configured"
	}
	tiers, err := platformRoster()
	if err != nil {
		return "", "", "", "unknown", "roster_unavailable"
	}
	ids := tiers.PlatformComputerIDs()
	if len(ids) == 0 {
		return "", "", "", "unknown", "no_paper_computer"
	}
	paperID := ids[0]
	if h.vmctlClient != nil {
		target, _, _ := h.platformComputerOwnership(ctx, paperID)
		if target == nil {
			return "", "", paperID, "unavailable", "authority_unavailable"
		}
		if strings.TrimSpace(target.State) != "active" {
			return "", "", paperID, "unavailable", "inactive"
		}
		if strings.TrimSpace(target.ComputerURL) == "" {
			return "", "", paperID, "unavailable", "no_url"
		}
		return strings.TrimSpace(target.ComputerURL), strings.TrimSpace(target.UserID), paperID, "", ""
	}
	if h.cfg.AllowDirectAutoputerForTests && strings.TrimSpace(h.cfg.ComputerURL) != "" {
		userID := ""
		if caller != nil {
			userID = strings.TrimSpace(caller.UserID)
		}
		return strings.TrimSpace(h.cfg.ComputerURL), userID, paperID, "", ""
	}
	return "", "", paperID, "unknown", "not_configured"
}

func (h *Handler) probeChoirTelemetryComputers(ctx context.Context, now time.Time) (choirTelemetrySource, []choirTelemetryComputer) {
	measuredAt := now.UTC().Format(time.RFC3339)
	if h == nil || h.vmctlClient == nil {
		return choirTelemetrySource{Name: "computers", Status: "unknown", MeasuredAt: measuredAt, Detail: "not_configured"}, []choirTelemetryComputer{}
	}
	owns, err := h.vmctlClient.ListOwnershipsContext(ctx)
	if err != nil {
		// A vmctl that does not serve the list endpoint (or a list timeout)
		// still names the platform computers by id; read those one by one.
		out := make([]choirTelemetryComputer, 0)
		if tiers, tierErr := platformRoster(); tierErr == nil {
			for _, id := range tiers.PlatformComputerIDs() {
				if own, lookupErr := h.vmctlClient.LookupComputerByIDContext(ctx, id); lookupErr == nil && own != nil {
					if c, ok := choirTelemetryComputerFromOwnership(own.ComputerID, own.DesktopID, own.State, own.ReportedRelease, own.MemoryRSSBytes); ok {
						out = append(out, c)
					}
				}
			}
		}
		if len(out) == 0 {
			return choirTelemetrySource{Name: "computers", Status: "unavailable", MeasuredAt: measuredAt, Detail: "unavailable"}, []choirTelemetryComputer{}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
		return choirTelemetrySource{
			Name: "computers", Status: "ok", MeasuredAt: measuredAt,
			Detail: fmt.Sprintf("computers=%d", len(out)),
		}, out
	}
	out := make([]choirTelemetryComputer, 0, len(owns))
	for _, own := range owns {
		if c, ok := choirTelemetryComputerFromOwnership(own.ComputerID, own.DesktopID, own.State, own.ReportedRelease, own.MemoryRSSBytes); ok {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return choirTelemetrySource{
		Name: "computers", Status: "ok", MeasuredAt: measuredAt,
		Detail: fmt.Sprintf("computers=%d", len(out)),
	}, out
}

func choirTelemetryComputerFromOwnership(id, desktopID, state string, release *vmctl.ReportedRelease, rssBytes uint64) (choirTelemetryComputer, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return choirTelemetryComputer{}, false
	}
	label := strings.TrimSpace(desktopID)
	if label == "" {
		label = id
	}
	role := computerRole(desktopID)
	if role == "" {
		role = "interactive"
	}
	state = strings.TrimSpace(state)
	if state == "" {
		state = "unknown"
	}
	commit := ""
	if release != nil {
		commit = strings.TrimSpace(release.BuildCommit)
		if commit == "" {
			commit = strings.TrimSpace(release.CodeCommit)
		}
	}
	rssGiB := -1.0
	if rssBytes > 0 {
		rssGiB = float64(rssBytes) / (1024 * 1024 * 1024)
	}
	return choirTelemetryComputer{
		ID: id, Label: label, Role: role, State: state, Commit: commit,
		RSSGiB: rssGiB, DiskUsedPct: -1,
	}, true
}

func (h *Handler) probeChoirTelemetryFront(ctx context.Context, now time.Time) float64 {
	if h == nil || h.cfg == nil || strings.TrimSpace(h.cfg.CorpusdURL) == "" {
		return -1
	}
	status, raw, err := h.corpusdCall(ctx, http.MethodGet, "/internal/platform/publications/front?limit=50", "", nil)
	if err != nil || status != http.StatusOK {
		return -1
	}
	var page platform.FrontPage
	if err := json.Unmarshal(raw, &page); err != nil {
		return -1
	}
	var newest time.Time
	for _, story := range page.Stories {
		if story.UpdatedAt.After(newest) {
			newest = story.UpdatedAt
		}
	}
	if newest.IsZero() {
		return -1
	}
	minutes := now.Sub(newest).Minutes()
	if minutes < 0 {
		minutes = 0
	}
	return minutes
}

func buildChoirTelemetryHealth(host, guest, computers choirTelemetrySource, reading *choirTelemetryGuestReading, newestStoryMin float64) choirTelemetryHealth {
	health := choirTelemetryHealth{
		Status:         "unknown",
		Summary:        "telemetry unknown",
		NewestStoryMin: newestStoryMin,
		DiskUsedPct:    -1,
		WALMiB:         -1,
		PendingRoutes:  -1,
		LastFlushAt:    "",
	}
	guestStatus := ""
	if reading != nil {
		guestStatus = strings.TrimSpace(reading.Status)
		if reading.DiskUsedPct != nil {
			health.DiskUsedPct = *reading.DiskUsedPct
		}
		if reading.WALMiB != nil {
			health.WALMiB = *reading.WALMiB
		}
		if reading.PendingRoutes != nil {
			health.PendingRoutes = *reading.PendingRoutes
		}
		health.LastFlushAt = validChoirTelemetryTimestamp(reading.LastFlushAt)
	}
	switch {
	case guest.Status == "ok" && guestStatus == "broken":
		health.Status = "broken"
		health.Summary = "paper guest broken"
	case guest.Status == "ok" && guestStatus == "degraded":
		health.Status = "degraded"
		health.Summary = "paper guest degraded"
	case guest.Status == "ok" && guestStatus == "ok":
		switch {
		case host.Status != "ok":
			health.Status = "degraded"
			health.Summary = "host degraded"
		case computers.Status != "ok":
			health.Status = "degraded"
			health.Summary = "computers " + computers.Status
		default:
			health.Status = "ok"
			health.Summary = "all sources ok"
		}
	case guest.Status == "unavailable":
		health.Status = "degraded"
		health.Summary = "paper guest unavailable"
	case guest.Status == "stale":
		health.Status = "degraded"
		health.Summary = "paper guest stale"
	default:
		health.Status = "unknown"
		health.Summary = "paper guest unknown"
	}
	return health
}

// validChoirTelemetryTimestamp returns a trimmed RFC3339 timestamp or "" when
// the guest sent an invalid one, so a malformed token never reaches the client.
func validChoirTelemetryTimestamp(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if _, err := time.Parse(time.RFC3339, raw); err != nil {
		return ""
	}
	return raw
}
