package newsroom

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/editorial"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	choirstore "github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

type evidenceWriter interface {
	Cite(context.Context, worldmachine.Citation) error
	Learn(context.Context, worldmachine.Event, []string) error
}

// Resolve at write time because durable batches swap wm for a staged store.
// An explicit writer allows replay tests to inject evidence refusals.
func (e *Engine) evidenceSink() evidenceWriter {
	if e.evidence != nil {
		return e.evidence
	}
	return e.wm
}

// Engine is one deterministic replay instance. It owns no background work,
// performs no network calls, and writes only the local editorial projection
// file chosen by the caller.
type Engine struct {
	reopenErr error // A failed active batch invalidates replay until a fresh open.
	sc        Scenario
	opts      RunOptions

	wm        *worldmachine.Store
	evidence  evidenceWriter
	proj      *editorial.Projection
	projPath  string
	projEpoch string

	projEvents []editorial.Event
	projSeq    uint64
	projCursor editorial.Cursor
	emitted    map[string]string

	processedBatches int
	lastBatchAt      time.Time

	desks     map[string]*deskState
	deskOrder []string

	incidents     map[string]*incidentState
	incidentOrder []string

	captures   map[string]*captureState
	sourceKeys map[string]string

	predictions     map[string]*PredictionRecord
	predictionOrder []string

	wakes            []WakeRecord
	research         map[string]*ResearchRun
	researchOrder    []string
	latestByQuestion map[string]*ResearchRun // derived from durable receipt order

	publications     map[string]*PublicationRecord
	publicationOrder []string
	storiesByDoc     map[string]*PublicationRecord
	storyByIncident  map[string]*PublicationRecord

	prominenceByEvent map[string]prominenceEntry

	nominations    []NominationRecord
	nominationByID map[string]NominationRecord

	front *frontState

	editions      []EditionRecord
	witnessStates []editionWitnessState

	lessons    []LessonRecord
	lessonSeen map[string]bool
	scores     []ScoreRecord

	deliveryOutcomes []DeliveryOutcome
	conflicts        []ConflictRecord
	noops            []NoOpRecord

	openObligations map[string]Obligation
	obligationOrder []string

	restart            *RestartRecord
	interruptedBatches map[string]InterruptedBatchRecord
	// Derived from validated retained intents on every reopen. These identities
	// prevent replay but cannot be cited as committed world evidence.
	interruptedCaptures map[string]*captureState
	interruptedSources  map[string]string

	// Durable guest-store adapter state (nil for the original in-memory
	// offline replay). guest is the disposable or persisted internal/store
	// SQLite state.db; durable owns paths/executor/trajectory indexes.
	guest          *choirstore.Store
	durable        *durableRuntime
	currentBatch   string
	processedIDs   map[string]bool
	batchDigests   map[string]string
	persistVer     uint64
	intentInbox    string
	intentInboxSeq int64
	noOpInbox       string
	noOpInboxSeq    int64
	noOpAuditDigest string
	batchIndexRoot  string
	batchIndexCount uint64
	commitmentIDs   map[string]bool
	// batchWakeStart indexes wakes appended in the current batch so durable
	// learning records do not scan the full wake history on each wake.
	batchWakeStart int
}

// LoadScenarioFile reads and validates one sealed scenario JSON file.
func LoadScenarioFile(path string) (Scenario, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Scenario{}, err
	}
	var sc Scenario
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sc); err != nil {
		return Scenario{}, fmt.Errorf("decode scenario %s: %w", path, err)
	}
	sc, err = normalizeScenario(sc)
	if err != nil {
		return Scenario{}, err
	}
	return sc, nil
}

func normalizeScenario(sc Scenario) (Scenario, error) {
	return normalizeScenarioWithHistory(sc, false)
}

