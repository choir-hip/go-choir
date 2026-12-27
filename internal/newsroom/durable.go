package newsroom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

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
	executor ResearchExecutor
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
	core := struct {
		OwnerID                string                          `json:"owner_id"`
		ComputerID             string                          `json:"computer_id"`
		Epoch                  string                          `json:"epoch"`
		Name                   string                          `json:"name"`
		Start                  time.Time                       `json:"start"`
		ProminenceGraceSeconds int                             `json:"prominence_grace_seconds"`
		Beats                  []worldmachine.NewsroomBeatSpec `json:"beats"`
		Policies               []BeatPolicy                    `json:"policies,omitempty"`
	}{
		e.sc.OwnerID, e.sc.ComputerID, e.sc.Epoch, e.sc.Name, e.sc.Start,
		e.sc.ProminenceGraceSeconds, e.sc.Beats, e.sc.Policies,
	}
	return shaHex(mustJSON(core))
}

func deskTrajectoryID(ownerID, computerID, deskID string) string {
	return "newsroom:" + strings.TrimSpace(computerID) + ":" + strings.TrimSpace(deskID)
}

func newDurableEngineScaffold(sc Scenario, opts DurableOptions, wm *worldmachine.Store, proj *editorial.Projection, cur editorial.Cursor, guest *choirstore.Store) *Engine {
	e := &Engine{
		sc:                sc,
		opts:              RunOptions{ProjectionPath: opts.ProjectionPath},
		wm:                wm,
		proj:              proj,
		projPath:          opts.ProjectionPath,
		projEpoch:         sc.Epoch,
		projCursor:        cur,
		emitted:           map[string]string{},
		desks:             map[string]*deskState{},
		incidents:         map[string]*incidentState{},
		captures:          map[string]*captureState{},
		sourceKeys:        map[string]string{},
		predictions:       map[string]*PredictionRecord{},
		research:          map[string]*ResearchRun{},
		publications:      map[string]*PublicationRecord{},
		storiesByDoc:      map[string]*PublicationRecord{},
		storyByIncident:   map[string]*PublicationRecord{},
		prominenceByEvent: map[string]prominenceEntry{},
		nominationByID:    map[string]NominationRecord{},
		front:             newFrontState(),
		openObligations:   map[string]Obligation{},
		lessonSeen:        map[string]bool{},
		processedIDs:      map[string]bool{},
		batchDigests:      map[string]string{},
		commitmentIDs:     map[string]bool{},
		guest:             guest,
		durable:           &durableRuntime{executor: opts.Research},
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
// the latest checkpoint and trajectory records; it never replays processed
// scenario batches. Persisted open obligations are closed as interrupted by a
// restart and never resumed.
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
	guest, err := openGuestStore(opts.GuestStorePath, opts.Fresh)
	if err != nil {
		return nil, err
	}
	cleanup := func(err error) (*Engine, error) {
		_ = guest.Close()
		return nil, err
	}
	wm := guest.WorldMachine(sc.OwnerID, sc.ComputerID)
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
	e := newDurableEngineScaffold(sc, opts, wm, proj, cur, guest)
	frontTID := deskTrajectoryID(sc.OwnerID, sc.ComputerID, worldmachine.NewsroomFrontEntityID)
	traj, err := guest.GetTrajectory(ctx, sc.OwnerID, frontTID)
	if errors.Is(err, choirstore.ErrNotFound) {
		// Fresh durable store: bootstrap the same worldmachine tree/entities
		// as the offline path, create durable desk/front trajectory records,
		// and persist the initial checkpoint at state version 1.
		if err := e.bootstrapDurableWorld(ctx); err != nil {
			return closeProj(err)
		}
		if err := e.createDurableTrajectories(ctx); err != nil {
			return closeProj(err)
		}
		if err := e.persistDurable(ctx, Batch{ID: "", At: sc.Start}); err != nil {
			return closeProj(fmt.Errorf("persist initial durable state: %w", err))
		}
		return e, nil
	}
	if err != nil {
		return closeProj(fmt.Errorf("load front trajectory: %w", err))
	}
	engineRecID := strings.TrimSpace(traj.SubjectRefs["latest_engine_record"])
	if engineRecID == "" {
		return closeProj(fmt.Errorf("front trajectory %s has no latest_engine_record", frontTID))
	}
	rec, err := guest.GetCommitmentRecord(ctx, sc.OwnerID, sc.ComputerID, engineRecID)
	if err != nil {
		return closeProj(fmt.Errorf("load engine checkpoint %s: %w", engineRecID, err))
	}
	if rec == nil || rec.Learning == nil || rec.Learning.DeskTrajectory == nil || len(rec.Learning.DeskTrajectory.State) == 0 {
		return closeProj(fmt.Errorf("engine checkpoint %s is missing or malformed", engineRecID))
	}
	var saved durableEngineSnapshot
	if err := json.Unmarshal(rec.Learning.DeskTrajectory.State, &saved); err != nil {
		return closeProj(fmt.Errorf("decode engine checkpoint %s: %w", engineRecID, err))
	}
	if cur.HeadSequence != saved.ProjectionCursor.HeadSequence || cur.HeadDigest != saved.ProjectionCursor.HeadDigest ||
		cur.Digest != saved.ProjectionCursor.Digest || cur.Epoch != saved.ProjectionCursor.Epoch {
		return closeProj(fmt.Errorf("durable projection cursor %d/%s/%s does not match checkpoint %d/%s/%s",
			cur.HeadSequence, cur.Digest, cur.Epoch,
			saved.ProjectionCursor.HeadSequence, saved.ProjectionCursor.Digest, saved.ProjectionCursor.Epoch))
	}
	if err := e.restoreEngineSnapshot(&saved); err != nil {
		return closeProj(err)
	}
	// Restore distinct front trajectory state.
	frontSnapRecID := strings.TrimSpace(traj.SubjectRefs["latest_snapshot_record"])
	frontRec, err := guest.GetCommitmentRecord(ctx, sc.OwnerID, sc.ComputerID, frontSnapRecID)
	if err != nil || frontRec == nil || frontRec.Learning == nil || frontRec.Learning.DeskTrajectory == nil {
		return closeProj(fmt.Errorf("front trajectory snapshot %s missing: %v", frontSnapRecID, err))
	}
	var frontSnap durableFrontSnapshot
	if err := json.Unmarshal(frontRec.Learning.DeskTrajectory.State, &frontSnap); err != nil {
		return closeProj(fmt.Errorf("decode front trajectory snapshot: %w", err))
	}
	e.front = restoreFront(&frontSnap)
	// Restore each beat desk trajectory snapshot.
	e.incidents = map[string]*incidentState{}
	for _, deskID := range e.deskOrder {
		tid := deskTrajectoryID(sc.OwnerID, sc.ComputerID, deskID)
		deskTraj, err := guest.GetTrajectory(ctx, sc.OwnerID, tid)
		if err != nil {
			return closeProj(fmt.Errorf("load desk trajectory %s: %w", deskID, err))
		}
		snapID := strings.TrimSpace(deskTraj.SubjectRefs["latest_snapshot_record"])
		deskRec, err := guest.GetCommitmentRecord(ctx, sc.OwnerID, sc.ComputerID, snapID)
		if err != nil || deskRec == nil || deskRec.Learning == nil || deskRec.Learning.DeskTrajectory == nil {
			return closeProj(fmt.Errorf("desk trajectory snapshot %s missing: %v", snapID, err))
		}
		var ds durableDeskSnapshot
		if err := json.Unmarshal(deskRec.Learning.DeskTrajectory.State, &ds); err != nil {
			return closeProj(fmt.Errorf("decode desk trajectory %s: %w", deskID, err))
		}
		e.desks[deskID] = restoreDesk(&ds)
	}
	for _, id := range saved.IncidentOrder {
		if inc := e.incidentByID(id); inc != nil {
			e.incidentOrder = append(e.incidentOrder, id)
			e.incidents[id] = inc
		}
	}
	if len(e.incidentOrder) == 0 {
		for _, deskID := range e.deskOrder {
			d := e.desks[deskID]
			for _, incID := range d.incidentOrder {
				if inc := d.incidents[incID]; inc != nil {
					e.incidents[incID] = inc
					e.incidentOrder = append(e.incidentOrder, incID)
				}
			}
		}
	}
	if events, err := proj.Events(ctx); err == nil {
		e.projEvents = events
	} else {
		return closeProj(fmt.Errorf("load projection event log: %w", err))
	}
	// Crash/interruption contract: persisted open obligations close once as
	// interrupted by a restart, never resumed. Persist the closure so a later
	// clean open does not restore them.
	if len(e.openObligations) > 0 {
		closedAt := e.lastBatchAt
		if closedAt.IsZero() {
			closedAt = e.sc.Start
		}
		restart := &RestartRecord{}
		for _, id := range e.obligationOrder {
			ob, ok := e.openObligations[id]
			if !ok {
				continue
			}
			delete(e.openObligations, id)
			if ob.Kind == "research" {
				if run := e.research[ob.QuestionKey]; run != nil && run.Status == "pending" {
					run.Status = "interrupted_by_restart"
					run.ClosedReason = "interrupted by a restart"
					run.CompletedAt = nil
				}
			}
			restart.ClosedObligations = append(restart.ClosedObligations, ClosedObligation{
				ID: ob.ID, Kind: ob.Kind, DeskID: ob.DeskID, QuestionKey: ob.QuestionKey,
				Reason: "interrupted by a restart", Resumed: false, ClosedAt: closedAt,
			})
		}
		e.restart = restart
		e.openObligations = map[string]Obligation{}
		if err := e.persistDurable(ctx, Batch{ID: "", At: closedAt}); err != nil {
			return closeProj(fmt.Errorf("persist interrupted obligation closure: %w", err))
		}
	}
	return e, nil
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
		ID: "desk:research", Kind: worldmachine.EntityDesk, Label: "Research", CreatedAt: e.sc.Start,
	}); err != nil && !errors.Is(err, worldmachine.ErrAlreadyExists) && !errors.Is(err, worldmachine.ErrConflict) {
		return fmt.Errorf("register research desk: %w", err)
	}
	if err := e.wm.PutEntity(ctx, worldmachine.Entity{
		ID: "desk:capture", Kind: worldmachine.EntityDesk, Label: "Capture", CreatedAt: e.sc.Start,
	}); err != nil && !errors.Is(err, worldmachine.ErrAlreadyExists) && !errors.Is(err, worldmachine.ErrConflict) {
		return fmt.Errorf("register capture desk: %w", err)
	}
	return nil
}

