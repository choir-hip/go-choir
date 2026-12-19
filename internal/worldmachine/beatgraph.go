package worldmachine

import (
	"sort"
	"strings"
	"time"
)

// K15 Track 3a: Sparse dynamic hierarchical beat graph.
//
// A sparse seeded spine (for example ai -> ai/multi-agent-systems ->
// ai/multi-agent-systems/choir) is stored entirely as the existing
// desk:newsroom:beat:<slug> EntityDesk nodes with ParentEntityID lineage and
// metadata (beat_origin, seed_ref, topic_entities, topic_tags). No parallel
// graph tables or object kinds are added.
//
// Routing is a pure read-only deterministic walk over the subtree topic union:
// ResolveBeat descends from front through the child whose subtree matches at
// each level and returns the deepest non-dormant matching beat (or the nearest
// non-dormant ancestor when the deepest match is dormant, or offbeats when no
// beat matches). It never creates sibling beats and uses no model.
//
// Beat lifecycle is a pure derived view over append-once events:
//   - With no lifecycle event, a beat derives as seed when its subtree has no
//     stories, forecasts or promotion events, and active otherwise.
//   - With lifecycle events (ClaimSpec.TargetKind NewsroomBeatLifecycleTargetKind
//     and tags beat:<slug> + lifecycle:<state>), the latest by (CreatedAt, ID)
//     wins. Slice 3a writes no lifecycle events; the reader is ready for 3b.

// BeatOrigin identifies how a beat node came to exist. It is stamped into
// Entity.Metadata at creation only (beat_origin) because entities are
// append-once.
type BeatOrigin string

const (
	BeatOriginOwnerSeed BeatOrigin = "owner_seed"
	BeatOriginOrgSeed   BeatOrigin = "org_seed"
	BeatOriginEmergent  BeatOrigin = "emergent"
)

// Valid reports whether o is one of the closed BeatOrigin values.
func (o BeatOrigin) Valid() bool {
	switch o {
	case BeatOriginOwnerSeed, BeatOriginOrgSeed, BeatOriginEmergent:
		return true
	default:
		return false
	}
}

// BeatLifecycleState is the pure derived lifecycle state of a beat.
type BeatLifecycleState string

const (
	BeatLifecycleSeed    BeatLifecycleState = "seed"
	BeatLifecycleActive  BeatLifecycleState = "active"
	BeatLifecycleDormant BeatLifecycleState = "dormant"
)

// BeatLifecycleState.Valid reports whether s is one of the closed lifecycle values.
func (s BeatLifecycleState) Valid() bool {
	switch s {
	case BeatLifecycleSeed, BeatLifecycleActive, BeatLifecycleDormant:
		return true
	default:
		return false
	}
}

// beatLifecycleRecord is the latest lifecycle event observed for one beat.
type beatLifecycleRecord struct {
	state     BeatLifecycleState
	createdAt time.Time
	eventID   string
}

// beatTopicSet is a union of topic entity IDs and topic tags.
type beatTopicSet struct {
	entities map[string]struct{}
	tags     map[string]struct{}
}

// NewsroomBeatLifecycleEventID returns a deterministic ID for a beat lifecycle
// event keyed by beat, state and window bucket (prepares for slice 3b).
func NewsroomBeatLifecycleEventID(beatID string, state BeatLifecycleState, windowBucket string) string {
	norm := canonicalNewsroomDeskID(beatID)
	key := norm + "|" + string(state) + "|" + strings.TrimSpace(windowBucket)
	return "wm:newsroom:lifecycle:" + captureShortHash(key)
}

// BeatLifecycle returns the pure derived lifecycle state for beatID from snap.
// It is read-only (Law L1/L5) and never writes or resumes work.
func BeatLifecycle(snap *Snapshot, beatID string) BeatLifecycleState {
	if snap == nil {
		return ""
	}
	canon := canonicalNewsroomDeskID(beatID)
	if !IsNewsroomBeat(canon) {
		return ""
	}
	idx := buildNewsroomIndex(snap)
	return idx.beatLifecycleFor(canon)
}

