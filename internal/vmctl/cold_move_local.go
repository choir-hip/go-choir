package vmctl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Home's own host as a MoveEndpoint: the source of the first move (the drill
// computer, Node B to a site) and the target of the move back. Its start goes
// through the registry and the placement gate like any other start, so the
// gate (CheckStart) is what admits it; its images are the same files a site's
// are, handled by the same imageStore.

// LocalEndpoint is the home's host.
type LocalEndpoint struct {
	Site     string
	Registry *OwnershipRegistry
	Images   *imageStore
	Marker   guestPlannedRestartMarker
	// StateFile keeps the placement epoch each local start ran under, so a
	// restart of vmctl still knows a computer started for a move.
	StateFile string

	mu      sync.Mutex
	started map[string]int64
	// startMu holds one start of the mover at a time, across the permission, the
	// image check and the resume.
	startMu sync.Mutex
}

// ErrStartedNotRecorded: the computer started, and the record of the epoch it
// started under could not be saved. The mover treats the target as running.
var ErrStartedNotRecorded = errors.New("the computer started but the record of it was not saved")

var _ MoveEndpoint = (*LocalEndpoint)(nil)

// NewLocalEndpoint returns home's host as an endpoint. The image root is the
// registry's data image state directory.
func NewLocalEndpoint(site string, r *OwnershipRegistry, stateFile string) *LocalEndpoint {
	e := &LocalEndpoint{Site: site, Registry: r, Images: newImageStore(r.DataImageStateDir()), Marker: httpGuestMarker{}, StateFile: stateFile, started: map[string]int64{}}
	if stateFile != "" {
		var saved map[string]int64
		if readJSON(stateFile, &saved) == nil && saved != nil {
			e.started = saved
		}
	}
	// Whoever starts a moving computer here, the gate asks this for its image.
	r.SetMoveStartVerifier(e.verifyMoveStart)
	return e
}

func (e *LocalEndpoint) SiteID() string            { return e.Site }
func (e *LocalEndpoint) MintsOwnCredentials() bool { return true }

func (e *LocalEndpoint) own(c MoveComputer) (*VMOwnership, error) {
	own := e.Registry.GetOwnershipByComputerID(c.ComputerID)
	if own == nil {
		own = e.Registry.GetOwnershipByVMID(c.VMID)
	}
	if own == nil {
		return nil, fmt.Errorf("home holds no ownership of computer %s", c.ComputerID)
	}
	return own, nil
}

func (e *LocalEndpoint) Preflight(ctx context.Context, c MoveComputer, epoch int64, need PreflightNeed) (PreflightResult, error) {
	res := PreflightResult{OK: true}
	if free, err := freeBytes(e.Images.root); err != nil {
		res.OK, res.Reasons = false, append(res.Reasons, "disk space not readable: "+err.Error())
	} else if need.DiskBytes > 0 && free < uint64(need.DiskBytes) {
		res.OK, res.Reasons = false, append(res.Reasons, fmt.Sprintf("disk: %d bytes free, the image needs %d", free, need.DiskBytes))
	}
	if mem, err := hostAvailableMemMiB(); err == nil && need.MemMiB > 0 && mem < need.MemMiB {
		res.OK, res.Reasons = false, append(res.Reasons, fmt.Sprintf("memory: %d MiB available, the computer needs %d", mem, need.MemMiB))
	}
	return res, nil
}

func (e *LocalEndpoint) Status(ctx context.Context, c MoveComputer, epoch int64) (EndpointStatus, error) {
	st := EndpointStatus{Site: e.Site}
	own, err := e.own(c)
	if err != nil {
		return st, err
	}
	if info, err := e.Images.Info(own.VMID); err == nil {
		st.Image = info
	}
	st.BootEpoch = own.Epoch
	stateRunning := own.State == VMStateActive || own.State == VMStateBooting || own.State == VMStateDegraded
	up, unknown := e.vmUp(own.VMID)
	st.Running = stateRunning || up
	st.Unknown = unknown && !st.Running
	st.Healthy = own.State == VMStateActive && own.IsReady() && !st.Unknown
	e.mu.Lock()
	st.StartedAtMove = e.started[c.ComputerID]
	e.mu.Unlock()
	return st, nil
}

