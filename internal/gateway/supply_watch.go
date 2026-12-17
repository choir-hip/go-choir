package gateway

import (
	"context"
	"errors"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/modelcatalog"
	"github.com/yusefmosiah/go-choir/internal/provider"
)

// The supply watch says, in one journal line, that a catalogued model has
// answered nothing but refusals for a while. It is visibility, never a limit or a
// switch: it observes the answer a call already got and changes none of
// them, no routing, no cap, no schedule (owner, 2026-11-10: no limits on our
// own model calls; docs/problems/the-paper-changed-models-silently-for-21-hours-2026-12-08.md).
//
// Why here: the gateway sees every refusal and every success of a model,
// including the calls its open breaker answers without dialling; the host
// alert sweep (scripts/node-b-host-alerts) reads the line. On 2026-12-08 the
// lead of the default pool refused for 21 hours and nothing said so.

const (
	// supplyDownAfter is how long a catalogued model must have refused every
	// call, with calls coming in, before the first line. 15 minutes is three of
	// the default pool's first breaker cooldowns (5 minutes doubling), so a quota
	// that clears at its first or second probe never alerts, and the 2026-12-08
	// refusal (05:26:27) would have been named by 05:45.
	supplyDownAfter = 15 * time.Minute
	// supplyDownEvery is how often the line repeats while the sequence goes
	// on, so the sweep's 10-minute read always holds one and the volume is 12
	// lines an hour at most per lead model.
	supplyDownEvery = 5 * time.Minute
	// supplyUnreportedExpiry drops a sequence that was NEVER reported (no DOWN
	// line, no trip) when its last refusal is older than this and a new refusal
	// arrives: two isolated refusals a week apart are not "no success for a week".
	// A reported sequence is never ended by silence. 24 hours is safe against the
	// holds: a dead model that is probed at all is probed within one hold of the
	// last refusal, a hold being at most 6 hours for a failure (a provider-named
	// quota reset can be longer than 24 hours, see below); the probe that follows 15 minutes of sequence
	// writes a DOWN line and the sequence is reported from then on. A probe that
	// comes after more than a day (a provider-named reset days away) restarts the
	// sequence, and it writes no line until that sequence has itself lasted 15
	// minutes: a model held for longer than a day by its provider's own reset is
	// NOT reported by this watch until it is probed twice in 15 minutes (residual,
	// docs/changes/2026-12-09-model-supply-alerts.md).
	supplyUnreportedExpiry = 24 * time.Hour
)

// supplyState is one catalogued model's open sequence: refusals since its last
// success. It ends ONLY on a success of that model, never on silence: a computer
// holds a refused model for as long as six hours (or to a provider-named reset
// that may be later still) and probes it once, so no silence window is longer than
// every hold. A gateway restart loses it: the next refusal starts a new sequence,
// and a success with no sequence writes nothing.
type supplyState struct {
	since       time.Time // first refusal (or trip) of this sequence
	lastRefusal time.Time
	refusals    int
	lastLine    time.Time
	wrote       bool // the sequence crossed the down threshold (a SUPPLY-MODEL-DOWN line was written when it alerts)
	tripped     bool // a SUPPLY-BREAKER-TRIP line was written
}

// poolState is one model pool's open all-down period.
type poolState struct {
	since time.Time
}

type supplyWatch struct {
	// catalog is every catalogued "provider/model" and, as information only,
	// the pools that list it ("default:lead", "default:fallback"). It is read
	// only after construction, so it is the bound on the watch's memory: a
	// model name a caller makes up is not tracked.
	catalog map[string][]string
	// pools is each pool's ordered (sorted) member keys, derived from catalog.
	pools map[string][]string
	now   func() time.Time
	logf  func(string, ...any)

	mu          sync.Mutex
	state       map[string]*supplyState
	lastSuccess map[string]time.Time
	// upDone is each catalogued model whose first success since this process
	// started has been written as an UP line (bounded by the catalogue).
	upDone map[string]bool
	// poolDown is each pool with every member refusing long enough to be down.
	poolDown map[string]*poolState
	// poolUpDone is each pool whose first healthy success since this process
	// started has been written as a SUPPLY-POOL-UP line (bounded by pools).
	poolUpDone map[string]bool
	// uncatalogued counts breaker trips of models not in the catalog, per
	// provider (a fixed set), and when the last line for it was written.
	uncatalogued     map[string]int
	uncataloguedLine map[string]time.Time
	// lineTail is, per catalogued model or pool, the done channel of the newest
	// line decided and not yet known to be written (see ticket). Bounded by the catalogue.
	lineTail map[string]chan struct{}
}

