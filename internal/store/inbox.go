package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Inbox records (Cut 1 L3a, definitions/choir-reeng-cut1-authority
// artifacts 1 and 2). Work state is addressed commitment records: each
// takes the next number in its inbox, a conversation id from its inbox
// pair and a round from that conversation, and mints one wake row for the
// recipient. Three objects beside the records are caches of their fold,
// written only here and rebuilt by RebuildInboxHeads:
//
//   - the inbox head (last sequence taken), advanced by compare-and-set
//     like the arrival ordinal (lifecycle.go nextArrivalOrdinal);
//   - the conversation head (round, open flag, caster, hypothesis states);
//   - the reader cursor, the one fact a reader owns.
//
// The cursor is a dedicated object keyed by the reader agent id rather than
// a field on the agent record: the agent record is rewritten under CAS by
// most lifecycle transitions, so a cursor there would make every advance
// race unrelated agent writes and would need the agent to exist. A
// dedicated object commits in the same PutBatchConditional as the reader's
// effects, which is the atomicity D3 asks for.
//
// Wake rows: the recipient actor of an inbox is the desk agent whose id
// equals the inbox id ("texture:<doc>", "research:<doc>",
// "engineering:<doc>", "management:<owner>"), the identity the existing
// desks already use. System records (round closures) wake no one (D5).
//
// planInboxRecords takes no lock and composes into a caller's batch (a
// Texture turn, an RLM cell); CommitInboxRecords wraps it as a standalone
// idempotent command under trajectoryMu.

const (
	ogKindInboxHead        = objectgraph.ObjectKind("choir.inbox_head")
	ogKindConversationHead = objectgraph.ObjectKind("choir.conversation_head")
	ogKindInboxCursor      = objectgraph.ObjectKind("choir.inbox_cursor")
	ogKindInboxCommand     = objectgraph.ObjectKind("choir.inbox_command")

	// InboxRecordWakeKind is the actor wake kind minted per addressed record.
	InboxRecordWakeKind = "inbox_record"
	// inboxRecordPlane marks record objects committed through this path.
	inboxRecordPlane = "inbox"
)

// ErrInboxRefused marks a malformed or out-of-turn inbox record or cursor
// advance. The store validates well-formedness only and scores nothing.
var ErrInboxRefused = errors.New("inbox record refused")

func inboxRefused(format string, args ...any) error {
	return fmt.Errorf("inbox: "+format+": %w", append(args, ErrInboxRefused)...)
}

// inboxWakeContent is the wake row's immutable occurrence content.
type inboxWakeContent struct {
	Inbox          string `json:"inbox"`
	InboxSeq       int64  `json:"inbox_seq"`
	RecordID       string `json:"record_id"`
	ConversationID string `json:"conversation_id"`
	Round          int    `json:"round"`
}

func inboxWakeKey(inbox string, seq int64) string {
	return "inbox-wake:" + inbox + "\x00" + strconv.FormatInt(seq, 10)
}

// ComputeCommitInboxRecordsDigest returns the replay identity of an inbox
// command. Provenance commit time and model are observation metadata, not
// identity: a cell replayed after a model failover replays its receipt.
func ComputeCommitInboxRecordsDigest(req types.CommitInboxRecordsRequest) (string, error) {
	req.OwnerID, req.ComputerID, req.CommandDigest = "", "", ""
	req.CommandID = strings.TrimSpace(req.CommandID)
	records := make([]types.CommitmentRecord, len(req.Records))
	for i, rec := range req.Records {
		rec.Provenance.CommittedAt = ""
		rec.Provenance.ModelID = ""
		records[i] = rec
	}
	req.Records = records
	return lifecycleDigest(req)
}

// inboxCached is one cache object as the planner read it, plus its value.
type inboxCached[T any] struct {
	prior  objectgraph.Object
	exists bool
	value  T
	key    string
}

func loadInboxCached[T any](ctx context.Context, s *Store, kind objectgraph.ObjectKind, ownerID, computerID, key string) (*inboxCached[T], error) {
	obj, err := s.lifecycleGetObject(ctx, kind, ownerID, computerID, key)
	if errors.Is(err, ErrNotFound) {
		return &inboxCached[T]{key: key}, nil
	}
	if err != nil {
		return nil, err
	}
	value, err := decodeLifecycleObject[T](obj)
	if err != nil {
		return nil, err
	}
	return &inboxCached[T]{prior: obj, exists: true, value: value, key: key}, nil
}

// write returns the updated object and its CAS condition: the prior content
// hash when the object existed, absence otherwise.
func (c *inboxCached[T]) write(kind objectgraph.ObjectKind, ownerID, computerID string, metadata map[string]any, now time.Time) (objectgraph.Object, objectgraph.ObjectCondition, error) {
	createdAt := now
	if c.exists {
		createdAt = c.prior.CreatedAt
	}
	metadata["computer_id"] = computerID
	obj, err := lifecycleObject(kind, ownerID, computerID, c.key, c.value, metadata, createdAt, now)
	if err != nil {
		return objectgraph.Object{}, objectgraph.ObjectCondition{}, err
	}
	condition := objectgraph.ObjectCondition{CanonicalID: obj.CanonicalID}
	if c.exists {
		condition.Exists, condition.ExpectedContentHash = true, c.prior.ContentHash
		condition.AllowTombstone = c.prior.Tombstone // revives the row that was read
	}
	return obj, condition, nil
}

func validInboxID(inbox string) bool {
	desk, subject, ok := strings.Cut(inbox, ":")
	return ok && strings.TrimSpace(desk) != "" && strings.TrimSpace(subject) != ""
}

func validateInboxRecordShape(rec types.CommitmentRecord) error {
	if rec.RecordID == "" || strings.TrimSpace(rec.Provenance.AgentID) == "" {
		return inboxRefused("record %q requires record_id and provenance agent", rec.RecordID)
	}
	if !validInboxID(rec.Inbox) || !validInboxID(rec.SenderInbox) || rec.Inbox == rec.SenderInbox {
		return inboxRefused("record %s needs distinct desk:subject inbox and sender_inbox (%q, %q)", rec.RecordID, rec.Inbox, rec.SenderInbox)
	}
	if rec.InboxSeq != 0 {
		return inboxRefused("record %s names inbox_seq %d; the store assigns it", rec.RecordID, rec.InboxSeq)
	}
	if rec.ConversationID != "" && rec.ConversationID != types.InboxConversationID(rec.Inbox, rec.SenderInbox) {
		return inboxRefused("record %s names conversation %q, its inboxes derive %q", rec.RecordID, rec.ConversationID, types.InboxConversationID(rec.Inbox, rec.SenderInbox))
	}
	switch rec.EmitterKind {
	case "", types.CommitmentEmitterAgent, types.CommitmentEmitterOwner, types.CommitmentEmitterEdition,
		types.CommitmentEmitterSource, types.CommitmentEmitterSystem:
	default:
		return inboxRefused("record %s emitter kind %q is unknown", rec.RecordID, rec.EmitterKind)
	}
	kind := rec.RecordKind()
	switch kind {
	case types.CommitmentKindPrecommit, types.CommitmentKindReport, types.CommitmentKindResolve, types.CommitmentKindDisagreement:
	case types.CommitmentKindDirective:
		if rec.Directive == nil || !types.IsValidDirectiveSubtype(rec.Directive.Subtype) {
			return inboxRefused("directive record %s requires a valid subtype", rec.RecordID)
		}
		if (rec.Directive.Subtype.IsNotice() || rec.Directive.Subtype == types.CommitmentDirectiveFeed || rec.Directive.Subtype == types.CommitmentDirectiveDecline) && strings.TrimSpace(rec.Directive.Body) == "" {
			return inboxRefused("%s record %s requires a body", rec.Directive.Subtype, rec.RecordID)
		}
	default:
		return inboxRefused("record %s kind %q is not a mintable act", rec.RecordID, rec.Kind)
	}
	if err := types.ValidateRequestRecord(rec); err != nil {
		return inboxRefused("%v", err)
	}
	if rec.Cast != nil && !rec.IsCast() {
		return inboxRefused("record %s carries a cast body but is not a cast", rec.RecordID)
	}
	if rec.Report != nil && kind != types.CommitmentKindReport {
		return inboxRefused("record %s carries a report body but is not a report", rec.RecordID)
	}
	if rec.Final && (kind != types.CommitmentKindReport || rec.Report == nil || strings.TrimSpace(rec.Report.StopReason) == "") {
		return inboxRefused("final record %s must be a report with a stop_reason", rec.RecordID)
	}
	if rec.Job != nil && (rec.EmitterKind != types.CommitmentEmitterSystem || strings.TrimSpace(rec.Job.JobID) == "" || rec.SenderInbox != types.JobSenderInbox(rec.Job.JobID)) {
		return inboxRefused("job record %s must be a system record from job:<id> naming its job", rec.RecordID)
	}
	if rec.Captures != nil && (rec.EmitterKind != types.CommitmentEmitterSystem || strings.TrimSpace(rec.Captures.SourceID) == "" || len(rec.Captures.Items) == 0) {
		return inboxRefused("capture arrival %s must be a system record naming its source and at least one capture", rec.RecordID)
	}
	if rec.CaptureRoute != nil && (rec.EmitterKind != types.CommitmentEmitterSystem || len(rec.CaptureRoute.Items) == 0 || !strings.HasPrefix(rec.Inbox, "capture-router:")) {
		return inboxRefused("capture route %s must be a system record in capture-router:<owner> naming at least one capture", rec.RecordID)
	}
	if err := types.ValidateChangelogRecord(rec); err != nil {
		return inboxRefused("%v", err)
	}
	if err := types.ValidateOpedRecord(rec); err != nil {
		return inboxRefused("%v", err)
	}
	if err := types.CheckChatLabel(rec); err != nil {
		return inboxRefused("%v", err)
	}
	if rec.Inbox == types.StoryOpenInbox() {
		return inboxRefused("record %s is addressed to %s; only a management Cast committed through CommitInboxRecords opens a story", rec.RecordID, types.StoryOpenInbox())
	}
	if d := rec.Disposition; d != nil {
		isDispose := kind == types.CommitmentKindDirective && rec.Directive != nil && string(rec.Directive.Subtype) == d.Kind
		toStory, toSource := deskmanifest.IsDocumentInbox(rec.Inbox), strings.HasPrefix(rec.Inbox, "source:")
		if !isDispose || len(d.Captures) == 0 || !deskmanifest.IsAdmitterInbox(rec.SenderInbox) ||
			(d.Kind == types.DispositionFeed && !toStory) || (d.Kind == types.DispositionDecline && !toSource) ||
			(d.Kind != types.DispositionFeed && d.Kind != types.DispositionDecline) {
			return inboxRefused("disposition %s must be management's Feed or Decline: feeding captures to texture:<doc> or declining them to source:<id>", rec.RecordID)
		}
	}
	return nil
}

func validProbability(p float64) bool { return p >= 0 && p <= 1 }

// openHypothesisState is a newly opened hypothesis as the head holds it.
// Admission (stepConversation) and the fold (foldConversation) both build
// it here, so a rebuilt head matches the live one.
func openHypothesisState(h types.CastHypothesis, openedBy string, round int) types.HypothesisState {
	return types.HypothesisState{ID: h.ID, OpenedBy: openedBy, OpenedRound: round, Statement: h.Statement,
		Probability: h.Probability, General: h.General, Kind: h.Kind, Criterion: h.Criterion, ResolvesBy: h.ResolvesBy,
		Status: types.HypothesisOpen}
}

// checkHypothesisKind is L3-1's shape check at admission. A hypothesis
// without a kind is legacy and passes unchanged. An assertion needs a
// criterion and takes no resolves_by; a forecast needs both. The refusal
// names the hypothesis and the field, so the desk can correct and retry.
func checkHypothesisKind(recordID string, i int, h types.CastHypothesis) error {
	criterion := strings.TrimSpace(h.Criterion) != ""
	resolvesBy := strings.TrimSpace(h.ResolvesBy) != ""
	switch h.Kind {
	case "":
		if criterion || resolvesBy {
			return inboxRefused("cast %s hypothesis %d has a criterion or resolves_by but no kind; kind is %q or %q", recordID, i, types.HypothesisKindAssertion, types.HypothesisKindForecast)
		}
	case types.HypothesisKindAssertion:
		if !criterion {
			return inboxRefused("cast %s hypothesis %d is an assertion with no criterion: name the check that corroborates it", recordID, i)
		}
		if resolvesBy {
			return inboxRefused("cast %s hypothesis %d is an assertion with a resolves_by; only a forecast takes one", recordID, i)
		}
	case types.HypothesisKindForecast:
		if !criterion {
			return inboxRefused("cast %s hypothesis %d is a forecast with no criterion: name the event that settles it", recordID, i)
		}
		if !resolvesBy {
			return inboxRefused("cast %s hypothesis %d is a forecast with no resolves_by (RFC 3339, within 7 days)", recordID, i)
		}
	default:
		return inboxRefused("cast %s hypothesis %d has kind %q; kind is %q or %q", recordID, i, h.Kind, types.HypothesisKindAssertion, types.HypothesisKindForecast)
	}
	return nil
}

// checkHypothesisClock is L3-1's time check, run only when a Cast is first
// admitted, against the store's commit clock. A forecast's resolves_by is
// RFC 3339, after the commit and at most HypothesisForecastHorizon past
// it. The fold, replay and VerifyInboxHeads never run it: a committed
// forecast's resolves_by passes, and its record must still fold unchanged.
func checkHypothesisClock(recordID string, i int, h types.CastHypothesis, now time.Time) error {
	if h.Kind != types.HypothesisKindForecast || strings.TrimSpace(h.ResolvesBy) == "" {
		return nil
	}
	at, err := time.Parse(time.RFC3339, strings.TrimSpace(h.ResolvesBy))
	if err != nil {
		return inboxRefused("cast %s hypothesis %d has resolves_by %q; it must be RFC 3339, such as %s", recordID, i, h.ResolvesBy, now.UTC().Add(72*time.Hour).Format(time.RFC3339))
	}
	if !at.After(now) {
		return inboxRefused("cast %s hypothesis %d has resolves_by %s, not after the commit at %s", recordID, i, at.UTC().Format(time.RFC3339), now.UTC().Format(time.RFC3339))
	}
	if at.Sub(now) > types.HypothesisForecastHorizon {
		return inboxRefused("cast %s hypothesis %d has resolves_by %s, more than 7 days after the commit at %s", recordID, i, at.UTC().Format(time.RFC3339), now.UTC().Format(time.RFC3339))
	}
	return nil
}

// inboxRecordWakes reports whether a record mints a wake row for its
// recipient: RecordWakesReader, the one predicate the runtime's post-turn
// re-check also asks (management delegation R2-3). A desk's record wakes.
// A system record does not (D5), except the live-minted kinds that
// RecordWakesReader lists; that comment is the one list.
func inboxRecordWakes(rec types.CommitmentRecord) bool {
	return RecordWakesReader(rec)
}

func isEngineeringInbox(inbox string) bool { return deskmanifest.IsAssignmentInbox(inbox) }

func tracksCasts(inbox string) bool {
	return deskmanifest.IsCaptureInbox(inbox) || deskmanifest.IsResearchSubbeatInbox(inbox)
}

func trackCast(head *types.ConversationHead, rec types.CommitmentRecord) {
	if head.PendingCasts == nil {
		head.PendingCasts = make(map[string]int64)
	}
	head.PendingCasts[rec.RecordID] = rec.InboxSeq
}

// Match the historical 100-record desk-cast window. Only the report
// IDs are cached. Labels and content always come from the original tape.
func trackResearchReport(head *types.ConversationHead, r types.CommitmentRecord) {
	if !r.Final || r.Report == nil || r.Report.Recommendation == nil || !deskmanifest.IsResearchSubbeatInbox(r.SenderInbox) || !deskmanifest.IsAdmitterInbox(r.Inbox) {
		return
	}
	ids := append(head.RecentResearchReports, r.RecordID)
	if len(ids) > 100 {
		ids = ids[len(ids)-100:]
	}
	head.RecentResearchReports = ids
}

func (s *Store) RecentResearchReports(ctx context.Context, owner, computer, desk string) ([]types.CommitmentRecord, error) {
	to := deskmanifest.AdmitterInbox(owner)
	id := types.InboxConversationID(desk, to)
	head, err := loadInboxCached[types.ConversationHead](ctx, s, ogKindConversationHead, owner, computer, id)
	if err != nil {
		return nil, err
	}
	var rows []types.CommitmentRecord
	for _, key := range head.value.RecentResearchReports {
		r, err := s.GetCommitmentRecord(ctx, owner, computer, key)
		if err != nil {
			return nil, err
		}
		if r == nil || r.ConversationID != id || r.SenderInbox != desk || r.Inbox != to {
			return nil, fmt.Errorf("invalid research report index")
		}
		rows = append(rows, *r)
	}
	return rows, nil
}

// Pre-N1a open heads lack the index. Recover only that conversation, never
// infer completion from a reader cursor or reopen an already closed head.
func (s *Store) recoverPendingCasts(ctx context.Context, ownerID, computerID string, head *types.ConversationHead) error {
	if !head.Open || !tracksCasts(head.RecipientInbox) || head.PendingCasts != nil {
		return nil
	}
	rebuilt, err := s.ConversationState(ctx, ownerID, computerID, head.ConversationID)
	if err != nil {
		return err
	}
	if !rebuilt.Open || rebuilt.Round != head.Round || len(rebuilt.PendingCasts) == 0 {
		return fmt.Errorf("cannot recover pending casts for %s round %d", head.ConversationID, head.Round)
	}
	head.PendingCasts = rebuilt.PendingCasts
	return nil
}

// stepConversation validates rec against its conversation head, stamps its
// round and new hypothesis ids, and advances the head. It is the only
// writer of round and hypothesis state; any error refuses the whole plan.
func stepConversation(head *types.ConversationHead, rec *types.CommitmentRecord) (opened, closed bool, ids []string, err error) {
	sender := rec.SenderInbox
	round := 0
	switch {
	case rec.Final:
		if !head.Open {
			return false, false, nil, inboxRefused("final report %s: conversation %s has no open round", rec.RecordID, head.ConversationID)
		}
		if sender != head.RecipientInbox {
			return false, false, nil, inboxRefused("final report %s: only round %d's recipient %s closes it", rec.RecordID, head.Round, head.RecipientInbox)
		}
		round, closed = head.Round, true
	case rec.IsCast():
		if head.Open {
			if sender != head.CasterInbox {
				return false, false, nil, inboxRefused("cast %s: round %d is open and cast by %s", rec.RecordID, head.Round, head.CasterInbox)
			}
			round = head.Round
		} else {
			round, opened = head.Round+1, true
		}
	case head.Open:
		round = head.Round
	case isEngineeringInbox(sender):
		// C1e D3: an engineering conversation is one assignment's one round.
		// Other desks send round-0 notes; engineering never speaks outside
		// its open round, so a late progress Report cannot land after the
		// round closed.
		return false, false, nil, inboxRefused("record %s: engineering sender %s has no open round in %s", rec.RecordID, sender, head.ConversationID)
	}
	if rec.Round != 0 && rec.Round != round {
		return false, false, nil, inboxRefused("record %s names round %d; the conversation is at round %d", rec.RecordID, rec.Round, round)
	}
	if opened {
		head.Round, head.Open, head.CasterInbox, head.RecipientInbox = round, true, sender, rec.Inbox
	}
	hypothesis := func(id string) (types.HypothesisState, error) {
		state, ok := head.Hypotheses[id]
		if !ok {
			return state, inboxRefused("record %s names unknown hypothesis %q in %s", rec.RecordID, id, head.ConversationID)
		}
		return state, nil
	}
	settleable := func(id string) (types.HypothesisState, error) {
		state, err := hypothesis(id)
		if err == nil && (state.Status != types.HypothesisOpen || state.OpenedBy == sender) {
			err = inboxRefused("record %s may not settle or drop %s (%s, opened by %s)", rec.RecordID, id, state.Status, state.OpenedBy)
		}
		return state, err
	}
	ownOpen := func(id string) (types.HypothesisState, error) {
		state, err := hypothesis(id)
		if err == nil && (state.Status != types.HypothesisOpen || state.OpenedBy != sender) {
			err = inboxRefused("record %s may not revise or withdraw %s (%s, opened by %s)", rec.RecordID, id, state.Status, state.OpenedBy)
		}
		return state, err
	}
	if report := rec.Report; report != nil {
		if round == 0 && len(report.Settled)+len(report.Dropped) > 0 {
			return false, false, nil, inboxRefused("report %s settles hypotheses outside an open round", rec.RecordID)
		}
		for _, claim := range report.Claims {
			if strings.TrimSpace(claim.Text) == "" {
				return false, false, nil, inboxRefused("report %s has an empty claim", rec.RecordID)
			}
		}
		for _, finding := range report.Findings {
			if strings.TrimSpace(finding.Text) == "" || (len(finding.BearsOn) > 0) == finding.Outside {
				return false, false, nil, inboxRefused("report %s finding must have text and bear on ids or lie outside", rec.RecordID)
			}
			for _, id := range finding.BearsOn {
				if _, err := hypothesis(id); err != nil {
					return false, false, nil, err
				}
			}
		}
		for _, settled := range report.Settled {
			state, err := settleable(settled.ID)
			if err == nil && strings.TrimSpace(settled.Outcome) == "" {
				err = inboxRefused("report %s settles %s without an outcome", rec.RecordID, settled.ID)
			}
			if err != nil {
				return false, false, nil, err
			}
			state.Status, state.Outcome = types.HypothesisSettled, settled.Outcome
			head.Hypotheses[settled.ID] = state
		}
		for _, dropped := range report.Dropped {
			state, err := settleable(dropped.ID)
			if err == nil && strings.TrimSpace(dropped.Reason) == "" {
				err = inboxRefused("report %s drops %s without a reason", rec.RecordID, dropped.ID)
			}
			if err != nil {
				return false, false, nil, err
			}
			state.Status, state.Reason = types.HypothesisDropped, dropped.Reason
			head.Hypotheses[dropped.ID] = state
		}
	}
	if rec.Cast != nil {
		cast := *rec.Cast
		for _, revision := range cast.Revisions {
			state, err := ownOpen(revision.ID)
			if err == nil && revision.Probability != nil && !validProbability(*revision.Probability) {
				err = inboxRefused("cast %s revises %s to probability %v", rec.RecordID, revision.ID, *revision.Probability)
			}
			if err != nil {
				return false, false, nil, err
			}
			if revision.Statement != "" {
				state.Statement = revision.Statement
			}
			if revision.Probability != nil {
				state.Probability = *revision.Probability
			}
			head.Hypotheses[revision.ID] = state
		}
		for _, withdrawal := range cast.Withdrawals {
			state, err := ownOpen(withdrawal.ID)
			if err != nil {
				return false, false, nil, err
			}
			state.Status, state.Reason = types.HypothesisWithdrawn, withdrawal.Reason
			head.Hypotheses[withdrawal.ID] = state
		}
		for _, uncertainty := range cast.Uncertainties {
			if strings.TrimSpace(uncertainty.Question) == "" {
				return false, false, nil, inboxRefused("cast %s has an empty uncertainty", rec.RecordID)
			}
		}
		cast.Hypotheses = append([]types.CastHypothesis(nil), cast.Hypotheses...)
		for i, h := range cast.Hypotheses {
			if h.ID != "" || strings.TrimSpace(h.Statement) == "" || !validProbability(h.Probability) {
				return false, false, nil, inboxRefused("cast %s hypothesis %d needs a statement, a probability in [0,1] and no id", rec.RecordID, i)
			}
			if err := checkHypothesisKind(rec.RecordID, i, h); err != nil {
				return false, false, nil, err
			}
			head.HypothesisCount++
			h.ID = "H" + strconv.Itoa(head.HypothesisCount)
			cast.Hypotheses[i] = h
			if head.Hypotheses == nil {
				head.Hypotheses = map[string]types.HypothesisState{}
			}
			head.Hypotheses[h.ID] = openHypothesisState(h, sender, round)
			ids = append(ids, h.ID)
		}
		rec.Cast = &cast
	}
	if rec.IsCast() && tracksCasts(rec.Inbox) {
		trackCast(head, *rec)
	}
	// An accountable final answers one Cast. Stamp the binding outside
	// the payload so a permanently invalid payload still folds after the
	// host strips it for rejection. System closure terminates the whole round.
	if closed && tracksCasts(sender) && rec.EmitterKind != types.CommitmentEmitterSystem {
		id := rec.ParentID
		if deskmanifest.IsCaptureInbox(sender) {
			if rec.Report == nil || rec.Report.CaptureLearningUpdate == nil {
				return false, false, nil, inboxRefused("missing capture assignment")
			}
			id = rec.Report.CaptureLearningUpdate.ThreeCast.RevisionRef
		}
		if head.PendingCasts[id] == 0 || (rec.ParentID != "" && rec.ParentID != id) {
			return false, false, nil, inboxRefused("assignment %s is not pending", id)
		}
		rec.ParentID = id
		delete(head.PendingCasts, id)
		closed = len(head.PendingCasts) == 0
	}
	if closed {
		head.PendingCasts = nil
		head.Open = false
	}
	rec.Round = round
	trackResearchReport(head, *rec)
	return opened, closed, ids, nil
}

// planInboxRecords reads the current heads and cursor and returns the
// objects (records, inbox heads, conversation heads, wake rows, cursor) and
// CAS conditions that commit records and the cursor advance atomically,
// plus the receipt the commit would produce. It takes no lock, so a caller
// already holding trajectoryMu can append the result to its own batch; one
// plan per batch. A head CAS failure refuses the whole batch.
func (s *Store) planInboxRecords(ctx context.Context, ownerID, computerID string, records []types.CommitmentRecord, cursor *types.InboxCursorAdvance, now time.Time) ([]objectgraph.Object, []objectgraph.ObjectCondition, types.InboxCommitReceipt, error) {
	var objects []objectgraph.Object
	var conditions []objectgraph.ObjectCondition
	receipt := types.InboxCommitReceipt{CreatedAt: now}
	if len(records) == 0 && cursor == nil {
		return nil, nil, receipt, inboxRefused("nothing to commit")
	}
	heads := map[string]*inboxCached[types.InboxHead]{}
	loadHead := func(inbox string) (*inboxCached[types.InboxHead], error) {
		if head, ok := heads[inbox]; ok {
			return head, nil
		}
		head, err := loadInboxCached[types.InboxHead](ctx, s, ogKindInboxHead, ownerID, computerID, inbox)
		if err == nil {
			head.value.Inbox = inbox
			heads[inbox] = head
		}
		return head, err
	}
	conversations := map[string]*inboxCached[types.ConversationHead]{}
	var headOrder, conversationOrder []string
	dirtyHeads, dirtyConversations := map[string]bool{}, map[string]bool{}
	seenRecords := map[string]bool{}
	judgePlan := &deskCastJudgePlan{work: map[string]bool{}, done: map[string]bool{}}

	for _, rec := range records {
		rec.RecordID, rec.Inbox, rec.SenderInbox = strings.TrimSpace(rec.RecordID), strings.TrimSpace(rec.Inbox), strings.TrimSpace(rec.SenderInbox)
		if strings.TrimSpace(rec.Provenance.CommittedAt) == "" {
			// A record folded into a replayable body leaves its time to the
			// commit.
			rec.Provenance.CommittedAt = now.UTC().Format(time.RFC3339Nano)
		}
		if err := validateInboxRecordShape(rec); err != nil {
			return nil, nil, receipt, err
		}
		if seenRecords[rec.RecordID] {
			return nil, nil, receipt, inboxRefused("record %s appears twice", rec.RecordID)
		}
		seenRecords[rec.RecordID] = true
		if exists, err := s.CommitmentRecordExists(ctx, ownerID, computerID, rec.RecordID); err != nil {
			return nil, nil, receipt, err
		} else if exists {
			return nil, nil, receipt, inboxRefused("record %s is already committed", rec.RecordID)
		}

		head, err := loadHead(rec.Inbox)
		if err != nil {
			return nil, nil, receipt, err
		}
		head.value.Seq++
		rec.InboxSeq = head.value.Seq
		if !dirtyHeads[rec.Inbox] {
			dirtyHeads[rec.Inbox] = true
			headOrder = append(headOrder, rec.Inbox)
		}

		rec.ConversationID = types.InboxConversationID(rec.Inbox, rec.SenderInbox)
		conversation, ok := conversations[rec.ConversationID]
		if !ok {
			conversation, err = loadInboxCached[types.ConversationHead](ctx, s, ogKindConversationHead, ownerID, computerID, rec.ConversationID)
			if err != nil {
				return nil, nil, receipt, err
			}
			conversation.value.ConversationID = rec.ConversationID
			// A system final disposes of the whole round. Crash closure must
			// work even if the legacy pending index cannot be reconstructed.
			if !(rec.Final && rec.EmitterKind == types.CommitmentEmitterSystem) {
				if err := s.recoverPendingCasts(ctx, ownerID, computerID, &conversation.value); err != nil {
					return nil, nil, receipt, err
				}
			}
			conversations[rec.ConversationID] = conversation
		}
		if rec.Cast != nil {
			for i, h := range rec.Cast.Hypotheses {
				if err := checkHypothesisClock(rec.RecordID, i, h, now); err != nil {
					return nil, nil, receipt, err
				}
			}
		}
		before, _ := json.Marshal(conversation.value)
		opened, closed, ids, err := stepConversation(&conversation.value, &rec)
		if err != nil {
			return nil, nil, receipt, err
		}
		if rec.Final && rec.EmitterKind != types.CommitmentEmitterSystem {
			if err := s.refuseFinalOverUnreadCast(ctx, ownerID, computerID, rec, conversation.value, cursor, loadHead); err != nil {
				return nil, nil, receipt, err
			}
		}
		if after, _ := json.Marshal(conversation.value); (!conversation.exists || string(before) != string(after)) && !dirtyConversations[rec.ConversationID] {
			dirtyConversations[rec.ConversationID] = true
			conversationOrder = append(conversationOrder, rec.ConversationID)
		}

		stamp := now.UTC().Format(time.RFC3339Nano)
		recordObj, err := lifecycleObject(ogKindCommitmentRecord, ownerID, computerID, rec.RecordID, rec, map[string]any{
			"record_id": rec.RecordID, "agent_id": rec.Provenance.AgentID, "model_id": rec.Provenance.ModelID,
			"discrepancy": string(rec.Discrepancy), "schema_id": rec.SchemaID, "record_kind": string(rec.RecordKind()),
			"addressee": strings.TrimSpace(rec.Addressee), "record_plane": inboxRecordPlane,
			"inbox": rec.Inbox, "inbox_seq": rec.InboxSeq, "sender_inbox": rec.SenderInbox,
			"conversation_id": rec.ConversationID, "round": rec.Round, "final": rec.Final,
			"emitter_kind": string(rec.EmitterKind), "created_at": stamp, "updated_at": stamp,
		}, now, now)
		if err != nil {
			return nil, nil, receipt, err
		}
		objects = append(objects, recordObj)
		conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: recordObj.CanonicalID})
		// An install-review-owed record mints its own re-entry wakes in this
		// batch (the review's clock), so the record and its clock land together.
		if types.IsInstallReviewOwedRecord(rec) {
			dueWakes, err := actorWakeOutboxFromObject(recordObj, nil)
			if err != nil {
				return nil, nil, receipt, err
			}
			for _, w := range dueWakes {
				objects = append(objects, w)
				conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: w.CanonicalID})
			}
		}
		// The judge's work on a round with a scorable Cast, and the round's
		// outcome when this record closes it (desk_cast_judge.go).
		judgeObjects, judgeConditions, err := s.planDeskCastJudge(ctx, ownerID, computerID, rec, closed, judgePlan, now)
		if err != nil {
			return nil, nil, receipt, err
		}
		objects, conditions = append(objects, judgeObjects...), append(conditions, judgeConditions...)

		row := types.InboxRecordReceipt{RecordID: rec.RecordID, Inbox: rec.Inbox, InboxSeq: rec.InboxSeq,
			ConversationID: rec.ConversationID, Round: rec.Round, OpenedRound: opened, ClosedRound: closed, HypothesisIDs: ids}
		wakes := inboxRecordWakes(rec)
		if wakes {
			// A backfill round's empty Report is settled without a wake.
			quiet, err := s.storyEntitiesQuietReport(ctx, ownerID, computerID, rec)
			if err != nil {
				return nil, nil, receipt, err
			}
			wakes = !quiet
		}
		if wakes {
			content, err := json.Marshal(inboxWakeContent{Inbox: rec.Inbox, InboxSeq: rec.InboxSeq, RecordID: rec.RecordID,
				ConversationID: rec.ConversationID, Round: rec.Round})
			if err != nil {
				return nil, nil, receipt, err
			}
			_, wakeObj, err := actorWakeOutbox(recordObj, "inbox:"+rec.Inbox+":"+strconv.FormatInt(rec.InboxSeq, 10), rec.Inbox, "",
				rec.SenderInbox, InboxRecordWakeKind, string(content), time.Time{}, inboxWakeKey(rec.Inbox, rec.InboxSeq))
			if err != nil {
				return nil, nil, receipt, err
			}
			objects = append(objects, wakeObj)
			conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: wakeObj.CanonicalID})
			row.WakeID = wakeObj.CanonicalID
		}
		receipt.Records = append(receipt.Records, row)
	}

	if cursor != nil {
		advance := *cursor
		advance.ReaderAgentID, advance.Inbox = strings.TrimSpace(advance.ReaderAgentID), strings.TrimSpace(advance.Inbox)
		if advance.ReaderAgentID == "" || !validInboxID(advance.Inbox) {
			return nil, nil, receipt, inboxRefused("cursor advance needs a reader and an inbox")
		}
		stored, err := loadInboxCached[types.InboxCursor](ctx, s, ogKindInboxCursor, ownerID, computerID, advance.ReaderAgentID)
		if err != nil {
			return nil, nil, receipt, err
		}
		current := stored.value.Cursors[advance.Inbox]
		if current != advance.ExpectedSeq {
			return nil, nil, receipt, fmt.Errorf("inbox: cursor %s on %s is %d, not %d: %w", advance.ReaderAgentID, advance.Inbox, current, advance.ExpectedSeq, ErrConcurrentStateChange)
		}
		head, err := loadHead(advance.Inbox)
		if err != nil {
			return nil, nil, receipt, err
		}
		if advance.Seq < advance.ExpectedSeq || advance.Seq > head.value.Seq {
			return nil, nil, receipt, inboxRefused("cursor %s on %s may move from %d only forward through head %d, not to %d",
				advance.ReaderAgentID, advance.Inbox, advance.ExpectedSeq, head.value.Seq, advance.Seq)
		}
		stored.value.ReaderAgentID = advance.ReaderAgentID
		if stored.value.Cursors == nil {
			stored.value.Cursors = map[string]int64{}
		}
		stored.value.Cursors[advance.Inbox] = advance.Seq
		obj, condition, err := stored.write(ogKindInboxCursor, ownerID, computerID, map[string]any{"reader_agent_id": advance.ReaderAgentID}, now)
		if err != nil {
			return nil, nil, receipt, err
		}
		objects, conditions = append(objects, obj), append(conditions, condition)
		receipt.Cursor = &advance
	}

	for _, inbox := range headOrder {
		obj, condition, err := heads[inbox].write(ogKindInboxHead, ownerID, computerID, map[string]any{"inbox": inbox, "seq": heads[inbox].value.Seq}, now)
		if err != nil {
			return nil, nil, receipt, err
		}
		objects, conditions = append(objects, obj), append(conditions, condition)
	}
	for _, id := range conversationOrder {
		obj, condition, err := conversations[id].write(ogKindConversationHead, ownerID, computerID, map[string]any{"conversation_id": id}, now)
		if err != nil {
			return nil, nil, receipt, err
		}
		objects, conditions = append(objects, obj), append(conditions, condition)
	}
	return objects, conditions, receipt, nil
}