// beatLifecycleFor returns the precomputed lifecycle state for canon.
func (idx *newsroomIndex) beatLifecycleFor(beatID string) BeatLifecycleState {
	if idx == nil {
		return BeatLifecycleSeed
	}
	if state, ok := idx.beatLifecycle[beatID]; ok && state != "" {
		return state
	}
	if rec, ok := idx.beatLifecycleLatest[beatID]; ok && rec.state != "" {
		return rec.state
	}
	if idx.beatSubtreeStories[beatID] > 0 || idx.beatSubtreeForecasts[beatID] > 0 || idx.beatSubtreePromotion[beatID] {
		return BeatLifecycleActive
	}
	return BeatLifecycleSeed
}

// buildBeatGraphIndex computes the bottom-up subtree topic unions, lifecycle
// states, and folded story counts for every newsroom beat in the snapshot.
func (idx *newsroomIndex) buildBeatGraphIndex() {
	if idx == nil || idx.snap == nil {
		return
	}
	idx.subtreeTopics = make(map[string]beatTopicSet)
	idx.beatLifecycleLatest = make(map[string]beatLifecycleRecord)
	idx.beatLifecycle = make(map[string]BeatLifecycleState)
	idx.beatSubtreeStories = make(map[string]int)
	idx.beatSubtreeForecasts = make(map[string]int)
	idx.beatSubtreePromotion = make(map[string]bool)
	idx.beatFoldedStories = make(map[string]int)

	beatIDs := make([]string, 0)
	for id := range idx.snap.Entities {
		if IsNewsroomBeat(id) {
			beatIDs = append(beatIDs, id)
		}
	}
	sort.Strings(beatIDs)

	// 1. Bottom-up subtreeTopics[beatID]: union of own topics/tags and all
	//    descendants' topics/tags. Cycle-guarded against malformed parent links.
	topicState := make(map[string]uint8, len(beatIDs))
	var computeSubtreeTopics func(string) beatTopicSet
	computeSubtreeTopics = func(beatID string) beatTopicSet {
		switch topicState[beatID] {
		case 2:
			return idx.subtreeTopics[beatID]
		case 1:
			return beatTopicSet{entities: map[string]struct{}{}, tags: map[string]struct{}{}}
		}
		topicState[beatID] = 1
		set := beatTopicSet{
			entities: make(map[string]struct{}),
			tags:     make(map[string]struct{}),
		}
		for e := range idx.beatTopicEntities[beatID] {
			set.entities[e] = struct{}{}
		}
		for t := range idx.beatTopicTags[beatID] {
			set.tags[t] = struct{}{}
		}
		for _, childID := range idx.beatsByParent[beatID] {
			childSet := computeSubtreeTopics(childID)
			for e := range childSet.entities {
				set.entities[e] = struct{}{}
			}
			for t := range childSet.tags {
				set.tags[t] = struct{}{}
			}
		}
		topicState[beatID] = 2
		idx.subtreeTopics[beatID] = set
		return set
	}
	for _, beatID := range beatIDs {
		computeSubtreeTopics(beatID)
	}

	// 2. Scan events once for lifecycle events, promotion events and beat
	//    forecasts. Owner-private and compression events are excluded.
	directPromotion := make(map[string]bool)
	directForecast := make(map[string]int)
	for _, ev := range idx.snap.Events {
		if IsOwnerPrivateEvent(ev) || IsCaptureCompressionEvent(ev) {
			continue
		}
		if beatID, state, ok := parseBeatLifecycleEvent(ev); ok {
			prev := idx.beatLifecycleLatest[beatID]
			if prev.state == "" || ev.Envelope.CreatedAt.After(prev.createdAt) ||
				(ev.Envelope.CreatedAt.Equal(prev.createdAt) && ev.Envelope.ID > prev.eventID) {
				idx.beatLifecycleLatest[beatID] = beatLifecycleRecord{
					state:     state,
					createdAt: ev.Envelope.CreatedAt,
					eventID:   ev.Envelope.ID,
				}
			}
			continue
		}
		if beatID := parseBeatPromotionEvent(ev); beatID != "" {
			directPromotion[beatID] = true
			continue
		}
		if ev.Envelope.Stroke == StrokeForecast && IsNewsroomBeat(ev.Envelope.AuthorEntityID) {
			author := canonicalNewsroomDeskID(ev.Envelope.AuthorEntityID)
			directForecast[author]++
		}
	}

	// 3. Bottom-up subtree aggregates for stories, forecasts and promotions.
	directStories := make(map[string]int, len(beatIDs))
	for _, beatID := range beatIDs {
		directStories[beatID] = len(idx.storiesByParent[beatID])
	}
	aggState := make(map[string]uint8, len(beatIDs))
	var computeAgg func(string)
	computeAgg = func(beatID string) {
		switch aggState[beatID] {
		case 1, 2:
			return
		}
		aggState[beatID] = 1
		stories := directStories[beatID]
		forecasts := directForecast[beatID]
		promoted := directPromotion[beatID]
		for _, childID := range idx.beatsByParent[beatID] {
			computeAgg(childID)
			stories += idx.beatSubtreeStories[childID]
			forecasts += idx.beatSubtreeForecasts[childID]
			if idx.beatSubtreePromotion[childID] {
				promoted = true
			}
		}
		aggState[beatID] = 2
		idx.beatSubtreeStories[beatID] = stories
		idx.beatSubtreeForecasts[beatID] = forecasts
		idx.beatSubtreePromotion[beatID] = promoted
	}
	for _, beatID := range beatIDs {
		computeAgg(beatID)
	}

	// 4. Derive lifecycle states.
	for _, beatID := range beatIDs {
		if rec, ok := idx.beatLifecycleLatest[beatID]; ok && rec.state != "" {
			idx.beatLifecycle[beatID] = rec.state
			continue
		}
		if idx.beatSubtreeStories[beatID] > 0 || idx.beatSubtreeForecasts[beatID] > 0 || idx.beatSubtreePromotion[beatID] {
			idx.beatLifecycle[beatID] = BeatLifecycleActive
		} else {
			idx.beatLifecycle[beatID] = BeatLifecycleSeed
		}
	}

	// 5. Folded story counts: stories attached under a dormant beat (including
	//    itself when dormant) belong to its subtree's folded count.
	foldedState := make(map[string]uint8, len(beatIDs))
	var computeFolded func(string) int
	computeFolded = func(beatID string) int {
		switch foldedState[beatID] {
		case 2:
			return idx.beatFoldedStories[beatID]
		case 1:
			return 0
		}
		foldedState[beatID] = 1
		n := 0
		if idx.beatLifecycle[beatID] == BeatLifecycleDormant {
			n += directStories[beatID]
		}
		for _, childID := range idx.beatsByParent[beatID] {
			n += computeFolded(childID)
		}
		foldedState[beatID] = 2
		idx.beatFoldedStories[beatID] = n
		return n
	}
	for _, beatID := range beatIDs {
		computeFolded(beatID)
	}
}

