package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerversion"
	"github.com/yusefmosiah/go-choir/internal/persistentdisk"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/routeledger"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

type computeStatusResponse struct {
	Status          string                     `json:"status"`
	Service         string                     `json:"service"`
	GeneratedAt     string                     `json:"generated_at"`
	CurrentComputer computeComputer            `json:"current_computer"`
	Computers       []computeComputer          `json:"computers"`
	Runtime         *computeRuntimeStatus      `json:"runtime,omitempty"`
	Recovery        *computeRecoveryStatus     `json:"recovery,omitempty"`
	PersistentDisk  *persistentdisk.Status     `json:"persistent_disk,omitempty"`
	Capabilities    computeMonitorCapabilities `json:"capabilities"`
	Warnings        []string                   `json:"warnings,omitempty"`
}

type computeComputer struct {
	ComputerID        string                    `json:"computer_id,omitempty"`
	DesktopID         string                    `json:"desktop_id"`
	Role              string                    `json:"role,omitempty"`
	Current           bool                      `json:"current,omitempty"`
	Kind              string                    `json:"kind"`
	State             string                    `json:"state"`
	WarmnessClass     string                    `json:"warmness_class"`
	Epoch             int64                     `json:"epoch,omitempty"`
	StoppedBy         string                    `json:"stopped_by,omitempty"`
	LastActiveAt      string                    `json:"last_active_at,omitempty"`
	Protection        string                    `json:"protection"`
	Reclaimable       bool                      `json:"reclaimable"`
	RecoveryEligible  bool                      `json:"recovery_eligible"`
	LookupStatus      string                    `json:"lookup_status"`
	ImmutableIdentity *computeImmutableIdentity `json:"immutable_identity,omitempty"`

	// Home registry holds (carried for local and remote placements alike).
	Held       bool   `json:"held,omitempty"`
	HoldReason string `json:"hold_reason,omitempty"`
	HeldBy     string `json:"held_by,omitempty"`

	// Placement and remote-site observation (additive; omitted for a computer
	// on home with no placement read).
	SiteID           string `json:"site_id,omitempty"`
	PlacementState   string `json:"placement_state,omitempty"`
	PlacementEpoch   int64  `json:"placement_epoch,omitempty"`
	SiteObserved     bool   `json:"site_observed,omitempty"`
	ObservationError string `json:"observation_error,omitempty"`
}

type computeImmutableIdentity struct {
	ComputerVersion         computerversion.ComputerVersion `json:"computer_version"`
	CodeCommit              string                          `json:"code_commit"`
	RouteGeneration         uint64                          `json:"route_generation"`
	RouteReceiptID          string                          `json:"route_receipt_id"`
	TransitionKind          routeledger.TransitionKind      `json:"transition_kind"`
	ApprovalRef             string                          `json:"approval_ref"`
	PromotionCertificateRef string                          `json:"promotion_certificate_ref"`
	RouteAbsent             bool                            `json:"route_absent,omitempty"`
	Joined                  bool                            `json:"joined"`
}

type computeRuntimeStatus struct {
	Reachable        bool                   `json:"reachable"`
	Status           string                 `json:"status,omitempty"`
	Service          string                 `json:"service,omitempty"`
	RuntimeHealth    string                 `json:"runtime_health,omitempty"`
	RunningRuns      int                    `json:"running_runs,omitempty"`
	ObservationError string                 `json:"observation_error,omitempty"`
	PersistentDisk   *persistentdisk.Status `json:"persistent_disk,omitempty"`
}

type computeMonitorCapabilities struct {
	StatusAPI                bool     `json:"status_api"`
	WakeCurrentComputer      bool     `json:"wake_current_computer"`
	StopCurrentComputer      bool     `json:"stop_current_computer"`
	DesktopStateRecovery     bool     `json:"desktop_state_recovery"`
	LazyAppHydration         bool     `json:"lazy_app_hydration"`
	ArbitraryProcessKill     bool     `json:"arbitrary_process_kill"`
	UnsupportedRecoveryModes []string `json:"unsupported_recovery_modes,omitempty"`
}

type computeRecoveryRequest struct {
	ExpectedOwner    string `json:"expected_owner,omitempty"`
	ExpectedComputer string `json:"expected_computer,omitempty"`
	Action           string `json:"action"`
	DesktopID        string `json:"desktop_id,omitempty"`
}

type computeRecoveryResponse struct {
	OK              bool                   `json:"ok"`
	Action          string                 `json:"action"`
	CurrentComputer computeComputer        `json:"current_computer"`
	Runtime         *computeRuntimeStatus  `json:"runtime,omitempty"`
	Recovery        *computeRecoveryStatus `json:"recovery,omitempty"`
}

