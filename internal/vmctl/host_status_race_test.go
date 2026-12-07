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
//	   published whole; no code assigns BootEpoch or PlacementEpoch to a
//	   record already in the map.
//	2  The same overlap through the real writers, not a stand-in for them:
//	   Stop then Start of the same VM while statusOf runs.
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
func statusWhile(t *testing.T, hc *HostController, write func(deadline time.Time)) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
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
	write(deadline)
	close(done)
	wg.Wait()
}

func TestAStatusReadDoesNotRaceWithMarkStopped(t *testing.T) {
	hc, spec, host := statusRaceController(t)
	if err := hc.Start(spec, statusRaceBoot(host, spec)); err != nil {
		t.Fatal(err)
	}
	statusWhile(t, hc, func(deadline time.Time) {
		for i := 0; i < 50000 && time.Now().Before(deadline); i++ {
			if err := hc.markStopped("vm1", false, "c1", 2); err != nil {
				t.Error(err)
				return
			}
		}
	})
}

func TestAStatusReadDoesNotRaceWithAStopAndAStart(t *testing.T) {
	hc, spec, host := statusRaceController(t)
	if err := hc.Start(spec, statusRaceBoot(host, spec)); err != nil {
		t.Fatal(err)
	}
	statusWhile(t, hc, func(deadline time.Time) {
		for i := 0; i < 200 && time.Now().Before(deadline); i++ {
			if err := hc.Stop("vm1", "c1", spec.PlacementEpoch); err != nil {
				t.Error(err)
				return
			}
			spec.PlacementEpoch++ // a stop leaves a floor: the next start needs a higher epoch
			if err := hc.Start(spec, statusRaceBoot(host, spec)); err != nil {
				t.Error(err)
				return
			}
		}
	})
}