// parseBeatLifecycleEvent recognizes a beat lifecycle event and extracts its
// target beat and state.
func parseBeatLifecycleEvent(ev Event) (string, BeatLifecycleState, bool) {
	isLifecycle := ev.Payload != nil && ev.Payload.Claim != nil && ev.Payload.Claim.TargetKind == NewsroomBeatLifecycleTargetKind
	beatSlug := ""
	state := BeatLifecycleState("")
	for _, tag := range ev.Envelope.TopicTags {
		t := strings.ToLower(strings.TrimSpace(tag))
		switch {
		case t == NewsroomBeatLifecycleTag:
			isLifecycle = true
		case strings.HasPrefix(t, "beat:"):
			if slug, err := NormalizeBeatSlug(strings.TrimPrefix(t, "beat:")); err == nil {
				beatSlug = slug
			}
		case strings.HasPrefix(t, "lifecycle:"):
			state = BeatLifecycleState(strings.TrimPrefix(t, "lifecycle:"))
		}
	}
	if !isLifecycle || !state.Valid() {
		return "", "", false
	}
	beatID := ""
	if beatSlug != "" {
		beatID = NewsroomBeatPrefix + beatSlug
	} else {
		author := canonicalNewsroomDeskID(ev.Envelope.AuthorEntityID)
		for _, e := range ev.Envelope.JoinedEntities {
			cand := canonicalNewsroomDeskID(e)
			if IsNewsroomBeat(cand) && cand != author {
				beatID = cand
				break
			}
		}
	}
	if beatID == "" {
		return "", "", false
	}
	return beatID, state, true
}