// ticket orders one model's journal lines as its decisions were made. Call it
// under w.mu, in the same critical section that decides the line; the returned
// function, called AFTER w.mu is released, waits until every earlier line of the
// same model is written, writes this one, and lets the next go. It waits only for
// the writes of this model's own earlier lines (no other model, no w.mu), so a slow
// journal delays at most the calls that themselves write a line or follow one of
// this model. Without it a success deciding just after a refusal's DOWN line could
// write its UP line first, and a healthy model would stay "down" in the sweep.
func (w *supplyWatch) ticket(key string) func(write func()) {
	prev := w.lineTail[key]
	done := make(chan struct{})
	w.lineTail[key] = done
	return func(write func()) {
		defer close(done)
		if prev != nil {
			<-prev
		}
		write()
	}
}

// supplyCatalogFromCatalog is every catalogued provider/model: each pool
// member and each supported model. A model's pools say, as information only,
// whether a pool lists it as its lead (first non-fallback member), another
// member or a fallback. The gateway cannot see which pool a call came from, so
// the watch is keyed by model and needs no notion of lead: a computer's own
// policy may make any catalogued model its lead.
func supplyCatalogFromCatalog() map[string][]string {
	out := map[string][]string{}
	for _, m := range modelcatalog.SupportedModels() {
		out[m.Provider+"/"+strings.TrimSpace(m.ID)] = nil
	}
	pools := modelcatalog.Pools()
	names := make([]string, 0, len(pools))
	for n := range pools {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		leadSeen := false
		for _, m := range pools[name] {
			role := "member"
			switch {
			case m.FallbackOnly:
				role = "fallback"
			case !leadSeen:
				role, leadSeen = "lead", true
			}
			k := m.Provider + "/" + strings.TrimSpace(m.Model)
			out[k] = append(out[k], name+":"+role)
		}
	}
	return out
}

func supplyPoolsFromCatalog(catalog map[string][]string) map[string][]string {
	out := map[string][]string{}
	for key, labels := range catalog {
		seen := map[string]bool{}
		for _, label := range labels {
			i := strings.LastIndexByte(label, ':')
			if i <= 0 {
				continue
			}
			pool := label[:i]
			if seen[pool] {
				continue
			}
			seen[pool] = true
			out[pool] = append(out[pool], key)
		}
	}
	for name := range out {
		sort.Strings(out[name])
	}
	return out
}

// supplyModelAlerts reports whether one model's own down incident should be
// written. Free models (:free / -free) flap constantly and are only reported
// when an entire pool has no healthy model; a model the catalogue lists only
// as a fallback in every pool is also pool-level only. Any paid primary model
// (and any catalogued paid model in no pool) still alerts on its own.
func supplyModelAlerts(pools []string, model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if strings.HasSuffix(m, ":free") || strings.HasSuffix(m, "-free") {
		return false
	}
	if len(pools) == 0 {
		return true
	}
	for _, label := range pools {
		role := label
		if i := strings.LastIndexByte(label, ':'); i >= 0 {
			role = label[i+1:]
		}
		if role != "fallback" {
			return true
		}
	}
	return false
}

func (w *supplyWatch) modelAlerts(key string) bool {
	pools, ok := w.catalog[key]
	if !ok {
		return false
	}
	model := key
	if i := strings.IndexByte(key, '/'); i >= 0 {
		model = key[i+1:]
	}
	return supplyModelAlerts(pools, model)
}

// recomputePoolsLocked updates every pool's all-down state after a model state
// change and returns the journal writes to run after w.mu is released. A pool
// is down only when every listed member has itself refused for at least
// supplyDownAfter: a free model's blip is noise, but a pool with no healthy
// model is a real outage. Caller holds w.mu.
func (w *supplyWatch) recomputePoolsLocked(now time.Time) []func() {
	names := make([]string, 0, len(w.pools))
	for name := range w.pools {
		names = append(names, name)
	}
	sort.Strings(names)
	var lines []func()
	for _, name := range names {
		members := w.pools[name]
		allDown := len(members) > 0
		for _, m := range members {
			st := w.state[m]
			if st == nil || !(st.wrote || now.Sub(st.since) >= supplyDownAfter) {
				allDown = false
				break
			}
		}
		ps := w.poolDown[name]
		if allDown && ps == nil {
			w.poolDown[name] = &poolState{since: now}
			send := w.ticket("pool:" + name)
			pool, since := name, now.UTC().Format(time.RFC3339)
			downModels := strings.Join(members, ",")
			logf := w.logf
			lines = append(lines, func() {
				send(func() {
					logf("gateway: SUPPLY-POOL-DOWN pool=%s since=%s down_models=%s", pool, since, downModels)
				})
			})
		} else if !allDown && ps != nil {
			delete(w.poolDown, name)
			w.poolUpDone[name] = true
			send := w.ticket("pool:" + name)
			pool, since := name, ps.since.UTC().Format(time.RFC3339)
			logf := w.logf
			lines = append(lines, func() {
				send(func() {
					logf("gateway: SUPPLY-POOL-UP pool=%s down_since=%s", pool, since)
				})
			})
		}
	}
	return lines
}