func normalizeScenarioWithHistory(sc Scenario, haveDelivery bool) (Scenario, error) {
	if sc.Research == nil {
		sc.Research = []ResearchFixture{}
	}
	if strings.TrimSpace(sc.Schema) == "" {
		sc.Schema = ScenarioSchema
	}
	if sc.Schema != ScenarioSchema {
		return Scenario{}, fmt.Errorf("scenario schema %q is not %q", sc.Schema, ScenarioSchema)
	}
	sc.Name = strings.TrimSpace(sc.Name)
	if sc.Name == "" {
		sc.Name = "unnamed-newsroom-scenario"
	}
	sc.OwnerID = strings.TrimSpace(sc.OwnerID)
	sc.ComputerID = strings.TrimSpace(sc.ComputerID)
	sc.Epoch = strings.TrimSpace(sc.Epoch)
	if sc.OwnerID == "" || sc.ComputerID == "" || sc.Epoch == "" {
		return Scenario{}, fmt.Errorf("scenario owner_id, computer_id and epoch are required")
	}
	if sc.Start.IsZero() {
		return Scenario{}, fmt.Errorf("scenario start is required")
	}
	sc.Start = sc.Start.UTC()
	if sc.ProminenceGraceSeconds <= 0 {
		sc.ProminenceGraceSeconds = int((15 * time.Minute).Seconds())
	}
	if len(sc.Beats) == 0 {
		return Scenario{}, fmt.Errorf("scenario needs at least one beat")
	}
	seenBeats := map[string]bool{}
	for i := range sc.Beats {
		slug, err := worldmachine.NormalizeBeatSlug(sc.Beats[i].Slug)
		if err != nil {
			return Scenario{}, fmt.Errorf("beat %d: %w", i, err)
		}
		if seenBeats[slug] {
			return Scenario{}, fmt.Errorf("duplicate beat slug %q", slug)
		}
		seenBeats[slug] = true
		sc.Beats[i].Slug = slug
		if strings.TrimSpace(sc.Beats[i].Label) == "" {
			sc.Beats[i].Label = slug
		}
		if len(sc.Beats[i].TopicEntities) == 0 && len(sc.Beats[i].TopicTags) == 0 {
			return Scenario{}, fmt.Errorf("beat %q has no topic entities or tags", slug)
		}
	}
	for i := range sc.Policies {
		sc.Policies[i].Slug = strings.ToLower(strings.TrimSpace(sc.Policies[i].Slug))
		if !seenBeats[sc.Policies[i].Slug] {
			return Scenario{}, fmt.Errorf("policy for unknown beat %q", sc.Policies[i].Slug)
		}
		if sc.Policies[i].CorroborationMinutes <= 0 {
			sc.Policies[i].CorroborationMinutes = 60
		}
		if sc.Policies[i].FollowupMinutes <= 0 {
			sc.Policies[i].FollowupMinutes = 360
		}
	}
	seenResearch := map[string]bool{}
	for i := range sc.Research {
		f := &sc.Research[i]
		f.QuestionKey = strings.TrimSpace(f.QuestionKey)
		f.Question = strings.TrimSpace(f.Question)
		if f.QuestionKey == "" || f.Question == "" {
			return Scenario{}, fmt.Errorf("research fixture %d needs question_key and question", i)
		}
		if seenResearch[f.QuestionKey] {
			return Scenario{}, fmt.Errorf("duplicate research fixture %q", f.QuestionKey)
		}
		seenResearch[f.QuestionKey] = true
		f.Answer = strings.TrimSpace(f.Answer)
		f.EvidenceSource = strings.TrimSpace(f.EvidenceSource)
		sort.Strings(f.EvidenceCaptureIDs)
	}
	if len(sc.Batches) == 0 {
		return Scenario{}, fmt.Errorf("scenario needs at least one batch")
	}
	seenBatch := map[string]bool{}
	var lastClock time.Time
	for i := range sc.Batches {
		b := &sc.Batches[i]
		b.ID = strings.TrimSpace(b.ID)
		if b.ID == "" {
			return Scenario{}, fmt.Errorf("batch %d needs an id", i)
		}
		if seenBatch[b.ID] {
			return Scenario{}, fmt.Errorf("duplicate batch id %q", b.ID)
		}
		seenBatch[b.ID] = true
		if b.At.IsZero() {
			return Scenario{}, fmt.Errorf("batch %s needs at", b.ID)
		}
		b.At = b.At.UTC()
		if i > 0 && !b.At.After(lastClock) {
			return Scenario{}, fmt.Errorf("batch %s must follow the previous batch and its edition", b.ID)
		}
		lastClock = b.At
		haveDelivery = haveDelivery || len(b.Deliveries) > 0
		seenDelivery := map[string]bool{}
		for j := range b.Deliveries {
			d := &b.Deliveries[j]
			d.DeliveryID = strings.TrimSpace(d.DeliveryID)
			d.CaptureID = strings.TrimSpace(d.CaptureID)
			d.Publisher = strings.ToLower(strings.TrimSpace(d.Publisher))
			d.URL = strings.TrimSpace(d.URL)
			d.Title = strings.TrimSpace(d.Title)
			d.Body = strings.TrimSpace(d.Body)
			d.Kind = strings.ToLower(strings.TrimSpace(d.Kind))
			if d.DeliveryID == "" || d.CaptureID == "" || d.Publisher == "" || d.URL == "" || d.Title == "" {
				return Scenario{}, fmt.Errorf("batch %s delivery %d missing delivery_id/capture_id/publisher/url/title", b.ID, j)
			}
			if seenDelivery[d.DeliveryID] {
				return Scenario{}, fmt.Errorf("batch %s duplicate delivery id %q", b.ID, d.DeliveryID)
			}
			seenDelivery[d.DeliveryID] = true
			if d.DeliveredAt.IsZero() {
				d.DeliveredAt = b.At
			} else {
				d.DeliveredAt = d.DeliveredAt.UTC()
			}
			if d.AvailableAt.IsZero() {
				d.AvailableAt = d.DeliveredAt
			} else {
				d.AvailableAt = d.AvailableAt.UTC()
			}
			if d.DeliveredAt.After(b.At) || d.AvailableAt.After(d.DeliveredAt) {
				return Scenario{}, fmt.Errorf("batch %s needs availability <= delivery <= batch time", b.ID)
			}
			if d.PublishedAt != "" {
				published, err := parseCaptureTime(d.PublishedAt)
				if err != nil || published.After(d.AvailableAt) {
					return Scenario{}, fmt.Errorf("batch %s invalid publication time", b.ID)
				}
				d.PublishedAt = published.Format(time.RFC3339Nano)
			}
			d.ProvenanceLabels = normalizeStrings(d.ProvenanceLabels)
			for _, label := range d.ProvenanceLabels {
				if strings.Contains(label, ",") || worldmachine.IsOwnerPrivateLabel(label) {
					return Scenario{}, fmt.Errorf("batch %s invalid public provenance", b.ID)
				}
			}
			sort.Strings(d.ProvenanceLabels)
			d.Entities = normalizeStrings(d.Entities)
			d.Questions = normalizeStrings(d.Questions)
			for q := range d.Questions {
				d.Questions[q] = strings.ToLower(d.Questions[q])
			}
		}
		if b.Edition != nil {
			b.Edition.ID = strings.TrimSpace(b.Edition.ID)
			if b.Edition.ID == "" {
				return Scenario{}, fmt.Errorf("batch %s edition needs id", b.ID)
			}
			if b.Edition.Clock.IsZero() {
				b.Edition.Clock = b.At
			} else {
				b.Edition.Clock = b.Edition.Clock.UTC()
			}
			if !haveDelivery || b.Edition.Clock.Before(b.At) {
				return Scenario{}, fmt.Errorf("batch %s edition needs preceding evidence and a clock at or after arrival", b.ID)
			}
			lastClock = b.Edition.Clock
		}
	}
	return sc, nil
}

// Open creates a replay engine from scratch for scenario sc.
func Open(ctx context.Context, sc Scenario, opts RunOptions) (*Engine, error) {
	sc, err := normalizeScenario(sc)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.ProjectionPath) == "" {
		return nil, fmt.Errorf("ProjectionPath is required")
	}
	wm := worldmachine.NewStore(objectgraph.NewMemoryStore(), worldmachine.Scope{OwnerID: sc.OwnerID, ComputerID: sc.ComputerID})
	if _, err := worldmachine.BootstrapNewsroomTree(ctx, wm, sc.Beats, sc.Start); err != nil {
		return nil, fmt.Errorf("bootstrap newsroom tree: %w", err)
	}
	if _, err := worldmachine.EnsureCorpusEntity(ctx, wm, sc.Start); err != nil {
		return nil, fmt.Errorf("ensure corpus entity: %w", err)
	}
	if err := wm.PutEntity(ctx, worldmachine.Entity{
		ID:        fixtureResearchActor,
		Kind:      worldmachine.EntityDesk,
		Label:     "Research",
		CreatedAt: sc.Start,
	}); err != nil {
		return nil, fmt.Errorf("register research desk: %w", err)
	}
	if err := wm.PutEntity(ctx, worldmachine.Entity{
		ID:        "desk:capture",
		Kind:      worldmachine.EntityDesk,
		Label:     "Capture",
		CreatedAt: sc.Start,
	}); err != nil {
		return nil, fmt.Errorf("register capture desk: %w", err)
	}
	// Sequence numbers start at one. Reserve a new regular path before
	// SQLite can initialize a schema or recover an unrelated journal.
	path, err := filepath.Abs(strings.TrimSpace(opts.ProjectionPath))
	if err != nil {
		return nil, err
	}
	if strings.ContainsAny(path, "?#%") {
		return nil, errors.New("projection path must be a plain filename")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return nil, err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("cannot establish absence of projection %s", suffix)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, fmt.Errorf("reserve fresh projection: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	opts.ProjectionPath = path
	proj, err := editorial.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open editorial projection: %w", err)
	}
	cur, err := proj.Cursor(ctx)
	if err != nil {
		_ = proj.Close()
		return nil, fmt.Errorf("read projection cursor: %w", err)
	}
	e := &Engine{
		sc:                sc,
		opts:              opts,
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
	}
	policies := map[string]BeatPolicy{}
	for _, p := range sc.Policies {
		policies[p.Slug] = p
	}
	for _, spec := range sc.Beats {
		slug, err := worldmachine.NormalizeBeatSlug(spec.Slug)
		if err != nil {
			_ = proj.Close()
			return nil, err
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
			id:            id,
			slug:          slug,
			label:         spec.Label,
			policy:        pol,
			topicEntities: topics,
			incidents:     map[string]*incidentState{},
		}
		e.desks[id] = d
		e.deskOrder = append(e.deskOrder, id)
	}
	return e, nil
}

