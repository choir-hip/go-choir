package vmctl

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// The one host-side implementation (station M5, rule 1 of
// docs/problems/cold-move-review-does-not-converge-2026-12-03.md).
//
// A site's vmctl and the home's own host do the same job for a move: stop a
// computer and PROVE it down, keep a floor under which nothing starts again,
// serialize a stop with a start in flight, start a computer on the image that
// arrived for its epoch, hold the image, move it aside and back. Three rounds of
// review found the same asymmetry three times (home lacked what the site had),
// so there is one implementation, HostController, and two thin adapters over
// it: SiteController (signed HTTP) and LocalEndpoint (home's registry). Neither
// adapter has stop, proof, floor, lock or image logic of its own.
//
// What it guarantees, for one VM:
//   - a stop returns only once the VM is proven down (the manager's table AND the
//     host's process table; an unreadable table is unknown, never down), and
//     only after every start admitted before it has finished: starts register
//     with the VM's gate, a stop takes the gate exclusively and waits for them;
//   - a stop at epoch E leaves a floor: no start at E or below is admitted, by
//     the instruction path or by any ordinary start of the registry (wake,
//     refresh, recovery: the registry's spawnClaimed enters the same gate);
//   - an image that is aside (data.img.moved-<epoch>, the name held by an empty
//     directory) is startable by no one.

// Sentinel errors, each carried by a hostError with the HTTP status a site
// answers.
var (
	errNotProvenDown = errors.New("the VM cannot be proven down on this host (it may still be running)")
	errStaleInstruct = errors.New("the instruction's placement epoch is behind what this host has obeyed for the computer")
	errGateBusy      = errors.New("a stop of this computer is in progress")
)

// hostError is an error with the status a site answers for it.
type hostError struct {
	Status int
	Msg    string
	Err    error
	// Code is a typed refusal code (servicecontract.Code*), or "".
	Code string
}

func (e *hostError) Error() string {
	if e.Msg == "" && e.Err != nil {
		return e.Err.Error()
	}
	if e.Err != nil && e.Msg != "" {
		return e.Msg + ": " + e.Err.Error()
	}
	return e.Msg
}
func (e *hostError) Unwrap() error { return e.Err }

func hErr(status int, err error, format string, args ...any) *hostError {
	return &hostError{Status: status, Err: err, Msg: fmt.Sprintf(format, args...)}
}

// siteVMRecord is what the host started: enough to re-adopt after its own restart.
type siteVMRecord struct {
	ComputerID     string `json:"computer_id"`
	VMID           string `json:"vm_id"`
	PlacementEpoch int64  `json:"placement_epoch"`
	BootEpoch      int64  `json:"boot_epoch"`
	HostURL        string `json:"host_url,omitempty"`
	Phase          string `json:"phase"` // starting | running | stopped
	// GuestRelease is the release the boot at BootEpoch was launched from. The
	// manager forgets it for a guest it re-adopts after this controller
	// restarts; the record keeps it so the status can still say it.
	GuestRelease string `json:"guest_release,omitempty"`
	// Kind is "computer" or "service" (build plan I0.7.7). A record written
	// before the service VM kind has none, and an empty kind MEANS computer; a
	// record whose kind, VM id and key do not agree fails closed for that VM
	// only (recordKind).
	Kind string `json:"kind,omitempty"`
	// Service is a service record's launch, digest and boot placement epoch
	// (station S2b); nil for a computer.
	Service *siteServiceState `json:"service,omitempty"`
}

type siteState struct {
	Epochs    map[string]int64         `json:"epochs"`     // computer -> highest placement epoch obeyed
	StopFloor map[string]int64         `json:"stop_floor"` // computer -> epoch at or below which nothing starts (set by an explicit stop)
	VMs       map[string]*siteVMRecord `json:"vms"`        // vm id -> record
	Bound     map[string]string        `json:"bound"`      // vm id -> the computer it was first used for
}

// HostConfig configures a HostController. The accessors are read at each use,
// so a test (or a reconfiguration) can swap what they return.
type HostConfig struct {
	Label     string // for logs: the site id
	StateDir  string // <StateDir>/<vmID>/data.img
	StateFile func() string
	Host      func() SiteHost
	Marker    func() guestPlannedRestartMarker
	// Role is SiteRoleSite for a site's controller (NewSiteController). Any
	// other value, the empty one included, is a home-role controller: it refuses
	// every service operation with wrong_kind (I0.7.9; S5b removes it).
	Role string
	// ServiceCeiling is the site's own ceiling file as of this request; nil
	// declares nothing. FreeDisk and FreeMemMiB are what the budget reads.
	ServiceCeiling func() *sc.ServiceCeilingFile
	FreeDisk       func(path string) (uint64, error)
	FreeMemMiB     func() (int, error)
	// JailChrootBase and JailExecName identify Firecracker's jail directory
	// (<JailChrootBase>/<JailExecName>/<vmID>) so the superseded-image reaper
	// can clean orphaned hardlinks alongside superseded images. When empty,
	// JailChrootBase defaults to <StateDir>/.jail and JailExecName to "firecracker".
	JailChrootBase string
	JailExecName   string
	// OwnershipInactive returns "" when local home ownership state confirms the
	// VM is inactive (no active/booting/degraded state and no open BootClaim),
	// or a non-empty refusal reason otherwise. nil is a no-op (for site hosts).
	OwnershipInactive func(vmID string) string
	// HasMountUnder reports whether path or any descendant is an active mount
	// point. nil defaults to reading /proc/mounts on Linux.
	HasMountUnder func(path string) (bool, error)
	// Now overrides time.Now for age-floor checks in tests; nil uses time.Now.
	Now func() time.Time
}

type vmGate struct {
	mu     sync.Mutex
	cond   *sync.Cond
	starts int
	excl   bool
	serial sync.Mutex // one instructed start at a time
}

// HostController is the host-side implementation of a move's operations.
type HostController struct {
	cfg    HostConfig
	images *imageStore
	label  atomic.Pointer[string] // SetLabel; see siteLabel

	mu    sync.Mutex
	st    siteState
	gates map[string]*vmGate
	// saveErr is the result of the last save of the state file.
	saveErr error

	// The service operations' own state (service_host.go): a lock per service
	// name, and the launches admitted but not yet recorded (under mu).
	svcLocks   serviceLocks
	svcPending map[string]sc.ServiceLaunch
	svcCeiling atomic.Pointer[func() *sc.ServiceCeilingFile]
	nilLogged  map[string]bool // ids whose null record was logged (under mu)
}

