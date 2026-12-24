package vmctl

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/yusefmosiah/go-choir/internal/guestident"
	"log"
	"net"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/siterelay"
)

// The cold move (station M5, docs/design/multi-host-2026-12-02.md, section 3):
// a computer's realization is replaced by one on another site, by an OPERATOR-
// STEPPED procedure. Three rounds of review of an automatic one (rollback,
// recovery, resolver, retries) kept finding interleavings, so nothing here
// decides on its own:
//
//   - `move` runs FORWARD only. Any failure or doubt at any step stops, writes the
//     step and the kind to the placement row (stuck "<kind>@<step>"), and leaves
//     everything as it is. Nothing is undone, retried or resolved by the mover.
//   - A crash leaves the row as it is. At start vmctl re-makes the image holds
//     (the host controller does) and reports the rows that need an operator
//     (ReportStuck); it acts on none.
//   - Two explicit operator acts on a move, each ONE guarded procedure that names
//     the computer and the row epoch it expects and re-reads the row before every
//     step, aborting if it changed: `resume` (forward again from the recorded
//     step, every step before it verified again) and `abandon` (the rollback: the
//     tape head equal to the recorded one or refuse; claim by compare-and-swap;
//     stop the target and prove it down; the gateway's acknowledgement; the image
//     back; the source started).
//
// The row is the only authority. The steps:
//
//	preflight   target active, room, release, fence ready (no row change)
//	warm        (only when both ends can: the image is copied while the computer
//	            still runs, a head start that never fails the move; not in MoveSteps)
//	hold        ONE host operation on the source under its gate: stop, prove down, the
//	            floor, the image aside (HostController.QuiesceAndHold)
//	checksum    two equal samples of the image checksum and the tape head
//	mark_moving BeginMove: placed -> moving at epoch+1 (fences the source)
//	route_lag   RouteLagBound from the write
//	copy        resumable, the source's checksum known before the first byte
//	start       the target, cold, at the moving epoch, credentials minted for it
//	verify      the target's image against the source's, and its health
//	bind        BindSiteGuest: the target site's guest address, for a site target (R1)
//	complete    CompleteMove: placed on the target at the SAME epoch
//	supersede   the source's image marked left behind
//	receipt     a report, never state
const (
	StepPreflight  = "preflight"
	StepWarm       = "warm"
	StepHold       = "hold"
	StepChecksum   = "checksum"
	StepMarkMoving = "mark_moving"
	StepRouteLag   = "route_lag"
	StepCopy       = "copy"
	StepStart      = "start"
	StepVerify     = "verify"
	StepBind       = "bind"
	StepComplete   = "complete"
	StepSupersede  = "supersede"
	StepReceipt    = "receipt"
)

// MoveSteps lists the steps in order. StepWarm is not in it: it is recorded only
// for a move whose two ends can do the warm copy, never ends a move, and is not
// a place a move stops at or resumes from.
var MoveSteps = []string{StepPreflight, StepHold, StepChecksum, StepMarkMoving, StepRouteLag, StepCopy, StepStart, StepVerify, StepBind, StepComplete, StepSupersede, StepReceipt}

var (
	ErrMoveInFlight  = errors.New("a move of this computer is already in flight")
	ErrAlreadyPlaced = errors.New("the computer is already placed on the target site")
	ErrPreflight     = errors.New("the target site cannot take the computer")
	// ErrMoveStuck: the row says a move is stuck or in flight; the operator resumes
	// or abandons it, a new move does not start over it.
	ErrMoveStuck = errors.New("the computer's last move is stuck or unfinished: resume or abandon it")
	// ErrHomeDegraded: home's host controller cannot hold floors and holds.
	ErrHomeDegraded = errors.New("home's host controller is degraded: no move, resume or abandon until it is healthy")
	// ErrSupersedePending: the move is done; marking the source image is not (a
	// result, not a failure of the move: resume finishes it).
	ErrSupersedePending = errors.New("the move is done but the source image is not marked superseded: resume finishes it")
	// ErrAddressRefused: the site reported a guest address home will not bind.
	ErrAddressRefused = errors.New("the guest address the site reports is not one home will bind")
	// ErrMoveBusy: another act (in this process or another) holds the computer.
	ErrMoveBusy = errors.New("a move act is running for this computer")
	// ErrLockLost: the act's lock connection died; the act stopped.
	ErrLockLost = errors.New("the lock connection of the act was lost; the act stopped and wrote nothing more")
	// ErrWaitCancelled: an abandon met a move that was waiting for the computer
	// to be idle, and told it to stop. The move ends unmarked and the computer
	// never paused; there is nothing left to abandon.
	ErrWaitCancelled = errors.New("the move was waiting for the computer to be idle; an abandon told it to stop, and it ends unmarked (read GET .../move)")
	// ErrBadTarget: a resume names no target, or one that is not a site.
	ErrBadTarget = errors.New("the target site is missing or unknown")
	// ErrRowChanged: the row is not what the operator named or what the procedure
	// last saw; nothing was done.
	ErrRowChanged = errors.New("the placement row is not what was expected; nothing was done")
	// ErrNothingToDo: the row is in no state this act applies to.
	ErrNothingToDo = errors.New("the placement row is in no state this act applies to")
	// ErrSiteNotDown: a restart in place was asked for a computer its site does
	// not prove down (it cannot say, or it runs it under another epoch).
	ErrSiteNotDown = errors.New("the site does not say the computer is down; nothing was started")
	// ErrSiteNotRunning: a refresh in place was asked for a computer its site
	// does not run under this placement (it is down, or the site cannot say).
	ErrSiteNotRunning = errors.New("the site does not run the computer under this placement; nothing was stopped")
	// ErrHomeReleaseUnknown: home cannot say which guest release it is on, so
	// there is nothing to deliver.
	ErrHomeReleaseUnknown = errors.New("home cannot say which guest release it is on; nothing was stopped")
	// ErrSiteLacksRelease: the site does not boot the release home is on, so a
	// restart there would not deliver it.
	ErrSiteLacksRelease = errors.New("the site does not boot home's guest release; nothing was stopped")
	// errUnverifiable: nothing could be compared, so nothing is accepted.
	errUnverifiable = errors.New("the image on the target cannot be compared with the source's")
)

// MoveEndpoint is one site as the mover sees it: home's own host, or a site's
// vmctl over the tunnel. Both are adapters over HostController.
type MoveEndpoint interface {
	SiteID() string
	// MintsOwnCredentials is true for home's own host, whose start mints through
	// the registry and its placement gate.
	MintsOwnCredentials() bool
	Preflight(ctx context.Context, c MoveComputer, placementEpoch int64, need PreflightNeed) (PreflightResult, error)
	Status(ctx context.Context, c MoveComputer, placementEpoch int64) (EndpointStatus, error)
	// QuiesceAndHold is the one host operation: stop, prove down, floor, image aside.
	QuiesceAndHold(ctx context.Context, c MoveComputer, placementEpoch, moveEpoch int64, allowBusy bool) (ImageInfo, error)
	Checksum(ctx context.Context, c MoveComputer, placementEpoch int64) (string, error)
	ReadChunk(ctx context.Context, c MoveComputer, placementEpoch, off int64, n int) (data []byte, hole bool, length int, err error)
	ImageReceived(ctx context.Context, c MoveComputer, placementEpoch, size int64) (int64, error)
	WriteChunk(ctx context.Context, c MoveComputer, placementEpoch, size, off int64, data []byte, hole bool, n int64) error
	FinishImage(ctx context.Context, c MoveComputer, placementEpoch, size int64, sha string) error
	Start(ctx context.Context, spec StartSpec) error
	// Stop returns nil only when the computer is PROVEN not running, and (on a
	// site) the endpoint has recorded that nothing at this epoch or below starts
	// there again. It never reaches a copy admitted at a newer epoch.
	Stop(ctx context.Context, c MoveComputer, placementEpoch int64) error
	Supersede(ctx context.Context, c MoveComputer, moveEpoch int64) error
	// Restore puts the image held for moveEpoch back, instructed at placementEpoch.
	Restore(ctx context.Context, c MoveComputer, placementEpoch, moveEpoch int64) error
}

// BusyReading is what a source says of whether its computer is working.
type BusyReading struct {
	Busy   bool
	Detail string
}

// busyEndpoint is what an endpoint offers for reading, without changing
// anything, whether the computer is busy. It is a separate interface: a site
// that cannot be asked is not read, and the preflight says so.
type busyEndpoint interface {
	Busy(ctx context.Context, c MoveComputer, placementEpoch int64) (BusyReading, error)
}

// MoveTape reads the tape head of a computer.
type MoveTape interface {
	Head(ctx context.Context, c MoveComputer) (string, error)
}

// CredentialMinter mints, at home, the credentials a remote start carries.
type CredentialMinter interface {
	Mint(ctx context.Context, c MoveComputer, bootEpoch int64, adm placement.Admission) (gatewayToken, envelope string, err error)
}

// bootReserver is a minter that also reserves, at home, the boot epoch of the
// start it mints for (home's RegistryMinter does).
type bootReserver interface {
	ReserveBoot(ctx context.Context, c MoveComputer, minimum int64) (int64, error)
}

// MoveRequest is an operator's request to move.
type MoveRequest struct {
	ComputerID string
	TargetSite string
	// ExpectedEpoch is the placement epoch of the row the operator read: a move
	// names it like resume and abandon do, and does nothing if the row is not at it.
	ExpectedEpoch int64
	AllowBusy     bool // the owner's explicit act: move a busy computer
	GuestRelease  string
}

// StepTiming is one step's wall time.
type StepTiming struct {
	Step      string    `json:"step"`
	StartedAt time.Time `json:"started_at"`
	Millis    int64     `json:"millis"`
	Detail    string    `json:"detail,omitempty"`
}

// MoveReceipt is the continuity report of a move. It is a report: nothing reads
// it back to decide anything, and one that cannot be saved loses nothing.
type MoveReceipt struct {
	MoveID     string `json:"move_id"`
	ComputerID string `json:"computer_id"`
	Source     string `json:"source_site"`
	Target     string `json:"target_site"`
	Outcome    string `json:"outcome"` // in_progress | moved | stuck | abandoned | busy
	Error      string `json:"error,omitempty"`
	// BusyNow is set when the preflight read the computer busy and the move was
	// not given allow_busy: the hold will wait for an idle moment (BusyWait) and
	// end as `busy` if none comes. Read before the warm copy.
	BusyNow bool `json:"busy_now,omitempty"`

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
	Warnings        []string     `json:"warnings,omitempty"`
	StartedAt       time.Time    `json:"started_at"`
	FinishedAt      time.Time    `json:"finished_at,omitempty"`
	// PausedMillis is from the row saying moving to the row saying placed on the
	// target: how long the proxy held.
	PausedMillis int64 `json:"paused_millis,omitempty"`
	// DownMillis is from the start of the hold step to the end of the start
	// step: how long the computer was not running. Zero for an act that did not
	// make the hold itself (a resume of a move already holding).
	DownMillis int64 `json:"down_millis,omitempty"`
}

// ReceiptSink keeps the report of a move.
type ReceiptSink interface {
	Save(r MoveReceipt) error
	Load(computerID string) (MoveReceipt, bool, error)
}

// MoveFailure is a step that did not complete; the row says where and why.
type MoveFailure struct {
	Step string
	Err  error
}

func (e *MoveFailure) Error() string {
	return fmt.Sprintf("the move stopped at %s and is stuck (nothing was undone; resume or abandon it): %v", e.Step, e.Err)
}
func (e *MoveFailure) Unwrap() error { return e.Err }

// Mover is the home's driver of cold moves.
type Mover struct {
	Store     *placement.Store
	Fence     *FenceClient
	Endpoints func(ctx context.Context, siteID string) (MoveEndpoint, error)
	Tape      MoveTape
	Minter    CredentialMinter
	Receipts  ReceiptSink
	Computer  func(ctx context.Context, computerID string) (MoveComputer, error)

	// HomeRelease is the guest release id home runs a cold boot on ("" when it
	// cannot say). A move to another site boots the computer there on exactly
	// this release (or the one the operator names), and is refused, typed, before
	// anything changes when the site does not hold it: a site never boots "its own
	// current release" for a computer home recorded on another. Nil is "cannot say".
	HomeRelease func() string

	// Ready says whether home can act on a move at all: nil, or why not (its host
	// controller is degraded). A move, a resume and an abandon are refused while it
	// says why not; with no controller at all there is no Mover.
	Ready func() error

	// Class says a computer's warmness class (critical_protected, public_platform,
	// primary, ...): what its work is, for the preflight's question whether a
	// site can carry that work (siterelay.NeedsOf). An error, an empty or an unknown
	// class is a refusal of a move to a site, never "ordinary". A mover with no
	// Class refuses too: production wires it (cmd/vmctl/cold_move.go).
	Class func(ctx context.Context, computerID string) (string, error)
	// RelayAllows is the relay's own rule, siterelay.Allowed when nil. A test
	// replaces it to relay a route; there is no other way to change the answer.
	RelayAllows func(service int, method, requestURI string) bool

	// BusyWait is how long the hold waits for a busy computer to be idle before
	// the move ends as `busy`; BusyAskEvery is the gap between the hold's asks.
	// Zero is the default: twenty minutes (the guest's own refresh hold, which
	// holds new engineering for at most that long after the host's asks, refreshHoldMax
	// in internal/agentcore/refresh_hold.go) asked once a minute (the guest keeps the
	// hold while the last ask is under five minutes old). Past the guest's bound the
	// waiting cannot converge. These bound a wait; they gate no feature.
	BusyWait     time.Duration
	BusyAskEvery time.Duration

	// RouteLag is the wait after `moving` is written (placement.RouteLagBound).
	RouteLag time.Duration
	// HealthDeadline bounds the wait for the target's guest to be healthy.
	HealthDeadline time.Duration
	// SettleInterval is the pause between the two quiet samples of the hold.
	SettleInterval time.Duration
	Sleep          func(ctx context.Context, d time.Duration) error
	Now            func() time.Time
	Logf           func(format string, args ...any)

	// hook is a test's crash: called after each step completes; a non-nil error
	// ends the call as a crash would (nothing written, nothing cleaned up).
	hook func(step string) error

	mu       sync.Mutex
	inflight map[string]bool
	locks    map[string]*placement.ComputerLock
	// waits holds, for a move whose hold is asking a busy computer (only while the
	// ask loop runs, never after the hold succeeds), what an abandon needs to end it.
	waits map[string]*holdWait
}

// home is home's site id, as the sites table says it (the store reads it once
// and keeps it): nothing here is told it and nothing defaults. The site whose
// rows are "on home" needs no bind, no watch and no restart in place. An error
// (no home row, none active) stops the act: nothing guesses.
func (m *Mover) home(ctx context.Context) (string, error) { return m.Store.HomeSite(ctx) }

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

func (m *Mover) routeLag() time.Duration {
	if m.RouteLag > 0 {
		return m.RouteLag
	}
	return placement.RouteLagBound
}