// refuseFinalOverUnreadCast is the write-time check that a final Report
// cannot close a round over a Cast the recipient has not read. A Cast sent
// into an open round joins it, so a final Report composed before the
// recipient read the follow-up Cast would close the round with that Cast
// unanswered and strand its caster
// (docs/problems/final-report-strands-unread-cast-2026-11-05.md). The
// recipient's cursor is the batch's own advance for that inbox when the
// commit carries one, else the stored cursor; only the unread range
// (cursor, head] of the recipient's inbox is read, from the sequence index.
// Admission only: replay and VerifyInboxHeads fold records and never run
// it. System closures (a run end, a crash boot, a task's close) are exempt:
// they close a round on purpose. Engineering and management-task inboxes
// are exempt too: their rounds close from the assignment or task row, not
// from a desk reading its inbox.
func (s *Store) refuseFinalOverUnreadCast(ctx context.Context, ownerID, computerID string, rec types.CommitmentRecord, conversation types.ConversationHead, cursor *types.InboxCursorAdvance, loadHead func(string) (*inboxCached[types.InboxHead], error)) error {
	recipient := strings.TrimSpace(rec.SenderInbox)
	if isEngineeringInbox(recipient) {
		return nil
	}
	if _, task := types.ManagementTaskIDOfInbox(recipient); task {
		return nil
	}
	head, err := loadHead(recipient)
	if err != nil {
		return err
	}
	stored, err := loadInboxCached[types.InboxCursor](ctx, s, ogKindInboxCursor, ownerID, computerID, recipient)
	if err != nil {
		return err
	}
	read := stored.value.Cursors[recipient]
	if cursor != nil && strings.TrimSpace(cursor.ReaderAgentID) == recipient && strings.TrimSpace(cursor.Inbox) == recipient && cursor.Seq > read {
		read = cursor.Seq
	}
	if head.value.Seq <= read {
		return nil
	}
	unread, err := s.ListInboxRecords(ctx, ownerID, computerID, recipient, read, head.value.Seq)
	if err != nil {
		return err
	}
	for _, other := range unread {
		if other.IsCast() && other.ConversationID == rec.ConversationID && other.Round == conversation.Round {
			if tracksCasts(recipient) && other.RecordID != rec.ParentID {
				continue
			}
			return inboxRefused("final report %s: round %d has an unread Cast (seq %d); read it with choir.Records() before your final Report", rec.RecordID, conversation.Round, other.InboxSeq)
		}
	}
	return nil
}

