package toolregistry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/yusefmosiah/go-choir/internal/modelcatalog"
	"hash/fnv"
	"log"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// InjectUserTurnsFunc allows the runtime to splice additional user turns into a
// running loop between model iterations. This is used for runtime-owned inbox
// delivery: queued messages are threaded in as normal user turns rather than
// polled by the agent.
type InjectUserTurnsFunc func(finalCheckpoint bool) ([]json.RawMessage, error)

// ToolLoopMemoryHooks lets the runtime persist and rebuild provider context
// around the tool loop without making the tool loop depend on a storage layer.
type ToolLoopMemoryHooks struct {
	BeforeProviderCall func(ctx context.Context, messages []json.RawMessage) ([]json.RawMessage, error)
	AfterAppendMessage func(ctx context.Context, role string, msg json.RawMessage) error
	OnProviderError    func(ctx context.Context, messages []json.RawMessage, err error) ([]json.RawMessage, bool, error)
	// AfterAppendInjected, when set, is called once with several runtime
	// injections appended at the same moment, instead of AfterAppendMessage
	// once for each: they are written together (one tape op). It is never
	// used to delay a write.
	AfterAppendInjected func(ctx context.Context, role string, msgs []json.RawMessage) error
}

type ToolLoopCompletionState struct {
	Messages  []json.RawMessage
	FinalText string
	Attempts  int
}

type ToolLoopCompletionGuardResult struct {
	Continue    bool
	Reason      string
	Instruction string
	// Waited says the guard waited for an outside event (a capsule job's
	// end) and Instruction reports it: the turn resumes, and the wait is
	// not a retry of the guard's reminder (bounded by maxCompletionGuardWaits).
	Waited bool
	// Terminal, from a batch wait, says the wait itself committed the run's
	// terminal fate (an engineer's Complete kept while management judged its
	// candidate): the loop ends as after a terminal tool, with no model call.
	Terminal bool
}

type ToolLoopCompletionGuardFunc func(ctx context.Context, state ToolLoopCompletionState) (ToolLoopCompletionGuardResult, error)

// ToolLoopBatchWaitFunc runs after a tool batch that was neither terminal
// nor passivating. ok=true with Continue says it waited for an outside event
// (a capsule job the batch's cell looked at) and Instruction reports it: the
// loop appends the instruction and calls the model, with no model turn
// between the batch and the wait. ok=false continues the loop as usual.
type ToolLoopBatchWaitFunc func(ctx context.Context, calls []types.ToolCall, results []types.ToolResult) (ToolLoopCompletionGuardResult, bool, error)

type ToolLoopParkState struct {
	Messages  []json.RawMessage
	FinalText string
	Attempts  int
}

type ToolLoopParkResult struct {
	Continue  bool
	Passivate bool
	Reason    string
}

type ToolLoopParkWaiterFunc func(ctx context.Context, state ToolLoopParkState) (ToolLoopParkResult, error)

var ErrToolLoopPassivated = errors.New("tool loop passivated")

type ToolLoopPassivatedError struct {
	Reason string
}

func (e *ToolLoopPassivatedError) Error() string {
	reason := strings.TrimSpace(e.Reason)
	if reason == "" {
		return ErrToolLoopPassivated.Error()
	}
	return ErrToolLoopPassivated.Error() + ": " + reason
}

func (e *ToolLoopPassivatedError) Unwrap() error {
	return ErrToolLoopPassivated
}

type toolLoopOptions struct {
	memoryHooks    ToolLoopMemoryHooks
	llmConfig      provideriface.LLMSelection
	conversationID string
	// cacheLabel and cacheScope name the prompt-cache thread
	// (WithToolLoopPromptCache).
	cacheLabel string
	cacheScope string
	// promptVersion and recordSystemPrompt: toolloop_prompt_record.go.
	promptVersion      string
	recordSystemPrompt SystemPromptRecorder
	// fallbackLLMConfigs are the pool members after llmConfig, in order. A
	// failover-class provider error moves the rest of the run to the first
	// one (docs/model-pools-design-2026-10-12.md).
	fallbackLLMConfigs []provideriface.LLMSelection

	initialToolChoice string
	// providerCallTimeout bounds each model call (0: none beyond ctx). A
	// management task sets it below its deadline (management delegation
	// R2-9), so one slow call cannot take the whole task.
	providerCallTimeout    time.Duration
	terminalToolResults    map[string]func(string) bool
	passivatingToolResults map[string]func(string) bool
	completionGuard        ToolLoopCompletionGuardFunc
	parkWaiter             ToolLoopParkWaiterFunc
	batchWait              ToolLoopBatchWaitFunc
	providerIncident       ToolLoopProviderIncidentFunc
	quotaLedger            *QuotaLedger
	continuation           ToolLoopContinuationFunc
}

type pendingRequiredTool struct {
	Name        string
	Instruction string
	Attempts    int
}

const maxRequiredNextToolRetries = 2

const maxTokenContinuationRetries = 3

const maxCompletionGuardRetries = 2

// maxCompletionGuardWaits bounds the guard's waits for outside events in
// one run (a desk that starts a job per turn), park resumes included. Each
// wait needs a job that ended, so a run cannot spin here without starting
// jobs; the activation budget bounds the run's time. An engineer that works
// in short jobs waits often: faf32 on b@c waited 13 times in 19.5 minutes
// (docs/evidence/selfdev-trace-reviews-2026-10-25.md, Round 3, N1), so 32
// would cancel such a run before a 60-minute activation ends.
const maxCompletionGuardWaits = 128

const maxToolLoopParkResumes = 16

// maxFinalCheckpointInjections bounds how many times one tool loop re-enters
// the model because the injector had a packet at the final checkpoint. A
// final-checkpoint injection the model answers with another end_turn and no
// tool call also ends the loop at once: the packet stays unprocessed in the
// store for the next wake (paper-token-budget-2026-11-09, section 1.3).
const maxFinalCheckpointInjections = 3

var requiredNextToolCallTimeout = 45 * time.Second

// ToolLoopOption configures optional tool-loop behavior.
type ToolLoopOption func(*toolLoopOptions)

// WithToolLoopMemoryHooks configures durable memory callbacks for context
// persistence, compaction, and context-overflow retry.
func WithToolLoopMemoryHooks(hooks ToolLoopMemoryHooks) ToolLoopOption {
	return func(opts *toolLoopOptions) {
		opts.memoryHooks = hooks
	}
}

// WithToolLoopLLMConfig carries the per-run provider/model choice resolved
// from computer-owned model policy into each provider request.
func WithToolLoopLLMConfig(config provideriface.LLMSelection) ToolLoopOption {
	return func(opts *toolLoopOptions) {
		opts.llmConfig = config
	}
}

// WithToolLoopFallbackLLMConfigs names the models a run may fail over to,
// in order. The loop walks them forward, each at most once, and never
// returns to a member it left.
func WithToolLoopFallbackLLMConfigs(configs []provideriface.LLMSelection) ToolLoopOption {
	return func(opts *toolLoopOptions) {
		opts.fallbackLLMConfigs = append([]provideriface.LLMSelection(nil), configs...)
	}
}

// WithToolLoopConversationID carries the durable run identity into every
// provider request emitted by the loop.
func WithToolLoopConversationID(conversationID string) ToolLoopOption {
	return func(opts *toolLoopOptions) {
		opts.conversationID = strings.TrimSpace(conversationID)
	}
}

// WithToolLoopPromptCache names the thread whose calls share a provider
// prompt cache: label is the desk/role (kept readable in the key), scope
// the desk's identity on its computer (hashed). The loop derives the key
// with PromptCacheKey from what it actually sends, so a new prompt version
// gets a new key. An empty scope sends no key.
func WithToolLoopPromptCache(label, scope string) ToolLoopOption {
	return func(opts *toolLoopOptions) {
		opts.cacheLabel = strings.TrimSpace(label)
		opts.cacheScope = scope
	}
}

// PromptCacheKey is the cache-affinity key for a desk thread at a prompt
// version: "choir-<label>-<scope hash>-<prompt hash>". The scope hash keeps
// owner, computer and agent ids out of provider logs; the prompt hash
// covers the system prompt and the tool definitions, the prefix every call
// of the thread starts with. Byte-identical prefixes give identical keys.
func PromptCacheKey(label, scope, system string, tools []provideriface.ToolDefinition) string {
	if strings.TrimSpace(scope) == "" {
		return ""
	}
	toolsJSON, _ := json.Marshal(tools)
	label = promptCacheLabel(label)
	return "choir-" + label + "-" + shortSHA256(scope) + "-" + shortSHA256(system, string(toolsJSON))
}

// failoverCacheKey is the cache key for a call served by active after a model
// failover. The primary selection keeps the base key; any other selection
// appends "-m" and six hex characters of sha256(provider/model), so every call
// a thread gets from one model shares a key whatever its failover ordinal, and
// different models never share one. The tag adds 8 characters to a key of at
// most 56, within the 64 a provider accepts, and carries no owner or computer
// id.
func failoverCacheKey(base string, primary, active provideriface.LLMSelection) string {
	if base == "" || sameServingSelection(primary, active) {
		return base
	}
	return base + "-m" + shortSHA256(servingSelectionID(active))[:6]
}

func servingSelectionID(sel provideriface.LLMSelection) string {
	return strings.ToLower(strings.TrimSpace(sel.Provider)) + "/" + strings.ToLower(strings.TrimSpace(sel.Model))
}

func sameServingSelection(a, b provideriface.LLMSelection) bool {
	return servingSelectionID(a) == servingSelectionID(b)
}

func promptCacheLabel(label string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(label)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
		if b.Len() >= 24 {
			break
		}
	}
	if b.Len() == 0 {
		return "run"
	}
	return b.String()
}