// busyAsks is how many times the hold asks a busy computer before the move ends
// as busy, and the gap between the asks. Counted, not timed: a wait is a number
// of asks at an interval, so it ends however the clock behaves.
func (m *Mover) busyAsks() (asks int, every time.Duration) {
	every = m.BusyAskEvery
	if every <= 0 {
		every = time.Minute
	}
	bound := m.BusyWait
	if bound <= 0 {
		bound = 20 * time.Minute
	}
	return int(bound/every) + 1, every
}

// The abandon's cancel handshake. One mutex (Mover.mu) guards the registration; the
// answer to the abandoner is built in ONE place, from one fact (moveRun.unheldCleared,
// set only after the row's intent was cleared), and sent from a defer of proceed, so
// every path that took a request answers it.
//
//	state       meaning                                   abandon arrives ->
//	NONE        no registration (before the loop, after   CancelWait false: refused busy
//	            it, or after the hold succeeded)
//	ASKING      registered, an ask is in flight           REQUESTED (waits for the loop)
//	SLEEPING    registered, between asks, wake set        REQUESTED, the sleep is woken
//	REQUESTED   req set, not yet taken                    a second abandon: false (busy)
//	TAKEN       takeCancel removed the registration and   (none: no registration)
//	            holds req; the move ends unheld
//
//	transition                                   effect on the abandoner's answer
//	REQUESTED -> TAKEN (top of an ask, or after   true IF the row was cleared (unheldCleared),
//	  the sleep's wake)                           else false (crash, lost lock, cancelled ctx,
//	                                              a clear that failed)
//	REQUESTED -> NONE by leaveWait (the ask       false: the hold went ahead, the asks ran out
//	  succeeded, asks exhausted, a non-busy       (move ends busy), or the act failed
//	  error, any other exit)
//	REQUESTED -> withdrawn (no decision in        false
//	  cancelAnswerBound)
//
// A wrong epoch never registers a request (ErrRowChanged). The table test
// TestTheCancelHandshakeEveryArrivalAndExit drives every (arrival, exit) pair.
//
// holdWait is the registration of a move's ask loop. It exists only while the
// loop runs: the loop removes it, under m.mu, before it leaves by any path
// (the hold succeeded, the asks ran out, an error).
type holdWait struct {
	epoch int64      // the placement epoch of the row the wait is for
	req   *cancelReq // an abandon's request, not yet decided
	wake  func()     // ends the loop's current sleep; nil when it is not sleeping
}

// cancelReq is an abandon's request that the loop stop and end the move unheld.
// done receives true only when the move has ended unheld and its row is clear.
type cancelReq struct{ done chan bool }

// cancelAnswerBound is how long an abandon waits for the loop's decision: an ask
// in flight (the guest's marker, a stop) decides it.
// It is the whole bound of the answer (docs/reference/COLD-MOVE.md quotes it).
const cancelAnswerBound = 2 * time.Minute

// CancelWait asks a move that is waiting at its hold for the computer to be idle
// to stop, and answers true only if the move then actually ended unheld with its
// row clear. A move whose hold already succeeded (or whose ask succeeds now) has
// no registration, or answers false: the abandon is then refused busy as for any
// act. It never answers from the registration alone.
//
// The abandon names the epoch of the row it read: a wait at another epoch is not
// that row, and nothing is cancelled (ErrRowChanged).
func (m *Mover) CancelWait(computerID string, expectedEpoch int64) (bool, error) {
	id := strings.TrimSpace(computerID)
	m.mu.Lock()
	w := m.waits[id]
	if w == nil || w.req != nil {
		m.mu.Unlock()
		return false, nil
	}
	if w.epoch != expectedEpoch {
		m.mu.Unlock()
		return false, fmt.Errorf("%w (the move waiting for this computer is at epoch %d, not %d); nothing was cancelled", ErrRowChanged, w.epoch, expectedEpoch)
	}
	req := &cancelReq{done: make(chan bool, 1)}
	w.req = req
	if w.wake != nil {
		w.wake()
	}
	m.mu.Unlock()
	// One bound, cancelAnswerBound, for the whole answer. At expiry a request the
	// loop has not taken is withdrawn; one it has taken is not waited for further:
	// the abandon is told false (refused: read GET .../move), which is the safe
	// reading, and the move still answers from its defer into a buffered channel.
	select {
	case ok := <-req.done:
		return ok, nil
	case <-time.After(cancelAnswerBound):
		m.mu.Lock()
		if cur := m.waits[id]; cur == w && w.req == req {
			w.req = nil // withdrawn: the loop never sees it
		}
		m.mu.Unlock()
		select {
		case ok := <-req.done: // decided at the last moment
			return ok, nil
		default:
			return false, nil
		}
	}
}

// takeCancel is the loop's check before each ask: when an abandon asked, the
// registration is removed in the same step (so no later abandon is told "the wait
// ends"), and the request is returned for the loop to answer once the move has
// ended and the row is clear.
func (m *Mover) takeCancel(id string) *cancelReq {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.waits[id]
	if w == nil || w.req == nil {
		return nil
	}
	req := w.req
	w.req = nil
	delete(m.waits, id)
	return req
}

// leaveWait removes the registration when the loop exits by any path other than
// taking a cancel; a request that arrived meanwhile is answered false (the hold
// went ahead, or the move failed: it is not ended unheld).
func (m *Mover) leaveWait(id string) {
	m.mu.Lock()
	w := m.waits[id]
	delete(m.waits, id)
	m.mu.Unlock()
	if w != nil && w.req != nil {
		w.req.done <- false
	}
}

func (m *Mover) settleInterval() time.Duration {
	if m.SettleInterval > 0 {
		return m.SettleInterval
	}
	return 2 * time.Second
}

func (m *Mover) healthDeadline() time.Duration {
	if m.HealthDeadline > 0 {
		return m.HealthDeadline
	}
	return 3 * time.Minute
}

// begin and end keep one act on a computer at a time IN THIS PROCESS; the row's
// compare-and-swaps are what keep two processes apart.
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

// InFlight reports whether an act on the computer runs in this process.
func (m *Mover) InFlight(computerID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.inflight[computerID]
}

// moveRun is one act's working state.
type moveRun struct {
	m        *Mover
	c        MoveComputer
	req      MoveRequest
	src, dst MoveEndpoint
	rc       MoveReceipt
	row      placement.Placement // the row as this act last wrote or read it
	crashed  bool
	resuming bool // a resume of a move that never wrote its row
	lock     *placement.ComputerLock
	lost     bool // the lock connection is gone: nothing more is written
	// startRelease, on a refresh in place, is the release the restart names
	// (the site refuses a start for a release it does not hold).
	startRelease string
	// holdStartedAt is when this act began its hold step (zero if it did not).
	holdStartedAt time.Time
	// unheldCleared is set only after the intent to hold was cleared from the row
	// (endUnheld): the one fact an abandon's answer is built from.
	unheldCleared bool
	// warmed is set once the warm copy has written a byte to the target: the
	// incoming file may then hold torn blocks and is made equal by a delta pass.
	warmed bool
}

func newMoveID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// The row's reason carries what a decision needs without any receipt:
// "move:<id> head:<tape head before>" while moving; an abandon adds
// " rolled:back target:<site>"; a completed move says " done source:<site>".
func movingReason(id, head, sha, release string, sourceEpoch int64) string {
	r := "move:" + id + " head:" + encodeHead(head) + " sha:" + sha
	return r + releaseField(release, sourceEpoch)
}

// releaseField records the release a move resolved, bound to the epoch of the
// placed row the move started from (the hold is written at it, `moving` one above).
func releaseField(rel string, sourceEpoch int64) string {
	if rel == "" {
		return ""
	}
	return fmt.Sprintf(" release:%s relepoch:%d", rel, sourceEpoch)
}

// recordedRelease is the guest release a move named at its hold, kept in the row's
// reason so that a resume after a deploy of home boots the same release: only a
// holding or moving row's own reason counts, never a stale one.
func recordedRelease(p placement.Placement) string {
	rel := reasonField(p.Reason, "release")
	if rel == "" {
		return ""
	}
	n, err := strconv.ParseInt(reasonField(p.Reason, "relepoch"), 10, 64)
	if err != nil {
		return ""
	}
	// Bound to this move's epoch: a reason left by an earlier hold that was rolled
	// back (the row's epoch has moved on since) is never replayed.
	switch {
	case p.State == placement.StateMoving && n == p.Epoch-1:
		return rel
	case p.State != placement.StateMoving && strings.Contains(p.Reason, " hold target:") && n == p.Epoch:
		return rel
	}
	return ""
}

// An empty tape head is a head ("recorded and empty"), not the absence of one:
// it is stored as "@empty", and a row with no head field at all has none.
func encodeHead(h string) string {
	if h == "" {
		return "@empty"
	}
	return h
}

func reasonField(reason, key string) string {
	for _, f := range strings.Fields(reason) {
		if strings.HasPrefix(f, key+":") {
			return strings.TrimPrefix(f, key+":")
		}
	}
	return ""
}

// reasonHead is the tape head a row's reason recorded, and whether it recorded one.
func reasonHead(reason string) (string, bool) {
	switch v := reasonField(reason, "head"); v {
	case "":
		return "", false
	case "@empty":
		return "", true
	default:
		return v, true
	}
}

func moveIDOf(reason string) string {
	const p = "move:"
	if len(reason) > len(p) && reason[:len(p)] == p {
		id := reason[len(p):]
		if i := strings.IndexByte(id, ' '); i >= 0 {
			return id[:i]
		}
		return id
	}
	return ""
}

func abandonReason(moveID, head string, headRecorded bool, target string, held int64) string {
	h := ""
	if headRecorded {
		h = " head:" + encodeHead(head)
	}
	return fmt.Sprintf("move:%s rolled:back%s target:%s held:%d", moveID, h, target, held)
}

func heldEpochOf(reason string) int64 {
	var n int64
	_, _ = fmt.Sscanf(reasonField(reason, "held"), "%d", &n)
	return n
}

// ---- the operator's three acts ---------------------------------------------------

func (m *Mover) enter(ctx context.Context, computerID string) (placement.Placement, MoveComputer, *placement.ComputerLock, func(), error) {
	no := func(err error) (placement.Placement, MoveComputer, *placement.ComputerLock, func(), error) {
		return placement.Placement{}, MoveComputer{}, nil, nil, err
	}
	if m.Ready != nil {
		if err := m.Ready(); err != nil {
			return no(fmt.Errorf("%w: %v", ErrHomeDegraded, err))
		}
	}
	// Trimmed once, here: the in-process mark, the advisory lock and the store all
	// key on the same id (the store trims every id it is given; before this, a
	// padded id marked and locked under another key than the bare one, so two acts
	// on one computer were not excluded).
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		return no(errors.New("a computer is required"))
	}
	// A service is not moved, held, restarted or refreshed by the computer mover:
	// refused before the in-process mark and the lock, so nothing is taken.
	if err := placement.GuardComputer(computerID); err != nil {
		return no(err)
	}
	// The in-process fast path, then the lock that holds across processes: one
	// act per computer by construction. The lock is a session advisory lock on a
	// dedicated connection, held for the whole act; a crash frees it.
	if !m.begin(computerID) {
		return no(fmt.Errorf("%w (%w)", ErrMoveBusy, ErrMoveInFlight))
	}
	lctx, lcancel := context.WithTimeout(ctx, 10*time.Second)
	lk, err := m.Store.LockComputer(lctx, computerID)
	lcancel()
	if err != nil {
		m.end(computerID)
		if errors.Is(err, placement.ErrComputerLocked) {
			return no(ErrMoveBusy)
		}
		return no(fmt.Errorf("lock the computer: %w", err))
	}
	m.mu.Lock()
	if m.locks == nil {
		m.locks = make(map[string]*placement.ComputerLock)
	}
	m.locks[computerID] = lk
	m.mu.Unlock()
	release := func() {
		m.mu.Lock()
		delete(m.locks, computerID)
		m.mu.Unlock()
		lk.Unlock()
		m.end(computerID)
	}
	p, err := m.Store.GetComputer(ctx, computerID)
	if err != nil {
		release()
		return no(fmt.Errorf("read placement: %w", err))
	}
	c, err := m.Computer(ctx, computerID)
	if err != nil {
		release()
		return no(fmt.Errorf("find computer: %w", err))
	}
	return p, c, lk, release, nil
}

// lockPID is the backend of the computer's lock connection while an act holds it
// (for tests and logs), or 0.
func (m *Mover) lockPID(computerID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.locks[computerID].PID()
}

// Move starts a move, forward only. It refuses a row that is moving or says it
// is stuck: those are resumed or abandoned, not started over.
func (m *Mover) Move(ctx context.Context, req MoveRequest) (MoveReceipt, error) {
	pm, err := m.Prepare(ctx, req)
	if err != nil {
		return MoveReceipt{}, err
	}
	return pm.Run(ctx)
}

// PreparedMove is a move that holds the computer (the lock) and has been granted
// the hold (the row says holding@hold): everything that can refuse it has
// happened. Run does the rest; Cancel gives the lock back without doing it.
type PreparedMove struct {
	run  *moveRun
	done func()
}

// Prepare takes the computer's lock, checks the row, runs the preflight and has
// the hold granted by a compare-and-swap. Nothing destructive has happened when it
// returns; an HTTP caller answers 202 only after it succeeds.
func (m *Mover) Prepare(ctx context.Context, req MoveRequest) (*PreparedMove, error) {
	if req.TargetSite == "" {
		return nil, errors.New("a target site is required")
	}
	p, c, lk, done, err := m.enter(ctx, req.ComputerID)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*PreparedMove, error) {
		done()
		return nil, err
	}
	if req.ExpectedEpoch <= 0 {
		return fail(errors.New("a move names the placement epoch of the row it read (expected_epoch)"))
	}
	if p.Epoch != req.ExpectedEpoch {
		return fail(fmt.Errorf("%w (the row is at epoch %d, not %d)", ErrRowChanged, p.Epoch, req.ExpectedEpoch))
	}
	if p.State == placement.StateMoving || p.State == placement.StateRecovering || p.Stuck != "" {
		if kind, step := placement.SplitStuck(p.Stuck); kind == placement.StuckAbandoning {
			return fail(fmt.Errorf("%w (%s, %s): an abandon is unfinished at %s: run abandon again", ErrMoveStuck, p.State, p.Stuck, step))
		}
		return fail(fmt.Errorf("%w (%s, %s)", ErrMoveStuck, p.State, p.Stuck))
	}
	if p.State != placement.StatePlaced {
		return fail(fmt.Errorf("the placement is %s: no move", p.State))
	}
	if p.SiteID == req.TargetSite {
		return fail(ErrAlreadyPlaced) // a move to where it is is not a move
	}
	if _, err := m.Store.Site(ctx, req.TargetSite); err != nil {
		return fail(fmt.Errorf("%w: target site %q: %v", ErrPreflight, req.TargetSite, err))
	}
	run := &moveRun{m: m, c: c, req: req, row: p, lock: lk}
	if err := run.prepare(ctx); err != nil {
		return fail(err)
	}
	return &PreparedMove{run: run, done: done}, nil
}

