package agentcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/yusefmosiah/go-choir/internal/jevbudget"
	"github.com/yusefmosiah/go-choir/internal/jevrecord"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// CandidateJudge asks the decision model (Jev) typed questions about one
// state and returns its full answer distribution. Support judgement and
// intake labels are its callers since C1e B1 deleted the frozen-candidate
// judgment (management's Verify judges candidates now).
type CandidateJudge interface {
	Judge(ctx context.Context, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error)
}

// SetCandidateJudge binds the decision model.
func (rt *Runtime) SetCandidateJudge(judge CandidateJudge) {
	rt.candidateJudge = judge
}

// candidateJudgmentModel names the model the gateway pins for judgments.
const candidateJudgmentModel = "~typesafe/jev-latest"

// Support judgement off every desk's turn
// (docs/archive/reports/support-judgement-to-jev-design-2026-10-14.md). A Texture
// revision commit lists its new citation pairs by their check memos
// (store.planSupportPairs) and, once the commit has returned, hands the
// revision's pairs to JudgeRevisionSupport. A background job, bounded by
// one runtime-wide slot (one revision judged at a time), judges every pair that is
// listed and not yet judged: Jev reads the committed sentence (from the
// check memo) and the captured block (re-read and checked against the
// Ref's hash), never text a desk supplied. The verdicts are recorded as a
// system act (CommitInboxRecords with Judge system:support): a pass writes
// its memo only; a failure is one record per document to texture:<doc>,
// which wakes the Texture to correct it with Write.
//
// Restarts: the job holds no durable obligation. A crash kills it, nothing
// resumes it at boot, and its pairs stay pending (a check memo without a
// verdict). A later live Texture commit that still cites a pending pair
// judges it, as new work; there is no boot sweep.

// Budgets. Vars so a test can shorten them.
var (
	supportJudgeCallTimeout = 90 * time.Second
)

// supportJudging is the runtime's support-judgement state: the revisions
// waiting to be judged (a group commit: the first is asked at once, and the
// ones that arrive during a call go out together in the next, one call over
// every pair they cite), the jobs running (for tests and shutdown), and the
// legacy support_pairs records already handed to Jev.
type supportJudging struct {
	mu      sync.Mutex
	queue   []supportJob
	running bool
	jobs    sync.WaitGroup
	legacy  sync.Map
}

// supportJob is one committed revision's pairs, waiting to be judged.
type supportJob struct {
	owner, computer, runID, revisionID string
	keys                               []string
}

// supportJudgeQuestion is the one typed question asked of each pair.
var supportJudgeQuestion = map[string]any{
	"type": "choice",
	"criteria": map[string]string{
		"yes": "The cited passage states, or directly entails, what the sentence relies on it for.",
		"no":  "The cited passage does not say it, says something weaker, narrower or different, or contradicts it.",
	},
	"choices": []string{"yes", "no"},
}

