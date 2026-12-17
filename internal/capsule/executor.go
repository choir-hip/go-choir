//go:build linux

package capsule

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/mirrorgrant"
	"github.com/yusefmosiah/go-choir/internal/steptrace"
)

const capsuleNamespaceHostID = 65534

// Executor is the guest-core authority for ephemeral capsule lifecycle and
// opaque, run-bound capabilities. All authority is process-local and is lost
// when the guest runtime restarts; no host daemon or vsock authority exists.
type Executor struct {
	// trace records the freeze, digest and teardown steps for
	// /api/runtime/observability; unset means untraced (executor_trace.go).
	trace atomic.Pointer[steptrace.Tracker]
	// reuseGate lets Freeze reuse the running binary when the source's commit
	// differs from the binary's but no binary-input path does (U1,
	// docs/design/computer-update-architecture-rnd-2026-10-24.md section 4.6).
	// It is asked each time Freeze builds its differ, not latched.
	reuseGate         reuseGate
	mu                sync.RWMutex
	capsules          map[string]*Capsule
	capabilities      map[capKey]*Capability
	controlHandles    map[capKey]string
	revokedCaps       map[string]bool
	executionReceipts map[string]ExecutionReceipt
	grantedReceipts   map[string]GrantedExecutionReceipt
	stateDir          string
	// resumingIDs is the per-capsule guard of a paused capsule's resume
	// (PrepareResume); guarded by mu.
	resumingIDs map[string]bool
	artifactDir string
	lowerDir    string
	sourceDir   string
	// computerFilesRoot is the files root an engineering capsule's
	// /computer/files snapshots (SetComputerFilesRoot); empty gives none.
	computerFilesRoot string
	// computerFilesLeaveOut are the directories under it the snapshot leaves
	// out by structure (relative, slash separated), with their reasons.
	computerFilesLeaveOut map[string]string
	// commitDigests caches the canonical digest of sourceDir's commits this
	// process has read in full (commitDigest); see commitDigestKey.
	commitDigestMu sync.Mutex
	commitDigests  map[commitDigestKey]string
	brokerPath     string
	brokerDigest   [sha256.Size]byte
	publicKey      ed25519.PublicKey
	privateKey     ed25519.PrivateKey
	initErr        error
	vmMemoryTotal  int64
	vmMemoryUsed   int64
	// memoryTotalFn reads the capsule budget live (SetLiveMemoryBudget);
	// nil keeps vmMemoryTotal. cgroupMemoryFor replaces a capsule's cgroup
	// memory controls in tests (job_memory_linux.go).
	memoryTotalFn   func() int64
	cgroupMemoryFor func(*Capsule) cgroupMemory
	// memoryPolicy is the capsule memory shape (RES-04, capsule_memory.go);
	// the zero value is observe. capsuleAggregateFor replaces the capsules
	// aggregate cgroup in tests.
	memoryPolicy        CapsuleMemoryPolicy
	capsuleAggregateFor func() cgroupMemory
	// memoryReceipts are the last capsules' memory receipts, newest last.
	memoryReceipts []CapsuleMemoryReceipt
	// brokerLogs are the brokers' own recent log lines (broker_log.go),
	// under their own lock.
	brokerLogs brokerLogRegistry
	// goModuleProxy is where L2 capsules' GoProxyRouteHost goes; invalid
	// (unset) leaves the route out of the policy.
	goModuleProxy netip.AddrPort
	// tunnelIdentity is how L2 and claude-mode capsules' CONNECT tunnels are
	// bound to their name (egress_tls.go); the zero value is observe.
	tunnelIdentity TunnelIdentityMode
	// mirrorAddr and mirrorGrantDir are where L2 capsules' MirrorRouteHost
	// goes and where the host's grant for it is read (mirror.go); without
	// both, and a grant, capsules get no mirror.
	mirrorAddr     netip.AddrPort
	mirrorGrantDir string
	// runningBinary identifies the executable Freeze may reuse as a
	// release's bin/autoputer; nil means CurrentRunningBinary.
	runningBinary func() (RunningBinary, error)
	// claudeBinary is the claude binary a claude-mode broker runs;
	// claudeRelayAddr and claudeRelayBearer are the gateway and this
	// computer's bearer for the capsule's model relay route
	// (egress_model_relay.go).
	claudeBinary      string
	claudeRelayAddr   netip.AddrPort
	claudeRelayBearer func() string
	// claudeDelegate reads the gateway's grant, without e.mu, so
	// ClaudeDelegateStatus never waits behind a teardown that holds e.mu
	// for its whole run (engineering-completion-path-cluster-2026-10-20.md,
	// failure 9).
	claudeDelegate atomic.Pointer[ClaudeDelegateGateway]
	// jobs are the capsule jobs this process started (jobs.go); jobDone is
	// the runtime's completion handler. (The per-job memory-lease seam,
	// JobAdmission, was deleted in S4: a build capsule reserves its peak on
	// the host at spawn and its jobs read the host facts instead.)
	jobs    map[string]*capsuleJob
	jobDone func(JobCompletion)
	// jobWait is the runtime's handler for job waits (job_wait_state.go).
	jobWait func(JobWaitEvent)
	// browser and fontconfig are the image's Chromium and fontconfig file,
	// which every broker hands its jobs (broker_env.go).
	browser    string
	fontconfig string
	// ffmpeg is the image's ffmpeg (choir-shot --video).
	ffmpeg string
	// hostMemory reports build capsules' baselines and their jobs' leases
	// to vmctl (capsule_size.go); nil runs as before.
	hostMemory HostMemory
}

// SetHostMemory installs the host's side of capsule heavy work and gives it
// the capsules' measured baselines. It applies to capsules spawned and jobs
// started afterwards.
func (e *Executor) SetHostMemory(hm HostMemory) {
	if hm != nil {
		hm.SetBaselineReader(e.capsuleBaseline)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.hostMemory = hm
}

// capsuleBaseline is a live capsule's cgroup usage: its baseline while none
// of its jobs holds a lease. The reporter calls it without its own lock.
func (e *Executor) capsuleBaseline(capsuleID string) (int64, bool) {
	e.mu.RLock()
	caps := e.capsules[capsuleID]
	e.mu.RUnlock()
	if caps == nil {
		return 0, false
	}
	caps.mu.RLock()
	active := caps.State == StateActive
	caps.mu.RUnlock()
	if !active {
		return 0, false
	}
	cg := e.cgroupMemoryOf(caps)
	if cg == nil {
		return 0, false
	}
	usage, err := cg.Current()
	if err != nil || usage <= 0 {
		return 0, false
	}
	return usage, true
}

func (e *Executor) hostMemoryHook() HostMemory {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.hostMemory
}

// SetClaudeDelegateGateway names the gateway that holds the Claude
// delegate's credential and answers this computer's grant, this computer's
// gateway bearer, and the claude binary. It applies to capsules spawned
// afterwards.
func (e *Executor) SetClaudeDelegateGateway(gatewayURL string, bearer func() string, binary string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.claudeBinary = strings.TrimSpace(binary)
	e.claudeRelayAddr, _ = GatewayRouteAddr(gatewayURL)
	e.claudeRelayBearer = bearer
	e.claudeDelegate.Store(&ClaudeDelegateGateway{URL: strings.TrimSpace(gatewayURL), Token: bearer, Binary: e.claudeBinary})
}

// SetBrowser names the image's Chromium and its fontconfig file. It applies
// to capsules spawned afterwards.
func (e *Executor) SetBrowser(browser, fontconfig string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.browser, e.fontconfig = strings.TrimSpace(browser), strings.TrimSpace(fontconfig)
}

// SetFfmpeg names the image's ffmpeg for choir-shot --video. It applies to
// capsules spawned afterwards.
func (e *Executor) SetFfmpeg(ffmpeg string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ffmpeg = strings.TrimSpace(ffmpeg)
}

// ClaudeDelegateStatus reports whether a claude-mode capsule could be
// spawned now, and why not, from the gateway's grant. It never returns a
// secret.
func (e *Executor) ClaudeDelegateStatus() ClaudeDelegateStatus {
	return e.claudeDelegate.Load().Status()
}

// MemoryBudget is the guest's capsule memory admission budget in bytes,
// read live when SetLiveMemoryBudget set a reader.
func (e *Executor) MemoryBudget() int64 {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.memoryBudgetLocked()
}

func (e *Executor) currentRunningBinary() (RunningBinary, error) {
	if e.runningBinary != nil {
		return e.runningBinary()
	}
	return CurrentRunningBinary()
}

// SetGoModuleProxy routes L2 capsules' GoProxyRouteHost to the host Go
// module proxy at addr. It applies to capsules spawned afterwards.
func (e *Executor) SetGoModuleProxy(addr netip.AddrPort) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.goModuleProxy = addr
}

// SetEgressTunnelIdentity sets how capsules' CONNECT tunnels are bound to
// their name (egress_tls.go): off, observe or enforce; anything else is
// observe. It applies to capsules spawned afterwards.
func (e *Executor) SetEgressTunnelIdentity(mode TunnelIdentityMode) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.tunnelIdentity = mode.normalized()
}

// SetCapsuleMirrors routes granted L2 capsules' MirrorRouteHost to the host
// package mirror at addr, reading the grant from grantDir (mirror.go). It
// applies to capsules spawned afterwards.
func (e *Executor) SetCapsuleMirrors(addr netip.AddrPort, grantDir string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.mirrorAddr = addr
	e.mirrorGrantDir = strings.TrimSpace(grantDir)
}

// CapsuleMirrorStatus reports whether L2 capsules use the host package
// mirror on this computer, for which ecosystems, and why not.
func (e *Executor) CapsuleMirrorStatus() mirrorgrant.Status {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.capsuleMirrorsLocked()
}

// capsuleMirrorsLocked reads the grant; a grant with no route address is not
// in force. Callers hold e.mu.
func (e *Executor) capsuleMirrorsLocked() mirrorgrant.Status {
	st := mirrorgrant.ReadGrant(e.mirrorGrantDir)
	if st.Granted && !e.mirrorAddr.IsValid() {
		return mirrorgrant.Status{Reason: "granted, but this computer has no address for the host package mirror"}
	}
	return st
}

// egressPolicyLocked is the policy for a new capsule: L2, or the claude
// mode's model-API-only policy. Both keep the Go module proxy route; only L2
// takes the package mirror grant.
func (e *Executor) egressPolicyLocked(claude bool, mirrors mirrorgrant.Status, relaySecret string) EgressPolicy {
	policy := EcosystemEgressPolicy()
	if claude {
		policy = ClaudeEgressPolicy()
		policy.ModelRelay = &ModelRelayRoute{Addr: e.claudeRelayAddr, Secret: relaySecret, Bearer: e.claudeRelayBearer}
	}
	policy.TunnelIdentity = e.tunnelIdentity.normalized()
	if e.goModuleProxy.IsValid() {
		policy.Routes = map[string]netip.AddrPort{GoProxyRouteHost: e.goModuleProxy}
	}
	if !claude {
		policy = applyCapsuleMirrors(policy, mirrors, e.mirrorAddr, e.goModuleProxy.IsValid())
	}
	return policy
}

// NewExecutor constructs guest-local capsule authority. brokerPath must name a
// regular, immutable capsule-broker executable; its digest is pinned now and
// rechecked before every spawn.
func NewExecutor(stateDir, lowerDir, brokerPath string, vmMemoryTotal int64) *Executor {
	return NewExecutorWithSource(stateDir, lowerDir, "", brokerPath, vmMemoryTotal)
}

// ErrSubjectArtifactUnavailable marks a durable capsule artifact ref (subject
// tree or receipt) whose bytes are permanently absent or corrupt — the
// realization that held them is gone. Transient I/O errors never carry this
// sentinel; it means "this ref will never resolve again".
var ErrSubjectArtifactUnavailable = errors.New("capsule subject artifact unavailable or corrupt")

func NewExecutorWithSource(stateDir, lowerDir, sourceDir, brokerPath string, vmMemoryTotal int64) *Executor {
	return NewExecutorWithArtifacts(stateDir, "", lowerDir, sourceDir, brokerPath, vmMemoryTotal)
}

// NewExecutorWithArtifacts splits durable artifact authority (subjects/ and
// receipts/, named by durable capsule-subject:/receipt refs committed to the
// store) from ephemeral capsule scratch. artifactDir must live on persistent
// guest storage; stateDir may be tmpfs. An empty artifactDir falls back to
// stateDir — valid only where stateDir is itself durable (tests).
func NewExecutorWithArtifacts(stateDir, artifactDir, lowerDir, sourceDir, brokerPath string, vmMemoryTotal int64) *Executor {
	if strings.TrimSpace(artifactDir) == "" {
		artifactDir = stateDir
	}
	e := &Executor{
		capsules:          make(map[string]*Capsule),
		capabilities:      make(map[capKey]*Capability),
		controlHandles:    make(map[capKey]string),
		revokedCaps:       make(map[string]bool),
		executionReceipts: make(map[string]ExecutionReceipt),
		grantedReceipts:   make(map[string]GrantedExecutionReceipt),
		jobs:              make(map[string]*capsuleJob),
		stateDir:          filepath.Clean(stateDir),
		artifactDir:       filepath.Clean(artifactDir),
		lowerDir:          filepath.Clean(lowerDir),
		sourceDir:         filepath.Clean(sourceDir),
		brokerPath:        filepath.Clean(brokerPath),
		vmMemoryTotal:     vmMemoryTotal,
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		e.initErr = fmt.Errorf("capsule: generate guest capability key: %w", err)
		return e
	}
	e.publicKey, e.privateKey = publicKey, privateKey
	sweepSourceCacheBuilds(e.stateDir)
	e.brokerDigest, e.initErr = digestRegularFile(e.brokerPath)
	// Restart rule: jobs open before this boot ended with their capsules.
	e.closeInterruptedJobs()
	return e
}

// SetBinaryReuseGate installs the switch that moves Freeze's binary-reuse test
// from "the running binary's commit is the source's" to "no binary-input path
// differs between them". The gate is called at each Freeze, so a setting that
// loads after the executor is built (source.projection) still takes effect.
// No gate, or a gate that returns false, is the old rule.
func (e *Executor) SetBinaryReuseGate(gate func() bool) { e.reuseGate.set(gate) }

// SetBinaryReuseByInputDiff is SetBinaryReuseGate with a fixed answer.
func (e *Executor) SetBinaryReuseByInputDiff(on bool) {
	e.reuseGate.set(func() bool { return on })
}

// SourceDir is the capsule source repository the executor seeds from.
func (e *Executor) SourceDir() string { return e.sourceDir }

func (e *Executor) reuseDiffer() BinaryInputDiffer {
	return e.reuseGate.differ(e.sourceDir)
}

// InitializationError reports fail-closed construction validation before the
// executor is wired into a production role registry.
func (e *Executor) InitializationError() error {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.initErr
}

const subjectArtifactPrefix = "capsule-subject:sha256:"

func (e *Executor) subjectArtifactPath(ref string) (string, string, error) {
	if !strings.HasPrefix(ref, subjectArtifactPrefix) {
		return "", "", fmt.Errorf("capsule subject artifact ref is invalid")
	}
	digest := strings.TrimPrefix(ref, subjectArtifactPrefix)
	if len(digest) != sha256.Size*2 {
		return "", "", fmt.Errorf("capsule subject artifact digest is invalid")
	}
	if _, err := hex.DecodeString(digest); err != nil || strings.ToLower(digest) != digest {
		return "", "", fmt.Errorf("capsule subject artifact digest is invalid")
	}
	root := filepath.Join(e.artifactRoot(), "subjects", digest, "workspace", "platform")
	return root, digest, nil
}

