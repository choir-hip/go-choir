package servicecontract

import (
	"encoding/json"
	"strings"
	"testing"
)

// Failure list, ceiling file (I0.6): schema other than 1; an unknown or
// duplicate field; a budget with a zero or negative memory or disk or a
// negative minimum free disk; a service name that is not ServiceNameRE; a
// ceiling at 0 or above the I0.2 maxima; a reach outside revision 7 or a bad secret name (reach_r7_test.go); a missing file is
// the caller's "no service may start". Admission: a name not declared; vcpu,
// memory or disk above its ceiling; a sum over the budget (memory with the
// overhead, virtual disk), or free disk below the minimum after the start;
// the same name already running is replaced, not added.

const goodCeiling = `{"schema":1,"budget":{"mem_mib":1024,"disk_gib":16,"min_free_disk_gib":5,"min_free_mem_mib":100},"services":{"probe":{"image":"abcdfghijklmnpqrsvwxyz0123456789","max_vcpu":2,"max_mem_mib":512,"max_disk_gib":4}}}`

func TestDecodeCeiling(t *testing.T) {
	f, err := DecodeCeiling([]byte(goodCeiling))
	if err != nil {
		t.Fatal(err)
	}
	if f.Services["probe"].MaxMemMiB != 512 || f.Budget.MinFreeDiskGiB != 5 || f.Services["probe"].Image != goodImage || f.Budget.MinFreeMemMiB != 100 {
		t.Errorf("%+v", f)
	}
	// The fixture re-encodes byte for byte.
	if again, _ := json.Marshal(f); string(again) != goodCeiling {
		t.Errorf("re-encoded %s", again)
	}
	rep := func(old, new string) string {
		if !strings.Contains(goodCeiling, old) {
			t.Fatalf("fixture lacks %q", old)
		}
		return strings.Replace(goodCeiling, old, new, 1)
	}
	for why, doc := range map[string]string{
		"empty":            ``,
		"schema 2":         rep(`"schema":1`, `"schema":2`),
		"schema 0":         rep(`"schema":1`, `"schema":0`),
		"unknown field":    rep(`"schema":1,`, `"schema":1,"secrets":{},`),
		"duplicate field":  rep(`"schema":1,`, `"schema":1,"schema":1,`),
		"zero mem budget":  rep(`"mem_mib":1024`, `"mem_mib":0`),
		"neg disk budget":  rep(`"disk_gib":16`, `"disk_gib":-1`),
		"neg min free":     rep(`"min_free_disk_gib":5`, `"min_free_disk_gib":-1`),
		"neg min free mem": rep(`"min_free_mem_mib":100`, `"min_free_mem_mib":-1`),
		"bad name":         rep(`"probe"`, `"Probe"`),
		"path name":        rep(`"probe"`, `"../probe"`),
		"zero vcpu":        rep(`"max_vcpu":2`, `"max_vcpu":0`),
		"vcpu too high":    rep(`"max_vcpu":2`, `"max_vcpu":9`),
		"mem too high":     rep(`"max_mem_mib":512`, `"max_mem_mib":8193`),
		"mem too low":      rep(`"max_mem_mib":512`, `"max_mem_mib":127`),
		"disk too high":    rep(`"max_disk_gib":4`, `"max_disk_gib":257`),
		"reach unknown":    rep(`"max_disk_gib":4`, `"max_disk_gib":4,"reach":{"host_ports":[1]}`),
		"no image":         rep(`"image":"`+goodImage+`",`, ``),
		"bad image":        rep(goodImage, `../etc/passwd`),
		"trailing":         goodCeiling + `{}`,
		"array":            `[]`,
	} {
		if _, err := DecodeCeiling([]byte(doc)); err == nil {
			t.Errorf("%s: accepted", why)
		}
	}
}

