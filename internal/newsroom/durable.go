package newsroom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/editorial"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

const (
	// DurableStateSchema names the engine checkpoint carried inside an ordinary
	// learning record (types.LearningRecord.DeskTrajectory).
	DurableStateSchema = "choir.newsroom-durable-state.v1"
	// DurableTrajectorySchema names a desk/front trajectory snapshot record.
	DurableTrajectorySchema = "choir.newsroom-durable-trajectory.v1"

	durableLearningSender = "system:newsroom"
	durablePolicyRev      = "newsroom.durable.v1"
)

// DurableOptions configures the real guest-store adapter. GuestStorePath is a
// disposable or persisted internal/store workspace path (state.db lives at
// store.StateDBPath(GuestStorePath)); ProjectionPath is the local editorial
// projection SQLite path. Fresh requires creating a new store.
type DurableOptions struct {
	GuestStorePath string
	ProjectionPath string
	Fresh          bool
	Research       ResearchExecutor
	hooks          *durableHooks
}

// ResearchEvidence is one durable capture available to the research desk.
type ResearchEvidence struct {
	CaptureID   string
	Publisher   string
	URL         string
	Title       string
	Body        string
	Entities    []string
	DeliveredAt time.Time
	AvailableAt time.Time
}

// ResearchInput is the coalesced question and the evidence held in guest
// storage at the time a research run is opened.
type ResearchInput struct {
	QuestionKey string
	Question    string
	Requests    []ResearchRequest
	Evidence    []ResearchEvidence
}

// ResearchResult is the research desk outcome. Pending leaves a durable open
// obligation; a completed result is returned through attributed reports.
type ResearchResult struct {
	Pending            bool
	Answer             string
	Sufficient         bool
	EvidenceCaptureIDs []string
	EvidenceSource     string
}

// ResearchExecutor is the deterministic/offline research boundary. Production
// model-driven research would implement this elsewhere; this package never
// makes a provider or network call.
type ResearchExecutor interface {
	Execute(ctx context.Context, in ResearchInput) (ResearchResult, error)
}

// EvidenceResearchExecutor derives an answer from durable guest captures and
// never reads Scenario.Research fixture answers. Questions with no matching
// capture evidence remain pending (an open obligation).
type EvidenceResearchExecutor struct{}

func (EvidenceResearchExecutor) Execute(_ context.Context, in ResearchInput) (ResearchResult, error) {
	q := tokenSet(in.QuestionKey + " " + in.Question)
	type scored struct {
		ev      ResearchEvidence
		overlap int
	}
	var matches []scored
	for _, ev := range in.Evidence {
		text := ev.Title + " " + ev.Body + " " + strings.Join(ev.Entities, " ")
		toks := tokenSet(text)
		overlap := 0
		for tok := range q {
			if toks[tok] {
				overlap++
			}
		}
		if overlap > 0 {
			matches = append(matches, scored{ev: ev, overlap: overlap})
		}
	}
	if len(matches) == 0 {
		return ResearchResult{Pending: true}, nil
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].overlap != matches[j].overlap {
			return matches[i].overlap > matches[j].overlap
		}
		return matches[i].ev.CaptureID < matches[j].ev.CaptureID
	})
	best := matches[0]
	answer := strings.TrimSpace(best.ev.Title)
	if body := strings.TrimSpace(best.ev.Body); body != "" {
		if answer != "" {
			answer += " — " + body
		} else {
			answer = body
		}
	}
	source := strings.TrimSpace(best.ev.Publisher)
	if strings.TrimSpace(best.ev.URL) != "" {
		if source != "" {
			source += " "
		}
		source += best.ev.URL
	}
	return ResearchResult{
		Answer:             answer,
		Sufficient:         answer != "",
		EvidenceCaptureIDs: []string{best.ev.CaptureID},
		EvidenceSource:     source,
	}, nil
}

type durableRuntime struct {
	executor       ResearchExecutor
	hooks          *durableHooks
	realWM         *worldmachine.Store
	tx             *choirstore.GuestTx
	prevEngine     *durableEngineSnapshot
	prevDesks      map[string]*durableDeskSnapshot
	prevFront      *durableFrontSnapshot
	batchProjStart int
	active         bool
}

func (e *Engine) researchExecutor() ResearchExecutor {
	if e != nil && e.durable != nil && e.durable.executor != nil {
		return e.durable.executor
	}
	return EvidenceResearchExecutor{}
}

func durableCtx(ctx context.Context) context.Context {
	return objectgraph.WithWriter(objectgraph.WithReader(ctx, objectgraph.WriterKernel), objectgraph.WriterKernel)
}

func openGuestStore(path string, fresh bool) (*choirstore.Store, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, fmt.Errorf("durable newsroom: GuestStorePath is required")
	}
	if fresh {
		return choirstore.OpenFresh(path)
	}
	if _, err := os.Stat(choirstore.StateDBPath(path)); errors.Is(err, os.ErrNotExist) {
		return choirstore.OpenFresh(path)
	} else if err != nil {
		return nil, fmt.Errorf("durable newsroom: stat guest store: %w", err)
	}
	return choirstore.Open(path)
}

func (e *Engine) scenarioCoreDigest() string {
	// Durable casts use question text. The executor ignores scripted answers.
	// Validated keys are unique and JSON orders them independently of input order.
	questions := make(map[string]string, len(e.sc.Research))
	for _, fixture := range e.sc.Research {
		questions[fixture.QuestionKey] = fixture.Question
	}
	core := struct {
		Schema                 string                          `json:"schema"`
		OwnerID                string                          `json:"owner_id"`
		ComputerID             string                          `json:"computer_id"`
		Epoch                  string                          `json:"epoch"`
		Name                   string                          `json:"name"`
		Start                  time.Time                       `json:"start"`
		ProminenceGraceSeconds int                             `json:"prominence_grace_seconds"`
		Beats                  []worldmachine.NewsroomBeatSpec `json:"beats"`
		Policies               []BeatPolicy                    `json:"policies,omitempty"`
		Questions              map[string]string               `json:"questions,omitempty"`
	}{
		e.sc.Schema, e.sc.OwnerID, e.sc.ComputerID, e.sc.Epoch, e.sc.Name, e.sc.Start,
		e.sc.ProminenceGraceSeconds, e.sc.Beats, e.sc.Policies, questions,
	}
	return shaHex(mustJSON(core))
}

func deskTrajectoryID(ownerID, computerID, deskID string) string {
	return "newsroom:" + strings.TrimSpace(computerID) + ":" + strings.TrimSpace(deskID)
}

