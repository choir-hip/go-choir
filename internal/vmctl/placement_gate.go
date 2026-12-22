package vmctl

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The placement gate (docs/design/multi-host-2026-12-02.md, station P1).
//
// A computer's placement row names the one site allowed to run it. vmctl
// boots, wakes, recovers, refreshes or resumes a computer only if that row
// exists and names this host's site. The gate sits in spawnClaimed, through
// which every spawn of an existing computer passes, and in the two first
// boots that do not (a new computer, the platform computer).
//
// Refusals are correctness refusals, not a switch: with no row there is no
// proof that no other site runs the computer, so nothing starts.

// DefaultSiteID is this host's site id when VMCTL_SITE_ID is unset: node-b, as
// it has always been. It names no home: which site is home is the sites
// table's to say (placement.Store.HomeSite), and a home vmctl whose own id is
// not the table's refuses to start (InitPlacements).
const DefaultSiteID = placement.DefaultHomeSiteID

// PlacementRefusal is a start refused because the computer's placement does
// not allow this site to run it. It is permanent until the placement changes.
type PlacementRefusal struct {
	ComputerID string
	Reason     string
}

func (e *PlacementRefusal) Error() string {
	return fmt.Sprintf("computer %s is not placed on this host: %s", e.ComputerID, e.Reason)
}

func asPlacementRefusal(err error, target **PlacementRefusal) bool { return errors.As(err, target) }

// errPlacementUnavailable is what the gate says when the control database
// could not be read. The registry retries it inside a deadline
// (placementRetryWindow) and then refuses with a typed, retriable
// RecoveryRefusalPlacementUnavailable, which the resolve route answers as a 503
// with Retry-After like any other typed refusal.
var errPlacementUnavailable = errors.New("the placement of the computer cannot be read from the control database")

// placementRetryWindow bounds how long one admit or ensure waits for the
// control database (a deadline on a database read, not a count of calls).
var placementRetryWindow = 10 * time.Second

const placementRetryAfterSeconds = 5

// retryPlacement runs fn until it answers, fails for a reason other than the
// database being unreadable, the caller's ctx ends, stop reports a stopping
// host, or the window ends. The window bounds the whole call: an attempt gets
// the time left, never a fresh allowance. No caller holds r.mu or another
// computer's claim across it: spawnClaimed, resolveDesktopContext (after
// r.mu.Unlock), the platform first boot (before r.mu.Lock) and
// releasePlacement all call it with no registry lock held.
func retryPlacement(ctx context.Context, stop func() bool, what string, fn func(ctx context.Context) error) error {
	deadline := time.Now().Add(placementRetryWindow)
	delay := 200 * time.Millisecond
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if stop != nil && stop() {
			return errHostStopping
		}
		left := time.Until(deadline)
		attemptCtx, cancel := context.WithTimeout(ctx, minDuration(5*time.Second, maxDuration(left, time.Millisecond)))
		err := fn(attemptCtx)
		cancel()
		if !errors.Is(err, errPlacementUnavailable) {
			return err
		}
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if time.Until(deadline) <= delay {
			log.Printf("vmctl: %s: control database unreadable for %s: %v", what, placementRetryWindow, err)
			return &RecoveryRefusal{
				Kind:              RecoveryRefusalPlacementUnavailable,
				Reason:            "the control database did not answer; retry shortly",
				RetryAfterSeconds: placementRetryAfterSeconds,
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		if delay < time.Second {
			delay *= 2
		}
	}
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

// classifyPlacementErr keeps permanent store answers as themselves (an invalid
// write, a lost compare-and-swap) and calls anything else what it is, a
// database that did not answer, which the registry retries inside its window.
func classifyPlacementErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, placement.ErrInvalid), errors.Is(err, placement.ErrStale), errors.Is(err, placement.ErrNotFound), errors.Is(err, placement.ErrWrongKind):
		// A verdict, not an outage: a service id given to a computer path is
		// refused, never retried as "the database is down".
		return err
	}
	return fmt.Errorf("%w: %v", errPlacementUnavailable, err)
}

