package vmctl

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The operator's routes of the cold move (station M5).
//
//	POST /internal/vmctl/computers/{computerID}/move  {target_site, allow_busy, guest_release}
//	POST /internal/vmctl/computers/{computerID}/move/resume   {expected_epoch, target_site, allow_busy, guest_release}
//	POST /internal/vmctl/computers/{computerID}/move/abandon  {expected_epoch}
//	GET  /internal/vmctl/computers/{computerID}/move  the row, the receipt, whether a move runs
//
// Who may call them. Only an operator on home's host with the host-internal
// credential: isInternalCaller (handlers.go) demands a loopback or unix-socket
// transport AND hostauth's credential, a request that came through another
// site's relay (placement.Relayed) is refused whatever it carries, and the
// route is not among the public routes the proxy forwards. A guest reaches
// vmctl's port only for the routes in guest_reach.go that bind a tap address
// to a computer; this one does not, so a guest is refused at the transport
// check. The move is for the drill computer only by the runbook
// (docs/reference/COLD-MOVE.md), not by an allowlist in code.

// SetMover gives the handler the home's mover.
func (h *Handler) SetMover(m *Mover) { h.mover = m }

type moveRequestBody struct {
	ExpectedEpoch int64  `json:"expected_epoch,omitempty"`
	TargetSite    string `json:"target_site"`
	AllowBusy     bool   `json:"allow_busy,omitempty"`
	GuestRelease  string `json:"guest_release,omitempty"`
}

// moveAllowed is the checks every move route shares: an internal operator, never
// a relayed request, only home's vmctl with its control database, and only a host
// whose own site row has the home role. It writes the refusal and returns false.
func (h *Handler) moveAllowed(w http.ResponseWriter, r *http.Request) bool {
	if !isInternalCaller(r) || placement.Relayed(r) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "vmctl control endpoints are not publicly accessible"})
		return false
	}
	if h.mover == nil || h.placements == nil {
		writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: "cold moves are unavailable: this vmctl is not the home or has no control database"})
		return false
	}
	self, err := h.placements.Site(r.Context(), h.placementSiteID)
	if err != nil {
		writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: "this host's site row cannot be read: " + err.Error()})
		return false
	}
	if !self.HasRole(placement.RoleHome) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "only the home's vmctl moves computers; this host is " + self.ID})
		return false
	}
	return true
}

// HandleMove handles the move routes.
func (h *Handler) HandleMove(w http.ResponseWriter, r *http.Request) {
	if !h.moveAllowed(w, r) {
		return
	}
	id := r.PathValue("computerID")
	switch r.Method {
	case http.MethodGet:
		// This route reads a computer's placement: a service row is not one.
		perr := placement.GuardComputer(id)
		var p placement.Placement
		if perr == nil {
			p, perr = h.placements.GetComputer(r.Context(), id)
		}
		if perr != nil {
			writeVMCTLJSON(w, http.StatusNotFound, vmctlErrorResponse{Error: perr.Error()})
			return
		}
		out := map[string]any{"placement": p, "in_flight": h.mover.InFlight(id)}
		if h.mover.Receipts != nil {
			if rc, ok, _ := h.mover.Receipts.Load(id); ok {
				out["receipt"] = rc
			}
		}
		writeVMCTLJSON(w, http.StatusOK, out)
	case http.MethodPost:
		var body moveRequestBody
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || body.TargetSite == "" {
			writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "target_site is required"})
			return
		}
		if body.ExpectedEpoch <= 0 {
			writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "expected_epoch (the placement epoch of the row you read) is required"})
			return
		}
		req := MoveRequest{ComputerID: id, TargetSite: body.TargetSite, ExpectedEpoch: body.ExpectedEpoch, AllowBusy: body.AllowBusy, GuestRelease: body.GuestRelease}
		// The lock, the checks, the preflight and the grant of the hold come first:
		// the answer is 202 only when the move has been granted, never before.
		pm, perr := h.mover.Prepare(r.Context(), req)
		if perr != nil {
			writeMoveResult(w, MoveReceipt{}, perr)
			return
		}
		if r.URL.Query().Get("wait") == "1" {
			rc, merr := pm.Run(r.Context())
			writeMoveResult(w, rc, merr)
			return
		}
		// The move outlives the request: it runs on its own context and is
		// read back with GET.
		go func() {
			rc, merr := pm.Run(context.Background())
			if merr != nil {
				log.Printf("vmctl: cold move of %s to %s: %v", id, body.TargetSite, merr)
			} else {
				log.Printf("vmctl: cold move %s of %s to %s done (paused %dms)", rc.MoveID, id, body.TargetSite, rc.PausedMillis)
			}
		}()
		writeVMCTLJSON(w, http.StatusAccepted, map[string]string{"status": "accepted", "computer_id": id, "target_site": body.TargetSite})
	default:
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
	}
}

