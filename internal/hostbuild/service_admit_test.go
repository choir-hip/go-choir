package hostbuild

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/builder"
)

// Station SD1, section 5 of docs/design/self-development-on-a-site-2026-12-09.md:
// the admission seam inside Submit. The failure list, written before the code:
//
//  A1. the hook runs once per new, valid, buildable request: an idempotent
//      retry, an invalid request (the patch does not hash) and a request that
//      is refused at once (base_moved, a refused path) never reach it, so none
//      is counted;
//  A2. the job is persisted before the transaction commits; every refusal after
//      the hook (computer_busy, queue_full, owner_busy, site_busy,
//      site_slots_full) rolls it back and records no job; a failed commit
//      removes the job file and the patch and answers unavailable;
//  A3. the classification is on the job (lane, site, home) and its wire form;
//  A4. the in-memory bounds: one counted job per owner, one counted job per
//      site, site jobs of either lane at most MaxQueue-1; the mechanical lane
//      meets neither the owner nor the site bound;
//  A5. nextQueued takes a home-placed job before an older site-placed one;
//  A6. QueueDeadline starts when the job reaches the head, not at submit;
//  A7. OnTerminal runs for done, failed, not_admitted and a restart's closed
//      job, never under the service lock, and never for a refusal.

type fakeTx struct {
	commits, rollbacks *atomic.Int32
	commitErr          error
	onCommit           func()
}

func (t fakeTx) Commit() error {
	t.commits.Add(1)
	if t.onCommit != nil {
		t.onCommit()
	}
	return t.commitErr
}
func (t fakeTx) Rollback() { t.rollbacks.Add(1) }

type admitProbe struct {
	calls, commits, rollbacks atomic.Int32
	mu                        sync.Mutex
	byComputer                map[string]Classification
	err                       error
	commitErr                 error
	onCommit                  func()
}

func (p *admitProbe) hook(_ context.Context, req Request, _ string) (Classification, AdmitTx, error) {
	p.calls.Add(1)
	if p.err != nil {
		return Classification{}, nil, p.err
	}
	p.mu.Lock()
	c, ok := p.byComputer[req.ComputerID]
	p.mu.Unlock()
	if !ok {
		c = Classification{Lane: LaneCounted, OwnerID: "owner-" + req.ComputerID, HomePlaced: true}
	}
	return c, fakeTx{commits: &p.commits, rollbacks: &p.rollbacks, commitErr: p.commitErr, onCommit: p.onCommit}, nil
}

func (p *admitProbe) classify(computer string, c Classification) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.byComputer == nil {
		p.byComputer = map[string]Classification{}
	}
	p.byComputer[computer] = c
}

func (h *harness) blockedBuilds() (release func()) {
	gate := make(chan struct{})
	h.build = func(ctx context.Context, req builder.Request) (*builder.ClosureResult, error) {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return fakeBuild(req)
	}
	var once sync.Once
	return func() { once.Do(func() { close(gate) }) }
}

func TestAdmitRunsOncePerNewBuildableRequest(t *testing.T) {
	h := newHarness(t)
	probe := &admitProbe{}
	h.cfg.Admit = probe.hook
	h.cfg.QueueTimeout = 5 * time.Second
	release := h.blockedBuilds()
	defer release()
	svc := h.service()

	first, err := svc.Submit(context.Background(), h.request("computer-a", goPatch))
	if err != nil || probe.calls.Load() != 1 || probe.commits.Load() != 1 || probe.rollbacks.Load() != 0 {
		t.Fatalf("first: %v calls=%d commits=%d rollbacks=%d", err, probe.calls.Load(), probe.commits.Load(), probe.rollbacks.Load())
	}
	// An idempotent retry returns the job and is not counted again.
	again, err := svc.Submit(context.Background(), h.request("computer-a", goPatch))
	if err != nil || again.JobID != first.JobID || probe.calls.Load() != 1 {
		t.Fatalf("retry: %v calls=%d", err, probe.calls.Load())
	}
	// An invalid request: the patch does not hash to its declared sha.
	bad := h.request("computer-b", goPatch)
	bad.PatchBase64 = h.request("computer-b", goPatch+"x").PatchBase64
	if _, err := svc.Submit(context.Background(), bad); err == nil || probe.calls.Load() != 1 {
		t.Fatalf("invalid: %v calls=%d", err, probe.calls.Load())
	}
	// A request refused at once: a base the host does not hold (base_moved), a
	// refused path. Each is recorded failed and never counted.
	moved := h.request("computer-c", goPatch)
	moved.BaseImageManifestDigest = sha256Hex([]byte("another base"))
	job, err := svc.Submit(context.Background(), moved)
	if err != nil || job.State != StateFailed || job.Reason != ReasonBaseMoved || probe.calls.Load() != 1 {
		t.Fatalf("base_moved: %+v %v calls=%d", job, err, probe.calls.Load())
	}
	recipe := h.request("computer-d", "--- a/flake.nix\n+++ b/flake.nix\n@@ -1 +1 @@\n-a\n+b\n")
	job, err = svc.Submit(context.Background(), recipe)
	if err != nil || job.State != StateFailed || probe.calls.Load() != 1 {
		t.Fatalf("recipe: %+v %v calls=%d", job, err, probe.calls.Load())
	}
}

