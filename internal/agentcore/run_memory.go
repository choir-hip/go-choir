package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/provideriface"

	"github.com/yusefmosiah/go-choir/internal/modelcatalog"
	runtimestore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
)

var (
	// ErrContextOverflowRecoveryFailed marks a context overflow that remained
	// blocked after the runtime compacted durable run memory and retried once.
	ErrContextOverflowRecoveryFailed = errors.New("context overflow recovery failed")

	// ErrRunMemoryCompactionFailed marks a failure in durable memory compaction
	// before a provider call.
	ErrRunMemoryCompactionFailed = errors.New("run memory compaction failed")

	// ErrRuntimeInjectionAppendFailed distinguishes a failed durable append of a
	// runtime-authenticated control occurrence from ordinary conversation-memory
	// failures. The exact delivered lifecycle run must remain retryable because
	// the occurrence has not yet become model-visible durable memory.
	ErrRuntimeInjectionAppendFailed = errors.New("runtime injection memory append failed")

	runMemoryCompactionLocks sync.Map
)

const (
	// runMetadataActorRewarmSource names the earlier activation of the same
	// actor whose memory a new run continues (written by textureowner).
	runMetadataActorRewarmSource = "actor_rewarm_source_loop_id"
	// runMetadataCarryActorConversation makes a Texture run continue that
	// activation's conversation verbatim (texture.hold_trajectory, docs/design/texture-holds-the-trajectory-2026-10-25.md).
	runMetadataCarryActorConversation = "actor_rewarm_carry_conversation"
)

type runMemoryManager struct {
	// startedFresh is set by initialize when it took the run's initial messages
	// as the start of its memory (not a replay of an earlier activation).
	startedFresh bool
	store        *runtimestore.Store
	// history, when set by runtime construction, serves archived run-memory
	// and run-event reads under the incomplete-only fallback policy.
	history *Runtime
	rec     *types.RunRecord
	cfg     provideriface.Config
	emit    provideriface.EventEmitFunc
	// contextModel only sizes the context window for the compaction
	// threshold. No model call is made from it: a compaction asks the
	// thread (toolregistry.ThreadCall).
	contextModel              string
	promptOverheadTokens      int
	overflowRecoveryAttempted bool
	compactionInProgress      bool
	// resumeTurn and refreshTurn build the run-context turn (run_context.go):
	// resumeTurn is appended when an activation resumes existing memory,
	// refreshTurn after a compaction. Nil appends nothing.
	resumeTurn  func() json.RawMessage
	refreshTurn func() json.RawMessage
}

func newRunMemoryManager(store *runtimestore.Store, rec *types.RunRecord, cfg provideriface.Config, emit provideriface.EventEmitFunc) *runMemoryManager {
	return &runMemoryManager{
		store: store,
		rec:   rec,
		cfg:   provideriface.NormalizeConfig(cfg),
		emit:  emit,
	}
}

func (m *runMemoryManager) withHistoryReader(rt *Runtime) *runMemoryManager {
	m.history = rt
	return m
}

func (m *runMemoryManager) listRunMemoryEntries(ctx context.Context, ownerID, runID string) ([]types.RunMemoryEntry, error) {
	if m.history != nil {
		return m.history.ListRunMemoryEntries(ctx, ownerID, runID)
	}
	return m.store.ListRunMemoryEntries(ctx, ownerID, runID)
}

func (m *runMemoryManager) listRunEvents(ctx context.Context, ownerID, runID string, after int64, limit int) ([]types.EventRecord, error) {
	if m.history != nil {
		return m.history.ListRunEvents(ctx, ownerID, runID, after, limit)
	}
	return m.store.ListEventsAfter(ctx, runID, after, limit)
}

func (m *runMemoryManager) withPromptBudget(contextModel string, promptOverheadTokens int) *runMemoryManager {
	m.contextModel = contextModel
	m.promptOverheadTokens = promptOverheadTokens
	return m
}

// withRunContext sets the run-context turns (see resumeTurn, refreshTurn).
func (m *runMemoryManager) withRunContext(resumeTurn, refreshTurn func() json.RawMessage) *runMemoryManager {
	m.resumeTurn = resumeTurn
	m.refreshTurn = refreshTurn
	return m
}

func (m *runMemoryManager) initialize(ctx context.Context, initialMessages []json.RawMessage) ([]json.RawMessage, error) {
	entries, err := m.listRunMemoryEntries(ctx, m.rec.OwnerID, m.rec.RunID)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		if err := m.carryTexturePriorConversation(ctx); err != nil {
			return nil, err
		}
		if err := m.appendMessages(ctx, initialMessages); err != nil {
			return nil, err
		}
		m.startedFresh = true
	} else if err := m.appendRunContextTurn(ctx, m.resumeTurn); err != nil {
		// A resumed activation replays its history byte for byte and then
		// reads the time; the turn is persisted so the next activation
		// replays it too and the cached prefix holds.
		return nil, err
	}
	return m.contextMessages(ctx)
}

// appendRunContextTurn persists one run-context turn, if build gives one.
func (m *runMemoryManager) appendRunContextTurn(ctx context.Context, build func() json.RawMessage) error {
	if build == nil {
		return nil
	}
	msg := build()
	if len(msg) == 0 {
		return nil
	}
	if err := m.appendMessage(ctx, runMemoryMessageRole(msg), msg); err != nil {
		return fmt.Errorf("append run context turn: %w", err)
	}
	return nil
}

// carryTexturePriorConversation is the only thing a new run inherits from an
// earlier one: a Texture run with actor_rewarm_carry_conversation continues
// its document's conversation. Every other desk starts from its system prompt
// and REPL only (owner, 2026-11-01: "get rid of that seed"). Nothing
// replaces the seed.
func (m *runMemoryManager) carryTexturePriorConversation(ctx context.Context) error {
	if m == nil || m.store == nil || m.rec == nil {
		return nil
	}
	ownerID := strings.TrimSpace(m.rec.OwnerID)
	computerID := strings.TrimSpace(m.rec.ComputerID)
	agentID := strings.TrimSpace(m.rec.AgentID)
	runID := strings.TrimSpace(m.rec.RunID)
	if ownerID == "" || computerID == "" || agentID == "" || runID == "" {
		return nil
	}
	if metadataBoolValue(m.rec.Metadata, runMetadataCarryActorConversation) && agentProfileForRun(m.rec) == deskmanifest.DocumentCustodianName() {
		return m.carryActorConversation(ctx, ownerID, computerID, agentID, runID)
	}
	return nil
}

