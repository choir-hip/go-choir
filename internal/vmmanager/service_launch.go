package vmmanager

// Station S3a of docs/design/service-vm-build-plan-2026-12-06.md: the VM
// manager's service launch path (I0.8).
//
// A service is a VM the platform runs for itself: no tenant credential, no
// computer identity, no gateway, no host service URL, no persistent checkout.
// Its launch is built here from scratch and never from the computer path, so
// that nothing added to the computer's launch can reach a service by being
// added there (F4). The decision "is this a service" is made at three places
// only, each marked KIND BRANCH:
//
//	bootVM                     VMConfig.Service != nil, or a service VM id
//	ReattachVMWithConfig       vmIsService (VM id OR launch record kind)
//	tapPolicyFor               the tap decision every firewall path reads
//
// Hibernate and resume refuse a service through the same vmIsService.
//
// THE TAP POLICY. A service's tap policy is decided by its launch record, read
// back from disk (serviceRecordFor), never by the config in memory and never by
// inference: a service with a missing, unreadable or invalid record has no tap
// rule at all and is never given a computer's (build plan I0.8). In S3a the
// policy is default-nothing and applyServiceTapPolicy installs nothing; S3b
// plugs the per-tap chain in at that one function.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

const (
	// DefaultServiceReleasesDir holds the service image directories, one per
	// 32-character release id, beside (never inside) the computer releases.
	DefaultServiceReleasesDir = "/var/lib/go-choir/service-releases"

	// serviceOOMScoreAdj is a service VM's OOM priority (I0.7.8): above a
	// computer's 500, so under memory pressure a service is reclaimed before
	// a computer.
	serviceOOMScoreAdj = 900

	serviceImageFile = "service.json"
)

func (m *Manager) serviceReleasesDir() string {
	if d := strings.TrimSpace(m.cfg.ServiceReleasesDir); d != "" {
		return d
	}
	return DefaultServiceReleasesDir
}

// --- the kind decision -------------------------------------------------------

// vmIsService reports whether a VM is a service by either witness: its state
// directory name begins "service-" or its launch record says so. The record is
// read raw (any epoch); an unreadable record has no kind, so only the name
// speaks for it.
func (m *Manager) vmIsService(vmID string) bool {
	rec, _ := m.readLaunchRecordRaw(vmID)
	return VMIsService(vmID, rec.Kind)
}

// refuseServiceVM is the refusal of an operation a service never takes
// (hibernate, snapshot resume).
func (m *Manager) refuseServiceVM(vmID, op string) error {
	if m.vmIsService(vmID) {
		return sc.Refuse(sc.CodeWrongKind, "%s is a service VM: it is never %s", vmID, op)
	}
	return nil
}

type tapPolicy int

const (
	// tapPolicyComputer is today's: the per-tap egress ACCEPT, anti-spoof and
	// host-service rules (hostfirewall.go).
	tapPolicyComputer tapPolicy = iota
	// tapPolicyServiceNothing is a service's, and the only thing a service
	// with a missing or invalid record gets: no computer rule, no egress.
	tapPolicyServiceNothing
)

func (p tapPolicy) String() string {
	if p == tapPolicyServiceNothing {
		return "service-nothing"
	}
	return "computer"
}

// tapPolicyFor is the ONE decision every path that installs, rebuilds or
// re-asserts a tap's rules reads (launch, reattach, vmctl start). KIND BRANCH.
// Whatever says service (the name or the record's kind) is a service, valid
// record or not: the most restrictive reading wins.
func (m *Manager) tapPolicyFor(vmID string) tapPolicy {
	if m.vmIsService(vmID) {
		return tapPolicyServiceNothing
	}
	return tapPolicyComputer
}

// --- the launch record -----------------------------------------------------------

// readLaunchRecordRaw reads <state>/<vm>/guest-release.json at any epoch. An
// error is a missing or unparseable record; the zero record then names no kind.
func (m *Manager) readLaunchRecordRaw(vmID string) (launchRecord, error) {
	data, err := os.ReadFile(m.launchRecordPath(vmID))
	if err != nil {
		return launchRecord{}, err
	}
	var rec launchRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return launchRecord{}, err
	}
	return rec, nil
}

// serviceRecordFor is the service launch record of vmID, valid or not at all.
// It is valid only if the record is of kind service, validates against its
// directory name, and its epoch is the boot epoch it carries. Anything else is
// MISSING for every decision that follows.
func (m *Manager) serviceRecordFor(vmID string) (ServiceLaunchRecord, bool) {
	rec, err := m.readLaunchRecordRaw(vmID)
	if err != nil || rec.Kind != RecordKindService || rec.Service == nil {
		return ServiceLaunchRecord{}, false
	}
	if rec.Service.Validate(vmID) != nil || rec.Epoch != rec.Service.BootEpoch {
		return ServiceLaunchRecord{}, false
	}
	return *rec.Service, true
}

// writeServiceLaunchRecord writes the record durably (the same write the
// computer's record takes: temp file, fsync, rename, directory fsync). It
// carries no release, no image link and no tool disks: those are a computer's.
func (m *Manager) writeServiceLaunchRecord(svc ServiceConfig) error {
	rec := svc.Record()
	return m.storeLaunchRecord(vmIDOfService(svc), launchRecord{
		Epoch:      svc.BootEpoch,
		LaunchedAt: time.Now().UTC(),
		Kind:       RecordKindService,
		Service:    &rec,
	})
}

func vmIDOfService(svc ServiceConfig) string { return sc.ServiceVMPrefix + svc.Name }

// --- validation -------------------------------------------------------------------

// checkServiceVMConfig is the launch validation of a VMConfig that is, or
// names, a service. It touches nothing on disk. A service config carries the
// VM id and the Service and NOTHING else: every other field must be its zero
// value (a derived field is accepted only when it equals what Service implies,
// because a tracked instance's config goes back through here on a recover). A
// field added to VMConfig later is therefore refused for a service until it is
// argued into this function.
func checkServiceVMConfig(cfg VMConfig) (ServiceConfig, error) {
	if cfg.Service == nil {
		return ServiceConfig{}, sc.Refuse(sc.CodeWrongKind, "VM id %q is a service's but the config carries no Service: a service is never launched as a computer", cfg.VMID)
	}
	svc := *cfg.Service
	if err := svc.Validate(cfg.VMID); err != nil {
		return ServiceConfig{}, err
	}
	rest := cfg
	rest.Service = nil
	rest.VMID = ""
	for _, d := range []struct {
		name string
		p    *int
		want int
	}{
		{"GuestPort", &rest.GuestPort, svc.GuestPort},
		{"MachineCPUCount", &rest.MachineCPUCount, svc.VCPU},
		{"MachineMemSizeMib", &rest.MachineMemSizeMib, svc.MemMiB},
	} {
		if *d.p != 0 && *d.p != d.want {
			return ServiceConfig{}, sc.Refuse(sc.CodeInvalidLaunch, "a service config carries %s %d, not the %d its Service names", d.name, *d.p, d.want)
		}
		*d.p = 0
	}
	if rest.Epoch != 0 && rest.Epoch != svc.BootEpoch {
		return ServiceConfig{}, sc.Refuse(sc.CodeInvalidLaunch, "a service config carries epoch %d, not its boot epoch %d", rest.Epoch, svc.BootEpoch)
	}
	rest.Epoch = 0
	v := reflect.ValueOf(rest)
	for i := 0; i < v.NumField(); i++ {
		if !v.Field(i).IsZero() {
			return ServiceConfig{}, sc.Refuse(sc.CodeInvalidLaunch, "a service config carries %s: a service has no computer field", v.Type().Field(i).Name)
		}
	}
	return svc, nil
}

