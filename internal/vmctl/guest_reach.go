// Guest-reach decisions of this package, moved here whole from handlers.go so the
// security-epoch gate (nix/guest-security-surfaces.txt) sees a change to them. A
// change to this file changes what a guest computer may reach on the host.
// Keep it to those decisions; put anything else in another file.

package vmctl

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/server"
)

// callerGuest returns who a guest-scoped call is from: a guest on a home tap
// (any non-loopback source, local: the S1a anti-spoof rule at the tap boundary
// makes the address unforgeable from the guest side) or a guest on another site
// whose call came through home's relay ingress (a (site, address) pair the
// ingress verified; internal/guestident is the one rule). ok is false for a
// loopback or socket caller, and for a request that carries a relayed pair it
// may not (a forged or malformed one): such a caller is never a guest.
func callerGuest(r *http.Request) (guestident.Identity, bool) {
	id, err := guestident.Resolve(r)
	if err != nil || id.Address == "" {
		return guestident.Identity{}, false
	}
	return id, true
}

// guestOwnership is the ONE binding of a guest to its computer, by
// (site, address): a local guest by the registry's rule over home's live
// computers (GuestOwnershipForAddress), a relayed guest by the address the
// site's computer was bound to when home started it there, and only while the
// placement is at that epoch and serves that site (placement.ResolveRelayed).
// The same address on two sites is two keys and binds two computers, or none.
// nil is no live computer.
func (h *Handler) guestOwnership(ctx context.Context, id guestident.Identity) *VMOwnership {
	if h == nil || id.Address == "" {
		return nil
	}
	if !id.Relayed() {
		if h.registry == nil {
			return nil
		}
		return h.registry.GuestOwnershipForAddress(id.Address)
	}
	if h.placements == nil {
		return nil
	}
	g, err := h.placements.ResolveRelayed(ctx, id.Site, id.Address)
	if err != nil {
		if !errors.Is(err, placement.ErrNotFound) {
			log.Printf("vmctl: relayed guest lookup (%s) failed: %v", id.Site, err)
		}
		return nil
	}
	return &VMOwnership{VMID: g.VMID, ComputerID: g.ComputerID, UserID: g.UserID, DesktopID: g.DesktopID}
}

// bindRequestToGuestComputer checks that the caller's guest identity binds,
// by the one rule (guestOwnership), to the computer named by wantComputerID:
// the guest's computer_url host is its tap IP, and remote_addr post-DNAT
// carries that IP verbatim (observed 2026-10-04, s1a evidence); a relayed
// guest is its (site, address). A stale ownership whose old address a newer
// computer now holds never binds. Returns nil when the caller is bound, an
// error otherwise. Loopback callers are rejected by the caller's loopback
// gate, not here.
func (h *Handler) bindRequestToGuestComputer(r *http.Request, wantComputerID string) error {
	id, ok := callerGuest(r)
	if !ok {
		return fmt.Errorf("guest-scoped call requires a tap-sourced request (remote_addr=%s)", r.RemoteAddr)
	}
	own := h.guestOwnership(r.Context(), id)
	if own == nil {
		return fmt.Errorf("caller %s is not bound to a live computer", id.Key())
	}
	if strings.TrimSpace(own.ComputerID) != strings.TrimSpace(wantComputerID) {
		return fmt.Errorf("caller %s is bound to computer %s, not %s", id.Key(), own.ComputerID, wantComputerID)
	}
	return nil
}

// bindRequestToRouteSlot checks that the caller's guest identity binds, by
// the one rule, to the ownership named by a route slot's owner:desktop pair.
// The ComputerVersion route slot ID is computer:<owner>:<desktop> — its third
// segment is the desktop, not a stable computer ID. Returns nil when the
// caller is bound.
func (h *Handler) bindRequestToRouteSlot(r *http.Request, ownerID, desktopID string) error {
	id, ok := callerGuest(r)
	if !ok {
		return fmt.Errorf("guest-scoped call requires a tap-sourced request (remote_addr=%s)", r.RemoteAddr)
	}
	own := h.guestOwnership(r.Context(), id)
	if own == nil {
		return fmt.Errorf("caller %s is not bound to a live computer", id.Key())
	}
	if strings.TrimSpace(own.UserID) != strings.TrimSpace(ownerID) || normalizeDesktopID(own.DesktopID) != normalizeDesktopID(desktopID) {
		return fmt.Errorf("caller %s is not bound to route slot %s:%s", id.Key(), ownerID, desktopID)
	}
	return nil
}

// callerBoundToAnyOwnership reports whether the request came from a guest AND
// its identity binds to a live computer by the one rule. Used for
// guest-scoped endpoints whose payload names no computer (the inputs-resolve
// POST): bound guest identity is enforced by the tap anti-spoof rule (or the
// relay's verified pair) + this check, and what they read is a public
// artifact lookup, so any bound guest may call.
func (h *Handler) callerBoundToAnyOwnership(r *http.Request) bool {
	id, ok := callerGuest(r)
	if !ok {
		return false
	}
	return h.guestOwnership(r.Context(), id) != nil
}

