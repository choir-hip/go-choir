package vmctl

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Station S2b: the four service operations of a site, implementing the state
// machine of I0.14 (servicecontract.Decide, the one table the fake endpoint
// calls too) over the manager's service launch path (S3a) through the
// ServiceHost seam.
//
// What is NOT here: any computer path. A service has its own lock, its own
// liveness proof (the manager's ServiceProvenDown, never the computer's
// LiveVMs read), its own stop and its own record fields. The shared pieces are
// the state file, the epoch and floor maps (keyed by the principal, "service:
// <name>", which can never equal a computer's key), bind and recordKind.

// ServiceHost is the service half of what a site's controller needs of the VM
// manager. A SiteHost that does not implement it cannot run services: every
// service operation is then wrong_kind.
type ServiceHost interface {
	// CheckServiceRelease: the release is held, is a service image, and is built
	// for this name (release_missing, image_not_a_service, image_name_mismatch).
	// Pre-effect: it reads and writes nothing of the service.
	CheckServiceRelease(cfg VMManagerConfig) error
	// ServiceJailerReady: jailer_required unless a service can launch jailed now.
	ServiceJailerReady(vmID string) error
	// CreateServiceDataImage is the idempotent image step of a boot; an existing
	// image whose size would change is disk_shrink, a failure to create one is
	// image_create_failed (both pre-effect). BootVM never creates the image.
	CreateServiceDataImage(cfg VMManagerConfig) error
	// ServiceProvenDown is the manager's proof that the service has no process:
	// (true, nil) is down, (false, nil) alive, an error is "cannot say".
	ServiceProvenDown(name string) (bool, error)
	// RemoveServiceSecretsDisk removes the secrets disk CreateServiceDataImage
	// built, for a start that failed before the boot (W2). Idempotent.
	RemoveServiceSecretsDisk(vmID string)
}

// VMManagerService is VMManagerConfig.Service: what the manager needs of a
// service launch, and nothing of a computer's (the manager refuses any other
// field of the config for a service).
type VMManagerService struct {
	Name           string
	ImageID        string
	VCPU           int
	MemMiB         int
	DiskGiB        int
	GuestPort      int
	Reach          sc.ServiceReach
	LaunchDigest   string
	PlacementEpoch int64
	BootEpoch      int64
	// Secrets are the NAMES the site's ceiling gives the service (W2); never a value.
	Secrets []string
	// HTTPIngress is the optional S7 inbound HTTP serving port + host loopback port.
	HTTPIngress *sc.ServiceHTTPIngress
}

// siteServiceState is what a service record keeps beyond a computer's: the
// launch of the boot the record is for (its sizes are the budget ledger's
// input and its disk size is the image's), the digest, and the placement epoch
// of the last BOOT (the record's PlacementEpoch is the epoch of the last
// instruction that wrote it).
type siteServiceState struct {
	Launch    sc.ServiceLaunch `json:"launch"`
	Digest    string           `json:"launch_digest"`
	StartedAt int64            `json:"started_at_placement_epoch"`
}

// serviceLocks is the per-service-name lock: taken before liveness is read,
// held through Decide, the image, the record write, the launch and the terminal
// save. A mutating call that cannot take it is answered `starting` at once.
type serviceLocks struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
	// pending are the launches that passed admission and have not yet written
	// their record: they count in the ledger as `starting` (the reservation
	// between admission and the record). Guarded by HostController.mu.
}

func (l *serviceLocks) lockFor(name string) *sync.Mutex {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.locks == nil {
		l.locks = map[string]*sync.Mutex{}
	}
	m := l.locks[name]
	if m == nil {
		m = &sync.Mutex{}
		l.locks[name] = m
	}
	return m
}

// serviceRefusal is a typed refusal with the state machine row's wording.
func smRefusal(op string, d sc.SMDecision) error {
	why := "no row"
	if d.Row >= 0 && d.Row < len(sc.StateMachine) {
		why = sc.StateMachine[d.Row].Why
	}
	return sc.Refuse(d.Code, "%s: %s", op, why)
}

func serviceBootConfig(l sc.ServiceLaunch, placementEpoch, bootEpoch int64, secrets []string) VMManagerConfig {
	return VMManagerConfig{
		VMID: sc.ServiceVMPrefix + l.Name,
		Service: &VMManagerService{
			Name: l.Name, ImageID: l.ImageID, VCPU: l.VCPU, MemMiB: l.MemMiB, DiskGiB: l.DiskGiB, GuestPort: l.GuestPort,
			Reach: l.Reach, LaunchDigest: l.Digest(), PlacementEpoch: placementEpoch, BootEpoch: bootEpoch, Secrets: secrets,
			HTTPIngress: l.HTTPIngress.Clone(),
		},
	}
}

// ---- the preamble every service call shares --------------------------------

// serviceHostProvider lets an adapter (such as homeHost) expose ServiceHost
// only when its underlying VM manager implements the service launch path.
type serviceHostProvider interface {
	serviceHost() (ServiceHost, bool)
}

func serviceHostFor(host SiteHost) (ServiceHost, bool) {
	if host == nil {
		return nil, false
	}
	if p, ok := host.(serviceHostProvider); ok {
		return p.serviceHost()
	}
	svch, ok := host.(ServiceHost)
	return svch, ok
}

