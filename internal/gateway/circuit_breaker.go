package gateway

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/health"
	"github.com/yusefmosiah/go-choir/internal/provider"
)

// CircuitBreakingProvider wraps a provider.Provider with circuit breakers so
// the gateway stops forwarding into a failing upstream instead of retrying it
// endlessly (production-readiness checklist: "LLM provider failures
// circuit-break (not retry endlessly)").
//
// It keeps one breaker per model and one for the provider itself. A
// provider serves several models, and most failures belong to one of them:
// a free preview model's upstream rate limit (429), its 5xx, its timeouts.
// Those open that model's breaker only; one provider-wide breaker let
// cat-jam-free's 429s fail deepseek on the same provider
// (docs/archive/problems/free-model-429-opens-provider-circuit-stub-stories-2026-10-14.md).
// The provider breaker counts only failures to reach the provider at all
// (refused or reset connections, DNS, TLS), which no model escapes.
//
// A 429 still counts against its model. The open model breaker is the short
// per-model backoff: it lasts OpenTimeout, fails the next calls at once with
// "circuit open", and that is what moves a run to its next pool member
// instead of an 85 s rate-limit backoff against the same model. A quota's
// reset time travels on its typed error (provider.QuotaExhaustedError).
//
// The model breaker is each pool member's health, mirroring the search
// plane's per-provider cooldowns (docs/design/model-pool-autoroute-2026-11-02.md):
// the open duration doubles on each failed probe and a passing probe keeps the
// doubling (forgotten by time spent closed, internal/health); an
// exhausted quota (provider.ErrUpstreamQuotaExhausted) opens it on the first
// one, until the quota's reset time when the provider gives one (Retry-After,
// Synthetic's nextRegenAt), else for a longer doubling cooldown, and the
// calls it refuses meanwhile are answered as that quota with its reset
// time, not "model unhealthy"
// (docs/problems/provider-quota-kills-desk-loops-2026-11-04.md); a Synthetic concurrency 429 opens it only after
// ConcurrencyStreakBeforeCooldown in a row with no success between. The
// guest fails over at once on "circuit open", so a cooling member costs a
// run one fast refusal, not an 85 s same-model retry.
//
// The decorator is transparent when the upstream is healthy: a closed breaker
// forwards every call and records the outcome.
type CircuitBreakingProvider struct {
	inner   provider.Provider
	cfg     health.BreakerConfig
	breaker *health.CircuitBreaker
	// quotaCooldown is the open duration for an exhausted quota's trips-th
	// open in a row.
	quotaCooldown func(trips int) time.Duration
	// hardCooldown is the open duration for a hard failure's trips-th open
	// in a row: 15 minutes doubling to 6 hours.
	hardCooldown func(trips int) time.Duration

	mu     sync.Mutex
	models map[string]*health.CircuitBreaker
	// concurrencyStreak counts each model's concurrency 429s since its last
	// success.
	concurrencyStreak map[string]int
	// loggedOpens is the breaker's open number last logged per model by
	// logOrdinaryNarrowing, so one open is one line.
	loggedOpens map[string]int
	// quotaHolds is each model whose breaker an exhausted quota opened, and
	// when the quota is expected to reset, so a call the open breaker
	// refuses is answered as the quota it is, not "model unhealthy"
	// (docs/problems/provider-quota-kills-desk-loops-2026-11-04.md).
	quotaHolds map[string]quotaHold
	// recovering is each model recovering from an exhausted quota: set when a
	// quota opens its breaker, cleared only when the breaker closes (or is
	// reset), so every half-open probe of one recovery episode is bounded, not
	// just the first (a failed probe drops the quota hold).
	recovering map[string]bool
	// quotaCooldownMax bounds how long a known reset time keeps the
	// breaker open: an owner top-up is seen within it.
	quotaCooldownMax time.Duration
	// pacer paces Devin's account-wide hourly quota; nil for other providers.
	pacer *hourPacer
	// probeDeadline bounds a half-open probe after a quota hold.
	probeDeadline time.Duration
	// supply watches a pool's lead model for a long run of refusals. It only
	// observes the answer a call already has (supply_watch.go).
	supply *supplyWatch
}