// RunOffline opens a fresh engine, runs every batch and returns the receipt.
func RunOffline(ctx context.Context, sc Scenario, opts RunOptions) (Receipt, error) {
	sc, err := normalizeScenario(sc)
	if err != nil {
		return Receipt{}, err
	}
	if strings.TrimSpace(opts.ProjectionPath) == "" {
		dir, err := os.MkdirTemp("", "choir-newsroom-replay-*")
		if err != nil {
			return Receipt{}, err
		}
		defer os.RemoveAll(dir)
		opts.ProjectionPath = filepath.Join(dir, "editorial.db")
	}
	eng, err := Open(ctx, sc, opts)
	if err != nil {
		return Receipt{}, err
	}
	defer eng.Close()
	for i := range sc.Batches {
		if err := eng.ProcessBatch(ctx, i); err != nil {
			return Receipt{}, fmt.Errorf("batch %s: %w", sc.Batches[i].ID, err)
		}
	}
	return eng.BuildReceipt(), nil
}

func (e *Engine) Close() error {
	if e == nil {
		return nil
	}
	var err error
	if e.proj != nil {
		err = e.proj.Close()
		e.proj = nil
	}
	if e.guest != nil {
		if gerr := e.guest.Close(); err == nil {
			err = gerr
		}
		e.guest = nil
	}
	return err
}

func (e *Engine) scenario() Scenario { return e.sc }

