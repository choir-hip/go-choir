package vmctl

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// refreshWorld is a computer running on node-a on release "old", with the
// site now booting home's release ("release-test").
func refreshWorld(t *testing.T) *moveWorld {
	w := newMoveWorld(t)
	w.tape.head = "h"
	w.siteH.release = "old"
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	w.setSiteRelease("release-test")
	return w
}

func (w *moveWorld) setSiteRelease(r string) {
	w.siteH.mu.Lock()
	w.siteH.release = r
	w.siteH.mu.Unlock()
}

func (w *moveWorld) siteStatus() EndpointStatus {
	w.t.Helper()
	st, err := w.client.Status(context.Background(), w.comp, w.row().Epoch)
	if err != nil {
		w.t.Fatal(err)
	}
	return st
}

// A computer running an older release on a site that boots home's release is
// stopped by plan and started in place on it; the placement is not written
// and no stop floor is left.
func TestARefreshInPlaceDeliversHomesRelease(t *testing.T) {
	w := refreshWorld(t)
	ctx := context.Background()
	before := w.row()
	if st := w.siteStatus(); st.RunningRelease != "old" || st.GuestRelease != "release-test" {
		t.Fatalf("before: runs %q, the site boots %q", st.RunningRelease, st.GuestRelease)
	}
	boots := w.siteH.bootCount()
	mk := &recordingMarker{}
	w.site.cfg.Marker = mk
	rc, err := w.mover.RefreshInPlace(ctx, testComputer, before.Epoch, false)
	if err != nil || rc.Outcome != "refreshed" {
		t.Fatalf("refresh = %q, %v", rc.Outcome, err)
	}
	st := w.siteStatus()
	if !st.Running || st.RunningRelease != "release-test" || st.StartedAtMove != before.Epoch || st.StoppedAt != 0 {
		t.Fatalf("after: %+v", st)
	}
	if w.siteH.bootCount() != boots+1 {
		t.Fatalf("%d boots, want 1", w.siteH.bootCount()-boots)
	}
	if n := w.boundCount(); n != 1 {
		t.Fatalf("after the refresh the guest has %d bound addresses, want 1", n)
	}
	if len(mk.targets) != 1 || mk.targets[0] != "release-test" || mk.busyAllowed[0] {
		t.Fatalf("the planned-restart marker: targets %v, allow busy %v: want one, for the release, not overriding busy", mk.targets, mk.busyAllowed)
	}
	if after := w.row(); after.Epoch != before.Epoch || after.SiteID != before.SiteID || after.State != placement.StatePlaced || after.Stuck != "" {
		t.Fatalf("the placement changed: %+v -> %+v", before, after)
	}
	// Once current, a second call stops nothing.
	rc, err = w.mover.RefreshInPlace(ctx, testComputer, before.Epoch, false)
	if err != nil || rc.Outcome != "already current" || w.siteH.bootCount() != boots+1 {
		t.Fatalf("second refresh = %q, %v (boots %d)", rc.Outcome, err, w.siteH.bootCount()-boots)
	}
}