// quotaHold is a model's exhausted quota: when it is expected to reset, and
// whether that time is the gateway's own cooldown (estimated) rather than
// the provider's.
type quotaHold struct {
	retryAt   time.Time
	estimated bool
	// trips is the breaker's trip count when the quota held it, so a
	// later failure that reopened it (a new trip) ends the hold.
	trips int
}

// quotaProbeDeadline bounds the one probe a quota hold lets through after the
// reset. On 2026-11-10 an unbounded probe hung for minutes (the model stayed
// shut from the 09:00 reset to 09:13 while the account was full), because the
// probe slot stays taken until the call returns and the only deadline was the
// 10-minute inference timeout. Devin's normal answers take 2-5 s in the
// gateway log (09:13:36 to 09:13:38, 09:13:40 to 09:13:43), and a 100k-token
// prompt with a long answer well under a minute; 90 s is a generous multiple
// that still frees the slot long before the old hold. A failed probe reopens
// the breaker on its doubling backoff (30 s, 60 s, ...).
const quotaProbeDeadline = 90 * time.Second

// quotaProbeWait is the reset time given to a call refused while the
// quota's half-open probe is in flight: the caller asks again shortly.
const quotaProbeWait = 15 * time.Second

// ConcurrencyStreakBeforeCooldown is how many concurrency 429s in a row, with
// no success between them, put a model in cooldown. One burst is the
// account's in-flight ceiling, not model ill-health, and must not demote a
// healthy member (docs/problems/synthetic-provider-onboarding-2026-10-22.md);
// a streak this long means calls are not getting through at all. The search
// plane's EmptyStreakBeforeCooldown is the same rule.
const ConcurrencyStreakBeforeCooldown = 10

const (
	// defaultModelCooldownMax bounds the doubling cooldown of a model that
	// keeps failing (5xx, timeouts, rate limits): a probe every ten minutes.
	defaultModelCooldownMax = 10 * time.Minute
	// Quota exhaustion does not clear in seconds, but an owner reset or a
	// window rollover should be seen the same hour: 5 min doubling to 1 h.
	// CHOIR_MODEL_QUOTA_COOLDOWN_BASE / _MAX (Go durations) override.
	defaultQuotaCooldownBase = 5 * time.Minute
	defaultQuotaCooldownMax  = time.Hour
)

// NewCircuitBreakingProvider wraps p with circuit breakers using cfg. Unless
// cfg names its own Backoff, an open breaker stays open cfg.OpenTimeout on
// its first trip, doubling on each failed probe up to ten minutes (or
// OpenTimeout when that is longer).
func NewCircuitBreakingProvider(p provider.Provider, cfg health.BreakerConfig) *CircuitBreakingProvider {
	if cfg.Backoff == nil {
		base := cfg.OpenTimeout
		if base <= 0 {
			base = 30 * time.Second
		}
		limit := defaultModelCooldownMax
		if base > limit {
			limit = base
		}
		cfg.Backoff = doublingCooldown(base, limit)
	}
	qBase := envDuration("CHOIR_MODEL_QUOTA_COOLDOWN_BASE", defaultQuotaCooldownBase)
	qMax := envDuration("CHOIR_MODEL_QUOTA_COOLDOWN_MAX", defaultQuotaCooldownMax)
	if qMax < qBase {
		qMax = qBase
	}
	cbp := &CircuitBreakingProvider{
		inner:             p,
		cfg:               cfg,
		breaker:           health.NewCircuitBreaker(cfg),
		quotaCooldown:     doublingCooldown(qBase, qMax),
		hardCooldown:      doublingCooldown(upstreamHardBase, upstreamHardCap),
		models:            make(map[string]*health.CircuitBreaker),
		concurrencyStreak: make(map[string]int),
		loggedOpens:       make(map[string]int),
		quotaHolds:        make(map[string]quotaHold),
		recovering:        make(map[string]bool),
		quotaCooldownMax:  qMax,
		probeDeadline:     quotaProbeDeadline,
		supply:            defaultSupplyWatch,
	}
	if p.Name() == "devin" {
		// In memory only: a restart relearns the ceiling.
		cbp.pacer = newHourPacer(cbp.now, nil)
	}
	return cbp
}