// normalizeInboxCommand trims an inbox command's scope and identity and
// checks its digest.
func normalizeInboxCommand(req types.CommitInboxRecordsRequest) (types.CommitInboxRecordsRequest, error) {
	ownerID, computerID, err := normalizeLifecycleScope(req.OwnerID, req.ComputerID)
	if err != nil {
		return req, err
	}
	req.OwnerID, req.ComputerID = ownerID, computerID
	req.CommandID, req.CommandDigest = strings.TrimSpace(req.CommandID), strings.TrimSpace(req.CommandDigest)
	if req.CommandID == "" {
		return req, fmt.Errorf("commit inbox records: command_id is required")
	}
	computed, digestErr := ComputeCommitInboxRecordsDigest(req)
	if err := requireLifecycleDigest(req.CommandDigest, computed, digestErr); err != nil {
		return req, err
	}
	return req, nil
}

// CommitInboxRecords commits addressed records and an optional cursor
// advance as one idempotent command: the same command id and digest
// replays the stored receipt, a different digest is a conflict.
func (s *Store) CommitInboxRecords(ctx context.Context, req types.CommitInboxRecordsRequest) (types.InboxCommitReceipt, error) {
	req, err := normalizeInboxCommand(req)
	if err != nil {
		return types.InboxCommitReceipt{}, err
	}
	if s.ogStore == nil {
		return types.InboxCommitReceipt{}, fmt.Errorf("commit inbox records: object graph not initialized")
	}

	s.trajectoryMu.Lock()
	defer s.trajectoryMu.Unlock()
	return s.commitInboxRecordsLocked(ctx, req)
}