// carryActorConversation continues the actor's earlier activation: its latest
// checkpoint (as this run's checkpoint) and the messages after it, verbatim,
// so a Texture wake sees its own casts and writes and the owner's earlier
// turns. The source is the run named by actor_rewarm_source_loop_id when it
// holds this actor's memory, else the actor's newest run with memory; the
// continuity is the agent's, never a run's (PD2). Carried messages keep
// their message role: a runtime injection authorizes delivery only in the
// run it was injected into, so none is carried as one. Every earlier message,
// run-context turns included, is carried byte for byte so the provider's
// warm prompt cache holds across wakes (owner, 2026-11-09: history is kept,
// never trimmed); the new run's context turn, prompt and frame are appended
// after it. A last cell cut off before its result is dropped. The bound is
// the run's own threshold compaction.
func (m *runMemoryManager) carryActorConversation(ctx context.Context, ownerID, computerID, agentID, runID string) error {
	sourceRunID := strings.TrimSpace(metadataStringValue(m.rec.Metadata, runMetadataActorRewarmSource))
	var priorEntries []types.RunMemoryEntry
	if sourceRunID != "" && sourceRunID != runID {
		entries, err := m.listRunMemoryEntries(ctx, ownerID, sourceRunID)
		if err != nil {
			return fmt.Errorf("load actor conversation %s: %w", sourceRunID, err)
		}
		if runMemoryEntriesOfAgent(entries, agentID) {
			priorEntries = entries
		}
	}
	if len(priorEntries) == 0 {
		var err error
		if m.history != nil {
			sourceRunID, priorEntries, err = m.history.LatestActorRunMemoryEntries(ctx, ownerID, computerID, agentID, runID)
		} else {
			sourceRunID, priorEntries, err = m.store.LatestActorRunMemoryEntries(ctx, ownerID, computerID, agentID, runID)
		}
		if err != nil {
			if errors.Is(err, runtimestore.ErrNotFound) {
				return nil
			}
			return fmt.Errorf("load actor conversation: %w", err)
		}
	}
	// The carried conversation holds what the earlier run read: the new run
	// starts with that run's recorded labels (MA3.5).
	if carried, err := m.store.RunLabels(ctx, ownerID, computerID, sourceRunID); err == nil && len(carried) > 0 {
		if _, err := m.store.UnionRunLabels(ctx, ownerID, computerID, runID, carried); err != nil && !errors.Is(err, runtimestore.ErrNotFound) {
			return fmt.Errorf("carry actor conversation labels: %w", err)
		}
	}
	checkpoint, tail := latestRunMemoryCheckpointAndTail(priorEntries)
	tail = carryableRunMemoryTail(tail)
	// The carried checkpoint renders as the same message it rendered as in
	// the source run: same summary, same TokensBefore (the number is in the
	// rendered text), so message 0 is byte-equal at every hop.
	checkpointTokens := latestRunMemoryCheckpointTokens(priorEntries)
	// The checkpoint and the carried messages are one write, one tape
	// event, durable before it returns (storage solutions 2, S5).
	var batch []types.RunMemoryEntry
	if checkpoint != "" {
		batch = append(batch, types.RunMemoryEntry{
			RunID:        runID,
			OwnerID:      ownerID,
			AgentID:      agentID,
			Kind:         types.RunMemoryEntryCompaction,
			Summary:      checkpoint,
			TokensBefore: checkpointTokens,
			Reason:       "actor_rewarm",
			Details: map[string]any{
				"source_loop_id":    sourceRunID,
				"carried_messages":  len(tail),
				"checkpoint_status": "carried_actor_conversation",
			},
		})
	}
	for _, entry := range tail {
		batch = append(batch, m.messageEntry(runMemoryMessageRole(entry.Message), entry.Message))
	}
	if _, err := m.store.AppendRunMemoryEntries(ctx, batch); err != nil {
		return fmt.Errorf("carry actor conversation: %w", err)
	}
	tailMessages := make([][]byte, len(tail))
	for i, entry := range tail {
		tailMessages[i] = entry.Message
	}
	runMemoryCarry.recordCarry(checkpoint != "", tailMessages)
	return nil
}

// runMemoryEntriesOfAgent reports a non-empty memory whose messages all
// belong to agentID.
func runMemoryEntriesOfAgent(entries []types.RunMemoryEntry, agentID string) bool {
	found := false
	for _, entry := range entries {
		if entry.Kind != types.RunMemoryEntryMessage && entry.Kind != types.RunMemoryEntryCompaction {
			continue
		}
		if strings.TrimSpace(entry.AgentID) != agentID {
			return false
		}
		found = true
	}
	return found
}

// latestRunMemoryCheckpointTokens is the TokensBefore of the newest
// compaction entry, the number its rendered summary message embeds.
func latestRunMemoryCheckpointTokens(entries []types.RunMemoryEntry) int {
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Kind == types.RunMemoryEntryCompaction {
			return entries[i].TokensBefore
		}
	}
	return 0
}

// carryableRunMemoryTail drops tool results whose call
// is not carried, and cuts the tail before the first tool_use whose result
// never arrived, so the carried conversation is one a provider accepts.
func carryableRunMemoryTail(tail []types.RunMemoryEntry) []types.RunMemoryEntry {
	out := make([]types.RunMemoryEntry, 0, len(tail))
	pending := map[string]int{} // tool_use id -> index in out of its call
	called := map[string]bool{}
	for _, entry := range tail {
		var parsed struct {
			Content []struct {
				Type      string `json:"type"`
				ID        string `json:"id"`
				ToolUseID string `json:"tool_use_id"`
			} `json:"content"`
		}
		_ = json.Unmarshal(entry.Message, &parsed)
		orphan := false
		for _, block := range parsed.Content {
			if block.Type == "tool_result" && !called[block.ToolUseID] {
				orphan = true
			}
		}
		if orphan {
			continue
		}
		for _, block := range parsed.Content {
			if block.Type == "tool_use" {
				called[block.ID] = true
			}
		}
		for _, block := range parsed.Content {
			switch block.Type {
			case "tool_use":
				pending[block.ID] = len(out)
			case "tool_result":
				delete(pending, block.ToolUseID)
			}
		}
		out = append(out, entry)
	}
	cut := len(out)
	for _, idx := range pending {
		cut = min(cut, idx)
	}
	return out[:cut]
}

func latestRunMemoryCheckpointAndTail(entries []types.RunMemoryEntry) (string, []types.RunMemoryEntry) {
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Kind == types.RunMemoryEntryCompaction {
			latest := entries[i]
			tail := make([]types.RunMemoryEntry, 0, len(entries)-i-1)
			if strings.TrimSpace(latest.FirstKeptEntryID) != "" {
				keep := false
				for _, entry := range entries[:i] {
					if entry.EntryID == latest.FirstKeptEntryID {
						keep = true
					}
					if keep && entry.Kind == types.RunMemoryEntryMessage && len(entry.Message) > 0 {
						tail = append(tail, entry)
					}
				}
			}
			for _, entry := range entries[i+1:] {
				if entry.Kind == types.RunMemoryEntryMessage && len(entry.Message) > 0 {
					tail = append(tail, entry)
				}
			}
			return strings.TrimSpace(latest.Summary), tail
		}
	}
	return "", entries
}

func (m *runMemoryManager) hooks() toolregistry.ToolLoopMemoryHooks {
	return toolregistry.ToolLoopMemoryHooks{
		BeforeProviderCall:  m.beforeProviderCall,
		AfterAppendMessage:  m.afterAppendMessage,
		OnProviderError:     m.onProviderError,
		AfterAppendInjected: m.afterAppendInjected,
	}
}

func (m *runMemoryManager) beforeProviderCall(ctx context.Context, _ []json.RawMessage) ([]json.RawMessage, error) {
	compacted, err := m.compactIfNeeded(ctx, "threshold", false)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRunMemoryCompactionFailed, err)
	}
	if compacted {
		// The summary may have dropped the run's facts; a compaction has
		// already rewritten the prefix, so re-reading them costs no cache.
		if err := m.appendRunContextTurn(ctx, m.refreshTurn); err != nil {
			return nil, err
		}
	}
	return m.contextMessages(ctx)
}

func (m *runMemoryManager) afterAppendMessage(ctx context.Context, role string, msg json.RawMessage) error {
	if strings.TrimSpace(role) == "" {
		role = runMemoryMessageRole(msg)
	}
	if err := m.appendMessage(ctx, role, msg); err != nil {
		if role == types.RunMemoryRoleRuntimeInjection {
			return fmt.Errorf("%w: %v", ErrRuntimeInjectionAppendFailed, err)
		}
		return err
	}
	m.noteInjection(role, msg)
	return nil
}

// noteInjection keeps the legacy observational metadata of an injection, only
// after its durable append succeeded. Injection dedupe and report authority
// never trust it.
func (m *runMemoryManager) noteInjection(role string, msg json.RawMessage) {
	if role != types.RunMemoryRoleRuntimeInjection || m.rec == nil {
		return
	}
	seen, _ := lifecycleInjectionIDsFromRunMemory(m.rec, []types.RunMemoryEntry{{
		RunID: m.rec.RunID, OwnerID: m.rec.OwnerID, AgentID: m.rec.AgentID,
		Kind: types.RunMemoryEntryMessage, Role: role, Message: msg,
	}})
	ids := make([]string, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	appendCoagentUpdateIDsForRun(m.rec, ids)
}

// afterAppendInjected writes injections appended at one moment as one write
// (one tape op; several events only for a list over the store's byte budget).
// The write is at the same point and under the same failure as the
// one-at-a-time form: an error is ErrRuntimeInjectionAppendFailed, and the
// store's *RunMemoryPartialError stays reachable behind it. Each injection
// that is durable is noted, as the one-at-a-time form noted each as it
// succeeded; one that is not durable, and one whose event's outcome is unknown,
// is not (the one-at-a-time form noted nothing for the entry that failed). So
// the update ids of the rest stay pending and are delivered again, and an id
// whose event proves durable later is read from durable memory by the same
// run's dedupe (lifecycleInjectionIDsFromRunMemory). A rare second delivery of
// an unknown-outcome event is possible; a lost delivery is not.
func (m *runMemoryManager) afterAppendInjected(ctx context.Context, role string, msgs []json.RawMessage) error {
	err := m.appendMessages(ctx, msgs, role)
	durable := len(msgs)
	if err != nil {
		durable = durableRunMemoryEntries(err)
	}
	for _, msg := range msgs[:durable] {
		m.noteInjection(role, msg)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRuntimeInjectionAppendFailed, err)
	}
	return nil
}

