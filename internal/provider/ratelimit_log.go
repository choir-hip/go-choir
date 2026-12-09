package provider

import (
	"encoding/json"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/modelcatalog"
)

// The rate-limit header logger: slice 1 of the learned pacer
// (docs/definitions/choir-learned-pacer-2026-12-09.md). One journal line per
// provider, catalogued model, exact status and changed tuple of the
// allow-listed rate-limit headers a provider sent, so the scope and reset of
// each limit are read, not guessed. It decides nothing.
//
// The hook cannot fail, block or slow a call, or consume or alter a response:
// it reads only header or metadata maps already in memory, never a body; it
// allocates nothing that scales with header size (the allow-list is fixed,
// every value is capped before it is parsed); it builds the line under the
// dedupe lock, releases the lock, then logs; and a recover is a backstop for
// a bug, not the safety argument.

var (
	rateLimitNow  = time.Now
	rateLimitLogf = log.Printf
	// rateLimitState is the dedupe memory, replaced whole by tests.
	rateLimitState = newRateLimitDedupe()
)

const (
	rateLimitFloor     = time.Minute // per steady key, and per transition scope
	rateLimitMaxValue  = 64          // longest value looked at at all
	rateLimitMaxNumber = 16          // longest plain number logged
	rateLimitMaxModel  = 128         // longest model name looked up
	rateLimitMaxFrame  = 64 << 10    // a larger end-stream frame is not read
	rateLimitMaxQuotas = 8 << 10     // a larger x-synthetic-quotas is not read
)

// rateLimitFieldDef is one allow-listed header: its lowercase wire name, the
// log field name, and whether its value is part of the change tuple (Limit
// and Reset are; Remaining changes every call; Retry-After is a countdown).
type rateLimitFieldDef struct {
	wire    string
	field   string
	inTuple string // "value", "name" or "" (not in the tuple)
}

var rateLimitAllowList = []rateLimitFieldDef{
	{"retry-after", "retry_after", "name"},
	{"x-ratelimit-limit", "x_ratelimit_limit", "value"},
	{"x-ratelimit-remaining", "x_ratelimit_remaining", ""},
	{"x-ratelimit-reset", "x_ratelimit_reset", "value"},
	{"x-ratelimit-limit-requests", "x_ratelimit_limit_requests", "value"},
	{"x-ratelimit-limit-tokens", "x_ratelimit_limit_tokens", "value"},
	{"x-ratelimit-remaining-requests", "x_ratelimit_remaining_requests", ""},
	{"x-ratelimit-remaining-tokens", "x_ratelimit_remaining_tokens", ""},
	{"x-ratelimit-reset-requests", "x_ratelimit_reset_requests", "value"},
	{"x-ratelimit-reset-tokens", "x_ratelimit_reset_tokens", "value"},
}

type rateLimitKey struct {
	provider, model string
	status          int
	frame           bool
}

// rateLimitScope is a key without the status: the last status seen and the
// transition floor live here.
type rateLimitScope struct {
	provider, model string
	frame           bool
}

type rateLimitKeyState struct {
	tuple    string
	steadyAt time.Time
}

type rateLimitDedupe struct {
	mu    sync.Mutex
	keys  map[rateLimitKey]*rateLimitKeyState
	last  map[rateLimitScope]int
	trans map[rateLimitScope]time.Time
}

func newRateLimitDedupe() *rateLimitDedupe {
	return &rateLimitDedupe{
		keys:  map[rateLimitKey]*rateLimitKeyState{},
		last:  map[rateLimitScope]int{},
		trans: map[rateLimitScope]time.Time{},
	}
}

func (d *rateLimitDedupe) size() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.keys) + len(d.last) + len(d.trans)
}