// JudgeRevisionSupport hands a committed revision's citation pairs to Jev
// and returns at once: the judgement runs off the commit's path and never
// blocks it. runID is the run that committed the revision, which carries
// the Jev call's cost; revisionID names the commit. Pairs that are not
// listed (no check memo), already judged, or in flight are skipped.
func (rt *Runtime) JudgeRevisionSupport(ownerID, computerID, runID, revisionID string, pairs []types.CitationPair) {
	if rt == nil || rt.store == nil || len(pairs) == 0 {
		return
	}
	seen := map[string]bool{}
	var keys []string
	for _, p := range pairs {
		if key := strings.TrimSpace(p.Key); key != "" && !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	rt.support.jobs.Add(1)
	rt.support.mu.Lock()
	rt.support.queue = append(rt.support.queue, supportJob{owner: ownerID, computer: computerID, runID: strings.TrimSpace(runID), revisionID: strings.TrimSpace(revisionID), keys: keys})
	start := !rt.support.running
	rt.support.running = true
	rt.support.mu.Unlock()
	if start {
		go rt.drainSupportJobs()
	}
}

// WaitSupportJudgements waits for the support judgements started so far.
func (rt *Runtime) WaitSupportJudgements() {
	if rt != nil {
		rt.support.jobs.Wait()
	}
}

// drainSupportJobs judges the queued revisions, every revision waiting in one
// call, until the queue is empty.
func (rt *Runtime) drainSupportJobs() {
	for {
		rt.support.mu.Lock()
		jobs := rt.support.queue
		rt.support.queue = nil
		if len(jobs) == 0 {
			rt.support.running = false
			rt.support.mu.Unlock()
			return
		}
		rt.support.mu.Unlock()
		func() {
			defer func() {
				for range jobs {
					rt.support.jobs.Done()
				}
			}()
			rt.judgeSupportJobs(jobs)
		}()
	}
}

// judgeSupportJobs judges the pairs of every job in one call per owner and
// computer (a call never reads two owners' captures), then records each
// revision's verdicts under its own command.
func (rt *Runtime) judgeSupportJobs(jobs []supportJob) {
	type scope struct{ owner, computer string }
	var order []scope
	groups := map[scope][]supportJob{}
	for _, j := range jobs {
		k := scope{j.owner, j.computer}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], j)
	}
	for _, k := range order {
		group := groups[k]
		// A pair cited by two revisions is asked once, for the first.
		seen := map[string]bool{}
		var claimed [][]string
		for _, j := range group {
			var keys []string
			for _, key := range j.keys {
				if !seen[key] {
					seen[key] = true
					keys = append(keys, key)
				}
			}
			claimed = append(claimed, keys)
		}
		// Each call has its own deadline (supportJudgeCallTimeout); the pass has
		// none, so a split into many calls never drops the tail. A stop cancels it.
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			select {
			case <-rt.backgroundStop():
				cancel()
			case <-ctx.Done():
			}
		}()
		if err := rt.judgePendingSupportJobs(ctx, k.owner, k.computer, group, claimed); err != nil {
			log.Printf("support judge: %d revisions: %v; their pairs stay pending for the next commit that cites them", len(group), err)
		}
		cancel()
	}
}

