package vmctl

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// The combined computer status answer: what home's registry holds for a
// computer beside the placement that decides where its realization runs and,
// when placed on another site, what that site says of it now. It is read-only:
// nothing here wakes, starts or resolves a computer, and a status read never
// writes a binding on a site.
//
// The home registry row is authoritative for identity, holds and (only when
// the computer is placed on home) its state, realization epoch and data image.
// When the placement names another site, or the row is moving, recovering or
// removed, the live state/epoch come from the placement and the site's answer
// (or are unobserved, never a stale home row).
type ComputerStatus struct {
	ComputerID    string `json:"computer_id"`
	VMID          string `json:"vm_id,omitempty"`
	UserID        string `json:"user_id,omitempty"`
	DesktopID     string `json:"desktop_id,omitempty"`
	Kind          VMKind `json:"kind,omitempty"`
	WarmnessClass string `json:"warmness_class,omitempty"`
	ComputerURL   string `json:"computer_url,omitempty"`

	// State and Epoch are the home row's live state and realization epoch only
	// when OnHome is true. For a remote placement State is the placement state
	// for moving/recovering/removed and empty for a placed remote computer;
	// Epoch is 0 and never copies the stale home row.
	State        string          `json:"state,omitempty"`
	Epoch        int64           `json:"epoch,omitempty"`
	StoppedBy    string          `json:"stopped_by,omitempty"`
	LastActiveAt string          `json:"last_active_at,omitempty"`
	Held         bool            `json:"held,omitempty"`
	HoldReason   string          `json:"hold_reason,omitempty"`
	HeldBy       string          `json:"held_by,omitempty"`
	DataImage    *DataImageStats `json:"data_image,omitempty"`

	SiteID           string `json:"site_id,omitempty"`
	PlacementState   string `json:"placement_state,omitempty"`
	PlacementEpoch   int64  `json:"placement_epoch,omitempty"`
	TargetSiteID     string `json:"target_site_id,omitempty"`
	OnHome           bool   `json:"on_home,omitempty"`
	Observed         bool   `json:"observed"`
	ObservationError string `json:"observation_error,omitempty"`
	// SiteStatus is the remote site's answer when the placement names a site
	// and that site was observed. Site is checked against the placement row's
	// site before the answer is believed.
	SiteStatus *EndpointStatus `json:"site_status,omitempty"`
}

// UnmarshalJSON decodes the canonical wire shape and tolerates the common
// alternative spellings a rolling-deploy peer or test stub may use (a flat or
// differently named site status, placement_site_id, site_observed).
func (s *ComputerStatus) UnmarshalJSON(data []byte) error {
	type alias ComputerStatus
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*s = ComputerStatus(a)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	if _, ok := raw["observed"]; !ok {
		if v, ok := raw["site_observed"]; ok {
			_ = json.Unmarshal(v, &s.Observed)
		}
	}
	if s.SiteID == "" {
		if v, ok := raw["placement_site_id"]; ok {
			_ = json.Unmarshal(v, &s.SiteID)
		}
	}
	if s.SiteStatus == nil {
		for _, key := range []string{"site_status", "endpoint", "site_state"} {
			v, ok := raw[key]
			if !ok {
				continue
			}
			var ep EndpointStatus
			if json.Unmarshal(v, &ep) == nil {
				s.SiteStatus = &ep
				break
			}
		}
	}
	if s.SiteStatus == nil {
		_, hasRunning := raw["running"]
		_, hasBoot := raw["boot_epoch"]
		if hasRunning || hasBoot {
			var ep EndpointStatus
			if json.Unmarshal(data, &ep) == nil {
				s.SiteStatus = &ep
			}
		}
	}
	return nil
}

// ComputerStatuses is the body of GET /internal/vmctl/computers/status.
type ComputerStatuses struct {
	Computers []ComputerStatus `json:"computers"`
	Count     int              `json:"count"`
}

var (
	computerStatusSiteCallTimeout = 5 * time.Second
	computerStatusListTimeout     = 15 * time.Second
)

type computerStatusReadOptions struct {
	// callCtx bounds the site calls of a list read (the 15 s total deadline).
	// nil for a single-computer read, whose site call still gets 5 s.
	callCtx    context.Context
	siteSilent map[string]string
}

