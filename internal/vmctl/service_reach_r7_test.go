package vmctl

// Contract revision 7 (station R7), vmctl side. FAILURE LIST, written before
// the code; each clause is one test. The contract's own list is in
// internal/servicecontract/reach_r7_test.go.
//
//	V1  the site's start check refuses a reach beyond the ceiling as
//	    service_ceiling_exceeded, pre-effect (no record, no epoch), and takes one within.
//	    Fails if the fake's (or the real host's) CheckSizes ignores reach.
//	V2  a ceiling naming a secret the site does not hold is secret_missing, pre-effect:
//	    no record, no epoch raised; the same start succeeds once the file is held.
//	V3  the supervisor treats secret_missing as a wait: one SERVICE-SECRET-WAIT line, a
//	    first start counts nothing, a probe only after serviceWaitRetry, and it starts at the
//	    first probe after the file appears. Fails if secret_missing is a failure (counted,
//	    held) or retried every tick.
//	V4  a restart refused for a missing secret counts the stop half once and the owed start
//	    half is probed, never a second service_restart, and goes through when the file
//	    appears without a further count.
//	V5  skew (design 5.1 rule 5): a site whose ceiling does not name the catalog's image yet
//	    is sent nothing, whatever the reach of the entry.
//	V6  the worker's launch (reach {dns, 80, 443}, secrets named by the ceiling) starts at a
//	    site that grants and holds all of it, through the supervisor.