// Run does the rest of the move and gives the lock back.
func (pm *PreparedMove) Run(ctx context.Context) (rc MoveReceipt, err error) {
	defer pm.done()
	defer func() {
		if rec := recover(); rec != nil {
			rc, err = pm.run.afterPanic(rec)
		}
	}()
	return pm.run.proceed(ctx)
}

// afterPanic ends an act that panicked: the panic is logged with its stack, the row
// is marked stuck with the reason (the act's lock is released by the caller's
// defer), and the process lives. The detached acts run outside net/http's own
// recover.
func (r *moveRun) afterPanic(rec any) (MoveReceipt, error) {
	if r.unheldCleared {
		// The row was already cleared and the abandoner told so: marking it stuck
		// now would make that answer false.
		r.m.logf("<3>the act of %s panicked after it cleared its row (the row stays clear): %v\n%s", r.c.ComputerID, rec, debug.Stack())
		return r.rc, fmt.Errorf("the act panicked after its row was cleared: %v", rec)
	}
	r.m.logf("<3>COLD-MOVE-STUCK computer=%s: the act panicked: %v\n%s", r.c.ComputerID, rec, debug.Stack())
	return r.stop(context.Background(), "panic", fmt.Errorf("the act panicked: %v", rec))
}

// Seen is what the preflight said before the move was answered (its warnings,
// whether the computer was read busy).
func (pm *PreparedMove) Seen() MoveReceipt { return pm.run.rc }

// Cancel gives the lock back without running (the hold was granted: the row says
// holding@hold and the operator resumes or abandons).
func (pm *PreparedMove) Cancel() { pm.done() }

// PreparedAct is a resume or an abandon that holds the computer (the lock) and
// has passed everything that can refuse it synchronously: the epoch, the state,
// the target, the preflight and the grant of a hold, the claim of an abandon.
// Run does the rest and gives the lock back; Cancel gives the lock back without
// running (the row says what the act left, and the operator acts again).
type PreparedAct struct {
	run  func(ctx context.Context) (MoveReceipt, error)
	done func()
	mr   *moveRun // for afterPanic
	// seen is the receipt as the preflight left it, for the answer's note.
	seen MoveReceipt
}

// Seen is what the preflight said before the act was answered (its warnings,
// whether the computer was read busy).
func (pa *PreparedAct) Seen() MoveReceipt { return pa.seen }

// Run does the rest of the act and gives the lock back.
func (pa *PreparedAct) Run(ctx context.Context) (rc MoveReceipt, err error) {
	defer pa.done()
	defer func() {
		if rec := recover(); rec != nil && pa.mr != nil {
			rc, err = pa.mr.afterPanic(rec)
		} else if rec != nil {
			panic(rec)
		}
	}()
	return pa.run(ctx)
}

// Cancel gives the lock back without running.
func (pa *PreparedAct) Cancel() { pa.done() }

// Resume is the operator's act on a stuck or interrupted move: forward again
// from the recorded step, every step before it verified again. It names the
// computer and the row epoch it expects, re-reads the row before every step and
// aborts if the row changed. It is PrepareResume and Run on one context; the
// operator's route runs the second half detached from the request.
func (m *Mover) Resume(ctx context.Context, computerID string, expectedEpoch int64, req MoveRequest) (MoveReceipt, error) {
	pa, err := m.PrepareResume(ctx, computerID, expectedEpoch, req)
	if err != nil {
		return MoveReceipt{}, err
	}
	return pa.Run(ctx)
}

// PrepareResume takes the computer's lock and does what can refuse a resume:
// the epoch, the state, the target, the preflight and the grant of the hold of a
// move that never wrote its row, and the gateway's acknowledgement of a moving
// row's fence. Nothing is stopped, copied or moved when it returns.
func (m *Mover) PrepareResume(ctx context.Context, computerID string, expectedEpoch int64, req MoveRequest) (*PreparedAct, error) {
	p, c, lk, done, err := m.enter(ctx, computerID)
	if err != nil {
		return nil, err
	}
	// A panic between the lock and the return must not leave the computer's lock
	// and in-process mark held forever: release, and let the panic go on.
	defer func() {
		if rec := recover(); rec != nil {
			done()
			panic(rec)
		}
	}()
	fail := func(err error) (*PreparedAct, error) {
		done()
		return nil, err
	}
	if p.Epoch != expectedEpoch {
		return fail(fmt.Errorf("%w (the row is at epoch %d, not %d)", ErrRowChanged, p.Epoch, expectedEpoch))
	}
	run := &moveRun{m: m, c: c, req: req, row: p, lock: lk}
	_ = run.hookAt("prepared")
	kind, step := placement.SplitStuck(p.Stuck)
	switch {
	case p.State == placement.StateMoving:
		if err := run.openMoving(ctx, p); err != nil {
			return fail(err)
		}
		if err := run.movingCanCarryTheWork(ctx); err != nil {
			return fail(err)
		}
		// The fence of this epoch is pushed again before any later step: a move
		// that stopped at mark_moving may never have told the gateway.
		if err := m.Fence.FenceAndAwaitAck(ctx, p); err != nil {
			return fail(fmt.Errorf("the gateway has not acknowledged epoch %d: %w", p.Epoch, err))
		}
		return &PreparedAct{run: run.forward, done: done, seen: run.rc, mr: run}, nil
	case p.State == placement.StatePlaced && kind == placement.StuckFailed && (step == StepSupersede || step == StepComplete) && reasonField(p.Reason, "source") != "":
		// A completed move whose last steps did not finish: finish them. The row is
		// placed on the target (a completion that committed and then failed to say so
		// is the same row).
		run.rc = MoveReceipt{MoveID: moveIDOf(p.Reason), ComputerID: c.ComputerID, Source: reasonField(p.Reason, "source"), Target: p.SiteID, EpochMoving: p.Epoch, EpochFinal: p.Epoch, StartedAt: m.now()}
		if run.src, err = m.Endpoints(ctx, run.rc.Source); err != nil {
			return fail(err)
		}
		if run.dst, err = m.Endpoints(ctx, run.rc.Target); err != nil {
			return fail(err)
		}
		return &PreparedAct{run: run.finishBookkeeping, done: done, mr: run}, nil
	case p.State == placement.StatePlaced && (kind == placement.StuckHolding || kind == placement.StuckFailed):
		// The move never wrote its row (whatever an earlier completed move left in
		// the reason): its first steps are done again (the hold is idempotent). The
		// target is named again by the operator.
		target := req.TargetSite
		if target == "" {
			target = reasonField(p.Reason, "target") // recorded where the hold was granted
		}
		if target == "" || target == p.SiteID {
			return fail(fmt.Errorf("%w: a resume of a move that never wrote its row names a target site other than the source", ErrBadTarget))
		}
		if _, err := m.Store.Site(ctx, target); err != nil {
			return fail(fmt.Errorf("%w: %q: %v", ErrBadTarget, target, err))
		}
		req.TargetSite = target
		req.ComputerID = computerID
		run.req = req
		run.resuming = true
		if err := run.prepare(ctx); err != nil {
			return fail(err)
		}
		return &PreparedAct{run: run.proceed, done: done, seen: run.rc, mr: run}, nil
	}
	return fail(fmt.Errorf("%w (%s, %s): an abandon under way is finished by abandoning again", ErrNothingToDo, p.State, p.Stuck))
}

// Abandon is the operator's rollback of a stuck or interrupted move, one guarded
// procedure. The claim moves the row to `recovering` (no start is admitted in it)
// at the next epoch; only after the target is proven down, the gateway has
// acknowledged, the tape head equals the recorded one and the image is back does
// the row become `placed` on the source, and then the source starts. Re-running it
// finishes what it began.
func (m *Mover) Abandon(ctx context.Context, computerID string, expectedEpoch int64) (MoveReceipt, error) {
	pa, err := m.PrepareAbandon(ctx, computerID, expectedEpoch)
	if err != nil {
		return MoveReceipt{}, err
	}
	return pa.Run(ctx)
}

// PrepareAbandon takes the computer's lock and does what can refuse an abandon:
// the epoch and the state, and the claim of a held row that never wrote its
// moving row (a write of the row, made before the act is answered).
func (m *Mover) PrepareAbandon(ctx context.Context, computerID string, expectedEpoch int64) (*PreparedAct, error) {
	p, c, lk, done, err := m.enter(ctx, computerID)
	if err != nil {
		// A move that is only waiting for the computer to be idle holds the lock
		// and has changed nothing: the abandon ends the wait, and the move ends
		// unmarked. That is the whole of the abandon.
		if errors.Is(err, ErrMoveBusy) {
			ok, cerr := m.CancelWait(computerID, expectedEpoch)
			if cerr != nil {
				return nil, cerr
			}
			if ok {
				return nil, ErrWaitCancelled
			}
		}
		return nil, err
	}
	defer func() {
		if rec := recover(); rec != nil {
			done()
			panic(rec)
		}
	}()
	fail := func(err error) (*PreparedAct, error) {
		done()
		return nil, err
	}
	if p.Epoch != expectedEpoch {
		return fail(fmt.Errorf("%w (the row is at epoch %d, not %d)", ErrRowChanged, p.Epoch, expectedEpoch))
	}
	run := &moveRun{m: m, c: c, row: p, lock: lk}
	_ = run.hookAt("prepared")
	kind, step := placement.SplitStuck(p.Stuck)
	switch {
	case p.State == placement.StateMoving:
		if err := run.openMoving(ctx, p); err != nil {
			return fail(err)
		}
		return &PreparedAct{run: run.abandonMoving, done: done, mr: run}, nil
	case (p.State == placement.StateRecovering || p.State == placement.StatePlaced) && (kind == placement.StuckAbandoning || kind == placement.StuckDiverged) && p.Stuck != "":
		// The abandon was claimed: go on from there. The target (if any) is in the reason.
		run.rc = MoveReceipt{MoveID: moveIDOf(p.Reason), ComputerID: c.ComputerID, Source: p.SiteID, Target: reasonField(p.Reason, "target"), EpochMoving: p.Epoch - 1, EpochFinal: p.Epoch, StartedAt: m.now()}
		return &PreparedAct{run: func(ctx context.Context) (MoveReceipt, error) { return run.finishAbandon(ctx, p) }, done: done, mr: run}, nil
	case p.State == placement.StatePlaced && (kind == placement.StuckHolding || kind == placement.StuckFailed) && step != StepSupersede && step != StepComplete:
		reason := fmt.Sprintf("move:%s reclaimed held:%d", newMoveID(), p.Epoch+1)
		back, err := m.Store.Reclaim(ctx, computerID, p.Epoch, p.SiteID, reason)
		if err != nil {
			return fail(fmt.Errorf("%w: %v", ErrRowChanged, err))
		}
		run.row = back
		run.rc = MoveReceipt{MoveID: moveIDOf(back.Reason), ComputerID: c.ComputerID, Source: p.SiteID, EpochBefore: p.Epoch, EpochFinal: back.Epoch, StartedAt: m.now()}
		return &PreparedAct{run: func(ctx context.Context) (MoveReceipt, error) { return run.finishAbandon(ctx, back) }, done: done, mr: run}, nil
	}
	return fail(fmt.Errorf("%w (%s, %s)", ErrNothingToDo, p.State, p.Stuck))
}

// RestartInPlace starts again, on the site it is placed on, a computer whose
// process is gone there (a crash of the guest, a reboot of the site). The
// placement does not change: same site, same epoch. The site was never told
// to stop it, so it left no stop floor, and its start accepts the restart of
// an image it already verified. The boot epoch is new and reserved at home,
// and the credential is minted for the placement as it stands.
//
// It is for a computer simply placed on a site. Home restarts its own
// computers; a row a move marked is that move's to resume or abandon. A
// computer that runs is left alone.
func (m *Mover) RestartInPlace(ctx context.Context, computerID string, expectedEpoch int64) (MoveReceipt, error) {
	p, c, lk, done, err := m.enter(ctx, computerID)
	if err != nil {
		return MoveReceipt{}, err
	}
	defer done()
	if p.Epoch != expectedEpoch {
		return MoveReceipt{}, fmt.Errorf("%w (the row is at epoch %d, not %d)", ErrRowChanged, p.Epoch, expectedEpoch)
	}
	home, err := m.home(ctx)
	if err != nil {
		return MoveReceipt{}, err
	}
	if p.State != placement.StatePlaced || p.Stuck != "" || p.SiteID == home {
		return MoveReceipt{}, fmt.Errorf("%w (%s on %s, %q): a restart in place is for a computer placed on a site with no move's mark", ErrNothingToDo, p.State, p.SiteID, p.Stuck)
	}
	ep, err := m.Endpoints(ctx, p.SiteID)
	if err != nil {
		return MoveReceipt{}, err
	}
	run := &moveRun{m: m, c: c, row: p, lock: lk, src: ep}
	run.rc = MoveReceipt{MoveID: newMoveID(), ComputerID: c.ComputerID, Source: p.SiteID, EpochBefore: p.Epoch, EpochFinal: p.Epoch, StartedAt: m.now()}
	if w := m.placedWarning(ctx, c.ComputerID, p.SiteID); w != "" {
		run.rc.Warnings = append(run.rc.Warnings, w)
	}
	st, err := ep.Status(ctx, c, p.Epoch)
	if err != nil {
		return MoveReceipt{}, fmt.Errorf("the site's status cannot be read: %w", err)
	}
	if st.Unknown {
		return MoveReceipt{}, fmt.Errorf("%w: the site %s cannot say whether it runs the computer", ErrSiteNotDown, p.SiteID)
	}
	if st.Running {
		if st.StartedAtMove != p.Epoch {
			return MoveReceipt{}, fmt.Errorf("%w: the site %s runs the computer under placement epoch %d, not %d", ErrSiteNotDown, p.SiteID, st.StartedAtMove, p.Epoch)
		}
		// It runs under this placement: nothing is started. Its address is
		// bound all the same (the bind is idempotent): an earlier restart
		// whose bind failed left a running guest nobody can reach, and this
		// is how the retry finishes it.
		if err := run.alive(); err != nil {
			return MoveReceipt{}, err
		}
		if err := run.bindGuestAt(ctx, p.SiteID, p.Epoch); err != nil {
			return MoveReceipt{}, fmt.Errorf("the computer runs on %s but its address could not be bound: %w", p.SiteID, err)
		}
		run.rc.Outcome = "already running"
		run.rc.FinishedAt = m.now()
		return run.rc, nil
	}
	// Still ours, and still the row that was read: the lock is held, and the
	// row is read again after the site's answer.
	if err := run.stillPlaced(ctx, p); err != nil {
		return MoveReceipt{}, err
	}
	m.logf("restart in place of %s on %s at placement epoch %d", c.ComputerID, p.SiteID, p.Epoch)
	if err := run.restartSource(ctx, p); err != nil {
		return MoveReceipt{}, fmt.Errorf("restart on %s: %w", p.SiteID, err)
	}
	if err := run.alive(); err != nil {
		return MoveReceipt{}, err
	}
	if err := run.bindGuestAt(ctx, p.SiteID, p.Epoch); err != nil {
		return MoveReceipt{}, fmt.Errorf("the computer runs on %s but its address could not be bound again (run the restart again to bind it): %w", p.SiteID, err)
	}
	run.rc.Outcome = "restarted"
	run.rc.FinishedAt = m.now()
	return run.rc, nil
}