func shortSHA256(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// WithInitialToolChoice constrains tool use only on the first provider call.
// This is useful for appagents that must take a tool-mediated action before
// ordinary assistant text can be meaningful, while still allowing later turns
// in the same loop to finish naturally after tool results are appended.
func WithInitialToolChoice(choice string) ToolLoopOption {
	return func(opts *toolLoopOptions) {
		opts.initialToolChoice = strings.TrimSpace(choice)
	}
}

// WithTerminalToolResult makes a tool result terminal when the predicate
// accepts its structured output (e.g. an eval result carrying a committed
// terminal assignment fate). The decision reads the result payload, not just
// the tool name.
// WithToolLoopProviderCallTimeout bounds each model call of the loop. A
// call that reaches it fails the loop with ErrProviderCallTimeout.
func WithToolLoopProviderCallTimeout(timeout time.Duration) ToolLoopOption {
	return func(opts *toolLoopOptions) {
		if timeout > 0 {
			opts.providerCallTimeout = timeout
		}
	}
}

// ErrProviderCallTimeout marks a model call that reached the loop's
// per-call timeout.
var ErrProviderCallTimeout = errors.New("model call exceeded its per-call timeout")

func WithTerminalToolResult(name string, predicate func(output string) bool) ToolLoopOption {
	return func(opts *toolLoopOptions) {
		if trimmed := strings.TrimSpace(name); trimmed != "" && predicate != nil {
			if opts.terminalToolResults == nil {
				opts.terminalToolResults = make(map[string]func(string) bool)
			}
			opts.terminalToolResults[trimmed] = predicate
		}
	}
}

// WithPassivatingToolResult passivates this activation when a successful call
// to name produces structured output the predicate accepts (e.g. a desk_go_eval
// result whose receipts carry a committed texture_turn intent). The decision
// reads the result payload, not just the tool name.
func WithPassivatingToolResult(name string, predicate func(output string) bool) ToolLoopOption {
	return func(opts *toolLoopOptions) {
		if trimmed := strings.TrimSpace(name); trimmed != "" && predicate != nil {
			if opts.passivatingToolResults == nil {
				opts.passivatingToolResults = make(map[string]func(string) bool)
			}
			opts.passivatingToolResults[trimmed] = predicate
		}
	}
}

// WithCompletionGuard installs an app-level completion obligation evaluated
// each time the model ends its turn. Returning Continue keeps the loop alive
// with a reminder (bounded by maxCompletionGuardRetries, then the run errors);
// returning Continue=false accepts the turn as the run's result.
func WithCompletionGuard(guard ToolLoopCompletionGuardFunc) ToolLoopOption {
	return func(opts *toolLoopOptions) {
		opts.completionGuard = guard
	}
}

// WithToolBatchWait installs a wait run after each non-terminal tool batch
// (ToolLoopBatchWaitFunc). Its waits count against the completion guard's
// wait bound (maxCompletionGuardWaits), not its retries.
func WithToolBatchWait(wait ToolLoopBatchWaitFunc) ToolLoopOption {
	return func(opts *toolLoopOptions) {
		opts.batchWait = wait
	}
}

// WithParkWaiter lets a caller suspend normal completion until a durable signal
// or idle deadline. The waiter must not call the provider; on Continue=true the
// loop injects runtime-owned user turns and resumes provider calls only after
// new context is available.
func WithParkWaiter(waiter ToolLoopParkWaiterFunc) ToolLoopOption {
	return func(opts *toolLoopOptions) {
		opts.parkWaiter = waiter
	}
}

// Provider quota means switch, never pause (owner, 2026-11-04: "On quota
// issues, we shouldn't stop but switch models. Always continue, never
// pause."; docs/problems/provider-quota-kills-desk-loops-2026-11-04.md).
//
// A typed quota answer moves the run to the next model that can serve it
// and the very next call goes out, with no sleep. The order is the role's
// own pool or fallbacks, then the computer's continuation chain
// (WithContinuationChain: only models the computer's policy allows), and a
// model whose quota is known exhausted (the QuotaLedger) is skipped until
// its reset time. Only when every model of the chain is out of quota at
// once does the loop wait: a bounded retry of the chain with a short
// backoff, told to the runtime as an incident (WithProviderIncident) so it
// is never a silent pause.

// ToolLoopProviderIncidentFunc is told when every model of the run's chain
// is out of quota at once (w is the typed incident, re-sent at each retry
// round) and when the incident ends (w nil, with ended:
// ProviderIncidentCleared when a model answered again,
// ProviderIncidentLoopEnded when the loop ended during it). It must not call
// the provider.
type ToolLoopProviderIncidentFunc func(ctx context.Context, w *types.WaitState, ended string)

// How a provider quota incident ended.
const (
	ProviderIncidentCleared   = "a model answered again"
	ProviderIncidentLoopEnded = "the run ended while every model was out of quota"
)

// WithProviderIncident lets the runtime publish the all-models-exhausted
// incident (obligations surface, the desks' packs, engineering's relay).
func WithProviderIncident(fn ToolLoopProviderIncidentFunc) ToolLoopOption {
	return func(opts *toolLoopOptions) {
		opts.providerIncident = fn
	}
}

// ToolLoopContinuationFunc returns the computer-wide continuation chain: the
// models a run may switch to after its own pool, in order, made only of
// models the computer is allowed to use. It is read once, at the first
// quota the loop meets.
type ToolLoopContinuationFunc func(ctx context.Context) []provideriface.LLMSelection

// WithContinuationChain names the computer's continuation chain.
func WithContinuationChain(fn ToolLoopContinuationFunc) ToolLoopOption {
	return func(opts *toolLoopOptions) {
		opts.continuation = fn
	}
}

// messagesCarryImage reports whether any message holds an image block.
func messagesCarryImage(messages []json.RawMessage) bool {
	for _, raw := range messages {
		var m struct {
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(raw, &m) != nil || len(m.Content) == 0 || m.Content[0] != '[' {
			continue
		}
		var blocks []struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(m.Content, &blocks) != nil {
			continue
		}
		for _, b := range blocks {
			if b.Type == "image" {
				return true
			}
		}
	}
	return false
}

// WithQuotaLedger shares the computer's record of exhausted models between
// its runs, so a model one run found out of quota is skipped by the others
// until it resets. Without one, a loop keeps a private ledger.
func WithQuotaLedger(l *QuotaLedger) ToolLoopOption {
	return func(opts *toolLoopOptions) {
		opts.quotaLedger = l
	}
}

// QuotaLedger records which models are known to be out of quota, until when.
// Safe for concurrent runs; a nil ledger records nothing.
//
// It is also the computer's availability record: a model that failed in a way
// that moves a run to another pool member (a 5xx, a plain 429, a timeout, an
// open circuit) is demoted here too, with a hold that doubles on each
// consecutive failure and ends on its first success, so the next run, on any
// desk of the computer, goes straight past it (docs/problems/pool-routing-
// walks-known-dead-members-2026-11-09.md). Runtime knowledge, not setting.
type QuotaLedger struct {
	mu      sync.Mutex
	until   map[string]time.Time
	strikes map[string]int
	// hard counts consecutive hard failures (a refused key, a model gone).
	hard map[string]int
	// path is the state file the ledger persists to (quota_ledger_state.go);
	// empty: memory only.
	path string
	// source is why a member is held: a provider's own reset, an estimate
	// (no reset named), or a failure demotion.
	source map[string]string
}

// Why a member is held, as QuotaHold.Source names it.
const (
	QuotaHoldProviderReset = "provider_reset"
	QuotaHoldEstimated     = "estimated"
	QuotaHoldFailure       = "failure"
)

// QuotaHold is one member's hold in the ledger, for observability. No
// secrets: a member id, a time and a source.
type QuotaHold struct {
	Member string    `json:"member"`
	Until  time.Time `json:"until"`
	Source string    `json:"source"`
	// Strikes is the consecutive failures behind a failure demotion.
	Strikes int `json:"strikes,omitempty"`
}

// Holds is the ledger's holds still in force at now, by member.
func (l *QuotaLedger) Holds(now time.Time) []QuotaHold {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []QuotaHold{}
	for id, until := range l.until {
		if !until.After(now) {
			continue
		}
		out = append(out, QuotaHold{Member: id, Until: until, Source: l.source[id], Strikes: l.strikes[id]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Member < out[j].Member })
	return out
}

// How long a model that failed (not a quota, which names its own reset) is
// held: failureHoldBase after the first failure, doubling per consecutive
// failure up to failureHoldCap.
const (
	failureHoldBase = time.Minute
	failureHoldCap  = 15 * time.Minute
)

// Demote records a failure of sel at now and holds it for the doubled
// failure hold; it returns the time the hold ends. A hold already longer
// (a quota reset) is kept.
func (l *QuotaLedger) Demote(sel provideriface.LLMSelection, now time.Time) time.Time {
	if l == nil {
		return time.Time{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.initLocked()
	id := servingSelectionID(sel)
	hold := failureHoldBase
	for n := l.strikes[id]; n > 0 && hold < failureHoldCap; n-- {
		hold *= 2
	}
	hold = min(hold, failureHoldCap)
	if l.strikes[id] < 16 {
		l.strikes[id]++
	}
	until := now.Add(hold)
	if cur := l.until[id]; cur.After(until) {
		until = cur
	} else {
		l.setSourceLocked(id, QuotaHoldFailure)
	}
	l.until[id] = until
	l.saveLocked()
	return until
}

// Succeed records that sel answered: its hold and its failure count end.
func (l *QuotaLedger) Succeed(sel provideriface.LLMSelection) {
	if l == nil {
		return
	}
	l.mu.Lock()
	id := servingSelectionID(sel)
	_, held := l.until[id]
	_, struck := l.strikes[id]
	_, hardStruck := l.hard[id]
	delete(l.until, id)
	delete(l.strikes, id)
	delete(l.hard, id)
	delete(l.source, id)
	if held || struck || hardStruck {
		l.saveLocked()
	}
	l.mu.Unlock()
}

// NewQuotaLedger returns an empty ledger.
func NewQuotaLedger() *QuotaLedger { return &QuotaLedger{until: map[string]time.Time{}} }

// Mark records that sel is out of quota until the given time, a reset the
// provider named.
func (l *QuotaLedger) Mark(sel provideriface.LLMSelection, until time.Time) {
	l.MarkSourced(sel, until, false)
}

// MarkSourced is Mark with the hold's source: estimated when the provider
// named no reset and the loop guessed one.
func (l *QuotaLedger) MarkSourced(sel provideriface.LLMSelection, until time.Time, estimated bool) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.until == nil {
		l.until = map[string]time.Time{}
	}
	id := servingSelectionID(sel)
	l.until[id] = until
	if estimated {
		l.setSourceLocked(id, QuotaHoldEstimated)
	} else {
		l.setSourceLocked(id, QuotaHoldProviderReset)
	}
	l.saveLocked()
}

func (l *QuotaLedger) setSourceLocked(id, source string) {
	if l.source == nil {
		l.source = map[string]string{}
	}
	l.source[id] = source
}

// Until is when sel's quota is expected back; zero when sel is not known to
// be exhausted at now.
func (l *QuotaLedger) Until(sel provideriface.LLMSelection, now time.Time) time.Time {
	if l == nil {
		return time.Time{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	id := servingSelectionID(sel)
	until, ok := l.until[id]
	if !ok {
		return time.Time{}
	}
	if !until.After(now) {
		delete(l.until, id)
		delete(l.source, id)
		return time.Time{}
	}
	return until
}

// Forget drops sel's record, so the next call asks the gateway.
func (l *QuotaLedger) Forget(sel provideriface.LLMSelection) {
	if l == nil {
		return
	}
	l.mu.Lock()
	delete(l.until, servingSelectionID(sel))
	delete(l.source, servingSelectionID(sel))
	l.saveLocked()
	l.mu.Unlock()
}

// Vars so a test can shorten them.
var (
	// providerQuotaUnknownHold is how long a model whose quota answer named
	// no reset time is skipped.
	providerQuotaUnknownHold = 2 * time.Minute
	// providerQuotaIncidentBackoff is the wait before each retry round of
	// the chain when every model is out of quota: its length bounds the
	// incident (about 18 minutes; the third round lands at 60 s, so Texture's one-minute announcement is not missed), after which the run fails with the
	// quota error, a visible end and not a pause.
	providerQuotaIncidentBackoff = []time.Duration{15 * time.Second, 30 * time.Second, 15 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute}
	providerQuotaNow             = time.Now
	// providerQuotaSleep waits out an incident round; a seam for tests.
	providerQuotaSleep = sleepContext
	// providerQuotaIncidentMinWait is the least a round waits, so a reset
	// a second away is not a retry a second later.
	providerQuotaIncidentMinWait = 5 * time.Second
	// providerQuotaJitterMax spreads the runs of one computer, which all
	// wait for the same reset, so they do not retry in lockstep.
	providerQuotaJitterMax = 5 * time.Second
)

// providerQuotaIncidentBound is how long an every-model-out-of-quota incident
// may last before the run fails: the schedule's total (about 18 minutes).
func providerQuotaIncidentBound() time.Duration {
	var total time.Duration
	for _, d := range providerQuotaIncidentBackoff {
		total += d
	}
	return total
}

// quotaRetryJitter is a deterministic offset in [0, providerQuotaJitterMax)
// from the run and the round, so runs differ and a test is stable.
func quotaRetryJitter(runID, conversationID string, round int) time.Duration {
	if providerQuotaJitterMax <= 0 {
		return 0
	}
	h := fnv.New32a()
	fmt.Fprintf(h, "%s|%s|%d", runID, conversationID, round)
	return time.Duration(h.Sum32()) % providerQuotaJitterMax
}

// transientProviderRetryDelay spaces the tool loop's three retries of a
// transient provider outage. A var so a test can shorten it.
var transientProviderRetryDelay = 15 * time.Second

var providerRateLimitRetryDelays = []time.Duration{
	5 * time.Second,
	20 * time.Second,
	60 * time.Second,
}

// RunToolLoop executes the tool-calling loop: call the LLM, execute any
// requested tools, feed results back, and repeat until the model returns
// end_turn or the context is cancelled.
//
// This is adapted from Cogent's runToolLoop but simplified for go-choir:
//   - Runtime-owned memory hooks can persist/rebuild conversation state.
//   - No steer/interrupt mechanism (runs are atomic from the runtime's
//     perspective; steering belongs in the appagent layer).
//   - Tool execution emits observable events through the event bus.
//
// Returns the final text result, total token usage, and any error.
func RunToolLoop(ctx context.Context, provider provideriface.ToolLoopProvider, registry *ToolRegistry, initialMessages []json.RawMessage, systemPrompt string, maxTokens int, emit provideriface.EventEmitFunc, injectUserTurns InjectUserTurnsFunc, opts ...ToolLoopOption) (string, provideriface.TokenUsage, error) {
	var totalUsage provideriface.TokenUsage
	options := toolLoopOptions{}
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}
	messages := make([]json.RawMessage, len(initialMessages))
	copy(messages, initialMessages)

	toolDefs := []provideriface.ToolDefinition{}
	if registry != nil {
		toolDefs = registry.Definitions()
		systemPrompt = BuildSystemPrompt(systemPrompt, registry)
	}
	cacheKey := PromptCacheKey(options.cacheLabel, options.cacheScope, systemPrompt, toolDefs)
	if options.recordSystemPrompt != nil {
		// Once per loop, not per call: the text the model is sent, under the
		// hash every loop.progress line carries.
		options.recordSystemPrompt(ctx, toolOutputSHA256Hex(systemPrompt), systemPrompt)
	}
	forceInitialToolChoiceRetry := false
	relaxInitialExactToolChoice := false
	initialToolChoiceAttempts := 0
	activeLLMConfig := options.llmConfig
	// served is the activation's record of which models answered, written
	// as one model.served line whichever way the loop returns
	// (docs/problems/model-provenance-unwired-2026-11-05.md).
	served := &types.ModelServedTally{}
	defer emitModelServed(emit, options.llmConfig, served)
	var requiredNextTool *pendingRequiredTool
	var maxTokenContinuationAttempts int
	var completionGuardAttempts int
	var completionGuardWaits int
	var parkAttempts int
	finalCheckpointInjections := 0
	lastTurnWasFinalInjection := false
	var partialTextFragments []string
	var repeats repeatTracker

	appendMessageWithContext := func(appendCtx context.Context, role string, msg json.RawMessage) error {
		messages = append(messages, msg)
		if options.memoryHooks.AfterAppendMessage != nil {
			if err := options.memoryHooks.AfterAppendMessage(appendCtx, role, msg); err != nil {
				return err
			}
		}
		return nil
	}
	appendMessage := func(role string, msg json.RawMessage) error {
		return appendMessageWithContext(ctx, role, msg)
	}
	appendInjected := func(injected []json.RawMessage) error {
		if hook := options.memoryHooks.AfterAppendInjected; hook != nil && len(injected) > 1 {
			messages = append(messages, injected...)
			return hook(ctx, types.RunMemoryRoleRuntimeInjection, injected)
		}
		for _, msg := range injected {
			if err := appendMessage(types.RunMemoryRoleRuntimeInjection, msg); err != nil {
				return err
			}
		}
		return nil
	}
	appendAssistantText := func(text string, reasoningContent string) error {
		if text == "" {
			return nil
		}
		msg := map[string]any{
			"role":    "assistant",
			"content": buildAssistantContent(text, nil),
		}
		if strings.TrimSpace(reasoningContent) != "" {
			msg["reasoning_content"] = reasoningContent
		}
		assistantMsg, _ := json.Marshal(msg)
		return appendMessage("assistant", assistantMsg)
	}
	combinedFinalText := func(finalText string) string {
		parts := make([]string, 0, len(partialTextFragments)+1)
		for _, part := range partialTextFragments {
			if strings.TrimSpace(part) != "" {
				parts = append(parts, part)
			}
		}
		if strings.TrimSpace(finalText) != "" {
			parts = append(parts, finalText)
		}
		return strings.Join(parts, "\n")
	}
	appendRequiredNextToolReminder := func(required pendingRequiredTool, reason string) error {
		text := requiredNextToolReminderText(required, reason)
		msg, _ := json.Marshal(map[string]any{
			"role": "user",
			"content": []map[string]string{{
				"type": "text",
				"text": text,
			}},
		})
		return appendMessage("user", msg)
	}
	appendRequiredInitialToolChoiceReminder := func(requiredName, reason string) error {
		text := requiredInitialToolChoiceReminderText(requiredName, reason)
		msg, _ := json.Marshal(map[string]any{
			"role": "user",
			"content": []map[string]string{{
				"type": "text",
				"text": text,
			}},
		})
		return appendMessage("user", msg)
	}
	appendCompletionGuardReminder := func(result ToolLoopCompletionGuardResult) error {
		text := strings.TrimSpace(result.Instruction)
		if text == "" {
			text = "The previous model turn ended before satisfying an app-level completion obligation. Continue with the next legitimate tool action or record an audit-worthy blocker/decision before ending."
		}
		msg, _ := json.Marshal(map[string]any{
			"role": "user",
			"content": []map[string]string{{
				"type": "text",
				"text": text,
			}},
		})
		return appendMessage("user", msg)
	}

	transientAttempts := 0
	ledger := options.quotaLedger
	if ledger == nil {
		ledger = NewQuotaLedger()
	}
	var continuation []provideriface.LLMSelection
	continuationRead := false
	// left holds the models a non-quota failover left this run, which a
	// quota switch does not walk back to.
	left := map[string]bool{}
	quotaEstimated := false
	// incident is the all-models-exhausted incident in progress (nil:
	// none), since incidentSince, after incidentRounds retry rounds.
	var incident *types.WaitState
	var incidentSince time.Time
	incidentRounds := 0
	defer func() {
		if incident != nil && options.providerIncident != nil {
			options.providerIncident(context.WithoutCancel(ctx), nil, ProviderIncidentLoopEnded)
		}
	}()
	nextFallback := 0
	// skippedRetryRounds counts the pool members that failed over without
	// their rate-limit backoff; the last member owes them its retries.
	skippedRetryRounds := 0
	baseConversationID := options.conversationID
	baseCacheKey := cacheKey
	// quotaOrder is the models the run may serve from, active first: the
	// rest of its pool, the members it left (a reset may have brought one
	// back), its first model, then the computer's continuation chain.
	quotaOrder := func() []provideriface.LLMSelection {
		if !continuationRead {
			continuationRead = true
			if options.continuation != nil {
				continuation = options.continuation(ctx)
			}
		}
		order := []provideriface.LLMSelection{activeLLMConfig}
		// A model that cannot serve the run is never a candidate: an image
		// in the history needs a vision model. Nothing capable left is the
		// all-exhausted path.
		needsImage := messagesCarryImage(messages)
		add := func(sel provideriface.LLMSelection) {
			if strings.TrimSpace(sel.Provider) == "" || strings.TrimSpace(sel.Model) == "" {
				return
			}
			if left[servingSelectionID(sel)] || (needsImage && !modelcatalog.SupportsImage(sel.Model)) {
				return
			}
			for _, have := range order {
				if sameServingSelection(have, sel) {
					return
				}
			}
			order = append(order, fillFallbackSelection(sel, activeLLMConfig))
		}
		for _, f := range options.fallbackLLMConfigs[min(nextFallback, len(options.fallbackLLMConfigs)):] {
			add(f)
		}
		for _, f := range options.fallbackLLMConfigs[:min(nextFallback, len(options.fallbackLLMConfigs))] {
			add(f)
		}
		add(options.llmConfig)
		for _, c := range continuation {
			add(c)
		}
		return order
	}
	// switchOnQuota moves the run to the first model after the active one
	// that is not known to be out of quota, with no wait. why names the
	// cause on the trace; cause is the provider error (nil for a model the
	// ledger already knows). False: no model is usable now.
	switchOnQuota := func(why string, cause error) bool {
		order := quotaOrder()
		now := providerQuotaNow()
		pick := -1
		for k := 1; k < len(order); k++ {
			if ledger.Until(order[k], now).IsZero() {
				pick = k
				break
			}
		}
		if pick < 0 {
			return false
		}
		from, next := activeLLMConfig, order[pick]
		rest := append([]provideriface.LLMSelection(nil), order[pick+1:]...)
		rest = append(rest, order[1:pick]...)
		rest = append(rest, order[0])
		options.fallbackLLMConfigs, nextFallback = rest, 0
		activeLLMConfig = next
		served.Switch(modelSwitch(from, next, why))
		if baseConversationID != "" {
			options.conversationID = baseConversationID
			if !sameServingSelection(options.llmConfig, next) {
				options.conversationID += "#quota-" + shortSHA256(servingSelectionID(next))[:6]
			}
		}
		if baseCacheKey != "" {
			cacheKey = failoverCacheKey(baseCacheKey, options.llmConfig, activeLLMConfig)
		}
		messages = stripProviderReplay(messages)
		transientAttempts, skippedRetryRounds = 0, 0
		if emit != nil {
			payload := map[string]any{
				"reason":        why,
				"from_provider": from.Provider,
				"from_model":    from.Model,
				"to_provider":   next.Provider,
				"to_model":      next.Model,
			}
			if until := ledger.Until(from, now); !until.IsZero() {
				payload["from_quota_resets_at"] = until.UTC().Format(time.RFC3339)
			}
			if cause != nil {
				payload["provider_error"] = cause.Error()
			}
			b, _ := json.Marshal(payload)
			emit(types.EventRunRetry, "model_switch", b)
		}
		return true
	}
	// noNextMember reports whether the run has no usable member after the
	// active one. Such a run says so (NoShed) so the gateway's hourly Devin
	// pacing never sheds it: a shed would have nowhere to go and the run would
	// fail with "every model is out of quota" while Devin has headroom.
	noNextMember := func() bool {
		order := quotaOrder()
		now := providerQuotaNow()
		for k := 1; k < len(order); k++ {
			if ledger.Until(order[k], now).IsZero() {
				return false
			}
		}
		return true
	}
	// nextImageCapable returns the index in options.fallbackLLMConfigs of the
	// first remaining member that may take an image, or -1.
	nextImageCapable := func() int {
		for k := nextFallback; k < len(options.fallbackLLMConfigs); k++ {
			if modelcatalog.SupportsImage(options.fallbackLLMConfigs[k].Model) {
				return k
			}
		}
		return -1
	}
	// noImageModelError names the run's order when an image turn has no
	// member that may take it. A pinned model and a NoFailover pool are a
	// run with no fallbacks, so they fail here and are never rerouted.
	noImageModelError := func(cause error) error {
		tried := []string{activeLLMConfig.Provider + "/" + activeLLMConfig.Model}
		for _, f := range options.fallbackLLMConfigs[min(nextFallback, len(options.fallbackLLMConfigs)):] {
			tried = append(tried, f.Provider+"/"+f.Model)
		}
		msg := "no model in this run's order can take image input: tried " + strings.Join(tried, ", ")
		if cause != nil {
			return fmt.Errorf("%s: %w", msg, cause)
		}
		return errors.New(msg)
	}
	// advanceFallback hands the rest of the run to options.fallbackLLMConfigs[idx]
	// and records why on the trace: "model_failover" when the member failed,
	// "image_capability" when an image turn moved off a member that may not
	// take one. That member never failed, so it is not marked left: once
	// compaction drops the image it is eligible again.
	advanceFallback := func(idx int, cause, reason string) {
		from := activeLLMConfig
		if reason == "model_failover" {
			left[servingSelectionID(from)] = true
		}
		activeLLMConfig = fillFallbackSelection(options.fallbackLLMConfigs[idx], from)
		nextFallback = idx + 1
		served.Switch(modelSwitch(from, activeLLMConfig, reason))
		if baseConversationID != "" {
			options.conversationID = baseConversationID + "#failover"
			if nextFallback > 1 {
				options.conversationID += strconv.Itoa(nextFallback)
			}
		}
		if baseCacheKey != "" {
			// The key doubles as OpenCode's session: a failed-over
			// thread leaves the session pinned to the failing route.
			// It is keyed by the serving selection, not the failover
			// ordinal, so a model that is failover1 on one call and
			// failover2 on the next keeps one cache key.
			cacheKey = failoverCacheKey(baseCacheKey, options.llmConfig, activeLLMConfig)
		}
		messages = stripProviderReplay(messages)
		transientAttempts = 0
		if emit != nil {
			payload, _ := json.Marshal(map[string]any{
				"reason":         reason,
				"from_provider":  from.Provider,
				"from_model":     from.Model,
				"to_provider":    activeLLMConfig.Provider,
				"to_model":       activeLLMConfig.Model,
				"provider_error": cause,
				"members_left":   len(options.fallbackLLMConfigs) - nextFallback,
			})
			emit(types.EventRunRetry, reason, payload)
		}
	}
	// withThread offers the memory hooks a call on this thread: the request
	// the next turn would send for msgs, with one user message appended.
	// It reads the active member, conversation id and cache key when called,
	// so after a failover it asks the member that now answers.
	withThread := func(hookCtx context.Context, msgs []json.RawMessage) context.Context {
		snapshot := append([]json.RawMessage(nil), msgs...)
		return withThreadCall(hookCtx, func(callCtx context.Context, instruction string) (*provideriface.ToolLoopResponse, error) {
			return provider.CallWithTools(callCtx, provideriface.ToolLoopRequest{
				Provider:        activeLLMConfig.Provider,
				Model:           activeLLMConfig.Model,
				ReasoningEffort: activeLLMConfig.ReasoningEffort,
				ConversationID:  options.conversationID,
				CacheKey:        cacheKey,
				NoShed:          noNextMember(),

				System:          systemPrompt,
				Messages:        append(snapshot[:len(snapshot):len(snapshot)], threadInstructionMessage(instruction)),
				ToolDefinitions: toolDefs,
				MaxTokens:       maxTokens,
			})
		})
	}
	for i := 0; ; i++ {
		if options.memoryHooks.BeforeProviderCall != nil {
			rebuilt, err := options.memoryHooks.BeforeProviderCall(withThread(ctx, messages), messages)
			if err != nil {
				return "", totalUsage, fmt.Errorf("tool loop memory before iteration %d: %w", i, err)
			}
			messages = rebuilt
		}
		// A model already known to be out of quota is not called: the run
		// goes on with the next one that can serve it.
		if ctx.Err() == nil && !ledger.Until(activeLLMConfig, providerQuotaNow()).IsZero() {
			switchOnQuota("known_exhausted", nil)
		}

		// An image turn never goes to a member that may not take it: the
		// gateway would refuse the call. Move to the first image-capable
		// member of the order, or fail by name.
		if ctx.Err() == nil && !modelcatalog.SupportsImage(activeLLMConfig.Model) && messagesCarryImage(messages) {
			idx := nextImageCapable()
			if idx < 0 {
				return "", totalUsage, noImageModelError(nil)
			}
			advanceFallback(idx, modelcatalog.ImageRefusal(activeLLMConfig.Model), "image_capability")
		}

		req := provideriface.ToolLoopRequest{
			Provider:        activeLLMConfig.Provider,
			Model:           activeLLMConfig.Model,
			ReasoningEffort: activeLLMConfig.ReasoningEffort,
			ConversationID:  options.conversationID,
			CacheKey:        cacheKey,
			NoShed:          noNextMember(),

			System:          systemPrompt,
			Messages:        messages,
			ToolDefinitions: toolDefs,
			MaxTokens:       maxTokens,
		}
		initialToolChoiceApplied := false
		if len(toolDefs) > 0 && requiredNextTool != nil {
			req.ToolChoice = exactRequiredToolChoice(requiredNextTool.Name)
		} else if len(toolDefs) > 0 && options.initialToolChoice != "" && (i == 0 || forceInitialToolChoiceRetry) {
			initialToolChoiceApplied = true
			req.ToolChoice = options.initialToolChoice
			if relaxInitialExactToolChoice && isExactRequiredToolChoice(req.ToolChoice) {
				req.ToolChoice = "required"
			}
		}
		if initialToolChoiceApplied {
			if name, ok := exactRequiredToolChoiceName(options.initialToolChoice); ok {
				req.ToolDefinitions = toolDefinitionsMatchingName(toolDefs, name)
			}
		}
		forceInitialToolChoiceRetry = false

		// The request-side line is published on the bus and not appended
		// (journal cut R1, types.LiveOnly); what a reader of the pair used
		// to take from it rides the response line below.
		lastUserText := extractLastUserMessage(messages)
		systemSHA256 := toolOutputSHA256Hex(systemPrompt)
		lastUserSHA256 := toolOutputSHA256Hex(lastUserText)
		callMessages, callTools := len(messages), len(req.ToolDefinitions)
		callStarted := time.Now()
		if emit != nil {
			preCallPayload, _ := json.Marshal(map[string]any{
				"iteration":            i + 1,
				"phase":                "provider_call_started",
				"messages":             callMessages,
				"tools":                callTools,
				"tool_names":           toolDefinitionNames(req.ToolDefinitions),
				"system_chars":         len(systemPrompt),
				"system_sha256":        systemSHA256,
				"system_preview":       truncatePromptSnippet(systemPrompt, 2000),
				"last_user_chars":      len(lastUserText),
				"last_user_sha256":     lastUserSHA256,
				"last_user_text":       truncatePromptSnippet(lastUserText, 4000),
				"message_roles":        toolLoopMessageRoles(messages),
				"max_tokens":           req.MaxTokens,
				"max_tokens_requested": req.MaxTokens > 0,
				"llm_provider":         activeLLMConfig.Provider,
				"llm_model":            activeLLMConfig.Model,
				"llm_reasoning_effort": activeLLMConfig.ReasoningEffort,
				"tool_choice":          req.ToolChoice,
				"model_policy":         "run_metadata",
			})
			emit(types.EventRunProgress, types.ProgressPhaseProviderCall, preCallPayload)
		}

		// Call the LLM with current conversation state. Required continuation
		// turns are narrow function-call obligations; bound them separately so
		// an exact-tool prompt cannot hold a supervisor-visible chain open for
		// the gateway's full inference timeout.
		providerCtx := ctx
		var cancelProviderCall context.CancelFunc
		var requiredTimeout *pendingRequiredTool
		if requiredNextTool != nil && requiredNextToolCallTimeout > 0 {
			requiredTimeout = requiredNextTool
			providerCtx, cancelProviderCall = context.WithTimeout(ctx, requiredNextToolCallTimeout)
		} else if options.providerCallTimeout > 0 {
			providerCtx, cancelProviderCall = context.WithTimeout(ctx, options.providerCallTimeout)
		}
		// Autoroute (docs/design/model-pool-autoroute-2026-11-02.md): while
		// the pool has a member left, a failover-class error moves the run
		// now instead of after the same-model rate-limit backoff; the
		// gateway's per-model cooldown answers a cooling member with a fast
		// "circuit open". On the last member the backoff runs as before,
		// once more for every member that skipped it, so a pool that is
		// down everywhere waits at least as long as it did.
		hasFallback := nextFallback < len(options.fallbackLLMConfigs)
		resp, err := callToolLoopProviderWithPoolRetries(providerCtx, provider, req, emit, hasFallback, 1+skippedRetryRounds)
		providerCallErr := providerCtx.Err()
		if cancelProviderCall != nil {
			cancelProviderCall()
		}
		if err != nil && requiredTimeout == nil && options.providerCallTimeout > 0 && ctx.Err() == nil && errors.Is(providerCallErr, context.DeadlineExceeded) {
			return "", totalUsage, fmt.Errorf("%w (%s): %v", ErrProviderCallTimeout, options.providerCallTimeout, err)
		}
		if err != nil {
			if requiredTimeout != nil && ctx.Err() == nil && providerCallErr != nil {
				requiredTimeout.Attempts++
				if requiredTimeout.Attempts > maxRequiredNextToolRetries {
					return "", totalUsage, fmt.Errorf("tool loop: required next tool %q was not called after %d retries", requiredTimeout.Name, maxRequiredNextToolRetries)
				}
				requiredNextTool = requiredTimeout
				if appendErr := appendRequiredNextToolReminder(*requiredTimeout, "provider_timed_out_before_required_tool"); appendErr != nil {
					return "", totalUsage, fmt.Errorf("tool loop persist required-next-tool timeout retry: %w", appendErr)
				}
				if emit != nil {
					payload, _ := json.Marshal(map[string]any{
						"required_tool": requiredTimeout.Name,
						"attempt":       requiredTimeout.Attempts,
						"reason":        "provider_timed_out_before_required_tool",
						"timeout_ms":    requiredNextToolCallTimeout.Milliseconds(),
					})
					emit(types.EventRunRetry, "required_next_tool", payload)
				}
				continue
			}
			if options.memoryHooks.OnProviderError != nil {
				rebuilt, retry, hookErr := options.memoryHooks.OnProviderError(withThread(ctx, messages), messages, err)
				if hookErr != nil {
					return "", totalUsage, hookErr
				}
				if retry {
					messages = rebuilt
					continue
				}
			}
			if isExactInitialToolChoicePreconditionError(req.ToolChoice, err) && !relaxInitialExactToolChoice && i == 0 {
				relaxInitialExactToolChoice = true
				forceInitialToolChoiceRetry = true
				if emit != nil {
					payload, _ := json.Marshal(map[string]any{
						"reason":              "exact_initial_tool_choice_precondition",
						"tool_choice":         req.ToolChoice,
						"retry_tool_choice":   "required",
						"provider_error":      err.Error(),
						"provider_error_kind": "precondition_failed",
					})
					emit(types.EventRunRetry, "provider_tool_choice", payload)
				}
				continue
			}
			// Provider quota: switch, never pause. The model is out of
			// quota until its reset; the run moves to the next model that
			// can serve it and calls at once. Only when no model of the
			// chain is usable does the loop wait (below).
			if q, ok := provideriface.AsProviderQuota(err); ok && ctx.Err() == nil {
				now := providerQuotaNow()
				until := q.RetryAt
				if until.IsZero() || !until.After(now) {
					until = now.Add(providerQuotaUnknownHold)
				}
				quotaEstimated = q.RetryAtEstimated || q.RetryAt.IsZero()
				// A paced refusal (the gateway's hourly Devin pacing) is this
				// thread's, not the model's: the quota is not spent, so the
				// computer's other runs must not skip the model for it.
				if !q.Shed {
					ledger.MarkSourced(activeLLMConfig, until, quotaEstimated || q.RetryAt.IsZero() || !q.RetryAt.After(now))
				}
				if switchOnQuota("provider_quota", err) {
					continue
				}
				// Every model of the chain is out of quota at once: a
				// bounded retry of the chain with a short backoff, told
				// loudly as an incident.
				// The incident is bounded by time: it fails only after it has
				// lasted the schedule's total, however many waits that took.
				// A wait never ends before the earliest known reset (a
				// retry earlier asks the gateway for the same quota answer
				// and spends nothing but a round), and a wait that is cut
				// short by the bound is the last one
				// (docs/problems/paper-quota-incidents-2026-11-09.md).
				if incidentSince.IsZero() {
					incidentSince = now
				}
				bound := providerQuotaIncidentBound()
				if now.Sub(incidentSince) >= bound {
					return "", totalUsage, fmt.Errorf("tool loop iteration %d: every model is out of quota after %d retry rounds over %s: %w",
						i, incidentRounds, now.Sub(incidentSince).Round(time.Second), err)
				}
				incidentRounds++
				order := quotaOrder()
				delay := providerQuotaIncidentBackoff[min(incidentRounds, len(providerQuotaIncidentBackoff))-1]
				var soonest time.Time
				for _, sel := range order {
					if u := ledger.Until(sel, now); !u.IsZero() && (soonest.IsZero() || u.Before(soonest)) {
						soonest = u
					}
				}
				if !soonest.IsZero() {
					delay = max(soonest.Sub(now), providerQuotaIncidentMinWait)
				}
				delay += quotaRetryJitter(ExecutionContextFrom(ctx).RunID, options.conversationID, incidentRounds)
				delay = min(delay, bound-now.Sub(incidentSince))
				names := make([]string, 0, len(order))
				for _, sel := range order {
					names = append(names, servingSelectionID(sel))
				}
				detail := fmt.Sprintf("every model of the chain is out of quota (%s); the loop retries the chain, round %d, giving up after %s", strings.Join(names, ", "), incidentRounds, bound)
				incident = types.NewProviderQuotaWait("run", firstNonEmpty(q.Provider, activeLLMConfig.Provider), firstNonEmpty(q.Model, activeLLMConfig.Model), incidentSince, soonest, quotaEstimated, delay, detail)
				incident.Stamp(now)
				if options.providerIncident != nil {
					options.providerIncident(ctx, incident.Clone(), "")
				}
				if emit != nil {
					payload, _ := json.Marshal(map[string]any{
						"reason":         "provider_quota_incident",
						"round":          incidentRounds,
						"bound_ms":       bound.Milliseconds(),
						"delay_ms":       delay.Milliseconds(),
						"models":         names,
						"provider_error": err.Error(),
						"wait":           incident,
					})
					emit(types.EventRunRetry, "provider_quota_incident", payload)
				}
				if sleepErr := providerQuotaSleep(ctx, delay); sleepErr != nil {
					return "", totalUsage, fmt.Errorf("tool loop iteration %d: every model is out of quota: %w", i, sleepErr)
				}
				// The retry round asks the gateway again, but only the members
				// whose hold has ended: Until drops an expired hold, and a member
				// whose reset is still ahead stays held and is not asked
				// (owner, 2026-11-09: do not keep retrying a provider known down).
				after := providerQuotaNow()
				for _, sel := range order {
					ledger.Until(sel, after)
				}
				switchOnQuota("provider_quota_retry", nil)
				continue
			}
			// Model failover: a model that still fails after its retries
			// hands the rest of the run to the next pool member. The cache
			// breaks; the work continues. The loop walks the fallbacks in
			// order and never goes back, so each member is tried at most
			// once and the run fails only when the last one fails. Going
			// only to the first fallback stranded a deepseek thread on
			// cat-jam behind the same open circuit while luna was healthy
			// (docs/problems/free-model-429-opens-provider-circuit-stub-
			// stories-2026-10-14.md). Never on our own cancellation.
			hardFailure := ctx.Err() == nil && IsHardProviderFailure(err)
			if hardFailure {
				// A refused key or a model that is gone is held long; a wait
				// does not cure it (quota_ledger_state.go).
				ledger.DemoteHard(activeLLMConfig, providerQuotaNow())
			}
			if nextFallback < len(options.fallbackLLMConfigs) && ctx.Err() == nil && IsModelFailoverError(err) {
				idx := nextFallback
				if messagesCarryImage(messages) {
					// Skip members that may not take the image the history carries.
					idx = nextImageCapable()
					if idx < 0 {
						return "", totalUsage, fmt.Errorf("tool loop iteration %d: %w", i, noImageModelError(err))
					}
				}
				// The member failed past its own retries: the computer knows
				// it, so no run goes to it until its hold ends. The failover
				// goes to the first later member the ledger does not hold;
				// all held, the next in order.
				now := providerQuotaNow()
				if !hardFailure {
					ledger.Demote(activeLLMConfig, now)
				}
				for k := idx; k < len(options.fallbackLLMConfigs); k++ {
					if messagesCarryImage(messages) && !modelcatalog.SupportsImage(options.fallbackLLMConfigs[k].Model) {
						continue
					}
					if ledger.Until(options.fallbackLLMConfigs[k], now).IsZero() {
						idx = k
						break
					}
				}
				// Only an error the backoff would have waited on owes the
				// last member a round: a 5xx or an open circuit never had one.
				if IsProviderRateLimitError(err) && failsOverWithoutRetry(err) {
					skippedRetryRounds++
				}
				advanceFallback(idx, err.Error(), "model_failover")
				continue
			}
			// Transient provider outage (gateway 429/5xx or an equivalent
			// marker on another provider): a bound assignment's activation
			// must not terminalize on a recoverable call. Bounded in-loop
			// retry with a short sleep; the durable run record is untouched
			// so a retry costs one iteration of wall time, not a state.
			// A typed upstream refusal was already waited out (or failed
			// over from) by the pool retry; retrying it again here is the
			// blind retry one level up.
			if _, refused := provideriface.AsUpstreamRefusal(err); !refused && isTransientProviderError(err) && transientAttempts < 3 {
				transientAttempts++
				if emit != nil {
					payload, _ := json.Marshal(map[string]any{
						"reason":         "transient_provider_error",
						"attempt":        transientAttempts,
						"provider_error": err.Error(),
					})
					emit(types.EventRunRetry, "transient_provider", payload)
				}
				select {
				case <-ctx.Done():
					return "", totalUsage, fmt.Errorf("tool loop iteration %d: %w", i, ctx.Err())
				case <-time.After(transientProviderRetryDelay):
				}
				continue
			}
			return "", totalUsage, fmt.Errorf("tool loop iteration %d: %w", i, err)
		}

		if incident != nil {
			// A model answered: the incident ends and the work goes on.
			waited := providerQuotaNow().Sub(incidentSince)
			if options.providerIncident != nil {
				options.providerIncident(ctx, nil, ProviderIncidentCleared)
			}
			if emit != nil {
				payload, _ := json.Marshal(map[string]any{
					"reason":    "provider_quota_incident_cleared",
					"rounds":    incidentRounds,
					"waited_ms": waited.Milliseconds(),
					"provider":  activeLLMConfig.Provider,
					"model":     activeLLMConfig.Model,
				})
				emit(types.EventRunRetry, "provider_quota_incident_cleared", payload)
			}
			incident, incidentSince, incidentRounds = nil, time.Time{}, 0
		}

		// The model answered: it is available, whatever the ledger held.
		ledger.Succeed(activeLLMConfig)

		// Accumulate token usage.
		totalUsage.Add(resp.Usage)

		// Emit progress event for this iteration. It is the per-call record of
		// the resolved provider and model, and carries the run's labels
		// (MA3.6): a model call is logged, not gated.
		callLabels := LabelsFrom(ctx)
		log.Print(ModelCallLine(ExecutionContextFrom(ctx).RunID, activeLLMConfig.Provider, activeLLMConfig.Model, callLabels))
		served.Note(activeLLMConfig.Provider, activeLLMConfig.Model, resp.Model, resp.Usage.InputTokens, resp.Usage.OutputTokens, resp.Usage.CachedInputTokens)
		callIDs, callIDsOmitted := progressToolCallIDs(resp.ToolCalls)
		progressPayload, _ := json.Marshal(map[string]any{
			"labels":               callLabels,
			"desk":                 costDesk(ctx),
			"iteration":            i + 1,
			"stop_reason":          resp.StopReason,
			"tool_calls":           len(resp.ToolCalls),
			"tool_call_names":      toolCallNames(resp.ToolCalls),
			"response_text_chars":  len(resp.Text),
			"response_text":        truncatePromptSnippet(resp.Text, 2000),
			"model":                resp.Model,
			"llm_provider":         activeLLMConfig.Provider,
			"llm_model":            activeLLMConfig.Model,
			"llm_reasoning_effort": activeLLMConfig.ReasoningEffort,
			"model_policy":         "run_metadata",
			"input_tokens":         resp.Usage.InputTokens,
			"output_tokens":        resp.Usage.OutputTokens,
			// Prompt-cache measurement: the part of input_tokens served
			// from the provider's cache, and whether the provider reported
			// it at all (llmcost prices and rates only reported calls).
			"cached_input_tokens": resp.Usage.CachedInputTokens,
			"cache_reported":      resp.Usage.CacheReported,
			// Cache writes, by lifetime: billed above plain input.
			"cache_write_5m_tokens": resp.Usage.CacheWrite5mTokens,
			"cache_write_1h_tokens": resp.Usage.CacheWrite1hTokens,
			// What the request-side line gave a reader of the pair: how long
			// the call took (retries included), the request's shape, and the
			// hashes that show the prompt prefix changed between turns.
			"provider_call_ms": time.Since(callStarted).Milliseconds(),
			"messages":         callMessages,
			"tools":            callTools,
			"system_sha256":    systemSHA256,
			"last_user_sha256": lastUserSHA256,
			// Desk programs kept: the calls this one issued, by id, and the
			// prompt edition (toolloop_prompt_record.go).
			"tool_call_ids":         callIDs,
			"tool_call_ids_omitted": callIDsOmitted,
			"prompt_version":        options.promptVersion,
		})
		emit(types.EventRunProgress, "tool_loop", progressPayload)

		switch resp.StopReason {
		case "tool_use":
			lastTurnWasFinalInjection = false
			if len(resp.ToolCalls) == 0 {
				return "", totalUsage, fmt.Errorf("tool loop: provider returned tool_use without tool calls")
			}
			if initialToolChoiceApplied {
				if requiredName, ok := exactRequiredToolChoiceName(options.initialToolChoice); ok && !toolCallsExactlyMatchName(resp.ToolCalls, requiredName) {
					initialToolChoiceAttempts++
					if initialToolChoiceAttempts > maxRequiredNextToolRetries {
						return "", totalUsage, fmt.Errorf("tool loop: required initial tool %q was not called after %d retries", requiredName, maxRequiredNextToolRetries)
					}
					if err := appendRequiredInitialToolChoiceReminder(requiredName, "model_called_different_initial_tool"); err != nil {
						return "", totalUsage, fmt.Errorf("tool loop persist initial tool-choice retry: %w", err)
					}
					forceInitialToolChoiceRetry = true
					if emit != nil {
						payload, _ := json.Marshal(map[string]any{
							"required_tool": requiredName,
							"called_tools":  toolCallNames(resp.ToolCalls),
							"tool_choice":   req.ToolChoice,
							"reason":        "model_called_different_initial_tool",
							"attempt":       initialToolChoiceAttempts,
						})
						emit(types.EventRunRetry, "initial_tool_choice", payload)
					}
					continue
				}
			}

			// Append the assistant's response (with tool calls) to conversation.
			assistantPayload := map[string]any{
				"role":    "assistant",
				"content": buildAssistantContent(resp.Text, resp.ToolCalls),
			}
			if strings.TrimSpace(resp.ReasoningContent) != "" {
				assistantPayload["reasoning_content"] = resp.ReasoningContent
			}
			assistantMsg, _ := json.Marshal(assistantPayload)
			if err := appendMessageWithContext(ctx, "assistant", assistantMsg); err != nil {
				return "", totalUsage, fmt.Errorf("tool loop persist assistant message: %w", err)
			}
			// The tools run under the model that answered this call, so a
			// record they write names it (after a failover too).
			toolResults := ExecuteToolBatch(WithActiveModel(ctx, activeLLMConfig.Provider, activeLLMConfig.Model), registry, resp.ToolCalls, emit)
			toolResultMsg, _ := json.Marshal(map[string]any{
				"role":    "user",
				"content": buildToolResultContent(toolResults),
			})
			if err := appendMessageWithContext(ctx, "user", toolResultMsg); err != nil {
				return "", totalUsage, fmt.Errorf("tool loop persist tool result message: %w", err)
			}
			activeRequired := requiredNextTool
			requiredCalled := requiredToolCalled(activeRequired, resp.ToolCalls)
			if injectUserTurns != nil {
				injected, err := injectUserTurns(false)
				if err != nil {
					return "", totalUsage, fmt.Errorf("tool loop inject turns after tools: %w", err)
				}
				if err := appendInjected(injected); err != nil {
					return "", totalUsage, fmt.Errorf("tool loop persist injected turns after tools: %w", err)
				}
			}
			if initialToolChoiceApplied {
				if requiredName, ok := exactRequiredToolChoiceName(options.initialToolChoice); ok && !requiredToolSucceeded(requiredName, resp.ToolCalls, toolResults) {
					initialToolChoiceAttempts++
					if initialToolChoiceAttempts > maxRequiredNextToolRetries {
						return "", totalUsage, fmt.Errorf("tool loop: required initial tool %q did not succeed after %d retries", requiredName, maxRequiredNextToolRetries)
					}
					if err := appendRequiredInitialToolChoiceReminder(requiredName, "required_initial_tool_failed"); err != nil {
						return "", totalUsage, fmt.Errorf("tool loop persist failed initial tool-choice retry: %w", err)
					}
					forceInitialToolChoiceRetry = true
					if emit != nil {
						payload, _ := json.Marshal(map[string]any{
							"required_tool": requiredName,
							"tool_choice":   req.ToolChoice,
							"reason":        "required_initial_tool_failed",
							"attempt":       initialToolChoiceAttempts,
						})
						emit(types.EventRunRetry, "initial_tool_choice", payload)
					}
					continue
				}
			}
			if activeRequired != nil && requiredCalled {
				requiredNextTool = nil
			}
			if next, ok := extractRequiredNextTool(resp.ToolCalls, toolResults); ok {
				if requiredToolSucceeded(next.Name, resp.ToolCalls, toolResults) {
					if emit != nil {
						payload, _ := json.Marshal(map[string]any{
							"required_tool": next.Name,
							"reason":        "tool_result_declared_required_next_tool_satisfied_in_batch",
						})
						emit(types.EventRunProgress, "required_next_tool_satisfied", payload)
					}
					if terminalTools := successfulTerminalToolNamesWithResults(resp.ToolCalls, toolResults, options.terminalToolResults); len(terminalTools) > 0 {
						if emit != nil {
							payload, _ := json.Marshal(map[string]any{
								"iteration": i + 1,
								"tools":     terminalTools,
								"reason":    "terminal_tool_success",
							})
							emit(types.EventRunProgress, "terminal_tool_success", payload)
						}
						return combinedFinalText(resp.Text), totalUsage, nil
					}
				} else {
					requiredNextTool = &next
					if err := appendRequiredNextToolReminder(next, "tool_result_declared_required_next_tool"); err != nil {
						return "", totalUsage, fmt.Errorf("tool loop persist required-next-tool reminder: %w", err)
					}
					if emit != nil {
						payload, _ := json.Marshal(map[string]any{
							"required_tool": next.Name,
							"reason":        "tool_result_declared_required_next_tool",
						})
						emit(types.EventRunRetry, "required_next_tool", payload)
					}
				}
			} else if activeRequired != nil && !requiredCalled {
				activeRequired.Attempts++
				if activeRequired.Attempts > maxRequiredNextToolRetries {
					return "", totalUsage, fmt.Errorf("tool loop: required next tool %q was not called after %d retries", activeRequired.Name, maxRequiredNextToolRetries)
				}
				requiredNextTool = activeRequired
				if err := appendRequiredNextToolReminder(*activeRequired, "model_called_different_tool"); err != nil {
					return "", totalUsage, fmt.Errorf("tool loop persist required-next-tool retry: %w", err)
				}
				if emit != nil {
					payload, _ := json.Marshal(map[string]any{
						"required_tool": activeRequired.Name,
						"attempt":       activeRequired.Attempts,
						"reason":        "model_called_different_tool",
					})
					emit(types.EventRunRetry, "required_next_tool", payload)
				}
			} else if terminalTools := successfulTerminalToolNamesWithResults(resp.ToolCalls, toolResults, options.terminalToolResults); len(terminalTools) > 0 {
				if emit != nil {
					payload, _ := json.Marshal(map[string]any{
						"iteration": i + 1,
						"tools":     terminalTools,
						"reason":    "terminal_tool_success",
					})
					emit(types.EventRunProgress, "terminal_tool_success", payload)
				}
				return combinedFinalText(resp.Text), totalUsage, nil
			}
			if requiredNextTool == nil {
				if passivatingTools := successfulTerminalToolNamesWithResults(resp.ToolCalls, toolResults, options.passivatingToolResults); len(passivatingTools) > 0 {
					if emit != nil {
						payload, _ := json.Marshal(map[string]any{
							"iteration": i + 1,
							"tools":     passivatingTools,
							"reason":    "durable_transition_success",
						})
						emit(types.EventRunProgress, "passivating_tool_success", payload)
					}
					return combinedFinalText(resp.Text), totalUsage, &ToolLoopPassivatedError{Reason: "durable_transition_success"}
				}
			}

			stepWaited := false
			if requiredNextTool == nil && options.batchWait != nil {
				waited, ok, err := options.batchWait(ctx, resp.ToolCalls, toolResults)
				if err != nil {
					return "", totalUsage, fmt.Errorf("tool loop batch wait: %w", err)
				}
				if ok && waited.Terminal {
					if emit != nil {
						payload, _ := json.Marshal(map[string]any{
							"iteration": i + 1,
							"reason":    waited.Reason,
						})
						emit(types.EventRunProgress, "batch_wait_terminal", payload)
					}
					return combinedFinalText(resp.Text), totalUsage, nil
				}
				if ok && waited.Continue {
					stepWaited = true
					completionGuardWaits++
					if completionGuardWaits > maxCompletionGuardWaits {
						return "", totalUsage, fmt.Errorf("tool loop: completion guard waited %d times", maxCompletionGuardWaits)
					}
					if err := appendCompletionGuardReminder(waited); err != nil {
						return "", totalUsage, fmt.Errorf("tool loop persist batch wait instruction: %w", err)
					}
				}
			}

			// No-progress rule: the same call with the same result again and
			// again is told once, then stopped with a visible fate. A step that waited
			// for an outside event (a job) let time pass, so it is not a repeat.
			verdict, repTool, repN := repeatOK, "", 0
			if !stepWaited {
				verdict, repTool, repN = repeats.observe(resp.ToolCalls, toolResults)
			}
			switch verdict {
			case repeatNotice:
				noticeMsg, _ := json.Marshal(map[string]any{
					"role":    "user",
					"content": []any{map[string]any{"type": "text", "text": noProgressNoticeText(repTool, repN)}},
				})
				if err := appendMessage(types.RunMemoryRoleRuntimeInjection, noticeMsg); err != nil {
					return "", totalUsage, fmt.Errorf("tool loop persist no-progress notice: %w", err)
				}
				if emit != nil {
					payload, _ := json.Marshal(map[string]any{"tool": repTool, "repeats": repN, "reason": "no_progress_notice"})
					emit(types.EventRunRetry, "no_progress", payload)
				}
			case repeatStop:
				return "", totalUsage, &NoProgressError{Tool: repTool, Count: repN}
			}
			log.Printf("tool loop: iteration %d, executed %d tools, continuing", i+1, len(resp.ToolCalls))

		case "end_turn", "":
			if initialToolChoiceApplied {
				if requiredName, ok := exactRequiredToolChoiceName(options.initialToolChoice); ok && len(toolDefs) > 0 {
					initialToolChoiceAttempts++
					if initialToolChoiceAttempts > maxRequiredNextToolRetries {
						return "", totalUsage, fmt.Errorf("tool loop: required initial tool %q was not called after %d retries", requiredName, maxRequiredNextToolRetries)
					}
					if err := appendAssistantText(resp.Text, resp.ReasoningContent); err != nil {
						return "", totalUsage, fmt.Errorf("tool loop persist assistant ignored initial tool-choice text: %w", err)
					}
					if err := appendRequiredInitialToolChoiceReminder(requiredName, "model_ended_turn_without_required_initial_tool"); err != nil {
						return "", totalUsage, fmt.Errorf("tool loop persist initial tool-choice retry: %w", err)
					}
					forceInitialToolChoiceRetry = true
					if emit != nil {
						payload, _ := json.Marshal(map[string]any{
							"required_tool": requiredName,
							"tool_choice":   req.ToolChoice,
							"reason":        "model_ended_turn_without_required_initial_tool",
							"attempt":       initialToolChoiceAttempts,
						})
						emit(types.EventRunRetry, "initial_tool_choice", payload)
					}
					continue
				}
			}
			if requiredNextTool != nil && len(toolDefs) > 0 {
				requiredNextTool.Attempts++
				if requiredNextTool.Attempts > maxRequiredNextToolRetries {
					return "", totalUsage, fmt.Errorf("tool loop: required next tool %q was not called after %d retries", requiredNextTool.Name, maxRequiredNextToolRetries)
				}
				if err := appendAssistantText(resp.Text, resp.ReasoningContent); err != nil {
					return "", totalUsage, fmt.Errorf("tool loop persist assistant ignored required-next-tool text: %w", err)
				}
				if err := appendRequiredNextToolReminder(*requiredNextTool, "model_ended_turn_without_required_tool"); err != nil {
					return "", totalUsage, fmt.Errorf("tool loop persist required-next-tool retry: %w", err)
				}
				if emit != nil {
					payload, _ := json.Marshal(map[string]any{
						"required_tool": requiredNextTool.Name,
						"attempt":       requiredNextTool.Attempts,
						"reason":        "model_ended_turn_without_required_tool",
					})
					emit(types.EventRunRetry, "required_next_tool", payload)
				}
				continue
			}
			if injectUserTurns != nil && !lastTurnWasFinalInjection && finalCheckpointInjections < maxFinalCheckpointInjections {
				injected, err := injectUserTurns(true)
				if err != nil {
					return "", totalUsage, fmt.Errorf("tool loop final inbox checkpoint: %w", err)
				}
				if len(injected) > 0 {
					finalCheckpointInjections++
					lastTurnWasFinalInjection = true
					if err := appendAssistantText(resp.Text, resp.ReasoningContent); err != nil {
						return "", totalUsage, fmt.Errorf("tool loop persist assistant final message: %w", err)
					}
					if err := appendInjected(injected); err != nil {
						return "", totalUsage, fmt.Errorf("tool loop persist final injected turns: %w", err)
					}
					continue
				}
			}
			if options.completionGuard != nil {
				guardResult, err := options.completionGuard(ctx, ToolLoopCompletionState{
					Messages:  append([]json.RawMessage(nil), messages...),
					FinalText: resp.Text,
					Attempts:  completionGuardAttempts,
				})
				if err != nil {
					return "", totalUsage, fmt.Errorf("tool loop completion guard: %w", err)
				}
				if guardResult.Continue {
					if guardResult.Waited {
						completionGuardWaits++
						if completionGuardWaits > maxCompletionGuardWaits {
							return "", totalUsage, fmt.Errorf("tool loop: completion guard waited %d times", maxCompletionGuardWaits)
						}
					} else {
						completionGuardAttempts++
						if completionGuardAttempts > maxCompletionGuardRetries {
							return "", totalUsage, fmt.Errorf("tool loop: completion guard %q was not satisfied after %d retries", strings.TrimSpace(guardResult.Reason), maxCompletionGuardRetries)
						}
					}
					if err := appendAssistantText(resp.Text, resp.ReasoningContent); err != nil {
						return "", totalUsage, fmt.Errorf("tool loop persist guarded assistant final message: %w", err)
					}
					if err := appendCompletionGuardReminder(guardResult); err != nil {
						return "", totalUsage, fmt.Errorf("tool loop persist completion guard reminder: %w", err)
					}
					if emit != nil {
						payload, _ := json.Marshal(map[string]any{
							"attempt": completionGuardAttempts,
							"reason":  strings.TrimSpace(guardResult.Reason),
						})
						emit(types.EventRunRetry, "completion_guard", payload)
					}
					continue
				}
			}
			if options.parkWaiter != nil {
				if parkAttempts >= maxToolLoopParkResumes {
					return "", totalUsage, fmt.Errorf("tool loop: park waiter resumed %d times without completing", maxToolLoopParkResumes)
				}
				if emit != nil {
					payload, _ := json.Marshal(map[string]any{
						"attempt": parkAttempts + 1,
						"reason":  "idle_before_completion",
					})
					emit(types.EventRunProgress, "park_wait_started", payload)
				}
				parkResult, err := options.parkWaiter(ctx, ToolLoopParkState{
					Messages:  append([]json.RawMessage(nil), messages...),
					FinalText: resp.Text,
					Attempts:  parkAttempts,
				})
				if err != nil {
					return "", totalUsage, fmt.Errorf("tool loop park waiter: %w", err)
				}
				if emit != nil {
					payload, _ := json.Marshal(map[string]any{
						"attempt":  parkAttempts + 1,
						"continue": parkResult.Continue,
						"reason":   strings.TrimSpace(parkResult.Reason),
					})
					emit(types.EventRunProgress, "park_wait_finished", payload)
				}
				if parkResult.Continue {
					if injectUserTurns == nil {
						return "", totalUsage, fmt.Errorf("tool loop park waiter continued without an injector")
					}
					if err := appendAssistantText(resp.Text, resp.ReasoningContent); err != nil {
						return "", totalUsage, fmt.Errorf("tool loop persist parked assistant message: %w", err)
					}
					if finalCheckpointInjections >= maxFinalCheckpointInjections {
						return combinedFinalText(resp.Text), totalUsage, nil
					}
					injected, err := injectUserTurns(true)
					if err != nil {
						return "", totalUsage, fmt.Errorf("tool loop inject turns after park: %w", err)
					}
					if len(injected) == 0 {
						// The waiter's readiness and the injector disagreed (the
						// packet was already delivered this activation). Nothing
						// is left to inject: fall through to complete.
						return combinedFinalText(resp.Text), totalUsage, nil
					}
					if err := appendInjected(injected); err != nil {
						return "", totalUsage, fmt.Errorf("tool loop persist injected turns after park: %w", err)
					}
					finalCheckpointInjections++
					lastTurnWasFinalInjection = true
					parkAttempts++
					continue
				}
				if parkResult.Passivate {
					if err := appendAssistantText(resp.Text, resp.ReasoningContent); err != nil {
						return "", totalUsage, fmt.Errorf("tool loop persist passivated assistant message: %w", err)
					}
					return combinedFinalText(resp.Text), totalUsage, &ToolLoopPassivatedError{Reason: parkResult.Reason}
				}
			}
			if err := appendAssistantText(resp.Text, resp.ReasoningContent); err != nil {
				return "", totalUsage, fmt.Errorf("tool loop persist assistant final message: %w", err)
			}
			// Normal completion — return the text.
			return combinedFinalText(resp.Text), totalUsage, nil

		case "max_tokens":
			if req.ToolChoice != "" && len(resp.ToolCalls) == 0 {
				var retryAttempt int
				if requiredNextTool != nil {
					requiredNextTool.Attempts++
					retryAttempt = requiredNextTool.Attempts
					if requiredNextTool.Attempts > maxRequiredNextToolRetries {
						return "", totalUsage, fmt.Errorf("tool loop: required next tool %q was not called after %d retries", requiredNextTool.Name, maxRequiredNextToolRetries)
					}
				}
				if emit != nil {
					retryPayload, _ := json.Marshal(map[string]any{
						"iteration":   i + 1,
						"reason":      "required_tool_not_called",
						"tool_choice": req.ToolChoice,
						"max_tokens":  req.MaxTokens,
						"attempt":     retryAttempt,
					})
					emit(types.EventRunRetry, "required_tool_call", retryPayload)
				}
				reminderMsg, _ := json.Marshal(map[string]any{
					"role": "user",
					"content": []map[string]string{{
						"type": "text",
						"text": "The previous model turn stopped at max_tokens without calling a required tool. Call exactly one available tool now. Do not write prose.",
					}},
				})
				if err := appendMessage("user", reminderMsg); err != nil {
					return "", totalUsage, fmt.Errorf("tool loop persist required-tool retry message: %w", err)
				}
				forceInitialToolChoiceRetry = true
				continue
			}
			if strings.TrimSpace(resp.Text) == "" {
				return combinedFinalText(resp.Text), totalUsage, fmt.Errorf("tool loop: model stopped at max_tokens without text (iteration %d)", i+1)
			}
			maxTokenContinuationAttempts++
			if maxTokenContinuationAttempts > maxTokenContinuationRetries {
				return combinedFinalText(resp.Text), totalUsage, fmt.Errorf("tool loop: model stopped at max_tokens after %d continuation attempts (iteration %d)", maxTokenContinuationAttempts-1, i+1)
			}
			partialTextFragments = append(partialTextFragments, resp.Text)
			if err := appendAssistantText(resp.Text, resp.ReasoningContent); err != nil {
				return "", totalUsage, fmt.Errorf("tool loop persist max_tokens partial assistant: %w", err)
			}
			continuationMsg, _ := json.Marshal(map[string]any{
				"role": "user",
				"content": []map[string]string{{
					"type": "text",
					"text": "The previous model turn stopped because the provider ended the output. Continue from that partial response. Keep the continuation concise; do not restart, repeat, or produce a giant inventory. If more source evidence is required, call the available tools; otherwise finish the remaining answer.",
				}},
			})
			if err := appendMessage("user", continuationMsg); err != nil {
				return "", totalUsage, fmt.Errorf("tool loop persist max_tokens continuation message: %w", err)
			}
			if emit != nil {
				payload, _ := json.Marshal(map[string]any{
					"iteration": i + 1,
					"attempt":   maxTokenContinuationAttempts,
					"reason":    "provider_output_stopped_with_partial_text",
				})
				emit(types.EventRunRetry, "max_tokens_continuation", payload)
			}
			continue

		default:
			return "", totalUsage, fmt.Errorf("tool loop: unsupported stop reason %q (iteration %d)", resp.StopReason, i+1)
		}
	}

}

func requiredToolCalled(required *pendingRequiredTool, calls []types.ToolCall) bool {
	if required == nil || strings.TrimSpace(required.Name) == "" {
		return false
	}
	for _, call := range calls {
		if call.Name == required.Name {
			return true
		}
	}
	return false
}

func requiredToolSucceeded(name string, calls []types.ToolCall, results []types.ToolResult) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	limit := len(calls)
	if len(results) < limit {
		limit = len(results)
	}
	for i := 0; i < limit; i++ {
		if calls[i].Name == name && !results[i].IsError {
			return true
		}
	}
	return false
}

func exactRequiredToolChoice(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "required"
	}
	return "function:" + name
}

func isExactRequiredToolChoice(choice string) bool {
	_, ok := exactRequiredToolChoiceName(choice)
	return ok
}

func exactRequiredToolChoiceName(choice string) (string, bool) {
	name, ok := strings.CutPrefix(strings.TrimSpace(choice), "function:")
	if !ok {
		return "", false
	}
	name = strings.TrimSpace(name)
	return name, name != ""
}

func toolCallsExactlyMatchName(calls []types.ToolCall, name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || len(calls) == 0 {
		return false
	}
	for _, call := range calls {
		if strings.TrimSpace(call.Name) != name {
			return false
		}
	}
	return true
}

func isExactInitialToolChoicePreconditionError(choice string, err error) bool {
	if !isExactRequiredToolChoice(choice) || err == nil {
		return false
	}
	return isProviderPreconditionError(err)
}

func isProviderPreconditionError(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "412") ||
		strings.Contains(text, "precondition failed") ||
		strings.Contains(text, "thinking mode does not support this tool_choice")
}

// isTransientProviderError reports whether a provider call error is a
// recoverable outage rather than a request failure. Typed errors that expose
// Transient() bool (gatewayHTTPStatusError: 429 + 5xx) are authoritative;
// the string fallback covers providers that flatten status into the message
// (matches the existing precondition-detection convention in this file).
// IsModelFailoverError reports whether a provider error, after its retries,
// should move a run to the next model in its pool: rate limits and usage
// limits, 5xx and timeouts, and a model the provider or the catalog does
// not serve. A malformed request of ours is not one.
func IsModelFailoverError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, ErrNoProgress) {
		return false
	}
	if isTransientProviderError(err) || IsProviderRateLimitError(err) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	text := strings.ToLower(err.Error())
	for _, marker := range []string{
		"usage limit", "usage_limit", "quota", "not in the catalog", "unsupported model", "unsupported provider",
		"model_not_found", "model not found", "does not exist", "timeout", "timed out",
		"circuit open", "breaker open",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

// fillFallbackSelection keeps the run's reasoning effort and output budget
// on the fallback model unless the fallback names its own.
func fillFallbackSelection(next, from provideriface.LLMSelection) provideriface.LLMSelection {
	if next.ReasoningEffort == "" {
		next.ReasoningEffort = from.ReasoningEffort
	}
	if next.MaxTokens <= 0 {
		next.MaxTokens = from.MaxTokens
	}
	if next.Source == "" {
		next.Source = "model_failover"
	}
	return next
}

// stripProviderReplay drops provider-specific reasoning replay from the
// history: one provider's reasoning items are not valid input to another.
func stripProviderReplay(messages []json.RawMessage) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(messages))
	for _, msg := range messages {
		var decoded map[string]any
		if json.Unmarshal(msg, &decoded) == nil {
			if _, ok := decoded["reasoning_content"]; ok {
				delete(decoded, "reasoning_content")
				if encoded, err := json.Marshal(decoded); err == nil {
					out = append(out, encoded)
					continue
				}
			}
		}
		out = append(out, msg)
	}
	return out
}