// artifactRoot resolves the durable artifact directory; executors built
// without NewExecutorWithArtifacts (literal test fixtures) fall back to
// stateDir, preserving the pre-split single-directory layout.
func (e *Executor) artifactRoot() string {
	if e.artifactDir == "" {
		return e.stateDir
	}
	return e.artifactDir
}

// PreflightSourceSnapshot persists an immutable content-addressed complete-tree
// source before assignment Open. A candidate ref selects that exact prior
// artifact; empty selects the current clean committed source tree.
func (e *Executor) PreflightSourceSnapshot(ctx context.Context, candidateRef string) (SourcePreflight, error) {
	candidateRef = strings.TrimSpace(candidateRef)
	if strings.HasPrefix(candidateRef, "capsule-source-git:") {
		// Resume path: a committed open pins its subject as
		// capsule-source-git:<commit>:sha256:<digest>. Re-derive the digest
		// from the pinned commit — the live tree may have moved since the
		// durable open; the commit identity is what the binding recorded.
		raw := strings.TrimPrefix(candidateRef, "capsule-source-git:")
		separator := strings.Index(raw, ":sha256:")
		if separator <= 0 {
			return SourcePreflight{}, fmt.Errorf("capsule source artifact ref is invalid")
		}
		commit, digest := raw[:separator], raw[separator+len(":sha256:"):]
		decodedCommit, decodeErr := hex.DecodeString(commit)
		if decodeErr != nil || (len(decodedCommit) != 20 && len(decodedCommit) != 32) {
			return SourcePreflight{}, fmt.Errorf("capsule source artifact commit is invalid")
		}
		actual, digestErr := e.commitDigest(ctx, commit)
		if digestErr != nil || actual != digest {
			return SourcePreflight{}, fmt.Errorf("capsule source artifact is unavailable or corrupt")
		}
		return SourcePreflight{SubjectDigest: digest, ArtifactRef: candidateRef}, nil
	}
	if candidateRef != "" {
		root, digest, err := e.subjectArtifactPath(candidateRef)
		if err != nil {
			return SourcePreflight{}, err
		}
		actual, err := digestCanonicalSubjectTree(ctx, root)
		if err != nil || actual != digest {
			return SourcePreflight{}, fmt.Errorf("%w: %s", ErrSubjectArtifactUnavailable, candidateRef)
		}
		return SourcePreflight{SubjectDigest: digest, ArtifactRef: candidateRef}, nil
	}
	commit, err := immutableGitCommitIdentity(ctx, e.sourceDir)
	if err != nil {
		return SourcePreflight{}, err
	}
	digest, err := e.commitDigest(ctx, commit)
	if err != nil {
		return SourcePreflight{}, err
	}
	return SourcePreflight{SubjectDigest: digest, ArtifactRef: "capsule-source-git:" + commit + ":sha256:" + digest}, nil
}

// PreflightSourceCommit persists the immutable content-addressed source of one
// named commit, the way PreflightSourceSnapshot does for the repository's
// clean HEAD (U4: a rebase round starts from the booted base B', not from HEAD,
// which at stack_base_moved is the projection commit on the old base). The
// commit must be a full object id that is in the source repository.
func (e *Executor) PreflightSourceCommit(ctx context.Context, commit string) (SourcePreflight, error) {
	commit = strings.TrimSpace(commit)
	decoded, err := hex.DecodeString(commit)
	if err != nil || (len(decoded) != 20 && len(decoded) != 32) {
		return SourcePreflight{}, fmt.Errorf("capsule source commit is invalid")
	}
	digest, err := e.commitDigest(ctx, commit)
	if err != nil {
		return SourcePreflight{}, err
	}
	return SourcePreflight{SubjectDigest: digest, ArtifactRef: "capsule-source-git:" + commit + ":sha256:" + digest}, nil
}

// canonicalTreeDigestVersion names the algorithm of
// canonicalImmutableCommitDigest and digestCanonicalSubjectTree. Change it
// with any change to what they hash, so no cached digest outlives its
// algorithm.
//
// Version 2: generated residue (generatedSourcePath) is excluded from both.
// The version keys only the per-process commitDigests cache; nothing
// persisted carries it.
const canonicalTreeDigestVersion = 2

// commitDigestCacheLimit bounds commitDigests: a process sees one source
// commit per deploy plus the few its assignments pin.
const commitDigestCacheLimit = 64

// commitDigestKey keys a commit's cached canonical digest. A commit id names
// one immutable tree, and an Executor reads one sourceDir, so the commit and
// the algorithm version are the whole key.
type commitDigestKey struct {
	Version int
	Commit  string
}

// commitDigest is canonicalImmutableCommitDigest of e.sourceDir at commit,
// computed once per process (option 2 of
// docs/problems/capsule-coldstart-18s-2026-10-22.md): the cast's preflight
// proves it, and the admission preflight of the same commit reuses it.
// Failures are never cached. What this gives up: a resume preflight no
// longer notices the object store changing after the first proof. The copy
// at spawn still reads every blob from the store, checks each against its
// object id, and refuses a tree whose digest is not the binding's, so a
// changed store still stops the spawn, one step later.
func (e *Executor) commitDigest(ctx context.Context, commit string) (string, error) {
	key := commitDigestKey{Version: canonicalTreeDigestVersion, Commit: commit}
	e.commitDigestMu.Lock()
	digest, ok := e.commitDigests[key]
	e.commitDigestMu.Unlock()
	if ok {
		return digest, nil
	}
	digest, err := canonicalImmutableCommitDigest(ctx, e.sourceDir, commit)
	if err != nil {
		return "", err
	}
	e.commitDigestMu.Lock()
	defer e.commitDigestMu.Unlock()
	if e.commitDigests == nil || len(e.commitDigests) >= commitDigestCacheLimit {
		e.commitDigests = make(map[commitDigestKey]string)
	}
	e.commitDigests[key] = digest
	return digest, nil
}

// SpawnLaunchBudget bounds launching a capsule (admission, source, bind,
// broker start, activation). The computer-state files layer is built between
// two launch contexts, so a slow walk never hands the launch an expired one.
const SpawnLaunchBudget = 90 * time.Second