func TestAdmitCommitsOnlyAfterTheJobIsPersisted(t *testing.T) {
	h := newHarness(t)
	probe := &admitProbe{}
	var persistedAtCommit, patchAtCommit atomic.Bool
	probe.onCommit = func() {
		ents, _ := filepath.Glob(filepath.Join(h.cfg.StateDir, "jobs", "*.json"))
		persistedAtCommit.Store(len(ents) == 1)
		patches, _ := filepath.Glob(filepath.Join(h.cfg.StateDir, "jobs", "*.patch"))
		patchAtCommit.Store(len(patches) == 1)
	}
	h.cfg.Admit = probe.hook
	h.cfg.QueueTimeout = 5 * time.Second
	release := h.blockedBuilds()
	defer release()
	svc := h.service()
	if _, err := svc.Submit(context.Background(), h.request("computer-a", goPatch)); err != nil {
		t.Fatal(err)
	}
	if !persistedAtCommit.Load() || !patchAtCommit.Load() {
		t.Fatalf("the transaction committed before the job and its patch were stored (job=%v patch=%v)", persistedAtCommit.Load(), patchAtCommit.Load())
	}
}

func TestAdmitFailedCommitRemovesTheJobAndIsUnavailable(t *testing.T) {
	h := newHarness(t)
	probe := &admitProbe{commitErr: errors.New("connection reset")}
	h.cfg.Admit = probe.hook
	svc := h.service()
	req := h.request("computer-a", goPatch)
	_, err := svc.Submit(context.Background(), req)
	var unavailable *UnavailableError
	if !errors.As(err, &unavailable) {
		t.Fatalf("a failed commit = %v, want UnavailableError", err)
	}
	id, _ := req.JobID()
	if _, ok := svc.Get("computer-a", id); ok {
		t.Fatal("a failed commit left a job in memory")
	}
	for _, pattern := range []string{"*.json", "*.patch"} {
		if left, _ := filepath.Glob(filepath.Join(h.cfg.StateDir, "jobs", pattern)); len(left) != 0 {
			t.Fatalf("a failed commit left %v", left)
		}
	}
	// The retry of the same request builds once the database answers.
	probe.commitErr = nil
	job, err := svc.Submit(context.Background(), req)
	if err != nil || waitTerminal(t, svc, "computer-a", job.JobID).State != StateDone {
		t.Fatalf("retry: %v", err)
	}
}

func TestAdmitHookRefusalsAreReturnedAndRecordNothing(t *testing.T) {
	h := newHarness(t)
	probe := &admitProbe{err: &RefusalError{Reason: ReasonOwnerBuildBudget, Detail: "24 in 24 hours", Retry: true}}
	h.cfg.Admit = probe.hook
	svc := h.service()
	req := h.request("computer-a", goPatch)
	_, err := svc.Submit(context.Background(), req)
	var refusal *RefusalError
	if !errors.As(err, &refusal) || refusal.Reason != ReasonOwnerBuildBudget || !refusal.Retry {
		t.Fatalf("budget = %v", err)
	}
	if id, _ := req.JobID(); func() bool { _, ok := svc.Get("computer-a", id); return ok }() {
		t.Fatal("a refused admission recorded a job")
	}
	probe.err = errors.New("database is closed")
	var unavailable *UnavailableError
	if _, err := svc.Submit(context.Background(), req); !errors.As(err, &unavailable) {
		t.Fatalf("an undecidable admission = %v, want UnavailableError", err)
	}
}

