package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yusefmosiah/go-choir/internal/modelcatalog"
	"github.com/yusefmosiah/go-choir/internal/provider"
)

// AttemptReceipt is private host accounting. Admission is a completeness
// witness, never a charge. Count dispatched outcomes by (call_id, attempt).
// Missing numbers are unknown. Cache components are subsets of whole input.
type AttemptReceipt struct {
	Schema             string      `json:"schema"`
	WriterID           string      `json:"writer_id"`
	Sequence           uint64      `json:"sequence"`
	CallID             string      `json:"call_id"`
	Attempt            int         `json:"attempt"`
	Final              bool        `json:"final"`
	Dispatched         bool        `json:"dispatched"`
	OccurredAt         time.Time   `json:"occurred_at"`
	Stage              string      `json:"stage"`
	ComputerID         string      `json:"computer_id"`
	Desk               string      `json:"desk,omitempty"`
	RunHash            string      `json:"run_sha256,omitempty"`
	Site               string      `json:"site,omitempty"`
	Provider           string      `json:"provider"`
	RequestedModel     string      `json:"requested_model,omitempty"`
	SelectedModel      string      `json:"selected_model,omitempty"`
	ServedModel        string      `json:"served_model,omitempty"`
	ServedProvider     string      `json:"served_provider,omitempty"`
	Status             string      `json:"status"`
	HTTPStatus         int         `json:"http_status,omitempty"`
	ErrorClass         string      `json:"error_class,omitempty"`
	LatencyMS          int64       `json:"latency_ms"`
	QueuedMS           *int64      `json:"queued_ms,omitempty"`
	UpstreamMS         *int64      `json:"upstream_ms,omitempty"`
	UsageSource        string      `json:"usage_source"`
	InputTokens        *int        `json:"input_tokens,omitempty"`
	OutputTokens       *int        `json:"output_tokens,omitempty"`
	CachedInputTokens  *int        `json:"cached_input_tokens,omitempty"`
	CacheWrite5mTokens *int        `json:"cache_write_5m_tokens,omitempty"`
	CacheWrite1hTokens *int        `json:"cache_write_1h_tokens,omitempty"`
	UnsplitWriteTokens *int        `json:"cache_write_unsplit_tokens,omitempty"`
	CostUSD            json.Number `json:"cost_usd,omitempty"`
}

// GuestAttribution deliberately has no counters. Join only within an
// authenticated computer's tape and only to unanimous run-level evidence.
type GuestAttribution struct{ ComputerID, Run, Desk, Incident, Decision string }

type runKey struct{ computer, hash string }
type GuestRuns struct{ byRun map[runKey]GuestAttribution }

// IndexGuestRuns builds one index for a window. Leave a permanent zero
// value at any ambiguous key, even when a later row repeats a prior claim.
func IndexGuestRuns(refs []GuestAttribution) GuestRuns {
	idx := GuestRuns{make(map[runKey]GuestAttribution)}
	for _, g := range refs {
		if g.ComputerID == "" || g.Run == "" {
			continue
		}
		key := runKey{g.ComputerID, sha256Digest([]byte(g.Run))}
		if prev, ok := idx.byRun[key]; ok && prev != g {
			idx.byRun[key] = GuestAttribution{}
			continue
		}
		idx.byRun[key] = g
	}
	return idx
}

// MatchRun supplies correlation only. The caller must first restrict both
// sources to authorized computers and the relevant time window.
func (idx GuestRuns) MatchRun(r AttemptReceipt) (GuestAttribution, bool) {
	g, ok := idx.byRun[runKey{r.ComputerID, r.RunHash}]
	if !ok || g.Run == "" || r.Desk == "" || identifier(g.Desk) != r.Desk || r.Status == "admitted" {
		return GuestAttribution{}, false
	}
	return g, true
}

type attemptJournal struct {
	file *jevReceiptWriter
	id   string
	mu   sync.Mutex
	seq  uint64
}

func newAttemptJournal(legacyPath string) *attemptJournal {
	return &attemptJournal{file: newJevReceiptWriter(filepath.Join(filepath.Dir(legacyPath), "inference-attempts.jsonl")), id: uuid.NewString()}
}

// Reuse the private append primitive. Order sequence numbers with appends,
// then sync outside the lock. Lost rows leave holes. Never retry inference
// or change a provider outcome because diagnostics failed.
func (j *attemptJournal) write(r AttemptReceipt) {
	if j == nil {
		return
	}
	j.mu.Lock()
	j.seq++
	r.WriterID, r.Sequence = j.id, j.seq
	line, err := json.Marshal(r)
	if err == nil {
		f, e := j.file.append(line)
		j.mu.Unlock()
		err = e
		if err == nil {
			err = errors.Join(f.Sync(), f.Close())
		}
	} else {
		j.mu.Unlock()
	}
	if err != nil {
		log.Printf("gateway: incomplete attempt journal writer=%s sequence=%d", r.WriterID, r.Sequence)
	}
}