// SetServiceCeiling installs or replaces the ceiling file loader read on every
// service request (used by home's HostController in station S5b).
func (h *HostController) SetServiceCeiling(fn func() *sc.ServiceCeilingFile) {
	if fn == nil {
		h.svcCeiling.Store(nil)
		return
	}
	h.svcCeiling.Store(&fn)
}

// serviceCeiling is the site's ceiling file as of THIS request (nil declares
// nothing).
func (h *HostController) serviceCeiling() *sc.ServiceCeilingFile {
	if p := h.svcCeiling.Load(); p != nil && *p != nil {
		return (*p)()
	}
	if h.cfg.ServiceCeiling == nil {
		return nil
	}
	return h.cfg.ServiceCeiling()
}

// OwnedServiceVMIDs returns the explicit set of service VM ids owned by this
// host controller (recorded in state, bound to a service principal, or pending
// boot admission). Used by home's OwnershipRegistry.ReconcileVMProcesses skip
// set (station S5b, F2/F3).
func (h *HostController) OwnedServiceVMIDs() map[string]bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]bool)
	for vmID, rec := range h.st.VMs {
		if rec == nil {
			if HasServiceVMPrefix(vmID) {
				out[vmID] = true
			}
			continue
		}
		if rec.Kind == sc.KindService || HasServiceVMPrefix(vmID) {
			out[vmID] = true
		}
	}
	for vmID, owner := range h.st.Bound {
		if HasServiceVMPrefix(vmID) || sc.IsServiceID(owner) {
			out[vmID] = true
		}
	}
	for name := range h.svcPending {
		out[sc.ServiceVMPrefix+name] = true
	}
	return out
}

// ReconcileServices runs the service re-adoption pass (reconcileServices)
// directly. On a site, Reconcile calls it; on home (station S5b), main calls
// it at start before serving so surviving home-placed service VMs are adopted.
func (h *HostController) ReconcileServices() []string { return h.reconcileServices() }

// serviceAdmit is checks (1), (2) and (4) for the three calls that carry no
// launch, and the first of them for start: the fence, the role, the host, the
// request's own validity, the epoch's. It returns the name the id carries, the
// VM id derived from it and the host's service seam. The order is the
// contract's (ceiling.go): the fence, the body's id check, the id's own form,
// the role, the body's validity, then the epoch.
func (h *HostController) serviceAdmit(op, id string, epoch int64, bodyCheck func() error, validate func() error) (name, vmID string, svch ServiceHost, err error) {
	if err = sc.CheckOpKind(op, id); err != nil {
		return
	}
	if bodyCheck != nil {
		if err = bodyCheck(); err != nil {
			return
		}
	}
	if name, err = sc.ServiceName(id); err != nil {
		return
	}
	if vmID, err = sc.ServiceVMID(name); err != nil {
		return
	}
	if err = checkVMID(id, vmID); err != nil {
		return
	}
	if h.cfg.Role != SiteRoleSite && h.cfg.Role != SiteRoleHome {
		err = sc.Refuse(sc.CodeWrongKind, "this host role %q does not serve services", clipID(h.cfg.Role))
		return
	}
	if validate != nil {
		if err = validate(); err != nil {
			return
		}
	}
	if epoch < 1 {
		err = sc.Refuse(sc.CodeInvalidLaunch, "placement epoch %d: an instruction names an epoch of 1 or more", epoch)
		return
	}
	h.mu.Lock()
	obeyed := h.st.Epochs[id]
	h.mu.Unlock()
	if epoch < obeyed {
		err = sc.Refuse(sc.CodeStaleEpoch, "epoch %d is behind %d", epoch, obeyed)
		return
	}
	// The host's seam last: a host without it answers wrong_kind only to a
	// request that is otherwise well formed and current.
	var ok bool
	if svch, ok = serviceHostFor(h.host()); !ok {
		err = sc.Refuse(sc.CodeWrongKind, "this host has no service launch path")
	}
	return
}

// serviceTestHookAfterAdmit, when set by a test, runs between a call's admission
// and its per-service lock: the window in which another instruction can finish.
var serviceTestHookAfterAdmit func(op string)

// notBehindLocked refuses an instruction behind the obeyed epoch. The caller
// holds h.mu.
func (h *HostController) notBehindLocked(id string, epoch int64) error {
	if obeyed := h.st.Epochs[id]; epoch < obeyed {
		return sc.Refuse(sc.CodeStaleEpoch, "epoch %d is behind %d", epoch, obeyed)
	}
	return nil
}

// serviceRecordForWrite is the read every mutating call makes right after it
// takes the service's lock: the epoch is judged AGAIN, under h.mu, because the
// admission's check was made before the lock and an instruction at a higher
// epoch may have finished in between (every writer of a service's state holds
// this lock, so from here the answer cannot change); then the record.
func (h *HostController) serviceRecordForWrite(id, vmID, name string, epoch int64) (*siteVMRecord, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.notBehindLocked(id, epoch); err != nil {
		return nil, err
	}
	rec, err := h.serviceRecordLocked(id, vmID, name)
	if err != nil {
		return nil, err
	}
	// First binder wins (bind's rule), checked here and written WITH the
	// instruction's own record, so a refusal persists nothing.
	if owner, bound := h.st.Bound[vmID]; bound && owner != id {
		return nil, hErr(http.StatusForbidden, nil, "the VM id belongs to another principal on this host")
	}
	return rec, nil
}