// BindInPlace binds the address of a computer that runs on its site under the
// current placement, and starts nothing. It is the "already running" half of
// RestartInPlace on its own, for the site watch: a refresh in place (or a
// restart) cut by the site's controller restarting leaves the guest running
// with no address bound at home, and a watch that restarted a computer to bind
// it could boot one that had just died. It acts only on what the site says now:
// running, known, started under this placement epoch (ErrSiteNotRunning
// otherwise, so a stale VM is never bound). The bind is idempotent and is made
// at the epoch read under the computer's lock (BindSiteGuest refuses a row that
// has moved on); a move or refresh holding the computer is refused as busy.
func (m *Mover) BindInPlace(ctx context.Context, computerID string, expectedEpoch int64) (MoveReceipt, error) {
	p, c, lk, done, err := m.enter(ctx, computerID)
	if err != nil {
		return MoveReceipt{}, err
	}
	defer done()
	if p.Epoch != expectedEpoch {
		return MoveReceipt{}, fmt.Errorf("%w (the row is at epoch %d, not %d)", ErrRowChanged, p.Epoch, expectedEpoch)
	}
	home, err := m.home(ctx)
	if err != nil {
		return MoveReceipt{}, err
	}
	if p.State != placement.StatePlaced || p.Stuck != "" || p.SiteID == home {
		return MoveReceipt{}, fmt.Errorf("%w (%s on %s, %q): a bind in place is for a computer placed on a site with no move's mark", ErrNothingToDo, p.State, p.SiteID, p.Stuck)
	}
	ep, err := m.Endpoints(ctx, p.SiteID)
	if err != nil {
		return MoveReceipt{}, err
	}
	run := &moveRun{m: m, c: c, row: p, lock: lk, src: ep}
	run.rc = MoveReceipt{MoveID: newMoveID(), ComputerID: c.ComputerID, Source: p.SiteID, EpochBefore: p.Epoch, EpochFinal: p.Epoch, StartedAt: m.now()}
	st, err := ep.Status(ctx, c, p.Epoch)
	if err != nil {
		return MoveReceipt{}, fmt.Errorf("the site's status cannot be read: %w", err)
	}
	if st.Unknown || !st.Running || st.StartedAtMove != p.Epoch {
		return MoveReceipt{}, fmt.Errorf("%w (running %v, unknown %v, started under placement epoch %d, row at %d)", ErrSiteNotRunning, st.Running, st.Unknown, st.StartedAtMove, p.Epoch)
	}
	if err := run.alive(); err != nil {
		return MoveReceipt{}, err
	}
	if err := run.bindGuestAt(ctx, p.SiteID, p.Epoch); err != nil {
		return MoveReceipt{}, fmt.Errorf("the computer runs on %s but its address could not be bound: %w", p.SiteID, err)
	}
	run.rc.Outcome = "bound"
	run.rc.FinishedAt = m.now()
	return run.rc, nil
}

// restartStopper is an endpoint that can stop a computer for a restart in
// place: a planned stop (the guest's marker first) that leaves no stop floor.
// A site's client has it; home does not need it (its deploy refreshes its own
// computers).
type restartStopper interface {
	StopForRestart(ctx context.Context, c MoveComputer, placementEpoch, bootEpoch int64, target string, allowBusy bool) error
	// StopIfUnwritable stops only a guest that answers that its disk is
	// read-only.
	StopIfUnwritable(ctx context.Context, c MoveComputer, placementEpoch, bootEpoch int64) error
}

// RefreshInPlace gives a computer that runs on a site the guest release home
// is on, without moving it: a planned stop there (the guest writes its
// planned-restart marker; a busy guest is refused unless allowBusy) and a
// start in place, which boots the release the site boots now. The placement
// does not change: same site, same epoch.
//
// It acts only when that would deliver something: the site must boot home's
// release (ErrSiteLacksRelease otherwise: the site has not taken it yet), and
// a computer already running it is left alone ("already current"). It is for
// a computer simply placed on a site that runs it under this placement.
//
// If the start fails after the stop, the computer is down with no stop floor
// and no mark: a restart in place (the operator's, or the site watcher's)
// starts it. The error says so.
func (m *Mover) RefreshInPlace(ctx context.Context, computerID string, expectedEpoch int64, allowBusy bool) (MoveReceipt, error) {
	p, c, lk, done, err := m.enter(ctx, computerID)
	if err != nil {
		return MoveReceipt{}, err
	}
	defer done()
	if p.Epoch != expectedEpoch {
		return MoveReceipt{}, fmt.Errorf("%w (the row is at epoch %d, not %d)", ErrRowChanged, p.Epoch, expectedEpoch)
	}
	home, err := m.home(ctx)
	if err != nil {
		return MoveReceipt{}, err
	}
	if p.State != placement.StatePlaced || p.Stuck != "" || p.SiteID == home {
		return MoveReceipt{}, fmt.Errorf("%w (%s on %s, %q): a refresh in place is for a computer placed on a site with no move's mark", ErrNothingToDo, p.State, p.SiteID, p.Stuck)
	}
	target := ""
	if m.HomeRelease != nil {
		target = strings.TrimSpace(m.HomeRelease())
	}
	if target == "" {
		return MoveReceipt{}, ErrHomeReleaseUnknown
	}
	ep, err := m.Endpoints(ctx, p.SiteID)
	if err != nil {
		return MoveReceipt{}, err
	}
	stopper, ok := ep.(restartStopper)
	if !ok {
		return MoveReceipt{}, fmt.Errorf("%w: the site %s has no stop for a restart", ErrNothingToDo, p.SiteID)
	}
	run := &moveRun{m: m, c: c, row: p, lock: lk, src: ep, startRelease: target}
	run.rc = MoveReceipt{MoveID: newMoveID(), ComputerID: c.ComputerID, Source: p.SiteID, EpochBefore: p.Epoch, EpochFinal: p.Epoch, StartedAt: m.now()}
	if w := m.placedWarning(ctx, c.ComputerID, p.SiteID); w != "" {
		run.rc.Warnings = append(run.rc.Warnings, w)
	}
	st, err := ep.Status(ctx, c, p.Epoch)
	if err != nil {
		return MoveReceipt{}, fmt.Errorf("the site's status cannot be read: %w", err)
	}
	if st.Unknown || !st.Running || st.StartedAtMove != p.Epoch {
		return MoveReceipt{}, fmt.Errorf("%w (running %v, unknown %v, started under placement epoch %d, row at %d)", ErrSiteNotRunning, st.Running, st.Unknown, st.StartedAtMove, p.Epoch)
	}
	if st.GuestRelease != target {
		return MoveReceipt{}, fmt.Errorf("%w: %s boots %q, home is on %q", ErrSiteLacksRelease, p.SiteID, st.GuestRelease, target)
	}
	// What a restart there would boot for THIS computer: not always the
	// site's current release (the layered ring, the ring walk's hold). A site
	// that cannot say is asked nothing: without it, "behind" is a guess, and
	// the guess restarted a layered-ring computer twice (2026-12-05).
	if st.LaunchRelease == "" {
		return MoveReceipt{}, fmt.Errorf("%w: %s does not say which release it would boot for this computer", ErrSiteLacksRelease, p.SiteID)
	}
	if st.runsLaunchRelease() {
		run.rc.Outcome = "already current"
		run.rc.FinishedAt = m.now()
		return run.rc, nil
	}
	if err := run.stillPlaced(ctx, p); err != nil {
		return MoveReceipt{}, err
	}
	m.logf("refresh in place of %s on %s at placement epoch %d: from release %q to %q (home is on %q)", c.ComputerID, p.SiteID, p.Epoch, st.RunningRelease, st.LaunchRelease, target)
	// The stop first, the address after it. A refusal (a busy guest, a boot
	// that is no longer the one seen) leaves the guest running and bound,
	// untouched. A move releases the address BEFORE its stop because its
	// computer is leaving the site; this one stays, and a computer down on its
	// site with its address still bound is the state a restart in place
	// already starts from.
	if err := stopper.StopForRestart(ctx, c, p.Epoch, st.BootEpoch, target, allowBusy); err != nil {
		if errors.Is(err, ErrComputerBusy) {
			return MoveReceipt{}, err
		}
		return MoveReceipt{}, fmt.Errorf("the planned stop on %s (if it left the computer down, a restart in place starts it): %w", p.SiteID, err)
	}
	const downNote = "the computer was stopped on %s for a refresh and %s (a restart in place starts it and binds its address): %w"
	if err := run.alive(); err != nil {
		return MoveReceipt{}, fmt.Errorf(downNote, p.SiteID, "this act lost the computer's lock", err)
	}
	if err := m.Store.ReleaseSiteGuests(ctx, p.ComputerID); err != nil {
		return MoveReceipt{}, fmt.Errorf(downNote, p.SiteID, "its address could not be released", err)
	}
	if err := run.restartSource(ctx, p); err != nil {
		return MoveReceipt{}, fmt.Errorf(downNote, p.SiteID, "its start failed", err)
	}
	const upNote = "the computer runs on %s on the new release but its address is not bound (run the restart in place to bind it): %w"
	if err := run.alive(); err != nil {
		return MoveReceipt{}, fmt.Errorf(upNote, p.SiteID, err)
	}
	if err := run.bindGuestAt(ctx, p.SiteID, p.Epoch); err != nil {
		return MoveReceipt{}, fmt.Errorf(upNote, p.SiteID, err)
	}
	run.rc.Outcome = "refreshed"
	run.rc.FinishedAt = m.now()
	return run.rc, nil
}

// ReportStuck is what vmctl does at start: it reports, loudly, every row that
// needs an operator (a stuck mark, or a move whose process is gone). It acts on none.
func (m *Mover) ReportStuck(ctx context.Context) []placement.Placement {
	rows := m.StuckMoves(ctx)
	for _, p := range rows {
		state := "stuck " + p.Stuck
		if p.Stuck == "" {
			state = "interrupted (its process is gone)"
		}
		note := ""
		if kind, _ := placement.SplitStuck(p.Stuck); kind == placement.StuckHolding && p.State == placement.StatePlaced {
			note = " (the computer may still be RUNNING: a move waiting for it to be idle dies here)"
		}
		m.logf("<3>COLD-MOVE-STUCK computer=%s state=%s epoch=%d: %s%s: resume or abandon it (docs/reference/COLD-MOVE.md)", p.ComputerID, p.State, p.Epoch, state, note)
	}
	return rows
}

// StuckMoves lists the rows that need an operator: the health count reads it.
func (m *Mover) StuckMoves(ctx context.Context) []placement.Placement {
	// One query, no lock taken: a moving row with no mark is a healthy move in
	// flight while some session holds its advisory lock (read from pg_locks), and
	// needs an operator only when none does (its process died).
	rows, err := m.Store.StuckRowsNeedingOperator(ctx)
	if err != nil {
		m.logf("<3>the stuck moves cannot be read: %v", err)
		return nil
	}
	// A row whose act runs in this process needs no operator: a move that is
	// waiting for a busy computer to be idle carries holding@hold for up to
	// twenty minutes and is healthy.
	live := rows[:0:0]
	for _, p := range rows {
		if !m.InFlight(p.ComputerID) {
			live = append(live, p)
		}
	}
	return live
}

// ---- the forward procedure ---------------------------------------------------------

func (r *moveRun) endpoints(ctx context.Context, source, target string) error {
	var err error
	if r.src, err = r.m.Endpoints(ctx, source); err != nil {
		return fmt.Errorf("source site %s: %w", source, err)
	}
	if r.dst, err = r.m.Endpoints(ctx, target); err != nil {
		return fmt.Errorf("target site %s: %w", target, err)
	}
	return nil
}

// openMoving sets up an act on a moving row from the ROW alone: its source, target,
// epoch, tape head and image checksum. A receipt file decides nothing.
func (r *moveRun) openMoving(ctx context.Context, p placement.Placement) error {
	if p.TargetSiteID == "" {
		return errors.New("the placement reads moving with no target: it is resolved by hand")
	}
	head, _ := reasonHead(p.Reason)
	r.row = p
	r.rc = MoveReceipt{MoveID: moveIDOf(p.Reason), ComputerID: r.c.ComputerID, Source: p.SiteID, Target: p.TargetSiteID,
		EpochBefore: p.Epoch - 1, EpochMoving: p.Epoch, HeadBefore: head, ImageSHA256Source: reasonField(p.Reason, "sha"), StartedAt: r.m.now()}
	r.req.TargetSite = p.TargetSiteID
	r.req.ComputerID = r.c.ComputerID
	return r.endpoints(ctx, p.SiteID, p.TargetSiteID)
}

// step runs fn as a timed, recorded step and then the crash hook. A failure is
// returned as it is; the caller writes it to the row.
// alive checks the act's lock connection before every step: a lost one ends the
// act, which records nothing further (the lock died with the connection, so
// another act may already hold the computer).
func (r *moveRun) alive() error {
	if r.lock == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.lock.Alive(ctx); err != nil {
		r.lost = true
		return fmt.Errorf("%w: %v", ErrLockLost, err)
	}
	return nil
}

// stillPlaced is the last look before a stop or a start of a computer that
// stays where it is: the lock is still held, and the row, read again after the
// site's answer, is the one that was read.
func (r *moveRun) stillPlaced(ctx context.Context, p placement.Placement) error {
	if err := r.alive(); err != nil {
		return err
	}
	cur, err := r.m.Store.GetComputer(ctx, p.ComputerID)
	if err != nil {
		return err
	}
	if cur.Epoch != p.Epoch || cur.State != placement.StatePlaced || cur.SiteID != p.SiteID || cur.Stuck != "" {
		return fmt.Errorf("%w (now %s on %s at epoch %d)", ErrRowChanged, cur.State, cur.SiteID, cur.Epoch)
	}
	return nil
}

// hookAt is the test's crash or pause at a named point inside an act.
func (r *moveRun) hookAt(name string) error {
	if r.m.hook != nil {
		if err := r.m.hook(name); err != nil {
			r.crashed = true
			return err
		}
	}
	return nil
}

func (r *moveRun) step(name string, fn func() (string, error)) error {
	if err := r.alive(); err != nil {
		return err
	}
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
			r.m.logf("the report of the move of %s is not saved (it is a report; nothing is lost): %v", r.c.ComputerID, err)
		}
	}
}