// now is the breakers' clock.
func (c *CircuitBreakingProvider) now() time.Time {
	if c.cfg.Now != nil {
		return c.cfg.Now()
	}
	return time.Now()
}

// doublingCooldown returns base on the first trip, doubling on each trip in
// a row, never above limit.
func doublingCooldown(base, limit time.Duration) func(trips int) time.Duration {
	return func(trips int) time.Duration {
		d := base
		for i := 1; i < trips && d < limit; i++ {
			d *= 2
		}
		if d > limit {
			d = limit
		}
		return d
	}
}

func envDuration(name string, def time.Duration) time.Duration {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return def
}

// Breaker returns the provider-wide breaker (failures to reach the
// provider) for observability and admin reset endpoints.
func (c *CircuitBreakingProvider) Breaker() *health.CircuitBreaker { return c.breaker }

// ModelBreaker returns the breaker for model, creating it closed on first
// use. The empty model is the provider's default model.
func (c *CircuitBreakingProvider) ModelBreaker(model string) *health.CircuitBreaker {
	model = strings.TrimSpace(model)
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.models[model]
	if !ok {
		b = health.NewCircuitBreaker(c.cfg)
		c.models[model] = b
	}
	return b
}

// modelBreakers returns the model breakers created so far, by model.
func (c *CircuitBreakingProvider) modelBreakers() map[string]*health.CircuitBreaker {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]*health.CircuitBreaker, len(c.models))
	for model, b := range c.models {
		out[model] = b
	}
	return out
}

// lookupModelBreaker returns model's breaker if it exists.
func (c *CircuitBreakingProvider) lookupModelBreaker(model string) *health.CircuitBreaker {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.models[strings.TrimSpace(model)]
}

// Name returns the wrapped provider's name.
func (c *CircuitBreakingProvider) Name() string { return c.inner.Name() }

// IsReal returns the wrapped provider's realness.
func (c *CircuitBreakingProvider) IsReal() bool { return c.inner.IsReal() }

// Call executes the LLM request through the provider and model breakers.
func (c *CircuitBreakingProvider) Call(ctx context.Context, req provider.LLMRequest) (*provider.LLMResponse, error) {
	var resp *provider.LLMResponse
	err := c.execute(ctx, req.Model, paceThread(req), func(ctx context.Context) error {
		var callErr error
		resp, callErr = c.inner.Call(ctx, req)
		return callErr
	})
	c.recordUsage(req, resp, err)
	c.supply.observe(c.inner.Name(), req.Model, ctx, err)
	return resp, err
}

// Stream executes the streaming LLM request through the provider and model
// breakers. The breakers record the outcome based on whether the stream
// completed without error; per-chunk failures are surfaced to onChunk
// callers but the breakers only transition on the terminal Stream result.
func (c *CircuitBreakingProvider) Stream(ctx context.Context, req provider.LLMRequest, onChunk func(provider.StreamChunk)) (*provider.LLMResponse, error) {
	var resp *provider.LLMResponse
	err := c.execute(ctx, req.Model, paceThread(req), func(ctx context.Context) error {
		var streamErr error
		resp, streamErr = c.inner.Stream(ctx, req, onChunk)
		return streamErr
	})
	c.recordUsage(req, resp, err)
	c.supply.observe(c.inner.Name(), req.Model, ctx, err)
	return resp, err
}