func newSupplyWatch(catalog map[string][]string, now func() time.Time, logf func(string, ...any)) *supplyWatch {
	if now == nil {
		now = time.Now
	}
	if logf == nil {
		logf = log.Printf
	}
	return &supplyWatch{catalog: catalog, pools: supplyPoolsFromCatalog(catalog), now: now, logf: logf,
		state: map[string]*supplyState{}, lastSuccess: map[string]time.Time{}, upDone: map[string]bool{},
		poolDown:     map[string]*poolState{}, poolUpDone: map[string]bool{},
		uncatalogued: map[string]int{}, uncataloguedLine: map[string]time.Time{},
		lineTail: map[string]chan struct{}{}}
}

// defaultSupplyWatch is the one the gateway's breaking providers share, so a
// model served through two decorators is one sequence.
var defaultSupplyWatch = newSupplyWatch(supplyCatalogFromCatalog(), nil, nil)

// supplyUncataloguedEvery bounds the lines about uncatalogued models: a
// stranger choosing model names can make breakers trip as fast as it likes.
const supplyUncataloguedEvery = time.Minute

// supplyRefusal reports whether err is the model refusing the call: its quota
// or plan (including the answers its open breaker gives), a hard or ordinary
// upstream failure. A caller that went away, an image refused before the call
// and a concurrency wait say nothing about the model. A caller's own deadline
// that expires counts, as it does for the breaker (providerFailureCounts: "a
// deadline overrun still counts: the provider was slow"); only a cancelled
// caller does not.
func supplyRefusal(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return false
	}
	// Answers the gateway made itself WITHOUT asking the vendor are not the
	// model's refusal and not its success either. Every such answer that can reach
	// the watch (the watch sits inside the breaker, at CircuitBreakingProvider.Call
	// and Stream):
	//   - the paid budget's refusal: paidSpendProvider wraps the breakers
	//     (SetPaidSpend), so it never reaches the watch; a test holds that. It
	//     cannot be told from a quota breaker answer by its fields, so the order
	//     of the wrappers is what keeps it out.
	//   - the breaker's open answers (a quota hold, "model unhealthy", "upstream
	//     unhealthy"): counted on purpose. They are part of an ongoing refusal
	//     sequence of the same model, which is how a model held for hours is still
	//     "refusing" when probed once per hold.
	//   - waits and refusals before the call (a concurrency gate, an image
	//     decode wait, an image the gateway refused): excluded below.
	if provider.IsQuotaExhausted(err) {
		return true
	}
	// The breaker's own typed answer for an open breaker that holds no quota
	// (circuit_breaker.go breakerOpenError), not its wording: an upstream error
	// that echoes the words is the upstream's.
	var open *breakerOpenError
	if errors.As(err, &open) {
		return true
	}
	return isHardUpstreamError(err) || providerFailureCounts(ctx, err)
}