// RegisterRoutes registers all vmctl routes on the given server.
// All control endpoints use the /internal/vmctl/ prefix to make it
// clear these are not public-facing routes (VAL-VM-012).
func RegisterRoutes(s *server.Server, h *Handler) {
	s.SetHealthHandler(h.HandleHealth)
	s.HandleFunc("/internal/vmctl/resolve", h.HandleResolve)
	s.HandleFunc("/internal/vmctl/computers/{computerID}/cold-recover", attributedLifecycle(h.HandleColdRecover))
	s.HandleFunc("/internal/vmctl/computers/status", h.HandleComputerStatuses)
	s.HandleFunc("/internal/vmctl/computers/{computerID}/status", h.HandleComputerStatus)
	s.HandleFunc("/internal/vmctl/computer-version-inputs/resolve", h.HandleResolveComputerVersionInputs)
	s.HandleFunc("/internal/vmctl/computer-version-routes/resolve", h.HandleResolveComputerVersionRoute)
	s.HandleFunc("/internal/vmctl/computer-version-routes/apply-self-development", h.HandleApplySelfDevelopmentRouteProjection)
	s.HandleFunc("/internal/vmctl/computer-version-routes/apply-platform-follow", h.HandleApplyPlatformFollowRouteProjection)
	s.HandleFunc("/internal/vmctl/lookup", h.HandleLookup)
	s.HandleFunc("/internal/vmctl/lookup-guest", h.HandleLookupGuestOwnership)
	s.HandleFunc("/internal/vmctl/stop", attributedLifecycle(h.HandleStop))
	s.HandleFunc("/internal/vmctl/remove", attributedLifecycle(h.HandleRemove))
	s.HandleFunc("/internal/vmctl/list", h.HandleList)
	s.HandleFunc("/internal/vmctl/placements", h.HandlePlacements)
	s.HandleFunc("/internal/vmctl/computers/{computerID}/move", attributedLifecycle(h.HandleMove))
	s.HandleFunc("/internal/vmctl/cold-moves/stuck", h.HandleColdMovesStuck)
	s.HandleFunc("/internal/vmctl/site-computers/unsure", h.HandleSiteComputersUnsure)
	s.HandleFunc("POST /internal/vmctl/computers/{computerID}/move/{act}", attributedLifecycle(h.HandleMoveAct))
	s.HandleFunc("/internal/vmctl/sites/{id}/state", attributedLifecycle(h.HandleSiteState))
	s.HandleFunc("/internal/vmctl/sites", attributedLifecycle(h.HandleSites))
	s.HandleFunc("/internal/vmctl/account/computers", h.HandleAccountComputers)
	s.HandleFunc("/internal/vmctl/account/stop", attributedLifecycle(h.HandleAccountStop))
	s.HandleFunc("/internal/vmctl/account/preflight", h.HandleAccountPreflight)
	s.HandleFunc("/internal/vmctl/account/destroy", attributedLifecycle(h.HandleAccountDestroy))
	s.HandleFunc(effectiveReleaseReportPath, h.HandleEffectiveReleaseReport)
	s.HandleFunc(capsuleReservationsPath, h.HandleCapsuleReservations)
	s.HandleFunc("/internal/vmctl/maintenance-serve", attributedLifecycle(h.HandleMaintenanceServe))
	s.HandleFunc("/internal/vmctl/refresh", attributedLifecycle(h.HandleRefresh))
	s.HandleFunc("/internal/vmctl/deploy-refresh", attributedLifecycle(h.HandleDeployRefresh))
	s.HandleFunc("/internal/vmctl/update-available", h.HandleUpdateAvailable)
	s.HandleFunc("/internal/vmctl/capture-data-image", attributedLifecycle(h.HandleCaptureDataImage))
	s.HandleFunc("/internal/vmctl/idle-check", h.HandleIdleCheck)
	s.HandleFunc("/internal/vmctl/reclaim", attributedLifecycle(h.HandleReclaim))
	s.HandleFunc("/internal/vmctl/reap-superseded", attributedLifecycle(h.HandleReapSuperseded))
	s.HandleFunc("/internal/vmctl/touch", h.HandleTouch)
	s.HandleFunc("/internal/vmctl/hold", h.HandleHold)
	s.HandleFunc("/internal/vmctl/unhold", h.HandleUnhold)
	s.HandleFunc("/internal/vmctl/divergence", h.HandleSetDivergence)
	s.HandleFunc("/internal/vmctl/retention-plan", h.HandleRetentionPlan)
	s.HandleFunc("/internal/vmctl/pulse", h.HandlePulse)
	s.HandleFunc("/internal/vmctl/boot-timeline", h.HandleBootTimeline)
	s.HandleFunc("/internal/vmctl/guest-releases", h.HandleGuestReleases)
	s.HandleFunc("/internal/vmctl/ring-walk", h.HandleRingWalk)
	s.HandleFunc("/internal/vmctl/ring-walk/expedite", attributedLifecycle(h.HandleRingWalkExpedite))
	s.HandleFunc(HostBootStatePath, h.HandleHostBootState)
	s.HandleFunc("/internal/vmctl/hibernate", attributedLifecycle(h.HandleHibernate))
	s.HandleFunc("/internal/vmctl/memory/balloon", h.HandleBalloonStats)
}
