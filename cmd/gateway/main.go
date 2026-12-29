package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbcred"
	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/gateway"
	"github.com/yusefmosiah/go-choir/internal/health"
	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/shadowmeter"
)

func main() {
	// One log call is one line, whatever a guest or an upstream put in it.
	log.SetOutput(gateway.SafeLogWriter(os.Stderr))
	cfg := gateway.LoadConfig()

	s := server.NewServer("gateway", cfg.Port)

	// Initialize the identity registry for autoputer credential management.
	registry := gateway.NewIdentityRegistry(cfg.AutoputerTokenTTL)
	if cfg.IdentityStorePath != "" {
		if err := registry.SetPersistencePath(cfg.IdentityStorePath); err != nil {
			log.Fatalf("gateway: load identity store: %v", err)
		}
		log.Printf("gateway: identity persistence enabled (%s)", cfg.IdentityStorePath)
	}

	// Resolve configured real providers from environment credentials.
	// using the MultiProvider for multi-provider routing. The gateway
	// routes requests to the correct provider based on the provider field
	// or model parameter (VAL-LLM-001, VAL-LLM-005).
	// Provider credentials remain host-side and are never exposed to
	// autoputer callers or browsers (VAL-GATEWAY-004).
	providerCfg := loadProviderConfig()
	mp := provider.ResolveAll(providerCfg)
	providerNames := mp.Names()

	// Circuit breaker config for LLM provider calls. Repeated upstream
	// failures open the breaker so the gateway stops forwarding into a
	// failing provider instead of retrying endlessly (production-readiness
	// checklist: "LLM provider failures circuit-break").
	breakerCfg := health.BreakerConfig{
		FailureThreshold:  5,
		OpenTimeout:       30 * time.Second,
		HalfOpenMaxProbes: 1,
	}
	breakers := gateway.NewBreakerRegistry()

	var handler *gateway.Handler

	if len(providerNames) > 0 {
		log.Printf("gateway: resolved %d provider(s): %v", len(providerNames), providerNames)

		// Wrap each resolved provider with a circuit breaker.
		wrapped := gateway.WrapMultiProvider(mp, breakerCfg)
		for _, name := range wrapped.Names() {
			if cbp, ok := wrapped.Get(name).(*gateway.CircuitBreakingProvider); ok {
				breakers.RegisterProvider(name, cbp)
			}
		}
		log.Printf("gateway: circuit breakers enabled for %d provider(s)", len(breakers.Names()))

		// Initialize per-autoputer rate limiting (VAL-GATEWAY-005).
		rlCfg := gateway.LoadRateLimiterConfig()
		rl := gateway.NewPerAutoputerRateLimiter(rlCfg.MaxRequests, rlCfg.WindowSize)
		log.Printf("gateway: anthropic relay and host fetch rate limiter enabled (no model or search route draws on it): %s", rl)

		handler = gateway.NewMultiHandlerWithRateLimit(registry, wrapped, rl)
	} else {
		log.Printf("gateway: no real provider configured; inference requests will fail")

		// Fall back to single-provider mode with nil provider.
		rlCfg := gateway.LoadRateLimiterConfig()
		rl := gateway.NewPerAutoputerRateLimiter(rlCfg.MaxRequests, rlCfg.WindowSize)
		handler = gateway.NewHandlerWithRateLimit(registry, nil, rl)
	}

	handler.SetBreakers(breakers)
	defer handler.StartCallTally()()

	// K20 station C1: the shadow meter. Observation only: a served call emits
	// one event of counts and identifiers into a non-blocking spool, written to
	// a table in the control database that no decision reads. The spool holds
	// events until the database opens; no request path waits on it, and a
	// failing database drops events and counts them, never a call.
	shadow := shadowmeter.NewSpool(shadowmeter.SpoolOptions{})
	handler.SetShadowMeter(shadow)
	shadowCtx, stopShadow := context.WithCancel(context.Background())
	defer func() {
		stopShadow()
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		shadow.Close(closeCtx)
	}()
	go shadow.RunSummary(shadowCtx, time.Hour)

	// Every provider call is counted in dollars; Bedrock and River stop at
	// the owner's daily budgets (internal/gateway/paid_budget.go).
	paidSpend := gateway.NewPaidSpendFromEnv()
	handler.SetPaidSpend(paidSpend)
	if spec := strings.TrimSpace(os.Getenv("GATEWAY_IMAGE_MODEL")); spec != "" {
		quality := strings.TrimSpace(os.Getenv("GATEWAY_IMAGE_QUALITY"))
		effort := strings.TrimSpace(os.Getenv("GATEWAY_IMAGE_REASONING_EFFORT"))
		pool, warnings, err := provider.NewImageGenPoolFromEnv(spec, quality, effort)
		for _, w := range warnings {
			log.Printf("gateway: image generation warning: %s", w)
		}
		if err == nil {
			handler.SetImagePool(pool)
			var names []string
			for _, e := range pool.Entries() {
				names = append(names, e.Provider.Name()+"/"+e.Model)
			}
			log.Printf("gateway: image generation pool active: [%s]", strings.Join(names, ", "))
		} else {
			log.Printf("gateway: image generation unavailable: %v", err)
		}
	}
	go paidSpend.RunSummary(context.Background())
	// OpenRouter account/key balance watch: one check shortly after startup
	// and every 30 minutes, in the journal for the host alert sweep.
	if balance := gateway.NewOpenRouterBalanceCheckerFromEnv(); balance != nil {
		go balance.Run(context.Background())
	}

	// SEC-05: bind each computer's bearer to its own address. Unset and
	// unknown values enforce; nix sets observe while the rollout is watched
	// (docs/problems/gateway-bearer-works-from-any-computer-2026-10-21.md).
	bindingMode := gateway.LoadBindingMode()
	handler.SetBearerBinding(bindingMode)
	log.Printf("gateway: bearer binding mode: %s", bindingMode)

	// Station P2, the epoch fence: a bearer issued under a placement epoch the
	// computer has moved past is refused. The gateway holds each computer's
	// epoch in memory (loaded from the control database vmctl writes, then
	// pushed by the mover) and reads no database per call. Until its first load
	// succeeds every computer route answers the typed, retriable 503. With no
	// DSN (development) nothing is fenced and /health says so.
	if dsn := strings.TrimSpace(os.Getenv("CHOIR_PG_CONTROL_DSN")); dsn != "" {
		handler.EnablePlacementFence()
		fenceCtx, stopFence := context.WithCancel(context.Background())
		defer stopFence()
		go func() {
			openPlacementSource(fenceCtx, handler, dsn)
			handler.RunPlacementFence(fenceCtx)
		}()
		go openShadowStore(shadowCtx, shadow, dsn)
		log.Printf("gateway: placement fence active: computer routes answer 503 until the placements are loaded")
	} else {
		log.Printf("gateway: placement fence NOT active (CHOIR_PG_CONTROL_DSN is not set): bearers are not checked against placements (development only; deployed hosts always have the control database)")
	}

	// SEC-08 Option K: the Claude delegate's key, held here. Dark unless the
	// owner's Console API key, the relay identities and a window are all set;
	// the status line names none of them.
	relay := gateway.NewAnthropicRelayFromEnv()
	handler.SetAnthropicRelay(relay)
	log.Printf("gateway: anthropic relay: %s", relay.Status())
	// The last save of both spend files, after the server has drained: the
	// calls that finished during the drain are on the file before the
	// process exits (a failed earlier save is retried once more here).
	s.AddShutdownHook(func(context.Context) {
		if err := paidSpend.Flush(); err != nil {
			log.Printf("gateway: final paid spend save failed: %v", err)
		}
		if err := relay.Flush(); err != nil {
			log.Printf("gateway: final relay spend save failed: %v", err)
		}
	})
	log.Printf("gateway: source api: %s", handler.SourceAPIStatus())
	// B7: request body caps, read from GATEWAY_BODY_CAPS and
	// GATEWAY_BODY_LIMITS when the handler was built.
	log.Printf("gateway: body caps: %s", handler.BodyCapsStatus())

	// The Jev Decisions route is independently gated. Its OpenRouter key stays
	// in the gateway environment; disabled transport never falls back to an
	// unpinned model or a direct TypeSafe endpoint.
	judgments := gateway.NewJevTransportFromEnv(cfg.JevJudgmentsEnabled)
	handler.SetJevTransport(judgments)
	handler.SetInferenceJournal(judgments)
	s.AddDrainedShutdownHook(func(ctx context.Context) {
		if err := handler.CloseInferenceJournal(ctx); err != nil {
			log.Printf("gateway: attempt journal drain failed: %v", err)
			return
		}
		// Only this hook has both HTTP drain proof and a completed sidecar sync.
		ack := handler.InferenceJournalBounds()
		data, err := json.Marshal(ack)
		if err == nil && ack.WritesOK && ctx.Err() == nil {
			log.Printf("gateway: attempt writer drained %s", data)
		}
	})

	// M22b / C20: wire per-service health checkers so GET /health/{service}
	// can probe the live host dependencies (gateway.DefaultServiceHealthURLs)
	// from outside the gateway. The checkers are lightweight HTTP
	// probes with a 2s timeout; they expose no secrets. The same checkers
	// feed the /health/ready aggregator so overall readiness reflects
	// backend dependency health, not just gateway liveness.
	serviceCheckers := buildServiceCheckers(cfg.ServiceHealthURLs)
	handler.SetServiceCheckers(serviceCheckers)

	gateway.RegisterRoutes(s, handler)

	// Readiness endpoint: reports gateway dependency health by aggregating
	// the per-service checkers. A cold cache runs the probes synchronously;
	// subsequent calls within the 5s TTL are served from cache so the
	// endpoint stays lightweight. Degraded (some deps down) returns 200;
	// only fully unhealthy returns 503.
	readyCheckers := make([]health.Checker, 0, len(serviceCheckers))
	for _, c := range serviceCheckers {
		readyCheckers = append(readyCheckers, c)
	}
	s.HandleFunc("/health/ready", health.ReadinessHandler("gateway", health.NewAggregator("gateway", 5*time.Second, readyCheckers...)))

	s.Start()
}