// stop ends the act at a step: it writes "<kind>@<step>" to the row, the one
// place the fact lives, and returns the failure. Nothing is undone. A crash
// (the test hook) ends the act with no write at all.
func (r *moveRun) stop(ctx context.Context, step string, err error) (MoveReceipt, error) {
	return r.stopKind(ctx, step, err, placement.StuckFailed)
}

// stopKind is stop with the kind the mark carries.
func (r *moveRun) stopKind(ctx context.Context, step string, err error, kind string) (MoveReceipt, error) {
	if r.crashed || r.lost || errors.Is(err, errCrashed) || ctx.Err() != nil {
		return MoveReceipt{}, err
	}
	if aerr := r.alive(); aerr != nil {
		return MoveReceipt{}, aerr // the lock is gone: nothing more is written
	}
	r.rc.Error = fmt.Sprintf("%s: %v", step, err)
	if cur, gerr := r.m.Store.GetComputer(ctx, r.c.ComputerID); gerr == nil && cur.Epoch == r.row.Epoch && cur.State == r.row.State {
		r.row = cur
		if serr := r.m.Store.SetStuck(ctx, r.c.ComputerID, cur.Epoch, cur.State, placement.StuckMark(kind, step)); serr != nil {
			r.m.logf("<3>COLD-MOVE-STUCK computer=%s step=%s could NOT be written to the row (%v): %v", r.c.ComputerID, step, serr, err)
		}
	} else {
		r.m.logf("<3>COLD-MOVE-STUCK computer=%s step=%s: the row is not the one this act wrote, so nothing was written: %v", r.c.ComputerID, step, err)
	}
	r.rc.FinishedAt = r.m.now()
	r.save("stuck")
	r.m.logf("<3>COLD-MOVE-STUCK computer=%s step=%s: %v", r.c.ComputerID, step, err)
	return MoveReceipt{}, &MoveFailure{Step: step, Err: err}
}

// ours re-reads the row and requires it to be this act's moving row.
func (r *moveRun) ours(ctx context.Context) error {
	if err := r.alive(); err != nil {
		return err
	}
	cur, err := r.m.Store.GetComputer(ctx, r.c.ComputerID)
	if err != nil {
		return err
	}
	if cur.State != placement.StateMoving || cur.SiteID != r.rc.Source || cur.TargetSiteID != r.rc.Target || cur.Epoch != r.row.Epoch {
		return fmt.Errorf("%w (now %s on %s at epoch %d)", ErrRowChanged, cur.State, cur.SiteID, cur.Epoch)
	}
	r.row = cur
	return nil
}

// guestRelease is the release the computer boots on at a remote target: the one
// the operator named, else home's own. A remote target is never left to pick its
// current release silently, so with neither the move is refused. A target that
// mints its own credentials (home's own host) needs none.
func (r *moveRun) guestRelease(row placement.Placement) (string, error) {
	if r.dst != nil && r.dst.MintsOwnCredentials() {
		return r.req.GuestRelease, nil
	}
	// The release the hold recorded wins over everything: a deploy of home, or an
	// operator's later request, between the steps of one move does not change it.
	if rel := recordedRelease(row); rel != "" {
		return rel, nil
	}
	if rel := strings.TrimSpace(r.req.GuestRelease); rel != "" {
		return rel, nil
	}
	if r.m.HomeRelease != nil {
		if rel := strings.TrimSpace(r.m.HomeRelease()); rel != "" {
			return rel, nil
		}
	}
	return "", fmt.Errorf("%w: home cannot say which guest release the computer runs on, so the site would boot a release of its own choosing; name guest_release in the request", ErrPreflight)
}

// siteCarriesTheWork refuses a move to a site whose relay is closed to a route
// this computer's work needs (station G1 of the paper-on-a-site design): the
// platform computer publishes, so a site that refuses its publication route
// cannot hold it. It is a correctness refusal read from the relay's own
// allowlist: no setting turns it off and it ends by itself when the routes are
// relayed. A move to home is never asked. An ordinary computer is admitted with
// what a computer on a site cannot do today, said in its receipt.
func (r *moveRun) siteCarriesTheWork(ctx context.Context) error {
	// Home's own host is the one endpoint that mints its own credentials: that,
	// not a read of the sites table, says the target is home, so a move to home
	// never depends on the table being readable.
	if r.dst != nil && r.dst.MintsOwnCredentials() {
		return nil
	}
	class, closed, err := r.m.closedAtRelay(ctx, r.c.ComputerID)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrPreflight, err)
	}
	if len(closed) > 0 {
		state := "nothing was held, fenced or copied"
		if r.resuming {
			state = "the computer is already stopped with its image aside: abandon it"
		}
		return fmt.Errorf("%w: computer %s (class %s) cannot do its work from site %s: %d route(s) it needs are closed at the site's relay: %s; %s",
			ErrPreflight, r.c.ComputerID, class, r.req.TargetSite, len(closed), closedNames(closed), state)
	}
	r.rc.Warnings = append(r.rc.Warnings, r.m.limitsWarning())
	return nil
}

func closedNames(closed []siterelay.Need) string {
	names := make([]string, 0, len(closed))
	for _, n := range closed {
		names = append(names, n.String())
	}
	return strings.Join(names, "; ")
}

func (m *Mover) relayRule() func(int, string, string) bool {
	if m.RelayAllows != nil {
		return m.RelayAllows
	}
	return siterelay.Allowed
}

// classOf is the class the computer's work is judged by. A mover with no source
// of classes, an error, and an empty or unknown class are all errors.
func (m *Mover) classOf(ctx context.Context, computerID string) (string, error) {
	if m.Class == nil {
		return "", fmt.Errorf("this mover has no source of computer classes, so what computer %s needs of a site is not known", computerID)
	}
	class, err := m.Class(ctx, computerID)
	if err != nil {
		return "", fmt.Errorf("the class of computer %s cannot be read, so what its work needs of a site is not known: %v", computerID, err)
	}
	if _, known := siterelay.NeedsOf(class); !known {
		return class, fmt.Errorf("computer %s has class %q, which the need table does not know: a class is given its row before it is moved to a site", computerID, class)
	}
	return class, nil
}

// closedAtRelay is the one question G1 and the health read ask: which of the
// routes this computer's class needs does the relay not carry.
func (m *Mover) closedAtRelay(ctx context.Context, computerID string) (string, []siterelay.Need, error) {
	class, err := m.classOf(ctx, computerID)
	if err != nil {
		return class, nil, err
	}
	needs, _ := siterelay.NeedsOf(class)
	return class, siterelay.ClosedBy(needs, m.relayRule()), nil
}

// limitsWarning says what any computer on a site cannot do today.
func (m *Mover) limitsWarning() string {
	var said []string
	for _, n := range siterelay.LimitsBy(m.relayRule()) {
		said = append(said, n.Method+" "+n.Path+": "+n.Why)
	}
	said = append(said, siterelay.ModuleMirrorLimit)
	return "on a site this computer cannot do the following today: " + strings.Join(said, "; ")
}

// placedWarning is what a restart or a refresh of a computer already placed on a
// site says when that site's relay is closed to its class's needs. It never
// refuses: a refused start leaves the computer down, which is worse; the remedy
// is a move home.
func (m *Mover) placedWarning(ctx context.Context, computerID, siteID string) string {
	class, closed, err := m.closedAtRelay(ctx, computerID)
	switch {
	case err != nil:
		return fmt.Sprintf("it is not known whether site %s can carry this computer's work: %v", siteID, err)
	case len(closed) > 0:
		return fmt.Sprintf("WARNING: this computer (class %s) runs on site %s whose relay is closed to routes its work needs: %s; move it home", class, siteID, closedNames(closed))
	}
	return ""
}

// IncapablePlacement is a computer placed on a site whose relay does not carry
// what its class needs (or whose class cannot be said).
type IncapablePlacement struct {
	ComputerID string `json:"computer_id"`
	SiteID     string `json:"site_id"`
	Class      string `json:"class,omitempty"`
	Why        string `json:"why"`
}

