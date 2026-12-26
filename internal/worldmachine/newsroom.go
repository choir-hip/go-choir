package worldmachine

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
)

// K9 Station WM5: Hierarchical Autopaper Newsroom Tree on the unified
// hypergraph primitive (docs/design/world-machine-spec-2026-12-10.md §3.3,
// Laws L1, L4, L5, L6, L8, L9, owner rulings R21, R26, R28, R49, R53).
//
// Hierarchy (zero separate graph tables — pure EntityDesk + ParentEntityID):
//   - Root:       desk:newsroom:front
//   - Beats:      desk:newsroom:beat:<slug> (parent = front, or parent beat for sub-beats <parent>/<child>)
//   - Offbeats:   desk:newsroom:offbeats    (parent = front; catch-all & emergent beat incubator)
//   - Stories:    desk:texture:<docID>      (parent = owning beat or offbeats)
//
// Invariants enforced structurally:
//   - Parent forecasts set ground; post-call surprises above threshold cast down
//     with parent WorldModelLessons carried via ParentEntityID lineage (R28).
//   - Emergent sub-beats incubate in offbeats and require >= CorroborationMinOutlets
//     independent external outlets under Law L9 (excluding Choir self-citations,
//     aggregators, shorteners, and owner-private captures).
//   - desk:newsroom:front is taught strictly by child beats and world/host outcomes,
//     NEVER directly by reader attention (clicks, views, engagement, dwell, skips).

const (
	// NewsroomFrontEntityID is the canonical root front-page RLM entity ID.
	NewsroomFrontEntityID = "desk:newsroom:front"

	// NewsroomOffbeatsEntityID is the canonical catch-all offbeat incubator desk.
	NewsroomOffbeatsEntityID = "desk:newsroom:offbeats"

	// NewsroomBeatPrefix prefixes every beat and sub-beat desk entity ID.
	NewsroomBeatPrefix = "desk:newsroom:beat:"

	// NewsroomStoryPrefix prefixes every addressable story Texture sub-RLM entity
	// ID, matching wmStoryDeskEntityID in agentcore.
	NewsroomStoryPrefix = "desk:texture:"

	// Canonical reserved world and host-rule scorer entity IDs permitted to
	// submit ScoreWorld / ScoreHostRule teaching scores targeting desk:newsroom:front.
	WorldScorerEntityID    = "system:world"
	HostRuleScorerEntityID = "system:host_rule"

	// Semantic score-direction aliases for hierarchical newsroom teaching.
	// ScoreDelegateVsParent (ScoreInverse): child beat scores front, or story scores beat.
	// ScoreParentVsDelegate (ScoreSupervisory): front scores child beat, or beat scores story.
	ScoreDelegateVsParent ScoreDirection = ScoreInverse
	ScoreParentVsDelegate ScoreDirection = ScoreSupervisory

	// Entity.Metadata keys for newsroom tree nodes.
	NewsroomRoleKey        = "newsroom_role"
	NewsroomBeatSlugKey    = "beat_slug"
	NewsroomTopicsKey      = "topic_entities"
	NewsroomTopicTagsKey   = "topic_tags"
	NewsroomEmergentKey    = "emergent"
	NewsroomClusterKeyMeta = "cluster_key"
	NewsroomStoryDocIDKey  = "doc_id"
	NewsroomBeatOriginKey  = "beat_origin"
	NewsroomSeedRefKey     = "seed_ref"

	// NewsroomRole values.
	NewsroomRoleFront    = "front"
	NewsroomRoleBeat     = "beat"
	NewsroomRoleOffbeats = "offbeats"
	NewsroomRoleStory    = "story"

	// Event TopicTags and ClaimSpec.TargetKind markers for newsroom records.
	NewsroomGroundTag               = "newsroom:ground_forecast"
	NewsroomGroundTargetKind        = "newsroom_ground_forecast"
	NewsroomSurpriseCastTag         = "newsroom:surprise_cast"
	NewsroomSurpriseCastTargetKind  = "newsroom_surprise_cast"
	NewsroomBeatPromotionTag        = "newsroom:beat_promotion"
	NewsroomBeatPromotionTargetKind = "newsroom_beat_promotion"
	NewsroomBeatLifecycleTag        = "newsroom:beat_lifecycle"
	NewsroomBeatLifecycleTargetKind = "newsroom_beat_lifecycle"

	// DefaultSurpriseThreshold is the minimum surprise magnitude in [0, 1] that
	// triggers casting a surprise down from a parent desk to a child beat/story.
	DefaultSurpriseThreshold = 0.35

	// DefaultEmergentMinEvents is the default minimum number of offbeat events
	// in a cluster before proposing an emergent beat.
	DefaultEmergentMinEvents = 3

	// DefaultEmergentMinOutlets is the Law L9 minimum number of distinct
	// independent external outlets required for an emergent beat proposal.
	DefaultEmergentMinOutlets = CorroborationMinOutlets

	// maxNewsroomRecentCasts bounds the recent surprise casts listed in the
	// read-only tree view.
	maxNewsroomRecentCasts     = 50
	maxBeatSlugLength          = 96
	maxNewsroomSummaryLen      = 280
	maxNewsroomLessonTextBytes = 400
	maxNewsroomLessonRuleBytes = 200
)

// ErrFrontReaderAttentionRefused is returned whenever a reader-attention,
// click, view, dwell, or engagement scorer targets desk:newsroom:front.
// Wraps ErrInvalidInput so callers checking either sentinel match.
var ErrFrontReaderAttentionRefused = fmt.Errorf("%w: front desk is taught only by beats and the world, never directly by reader attention", ErrInvalidInput)

// ErrEmergentBeatProposalRejected is returned when an emergent-beat proposal
// fails Law L9 or structural qualification (invalid slug/parent, unknown or
// owner-private direct/transitive provenance, owner-private entity, or fewer
// than CorroborationMinOutlets verified external outlets). It wraps
// ErrInvalidInput so callers checking either sentinel match; sweeps skip ONLY
// this sentinel, never generic ErrInvalidInput store/scope failures.
var ErrEmergentBeatProposalRejected = fmt.Errorf("%w: emergent beat proposal rejected", ErrInvalidInput)

func emergentBeatProposalRejected(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrEmergentBeatProposalRejected, fmt.Sprintf(format, args...))
}

// NormalizeBeatSlug validates and canonicalizes a beat or sub-beat slug
// (e.g. "Energy" -> "energy", "Energy / Grid Storage" -> "energy/grid-storage").
func NormalizeBeatSlug(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "", fmt.Errorf("%w: beat slug is required", ErrInvalidInput)
	}
	if strings.HasPrefix(s, NewsroomBeatPrefix) {
		s = strings.TrimPrefix(s, NewsroomBeatPrefix)
	}
	if strings.HasPrefix(s, "/") || strings.HasSuffix(s, "/") || strings.Contains(s, "..") {
		return "", fmt.Errorf("%w: invalid beat slug %q", ErrInvalidInput, raw)
	}
	parts := strings.Split(s, "/")
	if len(parts) == 0 || len(parts) > 4 {
		return "", fmt.Errorf("%w: beat slug %q exceeds depth bounds", ErrInvalidInput, raw)
	}
	cleanParts := make([]string, 0, len(parts))
	for _, part := range parts {
		seg := sanitizeSlugSegment(part)
		if seg == "" || seg == "." || seg == ".." || seg == "front" || seg == "offbeats" {
			return "", fmt.Errorf("%w: invalid beat slug segment %q in %q", ErrInvalidInput, part, raw)
		}
		cleanParts = append(cleanParts, seg)
	}
	joined := strings.Join(cleanParts, "/")
	if len(joined) > maxBeatSlugLength {
		return "", fmt.Errorf("%w: beat slug %q exceeds %d bytes", ErrInvalidInput, raw, maxBeatSlugLength)
	}
	return joined, nil
}