// ownershipComputerID is the id a computer's placement and marks are keyed by.
func ownershipComputerID(own *VMOwnership) string {
	return stableComputerID(own.UserID, own.DesktopID, own.ComputerID)
}

// newComputerID is the id a computer created now for (user, desktop) gets
// (resolveDesktopContext creates it with no stored id). For an ownership with
// no stored id, or the derived one, it equals ownershipComputerID; a legacy
// ownership that stored another id keeps it, and a new computer gets this one.
func newComputerID(userID, desktopID string) string { return stableComputerID(userID, desktopID, "") }

// ResolveSiteID is this host's site id from VMCTL_SITE_ID: trimmed, and
// DefaultSiteID when empty. It is resolved once and the result used everywhere.
func ResolveSiteID(env string) string {
	if env = strings.TrimSpace(env); env != "" {
		return env
	}
	return DefaultSiteID
}

// PlacementGate is what the registry asks about placements.
type PlacementGate interface {
	// Admit returns the computer's placement only if it names this site and
	// allows a start. The epoch and site it returns are what the issuer binds
	// every credential it mints for this start to (admission.go).
	Admit(ctx context.Context, computerID string) (placement.Placement, error)
	// Ensure places a computer with no row on this site at epoch 1.
	Ensure(ctx context.Context, computerID string) error
	// EnsureAll is Ensure for many computers; it returns the rows written.
	EnsureAll(ctx context.Context, computerIDs []string) (int, error)
	// Remove tombstones the placement of a removed computer.
	Remove(ctx context.Context, computerID string) error
}

// StorePlacementGate is the gate over the control database.
type StorePlacementGate struct {
	store  *placement.Store
	siteID string
}

// NewStorePlacementGate returns the gate for the host whose site id is siteID.
func NewStorePlacementGate(store *placement.Store, siteID string) *StorePlacementGate {
	return &StorePlacementGate{store: store, siteID: siteID}
}

func (g *StorePlacementGate) Admit(ctx context.Context, computerID string) (placement.Placement, error) {
	// A computer start is never admitted on a service's row: Get reads both kinds.
	if err := placement.GuardComputer(computerID); err != nil {
		return placement.Placement{}, &PlacementRefusal{ComputerID: computerID, Reason: err.Error()}
	}
	p, err := g.store.GetComputer(ctx, computerID)
	switch {
	case errors.Is(err, placement.ErrNotFound):
		return placement.Placement{}, &PlacementRefusal{ComputerID: computerID, Reason: "no placement row exists for it, so nothing proves no other site runs it (site " + g.siteID + ")"}
	case err != nil:
		return placement.Placement{}, fmt.Errorf("%w: %v", errPlacementUnavailable, err)
	}
	// The one predicate (placement.CheckStart), worded for this host.
	if err := placement.CheckStart(p, g.siteID); err != nil {
		var site *placement.SiteMismatchError
		var start *placement.StartNotAllowedError
		switch {
		case p.State == placement.StateRemoved:
			return placement.Placement{}, &PlacementRefusal{ComputerID: computerID, Reason: fmt.Sprintf("its placement is removed (epoch %d)", p.Epoch)}
		case errors.As(err, &site):
			return placement.Placement{}, &PlacementRefusal{ComputerID: computerID, Reason: fmt.Sprintf("its placement names site %s at epoch %d; this host is %s", p.SiteID, p.Epoch, g.siteID)}
		case errors.As(err, &start):
			return placement.Placement{}, &PlacementRefusal{ComputerID: computerID, Reason: fmt.Sprintf("its placement at epoch %d is %s", p.Epoch, p.State)}
		}
		return placement.Placement{}, &PlacementRefusal{ComputerID: computerID, Reason: err.Error()}
	}
	return p, nil
}

func (g *StorePlacementGate) Ensure(ctx context.Context, computerID string) error {
	p, _, err := g.store.Ensure(ctx, computerID, g.siteID)
	if err != nil {
		return classifyPlacementErr(err)
	}
	if p.SiteID != g.siteID || p.State == placement.StateRemoved {
		return &PlacementRefusal{ComputerID: computerID, Reason: fmt.Sprintf("its placement names site %s (%s) at epoch %d; this host is %s", p.SiteID, p.State, p.Epoch, g.siteID)}
	}
	return nil
}