func (e *Engine) createDurableTrajectories(ctx context.Context) error {
	for deskID, role := range e.trajectoryDesks() {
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
		if _, err := e.guest.CreateTrajectoryIfAbsent(ctx, rec); err != nil {
			return fmt.Errorf("create %s trajectory %s: %w", role, deskID, err)
		}
	}
	return nil
}

func (e *Engine) commitLearningPayload(ctx context.Context, recordID string, body types.LearningRecord, at time.Time) error {
	if body.Version == 0 {
		body.Version = types.LearningVersion
	}
	if strings.TrimSpace(body.PolicyRev) == "" {
		body.PolicyRev = durablePolicyRev
	}
	if strings.TrimSpace(body.CreatedAt) == "" {
		body.CreatedAt = at.UTC().Format(time.RFC3339Nano)
	}
	inbox := "learning:" + e.sc.OwnerID
	rec := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: recordID,
		Kind: types.CommitmentKindReport, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{
			AgentID: durableLearningSender, ModelID: "offline-newsroom-policy",
			Origin: types.OriginSystem, CommittedAt: at.UTC().Format(time.RFC3339Nano),
			Desk: body.Desk,
		},
		EmitterKind: types.CommitmentEmitterSystem, ComputerID: e.sc.ComputerID,
		Inbox: inbox, SenderInbox: durableLearningSender, Addressee: inbox,
		SubjectRefs: map[string]string{
			"decision_id": body.DecisionID, "stroke": body.Stroke,
			"subject_ref": body.SubjectRef, "record_kind": body.Action,
		},
		Learning: &body,
	}
	req := types.CommitInboxRecordsRequest{
		OwnerID: e.sc.OwnerID, ComputerID: e.sc.ComputerID,
		CommandID: recordID, Records: []types.CommitmentRecord{rec},
	}
	digest, err := choirstore.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		return err
	}
	req.CommandDigest = digest
	_, err = e.guest.CommitInboxRecords(durableCtx(ctx), req)
	return err
}

