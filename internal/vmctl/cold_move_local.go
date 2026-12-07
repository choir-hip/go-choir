package vmctl

import (
	"context"
	"errors"
	"fmt"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Home's own host as a MoveEndpoint (the source of the first move, the target of
// the move back): an ADAPTER over the one host-side implementation (host_ops.go,
// rule 1 of the structural assessment). It has no stop, proof of down, floor,
// lock, start or image logic of its own: every method below is a call into the
// HostController the home shares with a site's, whose registry-facing half is
// host_home.go.

// LocalEndpoint is the home's host.
type LocalEndpoint struct {
	Site     string
	Registry *OwnershipRegistry
	Marker   guestPlannedRestartMarker
	// Images is the image store the HostController owns.
	Images *imageStore

	hc   *HostController
	host *homeHost
}

// ErrStartedNotRecorded: the computer started, and the record of it could not be
// saved. The mover treats the target as running.
var _ MoveEndpoint = (*LocalEndpoint)(nil)
var _ warmEndpoint = (*LocalEndpoint)(nil)

// NewLocalEndpoint returns home's host as an endpoint over home's ONE
// HostController (NewHomeHostController). Whoever starts a moving computer on
// this host is held to the image the move brought.
func NewLocalEndpoint(site string, r *OwnershipRegistry, hc *HostController) *LocalEndpoint {
	e := &LocalEndpoint{Site: site, Registry: r, Marker: httpGuestMarker{}, host: &homeHost{r: r}, hc: hc, Images: hc.images}
	r.SetMoveStartVerifier(func(computerID string, epoch int64, sha string) error {
		return e.host.verifyMoveStart(hc, computerID, epoch, sha)
	})
	return e
}

func (e *LocalEndpoint) SiteID() string            { return e.Site }
func (e *LocalEndpoint) MintsOwnCredentials() bool { return true }

func (e *LocalEndpoint) Preflight(ctx context.Context, c MoveComputer, epoch int64, need PreflightNeed) (PreflightResult, error) {
	return e.host.preflight(e.Images.root, need), nil
}

func (e *LocalEndpoint) Status(ctx context.Context, c MoveComputer, epoch int64) (EndpointStatus, error) {
	st := e.hc.Status(c.VMID)
	st.Site = e.Site
	if own := e.host.ownership(c.VMID); own != nil && own.Epoch > st.BootEpoch {
		st.BootEpoch = own.Epoch
	}
	// The mover adds one to the highest boot epoch either host reports. Home
	// reserves an epoch for every start it tries, and a start that is refused
	// after the reservation (a held computer the always-on policy tries) leaves
	// it behind with a credential already issued for it, so the last BOOTED
	// epoch is not enough: report the highest ever reserved. A manager that
	// cannot say makes the status an error; a guess could repeat a number.
	e.Registry.mu.RLock()
	mgr := e.Registry.vmManager
	e.Registry.mu.RUnlock()
	if mgr != nil {
		stored, err := mgr.StoredBootEpoch(c.VMID)
		if err != nil {
			return st, fmt.Errorf("the boot epochs reserved for %s cannot be read: %w", c.VMID, err)
		}
		if stored > st.BootEpoch {
			st.BootEpoch = stored
		}
	}
	return st, nil
}

func (e *LocalEndpoint) QuiesceAndHold(ctx context.Context, c MoveComputer, epoch, moveEpoch int64, allowBusy bool) (ImageInfo, error) {
	return e.hc.QuiesceAndHold(ctx, c.VMID, c.ComputerID, epoch, moveEpoch, allowBusy)
}

func (e *LocalEndpoint) Checksum(ctx context.Context, c MoveComputer, epoch int64) (string, error) {
	return e.hc.Checksum(c.VMID, c.ComputerID, epoch)
}

func (e *LocalEndpoint) ReadChunk(ctx context.Context, c MoveComputer, epoch, off int64, n int) ([]byte, bool, int, error) {
	return e.hc.ReadChunk(c.VMID, c.ComputerID, epoch, off, n)
}

// The warm copy's three calls (cold_move_warm.go): a call into the same
// HostController.
func (e *LocalEndpoint) ReadChunkLive(ctx context.Context, c MoveComputer, epoch, off int64, n int) ([]byte, bool, int, error) {
	return e.hc.ReadChunkLive(c.VMID, c.ComputerID, epoch, off, n)
}

func (e *LocalEndpoint) BlockDigests(ctx context.Context, c MoveComputer, epoch int64, incoming bool, imageEpoch, size, off, length int64, live bool) ([]byte, error) {
	return e.hc.BlockDigests(c.VMID, c.ComputerID, epoch, incoming, imageEpoch, size, off, length, live)
}

func (e *LocalEndpoint) WriteBlocks(ctx context.Context, c MoveComputer, epoch, size int64, blocks []BlockWrite) error {
	return e.hc.WriteBlocks(c.VMID, c.ComputerID, epoch, size, blocks)
}

func (e *LocalEndpoint) ImageReceived(ctx context.Context, c MoveComputer, epoch, size int64) (int64, error) {
	return e.hc.Received(c.VMID, c.ComputerID, epoch, size)
}

func (e *LocalEndpoint) WriteChunk(ctx context.Context, c MoveComputer, epoch, size, off int64, data []byte, hole bool, n int64) error {
	return e.hc.WriteChunk(c.VMID, c.ComputerID, epoch, size, off, data, hole, n)
}

func (e *LocalEndpoint) FinishImage(ctx context.Context, c MoveComputer, epoch, size int64, sha string) error {
	return e.hc.Finish(c.VMID, c.ComputerID, epoch, size, sha)
}

func (e *LocalEndpoint) Start(ctx context.Context, spec StartSpec) error {
	return e.hc.Start(spec, e.host.boot(spec))
}

func (e *LocalEndpoint) Stop(ctx context.Context, c MoveComputer, epoch int64) error {
	return e.hc.Stop(c.VMID, c.ComputerID, epoch)
}

// Live is every VM id home's own process table shows.
func (e *LocalEndpoint) Live(ctx context.Context, c MoveComputer, epoch int64) ([]string, error) {
	return e.hc.LiveVMIDs()
}

// StopFloor is the floor home's host controller holds for the computer.
func (e *LocalEndpoint) StopFloor(computerID string) int64 { return e.hc.StopFloorOf(computerID) }

// StopForRestart is the planned stop of a computer that runs on home itself
// (the switch's stop, switch_stop.go): the one host-side implementation's stop for
// a restart, which leaves no stop floor. The mover's own acts refuse a computer on
// home before they reach it; only StopAllForSwitch calls it.
func (e *LocalEndpoint) StopForRestart(ctx context.Context, c MoveComputer, placementEpoch, bootEpoch int64, target string, allowBusy bool) error {
	// The boot epoch that names the boot is the RUNNING instance's: Status reports
	// the higher of that and the epoch last reserved for the VM (a start that
	// reserved one and failed leaves the stored number above what runs), and a stop
	// by that number would never reach the computer. The caller holds the
	// computer's lock and the hold, so no other boot can intervene.
	if vm := e.host.GetVM(c.VMID); vm != nil && vm.Epoch > 0 {
		bootEpoch = vm.Epoch
	}
	return e.hc.StopForRestart(ctx, c.VMID, c.ComputerID, placementEpoch, bootEpoch, target, allowBusy)
}

func (e *LocalEndpoint) Supersede(ctx context.Context, c MoveComputer, epoch int64) error {
	return e.hc.Supersede(c.VMID, c.ComputerID, epoch)
}

func (e *LocalEndpoint) Restore(ctx context.Context, c MoveComputer, epoch, moveEpoch int64) error {
	return e.hc.Restore(c.VMID, c.ComputerID, epoch, moveEpoch)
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

// ReserveBoot durably reserves, in home's VM manager, a boot epoch of at least
// minimum for a start the mover makes on another host, and answers the epoch
// reserved. Home's own starts reserve through the same manager, so none can
// take the number between the mover's reading and its mint, and the credential
// key made from it is new.
func (m RegistryMinter) ReserveBoot(ctx context.Context, c MoveComputer, minimum int64) (int64, error) {
	m.Registry.mu.RLock()
	mgr := m.Registry.vmManager
	m.Registry.mu.RUnlock()
	if mgr == nil {
		return 0, errors.New("home has no VM manager: no boot epoch can be reserved")
	}
	return mgr.ReserveBootEpoch(c.VMID, minimum)
}

var _ bootReserver = RegistryMinter{}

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
	// The issuer replays a same-key request with the envelope it first issued,
	// whatever admission the replayed request names. The key carries the
	// placement epoch so a start under this epoch can never be handed an
	// envelope issued under another (it was, on 2026-12-05).
	key := fmt.Sprintf("guest-credential:%s:%d:placement-%d", realization, bootEpoch, adm.Epoch)
	env := issueComputerCredentialEnvelopeAdmitted(corpusdURL, c.ComputerID, realization, key, adm)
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