// --- the image ---------------------------------------------------------------------

// launchOwnedKernelArgs are arguments the launch sets itself; an image whose
// own kernel-params set one would override or duplicate the launch's.
var launchOwnedKernelArgs = []string{"vm_id", "epoch", "guest_port", "ip", "persistent"}

// serviceReleaseFor resolves svc.ImageID under the service release directory.
// The caller never supplies a path: the id is validated against the pattern
// and joined to the directory by releaseByIDIn. The image must be a plain
// single-disk release built for this service name.
func (m *Manager) serviceReleaseFor(svc ServiceConfig) (guestRelease, error) {
	rel, err := m.releaseByIDIn(m.serviceReleasesDir(), svc.ImageID)
	if err != nil {
		return guestRelease{}, sc.Refuse(sc.CodeReleaseMissing, "service image %s is not held: %v", svc.ImageID, err)
	}
	if rel.Layered || len(rel.Tools) > 0 || rel.BaseDisk != "" {
		return guestRelease{}, sc.Refuse(sc.CodeImageNotAService, "service image %s is a layered release", svc.ImageID)
	}
	path := filepath.Join(rel.Dir, serviceImageFile)
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return guestRelease{}, sc.Refuse(sc.CodeImageNotAService, "image %s has no %s: it is not a service image", svc.ImageID, serviceImageFile)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return guestRelease{}, sc.Refuse(sc.CodeImageNotAService, "image %s: %s unreadable", svc.ImageID, serviceImageFile)
	}
	var meta struct {
		Schema int    `json:"schema"`
		Name   string `json:"name"`
	}
	if err := sc.DecodeStrict(data, &meta); err != nil || meta.Schema != 1 {
		return guestRelease{}, sc.Refuse(sc.CodeImageNotAService, "image %s: %s is not a schema 1 service marker", svc.ImageID, serviceImageFile)
	}
	if meta.Name != svc.Name {
		return guestRelease{}, sc.Refuse(sc.CodeImageNameMismatch, "image %s is built for service %q, not %q", svc.ImageID, meta.Name, svc.Name)
	}
	for _, tok := range strings.Fields(rel.KernelParams) {
		key := strings.SplitN(tok, "=", 2)[0]
		if strings.HasPrefix(key, "choir.") || stringIn(launchOwnedKernelArgs, key) {
			return guestRelease{}, sc.Refuse(sc.CodeImageNotAService, "image %s sets the launch-owned kernel argument %q", svc.ImageID, key)
		}
	}
	return rel, nil
}

func stringIn(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// --- the data image ----------------------------------------------------------------

func (m *Manager) serviceDataImagePath(vmID string) string {
	return filepath.Join(m.vmStateDir(vmID), "data.img")
}

// checkServiceDataImage is the read-only half: an existing image must be a
// regular file of EXACTLY DiskGiB. One rule for both directions (contract
// revision 6: disk_shrink means "the data image's size would change"): slice 1
// neither shrinks nor grows an image.
func (m *Manager) checkServiceDataImage(svc ServiceConfig) error {
	path := m.serviceDataImagePath(vmIDOfService(svc))
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return sc.Refuse(sc.CodeImageCreateFailed, "stat data image: %v", err)
	}
	if !info.Mode().IsRegular() {
		return sc.Refuse(sc.CodeImageCreateFailed, "data image %s is not a regular file", path)
	}
	if want := int64(svc.DiskGiB) << 30; info.Size() != want {
		return sc.Refuse(sc.CodeDiskShrink, "data image is %d bytes and the launch asks for %d: its size would change", info.Size(), want)
	}
	return nil
}

// CreateServiceDataImage is the image-creation step of a service boot, on its
// own: admission, then THIS, then the record, then the launch (contract
// revision 6, B1). cfg is the config BootVM will be given. It is idempotent
// (an existing image of exactly the launch's size is a no-op) and it either
// leaves a complete image or leaves nothing: the image is made under a
// temporary name and renamed into place, a failed attempt removes the
// temporary file and a state directory it created, and the refusal is the
// pre-effect image_create_failed (no boot epoch is touched). A size that would
// change is disk_shrink. The site controller calls this before it writes the
// record; BootVM calls it again, which finds the image and does nothing.
func (m *Manager) CreateServiceDataImage(cfg VMConfig) error {
	svc, err := checkServiceVMConfig(cfg)
	if err != nil {
		return err
	}
	unlock := m.lockVMOperation(cfg.VMID)
	defer unlock()
	// W2: the secrets are checked first (secret_missing, nothing created), the
	// disk is built after the data image, and every boot builds it afresh.
	if err := m.checkServiceSecretSources(svc); err != nil {
		return err
	}
	if err := m.createServiceDataImage(svc); err != nil {
		return err
	}
	return m.refreshServiceSecretsDisk(svc)
}