func newHostController(cfg HostConfig) (*HostController, error) {
	h := &HostController{cfg: cfg, images: newImageStore(cfg.StateDir), gates: map[string]*vmGate{}}
	if sf := cfg.StateFile(); sf != "" {
		// The state directory is made here, once. If it cannot be made the host
		// still starts: the ordinary start never depends on it, and an instructed
		// operation fails on its own save.
		if err := os.MkdirAll(filepath.Dir(sf), 0o750); err != nil {
			log.Printf("vmctl: host state directory %s cannot be created: %v", filepath.Dir(sf), err)
		}
	}
	h.st = siteState{Epochs: map[string]int64{}, StopFloor: map[string]int64{}, VMs: map[string]*siteVMRecord{}, Bound: map[string]string{}}
	if sf := cfg.StateFile(); sf != "" {
		var saved siteState
		if err := readJSON(sf, &saved); err == nil {
			if saved.Epochs != nil {
				h.st.Epochs = saved.Epochs
			}
			if saved.StopFloor != nil {
				h.st.StopFloor = saved.StopFloor
			}
			if saved.VMs != nil {
				h.st.VMs = saved.VMs
			}
			if saved.Bound != nil {
				h.st.Bound = saved.Bound
			}
		} else if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			return nil, fmt.Errorf("host state %s: %w", sf, err)
		}
	}
	// A crash between the rename that put an image aside and the empty directory
	// that holds its name leaves the name free (vmmanager would make a fresh
	// image there): held again before this host starts or serves anything.
	if err := h.images.HoldAll(); err != nil {
		return nil, fmt.Errorf("host images: %w", err)
	}
	return h, nil
}

func (h *HostController) saveLocked() error {
	sf := h.cfg.StateFile()
	if sf == "" {
		return nil
	}
	err := writeJSONAtomic(sf, h.st)
	h.saveErr = err
	return err
}

// Degraded says why this host controller cannot be trusted to hold a move's
// floors and holds: its last save of the state file failed. nil when it can.
// The mover refuses to start, resume or abandon a move while it is degraded.
func (h *HostController) Degraded() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.saveErr != nil {
		return fmt.Errorf("the host controller cannot save its state: %w", h.saveErr)
	}
	return nil
}

func (h *HostController) host() SiteHost { return h.cfg.Host() }

// ---- the per-VM gate ----------------------------------------------------------

func (h *HostController) gate(vmID string) *vmGate {
	h.mu.Lock()
	defer h.mu.Unlock()
	g := h.gates[vmID]
	if g == nil {
		g = &vmGate{}
		g.cond = sync.NewCond(&g.mu)
		h.gates[vmID] = g
	}
	return g
}

// beginStart registers a start. It is refused (not queued) while a stop holds
// the gate, which also keeps a start that is inside another start (the
// registry's, inside an instructed one) from ever waiting on a stop that waits
// on it.
func (g *vmGate) beginStart() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.excl {
		return errGateBusy
	}
	g.starts++
	return nil
}

func (g *vmGate) endStart() {
	g.mu.Lock()
	g.starts--
	g.cond.Broadcast()
	g.mu.Unlock()
}

// lockExcl takes the gate exclusively once every start registered before it has
// finished.
func (g *vmGate) lockExcl() {
	g.mu.Lock()
	for g.excl {
		g.cond.Wait()
	}
	g.excl = true
	for g.starts > 0 {
		g.cond.Wait()
	}
	g.mu.Unlock()
}

func (g *vmGate) unlockExcl() {
	g.mu.Lock()
	g.excl = false
	g.cond.Broadcast()
	g.mu.Unlock()
}

func (g *vmGate) tryLockExcl() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.excl || g.starts > 0 {
		return false
	}
	g.excl = true
	return true
}

// BeginOrdinaryStart is what the registry's spawnClaimed enters before it boots,
// wakes, recovers or refreshes a computer of this host. admit reads the
// placement and returns the computer and the epoch it admits. The start is
// refused if a stop left a floor at or above that epoch, or if the VM's image is
// aside. The returned end is called when the spawn is over.
func (h *HostController) BeginOrdinaryStart(vmID string, admit func() (computerID string, epoch int64, err error)) (func(), error) {
	// What the VM id alone decides is decided before the admission is asked, so a
	// refused ordinary start spends no admission and changes nothing: the name
	// rule (the one Start and every route apply, so the ordinary start cannot
	// admit what Start then refuses) and the service-like prefix.
	if err := ValidVMID(vmID); err != nil {
		return nil, hErr(http.StatusBadRequest, err, "")
	}
	if HasServiceVMPrefix(vmID) {
		return nil, refusalErr(sc.Refuse(sc.CodeWrongKind, "the ordinary start is for computers only"))
	}
	g := h.gate(vmID)
	if err := g.beginStart(); err != nil {
		return nil, err
	}
	// A panic in the admission or the check must not leak the registered start:
	// it would wedge every later exclusive lock of this VM.
	handedOver := false
	defer func() {
		if !handedOver {
			g.endStart()
		}
	}()
	computerID, epoch, err := admit()
	if err != nil {
		return nil, err
	}
	// The principal is learned from the admission: a service principal is refused
	// outright, whatever the pair (the matching pair included), because Start
	// would write a computer's record over a service's. This path does not reach
	// bind, so it is fenced here.
	if sc.IsServiceID(computerID) || HasServicePrincipalPrefix(computerID) {
		return nil, refusalErr(sc.Refuse(sc.CodeWrongKind, "the ordinary start is for computers only"))
	}
	if computerID != "" {
		if err := checkVMID(computerID, vmID); err != nil {
			return nil, refusalErr(err)
		}
	}
	if err := h.checkStartable(vmID, computerID, epoch, false, false); err != nil {
		return nil, err
	}
	// The start is an admission at this epoch: the high-water mark learns it, so a
	// stop at an older epoch can never reach the copy it starts. (With no placement
	// gate there is no epoch, and nothing to record.)
	if epoch > 0 {
		if err := h.raiseOrdinary(computerID, epoch); err != nil {
			return nil, err
		}
	}
	handedOver = true
	return g.endStart, nil
}

