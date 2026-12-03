package vmctl

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strings"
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
	// ErrMoveStuck: the computer's row says its last move is stuck; the resolver
	// finishes it, a new move does not start over it.
	ErrMoveStuck = errors.New("the computer's last move is stuck: it is finished first")
	// errUnverifiable: nothing could be compared, so nothing is accepted.
	errUnverifiable = errors.New("the image on the target cannot be compared with the source's")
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
	Present    bool   `json:"present"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256,omitempty"` // of the image as verified on arrival
	Epoch      int64  `json:"epoch,omitempty"`  // the move that brought it
	Superseded bool   `json:"superseded,omitempty"`
	// Moved is the placement epoch of the move whose image is aside, or 0.
	Moved             int64 `json:"moved,omitempty"`
	SupersededAtEpoch int64 `json:"superseded_at_epoch,omitempty"`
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
	// MoveAside takes the image out of the name every start path opens (a name
	// carrying the move epoch), once the computer is proven down; Restore puts it
	// back.
	MoveAside(ctx context.Context, c MoveComputer, moveEpoch int64) error
	Restore(ctx context.Context, c MoveComputer, moveEpoch int64) error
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
	case e.Stuck && e.RolledBack:
		return fmt.Sprintf("move failed at %s; the rollback is claimed (the row is placed on the source) and not finished: %v", e.Step, e.Err)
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
	// HomeSite is the site id of this host: the sweep at start looks for images a
	// move left aside here.
	HomeSite string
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
	// sourceStopped: this run stopped the source (the quiesce succeeded); aside
	// is the move epoch its image was moved aside under (0: not aside).
	sourceStopped bool
	aside         int64
}

func newMoveID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// The row's reason carries what a decision about the move needs without any
// receipt: "move:<id> head:<tape head before>" while moving; a rollback adds
// " rolled back target:<site>".
func movingReason(id, head string) string { return "move:" + id + " head:" + encodeHead(head) }

// An empty tape head is a head ("recorded and empty"), not the absence of one:
// it is stored as "@empty", and a row with no head field at all has none.
func encodeHead(h string) string {
	if h == "" {
		return "@empty"
	}
	return h
}

// reasonHead is the tape head a row's reason recorded, and whether it recorded one.
func reasonHead(reason string) (string, bool) {
	v := reasonField(reason, "head")
	switch v {
	case "":
		return "", false
	case "@empty":
		return "", true
	}
	return v, true
}