// commitInboxRecordsLocked is CommitInboxRecords with trajectoryMu held.
//
// A command that opens stories commits ONE atomic batch in two parts, each
// written by its custodian (MA3.7a, X19). Management's part holds its own
// rows and the commons: its Cast, now addressed to the story's own inbox,
// its tasks and dispositions, and the command receipt. Texture's part
// (planStoryOpenBatch, declared as the Texture custodian) holds the stories,
// their index rows and the library head. The gate checks each part under its
// writer; the transaction is one, so the Cast, its wake and its story exist
// together or not at all, and a crash or a retry finds both or neither.
func (s *Store) commitInboxRecordsLocked(ctx context.Context, req types.CommitInboxRecordsRequest) (types.InboxCommitReceipt, error) {
	ownerID, computerID := req.OwnerID, req.ComputerID
	if replay, found, err := s.replayInboxCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || err != nil {
		return replay, err
	}
	// The library row Texture publishes must exist before management's stale
	// check reads it (a tape from before the projection has the head only).
	// Only that row is read and written; the opening's own story row is part
	// of its batch (planStoryOpenBatch), and no other story is listed.
	for _, rec := range req.Records {
		if strings.TrimSpace(rec.Inbox) == types.StoryOpenInbox() {
			if err := s.reconcileStoryIndexLibrary(textureCustodianCtx(ctx), ownerID, computerID); err != nil {
				return types.InboxCommitReceipt{}, err
			}
			break
		}
	}
	now := time.Now().UTC()
	objects, conditions, openings, receipt, err := s.planInboxCommand(ctx, req, now)
	if err != nil {
		return types.InboxCommitReceipt{}, err
	}
	parts := s.inboxCommandParts(ctx, objects)
	signalled := objects
	if len(openings) > 0 {
		storyObjects, storyConditions, storyEdges, err := s.planStoryOpenBatch(ctx, openings, now)
		if err != nil {
			return types.InboxCommitReceipt{}, err
		}
		custodian, _ := objectgraph.CustodianOf(ogKindTexDoc)
		parts = append(parts, objectgraph.WriterBatch{Writer: custodian, Batch: objectgraph.Batch{Objects: storyObjects, Edges: storyEdges}})
		conditions = append(conditions, storyConditions...)
		signalled = append(append([]objectgraph.Object(nil), objects...), storyObjects...)
	}
	if err := s.ogStore.PutBatchSegments(ctx, conditions, parts); err != nil {
		if errors.Is(err, objectgraph.ErrConflict) {
			if replay, found, replayErr := s.replayInboxCommand(ctx, ownerID, computerID, req.CommandID, req.CommandDigest); found || replayErr != nil {
				return replay, replayErr
			}
			return types.InboxCommitReceipt{}, ErrConcurrentStateChange
		}
		return types.InboxCommitReceipt{}, err
	}
	s.inboxCommits.Add(1)
	s.signalActorWakesIfAny(signalled)
	return receipt, nil
}