// bindLocked records the first binder of a VM id; called inside the mutation
// that applies the instruction. The caller holds h.mu.
func (h *HostController) bindLocked(vmID, id string) {
	if _, bound := h.st.Bound[vmID]; !bound {
		h.st.Bound[vmID] = id
	}
}

// noteNilRecordLocked logs a null record of the state file, once per id. The
// caller holds h.mu.
func (h *HostController) noteNilRecordLocked(id string) {
	if h.nilLogged == nil {
		h.nilLogged = map[string]bool{}
	}
	if !h.nilLogged[id] {
		h.nilLogged[id] = true
		log.Printf("vmctl: host %s: the state file holds a null record for VM %q: skipped in every scan, refused where targeted", h.siteLabel(), clipID(id))
	}
}

// serviceRecordLocked is the record of a service VM, nil when there is none,
// or a wrong_kind refusal when it is inconsistent (it fails closed for this VM
// only, I0.7.7). The caller holds h.mu.
func (h *HostController) serviceRecordLocked(id, vmID, name string) (*siteVMRecord, error) {
	rec, present := h.st.VMs[vmID]
	if rec == nil && present {
		// A null record at the targeted id is not absence: it fails closed and is
		// never overwritten by a start.
		h.noteNilRecordLocked(vmID)
		return nil, sc.Refuse(sc.CodeWrongKind, "the record of this VM is null: it fails closed")
	}
	if rec == nil {
		return nil, nil
	}
	if why := serviceRecordProblem(id, vmID, name, rec); why != "" {
		log.Printf("vmctl: host %s: the record of VM %q: %s", h.siteLabel(), clipID(vmID), why)
		return nil, sc.Refuse(sc.CodeWrongKind, "the record of this VM is inconsistent: it fails closed")
	}
	return rec, nil
}

// serviceRecordProblem is the one test of whether a record is a consistent
// service record of service `name` (principal id, VM id vmID): "" when it is,
// else why not. serviceRecordLocked and ServiceTraces both call it, so the
// writer and the home-role start guard cannot disagree about it.
func serviceRecordProblem(id, vmID, name string, rec *siteVMRecord) string {
	kind, err := recordKind(vmID, rec)
	switch {
	case err != nil:
		return fmt.Sprintf("inconsistent (%v)", err)
	case kind != sc.KindService:
		return fmt.Sprintf("a %s, not a service", kind)
	case rec.ComputerID != id || rec.Service == nil || rec.Service.Launch.Name != name || rec.Service.Digest != rec.Service.Launch.Digest():
		return "it does not describe its launch"
	case rec.Phase != sc.PhaseStarting && rec.Phase != sc.PhaseRunning && rec.Phase != sc.PhaseStopped:
		return fmt.Sprintf("it has phase %q", clipID(rec.Phase))
	}
	return ""
}

// serviceLive reads the liveness of a service: the manager tracks it as up and
// its process is not proven down (up); a process the manager does not track
// (untracked); proven down (down); or the proof cannot be made (unknown). It
// is the manager's proof, never the computer's process-table read.
func (h *HostController) serviceLive(svch ServiceHost, name string) string {
	vmID := sc.ServiceVMPrefix + name
	down, err := svch.ServiceProvenDown(name)
	if err != nil {
		return sc.LiveUnknown
	}
	if down {
		return sc.LiveDown
	}
	if h.trackedUp(vmID) != nil {
		return sc.LiveUp
	}
	return sc.LiveUntracked
}

// serviceLiveOthers reads the liveness of every `running` service record but
// except: the ledger counts a running record's memory only while its process
// is not proven down.
func (h *HostController) serviceLiveOthers(svch ServiceHost, except string) map[string]string {
	h.mu.Lock()
	var names []string
	for id, rec := range h.st.VMs {
		if rec == nil {
			h.noteNilRecordLocked(id)
			continue
		}
		if rec.Kind == sc.KindService && rec.Service != nil && rec.Phase == sc.PhaseRunning && rec.Service.Launch.Name != except {
			names = append(names, rec.Service.Launch.Name)
		}
	}
	h.mu.Unlock()
	live := map[string]string{}
	for _, n := range names {
		live[n] = h.serviceLive(svch, n)
	}
	return live
}

// serviceEntriesLocked is the budget ledger's input: every service record but
// except, with the liveness read for the running ones (a record not in live is
// taken as up: resident, the conservative reading), and each pending launch as
// a `starting` entry in place of its record. The caller holds h.mu.
func (h *HostController) serviceEntriesLocked(except string, live map[string]string) []sc.BudgetEntry {
	byName := map[string]sc.BudgetEntry{}
	for id, rec := range h.st.VMs {
		if rec == nil {
			h.noteNilRecordLocked(id)
			continue
		}
		if rec.Kind != sc.KindService || rec.Service == nil {
			continue
		}
		n := rec.Service.Launch.Name
		if n == except {
			continue
		}
		l := live[n]
		if l == "" {
			l = sc.LiveUp
		}
		byName[n] = sc.BudgetEntry{Launch: rec.Service.Launch, Phase: rec.Phase, Live: l}
	}
	for n, l := range h.svcPending {
		if n != except {
			byName[n] = sc.BudgetEntry{Launch: l, Phase: sc.PhaseStarting, Live: sc.LiveDown}
		}
	}
	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]sc.BudgetEntry, 0, len(names))
	for _, n := range names {
		out = append(out, byName[n])
	}
	return out
}