func (g *StorePlacementGate) EnsureAll(ctx context.Context, computerIDs []string) (int, error) {
	return g.store.EnsureAll(ctx, g.siteID, computerIDs)
}

func (g *StorePlacementGate) Remove(ctx context.Context, computerID string) error {
	return classifyPlacementErr(g.store.Remove(ctx, computerID))
}

// SetPlacementGate installs the gate. It is set once at start, before vmctl
// serves; a registry without one (unit tests of other subsystems, and a dev
// vmctl with no control database) starts what it is asked to.
func (r *OwnershipRegistry) SetPlacementGate(g PlacementGate) {
	r.mu.Lock()
	r.placementGate = g
	r.mu.Unlock()
}

func (r *OwnershipRegistry) placementGateHandle() PlacementGate {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.placementGate
}

// admitPlacementFor is the check before a spawn of an existing computer.
func (r *OwnershipRegistry) admitPlacementFor(vmID string) error {
	_, _, err := r.admitPlacementEpochFor(vmID)
	return err
}

// admitPlacementEpochFor is admitPlacementFor, answering the computer and the
// placement epoch it admitted.
func (r *OwnershipRegistry) admitPlacementEpochFor(vmID string) (string, int64, error) {
	r.mu.RLock()
	gate := r.placementGate
	var computerID string
	if own := r.vmByID[vmID]; own != nil {
		computerID = ownershipComputerID(own)
	}
	r.mu.RUnlock()
	if gate == nil {
		return computerID, 0, nil
	}
	if computerID == "" {
		return "", 0, &PlacementRefusal{ComputerID: vmID, Reason: "the VM has no computer in the ownership registry"}
	}
	var epoch int64
	err := retryPlacement(context.Background(), r.hostStopping.Load, "admit "+computerID, func(ctx context.Context) error {
		p, err := gate.Admit(ctx, computerID)
		if err != nil {
			return err
		}
		epoch = p.Epoch
		return r.checkMoverStart(p)
	})
	return computerID, epoch, err
}

// SetHostGuard installs the gate every ordinary start of a computer of this host
// enters (HostController.BeginOrdinaryStart): wake, refresh, recovery and resume
// all pass spawnClaimed, so a stop that proved the computer down is not undone by
// a start admitted before it or after its floor.
func (r *OwnershipRegistry) SetHostGuard(f func(vmID string, admit func() (computerID string, epoch int64, err error)) (end func(), err error)) {
	r.mu.Lock()
	r.hostGuard = f
	r.mu.Unlock()
}

// A computer whose placement says moving, with this host as the target, is
// started by the mover and by nothing else: the gate admits the target at the
// moving epoch, and the mover (the move) names the start it makes
// here, after it has checked the image is the one that arrived. A deploy
// refresh, a resolve, a recovery or an idle wake that finds the same row is
// refused, so none can boot the pre-move image under the move.
//
// bootEpoch is the boot epoch the mover computed for this start, one above the
// higher of the two hosts' last. A start made inside the window reserves at
// least that, so the realization id and the credential idempotency key made
// from it cannot repeat ones the other host used. Zero means none.
func (r *OwnershipRegistry) AllowMoveStart(computerID string, epoch int64, sha string, bootEpoch int64) (release func()) {
	r.mu.Lock()
	if r.moveStarts == nil {
		r.moveStarts = make(map[string]moveWindow)
	}
	r.moveStarts[computerID] = moveWindow{epoch: epoch, sha: sha, boot: bootEpoch}
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		if r.moveStarts[computerID].epoch == epoch {
			delete(r.moveStarts, computerID)
		}
		r.mu.Unlock()
	}
}