func reasonField(reason, key string) string {
	for _, f := range strings.Fields(reason) {
		if strings.HasPrefix(f, key+":") {
			return strings.TrimPrefix(f, key+":")
		}
	}
	return ""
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
	if p.Stuck != "" {
		return MoveReceipt{}, fmt.Errorf("%w (%s)", ErrMoveStuck, p.Stuck)
	}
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
		if !srcImage.Present && srcImage.Moved != p.Epoch+1 {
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
		r.sourceStopped = true
		r.rc.ImageBytes = img.Size
		// The intent is in the row BEFORE the image goes aside: whatever crashes
		// after this, on whichever host, the resolver finds the aside from the row.
		if err := m.Store.SetStuck(ctx, p.ComputerID, p.Epoch, placement.StatePlaced, placement.StuckAsidePending); err != nil {
			return "", fmt.Errorf("record the intent to move the image aside: %w", err)
		}
		// Rule 3: once the source is proven down its image leaves the name every
		// start opens, BEFORE the checksum, under a name carrying the move epoch (a
		// move's write of the row bumps the epoch by exactly one). No start, however
		// late, finds a disk; the copy is read from the moved name.
		if err := r.src.MoveAside(ctx, r.c, p.Epoch+1); err != nil {
			return "", fmt.Errorf("move the source image aside: %w", err)
		}
		r.aside = p.Epoch + 1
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
		moving, err := BumpEpochFenced(ctx, m.Store, m.Fence, p.ComputerID, p.Epoch, p.SiteID, placement.StateMoving, r.req.TargetSite, movingReason(r.rc.MoveID, r.rc.HeadBefore))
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
		if errors.Is(err, placement.ErrStale) {
			// Another vmctl wrote the row first (a deploy overlap): the winner owns
			// the computer and its image; the loser touches nothing.
			return MoveReceipt{}, fmt.Errorf("%w: another vmctl wrote the placement first", ErrMoveInFlight)
		}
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
	if p.State == placement.StatePlaced {
		// finishing forward after a completion that committed: the facts of the
		// move, not of the row it left behind
		p.TargetSiteID, p.SiteID = r.rc.Target, r.rc.Source
	}
	size := r.rc.ImageBytes
	completed := false

	// A target that already runs the computer healthily at this epoch has
	// passed d to f (a resume after a crash between f and g). Its image is
	// checked against what the source sent before the move is completed on its
	// word: running and healthy is not the same as the right image.
	if cur, err := m.Store.Get(ctx, p.ComputerID); err == nil && cur.State == placement.StatePlaced && cur.SiteID == p.TargetSiteID && cur.Epoch == p.Epoch {
		// The completion is already committed (a rollback that lost the race
		// finishes forward here): nothing before it is done again.
		completed = true
		if st, serr := r.dst.Status(ctx, r.c, p.Epoch); serr != nil || !r.targetRunning(st, p) {
			r.rc.Warnings = append(r.rc.Warnings, "the move was completed and the target is not known to be running: it starts by request")
		}
	} else if st, err := r.dst.Status(ctx, r.c, p.Epoch); err == nil && r.targetRunning(st, p) {
		if size == 0 {
			size = st.Image.Size
			r.rc.ImageBytes = size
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

	// The target's image is compared with the source's on EVERY path, after the
	// target's start and before the completion: running and healthy is not the
	// right image, and an empty checksum matches nothing. A comparison that
	// cannot be made leaves the move stuck (the target is left running); a
	// difference is a failed start.
	if !completed {
		st, serr := r.dst.Status(ctx, r.c, p.Epoch)
		if serr != nil {
			err := fmt.Errorf("the target's image cannot be read before the completion: %w", serr)
			r.stick(ctx, placement.StuckTargetUnproven, err)
			return MoveReceipt{}, &MoveFailure{Step: StepComplete, Err: err, Stuck: true}
		}
		if verr := r.verifyTargetImage(ctx, st, p, size); verr != nil {
			if errors.Is(verr, errUnverifiable) {
				r.stick(ctx, placement.StuckTargetUnproven, verr)
				return MoveReceipt{}, &MoveFailure{Step: StepComplete, Err: verr, Stuck: true}
			}
			return r.fail(ctx, StepStart, verr, false)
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
			done, last = m.Store.CompleteMove(ctx, p.ComputerID, p.Epoch, p.TargetSiteID, "move:"+r.rc.MoveID+" done source:"+r.rc.Source, placement.StuckSupersedePending)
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
			r.stick(ctx, placement.StuckCompletePending, err)
			return MoveReceipt{}, &MoveFailure{Step: StepComplete, Err: err, Stuck: true}
		}
		return r.fail(ctx, StepComplete, err, false)
	}

	// From here the move is done; the rest is bookkeeping and cannot undo it.
	if err := r.step(StepSupersede, func() (string, error) {
		if err := r.src.Supersede(ctx, r.c, p.Epoch); err != nil {
			return "", err
		}
		// Done: the row no longer says a supersede is pending.
		if serr := m.Store.SetStuck(ctx, r.c.ComputerID, r.row.Epoch, placement.StatePlaced, ""); serr != nil {
			m.logf("<3>the supersede mark of %s could not be cleared: %v", r.c.ComputerID, serr)
		}
		return "", nil
	}); err != nil {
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
		sha, err := r.src.Checksum(ctx, r.c, p.Epoch)
		if err != nil || sha == "" {
			// Nothing to compare with: nothing is accepted.
			return fmt.Errorf("%w: the source's checksum is not in the journal and cannot be read: %v", errUnverifiable, err)
		}
		want, r.rc.ImageSHA256Source = sha, sha
	}
	if img.SHA256 != want {
		return fmt.Errorf("the image on the target (%s) is not the source's (%s)", img.SHA256, want)
	}
	return nil
}

// copyImage copies the image in chunks, from where the target says it is. The
// chunk loop is the only place that moves bytes; it logs its progress.
func (r *moveRun) copyImage(ctx context.Context, epoch, size int64) (string, error) {
	// An empty checksum matches nothing: the source's, if the journal lost it, is
	// read from the held image before the first byte is written.
	if r.rc.ImageSHA256Source == "" {
		sha, err := r.src.Checksum(ctx, r.c, r.row.Epoch)
		if err != nil || sha == "" {
			return "", fmt.Errorf("the source checksum is needed before the copy and cannot be read: %v", err)
		}
		r.rc.ImageSHA256Source = sha
	}
	have, err := r.dst.ImageReceived(ctx, r.c, epoch, size)
	if err != nil {
		return "", fmt.Errorf("target image state: %w", err)
	}
	if st, serr := r.dst.Status(ctx, r.c, r.row.Epoch); serr == nil && st.Image.Present && st.Image.Epoch == epoch && st.Image.SHA256 != "" && st.Image.SHA256 == r.rc.ImageSHA256Source && st.Image.Size == size {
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
	} else if now != r.rc.ImageSHA256Source {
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

func (m *Mover) healthDeadline() time.Duration {
	if m.HealthDeadline > 0 {
		return m.HealthDeadline
	}
	return 3 * time.Minute
}

// THE CLAIM RULE (rule 2). Every destructive act of the mover follows a committed
// compare-and-swap on the placement row that grants it. The audit, every Stop and
// every Start in this file:
//
//	quiesce (src.Quiesce: stops the source)         granted by the operator's request and the
//	                                                guest's own planned-restart marker; undone
//	                                                by a restart under the unchanged row
//	copyImage re-quiesce (src.Quiesce)              after the `moving` write
//	startTarget (dst.Start)                         after the `moving` write; the row is read
//	                                                again and CheckStart must admit the target
//	rollback: dst.Stop, src.Restore, restartSource  after the guarded Store.Rollback write
//	                                                (placed on the source at E+1)
//	restartSource in fail (pre-moving)              under the unchanged `placed` row, which
//	                                                names the source as the owner
//	resolver: finishRollback, bringUpSource         under the `placed` row the rollback wrote
//
// A lost race changes nothing on any host: the claim returns ErrStale, the row is
// read again and the move is reclassified (completed: finish forward).

// errMoveCompleted: the completion committed before the rollback could claim.
var errMoveCompleted = errors.New("the move completed: the target is the rightful copy")

// tapeAheadError: the tape head moved since the quiesce (rule 5).
type tapeAheadError struct{ before, now string }

func (e *tapeAheadError) Error() string {
	return fmt.Sprintf("the tape head moved since the quiesce (%.12s, now %.12s): the target appended; a rollback would lose its writes", e.before, e.now)
}

// fail ends a call that did not complete. A crash or a canceled context ends it
// where it stands. Before the row says moving: put the source back (image
// restored, restarted) if this run stopped it. After: roll back, claim first.
func (r *moveRun) fail(ctx context.Context, step string, cause error, restartOnly bool) (MoveReceipt, error) {
	if r.crashed || errors.Is(cause, errCrashed) || ctx.Err() != nil {
		return MoveReceipt{}, cause
	}
	r.rc.Error = fmt.Sprintf("%s: %v", step, cause)
	if r.row.State != placement.StateMoving {
		// Nothing was written to the row. The source may have been quiesced.
		failure := &MoveFailure{Step: step, Err: cause}
		if restartOnly && step != StepPreflight && r.sourceStopped {
			if err := r.bringUpSource(ctx, r.row); err != nil {
				// The row is placed on the source and the source is down: a stuck
				// state the resolver retries, not a refusal.
				r.m.logf("<3>source of %s not brought back after the refused move: %v", r.c.ComputerID, err)
				r.rc.EpochFinal = r.row.Epoch
				r.stick(ctx, placement.StuckRollbackPending, err)
				return MoveReceipt{}, &MoveFailure{Step: step, Err: fmt.Errorf("%v; source: %w", cause, err), Stuck: true}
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
	if errors.Is(err, errMoveCompleted) {
		return r.forward(ctx)
	}
	failure := &MoveFailure{Step: step, Err: cause, RolledBack: rolled}
	if err != nil {
		failure.Stuck = true
		failure.Err = fmt.Errorf("%v; rollback: %w", cause, err)
	}
	return MoveReceipt{}, failure
}

// stick records, on the placement row, that the move cannot finish or undo
// itself (rule 4), and says so loudly. The receipt is a report of the same; a
// receipt that cannot be saved loses nothing.
func (r *moveRun) stick(ctx context.Context, kind string, err error) {
	row := r.row
	if cur, gerr := r.m.Store.Get(ctx, r.c.ComputerID); gerr == nil && cur.Epoch >= row.Epoch {
		row = cur
	}
	if serr := r.m.Store.SetStuck(ctx, r.c.ComputerID, row.Epoch, row.State, kind); serr != nil {
		r.m.logf("<3>COLD-MOVE-STUCK computer=%s kind=%s could NOT be written to the row (%v): %v", r.c.ComputerID, kind, serr, err)
	}
	r.rc.Error += "; " + kind + ": " + err.Error()
	r.rc.StuckKind = kind
	r.rc.FinishedAt = r.m.now()
	r.save("stuck")
	r.m.logf("<3>COLD-MOVE-STUCK computer=%s move=%s kind=%s: %v", r.c.ComputerID, r.rc.MoveID, kind, err)
}

// rollback abandons the move, claim first (rule 2):
//
//  1. reclassify from the row: moving and ours: go on; placed on the target at
//     this epoch: the move completed, finish forward; already placed on the
//     source by this rollback: go to step 5;
//  2. the tape decides the direction (rule 5): a head that is not the one read
//     before the move means the target appended; no claim, the move is stuck
//     with the target as the copy;
//  3. the CLAIM: the guarded Store.Rollback (state moving, this epoch, this
//     target) writes placed-on-the-source at E+1 with stuck=rollback_pending in
//     the same write. It fences the target and makes a completion impossible. A
//     lost race (ErrStale) has touched nothing: read the row again, step 1;
//  4. only now: finishRollback (stop the target and prove it down, the gateway's
//     acknowledgement, the image back, the source restarted).
func (r *moveRun) rollback(ctx context.Context) (bool, error) {
	m := r.m
	for attempt := 0; attempt < 3; attempt++ {
		cur, err := m.Store.Get(ctx, r.c.ComputerID)
		if err != nil {
			r.stick(ctx, placement.StuckTargetUnproven, err)
			return false, err
		}
		head, headRecorded := reasonHead(cur.Reason)
		reason := rollbackReason(r.rc.MoveID, head, headRecorded, r.rc.Target)
		switch {
		case cur.State == placement.StatePlaced && cur.SiteID == r.rc.Target && cur.Epoch == r.row.Epoch:
			r.row = cur
			return false, errMoveCompleted
		case cur.State == placement.StatePlaced && cur.SiteID == r.rc.Source && reasonField(cur.Reason, "rolled") == "back" && reasonField(cur.Reason, "target") == r.rc.Target && cur.Epoch == r.row.Epoch+1:
			// The claim is already written (keyed on the row, not on a move id: a
			// resumer with a lost receipt has none): go on from it.
			r.row = cur
			return true, r.finishRollback(ctx)
		case cur.State == placement.StateMoving && cur.TargetSiteID == r.rc.Target && cur.SiteID == r.rc.Source:
			r.row = cur
		default:
			err := fmt.Errorf("the placement is %s on %s at epoch %d: not this move's to roll back", cur.State, cur.SiteID, cur.Epoch)
			r.stick(ctx, placement.StuckTargetUnproven, err)
			return false, err
		}
		// 2: the tape. A rollback with no recorded head has nothing to compare and
		// is refused, not allowed; a recorded EMPTY head is compared like any.
		if !headRecorded {
			err := errors.New("no tape head was recorded for this move: a rollback cannot tell whether the target appended")
			r.stick(ctx, placement.StuckTapeAhead, err)
			return false, err
		}
		{
			now, herr := m.Tape.Head(ctx, r.c)
			if herr != nil {
				err := fmt.Errorf("the tape head cannot be read: %w", herr)
				r.stick(ctx, placement.StuckTargetUnproven, err)
				return false, err
			}
			if now != head {
				err := &tapeAheadError{before: head, now: now}
				r.stick(ctx, placement.StuckTapeAhead, err)
				return false, err
			}
		}
		// 3: the claim.
		if err := m.Fence.Ready(ctx); err != nil {
			r.stick(ctx, placement.StuckTargetUnproven, err)
			return false, err
		}
		back, err := m.Store.Rollback(ctx, cur.ComputerID, cur.Epoch, r.rc.Source, r.rc.Target, reason, placement.StuckRollbackPending)
		if errors.Is(err, placement.ErrStale) {
			continue // nothing was touched: read the row again and reclassify
		}
		if err != nil {
			r.stick(ctx, placement.StuckTargetUnproven, err)
			return false, err
		}
		r.row = back
		r.rc.EpochFinal = back.Epoch
		return true, r.finishRollback(ctx)
	}
	err := errors.New("the placement kept changing under the rollback")
	r.stick(ctx, placement.StuckTargetUnproven, err)
	return false, err
}

func rollbackReason(moveID, head string, headRecorded bool, target string) string {
	h := ""
	if headRecorded {
		h = " head:" + encodeHead(head)
	}
	return "move:" + moveID + " rolled:back" + h + " target:" + target
}

// finishRollback is everything after the claim, each step idempotent, run by
// the rollback and again by the resolver from the row alone: stop the target and
// prove it down (it was fenced by the claim; this ends the process that could
// still write its own disk), the gateway's acknowledgement, the tape check
// again (a head that moved before the claim fenced the target is the target's
// copy: the source is not restarted), the image back, the source up. The row
// keeps stuck=rollback_pending until the last step is done.
func (r *moveRun) finishRollback(ctx context.Context) error {
	m := r.m
	row := r.row
	if r.src == nil || r.dst == nil {
		if err := r.endpoints(r.rc.Source, r.rc.Target); err != nil {
			return err
		}
	}
	fail := func(err error) error {
		r.stick(ctx, placement.StuckRollbackPending, err)
		return err
	}
	if err := r.dst.Stop(ctx, r.c, r.rc.EpochMoving); err != nil {
		return fail(fmt.Errorf("the target %s is not confirmed down: %w", r.dst.SiteID(), err))
	}
	var ackErr error
	for attempt := 0; attempt < 5; attempt++ {
		if ackErr = m.Fence.FenceAndAwaitAck(ctx, row); ackErr == nil {
			break
		}
		if serr := m.sleep(ctx, time.Duration(attempt+1)*time.Second); serr != nil {
			break
		}
	}
	if ackErr != nil {
		return fail(fmt.Errorf("the row is placed on the source at epoch %d, the gateway has not acknowledged it, and the source is NOT restarted: %w", row.Epoch, ackErr))
	}
	// The head that decides the direction is read HERE, after the target is
	// proven down and fenced: nothing can append after it.
	want, recorded := reasonHead(row.Reason)
	if !recorded {
		err := errors.New("no tape head was recorded for this move: the source is not restarted")
		r.stick(ctx, placement.StuckTapeAhead, err)
		return err
	}
	{
		head, herr := m.Tape.Head(ctx, r.c)
		if herr != nil {
			return fail(fmt.Errorf("the tape head cannot be read: %w", herr))
		}
		if head != want {
			err := &tapeAheadError{before: want, now: head}
			r.stick(ctx, placement.StuckTapeAhead, err)
			return err
		}
	}
	if err := r.bringUpSource(ctx, row); err != nil {
		return fail(err)
	}
	if serr := m.Store.SetStuck(ctx, r.c.ComputerID, row.Epoch, placement.StatePlaced, ""); serr != nil {
		m.logf("<3>the stuck mark of %s could not be cleared: %v", r.c.ComputerID, serr)
	}
	r.rc.StuckKind = ""
	r.rc.FinishedAt = m.now()
	r.save("rolled_back")
	return nil
}

// bringUpSource puts the source back: its image under the name every start
// opens (if a move holds it aside), then the computer running under the row.
func (r *moveRun) bringUpSource(ctx context.Context, row placement.Placement) error {
	if st, err := r.src.Status(ctx, r.c, row.Epoch); err == nil && st.Image.Moved > 0 {
		if err := r.src.Restore(ctx, r.c, st.Image.Moved); err != nil {
			return fmt.Errorf("put the source image back: %w", err)
		}
	} else if err == nil && r.aside > 0 && !st.Image.Present {
		if err := r.src.Restore(ctx, r.c, r.aside); err != nil {
			return fmt.Errorf("put the source image back: %w", err)
		}
	}
	if err := r.restartSource(ctx, row); err != nil {
		return err
	}
	// An intent that the image would go aside is over once the source runs again.
	if cur, err := r.m.Store.Get(ctx, r.c.ComputerID); err == nil && cur.State == placement.StatePlaced && cur.Epoch == row.Epoch && cur.Stuck == placement.StuckAsidePending {
		_ = r.m.Store.SetStuck(ctx, r.c.ComputerID, row.Epoch, placement.StatePlaced, "")
	}
	return nil
}

// restartSource starts the computer on the source under the row as it stands
// (placed there), minting for that admission. A source that runs under the
// row's epoch is done; one that runs under another (a start that slipped before
// the fence) is stopped and started again; one that cannot say gets nothing.
func (r *moveRun) restartSource(ctx context.Context, row placement.Placement) error {
	st, err := r.src.Status(ctx, r.c, row.Epoch)
	if err != nil {
		return err
	}
	if st.Unknown {
		return fmt.Errorf("the source %s cannot say whether it runs the computer: no restart", r.rc.Source)
	}
	if st.Running {
		if st.StartedAtMove == row.Epoch {
			return nil
		}
		if err := r.src.Stop(ctx, r.c, row.Epoch-1); err != nil {
			return fmt.Errorf("the source runs under placement epoch %d, not %d, and could not be stopped: %w", st.StartedAtMove, row.Epoch, err)
		}
		if st, err = r.src.Status(ctx, r.c, row.Epoch); err != nil {
			return err
		}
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

// ---- boot recovery and the resolver: per computer, rows only (rule 4) ---------

// RecoverOnBoot is ResolveStuck with the boot deadline. It starts one goroutine per computer and
// waits for them (the caller runs it in the background; it never delays
// vmctl's start).
func (m *Mover) RecoverOnBoot(ctx context.Context) error {
	return m.resolve(ctx, m.recoverDeadline())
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

// StuckMoves lists the rows that say their move is stuck: the health count, the
// resolver and the logs read the placement row and nothing else (a receipt is a
// report).
func (m *Mover) StuckMoves() []placement.Placement {
	rows, err := m.Store.StuckRows(context.Background())
	if err != nil {
		m.logf("<3>the stuck moves cannot be read: %v", err)
		return nil
	}
	return rows
}

// ResolveStuck makes one attempt, for every computer at once (one goroutine
// each, so an unreachable target holds up its own computer and no other), to
// finish what the rows say is unfinished: a `moving` row (forward if the target
// runs, rolled back if it is proven down, left stuck otherwise) and a `placed`
// row that says a rollback is pending (the target proven down, the gateway's
// acknowledgement, the image back, the source up). It returns the first error.
func (m *Mover) ResolveStuck(ctx context.Context) error { return m.resolve(ctx, m.resolveDeadline()) }

func (m *Mover) resolve(ctx context.Context, wait time.Duration) error {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var first error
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
			if err := fn(); err != nil {
				mu.Lock()
				if first == nil {
					first = err
				}
				mu.Unlock()
			}
		}()
	}
	rows, err := m.Store.List(ctx)
	if err != nil {
		return err
	}
	for _, p := range rows {
		p := p
		switch {
		case p.State == placement.StateMoving && p.TargetSiteID == "":
			// A row from before the target was recorded: nothing can finish or undo
			// it. Said, in the row, loudly.
			if p.Stuck != placement.StuckNoTarget {
				_ = m.Store.SetStuck(ctx, p.ComputerID, p.Epoch, p.State, placement.StuckNoTarget)
			}
			m.logf("<3>COLD-MOVE-STUCK computer=%s kind=%s: the placement reads moving with no target: resolve it by hand", p.ComputerID, placement.StuckNoTarget)
			mu.Lock()
			if first == nil {
				first = fmt.Errorf("the placement of %s reads moving with no target: resolve it by hand", p.ComputerID)
			}
			mu.Unlock()
		case p.State == placement.StateMoving:
			run(p.ComputerID, func() error { return m.resolveOne(ctx, p, wait) })
		case p.State == placement.StatePlaced && p.Stuck == placement.StuckRollbackPending:
			run(p.ComputerID, func() error { return m.resolvePlaced(ctx, p) })
		case p.State == placement.StatePlaced && p.Stuck == placement.StuckAsidePending:
			run(p.ComputerID, func() error { return m.resolveAside(ctx, p) })
		case p.State == placement.StatePlaced && p.Stuck == placement.StuckSupersedePending:
			run(p.ComputerID, func() error { return m.resolveSupersede(ctx, p) })
		case p.Stuck != "":
			m.logf("<3>COLD-MOVE-STUCK computer=%s kind=%s state=%s epoch=%d: needs an operator", p.ComputerID, p.Stuck, p.State, p.Epoch)
		}
	}
	wg.Wait()
	return first
}

// resolvePlaced finishes a rollback whose claim is committed: the row says
// placed on the source with stuck=rollback_pending, and its reason names the
// move, the head and the target.
func (m *Mover) resolvePlaced(ctx context.Context, p placement.Placement) error {
	c, err := m.Computer(ctx, p.ComputerID)
	if err != nil {
		return err
	}
	run := &moveRun{m: m, c: c, row: p}
	run.rc = MoveReceipt{MoveID: moveIDOf(p.Reason), ComputerID: c.ComputerID, Source: p.SiteID, Target: reasonField(p.Reason, "target"),
		EpochMoving: p.Epoch - 1, EpochFinal: p.Epoch, StartedAt: m.now()}
	if prev, ok, _ := m.receiptsLoad(c.ComputerID); ok && prev.MoveID == run.rc.MoveID {
		run.rc = prev
	}
	if run.rc.Target == "" {
		err := errors.New("the row names no target for the rollback it is finishing")
		m.logf("<3>%v", err)
		return err
	}
	return run.finishRollback(ctx)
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
		EpochBefore: p.Epoch - 1, EpochMoving: p.Epoch, HeadBefore: func() string { h, _ := reasonHead(p.Reason); return h }(), StartedAt: m.now()}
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
			if errors.Is(err, errMoveCompleted) {
				_, err = run.forward(ctx)
			}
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
			run.stick(ctx, placement.StuckTargetUnproven, err)
			return err
		}
		if err := m.sleep(ctx, 2*time.Second); err != nil {
			return err
		}
	}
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

// resolveAside finishes a move that put the source's image aside and never wrote
// its row (the intent is in the row, on whichever site holds the image): the
// image goes back and the source runs.
func (m *Mover) resolveAside(ctx context.Context, p placement.Placement) error {
	c, err := m.Computer(ctx, p.ComputerID)
	if err != nil {
		return err
	}
	ep, err := m.Endpoints(p.SiteID)
	if err != nil {
		return err
	}
	run := &moveRun{m: m, c: c, row: p, src: ep, rc: MoveReceipt{ComputerID: c.ComputerID, Source: p.SiteID, StartedAt: m.now()}}
	if err := run.bringUpSource(ctx, p); err != nil {
		m.logf("<3>COLD-MOVE-STUCK computer=%s kind=%s: the image aside for a move that never started could not be put back: %v", c.ComputerID, p.Stuck, err)
		return err
	}
	return nil
}

// resolveSupersede finishes a completed move whose source image was not marked
// superseded: the source is named in the row's reason.
func (m *Mover) resolveSupersede(ctx context.Context, p placement.Placement) error {
	c, err := m.Computer(ctx, p.ComputerID)
	if err != nil {
		return err
	}
	source := reasonField(p.Reason, "source")
	if source == "" {
		err := errors.New("the row names no source for the supersede it is finishing")
		m.logf("<3>%v", err)
		return err
	}
	ep, err := m.Endpoints(source)
	if err != nil {
		return err
	}
	if err := ep.Supersede(ctx, c, p.Epoch); err != nil {
		m.logf("<3>COLD-MOVE-STUCK computer=%s kind=%s: the image left behind on %s is still not marked superseded: %v", c.ComputerID, p.Stuck, source, err)
		return err
	}
	return m.Store.SetStuck(ctx, c.ComputerID, p.Epoch, placement.StatePlaced, "")
}
