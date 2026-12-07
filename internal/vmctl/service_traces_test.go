package vmctl

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// goldenStoppedState is the state file the REAL controller writes after a start
// and a stop of the probe service, checked in for cmd/vmctl's guard tests (which
// cannot import this harness). This test fails if the writer's output drifts
// from it, so the guard's fixture is always what the writer writes.
const goldenStoppedState = "../../cmd/vmctl/testdata/real-stopped-service-state.json"

func stateBytes(t *testing.T, rig *realServiceRig) []byte {
	t.Helper()
	raw, err := os.ReadFile(rig.state)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Whatever the real stop paths write for a service proven down is a trace the
// home-role guard tolerates; everything else is refused with a reason. Each
// fixture is the marshalled state of the real controller driven through the S2b
// harness, never hand-written JSON.
func TestServiceTracesOfTheRealControllersStates(t *testing.T) {
	ctx := context.Background()
	type tc struct {
		name  string
		drive func(t *testing.T, rig *realServiceRig)
		want  string // "" tolerated, else a substring of the reason
	}
	cases := []tc{
		{"started and stopped (the stop floor)", func(t *testing.T, r *realServiceRig) {
			must(t, r.Start(ctx, 1, svcSpec(1)))
			must(t, r.Stop(ctx, "service:probe", 1))
		}, ""},
		{"started and restarted (stopped, no floor)", func(t *testing.T, r *realServiceRig) {
			must(t, r.Start(ctx, 1, svcSpec(1)))
			must(t, r.Restart(ctx, "service:probe", 1, 1))
		}, ""},
		{"a boot that failed with its process proven down", func(t *testing.T, r *realServiceRig) {
			r.host.failBootAlive["probe"] = true
			if sc.CodeOf(r.Start(ctx, 1, svcSpec(1))) != sc.CodeBootFailed {
				t.Fatal("the boot did not fail as the test needs")
			}
		}, ""},
		{"a boot that failed before any process", func(t *testing.T, r *realServiceRig) {
			r.FailNextBoot("probe")
			_ = r.Start(ctx, 1, svcSpec(1))
		}, ""},
		{"running", func(t *testing.T, r *realServiceRig) {
			must(t, r.Start(ctx, 1, svcSpec(1)))
		}, "recorded running"},
		{"a boot that failed and could not be proven down (starting)", func(t *testing.T, r *realServiceRig) {
			r.host.failBootAlive["probe"] = true
			r.FailNextStop("probe")
			if sc.CodeOf(r.Start(ctx, 1, svcSpec(1))) != sc.CodeStarting {
				t.Fatal("the boot did not end unproven as the test needs")
			}
		}, "recorded starting"},
		{"a stop that could not be proven (still running)", func(t *testing.T, r *realServiceRig) {
			must(t, r.Start(ctx, 1, svcSpec(1)))
			r.FailNextStop("probe")
			if sc.CodeOf(r.Stop(ctx, "service:probe", 1)) == "" {
				t.Fatal("the stop was proven")
			}
		}, "recorded running"},
		{"a controller that died mid start (starting)", func(t *testing.T, r *realServiceRig) {
			r.DieMidStart(ctx, 1, svcSpec(1))
		}, "recorded starting"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig := newRealServiceRig(t, nil)
			c.drive(t, rig)
			names, err := ServiceTraces(stateBytes(t, rig))
			if c.want == "" {
				if err != nil || len(names) != 1 || names[0] != "probe" {
					t.Fatalf("names %v err %v: what the writer leaves for a stopped service must be tolerated", names, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("names %v err %v, want a refusal containing %q", names, err, c.want)
			}
		})
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestServiceTracesGoldenIsWhatTheWriterWrites(t *testing.T) {
	rig := newRealServiceRig(t, nil)
	must(t, rig.Start(context.Background(), 1, svcSpec(1)))
	must(t, rig.Stop(context.Background(), "service:probe", 1))
	got := stateBytes(t, rig)
	want, err := os.ReadFile(goldenStoppedState)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("the writer's state differs from %s; copy this into it after reading the change:\n%s", goldenStoppedState, got)
	}
}

// Mutations of the real stopped state: each must be refused.
func TestServiceTracesRefusesWhatTheWriterDoesNotWrite(t *testing.T) {
	ctx := context.Background()
	rig := newRealServiceRig(t, nil)
	must(t, rig.Start(ctx, 1, svcSpec(1)))
	must(t, rig.Stop(ctx, "service:probe", 1))
	base := string(stateBytes(t, rig))
	for name, mut := range map[string]func(string) string{
		"a host url on a stopped record": func(s string) string {
			return strings.Replace(s, `"phase":"stopped"`, `"phase":"stopped","host_url":"http://x"`, 1)
		},
		"phase upper case":          func(s string) string { return strings.Replace(s, `"phase":"stopped"`, `"phase":"Stopped"`, 1) },
		"phase empty":               func(s string) string { return strings.Replace(s, `"phase":"stopped"`, `"phase":""`, 1) },
		"phase running":             func(s string) string { return strings.Replace(s, `"phase":"stopped"`, `"phase":"running"`, 1) },
		"no service object":         func(s string) string { return strings.Replace(s, `"service":{`, `"servicex":{`, 1) },
		"an empty service object":   dropServiceBody,
		"a null record":             func(s string) string { return `{"vms":{"service-probe":null}}` },
		"the launch digest changed": func(s string) string { return strings.Replace(s, `"launch_digest":"`, `"launch_digest":"0`, 1) },
		"the kind removed":          func(s string) string { return strings.Replace(s, `"kind":"service"`, `"kind":""`, 1) },
		"the principal is a computer": func(s string) string {
			return strings.Replace(s, `"computer_id":"service:probe"`, `"computer_id":"c1"`, 1)
		},
		"the vm id differs": func(s string) string {
			return strings.Replace(s, `"vm_id":"service-probe"`, `"vm_id":"service-other"`, 1)
		},
		"the epoch key in the vm form": func(s string) string {
			return strings.Replace(s, `"epochs":{"service:probe"`, `"epochs":{"service-probe"`, 1)
		},
		"the floor key in another case": func(s string) string {
			return strings.Replace(s, `"stop_floor":{"service:probe"`, `"stop_floor":{"Service:probe"`, 1)
		},
		"a negative floor": func(s string) string {
			return strings.Replace(s, `"stop_floor":{"service:probe":1`, `"stop_floor":{"service:probe":-1`, 1)
		},
		"a binding to a computer": func(s string) string {
			return strings.Replace(s, `"bound":{"service-probe":"service:probe"`, `"bound":{"service-probe":"c1"`, 1)
		},
		"the document is null":     func(string) string { return `null` },
		"the document is an array": func(string) string { return `[]` },
		"the document is cut":      func(s string) string { return s[:len(s)/2] },
	} {
		got := mut(base)
		if got == base {
			t.Errorf("%s: the mutation changed nothing (the fixture drifted)", name)
			continue
		}
		if _, err := ServiceTraces([]byte(got)); err == nil {
			t.Errorf("%s: tolerated", name)
		}
	}
	if _, err := ServiceTraces([]byte(base)); err != nil {
		t.Fatalf("the unmutated state: %v", err)
	}
}

// A stopped record whose launch is out of bounds but whose digest matches
// (hand edited): refused, though the writer's consistency test alone admits it.
func TestServiceTracesRefusesAnInvalidLaunchWithAMatchingDigest(t *testing.T) {
	var st siteState
	if err := json.Unmarshal(readGolden(t, goldenStoppedState), &st); err != nil {
		t.Fatal(err)
	}
	rec := st.VMs["service-probe"]
	rec.Service.Launch.GuestPort = 0
	rec.Service.Digest = rec.Service.Launch.Digest()
	raw, _ := json.Marshal(st)
	if _, err := ServiceTraces(raw); err == nil {
		t.Fatal("an invalid launch with a matching digest was tolerated")
	}
}

func dropServiceBody(s string) string {
	i := strings.Index(s, `"service":{`)
	if i < 0 {
		return s
	}
	j := strings.Index(s[i:], "}}")
	if j < 0 {
		return s
	}
	return s[:i] + `"service":{}` + s[i+j+1:]
}

// A computer's state has no service trace; nor does the file the guard reads
// when a host never ran a service.
func TestServiceTracesOfAComputersState(t *testing.T) {
	names, err := ServiceTraces([]byte(`{"epochs":{"c1":3},"stop_floor":{"c1":1},"bound":{"vm-1":"c1"},"vms":{"vm-1":{"computer_id":"c1","vm_id":"vm-1","kind":"computer","phase":"running"},"vm-2":null}}`))
	if err != nil || len(names) != 0 {
		t.Fatalf("%v %v", names, err)
	}
}

// treeOf is every path under dir with its mode and content: what "deletes
// nothing" is measured against.
func treeOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if info.IsDir() {
			out[rel] = "dir " + info.Mode().String()
			return nil
		}
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		out[rel] = info.Mode().String() + " " + string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// S5b1 section 4: a home controller started beside a stopped service's
// directory, record, floor and binding (the state a site's own controller left)
// loads that state, deletes nothing, kills nothing and leaves every trace as it
// was: the host state loader and its image hold at boot, a later save, the
// reconcile, the retention orphan scan, and the process reaper. Each is run
// here; the registry is the real one, the state directory is the one the site's
// controller wrote.
func TestHomeBesideAStoppedServicesTracesDeletesAndKillsNothing(t *testing.T) {
	// every shape of trace the guard accepts: the full shape, a directory with
	// no record at all, and a record with no directory
	for _, shape := range []string{"directory and record", "a directory with no record", "a record with no directory"} {
		t.Run(shape, func(t *testing.T) {
			homeBesideTraces(t, shape)
		})
	}
}

func homeBesideTraces(t *testing.T, shape string) {
	ctx := context.Background()
	site := newRealServiceRig(t, nil)
	must(t, site.Start(ctx, 1, svcSpec(1)))
	must(t, site.Stop(ctx, "service:probe", 1))
	svcDir := filepath.Join(site.dir, "service-probe")
	if shape != "a record with no directory" {
		if err := os.MkdirAll(svcDir, 0o755); err != nil {
			t.Fatal(err)
		}
		// the stopped service's data image, and the leftovers a manager could keep
		for name, body := range map[string]string{"data.img": "disk", serviceWitnessFileForTest: `{"pid":1}`} {
			if err := os.WriteFile(filepath.Join(svcDir, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if shape == "a directory with no record" {
		// a computer's state only: the service's record, binding and floor are gone
		if err := os.WriteFile(site.state, []byte(`{"epochs":{"c1":1},"stop_floor":{},"bound":{"vm-1":"c1"},"vms":{}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := treeOf(t, site.dir)
	traced, err := ServiceTraces(stateBytes(t, site))
	if err != nil {
		t.Fatalf("the fixture is not a tolerated state: %v", err)
	}
	wantRecord := shape != "a directory with no record"
	if wantRecord != (len(traced) == 1) {
		t.Fatalf("traces %v for %q", traced, shape)
	}

	// home's own host controller, the production constructor, over that directory
	mgr := newProcessControlVMManager() // no live process: what the guard proved
	reg, now := hostCapacityRegistry(t, mgr)
	reg.SetPressureReclaimConfig(PressureReclaimConfig{StateDir: site.dir})
	hc, err := NewHomeHostController(reg, site.state, nil) // runs the image hold (HoldAll)
	if err != nil {
		t.Fatalf("home's host controller does not load a stopped service's state: %v", err)
	}
	if out := hc.Reconcile(); len(out) != 0 {
		t.Fatalf("reconcile has something to say about a tolerated trace: %v", out)
	}
	hc.mu.Lock()
	if wantRecord && (hc.st.VMs["service-probe"] == nil || hc.st.StopFloor["service:probe"] != 1 || hc.st.Bound["service-probe"] != "service:probe") {
		hc.mu.Unlock()
		t.Fatalf("the loader dropped a trace: %+v", hc.st)
	}
	if err := hc.saveLocked(); err != nil { // any later save carries the whole state
		hc.mu.Unlock()
		t.Fatal(err)
	}
	hc.mu.Unlock()
	if raw, err := os.ReadFile(site.state); err != nil {
		t.Fatal(err)
	} else if _, err := ServiceTraces(raw); err != nil {
		t.Fatalf("home's save left a state the guard no longer tolerates: %v", err)
	} else if wantRecord && !strings.Contains(string(raw), `"service-probe"`) {
		t.Fatal("home's save dropped the service's record")
	}

	// the reaper: no process, so it kills nothing; the retention orphan scan
	// names no service directory a candidate or a kept one
	for i := 0; i < 3; i++ {
		res := reg.ReconcileVMProcesses(ctx, allowAllRoutes)
		if res.Reaped != 0 || len(mgr.reaped) != 0 {
			t.Fatalf("the reaper acted: %+v %v", res, mgr.reaped)
		}
		*now = now.Add(time.Hour)
	}
	cands, kept, _, _, errs := retentionOrphanCandidates(RetentionPruneConfig{StateDir: site.dir, OrphanMinAge: 0}, map[string]bool{}, time.Now().Add(1000*time.Hour))
	if len(errs) != 0 {
		t.Fatalf("%v", errs)
	}
	for _, c := range cands {
		if strings.HasPrefix(c.VMID, "service-") {
			t.Fatalf("retention would delete %s", c.VMID)
		}
	}
	for _, k := range kept {
		if strings.HasPrefix(k.VMID, "service-") {
			t.Fatalf("retention considered %s", k.VMID)
		}
	}
	// pressure reclaim plans over the registry's ownerships only: no candidate is a service
	if c := reg.PressureReclaimPlan().Candidates; len(c) != 0 {
		t.Fatalf("pressure reclaim plans over %d candidates with no ownership at all: %+v", len(c), c)
	}
	// the two other walkers of the state directory, by name: the image hold
	// (HoldAll, run again) and the test-class scan's name filter
	if err := hc.images.HoldAll(); err != nil {
		t.Fatal(err)
	}
	if retentionStateDirName("service-probe") {
		t.Fatal("the retention scan's directory filter admits a service directory")
	}
	after := treeOf(t, site.dir)
	for p, v := range before {
		if p == filepath.Base(site.state) {
			continue // rewritten by the save above, byte-checked by ServiceTraces and the record check
		}
		if after[p] != v {
			t.Errorf("%s changed or went away", p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("%s appeared", p)
		}
	}
	if wantRecord && shape == "directory and record" {
		if string(stateBytes(t, site)) != string(readGolden(t, "../../cmd/vmctl/testdata/real-stopped-service-state.json")) {
			t.Error("home's save changed the real stopped state byte for byte")
		}
	}
}

func readGolden(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

const serviceWitnessFileForTest = "process.json"
