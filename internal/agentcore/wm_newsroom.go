package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// K9 Station WM5: Hierarchical Autopaper Newsroom Tree runtime wiring
// (docs/design/world-machine-spec-2026-12-10.md §3.3, Laws L1/L4/L5/L6/L8/L9).
//
// Crash-safe bootstrap discipline (Law L6):
//   - BootstrapNewsroomTree performs pure idempotent entity registration
//     (desk:newsroom:front, desk:newsroom:offbeats, and configured beats) on the
//     shared hypergraph. It NEVER resumes interrupted in-flight work after a
//     crash boot.
//   - Live capture surprise routing runs asynchronously inside wmCaptureWorker
//     (in-memory best-effort queue, never resuming across crash restarts, never
//     blocking HandleSourcePollDue or deskEgress, strictly skipping replayed and
//     owner-private captures).

// wmStoryOpenCastMeta is the optional sparse-beat routing metadata a story
// opening Cast may carry in its JSON statement or commitment subject refs.
type wmStoryOpenCastMeta struct {
	beatSlug string
	beat     string
	entities []string
	tags     []string
	captures []string
}

func wmParseStringListRaw(raw json.RawMessage) []string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return nil
	}
	var arr []string
	if json.Unmarshal([]byte(s), &arr) == nil {
		return arr
	}
	var single string
	if json.Unmarshal([]byte(s), &single) == nil {
		return wmParseCommaList(single)
	}
	return nil
}

