package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The external score of a Research Cast: did a later ordinary Texture-authored
// committed revision introduce a source a Report for that Cast brought and the
// story did not already cite? Research's own outcome (recordResearchOutcome)
// stays as the self score and history; one terminal external LearningRecord per
// Cast is the external witness Texture's committed revisions provide. The
// record is self-contained (its own forecast probability when a forecast record
// exists, and Research's self verdict computed from the Report packets) and has
// ONE deterministic DecisionID that does not contain the verdict, so whichever
// settlement lands first is final: there is no pending marker, no upgrade
// record and no downgrade.
//
// Settlement rules (R1-R10):
//
// R1. Revisions: walk PARENT POINTERS back from the story head by point reads,
// stopping at the first revision committed at or before the Cast's first Report,
// or at the root; at most 128. Chain order (oldest to newest) is the order of
// evaluation. If the 128 cap is hit first or a read fails, history is
// incomplete: open, no record. The story's whole history is never listed or
// decoded. Nothing is read or written when no open Cast has a Report.
//
// R2. Baseline = the sources cited by the revision where the walk stopped, plus
// the Cast's own captures. A source cited, dropped before that stop revision and
// cited again later counts as used (it is not in the stop revision's sources).
//
// R3. Each Report source has its own time: the first Report of this Cast that
// brought it. A Texture revision uses it only if committed after that time,
// introduces the source relative to its own parent, and the source is not in the
// baseline.
//
// R4. used at the first such revision. unused counts only from the Cast's FINAL
// Report: the third eligible Texture-authored revision after it with no use so
// far. Chain order is evaluated in one pass stopping at the first terminal
// event, so prompt, late and post-restart evaluation give the same verdict. No
// final Report: never unused, may still be used.
//
// R5. Eligible for the count of three: ordinary Texture-authored revisions
// written by a Texture turn that could have read the final Report. Host-written
// revisions (evidence embeds, textureowner/texture_evidence_embed.go, marked by
// the texture_evidence_embed metadata key) are excluded. Neither a revision nor
// its run currently durably records what the frame had read, so the first
// ordinary Texture revision after the final Report may have been framed before
// it: the count starts from the second later ordinary Texture revision (need
// four after the final Report). A durable frame-read record, if present, would
// let the first later revision count and exclude a turn framed before the
// Report (researchExternalRevision.FrameReadKnown/FrameReadFinal).
//
// R6. A capture URL lookup that fails or times out is unavailable evidence, not
// absence: if any unresolved key could change the answer, open. URLs are
// resolved only for Report sources and sources newly introduced after the Report
// (and their comparison counterpart), only where capture ids and explicit URIs
// alone do not match.
//
// R7. Attribution: an explicit parent link from the Report always wins, even if
// that Cast is outside the window; then the Report belongs to no other Cast. The
// single-Cast-in-round fallback applies only when there is no link.
//
// R8. Inbox windows: if the window is full and may hide an earlier Report or the
// Cast, open.
//
// R9. Self verdict comes from the Report packets (any Report with claims), not
// the self-score record, so ordering cannot lose it. An unparseable packet stays
// open while other Reports do not decide it.
//
// R10. No forecast record: no invented probability; record that it is missing
// (LearningOutcome.ForecastMissing, Forecast nil) and leave the Cast out of
// Brier, still counting used/unused.

const (
	researchExternalUsed   = "used"
	researchExternalUnused = "unused"
	researchExternalOpen   = "open"

	// researchExternalUnusedAfterRevisions is how many eligible later Texture
	// revisions without a use settle unused.
	researchExternalUnusedAfterRevisions = 3
	// researchExternalMaxRevisionWalk bounds the parent-pointer walk.
	researchExternalMaxRevisionWalk = 128
)

// researchExternalInboxWindow bounds each story inbox read by sequence index.
// It is a var only so tests can exercise a full window without thousands of
// records; production uses the 256 default.
var researchExternalInboxWindow = 256

// researchExternalSettleTimeout bounds one evaluation; the commit has already
// landed, so a timeout or failure is logged and never fails it.
var researchExternalSettleTimeout = 5 * time.Second

func researchExternalDecisionID(doc, castID string) string {
	return "research-external:" + strings.TrimSpace(doc) + ":" + strings.TrimSpace(castID)
}

func isResearchExternalRecord(rec LearningRecord) bool {
	return rec.Action == "cast_research" && rec.Stroke == types.LearningStrokeOutcome &&
		rec.Outcome != nil && rec.Desk == deskmanifest.DocumentCustodianName() &&
		strings.HasPrefix(strings.TrimSpace(rec.DecisionID), "research-external:")
}

// ---- Pure settlement function and its loaded data ----

type researchExternalSource struct {
	CaptureID string
	URI       string
}

type researchExternalCast struct {
	ID         string
	Captures   []string
	Incomplete bool
}

type researchExternalReport struct {
	ID           string
	Final        bool
	CommittedAt  time.Time
	TimeOK       bool
	PacketParsed bool
	Claims       int
	Sources      []researchExternalSource
}

// researchExternalRevision is one revision in parent-chain order (oldest
// first, baseline at revisions[0]).
type researchExternalRevision struct {
	ID             string
	ParentID       string
	AuthorKind     types.AuthorKind
	HostWritten    bool
	CreatedAt      time.Time
	Sources        []researchExternalSource
	ParentSources  []researchExternalSource
	FrameReadKnown bool
	FrameReadFinal bool
}