func (h *Handler) HandleComputeStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}

	authResult, err := h.authenticate(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return
	}
	if !h.authorizeAPIKeyScope(w, r, authResult) {
		return
	}

	desktopID := requestDesktopID(r)
	// Owner-wide keys: named target optional for read-only status (enumerated
	// below shows every owned interactive computer); when a computer_id is
	// provided the exact join must hold. Bound keys: exact join as today.
	computerTarget := (*resolvedComputerTarget)(nil)
	if authResult.AuthMethod != "api_key" || strings.TrimSpace(authResult.ComputerID) != "" || computerIDFromRequest(r) != "" {
		var ok bool
		computerTarget, ok = h.requireAPIKeyComputerTarget(w, r, authResult, "", desktopID)
		if !ok {
			return
		}
		if computerTarget != nil && computerTarget.DesktopID != "" {
			desktopID = computerTarget.DesktopID
		}
	}
	resp := computeStatusResponse{
		Status:      "ok",
		Service:     "compute-monitor",
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		CurrentComputer: computeComputer{
			DesktopID:        desktopID,
			Role:             computerRole(desktopID),
			Current:          true,
			Kind:             "interactive",
			State:            "unknown",
			WarmnessClass:    "unknown",
			Protection:       "status unavailable",
			LookupStatus:     "unavailable",
			RecoveryEligible: h.vmctlClient != nil,
		},
		Capabilities: computeMonitorCapabilities{
			StatusAPI:            true,
			WakeCurrentComputer:  h.vmctlClient != nil,
			StopCurrentComputer:  h.vmctlClient != nil,
			DesktopStateRecovery: true,
			LazyAppHydration:     true,
			ArbitraryProcessKill: false,
			UnsupportedRecoveryModes: []string{
				"arbitrary_process_kill",
				"primary_computer_force_reset",
			},
		},
	}

	if h.vmctlClient == nil {
		resp.Status = "degraded"
		resp.Computers = []computeComputer{resp.CurrentComputer}
		if h.cfg != nil && h.cfg.AllowDirectAutoputerForTests {
			resp.CurrentComputer.State = "static"
			resp.CurrentComputer.WarmnessClass = "static"
			resp.CurrentComputer.LookupStatus = "test-direct"
			resp.CurrentComputer.Protection = "test-only direct autoputer routing"
			resp.Computers = []computeComputer{resp.CurrentComputer}
			if strings.TrimSpace(h.cfg.ComputerURL) != "" {
				resp.Runtime = h.probeRuntimeHealthForTarget(h.cfg.ComputerURL)
			}
		} else {
			resp.Warnings = append(resp.Warnings, "ComputerVersion route authority is not configured")
		}
		h.writeComputeStatus(w, &resp, authResult.UserID, desktopID)
		return
	}
	if err := h.ensureComputerVersionRoute(r.Context(), authResult.UserID, desktopID); err != nil {
		resp.Status = "degraded"
		resp.CurrentComputer.Protection = "immutable ComputerVersion route unavailable"
		resp.Warnings = append(resp.Warnings, err.Error())
		resp.Computers = []computeComputer{resp.CurrentComputer}
		h.writeComputeStatus(w, &resp, authResult.UserID, desktopID)
		return
	}

	own, err := h.vmctlClient.LookupDesktopContext(r.Context(), authResult.UserID, desktopID)
	if authResult.AuthMethod == "api_key" && computerTarget != nil && err == nil && (own == nil || own.UserID != authResult.UserID || own.ComputerID != computerTarget.ComputerID || own.DesktopID != desktopID) {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "computer ownership authority unavailable"})
		return
	}
	if err != nil {
		resp.Status = "degraded"
		resp.CurrentComputer.LookupStatus = "error"
		resp.CurrentComputer.Protection = "computer lookup failed"
		resp.Warnings = append(resp.Warnings, "current computer lookup failed")
		listed, listWarnings := h.visibleComputersForStatus(r.Context(), authResult, resp.CurrentComputer, nil)
		resp.Computers, resp.Warnings = appendComputerList(resp.Computers, resp.Warnings, listed, listWarnings)
		h.writeComputeStatus(w, &resp, authResult.UserID, desktopID)
		return
	}
	if own == nil {
		resp.CurrentComputer.State = "not_started"
		resp.CurrentComputer.WarmnessClass = currentWarmnessFallback(desktopID)
		resp.CurrentComputer.LookupStatus = "not_found"
		resp.CurrentComputer.Protection = protectionText(resp.CurrentComputer.WarmnessClass)
		resp.CurrentComputer.Reclaimable = reclaimableWarmness(resp.CurrentComputer.WarmnessClass)
		if authResult.AuthMethod == "api_key" && computerTarget == nil && desktopID == vmctl.PrimaryDesktopID {
			// An owner-wide key on an account with no computer (it signed in
			// through `choir login` and never opened the desktop): create the
			// primary computer the way the desktop bootstrap does.
			// The free tier gets none: say so, and start nothing.
			if ne := computerNotEntitledFromError(h.admitComputerCreation(r.Context(), authResult.UserID, desktopID)); ne != nil {
				if ne.Unreadable {
					resp.Status = "degraded"
					resp.Warnings = append(resp.Warnings, computerEntitlementUnavailableCode)
				} else {
					resp.CurrentComputer.State = "not_entitled"
					resp.CurrentComputer.LookupStatus = cloudComputerNotEntitledCode
					resp.Warnings = append(resp.Warnings, cloudComputerNotEntitledCode)
				}
			} else {
				h.startFirstComputerForOwnerKey(r.Context(), authResult.UserID)
				resp.Warnings = append(resp.Warnings, "the account's computer is being created; poll again")
			}
		}
		listed, listWarnings := h.visibleComputersForStatus(r.Context(), authResult, resp.CurrentComputer, nil)
		resp.Computers, resp.Warnings = appendComputerList(resp.Computers, resp.Warnings, listed, listWarnings)
		h.writeComputeStatus(w, &resp, authResult.UserID, desktopID)
		return
	}

	resp.CurrentComputer = computeComputer{
		ComputerID:       own.ComputerID,
		DesktopID:        own.DesktopID,
		Role:             computerRole(own.DesktopID),
		Current:          true,
		Kind:             string(own.Kind),
		State:            own.State,
		WarmnessClass:    own.WarmnessClass,
		Epoch:            own.Epoch,
		StoppedBy:        own.StoppedBy,
		LastActiveAt:     own.LastActiveAt,
		Protection:       protectionText(own.WarmnessClass),
		Reclaimable:      reclaimableWarmness(own.WarmnessClass),
		RecoveryEligible: true,
		LookupStatus:     "ok",
		Held:             own.Held,
		HoldReason:       own.HoldReason,
		HeldBy:           own.HeldBy,
	}
	if resp.CurrentComputer.WarmnessClass == "" {
		resp.CurrentComputer.WarmnessClass = currentWarmnessFallback(own.DesktopID)
		resp.CurrentComputer.Protection = protectionText(resp.CurrentComputer.WarmnessClass)
		resp.CurrentComputer.Reclaimable = reclaimableWarmness(resp.CurrentComputer.WarmnessClass)
	}
	identity, identityErr := h.currentImmutableIdentity(r.Context(), authResult.UserID, desktopID)
	if identityErr != nil {
		log.Printf("proxy compute status: immutable identity unavailable computer=%s desktop=%s: %v", own.ComputerID, desktopID, identityErr)
		resp.Status = "degraded"
		resp.Warnings = append(resp.Warnings, "immutable identity evidence unavailable")
	} else {
		resp.CurrentComputer.ImmutableIdentity = identity
	}
	combined := h.fetchComputerStatus(r.Context(), authResult.UserID, own.ComputerID, own.DesktopID)
	decision := h.evaluateCombinedStatus(combined)
	applyCombinedStatusToCompute(&resp.CurrentComputer, decision)
	if decision.warning != "" {
		resp.Warnings = append(resp.Warnings, decision.warning)
	}
	if decision.remote {
		// Never probe the stale home ComputerURL or report the stale home data
		// image for a computer whose realization is on another site (or whose
		// placement is not on home). Runtime comes from the observed site status
		// or is omitted with the warning above.
		resp.Runtime = remoteRuntimeStatus(decision)
		resp.PersistentDisk = nil
	} else {
		if own.ComputerURL != "" && strings.EqualFold(own.State, string(vmctl.VMStateActive)) {
			resp.Runtime = h.probeRuntimeHealthForTarget(own.ComputerURL)
		}
		if resp.Runtime != nil && resp.Runtime.PersistentDisk != nil {
			resp.PersistentDisk = resp.Runtime.PersistentDisk
		} else if decision.dataImage != nil {
			resp.PersistentDisk = persistentDiskFromHostImage(decision.dataImage.FileBytes, decision.dataImage.CapBytes)
		} else if own.DataImage != nil {
			resp.PersistentDisk = persistentDiskFromHostImage(own.DataImage.FileBytes, own.DataImage.CapBytes)
		}
	}
	if resp.PersistentDisk != nil {
		resp.Warnings = appendPersistentDiskWarnings(resp.Warnings, resp.PersistentDisk)
	}
	listed, listWarnings := h.visibleComputersForStatus(r.Context(), authResult, resp.CurrentComputer, combined)
	resp.Computers, resp.Warnings = appendComputerList(resp.Computers, resp.Warnings, listed, listWarnings)

	h.writeComputeStatus(w, &resp, authResult.UserID, desktopID)
}