// inboxCommandWriter is the writer the management part of an inbox command is
// checked under: the caller's declared writer, or none.
func (s *Store) inboxCommandWriter(ctx context.Context) objectgraph.Writer {
	w, _ := objectgraph.WriterFrom(ctx)
	return w
}

// kernelSettledKinds are the kinds a kernel-declared inbox batch may write under
// their custodian: the crash closure of a management task's round settles the
// task row and the capture dispositions it leased.
var kernelSettledKinds = map[objectgraph.ObjectKind]bool{
	ogKindManagementTask:     true,
	ogKindCaptureDisposition: true,
}

// inboxCommandParts splits the management part of an inbox command by the
// writer it is checked under. A caller that declares a desk writes the whole
// part as that desk. The kernel's own acts (the crash-boot round closure) have
// no desk, but their batch can settle a management task and its dispositions;
// the kinds the crash closure settles are written under their custodian, in
// one atomic batch, and every other kind stays under the kernel (F6 enforce
// flip, S3 review B1).
//
// The allowlist is closed on purpose. A kernel-declared batch is the platform's
// own bookkeeping; if it re-attributed every kind to its custodian, a kernel
// act that wrote any desk's kind would pass the writer gate by construction and
// the gate would stop seeing it. Only the two kinds a management task's
// conversation settles at a crash boot are named; a third kind in such a batch
// is refused by the gate until someone adds it here, on purpose and in review.
func (s *Store) inboxCommandParts(ctx context.Context, objects []objectgraph.Object) []objectgraph.WriterBatch {
	declared := s.inboxCommandWriter(ctx)
	if declared != objectgraph.WriterKernel {
		return []objectgraph.WriterBatch{{Writer: declared, Batch: objectgraph.Batch{Objects: objects}}}
	}
	var order []objectgraph.Writer
	byWriter := map[objectgraph.Writer][]objectgraph.Object{}
	for _, obj := range objects {
		w := declared
		if kernelSettledKinds[obj.ObjectKind] {
			if custodian, ok := objectgraph.CustodianOf(obj.ObjectKind); ok && custodian != objectgraph.WriterKernel {
				w = custodian
			}
		}
		if _, seen := byWriter[w]; !seen {
			order = append(order, w)
		}
		byWriter[w] = append(byWriter[w], obj)
	}
	parts := make([]objectgraph.WriterBatch, 0, len(order))
	for _, w := range order {
		parts = append(parts, objectgraph.WriterBatch{Writer: w, Batch: objectgraph.Batch{Objects: byWriter[w]}})
	}
	return parts
}

// planInboxCommand plans the management side of one inbox command's batch:
// support verdicts, the records and cursor advance, tasks, and the
// inbox_command object that makes the command replayable. It also returns the
// stories the command's Casts ask Texture to open; those are not in the batch
// (commitInboxRecordsLocked hands them to openStories). It takes no lock; the
// caller holds trajectoryMu and has already checked replay.
// CommitInboxRecords commits the plan alone; OpenEngineeringAssignment
// composes it into the assignment's transaction (C1e D4), so a cell's
// records, cursor, the assignment row and its binding commit together, and
// refuses a command that opens a story.
func (s *Store) planInboxCommand(ctx context.Context, req types.CommitInboxRecordsRequest, now time.Time) ([]objectgraph.Object, []objectgraph.ObjectCondition, []storyOpening, types.InboxCommitReceipt, error) {
	objects, conditions, openings, receipt, err := s.planInboxCommandBody(ctx, req, now)
	if err != nil {
		return nil, nil, nil, types.InboxCommitReceipt{}, err
	}
	commandObj, err := inboxCommandObject(req.OwnerID, req.ComputerID, receipt, now)
	if err != nil {
		return nil, nil, nil, types.InboxCommitReceipt{}, err
	}
	objects = append(objects, commandObj)
	conditions = append(conditions, objectgraph.ObjectCondition{CanonicalID: commandObj.CanonicalID})
	return objects, conditions, openings, receipt, nil
}

// inboxCommandObject is the stored receipt that makes a command replayable
// under its id. receipt carries the command id and digest.
func inboxCommandObject(ownerID, computerID string, receipt types.InboxCommitReceipt, now time.Time) (objectgraph.Object, error) {
	return lifecycleObject(ogKindInboxCommand, ownerID, computerID, receipt.CommandID, receipt,
		map[string]any{"command_id": receipt.CommandID, "computer_id": computerID}, now, now)
}