func newDurableEngineScaffold(sc Scenario, opts DurableOptions, wm *worldmachine.Store, proj *editorial.Projection, cur editorial.Cursor, guest *choirstore.Store) *Engine {
	e := &Engine{
		sc:                 sc,
		opts:               RunOptions{ProjectionPath: opts.ProjectionPath},
		wm:                 wm,
		proj:               proj,
		projPath:           opts.ProjectionPath,
		projEpoch:          sc.Epoch,
		projCursor:         cur,
		emitted:            map[string]string{},
		desks:              map[string]*deskState{},
		incidents:          map[string]*incidentState{},
		captures:           map[string]*captureState{},
		sourceKeys:         map[string]string{},
		predictions:        map[string]*PredictionRecord{},
		research:           map[string]*ResearchRun{},
		publications:       map[string]*PublicationRecord{},
		storiesByDoc:       map[string]*PublicationRecord{},
		storyByIncident:    map[string]*PublicationRecord{},
		prominenceByEvent:  map[string]prominenceEntry{},
		nominationByID:     map[string]NominationRecord{},
		front:              newFrontState(),
		openObligations:    map[string]Obligation{},
		lessonSeen:         map[string]bool{},
		processedIDs:       map[string]bool{},
		batchDigests:       map[string]string{},
		commitmentIDs:      map[string]bool{},
		interruptedBatches: map[string]InterruptedBatchRecord{},
		guest:              guest,
		durable:            &durableRuntime{executor: opts.Research, hooks: opts.hooks, realWM: wm, prevDesks: map[string]*durableDeskSnapshot{}},
	}
	policies := map[string]BeatPolicy{}
	for _, p := range sc.Policies {
		policies[p.Slug] = p
	}
	for _, spec := range sc.Beats {
		slug, err := worldmachine.NormalizeBeatSlug(spec.Slug)
		if err != nil {
			continue
		}
		pol, ok := policies[slug]
		if !ok {
			pol = BeatPolicy{Slug: slug, CorroborationMinutes: 60, FollowupMinutes: 360}
		}
		id := worldmachine.NewsroomBeatEntityID(slug)
		topics := map[string]bool{}
		for _, ent := range spec.TopicEntities {
			topics[ent] = true
		}
		d := &deskState{
			id: id, slug: slug, label: spec.Label, policy: pol,
			topicEntities: topics, incidents: map[string]*incidentState{},
		}
		e.desks[id] = d
		e.deskOrder = append(e.deskOrder, id)
	}
	return e
}

// OpenDurable opens (or creates) the durable K27 engine backed by a real guest
// store and a persisted worldmachine/editorial projection. On reopen it reads
// the latest checkpoint and trajectory delta chain; it never replays processed
// scenario batches. Persisted open obligations and uncommitted batch intents
// are closed as interrupted by a restart once and never resumed.
func OpenDurable(ctx context.Context, sc Scenario, opts DurableOptions) (*Engine, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sc, err := normalizeScenario(sc)
	if err != nil {
		return nil, err
	}
	opts.GuestStorePath = strings.TrimSpace(opts.GuestStorePath)
	if opts.GuestStorePath == "" {
		return nil, fmt.Errorf("durable newsroom: GuestStorePath is required")
	}
	if strings.TrimSpace(opts.ProjectionPath) == "" {
		opts.ProjectionPath = filepath.Join(filepath.Dir(opts.GuestStorePath), "editorial.db")
	}
	projPath, err := normalizeDurableProjectionPath(opts.ProjectionPath)
	if err != nil {
		return nil, err
	}
	opts.ProjectionPath = projPath
	if opts.Fresh {
		if err := checkFreshProjectionAbsent(opts.ProjectionPath); err != nil {
			return nil, err
		}
	}
	guest, err := openGuestStore(opts.GuestStorePath, opts.Fresh)
	if err != nil {
		return nil, err
	}
	cleanup := func(err error) (*Engine, error) {
		_ = guest.Close()
		return nil, err
	}
	realWM := guest.WorldMachine(sc.OwnerID, sc.ComputerID)
	frontTID := deskTrajectoryID(sc.OwnerID, sc.ComputerID, worldmachine.NewsroomFrontEntityID)
	traj, err := guest.GetTrajectory(ctx, sc.OwnerID, frontTID)
	if errors.Is(err, choirstore.ErrNotFound) {
		if err := verifyGuestFreshForScope(ctx, guest, sc); err != nil {
			return cleanup(err)
		}
		if err := reserveFreshProjectionPath(opts.ProjectionPath); err != nil {
			return cleanup(err)
		}
		proj, err := editorial.Open(opts.ProjectionPath)
		if err != nil {
			_ = os.Remove(opts.ProjectionPath)
			return cleanup(fmt.Errorf("open editorial projection: %w", err))
		}
		closeFreshProj := func(err error) (*Engine, error) {
			_ = proj.Close()
			return cleanup(err)
		}
		cur, err := verifyFreshProjectionEmpty(ctx, proj)
		if err != nil {
			return closeFreshProj(err)
		}
		e := newDurableEngineScaffold(sc, opts, realWM, proj, cur, guest)
		if err := proj.BindScope(ctx, e.scenarioCoreDigest()); err != nil {
			return closeFreshProj(err)
		}
		return e.bootstrapDurableFresh(ctx)
	}
	if err != nil {
		return cleanup(fmt.Errorf("load front trajectory: %w", err))
	}
	if opts.Fresh {
		return cleanup(fmt.Errorf("durable newsroom: fresh bootstrap refused because front trajectory %s already exists", frontTID))
	}
	proj, err := editorial.Open(opts.ProjectionPath)
	if err != nil {
		return cleanup(fmt.Errorf("open editorial projection: %w", err))
	}
	closeProj := func(err error) (*Engine, error) {
		_ = proj.Close()
		return cleanup(err)
	}
	cur, err := proj.Cursor(ctx)
	if err != nil {
		return closeProj(fmt.Errorf("read projection cursor: %w", err))
	}
	e := newDurableEngineScaffold(sc, opts, realWM, proj, cur, guest)
	if err := proj.BindScope(ctx, e.scenarioCoreDigest()); err != nil {
		return closeProj(err)
	}
	frontMeta, err := verifyDurableTrajectoryRecord(
		traj, sc.OwnerID, sc.ComputerID, worldmachine.NewsroomFrontEntityID, deskmanifest.Front, "front", "", 0, -1, nil,
	)
	if err != nil {
		return closeProj(fmt.Errorf("verify front trajectory %s: %w", frontTID, err))
	}
	saved, tailJournal, anchorCursor, engineBaseVer, _, _, _, err := loadEngineCheckpointChainAnchored(ctx, guest, sc.OwnerID, sc.ComputerID, frontMeta)
	if err != nil {
		return closeProj(err)
	}
	if saved.ScenarioCoreDigest != e.scenarioCoreDigest() {
		return closeProj(fmt.Errorf("durable newsroom checkpoint scope mismatch: %w", editorial.ErrScopeMismatch))
	}
	anchorSpec := frontMeta.anchorSpec()
	if _, err := verifyDurableTrajectoryRecord(
		traj, sc.OwnerID, sc.ComputerID, worldmachine.NewsroomFrontEntityID, deskmanifest.Front, "front", frontMeta.engineRecID, saved.PersistVersion, saved.ProcessedBatches, &anchorSpec,
	); err != nil {
		return closeProj(fmt.Errorf("verify front trajectory %s against engine checkpoint: %w", frontTID, err))
	}
	cur, err = reconcileEditorialJournalBounded(ctx, proj, guest, sc.OwnerID, sc.ComputerID, sc.Epoch, tailJournal, anchorCursor, engineBaseVer, saved.ProjectionCursor)
	if err != nil {
		return closeProj(err)
	}
	if err := e.restoreEngineSnapshot(saved); err != nil {
		return closeProj(err)
	}
	e.projCursor = cur
	e.projEvents = nil
	// Restore distinct front trajectory state.
	frontSnap, _, err := loadFrontSnapshotChainVerified(ctx, guest, sc.OwnerID, sc.ComputerID, frontMeta.snapRecID, frontSnapshotExpectation{
		expectedVersion:   saved.PersistVersion,
		baseVersion:       engineBaseVer,
		anchored:          frontMeta.anchored,
		anchorRecID:       frontMeta.anchorSnapRecID,
		anchorStateDigest: frontMeta.anchorStateDigest,
	})
	if err != nil {
		return closeProj(err)
	}
	e.front = restoreFront(frontSnap)
	// Restore each beat desk trajectory snapshot.
	e.incidents = map[string]*incidentState{}
	prevDesks := map[string]*durableDeskSnapshot{}
	for _, deskID := range e.deskOrder {
		expectedDesk := e.desks[deskID]
		if expectedDesk == nil {
			return closeProj(fmt.Errorf("missing scaffold beat desk %s", deskID))
		}
		tid := deskTrajectoryID(sc.OwnerID, sc.ComputerID, deskID)
		deskTraj, err := guest.GetTrajectory(ctx, sc.OwnerID, tid)
		if err != nil {
			return closeProj(fmt.Errorf("load desk trajectory %s: %w", deskID, err))
		}
		deskMeta, err := verifyDurableTrajectoryRecord(
			deskTraj, sc.OwnerID, sc.ComputerID, deskID, deskmanifest.Beat, expectedDesk.slug, frontMeta.engineRecID, saved.PersistVersion, saved.ProcessedBatches, &anchorSpec,
		)
		if err != nil {
			return closeProj(fmt.Errorf("verify desk trajectory %s: %w", deskID, err))
		}
		ds, _, err := loadDeskSnapshotChainVerified(ctx, guest, sc.OwnerID, sc.ComputerID, deskMeta.snapRecID, deskSnapshotExpectation{
			deskID:            deskID,
			role:              deskmanifest.Beat,
			beatSlug:          expectedDesk.slug,
			expectedVersion:   saved.PersistVersion,
			baseVersion:       engineBaseVer,
			anchored:          deskMeta.anchored,
			anchorRecID:       deskMeta.anchorSnapRecID,
			anchorStateDigest: deskMeta.anchorStateDigest,
		})
		if err != nil {
			return closeProj(err)
		}
		e.desks[deskID] = restoreDesk(ds)
		prevDesks[deskID] = ds
	}
	if err := verifyRestoredLineage(e, saved); err != nil {
		return closeProj(err)
	}
	prevEngine, err := cloneEngineSnapshot(saved)
	if err != nil {
		return closeProj(fmt.Errorf("clone restored checkpoint: %w", err))
	}
	e.durable.prevEngine = prevEngine
	e.durable.prevDesks = prevDesks
	e.durable.prevFront = frontSnap
	if err := e.recoverDurableState(ctx); err != nil {
		return closeProj(err)
	}
	return e, nil
}