// HandleComputerStatus serves GET /internal/vmctl/computers/{computerID}/status.
func (h *Handler) HandleComputerStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
		return
	}
	if !isInternalCaller(r) || placement.Relayed(r) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "vmctl control endpoints are not publicly accessible"})
		return
	}
	userID := strings.TrimSpace(r.URL.Query().Get("user_id"))
	computerID := strings.TrimSpace(r.PathValue("computerID"))
	if userID == "" {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "user_id is required"})
		return
	}
	if err := placement.GuardComputer(computerID); err != nil {
		writeRefusal(w, err)
		return
	}
	if h == nil || h.registry == nil {
		writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: "computer ownership authority unavailable"})
		return
	}
	own := h.registry.GetOwnershipForComputer(userID, computerID)
	if own == nil || (own.Kind != "" && own.Kind != VMKindInteractive) {
		writeVMCTLJSON(w, http.StatusNotFound, vmctlErrorResponse{Error: "no VM found for target"})
		return
	}
	if own.UserID != userID || stableComputerID(own.UserID, own.DesktopID, own.ComputerID) != computerID {
		writeVMCTLJSON(w, http.StatusNotFound, vmctlErrorResponse{Error: "no VM found for target"})
		return
	}
	status := h.computerStatusFor(r.Context(), own, computerStatusReadOptions{})
	writeVMCTLJSON(w, http.StatusOK, status)
}

// HandleComputerStatuses serves GET /internal/vmctl/computers/status.
func (h *Handler) HandleComputerStatuses(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
		return
	}
	if !isInternalCaller(r) || placement.Relayed(r) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "vmctl control endpoints are not publicly accessible"})
		return
	}
	userID := strings.TrimSpace(r.URL.Query().Get("user_id"))
	if userID == "" {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "user_id is required"})
		return
	}
	if h == nil || h.registry == nil {
		writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: "computer ownership authority unavailable"})
		return
	}
	owns := h.registry.ListOwnerships()
	sort.SliceStable(owns, func(i, j int) bool {
		if owns[i].DesktopID != owns[j].DesktopID {
			return owns[i].DesktopID < owns[j].DesktopID
		}
		return stableComputerID(owns[i].UserID, owns[i].DesktopID, owns[i].ComputerID) <
			stableComputerID(owns[j].UserID, owns[j].DesktopID, owns[j].ComputerID)
	})
	callCtx, cancel := context.WithTimeout(r.Context(), computerStatusListTimeout)
	defer cancel()
	opts := computerStatusReadOptions{callCtx: callCtx, siteSilent: map[string]string{}}
	statuses := make([]ComputerStatus, 0, len(owns))
	for _, own := range owns {
		if own == nil || own.UserID != userID {
			continue
		}
		if own.Kind != "" && own.Kind != VMKindInteractive {
			continue
		}
		computerID := stableComputerID(own.UserID, own.DesktopID, own.ComputerID)
		// A service id is never a computer status row: refuse it before any
		// placement read, and never expose a service's row through this route.
		if err := placement.GuardComputer(computerID); err != nil {
			continue
		}
		statuses = append(statuses, h.computerStatusFor(r.Context(), own, opts))
	}
	writeVMCTLJSON(w, http.StatusOK, ComputerStatuses{Computers: statuses, Count: len(statuses)})
}