func (h *Handler) currentImmutableIdentity(ctx context.Context, userID, desktopID string) (*computeImmutableIdentity, error) {
	if h == nil || h.vmctlClient == nil {
		return nil, fmt.Errorf("route identity authority is unavailable")
	}
	slotID, err := routeledger.RouteSlotID(userID, desktopID)
	if err != nil {
		return nil, err
	}
	resolution, err := h.vmctlClient.ResolveComputerVersionRouteOrAbsent(ctx, slotID)
	if err != nil {
		return nil, err
	}
	if resolution.RouteAbsent {
		return &computeImmutableIdentity{RouteAbsent: true}, nil
	}
	receipt := resolution.LatestReceipt
	version := resolution.Slot.Current
	if !version.Valid() || receipt.Validate() != nil || resolution.Slot.ID != slotID || receipt.ID != resolution.Slot.LatestReceiptID || receipt.New != version || receipt.CommittedGeneration != resolution.Slot.Generation || resolution.CodeClosure.Ref != version.CodeRef || !computerversion.ValidSourceCommit(resolution.CodeClosure.SourceCommit) {
		return nil, fmt.Errorf("route slot and receipt evidence do not join")
	}
	return &computeImmutableIdentity{
		ComputerVersion: version, CodeCommit: resolution.CodeClosure.SourceCommit, RouteGeneration: resolution.Slot.Generation,
		RouteReceiptID: string(receipt.ID), TransitionKind: receipt.Kind,
		ApprovalRef: string(receipt.ApprovalRef), PromotionCertificateRef: string(receipt.PromotionCertificateRef), Joined: true,
	}, nil
}

// combinedStatusDecision is how one combined vmctl answer maps to the public
// compute/lifecycle vocabulary. Home-placed rows keep the old mapping exactly;
// a row on another site (or moving, recovering, removed) is decided by the
// placement and the site's observation, never by a stale home row, and an
// unobserved remote row is "unknown" at epoch 0.
type combinedStatusDecision struct {
	known            bool
	home             bool
	remote           bool
	state            string
	epoch            int64
	held             bool
	holdReason       string
	heldBy           string
	siteID           string
	placementState   string
	placementEpoch   int64
	siteObserved     bool
	observationError string
	warning          string
	endpoint         *vmctl.EndpointStatus
	dataImage        *vmctl.DataImageStats
}

func combinedStatusMatches(st *vmctl.ComputerStatus, userID, computerID, desktopID string) bool {
	if st == nil {
		return false
	}
	return strings.TrimSpace(st.ComputerID) == strings.TrimSpace(computerID) &&
		strings.TrimSpace(st.UserID) == strings.TrimSpace(userID) &&
		strings.TrimSpace(st.DesktopID) == strings.TrimSpace(desktopID)
}