func (e *Engine) bootstrapDurableFresh(ctx context.Context) (*Engine, error) {
	writeCtx := durableCtx(ctx)
	rt := e.durable
	tx := e.guest.BeginGuestTx(e.sc.OwnerID, e.sc.ComputerID)
	rt.tx = tx
	rt.batchProjStart = len(e.projEvents)
	rt.active = true
	e.wm = tx.WorldMachine()
	restoreWM := func() {
		e.wm = rt.realWM
		rt.tx = nil
		rt.active = false
	}
	if err := e.bootstrapDurableWorld(writeCtx); err != nil {
		restoreWM()
		return nil, e.bootstrapError(err)
	}
	if err := e.createDurableTrajectories(writeCtx, tx); err != nil {
		restoreWM()
		return nil, e.bootstrapError(err)
	}
	e.intentInbox = newsroomIntentInbox(e.sc.OwnerID, e.sc.ComputerID)
	e.intentInboxSeq = 0
	e.noOpInbox = newsroomNoOpInbox(e.sc.OwnerID, e.sc.ComputerID)
	e.noOpInboxSeq = 0
	e.noOpAuditDigest = ""
	e.batchIndexRoot = ""
	e.batchIndexCount = 0
	baselineBatch := Batch{ID: "", At: e.sc.Start}
	staged, err := e.stageDurableCheckpoint(writeCtx, tx, baselineBatch, 1, "", nil, nil)
	if err != nil {
		restoreWM()
		return nil, e.bootstrapError(fmt.Errorf("persist initial durable state: %w", err))
	}
	if err := tx.Commit(writeCtx); err != nil {
		restoreWM()
		return nil, e.bootstrapError(fmt.Errorf("commit initial durable state: %w", err))
	}
	e.applyStagedCheckpoint(staged, 1)
	e.projEvents = nil
	e.noops = nil
	e.guest.ResetWorldMachineSnapshotCache()
	restoreWM()
	return e, nil
}

func (e *Engine) bootstrapError(err error) error {
	_ = e.proj.Close()
	_ = e.guest.Close()
	return err
}

