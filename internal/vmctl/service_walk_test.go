package vmctl

import (
	"context"
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"testing"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Seeded random walks over the fake site (build plan revision 5). They check,
// after EVERY step, properties no list of cases can:
//
//	LEDGER      used memory == the sum, over records with phase starting or
//	            (running and not proven down), of the charge; used disk == the sum
//	            of every record's DiskGiB; free disk == its start minus the disk of
//	            every image ever created; a refused request, a status read and a
//	            controller restart change none of them.
//	RECORDS     a record exists exactly when its image does (learned from outcomes,
//	            not from the records); a record is never deleted; its boot and
//	            placement epoch, the obeyed epoch and the floor never fall;
//	            a name has at most one record; a boot is never accepted while a
//	            process is not proven down (doubleRuns == 0).
//	STATUS      Running == (phase running and liveness up); Healthy == Running.
//	LIVENESS    from EVERY reachable state, on a copy of the site with transient
//	            faults cleared, the supervisor's recovery (restart then start, or,
//	            under a floor, remove then re-add at the next epoch then start)
//	            ends with the service running, unless the budget is genuinely
//	            exceeded by OTHER records (computed independently here).
//
// Every operation outcome must be success or a typed refusal.

type walk struct {
	t       *testing.T
	f       *FakeServiceEndpoint
	rng     *rand.Rand
	epoch   map[string]int64 // the placement row's epoch
	disk    map[string]int   // the size each service's image will have (fixed at first use)
	freeAt0 int
	counts  map[string]int
	prev    map[string]walkRec
	img     map[string]bool // an image exists, learned from OUTCOMES only (an accepted boot), never from the records
	steps   int
	trace   []string
}

type walkRec struct {
	boot, obeyed, floor, epoch int64
}

var walkNames = []string{"probe", "second"}

func newWalk(t *testing.T, seed int64) *walk {
	cfg := ServiceCaseSite()
	cfg.FreeDiskGiB = 8 // 5 (the floor) + the 3 GiB of both images: the boundary is reachable
	w := &walk{t: t, f: NewFakeServiceEndpoint(cfg), rng: rand.New(rand.NewSource(seed)), epoch: map[string]int64{"probe": 1, "second": 1},
		disk: map[string]int{"probe": 1 + int(seed%2), "second": 2 - int(seed%2)}, freeAt0: cfg.FreeDiskGiB, counts: map[string]int{}, prev: map[string]walkRec{}, img: map[string]bool{}}
	return w
}

func (w *walk) launch(name string, memIdx int) sc.ServiceLaunch {
	mems := []int{128, 256, 512}
	img := caseImageProbe
	w.f.mu.Lock()
	img = w.f.cfg.Ceiling.Services[name].Image
	if r := w.f.recs[name]; r != nil && memIdx < 0 {
		mems = []int{r.launch.MemMiB}
		memIdx = 0
	}
	w.f.mu.Unlock()
	if memIdx < 0 {
		memIdx = 1
	}
	return sc.ServiceLaunch{Name: name, ImageID: img, VCPU: 1, MemMiB: mems[memIdx%len(mems)], DiskGiB: w.disk[name], GuestPort: 8085}
}

func (w *walk) rec(name string) (walkRec, string, string, bool) {
	w.f.mu.Lock()
	defer w.f.mu.Unlock()
	r := w.f.recs[name]
	if r == nil {
		return walkRec{}, "", "", false
	}
	return walkRec{boot: r.boot}, r.phase, r.live, true
}

func (w *walk) ledger() (mem, disk int) {
	w.f.mu.Lock()
	defer w.f.mu.Unlock()
	for _, r := range w.f.recs {
		disk += r.launch.DiskGiB
		if r.phase == sc.PhaseStarting || (r.phase == sc.PhaseRunning && r.live != sc.LiveDown) {
			mem += r.launch.MemMiB + sc.ServiceVMMOverheadMiB
		}
	}
	return
}

func (w *walk) step() {
	ctx := context.Background()
	name := walkNames[w.rng.Intn(len(walkNames))]
	id := sc.ServiceIDPrefix + name
	E := w.epoch[name]
	bootN, phase, _, has := w.rec(name)
	b := bootN.boot
	memBefore, diskBefore := w.ledger()
	var desc string
	var err error
	op := w.rng.Intn(21)
	if !has {
		switch w.rng.Intn(5) {
		case 0, 1:
			op = 11 // many first records are born in a controller that dies mid-start
		case 2:
			op = 20 // and some first boots meet an image that cannot be created
		case 3:
			op = 0 // a plain first start
		}
	}
	if has && phase == sc.PhaseStarting {
		switch w.rng.Intn(3) {
		case 0:
			op = 10 // the process becomes visible but untracked...
		case 1:
			op = 0 // ...and a start arrives while the record says starting
		}
	}
	switch op {
	case 0, 1, 2: // a plain start, with a boot epoch that sometimes does not rise
		boot := b + 1
		if w.rng.Intn(4) == 0 && b > 0 {
			boot = b
		}
		l := w.launch(name, w.rng.Intn(3))
		if name == "probe" && w.rng.Intn(6) == 0 { // home names the image the site no longer (or not yet) names
			l.ImageID = map[string]string{caseImageProbe: caseImageProbe2, caseImageProbe2: caseImageProbe}[l.ImageID]
		}
		desc = fmt.Sprintf("start %s e%d b%d", name, E, boot)
		err = w.f.Start(ctx, E, sc.ServiceStartSpec{Launch: l, BootEpoch: boot})
	case 3, 4: // a restart start
		repl := b
		if w.rng.Intn(5) == 0 {
			repl = b + 1
		}
		if repl < 1 {
			repl = 1
		}
		desc = fmt.Sprintf("restart-start %s e%d b%d repl%d", name, E, repl+1, repl)
		err = w.f.Start(ctx, E, sc.ServiceStartSpec{Launch: w.launch(name, -1+w.rng.Intn(2)*2), BootEpoch: repl + 1, Restart: true, ReplacesBootEpoch: repl})
	case 5, 6: // service_restart
		bb := b
		if w.rng.Intn(5) == 0 {
			bb = b + 3
		}
		if bb < 1 {
			bb = 1
		}
		desc = fmt.Sprintf("restart %s e%d b%d", name, E, bb)
		err = w.f.Restart(ctx, id, E, bb)
	case 7, 8: // stop (a removal's stop, or an operator's)
		desc = fmt.Sprintf("stop %s e%d", name, E)
		err = w.f.Stop(ctx, id, E)
	case 9: // crash
		desc = "crash " + name
		w.f.Crash(name)
	case 10: // liveness the site reads
		live := []string{sc.LiveUntracked, sc.LiveUnknown, sc.LiveDown, sc.LiveUp}[w.rng.Intn(4)]
		if live == sc.LiveUp && phase != sc.PhaseRunning {
			live = sc.LiveDown
		}
		desc = fmt.Sprintf("live %s %s", name, live)
		w.f.SetLive(name, live)
	case 11: // the controller dies mid-start (only where a first boot would happen)
		if !has {
			desc = fmt.Sprintf("die_mid_start %s e%d", name, E)
			w.f.DieMidStart(ctx, E, sc.ServiceStartSpec{Launch: w.launch(name, 1), BootEpoch: 1})
		}
	case 12:
		desc = "fail_next_boot " + name
		w.f.FailNextBoot(name)
	case 13:
		desc = "fail_next_stop " + name
		w.f.FailNextStop(name)
	case 14: // a deploy reaches the site: the probe's current image changes
		img := []string{caseImageProbe, caseImageProbe2}[w.rng.Intn(2)]
		desc = "ceiling_image probe " + img[:1]
		w.f.SetCeilingImage("probe", img)
	case 15: // a catalog removal and re-add: the row's epoch rises, then a plain start
		w.epoch[name] = E + 1
		E++
		desc = fmt.Sprintf("revive %s e%d", name, E)
		err = w.f.Start(ctx, E, sc.ServiceStartSpec{Launch: w.launch(name, 0), BootEpoch: b + 1})
	case 16: // the supervisor holds a down service: one idempotent record-epoch restart
		desc = fmt.Sprintf("hold %s e%d b%d", name, E, b)
		if has {
			err = w.f.Restart(ctx, id, E, b)
		}
	case 17: // a status read
		desc = fmt.Sprintf("status %s e%d", name, E)
		_, err = w.f.Status(ctx, id, E)
	case 18: // the host's readings move
		w.f.mu.Lock()
		w.f.cfg.MemAvailableMiB = []int{100000, 1500, 450, 330}[w.rng.Intn(4)]
		w.f.mu.Unlock()
		desc = "memavail"
	case 20:
		desc = "fail_next_image " + name
		w.f.FailNextImageCreate(name)
	case 19: // a controller restart: durable state is unchanged, in-flight hooks are gone
		w.f.mu.Lock()
		w.f.failBoot, w.f.failStop = map[string]bool{}, map[string]bool{}
		w.f.mu.Unlock()
		desc = "controller restart"
	}
	if desc == "" {
		return
	}
	w.steps++
	w.trace = append(w.trace, desc)
	code := sc.CodeOf(err)
	w.counts[code]++
	// An image is created exactly by an accepted first boot (success, or boot_failed
	// after the image exists) or by a controller that died mid-start.
	bootOp := op <= 4 || op == 15
	if (bootOp && (code == "" || code == sc.CodeBootFailed) || op == 11 && !has) && !w.img[name] {
		w.img[name] = true
	}
	if err != nil && code == "" {
		w.fail("untyped error from %q: %v", desc, err)
	}
	memAfter, diskAfter := w.ledger()
	// A refusal other than boot_failed changes no ledger figure; a status read and a
	// controller restart never do.
	if (err != nil && code != sc.CodeBootFailed) || op == 17 || op == 19 || op == 18 {
		if memAfter != memBefore || diskAfter != diskBefore {
			w.fail("%q (%s): the ledger moved on a request that changed nothing: mem %d->%d disk %d->%d", desc, code, memBefore, memAfter, diskBefore, diskAfter)
		}
	}
	w.check(desc)
}

func (w *walk) fail(format string, args ...any) {
	w.t.Helper()
	tail := w.trace
	if len(tail) > 25 {
		tail = tail[len(tail)-25:]
	}
	w.t.Fatalf("step %d: %s\nlast steps:\n  %s", w.steps, fmt.Sprintf(format, args...), strings.Join(tail, "\n  "))
}

func (w *walk) check(desc string) {
	f := w.f
	f.mu.Lock()
	// LEDGER
	var wantMem, wantDisk int
	for n, r := range f.recs {
		wantDisk += r.launch.DiskGiB
		if r.diskGiB != r.launch.DiskGiB {
			f.mu.Unlock()
			w.fail("%s: %s's image is %d GiB but its launch says %d", desc, n, r.diskGiB, r.launch.DiskGiB)
		}
		if r.phase == sc.PhaseStarting || (r.phase == sc.PhaseRunning && r.live != sc.LiveDown) {
			wantMem += r.launch.MemMiB + sc.ServiceVMMOverheadMiB
		}
		switch r.phase {
		case sc.PhaseStarting, sc.PhaseRunning, sc.PhaseStopped:
		default:
			f.mu.Unlock()
			w.fail("%s: %s has phase %q", desc, n, r.phase)
		}
	}
	view := f.budgetViewLocked()
	free := f.cfg.FreeDiskGiB
	for _, n := range walkNames {
		if (f.recs[n] != nil) != w.img[n] {
			f.mu.Unlock()
			w.fail("%s: %s has a record %v but an image %v (a record exists exactly when its image does)", desc, n, f.recs[n] != nil, w.img[n])
		}
	}
	modelAlloc := 0
	for n, ok := range w.img {
		if ok {
			modelAlloc += w.disk[n]
		}
	}
	doubles := f.doubleRuns
	cur := map[string]walkRec{}
	for _, n := range walkNames {
		rec := walkRec{obeyed: f.obeyed[n], floor: f.floors[n]}
		if r := f.recs[n]; r != nil {
			rec.boot, rec.epoch = r.boot, r.epoch
		}
		cur[n] = rec
	}
	f.mu.Unlock()
	if view.MemMiBUsed != wantMem || view.DiskGiBUsed != wantDisk {
		w.fail("%s: the status view says %d MiB %d GiB, the ledger says %d MiB %d GiB", desc, view.MemMiBUsed, view.DiskGiBUsed, wantMem, wantDisk)
	}
	if free != w.freeAt0-modelAlloc {
		w.fail("%s: free disk is %d, expected %d (start %d less %d GiB of images created by accepted boots)", desc, free, w.freeAt0-modelAlloc, w.freeAt0, modelAlloc)
	}
	if doubles != 0 {
		w.fail("%s: a boot was accepted while a process was not proven down", desc)
	}
	for n, c := range cur {
		p := w.prev[n]
		if c.boot < p.boot || c.obeyed < p.obeyed || c.floor < p.floor || c.epoch < p.epoch {
			w.fail("%s: %s went backwards: %+v -> %+v", desc, n, p, c)
		}
		w.prev[n] = c
	}
	// STATUS
	for _, n := range walkNames {
		st, err := f.Status(context.Background(), sc.ServiceIDPrefix+n, w.epoch[n])
		if err != nil {
			w.fail("%s: status of %s: %v", desc, n, err)
		}
		_, phase, live, has := w.rec(n)
		if st.Running != (has && phase == sc.PhaseRunning && live == sc.LiveUp) || st.Healthy != st.Running {
			w.fail("%s: %s status running=%v healthy=%v with phase %q live %q", desc, n, st.Running, st.Healthy, phase, live)
		}
	}
	// LIVENESS
	for _, n := range walkNames {
		w.recover(desc, n)
	}
}

// clone copies the site (records, floors, hooks cleared) for a recovery attempt.
func (w *walk) clone() *FakeServiceEndpoint {
	f := w.f
	f.mu.Lock()
	defer f.mu.Unlock()
	cfg := f.cfg
	ceil := *cfg.Ceiling
	ceil.Services = map[string]sc.ServiceCeiling{}
	for k, v := range cfg.Ceiling.Services {
		ceil.Services[k] = v
	}
	cfg.Ceiling = &ceil
	c := NewFakeServiceEndpoint(cfg)
	for k, v := range f.recs {
		r := *v
		c.recs[k] = &r
	}
	for k, v := range f.floors {
		c.floors[k] = v
	}
	for k, v := range f.obeyed {
		c.obeyed[k] = v
	}
	for k, v := range f.ghosts {
		c.ghosts[k] = v
	}
	return c
}

// recover runs the supervisor's recovery on a copy and requires the service to
// run, unless the budget is genuinely exceeded by OTHER records.
func (w *walk) recover(desc, name string) {
	_, phase, _, has := w.rec(name)
	if !has {
		return
	}
	ctx := context.Background()
	c := w.clone()
	id := sc.ServiceIDPrefix + name
	E := w.epoch[name]
	if r := c.recs[name]; r.live == sc.LiveUnknown { // the process table becomes readable again
		if phase == sc.PhaseRunning {
			r.live = sc.LiveUp
		} else {
			r.live = sc.LiveDown
		}
	}
	rec := c.recs[name]
	l := rec.launch
	l.ImageID = c.cfg.Ceiling.Services[name].Image
	st, err := c.Status(ctx, id, E)
	if err != nil {
		w.fail("%s: recovery status of %s: %v", desc, name, err)
	}
	if st.Running {
		return
	}
	var serr error
	boot := rec.boot
	revive := st.StoppedAt >= E
	if !revive {
		if rerr := c.Restart(ctx, id, E, boot); rerr != nil {
			if sc.CodeOf(rerr) != sc.CodeNotProvenDown {
				w.fail("%s: recovery restart of %s refused: %v", desc, name, rerr)
			}
			// a process the site cannot place: the stop kills it and leaves a floor
			if e := c.Stop(ctx, id, E); e != nil {
				w.fail("%s: recovery stop of %s refused: %v", desc, name, e)
			}
			revive = true
		}
	}
	if revive {
		// remove (the stop: idempotent when down at this floor, kills a process the
		// record does not know), then re-add at the next epoch
		if e := c.Stop(ctx, id, E); e != nil {
			w.fail("%s: recovery stop of %s refused: %v", desc, name, e)
		}
		E++
		serr = c.Start(ctx, E, sc.ServiceStartSpec{Launch: l, BootEpoch: boot + 1})
	} else {
		serr = c.Start(ctx, E, sc.ServiceStartSpec{Launch: l, BootEpoch: boot + 1, Restart: true, ReplacesBootEpoch: boot})
	}
	if serr == nil {
		return
	}
	if sc.CodeOf(serr) == sc.CodeServiceBudget && w.genuinelyExceeded(c, name, l) {
		w.counts["recovery_budget_genuine"]++
		return
	}
	w.fail("%s: %s cannot be recovered (phase %q, floor %d, epoch %d): %v", desc, name, phase, st.StoppedAt, E, serr)
}

// genuinelyExceeded recomputes, independently of Admit, whether the OTHER
// records alone make the start impossible.
func (w *walk) genuinelyExceeded(c *FakeServiceEndpoint, name string, l sc.ServiceLaunch) bool {
	b := c.cfg.Ceiling.Budget
	var memOthers, diskOthers, startingOthers int
	var names []string
	for n := range c.recs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if n == name {
			continue
		}
		r := c.recs[n]
		diskOthers += r.launch.DiskGiB
		if r.phase == sc.PhaseStarting || (r.phase == sc.PhaseRunning && r.live != sc.LiveDown) {
			memOthers += r.launch.MemMiB + sc.ServiceVMMOverheadMiB
		}
		if r.phase == sc.PhaseStarting {
			startingOthers += r.launch.MemMiB + sc.ServiceVMMOverheadMiB
		}
	}
	charge := l.MemMiB + sc.ServiceVMMOverheadMiB
	return memOthers+charge > b.MemMiB || diskOthers+l.DiskGiB > b.DiskGiB ||
		c.cfg.MemAvailableMiB < b.MinFreeMemMiB+charge+startingOthers || c.cfg.FreeDiskGiB < b.MinFreeDiskGiB
}

func TestRandomWalksOverTheFakeSite(t *testing.T) {
	total := map[string]int{}
	for seed := int64(1); seed <= 12; seed++ {
		w := newWalk(t, seed)
		for i := 0; i < 2500; i++ {
			w.step()
		}
		for k, v := range w.counts {
			total[k] += v
		}
	}
	keys := make([]string, 0, len(total))
	for k := range total {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for _, k := range keys {
		name := k
		if name == "" {
			name = "ok"
		}
		fmt.Fprintf(&sb, " %s=%d", name, total[k])
	}
	t.Logf("outcomes over 12 seeds:%s", sb.String())
	// The walk must actually reach the interesting codes, or it proves little.
	for _, code := range []string{"", sc.CodeBootFailed, sc.CodeBelowStopFloor, sc.CodeAlreadyRunning, sc.CodeRestartRequired, sc.CodeStarting,
		sc.CodeNotProvenDown, sc.CodeNothingToRestart, sc.CodeServiceBudget, sc.CodeStaleEpoch, sc.CodeBootEpochHeld, sc.CodeImageNotCurrent, sc.CodeImageCreateFailed} {
		if total[code] == 0 {
			t.Errorf("the walk never produced %q", code)
		}
	}
}