// computerStatusFor builds the combined status of one home ownership snapshot.
func (h *Handler) computerStatusFor(ctx context.Context, own *VMOwnership, opts computerStatusReadOptions) ComputerStatus {
	computerID := stableComputerID(own.UserID, own.DesktopID, own.ComputerID)
	warmness := string(own.WarmnessClass)
	if h != nil && h.registry != nil {
		warmness = string(h.registry.WarmnessClassForOwnership(own))
	}
	st := ComputerStatus{
		ComputerID:    computerID,
		VMID:          own.VMID,
		UserID:        own.UserID,
		DesktopID:     own.DesktopID,
		Kind:          own.Kind,
		WarmnessClass: warmness,
		ComputerURL:   own.ComputerURL,
		State:         string(own.State),
		Epoch:         own.Epoch,
		StoppedBy:     own.StoppedBy,
		LastActiveAt:  own.LastActiveAt.Format("2006-01-02T15:04:05.000Z"),
		Held:          own.IsHeld(),
		HoldReason:    holdReasonOf(own),
		HeldBy:        heldByOf(own),
		DataImage:     h.homeDataImageForStatus(own),
		OnHome:        true,
		Observed:      true,
	}
	// With no placement store (a development home vmctl, or a handler built
	// without one) every computer is placed on home as the ownership row says.
	if h == nil || h.placements == nil && h.placementGet == nil {
		if h != nil && h.placementSiteID != "" {
			st.SiteID = h.placementSiteID
		}
		st.PlacementState = placement.StatePlaced
		return st
	}
	readCtx := ctx
	if opts.callCtx != nil {
		readCtx = opts.callCtx
	}
	p, err := h.getComputerPlacementForStatus(readCtx, computerID)
	if err != nil {
		st.OnHome = false
		st.State = ""
		st.Epoch = 0
		st.StoppedBy = ""
		st.LastActiveAt = ""
		st.DataImage = nil
		st.Observed = false
		st.PlacementState = ""
		st.ObservationError = sanitizeStatusObservationError(err)
		return st
	}
	// A service row never reaches this path; if one is handed to us, fail
	// closed and never expose it as a computer.
	if sc.IsServiceID(p.ComputerID) || (p.Kind != "" && p.Kind != sc.KindComputer) {
		st.OnHome = false
		st.State = ""
		st.Epoch = 0
		st.StoppedBy = ""
		st.LastActiveAt = ""
		st.DataImage = nil
		st.Observed = false
		st.ObservationError = "placement unavailable"
		return st
	}
	st.PlacementState = p.State
	st.SiteID = p.SiteID
	st.PlacementEpoch = p.Epoch
	st.TargetSiteID = p.TargetSiteID
	home := h.homeSiteIDForStatus(readCtx)
	switch p.State {
	case placement.StatePlaced:
		if home == "" {
			st.OnHome = false
			st.State = ""
			st.Epoch = 0
			st.StoppedBy = ""
			st.LastActiveAt = ""
			st.DataImage = nil
			st.Observed = false
			st.ObservationError = "placement unavailable"
			return st
		}
		if p.SiteID == home {
			st.OnHome = true
			st.Observed = true
			return st
		}
		// Placed on another site: home's row is stale for live state and epoch.
		st.OnHome = false
		st.State = ""
		st.Epoch = 0
		st.StoppedBy = ""
		st.LastActiveAt = ""
		st.DataImage = nil
		ep, obsErr := h.readRemoteSiteStatus(ctx, p, opts)
		if ep == nil {
			st.Observed = false
			st.ObservationError = obsErr
			return st
		}
		// Re-read the placement after the site answered so a concurrent move
		// cannot mix this site's state with a newer epoch (or another site).
		p2, err2 := h.getComputerPlacementForStatus(readCtx, computerID)
		if err2 != nil {
			st.Observed = false
			st.ObservationError = "placement unavailable"
			return st
		}
		st.PlacementState = p2.State
		st.SiteID = p2.SiteID
		st.PlacementEpoch = p2.Epoch
		st.TargetSiteID = p2.TargetSiteID
		if p2.State != p.State || p2.SiteID != p.SiteID || p2.Epoch != p.Epoch || p2.State != placement.StatePlaced || p2.SiteID == home {
			st.Observed = false
			st.ObservationError = "placement changed during status read"
			st.State = ""
			st.Epoch = 0
			return st
		}
		st.Observed = true
		st.SiteStatus = ep
		return st
	case placement.StateMoving, placement.StateRecovering, placement.StateRemoved:
		// Never dial a site for a row that is moving, recovering or removed:
		// no site is the current realization's authority for this row.
		st.OnHome = false
		st.State = p.State
		st.Epoch = 0
		st.StoppedBy = ""
		st.LastActiveAt = ""
		st.DataImage = nil
		st.Observed = false
		return st
	default:
		st.OnHome = false
		st.State = ""
		st.Epoch = 0
		st.StoppedBy = ""
		st.LastActiveAt = ""
		st.DataImage = nil
		st.Observed = false
		st.ObservationError = "placement unavailable"
		return st
	}
}

func (h *Handler) homeDataImageForStatus(own *VMOwnership) *DataImageStats {
	if h == nil || h.registry == nil || own == nil || own.VMID == "" {
		return nil
	}
	if stats, ok := h.registry.DataImageStatsForVM(own.VMID); ok {
		cp := stats
		return &cp
	}
	return nil
}