// durableRunMemoryEntries is how many leading entries of a batched append are
// durable although it failed (0 when the error says nothing of a prefix).
func durableRunMemoryEntries(err error) int {
	var partial *runtimestore.RunMemoryPartialError
	if errors.As(err, &partial) {
		return len(partial.Durable)
	}
	return 0
}

func (m *runMemoryManager) onProviderError(ctx context.Context, _ []json.RawMessage, providerErr error) ([]json.RawMessage, bool, error) {
	if !isContextOverflowError(providerErr) {
		return nil, false, nil
	}
	if m.overflowRecoveryAttempted {
		return nil, false, fmt.Errorf("%w: %w", ErrContextOverflowRecoveryFailed, providerErr)
	}
	m.overflowRecoveryAttempted = true

	compacted, err := m.compactIfNeeded(ctx, "context_overflow", true)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %v: %w", ErrContextOverflowRecoveryFailed, err, providerErr)
	}
	if !compacted {
		return nil, false, fmt.Errorf("%w: no compactable run memory: %w", ErrContextOverflowRecoveryFailed, providerErr)
	}
	if err := m.appendRunContextTurn(ctx, m.refreshTurn); err != nil {
		return nil, false, fmt.Errorf("%w: %v: %w", ErrContextOverflowRecoveryFailed, err, providerErr)
	}
	payload, _ := json.Marshal(map[string]any{
		"reason":  "context_overflow",
		"attempt": 1,
	})
	m.emit(types.EventRunRetry, "run_memory", payload)

	messages, err := m.contextMessages(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("%w: rebuild compacted context: %v: %w", ErrContextOverflowRecoveryFailed, err, providerErr)
	}
	return messages, true, nil
}

func (m *runMemoryManager) appendMessage(ctx context.Context, role string, msg json.RawMessage) error {
	_, err := m.store.AppendRunMemoryEntry(ctx, m.messageEntry(role, msg))
	if err == nil {
		runMemoryCarry.recordNew(msg)
	}
	return err
}

func (m *runMemoryManager) messageEntry(role string, msg json.RawMessage) types.RunMemoryEntry {
	return types.RunMemoryEntry{
		RunID:   m.rec.RunID,
		OwnerID: m.rec.OwnerID,
		AgentID: m.rec.AgentID,
		Kind:    types.RunMemoryEntryMessage,
		Role:    role,
		Message: cloneRawMessage(msg),
	}
}

// appendMessages appends the run's opening messages as one write: one tape
// event, durable before it returns.
func (m *runMemoryManager) appendMessages(ctx context.Context, msgs []json.RawMessage, roleOverride ...string) error {
	if len(msgs) > 1 {
		batch := make([]types.RunMemoryEntry, 0, len(msgs))
		for _, msg := range msgs {
			role := runMemoryMessageRole(msg)
			if len(roleOverride) > 0 {
				role = roleOverride[0]
			}
			batch = append(batch, m.messageEntry(role, msg))
		}
		_, err := m.store.AppendRunMemoryEntries(ctx, batch)
		if err == nil {
			runMemoryCarry.recordNew(msgs...)
		} else if n := durableRunMemoryEntries(err); n > 0 {
			// The counters count what was written, as the per-entry form did.
			runMemoryCarry.recordNew(msgs[:n]...)
		}
		return err
	}
	for _, msg := range msgs {
		if err := m.appendMessage(ctx, runMemoryMessageRole(msg), msg); err != nil {
			return err
		}
	}
	return nil
}

func (m *runMemoryManager) contextMessages(ctx context.Context) ([]json.RawMessage, error) {
	entries, err := m.listRunMemoryEntries(ctx, m.rec.OwnerID, m.rec.RunID)
	if err != nil {
		return nil, err
	}
	return buildRunMemoryContext(entries), nil
}

func (m *runMemoryManager) compactIfNeeded(ctx context.Context, reason string, force bool) (bool, error) {
	entries, err := m.listRunMemoryEntries(ctx, m.rec.OwnerID, m.rec.RunID)
	if err != nil {
		return false, err
	}
	if len(entries) == 0 {
		if force && canCheckpointRunEventLedger(reason) {
			return m.compactRunEventLedger(ctx, entries, reason)
		}
		return false, nil
	}
	if !force {
		tokens := m.estimatePromptPressureTokens(entries)
		if tokens <= m.effectiveContextThresholdTokens() {
			return false, nil
		}
		// Never compact twice in a row. The run-context turn appended
		// after a compaction does not count as new history.
		last := len(entries) - 1
		for last >= 0 && entries[last].Kind == types.RunMemoryEntryMessage && isRunContextMessage(entries[last].Message) {
			last--
		}
		if last >= 0 && entries[last].Kind == types.RunMemoryEntryCompaction {
			return false, nil
		}
	}
	if m.compactionInProgress {
		return false, fmt.Errorf("run memory compaction already in progress for run %s", m.rec.RunID)
	}
	lockKey := m.runCompactionLockKey()
	if lockKey != "" {
		if _, loaded := runMemoryCompactionLocks.LoadOrStore(lockKey, true); loaded {
			return false, fmt.Errorf("run memory compaction already in progress for run %s", m.rec.RunID)
		}
		defer runMemoryCompactionLocks.Delete(lockKey)
	}

	keepRecentTokens := m.cfg.RunMemoryKeepRecentTokens
	if force && reason == "context_overflow" && conversationMessageCount(entries) <= 1 {
		keepRecentTokens = 0
	}
	plan, ok := planRunMemoryCompaction(entries, keepRecentTokens, reason)
	if !ok {
		if force && canCheckpointRunEventLedger(reason) {
			return m.compactRunEventLedger(ctx, entries, reason)
		}
		return false, nil
	}
	m.compactionInProgress = true
	defer func() {
		m.compactionInProgress = false
	}()
	startPayload, _ := json.Marshal(map[string]any{
		"reason":           reason,
		"tokens_before":    plan.TokensBefore,
		"message_count":    plan.CompactedMessages + plan.KeptMessages,
		"threshold_tokens": m.effectiveContextThresholdTokens(),
	})
	m.emit(types.EventRunCompactionStarted, "run_memory", startPayload)

	compaction, err := m.askThreadForCompaction(ctx, plan)
	if err != nil {
		failedPayload, _ := json.Marshal(map[string]any{
			"reason":         reason,
			"tokens_before":  plan.TokensBefore,
			"provider_error": err.Error(),
			"fallback":       "deterministic_emergency",
		})
		m.emit(types.EventRunProgress, "run_memory_compaction_failed", failedPayload)
		compaction = deterministicEmergencyRunMemoryCompaction(plan, err)
	}

	entry, err := m.store.AppendRunMemoryEntry(ctx, types.RunMemoryEntry{
		RunID:            m.rec.RunID,
		OwnerID:          m.rec.OwnerID,
		AgentID:          m.rec.AgentID,
		Kind:             types.RunMemoryEntryCompaction,
		Summary:          compaction.Summary,
		FirstKeptEntryID: plan.FirstKeptEntryID,
		TokensBefore:     plan.TokensBefore,
		Reason:           reason,
		Model:            strings.TrimSpace(compaction.Model),
		Details: map[string]any{
			"compacted_messages":        plan.CompactedMessages,
			"kept_messages":             plan.KeptMessages,
			"tokens_after":              plan.TokensAfterEstimate,
			"raw_entry_ids":             plan.RawEntryIDs,
			"raw_tool_result_entry_ids": plan.RawToolResultEntryIDs,
			"checkpoint":                compaction.Details,
			"checkpoint_status":         compaction.Status,
			"checkpoint_provider":       compaction.Provider,
			"checkpoint_model":          compaction.Model,
			"threshold_tokens":          m.effectiveContextThresholdTokens(),
			"prompt_overhead_tokens":    m.promptOverheadTokens,
		},
	})
	if err != nil {
		return false, err
	}

	donePayload, _ := json.Marshal(map[string]any{
		"entry_id":                  entry.EntryID,
		"reason":                    reason,
		"tokens_before":             plan.TokensBefore,
		"tokens_after":              plan.TokensAfterEstimate,
		"first_kept_entry_id":       plan.FirstKeptEntryID,
		"compacted_messages":        plan.CompactedMessages,
		"kept_messages":             plan.KeptMessages,
		"raw_entry_ids":             plan.RawEntryIDs,
		"raw_tool_result_entry_ids": plan.RawToolResultEntryIDs,
		"checkpoint_status":         compaction.Status,
		"checkpoint_provider":       compaction.Provider,
		"checkpoint_model":          compaction.Model,
		"threshold_tokens":          m.effectiveContextThresholdTokens(),
	})
	m.emit(types.EventRunCompactionCompleted, "run_memory", donePayload)
	return true, nil
}

