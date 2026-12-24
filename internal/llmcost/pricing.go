// Package llmcost provides approximate LLM API cost estimation and aggregation
// derived from trace events. It implements the M14 conjecture: per-cycle,
// per-article LLM API cost can be tracked through trace events and aggregated
// without adding a separate billing system.
//
// All cost estimates are approximate. The pricing table is hardcoded from
// publicly known provider pricing and changes rarely; this is v0 and does not
// fetch live pricing. Costs are expressed in USD. Unknown models report a zero
// estimate with a Found=false flag so callers can distinguish "free" from
// "unpriced".
package llmcost

import "strings"

// ModelPricing describes the per-1M-token price for a single model. Prices are
// in USD. InputTokens and OutputTokens are the USD cost per one million tokens
// of the respective kind.
type ModelPricing struct {
	// Provider is the canonical provider name ("openai", "anthropic").
	Provider string

	// Model is the canonical model identifier matched against trace event
	// model fields. Matching is case-insensitive and suffix-tolerant so that
	// dated snapshots (e.g. "gpt-4-0613") resolve to the base pricing entry.
	Model string

	// InputPerMillion is the USD price per 1M input (prompt) tokens.
	InputPerMillion float64

	// OutputPerMillion is the USD price per 1M output (completion) tokens.
	OutputPerMillion float64

	// CachedInputPerMillion is the USD price per 1M input tokens served from
	// the provider's prompt cache. Zero means no cached rate is known: cached
	// tokens then price at InputPerMillion (never at $0, which would
	// understate cost).
	CachedInputPerMillion float64

	// CacheWrite5mPerMillion and CacheWrite1hPerMillion are the USD prices
	// per 1M input tokens written to the prompt cache with a 5-minute and a
	// 1-hour lifetime. Zero means the provider charges no write premium:
	// written tokens then price at InputPerMillion. Claude: 1.25x and 2x.
	CacheWrite5mPerMillion float64
	CacheWrite1hPerMillion float64
}

// cacheWrite5mRate and cacheWrite1hRate are the per-1M prices a cache-write
// token is billed at.
func (p ModelPricing) cacheWrite5mRate() float64 {
	if p.CacheWrite5mPerMillion > 0 {
		return p.CacheWrite5mPerMillion
	}
	return p.InputPerMillion
}

func (p ModelPricing) cacheWrite1hRate() float64 {
	if p.CacheWrite1hPerMillion > 0 {
		return p.CacheWrite1hPerMillion
	}
	return p.InputPerMillion
}

// cachedRate is the per-1M price a cached input token is billed at.
func (p ModelPricing) cachedRate() float64 {
	if p.CachedInputPerMillion > 0 {
		return p.CachedInputPerMillion
	}
	return p.InputPerMillion
}