// researchExternalResolvedKeys is the result of the loader's bounded capture
// URL lookups. URLs holds successful normalizations ("" means the capture is
// known to have no URL); Unresolved names capture ids whose lookup failed or
// timed out.
type researchExternalResolvedKeys struct {
	URLs       map[string]string
	Unresolved map[string]bool
}

type researchExternalSettlement struct {
	Verdict     string
	SelfVerdict string
	NewClaims   int
	NewOrigins  int
	Evidence    []string
	OpenReason  string
}

type researchExternalKeySet struct {
	captures     map[string]bool
	uris         map[string]bool
	unresolved   map[string]bool
	potentialURL map[string]bool
}

func newResearchExternalKeySet() researchExternalKeySet {
	return researchExternalKeySet{
		captures: map[string]bool{}, uris: map[string]bool{},
		unresolved: map[string]bool{}, potentialURL: map[string]bool{},
	}
}

func (r researchExternalResolvedKeys) keySet(srcs []researchExternalSource) researchExternalKeySet {
	ks := newResearchExternalKeySet()
	for _, src := range srcs {
		if cid := strings.TrimSpace(src.CaptureID); cid != "" {
			ks.captures[cid] = true
			if url, ok := r.URLs[cid]; ok {
				if norm := sources.NormalizeURL(url); norm != "" {
					ks.uris[norm] = true
				}
			} else if r.Unresolved[cid] {
				ks.unresolved[cid] = true
				ks.potentialURL[cid] = true
			} else {
				// Not looked up (no lookup was needed for an id/URI match on
				// another path, or the store has no capture sink): it may still
				// carry a URL if an unresolved key on the other side is compared.
				ks.potentialURL[cid] = true
			}
		}
		if uri := strings.TrimSpace(src.URI); uri != "" {
			if norm := sources.NormalizeURL(uri); norm != "" {
				ks.uris[norm] = true
			}
		}
	}
	return ks
}

func unionResearchExternalKeySets(sets ...researchExternalKeySet) researchExternalKeySet {
	out := newResearchExternalKeySet()
	for _, ks := range sets {
		for k := range ks.captures {
			out.captures[k] = true
		}
		for k := range ks.uris {
			out.uris[k] = true
		}
		for k := range ks.unresolved {
			out.unresolved[k] = true
		}
		for k := range ks.potentialURL {
			out.potentialURL[k] = true
		}
	}
	return out
}

func (a researchExternalKeySet) definiteMatch(b researchExternalKeySet) bool {
	for c := range a.captures {
		if b.captures[c] {
			return true
		}
	}
	for u := range a.uris {
		if b.uris[u] {
			return true
		}
	}
	return false
}

func (a researchExternalKeySet) hasURLCandidate() bool {
	return len(a.uris) > 0 || len(a.unresolved) > 0 || len(a.potentialURL) > 0
}

func (a researchExternalKeySet) matches(b researchExternalKeySet, allowMaybe bool) bool {
	if a.definiteMatch(b) {
		return true
	}
	if !allowMaybe {
		return false
	}
	if len(a.unresolved) == 0 && len(b.unresolved) == 0 {
		return false
	}
	if len(a.unresolved) > 0 && b.hasURLCandidate() {
		return true
	}
	if len(b.unresolved) > 0 && a.hasURLCandidate() {
		return true
	}
	return false
}

type researchExternalReportSource struct {
	keys     researchExternalKeySet
	at       time.Time
	reportID string
}

func researchExternalReportSources(reports []researchExternalReport, resolved researchExternalResolvedKeys, allowMaybe bool) []researchExternalReportSource {
	type occurrence struct {
		keys     researchExternalKeySet
		at       time.Time
		reportID string
	}
	var occ []occurrence
	for _, rep := range reports {
		if !rep.PacketParsed {
			continue
		}
		for _, src := range rep.Sources {
			ks := resolved.keySet([]researchExternalSource{src})
			if len(ks.captures) == 0 && len(ks.uris) == 0 && len(ks.unresolved) == 0 {
				continue
			}
			occ = append(occ, occurrence{keys: ks, at: rep.CommittedAt, reportID: rep.ID})
		}
	}
	out := make([]researchExternalReportSource, 0, len(occ))
	for i, o := range occ {
		earliest := o.at
		for j, p := range occ {
			if i == j {
				continue
			}
			if o.keys.matches(p.keys, allowMaybe) && p.at.Before(earliest) {
				earliest = p.at
			}
		}
		out = append(out, researchExternalReportSource{keys: o.keys, at: earliest, reportID: o.reportID})
	}
	return out
}

func researchExternalKeyValues(ks researchExternalKeySet) []string {
	seen := map[string]bool{}
	var out []string
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	for c := range ks.captures {
		add(c)
	}
	for u := range ks.uris {
		add(u)
	}
	sort.Strings(out)
	return out
}

func researchExternalSelfVerdict(reports []researchExternalReport) string {
	anyClaims, unparseable := false, false
	for _, rep := range reports {
		if !rep.PacketParsed {
			unparseable = true
			continue
		}
		if rep.Claims > 0 {
			anyClaims = true
		}
	}
	if anyClaims {
		return "supported"
	}
	if unparseable || len(reports) == 0 {
		return ""
	}
	return "unsupported"
}

func researchExternalReportStats(reports []researchExternalReport, resolved researchExternalResolvedKeys) (claims, origins int) {
	for _, rep := range reports {
		if !rep.PacketParsed {
			continue
		}
		if rep.Claims > claims {
			claims = rep.Claims
		}
		publishers := map[string]bool{}
		for _, src := range rep.Sources {
			url := strings.TrimSpace(src.URI)
			cid := strings.TrimSpace(src.CaptureID)
			if url == "" && cid != "" {
				if u, ok := resolved.URLs[cid]; ok {
					url = u
				}
			}
			if key := strictPublisherKey(url, ""); key != "" {
				publishers[key] = true
			}
		}
		if len(publishers) > origins {
			origins = len(publishers)
		}
	}
	return
}