func (e *LocalEndpoint) Quiesce(ctx context.Context, c MoveComputer, epoch int64, allowBusy bool) (ImageInfo, error) {
	own, err := e.own(c)
	if err != nil {
		return ImageInfo{}, err
	}
	if own.State == VMStateActive || own.State == VMStateBooting || own.State == VMStateDegraded {
		// The guest writes its own planned-restart marker, so the cold boot on
		// the target resumes work once; it refuses (409) while busy.
		switch outcome, detail := e.Marker.mark(ctx, *own, "cold-move", allowBusy); outcome {
		case guestMarkWritten:
		case guestMarkBusy:
			return ImageInfo{}, fmt.Errorf("%w: %s", ErrComputerBusy, detail)
		default:
			return ImageInfo{}, fmt.Errorf("the guest could not write its planned-restart marker (%s): %s", outcome, detail)
		}
		if err := e.Registry.StopVMForDesktop(own.UserID, own.DesktopID); err != nil {
			return ImageInfo{}, err
		}
	}
	return e.Images.Info(own.VMID)
}

// vmUp is the same proof a site makes (vmUpState): the manager's table and the
// host's process table together. A manager with no process table to consult
// (only a test's) cannot prove anything: unknown.
func (e *LocalEndpoint) vmUp(vmID string) (up, unknown bool) {
	e.Registry.mu.RLock()
	mgr := e.Registry.vmManager
	e.Registry.mu.RUnlock()
	if mgr == nil {
		return false, true
	}
	pc, ok := mgr.(vmProcessController)
	return vmUpState(
		func(id string) bool { return mgr.GetVM(id) != nil },
		func() (map[string][]int, error) {
			if !ok {
				return nil, errors.New("the manager has no process table")
			}
			return pc.LiveFirecrackerVMs(), nil // nil: unreadable
		}, vmID)
}

func (e *LocalEndpoint) stopped(c MoveComputer) (*VMOwnership, error) {
	own, err := e.own(c)
	if err != nil {
		return nil, err
	}
	if own.State == VMStateActive || own.State == VMStateBooting || own.State == VMStateDegraded {
		return nil, ErrImageBusy
	}
	if up, unknown := e.vmUp(own.VMID); up || unknown {
		return nil, ErrImageBusy
	}
	return own, nil
}

func (e *LocalEndpoint) Checksum(ctx context.Context, c MoveComputer, epoch int64) (string, error) {
	own, err := e.stopped(c)
	if err != nil {
		return "", err
	}
	return e.Images.Checksum(own.VMID)
}

func (e *LocalEndpoint) ReadChunk(ctx context.Context, c MoveComputer, epoch, off int64, n int) ([]byte, bool, int, error) {
	own, err := e.stopped(c)
	if err != nil {
		return nil, false, 0, err
	}
	return e.Images.ReadChunk(own.VMID, off, n)
}

func (e *LocalEndpoint) ImageReceived(ctx context.Context, c MoveComputer, epoch, size int64) (int64, error) {
	return e.Images.Received(c.VMID, epoch, size)
}

func (e *LocalEndpoint) WriteChunk(ctx context.Context, c MoveComputer, epoch, size, off int64, data []byte, hole bool, n int64) error {
	if _, err := e.stopped(c); err != nil {
		return err
	}
	return e.Images.WriteChunk(c.VMID, epoch, size, off, data, hole, n)
}

func (e *LocalEndpoint) FinishImage(ctx context.Context, c MoveComputer, epoch, size int64, sha string) error {
	if _, err := e.stopped(c); err != nil {
		return err
	}
	return e.Images.Finish(c.VMID, epoch, size, sha)
}

