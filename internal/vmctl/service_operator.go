package vmctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Home's operator routes for services (station S7a, worker-slice design section
// 11; build plan I0.7 rule 3 and I0.14). Three routes, on home, internal callers
// only (isInternalCaller, the one check every other internal route uses):
//
//	GET  /internal/vmctl/services              list
//	POST /internal/vmctl/services/{name}/stop  {"epoch": n}
//	POST /internal/vmctl/services/{name}/start {"epoch": n}
//
// What each is, and what each is not:
//
//   - stop is service_stop at the row's epoch: a floor at the SITE. The floor is
//     durable there and the supervisor leaves a service whose floor is at or above
//     the row's epoch alone (SupDownByStop), so the stop survives the next tick, a
//     deploy and a vmctl restart without any new durable state at home. The route
//     reads the row's epoch again after the site answered: a stop that landed at an
//     epoch the row has since left is reported as superseded, never as stopped.
//   - start lifts exactly that stop: it requires the site to say, in a status read
//     that succeeded, that a floor is held at or above the row's epoch, and then
//     raises the row's epoch by one (compare and swap). It does not touch
//     service_state, so a crash-loop hold is NOT cleared, and the answer says so.
//     The supervisor starts the service on a later tick (two looks, one restart
//     counted against the bound: a start is not a way around the bound).
//   - list reads the store and then, for each placed row, the site's status, each
//     read bounded and a site that fails once is silent for the rest of the call.
//     A site that did not answer is "unknown", never "stopped".
//
// Nothing here names a computer: every store method takes a service NAME and is
// kind = 'service' in its SQL, a computer id or a "service:" id in the path is
// refused before any call, and the only site calls are the four service ones.
// Not built, on purpose (design section 11): a hold clear (the hold lifts by
// itself within the hour), a public route, a CLI, restart as a verb.

// ServiceOperatorStore is the part of the store the operator routes use.
type ServiceOperatorStore interface {
	ListServices(ctx context.Context, includeRemoved bool) ([]placement.Placement, error)
	ServiceState(ctx context.Context, name string) (sc.ServiceState, error)
	// BumpServiceEpoch: a placed row at observedEpoch goes to observedEpoch+1 (the
	// row it returns); every other case is (zero, false, nil). It never touches
	// service_state.
	BumpServiceEpoch(ctx context.Context, name string, observedEpoch int64) (placement.Placement, bool, error)
}

// Bounds of the list route. A status read is bounded by listStatusTimeout, a site
// that failed once is not asked again in the same call, and the whole call by
// listTotalTimeout.
var (
	serviceListStatusTimeout = 5 * time.Second
	serviceListTotalTimeout  = 20 * time.Second
)

// ServiceOperator serves the three routes.
type ServiceOperator struct {
	Store     ServiceOperatorStore
	Endpoints func(siteID string) (ServiceEndpoint, error)
	// Reading is the catalog as read at start: it only decides the list's
	// in_catalog column.
	Reading ServiceCatalogReading
	// HomeID is home's own site id: a row placed there has no site to call.
	HomeID string
	Now    func() time.Time
	Logf   func(format string, args ...any)

	mu sync.Mutex // serializes stop and start: one operator act at a time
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
// HandleFunc).
func (o *ServiceOperator) RegisterOperatorRoutes(handle func(pattern string, handler http.HandlerFunc)) {
	handle("/internal/vmctl/services", o.HandleList)
	handle("/internal/vmctl/services/{name}/stop", o.HandleStop)
	handle("/internal/vmctl/services/{name}/start", o.HandleStart)
}

// The typed answers of the operator routes (a `code` a client branches on).
const (
	opNotFound        = "service_not_found"
	opRemoved         = "service_removed"
	opStaleEpoch      = sc.CodeStaleEpoch
	opNotStopped      = "not_operator_stopped"
	opSuperseded      = "superseded"
	opSiteUnavailable = "site_unavailable"
	opStoreFailed     = "store_unavailable"
	opHomePlaced      = "home_placed"
	opBadRequest      = "bad_request"
)

func opFail(w http.ResponseWriter, status int, code, format string, args ...any) {
	writeVMCTLJSON(w, status, vmctlErrorResponse{Error: fmt.Sprintf(format, args...), Code: code})
}

type operatorRequest struct {
	Epoch int64 `json:"epoch"`
}

// admit is the check every route begins with: the existing internal caller
// check, then (for a named route) the method, the name and the body.
func (o *ServiceOperator) admit(w http.ResponseWriter, r *http.Request, method string) bool {
	if !isInternalCaller(r) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "vmctl control endpoints are not publicly accessible"})
		return false
	}
	if r.Method != method {
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
		return false
	}
	if o == nil || o.Store == nil || o.Endpoints == nil {
		opFail(w, http.StatusServiceUnavailable, opStoreFailed, "the service operator is not configured on this host")
		return false
	}
	return true
}