type researchExternalEvalMode struct {
	maybeUse     bool
	maybeExclude bool
	maybeParent  bool
}

func settleResearchExternalCastCore(cast researchExternalCast, reports []researchExternalReport, revisions []researchExternalRevision, resolved researchExternalResolvedKeys) researchExternalSettlement {
	self := researchExternalSelfVerdict(reports)
	claims, origins := researchExternalReportStats(reports, resolved)
	open := func(reason string) researchExternalSettlement {
		return researchExternalSettlement{Verdict: researchExternalOpen, SelfVerdict: self, NewClaims: claims, NewOrigins: origins, OpenReason: reason}
	}
	if cast.Incomplete {
		return open("history or window incomplete")
	}
	if len(reports) == 0 {
		return open("no Report")
	}
	for _, rep := range reports {
		if !rep.TimeOK {
			return open("Report time unavailable")
		}
	}
	if len(revisions) == 0 {
		return open("no revision chain")
	}
	base := evaluateResearchExternalCast(cast, reports, revisions, resolved, researchExternalEvalMode{})
	if base.Verdict == researchExternalOpen {
		return base
	}
	switch base.Verdict {
	case researchExternalUsed:
		// Unknown URLs could only make a used source baseline/cast-excluded or
		// already in its parent; if that changes the terminal answer, open.
		pess := evaluateResearchExternalCast(cast, reports, revisions, resolved, researchExternalEvalMode{maybeExclude: true, maybeParent: true})
		if pess.Verdict != researchExternalUsed {
			return open("unresolved capture URL could change the answer")
		}
	case researchExternalUnused:
		// Unknown URLs could introduce a use the known keys miss; if so, open.
		opt := evaluateResearchExternalCast(cast, reports, revisions, resolved, researchExternalEvalMode{maybeUse: true})
		if opt.Verdict == researchExternalUsed {
			return open("unresolved capture URL could change the answer")
		}
	}
	return base
}

func evaluateResearchExternalCast(cast researchExternalCast, reports []researchExternalReport, revisions []researchExternalRevision, resolved researchExternalResolvedKeys, mode researchExternalEvalMode) researchExternalSettlement {
	self := researchExternalSelfVerdict(reports)
	claims, origins := researchExternalReportStats(reports, resolved)
	open := func(reason string) researchExternalSettlement {
		return researchExternalSettlement{Verdict: researchExternalOpen, SelfVerdict: self, NewClaims: claims, NewOrigins: origins, OpenReason: reason}
	}
	if len(reports) == 0 || len(revisions) == 0 {
		return open("no Report or no revision chain")
	}
	firstReportAt := reports[0].CommittedAt
	hasFinal := false
	var finalAt time.Time
	for _, rep := range reports {
		if !rep.TimeOK {
			return open("Report time unavailable")
		}
		if rep.CommittedAt.Before(firstReportAt) {
			firstReportAt = rep.CommittedAt
		}
		if rep.Final && (!hasFinal || rep.CommittedAt.After(finalAt)) {
			finalAt, hasFinal = rep.CommittedAt, true
		}
	}

	castSources := make([]researchExternalSource, 0, len(cast.Captures))
	for _, c := range cast.Captures {
		castSources = append(castSources, researchExternalSource{CaptureID: c})
	}
	castKeys := resolved.keySet(castSources)
	baselineKeys := unionResearchExternalKeySets(resolved.keySet(revisions[0].Sources), castKeys)
	list := researchExternalReportSources(reports, resolved, mode.maybeUse)
	var novel []researchExternalReportSource
	for _, rs := range list {
		if rs.keys.matches(baselineKeys, mode.maybeExclude) || rs.keys.matches(castKeys, mode.maybeExclude) {
			continue
		}
		novel = append(novel, rs)
	}

	ordinaryAfterFinal := 0
	eligible := 0
	for i := 1; i < len(revisions); i++ {
		rev := revisions[i]
		if rev.AuthorKind != types.AuthorAppAgent || rev.HostWritten {
			continue
		}
		revKeys := resolved.keySet(rev.Sources)
		parentKeys := resolved.keySet(rev.ParentSources)
		matchedKeys := newResearchExternalKeySet()
		used := false
		for _, rs := range novel {
			if !rev.CreatedAt.After(rs.at) {
				continue
			}
			if !revKeys.matches(rs.keys, mode.maybeUse) {
				continue
			}
			if parentKeys.matches(rs.keys, mode.maybeParent) {
				continue
			}
			used = true
			matchedKeys = unionResearchExternalKeySets(matchedKeys, rs.keys)
		}
		if used {
			return researchExternalSettlement{
				Verdict: researchExternalUsed, SelfVerdict: self,
				NewClaims: claims, NewOrigins: origins,
				Evidence: researchExternalKeyValues(matchedKeys),
			}
		}
		if hasFinal && rev.CreatedAt.After(finalAt) {
			ordinaryAfterFinal++
			eligibleThis := false
			if rev.FrameReadKnown {
				eligibleThis = rev.FrameReadFinal
			} else if ordinaryAfterFinal >= 2 {
				eligibleThis = true
			}
			if eligibleThis {
				eligible++
				if eligible >= researchExternalUnusedAfterRevisions {
					all := newResearchExternalKeySet()
					for _, rs := range novel {
						all = unionResearchExternalKeySets(all, rs.keys)
					}
					return researchExternalSettlement{
						Verdict: researchExternalUnused, SelfVerdict: self,
						NewClaims: claims, NewOrigins: origins,
						Evidence: researchExternalKeyValues(all),
					}
				}
			}
		}
	}
	return open("fewer than three eligible later Texture revisions")
}

