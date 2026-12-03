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
var ErrStartedNotRecorded = errors.New("the computer started but the record of it was not saved")

var _ MoveEndpoint = (*LocalEndpoint)(nil)

// NewLocalEndpoint returns home's host as an endpoint. The image root is the
// registry's data image state directory.
func NewLocalEndpoint(site string, r *OwnershipRegistry, stateFile string) (*LocalEndpoint, error) {
	e := &LocalEndpoint{Site: site, Registry: r, Marker: httpGuestMarker{}, host: &homeHost{r: r}}
	hc, err := newHostController(HostConfig{
		Label:     site,
		StateDir:  r.DataImageStateDir(),
		StateFile: func() string { return stateFile },
		Host:      func() SiteHost { return e.host },
		Marker:    func() guestPlannedRestartMarker { return e.Marker },
	})
	if err != nil { // a state file that is unreadable: start empty, loudly
		hc, _ = newHostController(HostConfig{Label: site, StateDir: r.DataImageStateDir(), StateFile: func() string { return "" }, Host: func() SiteHost { return e.host }, Marker: func() guestPlannedRestartMarker { return e.Marker }})
	}
	e.hc, e.Images = hc, hc.images
	// Every ordinary start of a computer of this host enters the same gate and
	// honours the same floor; whoever starts a moving computer here is held to the
	// image the move brought.
	r.SetHostGuard(hc.BeginOrdinaryStart)
	r.SetMoveStartVerifier(func(computerID string, epoch int64) error { return e.host.verifyMoveStart(hc, computerID, epoch) })
	return e, nil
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
	return st, nil
}

func (e *LocalEndpoint) Quiesce(ctx context.Context, c MoveComputer, epoch int64, allowBusy bool) (ImageInfo, error) {
	return e.hc.Quiesce(ctx, c.VMID, c.ComputerID, epoch, allowBusy)
}

func (e *LocalEndpoint) Checksum(ctx context.Context, c MoveComputer, epoch int64) (string, error) {
	return e.hc.Checksum(c.VMID, c.ComputerID, epoch)
}

func (e *LocalEndpoint) ReadChunk(ctx context.Context, c MoveComputer, epoch, off int64, n int) ([]byte, bool, int, error) {
	return e.hc.ReadChunk(c.VMID, c.ComputerID, epoch, off, n)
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

func (e *LocalEndpoint) Supersede(ctx context.Context, c MoveComputer, epoch int64) error {
	return e.hc.Supersede(c.VMID, c.ComputerID, epoch)
}

func (e *LocalEndpoint) MoveAside(ctx context.Context, c MoveComputer, epoch int64) error {
	return e.hc.MoveAside(c.VMID, c.ComputerID, epoch)
}

func (e *LocalEndpoint) Restore(ctx context.Context, c MoveComputer, epoch int64) error {
	return e.hc.Restore(c.VMID, c.ComputerID, epoch)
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
