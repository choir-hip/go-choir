package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/persistentdisk"
	"github.com/yusefmosiah/go-choir/internal/selfdev"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Ways a guest whose persistent disk refuses writes could fail, written first
// (the site watch asks with GET; marking for a restart, POST, is not changed):
//   - marking for a restart writes to the disk or answers differently than it
//     did, so a hung disk reads as "no answer" where the busy gate refused;
//   - a running run holds the answer at "busy" for ever, though it cannot
//     record another step;
//   - a probe that hangs keeps the question past the host's own timeout, or is
//     answered as a disk that was found writable;
//   - the write is refused but a read after it hangs, and every question the
//     host repeats leaves another goroutine behind; or the read ends late and
//     its old answer permits a stop to a question asked after the disk recovered;
//   - one failed operation (EIO), a full disk (ENOSPC) or any other failure is
//     answered as this and the host stops a VM it must not stop;
//   - an error that only names EROFS decides, though the disk takes writes;
//   - a marker the next boot could still accept is on the disk (the rename
//     succeeded and a later step failed, or an earlier answer was lost), or was
//     removed a moment ago (an unlink can be lost on an aborted file system),
//     and the "crash boot" resumes work;
//   - /health says nothing, so a computer already on its release is never
//     restarted; or says it on a disk that takes writes;
//   - the probe leaves files behind.

// readOnlyStore is a store path whose directory refuses writes with EROFS: a
// real one where the machine has one (the sealed system volume on macOS, a
// read-only mount), otherwise a directory whose probe is told so. The handler
// runs either way.
func readOnlyStore(t *testing.T, rt *Runtime) {
	t.Helper()
	// Only places that are read-only already are probed: probing a writable
	// one would create a file outside the test's own directories.
	var candidates []string
	if runtime.GOOS == "darwin" {
		candidates = []string{"/"} // the sealed system volume
	}
	if raw, err := os.ReadFile("/proc/self/mounts"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if f := strings.Fields(line); len(f) > 3 && (f[3] == "ro" || strings.HasPrefix(f[3], "ro,")) {
				candidates = append(candidates, f[1])
			}
		}
	}
	for _, dir := range candidates {
		if errors.Is(persistentdisk.ProbeWrite(dir), syscall.EROFS) {
			t.Logf("a real read-only directory: %s", dir)
			useStorePath(t, rt, filepath.Join(dir, "choir-disk-refusal-state"))
			return
		}
	}
	t.Log("no real read-only directory here: the probe answers EROFS")
	useStorePath(t, rt, filepath.Join(t.TempDir(), "state"))
	refuseWrites(rt, syscall.EROFS)
}

// refuseWrites makes the probe answer errno (nil: the disk takes writes).
func refuseWrites(rt *Runtime, errno error) {
	rt.diskRefusal.probeFn = func(dir string) error {
		if errno == nil {
			return nil
		}
		return &os.PathError{Op: "open", Path: dir, Err: errno}
	}
}

// useStorePath points the runtime's marker and probe at another path; the
// store it has open stays where it is.
func useStorePath(t *testing.T, rt *Runtime, path string) {
	t.Helper()
	was := rt.cfg.StorePath
	rt.cfg.StorePath = path
	t.Cleanup(func() { rt.cfg.StorePath = was })
}

type diskRefusalAnswer struct {
	Error  string `json:"error"`
	Reason string `json:"reason"`
	Errno  string `json:"errno"`
}

// askDisk is the site watch's question: it asks and writes no marker.
func askDisk(t *testing.T, rt *Runtime) (int, diskRefusalAnswer, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/internal/runtime/planned-restart", nil)
	req.RemoteAddr = "192.0.2.1:4000"
	rec := httptest.NewRecorder()
	(&APIHandler{rt: rt}).HandleInternalPlannedRestart(rec, req)
	var got diskRefusalAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("answer %s: %v", rec.Body.String(), err)
	}
	return rec.Code, got, rec.Body.String()
}