// execute runs fn inside the provider breaker and, within it, the model's
// breaker. An open model breaker hands the provider breaker's probe slot
// back untouched: ExecuteClassified records its ErrCircuitOpen as neither a
// failure nor a success.
func (c *CircuitBreakingProvider) execute(ctx context.Context, model, thread string, fn func(context.Context) error) error {
	modelBreaker := c.ModelBreaker(model)
	// Pacing applies only while the breaker is closed: an open or half-open
	// breaker already speaks for the quota (with the provider's own reset
	// time), and a probe must not be shed.
	if c.pacer != nil && thread != "" && modelBreaker.State() == health.StateClosed && !c.pacer.admit(thread) {
		return &provider.QuotaExhaustedError{Provider: c.inner.Name(), Model: modelLabel(model), Shed: true,
			RetryAt: c.now().Add(devinShedRetry).UTC(), RetryAtEstimated: true}
	}
	modelOpen := false
	var dispatched time.Time
	err := c.breaker.ExecuteClassified(func() error {
		ran := false
		var callErr error
		innerErr := modelBreaker.ExecuteClassified(func() error {
			ran = true
			dispatched = c.now()
			// Decided here, where the breaker has already admitted the call:
			// a call admitted while half-open IS the probe, however the
			// state read a moment before looked. Every probe of a quota
			// recovery episode is bounded, until the breaker closes.
			callCtx, cancel := ctx, context.CancelFunc(func() {})
			if c.probeDeadline > 0 && modelBreaker.State() == health.StateHalfOpen {
				callCtx, cancel = context.WithTimeout(ctx, c.probeDeadline)
			}
			callErr = fn(callCtx)
			cancel()
			return callErr
		}, func(err error) bool { return providerFailureCounts(ctx, err) })
		if innerErr == health.ErrCircuitOpen && !ran {
			modelOpen = true
		}
		if ran {
			if c.pacer != nil && provider.IsQuotaExhausted(callErr) {
				c.pacer.trip(dispatched)
			}
			c.observeModelOutcome(ctx, model, modelBreaker, callErr)
			c.logOrdinaryNarrowing(ctx, model, modelBreaker, callErr)
		}
		return innerErr
	}, func(err error) bool { return providerUnreachable(ctx, err) })
	if err == health.ErrCircuitOpen {
		if modelOpen {
			if q := c.quotaRefusal(model); q != nil {
				return q
			}
			// No status code in this message: the runtime reads a "429"
			// text as a rate limit to wait out, and an open circuit as a
			// reason to fail over now.
			return newBreakerOpenError(c.inner.Name(), modelLabel(model), false)
		}
		return newBreakerOpenError(c.inner.Name(), "", true)
	}
	if q, ok := provider.AsQuotaExhausted(err); ok {
		return c.quotaAnswer(model, q)
	}
	if isUpstreamRefusal(err) {
		return &upstreamRefusalError{err: err, retryAfter: c.refusalRetryAfter(model)}
	}
	return err
}

// breakerOpenError is the breaker's own answer to a call it did not dial: the
// model's breaker (or, providerWide, the provider's) is open and holds no quota.
// It is typed so the supply watch reads the breaker's answer by type, not by the
// words "circuit open" (an upstream error that echoes those words is not one). Its
// text is the one guests already read.
type breakerOpenError struct {
	provider, model string
	providerWide    bool
}

func newBreakerOpenError(providerName, model string, providerWide bool) error {
	return &breakerOpenError{provider: providerName, model: model, providerWide: providerWide}
}

func (e *breakerOpenError) Error() string {
	if e.providerWide {
		return fmt.Sprintf("provider %s: circuit open (upstream unhealthy)", e.provider)
	}
	return fmt.Sprintf("provider %s model %s: circuit open (model unhealthy)", e.provider, e.model)
}

// heldForQuota reports whether model is in a quota recovery episode.
func (c *CircuitBreakingProvider) heldForQuota(model string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.recovering[strings.TrimSpace(model)]
}

// paceThread is the key a call is paced by: the desk's cache key, else the
// run's conversation id. Empty (never shed) when the caller sent neither.
func paceThread(req provider.LLMRequest) string {
	if req.NoShed {
		// The caller has no next pool member to take a shed thread: it
		// would fail with "every model is out of quota" while Devin has
		// headroom. The call is counted, not shed.
		return ""
	}
	if req.CacheKey != "" {
		return req.CacheKey
	}
	return req.ConversationID
}

// recordUsage adds an answered call's input tokens to the Devin hour count.
// Cached tokens are not added or subtracted: for Devin they are not a subset
// of the input in 18.6% of calls, and the log's input figure is the one that
// fits the measured trip (docs/evidence/devin-quota-capacity-2026-11-10.md).
func (c *CircuitBreakingProvider) recordUsage(req provider.LLMRequest, resp *provider.LLMResponse, err error) {
	if c.pacer != nil && err == nil && resp != nil {
		c.pacer.record(resp.Usage.InputTokens, paceThread(req) != "")
	}
}