// pricingTable is the hardcoded pricing table. Prices are USD per 1M tokens:
// OpenAI and Anthropic entries as of mid-2024, and the models Choir calls as
// researched on 2026-10-14.
// This table changes rarely; update it when providers publish new rates.
var pricingTable = []ModelPricing{
	// --- OpenAI ---
	{Provider: "openai", Model: "gpt-4", InputPerMillion: 30.0, OutputPerMillion: 60.0},
	{Provider: "openai", Model: "gpt-4-turbo", InputPerMillion: 10.0, OutputPerMillion: 30.0},
	{Provider: "openai", Model: "gpt-4o", InputPerMillion: 5.0, OutputPerMillion: 15.0},
	{Provider: "openai", Model: "gpt-4o-mini", InputPerMillion: 0.15, OutputPerMillion: 0.60},
	{Provider: "openai", Model: "gpt-3.5-turbo", InputPerMillion: 0.50, OutputPerMillion: 1.50},

	// --- Anthropic ---
	{Provider: "anthropic", Model: "claude-3-opus", InputPerMillion: 15.0, OutputPerMillion: 75.0},
	{Provider: "anthropic", Model: "claude-3-sonnet", InputPerMillion: 3.0, OutputPerMillion: 15.0},
	{Provider: "anthropic", Model: "claude-3.5-sonnet", InputPerMillion: 3.0, OutputPerMillion: 15.0},
	{Provider: "anthropic", Model: "claude-3-haiku", InputPerMillion: 0.25, OutputPerMillion: 1.25},

	// --- Models Choir calls, researched 2026-10-14 ---
	// Sources, dates and confidence: docs/evidence/model-prices-2026-10-14.md.
	// Prices are the origin's list rate for the model, so a report reads
	// "at list rates"; what a route actually charges (a flat subscription,
	// a plan allowance, a free preview) is in that evidence file.
	//
	// DeepSeek V4.1 Flash: DeepSeek's peak rate (off-peak is half; peak is
	// 01-04 and 06-10 UTC on weekdays). On opencode-go it draws down the
	// Go plan's per-model allowance at the same rates.
	{Provider: "deepseek", Model: "deepseek-v4.1-flash", InputPerMillion: 0.30, CachedInputPerMillion: 0.006, OutputPerMillion: 1.20},
	// DeepSeek V4 Pro (0813): DeepSeek's peak rate.
	{Provider: "deepseek", Model: "deepseek-v4-pro", InputPerMillion: 1.32, CachedInputPerMillion: 0.044, OutputPerMillion: 3.96},
	// GPT-6 Luna: OpenAI API standard tier up to 272K context. The chatgpt
	// route is a flat ChatGPT subscription.
	{Provider: "openai", Model: "gpt-6-luna", InputPerMillion: 0.10, CachedInputPerMillion: 0.01, OutputPerMillion: 0.50},
	// Kimi K2.6: Moonshot's rate as listed on OpenRouter.
	{Provider: "moonshot", Model: "kimi-k2p6", InputPerMillion: 0.95, CachedInputPerMillion: 0.16, OutputPerMillion: 4.00},
	// Jev 1.13: TypeSafe through OpenRouter's Decisions endpoint; output is
	// not billed, and no cached rate is listed.
	{Provider: "typesafe", Model: "jev-1.13", InputPerMillion: 0.042, OutputPerMillion: 0},
	// Jev 1.14 (2026-10-14) at the same rate, observed in usage.cost; the
	// gateway calls the jev-latest alias, which resolves to it.
	{Provider: "typesafe", Model: "jev-1.14", InputPerMillion: 0.042, OutputPerMillion: 0},
	{Provider: "typesafe", Model: "jev-latest", InputPerMillion: 0.042, OutputPerMillion: 0},
	// DeepSeek V4.1 Flash 1017 on Synthetic: its list rate, $0.60 in, $0.03
	// cache read, $1.20 out per million (GET /openai/v1/models, 2026-10-22;
	// docs/problems/synthetic-provider-onboarding-2026-10-22.md). Exact, or
	// the prefix match below prices it at DeepSeek's own rate.
	{Provider: "synthetic", Model: "deepseek-v4.1-flash-1017", InputPerMillion: 0.60, CachedInputPerMillion: 0.03, OutputPerMillion: 1.20},
	// Inkling 2 Mini on Synthetic: the vendor's per-token list rate, $0.08 in,
	// $0.02 cache read, $0.40 out per million (GET /openai/v1/models,
	// 2026-12-09). The subscription includes the model, so this is an
	// estimate at list rate, as the DeepSeek row above. Whether the route
	// reports cached tokens is UNVERIFIED.
	{Provider: "synthetic", Model: "inkling-2-mini", InputPerMillion: 0.08, CachedInputPerMillion: 0.02, OutputPerMillion: 0.40},
	// Claude Haiku 5.5 on Bedrock (2026-11-09): $0.10/M in, $0.50/M out. The
	// cached rate is an estimate at Anthropic's usual tenth of input; caching
	// is confirmed live (a 12k system prefix written, then read back whole).
	// Cache writes bill at Anthropic's multiples of input: 1.25x for the
	// 5-minute lifetime, 2x for the 1-hour one (reads 0.1x).
	{Provider: "bedrock", Model: "us.anthropic.claude-haiku-5-5", InputPerMillion: 0.10, CachedInputPerMillion: 0.01, CacheWrite5mPerMillion: 0.125, CacheWrite1hPerMillion: 0.20, OutputPerMillion: 0.50},
	{Provider: "bedrock", Model: "global.anthropic.claude-haiku-5-5", InputPerMillion: 0.10, CachedInputPerMillion: 0.01, CacheWrite5mPerMillion: 0.125, CacheWrite1hPerMillion: 0.20, OutputPerMillion: 0.50},
	// River's published rate for the same DeepSeek snapshots, $0.12 in,
	// $0.0024 cached, $0.48 out per million (console.river.ai/api/public/pricing,
	// 2026-11-09, "preview rates, subject to change"). Matched by provider
	// through LookupProviderPricing, so Synthetic keeps its own entry.
	{Provider: "river", Model: "deepseek-v4.1-flash-1017", InputPerMillion: 0.12, CachedInputPerMillion: 0.0024, OutputPerMillion: 0.48},
	{Provider: "river", Model: "deepseek-v4.1-flash", InputPerMillion: 0.12, CachedInputPerMillion: 0.0024, OutputPerMillion: 0.48},
	//
	// Bedrock (the gateway's daily budget counts these,
	// internal/gateway/paid_budget.go): Haiku 5.5 at the owner's rate, and
	// the Claude 4.x ids the catalog serves at list rates (estimates).
	{Provider: "bedrock", Model: "claude-haiku-5.5", InputPerMillion: 0.10, CachedInputPerMillion: 0.01, CacheWrite5mPerMillion: 0.125, CacheWrite1hPerMillion: 0.20, OutputPerMillion: 0.50},
	{Provider: "bedrock", Model: "claude-haiku-4.5", InputPerMillion: 1.0, CachedInputPerMillion: 0.10, CacheWrite5mPerMillion: 1.25, CacheWrite1hPerMillion: 2.0, OutputPerMillion: 5.0},
	{Provider: "bedrock", Model: "claude-sonnet-4.6", InputPerMillion: 3.0, CachedInputPerMillion: 0.30, CacheWrite5mPerMillion: 3.75, CacheWrite1hPerMillion: 6.0, OutputPerMillion: 15.0},
	{Provider: "bedrock", Model: "claude-opus-4.6", InputPerMillion: 5.0, CachedInputPerMillion: 0.50, CacheWrite5mPerMillion: 6.25, CacheWrite1hPerMillion: 10.0, OutputPerMillion: 25.0},
	// Free previews on opencode-go: found at $0, not unpriced. Free "for a
	// limited time" with no end date; LongCat 2.5 Preview lists at about
	// 0.30/1.20 elsewhere (unverified), Cat Jam has no known origin.
	{Provider: "opencode-go", Model: "longcat-2.5-preview-free", InputPerMillion: 0, OutputPerMillion: 0},
	{Provider: "opencode-go", Model: "cat-jam-free", InputPerMillion: 0, OutputPerMillion: 0},
	// Iceman Contributor, a promotional free model on opencode-go
	// (probed 2026-11-05: usage.cost 0, billing_source go). Rate limits
	// unknown; a 429 fails the thread over to the next pool member.
	{Provider: "opencode-go", Model: "iceman-contributor-free", InputPerMillion: 0, OutputPerMillion: 0},
	{Provider: "opencode-go", Model: "beam-free", InputPerMillion: 0, OutputPerMillion: 0},
	// SubQ Savant 1.4 Free: retired from the catalogue on 2026-12-24 (410
	// ModelDeprecated); its zero-rate row stays so historical calls still
	// price at $0.
	{Provider: "opencode-go", Model: "subq-savant-1.4-free", InputPerMillion: 0, OutputPerMillion: 0},
	// Devin SWE models: the two rows below are kept only so past calls still
	// price at zero. Devin was removed as a provider on 2026-12-10 (owner;
	// the vendor blocked the account on 2026-12-08); nothing calls it now, so
	// these rows are not to be replaced with paid rates. Effort variants
	// (swe-2-flash-medium, ...) match by prefix.
	{Provider: "devin", Model: "swe-2-flash", InputPerMillion: 0, OutputPerMillion: 0},
	{Provider: "devin", Model: "swe-2", InputPerMillion: 0, OutputPerMillion: 0},
	// Inkling 2 Small, OpenRouter's free model (owner 2026-11-09; listing
	// price 0/0). Crouton Alpha, retired 2026-11-09, had the entry before it.
	{Provider: "openrouter", Model: "inkling-2-small:free", InputPerMillion: 0, OutputPerMillion: 0},
	// OpenRouter's free variants (owner 2026-11-05), probed that day at
	// usage.cost 0. The paid nemotron endpoints do not match this entry.
	{Provider: "openrouter", Model: "flint-v1.0:free", InputPerMillion: 0, OutputPerMillion: 0},
	{Provider: "openrouter", Model: "nemotron-3.5-super-vl:free", InputPerMillion: 0, OutputPerMillion: 0},
	// The owner's OpenRouter free models (2026-12-09), listing price 0/0.
	// muse-ember-1.1:free was retired from the catalogue on 2026-12-17; its
	// zero-rate row stays so past calls still price at $0. The paid
	// meta/muse-ember (no :free) is a different rate and does not match: the
	// ids differ by the "-1.1:free" suffix.
	{Provider: "openrouter", Model: "muse-ember-1.1:free", InputPerMillion: 0, OutputPerMillion: 0},
	{Provider: "openrouter", Model: "flint-latest:free", InputPerMillion: 0, OutputPerMillion: 0},
	// The id the Flint alias resolves to today, which the vendor returns as
	// the served model, with or without :free (the prefix covers both).
	// ServedPricingModel prices a free request by the id asked; this row is
	// for a path that has only the served id (the cost ledger), where a paid
	// direct flint-v1.1 request, if one exists, would also read as free.
	{Provider: "openrouter", Model: "flint-v1.1", InputPerMillion: 0, OutputPerMillion: 0},
	// Prime Intellect INTELLECT-4 (free) on OpenRouter (owner 2026-12-24),
	// listing price 0/0. Paid prime-intellect/intellect-4 and its dated
	// canonical slug prime-intellect/intellect-4-20261218 lack the ":free"
	// suffix and do not match this row; ServedPricingModel prices a free
	// request by the requested ":free" id.
	{Provider: "openrouter", Model: "intellect-4:free", InputPerMillion: 0, OutputPerMillion: 0},
}