// Re-apply the parse-failure guard to a raw evaluation result: an unparseable
// packet leaves the Cast open unless another Report already decided both used
// and a supported self verdict.
func researchExternalApplyParseGuard(res researchExternalSettlement, reports []researchExternalReport) researchExternalSettlement {
	unparseable := false
	for _, rep := range reports {
		if !rep.PacketParsed {
			unparseable = true
			break
		}
	}
	if !unparseable {
		return res
	}
	if res.Verdict == researchExternalUsed && res.SelfVerdict == "supported" {
		return res
	}
	res.Verdict = researchExternalOpen
	res.Evidence = nil
	res.OpenReason = "unparseable Report packet"
	return res
}

// settleResearchExternalCast is the pure settlement function including the R9
// parse-failure guard.
func settleResearchExternalCast(cast researchExternalCast, reports []researchExternalReport, revisions []researchExternalRevision, resolved researchExternalResolvedKeys) researchExternalSettlement {
	return researchExternalApplyParseGuard(settleResearchExternalCastCore(cast, reports, revisions, resolved), reports)
}

// ---- Loader: bounded point reads and attribution ----

type researchExternalStoryKey struct {
	ownerID    string
	computerID string
	doc        string
}

type researchExternalStoryState struct {
	running      bool
	pending      bool
	pendingRunID string
}

func (rt *Runtime) researchExternalEnsureLocked() {
	if rt.researchExternalStories == nil {
		rt.researchExternalStories = map[researchExternalStoryKey]*researchExternalStoryState{}
	}
	if rt.researchExternalCond == nil {
		rt.researchExternalCond = sync.NewCond(&rt.researchExternalMu)
	}
}

// ScheduleResearchExternalScore evaluates one story's open Research Casts
// after a Texture commit, off the commit path. One evaluation runs at a time
// per story; further commits while one runs coalesce into a single rerun. It
// returns at once and never waits on the job, takes its lock or fails with it.
// If the last evaluation of a story is lost (crash, Stop, timeout), state is
// derived from durable data, so the next commit covers it.
func (rt *Runtime) ScheduleResearchExternalScore(ownerID, computerID, doc, runID string) {
	if rt == nil || rt.store == nil {
		return
	}
	ownerID, computerID, doc = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(doc)
	runID = strings.TrimSpace(runID)
	if ownerID == "" || computerID == "" || doc == "" {
		return
	}
	key := researchExternalStoryKey{ownerID: ownerID, computerID: computerID, doc: doc}
	rt.researchExternalMu.Lock()
	if rt.researchExternalStopping {
		rt.researchExternalMu.Unlock()
		return
	}
	rt.researchExternalEnsureLocked()
	stopCh := rt.researchExternalStopChannelLocked()
	if st := rt.researchExternalStories[key]; st != nil && st.running {
		st.pending = true
		st.pendingRunID = runID
		rt.researchExternalMu.Unlock()
		return
	}
	st := &researchExternalStoryState{running: true}
	rt.researchExternalStories[key] = st
	rt.researchExternalActive++
	rt.researchExternalMu.Unlock()
	go rt.runResearchExternalStory(key, st, runID, stopCh)
}

func (rt *Runtime) runResearchExternalStory(key researchExternalStoryKey, st *researchExternalStoryState, runID string, stopCh chan struct{}) {
	workerCtx, cancelWorker := context.WithCancel(context.Background())
	workerDone := make(chan struct{})
	go func() {
		select {
		case <-stopCh:
			cancelWorker()
		case <-workerDone:
		}
	}()
	defer func() {
		cancelWorker()
		close(workerDone)
		rt.researchExternalMu.Lock()
		if rt.researchExternalStories[key] == st {
			delete(rt.researchExternalStories, key)
		}
		rt.researchExternalActive--
		if rt.researchExternalCond != nil {
			rt.researchExternalCond.Broadcast()
		}
		rt.researchExternalMu.Unlock()
	}()
	for {
		rt.researchExternalMu.Lock()
		if rt.researchExternalStopping {
			st.pending = false
			rt.researchExternalMu.Unlock()
			return
		}
		rt.researchExternalMu.Unlock()

		rt.runResearchExternalEvaluation(workerCtx, key, runID)

		rt.researchExternalMu.Lock()
		if rt.researchExternalStopping {
			st.pending = false
			rt.researchExternalMu.Unlock()
			return
		}
		if st.pending {
			// Coalesce every commit that landed during the evaluation into
			// this one rerun, carrying the newest trigger run id for logs.
			runID = st.pendingRunID
			st.pending = false
			rt.researchExternalMu.Unlock()
			continue
		}
		if rt.researchExternalStories[key] == st {
			delete(rt.researchExternalStories, key)
		}
		st.running = false
		rt.researchExternalMu.Unlock()
		return
	}
}