func (e *Engine) recoverDurableState(ctx context.Context) error {
	writeCtx := durableCtx(ctx)
	rt := e.durable
	closedAt := e.lastBatchAt
	if closedAt.IsZero() {
		closedAt = e.sc.Start
	}
	restart := e.restart
	if restart == nil {
		restart = &RestartRecord{}
	}
	closedSet := map[string]bool{}
	for _, c := range restart.ClosedObligations {
		closedSet[c.ID] = true
	}
	changed := false
	if len(e.openObligations) > 0 {
		for _, id := range e.obligationOrder {
			ob, ok := e.openObligations[id]
			if !ok {
				continue
			}
			delete(e.openObligations, id)
			if ob.Kind == inquiryKind {
				if run := e.latestDurableRun(ob.QuestionKey); run != nil && run.ID == ob.ResearchRunID && run.Status == "pending" {
					run.Status = "interrupted_by_restart"
					run.ClosedReason = "interrupted by a restart"
					run.CompletedAt = nil
				}
			}
			if !closedSet[ob.ID] {
				restart.ClosedObligations = append(restart.ClosedObligations, ClosedObligation{
					ID: ob.ID, Kind: ob.Kind, DeskID: ob.DeskID, QuestionKey: ob.QuestionKey,
					Reason: "interrupted by a restart", Resumed: false, ClosedAt: closedAt,
				})
				closedSet[ob.ID] = true
			}
			changed = true
		}
		e.openObligations = map[string]Obligation{}
	}
	e.interruptedCaptures = make(map[string]*captureState)
	e.interruptedSources = make(map[string]string)
	recordInterruptedDeliveries := func(intent durableBatchIntent) {
		for _, d := range intent.Batch.Deliveries {
			id := d.CaptureID
			if e.captures[id] != nil || e.interruptedCaptures[id] != nil {
				continue
			}
			e.interruptedCaptures[id] = &captureState{captureID: id, digest: deliveryDigest(d)}
			d.CaptureID = ""
			key := deliveryDigest(d)
			if _, seen := e.interruptedSources[key]; !seen {
				e.interruptedSources[key] = id
			}
		}
	}
	wantNoOpInbox := newsroomNoOpInbox(e.sc.OwnerID, e.sc.ComputerID)
	if e.noOpInbox != "" {
		if e.noOpInbox != wantNoOpInbox {
			return fmt.Errorf("durable newsroom: noop inbox %q does not match %q", e.noOpInbox, wantNoOpInbox)
		}
		noOpHead, err := e.guest.InboxHead(ctx, e.sc.OwnerID, e.sc.ComputerID, e.noOpInbox)
		if err != nil {
			return fmt.Errorf("read durable noop inbox head: %w", err)
		}
		if noOpHead != e.noOpInboxSeq {
			return fmt.Errorf("durable newsroom: checkpoint noop_inbox_seq %d does not match inbox head %d", e.noOpInboxSeq, noOpHead)
		}
		if e.noOpInboxSeq == 0 {
			if e.noOpAuditDigest != "" {
				return fmt.Errorf("durable newsroom: checkpoint carries noop_audit_digest %q with zero noop_inbox_seq", e.noOpAuditDigest)
			}
		} else if !isValidSHA256Hex(e.noOpAuditDigest) {
			return fmt.Errorf("durable newsroom: checkpoint missing valid noop_audit_digest for noop_inbox_seq %d", e.noOpInboxSeq)
		}
	} else {
		if e.noOpAuditDigest != "" {
			return fmt.Errorf("durable newsroom: legacy checkpoint carries noop_audit_digest %q without noop_inbox", e.noOpAuditDigest)
		}
		noOpHead, err := e.guest.InboxHead(ctx, e.sc.OwnerID, e.sc.ComputerID, wantNoOpInbox)
		if err != nil {
			return fmt.Errorf("read legacy noop inbox head: %w", err)
		}
		if noOpHead > 0 {
			return fmt.Errorf("durable newsroom: legacy checkpoint missing noop_inbox while inbox head is %d", noOpHead)
		}
	}

	if _, err := verifyBatchIndexRoot(ctx, e.guest, e.sc.OwnerID, e.sc.ComputerID, e.batchIndexRoot, e.batchIndexCount); err != nil {
		return err
	}
	if e.batchIndexRoot != "" {
		if e.batchIndexCount < uint64(len(e.interruptedBatches)) {
			return fmt.Errorf("durable newsroom: batch_index_count %d smaller than interrupted_batches count %d", e.batchIndexCount, len(e.interruptedBatches))
		}
	} else if e.processedBatches > len(e.processedIDs)+len(e.interruptedBatches) {
		return fmt.Errorf("durable newsroom: checkpoint has %d processed batches without batch_index_root or legacy processed_batch_ids", e.processedBatches)
	}

	var intents []types.CommitmentRecord
	wantIntentInbox := newsroomIntentInbox(e.sc.OwnerID, e.sc.ComputerID)
	if e.intentInbox != "" {
		if e.intentInbox != wantIntentInbox {
			return fmt.Errorf("durable newsroom: intent inbox %q does not match %q", e.intentInbox, wantIntentInbox)
		}
		headSeq, err := e.guest.InboxHead(ctx, e.sc.OwnerID, e.sc.ComputerID, e.intentInbox)
		if err != nil {
			return fmt.Errorf("read durable intent inbox head: %w", err)
		}
		if e.intentInboxSeq > headSeq {
			return fmt.Errorf("durable newsroom: checkpoint intent_inbox_seq %d exceeds inbox head %d", e.intentInboxSeq, headSeq)
		}
		uncommitted, err := e.guest.ListInboxRecords(ctx, e.sc.OwnerID, e.sc.ComputerID, e.intentInbox, e.intentInboxSeq, 0)
		if err != nil {
			return fmt.Errorf("list durable uncommitted batch intents: %w", err)
		}
		wantCount := int(headSeq - e.intentInboxSeq)
		if len(uncommitted) != wantCount {
			return fmt.Errorf("durable newsroom: intent inbox gap between %d and head %d (got %d records, want %d)", e.intentInboxSeq, headSeq, len(uncommitted), wantCount)
		}
		for i, rec := range uncommitted {
			wantSeq := e.intentInboxSeq + int64(i) + 1
			if rec.InboxSeq != wantSeq {
				return fmt.Errorf("durable newsroom: intent inbox record %s has sequence %d, want %d", rec.RecordID, rec.InboxSeq, wantSeq)
			}
			if _, err := verifyBatchIntentRecord(rec, e.sc.OwnerID, e.sc.ComputerID, "", e.intentInbox, wantSeq, true); err != nil {
				return err
			}
		}
		// Hydrate interrupted capture/source identities for already-recorded
		// interrupted batches via one intent read and one index walk each,
		// cross-checking against the authenticated batch index when active.
		priorInterrupted := make([]InterruptedBatchRecord, 0, len(e.interruptedBatches))
		for _, ib := range e.interruptedBatches {
			priorInterrupted = append(priorInterrupted, ib)
		}
		sort.Slice(priorInterrupted, func(i, j int) bool {
			if !priorInterrupted[i].At.Equal(priorInterrupted[j].At) {
				return priorInterrupted[i].At.Before(priorInterrupted[j].At)
			}
			return priorInterrupted[i].InputRecordID < priorInterrupted[j].InputRecordID
		})
		for _, ib := range priorInterrupted {
			expInbox := ""
			var expSeq int64
			if e.batchIndexRoot != "" {
				entry, found, _, err := lookupBatchIndexEntry(ctx, e.guest, e.sc.OwnerID, e.sc.ComputerID, e.batchIndexRoot, ib.ID)
				if err != nil {
					return err
				}
				if !found {
					return fmt.Errorf("durable newsroom: retained interrupted batch %q missing from authenticated batch index", ib.ID)
				}
				if entry.Status != durableBatchIndexStatusInt || entry.BatchDigest != ib.Digest || entry.InputRecordID != ib.InputRecordID {
					return fmt.Errorf("durable newsroom: retained interrupted batch %q disagrees with authenticated batch index", ib.ID)
				}
				expInbox = entry.IntentInbox
				expSeq = entry.IntentInboxSeq
			}
			rec, err := e.guest.GetCommitmentRecord(ctx, e.sc.OwnerID, e.sc.ComputerID, ib.InputRecordID)
			if err != nil {
				return fmt.Errorf("load retained interrupted batch intent %s: %w", ib.InputRecordID, err)
			}
			if rec == nil {
				return fmt.Errorf("durable newsroom: missing retained intent record %s for interrupted batch %s", ib.InputRecordID, ib.ID)
			}
			if e.batchIndexRoot != "" && (rec.Inbox != expInbox || rec.InboxSeq != expSeq || rec.RecordID != ib.InputRecordID) {
				return fmt.Errorf("durable newsroom: indexed batch %q changed intent position", ib.ID)
			}
			intent, err := verifyBatchIntentRecord(*rec, e.sc.OwnerID, e.sc.ComputerID, ib.ID, expInbox, expSeq, expInbox != "")
			if err != nil {
				return err
			}
			if intent.BatchID != ib.ID || intent.BatchDigest != ib.Digest {
				return fmt.Errorf("newsroom interrupted batch %q conflicts with retained intent record %s", ib.ID, ib.InputRecordID)
			}
			recordInterruptedDeliveries(intent)
		}
		intents = uncommitted
	} else {
		// Legacy store without intent_inbox tracking: iterate all legacy batch
		// intents with unbounded keyset pagination (never silently capped).
		headSeq, err := e.guest.InboxHead(ctx, e.sc.OwnerID, e.sc.ComputerID, wantIntentInbox)
		if err != nil {
			return fmt.Errorf("read legacy intent inbox head: %w", err)
		}
		legacyIntents, err := listCommitmentRecordsBySubjectRefAll(ctx, e.guest, e.sc.OwnerID, e.sc.ComputerID, "record_kind", durableBatchIntentKind)
		if err != nil {
			return fmt.Errorf("list durable batch intents: %w", err)
		}
		if err := checkLegacyIntentRange(legacyIntents, wantIntentInbox, headSeq); err != nil {
			return err
		}
		seenLegacyByID := make(map[string]bool, len(legacyIntents))
		for _, rec := range legacyIntents {
			intent, err := verifyBatchIntentRecord(rec, e.sc.OwnerID, e.sc.ComputerID, "", "", 0, false)
			if err != nil {
				return err
			}
			seenLegacyByID[intent.BatchID] = true
		}
		for id, ib := range e.interruptedBatches {
			if !seenLegacyByID[id] {
				return fmt.Errorf("durable newsroom: missing legacy retained intent record %s for interrupted batch %s", ib.InputRecordID, id)
			}
		}
		sort.Slice(legacyIntents, func(i, j int) bool {
			if legacyIntents[i].Observation.ObservedAt != legacyIntents[j].Observation.ObservedAt {
				return legacyIntents[i].Observation.ObservedAt < legacyIntents[j].Observation.ObservedAt
			}
			return legacyIntents[i].RecordID < legacyIntents[j].RecordID
		})
		intents = legacyIntents
	}

	wasSequencedStore := e.intentInbox != ""
	var newlyInterruptedEntries []durableBatchIndexEntry
	newlyInterruptedIDs := map[string]bool{}
	for _, rec := range intents {
		intent, err := verifyBatchIntentRecord(rec, e.sc.OwnerID, e.sc.ComputerID, "", "", 0, wasSequencedStore)
		if err != nil {
			return err
		}
		if e.batchIndexRoot != "" {
			if entry, found, _, err := lookupBatchIndexEntry(ctx, e.guest, e.sc.OwnerID, e.sc.ComputerID, e.batchIndexRoot, intent.BatchID); err != nil {
				return err
			} else if found {
				// A sequenced tail contains only unseen IDs. Legacy full scans
				// may encounter indexed records, but only at their bound position.
				if wasSequencedStore || !entry.matchesIntentPosition(rec) {
					return fmt.Errorf("durable newsroom: indexed batch %q reappeared at %q/%d", intent.BatchID, rec.Inbox, rec.InboxSeq)
				}
				if entry.BatchDigest != "" && entry.BatchDigest != intent.BatchDigest {
					return fmt.Errorf("newsroom batch %q conflicts with already accepted content", intent.BatchID)
				}
				continue
			}
		}
		if rec.Inbox == wantIntentInbox && rec.InboxSeq > e.intentInboxSeq {
			e.intentInbox = wantIntentInbox
			e.intentInboxSeq = rec.InboxSeq
			changed = true
		}
		_, interrupted := e.interruptedBatches[intent.BatchID]
		if interrupted || !e.processedIDs[intent.BatchID] {
			recordInterruptedDeliveries(intent)
		}
		if e.processedIDs[intent.BatchID] {
			if prev := e.batchDigests[intent.BatchID]; prev != "" && prev != intent.BatchDigest {
				return fmt.Errorf("newsroom batch %q conflicts with already accepted content", intent.BatchID)
			}
			continue
		}
		if existing, ok := e.interruptedBatches[intent.BatchID]; ok {
			if existing.Digest != intent.BatchDigest {
				return fmt.Errorf("newsroom interrupted batch %q conflicts with already recorded content", intent.BatchID)
			}
			continue
		}
		batchClosedAt := closedAt
		if intent.Batch.At.After(batchClosedAt) {
			batchClosedAt = intent.Batch.At
		}
		recs, err := listCommitmentRecordsBySubjectRefAll(ctx, e.guest, e.sc.OwnerID, e.sc.ComputerID, "batch_id", intent.BatchID)
		if err != nil {
			return fmt.Errorf("list interrupted batch %s evidence: %w", intent.BatchID, err)
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].RecordID < recs[j].RecordID })
		var casts []types.CommitmentRecord
		reportsByParent := map[string][]types.CommitmentRecord{}
		for _, rec := range recs {
			if rec.Kind == types.CommitmentKindPrecommit && rec.Precommit != nil {
				casts = append(casts, rec)
			} else if rec.Kind == types.CommitmentKindReport && rec.Report != nil {
				reportsByParent[rec.ParentID] = append(reportsByParent[rec.ParentID], rec)
			}
		}
		for _, cast := range casts {
			qk := strings.TrimSpace(cast.SubjectRefs["question_key"])
			if qk == "" {
				qk = strings.ToLower(strings.TrimSpace(cast.Precommit.Question))
			}
			desks := parseCastDesks(cast)
			runID, ok := strings.CutPrefix(cast.RecordID, inquiryKind+":cast:")
			if !ok || runID == "" || cast.Provenance.AgentID != fixtureResearchActor {
				return fmt.Errorf("unexpected durable inquiry cast %q", cast.RecordID)
			}
			reports := reportsByParent[cast.RecordID]
			run := e.latestDurableRun(qk)
			if run == nil || run.ID != runID {
				started := parseCommitmentTime(cast.Observation.ObservedAt)
				if started.IsZero() {
					started = parseCommitmentTime(cast.Provenance.CommittedAt)
				}
				run = &ResearchRun{
					ID: runID, QuestionKey: qk, Question: cast.Precommit.Question,
					RequestedBy: append([]string(nil), desks...), Status: "interrupted_by_restart",
					StartedAt: started, ClosedReason: "interrupted by a restart",
					Casts: []types.CommitmentRecord{cast}, Reports: append([]types.CommitmentRecord(nil), reports...),
				}
				if err := recoverResearchReceipt(run, cast, reports); err != nil {
					return fmt.Errorf("recover %s: %w", runID, err)
				}
				if err := e.addDurableRun(run); err != nil {
					return err
				}
			} else if run.Status == "pending" {
				run.Status = "interrupted_by_restart"
				run.ClosedReason = "interrupted by a restart"
				run.CompletedAt = nil
			}
			obID := walkID("obligation", run.ID)
			if !closedSet[obID] {
				deskID := ""
				if len(desks) > 0 {
					deskID = desks[0]
				}
				restart.ClosedObligations = append(restart.ClosedObligations, ClosedObligation{
					ID: obID, Kind: inquiryKind, DeskID: deskID, QuestionKey: qk,
					Reason: "interrupted by a restart", Resumed: false, ClosedAt: batchClosedAt,
				})
				closedSet[obID] = true
			}
		}
		e.interruptedBatches[intent.BatchID] = InterruptedBatchRecord{
			ID: intent.BatchID, Digest: intent.BatchDigest, InputRecordID: rec.RecordID,
			At: intent.Batch.At, InterruptedAt: batchClosedAt, Reason: "interrupted by a restart",
		}
		newlyInterruptedEntries = append(newlyInterruptedEntries, durableBatchIndexEntry{
			BatchID:        intent.BatchID,
			BatchDigest:    intent.BatchDigest,
			Status:         durableBatchIndexStatusInt,
			InputRecordID:  rec.RecordID,
			IntentInbox:    rec.Inbox,
			IntentInboxSeq: rec.InboxSeq,
			StateVersion:   e.persistVer + 1,
			Legacy:         rec.Inbox == "",
		})
		newlyInterruptedIDs[intent.BatchID] = true
		if intent.PreviousProcessedBatches >= e.processedBatches {
			e.processedBatches = intent.PreviousProcessedBatches + 1
		}
		if intent.Batch.At.After(e.lastBatchAt) {
			e.lastBatchAt = intent.Batch.At
		}
		changed = true
	}
	if len(restart.ClosedObligations) > 0 || e.restart != nil {
		e.restart = restart
	}
	if !changed {
		return nil
	}
	if e.intentInbox == "" {
		e.intentInbox = wantIntentInbox
	}
	if e.noOpInbox == "" {
		e.noOpInbox = wantNoOpInbox
	}
	nextVer := e.persistVer + 1
	var indexEntries []durableBatchIndexEntry
	if e.batchIndexRoot == "" {
		legacyEntries, err := e.collectLegacyBatchIndexEntries(ctx, nextVer, newlyInterruptedIDs)
		if err != nil {
			return err
		}
		indexEntries = append(indexEntries, legacyEntries...)
	}
	indexEntries = append(indexEntries, newlyInterruptedEntries...)
	tx := e.guest.BeginGuestTx(e.sc.OwnerID, e.sc.ComputerID)
	rt.tx = tx
	rt.batchProjStart = len(e.projEvents)
	rt.active = true
	e.wm = tx.WorldMachine()
	restoreWM := func() {
		e.wm = rt.realWM
		rt.tx = nil
		rt.active = false
	}
	at := closedAt
	if e.lastBatchAt.After(at) {
		at = e.lastBatchAt
	}
	staged, err := e.stageDurableCheckpoint(writeCtx, tx, Batch{ID: "", At: at}, nextVer, "", nil, indexEntries)
	if err != nil {
		restoreWM()
		return err
	}
	if err := rt.hooks.beforeRecovery(nextVer); err != nil {
		restoreWM()
		return err
	}
	if err := tx.Commit(writeCtx); err != nil {
		restoreWM()
		return fmt.Errorf("commit restart closure v%d: %w", nextVer, err)
	}
	if err := rt.hooks.afterRecovery(nextVer); err != nil {
		restoreWM()
		return err
	}
	e.applyStagedCheckpoint(staged, nextVer)
	e.projEvents = nil
	e.noops = nil
	e.processedIDs = map[string]bool{}
	e.batchDigests = map[string]string{}
	e.guest.ResetWorldMachineSnapshotCache()
	restoreWM()
	return nil
}