func writeMoveResult(w http.ResponseWriter, rc MoveReceipt, err error) {
	var failure *MoveFailure
	switch {
	case err == nil:
		writeVMCTLJSON(w, http.StatusOK, rc)
	case errors.Is(err, ErrMoveBusy), errors.Is(err, ErrMoveInFlight), errors.Is(err, ErrMoveStuck), errors.Is(err, ErrRowChanged), errors.Is(err, ErrHomeDegraded), errors.Is(err, ErrSwitchHold):
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: err.Error()})
	case errors.Is(err, placement.ErrMarkRefused), errors.Is(err, placement.ErrMoveInProgress):
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: err.Error()})
	case errors.Is(err, placement.ErrComputerLocked):
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: ErrMoveBusy.Error()})
	case errors.Is(err, ErrSupersedePending):
		writeVMCTLJSON(w, http.StatusMultiStatus, map[string]any{"result": "the move is done; marking the source image superseded failed (resume finishes it)", "receipt": rc})
	case errors.Is(err, ErrBadTarget):
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: err.Error()})
	case errors.Is(err, ErrAlreadyPlaced):
		writeVMCTLJSON(w, http.StatusOK, map[string]string{"status": "already_placed"})
	case errors.Is(err, ErrComputerBusy), errors.Is(err, ErrPreflight), errors.Is(err, ErrFenceNotReady):
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: err.Error()})
	case errors.As(err, &failure):
		writeVMCTLJSON(w, http.StatusBadGateway, map[string]any{"error": failure.Error(), "stuck": true, "step": failure.Step})
	default:
		writeVMCTLJSON(w, http.StatusInternalServerError, vmctlErrorResponse{Error: err.Error()})
	}
}

const stuckCacheTTL = 5 * time.Second

// coldMoveStuck is the health route's count of rows that need an operator. The
// route is reachable from guests, so the query is made at most once per TTL (one
// cached answer for everyone), under the request's context and a short timeout.
func (h *Handler) coldMoveStuck(ctx context.Context) int {
	if h.mover == nil {
		return 0
	}
	now := time.Now
	if h.stuckNow != nil {
		now = h.stuckNow
	}
	h.stuckMu.Lock()
	if !h.stuckAt.IsZero() && now().Sub(h.stuckAt) < stuckCacheTTL || h.stuckBusy {
		n := h.stuckN
		h.stuckMu.Unlock()
		return n // fresh, or another request is already asking: serve the cached count
	}
	h.stuckBusy = true
	h.stuckMu.Unlock()
	// The query runs outside the mutex: one request asks, the others serve the cache.
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	count := h.stuckCount
	if count == nil {
		count = func(c context.Context) int { return len(h.mover.StuckMoves(c)) }
	}
	n := count(qctx)
	h.stuckMu.Lock()
	h.stuckN, h.stuckAt, h.stuckBusy = n, now(), false
	h.stuckMu.Unlock()
	return n
}

// HandleMoveAct handles the operator's two guarded acts on a stuck move. Both name
// the computer and the epoch of the row the operator looked at; both run to the
// end on the request (an operator waits for them).
func (h *Handler) HandleMoveAct(w http.ResponseWriter, r *http.Request) {
	if !h.moveAllowed(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
		return
	}
	var body moveRequestBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || body.ExpectedEpoch <= 0 {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "expected_epoch (the row's epoch you read) is required"})
		return
	}
	id := r.PathValue("computerID")
	var rc MoveReceipt
	var err error
	switch r.PathValue("act") {
	case "resume":
		rc, err = h.mover.Resume(r.Context(), id, body.ExpectedEpoch, MoveRequest{ComputerID: id, TargetSite: body.TargetSite, AllowBusy: body.AllowBusy, GuestRelease: body.GuestRelease})
	case "abandon":
		rc, err = h.mover.Abandon(r.Context(), id, body.ExpectedEpoch)
	case "restart":
		// A computer placed on a site whose process is gone there: started
		// again in place (RestartInPlace). Not an act on a stuck move.
		rc, err = h.mover.RestartInPlace(r.Context(), id, body.ExpectedEpoch)
	case "refresh":
		// A computer that runs on a site, given the release home is on by a
		// planned restart in place (RefreshInPlace).
		rc, err = h.mover.RefreshInPlace(r.Context(), id, body.ExpectedEpoch, body.AllowBusy)
	default:
		writeVMCTLJSON(w, http.StatusNotFound, vmctlErrorResponse{Error: "no such act"})
		return
	}
	if errors.Is(err, ErrRowChanged) || errors.Is(err, ErrNothingToDo) || errors.Is(err, ErrMoveBusy) || errors.Is(err, ErrSiteNotDown) || errors.Is(err, ErrSiteNotRunning) || errors.Is(err, ErrSiteLacksRelease) || errors.Is(err, ErrHomeReleaseUnknown) || errors.Is(err, ErrComputerBusy) || errors.Is(err, placement.ErrAddressHeld) {
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: err.Error()})
		return
	}
	writeMoveResult(w, rc, err)
}

// HandleColdMovesStuck lists the rows that need an operator (a stuck mark, a
// recovering row, a moving row whose process died; never a healthy move in flight):
// the stuck-move alert names them. Internal callers only.
func (h *Handler) HandleColdMovesStuck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
		return
	}
	if !isInternalCaller(r) || placement.Relayed(r) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "vmctl control endpoints are not publicly accessible"})
		return
	}
	if h.mover == nil {
		writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: "cold moves are unavailable: this vmctl is not the home"})
		return
	}
	rows := h.mover.StuckMoves(r.Context())
	if rows == nil {
		rows = []placement.Placement{}
	}
	writeVMCTLJSON(w, http.StatusOK, map[string]any{"stuck": rows, "count": len(rows)})
}