// quotaRefusal is the answer to a call the model's open breaker refused
// while the model is held for an exhausted quota: the quota, with its reset
// time. Nil when the model is not held for a quota.
func (c *CircuitBreakingProvider) quotaRefusal(model string) *provider.QuotaExhaustedError {
	c.mu.Lock()
	hold, ok := c.quotaHolds[strings.TrimSpace(model)]
	c.mu.Unlock()
	if !ok {
		return nil
	}
	q := &provider.QuotaExhaustedError{Provider: c.inner.Name(), Model: modelLabel(model), CircuitOpen: true,
		RetryAt: hold.retryAt, RetryAtEstimated: hold.estimated}
	if now := c.now(); !q.RetryAt.After(now) {
		// The reset time passed and the half-open probe is in flight.
		q.RetryAt, q.RetryAtEstimated = now.Add(quotaProbeWait).UTC(), true
	}
	return q
}

// quotaAnswer is an upstream quota error as the guest gets it: with the
// model, and with the gateway's cooldown as an estimated reset time when the
// provider gave none.
func (c *CircuitBreakingProvider) quotaAnswer(model string, q *provider.QuotaExhaustedError) *provider.QuotaExhaustedError {
	out := *q
	if out.Provider == "" {
		out.Provider = c.inner.Name()
	}
	if out.Model == "" {
		out.Model = modelLabel(model)
	}
	if out.RetryAt.IsZero() {
		c.mu.Lock()
		hold, ok := c.quotaHolds[strings.TrimSpace(model)]
		c.mu.Unlock()
		if ok && !hold.retryAt.IsZero() {
			out.RetryAt, out.RetryAtEstimated = hold.retryAt, hold.estimated
		}
	}
	return &out
}

