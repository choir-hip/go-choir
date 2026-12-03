package vmctl

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Station M5, round 4. The five families are judged closed; what remains is
// image IDENTITY, which gets a sixth rule: ONE function decides which file is
// the computer's image, and an empty identity (checksum, tape head) never
// matches anything. Tests, one per finding of the round:
//
//	6a one resolver: Info, Checksum, ReadChunk and the start guard agree; a live
//	   file beats a leftover aside; a leftover is superseded by the next install
//	6b an empty checksum never matches; the target is verified after its start and
//	   before the completion on every path
//	6c an empty tape head is recorded, not skipped; a rollback with no recorded
//	   head is refused; the second head read is after the target is proven down

// ---- 6a ---------------------------------------------------------------------------

func TestAFailedSupersedeNeverLetsALaterMoveReadTheStaleImage(t *testing.T) {
	w := newMoveWorld(t)
	w.wrap(placement.HomeSiteID, w.home).supersedeErr = errors.New("read-only filesystem")
	if _, err := w.move(); err != nil { // out: the supersede fails, moved-2 is left on home
		t.Fatal(err)
	}
	// Until the supersede succeeds, no move starts over the computer.
	if _, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: placement.HomeSiteID}); !errors.Is(err, ErrMoveStuck) {
		t.Fatalf("a move over a pending supersede = %v, want ErrMoveStuck", err)
	}
	delete(w.wrapped, placement.HomeSiteID)
	if err := w.newMover().ResolveStuck(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: placement.HomeSiteID}); err != nil { // back
		t.Fatal(err)
	}
	// The computer runs on home and writes: the image is no longer what it was.
	img := filepath.Join(w.dir, "home", testVM, "data.img")
	raw, err := os.ReadFile(img)
	if err != nil {
		t.Fatal(err)
	}
	raw[100] ^= 0xff
	if err := os.WriteFile(img, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	want, _ := fileSHA256(img)
	if _, err := w.move(); err != nil { // out again
		t.Fatal(err)
	}
	if got, _ := fileSHA256(filepath.Join(w.dir, "site", testVM, "data.img")); got != want {
		t.Fatalf("the bytes that reached the site are not the current image (%s, want %s): a stale aside was read", got, want)
	}
}

