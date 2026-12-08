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
//	POST /internal/vmctl/computers/{computerID}/move/resume   {expected_epoch, target_site, allow_busy, guest_release}  202 after the checks, runs detached
//	POST /internal/vmctl/computers/{computerID}/move/abandon  {expected_epoch}  202 after the claim, runs detached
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

// SetSiteWatcher gives the health route and the unsure route the watcher whose
// looks they report.
func (h *Handler) SetSiteWatcher(w *SiteWatcher) { h.siteWatch = w }

// siteComputersUnsure is the health route's count (from the watcher's last
// tick; no query).
func (h *Handler) siteComputersUnsure() int {
	if h.siteWatch == nil {
		return 0
	}
	return len(h.siteWatch.Unsure())
}

// HandleSiteComputersUnsure lists the computers placed on a site that the site
// neither says are up nor proves down, on SiteUnsureLooks looks in a row: the
// alert unit names them. Internal callers only.
func (h *Handler) HandleSiteComputersUnsure(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
		return
	}
	if !isInternalCaller(r) || placement.Relayed(r) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "vmctl control endpoints are not publicly accessible"})
		return
	}
	rows := []SiteUnsure{}
	if h.siteWatch != nil {
		rows = append(rows, h.siteWatch.Unsure()...)
	}
	writeVMCTLJSON(w, http.StatusOK, map[string]any{"unsure": rows, "count": len(rows), "looks": SiteUnsureLooks})
}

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
			// Not tied to the connection: a client that times out loses only the answer.
			rc, merr := pm.Run(context.WithoutCancel(r.Context()))
			writeMoveResult(w, rc, merr)
			return
		}
		// The move outlives the request: it runs on its own context and is
		// read back with GET.
		seen := pm.Seen() // before the move runs: it owns the receipt after this
		go func() {
			rc, merr := pm.Run(context.Background())
			if merr != nil {
				log.Printf("vmctl: cold move of %s to %s: %v", id, body.TargetSite, merr)
			} else {
				log.Printf("vmctl: cold move %s of %s to %s done (paused %dms)", rc.MoveID, id, body.TargetSite, rc.PausedMillis)
			}
		}()
		writeVMCTLJSON(w, http.StatusAccepted, acceptedBody(map[string]any{"status": "accepted", "computer_id": id, "target_site": body.TargetSite}, seen))
	default:
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
	}
}