// Nothing is stopped when a refresh would deliver nothing or cannot be done
// safely: the site does not boot home's release, the guest is busy, the
// computer does not run, the epoch is stale, the row is home's or marked.
func TestARefreshInPlaceRefusesBeforeItStopsAnything(t *testing.T) {
	ctx := context.Background()
	stillRuns := func(w *moveWorld, boots int, why string) {
		t.Helper()
		if st := w.siteStatus(); !st.Running || st.RunningRelease != "old" || w.siteH.bootCount() != boots {
			t.Fatalf("%s: the computer was touched: %+v, %d boots", why, st, w.siteH.bootCount()-boots)
		}
	}
	// The site has not taken home's release.
	w := refreshWorld(t)
	w.setSiteRelease("another")
	boots := w.siteH.bootCount()
	if _, err := w.mover.RefreshInPlace(ctx, testComputer, w.row().Epoch, false); !errors.Is(err, ErrSiteLacksRelease) {
		t.Fatalf("a site on another release: %v", err)
	}
	stillRuns(w, boots, "site lacks the release")
	// A stale epoch.
	w.setSiteRelease("release-test")
	if _, err := w.mover.RefreshInPlace(ctx, testComputer, w.row().Epoch-1, false); !errors.Is(err, ErrRowChanged) {
		t.Fatalf("a stale epoch: %v", err)
	}
	stillRuns(w, boots, "stale epoch")
	// A busy guest: refused, and its address is not touched.
	w.site.cfg.Marker = fakeMarker{outcome: guestMarkBusy}
	if _, err := w.mover.RefreshInPlace(ctx, testComputer, w.row().Epoch, false); !errors.Is(err, ErrComputerBusy) {
		t.Fatalf("a busy guest: %v", err)
	}
	stillRuns(w, boots, "busy")
	if n := w.boundCount(); n != 1 {
		t.Fatalf("after a busy refusal the guest has %d bound addresses, want 1", n)
	}
	// A marked row.
	if _, err := w.db.ExecContext(ctx, `UPDATE placements SET stuck = 'failed@copy' WHERE computer_id = $1`, testComputer); err != nil {
		t.Fatal(err)
	}
	if _, err := w.mover.RefreshInPlace(ctx, testComputer, w.row().Epoch, false); !errors.Is(err, ErrNothingToDo) {
		t.Fatalf("a marked row: %v", err)
	}
	stillRuns(w, boots, "marked row")

	// A computer that does not run.
	w2 := refreshWorld(t)
	w2.siteH.die(testVM)
	b2 := w2.siteH.bootCount()
	if _, err := w2.mover.RefreshInPlace(ctx, testComputer, w2.row().Epoch, false); !errors.Is(err, ErrSiteNotRunning) || w2.siteH.bootCount() != b2 {
		t.Fatalf("a dead computer: %v (%d boots)", err, w2.siteH.bootCount()-b2)
	}
	// A computer at home.
	w3 := newMoveWorld(t)
	if _, err := w3.mover.RefreshInPlace(ctx, testComputer, w3.row().Epoch, false); !errors.Is(err, ErrNothingToDo) {
		t.Fatalf("a computer at home: %v", err)
	}
}

// A start that fails after the planned stop leaves the computer down with no
// stop floor and no mark, and a restart in place starts it.
func TestAFailedStartAfterARefreshStopIsRecoverableByARestartInPlace(t *testing.T) {
	w := refreshWorld(t)
	ctx := context.Background()
	p := w.row()
	w.siteH.mu.Lock()
	w.siteH.failBoot = errors.New("no memory")
	w.siteH.mu.Unlock()
	if _, err := w.mover.RefreshInPlace(ctx, testComputer, p.Epoch, false); err == nil || !strings.Contains(err.Error(), "restart in place") {
		t.Fatalf("a failing start: %v", err)
	}
	if st := w.siteStatus(); st.Running || st.Unknown || st.StoppedAt != 0 {
		t.Fatalf("after the failed start: %+v: want proven down with no stop floor", st)
	}
	if after := w.row(); after.Epoch != p.Epoch || after.Stuck != "" || after.State != placement.StatePlaced {
		t.Fatalf("the placement changed: %+v", after)
	}
	w.siteH.mu.Lock()
	w.siteH.failBoot = nil
	w.siteH.mu.Unlock()
	rc, err := w.mover.RestartInPlace(ctx, testComputer, p.Epoch)
	if err != nil || rc.Outcome != "restarted" {
		t.Fatalf("the restart in place after it = %q, %v", rc.Outcome, err)
	}
	if st := w.siteStatus(); !st.Running || st.RunningRelease != "release-test" {
		t.Fatalf("after the restart: %+v", st)
	}
}

// The site's own rule: a stop for a restart leaves no floor and a start at
// the same placement epoch follows; an ordinary stop leaves the floor.
func TestAStopForARestartLeavesNoFloor(t *testing.T) {
	w := refreshWorld(t)
	ctx := context.Background()
	p := w.row()
	boot := w.siteStatus().BootEpoch
	if err := w.client.StopForRestart(ctx, w.comp, p.Epoch, boot, "release-test", false); err != nil {
		t.Fatal(err)
	}
	if st := w.siteStatus(); st.Running || st.StoppedAt != 0 {
		t.Fatalf("after a stop for a restart: %+v", st)
	}
	// Again, on a computer already down: nothing to do, no error.
	if err := w.client.StopForRestart(ctx, w.comp, p.Epoch, boot, "release-test", false); err != nil {
		t.Fatalf("a second stop for a restart: %v", err)
	}
	if rc, err := w.mover.RestartInPlace(ctx, testComputer, p.Epoch); err != nil || rc.Outcome != "restarted" {
		t.Fatalf("restart after it = %q, %v", rc.Outcome, err)
	}
	// A stale instruction is refused.
	if err := w.client.StopForRestart(ctx, w.comp, p.Epoch-1, w.siteStatus().BootEpoch, "release-test", false); err == nil {
		t.Fatal("a stop for a restart at an older placement epoch was obeyed")
	}
	if st := w.siteStatus(); !st.Running {
		t.Fatal("the stale stop reached the computer")
	}
}