// planInboxCommandBody is planInboxCommand without the command object, so a
// batch of commands (CommitInboxRecordsBatch) can plan its records once and
// write one command object per command.
func (s *Store) planInboxCommandBody(ctx context.Context, req types.CommitInboxRecordsRequest, now time.Time) ([]objectgraph.Object, []objectgraph.ObjectCondition, []storyOpening, types.InboxCommitReceipt, error) {
	ownerID, computerID := req.OwnerID, req.ComputerID
	// Support verdicts (the runtime's Jev job, as system:support) commit
	// their memos here, and their failure records ride the same plan.
	verdictObjects, verdictConditions, failures, recorded, err := s.planSupportVerdicts(ctx, ownerID, computerID, req.Judge, req.CommandID, req.Verdicts, now)
	if err != nil {
		return nil, nil, nil, types.InboxCommitReceipt{}, err
	}
	// A management Cast to texture:new asks Texture to open its story (Cut 2
	// 2b): the Cast is delivered to the new texture:<doc>, and Texture's
	// handler creates the story after this command's batch commits.
	records, openings, opened, err := s.planStoryOpenings(ownerID, computerID, req.CommandID, req.Records)
	if err != nil {
		return nil, nil, nil, types.InboxCommitReceipt{}, err
	}
	// The story-library head (management delegation R2-5) refuses an open
	// from a run whose last read of the library is behind it.
	libraryHead, err := s.checkStoryLibrary(ctx, ownerID, computerID, req.StoryLibraryHead, openings)
	if err != nil {
		return nil, nil, nil, types.InboxCommitReceipt{}, err
	}
	var storyObjects []objectgraph.Object
	var storyConditions []objectgraph.ObjectCondition
	// Management tasks (S2a): task rows with their opening Casts, the
	// task-scope precondition, the capture disposition index, and each task
	// closure's outcome, all under this command's lock.
	records, taskObjects, taskConditions, err := s.planManagementTasks(ctx, ownerID, computerID, req.Tasks, records, opened, now)
	if err != nil {
		return nil, nil, nil, types.InboxCommitReceipt{}, err
	}
	storyObjects, storyConditions = append(storyObjects, taskObjects...), append(storyConditions, taskConditions...)
	if len(failures) > 0 {
		records = append(append([]types.CommitmentRecord(nil), records...), failures...)
	}
	var objects []objectgraph.Object
	var conditions []objectgraph.ObjectCondition
	receipt := types.InboxCommitReceipt{CreatedAt: now}
	// A command of verdicts that were all memo hits commits only its receipt.
	if len(records) > 0 || req.Cursor != nil || len(req.Verdicts) == 0 {
		objects, conditions, receipt, err = s.planInboxRecords(ctx, ownerID, computerID, records, req.Cursor, now)
		if err != nil {
			return nil, nil, nil, types.InboxCommitReceipt{}, err
		}
	}
	for i := range receipt.Records {
		receipt.Records[i].OpenedStory = opened[receipt.Records[i].RecordID]
	}
	objects, conditions = append(objects, storyObjects...), append(conditions, storyConditions...)
	objects, conditions = append(objects, verdictObjects...), append(conditions, verdictConditions...)
	receipt.Verdicts = recorded
	receipt.StoryLibraryHead = libraryHead
	receipt.CommandID, receipt.CommandDigest = req.CommandID, req.CommandDigest
	return objects, conditions, openings, receipt, nil
}

func (s *Store) replayInboxCommand(ctx context.Context, ownerID, computerID, commandID, digest string) (types.InboxCommitReceipt, bool, error) {
	obj, err := s.lifecycleGetObject(ctx, ogKindInboxCommand, ownerID, computerID, commandID)
	if errors.Is(err, ErrNotFound) {
		return types.InboxCommitReceipt{}, false, nil
	}
	if err != nil {
		return types.InboxCommitReceipt{}, false, err
	}
	receipt, err := decodeLifecycleObject[types.InboxCommitReceipt](obj)
	if err != nil {
		return types.InboxCommitReceipt{}, true, err
	}
	if receipt.CommandDigest != digest {
		return types.InboxCommitReceipt{}, true, ErrLifecycleCommandConflict
	}
	receipt.Replay = true
	return receipt, true, nil
}

// InboxHead returns the last sequence number taken in an inbox (0 when
// none). It reads the head cache; RebuildInboxHeads checks it.
func (s *Store) InboxHead(ctx context.Context, ownerID, computerID, inbox string) (int64, error) {
	head, err := loadInboxCached[types.InboxHead](ctx, s, ogKindInboxHead, strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(inbox))
	if err != nil {
		return 0, err
	}
	return head.value.Seq, nil
}

// ReaderCursor returns the sequence a reader has read through in an inbox.
func (s *Store) ReaderCursor(ctx context.Context, ownerID, computerID, readerAgentID, inbox string) (int64, error) {
	cursor, err := loadInboxCached[types.InboxCursor](ctx, s, ogKindInboxCursor, strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(readerAgentID))
	if err != nil {
		return 0, err
	}
	return cursor.value.Cursors[strings.TrimSpace(inbox)], nil
}

// UnreadFor lists the inboxes a reader has not read through: every inbox in
// its cursor map plus the inbox named by its own agent id.
func (s *Store) UnreadFor(ctx context.Context, ownerID, computerID, readerAgentID string) ([]types.InboxUnread, error) {
	ownerID, computerID, readerAgentID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(readerAgentID)
	cursor, err := loadInboxCached[types.InboxCursor](ctx, s, ogKindInboxCursor, ownerID, computerID, readerAgentID)
	if err != nil {
		return nil, err
	}
	inboxes := []string{readerAgentID}
	for inbox := range cursor.value.Cursors {
		if inbox != readerAgentID {
			inboxes = append(inboxes, inbox)
		}
	}
	sort.Strings(inboxes)
	var out []types.InboxUnread
	for _, inbox := range inboxes {
		head, err := s.InboxHead(ctx, ownerID, computerID, inbox)
		if err != nil {
			return nil, err
		}
		if read := cursor.value.Cursors[inbox]; head > read {
			out = append(out, types.InboxUnread{Inbox: inbox, Cursor: read, Head: head})
		}
	}
	return out, nil
}

func (s *Store) listInboxRecordsBy(ctx context.Context, ownerID, computerID, field, value string) ([]types.CommitmentRecord, error) {
	objs, err := s.ogListAllByMetadata(ctx, ogKindCommitmentRecord, field, value)
	if err != nil {
		return nil, err
	}
	return inboxRecordsOf(objs, ownerID, computerID)
}

// inboxRecordsOf keeps the live inbox records of one owner and computer,
// decoded and sorted by (inbox, seq).
// CaptureLearningUpdate validates on JSON decode. A permanently bad payload
// must still reach its host for an atomic rejection and cursor advance. Only
// discard that field on the read projection, keeping the original tape intact.
// Any other decode error remains fatal.
func captureReportEnvelope(obj objectgraph.Object) (types.CommitmentRecord, bool) {
	var fields map[string]json.RawMessage
	var report map[string]json.RawMessage
	if json.Unmarshal(obj.Body, &fields) != nil || json.Unmarshal(fields["report"], &report) != nil || report["capture_learning_update"] == nil {
		return types.CommitmentRecord{}, false
	}
	delete(report, "capture_learning_update")
	fields["report"], _ = json.Marshal(report)
	obj.Body, _ = json.Marshal(fields)
	rec, err := decodeLifecycleObject[types.CommitmentRecord](obj)
	return rec, err == nil && deskmanifest.IsCaptureHostInbox(rec.Inbox)
}

func inboxRecordsOf(objs []objectgraph.Object, ownerID, computerID string) ([]types.CommitmentRecord, error) {
	records := make([]types.CommitmentRecord, 0, len(objs))
	for _, obj := range objs {
		if obj.Tombstone || obj.OwnerID != ownerID || obj.ComputerID != computerID {
			continue
		}
		rec, err := decodeLifecycleObject[types.CommitmentRecord](obj)
		if err != nil {
			var ok bool
			rec, ok = captureReportEnvelope(obj)
			if !ok {
				return nil, fmt.Errorf("inbox record decode %s: %w", obj.CanonicalID, err)
			}
		}
		if rec.InboxSeq > 0 {
			records = append(records, rec)
		}
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].Inbox != records[j].Inbox {
			return records[i].Inbox < records[j].Inbox
		}
		return records[i].InboxSeq < records[j].InboxSeq
	})
	return records, nil
}

// ListInboxRecords returns an inbox's records in (afterSeq, throughSeq] by
// sequence; throughSeq <= 0 means no upper bound.
//
// It reads only the (afterSeq, throughSeq] range of the inbox's sequence
// index (a cell reads its unread records, not the whole inbox) when that
// index is live. The range is on the metadata inbox_seq, which
// planInboxRecords writes from the same value as the body's; the body
// filter below still decides, so the result is the unindexed read's.
func (s *Store) ListInboxRecords(ctx context.Context, ownerID, computerID, inbox string, afterSeq, throughSeq int64) ([]types.CommitmentRecord, error) {
	ownerID, computerID, inbox = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(inbox)
	var records []types.CommitmentRecord
	graph := s.ogReadStore
	if graph == nil {
		graph = s.ogStore
	}
	objs, indexed, err := graph.ListRecordsByInboxSeq(ctx, inbox, afterSeq, throughSeq)
	switch {
	case err != nil:
		return nil, err
	case indexed:
		records, err = inboxRecordsOf(objs, ownerID, computerID)
	default:
		records, err = s.listInboxRecordsBy(ctx, ownerID, computerID, "inbox", inbox)
	}
	if err != nil {
		return nil, err
	}
	out := records[:0]
	for _, rec := range records {
		if rec.InboxSeq > afterSeq && (throughSeq <= 0 || rec.InboxSeq <= throughSeq) {
			out = append(out, rec)
		}
	}
	return out, nil
}