// Spawn creates an isolated capsule with a private user/PID/mount/network/UTS/
// IPC/cgroup namespace, overlay root, cgroup-v2 budget, and broker process.
func (e *Executor) Spawn(ctx context.Context, spec SpawnSpec) (_ *Capsule, retErr error) {
	if err := validateSpawnSpec(spec); err != nil {
		return nil, err
	}
	// One log line per phase under the capsule id (log lines only). The
	// first deferred call runs last, so the total sees the cleanup's error.
	timer := newSpawnPhaseTimer(spec.CapsuleID)
	defer func() { timer.done(retErr) }()
	// The launch deadline bounds launching (admission, source, bind, broker),
	// never the store snapshot, which has its own budget; the launch gets a
	// fresh deadline after the snapshot so it never starts expired.
	parentCtx := ctx
	ctx, cancelLaunch := context.WithTimeout(parentCtx, SpawnLaunchBudget)
	defer cancelLaunch()
	// A build capsule reserves its baseline on the host first, off the
	// executor lock (S4): a refusal refuses the spawn with the host's reason; a host
	// that cannot be asked leaves the spawn as before. A spawn that fails
	// later gives the reservation back, unless the failure was a capsule of
	// the same id that already holds it.
	if bytes := spec.SizeClass.HostReservationBytes(); bytes > 0 {
		if hm := e.hostMemoryHook(); hm != nil && !e.HasCapsule(spec.CapsuleID) {
			if err := hm.AdmitBuild(ctx, spec.CapsuleID, bytes); err != nil {
				var refusal *HostMemoryRefusal
				if errors.As(err, &refusal) {
					return nil, err
				}
				log.Printf("capsule %s: host build reservation not confirmed, spawning as before: %v", spec.CapsuleID, err)
			}
			defer func() {
				if retErr != nil && !e.HasCapsule(spec.CapsuleID) {
					hm.ReleaseBuild(spec.CapsuleID)
				}
			}()
			timer.phase("host_admission")
		}
	}
	// The Claude delegate's grant is a network read (up to its timeout),
	// made before the executor lock so no other spawn or teardown waits on
	// it.
	var claudeStatus ClaudeDelegateStatus
	if spec.ClaudeDelegate {
		claudeStatus = e.ClaudeDelegateStatus()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	timer.phase("executor_lock")
	if e.initErr != nil {
		return nil, e.initErr
	}
	if _, exists := e.capsules[spec.CapsuleID]; exists {
		return nil, fmt.Errorf("capsule %s already exists", spec.CapsuleID)
	}
	// A paused capsule's resume does its teardown, digest and moves outside
	// e.mu under the resuming guard; a same-id Spawn must not overlap it.
	if e.resumingIDs[spec.CapsuleID] {
		return nil, fmt.Errorf("capsule %s is being resumed", spec.CapsuleID)
	}
	memory, err := planCapsuleMemory(e.memoryPolicy, spec)
	if err != nil {
		return nil, err
	}
	if err := e.admitCapsuleMemoryLocked(memory.Admit); err != nil {
		return nil, err
	}
	if digest, err := digestRegularFile(e.brokerPath); err != nil || digest != e.brokerDigest {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("capsule broker digest changed after executor initialization")
	}
	if info, err := os.Stat(e.lowerDir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("capsule lower root is unavailable: %s", e.lowerDir)
	}
	if info, err := os.Stat(e.sourceDir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("capsule source root is unavailable: %s", e.sourceDir)
	}

	if free, err := stateFreeBytes(e.stateDir); err == nil && free < StateFloorBytes {
		return nil, fmt.Errorf("capsule state volume has %d MiB free, below the %d MiB floor", free>>20, StateFloorBytes>>20)
	}
	timer.phase("admit_checks")
	// A claude-mode capsule needs the gateway's grant now, and gets its own
	// relay secret; no credential enters the capsule.
	var claudeToken string
	if spec.ClaudeDelegate {
		if !spec.Egress {
			return nil, fmt.Errorf("claude-mode capsule requires egress")
		}
		if !claudeStatus.Available {
			return nil, fmt.Errorf("%w: %s", ErrClaudeDelegateUnavailable, claudeStatus.Reason)
		}
		if !e.claudeRelayAddr.IsValid() || e.claudeRelayBearer == nil {
			return nil, fmt.Errorf("%w: this computer has no gateway route for the model relay", ErrClaudeDelegateUnavailable)
		}
		secret, err := NewClaudeRelaySecret()
		if err != nil {
			return nil, fmt.Errorf("claude-mode capsule relay secret: %w", err)
		}
		claudeToken = secret
	}

	controlHandle, err := randomOpaque("c-")
	if err != nil {
		return nil, err
	}
	base := filepath.Join(e.stateDir, spec.CapsuleID)
	caps := &Capsule{
		ID:          spec.CapsuleID,
		State:       StateSpawning,
		UpperDir:    filepath.Join(base, "upper"),
		WorkDir:     filepath.Join(base, "work"),
		MergedDir:   filepath.Join(base, "root"),
		MemoryMax:   memory.Max,
		MemoryHigh:  memory.High,
		OwnerRunID:  spec.OwnerRunID,
		StartedAt:   time.Now().UTC(),
		Spec:        spec,
		revokedCaps: make(map[string]bool),

		memoryAdmitted: memory.Admit,
		memoryPolicy:   e.memoryPolicy,
	}
	if claudeToken != "" {
		caps.claudeToken = []byte(claudeToken)
	}
	if _, err := os.Lstat(base); err == nil {
		return nil, fmt.Errorf("capsule state %s is quarantined or already exists", spec.CapsuleID)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return nil, fmt.Errorf("capsule create state: %w", err)
	}
	_ = os.Chmod(base, 0o755)
	if spec.SeedUpper != "" {
		// A paused capsule's resume (Decision 8): the preserved upper moves
		// into place before anything is mounted.
		if err := seedCapsuleUpper(e.stateDir, spec, caps.UpperDir); err != nil {
			_ = removePrivateTree(base)
			return nil, err
		}
	}
	mounted := false
	defer func() {
		if retErr == nil {
			return
		}
		var cleanupErr error
		caps.stopping.Store(true)
		if caps.Process != nil {
			_ = caps.Process.Kill()
			if caps.wait != nil {
				_ = caps.wait()
			}
		}
		cleanupErr = errors.Join(cleanupErr, caps.closeListener())
		e.brokerLogs.end(caps.ID, "")
		caps.closeEgress()
		if caps.Cgroup != nil {
			cleanupErr = errors.Join(cleanupErr, caps.Cgroup.Delete())
		}
		if mounted {
			cleanupErr = errors.Join(cleanupErr, unmountCapsuleRoot(caps.MergedDir))
		}
		if cleanupErr == nil {
			cleanupErr = removePrivateTree(base)
		}
		if cleanupErr != nil {
			retErr = errors.Join(retErr, fmt.Errorf("capsule admission cleanup failed: %w", cleanupErr))
		}
	}()

	source := SourcePreflight{SubjectDigest: strings.TrimSpace(spec.ExpectedSubjectDigest), ArtifactRef: strings.TrimSpace(spec.SourceArtifactRef)}
	spawnPreflight := source.SubjectDigest == "" && source.ArtifactRef == ""
	if spawnPreflight {
		source, err = e.PreflightSourceSnapshot(ctx, "")
		if err != nil {
			return nil, fmt.Errorf("capsule preflight source: %w", err)
		}
	}
	timer.phase("state_dir", fmt.Sprintf("preflight=%t", spawnPreflight))
	// The pinned source is a shared, content-addressed, read-only lower
	// (source_cache.go): built once per subject digest, then a hit costs a
	// stat. Only the selfdev inputs (verifier bundle, carried patch) are
	// per-capsule, in sourceLower.
	sourceLower := filepath.Join(base, "source-lower")
	cacheLower, cacheKey, cacheHit, err := e.pinnedSourceLower(ctx, source, timer)
	if err != nil {
		return nil, err
	}
	caps.sourceCacheKey = cacheKey
	sourceDigest := source.SubjectDigest
	if err := writeSourceLowerRef(base, cacheLower); err != nil {
		return nil, fmt.Errorf("capsule source lower reference: %w", err)
	}
	timer.phase("source_lower_ready", fmt.Sprintf("cache_hit=%t", cacheHit))
	extraLower := spec.VerifierBundleDir != "" || spec.CarriedPatchDir != "" || spec.InputsDir != ""
	if extraLower {
		_ = os.MkdirAll(sourceLower, 0o755)
		_ = os.Chmod(sourceLower, 0o755)
	}
	if spec.VerifierBundleDir != "" {
		bundleTarget := filepath.Join(sourceLower, "selfdev", "bundle")
		if err := copyCanonicalSubjectTree(ctx, spec.VerifierBundleDir, bundleTarget); err != nil {
			return nil, fmt.Errorf("capsule verifier bundle copy: %w", err)
		}
		if err := os.WriteFile(filepath.Join(bundleTarget, "binding.json"), []byte(spec.VerifierBinding), 0o444); err != nil {
			return nil, fmt.Errorf("capsule verifier binding: %w", err)
		}
		if err := makeSubjectTreeReadOnly(bundleTarget); err != nil {
			return nil, err
		}
	}
	if spec.CarriedPatchDir != "" {
		carriedTarget := filepath.Join(sourceLower, "selfdev", "carried")
		if err := copyCanonicalSubjectTree(ctx, spec.CarriedPatchDir, carriedTarget); err != nil {
			return nil, fmt.Errorf("capsule carried patch input copy: %w", err)
		}
		if err := makeSubjectTreeReadOnly(carriedTarget); err != nil {
			return nil, err
		}
	}
	timer.phase("selfdev_inputs", fmt.Sprintf("verifier=%t carried=%t", spec.VerifierBundleDir != "", spec.CarriedPatchDir != ""))
	if spec.InputsDir != "" {
		// Only the named bodies, bounded by StageInputs; no store copy.
		linked, copied, inputBytes, err := materializeInputs(ctx, spec.InputsDir, filepath.Join(sourceLower, filepath.FromSlash(InputsPrefix)))
		if err != nil {
			return nil, fmt.Errorf("capsule inputs: %w", err)
		}
		timer.phase("inputs", fmt.Sprintf("linked=%d copied=%d bytes=%d", linked, copied, inputBytes))
	}
	caps.SourceSnapshotDigest = sourceDigest
	pinnedLayers := cacheLower
	if extraLower {
		pinnedLayers = sourceLower + ":" + cacheLower
	}
	lowerLayers := pinnedLayers + ":" + e.lowerDir
	var computerState *ComputerStateReceipt
	if spec.ComputerState {
		// The computer's state as data, between the source and the guest
		// root (docs/design/capsule-overlay-computer-state-2026-11-03.md),
		// or withheld from a capsule holding a raw model credential.
		var layer string
		computerState, layer = e.prepareComputerState(ctx, spec, claudeToken, base)
		if layer != "" {
			lowerLayers = pinnedLayers + ":" + layer + ":" + e.lowerDir
		}
		timer.phase("computer_files", fmt.Sprintf("state=%q files=%t linked=%d", computerState.ComputerState, computerState.Files, computerState.LinkedFiles))
	}
	// The lowest layer is the guest's own root: hide its release tree behind
	// an empty capsule-owned directory so a build can write the release
	// (Failure 21, engineering-completion-path-cluster-2026-10-20.md).
	if err := prepareCapsuleReleaseDir(caps.UpperDir, capsuleNamespaceHostID, capsuleNamespaceHostID); err != nil {
		return nil, err
	}
	if computerState != nil {
		if err := writeComputerStateReceipt(caps.UpperDir, *computerState); err != nil {
			// The copies are data, not a precondition: the capsule starts,
			// and the Capsule and the log keep the receipt.
			log.Printf("capsule %s: computer state receipt not written: %v", spec.CapsuleID, err)
		}
		caps.ComputerState = computerState
		log.Printf("capsule %s: computer state files=%t linked=%d bytes=%d left_out=%v lock_held_ms=%d refused=%q", spec.CapsuleID, computerState.Files, computerState.LinkedFiles, computerState.LinkedBytes, computerState.LeftOutCounts, computerState.LockHeldMS, computerState.Refused)
		cancelLaunch()
		var cancelFresh context.CancelFunc
		ctx, cancelFresh = context.WithTimeout(parentCtx, SpawnLaunchBudget)
		defer cancelFresh()
	}
	if err := MountOverlayFS(caps.MergedDir, caps.UpperDir, caps.WorkDir, lowerLayers); err != nil {
		return nil, err
	}
	mounted = true
	timer.phase("overlay_mount")
	if err := prepareCapsuleRoot(caps.MergedDir, caps.UpperDir); err != nil {
		return nil, err
	}
	if err := installBrokerMount(ctx, e.brokerPath, caps.MergedDir); err != nil {
		return nil, err
	}
	timer.phase("root_prepare")
	if spec.VerifierBundleDir != "" {
		// The frozen bundle must not be shadowable through the overlay upper:
		// a writable verifier cell could otherwise replace /selfdev/bundle and
		// inspect a bundle that is not the operation's. Bind the lower copy
		// read-only over the merged path so the mount itself is the binding.
		bundleMount := filepath.Join(caps.MergedDir, "selfdev", "bundle")
		bundleSource := filepath.Join(sourceLower, "selfdev", "bundle")
		if err := waitForCommandStart(ctx, capsuleBrokerStartTimeout, func() error {
			return unix.Mount(bundleSource, bundleMount, "", unix.MS_BIND, "")
		}); err != nil {
			return nil, fmt.Errorf("capsule bind verifier bundle: %w", err)
		}
		if err := waitForCommandStart(ctx, capsuleBrokerStartTimeout, func() error {
			return unix.Mount("", bundleMount, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV, "")
		}); err != nil {
			return nil, fmt.Errorf("capsule harden verifier bundle mount: %w", err)
		}
	}
	if spec.CarriedPatchDir != "" {
		// Like the verifier bundle: the carried patch must not be shadowable
		// through the overlay upper, so the lower copy is bound read-only
		// over the merged path.
		carriedMount := filepath.Join(caps.MergedDir, "selfdev", "carried")
		carriedSource := filepath.Join(sourceLower, "selfdev", "carried")
		if err := waitForCommandStart(ctx, capsuleBrokerStartTimeout, func() error {
			return unix.Mount(carriedSource, carriedMount, "", unix.MS_BIND, "")
		}); err != nil {
			return nil, fmt.Errorf("capsule bind carried patch input: %w", err)
		}
		if err := waitForCommandStart(ctx, capsuleBrokerStartTimeout, func() error {
			return unix.Mount("", carriedMount, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV, "")
		}); err != nil {
			return nil, fmt.Errorf("capsule harden carried patch input mount: %w", err)
		}
	}
	timer.phase("selfdev_binds")
	cgroup, err := createCapsuleCgroup(spec.CapsuleID, spec, memory)
	if err != nil {
		return nil, err
	}
	caps.Cgroup = cgroup
	// The capsules aggregate weighs below the guest's own services (S4);
	// best effort, as a weight only shares contended CPU.
	if err := writeCgroupFile(capsulesCPUWeightFile, strconv.FormatUint(capsulesCPUWeight, 10)); err != nil {
		log.Printf("capsule %s: capsules aggregate cpu.weight: %v", spec.CapsuleID, err)
	}
	// Under doctrine no capsule starts without the aggregate bound (review
	// B5); the deferred cleanup deletes the cgroup just made.
	if err := e.ensureCapsuleAggregateLocked(); err != nil {
		return nil, err
	}
	timer.phase("cgroup")
	if spec.Egress {
		if err := e.startEgressLocked(caps); err != nil {
			return nil, err
		}
		timer.phase("egress")
	}
	if err := e.startBrokerLocked(ctx, caps, claudeToken, timer); err != nil {
		return nil, err
	}

	caps.State = StateActive
	e.capsules[caps.ID] = caps
	e.controlHandles[capKey{AgentRunID: spec.OwnerRunID, Handle: controlHandle}] = caps.ID
	e.vmMemoryUsed += caps.admittedMemory()
	timer.markOK()
	return caps, nil
}

// startEgressLocked serves an L2 capsule's egress socket from outside the
// capsule. The socket is owned by the capsule's mapped host uid so the
// broker can connect; every connection is logged to the guest journal and
// to the capsule's egress ledger under the persistent artifact root.
func (e *Executor) startEgressLocked(caps *Capsule) error {
	socketPath := filepath.Join(caps.MergedDir, strings.TrimPrefix(EgressSocketPath, "/"))
	_ = os.Remove(socketPath)
	listener, err := listenUnixAt(socketPath)
	if err != nil {
		return fmt.Errorf("capsule egress listener: %w", err)
	}
	if err := os.Chown(socketPath, capsuleNamespaceHostID, capsuleNamespaceHostID); err != nil {
		_ = listener.Close()
		return fmt.Errorf("capsule egress socket owner: %w", err)
	}
	if err := os.Chmod(socketPath, 0o600); err != nil {
		_ = listener.Close()
		return fmt.Errorf("capsule egress socket mode: %w", err)
	}
	ledgerDir := filepath.Join(e.artifactRoot(), "egress")
	ledgerPath := filepath.Join(ledgerDir, caps.ID+".jsonl")
	// The grant is read once per capsule: its route, allowlist and client
	// settings come from the same reading.
	var mirrors mirrorgrant.Status
	if !caps.Spec.ClaudeDelegate {
		if mirrors = e.capsuleMirrorsLocked(); mirrors.Granted {
			caps.mirrors = mirrors.Ecosystems
		}
	}
	sink := newEgressSink(ledgerPath, log.Printf, time.Now, egressSinkLogEvery)
	proxy := NewEgressProxy(caps.ID, e.egressPolicyLocked(caps.Spec.ClaudeDelegate, mirrors, string(caps.claudeToken)), sink.Record)
	caps.egressSink = sink
	caps.egress = proxy
	go func() { _ = proxy.Serve(listener) }()
	return nil
}

// BrokerAmbientCaps is the capability set the broker launcher starts with.
// A process launched into the capsule's user namespace this way holds only
// its ambient set, not the full root set, so an ecosystem_proxy (L2) broker
// also needs CAP_NET_ADMIN to bring up lo. The broker's
// DropBrokerCapabilities clears it from the permitted and bounding sets once
// the forwarder is listening, which clears it from the ambient set as well
// (docs/archive/problems/l2-broker-cannot-bring-up-loopback-2026-10-10.md).
func BrokerAmbientCaps(egress bool) []uintptr {
	ambient := []uintptr{unix.CAP_SYS_ADMIN, unix.CAP_SETPCAP, unix.CAP_DAC_OVERRIDE, unix.CAP_FOWNER, unix.CAP_CHOWN, unix.CAP_SETUID, unix.CAP_SETGID}
	if egress {
		ambient = append(ambient, unix.CAP_NET_ADMIN)
	}
	return ambient
}

func (e *Executor) startBrokerLocked(ctx context.Context, caps *Capsule, claudeToken string, timer *spawnPhaseTimer) error {
	hostSocket := filepath.Join(caps.MergedDir, "run", "capsule", "broker.sock")
	_ = os.Remove(hostSocket)
	listener, err := listenUnixAt(hostSocket)
	if err != nil {
		return fmt.Errorf("capsule create parent broker listener: %w", err)
	}
	caps.listenerMu.Lock()
	caps.listener = listener
	caps.listenerMu.Unlock()
	if err := os.Chmod(hostSocket, 0o600); err != nil {
		return fmt.Errorf("capsule secure parent broker listener: %w", err)
	}
	inheritedListener, err := listener.File()
	if err != nil {
		return fmt.Errorf("capsule duplicate broker listener: %w", err)
	}
	cgroupFile, err := caps.Cgroup.Open()
	if err != nil {
		_ = inheritedListener.Close()
		return err
	}
	args := []string{"--socket", "/run/capsule/broker.sock", "--listener-fd", "3", "--isolation-stage", "launcher", "--capsule-id", caps.ID, "--pubkey", hex.EncodeToString(e.publicKey), "--merged", "/", "--authorized-peer-uid", fmt.Sprint(capsuleNamespaceHostID), fmt.Sprintf("--egress=%t", caps.egress != nil)}
	cmd := exec.Command("/run/capsule/broker", args...)
	cmd.ExtraFiles = []*os.File{inheritedListener}
	cmd.Env = BrokerProcessEnv(os.LookupEnv)
	// The store Chromium for the jobs' Playwright, on every computer.
	cmd.Env = append(cmd.Env, browserBrokerEnv(e.browser, e.fontconfig, e.ffmpeg)...)
	// Package mirrors: the granted ecosystems, for the broker's workload
	// client settings (mirror.go); nothing on an ungranted computer.
	cmd.Env = append(cmd.Env, mirrorBrokerEnv(caps.mirrors)...)
	// Go bounds: the capsule's CPU quota and a memory bound, for its Go
	// workloads (go_bounds.go).
	cmd.Env = append(cmd.Env, capsuleBrokerGoBoundsEnv(caps)...)
	if claudeToken != "" {
		// Claude delegate (claude mode only): the broker reads the relay
		// secret once, removes it from its environment and hands it to the
		// claude process alone (cmd/capsule-broker/delegate.go). The desk MCP
		// socket path and server binary are fixed guest paths, not secrets.
		cmd.Env = append(cmd.Env,
			ClaudeDelegateBrokerTokenEnv+"="+claudeToken,
			ClaudeDelegateBrokerBinEnv+"="+e.claudeBinary,
			"CHOIR_DESK_SOCKET=/run/capsule/desk.sock",
			"CHOIR_DESK_MCP_BIN=/run/current-system/sw/bin/choir-desk-mcp",
		)
	}
	cmd.Stdout = os.Stdout
	// The broker's stderr goes to the journal as before and to a bounded
	// tail the observability route returns (broker_log.go).
	logPipe, err := attachBrokerLog(cmd, e.brokerLogs.register(caps.ID), os.Stderr)
	if err != nil {
		_ = inheritedListener.Close()
		_ = cgroupFile.Close()
		return err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Chroot:                     caps.MergedDir,
		Cloneflags:                 unix.CLONE_NEWUSER,
		Unshareflags:               unix.CLONE_NEWNS | unix.CLONE_NEWNET | unix.CLONE_NEWUTS | unix.CLONE_NEWIPC | unix.CLONE_NEWCGROUP,
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: capsuleNamespaceHostID, Size: 1}},
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: capsuleNamespaceHostID, Size: 1}},
		AmbientCaps:                BrokerAmbientCaps(caps.egress != nil),
		GidMappingsEnableSetgroups: false,
		UseCgroupFD:                true,
		CgroupFD:                   int(cgroupFile.Fd()),
		Pdeathsig:                  syscall.SIGKILL,
	}
	// Started on a thread that outlives the launcher (broker_exit_linux.go).
	if err := caps.startBrokerProcess(ctx, capsuleBrokerStartTimeout, cmd); err != nil {
		_ = inheritedListener.Close()
		_ = cgroupFile.Close()
		logPipe.abort()
		return fmt.Errorf("capsule start broker launcher: %w", err)
	}
	_ = inheritedListener.Close()
	_ = cgroupFile.Close()
	logPipe.started()
	timer.phase("broker_start")
	inspector := InspectorRole()
	if inspector == "" {
		return fmt.Errorf("capsule broker readiness: no desk holds capsule.read")
	}
	readinessCapability := &Capability{
		CapabilityID: "broker-readiness-" + caps.ID, Handle: "broker-readiness", CapsuleID: caps.ID,
		AgentRunID: "guest-core-readiness", AgentRole: inspector, TargetCapsule: caps.ID,
		Verbs: RoleVerbSets()[inspector], ExpiresAt: time.Now().UTC().Add(time.Minute),
	}
	if err := SignCapability(readinessCapability, e.privateKey, "guest-ephemeral"); err != nil {
		return fmt.Errorf("capsule sign broker readiness capability: %w", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	var lastErr error
	probes := 0
	for {
		probes++
		// The client keeps the real path and derives a dial address on each
		// dial, so a re-dial after a transport error never uses a closed
		// descriptor.
		client := NewBrokerClient(hostSocket, e.publicKey)
		if err := client.Connect(ctx); err != nil {
			lastErr = err
		} else if _, probeErr := client.Stat(ctx, readinessCapability, "."); probeErr != nil {
			lastErr = probeErr
			_ = client.Close()
		} else {
			caps.broker = client
			timer.phase("broker_ready", fmt.Sprintf("probes=%d", probes))
			// From readiness on, an exit nobody asked for is a death
			// (broker_exit_linux.go).
			go e.watchBrokerExit(caps)
			return nil
		}
		if time.Now().After(deadline) {
			return brokerReadinessTimeoutError(lastErr)
		}
		select {
		case <-caps.processDone:
			tail := e.brokerLogs.tailOf(caps.ID)
			tail.waitStream(brokerLogDrainWait)
			if last := tail.last(); last != "" {
				return fmt.Errorf("capsule broker exited before readiness: %v; last broker log line: %s", caps.processErr, last)
			}
			return fmt.Errorf("capsule broker exited before readiness: %v", caps.processErr)
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func brokerReadinessTimeoutError(lastErr error) error {
	if lastErr == nil {
		return fmt.Errorf("capsule broker readiness timed out")
	}
	return fmt.Errorf("capsule broker readiness timed out: %w", lastErr)
}

// Destroy terminates the namespace leader, unmounts the overlay, deletes the
// cgroup, and invalidates every capability targeting the capsule.
func (e *Executor) Destroy(ctx context.Context, id string) error {
	return e.destroy(ctx, id, syscall.SIGTERM)
}

func (e *Executor) ForceDestroy(ctx context.Context, id string) error {
	return e.destroy(ctx, id, syscall.SIGKILL)
}

func (e *Executor) destroy(ctx context.Context, id string, signal syscall.Signal) error {
	endLock := e.beginStep(id, "capsule.destroy.lock_wait")
	e.mu.Lock()
	endLock(nil)
	defer e.mu.Unlock()
	caps, ok := e.capsules[id]
	if !ok {
		return fmt.Errorf("capsule %s not found", id)
	}
	caps.State = StateDestroying
	caps.stopping.Store(true)
	// ForceDestroy (owner cancel, a terminal trajectory) clears the pause
	// and its admission block; the directory's record goes with the tree.
	caps.paused.Store(false)
	caps.pauseBlock.Store(false)
	if caps.broker != nil {
		_ = caps.broker.Close()
	}
	_ = caps.closeListener()
	caps.closeControlListeners()
	caps.closeEgress()
	var cleanupErr error
	if caps.Process != nil {
		_ = caps.Process.Signal(signal)
		kill := func() error {
			if caps.Process == nil {
				return nil
			}
			return caps.Process.Kill()
		}
		endWait := e.beginStep(id, "capsule.destroy.wait_process")
		waitErr := waitCapsuleProcess(ctx, caps.wait, kill, capsuleProcessWaitTimeout)
		endWait(waitErr)
		if waitErr != nil {
			var exitErr *exec.ExitError
			if !errors.As(waitErr, &exitErr) && !strings.Contains(waitErr.Error(), "signal:") {
				cleanupErr = errors.Join(cleanupErr, waitErr)
			}
		}
	}
	if err := e.traceStep(id, "capsule.destroy.unmount", func() error { return unmountCapsuleRoot(caps.MergedDir) }); err != nil {
		cleanupErr = errors.Join(cleanupErr, err)
	}
	if caps.Cgroup != nil {
		// Kill every remaining task (the go_eval worker's subprocesses outlive
		// the main process), wait for the cgroup to drain, then delete. Delete
		// alone fails EBUSY on a non-empty cgroup — observed stranding the
		// capsule at revoke_requested on assignment completion.
		_ = caps.Cgroup.Kill()
		if err := e.traceStep(id, "capsule.destroy.cgroup_wait_empty", func() error { return caps.Cgroup.WaitEmpty(ctx) }); err != nil {
			cleanupErr = errors.Join(cleanupErr, err)
		} else {
			// memory.events as feedback (RES-04): read while the empty
			// cgroup still exists.
			e.recordMemoryReceiptLocked(caps)
			if teardownReclaimEnabled() {
				// Return the capsule's page cache before removal reparents it
				// (visual evidence slice V27); every capsule, since builds
				// leave cache too.
				endReclaim := e.beginStep(id, "capsule.destroy.reclaim")
				report := teardownReclaim(e.cgroupMemoryOf(caps))
				endReclaim(nil)
				if report != "" {
					log.Printf("capsule %s teardown memory: %s", id, report)
				}
			}
		}
		if err := e.traceStep(id, "capsule.destroy.cgroup_delete", func() error { return caps.Cgroup.Delete() }); err != nil {
			cleanupErr = errors.Join(cleanupErr, err)
		}
	}
	if cleanupErr == nil {
		if err := e.traceStep(id, "capsule.destroy.remove_tree", func() error { return removePrivateTree(filepath.Join(e.stateDir, id)) }); err != nil {
			cleanupErr = err
		}
	}
	for key, capability := range e.capabilities {
		if capability.TargetCapsule == id {
			e.revokedCaps[capability.CapabilityID] = true
			delete(e.capabilities, key)
		}
	}
	if cleanupErr != nil {
		// Keep the destroying capsule and its owner control handle quarantined so
		// ForceDestroy can retry cleanup. Never release its admission budget.
		return cleanupErr
	}
	for key, capsuleID := range e.controlHandles {
		if capsuleID == id {
			delete(e.controlHandles, key)
		}
	}
	caps.State = StateDestroyed
	e.brokerLogs.end(id, caps.brokerDeath())
	delete(e.capsules, id)
	e.vmMemoryUsed -= caps.admittedMemory()
	// Its host baseline and its jobs' leases end with it; ReleaseBuild
	// never blocks.
	if e.hostMemory != nil && caps.Spec.SizeClass.HostReservationBytes() > 0 {
		e.hostMemory.ReleaseBuild(id)
	}
	// Job memory boosts end with the capsule (J8): returned to the budget
	// here.
	e.returnMemoryBoostsLocked(caps)
	return nil
}

// MintCapability creates a random opaque handle bound to one agent run. Raw
// signed capability material remains inside guest core and is never returned by
// the agent tool surface.
func (e *Executor) MintCapability(agentRunID string, role AgentRole, capsuleID string, ttl time.Duration) (*Capability, error) {
	handle, err := randomOpaque("h-")
	if err != nil {
		return nil, err
	}
	return e.MintCapabilityHandle(agentRunID, role, capsuleID, handle, ttl, "")
}

// MintCapabilityHandle installs a runtime-precommitted opaque handle after the
// assignment opener has durably bound its digest. The handle remains usable
// only by the exact run/capsule pair and is never returned to the parent Management.
func (e *Executor) MintCapabilityHandle(agentRunID string, role AgentRole, capsuleID, handle string, ttl time.Duration, slot string) (*Capability, error) {
	if strings.TrimSpace(agentRunID) == "" || strings.TrimSpace(handle) == "" || handle != strings.TrimSpace(handle) || ttl <= 0 || ttl > 24*time.Hour {
		return nil, fmt.Errorf("capsule capability requires run identity, canonical opaque handle, and ttl in (0,24h]")
	}
	if !role.MutatesCapsule() && !role.ReadsCapsules() {
		return nil, fmt.Errorf("capsule capability role %q is not grantable", role)
	}
	// Slot is part of the minted authority: assigned Engineering runs carry
	// implementation or verifier; every other grant carries none. An
	// arbitrary slot must not mint.
	switch slot {
	case "", "implementation", "verifier":
	default:
		return nil, fmt.Errorf("capsule capability slot %q is not grantable", slot)
	}
	if !role.MutatesCapsule() && slot != "" {
		return nil, fmt.Errorf("capsule capability slot %q on a researcher grant", slot)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if role.MutatesCapsule() {
		if caps, ok := e.capsules[capsuleID]; !ok || caps.State != StateActive {
			return nil, fmt.Errorf("capsule %s is not active", capsuleID)
		}
	} else if capsuleID != "*" {
		return nil, fmt.Errorf("researcher capability must target wildcard")
	}
	key := capKey{AgentRunID: agentRunID, Handle: handle}
	if _, exists := e.capabilities[key]; exists {
		return nil, fmt.Errorf("capsule capability handle already exists")
	}
	capabilityID, err := randomOpaque("cap-")
	if err != nil {
		return nil, err
	}
	capability := &Capability{
		CapabilityID: capabilityID, Handle: handle, CapsuleID: capsuleID, AgentRunID: agentRunID,
		AgentRole: role, Slot: slot, TargetCapsule: capsuleID, Verbs: cloneVerbSet(RoleVerbSets()[role]),
		ExpiresAt: time.Now().UTC().Add(ttl),
	}
	if err := SignCapability(capability, e.privateKey, "guest-ephemeral"); err != nil {
		return nil, err
	}
	e.capabilities[key] = capability
	copy := *capability
	return &copy, nil
}

// AssignmentHandle resolves the only active opaque handle for an exact
// assignment run/capsule pair. It is a trusted runtime bridge, never a model
// result or durable field.
func (e *Executor) AssignmentHandle(agentRunID, capsuleID string) (string, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var handle string
	for key, capability := range e.capabilities {
		if key.AgentRunID != agentRunID || capability.TargetCapsule != capsuleID || e.revokedCaps[capability.CapabilityID] {
			continue
		}
		if handle != "" {
			return "", fmt.Errorf("capsule assignment capability is ambiguous")
		}
		handle = key.Handle
	}
	if handle == "" {
		return "", fmt.Errorf("capsule assignment capability unavailable")
	}
	return handle, nil
}

func (e *Executor) ResolveCapability(agentRunID, handle string) (*Capability, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	capability, ok := e.capabilities[capKey{AgentRunID: agentRunID, Handle: handle}]
	if !ok || e.revokedCaps[capability.CapabilityID] || time.Now().After(capability.ExpiresAt) {
		return nil, fmt.Errorf("capsule capability unavailable")
	}
	copy := *capability
	return &copy, nil
}

func (e *Executor) RevokeCapability(agentRunID, handle string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	key := capKey{AgentRunID: agentRunID, Handle: handle}
	capability, ok := e.capabilities[key]
	if !ok {
		return fmt.Errorf("capsule capability unavailable")
	}
	e.revokedCaps[capability.CapabilityID] = true
	delete(e.capabilities, key)
	if caps := e.capsules[capability.TargetCapsule]; caps != nil {
		caps.revokedCaps[capability.CapabilityID] = true
	}
	return nil
}

func (e *Executor) ResolveTarget(capability *Capability) ([]string, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if capability.TargetCapsule != "*" {
		if _, ok := e.capsules[capability.TargetCapsule]; !ok {
			return nil, fmt.Errorf("capsule target unavailable")
		}
		return []string{capability.TargetCapsule}, nil
	}
	ids := make([]string, 0, len(e.capsules))
	for id, caps := range e.capsules {
		if caps.State == StateActive {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// GoEval evaluates model-authored Go source inside the capsule's restricted
// Yaegi interpreter. It routes through the same broker as Bash exec (single
// broker invariant), spawns a killable worker process, and produces an
// auditable execution receipt.
func (e *Executor) GoEval(ctx context.Context, agentRunID, handle string, request GoEvalRequest) (GoEvalResult, error) {
	capability, caps, err := e.resolveOne(agentRunID, handle, "go_eval")
	if err != nil {
		return GoEvalResult{}, err
	}
	// Detect secret-bearing source BEFORE any dispatch. A secret-bearing Go
	// program must never execute; refusing after execution would let it
	// mutate/exfiltrate. No execution attempt is admitted for secret-bearing
	// source, so no receipt is required for a refused attempt.
	if err := secretBearingRefusal("Go source", request.Source); err != nil {
		return GoEvalResult{}, err
	}
	// Host-owned attempt record MUST exist regardless of outcome. We persist a
	// receipt for every admitted evaluation: success, interpreter error,
	// timeout, cancellation, and receipt-persistence failure. The source digest
	// is bound before dispatch so the record identifies exactly which program
	// ran, even when it failed. WorktreeDigest is the post-evaluation subject:
	// freeze/grant certifies that exact frozen tree, matching Exec.
	sourceDigest := computerevent.DigestBytes([]byte(request.Source))
	// The cell reads the run's jobs through choir.Poll (jobs.go).
	request.Jobs = e.JobViews(agentRunID)

	result, evalErr := caps.GoEval(ctx, capability, request)
	exitCode := 0
	stdoutDigest := computerevent.DigestBytes([]byte(result.Stdout))
	stderrDigest := computerevent.DigestBytes([]byte(result.Stderr))
	if evalErr != nil {
		exitCode = 1
		// An interpreter error or timeout must never look like a successful exit.
		if result.ExitCode != 0 {
			exitCode = result.ExitCode
		}
	} else {
		exitCode = result.ExitCode
	}

	worktreeDigest, digestErr := digestCapsuleWorktree(ctx, caps)
	if digestErr != nil {
		worktreeDigest = ""
	}

	receipt := ExecutionReceipt{
		AgentRunID: agentRunID, CapabilityHandleDigest: computerevent.DigestBytes([]byte(handle)),
		CapsuleID: caps.ID,
		Command:   "go_eval:" + sourceDigest, Cwd: request.Cwd, ExitCode: exitCode,
		StdoutDigest: stdoutDigest, StderrDigest: stderrDigest,
		WorktreeDigest: worktreeDigest, SourceTreeDigest: caps.SourceSnapshotDigest, OccurredAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	canonical, errJSON := computerevent.CanonicalJSON(receipt)
	if errJSON != nil {
		return GoEvalResult{}, errJSON
	}
	receipt.ReceiptRef = "capsule-go-eval:sha256:" + computerevent.DigestBytes(canonical)
	storedCanonical, errStored := computerevent.CanonicalJSON(receipt)
	if errStored != nil {
		return GoEvalResult{}, errStored
	}
	if errPersist := e.persistReceiptArtifact("execution", receipt.ReceiptRef, storedCanonical); errPersist != nil {
		return GoEvalResult{}, errPersist
	}
	e.mu.Lock()
	e.executionReceipts[receipt.ReceiptRef] = receipt
	e.mu.Unlock()

	// Bind the attempt outcome into the returned result so the actor can cite the
	// exact receipt even on failure; a timeout must not report ExitCode 0.
	result.ReceiptRef = receipt.ReceiptRef
	if result.ExitCode == 0 && evalErr != nil {
		result.ExitCode = exitCode
	}
	return result, evalErr
}

func (e *Executor) Exec(ctx context.Context, agentRunID, handle string, request ExecRequest) (ExecResult, error) {
	capability, caps, err := e.resolveOne(agentRunID, handle, "exec")
	if err != nil {
		return ExecResult{}, err
	}
	// Detect secret-bearing command BEFORE any dispatch. A secret-bearing
	// command must never execute; refusing after execution would let it
	// mutate/exfiltrate. No execution attempt is admitted for secret-bearing
	// commands.
	if err := secretBearingRefusal("command", request.Command); err != nil {
		return ExecResult{}, err
	}

	result, err := caps.Exec(ctx, capability, request)
	exitCode := 0
	stdoutDigest := computerevent.DigestBytes([]byte(result.Stdout))
	stderrDigest := computerevent.DigestBytes([]byte(result.Stderr))
	if err != nil {
		exitCode = 1
		if result.ExitCode != 0 {
			exitCode = result.ExitCode
		}
	} else {
		exitCode = result.ExitCode
	}

	worktreeDigest, errWorktree := digestCapsuleWorktree(ctx, caps)
	if errWorktree != nil {
		worktreeDigest = ""
	}
	receipt := ExecutionReceipt{
		AgentRunID: agentRunID, CapabilityHandleDigest: computerevent.DigestBytes([]byte(handle)),
		CapsuleID: caps.ID, Command: request.Command, Cwd: request.Cwd, ExitCode: exitCode,
		StdoutDigest: stdoutDigest, StderrDigest: stderrDigest,
		WorktreeDigest: worktreeDigest, SourceTreeDigest: caps.SourceSnapshotDigest, OccurredAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	canonical, errJSON := computerevent.CanonicalJSON(receipt)
	if errJSON != nil {
		return result, errJSON
	}
	receipt.ReceiptRef = "capsule-exec:sha256:" + computerevent.DigestBytes(canonical)
	storedCanonical, errStored := computerevent.CanonicalJSON(receipt)
	if errStored != nil {
		return result, errStored
	}
	if errPersist := e.persistReceiptArtifact("execution", receipt.ReceiptRef, storedCanonical); errPersist != nil {
		return result, errPersist
	}
	e.mu.Lock()
	e.executionReceipts[receipt.ReceiptRef] = receipt
	e.mu.Unlock()
	result.ReceiptRef = receipt.ReceiptRef
	if result.ExitCode == 0 && err != nil {
		result.ExitCode = exitCode
	}
	return result, err
}

func digestCapsuleWorktree(ctx context.Context, caps *Capsule) (string, error) {
	return digestCanonicalSubjectTree(ctx, filepath.Join(caps.MergedDir, "workspace", "platform"))
}

func receiptArtifactName(ref string) string {
	digest := sha256.Sum256([]byte(ref))
	return hex.EncodeToString(digest[:]) + ".json"
}

func (e *Executor) persistReceiptArtifact(kind, ref string, canonical []byte) error {
	root := filepath.Join(e.artifactRoot(), "receipts", kind)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	path := filepath.Join(root, receiptArtifactName(ref))
	if err := os.WriteFile(path, canonical, 0o400); err != nil {
		if existing, readErr := os.ReadFile(path); readErr != nil || !bytes.Equal(existing, canonical) {
			return fmt.Errorf("persist executor receipt artifact: %w", err)
		}
	}
	return nil
}

func (e *Executor) PersistGrantedFreezeReceipt(ctx context.Context, agentRunID, handle string) (CapsuleFateReceipt, error) {
	capability, caps, err := e.resolveOne(agentRunID, handle, "exec")
	if err != nil || !capability.AgentRole.MutatesCapsule() {
		return CapsuleFateReceipt{}, fmt.Errorf("capsule freeze receipt authority unavailable")
	}
	caps.mu.RLock()
	state := caps.State
	caps.mu.RUnlock()
	if state != StateFrozen {
		return CapsuleFateReceipt{}, fmt.Errorf("capsule freeze receipt requires frozen capsule")
	}
	finalDigest, err := digestCapsuleWorktree(ctx, caps)
	if err != nil {
		return CapsuleFateReceipt{}, err
	}
	receipt := CapsuleFateReceipt{AgentRunID: agentRunID, CapabilityHandleDigest: computerevent.DigestBytes([]byte(handle)), CapsuleID: caps.ID,
		Disposition: "frozen", SourceSubjectDigest: caps.SourceSnapshotDigest, FinalSubjectDigest: finalDigest, OccurredAt: time.Now().UTC().Format(time.RFC3339Nano)}
	unsigned, err := json.Marshal(receipt)
	if err != nil {
		return CapsuleFateReceipt{}, err
	}
	receipt.ReceiptRef = "capsule-fate:sha256:" + computerevent.DigestBytes(unsigned)
	canonical, err := json.Marshal(receipt)
	if err != nil {
		return CapsuleFateReceipt{}, err
	}
	if err := e.persistReceiptArtifact("fate", receipt.ReceiptRef, canonical); err != nil {
		return CapsuleFateReceipt{}, err
	}
	return receipt, nil
}

func (e *Executor) OpenCapsuleFateReceipt(ref string) (CapsuleFateReceipt, error) {
	raw, err := os.ReadFile(filepath.Join(e.artifactRoot(), "receipts", "fate", receiptArtifactName(ref)))
	if err != nil {
		return CapsuleFateReceipt{}, fmt.Errorf("capsule fate receipt unavailable")
	}
	var receipt CapsuleFateReceipt
	if err := json.Unmarshal(raw, &receipt); err != nil || receipt.ReceiptRef != ref {
		return CapsuleFateReceipt{}, fmt.Errorf("capsule fate receipt is invalid")
	}
	unsigned := receipt
	unsigned.ReceiptRef = ""
	canonical, err := json.Marshal(unsigned)
	if err != nil || "capsule-fate:sha256:"+computerevent.DigestBytes(canonical) != ref {
		return CapsuleFateReceipt{}, fmt.Errorf("capsule fate receipt digest mismatch")
	}
	return receipt, nil
}

func (e *Executor) OpenExecutionReceipt(ref string) (ExecutionReceipt, error) {
	ref = strings.TrimSpace(ref)
	if strings.HasPrefix(ref, "rlm:") {
		return ExecutionReceipt{}, fmt.Errorf("receipt reference %q is an internal intent token, not an execution receipt (expected capsule-go-eval:sha256:* or capsule-exec:sha256:*)", ref)
	}
	if !strings.HasPrefix(ref, "capsule-exec:sha256:") && !strings.HasPrefix(ref, "capsule-go-eval:sha256:") {
		return ExecutionReceipt{}, fmt.Errorf("executor receipt %q is invalid: unsupported prefix (expected capsule-go-eval:sha256:* or capsule-exec:sha256:*)", ref)
	}
	e.mu.RLock()
	stored, ok := e.executionReceipts[ref]
	e.mu.RUnlock()
	if ok {
		return stored, nil
	}
	raw, err := os.ReadFile(filepath.Join(e.artifactRoot(), "receipts", "execution", receiptArtifactName(ref)))
	if err != nil {
		e.mu.RLock()
		issued := make([]string, 0, len(e.executionReceipts))
		for issuedRef := range e.executionReceipts {
			issued = append(issued, issuedRef)
		}
		e.mu.RUnlock()
		return ExecutionReceipt{}, unknownReceiptError(ref, issued)
	}
	var receipt ExecutionReceipt
	if err := json.Unmarshal(raw, &receipt); err != nil || receipt.ReceiptRef != ref {
		return ExecutionReceipt{}, fmt.Errorf("executor receipt is invalid")
	}
	unsigned := receipt
	unsigned.ReceiptRef = ""
	canonical, err := computerevent.CanonicalJSON(unsigned)
	if err != nil {
		return ExecutionReceipt{}, fmt.Errorf("executor receipt digest mismatch")
	}
	// Validate using the receipt's OWN prefix (capsule-exec, capsule-go-eval, or
	// capsule-fate), not a hard-coded one. A Go-eval receipt stored as
	// capsule-go-eval:sha256: must re-verify after executor restart, or auditable
	// evidence is not restart-durable.
	if !strings.HasPrefix(ref, "capsule-exec:sha256:") && !strings.HasPrefix(ref, "capsule-go-eval:sha256:") {
		return ExecutionReceipt{}, fmt.Errorf("executor receipt digest mismatch")
	}
	prefix := "capsule-exec:sha256:"
	if strings.HasPrefix(ref, "capsule-go-eval:sha256:") {
		prefix = "capsule-go-eval:sha256:"
	}
	if prefix+computerevent.DigestBytes(canonical) != ref {
		return ExecutionReceipt{}, fmt.Errorf("executor receipt digest mismatch")
	}
	return receipt, nil
}

func (e *Executor) OpenGrantedExecutionReceipt(ref string) (GrantedExecutionReceipt, error) {
	e.mu.RLock()
	stored, ok := e.grantedReceipts[ref]
	e.mu.RUnlock()
	if ok {
		return stored, nil
	}
	raw, err := os.ReadFile(filepath.Join(e.artifactRoot(), "receipts", "granted", receiptArtifactName(ref)))
	if err != nil {
		return GrantedExecutionReceipt{}, fmt.Errorf("granted executor receipt unavailable")
	}
	var receipt GrantedExecutionReceipt
	if err := json.Unmarshal(raw, &receipt); err != nil || receipt.ReceiptRef != ref {
		return GrantedExecutionReceipt{}, fmt.Errorf("granted executor receipt is invalid")
	}
	unsigned := receipt
	unsigned.ReceiptRef = ""
	canonical, err := json.Marshal(unsigned)
	if err != nil || "capsule-granted-exec:sha256:"+computerevent.DigestBytes(canonical) != ref {
		return GrantedExecutionReceipt{}, fmt.Errorf("granted executor receipt digest mismatch")
	}
	return receipt, nil
}

// ResolveGrantedExecutionReceipts grants the cited receipts against the
// frozen final subject: the strict binding, where the chronologically latest
// receipt must observe the frozen tree. choir.Freeze and a completed fate use
// it.
func (e *Executor) ResolveGrantedExecutionReceipts(ctx context.Context, agentRunID, handle string, refs []string) ([]ExecutionReceipt, error) {
	return e.ResolveGrantedExecutionReceiptsFor(ctx, agentRunID, handle, refs, SubjectCertified)
}

// ResolveGrantedExecutionReceiptsFor is ResolveGrantedExecutionReceipts with
// an explicit binding. SubjectObserved grants receipts for a fate that
// claims nothing about the subject (failed, blocked): the granted receipt
// records the frozen digest and the latest receipt's worktree digest side by
// side and says so, and the two are not required to match.
func (e *Executor) ResolveGrantedExecutionReceiptsFor(ctx context.Context, agentRunID, handle string, refs []string, binding SubjectBinding) ([]ExecutionReceipt, error) {
	capability, caps, err := e.resolveOne(agentRunID, handle, "exec")
	if err != nil || !capability.AgentRole.MutatesCapsule() {
		return nil, fmt.Errorf("capsule execution evidence unavailable")
	}
	caps.mu.RLock()
	state := caps.State
	caps.mu.RUnlock()
	if state != StateFrozen {
		return nil, fmt.Errorf("capsule execution evidence requires frozen capsule")
	}
	var worktreeDigest string
	err = e.traceStep(caps.ID, "capsule.digest_worktree", func() (digestErr error) {
		worktreeDigest, digestErr = digestCapsuleWorktree(ctx, caps)
		return digestErr
	})
	if err != nil {
		return nil, err
	}
	handleDigest := computerevent.DigestBytes([]byte(handle))
	bound, err := bindGrantedReceipts(e.OpenExecutionReceipt, refs, binding, agentRunID, handleDigest, caps.ID, caps.SourceSnapshotDigest, worktreeDigest)
	if err != nil {
		return nil, err
	}
	receipts := make([]ExecutionReceipt, 0, len(bound.Receipts))
	for _, receipt := range bound.Receipts {
		ref := receipt.ReceiptRef
		granted := GrantedExecutionReceipt{Execution: receipt, AgentRunID: agentRunID, CapabilityHandleDigest: handleDigest,
			CapsuleID: caps.ID, Frozen: true, SourceSubjectDigest: caps.SourceSnapshotDigest, FinalSubjectDigest: worktreeDigest}
		if binding == SubjectObserved {
			granted.SubjectBinding, granted.LatestReceiptWorktreeDigest = string(SubjectObserved), bound.LatestWorktreeDigest
		}
		canonicalWithoutRef, canonicalErr := json.Marshal(granted)
		if canonicalErr != nil {
			return nil, canonicalErr
		}
		granted.ReceiptRef = "capsule-granted-exec:sha256:" + computerevent.DigestBytes(canonicalWithoutRef)
		canonical, canonicalErr := json.Marshal(granted)
		if canonicalErr != nil {
			return nil, canonicalErr
		}
		if persistErr := e.persistReceiptArtifact("granted", granted.ReceiptRef, canonical); persistErr != nil {
			return nil, persistErr
		}
		receipt.GrantedReceiptRef = granted.ReceiptRef
		e.mu.Lock()
		if e.grantedReceipts == nil {
			e.grantedReceipts = map[string]GrantedExecutionReceipt{}
		}
		if e.executionReceipts == nil {
			e.executionReceipts = map[string]ExecutionReceipt{}
		}
		e.grantedReceipts[granted.ReceiptRef] = granted
		e.executionReceipts[ref] = receipt
		e.mu.Unlock()
		receipts = append(receipts, receipt)
	}
	return receipts, nil
}

// PreflightGrantedExecutionReceipts checks the cited receipts against the
// capsule's live worktree with the binder and binding the post-freeze
// resolver applies, before the terminal saga writes its durable freeze
// intent (R1, docs/problems/engineering-completion-path-cluster-2026-10-20.md):
// a refusal after that intent left the assignment frozen and every later
// fate refused. It does not freeze, and it mints and persists nothing, so a
// refusal leaves the capsule and the assignment as they were. The
// post-freeze resolver stays authoritative: a process still alive in the
// capsule can change the tree before the quiesce.
func (e *Executor) PreflightGrantedExecutionReceipts(ctx context.Context, agentRunID, handle string, refs []string, binding SubjectBinding) error {
	capability, caps, err := e.resolveOne(agentRunID, handle, "exec")
	if err != nil || !capability.AgentRole.MutatesCapsule() {
		return fmt.Errorf("capsule execution evidence unavailable")
	}
	caps.mu.RLock()
	state := caps.State
	caps.mu.RUnlock()
	if state != StateActive && state != StateFrozen {
		return fmt.Errorf("capsule execution evidence unavailable in state %s", state)
	}
	var worktreeDigest string
	err = e.traceStep(caps.ID, "capsule.digest_worktree_preflight", func() (digestErr error) {
		worktreeDigest, digestErr = digestCapsuleWorktree(ctx, caps)
		return digestErr
	})
	if err != nil {
		return err
	}
	_, err = bindGrantedReceipts(e.OpenExecutionReceipt, refs, binding, agentRunID, computerevent.DigestBytes([]byte(handle)), caps.ID, caps.SourceSnapshotDigest, worktreeDigest)
	return err
}

func (e *Executor) ResolveExecutionReceipts(refs []string) ([]ExecutionReceipt, error) {
	receipts := make([]ExecutionReceipt, 0, len(refs))
	for _, ref := range refs {
		receipt, err := e.OpenExecutionReceipt(ref)
		if err != nil {
			return nil, err
		}
		receipts = append(receipts, receipt)
	}
	return receipts, nil
}

func (e *Executor) ReadFile(ctx context.Context, agentRunID, handle, path string) ([]byte, error) {
	capability, caps, err := e.resolveOne(agentRunID, handle, "read_file")
	if err != nil {
		return nil, err
	}
	if err := caps.acquireOp(); err != nil {
		return nil, err
	}
	defer caps.releaseOp()
	return caps.broker.ReadFile(ctx, capability, path)
}

func (e *Executor) WriteFile(ctx context.Context, agentRunID, handle, path string, content []byte, mode uint32) error {
	capability, caps, err := e.resolveOne(agentRunID, handle, "write_file")
	if err != nil {
		return err
	}
	if err := caps.acquireOp(); err != nil {
		return err
	}
	defer caps.releaseOp()
	return caps.broker.WriteFile(ctx, capability, path, content, mode)
}

func (e *Executor) ListDir(ctx context.Context, agentRunID, handle, path string) ([]string, error) {
	capability, caps, err := e.resolveOne(agentRunID, handle, "list_dir")
	if err != nil {
		return nil, err
	}
	if err := caps.acquireOp(); err != nil {
		return nil, err
	}
	defer caps.releaseOp()
	return caps.broker.ListDir(ctx, capability, path)
}

func (e *Executor) resolveOne(agentRunID, handle, verb string) (*Capability, *Capsule, error) {
	capability, err := e.ResolveCapability(agentRunID, handle)
	if err != nil || !capability.AgentRole.HasVerb(verb) || capability.TargetCapsule == "*" {
		return nil, nil, fmt.Errorf("capsule operation refused")
	}
	e.mu.RLock()
	caps := e.capsules[capability.TargetCapsule]
	e.mu.RUnlock()
	if caps == nil {
		return nil, nil, fmt.Errorf("capsule operation refused")
	}
	return capability, caps, nil
}

func (e *Executor) GrantEngineering(managementRunID, controlHandle, engineeringRunID string, ttl time.Duration) (string, error) {
	capsuleID, err := e.resolveControl(managementRunID, controlHandle)
	if err != nil {
		return "", err
	}
	capability, err := e.MintCapability(engineeringRunID, PerformerRole(), capsuleID, ttl)
	if err != nil {
		return "", err
	}
	return capability.Handle, nil
}

func (e *Executor) ExtractOwned(agentRunID, handle string) ([]FileChange, error) {
	capsuleID, err := e.resolveControl(agentRunID, handle)
	if err != nil {
		return nil, err
	}
	return e.ExtractDiff(capsuleID)
}

// ExtractGranted closes the capsule's execution boundary before observing its
// diff. A frozen capsule may be retried after a later freeze step fails.
func (e *Executor) ExtractGranted(ctx context.Context, agentRunID, handle string) ([]FileChange, error) {
	capability, err := e.ResolveCapability(agentRunID, handle)
	if err != nil || !capability.AgentRole.MutatesCapsule() {
		return nil, fmt.Errorf("capsule granted diff unavailable")
	}
	e.mu.RLock()
	caps := e.capsules[capability.TargetCapsule]
	e.mu.RUnlock()
	if caps == nil {
		return nil, fmt.Errorf("capsule granted diff unavailable")
	}
	if caps.paused.Load() || caps.pauseBlock.Load() {
		return nil, ErrCapsulePaused
	}
	caps.mu.RLock()
	state := caps.State
	caps.mu.RUnlock()
	switch state {
	case StateActive:
		if err := e.traceStep(caps.ID, "capsule.quiesce", func() error { return caps.Quiesce(ctx) }); err != nil {
			return nil, fmt.Errorf("freeze capsule before extracting diff: %w", err)
		}
	case StateFrozen:
		// A failed freeze operation may retry against the same immutable tree.
	default:
		return nil, fmt.Errorf("capsule granted diff unavailable in state %s", state)
	}
	var changes []FileChange
	err = e.traceStep(caps.ID, "capsule.diff", func() (diffErr error) { changes, diffErr = caps.Diff(ctx); return diffErr })
	if err != nil && state == StateActive {
		// Quiesce succeeded but the diff failed: leave the capsule usable —
		// a frozen-but-never-thawed capsule strands every later cell.
		if thawErr := caps.Thaw(ctx); thawErr != nil {
			return nil, errors.Join(err, fmt.Errorf("thaw after failed diff: %w", thawErr))
		}
	}
	return changes, err
}
func (e *Executor) ThawGranted(ctx context.Context, agentRunID, handle string) error {
	capability, err := e.ResolveCapability(agentRunID, handle)
	if err != nil || !capability.AgentRole.MutatesCapsule() {
		return fmt.Errorf("capsule granted thaw unavailable")
	}
	e.mu.RLock()
	caps := e.capsules[capability.TargetCapsule]
	e.mu.RUnlock()
	if caps == nil {
		return fmt.Errorf("capsule granted thaw unavailable")
	}
	if caps.paused.Load() || caps.pauseBlock.Load() {
		return ErrCapsulePaused
	}
	caps.mu.RLock()
	state := caps.State
	caps.mu.RUnlock()
	if state != StateFrozen {
		return nil // already active (or destroyed — nothing to thaw)
	}
	return caps.Thaw(ctx)
}

// InspectGrantedWorktree reads the capsule's live tree without quiescing
// it: the /workspace/platform digest the receipts and the frozen subject use,
// and the diff. It changes no state, so a capsule the terminal saga froze
// stays frozen and an active one stays active. A second Freeze on a frozen
// operation compares it with the candidate (R9-1,
// docs/problems/freeze-replays-a-changed-tree-2026-10-26.md); Freeze has
// already refused while a job runs, so nothing the executor started is
// writing the tree.
func (e *Executor) InspectGrantedWorktree(ctx context.Context, agentRunID, handle string) (GrantedWorktree, error) {
	capability, caps, err := e.resolveOne(agentRunID, handle, "exec")
	if err != nil || !capability.AgentRole.MutatesCapsule() {
		return GrantedWorktree{}, fmt.Errorf("capsule granted worktree unavailable")
	}
	if caps.paused.Load() || caps.pauseBlock.Load() {
		return GrantedWorktree{}, ErrCapsulePaused
	}
	caps.mu.RLock()
	state := caps.State
	caps.mu.RUnlock()
	if state != StateActive && state != StateFrozen {
		return GrantedWorktree{}, fmt.Errorf("capsule granted worktree unavailable in state %s", state)
	}
	var out GrantedWorktree
	err = e.traceStep(caps.ID, "capsule.digest_worktree_inspect", func() (digestErr error) {
		out.Digest, digestErr = digestCapsuleWorktree(ctx, caps)
		return digestErr
	})
	if err != nil {
		return GrantedWorktree{}, err
	}
	err = e.traceStep(caps.ID, "capsule.diff_inspect", func() (diffErr error) { out.Changes, diffErr = caps.Diff(ctx); return diffErr })
	if err != nil {
		return GrantedWorktree{}, err
	}
	// The release tree is outside the digest above; the bundle's
	// RuntimeFiles carry its content, so a same-path rebuild shows here.
	err = e.traceStep(caps.ID, "capsule.release_inspect", func() (releaseErr error) {
		out.ReleaseFiles, releaseErr = liveReleaseFiles(ctx, caps, out.Changes)
		return releaseErr
	})
	if err != nil {
		return GrantedWorktree{}, err
	}
	return out, nil
}

// releaseFileMode is the mode a frozen release file carries: read and execute
// bits only, never none.
func releaseFileMode(info os.FileInfo) uint32 {
	mode := uint32(info.Mode().Perm() & 0o555)
	if mode == 0 {
		mode = 0o444
	}
	return mode
}

// liveReleaseFiles hashes the regular files the capsule has changed under the
// release tree as StageGrantedRelease records them (path relative to the
// release root, sha256 of the content, releaseFileMode), sorted by path, so a
// second Freeze can compare them with the bundle's RuntimeFiles. It stages
// nothing and applies no release policy: a file StageGrantedRelease would
// refuse is still reported, and a deleted file is simply absent.
func liveReleaseFiles(ctx context.Context, caps *Capsule, changes []FileChange) ([]FrozenReleaseFile, error) {
	rootFD, err := unix.Open(caps.MergedDir, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("capsule release root is unavailable: %w", err)
	}
	defer unix.Close(rootFD)
	var files []FrozenReleaseFile
	for _, change := range changes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(change.Path, ReleaseTreePrefix) || change.Kind == ChangeDeleted {
			continue
		}
		clean := filepath.Clean(filepath.FromSlash(strings.TrimPrefix(change.Path, ReleaseTreePrefix)))
		if clean == "." || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
			return nil, fmt.Errorf("capsule release contains unsafe path %q", change.Path)
		}
		input, err := openBeneath(rootFD, filepath.FromSlash(strings.TrimPrefix(change.Path, "/")))
		if err != nil {
			return nil, fmt.Errorf("capsule release file %q is unavailable: %w", change.Path, err)
		}
		info, err := input.Stat()
		if err != nil {
			_ = input.Close()
			return nil, fmt.Errorf("capsule release file %q is unavailable", change.Path)
		}
		if info.IsDir() {
			_ = input.Close()
			continue
		}
		if !info.Mode().IsRegular() {
			_ = input.Close()
			return nil, fmt.Errorf("capsule release file %q is not regular", change.Path)
		}
		hash := sha256.New()
		_, copyErr := io.Copy(hash, &contextReader{ctx: ctx, reader: input})
		if err := errors.Join(copyErr, input.Close()); err != nil {
			return nil, fmt.Errorf("capsule release file %q is unreadable: %w", change.Path, err)
		}
		files = append(files, FrozenReleaseFile{Path: filepath.ToSlash(clean), SHA256: hex.EncodeToString(hash.Sum(nil)), Mode: releaseFileMode(info)})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func (e *Executor) ResolveGrantedCapsuleID(agentRunID, handle string) (string, error) {
	capability, err := e.ResolveCapability(agentRunID, handle)
	if err != nil || !capability.AgentRole.MutatesCapsule() {
		return "", fmt.Errorf("capsule granted identity unavailable")
	}
	return capability.TargetCapsule, nil
}
func (e *Executor) ResolveGrantedWorktreeDigest(ctx context.Context, agentRunID, handle string) (string, error) {
	capability, err := e.ResolveCapability(agentRunID, handle)
	if err != nil || !capability.AgentRole.MutatesCapsule() {
		return "", fmt.Errorf("capsule granted worktree unavailable")
	}
	e.mu.RLock()
	capsule := e.capsules[capability.TargetCapsule]
	e.mu.RUnlock()
	if capsule == nil {
		return "", fmt.Errorf("capsule granted worktree unavailable")
	}
	capsule.mu.RLock()
	state := capsule.State
	capsule.mu.RUnlock()
	if state != StateFrozen {
		return "", fmt.Errorf("capsule granted worktree requires frozen capsule")
	}
	var digest string
	err = e.traceStep(capsule.ID, "capsule.digest_worktree", func() (digestErr error) { digest, digestErr = digestCapsuleWorktree(ctx, capsule); return digestErr })
	if err != nil {
		return "", err
	}
	return "sha256:" + strings.TrimPrefix(digest, "sha256:"), nil
}

// PersistGrantedCandidate exports the frozen complete subject tree into the
// executor's content-addressed subject store. The opaque artifact ref is
// durable and can later be supplied to PreflightSourceSnapshot for exact
// verification; it never exposes a host path.
func (e *Executor) PersistGrantedCandidate(ctx context.Context, agentRunID, handle string) (SourcePreflight, error) {
	capability, err := e.ResolveCapability(agentRunID, handle)
	if err != nil || !capability.AgentRole.MutatesCapsule() {
		return SourcePreflight{}, fmt.Errorf("capsule candidate authority unavailable")
	}
	e.mu.RLock()
	caps := e.capsules[capability.TargetCapsule]
	e.mu.RUnlock()
	if caps == nil {
		return SourcePreflight{}, fmt.Errorf("capsule candidate authority unavailable")
	}
	caps.mu.RLock()
	state := caps.State
	caps.mu.RUnlock()
	if state != StateFrozen {
		return SourcePreflight{}, fmt.Errorf("capsule candidate requires frozen capsule")
	}
	if caps.Spec.ClaudeDelegate {
		// Claude delegate (F6): no candidate carrying the token persists.
		changes, err := caps.Diff(ctx)
		if err != nil {
			return SourcePreflight{}, err
		}
		if err := e.refuseClaudeTokenInChanges(ctx, caps, changes); err != nil {
			return SourcePreflight{}, err
		}
	}
	subjectRoot := filepath.Join(caps.MergedDir, "workspace", "platform")
	digest, err := digestCanonicalSubjectTree(ctx, subjectRoot)
	if err != nil {
		return SourcePreflight{}, err
	}
	if err := os.MkdirAll(filepath.Join(e.artifactRoot(), "subjects"), 0o700); err != nil {
		return SourcePreflight{}, err
	}
	// The staging dir must share the durable artifact filesystem so the final
	// os.Rename is atomic; tmpfs staging would cross mount points.
	temporary, err := os.MkdirTemp(e.artifactRoot(), ".candidate-")
	if err != nil {
		return SourcePreflight{}, err
	}
	defer removePrivateTree(temporary)
	target := filepath.Join(temporary, "workspace", "platform")
	if err := copyCanonicalSubjectTree(ctx, subjectRoot, target); err != nil {
		return SourcePreflight{}, err
	}
	copied, err := digestCanonicalSubjectTree(ctx, target)
	if err != nil || copied != digest {
		return SourcePreflight{}, fmt.Errorf("capsule candidate reconstruction digest mismatch")
	}
	if err := makeSubjectTreeReadOnly(target); err != nil {
		return SourcePreflight{}, err
	}
	final := filepath.Join(e.artifactRoot(), "subjects", digest)
	if err := os.Rename(temporary, final); err != nil {
		existing, verifyErr := digestCanonicalSubjectTree(ctx, filepath.Join(final, "workspace", "platform"))
		if verifyErr != nil || existing != digest {
			return SourcePreflight{}, fmt.Errorf("persist content-addressed capsule candidate: %w", err)
		}
	}
	return SourcePreflight{SubjectDigest: digest, ArtifactRef: subjectArtifactPrefix + digest}, nil
}

func (e *Executor) ResolveGrantedSourceSnapshotDigest(agentRunID, handle string) (string, error) {
	capability, err := e.ResolveCapability(agentRunID, handle)
	if err != nil || !capability.AgentRole.MutatesCapsule() {
		return "", fmt.Errorf("capsule granted source snapshot unavailable")
	}
	e.mu.RLock()
	capsule := e.capsules[capability.TargetCapsule]
	e.mu.RUnlock()
	if capsule == nil || !computerevent.IsSHA256(capsule.SourceSnapshotDigest) {
		return "", fmt.Errorf("capsule granted source snapshot unavailable")
	}
	return capsule.SourceSnapshotDigest, nil
}

func (e *Executor) ResolveGrantedFreezeBindings(agentRunID, handle string) (string, string, error) {
	capability, err := e.ResolveCapability(agentRunID, handle)
	if err != nil || !capability.AgentRole.MutatesCapsule() {
		return "", "", fmt.Errorf("capsule freeze bindings unavailable")
	}
	e.mu.RLock()
	capsule := e.capsules[capability.TargetCapsule]
	e.mu.RUnlock()
	if capsule == nil {
		return "", "", fmt.Errorf("capsule freeze bindings unavailable")
	}
	capabilityBytes, err := computerevent.CanonicalJSON(capability)
	if err != nil {
		return "", "", err
	}
	resourceBytes, err := computerevent.CanonicalJSON(capsule.Spec)
	if err != nil {
		return "", "", err
	}
	return computerevent.DigestBytes(capabilityBytes), "resource:sha256:" + computerevent.DigestBytes(resourceBytes), nil
}

func (e *Executor) StageGrantedRelease(ctx context.Context, agentRunID, handle, incomingRoot string) (*StagedRelease, error) {
	capability, err := e.ResolveCapability(agentRunID, handle)
	if err != nil || !capability.AgentRole.MutatesCapsule() {
		return nil, fmt.Errorf("capsule release staging unavailable")
	}
	e.mu.RLock()
	caps := e.capsules[capability.TargetCapsule]
	e.mu.RUnlock()
	if caps == nil {
		return nil, fmt.Errorf("capsule release staging unavailable")
	}
	caps.mu.RLock()
	state := caps.State
	caps.mu.RUnlock()
	if state != StateFrozen {
		return nil, fmt.Errorf("capsule release staging requires frozen capsule")
	}
	incomingRoot = filepath.Clean(incomingRoot)
	if !filepath.IsAbs(incomingRoot) {
		return nil, fmt.Errorf("capsule release incoming root must be absolute")
	}
	if err := os.MkdirAll(incomingRoot, 0o700); err != nil {
		return nil, err
	}
	if info, err := os.Stat(incomingRoot); err != nil || info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("capsule release incoming root must be private")
	}
	changes, err := caps.Diff(ctx)
	if err != nil {
		return nil, err
	}
	if caps.Spec.ClaudeDelegate {
		if err := e.refuseClaudeTokenInChanges(ctx, caps, changes); err != nil {
			return nil, err
		}
	}
	const releasePrefix = ReleaseTreePrefix
	temporary, err := os.MkdirTemp(incomingRoot, ".freeze-")
	if err != nil {
		return nil, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(temporary)
		}
	}()
	rootFD, err := unix.Open(caps.MergedDir, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("capsule release root is unavailable: %w", err)
	}
	defer unix.Close(rootFD)
	var files []FrozenReleaseFile
	var total int64
	for _, change := range changes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(change.Path, releasePrefix) {
			continue
		}
		relative := strings.TrimPrefix(change.Path, releasePrefix)
		clean := filepath.Clean(filepath.FromSlash(relative))
		if change.Kind == ChangeDeleted {
			// A release is a set of files to publish; it has no way to say a
			// file is absent.
			return nil, fmt.Errorf("capsule release deletes %q; a release can only add or replace files", change.Path)
		}
		if clean == "." || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
			return nil, fmt.Errorf("capsule release contains unsafe path %q", change.Path)
		}
		if releasePathReserved(clean) {
			return nil, fmt.Errorf("capsule release path %q is reserved: evidence/ is where Freeze stages screens", change.Path)
		}
		sourcePath := filepath.FromSlash(strings.TrimPrefix(change.Path, "/"))
		input, err := openBeneath(rootFD, sourcePath)
		if err != nil {
			return nil, fmt.Errorf("capsule release file %q is unavailable: %w", change.Path, err)
		}
		info, err := input.Stat()
		if err != nil {
			_ = input.Close()
			return nil, fmt.Errorf("capsule release file %q is unavailable", change.Path)
		}
		if info.IsDir() {
			_ = input.Close()
			continue
		}
		if !info.Mode().IsRegular() {
			_ = input.Close()
			return nil, fmt.Errorf("capsule release file %q is not regular", change.Path)
		}
		total += info.Size()
		if total > caps.MemoryMax {
			_ = input.Close()
			return nil, fmt.Errorf("capsule release exceeds resource budget")
		}
		target := filepath.Join(temporary, clean)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			_ = input.Close()
			return nil, err
		}
		if secretBearingPath(clean) {
			_ = input.Close()
			return nil, fmt.Errorf("capsule release refuses secret-bearing path %q", change.Path)
		}
		// Content peek: text payloads scan with the full redaction-grade
		// pattern set; binary payloads (NUL byte in the initial chunk, the
		// standard content heuristic) scan with the structural subset that
		// survives linker string blobs and symbol names. A redaction
		// detector reused as a refusal predicate rejected genuine compiled
		// artifacts; the refusal contract only admits patterns that cannot
		// match benign compiled content.
		var initial [8192]byte
		n, readErr := input.Read(initial[:])
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			_ = input.Close()
			return nil, fmt.Errorf("capsule release secret scan failed for %q: %w", change.Path, readErr)
		}
		binary := bytes.IndexByte(initial[:n], 0) >= 0
		if _, err := input.Seek(0, io.SeekStart); err != nil {
			_ = input.Close()
			return nil, err
		}
		if binary {
			// Binary payloads have no meaningful line structure and can
			// contain NUL-free regions far larger than any scanner token
			// budget (embedded data in a genuine autoputer build exceeds
			// 1MiB). Scan fixed-size chunks, carrying the tail of the
			// previous chunk so a secret straddling a boundary is still
			// detected; every binary-set pattern fits inside the carry.
			chunk := make([]byte, 64<<10)
			var carry []byte
			for {
				nr, chunkErr := input.Read(chunk)
				window := make([]byte, 0, len(carry)+nr)
				window = append(window, carry...)
				window = append(window, chunk[:nr]...)
				if findings := computerevent.DetectBinarySecrets(window); len(findings) != 0 {
					_ = input.Close()
					return nil, fmt.Errorf("capsule release refuses secret content in %q", change.Path)
				}
				if chunkErr != nil {
					if errors.Is(chunkErr, io.EOF) {
						break
					}
					_ = input.Close()
					return nil, fmt.Errorf("capsule release secret scan failed for %q: %w", change.Path, chunkErr)
				}
				if nr > 512 {
					carry = append([]byte(nil), chunk[nr-512:nr]...)
				} else {
					carry = append([]byte(nil), chunk[:nr]...)
				}
			}
		} else {
			found, scanErr := textHasRefusalSecret(&contextReader{ctx: ctx, reader: input})
			if scanErr != nil {
				_ = input.Close()
				return nil, fmt.Errorf("capsule release secret scan failed for %q: %w", change.Path, scanErr)
			}
			if found {
				_ = input.Close()
				return nil, fmt.Errorf("capsule release refuses secret content in %q", change.Path)
			}
		}
		if _, err := input.Seek(0, io.SeekStart); err != nil {
			_ = input.Close()
			return nil, err
		}
		output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			_ = input.Close()
			return nil, err
		}
		hash := sha256.New()
		_, copyErr := io.Copy(io.MultiWriter(output, hash), &contextReader{ctx: ctx, reader: input})
		closeErr := errors.Join(input.Close(), output.Sync(), output.Close())
		if copyErr != nil || closeErr != nil {
			return nil, errors.Join(copyErr, closeErr)
		}
		mode := releaseFileMode(info)
		if err := os.Chmod(target, os.FileMode(mode)); err != nil {
			return nil, err
		}
		files = append(files, FrozenReleaseFile{Path: filepath.ToSlash(clean), SHA256: hex.EncodeToString(hash.Sum(nil)), Mode: mode})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	// S2-f: source changes (workspace/platform, classified LedgerSource) are
	// source-carried. Emit a unified diff the host builder can apply to the
	// same checkout and rebuild into a layered release - the bundle records
	// the patch + base commit as provenance. The patch is emitted before the
	// release checks below because the source-only decision needs it in hand
	// (docs/design/source-only-freeze-and-candidate-shots-2026-11-06.md 3.1).
	patch, patchSHA, baseCommit, layer, err := e.emitSourcePatchLayer(caps, changes, temporary)
	if err != nil {
		return nil, err
	}
	// Source-only freeze: a capsule that staged no release tree and made a
	// source patch ships the source. The host builds it; the capsule cannot
	// (one CPU, ~1 GiB, a ~14 minute link). With neither files nor a patch
	// the refusal stands; a capsule that still stages a release tree keeps
	// every check below (the tree is a test artifact, never installed).
	sourceOnly := len(files) == 0 && patchSHA != ""
	if !sourceOnly && (len(files) == 0 || files[0].Path == "") {
		return nil, fmt.Errorf("capsule release contains no frozen runtime artifacts")
	}
	var binary *ReleaseBinaryProvenance
	if sourceOnly {
		binary = &ReleaseBinaryProvenance{Origin: ReleaseBinaryHostBuild}
		files = nil
	} else {
		hasAutoputer, hasFrontend, stagedAutoputer := false, false, false
		for _, file := range files {
			if file.Path == ReleaseBinaryPath {
				stagedAutoputer = true
				if file.Mode&0o111 != 0 {
					hasAutoputer = true
					binary = &ReleaseBinaryProvenance{Origin: ReleaseBinaryCapsuleBuilt, SHA256: file.SHA256}
				}
			}
			if file.Path == "frontend/index.html" || strings.HasPrefix(file.Path, "frontend/") {
				hasFrontend = true
			}
		}
		if !hasAutoputer && stagedAutoputer {
			return nil, fmt.Errorf("capsule release must contain executable bin/autoputer")
		}
		if !hasFrontend {
			return nil, fmt.Errorf("capsule freeze: computer-surface frontend artifacts are underivable")
		}
		if !hasAutoputer {
			// Option A (docs/archive/problems/selfdev-drill-capsule-cannot-build-autoputer-2026-10-14.md):
			// a change with no binary input ships this computer's running
			// binary, hashed and bound to the commit the capsule source is
			// pinned to, instead of a capsule build.
			running, runningErr := e.currentRunningBinary()
			if runningErr != nil {
				running = RunningBinary{}
			}
			reuseProof, err := PlanReleaseBinaryReuseWith(ctx, changes, caps.Spec.SourceArtifactRef, running, e.reuseDiffer())
			if err != nil {
				return nil, fmt.Errorf("capsule release must contain executable bin/autoputer: %w", errors.Join(err, runningErr))
			}
			reused, size, err := StageRunningBinary(ctx, temporary, running)
			if err != nil {
				return nil, err
			}
			total += size
			if total > caps.MemoryMax {
				return nil, fmt.Errorf("capsule release exceeds resource budget")
			}
			files = append(files, reused)
			sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
			binary = &ReleaseBinaryProvenance{
				Origin: ReleaseBinaryReusedRunning, SHA256: reused.SHA256,
				RunningCommit:    strings.ToLower(strings.TrimSpace(running.Commit)),
				SourceBaseCommit: SourceArtifactCommit(caps.Spec.SourceArtifactRef),
				ReuseProof:       reuseProof,

				StoreSchemaVersion: FreezeStoreSchemaVersion(),
			}
		}
	}
	// The shot plan (a platform candidate only: the platform shoots the
	// host-built candidate; any other layer is shot in its capsule).
	plan, err := e.readShotPlan(rootFD, changes)
	if err != nil {
		return nil, err
	}
	if plan != nil && (patchSHA == "" || layer != "") {
		return nil, fmt.Errorf("capsule freeze: %s is for a platform source change; this candidate is %s", ShotPlanFile, describeCandidateLayer(patchSHA, layer))
	}
	// Screens: the engineer's own screenshots, beside release/.
	screenChanges := dropRestoredToBase(changes, caps.MergedDir, pinnedSourceLowerRoot(caps.MergedDir))
	lowerRoot := pinnedSourceLowerRoot(caps.MergedDir)
	baseHasDir := func(rel string) bool {
		_, isDir, err := readSourceBeneath(lowerRoot, platformSourcePrefix+"/"+rel)
		return err == nil && isDir
	}
	screens, err := e.stageScreens(ctx, rootFD, screenChanges, temporary, plan != nil, needsBeforeAfterPair(screenChanges, baseHasDir))
	if err != nil {
		return nil, err
	}
	// A change to the UI needs at least one screen (screens_required.go).
	if err := requireScreensOrPlan(screenChanges, screens, baseHasDir, plan); err != nil {
		return nil, err
	}
	video, err := e.stageVideo(ctx, rootFD, changes, temporary)
	if err != nil {
		return nil, err
	}
	cleanup = false
	return &StagedRelease{
		Screens:          screens,
		Video:            video,
		Files:            files,
		Binary:           binary,
		ShotPlan:         plan,
		SourcePatch:      patch,
		SourcePatchSHA:   patchSHA,
		SourceBaseCommit: baseCommit,
		TemporaryRoot:    temporary,
	}, nil
}

// emitSourcePatch writes <temporary>/source.patch as a unified diff of every
// workspace/platform change the capsule made, against the pinned source
// snapshot. Returns ("","","") when the capsule made no source changes. The
// base commit is recovered from the capsule's pinned source artifact ref
// (capsule-source-git:<commit>:sha256:<digest>) so the builder applies the
// patch to the commit the capsule actually worked on.
func (e *Executor) emitSourcePatch(caps *Capsule, changes []FileChange, temporary string) (patchPath, patchSHA, baseCommit string, err error) {
	patchPath, patchSHA, baseCommit, _, err = e.emitSourcePatchLayer(caps, changes, temporary)
	return
}

// emitSourcePatchLayer is emitSourcePatch that also names the patch's layer:
// "" for a platform-only change, the package name for a package-only one.
func (e *Executor) emitSourcePatchLayer(caps *Capsule, changes []FileChange, temporary string) (patchPath, patchSHA, baseCommit, layer string, err error) {
	files, err := collectSourcePatchFiles(caps.MergedDir, changes)
	if err != nil {
		return "", "", "", "", err
	}
	if len(files) == 0 {
		return "", "", "", "", nil
	}
	// Forced modularity M2: one operation, one layer. A change set that
	// touches a package and the platform (or two packages) is refused here,
	// with both lists named, so the engineer casts one operation per layer.
	layer, err = ClassifySourcePatchFiles(files)
	if err != nil {
		return "", "", "", "", err
	}
	// Recover the pinned base commit from the source artifact ref.
	if ref := caps.Spec.SourceArtifactRef; strings.HasPrefix(ref, "capsule-source-git:") {
		raw := strings.TrimPrefix(ref, "capsule-source-git:")
		if idx := strings.Index(raw, ":sha256:"); idx > 0 {
			baseCommit = raw[:idx]
		}
	}
	patch, err := renderSourcePatch(files)
	if err != nil {
		return "", "", "", "", err
	}
	if len(patch) == 0 {
		return "", "", "", "", nil
	}
	// The freeze claims the patch reconstructs the candidate; prove it
	// with the builder's applier before any verifier sees the bundle.
	if err := verifySourcePatch(context.Background(), patch, files); err != nil {
		return "", "", "", "", err
	}
	patchPath = filepath.Join(temporary, "source.patch")
	if err := os.WriteFile(patchPath, patch, 0o444); err != nil {
		return "", "", "", "", err
	}
	sum := sha256.Sum256(patch)
	return patchPath, hex.EncodeToString(sum[:]), baseCommit, layer, nil
}

// ResolveOwnedCapsuleID is a trusted-core bridge for semantic event binding.
// Callers must never expose the returned raw identity to agent arguments or
// results.
func (e *Executor) ResolveOwnedCapsuleID(agentRunID, handle string) (string, error) {
	return e.resolveControl(agentRunID, handle)
}

func (e *Executor) resolveControl(agentRunID, handle string) (string, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	capsuleID, ok := e.controlHandles[capKey{AgentRunID: agentRunID, Handle: handle}]
	if !ok || e.capsules[capsuleID] == nil {
		return "", fmt.Errorf("capsule control handle unavailable")
	}
	return capsuleID, nil
}

func validCapsuleResidueIdentity(capsuleID string) bool {
	return capsuleID != "" && strings.TrimSpace(capsuleID) == capsuleID && capsuleID != "." && capsuleID != ".." &&
		!strings.ContainsAny(capsuleID, `/\`) && filepath.Base(capsuleID) == capsuleID
}

func mountedAtPath(path string) (bool, error) {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false, fmt.Errorf("read mountinfo: %w", err)
	}
	want := filepath.Clean(path)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		mountPoint := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(fields[4])
		if filepath.Clean(mountPoint) == want {
			return true, nil
		}
	}
	return false, nil
}

func (e *Executor) capsuleResidueExists(capsuleID string) (bool, error) {
	if !validCapsuleResidueIdentity(capsuleID) {
		return false, fmt.Errorf("capsule residue identity is invalid")
	}
	if _, err := os.Lstat(filepath.Join(e.stateDir, capsuleID)); err == nil {
		return true, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	return capsuleCgroupResidueExists(capsuleID)
}

// CleanupOrphanedCapsule closes executor residue after a guest-core restart.
// It never trusts the reconstructed empty in-memory map: the exact cgroup is
// killed/deleted, the exact overlay is detached, and the private state tree is
// removed before absence can be receipted.
func (e *Executor) CleanupOrphanedCapsule(_ context.Context, capsuleID string) error {
	if !validCapsuleResidueIdentity(capsuleID) {
		return fmt.Errorf("orphan capsule cleanup identity is invalid")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, live := e.capsules[capsuleID]; live {
		return fmt.Errorf("orphan capsule cleanup cannot replace live executor destruction")
	}
	if err := cleanupOrphanedCapsuleCgroup(capsuleID); err != nil {
		return err
	}
	base := filepath.Join(e.stateDir, capsuleID)
	if _, err := os.Lstat(base); err == nil {
		root := filepath.Join(base, "root")
		mounted, mountErr := mountedAtPath(root)
		if mountErr != nil {
			return mountErr
		}
		if mounted {
			if err := unmountCapsuleRoot(root); err != nil {
				return err
			}
		}
		if err := removePrivateTree(base); err != nil {
			return fmt.Errorf("remove orphan capsule state: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	residue, err := e.capsuleResidueExists(capsuleID)
	if err != nil {
		return err
	}
	if residue {
		return fmt.Errorf("orphan capsule residue remained after cleanup")
	}
	return nil
}

// PersistRevocationReceipt durably acknowledges an already-requested exact
// assignment fate only after this executor has no capsule/process/overlay for
// the identity. capabilityDigest is the durable sha256 handle binding; the raw
// handle is neither required after revocation nor reintroduced.
func (e *Executor) PersistRevocationReceipt(agentRunID, capabilityDigest, capsuleID, intentRef string) (CapsuleRevocationReceipt, error) {
	agentRunID, capabilityDigest = strings.TrimSpace(agentRunID), strings.TrimSpace(capabilityDigest)
	intentRef = strings.TrimSpace(intentRef)
	encodedCapability := strings.TrimPrefix(capabilityDigest, "sha256:")
	if agentRunID == "" || !validCapsuleResidueIdentity(capsuleID) || intentRef == "" || !strings.HasPrefix(capabilityDigest, "sha256:") || len(encodedCapability) != sha256.Size*2 {
		return CapsuleRevocationReceipt{}, fmt.Errorf("capsule revocation receipt binding is invalid")
	}
	if _, err := hex.DecodeString(encodedCapability); err != nil {
		return CapsuleRevocationReceipt{}, fmt.Errorf("capsule revocation receipt binding is invalid")
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if _, exists := e.capsules[capsuleID]; exists {
		return CapsuleRevocationReceipt{}, fmt.Errorf("capsule revocation acknowledgement requires absent capsule")
	}
	residue, residueErr := e.capsuleResidueExists(capsuleID)
	if residueErr != nil {
		return CapsuleRevocationReceipt{}, fmt.Errorf("inspect capsule revocation residue: %w", residueErr)
	}
	if residue {
		return CapsuleRevocationReceipt{}, fmt.Errorf("capsule revocation acknowledgement requires absent process/cgroup/overlay/state residue")
	}
	receipt := CapsuleRevocationReceipt{AgentRunID: agentRunID, AssignmentCapabilityDigest: capabilityDigest,
		CapsuleID: capsuleID, IntentRef: intentRef, Disposition: "revoked", CapsuleAbsent: true, OccurredAt: time.Now().UTC().Format(time.RFC3339Nano)}
	unsigned, err := json.Marshal(receipt)
	if err != nil {
		return CapsuleRevocationReceipt{}, err
	}
	receipt.ReceiptRef = "capsule-revoke:sha256:" + computerevent.DigestBytes(unsigned)
	canonical, err := json.Marshal(receipt)
	if err != nil {
		return CapsuleRevocationReceipt{}, err
	}
	if err := e.persistReceiptArtifact("revocation", receipt.ReceiptRef, canonical); err != nil {
		return CapsuleRevocationReceipt{}, err
	}
	return receipt, nil
}

// HasCapsule is the trusted executor acknowledgement used by durable fate
// reconciliation. False means this executor owns no live or quarantined
// process/cgroup/overlay for the identity.
func (e *Executor) HasCapsule(id string) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	_, ok := e.capsules[id]
	return ok
}

func (e *Executor) InspectCapsuleRaw(id string) (*CapsuleDiagnostics, error) {
	e.mu.RLock()
	caps := e.capsules[id]
	e.mu.RUnlock()
	if caps == nil {
		return nil, fmt.Errorf("capsule %s not found", id)
	}
	return &CapsuleDiagnostics{ID: caps.ID, State: caps.State, PID: caps.PID, UpperDir: caps.UpperDir, MergedDir: caps.MergedDir, MemoryMax: caps.MemoryMax, Uptime: time.Since(caps.StartedAt)}, nil
}

func (e *Executor) ExtractDiff(id string) ([]FileChange, error) {
	e.mu.RLock()
	caps := e.capsules[id]
	e.mu.RUnlock()
	if caps == nil {
		return nil, fmt.Errorf("capsule %s not found", id)
	}
	return caps.Diff(context.Background())
}

func (e *Executor) ListCapsules() []CapsuleSummary {
	e.mu.RLock()
	defer e.mu.RUnlock()

	out := make([]CapsuleSummary, 0, len(e.capsules))
	for _, caps := range e.capsules {
		out = append(out, CapsuleSummary{ID: caps.ID, State: caps.State, PID: caps.PID, MemoryMax: caps.MemoryMax, Pinned: caps.Pinned, OwnerRunID: caps.OwnerRunID})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func validateSpawnSpec(spec SpawnSpec) error {
	if !validCapsuleResidueIdentity(spec.CapsuleID) || spec.OwnerRunID == "" {
		return fmt.Errorf("capsule spawn requires safe capsule and owner-run identities")
	}
	if spec.MemoryMax <= 0 || spec.CpuQuota <= 0 || spec.CpuPeriod <= 0 || spec.PidsMax <= 0 {
		return fmt.Errorf("capsule spawn requires positive memory, cpu, period, and pid limits")
	}
	return spec.SizeClass.Validate()
}

func installBrokerMount(ctx context.Context, source, root string) error {
	dir := filepath.Join(root, "run", "capsule")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("capsule create broker directory: %w", err)
	}
	target := filepath.Join(dir, "broker")
	file, err := os.OpenFile(target, os.O_CREATE|os.O_RDONLY, 0o500)
	if err != nil {
		return fmt.Errorf("capsule create broker mountpoint: %w", err)
	}
	_ = file.Close()
	if err := waitForCommandStart(ctx, capsuleBrokerStartTimeout, func() error {
		return unix.Mount(source, target, "", unix.MS_BIND, "")
	}); err != nil {
		return fmt.Errorf("capsule bind broker: %w", err)
	}
	if err := waitForCommandStart(ctx, capsuleBrokerStartTimeout, func() error {
		return unix.Mount("", target, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV, "")
	}); err != nil {
		return fmt.Errorf("capsule harden broker mount: %w", err)
	}
	return nil
}

func writeCapsuleIdentityEtc(upperDir string) error {
	etc := filepath.Join(upperDir, "etc")
	if err := os.MkdirAll(etc, 0o755); err != nil {
		return fmt.Errorf("capsule prepare etc: %w", err)
	}
	for name, content := range capsuleIdentityEtcFiles() {
		path := filepath.Join(etc, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return fmt.Errorf("capsule write %s: %w", name, err)
		}
	}
	return nil
}

func capsuleIdentityEtcFiles() map[string]string {
	return map[string]string{
		"passwd":        "root:x:0:0:Capsule:/root:/bin/sh\n",
		"group":         "root:x:0:\n",
		"hosts":         "127.0.0.1 localhost\n::1 localhost\n",
		"nsswitch.conf": "hosts: files\n",
	}
}

// prepareCapsuleRoot's names, and every mount target Spawn adds under the
// merged view, must also be in seededTopLevelNames and seededNestedNames
// (pause_linux.go): a resumed capsule's seeded upper is sanitized against
// symlinks at exactly those names before any of this runs.
func prepareCapsuleRoot(root, upperDir string) error {
	for _, path := range []string{"run", "tmp", "home", "root", "etc", "mnt", "var", "dev", "proc", "sys", "nix/store"} {
		if err := os.MkdirAll(filepath.Join(root, path), 0o755); err != nil {
			return fmt.Errorf("capsule prepare root: %w", err)
		}
	}
	for _, path := range []string{"run", "mnt", "proc", "sys"} {
		target := filepath.Join(root, path)
		mode := "mode=0755,size=64m"
		if path == "mnt" || path == "run" {
			mode = "mode=1777,size=256m"
		}
		if err := unix.Mount("tmpfs", target, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, mode); err != nil {
			return fmt.Errorf("capsule mask %s: %w", path, err)
		}
		if path == "mnt" || path == "run" {
			_ = os.Chmod(target, 0o1777)
		}
	}
	// /tmp is where builds and package managers put venvs, caches and
	// unpacked wheels, so it lives next to the overlay upper on the state
	// volume rather than in a RAM tmpfs that counts against the capsule's
	// memory limit. It is still a fresh per-capsule directory that masks the
	// guest's own /tmp, and it is removed with the capsule's state tree
	// (capsule-workload-cannot-run-a-shell-or-install-packages-2026-10-10).
	scratch := filepath.Join(filepath.Dir(upperDir), "tmp")
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		return fmt.Errorf("capsule scratch tmp: %w", err)
	}
	if err := os.Chmod(scratch, 0o1777); err != nil {
		return fmt.Errorf("capsule scratch tmp mode: %w", err)
	}
	tmpTarget := filepath.Join(root, "tmp")
	if err := unix.Mount(scratch, tmpTarget, "", unix.MS_BIND, ""); err != nil {
		return fmt.Errorf("capsule mask tmp: %w", err)
	}
	if err := unix.Mount("", tmpTarget, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_NOSUID|unix.MS_NODEV, ""); err != nil {
		return fmt.Errorf("capsule harden tmp: %w", err)
	}
	currentSystem := "/run/current-system"
	if _, err := os.Stat(currentSystem); err == nil {
		currentSystemTarget := filepath.Join(root, "run", "current-system")
		if err := os.MkdirAll(currentSystemTarget, 0o755); err == nil {
			if err := unix.Mount(currentSystem, currentSystemTarget, "", unix.MS_BIND|unix.MS_REC, ""); err == nil {
				_ = unix.Mount("", currentSystemTarget, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV, "")
			}
		}
	}
	storeTarget := filepath.Join(root, "nix", "store")
	if err := unix.Mount("/nix/store", storeTarget, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
		return fmt.Errorf("capsule bind immutable store: %w", err)
	}
	if err := unix.Mount("", storeTarget, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV, ""); err != nil {
		return fmt.Errorf("capsule harden immutable store: %w", err)
	}
	for _, device := range []string{"null", "zero", "random", "urandom"} {
		target := filepath.Join(root, "dev", device)
		file, err := os.OpenFile(target, os.O_CREATE|os.O_RDONLY, 0o666)
		if err != nil {
			return fmt.Errorf("capsule create device target: %w", err)
		}
		_ = file.Close()
		if err := unix.Mount(filepath.Join("/dev", device), target, "", unix.MS_BIND, ""); err != nil {
			return fmt.Errorf("capsule bind device %s: %w", device, err)
		}
	}
	return nil
}

// Test seams for the residue teardown: the mountinfo source and the unmount.
var (
	capsuleMountinfoRead = func() ([]byte, error) { return os.ReadFile("/proc/self/mountinfo") }
	capsuleUnmount       = func(path string, flags int) error { return unix.Unmount(path, flags) }
)

// selectCapsuleMounts returns the mount points in mountinfo that lie strictly
// under root, deepest first (a later mount at the same path first). Mountinfo
// records the kernel's resolved paths, so no sandbox-writable symlink can
// redirect a selection; a mount point outside root is never chosen.
func selectCapsuleMounts(mountinfo []byte, root string) []string {
	root = filepath.Clean(root)
	type entry struct {
		path  string
		depth int
		seq   int
	}
	var found []entry
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for i, line := range strings.Split(string(mountinfo), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		mp := filepath.Clean(unescape.Replace(fields[4]))
		if !strings.HasPrefix(mp, root+"/") {
			continue
		}
		found = append(found, entry{mp, strings.Count(mp, "/"), i})
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].depth != found[j].depth {
			return found[i].depth > found[j].depth
		}
		return found[i].seq > found[j].seq
	})
	out := make([]string, len(found))
	for i, f := range found {
		out[i] = f.path
	}
	return out
}

// pathUnderRootIsSymlinkFree reports whether every component of path below
// root is a real entry (Lstat, no symlink), so a name reached through the
// sandbox-writable tree cannot lead off the capsule root.
func pathUnderRootIsSymlinkFree(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return false
	}
	cur := root
	for _, part := range strings.Split(rel, "/") {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

// unmountCapsuleRoot detaches only the mount points mountinfo shows under the
// capsule's own root, deepest first, never through a symlink, and detaches the
// root itself last.
func unmountCapsuleRoot(root string) error {
	root = filepath.Clean(root)
	if data, err := capsuleMountinfoRead(); err == nil {
		bases := []string{root}
		if real, err := filepath.EvalSymlinks(root); err == nil && real != root {
			bases = append(bases, real)
		}
		for _, base := range bases {
			for _, mp := range selectCapsuleMounts(data, base) {
				if !pathUnderRootIsSymlinkFree(base, mp) {
					continue
				}
				_ = capsuleUnmount(mp, unix.MNT_DETACH|unix.UMOUNT_NOFOLLOW)
			}
		}
	}
	if err := capsuleUnmount(root, unix.MNT_DETACH|unix.UMOUNT_NOFOLLOW); err != nil && err != unix.EINVAL {
		return fmt.Errorf("capsule unmount root: %w", err)
	}
	return nil
}

func digestRegularFile(path string) ([sha256.Size]byte, error) {
	var zero [sha256.Size]byte
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0o022 != 0 {
		return zero, fmt.Errorf("capsule broker must be an existing non-group/world-writable regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return zero, err
	}
	return sha256.Sum256(data), nil
}

func removePrivateTree(root string) error {
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		// Walk reads a directory before calling back, so an unreadable one
		// (overlay work/work is mode 000) arrives with err set: open it up
		// anyway so RemoveAll can descend.
		if info == nil {
			return nil
		}
		// Directories only: unlinking needs the directory's mode, never the
		// file's. A file here may be a hardlink of a live owner file (the
		// computer-state layer), and a chmod would change the live file.
		if info.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	return os.RemoveAll(root)
}

func randomOpaque(prefix string) (string, error) {
	var value [32]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", fmt.Errorf("capsule random handle: %w", err)
	}
	return prefix + hex.EncodeToString(value[:]), nil
}

func cloneVerbSet(input VerbSet) VerbSet {
	out := make(VerbSet, len(input))
	for verb, allowed := range input {
		out[verb] = allowed
	}
	return out
}

// maxUnixSocketPath is the longest path bind and connect accept: sun_path
// is 108 bytes on Linux, including the terminating NUL.
const maxUnixSocketPath = 107

// unixSocketAddress returns an address for the socket at full that fits
// sun_path, and a func that releases it. Capsule state on the data disk puts
// the capsule's sockets about 145 bytes deep, so bind failed with EINVAL
// (docs/problems/capsule-socket-path-too-long-on-data-disk-2026-10-10.md).
// A path through an open descriptor of the socket's directory names the
// same file in a few dozen bytes.
func unixSocketAddress(full string) (string, func(), error) {
	if len(full) <= maxUnixSocketPath {
		return full, func() {}, nil
	}
	dir, err := os.Open(filepath.Dir(full))
	if err != nil {
		return "", nil, fmt.Errorf("open socket directory: %w", err)
	}
	short := fmt.Sprintf("/proc/self/fd/%d/%s", dir.Fd(), filepath.Base(full))
	if len(short) > maxUnixSocketPath {
		_ = dir.Close()
		return "", nil, fmt.Errorf("socket name %q is too long", filepath.Base(full))
	}
	return short, func() { _ = dir.Close() }, nil
}

// listenUnixAt listens on a Unix socket at full, however deep full is. The
// listener does not unlink on Close: it was bound through a descriptor path
// that may name another directory once the descriptor is reused. The socket
// file goes with the capsule root.
func listenUnixAt(full string) (*net.UnixListener, error) {
	addr, release, err := unixSocketAddress(full)
	if err != nil {
		return nil, err
	}
	defer release()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: addr, Net: "unix"})
	if err != nil {
		return nil, err
	}
	listener.SetUnlinkOnClose(false)
	return listener, nil
}