func (e *Engine) persistCommitmentRecord(ctx context.Context, rec types.CommitmentRecord) error {
	if rec.RecordID == "" {
		return fmt.Errorf("durable commitment record requires record_id")
	}
	_, err := e.guest.AppendCommitmentRecord(durableCtx(ctx), e.sc.OwnerID, e.sc.ComputerID, rec)
	if err != nil {
		return err
	}
	if e.commitmentIDs == nil {
		e.commitmentIDs = map[string]bool{}
	}
	e.commitmentIDs[rec.RecordID] = true
	return nil
}

func (e *Engine) persistDurable(ctx context.Context, batch Batch) error {
	nextVer := e.persistVer + 1
	at := batch.At
	if at.IsZero() {
		at = e.lastBatchAt
	}
	if at.IsZero() {
		at = e.sc.Start
	}
	// Research precommitments/reports are persisted as soon as they are
	// produced (processDurableResearchRequests), so a checkpoint write does
	// not scan earlier research history.
	// One four-stroke learning record per desk update/front edition of this
	// batch, committed through the existing learning inbox machinery. Only
	// wakes appended in this batch are read.
	if batch.ID != "" {
		start := e.batchWakeStart
		if start < 0 || start > len(e.wakes) {
			start = 0
		}
		for _, wake := range e.wakes[start:] {
			if wake.BatchID != batch.ID {
				continue
			}
			action := "desk_trajectory_update"
			if wake.DeskID == worldmachine.NewsroomFrontEntityID {
				action = "front_edition"
			}
			lr := types.LearningRecord{
				Version:      types.LearningVersion,
				DecisionID:   "newsroom:" + batch.ID + ":" + wake.DeskID,
				Stroke:       types.LearningStrokeOutcome,
				Desk:         wake.DeskID,
				SubjectRef:   "newsroom:batch:" + batch.ID,
				Action:       action,
				PolicyRev:    durablePolicyRev,
				EvidenceRefs: append([]string(nil), wake.Evidence...),
				Outcome: &types.LearningOutcome{
					Verdict: "observed", Success: true, Summary: wake.Reason,
					ResultCaptureIDs: append([]string(nil), wake.Evidence...),
				},
				CreatedAt: at.UTC().Format(time.RFC3339Nano),
			}
			recordID := "newsroom:learning:" + lr.DecisionID + ":" + lr.Stroke
			if err := e.commitLearningPayload(ctx, recordID, lr, at); err != nil {
				return fmt.Errorf("persist learning record %s: %w", recordID, err)
			}
		}
	}
	// Snapshot each desk/front trajectory and the engine coordinator in
	// ordinary commitment/learning records, then move each choir.trajectory
	// subject ref to the new snapshot version.
	deskRefs := map[string]string{}
	frontRefID := ""
	for deskID, role := range e.trajectoryDesks() {
		var state []byte
		var err error
		slug := ""
		if role == "front" {
			state, err = json.Marshal(snapshotFront(e.front))
			slug = "front"
		} else {
			d := e.desks[deskID]
			if d == nil {
				continue
			}
			state, err = json.Marshal(snapshotDesk(d))
			slug = d.slug
		}
		if err != nil {
			return fmt.Errorf("marshal %s trajectory snapshot: %w", role, err)
		}
		recordID := fmt.Sprintf("newsroom:snapshot:%s:%020d", shortHash(deskID), nextVer)
		lr := types.LearningRecord{
			Version: types.LearningVersion, DecisionID: recordID,
			Stroke: types.LearningStrokeOutcome, Desk: deskID, SubjectRef: deskID,
			Action: "newsroom_trajectory_snapshot", PolicyRev: durablePolicyRev,
			DeskTrajectory: &types.DeskTrajectorySnapshot{
				Schema: DurableTrajectorySchema, DeskID: deskID, BeatSlug: slug, Role: role,
				StateVersion: nextVer, ProcessedBatches: e.processedBatches,
				LastBatchID: batch.ID, State: state,
			},
			CreatedAt: at.UTC().Format(time.RFC3339Nano),
		}
		if err := e.commitLearningPayload(ctx, recordID, lr, at); err != nil {
			return fmt.Errorf("persist %s trajectory snapshot: %w", role, err)
		}
		deskRefs[deskID] = recordID
		if role == "front" {
			frontRefID = recordID
		}
	}
	engineRecID := fmt.Sprintf("newsroom:engine:%020d", nextVer)
	engineSnap := e.captureEngineSnapshot(nextVer)
	engineRaw, err := json.Marshal(engineSnap)
	if err != nil {
		return fmt.Errorf("marshal engine checkpoint: %w", err)
	}
	engineLR := types.LearningRecord{
		Version: types.LearningVersion, DecisionID: engineRecID,
		Stroke: types.LearningStrokeOutcome, Desk: "newsroom:coordinator", SubjectRef: "newsroom:engine",
		Action: "newsroom_engine_checkpoint", PolicyRev: durablePolicyRev,
		DeskTrajectory: &types.DeskTrajectorySnapshot{
			Schema: DurableStateSchema, DeskID: "newsroom:coordinator", Role: "engine",
			StateVersion: nextVer, ProcessedBatches: e.processedBatches,
			LastBatchID: batch.ID, State: engineRaw,
		},
		CreatedAt: at.UTC().Format(time.RFC3339Nano),
	}
	if err := e.commitLearningPayload(ctx, engineRecID, engineLR, at); err != nil {
		return fmt.Errorf("persist engine checkpoint: %w", err)
	}
	for deskID, snapID := range deskRefs {
		tid := deskTrajectoryID(e.sc.OwnerID, e.sc.ComputerID, deskID)
		patch := map[string]string{
			"latest_snapshot_record": snapID,
			"latest_engine_record":   engineRecID,
			"state_version":          strconv.FormatUint(nextVer, 10),
			"processed_batches":      strconv.Itoa(e.processedBatches),
			"last_batch_id":          batch.ID,
			"last_batch_at":          at.UTC().Format(time.RFC3339Nano),
		}
		if deskID == worldmachine.NewsroomFrontEntityID {
			patch["latest_snapshot_record"] = frontRefID
		}
		if _, err := e.guest.UpdateTrajectorySubjectRefs(ctx, e.sc.OwnerID, tid, patch); err != nil {
			return fmt.Errorf("update trajectory refs %s: %w", deskID, err)
		}
	}
	e.persistVer = nextVer
	return nil
}