// buildServiceCheckers constructs the per-service health.Checker map used by
// GET /health/{service} and the /health/ready aggregator. Each entry is an
// HTTPChecker with a 2s timeout pointing at the configured probe URL for the
// service. Services with an empty URL are skipped (the endpoint reports
// "not configured" for them). The checkers expose no secrets: they only
// verify reachability via a 2xx response (M22b / C20).
func buildServiceCheckers(urls map[string]string) map[string]health.Checker {
	out := make(map[string]health.Checker, len(urls))
	for name, raw := range urls {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		out[name] = health.HTTPChecker{
			NameStr: name,
			URL:     raw,
			Timeout: 2 * time.Second,
		}
	}
	return out
}

// loadProviderConfig builds a ProviderConfig from environment variables.
// Model selection is a runtime concern resolved here at the gateway entry
// point, not inside the provider package. Credentials remain in env vars
// and are resolved by the provider FromEnv functions.
func loadProviderConfig() provider.ProviderConfig {
	cfg := provider.ProviderConfig{
		BedrockModels: []string{
			"us.anthropic.claude-haiku-5-5",
			"us.anthropic.claude-haiku-4-5-20251001-v1:0",
			"us.anthropic.claude-sonnet-4-6",
			"us.anthropic.claude-opus-4-6-v1",
		},
		ChatGPTModels:          []string{"gpt-6-luna"},
		ChatGPTReasoningEffort: "low",
		OpenCodeGoModels: []string{
			"deepseek-v4.1-flash",
			"glm-5.3-flash",
			"muse-spark-1.3-contributor",
			"hy3",
			"qwen3.7-max",
			"cat-jam-free",
			"longcat-2.5-preview-free",
			"step-5-preview-free",
			"iceman-contributor-free",
		},
		OpenCodeZenModels: []string{"muse-spark-1.3-contributor-free"},
		SyntheticModels:   []string{"hf:deepseek-ai/DeepSeek-V4.1-Flash-1017"},
		RiverModels:       []string{"deepseek-ai/DeepSeek-V4.1-Flash-1017"},
		OpenRouterModels:  []string{"nvidia/nemotron-3.5-super-vl:free", "thinkingmachines/inkling-2-small:free"},
	}

	// Allow overrides for non-default setups.
	if v := os.Getenv("GATEWAY_BEDROCK_MODELS"); v != "" {
		cfg.BedrockModels = strings.Split(v, ",")
	}
	if v := os.Getenv("GATEWAY_CHATGPT_MODELS"); v != "" {
		cfg.ChatGPTModels = strings.Split(v, ",")
	}
	if v := os.Getenv("GATEWAY_CHATGPT_REASONING_EFFORT"); v != "" {
		cfg.ChatGPTReasoningEffort = v
	}
	if v := os.Getenv("GATEWAY_OPENCODE_GO_MODELS"); v != "" {
		cfg.OpenCodeGoModels = strings.Split(v, ",")
	}
	if v := os.Getenv("GATEWAY_OPENCODE_ZEN_MODELS"); v != "" {
		cfg.OpenCodeZenModels = strings.Split(v, ",")
	}
	if v := os.Getenv("GATEWAY_SYNTHETIC_MODELS"); v != "" {
		cfg.SyntheticModels = strings.Split(v, ",")
	}
	if v := os.Getenv("GATEWAY_RIVER_MODELS"); v != "" {
		cfg.RiverModels = strings.Split(v, ",")
	}
	if v := os.Getenv("GATEWAY_OPENROUTER_MODELS"); v != "" {
		cfg.OpenRouterModels = strings.Split(v, ",")
	}

	return cfg
}