func TestCeilingAllows(t *testing.T) {
	f, _ := DecodeCeiling([]byte(goodCeiling))
	l := ServiceLaunch{Name: "probe", ImageID: goodImage, VCPU: 2, MemMiB: 512, DiskGiB: 4, GuestPort: 8085}
	if err := f.Allows(l); err != nil {
		t.Fatal(err)
	}
	for why, c := range map[string]struct {
		mut  func(*ServiceLaunch)
		code string
	}{
		"not declared": {func(l *ServiceLaunch) { l.Name = "other" }, CodeServiceNotDeclared},
		"other image":  {func(l *ServiceLaunch) { l.ImageID = "b" + goodImage[1:] }, CodeImageNotCurrent},
		"empty image":  {func(l *ServiceLaunch) { l.ImageID = "" }, CodeImageNotCurrent},
		"vcpu":         {func(l *ServiceLaunch) { l.VCPU = 3 }, CodeServiceCeilingExceeded},
		"mem":          {func(l *ServiceLaunch) { l.MemMiB = 513 }, CodeServiceCeilingExceeded},
		"disk":         {func(l *ServiceLaunch) { l.DiskGiB = 5 }, CodeServiceCeilingExceeded},
		"bad name":     {func(l *ServiceLaunch) { l.Name = "../x" }, CodeInvalidLaunch},
	} {
		x := l
		c.mut(&x)
		if got := CodeOf(f.Allows(x)); got != c.code {
			t.Errorf("%s: %q, want %q", why, got, c.code)
		}
	}
	var nilFile *ServiceCeilingFile
	if CodeOf(nilFile.Allows(l)) != CodeServiceNotDeclared {
		t.Error("no ceiling file: no service may start")
	}
}

func entry(l ServiceLaunch, phase, live string) BudgetEntry {
	return BudgetEntry{Launch: l, Phase: phase, Live: live}
}

func TestLedger(t *testing.T) {
	mk := func(name string, mem, disk int) ServiceLaunch {
		return ServiceLaunch{Name: name, ImageID: goodImage, VCPU: 1, MemMiB: mem, DiskGiB: disk, GuestPort: 8085}
	}
	for _, c := range []struct {
		why      string
		e        BudgetEntry
		resident bool
	}{
		{"starting is the reservation, whatever the liveness", entry(mk("a1", 256, 1), PhaseStarting, LiveDown), true},
		{"running and up", entry(mk("a1", 256, 1), PhaseRunning, LiveUp), true},
		{"running and untracked is not proven down", entry(mk("a1", 256, 1), PhaseRunning, LiveUntracked), true},
		{"running and unknown is not proven down", entry(mk("a1", 256, 1), PhaseRunning, LiveUnknown), true},
		{"running and proven down (a crash) charges no memory", entry(mk("a1", 256, 1), PhaseRunning, LiveDown), false},
		{"stopped charges no memory", entry(mk("a1", 256, 1), PhaseStopped, LiveDown), false},
	} {
		mem, disk := Ledger([]BudgetEntry{c.e})
		wantMem := 0
		if c.resident {
			wantMem = Charge(c.e.Launch)
		}
		if c.e.Resident() != c.resident || mem != wantMem || disk != 1 {
			t.Errorf("%s: resident=%v mem=%d disk=%d", c.why, c.e.Resident(), mem, disk)
		}
	}
}