func sanitizeSlugSegment(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	b.Grow(len(raw))
	lastDash := false
	for _, r := range raw {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || unicode.IsSpace(r):
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// NewsroomBeatEntityID returns the canonical entity ID desk:newsroom:beat:<slug>
// for slug, or empty string if slug is invalid.
func NewsroomBeatEntityID(slug string) string {
	norm, err := NormalizeBeatSlug(slug)
	if err != nil {
		return ""
	}
	return NewsroomBeatPrefix + norm
}

// NewsroomStoryEntityID returns the canonical story Texture sub-RLM entity ID
// desk:texture:<docID> (matching wmStoryDeskEntityID in agentcore).
func NewsroomStoryEntityID(docID string) string {
	docID = strings.TrimSpace(docID)
	if docID == "" {
		return ""
	}
	if strings.HasPrefix(docID, NewsroomStoryPrefix) {
		docID = strings.TrimPrefix(docID, NewsroomStoryPrefix)
	}
	if docID == "" {
		return ""
	}
	return NewsroomStoryPrefix + docID
}

// IsNewsroomFront reports whether id is the root front desk entity ID.
func IsNewsroomFront(id string) bool {
	return strings.TrimSpace(id) == NewsroomFrontEntityID
}

// IsNewsroomOffbeats reports whether id is the offbeats desk entity ID.
func IsNewsroomOffbeats(id string) bool {
	return strings.TrimSpace(id) == NewsroomOffbeatsEntityID
}

// IsNewsroomBeat reports whether id is a valid beat or sub-beat desk entity ID.
func IsNewsroomBeat(id string) bool {
	id = strings.TrimSpace(id)
	if !strings.HasPrefix(id, NewsroomBeatPrefix) {
		return false
	}
	_, err := NormalizeBeatSlug(strings.TrimPrefix(id, NewsroomBeatPrefix))
	return err == nil
}

// IsNewsroomStory reports whether id is a story Texture sub-RLM entity ID.
func IsNewsroomStory(id string) bool {
	id = strings.TrimSpace(id)
	return strings.HasPrefix(id, NewsroomStoryPrefix) && len(id) > len(NewsroomStoryPrefix)
}

// IsNewsroomParentDesk reports whether id is a parent desk that sets ground
// forecasts for children (front or a beat).
func IsNewsroomParentDesk(id string) bool {
	return IsNewsroomFront(id) || IsNewsroomBeat(id)
}

// NewsroomBeatSlug extracts the normalized beat slug from desk:newsroom:beat:<slug>.
func NewsroomBeatSlug(id string) string {
	id = strings.TrimSpace(id)
	if !strings.HasPrefix(id, NewsroomBeatPrefix) {
		return ""
	}
	norm, err := NormalizeBeatSlug(strings.TrimPrefix(id, NewsroomBeatPrefix))
	if err != nil {
		return ""
	}
	return norm
}

// NewsroomStoryDocID extracts the Texture docID from desk:texture:<docID>.
func NewsroomStoryDocID(id string) string {
	id = strings.TrimSpace(id)
	if !IsNewsroomStory(id) {
		return ""
	}
	return strings.TrimPrefix(id, NewsroomStoryPrefix)
}

// NewsroomBeatParentEntityID returns the canonical parent desk ID for a beat
// entity ID: desk:newsroom:beat:<parent> for hierarchical sub-beats
// ("<parent>/<child>"), or desk:newsroom:front for top-level beats.
func NewsroomBeatParentEntityID(beatEntityID string) string {
	slug := NewsroomBeatSlug(beatEntityID)
	if slug == "" {
		return ""
	}
	if idx := strings.LastIndex(slug, "/"); idx > 0 {
		return NewsroomBeatPrefix + slug[:idx]
	}
	return NewsroomFrontEntityID
}

// canonicalNewsroomDeskID trims and canonicalizes a newsroom desk entity ID
// (e.g. "desk:newsroom:beat:Energy/Grid_Storage" -> "desk:newsroom:beat:energy/grid-storage").
func canonicalNewsroomDeskID(id string) string {
	id = strings.TrimSpace(id)
	if IsNewsroomBeat(id) {
		return NewsroomBeatEntityID(id)
	}
	return id
}

// NewsroomGroundForecastEventID returns a deterministic ID for a parent ground forecast.
func NewsroomGroundForecastEventID(parentDeskID string, joinedEntities []string, horizon time.Time) string {
	normEnts := normalizeIDs(joinedEntities)
	key := strings.TrimSpace(parentDeskID) + "|" + strings.Join(normEnts, ",") + "|" + horizon.UTC().Format(time.RFC3339Nano)
	return "wm:newsroom:ground:" + captureShortHash(key)
}

// NewsroomSurpriseCastEventID returns a deterministic ID for a downward surprise
// routing decision so replay and concurrent passes are strictly idempotent.
func NewsroomSurpriseCastEventID(parentDeskID, targetChildID, sourceID, parentForecastID string) string {
	key := strings.TrimSpace(parentDeskID) + "|" + strings.TrimSpace(targetChildID) + "|" +
		strings.TrimSpace(sourceID) + "|" + strings.TrimSpace(parentForecastID)
	return "wm:newsroom:cast:" + captureShortHash(key)
}

// NewsroomBeatPromotionEventID returns a deterministic ID for an emergent beat
// promotion audit event.
func NewsroomBeatPromotionEventID(parentDeskID, beatEntityID, clusterKey string) string {
	key := strings.TrimSpace(parentDeskID) + "|" + strings.TrimSpace(beatEntityID) + "|" + strings.TrimSpace(clusterKey)
	return "wm:newsroom:promote:" + captureShortHash(key)
}

// NewsroomFrontScoreEventID returns a deterministic ID for a front-page teaching score.
func NewsroomFrontScoreEventID(scorerDeskID, forecastEventID string, direction ScoreDirection) string {
	key := strings.TrimSpace(scorerDeskID) + "|" + strings.TrimSpace(forecastEventID) + "|" + string(direction)
	return "wm:newsroom:front_score:" + captureShortHash(key)
}

// NewsroomBeatSpec describes a beat or sub-beat desk in the newsroom tree.
type NewsroomBeatSpec struct {
	Slug           string     `json:"slug"`
	Label          string     `json:"label,omitempty"`
	ParentBeatSlug string     `json:"parent_beat_slug,omitempty"` // empty -> parent is desk:newsroom:front
	TopicEntities  []string   `json:"topic_entities,omitempty"`
	TopicTags      []string   `json:"topic_tags,omitempty"`
	Emergent       bool       `json:"emergent,omitempty"`
	ClusterKey     string     `json:"cluster_key,omitempty"`
	BeatOrigin     BeatOrigin `json:"beat_origin,omitempty"`
	SeedRef        string     `json:"seed_ref,omitempty"`
}

// NewsroomBeatOptions carries optional append-once provenance metadata stamped
// on a newly registered beat. Zero values preserve the legacy registration.
type NewsroomBeatOptions struct {
	BeatOrigin BeatOrigin
	SeedRef    string
}

// NewsroomBootstrapResult reports which newsroom entities were newly registered
// versus already present in the append-once hypergraph.
type NewsroomBootstrapResult struct {
	Created  []string `json:"created,omitempty"`
	Existing []string `json:"existing,omitempty"`
}

func makeFrontEntity(at time.Time) Entity {
	return Entity{
		ID:        NewsroomFrontEntityID,
		Kind:      EntityDesk,
		Label:     "Front Page",
		CreatedAt: at.UTC(),
		Metadata: map[string]string{
			NewsroomRoleKey: NewsroomRoleFront,
		},
	}
}

func makeOffbeatsEntity(at time.Time) Entity {
	return Entity{
		ID:             NewsroomOffbeatsEntityID,
		Kind:           EntityDesk,
		Label:          "Offbeats",
		ParentEntityID: NewsroomFrontEntityID,
		CreatedAt:      at.UTC(),
		Metadata: map[string]string{
			NewsroomRoleKey: NewsroomRoleOffbeats,
		},
	}
}

func makeBeatEntity(spec NewsroomBeatSpec, at time.Time) (Entity, error) {
	slug, err := NormalizeBeatSlug(spec.Slug)
	if err != nil {
		return Entity{}, err
	}
	parentID := NewsroomFrontEntityID
	if strings.TrimSpace(spec.ParentBeatSlug) != "" {
		parentSlug, err := NormalizeBeatSlug(spec.ParentBeatSlug)
		if err != nil {
			return Entity{}, fmt.Errorf("parent beat slug: %w", err)
		}
		// If slug is bare (e.g. "grid") while ParentBeatSlug is "energy", compose "energy/grid".
		if !strings.Contains(slug, "/") {
			slug, err = NormalizeBeatSlug(parentSlug + "/" + slug)
			if err != nil {
				return Entity{}, err
			}
		}
		parentID = NewsroomBeatPrefix + parentSlug
	} else if idx := strings.LastIndex(slug, "/"); idx > 0 {
		parentID = NewsroomBeatPrefix + slug[:idx]
	}

	label := strings.TrimSpace(spec.Label)
	if label == "" {
		label = slug
	}
	// Strip any owner-private entities/tags defensively before storing on a shared beat.
	var topicEnts []string
	for _, e := range normalizeIDs(spec.TopicEntities) {
		if !IsOwnerPrivateLabel(e) {
			topicEnts = append(topicEnts, e)
		}
	}
	var topicTags []string
	for _, tag := range normalizeIDs(spec.TopicTags) {
		if !IsOwnerPrivateLabel(tag) {
			topicTags = append(topicTags, strings.ToLower(tag))
		}
	}
	topicTags = normalizeIDs(topicTags)

	meta := map[string]string{
		NewsroomRoleKey:     NewsroomRoleBeat,
		NewsroomBeatSlugKey: slug,
	}
	if len(topicEnts) > 0 {
		meta[NewsroomTopicsKey] = strings.Join(topicEnts, ",")
	}
	if len(topicTags) > 0 {
		meta[NewsroomTopicTagsKey] = strings.Join(topicTags, ",")
	}
	if spec.Emergent {
		meta[NewsroomEmergentKey] = "true"
	}
	if ck := strings.TrimSpace(spec.ClusterKey); ck != "" {
		meta[NewsroomClusterKeyMeta] = ck
	}
	origin := spec.BeatOrigin
	if origin == "" && spec.Emergent {
		origin = BeatOriginEmergent
	}
	if origin != "" {
		if !origin.Valid() {
			return Entity{}, fmt.Errorf("%w: invalid beat_origin %q", ErrInvalidInput, origin)
		}
		meta[NewsroomBeatOriginKey] = string(origin)
	}
	if ref := strings.TrimSpace(spec.SeedRef); ref != "" {
		meta[NewsroomSeedRefKey] = ref
	}
	return Entity{
		ID:             NewsroomBeatPrefix + slug,
		Kind:           EntityDesk,
		Label:          label,
		ParentEntityID: parentID,
		CreatedAt:      at.UTC(),
		Metadata:       meta,
	}, nil
}

func forgetEntities(snap *Snapshot, ents []Entity) {
	for _, ent := range ents {
		delete(snap.Entities, ent.ID)
	}
}

// desiredNewsroomEntities lists front, offbeats and the given beats with their
// ancestor chains, parents before children.
func desiredNewsroomEntities(beats []NewsroomBeatSpec, at time.Time) ([]Entity, error) {
	desired := []Entity{
		makeFrontEntity(at),
		makeOffbeatsEntity(at),
	}
	seenIDs := map[string]bool{
		NewsroomFrontEntityID:    true,
		NewsroomOffbeatsEntityID: true,
	}

	// Build beat entities (ensuring ancestor beats exist before child sub-beats).
	var beatEnts []Entity
	for _, spec := range beats {
		ent, err := makeBeatEntity(spec, at)
		if err != nil {
			return nil, err
		}
		// Ensure intermediate parent beats for multi-segment slugs (e.g. a/b/c).
		slug := NewsroomBeatSlug(ent.ID)
		segs := strings.Split(slug, "/")
		for depth := 1; depth < len(segs); depth++ {
			ancSlug := strings.Join(segs[:depth], "/")
			ancID := NewsroomBeatPrefix + ancSlug
			if !seenIDs[ancID] {
				ancEnt, ancErr := makeBeatEntity(NewsroomBeatSpec{Slug: ancSlug}, at)
				if ancErr != nil {
					return nil, ancErr
				}
				seenIDs[ancID] = true
				beatEnts = append(beatEnts, ancEnt)
			}
		}
		if !seenIDs[ent.ID] {
			seenIDs[ent.ID] = true
			beatEnts = append(beatEnts, ent)
		}
	}
	sort.Slice(beatEnts, func(i, j int) bool {
		di := strings.Count(beatEnts[i].ID, "/")
		dj := strings.Count(beatEnts[j].ID, "/")
		if di != dj {
			return di < dj
		}
		return beatEnts[i].ID < beatEnts[j].ID
	})
	desired = append(desired, beatEnts...)
	return desired, nil
}

// BootstrapNewsroomTree idempotently ensures desk:newsroom:front,
// desk:newsroom:offbeats, and any configured beats exist in wm (pure entity
// registration; never resumes interrupted in-flight work under Law L6).
func BootstrapNewsroomTree(ctx context.Context, wm *Store, beats []NewsroomBeatSpec, at time.Time) (NewsroomBootstrapResult, error) {
	if wm == nil {
		return NewsroomBootstrapResult{}, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	if err := wm.checkReady(); err != nil {
		return NewsroomBootstrapResult{}, err
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}

	desired, err := desiredNewsroomEntities(beats, at)
	if err != nil {
		return NewsroomBootstrapResult{}, err
	}

	// Point reads, not a scope snapshot: this runs inside Runtime.Start.
	stored, err := storedNewsroomEntities(ctx, wm, desired)
	if err != nil {
		return NewsroomBootstrapResult{}, err
	}
	return createMissingNewsroomEntities(ctx, wm, stored, desired)
}

// storedNewsroomEntities point-reads the members of desired that are already
// stored into a partial snapshot.
func storedNewsroomEntities(ctx context.Context, wm *Store, desired []Entity) (*Snapshot, error) {
	stored := &Snapshot{Entities: make(map[string]Entity, len(desired))}
	for _, want := range desired {
		got, ok, err := wm.GetEntity(ctx, want.ID)
		if err != nil {
			return nil, err
		}
		if ok {
			stored.Entities[want.ID] = got
		}
	}
	return stored, nil
}

// createMissingNewsroomEntities writes the desired entities snap does not hold
// and leaves snap.Entities matching what is stored for all of desired. snap
// need only hold the already-stored members of desired.
func createMissingNewsroomEntities(ctx context.Context, wm *Store, snap *Snapshot, desired []Entity) (NewsroomBootstrapResult, error) {
	if snap.Entities == nil {
		snap.Entities = make(map[string]Entity)
	}
	batch := newCaptureCommitBatch()
	var res NewsroomBootstrapResult
	var toCreate []Entity
	for _, ent := range desired {
		if _, exists := snap.Entities[ent.ID]; exists {
			res.Existing = append(res.Existing, ent.ID)
			continue
		}
		if err := batch.addEntity(wm, snap, ent); err != nil {
			forgetEntities(snap, toCreate)
			return NewsroomBootstrapResult{}, err
		}
		toCreate = append(toCreate, ent)
	}
	if batch.len() == 0 {
		sort.Strings(res.Existing)
		return res, nil
	}
	if err := batch.commit(ctx, wm); err != nil {
		// batch.addEntity staged these into snap; none is known to be stored.
		forgetEntities(snap, toCreate)
		if !errors.Is(err, ErrConflict) {
			return NewsroomBootstrapResult{}, err
		}
		// Concurrent bootstrap raced; fall back to idempotent per-entity PutEntity.
		for _, ent := range toCreate {
			putErr := wm.PutEntity(ctx, ent)
			if putErr == nil {
				res.Created = append(res.Created, ent.ID)
				snap.Entities[ent.ID] = ent
			} else if errors.Is(putErr, ErrAlreadyExists) || errors.Is(putErr, ErrConflict) {
				res.Existing = append(res.Existing, ent.ID)
				stored, ok, getErr := wm.GetEntity(ctx, ent.ID)
				if getErr != nil {
					return NewsroomBootstrapResult{}, getErr
				}
				if ok {
					snap.Entities[ent.ID] = stored
				}
			} else {
				return NewsroomBootstrapResult{}, putErr
			}
		}
	} else {
		for _, ent := range toCreate {
			res.Created = append(res.Created, ent.ID)
		}
	}
	sort.Strings(res.Created)
	sort.Strings(res.Existing)
	return res, nil
}

// RegisterNewsroomBeat idempotently registers one beat (or sub-beat) along with
// its ancestor chain up to desk:newsroom:front.
func RegisterNewsroomBeat(ctx context.Context, wm *Store, spec NewsroomBeatSpec, at time.Time) (Entity, error) {
	return RegisterNewsroomBeatWithOptions(ctx, wm, spec, NewsroomBeatOptions{}, at)
}

// RegisterNewsroomBeatWithOptions idempotently registers one beat (or sub-beat)
// along with its ancestor chain, applying optional origin/seed-ref metadata on
// creation. Existing beats are never rewritten (append-once entities).
func RegisterNewsroomBeatWithOptions(ctx context.Context, wm *Store, spec NewsroomBeatSpec, opts NewsroomBeatOptions, at time.Time) (Entity, error) {
	if opts.BeatOrigin != "" {
		spec.BeatOrigin = opts.BeatOrigin
	}
	if ref := strings.TrimSpace(opts.SeedRef); ref != "" {
		spec.SeedRef = ref
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	if wm == nil {
		return Entity{}, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	// Point reads of the entities this beat needs, not a scope snapshot.
	desired, err := desiredNewsroomEntities([]NewsroomBeatSpec{spec}, at)
	if err != nil {
		return Entity{}, err
	}
	stored, err := storedNewsroomEntities(ctx, wm, desired)
	if err != nil {
		return Entity{}, err
	}
	return registerNewsroomBeatWithSnapshot(ctx, wm, stored, spec, at)
}

// registerNewsroomBeatWithSnapshot writes the beat and any missing ancestors
// against snap, updating snap.Entities, and returns the stored beat.
func registerNewsroomBeatWithSnapshot(ctx context.Context, wm *Store, snap *Snapshot, spec NewsroomBeatSpec, at time.Time) (Entity, error) {
	ent, err := makeBeatEntity(spec, at)
	if err != nil {
		return Entity{}, err
	}
	desired, err := desiredNewsroomEntities([]NewsroomBeatSpec{spec}, at)
	if err != nil {
		return Entity{}, err
	}
	if _, err := createMissingNewsroomEntities(ctx, wm, snap, desired); err != nil {
		return Entity{}, err
	}
	if got, ok := snap.Entities[ent.ID]; ok {
		return got, nil
	}
	return ent, nil
}

// RegisterNewsroomStory idempotently attaches a persistent, addressable story
// Texture sub-RLM (desk:texture:<docID>) under an already-registered beat
// (desk:newsroom:beat:<slug>) or desk:newsroom:offbeats when beatSlug is empty,
// "offbeats", or not yet registered in the newsroom tree. It never mints new
// persistent beat entities from caller/cell input (explicit beat creation runs
// only through BootstrapNewsroomTree, RegisterNewsroomBeat, or
// PromoteEmergentBeat), ensuring WorldModelLessons hands down
// front -> beat/offbeats -> story lessons automatically (R28).
func RegisterNewsroomStory(ctx context.Context, wm *Store, docID, beatSlug, label string, at time.Time) (Entity, error) {
	if wm == nil {
		return Entity{}, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	storyID := NewsroomStoryEntityID(docID)
	if storyID == "" {
		return Entity{}, fmt.Errorf("%w: story doc_id is required", ErrInvalidInput)
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}

	if _, err := BootstrapNewsroomTree(ctx, wm, nil, at); err != nil {
		return Entity{}, err
	}

	parentID := NewsroomOffbeatsEntityID
	cleanSlug := ""
	rawBeat := strings.TrimSpace(beatSlug)
	if rawBeat != "" && rawBeat != NewsroomOffbeatsEntityID && !strings.EqualFold(rawBeat, NewsroomRoleOffbeats) {
		norm, err := NormalizeBeatSlug(rawBeat)
		if err != nil {
			return Entity{}, err
		}
		candidateID := NewsroomBeatPrefix + norm
		snap, release, err := wm.AcquireSharedSnapshot(ctx)
		if err != nil {
			return Entity{}, err
		}
		if existingBeat, registered := snap.Entities[candidateID]; registered &&
			existingBeat.Kind == EntityDesk &&
			isSelfOrAncestor(snap, NewsroomFrontEntityID, candidateID) {
			cleanSlug = norm
			parentID = candidateID
		}
		release()
	}

	cleanDocID := NewsroomStoryDocID(storyID)
	meta := map[string]string{
		NewsroomRoleKey:       NewsroomRoleStory,
		NewsroomStoryDocIDKey: cleanDocID,
	}
	if cleanSlug != "" {
		meta[NewsroomBeatSlugKey] = cleanSlug
	} else {
		meta[NewsroomBeatSlugKey] = NewsroomRoleOffbeats
	}
	storyLabel := strings.TrimSpace(label)
	if storyLabel == "" {
		storyLabel = cleanDocID
	}
	ent := Entity{
		ID:             storyID,
		Kind:           EntityDesk,
		Label:          storyLabel,
		ParentEntityID: parentID,
		CreatedAt:      at,
		Metadata:       meta,
	}
	err := wm.PutEntity(ctx, ent)
	if err == nil {
		return ent, nil
	}
	if errors.Is(err, ErrAlreadyExists) || errors.Is(err, ErrConflict) {
		snap, release, snapErr := wm.AcquireSharedSnapshot(ctx)
		if snapErr != nil {
			return Entity{}, snapErr
		}
		defer release()
		if existing, ok := snap.Entities[storyID]; ok {
			return existing, nil
		}
	}
	return Entity{}, err
}

// ParentGroundForecastInput specifies a ground-setting forecast issued by a
// parent desk (front or a beat) over one or more entities/topics.
type ParentGroundForecastInput struct {
	ForecastID     string
	ParentDeskID   string
	JoinedEntities []string
	TopicTags      []string
	Probability    float64
	Horizon        time.Time
	GraceBuffer    time.Duration
	CreatedAt      time.Time
	Summary        string
	Vector         []float64
	SupersedesID   string
}

// RecordParentGroundForecast records a parent desk's (front or beat) ground
// forecast on the shared hypergraph (idempotent on deterministic ForecastID).
// Parent forecasts set ground for child desks; post-call captures/collisions
// violating them trigger downward surprise casts.
func RecordParentGroundForecast(ctx context.Context, wm *Store, in ParentGroundForecastInput) (Event, error) {
	if wm == nil {
		return Event{}, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	g, err := prepareParentGroundForecast(in)
	if err != nil {
		return Event{}, err
	}
	if _, err := BootstrapNewsroomTree(ctx, wm, g.beatSpecs(), g.createdAt); err != nil {
		return Event{}, err
	}

	snap, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return Event{}, err
	}
	defer release()
	// A dormant beat has no wake-eligible work and issues no new ground
	// forecasts (K15 slice 3b); it re-warms through the lifecycle sweep first.
	if IsNewsroomBeat(g.parentID) && BeatLifecycle(snap, g.parentID) == BeatLifecycleDormant {
		return Event{}, g.dormantError()
	}
	ev := g.event(parentLessonIDs(snap, g.parentID))
	prior, hadPrior := snap.Events[ev.Envelope.ID]
	release()
	return callGroundForecast(ctx, wm, ev, prior, hadPrior)
}

// callGroundForecast writes one ground forecast; an id already stored with a
// different body answers with the stored event (prior, when the caller saw it).
func callGroundForecast(ctx context.Context, wm *Store, ev, prior Event, hadPrior bool) (Event, error) {
	if err := wm.Call(ctx, ev); err != nil {
		if errors.Is(err, ErrAlreadyExists) {
			if hadPrior {
				return prior, nil
			}
			freshSnap, freshRelease, snapErr := wm.AcquireSharedSnapshot(ctx)
			defer freshRelease()
			if snapErr == nil {
				if existing, ok := freshSnap.Events[ev.Envelope.ID]; ok {
					return existing, nil
				}
			}
		}
		return Event{}, err
	}
	return ev, nil
}

// ParentGroundForecastErrors is what RecordParentGroundForecasts returns when
// some inputs were refused: one entry per input, nil where it succeeded.
type ParentGroundForecastErrors []error

func (e ParentGroundForecastErrors) Error() string {
	return errors.Join(e...).Error()
}

// Unwrap lets errors.Is see every per-input error.
func (e ParentGroundForecastErrors) Unwrap() []error {
	var out []error
	for _, err := range e {
		if err != nil {
			out = append(out, err)
		}
	}
	return out
}

// RecordParentGroundForecasts is RecordParentGroundForecast for many inputs:
// the same events, written in one commit, so a held snapshot is copied once
// and not once per forecast. The result has one event per input, zero where
// that input was refused; refusals come back as ParentGroundForecastErrors
// and leave the other inputs recorded. Any other error means nothing is known
// to be written.
func RecordParentGroundForecasts(ctx context.Context, wm *Store, inputs []ParentGroundForecastInput) ([]Event, error) {
	if wm == nil {
		return nil, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	if err := wm.checkReady(); err != nil {
		return nil, err
	}
	out := make([]Event, len(inputs))
	perInput := make(ParentGroundForecastErrors, len(inputs))
	refused := false
	refuse := func(i int, err error) { perInput[i], refused = err, true }

	prepared := make([]*parentGroundForecast, len(inputs))
	var desired []Entity
	seenEntity := make(map[string]bool)
	for i, in := range inputs {
		g, err := prepareParentGroundForecast(in)
		if err != nil {
			refuse(i, err)
			continue
		}
		// One input at a time, so each new beat keeps the first input that
		// named it, as one-at-a-time calls would.
		ents, err := desiredNewsroomEntities(g.beatSpecs(), g.createdAt)
		if err != nil {
			refuse(i, err)
			continue
		}
		for _, ent := range ents {
			if !seenEntity[ent.ID] {
				seenEntity[ent.ID] = true
				desired = append(desired, ent)
			}
		}
		prepared[i] = &g
	}
	if len(desired) > 0 {
		stored, err := storedNewsroomEntities(ctx, wm, desired)
		if err != nil {
			return nil, err
		}
		if _, err := createMissingNewsroomEntities(ctx, wm, stored, desired); err != nil {
			return nil, err
		}
	}

	snap, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	states := BeatLifecycles(snap)
	lessons := make(map[string][]string)
	var pending []Event
	var pendingAt []int // input index of pending[k]
	firstAt := make(map[string]int)
	type repeat struct {
		i, first int
		ev       Event
	}
	var repeats []repeat // later inputs under an id already pending
	for i, g := range prepared {
		if g == nil {
			continue
		}
		if IsNewsroomBeat(g.parentID) && states[g.parentID] == BeatLifecycleDormant {
			refuse(i, g.dormantError())
			continue
		}
		ids, ok := lessons[g.parentID]
		if !ok {
			ids = parentLessonIDs(snap, g.parentID)
			lessons[g.parentID] = ids
		}
		ev := g.event(ids)
		if prior, exists := snap.Events[ev.Envelope.ID]; exists {
			out[i] = prior
			continue
		}
		if first, dup := firstAt[ev.Envelope.ID]; dup {
			repeats = append(repeats, repeat{i: i, first: first, ev: ev})
			continue
		}
		firstAt[ev.Envelope.ID] = i
		pending = append(pending, ev)
		pendingAt = append(pendingAt, i)
	}
	release()

	if err := wm.callBatch(ctx, pending); err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		// Nothing of a refused batch is written. Write one at a time so only
		// the conflicting or invalid event answers for itself.
		for k, ev := range pending {
			i := pendingAt[k]
			got, err := callGroundForecast(ctx, wm, ev, Event{}, false)
			if err != nil {
				refuse(i, err)
				continue
			}
			out[i] = got
		}
	} else {
		for k, ev := range pending {
			out[pendingAt[k]] = ev
		}
	}
	for _, r := range repeats {
		if perInput[r.first] == nil {
			out[r.i] = out[r.first]
			continue
		}
		// The first was refused, so this one answers for itself.
		got, err := callGroundForecast(ctx, wm, r.ev, Event{}, false)
		if err != nil {
			refuse(r.i, err)
			continue
		}
		out[r.i] = got
	}
	if refused {
		return out, perInput
	}
	return out, nil
}

// parentGroundForecast is one validated ParentGroundForecastInput.
type parentGroundForecast struct {
	in                 ParentGroundForecastInput
	parentID           string
	joined             []string
	createdAt, horizon time.Time
}

func prepareParentGroundForecast(in ParentGroundForecastInput) (parentGroundForecast, error) {
	parentID := canonicalNewsroomDeskID(in.ParentDeskID)
	if !IsNewsroomParentDesk(parentID) {
		return parentGroundForecast{}, fmt.Errorf("%w: parent_desk_id %q must be %s or a beat desk (%s<slug>)", ErrInvalidInput, in.ParentDeskID, NewsroomFrontEntityID, NewsroomBeatPrefix)
	}
	joined := normalizeIDs(in.JoinedEntities)
	if len(joined) == 0 {
		return parentGroundForecast{}, fmt.Errorf("%w: parent ground forecast requires at least one joined entity", ErrInvalidInput)
	}
	for _, ent := range joined {
		if IsOwnerPrivateLabel(ent) {
			return parentGroundForecast{}, fmt.Errorf("%w: owner-private entity cannot be placed in a shared newsroom ground forecast", ErrInvalidInput)
		}
	}
	if !validProb(in.Probability) {
		return parentGroundForecast{}, fmt.Errorf("%w: probability must be in [0,1]", ErrInvalidInput)
	}
	if in.Horizon.IsZero() {
		return parentGroundForecast{}, fmt.Errorf("%w: horizon is required", ErrInvalidInput)
	}
	createdAt := in.CreatedAt.UTC()
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	horizon := in.Horizon.UTC()
	if !horizon.After(createdAt) {
		return parentGroundForecast{}, fmt.Errorf("%w: horizon must be strictly after created_at", ErrInvalidInput)
	}

	return parentGroundForecast{in: in, parentID: parentID, joined: joined, createdAt: createdAt, horizon: horizon}, nil
}

// beatSpecs is what BootstrapNewsroomTree needs for the parent desk.
func (g parentGroundForecast) beatSpecs() []NewsroomBeatSpec {
	if !IsNewsroomBeat(g.parentID) {
		return nil
	}
	return []NewsroomBeatSpec{{
		Slug:          NewsroomBeatSlug(g.parentID),
		TopicEntities: g.joined,
		TopicTags:     g.in.TopicTags,
	}}
}

func (g parentGroundForecast) dormantError() error {
	return fmt.Errorf("%w: dormant beat %s issues no new ground forecasts", ErrInvalidInput, g.parentID)
}

// parentLessonIDs are the active lineage lesson IDs a ground forecast of
// parentID carries (R28).
func parentLessonIDs(snap *Snapshot, parentID string) []string {
	lessons := WorldModelLessons(snap, parentID)
	ids := make([]string, 0, len(lessons))
	for _, l := range lessons {
		ids = append(ids, l.Event.Envelope.ID)
	}
	return ids
}

func (g parentGroundForecast) event(lessonIDs []string) Event {
	in, parentID, joined, createdAt, horizon := g.in, g.parentID, g.joined, g.createdAt, g.horizon
	fcID := strings.TrimSpace(in.ForecastID)
	if fcID == "" {
		fcID = NewsroomGroundForecastEventID(parentID, joined, horizon)
	}
	tags := make([]string, 0, len(in.TopicTags)+2)
	tags = append(tags, NewsroomGroundTag)
	if IsNewsroomBeat(parentID) {
		tags = append(tags, "beat:"+NewsroomBeatSlug(parentID))
	} else {
		tags = append(tags, "beat:front")
	}
	for _, t := range in.TopicTags {
		t = strings.TrimSpace(t)
		if t != "" && !IsOwnerPrivateLabel(t) {
			tags = append(tags, t)
		}
	}
	tags = normalizeIDs(tags)

	return Event{
		Envelope: EventEnvelope{
			ID:                fcID,
			AuthorEntityID:    parentID,
			Stroke:            StrokeForecast,
			Tense:             TenseForecast,
			BackingKind:       BackingClaim,
			InterventionMode:  InterventionBaseline,
			CreatedAt:         createdAt,
			Horizon:           horizon,
			GraceBuffer:       in.GraceBuffer,
			JoinedEntities:    joined,
			SupersedesEventID: strings.TrimSpace(in.SupersedesID),
			ParentLessonIDs:   slices.Clone(lessonIDs),
			TopicTags:         tags,
			Vector:            in.Vector,
		},
		Payload: &EventPayload{
			Claim: &ClaimSpec{
				Probability: in.Probability,
				Distribution: map[string]float64{
					"yes": in.Probability,
					"no":  1.0 - in.Probability,
				},
				Horizon:     horizon,
				GraceBuffer: in.GraceBuffer,
				TargetKind:  NewsroomGroundTargetKind,
				Summary:     clipCaptureText(strings.TrimSpace(in.Summary), maxNewsroomSummaryLen),
			},
		},
	}
}

// ComputeSurpriseMagnitude computes the deterministic surprise magnitude in
// [0, 1] for an arriving capture/collision against a parent forecast holding
// parentProb:
//   - CollisionContradicts: high surprise weighted by parent confidence max(p, 1-p)
//     and moderated modestly by capture uncertainty u.
//   - CollisionAdds: residual (1 - p) against parent expectation, moderated by u
//     (unexpected additions when parent gave low probability produce high surprise;
//     expected additions when parent already gave high probability do not).
//   - CollisionConfirms: when a post-call capture matches a forecast that the
//     parent leaned AGAINST (p < 0.5), the unexpected occurrence has surprise
//     (1 - p) * confidence; when p >= 0.5 it confirms expectation (surprise 0).
//   - CollisionRepeats: 0 (duplicate; never casts down).
func ComputeSurpriseMagnitude(parentProb float64, relation CollisionRelation, uncertainty float64) float64 {
	if !validProb(parentProb) {
		parentProb = 0.5
	}
	if !validProb(uncertainty) {
		uncertainty = 0.25
	}
	confidence := 1.0 - 0.3*uncertainty
	switch relation {
	case CollisionContradicts:
		base := math.Max(parentProb, 1.0-parentProb)
		if base < 0.5 {
			base = 0.5
		}
		return clampUnit(base * confidence)
	case CollisionAdds:
		residual := 1.0 - parentProb
		return clampUnit(residual * confidence)
	case CollisionConfirms:
		if parentProb < 0.5 {
			return clampUnit((1.0 - parentProb) * confidence)
		}
		return 0
	default:
		return 0
	}
}

func clampUnit(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// SurpriseCastOptions configures pure surprise-routing evaluation.
type SurpriseCastOptions struct {
	// Threshold is the minimum surprise magnitude in (0, 1] required to cast
	// down. Defaults to DefaultSurpriseThreshold (0.35) when <= 0.
	Threshold float64
	// OnlySourceIDs restricts evaluation to the listed capture Source IDs when
	// non-empty (used by incremental capture-ingestion hooks).
	OnlySourceIDs []string
	// IncludeAlreadyCast retains decisions whose deterministic CastEventID is
	// already stored in snap.Events.
	IncludeAlreadyCast bool
}

// NewsroomCastDecision is a deterministic downward surprise routing decision
// from a parent desk (front or beat) to a child beat (or offbeats) and optional
// story Texture sub-RLM, carrying the parent's active WorldModelLessons (R28).
type NewsroomCastDecision struct {
	CastEventID       string            `json:"cast_event_id"`
	ParentDeskID      string            `json:"parent_desk_id"`
	TargetChildDeskID string            `json:"target_child_desk_id"`
	TargetBeatDeskID  string            `json:"target_beat_desk_id,omitempty"`
	TargetStoryDeskID string            `json:"target_story_desk_id,omitempty"`
	NeedsNewStory     bool              `json:"needs_new_story,omitempty"`
	RoutingPath       []string          `json:"routing_path"`
	ParentForecastID  string            `json:"parent_forecast_id"`
	CollisionEventID  string            `json:"collision_event_id,omitempty"`
	SourceID          string            `json:"source_id"`
	Relation          CollisionRelation `json:"relation"`
	ParentProbability float64           `json:"parent_probability"`
	Uncertainty       float64           `json:"uncertainty"`
	Surprise          float64           `json:"surprise"`
	MatchedEntities   []string          `json:"matched_entities,omitempty"`
	ParentLessonIDs   []string          `json:"parent_lesson_ids,omitempty"`
	InheritedLessons  []ActiveLesson    `json:"inherited_lessons,omitempty"`
	AlreadyCast       bool              `json:"already_cast,omitempty"`
}

// newsroomIndex holds pre-computed linear maps over a Snapshot so routing,
// emergent-beat detection, and NewsroomTreeSnapshot all run in O(|Entities| +
// |Events| + |Backings| + |Sources|).
type newsroomIndex struct {
	snap                 *Snapshot
	backingsByEvent      map[string][]string
	sourcesByEntity      witnessLookup
	lazySources          bool // sourcesByEntity is built by lessonSources
	validatedScores      []Event
	scoresByForecast     map[string][]Event
	scoresBySubject      map[string][]Event
	lessonsByScope       map[string][]Event
	ownActiveLessonCount map[string]int
	retractedLessons     map[string]bool
	beatTopicEntities    map[string]map[string]struct{} // beatID -> entity set
	beatTopicTags        map[string]map[string]struct{} // beatID -> tag set
	beatsByParent        map[string][]string            // parentID -> sorted child beat IDs
	storiesByParent      map[string][]string            // parentID -> sorted child story IDs
	storyEntities        map[string]map[string]struct{} // storyID -> entity set
	ownedByAnyBeat       map[string]bool                // entity handle owned by >= 1 non-offbeats beat
	beatClusterKeys      map[string]bool                // cluster keys already promoted to a beat
	citesByFrom          map[string][]string            // author-verified corroborating cites for Law L9
	l9                   *lawL9Index                    // shared prebuilt Law L9 traversal index
	outletsCache         map[string]cachedOutletAudit   // memoized Law L9 underlying-outlet audit per event
	publisherCache       map[string]string              // memoized sanitizeExternalPublisher per raw publisher
	publisherOutlets     map[string][]string            // memoized single-outlet slice per sanitized publisher
	settlementsByAuthor  map[string][]string            // authorEntityID -> settled forecast event IDs
	lessonCheckCache     map[string]ForecastCheck       // memoized ForecastCheck per lesson ID
	subtreeTopics        map[string]beatTopicSet        // beatID -> union of own + descendant entities/tags
	beatLifecycleLatest  map[string]beatLifecycleRecord // beatID -> latest lifecycle event
	beatLifecycle        map[string]BeatLifecycleState  // beatID -> derived lifecycle state
	beatSubtreeStories   map[string]int                 // beatID -> stories in subtree
	beatSubtreeForecasts map[string]int                 // beatID -> forecasts authored in subtree
	beatSubtreePromotion map[string]bool                // beatID -> promotion event in subtree
	beatFoldedStories    map[string]int                 // beatID -> stories under dormant beats in subtree
	beatFoldedStoryIDs   map[string][]string            // nearest live ancestor (or front) -> stories folded into it
	// Reusable scratch for underlyingOutlets' iterative Law L9 walk. A
	// newsroomIndex is per-call state, never shared across goroutines.
	l9WalkVisited map[string]bool
	l9WalkOutlets map[string]struct{}
	l9WalkQueue   []string
	l9WalkSorted  []string
}

// cachedOutletAudit is the lean cached result of underlyingOutlets for one
// event: only the sanitized outlets and owner-private flag detection reads,
// without the VisitedEvents audit slice lawL9Index.underlyingOutlets builds.
type cachedOutletAudit struct {
	outlets             []string
	ownerPrivateTouched bool
}

func buildNewsroomIndex(snap *Snapshot) *newsroomIndex {
	l9 := newLawL9Index(snap)
	idx := &newsroomIndex{
		snap:                 snap,
		backingsByEvent:      l9.backingsByEvent,
		sourcesByEntity:      buildSourcesByEntity(snap),
		scoresByForecast:     make(map[string][]Event),
		scoresBySubject:      make(map[string][]Event),
		lessonsByScope:       make(map[string][]Event),
		ownActiveLessonCount: make(map[string]int),
		retractedLessons:     make(map[string]bool),
		beatTopicEntities:    make(map[string]map[string]struct{}),
		beatTopicTags:        make(map[string]map[string]struct{}),
		beatsByParent:        make(map[string][]string),
		storiesByParent:      make(map[string][]string),
		storyEntities:        make(map[string]map[string]struct{}),
		ownedByAnyBeat:       make(map[string]bool),
		beatClusterKeys:      make(map[string]bool),
		citesByFrom:          l9.citesByFrom,
		l9:                   l9,
		outletsCache:         make(map[string]cachedOutletAudit),
		settlementsByAuthor:  make(map[string][]string),
		lessonCheckCache:     make(map[string]ForecastCheck),
	}
	if snap == nil {
		return idx
	}

	// 1. Index entities (beats, sub-beats, stories, topic ownership).
	idx.indexEntities()

	// 2. Corroborating citations are indexed once in the shared Law L9 index.

	// 3. Index validated scores once.
	idx.validatedScores = latestValidatedScores(snap)
	for _, ev := range idx.validatedScores {
		sc := ev.Payload.Score
		idx.scoresByForecast[sc.ForecastEventID] = append(idx.scoresByForecast[sc.ForecastEventID], ev)
		idx.scoresBySubject[sc.SubjectEntityID] = append(idx.scoresBySubject[sc.SubjectEntityID], ev)
	}

	// 4. Single pass over events for lessons, retractions, and beat/story entity ownership.
	idx.indexLessonsAndOwnership()
	// 5. Index settlements by forecast author once for O(1) amortized trust lookup.
	for fcID := range snap.Settlements {
		ev, ok := snap.Events[fcID]
		if !ok || IsOwnerPrivateEvent(ev) || ev.Envelope.Stroke != StrokeForecast || IsCaptureCompressionEvent(ev) {
			continue
		}
		if ev.Payload == nil || ev.Payload.Claim == nil {
			continue
		}
		idx.settlementsByAuthor[ev.Envelope.AuthorEntityID] = append(idx.settlementsByAuthor[ev.Envelope.AuthorEntityID], fcID)
	}
	for author := range idx.settlementsByAuthor {
		sort.Strings(idx.settlementsByAuthor[author])
	}
	idx.buildBeatGraphIndex()
	return idx
}

// buildRoutingIndex builds what surprise routing reads: beats, stories,
// lessons and the beat graph. It leaves out the scores, settlements, Law L9
// maps and the whole-scope source index, which routing never reads.
func buildRoutingIndex(snap *Snapshot) *newsroomIndex {
	idx := &newsroomIndex{
		snap:                 snap,
		lazySources:          true,
		lessonsByScope:       make(map[string][]Event),
		ownActiveLessonCount: make(map[string]int),
		retractedLessons:     make(map[string]bool),
		beatTopicEntities:    make(map[string]map[string]struct{}),
		beatTopicTags:        make(map[string]map[string]struct{}),
		beatsByParent:        make(map[string][]string),
		storiesByParent:      make(map[string][]string),
		storyEntities:        make(map[string]map[string]struct{}),
		ownedByAnyBeat:       make(map[string]bool),
		beatClusterKeys:      make(map[string]bool),
		lessonCheckCache:     make(map[string]ForecastCheck),
	}
	idx.indexEntities()
	idx.indexLessonsAndOwnership()
	idx.buildBeatGraphIndex()
	return idx
}

// lessonSources is the source index a lesson check reads. A routing index
// builds it on first use, holding only the entities its lessons join.
func (idx *newsroomIndex) lessonSources() witnessLookup {
	if idx.lazySources {
		idx.lazySources = false
		joined := make(map[string]bool)
		for _, evs := range idx.lessonsByScope {
			for _, ev := range evs {
				for _, e := range ev.Envelope.JoinedEntities {
					joined[e] = true
				}
			}
		}
		idx.sourcesByEntity = buildSourcesByEntityFor(idx.snap, joined)
	}
	return idx.sourcesByEntity
}

// newsroomBeatParentKey is the beatsByParent key of one beat entity.
func newsroomBeatParentKey(id string, ent Entity) string {
	if parent := strings.TrimSpace(ent.ParentEntityID); parent != "" {
		return parent
	}
	return NewsroomBeatParentEntityID(id)
}

func (idx *newsroomIndex) indexEntities() {
	snap := idx.snap
	for id, ent := range snap.Entities {
		switch {
		case IsNewsroomBeat(id):
			parent := newsroomBeatParentKey(id, ent)
			idx.beatsByParent[parent] = append(idx.beatsByParent[parent], id)
			entSet := make(map[string]struct{})
			tagSet := make(map[string]struct{})
			if raw := ent.Metadata[NewsroomTopicsKey]; raw != "" {
				for _, part := range strings.Split(raw, ",") {
					if e := strings.TrimSpace(part); e != "" && !IsOwnerPrivateLabel(e) {
						entSet[e] = struct{}{}
						idx.ownedByAnyBeat[e] = true
					}
				}
			}
			if raw := ent.Metadata[NewsroomTopicTagsKey]; raw != "" {
				for _, part := range strings.Split(raw, ",") {
					if t := strings.ToLower(strings.TrimSpace(part)); t != "" && !IsOwnerPrivateLabel(t) {
						tagSet[t] = struct{}{}
					}
				}
			}
			if slug := NewsroomBeatSlug(id); slug != "" {
				tagSet[slug] = struct{}{}
				if slash := strings.LastIndex(slug, "/"); slash >= 0 && slash+1 < len(slug) {
					tagSet[slug[slash+1:]] = struct{}{}
				}
				idx.beatClusterKeys[slug] = true
			}
			if ck := strings.TrimSpace(ent.Metadata[NewsroomClusterKeyMeta]); ck != "" {
				idx.beatClusterKeys[strings.ToLower(ck)] = true
			}
			idx.beatTopicEntities[id] = entSet
			idx.beatTopicTags[id] = tagSet

		case IsNewsroomStory(id):
			parent := strings.TrimSpace(ent.ParentEntityID)
			idx.storiesByParent[parent] = append(idx.storiesByParent[parent], id)
			if idx.storyEntities[id] == nil {
				idx.storyEntities[id] = make(map[string]struct{})
			}
			if raw := ent.Metadata[NewsroomTopicsKey]; raw != "" {
				for _, part := range strings.Split(raw, ",") {
					if e := strings.TrimSpace(part); e != "" && !IsOwnerPrivateLabel(e) {
						idx.storyEntities[id][e] = struct{}{}
					}
				}
			}
		}
	}
	for p := range idx.beatsByParent {
		sort.Strings(idx.beatsByParent[p])
	}
	for p := range idx.storiesByParent {
		sort.Strings(idx.storiesByParent[p])
	}
}

func (idx *newsroomIndex) indexLessonsAndOwnership() {
	snap := idx.snap
	for _, ev := range snap.Events {
		if IsOwnerPrivateEvent(ev) {
			continue
		}
		author := ev.Envelope.AuthorEntityID
		if IsNewsroomBeat(author) && ev.Envelope.Stroke == StrokeForecast {
			if idx.beatTopicEntities[author] == nil {
				idx.beatTopicEntities[author] = make(map[string]struct{})
			}
			for _, e := range ev.Envelope.JoinedEntities {
				if isNewsroomTopicEntity(e) {
					idx.beatTopicEntities[author][e] = struct{}{}
					idx.ownedByAnyBeat[e] = true
				}
			}
		}
		if IsNewsroomStory(author) {
			if idx.storyEntities[author] == nil {
				idx.storyEntities[author] = make(map[string]struct{})
			}
			for _, e := range ev.Envelope.JoinedEntities {
				if isNewsroomTopicEntity(e) {
					idx.storyEntities[author][e] = struct{}{}
				}
			}
		}
		if ev.Envelope.Stroke == StrokeLesson && ev.Payload != nil && ev.Payload.Lesson != nil {
			if r := strings.TrimSpace(ev.Payload.Lesson.RetractsLessonID); r != "" {
				if target, ok := snap.Events[r]; ok && target.Envelope.Stroke == StrokeLesson && target.Payload != nil && target.Payload.Lesson != nil {
					targetScope := strings.TrimSpace(target.Payload.Lesson.ScopeDeskID)
					if targetScope == "" {
						targetScope = target.Envelope.AuthorEntityID
					}
					if isSelfOrAncestor(snap, ev.Envelope.AuthorEntityID, targetScope) {
						idx.retractedLessons[r] = true
					}
				}
			}
			scopeDesk := strings.TrimSpace(ev.Payload.Lesson.ScopeDeskID)
			if scopeDesk == "" {
				scopeDesk = ev.Envelope.AuthorEntityID
			}
			if isSelfOrAncestor(snap, ev.Envelope.AuthorEntityID, scopeDesk) {
				idx.lessonsByScope[scopeDesk] = append(idx.lessonsByScope[scopeDesk], ev)
			}
		}
	}
	for scope := range idx.lessonsByScope {
		evs := idx.lessonsByScope[scope]
		sort.Slice(evs, func(i, j int) bool {
			return evs[i].Envelope.ID < evs[j].Envelope.ID
		})
		activeCount := 0
		for _, ev := range evs {
			if !idx.retractedLessons[ev.Envelope.ID] && ev.Payload != nil && ev.Payload.Lesson != nil {
				activeCount++
			}
		}
		if activeCount > 0 {
			idx.ownActiveLessonCount[scope] = activeCount
		}
	}
}

func (idx *newsroomIndex) activeLessonsForDesk(deskID string) []ActiveLesson {
	if idx == nil || idx.snap == nil || strings.TrimSpace(deskID) == "" {
		return nil
	}
	deskID = strings.TrimSpace(deskID)
	// Walk desk lineage (self -> parent -> grandparent ...), cycle-guarded.
	lineage := []string{deskID}
	seen := map[string]bool{deskID: true}
	cur := deskID
	for {
		ent, ok := idx.snap.Entities[cur]
		if !ok || strings.TrimSpace(ent.ParentEntityID) == "" {
			break
		}
		parent := strings.TrimSpace(ent.ParentEntityID)
		if seen[parent] {
			break
		}
		seen[parent] = true
		lineage = append(lineage, parent)
		cur = parent
	}
	var out []ActiveLesson
	for _, scopeDesk := range lineage {
		for _, ev := range idx.lessonsByScope[scopeDesk] {
			if idx.retractedLessons[ev.Envelope.ID] {
				continue
			}
			chk, cached := idx.lessonCheckCache[ev.Envelope.ID]
			if !cached {
				chk = checkForecastIndexed(idx.snap, ev, idx.lessonSources())
				idx.lessonCheckCache[ev.Envelope.ID] = chk
			}
			out = append(out, ActiveLesson{
				Event:     ev,
				Inherited: scopeDesk != deskID,
				FromDesk:  scopeDesk,
				Check:     chk,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Event.Envelope.ID < out[j].Event.Envelope.ID
	})
	return out
}

func (idx *newsroomIndex) ownAndInheritedLessons(deskID string) ([]NewsroomLessonSummary, int) {
	if idx == nil || idx.snap == nil || strings.TrimSpace(deskID) == "" {
		return nil, 0
	}
	deskID = strings.TrimSpace(deskID)
	var own []NewsroomLessonSummary
	for _, ev := range idx.lessonsByScope[deskID] {
		if idx.retractedLessons[ev.Envelope.ID] || ev.Payload == nil || ev.Payload.Lesson == nil {
			continue
		}
		les := ev.Payload.Lesson
		own = append(own, NewsroomLessonSummary{
			ID:               ev.Envelope.ID,
			FromDesk:         deskID,
			Text:             clipCaptureText(les.Text, maxNewsroomLessonTextBytes),
			Rule:             clipCaptureText(les.Rule, maxNewsroomLessonRuleBytes),
			ProvenanceLabels: append([]string(nil), les.ProvenanceLabels...),
			CreatedAt:        ev.Envelope.CreatedAt,
		})
	}
	// Walk ancestors strictly above deskID (cycle-guarded) and sum active lesson
	// counts in O(depth) time so tree size and CPU stay O(nodes + own_lessons).
	inheritedCount := 0
	seen := map[string]bool{deskID: true}
	cur := deskID
	for {
		ent, ok := idx.snap.Entities[cur]
		if !ok || strings.TrimSpace(ent.ParentEntityID) == "" {
			break
		}
		parent := strings.TrimSpace(ent.ParentEntityID)
		if seen[parent] {
			break
		}
		seen[parent] = true
		inheritedCount += idx.ownActiveLessonCount[parent]
		cur = parent
	}
	return own, inheritedCount
}

// sanitizedPublisher memoizes sanitizeExternalPublisher per raw publisher
// string for one index call: a scope has few publishers repeated across many
// sources, and sanitizeExternalPublisher parses URLs and public suffixes.
func (idx *newsroomIndex) sanitizedPublisher(raw string) string {
	if idx == nil {
		return sanitizeExternalPublisher(raw)
	}
	if idx.publisherCache == nil {
		idx.publisherCache = make(map[string]string)
	}
	if pub, ok := idx.publisherCache[raw]; ok {
		return pub
	}
	pub := sanitizeExternalPublisher(raw)
	idx.publisherCache[raw] = pub
	return pub
}

// isOwnerPrivateSourceForIndex matches IsOwnerPrivateSource without
// strings.Split allocating a []string per source: a source is private when
// Metadata["owner_private"] is "true" (case-insensitive after trim) or any
// comma-separated provenance_labels entry carries the owner_private: prefix.
func isOwnerPrivateSourceForIndex(src Source) bool {
	if strings.EqualFold(strings.TrimSpace(src.Metadata["owner_private"]), "true") {
		return true
	}
	labels := src.Metadata["provenance_labels"]
	for labels != "" {
		part := labels
		if i := strings.IndexByte(labels, ','); i >= 0 {
			part = labels[:i]
			labels = labels[i+1:]
		} else {
			labels = ""
		}
		if IsOwnerPrivateLabel(part) {
			return true
		}
	}
	return false
}

func (idx *newsroomIndex) singletonOutlets(pub string) []string {
	if idx == nil {
		return []string{pub}
	}
	if idx.publisherOutlets == nil {
		idx.publisherOutlets = make(map[string][]string)
	}
	if v, ok := idx.publisherOutlets[pub]; ok {
		return v
	}
	v := []string{pub}
	idx.publisherOutlets[pub] = v
	return v
}

func (idx *newsroomIndex) underlyingOutlets(eventID string) OutletCorroboration {
	if idx == nil {
		return OutletCorroboration{EventID: eventID}
	}
	if cached, ok := idx.outletsCache[eventID]; ok {
		return OutletCorroboration{
			EventID:             eventID,
			Outlets:             cached.outlets,
			OwnerPrivateTouched: cached.ownerPrivateTouched,
		}
	}
	if idx.snap == nil {
		return OutletCorroboration{EventID: eventID}
	}
	res := OutletCorroboration{EventID: eventID}
	if eventID == "" {
		return res
	}
	rootEv, ok := idx.snap.Events[eventID]
	if !ok {
		return res
	}
	if IsOwnerPrivateEvent(rootEv) {
		res.OwnerPrivateTouched = true
		return res
	}
	// Fast path for the common leaf event: no corroborating citations and one
	// direct backing source (or none). Its outlets are shared by publisher
	// and not cached per event.
	if len(idx.citesByFrom[eventID]) == 0 {
		rawSrcs := idx.backingsByEvent[eventID]
		if len(rawSrcs) == 0 {
			return res
		}
		if len(rawSrcs) == 1 {
			srcID := rawSrcs[0]
			src, ok := idx.snap.Sources[srcID]
			if !ok {
				return res
			}
			if isOwnerPrivateSourceForIndex(src) {
				res.OwnerPrivateTouched = true
				return res
			}
			if strings.TrimSpace(src.SourceDeskID) != "" {
				return res
			}
			if pub := idx.sanitizedPublisher(src.OriginPublisher); pub != "" {
				res.Outlets = idx.singletonOutlets(pub)
			}
			return res
		}
	}
	cacheResult := len(idx.citesByFrom[eventID]) > 0 || len(idx.backingsByEvent[eventID]) > 1
	if idx.l9WalkVisited == nil {
		idx.l9WalkVisited = make(map[string]bool)
	} else {
		clear(idx.l9WalkVisited)
	}
	if idx.l9WalkOutlets == nil {
		idx.l9WalkOutlets = make(map[string]struct{})
	} else {
		clear(idx.l9WalkOutlets)
	}
	visited := idx.l9WalkVisited
	outlets := idx.l9WalkOutlets
	queue := idx.l9WalkQueue[:0]
	queue = append(queue, eventID)
	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		if visited[cur] {
			continue
		}
		visited[cur] = true
		for _, srcID := range idx.backingsByEvent[cur] {
			src, ok := idx.snap.Sources[srcID]
			if !ok {
				continue
			}
			if isOwnerPrivateSourceForIndex(src) {
				res.OwnerPrivateTouched = true
				continue
			}
			if strings.TrimSpace(src.SourceDeskID) != "" {
				continue
			}
			if pub := idx.sanitizedPublisher(src.OriginPublisher); pub != "" {
				outlets[pub] = struct{}{}
			}
		}
		for _, nxt := range idx.citesByFrom[cur] {
			if visited[nxt] {
				continue
			}
			nxtEv, exists := idx.snap.Events[nxt]
			if !exists {
				continue
			}
			if IsOwnerPrivateEvent(nxtEv) {
				res.OwnerPrivateTouched = true
				continue
			}
			queue = append(queue, nxt)
		}
	}
	idx.l9WalkQueue = queue[:0]
	sorted := idx.l9WalkSorted[:0]
	for pub := range outlets {
		sorted = append(sorted, pub)
	}
	sort.Strings(sorted)
	if len(sorted) > 0 {
		res.Outlets = append([]string(nil), sorted...)
	}
	idx.l9WalkSorted = sorted[:0]
	if cacheResult && idx.outletsCache != nil {
		idx.outletsCache[eventID] = cachedOutletAudit{
			outlets:             res.Outlets,
			ownerPrivateTouched: res.OwnerPrivateTouched,
		}
	}
	return res
}

func (idx *newsroomIndex) matchChildBeat(parentID string, entities, tags []string) string {
	children := idx.beatsByParent[parentID]
	if len(children) == 0 {
		return ""
	}
	bestID := ""
	bestEntMatches := 0
	bestTagMatches := 0
	for _, beatID := range children {
		entMatches := 0
		entSet := idx.beatTopicEntities[beatID]
		for _, e := range entities {
			if _, ok := entSet[e]; ok {
				entMatches++
			}
		}
		tagMatches := 0
		tagSet := idx.beatTopicTags[beatID]
		for _, t := range tags {
			if _, ok := tagSet[strings.ToLower(t)]; ok {
				tagMatches++
			}
		}
		if entMatches == 0 && tagMatches == 0 {
			continue
		}
		if bestID == "" ||
			entMatches > bestEntMatches ||
			(entMatches == bestEntMatches && tagMatches > bestTagMatches) ||
			(entMatches == bestEntMatches && tagMatches == bestTagMatches && beatID < bestID) {
			bestID = beatID
			bestEntMatches = entMatches
			bestTagMatches = tagMatches
		}
	}
	return bestID
}

func (idx *newsroomIndex) matchStoryUnder(parentID string, entities []string) string {
	stories := idx.storiesByParent[parentID]
	if len(stories) == 0 {
		return ""
	}
	bestID := ""
	bestMatches := 0
	for _, storyID := range stories {
		matches := 0
		entSet := idx.storyEntities[storyID]
		for _, e := range entities {
			if _, ok := entSet[e]; ok {
				matches++
			}
		}
		if matches == 0 {
			continue
		}
		if bestID == "" || matches > bestMatches || (matches == bestMatches && storyID < bestID) {
			bestID = storyID
			bestMatches = matches
		}
	}
	return bestID
}

func (idx *newsroomIndex) beatOwnsAny(beatID string, entities, tags []string) bool {
	entSet := idx.beatTopicEntities[beatID]
	for _, e := range entities {
		if _, ok := entSet[e]; ok {
			return true
		}
	}
	tagSet := idx.beatTopicTags[beatID]
	for _, t := range tags {
		if _, ok := tagSet[strings.ToLower(t)]; ok {
			return true
		}
	}
	return false
}

func isNewsroomGroundForecast(ev Event) bool {
	if ev.Payload != nil && ev.Payload.Claim != nil && ev.Payload.Claim.TargetKind == NewsroomGroundTargetKind {
		return true
	}
	for _, tag := range ev.Envelope.TopicTags {
		if tag == NewsroomGroundTag {
			return true
		}
	}
	return false
}

func isActiveParentGroundForecast(snap *Snapshot, id string, ev Event) bool {
	if ev.Envelope.Stroke != StrokeForecast || IsOwnerPrivateEvent(ev) || IsCaptureCompressionEvent(ev) {
		return false
	}
	if !IsNewsroomParentDesk(ev.Envelope.AuthorEntityID) {
		return false
	}
	if !isNewsroomGroundForecast(ev) {
		return false
	}
	if _, settled := snap.Settlements[id]; settled {
		return false
	}
	if supersederOf(snap, id) != "" {
		return false
	}
	return true
}

func hasActiveParentGroundForecast(snap *Snapshot) bool {
	if snap == nil {
		return false
	}
	if d := snap.derivedFor(); d != nil {
		return len(d.getGround(snap).active) > 0
	}
	for id, ev := range snap.Events {
		if isActiveParentGroundForecast(snap, id, ev) {
			return true
		}
	}
	return false
}

// hasActiveParentGroundForecastFast avoids building a cold ground index while
// holding SnapshotCache.mu: it reuses ground when already built, otherwise
// falls back to an early-exit scan.
func hasActiveParentGroundForecastFast(snap *Snapshot) bool {
	if snap == nil {
		return false
	}
	if d := snap.derivedFor(); d != nil {
		if g, ok := d.tryGround(); ok {
			return len(g.active) > 0
		}
	}
	for id, ev := range snap.Events {
		if isActiveParentGroundForecast(snap, id, ev) {
			return true
		}
	}
	return false
}

// HasActiveParentGroundForecast reports whether any surprise can be routed.
// On a cached scope it reads memory only, without cloning the snapshot.
func (s *Store) HasActiveParentGroundForecast(ctx context.Context) (bool, error) {
	if err := s.checkReady(); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var active bool
	if s.cache.view(s.scope, func(snap *Snapshot) { active = hasActiveParentGroundForecastFast(snap) }) {
		return active, nil
	}
	snap, release, err := s.AcquireSharedSnapshot(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	return hasActiveParentGroundForecast(snap), nil
}

// EvaluateSurpriseRouting evaluates active parent ground forecasts (from front
// or beats) against arriving non-private post-call captures and collisions in
// strictly linear O(|Entities| + |Events| + |Backings| + |Sources|) time.
// Returns deterministic downward routing decisions carrying parent
// WorldModelLessons (R28).
func EvaluateSurpriseRouting(snap *Snapshot, opts SurpriseCastOptions) []NewsroomCastDecision {
	if snap == nil || !hasActiveParentGroundForecast(snap) {
		return nil
	}
	return evaluateSurpriseRouting(snap, opts)
}

func evaluateSurpriseRouting(snap *Snapshot, opts SurpriseCastOptions) []NewsroomCastDecision {
	threshold := opts.Threshold
	if threshold <= 0 || math.IsNaN(threshold) || math.IsInf(threshold, 0) {
		threshold = DefaultSurpriseThreshold
	}
	var filterSources map[string]bool
	if len(opts.OnlySourceIDs) > 0 {
		filterSources = make(map[string]bool, len(opts.OnlySourceIDs))
		for _, id := range opts.OnlySourceIDs {
			if id = strings.TrimSpace(id); id != "" {
				filterSources[id] = true
			}
		}
	}

	// 1. Collect active (unsettled, unsuperseded, non-private) parent ground forecasts
	//    and their entity index (reused from snapshotDerived when cached).
	var ground groundForecastIndex
	if d := snap.derivedFor(); d != nil {
		ground = d.getGround(snap)
	} else {
		ground = computeGroundForecasts(snap)
	}
	activeForecasts := ground.active
	forecastsByEntity := ground.byEntity
	if len(activeForecasts) == 0 {
		return nil
	}

	type candidate struct {
		forecastID  string
		sourceID    string
		collisionID string
		relation    CollisionRelation
		uncertainty float64
	}
	type surprisePairKey struct {
		forecastID string
		sourceID   string
	}
	pairBest := make(map[surprisePairKey]candidate)

	// 2. Scan recorded non-private collision events targeting active parent forecasts.
	considerCollision := func(col groundCollision) {
		fc, ok := activeForecasts[col.targetEventID]
		if !ok {
			return
		}
		if filterSources != nil && !filterSources[col.captureSourceID] {
			return
		}
		src, ok := snap.Sources[col.captureSourceID]
		if !ok || IsOwnerPrivateSource(src) {
			return
		}
		// Strict Law L4: only post-call captures produce surprises against fc.
		if !src.ArrivedAt.After(fc.Envelope.CreatedAt) {
			return
		}
		k := surprisePairKey{forecastID: col.targetEventID, sourceID: col.captureSourceID}
		cand := candidate{
			forecastID:  col.targetEventID,
			sourceID:    col.captureSourceID,
			collisionID: col.collisionID,
			relation:    col.relation,
			uncertainty: col.uncertainty,
		}
		if prev, exists := pairBest[k]; !exists ||
			(cand.relation == CollisionContradicts && prev.relation != CollisionContradicts) ||
			(cand.relation == prev.relation && cand.collisionID < prev.collisionID) {
			pairBest[k] = cand
		}
	}
	if d := snap.derivedFor(); d != nil {
		d.collisions.forEach(snap, ground, filterSources, considerCollision)
	} else {
		for _, ev := range snap.Events {
			if col, ok := toGroundCollision(ev); ok {
				considerCollision(col)
			}
		}
	}

	// 3. Also evaluate post-call non-private sources mentioning a parent
	//    forecast's entities when no explicit collision event was recorded yet.
	//    A scoped cast reads only the sources it names.
	seenFc := make(map[string]bool)
	consider := func(srcID string, src Source) {
		if IsOwnerPrivateSource(src) || len(src.Mentions) == 0 {
			return
		}
		clear(seenFc)
		for _, ent := range src.Mentions {
			for _, fcID := range forecastsByEntity[ent] {
				if seenFc[fcID] {
					continue
				}
				seenFc[fcID] = true
				fc := activeForecasts[fcID]
				if !src.ArrivedAt.After(fc.Envelope.CreatedAt) {
					continue
				}
				k := surprisePairKey{forecastID: fcID, sourceID: srcID}
				if _, exists := pairBest[k]; exists {
					continue
				}
				pairBest[k] = candidate{
					forecastID:  fcID,
					sourceID:    srcID,
					relation:    CollisionAdds,
					uncertainty: 0.25,
				}
			}
		}
	}
	if filterSources != nil {
		for srcID := range filterSources {
			if src, ok := snap.Sources[srcID]; ok {
				consider(srcID, src)
			}
		}
	} else {
		for srcID, src := range snap.Sources {
			consider(srcID, src)
		}
	}

	if len(pairBest) == 0 {
		return nil
	}

	// The routing index is built only once some candidate is surprising.
	var idx *newsroomIndex
	// Cache active parent lessons per parent desk ID (at most a few desks).
	parentLessonCache := make(map[string][]ActiveLesson)
	getParentLessons := func(parentID string) ([]ActiveLesson, []string) {
		lessons, ok := parentLessonCache[parentID]
		if !ok {
			lessons = idx.activeLessonsForDesk(parentID)
			parentLessonCache[parentID] = lessons
		}
		if len(lessons) == 0 {
			return nil, nil
		}
		ids := make([]string, len(lessons))
		for i, l := range lessons {
			ids[i] = l.Event.Envelope.ID
		}
		return lessons, ids
	}

	var decisions []NewsroomCastDecision
	for _, cand := range pairBest {
		fc := activeForecasts[cand.forecastID]
		src := snap.Sources[cand.sourceID]
		parentProb := 0.5
		if fc.Payload != nil && fc.Payload.Claim != nil {
			parentProb = fc.Payload.Claim.Probability
		}
		surprise := ComputeSurpriseMagnitude(parentProb, cand.relation, cand.uncertainty)
		if surprise < threshold {
			continue
		}
		if idx == nil {
			idx = buildRoutingIndex(snap)
		}

		matchedEnts := intersection(fc.Envelope.JoinedEntities, src.Mentions)
		routeEnts := normalizeIDs(append(append([]string{}, matchedEnts...), src.Mentions...))
		routeTags := normalizeIDs(fc.Envelope.TopicTags)
		parentID := fc.Envelope.AuthorEntityID

		var targetChildID, targetBeatID, targetStoryID string
		var needsNewStory bool
		var path []string

		if IsNewsroomFront(parentID) {
			path = append(path, NewsroomFrontEntityID)
			resolvedBeatID, _ := ResolveBeat(idx, routeEnts, routeTags)
			if resolvedBeatID == "" || resolvedBeatID == NewsroomOffbeatsEntityID {
				targetChildID = NewsroomOffbeatsEntityID
				targetBeatID = NewsroomOffbeatsEntityID
				path = append(path, NewsroomOffbeatsEntityID)
				targetStoryID = idx.matchStoryUnder(NewsroomOffbeatsEntityID, routeEnts)
				if targetStoryID != "" {
					path = append(path, targetStoryID)
				} else {
					needsNewStory = true
				}
			} else {
				chain := idx.beatChainBelow(NewsroomFrontEntityID, resolvedBeatID)
				if len(chain) == 0 {
					chain = []string{resolvedBeatID}
				}
				targetChildID = chain[0]
				targetBeatID = resolvedBeatID
				path = append(path, chain...)
				targetStoryID = idx.matchStoryUnder(resolvedBeatID, routeEnts)
				if targetStoryID == "" {
					for i := len(chain) - 2; i >= 0; i-- {
						if st := idx.matchStoryUnder(chain[i], routeEnts); st != "" {
							targetStoryID = st
							break
						}
					}
				}
				if targetStoryID != "" {
					path = append(path, targetStoryID)
				} else {
					needsNewStory = true
				}
			}
		} else {
			// Parent is a beat desk: cast down to child sub-beat -> story, or offbeats if out-of-scope.
			path = append(path, parentID)
			sub := idx.matchChildBeat(parentID, routeEnts, routeTags)
			if resolvedBeatID, _ := ResolveBeat(idx, routeEnts, routeTags); resolvedBeatID != "" &&
				resolvedBeatID != NewsroomOffbeatsEntityID && resolvedBeatID != parentID &&
				isSelfOrAncestor(idx.snap, parentID, resolvedBeatID) {
				sub = resolvedBeatID
			}
			if sub != "" {
				chain := idx.beatChainBelow(parentID, sub)
				if len(chain) == 0 {
					chain = []string{sub}
				}
				targetChildID = sub
				targetBeatID = sub
				path = append(path, chain...)
				targetStoryID = idx.matchStoryUnder(sub, routeEnts)
				if targetStoryID == "" {
					for i := len(chain) - 2; i >= 0; i-- {
						if st := idx.matchStoryUnder(chain[i], routeEnts); st != "" {
							targetStoryID = st
							break
						}
					}
				}
				if targetStoryID != "" {
					path = append(path, targetStoryID)
				} else {
					needsNewStory = true
				}
			} else if storyID := idx.matchStoryUnder(parentID, routeEnts); storyID != "" {
				targetChildID = storyID
				targetBeatID = parentID
				targetStoryID = storyID
				path = append(path, storyID)
			} else if idx.beatOwnsAny(parentID, routeEnts, routeTags) {
				targetChildID = parentID
				targetBeatID = parentID
				needsNewStory = true
			} else {
				targetChildID = NewsroomOffbeatsEntityID
				targetBeatID = NewsroomOffbeatsEntityID
				path = append(path, NewsroomOffbeatsEntityID)
				needsNewStory = true
			}
		}

		castID := NewsroomSurpriseCastEventID(parentID, targetChildID, src.ID, fc.Envelope.ID)
		_, alreadyCast := snap.Events[castID]
		if alreadyCast && !opts.IncludeAlreadyCast {
			continue
		}
		lessons, lessonIDs := getParentLessons(parentID)
		decisions = append(decisions, NewsroomCastDecision{
			CastEventID:       castID,
			ParentDeskID:      parentID,
			TargetChildDeskID: targetChildID,
			TargetBeatDeskID:  targetBeatID,
			TargetStoryDeskID: targetStoryID,
			NeedsNewStory:     needsNewStory,
			RoutingPath:       path,
			ParentForecastID:  fc.Envelope.ID,
			CollisionEventID:  cand.collisionID,
			SourceID:          src.ID,
			Relation:          cand.relation,
			ParentProbability: parentProb,
			Uncertainty:       cand.uncertainty,
			Surprise:          surprise,
			MatchedEntities:   matchedEnts,
			ParentLessonIDs:   lessonIDs,
			InheritedLessons:  lessons,
			AlreadyCast:       alreadyCast,
		})
	}

	sort.Slice(decisions, func(i, j int) bool {
		if decisions[i].Surprise != decisions[j].Surprise {
			return decisions[i].Surprise > decisions[j].Surprise
		}
		return decisions[i].CastEventID < decisions[j].CastEventID
	})
	return decisions
}

func buildSurpriseCastEvent(d NewsroomCastDecision, at time.Time) (Event, Citation, error) {
	d.ParentDeskID = canonicalNewsroomDeskID(d.ParentDeskID)
	d.TargetChildDeskID = canonicalNewsroomDeskID(d.TargetChildDeskID)
	if !IsNewsroomParentDesk(d.ParentDeskID) {
		return Event{}, Citation{}, fmt.Errorf("%w: invalid surprise cast parent %q", ErrInvalidInput, d.ParentDeskID)
	}
	if strings.TrimSpace(d.TargetChildDeskID) == "" || strings.TrimSpace(d.SourceID) == "" || strings.TrimSpace(d.ParentForecastID) == "" {
		return Event{}, Citation{}, fmt.Errorf("%w: target_child_desk_id, source_id, and parent_forecast_id are required", ErrInvalidInput)
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	castID := strings.TrimSpace(d.CastEventID)
	if castID == "" {
		castID = NewsroomSurpriseCastEventID(d.ParentDeskID, d.TargetChildDeskID, d.SourceID, d.ParentForecastID)
	}
	joined := make([]string, 0, len(d.MatchedEntities)+3)
	joined = append(joined, d.ParentDeskID, d.TargetChildDeskID)
	if d.TargetStoryDeskID != "" {
		joined = append(joined, d.TargetStoryDeskID)
	}
	for _, e := range d.MatchedEntities {
		if !IsOwnerPrivateLabel(e) {
			joined = append(joined, e)
		}
	}
	joined = normalizeIDs(joined)

	tags := []string{
		NewsroomSurpriseCastTag,
		"newsroom:parent:" + d.ParentDeskID,
		"newsroom:child:" + d.TargetChildDeskID,
		"newsroom:source:" + d.SourceID,
		"newsroom:forecast:" + d.ParentForecastID,
		"newsroom:relation:" + string(d.Relation),
	}
	if d.TargetStoryDeskID != "" {
		tags = append(tags, "newsroom:story:"+d.TargetStoryDeskID)
	}
	tags = normalizeIDs(tags)

	summary := fmt.Sprintf("surprise=%.3f relation=%s parent_p=%.3f route=%s",
		d.Surprise, d.Relation, d.ParentProbability, strings.Join(d.RoutingPath, "->"))
	ev := Event{
		Envelope: EventEnvelope{
			ID:               castID,
			AuthorEntityID:   d.ParentDeskID,
			Stroke:           StrokeOutcome,
			Tense:            TenseNowcast,
			BackingKind:      BackingClaim,
			InterventionMode: InterventionBaseline,
			CreatedAt:        at,
			JoinedEntities:   joined,
			ParentLessonIDs:  normalizeIDs(d.ParentLessonIDs),
			TopicTags:        tags,
		},
		Payload: &EventPayload{
			Claim: &ClaimSpec{
				Probability: clampUnit(d.Surprise),
				TargetKind:  NewsroomSurpriseCastTargetKind,
				Summary:     clipCaptureText(summary, maxNewsroomSummaryLen),
			},
		},
	}
	cite := Citation{
		FromEventID:    castID,
		ToEventID:      d.ParentForecastID,
		Kind:           CitePrediction,
		CreatedAt:      at,
		AuthorEntityID: d.ParentDeskID,
	}
	return ev, cite, nil
}

// CastSurpriseDown idempotently persists a downward surprise routing event
// citing the parent ground forecast (CitePrediction — non-corroborating under
// Law L9) and carrying active parent lesson IDs (R28), while re-verifying
// Law L4 (source arrived strictly after parent forecast) and non-private source
// isolation.
func CastSurpriseDown(ctx context.Context, wm *Store, decision NewsroomCastDecision, at time.Time) (Event, error) {
	if wm == nil {
		return Event{}, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	if err := wm.checkReady(); err != nil {
		return Event{}, err
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	decision.ParentDeskID = canonicalNewsroomDeskID(decision.ParentDeskID)
	decision.TargetChildDeskID = canonicalNewsroomDeskID(decision.TargetChildDeskID)
	ev, cite, err := buildSurpriseCastEvent(decision, at)
	if err != nil {
		return Event{}, err
	}
	snap, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return Event{}, err
	}
	defer release()
	srcID := strings.TrimSpace(decision.SourceID)
	src, ok := snap.Sources[srcID]
	if !ok {
		return Event{}, fmt.Errorf("%w: surprise source %s", ErrNotFound, srcID)
	}
	if IsOwnerPrivateSource(src) {
		return Event{}, fmt.Errorf("%w: owner-private source %s cannot cast newsroom surprise", ErrInvalidInput, srcID)
	}
	fcID := strings.TrimSpace(decision.ParentForecastID)
	fc, ok := snap.Events[fcID]
	if !ok {
		return Event{}, fmt.Errorf("%w: parent forecast %s", ErrNotFound, fcID)
	}
	if IsOwnerPrivateEvent(fc) {
		return Event{}, fmt.Errorf("%w: owner-private forecast %s cannot cast newsroom surprise", ErrInvalidInput, fcID)
	}
	if !src.ArrivedAt.After(fc.Envelope.CreatedAt) {
		return Event{}, fmt.Errorf("%w: source %s arrived at %s is not strictly after parent forecast %s created_at %s (Law L4)",
			ErrInvalidInput, src.ID, src.ArrivedAt.UTC().Format(time.RFC3339Nano), fc.Envelope.ID, fc.Envelope.CreatedAt.UTC().Format(time.RFC3339Nano))
	}
	release()
	if err := wm.Call(ctx, ev); err != nil && !errors.Is(err, ErrAlreadyExists) {
		return Event{}, err
	}
	if err := wm.Cite(ctx, cite); err != nil && !errors.Is(err, ErrAlreadyExists) {
		return Event{}, err
	}
	return ev, nil
}

// CastSurprisesForSources evaluates downward surprise routing for sourceIDs
// against snap and commits all newly triggered casts idempotently in a single
// atomic batch (falling back to per-cast idempotent writes on conflict).
func CastSurprisesForSources(ctx context.Context, wm *Store, snap *Snapshot, sourceIDs []string, opts SurpriseCastOptions, at time.Time) ([]NewsroomCastDecision, error) {
	if wm == nil {
		return nil, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	if err := wm.checkReady(); err != nil {
		return nil, err
	}
	release := noRelease
	if snap == nil {
		var err error
		snap, release, err = wm.AcquireSharedSnapshot(ctx)
		if err != nil {
			return nil, err
		}
	}
	defer release()
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	opts.OnlySourceIDs = sourceIDs
	opts.IncludeAlreadyCast = false
	decisions := EvaluateSurpriseRouting(snap, opts)
	release()
	if len(decisions) == 0 {
		return nil, nil
	}

	batch := newCaptureCommitBatch()
	for _, d := range decisions {
		ev, cite, err := buildSurpriseCastEvent(d, at)
		if err != nil {
			return nil, err
		}
		if _, err := batch.addEventWithCitation(wm, ev, cite); err != nil {
			return nil, err
		}
	}
	if err := batch.commit(ctx, wm); err != nil {
		if !errors.Is(err, ErrConflict) {
			return nil, err
		}
		for _, d := range decisions {
			if _, castErr := CastSurpriseDown(ctx, wm, d, at); castErr != nil {
				return nil, castErr
			}
		}
	}
	return decisions, nil
}

// EmergentBeatProposal represents a recurring unowned entity/topic cluster
// incubated in offbeats and grounded in >= minDistinctOutlets independent
// external outlets under Law L9.
type EmergentBeatProposal struct {
	ClusterKey       string   `json:"cluster_key"`
	ProposedSlug     string   `json:"proposed_slug"`
	ProposedEntityID string   `json:"proposed_entity_id"`
	ParentDeskID     string   `json:"parent_desk_id"`
	Label            string   `json:"label"`
	TopicEntities    []string `json:"topic_entities"`
	EventIDs         []string `json:"event_ids"`
	SourceIDs        []string `json:"source_ids"`
	DistinctOutlets  []string `json:"distinct_outlets"`
	EventCount       int      `json:"event_count"`
	OutletCount      int      `json:"outlet_count"`
}

func isNewsroomTopicEntity(entID string) bool {
	entID = strings.TrimSpace(entID)
	if entID == "" || IsOwnerPrivateLabel(entID) {
		return false
	}
	for _, prefix := range []string{
		"desk:", "capture:", "system:", "corpus:", "egress_check:", "read:", "record:", "newsroom:",
	} {
		if strings.HasPrefix(entID, prefix) {
			return false
		}
	}
	return true
}

func topicEntityToSlug(entID string) string {
	s := strings.TrimSpace(entID)
	if idx := strings.Index(s, ":"); idx >= 0 && idx+1 < len(s) {
		s = s[idx+1:]
	}
	return sanitizeSlugSegment(s)
}

// DetectEmergentBeats is a pure deterministic function over offbeats
// collisions, surprise casts, and unowned outcome events that identifies
// recurring entity/topic clusters grounded in >= minDistinctOutlets independent
// external publishers under Law L9 (strictly excluding owner-private captures,
// Choir self-citations, aggregators, and clusters already owned by an existing
// beat). Runs in linear O(|Entities| + |Events| + |Backings| + |Sources|) time.
//
// Law L9 floor: minDistinctOutlets is floored to CorroborationMinOutlets (2) so
// single-outlet clusters can never propose an emergent beat.
func DetectEmergentBeats(snap *Snapshot, minClusterEvents, minDistinctOutlets int) []EmergentBeatProposal {
	if snap == nil {
		return nil
	}
	idx := buildEmergentBeatsIndex(snap)
	return detectEmergentBeatsIndexed(idx, minClusterEvents, minDistinctOutlets)
}

// buildEmergentBeatsIndex builds only the fields detectEmergentBeatsIndexed
// reads (owned beat topics, beat cluster keys, Law L9 backing/citation maps),
// skipping score, lesson, story, settlement and lifecycle indexing that the
// detector never uses.
func buildEmergentBeatsIndex(snap *Snapshot) *newsroomIndex {
	l9 := newLawL9Index(snap)
	idx := &newsroomIndex{
		snap:            snap,
		backingsByEvent: l9.backingsByEvent,
		citesByFrom:     l9.citesByFrom,
		l9:              l9,
		ownedByAnyBeat:  make(map[string]bool),
		beatClusterKeys: make(map[string]bool),
		outletsCache:    make(map[string]cachedOutletAudit),
	}
	if snap == nil {
		return idx
	}
	for id, ent := range snap.Entities {
		if !IsNewsroomBeat(id) {
			continue
		}
		if raw := ent.Metadata[NewsroomTopicsKey]; raw != "" {
			for _, part := range strings.Split(raw, ",") {
				if e := strings.TrimSpace(part); e != "" && !IsOwnerPrivateLabel(e) {
					idx.ownedByAnyBeat[e] = true
				}
			}
		}
		if slug := NewsroomBeatSlug(id); slug != "" {
			idx.beatClusterKeys[slug] = true
		}
		if ck := strings.TrimSpace(ent.Metadata[NewsroomClusterKeyMeta]); ck != "" {
			idx.beatClusterKeys[strings.ToLower(ck)] = true
		}
	}
	for _, ev := range snap.Events {
		if IsOwnerPrivateEvent(ev) {
			continue
		}
		author := ev.Envelope.AuthorEntityID
		if IsNewsroomBeat(author) && ev.Envelope.Stroke == StrokeForecast {
			for _, e := range ev.Envelope.JoinedEntities {
				if isNewsroomTopicEntity(e) {
					idx.ownedByAnyBeat[e] = true
				}
			}
		}
	}
	return idx
}

func detectEmergentBeatsIndexed(idx *newsroomIndex, minClusterEvents, minDistinctOutlets int) []EmergentBeatProposal {
	if idx == nil || idx.snap == nil {
		return nil
	}
	snap := idx.snap
	if minClusterEvents <= 0 {
		minClusterEvents = DefaultEmergentMinEvents
	}
	if minDistinctOutlets < CorroborationMinOutlets {
		minDistinctOutlets = CorroborationMinOutlets
	}

	// Items are stored compactly: the event ID is an index into eventIDs, the
	// parent beat is an index into parentBeatArena (0 = none), and each
	// item's slice lengths in the flat arenas are the gaps to the next item's
	// start offsets. Arena entry counts stay far below 2^32 on any scope that
	// fits in memory, so uint32 offsets keep the descriptor at 24 bytes.
	type offbeatItem struct {
		entOff, srcOff      uint32
		outSet              int32 // interned outlet set
		eventIdx            int32
		parentBeatIdx       int32
		fromSurpriseCast    bool
		ownerPrivateTouched bool
	}

	// Deterministic event scan order. Count the upper bound of offbeat events
	// while collecting IDs so the items slice is sized once instead of grown
	// through repeated large copies.
	eventIDs := make([]string, 0, len(snap.Events))
	potentialItems := 0
	for id, ev := range snap.Events {
		eventIDs = append(eventIDs, id)
		if ev.Envelope.BackingKind == BackingSources ||
			(ev.Payload != nil && (ev.Payload.Collision != nil ||
				(ev.Payload.Claim != nil && ev.Payload.Claim.TargetKind == NewsroomSurpriseCastTargetKind))) {
			potentialItems++
		}
	}
	sort.Strings(eventIDs)

	items := make([]offbeatItem, 0, potentialItems)
	parentBeatArena := make([]string, 0, 8)
	var entArena, srcArena []string
	entArena = make([]string, 0, potentialItems*3)
	srcArena = make([]string, 0, potentialItems)
	var outSets outletSetPool
	var scratchIDs []uint32
	outNameIDs := make(map[string]int32, 8)
	var outNames []string

	// Scratch reused across every event. clear keeps the map buckets.
	scratchEnt := make([]string, 0, 16)
	scratchSrc := make([]string, 0, 8)
	scratchOut := make([]string, 0, 8)
	validRawSrc := make([]string, 0, 8)
	seenEnt := make(map[string]struct{})
	seenSrc := make(map[string]struct{})
	outletSet := make(map[string]struct{})

	startItem := func() {
		scratchEnt = scratchEnt[:0]
		scratchSrc = scratchSrc[:0]
		scratchOut = scratchOut[:0]
		clear(seenEnt)
		clear(seenSrc)
	}
	addUnowned := func(ents []string) {
		for _, raw := range ents {
			e := strings.TrimSpace(raw)
			if e == "" {
				continue
			}
			if !isNewsroomTopicEntity(e) || idx.ownedByAnyBeat[e] {
				continue
			}
			if _, dup := seenEnt[e]; dup {
				continue
			}
			seenEnt[e] = struct{}{}
			scratchEnt = append(scratchEnt, e)
		}
	}
	addSourceID := func(raw string) {
		sid := strings.TrimSpace(raw)
		if sid == "" {
			return
		}
		if _, dup := seenSrc[sid]; dup {
			return
		}
		seenSrc[sid] = struct{}{}
		scratchSrc = append(scratchSrc, sid)
	}
	collectOutletsFromSet := func() {
		scratchOut = scratchOut[:0]
		for o := range outletSet {
			scratchOut = append(scratchOut, o)
		}
	}
	commitItem := func(eventIdx int, fromCast bool, parentBeat string, ownerPrivateTouched bool) {
		if eventIDs[eventIdx] == "" || len(scratchEnt) == 0 || (len(scratchOut) == 0 && !ownerPrivateTouched) {
			return
		}
		sort.Strings(scratchEnt)
		sort.Strings(scratchSrc)
		entOff := uint32(len(entArena))
		entArena = append(entArena, scratchEnt...)
		srcOff := uint32(len(srcArena))
		srcArena = append(srcArena, scratchSrc...)
		scratchIDs = scratchIDs[:0]
		for _, o := range scratchOut {
			id, ok := outNameIDs[o]
			if !ok {
				id = int32(len(outNames))
				outNameIDs[o] = id
				outNames = append(outNames, o)
			}
			scratchIDs = append(scratchIDs, uint32(id))
		}
		slices.Sort(scratchIDs)
		scratchIDs = slices.Compact(scratchIDs)
		var parentBeatIdx int32
		if parentBeat != "" {
			parentBeatArena = append(parentBeatArena, parentBeat)
			parentBeatIdx = int32(len(parentBeatArena))
		}
		items = append(items, offbeatItem{
			entOff:              entOff,
			srcOff:              srcOff,
			outSet:              outSets.intern(scratchIDs),
			eventIdx:            int32(eventIdx),
			parentBeatIdx:       parentBeatIdx,
			fromSurpriseCast:    fromCast,
			ownerPrivateTouched: ownerPrivateTouched,
		})
	}

	for eventIdx, id := range eventIDs {
		ev := snap.Events[id]
		if IsOwnerPrivateEvent(ev) || IsCaptureCompressionEvent(ev) {
			continue
		}

		// Case 1: Surprise cast routed to desk:newsroom:offbeats.
		if ev.Payload != nil && ev.Payload.Claim != nil && ev.Payload.Claim.TargetKind == NewsroomSurpriseCastTargetKind {
			routedToOffbeats := false
			var srcID string
			for _, tag := range ev.Envelope.TopicTags {
				if tag == "newsroom:child:"+NewsroomOffbeatsEntityID {
					routedToOffbeats = true
				}
				if strings.HasPrefix(tag, "newsroom:source:") {
					srcID = strings.TrimPrefix(tag, "newsroom:source:")
				}
			}
			if !routedToOffbeats || srcID == "" {
				continue
			}
			src, ok := snap.Sources[srcID]
			if !ok || isOwnerPrivateSourceForIndex(src) || strings.TrimSpace(src.SourceDeskID) != "" {
				continue
			}
			clear(outletSet)
			if pub := idx.sanitizedPublisher(src.OriginPublisher); pub != "" {
				outletSet[pub] = struct{}{}
			}
			ownerPrivateTouched := false
			if b, ok := snap.Backings[srcID]; ok {
				oc := idx.underlyingOutlets(b.EventID)
				for _, o := range oc.Outlets {
					outletSet[o] = struct{}{}
				}
				if oc.OwnerPrivateTouched {
					ownerPrivateTouched = true
				}
			}
			// Traverse the candidate event's own citations/backings too, so
			// detector and promoter agree 100% on transitive owner-private
			// provenance under Law L9.
			oc := idx.underlyingOutlets(id)
			for _, o := range oc.Outlets {
				outletSet[o] = struct{}{}
			}
			if oc.OwnerPrivateTouched {
				ownerPrivateTouched = true
			}
			if len(outletSet) == 0 && !ownerPrivateTouched {
				continue
			}
			parentBeat := ""
			if IsNewsroomBeat(ev.Envelope.AuthorEntityID) {
				parentBeat = ev.Envelope.AuthorEntityID
			}
			startItem()
			collectOutletsFromSet()
			addUnowned(ev.Envelope.JoinedEntities)
			addUnowned(src.Mentions)
			addSourceID(srcID)
			commitItem(eventIdx, true, parentBeat, ownerPrivateTouched)
			continue
		}

		// Case 2: Collision event targeting an offbeats, front, capture-outcome,
		// or offbeats-story event whose entities are unowned by any existing beat.
		if ev.Payload != nil && ev.Payload.Collision != nil {
			col := ev.Payload.Collision
			target, ok := snap.Events[col.TargetEventID]
			if !ok || IsOwnerPrivateEvent(target) {
				continue
			}
			src, ok := snap.Sources[col.CaptureSourceID]
			if !ok || isOwnerPrivateSourceForIndex(src) || strings.TrimSpace(src.SourceDeskID) != "" {
				continue
			}
			targetOwner := target.Envelope.AuthorEntityID
			isOffbeatTarget := IsNewsroomOffbeats(targetOwner) ||
				IsNewsroomFront(targetOwner) ||
				targetOwner == CaptureDeskEntityID ||
				(IsNewsroomStory(targetOwner) && snap.Entities[targetOwner].ParentEntityID == NewsroomOffbeatsEntityID)
			if !isOffbeatTarget {
				continue
			}
			clear(outletSet)
			if pub := idx.sanitizedPublisher(src.OriginPublisher); pub != "" {
				outletSet[pub] = struct{}{}
			}
			ownerPrivateTouched := false
			if b, ok := snap.Backings[src.ID]; ok {
				oc := idx.underlyingOutlets(b.EventID)
				for _, o := range oc.Outlets {
					outletSet[o] = struct{}{}
				}
				if oc.OwnerPrivateTouched {
					ownerPrivateTouched = true
				}
			}
			// Traverse the collision event's own citations/backings too, so
			// detector and promoter agree 100% on owner-private provenance
			// under Law L9.
			oc := idx.underlyingOutlets(id)
			for _, o := range oc.Outlets {
				outletSet[o] = struct{}{}
			}
			if oc.OwnerPrivateTouched {
				ownerPrivateTouched = true
			}
			if len(outletSet) == 0 && !ownerPrivateTouched {
				continue
			}
			startItem()
			collectOutletsFromSet()
			addUnowned(src.Mentions)
			addUnowned(ev.Envelope.JoinedEntities)
			addSourceID(src.ID)
			commitItem(eventIdx, false, "", ownerPrivateTouched)
			continue
		}

		// Case 3: Source-backed outcome event in offbeats (or unowned by any existing beat).
		if ev.Envelope.BackingKind == BackingSources {
			// Skip if authored by an existing beat or a story under an existing beat.
			author := ev.Envelope.AuthorEntityID
			if IsNewsroomBeat(author) {
				continue
			}
			if IsNewsroomStory(author) {
				if p := snap.Entities[author].ParentEntityID; IsNewsroomBeat(p) {
					continue
				}
			}
			oc := idx.underlyingOutlets(id)
			ownerPrivateTouched := oc.OwnerPrivateTouched
			if len(oc.Outlets) == 0 && !ownerPrivateTouched {
				continue
			}
			validRawSrc = validRawSrc[:0]
			startItem()
			for _, rawSrcID := range idx.backingsByEvent[id] {
				src, ok := snap.Sources[rawSrcID]
				if !ok || isOwnerPrivateSourceForIndex(src) || strings.TrimSpace(src.SourceDeskID) != "" {
					continue
				}
				validRawSrc = append(validRawSrc, rawSrcID)
				addSourceID(rawSrcID)
			}
			if len(validRawSrc) == 0 {
				continue
			}
			// If ANY entity on this outcome event is already owned by an existing beat,
			// it belongs to that beat rather than offbeats.
			owned := false
			for _, e := range ev.Envelope.JoinedEntities {
				if idx.ownedByAnyBeat[e] {
					owned = true
					break
				}
			}
			if !owned {
				for _, rawSrcID := range validRawSrc {
					src := snap.Sources[rawSrcID]
					for _, e := range src.Mentions {
						if idx.ownedByAnyBeat[e] {
							owned = true
							break
						}
					}
					if owned {
						break
					}
				}
			}
			if owned {
				continue
			}
			// idx.underlyingOutlets already returns a deduplicated, sorted,
			// sanitized slice; copy it once into the item arena without
			// re-normalizing.
			if len(oc.Outlets) > 0 {
				scratchOut = append(scratchOut, oc.Outlets...)
			}
			addUnowned(ev.Envelope.JoinedEntities)
			for _, rawSrcID := range validRawSrc {
				src := snap.Sources[rawSrcID]
				addUnowned(src.Mentions)
			}
			commitItem(eventIdx, false, "", ownerPrivateTouched)
		}
	}

	if len(items) == 0 {
		return nil
	}
	// Pass 1: order entity occurrences by (entity, item). Parallel occurrence
	// and item arrays avoid one growing posting slice or map bucket per anchor
	// entity.
	totalEnts := len(entArena)
	occItem := make([]int32, totalEnts)
	order := make([]int32, totalEnts)
	for i := range items {
		it := &items[i]
		entEnd := totalEnts
		if i+1 < len(items) {
			entEnd = int(items[i+1].entOff)
		}
		for p := int(it.entOff); p < entEnd; p++ {
			occItem[p] = int32(i)
			order[p] = int32(p)
		}
	}
	sort.Slice(order, func(a, b int) bool {
		ia, ib := order[a], order[b]
		ea, eb := entArena[ia], entArena[ib]
		if ea != eb {
			return ea < eb
		}
		return occItem[ia] < occItem[ib]
	})

	// Size the reusable cluster source-index scratch from the largest
	// qualifying anchor group's source count.
	maxClusterSrcEntries := 0
	for gStart := 0; gStart < len(order); {
		anchor := entArena[order[gStart]]
		gEnd := gStart + 1
		for gEnd < len(order) && entArena[order[gEnd]] == anchor {
			gEnd++
		}
		if gEnd-gStart >= minClusterEvents {
			srcN := 0
			for p := gStart; p < gEnd; p++ {
				idxPos := int(occItem[order[p]])
				srcEnd := len(srcArena)
				if idxPos+1 < len(items) {
					srcEnd = int(items[idxPos+1].srcOff)
				}
				srcN += srcEnd - int(items[idxPos].srcOff)
			}
			if srcN > maxClusterSrcEntries {
				maxClusterSrcEntries = srcN
			}
		}
		gStart = gEnd
	}
	clusterSrcIdx := make([]int32, 0, maxClusterSrcEntries)
	outletUnion := make([]uint64, (len(outNames)+63)/64)

	// Pass 2: evaluate one anchor at a time using reusable scratch. A
	// candidate holds only its occurrence range and counts; ID/outlet/topic
	// slices are built after deduplication.
	type rawCandidate struct {
		anchor         string
		seg            string
		parentDeskID   string
		normSlug       string
		proposedID     string
		postOff        int
		postLen        int
		eventSig       [sha256.Size]byte
		effectiveCount int
		outletCount    int
	}
	var candidates []rawCandidate
	var sigBuf []byte
	parentBeats := make(map[string]int)

	for gStart := 0; gStart < len(order); {
		anchor := entArena[order[gStart]]
		gEnd := gStart + 1
		for gEnd < len(order) && entArena[order[gEnd]] == anchor {
			gEnd++
		}
		groupLen := gEnd - gStart
		if groupLen < minClusterEvents {
			gStart = gEnd
			continue
		}
		seg := topicEntityToSlug(anchor)
		if seg == "" {
			gStart = gEnd
			continue
		}
		if idx.beatClusterKeys[strings.ToLower(anchor)] {
			gStart = gEnd
			continue
		}

		clusterSrcIdx = clusterSrcIdx[:0]
		clear(outletUnion)
		clear(parentBeats)
		surpriseCastCount := 0
		rejectedPrivate := false
		for p := gStart; p < gEnd; p++ {
			idxPos := int(occItem[order[p]])
			it := &items[idxPos]
			if it.ownerPrivateTouched {
				rejectedPrivate = true
				break
			}
			srcEnd := len(srcArena)
			if idxPos+1 < len(items) {
				srcEnd = int(items[idxPos+1].srcOff)
			}
			for sp := int(it.srcOff); sp < srcEnd; sp++ {
				clusterSrcIdx = append(clusterSrcIdx, int32(sp))
			}
			outSets.unionInto(outletUnion, it.outSet)
			if it.fromSurpriseCast {
				surpriseCastCount++
				if it.parentBeatIdx > 0 {
					parentBeats[parentBeatArena[it.parentBeatIdx-1]]++
				}
			}
		}
		if rejectedPrivate {
			gStart = gEnd
			continue
		}

		outletCount := countBits(outletUnion)
		srcCount := sortedUniqueSrcCount(clusterSrcIdx, srcArena)
		// Prevent a single capture from inflating cluster counts via multiple
		// derived records (outcome + collision + surprise cast): require both
		// >= minClusterEvents distinct events/observations AND >= minClusterEvents
		// distinct underlying sources when all evidence is source-backed.
		effectiveCount := groupLen
		if srcCount > 0 && srcCount < effectiveCount {
			effectiveCount = srcCount
		}
		if effectiveCount < minClusterEvents || outletCount < minDistinctOutlets {
			gStart = gEnd
			continue
		}
		// Determine parent desk: if ALL surprise casts in this cluster came from
		// one parent beat (ignoring capture-level outcome/collision items),
		// propose a sub-beat <parent>/<seg>; otherwise propose a top-level beat under front.
		parentDeskID := NewsroomFrontEntityID
		proposedSlug := seg
		if surpriseCastCount > 0 && len(parentBeats) == 1 {
			for pb, cnt := range parentBeats {
				if cnt == surpriseCastCount && IsNewsroomBeat(pb) {
					parentSlug := NewsroomBeatSlug(pb)
					if composed, err := NormalizeBeatSlug(parentSlug + "/" + seg); err == nil {
						parentDeskID = pb
						proposedSlug = composed
					}
				}
			}
		}
		normSlug, err := NormalizeBeatSlug(proposedSlug)
		if err != nil {
			gStart = gEnd
			continue
		}
		if idx.beatClusterKeys[normSlug] || idx.beatClusterKeys[strings.ToLower(anchor)] {
			gStart = gEnd
			continue
		}
		proposedID := NewsroomBeatPrefix + normSlug
		if _, exists := snap.Entities[proposedID]; exists {
			gStart = gEnd
			continue
		}

		// order[gStart:gEnd] is ascending by item, so equal occurrence ranges
		// mean equal event sets.
		sigBuf = sigBuf[:0]
		for p := gStart; p < gEnd; p++ {
			sigBuf = binary.AppendUvarint(sigBuf, uint64(occItem[order[p]]))
		}
		candidates = append(candidates, rawCandidate{
			anchor:         anchor,
			seg:            seg,
			parentDeskID:   parentDeskID,
			normSlug:       normSlug,
			proposedID:     proposedID,
			postOff:        gStart,
			postLen:        groupLen,
			eventSig:       sha256.Sum256(sigBuf),
			effectiveCount: effectiveCount,
			outletCount:    outletCount,
		})
		gStart = gEnd
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].outletCount != candidates[j].outletCount {
			return candidates[i].outletCount > candidates[j].outletCount
		}
		if candidates[i].effectiveCount != candidates[j].effectiveCount {
			return candidates[i].effectiveCount > candidates[j].effectiveCount
		}
		return candidates[i].normSlug < candidates[j].normSlug
	})

	// Deduplicate proposals backed by the exact same event set, then build the
	// survivors.
	seenSigs := make(map[[sha256.Size]byte]bool, len(candidates))
	coEntityCnt := make(map[string]int)
	var out []EmergentBeatProposal
	if len(candidates) > 0 {
		out = make([]EmergentBeatProposal, 0, len(candidates))
	}
	for _, c := range candidates {
		if seenSigs[c.eventSig] {
			continue
		}
		seenSigs[c.eventSig] = true

		group := order[c.postOff : c.postOff+c.postLen]
		evIDs := make([]string, len(group))
		clear(coEntityCnt)
		clusterSrcIdx = clusterSrcIdx[:0]
		clear(outletUnion)
		for pos, orderPos := range group {
			idxPos := int(occItem[orderPos])
			it := &items[idxPos]
			evIDs[pos] = eventIDs[it.eventIdx]
			entEnd, srcEnd := len(entArena), len(srcArena)
			if idxPos+1 < len(items) {
				next := &items[idxPos+1]
				entEnd, srcEnd = int(next.entOff), int(next.srcOff)
			}
			for sp := int(it.srcOff); sp < srcEnd; sp++ {
				clusterSrcIdx = append(clusterSrcIdx, int32(sp))
			}
			outSets.unionInto(outletUnion, it.outSet)
			for _, co := range entArena[int(it.entOff):entEnd] {
				coEntityCnt[co]++
			}
		}
		distinctOutlets := make([]string, 0, c.outletCount)
		for w, word := range outletUnion {
			for ; word != 0; word &= word - 1 {
				distinctOutlets = append(distinctOutlets, outNames[w*64+bits.TrailingZeros64(word)])
			}
		}
		sort.Strings(distinctOutlets)

		// Include the anchor plus any co-occurring entities present in >= 2 events of the cluster.
		topicEnts := []string{c.anchor}
		for co, cnt := range coEntityCnt {
			if co != c.anchor && cnt >= 2 {
				topicEnts = append(topicEnts, co)
			}
		}

		out = append(out, EmergentBeatProposal{
			ClusterKey:       c.normSlug,
			ProposedSlug:     c.normSlug,
			ProposedEntityID: c.proposedID,
			ParentDeskID:     c.parentDeskID,
			Label:            strings.ReplaceAll(c.seg, "-", " "),
			TopicEntities:    normalizeIDs(topicEnts),
			EventIDs:         evIDs,
			SourceIDs:        sortedUniqueSourceStrings(clusterSrcIdx, srcArena),
			DistinctOutlets:  distinctOutlets,
			EventCount:       c.effectiveCount,
			OutletCount:      c.outletCount,
		})
	}
	return out
}

func sortedUniqueSrcCount(idx []int32, src []string) int {
	if len(idx) == 0 {
		return 0
	}
	sort.Slice(idx, func(i, j int) bool { return src[idx[i]] < src[idx[j]] })
	n := 1
	prev := src[idx[0]]
	for i := 1; i < len(idx); i++ {
		cur := src[idx[i]]
		if cur != prev {
			n++
			prev = cur
		}
	}
	return n
}

func sortedUniqueSourceStrings(idx []int32, src []string) []string {
	if len(idx) == 0 {
		return make([]string, 0)
	}
	sort.Slice(idx, func(i, j int) bool { return src[idx[i]] < src[idx[j]] })
	n := 1
	prev := src[idx[0]]
	for i := 1; i < len(idx); i++ {
		cur := src[idx[i]]
		if cur != prev {
			n++
			prev = cur
		}
	}
	out := make([]string, 0, n)
	prev = ""
	for i, p := range idx {
		cur := src[p]
		if i == 0 || cur != prev {
			out = append(out, cur)
			prev = cur
		}
	}
	return out
}

func mapKeysSorted(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// PromoteEmergentBeat validates a Law-L9-grounded EmergentBeatProposal and
// idempotently registers the new beat under proposal.ParentDeskID (front or
// parent beat) along with a durable NewsroomBeatPromotion audit event.
func PromoteEmergentBeat(ctx context.Context, wm *Store, proposal EmergentBeatProposal, at time.Time) (Entity, Event, error) {
	if wm == nil {
		return Entity{}, Event{}, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	snap, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return Entity{}, Event{}, err
	}
	defer release()
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	plan, err := planEmergentBeat(snap, newLawL9Index(snap), proposal)
	if err != nil {
		return Entity{}, Event{}, err
	}
	// The writes need only which of the beat and its ancestors are stored: copy
	// those and let go, so the writes update the cached maps in place.
	desired, err := desiredNewsroomEntities([]NewsroomBeatSpec{plan.spec}, at)
	if err != nil {
		return Entity{}, Event{}, err
	}
	stored := &Snapshot{Entities: make(map[string]Entity, len(desired))}
	for _, ent := range desired {
		if have, ok := snap.Entities[ent.ID]; ok {
			stored.Entities[ent.ID] = have
		}
	}
	release()
	return writeEmergentBeat(ctx, wm, stored, plan, at)
}

// PromoteEmergentBeatWithSnapshot is PromoteEmergentBeat against a snapshot of
// wm's scope the caller already holds and owns, so that promoting N beats reads
// the scope once. It builds one Law L9 index for this proposal; callers
// promoting several proposals from one snapshot use
// PromoteEmergentBeatsWithSnapshot to share a single index across the sweep.
// Law L9 is checked against snap.Sources, which promotion never changes;
// snap.Entities is updated with the entities written.
func PromoteEmergentBeatWithSnapshot(ctx context.Context, wm *Store, snap *Snapshot, proposal EmergentBeatProposal, at time.Time) (Entity, Event, error) {
	if wm == nil || snap == nil {
		return Entity{}, Event{}, fmt.Errorf("%w: nil worldmachine store or snapshot", ErrInvalidInput)
	}
	return promoteEmergentBeatWithIndex(ctx, wm, snap, newLawL9Index(snap), proposal, at)
}

// EmergentBeatPromotion is the outcome of promoting one proposal from
// PromoteEmergentBeatsWithSnapshot.
type EmergentBeatPromotion struct {
	Entity Entity
	Event  Event
	Err    error
}

// PromoteEmergentBeatsWithSnapshot promotes proposals against one caller-owned
// snapshot, building newLawL9Index ONCE for the whole sweep instead of once per
// proposal. The returned slice is aligned with proposals. A nil store or
// snapshot yields ErrInvalidInput for every proposal.
func PromoteEmergentBeatsWithSnapshot(ctx context.Context, wm *Store, snap *Snapshot, proposals []EmergentBeatProposal, at time.Time) []EmergentBeatPromotion {
	results := make([]EmergentBeatPromotion, len(proposals))
	if wm == nil || snap == nil {
		err := fmt.Errorf("%w: nil worldmachine store or snapshot", ErrInvalidInput)
		for i := range results {
			results[i].Err = err
		}
		return results
	}
	l9 := newLawL9Index(snap)
	for i, proposal := range proposals {
		ent, ev, err := promoteEmergentBeatWithIndex(ctx, wm, snap, l9, proposal, at)
		results[i] = EmergentBeatPromotion{Entity: ent, Event: ev, Err: err}
	}
	return results
}

func promoteEmergentBeatWithIndex(ctx context.Context, wm *Store, snap *Snapshot, l9 *lawL9Index, proposal EmergentBeatProposal, at time.Time) (Entity, Event, error) {
	if wm == nil || snap == nil {
		return Entity{}, Event{}, fmt.Errorf("%w: nil worldmachine store or snapshot", ErrInvalidInput)
	}
	if l9 == nil {
		l9 = newLawL9Index(snap)
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	plan, err := planEmergentBeat(snap, l9, proposal)
	if err != nil {
		return Entity{}, Event{}, err
	}
	return writeEmergentBeat(ctx, wm, snap, plan, at)
}

// emergentBeatPlan is a verified promotion, holding nothing of the snapshot it
// was checked against.
type emergentBeatPlan struct {
	spec       NewsroomBeatSpec
	parentID   string
	eventCount int
	outlets    []string
}

// planEmergentBeat checks a proposal against snap and writes nothing.
func planEmergentBeat(snap *Snapshot, l9 *lawL9Index, proposal EmergentBeatProposal) (emergentBeatPlan, error) {
	var none emergentBeatPlan
	normSlug, err := NormalizeBeatSlug(proposal.ProposedSlug)
	if err != nil {
		return none, emergentBeatProposalRejected("invalid emergent beat slug: %v", err)
	}
	parentID := canonicalNewsroomDeskID(proposal.ParentDeskID)
	if parentID == "" {
		parentID = NewsroomBeatParentEntityID(NewsroomBeatPrefix + normSlug)
	}
	if !IsNewsroomParentDesk(parentID) {
		return none, emergentBeatProposalRejected("invalid emergent beat parent_desk_id %q", parentID)
	}

	// Re-verify proposal provenance with the same prebuilt Law L9 index and
	// traversal semantics as DetectEmergentBeats. Any direct or transitive
	// owner-private source/event rejects the proposal outright, even when two
	// other public publishers would otherwise qualify it. Outlets are recounted
	// from the proposal's sources and events; caller-supplied DistinctOutlets is
	// never trusted.
	srcIDs := normalizeIDs(proposal.SourceIDs)
	validOutlets := make(map[string]struct{})
	for _, srcID := range srcIDs {
		src, ok := snap.Sources[srcID]
		if !ok {
			return none, emergentBeatProposalRejected("emergent beat %q cites unknown source %q", normSlug, srcID)
		}
		if IsOwnerPrivateSource(src) {
			return none, emergentBeatProposalRejected("owner-private source %q cannot seed emergent beat %q", srcID, normSlug)
		}
		internal := strings.TrimSpace(src.SourceDeskID) != ""
		if !internal {
			if pub := sanitizeExternalPublisher(src.OriginPublisher); pub != "" {
				validOutlets[pub] = struct{}{}
			}
		}
		if b, ok := snap.Backings[srcID]; ok {
			oc := l9.underlyingOutlets(snap, b.EventID)
			if oc.OwnerPrivateTouched {
				return none, emergentBeatProposalRejected("emergent beat %q source %q reaches owner-private provenance under Law L9", normSlug, srcID)
			}
			if !internal {
				for _, pub := range oc.Outlets {
					validOutlets[pub] = struct{}{}
				}
			}
		}
	}
	for _, evID := range normalizeIDs(proposal.EventIDs) {
		oc := l9.underlyingOutlets(snap, evID)
		if oc.OwnerPrivateTouched {
			return none, emergentBeatProposalRejected("emergent beat %q event %q reaches owner-private provenance under Law L9", normSlug, evID)
		}
		for _, pub := range oc.Outlets {
			validOutlets[pub] = struct{}{}
		}
	}
	if len(validOutlets) < CorroborationMinOutlets {
		return none, emergentBeatProposalRejected("emergent beat %q requires >= %d verified independent external outlets from stored sources under Law L9 (got %d)",
			normSlug, CorroborationMinOutlets, len(validOutlets))
	}

	// Reject any owner-private entities.
	var topicEnts []string
	for _, e := range normalizeIDs(proposal.TopicEntities) {
		if IsOwnerPrivateLabel(e) {
			return none, emergentBeatProposalRejected("owner-private entity cannot seed an emergent beat")
		}
		if isNewsroomTopicEntity(e) {
			topicEnts = append(topicEnts, e)
		}
	}
	parentBeatSlug := ""
	if IsNewsroomBeat(parentID) {
		parentBeatSlug = NewsroomBeatSlug(parentID)
	}
	clusterKey := strings.TrimSpace(proposal.ClusterKey)
	if clusterKey == "" {
		clusterKey = normSlug
	}
	return emergentBeatPlan{
		spec: NewsroomBeatSpec{
			Slug:           normSlug,
			Label:          proposal.Label,
			ParentBeatSlug: parentBeatSlug,
			TopicEntities:  topicEnts,
			Emergent:       true,
			ClusterKey:     clusterKey,
		},
		parentID:   parentID,
		eventCount: proposal.EventCount,
		outlets:    mapKeysSorted(validOutlets),
	}, nil
}

// writeEmergentBeat writes a planned beat and its promotion audit event.
// stored.Entities need only hold the already-stored members of the beat and its
// ancestors, and is updated with what is written.
func writeEmergentBeat(ctx context.Context, wm *Store, stored *Snapshot, plan emergentBeatPlan, at time.Time) (Entity, Event, error) {
	beatEnt, err := registerNewsroomBeatWithSnapshot(ctx, wm, stored, plan.spec, at)
	if err != nil {
		return Entity{}, Event{}, err
	}

	parentID, clusterKey, normSlug := plan.parentID, plan.spec.ClusterKey, plan.spec.Slug
	evID := NewsroomBeatPromotionEventID(parentID, beatEnt.ID, clusterKey)
	joined := append([]string{parentID, beatEnt.ID}, plan.spec.TopicEntities...)
	joined = normalizeIDs(joined)
	ev := Event{
		Envelope: EventEnvelope{
			ID:               evID,
			AuthorEntityID:   parentID,
			Stroke:           StrokeOutcome,
			Tense:            TenseNowcast,
			BackingKind:      BackingClaim,
			InterventionMode: InterventionBaseline,
			CreatedAt:        at,
			JoinedEntities:   joined,
			TopicTags: normalizeIDs([]string{
				NewsroomBeatPromotionTag,
				"beat:" + normSlug,
			}),
		},
		Payload: &EventPayload{
			Claim: &ClaimSpec{
				Probability: 1.0,
				TargetKind:  NewsroomBeatPromotionTargetKind,
				Summary: clipCaptureText(fmt.Sprintf("promoted emergent beat %s from offbeats (events=%d outlets=%d: %s)",
					beatEnt.ID, plan.eventCount, len(plan.outlets), strings.Join(plan.outlets, ",")), maxNewsroomSummaryLen),
			},
		},
	}
	if err := wm.Call(ctx, ev); err != nil && !errors.Is(err, ErrAlreadyExists) {
		return Entity{}, Event{}, err
	}
	return beatEnt, ev, nil
}

// readerAttentionTokens are tokens/prefixes identifying direct reader attention,
// click/view telemetry, or personal-edition engagement signals that MUST NEVER
// teach desk:newsroom:front (spec §3.3 / Law L8).
var readerAttentionTokens = []string{
	"reader_attention",
	"readerattention",
	"reader attention",
	"reader-attention",
	"reader:",
	"attention:",
	"user_attention",
	"user-attention",
	"clickthrough",
	"clickstream",
	"click",
	"clicks",
	"viewership",
	"views24h",
	"view",
	"views",
	"pageview",
	"impression",
	"dwelltime",
	"dwell",
	"engagement",
	"ctr",
	"listener:",
	"desk:autoradio",
	"wm:autoradio:",
	"autoradio:listener",
	"autoradio:plays",
	"personal_edition",
	"personal-edition",
	"skip_rate",
	"skip-rate",
	"listen_rate",
	"listen-rate",
}

// IsReaderAttentionScorer reports whether a scorer identity, notes, or tags
// represent direct reader-attention / click / view / engagement feedback, which
// is structurally refused from teaching desk:newsroom:front. Matches tokens
// directly as substrings against lowercased scorerEntityID and tags, while
// applying word-boundary matching only on free-text notes to avoid false
// positives on words like "review".
func IsReaderAttentionScorer(scorerEntityID, notes string, tags []string) bool {
	checkStrict := func(s string) bool {
		low := strings.ToLower(strings.TrimSpace(s))
		if low == "" {
			return false
		}
		for _, tok := range readerAttentionTokens {
			if strings.Contains(low, tok) {
				return true
			}
		}
		return false
	}
	checkNotes := func(s string) bool {
		low := strings.ToLower(strings.TrimSpace(s))
		if low == "" {
			return false
		}
		for _, tok := range readerAttentionTokens {
			if strings.Contains(low, tok) {
				if tok == "view" || tok == "views" || tok == "click" || tok == "clicks" || tok == "ctr" || tok == "dwell" {
					if hasTokenMatch(low, tok) {
						return true
					}
					continue
				}
				return true
			}
		}
		return false
	}
	if checkStrict(scorerEntityID) || checkNotes(notes) {
		return true
	}
	for _, t := range tags {
		if checkStrict(t) {
			return true
		}
	}
	return false
}

func hasTokenMatch(s, tok string) bool {
	for i := 0; i < len(s); {
		idx := strings.Index(s[i:], tok)
		if idx < 0 {
			return false
		}
		start := i + idx
		end := start + len(tok)
		leftOK := start == 0 || !isAlphaNum(s[start-1])
		rightOK := end == len(s) || !isAlphaNum(s[end])
		if leftOK && rightOK {
			return true
		}
		i = start + 1
	}
	return false
}

func isAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

// FrontTeachingScoreInput specifies a teaching score targeting a forecast
// authored by desk:newsroom:front.
type FrontTeachingScoreInput struct {
	ScoreEventID    string
	ForecastEventID string
	ScorerEntityID  string
	Direction       ScoreDirection // ScoreWorld, ScoreHostRule, or ScoreDelegateVsParent (ScoreInverse)
	Value           float64
	Weight          float64
	Notes           string
	TopicTags       []string
	CreatedAt       time.Time
}

var beatSlugCompoundAttentionTokens = []string{
	"readerattention",
	"reader-attention",
	"user-attention",
	"clickthrough",
	"clickstream",
	"dwelltime",
	"viewership",
	"views24h",
	"pageview",
	"autoradio:plays",
	"personal-edition",
	"skip-rate",
	"listen-rate",
}

func isReaderAttentionBeatSlug(slug string) bool {
	low := strings.ToLower(strings.TrimSpace(slug))
	if low == "" {
		return false
	}
	for _, tok := range beatSlugCompoundAttentionTokens {
		if strings.Contains(low, tok) {
			return true
		}
	}
	for _, tok := range readerAttentionTokens {
		if hasTokenMatch(low, tok) {
			return true
		}
	}
	return false
}

func isAllowedFrontTeacher(snap *Snapshot, scorerID string, direction ScoreDirection, notes string, tags []string) error {
	scorerID = strings.TrimSpace(scorerID)
	if scorerID == "" {
		return fmt.Errorf("%w: scorer_entity_id is required", ErrInvalidInput)
	}
	isCanonBeat := IsNewsroomBeat(scorerID) && scorerID == NewsroomBeatEntityID(scorerID)
	isBeatOrOffbeats := isCanonBeat || scorerID == NewsroomOffbeatsEntityID
	// Defense-in-depth: reject reader-attention markers even on allowlisted IDs.
	// For canonical beat/offbeats IDs, avoid false positives on benign slugs like
	// "electric-vehicles" ("ctr"), "interviews" ("view"), "overview" ("view"), or
	// "reviews" ("view") by checking notes/tags strictly and checking the beat
	// slug on word/hyphen/segment boundaries plus explicit compound attention words.
	if isBeatOrOffbeats {
		if IsReaderAttentionScorer("", notes, tags) || (isCanonBeat && isReaderAttentionBeatSlug(NewsroomBeatSlug(scorerID))) {
			return fmt.Errorf("%w: scorer %q", ErrFrontReaderAttentionRefused, scorerID)
		}
	} else {
		if IsReaderAttentionScorer(scorerID, notes, tags) {
			return fmt.Errorf("%w: scorer %q", ErrFrontReaderAttentionRefused, scorerID)
		}
	}
	if direction == ScoreSelf || scorerID == NewsroomFrontEntityID {
		return fmt.Errorf("%w: front desk cannot self-teach or self-score as authority (Law L8)", ErrInvalidInput)
	}
	// Strict allowlist: only canonical world/host scorers or registered descendant beats/offbeats may teach front.
	switch direction {
	case ScoreWorld:
		if scorerID != WorldScorerEntityID {
			return fmt.Errorf("%w: only %s may submit %s teaching scores to %s (got %q)",
				ErrInvalidInput, WorldScorerEntityID, direction, NewsroomFrontEntityID, scorerID)
		}
		return nil
	case ScoreHostRule:
		if scorerID != HostRuleScorerEntityID {
			return fmt.Errorf("%w: only %s may submit %s teaching scores to %s (got %q)",
				ErrInvalidInput, HostRuleScorerEntityID, direction, NewsroomFrontEntityID, scorerID)
		}
		return nil
	case ScoreDelegateVsParent: // ScoreInverse
		if !isBeatOrOffbeats {
			return fmt.Errorf("%w: only registered child beats or offbeats may submit %s teaching scores to %s (got %q)",
				ErrInvalidInput, direction, NewsroomFrontEntityID, scorerID)
		}
		if snap == nil {
			return fmt.Errorf("%w: snapshot required to verify registered beat lineage for %q", ErrInvalidInput, scorerID)
		}
		if _, ok := snap.Entities[scorerID]; !ok {
			return fmt.Errorf("%w: beat scorer %q is not registered in the newsroom tree", ErrNotFound, scorerID)
		}
		if !isSelfOrAncestor(snap, NewsroomFrontEntityID, scorerID) {
			return fmt.Errorf("%w: beat scorer %q is not a descendant of %s", ErrInvalidInput, scorerID, NewsroomFrontEntityID)
		}
		return nil
	default:
		return fmt.Errorf("%w: direction %q cannot teach %s (allowed: %s, %s, %s)",
			ErrInvalidInput, direction, NewsroomFrontEntityID, ScoreWorld, ScoreHostRule, ScoreDelegateVsParent)
	}
}

// RecordFrontTeachingScore structurally enforces that desk:newsroom:front is
// taught ONLY by world/host outcomes (ScoreWorld, ScoreHostRule) and child-beat
// external scores (ScoreDelegateVsParent / ScoreInverse), explicitly refusing
// any reader-attention / click / view / engagement scorer or self-score.
func RecordFrontTeachingScore(ctx context.Context, wm *Store, in FrontTeachingScoreInput) (Event, error) {
	if wm == nil {
		return Event{}, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	if err := wm.checkReady(); err != nil {
		return Event{}, err
	}
	scorerID := strings.TrimSpace(in.ScorerEntityID)
	fcID := strings.TrimSpace(in.ForecastEventID)
	if fcID == "" {
		return Event{}, fmt.Errorf("%w: forecast_event_id is required", ErrInvalidInput)
	}
	if !validProb(in.Value) {
		return Event{}, fmt.Errorf("%w: score value must be in [0,1]", ErrInvalidInput)
	}
	if !validWeight(in.Weight) {
		return Event{}, fmt.Errorf("%w: score weight out of range", ErrInvalidInput)
	}

	snap, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return Event{}, err
	}
	defer release()
	if err := isAllowedFrontTeacher(snap, scorerID, in.Direction, in.Notes, in.TopicTags); err != nil {
		return Event{}, err
	}
	fc, ok := snap.Events[fcID]
	if !ok {
		return Event{}, fmt.Errorf("%w: forecast %s", ErrNotFound, fcID)
	}
	if fc.Envelope.AuthorEntityID != NewsroomFrontEntityID {
		return Event{}, fmt.Errorf("%w: forecast %s is authored by %s, not %s", ErrInvalidInput, fcID, fc.Envelope.AuthorEntityID, NewsroomFrontEntityID)
	}

	createdAt := in.CreatedAt.UTC()
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	evID := strings.TrimSpace(in.ScoreEventID)
	if evID == "" {
		evID = NewsroomFrontScoreEventID(scorerID, fcID, in.Direction)
	}
	weight := in.Weight
	if weight <= 0 {
		weight = 1.0
	}
	ev := Event{
		Envelope: EventEnvelope{
			ID:               evID,
			AuthorEntityID:   scorerID,
			Stroke:           StrokeTrust,
			Tense:            TenseNowcast,
			BackingKind:      BackingEvents,
			InterventionMode: InterventionBaseline,
			CreatedAt:        createdAt,
			JoinedEntities:   normalizeIDs([]string{scorerID, NewsroomFrontEntityID}),
			TopicTags:        normalizeIDs(in.TopicTags),
		},
		Payload: &EventPayload{
			Score: &ScoreSpec{
				ForecastEventID: fcID,
				Direction:       in.Direction,
				ScorerEntityID:  scorerID,
				SubjectEntityID: NewsroomFrontEntityID,
				Value:           in.Value,
				Weight:          weight,
				Notes:           strings.TrimSpace(in.Notes),
			},
		},
	}
	prior, hadPrior := snap.Events[evID]
	release()
	if err := wm.RecordScore(ctx, ev); err != nil {
		if errors.Is(err, ErrAlreadyExists) && hadPrior {
			return prior, nil
		}
		return Event{}, err
	}
	return ev, nil
}

// FrontTrustEstimate computes desk:newsroom:front's trust strictly from
// verifiable world/host outcomes (SettleAtHorizon, ScoreWorld, ScoreHostRule)
// and child-beat external scores (ScoreDelegateVsParent / ScoreInverse),
// structurally filtering out any reader-attention or self-scores even on raw
// in-memory snapshots.
func FrontTrustEstimate(snap *Snapshot) TrustEstimate {
	if snap == nil {
		return TrustEstimate{
			TrusterEntityID: CorpusEntityID,
			TargetEntityID:  NewsroomFrontEntityID,
			Score:           1.0,
			Low:             0.5,
			High:            2.0,
			NTooSmall:       true,
			MeanAccuracy:    0.5,
		}
	}
	idx := buildNewsroomIndex(snap)
	return idx.frontTrustEstimate()
}

func (idx *newsroomIndex) frontTrustEstimate() TrustEstimate {
	return idx.deskTrustEstimate(NewsroomFrontEntityID, true)
}

func (idx *newsroomIndex) deskTrustEstimate(deskID string, enforceFrontRule bool) TrustEstimate {
	est := TrustEstimate{
		TrusterEntityID: CorpusEntityID,
		TargetEntityID:  deskID,
		Score:           1.0,
		Low:             0.5,
		High:            2.0,
		NTooSmall:       true,
		MeanAccuracy:    0.5,
	}
	if idx == nil || idx.snap == nil || deskID == "" {
		return est
	}
	type weightedObs struct {
		val float64
		w   float64
	}
	var obs []weightedObs

	for _, ev := range idx.scoresBySubject[deskID] {
		sc := ev.Payload.Score
		if !sc.Direction.IsExternal() {
			continue
		}
		scorer := ev.Envelope.AuthorEntityID
		if scorer == deskID {
			continue
		}
		if enforceFrontRule {
			if err := isAllowedFrontTeacher(idx.snap, scorer, sc.Direction, sc.Notes, ev.Envelope.TopicTags); err != nil {
				continue
			}
		}
		w := sc.Weight
		if w <= 0 {
			w = 1.0
		}
		obs = append(obs, weightedObs{val: sc.Value, w: w})
	}

	// Settled mechanical world outcomes for forecasts authored by deskID (pre-indexed).
	for _, id := range idx.settlementsByAuthor[deskID] {
		st, settled := idx.snap.Settlements[id]
		if !settled {
			continue
		}
		ev, ok := idx.snap.Events[id]
		if !ok || ev.Payload == nil || ev.Payload.Claim == nil {
			continue
		}
		y := 0.0
		if st.Verdict == VerdictMet {
			y = 1.0
		}
		d := ev.Payload.Claim.Probability - y
		obs = append(obs, weightedObs{val: 1.0 - d*d, w: 1.0})
	}

	if len(obs) == 0 {
		return est
	}
	const priorWeight = 2.0
	var sum, totalW float64
	for _, o := range obs {
		sum += o.val * o.w
		totalW += o.w
	}
	rawMean := sum / totalW
	shrunkMean := (sum + priorWeight*0.5) / (totalW + priorWeight)
	var sqDiff float64
	for _, o := range obs {
		d := o.val - rawMean
		sqDiff += o.w * d * d
	}
	variance := (sqDiff + 0.04) / (totalW + priorWeight)
	se := math.Sqrt(variance / (totalW + priorWeight))
	margin := 1.96 * se

	est.Samples = len(obs)
	est.NTooSmall = len(obs) < MinTrustSamples
	est.MeanAccuracy = rawMean
	est.Score = math.Exp(2.0 * (shrunkMean - 0.5))
	est.Low = math.Exp(2.0 * (shrunkMean - margin - 0.5))
	est.High = math.Exp(2.0 * (shrunkMean + margin - 0.5))
	return est
}

// NewsroomLessonSummary is a compact, UTF-8-safe projection of one node's own
// active world-model lesson in NewsroomNodeView, preventing quadratic payload
// growth when lessons are inherited across many descendant beats and stories.
type NewsroomLessonSummary struct {
	ID               string    `json:"id"`
	FromDesk         string    `json:"from_desk"`
	Text             string    `json:"text"`
	Rule             string    `json:"rule,omitempty"`
	ProvenanceLabels []string  `json:"provenance_labels,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
}

// NewsroomNodeView summarizes one persistent addressable desk in the newsroom
// hierarchy (front, beat, sub-beat, offbeats, or story Texture sub-RLM).
type NewsroomNodeView struct {
	EntityID         string             `json:"entity_id"`
	Role             string             `json:"role"`
	Label            string             `json:"label,omitempty"`
	Slug             string             `json:"slug,omitempty"`
	ParentEntityID   string             `json:"parent_entity_id,omitempty"`
	Emergent         bool               `json:"emergent,omitempty"`
	Lifecycle        BeatLifecycleState `json:"lifecycle,omitempty"`
	BeatOrigin       BeatOrigin         `json:"beat_origin,omitempty"`
	FoldedStoryCount int                `json:"folded_story_count,omitempty"`
	// WakeEligible is the derived capacity_budget view for beats: false for a
	// dormant beat (no wake-eligible work). It is not a call quota. Absent on
	// non-beat nodes.
	WakeEligible *bool `json:"wake_eligible,omitempty"`
	// FoldedStories lists, on the nearest live ancestor (or the front), the
	// stories of dormant descendants that fold into it. The stories themselves
	// stay under their own dormant beat; they are not counted twice.
	FoldedStories        []NewsroomNodeView      `json:"folded_stories,omitempty"`
	TopicEntities        []string                `json:"topic_entities,omitempty"`
	TopicTags            []string                `json:"topic_tags,omitempty"`
	OwnLessons           []NewsroomLessonSummary `json:"own_lessons,omitempty"`
	InheritedLessonCount int                     `json:"inherited_lesson_count,omitempty"`
	ActiveForecasts      int                     `json:"active_forecasts"`
	Calibration          DeskCalibration         `json:"calibration"`
	Trust                TrustEstimate           `json:"trust"`
	RecentCasts          int                     `json:"recent_casts"`
	SubBeats             []NewsroomNodeView      `json:"sub_beats,omitempty"`
	Stories              []NewsroomNodeView      `json:"stories,omitempty"`
}

// NewsroomCastSummary is a concise read-only projection of a persisted downward
// surprise cast event.
type NewsroomCastSummary struct {
	CastEventID       string    `json:"cast_event_id"`
	ParentDeskID      string    `json:"parent_desk_id"`
	TargetChildDeskID string    `json:"target_child_desk_id"`
	TargetStoryDeskID string    `json:"target_story_desk_id,omitempty"`
	SourceID          string    `json:"source_id,omitempty"`
	ParentForecastID  string    `json:"parent_forecast_id,omitempty"`
	Relation          string    `json:"relation,omitempty"`
	Surprise          float64   `json:"surprise"`
	ParentLessonIDs   []string  `json:"parent_lesson_ids,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
}

// NewsroomTreeView is the complete pure read-only snapshot of the hierarchical
// Autopaper newsroom tree (Law L1 & Law L5).
type NewsroomTreeView struct {
	Bootstrapped           bool                   `json:"bootstrapped"`
	Front                  *NewsroomNodeView      `json:"front,omitempty"`
	Beats                  []NewsroomNodeView     `json:"beats,omitempty"`
	Offbeats               *NewsroomNodeView      `json:"offbeats,omitempty"`
	OrphanStories          []NewsroomNodeView     `json:"orphan_stories,omitempty"`
	PendingOffbeatClusters []EmergentBeatProposal `json:"pending_offbeat_clusters,omitempty"`
	RecentSurpriseCasts    []NewsroomCastSummary  `json:"recent_surprise_casts,omitempty"`
	TotalNodes             int                    `json:"total_nodes"`
	TotalBeats             int                    `json:"total_beats"`
	TotalStories           int                    `json:"total_stories"`
}

// NewsroomTreeSnapshot computes the full addressable hierarchical newsroom tree
// purely from snap in linear O(|Entities| + |Events| + |Backings| + |Sources|)
// time (Laws L1 & L5). Owner-private events and sources are strictly excluded.
func NewsroomTreeSnapshot(snap *Snapshot) NewsroomTreeView {
	view := NewsroomTreeView{}
	if snap == nil {
		return view
	}
	idx := buildNewsroomIndex(snap)

	// Pre-aggregate per-desk active forecasts, settled calibration, and cast counts in ONE pass over Events.
	type deskCalAgg struct {
		activeForecasts int
		settledCount    int
		metCount        int
		brierSum        float64
		outcomes        []float64
		diffSum         float64
		diffCount       int
		castCount       int
	}
	aggByDesk := make(map[string]*deskCalAgg)
	getAgg := func(deskID string) *deskCalAgg {
		a, ok := aggByDesk[deskID]
		if !ok {
			a = &deskCalAgg{}
			aggByDesk[deskID] = a
		}
		return a
	}

	var recentCasts []NewsroomCastSummary
	for id, ev := range snap.Events {
		if IsOwnerPrivateEvent(ev) || IsCaptureCompressionEvent(ev) {
			continue
		}
		author := ev.Envelope.AuthorEntityID

		// Track persisted surprise casts.
		if ev.Payload != nil && ev.Payload.Claim != nil && ev.Payload.Claim.TargetKind == NewsroomSurpriseCastTargetKind {
			cs := NewsroomCastSummary{
				CastEventID:     id,
				ParentDeskID:    author,
				Surprise:        ev.Payload.Claim.Probability,
				ParentLessonIDs: ev.Envelope.ParentLessonIDs,
				CreatedAt:       ev.Envelope.CreatedAt,
			}
			for _, tag := range ev.Envelope.TopicTags {
				switch {
				case strings.HasPrefix(tag, "newsroom:child:"):
					cs.TargetChildDeskID = strings.TrimPrefix(tag, "newsroom:child:")
				case strings.HasPrefix(tag, "newsroom:story:"):
					cs.TargetStoryDeskID = strings.TrimPrefix(tag, "newsroom:story:")
				case strings.HasPrefix(tag, "newsroom:source:"):
					cs.SourceID = strings.TrimPrefix(tag, "newsroom:source:")
				case strings.HasPrefix(tag, "newsroom:forecast:"):
					cs.ParentForecastID = strings.TrimPrefix(tag, "newsroom:forecast:")
				case strings.HasPrefix(tag, "newsroom:relation:"):
					cs.Relation = strings.TrimPrefix(tag, "newsroom:relation:")
				}
			}
			getAgg(author).castCount++
			if cs.TargetChildDeskID != "" && cs.TargetChildDeskID != author {
				getAgg(cs.TargetChildDeskID).castCount++
			}
			recentCasts = append(recentCasts, cs)
			continue
		}

		if ev.Envelope.Stroke != StrokeForecast {
			continue
		}
		if !IsNewsroomFront(author) && !IsNewsroomBeat(author) && !IsNewsroomOffbeats(author) && !IsNewsroomStory(author) {
			continue
		}
		agg := getAgg(author)
		st, settled := snap.Settlements[id]
		if !settled && supersederOf(snap, id) == "" {
			agg.activeForecasts++
		}
		// Compute self-vs-external diff from pre-indexed scoresByForecast.
		if scores := idx.scoresByForecast[id]; len(scores) > 0 {
			var selfSum, selfW, extSum, extW float64
			var selfN, extN int
			for _, sev := range scores {
				sc := sev.Payload.Score
				w := sc.Weight
				if w <= 0 {
					w = 1.0
				}
				if sc.Direction == ScoreSelf {
					selfSum += sc.Value * w
					selfW += w
					selfN++
				} else if sc.Direction.IsExternal() {
					if IsNewsroomFront(author) {
						if err := isAllowedFrontTeacher(snap, sev.Envelope.AuthorEntityID, sc.Direction, sc.Notes, sev.Envelope.TopicTags); err != nil {
							continue
						}
					}
					extSum += sc.Value * w
					extW += w
					extN++
				}
			}
			if selfN > 0 && extN > 0 && selfW > 0 && extW > 0 {
				agg.diffSum += (selfSum / selfW) - (extSum / extW)
				agg.diffCount++
			}
		}
		if settled && ev.Payload != nil && ev.Payload.Claim != nil {
			y := 0.0
			if st.Verdict == VerdictMet {
				y = 1.0
				agg.metCount++
			}
			agg.outcomes = append(agg.outcomes, y)
			d := ev.Payload.Claim.Probability - y
			agg.brierSum += d * d
			agg.settledCount++
		}
	}

	buildCal := func(deskID string) (DeskCalibration, int, int) {
		cal := DeskCalibration{DeskEntityID: deskID}
		agg, ok := aggByDesk[deskID]
		if !ok {
			return cal, 0, 0
		}
		cal.SettledCount = agg.settledCount
		cal.MetCount = agg.metCount
		cal.DiffCount = agg.diffCount
		if agg.diffCount > 0 {
			cal.MeanSelfExtDiff = agg.diffSum / float64(agg.diffCount)
		}
		if agg.settledCount > 0 {
			cal.BaseRate = float64(agg.metCount) / float64(agg.settledCount)
			cal.MeanBrier = agg.brierSum / float64(agg.settledCount)
			var baseSum float64
			for _, y := range agg.outcomes {
				d := cal.BaseRate - y
				baseSum += d * d
			}
			cal.BaseRateBrier = baseSum / float64(agg.settledCount)
			cal.SkillOverBase = cal.BaseRateBrier - cal.MeanBrier
		}
		return cal, agg.activeForecasts, agg.castCount
	}

	buildStoryNode := func(storyID string) NewsroomNodeView {
		ent := snap.Entities[storyID]
		cal, activeFC, casts := buildCal(storyID)
		ownLessons, inheritedCount := idx.ownAndInheritedLessons(storyID)
		return NewsroomNodeView{
			EntityID:             storyID,
			Role:                 NewsroomRoleStory,
			Label:                ent.Label,
			Slug:                 NewsroomStoryDocID(storyID),
			ParentEntityID:       ent.ParentEntityID,
			OwnLessons:           ownLessons,
			InheritedLessonCount: inheritedCount,
			ActiveForecasts:      activeFC,
			Calibration:          cal,
			Trust:                idx.deskTrustEstimate(storyID, false),
			RecentCasts:          casts,
		}
	}

	visitedBeats := make(map[string]bool)
	var buildBeatNode func(beatID string) NewsroomNodeView
	buildBeatNode = func(beatID string) NewsroomNodeView {
		visitedBeats[beatID] = true
		ent := snap.Entities[beatID]
		cal, activeFC, casts := buildCal(beatID)
		ownLessons, inheritedCount := idx.ownAndInheritedLessons(beatID)
		node := NewsroomNodeView{
			EntityID:             beatID,
			Role:                 NewsroomRoleBeat,
			Label:                ent.Label,
			Slug:                 NewsroomBeatSlug(beatID),
			ParentEntityID:       ent.ParentEntityID,
			Emergent:             strings.EqualFold(ent.Metadata[NewsroomEmergentKey], "true"),
			Lifecycle:            idx.beatLifecycleFor(beatID),
			BeatOrigin:           beatOriginOfEntity(ent),
			FoldedStoryCount:     idx.beatFoldedStories[beatID],
			WakeEligible:         beatWakeEligiblePtr(idx.beatLifecycleFor(beatID)),
			TopicEntities:        mapKeysSorted(idx.beatTopicEntities[beatID]),
			TopicTags:            mapKeysSorted(idx.beatTopicTags[beatID]),
			OwnLessons:           ownLessons,
			InheritedLessonCount: inheritedCount,
			ActiveForecasts:      activeFC,
			Calibration:          cal,
			Trust:                idx.deskTrustEstimate(beatID, false),
			RecentCasts:          casts,
		}
		view.TotalNodes++
		view.TotalBeats++
		for _, childBeatID := range idx.beatsByParent[beatID] {
			if visitedBeats[childBeatID] {
				continue
			}
			node.SubBeats = append(node.SubBeats, buildBeatNode(childBeatID))
		}
		for _, storyID := range idx.storiesByParent[beatID] {
			node.Stories = append(node.Stories, buildStoryNode(storyID))
			view.TotalNodes++
			view.TotalStories++
		}
		for _, storyID := range idx.beatFoldedStoryIDs[beatID] {
			node.FoldedStories = append(node.FoldedStories, buildStoryNode(storyID))
		}
		return node
	}

	_, hasFront := snap.Entities[NewsroomFrontEntityID]
	_, hasOffbeats := snap.Entities[NewsroomOffbeatsEntityID]
	view.Bootstrapped = hasFront && hasOffbeats

	if hasFront {
		ent := snap.Entities[NewsroomFrontEntityID]
		cal, activeFC, casts := buildCal(NewsroomFrontEntityID)
		ownLessons, inheritedCount := idx.ownAndInheritedLessons(NewsroomFrontEntityID)
		frontNode := NewsroomNodeView{
			EntityID:             NewsroomFrontEntityID,
			Role:                 NewsroomRoleFront,
			Label:                ent.Label,
			ParentEntityID:       ent.ParentEntityID,
			OwnLessons:           ownLessons,
			InheritedLessonCount: inheritedCount,
			ActiveForecasts:      activeFC,
			Calibration:          cal,
			Trust:                idx.frontTrustEstimate(),
			RecentCasts:          casts,
		}
		for _, beatID := range idx.beatsByParent[NewsroomFrontEntityID] {
			frontNode.FoldedStoryCount += idx.beatFoldedStories[beatID]
		}
		for _, storyID := range idx.beatFoldedStoryIDs[NewsroomFrontEntityID] {
			frontNode.FoldedStories = append(frontNode.FoldedStories, buildStoryNode(storyID))
		}
		view.Front = &frontNode
		view.TotalNodes++
	}

	// Build top-level beats under front, plus any beat whose parent wasn't front/visited.
	for _, beatID := range idx.beatsByParent[NewsroomFrontEntityID] {
		if !visitedBeats[beatID] {
			view.Beats = append(view.Beats, buildBeatNode(beatID))
		}
	}
	var extraBeats []string
	for id := range snap.Entities {
		if IsNewsroomBeat(id) && !visitedBeats[id] {
			extraBeats = append(extraBeats, id)
		}
	}
	sort.Strings(extraBeats)
	for _, beatID := range extraBeats {
		if !visitedBeats[beatID] {
			view.Beats = append(view.Beats, buildBeatNode(beatID))
		}
	}

	if hasOffbeats {
		ent := snap.Entities[NewsroomOffbeatsEntityID]
		cal, activeFC, casts := buildCal(NewsroomOffbeatsEntityID)
		ownLessons, inheritedCount := idx.ownAndInheritedLessons(NewsroomOffbeatsEntityID)
		offNode := NewsroomNodeView{
			EntityID:             NewsroomOffbeatsEntityID,
			Role:                 NewsroomRoleOffbeats,
			Label:                ent.Label,
			ParentEntityID:       ent.ParentEntityID,
			OwnLessons:           ownLessons,
			InheritedLessonCount: inheritedCount,
			ActiveForecasts:      activeFC,
			Calibration:          cal,
			Trust:                idx.deskTrustEstimate(NewsroomOffbeatsEntityID, false),
			RecentCasts:          casts,
		}
		view.TotalNodes++
		for _, storyID := range idx.storiesByParent[NewsroomOffbeatsEntityID] {
			offNode.Stories = append(offNode.Stories, buildStoryNode(storyID))
			view.TotalNodes++
			view.TotalStories++
		}
		view.Offbeats = &offNode
	}

	// Any story desk not parented under a beat or offbeats is listed in OrphanStories.
	var orphanIDs []string
	for parentID, storyIDs := range idx.storiesByParent {
		if IsNewsroomBeat(parentID) || IsNewsroomOffbeats(parentID) {
			continue
		}
		orphanIDs = append(orphanIDs, storyIDs...)
	}
	sort.Strings(orphanIDs)
	for _, storyID := range orphanIDs {
		view.OrphanStories = append(view.OrphanStories, buildStoryNode(storyID))
		view.TotalNodes++
		view.TotalStories++
	}

	// Sort recent casts newest-first and cap.
	sort.Slice(recentCasts, func(i, j int) bool {
		if !recentCasts[i].CreatedAt.Equal(recentCasts[j].CreatedAt) {
			return recentCasts[i].CreatedAt.After(recentCasts[j].CreatedAt)
		}
		return recentCasts[i].CastEventID < recentCasts[j].CastEventID
	})
	if len(recentCasts) > maxNewsroomRecentCasts {
		recentCasts = recentCasts[:maxNewsroomRecentCasts]
	}
	view.RecentSurpriseCasts = recentCasts

	// Pending emergent offbeat clusters using default Law L9 thresholds.
	view.PendingOffbeatClusters = detectEmergentBeatsIndexed(idx, DefaultEmergentMinEvents, DefaultEmergentMinOutlets)
	return view
}