// openPlacementSource opens the control database in the background, retrying
// with backoff, and gives it to the fence. No request path waits on it: until
// it is open the fence has no source and answers the typed 503. It also makes
// sure the placements tables exist (idempotent; vmctl owns their rows), so a
// gateway that starts before vmctl never meets a missing relation.
func openPlacementSource(ctx context.Context, handler *gateway.Handler, dsn string) {
	delay := time.Second
	for ctx.Err() == nil {
		store, err := openPlacementStore(dsn)
		if err == nil {
			handler.SetPlacementSource(store)
			return
		}
		log.Printf("gateway: placement fence: control database not open yet: %v", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		if delay < 10*time.Second {
			delay *= 2
		}
	}
}

func openPlacementStore(dsn string) (*placement.Store, error) {
	dsn, err := dbcred.ApplyPGDSN(dsn)
	if err != nil {
		return nil, err
	}
	db, err := dbx.OpenPostgres(dsn, dbx.PGOptions{MaxOpenConns: 4, MaxIdleConns: 2})
	if err != nil {
		return nil, err
	}
	store := placement.NewControlStore(db)
	ensureCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := store.EnsureSchema(ensureCtx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

// openShadowStore opens the control database in the background for the shadow
// meter, retrying with backoff, and gives it to the spool. Nothing waits on it:
// until it is open the spool holds events (to its bound), and if it never opens
// the meter records nothing and says so in the journal. The table is created
// idempotently.
func openShadowStore(ctx context.Context, sp *shadowmeter.Spool, dsn string) {
	delay := time.Second
	for ctx.Err() == nil {
		store, err := newShadowStore(dsn)
		if err == nil {
			sp.SetStore(store)
			log.Printf("gateway: shadow meter store open (table %s)", shadowmeter.TableName)
			return
		}
		log.Printf("gateway: shadow meter: control database not open yet: %v", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		if delay < 30*time.Second {
			delay *= 2
		}
	}
}

func newShadowStore(dsn string) (*shadowmeter.PGStore, error) {
	dsn, err := dbcred.ApplyPGDSN(dsn)
	if err != nil {
		return nil, err
	}
	db, err := dbx.OpenPostgres(dsn, dbx.PGOptions{MaxOpenConns: 2, MaxIdleConns: 1})
	if err != nil {
		return nil, err
	}
	store := shadowmeter.NewPGStore(db)
	ensureCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := store.EnsureSchema(ensureCtx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}