func TestPlannedRestartOnAReadOnlyDiskSaysSoEvenWhileBusy(t *testing.T) {
	rt, _ := testRuntime(t)
	readOnlyStore(t, rt)
	rt.runningMu.Lock()
	rt.running["loop-that-cannot-record-a-step"] = func() {}
	rt.runningMu.Unlock()
	t.Cleanup(func() {
		rt.runningMu.Lock()
		delete(rt.running, "loop-that-cannot-record-a-step")
		rt.runningMu.Unlock()
	})

	code, got, body := askDisk(t, rt)
	if code != http.StatusServiceUnavailable || got.Reason != persistentdisk.RefusalReason || got.Errno != "EROFS" {
		t.Fatalf("read-only disk: %d %s, want 503 %s EROFS", code, body, persistentdisk.RefusalReason)
	}
	rec := httptest.NewRecorder()
	(&APIHandler{rt: rt}).HandleHealth(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	var health map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil || health[persistentdisk.HealthRefusalField] != "EROFS" {
		t.Fatalf("/health = %d %s (%v), want %s EROFS", rec.Code, rec.Body.String(), err, persistentdisk.HealthRefusalField)
	}
}

// Only EROFS decides: one EIO can be one failed operation, and a restart does
// not free a full disk.
func TestAskingAboutTheDiskOnlyAReadOnlyProbeIsARefusal(t *testing.T) {
	for name, probe := range map[string]error{"an I/O error": syscall.EIO, "a full disk": syscall.ENOSPC, "no permission": syscall.EACCES} {
		t.Run(name, func(t *testing.T) {
			rt, _ := testRuntime(t)
			refuseWrites(rt, probe)
			if code, got, body := askDisk(t, rt); code != http.StatusOK || got.Reason != "" {
				t.Fatalf("%d %s, want no refusal", code, body)
			}
		})
	}
}

// Marking for a restart is what it was: it never probes the disk, and its busy
// gate answers whatever the disk does.
func TestMarkingForARestartDoesNotAskAboutTheDisk(t *testing.T) {
	rt, _ := testRuntime(t)
	rt.diskRefusal.probeFn = func(string) error {
		t.Error("marking for a restart probed the disk")
		return syscall.EROFS
	}
	rt.currentReleaseMu.Lock()
	defer rt.currentReleaseMu.Unlock()
	rt.runningMu.Lock()
	rt.running["busy-loop"] = func() {}
	rt.runningMu.Unlock()
	t.Cleanup(func() {
		rt.runningMu.Lock()
		delete(rt.running, "busy-loop")
		rt.runningMu.Unlock()
	})
	code, body := postPlannedRestart(t, &APIHandler{rt: rt}, "192.0.2.1:4000", `{"target":"761d94c5"}`)
	if code != http.StatusConflict || strings.Contains(body, persistentdisk.RefusalReason) {
		t.Fatalf("%d %s, want the ordinary busy refusal", code, body)
	}
}

// A probe that hangs is answered inside the question's own bound, as not known:
// neither a refusal nor a disk found writable.
func TestAskingAboutAHungDiskAnswersInsideItsBound(t *testing.T) {
	was := diskQuestionBudget
	diskQuestionBudget = 20 * time.Millisecond
	t.Cleanup(func() { diskQuestionBudget = was })
	rt, _ := testRuntime(t)
	release := make(chan struct{})
	defer close(release)
	rt.diskRefusal.probeFn = func(string) error { <-release; return nil }
	for range 2 {
		began := time.Now()
		code, got, body := askDisk(t, rt)
		if code != http.StatusServiceUnavailable || got.Reason != "" || time.Since(began) > 5*time.Second {
			t.Fatalf("%d %s after %s, want a plain 503", code, body, time.Since(began))
		}
	}
	if was >= 20*time.Second {
		t.Fatalf("the bound %s is not inside the host's 20s client timeout", was)
	}
}

// The write is refused at once, then a read of the updater's journal hangs (a
// FIFO with no writer holds the open, as a sick disk would). Every question is still
// answered inside the bound, as not known, and all of them hold one goroutine.
func TestAskingAgainWhileALaterReadHangsHoldsOneGoroutine(t *testing.T) {
	was := diskQuestionBudget
	diskQuestionBudget = 200 * time.Millisecond
	t.Cleanup(func() { diskQuestionBudget = was })
	rt, _ := testRuntime(t)
	var recovered atomic.Bool
	rt.diskRefusal.probeFn = func(string) error {
		if recovered.Load() {
			return nil
		}
		return syscall.EROFS
	}
	rt.selfdevUpdaterRoot = t.TempDir()
	operations := filepath.Join(rt.selfdevUpdaterRoot, "operations")
	if err := os.MkdirAll(operations, 0o700); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(operations, "hung.json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	stuck := func() int {
		buf := make([]byte, 1<<22)
		return strings.Count(string(buf[:runtime.Stack(buf, true)]), "updater.ApplyInFlight(")
	}
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		// The read ends with the journal of a finished apply. (O_RDWR: this open
		// waits for no reader.)
		f, err := os.OpenFile(fifo, os.O_RDWR, 0)
		if err != nil {
			t.Error(err)
			return
		}
		if _, err := f.WriteString(`{"result":{"outcome":"applied"}}`); err != nil {
			t.Error(err)
		}
		time.Sleep(50 * time.Millisecond) // the reader has it open before the last writer closes
		f.Close()
		for end := time.Now().Add(10 * time.Second); stuck() > 0 && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond)
		}
	}
	t.Cleanup(release)
	ask := func() <-chan string {
		answered := make(chan string, 1)
		go func() {
			req := httptest.NewRequest(http.MethodGet, "/internal/runtime/planned-restart", nil)
			req.RemoteAddr = "192.0.2.1:4000"
			rec := httptest.NewRecorder()
			(&APIHandler{rt: rt}).HandleInternalPlannedRestart(rec, req)
			if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), persistentdisk.RefusalReason) {
				answered <- rec.Body.String()
				return
			}
			answered <- ""
		}()
		return answered
	}
	plain := func(answered <-chan string) {
		t.Helper()
		select {
		case bad := <-answered:
			if bad != "" {
				t.Fatalf("%s, want a plain 503", bad)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the question hung with the read")
		}
	}
	for range 3 {
		began := time.Now()
		plain(ask())
		if took := time.Since(began); took > 10*diskQuestionBudget {
			t.Fatalf("answered after %s, the bound is %s", took, diskQuestionBudget)
		}
	}
	if n := stuck(); n != 1 {
		t.Fatalf("%d goroutines hold the hung read, want 1", n)
	}
	// The disk recovers, a question is asked, and only then does the old read
	// end: what it decided about the disk before is not that question's answer.
	recovered.Store(true)
	diskQuestionBudget = 10 * time.Second
	late := ask()
	time.Sleep(100 * time.Millisecond) // the question has begun
	release()
	// A slow scheduler may begin it after the read ended: it is then decided
	// afresh, which is right too. Only the old answer is wrong.
	select {
	case got := <-late:
		if strings.Contains(got, persistentdisk.RefusalReason) {
			t.Fatalf("a question asked after the disk recovered got the old answer: %s", got)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the late question was not answered")
	}
	// Nothing hangs now: the next questions are decided afresh.
	if err := os.Remove(fifo); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		rt.diskQuestion.mu.Lock()
		pending := rt.diskQuestion.pending
		rt.diskQuestion.mu.Unlock()
		if !pending {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the decision that hung is still pending")
		}
	}
	if code, _, body := askDisk(t, rt); code != http.StatusOK {
		t.Fatalf("after the disk recovered: %d %s, want 200", code, body)
	}
	recovered.Store(false)
	if code, got, body := askDisk(t, rt); code != http.StatusServiceUnavailable || got.Reason != persistentdisk.RefusalReason {
		t.Fatalf("after the read answered: %d %s, want the typed refusal", code, body)
	}
}