// foldConversation derives a conversation head from its records alone. It
// does not re-validate: commits were validated by stepConversation, so the
// fold is order-free across the two inboxes. Casts are folded before
// Reports because a Report can only settle a hypothesis already opened.
func foldConversation(conversationID string, records []types.CommitmentRecord) types.ConversationHead {
	head := types.ConversationHead{ConversationID: conversationID}
	sorted := append([]types.CommitmentRecord(nil), records...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Inbox != sorted[j].Inbox {
			return sorted[i].Inbox < sorted[j].Inbox
		}
		return sorted[i].InboxSeq < sorted[j].InboxSeq
	})
	finals := map[int]bool{}
	type party struct{ caster, recipient string }
	parties := map[int]party{}
	for _, rec := range sorted {
		trackResearchReport(&head, rec)
		if rec.Round > head.Round {
			head.Round = rec.Round
		}
		if rec.Final && !(tracksCasts(rec.SenderInbox) && rec.EmitterKind != types.CommitmentEmitterSystem && rec.ParentID != "") {
			finals[rec.Round] = true
		}
		if !rec.IsCast() || rec.Round == 0 {
			continue
		}
		parties[rec.Round] = party{caster: rec.SenderInbox, recipient: rec.Inbox}
		if rec.Cast == nil {
			continue
		}
		for _, revision := range rec.Cast.Revisions {
			if state, ok := head.Hypotheses[revision.ID]; ok {
				if revision.Statement != "" {
					state.Statement = revision.Statement
				}
				if revision.Probability != nil {
					state.Probability = *revision.Probability
				}
				head.Hypotheses[revision.ID] = state
			}
		}
		for _, withdrawal := range rec.Cast.Withdrawals {
			if state, ok := head.Hypotheses[withdrawal.ID]; ok {
				state.Status, state.Reason = types.HypothesisWithdrawn, withdrawal.Reason
				head.Hypotheses[withdrawal.ID] = state
			}
		}
		for _, h := range rec.Cast.Hypotheses {
			if head.Hypotheses == nil {
				head.Hypotheses = map[string]types.HypothesisState{}
			}
			head.Hypotheses[h.ID] = openHypothesisState(h, rec.SenderInbox, rec.Round)
		}
	}
	for _, rec := range sorted {
		if rec.Report == nil {
			continue
		}
		for _, settled := range rec.Report.Settled {
			if state, ok := head.Hypotheses[settled.ID]; ok {
				state.Status, state.Outcome = types.HypothesisSettled, settled.Outcome
				head.Hypotheses[settled.ID] = state
			}
		}
		for _, dropped := range rec.Report.Dropped {
			if state, ok := head.Hypotheses[dropped.ID]; ok {
				state.Status, state.Reason = types.HypothesisDropped, dropped.Reason
				head.Hypotheses[dropped.ID] = state
			}
		}
	}
	head.HypothesisCount = len(head.Hypotheses)
	if head.Round > 0 {
		head.Open = !finals[head.Round]
		head.CasterInbox, head.RecipientInbox = parties[head.Round].caster, parties[head.Round].recipient
		if head.Open && tracksCasts(head.RecipientInbox) {
			// The two inboxes are ordered independently. Collect before subtracting.
			for _, r := range sorted {
				if r.Round == head.Round && r.IsCast() {
					trackCast(&head, r)
				}
			}
			for _, r := range sorted {
				if r.Round == head.Round && r.Final {
					delete(head.PendingCasts, r.ParentID)
				}
			}
			head.Open = len(head.PendingCasts) > 0
			if !head.Open {
				head.PendingCasts = nil
			}
		}
	}
	return head
}

// ConversationRecords returns one conversation's records, by (inbox, seq),
// from the conversation index.
func (s *Store) ConversationRecords(ctx context.Context, ownerID, computerID, conversationID string) ([]types.CommitmentRecord, error) {
	return s.listInboxRecordsBy(ctx, strings.TrimSpace(ownerID), strings.TrimSpace(computerID), "conversation_id", strings.TrimSpace(conversationID))
}

// ConversationState folds one conversation's records into its head.
func (s *Store) ConversationState(ctx context.Context, ownerID, computerID, conversationID string) (types.ConversationHead, error) {
	records, err := s.listInboxRecordsBy(ctx, strings.TrimSpace(ownerID), strings.TrimSpace(computerID), "conversation_id", strings.TrimSpace(conversationID))
	if err != nil {
		return types.ConversationHead{}, err
	}
	return foldConversation(strings.TrimSpace(conversationID), records), nil
}

// HypothesisStates folds one conversation's hypotheses, ordered H1, H2, ...
func (s *Store) HypothesisStates(ctx context.Context, ownerID, computerID, conversationID string) ([]types.HypothesisState, error) {
	head, err := s.ConversationState(ctx, ownerID, computerID, conversationID)
	if err != nil {
		return nil, err
	}
	states := make([]types.HypothesisState, 0, len(head.Hypotheses))
	for _, state := range head.Hypotheses {
		states = append(states, state)
	}
	sort.Slice(states, func(i, j int) bool {
		a, _ := strconv.Atoi(strings.TrimPrefix(states[i].ID, "H"))
		b, _ := strconv.Atoi(strings.TrimPrefix(states[j].ID, "H"))
		return a < b
	})
	return states, nil
}

// OpenRounds folds every conversation the inbox takes part in and returns
// those with an open round.
func (s *Store) OpenRounds(ctx context.Context, ownerID, computerID, inbox string) ([]types.ConversationHead, error) {
	ownerID, computerID, inbox = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(inbox)
	ids := map[string]bool{}
	for _, field := range []string{"inbox", "sender_inbox"} {
		records, err := s.listInboxRecordsBy(ctx, ownerID, computerID, field, inbox)
		if err != nil {
			return nil, err
		}
		for _, rec := range records {
			ids[rec.ConversationID] = true
		}
	}
	var open []types.ConversationHead
	for id := range ids {
		head, err := s.ConversationState(ctx, ownerID, computerID, id)
		if err != nil {
			return nil, err
		}
		if head.Open {
			open = append(open, head)
		}
	}
	sort.Slice(open, func(i, j int) bool { return open[i].ConversationID < open[j].ConversationID })
	return open, nil
}

// OpenRoundBetween reads the one head that a Cast from caster to recipient
// would update. The key is symmetric, but an open obligation is directional.
// Absence, a closed round or a round in the other direction returns nil.
func (s *Store) OpenRoundBetween(ctx context.Context, ownerID, computerID, caster, recipient string) (*types.ConversationHead, error) {
	id := types.InboxConversationID(caster, recipient)
	cached, err := loadInboxCached[types.ConversationHead](ctx, s, ogKindConversationHead, ownerID, computerID, id)
	if err != nil {
		return nil, err
	}
	if !cached.exists || cached.prior.Tombstone {
		return nil, nil
	}
	h := cached.value
	if cached.prior.ComputerID != computerID || cached.prior.OwnerID != ownerID || cached.prior.ObjectKind != ogKindConversationHead || h.ConversationID != id {
		return nil, fmt.Errorf("conversation head identity mismatch")
	}
	if !h.Open || h.CasterInbox != caster || h.RecipientInbox != recipient {
		return nil, nil
	}
	return &h, nil
}

// OpenRoundsAddressedTo returns the open rounds whose recipient is inbox,
// sorted by conversation id: OpenRounds filtered to RecipientInbox == inbox,
// read from the conversation heads instead of folded from records.
//
// It is the run-end check's read (closeRoundsOfEndedRun). OpenRounds folds
// every conversation the inbox ever joined from all of its records, so its
// cost grew with the computer's history and ran at every desk run's end
// (44% of the paper's CPU; docs/problems/guest-cpu-is-unindexed-store-
// scans-2026-10-14.md). A conversation head is written by planInboxRecords
// in the same compare-and-set batch as every record that changes it, and it
// is what stepConversation validates a closure against, so the head is the
// authority a closure commits under. VerifyInboxHeads checks the heads
// against the fold. Validated reads fetch only open heads.
func (s *Store) OpenRoundsAddressedTo(ctx context.Context, ownerID, computerID, inbox string) ([]types.ConversationHead, error) {
	inbox = strings.TrimSpace(inbox)
	// A conversation id is "conv:<a>|<b>" with a < b (InboxConversationID),
	// so a conversation of inbox starts "conv:<inbox>|" or ends "|<inbox>".
	return s.openConversationHeads(ctx, ownerID, computerID, func(conversationID string) bool {
		return strings.HasPrefix(conversationID, "conv:"+inbox+"|") || strings.HasSuffix(conversationID, "|"+inbox)
	}, func(head types.ConversationHead) bool { return head.RecipientInbox == inbox })
}

// OpenRoundsCastBy returns the open rounds inbox cast, sorted by
// conversation id, read from the conversation heads like
// OpenRoundsAddressedTo. Each is work another desk owes inbox a Report for:
// the Texture next-actor check reads it at a turn commit
// (docs/problems/texture-write-leaves-owner-request-unattended-2026-11-04.md).
func (s *Store) OpenRoundsCastBy(ctx context.Context, ownerID, computerID, inbox string) ([]types.ConversationHead, error) {
	inbox = strings.TrimSpace(inbox)
	return s.openConversationHeads(ctx, ownerID, computerID, func(conversationID string) bool {
		return strings.HasPrefix(conversationID, "conv:"+inbox+"|") || strings.HasSuffix(conversationID, "|"+inbox)
	}, func(head types.ConversationHead) bool { return head.CasterInbox == inbox })
}

// PendingRounds recovers legacy Cast indexes only for a desk reading
// its own obligations or checking the requests it sent. Crash enumeration
// and unrelated head-only callers never need this record fold.
func (s *Store) PendingRounds(ctx context.Context, ownerID, computerID, inbox string, sent bool) ([]types.ConversationHead, error) {
	read := s.OpenRoundsAddressedTo
	if sent {
		read = s.OpenRoundsCastBy
	}
	heads, err := read(ctx, ownerID, computerID, inbox)
	if err != nil {
		return nil, err
	}
	for i := range heads {
		if err := s.recoverPendingCasts(ctx, ownerID, computerID, &heads[i]); err != nil {
			return nil, err
		}
	}
	return heads, nil
}

// OpenConversationHeads returns every open round of the computer, sorted by
// conversation id, read from the conversation heads. It is the crash boot's
// read (closeOpenRoundsAfterCrash): RebuildInboxHeads folds every inbox
// record of the computer, a cost that grows with its whole history (4m36s
// on the paper; docs/problems/paper-crash-boot-holds-work-six-minutes-
// 2026-10-22.md C1). The head is written in the same atomic batch as every
// record that changes it, so a crash cannot leave a record without its
// head (C2).
func (s *Store) OpenConversationHeads(ctx context.Context, ownerID, computerID string) ([]types.ConversationHead, error) {
	return s.openConversationHeads(ctx, ownerID, computerID, nil, nil)
}