func (m *Manager) createServiceDataImage(svc ServiceConfig) error {
	vmID := vmIDOfService(svc)
	dir, path := m.vmStateDir(vmID), m.serviceDataImagePath(vmID)
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return sc.Refuse(sc.CodeImageCreateFailed, "data image %s is not a regular file", path)
	}
	if err := m.checkServiceDataImage(svc); err != nil {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		if err := tightenDataImageMode(path); err != nil {
			log.Printf("vmmanager: data image mode for %s not tightened: %v", vmID, err)
		}
		return nil
	}
	// The disk must have room for the whole image and a margin: the guest may
	// write up to its size, on a filesystem the platform's database shares.
	// (The site controller holds its own minimum before it calls; this is the
	// manager's own last refusal.)
	if free, err := m.freeBytes(m.cfg.StateDir); err != nil {
		return sc.Refuse(sc.CodeImageCreateFailed, "cannot read the free space of %s: %v", m.cfg.StateDir, err)
	} else if need := uint64(svc.DiskGiB)<<30 + serviceImageMarginBytes; free < need {
		return sc.Refuse(sc.CodeImageCreateFailed, "%d bytes free, %d needed for the image and its margin", free, need)
	}
	createdDir := false
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return sc.Refuse(sc.CodeImageCreateFailed, "create state directory: %v", err)
		}
		createdDir = true
	}
	// A crash's leftovers are never an image; the VM-operation lock means
	// nothing else is making one.
	stale, _ := filepath.Glob(path + ".creating.*")
	for _, f := range stale {
		_ = os.Remove(f)
	}
	tmp := fmt.Sprintf("%s.creating.%d.%d", path, os.Getpid(), time.Now().UnixNano())
	fail := func(err error) error {
		_ = os.Remove(tmp)
		_ = os.Remove(path) // only reached before or at the rename's durability
		if createdDir {
			_ = os.Remove(dir) // only when empty
		}
		return sc.Refuse(sc.CodeImageCreateFailed, "data image for service %s: %v", svc.Name, err)
	}
	mkfsBin := strings.TrimSpace(m.cfg.MkfsExt4Path)
	if mkfsBin == "" || mkfsBin == "mkfs.ext4" {
		mkfsBin = findBinary("mkfs.ext4", "/run/current-system/sw/bin/mkfs.ext4")
	}
	if err := createSparseDataImageSeeded(tmp, svc.DiskGiB*1024, mkfsBin, ""); err != nil {
		return fail(err)
	}
	if err := tightenDataImageMode(tmp); err != nil {
		return fail(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fail(err)
	}
	if err := syncDirectory(dir); err != nil {
		return fail(err)
	}
	return nil
}

// requireServiceDataImage: the image exists, is a regular file and is exactly
// the launch's size. It creates nothing.
func (m *Manager) requireServiceDataImage(svc ServiceConfig) error {
	path := m.serviceDataImagePath(vmIDOfService(svc))
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("the data image is missing (CreateServiceDataImage comes first): %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("data image %s is not a regular file", path)
	}
	if want := int64(svc.DiskGiB) << 30; info.Size() != want {
		return sc.Refuse(sc.CodeDiskShrink, "data image is %d bytes and the launch asks for %d: its size would change", info.Size(), want)
	}
	return nil
}

// serviceImageMarginBytes is the free space beyond the image's own size that
// image creation requires.
const serviceImageMarginBytes = 2 << 30