func (r *OwnershipRegistry) checkMoverStart(p placement.Placement) error {
	if p.State != placement.StateMoving {
		return nil
	}
	r.mu.RLock()
	win := r.moveStarts[p.ComputerID]
	allowed := win.epoch == p.Epoch && p.Epoch > 0
	verify := r.moveStartVerify
	r.mu.RUnlock()
	if !allowed {
		return &PlacementRefusal{ComputerID: p.ComputerID, Reason: fmt.Sprintf("its placement at epoch %d is moving to this host: only the move starts it here", p.Epoch)}
	}
	// The permission is the mover's window, not a caller's identity, so the
	// image rule is held at the gate itself: whoever's start reaches it inside
	// the window boots the verified image of this epoch or nothing.
	if verify == nil {
		return &PlacementRefusal{ComputerID: p.ComputerID, Reason: "this host has no check of a move's image"}
	}
	if err := verify(p.ComputerID, p.Epoch, win.sha); err != nil {
		return &PlacementRefusal{ComputerID: p.ComputerID, Reason: "the move's image is not ready: " + err.Error()}
	}
	return nil
}

// moveBootFloor is the boot epoch floor of the mover's open window for
// computerID, or zero when no window is open.
func (r *OwnershipRegistry) moveBootFloor(computerID string) int64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.moveStarts[computerID].boot
}

// SetMoveStartVerifier installs the image rule of a start of a moving computer
// (the home endpoint of a move installs it).
func (r *OwnershipRegistry) SetMoveStartVerifier(f func(computerID string, epoch int64, sha string) error) {
	r.mu.Lock()
	r.moveStartVerify = f
	r.mu.Unlock()
}

// admissionFor is what vmctl, the placements' single writer and home's issuer,
// admits for a start of computerID on this host: the epoch of its placement and
// the site the start happens on (this host: the row's site when placed, its
// target when moving), read by the same gate that guards spawnClaimed. Every credential
// minted for the start (the tape capability envelope, the gateway bearer) is
// bound to them and to nothing home reads at mint time, and home refuses a
// mismatch. With no gate (development) nothing is admitted and nothing is
// bound. A refusal or an unreadable database mints nothing.
func (r *OwnershipRegistry) admissionFor(computerID string) (placement.Admission, error) {
	gate := r.placementGateHandle()
	if gate == nil {
		return placement.Admission{}, nil
	}
	var admitted placement.Placement
	err := retryPlacement(context.Background(), r.hostStopping.Load, "admit credentials of "+computerID, func(ctx context.Context) error {
		p, err := gate.Admit(ctx, computerID)
		if err == nil {
			err = r.checkMoverStart(p)
		}
		admitted = p
		return err
	})
	if err != nil {
		return placement.Admission{}, err
	}
	// The admission names the site the START happens on. For a placed row that
	// is the row's site. For a moving row it is the target: site_id still names
	// the host the computer leaves, and the issuers check an admission with the
	// same predicate the gate used (placement.CheckAdmission -> CheckStart),
	// which refuses the source's name. Admit only passed a moving row whose
	// target is this host, inside the mover's window.
	site := admitted.SiteID
	if admitted.State == placement.StateMoving {
		site = admitted.TargetSiteID
	}
	return placement.Admission{Present: true, Epoch: admitted.Epoch, Site: site}, nil
}

// ensurePlacementFor places a computer that is about to boot for the first
// time. It runs in the step that creates the computer, before anything boots.
func (r *OwnershipRegistry) ensurePlacementFor(ctx context.Context, own *VMOwnership) error {
	gate := r.placementGateHandle()
	if gate == nil {
		return nil
	}
	computerID := ownershipComputerID(own)
	return retryPlacement(ctx, r.hostStopping.Load, "place "+computerID, func(ctx context.Context) error { return gate.Ensure(ctx, computerID) })
}

// markPlacementReleasingLocked records, in the critical section that removes
// an ownership, that its placement tombstone is not written yet. A computer
// with the same stable id cannot be created until releasePlacement clears the
// mark (placementReleasingLocked), so the earlier removal's tombstone can never
// land on the new computer. r.mu is held.
func (r *OwnershipRegistry) markPlacementReleasingLocked(computerID string) {
	if r.placementReleasing == nil {
		r.placementReleasing = make(map[string]struct{})
	}
	r.placementReleasing[computerID] = struct{}{}
}