func (m *runMemoryManager) runCompactionLockKey() string {
	if m == nil || m.rec == nil || strings.TrimSpace(m.rec.RunID) == "" {
		return ""
	}
	return strings.TrimSpace(m.rec.OwnerID) + "/" + strings.TrimSpace(m.rec.RunID)
}

func canCheckpointRunEventLedger(reason string) bool {
	return strings.TrimSpace(reason) == "continuation_selection"
}

func (m *runMemoryManager) compactRunEventLedger(ctx context.Context, entries []types.RunMemoryEntry, reason string) (bool, error) {
	eventsForRun, err := m.listRunEvents(ctx, m.rec.OwnerID, m.rec.RunID, 0, 500)
	if err != nil {
		return false, err
	}
	sourceText, summarizedEvents, omittedDeltaEvents := serializeRunEventLedgerForCheckpoint(m.rec, eventsForRun)
	if strings.TrimSpace(sourceText) == "" {
		return false, nil
	}
	tokensBefore := estimateTextTokens(sourceText)
	summary := summarizeRunEventLedgerCheckpoint(reason, sourceText)
	tokensAfter := estimateRawMessageTokens(compactionSummaryMessage(summary, tokensBefore))

	startPayload, _ := json.Marshal(map[string]any{
		"reason":               reason,
		"source":               "run_event_ledger",
		"tokens_before":        tokensBefore,
		"message_count":        len(eventsForRun),
		"event_count":          len(eventsForRun),
		"summarized_events":    summarizedEvents,
		"omitted_delta_events": omittedDeltaEvents,
	})
	m.emit(types.EventRunCompactionStarted, "run_memory", startPayload)

	entry, err := m.store.AppendRunMemoryEntry(ctx, types.RunMemoryEntry{
		RunID:        m.rec.RunID,
		OwnerID:      m.rec.OwnerID,
		AgentID:      m.rec.AgentID,
		Kind:         types.RunMemoryEntryCompaction,
		Summary:      summary,
		TokensBefore: tokensBefore,
		Reason:       reason,
		Details: map[string]any{
			"source":               "run_event_ledger",
			"source_state":         string(m.rec.State),
			"compacted_messages":   0,
			"kept_messages":        0,
			"tokens_after":         tokensAfter,
			"event_count":          len(eventsForRun),
			"summarized_events":    summarizedEvents,
			"omitted_delta_events": omittedDeltaEvents,
			"prior_memory_entries": len(entries),
		},
	})
	if err != nil {
		return false, err
	}

	donePayload, _ := json.Marshal(map[string]any{
		"entry_id":             entry.EntryID,
		"reason":               reason,
		"source":               "run_event_ledger",
		"source_state":         string(m.rec.State),
		"tokens_before":        tokensBefore,
		"tokens_after":         tokensAfter,
		"compacted_messages":   0,
		"kept_messages":        0,
		"event_count":          len(eventsForRun),
		"summarized_events":    summarizedEvents,
		"omitted_delta_events": omittedDeltaEvents,
	})
	m.emit(types.EventRunCompactionCompleted, "run_memory", donePayload)
	return true, nil
}

type runMemoryCompactionPlan struct {
	Summary               string
	PreviousSummary       string
	Reason                string
	FirstKeptEntryID      string
	TokensBefore          int
	TokensAfterEstimate   int
	CompactedMessages     int
	KeptMessages          int
	RawEntryIDs           []string
	RawToolResultEntryIDs []string
	SummarizedEntries     []types.RunMemoryEntry
}

type runMemoryLLMCompaction struct {
	Summary  string
	Details  map[string]any
	Status   string
	Provider string
	Model    string
}

type runMemoryCheckpoint struct {
	CurrentObjective       string   `json:"current_objective"`
	ActiveTask             string   `json:"active_task"`
	UserHardConstraints    []string `json:"user_hard_constraints"`
	CompletedWork          []string `json:"completed_work"`
	KeyDecisions           []string `json:"key_decisions"`
	OpenObligations        []string `json:"open_obligations"`
	FailedAttempts         []string `json:"failed_attempts"`
	SourceEvidenceHandles  []string `json:"source_evidence_handles"`
	RawEntryHandles        []string `json:"raw_entry_handles"`
	RawToolResultHandles   []string `json:"raw_tool_result_handles"`
	FilesDocsResources     []string `json:"files_docs_resources"`
	BlockersUncertainties  []string `json:"blockers_uncertainties"`
	NextActions            []string `json:"next_actions"`
	RetrievalInstructions  []string `json:"retrieval_instructions"`
	ContinuationCheckpoint string   `json:"continuation_checkpoint"`
}

func planRunMemoryCompaction(entries []types.RunMemoryEntry, keepRecentTokens int, reason string) (runMemoryCompactionPlan, bool) {
	latestCompactionIdx := -1
	for i := range entries {
		if entries[i].Kind == types.RunMemoryEntryCompaction {
			latestCompactionIdx = i
		}
	}

	boundaryStart := latestCompactionIdx + 1
	previousSummary := ""
	if latestCompactionIdx >= 0 {
		previousSummary = entries[latestCompactionIdx].Summary
	}

	messageIdxs := runMemoryMessageIndexes(entries[boundaryStart:])
	for i := range messageIdxs {
		messageIdxs[i] += boundaryStart
	}
	if len(messageIdxs) == 0 {
		return runMemoryCompactionPlan{}, false
	}

	if keepRecentTokens < 0 {
		keepRecentTokens = 0
	}
	firstKeptIdx := len(entries)
	keptTokens := 0
	if keepRecentTokens > 0 {
		for i := len(messageIdxs) - 1; i >= 0; i-- {
			idx := messageIdxs[i]
			msgTokens := estimateRawMessageTokens(entries[idx].Message)
			if firstKeptIdx != len(entries) && keptTokens+msgTokens > keepRecentTokens {
				break
			}
			firstKeptIdx = idx
			keptTokens += msgTokens
		}
	}
	if keepRecentTokens > 0 && firstKeptIdx == len(entries) {
		firstKeptIdx = messageIdxs[len(messageIdxs)-1]
	}
	firstKeptIdx = adjustRunMemoryCut(entries, firstKeptIdx, boundaryStart)

	var summarized []types.RunMemoryEntry
	var keptMessages int
	for _, idx := range messageIdxs {
		if idx < firstKeptIdx {
			summarized = append(summarized, entries[idx])
			continue
		}
		keptMessages++
	}
	// Run-context turns are not folded into the summary or listed as raw
	// entries: the compaction re-appends a fresh one (run_context.go). With
	// nothing else to fold, there is nothing to compact.
	summarized = slices.DeleteFunc(summarized, func(entry types.RunMemoryEntry) bool {
		return isRunContextMessage(entry.Message)
	})
	if len(summarized) == 0 && strings.TrimSpace(previousSummary) == "" {
		return runMemoryCompactionPlan{}, false
	}

	firstKeptEntryID := ""
	if firstKeptIdx < len(entries) {
		firstKeptEntryID = entries[firstKeptIdx].EntryID
	}
	tokensBefore := estimateRawMessagesTokens(buildRunMemoryContext(entries))
	summary := summarizeRunMemoryMessages(previousSummary, summarized, reason)
	rawEntryIDs, rawToolResultEntryIDs := runMemoryRawEntryIDs(summarized)

	afterEstimateMessages := []json.RawMessage{compactionSummaryMessage(summary, tokensBefore)}
	for _, idx := range messageIdxs {
		if idx >= firstKeptIdx {
			afterEstimateMessages = append(afterEstimateMessages, entries[idx].Message)
		}
	}

	return runMemoryCompactionPlan{
		Summary:               summary,
		PreviousSummary:       previousSummary,
		Reason:                reason,
		FirstKeptEntryID:      firstKeptEntryID,
		TokensBefore:          tokensBefore,
		TokensAfterEstimate:   estimateRawMessagesTokens(afterEstimateMessages),
		CompactedMessages:     len(summarized),
		KeptMessages:          keptMessages,
		RawEntryIDs:           rawEntryIDs,
		RawToolResultEntryIDs: rawToolResultEntryIDs,
		SummarizedEntries:     append([]types.RunMemoryEntry(nil), summarized...),
	}, true
}

