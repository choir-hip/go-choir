//go:build linux

package capsule

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yusefmosiah/go-choir/internal/capsulejob"
)

type capsuleCgroup interface {
	Open() (*os.File, error)
	Delete() error
	Freeze(context.Context) error
	Thaw(context.Context) error
	Kill() error
	WaitEmpty(context.Context) error
}

// Capsule represents a single capsule instance — an isolated execution
// environment with its own namespaces, cgroups, overlayfs, and broker.
type Capsule struct {
	mu sync.RWMutex
	// sourceCacheKey names the shared source lower this capsule mounts; the
	// cache never evicts a key a live capsule holds.
	sourceCacheKey       string
	ID                   string
	PID                  int
	UpperDir             string
	WorkDir              string
	SourceSnapshotDigest string
	// ComputerState is the receipt of an engineering capsule's
	// computer-state layer; nil when the spawn did not ask for it.
	ComputerState *ComputerStateReceipt
	MergedDir     string
	MemoryMax     int64 // the cgroup's memory.max before job boosts
	MemoryHigh    int64 // the cgroup's memory.high before job boosts; 0 unset (observe)
	State         CapsuleState
	CommitEpoch   uint64         // audit metadata (not enforced for exec/read/write)
	LastManifest  []FileManifest // last committed snapshot
	OwnerRunID    string
	StartedAt     time.Time
	Spec          SpawnSpec
	Process       *os.Process
	Cgroup        capsuleCgroup
	wait          func() error
	listener      net.Listener
	egress        *EgressProxy // ecosystem_proxy (L2) capsules only
	egressSink    *egressSink  // the proxy's ledger and log aggregation; closed with it
	mirrors       []string     // ecosystems routed to the host package mirror (mirror.go)
	processDone   chan struct{}
	processErr    error
	Pinned        bool
	PinExpiry     *time.Time
	inflightOps   int
	inflightMu    sync.Mutex

	// claudeToken is the relay secret a claude-mode capsule was spawned with
	// (its model relay route's, egress_model_relay.go), kept in guest-core
	// memory for the route and for Freeze's leak scan.
	claudeToken []byte

	// broker is the client for communicating with this capsule's broker.
	broker *BrokerClient

	// revokedCaps is the guest-core revocation set mirrored for local checks.
	revokedCaps map[string]bool

	// memoryBoosts are the job memory raises this capsule's cgroup holds,
	// by job id (job_memory_linux.go); guarded by the executor's lock.
	memoryBoosts map[string]*jobMemoryBoost

	// memoryAdmitted is what the spawn counted against the budget (RES-04:
	// the request under doctrine, MemoryMax otherwise); memoryPolicy is the
	// policy it was spawned under. Guarded by the executor's lock.
	memoryAdmitted int64
	memoryPolicy   CapsuleMemoryPolicy

	// stopping is set before a destroy (or a failed spawn's cleanup) stops
	// the broker, so its exit is not read as a death (broker_exit_linux.go).
	stopping atomic.Bool
	// pauseBlock closes operation admission from the start of a pause until
	// it is unwound or the capsule goes (Decision 3); paused is set once the
	// pause record is committed, and makes thaw, extract and inspect refuse.
	pauseBlock atomic.Bool
	paused     atomic.Bool
	// listenerMu guards listener: the broker watch closes it from its own
	// goroutine, a destroy under the executor's lock.
	listenerMu sync.Mutex
	// controlListeners are host-served per-run control sockets inside this
	// capsule's merged tree (for example the desk MCP socket). They close with
	// the capsule.
	controlListeners []net.Listener
	// deathMu guards death: the broker's exit status and time when it died
	// before the capsule's destroy; empty while it runs.
	deathMu sync.Mutex
	death   string
}

// closeControlListeners closes every host-served control socket of this
// capsule. Called before the merged tree is unmounted.
func (c *Capsule) closeControlListeners() {
	c.listenerMu.Lock()
	ls := c.controlListeners
	c.controlListeners = nil
	c.listenerMu.Unlock()
	for _, l := range ls {
		_ = l.Close()
	}
}