// named parses the name and the body of stop and start. A computer id and a
// "service:" id are refused here, before the store or a site is touched.
func (o *ServiceOperator) named(w http.ResponseWriter, r *http.Request) (string, int64, bool) {
	name := r.PathValue("name")
	if err := sc.CheckStoreName(name); err != nil {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: err.Error(), Code: sc.CodeOf(err)})
		return "", 0, false
	}
	var req operatorRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.Epoch < 1 {
		opFail(w, http.StatusBadRequest, opBadRequest, `the body is {"epoch": n}, the row's epoch (at least 1)`)
		return "", 0, false
	}
	if dec.More() {
		opFail(w, http.StatusBadRequest, opBadRequest, `the body is {"epoch": n} and nothing else`)
		return "", 0, false
	}
	return name, req.Epoch, true
}

// row finds the service's row (tombstones included) and refuses a removed one
// and a stale epoch. Only a service row can be found: ListServices is kind =
// 'service' by definition.
func (o *ServiceOperator) row(ctx context.Context, w http.ResponseWriter, name string, epoch int64) (placement.Placement, bool) {
	rows, err := o.Store.ListServices(ctx, true)
	if err != nil {
		opFail(w, http.StatusServiceUnavailable, opStoreFailed, "the placement store could not be read: nothing was done")
		o.logf("vmctl: service operator: %s: the store could not list services: %v", name, err)
		return placement.Placement{}, false
	}
	id, _ := sc.ServiceID(name)
	for _, p := range rows {
		if p.ComputerID != id {
			continue
		}
		switch {
		case p.State != placement.StatePlaced:
			opFail(w, http.StatusConflict, opRemoved, "service %s is removed from the catalog (epoch %d): nothing was done", name, p.Epoch)
		case p.Epoch != epoch:
			opFail(w, http.StatusConflict, opStaleEpoch, "service %s is at epoch %d, not %d: nothing was done", name, p.Epoch, epoch)
		case o.HomeID != "" && p.SiteID == o.HomeID:
			opFail(w, http.StatusConflict, opHomePlaced, "service %s is placed on the home site: there is no site to ask", name)
		default:
			return p, true
		}
		return placement.Placement{}, false
	}
	opFail(w, http.StatusNotFound, opNotFound, "no service %s", name)
	return placement.Placement{}, false
}

// failSite answers a failed site call: a typed refusal keeps its code and its
// status when that is a client-class one, anything else is "the site did not
// answer" and says nothing is known to have changed.
func failSite(w http.ResponseWriter, what string, err error) {
	var ref *sc.Refusal
	if errors.As(err, &ref) && ref.Status >= 400 && ref.Status < 500 {
		opFail(w, ref.Status, ref.Code, "%s: the site refused: %s", what, ref.Detail)
		return
	}
	opFail(w, http.StatusBadGateway, opSiteUnavailable, "%s: the site did not answer in time or the call failed: %v (nothing is known to have changed)", what, err)
}

// StopAnswer is the body of a successful stop.
type StopAnswer struct {
	Name  string `json:"name"`
	Epoch int64  `json:"epoch"`
	// FloorConfirmed: a status read after the stop showed a floor at or above the
	// epoch. False means the stop was answered but the confirming read failed or
	// disagreed (then Note says which); the supervisor's own reads decide what
	// happens next, not this field.
	FloorConfirmed bool   `json:"floor_confirmed"`
	Note           string `json:"note"`
}