// Prompt-token ceilings on the compaction threshold (owner, 2026-11-09: "keep
// every request within 100,000 prompt tokens; the engineering desk may go to
// 200,000"). Bedrock bills a Haiku 5.5 request over 100k prompt tokens (cache
// reads included) at 5x for the whole request, and that model's catalog window
// is 1,000,000, so 70% of the window would be 700k. Each ceiling sits 10% under
// its limit because the token estimate is approximate. They are constants, not
// settings.
const (
	runMemoryPromptCeilingTokens            = 90_000
	runMemoryEngineeringPromptCeilingTokens = 180_000
)

// promptCeilingTokens is the ceiling for this run's desk: the engineering
// desk (the performer of admitted assignments) gets the higher one.
func (m *runMemoryManager) promptCeilingTokens() int {
	if m.rec != nil && agentProfileForRun(m.rec) == deskmanifest.PerformerName() {
		return runMemoryEngineeringPromptCeilingTokens
	}
	return runMemoryPromptCeilingTokens
}

func (m *runMemoryManager) effectiveContextThresholdTokens() int {
	threshold := m.uncappedContextThresholdTokens()
	if ceiling := m.promptCeilingTokens(); threshold > ceiling {
		return ceiling
	}
	return threshold
}

func (m *runMemoryManager) uncappedContextThresholdTokens() int {
	if m.cfg.RunMemoryContextThresholdTokens > 0 {
		return m.cfg.RunMemoryContextThresholdTokens
	}
	window := modelcatalog.ContextWindowTokensForModel(m.contextModel)
	if window <= 0 {
		window = modelcatalog.DefaultContextWindowTokens
	}
	threshold := int(float64(window) * provideriface.DefaultRunMemoryContextThresholdRatio)
	if threshold <= 0 {
		return provideriface.DefaultRunMemoryPromptReserveTokens
	}
	return threshold
}

func (m *runMemoryManager) estimatePromptPressureTokens(entries []types.RunMemoryEntry) int {
	return estimateRawMessagesTokens(buildRunMemoryContext(entries)) +
		m.promptOverheadTokens +
		provideriface.DefaultRunMemoryPromptReserveTokens
}

// askThreadForCompaction asks the thread for the checkpoint as its own next
// message (owner, 2026-11-08: "Compaction shouldn't be pinned to a model, it
// should use the same model as the thread for caching"; "There shouldn't be a
// 'compactor'"). The loop's hooks offer the call; outside a loop there is none
// and the caller falls to the deterministic summary.
func (m *runMemoryManager) askThreadForCompaction(ctx context.Context, plan runMemoryCompactionPlan) (runMemoryLLMCompaction, error) {
	ask, ok := toolregistry.ThreadCall(ctx)
	if !ok {
		return runMemoryLLMCompaction{}, fmt.Errorf("no thread call: compaction outside the tool loop")
	}
	retrieval := runMemoryRetrievalVerb(m.rec)
	resp, err := ask(ctx, buildRunMemoryCompactionPrompt(m.rec, plan))
	if err != nil {
		return runMemoryLLMCompaction{}, err
	}
	if resp == nil {
		return runMemoryLLMCompaction{}, fmt.Errorf("thread call returned no response")
	}
	checkpoint, err := parseRunMemoryCheckpoint(resp.Text)
	if err != nil {
		if len(resp.ToolCalls) > 0 {
			return runMemoryLLMCompaction{}, fmt.Errorf("thread answered the checkpoint request with a tool call: %w", err)
		}
		return runMemoryLLMCompaction{}, err
	}
	summary := renderRunMemoryCheckpointSummary(checkpoint, plan, retrieval)
	details := checkpointDetails(checkpoint)
	details["llm_stop_reason"] = resp.StopReason
	details["llm_response_model"] = resp.Model
	details["llm_input_tokens"] = resp.Usage.InputTokens
	details["llm_output_tokens"] = resp.Usage.OutputTokens
	details["reasoning_content_present"] = strings.TrimSpace(resp.ReasoningContent) != ""
	am, _ := toolregistry.ActiveModelFrom(ctx)
	return runMemoryLLMCompaction{
		Summary:  summary,
		Details:  details,
		Status:   "llm_checkpoint",
		Provider: am.Provider,
		Model:    firstNonEmpty(resp.Model, am.Model),
	}, nil
}

func buildRunMemoryCompactionPrompt(rec *types.RunRecord, plan runMemoryCompactionPlan) string {
	var b strings.Builder
	b.WriteString("Stop here. Do not continue the work and do not call any tool. Write a typed checkpoint of this conversation so far, for the same agent run to continue from. Reply with only one JSON object, no other text and no hidden reasoning, with these fields:\n")
	b.WriteString(`{"current_objective":"","active_task":"","user_hard_constraints":[],"completed_work":[],"key_decisions":[],"open_obligations":[],"failed_attempts":[],"source_evidence_handles":[],"raw_entry_handles":[],"raw_tool_result_handles":[],"files_docs_resources":[],"blockers_uncertainties":[],"next_actions":[],"retrieval_instructions":[],"continuation_checkpoint":""}`)
	b.WriteString("\n\nRules:\n")
	b.WriteString("- Preserve user hard constraints, current objective, tool obligations, failed attempts, source/evidence handles, and next actions.\n")
	b.WriteString("- Include compacted raw entry ids in raw_entry_handles when they may need exact retrieval.\n")
	b.WriteString("- Include tool-result entry ids in raw_tool_result_handles.\n")
	if retrieval := runMemoryRetrievalVerb(rec); retrieval != "" {
		fmt.Fprintf(&b, "- Use %s(entry_id) in retrieval_instructions when exact raw content may matter.\n", retrieval)
	} else {
		b.WriteString("- This desk cannot retrieve compacted entries; keep everything the next turn needs in the checkpoint fields.\n")
	}
	b.WriteString("- Do not invent facts. Say uncertain when uncertain.\n")
	b.WriteString("- Keep continuation_checkpoint concise but useful.\n")
	if rec != nil {
		b.WriteString("\nRun record:\n")
		fmt.Fprintf(&b, "- loop_id=%s state=%s agent_profile=%s agent_role=%s\n", rec.RunID, rec.State, rec.AgentProfile, rec.AgentRole)
		if strings.TrimSpace(rec.Prompt) != "" {
			fmt.Fprintf(&b, "- original_prompt=%s\n", truncateForRunMemory(rec.Prompt, 1400))
		}
	}
	if strings.TrimSpace(plan.PreviousSummary) != "" {
		b.WriteString("\nPrevious checkpoint summary:\n")
		b.WriteString(truncateForRunMemory(plan.PreviousSummary, 3000))
		b.WriteString("\n")
	}
	b.WriteString("\nCompaction metadata:\n")
	fmt.Fprintf(&b, "- reason=%s\n", plan.Reason)
	fmt.Fprintf(&b, "- tokens_before_estimate=%d\n", plan.TokensBefore)
	fmt.Fprintf(&b, "- first_kept_entry_id=%s\n", plan.FirstKeptEntryID)
	fmt.Fprintf(&b, "- raw_entry_ids=%s\n", strings.Join(plan.RawEntryIDs, ","))
	fmt.Fprintf(&b, "- raw_tool_result_entry_ids=%s\n", strings.Join(plan.RawToolResultEntryIDs, ","))
	b.WriteString("\nThe messages above are the conversation. These are the entries being compacted, by entry_id:\n")
	for _, entry := range plan.SummarizedEntries {
		fmt.Fprintf(&b, "- entry_id=%s role=%s seq=%d\n",
			entry.EntryID,
			firstNonEmpty(entry.Role, runMemoryMessageRole(entry.Message)),
			entry.Seq,
		)
	}
	return b.String()
}