func (e *Engine) incidentByID(id string) *incidentState {
	for _, d := range e.desks {
		if inc := d.incidents[id]; inc != nil {
			return inc
		}
	}
	return nil
}

func (e *Engine) bootstrapDurableWorld(ctx context.Context) error {
	if _, err := worldmachine.BootstrapNewsroomTree(ctx, e.wm, e.sc.Beats, e.sc.Start); err != nil {
		return fmt.Errorf("bootstrap newsroom tree: %w", err)
	}
	if _, err := worldmachine.EnsureCorpusEntity(ctx, e.wm, e.sc.Start); err != nil {
		return fmt.Errorf("ensure corpus entity: %w", err)
	}
	if err := e.wm.PutEntity(ctx, worldmachine.Entity{
		ID: fixtureResearchActor, Kind: worldmachine.EntityDesk, Label: "Research", CreatedAt: e.sc.Start,
	}); err != nil {
		return fmt.Errorf("register research desk: %w", err)
	}
	if err := e.wm.PutEntity(ctx, worldmachine.Entity{
		ID: "desk:capture", Kind: worldmachine.EntityDesk, Label: "Capture", CreatedAt: e.sc.Start,
	}); err != nil {
		return fmt.Errorf("register capture desk: %w", err)
	}
	return nil
}