func (h *Handler) combinedStatusIsHome(st *vmctl.ComputerStatus) bool {
	if st == nil {
		return false
	}
	// A failed or unobserved placement read leaves the placement fields empty
	// too; it must never be mistaken for a home row and keep stale home state.
	if !st.Observed || strings.TrimSpace(st.ObservationError) != "" {
		return false
	}
	if st.OnHome {
		return true
	}
	// A legacy/partial answer that predates OnHome and placement fields is a
	// home row when its observation succeeded.
	return strings.TrimSpace(st.PlacementState) == "" && strings.TrimSpace(st.SiteID) == ""
}

func recordPhaseStarting(phase string) bool {
	switch strings.ToLower(strings.TrimSpace(phase)) {
	case "starting", "booting":
		return true
	}
	return false
}

func (h *Handler) evaluateCombinedStatus(st *vmctl.ComputerStatus) combinedStatusDecision {
	if st == nil {
		return combinedStatusDecision{}
	}
	d := combinedStatusDecision{
		known:      true,
		held:       st.Held || st.HoldReason != "" || st.HeldBy != "",
		holdReason: st.HoldReason,
		heldBy:     st.HeldBy,
	}
	ps := strings.TrimSpace(st.PlacementState)
	switch ps {
	case placement.StateMoving, placement.StateRecovering, placement.StateRemoved:
		d.remote = true
		d.state = ps
		d.epoch = 0
		d.siteID = strings.TrimSpace(st.SiteID)
		d.placementState = ps
		d.placementEpoch = st.PlacementEpoch
		return d
	}
	if h.combinedStatusIsHome(st) {
		d.home = true
		d.state = strings.TrimSpace(st.State)
		d.epoch = st.Epoch
		d.dataImage = st.DataImage
		return d
	}
	d.remote = true
	d.siteID = strings.TrimSpace(st.SiteID)
	d.placementState = ps
	d.placementEpoch = st.PlacementEpoch
	ep := st.SiteStatus
	if !st.Observed || ep == nil {
		d.state = "unknown"
		d.epoch = 0
		d.observationError = sanitizeObservationError(st.ObservationError)
		if d.observationError == "" {
			d.observationError = "site status observation unavailable"
		}
		d.warning = d.observationError
		return d
	}
	d.siteObserved = true
	d.endpoint = ep
	if ep.Unknown {
		d.state = "unknown"
		d.epoch = 0
		d.observationError = "site cannot determine computer state"
		d.warning = d.observationError
		return d
	}
	d.epoch = ep.BootEpoch
	switch {
	case ep.Running && ep.Healthy:
		d.state = string(vmctl.VMStateActive)
	case ep.Running:
		d.state = string(vmctl.VMStateDegraded)
	case recordPhaseStarting(ep.RecordPhase):
		d.state = "starting"
	default:
		d.state = string(vmctl.VMStateStopped)
	}
	return d
}

func applyCombinedStatusToCompute(comp *computeComputer, d combinedStatusDecision) {
	if comp == nil || !d.known {
		return
	}
	if d.held {
		comp.Held = true
		comp.HoldReason = d.holdReason
		comp.HeldBy = d.heldBy
	}
	if d.home {
		if d.state != "" {
			comp.State = d.state
		}
		if d.epoch != 0 {
			comp.Epoch = d.epoch
		}
		return
	}
	if !d.remote {
		return
	}
	comp.State = d.state
	comp.Epoch = d.epoch
	comp.StoppedBy = ""
	comp.LastActiveAt = ""
	comp.SiteID = d.siteID
	comp.PlacementState = d.placementState
	comp.PlacementEpoch = d.placementEpoch
	comp.SiteObserved = d.siteObserved
	comp.ObservationError = d.observationError
}

// fetchComputerStatus asks home's vmctl for one computer's combined status,
// verifying that the answer names the exact authorized target. A missing
// route (404 / rolling-deploy legacy vmctl), an error or an identity mismatch
// answers nil so the caller keeps its ownership-row behavior.
func (h *Handler) fetchComputerStatus(ctx context.Context, userID, computerID, desktopID string) *vmctl.ComputerStatus {
	if h == nil || h.vmctlClient == nil {
		return nil
	}
	st, err := h.vmctlClient.ComputerStatusContext(ctx, strings.TrimSpace(userID), strings.TrimSpace(computerID))
	if err != nil || st == nil {
		if err != nil {
			log.Printf("proxy compute status: combined computer status unavailable: %v", err)
		}
		return nil
	}
	if !combinedStatusMatches(st, userID, computerID, desktopID) {
		log.Printf("proxy compute status: combined status identity mismatch for computer %s", computerID)
		return nil
	}
	return st
}

func sanitizeObservationError(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	switch raw {
	case "site status observation unavailable", "site status observation timed out",
		"site status observation mismatch", "placement changed during status read",
		"placement unavailable", "computer status unavailable",
		"site cannot determine computer state", "site cannot determine runtime health":
		return raw
	}
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "timed out") || strings.Contains(low, "timeout") || strings.Contains(low, "deadline"):
		return "site status observation timed out"
	case strings.Contains(low, "changed") || strings.Contains(low, "mismatch"):
		return "site status observation mismatch"
	case strings.Contains(low, "placement"):
		return "placement unavailable"
	default:
		return "site status observation unavailable"
	}
}

func remoteRuntimeStatus(d combinedStatusDecision) *computeRuntimeStatus {
	if !d.remote || !d.siteObserved || d.endpoint == nil {
		return nil
	}
	ep := d.endpoint
	rt := &computeRuntimeStatus{Reachable: ep.Running && !ep.Unknown && ep.Healthy}
	switch {
	case ep.Unknown:
		rt.ObservationError = "site cannot determine runtime health"
	case ep.Running && ep.Healthy:
	case !ep.Running:
		rt.ObservationError = "runtime not running"
	default:
		rt.ObservationError = "runtime health unavailable"
	}
	return rt
}

