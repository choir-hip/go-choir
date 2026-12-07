package vmctl

// Failure list (written before the tests, before the fix):
//
//	1  statusOf reads a VM record's Phase and GuestRelease (and BootEpoch,
//	   PlacementEpoch) after it has released h.mu. Phase is written in place
//	   by markStopped (Stop, QuiesceAndHold, the second stop path) and by
//	   Start when the boot finishes (Phase, HostURL, GuestRelease), each under
//	   h.mu. A status read that overlaps either is a data race on the record
//	   (CI run 47906744330, TestAStopWaitsForAStartInFlightAndThenStopsIt).
//	   Every other field is set once, in a record built fresh and then
//	   published whole, except BootEpoch, which Start's failure path raises in
//	   place (host_ops.go, "the boot epoch was reserved ... and is spent"),
//	   under h.mu and the start gate. PlacementEpoch is never assigned in place.
//	2  The same overlap through the real writers, not a stand-in for them:
//	   Stop then Start of the same VM while statusOf runs.
//
// Stop's own read of the record (copied under h.mu, with the gate making the
// values current) cannot be made to overlap the end-of-Start write without the
// gate: a Stop holds the gate exclusive, which waits out every start, and the
// writer of Phase is itself gated. No test is written for it.
//
// Test 1 (TestAStatusReadDoesNotRaceWithMarkStopped) protects the read of
// rec.Phase and rec.GuestRelease in statusOf against markStopped's write of
// Phase. Test 2 (TestAStatusReadDoesNotRaceWithAStopAndAStart) protects the
// same reads against the writes at the end of Start (Phase, HostURL,
// GuestRelease) and in its failure path (BootEpoch).
//
// The fake host is safe for concurrent use: every method that reads or writes
// its tables takes its own mutex (host_helpers_test.go). Each test fails if
// its writer loop completed no iteration, and is bounded by a deadline (the
// test's own, where set).
//
// Both tests run under -race with no HTTP and no sleeps, and are bounded by a
// deadline. They have no assertion of their own: the detector is the check.

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"sync"
	"testing"
	"time"
)

func statusRaceController(t *testing.T) (*HostController, StartSpec, *fakeSiteHost) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	host := newFakeSiteHost()
	host.release, host.launch = "", "" // a boot records no release: statusOf then reads the record's
	ctl, err := NewSiteController(SiteConfig{SiteID: "node-a", StateDir: t.TempDir(), Verifier: NewInstructionVerifier(pub, "node-a"), Host: host,
		FreeDisk: func(string) (uint64, error) { return 1 << 40, nil }, FreeMemMiB: func() (int, error) { return 1 << 20, nil }})
	if err != nil {
		t.Fatal(err)
	}
	f := &siteFixture{t: t, host: host, ctl: ctl, signer: NewInstructionSigner(priv), pub: pub}
	f.imageFor("vm1", 2)
	var spec StartSpec
	if err := json.Unmarshal([]byte(startBody), &spec); err != nil {
		t.Fatal(err)
	}
	spec.Restart = true
	return ctl.hc, spec, host
}

func statusRaceBoot(host *fakeSiteHost, spec StartSpec) func() (*VMInstanceInfo, error) {
	return func() (*VMInstanceInfo, error) {
		return host.BootVM(VMManagerConfig{VMID: spec.Computer.VMID, ComputerID: spec.Computer.ComputerID, Epoch: spec.BootEpoch})
	}
}

// statusWhile runs statusOf on vm1 in a loop until the writers finish.
func statusWhile(t *testing.T, hc *HostController, write func(deadline time.Time) int) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	if d, ok := t.Deadline(); ok && d.Add(-5*time.Second).Before(deadline) {
		deadline = d.Add(-5 * time.Second)
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
			}
			hc.statusOf("vm1", "c1", true)
		}
	}()
	n := write(deadline)
	close(done)
	wg.Wait()
	if n == 0 {
		t.Fatal("the writer loop did not complete one iteration: the test proved nothing")
	}
}

func TestAStatusReadDoesNotRaceWithMarkStopped(t *testing.T) {
	hc, spec, host := statusRaceController(t)
	if err := hc.Start(spec, statusRaceBoot(host, spec)); err != nil {
		t.Fatal(err)
	}
	statusWhile(t, hc, func(deadline time.Time) (n int) {
		for ; n < 50000 && time.Now().Before(deadline); n++ {
			if err := hc.markStopped("vm1", false, "c1", 2); err != nil {
				t.Error(err)
				return n
			}
		}
		return n
	})
}

func TestAStatusReadDoesNotRaceWithAStopAndAStart(t *testing.T) {
	hc, spec, host := statusRaceController(t)
	if err := hc.Start(spec, statusRaceBoot(host, spec)); err != nil {
		t.Fatal(err)
	}
	statusWhile(t, hc, func(deadline time.Time) (n int) {
		for ; n < 200 && time.Now().Before(deadline); n++ {
			if err := hc.Stop("vm1", "c1", spec.PlacementEpoch); err != nil {
				t.Error(err)
				return
			}
			spec.PlacementEpoch++ // a stop leaves a floor: the next start needs a higher epoch
			if err := hc.Start(spec, statusRaceBoot(host, spec)); err != nil {
				t.Error(err)
				return n
			}
		}
		return n
	})
}