import (
	"context"
	"strings"
	"testing"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

func workerEntry() sc.CatalogEntry {
	e := entry("probe", "node-a")
	e.Reach = sc.ServiceReach{DNS: true, PublicTCP: []int{80, 443}}
	return e
}

// grant gives the fake site's probe ceiling a reach and secrets.
func grant(site *FakeServiceEndpoint, reach sc.ServiceReach, secrets ...string) {
	site.mu.Lock()
	defer site.mu.Unlock()
	c := site.cfg.Ceiling.Services["probe"]
	c.Reach, c.Secrets = reach, secrets
	site.cfg.Ceiling.Services["probe"] = c
}

func startSpec(e sc.CatalogEntry) sc.ServiceStartSpec {
	return sc.ServiceStartSpec{Launch: e.Launch(), BootEpoch: 1}
}

func TestR7SiteRefusesReachBeyondTheCeilingBeforeAnyEffect(t *testing.T) {
	cfg := ServiceCaseSite()
	cfg.ReachCompiled = true // the tap compiler of station W1 is assumed
	site := NewFakeServiceEndpoint(cfg)
	ctx := context.Background()
	e := workerEntry()
	if got := sc.CodeOf(site.Start(ctx, 1, startSpec(e))); got != sc.CodeServiceCeilingExceeded {
		t.Fatalf("a reach the ceiling does not grant: %q", got)
	}
	st, err := site.Status(ctx, "service:probe", 1)
	if err != nil || st.Phase != sc.PhaseNone && st.Phase != "" || st.ObeyedEpoch != 0 {
		t.Fatalf("a refusal left an effect: %+v %v", st, err)
	}
	grant(site, sc.ServiceReach{DNS: true, PublicTCP: []int{443}})
	if got := sc.CodeOf(site.Start(ctx, 1, startSpec(e))); got != sc.CodeServiceCeilingExceeded {
		t.Fatalf("80 is not granted: %q", got)
	}
	grant(site, sc.ServiceReach{DNS: true, PublicTCP: []int{80, 443}})
	if err := site.Start(ctx, 1, startSpec(e)); err != nil {
		t.Fatalf("within the ceiling: %v", err)
	}
}

func TestR7SecretMissingIsPreEffectAndEndsWhenTheFileAppears(t *testing.T) {
	site := NewFakeServiceEndpoint(ServiceCaseSite())
	ctx := context.Background()
	grant(site, sc.ServiceReach{}, "api-key")
	spec := startSpec(entry("probe", "node-a"))
	err := site.Start(ctx, 1, spec)
	if sc.CodeOf(err) != sc.CodeSecretMissing {
		t.Fatalf("%v", err)
	}
	if got := err.Error(); !strings.Contains(got, "api-key") {
		t.Errorf("the refusal names the secret: %q", got)
	}
	st, _ := site.Status(ctx, "service:probe", 1)
	if (st.Phase != sc.PhaseNone && st.Phase != "") || st.ObeyedEpoch != 0 {
		t.Fatalf("a refused start left an effect: %+v", st)
	}
	site.SetSecret("probe", "api-key", true)
	if err := site.Start(ctx, 1, spec); err != nil {
		t.Fatal(err)
	}
}

func TestR7SupervisorWaitsForASecretAndCountsNothing(t *testing.T) {
	ctx := context.Background()
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	grant(r.site, sc.ServiceReach{}, "api-key")
	starts, restarts := r.counts(nil, nil)
	for _, got := range r.ticks(10) {
		if got != SupWaitSecret {
			t.Fatal(got)
		}
	}
	if *starts != 1 || *restarts != 0 {
		t.Fatalf("a wait was retried every tick: starts=%d restarts=%d", *starts, *restarts)
	}
	if n := r.logged("SERVICE-SECRET-WAIT"); n != 1 {
		t.Fatalf("one line, got %d: %v", n, r.logs)
	}
	if st, _ := r.store.ServiceState(ctx, "probe"); len(st.Restarts) != 0 || st.HeldAt != nil {
		t.Fatalf("a missing secret is not a crash: %+v", st)
	}
	// Still missing after the retry time: one more probe, still a wait.
	r.now = r.now.Add(serviceWaitRetry + time.Second)
	if got := r.tick(); got != SupWaitSecret || *starts != 2 {
		t.Fatalf("%s starts=%d", got, *starts)
	}
	// The file appears: the next probe starts it.
	r.site.SetSecret("probe", "api-key", true)
	r.now = r.now.Add(serviceWaitRetry + time.Second)
	if got := r.tick(); got != SupStarted {
		t.Fatal(got)
	}
	r.mustBeRunning("probe", 1)
	if st, _ := r.store.ServiceState(ctx, "probe"); len(st.Restarts) != 0 {
		t.Fatalf("%v", st.Restarts)
	}
}

func TestR7SecretMissingOnARestartCountsTheStopHalfOnce(t *testing.T) {
	ctx := context.Background()
	r := newSupRig(t, NewFakeServiceStore(), entry("probe", "node-a"))
	grant(r.site, sc.ServiceReach{}, "api-key")
	r.site.SetSecret("probe", "api-key", true)
	if got := r.tick(); got != SupStarted {
		t.Fatal(got)
	}
	r.site.SetSecret("probe", "api-key", false) // removed while it runs: the running guest is not touched
	if got := r.tick(); got != SupHealthy {
		t.Fatal(got)
	}
	r.site.Crash("probe")
	starts, restarts := r.counts(nil, nil)
	if got := r.ticks(2); got[0] != SupFirstLook || got[1] != SupWaitSecret {
		t.Fatal(got)
	}
	for _, got := range r.ticks(10) {
		if got != SupWaitSecret {
			t.Fatal(got)
		}
	}
	if *restarts != 1 || *starts != 2 {
		t.Fatalf("restarts=%d starts=%d", *restarts, *starts)
	}
	if st, _ := r.store.ServiceState(ctx, "probe"); len(st.Restarts) != 1 {
		t.Fatalf("%v", st.Restarts)
	}
	r.site.SetSecret("probe", "api-key", true)
	r.now = r.now.Add(serviceWaitRetry + time.Second)
	if got := r.tick(); got != SupRestarted {
		t.Fatal(got)
	}
	r.mustBeRunning("probe", 2)
	if *restarts != 1 {
		t.Fatalf("restarts=%d", *restarts)
	}
	if st, _ := r.store.ServiceState(ctx, "probe"); len(st.Restarts) != 1 {
		t.Fatalf("%v", st.Restarts)
	}
}

func TestR7SkewSendsNothingToASiteThatDoesNotNameTheImage(t *testing.T) {
	e := workerEntry()
	e.Image = caseImageProbe2 // the new image home's catalog names; the site's ceiling still names caseImageProbe
	r := newSupRig(t, NewFakeServiceStore(), e)
	for _, got := range r.ticks(5) {
		if got != SupWaitImage {
			t.Fatal(got)
		}
	}
	if sent := r.nonStatus(); len(sent) != 0 {
		t.Fatalf("a start was sent to a site that is not on the image: %v", sent)
	}
}

func TestR7TheWorkersLaunchStartsThroughTheSupervisor(t *testing.T) {
	r := newSupRig(t, NewFakeServiceStore(), workerEntry())
	r.site.cfg.ReachCompiled = true
	grant(r.site, sc.ServiceReach{DNS: true, PublicTCP: []int{80, 443}}, "api-key")
	r.site.SetSecret("probe", "api-key", true)
	if got := r.tick(); got != SupStarted {
		t.Fatal(got)
	}
	r.mustBeRunning("probe", 1)
	if st := r.status("probe", 1); st.LaunchDigest != workerEntry().Launch().Digest() {
		t.Errorf("the site records the launch it was sent: %s", st.LaunchDigest)
	}
}

// The contract's state machine comes first: a start that is already_running at
// its own boot is a no-effect success even after the secret file is gone (the
// check is a boot's pre-effect step), exactly as on a real host.
func TestR7SecretIsCheckedOnlyForABoot(t *testing.T) {
	site := NewFakeServiceEndpoint(ServiceCaseSite())
	ctx := context.Background()
	grant(site, sc.ServiceReach{}, "api-key")
	site.SetSecret("probe", "api-key", true)
	spec := startSpec(entry("probe", "node-a"))
	if err := site.Start(ctx, 1, spec); err != nil {
		t.Fatal(err)
	}
	site.SetSecret("probe", "api-key", false)
	if err := site.Start(ctx, 1, spec); err != nil {
		t.Fatalf("the idempotent start of a running service: %v", err)
	}
	// a stop-floored start is refused by the state machine before the secret
	if err := site.Stop(ctx, "service:probe", 1); err != nil {
		t.Fatal(err)
	}
	if got := sc.CodeOf(site.Start(ctx, 1, spec)); got != sc.CodeBelowStopFloor {
		t.Fatalf("the state machine is first: %q", got)
	}
}