// computerIDFromRequest returns the stable ComputerID named by the request
// through the computer_id query parameter or X-Choir-Computer header, or ""
// when none is named. It is the owner-wide key targeting channel for routes
// that do not carry the computer in their path.
func computerIDFromRequest(r *http.Request) string {
	if r == nil {
		return ""
	}
	if v := strings.TrimSpace(r.URL.Query().Get("computer_id")); v != "" {
		return v
	}
	if v := strings.TrimSpace(r.Header.Get("X-Choir-Computer")); v != "" {
		return v
	}
	return ""
}

func (h *Handler) writeComputeStatus(w http.ResponseWriter, resp *computeStatusResponse, userID, desktopID string) {
	if resp != nil && h != nil && h.recoveries != nil {
		if recovery, _, _, _, ok := h.recoveries.snapshot(userID, desktopID); ok {
			resp.Recovery = recovery
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func appendComputerList(computers []computeComputer, warnings []string, listed []computeComputer, listWarnings []string) ([]computeComputer, []string) {
	if len(listed) > 0 {
		computers = listed
	}
	if len(listWarnings) > 0 {
		warnings = append(warnings, listWarnings...)
	}
	return computers, warnings
}

func (h *Handler) visibleComputersForStatus(ctx context.Context, authResult *AuthResult, current computeComputer, currentCombined *vmctl.ComputerStatus) ([]computeComputer, []string) {
	if authResult != nil && authResult.AuthMethod == "api_key" && strings.TrimSpace(authResult.ComputerID) != "" {
		return []computeComputer{current}, nil
	}
	userID := ""
	if authResult != nil {
		userID = authResult.UserID
	}
	return h.userComputersForStatus(ctx, userID, current, currentCombined)
}

func (h *Handler) userComputersForStatus(ctx context.Context, userID string, current computeComputer, currentCombined *vmctl.ComputerStatus) ([]computeComputer, []string) {
	if h.vmctlClient == nil {
		return []computeComputer{current}, nil
	}
	owns, err := h.vmctlClient.ListOwnershipsContext(ctx)
	if err != nil {
		return []computeComputer{current}, []string{"user computer list unavailable"}
	}
	combinedByComputer := map[string]vmctl.ComputerStatus{}
	if currentCombined != nil {
		// Count owned interactive computers other than the already-fetched
		// current computer: 0 -> no extra vmctl call; 1 -> one direct status
		// call (avoids re-dialling current's dead site); >1 -> batched list
		// call so the 15s deadline and per-site silence map bound dead sites.
		var otherIdx []int
		for i, own := range owns {
			if own.UserID != userID {
				continue
			}
			if own.Kind != "" && own.Kind != vmctl.VMKindInteractive {
				continue
			}
			if combinedStatusMatches(currentCombined, own.UserID, own.ComputerID, own.DesktopID) {
				continue
			}
			otherIdx = append(otherIdx, i)
		}
		if len(otherIdx) == 1 {
			own := owns[otherIdx[0]]
			if st := h.fetchComputerStatus(ctx, own.UserID, own.ComputerID, own.DesktopID); st != nil {
				combinedByComputer[strings.TrimSpace(own.ComputerID)] = *st
			}
		} else if len(otherIdx) > 1 {
			if statuses, statusErr := h.vmctlClient.ComputerStatusesContext(ctx, userID); statusErr == nil {
				for _, st := range statuses {
					if strings.TrimSpace(st.ComputerID) != "" {
						combinedByComputer[strings.TrimSpace(st.ComputerID)] = st
					}
				}
			}
		}
	} else if statuses, statusErr := h.vmctlClient.ComputerStatusesContext(ctx, userID); statusErr == nil {
		for _, st := range statuses {
			if strings.TrimSpace(st.ComputerID) != "" {
				combinedByComputer[strings.TrimSpace(st.ComputerID)] = st
			}
		}
	}
	warnings := []string{}
	seen := map[string]bool{}
	computers := make([]computeComputer, 0, len(owns)+1)
	for _, own := range owns {
		if own.UserID != userID {
			continue
		}
		if own.Kind != "" && own.Kind != vmctl.VMKindInteractive {
			continue
		}
		computer := computeComputer{
			ComputerID:       own.ComputerID,
			DesktopID:        own.DesktopID,
			Role:             computerRole(own.DesktopID),
			Current:          own.DesktopID == current.DesktopID,
			Kind:             string(own.Kind),
			State:            own.State,
			WarmnessClass:    own.WarmnessClass,
			Epoch:            own.Epoch,
			StoppedBy:        own.StoppedBy,
			LastActiveAt:     own.LastActiveAt,
			Protection:       protectionText(own.WarmnessClass),
			Reclaimable:      reclaimableWarmness(own.WarmnessClass),
			RecoveryEligible: true,
			LookupStatus:     "ok",
			Held:             own.Held,
			HoldReason:       own.HoldReason,
			HeldBy:           own.HeldBy,
		}
		if computer.WarmnessClass == "" {
			computer.WarmnessClass = currentWarmnessFallback(own.DesktopID)
			computer.Protection = protectionText(computer.WarmnessClass)
			computer.Reclaimable = reclaimableWarmness(computer.WarmnessClass)
		}
		if currentCombined != nil && combinedStatusMatches(currentCombined, own.UserID, own.ComputerID, own.DesktopID) {
			// HandleComputeStatus already overlaid this combined status on
			// current (and appended its warning); reuse it here.
			computer.State, computer.Epoch = current.State, current.Epoch
			computer.StoppedBy, computer.LastActiveAt = current.StoppedBy, current.LastActiveAt
			computer.Held, computer.HoldReason, computer.HeldBy = current.Held, current.HoldReason, current.HeldBy
			computer.SiteID, computer.PlacementState, computer.PlacementEpoch = current.SiteID, current.PlacementState, current.PlacementEpoch
			computer.SiteObserved, computer.ObservationError = current.SiteObserved, current.ObservationError
		} else if st, ok := combinedByComputer[strings.TrimSpace(own.ComputerID)]; ok && combinedStatusMatches(&st, own.UserID, own.ComputerID, own.DesktopID) {
			decision := h.evaluateCombinedStatus(&st)
			applyCombinedStatusToCompute(&computer, decision)
			if decision.warning != "" {
				warnings = append(warnings, decision.warning)
			}
		} else if own.DesktopID == current.DesktopID && own.ComputerID == current.ComputerID &&
			(current.PlacementState != "" || current.SiteID != "" || current.State == "unknown") {
			// The single-computer read already overlaid the combined status;
			// a legacy stub without the list route still shows it here.
			computer.State, computer.Epoch = current.State, current.Epoch
			computer.StoppedBy, computer.LastActiveAt = current.StoppedBy, current.LastActiveAt
			computer.Held, computer.HoldReason, computer.HeldBy = current.Held, current.HoldReason, current.HeldBy
			computer.SiteID, computer.PlacementState, computer.PlacementEpoch = current.SiteID, current.PlacementState, current.PlacementEpoch
			computer.SiteObserved, computer.ObservationError = current.SiteObserved, current.ObservationError
		}
		computers = append(computers, computer)
		seen[own.DesktopID] = true
	}
	if current.DesktopID != "" && !seen[current.DesktopID] {
		computers = append(computers, current)
	}
	sort.SliceStable(computers, func(i, j int) bool {
		if computers[i].Current != computers[j].Current {
			return computers[i].Current
		}
		if computers[i].Role != computers[j].Role {
			return computers[i].Role == "primary"
		}
		return computers[i].DesktopID < computers[j].DesktopID
	})
	return computers, warnings
}

func (h *Handler) HandleComputeRecovery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}

	authResult, err := h.authenticate(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return
	}
	if !h.authorizeAPIKeyScope(w, r, authResult) {
		return
	}
	requestDesktop := requestDesktopID(r)
	computerTarget, ok := h.requireAPIKeyComputerTarget(w, r, authResult, "", requestDesktop)
	if !ok {
		return
	}
	if h.vmctlClient == nil {
		writeJSON(w, http.StatusNotImplemented, errorResponse{Error: "computer recovery requires vmctl routing"})
		return
	}

	var req computeRecoveryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request body"})
		return
	}
	action := strings.TrimSpace(req.Action)
	desktopID := strings.TrimSpace(req.DesktopID)
	if desktopID == "" {
		if authResult.AuthMethod == "api_key" && computerTarget != nil && computerTarget.DesktopID != "" {
			desktopID = computerTarget.DesktopID
		} else {
			desktopID = requestDesktop
		}
	}
	if authResult.AuthMethod == "api_key" && (computerTarget == nil || computerTarget.DesktopID != desktopID) {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "api key is bound to another desktop"})
		return
	}
	computerID := authResult.ComputerID
	if authResult.AuthMethod == "api_key" && computerTarget != nil && computerTarget.ComputerID != "" {
		computerID = computerTarget.ComputerID
	}
	// A different action makes old proxies refuse rather than ignore the binding.
	if action == "wake_verified_computer" {
		if req.ExpectedOwner == "" || req.ExpectedOwner != authResult.UserID || req.ExpectedComputer == "" || (computerID != "" && computerID != req.ExpectedComputer) {
			writeJSON(w, http.StatusConflict, errorResponse{Error: "computer changed"})
			return
		}
		own, err := h.vmctlClient.LookupDesktopContext(r.Context(), authResult.UserID, desktopID)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "computer unavailable"})
			return
		}
		if own == nil || own.UserID != authResult.UserID || own.ComputerID != req.ExpectedComputer || own.DesktopID != desktopID {
			writeJSON(w, http.StatusConflict, errorResponse{Error: "computer changed"})
			return
		}
		computerID = req.ExpectedComputer
		action = "wake_current_computer"
	}
	if err := h.ensureComputerVersionRoute(r.Context(), authResult.UserID, desktopID); err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "immutable ComputerVersion route unavailable"})
		return
	}

	switch action {
	case "wake_current_computer", "resume_current_computer":
		op := h.recoveries.startOrJoin(authResult.UserID, desktopID, computerID, action, func(ctx context.Context) computeRecoveryRunResult {
			current, runtimeStatus, runErr := h.runComputeRecovery(ctx, authResult.UserID, desktopID, computerID)
			return computeRecoveryRunResult{
				Current: current,
				Runtime: runtimeStatus,
				Err:     runErr,
			}
		})
		if op == nil {
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to start computer recovery"})
			return
		}
		select {
		case <-op.done:
			recovery, current, runtimeStatus, runErr, _ := h.recoveries.snapshotOperation(op)
			if runErr != nil {
				writeComputeRecoveryFailure(w, runErr)
				return
			}
			writeJSON(w, http.StatusOK, computeRecoveryResponse{
				OK:              true,
				Action:          action,
				CurrentComputer: current,
				Runtime:         runtimeStatus,
				Recovery:        recovery,
			})
		case <-r.Context().Done():
			return
		case <-time.After(2 * time.Second):
			recovery, current, runtimeStatus, _, _ := h.recoveries.snapshotOperation(op)
			if current.DesktopID == "" {
				current = computeComputerFromFields(
					computerID,
					desktopID,
					string(vmctl.VMKindInteractive),
					"refreshing",
					currentWarmnessFallback(desktopID),
					0,
					"",
					"",
				)
			}
			writeJSON(w, http.StatusAccepted, computeRecoveryResponse{
				OK:              true,
				Action:          action,
				CurrentComputer: current,
				Runtime:         runtimeStatus,
				Recovery:        recovery,
			})
		}
	case "stop_current_computer":
		if authResult.AuthMethod == "api_key" {
			current, lookupErr := h.vmctlClient.LookupDesktopContext(r.Context(), authResult.UserID, desktopID)
			if lookupErr != nil || current == nil || current.UserID != authResult.UserID || current.ComputerID != computerID || current.DesktopID != desktopID {
				writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "computer ownership authority unavailable"})
				return
			}
		}
		if err := h.vmctlClient.StopDesktop(authResult.UserID, desktopID); err != nil {
			log.Printf("proxy compute recovery: stop current computer desktop=%s: %v", desktopID, err)
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to stop current computer"})
			return
		}
		current := computeComputerFromFields(
			computerID,
			desktopID,
			string(vmctl.VMKindInteractive),
			string(vmctl.VMStateStopped),
			currentWarmnessFallback(desktopID),
			0,
			"user",
			"",
		)
		if own, lookupErr := h.vmctlClient.LookupDesktopContext(r.Context(), authResult.UserID, desktopID); lookupErr == nil && own != nil {
			current = computeComputerFromFields(
				own.ComputerID,
				own.DesktopID,
				string(own.Kind),
				own.State,
				own.WarmnessClass,
				own.Epoch,
				own.StoppedBy,
				own.LastActiveAt,
			)
		}
		writeJSON(w, http.StatusOK, computeRecoveryResponse{
			OK:              true,
			Action:          action,
			CurrentComputer: current,
		})
	default:
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "unsupported recovery action"})
	}
}