func (rt *Runtime) runResearchExternalEvaluation(parentCtx context.Context, key researchExternalStoryKey, runID string) {
	ctx, cancel := context.WithTimeout(parentCtx, researchExternalSettleTimeout)
	defer cancel()
	defer func() {
		if p := recover(); p != nil {
			log.Printf("research external score: story=%s run=%s: panic", key.doc, runID)
		}
	}()
	if parentCtx.Err() != nil {
		log.Printf("research external score: story=%s run=%s: %v", key.doc, runID, parentCtx.Err())
		return
	}
	if rt.researchExternalRunHook != nil {
		rt.researchExternalRunHook(ctx, key.doc)
	}
	err := rt.settleResearchExternalStory(ctx, key.ownerID, key.computerID, key.doc, runID)
	if err != nil || ctx.Err() != nil {
		if ctx.Err() != nil && (err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
			err = ctx.Err()
		}
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			log.Printf("research external score: story=%s run=%s: %v", key.doc, runID, err)
		}
	}
}

// WaitResearchExternalScores waits for evaluations scheduled so far. It uses
// the active-evaluation count and condition, never a WaitGroup Add racing Wait.
func (rt *Runtime) WaitResearchExternalScores() {
	if rt == nil {
		return
	}
	rt.researchExternalMu.Lock()
	rt.researchExternalEnsureLocked()
	for rt.researchExternalActive > 0 {
		rt.researchExternalCond.Wait()
	}
	rt.researchExternalMu.Unlock()
}

func (rt *Runtime) researchExternalStopChannelLocked() chan struct{} {
	if rt.researchExternalStopCh == nil {
		rt.researchExternalStopCh = make(chan struct{})
	}
	return rt.researchExternalStopCh
}

func (rt *Runtime) beginStopResearchExternalScores() {
	if rt == nil {
		return
	}
	rt.researchExternalMu.Lock()
	if !rt.researchExternalStopping {
		rt.researchExternalStopping = true
		close(rt.researchExternalStopChannelLocked())
		if rt.researchExternalCond != nil {
			rt.researchExternalCond.Broadcast()
		}
	}
	rt.researchExternalMu.Unlock()
}

func (rt *Runtime) stopResearchExternalScores() {
	if rt == nil {
		return
	}
	rt.beginStopResearchExternalScores()
	// Wait for every in-flight evaluation to leave before Stop returns, so no
	// worker can touch the store after it is closed. Each evaluation is capped
	// by researchExternalSettleTimeout and its context is cancelled above.
	rt.WaitResearchExternalScores()
}

func (rt *Runtime) researchExternalInboxWindow(ctx context.Context, ownerID, computerID, inbox string) ([]types.CommitmentRecord, bool, error) {
	window := int64(researchExternalInboxWindow)
	if window <= 0 {
		window = 256
	}
	head, err := rt.store.InboxHead(ctx, ownerID, computerID, inbox)
	if err != nil {
		return nil, false, err
	}
	if head <= 0 {
		return nil, false, nil
	}
	after := head - window
	full := false
	if after > 0 {
		full = true
	} else {
		after = 0
	}
	recs, err := rt.store.ListInboxRecords(ctx, ownerID, computerID, inbox, after, head)
	if err != nil {
		return nil, false, err
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].InboxSeq < recs[j].InboxSeq })
	return recs, full, nil
}

type researchExternalStoryReader struct {
	rt             *Runtime
	ownerID        string
	computerID     string
	doc            string
	lifecycle      bool
	lifecycleKnown bool
	headKnown      bool
	headID         string
	cache          map[string]types.Revision
}

func (r *researchExternalStoryReader) loadHead(ctx context.Context) (string, error) {
	if r.headKnown {
		return r.headID, nil
	}
	docCtx := withKindReader(ctx, "choir.texture_document")
	docRec, err := r.rt.store.GetLifecycleDocument(docCtx, r.ownerID, r.computerID, r.doc)
	if err == nil {
		r.lifecycle = true
		r.lifecycleKnown = true
		r.headKnown = true
		r.headID = strings.TrimSpace(docRec.CurrentRevisionID)
		return r.headID, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	legacy, err := r.rt.store.GetDocument(docCtx, r.doc, r.ownerID)
	if err != nil {
		return "", err
	}
	r.lifecycle = false
	r.lifecycleKnown = true
	r.headKnown = true
	r.headID = strings.TrimSpace(legacy.CurrentRevisionID)
	return r.headID, nil
}

func (r *researchExternalStoryReader) loadRevision(ctx context.Context, revisionID string) (types.Revision, error) {
	if rev, ok := r.cache[revisionID]; ok {
		return rev, nil
	}
	revCtx := withKindReader(ctx, "choir.texture_revision")
	var rev types.Revision
	var err error
	if r.lifecycle {
		rev, err = r.rt.store.GetLifecycleRevision(revCtx, r.ownerID, r.computerID, revisionID)
	} else {
		rev, err = r.rt.store.GetRevision(revCtx, revisionID, r.ownerID)
	}
	if err != nil {
		return types.Revision{}, err
	}
	if r.cache == nil {
		r.cache = map[string]types.Revision{}
	}
	r.cache[revisionID] = rev
	return rev, nil
}

// walkRevisions walks parent pointers from the story head by point reads,
// stopping at the first revision committed at or before firstReportAt or the
// root, up to researchExternalMaxRevisionWalk revisions. It returns revisions
// in oldest-first chain order (baseline first), complete=false when the cap
// was hit before the stop.
func (r *researchExternalStoryReader) walkRevisions(ctx context.Context, firstReportAt time.Time) ([]types.Revision, bool, error) {
	headID, err := r.loadHead(ctx)
	if err != nil {
		return nil, false, err
	}
	if headID == "" {
		return nil, true, nil
	}
	var chain []types.Revision
	cur := headID
	for count := 0; count < researchExternalMaxRevisionWalk; count++ {
		rev, err := r.loadRevision(ctx, cur)
		if err != nil {
			return nil, false, err
		}
		chain = append(chain, rev)
		parent := strings.TrimSpace(rev.ParentRevisionID)
		if parent == "" || !rev.CreatedAt.After(firstReportAt) {
			for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
				chain[i], chain[j] = chain[j], chain[i]
			}
			return chain, true, nil
		}
		if count == researchExternalMaxRevisionWalk-1 {
			return nil, false, nil
		}
		cur = parent
	}
	return nil, false, nil
}