func isTransientProviderError(err error) bool {
	if err == nil || errors.Is(err, ErrNoProgress) {
		return false
	}
	var transient interface{ Transient() bool }
	if errors.As(err, &transient) && transient.Transient() {
		return true
	}
	text := strings.ToLower(err.Error())
	for _, marker := range []string{
		"status 429", "status 500", "status 502", "status 503", "status 504",
		"too many requests", "service unavailable", "bad gateway", "gateway timeout",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func toolDefinitionsMatchingName(defs []provideriface.ToolDefinition, name string) []provideriface.ToolDefinition {
	name = strings.TrimSpace(name)
	if name == "" {
		return defs
	}
	for _, def := range defs {
		if def.Name == name {
			return []provideriface.ToolDefinition{def}
		}
	}
	return defs
}

func extractRequiredNextTool(calls []types.ToolCall, results []types.ToolResult) (pendingRequiredTool, bool) {
	limit := len(results)
	if len(calls) < limit {
		limit = len(calls)
	}
	for i := 0; i < limit; i++ {
		result := results[i]
		if result.IsError {
			continue
		}
		var decoded map[string]any
		if err := json.Unmarshal([]byte(result.Output), &decoded); err != nil {
			continue
		}
		name := firstNonEmpty(
			stringMapValue(decoded, "next_required_tool"),
			stringMapValue(decoded, "next_tool"),
		)
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if !requiredNextToolProtocolAllowed(calls[i].Name, name, decoded) {
			continue
		}
		if required, ok := decoded["delegation_required"].(bool); ok && !required {
			continue
		}
		instruction := strings.TrimSpace(firstNonEmpty(
			stringMapValue(decoded, "next_instruction"),
			requiredNextToolArgsInstruction(decoded),
		))
		return pendingRequiredTool{Name: name, Instruction: instruction}, true
	}
	return pendingRequiredTool{}, false
}

func requiredNextToolProtocolAllowed(string, string, map[string]any) bool {
	return false
}

func successfulTerminalToolNamesWithResults(calls []types.ToolCall, results []types.ToolResult, terminalResults map[string]func(string) bool) []string {
	if len(terminalResults) == 0 {
		return nil
	}
	limit := len(calls)
	if len(results) < limit {
		limit = len(results)
	}
	names := make([]string, 0, limit)
	seen := make(map[string]bool, limit)
	for i := 0; i < limit; i++ {
		name := strings.TrimSpace(calls[i].Name)
		if name == "" || results[i].IsError || !IsStructuredToolSuccess(results[i].Output) {
			continue
		}
		if pred, ok := terminalResults[name]; !ok || !pred(results[i].Output) {
			continue
		}
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}

func IsStructuredToolSuccess(output string) bool {
	var decoded map[string]any
	return json.Unmarshal([]byte(strings.TrimSpace(output)), &decoded) == nil && len(decoded) > 0
}

func requiredNextToolArgsInstruction(decoded map[string]any) string {
	args, _ := decoded["next_required_args"].(map[string]any)
	if args == nil {
		args, _ = decoded["start_args"].(map[string]any)
	}
	if len(args) == 0 {
		return ""
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		return ""
	}
	return "Use these required arguments as the base: " + string(encoded)
}

func requiredNextToolReminderText(required pendingRequiredTool, reason string) string {
	var b strings.Builder
	b.WriteString("Runtime-required continuation: call ")
	b.WriteString(required.Name)
	b.WriteString(" now. Do not end the turn and do not write a prose summary before this tool call.")
	if strings.TrimSpace(required.Instruction) != "" {
		b.WriteString("\n\n")
		b.WriteString(strings.TrimSpace(required.Instruction))
	}
	if strings.TrimSpace(reason) != "" {
		b.WriteString("\n\nReason: ")
		b.WriteString(reason)
	}
	return b.String()
}

func requiredInitialToolChoiceReminderText(requiredName, reason string) string {
	requiredName = strings.TrimSpace(requiredName)
	reason = strings.TrimSpace(reason)
	if requiredName == "patch_texture" && reason == "required_initial_tool_failed" {
		return "The previous required initial patch_texture call failed. Review the tool error above and fix the issue. If the change spans multiple sections or is a full-document draft (especially v0→v1 or v1→v2), call rewrite_texture instead. Otherwise, call patch_texture again with corrected arguments. Common fixes: use the current base_revision_id from the document outline, use append_block for new paragraphs, or use update_block_text only when the structured outline gives the exact block_id to update."
	}
	return fmt.Sprintf("The previous model turn did not call the required initial tool %q (%s). Call exactly that available tool now. Do not write prose and do not call any other tool.", requiredName, reason)
}

func CallToolLoopProviderWithRetries(ctx context.Context, provider provideriface.ToolLoopProvider, req provideriface.ToolLoopRequest, emit provideriface.EventEmitFunc) (*provideriface.ToolLoopResponse, error) {
	return callToolLoopProviderWithPoolRetries(ctx, provider, req, emit, false, 1)
}

// callToolLoopProviderWithPoolRetries is CallToolLoopProviderWithRetries
// for a pool member. With a member left (hasFallback), an error that a
// failover answers better than a wait (failsOverWithoutRetry) returns at
// once. Without one, the rate-limit backoff runs rounds times; when earlier
// members skipped theirs (rounds > 1) an open circuit is waited on too,
// since the cooldown may end and the gateway let a probe through.
func callToolLoopProviderWithPoolRetries(ctx context.Context, provider provideriface.ToolLoopProvider, req provideriface.ToolLoopRequest, emit provideriface.EventEmitFunc, hasFallback bool, rounds int) (*provideriface.ToolLoopResponse, error) {
	if rounds < 1 {
		rounds = 1
	}
	var lastErr error
	for attempt := 0; ; attempt++ {
		resp, err := provider.CallWithTools(ctx, req)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		// A provider quota is the tool loop's to switch models on, not
		// a rate limit to back off here.
		if _, quota := provideriface.AsProviderQuota(err); quota {
			return nil, lastErr
		}
		if hasFallback && failsOverWithoutRetry(err) {
			return nil, lastErr
		}
		// The gateway's typed upstream refusal carries its own Retry-After:
		// with no member to fail over to, wait that long, not a fixed
		// delay picked in advance.
		if refusal, ok := provideriface.AsUpstreamRefusal(err); ok {
			if hasFallback {
				return nil, lastErr
			}
			if len(providerRateLimitRetryDelays) == 0 || attempt >= len(providerRateLimitRetryDelays)*rounds {
				return nil, lastErr
			}
			wait := refusal.RetryAfter
			payload, _ := json.Marshal(map[string]any{
				"reason":   "provider_rate_limit",
				"attempt":  attempt + 1,
				"delay_ms": wait.Milliseconds(),
				"error":    err.Error(),
			})
			if emit != nil {
				emit(types.EventRunRetry, "provider_rate_limit", payload)
			}
			if err := sleepContext(ctx, wait); err != nil {
				return nil, err
			}
			continue
		}
		retryable := IsProviderRateLimitError(err) || (!hasFallback && rounds > 1 && isCircuitOpenError(err))
		if !retryable || len(providerRateLimitRetryDelays) == 0 || attempt >= len(providerRateLimitRetryDelays)*rounds {
			return nil, lastErr
		}
		delay := providerRateLimitRetryDelays[attempt%len(providerRateLimitRetryDelays)]
		payload, _ := json.Marshal(map[string]any{
			"reason":   "provider_rate_limit",
			"attempt":  attempt + 1,
			"delay_ms": delay.Milliseconds(),
			"error":    err.Error(),
		})
		if emit != nil {
			emit(types.EventRunRetry, "provider_rate_limit", payload)
		}
		if err := sleepContext(ctx, delay); err != nil {
			return nil, err
		}
	}
}

// failsOverWithoutRetry reports whether a pool member's error should move
// the run to the next member without the same-model backoff: every
// failover class except the two 429s that clear in seconds and are not the
// member's fault. A Synthetic concurrency 429 ("concurrency limit") is the
// account's in-flight ceiling; the gateway demotes the model itself after a
// streak. The gateway's own per-computer limits ("for autoputer", "for this
// autoputer") refuse every member alike.
func failsOverWithoutRetry(err error) bool {
	if !IsModelFailoverError(err) {
		return false
	}
	text := strings.ToLower(err.Error())
	for _, marker := range []string{"concurrency limit", "too many concurrent", "for autoputer", "for this autoputer"} {
		if strings.Contains(text, marker) {
			return false
		}
	}
	return true
}

func isCircuitOpenError(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "circuit open") || strings.Contains(text, "breaker open")
}

func IsProviderRateLimitError(err error) bool {
	if err == nil || errors.Is(err, ErrNoProgress) {
		return false
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "429") ||
		strings.Contains(text, "too many requests") ||
		strings.Contains(text, "rate limit") ||
		strings.Contains(text, "rate_limited")
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func toolDefinitionNames(defs []provideriface.ToolDefinition) []string {
	names := make([]string, 0, len(defs))
	for _, def := range defs {
		name := strings.TrimSpace(def.Name)
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

func toolCallNames(calls []types.ToolCall) []string {
	names := make([]string, 0, len(calls))
	for _, call := range calls {
		name := strings.TrimSpace(call.Name)
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

func toolLoopMessageRoles(messages []json.RawMessage) []string {
	roles := make([]string, 0, len(messages))
	for _, raw := range messages {
		role := runMemoryMessageRole(raw)
		if role == "" {
			role = "unknown"
		}
		roles = append(roles, role)
	}
	return roles
}

// buildAssistantContent constructs the content blocks for an assistant
// message that may contain text and tool calls.
func buildAssistantContent(text string, toolCalls []types.ToolCall) []any {
	var content []any

	// Add text content if present.
	if text != "" {
		content = append(content, map[string]string{
			"type": "text",
			"text": text,
		})
	}

	// Add tool_use blocks for each tool call.
	for _, call := range toolCalls {
		content = append(content, map[string]any{
			"type":  "tool_use",
			"id":    call.ID,
			"name":  call.Name,
			"input": json.RawMessage(call.Arguments),
		})
	}

	return content
}

// buildToolResultContent constructs the content blocks for a user message
// containing tool results, following the Anthropic Messages API convention.
func buildToolResultContent(results []types.ToolResult) []any {
	content := make([]any, 0, len(results))
	for _, result := range results {
		entry := map[string]any{
			"type":        "tool_result",
			"tool_use_id": result.CallID,
			"content":     result.Output,
		}
		if result.IsError {
			entry["is_error"] = true
		}
		content = append(content, entry)
	}
	return content
}

// --- provideriface.ToolLoopProvider adapter for providers that don't natively support it ---

// toolLoopAdapter wraps a basic Provider to implement provideriface.ToolLoopProvider by
// converting tool-loop calls into the simpler Provider.Execute interface.
// This is used when a provider (like the StubProvider or BridgeProvider)
// doesn't directly implement CallWithTools.
//
// The adapter converts the tool-loop request into a RunRecord-like call
// through the Provider.Execute method. It does NOT support actual tool-calling
// (it ignores tool definitions and always returns end_turn), so it should
// only be used when the runtime wants the executeTask path without the
// tool-calling loop.
type toolLoopAdapter struct {
	provideriface.Provider
}

// CallWithTools implements provideriface.ToolLoopProvider by delegating to the underlying
// Provider's Execute method. The adapter extracts the last user message as
// the prompt and returns a single-turn end_turn response.
func (a *toolLoopAdapter) CallWithTools(ctx context.Context, req provideriface.ToolLoopRequest) (*provideriface.ToolLoopResponse, error) {
	// Extract the last user message as the prompt for the simple provider.
	prompt := extractLastUserMessage(req.Messages)

	task := &types.RunRecord{
		Prompt: prompt,
	}

	var capturedText string
	emit := func(kind types.EventKind, phase string, payload json.RawMessage) {
		// Capture delta text for the response.
		if kind == types.EventRunDelta {
			var delta struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(payload, &delta); err == nil && delta.Text != "" {
				capturedText += delta.Text
			}
		}
	}

	err := a.Execute(ctx, task, emit)
	if err != nil {
		return nil, err
	}

	result := capturedText
	if result == "" {
		result = task.Result
	}

	return &provideriface.ToolLoopResponse{
		StopReason: "end_turn",
		Text:       result,
		Usage:      provideriface.TokenUsage{},
	}, nil
}

// extractLastUserMessage finds the last user-role message in the conversation
// history and returns its text content. Falls back to an empty string.
func extractLastUserMessage(messages []json.RawMessage) string {
	for i := len(messages) - 1; i >= 0; i-- {
		var msg struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		}
		if err := json.Unmarshal(messages[i], &msg); err != nil {
			continue
		}
		if msg.Role == "user" {
			return extractTextFromContent(msg.Content)
		}
	}
	return ""
}

// extractTextFromContent extracts text from a message content field, which
// may be a string, an array of content blocks, or null.
func extractTextFromContent(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var text string
		for _, item := range v {
			if block, ok := item.(map[string]any); ok {
				if blockType, _ := block["type"].(string); blockType == "text" {
					if t, _ := block["text"].(string); t != "" {
						text += t
					}
				}
				// Skip tool_result blocks when extracting text.
			}
		}
		return text
	default:
		return ""
	}
}

// AsToolLoopProvider converts a Provider to a provideriface.ToolLoopProvider. If the
// provider already implements provideriface.ToolLoopProvider, it is returned directly.
// Otherwise, it is wrapped in a toolLoopAdapter that converts tool-loop
// calls into simple provider calls.
func AsToolLoopProvider(p provideriface.Provider) provideriface.ToolLoopProvider {
	if tlp, ok := p.(provideriface.ToolLoopProvider); ok {
		return tlp
	}
	return &toolLoopAdapter{Provider: p}
}

func stringMapValue(m map[string]any, key string) string {
	value := m[key]
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case fmt.Stringer:
		return strings.TrimSpace(typed.String())
	}
	rv := reflect.ValueOf(value)
	if rv.IsValid() && rv.Kind() == reflect.String {
		return strings.TrimSpace(rv.String())
	}
	return ""
}

func runMemoryMessageRole(msg json.RawMessage) string {
	var parsed struct {
		Role string `json:"role"`
	}
	if err := json.Unmarshal(msg, &parsed); err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Role)
}

func truncatePromptSnippet(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 || len(value) <= limit {
		return value
	}
	return strings.TrimSpace(value[:limit]) + "..."
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

// costDesk names the desk whose run makes a model call, for the cost page's
// per-desk and per-package grouping (MA3.9).
func costDesk(ctx context.Context) string {
	exec := ExecutionContextFrom(ctx)
	if exec.RunRecord != nil && strings.TrimSpace(exec.RunRecord.AgentProfile) != "" {
		return strings.TrimSpace(exec.RunRecord.AgentProfile)
	}
	return exec.Profile
}