func wmParseCommaList(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if strings.HasPrefix(s, "[") {
		var arr []string
		if json.Unmarshal([]byte(s), &arr) == nil {
			return arr
		}
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func wmStoryOpenCastMetaFromRaw(probe map[string]json.RawMessage) wmStoryOpenCastMeta {
	var m wmStoryOpenCastMeta
	takeString := func(keys ...string) string {
		for _, k := range keys {
			raw, ok := probe[k]
			if !ok {
				continue
			}
			var s string
			if json.Unmarshal(raw, &s) == nil {
				if v := strings.TrimSpace(s); v != "" {
					return v
				}
			}
		}
		return ""
	}
	takeList := func(keys ...string) []string {
		for _, k := range keys {
			raw, ok := probe[k]
			if !ok {
				continue
			}
			if vals := wmParseStringListRaw(raw); len(vals) > 0 {
				return vals
			}
		}
		return nil
	}
	m.beatSlug = takeString("beat_slug")
	m.beat = takeString("beat")
	m.entities = append(m.entities, takeList("topic_entities", "entities")...)
	m.tags = append(m.tags, takeList("topic_tags", "tags")...)
	m.captures = append(m.captures, takeList("captures")...)
	return m
}

func wmStoryOpenResolveInputs(snap *worldmachine.Snapshot, meta wmStoryOpenCastMeta, committed *types.CommitmentRecord, in yaegikernel.StagedIntent) (entities, tags []string) {
	entities = append(entities, meta.entities...)
	tags = append(tags, meta.tags...)
	captures := append([]string(nil), meta.captures...)
	captures = append(captures, in.Captures...)
	if committed != nil {
		if committed.Cast != nil {
			captures = append(captures, committed.Cast.Captures...)
		}
		if refs := committed.SubjectRefs; len(refs) > 0 {
			for _, k := range []string{"topic_entities", "entities"} {
				entities = append(entities, wmParseCommaList(refs[k])...)
			}
			for _, k := range []string{"topic_tags", "tags"} {
				tags = append(tags, wmParseCommaList(refs[k])...)
			}
		}
	}
	if snap != nil {
		for _, capID := range captures {
			capID = strings.TrimSpace(capID)
			if capID == "" {
				continue
			}
			srcID := capID
			if !strings.HasPrefix(srcID, "capture:") {
				srcID = worldmachine.CaptureSourceID(capID)
			}
			if src, ok := snap.Sources[srcID]; ok {
				entities = append(entities, src.Mentions...)
			}
		}
	}
	return entities, tags
}

// wmOpenedStoryBeatAndLabel resolves any beat slug and story label carried on a
// story-opening Cast so inbox_records attaches newly opened stories directly
// under an already-registered desk:newsroom:beat:<slug> (or
// desk:newsroom:offbeats when absent or unregistered, never minting new
// persistent beat entities from untrusted cell text) rather than locking
// immutable ParentEntityID to desk:management. When the Cast carries no
// explicit beat slug, the pure read-only ResolveBeat router resolves the
// deepest live matching seeded beat from the story's entities/tags (statement
// metadata, subject refs, and the mentions of its named captures).
func wmOpenedStoryBeatAndLabel(ctx context.Context, rt *Runtime, rec *types.RunRecord, scope ReductionScope, in yaegikernel.StagedIntent, committed *types.CommitmentRecord) (beatSlug, label string) {
	candidate := ""
	if author := wmAuthorEntityID(rec, scope.FromRole, scope.DeskAgentID); worldmachine.IsNewsroomBeat(author) {
		candidate = worldmachine.NewsroomBeatSlug(author)
	}
	if candidate == "" && committed != nil && len(committed.SubjectRefs) > 0 {
		for _, k := range []string{"beat_slug", "beat"} {
			if v := strings.TrimSpace(committed.SubjectRefs[k]); v != "" {
				candidate = v
				break
			}
		}
	}
	var meta wmStoryOpenCastMeta
	if raw := strings.TrimSpace(in.Statement); strings.HasPrefix(raw, "{") {
		var probe map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &probe) == nil {
			meta = wmStoryOpenCastMetaFromRaw(probe)
		}
	}
	if candidate == "" {
		if meta.beatSlug != "" {
			candidate = meta.beatSlug
		} else if meta.beat != "" {
			candidate = meta.beat
		}
	}
	explicit := candidate != ""
	if explicit && candidate != worldmachine.NewsroomOffbeatsEntityID && !strings.EqualFold(candidate, worldmachine.NewsroomRoleOffbeats) {
		if norm, err := worldmachine.NormalizeBeatSlug(candidate); err == nil {
			beatSlug = norm
		}
	}
	if !explicit && rt != nil && rt.store != nil && strings.TrimSpace(scope.OwnerID) != "" {
		computerID := strings.TrimSpace(scope.ComputerID)
		if computerID == "" {
			computerID = rt.TextureComputerID()
		}
		if computerID != "" {
			snap, release, err := rt.store.WorldMachine(scope.OwnerID, computerID).AcquireSharedSnapshot(wmKernelContext(ctx))
			defer release()
			if err == nil && snap != nil {
				entities, tags := wmStoryOpenResolveInputs(snap, meta, committed, in)
				if beatID, slug := worldmachine.ResolveBeatForSnapshot(snap, entities, tags); beatID != "" && beatID != worldmachine.NewsroomOffbeatsEntityID && slug != "" {
					beatSlug = slug
				}
			}
		}
	}
	label = strings.TrimSpace(in.Objective)
	if label == "" && committed != nil && committed.Directive != nil {
		label = strings.TrimSpace(committed.Directive.Objective)
	}
	label = wmTruncateUTF8Bytes(label, 160)
	return beatSlug, label
}

// BootstrapNewsroomTree idempotently initializes desk:newsroom:front,
// desk:newsroom:offbeats, and any configured beats in (ownerID, computerID).
// Pure idempotent entity registration — never resumes in-flight work (Law L6).
func (rt *Runtime) BootstrapNewsroomTree(ctx context.Context, ownerID, computerID string, beats []worldmachine.NewsroomBeatSpec) (worldmachine.NewsroomBootstrapResult, error) {
	if rt == nil || rt.store == nil {
		return worldmachine.NewsroomBootstrapResult{}, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		computerID = rt.TextureComputerID()
	}
	if ownerID == "" || computerID == "" {
		return worldmachine.NewsroomBootstrapResult{}, fmt.Errorf("%w: owner_id and computer_id are required", worldmachine.ErrInvalidInput)
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(ownerID, computerID)
	now := time.Now().UTC()
	res, err := worldmachine.BootstrapNewsroomTree(wmCtx, wm, beats, now)
	if err != nil {
		return res, err
	}
	// Newsroom/beat planning boundary: record/renew deterministic historical
	// prior ground forecasts over the registered beats' real topical entity:*
	// IDs so CastNewsroomSurprises and SweepDueWorldMachineForecasts execute
	// (attention signals only; never a second story-opening router).
	rt.ensureNewsroomGroundForecasts(ctx, ownerID, computerID, now)
	return res, nil
}

// newsroomGroundPriorHorizon is the shared horizon of the ground forecasts made
// on one UTC day: 48 hours after the day's start. The event ID is made from it,
// so a repeat on the same day names the same forecast.
func newsroomGroundPriorHorizon(at time.Time) time.Time {
	return at.UTC().Truncate(24 * time.Hour).Add(48 * time.Hour)
}

// maxNewsroomGroundPieceTopics bounds the topics of one ground forecast. Each
// topic is one graph edge, and a forecast's edges are written under the
// computer's one writer lock, twice (dry run, then commit). One forecast over
// every topic held that lock for 17 to 35 seconds on the Paper on 2026-12-24;
// between two pieces other writes go through.
const maxNewsroomGroundPieceTopics = 128

// newsroomGroundForecastDesk is one parent desk's ground-forecast topic set.
type newsroomGroundForecastDesk struct {
	parentID string
	entities []string
	tags     []string
}

// newsroomTopicalEntities keeps real entity:* handles (the form capture
// mentions use), excluding corpus/desk/system IDs and owner-private labels.
func newsroomTopicalEntities(raw []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, e := range raw {
		e = strings.TrimSpace(e)
		if e == "" || worldmachine.IsOwnerPrivateLabel(e) || !strings.HasPrefix(e, "entity:") {
			continue
		}
		if seen[e] {
			continue
		}
		seen[e] = true
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}

func newsroomTopicalTags(raw []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || worldmachine.IsOwnerPrivateLabel(t) || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// newsroomGroundForecastDesks derives, from the stored newsroom tree, the
// topics the front desk must cover (front: one set per beat that is not
// dormant, in beat order) and those each active beat must cover itself (beats).
// Only existing entity:* topics are planned.
func newsroomGroundForecastDesks(snap *worldmachine.Snapshot) (front, beats []newsroomGroundForecastDesk) {
	if snap == nil {
		return nil, nil
	}
	if _, ok := snap.Entities[worldmachine.NewsroomFrontEntityID]; !ok {
		return nil, nil
	}
	ids := make([]string, 0)
	for id := range snap.Entities {
		if worldmachine.IsNewsroomBeat(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	lifecycles := worldmachine.BeatLifecycles(snap)
	for _, id := range ids {
		ent := snap.Entities[id]
		if ent.Kind != worldmachine.EntityDesk {
			continue
		}
		lifecycle := lifecycles[id]
		if lifecycle == worldmachine.BeatLifecycleDormant {
			continue
		}
		ents := newsroomTopicalEntities(wmParseCommaList(ent.Metadata[worldmachine.NewsroomTopicsKey]))
		if len(ents) == 0 {
			continue
		}
		tags := newsroomTopicalTags(wmParseCommaList(ent.Metadata[worldmachine.NewsroomTopicTagsKey]))
		// Only record per-beat ground forecasts for already-active beats:
		// recording a parent ground forecast on a seed beat promotes it to
		// active before it ever receives stories (breaking beat-seed lifecycle).
		if lifecycle == worldmachine.BeatLifecycleActive {
			beats = append(beats, newsroomGroundForecastDesk{parentID: id, entities: ents, tags: tags})
		}
		front = append(front, newsroomGroundForecastDesk{parentID: worldmachine.NewsroomFrontEntityID, entities: ents, tags: tags})
	}
	return front, beats
}

// newsroomGroundPieces packs the topics that are not covered yet into forecasts
// of at most maxNewsroomGroundPieceTopics topics. A piece carries the tags of
// the sets its topics came from, and a topic is packed once.
func newsroomGroundPieces(sets []newsroomGroundForecastDesk, covered map[string]bool) []newsroomGroundForecastDesk {
	packed := map[string]bool{}
	var pieces []newsroomGroundForecastDesk
	var cur newsroomGroundForecastDesk
	closePiece := func() {
		if len(cur.entities) > 0 {
			cur.tags = newsroomTopicalTags(cur.tags)
			pieces = append(pieces, cur)
		}
		cur = newsroomGroundForecastDesk{}
	}
	for _, set := range sets {
		tagged := false
		for _, ent := range set.entities {
			if covered[ent] || packed[ent] {
				continue
			}
			packed[ent] = true
			if len(cur.entities) == maxNewsroomGroundPieceTopics {
				closePiece()
				tagged = false
			}
			if !tagged {
				cur.parentID = set.parentID
				cur.tags = append(cur.tags, set.tags...)
				tagged = true
			}
			cur.entities = append(cur.entities, ent)
		}
	}
	closePiece()
	return pieces
}

// ensureNewsroomGroundForecasts records ground priors for the topics of the
// front and of each active beat that no open forecast of that desk covers.
// Called at bootstrap/beat registration and by the periodic horizon sweep
// after due forecasts settle, so an expired prior is renewed with the current
// topics and a new topic writes only itself.
func (rt *Runtime) ensureNewsroomGroundForecasts(ctx context.Context, ownerID, computerID string, at time.Time) {
	if rt == nil || rt.store == nil || strings.TrimSpace(ownerID) == "" || strings.TrimSpace(computerID) == "" {
		return
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if at.IsZero() {
		at = time.Now()
	}
	at = at.UTC()
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(ownerID, computerID)
	snap, release, err := wm.AcquireSharedSnapshot(wmCtx)
	defer release()
	if err != nil {
		log.Printf("worldmachine: newsroom ground prior snapshot owner=%s computer=%s: %v", ownerID, computerID, err)
		return
	}
	front, beats := newsroomGroundForecastDesks(snap)
	if len(front) == 0 {
		return
	}
	covered := newsroomGroundCoverage(snap, at)
	pieces := newsroomGroundPieces(front, covered[worldmachine.NewsroomFrontEntityID])
	frontPieces := len(pieces)
	for _, beat := range beats {
		pieces = append(pieces, newsroomGroundPieces([]newsroomGroundForecastDesk{beat}, covered[beat.parentID])...)
	}
	if len(pieces) == 0 {
		return
	}
	prior := newsroomGroundPriorProbability(snap)
	release()
	started := time.Now()
	inputs := make([]worldmachine.ParentGroundForecastInput, 0, len(pieces))
	for _, piece := range pieces {
		inputs = append(inputs, newsroomGroundPriorInput(piece, prior, at))
	}
	// One commit for every piece: one snapshot copy and one lifecycle index,
	// whatever the number of pieces.
	events, err := worldmachine.RecordParentGroundForecasts(wmCtx, wm, inputs)
	var refused worldmachine.ParentGroundForecastErrors
	if err != nil && !errors.As(err, &refused) {
		log.Printf("worldmachine: newsroom ground priors owner=%s: %v", ownerID, err)
	}
	slowest := time.Since(started)
	recorded, topics := 0, 0
	for i, piece := range pieces {
		if i < len(refused) && refused[i] != nil {
			if !errors.Is(refused[i], worldmachine.ErrInvalidInput) {
				log.Printf("worldmachine: newsroom ground prior %s: %v", piece.parentID, refused[i])
			}
			continue
		}
		if i < len(events) {
			recorded++
			topics += len(piece.entities)
		}
	}
	log.Printf("worldmachine: newsroom ground priors owner=%s front_covered=%d front_pieces=%d beat_pieces=%d recorded=%d topics=%d took_ms=%d slowest_ms=%d",
		ownerID, len(covered[worldmachine.NewsroomFrontEntityID]), frontPieces, len(pieces)-frontPieces, recorded, topics,
		time.Since(started).Milliseconds(), slowest.Milliseconds())
}

// newsroomGroundPriorProbability computes a deterministic empirical base rate
// from settled ground forecasts (met / settled; 0.5 without history) and
// clamps it so a routine CollisionAdds stays strictly below
// DefaultSurpriseThreshold even at full confidence (surprise <= 1-p). A
// neutral p=0.5 prior yields surprise 0.46/0.50 on every routine addition and
// would cast forever; the floor here keeps default priors attention-quiet.
func newsroomGroundPriorProbability(snap *worldmachine.Snapshot) float64 {
	met, settled := 0, 0
	if snap != nil {
		for id, ev := range snap.Events {
			if ev.Payload == nil || ev.Payload.Claim == nil || ev.Payload.Claim.TargetKind != worldmachine.NewsroomGroundTargetKind {
				continue
			}
			st, ok := snap.Settlements[id]
			if !ok {
				continue
			}
			settled++
			if st.Verdict == worldmachine.VerdictMet {
				met++
			}
		}
	}
	p := 0.5
	if settled > 0 {
		p = float64(met) / float64(settled)
	}
	minP := 1 - worldmachine.DefaultSurpriseThreshold + 0.01
	if p < minP {
		p = minP
	}
	if p > 0.95 {
		p = 0.95
	}
	return p
}

// newsroomGroundCoverage returns, for each desk, the topics its open ground
// forecasts join. A settled, superseded or expired forecast covers nothing.
func newsroomGroundCoverage(snap *worldmachine.Snapshot, at time.Time) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	if snap == nil {
		return out
	}
	for id, ev := range snap.Events {
		if ev.Envelope.Stroke != worldmachine.StrokeForecast ||
			ev.Payload == nil || ev.Payload.Claim == nil || ev.Payload.Claim.TargetKind != worldmachine.NewsroomGroundTargetKind {
			continue
		}
		if _, settled := snap.Settlements[id]; settled {
			continue
		}
		if snap.Supersessions[id] != "" {
			continue
		}
		if horizon := ev.EffectiveHorizon(); horizon.IsZero() || !horizon.After(at) {
			continue
		}
		topics := out[ev.Envelope.AuthorEntityID]
		if topics == nil {
			topics = map[string]bool{}
			out[ev.Envelope.AuthorEntityID] = topics
		}
		for _, ent := range ev.Envelope.JoinedEntities {
			topics[strings.TrimSpace(ent)] = true
		}
	}
	return out
}

// recordNewsroomGroundPrior records one piece.
func (rt *Runtime) recordNewsroomGroundPrior(ctx context.Context, ownerID, computerID string, piece newsroomGroundForecastDesk, probability float64, at time.Time) error {
	_, err := rt.RecordNewsroomGroundForecast(ctx, ownerID, computerID, newsroomGroundPriorInput(piece, probability, at))
	return err
}

// newsroomGroundPriorInput is one piece as a ground forecast. CreatedAt is the
// time the forecast is made: a source that arrived earlier the same day must
// not meet it.
func newsroomGroundPriorInput(piece newsroomGroundForecastDesk, probability float64, at time.Time) worldmachine.ParentGroundForecastInput {
	return worldmachine.ParentGroundForecastInput{
		ParentDeskID:   piece.parentID,
		JoinedEntities: piece.entities,
		TopicTags:      piece.tags,
		Probability:    probability,
		Horizon:        newsroomGroundPriorHorizon(at),
		CreatedAt:      at,
		Summary:        "historical prior p=" + strconv.FormatFloat(probability, 'f', 2, 64) + " for " + piece.parentID,
	}
}

// EnsureCorpusEntity idempotently registers the canonical corpus:choir entity
// (worldmachine.EntityCorpus, R95-R96) inside (ownerID, computerID). Pure
// entity registration only — never resumes or starts work (Law L6 crash-safe).
func (rt *Runtime) EnsureCorpusEntity(ctx context.Context, ownerID, computerID string) (worldmachine.Entity, error) {
	if rt == nil || rt.store == nil {
		return worldmachine.Entity{}, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		computerID = rt.TextureComputerID()
	}
	if ownerID == "" || computerID == "" {
		return worldmachine.Entity{}, fmt.Errorf("%w: owner_id and computer_id are required", worldmachine.ErrInvalidInput)
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(ownerID, computerID)
	return worldmachine.EnsureCorpusEntity(wmCtx, wm, time.Now().UTC())
}

func (rt *Runtime) knownWMOwnersForBoot(ctx context.Context) []string {
	if rt == nil || rt.store == nil {
		return nil
	}
	ownerSet := make(map[string]struct{})
	addOwner := func(id string) {
		if id = strings.TrimSpace(id); id != "" {
			ownerSet[id] = struct{}{}
		}
	}
	addOwner(rt.selfdevRouteOwnerID)
	addOwner(rt.deskLogOwner)
	if schedules, err := rt.store.ListSourceSchedules(scheduleCustodian(ctx), ""); err == nil {
		for _, s := range schedules {
			addOwner(s.OwnerID)
		}
	}
	if ciScheds, err := rt.store.ListWMCISchedules(wmCIScheduleCustodianRead(ctx), ""); err == nil {
		for _, s := range ciScheds {
			addOwner(s.OwnerID)
		}
	}
	if len(ownerSet) == 0 {
		return nil
	}
	owners := make([]string, 0, len(ownerSet))
	for id := range ownerSet {
		owners = append(owners, id)
	}
	sort.Strings(owners)
	return owners
}

// bootstrapNewsroomTreesAtBoot runs once at Runtime.Start to idempotently
// ensure front, canonical beats and offbeats exist for every known owner on this
// computer. It never resumes or starts in-flight work (Law L6). It registers
// entities only: ground forecasts need a full scope snapshot, which would
// stall Start, so the horizon sweep records them after boot.
func (rt *Runtime) bootstrapNewsroomTreesAtBoot(ctx context.Context) {
	if rt == nil || rt.store == nil {
		return
	}
	computerID := strings.TrimSpace(rt.TextureComputerID())
	if computerID == "" {
		return
	}
	var beats []worldmachine.NewsroomBeatSpec
	for _, slug := range types.CanonicalSections() {
		beats = append(beats, worldmachine.NewsroomBeatSpec{Slug: slug, TopicTags: []string{slug}, BeatOrigin: worldmachine.BeatOriginOwnerSeed})
	}
	for _, ownerID := range rt.knownWMOwnersForBoot(ctx) {
		wm := rt.store.WorldMachine(ownerID, computerID)
		if _, err := worldmachine.BootstrapNewsroomTree(wmKernelContext(ctx), wm, beats, time.Now().UTC()); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("worldmachine: boot newsroom bootstrap owner=%s computer=%s: %v", ownerID, computerID, err)
		}
		wm.WarmBeatRouting(wmKernelContext(ctx))
	}
}

// bootstrapCorpusEntitiesAtBoot runs once at Runtime.Start alongside newsroom
// bootstrap to idempotently ensure the canonical corpus:choir entity exists for
// every known owner on this computer. Entity registration only — never resumes
// or starts in-flight work (Law L6 crash-safe).
func (rt *Runtime) bootstrapCorpusEntitiesAtBoot(ctx context.Context) {
	if rt == nil || rt.store == nil {
		return
	}
	computerID := strings.TrimSpace(rt.TextureComputerID())
	if computerID == "" {
		return
	}
	for _, ownerID := range rt.knownWMOwnersForBoot(ctx) {
		if _, err := rt.EnsureCorpusEntity(ctx, ownerID, computerID); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("worldmachine: boot corpus entity bootstrap owner=%s computer=%s: %v", ownerID, computerID, err)
		}
	}
}

// RegisterNewsroomBeat idempotently registers a beat or sub-beat in the
// computer's newsroom tree under desk:newsroom:front (or its parent beat).
func (rt *Runtime) RegisterNewsroomBeat(ctx context.Context, ownerID, computerID string, spec worldmachine.NewsroomBeatSpec, at time.Time) (worldmachine.Entity, error) {
	if rt == nil || rt.store == nil {
		return worldmachine.Entity{}, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		computerID = rt.TextureComputerID()
	}
	if ownerID == "" || computerID == "" {
		return worldmachine.Entity{}, fmt.Errorf("%w: owner_id and computer_id are required", worldmachine.ErrInvalidInput)
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(ownerID, computerID)
	ent, err := worldmachine.RegisterNewsroomBeat(wmCtx, wm, spec, at)
	if err != nil {
		return ent, err
	}
	rt.ensureNewsroomGroundForecasts(ctx, ownerID, computerID, at)
	return ent, nil
}

// RegisterNewsroomStory attaches a story Texture sub-RLM (desk:texture:<docID>)
// under beatSlug when that beat is already registered in the newsroom tree (or
// desk:newsroom:offbeats when beatSlug is empty or unregistered; never mints
// new persistent beat entities) so worldMachineFrameLessons automatically
// inherits front -> beat/offbeats -> story WorldModelLessons (R28).
func (rt *Runtime) RegisterNewsroomStory(ctx context.Context, ownerID, computerID, docID, beatSlug, label string, at time.Time) (worldmachine.Entity, error) {
	if rt == nil || rt.store == nil {
		return worldmachine.Entity{}, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		computerID = rt.TextureComputerID()
	}
	if ownerID == "" || computerID == "" {
		return worldmachine.Entity{}, fmt.Errorf("%w: owner_id and computer_id are required", worldmachine.ErrInvalidInput)
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(ownerID, computerID)
	return worldmachine.RegisterNewsroomStory(wmCtx, wm, docID, beatSlug, label, at)
}

// RecordNewsroomGroundForecast records a parent desk's (front or beat)
// ground-setting forecast on the shared hypergraph.
func (rt *Runtime) RecordNewsroomGroundForecast(ctx context.Context, ownerID, computerID string, in worldmachine.ParentGroundForecastInput) (worldmachine.Event, error) {
	if rt == nil || rt.store == nil {
		return worldmachine.Event{}, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		computerID = rt.TextureComputerID()
	}
	if ownerID == "" || computerID == "" {
		return worldmachine.Event{}, fmt.Errorf("%w: owner_id and computer_id are required", worldmachine.ErrInvalidInput)
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(ownerID, computerID)
	return worldmachine.RecordParentGroundForecast(wmCtx, wm, in)
}

// CastNewsroomSurprises evaluates active parent ground forecasts against
// arriving non-private captures and persists idempotent downward surprise casts
// carrying parent WorldModelLessons (R28).
func (rt *Runtime) CastNewsroomSurprises(ctx context.Context, ownerID, computerID string, sourceIDs []string, opts worldmachine.SurpriseCastOptions, at time.Time) ([]worldmachine.NewsroomCastDecision, error) {
	if rt == nil || rt.store == nil {
		return nil, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		computerID = rt.TextureComputerID()
	}
	if ownerID == "" || computerID == "" {
		return nil, fmt.Errorf("%w: owner_id and computer_id are required", worldmachine.ErrInvalidInput)
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(ownerID, computerID)
	return worldmachine.CastSurprisesForSources(wmCtx, wm, nil, sourceIDs, opts, at)
}

// DetectAndPromoteEmergentBeats inspects offbeats for Law-L9-grounded recurring
// clusters and optionally promotes each qualifying cluster into a persistent
// beat linked under front (or its parent beat) idempotently.
func (rt *Runtime) DetectAndPromoteEmergentBeats(ctx context.Context, ownerID, computerID string, minClusterEvents, minDistinctOutlets int, promote bool, at time.Time) ([]worldmachine.EmergentBeatProposal, []worldmachine.Entity, error) {
	if rt == nil || rt.store == nil {
		return nil, nil, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		computerID = rt.TextureComputerID()
	}
	if ownerID == "" || computerID == "" {
		return nil, nil, fmt.Errorf("%w: owner_id and computer_id are required", worldmachine.ErrInvalidInput)
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(ownerID, computerID)
	snap, release, err := wm.AcquireSharedSnapshot(wmCtx)
	if err != nil {
		return nil, nil, err
	}
	defer release()
	if _, ok := snap.Entities[worldmachine.NewsroomFrontEntityID]; !ok {
		return nil, nil, nil
	}
	proposals := worldmachine.DetectEmergentBeats(snap, minClusterEvents, minDistinctOutlets)
	if !promote || len(proposals) == 0 {
		return proposals, nil, nil
	}
	release()
	// Promotion registers beats, so it takes a view with its own Entities map.
	view, releaseView, err := wm.AcquirePromotionSnapshot(wmCtx)
	if err != nil {
		return proposals, nil, err
	}
	defer releaseView()
	promoted, firstErr := rt.promoteEmergentBeatProposals(wmCtx, wm, view, proposals, at)
	return proposals, promoted, firstErr
}

// promoteEmergentBeatProposals promotes each qualifying proposal from a
// caller-owned snapshot (so N beats read the scope once and the whole sweep
// builds ONE Law L9 index via PromoteEmergentBeatsWithSnapshot). Only the
// dedicated ErrEmergentBeatProposalRejected sentinel marks an unqualified
// proposal to skip; generic ErrInvalidInput (for example a store or scope
// readiness failure) and storage errors propagate to the caller.
func (rt *Runtime) promoteEmergentBeatProposals(ctx context.Context, wm *worldmachine.Store, snap *worldmachine.Snapshot, proposals []worldmachine.EmergentBeatProposal, at time.Time) ([]worldmachine.Entity, error) {
	promoted := make([]worldmachine.Entity, 0, len(proposals))
	var firstErr error
	results := worldmachine.PromoteEmergentBeatsWithSnapshot(ctx, wm, snap, proposals, at)
	for i, res := range results {
		if res.Err != nil {
			if errors.Is(res.Err, worldmachine.ErrEmergentBeatProposalRejected) {
				log.Printf("worldmachine: skipping unqualified emergent beat proposal %q: %v", proposals[i].ProposedSlug, res.Err)
				continue
			}
			if firstErr == nil {
				firstErr = res.Err
			}
			continue
		}
		promoted = append(promoted, res.Entity)
	}
	return promoted, firstErr
}

// RecordNewsroomBeatSeed appends the seed lifecycle event and the initial
// value forecast of a freshly seeded beat. Idempotent; it never demotes a beat
// that already carries a lifecycle event or any activity.
func (rt *Runtime) RecordNewsroomBeatSeed(ctx context.Context, ownerID, computerID, beatID string, at time.Time) error {
	if rt == nil || rt.store == nil {
		return fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		computerID = rt.TextureComputerID()
	}
	if ownerID == "" || computerID == "" {
		return fmt.Errorf("%w: owner_id and computer_id are required", worldmachine.ErrInvalidInput)
	}
	return worldmachine.RecordBeatSeed(wmKernelContext(ctx), rt.store.WorldMachine(ownerID, computerID), beatID, at)
}

// RunNewsroomBeatLifecycleSweep is one pure scan of the owner's stored
// hypergraph state (K15 slice 3b, Law L6): it activates or re-warms beats whose
// arrival density crossed k_high, folds beats that stayed quiet for T windows,
// and promotes split-grade clusters, deferring (never dropping) promotions
// while a provider is refusing us. Every write has a deterministic ID, so a
// rescan or a crash restart appends nothing it already appended; it resumes no
// interrupted work. An owner without a newsroom tree is a no-op.
func (rt *Runtime) RunNewsroomBeatLifecycleSweep(ctx context.Context, ownerID, computerID string, now time.Time) (worldmachine.BeatLifecycleSweepResult, error) {
	if rt == nil || rt.store == nil {
		return worldmachine.BeatLifecycleSweepResult{}, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		computerID = rt.TextureComputerID()
	}
	if ownerID == "" || computerID == "" {
		return worldmachine.BeatLifecycleSweepResult{}, fmt.Errorf("%w: owner_id and computer_id are required", worldmachine.ErrInvalidInput)
	}
	if now.IsZero() {
		now = rt.wmHorizonNow()
	}
	wmCtx := wmKernelContext(ctx)
	return worldmachine.RunBeatLifecycleSweep(wmCtx, rt.store.WorldMachine(ownerID, computerID), now, worldmachine.BeatLifecycleSweepOptions{
		ProviderBackoffActive: rt.wmProviderBackoffActive(wmCtx, now),
	})
}

// RecordFrontTeachingScore records a beat-level or world/host teaching score
// targeting desk:newsroom:front, structurally refusing reader-attention scores.
func (rt *Runtime) RecordFrontTeachingScore(ctx context.Context, ownerID, computerID string, in worldmachine.FrontTeachingScoreInput) (worldmachine.Event, error) {
	if rt == nil || rt.store == nil {
		return worldmachine.Event{}, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		computerID = rt.TextureComputerID()
	}
	if ownerID == "" || computerID == "" {
		return worldmachine.Event{}, fmt.Errorf("%w: owner_id and computer_id are required", worldmachine.ErrInvalidInput)
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(ownerID, computerID)
	return worldmachine.RecordFrontTeachingScore(wmCtx, wm, in)
}

// WorldMachineNewsroomTree returns the pure read-only hierarchical newsroom
// tree view for (ownerID, computerID) (Laws L1 & L5; writes nothing).
func (rt *Runtime) WorldMachineNewsroomTree(ctx context.Context, ownerID, computerID string) (worldmachine.NewsroomTreeView, error) {
	if rt == nil || rt.store == nil {
		return worldmachine.NewsroomTreeView{}, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		computerID = rt.TextureComputerID()
	}
	if ownerID == "" || computerID == "" {
		return worldmachine.NewsroomTreeView{}, fmt.Errorf("%w: owner_id and computer_id are required", worldmachine.ErrInvalidInput)
	}
	wmCtx := wmKernelContext(ctx)
	snap, release, err := rt.store.WorldMachine(ownerID, computerID).AcquireSharedSnapshot(wmCtx)
	if err != nil {
		return worldmachine.NewsroomTreeView{}, err
	}
	defer release()
	return worldmachine.NewsroomTreeSnapshot(snap), nil
}

// evaluateNewsroomSurprisesAfterIngest runs asynchronously inside
// wmCaptureWorker after a capture batch commits, evaluating non-private world
// captures against active parent ground forecasts and persisting deterministic
// downward surprise casts. Owner-private captures are strictly excluded.
func (rt *Runtime) evaluateNewsroomSurprisesAfterIngest(ctx context.Context, ownerID, computerID string, results []worldmachine.CaptureIngestResult, now time.Time) {
	if len(results) == 0 {
		return
	}
	sourceIDs := make([]string, 0, len(results))
	for _, res := range results {
		if res.Replayed || res.OwnerPrivate || worldmachine.IsOwnerPrivateSource(res.Source) {
			continue
		}
		if id := strings.TrimSpace(res.Source.ID); id != "" {
			sourceIDs = append(sourceIDs, id)
		}
	}
	if len(sourceIDs) == 0 {
		return
	}
	// Route through the runtime's CastNewsroomSurprises surface so the live
	// arrival path and direct callers share one implementation. It takes the
	// one snapshot it needs itself; don't load a redundant one first.
	if _, err := rt.CastNewsroomSurprises(ctx, ownerID, computerID, sourceIDs, worldmachine.SurpriseCastOptions{}, now); err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("worldmachine: newsroom surprise routing count=%d: %v", len(sourceIDs), err)
	}
}