func researchExternalRecordTime(rec types.CommitmentRecord) (time.Time, bool) {
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(rec.Provenance.CommittedAt))
	return at, err == nil
}

func researchExternalRevisionSources(rev types.Revision) ([]researchExternalSource, error) {
	captures, uris, err := texturewrite.CitedSourceKeys(rev)
	if err != nil {
		return nil, err
	}
	out := make([]researchExternalSource, 0, len(captures)+len(uris))
	for _, id := range captures {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, researchExternalSource{CaptureID: id})
		}
	}
	for _, uri := range uris {
		if uri = strings.TrimSpace(uri); uri != "" {
			out = append(out, researchExternalSource{URI: uri})
		}
	}
	return out, nil
}

func researchExternalRevisionHostWritten(rev types.Revision) bool {
	raw := strings.TrimSpace(string(rev.Metadata))
	if raw == "" || raw == "null" {
		return false
	}
	var meta map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &meta) != nil {
		return false
	}
	_, ok := meta["texture_evidence_embed"]
	return ok
}

type researchExternalResolver struct {
	rt         *Runtime
	ctx        context.Context
	doc        string
	runID      string
	urls       map[string]string
	unresolved map[string]bool
	attempted  map[string]bool
}

func newResearchExternalResolver(rt *Runtime, ctx context.Context, doc, runID string) *researchExternalResolver {
	return &researchExternalResolver{
		rt: rt, ctx: ctx, doc: doc, runID: runID,
		urls: map[string]string{}, unresolved: map[string]bool{}, attempted: map[string]bool{},
	}
}

func (res *researchExternalResolver) resolve(captureID string) error {
	captureID = strings.TrimSpace(captureID)
	if captureID == "" || res.attempted[captureID] {
		return nil
	}
	res.attempted[captureID] = true
	if res.rt.researchDeps == nil || res.rt.researchDeps.Captures == nil {
		res.urls[captureID] = ""
		return nil
	}
	callCtx, cancel := context.WithTimeout(res.ctx, eventPeerMetaTimeout)
	defer cancel()
	raw, err := res.rt.researchDeps.Captures.ReadCapture(callCtx, captureID, 0, eventPeerLeadReadChars)
	if res.ctx.Err() != nil {
		return res.ctx.Err()
	}
	if err != nil || len(raw) == 0 {
		if err != nil {
			researchExternalLogError(res.doc, res.runID, fmt.Errorf("capture lookup failed or timed out: %w", err))
		}
		res.unresolved[captureID] = true
		return nil
	}
	var got struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		researchExternalLogError(res.doc, res.runID, fmt.Errorf("capture lookup decode: %w", err))
		res.unresolved[captureID] = true
		return nil
	}
	res.urls[captureID] = sources.NormalizeURL(strings.TrimSpace(got.URL))
	return nil
}

func (res *researchExternalResolver) resolvedKeys() researchExternalResolvedKeys {
	return researchExternalResolvedKeys{URLs: res.urls, Unresolved: res.unresolved}
}

func researchExternalRawMatches(a, b []researchExternalSource) bool {
	empty := researchExternalResolvedKeys{}
	return empty.keySet(a).definiteMatch(empty.keySet(b))
}

// researchExternalCapturesToResolve picks capture ids whose URLs are needed:
// only Report sources and sources of revisions after the Report (and their
// comparison counterparts) where capture ids and explicit URIs alone do not
// match.
func researchExternalCapturesToResolve(reports []researchExternalReport, revisions []researchExternalRevision, castCaps []string) map[string]bool {
	needed := map[string]bool{}
	add := func(groups ...[]researchExternalSource) {
		for _, group := range groups {
			for _, src := range group {
				if cid := strings.TrimSpace(src.CaptureID); cid != "" {
					needed[cid] = true
				}
			}
		}
	}
	var reportSrcs []researchExternalSource
	for _, rep := range reports {
		if !rep.PacketParsed {
			continue
		}
		for _, src := range rep.Sources {
			reportSrcs = append(reportSrcs, src)
		}
	}
	if len(reportSrcs) == 0 {
		return needed
	}
	castSrcs := make([]researchExternalSource, 0, len(castCaps))
	for _, c := range castCaps {
		castSrcs = append(castSrcs, researchExternalSource{CaptureID: c})
	}
	var baseSrcs []researchExternalSource
	if len(revisions) > 0 {
		baseSrcs = revisions[0].Sources
	}
	for _, rs := range reportSrcs {
		single := []researchExternalSource{rs}
		if !researchExternalRawMatches(single, baseSrcs) {
			add(single, baseSrcs)
		}
		if !researchExternalRawMatches(single, castSrcs) {
			add(single, castSrcs)
		}
		for i := 1; i < len(revisions); i++ {
			if !researchExternalRawMatches(single, revisions[i].Sources) {
				add(single, revisions[i].Sources)
			}
			if !researchExternalRawMatches(single, revisions[i].ParentSources) {
				add(single, revisions[i].ParentSources)
			}
		}
	}
	for i := 1; i < len(revisions); i++ {
		for _, rs := range revisions[i].Sources {
			single := []researchExternalSource{rs}
			if !researchExternalRawMatches(single, revisions[i].ParentSources) {
				add(single, revisions[i].ParentSources)
			}
		}
	}
	return needed
}

