package vmctl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Home's operator routes for services (station S7a; design
// docs/design/service-operator-stop-structural-assessment-2026-12-07.md). Three
// routes, on home, internal callers only (isInternalCaller, the check every other
// internal route uses); stop and start are logged with their caller header
// (attributedLifecycle):
//
//	GET  /internal/vmctl/services              list
//	POST /internal/vmctl/services/{name}/stop  {}
//	POST /internal/vmctl/services/{name}/start {"epoch": n}
//
// The routes RECORD and OBSERVE; they never act on a site.
//
//   - stop sets one boolean of the service's row (placed or removed, no comparand:
//     a stop that can lose a race is not a stop) and answers from the row the one
//     statement returned. The supervisor's down pass stops the service at its site,
//     every tick, until the operator lifts it. Nothing is sent from here.
//   - start is one conditional statement: for a row placed at the epoch the caller
//     observed that has the stop, it clears the stop and raises the epoch by one,
//     so the next start is above the floor, and clears the service's restart times
//     and hold (the one act that resets the crash bound; a second write, and the
//     answer says if it failed). It is not a crash and is not charged as one.
//   - list is the only place a site is observed (read-only status reads, each
//     bounded; a site that fails once is not asked again in the call). What a site
//     did not say is "unknown"/absent, never a state.
//
// Nothing here names a computer: every store method takes a service NAME and is
// kind = 'service' in its SQL; a computer id or a "service:" id is refused before
// the store is touched.

// Bounds of the list route.
var (
	serviceListStatusTimeout = 5 * time.Second
	serviceListTotalTimeout  = 20 * time.Second
)

// ServiceOperator serves the three routes.
type ServiceOperator struct {
	Store     ServiceStore
	Endpoints func(siteID string) (ServiceEndpoint, error) // the list's read-only status reads
	// Reading is the catalog as read at start: it decides in_catalog and want.
	Reading ServiceCatalogReading
	// HomeID is home's own site id: a row placed there is not supervised.
	HomeID string
	Now    func() time.Time
	Logf   func(format string, args ...any)
	// Wake, when set, asks the supervisor for a tick now after a change. Correctness
	// never depends on it.
	Wake func()
}

func (o *ServiceOperator) logf(format string, args ...any) {
	if o.Logf != nil {
		o.Logf(format, args...)
	}
}

func (o *ServiceOperator) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// RegisterOperatorRoutes registers the three routes with handle (the server's
// HandleFunc). Stop and start are wrapped so the caller header is logged.
func (o *ServiceOperator) RegisterOperatorRoutes(handle func(pattern string, handler http.HandlerFunc)) {
	handle("/internal/vmctl/services", o.HandleList)
	handle("/internal/vmctl/services/{name}/stop", attributedLifecycle(o.HandleStop))
	handle("/internal/vmctl/services/{name}/start", attributedLifecycle(o.HandleStart))
}

// The typed answers of the operator routes (a `code` a client branches on).
const (
	opNotFound     = "service_not_found"
	opRemoved      = "service_removed"
	opStaleEpoch   = sc.CodeStaleEpoch
	opNotStopped   = "not_operator_stopped"
	opNotApplied   = "not_applied"
	opStoreFailed  = "store_unavailable"
	opHomePlaced   = "home_placed"
	opBadRequest   = "bad_request"
	opBodyMaxBytes = 4096
)

func opFail(w http.ResponseWriter, status int, code, format string, args ...any) {
	writeVMCTLJSON(w, status, vmctlErrorResponse{Error: fmt.Sprintf(format, args...), Code: code})
}

// admit is the check every route begins with: the existing internal caller
// check, then the method.
func (o *ServiceOperator) admit(w http.ResponseWriter, r *http.Request, method string) bool {
	if !isInternalCaller(r) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "vmctl control endpoints are not publicly accessible"})
		return false
	}
	if r.Method != method {
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
		return false
	}
	if o == nil || o.Store == nil {
		opFail(w, http.StatusServiceUnavailable, opStoreFailed, "the service operator is not configured on this host")
		return false
	}
	return true
}

// name reads the path's service name. A computer id and a "service:" id are
// refused here, before the store or a site is touched, with the contract's own
// status.
func (o *ServiceOperator) name(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := r.PathValue("name")
	if err := sc.CheckStoreName(name); err != nil {
		status := http.StatusBadRequest
		var ref *sc.Refusal
		if errors.As(err, &ref) && ref.Status != 0 {
			status = ref.Status
		}
		writeVMCTLJSON(w, status, vmctlErrorResponse{Error: err.Error(), Code: sc.CodeOf(err)})
		return "", false
	}
	return name, true
}