// ProcessBatch processes one scenario batch in order. Batches are atomic at
// the replay boundary: all deliveries, coalesced research, desk decisions,
// due mechanical settlements, front inbox intake and an optional edition are
// applied before processedBatches advances.
func (e *Engine) ProcessBatch(ctx context.Context, idx int) error {
	if e.reopenErr != nil {
		return e.reopenErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if idx != e.processedBatches {
		return fmt.Errorf("batch index %d is not the next batch %d", idx, e.processedBatches)
	}
	if idx < 0 || idx >= len(e.sc.Batches) {
		return fmt.Errorf("batch index %d out of range", idx)
	}
	return e.processScenarioBatch(ctx, e.sc.Batches[idx])
}

// processScenarioBatch is ProcessBatch's body split out so the durable
// adapter can process an incremental production-shaped batch through the same
// deterministic policy and persistence boundary. Durable batches run inside
// the staged guest + editorial transaction wrapper; offline batches keep the
// original in-memory path.
func (e *Engine) processScenarioBatch(ctx context.Context, batch Batch) error {
	if e.reopenErr != nil {
		return e.reopenErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if batch.ID != "" {
		prev, found, err := e.lookupAcceptedBatchDigest(ctx, batch.ID)
		if err != nil {
			return err
		}
		if found {
			if prev != "" && prev != shaHex(mustJSON(batch)) {
				return fmt.Errorf("newsroom batch %q conflicts with already accepted batch content", batch.ID)
			}
			return nil
		}
	}
	if e.durable != nil {
		return e.processDurableBatchRun(ctx, batch)
	}
	err := e.processScenarioBatchCore(ctx, batch)
	e.reopenErr = err
	return err
}

func (e *Engine) processScenarioBatchCore(ctx context.Context, batch Batch) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if batch.ID != "" && e.processedIDs[batch.ID] {
		return nil
	}
	at := batch.At.UTC()
	e.currentBatch = batch.ID
	e.batchWakeStart = len(e.wakes)
	bs := &batchState{batch: batch, at: at, changes: map[string]*batchDesk{}}

	for _, d := range batch.Deliveries {
		if err := e.processDelivery(ctx, bs, d); err != nil {
			return fmt.Errorf("delivery %s: %w", d.DeliveryID, err)
		}
	}
	if err := e.processResearchRequests(ctx, bs); err != nil {
		return err
	}
	// Each affected beat wakes at most once for the whole batch.
	for _, deskID := range bs.changeOrder {
		ch := bs.changes[deskID]
		if ch == nil || len(ch.evidence) == 0 {
			continue
		}
		desk := e.desks[deskID]
		if desk == nil {
			continue
		}
		if err := e.wakeDesk(ctx, bs, desk, ch); err != nil {
			return fmt.Errorf("wake %s: %w", deskID, err)
		}
	}
	// Mechanical host settlement at the batch clock (never a desk wake).
	if err := e.settleDueAt(ctx, at); err != nil {
		return fmt.Errorf("settle due forecasts: %w", err)
	}
	// Front inbox intake: duplicates/unchanged nominations are no-ops and do
	// not wake the front editor.
	if batch.RedeliverLastNomination && e.front.lastNominationID != "" {
		e.front.inbox = append(e.front.inbox, e.front.lastNominationID)
	}
	e.processFrontInbox(at)

	if batch.Edition != nil {
		if err := e.runEdition(ctx, bs, *batch.Edition); err != nil {
			return fmt.Errorf("edition %s: %w", batch.Edition.ID, err)
		}
	}
	if batch.Tick {
		e.noops = append(e.noops, NoOpRecord{
			BatchID: batch.ID, At: at, Kind: "clock_tick",
			Reason: "clock tick alone did not wake a desk or create an edition",
		})
	}
	if len(batch.Deliveries) == 0 && batch.Edition == nil && !batch.Tick {
		e.noops = append(e.noops, NoOpRecord{
			BatchID: batch.ID, At: at, Kind: "empty_batch",
			Reason: "batch had no material delivery, tick or edition",
		})
	}
	e.processedBatches++
	e.lastBatchAt = at
	if batch.ID != "" && e.durable == nil {
		if e.processedIDs == nil {
			e.processedIDs = map[string]bool{}
		}
		e.processedIDs[batch.ID] = true
		if e.batchDigests == nil {
			e.batchDigests = map[string]string{}
		}
		e.batchDigests[batch.ID] = shaHex(mustJSON(batch))
	}
	e.currentBatch = ""
	return nil
}

// Archive returns the durable resume state, or a zero archive after a batch failure.
func (e *Engine) Archive() Archive {
	if e.reopenErr != nil {
		return Archive{}
	}
	arc := Archive{
		Schema:           ArchiveSchema,
		Scenario:         e.sc,
		ProcessedBatches: e.processedBatches,
	}
	for _, id := range e.obligationOrder {
		if ob, ok := e.openObligations[id]; ok {
			arc.OpenObligations = append(arc.OpenObligations, ob)
		}
	}
	body := arc
	body.Digest = ""
	arc.Digest = shaHex(mustJSON(body))
	return arc
}

// Resume rebuilds the processed prefix from the sealed archive and closes any
// open obligations as interrupted by a restart without resuming them.
func Resume(ctx context.Context, arc Archive, opts RunOptions) (*Engine, error) {
	if arc.Schema != ArchiveSchema {
		return nil, fmt.Errorf("archive schema %q is not %q", arc.Schema, ArchiveSchema)
	}
	if arc.ProcessedBatches < 0 || arc.ProcessedBatches > len(arc.Scenario.Batches) {
		return nil, fmt.Errorf("archive processed_batches %d out of range", arc.ProcessedBatches)
	}
	body := arc
	body.Digest = ""
	encoded, err := json.Marshal(body)
	if err != nil || arc.Digest != shaHex(encoded) {
		return nil, errors.New("archive digest mismatch")
	}
	eng, err := Open(ctx, arc.Scenario, opts)
	if err != nil {
		return nil, err
	}
	for i := 0; i < arc.ProcessedBatches; i++ {
		if err := eng.ProcessBatch(ctx, i); err != nil {
			_ = eng.Close()
			return nil, fmt.Errorf("resume replay batch %d: %w", i, err)
		}
	}
	replayed := eng.Archive()
	if replayed.Digest != arc.Digest {
		_ = eng.Close()
		return nil, errors.New("archive differs from replayed prefix")
	}
	closedAt := eng.lastBatchAt
	if closedAt.IsZero() {
		closedAt = eng.sc.Start
	}
	if len(arc.OpenObligations) > 0 {
		restart := &RestartRecord{}
		for _, ob := range replayed.OpenObligations {
			if _, ok := eng.openObligations[ob.ID]; !ok {
				continue
			}
			delete(eng.openObligations, ob.ID)
			if ob.Kind == inquiryKind {
				if run := eng.research[ob.QuestionKey]; run != nil && run.Status == "pending" {
					run.Status = "interrupted_by_restart"
					run.ClosedReason = "interrupted by a restart"
					run.CompletedAt = nil
				}
			}
			restart.ClosedObligations = append(restart.ClosedObligations, ClosedObligation{
				ID:          ob.ID,
				Kind:        ob.Kind,
				DeskID:      ob.DeskID,
				QuestionKey: ob.QuestionKey,
				Reason:      "interrupted by a restart",
				Resumed:     false,
				ClosedAt:    closedAt,
			})
		}
		eng.restart = restart
	}
	return eng, nil
}

func (e *Engine) processDelivery(ctx context.Context, bs *batchState, d Delivery) error {
	deliveredAt := d.DeliveredAt
	if deliveredAt.IsZero() {
		deliveredAt = bs.at
	}
	deliveredAt = deliveredAt.UTC()
	availableAt := d.AvailableAt
	if availableAt.IsZero() {
		availableAt = deliveredAt
	}
	availableAt = availableAt.UTC()
	digest := deliveryDigest(d)
	sourceKey := d.Publisher + "|" + normalizeURL(d.URL)

	existing := e.captures[d.CaptureID]
	if existing == nil {
		existing = e.interruptedCaptures[d.CaptureID]
	}
	if existing != nil {
		if existing.digest != digest {
			e.conflicts = append(e.conflicts, ConflictRecord{
				DeliveryID: d.DeliveryID, CaptureID: d.CaptureID,
				Reason:         "conflicting content for existing capture_id",
				ExistingDigest: existing.digest, NewDigest: digest,
			})
			e.noops = append(e.noops, NoOpRecord{
				BatchID: bs.batch.ID, At: bs.at, Kind: "capture_conflict", Ref: d.CaptureID,
				Reason: "conflicting duplicate capture refused; existing evidence retained",
			})
			e.deliveryOutcomes = append(e.deliveryOutcomes, DeliveryOutcome{
				DeliveryID: d.DeliveryID, CaptureID: d.CaptureID, BatchID: bs.batch.ID, At: bs.at,
				Status: "conflict", BeatID: existing.beatID, IncidentID: existing.incidentID,
				Material: false, Reason: "conflicting content for existing capture_id",
			})
			return nil
		}
		e.noops = append(e.noops, NoOpRecord{
			BatchID: bs.batch.ID, At: bs.at, Kind: "duplicate_capture", Ref: d.CaptureID,
			Reason: "identical capture already processed",
		})
		e.deliveryOutcomes = append(e.deliveryOutcomes, DeliveryOutcome{
			DeliveryID: d.DeliveryID, CaptureID: d.CaptureID, BatchID: bs.batch.ID, At: bs.at,
			Status: "duplicate_capture", BeatID: existing.beatID, IncidentID: existing.incidentID,
			Material: false, Reason: "identical capture already processed",
		})
		return nil
	}
	priorID, seenSource := e.sourceKeys[sourceKey]
	if !seenSource {
		// A URL can be a rolling page. Only the same normalized content under
		// a fresh capture ID is an interrupted repost.
		copy := d
		copy.CaptureID = ""
		priorID, seenSource = e.interruptedSources[deliveryDigest(copy)]
	}
	if seenSource {
		prior := e.captures[priorID]
		e.noops = append(e.noops, NoOpRecord{
			BatchID: bs.batch.ID, At: bs.at, Kind: "duplicate_source", Ref: priorID,
			Reason: "same publisher and URL already captured",
		})
		beatID, incidentID := "", ""
		if prior != nil {
			beatID, incidentID = prior.beatID, prior.incidentID
		}
		e.deliveryOutcomes = append(e.deliveryOutcomes, DeliveryOutcome{
			DeliveryID: d.DeliveryID, CaptureID: d.CaptureID, BatchID: bs.batch.ID, At: bs.at,
			Status: "duplicate_source", BeatID: beatID, IncidentID: incidentID,
			Material: false, Reason: "same publisher and URL already captured",
		})
		return nil
	}

	tokens := tokenSet(d.Title + " " + d.Body)
	isCorrection := isCorrectionDelivery(d)
	isGuide := isWatchGuideDelivery(d)
	snap, err := e.wm.Snapshot(ctx)
	if err != nil {
		return err
	}
	beatID, beatSlug := worldmachine.ResolveBeatForSnapshot(snap, d.Entities, nil)
	desk := e.desks[beatID]
	if desk == nil {
		e.noops = append(e.noops, NoOpRecord{
			BatchID: bs.batch.ID, At: bs.at, Kind: "unrouted_capture", Ref: d.CaptureID,
			Reason: "no registered beat matched; offbeats/unmatched evidence is preserved outside this replay",
		})
		e.deliveryOutcomes = append(e.deliveryOutcomes, DeliveryOutcome{
			DeliveryID: d.DeliveryID, CaptureID: d.CaptureID, BatchID: bs.batch.ID, At: bs.at,
			Status: "unrouted", BeatID: beatID, Material: false,
			Reason: "no registered beat matched",
		})
		return nil
	}

	inc := e.matchIncident(desk, d.Entities, tokens, isCorrection)
	isNewIncident := false
	if inc == nil {
		isNewIncident = true
		incID := "incident:" + beatSlug + ":" + shortHash(d.CaptureID)
		inc = &incidentState{
			id:             incID,
			outcomeEventID: worldmachine.CaptureOutcomeEventID(d.CaptureID),
			beatID:         beatID,
			beatSlug:       beatSlug,
			desk:           desk,
			title:          d.Title,
			entities:       normalizeStrings(d.Entities),
			tokens:         cloneSet(tokens),
			captureSet:     map[string]bool{},
			accounted:      map[string]bool{},
			publisherSet:   map[string]bool{},
			citedSet:       map[string]bool{},
			firstAt:        deliveredAt,
			lastAt:         deliveredAt,
		}
		desk.incidents[inc.id] = inc
		desk.incidentOrder = append(desk.incidentOrder, inc.id)
		e.incidents[inc.id] = inc
		e.incidentOrder = append(e.incidentOrder, inc.id)
	} else {
		for _, ent := range d.Entities {
			if !containsString(inc.entities, ent) {
				inc.entities = append(inc.entities, ent)
			}
		}
		sort.Strings(inc.entities)
		for tok := range tokens {
			inc.tokens[tok] = true
		}
		inc.lastAt = deliveredAt
	}
	if inc.title == "" {
		inc.title = d.Title
	}
	if inc.firstAt.IsZero() {
		inc.firstAt = deliveredAt
	}
	if inc.lastAt.Before(deliveredAt) {
		inc.lastAt = deliveredAt
	}

	sourceID := worldmachine.CaptureSourceID(d.CaptureID)
	metadata := map[string]string{
		"url": d.URL, "available_at": availableAt.Format(time.RFC3339Nano), "delivery_id": d.DeliveryID,
	}
	bodyRef := d.BodyRef
	if bodyRef == "" {
		bodyRef = "offline:" + d.CaptureID
	}
	if e.durable != nil || len(d.ProvenanceLabels) > 0 {
		labels := normalizeStrings(append([]string{worldmachine.WorldUntrustedLabel}, d.ProvenanceLabels...))
		sort.Strings(labels)
		metadata["provenance_labels"] = strings.Join(labels, ",")
	}
	if d.DocHash != "" {
		metadata["doc_hash"] = d.DocHash
	}
	if d.SourceFeedID != "" {
		metadata["source_feed_id"] = d.SourceFeedID
	}
	if d.PublishedAt != "" {
		metadata["published_at"] = d.PublishedAt
	}
	if err := e.wm.Arrive(ctx, worldmachine.Source{
		ID:              sourceID,
		ArrivedAt:       deliveredAt,
		BodyRef:         bodyRef,
		OriginPublisher: d.Publisher,
		Mentions:        d.Entities,
		Metadata:        metadata,
	}); err != nil {
		return err
	}
	if isNewIncident {
		if err := e.wm.OpenOutcomeEvent(ctx, worldmachine.Event{
			Envelope: worldmachine.EventEnvelope{
				ID:               inc.outcomeEventID,
				AuthorEntityID:   "desk:capture",
				Stroke:           worldmachine.StrokeOutcome,
				Tense:            worldmachine.TenseNowcast,
				BackingKind:      worldmachine.BackingSources,
				InterventionMode: worldmachine.InterventionBaseline,
				CreatedAt:        deliveredAt,
				Span:             worldmachine.TimeSpan{Start: deliveredAt},
				JoinedEntities:   inc.entities,
			},
		}); err != nil {
			return fmt.Errorf("open outcome event: %w", err)
		}
	}
	if err := e.wm.Attach(ctx, sourceID, inc.outcomeEventID, "desk:capture", deliveredAt); err != nil {
		return fmt.Errorf("attach source: %w", err)
	}

	cap := &captureState{
		delivery:       d,
		captureID:      d.CaptureID,
		digest:         digest,
		sourceID:       sourceID,
		outcomeEventID: inc.outcomeEventID,
		incidentID:     inc.id,
		beatID:         beatID,
		beatSlug:       beatSlug,
		sourceKey:      sourceKey,
		deliveredAt:    deliveredAt,
		availableAt:    availableAt,
	}
	e.captures[d.CaptureID] = cap
	e.sourceKeys[sourceKey] = d.CaptureID
	if !inc.captureSet[d.CaptureID] {
		inc.captureSet[d.CaptureID] = true
		inc.captures = append(inc.captures, d.CaptureID)
	}
	if !inc.publisherSet[d.Publisher] {
		inc.publisherSet[d.Publisher] = true
		inc.publishers = append(inc.publishers, d.Publisher)
	}

	// Trajectory belief / dispute updates.
	claim := beliefClaim(d)
	if isCorrection {
		inc.corrections = append(inc.corrections, d.CaptureID)
		if n := len(inc.beliefs); n > 0 {
			prev := &inc.beliefs[n-1]
			prev.Disputed = true
			prev.DisputedWith = append(prev.DisputedWith, d.CaptureID)
			inc.disputes = append(inc.disputes, DisputedFact{
				At: deliveredAt, Claim: claim, Against: prev.Claim,
				CaptureID: d.CaptureID, AgainstCap: inc.lastCaptureID,
				Resolution: "publisher correction revision on the same account",
			})
		}
	}
	inc.beliefs = append(inc.beliefs, BeliefRecord{
		At: deliveredAt, Claim: claim, Basis: []string{d.CaptureID},
		Outlets: append([]string(nil), inc.publishers...), Disputed: false,
	})
	inc.lastCaptureID = d.CaptureID
	if isGuide {
		inc.currentAngle = "watch_guide"
	}

	delay := int64(0)
	if deliveredAt.After(availableAt) {
		delay = int64(deliveredAt.Sub(availableAt).Seconds())
	}
	status := "material"
	reason := "new evidence"
	if isNewIncident {
		reason = "new incident"
	} else if isCorrection {
		reason = "correction"
	} else if delay > 0 {
		reason = "delayed evidence"
	}
	e.deliveryOutcomes = append(e.deliveryOutcomes, DeliveryOutcome{
		DeliveryID: d.DeliveryID, CaptureID: d.CaptureID, BatchID: bs.batch.ID, At: bs.at,
		Status: status, BeatID: beatID, IncidentID: inc.id, Material: true,
		DelaySeconds: delay, Reason: reason,
	})

	ch := bs.deskChange(beatID)
	ch.addEvidence(d.CaptureID)
	ch.addIncident(inc.id)
	ch.reasons = append(ch.reasons, reason)

	// Match live forecast subscriptions using the production MatchSource index.
	if snapAfter, err := e.wm.Snapshot(ctx); err == nil {
		for _, m := range worldmachine.MatchSource(snapAfter, sourceID, "desk:capture") {
			pred := e.predictions[m.ForecastEventID]
			if pred == nil {
				continue
			}
			match := PredictionMatch{
				SourceID: m.SourceID, CaptureID: d.CaptureID, BatchID: bs.batch.ID, At: bs.at,
				MatchedEntities: append([]string(nil), m.MatchedEntities...),
				Suppressed:      m.SuppressDeliver, Subscription: true,
			}
			pred.Matches = append(pred.Matches, match)
			if pred.Status == "open" {
				pred.Status = "open_matched"
				pred.OutcomeClass = "matched"
			}
			if chd := bs.deskChange(m.ReceiverDeskID); chd != nil {
				chd.addMatch(m.ForecastEventID)
			}
		}
	}

	if isGuide && inc.currentAngle == "" {
		inc.currentAngle = "watch_guide"
	}
	inc.currentTitle = d.Title
	inc.currentBody = d.Body
	if len(d.Questions) > 0 {
		bs.questions = append(bs.questions, pendingQuestion{
			deliveryID: d.DeliveryID, captureID: d.CaptureID, incidentID: inc.id,
			deskID: desk.id, deskSlug: desk.slug, at: deliveredAt,
			questionKeys: append([]string(nil), d.Questions...),
			reason:       "capture evidence raised an open question for the beat desk",
		})
	}
	return nil
}

func (e *Engine) matchIncident(desk *deskState, entities []string, tokens map[string]bool, isCorrection bool) *incidentState {
	var best *incidentState
	bestScore := -1.0
	for _, id := range desk.incidentOrder {
		inc := desk.incidents[id]
		if inc == nil {
			continue
		}
		sharedEnt := 0
		for _, ent := range entities {
			if containsString(inc.entities, ent) {
				sharedEnt++
			}
		}
		j := jaccard(tokens, inc.tokens)
		match := false
		switch {
		case isCorrection && sharedEnt >= 1 && (j >= 0.20 || overlapCount(tokens, inc.tokens) >= 4):
			match = true
		case sharedEnt >= 2 && j >= 0.30:
			match = true
		case sharedEnt >= 1 && j >= 0.50:
			match = true
		case j >= 0.55:
			match = true
		}
		if !match {
			continue
		}
		score := float64(sharedEnt) + j
		if score > bestScore {
			best = inc
			bestScore = score
		}
	}
	return best
}

func (e *Engine) wakeDesk(ctx context.Context, bs *batchState, desk *deskState, ch *batchDesk) error {
	wake := WakeRecord{
		ID:                   walkID("wake", bs.batch.ID, desk.id),
		BatchID:              bs.batch.ID,
		At:                   bs.at,
		DeskID:               desk.id,
		Material:             true,
		Reason:               strings.Join(uniqueStrings(ch.reasons), "+"),
		Evidence:             append([]string(nil), ch.evidence...),
		MatchedPredictionIDs: append([]string(nil), ch.matchedPredictionIDs...),
		ChangedIncidents:     append([]string(nil), ch.changedIncidents...),
	}
	// Process incidents in stable first-seen order for this batch.
	order := append([]string(nil), ch.changedIncidents...)
	sort.SliceStable(order, func(i, j int) bool {
		return e.incidentPosition(order[i]) < e.incidentPosition(order[j])
	})
	for _, incidentID := range order {
		inc := e.incidents[incidentID]
		if inc == nil {
			continue
		}
		if err := e.decideIncident(ctx, bs, desk, inc, ch, &wake); err != nil {
			return err
		}
	}
	if len(wake.Actions) == 0 {
		wake.Actions = append(wake.Actions, "evidence_reviewed_no_change")
	}
	e.wakes = append(e.wakes, wake)
	return nil
}

func (e *Engine) incidentPosition(id string) int {
	for i, incID := range e.incidentOrder {
		if incID == id {
			return i
		}
	}
	return len(e.incidentOrder)
}

func (e *Engine) decideIncident(ctx context.Context, bs *batchState, desk *deskState, inc *incidentState, ch *batchDesk, wake *WakeRecord) error {
	at := bs.at
	if !inc.nominationOpen {
		if err := e.emitNomination(ctx, desk, NominationRecord{
			NominationID:    walkID("nom", desk.slug, inc.id, "open"),
			FromDeskID:      desk.id,
			Kind:            "incident_open",
			IncidentID:      inc.id,
			Title:           inc.title,
			Changes:         []string{"incident opened from " + strings.Join(inc.captures, ",")},
			Significance:    0.25,
			Uncertainty:     0.65,
			SourceCount:     len(inc.publishers),
			Publishers:      append([]string(nil), inc.publishers...),
			Entities:        append([]string(nil), inc.entities...),
			HorizonForecast: "open incident pending independent corroboration",
			RecordedAt:      at,
		}); err != nil {
			return err
		}
		inc.nominationOpen = true
	}

	// Forecast subscriptions exist from the incident's first desk decision.
	if err := e.ensureIncidentPredictions(ctx, desk, inc, at); err != nil {
		return err
	}

	// Record a lesson when a pending corroboration prediction lapsed and late
	// evidence has now arrived on the same incident (negative outcome retained).
	if desk.slug == "geography" {
		for _, pid := range desk.forecastIDs {
			pred := e.predictions[pid]
			if pred == nil || pred.IncidentID != inc.id || pred.Kind != "corroboration" || pred.Verdict != "lapsed" {
				continue
			}
			if len(inc.publishers) >= 2 {
				if err := e.writeLesson(ctx, LessonRecord{
					EventID:        "wm:lesson:newsroom:" + desk.slug + ":late-corroboration-" + shortHash(inc.id),
					DeskID:         desk.id,
					ScopeDeskID:    desk.id,
					Text:           "Late second-outlet confirmation can arrive after a lapsed corroboration forecast; keep the lapsed verdict and revise the account only on the new evidence.",
					Rule:           "late_corroboration_keeps_lapse",
					Probability:    0.65,
					Horizon:        at.Add(7 * 24 * time.Hour),
					CreatedAt:      at,
					TargetEntities: append([]string(nil), inc.entities...),
					CitedEvents:    []string{pred.EventID},
				}, inc); err != nil {
					return err
				}
				break
			}
		}
	}

	if inc.publicationID == "" {
		// No publication yet: publish only with two independent external outlets.
		if len(inc.publishers) < worldmachine.CorroborationMinOutlets {
			dec := DecisionRecord{At: at, DeskID: desk.id, IncidentID: inc.id,
				Action: "hold_single_source", Reason: "fewer than two independent external publishers",
				Refs: append([]string(nil), inc.captures...)}
			inc.decisions = append(inc.decisions, dec)
			desk.decisions = append(desk.decisions, dec)
			inc.priorDecisions = append(inc.priorDecisions, dec)
			wake.Actions = append(wake.Actions, "hold_single_source:"+inc.id)
			ch.actions = append(ch.actions, "hold_single_source:"+inc.id)
			return nil
		}
		pub, rev, err := e.publishRevision(ctx, desk, inc, nil, at, "first independent-outlet corroboration")
		if err != nil {
			return err
		}
		inc.publicationID = pub.PublicationID
		_ = rev
		wake.Actions = append(wake.Actions, "publish:"+pub.PublicationID+":v1")
		ch.actions = append(ch.actions, "publish:"+pub.PublicationID+":v1")
		return nil
	}

	// Existing publication: decide whether new evidence changes the same
	// account (revision) or is already represented.
	pub := e.publications[inc.publicationID]
	if pub == nil {
		return fmt.Errorf("incident %s names missing publication %s", inc.id, inc.publicationID)
	}
	if inc.accounted == nil {
		inc.accounted = map[string]bool{}
	}
	newCaps := make([]string, 0)
	isCorr := false
	for _, cid := range inc.captures {
		if inc.accounted[cid] {
			continue
		}
		newCaps = append(newCaps, cid)
		if c := e.captures[cid]; c != nil && isCorrectionDelivery(c.delivery) {
			isCorr = true
		}
	}
	if len(newCaps) == 0 && !isCorr {
		dec := DecisionRecord{At: at, DeskID: desk.id, IncidentID: inc.id,
			Action: "no_material_change", Reason: "new captures add no citation or account change",
			Refs: append([]string(nil), ch.evidence...)}
		desk.decisions = append(desk.decisions, dec)
		inc.priorDecisions = append(inc.priorDecisions, dec)
		wake.Actions = append(wake.Actions, "no_material_change:"+inc.id)
		ch.actions = append(ch.actions, "no_material_change:"+inc.id)
		return nil
	}
	reason := "new evidence on the same account"
	if isCorr {
		reason = "publisher correction on the same account"
	}
	_, rev, err := e.publishRevision(ctx, desk, inc, pub, at, reason)
	if err != nil {
		return err
	}
	wake.Actions = append(wake.Actions, fmt.Sprintf("revise:%s:v%d", pub.PublicationID, rev.RevisionNumber))
	ch.actions = append(ch.actions, fmt.Sprintf("revise:%s:v%d", pub.PublicationID, rev.RevisionNumber))
	if isCorr {
		if err := e.writeLesson(ctx, LessonRecord{
			EventID:        "wm:lesson:newsroom:" + desk.slug + ":correction-same-account-" + shortHash(pub.PublicationID),
			DeskID:         desk.id,
			ScopeDeskID:    desk.id,
			Text:           "A publisher correction changes the same publication account: revise the existing route, add the correction capture, remove the corrected capture with its reason, and never open a correction sibling.",
			Rule:           "correction_stays_same_route",
			Probability:    0.75,
			Horizon:        at.Add(7 * 24 * time.Hour),
			CreatedAt:      at,
			TargetEntities: append([]string(nil), inc.entities...),
			CitedEvents:    []string{rev.RevisionEventID},
		}, inc); err != nil {
			return err
		}
	}
	if desk.slug == "geography" && !isCorr {
		if err := e.writeLesson(ctx, LessonRecord{
			EventID:        "wm:lesson:newsroom:" + desk.slug + ":delayed-update-same-account-" + shortHash(pub.PublicationID),
			DeskID:         desk.id,
			ScopeDeskID:    desk.id,
			Text:           "A delayed capture from an additional independent outlet can update the continuing account through a revision; add its citation and keep prior evidence lineage.",
			Rule:           "delayed_update_revises_account",
			Probability:    0.6,
			Horizon:        at.Add(7 * 24 * time.Hour),
			CreatedAt:      at,
			TargetEntities: append([]string(nil), inc.entities...),
			CitedEvents:    []string{rev.RevisionEventID},
		}, inc); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) ensureIncidentPredictions(ctx context.Context, desk *deskState, inc *incidentState, at time.Time) error {
	corroborationID := walkID("wm:newsroom:forecast", desk.slug, "corroboration", inc.id)
	if _, ok := e.predictions[corroborationID]; !ok {
		horizon := at.Add(time.Duration(desk.policy.CorroborationMinutes) * time.Minute)
		if err := e.recordPrediction(ctx, PredictionRecord{
			EventID:      corroborationID,
			AuthorDeskID: desk.id,
			IncidentID:   inc.id,
			Kind:         "corroboration",
			Probability:  0.65,
			Horizon:      horizon,
			CreatedAt:    at,
		}, inc, "corroboration", horizon); err != nil {
			return err
		}
		desk.forecastIDs = append(desk.forecastIDs, corroborationID)
	}
	followupID := walkID("wm:newsroom:forecast", desk.slug, "followup", inc.id)
	if _, ok := e.predictions[followupID]; !ok {
		horizon := at.Add(time.Duration(desk.policy.FollowupMinutes) * time.Minute)
		if err := e.recordPrediction(ctx, PredictionRecord{
			EventID:      followupID,
			AuthorDeskID: desk.id,
			IncidentID:   inc.id,
			Kind:         "followup",
			Probability:  0.55,
			Horizon:      horizon,
			CreatedAt:    at,
		}, inc, "followup", horizon); err != nil {
			return err
		}
		desk.forecastIDs = append(desk.forecastIDs, followupID)
	}
	return nil
}

func (e *Engine) recordPrediction(ctx context.Context, rec PredictionRecord, inc *incidentState, kind string, horizon time.Time) error {
	// Subscriptions join the incident's entities that belong to the desk's own
	// beat topics; a shared venue/city does not create a cross-beat
	// subscription to the other desk's event.
	var joined []string
	if inc != nil && inc.desk != nil && len(inc.desk.topicEntities) > 0 {
		for _, ent := range inc.entities {
			if inc.desk.topicEntities[ent] {
				joined = append(joined, ent)
			}
		}
	}
	if len(joined) == 0 && inc != nil {
		joined = append([]string(nil), inc.entities...)
	}
	if len(joined) == 0 {
		joined = []string{"entity:agenda"}
	}
	ev := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               rec.EventID,
			AuthorEntityID:   rec.AuthorDeskID,
			Stroke:           worldmachine.StrokeForecast,
			Tense:            worldmachine.TenseForecast,
			BackingKind:      worldmachine.BackingClaim,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        rec.CreatedAt,
			Horizon:          horizon,
			JoinedEntities:   joined,
			TopicTags:        []string{"newsroom:prediction", "prediction_kind:" + kind, "incident:" + inc.id},
		},
		Payload: &worldmachine.EventPayload{Claim: &worldmachine.ClaimSpec{
			Probability: rec.Probability,
			Horizon:     horizon,
			TargetKind:  "newsroom_" + kind,
			Summary:     "offline beat subscription: " + kind,
		}},
	}
	if err := e.wm.Call(ctx, ev); err != nil {
		return err
	}
	rec.Grace = 0
	rec.Status = "open"
	cp := rec
	e.predictions[rec.EventID] = &cp
	e.predictionOrder = append(e.predictionOrder, rec.EventID)
	return nil
}