// decide reports whether this observation writes a line, and records it. A
// new key, or a changed tuple after the key's own floor, is a steady line; a
// status change after the scope's own floor is a transition line. The lock is
// held for the map work only.
func (d *rateLimitDedupe) decide(k rateLimitKey, tuple string, now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	sc := rateLimitScope{k.provider, k.model, k.frame}
	prev, hadPrev := d.last[sc]
	d.last[sc] = k.status
	st := d.keys[k]
	if st == nil {
		d.keys[k] = &rateLimitKeyState{tuple: tuple, steadyAt: now}
		return true
	}
	if tuple != st.tuple && now.Sub(st.steadyAt) >= rateLimitFloor {
		st.tuple, st.steadyAt = tuple, now
		return true
	}
	if hadPrev && prev != k.status {
		if at, ok := d.trans[sc]; !ok || now.Sub(at) >= rateLimitFloor {
			d.trans[sc] = now
			st.tuple = tuple
			return true
		}
	}
	return false
}

// --- the catalogue set, keyed by (provider, id) ---

type rateLimitCatalogKey struct{ provider, id string }

var (
	rateLimitCatalogOnce sync.Once
	rateLimitCatalog     map[rateLimitCatalogKey]struct{}
	rateLimitDevinIDs    []string // longest first
)

func rateLimitModel(provider, model string) (string, bool) {
	if len(model) == 0 || len(model) > rateLimitMaxModel || len(provider) > rateLimitMaxModel {
		return "", false
	}
	rateLimitCatalogOnce.Do(func() {
		rateLimitCatalog = map[rateLimitCatalogKey]struct{}{}
		for _, m := range modelcatalog.SupportedModels() {
			rateLimitCatalog[rateLimitCatalogKey{m.Provider, m.ID}] = struct{}{}
			if m.Provider == "devin" {
				rateLimitDevinIDs = append(rateLimitDevinIDs, m.ID)
			}
		}
		sort.Slice(rateLimitDevinIDs, func(i, j int) bool { return len(rateLimitDevinIDs[i]) > len(rateLimitDevinIDs[j]) })
	})
	if _, ok := rateLimitCatalog[rateLimitCatalogKey{provider, model}]; ok {
		return model, true
	}
	if provider == "devin" {
		// the uid carries an effort suffix the catalogue lacks.
		for _, id := range rateLimitDevinIDs {
			if strings.HasPrefix(model, id+"-") {
				return id, true
			}
		}
	}
	return "", false
}

// --- values ---

var rateLimitNumber = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// rateLimitValue returns the loggable form of a header value, or false. Never
// strconv.ParseFloat: it accepts Inf, NaN and hex floats.
func rateLimitValue(raw string) (string, bool) {
	if len(raw) > rateLimitMaxValue {
		return "", false
	}
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", false
	}
	if len(v) <= rateLimitMaxNumber && rateLimitNumber.MatchString(v) {
		return v, true
	}
	if c := v[0]; (c >= '0' && c <= '9') || c == '.' {
		if d, err := time.ParseDuration(v); err == nil && d >= 0 {
			return d.String(), true
		}
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.Format(time.RFC3339), true
	}
	if t, err := http.ParseTime(v); err == nil {
		return t.UTC().Format(time.RFC3339), true
	}
	return "", false
}

// rateLimitRFC3339 keeps a valid RFC 3339 value byte for byte, else drops it.
func rateLimitRFC3339(raw string) (string, bool) {
	if len(raw) == 0 || len(raw) > rateLimitMaxValue {
		return "", false
	}
	if _, err := time.Parse(time.RFC3339, raw); err != nil {
		return "", false
	}
	return raw, true
}

// rateLimitParts is what one observation reads: the line fields in order and
// the change tuple.
type rateLimitParts struct {
	fields strings.Builder
	tuple  strings.Builder
}

func (p *rateLimitParts) add(def rateLimitFieldDef, value string) {
	p.fields.WriteByte(' ')
	p.fields.WriteString(def.field)
	p.fields.WriteByte('=')
	p.fields.WriteString(value)
	switch def.inTuple {
	case "value":
		p.tuple.WriteString(def.field + "=" + value + ";")
	case "name":
		p.tuple.WriteString(def.field + ";")
	}
}

func (p *rateLimitParts) addExtra(field, value string, inTuple bool) {
	p.fields.WriteString(" " + field + "=" + value)
	if inTuple {
		p.tuple.WriteString(field + "=" + value + ";")
	}
}

// --- the hooks ---