// freeDiskGiB is the free space of the filesystem that holds the service's data
// image: its own state directory when it exists, else the state directory.
func (h *HostController) freeDiskGiB(vmID string) int {
	if h.cfg.FreeDisk == nil {
		return -1
	}
	path := filepath.Join(h.cfg.StateDir, vmID)
	if _, err := os.Stat(path); err != nil {
		path = h.cfg.StateDir
	}
	free, err := h.cfg.FreeDisk(path)
	if err != nil {
		return -1
	}
	return int(free >> 30)
}

func (h *HostController) memAvailableMiB() int {
	if h.cfg.FreeMemMiB == nil {
		return -1
	}
	mem, err := h.cfg.FreeMemMiB()
	if err != nil {
		return -1
	}
	return mem
}

// svcMutateLocked applies mut to the state and saves it; a save that fails puts
// back what mut touched (the epoch, the floor and the record of the id) and
// returns the error. The caller holds h.mu. mut replaces records, it does not
// edit them in place.
func (h *HostController) svcMutateLocked(id, vmID string, mut func()) error {
	prevEpoch, hadEpoch := h.st.Epochs[id]
	prevFloor, hadFloor := h.st.StopFloor[id]
	prevRec, hadRec := h.st.VMs[vmID]
	prevBound, hadBound := h.st.Bound[vmID]
	mut()
	err := h.saveLocked()
	if err == nil {
		return nil
	}
	if hadEpoch {
		h.st.Epochs[id] = prevEpoch
	} else {
		delete(h.st.Epochs, id)
	}
	if hadFloor {
		h.st.StopFloor[id] = prevFloor
	} else {
		delete(h.st.StopFloor, id)
	}
	if hadRec {
		h.st.VMs[vmID] = prevRec
	} else {
		delete(h.st.VMs, vmID)
	}
	if hadBound {
		h.st.Bound[vmID] = prevBound
	} else {
		delete(h.st.Bound, vmID)
	}
	return err
}

func (h *HostController) raiseLocked(id string, epoch int64) {
	if epoch > h.st.Epochs[id] {
		h.st.Epochs[id] = epoch
	}
}

func stateSaveErr(err error, what string) error {
	return hErr(http.StatusInternalServerError, err, "the host's state cannot be saved (%s)", what)
}

// stopServiceVM stops the service's VM and returns nil only when the manager's
// proof says it is down: a tracked VM is stopped through the manager, a process
// still there afterwards (or one the manager never tracked, a survivor of a
// restart) is reaped, and the proof is read again. Anything else is
// not_proven_down. No marker is asked of the guest: a service has none.
func (h *HostController) stopServiceVM(svch ServiceHost, name string) error {
	host := h.host()
	vmID := sc.ServiceVMPrefix + name
	if host.GetVM(vmID) != nil {
		if err := host.StopVM(vmID); err != nil {
			return sc.Refuse(sc.CodeNotProvenDown, "stop: %v", err)
		}
	}
	down, err := svch.ServiceProvenDown(name)
	if err != nil {
		return sc.Refuse(sc.CodeNotProvenDown, "%v", err)
	}
	if !down {
		if err := host.ReapVM(vmID); err != nil {
			return sc.Refuse(sc.CodeNotProvenDown, "reap: %v", err)
		}
		if down, err = svch.ServiceProvenDown(name); err != nil {
			return sc.Refuse(sc.CodeNotProvenDown, "%v", err)
		} else if !down {
			return sc.Refuse(sc.CodeNotProvenDown, "the service is still alive after the stop")
		}
	}
	return nil
}

// serviceLockFor returns the service's lock and whether this call holds it.
func (h *HostController) tryServiceLock(name string) (unlock func(), ok bool) {
	m := h.svcLocks.lockFor(name)
	if !m.TryLock() {
		return func() {}, false
	}
	return m.Unlock, true
}

// ---- service_start ---------------------------------------------------------