// The operator's act over HTTP.
func TestTheRefreshActOverHTTP(t *testing.T) {
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := refreshWorld(t)
	h := moveHandler(t, w)
	token := func(r *http.Request) { r.Header.Set(hostauth.Header, opToken) }
	path := "/internal/vmctl/computers/" + testComputer + "/move/refresh"
	body := fmt.Sprintf(`{"expected_epoch":%d}`, w.row().Epoch)
	if rec := serve(h, "POST", path, body, "127.0.0.1:5000", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("no credential = %d, want 403", rec.Code)
	}
	if rec := serve(h, "POST", path, body, "127.0.0.1:5000", token); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"refreshed"`) {
		t.Fatalf("refresh = %d %s", rec.Code, rec.Body)
	}
	w.setSiteRelease("another")
	if rec := serve(h, "POST", path, body, "127.0.0.1:5000", token); rec.Code != http.StatusConflict {
		t.Fatalf("a site on another release = %d %s, want 409", rec.Code, rec.Body)
	}
}

func (w *moveWorld) boundCount() int {
	w.t.Helper()
	var n int
	if err := w.db.QueryRowContext(context.Background(), `SELECT count(*) FROM site_guests WHERE computer_id = $1`, testComputer).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// The watcher delivers the release to an idle computer, once; a busy one is
// asked again each tick and refreshed when it is idle; a site that has not
// taken home's release is left alone.
func TestTheWatcherRefreshesAComputerBehindHomesRelease(t *testing.T) {
	w := refreshWorld(t)
	sw := &SiteWatcher{Mover: w.mover}
	ctx := context.Background()
	boots := w.siteH.bootCount()
	w.setSiteRelease("another")
	if got := actsOf(sw.Tick(ctx)); got != "" || w.siteH.bootCount() != boots {
		t.Fatalf("a site on another release: %q", got)
	}
	w.setSiteRelease("release-test")
	w.site.cfg.Marker = fakeMarker{outcome: guestMarkBusy}
	for i := 0; i < 3; i++ {
		if got := actsOf(sw.Tick(ctx)); got != "refresh waits;" || w.siteH.bootCount() != boots {
			t.Fatalf("busy tick %d: %q", i, got)
		}
	}
	if st := w.siteStatus(); !st.Running || st.RunningRelease != "old" {
		t.Fatalf("a busy computer was touched: %+v", st)
	}
	w.site.cfg.Marker = fakeMarker{}
	if got := actsOf(sw.Tick(ctx)); got != "refreshed;" || w.siteH.bootCount() != boots+1 {
		t.Fatalf("idle tick: %q", got)
	}
	for i := 0; i < 3; i++ {
		if got := actsOf(sw.Tick(ctx)); got != "" || w.siteH.bootCount() != boots+1 {
			t.Fatalf("after the refresh, tick %d: %q", i, got)
		}
	}
	if st := w.siteStatus(); !st.Running || st.RunningRelease != "release-test" {
		t.Fatalf("after: %+v", st)
	}
}

// A refresh whose start fails is tried once for that release; the computer it
// left down is restarted by the watch like any dead one.
func TestTheWatcherTriesAFailingRefreshOnceAndRestartsWhatItLeftDown(t *testing.T) {
	w := refreshWorld(t)
	sw := &SiteWatcher{Mover: w.mover}
	ctx := context.Background()
	w.siteH.mu.Lock()
	w.siteH.failBoot = errors.New("no memory")
	w.siteH.mu.Unlock()
	if got := actsOf(sw.Tick(ctx)); got != "refresh failed;" {
		t.Fatalf("first tick: %q", got)
	}
	w.siteH.mu.Lock()
	w.siteH.failBoot = nil
	w.siteH.mu.Unlock()
	if got := actsOf(sw.Tick(ctx)); got != "seen down;" {
		t.Fatalf("second tick: %q", got)
	}
	if got := actsOf(sw.Tick(ctx)); got != "restarted;" {
		t.Fatalf("third tick: %q", got)
	}
	if got := actsOf(sw.Tick(ctx)); got != "" {
		t.Fatalf("fourth tick: %q", got)
	}
	if st := w.siteStatus(); !st.Running || st.RunningRelease != "release-test" {
		t.Fatalf("after: %+v", st)
	}
}

// After the site's controller restarts, the manager no longer knows the
// release of a guest it re-adopted; the site's own record of that boot does,
// and the status still names it.
func TestTheStatusNamesTheReleaseOfAReadoptedGuest(t *testing.T) {
	w := refreshWorld(t)
	w.siteH.mu.Lock()
	readopted := *w.siteH.vms[testVM]
	readopted.GuestRelease = ""
	w.siteH.vms[testVM] = &readopted
	w.siteH.mu.Unlock()
	if st := w.siteStatus(); !st.Running || st.RunningRelease != "old" {
		t.Fatalf("status of a re-adopted guest: %+v, want release old", st)
	}
	// A record of another boot says nothing about this one.
	w.siteH.mu.Lock()
	other := *w.siteH.vms[testVM]
	other.Epoch++
	w.siteH.vms[testVM] = &other
	w.siteH.mu.Unlock()
	if st := w.siteStatus(); st.RunningRelease != "" {
		t.Fatalf("a boot the record does not describe was given release %q", st.RunningRelease)
	}
}

// recordingMarker is a guest that writes its planned-restart marker and
// records what it was asked; busy refuses unless the ask overrides it.
type recordingMarker struct {
	busy        bool
	targets     []string
	busyAllowed []bool
	cleared     int
}

func (m *recordingMarker) clear(ctx context.Context, own VMOwnership) { m.cleared++ }

func (m *recordingMarker) mark(ctx context.Context, own VMOwnership, target string, allowBusy bool) (guestMarkOutcome, string) {
	if m.busy && !allowBusy {
		return guestMarkBusy, "running_runs=1"
	}
	m.targets, m.busyAllowed = append(m.targets, target), append(m.busyAllowed, allowBusy)
	return guestMarkWritten, ""
}

// A busy guest is refreshed when the operator overrides, and the override
// reaches the guest's marker.
func TestARefreshInPlaceOfABusyGuestWithTheOverride(t *testing.T) {
	w := refreshWorld(t)
	ctx := context.Background()
	mk := &recordingMarker{busy: true}
	w.site.cfg.Marker = mk
	if _, err := w.mover.RefreshInPlace(ctx, testComputer, w.row().Epoch, false); !errors.Is(err, ErrComputerBusy) || len(mk.targets) != 0 {
		t.Fatalf("without the override: %v, %d markers", err, len(mk.targets))
	}
	rc, err := w.mover.RefreshInPlace(ctx, testComputer, w.row().Epoch, true)
	if err != nil || rc.Outcome != "refreshed" || len(mk.busyAllowed) != 1 || !mk.busyAllowed[0] {
		t.Fatalf("with the override: %q, %v, markers %v", rc.Outcome, err, mk.busyAllowed)
	}
}

// A stop for a restart names one boot. Repeated or delayed after the restart
// it was for, it does not stop the computer that restart started.
func TestAStopForARestartDoesNotReachALaterBoot(t *testing.T) {
	w := refreshWorld(t)
	ctx := context.Background()
	p := w.row()
	old := w.siteStatus().BootEpoch
	if rc, err := w.mover.RefreshInPlace(ctx, testComputer, p.Epoch, false); err != nil || rc.Outcome != "refreshed" {
		t.Fatalf("refresh = %q, %v", rc.Outcome, err)
	}
	if now := w.siteStatus().BootEpoch; now <= old {
		t.Fatalf("the refresh did not take a new boot epoch (%d, was %d)", now, old)
	}
	if err := w.client.StopForRestart(ctx, w.comp, p.Epoch, old, "release-test", true); err == nil {
		t.Fatal("a stop for the boot before the restart was obeyed")
	}
	if err := w.client.StopForRestart(ctx, w.comp, p.Epoch, 0, "release-test", true); err == nil {
		t.Fatal("a stop for a restart that names no boot was obeyed")
	}
	if st := w.siteStatus(); !st.Running || st.RunningRelease != "release-test" {
		t.Fatalf("the repeated stop reached the restarted computer: %+v", st)
	}
}

// A stop for a restart never removes or lowers a stop floor: a computer the
// site was told to stop stays unstartable at that epoch.
func TestAStopForARestartLeavesAnExistingFloorAlone(t *testing.T) {
	w := refreshWorld(t)
	ctx := context.Background()
	p := w.row()
	boot := w.siteStatus().BootEpoch
	if err := w.client.Stop(ctx, w.comp, p.Epoch); err != nil {
		t.Fatal(err)
	}
	_ = w.client.StopForRestart(ctx, w.comp, p.Epoch, boot, "release-test", true)
	if st := w.siteStatus(); st.Running || st.StoppedAt != p.Epoch {
		t.Fatalf("after a stop for a restart over a floor: %+v, want the floor at %d", st, p.Epoch)
	}
	boots := w.siteH.bootCount()
	if _, err := w.mover.RestartInPlace(ctx, testComputer, p.Epoch); err == nil || w.siteH.bootCount() != boots {
		t.Fatal("a computer stopped by instruction became startable after a stop for a restart")
	}
}

// The watcher leaves a guest whose release the site cannot name, and
// refreshes again when home moves to another release.
func TestTheWatcherLeavesAnUnnamedReleaseAndFollowsTheNextOne(t *testing.T) {
	w := refreshWorld(t)
	sw := &SiteWatcher{Mover: w.mover}
	ctx := context.Background()
	// Unnamed: the VM and the site's record both say nothing.
	w.siteH.mu.Lock()
	unnamed := *w.siteH.vms[testVM]
	unnamed.GuestRelease = ""
	unnamed.Epoch++
	w.siteH.vms[testVM] = &unnamed
	w.siteH.mu.Unlock()
	boots := w.siteH.bootCount()
	for i := 0; i < 2; i++ {
		if got := actsOf(sw.Tick(ctx)); got != "" || w.siteH.bootCount() != boots {
			t.Fatalf("a guest with no named release, tick %d: %q", i, got)
		}
	}
	w.siteH.mu.Lock()
	named := *w.siteH.vms[testVM]
	named.GuestRelease = "old"
	w.siteH.vms[testVM] = &named
	w.siteH.mu.Unlock()
	if got := actsOf(sw.Tick(ctx)); got != "refreshed;" {
		t.Fatalf("named again: %q", got)
	}
	// Home and the site move on to another release.
	w.mover.HomeRelease = func() string { return "release-next\n" }
	w.setSiteRelease("release-next")
	if got := actsOf(sw.Tick(ctx)); got != "refreshed;" {
		t.Fatalf("the next release: %q", got)
	}
	if got := actsOf(sw.Tick(ctx)); got != "" {
		t.Fatalf("after it: %q", got)
	}
	if st := w.siteStatus(); st.RunningRelease != "release-next" {
		t.Fatalf("after: %+v", st)
	}
}

// A computer in the layered ring boots a release whose id is not the site's
// current one. It is behind only when it does not run the release a boot of
// it would use: one refresh delivers that, and neither the operator's act nor
// the watcher restarts it again (on 2026-12-05 the drill computer, a layered
// one, was refreshed twice because "behind" compared it with home's release).
func TestAComputerThatBootsAnotherReleaseThanTheSitesCurrentIsRefreshedOnce(t *testing.T) {
	w := refreshWorld(t)
	ctx := context.Background()
	w.siteH.mu.Lock()
	w.siteH.launch = "layered-of-release-test"
	w.siteH.mu.Unlock()
	p := w.row()
	boots := w.siteH.bootCount()
	if rc, err := w.mover.RefreshInPlace(ctx, testComputer, p.Epoch, false); err != nil || rc.Outcome != "refreshed" {
		t.Fatalf("refresh = %q, %v", rc.Outcome, err)
	}
	if st := w.siteStatus(); st.RunningRelease != "layered-of-release-test" || st.LaunchRelease != "layered-of-release-test" || st.GuestRelease != "release-test" {
		t.Fatalf("after: %+v", st)
	}
	if rc, err := w.mover.RefreshInPlace(ctx, testComputer, p.Epoch, false); err != nil || rc.Outcome != "already current" {
		t.Fatalf("second refresh = %q, %v", rc.Outcome, err)
	}
	sw := &SiteWatcher{Mover: w.mover} // a new watcher: nothing remembered
	for i := 0; i < 3; i++ {
		if got := actsOf(sw.Tick(ctx)); got != "" {
			t.Fatalf("the watcher, tick %d: %q", i, got)
		}
	}
	if w.siteH.bootCount() != boots+1 {
		t.Fatalf("%d boots, want 1", w.siteH.bootCount()-boots)
	}
}

// A site that does not say which release it would boot for the computer is
// not asked to stop anything.
func TestNoRefreshWhenTheSiteDoesNotSayWhatItWouldBoot(t *testing.T) {
	w := refreshWorld(t)
	ctx := context.Background()
	w.site.cfg.LaunchRelease = nil
	boots := w.siteH.bootCount()
	if _, err := w.mover.RefreshInPlace(ctx, testComputer, w.row().Epoch, false); !errors.Is(err, ErrSiteLacksRelease) {
		t.Fatalf("the operator's act: %v", err)
	}
	sw := &SiteWatcher{Mover: w.mover}
	for i := 0; i < 2; i++ {
		if got := actsOf(sw.Tick(ctx)); got != "" {
			t.Fatalf("the watcher, tick %d: %q", i, got)
		}
	}
	if st := w.siteStatus(); !st.Running || st.RunningRelease != "old" || w.siteH.bootCount() != boots {
		t.Fatalf("the computer was touched: %+v", st)
	}
}

// contentOf makes the site say what each release runs (the manager's
// ReleaseContentKey): ids with the same key are the same guest content.
func (w *moveWorld) contentOf(keys map[string]string) {
	w.site.cfg.ReleaseContent = func(id string) string { return keys[id] }
}

// A deploy that changes no guest content mints a new release id (the id is
// the store path of an image that embeds the build commit). A computer on the
// older id runs the same content as the one a boot would use: the watcher and
// the operator's act leave it running (2026-12-08: five computers restarted
// for a deploy whose content digest had not moved).
func TestAComputerOnAReleaseWithTheSameContentIsNotRefreshed(t *testing.T) {
	w := refreshWorld(t)
	ctx := context.Background()
	w.contentOf(map[string]string{"old": "floor-a", "release-test": "floor-a"})
	st := w.siteStatus()
	if st.RunningContent != "floor-a" || st.LaunchContent != "floor-a" {
		t.Fatalf("the status does not carry the contents: %+v", st)
	}
	boots := w.siteH.bootCount()
	sw := &SiteWatcher{Mover: w.mover}
	for i := 0; i < 3; i++ {
		if got := actsOf(sw.Tick(ctx)); got != "" {
			t.Fatalf("the watcher, tick %d: %q", i, got)
		}
	}
	rc, err := w.mover.RefreshInPlace(ctx, testComputer, w.row().Epoch, false)
	if err != nil || rc.Outcome != "already current" {
		t.Fatalf("the operator's act = %q, %v", rc.Outcome, err)
	}
	if st := w.siteStatus(); !st.Running || st.RunningRelease != "old" || w.siteH.bootCount() != boots {
		t.Fatalf("the computer was touched: %+v, %d boots", st, w.siteH.bootCount()-boots)
	}
}

// A release with other content is still delivered, and so is one whose
// content either side cannot say: an unknown is never read as "the same".
func TestAComputerWhoseReleaseContentDiffersOrIsUnknownIsRefreshed(t *testing.T) {
	cases := map[string]map[string]string{
		"content moved":        {"old": "floor-a", "release-test": "floor-b"},
		"running side unknown": {"release-test": "floor-a"},
		"launch side unknown":  {"old": "floor-a"},
		"both unknown":         {},
		"site cannot say":      nil,
	}
	for name, keys := range cases {
		t.Run(name, func(t *testing.T) {
			w := refreshWorld(t)
			if keys != nil {
				w.contentOf(keys)
			}
			sw := &SiteWatcher{Mover: w.mover}
			if got := actsOf(sw.Tick(context.Background())); got != "refreshed;" {
				t.Fatalf("the watcher: %q", got)
			}
			if st := w.siteStatus(); st.RunningRelease != "release-test" {
				t.Fatalf("after: %+v", st)
			}
		})
	}
}