// IncapablePlacements is G1's question over the placement table: every computer
// placed (not moving) on a site other than home whose relay is closed to what its
// class needs, or whose class is not known. One table read and the registry; no
// model, no loop. The health read asks it.
func (m *Mover) IncapablePlacements(ctx context.Context) ([]IncapablePlacement, error) {
	home, err := m.home(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := m.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []IncapablePlacement
	for _, p := range rows {
		if p.State != placement.StatePlaced || p.SiteID == home {
			continue
		}
		class, closed, err := m.closedAtRelay(ctx, p.ComputerID)
		switch {
		case err != nil:
			out = append(out, IncapablePlacement{ComputerID: p.ComputerID, SiteID: p.SiteID, Class: class, Why: err.Error()})
		case len(closed) > 0:
			out = append(out, IncapablePlacement{ComputerID: p.ComputerID, SiteID: p.SiteID, Class: class, Why: "closed at the relay: " + closedNames(closed)})
		}
	}
	return out, nil
}

// movingCanCarryTheWork is G1 for a resume of a row that is already moving
// toward a site (a move made before the check existed, or one the relay's table
// has since changed under). Forward is the failure the check exists to stop, so:
// when the target's relay is closed to what the computer needs and an abandon is
// still possible, the resume is refused and says "abandon it". An abandon is
// possible exactly while the row recorded a tape head and the tape still reads
// that head (abandonMoving's own test): once the target has started and
// appended (steps start, verify, bind, complete) or when no head was recorded,
// only forward remains, and the resume goes on carrying the warning in the
// answer and the receipt.
func (r *moveRun) movingCanCarryTheWork(ctx context.Context) error {
	if r.dst == nil || r.dst.MintsOwnCredentials() {
		return nil
	}
	// The resume is refused ONLY when every input was read and says: the site cannot
	// carry the work AND an abandon is still possible. An input that cannot be read
	// means "cannot tell": the move goes forward, with the warning naming what could
	// not be read, because refusing a row that may have only forward left strands
	// a computer that is down.
	class, closed, err := r.m.closedAtRelay(ctx, r.c.ComputerID)
	if err != nil {
		r.rc.Warnings = append(r.rc.Warnings, fmt.Sprintf("WARNING: it is not known whether site %s can carry this computer's work (%v); resuming forward", r.rc.Target, err))
		return nil
	}
	if len(closed) == 0 {
		return nil
	}
	head, recorded := reasonHead(r.row.Reason)
	if !recorded {
		r.rc.Warnings = append(r.rc.Warnings, r.onlyForwardWarning(class, closed, "no tape head was recorded"))
		return nil
	}
	now, herr := r.m.Tape.Head(ctx, r.c)
	if herr != nil {
		r.rc.Warnings = append(r.rc.Warnings, fmt.Sprintf("WARNING: resuming toward site %s whose relay is closed to routes this computer (class %s) needs: %s; whether an abandon is still possible is not known (the tape head cannot be read: %v), so the resume goes forward", r.rc.Target, class, closedNames(closed), herr))
		return nil
	}
	if now != head {
		r.rc.Warnings = append(r.rc.Warnings, r.onlyForwardWarning(class, closed, "the target appended after the hold"))
		return nil
	}
	return fmt.Errorf("%w: computer %s (class %s) cannot do its work from site %s: %d route(s) it needs are closed at the site's relay: %s; the move is fenced, the computer is stopped with its image aside, and an abandon is still possible: abandon it",
		ErrPreflight, r.c.ComputerID, class, r.rc.Target, len(closed), closedNames(closed))
}

func (r *moveRun) onlyForwardWarning(class string, closed []siterelay.Need, why string) string {
	return fmt.Sprintf("WARNING: resuming toward site %s whose relay is closed to routes this computer (class %s) needs: %s; an abandon is no longer possible (%s), so only forward remains; move it home afterwards", r.rc.Target, class, closedNames(closed), why)
}

// readBusy asks the source, without changing anything, whether the computer is
// busy, and says so in the receipt before any copy. A move that was not given
// allow_busy will find a busy computer's hold refused; it waits for an idle moment
// (the hold) and ends as `busy` if none comes. Nothing here refuses the move: the
// hold asks the guest, which decides. A source that cannot be read is said not
// to have been read, never taken for idle.
func (r *moveRun) readBusy(ctx context.Context, p placement.Placement) {
	if r.req.AllowBusy {
		return
	}
	be, ok := r.src.(busyEndpoint)
	if !ok {
		r.rc.Warnings = append(r.rc.Warnings, "whether the computer is busy was not read at the preflight (the source cannot be asked); the hold will ask and wait for an idle moment")
		return
	}
	reading, err := be.Busy(ctx, r.c, p.Epoch)
	if err != nil {
		r.rc.Warnings = append(r.rc.Warnings, fmt.Sprintf("whether the computer is busy was not read at the preflight (%v); the hold will ask and wait for an idle moment", err))
		return
	}
	if reading.Busy {
		asks, every := r.m.busyAsks()
		r.rc.BusyNow = true
		r.rc.Warnings = append(r.rc.Warnings, fmt.Sprintf("busy now (%s); the hold will need allow_busy or an idle moment: it asks %d times, once per %s, and the move ends as busy if none comes", reading.Detail, asks, every))
	}
}

// prepare is the part of a move from `placed` that can refuse it: the endpoints, the
// preflight, and the grant of the hold by compare-and-swap. Nothing destructive.
func (r *moveRun) prepare(ctx context.Context) error {
	m := r.m
	p := r.row
	if err := r.endpoints(ctx, p.SiteID, r.req.TargetSite); err != nil {
		return err
	}
	r.rc = MoveReceipt{MoveID: newMoveID(), ComputerID: r.c.ComputerID, Source: p.SiteID, Target: r.req.TargetSite,
		EpochBefore: p.Epoch, EpochMoving: p.Epoch + 1, StartedAt: m.now()}

	// preflight: nothing has changed; a refusal here is a refusal, not a stuck move.
	var srcImage ImageInfo
	if err := r.step(StepPreflight, func() (string, error) {
		if r.req.TargetSite == p.SiteID {
			return "", fmt.Errorf("%w: the target is the source", ErrPreflight)
		}
		site, err := m.Store.Site(ctx, r.req.TargetSite)
		if err != nil {
			return "", fmt.Errorf("%w: target site: %v", ErrPreflight, err)
		}
		if site.State != placement.SiteActive {
			return "", fmt.Errorf("%w: site %s is %s", ErrPreflight, site.ID, site.State)
		}
		if err := r.siteCarriesTheWork(ctx); err != nil {
			return "", err
		}
		if err := m.Fence.Ready(ctx); err != nil {
			return "", err
		}
		st, err := r.src.Status(ctx, r.c, p.Epoch)
		if err != nil {
			return "", fmt.Errorf("source status: %w", err)
		}
		srcImage = st.Image
		if !srcImage.Present && srcImage.Moved != p.Epoch+1 {
			return "", fmt.Errorf("%w: the source holds no data image", ErrPreflight)
		}
		rel, err := r.guestRelease(p)
		if err != nil {
			return "", err
		}
		r.req.GuestRelease = rel
		// Invariant: every instruction to the target in a move names the MOVING
		// epoch (the row's epoch plus one), because a warm copy raises its mark to
		// that epoch before the row says moving. The instruction names the epoch the move will use on the target
		// (the moving epoch, one above the row's): a warm copy of an earlier
		// try, even one a busy refusal ended, raised the target's high-water
		// mark to it, and a preflight below the mark is refused as stale.
		res, err := r.dst.Preflight(ctx, r.c, p.Epoch+1, PreflightNeed{VMID: r.c.VMID, DiskBytes: srcImage.Size, MemMiB: r.c.MachineMemSizeMib, GuestRelease: rel})
		if err != nil {
			return "", fmt.Errorf("target preflight: %w", err)
		}
		if !res.OK {
			return "", fmt.Errorf("%w: %v", ErrPreflight, res.Reasons)
		}
		r.readBusy(ctx, p)
		return "", nil
	}); err != nil {
		return err
	}
	grant := m.Store.BeginHold
	if r.resuming {
		grant = m.Store.ResumeHold
	}
	if err := r.alive(); err != nil {
		return err
	}
	if err := grant(ctx, p.ComputerID, p.Epoch, p.SiteID, r.req.TargetSite, fmt.Sprintf("move:%s hold target:%s%s", r.rc.MoveID, r.req.TargetSite, releaseField(r.req.GuestRelease, p.Epoch))); err != nil {
		if errors.Is(err, placement.ErrStale) {
			return fmt.Errorf("%w: the hold was not granted: another request holds the computer or the row moved", ErrRowChanged)
		}
		return fmt.Errorf("record the intent to hold the image: %w", err)
	}
	return nil
}

// proceed is the rest of a move from `placed`: the hold, the checksum, `moving`,
// then the forward steps.
func (r *moveRun) proceed(ctx context.Context) (MoveReceipt, error) {
	m := r.m
	p := r.row

	// warm: the image is copied while the computer still runs. It never fails
	// the move (see cold_move_warm.go); only a lost lock or a test's crash ends it.
	if err := r.warmPhase(ctx, p); err != nil {
		return r.stop(ctx, StepWarm, err)
	}

	// hold: the intent first (a crash after it leaves a row that says what to
	// look for), then ONE host operation under the source's gate. A busy computer
	// is asked again once an interval, up to a bound (Mover.BusyWait): the guest
	// holds new engineering while the last ask is fresh, so asking converges. When
	// none of the asks finds it idle the move ends as `busy`: the intent is cleared,
	// the computer never paused, and the receipt says so.
	m.mu.Lock()
	if m.waits == nil {
		m.waits = make(map[string]*holdWait)
	}
	hw := &holdWait{epoch: p.Epoch}
	m.waits[p.ComputerID] = hw
	m.mu.Unlock()
	// The registration ends with the ask loop, not with proceed: after the hold
	// succeeded an abandon is an ordinary refused act.
	defer m.leaveWait(p.ComputerID)
	var busyEnd error        // set when the asks ran out or an abandon ended the wait
	var cancelled *cancelReq // the abandon whose request the loop took
	// The one place the abandoner is answered: true only if the row was cleared.
	// A defer, so no path (error, panic, early return) leaves it waiting.
	defer func() {
		if cancelled != nil {
			cancelled.done <- r.unheldCleared
		}
	}()
	if err := r.step(StepHold, func() (string, error) {
		began := m.now()
		home, err := m.home(ctx)
		if err != nil {
			return "", err
		}
		asks, every := m.busyAsks()
		var img ImageInfo
		waitingAt := -1
		for ask := 1; ; ask++ {
			if req := m.takeCancel(p.ComputerID); req != nil {
				cancelled, busyEnd = req, ErrWaitCancelled
				return "", busyEnd
			}
			if img, err = r.holdOnce(ctx, p, home); !errors.Is(err, ErrComputerBusy) {
				break
			}
			// Nothing was stopped: the guest still runs and is bound.
			if ask >= asks {
				busyEnd = fmt.Errorf("%w: still busy after %d asks over %s", ErrComputerBusy, ask, time.Duration(ask-1)*every)
				return "", busyEnd
			}
			waitingAt = r.noteWaiting(waitingAt, ask, asks, every)
			sctx, wake := context.WithCancel(ctx)
			m.mu.Lock()
			hw.wake = wake
			pending := hw.req != nil
			m.mu.Unlock()
			var serr error
			if !pending {
				serr = m.sleep(sctx, every)
			}
			m.mu.Lock()
			hw.wake = nil
			m.mu.Unlock()
			woken := ctx.Err() == nil && sctx.Err() != nil // an abandon ended the sleep
			wake()
			if serr != nil && !woken {
				return "", serr // the act's own context ended, or the sleep failed
			}
			if cerr := r.alive(); cerr != nil {
				return "", cerr
			}
			if cerr := r.holdingStill(ctx, p); cerr != nil {
				return "", cerr
			}
		}
		if err != nil {
			return "", err
		}
		m.leaveWait(p.ComputerID) // the hold succeeded: no abandon can end a wait now
		r.rc.ImageBytes = img.Size
		// The time down counts from a hold this act made. An image the source
		// already held aside (a resume of a move that held and stopped) was
		// stopped by an earlier act, and its time is not known here.
		if img.Moved != p.Epoch+1 {
			r.holdStartedAt = began
		}
		return "", nil
	}); err != nil {
		if busyEnd != nil && errors.Is(err, busyEnd) {
			return r.endUnheld(ctx, p, busyEnd)
		}
		if errors.Is(err, ErrRowChanged) {
			return MoveReceipt{}, err
		}
		return r.stop(ctx, StepHold, err)
	}

	// checksum: two equal samples of the image checksum and the tape head.
	if err := r.step(StepChecksum, func() (string, error) {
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
		if sha == "" {
			return "", errors.New("the source checksum is empty")
		}
		r.rc.ImageSHA256Source, r.rc.HeadBefore = sha, head
		return "", nil
	}); err != nil {
		return r.stop(ctx, StepChecksum, err)
	}

	// mark moving: the guarded write that fences the source. Losing it touches
	// nothing: another vmctl wrote the row first and owns the computer.
	if err := r.step(StepMarkMoving, func() (string, error) {
		// The release as resolved (named, recorded at the hold, or home's), never
		// the request's possibly empty field.
		rel := r.req.GuestRelease
		if rel == "" {
			var rerr error
			if rel, rerr = r.guestRelease(p); rerr != nil {
				return "", rerr
			}
		}
		moving, err := BeginMoveFenced(ctx, m.Store, m.Fence, p.ComputerID, p.Epoch, p.SiteID, r.req.TargetSite, movingReason(r.rc.MoveID, r.rc.HeadBefore, r.rc.ImageSHA256Source, rel, p.Epoch))
		if err != nil && !errors.Is(err, ErrFenceNotAcknowledged) {
			return "", err
		}
		r.row = moving
		r.rc.EpochMoving = moving.Epoch
		if err != nil {
			if err := m.Fence.FenceAndAwaitAck(ctx, moving); err != nil {
				return "", err
			}
		}
		return "", nil
	}); err != nil {
		if errors.Is(err, placement.ErrStale) {
			return MoveReceipt{}, fmt.Errorf("%w: another vmctl wrote the placement first", ErrMoveInFlight)
		}
		return r.stop(ctx, StepMarkMoving, err)
	}
	return r.forward(ctx)
}

// noteWaiting puts the wait into the receipt as its own step, `waiting_idle`, with
// the ask count, saved while the move runs, so a read of the move can tell a wait
// from a stall. It returns the step's index for the next ask.
func (r *moveRun) noteWaiting(idx, ask, asks int, every time.Duration) int {
	detail := fmt.Sprintf("busy: ask %d of %d refused, asking again in %s", ask, asks, every)
	if idx < 0 {
		r.rc.Steps = append(r.rc.Steps, StepTiming{Step: "waiting_idle", StartedAt: r.m.now(), Detail: detail})
		idx = len(r.rc.Steps) - 1
	} else {
		r.rc.Steps[idx].Detail = detail
		r.rc.Steps[idx].Millis = r.m.now().Sub(r.rc.Steps[idx].StartedAt).Milliseconds()
	}
	r.save("in_progress")
	return idx
}

// holdOnce is one ask of the hold: the release of the source's address (a computer
// about to be stopped on a site is released from its address FIRST: a release that
// fails leaves it running and unbound, fails closed, where a release after the stop
// could leave an address the site may hand to a successor still bound to a stopped
// computer) and the one host operation. A refusal as busy leaves everything as it
// was: a running guest on a site is bound again at once.
func (r *moveRun) holdOnce(ctx context.Context, p placement.Placement, home string) (ImageInfo, error) {
	m := r.m
	if r.rc.Source != home {
		if err := m.Store.ReleaseSiteGuests(ctx, p.ComputerID); err != nil {
			return ImageInfo{}, fmt.Errorf("release the guest address before the stop: %w", err)
		}
	}
	img, err := r.src.QuiesceAndHold(ctx, r.c, p.Epoch, p.Epoch+1, r.req.AllowBusy)
	if err != nil && errors.Is(err, ErrComputerBusy) && r.rc.Source != home {
		// Between the release and here its address-only calls were refused, which
		// fails closed; the release cannot wait for the site's busy check, which
		// happens on the site.
		if berr := r.bindGuestAt(ctx, r.rc.Source, p.Epoch); berr != nil {
			// The computer runs and its address is not bound: this is not a
			// busy refusal to ask again over, and the row is not to read clean.
			m.logf("<3>COLD-MOVE-STUCK computer=%s: the hold was refused as busy and the running guest could not be bound again: %v", r.c.ComputerID, berr)
			return ImageInfo{}, fmt.Errorf("the hold was refused as busy and the running guest could not be bound again (it runs unbound; resume or abandon rebinds it): %v", berr)
		}
	}
	return img, err
}

// endUnheld ends a move whose hold never happened: the computer was never
// stopped, so the intent is cleared and the receipt says why. The row is cleared
// BEFORE the receipt says it is: a row that cannot be cleared stays marked
// holding@hold and the move is stuck there, not `busy`.
func (r *moveRun) endUnheld(ctx context.Context, p placement.Placement, why error) (MoveReceipt, error) {
	m := r.m
	if errors.Is(why, ErrWaitCancelled) {
		if herr := r.hookAt("wait_cancelled"); herr != nil { // a test's fault between the take and the clear
			return MoveReceipt{}, why
		}
	}
	if r.crashed || r.lost || ctx.Err() != nil {
		return MoveReceipt{}, why
	}
	if aerr := r.alive(); aerr != nil {
		return MoveReceipt{}, aerr
	}
	if serr := m.Store.SetStuck(ctx, p.ComputerID, p.Epoch, placement.StatePlaced, ""); serr != nil {
		return r.stop(ctx, StepHold, fmt.Errorf("%v; and the intent to hold could not be cleared: %w", why, serr))
	}
	r.unheldCleared = true
	_ = r.hookAt("unheld_cleared") // a test's fault after the clear
	outcome := "busy"
	if errors.Is(why, ErrWaitCancelled) {
		outcome = "abandoned"
	}
	r.rc.Error = fmt.Sprintf("%s: %v", StepHold, why)
	r.rc.FinishedAt = m.now()
	r.save(outcome)
	return r.rc, why
}

// forward is route_lag to receipt, for a row that says moving. Every step reads
// the row first; every failure stops and records.
func (r *moveRun) forward(ctx context.Context) (MoveReceipt, error) {
	m := r.m
	if err := r.ours(ctx); err != nil {
		return MoveReceipt{}, err
	}
	p := r.row
	size := r.rc.ImageBytes
	if size == 0 {
		st, err := r.src.Status(ctx, r.c, p.Epoch)
		if err != nil {
			return r.stop(ctx, StepCopy, err)
		}
		size = st.Image.Size
		r.rc.ImageBytes = size
	}
	if size == 0 {
		return r.stop(ctx, StepCopy, errors.New("the source image's size is not known"))
	}

	if err := r.step(StepRouteLag, func() (string, error) {
		return "", m.sleep(ctx, m.routeLag()-m.now().Sub(p.UpdatedAt))
	}); err != nil {
		return r.stop(ctx, StepRouteLag, err)
	}
	if err := r.ours(ctx); err != nil {
		return MoveReceipt{}, err
	}
	if err := r.step(StepCopy, func() (string, error) { return r.copyImage(ctx, p.Epoch, size) }); err != nil {
		return r.stop(ctx, StepCopy, err)
	}
	if err := r.ours(ctx); err != nil {
		return MoveReceipt{}, err
	}
	if err := r.step(StepStart, func() (string, error) { return r.startTarget(ctx, p) }); err != nil {
		return r.stopBind(ctx, StepStart, err)
	}
	if !r.holdStartedAt.IsZero() {
		r.rc.DownMillis = m.now().Sub(r.holdStartedAt).Milliseconds()
	}
	if err := r.ours(ctx); err != nil {
		return MoveReceipt{}, err
	}
	if err := r.step(StepVerify, func() (string, error) { return r.verify(ctx, p, size) }); err != nil {
		return r.stop(ctx, StepVerify, err)
	}
	if err := r.ours(ctx); err != nil {
		return MoveReceipt{}, err
	}
	if err := r.step(StepBind, func() (string, error) { return r.bindGuest(ctx, p) }); err != nil {
		return r.stopBind(ctx, StepBind, err)
	}
	if err := r.ours(ctx); err != nil {
		return MoveReceipt{}, err
	}
	if err := r.step(StepComplete, func() (string, error) {
		// The mark that says the supersede is still to do is written in the SAME
		// write as the completion.
		done, err := m.Store.CompleteMove(ctx, p.ComputerID, p.Epoch, p.TargetSiteID, "move:"+r.rc.MoveID+" done source:"+r.rc.Source, placement.StuckMark(placement.StuckFailed, StepSupersede))
		if err != nil {
			return "", err
		}
		r.row = done
		r.rc.EpochFinal = done.Epoch
		r.rc.PausedMillis = m.now().Sub(p.UpdatedAt).Milliseconds()
		if err := m.Fence.FenceAndAwaitAck(ctx, done); err != nil {
			// The epoch is unchanged and the gateway holds it; the state is
			// refreshed by its own reload. Said, and gone on from.
			r.rc.Warnings = append(r.rc.Warnings, "the gateway was not told the move is complete (it reloads placements itself): "+err.Error())
		}
		return "", nil
	}); err != nil {
		return r.stop(ctx, StepComplete, err)
	}
	return r.finishBookkeeping(ctx)
}

// finishBookkeeping is supersede and receipt, for a move whose completion is
// committed. A failure leaves the row's mark (failed@supersede); the move is
// done and stays done.
func (r *moveRun) finishBookkeeping(ctx context.Context) (MoveReceipt, error) {
	m := r.m
	epoch := r.row.Epoch
	if err := r.step(StepSupersede, func() (string, error) {
		if err := r.src.Supersede(ctx, r.c, epoch); err != nil {
			return "", err
		}
		return "", m.Store.SetStuck(ctx, r.c.ComputerID, epoch, placement.StatePlaced, "")
	}); err != nil {
		if r.crashed {
			return MoveReceipt{}, err
		}
		r.rc.Warnings = append(r.rc.Warnings, "the source image is not marked superseded: "+err.Error())
		m.logf("<3>COLD-MOVE-STUCK computer=%s step=%s: the move is done; the image it left behind is not marked: %v", r.c.ComputerID, StepSupersede, err)
		r.rc.Outcome = "moved_supersede_pending"
		if m.Receipts != nil {
			_ = m.Receipts.Save(r.rc)
		}
		return r.rc, fmt.Errorf("%w: %v", ErrSupersedePending, err)
	}
	if err := r.step(StepReceipt, func() (string, error) {
		if st, serr := r.dst.Status(ctx, r.c, epoch); serr == nil {
			r.rc.ImageSHA256Target = st.Image.SHA256
			r.rc.TargetBootEpoch = st.BootEpoch
		}
		if head, err := m.Tape.Head(ctx, r.c); err != nil {
			r.rc.Warnings = append(r.rc.Warnings, "the tape head after the move is not read: "+err.Error())
		} else {
			r.rc.HeadAfter = head
		}
		r.rc.FinishedAt = m.now()
		return "", nil
	}); err != nil {
		return MoveReceipt{}, err
	}
	r.save("moved")
	return r.rc, nil
}

// copyImage copies the image in chunks, from where the target says it is. The
// source's checksum is known before the first byte moves (an empty checksum
// matches nothing).
func (r *moveRun) copyImage(ctx context.Context, epoch, size int64) (string, error) {
	if r.rc.ImageSHA256Source == "" {
		sha, err := r.src.Checksum(ctx, r.c, epoch)
		if err != nil || sha == "" {
			return "", fmt.Errorf("the source checksum is needed before the copy and cannot be read: %v", err)
		}
		r.rc.ImageSHA256Source = sha
	}
	have, err := r.dst.ImageReceived(ctx, r.c, epoch, size)
	if err != nil {
		return "", fmt.Errorf("target image state: %w", err)
	}
	if st, serr := r.dst.Status(ctx, r.c, epoch); serr == nil && st.Image.Present && st.Image.Epoch == epoch && st.Image.SHA256 != "" && st.Image.SHA256 == r.rc.ImageSHA256Source && st.Image.Size == size {
		return "image already verified on the target", nil
	}
	if now, err := r.src.Checksum(ctx, r.c, epoch); err != nil {
		return "", fmt.Errorf("checksum the source again: %w", err)
	} else if now != r.rc.ImageSHA256Source {
		if !sameChecksumForm(now, r.rc.ImageSHA256Source) {
			// Not evidence of a change: the two cannot be compared.
			return "", errors.New("the source now writes its checksum in another form than this move recorded (a host changed version during the move): abandon this move and start it again")
		}
		return "", errors.New("the source image changed after the hold")
	}
	resumed := have
	// torn: the target's file may hold bytes read from a computer that was running,
	// by this act or by an earlier one (the incoming file outlives an act): any
	// bytes already there when the copy starts, or any this act's warm step wrote.
	// A plain cold copy that starts at 0 is not torn and fails at once on a mismatch.
	torn := r.warmed || have > 0
	if err := r.copyFrom(ctx, epoch, size, have); err != nil {
		return "", err
	}
	if err := r.ours(ctx); err != nil {
		return "", err
	}
	// The warm copy's last pass: with the source at rest, the target's file (a
	// head start made while the computer ran, or a complete one from an earlier
	// act) is made equal to the source's held image, block by block. FinishImage
	// below is the only thing that accepts it.
	detail := fmt.Sprintf("%d bytes, resumed from %d", size, resumed)
	sw, dw, warmOK := r.warmPair()
	if warmOK && torn {
		started := r.m.now()
		n, err := r.deltaAtRest(ctx, sw, dw, epoch, size)
		if err != nil {
			// Not an error of the move: the file may hold blocks that differ, and
			// FinishImage says so; a mismatch is then repaired by one cold copy.
			detail += fmt.Sprintf("; delta pass after the hold stopped after %d bytes: %v", n, err)
		} else {
			detail += fmt.Sprintf("; delta pass after the hold rewrote %d bytes in %.1f s", n, r.m.now().Sub(started).Seconds())
		}
		if err := r.ours(ctx); err != nil {
			return "", err
		}
	}
	err = r.dst.FinishImage(ctx, r.c, epoch, size, r.rc.ImageSHA256Source)
	if err != nil && torn && errors.Is(err, ErrChecksumMismatch) {
		// The target discarded its incoming file. The warm copy may only save
		// time: copy the whole image the cold way, once, and finish again.
		r.m.logf("the warm copy of %s did not verify; copying the whole image cold", r.c.ComputerID)
		detail += "; the warm copy did not verify, so the whole image was copied again"
		have, err = r.dst.ImageReceived(ctx, r.c, epoch, size)
		if err != nil {
			return "", fmt.Errorf("target image state: %w", err)
		}
		if err := r.copyFrom(ctx, epoch, size, have); err != nil {
			return "", err
		}
		if err := r.ours(ctx); err != nil {
			return "", err
		}
		err = r.dst.FinishImage(ctx, r.c, epoch, size, r.rc.ImageSHA256Source)
	}
	if err != nil {
		return "", err
	}
	return detail, nil
}

// copyFrom copies the source's image, at rest, from off to the end, in chunks.
func (r *moveRun) copyFrom(ctx context.Context, epoch, size, from int64) error {
	lastLog := r.m.now()
	for off := from; off < size; {
		n := MoveChunkSize
		if rest := size - off; rest < int64(n) {
			n = int(rest)
		}
		data, hole, length, err := r.src.ReadChunk(ctx, r.c, epoch, off, n)
		if err != nil {
			return fmt.Errorf("read source at %d: %w", off, err)
		}
		if length <= 0 {
			return fmt.Errorf("source image ends at %d, expected %d bytes", off, size)
		}
		if err := r.dst.WriteChunk(ctx, r.c, epoch, size, off, data, hole, int64(length)); err != nil {
			return fmt.Errorf("write target at %d: %w", off, err)
		}
		off += int64(length)
		if r.m.now().Sub(lastLog) > 10*time.Second {
			r.m.logf("copy of %s: %d of %d bytes (%d%%)", r.c.ComputerID, off, size, off*100/size)
			lastLog = r.m.now()
		}
	}
	return nil
}

// startTarget cold boots the computer on the target at the row's epoch, only on a
// target that is PROVEN not running (or already runs it under this very epoch),
// and waits for its guest to be healthy.
func (r *moveRun) startTarget(ctx context.Context, p placement.Placement) (string, error) {
	m := r.m
	if err := placement.CheckStart(p, p.TargetSiteID); err != nil {
		return "", err
	}
	st, err := r.dst.Status(ctx, r.c, p.Epoch)
	if err != nil {
		return "", fmt.Errorf("target status: %w", err)
	}
	switch {
	case st.Unknown:
		return "", fmt.Errorf("the target %s cannot say whether it already runs the computer: no start", p.TargetSiteID)
	case st.Running && st.StartedAtMove != p.Epoch:
		return "", fmt.Errorf("the target %s runs the computer under placement epoch %d, not %d: no start", p.TargetSiteID, st.StartedAtMove, p.Epoch)
	}
	if !st.Running {
		srcSt, err := r.src.Status(ctx, r.c, p.Epoch)
		if err != nil {
			return "", fmt.Errorf("source status: %w", err)
		}
		if srcSt.Unknown || srcSt.Running {
			return "", fmt.Errorf("the source %s cannot say it is down (running %v, unknown %v): no start on the target", r.rc.Source, srcSt.Running, srcSt.Unknown)
		}
		boot := st.BootEpoch
		if srcSt.BootEpoch > boot {
			boot = srcSt.BootEpoch
		}
		boot++
		rel, err := r.guestRelease(p)
		if err != nil {
			return "", err
		}
		// For a start on another host the number is reserved at home first:
		// home's own starts reserve from the same counter, so the realization
		// id and the credential key made from it cannot repeat one home used
		// or takes while this start is made.
		if rs, ok := m.Minter.(bootReserver); ok && !r.dst.MintsOwnCredentials() {
			reserved, err := rs.ReserveBoot(ctx, r.c, boot)
			if err != nil {
				return "", fmt.Errorf("reserve boot epoch %d at home: %w", boot, err)
			}
			if reserved < boot {
				return "", fmt.Errorf("home reserved boot epoch %d, below the %d asked for", reserved, boot)
			}
			boot = reserved
		}
		spec := StartSpec{Computer: r.c, PlacementEpoch: p.Epoch, Site: p.TargetSiteID, BootEpoch: boot,
			RealizationID: realizationIDFor(r.c.VMID, boot), GuestRelease: rel, ImageSHA256: r.rc.ImageSHA256Source}
		if !r.dst.MintsOwnCredentials() {
			gw, env, err := m.Minter.Mint(ctx, r.c, boot, placement.Admission{Present: true, Epoch: p.Epoch, Site: p.TargetSiteID})
			if err != nil {
				return "", fmt.Errorf("mint credentials for the admission: %w", err)
			}
			spec.GatewayToken, spec.ComputerCredentialEnvelope = gw, env
		}
		if err := r.dst.Start(ctx, spec); err != nil {
			if !errors.Is(err, ErrStartedNotRecorded) {
				return "", fmt.Errorf("start on %s: %w", p.TargetSiteID, err)
			}
			r.rc.Warnings = append(r.rc.Warnings, "the target started but its start record was not saved: "+err.Error())
		}
	}
	// The guest is running and does not yet have a bound address: home binds it NOW,
	// before the guest is healthy and before anything else, because the guest's
	// address-only calls to home are refused until it does. (The site allocates the
	// address inside the start, so allocate-bind-boot cannot be split without a guest
	// release; the guest also retries: bootstrapCtx 30 minutes, autoputer/run.go:341,
	// boot.retryf restarts the boot, boot_refusal.go:122.)
	if _, err := r.bindGuest(ctx, p); err != nil {
		return "", err
	}
	end := m.now().Add(m.healthDeadline())
	for {
		st, err := r.dst.Status(ctx, r.c, p.Epoch)
		if err == nil && st.Running && st.Healthy && !st.Unknown {
			r.rc.TargetBootEpoch = st.BootEpoch
			return fmt.Sprintf("healthy, boot epoch %d", st.BootEpoch), nil
		}
		if m.now().After(end) {
			return "", fmt.Errorf("the guest on %s was not healthy within %s", p.TargetSiteID, m.healthDeadline())
		}
		if err := m.sleep(ctx, 500*time.Millisecond); err != nil {
			return "", err
		}
	}
}

// verify compares the target's image with the source's and requires the target
// to run it healthily under this epoch. A comparison that cannot be made is a
// failure: nothing is accepted on trust.
func (r *moveRun) verify(ctx context.Context, p placement.Placement, size int64) (string, error) {
	st, err := r.dst.Status(ctx, r.c, p.Epoch)
	if err != nil {
		return "", fmt.Errorf("the target's status cannot be read: %w", err)
	}
	if !(st.Running && st.Healthy && !st.Unknown && st.StartedAtMove == p.Epoch) {
		return "", fmt.Errorf("the target does not run the computer healthily under epoch %d", p.Epoch)
	}
	img := st.Image
	if !img.Present || img.Superseded || img.Epoch != p.Epoch || img.Size != size || img.SHA256 == "" {
		return "", fmt.Errorf("the image on the target is not this move's (present %v, superseded %v, epoch %d, size %d)", img.Present, img.Superseded, img.Epoch, img.Size)
	}
	want := r.rc.ImageSHA256Source
	if want == "" {
		sha, err := r.src.Checksum(ctx, r.c, p.Epoch)
		if err != nil || sha == "" {
			return "", fmt.Errorf("%w: the source's checksum is not recorded and cannot be read: %v", errUnverifiable, err)
		}
		want, r.rc.ImageSHA256Source = sha, sha
	}
	if img.SHA256 != want {
		return "", fmt.Errorf("the image on the target (%s) is not the source's (%s)", img.SHA256, want)
	}
	return "", nil
}

// ---- abandon -----------------------------------------------------------------------

// abandonMoving is abandon on a moving row: the tape decides, then the claim.
func (r *moveRun) abandonMoving(ctx context.Context) (MoveReceipt, error) {
	m := r.m
	cur := r.row
	head, recorded := reasonHead(cur.Reason)
	refuse := func(mark string, err error) (MoveReceipt, error) {
		if r.alive() != nil {
			return MoveReceipt{}, err // the lock is gone: nothing is written
		}
		if serr := m.Store.SetStuck(ctx, cur.ComputerID, cur.Epoch, cur.State, mark); serr != nil {
			err = fmt.Errorf("%w (and the refusal could not be written to the row: %v)", err, serr)
		}
		m.logf("<3>COLD-MOVE-STUCK computer=%s: the abandon is refused: %v", cur.ComputerID, err)
		return MoveReceipt{}, err
	}
	if !recorded {
		// Nothing appended: a missing head is a refusal, not a tape_ahead. Resume goes forward.
		return refuse(placement.StuckMark(placement.StuckFailed, "abandon-no-head"), errors.New("no tape head was recorded for this move: an abandon cannot tell whether the target appended (resume goes forward)"))
	}
	now, err := m.Tape.Head(ctx, r.c)
	if err != nil {
		return MoveReceipt{}, fmt.Errorf("the tape head cannot be read: %w", err)
	}
	if now != head {
		return refuse(placement.StuckMark(placement.StuckTapeAhead, "abandon"), fmt.Errorf("the tape head moved since the hold (%.12s, now %.12s): the target appended, so the target is the copy: resume completes the move", head, now))
	}
	if err := m.Fence.Ready(ctx); err != nil {
		return MoveReceipt{}, err
	}
	back, err := m.Store.Rollback(ctx, cur.ComputerID, cur.Epoch, r.rc.Source, r.rc.Target, abandonReason(r.rc.MoveID, head, recorded, r.rc.Target, cur.Epoch), placement.StuckMark(placement.StuckAbandoning, "stop"))
	if errors.Is(err, placement.ErrStale) {
		return MoveReceipt{}, fmt.Errorf("%w: the claim lost", ErrRowChanged)
	}
	if err != nil {
		return MoveReceipt{}, err
	}
	r.rc.EpochFinal = back.Epoch
	return r.finishAbandon(ctx, back)
}

// expect re-reads the row and requires it to be this abandon's claimed row: on
// the source, at the claimed epoch, `recovering` (or `placed` once the source is
// safe), marked abandoning.
func (r *moveRun) expect(ctx context.Context, want placement.Placement) error {
	if err := r.alive(); err != nil {
		return err
	}
	cur, err := r.m.Store.GetComputer(ctx, r.c.ComputerID)
	if err != nil {
		return err
	}
	kind, _ := placement.SplitStuck(cur.Stuck)
	if (cur.State != placement.StateRecovering && cur.State != placement.StatePlaced) || cur.SiteID != want.SiteID || cur.Epoch != want.Epoch || kind != placement.StuckAbandoning {
		return fmt.Errorf("%w (now %s on %s at epoch %d, %q)", ErrRowChanged, cur.State, cur.SiteID, cur.Epoch, cur.Stuck)
	}
	return nil
}

// finishAbandon is everything after the claim, each step preceded by a re-read of
// the row, each failure marking "abandoning@<step>" and stopping. Until the image
// is back the row is `recovering`: the gate admits no start. Re-running it does
// the steps again.
func (r *moveRun) finishAbandon(ctx context.Context, row placement.Placement) (MoveReceipt, error) {
	m := r.m
	if r.src == nil {
		var err error
		if r.src, err = m.Endpoints(ctx, row.SiteID); err != nil {
			return MoveReceipt{}, err
		}
	}
	r.rc.Source = row.SiteID
	state := row.State
	fail := func(step string, err error) (MoveReceipt, error) {
		if r.lost || r.alive() != nil {
			return MoveReceipt{}, err
		}
		if serr := m.Store.SetStuck(ctx, r.c.ComputerID, row.Epoch, state, placement.StuckMark(placement.StuckAbandoning, step)); serr != nil && !errors.Is(serr, placement.ErrStale) {
			m.logf("<3>the abandon's stuck mark of %s could not be written: %v", r.c.ComputerID, serr)
		}
		r.rc.Error = fmt.Sprintf("abandon %s: %v", step, err)
		r.rc.FinishedAt = m.now()
		r.save("stuck")
		m.logf("<3>COLD-MOVE-STUCK computer=%s step=abandon:%s: %v", r.c.ComputerID, step, err)
		return MoveReceipt{}, &MoveFailure{Step: "abandon:" + step, Err: err}
	}
	// A tape_ahead mark (an abandon refused because the target appended) is left
	// only by the operator who accepts the loss.
	if _, step := placement.SplitStuck(row.Stuck); step == "unknown" {
		return MoveReceipt{}, fmt.Errorf("%w: abandoning@unknown is a recovering row no move claimed: STOP, this needs the lead (COLD-MOVE.md)", ErrNothingToDo)
	}
	if kind, _ := placement.SplitStuck(row.Stuck); kind == placement.StuckDiverged {
		return MoveReceipt{}, fmt.Errorf("%w: the target appended after it was fenced and the claim is made: there is no exit the mover offers. STOP: this needs the lead and the owner (collect the row, the receipt, the tape heads, the target's image status and the logs of both vmctls; COLD-MOVE.md)", ErrNothingToDo)
	}
	held := heldEpochOf(row.Reason)
	if row.State == placement.StateRecovering {
		if target := r.rc.Target; target != "" {
			dst, err := m.Endpoints(ctx, target)
			if err != nil {
				return fail("stop", err)
			}
			r.dst = dst
			if err := r.expect(ctx, row); err != nil {
				return MoveReceipt{}, err
			}
			if err := r.hookAt("abandon:stop"); err != nil {
				return MoveReceipt{}, err
			}
			// The target is stopped and proven down (it was fenced by the claim; this
			// ends the process that could still write its own disk). The stop carries
			// the moving epoch: it never reaches a copy admitted at a newer one.
			if err := dst.Stop(ctx, r.c, row.Epoch-1); err != nil {
				return fail("stop", fmt.Errorf("the target %s is not confirmed down: %w", target, err))
			}
			if err := r.expect(ctx, row); err != nil {
				return MoveReceipt{}, err
			}
			// The target is proven down: its guest address binds nothing any more.
			if err := m.Store.ReleaseSiteGuests(ctx, r.c.ComputerID); err != nil {
				return fail("release", fmt.Errorf("release the guest address: %w", err))
			}
			if err := m.Fence.FenceAndAwaitAck(ctx, row); err != nil {
				return fail("ack", fmt.Errorf("the gateway has not acknowledged epoch %d: %w", row.Epoch, err))
			}
			// The head that decides is read HERE, after the target is proven down and
			// fenced: nothing can append after it.
			{
				want, recorded := reasonHead(row.Reason)
				if !recorded {
					return fail("tape", errors.New("no tape head was recorded for this move"))
				}
				if err := r.expect(ctx, row); err != nil {
					return MoveReceipt{}, err
				}
				head, herr := m.Tape.Head(ctx, r.c)
				if herr != nil {
					return fail("tape", fmt.Errorf("the tape head cannot be read: %w", herr))
				}
				if head != want {
					if serr := m.Store.SetStuck(ctx, r.c.ComputerID, row.Epoch, state, placement.StuckMark(placement.StuckDiverged, "abandon")); serr != nil {
						m.logf("<3>the tape_ahead mark of %s could not be written: %v", r.c.ComputerID, serr)
					}
					err := fmt.Errorf("the tape head moved before the target was fenced (%.12s, now %.12s): the target's writes are the copy; the source is NOT restarted (the lead and the owner decide)", want, head)
					m.logf("<3>COLD-MOVE-STUCK computer=%s mark=%s: DIVERGED after the fence: %v", r.c.ComputerID, placement.StuckMark(placement.StuckDiverged, "abandon"), err)
					return MoveReceipt{}, &MoveFailure{Step: "abandon:tape", Err: err}
				}
			}
		}
		if err := r.expect(ctx, row); err != nil {
			return MoveReceipt{}, err
		}
		// Every path tells the gateway the new epoch (a reclaim has no target to fence,
		// but it wrote the next epoch all the same).
		if r.rc.Target == "" {
			if err := m.Fence.FenceAndAwaitAck(ctx, row); err != nil {
				return fail("ack", fmt.Errorf("the gateway has not acknowledged epoch %d: %w", row.Epoch, err))
			}
		}
		// The source is stopped and proven down on every path before its image is put
		// back: a stop at the epoch before the claim (it never reaches a copy admitted
		// at a newer one).
		if err := r.src.Stop(ctx, r.c, row.Epoch-1); err != nil {
			return fail("source", fmt.Errorf("the source %s is not confirmed down before its image goes back: %w", row.SiteID, err))
		}
		if err := r.expect(ctx, row); err != nil {
			return MoveReceipt{}, err
		}
		// Always restored, idempotently: an image already back is success.
		if held == 0 {
			if st, err := r.src.Status(ctx, r.c, row.Epoch); err == nil {
				held = st.Image.Moved
			}
		}
		if held > 0 {
			if err := r.src.Restore(ctx, r.c, row.Epoch, held); err != nil {
				return fail("restore", fmt.Errorf("put the source image back: %w", err))
			}
		}
		if err := r.expect(ctx, row); err != nil {
			return MoveReceipt{}, err
		}
		// The LAST step before the start: only now does the row advertise a source
		// that may start.
		placed, err := m.Store.FinishAbandon(ctx, r.c.ComputerID, row.Epoch, row.SiteID)
		if err != nil {
			return fail("finish", fmt.Errorf("the row could not be made placed on the source: %w", err))
		}
		row = placed
		state = placement.StatePlaced
	}
	if err := r.expect(ctx, row); err != nil {
		return MoveReceipt{}, err
	}
	if err := r.restartSource(ctx, row); err != nil {
		return fail("restart", err)
	}
	if err := r.bindGuestAt(ctx, r.rc.Source, row.Epoch); err != nil {
		return fail("restart", fmt.Errorf("bind the restarted source's guest address: %w", err))
	}
	if err := m.Store.SetStuck(ctx, r.c.ComputerID, row.Epoch, placement.StatePlaced, ""); err != nil {
		return MoveReceipt{}, fmt.Errorf("the source runs but the abandon's mark could not be cleared: %w", err)
	}
	r.rc.FinishedAt = m.now()
	r.save("abandoned")
	return r.rc, nil
}

// restartSource starts the computer on the source under the row as it stands. A
// source that runs (or cannot say) is left alone and reported: a doubt stops the
// act, it is never resolved by stopping a copy.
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
			return nil // a wake got there first: done
		}
		return fmt.Errorf("the source %s already runs the computer (under placement epoch %d): it is not stopped or started again by an abandon", r.rc.Source, st.StartedAtMove)
	}
	boot := st.BootEpoch + 1
	if !r.src.MintsOwnCredentials() {
		// As for a move's start on a site: the number is reserved at home, so
		// it is one home never used and never will.
		rs, ok := r.m.Minter.(bootReserver)
		if !ok {
			return fmt.Errorf("the minter cannot reserve a boot epoch at home: no start on %s", r.rc.Source)
		}
		reserved, err := rs.ReserveBoot(ctx, r.c, boot)
		if err != nil {
			return fmt.Errorf("reserve boot epoch %d at home: %w", boot, err)
		}
		if reserved < boot {
			return fmt.Errorf("home reserved boot epoch %d, below the %d asked for", reserved, boot)
		}
		boot = reserved
	}
	spec := StartSpec{Computer: r.c, PlacementEpoch: row.Epoch, Site: r.rc.Source, BootEpoch: boot, RealizationID: realizationIDFor(r.c.VMID, boot), Restart: true, GuestRelease: r.startRelease}
	if !r.src.MintsOwnCredentials() {
		gw, env, err := r.m.Minter.Mint(ctx, r.c, boot, placement.Admission{Present: true, Epoch: row.Epoch, Site: r.rc.Source})
		if err != nil {
			return err
		}
		spec.GatewayToken, spec.ComputerCredentialEnvelope = gw, env
	}
	if err := r.src.Start(ctx, spec); err != nil && !errors.Is(err, ErrStartedNotRecorded) {
		// An ordinary wake racing this start is success, not a stuck state.
		if again, serr := r.src.Status(ctx, r.c, row.Epoch); serr == nil && !again.Unknown && again.Running && again.StartedAtMove == row.Epoch {
			return nil
		}
		return err
	} else if err != nil {
		r.rc.Warnings = append(r.rc.Warnings, "the source restarted but its start record was not saved: "+err.Error())
	}
	return nil
}