// wantDeferred is the answer no host overrides: the busy refusal's shape, 409,
// which the operator's restart honours too.
func wantDeferred(t *testing.T, code int, body, reason string) {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("answer %s: %v", body, err)
	}
	if code != http.StatusConflict || got["outcome"] != "busy" || got["reason"] != reason || got["errno"] != nil {
		t.Fatalf("%d %s, want the 409 busy refusal %q", code, body, reason)
	}
	for _, k := range []string{"running_runs", "selfdev_active_operations", "live_capsules"} {
		if _, ok := got[k].(float64); !ok {
			t.Fatalf("%s: no %s; a busy refusal carries its counts", body, k)
		}
	}
}

// While a marker the next boot would accept is on the disk, or was written,
// cleared or consumed in the last plannedRestartMaxAge, the disk refusal is
// deferred like any busy guest.
func TestPlannedRestartWithholdsTheDiskRefusalWhileAMarkerCouldPlanTheBoot(t *testing.T) {
	now := time.Now().UTC()
	write := func(t *testing.T, path string, at time.Time) {
		t.Helper()
		if err := WritePlannedRestartMarker(path, PlannedRestart{Reason: "platform_update", RequestedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	// onDiskOnly is a marker this process did not write itself.
	onDiskOnly := func(t *testing.T, path string) {
		t.Helper()
		raw, _ := json.Marshal(PlannedRestart{Reason: "platform_update", RequestedAt: now, WorkStateEpoch: CurrentWorkStateEpoch})
		if err := os.WriteFile(PlannedRestartMarkerPath(path), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, arrange := range map[string]func(*testing.T, string){
		"on the disk": onDiskOnly,
		"written, then lost from view": func(t *testing.T, path string) {
			write(t, path, now)
			if err := os.Remove(PlannedRestartMarkerPath(path)); err != nil {
				t.Fatal(err)
			}
		},
		"cleared a moment ago": func(t *testing.T, path string) {
			onDiskOnly(t, path)
			if err := ClearPlannedRestartMarker(path); err != nil {
				t.Fatal(err)
			}
		},
		"consumed a moment ago": func(t *testing.T, path string) {
			onDiskOnly(t, path)
			if _, planned := ConsumePlannedRestartMarker(path, time.Now().UTC()); !planned {
				t.Fatal("the marker was not consumed")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			rt, _ := testRuntime(t)
			path := filepath.Join(t.TempDir(), "state")
			useStorePath(t, rt, path)
			arrange(t, path)
			refuseWrites(rt, syscall.EROFS)
			code, _, body := askDisk(t, rt)
			wantDeferred(t, code, body, "disk_unwritable_marker_pending")
		})
	}
	t.Run("too old to accept", func(t *testing.T) {
		rt, _ := testRuntime(t)
		path := filepath.Join(t.TempDir(), "state")
		useStorePath(t, rt, path)
		write(t, path, now.Add(-plannedRestartMaxAge-time.Minute))
		refuseWrites(rt, syscall.EROFS)
		if code, got, body := askDisk(t, rt); got.Reason != persistentdisk.RefusalReason {
			t.Fatalf("%d %s, want the typed reason: that marker plans no boot", code, body)
		}
	})
}

func TestHealthOnAWritableDiskSaysNothingAndLeavesNoFile(t *testing.T) {
	rt, _ := testRuntime(t)
	dir := t.TempDir()
	useStorePath(t, rt, filepath.Join(dir, "state"))
	rec := httptest.NewRecorder()
	(&APIHandler{rt: rt}).HandleHealth(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if strings.Contains(rec.Body.String(), persistentdisk.HealthRefusalField) {
		t.Fatalf("a writable disk: %s", rec.Body.String())
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Fatalf("the probe left %v (%v)", left, err)
	}
}

// The boot that follows the typed answer, on the same store path, finds no
// marker: every open run is closed and none resumes.
func TestTheBootAfterADiskRefusalClosesWorkAndResumesNothing(t *testing.T) {
	rt, s := testRuntime(t)
	ownerID := "user-disk-refusal-boot"
	t.Setenv("CHOIR_OWNER_ID", ownerID)
	runs := seedPreBootRuns(t, rt, ownerID)
	before := countWorkItems(t, rt, ownerID)
	storePath := rt.cfg.StorePath
	refuseWrites(rt, syscall.EROFS)
	if code, got, body := askDisk(t, rt); got.Reason != persistentdisk.RefusalReason {
		t.Fatalf("mark: %d %s", code, body)
	}

	marker, planned := ConsumePlannedRestartMarker(storePath, time.Now().UTC())
	if planned {
		t.Fatalf("the next boot reads a marker: %+v", marker)
	}
	boot := testPeerRuntime(t, rt, s)
	WithBootRestart(marker, planned)(boot)
	boot.Start(context.Background())
	defer boot.Stop()
	for _, want := range runs {
		got, err := s.GetRun(context.Background(), want.RunID)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != types.RunCancelled || got.Error != runFateInterruptedByRestart || got.FinishedAt == nil {
			t.Fatalf("pre-boot %s run %s: state=%q error=%q", want.State, want.RunID, got.State, got.Error)
		}
	}
	if n := boot.RunningCount(); n != 0 {
		t.Fatalf("%d runs running after the boot", n)
	}
	if after := countWorkItems(t, rt, ownerID); after != before {
		t.Fatalf("the boot created work: %d items before, %d after", before, after)
	}
}

// A kill between an apply's pointer swap and its health verdict would leave
// the new release current with no verdict, so a live apply withholds the
// answer: one this runtime is waiting on, or one the updater is still inside.
func TestPlannedRestartWithholdsTheDiskRefusalWhileAnApplyRuns(t *testing.T) {
	for name, hold := range map[string]func(*testing.T, *Runtime) func(){
		"this runtime writes the current release": func(t *testing.T, rt *Runtime) func() {
			rt.currentReleaseMu.Lock()
			return rt.currentReleaseMu.Unlock
		},
		"the updater holds an apply key": func(t *testing.T, rt *Runtime) func() {
			rt.selfdevUpdaterRoot = t.TempDir()
			if err := os.MkdirAll(filepath.Join(rt.selfdevUpdaterRoot, "operations"), 0o700); err != nil {
				t.Fatal(err)
			}
			return holdApplyKey(t, rt.selfdevUpdaterRoot, "selfdev-apply-live")
		},
	} {
		t.Run(name, func(t *testing.T) {
			rt, _ := testRuntime(t)
			refuseWrites(rt, syscall.EROFS)
			release := hold(t, rt)
			code, _, body := askDisk(t, rt)
			wantDeferred(t, code, body, "disk_unwritable_apply_running")
			release()
			if code, got, body := askDisk(t, rt); got.Reason != persistentdisk.RefusalReason {
				t.Fatalf("after the apply: %d %s, want the typed reason", code, body)
			}
		})
	}
}

// The boot after a kill that cut an apply settles it from the journal and the
// current pointer, on either side of the swap, and never calls the updater.
func TestTheBootAfterAKilledApplyResumesNothing(t *testing.T) {
	for name, c := range map[string]struct {
		swapped bool
		want    string
	}{
		"killed before the pointer swap": {want: selfdev.StateFailed},
		"killed after the pointer swap":  {swapped: true, want: selfdev.StateApplied},
	} {
		t.Run(name, func(t *testing.T) {
			fx := joinFixture(t, "disk-refusal-apply", joinTestBaseA, joinTestBaseA)
			fx.applyPlain(t, "op-disk-refusal-first")
			current := fx.currentManifest(t).ContentDigest
			prior, target := current, strings.Repeat("b", 64)
			if c.swapped {
				prior, target = strings.Repeat("a", 64), current
			}
			operation := fx.materializingWithDeadJournal(t, "disk-refusal-cut", "prepared", prior, target)
			calls := fx.applyCalls.Load()
			fx.bootAfterCrash(t)
			fx.rt.reconcileSelfDevelopmentMaterialization(context.Background())
			got, err := fx.operations.Get(context.Background(), fx.computerID, operation.OperationID)
			if err != nil || got.State != c.want {
				t.Fatalf("operation = %s (%q), %v; want %s", got.State, got.TerminalError, err, c.want)
			}
			if fx.applyCalls.Load() != calls {
				t.Fatal("the boot called the updater")
			}
			if p := fx.pendingTransition(t); p != "" {
				t.Fatalf("pending %s still bound", p)
			}
		})
	}
}

// A live capsule dies with the VM. The crash boot that follows revokes it,
// cancels its assignment as interrupted and ends its run; nothing respawns.
func TestTheBootAfterAKilledCapsuleClosesItsAssignment(t *testing.T) {
	rt, s := testRuntime(t)
	ctx := context.Background()
	// Every capsule call fails: the capsule died with the VM.
	rt.assignmentRuntime = absentAssignmentCapsule{}
	open := seedLiveCapsule(t, &APIHandler{rt: rt}, s)
	crashBoot(rt)
	rt.reconcileEngineeringAssignmentCapsulesAfterRestart(ctx)
	assignment, err := s.GetEngineeringAssignment(ctx, open.Binding.OwnerID, open.Binding.ComputerID, open.AssignmentID, 1)
	if err != nil || assignment.Disposition != types.EngineeringAssignmentCancelled ||
		assignment.DispositionReason != engineeringInterruptedByRestart || assignment.CapsuleDisposition != types.EngineeringCapsuleRevoked {
		t.Fatalf("assignment = %+v, %v", assignment, err)
	}
	run, err := s.GetLifecycleRun(ctx, open.Binding.OwnerID, open.Binding.ComputerID, "run:"+open.AssignmentID)
	if err != nil || !run.State.Terminal() {
		t.Fatalf("run = %+v, %v", run, err)
	}
	if n := rt.RunningCount(); n != 0 {
		t.Fatalf("%d runs running after the boot", n)
	}
}

// A probe that never returns costs /health its budget once; later calls answer
// "unknown" at once and start no second probe.
func TestHealthDoesNotWaitAgainOnAStuckDiskProbe(t *testing.T) {
	rt, _ := testRuntime(t)
	useStorePath(t, rt, filepath.Join(t.TempDir(), "state"))
	release := make(chan struct{})
	defer close(release)
	var probes atomic.Int32
	rt.diskRefusal.probeFn = func(string) error {
		probes.Add(1)
		<-release
		return nil
	}
	short, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if got, known := rt.diskWriteRefusal(short, diskRefusalHealthTTL); got != "" || known {
		t.Fatalf("a stuck probe = %q", got)
	}
	done := make(chan string, 1)
	go func() { got, _ := rt.diskWriteRefusal(context.Background(), diskRefusalHealthTTL); done <- got }()
	select {
	case got := <-done:
		if got != "" {
			t.Fatalf("a stuck probe = %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a later caller waited on the stuck probe")
	}
	if n := probes.Load(); n != 1 {
		t.Fatalf("%d probes started", n)
	}
}

// An updater state that cannot be read may never clear, so it is not the busy
// refusal: automatic paths stop nothing and the operator keeps a way out.
func TestPlannedRestartWithAnUnreadableUpdaterStateStaysAPlainFailure(t *testing.T) {
	rt, _ := testRuntime(t)
	refuseWrites(rt, syscall.EROFS)
	rt.selfdevUpdaterRoot = t.TempDir()
	if err := os.WriteFile(filepath.Join(rt.selfdevUpdaterRoot, "operations"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	code, got, body := askDisk(t, rt)
	if code != http.StatusServiceUnavailable || got.Reason != "" || got.Errno != "" {
		t.Fatalf("%d %s, want an ordinary 503", code, body)
	}
}

// Asking never installs a marker and never notes a waiting refresh, whatever
// the disk says.
func TestAskingAboutTheDiskWritesNoMarker(t *testing.T) {
	rt, _ := testRuntime(t)
	path := filepath.Join(t.TempDir(), "state")
	useStorePath(t, rt, path)
	for _, probe := range []error{nil, syscall.EROFS} {
		refuseWrites(rt, probe)
		askDisk(t, rt)
		if _, err := os.Stat(PlannedRestartMarkerPath(path)); !os.IsNotExist(err) {
			t.Fatalf("the question installed a marker: %v", err)
		}
		if rt.refreshHoldsNewWork(rt.refreshHoldNow()) {
			t.Fatal("the question noted a waiting refresh")
		}
	}
}

// An updater built before the per-key lock can be inside an apply while holding
// no lock file, so an unfinished journal with no lock marker is unknown, like an
// unreadable state. A guest with no apply history is not withheld.
func TestPlannedRestartWithAnOlderUpdater(t *testing.T) {
	journal := func(t *testing.T, root, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "operations", strings.Repeat("a", 64)+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		journal string
		marker  bool
		typed   bool
	}{
		"no apply history":                  {typed: true},
		"an unfinished journal":             {journal: `{"phase":"pointer_swapped"}`},
		"a corrupt journal":                 {journal: `{`},
		"a finished journal":                {journal: `{"phase":"completed","result":{"outcome":"applied"}}`, typed: true},
		"a dead journal, the updater locks": {journal: `{"phase":"pointer_swapped"}`, marker: true, typed: true},
	} {
		t.Run(name, func(t *testing.T) {
			rt, _ := testRuntime(t)
			refuseWrites(rt, syscall.EROFS)
			rt.selfdevUpdaterRoot = t.TempDir()
			if err := os.MkdirAll(filepath.Join(rt.selfdevUpdaterRoot, "operations"), 0o700); err != nil {
				t.Fatal(err)
			}
			if c.journal != "" {
				journal(t, rt.selfdevUpdaterRoot, c.journal)
			}
			if c.marker {
				if err := os.WriteFile(filepath.Join(rt.selfdevUpdaterRoot, "operations", ".key-lock-v1"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			code, got, body := askDisk(t, rt)
			if code != http.StatusServiceUnavailable || (got.Reason == persistentdisk.RefusalReason) != c.typed {
				t.Fatalf("%d %s, want typed=%v", code, body, c.typed)
			}
		})
	}
}