func (e *Engine) createDurableTrajectories(ctx context.Context, tx *choirstore.GuestTx) error {
	roles := e.trajectoryDesks()
	ids := make([]string, 0, len(roles))
	for id := range roles {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, deskID := range ids {
		role := roles[deskID]
		slug := ""
		if d := e.desks[deskID]; d != nil {
			slug = d.slug
		}
		if role == "front" {
			slug = "front"
		}
		rec := types.TrajectoryRecord{
			TrajectoryID: deskTrajectoryID(e.sc.OwnerID, e.sc.ComputerID, deskID),
			OwnerID:      e.sc.OwnerID, ComputerID: e.sc.ComputerID,
			Kind: types.TrajectoryKindPublication, Status: types.TrajectoryLive,
			SubjectRefs: map[string]string{
				"schema": DurableTrajectorySchema, "desk_id": deskID,
				"role": role, "beat_slug": slug,
				"owner_id": e.sc.OwnerID, "computer_id": e.sc.ComputerID,
			},
			CreatedAt: e.sc.Start, UpdatedAt: e.sc.Start,
		}
		if _, err := tx.CreateTrajectoryIfAbsent(durableCtx(ctx), rec); err != nil {
			return fmt.Errorf("create %s trajectory %s: %w", role, deskID, err)
		}
	}
	return nil
}

// Durable research implementation: deduped per canonical question, persisted
// precommitment/report records, one evidence executor call per question.
func (e *Engine) processDurableResearchRequests(ctx context.Context, bs *batchState) error {
	if len(bs.questions) == 0 {
		return nil
	}
	byKey := map[string][]pendingQuestion{}
	var keyOrder []string
	for _, pq := range bs.questions {
		seen := map[string]bool{}
		for _, key := range pq.questionKeys {
			key = strings.ToLower(strings.TrimSpace(key))
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			if _, ok := byKey[key]; !ok {
				keyOrder = append(keyOrder, key)
			}
			byKey[key] = append(byKey[key], pq)
		}
	}
	sort.Strings(keyOrder)
	for _, key := range keyOrder {
		pqs := byKey[key]
		fixture, _ := e.fixtureFor(key)
		question := fixture.Question
		if question == "" {
			question = key
		}
		run := e.latestDurableRun(key)
		if run != nil && run.Status == "completed" && run.Sufficient {
			for _, pq := range pqs {
				req := e.newDurableResearchRequest(key, question, pq, bs.at)
				run.Requests = append(run.Requests, req)
				run.Reuses = append(run.Reuses, ResearchReuse{
					At: bs.at, DeskID: req.DeskEntityID, IncidentID: req.IncidentID,
					CaptureID: req.CaptureID, RequestID: req.ID,
					Reason:   "sufficient existing result covers the same canonical question; no new investigation",
					ResultID: run.ResultID,
				})
				e.noteOpenQuestion(req, run, "reused")
				e.attachResearchRunToIncident(req.IncidentID, req.DeskEntityID, req.QuestionKey, run.ID)
				if ch := bs.changes[req.DeskEntityID]; ch != nil {
					ch.actions = append(ch.actions, "research_reused:"+key)
				}
			}
			continue
		}
		// Only material deliveries enter bs.questions. A later batch is a
		// new investigation, never an amendment to an already committed cast.
		previous := run
		id := walkID(inquiryKind, key)
		if previous != nil {
			id = inquiryKind + "-attempt:" + string(mustJSON([2]string{key, bs.batch.ID}))
		}
		run = &ResearchRun{ID: id, QuestionKey: key, Question: question, Status: "pending", StartedAt: bs.at}
		if previous != nil && previous.Status != "interrupted_by_restart" {
			switch previous.Status {
			case "pending":
				previous.Status = "superseded"
				previous.ClosedReason = "fresh material evidence opened " + id
				delete(e.openObligations, walkID("obligation", previous.ID))
			case "completed": // insufficient
			default:
				return fmt.Errorf("unexpected research status %q", previous.Status)
			}
			// Carry interested desks forward without overwriting earlier
			// reports (their canonical IDs are derived from request IDs).
			for _, req := range previous.Requests {
				req.ID = inquiryKind + "-request-attempt:" + string(mustJSON([4]string{id, req.DeskEntityID, req.IncidentID, req.CaptureID}))
				run.Requests = append(run.Requests, req)
			}
		}
		for _, pq := range pqs {
			run.Requests = append(run.Requests, e.newDurableResearchRequest(key, question, pq, bs.at))
		}
		for _, req := range run.Requests {
			run.RequestedBy = appendUnique(run.RequestedBy, req.DeskEntityID)
			run.Justification = joinJustifications(run.Justification, req.Justification)
		}
		input := e.durableResearchInput(run)
		allowed := map[string]bool{}
		for _, ev := range input.Evidence {
			allowed[ev.CaptureID] = true
		}
		for _, req := range run.Requests {
			if !allowed[req.CaptureID] {
				return fmt.Errorf("research request %q lacks eligible evidence", req.ID)
			}
		}
		// One deduped cross-desk precommitment record for the canonical question.
		cast := newDurableResearchCast(run, nil, bs.at, bs.batch.ID)
		run.Casts = []types.CommitmentRecord{cast}
		if err := e.addDurableRun(run); err != nil {
			return err
		}
		if err := e.persistCanonicalResearchRecord(ctx, bs.batch.ID, key, "precommit", cast, bs.at); err != nil {
			return fmt.Errorf("persist research precommit %s: %w", key, err)
		}
		result, err := e.researchExecutor().Execute(ctx, input)
		if err != nil {
			return fmt.Errorf("research executor %s: %w", key, err)
		}
		for _, id := range result.EvidenceCaptureIDs {
			if !allowed[id] {
				return fmt.Errorf("research %q cites unrequested capture %q", key, id)
			}
		}
		if result.Sufficient && (result.Pending || len(result.EvidenceCaptureIDs) == 0 || strings.TrimSpace(result.Answer) == "") {
			return fmt.Errorf("research %q has unsupported sufficient result", key)
		}
		if result.Pending {
			obID := walkID("obligation", run.ID)
			ob := Obligation{
				ID: obID, Kind: inquiryKind, DeskID: run.RequestedBy[0], QuestionKey: key,
				ResearchRunID: run.ID, OpenedAt: bs.at,
			}
			e.openObligations[obID] = ob
			e.obligationOrder = append(e.obligationOrder, obID)
		} else {
			e.completeDurableResearchRun(run, result, bs.at, bs.batch.ID)
			for _, rep := range run.Reports {
				if err := e.persistCanonicalResearchRecord(ctx, bs.batch.ID, key, "report", rep, bs.at); err != nil {
					return fmt.Errorf("persist research report %s: %w", rep.RecordID, err)
				}
			}
		}
		status := run.Status
		if status == "completed" && !run.Sufficient {
			status = "insufficient"
		}
		for _, req := range run.Requests {
			e.noteOpenQuestion(req, run, status)
			// The shared fixture helper only inserts the first incident
			// question. Keep its original opening time across attempts.
			if inc := e.incidents[req.IncidentID]; inc != nil {
				for i := range inc.openQuestions {
					q := &inc.openQuestions[i]
					if q.QuestionKey == key {
						q.ResearchRunID = run.ID
						q.Status = status
						break
					}
				}
			}
			e.attachResearchRunToIncident(req.IncidentID, req.DeskEntityID, req.QuestionKey, run.ID)
			if ch := bs.changes[req.DeskEntityID]; ch != nil {
				ch.actions = appendUnique(ch.actions, "research_"+status+":"+key)
			}
		}
	}
	return nil
}

func (e *Engine) newDurableResearchRequest(key, question string, pq pendingQuestion, at time.Time) ResearchRequest {
	reason := pq.reason
	if strings.TrimSpace(reason) == "" {
		reason = "material evidence opened a question"
	}
	justification := fmt.Sprintf("material question %q on %s incident %s (capture %s): answer can change the beat trajectory or publication decision; shared equivalent questions run once",
		key, pq.deskSlug, pq.incidentID, pq.captureID)
	return ResearchRequest{
		ID: walkID("research_request", pq.deskSlug, key, pq.captureID), DeskID: pq.deskID, DeskEntityID: pq.deskID,
		IncidentID: pq.incidentID, CaptureID: pq.captureID, QuestionKey: key, Question: question,
		At: pq.at, Reason: reason, Justification: justification,
	}
}

func researchRequestScope(requests []ResearchRequest) (desks []string, firstIncident string, captures []string) {
	for _, req := range requests {
		desks = appendUnique(desks, req.DeskEntityID)
		if firstIncident == "" {
			firstIncident = req.IncidentID
		}
		captures = appendUnique(captures, req.CaptureID)
	}
	sort.Strings(desks)
	sort.Strings(captures)
	return desks, firstIncident, captures
}

func newDurableResearchCast(run *ResearchRun, _ []pendingQuestion, at time.Time, batchID string) types.CommitmentRecord {
	atStr := at.UTC().Format(time.RFC3339Nano)
	p := 0.7
	desks, firstIncident, captures := researchRequestScope(run.Requests)
	subjectRefs := map[string]string{
		"question_key":   run.QuestionKey,
		"desk_ids":       strings.Join(desks, ","),
		"request_format": "newsroom.requests.v1",
	}
	if batchID != "" {
		subjectRefs["batch_id"] = batchID
	}
	if firstIncident != "" {
		subjectRefs["incident_id"] = firstIncident
	}
	return types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1,
		RecordID: inquiryKind + ":cast:" + run.ID,
		Kind:     types.CommitmentKindPrecommit,
		Prediction: types.CommitmentPrediction{
			Hypothesis: run.Question, CommittedAt: atStr,
		},
		Observation: types.CommitmentObservation{
			Excerpt: string(mustJSON(run.Requests)), SourceRef: strings.Join(captures, ","), ObservedAt: atStr,
		},
		Scores: []types.CommitmentScore{}, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{
			AgentID: fixtureResearchActor, ModelID: "offline-newsroom-policy",
			CommittedAt: atStr, Desk: fixtureResearchActor,
		},
		Precommit: &types.CommitmentPrecommit{
			Question:     run.Question,
			Distribution: map[string]float64{"answer": 0.7, "unknown": 0.3},
			Resolver:     fixtureResearchActor, ForecastKind: "research_question",
		},
		EmitterKind: types.CommitmentEmitterAgent, Addressee: fixtureResearchActor,
		EvidenceRefs: captures, SubjectRefs: subjectRefs, PSuccess: &p,
	}
}