// observeModelOutcome applies the outcomes the breaker's failure count does
// not: an exhausted quota opens the model at once, and a concurrency 429
// opens it only at the end of a streak. A success ends the streak.
func (c *CircuitBreakingProvider) observeModelOutcome(ctx context.Context, model string, b *health.CircuitBreaker, err error) {
	key := strings.TrimSpace(model)
	switch {
	case err == nil:
		// A success admitted before the quota tripped does not close an
		// open breaker, so the hold stays while the breaker is open: every
		// refusal until the reset stays typed as the quota (review r1
		// DeepSeek B1). It goes when the breaker closes.
		// The breaker is read under c.mu (b.mu is a leaf lock), so a quota
		// that trips and holds between the read and the delete is not lost
		// (review r2 Devin R2-B1).
		c.mu.Lock()
		delete(c.concurrencyStreak, key)
		if b.Snapshot().State == health.StateClosed {
			delete(c.quotaHolds, key)
			delete(c.recovering, key)
		}
		c.mu.Unlock()
	case ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled):
		// The caller went away: no evidence either way.
	case provider.IsQuotaExhausted(err):
		// A known reset time opens the model until it (bounded by the quota
		// cooldown's maximum, so a top-up is seen): the circuit half-opens
		// when the quota resets. Without one, the doubling quota cooldown.
		now := c.now()
		q, _ := provider.AsQuotaExhausted(err)
		var opened bool
		if q != nil && q.RetryAt.After(now) {
			until := q.RetryAt
			if limit := now.Add(c.quotaCooldownMax); until.After(limit) {
				until = limit
			}
			opened = b.TripUntil(until)
		} else {
			opened = b.Trip(c.quotaCooldown)
		}
		known := q != nil && q.RetryAt.After(now)
		c.mu.Lock()
		snap := b.Snapshot() // under c.mu, like the other arms
		hold := quotaHold{estimated: true, trips: snap.Trips}
		if known {
			hold.retryAt, hold.estimated = q.RetryAt.UTC(), false
		} else if snap.OpenUntil != nil {
			hold.retryAt = snap.OpenUntil.UTC()
		}
		prev, held := c.quotaHolds[key]
		switch {
		case held && !opened:
			// A quota from a call in flight when the breaker opened: the
			// later reset wins (review r1 DeepSeek nit).
			if hold.retryAt.After(prev.retryAt) {
				prev.retryAt, prev.estimated = hold.retryAt, hold.estimated
			}
			prev.trips = snap.Trips
			c.quotaHolds[key] = prev
		case opened || known:
			// This quota opened the breaker, or held it open until its
			// reset (TripUntil extends): the breaker is the quota's.
			c.quotaHolds[key] = hold
			c.recovering[key] = true
		default:
			// The breaker was already open for a model failure and this
			// quota names no reset: the failure stays the breaker's reason
			// (review r1 DeepSeek B4).
		}
		c.mu.Unlock()
		if opened {
			c.markOpenLogged(key, snap.Opens)
			log.Printf("gateway: model %s/%s provider quota exhausted (trip %d, half-opens at %s, reset expected %s%s)",
				c.inner.Name(), modelLabel(model), snap.Trips, formatUntil(snap.OpenUntil), formatUntil(&hold.retryAt), estimatedLabel(hold.estimated))
			c.supply.trip(c.inner.Name(), model, snap.Trips)
		}
	case errors.Is(err, provider.ErrUpstreamConcurrencyLimit):
		c.mu.Lock()
		c.concurrencyStreak[key]++
		streak := c.concurrencyStreak[key]
		if streak >= ConcurrencyStreakBeforeCooldown {
			delete(c.concurrencyStreak, key)
		}
		c.mu.Unlock()
		if streak >= ConcurrencyStreakBeforeCooldown && b.Trip(nil) {
			snap := b.Snapshot()
			c.markOpenLogged(key, snap.Opens)
			log.Printf("gateway: model %s/%s cooling down (%d concurrency 429s in a row, trip %d, until %s)",
				c.inner.Name(), modelLabel(model), streak, snap.Trips, formatUntil(snap.OpenUntil))
			c.supply.trip(c.inner.Name(), model, snap.Trips)
		}
	case isHardUpstreamError(err) && ctx.Err() == nil:
		// A refused key or a model that is gone: a short probe schedule
		// would ask it every half minute for nothing. Held at once for
		// hardCooldown, doubling per failed probe up to six hours. A probe
		// that succeeds closes the breaker and ends the doubling.
		if b.Trip(c.hardCooldown) {
			snap := b.Snapshot()
			c.markOpenLogged(key, snap.Opens)
			log.Printf("gateway: model %s/%s refused as a hard failure (%s; trip %d, half-opens at %s)",
				c.inner.Name(), modelLabel(model), logText(err.Error()), snap.Trips, formatUntil(snap.OpenUntil))
			c.supply.trip(c.inner.Name(), model, snap.Trips)
		}
	case providerFailureCounts(ctx, err):
		// The model now fails for another reason. The breaker is no longer
		// the quota's once this failure reopened it (a failed half-open
		// probe: a new trip) or it closed; a failure from a call in flight
		// while the quota's breaker is open leaves it the quota's (review r1
		// DeepSeek B1).
		c.mu.Lock()
		snap := b.Snapshot() // under c.mu (review r2 Devin R2-B1)
		if hold, ok := c.quotaHolds[key]; ok && (snap.State != health.StateOpen || snap.Trips != hold.trips) {
			delete(c.quotaHolds, key)
		}
		c.mu.Unlock()
	}
}

// logOrdinaryNarrowing logs the open of a model's breaker by an ordinary
// provider failure (a 429 that is not a quota, a 5xx, a timeout), with the
// refusal that caused it. Quota, concurrency-streak and hard opens log their
// own lines in observeModelOutcome. The breaker is the one back-off every
// caller of the model shares; with the guest's call spacer gone
// (docs/problems/sub-call-spacer-outlived-its-bucket-2026-11-24.md) this line
// is how a narrowing is seen and the bound is learned from the provider.
func (c *CircuitBreakingProvider) logOrdinaryNarrowing(ctx context.Context, model string, b *health.CircuitBreaker, err error) {
	if err == nil || !providerFailureCounts(ctx, err) || provider.IsQuotaExhausted(err) ||
		errors.Is(err, provider.ErrUpstreamConcurrencyLimit) || isHardUpstreamError(err) {
		return
	}
	snap := b.Snapshot()
	if snap.State != health.StateOpen {
		return
	}
	key := strings.TrimSpace(model)
	c.mu.Lock()
	opened := snap.Opens != c.loggedOpens[key]
	c.loggedOpens[key] = snap.Opens
	c.mu.Unlock()
	if opened {
		log.Printf("gateway: model %s/%s narrowed by a provider failure (%s; trip %d, half-opens at %s)",
			c.inner.Name(), modelLabel(model), logText(err.Error()), snap.Trips, formatUntil(snap.OpenUntil))
		c.supply.trip(c.inner.Name(), model, snap.Trips)
	}
}