// observe records one finished call. It returns nothing and touches nothing
// the call depends on. A model that is not catalogued is not tracked at all.
func (w *supplyWatch) observe(prov, model string, ctx context.Context, err error) {
	if w == nil {
		return
	}
	key := prov + "/" + strings.TrimSpace(model)
	pools, ok := w.catalog[key]
	if !ok {
		return
	}
	now := w.now()
	if err == nil {
		w.mu.Lock()
		st := w.state[key]
		delete(w.state, key)
		w.lastSuccess[key] = now
		var up func()
		var send func(func())
		first := !w.upDone[key]
		w.upDone[key] = true
		alerts := w.modelAlerts(key)
		if alerts && st != nil && (st.wrote || st.tripped) {
			down, refusals, logf := st.since.UTC().Format(time.RFC3339), st.refusals, w.logf
			send = w.ticket(key)
			up = func() {
				// The only end of a sequence the sweep believes: a success seen.
				logf("gateway: SUPPLY-MODEL-UP provider=%s model=%s down_since=%s refusals=%d",
					prov, strings.TrimSpace(model), down, refusals)
			}
		} else if alerts && first {
			// The first success of this model since the process started: a restart
			// loses the sequence, so an incident the sweep holds open for it can be
			// closed only by this line. down_since "-" is "not known to this process";
			// the sweep ignores an UP for a model it holds no incident for. One per
			// catalogued model per start.
			logf := w.logf
			send = w.ticket(key)
			up = func() {
				logf("gateway: SUPPLY-MODEL-UP provider=%s model=%s down_since=- refusals=0", prov, strings.TrimSpace(model))
			}
		}
		poolLines := w.recomputePoolsLocked(now)
		// On the first healthy success of any member of a pool after process
		// start, emit one SUPPLY-POOL-UP (down_since=-) per pool so a pool:*
		// incident left open across a gateway restart closes cleanly.
		poolNames := make([]string, 0, len(pools))
		seenPool := map[string]bool{}
		for _, entry := range pools {
			if p, _, ok := strings.Cut(entry, ":"); ok && p != "" && !seenPool[p] {
				seenPool[p] = true
				poolNames = append(poolNames, p)
			}
		}
		sort.Strings(poolNames)
		for _, p := range poolNames {
			if w.poolDown[p] == nil && !w.poolUpDone[p] {
				w.poolUpDone[p] = true
				sendPool := w.ticket("pool:" + p)
				poolName := p
				logf := w.logf
				poolLines = append(poolLines, func() {
					sendPool(func() {
						logf("gateway: SUPPLY-POOL-UP pool=%s down_since=-", poolName)
					})
				})
			}
		}
		w.mu.Unlock()
		if up != nil {
			send(up)
		}
		for _, f := range poolLines {
			f()
		}
		return
	}
	if !supplyRefusal(ctx, err) {
		return
	}
	w.mu.Lock()
	st := w.state[key]
	if st != nil && !st.wrote && !st.tripped && now.Sub(st.lastRefusal) > supplyUnreportedExpiry {
		st = nil // a lone, never-reported refusal from over a day ago
	}
	if st == nil {
		st = &supplyState{since: now}
		w.state[key] = st
	}
	st.lastRefusal = now
	st.refusals++
	var line func()
	var send func(func())
	alerts := w.modelAlerts(key)
	if now.Sub(st.since) >= supplyDownAfter && (st.lastLine.IsZero() || now.Sub(st.lastLine) >= supplyDownEvery) {
		st.lastLine = now
		st.wrote = true
		if alerts {
			last := "none-since-start"
			if t, ok := w.lastSuccess[key]; ok {
				last = t.UTC().Format(time.RFC3339)
			}
			poolText := "-"
			if len(pools) > 0 {
				poolText = strings.Join(pools, ",")
			}
			since, refusals, logf := st.since.UTC().Format(time.RFC3339), st.refusals, w.logf
			minutes := int(now.Sub(st.since) / time.Minute)
			send = w.ticket(key)
			line = func() {
				// One structured line, the fixed prefix first and only
				// catalogue-derived fields after it (the sweep's DOWN_PATTERN reads
				// it, anchored). No error text: a refusal's body is not for a mail.
				logf("gateway: SUPPLY-MODEL-DOWN provider=%s model=%s since=%s minutes=%d refusals=%d last_success=%s pools=%s",
					prov, strings.TrimSpace(model), since, minutes, refusals, last, poolText)
			}
		}
	}
	poolLines := w.recomputePoolsLocked(now)
	w.mu.Unlock()
	if line != nil {
		send(line)
	}
	for _, f := range poolLines {
		f()
	}
}

// trip says, in one structured line, that a model's breaker opened. The three
// breaker arms and the ordinary narrowing each call it after their own line.
// A catalogued model is named; every other name (a guest chose it) is one
// "model=*" line per provider with a running count, at most one a minute.
func (w *supplyWatch) trip(prov, model string, trips int) {
	if w == nil {
		return
	}
	key := prov + "/" + strings.TrimSpace(model)
	now := w.now()
	if _, ok := w.catalog[key]; ok {
		w.mu.Lock()
		st := w.state[key]
		if st == nil {
			st = &supplyState{since: now}
			w.state[key] = st
		}
		st.tripped = true
		send := w.ticket(key)
		poolLines := w.recomputePoolsLocked(now)
		w.mu.Unlock()
		send(func() {
			w.logf("gateway: SUPPLY-BREAKER-TRIP provider=%s model=%s trip=%d", prov, strings.TrimSpace(model), trips)
		})
		for _, f := range poolLines {
			f()
		}
		return
	}
	w.mu.Lock()
	w.uncatalogued[prov]++
	n := w.uncatalogued[prov]
	due := w.uncataloguedLine[prov].IsZero() || now.Sub(w.uncataloguedLine[prov]) >= supplyUncataloguedEvery
	if due {
		w.uncataloguedLine[prov] = now
	}
	w.mu.Unlock()
	if due {
		w.logf("gateway: SUPPLY-BREAKER-TRIP provider=%s model=* trip=0 uncatalogued=%d", prov, n)
	}
}