// body reads at most opBodyMaxBytes and decodes it strictly (the contract's own
// DecodeStrict: no unknown field, no duplicate key, no trailing data).
func (o *ServiceOperator) body(w http.ResponseWriter, r *http.Request, v any) bool {
	raw, err := io.ReadAll(io.LimitReader(r.Body, opBodyMaxBytes+1))
	if err != nil || len(raw) > opBodyMaxBytes || sc.DecodeStrict(raw, v) != nil {
		opFail(w, http.StatusBadRequest, opBadRequest, "the body is not what this route takes (a JSON object of at most %d bytes with exactly its fields)", opBodyMaxBytes)
		return false
	}
	return true
}

// find reads the service's row (tombstones included). An unreadable store is
// not "no row".
func (o *ServiceOperator) find(ctx context.Context, name string) (placement.ServiceRow, bool, error) {
	rows, err := o.Store.ListServiceRows(ctx, true)
	if err != nil {
		return placement.ServiceRow{}, false, err
	}
	id, _ := sc.ServiceID(name)
	for _, r := range rows {
		if r.ComputerID == id {
			return r, true, nil
		}
	}
	return placement.ServiceRow{}, false, nil
}

func (o *ServiceOperator) wake() {
	if o.Wake != nil {
		o.Wake()
	}
}

// StopAnswer is the body of a successful stop. It says what was recorded, from the
// row the statement returned, and nothing about any site.
type StopAnswer struct {
	Name            string `json:"name"`
	Epoch           int64  `json:"epoch"`
	Placement       string `json:"placement"`
	OperatorStopped bool   `json:"operator_stopped"`
	Note            string `json:"note"`
}

// HandleStop is POST /internal/vmctl/services/{name}/stop {}.
func (o *ServiceOperator) HandleStop(w http.ResponseWriter, r *http.Request) {
	if !o.admit(w, r, http.MethodPost) {
		return
	}
	name, ok := o.name(w, r)
	if !ok {
		return
	}
	var req struct{}
	if !o.body(w, r, &req) {
		return
	}
	ctx := r.Context()
	cur, found, err := o.find(ctx, name)
	if err != nil {
		opFail(w, http.StatusServiceUnavailable, opStoreFailed, "the placement store could not be read: nothing was recorded")
		o.logf("vmctl: service operator: stop %s: %v", name, err)
		return
	}
	if !found {
		opFail(w, http.StatusNotFound, opNotFound, "no service %s", name)
		return
	}
	if o.HomeID != "" && cur.SiteID == o.HomeID {
		opFail(w, http.StatusConflict, opHomePlaced, "service %s is placed on the home site, which is not supervised: nothing was recorded", name)
		return
	}
	row, found, err := o.Store.SetOperatorStop(ctx, name)
	if err != nil {
		opFail(w, http.StatusServiceUnavailable, opStoreFailed, "the operator stop could not be recorded: %v", err)
		return
	}
	if !found {
		opFail(w, http.StatusNotFound, opNotFound, "no service %s", name)
		return
	}
	o.wake()
	ans := StopAnswer{Name: name, Epoch: row.Epoch, Placement: row.State, OperatorStopped: true,
		Note: "recorded: the supervisor keeps the service down until an operator start (a stop is proven by the site and re-verified, not resent every tick); nothing was sent from this route; see `converged` in the list"}
	o.logf("vmctl: service operator: stop %s recorded at epoch %d (%s)", name, row.Epoch, row.State)
	writeVMCTLJSON(w, http.StatusOK, ans)
}

// HoldView is a service's crash-loop hold as the list and start report it. Held
// is absent when the store could not be read: an unknown is not "not held".
type HoldView struct {
	Held     *bool      `json:"held,omitempty"`
	Restarts int        `json:"restarts_in_window"`
	HeldAt   *time.Time `json:"held_at,omitempty"`
	Reason   string     `json:"reason,omitempty"`
}

func (o *ServiceOperator) hold(ctx context.Context, name string) HoldView {
	st, err := o.Store.ServiceState(ctx, name)
	if err != nil {
		o.logf("vmctl: service operator: the restart state of %s is not readable: %v", name, err)
		return HoldView{}
	}
	now := o.now()
	v := HoldView{}
	for _, t := range st.Restarts {
		if t.After(now.Add(-sc.ServiceRestartWindow)) {
			v.Restarts++
		}
	}
	held := sc.HeldNow(st.Restarts, now, sc.ServiceRestartWindow, sc.ServiceMaxRestarts)
	v.Held = &held
	if held {
		v.HeldAt, v.Reason = st.HeldAt, st.HeldReason
	}
	return v
}