// markOpenLogged records that the breaker's open number opens has its log
// line, whichever arm wrote it, so a late ordinary failure of the same open
// does not log a second one.
func (c *CircuitBreakingProvider) markOpenLogged(key string, opens int) {
	c.mu.Lock()
	c.loggedOpens[key] = opens
	c.mu.Unlock()
}

// clearQuotaHold forgets model's quota hold ("" model is the default; all
// forgets every model's).
func (c *CircuitBreakingProvider) clearQuotaHold(model string) {
	c.mu.Lock()
	delete(c.quotaHolds, strings.TrimSpace(model))
	delete(c.recovering, strings.TrimSpace(model))
	c.mu.Unlock()
}

func (c *CircuitBreakingProvider) clearQuotaHolds() {
	c.mu.Lock()
	c.quotaHolds = make(map[string]quotaHold)
	c.recovering = make(map[string]bool)
	c.mu.Unlock()
}

func estimatedLabel(estimated bool) string {
	if estimated {
		return ", estimated"
	}
	return ""
}

func formatUntil(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}

// modelLabel names a model in errors and breaker keys; the empty model is
// the provider's default.
func modelLabel(model string) string {
	if model = strings.TrimSpace(model); model != "" {
		return logModelField(model) // a guest's string reaches the logs and the error text
	}
	return "(default)"
}

var providerStatusPattern = regexp.MustCompile(`: status (\d{3})\b`)

// providerFailureCounts reports whether err is evidence that the upstream is
// unhealthy for the model called. A caller that went away and a request the
// upstream rejected (4xx other than 408 and 429) say nothing about the
// provider; counting them let one computer's bad requests open the provider
// for every computer
// (problems/inference-breaker-trips-on-client-errors-2026-10-10.md).
func providerFailureCounts(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	// A deadline overrun still counts: the provider was slow.
	if errors.Is(ctx.Err(), context.Canceled) {
		return false
	}
	// An image the gateway refused before the call says nothing about the
	// upstream (problems/models-configured-text-only-2026-10-15.md, FM1).
	if provider.IsMediaError(err) {
		return false
	}
	// A call that ended waiting for an image decode slot never reached
	// the upstream (bunch 116, F2).
	if errors.Is(err, provider.ErrImageDecodeWait) {
		return false
	}
	// Synthetic's concurrency 429 says the account has too many calls in
	// flight, not that the model is unhealthy, and a call that ended waiting
	// for a Synthetic slot never reached the upstream. These calls fail over
	// on their own (the guest treats them as transient); opening the breaker
	// on them would also fail healthy calls unsent (docs/problems/synthetic-provider-onboarding-2026-10-22.md,
	// "Staging: concurrency 429s and the circuit breaker"). Other providers'
	// 429s still count: that is the designed per-model backoff.
	if errors.Is(err, provider.ErrUpstreamConcurrencyLimit) || errors.Is(err, provider.ErrConcurrencyGateWait) {
		return false
	}
	// An exhausted quota opens the breaker at once with its own cooldown
	// (observeModelOutcome); counting it too would stack a second trip.
	if provider.IsQuotaExhausted(err) {
		return false
	}
	if m := providerStatusPattern.FindStringSubmatch(err.Error()); m != nil {
		code, _ := strconv.Atoi(m[1])
		if code >= 400 && code < 500 && code != 408 && code != 429 {
			return false
		}
	}
	return true
}