func TestInfoNeverDisagreesWithWhatChecksumAndReadChunkServe(t *testing.T) {
	s := newImageStore(t.TempDir())
	d, _ := s.vmDir("v")
	check := func(label string) {
		t.Helper()
		info, err := s.Info("v")
		if err != nil {
			t.Fatal(err)
		}
		sum, err := s.Checksum("v")
		if err != nil {
			t.Fatal(err)
		}
		if info.SHA256 != "" && info.SHA256 != sum {
			t.Fatalf("%s: Info says %s, Checksum serves %s", label, info.SHA256, sum)
		}
		data, hole, n, err := s.ReadChunk("v", 0, 4)
		if err != nil || hole || n != 4 {
			t.Fatalf("%s: ReadChunk = %v %v %d", label, err, hole, n)
		}
		if got := fileSumOf(data); got != fileSumOf(mustRead(t, readPathIn(d))) && fileSumOf(mustRead(t, readPathIn(d))) != "" {
			// the first chunk is the whole 4-byte image
			t.Fatalf("%s: ReadChunk served %q, not the image at %s", label, data, readPathIn(d))
		}
	}
	s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
	if err := s.Finish("v", 1, 4, fileSumOf([]byte("abcd"))); err != nil {
		t.Fatal(err)
	}
	check("live")
	if err := s.MoveAside("v", 2); err != nil {
		t.Fatal(err)
	}
	check("aside")
	if err := s.Restore("v", 2); err != nil {
		t.Fatal(err)
	}
	// A leftover aside beside a live image (a supersede that failed, a restore
	// that left a copy): the live file wins in every reader, and the guard does
	// not read the leftover as "the image is aside".
	if err := os.WriteFile(filepath.Join(d, "data.img.moved-9"), []byte("STALE"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("live beside a leftover aside")
	if info, _ := s.Info("v"); info.Moved != 0 || !info.Present {
		t.Fatalf("a leftover aside beside a live image reads as the image being aside: %+v", info)
	}
	if movedEpochIn(d) != 0 {
		t.Fatal("movedEpochIn reads a leftover as the image")
	}
}

func TestTheNextInstallSupersedesAnyLeftoverAside(t *testing.T) {
	s := newImageStore(t.TempDir())
	d, _ := s.vmDir("v")
	s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
	s.Finish("v", 1, 4, fileSumOf([]byte("abcd")))
	s.MoveAside("v", 2) // never superseded: the move completed and the supersede failed
	s.WriteChunk("v", 5, 4, 0, []byte("wxyz"), false, 0)
	if err := s.Finish("v", 5, 4, fileSumOf([]byte("wxyz"))); err != nil {
		t.Fatal(err)
	}
	if matches, _ := filepath.Glob(filepath.Join(d, "data.img.moved-*")); len(matches) != 0 {
		t.Fatalf("a leftover aside survived the install: %v", matches)
	}
	if got := mustRead(t, filepath.Join(d, "data.img.superseded-2")); string(got) != "abcd" {
		t.Fatalf("the leftover was not kept as superseded: %q", got)
	}
}

// ---- 6b ---------------------------------------------------------------------------

func TestAnEmptyChecksumNeverMatchesAnything(t *testing.T) {
	s := newImageStore(t.TempDir())
	s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
	if err := s.Finish("v", 1, 4, ""); err == nil {
		t.Fatal("an image was verified against an empty checksum")
	}
}

func TestAfterAJournalLossTheCopyStillCarriesTheSourceChecksum(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.hook = crashAt(StepMarkMoving)
	if _, err := w.move(); !errors.Is(err, errCrashed) {
		t.Fatal(err)
	}
	_ = os.RemoveAll(filepath.Join(w.dir, "receipts")) // the journal is lost
	var sums []string
	we := w.wrap("node-a", w.client)
	we.onFinish = func(sha string) { sums = append(sums, sha) }
	if _, err := w.newMover().Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a"}); err != nil {
		t.Fatal(err)
	}
	want, _ := fileSHA256(filepath.Join(w.dir, "home", testVM, "data.img.superseded-2"))
	if len(sums) == 0 || sums[0] == "" || sums[0] != want {
		t.Fatalf("FinishImage was called with %q, want the source's %q", sums, want)
	}
}

func TestTheTargetImageIsVerifiedAfterItsStartAndBeforeTheCompletion(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.hook = func(step string) error {
		if step == StepStart { // the image the target runs is not the one that was sent
			if err := writeJSONAtomic(filepath.Join(w.dir, "site", testVM, verifiedMeta), verifiedState{Epoch: 2, Size: 9<<20 + 123, SHA256: strings.Repeat("cd", 32)}); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	_, err := w.move()
	var f *MoveFailure
	if !errors.As(err, &f) {
		t.Fatalf("err = %v: a move completed on an image nobody compared", err)
	}
	if p := w.row(); p.SiteID == "node-a" && p.State == placement.StatePlaced {
		t.Fatalf("the completion was written over an unverified target image: %+v", p)
	}
}

func TestAnUnreadableSourceAndALostJournalLeaveTheMoveStuckNotCompleted(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.hook = crashAt(StepStart)
	if _, err := w.move(); !errors.Is(err, errCrashed) {
		t.Fatal(err)
	}
	_ = os.RemoveAll(filepath.Join(w.dir, "receipts"))
	we := w.wrap(placement.HomeSiteID, w.home)
	we.checksumErr, we.statusErr = errors.New("source unreachable"), errors.New("source unreachable")
	_, err := w.newMover().Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: "node-a"})
	var f *MoveFailure
	if !errors.As(err, &f) || !f.Stuck {
		t.Fatalf("err = %v, want stuck: nothing was compared", err)
	}
	if p := w.row(); p.State != placement.StateMoving || p.Stuck != placement.StuckTargetUnproven || !w.siteRunning() {
		t.Fatalf("row = %+v, site running %v: the running target must be left alone and the move stuck", p, w.siteRunning())
	}
}

// ---- 6c ---------------------------------------------------------------------------

func TestARollbackWithNoRecordedHeadIsRefused(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.hook = crashAt(StepMarkMoving)
	if _, err := w.move(); !errors.Is(err, errCrashed) {
		t.Fatal(err)
	}
	// The same row, as an older vmctl wrote it: no head in its reason.
	if _, err := w.db.Exec(`UPDATE placements SET reason = 'move:old' WHERE computer_id = ?`, testComputer); err != nil {
		t.Fatal(err)
	}
	m := w.newMover()
	m.RecoverDeadline = 30 * time.Millisecond
	_ = m.RecoverOnBoot(context.Background())
	if p := w.row(); p.State != placement.StateMoving || p.Stuck != placement.StuckTapeAhead {
		t.Fatalf("row = %+v: with no recorded head a rollback must be refused (stuck tape_ahead)", p)
	}
	if w.homeStarts() != 0 {
		t.Fatal("the source was restarted with no head to compare")
	}
}

func TestARecordedEmptyHeadIsComparedNotSkipped(t *testing.T) {
	w := newMoveWorld(t)
	w.tape.head = "" // a computer with an empty tape
	w.siteH.failBoot = errors.New("no kernel")
	w.mover.hook = func(step string) error {
		if step == StepMarkMoving {
			w.tape.head = "head-the-target-appended-first"
		}
		return nil
	}
	_, err := w.move()
	var f *MoveFailure
	if !errors.As(err, &f) || !f.Stuck {
		t.Fatalf("err = %v, want stuck", err)
	}
	if p := w.row(); p.Stuck != placement.StuckTapeAhead || w.homeStarts() != 0 {
		t.Fatalf("row = %+v, starts %d: the first append to an empty tape must stop the rollback", p, w.homeStarts())
	}
}

type orderTape struct {
	inner *fakeTape
	mu    sync.Mutex
	log   *[]string
}

func (o *orderTape) Head(ctx context.Context, c MoveComputer) (string, error) {
	o.mu.Lock()
	*o.log = append(*o.log, "head")
	o.mu.Unlock()
	return o.inner.Head(ctx, c)
}

func TestARollbackReadsTheHeadOnlyAfterTheTargetIsProvenDown(t *testing.T) {
	w := newMoveWorld(t)
	w.siteH.failBoot = errors.New("no kernel")
	var events []string
	var mu sync.Mutex
	w.mover.Tape = &orderTape{inner: w.tape, log: &events}
	we := w.wrap("node-a", w.client)
	we.onStop = func() { mu.Lock(); events = append(events, "stop"); mu.Unlock() }
	w.mover.hook = func(step string) error {
		if step == StepStart { // never reached: the boot fails
			return nil
		}
		return nil
	}
	if _, err := w.move(); err == nil {
		t.Fatal("setup")
	}
	mu.Lock()
	defer mu.Unlock()
	lastStop, lastHead := -1, -1
	for i, e := range events {
		if e == "stop" {
			lastStop = i
		}
		if e == "head" {
			lastHead = i
		}
	}
	if lastStop < 0 || lastHead < lastStop {
		t.Fatalf("events %v: the head that decides the direction must be read after the target is proven down", events)
	}
}

// ---- adjacent: the gate ---------------------------------------------------------------

func moveHomeFixture(t *testing.T) (*placementFixture, *LocalEndpoint, MoveComputer, string, *processControlVMManager) {
	t.Helper()
	f := newPlacementFixture(t)
	ctx := context.Background()
	pc := &processControlVMManager{mockVMManager: f.mgr, live: map[string][]int{}, oomAdj: map[string]int{}}
	f.reg.SetVMManager(pc)
	f.reg.SetPressureReclaimConfig(PressureReclaimConfig{StateDir: t.TempDir()})
	if _, err := f.reg.ResolveOrAssign("user-r4"); err != nil {
		t.Fatal(err)
	}
	id := f.computerID("user-r4")
	own := f.reg.GetOwnership("user-r4")
	f.sleep("user-r4")
	f.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`)
	e, err := NewLocalEndpoint(placement.HomeSiteID, f.reg, "")
	if err != nil {
		t.Fatal(err)
	}
	e.Marker = fakeMarker{}
	return f, e, MoveComputer{ComputerID: id, VMID: own.VMID}, "user-r4", pc
}

func TestTheMoversOwnStartReentersTheGateWithoutDeadlockingOnItself(t *testing.T) {
	f, e, c, _, _ := moveHomeFixture(t)
	ctx := context.Background()
	f.store.Move(ctx, c.ComputerID, 1, "node-a", placement.StatePlaced, "", "t")
	f.store.Move(ctx, c.ComputerID, 2, "node-a", placement.StateMoving, placement.HomeSiteID, "move:x")
	e.Images.WriteChunk(c.VMID, 3, 4, 0, []byte("abcd"), false, 0)
	if err := e.Images.Finish(c.VMID, 3, 4, fileSumOf([]byte("abcd"))); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.mgr.bootHook = func(VMManagerConfig) { once.Do(func() { close(entered) }); <-release }
	started := make(chan error, 1)
	go func() {
		started <- e.Start(ctx, StartSpec{Computer: c, PlacementEpoch: 3, Site: placement.HomeSiteID, BootEpoch: 2})
	}()
	<-entered
	// A stop that arrives while the mover's start is inside the registry's start
	// (the gate entered twice: the mover's and spawnClaimed's) must wait, not
	// deadlock the start on its own gate.
	stopped := make(chan error, 1)
	go func() { stopped <- e.Stop(ctx, c, 3) }()
	select {
	case <-stopped:
		t.Fatal("the stop ran inside the start")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-started:
		if err != nil {
			t.Fatalf("the mover's start = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the mover's start deadlocked on its own gate")
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the stop never returned")
	}
}

func TestAnOrdinaryStartAndAnInstructedStartShareOneImageCheck(t *testing.T) {
	f, e, c, user, _ := moveHomeFixture(t)
	// An image verified for epoch 9 on a computer placed at epoch 1: neither may start it.
	e.Images.WriteChunk(c.VMID, 9, 4, 0, []byte("abcd"), false, 0)
	if err := e.Images.Finish(c.VMID, 9, 4, fileSumOf([]byte("abcd"))); err != nil {
		t.Fatal(err)
	}
	if _, err := f.reg.ResumeVM(user); err == nil || !strings.Contains(err.Error(), "verified for placement epoch 9") {
		t.Fatalf("an ordinary start of an image from a later epoch = %v", err)
	}
	// A superseded image: neither.
	e.Images.Supersede(c.VMID, 9)
	if _, err := f.reg.ResumeVM(user); err == nil || !strings.Contains(err.Error(), "superseded") {
		t.Fatalf("an ordinary start of a superseded image = %v", err)
	}
}

func TestSupersedeOfAnImageThatIsAsideMarksNothingAndSurvivesNoRestore(t *testing.T) {
	s := newImageStore(t.TempDir())
	s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
	s.Finish("v", 1, 4, fileSumOf([]byte("abcd")))
	if err := s.MoveAside("v", 2); err != nil {
		t.Fatal(err)
	}
	if err := s.Supersede("v", 3); err == nil {
		t.Fatal("a placeholder directory was marked superseded")
	}
	if err := s.Restore("v", 2); err != nil {
		t.Fatal(err)
	}
	if info, _ := s.Info("v"); !info.Present || info.Superseded {
		t.Fatalf("the restored image reads %+v: a marker on the placeholder survived", info)
	}
}

func TestANewLocalEndpointWithAnUnreadableStateFileDoesNotStartWithEmptyFloors(t *testing.T) {
	f := newPlacementFixture(t)
	f.reg.SetPressureReclaimConfig(PressureReclaimConfig{StateDir: t.TempDir()})
	bad := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if e, err := NewLocalEndpoint(placement.HomeSiteID, f.reg, bad); err == nil || e != nil {
		t.Fatalf("NewLocalEndpoint = %v, %v: floors must not be silently dropped", e, err)
	}
	f.reg.mu.RLock()
	guard := f.reg.hostGuard
	f.reg.mu.RUnlock()
	if guard != nil {
		t.Fatal("a guard was installed over a state that could not be read")
	}
}

func TestARunningButUnadoptedVMIsUnknownNotUnhealthy(t *testing.T) {
	f := newSiteFixture(t)
	f.host.orphans["vm1"] = true
	f.ctl.hc.Touch("vm1", "c1")
	st := f.ctl.hc.Status("vm1")
	if !st.Running || !st.Unknown {
		t.Fatalf("status = %+v: a process the manager does not track is running and unknown", st)
	}
}

func TestHomeHealthChecksTheProcessTable(t *testing.T) {
	f, _, c, _, pc := moveHomeFixture(t)
	h := &homeHost{r: f.reg}
	f.mgr.mu.Lock()
	f.mgr.getVMs = map[string]*VMInstanceInfo{}
	f.mgr.mu.Unlock()
	pc.live[c.VMID] = []int{4242} // running, untracked, the registry reads stopped
	if ok, err := h.CheckHealth(c.VMID); err == nil || ok {
		t.Fatalf("CheckHealth = %v, %v: a live untracked process cannot be called unhealthy or healthy", ok, err)
	}
}

// ---- adjacent: the mover under two drivers, the row-driven sweeps ---------------

func TestMoveRefusesARowThatSaysItIsStuck(t *testing.T) {
	w := newMoveWorld(t)
	if err := w.store.SetStuck(context.Background(), testComputer, 1, placement.StatePlaced, placement.StuckSupersedePending); err != nil {
		t.Fatal(err)
	}
	if _, err := w.move(); err == nil || !strings.Contains(err.Error(), "stuck") {
		t.Fatalf("a move over a stuck row = %v", err)
	}
	if p := w.row(); p.Epoch != 1 || !w.homeRunning() {
		t.Fatalf("a refused move touched the computer: %+v", p)
	}
}

func TestAStuckMarkNeverDowngradesAPendingRollback(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.Background()
	if _, err := w.store.Move(ctx, testComputer, 1, placement.HomeSiteID, placement.StateMoving, "node-a", "move:x"); err != nil {
		t.Fatal(err)
	}
	back, err := w.store.Rollback(ctx, testComputer, 2, placement.HomeSiteID, "node-a", "move:x rolled", placement.StuckRollbackPending)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.store.SetStuck(ctx, testComputer, back.Epoch, placement.StatePlaced, placement.StuckTargetUnproven); err == nil {
		t.Fatal("a pending rollback was downgraded")
	}
	if p := w.row(); p.Stuck != placement.StuckRollbackPending {
		t.Fatalf("row = %+v", p)
	}
}

func TestALostMoveWriteTouchesNothingOnAnyHost(t *testing.T) {
	w := newMoveWorld(t)
	w.mover.hook = func(step string) error {
		if step == StepQuiesce { // another vmctl wrote the row first (a deploy overlap)
			if _, err := w.db.Exec(`UPDATE placements SET epoch = epoch + 1 WHERE computer_id = ?`, testComputer); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	if _, err := w.move(); err == nil {
		t.Fatal("a move whose row write lost went on")
	}
	dir := filepath.Join(w.dir, "home", testVM)
	if fi, err := os.Stat(filepath.Join(dir, "data.img")); err == nil && fi.Mode().IsRegular() {
		t.Fatal("the loser put the winner's image back (or never took it): it touched a host")
	}
	if w.homeStarts() != 0 {
		t.Fatal("the loser restarted the source")
	}
}

func TestAnAsideIntentInTheRowLetsTheResolverPutBackAnImageOnAnySite(t *testing.T) {
	w := newMoveWorld(t)
	if _, err := w.move(); err != nil { // there
		t.Fatal(err)
	}
	// Back from the site, crashing right after the site's image went aside.
	w.mover.hook = crashAt(StepQuiesce)
	if _, err := w.mover.Move(context.Background(), MoveRequest{ComputerID: testComputer, TargetSite: placement.HomeSiteID}); !errors.Is(err, errCrashed) {
		t.Fatal(err)
	}
	if p := w.row(); p.State != placement.StatePlaced || p.Stuck != placement.StuckAsidePending {
		t.Fatalf("row = %+v: the intent must be in the row before the image goes aside", p)
	}
	if err := w.newMover().ResolveStuck(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !w.siteRunning() {
		t.Fatal("the remote source was not put back and restarted from the row")
	}
	if info, _ := w.site.images.Info(testVM); !info.Present || info.Moved != 0 {
		t.Fatalf("site image = %+v", info)
	}
	if p := w.row(); p.Stuck != "" {
		t.Fatalf("row still stuck: %+v", p)
	}
}

func TestACompletedMoveWhoseSupersedeFailedIsFinishedFromTheRow(t *testing.T) {
	w := newMoveWorld(t)
	w.wrap(placement.HomeSiteID, w.home).supersedeErr = errors.New("read-only filesystem")
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	if p := w.row(); p.Stuck != placement.StuckSupersedePending {
		t.Fatalf("row = %+v: a failed supersede is a fact of the row", p)
	}
	delete(w.wrapped, placement.HomeSiteID)
	if err := w.newMover().ResolveStuck(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(w.dir, "home", testVM, "data.img.superseded-2")); err != nil {
		t.Fatalf("the resolver did not supersede it: %v", err)
	}
	if p := w.row(); p.Stuck != "" {
		t.Fatalf("row still stuck: %+v", p)
	}
}

func TestEveryNameHeldByAMoveSurvivesTheCrashWindowOfMoveAside(t *testing.T) {
	s := newImageStore(t.TempDir())
	d, _ := s.vmDir("v")
	s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
	s.Finish("v", 1, 4, fileSumOf([]byte("abcd")))
	movedCrashHook = func(p string) error {
		if p == "aside_after" {
			return errCrashed
		}
		return nil
	}
	_ = s.MoveAside("v", 2) // renamed, the placeholder not yet made
	movedCrashHook = nil
	if err := newImageStore(s.root).HoldAll(); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(filepath.Join(d, "data.img")); err != nil || !fi.IsDir() {
		t.Fatalf("after start-up the name is not held (err %v)", err)
	}
}

// The whole rollback, to a running source, through the registry's real gate
// (spawnClaimed's guard, the placement gate, the image rule), with home's own
// endpoint as the source and a site that cannot boot as the target.
func TestARollbackBringsTheRealHomeSourceBackThroughTheRealGate(t *testing.T) {
	f := newPlacementFixture(t)
	ctx := context.Background()
	f.reg.SetVMManager(&processControlVMManager{mockVMManager: f.mgr, live: map[string][]int{}, oomAdj: map[string]int{}})
	state := t.TempDir()
	f.reg.SetPressureReclaimConfig(PressureReclaimConfig{StateDir: state})
	if _, err := f.reg.ResolveOrAssign("user-gate"); err != nil {
		t.Fatal(err)
	}
	id := f.computerID("user-gate")
	own := f.reg.GetOwnership("user-gate")
	f.mgr.mu.Lock()
	f.mgr.getVMs = map[string]*VMInstanceInfo{} // the registry reads it active; the manager tracks nothing
	f.mgr.mu.Unlock()
	writeTestImage(t, filepath.Join(state, own.VMID, "data.img"))
	f.db.ExecContext(ctx, `INSERT INTO sites (site_id, class, roles, state, epoch, updated_at) VALUES ('node-a','platform-server','site','active',1,now()) ON CONFLICT DO NOTHING`)

	e, err := NewLocalEndpoint(placement.HomeSiteID, f.reg, "")
	if err != nil {
		t.Fatal(err)
	}
	e.Marker = fakeMarker{}
	sf := newSiteFixture(t)
	sf.host.failBoot = errors.New("no kernel")
	client := &SiteClient{Site: "node-a", BaseURL: sf.srv.URL, Signer: sf.signer, RetryWait: time.Millisecond}
	fence, _ := newFenceClient(t)
	mover := &Mover{
		HomeSite: placement.HomeSiteID, Store: f.store, Fence: fence, Tape: &fakeTape{head: "head-1"}, Minter: &recordingMinter{},
		Receipts: FileReceipts{Dir: filepath.Join(t.TempDir(), "r")}, Computer: RegistryComputers(f.reg),
		Endpoints: func(s string) (MoveEndpoint, error) {
			if s == placement.HomeSiteID {
				return e, nil
			}
			return client, nil
		},
		RouteLag: time.Millisecond, SettleInterval: time.Millisecond, HealthDeadline: 5 * time.Second,
		Sleep: func(context.Context, time.Duration) error { return nil }, Logf: func(string, ...any) {},
	}
	boots := len(f.mgr.boots)
	_, merr := mover.Move(ctx, MoveRequest{ComputerID: id, TargetSite: "node-a"})
	var mf *MoveFailure
	if !errors.As(merr, &mf) || !mf.RolledBack || mf.Stuck {
		t.Fatalf("move = %v, want a clean rollback", merr)
	}
	p, _ := f.store.Get(ctx, id)
	if p.State != placement.StatePlaced || p.SiteID != placement.HomeSiteID || p.Epoch != 3 || p.Stuck != "" {
		t.Fatalf("row = %+v", p)
	}
	if cur := f.reg.GetOwnership("user-gate"); cur.State != VMStateActive {
		t.Fatalf("the source is %s after the rollback, want active: the restored image must start through the real gate", cur.State)
	}
	if len(f.mgr.boots) <= boots {
		t.Fatal("the manager was never asked to start the source")
	}
	img, _ := e.Images.Info(own.VMID)
	if !img.Present || img.Superseded || img.Moved != 0 {
		t.Fatalf("image after the rollback = %+v", img)
	}
}