func parseRunMemoryCheckpoint(text string) (runMemoryCheckpoint, error) {
	text = strings.TrimSpace(text)
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return runMemoryCheckpoint{}, fmt.Errorf("llm compaction response did not contain JSON object: %s", truncateForRunMemory(text, 500))
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(text[start:end+1]), &raw); err != nil {
		return runMemoryCheckpoint{}, fmt.Errorf("decode llm compaction checkpoint: %w", err)
	}
	checkpoint := runMemoryCheckpoint{
		CurrentObjective:       checkpointStringField(raw, "current_objective"),
		ActiveTask:             checkpointStringField(raw, "active_task"),
		UserHardConstraints:    checkpointStringListField(raw, "user_hard_constraints"),
		CompletedWork:          checkpointStringListField(raw, "completed_work"),
		KeyDecisions:           checkpointStringListField(raw, "key_decisions"),
		OpenObligations:        checkpointStringListField(raw, "open_obligations"),
		FailedAttempts:         checkpointStringListField(raw, "failed_attempts"),
		SourceEvidenceHandles:  checkpointStringListField(raw, "source_evidence_handles"),
		RawEntryHandles:        checkpointStringListField(raw, "raw_entry_handles"),
		RawToolResultHandles:   checkpointStringListField(raw, "raw_tool_result_handles"),
		FilesDocsResources:     checkpointStringListField(raw, "files_docs_resources"),
		BlockersUncertainties:  checkpointStringListField(raw, "blockers_uncertainties"),
		NextActions:            checkpointStringListField(raw, "next_actions"),
		RetrievalInstructions:  checkpointStringListField(raw, "retrieval_instructions"),
		ContinuationCheckpoint: checkpointStringField(raw, "continuation_checkpoint"),
	}
	if strings.TrimSpace(checkpoint.CurrentObjective) == "" &&
		strings.TrimSpace(checkpoint.ActiveTask) == "" &&
		strings.TrimSpace(checkpoint.ContinuationCheckpoint) == "" {
		return runMemoryCheckpoint{}, fmt.Errorf("llm compaction checkpoint is empty")
	}
	return checkpoint, nil
}

func checkpointStringField(raw map[string]any, key string) string {
	value, ok := raw[key]
	if !ok {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case []any:
		values := checkpointStringListField(raw, key)
		return strings.Join(values, "; ")
	default:
		encoded, _ := json.Marshal(typed)
		return strings.TrimSpace(string(encoded))
	}
}

func checkpointStringListField(raw map[string]any, key string) []string {
	value, ok := raw[key]
	if !ok {
		return nil
	}
	switch typed := value.(type) {
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil
		}
		return []string{strings.TrimSpace(typed)}
	case []string:
		return cleanCheckpointStrings(typed)
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			switch v := item.(type) {
			case string:
				out = append(out, v)
			default:
				encoded, _ := json.Marshal(v)
				out = append(out, string(encoded))
			}
		}
		return cleanCheckpointStrings(out)
	default:
		encoded, _ := json.Marshal(typed)
		return cleanCheckpointStrings([]string{string(encoded)})
	}
}

// runMemoryRetrievalVerb names the cell verb a run's desk can use to read a
// compacted run-memory entry back, or "" when its desk has none. Only the
// research module set exports choir.RunMemoryEntry; the typed
// get_run_memory_entry tool is on no live registry.
func runMemoryRetrievalVerb(rec *types.RunRecord) string {
	if rec != nil && deskmanifest.SpawnsResearch(agentProfileForRun(rec)) {
		return "choir.RunMemoryEntry"
	}
	return ""
}

func renderRunMemoryCheckpointSummary(checkpoint runMemoryCheckpoint, plan runMemoryCompactionPlan, retrieval string) string {
	var b strings.Builder
	b.WriteString("Run memory LLM checkpoint\n")
	b.WriteString("Reason: ")
	b.WriteString(plan.Reason)
	b.WriteString("\n\n")
	writeCheckpointScalar(&b, "Current objective", checkpoint.CurrentObjective)
	writeCheckpointScalar(&b, "Active task", checkpoint.ActiveTask)
	writeCheckpointList(&b, "User hard constraints", checkpoint.UserHardConstraints)
	writeCheckpointList(&b, "Completed work", checkpoint.CompletedWork)
	writeCheckpointList(&b, "Key decisions", checkpoint.KeyDecisions)
	writeCheckpointList(&b, "Open obligations", checkpoint.OpenObligations)
	writeCheckpointList(&b, "Failed attempts / do not repeat", checkpoint.FailedAttempts)
	writeCheckpointList(&b, "Source/evidence/artifact handles", checkpoint.SourceEvidenceHandles)
	writeCheckpointList(&b, "Raw entry handles", checkpoint.RawEntryHandles)
	writeCheckpointList(&b, "Raw tool-result handles", checkpoint.RawToolResultHandles)
	writeCheckpointList(&b, "Files/docs/resources", checkpoint.FilesDocsResources)
	writeCheckpointList(&b, "Blockers and uncertainties", checkpoint.BlockersUncertainties)
	writeCheckpointList(&b, "Next actions", checkpoint.NextActions)
	writeCheckpointList(&b, "Retrieval instructions", checkpoint.RetrievalInstructions)
	writeCheckpointScalar(&b, "Continuation checkpoint", checkpoint.ContinuationCheckpoint)
	if len(plan.RawEntryIDs) > 0 {
		b.WriteString("\nCompacted raw entry ids:\n")
		if retrieval != "" {
			fmt.Fprintf(&b, "(retrieve one with %s(entry_id))\n", retrieval)
		}
		for _, id := range plan.RawEntryIDs {
			fmt.Fprintf(&b, "- %s\n", id)
		}
	}
	return strings.TrimSpace(b.String())
}

func checkpointDetails(checkpoint runMemoryCheckpoint) map[string]any {
	return map[string]any{
		"current_objective":       checkpoint.CurrentObjective,
		"active_task":             checkpoint.ActiveTask,
		"user_hard_constraints":   checkpoint.UserHardConstraints,
		"completed_work":          checkpoint.CompletedWork,
		"key_decisions":           checkpoint.KeyDecisions,
		"open_obligations":        checkpoint.OpenObligations,
		"failed_attempts":         checkpoint.FailedAttempts,
		"source_evidence_handles": checkpoint.SourceEvidenceHandles,
		"raw_entry_handles":       checkpoint.RawEntryHandles,
		"raw_tool_result_handles": checkpoint.RawToolResultHandles,
		"files_docs_resources":    checkpoint.FilesDocsResources,
		"blockers_uncertainties":  checkpoint.BlockersUncertainties,
		"next_actions":            checkpoint.NextActions,
		"retrieval_instructions":  checkpoint.RetrievalInstructions,
		"continuation_checkpoint": checkpoint.ContinuationCheckpoint,
	}
}