// Start boots the computer through the registry: its placement gate admits it
// (placed here, or moving with this site as the target and this start named as
// the mover's) and its own minting binds the credentials to that admission.
// The same rule as a site's: it boots only an image that is present, not
// superseded, and verified for exactly this move's epoch (a restart of the
// host's own image, a rollback, one verified at or before it).
func (e *LocalEndpoint) Start(ctx context.Context, spec StartSpec) error {
	own, err := e.own(spec.Computer)
	if err != nil {
		return err
	}
	e.startMu.Lock()
	defer e.startMu.Unlock()
	img, err := e.Images.Info(own.VMID)
	if err != nil {
		return err
	}
	switch {
	case !img.Present:
		return fmt.Errorf("home holds no data image for the computer")
	case img.Superseded:
		return fmt.Errorf("the data image here is superseded: it was left behind by a move")
	case !spec.Restart && img.Epoch != spec.PlacementEpoch:
		return fmt.Errorf("the data image was verified for placement epoch %d, not %d", img.Epoch, spec.PlacementEpoch)
	case spec.Restart && img.Epoch > spec.PlacementEpoch:
		return fmt.Errorf("the data image was verified for placement epoch %d, above %d", img.Epoch, spec.PlacementEpoch)
	}
	release := e.Registry.AllowMoveStart(spec.Computer.ComputerID, spec.PlacementEpoch)
	defer release()
	if _, err := e.Registry.ResumeVMForDesktop(own.UserID, own.DesktopID); err != nil {
		return err
	}
	// Recorded only for a start that happened: Status.StartedAtMove is what boot
	// recovery trusts. A record that cannot be saved is reported as that, and
	// never as a failed start (the computer runs).
	e.mu.Lock()
	e.started[spec.Computer.ComputerID] = spec.PlacementEpoch
	var werr error
	if e.StateFile != "" {
		werr = writeJSONAtomic(e.StateFile, e.started)
	}
	e.mu.Unlock()
	if werr != nil {
		return fmt.Errorf("%w: %v", ErrStartedNotRecorded, werr)
	}
	return nil
}

// verifyMoveStart is the image rule of a start of this host as the TARGET of a
// move, asked by the gate (checkMoverStart) of whoever starts the computer
// while the row says moving: present, not superseded, verified for exactly this
// epoch.
func (e *LocalEndpoint) verifyMoveStart(computerID string, epoch int64) error {
	own := e.Registry.GetOwnershipByComputerID(computerID)
	if own == nil {
		return fmt.Errorf("home holds no ownership of computer %s", computerID)
	}
	img, err := e.Images.Info(own.VMID)
	switch {
	case err != nil:
		return err
	case !img.Present:
		return fmt.Errorf("home holds no data image for the computer")
	case img.Superseded:
		return fmt.Errorf("the data image here is superseded")
	case img.Epoch != epoch:
		return fmt.Errorf("the data image was verified for placement epoch %d, not %d", img.Epoch, epoch)
	}
	return nil
}

// Stop stops the computer and returns nil only when the registry, the manager
// AND the host's process table agree it is not running (the same proof as a
// site's).
func (e *LocalEndpoint) Stop(ctx context.Context, c MoveComputer, epoch int64) error {
	own, err := e.own(c)
	if err != nil {
		return err
	}
	if err := e.Registry.StopVMForDesktop(own.UserID, own.DesktopID); err != nil {
		return err
	}
	if cur := e.Registry.GetOwnershipByVMID(own.VMID); cur != nil && (cur.State == VMStateActive || cur.State == VMStateBooting || cur.State == VMStateDegraded) {
		return fmt.Errorf("%w: the registry still reads %s", errNotProvenDown, cur.State)
	}
	if up, unknown := e.vmUp(own.VMID); up || unknown {
		return errNotProvenDown
	}
	return nil
}

func (e *LocalEndpoint) Supersede(ctx context.Context, c MoveComputer, epoch int64) error {
	own, err := e.own(c)
	if err != nil {
		return err
	}
	return e.Images.Supersede(own.VMID, epoch)
}

// RegistryComputers finds the computer the mover moves.
func RegistryComputers(r *OwnershipRegistry) func(ctx context.Context, computerID string) (MoveComputer, error) {
	return func(ctx context.Context, computerID string) (MoveComputer, error) {
		own := r.GetOwnershipByComputerID(computerID)
		if own == nil {
			return MoveComputer{}, fmt.Errorf("home holds no ownership of computer %s", computerID)
		}
		cpu, mem := machineShapeForOwnership(own)
		return MoveComputer{ComputerID: ownershipComputerID(own), VMID: own.VMID, OwnerID: own.UserID, DesktopID: own.DesktopID,
			ComputerKind: computerKindForOwnership(own), MachineCPUCount: cpu, MachineMemSizeMib: mem}, nil
	}
}

// RegistryMinter mints, for a remote start, with the registry's gateway and
// corpusd, for the admission the mover names (not the registry's own site).
type RegistryMinter struct{ Registry *OwnershipRegistry }