// StartAnswer is the body of a successful start.
type StartAnswer struct {
	Name            string   `json:"name"`
	PreviousEpoch   int64    `json:"previous_epoch"`
	Epoch           int64    `json:"epoch"`
	OperatorStopped bool     `json:"operator_stopped"`
	Hold            HoldView `json:"hold"`
	Note            string   `json:"note"`
}

// HandleStart is POST /internal/vmctl/services/{name}/start {"epoch": n}.
func (o *ServiceOperator) HandleStart(w http.ResponseWriter, r *http.Request) {
	if !o.admit(w, r, http.MethodPost) {
		return
	}
	name, ok := o.name(w, r)
	if !ok {
		return
	}
	var req struct {
		Epoch int64 `json:"epoch"`
	}
	if !o.body(w, r, &req) {
		return
	}
	if req.Epoch < 1 {
		opFail(w, http.StatusBadRequest, opBadRequest, `the body is {"epoch": n}, the row's epoch (at least 1)`)
		return
	}
	ctx := r.Context()
	row, changed, err := o.Store.LiftOperatorStop(ctx, name, req.Epoch)
	if err != nil {
		opFail(w, http.StatusServiceUnavailable, opStoreFailed, "the operator stop could not be lifted: %v (nothing is known to have changed)", err)
		return
	}
	if !changed {
		o.refuseStart(ctx, w, name, req.Epoch)
		return
	}
	o.wake()
	// The one act that resets the crash bound: an operator start clears the restart
	// times and the hold of this service (a second write; the answer says if it failed).
	before := o.hold(ctx, name)
	cleared := o.Store.ClearServiceRestarts(ctx, name)
	ans := StartAnswer{Name: name, PreviousEpoch: req.Epoch, Epoch: row.Epoch, OperatorStopped: false, Hold: o.hold(ctx, name)}
	ans.Note = "recorded: the stop is lifted and the epoch raised; the supervisor starts the service if the catalog names it at its site; see `converged` in the list for what the site shows. Not a crash: nothing is charged for the start"
	switch {
	case cleared != nil:
		ans.Note += fmt.Sprintf("; the crash-loop hold could not be cleared (%v) and still applies", cleared)
	case before.Held != nil && *before.Held:
		ans.Note += "; the crash-loop hold was cleared (an operator start is the one act that resets the bound)"
	}
	o.logf("vmctl: service operator: start %s: epoch %d -> %d", name, req.Epoch, row.Epoch)
	writeVMCTLJSON(w, http.StatusOK, ans)
}

// refuseStart says why a lift matched nothing, from a second read; if that read
// fails the answer says so and claims no reason.
func (o *ServiceOperator) refuseStart(ctx context.Context, w http.ResponseWriter, name string, epoch int64) {
	cur, found, err := o.find(ctx, name)
	switch {
	case err != nil:
		opFail(w, http.StatusConflict, opNotApplied, "service %s: nothing was changed; the reason could not be read (the placement store failed): %v", name, err)
	case !found:
		opFail(w, http.StatusNotFound, opNotFound, "no service %s", name)
	case cur.State != placement.StatePlaced:
		opFail(w, http.StatusConflict, opRemoved, "service %s is removed from the catalog (epoch %d): nothing was changed", name, cur.Epoch)
	case o.HomeID != "" && cur.SiteID == o.HomeID:
		opFail(w, http.StatusConflict, opHomePlaced, "service %s is placed on the home site: nothing was changed", name)
	case cur.Epoch != epoch:
		opFail(w, http.StatusConflict, opStaleEpoch, "service %s is at epoch %d, not %d: nothing was changed", name, cur.Epoch, epoch)
	case !cur.OperatorStopped:
		opFail(w, http.StatusConflict, opNotStopped, "service %s holds no operator stop: this route lifts a stop and starts nothing else; nothing was changed", name)
	default: // it matched on the second read: it changed between the two
		opFail(w, http.StatusConflict, opNotApplied, "service %s changed while the start was made: nothing was changed; read the list and try again", name)
	}
}

