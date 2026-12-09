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
	// last refusal, a hold being at most 6 hours for a failure and any length for a
	// provider-named quota reset; the probe that follows 15 minutes of sequence
	// writes a DOWN line and the sequence is reported from then on. A probe that
	// comes after more than a day (a provider's reset days away) restarts the
	// sequence, and that is right: the quota the hold named has reset, and a model
	// that still refuses accumulates its own 15 minutes at once.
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
	wrote       bool // a SUPPLY-MODEL-DOWN line was written
	tripped     bool // a SUPPLY-BREAKER-TRIP line was written
}

type supplyWatch struct {
	// catalog is every catalogued "provider/model" and, as information only,
	// the pools that list it ("default:lead", "default:fallback"). It is read
	// only after construction, so it is the bound on the watch's memory: a
	// model name a caller makes up is not tracked.
	catalog map[string][]string
	now     func() time.Time
	logf    func(string, ...any)

	mu          sync.Mutex
	state       map[string]*supplyState
	lastSuccess map[string]time.Time
	// upDone is each catalogued model whose first success since this process
	// started has been written as an UP line (bounded by the catalogue).
	upDone map[string]bool
	// uncatalogued counts breaker trips of models not in the catalog, per
	// provider (a fixed set), and when the last line for it was written.
	uncatalogued     map[string]int
	uncataloguedLine map[string]time.Time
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

func newSupplyWatch(catalog map[string][]string, now func() time.Time, logf func(string, ...any)) *supplyWatch {
	if now == nil {
		now = time.Now
	}
	if logf == nil {
		logf = log.Printf
	}
	return &supplyWatch{catalog: catalog, now: now, logf: logf,
		state: map[string]*supplyState{}, lastSuccess: map[string]time.Time{}, upDone: map[string]bool{},
		uncatalogued: map[string]int{}, uncataloguedLine: map[string]time.Time{}}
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
	if provider.IsQuotaExhausted(err) {
		return true
	}
	// The breaker's own answer for an open model breaker that holds no quota
	// (circuit_breaker.go execute: "... circuit open (model unhealthy)" or the
	// provider's); a test holds this wording to the real breaker.
	if strings.Contains(err.Error(), "circuit open") {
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
		first := !w.upDone[key]
		w.upDone[key] = true
		if st != nil && (st.wrote || st.tripped) {
			down, refusals, logf := st.since.UTC().Format(time.RFC3339), st.refusals, w.logf
			up = func() {
				// The only end of a sequence the sweep believes: a success seen.
				logf("gateway: SUPPLY-MODEL-UP provider=%s model=%s down_since=%s refusals=%d",
					prov, strings.TrimSpace(model), down, refusals)
			}
		} else if first {
			// The first success of this model since the process started: a restart
			// loses the sequence, so an incident the sweep holds open for it can be
			// closed only by this line. down_since "-" is "not known to this process";
			// the sweep ignores an UP for a model it holds no incident for. One per
			// catalogued model per start.
			logf := w.logf
			up = func() {
				logf("gateway: SUPPLY-MODEL-UP provider=%s model=%s down_since=- refusals=0", prov, strings.TrimSpace(model))
			}
		}
		w.mu.Unlock()
		if up != nil {
			up()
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
	if now.Sub(st.since) >= supplyDownAfter && (st.lastLine.IsZero() || now.Sub(st.lastLine) >= supplyDownEvery) {
		st.lastLine = now
		st.wrote = true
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
		line = func() {
			// One structured line, the fixed prefix first and only
			// catalogue-derived fields after it (the sweep's DOWN_PATTERN reads
			// it, anchored). No error text: a refusal's body is not for a mail.
			logf("gateway: SUPPLY-MODEL-DOWN provider=%s model=%s since=%s minutes=%d refusals=%d last_success=%s pools=%s",
				prov, strings.TrimSpace(model), since, minutes, refusals, last, poolText)
		}
	}
	w.mu.Unlock()
	if line != nil {
		line()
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
		w.mu.Unlock()
		w.logf("gateway: SUPPLY-BREAKER-TRIP provider=%s model=%s trip=%d", prov, strings.TrimSpace(model), trips)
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