// judgePendingSupportJobs judges the listed, unjudged pairs of the jobs in one
// call (the cost rides on the first job's run) and records each job's
// verdicts under its own revision.
func (rt *Runtime) judgePendingSupportJobs(ctx context.Context, ownerID, computerID string, jobs []supportJob, keys [][]string) error {
	ctx = withKindReader(ctx, "choir.support_verdict")
	var pending []types.SupportVerdict
	for _, jobKeys := range keys {
		for _, key := range jobKeys {
			if _, judged, err := rt.store.SupportVerdict(ctx, ownerID, computerID, key); err != nil {
				return err
			} else if judged {
				continue
			}
			check, listed, err := rt.store.CitationCheck(ctx, ownerID, computerID, key)
			if err != nil {
				return err
			}
			if !listed {
				continue
			}
			pair := check.Pair
			pending = append(pending, types.SupportVerdict{Key: key, Pair: &pair})
		}
	}
	if len(pending) == 0 {
		return nil
	}
	if rt.candidateJudge == nil {
		return fmt.Errorf("no decision model (Jev) is bound on this computer")
	}
	runID := ""
	for _, j := range jobs {
		if j.runID != "" {
			runID = j.runID
			break
		}
	}
	judged, err := rt.askJevForSupport(ctx, ownerID, runID, pending)
	if err != nil {
		return err
	}
	var firstErr error
	for n, job := range jobs {
		mine := map[string]bool{}
		for _, key := range keys[n] {
			mine[key] = true
		}
		var verdicts []types.SupportVerdict
		for _, v := range judged {
			if mine[v.Key] {
				verdicts = append(verdicts, v)
			}
		}
		if err := rt.recordSupportVerdicts(ctx, ownerID, computerID, job.revisionID, verdicts); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// recordSupportVerdicts commits one revision's verdicts.
func (rt *Runtime) recordSupportVerdicts(ctx context.Context, ownerID, computerID, revisionID string, judged []types.SupportVerdict) error {
	if len(judged) == 0 {
		return nil
	}
	judgedKeys := make([]string, 0, len(judged))
	for _, v := range judged {
		judgedKeys = append(judgedKeys, v.Key)
	}
	sort.Strings(judgedKeys)
	sum := sha256.Sum256([]byte(strings.Join(judgedKeys, "\n")))
	req := types.CommitInboxRecordsRequest{
		OwnerID: ownerID, ComputerID: computerID,
		CommandID: "support-judge:" + revisionID + ":" + hex.EncodeToString(sum[:8]),
		Judge:     types.SupportSystemAgentID, Verdicts: judged,
	}
	var err error
	if req.CommandDigest, err = store.ComputeCommitInboxRecordsDigest(req); err != nil {
		return err
	}
	// Acts for the custodian: the verdict is Texture's kind and the judge job
	// writes it for Texture. An exception to revisit in MA3.6.
	committed, err := rt.store.CommitInboxRecords(withKindCustodian(ctx, "choir.support_verdict"), req)
	if err != nil {
		return fmt.Errorf("record verdicts: %w", err)
	}
	// Verdicts reach the published overlay of the stories they judge, off
	// this path (Cut 2 2b).
	if len(committed.Verdicts) > 0 {
		rt.publishStoryVerdicts(ownerID, computerID, committed.Verdicts)
	}
	return nil
}

// askJevForSupport asks Jev about the pending pairs in one call and returns
// those it judged. A pair whose cited block cannot be read, or no longer
// hashes to its Ref, is not asked about; a pair Jev gives no answer for is
// not returned. Both stay pending.
func (rt *Runtime) askJevForSupport(ctx context.Context, owner, runID string, pending []types.SupportVerdict) ([]types.SupportVerdict, error) {
	captures := rt.TextureCaptures()
	if captures == nil {
		return nil, fmt.Errorf("the capture store is not configured, so Jev cannot read the cited blocks")
	}
	byDoc := map[string]texturewrite.Capture{}
	unreadable := map[string]error{}
	pairs := map[string]any{}
	questions := map[string]json.RawMessage{}
	names := map[string][]int{}
	groupName := map[string]string{}
	// readPassage reads one cited block through the capture store, checked
	// against the Ref's hash. ok is false when it cannot be read or changed.
	readPassage := func(ref types.Ref) (passage, source string, ok bool) {
		lookup := texturewrite.PodcastLookupKey(ref.Doc, ref.URI)
		capture, have := byDoc[lookup]
		if !have {
			if err, bad := unreadable[lookup]; bad {
				log.Printf("support judge: read the cited capture %s: %v", lookup, err)
				return "", "", false
			}
			var err error
			if capture, err = captures.CaptureBlocks(ctx, owner, lookup); err != nil {
				unreadable[lookup] = err
				log.Printf("support judge: read the cited capture %s: %v", lookup, err)
				return "", "", false
			}
			byDoc[lookup] = capture
		}
		for _, b := range capture.Blocks {
			if b.ID == ref.CID {
				passage = b.Text
				break
			}
		}
		if passage == "" || texturewrite.TextHash(passage) != ref.Hash {
			log.Printf("support judge: the cited block %s of %s is gone or changed since it was cited", ref.CID, lookup)
			return "", "", false
		}
		return passage, firstNonEmpty(capture.Title, capture.URL), true
	}
	for i := range pending {
		pair := pending[i].Pair
		if len(pair.Group) > 1 {
			// Side-by-side cites are one question: the sentence and every
			// quote's passage as evidence (fix A of
			// docs/problems/unsupported-cites-duplicates-and-churn-2026-11-10.md).
			gid := texturewrite.GroupHash(pair.Text, pair.Group)
			if name, asked := groupName[gid]; asked {
				if name != "" {
					names[name] = append(names[name], i)
				}
				continue
			}
			groupName[gid] = ""
			budget := supportGroupEvidenceRunes / len(pair.Group)
			sources := make([]map[string]string, 0, len(pair.Group))
			complete := true
			for _, ref := range pair.Group {
				passage, source, ok := readPassage(ref)
				if !ok {
					complete = false
					break
				}
				sources = append(sources, map[string]string{"source": source, "quote": ref.Quote, "cited_passage": boundPassage(passage, ref.Quote, budget)})
			}
			if !complete {
				log.Printf("support judge: pair %s stays pending: a cite of its group cannot be read, so the group cannot be judged together", pair.Key)
				continue
			}
			name := fmt.Sprintf("p%d", len(names)+1)
			groupName[gid] = name
			names[name] = []int{i}
			entry := map[string]any{"sentence": pair.Text, "cited_passages": sources}
			if pair.Context != "" {
				entry["paragraph"] = pair.Context
			}
			pairs[name] = entry
			question := map[string]any{"instructions": fmt.Sprintf("Group %s: taken together, do the cited_passages in state.pairs.%s support what state.pairs.%s.sentence says where it cites them? The sentence cites all of these sources side by side, so it is supported if the passages between them state or directly entail it; a passage that is irrelevant does not count against it, and no single passage has to carry every part. Judge support, not truth.", name, name, name)}
			for k, v := range supportJudgeQuestion {
				question[k] = v
			}
			raw, err := json.Marshal(question)
			if err != nil {
				return nil, err
			}
			questions[name] = raw
			continue
		}
		lookup := texturewrite.PodcastLookupKey(pair.Cited.Doc, pair.Cited.URI)
		if err, bad := unreadable[lookup]; bad {
			log.Printf("support judge: pair %s stays pending: read the cited capture %s: %v", pair.Key, lookup, err)
			continue
		}
		capture, ok := byDoc[lookup]
		if !ok {
			var err error
			if capture, err = captures.CaptureBlocks(ctx, owner, lookup); err != nil {
				unreadable[lookup] = err
				log.Printf("support judge: pair %s stays pending: read the cited capture %s: %v", pair.Key, lookup, err)
				continue
			}
			byDoc[lookup] = capture
		}
		passage := ""
		for _, b := range capture.Blocks {
			if b.ID == pair.Cited.CID {
				passage = b.Text
				break
			}
		}
		if passage == "" || texturewrite.TextHash(passage) != pair.Cited.Hash {
			log.Printf("support judge: pair %s stays pending: the cited block %s of %s is gone or changed since it was cited", pair.Key, pair.Cited.CID, lookup)
			continue
		}
		name := fmt.Sprintf("p%d", len(names)+1)
		names[name] = []int{i}
		entry := map[string]string{"sentence": pair.Text, "quote": pair.Cited.Quote, "cited_passage": passage, "source": firstNonEmpty(capture.Title, capture.URL)}
		if pair.Context != "" {
			entry["paragraph"] = pair.Context
		}
		pairs[name] = entry
		question := map[string]any{"instructions": fmt.Sprintf("Pair %s: does state.pairs.%s.cited_passage support what state.pairs.%s.sentence says where it cites that source? Judge support, not truth.", name, name, name)}
		for k, v := range supportJudgeQuestion {
			question[k] = v
		}
		raw, err := json.Marshal(question)
		if err != nil {
			return nil, err
		}
		questions[name] = raw
	}
	if len(questions) == 0 {
		return nil, nil
	}
	// One call for every pair of the pass, or, when the pairs are over the
	// token budget, the fewest calls that carry them.
	ordered := make([]string, 0, len(names))
	for name := range names {
		ordered = append(ordered, name)
	}
	sort.Slice(ordered, func(a, b int) bool { return names[ordered[a]][0] < names[ordered[b]][0] })
	sizes := make(map[string]int, len(ordered))
	for _, name := range ordered {
		pj, _ := json.Marshal(pairs[name])
		sizes[name] = jevbudget.Tokens(pj) + jevbudget.Tokens(questions[name]) + jevbudget.Tokens([]byte(name)) + 4
	}
	var judged []types.SupportVerdict
	var firstErr error
	// One call carries every pair; the batches are only the split the vendor's
	// per-question limit forces (splitSupportBatches), logged with the limit.
	batches := splitSupportBatches(ordered, sizes)
	if len(batches) > 1 {
		log.Printf("jev split: site=support_judge items=%d calls=%d forced_by=%v", len(ordered), len(batches), map[string]int{jevbudget.LimitQuestion: len(batches) - 1})
	}
	for _, batch := range batches {
		got, err := rt.askJevForSupportBatch(ctx, owner, runID, pending, names, batch, pairs, questions)
		if err != nil {
			// A failed call leaves its own pairs pending; the batches before
			// and after it still settle.
			log.Printf("support judge: a call of %d pairs failed; those pairs stay pending: %v", len(batch), err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		judged = append(judged, got...)
	}
	if len(judged) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return judged, nil
}

// supportEnvelopeTokens is the task text and the envelope of a support call.
const supportEnvelopeTokens = 400

// splitSupportBatches packs names, in order, into batches whose pairs and
// questions, sizes in estimated tokens, stay inside the vendor's per-question
// budget (the state of a support call is its pairs, so that limit binds; the
// request total is larger). It replaced a 30,000-byte guard that came from
// OpenRouter's long-context line. A lone over-size pair
// is its own batch.
func splitSupportBatches(ordered []string, sizes map[string]int) [][]string {
	var batches [][]string
	var cur []string
	total := supportEnvelopeTokens
	for _, name := range ordered {
		if len(cur) > 0 && total+sizes[name] > jevbudget.QuestionBudgetTokens {
			batches = append(batches, cur)
			cur, total = nil, supportEnvelopeTokens
		}
		cur = append(cur, name)
		total += sizes[name]
	}
	if len(cur) > 0 {
		batches = append(batches, cur)
	}
	return batches
}

func (rt *Runtime) askJevForSupportBatch(ctx context.Context, owner, runID string, pending []types.SupportVerdict, names map[string][]int, batch []string, allPairs map[string]any, allQuestions map[string]json.RawMessage) ([]types.SupportVerdict, error) {
	pairs := make(map[string]any, len(batch))
	questions := make(map[string]json.RawMessage, len(batch))
	for _, name := range batch {
		pairs[name] = allPairs[name]
		questions[name] = allQuestions[name]
	}
	state, err := json.Marshal(map[string]any{
		"task":  "Each pair is a sentence from a news story and the source passage it cites (quote is the cited words). Judge whether the passage supports the sentence as cited. A pair's paragraph, when given, is the sentence's surroundings, there only to resolve names and references: judge only the sentence, not the rest of the paragraph, which cites other sources.",
		"pairs": pairs,
	})
	if err != nil {
		return nil, err
	}
	decision := ""
	if len(batch) > 0 {
		decision = pending[names[batch[0]][0]].Key
	}
	raw, err := rt.judgeCall(ctx, jevrecord.Meta{Site: "support_judge", DecisionID: decision, RunID: runID}, supportJudgeCallTimeout, state, questions)
	if err != nil {
		return nil, fmt.Errorf("Jev: %w", err)
	}
	var distribution jevDistribution
	if err := json.Unmarshal(raw, &distribution); err != nil {
		return nil, fmt.Errorf("Jev: decode its answer: %w", err)
	}
	model := firstNonEmpty(distribution.Model, candidateJudgmentModel)
	rt.recordJevCost(ctx, owner, runID, model, distribution.Provider, distribution.Usage, len(questions))
	judge := "jev:" + model
	var judged []types.SupportVerdict
	for _, name := range batch {
		answer, ok := distribution.Answers[name]
		if !ok || (answer.Choice != "yes" && answer.Choice != "no") {
			log.Printf("support judge: pair %s stays pending: Jev gave no answer for it", pending[names[name][0]].Key)
			continue
		}
		yes, known := answer.Probabilities["yes"]
		if !known {
			yes = 0
			if answer.Choice == "yes" {
				yes = 1
			}
		}
		// One answer, every member of its group: a group's cites share the
		// verdict, and GroupSize on the record says it was a group's.
		for _, idx := range names[name] {
			v := pending[idx]
			v.Judge, v.PSupportedBP = judge, int64(math.Round(yes*10000))
			grouped := len(v.Pair.Group) > 1
			if grouped {
				v.GroupSize = len(v.Pair.Group)
			}
			if answer.Choice == "yes" && yes >= 0.5 {
				v.Verdict = types.SupportSupported
			} else {
				v.Verdict = types.SupportUnsupported
				if grouped {
					v.Why = fmt.Sprintf("Jev judged the %d cited passages together do not support the sentence (p(supported)=%.2f)", len(v.Pair.Group), yes)
				} else {
					v.Why = fmt.Sprintf("Jev judged the cited passage does not support the sentence (p(supported)=%.2f)", yes)
				}
			}
			judged = append(judged, v)
		}
	}
	return judged, nil
}

// supportGroupEvidenceRunes bounds the passages one grouped question carries,
// shared between its cites. A lone cite's passage is not bounded here.
const supportGroupEvidenceRunes = 12000

// boundPassage keeps a passage within limit runes, as a window around the
// quote when it is found, so the cited words stay in the evidence.
func boundPassage(passage, quote string, limit int) string {
	runes := []rune(passage)
	if limit <= 0 || len(runes) <= limit {
		return passage
	}
	start := 0
	if at := strings.Index(passage, quote); quote != "" && at >= 0 {
		center := len([]rune(passage[:at])) + len([]rune(quote))/2
		start = max(0, center-limit/2)
	}
	end := min(len(runes), start+limit)
	start = max(0, end-limit)
	return string(runes[start:end])
}

// jevDistribution is the judge's answer as the transport returns it: the
// model that served it, each question's choice with the full probability
// distribution, and the usage. The support judge and choir.System1 read it.
type jevDistribution struct {
	ID    string `json:"id"`
	Model string `json:"model"`
	// Provider is the upstream provider the response says answered, when
	// it says (model provenance, review r1 N5).
	Provider string `json:"provider,omitempty"`
	Answers  map[string]struct {
		Choice        string             `json:"choice"`
		Probabilities map[string]float64 `json:"probabilities"`
	} `json:"answers"`
	Usage jevUsage `json:"usage"`
}

// jevUsage is the token usage a Jev answer reports.
type jevUsage struct {
	InputTokens      int     `json:"input_tokens"`
	OutputTokens     int     `json:"output_tokens"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	Cost             float64 `json:"cost"`
}

// jevJudgmentPhase is the run-progress phase of a Jev call's cost event;
// llmcost reads it beside tool_loop.
const jevJudgmentPhase = "jev_judgment"

// jevTransportProvider is the provider every Jev call goes through (the
// gateway's /provider/v1/judgments, OpenRouter Decisions).
const jevTransportProvider = "openrouter"

// recordJevCost appends a Jev call's token usage as a run-progress event on
// the run that caused it, where /api/costs reads it. Best effort: a call
// with no usage or no run records nothing.
func (rt *Runtime) recordJevCost(ctx context.Context, ownerID, runID, model, provider string, usage jevUsage, questions int) {
	rt.recordJevCostFor(ctx, ownerID, runID, types.SupportSystemAgentID, "support_judgement", model, provider, usage, questions)
}

// recordJevCostFor is recordJevCost for a caller that is not the support
// judge: it names the agent the cost is booked under and the purpose.
func (rt *Runtime) recordJevCostFor(ctx context.Context, ownerID, runID, agentID, purpose, model, provider string, usage jevUsage, questions int) {
	// The judge answers through the gateway's OpenRouter Decisions
	// transport; the response names the upstream provider when it can.
	provider = firstNonEmpty(strings.TrimSpace(provider), jevTransportProvider)
	input, output := usage.InputTokens, usage.OutputTokens
	if input == 0 && output == 0 {
		input, output = usage.PromptTokens, usage.CompletionTokens
	}
	if rt == nil || rt.store == nil || runID == "" || (input == 0 && output == 0) {
		return
	}
	payload, err := json.Marshal(map[string]any{
		"phase": jevJudgmentPhase, "llm_model": model, "llm_provider": provider,
		"input_tokens": input, "output_tokens": output, "cost_usd": usage.Cost,
		"purpose": purpose, "questions": questions,
	})
	if err != nil {
		return
	}
	ev := types.EventRecord{EventID: uuid.New().String(), Timestamp: time.Now().UTC(), RunID: runID, OwnerID: ownerID,
		AgentID: agentID, Kind: types.EventRunProgress, Phase: jevJudgmentPhase, Payload: payload}
	if err := rt.store.AppendEvent(ctx, &ev); err != nil {
		log.Printf("support judge: record Jev cost on run %s: %v", runID, err)
	}
	// The decision model's call is model provenance of the run it served
	// (docs/problems/model-provenance-unwired-2026-11-05.md).
	var tally types.ModelServedTally
	tally.Note(provider, model, "", input, output, 0)
	served := tally.Record(purpose)
	served.Role = types.ModelServedRoleSystem1
	servedRaw, err := json.Marshal(served)
	if err != nil {
		return
	}
	servedEv := types.EventRecord{EventID: uuid.New().String(), Timestamp: time.Now().UTC(), RunID: runID, OwnerID: ownerID,
		AgentID: agentID, Kind: types.EventModelServed, Payload: servedRaw}
	if err := rt.store.AppendEvent(context.WithoutCancel(ctx), &servedEv); err != nil {
		log.Printf("support judge: record served model on run %s: %v", runID, err)
	}
}

// judgeLegacySupportPairs hands the pairs of a support_pairs record minted
// before support judgement left management to Jev, once per record per
// process. The record is shown to management closed
// (legacySupportPairsBody).
func (rt *Runtime) judgeLegacySupportPairs(ownerID, computerID, runID string, rec types.CommitmentRecord) {
	if rec.Support == nil || len(rec.Support.Pairs) == 0 {
		return
	}
	if _, handed := rt.support.legacy.LoadOrStore(ownerID+"\x00"+computerID+"\x00"+rec.RecordID, struct{}{}); handed {
		return
	}
	revisionID := strings.TrimSpace(rec.SubjectRefs["revision_id"])
	if revisionID == "" {
		revisionID = rec.RecordID
	}
	rt.JudgeRevisionSupport(ownerID, computerID, runID, revisionID, rec.Support.Pairs)
}

// legacySupportPairsBody is what management reads of a legacy support_pairs
// record: its visible fate.
const legacySupportPairsBody = "Closed: Jev judges citation support off your turn now; this record needs no answer."
