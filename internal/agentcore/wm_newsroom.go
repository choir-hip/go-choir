package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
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
			if snap, err := rt.store.WorldMachine(scope.OwnerID, computerID).Snapshot(wmKernelContext(ctx)); err == nil && snap != nil {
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
	return worldmachine.BootstrapNewsroomTree(wmCtx, wm, beats, time.Now().UTC())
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
// ensure front + offbeats entities exist for every known owner on this
// computer. It never resumes or starts in-flight work (Law L6).
func (rt *Runtime) bootstrapNewsroomTreesAtBoot(ctx context.Context) {
	if rt == nil || rt.store == nil {
		return
	}
	computerID := strings.TrimSpace(rt.TextureComputerID())
	if computerID == "" {
		return
	}
	for _, ownerID := range rt.knownWMOwnersForBoot(ctx) {
		if _, err := rt.BootstrapNewsroomTree(ctx, ownerID, computerID, nil); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("worldmachine: boot newsroom bootstrap owner=%s computer=%s: %v", ownerID, computerID, err)
		}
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
	return worldmachine.RegisterNewsroomBeat(wmCtx, wm, spec, at)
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
	snap, err := wm.Snapshot(wmCtx)
	if err != nil {
		return nil, nil, err
	}
	if _, ok := snap.Entities[worldmachine.NewsroomFrontEntityID]; !ok {
		return nil, nil, nil
	}
	proposals := worldmachine.DetectEmergentBeats(snap, minClusterEvents, minDistinctOutlets)
	if !promote || len(proposals) == 0 {
		return proposals, nil, nil
	}
	promoted, firstErr := rt.promoteEmergentBeatProposals(wmCtx, wm, snap, proposals, at)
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
	snap, err := rt.store.WorldMachine(ownerID, computerID).Snapshot(wmCtx)
	if err != nil {
		return worldmachine.NewsroomTreeView{}, err
	}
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