func (m RegistryMinter) Mint(ctx context.Context, c MoveComputer, bootEpoch int64, adm placement.Admission) (string, string, error) {
	r := m.Registry
	r.mu.RLock()
	gwURL, corpusdURL := r.gatewayURL, r.corpusdURL
	r.mu.RUnlock()
	if gwURL == "" || corpusdURL == "" {
		return "", "", errors.New("home's gateway or corpusd is not configured: nothing can be minted")
	}
	realization := realizationIDFor(c.VMID, bootEpoch)
	gw := issueGatewayTokenAtAdmitted(gwURL, c.VMID, c.ComputerID, adm)
	if gw == "" {
		return "", "", errors.New("the gateway issued no bearer for the admission")
	}
	env := issueComputerCredentialEnvelopeAdmitted(corpusdURL, c.ComputerID, realization, fmt.Sprintf("guest-credential:%s:%d", realization, bootEpoch), adm)
	if env == "" {
		return "", "", errors.New("corpusd issued no credential envelope for the admission")
	}
	return gw, env, nil
}

// HTTPMoveTape reads the tape head through corpusd.
type HTTPMoveTape struct{ Reader HTTPRecoveryHeadReader }

func (t HTTPMoveTape) Head(ctx context.Context, c MoveComputer) (string, error) {
	return t.Reader.CanonicalHead(ctx, c.ComputerID, RecoveryFencingToken{ComputerID: c.ComputerID, OwnerID: c.OwnerID})
}

// FileReceipts keeps one journal-and-receipt file per computer on home:
// <dir>/<computer>.json. The placement row is the authority; this file holds
// what the receipt needs and is rebuilt from the world if lost.
type FileReceipts struct{ Dir string }

func (f FileReceipts) path(computerID string) (string, error) {
	if computerID == "" || filepath.Base(computerID) != computerID || computerID[0] == '.' {
		return "", fmt.Errorf("invalid computer id %q", computerID)
	}
	return filepath.Join(f.Dir, computerID+".json"), nil
}

func (f FileReceipts) Save(r MoveReceipt) error {
	p, err := f.path(r.ComputerID)
	if err != nil {
		return err
	}
	if r.MoveID != "" && (filepath.Base(r.MoveID) != r.MoveID || r.MoveID[0] == '.' || strings.ContainsAny(r.MoveID, `/\`)) {
		return fmt.Errorf("invalid move id %q", r.MoveID)
	}
	if err := os.MkdirAll(f.Dir, 0o750); err != nil {
		return err
	}
	if err := writeJSONAtomic(p, r); err != nil {
		return err
	}
	// The receipt of each move is also kept under its own id, so a second
	// move of the computer (there and back) does not overwrite the first.
	if r.MoveID != "" && (r.Outcome == "moved" || r.Outcome == "rolled_back" || r.Outcome == "stuck") {
		return writeJSONAtomic(filepath.Join(f.Dir, r.ComputerID+"."+r.MoveID+".json"), r)
	}
	return nil
}

func (f FileReceipts) Load(computerID string) (MoveReceipt, bool, error) {
	p, err := f.path(computerID)
	if err != nil {
		return MoveReceipt{}, false, err
	}
	var r MoveReceipt
	if err := readJSON(p, &r); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return MoveReceipt{}, false, nil
		}
		return MoveReceipt{}, false, err
	}
	return r, true, nil
}

// List reads the latest receipt of every computer (the <computer>.json files,
// not the per-move archive <computer>.<move>.json).
func (f FileReceipts) List() ([]MoveReceipt, error) {
	entries, err := os.ReadDir(f.Dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []MoveReceipt
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") || strings.Count(name, ".") != 1 {
			continue
		}
		var rc MoveReceipt
		if err := readJSON(filepath.Join(f.Dir, name), &rc); err != nil {
			return nil, fmt.Errorf("receipt %s: %w", name, err)
		}
		out = append(out, rc)
	}
	return out, nil
}

func (e *LocalEndpoint) MoveAside(ctx context.Context, c MoveComputer, epoch int64) error { return nil }
func (e *LocalEndpoint) Restore(ctx context.Context, c MoveComputer, epoch int64) error   { return nil }