// RunDurable runs every scenario batch on a durable guest-store engine and
// returns the deterministic receipt. It is a convenience for tests and local
// receipts; production callers use OpenDurable + incremental Submit/ProcessBatch.
func RunDurable(ctx context.Context, sc Scenario, opts DurableOptions) (Receipt, error) {
	if strings.TrimSpace(opts.GuestStorePath) == "" || strings.TrimSpace(opts.ProjectionPath) == "" {
		dir, err := os.MkdirTemp("", "choir-newsroom-durable-*")
		if err != nil {
			return Receipt{}, err
		}
		defer os.RemoveAll(dir)
		if strings.TrimSpace(opts.GuestStorePath) == "" {
			opts.GuestStorePath = filepath.Join(dir, "guest")
		}
		if strings.TrimSpace(opts.ProjectionPath) == "" {
			opts.ProjectionPath = filepath.Join(dir, "editorial.db")
		}
		opts.Fresh = true
	}
	eng, err := OpenDurable(ctx, sc, opts)
	if err != nil {
		return Receipt{}, err
	}
	defer eng.Close()
	for i := range eng.sc.Batches {
		if err := eng.ProcessBatch(ctx, i); err != nil {
			return Receipt{}, fmt.Errorf("batch %s: %w", eng.sc.Batches[i].ID, err)
		}
	}
	return eng.BuildReceipt(), nil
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
		for _, key := range pq.questionKeys {
			key = strings.ToLower(strings.TrimSpace(key))
			if key == "" {
				continue
			}
			if _, ok := byKey[key]; !ok {
				keyOrder = append(keyOrder, key)
			}
			byKey[key] = append(byKey[key], pq)
		}
	}
	sort.Strings(keyOrder)
	for _, key := range keyOrder {
		pqs := byKey[key]
		fixture, hasFixture := e.fixtureFor(key)
		question := fixture.Question
		if question == "" {
			question = key
		}
		run := e.research[key]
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
		if run != nil {
			// Coalesce additional desk requests into the existing investigation;
			// no duplicate precommitment and no second executor call.
			for _, pq := range pqs {
				req := e.newDurableResearchRequest(key, question, pq, bs.at)
				run.Requests = append(run.Requests, req)
				run.RequestedBy = appendUnique(run.RequestedBy, req.DeskEntityID)
				run.Justification = joinJustifications(run.Justification, req.Justification)
				e.noteOpenQuestion(req, run, run.Status)
				e.attachResearchRunToIncident(req.IncidentID, req.DeskEntityID, req.QuestionKey, run.ID)
				if ch := bs.changes[req.DeskEntityID]; ch != nil {
					if run.Status == "completed" {
						ch.actions = append(ch.actions, "research_completed:"+key)
					} else {
						ch.actions = append(ch.actions, "research_pending:"+key)
					}
				}
			}
			continue
		}
		run = &ResearchRun{
			ID: walkID("research", key), QuestionKey: key, Question: question,
			Status: "pending", StartedAt: bs.at,
		}
		for _, pq := range pqs {
			req := e.newDurableResearchRequest(key, question, pq, bs.at)
			run.Requests = append(run.Requests, req)
			run.RequestedBy = appendUnique(run.RequestedBy, req.DeskEntityID)
			run.Justification = joinJustifications(run.Justification, req.Justification)
		}
		// One deduped cross-desk precommitment record for the canonical question.
		cast := newDurableResearchCast(run, pqs, bs.at)
		run.Casts = []types.CommitmentRecord{cast}
		e.research[key] = run
		e.researchOrder = append(e.researchOrder, key)
		if err := e.persistCommitmentRecord(ctx, cast); err != nil {
			return fmt.Errorf("persist research precommit %s: %w", key, err)
		}
		result, err := e.researchExecutor().Execute(ctx, e.durableResearchInput(run))
		if err != nil {
			return fmt.Errorf("research executor %s: %w", key, err)
		}
		if result.Pending {
			obID := walkID("obligation", "research", key)
			ob := Obligation{
				ID: obID, Kind: "research", DeskID: run.RequestedBy[0], QuestionKey: key,
				ResearchRunID: run.ID, OpenedAt: bs.at,
			}
			e.openObligations[obID] = ob
			e.obligationOrder = append(e.obligationOrder, obID)
		} else {
			e.completeDurableResearchRun(run, result, bs.at)
			for _, rep := range run.Reports {
				if err := e.persistCommitmentRecord(ctx, rep); err != nil {
					return fmt.Errorf("persist research report %s: %w", rep.RecordID, err)
				}
			}
		}
		_ = hasFixture
		for _, req := range run.Requests {
			e.noteOpenQuestion(req, run, run.Status)
			e.attachResearchRunToIncident(req.IncidentID, req.DeskEntityID, req.QuestionKey, run.ID)
			if ch := bs.changes[req.DeskEntityID]; ch != nil {
				if run.Status == "completed" {
					ch.actions = append(ch.actions, "research_completed:"+key)
				} else {
					ch.actions = append(ch.actions, "research_pending:"+key)
				}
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

func newDurableResearchCast(run *ResearchRun, pqs []pendingQuestion, at time.Time) types.CommitmentRecord {
	atStr := at.UTC().Format(time.RFC3339Nano)
	p := 0.7
	desks := []string{}
	incidents := []string{}
	captures := []string{}
	reasons := []string{}
	for _, pq := range pqs {
		desks = appendUnique(desks, pq.deskID)
		incidents = appendUnique(incidents, pq.incidentID)
		captures = appendUnique(captures, pq.captureID)
		if r := strings.TrimSpace(pq.reason); r != "" {
			reasons = appendUnique(reasons, r)
		}
	}
	sort.Strings(desks)
	sort.Strings(captures)
	subjectRefs := map[string]string{
		"question_key": run.QuestionKey,
		"desk_ids":     strings.Join(desks, ","),
	}
	if len(incidents) > 0 {
		subjectRefs["incident_id"] = incidents[0]
	}
	return types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1,
		RecordID: "research:cast:" + run.ID,
		Kind:     types.CommitmentKindPrecommit,
		Prediction: types.CommitmentPrediction{
			Hypothesis: run.Question, CommittedAt: atStr,
		},
		Observation: types.CommitmentObservation{
			Excerpt: strings.Join(reasons, " | "), SourceRef: strings.Join(captures, ","), ObservedAt: atStr,
		},
		Scores: []types.CommitmentScore{}, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{
			AgentID: "desk:research", ModelID: "offline-newsroom-policy",
			CommittedAt: atStr, Desk: "desk:research",
		},
		Precommit: &types.CommitmentPrecommit{
			Question:     run.Question,
			Distribution: map[string]float64{"answer": 0.7, "unknown": 0.3},
			Resolver:     "desk:research", ForecastKind: "research_question",
		},
		EmitterKind: types.CommitmentEmitterAgent, Addressee: "desk:research",
		EvidenceRefs: captures, SubjectRefs: subjectRefs, PSuccess: &p,
	}
}

func (e *Engine) durableResearchInput(run *ResearchRun) ResearchInput {
	ids := make([]string, 0, len(e.captures))
	for id := range e.captures {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	evidence := make([]ResearchEvidence, 0, len(ids))
	for _, id := range ids {
		c := e.captures[id]
		if c == nil {
			continue
		}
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

func (e *Engine) completeDurableResearchRun(run *ResearchRun, result ResearchResult, at time.Time) {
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
		run.Reports = append(run.Reports, newDurableResearchReport(req, run, result, parentID, at))
	}
	if obID := walkID("obligation", "research", run.QuestionKey); e.openObligations[obID].ID != "" {
		delete(e.openObligations, obID)
	}
}

func newDurableResearchReport(req ResearchRequest, run *ResearchRun, result ResearchResult, parentID string, at time.Time) types.CommitmentRecord {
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
		RecordID: "research:report:" + req.ID,
		Kind:     types.CommitmentKindReport,
		Prediction: types.CommitmentPrediction{
			Hypothesis: result.Answer, CommittedAt: atStr,
		},
		Observation: types.CommitmentObservation{
			Excerpt: result.Answer, SourceRef: sourceRef, ObservedAt: atStr,
		},
		Scores: []types.CommitmentScore{}, Discrepancy: types.DiscrepancyAnswered,
		Provenance: types.CommitmentProvenance{
			AgentID: "desk:research", ModelID: "offline-evidence-research",
			ContextRef: run.ID, CommittedAt: atStr, ResolvedAt: atStr, Desk: "desk:research",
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
		SubjectRefs: map[string]string{
			"question_key": run.QuestionKey, "incident_id": req.IncidentID,
		},
		Final: true,
	}
}