// checkStartable is the ONE check of whether a computer's image may be started at
// a placement epoch, asked by the ordinary start (exact=false: an image verified
// at or before the epoch, or none yet, which vmmanager makes) and by the
// instructed start of a move (exact=true: the image verified for exactly this
// epoch, and present). It reads the floor, whether the image is aside, and the
// image as resolveImage reads it.
func (h *HostController) checkStartable(vmID, computerID string, epoch int64, exact, mustExist bool) error {
	h.mu.Lock()
	floor := h.st.StopFloor[computerID]
	h.mu.Unlock()
	if floor > 0 && epoch <= floor {
		return fmt.Errorf("the computer was stopped at placement epoch %d: nothing starts at or below it", floor)
	}
	img, err := h.images.Info(vmID)
	if err != nil {
		// On the ordinary path an unreadable image is refused only on positive
		// evidence of a hold, an aside or an unfinished install; otherwise the
		// start proceeds exactly as it did before this lane.
		if !exact && !mustExist {
			if why := h.images.holdEvidence(vmID); why != "" {
				return fmt.Errorf("%s (%v)", why, err)
			}
			log.Printf("vmctl: the image of %s cannot be read (%v): the ordinary start proceeds", vmID, err)
			return nil
		}
		return err
	}
	if img.AsideBeside > 0 {
		return fmt.Errorf("an image is aside (epoch %d) beside a live data image: which is the computer's is an operator's decision", img.AsideBeside)
	}
	if img.Moved > 0 {
		return fmt.Errorf("the image of the computer is aside for a move (epoch %d): nothing starts it", img.Moved)
	}
	if !img.Present {
		if mustExist {
			return fmt.Errorf("this host holds no data image for the computer")
		}
		return nil
	}
	if img.Superseded {
		return fmt.Errorf("the data image here is superseded: it was left behind by a move")
	}
	if (exact && img.Epoch != epoch) || (!exact && img.Epoch > epoch) {
		return fmt.Errorf("the data image was verified for placement epoch %d, not %d", img.Epoch, epoch)
	}
	return nil
}

// Touch validates the VM id and binds it to the computer, without taking the
// gate.
func (h *HostController) Touch(vmID, computerID string) error {
	if vmID == "" {
		return hErr(http.StatusBadRequest, nil, "vm_id is required")
	}
	if _, err := h.images.vmDir(vmID); err != nil {
		return hErr(http.StatusBadRequest, err, "")
	}
	return h.bind(vmID, computerID)
}

