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

// DefaultSiteID is this host's site id when none is configured: node-b,
// which is home, site and edge, so production behaves as before.
const DefaultSiteID = placement.HomeSiteID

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

// errPlacementUnavailable is a start refused because the control database
// could not be read. It clears by itself, like a refusal for host memory.
var errPlacementUnavailable = errors.New("the placement of the computer cannot be read from the control database")

// PlacementGate is what the registry asks about placements.
type PlacementGate interface {
	// Admit returns nil only if the computer's placement names this site.
	Admit(ctx context.Context, computerID string) error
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

func (g *StorePlacementGate) Admit(ctx context.Context, computerID string) error {
	p, err := g.store.Get(ctx, computerID)
	switch {
	case errors.Is(err, placement.ErrNotFound):
		return &PlacementRefusal{ComputerID: computerID, Reason: "no placement row exists for it, so nothing proves no other site runs it (site " + g.siteID + ")"}
	case err != nil:
		return fmt.Errorf("%w: %v", errPlacementUnavailable, err)
	}
	switch {
	case p.State == placement.StateRemoved:
		return &PlacementRefusal{ComputerID: computerID, Reason: fmt.Sprintf("its placement is removed (epoch %d)", p.Epoch)}
	case p.SiteID != g.siteID:
		return &PlacementRefusal{ComputerID: computerID, Reason: fmt.Sprintf("its placement names site %s at epoch %d; this host is %s", p.SiteID, p.Epoch, g.siteID)}
	case p.State == placement.StateRecovering:
		return &PlacementRefusal{ComputerID: computerID, Reason: fmt.Sprintf("its placement at epoch %d is recovering", p.Epoch)}
	}
	return nil
}

func (g *StorePlacementGate) Ensure(ctx context.Context, computerID string) error {
	p, _, err := g.store.Ensure(ctx, computerID, g.siteID)
	if err != nil {
		return fmt.Errorf("%w: %v", errPlacementUnavailable, err)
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
	return g.store.Remove(ctx, computerID)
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
	r.mu.RLock()
	gate := r.placementGate
	var computerID string
	if own := r.vmByID[vmID]; own != nil {
		computerID = stableComputerID(own.UserID, own.DesktopID, own.ComputerID)
	}
	r.mu.RUnlock()
	if gate == nil {
		return nil
	}
	if computerID == "" {
		return &PlacementRefusal{ComputerID: vmID, Reason: "the VM has no computer in the ownership registry"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return gate.Admit(ctx, computerID)
}

// ensurePlacementFor places a computer that is about to boot for the first
// time. It runs in the step that creates the computer, before anything boots.
func (r *OwnershipRegistry) ensurePlacementFor(own *VMOwnership) error {
	gate := r.placementGateHandle()
	if gate == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return gate.Ensure(ctx, stableComputerID(own.UserID, own.DesktopID, own.ComputerID))
}

// releasePlacement tombstones a removed computer's placement. The ownership
// is already gone, so a failure is logged, not returned: a leftover placed row
// for a computer nothing holds boots nothing, and the listing shows it.
func (r *OwnershipRegistry) releasePlacement(computerID string) {
	gate := r.placementGateHandle()
	if gate == nil || computerID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := gate.Remove(ctx, computerID); err != nil {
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
	r.mu.RLock()
	ids := make([]string, 0, len(r.ownerships))
	for _, own := range r.ownerships {
		ids = append(ids, stableComputerID(own.UserID, own.DesktopID, own.ComputerID))
	}
	r.mu.RUnlock()
	sort.Strings(ids)
	return gate.EnsureAll(ctx, ids)
}

// InitPlacements is vmctl's start-up step for the placement tables: create
// them (and node-b) in the control database, check that this host's site id
// is a site in them, install the gate and backfill. On any error nothing is
// installed and the caller must not serve: the caller retries with backoff,
// so vmctl's health stays down and the deploy's health guard rolls a bad
// release back, instead of vmctl starting with every computer unbootable.
func InitPlacements(ctx context.Context, reg *OwnershipRegistry, db *sql.DB, siteID string) (*placement.Store, error) {
	siteID = strings.TrimSpace(siteID)
	if siteID == "" {
		siteID = DefaultSiteID
	}
	store := placement.NewStore(db)
	if err := store.EnsureSchema(ctx); err != nil {
		return nil, err
	}
	if _, err := store.Site(ctx, siteID); err != nil {
		return nil, fmt.Errorf("this host's site id %q has no row in sites (VMCTL_SITE_ID): %w", siteID, err)
	}
	gate := NewStorePlacementGate(store, siteID)
	prev := reg.placementGateHandle()
	reg.SetPlacementGate(gate)
	wrote, err := reg.BackfillPlacements(ctx)
	if err != nil {
		reg.SetPlacementGate(prev)
		return nil, fmt.Errorf("backfill placements: %w", err)
	}
	log.Printf("vmctl: placements ready: site=%s, %d computer(s) newly placed at epoch 1", siteID, wrote)
	return store, nil
}

// SetPlacements gives the handler the store behind the operator routes.
func (h *Handler) SetPlacements(store *placement.Store, siteID string) {
	h.placements = store
	h.placementSiteID = siteID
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
			writeVMCTLJSON(w, http.StatusOK, map[string]any{
				"site_id": h.placementSiteID, "sites": sites, "placements": rows, "count": len(rows),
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