// bindGuest binds the target site's guest address to the computer at the moving
// epoch, after the start is verified and before the completion (station R1). A
// target that is home binds nothing: home's guests are identified by their tap.
func (r *moveRun) bindGuest(ctx context.Context, p placement.Placement) (string, error) {
	home, err := r.m.home(ctx)
	if err != nil {
		return "", err
	}
	if r.rc.Target == home {
		return "home: nothing to bind", nil
	}
	return "", r.bindGuestAt(ctx, r.rc.Target, p.Epoch)
}

// stopBind is stop with the kind a refused bind carries: address_held (another
// computer holds the address) and address_refused (not a guest address) each have
// one exit, resume.
func (r *moveRun) stopBind(ctx context.Context, step string, err error) (MoveReceipt, error) {
	switch {
	case errors.Is(err, placement.ErrAddressHeld):
		return r.stopKind(ctx, step, err, placement.StuckAddressHeld)
	case errors.Is(err, ErrAddressRefused):
		return r.stopKind(ctx, step, err, placement.StuckAddressRefused)
	}
	return r.stop(ctx, step, err)
}

// checkGuestAddress is the hygiene of a reported address: canonical, an IP that a
// guest can have (not loopback, unspecified, multicast or link-local), and inside the
// site's declared guest pools when its row declares any (capacity {"guest_pools": [...]}).
func checkGuestAddress(site placement.Site, addr string) (string, error) {
	canon, ok := guestident.CanonicalAddress(addr)
	ip := net.ParseIP(canon)
	if !ok || ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return "", fmt.Errorf("%w: %q is not a guest address", ErrAddressRefused, addr)
	}
	var capacity struct {
		GuestPools []string `json:"guest_pools"`
	}
	if strings.TrimSpace(site.Capacity) != "" && json.Unmarshal([]byte(site.Capacity), &capacity) == nil && len(capacity.GuestPools) > 0 {
		for _, cidr := range capacity.GuestPools {
			if _, n, err := net.ParseCIDR(cidr); err == nil && n.Contains(ip) {
				return canon, nil
			}
		}
		return "", fmt.Errorf("%w: %s is outside the guest pools of site %s", ErrAddressRefused, canon, site.ID)
	}
	return canon, nil
}