// parseBeatPromotionEvent returns the promoted beat entity ID for a beat
// promotion audit event, or empty if ev is not one.
func parseBeatPromotionEvent(ev Event) string {
	isPromotion := ev.Payload != nil && ev.Payload.Claim != nil && ev.Payload.Claim.TargetKind == NewsroomBeatPromotionTargetKind
	beatSlug := ""
	for _, tag := range ev.Envelope.TopicTags {
		t := strings.ToLower(strings.TrimSpace(tag))
		switch {
		case t == NewsroomBeatPromotionTag:
			isPromotion = true
		case strings.HasPrefix(t, "beat:"):
			if slug, err := NormalizeBeatSlug(strings.TrimPrefix(t, "beat:")); err == nil {
				beatSlug = slug
			}
		}
	}
	if !isPromotion {
		return ""
	}
	if beatSlug != "" {
		return NewsroomBeatPrefix + beatSlug
	}
	author := canonicalNewsroomDeskID(ev.Envelope.AuthorEntityID)
	for _, e := range ev.Envelope.JoinedEntities {
		cand := canonicalNewsroomDeskID(e)
		if IsNewsroomBeat(cand) && cand != author {
			return cand
		}
	}
	return ""
}

// ResolveBeat is a pure deterministic read-only router over the sparse beat
// graph. It descends from desk:newsroom:front picking at each level the child
// whose subtreeTopics matches with the same tie order as matchChildBeat
// (entity matches, then tag matches, then ID), stopping when no child's
// subtree matches. It returns the deepest matching non-dormant beat; if the
// deepest match is dormant it returns its nearest non-dormant beat ancestor,
// and if no live beat matches (or no beat matches at all) it returns
// desk:newsroom:offbeats with an empty slug path. It never mutates idx or
// creates beats.
func ResolveBeat(idx *newsroomIndex, entities, tags []string) (beatID, slugPath string) {
	if idx == nil || idx.snap == nil {
		return NewsroomOffbeatsEntityID, ""
	}
	ents := normalizeIDs(entities)
	normTags := normalizeLowerTags(tags)
	deepest := idx.matchDeepestBeatSubtree(NewsroomFrontEntityID, ents, normTags)
	if deepest == "" {
		return NewsroomOffbeatsEntityID, ""
	}
	live := idx.nearestLiveBeat(deepest)
	if live == "" {
		return NewsroomOffbeatsEntityID, ""
	}
	return live, NewsroomBeatSlug(live)
}

// ResolveBeatForSnapshot is the snapshot-taking wrapper around ResolveBeat for
// callers outside the worldmachine package.
func ResolveBeatForSnapshot(snap *Snapshot, entities, tags []string) (beatID, slugPath string) {
	if snap == nil {
		return NewsroomOffbeatsEntityID, ""
	}
	return ResolveBeat(buildNewsroomIndex(snap), entities, tags)
}