func (h *Handler) getComputerPlacementForStatus(ctx context.Context, computerID string) (placement.Placement, error) {
	if err := placement.GuardComputer(computerID); err != nil {
		return placement.Placement{}, err
	}
	if h != nil && h.placementGet != nil {
		return h.placementGet(ctx, computerID)
	}
	if h == nil || h.placements == nil {
		return placement.Placement{}, placement.ErrNotFound
	}
	return h.placements.GetComputer(ctx, computerID)
}

func (h *Handler) homeSiteIDForStatus(ctx context.Context) string {
	if h == nil {
		return ""
	}
	if h.placements != nil {
		if home, err := h.placements.HomeSite(ctx); err == nil && strings.TrimSpace(home) != "" {
			return strings.TrimSpace(home)
		}
	}
	if site := strings.TrimSpace(h.placementSiteID); site != "" {
		return site
	}
	return ""
}

// readRemoteSiteStatus asks the site named by a placed row for its status. It
// never panics (a handler without a mover or with no endpoint is unobserved),
// bounds one call to computerStatusSiteCallTimeout, and remembers a silent site
// for the rest of a list read so a dead or slow site costs its timeout once.
func (h *Handler) readRemoteSiteStatus(ctx context.Context, p placement.Placement, opts computerStatusReadOptions) (*EndpointStatus, string) {
	site := strings.TrimSpace(p.SiteID)
	if site == "" {
		return nil, "site status observation unavailable"
	}
	if msg, silent := opts.siteSilent[site]; silent {
		return nil, msg
	}
	markSilent := func(msg string) {
		if opts.siteSilent != nil {
			opts.siteSilent[site] = msg
		}
	}
	if h == nil || h.mover == nil || h.mover.Computer == nil || h.mover.Endpoints == nil {
		return nil, "site status observation unavailable"
	}
	baseCtx := ctx
	if opts.callCtx != nil {
		baseCtx = opts.callCtx
	}
	if err := baseCtx.Err(); err != nil {
		msg := "site status observation unavailable"
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			msg = "site status observation timed out"
		}
		markSilent(msg)
		return nil, msg
	}
	mc, err := h.mover.Computer(baseCtx, p.ComputerID)
	if err != nil {
		msg := "site status observation unavailable"
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(baseCtx.Err(), context.DeadlineExceeded) {
			msg = "site status observation timed out"
		}
		markSilent(msg)
		return nil, msg
	}
	ep, err := h.mover.Endpoints(baseCtx, site)
	if err != nil || ep == nil {
		return nil, "site status observation unavailable"
	}
	callCtx, cancel := context.WithTimeout(baseCtx, computerStatusSiteCallTimeout)
	defer cancel()
	type siteResult struct {
		st  EndpointStatus
		err error
	}
	done := make(chan siteResult, 1)
	go func() {
		st, err := ep.Status(callCtx, mc, p.Epoch)
		done <- siteResult{st: st, err: err}
	}()
	select {
	case <-callCtx.Done():
		msg := "site status observation timed out"
		markSilent(msg)
		return nil, msg
	case res := <-done:
		if res.err != nil {
			msg := "site status observation unavailable"
			if errors.Is(res.err, context.DeadlineExceeded) || errors.Is(callCtx.Err(), context.DeadlineExceeded) {
				msg = "site status observation timed out"
			}
			markSilent(msg)
			return nil, msg
		}
		if res.st.Site != site {
			msg := "site status observation mismatch"
			markSilent(msg)
			return nil, msg
		}
		cp := res.st
		return &cp, ""
	}
}

// sanitizeStatusObservationError keeps raw internal errors (addresses, ports,
// SQL, URLs) off the wire: the combined status and the proxy response carry
// only a fixed, typed phrase.
func sanitizeStatusObservationError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, placement.ErrWrongKind), strings.Contains(msg, "wrong_kind"):
		return "computer status unavailable"
	case strings.Contains(msg, "timed out") || strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline"):
		return "site status observation timed out"
	case strings.Contains(msg, "changed") || strings.Contains(msg, "mismatch"):
		return "placement changed during status read"
	case errors.Is(err, placement.ErrNotFound), strings.Contains(msg, "not found"):
		return "placement unavailable"
	default:
		return "site status observation unavailable"
	}
}