// admittedMemory is what a destroy returns to the budget: what the spawn
// counted (Q6). A capsule without the field counts its MemoryMax.
func (c *Capsule) admittedMemory() int64 {
	if c.memoryAdmitted > 0 {
		return c.memoryAdmitted
	}
	return c.MemoryMax
}

// Exec executes a command in the capsule via the broker.
func (c *Capsule) Exec(ctx context.Context, cap *Capability, req ExecRequest) (ExecResult, error) {

	if !cap.AgentRole.HasVerb("exec") {
		return ExecResult{}, fmt.Errorf("role %s does not allow exec", cap.AgentRole)
	}

	if err := VerifyCapabilityWithKey(cap, c.broker.publicKey, c.revokedCaps); err != nil {
		return ExecResult{}, fmt.Errorf("capability verification failed: %w", err)
	}

	if err := c.acquireOp(); err != nil {
		return ExecResult{}, err
	}
	defer c.releaseOp()

	return c.broker.Exec(ctx, cap, req)
}

// GoEval evaluates model-authored Go source in the capsule via the broker's
// go_eval verb. Authorization is the capability's role verb set (go_eval is
// granted to Engineering and Research), never the raw payload.
func (c *Capsule) GoEval(ctx context.Context, cap *Capability, req GoEvalRequest) (GoEvalResult, error) {

	if !cap.AgentRole.HasVerb("go_eval") {
		return GoEvalResult{}, fmt.Errorf("role %s does not allow go_eval", cap.AgentRole)
	}

	if err := VerifyCapabilityWithKey(cap, c.broker.publicKey, c.revokedCaps); err != nil {
		return GoEvalResult{}, fmt.Errorf("capability verification failed: %w", err)
	}

	if err := c.acquireOp(); err != nil {
		return GoEvalResult{}, err
	}
	defer c.releaseOp()

	return c.broker.GoEval(ctx, cap, req)
}

// Job runs one job verb in the capsule via the broker (jobs.go).
func (c *Capsule) Job(ctx context.Context, cap *Capability, verb string, params JobParams) (capsulejob.Status, error) {
	if !cap.AgentRole.HasVerb(verb) {
		return capsulejob.Status{}, fmt.Errorf("role %s does not allow %s", cap.AgentRole, verb)
	}
	if err := VerifyCapabilityWithKey(cap, c.broker.publicKey, c.revokedCaps); err != nil {
		return capsulejob.Status{}, fmt.Errorf("capability verification failed: %w", err)
	}
	if err := c.acquireOp(); err != nil {
		return capsulejob.Status{}, err
	}
	defer c.releaseOp()
	return c.broker.Job(ctx, verb, cap, params)
}

// Quiesce closes operation admission, drains all broker RPCs, and freezes the
// capsule cgroup so detached descendants cannot mutate the filesystem.
func (c *Capsule) Quiesce(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.State != StateActive {
		return fmt.Errorf("capsule %s is not active (state=%s)", c.ID, c.State)
	}
	if c.Cgroup == nil {
		return fmt.Errorf("capsule %s cgroup is unavailable", c.ID)
	}

	c.State = StateQuiescing
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		c.inflightMu.Lock()
		inflight := c.inflightOps
		c.inflightMu.Unlock()
		if inflight == 0 {
			break
		}
		select {
		case <-ctx.Done():
			c.State = StateActive
			return ctx.Err()
		case <-ticker.C:
		}
	}
	if err := c.Cgroup.Freeze(ctx); err != nil {
		c.State = StateActive
		return fmt.Errorf("freeze capsule %s cgroup: %w", c.ID, err)
	}
	c.State = StateFrozen
	return nil
}