func (e *Engine) durableResearchInput(run *ResearchRun) ResearchInput {
	// A shared question joins the requesting desks' evidence, not
	// every capture with a lexical overlap somewhere in the guest.
	ids := make([]string, 0, len(run.Requests))
	for _, req := range run.Requests {
		c := e.captures[req.CaptureID]
		if c == nil || c.captureID != req.CaptureID || req.QuestionKey != run.QuestionKey ||
			req.DeskEntityID == "" || c.beatID != req.DeskEntityID || req.IncidentID == "" || c.incidentID != req.IncidentID ||
			req.At.After(run.StartedAt) || c.deliveredAt.IsZero() || c.availableAt.IsZero() ||
			c.deliveredAt.After(run.StartedAt) || c.availableAt.After(run.StartedAt) {
			continue
		}
		ids = appendUnique(ids, req.CaptureID)
	}
	sort.Strings(ids)
	evidence := make([]ResearchEvidence, 0, len(ids))
	for _, id := range ids {
		c := e.captures[id]
		evidence = append(evidence, ResearchEvidence{
			CaptureID: c.captureID, Publisher: c.delivery.Publisher, URL: c.delivery.URL,
			Title: c.delivery.Title, Body: c.delivery.Body,
			Entities:    append([]string(nil), c.delivery.Entities...),
			DeliveredAt: c.deliveredAt, AvailableAt: c.availableAt,
		})
	}
	return ResearchInput{
		QuestionKey: run.QuestionKey, Question: run.Question,
		Requests: append([]ResearchRequest(nil), run.Requests...), Evidence: evidence,
	}
}

func (e *Engine) completeDurableResearchRun(run *ResearchRun, result ResearchResult, at time.Time, batchID string) {
	run.Status = "completed"
	run.CompletedAt = timePtr(at)
	run.Answer = result.Answer
	run.Sufficient = result.Sufficient
	run.EvidenceCaptureIDs = append([]string(nil), result.EvidenceCaptureIDs...)
	run.EvidenceSource = result.EvidenceSource
	run.ResultID = run.ID + ":result"
	run.Reports = nil
	run.Attributions = nil
	parentID := ""
	if len(run.Casts) > 0 {
		parentID = run.Casts[0].RecordID
	}
	for _, req := range run.Requests {
		run.Attributions = append(run.Attributions, ResearchAttribution{
			DeskID: req.DeskEntityID, DeskEntityID: req.DeskEntityID,
			IncidentID: req.IncidentID, CaptureID: req.CaptureID,
			RequestID: req.ID, ResultID: run.ResultID,
		})
		run.Reports = append(run.Reports, newDurableResearchReport(req, run, result, parentID, at, batchID))
	}
	if obID := walkID("obligation", run.ID); e.openObligations[obID].ID != "" {
		delete(e.openObligations, obID)
	}
}