// errWakeDoesNotRestart marks a wake that found the current computer
// unhealthy and left it running.
var errWakeDoesNotRestart = errors.New("wake does not restart a running computer")

func (h *Handler) runComputeRecovery(ctx context.Context, userID, desktopID, expectedComputerID string) (computeComputer, *computeRuntimeStatus, error) {
	ctx = vmctl.WithLifecycleCaller(ctx, "proxy.compute-recovery")
	own, err := h.vmctlClient.LookupDesktopContext(ctx, userID, desktopID)
	if err != nil {
		log.Printf("proxy compute recovery: lookup current computer desktop=%s: %v", desktopID, err)
		return computeComputer{}, nil, err
	}
	if expectedComputerID != "" && (own == nil || own.UserID != userID || own.ComputerID != expectedComputerID || own.DesktopID != desktopID) {
		return computeComputer{}, nil, fmt.Errorf("computer ownership authority changed before recovery")
	}

	var runtimeStatus *computeRuntimeStatus
	var current computeComputer
	if own == nil {
		if admitErr := h.admitComputerCreation(ctx, userID, desktopID); admitErr != nil {
			log.Printf("proxy compute recovery: create current computer desktop=%s refused: %v", desktopID, admitErr)
			return computeComputer{}, nil, admitErr
		}
		resolved, resolveErr := h.vmctlClient.ResolveDesktopContext(ctx, userID, desktopID)
		if resolveErr != nil {
			log.Printf("proxy compute recovery: wake current computer desktop=%s: %v", desktopID, resolveErr)
			return computeComputer{}, nil, resolveErr
		}
		if expectedComputerID != "" && (resolved.UserID != userID || resolved.ComputerID != expectedComputerID || resolved.DesktopID != desktopID) {
			return computeComputer{}, nil, fmt.Errorf("computer ownership authority changed during recovery")
		}
		current = computeComputerFromFields(
			resolved.ComputerID,
			resolved.DesktopID,
			string(resolved.Kind),
			resolved.State,
			resolved.WarmnessClass,
			0,
			"",
			"",
		)
		if resolved.ComputerURL != "" {
			runtimeStatus = h.probeRuntimeHealthForTarget(resolved.ComputerURL)
		}
	} else if own.State == string(vmctl.VMStateStopped) || own.State == string(vmctl.VMStateHibernated) ||
		own.State == string(vmctl.VMStateDegraded) || own.State == string(vmctl.VMStateFailed) {
		// Wake is resolve only. A failed wake reports the failure; it never
		// escalates to a refresh, which kills whatever the resolve left
		// running (docs/vmctl-360-review-2026-10-10.md, Phase 0 step 2).
		// A degraded or failed computer is a crashed one: resolve cold-boots
		// it, and vmctl's crash-loop bound refuses it once it has crashed
		// too often (crash_loop.go), as for every other wake.
		resolved, resolveErr := h.vmctlClient.ResolveDesktopContext(ctx, userID, desktopID)
		if resolveErr != nil {
			log.Printf("proxy compute recovery: wake current computer desktop=%s: %v", desktopID, resolveErr)
			return computeComputer{}, nil, resolveErr
		}
		if expectedComputerID != "" && (resolved.UserID != userID || resolved.ComputerID != expectedComputerID || resolved.DesktopID != desktopID) {
			return computeComputer{}, nil, fmt.Errorf("computer ownership authority changed during recovery")
		}
		current = computeComputerFromFields(
			resolved.ComputerID,
			resolved.DesktopID,
			string(resolved.Kind),
			resolved.State,
			resolved.WarmnessClass,
			0,
			"",
			"",
		)
		if resolved.ComputerURL != "" {
			runtimeStatus = h.probeRuntimeHealthForTarget(resolved.ComputerURL)
		}
	} else {
		// A running computer that is booting or not answering is reported,
		// not restarted: uncertainty never supplies a reason to destroy.
		// Restart stays an explicit owner lifecycle action.
		current = computeComputerFromFields(
			own.ComputerID,
			own.DesktopID,
			string(own.Kind),
			own.State,
			own.WarmnessClass,
			own.Epoch,
			own.StoppedBy,
			own.LastActiveAt,
		)
		if own.ComputerURL != "" {
			runtimeStatus = h.probeRuntimeHealthForTarget(own.ComputerURL)
		}
	}
	if current.State != string(vmctl.VMStateActive) {
		return current, runtimeStatus, fmt.Errorf("current computer state is %s: %w", current.State, errWakeDoesNotRestart)
	}
	if runtimeStatus == nil || !runtimeStatus.Reachable {
		return current, runtimeStatus, fmt.Errorf("guest health unavailable: %w", errWakeDoesNotRestart)
	}
	return current, runtimeStatus, nil
}