// ServedPricingModel is the model id a finished call is priced by. A request
// for a free id (ending ":free" or "-free", with its own table row priced at
// zero) is priced by that id: the vendor reports the id it resolved to or
// served ("recursive/flint-v1.1" for the Flint alias, Muse Ember without
// ":free"), which names neither the free row nor tells a free call from a
// paid one. Any other request is priced by the served id (the requested id
// when none was reported), so a paid "meta/muse-ember-1.1" does not match the
// free row and is unpriced until it has its own.
func ServedPricingModel(providerName, requested, served string) string {
	requested, served = strings.TrimSpace(requested), strings.TrimSpace(served)
	r := strings.ToLower(requested)
	if strings.HasSuffix(r, ":free") || strings.HasSuffix(r, "-free") {
		if e, ok := LookupProviderPricing(providerName, requested); ok && e.InputPerMillion == 0 && e.OutputPerMillion == 0 && e.CachedInputPerMillion == 0 {
			return requested
		}
	}
	if served == "" {
		return requested
	}
	return served
}

// LookupPricing returns the pricing entry for the given model identifier. The
// match is case-insensitive and prefix-based so dated model snapshots
// (e.g. "gpt-4o-2024-08-06", "claude-3-5-sonnet-20240620") resolve to their
// base pricing entry. Returns the entry and true when a match is found.
func LookupPricing(model string) (ModelPricing, bool) {
	return lookupIn(pricingTable, model)
}