type attemptCall struct {
	j                   *attemptJournal
	row                 AttemptReceipt
	startTime, upstream time.Time
}

// Only public vocabulary may appear literally. A syntactically valid
// model, desk or site can still contain a credential or a private ARN.
var publicAttemptNames = func() map[string]bool {
	names := map[string]bool{}
	for _, m := range modelcatalog.SupportedModels() {
		names[m.ID] = true
		names[m.Provider] = true
	}
	for _, name := range []string{jevModel, anthropicDefaultModel, "anthropic", "openrouter", "host", "texture", "management", "research", "engineering", "mail", "autoradio", "front_importance", "event_layer", "desk_cast_judge", "desk_mcp", "inert_judge", "oped_gate", "subcall_judge", "support_judge"} {
		names[name] = true
	}
	return names
}()

func identifier(s string) string {
	if s == "" || s == "-" || s == "unknown" {
		return ""
	}
	if publicAttemptNames[s] {
		return s
	}
	return "sha256:" + sha256Digest([]byte(s))
}

func (j *attemptJournal) start(stage, computer, desk, run, site, p, model string) *attemptCall {
	now := time.Now()
	r := AttemptReceipt{
		Schema: "choir.gateway_attempt.v1", CallID: uuid.NewString(), OccurredAt: now.UTC(),
		Stage: stage, ComputerID: computer, Desk: identifier(desk), Site: identifier(site),
		Provider: identifier(p), RequestedModel: identifier(model), Status: "admitted", UsageSource: "unknown",
	}
	if run != "" && run != "-" {
		r.RunHash = sha256Digest([]byte(run))
	}
	j.write(r)
	return &attemptCall{j: j, row: r, startTime: now}
}

func (c *attemptCall) dispatch(model string) func(int) {
	if c.row.Dispatched {
		c.end(false, errors.New("retry"))
		c.startTime = time.Now()
	}
	c.row.HTTPStatus, c.row.UpstreamMS, c.row.ErrorClass = 0, nil, ""
	c.row.Attempt++
	c.row.Dispatched = true
	c.row.SelectedModel = identifier(model)
	c.upstream = time.Now()
	c.row.OccurredAt = c.upstream.UTC()
	return func(status int) { c.row.HTTPStatus = status }
}

func (c *attemptCall) end(final bool, err error) {
	r := c.row
	r.Final = final
	r.LatencyMS = time.Since(c.startTime).Milliseconds()
	if r.Dispatched && r.UpstreamMS == nil {
		r.UpstreamMS = new(time.Since(c.upstream).Milliseconds())
	}
	r.Status = "succeeded"
	if err != nil {
		r.Status = "failed"
		if !r.Dispatched {
			r.Status = "refused"
		}
		if r.ErrorClass == "" {
			var open *breakerOpenError
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				r.ErrorClass = "timeout"
			case errors.Is(err, context.Canceled):
				r.ErrorClass = "cancelled"
			case r.HTTPStatus >= 300:
				r.ErrorClass = "http"
			case !r.Dispatched && errors.As(err, &open):
				r.ErrorClass = "circuit_open"
			case !r.Dispatched && provider.IsQuotaExhausted(err):
				r.ErrorClass = "quota"
			case !r.Dispatched:
				r.ErrorClass = "local"
			case r.HTTPStatus == 0:
				r.ErrorClass = "transport"
			default:
				r.ErrorClass = "response"
			}
		}
	}
	c.j.write(r)
}

func (c *attemptCall) finish(resp *provider.LLMResponse, err error) {
	if resp != nil {
		r := &c.row
		r.ServedModel = identifier(resp.ReportedModel)
		r.ServedProvider = identifier(resp.ProviderName)
		u := resp.Usage
		// The normalized struct loses presence for zero totals and write
		// lifetimes. Never infer a free call from an empty usage struct.
		if u.InputTokens > 0 {
			r.InputTokens = &u.InputTokens
		}
		if u.OutputTokens > 0 {
			r.OutputTokens = &u.OutputTokens
		}
		if u.CacheReported && !resp.CacheReadUnknown {
			r.CachedInputTokens = &u.CachedInputTokens
		}
		if u.CacheWrite5mTokens > 0 {
			r.CacheWrite5mTokens = &u.CacheWrite5mTokens
		}
		if resp.UnsplitWriteTokens > 0 {
			r.UnsplitWriteTokens = &resp.UnsplitWriteTokens
		}
		if known := u.CacheWrite1hTokens - resp.UnsplitWriteTokens; known > 0 {
			r.CacheWrite1hTokens = &known
		}
		if r.InputTokens != nil || r.OutputTokens != nil || u.CacheReported {
			r.UsageSource = "provider_normalized"
		}
	}
	c.end(true, err)
}