func (r *OwnershipRegistry) placementReleasingLocked(computerID string) bool {
	_, busy := r.placementReleasing[computerID]
	return busy
}

// releasePlacement tombstones a removed computer's placement and clears the
// mark set by markPlacementReleasingLocked. It runs outside r.mu. The
// ownership is already gone, so a failure is logged, not returned: a leftover
// placed row for a computer nothing holds boots nothing, and the listing shows
// it.
func (r *OwnershipRegistry) releasePlacement(computerID string) {
	if computerID == "" {
		return
	}
	defer func() {
		r.mu.Lock()
		delete(r.placementReleasing, computerID)
		r.mu.Unlock()
	}()
	gate := r.placementGateHandle()
	if gate == nil {
		return
	}
	err := retryPlacement(context.Background(), nil, "tombstone "+computerID, func(ctx context.Context) error { return gate.Remove(ctx, computerID) })
	if err != nil {
		log.Printf("vmctl: WARNING: placement of removed computer %s not tombstoned: %v", computerID, err)
	}
}

// BackfillPlacements places every computer in the ownership registry that has
// no placement row on this site at epoch 1. It never touches an existing row.
func (r *OwnershipRegistry) BackfillPlacements(ctx context.Context) (int, error) {
	gate := r.placementGateHandle()
	if gate == nil {
		return 0, nil
	}
	return r.backfillWith(ctx, gate)
}

func (r *OwnershipRegistry) backfillWith(ctx context.Context, gate PlacementGate) (int, error) {
	r.mu.RLock()
	ids := make([]string, 0, len(r.ownerships))
	for _, own := range r.ownerships {
		ids = append(ids, stableComputerID(own.UserID, own.DesktopID, own.ComputerID))
	}
	r.mu.RUnlock()
	sort.Strings(ids)
	return gate.EnsureAll(ctx, ids)
}

// InitPlacements is vmctl's start-up step for the placement tables, in the home
// role only: create them, seed this host's site as home if (and only if) the
// database has no home yet (a fresh database; placement.Store.SeedHome, under
// the home lock), check that the database's home is this host's site id,
// backfill, install the gate, and backfill once more. A home vmctl whose site
// id is not the database's home refuses with placement.ErrHomeMismatch (the
// caller must exit; waiting does not change it). On any other error the gate is
// not installed and the caller must not serve: it retries with backoff, so
// vmctl's health stays down and the deploy's health guard rolls a bad release
// back, instead of vmctl starting with every computer unbootable. siteID is the
// result of ResolveSiteID.
func InitPlacements(ctx context.Context, reg *OwnershipRegistry, db *sql.DB, siteID string) (*placement.Store, error) {
	siteID = ResolveSiteID(siteID)
	store := placement.NewControlStore(db)
	if err := store.EnsureSchema(ctx); err != nil {
		return nil, err
	}
	if err := store.SeedHome(ctx, siteID); err != nil {
		return nil, err
	}
	if _, err := store.Site(ctx, siteID); err != nil {
		return nil, fmt.Errorf("read this host's site %q: %w", siteID, err)
	}
	if err := installPlacements(ctx, reg, NewStorePlacementGate(store, siteID)); err != nil {
		return nil, err
	}
	log.Printf("vmctl: placements ready: site=%s (home)", siteID)
	return store, nil
}

// installPlacements backfills before the gate exists, installs it, and
// backfills again for a computer created in between. Nothing can spawn in the
// window in production: vmctl serves no request and starts no loop until
// InitPlacements returns (cmd/vmctl/main.go), and before the gate is installed
// a start is not gated, so the window refuses nothing. On error the gate is
// removed again.
func installPlacements(ctx context.Context, reg *OwnershipRegistry, gate PlacementGate) error {
	wrote, err := reg.backfillWith(ctx, gate)
	if err != nil {
		return fmt.Errorf("backfill placements: %w", err)
	}
	prev := reg.placementGateHandle()
	reg.SetPlacementGate(gate)
	more, err := reg.backfillWith(ctx, gate)
	if err != nil {
		reg.SetPlacementGate(prev)
		return fmt.Errorf("backfill placements (second pass): %w", err)
	}
	log.Printf("vmctl: %d computer(s) newly placed at epoch 1 (%d in the second pass)", wrote+more, more)
	return nil
}