func TestAdmitInMemoryBoundsRollBackTheTransaction(t *testing.T) {
	h := newHarness(t)
	probe := &admitProbe{}
	h.cfg.Admit = probe.hook
	h.cfg.MaxQueue = 4
	h.cfg.QueueTimeout = 5 * time.Second
	release := h.blockedBuilds()
	defer release()
	svc := h.service()

	probe.classify("computer-a", Classification{Lane: LaneCounted, OwnerID: "owner-1", SiteID: "site-a"})
	if _, err := svc.Submit(context.Background(), h.request("computer-a", goPatch)); err != nil {
		t.Fatal(err)
	}
	commits := probe.commits.Load()
	expect := func(computer, reason string, c Classification) {
		t.Helper()
		probe.classify(computer, c)
		req := h.request(computer, goPatch)
		req.OperationID = "selfdev-op-another"
		before := probe.rollbacks.Load()
		_, err := svc.Submit(context.Background(), req)
		var refusal *RefusalError
		if !errors.As(err, &refusal) || refusal.Reason != reason || !refusal.Retry {
			t.Fatalf("%s: %v, want %s", computer, err, reason)
		}
		if probe.rollbacks.Load() != before+1 || probe.commits.Load() != commits {
			t.Fatalf("%s: rollbacks %d (was %d), commits %d (was %d)", computer, probe.rollbacks.Load(), before, probe.commits.Load(), commits)
		}
		if id, _ := req.JobID(); func() bool { _, ok := svc.Get(computer, id); return ok }() {
			t.Fatalf("%s: a refusal recorded a job", computer)
		}
	}
	// Another counted job of the same owner.
	expect("computer-b", ReasonOwnerBusy, Classification{Lane: LaneCounted, OwnerID: "owner-1", HomePlaced: true})
	// Another counted job on the same site.
	expect("computer-c", ReasonSiteBusy, Classification{Lane: LaneCounted, OwnerID: "owner-2", SiteID: "site-a"})
	// The same computer.
	expect("computer-a", ReasonComputerBusy, Classification{Lane: LaneCounted, OwnerID: "owner-1", SiteID: "site-a"})
}

func TestAdmitMechanicalLaneMeetsNeitherTheOwnerNorTheSiteBound(t *testing.T) {
	h := newHarness(t)
	probe := &admitProbe{}
	h.cfg.Admit = probe.hook
	h.cfg.MaxQueue = 8
	h.cfg.QueueTimeout = 5 * time.Second
	release := h.blockedBuilds()
	defer release()
	svc := h.service()
	// Two computers of one owner on one site, all mechanical, and a counted
	// one too: none is refused by the owner or the site bound.
	for _, c := range []string{"computer-a", "computer-b"} {
		probe.classify(c, Classification{Lane: LaneMechanical, OwnerID: "owner-1", SiteID: "site-a"})
		if _, err := svc.Submit(context.Background(), h.request(c, goPatch)); err != nil {
			t.Fatalf("%s mechanical: %v", c, err)
		}
	}
	probe.classify("computer-c", Classification{Lane: LaneCounted, OwnerID: "owner-1", SiteID: "site-a"})
	if _, err := svc.Submit(context.Background(), h.request("computer-c", goPatch)); err != nil {
		t.Fatalf("a counted job beside mechanical ones: %v", err)
	}
	// A second counted job of the owner is still refused.
	probe.classify("computer-d", Classification{Lane: LaneCounted, OwnerID: "owner-1", SiteID: "site-a"})
	var refusal *RefusalError
	if _, err := svc.Submit(context.Background(), h.request("computer-d", goPatch)); !errors.As(err, &refusal) || refusal.Reason != ReasonOwnerBusy {
		t.Fatalf("second counted = %v", err)
	}
}

func TestAdmitSiteJobsLeaveOneSlotForHome(t *testing.T) {
	h := newHarness(t)
	probe := &admitProbe{}
	h.cfg.Admit = probe.hook
	h.cfg.MaxQueue = 3
	h.cfg.QueueTimeout = 5 * time.Second
	release := h.blockedBuilds()
	defer release()
	svc := h.service()
	var refusal *RefusalError
	// MaxQueue-1 = 2 site jobs of the mechanical lane fit; a third does not,
	// whatever its lane.
	for _, c := range []string{"computer-a", "computer-b"} {
		probe.classify(c, Classification{Lane: LaneMechanical, OwnerID: "o-" + c, SiteID: "site-" + c})
		if _, err := svc.Submit(context.Background(), h.request(c, goPatch)); err != nil {
			t.Fatalf("%s: %v", c, err)
		}
	}
	probe.classify("computer-c", Classification{Lane: LaneMechanical, OwnerID: "o-c", SiteID: "site-c"})
	if _, err := svc.Submit(context.Background(), h.request("computer-c", goPatch)); !errors.As(err, &refusal) || refusal.Reason != ReasonSiteSlotsFull || !refusal.Retry {
		t.Fatalf("third site job = %v, want site_slots_full", err)
	}
	// A home-placed computer still finds the reserved slot.
	probe.classify("computer-h", Classification{Lane: LaneCounted, OwnerID: "o-h", HomePlaced: true})
	if _, err := svc.Submit(context.Background(), h.request("computer-h", goPatch)); err != nil {
		t.Fatalf("home-placed: %v", err)
	}
}