// ServiceListItem is one service in the list. What a site did not say is absent
// or "unknown", never a state.
type ServiceListItem struct {
	Name            string `json:"name"`
	Site            string `json:"site"`
	Epoch           int64  `json:"epoch"`
	Placement       string `json:"placement"` // "placed" or "removed"
	OperatorStopped bool   `json:"operator_stopped"`
	InCatalog       bool   `json:"in_catalog"`
	Want            string `json:"want"` // "up", "down" or "leave"
	// The site's own answer at the time of the call: absent when it did not answer
	// (ObservedError says why).
	Phase         string `json:"phase,omitempty"`
	Live          string `json:"live,omitempty"`
	ObservedError string `json:"observed_error,omitempty"`
	SiteFloor     *int64 `json:"site_floor,omitempty"`
	ObeyedEpoch   *int64 `json:"obeyed_epoch,omitempty"`
	// Converged: for down, the site shows the process down and a floor at or above
	// the epoch; for up, the service is healthy at the row's epoch. Absent when the
	// site did not answer or the row is not asked about (leave).
	Converged *bool    `json:"converged,omitempty"`
	Hold      HoldView `json:"hold"`
}

// HandleList is GET /internal/vmctl/services.
func (o *ServiceOperator) HandleList(w http.ResponseWriter, r *http.Request) {
	if !o.admit(w, r, http.MethodGet) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), serviceListTotalTimeout)
	defer cancel()
	rows, err := o.Store.ListServiceRows(ctx, true)
	if err != nil {
		opFail(w, http.StatusServiceUnavailable, opStoreFailed, "the placement store could not be read")
		o.logf("vmctl: service operator: list: %v", err)
		return
	}
	entries := map[string]sc.CatalogEntry{}
	if o.Reading.Authoritative() {
		for _, e := range o.Reading.Entries {
			entries[e.Name] = e
		}
	}
	silent := NewSiteSilence()
	items := make([]ServiceListItem, 0, len(rows))
	for _, row := range rows {
		name, err := sc.ServiceName(row.ComputerID)
		if err != nil {
			continue
		}
		entry, in := entries[name]
		it := ServiceListItem{Name: name, Site: row.SiteID, Epoch: row.Epoch, Placement: row.State, OperatorStopped: row.OperatorStopped,
			InCatalog: in, Want: serviceWant(o.HomeID, row, entries, name), Hold: o.hold(ctx, name)}
		switch {
		case o.HomeID != "" && row.SiteID == o.HomeID:
			it.ObservedError = "placed on the home site: no site to ask"
		case o.Endpoints == nil:
			it.ObservedError = "no site endpoints on this host"
		default:
			o.observe(ctx, &it, row.Placement, entry, silent)
		}
		items = append(items, it)
	}
	writeVMCTLJSON(w, http.StatusOK, map[string]any{"services": items})
}

// observe asks the row's site once, bounded, and fills only what the site said. A
// failure silences the site for the rest of the call.
func (o *ServiceOperator) observe(ctx context.Context, it *ServiceListItem, row placement.Placement, entry sc.CatalogEntry, silent *SiteSilence) {
	if ctx.Err() != nil {
		it.ObservedError = "the call's time ran out before this site was asked"
		return
	}
	if silent.Silent(row.SiteID) {
		it.ObservedError = fmt.Sprintf("site %s did not answer earlier in this call", row.SiteID)
		return
	}
	ep, err := o.Endpoints(row.SiteID)
	if err != nil {
		silent.Mark(row.SiteID)
		it.ObservedError = clipDetail(err.Error())
		return
	}
	sctx, cancel := context.WithTimeout(ctx, serviceListStatusTimeout)
	st, err := ep.Status(sctx, row.ComputerID, row.Epoch)
	cancel()
	if err != nil {
		silent.Mark(row.SiteID) // any failure: a site that cannot answer one status is not asked again in this call
		it.ObservedError = clipDetail(err.Error())
		return
	}
	live := ServiceLive(st)
	if st.Unknown || live == sc.LiveUnknown {
		it.ObservedError = "the site cannot read its process table"
		return
	}
	floor, obeyed := st.StoppedAt, st.ObeyedEpoch
	it.Phase, it.Live, it.SiteFloor, it.ObeyedEpoch = st.Phase, live, &floor, &obeyed
	var conv bool
	switch it.Want {
	case wantDown:
		conv = live == sc.LiveDown && st.StoppedAt >= row.Epoch
	case wantUp:
		conv = st.Running && live == sc.LiveUp && st.StartedAtMove == row.Epoch && st.RunningImage == entry.Image && st.LaunchDigest == entry.Launch().Digest()
	default:
		return
	}
	it.Converged = &conv
}