// SetPlacements gives the handler the store behind the operator routes.
func (h *Handler) SetPlacements(store *placement.Store, siteID string) {
	h.placements = store
	h.placementSiteID = siteID
	h.placementGet = store.GetComputer
}

// HandlePlacements handles GET /internal/vmctl/placements: every placement
// and every site, read-only.
func (h *Handler) HandlePlacements(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
		return
	}
	if !isInternalCaller(r) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "vmctl control endpoints are not publicly accessible"})
		return
	}
	if h.placements == nil {
		writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: "placements are unavailable: no control database"})
		return
	}
	rows, err := h.placements.List(r.Context())
	if err == nil {
		var sites []placement.Site
		if sites, err = h.placements.Sites(r.Context()); err == nil {
			if rows == nil {
				rows = []placement.Placement{}
			}
			// site_id is home's id, read from the sites table (the store keeps it
			// once read): the proxy's own site when PROXY_SITE_ID is unset. It is
			// this vmctl's own id too, since a home vmctl starts only on the
			// table's home; reading the table keeps it true after an adoption.
			home, herr := h.placements.HomeSite(r.Context())
			if herr != nil {
				writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: herr.Error()})
				return
			}
			writeVMCTLJSON(w, http.StatusOK, map[string]any{
				"site_id": home, "sites": sites, "placements": rows, "count": len(rows),
			})
			return
		}
	}
	writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: err.Error()})
}

type siteStateRequest struct {
	State         string `json:"state"`
	ExpectedEpoch *int64 `json:"expected_epoch"`
}

// HandleSiteState handles POST /internal/vmctl/sites/{id}/state. Only the
// home's vmctl writes: a vmctl whose own site row lacks the home role refuses.
// The write is a compare-and-swap on the site's epoch.
func (h *Handler) HandleSiteState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
		return
	}
	if !isInternalCaller(r) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "vmctl control endpoints are not publicly accessible"})
		return
	}
	if h.placements == nil {
		writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: "placements are unavailable: no control database"})
		return
	}
	var req siteStateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "invalid JSON body"})
		return
	}
	if !placement.ValidSiteState(req.State) || req.ExpectedEpoch == nil {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "state (joining, active, draining, unreachable, lost, retired) and expected_epoch are required"})
		return
	}
	self, err := h.placements.Site(r.Context(), h.placementSiteID)
	if err != nil {
		writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: "this host's site row cannot be read: " + err.Error()})
		return
	}
	if !self.HasRole(placement.RoleHome) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "only the home's vmctl writes sites and placements; this host is " + self.ID})
		return
	}
	id := r.PathValue("id")
	site, err := h.placements.SetSiteState(r.Context(), id, *req.ExpectedEpoch, req.State)
	switch {
	case errors.Is(err, placement.ErrNotFound):
		writeVMCTLJSON(w, http.StatusNotFound, vmctlErrorResponse{Error: "no such site: " + id})
	case errors.Is(err, placement.ErrStale):
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: "the site's epoch is not expected_epoch; read it again"})
	case err != nil:
		writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: err.Error()})
	default:
		log.Printf("vmctl: site %s state set to %s (epoch %d)", site.ID, site.State, site.Epoch)
		writeVMCTLJSON(w, http.StatusOK, site)
	}
}

// PlacedElsewhereKind is the `kind` of the 409 that HandleResolve answers for a
// computer that this host may not serve now (station P3).
const PlacedElsewhereKind = "placed_elsewhere"

// placementResolveReadBound bounds the one placement read a resolve makes. The
// read is advisory here: an error or a timeout is logged and the resolve goes
// on as before, because the gate at spawn (Admit) still refuses what this site
// may not start. A resolve that succeeded before P3 cannot fail because of it.
//
// A read that fails or runs out of time also stops further reads for
// placementResolveCooldown, so a stalled store costs one resolve at most the
// bound, once per cooldown, not every resolve; the log line is limited the
// same way.
const (
	placementResolveReadBound = 200 * time.Millisecond
	placementResolveCooldown  = 5 * time.Second
)

