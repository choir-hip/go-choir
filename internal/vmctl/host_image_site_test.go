package vmctl

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Station M5, round 3. Three rounds without convergence: the structural
// assessment (docs/problems/cold-move-review-does-not-converge-2026-12-03.md)
// replaces the lists with five rules, each closing a family by construction. One
// test per rule that would have caught that family's round-3 finding:
//
//	1 ONE ENDPOINT        home stops, proves down, keeps a floor and a per-computer gate
//	                      with the same code as a site; an ordinary start honours it
//	2 CLAIM, THEN ACT     the rollback writes the row before it stops anything; a lost
//	                      race touches no host and finishes forward
//	3 ABSENT WHILE MOVING the source's image is out of the name every start opens
//	                      before the checksum; recovery finds it from the row
//	4 STUCK IS THE ROW    the stuck kind is a column; resolver and health read rows only
//	5 THE TAPE DECIDES    a rollback is refused when the head moved since the quiesce

// ---- rule 1 -------------------------------------------------------------------

func TestEachRenameOfTheMovedImageSurvivesACrashOnEachSide(t *testing.T) {
	const content = "abcd"
	setup := func(t *testing.T) (*imageStore, string) {
		s := newImageStore(t.TempDir())
		s.WriteChunk("v", 1, 4, 0, []byte(content), false, 0)
		if err := s.Finish("v", 1, 4, "t1:27b22cabdd1cacb0d951ccdad1f90e38676f94e1e9491ed5e9f7e4361cf46be8"); err != nil {
			t.Fatal(err)
		}
		d, _ := s.vmDir("v")
		return s, d
	}
	crash := func(at string) {
		movedCrashHook = func(p string) error {
			if p == at {
				return errCrashed
			}
			return nil
		}
	}
	defer func() { movedCrashHook = nil }()
	for _, side := range []string{"aside_before", "aside_after"} {
		t.Run(side, func(t *testing.T) {
			s, d := setup(t)
			crash(side)
			if err := s.MoveAside("v", 2); !errors.Is(err, errCrashed) {
				t.Fatalf("MoveAside = %v (no crash point %s)", err, side)
			}
			movedCrashHook = nil
			s2 := newImageStore(s.root)
			// the row says placed on this host at epoch 1: the move never started
			if err := s2.RecoverMoved("v", func(int64) string { return "restore" }); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(filepath.Join(d, "data.img")); err != nil || string(got) != content {
				t.Fatalf("after a crash at %s and a recovery the image is %q %v", side, got, err)
			}
			if info, _ := s2.Info("v"); !info.Present || info.Moved != 0 {
				t.Fatalf("info = %+v", info)
			}
		})
	}
	for _, side := range []string{"restore_before", "restore_after"} {
		t.Run(side, func(t *testing.T) {
			s, d := setup(t)
			if err := s.MoveAside("v", 2); err != nil {
				t.Fatal(err)
			}
			crash(side)
			if err := s.Restore("v", 2); !errors.Is(err, errCrashed) {
				t.Fatalf("Restore = %v (no crash point %s)", err, side)
			}
			movedCrashHook = nil
			s2 := newImageStore(s.root)
			if err := s2.RecoverMoved("v", func(int64) string { return "restore" }); err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(filepath.Join(d, "data.img")); string(got) != content {
				t.Fatalf("after a crash at %s the image is %q", side, got)
			}
		})
	}
	for _, side := range []string{"supersede_before", "supersede_after"} {
		t.Run(side, func(t *testing.T) {
			s, d := setup(t)
			if err := s.MoveAside("v", 2); err != nil {
				t.Fatal(err)
			}
			crash(side)
			if err := s.SupersedeMoved("v", 2); !errors.Is(err, errCrashed) {
				t.Fatalf("SupersedeMoved = %v (no crash point %s)", err, side)
			}
			movedCrashHook = nil
			s2 := newImageStore(s.root)
			// the row says the move completed: the image stays aside, superseded
			if err := s2.RecoverMoved("v", func(int64) string { return "supersede" }); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(filepath.Join(d, "data.img.superseded-2")); err != nil || string(got) != content {
				t.Fatalf("after a crash at %s the superseded image is %q %v", side, got, err)
			}
			if info, _ := s2.Info("v"); info.Present {
				t.Fatalf("a superseded image is startable again: %+v", info)
			}
		})
	}
}

func TestAStaleSupersededMarkerDoesNotSurviveAReReceive(t *testing.T) {
	s := newImageStore(t.TempDir())
	const sum = "t1:27b22cabdd1cacb0d951ccdad1f90e38676f94e1e9491ed5e9f7e4361cf46be8"
	s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0)
	s.Finish("v", 1, 4, sum)
	s.Supersede("v", 1) // left behind by a move away
	nw := []byte("wxyz")
	s.WriteChunk("v", 5, 4, 0, nw, false, 0)
	installCrashHook = func(p string) error {
		if p == "aside" {
			return errCrashed
		}
		return nil
	}
	err := s.Finish("v", 5, 4, fileSumOf(nw))
	installCrashHook = nil
	if !errors.Is(err, errCrashed) {
		t.Fatal(err)
	}
	info, err := newImageStore(s.root).Info("v")
	if err != nil || !info.Present || info.Superseded || info.Epoch != 5 {
		t.Fatalf("after the crash and recovery %+v %v: the new image must not read superseded", info, err)
	}
}

// ---- rule 4 -------------------------------------------------------------------

func TestABootFailureLeavesNoStartingRecordToPoisonTheEpoch(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	f.host.failBoot = errors.New("no kernel")
	if status, _ := f.do("start", "POST", "/internal/site/start", startBody, 2); status == http.StatusOK {
		t.Fatal("a failed boot answered 200")
	}
	f.host.failBoot = nil
	// The manager spent boot epoch 1 on the failed boot, so the retry names 2.
	retry := strings.Replace(startBody, `"boot_epoch":1`, `"boot_epoch":2`, 1)
	if status, body := f.do("start", "POST", "/internal/site/start", retry, 2); status != http.StatusOK {
		t.Fatalf("a retry at the same epoch after a transient boot failure = %d %s", status, body)
	}
}

type healthErrHost struct {
	*fakeSiteHost
	err error
}

func TestAHealthCheckThatErrorsIsUnknownNotTheLastValue(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	if status, body := f.do("start", "POST", "/internal/site/start", startBody, 2); status != http.StatusOK {
		t.Fatalf("start = %d %s", status, body)
	}
	f.ctl.cfg.Host = &healthErrHost{fakeSiteHost: f.host, err: errors.New("probe failed")}
	_, body := f.do("status", "GET", "/internal/site/status?vm_id=vm1", "", 2)
	if strings.Contains(body, `"healthy":true`) || !strings.Contains(body, `"unknown":true`) {
		t.Fatalf("status = %s: a health check that errors must not report the last value", body)
	}
}

func TestSiteClientWaitsOutTheBlackoutAfterASiteRestart(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) <= 2 {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"the instruction was issued before this site started; home signs a new one","code":"issued_before_start"}`))
			return
		}
		_, _ = w.Write([]byte(`{"site":"node-a"}`))
	}))
	defer srv.Close()
	f := newSiteFixture(t)
	c := &SiteClient{Site: "node-a", BaseURL: srv.URL, Signer: f.signer, RetryWait: time.Millisecond}
	if _, err := c.Status(context.Background(), MoveComputer{ComputerID: "c1", VMID: "vm1"}, 2); err != nil {
		t.Fatalf("a status in the blackout after a site restart = %v: the client must sign again and retry", err)
	}
}