// matchDeepestBeatSubtree descends from parentID to the deepest child whose
// subtree topics match entities/tags.
func (idx *newsroomIndex) matchDeepestBeatSubtree(parentID string, entities, tags []string) string {
	parent := parentID
	deepest := ""
	visited := map[string]bool{parent: true}
	for {
		child := idx.matchChildBeatSubtree(parent, entities, tags)
		if child == "" || visited[child] {
			break
		}
		visited[child] = true
		deepest = child
		parent = child
	}
	return deepest
}

// matchChildBeatSubtree picks the best matching direct child of parentID using
// the child's entire subtree topic union. Tie order matches matchChildBeat:
// entity matches, then tag matches, then lexicographically smallest beat ID.
func (idx *newsroomIndex) matchChildBeatSubtree(parentID string, entities, tags []string) string {
	children := idx.beatsByParent[parentID]
	if len(children) == 0 {
		return ""
	}
	bestID := ""
	bestEntMatches := 0
	bestTagMatches := 0
	for _, beatID := range children {
		set := idx.subtreeTopics[beatID]
		entMatches := 0
		for _, e := range entities {
			if _, ok := set.entities[e]; ok {
				entMatches++
			}
		}
		tagMatches := 0
		for _, t := range tags {
			if _, ok := set.tags[t]; ok {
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

// nearestLiveBeat walks up from beatID (inclusive) to the nearest beat whose
// derived lifecycle is not dormant. It returns "" when none exists.
func (idx *newsroomIndex) nearestLiveBeat(beatID string) string {
	cur := canonicalNewsroomDeskID(beatID)
	visited := map[string]bool{}
	for IsNewsroomBeat(cur) && !visited[cur] {
		visited[cur] = true
		if idx.beatLifecycleFor(cur) != BeatLifecycleDormant {
			return cur
		}
		parent := idx.beatParentID(cur)
		if !IsNewsroomBeat(parent) {
			break
		}
		cur = parent
	}
	return ""
}

// beatParentID returns the canonical parent entity ID of beatID, from the
// stored entity when present and from slug composition otherwise.
func (idx *newsroomIndex) beatParentID(beatID string) string {
	if idx != nil && idx.snap != nil {
		if ent, ok := idx.snap.Entities[beatID]; ok {
			if p := canonicalNewsroomDeskID(ent.ParentEntityID); p != "" {
				return p
			}
		}
	}
	return canonicalNewsroomDeskID(NewsroomBeatParentEntityID(beatID))
}

// beatChainBelow returns the beat IDs strictly below ancestorID down to
// beatID inclusive, ordered ancestor -> descendant.
func (idx *newsroomIndex) beatChainBelow(ancestorID, beatID string) []string {
	ancestorID = canonicalNewsroomDeskID(ancestorID)
	cur := canonicalNewsroomDeskID(beatID)
	if !IsNewsroomBeat(cur) || cur == ancestorID {
		return nil
	}
	var rev []string
	visited := map[string]bool{}
	for IsNewsroomBeat(cur) && !visited[cur] {
		visited[cur] = true
		rev = append(rev, cur)
		parent := idx.beatParentID(cur)
		if parent == ancestorID || !IsNewsroomBeat(parent) {
			break
		}
		cur = parent
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

func normalizeLowerTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	out := make([]string, 0, len(tags))
	for _, raw := range tags {
		t := strings.ToLower(strings.TrimSpace(raw))
		if t != "" {
			out = append(out, t)
		}
	}
	return normalizeIDs(out)
}

// beatOriginOfEntity derives a beat's origin from append-once metadata.
func beatOriginOfEntity(ent Entity) BeatOrigin {
	if raw := strings.TrimSpace(ent.Metadata[NewsroomBeatOriginKey]); raw != "" {
		origin := BeatOrigin(strings.ToLower(raw))
		if origin.Valid() {
			return origin
		}
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(ent.Metadata[NewsroomEmergentKey]), "true") {
		return BeatOriginEmergent
	}
	return ""
}