// HandleStop is POST /internal/vmctl/services/{name}/stop {"epoch": n}.
func (o *ServiceOperator) HandleStop(w http.ResponseWriter, r *http.Request) {
	if !o.admit(w, r, http.MethodPost) {
		return
	}
	name, epoch, ok := o.named(w, r)
	if !ok {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	ctx := r.Context()
	row, ok := o.row(ctx, w, name, epoch)
	if !ok {
		return
	}
	ep, err := o.Endpoints(row.SiteID)
	if err != nil {
		failSite(w, "stop "+name, err)
		return
	}
	sctx, cancel := context.WithTimeout(ctx, serviceStopTimeout)
	err = ep.Stop(sctx, row.ComputerID, row.Epoch)
	cancel()
	if err != nil {
		o.logf("vmctl: service operator: stop %s at %s epoch %d failed: %v", name, row.SiteID, row.Epoch, err)
		failSite(w, "stop "+name, err)
		return
	}
	// The floor is for the epoch the row had. A row that moved in the meantime is
	// not stopped by it.
	if cur, ok := o.sameRow(ctx, name, epoch); !ok {
		o.logf("vmctl: service operator: stop %s landed at epoch %d but the row is now %+v", name, epoch, cur)
		opFail(w, http.StatusConflict, opSuperseded, "the stop landed at epoch %d, but the row is no longer placed at that epoch: it does not hold; read the list and stop again", epoch)
		return
	}
	ans := StopAnswer{Name: name, Epoch: epoch}
	cctx, ccancel := context.WithTimeout(ctx, serviceListStatusTimeout)
	st, serr := ep.Status(cctx, row.ComputerID, row.Epoch)
	ccancel()
	switch {
	case serr != nil:
		ans.Note = fmt.Sprintf("the site answered the stop; the confirming status read failed: %v", serr)
	case st.Unknown:
		ans.Note = "the site answered the stop; its process table cannot be read, so the confirming read says nothing"
	case st.StoppedAt < epoch:
		ans.Note = fmt.Sprintf("the site answered the stop but its status shows a floor of %d, below epoch %d", st.StoppedAt, epoch)
	default:
		ans.FloorConfirmed = true
		ans.Note = "stopped: the site holds a floor at this epoch, which survives a deploy and a restart of vmctl; the supervisor leaves the service alone until an operator start"
	}
	o.logf("vmctl: service operator: stop %s at %s epoch %d: %s", name, row.SiteID, epoch, ans.Note)
	writeVMCTLJSON(w, http.StatusOK, ans)
}

// sameRow reads the row again and says whether it is still placed at epoch.
// An error is "no", never "yes".
func (o *ServiceOperator) sameRow(ctx context.Context, name string, epoch int64) (placement.Placement, bool) {
	rows, err := o.Store.ListServices(ctx, true)
	if err != nil {
		return placement.Placement{}, false
	}
	id, _ := sc.ServiceID(name)
	for _, p := range rows {
		if p.ComputerID == id {
			return p, p.State == placement.StatePlaced && p.Epoch == epoch
		}
	}
	return placement.Placement{}, false
}

// HoldView is a service's crash-loop hold as the list and start report it.
type HoldView struct {
	Held     bool       `json:"held"`
	Known    bool       `json:"known"` // false: the store could not be read, Held says nothing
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
	v := HoldView{Known: true, HeldAt: st.HeldAt, Reason: st.HeldReason}
	for _, t := range st.Restarts {
		if t.After(now.Add(-sc.ServiceRestartWindow)) {
			v.Restarts++
		}
	}
	v.Held = sc.HeldNow(st.Restarts, now, sc.ServiceRestartWindow, sc.ServiceMaxRestarts)
	if !v.Held {
		v.HeldAt, v.Reason = nil, ""
	}
	return v
}

// StartAnswer is the body of a successful start.
type StartAnswer struct {
	Name          string   `json:"name"`
	PreviousEpoch int64    `json:"previous_epoch"`
	Epoch         int64    `json:"epoch"`
	Hold          HoldView `json:"hold"`
	Note          string   `json:"note"`
}

// HandleStart is POST /internal/vmctl/services/{name}/start {"epoch": n}.
func (o *ServiceOperator) HandleStart(w http.ResponseWriter, r *http.Request) {
	if !o.admit(w, r, http.MethodPost) {
		return
	}
	name, epoch, ok := o.named(w, r)
	if !ok {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	ctx := r.Context()
	row, ok := o.row(ctx, w, name, epoch)
	if !ok {
		return
	}
	// Only an operator stop is lifted: the site must say, in a read that
	// succeeded, that a floor is held at or above this epoch. A running, a crashed,
	// a held or an unreadable service is not started by this route.
	ep, err := o.Endpoints(row.SiteID)
	if err != nil {
		failSite(w, "start "+name, err)
		return
	}
	sctx, cancel := context.WithTimeout(ctx, serviceStatusTimeout)
	st, err := ep.Status(sctx, row.ComputerID, row.Epoch)
	cancel()
	switch {
	case err != nil:
		failSite(w, "start "+name, err)
		return
	case st.Unknown:
		opFail(w, http.StatusBadGateway, opSiteUnavailable, "start %s: the site cannot read its process table, so it cannot say the service is stopped: nothing was done", name)
		return
	case st.StoppedAt < row.Epoch:
		opFail(w, http.StatusConflict, opNotStopped, "service %s holds no operator stop at epoch %d (the site's floor is %d): this route lifts a stop and does not start or restart anything else; nothing was done", name, row.Epoch, st.StoppedAt)
		return
	}
	next, changed, err := o.Store.BumpServiceEpoch(ctx, name, row.Epoch)
	if err != nil {
		opFail(w, http.StatusServiceUnavailable, opStoreFailed, "the epoch could not be raised: %v (nothing is known to have changed)", err)
		return
	}
	if !changed {
		opFail(w, http.StatusConflict, opStaleEpoch, "service %s is no longer placed at epoch %d: nothing was done", name, row.Epoch)
		return
	}
	ans := StartAnswer{Name: name, PreviousEpoch: row.Epoch, Epoch: next.Epoch, Hold: o.hold(ctx, name)}
	ans.Note = "the operator stop is lifted (epoch raised); the supervisor starts the service on a later tick, after two looks, counted as one restart"
	switch {
	case !ans.Hold.Known:
		ans.Note += "; the crash-loop hold could not be read and is not touched by this route"
	case ans.Hold.Held:
		ans.Note += "; the service is ALSO held for restarting too often, and this route does not clear that hold: it stays down until fewer than the maximum restarts are inside the window"
	default:
		ans.Note += "; no crash-loop hold is in force (this route does not clear one)"
	}
	o.logf("vmctl: service operator: start %s at %s: epoch %d -> %d: %s", name, row.SiteID, row.Epoch, next.Epoch, ans.Note)
	writeVMCTLJSON(w, http.StatusOK, ans)
}

// The list's per-service site status. "unknown" is what a site that did not
// answer is, and it is not "stopped".
const (
	SiteStatusUnknown  = "unknown"
	SiteStatusRunning  = "running"
	SiteStatusStarting = "starting"
	SiteStatusStopped  = "stopped"
	SiteStatusDown     = "down" // the record says running and the process is proven not to be (a crash)
	SiteStatusNone     = "none" // the site answered: it holds no record of the service
	SiteStatusRemoved  = "removed"
)

// ServiceListItem is one service in the list.
type ServiceListItem struct {
	Name      string `json:"name"`
	Site      string `json:"site"`
	Epoch     int64  `json:"epoch"`
	Placement string `json:"placement"` // "placed" or "removed"
	InCatalog bool   `json:"in_catalog"`
	// SiteStatus is what the site said at the time of the call, or "unknown"
	// (with SiteError) when it did not say. A removed row is not asked.
	SiteStatus string `json:"site_status"`
	SiteError  string `json:"site_error,omitempty"`
	// OperatorStopped is meaningful only when SiteStatus is known: the site's
	// floor is at or above the row's epoch.
	OperatorStopped *bool    `json:"operator_stopped,omitempty"`
	BootEpoch       int64    `json:"boot_epoch,omitempty"`
	RunningImage    string   `json:"running_image,omitempty"`
	CeilingImage    string   `json:"ceiling_image,omitempty"`
	Hold            HoldView `json:"hold"`
}

// HandleList is GET /internal/vmctl/services.
func (o *ServiceOperator) HandleList(w http.ResponseWriter, r *http.Request) {
	if !o.admit(w, r, http.MethodGet) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), serviceListTotalTimeout)
	defer cancel()
	rows, err := o.Store.ListServices(ctx, true)
	if err != nil {
		opFail(w, http.StatusServiceUnavailable, opStoreFailed, "the placement store could not be read")
		o.logf("vmctl: service operator: list: the store could not list services: %v", err)
		return
	}
	inCatalog := map[string]bool{}
	if o.Reading.Authoritative() {
		for _, e := range o.Reading.Entries {
			inCatalog[e.Name] = true
		}
	}
	silent := NewSiteSilence()
	items := make([]ServiceListItem, 0, len(rows))
	for _, row := range rows {
		name, err := sc.ServiceName(row.ComputerID)
		if err != nil {
			continue
		}
		it := ServiceListItem{Name: name, Site: row.SiteID, Epoch: row.Epoch, Placement: row.State, InCatalog: inCatalog[name], SiteStatus: SiteStatusUnknown, Hold: o.hold(ctx, name)}
		switch {
		case row.State != placement.StatePlaced:
			it.SiteStatus = SiteStatusRemoved
		case o.HomeID != "" && row.SiteID == o.HomeID:
			it.SiteError = "placed on the home site: no site to ask"
		default:
			o.fillStatus(ctx, &it, row, silent)
		}
		items = append(items, it)
	}
	writeVMCTLJSON(w, http.StatusOK, map[string]any{"services": items})
}