func computeComputerFromFields(computerID, desktopID, kind, state, warmnessClass string, epoch int64, stoppedBy, lastActiveAt string) computeComputer {
	current := computeComputer{
		ComputerID:       computerID,
		DesktopID:        desktopID,
		Role:             computerRole(desktopID),
		Current:          true,
		Kind:             kind,
		State:            state,
		WarmnessClass:    warmnessClass,
		Epoch:            epoch,
		StoppedBy:        stoppedBy,
		LastActiveAt:     lastActiveAt,
		Protection:       protectionText(warmnessClass),
		Reclaimable:      reclaimableWarmness(warmnessClass),
		RecoveryEligible: true,
		LookupStatus:     "ok",
	}
	if current.WarmnessClass == "" {
		current.WarmnessClass = currentWarmnessFallback(desktopID)
		current.Protection = protectionText(current.WarmnessClass)
		current.Reclaimable = reclaimableWarmness(current.WarmnessClass)
	}
	return current
}

func (h *Handler) probeRuntimeHealthForTarget(targetURL string) *computeRuntimeStatus {
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return &computeRuntimeStatus{Reachable: false, ObservationError: "missing target"}
	}
	u, err := url.Parse(targetURL)
	if err != nil {
		return &computeRuntimeStatus{Reachable: false, ObservationError: "invalid target"}
	}
	u.Path = "/health"
	u.RawQuery = ""

	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(u.String())
	if err != nil {
		return &computeRuntimeStatus{Reachable: false, ObservationError: "runtime health unavailable"}
	}
	defer func() { _ = resp.Body.Close() }()

	var body struct {
		Status         string                 `json:"status"`
		Service        string                 `json:"service"`
		RuntimeHealth  string                 `json:"runtime_health"`
		RunningRuns    int                    `json:"running_runs"`
		PersistentDisk *persistentdisk.Status `json:"persistent_disk,omitempty"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return &computeRuntimeStatus{Reachable: resp.StatusCode >= 200 && resp.StatusCode < 500, ObservationError: "runtime health decode failed"}
	}
	runtimeStatus := &computeRuntimeStatus{
		Reachable:     resp.StatusCode >= 200 && resp.StatusCode < 500,
		Status:        body.Status,
		Service:       body.Service,
		RuntimeHealth: body.RuntimeHealth,
		RunningRuns:   body.RunningRuns,
	}
	if body.PersistentDisk != nil {
		runtimeStatus.PersistentDisk = body.PersistentDisk
	}
	return runtimeStatus
}

func persistentDiskFromHostImage(fileBytes, capBytes uint64) *persistentdisk.Status {
	if capBytes == 0 {
		return nil
	}
	status := persistentdisk.StatusFromHostImage(fileBytes, capBytes)
	return &status
}

func appendPersistentDiskWarnings(warnings []string, disk *persistentdisk.Status) []string {
	if disk == nil {
		return warnings
	}
	if disk.Critical {
		return append(warnings, "persistent data image is critically full")
	}
	if disk.Warning {
		return append(warnings, "persistent data image is nearing capacity")
	}
	return warnings
}

func computerRole(desktopID string) string {
	if desktopID == vmctl.UniversalWirePlatformDesktopID {
		return "platform"
	}
	return "primary"
}

func currentWarmnessFallback(desktopID string) string {
	if desktopID == vmctl.UniversalWirePlatformDesktopID {
		return string(vmctl.WarmnessClassPublicPlatform)
	}
	return string(vmctl.WarmnessClassPrimary)
}

func protectionText(class string) string {
	switch strings.TrimSpace(class) {
	case string(vmctl.WarmnessClassPremiumAlwaysOn):
		return "protected always-on primary computer"
	case string(vmctl.WarmnessClassCriticalProtected):
		return "protected critical computer"
	case string(vmctl.WarmnessClassPrimary):
		return "primary computer kept warm while capacity allows"
	case string(vmctl.WarmnessClassPublicPlatform):
		return "public platform computer lane"
	case string(vmctl.WarmnessClassTest):
		return "test computer, reclaimed first under memory pressure"
	case "static":
		return "static autoputer routing"
	default:
		return "priority class unavailable"
	}
}

func reclaimableWarmness(string) bool {
	return false
}

// writeComputeRecoveryFailure answers a wake or resume that failed. A host too
// full to start the computer is the plain busy answer (503, Retry-After), not
// a 502, which the person reads as a broken computer.
func writeComputeRecoveryFailure(w http.ResponseWriter, err error) {
	writeAutoputerResolveFailure(w, http.StatusBadGateway, "failed to recover current computer", err)
}