func TestAdmitClassificationIsOnTheJobAndTheWire(t *testing.T) {
	h := newHarness(t)
	probe := &admitProbe{}
	probe.classify("computer-a", Classification{Lane: LaneMechanical, OwnerID: "owner-1", SiteID: "site-a"})
	h.cfg.Admit = probe.hook
	svc := h.service()
	job, err := svc.Submit(context.Background(), h.request("computer-a", goPatch))
	if err != nil || job.Lane != LaneMechanical || job.SiteID != "site-a" || job.HomePlaced {
		t.Fatalf("job = %+v %v", job, err)
	}
	done := waitTerminal(t, svc, "computer-a", job.JobID)
	raw, _ := os.ReadFile(filepath.Join(h.cfg.StateDir, "jobs", job.JobID+".json"))
	for _, want := range []string{`"lane": "mechanical"`, `"site_id": "site-a"`, `"home_placed": false`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("job record lacks %s: %s", want, raw)
		}
	}
	if strings.Contains(string(raw), "owner-1") {
		t.Fatalf("the owner is on the wire: %s", raw)
	}
	if done.Lane != LaneMechanical {
		t.Fatalf("done = %+v", done)
	}
}

func TestNextQueuedTakesHomePlacedFirst(t *testing.T) {
	h := newHarness(t)
	probe := &admitProbe{}
	h.cfg.Admit = probe.hook
	h.cfg.QueueTimeout = 10 * time.Second
	h.cfg.MaxQueue = 8
	var order []string
	var mu sync.Mutex
	gate := make(chan struct{})
	first := make(chan struct{}, 1)
	h.build = func(ctx context.Context, req builder.Request) (*builder.ClosureResult, error) {
		mu.Lock()
		order = append(order, filepath.Base(filepath.Dir(req.OutDir)))
		n := len(order)
		mu.Unlock()
		if n == 1 {
			first <- struct{}{}
			<-gate
		}
		return fakeBuild(req)
	}
	svc := h.service()
	submit := func(c string, class Classification) Job {
		t.Helper()
		probe.classify(c, class)
		j, err := svc.Submit(context.Background(), h.request(c, goPatch))
		if err != nil {
			t.Fatalf("%s: %v", c, err)
		}
		return j
	}
	// The worker takes the first job and holds it; the rest queue behind it.
	runner := submit("computer-a", Classification{Lane: LaneMechanical, OwnerID: "o-a", SiteID: "site-a"})
	<-first
	site := submit("computer-b", Classification{Lane: LaneMechanical, OwnerID: "o-b", SiteID: "site-b"})
	time.Sleep(5 * time.Millisecond)
	home := submit("computer-h", Classification{Lane: LaneMechanical, OwnerID: "o-h", HomePlaced: true})
	close(gate)
	for c, id := range map[string]string{"computer-a": runner.JobID, "computer-b": site.JobID, "computer-h": home.JobID} {
		waitTerminal(t, svc, c, id)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{runner.JobID, home.JobID, site.JobID}
	if len(order) != 3 || order[0] != want[0] || order[1] != want[1] || order[2] != want[2] {
		t.Fatalf("build order = %v, want %v (the home-placed job before the older site job)", order, want)
	}
}

func TestQueueDeadlineStartsAtTheHeadOfTheQueue(t *testing.T) {
	h := newHarness(t)
	h.cfg.QueueTimeout = 150 * time.Millisecond
	h.cfg.MaxQueue = 4
	release := h.blockedBuilds()
	svc := h.service()
	first, err := svc.Submit(context.Background(), h.request("computer-a", goPatch))
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.Submit(context.Background(), h.request("computer-b", goPatch))
	if err != nil {
		t.Fatal(err)
	}
	if !second.QueueDeadline.IsZero() {
		t.Fatalf("the queue deadline is set at submit: %v", second.QueueDeadline)
	}
	// The second job waits behind the first for longer than QueueTimeout while
	// memory is free, then memory drops: at the head it has its full wait.
	time.Sleep(400 * time.Millisecond)
	release()
	done := waitTerminal(t, svc, "computer-b", second.JobID)
	if done.State != StateDone {
		t.Fatalf("a job that waited behind another build failed: %+v", done)
	}
	if first.JobID == "" {
		t.Fatal("no first job")
	}
}

func TestQueueDeadlineBoundsTheWaitAtTheHeadForMemory(t *testing.T) {
	h := newHarness(t)
	h.cfg.QueueTimeout = 100 * time.Millisecond
	h.pressure.Store(Pressure{MemAvailableBytes: 1 << 20})
	svc := h.service()
	job, err := svc.Submit(context.Background(), h.request("computer-a", goPatch))
	if err != nil {
		t.Fatal(err)
	}
	done := waitTerminal(t, svc, "computer-a", job.JobID)
	if done.State != StateFailed || done.Reason != ReasonNotAdmitted {
		t.Fatalf("done = %+v", done)
	}
	if done.QueueDeadline.IsZero() || done.QueueDeadline.Before(done.CreatedAt.Add(100*time.Millisecond)) {
		t.Fatalf("the deadline %v is not at least QueueTimeout after creation %v", done.QueueDeadline, done.CreatedAt)
	}
}

func TestOnTerminalRunsForEveryEndedJobAndNeverForARefusal(t *testing.T) {
	h := newHarness(t)
	var mu sync.Mutex
	ended := map[string]Job{}
	var svc *Service
	h.cfg.OnTerminal = func(job Job) {
		// Never under the service lock: Get takes it.
		if _, ok := svc.Get(job.ComputerID, job.JobID); !ok {
			t.Errorf("OnTerminal ran for a job the service does not hold: %s", job.JobID)
		}
		mu.Lock()
		ended[job.ComputerID] = job
		mu.Unlock()
	}
	probe := &admitProbe{}
	h.cfg.Admit = probe.hook
	h.cfg.QueueTimeout = 100 * time.Millisecond
	svc = h.service()

	done, _ := svc.Submit(context.Background(), h.request("computer-a", goPatch))
	waitTerminal(t, svc, "computer-a", done.JobID)

	h.build = func(ctx context.Context, req builder.Request) (*builder.ClosureResult, error) {
		return nil, errors.New("boom")
	}
	failed, _ := svc.Submit(context.Background(), h.request("computer-b", goPatch))
	waitTerminal(t, svc, "computer-b", failed.JobID)

	h.pressure.Store(Pressure{MemAvailableBytes: 1})
	starved, _ := svc.Submit(context.Background(), h.request("computer-c", goPatch))
	waitTerminal(t, svc, "computer-c", starved.JobID)

	refused := h.request("computer-d", goPatch)
	refused.BaseImageManifestDigest = sha256Hex([]byte("another base"))
	if _, err := svc.Submit(context.Background(), refused); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if ended["computer-a"].State != StateDone || ended["computer-b"].Reason != ReasonBuildFailed || ended["computer-c"].Reason != ReasonNotAdmitted {
		t.Fatalf("ended = %+v", ended)
	}
	if _, ok := ended["computer-d"]; ok {
		t.Fatal("OnTerminal ran for a request refused at submit (it never made a row)")
	}
}

func TestOnTerminalRunsForTheJobsARestartCloses(t *testing.T) {
	h := newHarness(t)
	block := make(chan struct{})
	h.build = func(ctx context.Context, req builder.Request) (*builder.ClosureResult, error) {
		<-block
		return nil, errors.New("killed")
	}
	h.cfg.Admit = (&admitProbe{}).hook
	svc, err := New(h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	svc.Start(ctx)
	a, _ := svc.Submit(context.Background(), h.request("computer-a", goPatch))
	time.Sleep(50 * time.Millisecond)
	var mu sync.Mutex
	var closed []Job
	h.cfg.OnTerminal = func(job Job) { mu.Lock(); closed = append(closed, job); mu.Unlock() }
	if _, err := New(h.cfg); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(closed) != 1 || closed[0].JobID != a.JobID || closed[0].Reason != ReasonInterruptedByRestart || closed[0].StartedAt == nil {
		t.Fatalf("closed at boot = %+v", closed)
	}
	mu.Unlock()
	cancel()
	close(block)
	svc.Wait()
}
