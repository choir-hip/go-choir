package vmctl

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
)

// The deploy of 2026-12-07 told a site to refresh a computer after the site
// held the new release and before its controller had restarted onto it; the
// restart then cut the start (A, host_cut_start_test.go). Failure list for
// home's half (B), written before the code:
//
//	B1 a refresh is refused (ErrSiteFollowing, nothing stopped) while the site's
//	   controller reports a build other than home's, though the site already
//	   boots home's guest release
//	B2 the same while the site's controller reports no build at all (a
//	   controller older than this field is the one a deploy restarts next)
//	B3 the site's status carries the controller's own build
//	B4 equal builds refresh as before
//	B5 home that cannot name its own build (unset, or the unstamped "local")
//	   waits for nothing: no signal, no wait
//	B6 the watcher's refresh waits while the site follows ("refresh waits"),
//	   asks again each tick, and refreshes once the controller reports home's
//	   build; the wait spends no try
//	B7 it cannot deadlock: a computer the site proves DOWN is restarted on the
//	   second look while the site still follows; only the refresh waits
//	B8 the operator's refresh over HTTP is refused with a 409 while the site
//	   follows

const homeBuild = "0123456789abcdef0123456789abcdef01234567"

func followWorld(t *testing.T) *moveWorld {
	w := refreshWorld(t)
	w.mover.HomeCommit = func() string { return homeBuild }
	return w
}

func (w *moveWorld) setControllerBuild(c string) { w.site.cfg.ControllerCommit = c }

func TestARefreshWaitsWhileTheSitesControllerIsNotHomesBuild(t *testing.T) { // B1 B2
	ctx := context.Background()
	for name, build := range map[string]string{"another build": "ffffffffffffffffffffffffffffffffffffffff", "no build reported": ""} {
		w := followWorld(t)
		w.setControllerBuild(build)
		boots := w.siteH.bootCount()
		if _, err := w.mover.RefreshInPlace(ctx, testComputer, w.row().Epoch, false); !errors.Is(err, ErrSiteFollowing) {
			t.Fatalf("%s: refresh = %v, want ErrSiteFollowing", name, err)
		}
		if st := w.siteStatus(); !st.Running || st.RunningRelease != "old" || w.siteH.bootCount() != boots {
			t.Fatalf("%s: the computer was touched: %+v", name, st)
		}
	}
}

func TestTheStatusCarriesTheControllersBuild(t *testing.T) { // B3
	w := followWorld(t)
	w.setControllerBuild(homeBuild)
	if st := w.siteStatus(); st.ControllerCommit != homeBuild {
		t.Fatalf("controller_commit = %q", st.ControllerCommit)
	}
}

func TestARefreshGoesAheadWhenTheControllerIsHomesBuild(t *testing.T) { // B4
	w := followWorld(t)
	w.setControllerBuild(homeBuild)
	if rc, err := w.mover.RefreshInPlace(context.Background(), testComputer, w.row().Epoch, false); err != nil || rc.Outcome != "refreshed" {
		t.Fatalf("refresh = %q, %v", rc.Outcome, err)
	}
}

func TestHomeThatCannotNameItsOwnBuildWaitsForNothing(t *testing.T) { // B5
	for _, build := range []string{"", "local", " local\n"} {
		w := refreshWorld(t)
		b := build
		w.mover.HomeCommit = func() string { return b }
		w.setControllerBuild("")
		if rc, err := w.mover.RefreshInPlace(context.Background(), testComputer, w.row().Epoch, false); err != nil || rc.Outcome != "refreshed" {
			t.Fatalf("home build %q: refresh = %q, %v", build, rc.Outcome, err)
		}
	}
}

func TestTheWatcherWaitsForTheSiteToFollowThenRefreshes(t *testing.T) { // B6
	w := followWorld(t)
	w.setControllerBuild("")
	sw := &SiteWatcher{Mover: w.mover}
	ctx := context.Background()
	boots := w.siteH.bootCount()
	for i := 0; i < 3; i++ {
		if got := actsOf(sw.Tick(ctx)); got != "refresh waits;" || w.siteH.bootCount() != boots {
			t.Fatalf("tick %d while the site follows: %q", i, got)
		}
	}
	w.setControllerBuild(homeBuild)
	if got := actsOf(sw.Tick(ctx)); got != "refreshed;" || w.siteH.bootCount() != boots+1 {
		t.Fatalf("tick after the controller took home's build: %q", got)
	}
}

func TestAFollowingSiteStillGetsItsDeadComputersRestarted(t *testing.T) { // B7
	w := followWorld(t)
	w.setControllerBuild("")
	sw := &SiteWatcher{Mover: w.mover}
	ctx := context.Background()
	w.siteH.die(testVM)
	boots := w.siteH.bootCount()
	if got := actsOf(sw.Tick(ctx)); got != "seen down;" {
		t.Fatalf("first look: %q", got)
	}
	if got := actsOf(sw.Tick(ctx)); got != "restarted;" || w.siteH.bootCount() != boots+1 {
		t.Fatalf("second look at a following site: %q (boots %d)", got, w.siteH.bootCount()-boots)
	}
}

func TestTheOperatorsRefreshIsRefusedWhileTheSiteFollows(t *testing.T) { // B8
	defer hostauth.SetForTesting(hostauth.ModeEnforce, opToken)()
	w := followWorld(t)
	w.setControllerBuild("")
	h := moveHandler(t, w)
	token := func(r *http.Request) { r.Header.Set(hostauth.Header, opToken) }
	path := "/internal/vmctl/computers/" + testComputer + "/move/refresh"
	body := fmt.Sprintf(`{"expected_epoch":%d}`, w.row().Epoch)
	if rec := serve(h, "POST", path, body, "127.0.0.1:5000", token); rec.Code != http.StatusConflict {
		t.Fatalf("refresh while the site follows = %d %s, want 409", rec.Code, rec.Body)
	}
}