// StartService is service_start: the checks in the contract's order, the state
// machine of I0.14, the budget, then (admission, the idempotent image, the
// record `starting`, the launch) of a boot. in carries the id and THE placement
// epoch.
func (h *HostController) StartService(spec sc.ServiceStartSpec, in SiteInstruction) error {
	id, epoch := in.ComputerID, in.PlacementEpoch
	l := spec.Launch
	name, vmID, svch, err := h.serviceAdmit("service_start", id, epoch,
		func() error { return spec.CheckInstruction(id) }, spec.Validate)
	if err != nil {
		return err
	}
	ceil := h.serviceCeiling()
	c, err := ceil.Declared(name)
	if err != nil {
		return err
	}
	if err := c.CheckImage(l); err != nil {
		return err
	}
	bootCfg := serviceBootConfig(l, epoch, spec.BootEpoch, c.Secrets)
	if err := svch.CheckServiceRelease(bootCfg); err != nil {
		return typedOr(err, sc.CodeReleaseMissing)
	}
	if err := c.CheckSizes(l); err != nil {
		return err
	}
	if err := svch.ServiceJailerReady(vmID); err != nil {
		return typedOr(err, sc.CodeJailerRequired)
	}

	if serviceTestHookAfterAdmit != nil {
		serviceTestHookAfterAdmit("service_start")
	}
	unlock, locked := h.tryServiceLock(name)
	defer unlock()
	if !locked {
		return smRefusal("service_start", sc.Decide(sc.SMStart, sc.SMInput{InFlight: true}))
	}
	rec, err := h.serviceRecordForWrite(id, vmID, name, epoch)
	if err != nil {
		return err
	}
	live := h.serviceLive(svch, name)
	liveOthers := h.serviceLiveOthers(svch, name)

	// The decision, the disk rule, the budget read and the reservation are one
	// critical section; the deferred unlock keeps a panic of a reader (statfs,
	// /proc) from leaving the lock held.
	done, err := func() (bool, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		// The record cannot have changed: this call holds the service's lock, and
		// no other path writes a service record.
		in2 := sc.SMInput{Phase: sc.PhaseNone, Live: live, FloorAtOrAbove: h.st.StopFloor[id] >= epoch, Restart: spec.Restart, BootHigher: true}
		if rec != nil {
			in2.Phase = rec.Phase
			in2.BootHigher = spec.BootEpoch > rec.BootEpoch
			in2.NewerEpoch = epoch > rec.PlacementEpoch
			in2.ReplacesMatches = spec.ReplacesBootEpoch == rec.BootEpoch
			in2.SameBoot = spec.BootEpoch == rec.BootEpoch
			in2.SameDigest = l.Digest() == rec.Service.Digest
		}
		d := sc.Decide(sc.SMStart, in2)
		if d.Code != "" {
			return false, smRefusal("service_start", d)
		}
		switch d.Effect {
		case sc.EffNone:
			// Reachable only at the record's own placement epoch, where the obeyed
			// epoch already is E (statemachine.go, the record rules): nothing to
			// raise. If that invariant were ever broken the epoch is still raised,
			// the conservative reading.
			return true, h.raiseOnNoEffectLocked(id, vmID, epoch)
		case sc.EffBootFirst, sc.EffBoot:
		default:
			return false, sc.Refuse(sc.CodeNotProvenDown, "service_start: no boot effect is defined for this row")
		}
		// A boot. (11) the data image's size is the launch's; then the budget,
		// read and reserved under this one lock.
		if rec != nil && rec.Service.Launch.DiskGiB != l.DiskGiB {
			return false, sc.Refuse(sc.CodeDiskShrink, "the data image is %d GiB; slice 1 neither shrinks nor grows it", rec.Service.Launch.DiskGiB)
		}
		var budget sc.ServiceBudget
		if ceil != nil {
			budget = ceil.Budget
		}
		if err := budget.Admit(h.serviceEntriesLocked(name, liveOthers), l, h.freeDiskGiB(vmID), h.memAvailableMiB(), rec == nil); err != nil {
			return false, err
		}
		if h.svcPending == nil {
			h.svcPending = map[string]sc.ServiceLaunch{}
		}
		h.svcPending[name] = l // the reservation, until the record is written or the attempt fails
		return false, nil
	}()
	if err != nil || done {
		return err
	}
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		h.mu.Lock()
		delete(h.svcPending, name)
		h.mu.Unlock()
	}
	defer release()

	// The image first: a failure here is a pre-effect refusal, no record, no
	// epoch raised, nothing charged, and nothing bound (a failed image step leaves
	// no first-binder behind).
	if err := svch.CreateServiceDataImage(bootCfg); err != nil {
		return typedOr(err, sc.CodeImageCreateFailed)
	}
	// The record `starting` is the reservation from here: written, saved and
	// the epoch raised in one step; the pending entry is dropped with it.
	starting := &siteVMRecord{ComputerID: id, VMID: vmID, Kind: sc.KindService, PlacementEpoch: epoch, BootEpoch: spec.BootEpoch, Phase: sc.PhaseStarting,
		Service: &siteServiceState{Launch: l, Digest: l.Digest(), StartedAt: epoch}}
	err = func() error {
		h.mu.Lock()
		defer h.mu.Unlock()
		defer delete(h.svcPending, name)
		if err := h.notBehindLocked(id, epoch); err != nil {
			return err // never a record below the obeyed epoch
		}
		return h.svcMutateLocked(id, vmID, func() {
			h.bindLocked(vmID, id)
			h.raiseLocked(id, epoch)
			h.st.VMs[vmID] = starting
		})
	}()
	released = true
	if err != nil {
		svch.RemoveServiceSecretsDisk(vmID) // no boot follows: no disk outlives the attempt (W2)
	}
	if sc.CodeOf(err) == sc.CodeStaleEpoch {
		return err
	}
	if err != nil {
		return stateSaveErr(err, "the record of the boot")
	}

	// The launch. Every failure from here is boot_failed, the one applied
	// failure: the record is kept, stopped, no floor, the reservation released.
	info, berr := h.bootService(bootCfg)
	if berr != nil {
		// A manager error is not proof that nothing runs (its own failure paths
		// kill the process best-effort): the record becomes `stopped` only after
		// the process is proven down.
		return h.settleFailedBoot(svch, id, vmID, name, starting, fmt.Sprintf("the boot failed after the instruction was applied; the reservation is released: %v", berr))
	}
	hostURL := ""
	if info != nil {
		hostURL = info.HostURL
	}
	if serr := h.finishService(id, vmID, starting, sc.PhaseRunning, hostURL); serr != nil {
		// A VM nothing records cannot be found again after a restart: the save is
		// tried once more, and if it still fails the VM is stopped and the boot fails.
		if serr = h.finishService(id, vmID, starting, sc.PhaseRunning, hostURL); serr != nil {
			return h.settleFailedBoot(svch, id, vmID, name, starting, fmt.Sprintf("the VM booted but the host's state cannot be saved (%v); it was stopped", serr))
		}
	}
	log.Printf("vmctl: host %s started service %s under placement epoch %d (boot epoch %d, image %s)", h.siteLabel(), clipID(name), epoch, spec.BootEpoch, l.ImageID)
	return nil
}