// LookupProviderPricing prefers the entry the named provider charges for
// the model: the same model can cost different amounts on different routes
// (DeepSeek V4.1 Flash 1017 on River is a fifth of Synthetic's rate). With
// no entry for that provider it falls back to LookupPricing.
func LookupProviderPricing(providerName, model string) (ModelPricing, bool) {
	providerName = strings.ToLower(strings.TrimSpace(providerName))
	var own []ModelPricing
	for _, entry := range pricingTable {
		if strings.ToLower(entry.Provider) == providerName {
			own = append(own, entry)
		}
	}
	if entry, ok := lookupIn(own, model); ok {
		return entry, true
	}
	return LookupPricing(model)
}

func lookupIn(table []ModelPricing, model string) (ModelPricing, bool) {
	model = strings.ToLower(strings.TrimSpace(model))
	// A provider-qualified id ("typesafe/jev-1.13") prices as its model.
	if i := strings.LastIndex(model, "/"); i >= 0 {
		model = model[i+1:]
	}
	if model == "" {
		return ModelPricing{}, false
	}
	// First try an exact match.
	for _, entry := range table {
		if strings.ToLower(entry.Model) == model {
			return entry, true
		}
	}
	// Then try prefix matching so dated variants resolve to the base entry.
	// Iterate longest-first so "claude-3.5-sonnet" wins over "claude-3".
	sorted := make([]ModelPricing, len(table))
	copy(sorted, table)
	// Simple insertion sort by descending model length.
	for i := 1; i < len(sorted); i++ {
		for j := i; j > 0 && len(sorted[j].Model) > len(sorted[j-1].Model); j-- {
			sorted[j], sorted[j-1] = sorted[j-1], sorted[j]
		}
	}
	for _, entry := range sorted {
		key := strings.ToLower(entry.Model)
		if strings.HasPrefix(model, key) {
			return entry, true
		}
	}
	// Handle the anthropic dated-snapshot naming convention where dots are
	// replaced with hyphens (e.g. "claude-3-5-sonnet-20240620" should match
	// "claude-3.5-sonnet"). Normalize both sides by stripping hyphens and
	// dots before comparing prefixes.
	normalizedModel := stripSeparators(model)
	for _, entry := range sorted {
		key := stripSeparators(strings.ToLower(entry.Model))
		if key != "" && strings.HasPrefix(normalizedModel, key) {
			return entry, true
		}
	}
	return ModelPricing{}, false
}

func stripSeparators(s string) string {
	s = strings.ReplaceAll(s, "-", "")
	s = strings.ReplaceAll(s, ".", "")
	s = strings.ReplaceAll(s, "_", "")
	return s
}

// KnownModels returns the list of models with pricing entries. This is useful
// for API responses that enumerate which models have cost estimates.
func KnownModels() []ModelPricing {
	out := make([]ModelPricing, len(pricingTable))
	copy(out, pricingTable)
	return out
}