// providerUnreachable reports whether err says the provider itself could
// not be reached, which no model escapes: the call failed in transport
// ("<provider>: http call: ...") before any response, and not because a
// deadline ran out (a slow model is that model's problem) or the caller
// went away.
func providerUnreachable(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return false
	}
	return strings.Contains(err.Error(), ": http call: ")
}

// WrapMultiProvider returns a new MultiProvider where every registered provider
// is wrapped with a CircuitBreakingProvider using cfg. Providers registered
// after wrapping are NOT wrapped; call this once after ResolveAll.
func WrapMultiProvider(mp *provider.MultiProvider, cfg health.BreakerConfig) *provider.MultiProvider {
	out := provider.NewMultiProvider()
	for _, name := range mp.Names() {
		p := mp.Get(name)
		if p == nil {
			continue
		}
		out.Register(name, NewCircuitBreakingProvider(p, cfg))
	}
	return out
}

// BreakerRegistry tracks circuit breakers so the gateway can expose their
// state via health/ops endpoints and reset them: plain breakers by name, and
// each wrapped LLM provider's breakers as "<provider>" (the provider-wide
// breaker) and "<provider>/<model>" (one per model it has served).
type BreakerRegistry struct {
	mu        sync.Mutex
	breakers  map[string]*health.CircuitBreaker
	providers map[string]*CircuitBreakingProvider
}

// NewBreakerRegistry returns an empty registry.
func NewBreakerRegistry() *BreakerRegistry {
	return &BreakerRegistry{
		breakers:  make(map[string]*health.CircuitBreaker),
		providers: make(map[string]*CircuitBreakingProvider),
	}
}

// Register associates a breaker with a name.
func (r *BreakerRegistry) Register(name string, b *health.CircuitBreaker) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.breakers[name] = b
}

// RegisterProvider registers a wrapped LLM provider's provider-wide and
// per-model breakers under name.
func (r *BreakerRegistry) RegisterProvider(name string, p *CircuitBreakingProvider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.providers[name] = p
}

// Snapshot returns the current state of every registered breaker, model
// breakers keyed "<provider>/<model>".
func (r *BreakerRegistry) Snapshot() map[string]health.Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]health.Snapshot, len(r.breakers)+len(r.providers))
	for name, b := range r.breakers {
		out[name] = b.Snapshot()
	}
	for name, p := range r.providers {
		out[name] = p.Breaker().Snapshot()
		for model, b := range p.modelBreakers() {
			out[name+"/"+modelLabel(model)] = b.Snapshot()
		}
	}
	return out
}

// Reset clears the named breaker, returning it to closed. A provider name
// resets the provider-wide breaker and every model breaker under it;
// "<provider>/<model>" resets that model's breaker alone.
func (r *BreakerRegistry) Reset(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if b, ok := r.breakers[name]; ok {
		b.Reset()
		return true
	}
	if p, ok := r.providers[name]; ok {
		p.Breaker().Reset()
		for _, b := range p.modelBreakers() {
			b.Reset()
		}
		p.clearQuotaHolds()
		return true
	}
	if slash := strings.Index(name, "/"); slash > 0 {
		if p, ok := r.providers[name[:slash]]; ok {
			model := name[slash+1:]
			if model == modelLabel("") {
				model = ""
			}
			if b := p.lookupModelBreaker(model); b != nil {
				b.Reset()
				p.clearQuotaHold(model)
				return true
			}
		}
	}
	return false
}

// Names returns the registered breaker and provider names.
func (r *BreakerRegistry) Names() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, 0, len(r.breakers)+len(r.providers))
	for n := range r.breakers {
		names = append(names, n)
	}
	for n := range r.providers {
		names = append(names, n)
	}
	return names
}

// breakerFor returns the circuit breaker registered for the named service,
// or the provider-wide breaker of a registered provider, or nil. It is used
// by the per-service health endpoint to surface the breaker state alongside
// the dependency probe (M22b / C20). The lookup is case-sensitive.
func (r *BreakerRegistry) breakerFor(name string) *health.CircuitBreaker {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if b, ok := r.breakers[name]; ok {
		return b
	}
	if p, ok := r.providers[name]; ok {
		return p.Breaker()
	}
	return nil
}