// bootService calls the manager. A panic of the host is a failed boot, never a
// held lock.
func (h *HostController) bootService(cfg VMManagerConfig) (info *VMInstanceInfo, err error) {
	defer func() {
		if r := recover(); r != nil {
			info, err = nil, fmt.Errorf("the host's boot panicked: %v", r)
		}
	}()
	return h.host().BootVM(cfg)
}

// settleFailedBoot ends a boot that cannot stand (the manager failed, or the
// record of a running VM cannot be saved): the process is stopped and PROVEN
// down, and only then is the record written `stopped` (the applied
// boot_failed). If the proof cannot be made the record is left exactly as it is
// (`starting`, unproven; never `stopped` while a process may run) and the answer
// is `starting`, the row of I0.14 for an unproven record: home recovers by
// service_restart, which stops whatever the record names.
func (h *HostController) settleFailedBoot(svch ServiceHost, id, vmID, name string, starting *siteVMRecord, cause string) error {
	if err := h.stopServiceVM(svch, name); err != nil {
		log.Printf("vmctl: host %s: service %s failed to boot and cannot be proven down (%v): its record stays starting", h.siteLabel(), clipID(name), err)
		return sc.Refuse(sc.CodeStarting, "%s; the process could NOT be proven down (%v): the record stays starting, unproven", cause, err)
	}
	svch.RemoveServiceSecretsDisk(vmID) // proven down: no disk of a failed boot outlives it (W2)
	h.finishService(id, vmID, starting, sc.PhaseStopped, "")
	return sc.Refuse(sc.CodeBootFailed, "%s", cause)
}

// raiseOnNoEffectLocked: see StartService's EffNone branch. The caller holds h.mu.
func (h *HostController) raiseOnNoEffectLocked(id, vmID string, epoch int64) error {
	if epoch <= h.st.Epochs[id] {
		return nil
	}
	if err := h.svcMutateLocked(id, vmID, func() { h.raiseLocked(id, epoch) }); err != nil {
		return stateSaveErr(err, "the obeyed epoch")
	}
	return nil
}

// finishService is the terminal save of a boot: the record the boot wrote
// becomes phase (running with the VMM's address, or stopped with none). `stopped`
// is written only by settleFailedBoot, after the process is proven down, so the
// in-memory record may say it even when the save fails (the truth; the next save
// carries it). A `running` record whose save fails is put back (the boot's
// `starting` record stands) and the error returned.
func (h *HostController) finishService(id, vmID string, was *siteVMRecord, phase, hostURL string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	next := *was
	next.Phase, next.HostURL = phase, hostURL
	err := h.svcMutateLocked(id, vmID, func() { h.st.VMs[vmID] = &next })
	if err != nil && phase == sc.PhaseStopped {
		h.st.VMs[vmID] = &next
		log.Printf("vmctl: host %s: the stopped record of %s could not be saved: %v", h.siteLabel(), clipID(vmID), err)
		return nil
	}
	return err
}

// typedOr returns err if it is a typed refusal, else a refusal of the given
// code carrying its text: a seam's untyped error is never a generic 500.
func typedOr(err error, code string) error {
	var r *sc.Refusal
	if errors.As(err, &r) {
		return r
	}
	return sc.Refuse(code, "%v", err)
}

// ---- service_stop and service_restart --------------------------------------