func newDurableResearchReport(req ResearchRequest, run *ResearchRun, result ResearchResult, parentID string, at time.Time, batchID string) types.CommitmentRecord {
	atStr := at.UTC().Format(time.RFC3339Nano)
	sourceRef := result.EvidenceSource
	if strings.TrimSpace(sourceRef) == "" && len(result.EvidenceCaptureIDs) > 0 {
		sourceRef = result.EvidenceCaptureIDs[0]
	}
	notes := []string{
		"adds: attributed result from durable guest capture evidence for canonical question " + run.QuestionKey,
		"missing: offline deterministic executor makes no live web/model call",
	}
	if !result.Sufficient {
		notes = append(notes, "missing: executor marked result insufficient")
	}
	return types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1,
		RecordID: inquiryKind + ":report:" + req.ID,
		Kind:     types.CommitmentKindReport,
		Prediction: types.CommitmentPrediction{
			Hypothesis: result.Answer, CommittedAt: atStr,
		},
		Observation: types.CommitmentObservation{
			Excerpt: result.Answer, SourceRef: sourceRef, ObservedAt: atStr,
		},
		Scores: []types.CommitmentScore{}, Discrepancy: types.DiscrepancyAnswered,
		Provenance: types.CommitmentProvenance{
			AgentID: fixtureResearchActor, ModelID: "offline-evidence-research",
			ContextRef: run.ID, CommittedAt: atStr, ResolvedAt: atStr, Desk: fixtureResearchActor,
		},
		Report: &types.CommitmentReport{
			Summary: result.Answer,
			Notes:   notes,
			Claims: []types.ReportClaim{{
				Text: result.Answer, Sources: append([]string(nil), result.EvidenceCaptureIDs...),
			}},
			StopReason: "completed",
		},
		EmitterKind: types.CommitmentEmitterAgent, Addressee: req.DeskEntityID,
		ParentID: parentID, RelatedIDs: []string{run.ID, run.ResultID},
		EvidenceRefs: append([]string(nil), result.EvidenceCaptureIDs...),
		SubjectRefs: func() map[string]string {
			refs := map[string]string{"question_key": run.QuestionKey, "incident_id": req.IncidentID, "capture_id": req.CaptureID, "sufficient": fmt.Sprint(result.Sufficient)}
			if batchID != "" {
				refs["batch_id"] = batchID
			}
			return refs
		}(),
		Final: true,
	}
}

// Older snapshots index runs by question. Read both layouts in receipt order
// so closed attempts remain visible after applying append-only deltas.
func (e *Engine) latestDurableRun(question string) *ResearchRun {
	if e.latestByQuestion == nil {
		e.latestByQuestion = make(map[string]*ResearchRun, len(e.researchOrder))
		for _, k := range e.researchOrder {
			if r := e.research[k]; r != nil {
				e.latestByQuestion[r.QuestionKey] = r
			}
		}
	}
	return e.latestByQuestion[question]
}

func (e *Engine) addDurableRun(r *ResearchRun) error {
	if _, ok := e.research[r.ID]; ok {
		return fmt.Errorf("research run key already present: %q", r.ID)
	}
	if e.latestByQuestion != nil {
		e.latestByQuestion[r.QuestionKey] = r
	}
	e.research[r.ID] = r
	e.researchOrder = append(e.researchOrder, r.ID)
	return nil
}

// The cast records intent. Only committed reports establish attribution.
// Legacy casts have no request payload or explicit sufficiency verdict.
func recoverResearchReceipt(run *ResearchRun, cast types.CommitmentRecord, reports []types.CommitmentRecord) error {
	requests := map[string]ResearchRequest{}
	switch cast.SubjectRefs["request_format"] {
	case "":
	case "newsroom.requests.v1":
		if err := json.Unmarshal([]byte(cast.Observation.Excerpt), &run.Requests); err != nil {
			return err
		}
		if len(run.Requests) == 0 {
			return fmt.Errorf("missing requests")
		}
		desks, firstIncident, captures := researchRequestScope(run.Requests)
		if cast.RecordID != inquiryKind+":cast:"+run.ID || cast.SubjectRefs["question_key"] != run.QuestionKey ||
			cast.SubjectRefs["desk_ids"] != strings.Join(desks, ",") || cast.SubjectRefs["incident_id"] != firstIncident ||
			!slices.Equal(captures, cast.EvidenceRefs) || cast.Observation.SourceRef != strings.Join(captures, ",") {
			return fmt.Errorf("research cast does not match request scope")
		}
		for _, req := range run.Requests {
			if req.QuestionKey != run.QuestionKey || req.ID == "" || req.CaptureID == "" || req.DeskEntityID == "" || requests[req.ID].ID != "" {
				return fmt.Errorf("invalid request %q", req.ID)
			}
			requests[req.ID] = req
			run.Justification = joinJustifications(run.Justification, req.Justification)
		}
	default:
		return fmt.Errorf("unknown research request format")
	}
	for i, rep := range reports {
		reqID, ok := strings.CutPrefix(rep.RecordID, inquiryKind+":report:")
		if !ok || reqID == "" || rep.Provenance.AgentID != fixtureResearchActor || rep.ParentID != cast.RecordID {
			return fmt.Errorf("unexpected durable inquiry report %q", rep.RecordID)
		}
		refs := rep.SubjectRefs
		if len(run.Requests) > 0 {
			req, ok := requests[reqID]
			if !ok || rep.ParentID != cast.RecordID || rep.RecordID != inquiryKind+":report:"+reqID ||
				refs["batch_id"] != cast.SubjectRefs["batch_id"] || rep.Provenance.ContextRef != run.ID ||
				req.DeskEntityID != rep.Addressee || req.IncidentID != refs["incident_id"] || req.CaptureID != refs["capture_id"] || refs["question_key"] != run.QuestionKey {
				return fmt.Errorf("mismatched report %q", rep.RecordID)
			}
			for _, id := range rep.EvidenceRefs {
				if !slices.Contains(cast.EvidenceRefs, id) {
					return fmt.Errorf("report %q cites unrequested evidence %q", rep.RecordID, id)
				}
			}
			delete(requests, reqID)
			if refs["sufficient"] == "true" && (len(rep.EvidenceRefs) == 0 || strings.TrimSpace(rep.Observation.Excerpt) == "") {
				return fmt.Errorf("unsupported sufficient report")
			}
			if refs["sufficient"] != "true" && refs["sufficient"] != "false" {
				return fmt.Errorf("missing or invalid sufficiency verdict")
			}
		}
		if i == 0 {
			run.ResultID = run.ID + ":result"
			run.Answer = rep.Observation.Excerpt
			run.Sufficient = len(run.Requests) > 0 && refs["sufficient"] == "true"
			run.EvidenceCaptureIDs = append([]string(nil), rep.EvidenceRefs...)
			run.EvidenceSource = rep.Observation.SourceRef
		} else if rep.Observation.Excerpt != run.Answer || rep.Observation.SourceRef != run.EvidenceSource ||
			!slices.Equal(rep.EvidenceRefs, run.EvidenceCaptureIDs) || refs["sufficient"] != reports[0].SubjectRefs["sufficient"] {
			return fmt.Errorf("conflicting research reports")
		}
		run.Attributions = append(run.Attributions, ResearchAttribution{DeskID: rep.Addressee, DeskEntityID: rep.Addressee, IncidentID: refs["incident_id"], CaptureID: refs["capture_id"], RequestID: reqID, ResultID: run.ResultID})
	}
	return nil
}

// The legacy scan may mix unsequenced records and post-upgrade intents.
// Unique positions inside [1, head] with cardinality head prove continuity.
func checkLegacyIntentRange(rows []types.CommitmentRecord, inbox string, head int64) error {
	seen := make(map[int64]bool)
	for _, r := range rows {
		if r.Inbox == "" && r.InboxSeq == 0 {
			continue
		}
		if r.Inbox != inbox || r.InboxSeq <= 0 || r.InboxSeq > head || seen[r.InboxSeq] {
			return fmt.Errorf("durable newsroom: invalid legacy intent sequence %d at head %d", r.InboxSeq, head)
		}
		seen[r.InboxSeq] = true
	}
	if int64(len(seen)) != head {
		return fmt.Errorf("durable newsroom: incomplete legacy intent range at head %d", head)
	}
	return nil
}