func researchExternalReportFromRecord(rec types.CommitmentRecord) researchExternalReport {
	info := researchExternalReport{
		ID:    strings.TrimSpace(rec.RecordID),
		Final: rec.Final,
	}
	if at, ok := researchExternalRecordTime(rec); ok {
		info.CommittedAt, info.TimeOK = at, true
	}
	raw := strings.TrimSpace(rec.Prediction.Hypothesis)
	if raw != "" {
		var packet types.SourcePacket
		if err := json.Unmarshal([]byte(raw), &packet); err == nil {
			info.PacketParsed = true
			info.Claims = len(packet.Claims)
			for _, src := range packet.Sources {
				info.Sources = append(info.Sources, researchExternalSource{
					CaptureID: strings.TrimSpace(src.Target.CaptureID),
					URI:       strings.TrimSpace(src.Target.URI),
				})
			}
		}
	}
	return info
}

func castIDFromReportSelfParent(doc, parentID string) string {
	prefix := "learning:research-gap:" + strings.TrimSpace(doc) + ":"
	const suffix = ":forecast"
	parentID = strings.TrimSpace(parentID)
	if !strings.HasPrefix(parentID, prefix) || !strings.HasSuffix(parentID, suffix) {
		return ""
	}
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(parentID, prefix), suffix))
}

func (rt *Runtime) researchExternalReportCastLink(ctx context.Context, ownerID, computerID, doc string, rec types.CommitmentRecord) (string, error) {
	if p := strings.TrimSpace(rec.ParentID); p != "" {
		if cid := castIDFromReportSelfParent(doc, p); cid != "" {
			return cid, nil
		}
		return p, nil
	}
	selfKey := learningRecordID("research-outcome:"+doc+":"+strings.TrimSpace(rec.RecordID), types.LearningStrokeOutcome)
	selfRec, err := rt.store.GetCommitmentRecord(ctx, ownerID, computerID, selfKey)
	if err != nil {
		return "", err
	}
	if selfRec != nil && selfRec.Learning != nil {
		if cid := castIDFromReportSelfParent(doc, selfRec.Learning.ParentID); cid != "" {
			return cid, nil
		}
	}
	return "", nil
}

type researchExternalOpenCast struct {
	record   types.CommitmentRecord
	id       string
	at       time.Time
	timeOK   bool
	captures []string
}

func researchExternalLogError(doc, runID string, err error) {
	log.Printf("research external score: story=%s run=%s: %v", doc, runID, err)
}