// Thaw resumes every task in a frozen capsule before reopening operations.
func (c *Capsule) Thaw(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.State != StateFrozen {
		return fmt.Errorf("capsule %s is not frozen (state=%s)", c.ID, c.State)
	}
	if c.Cgroup == nil {
		return fmt.Errorf("capsule %s cgroup is unavailable", c.ID)
	}
	c.State = StateQuiescing
	if err := c.Cgroup.Thaw(ctx); err != nil {
		return fmt.Errorf("thaw capsule %s cgroup: %w", c.ID, err)
	}
	c.State = StateActive
	return nil
}

// Diff computes the snapshot diff between the current upperdir state
// and the last committed manifest. Does not require remount (crash-safe).
func (c *Capsule) Diff(ctx context.Context) ([]FileChange, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.State == StateDestroyed {
		return nil, fmt.Errorf("capsule %s is destroyed", c.ID)
	}

	current, err := walkUpperdir(ctx, c.UpperDir)
	if err != nil {
		return nil, fmt.Errorf("failed to walk upperdir: %w", err)
	}

	changes := diffManifests(c.LastManifest, current)
	// Overlay deletions the upper holds only as markers (a whiteout over a
	// directory, an opaque directory, a directory replaced by a file)
	// become one deletion per pinned source file, so the source patch, the
	// bundle's ordered file effects and its digest all name them.
	if c.MergedDir != "" {
		lowerPlatform := filepath.Join(pinnedSourceLowerRoot(c.MergedDir), "workspace", "platform")
		changes, err = expandOverlayDeletions(ctx, changes, c.UpperDir, lowerPlatform)
		if err != nil {
			return nil, fmt.Errorf("failed to expand overlay deletions: %w", err)
		}
	}
	return dropGeneratedSourceChanges(changes), nil
}

// CommitManifest records the current upperdir state as the new committed
// manifest. Called after the host has extracted the diff and appended it
// to the tape.
func (c *Capsule) CommitManifest(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.State == StateDestroyed {
		return fmt.Errorf("capsule %s is destroyed", c.ID)
	}

	current, err := walkUpperdir(ctx, c.UpperDir)
	if err != nil {
		return fmt.Errorf("failed to walk upperdir for commit: %w", err)
	}

	c.LastManifest = current
	c.CommitEpoch++
	return nil
}

// Destroy is intentionally owned by Executor, which tears down the process,
// overlay mount, cgroup, and ephemeral grants as one lifecycle transition.
func (c *Capsule) Destroy(ctx context.Context) error {
	return fmt.Errorf("capsule destruction must be performed by Executor")
}

// acquireOp increments the inflight operation counter. Must be paired
// with releaseOp. Rejects if capsule is not active or is quiescing.
func (c *Capsule) acquireOp() error {
	if c.pauseBlock.Load() {
		return fmt.Errorf("capsule %s: %s", c.ID, PauseBlockMessage)
	}
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.State != StateActive {
		return fmt.Errorf("capsule %s is not active (state=%s)", c.ID, c.State)
	}

	c.inflightMu.Lock()
	c.inflightOps++
	c.inflightMu.Unlock()
	return nil
}

// releaseOp decrements the inflight operation counter.
func (c *Capsule) releaseOp() {
	c.inflightMu.Lock()
	c.inflightOps--
	c.inflightMu.Unlock()
}

// UpdateRevokedCaps replaces the guest-core revocation view.
func (c *Capsule) UpdateRevokedCaps(revokedIDs []string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.revokedCaps = make(map[string]bool, len(revokedIDs))
	for _, id := range revokedIDs {
		c.revokedCaps[id] = true
	}
}

// IsPinned returns whether the capsule is pinned (long-lived).
func (c *Capsule) IsPinned() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Pinned
}

// closeEgress stops the egress proxy, then closes its sink, which logs the
// suppressed counts and closes the ledger file.
func (c *Capsule) closeEgress() {
	if c.egress != nil {
		c.egress.Close()
		c.egress = nil
	}
	if c.egressSink != nil {
		c.egressSink.Close()
		c.egressSink = nil
	}
}