// logRateLimitHeaders logs the allow-listed rate-limit headers of a model-call
// response. It reads the header map and nothing else.
func logRateLimitHeaders(provider, model string, status int, h http.Header) {
	defer func() { _ = recover() }()
	id, ok := rateLimitModel(provider, model)
	if !ok {
		return
	}
	var parts rateLimitParts
	for _, def := range rateLimitAllowList {
		vals := h[http.CanonicalHeaderKey(def.wire)]
		if len(vals) == 0 {
			continue
		}
		if v, ok := rateLimitValue(vals[0]); ok {
			parts.add(def, v)
		}
	}
	if provider == "synthetic" {
		rateLimitSyntheticFields(&parts, h)
	}
	rateLimitEmit(provider, id, status, false, &parts)
}

// logRateLimitFrame logs the rate-limit metadata of a Devin Connect end-stream
// frame, which rides a 200. Its map keys are raw, not canonicalised; two
// spellings of one name resolve to the lexicographically first key.
func logRateLimitFrame(provider, model string, status int, md map[string][]string) {
	defer func() { _ = recover() }()
	id, ok := rateLimitModel(provider, model)
	if !ok {
		return
	}
	var parts rateLimitParts
	for _, def := range rateLimitAllowList {
		best := ""
		var vals []string
		for k, v := range md {
			if len(k) == len(def.wire) && strings.EqualFold(k, def.wire) && len(v) > 0 && (vals == nil || k < best) {
				best, vals = k, v
			}
		}
		if vals == nil {
			continue
		}
		if v, ok := rateLimitValue(vals[0]); ok {
			parts.add(def, v)
		}
	}
	rateLimitEmit(provider, id, status, true, &parts)
}

// logRateLimitDevinTrailer reads the metadata of an end-stream payload the
// stream already holds. A payload over the cap is not read.
func logRateLimitDevinTrailer(modelUID string, payload []byte) {
	defer func() { _ = recover() }()
	if len(payload) == 0 || len(payload) > rateLimitMaxFrame {
		return
	}
	var t struct {
		Metadata map[string][]string `json:"metadata"`
	}
	if json.Unmarshal(payload, &t) != nil {
		return
	}
	logRateLimitFrame("devin", modelUID, http.StatusOK, t.Metadata)
}

func rateLimitSyntheticFields(parts *rateLimitParts, h http.Header) {
	raw := h.Get("x-synthetic-quotas")
	if raw == "" || len(raw) > rateLimitMaxQuotas {
		return
	}
	var q struct {
		Subscription struct {
			Limit    int `json:"limit"`
			Requests int `json:"requests"`
		} `json:"subscription"`
		Plan struct {
			PercentRemaining *float64 `json:"percentRemaining"`
			NextRegenAt      string   `json:"nextRegenAt"`
		} `json:"planWeeklyLimit"`
	}
	if json.Unmarshal([]byte(raw), &q) != nil || q.Plan.PercentRemaining == nil {
		return
	}
	if p := *q.Plan.PercentRemaining; p >= 0 && p <= 1e6 {
		parts.addExtra("synthetic_percent_remaining", strconv.FormatFloat(p, 'f', 4, 64), false)
	}
	if q.Subscription.Requests >= 0 && q.Subscription.Limit >= 0 {
		parts.addExtra("synthetic_subscription_requests", strconv.Itoa(q.Subscription.Requests), false)
		parts.addExtra("synthetic_subscription_limit", strconv.Itoa(q.Subscription.Limit), false)
	}
	if v, ok := rateLimitRFC3339(q.Plan.NextRegenAt); ok {
		parts.addExtra("synthetic_next_regen", v, true)
	}
}

// rateLimitEmit decides under the dedupe lock, then logs with nothing held.
func rateLimitEmit(provider, model string, status int, frame bool, parts *rateLimitParts) {
	k := rateLimitKey{provider: provider, model: model, status: status, frame: frame}
	if !rateLimitState.decide(k, parts.tuple.String(), rateLimitNow()) {
		return
	}
	marker := ""
	if frame {
		marker = " frame=end"
	}
	line := "provider: ratelimit provider=" + provider + " model=" + model + " status=" + strconv.Itoa(status) + marker + parts.fields.String()
	rateLimitLogf("%s", line)
}