func deterministicEmergencyRunMemoryCompaction(plan runMemoryCompactionPlan, cause error) runMemoryLLMCompaction {
	details := map[string]any{
		"fallback":                    "deterministic_emergency",
		"fallback_is_readiness_proof": false,
		"fallback_error":              "",
		"raw_entry_handles":           plan.RawEntryIDs,
		"raw_tool_result_handles":     plan.RawToolResultEntryIDs,
	}
	if cause != nil {
		details["fallback_error"] = cause.Error()
	}
	return runMemoryLLMCompaction{
		Summary:  plan.Summary + "\n\nEmergency fallback: LLM compaction failed. This deterministic checkpoint preserves raw entry handles for recovery but is not provider-readiness evidence.",
		Details:  details,
		Status:   "emergency_fallback",
		Provider: "",
		Model:    "",
	}
}

func writeCheckpointScalar(b *strings.Builder, label, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	fmt.Fprintf(b, "%s: %s\n\n", label, value)
}

func writeCheckpointList(b *strings.Builder, label string, values []string) {
	cleaned := cleanCheckpointStrings(values)
	if len(cleaned) == 0 {
		return
	}
	b.WriteString(label)
	b.WriteString(":\n")
	for _, value := range cleaned {
		fmt.Fprintf(b, "- %s\n", value)
	}
	b.WriteString("\n")
}

func cleanCheckpointStrings(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

func buildRunMemoryContext(entries []types.RunMemoryEntry) []json.RawMessage {
	latestCompactionIdx := -1
	for i := range entries {
		if entries[i].Kind == types.RunMemoryEntryCompaction {
			latestCompactionIdx = i
		}
	}
	if latestCompactionIdx == -1 {
		messages := make([]json.RawMessage, 0, len(entries))
		for _, entry := range entries {
			if entry.Kind == types.RunMemoryEntryMessage && len(entry.Message) > 0 {
				messages = append(messages, cloneRawMessage(entry.Message))
			}
		}
		return messages
	}

	latest := entries[latestCompactionIdx]
	messages := []json.RawMessage{compactionSummaryMessage(latest.Summary, latest.TokensBefore)}
	if latest.FirstKeptEntryID != "" {
		keep := false
		for i := 0; i < latestCompactionIdx; i++ {
			if entries[i].EntryID == latest.FirstKeptEntryID {
				keep = true
			}
			if keep && entries[i].Kind == types.RunMemoryEntryMessage && len(entries[i].Message) > 0 {
				messages = append(messages, cloneRawMessage(entries[i].Message))
			}
		}
	}
	for i := latestCompactionIdx + 1; i < len(entries); i++ {
		if entries[i].Kind == types.RunMemoryEntryMessage && len(entries[i].Message) > 0 {
			messages = append(messages, cloneRawMessage(entries[i].Message))
		}
	}
	return messages
}

func runMemoryMessages(entries []types.RunMemoryEntry) []json.RawMessage {
	messages := make([]json.RawMessage, 0, len(entries))
	for _, entry := range entries {
		if entry.Kind == types.RunMemoryEntryMessage && len(entry.Message) > 0 {
			messages = append(messages, cloneRawMessage(entry.Message))
		}
	}
	return messages
}

// conversationMessageCount counts the stored messages that are conversation,
// leaving out run-context turns (run_context.go).
func conversationMessageCount(entries []types.RunMemoryEntry) int {
	n := 0
	for _, entry := range entries {
		if entry.Kind == types.RunMemoryEntryMessage && len(entry.Message) > 0 && !isRunContextMessage(entry.Message) {
			n++
		}
	}
	return n
}

func runMemoryMessageIndexes(entries []types.RunMemoryEntry) []int {
	indexes := make([]int, 0, len(entries))
	for i, entry := range entries {
		if entry.Kind == types.RunMemoryEntryMessage && len(entry.Message) > 0 {
			indexes = append(indexes, i)
		}
	}
	return indexes
}

func adjustRunMemoryCut(entries []types.RunMemoryEntry, firstKeptIdx, boundaryStart int) int {
	if firstKeptIdx >= len(entries) {
		return firstKeptIdx
	}
	if entries[firstKeptIdx].Kind != types.RunMemoryEntryMessage {
		for i := firstKeptIdx + 1; i < len(entries); i++ {
			if entries[i].Kind == types.RunMemoryEntryMessage {
				return i
			}
		}
		return len(entries)
	}
	if !isToolResultOnlyMessage(entries[firstKeptIdx].Message) {
		return firstKeptIdx
	}
	for i := firstKeptIdx - 1; i >= boundaryStart; i-- {
		if entries[i].Kind != types.RunMemoryEntryMessage {
			continue
		}
		if assistantMessageHasToolUse(entries[i].Message) {
			return i
		}
		return i
	}
	return firstKeptIdx
}

func summarizeRunMemoryMessages(previousSummary string, entries []types.RunMemoryEntry, reason string) string {
	var b strings.Builder
	b.WriteString("Run memory checkpoint\n")
	b.WriteString("Reason: ")
	b.WriteString(reason)
	b.WriteString("\n\n")
	b.WriteString("Operational invariant: continue the same run from this checkpoint, preserving user intent, tool results, open obligations, and safety constraints.\n\n")
	if strings.TrimSpace(previousSummary) != "" {
		b.WriteString("Previous checkpoint:\n")
		b.WriteString(truncateForRunMemory(previousSummary, 2000))
		b.WriteString("\n\n")
	}
	b.WriteString("Compacted conversation:\n")
	for _, entry := range entries {
		b.WriteString("- ")
		if strings.TrimSpace(entry.EntryID) != "" {
			b.WriteString("entry_id=")
			b.WriteString(entry.EntryID)
			b.WriteString(" ")
		}
		b.WriteString(entry.Role)
		if entry.Role == "" {
			b.WriteString(runMemoryMessageRole(entry.Message))
		}
		b.WriteString(": ")
		b.WriteString(describeRunMemoryMessage(entry.Message))
		b.WriteString("\n")
	}
	return b.String()
}

func runMemoryRawEntryIDs(entries []types.RunMemoryEntry) ([]string, []string) {
	all := make([]string, 0, len(entries))
	toolResults := []string{}
	for _, entry := range entries {
		if strings.TrimSpace(entry.EntryID) == "" {
			continue
		}
		all = append(all, entry.EntryID)
		if isToolResultOnlyMessage(entry.Message) {
			toolResults = append(toolResults, entry.EntryID)
		}
	}
	return all, toolResults
}

func summarizeRunEventLedgerCheckpoint(reason, sourceText string) string {
	var b strings.Builder
	b.WriteString("Run memory checkpoint\n")
	b.WriteString("Reason: ")
	b.WriteString(reason)
	b.WriteString("\n\n")
	b.WriteString("Operational invariant: continue the same run from this checkpoint, preserving user intent, evidence-bearing events, open obligations, and safety constraints.\n\n")
	b.WriteString("Source: durable run record and event ledger. The provider-message log had no compactable messages for this control-plane run, so this checkpoint preserves the durable evidence the continuation will actually depend on.\n\n")
	b.WriteString("Run event ledger:\n")
	b.WriteString(sourceText)
	return b.String()
}

func serializeRunEventLedgerForCheckpoint(rec *types.RunRecord, eventsForRun []types.EventRecord) (string, int, int) {
	if rec == nil {
		return "", 0, 0
	}
	var b strings.Builder
	b.WriteString("Run record:\n")
	fmt.Fprintf(&b, "- loop_id=%s state=%s agent_id=%s agent_profile=%s agent_role=%s channel_id=%s trajectory_id=%s\n",
		rec.RunID,
		rec.State,
		rec.AgentID,
		rec.AgentProfile,
		rec.AgentRole,
		rec.ChannelID,
		metadataStringValue(rec.Metadata, runMetadataTrajectoryID),
	)
	if strings.TrimSpace(rec.Prompt) != "" {
		fmt.Fprintf(&b, "- prompt=%s\n", truncateForRunMemory(rec.Prompt, 700))
	}
	if strings.TrimSpace(rec.Result) != "" {
		fmt.Fprintf(&b, "- result=%s\n", truncateForRunMemory(rec.Result, 900))
	}
	if strings.TrimSpace(rec.Error) != "" {
		fmt.Fprintf(&b, "- error=%s\n", truncateForRunMemory(rec.Error, 700))
	}
	if len(rec.Metadata) > 0 {
		if metadataJSON, err := json.Marshal(rec.Metadata); err == nil {
			fmt.Fprintf(&b, "- metadata=%s\n", truncateForRunMemory(string(metadataJSON), 900))
		}
	}

	interesting := make([]types.EventRecord, 0, len(eventsForRun))
	omittedDeltaEvents := 0
	for _, ev := range eventsForRun {
		if ev.Kind == types.EventRunDelta {
			omittedDeltaEvents++
			continue
		}
		interesting = append(interesting, ev)
	}
	const maxEvents = 40
	omittedInteresting := 0
	if len(interesting) > maxEvents {
		omittedInteresting = len(interesting) - maxEvents
		interesting = interesting[omittedInteresting:]
	}

	b.WriteString("\nEvents:\n")
	if len(eventsForRun) == 0 {
		b.WriteString("- no persisted events found for this run\n")
	}
	if omittedInteresting > 0 {
		fmt.Fprintf(&b, "- omitted_earlier_events=%d\n", omittedInteresting)
	}
	if omittedDeltaEvents > 0 {
		fmt.Fprintf(&b, "- omitted_stream_delta_events=%d\n", omittedDeltaEvents)
	}
	for _, ev := range interesting {
		payload := truncateForRunMemory(string(ev.Payload), 450)
		fmt.Fprintf(&b, "- seq=%d stream_seq=%d kind=%s phase=%s agent_id=%s channel_id=%s payload=%s\n",
			ev.Seq,
			ev.StreamSeq,
			ev.Kind,
			ev.Phase,
			ev.AgentID,
			ev.ChannelID,
			payload,
		)
	}
	return b.String(), len(interesting), omittedDeltaEvents
}

func compactionSummaryMessage(summary string, tokensBefore int) json.RawMessage {
	if strings.TrimSpace(summary) == "" {
		summary = "Run memory checkpoint with no additional summary."
	}
	text := fmt.Sprintf("Context checkpoint summary. Compacted prior provider context estimated at %d tokens.\n\n%s", tokensBefore, summary)
	msg, _ := json.Marshal(map[string]any{
		"role": "user",
		"content": []any{
			map[string]string{"type": "text", "text": text},
		},
	})
	return msg
}

func runMemoryMessageRole(msg json.RawMessage) string {
	var parsed struct {
		Role string `json:"role"`
	}
	if err := json.Unmarshal(msg, &parsed); err != nil {
		return ""
	}
	return parsed.Role
}

func isToolResultOnlyMessage(msg json.RawMessage) bool {
	var parsed struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	}
	if err := json.Unmarshal(msg, &parsed); err != nil {
		return false
	}
	if parsed.Role != "user" {
		return false
	}
	items, ok := parsed.Content.([]any)
	if !ok || len(items) == 0 {
		return false
	}
	for _, item := range items {
		block, ok := item.(map[string]any)
		if !ok {
			return false
		}
		blockType, _ := block["type"].(string)
		if blockType != "tool_result" {
			return false
		}
	}
	return true
}