// bindGuestAt reads the guest address the site reports and binds it at epoch. A
// source that is home binds nothing.
func (r *moveRun) bindGuestAt(ctx context.Context, site string, epoch int64) error {
	home, err := r.m.home(ctx)
	if err != nil {
		return err
	}
	if site == home {
		return nil
	}
	ep := r.dst
	if site == r.rc.Source {
		ep = r.src
	}
	// The guest may not have its address yet the instant its start returns: wait for
	// it, bounded.
	var st EndpointStatus
	for i := 0; i < 120; i++ {
		st, err = ep.Status(ctx, r.c, epoch)
		if err != nil {
			return fmt.Errorf("the site's status cannot be read: %w", err)
		}
		if st.Running && !st.Unknown && st.GuestAddress != "" {
			break
		}
		if err := r.m.sleep(ctx, 250*time.Millisecond); err != nil {
			return err
		}
	}
	if st.Unknown || !st.Running || st.GuestAddress == "" {
		return fmt.Errorf("the site %s reports no guest address for a running guest (running %v, unknown %v)", site, st.Running, st.Unknown)
	}
	siteRow, err := r.m.Store.Site(ctx, site)
	if err != nil {
		return fmt.Errorf("read site %s: %w", site, err)
	}
	addr, err := checkGuestAddress(siteRow, st.GuestAddress)
	if err != nil {
		return err
	}
	return r.m.Store.BindSiteGuest(ctx, placement.SiteGuest{SiteID: site, Address: addr, ComputerID: r.c.ComputerID,
		Epoch: epoch, UserID: r.c.OwnerID, DesktopID: r.c.DesktopID, VMID: r.c.VMID})
}

// NewSiteEndpoints is the Mover's Endpoints: home's own host is the local
// endpoint; any other site is a SiteClient at the endpoint its row in `sites`
// names, read at the time of the move (never cached), signed with home's
// instruction key. With no key or no endpoint the site is refused with that
// reason; the home's own host needs neither.
func NewSiteEndpoints(store *placement.Store, homeID string, local MoveEndpoint, signer *InstructionSigner) func(ctx context.Context, siteID string) (MoveEndpoint, error) {
	return func(ctx context.Context, id string) (MoveEndpoint, error) {
		if id == homeID {
			return local, nil
		}
		if signer == nil {
			return nil, fmt.Errorf("home holds no instruction key (the choir-instruction-key credential, or VMCTL_INSTRUCTION_KEY_FILE)")
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		site, err := store.Site(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("site %s is not enrolled: %w", id, err)
		}
		if site.Endpoint == "" {
			return nil, fmt.Errorf("site %s has no endpoint: enrol it (POST /internal/vmctl/sites)", id)
		}
		// The same rule as at enrolment, again: a row written by hand is refused.
		if err := store.CheckEndpoint(site.Endpoint); err != nil {
			return nil, fmt.Errorf("site %s has an endpoint home will not send instructions to: %w", id, err)
		}
		return &SiteClient{Site: id, BaseURL: site.Endpoint, Signer: signer}, nil
	}
}