// fillStatus asks the row's site once, bounded; a failure silences the site for
// the rest of the call and leaves the item unknown.
func (o *ServiceOperator) fillStatus(ctx context.Context, it *ServiceListItem, row placement.Placement, silent *SiteSilence) {
	if ctx.Err() != nil {
		it.SiteError = "the call's time ran out before this site was asked"
		return
	}
	if silent.Silent(row.SiteID) {
		it.SiteError = fmt.Sprintf("site %s did not answer earlier in this call", row.SiteID)
		return
	}
	ep, err := o.Endpoints(row.SiteID)
	if err != nil {
		silent.Mark(row.SiteID)
		it.SiteError = clipDetail(err.Error())
		return
	}
	sctx, cancel := context.WithTimeout(ctx, serviceListStatusTimeout)
	st, err := ep.Status(sctx, row.ComputerID, row.Epoch)
	cancel()
	if err != nil {
		silent.MarkIfTransport(row.SiteID, err)
		it.SiteError = clipDetail(err.Error())
		return
	}
	if st.Unknown {
		it.SiteError = "the site cannot read its process table"
		return
	}
	switch {
	case st.Phase == sc.PhaseStarting:
		it.SiteStatus = SiteStatusStarting
	case st.Running:
		it.SiteStatus = SiteStatusRunning
	case st.Phase == sc.PhaseStopped:
		it.SiteStatus = SiteStatusStopped
	case st.Phase == sc.PhaseRunning:
		it.SiteStatus = SiteStatusDown
	case st.Phase == sc.PhaseNone || st.Phase == "":
		it.SiteStatus = SiteStatusNone
	default:
		it.SiteError = fmt.Sprintf("the site named a phase %q this build does not know", st.Phase)
		return
	}
	stopped := st.StoppedAt >= row.Epoch
	it.OperatorStopped = &stopped
	it.BootEpoch, it.RunningImage, it.CeilingImage = st.BootEpoch, st.RunningImage, st.CeilingImage
}