func assistantMessageHasToolUse(msg json.RawMessage) bool {
	var parsed struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	}
	if err := json.Unmarshal(msg, &parsed); err != nil {
		return false
	}
	if parsed.Role != "assistant" {
		return false
	}
	items, ok := parsed.Content.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		block, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if blockType, _ := block["type"].(string); blockType == "tool_use" {
			return true
		}
	}
	return false
}

func describeRunMemoryMessage(msg json.RawMessage) string {
	var parsed struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	}
	if err := json.Unmarshal(msg, &parsed); err != nil {
		return truncateForRunMemory(string(msg), 500)
	}
	switch content := parsed.Content.(type) {
	case string:
		return truncateForRunMemory(content, 500)
	case []any:
		parts := make([]string, 0, len(content))
		for _, item := range content {
			block, ok := item.(map[string]any)
			if !ok {
				continue
			}
			blockType, _ := block["type"].(string)
			switch blockType {
			case "text":
				if text, _ := block["text"].(string); text != "" {
					parts = append(parts, "text="+truncateForRunMemory(text, 350))
				}
			case "tool_use":
				name, _ := block["name"].(string)
				id, _ := block["id"].(string)
				parts = append(parts, fmt.Sprintf("tool_use name=%s id=%s", name, id))
			case "tool_result":
				id, _ := block["tool_use_id"].(string)
				contentText, _ := block["content"].(string)
				parts = append(parts, fmt.Sprintf("tool_result id=%s content=%s", id, truncateForRunMemory(contentText, 250)))
			default:
				if blockType != "" {
					parts = append(parts, blockType)
				}
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "; ")
		}
	}
	return truncateForRunMemory(string(msg), 500)
}

func describeRunMemoryMessageForLLM(msg json.RawMessage) string {
	var parsed struct {
		Content any `json:"content"`
	}
	if err := json.Unmarshal(msg, &parsed); err != nil {
		return truncateForRunMemory(string(msg), 4000)
	}
	switch content := parsed.Content.(type) {
	case string:
		return truncateForRunMemory(content, 4000)
	case []any:
		parts := make([]string, 0, len(content))
		for _, item := range content {
			block, ok := item.(map[string]any)
			if !ok {
				continue
			}
			blockType, _ := block["type"].(string)
			switch blockType {
			case "text":
				if text, _ := block["text"].(string); text != "" {
					parts = append(parts, "text="+truncateForRunMemory(text, 2500))
				}
			case "tool_use":
				name, _ := block["name"].(string)
				id, _ := block["id"].(string)
				args, _ := json.Marshal(block["input"])
				parts = append(parts, fmt.Sprintf("tool_use name=%s id=%s input=%s", name, id, truncateForRunMemory(string(args), 1000)))
			case "tool_result":
				id, _ := block["tool_use_id"].(string)
				contentText, _ := block["content"].(string)
				parts = append(parts, fmt.Sprintf("tool_result id=%s content=%s", id, truncateForRunMemory(contentText, 1500)))
			default:
				if blockType != "" {
					parts = append(parts, blockType)
				}
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "; ")
		}
	}
	return truncateForRunMemory(string(msg), 4000)
}

func estimateRawMessagesTokens(messages []json.RawMessage) int {
	total := 0
	for _, msg := range messages {
		total += estimateRawMessageTokens(msg)
	}
	return total
}

// imageBlockTokens is what one image block weighs in a model request. The
// block is a short ref in the transcript, but the gateway inlines the image
// per request, so compaction must see the real weight (desk shots design
// 3.5, FM11).
const imageBlockTokens = 1500

func estimateRawMessageTokens(msg json.RawMessage) int {
	if len(msg) == 0 {
		return 0
	}
	return len(msg)/4 + 1 + imageBlockTokens*len(imageBlockPattern.FindAllIndex(msg, -1))
}

func estimateTextTokens(text string) int {
	if text == "" {
		return 0
	}
	return len(text)/4 + 1
}

func cloneRawMessage(msg json.RawMessage) json.RawMessage {
	if len(msg) == 0 {
		return nil
	}
	cloned := make(json.RawMessage, len(msg))
	copy(cloned, msg)
	return cloned
}

func truncateForRunMemory(s string, limit int) string {
	s = strings.TrimSpace(s)
	if limit <= 0 || len(s) <= limit {
		return s
	}
	if limit <= 3 {
		return s[:limit]
	}
	return strings.TrimSpace(s[:limit-3]) + "..."
}

func isContextOverflowError(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	if strings.Contains(text, "context deadline exceeded") ||
		strings.Contains(text, "context canceled") ||
		strings.Contains(text, "context cancelled") {
		return false
	}
	if strings.Contains(text, "context") {
		for _, marker := range []string{
			"overflow",
			"too long",
			"too many tokens",
			"exceed",
			"length",
			"window",
		} {
			if strings.Contains(text, marker) {
				return true
			}
		}
	}
	for _, marker := range []string{
		"prompt is too long",
		"maximum context",
		"request_too_large",
		"input is too long",
		"too many input tokens",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func isRunMemoryBlockedError(err error) bool {
	return errors.Is(err, ErrContextOverflowRecoveryFailed) ||
		errors.Is(err, ErrRunMemoryCompactionFailed) ||
		isContextOverflowError(err)
}