// VerifyVM validates the VM id and the computer binding like Touch, but reads
// only: it never first-binds st.Bound and writes nothing. A status read uses
// this so observing a computer has zero side effects on the host's state.
func (h *HostController) VerifyVM(vmID, computerID string) error {
	if vmID == "" {
		return hErr(http.StatusBadRequest, nil, "vm_id is required")
	}
	if _, err := h.images.vmDir(vmID); err != nil {
		return hErr(http.StatusBadRequest, err, "")
	}
	if err := checkVMID(computerID, vmID); err != nil {
		return refusalErr(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.verifyBindingLocked(vmID, computerID)
}

// verifyBindingLocked is the read-only half of bind: the record checks and the
// first-binder fence, without creating a binding. h.mu is held.
func (h *HostController) verifyBindingLocked(vmID, computerID string) error {
	if rec, present := h.st.VMs[vmID]; rec == nil && present {
		// A null record at this id is not absence (a start would overwrite it).
		h.noteNilRecordLocked(vmID)
		return refusalErr(sc.Refuse(sc.CodeWrongKind, "the record of this VM is null: it fails closed"))
	}
	if rec := h.st.VMs[vmID]; rec != nil {
		kind, err := recordKind(vmID, rec)
		if err != nil {
			log.Printf("vmctl: host %s: the record of VM %q is inconsistent (%v): every operation on it is refused", h.siteLabel(), clipID(vmID), err)
			return refusalErr(sc.Refuse(sc.CodeWrongKind, "the record of this VM is inconsistent: it fails closed"))
		}
		if kind != sc.KindOfID(computerID) {
			return refusalErr(sc.Refuse(sc.CodeWrongKind, "this VM is a %s, the operation is for a %s", kind, sc.KindOfID(computerID)))
		}
	}
	owner, bound := h.st.Bound[vmID]
	if bound && owner != computerID {
		return hErr(http.StatusForbidden, nil, "the VM id belongs to another computer on this host")
	}
	return nil
}

// ---- bind, raise ------------------------------------------------------------------

// op is the preamble of an operation on a VM: the VM id is bound to the
// instruction's computer (the first computer to use a VM id owns it here), the
// gate is taken exclusively, and with raise the epoch high-water mark is raised
// under it. release must be called.
func (h *HostController) op(vmID, computerID string, epoch int64, raise bool) (release func(), err error) {
	if vmID == "" {
		return nil, hErr(http.StatusBadRequest, nil, "vm_id is required")
	}
	if _, err := h.images.vmDir(vmID); err != nil {
		return nil, hErr(http.StatusBadRequest, err, "")
	}
	g := h.gate(vmID)
	g.lockExcl()
	release = g.unlockExcl
	if err := h.bind(vmID, computerID); err != nil {
		release()
		return nil, err
	}
	if raise {
		if err := h.raise(computerID, epoch); err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}

// bind is the ONE funnel every route that reaches a VM's directory, record or
// process goes through (Touch, op, Start): it is where the id-to-VM fence of the
// service VM kind is enforced (build plan I0.1, S2a). In order: the pure
// CheckPrincipalVM (a service id only with its derived VM id; a computer never
// with a service VM id), then the record of this VM id, which must be
// consistent (recordKind: fail closed for this VM only) and of the kind of the
// caller's id, then first-binder-wins.
func (h *HostController) bind(vmID, computerID string) error {
	if err := checkVMID(computerID, vmID); err != nil {
		return refusalErr(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.verifyBindingLocked(vmID, computerID); err != nil {
		return err
	}
	owner, bound := h.st.Bound[vmID]
	if bound && owner != computerID {
		return hErr(http.StatusForbidden, nil, "the VM id belongs to another computer on this host")
	}
	if !bound {
		h.st.Bound[vmID] = computerID
		if err := h.saveLocked(); err != nil {
			delete(h.st.Bound, vmID)
			return hErr(http.StatusInternalServerError, err, "the host's state cannot be saved")
		}
	}
	return nil
}

// raise records that the host obeys an instruction at epoch, durably. An epoch
// behind the high-water mark is refused, checked under the same lock as the
// write; a write that cannot be made fails the operation.
// raiseOrdinary is raise for an ordinary start: the high-water mark is raised in
// memory whatever the disk says (a state file that cannot be written does not
// refuse a start that never needed it), and a failed save is logged. A stale
// epoch is still refused.
func (h *HostController) raiseOrdinary(computerID string, epoch int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if epoch < h.st.Epochs[computerID] {
		return hErr(http.StatusConflict, errStaleInstruct, "")
	}
	if epoch > h.st.Epochs[computerID] {
		h.st.Epochs[computerID] = epoch
		if err := h.saveLocked(); err != nil {
			log.Printf("vmctl: the host's high-water mark for %s cannot be saved (%v): the start proceeds, the mark is in memory only", computerID, err)
		}
	}
	return nil
}

func (h *HostController) raise(computerID string, epoch int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if epoch < h.st.Epochs[computerID] {
		return hErr(http.StatusConflict, errStaleInstruct, "")
	}
	if epoch > h.st.Epochs[computerID] {
		prev := h.st.Epochs[computerID]
		h.st.Epochs[computerID] = epoch
		if err := h.saveLocked(); err != nil {
			h.st.Epochs[computerID] = prev
			return hErr(http.StatusInternalServerError, err, "the host's state cannot be saved")
		}
	}
	return nil
}

// behind reports an instruction below the high-water mark (checked before any
// work, again under raise).
func (h *HostController) behind(computerID string, epoch int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return epoch < h.st.Epochs[computerID]
}

// ---- the proof of down --------------------------------------------------------------

// vmUpState is the one proof that a VM is or is not running. A VM is down only
// when the manager does not track it AND no Firecracker process of that VM id
// exists; a process table that cannot be read is unknown, never down; a process
// the manager does not track is up.
func vmUpState(tracked func(vmID string) bool, live func() (map[string][]int, error), vmID string) (up, unknown bool) {
	if tracked(vmID) {
		return true, false
	}
	table, err := live()
	if err != nil || table == nil {
		return false, true
	}
	if len(table[vmID]) > 0 {
		return true, false
	}
	return false, false
}

// managerSaysDown is true for the two states in which the manager holds a VM it
// has itself killed: its StopVM and its hibernate keep the instance in the table
// (marked stopped or hibernated) and do not remove it. Every other state, an
// unknown one included, counts as tracked and therefore up.
//
// "failed" is the third: the manager marks a VM failed when its process exits
// under it (a crash of the guest) or its boot does not become ready. Like the
// other two it is not believed: the process table decides. Without it a
// computer that crashed on a site was reported running for ever, and could
// not be started again (2026-12-05).
func managerSaysDown(vm *VMInstanceInfo) bool {
	return vm != nil && (vm.State == "stopped" || vm.State == "hibernated" || vm.State == "failed")
}

// liveState: a VM the manager tracks is up, EXCEPT one the manager itself marks
// stopped, hibernated or failed; that one is not taken as down on the manager's word
// either, it falls through to the process table, which alone proves down. (Until
// 2026-12-05 "in the manager's table" meant up, so no computer that was running
// could ever be held: the stop left it in the table and the proof refused.)
// trackedUp is the manager's VM when the manager tracks it as up, else nil: a
// stopped, hibernated or failed entry is not a VM anyone can mark, ask for an address or
// call "already started" (reviews of 2026-12-05).
func (h *HostController) trackedUp(vmID string) *VMInstanceInfo {
	if vm := h.host().GetVM(vmID); vm != nil && !managerSaysDown(vm) {
		return vm
	}
	return nil
}

func (h *HostController) liveState(vmID string) (up, unknown bool) {
	host := h.host()
	return vmUpState(func(id string) bool {
		vm := host.GetVM(id)
		return vm != nil && !managerSaysDown(vm)
	}, host.LiveVMs, vmID)
}

func (h *HostController) provenDown(vmID string) error {
	if up, unknown := h.liveState(vmID); up || unknown {
		return hErr(http.StatusConflict, errNotProvenDown, "")
	}
	return nil
}

// stopVM stops the VM and returns nil only when it is proven down: a tracked VM
// is stopped through the manager, a process still there after that (or one the
// manager never tracked, a survivor of a restart) is reaped, and the process
// table is read again.
func (h *HostController) stopVM(vmID string) error {
	host := h.host()
	if host.GetVM(vmID) != nil {
		if err := host.StopVM(vmID); err != nil {
			return hErr(http.StatusConflict, err, "stop VM")
		}
	}
	live, err := host.LiveVMs()
	if err != nil {
		return hErr(http.StatusConflict, errNotProvenDown, "%v", err)
	}
	if len(live[vmID]) > 0 {
		if err := host.ReapVM(vmID); err != nil {
			return hErr(http.StatusConflict, errNotProvenDown, "reap: %v", err)
		}
	}
	return h.provenDown(vmID)
}

// Status is what the host says of a VM.
func (h *HostController) Status(vmID string) EndpointStatus {
	return h.statusOf(vmID, "", false)
}

// statusOf is Status; with forPrincipal it also sets the principal's kind and
// the epoch this host obeys for it, read under the same lock as the record.
func (h *HostController) statusOf(vmID, computerID string, forPrincipal bool) EndpointStatus {
	st := EndpointStatus{}
	if info, err := h.images.Info(vmID); err == nil {
		st.Image = info
	}
	h.mu.Lock()
	// The record is mutated in place (markStopped; the end of Start; the failure
	// path of Start), so the four fields used below are copied here, under the
	// lock, and the pointer is not used after the unlock.
	var recBoot, recPlacement int64
	var recPhase, recRelease string
	haveRec := false
	if r := h.st.VMs[vmID]; r != nil {
		haveRec, recBoot, recPlacement, recPhase, recRelease = true, r.BootEpoch, r.PlacementEpoch, r.Phase, r.GuestRelease
	}
	if forPrincipal {
		st.Kind = sc.KindOfID(computerID)
		st.ObeyedEpoch = h.st.Epochs[computerID]
	}
	h.mu.Unlock()
	if haveRec {
		st.BootEpoch = recBoot
		st.StartedAtMove = recPlacement
		st.RecordPhase = recPhase
	}
	up, unknown := h.liveState(vmID)
	st.Running, st.Unknown = up, unknown
	if unknown {
		st.UnknownWhy = "the process table cannot be read"
	}
	host := h.host()
	if st.Running && h.trackedUp(vmID) == nil {
		// Running, and nothing here has adopted it: its health is not known, and
		// "not healthy" would be a fabricated answer.
		st.Unknown = true
		st.UnknownWhy = "a process runs that this site's controller does not own"
	}
	if vm := h.trackedUp(vmID); vm != nil {
		st.Healthy = vm.Healthy
		if st.Running {
			st.GuestAddress = guestAddressOf(vm.HostURL)
			st.RunningRelease = vm.GuestRelease
			if st.RunningRelease == "" && haveRec && recPhase == "running" && recBoot == vm.Epoch {
				// A re-adopted guest: the manager no longer knows its release,
				// this host's record of that same boot does.
				st.RunningRelease = recRelease
			}
		}
		if ok, err := host.CheckHealth(vmID); err != nil {
			// A probe that errors says nothing: not the last value, not healthy.
			st.Healthy, st.Unknown = false, true
			st.UnknownWhy = "the process is up and its health probe fails (a hung guest)"
		} else {
			st.Healthy = ok
		}
		if vm.Epoch > st.BootEpoch {
			st.BootEpoch = vm.Epoch
		}
	}
	return st
}

// StopFloorOf is the placement epoch at or below which the computer was told
// to stop here (0: never told).
func (h *HostController) StopFloorOf(computerID string) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.st.StopFloor[computerID]
}

func (h *HostController) markStopped(vmID string, floor bool, computerID string, epoch int64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if rec := h.st.VMs[vmID]; rec != nil {
		rec.Phase = "stopped"
	}
	if floor && epoch > h.st.StopFloor[computerID] {
		h.st.StopFloor[computerID] = epoch
	}
	return h.saveLocked()
}

// QuiesceAndHold is ONE operation under the per-computer gate: a running
// computer's guest is asked for a planned-restart marker (it refuses with a 409
// while busy unless allowBusy), the VM is stopped and proven down, the stop
// leaves its floor at epoch, and the image goes aside under the move's epoch
// (the name data.img held by an empty directory). There is no instant between the
// stop, the floor and the hold at which a start could get in. It returns the
// image as it was before it went aside. Idempotent.
func (h *HostController) QuiesceAndHold(ctx context.Context, vmID, computerID string, epoch, moveEpoch int64, allowBusy bool) (ImageInfo, error) {
	if moveEpoch <= epoch {
		return ImageInfo{}, hErr(http.StatusBadRequest, nil, "the move epoch %d must be above the placement epoch %d", moveEpoch, epoch)
	}
	release, err := h.op(vmID, computerID, epoch, true)
	if err != nil {
		return ImageInfo{}, err
	}
	defer release()
	up, unknown := h.liveState(vmID)
	if unknown {
		return ImageInfo{}, hErr(http.StatusConflict, errNotProvenDown, "")
	}
	if up {
		vm := h.trackedUp(vmID)
		if vm == nil {
			return ImageInfo{}, hErr(http.StatusConflict, errNotProvenDown, "a process the host's manager does not track runs it")
		}
		marker := h.cfg.Marker()
		if marker == nil {
			marker = httpGuestMarker{}
		}
		switch outcome, detail := marker.mark(ctx, VMOwnership{VMID: vmID, ComputerURL: vm.HostURL}, "cold-move", allowBusy); outcome {
		case guestMarkWritten:
		case guestMarkBusy:
			return ImageInfo{}, hErr(http.StatusConflict, ErrComputerBusy, "%s", detail)
		default:
			return ImageInfo{}, hErr(http.StatusBadGateway, nil, "the guest could not write its planned-restart marker (%s): %s", outcome, detail)
		}
		if err := h.stopVM(vmID); err != nil {
			return ImageInfo{}, err
		}
	}
	if err := h.provenDown(vmID); err != nil {
		return ImageInfo{}, err
	}
	// The floor is durable before the image goes aside.
	if err := h.markStopped(vmID, true, computerID, epoch); err != nil {
		return ImageInfo{}, hErr(http.StatusInternalServerError, err, "the VM was stopped but the host's state cannot be saved")
	}
	before, err := h.images.Info(vmID)
	if err != nil {
		return ImageInfo{}, hErr(http.StatusConflict, err, "")
	}
	if err := h.images.MoveAside(vmID, moveEpoch); err != nil {
		return ImageInfo{}, hErr(http.StatusConflict, err, "the image could not be held")
	}
	if before.Moved == moveEpoch {
		return h.images.Info(vmID)
	}
	return before, nil
}

// Stop stops the computer, proves it down, and leaves the floor: answered only
// after the floor is durable.
func (h *HostController) Stop(vmID, computerID string, epoch int64) error {
	release, err := h.op(vmID, computerID, epoch, true)
	if err != nil {
		return err
	}
	defer release()
	// A stop never hits a copy admitted at a newer epoch: the high-water mark
	// (raised by every instructed op and every ordinary start) already refused an
	// older epoch; a copy this host recorded under a newer one is refused too.
	// Copied under h.mu so memory safety does not rest on the gate; the gate
	// (held exclusive here) is what makes the VALUES current.
	h.mu.Lock()
	var recEpoch int64
	var recPhase string
	haveRec := false
	if rec := h.st.VMs[vmID]; rec != nil {
		haveRec, recEpoch, recPhase = true, rec.PlacementEpoch, rec.Phase
	}
	h.mu.Unlock()
	if haveRec && recEpoch > epoch && recPhase != "stopped" {
		return hErr(http.StatusConflict, errStaleInstruct, "a copy admitted at placement epoch %d runs here; a stop at %d does not reach it", recEpoch, epoch)
	}
	if err := h.stopVM(vmID); err != nil {
		return err
	}
	if err := h.markStopped(vmID, true, computerID, epoch); err != nil {
		return hErr(http.StatusInternalServerError, err, "the host's state cannot be saved")
	}
	return nil
}

// StopForRestart is the planned stop of a computer that is to be started
// again here, under the same placement: the guest writes its planned-restart
// marker (a busy guest is refused unless allowBusy), the VM is stopped and
// proven down, and NO stop floor is left, so a start at this placement epoch
// is accepted afterwards. It is the stop of a refresh in place: nothing
// moves, the image stays where it is. A VM that is already down is left as
// it is. Stop (with its floor) is the stop of a computer that is leaving.
//
// bootEpoch names the one boot the stop is for: a VM that runs under any
// other boot epoch is not stopped. A placement epoch does not change across
// a restart in place, so without this a delayed or repeated instruction
// would stop the computer the restart had just started.
func (h *HostController) StopForRestart(ctx context.Context, vmID, computerID string, epoch, bootEpoch int64, target string, allowBusy bool) error {
	return h.stopBoot(ctx, vmID, computerID, epoch, bootEpoch, func(marker guestPlannedRestartMarker, own VMOwnership) (bool, error) {
		switch outcome, detail := marker.mark(ctx, own, target, allowBusy); outcome {
		case guestMarkWritten:
			return true, nil
		case guestMarkBusy:
			return false, hErr(http.StatusConflict, ErrComputerBusy, "%s", detail)
		default:
			return false, hErr(http.StatusBadGateway, nil, "the guest could not write its planned-restart marker (%s): %s", outcome, detail)
		}
	})
}

// stopBoot stops the one boot named for a restart, leaving no floor. The VM's
// gate is held from the check of that boot through the question to the guest
// to the stop, so no other boot can begin in between. ask decides whether it may
// stop, and reports whether it left a marker for the next boot.
func (h *HostController) stopBoot(ctx context.Context, vmID, computerID string, epoch, bootEpoch int64, ask func(guestPlannedRestartMarker, VMOwnership) (wroteMarker bool, err error)) error {
	if bootEpoch <= 0 {
		return hErr(http.StatusBadRequest, nil, "a stop for a restart names the boot epoch it stops")
	}
	release, err := h.op(vmID, computerID, epoch, true)
	if err != nil {
		return err
	}
	defer release()
	h.mu.Lock()
	var recEpoch int64
	var recPhase string
	if rec := h.st.VMs[vmID]; rec != nil {
		recEpoch, recPhase = rec.PlacementEpoch, rec.Phase
	}
	h.mu.Unlock()
	if recEpoch > epoch && recPhase != "stopped" {
		return hErr(http.StatusConflict, errStaleInstruct, "a copy admitted at placement epoch %d runs here; a stop at %d does not reach it", recEpoch, epoch)
	}
	up, unknown := h.liveState(vmID)
	if unknown {
		return hErr(http.StatusConflict, errNotProvenDown, "")
	}
	if !up {
		return nil
	}
	vm := h.trackedUp(vmID)
	if vm == nil {
		return hErr(http.StatusConflict, errNotProvenDown, "a process the host's manager does not track runs it")
	}
	if vm.Epoch != bootEpoch {
		return hErr(http.StatusConflict, errStaleInstruct, "the computer runs under boot epoch %d; a stop for a restart of boot epoch %d does not reach it", vm.Epoch, bootEpoch)
	}
	marker := h.cfg.Marker()
	if marker == nil {
		marker = httpGuestMarker{}
	}
	own := VMOwnership{VMID: vmID, ComputerURL: vm.HostURL}
	wroteMarker, err := ask(marker, own)
	if err != nil {
		return err
	}
	if err := h.stopVM(vmID); err != nil {
		// It still runs: a marker left behind would let a later crash resume
		// as if it had been planned (the deploy's refresh clears it the same way).
		if wroteMarker {
			marker.clear(ctx, own)
		}
		return err
	}
	if err := h.provenDown(vmID); err != nil {
		return err
	}
	if err := h.markStopped(vmID, false, computerID, epoch); err != nil {
		return hErr(http.StatusInternalServerError, err, "the VM was stopped but the host's state cannot be saved")
	}
	return nil
}

// atRest runs fn on the image of a VM proven down.
func (h *HostController) atRest(vmID, computerID string, epoch int64, raise bool, fn func() error) error {
	release, err := h.op(vmID, computerID, epoch, raise)
	if err != nil {
		return err
	}
	defer release()
	if err := h.provenDown(vmID); err != nil {
		return hErr(http.StatusConflict, ErrImageBusy, "%v", err)
	}
	return fn()
}

func (h *HostController) Checksum(vmID, computerID string, epoch int64) (sum string, err error) {
	err = h.atRest(vmID, computerID, epoch, false, func() error {
		var e error
		sum, e = h.images.Checksum(vmID)
		if e != nil {
			return hErr(http.StatusNotFound, e, "")
		}
		return nil
	})
	return
}

func (h *HostController) ReadChunk(vmID, computerID string, epoch, off int64, n int) (data []byte, hole bool, length int, err error) {
	err = h.atRest(vmID, computerID, epoch, false, func() error {
		var e error
		data, hole, length, e = h.images.ReadChunk(vmID, off, n)
		if e != nil {
			return hErr(http.StatusNotFound, e, "")
		}
		return nil
	})
	return
}

// ReadChunkLive is ReadChunk without the proof that the VM is down: the warm
// copy reads the image of a computer that still runs. The bytes may be torn (the
// guest writes while they are read) and are only ever a head start: the copy is
// accepted only on the checksum taken after the hold. Read-only.
func (h *HostController) ReadChunkLive(vmID, computerID string, epoch, off int64, n int) (data []byte, hole bool, length int, err error) {
	release, err := h.op(vmID, computerID, epoch, false)
	if err != nil {
		return nil, false, 0, err
	}
	defer release()
	data, hole, length, e := h.images.ReadChunk(vmID, off, n)
	if e != nil {
		return nil, false, 0, hErr(http.StatusConflict, e, "")
	}
	return data, hole, length, nil
}

// BlockDigests is the digest of each 64 KiB block of a range of the image. The
// incoming file is only read with the VM proven down on this host; the live
// image too, unless live is true (the warm copy hashes a running computer's
// image, which may be torn; it is a head start only).
func (h *HostController) BlockDigests(vmID, computerID string, epoch int64, incoming bool, imageEpoch, size, off, length int64, live bool) (out []byte, err error) {
	fn := func() error {
		var e error
		out, e = h.images.BlockDigests(vmID, incoming, imageEpoch, size, off, length)
		return warmErr(e)
	}
	if !incoming && live {
		release, err := h.op(vmID, computerID, epoch, false)
		if err != nil {
			return nil, err
		}
		defer release()
		err = fn()
		return out, err
	}
	err = h.atRest(vmID, computerID, epoch, false, fn)
	return
}

// WriteBlocks rewrites blocks of a complete incoming image (HostController
// WriteChunk's proof and epoch rule).
func (h *HostController) WriteBlocks(vmID, computerID string, epoch, size int64, blocks []BlockWrite) error {
	return h.atRest(vmID, computerID, epoch, true, func() error {
		return warmErr(h.images.WriteBlocks(vmID, epoch, size, blocks))
	})
}

// warmErr maps a store's refusal to the status a site answers: a bad range is a
// 400, any other refusal a 409. Never a 404: that is how a site that does not
// know the routes answers, and the client reads it as that.
func warmErr(e error) error {
	switch {
	case e == nil:
		return nil
	case errors.Is(e, errWarmRange):
		return hErr(http.StatusBadRequest, e, "")
	}
	return hErr(http.StatusConflict, e, "")
}

func (h *HostController) Received(vmID, computerID string, epoch, size int64) (n int64, err error) {
	release, err := h.op(vmID, computerID, epoch, false)
	if err != nil {
		return 0, err
	}
	defer release()
	n, e := h.images.Received(vmID, epoch, size)
	if e != nil {
		return 0, hErr(http.StatusBadRequest, e, "")
	}
	return n, nil
}

func (h *HostController) WriteChunk(vmID, computerID string, epoch, size, off int64, data []byte, hole bool, n int64) error {
	return h.atRest(vmID, computerID, epoch, true, func() error {
		if e := h.images.WriteChunk(vmID, epoch, size, off, data, hole, n); e != nil {
			return hErr(http.StatusConflict, e, "")
		}
		return nil
	})
}

func (h *HostController) Finish(vmID, computerID string, epoch, size int64, sha string) error {
	return h.atRest(vmID, computerID, epoch, true, func() error {
		switch e := h.images.Finish(vmID, epoch, size, sha); {
		case errors.Is(e, ErrChecksumMismatch):
			return hErr(http.StatusUnprocessableEntity, e, "")
		case e != nil:
			return hErr(http.StatusConflict, e, "")
		}
		return nil
	})
}

// Restore puts the moved image back.
func (h *HostController) Restore(vmID, computerID string, epoch, moveEpoch int64) error {
	return h.atRest(vmID, computerID, epoch, false, func() error {
		if e := h.images.Restore(vmID, moveEpoch); e != nil {
			return hErr(http.StatusConflict, e, "")
		}
		return nil
	})
}

// Supersede marks the moved image as left behind by the move that completed.
func (h *HostController) Supersede(vmID, computerID string, moveEpoch int64) error {
	return h.atRest(vmID, computerID, moveEpoch, true, func() error {
		e := h.images.SupersedeMoved(vmID, moveEpoch)
		if errors.Is(e, errNoMovedImage) {
			// An image that never moved aside is marked where it is.
			if e2 := h.images.Supersede(vmID, moveEpoch); e2 != nil {
				return hErr(http.StatusBadGateway, e2, "")
			}
			return nil
		}
		if e != nil {
			return hErr(http.StatusBadGateway, e, "the moved image could not be superseded")
		}
		return nil
	})
}

// ---- start --------------------------------------------------------------------------

// bootEpochHeld: the host's manager holds a boot epoch other than the one named.
type bootEpochHeld struct{ Held int64 }

func (e *bootEpochHeld) Error() string { return fmt.Sprintf("the host holds boot epoch %d", e.Held) }

// Start boots the computer. It is the one start of a moved computer, on a site
// (boot reserves the boot epoch and calls the manager) and on home (boot resumes
// the registry's computer under the mover's permission). Beyond the caller's
// checks it needs: an epoch above any explicit stop of the computer; the image
// present, not superseded, verified for exactly this placement epoch (a restart
// of the host's own image: at or before it); an idempotent answer for a VM that
// is already up under this admission. A boot that fails leaves no record behind,
// and a record that cannot be saved stops the VM it just booted and fails.
func (h *HostController) Start(spec StartSpec, boot func() (*VMInstanceInfo, error)) error {
	c := spec.Computer
	if c.VMID == "" || spec.BootEpoch < 1 {
		return hErr(http.StatusBadRequest, nil, "the start carries no VM id or boot epoch")
	}
	if _, err := h.images.vmDir(c.VMID); err != nil {
		return hErr(http.StatusBadRequest, err, "")
	}
	// Start is the computer's start: it writes a computer record, never over a
	// service's, whatever pair it is given.
	if err := checkVMID(c.ComputerID, c.VMID); err != nil {
		return refusalErr(err)
	}
	if sc.IsServiceID(c.ComputerID) {
		return refusalErr(sc.Refuse(sc.CodeWrongKind, "the computer start is for computers only"))
	}
	g := h.gate(c.VMID)
	if err := g.beginStart(); err != nil {
		return hErr(http.StatusConflict, err, "")
	}
	defer g.endStart()
	g.serial.Lock()
	defer g.serial.Unlock()
	if err := h.bind(c.VMID, c.ComputerID); err != nil {
		return err
	}

	h.mu.Lock()
	rec := h.st.VMs[c.VMID]
	h.mu.Unlock()
	up, unknown := h.liveState(c.VMID)
	if unknown {
		return hErr(http.StatusConflict, errNotProvenDown, "")
	}
	if up {
		if rec != nil && rec.PlacementEpoch == spec.PlacementEpoch && h.trackedUp(c.VMID) != nil {
			return nil // already started for this admission
		}
		return hErr(http.StatusConflict, nil, "the computer runs here under another placement epoch (or untracked); stop it first")
	}
	if rec != nil && rec.PlacementEpoch == spec.PlacementEpoch && !spec.Restart {
		return hErr(http.StatusConflict, nil, "the computer was already started at placement epoch %d and is down; a new epoch is needed", spec.PlacementEpoch)
	}
	if err := h.checkStartable(c.VMID, c.ComputerID, spec.PlacementEpoch, !spec.Restart, true); err != nil {
		return hErr(http.StatusConflict, nil, "%v", err)
	}
	// The epoch is raised BEFORE any record is written: a refusal leaves nothing.
	if err := h.raise(c.ComputerID, spec.PlacementEpoch); err != nil {
		return err
	}
	h.mu.Lock()
	prev := h.st.VMs[c.VMID]
	h.st.VMs[c.VMID] = &siteVMRecord{ComputerID: c.ComputerID, VMID: c.VMID, Kind: sc.KindComputer, PlacementEpoch: spec.PlacementEpoch, BootEpoch: spec.BootEpoch, Phase: "starting"}
	err := h.saveLocked()
	if err != nil {
		h.restoreRecordLocked(c.VMID, prev)
	}
	h.mu.Unlock()
	if err != nil {
		return hErr(http.StatusInternalServerError, err, "the host's state cannot be saved")
	}

	info, err := boot()
	if err != nil {
		// A boot that did not happen is not a start that ran: the record goes back
		// to what it was, so the same epoch can be tried again.
		h.mu.Lock()
		var held *bootEpochHeld
		if errors.As(err, &held) {
			h.st.VMs[c.VMID] = &siteVMRecord{ComputerID: c.ComputerID, VMID: c.VMID, Kind: sc.KindComputer, BootEpoch: held.Held, Phase: "stopped"}
		} else {
			h.restoreRecordLocked(c.VMID, prev)
			// The boot epoch was reserved by the attempt and is spent: the next
			// try (an operator's resume) must use a higher one.
			if r := h.st.VMs[c.VMID]; r == nil {
				h.st.VMs[c.VMID] = &siteVMRecord{ComputerID: c.ComputerID, VMID: c.VMID, Kind: sc.KindComputer, BootEpoch: spec.BootEpoch, Phase: "stopped"}
			} else if r.BootEpoch < spec.BootEpoch {
				r.BootEpoch = spec.BootEpoch
			}
		}
		_ = h.saveLocked()
		h.mu.Unlock()
		var herr *hostError
		if errors.As(err, &herr) {
			return herr
		}
		if errors.As(err, &held) {
			return hErr(http.StatusConflict, nil, "boot epoch %d cannot be used on this host (it holds %d)", spec.BootEpoch, held.Held)
		}
		if errors.Is(err, ErrStartedNotRecorded) {
			return err // it runs; the caller says so
		}
		return hErr(http.StatusBadGateway, err, "boot")
	}
	h.mu.Lock()
	if r := h.st.VMs[c.VMID]; r != nil {
		r.Phase = "running"
		if info != nil {
			r.HostURL = info.HostURL
			r.GuestRelease = info.GuestRelease
		}
	}
	err = h.saveLocked()
	h.mu.Unlock()
	if err != nil {
		// A VM nothing on this host records cannot be found again after a restart:
		// it is stopped, and the start fails. (Saved again first: a fault that
		// passed is not a reason to stop a running computer.)
		h.mu.Lock()
		again := h.saveLocked()
		h.mu.Unlock()
		if again == nil {
			return nil
		}
		if serr := h.stopVM(c.VMID); serr != nil {
			return hErr(http.StatusInternalServerError, err, "the VM booted, its record could not be saved, and it could NOT be stopped (%v): it is unproven", serr)
		}
		return hErr(http.StatusInternalServerError, err, "the VM booted but the host's state cannot be saved; it was stopped")
	}
	log.Printf("vmctl: host %s started %s under placement epoch %d (boot epoch %d)", h.siteLabel(), c.ComputerID, spec.PlacementEpoch, spec.BootEpoch)
	return nil
}

func (h *HostController) restoreRecordLocked(vmID string, prev *siteVMRecord) {
	if prev != nil {
		h.st.VMs[vmID] = prev
	} else {
		delete(h.st.VMs, vmID)
	}
}

// Reconcile is run once when the host's vmctl starts, before it serves. It
// starts nothing and kills nothing that could be the rightful current copy
// (the one exception is a start its predecessor cut: see the case below). For each VM the host recorded as
// started that is still a live process it tries to re-adopt it; where it cannot,
// and for a live process it has no record of, the VM is left running and
// unproven: every operation on it answers 409 until a signed stop instruction
// (the only thing that kills) or a re-adoption. It returns what it found.
func (h *HostController) Reconcile() []string {
	var out []string
	host := h.host()
	live, err := host.LiveVMs()
	if err != nil {
		return []string{fmt.Sprintf("the process table cannot be read (%v): every VM stays unproven", err)}
	}
	h.mu.Lock()
	recs := make(map[string]siteVMRecord, len(h.st.VMs))
	for id, rec := range h.st.VMs {
		if rec == nil {
			out = append(out, fmt.Sprintf("VM %s has a null record: left alone, unproven", clipID(id)))
			continue
		}
		recs[id] = *rec
	}
	h.mu.Unlock()
	for vmID, pids := range live {
		rec, known := recs[vmID]
		if known {
			// A record that disagrees with itself fails closed for this VM only,
			// and a service's VM is not re-adopted by a computer's path (the
			// service station owns that).
			kind, kerr := recordKind(vmID, &rec)
			if kerr != nil {
				out = append(out, fmt.Sprintf("VM %s runs as pids %v and its record is inconsistent (%v): left alone, unproven, every operation on it refused", clipID(vmID), pids, kerr))
				continue
			}
			if kind != sc.KindComputer {
				continue // a service: reconcileServices below reads its kind from the record
			}
		}
		switch {
		case !known || rec.Phase == "stopped":
			out = append(out, fmt.Sprintf("VM %s runs as pids %v and this host has no running record of it: left alone, unproven", vmID, pids))
		case rec.HostURL == "" && rec.Phase == "starting":
			// A start this controller's predecessor did not finish (the
			// controller restarted between the record and the boot's end). Nothing
			// holds its VMM address, so it can never serve, and left running it
			// makes the site unable to say the computer is down: home's watcher
			// and the operator's restart both refuse, with no exit but a hand on
			// the host (2026-12-08). It is ended through the same path a stop
			// instruction uses (stopVM: the manager, then the reap of this VM id's
			// Firecracker processes, whose command line names the id), and the
			// record becomes stopped WITHOUT a stop floor: home did not instruct
			// this stop, so the watcher may restart the computer in place.
			if err := h.stopVM(vmID); err != nil {
				out = append(out, fmt.Sprintf("VM %s of %s runs as pids %v, its start was cut (record %s, no VMM address), and it could not be ended (%v): left alone, unproven", vmID, rec.ComputerID, pids, rec.Phase, err))
			} else if err := h.markStopped(vmID, false, rec.ComputerID, 0); err != nil {
				out = append(out, fmt.Sprintf("VM %s of %s: its cut start was ended but the record could not be saved (%v)", vmID, rec.ComputerID, err))
			} else {
				out = append(out, fmt.Sprintf("VM %s of %s: a start the last controller did not finish (pids %v, no VMM address) was ended; the computer reads down with no stop floor", vmID, rec.ComputerID, pids))
			}
		case rec.HostURL == "":
			out = append(out, fmt.Sprintf("VM %s of %s runs as pids %v and its record (%s) names no VMM address: it cannot be re-adopted; left alone, unproven", vmID, rec.ComputerID, pids, rec.Phase))
		default:
			if _, err := host.ReattachVM(vmID, rec.HostURL, rec.BootEpoch); err != nil {
				out = append(out, fmt.Sprintf("VM %s of %s runs as pids %v and could not be re-adopted (%v): left alone, unproven; a stop instruction from home ends it", vmID, rec.ComputerID, pids, err))
			} else {
				out = append(out, fmt.Sprintf("VM %s of %s re-adopted (placement epoch %d)", vmID, rec.ComputerID, rec.PlacementEpoch))
			}
		}
	}
	return append(out, h.reconcileServices()...)
}