func (e *Engine) settleDueAt(ctx context.Context, at time.Time) error {
	res, err := worldmachine.SettleDueForecasts(ctx, e.wm, at)
	if err != nil {
		return err
	}
	for _, st := range res.Settled {
		if pred := e.predictions[st.ForecastEventID]; pred != nil {
			pred.SettledAt = timePtr(st.SettledAt)
			pred.Verdict = string(st.Verdict)
			if st.Verdict == worldmachine.VerdictMet {
				pred.Status = "settled_met"
			} else {
				pred.Status = "settled_lapsed"
			}
			if desk := e.deskByID(pred.AuthorDeskID); desk != nil {
				dec := DecisionRecord{At: at, DeskID: desk.id, IncidentID: pred.IncidentID,
					Action: "settlement_" + string(st.Verdict),
					Reason: "mechanical horizon settlement; late evidence cannot flip Law L3 verdict",
					Refs:   []string{st.ForecastEventID}}
				desk.decisions = append(desk.decisions, dec)
				if inc := e.incidents[pred.IncidentID]; inc != nil {
					inc.priorDecisions = append(inc.priorDecisions, dec)
				}
			}
		}
		if entry, ok := e.prominenceByEvent[st.ForecastEventID]; ok {
			if err := e.emitSettlementProjection(ctx, at, entry, st); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *Engine) deskByID(id string) *deskState {
	return e.desks[id]
}

func (e *Engine) writeLesson(ctx context.Context, lesson LessonRecord, inc *incidentState) error {
	if e.lessonSeen[lesson.EventID] {
		return nil
	}
	joined := append([]string(nil), lesson.TargetEntities...)
	if len(joined) == 0 && inc != nil {
		joined = append(joined, inc.entities...)
	}
	if len(joined) == 0 {
		joined = []string{"entity:front-agenda"}
	}
	ev := worldmachine.Event{
		Envelope: worldmachine.EventEnvelope{
			ID:               lesson.EventID,
			AuthorEntityID:   lesson.DeskID,
			Stroke:           worldmachine.StrokeLesson,
			Tense:            worldmachine.TenseForecast,
			BackingKind:      worldmachine.BackingEvents,
			InterventionMode: worldmachine.InterventionBaseline,
			CreatedAt:        lesson.CreatedAt,
			Horizon:          lesson.Horizon,
			JoinedEntities:   joined,
			TopicTags:        []string{"newsroom:lesson", "rule:" + lesson.Rule},
		},
		Payload: &worldmachine.EventPayload{
			Lesson: &worldmachine.LessonSpec{
				Text:           lesson.Text,
				ScopeDeskID:    lesson.ScopeDeskID,
				TargetEntities: joined,
				Rule:           lesson.Rule,
			},
			Claim: &worldmachine.ClaimSpec{
				Probability: lesson.Probability,
				Horizon:     lesson.Horizon,
				TargetKind:  "newsroom_lesson",
				Summary:     lesson.Rule,
			},
		},
	}
	if err := e.evidenceSink().Learn(ctx, ev, lesson.CitedEvents); err != nil {
		return err
	}
	e.lessonSeen[lesson.EventID] = true
	e.lessons = append(e.lessons, lesson)
	if desk := e.deskByID(lesson.DeskID); desk != nil {
		desk.lessons = append(desk.lessons, lesson)
	} else if lesson.DeskID == worldmachine.NewsroomFrontEntityID {
		e.front.lessons = append(e.front.lessons, lesson)
	}
	return nil
}

func (e *Engine) emitNomination(ctx context.Context, desk *deskState, nom NominationRecord) error {
	if _, ok := e.nominationByID[nom.NominationID]; ok {
		return nil
	}
	e.nominations = append(e.nominations, nom)
	e.nominationByID[nom.NominationID] = nom
	e.front.inbox = append(e.front.inbox, nom.NominationID)
	e.front.lastNominationID = nom.NominationID
	if inc := e.incidents[nom.IncidentID]; inc != nil {
		inc.nominationIDs = append(inc.nominationIDs, nom.NominationID)
	}
	// Cross-beat competing stories are computed from shared entities with
	// other incidents that have nominations/publications.
	for _, otherID := range e.incidentOrder {
		if otherID == nom.IncidentID {
			continue
		}
		other := e.incidents[otherID]
		if other == nil || len(sharedStrings(nom.Entities, other.entities)) == 0 {
			continue
		}
		// Record in the front reconciliation later; the nomination carries the
		// competing incident ids it overlaps.
		if !containsString(nom.CompetesWith, otherID) {
			nom.CompetesWith = append(nom.CompetesWith, otherID)
		}
	}
	// Update stored copy with computed competing incidents.
	e.nominations[len(e.nominations)-1] = nom
	e.nominationByID[nom.NominationID] = nom
	e.front.nominationByID[nom.NominationID] = nom
	return nil
}

func (e *Engine) processFrontInbox(at time.Time) {
	inbox := e.front.inbox
	e.front.inbox = nil
	for _, id := range inbox {
		nom, ok := e.nominationByID[id]
		if !ok {
			continue
		}
		if e.front.seenNomination[id] || e.front.pendingSet[id] {
			e.front.noOpNominations++
			e.noops = append(e.noops, NoOpRecord{
				BatchID: e.currentBatchID(), At: at, Kind: "unchanged_nomination", Ref: id,
				Reason: "nomination already received; unchanged nomination does not wake the front editor",
			})
			continue
		}
		e.front.seenNomination[id] = true
		e.front.pendingSet[id] = true
		e.front.pending = append(e.front.pending, id)
		_ = nom
	}
}

func (e *Engine) currentBatchID() string {
	if e.currentBatch != "" {
		return e.currentBatch
	}
	if e.processedBatches >= 0 && e.processedBatches < len(e.sc.Batches) {
		return e.sc.Batches[e.processedBatches].ID
	}
	return ""
}

// SettledPredictions returns the receipt's prediction slice in deterministic
// order.
func (e *Engine) predictionRecords() []PredictionRecord {
	out := make([]PredictionRecord, 0, len(e.predictionOrder))
	for _, id := range e.predictionOrder {
		if p := e.predictions[id]; p != nil {
			out = append(out, *p)
		}
	}
	return out
}

// helpers

func deliveryDigest(d Delivery) string {
	// Content identity for duplicate/conflict detection; delivery and observed
	// timestamps are excluded so an identical redelivery is a duplicate.
	payload := struct {
		BodyRef          string   `json:"body_ref,omitempty"`
		SourceFeedID     string   `json:"source_feed_id,omitempty"`
		DocHash          string   `json:"doc_hash,omitempty"`
		ProvenanceLabels []string `json:"provenance_labels,omitempty"`
		PublishedAt      string   `json:"published_at,omitempty"`
		CaptureID        string   `json:"capture_id"`
		Publisher        string   `json:"publisher"`
		URL              string   `json:"url"`
		Title            string   `json:"title"`
		Body             string   `json:"body"`
		Entities         []string `json:"entities"`
		Kind             string   `json:"kind"`
	}{
		BodyRef: d.BodyRef, SourceFeedID: d.SourceFeedID, DocHash: d.DocHash, ProvenanceLabels: d.ProvenanceLabels, PublishedAt: d.PublishedAt,
		CaptureID: d.CaptureID, Publisher: d.Publisher, URL: normalizeURL(d.URL),
		Title: d.Title, Body: d.Body, Entities: normalizeStrings(d.Entities),
		Kind: d.Kind,
	}
	return shaHex(mustJSON(payload))
}

func isCorrectionDelivery(d Delivery) bool {
	if strings.EqualFold(strings.TrimSpace(d.Kind), "correction") {
		return true
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(d.Title)), "correction:")
}

func isWatchGuideDelivery(d Delivery) bool {
	low := strings.ToLower(d.Title + " " + d.Body)
	return strings.Contains(low, "how to watch") || strings.Contains(low, "watch guide") || strings.Contains(low, "viewing guide")
}

func beliefClaim(d Delivery) string {
	t := strings.TrimSpace(d.Title)
	if t != "" {
		return t
	}
	return strings.TrimSpace(d.Body)
}

func normalizeURL(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimRight(s, "/")
	return strings.ToLower(s)
}

func normalizeStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func tokenSet(text string) map[string]bool {
	out := map[string]bool{}
	var b strings.Builder
	flush := func() {
		if b.Len() == 0 {
			return
		}
		tok := strings.ToLower(b.String())
		b.Reset()
		if len(tok) < 2 || tokenStopwords[tok] {
			return
		}
		out[tok] = true
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' {
			b.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

var tokenStopwords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "from": true, "that": true,
	"this": true, "was": true, "were": true, "are": true, "into": true,
	"its": true, "his": true, "her": true, "their": true, "has": true, "have": true,
	"had": true, "not": true, "but": true, "about": true, "after": true, "before": true,
	"over": true, "under": true, "ahead": true, "said": true, "says": true, "will": true,
	"would": true, "could": true, "than": true, "then": true, "them": true, "they": true,
	"vs": true,
}

func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if b[k] {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func overlapCount(a, b map[string]bool) int {
	n := 0
	for k := range a {
		if b[k] {
			n++
		}
	}
	return n
}

func cloneSet(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func sharedStrings(a, b []string) []string {
	var out []string
	for _, x := range a {
		if containsString(b, x) && !containsString(out, x) {
			out = append(out, x)
		}
	}
	return out
}

func shaHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func walkID(parts ...string) string {
	return strings.Join(parts, ":")
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func timePtr(t time.Time) *time.Time {
	u := t.UTC()
	return &u
}

func floatPtr(f float64) *float64 {
	v := f
	return &v
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case r == ' ' || r == '-' || r == '_' || r == ':' || r == '/':
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 60 {
		out = strings.Trim(out[:60], "-")
	}
	if out == "" {
		out = "story"
	}
	return out
}

// The shared helpers can reuse prior records. Each replay owns a fresh,
// single-writer store and emits each forecast and score just once.
func (e *Engine) requireNewEvent(ctx context.Context, id string) error {
	if _, found, err := e.wm.GetEvent(ctx, id); err != nil {
		return err
	} else if found {
		return fmt.Errorf("unexpected prior event %s: %w", id, worldmachine.ErrAlreadyExists)
	}
	return nil
}