// StopService is service_stop: the stop floor. name is the NAME the body
// carries; the instruction carries the id and the epoch.
func (h *HostController) StopService(name string, in SiteInstruction) error {
	id, epoch := in.ComputerID, in.PlacementEpoch
	name, vmID, svch, err := h.serviceAdmit("service_stop", id, epoch,
		func() error { return (sc.ServiceStopRequest{Name: name}).CheckInstruction(id) },
		(sc.ServiceStopRequest{Name: name}).Validate)
	if err != nil {
		return err
	}
	if serviceTestHookAfterAdmit != nil {
		serviceTestHookAfterAdmit("service_stop")
	}
	unlock, locked := h.tryServiceLock(name)
	defer unlock()
	if !locked {
		return smRefusal("service_stop", sc.Decide(sc.SMStop, sc.SMInput{InFlight: true}))
	}
	rec, err := h.serviceRecordForWrite(id, vmID, name, epoch)
	if err != nil {
		return err
	}
	live := h.serviceLive(svch, name)
	h.mu.Lock()
	phase := sc.PhaseNone
	if rec != nil {
		phase = rec.Phase
	}
	d := sc.Decide(sc.SMStop, sc.SMInput{Phase: phase, Live: live, FloorAtOrAbove: h.st.StopFloor[id] >= epoch})
	h.mu.Unlock()
	if d.Code != "" {
		return smRefusal("service_stop", d)
	}
	if d.Effect == sc.EffNone {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.raiseOnNoEffectLocked(id, vmID, epoch)
	}
	if d.Effect == sc.EffStopFloor {
		if err := h.stopServiceVM(svch, name); err != nil {
			return err
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.notBehindLocked(id, epoch); err != nil {
		return err
	}
	if err := h.svcMutateLocked(id, vmID, func() {
		h.bindLocked(vmID, id)
		if rec != nil && d.Effect != sc.EffFloorOnly {
			next := *rec
			next.Phase, next.PlacementEpoch, next.HostURL = sc.PhaseStopped, epoch, ""
			h.st.VMs[vmID] = &next
		}
		if epoch > h.st.StopFloor[id] {
			h.st.StopFloor[id] = epoch
		}
		h.raiseLocked(id, epoch)
	}); err != nil {
		return stateSaveErr(err, "the stop floor")
	}
	return nil
}

// RestartService is service_restart: a planned stop of the one boot named that
// leaves no floor.
func (h *HostController) RestartService(name string, bootEpoch int64, in SiteInstruction) error {
	id, epoch := in.ComputerID, in.PlacementEpoch
	name, vmID, svch, err := h.serviceAdmit("service_restart", id, epoch,
		func() error { return (sc.ServiceRestartRequest{Name: name, BootEpoch: bootEpoch}).CheckInstruction(id) },
		func() error { return (sc.ServiceRestartRequest{Name: name, BootEpoch: bootEpoch}).Validate() })
	if err != nil {
		return err
	}
	if serviceTestHookAfterAdmit != nil {
		serviceTestHookAfterAdmit("service_restart")
	}
	unlock, locked := h.tryServiceLock(name)
	defer unlock()
	if !locked {
		return smRefusal("service_restart", sc.Decide(sc.SMRestart, sc.SMInput{InFlight: true}))
	}
	rec, err := h.serviceRecordForWrite(id, vmID, name, epoch)
	if err != nil {
		return err
	}
	live := h.serviceLive(svch, name)
	h.mu.Lock()
	in2 := sc.SMInput{Phase: sc.PhaseNone, Live: live, FloorAtOrAbove: h.st.StopFloor[id] >= epoch}
	if rec != nil {
		in2.Phase = rec.Phase
		in2.BootMatches = bootEpoch == rec.BootEpoch
	}
	d := sc.Decide(sc.SMRestart, in2)
	h.mu.Unlock()
	if d.Code != "" {
		return smRefusal("service_restart", d)
	}
	switch d.Effect {
	case sc.EffNone:
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.raiseOnNoEffectLocked(id, vmID, epoch)
	case sc.EffStopNoFloor, sc.EffRecordEpoch:
	default:
		return sc.Refuse(sc.CodeNotProvenDown, "service_restart: no effect is defined for this row")
	}
	if d.Effect == sc.EffStopNoFloor {
		// `stopped` is written only after this proof.
		if err := h.stopServiceVM(svch, name); err != nil {
			return err
		}
	}
	// EffRecordEpoch writes `stopped` with no stop of its own: the process must
	// have been read proven down.
	if d.Effect == sc.EffRecordEpoch && live != sc.LiveDown {
		return sc.Refuse(sc.CodeNotProvenDown, "service_restart: the record is not written stopped over a process not proven down")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.notBehindLocked(id, epoch); err != nil {
		return err
	}
	if err := h.svcMutateLocked(id, vmID, func() {
		h.bindLocked(vmID, id)
		if rec != nil {
			next := *rec
			next.Phase, next.PlacementEpoch, next.HostURL = sc.PhaseStopped, epoch, "" // no floor, no marker
			h.st.VMs[vmID] = &next
		}
		h.raiseLocked(id, epoch)
	}); err != nil {
		return stateSaveErr(err, "the restart's record")
	}
	return nil
}

// ---- service_status ---------------------------------------------------------

// StatusService is service_status: read-only. It never binds a VM id, takes no
// service lock and writes nothing; it answers in every state, with Phase naming
// the record's and the identity of the boot (RunningImage, LaunchDigest,
// BootEpoch) when it runs. A site that cannot start a service can still say
// what it sees: no ceiling file is needed.
func (h *HostController) StatusService(name string, in SiteInstruction) (ServiceStatus, error) {
	id, epoch := in.ComputerID, in.PlacementEpoch
	name, vmID, svch, err := h.serviceAdmit("service_status", id, epoch,
		func() error { return (sc.ServiceStopRequest{Name: name}).CheckInstruction(id) },
		(sc.ServiceStopRequest{Name: name}).Validate)
	if err != nil {
		return ServiceStatus{}, err
	}
	h.mu.Lock()
	rec, err := h.serviceRecordLocked(id, vmID, name)
	h.mu.Unlock()
	if err != nil {
		return ServiceStatus{}, err
	}
	live := h.serviceLive(svch, name)
	liveOthers := h.serviceLiveOthers(svch, "")
	ceil := h.serviceCeiling()
	h.mu.Lock()
	defer h.mu.Unlock()
	st := ServiceStatus{Phase: sc.PhaseNone}
	st.Site, st.Kind, st.ObeyedEpoch, st.StoppedAt = h.siteLabel(), sc.KindService, h.st.Epochs[id], h.st.StopFloor[id]
	st.Unknown, st.Live = live == sc.LiveUnknown, live
	if ceil != nil {
		st.CeilingImage = ceil.Services[name].Image
		st.Budget.MemMiBTotal, st.Budget.DiskGiBTotal = ceil.Budget.MemMiB, ceil.Budget.DiskGiB
	}
	st.Budget.MemMiBUsed, st.Budget.DiskGiBUsed = sc.Ledger(h.serviceEntriesLocked("", liveOthers))
	if rec != nil {
		st.Phase, st.BootEpoch, st.StartedAtMove = rec.Phase, rec.BootEpoch, rec.Service.StartedAt
		if rec.Phase == sc.PhaseRunning && live == sc.LiveUp {
			st.Running, st.Healthy = true, true
			st.RunningImage, st.LaunchDigest = rec.Service.Launch.ImageID, rec.Service.Digest
		}
	}
	return st, nil
}

// ---- reconcile ---------------------------------------------------------------

// reconcileServices is the service half of Reconcile, run once when the host's
// vmctl starts. It starts nothing and KILLS NOTHING. A consistent service
// record whose service runs is re-adopted, reading the kind from the record; a
// process it cannot adopt, an unproven `starting` record and a process no
// record names are left running and unproven: every operation on them answers
// not_proven_down or starting until a signed stop or restart instruction (the
// only thing that kills) arrives. A record whose process is gone is left as it
// is: a crash for the supervisor.
func (h *HostController) reconcileServices() []string {
	if h.cfg.Role != SiteRoleSite && h.cfg.Role != SiteRoleHome {
		return nil
	}
	h.mu.Lock()
	recs := map[string]siteVMRecord{}
	var out []string
	for vmID, rec := range h.st.VMs {
		if rec == nil {
			if HasServiceVMPrefix(vmID) {
				out = append(out, fmt.Sprintf("service VM %s has a null record: left alone, unproven, every operation on it refused", clipID(vmID)))
				log.Printf("vmctl: host %s: the record of VM %q is null", h.siteLabel(), clipID(vmID))
			}
			continue
		}
		if rec.Kind == sc.KindService || HasServiceVMPrefix(vmID) {
			recs[vmID] = *rec
		}
	}
	h.mu.Unlock()
	ids := make([]string, 0, len(recs))
	for id := range recs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	host := h.host()
	svch, _ := serviceHostFor(host)
	for _, vmID := range ids {
		rec := recs[vmID]
		if rec.Service == nil || rec.Service.Launch.Name == "" ||
			serviceRecordProblem(sc.ServiceIDPrefix+rec.Service.Launch.Name, vmID, rec.Service.Launch.Name, &rec) != "" {
			out = append(out, fmt.Sprintf("service VM %s has a record that does not describe a service launch: left alone, unproven, every operation on it refused", clipID(vmID)))
			continue
		}
		name := rec.Service.Launch.Name
		if svch == nil {
			if rec.Phase == sc.PhaseStopped {
				continue
			}
			out = append(out, fmt.Sprintf("service %s has a record and this host has no service launch path: left alone, unproven", clipID(name)))
			continue
		}
		down, err := svch.ServiceProvenDown(name)
		switch {
		case err != nil:
			out = append(out, fmt.Sprintf("service %s cannot be proven down or up (%v): left alone, unproven", clipID(name), err))
		case down:
			// Nothing runs: a crash, or a stopped record. Nothing to adopt, nothing to kill.
		case h.trackedUp(vmID) != nil:
			// Already tracked by this manager: nothing to adopt.
		case rec.Phase != sc.PhaseRunning || rec.HostURL == "":
			out = append(out, fmt.Sprintf("service %s runs and its record (%s) cannot be re-adopted: left alone, unproven; a signed stop or restart ends it", clipID(name), clipID(rec.Phase)))
		default:
			if _, err := host.ReattachVM(vmID, rec.HostURL, rec.BootEpoch); err != nil {
				out = append(out, fmt.Sprintf("service %s runs and could not be re-adopted (%v): left alone, unproven; a signed stop or restart ends it", clipID(name), err))
			} else {
				out = append(out, fmt.Sprintf("service %s re-adopted (placement epoch %d, boot epoch %d)", clipID(name), rec.PlacementEpoch, rec.BootEpoch))
			}
		}
	}
	return out
}