// openConversationHeads reads the open conversation heads of one owner and
// computer. Until validation the fallback reads one header per conversation and one
// primary-key read per head that wanted(conversation id) keeps. Metadata
// that does not name its conversation is read whole rather than skipped.
func (s *Store) openConversationHeads(ctx context.Context, ownerID, computerID string, wanted func(string) bool, keep func(types.ConversationHead) bool) ([]types.ConversationHead, error) {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	graph := s.ogReadStore
	if graph == nil {
		graph = s.ogStore
	}
	if graph == nil {
		return nil, fmt.Errorf("open rounds: object graph not initialized")
	}
	// Preserve the owner requirement of ListObjectsByKindOwnerWhere.
	if ownerID == "" {
		return nil, fmt.Errorf("objectgraph sql: owner_id is required")
	}
	objs, indexed, err := graph.ListOpenConversationHeads(ctx, ownerID, computerID)
	if err != nil {
		return nil, err
	}
	if !indexed {
		objs, err = graph.ListObjectsByKindOwnerWhere(ctx, string(ogKindConversationHead), ownerID, -1, func(ref objectgraph.HeaderRow) (bool, error) {
			if ref.Tombstone || ref.ComputerID != computerID {
				return false, nil
			}
			var meta struct {
				ConversationID string `json:"conversation_id"`
			}
			if wanted != nil && json.Unmarshal(ref.Metadata, &meta) == nil && meta.ConversationID != "" && !wanted(meta.ConversationID) {
				return false, nil
			}
			return true, nil
		})
		if err != nil {
			return nil, err
		}
	}
	var open []types.ConversationHead
	for _, obj := range objs {
		if obj.Tombstone || obj.ComputerID != computerID {
			continue
		}
		head, err := decodeLifecycleObject[types.ConversationHead](obj)
		if err != nil {
			return nil, fmt.Errorf("conversation head decode %s: %w", obj.CanonicalID, err)
		}
		if indexed && wanted != nil && !wanted(head.ConversationID) {
			continue
		}
		if head.Open && (keep == nil || keep(head)) {
			open = append(open, head)
		}
	}
	sort.Slice(open, func(i, j int) bool { return open[i].ConversationID < open[j].ConversationID })
	return open, nil
}

// InboxFold is the work state rebuilt from records alone: each inbox's
// head, each conversation's head, and any record that breaks the
// sequence (a gap or a duplicate) or its derived conversation id.
type InboxFold struct {
	Heads         map[string]int64
	Conversations map[string]types.ConversationHead
	Violations    []string
}

// RebuildInboxHeads recomputes inbox and conversation heads from the
// computer's inbox records.
func (s *Store) RebuildInboxHeads(ctx context.Context, ownerID, computerID string) (InboxFold, error) {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	records, err := s.listInboxRecordsBy(ctx, ownerID, computerID, "record_plane", inboxRecordPlane)
	if err != nil {
		return InboxFold{}, err
	}
	fold := InboxFold{Heads: map[string]int64{}, Conversations: map[string]types.ConversationHead{}}
	byConversation := map[string][]types.CommitmentRecord{}
	for _, rec := range records { // sorted by (inbox, seq)
		if want := fold.Heads[rec.Inbox] + 1; rec.InboxSeq != want {
			fold.Violations = append(fold.Violations, fmt.Sprintf("inbox %s: record %s has seq %d, want %d", rec.Inbox, rec.RecordID, rec.InboxSeq, want))
		}
		if rec.InboxSeq > fold.Heads[rec.Inbox] {
			fold.Heads[rec.Inbox] = rec.InboxSeq
		}
		if rec.ConversationID != types.InboxConversationID(rec.Inbox, rec.SenderInbox) {
			fold.Violations = append(fold.Violations, fmt.Sprintf("record %s: conversation %s does not derive from its inboxes", rec.RecordID, rec.ConversationID))
		}
		byConversation[rec.ConversationID] = append(byConversation[rec.ConversationID], rec)
	}
	for id, recs := range byConversation {
		fold.Conversations[id] = foldConversation(id, recs)
	}
	return fold, nil
}

// VerifyInboxHeads compares the cached heads and every cursor with the
// rebuild from records and returns each difference (empty when they
// agree), plus the rebuild's own violations.
func (s *Store) VerifyInboxHeads(ctx context.Context, ownerID, computerID string) ([]string, error) {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	fold, err := s.RebuildInboxHeads(ctx, ownerID, computerID)
	if err != nil {
		return nil, err
	}
	problems := append([]string(nil), fold.Violations...)
	cached := func(kind objectgraph.ObjectKind) ([]objectgraph.Object, error) {
		objs, err := s.ogListAllByMetadata(ctx, kind, "computer_id", computerID)
		out := objs[:0]
		for _, obj := range objs {
			if obj.OwnerID == ownerID && !obj.Tombstone {
				out = append(out, obj)
			}
		}
		return out, err
	}
	headObjs, err := cached(ogKindInboxHead)
	if err != nil {
		return nil, err
	}
	stored := map[string]int64{}
	for _, obj := range headObjs {
		head, err := decodeLifecycleObject[types.InboxHead](obj)
		if err != nil {
			return nil, err
		}
		stored[head.Inbox] = head.Seq
	}
	for inbox, seq := range fold.Heads {
		if stored[inbox] != seq {
			problems = append(problems, fmt.Sprintf("inbox %s: head %d, records %d", inbox, stored[inbox], seq))
		}
	}
	for inbox, seq := range stored {
		if _, ok := fold.Heads[inbox]; !ok {
			problems = append(problems, fmt.Sprintf("inbox %s: head %d with no records", inbox, seq))
		}
	}
	conversationObjs, err := cached(ogKindConversationHead)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, obj := range conversationObjs {
		head, err := decodeLifecycleObject[types.ConversationHead](obj)
		if err != nil {
			return nil, err
		}
		if err := s.recoverPendingCasts(ctx, ownerID, computerID, &head); err != nil {
			return nil, err
		}
		seen[head.ConversationID] = true
		cachedJSON, _ := json.Marshal(head)
		foldJSON, _ := json.Marshal(fold.Conversations[head.ConversationID])
		if string(cachedJSON) != string(foldJSON) {
			problems = append(problems, fmt.Sprintf("conversation %s: head %s, records %s", head.ConversationID, cachedJSON, foldJSON))
		}
	}
	for id := range fold.Conversations {
		if !seen[id] {
			problems = append(problems, fmt.Sprintf("conversation %s: records with no head", id))
		}
	}
	cursorObjs, err := cached(ogKindInboxCursor)
	if err != nil {
		return nil, err
	}
	for _, obj := range cursorObjs {
		cursor, err := decodeLifecycleObject[types.InboxCursor](obj)
		if err != nil {
			return nil, err
		}
		for inbox, seq := range cursor.Cursors {
			if seq > fold.Heads[inbox] {
				problems = append(problems, fmt.Sprintf("cursor %s on %s: %d past head %d", cursor.ReaderAgentID, inbox, seq, fold.Heads[inbox]))
			}
		}
	}
	sort.Strings(problems)
	return problems, nil
}

// OutstandingDispatches returns the Asks and Escalates sender has sent that
// are still being worked, oldest first. They open no round (stepConversation
// opens one only for a Cast), so this is the durable fact that something was
// woken holding the sender's question:
//   - an Ask is a staked request (a precommit with a Resolver); it is
//     outstanding until a Report in the sender's inbox relates to it (the
//     Reply) or the sender retracts it;
//   - an Escalate carries no reply, so it is outstanding until its recipient
//     has read it.
//
// The read is the sender's own sent records and inbox, a desk's worth.
func (s *Store) OutstandingDispatches(ctx context.Context, ownerID, computerID, senderInbox string) ([]types.CommitmentRecord, error) {
	ownerID, computerID, senderInbox = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(senderInbox)
	sent, err := s.listInboxRecordsBy(ctx, ownerID, computerID, "sender_inbox", senderInbox)
	if err != nil {
		return nil, err
	}
	var candidates []types.CommitmentRecord
	ended := map[string]bool{}
	for _, rec := range sent {
		switch {
		case rec.Kind == types.CommitmentKindPrecommit && rec.Precommit != nil && strings.TrimSpace(rec.Precommit.Resolver) != "" && rec.Inbox != senderInbox && !strings.HasPrefix(rec.Inbox, "ledger:"):
			// A ledger: inbox holds forecasts (precommitments written for
			// scoring), which no desk was woken to answer.
			candidates = append(candidates, rec)
		case rec.Directive != nil && rec.Directive.Subtype == types.CommitmentDirectiveEscalate:
			candidates = append(candidates, rec)
		case rec.Directive != nil && rec.Directive.Subtype == types.CommitmentDirectiveRetract && strings.TrimSpace(rec.Directive.TargetRef) != "":
			ended[strings.TrimSpace(rec.Directive.TargetRef)] = true
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	own, err := s.listInboxRecordsBy(ctx, ownerID, computerID, "inbox", senderInbox)
	if err != nil {
		return nil, err
	}
	for _, rec := range own {
		if rec.Kind != types.CommitmentKindReport {
			continue
		}
		for _, id := range rec.RelatedIDs {
			ended[strings.TrimSpace(id)] = true
		}
	}
	var out []types.CommitmentRecord
	for _, rec := range candidates {
		if ended[rec.RecordID] {
			continue
		}
		if rec.Kind != types.CommitmentKindPrecommit {
			cursor, err := s.ReaderCursor(ctx, ownerID, computerID, rec.Inbox, rec.Inbox)
			if err != nil {
				return nil, err
			}
			if cursor >= rec.InboxSeq {
				continue
			}
		}
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].InboxSeq < out[j].InboxSeq })
	return out, nil
}

// CountSentCastsByParent counts committed Cast records sent by senderInbox
// whose ParentID equals parentID. Used by subbeat Research desks to enforce
// per-host-round peer four-stroke Cast budgets across multiple cells and runs.
func (s *Store) CountSentCastsByParent(ctx context.Context, ownerID, computerID, senderInbox, parentID string) (int, error) {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	senderInbox, parentID = strings.TrimSpace(senderInbox), strings.TrimSpace(parentID)
	if senderInbox == "" || parentID == "" {
		return 0, nil
	}
	sent, err := s.listInboxRecordsBy(ctx, ownerID, computerID, "sender_inbox", senderInbox)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, rec := range sent {
		if rec.IsCast() && strings.TrimSpace(rec.ParentID) == parentID {
			count++
		}
	}
	return count, nil
}