type observedInference struct {
	provider.Provider
	call *attemptCall
}

func (h *Handler) observeInference(p provider.Provider, r *http.Request, computer, model, stage string) provider.Provider {
	if h.attempts == nil {
		return p
	}
	return observedInference{p, h.attempts.start(stage, computer, r.Header.Get("X-Choir-Desk"), r.Header.Get("X-Choir-Run"), "", p.Name(), model)}
}

func (p observedInference) Call(ctx context.Context, req provider.LLMRequest) (*provider.LLMResponse, error) {
	resp, err := p.Provider.Call(provider.WithInferenceAttempts(ctx, p.call.dispatch), req)
	p.call.finish(resp, err)
	return resp, err
}
func (p observedInference) Stream(ctx context.Context, req provider.LLMRequest, chunk func(provider.StreamChunk)) (*provider.LLMResponse, error) {
	resp, err := p.Provider.Stream(provider.WithInferenceAttempts(ctx, p.call.dispatch), req, chunk)
	p.call.finish(resp, err)
	return resp, err
}

// SetInferenceJournal shares the host journal across both inference routes
// and both Jev routes, even when the Jev route is disabled.
func (h *Handler) SetInferenceJournal(t *JevTransport) {
	if t == nil || t.receipts == nil {
		log.Print("gateway: incomplete attempt journal configuration")
		return
	}
	h.attempts = newAttemptJournal(t.receipts.path)
	t.attempts = h.attempts
}

func (c *attemptCall) jevUsage(body []byte) {
	var meta struct {
		Model    string `json:"model"`
		Provider string `json:"provider"`
		Usage    *struct {
			Input   *int `json:"input_tokens"`
			Output  *int `json:"output_tokens"`
			Details struct {
				Cached *int `json:"cached_tokens"`
			} `json:"input_tokens_details"`
			Cost json.RawMessage `json:"cost"`
		} `json:"usage"`
	}
	if json.Unmarshal(body, &meta) != nil {
		return
	}
	r := &c.row
	r.ServedModel = identifier(meta.Model)
	r.ServedProvider = identifier(meta.Provider)
	u := meta.Usage
	if u == nil {
		return
	}
	if u.Input != nil && *u.Input >= 0 {
		r.InputTokens = u.Input
		if v := u.Details.Cached; v != nil && *v >= 0 && *v <= *u.Input {
			r.CachedInputTokens = v
		}
	}
	if u.Output != nil && *u.Output >= 0 {
		r.OutputTokens = u.Output
	}
	if len(u.Cost) > 0 && u.Cost[0] >= '0' && u.Cost[0] <= '9' {
		n := json.Number(u.Cost)
		if _, err := n.Float64(); err == nil {
			r.CostUSD = n
		}
	}
	if r.InputTokens != nil || r.OutputTokens != nil || r.CostUSD != "" {
		r.UsageSource = "openrouter_decisions"
	}
}

// The relay's existing counters exclude cache components from input and
// lose zero presence. Never put its abort estimate into observed usage.
func (c *attemptCall) relayUsage(u relayUsage, model string) {
	r := &c.row
	r.ServedModel = identifier(model)
	if r.ServedModel != "" {
		r.ServedProvider = "anthropic"
	}
	if u.InputTokens > 0 && u.CachedInputTokens <= math.MaxInt-u.InputTokens && u.CacheCreationTokens <= math.MaxInt-u.InputTokens-u.CachedInputTokens {
		r.InputTokens = new(int(u.InputTokens + u.CachedInputTokens + u.CacheCreationTokens))
	}
	if u.OutputTokens > 0 && u.OutputTokens <= math.MaxInt {
		r.OutputTokens = new(int(u.OutputTokens))
	}
	if u.CachedInputTokens > 0 && u.CachedInputTokens <= math.MaxInt {
		r.CachedInputTokens = new(int(u.CachedInputTokens))
	}
	if u.CacheCreationTokens > 0 && u.CacheCreationTokens <= math.MaxInt {
		r.UnsplitWriteTokens = new(int(u.CacheCreationTokens))
	}
	if r.InputTokens != nil || r.OutputTokens != nil || r.CachedInputTokens != nil || r.UnsplitWriteTokens != nil {
		r.UsageSource = "anthropic_relay"
	}
}