func (m *Manager) freeBytes(path string) (uint64, error) {
	if m.freeBytesFn != nil {
		return m.freeBytesFn(path)
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

// ServiceProvenDown is the manager's proof that a service has no process, the
// one an S2b controller needs to resolve a `starting` record after a crash
// before it boots again. The id is derived here from name, never taken from a
// record or a request. It answers true only when NONE of these witnesses sees
// the service, and any doubt is (false, error):
//
//   - the process table (readable, or an error): a Firecracker or a jailer
//     whose --id is the VM id. The jailer prepends --id to the Firecracker's
//     own arguments and then execs it, so a launched service's argv carries it
//     (see service_review_test.go); a live jailer is a service about to start;
//   - the witness written at launch (process.json): the pid AND the start
//     time (/proc/<pid>/stat field 22) of the launched process; that exact
//     process alive is the service, whatever its argv, and a pid that has
//     since gone to another process is not;
//   - the pid file's process, if its argv is this VM's Firecracker;
//   - a tracked instance: still being launched (no pid yet) is NOT down, and
//     a tracked pid counts only while it is still the process that was
//     launched (the witness), never merely because the number exists.
func (m *Manager) ServiceProvenDown(name string) (bool, error) {
	vmID, err := sc.ServiceVMID(name)
	if err != nil {
		return false, err
	}
	m.mu.RLock()
	inst, tracked := m.vms[vmID]
	var state VMState
	var pid int
	if tracked {
		state, pid = inst.State, inst.PID
	}
	m.mu.RUnlock()
	if tracked && state == StatePending {
		return false, nil
	}
	if tracked && pid > 0 {
		if live, err := m.trackedServicePIDLive(vmID, pid); err != nil {
			return false, fmt.Errorf("cannot prove %s down: %w", vmID, err)
		} else if live {
			return false, nil
		}
	}
	alive, err := m.serviceAlive(vmID)
	if err != nil {
		return false, fmt.Errorf("cannot prove %s down: %w", vmID, err)
	}
	if !alive {
		m.clearServiceWitness(vmID) // a proven exit: the old witness must not stay as doubt
	}
	return !alive, nil
}

// clearServiceWitnessIfGone removes the witness only when the witnessed
// process is positively gone: a stop whose kill loop timed out, or any doubt
// (an unreadable boot id or start time), keeps it.
func (m *Manager) clearServiceWitnessIfGone(vmID string) {
	alive, err := m.witnessedProcessAlive(vmID)
	if err != nil || alive {
		if alive {
			log.Printf("vmmanager: the witnessed process of %s is still alive: its witness is kept", vmID)
		}
		return
	}
	m.clearServiceWitness(vmID)
}

// clearServiceWitness removes process.json: on a clean stop and on a proven
// exit, so that an old witness cannot stand as permanent doubt. (A CORRUPT
// witness is never cleared by a read: it stays doubt until a stop or an
// operator removes it.)
func (m *Manager) clearServiceWitness(vmID string) {
	if err := os.Remove(filepath.Join(m.vmStateDir(vmID), serviceWitnessFile)); err != nil && !os.IsNotExist(err) {
		log.Printf("vmmanager: could not remove the process witness of %s: %v", vmID, err)
	}
}

// serviceAlive: any witness sees the service (see ServiceProvenDown).
func (m *Manager) serviceAlive(vmID string) (bool, error) {
	table, err := m.serviceProcessTable()
	if err != nil {
		return false, err
	}
	if len(table[vmID]) > 0 {
		return true, nil
	}
	if alive, err := m.witnessedProcessAlive(vmID); err != nil || alive {
		return alive, err
	}
	if pid, err := m.loadPID(vmID); err == nil && processExists(pid) && m.cmdlineMatchesVM(pid, vmID) {
		return true, nil
	}
	return false, nil
}

// trackedServicePIDLive: pid is a tracked instance's. It is alive only if it
// is still the launched process: the witness's pid with its start time, or,
// with no witness for that pid, a process whose argv is this VM's Firecracker.
func (m *Manager) trackedServicePIDLive(vmID string, pid int) (bool, error) {
	if w, present, err := m.readServiceWitness(vmID); err != nil {
		return false, err
	} else if present && w.PID == pid {
		return m.witnessedProcessAlive(vmID)
	}
	return processExists(pid) && firecrackerCmdlineMatchesVM(pid, vmID), nil
}

// --- the process witness -------------------------------------------------

const serviceWitnessFile = "process.json"

type serviceWitness struct {
	PID        int    `json:"pid"`
	StartTicks uint64 `json:"start_ticks"` // /proc/<pid>/stat field 22
	BootID     string `json:"boot_id"`     // the kernel's boot id: nothing survives a reboot, and a pid and start time can repeat after one
}

func (m *Manager) bootID() (string, error) {
	if m.bootIDFn != nil {
		return m.bootIDFn()
	}
	data, err := os.ReadFile(filepath.Join(m.procRootDir(), "sys", "kernel", "random", "boot_id"))
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(data))
	if id == "" {
		return "", errors.New("empty boot id")
	}
	return id, nil
}

func (m *Manager) startTicks(pid int) (uint64, error) {
	if m.procStartTicksFn != nil {
		return m.procStartTicksFn(pid)
	}
	return procStartTicks(m.procRootDir(), pid)
}

// procStartTicks reads field 22 of <root>/<pid>/stat. A missing process, and a
// zombie or dead one, is os.ErrNotExist; anything else is an error.
func procStartTicks(root string, pid int) (uint64, error) {
	data, err := os.ReadFile(filepath.Join(root, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, err
	}
	// "pid (comm) state ppid ...": comm may hold spaces and parentheses, so
	// parse after the LAST ")". Field 3 is the state, field 22 the start time.
	i := strings.LastIndexByte(string(data), ')')
	if i < 0 {
		return 0, fmt.Errorf("malformed stat for pid %d", pid)
	}
	fields := strings.Fields(string(data)[i+1:])
	if len(fields) < 20 {
		return 0, fmt.Errorf("short stat for pid %d", pid)
	}
	if fields[0] == "Z" || fields[0] == "X" {
		return 0, os.ErrNotExist
	}
	ticks, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("start time of pid %d: %w", pid, err)
	}
	return ticks, nil
}

func (m *Manager) writeServiceWitness(vmID string, pid int) error {
	if pid <= 0 {
		return errors.New("no process to witness")
	}
	ticks, err := m.startTicks(pid)
	if err != nil {
		return fmt.Errorf("start time of pid %d: %w", pid, err)
	}
	boot, err := m.bootID()
	if err != nil {
		return fmt.Errorf("kernel boot id: %w", err)
	}
	data, err := json.Marshal(serviceWitness{PID: pid, StartTicks: ticks, BootID: boot})
	if err != nil {
		return err
	}
	return writeFileDurably(m.vmStateDir(vmID), serviceWitnessFile, data, 0o600)
}

// readServiceWitness: a missing file is no witness; an unreadable or corrupt
// one is an error (doubt).
func (m *Manager) readServiceWitness(vmID string) (serviceWitness, bool, error) {
	data, err := os.ReadFile(filepath.Join(m.vmStateDir(vmID), serviceWitnessFile))
	if os.IsNotExist(err) {
		return serviceWitness{}, false, nil
	}
	if err != nil {
		return serviceWitness{}, false, err
	}
	var w serviceWitness
	if err := json.Unmarshal(data, &w); err != nil || w.PID <= 0 || w.StartTicks == 0 || w.BootID == "" {
		return serviceWitness{}, false, fmt.Errorf("%s of %s is corrupt", serviceWitnessFile, vmID)
	}
	return w, true, nil
}

// witnessedProcessAlive: the process launched for vmID, by pid and start time.
func (m *Manager) witnessedProcessAlive(vmID string) (bool, error) {
	w, present, err := m.readServiceWitness(vmID)
	if err != nil || !present {
		return false, err
	}
	boot, err := m.bootID()
	if err != nil {
		return false, fmt.Errorf("kernel boot id: %w", err)
	}
	if boot != w.BootID {
		return false, nil // written before a reboot: that process is gone
	}
	ticks, err := m.startTicks(w.PID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return ticks == w.StartTicks, nil
}

// runningServiceConflict answers an already-running service before anything
// else: the same launch gets its instance back, another is already_running.
func (m *Manager) runningServiceConflict(svc ServiceConfig) (*VMInstance, error) {
	vmID := vmIDOfService(svc)
	m.mu.RLock()
	defer m.mu.RUnlock()
	inst, ok := m.vms[vmID]
	if !ok || inst.State != StateRunning || runningEntryHasNoProcess(inst, vmID, m.liveTable, processGone) {
		return nil, nil
	}
	if inst.Config.Service != nil && inst.Config.Service.LaunchDigest == svc.LaunchDigest && inst.Config.Service.BootEpoch == svc.BootEpoch {
		return inst, nil
	}
	return nil, sc.Refuse(sc.CodeAlreadyRunning, "service %s is running at boot epoch %d; stop it before launching another", svc.Name, inst.Config.Epoch)
}

// serviceProcessTable maps VM id to the pids of the Firecracker AND jailer
// processes carrying that --id, from the process table (procRootDir), and
// refuses to answer when the table cannot be read.
func (m *Manager) serviceProcessTable() (map[string][]int, error) {
	if m.liveVMsForTest != nil {
		return m.liveVMsForTest(), nil
	}
	root := m.procRootDir()
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", root, err)
	}
	out := map[string][]int{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 || !e.IsDir() {
			continue
		}
		readFile := m.procReadFile
		if readFile == nil {
			readFile = os.ReadFile
		}
		data, err := readFile(filepath.Join(root, e.Name(), "cmdline"))
		if err != nil {
			if processGoneErr(err) {
				continue // exited while we looked
			}
			return nil, fmt.Errorf("read the command line of pid %d: %w", pid, err)
		}
		if id := vmmProcessID(data); id != "" {
			out[id] = append(out[id], pid)
		}
	}
	return out, nil
}

// processGoneErr: a /proc read that says the process is gone. A process that
// exits mid-read gives ESRCH from the cmdline read, ENOENT once it is gone.
func processGoneErr(err error) bool {
	return os.IsNotExist(err) || errors.Is(err, syscall.ESRCH)
}

// vmmProcessID is the --id of a Firecracker or jailer command line, "" for
// any other process.
func vmmProcessID(cmdline []byte) string {
	args := processCmdlineArgs(cmdline)
	if len(args) == 0 {
		return ""
	}
	// the same notion of "a Firecracker or jailer command line" as
	// firecrackerCmdlineBytesMatchVM: the program may be behind a wrapper, so any
	// argument that names it counts
	named := false
	for _, a := range args {
		if b := filepath.Base(a); strings.Contains(b, "firecracker") || strings.Contains(b, "jailer") {
			named = true
			break
		}
	}
	if !named {
		return ""
	}
	for i, a := range args {
		if a == "--id" && i+1 < len(args) {
			return strings.TrimSpace(args[i+1])
		}
		if v, ok := strings.CutPrefix(a, "--id="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// --- the Firecracker configuration ---------------------------------------------------

// buildServiceFirecrackerConfig is the whole of a service's launch config. It
// is written out, not derived from buildFirecrackerConfig: the allow-list of
// service_launch_test.go is what a reviewer reads. Two drives (the image's
// store, read-only, then the data volume: the guest finds it by position), one
// network interface, and a command line of the image's own kernel-params plus
// exactly the launch arguments of the guest contract (I0.8). No balloon, no
// discard, no credential drive.
func (m *Manager) buildServiceFirecrackerConfig(svc ServiceConfig, rel guestRelease, hostPort int) map[string]interface{} {
	vmID := vmIDOfService(svc)
	guestIP, hostIP := m.guestAndHostIP(hostPort)
	args := []string{
		rel.KernelParams,
		"console=ttyS0,115200",
		"reboot=k",
		"panic=1",
		"i8042.noaux",
		"i8042.nomux",
		"i8042.nopnp",
		"i8042.dumbkbd",
		fmt.Sprintf("guest_port=%d", svc.GuestPort),
		"vm_id=" + vmID,
		fmt.Sprintf("epoch=%d", svc.BootEpoch),
		fmt.Sprintf("ip=%s::%s:255.255.255.252::eth0:off", guestIP, hostIP),
	}
	drives := []map[string]interface{}{
		{"drive_id": "store", "path_on_host": rel.StoreDisk, "is_root_device": false, "is_read_only": true},
		{"drive_id": "data", "path_on_host": m.serviceDataImagePath(vmID), "is_root_device": false, "is_read_only": false},
	}
	if len(svc.Secrets) > 0 { // W2: the third drive, read-only, only when the ceiling names a secret
		drives = append(drives, map[string]interface{}{"drive_id": serviceSecretsDriveID, "path_on_host": m.serviceSecretsImagePath(vmID), "is_root_device": false, "is_read_only": true})
	}
	return map[string]interface{}{
		"boot-source": map[string]interface{}{
			"kernel_image_path": rel.Kernel,
			"initrd_path":       rel.Initrd,
			"boot_args":         strings.Join(args, " "),
		},
		"drives": drives,
		"machine-config": map[string]interface{}{
			"vcpu_count":   svc.VCPU,
			"mem_size_mib": svc.MemMiB,
		},
		"network-interfaces": []map[string]interface{}{
			{
				"iface_id":      "eth0",
				"guest_mac":     fmt.Sprintf("AA:FC:00:00:00:%02X", hostPort%256),
				"host_dev_name": tapNameForVMID(vmID),
			},
		},
	}
}

// --- boot ---------------------------------------------------------------------------

// bootServiceVM launches a service. It is reached from bootVM only. KIND
// BRANCH (the launch half). Every refusal that can be made without touching
// the disk is made first, so a refused launch leaves nothing behind.
func (m *Manager) bootServiceVM(cfg VMConfig) (_ *VMInstance, bootErr error) {
	svc, err := checkServiceVMConfig(cfg)
	if err != nil {
		return nil, err
	}
	vmID := cfg.VMID
	// W2: the boot owns the secrets disk the image step built, from its first
	// refusal: any failure removes it, but never while a process of the service
	// is alive or cannot be proven gone (removeServiceSecretsDiskIfDown).
	defer func() {
		if bootErr != nil {
			m.removeServiceSecretsDiskIfDown(vmID)
		}
	}()
	rel, err := m.serviceReleaseFor(svc)
	if err != nil {
		return nil, err
	}
	// F5: always under the jailer, decided before anything is written.
	if mode, reason := m.decideServiceConfinement(vmID); mode != ConfinementJailer {
		return nil, sc.Refuse(sc.CodeJailerRequired, "a service never launches without the jailer (%s)", reason)
	}
	// Admission first, all of it before any image exists: a running service
	// answers for itself (the same launch is returned, another is
	// already_running, whatever its disk says), then the disk rule, then a
	// stale epoch, then the slot and the host port.
	if inst, err := m.runningServiceConflict(svc); inst != nil || err != nil {
		return inst, err
	}
	if err := m.checkServiceDataImage(svc); err != nil {
		return nil, err
	}
	if stored, err := m.StoredBootEpoch(vmID); err != nil {
		return nil, err
	} else if svc.BootEpoch < stored {
		return nil, sc.Refuse(sc.CodeStaleEpoch, "boot epoch %d is behind the reserved %d", svc.BootEpoch, stored)
	}
	// The tracked config: the VM id, the Service and what Service implies.
	tracked := VMConfig{VMID: vmID, Service: &svc, Epoch: svc.BootEpoch, GuestPort: svc.GuestPort,
		MachineCPUCount: svc.VCPU, MachineMemSizeMib: svc.MemMiB}

	m.mu.Lock()
	locked := true
	defer func() {
		if locked {
			m.mu.Unlock()
		}
	}()

	// The slot: a stale tracked entry is replaced; a live process this
	// manager does not track is never booted over or killed, and "live" is
	// decided by the same witness ServiceProvenDown uses (a Firecracker or a
	// jailer by --id, the recorded pid and start time, the pid file), so a
	// service launched before a controller restart is found.
	if inst, ok := m.vms[vmID]; ok {
		if inst.State == StateRunning {
			log.Printf("vmmanager: service %s is tracked as running but no process was found for it: booting over the stale entry", vmID)
			inst.State = StateFailed
			inst.Healthy = false
			inst.PID = 0
		}
		m.forceCleanup(vmID, "boot-replace-tracked")
	}
	live, err := m.serviceAlive(vmID)
	if err != nil {
		return nil, sc.Refuse(sc.CodeNotProvenDown, "service %s: %v", svc.Name, err)
	}
	if live {
		return nil, sc.Refuse(sc.CodeNotProvenDown, "service %s has a live process this manager did not launch: it is not booted over", svc.Name)
	}
	m.cleanupOrphanedFirecrackerLocked(vmID, "boot")
	m.clearCapturePause(vmID)

	hostPort, err := m.allocateHostPortLocked(vmID)
	if err != nil {
		return nil, err
	}
	// Admission is over. The image was made by CreateServiceDataImage before
	// the controller wrote the record, so BootVM only checks that it is there
	// and the right size and NEVER creates: image_create_failed cannot arrive
	// with a record present. From here on every failure is boot_failed.
	if err := m.requireServiceDataImage(svc); err != nil {
		if m.nextPort == hostPort+1 {
			m.nextPort = hostPort
		}
		return nil, bootFailed(err)
	}
	if err := m.requireServiceSecretsDisk(svc); err != nil {
		if m.nextPort == hostPort+1 {
			m.nextPort = hostPort
		}
		return nil, bootFailed(err)
	}

	tl := newBootTimeline(vmID, "cold")
	tl.mark("boot_begin")
	vmm := m.vmmFor(tracked)
	m.recordLaunchedVMM(vmID, vmm)
	tl.FirecrackerBin = vmm.Firecracker
	tl.FirecrackerVer = firecrackerBuildVersion(vmm.Firecracker)
	tl.HostKernelRelease = hostKernelRelease()
	tl.markDetail("host_port_allocated", fmt.Sprintf("port=%d", hostPort))

	// The manager's own durable reservation: a reserved epoch is consumed, a
	// stale one refused.
	epoch, err := m.consumeBootEpoch(vmID, svc.BootEpoch)
	if err != nil {
		return nil, bootFailed(fmt.Errorf("boot epoch %d: %w", svc.BootEpoch, err))
	}
	if epoch != svc.BootEpoch {
		return nil, bootFailed(fmt.Errorf("boot epoch %d was consumed as %d", svc.BootEpoch, epoch))
	}
	tl.markDetail("boot_epoch", fmt.Sprintf("epoch=%d", epoch))

	tl.mark("data_image_ready")

	fcConfig := m.buildServiceFirecrackerConfig(svc, rel, hostPort)
	guestIP, _ := m.guestAndHostIP(hostPort)
	hostURL := fmt.Sprintf("http://%s:%d", guestIP, svc.GuestPort)
	inst := &VMInstance{
		Config:    tracked,
		State:     StatePending,
		HostURL:   hostURL,
		StartedAt: time.Now(),
		done:      make(chan struct{}),
	}
	inst.coldOrigin = true
	inst.BootTimeline = tl
	tl.Epoch = epoch
	tl.KernelImagePath = rel.Kernel
	tl.InitrdPath = rel.Initrd
	tl.StoreDiskPath = rel.StoreDisk
	tl.MemSizeMiB = svc.MemMiB
	tl.VCPUCount = svc.VCPU
	tl.GuestIP = guestIP
	tl.HostURL = hostURL
	tl.mark("firecracker_launch_begin")
	m.vms[vmID] = inst

	if err := m.launchServiceFirecracker(svc, fcConfig, hostPort); err != nil {
		inst.State = StateFailed
		return nil, bootFailed(fmt.Errorf("launch service %s: %w", svc.Name, err))
	}
	tl.mark("firecracker_spawned")
	// The pid file is the manager's own record of the process (reattach reads
	// it): the launch writes it itself and does not stand without it.
	if err := m.savePID(vmID, inst.PID); err != nil {
		inst.State = StateFailed
		inst.Healthy = false
		m.killFirecrackerProcess(inst, "service-pid-file-failed")
		return nil, bootFailed(fmt.Errorf("service %s: pid file: %w", svc.Name, err))
	}
	// The witness: the launched process's pid and start time, beside the
	// record. Without it a controller restart could not tell this process from
	// none, so a launch that cannot record it does not stand.
	if err := m.writeServiceWitness(vmID, inst.PID); err != nil {
		inst.State = StateFailed
		inst.Healthy = false
		m.killFirecrackerProcess(inst, "service-witness-failed")
		return nil, bootFailed(fmt.Errorf("service %s: %w", svc.Name, err))
	}

	m.mu.Unlock()
	locked = false
	alive := func() bool {
		m.mu.Lock()
		pid := inst.PID
		m.mu.Unlock()
		if pid <= 0 {
			return true
		}
		return processExists(pid)
	}
	if err := m.waitForGuestReady(hostURL, tl, alive); err != nil {
		m.mu.Lock()
		locked = true
		inst.State = StateFailed
		inst.Healthy = false
		m.killFirecrackerProcess(inst, "service-boot-readiness-failed")
		waitErr := bootFailed(fmt.Errorf("wait for service %s ready: %w", svc.Name, err))
		tl.finish("failed", waitErr)
		if perr := tl.persist(m.cfg.StateDir); perr != nil {
			log.Printf("vmmanager: warning: could not persist boot timeline for %s: %v", vmID, perr)
		}
		return nil, waitErr
	}
	m.mu.Lock()
	locked = true
	// The OOM score is part of the launch: a service the kernel cannot rank
	// below a computer is not left running.
	if err := m.applyServiceOOMScore(inst); err != nil {
		inst.State = StateFailed
		inst.Healthy = false
		m.killFirecrackerProcess(inst, "service-oom-score-failed")
		oomErr := bootFailed(fmt.Errorf("service %s: %w", svc.Name, err))
		tl.finish("failed", oomErr)
		if perr := tl.persist(m.cfg.StateDir); perr != nil {
			log.Printf("vmmanager: warning: could not persist boot timeline for %s: %v", vmID, perr)
		}
		return nil, oomErr
	}
	// If the service declares an inbound HTTP serving port, bind or retarget
	// the stable loopback forwarder 127.0.0.1:<hostPort> -> <guestIP>:<guestPort>.
	// Failure fails closed: kill the VM and report boot_failed.
	if err := m.ensureServiceIngress(vmID, guestIP, svc.HTTPIngress); err != nil {
		inst.State = StateFailed
		inst.Healthy = false
		m.killFirecrackerProcess(inst, "service-ingress-bind-failed")
		ingErr := bootFailed(fmt.Errorf("service %s: %w", svc.Name, err))
		tl.finish("failed", ingErr)
		if perr := tl.persist(m.cfg.StateDir); perr != nil {
			log.Printf("vmmanager: warning: could not persist boot timeline for %s: %v", vmID, perr)
		}
		return nil, ingErr
	}
	inst.State = StateRunning
	inst.Healthy = true
	inst.LastHealthCheck = time.Now()
	inst.LastHealthyAt = inst.LastHealthCheck
	tl.firstHealthy()
	m.mu.Unlock()
	locked = false

	tl.finish("healthy", nil)
	if perr := tl.persist(m.cfg.StateDir); perr != nil {
		log.Printf("vmmanager: warning: could not persist boot timeline for %s: %v", vmID, perr)
	}
	log.Printf("vmmanager: booted service %s (host=%s boot_epoch=%d image=%s)", vmID, hostURL, epoch, svc.ImageID)
	return inst, nil
}

// bootFailed marks a failure after the image exists as boot_failed, the
// contract's one APPLIED failure (servicecontract.Applied): the site controller
// saves the record stopped, and a client reads status before retrying. An
// error, a typed pre-effect refusal raised late included, becomes boot_failed:
// the site reads the code as "applied", and must not read "nothing happened"
// of a service whose image and record exist.
func bootFailed(err error) error {
	if sc.CodeOf(err) == sc.CodeBootFailed {
		return err
	}
	return sc.Refuse(sc.CodeBootFailed, "%v", err)
}

// applyServiceOOMScore sets the service's OOM priority on its process. A
// service with no process to score is a failure, never a skip.
func (m *Manager) applyServiceOOMScore(inst *VMInstance) error {
	return m.setServiceOOMScore(inst.PID)
}

func (m *Manager) setServiceOOMScore(pid int) error {
	if pid <= 0 {
		return errors.New("no process to set the service OOM score on")
	}
	set := m.oomScoreFn
	if set == nil {
		set = setOOMScoreAdj
	}
	if err := set(pid, serviceOOMScoreAdj); err != nil {
		return fmt.Errorf("set oom_score_adj %d on pid %d: %w", serviceOOMScoreAdj, pid, err)
	}
	return nil
}

// verifyServiceForAdoption: pid (from the pid file) is the process this
// service was launched as, by its witness, and its OOM score is the service's.
// Anything else leaves the process alone and un-adopted.
func (m *Manager) verifyServiceForAdoption(vmID string, pid int) error {
	w, present, err := m.readServiceWitness(vmID)
	if err != nil {
		return fmt.Errorf("service %s: %w", vmID, err)
	}
	if !present || w.PID != pid {
		return fmt.Errorf("pid %d is not the witnessed process of %s; refusing to adopt", pid, vmID)
	}
	alive, err := m.witnessedProcessAlive(vmID)
	if err != nil {
		return fmt.Errorf("service %s: %w", vmID, err)
	}
	if !alive {
		return fmt.Errorf("pid %d is no longer the launched process of %s; refusing to adopt", pid, vmID)
	}
	if err := m.setServiceOOMScore(pid); err != nil {
		return fmt.Errorf("service %s: %w; refusing to adopt", vmID, err)
	}
	return nil
}

// decideServiceConfinement is decideConfinement without the computer selector
// (VMCTL_JAILER_ONLY): a service is never "not selected", and is never made
// to join a computer's class to pass it. Every other reason still refuses.
func (m *Manager) decideServiceConfinement(vmID string) (mode, reason string) {
	if !m.cfg.Jailer.Enabled {
		return ConfinementDirect, confinementReasonOff
	}
	return m.decideJailedHost(VMConfig{VMID: vmID})
}

// launchServiceFirecracker is launchFirecracker for a service: the jailed
// branch only, with the record written before anything of the network. The
// caller holds m.mu.
func (m *Manager) launchServiceFirecracker(svc ServiceConfig, fcConfig map[string]interface{}, hostPort int) (err error) {
	vmID := vmIDOfService(svc)
	// The jailer was decided, and required, before anything was written
	// (bootServiceVM); this launch is the jailed one only.
	mode, reason := ConfinementJailer, ""
	jailConfig, files, err := rewriteFirecrackerConfigForJail(fcConfig)
	if err != nil {
		return fmt.Errorf("jail launch config: %w", err)
	}
	uid, err := m.allocateVMMUID(vmID)
	if err != nil {
		return err
	}
	receipt := &ConfinementReceipt{Mode: mode, Reason: reason, UID: uid, GID: uid, JailRoot: m.jailRoot(vmID), Cgroup: m.cgroupLeafRel(vmID)}
	configData, err := json.Marshal(jailConfig)
	if err != nil {
		return fmt.Errorf("marshal firecracker config: %w", err)
	}
	if err := os.WriteFile(filepath.Join(m.vmStateDir(vmID), jailConfigName), configData, 0o644); err != nil {
		return fmt.Errorf("write firecracker config: %w", err)
	}
	// The record is durable before the jail, the tap and the process: every
	// firewall rebuild and every reattach reads it.
	if err := m.writeServiceLaunchRecord(svc); err != nil {
		return fmt.Errorf("launch record for service %s: %w", svc.Name, err)
	}
	m.recordConfinementLocked(vmID, receipt)

	networkReady := false
	defer func() {
		if err != nil && networkReady {
			m.deleteTapDevice(tapNameForVMID(vmID))
		}
	}()
	notes, err := m.prepareJail(vmID, uid, files, configData)
	if err != nil {
		return fmt.Errorf("prepare jail for service %s: %w", svc.Name, err)
	}
	receipt.JailFiles = notes
	networkReady = true
	if err = m.prepareServiceNetwork(vmID, hostPort, uid); err != nil {
		return err
	}
	// A service never takes the API socket: no snapshot, no live control.
	return m.startJailedFirecracker(vmID, receipt, jailShape{MemMiB: svc.MemMiB, VCPUs: svc.VCPU}, jailFirecrackerLaunchArgs(false))
}

// --- the network ------------------------------------------------------------------------

// prepareServiceNetwork creates the service's tap (owned by the VMM uid), gives
// the host its end of the /30, makes sure the guest egress floor and the
// forward default-deny are in place (a failure refuses the launch, as it does
// for a computer), and applies the service tap policy FROM THE RECORD. With no
// valid record nothing is created.
func (m *Manager) prepareServiceNetwork(vmID string, hostPort, tapOwner int) error {
	rec, ok := m.serviceRecordFor(vmID)
	if !ok {
		return sc.Refuse(sc.CodeInvalidLaunch, "service %s has no valid launch record: no tap is prepared", vmID)
	}
	tapName := tapNameForVMID(vmID)
	if err := m.createTapDevice(tapName, tapOwner); err != nil {
		return err
	}
	guestIP, hostIP := m.guestAndHostIP(hostPort)
	h := m.net()
	if _, err := h.ip("addr", "add", hostIP+"/30", "dev", tapName); err != nil {
		log.Printf("vmmanager: note: ip addr add %s/30 on %s: %v (may already be set)", hostIP, tapName, err)
	}
	// The floor first, as for a computer: both only narrow.
	if err := h.ensureGuestEgress(); err != nil {
		return fmt.Errorf("guest egress policy: %w", err)
	}
	if err := h.ensureBase(); err != nil {
		return fmt.Errorf("guest forward default-deny: %w", err)
	}
	return m.applyServiceTapPolicy(tapName, guestIP, hostIP, rec)
}

// applyServiceTapPolicy installs a service tap's rules from its launch record
// (hostNet.applyServiceTapPolicy, service_tap.go): every caller (launch,
// reconcileServiceTapIsolation) reaches it only with a valid record, and
// vmctl's start reaches the same function through tapClaims.
func (m *Manager) applyServiceTapPolicy(tapName, guestIP, hostIP string, rec ServiceLaunchRecord) error {
	return m.net().applyServiceTapPolicy(tapName, guestIP, rec)
}

// reconcileServiceTapIsolation is reconcileTapIsolation for a service: the
// record decides. A service with a missing or invalid record gets the closed rules (the total close when no address can be derived), never a computer's.
func (m *Manager) reconcileServiceTapIsolation(vmID, hostURL string) error {
	rec, haveRecord := m.serviceRecordFor(vmID)
	tap := tapNameForVMID(vmID)
	h := m.net()
	// Whatever fails below, the tap is closed totally before the error is
	// returned, by the close that needs no gate and no address.
	failClosed := func(err error) error {
		if cerr := h.totalCloseServiceTap(tap); cerr != nil {
			return errors.Join(err, fmt.Errorf("and the total close of %s failed: %w", tap, cerr))
		}
		return err
	}
	// An interface of the pre-name-rule form of this service's tap is deleted
	// (the service is not running under this build's rules), or this fails
	// closed; it is never left as a computer's.
	if err := h.removeLegacyTapIfPresent(computerFormTapName(vmID)); err != nil {
		_ = h.totalCloseServiceTap(computerFormTapName(vmID)) // the interface that would not go, too
		return failClosed(fmt.Errorf("old-form tap of %s: %w", vmID, err))
	}
	hostPort, ok := m.hostPortFromHostURL(hostURL)
	if !ok {
		// No guest address to bind rules to: close the tap altogether (every
		// packet in or forwarded either way), which needs none.
		log.Printf("vmmanager: cannot derive the guest subnet of service %s from %q: its tap is closed totally", vmID, hostURL)
		if err := h.totalCloseServiceTap(tap); err != nil {
			return fmt.Errorf("total close of the tap of %s: %w", vmID, err)
		}
		return nil
	}
	guestIP, hostIP := m.guestAndHostIP(hostPort)
	if !haveRecord {
		// Closed: no valid record never means a computer's rules, and not
		// merely none: the guest's packets to the host are dropped.
		log.Printf("vmmanager: service %s has no valid launch record: its tap is closed (never a computer's rules)", vmID)
		if err := h.ensureServiceTap(tap, guestIP, 0); err != nil {
			return failClosed(fmt.Errorf("close of the tap of %s: %w", vmID, err))
		}
		return nil
	}
	if err := m.applyServiceTapPolicy(tap, guestIP, hostIP, rec); err != nil {
		return failClosed(fmt.Errorf("tap policy of %s: %w", vmID, err))
	}
	return nil
}

// --- reattach -------------------------------------------------------------------------------

// reattachServiceConfig is the config of a reattached service: exactly the
// launch record's, and nothing from the manager's computer defaults (F7). A
// missing, unreadable, invalid or inconsistent record refuses, and so does an
// override or an epoch that is not the record's: a live service the manager
// cannot describe is left running, un-adopted and un-reaped. KIND BRANCH (the
// reattach half).
func (m *Manager) reattachServiceConfig(vmID string, epoch int64, overrides VMConfig) (VMConfig, error) {
	if !reflect.ValueOf(overrides).IsZero() {
		return VMConfig{}, sc.Refuse(sc.CodeInvalidLaunch, "a service is reattached from its launch record: overrides are refused")
	}
	rec, ok := m.serviceRecordFor(vmID)
	if !ok {
		return VMConfig{}, sc.Refuse(sc.CodeInvalidLaunch, "service %s has no valid launch record: it is not adopted", vmID)
	}
	if epoch > 0 && epoch != rec.BootEpoch {
		return VMConfig{}, sc.Refuse(sc.CodeStaleEpoch, "service %s: epoch %d is not its recorded boot epoch %d", vmID, epoch, rec.BootEpoch)
	}
	if r := m.loadConfinement(vmID); r == nil || r.Mode != ConfinementJailer || !r.jailed() {
		return VMConfig{}, sc.Refuse(sc.CodeJailerRequired, "service %s has no jailer confinement receipt: it is not adopted", vmID)
	}
	svc := ServiceConfig{
		Name: rec.Name, ImageID: rec.ImageID, VCPU: rec.VCPU, MemMiB: rec.MemMiB, DiskGiB: rec.DiskGiB,
		GuestPort: rec.GuestPort, Reach: rec.Reach, LaunchDigest: rec.LaunchDigest,
		PlacementEpoch: rec.PlacementEpoch, BootEpoch: rec.BootEpoch, Secrets: rec.Secrets,
		HTTPIngress: rec.HTTPIngress.Clone(),
	}
	return VMConfig{VMID: vmID, Service: &svc, Epoch: svc.BootEpoch, GuestPort: svc.GuestPort,
		MachineCPUCount: svc.VCPU, MachineMemSizeMib: svc.MemMiB}, nil
}

// ProcessScan is the result of a total scan of the process table for Firecracker
// and jailer processes. The zero value is "not scanned" and is never the same as
// "scanned, none": a caller that holds a zero ProcessScan has no evidence.
type ProcessScan struct {
	scanned bool
	ids     map[string][]int
}

// Scanned reports that the scan completed.
func (s ProcessScan) Scanned() bool { return s.scanned }

// IDs are the VM ids of every Firecracker or jailer process found, sorted.
func (s ProcessScan) IDs() []string {
	out := make([]string, 0, len(s.ids))
	for id := range s.ids {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// ScanVMMProcesses is serviceProcessTable as a typed result: it errors on a
// process table that cannot be read (absent, not a directory, or an entry that
// cannot be read), never answering "none" for "could not look". It reads only.
func (m *Manager) ScanVMMProcesses() (ProcessScan, error) {
	table, err := m.serviceProcessTable()
	if err != nil {
		return ProcessScan{}, err
	}
	if table == nil {
		// serviceProcessTable returns a non-nil map on success; a nil one is a
		// table that was not read, never "none"
		return ProcessScan{}, errors.New("the process table scan returned no table")
	}
	return ProcessScan{scanned: true, ids: table}, nil
}

// ServiceNotRunning is the manager's proof of down for service `name` that
// ServiceProvenDown makes (the process table, the launch witness with pid, start
// time and boot id, the pid file) with no side effect: it removes no witness. It
// is for a caller that only reads (the home-role start guard). (true, nil) is
// down; (false, nil) alive; an error is doubt.
func (m *Manager) ServiceNotRunning(name string) (bool, error) {
	vmID, err := sc.ServiceVMID(name)
	if err != nil {
		return false, err
	}
	alive, err := m.serviceAlive(vmID)
	if err != nil {
		return false, fmt.Errorf("cannot prove %s down: %w", vmID, err)
	}
	return !alive, nil
}

// serviceLikeDirName: a directory name beginning "service-" in any ASCII case.
// The sweeps of a host's computer directories skip it.
func serviceLikeDirName(name string) bool {
	return len(name) >= len(sc.ServiceVMPrefix) && strings.EqualFold(name[:len(sc.ServiceVMPrefix)], sc.ServiceVMPrefix)
}

// NewProcessScan is a completed scan that found the given processes (VM id to
// pids). It exists for a caller that stands a fake process table in for the
// host's; production code gets a ProcessScan only from ScanVMMProcesses.
func NewProcessScan(ids map[string][]int) ProcessScan {
	out := map[string][]int{}
	for id, pids := range ids {
		out[id] = append([]int(nil), pids...)
	}
	return ProcessScan{scanned: true, ids: out}
}

// cmdlineMatchesVM is firecrackerCmdlineMatchesVM over this manager's process
// root, so the pid-file fallback of serviceAlive reads the same table as the scan.
func (m *Manager) cmdlineMatchesVM(pid int, vmID string) bool {
	if pid <= 0 || strings.TrimSpace(vmID) == "" {
		return false
	}
	data, err := os.ReadFile(filepath.Join(m.procRootDir(), strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return false
	}
	return firecrackerCmdlineBytesMatchVM(data, vmID)
}