func writeMoveResult(w http.ResponseWriter, rc MoveReceipt, err error) {
	var failure *MoveFailure
	switch {
	case err == nil:
		writeVMCTLJSON(w, http.StatusOK, rc)
	case errors.Is(err, ErrMoveBusy), errors.Is(err, ErrWaitCancelled), errors.Is(err, ErrMoveInFlight), errors.Is(err, ErrMoveStuck), errors.Is(err, ErrRowChanged), errors.Is(err, ErrHomeDegraded):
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

// HandleMoveAct handles the operator's guarded acts. All of them name the
// computer and the epoch of the row the operator looked at.
//
// resume and abandon answer like move does: everything that can refuse them (the
// lock, the epoch, the state, the target, the preflight, the grant of the hold or
// the claim of the abandon) is done on the request and refused synchronously with
// a typed status; then the answer is 202 and the act runs on its own context, read
// back with GET .../move. A caller that hangs up, or whose client times out, no
// longer stops the act: on 2026-12-07 a resume called with a 60-second client
// timeout stopped after its hold and left the paper down with nothing copying it.
// With ?wait=1 the answer comes when the act ends, but the act still does not
// depend on the connection.
//
// restart and refresh are short acts and still run to the end on the request.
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
	act := r.PathValue("act")
	if act == "resume" || act == "abandon" {
		h.handleDetachedAct(w, r, id, act, body)
		return
	}
	var rc MoveReceipt
	var err error
	switch act {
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
	writeActResult(w, rc, err)
}

// handleDetachedAct is resume and abandon: prepared on the request, run on
// its own context.
func (h *Handler) handleDetachedAct(w http.ResponseWriter, r *http.Request, id, act string, body moveRequestBody) {
	var pa *PreparedAct
	var err error
	if act == "resume" {
		pa, err = h.mover.PrepareResume(r.Context(), id, body.ExpectedEpoch, MoveRequest{ComputerID: id, TargetSite: body.TargetSite, AllowBusy: body.AllowBusy, GuestRelease: body.GuestRelease})
	} else {
		pa, err = h.mover.PrepareAbandon(r.Context(), id, body.ExpectedEpoch)
	}
	if errors.Is(err, ErrWaitCancelled) {
		// Not a refusal: the abandon did what it is for. The waiting move ended
		// unheld with its row clear (that is what the answer was built from).
		var rc MoveReceipt
		if h.mover.Receipts != nil {
			rc, _, _ = h.mover.Receipts.Load(id)
		}
		writeVMCTLJSON(w, http.StatusOK, map[string]any{"result": "the move was waiting for the computer to be idle; it ended unheld and the row is clear", "receipt": rc})
		return
	}
	if err != nil {
		writeActResult(w, MoveReceipt{}, err)
		return
	}
	if r.URL.Query().Get("wait") == "1" {
		// The act is not tied to the connection: it answers when it ends, and a
		// caller that left has only lost the answer.
		rc, rerr := pa.Run(context.WithoutCancel(r.Context()))
		writeActResult(w, rc, rerr)
		return
	}
	seen := pa.Seen()
	go func() {
		rc, rerr := pa.Run(context.Background())
		if rerr != nil {
			log.Printf("vmctl: cold move %s of %s: %v", act, id, rerr)
		} else {
			log.Printf("vmctl: cold move %s of %s done (move %s, outcome %s)", act, id, rc.MoveID, rc.Outcome)
		}
	}()
	writeVMCTLJSON(w, http.StatusAccepted, acceptedBody(map[string]any{"status": "accepted", "act": act, "computer_id": id}, seen))
}

// acceptedBody adds to a 202 what the preflight already said: that the computer
// is busy now (so the hold will wait for an idle moment, or need allow_busy), and
// the warnings (what a computer on a site cannot do).
func acceptedBody(body map[string]any, seen MoveReceipt) map[string]any {
	if seen.BusyNow {
		body["busy_now"] = true
	}
	if len(seen.Warnings) > 0 {
		body["warnings"] = seen.Warnings
	}
	return body
}

// writeActResult answers an act's end or refusal: the refusals that mean "not
// now, nothing was done" are 409; the rest are the mover's.
func writeActResult(w http.ResponseWriter, rc MoveReceipt, err error) {
	if errors.Is(err, ErrRowChanged) || errors.Is(err, ErrNothingToDo) || errors.Is(err, ErrMoveBusy) || errors.Is(err, ErrSiteNotDown) || errors.Is(err, ErrSiteNotRunning) || errors.Is(err, ErrSiteLacksRelease) || errors.Is(err, ErrSiteFollowing) || errors.Is(err, ErrHomeReleaseUnknown) || errors.Is(err, ErrComputerBusy) || errors.Is(err, placement.ErrAddressHeld) {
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
	out := map[string]any{"stuck": rows, "count": len(rows)}
	// Computers placed on a site whose relay cannot carry their work (G1's question
	// over the placement table); the health route carries only the count.
	if inc, err := h.mover.IncapablePlacements(r.Context()); err != nil {
		out["incapable_error"] = err.Error()
	} else {
		if inc == nil {
			inc = []IncapablePlacement{}
		}
		out["incapable"] = inc
	}
	writeVMCTLJSON(w, http.StatusOK, out)
}

// coldMoveIncapable is the health route's count of computers placed on a site
// whose relay cannot carry their work. Like the stuck count it is answered from
// one cached reading per TTL (the route is reachable from guests). A reading
// that fails is -1: unknown, never zero.
func (h *Handler) coldMoveIncapable(ctx context.Context) int {
	if h.mover == nil {
		return 0
	}
	h.incMu.Lock()
	if !h.incAt.IsZero() && time.Since(h.incAt) < stuckCacheTTL || h.incBusy {
		n := h.incN
		h.incMu.Unlock()
		return n
	}
	h.incBusy = true
	h.incMu.Unlock()
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	n := -1
	if rows, err := h.mover.IncapablePlacements(qctx); err == nil {
		n = len(rows)
	} else {
		log.Printf("vmctl: the placements on sites that cannot carry their work cannot be read: %v", err)
	}
	h.incMu.Lock()
	h.incN, h.incAt, h.incBusy = n, time.Now(), false
	h.incMu.Unlock()
	return n
}