// placedElsewhereResponse is the body of that 409.
type placedElsewhereResponse struct {
	Error         string `json:"error"`
	Kind          string `json:"kind"`
	ComputerID    string `json:"computer_id"`
	SiteID        string `json:"site_id"`
	Epoch         int64  `json:"placement_epoch"`
	State         string `json:"placement_state"`
	TargetSiteID  string `json:"target_site_id,omitempty"`
	AnsweringSite string `json:"answering_site_id"`
}

// placedElsewhere reads the placement of an existing computer of (user,
// desktop) and returns the answer when this host must not serve it: the row
// names another site, or it is moving or recovering. It returns nil when the
// computer is placed here, has no ownership here, has no row, or the read
// failed.
func (h *Handler) placedElsewhere(ctx context.Context, userID, desktopID string) *placedElsewhereResponse {
	// No site id (a handler built without placements, a dev vmctl with no
	// control database) means there is nothing to compare a row with: not a
	// computer placed elsewhere.
	if h == nil || h.placements == nil || h.placementSiteID == "" || h.registry == nil {
		return nil
	}
	own := h.registry.GetOwnershipForDesktop(userID, desktopID)
	if own == nil {
		return nil
	}
	return h.placedElsewhereFor(ctx, own)
}

// placedElsewhereFor is placedElsewhere for an ownership the caller holds
// (the ring walk reads every ownership once and asks per row). Same answer, the
// same bounded read and pause after a failing store.
func (h *Handler) placedElsewhereFor(ctx context.Context, own *VMOwnership) *placedElsewhereResponse {
	at, _ := h.lookupPlacedElsewhere(ctx, own)
	return at
}

// lookupPlacedElsewhere is placedElsewhereFor that also says when the
// placement could not be read (a failed read, or reads paused): then a nil
// answer does not confirm the computer is local. No placements, no row and a
// row placed here are confirmed answers.
func (h *Handler) lookupPlacedElsewhere(ctx context.Context, own *VMOwnership) (at *placedElsewhereResponse, unreadable bool) {
	if h == nil || h.placements == nil || h.placementSiteID == "" || own == nil {
		return nil, false
	}
	id := ownershipComputerID(own)
	now := time.Now()
	if now.UnixNano() < h.placementSkipUntil.Load() {
		return nil, true
	}
	get := h.placementGet
	if get == nil {
		get = h.placements.GetComputer
	}
	readCtx, cancel := context.WithTimeout(ctx, placementResolveReadBound)
	defer cancel()
	p, err := get(readCtx, id)
	if err != nil {
		// Only a failing store pauses the reads: a missing row is an answer,
		// and a caller that went away (its ctx canceled) says nothing about
		// the store. A read that ran out of its own bound does.
		if !errors.Is(err, placement.ErrNotFound) && ctx.Err() == nil {
			h.placementSkipUntil.Store(now.Add(placementResolveCooldown).UnixNano())
			if last := h.placementLogAt.Load(); now.UnixNano()-last > int64(30*time.Second) && h.placementLogAt.CompareAndSwap(last, now.UnixNano()) {
				log.Printf("vmctl: resolve: placement of %s not read, resolving as before (reads paused %s; this line at most every 30s): %v", id, placementResolveCooldown, err)
			}
		}
		return nil, !errors.Is(err, placement.ErrNotFound)
	}
	if !p.ClaimsSite() || (p.SiteID == h.placementSiteID && p.State == placement.StatePlaced) {
		return nil, false
	}
	return &placedElsewhereResponse{
		Error:         "computer " + id + " is not served by this host now",
		Kind:          PlacedElsewhereKind,
		ComputerID:    id,
		SiteID:        p.SiteID,
		Epoch:         p.Epoch,
		State:         p.State,
		TargetSiteID:  p.TargetSiteID,
		AnsweringSite: h.placementSiteID,
	}, false
}
