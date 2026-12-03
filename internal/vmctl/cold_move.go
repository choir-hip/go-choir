package vmctl

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The cold move (station M5, docs/design/multi-host-2026-12-02.md, section 3
// and the M5 brief): a computer's realization is replaced by one on another
// site. The home's vmctl drives it; every site, home's own host included, is a
// MoveEndpoint.
//
//	a  preflight        target active, room, release, fence ready (no state)
//	b  quiesce          the source stops cleanly; head and image checksum taken
//	c  mark moving      placements: moving, target T. This BUMPS the epoch and
//	                    fences the source (BumpEpochFenced); the proxy holds
//	d  route lag        wait placement.RouteLagBound from the write
//	e  copy             the image, in chunks, resumable; verified by SHA-256
//	f  start            on T at the moving epoch, credentials minted for that
//	                    admission, cold boot; healthy before it counts
//	g  complete         placed on T at the SAME epoch (Store.CompleteMove);
//	                    the proxy releases what it held
//	h  supersede        the source's image kept, read-only, marked
//	i  receipt          continuity receipt
//
// Where the state lives. The record of a move is the placement row: `moving`,
// the source site, the target and the epoch the move bumped it to, with the
// move's id in its reason. Nothing else is authority. A journal file on home
// holds what the receipt needs (the head and checksum from before) and is
// rebuilt from the world if it is lost. Every step observes the world before
// it acts, so each is idempotent, and resuming is just calling Move again.
//
// How a move ends, decided from the row alone.
//   - placed on the target at the move's epoch: done; nothing to undo.
//   - moving: forward if the target already runs the computer healthily at
//     that epoch (it may have appended; undoing would diverge), otherwise
//     ROLLBACK: the source's image is intact until step h, so the row is
//     written back to `placed` on the source at a NEW, higher epoch (which
//     fences anything the target started), and the source is restarted.
//   - a rollback that cannot be written leaves the row `moving`, the journal
//     `stuck`, and the proxy answers the typed 503 after its hold; nothing is
//     lost and nothing is silent.

// Step names, in order; also what a test's crash hook is called with.
const (
	StepPreflight  = "preflight"
	StepQuiesce    = "quiesce"
	StepMarkMoving = "mark_moving"
	StepRouteLag   = "route_lag"
	StepCopy       = "copy"
	StepStart      = "start"
	StepComplete   = "complete"
	StepSupersede  = "supersede"
	StepReceipt    = "receipt"
)

// MoveSteps lists the steps in order.
var MoveSteps = []string{StepPreflight, StepQuiesce, StepMarkMoving, StepRouteLag, StepCopy, StepStart, StepComplete, StepSupersede, StepReceipt}

var (
	// ErrMoveInFlight: another move of the computer is running or recorded.
	ErrMoveInFlight = errors.New("a move of this computer is already in flight")
	// ErrAlreadyPlaced: the computer is already on the target.
	ErrAlreadyPlaced = errors.New("the computer is already placed on the target site")
	// ErrComputerBusy: the guest refused the planned restart (it is working).
	ErrComputerBusy = errors.New("the computer is busy; the move waits for it to be idle")
	// ErrPreflight: the target cannot take the computer.
	ErrPreflight = errors.New("the target site cannot take the computer")
)

// MoveComputer is what the mover needs to know of a computer.
type MoveComputer struct {
	ComputerID        string `json:"computer_id"`
	VMID              string `json:"vm_id"`
	OwnerID           string `json:"owner_id"`
	DesktopID         string `json:"desktop_id"`
	ComputerKind      string `json:"computer_kind"`
	MachineCPUCount   int    `json:"cpu"`
	MachineMemSizeMib int    `json:"mem_mib"`
	WarmnessClass     string `json:"warmness_class,omitempty"`
}

// ImageInfo describes a computer's live data image on one site.
type ImageInfo struct {
	Present           bool   `json:"present"`
	Size              int64  `json:"size"`
	SHA256            string `json:"sha256,omitempty"` // of the image as verified on arrival
	Epoch             int64  `json:"epoch,omitempty"`  // the move that brought it
	Superseded        bool   `json:"superseded,omitempty"`
	SupersededAtEpoch int64  `json:"superseded_at_epoch,omitempty"`
}

// EndpointStatus is what a site says about a computer.
type EndpointStatus struct {
	Site    string `json:"site"`
	Running bool   `json:"running"`
	// Unknown: the site cannot say whether the VM is up (its process table is
	// unreadable, or a process runs that it does not track). "Not running" is
	// believed only when Unknown is false.
	Unknown       bool      `json:"unknown,omitempty"`
	Healthy       bool      `json:"healthy"`
	BootEpoch     int64     `json:"boot_epoch"`
	StartedAtMove int64     `json:"started_at_placement_epoch"` // the placement epoch it was started under
	Image         ImageInfo `json:"image"`
	GuestRelease  string    `json:"guest_release,omitempty"`
	// GuestAddress is the address the running guest has on the site's own
	// network: what its relay sees as the source of the guest's calls. Home
	// binds (site, address) to the computer from it (station R1,
	// placement.SiteGuest), so a relayed guest is known by that pair and not by
	// an address alone.
	GuestAddress string `json:"guest_address,omitempty"`
}

// PreflightNeed is what a computer needs of a target.
type PreflightNeed struct {
	VMID         string `json:"vm_id"`
	DiskBytes    int64  `json:"disk_bytes"`
	MemMiB       int    `json:"mem_mib"`
	GuestRelease string `json:"guest_release,omitempty"`
}

// PreflightResult is the target's answer. Reasons is why not, if not OK.
type PreflightResult struct {
	OK           bool     `json:"ok"`
	Reasons      []string `json:"reasons,omitempty"`
	GuestRelease string   `json:"guest_release,omitempty"`
}

// StartSpec is what a target needs to cold boot the computer.
type StartSpec struct {
	Computer       MoveComputer `json:"computer"`
	PlacementEpoch int64        `json:"placement_epoch"`
	Site           string       `json:"site"`
	BootEpoch      int64        `json:"boot_epoch"`
	RealizationID  string       `json:"realization_id"`
	GuestRelease   string       `json:"guest_release,omitempty"`
	// Restart is a rollback's start of the image the site already held, not
	// the start of one that arrived for this epoch.
	Restart bool `json:"restart,omitempty"`
	// Minted by home for exactly this admission; empty for home's own host,
	// which mints through its registry.
	GatewayToken               string `json:"gateway_token,omitempty"`
	ComputerCredentialEnvelope string `json:"computer_credential_envelope,omitempty"`
}

// MoveEndpoint is one site as the mover sees it: home's own host, or a site's
// vmctl over the tunnel.
type MoveEndpoint interface {
	SiteID() string
	// MintsOwnCredentials is true for home's own host, whose start mints
	// through the registry and its placement gate.
	MintsOwnCredentials() bool
	Preflight(ctx context.Context, c MoveComputer, placementEpoch int64, need PreflightNeed) (PreflightResult, error)
	Status(ctx context.Context, c MoveComputer, placementEpoch int64) (EndpointStatus, error)
	// Quiesce stops the computer cleanly (idempotent: a stopped computer is
	// quiesced) and returns its image. A busy guest is ErrComputerBusy unless
	// allowBusy.
	Quiesce(ctx context.Context, c MoveComputer, placementEpoch int64, allowBusy bool) (ImageInfo, error)
	Checksum(ctx context.Context, c MoveComputer, placementEpoch int64) (string, error)
	ReadChunk(ctx context.Context, c MoveComputer, placementEpoch, off int64, n int) (data []byte, hole bool, length int, err error)
	// ImageReceived is how much of the incoming image of this epoch and size
	// the endpoint holds (a copy resumes there).
	ImageReceived(ctx context.Context, c MoveComputer, placementEpoch, size int64) (int64, error)
	WriteChunk(ctx context.Context, c MoveComputer, placementEpoch, size, off int64, data []byte, hole bool, n int64) error
	// FinishImage verifies the checksum and makes the image live;
	// ErrChecksumMismatch when it differs (the partial image is discarded).
	FinishImage(ctx context.Context, c MoveComputer, placementEpoch, size int64, sha string) error
	Start(ctx context.Context, spec StartSpec) error
	// Stop returns nil only when the computer is PROVEN not running on the
	// endpoint, and (on a site) after the endpoint has recorded that nothing at
	// this epoch or below will start there again. An endpoint that cannot prove
	// it returns an error: "not known to be running" is not "stopped".
	Stop(ctx context.Context, c MoveComputer, placementEpoch int64) error
	Supersede(ctx context.Context, c MoveComputer, placementEpoch int64) error
}

// MoveTape reads the tape head of a computer.
type MoveTape interface {
	Head(ctx context.Context, c MoveComputer) (string, error)
}

// CredentialMinter mints, at home, the credentials a remote start carries.
type CredentialMinter interface {
	Mint(ctx context.Context, c MoveComputer, bootEpoch int64, adm placement.Admission) (gatewayToken, envelope string, err error)
}

// MoveRequest is an operator's request.
type MoveRequest struct {
	ComputerID   string
	TargetSite   string
	AllowBusy    bool // the owner's explicit act: move a busy computer
	GuestRelease string
}

// StepTiming is one step's wall time.
type StepTiming struct {
	Step      string    `json:"step"`
	StartedAt time.Time `json:"started_at"`
	Millis    int64     `json:"millis"`
	Detail    string    `json:"detail,omitempty"`
}

// MoveReceipt is the continuity receipt: what was before, what is after, and
// how long it took. For a rolled-back move it says so and carries the epochs.
type MoveReceipt struct {
	MoveID     string `json:"move_id"`
	ComputerID string `json:"computer_id"`
	Source     string `json:"source_site"`
	Target     string `json:"target_site"`
	Outcome    string `json:"outcome"` // moved | rolled_back | stuck | in_progress
	Error      string `json:"error,omitempty"`
	// StuckKind says why a stuck move is stuck, for the resolver and the
	// operator: target_unproven (row moving), ack_pending (row placed on the
	// source, the gateway has not acknowledged, source down), source_down (row
	// placed on the source, the source could not be proven down to restart).
	StuckKind string `json:"stuck_kind,omitempty"`

	EpochBefore int64 `json:"epoch_before"`
	EpochMoving int64 `json:"epoch_moving"`
	EpochFinal  int64 `json:"epoch_final"`

	HeadBefore string `json:"tape_head_before"`
	HeadAfter  string `json:"tape_head_after,omitempty"`

	ImageBytes        int64  `json:"image_bytes"`
	ImageSHA256Source string `json:"image_sha256_source"`
	ImageSHA256Target string `json:"image_sha256_target,omitempty"`

	TargetBootEpoch int64        `json:"target_boot_epoch,omitempty"`
	Steps           []StepTiming `json:"steps"`
	// Warnings are what went wrong after the move was done (it is not undone).
	Warnings   []string  `json:"warnings,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
	// PausedMillis is from the row saying moving to the row saying placed on
	// the target: how long the proxy held.
	PausedMillis int64 `json:"paused_millis,omitempty"`
}

// ReceiptSink keeps the journal and the receipt of a move.
type ReceiptSink interface {
	Save(r MoveReceipt) error
	Load(computerID string) (MoveReceipt, bool, error)
	// List is the latest receipt of every computer.
	List() ([]MoveReceipt, error)
}

// completePendingError: the completion could not be written and the target is
// running (or cannot say); the move stays, stuck, with the target up.
type completePendingError struct{ err error }

func (e *completePendingError) Error() string {
	return "the completion cannot be written and the target runs the computer: " + e.err.Error()
}
func (e *completePendingError) Unwrap() error { return e.err }

// MoveFailure is a move that did not complete. RolledBack says the computer is
// back on its source at a higher epoch; Stuck says the row still reads moving.
type MoveFailure struct {
	Step       string
	Err        error
	RolledBack bool
	Stuck      bool
}

func (e *MoveFailure) Error() string {
	switch {
	case e.Stuck:
		return fmt.Sprintf("move failed at %s and could not be rolled back (the placement still reads moving): %v", e.Step, e.Err)
	case e.RolledBack:
		return fmt.Sprintf("move failed at %s and was rolled back to the source: %v", e.Step, e.Err)
	}
	return fmt.Sprintf("move failed at %s: %v", e.Step, e.Err)
}
func (e *MoveFailure) Unwrap() error { return e.Err }

// Mover is the home's driver of cold moves.
type Mover struct {
	Store     *placement.Store
	Fence     *FenceClient
	Endpoints func(siteID string) (MoveEndpoint, error)
	Tape      MoveTape
	Minter    CredentialMinter
	Receipts  ReceiptSink
	Computer  func(ctx context.Context, computerID string) (MoveComputer, error)

	// RouteLag is the wait after `moving` is written (placement.RouteLagBound).
	RouteLag time.Duration
	// HealthDeadline bounds the wait for the target's guest to be healthy.
	HealthDeadline time.Duration
	// RecoverDeadline bounds how long boot recovery waits for a target it
	// cannot read or that is still booting; past it the move is `stuck`, never
	// rolled back on a guess.
	RecoverDeadline time.Duration
	// ResolveDeadline bounds one periodic attempt per computer (default 30 s).
	ResolveDeadline time.Duration
	// SettleInterval is the pause between the two quiet samples of the quiesce.
	SettleInterval time.Duration
	Sleep          func(ctx context.Context, d time.Duration) error
	Now            func() time.Time
	Logf           func(format string, args ...any)

	// hook is a test's crash: called after each step completes; a non-nil
	// error ends the call as a crash would (no rollback, no cleanup).
	hook func(step string) error

	mu       sync.Mutex
	inflight map[string]bool
}

var errCrashed = errors.New("simulated crash")

func (m *Mover) logf(format string, args ...any) {
	if m.Logf != nil {
		m.Logf(format, args...)
		return
	}
	log.Printf("vmctl: cold move: "+format, args...)
}

func (m *Mover) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Mover) sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	if m.Sleep != nil {
		return m.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (m *Mover) begin(computerID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.inflight == nil {
		m.inflight = make(map[string]bool)
	}
	if m.inflight[computerID] {
		return false
	}
	m.inflight[computerID] = true
	return true
}

func (m *Mover) end(computerID string) {
	m.mu.Lock()
	delete(m.inflight, computerID)
	m.mu.Unlock()
}

// moveRun is one call's working state.
type moveRun struct {
	m        *Mover
	c        MoveComputer
	req      MoveRequest
	src, dst MoveEndpoint
	rc       MoveReceipt
	row      placement.Placement // the row as this run last wrote or read it
	crashed  bool
}

func newMoveID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func moveIDOf(reason string) string {
	const p = "move:"
	if len(reason) > len(p) && reason[:len(p)] == p {
		id := reason[len(p):]
		for i := range id {
			if id[i] == ' ' {
				return id[:i]
			}
		}
		return id
	}
	return ""
}

// Move performs or resumes the move of req.ComputerID to req.TargetSite. It
// returns the receipt of a completed move, ErrAlreadyPlaced when there is
// nothing to do, ErrMoveInFlight when another move holds the computer, and a
// *MoveFailure when it did not complete.
func (m *Mover) Move(ctx context.Context, req MoveRequest) (MoveReceipt, error) {
	if req.ComputerID == "" || req.TargetSite == "" {
		return MoveReceipt{}, fmt.Errorf("a computer and a target site are required")
	}
	if !m.begin(req.ComputerID) {
		return MoveReceipt{}, ErrMoveInFlight
	}
	defer m.end(req.ComputerID)

	p, err := m.Store.Get(ctx, req.ComputerID)
	if err != nil {
		return MoveReceipt{}, fmt.Errorf("read placement: %w", err)
	}
	c, err := m.Computer(ctx, req.ComputerID)
	if err != nil {
		return MoveReceipt{}, fmt.Errorf("find computer: %w", err)
	}
	run := &moveRun{m: m, c: c, req: req, row: p}
	switch p.State {
	case placement.StatePlaced:
		if p.SiteID == req.TargetSite {
			return MoveReceipt{}, ErrAlreadyPlaced // a move to where it is is not a move
		}
		if _, err := m.Store.Site(ctx, req.TargetSite); err != nil {
			return MoveReceipt{}, fmt.Errorf("%w: target site %q: %v", ErrPreflight, req.TargetSite, err)
		}
		return run.fresh(ctx)
	case placement.StateMoving:
		if p.TargetSiteID == "" {
			return MoveReceipt{}, fmt.Errorf("the placement of %s reads moving with no target (a row from before the move had one): resolve it by hand", p.ComputerID)
		}
		if p.TargetSiteID != req.TargetSite {
			return MoveReceipt{}, ErrMoveInFlight
		}
		return run.resume(ctx)
	}
	return MoveReceipt{}, fmt.Errorf("the placement is %s: no move", p.State)
}

func (r *moveRun) endpoints(source, target string) error {
	var err error
	if r.src, err = r.m.Endpoints(source); err != nil {
		return fmt.Errorf("source site %s: %w", source, err)
	}
	if r.dst, err = r.m.Endpoints(target); err != nil {
		return fmt.Errorf("target site %s: %w", target, err)
	}
	return nil
}

// step runs fn as a timed, recorded step and then the crash hook.
func (r *moveRun) step(name string, fn func() (string, error)) error {
	started := r.m.now()
	detail, err := fn()
	r.rc.Steps = append(r.rc.Steps, StepTiming{Step: name, StartedAt: started, Millis: r.m.now().Sub(started).Milliseconds(), Detail: detail})
	if err != nil {
		return err
	}
	r.save("in_progress")
	if r.m.hook != nil {
		if herr := r.m.hook(name); herr != nil {
			r.crashed = true
			return herr
		}
	}
	return nil
}

func (r *moveRun) save(outcome string) {
	r.rc.Outcome = outcome
	if r.m.Receipts != nil {
		if err := r.m.Receipts.Save(r.rc); err != nil {
			r.m.logf("receipt journal for %s not saved: %v", r.c.ComputerID, err)
		}
	}
}

// fresh is a move from `placed`: steps a to c, then the rest.
func (r *moveRun) fresh(ctx context.Context) (MoveReceipt, error) {
	m := r.m
	p := r.row
	if err := r.endpoints(p.SiteID, r.req.TargetSite); err != nil {
		return MoveReceipt{}, err
	}
	r.rc = MoveReceipt{MoveID: newMoveID(), ComputerID: r.c.ComputerID, Source: p.SiteID, Target: r.req.TargetSite,
		EpochBefore: p.Epoch, StartedAt: m.now()}

	// a: preflight. Nothing has changed; a refusal here changes nothing.
	var srcImage ImageInfo
	if err := r.step(StepPreflight, func() (string, error) {
		site, err := m.Store.Site(ctx, r.req.TargetSite)
		if err != nil {
			return "", fmt.Errorf("%w: target site: %v", ErrPreflight, err)
		}
		if site.State != placement.SiteActive {
			return "", fmt.Errorf("%w: site %s is %s", ErrPreflight, site.ID, site.State)
		}
		if err := m.Fence.Ready(ctx); err != nil {
			return "", err
		}
		st, err := r.src.Status(ctx, r.c, r.row.Epoch)
		if err != nil {
			return "", fmt.Errorf("source status: %w", err)
		}
		srcImage = st.Image
		if !srcImage.Present {
			return "", fmt.Errorf("%w: the source holds no data image", ErrPreflight)
		}
		res, err := r.dst.Preflight(ctx, r.c, p.Epoch, PreflightNeed{VMID: r.c.VMID, DiskBytes: srcImage.Size, MemMiB: r.c.MachineMemSizeMib, GuestRelease: r.req.GuestRelease})
		if err != nil {
			return "", fmt.Errorf("target preflight: %w", err)
		}
		if !res.OK {
			return "", fmt.Errorf("%w: %v", ErrPreflight, res.Reasons)
		}
		return "", nil
	}); err != nil {
		return r.fail(ctx, StepPreflight, err, false)
	}

	// b: quiesce the source, settle the head, checksum the image.
	if err := r.step(StepQuiesce, func() (string, error) {
		img, err := r.src.Quiesce(ctx, r.c, p.Epoch, r.req.AllowBusy)
		if err != nil {
			return "", err
		}
		r.rc.ImageBytes = img.Size
		// Settle: two samples of the image checksum and the tape head, taken
		// apart, must agree. A flush that lands after the guest was stopped, or
		// an append still in flight, shows as a difference and is waited out,
		// so no acknowledged pre-stop write is left out of the copy.
		var sha, head string
		for attempt := 0; ; attempt++ {
			s1, err := r.src.Checksum(ctx, r.c, p.Epoch)
			if err != nil {
				return "", fmt.Errorf("checksum source image: %w", err)
			}
			h1, err := m.Tape.Head(ctx, r.c)
			if err != nil {
				return "", fmt.Errorf("read tape head: %w", err)
			}
			if attempt > 0 && s1 == sha && h1 == head {
				break
			}
			if attempt >= 5 {
				return "", fmt.Errorf("the source image and the tape head did not settle in %d samples", attempt+1)
			}
			sha, head = s1, h1
			if err := m.sleep(ctx, m.settleInterval()); err != nil {
				return "", err
			}
		}
		r.rc.ImageSHA256Source, r.rc.HeadBefore = sha, head
		return "", nil
	}); err != nil {
		return r.fail(ctx, StepQuiesce, err, true)
	}

	// c: mark moving (bumps the epoch, fences the source, the proxy holds).
	if err := r.step(StepMarkMoving, func() (string, error) {
		moving, err := BumpEpochFenced(ctx, m.Store, m.Fence, p.ComputerID, p.Epoch, p.SiteID, placement.StateMoving, r.req.TargetSite, "move:"+r.rc.MoveID)
		if err != nil && !errors.Is(err, ErrFenceNotAcknowledged) {
			return "", err
		}
		r.row = moving
		r.rc.EpochMoving = moving.Epoch
		if err != nil {
			// The row is written; the gateway has not acknowledged. Ask again.
			if err := m.Fence.FenceAndAwaitAck(ctx, moving); err != nil {
				return "", err
			}
		}
		return "", nil
	}); err != nil {
		// A row that was not written is as it was: put the source back up.
		return r.fail(ctx, StepMarkMoving, err, r.row.State != placement.StateMoving)
	}
	return r.forward(ctx)
}

// resume continues a move whose row says moving, from what the world shows.
func (r *moveRun) resume(ctx context.Context) (MoveReceipt, error) {
	m := r.m
	p := r.row
	if err := r.endpoints(p.SiteID, p.TargetSiteID); err != nil {
		return MoveReceipt{}, err
	}
	r.rc = MoveReceipt{MoveID: moveIDOf(p.Reason), ComputerID: r.c.ComputerID, Source: p.SiteID, Target: p.TargetSiteID,
		EpochBefore: p.Epoch - 1, EpochMoving: p.Epoch, StartedAt: m.now()}
	if prev, ok, _ := m.receiptsLoad(r.c.ComputerID); ok && prev.MoveID == r.rc.MoveID {
		r.rc = prev
	}
	if r.rc.MoveID == "" {
		r.rc.MoveID = newMoveID()
	}
	// The target is read first. A target that runs the computer healthily at
	// this epoch is never undone because the source, or a lost journal, cannot
	// be read: that path goes straight to the completion.
	if st, err := r.dst.Status(ctx, r.c, p.Epoch); err == nil && r.targetRunning(st, p) {
		return r.forward(ctx)
	}
	// The source's image is re-derived when the journal lacks it.
	if r.rc.ImageSHA256Source == "" {
		sha, err := r.src.Checksum(ctx, r.c, p.Epoch)
		if err != nil {
			return r.fail(ctx, StepQuiesce, fmt.Errorf("checksum source image: %w", err), false)
		}
		r.rc.ImageSHA256Source = sha
	}
	return r.forward(ctx)
}

func (m *Mover) receiptsLoad(computerID string) (MoveReceipt, bool, error) {
	if m.Receipts == nil {
		return MoveReceipt{}, false, nil
	}
	return m.Receipts.Load(computerID)
}

// forward is steps d to i, for a row that says moving.
func (r *moveRun) forward(ctx context.Context) (MoveReceipt, error) {
	m := r.m
	p := r.row
	size := r.rc.ImageBytes

	// A target that already runs the computer healthily at this epoch has
	// passed d to f (a resume after a crash between f and g). Its image is
	// checked against what the source sent before the move is completed on its
	// word: running and healthy is not the same as the right image.
	if st, err := r.dst.Status(ctx, r.c, p.Epoch); err == nil && r.targetRunning(st, p) {
		if size == 0 {
			size = st.Image.Size
			r.rc.ImageBytes = size
		}
		if err := r.verifyTargetImage(ctx, st, p, size); err != nil {
			return r.fail(ctx, StepStart, err, false)
		}
		r.rc.TargetBootEpoch = st.BootEpoch
	} else {
		if size == 0 {
			st, err := r.src.Status(ctx, r.c, p.Epoch)
			if err != nil {
				return r.fail(ctx, StepCopy, err, false)
			}
			size = st.Image.Size
			r.rc.ImageBytes = size
		}
		// d: route lag, counted from the write of the row.
		if err := r.step(StepRouteLag, func() (string, error) {
			return "", m.sleep(ctx, m.routeLag()-m.now().Sub(p.UpdatedAt))
		}); err != nil {
			return r.fail(ctx, StepRouteLag, err, false)
		}
		// e: copy.
		if err := r.step(StepCopy, func() (string, error) { return r.copyImage(ctx, p.Epoch, size) }); err != nil {
			return r.fail(ctx, StepCopy, err, false)
		}
		// f: start on the target, then health.
		if err := r.step(StepStart, func() (string, error) { return r.startTarget(ctx, p) }); err != nil {
			return r.fail(ctx, StepStart, err, false)
		}
	}

	// g: complete (placed on the target at the same epoch), push to the gateway.
	//
	// THE RULE, stated once: a move is rolled back only while the target is
	// PROVEN never started or down at this epoch. A completion that fails (a store
	// blip, a stale read) with a target that runs, or that cannot say, is retried
	// (bounded) and then left stuck with the target running: rolling it back would
	// stop a guest that was healthy at the epoch and discard what it wrote.
	var done placement.Placement
	if err := r.step(StepComplete, func() (string, error) {
		var last error
		for attempt := 0; attempt < 5; attempt++ {
			done, last = m.Store.CompleteMove(ctx, p.ComputerID, p.Epoch, p.TargetSiteID, "move:"+r.rc.MoveID+" done")
			if last == nil {
				r.row = done
				r.rc.EpochFinal = done.Epoch
				r.rc.PausedMillis = m.now().Sub(p.UpdatedAt).Milliseconds()
				if err := m.Fence.FenceAndAwaitAck(ctx, done); err != nil {
					// The epoch is unchanged and the gateway holds it; the state is
					// refreshed by its own reload. Say so and go on.
					m.logf("gateway not told the move is complete (it reloads placements itself): %v", err)
				}
				return "", nil
			}
			if st, serr := r.dst.Status(ctx, r.c, p.Epoch); serr == nil && !st.Running && !st.Unknown {
				return "", last // the target is down: this is an ordinary failure
			}
			if err := m.sleep(ctx, time.Duration(attempt+1)*time.Second); err != nil {
				return "", err
			}
		}
		return "", &completePendingError{err: last}
	}); err != nil {
		var pending *completePendingError
		if errors.As(err, &pending) {
			r.rc.Error = fmt.Sprintf("%s: %v", StepComplete, err)
			r.markStuckKind("complete_pending", err)
			return MoveReceipt{}, &MoveFailure{Step: StepComplete, Err: err, Stuck: true}
		}
		return r.fail(ctx, StepComplete, err, false)
	}

	// From here the move is done; the rest is bookkeeping and cannot undo it.
	if err := r.step(StepSupersede, func() (string, error) { return "", r.src.Supersede(ctx, r.c, p.Epoch) }); err != nil {
		if r.crashed {
			return MoveReceipt{}, err
		}
		// The move is done and stays done; the image left behind is not marked.
		// Say so in the receipt, where the operator reads it.
		r.rc.Warnings = append(r.rc.Warnings, "the source image was not marked superseded: "+err.Error())
		m.logf("source image of %s not marked superseded: %v", r.c.ComputerID, err)
	}
	if err := r.step(StepReceipt, func() (string, error) {
		var err error
		if st, serr := r.dst.Status(ctx, r.c, r.row.Epoch); serr == nil {
			r.rc.ImageSHA256Target = st.Image.SHA256
			r.rc.TargetBootEpoch = st.BootEpoch
		}
		if r.rc.HeadAfter, err = m.Tape.Head(ctx, r.c); err != nil {
			m.logf("tape head after the move of %s not read: %v", r.c.ComputerID, err)
		}
		r.rc.FinishedAt = m.now()
		return "", nil
	}); err != nil {
		return MoveReceipt{}, err
	}
	r.save("moved")
	return r.rc, nil
}

func (m *Mover) settleInterval() time.Duration {
	if m.SettleInterval > 0 {
		return m.SettleInterval
	}
	return 2 * time.Second
}

func (m *Mover) recoverDeadline() time.Duration {
	if m.RecoverDeadline > 0 {
		return m.RecoverDeadline
	}
	return 5 * time.Minute
}

func (m *Mover) routeLag() time.Duration {
	if m.RouteLag > 0 {
		return m.RouteLag
	}
	return placement.RouteLagBound
}

// targetRunning is a target that runs the computer healthily under this very
// move's epoch, and can say so.
func (r *moveRun) targetRunning(st EndpointStatus, p placement.Placement) bool {
	return st.Running && st.Healthy && !st.Unknown && st.StartedAtMove == p.Epoch
}

// verifyTargetImage checks that the image the target runs is the one this move
// sent: present, not superseded, verified for this epoch, of the size, and with
// the checksum of the source's image when that is known (the journal's, or the
// source's own, read now if the journal is lost and the source can be read).
func (r *moveRun) verifyTargetImage(ctx context.Context, st EndpointStatus, p placement.Placement, size int64) error {
	img := st.Image
	if !img.Present || img.Superseded || img.Epoch != p.Epoch || (size > 0 && img.Size != size) || img.SHA256 == "" {
		return fmt.Errorf("the image on the target is not this move's (present %v, superseded %v, epoch %d, size %d)", img.Present, img.Superseded, img.Epoch, img.Size)
	}
	want := r.rc.ImageSHA256Source
	if want == "" {
		if sha, err := r.src.Checksum(ctx, r.c, p.Epoch); err == nil {
			want, r.rc.ImageSHA256Source = sha, sha
		} else {
			r.rc.Warnings = append(r.rc.Warnings, "the source image could not be read to compare with the target's: "+err.Error())
			return nil // the target's image was verified by checksum on arrival, for this epoch
		}
	}
	if img.SHA256 != want {
		return fmt.Errorf("the image on the target (%s) is not the source's (%s)", img.SHA256, want)
	}
	return nil
}

// copyImage copies the image in chunks, from where the target says it is. The
// chunk loop is the only place that moves bytes; it logs its progress.
func (r *moveRun) copyImage(ctx context.Context, epoch, size int64) (string, error) {
	have, err := r.dst.ImageReceived(ctx, r.c, epoch, size)
	if err != nil {
		return "", fmt.Errorf("target image state: %w", err)
	}
	if st, serr := r.dst.Status(ctx, r.c, r.row.Epoch); serr == nil && st.Image.Present && st.Image.Epoch == epoch && st.Image.SHA256 == r.rc.ImageSHA256Source && st.Image.Size == size {
		return "image already verified on the target", nil // a resume after the copy
	}
	// The source must still be at rest and unchanged: between the quiesce and
	// the row saying moving a request could have woken it, and after the row
	// says moving the gate refuses every start there, so this is final.
	if _, err := r.src.Quiesce(ctx, r.c, r.row.Epoch, true); err != nil {
		return "", fmt.Errorf("re-quiesce the source: %w", err)
	}
	if now, err := r.src.Checksum(ctx, r.c, r.row.Epoch); err != nil {
		return "", fmt.Errorf("checksum the source again: %w", err)
	} else if r.rc.ImageSHA256Source != "" && now != r.rc.ImageSHA256Source {
		return "", fmt.Errorf("the source image changed after the quiesce")
	}
	resumed := have
	lastLog := r.m.now()
	for off := have; off < size; {
		n := MoveChunkSize
		if rest := size - off; rest < int64(n) {
			n = int(rest)
		}
		data, hole, length, err := r.src.ReadChunk(ctx, r.c, epoch, off, n)
		if err != nil {
			return "", fmt.Errorf("read source at %d: %w", off, err)
		}
		if length == 0 {
			return "", fmt.Errorf("source image ends at %d, expected %d bytes", off, size)
		}
		if err := r.dst.WriteChunk(ctx, r.c, epoch, size, off, data, hole, int64(length)); err != nil {
			return "", fmt.Errorf("write target at %d: %w", off, err)
		}
		off += int64(length)
		if r.m.now().Sub(lastLog) > 10*time.Second {
			r.m.logf("copy of %s: %d of %d bytes (%d%%)", r.c.ComputerID, off, size, off*100/size)
			lastLog = r.m.now()
		}
	}
	if err := r.dst.FinishImage(ctx, r.c, epoch, size, r.rc.ImageSHA256Source); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d bytes, resumed from %d", size, resumed), nil
}

// startTarget cold boots the computer on the target at the row's epoch and
// waits for its guest to be healthy.
func (r *moveRun) startTarget(ctx context.Context, p placement.Placement) (string, error) {
	m := r.m
	// The row must still be this move's: a start is admitted against it.
	cur, err := m.Store.Get(ctx, p.ComputerID)
	if err != nil {
		return "", err
	}
	if cur.State != placement.StateMoving || cur.Epoch != p.Epoch || cur.TargetSiteID != p.TargetSiteID {
		return "", fmt.Errorf("the placement is no longer this move's (%s, epoch %d)", cur.State, cur.Epoch)
	}
	if err := placement.CheckStart(cur, p.TargetSiteID); err != nil {
		return "", err
	}
	st, err := r.dst.Status(ctx, r.c, r.row.Epoch)
	if err != nil {
		return "", fmt.Errorf("target status: %w", err)
	}
	// A start happens only on a target PROVEN not running. A target that cannot
	// say, or that runs the computer under another epoch, gets no second VM.
	switch {
	case st.Unknown:
		return "", fmt.Errorf("the target %s cannot say whether it already runs the computer: no start", p.TargetSiteID)
	case st.Running && st.StartedAtMove != p.Epoch:
		return "", fmt.Errorf("the target %s runs the computer under placement epoch %d, not %d: no start", p.TargetSiteID, st.StartedAtMove, p.Epoch)
	}
	if !st.Running {
		srcSt, err := r.src.Status(ctx, r.c, r.row.Epoch)
		if err != nil {
			return "", fmt.Errorf("source status: %w", err)
		}
		boot := st.BootEpoch
		if srcSt.BootEpoch > boot {
			boot = srcSt.BootEpoch
		}
		boot++
		spec := StartSpec{Computer: r.c, PlacementEpoch: p.Epoch, Site: p.TargetSiteID, BootEpoch: boot,
			RealizationID: realizationIDFor(r.c.VMID, boot), GuestRelease: r.req.GuestRelease}
		if !r.dst.MintsOwnCredentials() {
			adm := placement.Admission{Present: true, Epoch: p.Epoch, Site: p.TargetSiteID}
			gw, env, err := m.Minter.Mint(ctx, r.c, boot, adm)
			if err != nil {
				return "", fmt.Errorf("mint credentials for the admission: %w", err)
			}
			spec.GatewayToken, spec.ComputerCredentialEnvelope = gw, env
		}
		if err := r.dst.Start(ctx, spec); err != nil {
			if !errors.Is(err, ErrStartedNotRecorded) {
				return "", fmt.Errorf("start on %s: %w", p.TargetSiteID, err)
			}
			// It runs; only its record was not saved. The move goes on, and says so.
			r.rc.Warnings = append(r.rc.Warnings, "the target started but its start record was not saved: "+err.Error())
		}
	}
	deadline := m.healthDeadline()
	end := m.now().Add(deadline)
	for {
		st, err := r.dst.Status(ctx, r.c, r.row.Epoch)
		if err == nil && st.Running {
			if berr := r.bindGuest(ctx, p, st); berr != nil {
				return "", berr
			}
		}
		if err == nil && st.Running && st.Healthy && !st.Unknown {
			r.rc.TargetBootEpoch = st.BootEpoch
			return fmt.Sprintf("healthy, boot epoch %d", st.BootEpoch), nil
		}
		if m.now().After(end) {
			return "", fmt.Errorf("the guest on %s was not healthy within %s", p.TargetSiteID, deadline)
		}
		if err := m.sleep(ctx, 500*time.Millisecond); err != nil {
			return "", err
		}
	}
}

// bindGuest records the guest's address on the target site against the
// computer and the epoch it was started under, as soon as the site reports it
// (placement.SiteGuest). A relayed guest's address-only routes resolve through
// it; a bearer's routes do not need it. A target that is home itself has no
// relay and reports no address.
func (r *moveRun) bindGuest(ctx context.Context, p placement.Placement, st EndpointStatus) error {
	if st.GuestAddress == "" || p.TargetSiteID == "" {
		return nil
	}
	err := r.m.Store.BindSiteGuest(ctx, placement.SiteGuest{
		SiteID: p.TargetSiteID, Address: st.GuestAddress, ComputerID: p.ComputerID, Epoch: p.Epoch,
		UserID: r.c.OwnerID, DesktopID: r.c.DesktopID, VMID: r.c.VMID,
	})
	if err != nil {
		return fmt.Errorf("record the guest's address on %s: %w", p.TargetSiteID, err)
	}
	return nil
}

func (m *Mover) healthDeadline() time.Duration {
	if m.HealthDeadline > 0 {
		return m.HealthDeadline
	}
	return 3 * time.Minute
}

// fail ends a call that did not complete. A crash or a canceled context ends
// it where it stands. Otherwise: before the row says moving, restart the
// source if it was stopped; after, roll back.
func (r *moveRun) fail(ctx context.Context, step string, cause error, restartOnly bool) (MoveReceipt, error) {
	if r.crashed || errors.Is(cause, errCrashed) || ctx.Err() != nil {
		return MoveReceipt{}, cause
	}
	r.rc.Error = fmt.Sprintf("%s: %v", step, cause)
	if r.row.State != placement.StateMoving {
		// Nothing was written. The source may have been quiesced (stopped).
		failure := &MoveFailure{Step: step, Err: cause}
		if restartOnly && step != StepPreflight {
			if err := r.restartSource(ctx, r.row); err != nil {
				// The row is placed on the source and the source is down: a stuck
				// state the resolver retries, not a refusal.
				r.m.logf("<3>source of %s not restarted after the refused move: %v", r.c.ComputerID, err)
				r.rc.Error += "; source restart: " + err.Error()
				r.rc.EpochFinal = r.row.Epoch
				r.markStuckKind("source_down", err)
				return MoveReceipt{}, &MoveFailure{Step: step, Err: fmt.Errorf("%v; source restart: %w", cause, err), Stuck: true}
			}
		}
		r.rc.FinishedAt = r.m.now()
		if errors.Is(cause, ErrComputerBusy) || errors.Is(cause, ErrPreflight) || errors.Is(cause, ErrFenceNotReady) {
			r.save("refused")
			return MoveReceipt{}, cause
		}
		r.save("rolled_back")
		failure.RolledBack = true
		return MoveReceipt{}, failure
	}
	rolled, err := r.rollback(ctx)
	failure := &MoveFailure{Step: step, Err: cause, RolledBack: rolled}
	if err != nil {
		failure.Stuck = true
		failure.Err = fmt.Errorf("%v; rollback: %w", cause, err)
	}
	return MoveReceipt{}, failure
}

// rollback abandons the move: the source runs again only when it is proven
// safe to.
//
// The barrier, in order, and nothing after a step that fails:
//  1. the target is stopped and the site CONFIRMS the computer is not running
//     (and will start nothing at this epoch or below). The credential fence
//     does not stop a VM from writing its local image, so "fenced" is not
//     enough; an unreachable target, a start still in flight (the site's stop
//     waits for it), or a process the site cannot account for leaves the move
//     stuck, the row `moving` and the proxy holding;
//  2. the row is written back by the GUARDED compare-and-swap (state moving,
//     this epoch, this target; placement.Store.Rollback), which a racing
//     completion defeats and which defeats it;
//  3. the gateway acknowledges the new epoch (retried, bounded); without that
//     the source is NOT restarted and the move is reported stuck;
//  4. the source is restarted.
func (r *moveRun) rollback(ctx context.Context) (bool, error) {
	m := r.m
	if err := r.dst.Stop(ctx, r.c, r.row.Epoch); err != nil {
		err = fmt.Errorf("the target %s is not confirmed down: %w", r.dst.SiteID(), err)
		r.markStuck(err)
		return false, err
	}
	cur, err := m.Store.Get(ctx, r.c.ComputerID)
	if err != nil {
		r.markStuck(err)
		return false, err
	}
	reason := "move:" + r.rc.MoveID + " rolled back"
	switch {
	case cur.State == placement.StateMoving && cur.TargetSiteID == r.rc.Target && cur.SiteID == r.rc.Source:
		back, err := RollbackEpochFenced(ctx, m.Store, m.Fence, cur.ComputerID, cur.Epoch, r.rc.Source, r.rc.Target, reason)
		if errors.Is(err, placement.ErrStale) {
			err = fmt.Errorf("the placement changed under the rollback (a completion won the race): %w", err)
			r.markStuck(err)
			return false, err
		}
		if errors.Is(err, ErrFenceNotAcknowledged) {
			// Written; ask again, bounded, before the source may run.
			for attempt := 0; attempt < 5 && err != nil; attempt++ {
				if serr := m.sleep(ctx, time.Duration(attempt+1)*time.Second); serr != nil {
					break
				}
				err = m.Fence.FenceAndAwaitAck(ctx, back)
			}
			if err != nil {
				r.row = back
				r.rc.EpochFinal = back.Epoch
				err = fmt.Errorf("the row is placed on the source at epoch %d, the gateway has not acknowledged it, and the source is NOT restarted: %w", back.Epoch, err)
				r.markStuckKind("ack_pending", err)
				return true, err
			}
		} else if err != nil {
			r.markStuck(err)
			return false, err
		}
		r.row = back
	case cur.State == placement.StatePlaced && cur.SiteID == r.rc.Source && cur.Reason == reason:
		r.row = cur // this rollback, already written
	default:
		err := fmt.Errorf("the placement is %s on %s at epoch %d: not this move's to roll back", cur.State, cur.SiteID, cur.Epoch)
		r.markStuck(err)
		return false, err
	}
	r.rc.EpochFinal = r.row.Epoch
	if err := r.restartSource(ctx, r.row); err != nil {
		// The row is placed on the source and the source is down (or cannot be
		// proven not running): stuck, and the resolver retries the restart.
		r.markStuckKind("source_down", err)
		return true, err
	}
	r.rc.FinishedAt = m.now()
	r.rc.StuckKind = ""
	r.save("rolled_back")
	return true, nil
}

func (r *moveRun) markStuck(err error) { r.markStuckKind("target_unproven", err) }

// markStuckKind records a stuck move, loudly, with why (StuckKind) so the
// resolver and the operator know what to do. The log line is at error priority.
func (r *moveRun) markStuckKind(kind string, err error) {
	r.rc.Error += "; " + kind + ": " + err.Error()
	r.rc.StuckKind = kind
	r.rc.FinishedAt = r.m.now()
	r.save("stuck")
	r.m.logf("<3>COLD-MOVE-STUCK computer=%s move=%s kind=%s: %v", r.c.ComputerID, r.rc.MoveID, kind, err)
}

// restartSource starts the computer on the source under the row as it stands
// (placed there), minting for that admission.
func (r *moveRun) restartSource(ctx context.Context, row placement.Placement) error {
	st, err := r.src.Status(ctx, r.c, r.row.Epoch)
	if err != nil {
		return err
	}
	if st.Unknown {
		return fmt.Errorf("the source %s cannot say whether it runs the computer: no restart", r.rc.Source)
	}
	if st.Running {
		return nil
	}
	boot := st.BootEpoch + 1
	spec := StartSpec{Computer: r.c, PlacementEpoch: row.Epoch, Site: r.rc.Source, BootEpoch: boot, RealizationID: realizationIDFor(r.c.VMID, boot), Restart: true}
	if !r.src.MintsOwnCredentials() {
		gw, env, err := r.m.Minter.Mint(ctx, r.c, boot, placement.Admission{Present: true, Epoch: row.Epoch, Site: r.rc.Source})
		if err != nil {
			return err
		}
		spec.GatewayToken, spec.ComputerCredentialEnvelope = gw, env
	}
	if err := r.src.Start(ctx, spec); err != nil && !errors.Is(err, ErrStartedNotRecorded) {
		return err
	} else if err != nil {
		r.rc.Warnings = append(r.rc.Warnings, "the source restarted but its start record was not saved: "+err.Error())
	}
	return nil
}

// RecoverOnBoot resolves every move the row says is in flight, deciding from
// the row and the world alone (no marker; see the file comment):
//   - the target runs the computer healthily at the move's epoch: forward;
//   - the target is proven not running: rolled back, through the barrier;
//   - the target cannot be read, is still booting, or cannot say: NOT grounds
//     for a rollback. Boot recovery waits and asks again until its deadline and
//     then leaves the move stuck (row moving, proxy holding): never a restart
//     of the source on a guess.
//
// It is called once when home's vmctl starts.
func (m *Mover) RecoverOnBoot(ctx context.Context) error {
	rows, err := m.Store.List(ctx)
	if err != nil {
		return err
	}
	var first error
	for _, p := range rows {
		if p.State != placement.StateMoving {
			continue
		}
		if p.TargetSiteID == "" {
			// A row from before the target was recorded: nothing here can finish
			// or undo it. Said, and left as a visible stuck state.
			err := fmt.Errorf("the placement of %s reads moving with no target: resolve it by hand", p.ComputerID)
			m.logf("%v", err)
			if m.Receipts != nil {
				_ = m.Receipts.Save(MoveReceipt{MoveID: moveIDOf(p.Reason), ComputerID: p.ComputerID, Source: p.SiteID, Outcome: "stuck", Error: err.Error(), EpochMoving: p.Epoch, StartedAt: m.now()})
			}
			if first == nil {
				first = err
			}
			continue
		}
		if !m.begin(p.ComputerID) {
			continue
		}
		err := m.resolveOne(ctx, p, m.recoverDeadline())
		m.end(p.ComputerID)
		if err != nil {
			m.logf("move of %s not resolved at boot: %v", p.ComputerID, err)
			if first == nil {
				first = err
			}
		}
	}
	return first
}

func (m *Mover) resolveOne(ctx context.Context, p placement.Placement, wait time.Duration) error {
	c, err := m.Computer(ctx, p.ComputerID)
	if err != nil {
		return err
	}
	run := &moveRun{m: m, c: c, row: p}
	if err := run.endpoints(p.SiteID, p.TargetSiteID); err != nil {
		return err
	}
	run.rc = MoveReceipt{MoveID: moveIDOf(p.Reason), ComputerID: c.ComputerID, Source: p.SiteID, Target: p.TargetSiteID,
		EpochBefore: p.Epoch - 1, EpochMoving: p.Epoch, StartedAt: m.now()}
	if prev, ok, _ := m.receiptsLoad(c.ComputerID); ok && prev.MoveID == run.rc.MoveID {
		run.rc = prev
	}
	run.req = MoveRequest{ComputerID: c.ComputerID, TargetSite: p.TargetSiteID}
	deadline := m.now().Add(wait)
	var last string
	for {
		st, err := run.dst.Status(ctx, c, p.Epoch)
		switch {
		case err == nil && run.targetRunning(st, p):
			m.logf("move %s of %s: the target already runs it at epoch %d; completing", run.rc.MoveID, c.ComputerID, p.Epoch)
			_, err := run.forward(ctx)
			return err
		case err == nil && !st.Running && !st.Unknown:
			m.logf("move %s of %s was interrupted before the target ran it: rolling back", run.rc.MoveID, c.ComputerID)
			_, err := run.rollback(ctx)
			return err
		case err != nil:
			last = "the target cannot be read: " + err.Error()
		case st.Unknown:
			last = "the target cannot say whether it runs the computer"
		default:
			last = "the target is running but not healthy at this move's epoch (still booting?)"
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if m.now().After(deadline) {
			err := fmt.Errorf("%s, after %s: the move stays stuck (row moving, proxy holding); not rolled back on a guess", last, wait)
			run.markStuck(err)
			return err
		}
		if err := m.sleep(ctx, 2*time.Second); err != nil {
			return err
		}
	}
}

// ---- the resolver: stuck is loud, and it is retried --------------------------

// StuckMoves lists the moves whose latest receipt says stuck: the health
// surface (vmctl's /health counts them) and the operator's list.
func (m *Mover) StuckMoves() []MoveReceipt {
	if m.Receipts == nil {
		return nil
	}
	all, err := m.Receipts.List()
	if err != nil {
		m.logf("<3>cold move receipts cannot be listed: %v", err)
		return nil
	}
	var out []MoveReceipt
	for _, rc := range all {
		if rc.Outcome == "stuck" {
			out = append(out, rc)
		}
	}
	return out
}

func (m *Mover) resolveDeadline() time.Duration {
	if m.ResolveDeadline > 0 {
		return m.ResolveDeadline
	}
	if m.RecoverDeadline > 0 {
		return m.RecoverDeadline
	}
	return 30 * time.Second
}

// ResolveStuck makes one attempt, for every computer at once (one goroutine
// each, so an unreachable target holds up its own computer and no other), to
// finish what is stuck: a `moving` row (forward if the target runs, rolled back
// if it is proven down, left stuck otherwise), and a rollback whose row is
// already placed on the source but whose gateway acknowledgement or restart is
// missing. It returns the first error; a computer that resolves drops out of
// StuckMoves. Every kind of stuck is handled here, so none needs a restart of
// vmctl; see docs/reference/COLD-MOVE.md for what an operator does when it
// still does not clear.
func (m *Mover) ResolveStuck(ctx context.Context) error {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var first error
	note := func(err error) {
		if err != nil {
			mu.Lock()
			if first == nil {
				first = err
			}
			mu.Unlock()
		}
	}
	started := map[string]bool{}
	run := func(id string, fn func() error) {
		if started[id] || !m.begin(id) {
			return
		}
		started[id] = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer m.end(id)
			note(fn())
		}()
	}
	rows, err := m.Store.List(ctx)
	if err != nil {
		return err
	}
	for _, p := range rows {
		p := p
		if p.State == placement.StateMoving && p.TargetSiteID != "" {
			run(p.ComputerID, func() error { return m.resolveOne(ctx, p, m.resolveDeadline()) })
		}
	}
	for _, rc := range m.StuckMoves() {
		rc := rc
		if rc.StuckKind == "ack_pending" || rc.StuckKind == "source_down" {
			run(rc.ComputerID, func() error { return m.resolveSourceDown(ctx, rc) })
		}
	}
	wg.Wait()
	return first
}

// resolveSourceDown finishes a rollback whose row is already placed on the
// source: the gateway acknowledges the epoch (ack_pending), then the source is
// restarted, each only once the world says it is safe.
func (m *Mover) resolveSourceDown(ctx context.Context, rc MoveReceipt) error {
	c, err := m.Computer(ctx, rc.ComputerID)
	if err != nil {
		return err
	}
	cur, err := m.Store.Get(ctx, rc.ComputerID)
	if err != nil {
		return err
	}
	if cur.State != placement.StatePlaced || cur.SiteID != rc.Source || cur.Epoch != rc.EpochFinal {
		return fmt.Errorf("the placement of %s is %s on %s at epoch %d, not the source's rollback at epoch %d: resolve by hand", rc.ComputerID, cur.State, cur.SiteID, cur.Epoch, rc.EpochFinal)
	}
	run := &moveRun{m: m, c: c, rc: rc, row: cur}
	if err := run.endpoints(rc.Source, rc.Target); err != nil {
		return err
	}
	if rc.StuckKind == "ack_pending" {
		if err := m.Fence.FenceAndAwaitAck(ctx, cur); err != nil {
			return fmt.Errorf("the gateway still has not acknowledged epoch %d: %w", cur.Epoch, err)
		}
	}
	if err := run.restartSource(ctx, cur); err != nil {
		run.markStuckKind("source_down", err)
		return err
	}
	run.rc.StuckKind, run.rc.Error = "", run.rc.Error+"; resolved: the source was restarted"
	run.rc.FinishedAt = m.now()
	run.save("rolled_back")
	m.logf("cold move %s of %s resolved: the source runs again at epoch %d", rc.MoveID, rc.ComputerID, cur.Epoch)
	return nil
}

// RunResolver calls ResolveStuck every interval until ctx ends.
func (m *Mover) RunResolver(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := m.ResolveStuck(ctx); err != nil {
				m.logf("<3>cold move: something is still stuck: %v", err)
			}
		}
	}
}