func TestBudgetAdmit(t *testing.T) {
	b := ServiceBudget{MemMiB: 1024, DiskGiB: 10, MinFreeDiskGiB: 5, MinFreeMemMiB: 100}
	mk := func(name string, mem, disk int) ServiceLaunch {
		return ServiceLaunch{Name: name, ImageID: goodImage, VCPU: 1, MemMiB: mem, DiskGiB: disk, GuestPort: 8085}
	}
	run := func(l ServiceLaunch) BudgetEntry { return entry(l, PhaseRunning, LiveUp) }
	start := func(l ServiceLaunch) BudgetEntry { return entry(l, PhaseStarting, LiveDown) }
	const plenty = 100000
	a := mk("aa", 256, 2)
	if err := b.Admit(nil, a, 100, plenty, true); err != nil {
		t.Fatal(err)
	}
	// 256+64 running, 704+64 new = 1088 > 1024.
	if CodeOf(b.Admit([]BudgetEntry{run(a)}, mk("bb", 704, 1), 100, plenty, true)) != CodeServiceBudget {
		t.Error("memory overhead must be counted")
	}
	// 256+64 + 640+64 = 1024 fits exactly.
	if err := b.Admit([]BudgetEntry{run(a)}, mk("bb", 640, 1), 100, plenty, true); err != nil {
		t.Errorf("exact fit: %v", err)
	}
	if CodeOf(b.Admit([]BudgetEntry{run(a)}, mk("bb", 128, 9), 100, plenty, true)) != CodeServiceBudget {
		t.Error("virtual disk over the budget")
	}
	if err := b.Admit([]BudgetEntry{run(a)}, mk("bb", 128, 8), 100, plenty, true); err != nil {
		t.Errorf("disk exact fit: %v", err)
	}
	// Free disk counts only NEW allocation: a first boot of 2 GiB needs 5+2 free;
	// a boot of an existing image needs 5.
	if CodeOf(b.Admit(nil, a, 6, plenty, true)) != CodeServiceBudget || b.Admit(nil, a, 7, plenty, true) != nil {
		t.Error("a first boot subtracts its image from free disk")
	}
	if b.Admit([]BudgetEntry{entry(a, PhaseStopped, LiveDown)}, a, 5, plenty, false) != nil {
		t.Error("a boot of an existing image allocates nothing: the boundary restart must pass")
	}
	if CodeOf(b.Admit([]BudgetEntry{entry(a, PhaseStopped, LiveDown)}, a, 4, plenty, false)) != CodeServiceBudget {
		t.Error("free disk below the minimum is refused even with no new allocation")
	}
	// The same name is replaced, not counted twice.
	if err := b.Admit([]BudgetEntry{run(mk("aa", 640, 8))}, mk("aa", 640, 8), 100, plenty, false); err != nil {
		t.Errorf("restart of the same name: %v", err)
	}
	if CodeOf(b.Admit(nil, a, -1, plenty, true)) != CodeServiceBudget || CodeOf(b.Admit(nil, a, 100, -1, true)) != CodeServiceBudget {
		t.Error("an unknown reading is a refusal")
	}
	// MemAvailable floor: 100 + 320 = 420 needed; 419 refused, 420 passes.
	if CodeOf(b.Admit(nil, a, 100, 419, true)) != CodeServiceBudget || b.Admit(nil, a, 100, 420, true) != nil {
		t.Error("MemAvailable floor")
	}
	// Another STARTING service's charge is not yet resident: it is added to the
	// need, a running one's is not.
	other := mk("bb", 256, 1)
	if CodeOf(b.Admit([]BudgetEntry{start(other)}, a, 100, 420+320-1, true)) != CodeServiceBudget || b.Admit([]BudgetEntry{start(other)}, a, 100, 420+320, true) != nil {
		t.Error("a starting service's charge counts against MemAvailable")
	}
	if b.Admit([]BudgetEntry{run(other)}, a, 100, 420, true) != nil {
		t.Error("a running service's charge is already out of MemAvailable")
	}
}

func TestBudgetCountsStoppedAndCrashedDisksNotMemory(t *testing.T) {
	b := ServiceBudget{MemMiB: 1024, DiskGiB: 10}
	mk := func(name string, mem, disk int) ServiceLaunch {
		return ServiceLaunch{Name: name, ImageID: goodImage, VCPU: 1, MemMiB: mem, DiskGiB: disk, GuestPort: 8085}
	}
	for _, e := range []BudgetEntry{entry(mk("old", 1000, 8), PhaseStopped, LiveDown), entry(mk("old", 1000, 8), PhaseRunning, LiveDown)} {
		if err := b.Admit([]BudgetEntry{e}, mk("new", 900, 2), 100, 100000, true); err != nil {
			t.Errorf("%s/%s: its memory must not count: %v", e.Phase, e.Live, err)
		}
		if CodeOf(b.Admit([]BudgetEntry{e}, mk("new", 128, 3), 100, 100000, true)) != CodeServiceBudget {
			t.Errorf("%s/%s: its disk must count", e.Phase, e.Live)
		}
		if err := b.Admit([]BudgetEntry{e}, mk("old", 128, 8), 100, 100000, false); err != nil {
			t.Errorf("a boot of the same name replaces its own entry: %v", err)
		}
	}
}