// settleResearchExternalStory derives and appends the terminal external
// outcome of every open Research Cast in one story's recent inbox windows.
func (rt *Runtime) settleResearchExternalStory(ctx context.Context, ownerID, computerID, doc, runID string) error {
	if rt == nil || rt.store == nil {
		return fmt.Errorf("research external score: runtime store unavailable")
	}
	ownerID, computerID, doc = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(doc)
	if ownerID == "" || computerID == "" || doc == "" {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	textureInbox := deskmanifest.DocumentInbox(doc)
	researchInbox := deskmanifest.ResearchInbox(doc)
	castRecs, castsWindowFull, err := rt.researchExternalInboxWindow(ctx, ownerID, computerID, researchInbox)
	if err != nil {
		return fmt.Errorf("research external score: story casts: %w", err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var casts []types.CommitmentRecord
	castByID := map[string]types.CommitmentRecord{}
	castsByRound := map[string][]types.CommitmentRecord{}
	for _, rec := range castRecs {
		if !rec.IsCast() || rec.Inbox != researchInbox || rec.SenderInbox != textureInbox {
			continue
		}
		casts = append(casts, rec)
		castByID[rec.RecordID] = rec
		key := rec.ConversationID + "\x00" + fmt.Sprint(rec.Round)
		castsByRound[key] = append(castsByRound[key], rec)
	}
	if len(casts) == 0 {
		return nil
	}
	var openCasts []researchExternalOpenCast
	openCastIDs := map[string]bool{}
	for _, cast := range casts {
		terminalID := learningRecordID(researchExternalDecisionID(doc, cast.RecordID), types.LearningStrokeOutcome)
		existing, err := rt.store.GetCommitmentRecord(ctx, ownerID, computerID, terminalID)
		if err != nil {
			return fmt.Errorf("research external score: terminal record %s: %w", terminalID, err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if existing != nil && existing.Learning != nil && isResearchExternalRecord(*existing.Learning) {
			continue
		}
		at, ok := researchExternalRecordTime(cast)
		var captures []string
		if cast.Cast != nil {
			captures = append(captures, cast.Cast.Captures...)
		}
		openCasts = append(openCasts, researchExternalOpenCast{record: cast, id: cast.RecordID, at: at, timeOK: ok, captures: captures})
		openCastIDs[cast.RecordID] = true
	}
	if len(openCasts) == 0 {
		return nil
	}

	reportRecs, reportsWindowFull, err := rt.researchExternalInboxWindow(ctx, ownerID, computerID, textureInbox)
	if err != nil {
		return fmt.Errorf("research external score: story reports: %w", err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var oldestTextureAt time.Time
	oldestTextureTimeOK := false
	if len(reportRecs) > 0 {
		oldestTextureAt, oldestTextureTimeOK = researchExternalRecordTime(reportRecs[0])
	}
	reportsByCast := map[string][]researchExternalReport{}
	for _, rec := range reportRecs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if rec.Report == nil || rec.Inbox != textureInbox || rec.SenderInbox != researchInbox {
			continue
		}
		reportID := strings.TrimSpace(rec.RecordID)
		if reportID == "" {
			continue
		}
		link, err := rt.researchExternalReportCastLink(ctx, ownerID, computerID, doc, rec)
		if err != nil {
			return fmt.Errorf("research external score: report %s link: %w", reportID, err)
		}
		castID := ""
		if link != "" {
			// R7: explicit parent link wins, even if that Cast is outside the
			// window; the Report belongs to no other Cast.
			castID = link
		} else if !castsWindowFull {
			key := rec.ConversationID + "\x00" + fmt.Sprint(rec.Round)
			if list := castsByRound[key]; len(list) == 1 {
				castID = list[0].RecordID
			}
		}
		if castID == "" || !openCastIDs[castID] {
			continue
		}
		reportsByCast[castID] = append(reportsByCast[castID], researchExternalReportFromRecord(rec))
	}

	reader := &researchExternalStoryReader{rt: rt, ownerID: ownerID, computerID: computerID, doc: doc}
	resolver := newResearchExternalResolver(rt, ctx, doc, runID)
	for _, cast := range openCasts {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		reports := reportsByCast[cast.id]
		if len(reports) == 0 {
			continue
		}
		if reportsWindowFull {
			// R8: a full texture window may hide an earlier Report of a Cast
			// committed at or before the oldest visible record. Open.
			if !oldestTextureTimeOK || !cast.timeOK || !cast.at.After(oldestTextureAt) {
				continue
			}
		}
		firstReportAt := reports[0].CommittedAt
		reportsTimeOK := true
		for _, rep := range reports {
			if !rep.TimeOK {
				reportsTimeOK = false
				break
			}
			if rep.CommittedAt.Before(firstReportAt) {
				firstReportAt = rep.CommittedAt
			}
		}
		if !reportsTimeOK {
			continue
		}
		chain, complete, err := reader.walkRevisions(ctx, firstReportAt)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			researchExternalLogError(doc, runID, fmt.Errorf("story revisions: %w", err))
			continue
		}
		if !complete {
			continue
		}
		revData := make([]researchExternalRevision, 0, len(chain))
		decodeOK := true
		for i, rev := range chain {
			srcs, err := researchExternalRevisionSources(rev)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				researchExternalLogError(doc, runID, fmt.Errorf("revision %s sources: %w", rev.RevisionID, err))
				decodeOK = false
				break
			}
			rd := researchExternalRevision{
				ID: rev.RevisionID, ParentID: rev.ParentRevisionID,
				AuthorKind: rev.AuthorKind, HostWritten: researchExternalRevisionHostWritten(rev),
				CreatedAt: rev.CreatedAt, Sources: srcs,
				// Neither a revision nor its run durably records what the
				// frame had read today, so FrameReadKnown stays false and the
				// count starts from the second later ordinary revision (R5).
			}
			if i > 0 {
				rd.ParentSources = revData[i-1].Sources
			}
			revData = append(revData, rd)
		}
		if !decodeOK {
			continue
		}
		needed := researchExternalCapturesToResolve(reports, revData, cast.captures)
		resolveOK := true
		for id := range needed {
			if err := resolver.resolve(id); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				researchExternalLogError(doc, runID, fmt.Errorf("capture lookup: %w", err))
				resolveOK = false
				break
			}
		}
		if !resolveOK {
			continue
		}
		settlement := settleResearchExternalCast(
			researchExternalCast{ID: cast.id, Captures: cast.captures},
			reports, revData, resolver.resolvedKeys(),
		)
		if settlement.Verdict == researchExternalOpen {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		forecastKey := learningRecordID(researchGapDecisionID(doc, cast.id), types.LearningStrokeForecast)
		forecastRec, err := rt.store.GetCommitmentRecord(ctx, ownerID, computerID, forecastKey)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			researchExternalLogError(doc, runID, fmt.Errorf("forecast %s: %w", forecastKey, err))
			continue
		}
		var forecast *LearningForecast
		forecastMissing := true
		if forecastRec != nil && forecastRec.Learning != nil && forecastRec.Learning.Forecast != nil {
			lf := *forecastRec.Learning.Forecast
			forecast = &lf
			forecastMissing = false
		}
		summary := "Texture's revisions did not cite a new source from the Report"
		if settlement.Verdict == researchExternalUsed {
			summary = "Texture's revision cited " + intWord(len(settlement.Evidence)) + " new source(s) from the Report"
		}
		rec := LearningRecord{
			Version:      types.LearningVersion,
			DecisionID:   researchExternalDecisionID(doc, cast.id),
			ParentID:     forecastKey,
			Stroke:       types.LearningStrokeOutcome,
			Desk:         deskmanifest.DocumentCustodianName(),
			SubjectRef:   "story:" + doc,
			Action:       "cast_research",
			PolicyRev:    captureRouterPolicyRev,
			EvidenceRefs: settlement.Evidence,
			Forecast:     forecast,
			Outcome: &LearningOutcome{
				Verdict:         settlement.Verdict,
				Success:         settlement.Verdict == researchExternalUsed,
				NewClaims:       settlement.NewClaims,
				NewOrigins:      settlement.NewOrigins,
				SelfVerdict:     settlement.SelfVerdict,
				ForecastMissing: forecastMissing,
				StoryDoc:        doc,
				Summary:         summary,
			},
		}
		if err := rt.appendLearningRecord(ctx, ownerID, computerID, rec); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
	}
	return nil
}
