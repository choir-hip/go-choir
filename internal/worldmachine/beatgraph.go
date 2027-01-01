package worldmachine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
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
//     wins, but only when authored by a legitimate newsroom desk: the front or
//     an ancestor beat of the target (never the beat itself, a sibling, a
//     story or any non-newsroom entity).
//
// K15 slice 3b adds the writers and the sweep over that view:
//   - RecordBeatLifecycle appends the seed|active|dormant events, authored by
//     the parent desk, append-once per (beat, state, window), carrying compact
//     split_evidence counts and no citation (a CiteSupports edge would
//     propagate L9 outlets).
//   - DetectBeatSplits proposes B/<slug(C)> children, PromoteBeatSplit writes
//     them (deferred, never dropped, while provider backoff is active) with an
//     active lifecycle event and a value forecast committed before the outcome.
//   - DetectDormantBeats and DetectRewarmBeats move beats between active and
//     dormant with hysteresis (k_low < k_high). Dormancy is a derived view:
//     nothing is deleted, stories stay put, ResolveBeat skips the beat, no
//     new ground forecast is accepted and WakeEligible is false.
//   - RunBeatLifecycleSweep is a pure scan of stored state (Law L6): it never
//     resumes crashed work and appends nothing it already appended.
//
// Initial thresholds are precommitted, not tuned (AGENTS "Precommit, then
// score"): claims 20261219T1200Z-k15-beat-split-thresholds-value-forecasts-meet
// (K, N, W, theta, theta_v, m, p, H) and
// 20261219T1201Z-k15-beat-fold-hysteresis-does-not-flap (k_low, k_high, T).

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
	if _, ok := snap.Entities[canon]; !ok {
		return ""
	}
	return beatLifecycleIndexFor(snap).stateFor(canon)
}

// BeatLifecycles returns, for every newsroom beat ID in snap, what
// BeatLifecycle returns for it, from at most one index lookup. As there, an ID
// that is not in canonical form is answered by its canonical entity, and is ""
// when snap has none. The map is the caller's own.
func BeatLifecycles(snap *Snapshot) map[string]BeatLifecycleState {
	out := make(map[string]BeatLifecycleState)
	if snap == nil {
		return out
	}
	var idx *beatLifecycleIndex
	for id := range snap.Entities {
		if !IsNewsroomBeat(id) {
			continue
		}
		canon := canonicalNewsroomDeskID(id)
		if _, ok := snap.Entities[canon]; !ok || !IsNewsroomBeat(canon) {
			out[id] = ""
			continue
		}
		if idx == nil {
			idx = beatLifecycleIndexFor(snap)
		}
		out[id] = idx.stateFor(canon)
	}
	return out
}

// beatLifecycleIndex is the lifecycle state of every beat in a snapshot. It is
// read-only once built: a cached snapshot shares it among concurrent readers.
type beatLifecycleIndex struct {
	states map[string]BeatLifecycleState
	latest map[string]beatLifecycleRecord // latest legitimate lifecycle event
}

// stateFor answers for a canonical beat ID that has an entity.
func (l *beatLifecycleIndex) stateFor(canon string) BeatLifecycleState {
	if state, ok := l.states[canon]; ok {
		return state
	}
	return BeatLifecycleSeed
}

// beatLifecycleIndexFor returns snap's cached lifecycle index, or builds one
// for a snapshot that has no derived cache.
func beatLifecycleIndexFor(snap *Snapshot) *beatLifecycleIndex {
	if d := snap.derivedFor(); d != nil {
		return d.getBeatLifecycle(snap)
	}
	return computeBeatLifecycleIndex(snap)
}

// computeBeatLifecycleIndex derives lifecycle states from beat and story
// entities and the lifecycle, promotion and beat forecast events, through the
// same code as buildBeatGraphIndex. A write to anything else it reads must
// set invBeatLifecycle (see beatLifecycleEvent and snapshotOp.beatEntity).
func computeBeatLifecycleIndex(snap *Snapshot) *beatLifecycleIndex {
	idx := &newsroomIndex{
		snap:            snap,
		beatsByParent:   make(map[string][]string),
		storiesByParent: make(map[string][]string),
	}
	var beatIDs []string
	for id, ent := range snap.Entities {
		switch {
		case IsNewsroomBeat(id):
			parent := newsroomBeatParentKey(id, ent)
			idx.beatsByParent[parent] = append(idx.beatsByParent[parent], id)
			beatIDs = append(beatIDs, id)
		case IsNewsroomStory(id):
			parent := strings.TrimSpace(ent.ParentEntityID)
			idx.storiesByParent[parent] = append(idx.storiesByParent[parent], id)
		}
	}
	for p := range idx.beatsByParent {
		sort.Strings(idx.beatsByParent[p])
	}
	sort.Strings(beatIDs)
	idx.deriveBeatLifecycles(beatIDs)
	return &beatLifecycleIndex{states: idx.beatLifecycle, latest: idx.beatLifecycleLatest}
}

// beatLifecycleEvent reports whether writing or removing ev can change a beat
// lifecycle state.
func beatLifecycleEvent(ev Event) bool {
	if _, _, ok := parseBeatLifecycleEvent(ev); ok {
		return true
	}
	if parseBeatPromotionEvent(ev) != "" {
		return true
	}
	return ev.Envelope.Stroke == StrokeForecast && IsNewsroomBeat(ev.Envelope.AuthorEntityID)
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
	idx.beatFoldedStories = make(map[string]int)
	idx.beatFoldedStoryIDs = make(map[string][]string)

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

	// 2-4. Lifecycle records, subtree aggregates and lifecycle states.
	idx.deriveBeatLifecycles(beatIDs)
	directStories := make(map[string]int, len(beatIDs))
	for _, beatID := range beatIDs {
		directStories[beatID] = len(idx.storiesByParent[beatID])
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

	// 6. Folded story IDs: each dormant beat's own stories are listed under its
	//    nearest live ancestor (or the front). Stories never move.
	for _, beatID := range beatIDs {
		if idx.beatLifecycle[beatID] != BeatLifecycleDormant || len(idx.storiesByParent[beatID]) == 0 {
			continue
		}
		target := idx.beatParentID(beatID)
		visited := map[string]bool{beatID: true}
		for IsNewsroomBeat(target) && idx.beatLifecycle[target] == BeatLifecycleDormant && !visited[target] {
			visited[target] = true
			target = idx.beatParentID(target)
		}
		if target == "" {
			target = NewsroomFrontEntityID
		}
		idx.beatFoldedStoryIDs[target] = append(idx.beatFoldedStoryIDs[target], idx.storiesByParent[beatID]...)
	}
	for target := range idx.beatFoldedStoryIDs {
		sort.Strings(idx.beatFoldedStoryIDs[target])
	}
}

// deriveBeatLifecycles fills the lifecycle records, subtree aggregates and
// states of beatIDs (sorted) from snap, beatsByParent and storiesByParent.
func (idx *newsroomIndex) deriveBeatLifecycles(beatIDs []string) {
	idx.beatLifecycleLatest = make(map[string]beatLifecycleRecord)
	idx.beatLifecycle = make(map[string]BeatLifecycleState)
	idx.beatSubtreeStories = make(map[string]int)
	idx.beatSubtreeForecasts = make(map[string]int)
	idx.beatSubtreePromotion = make(map[string]bool)

	// 2. Scan events once for lifecycle events, promotion events and beat
	//    forecasts. Owner-private and compression events are excluded.
	directPromotion := make(map[string]bool)
	directForecast := make(map[string]int)
	for _, ev := range idx.snap.Events {
		if IsOwnerPrivateEvent(ev) || IsCaptureCompressionEvent(ev) {
			continue
		}
		if beatID, state, ok := parseBeatLifecycleEvent(ev); ok {
			// Forged lifecycle events (wrong author, non-outcome, unknown
			// beat) are ignored outright and never read as anything else.
			if !idx.structuralAuthorLegit(ev, beatID) {
				continue
			}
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
			if idx.structuralAuthorLegit(ev, beatID) {
				directPromotion[beatID] = true
			}
			continue
		}
		if ev.Envelope.Stroke == StrokeForecast && IsNewsroomBeat(ev.Envelope.AuthorEntityID) && !IsBeatValueForecastEvent(ev) {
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
}

// beatWakeEligiblePtr is the derived capacity_budget view: a beat has
// wake-eligible work unless it is dormant. It is never a call quota.
func beatWakeEligiblePtr(state BeatLifecycleState) *bool {
	v := state != BeatLifecycleDormant
	return &v
}

// BeatWakeEligible reports whether beatID may be given new wake work: true for
// seed and active beats, false for dormant ones and unknown beats.
func BeatWakeEligible(snap *Snapshot, beatID string) bool {
	state := BeatLifecycle(snap, beatID)
	return state != "" && state != BeatLifecycleDormant
}

// structuralAuthorLegit reports whether a lifecycle or promotion event may
// speak for beatID: it must be an outcome event authored by the front or by a
// strict ancestor beat of beatID, and the beat must exist. Anything else
// (non-newsroom authors, story desks, the beat itself, siblings) is forged.
func (idx *newsroomIndex) structuralAuthorLegit(ev Event, beatID string) bool {
	if idx == nil || idx.snap == nil || ev.Envelope.Stroke != StrokeOutcome {
		return false
	}
	beatID = canonicalNewsroomDeskID(beatID)
	author := canonicalNewsroomDeskID(ev.Envelope.AuthorEntityID)
	if !IsNewsroomBeat(beatID) || author == "" || author == beatID {
		return false
	}
	if _, ok := idx.snap.Entities[beatID]; !ok {
		return false
	}
	if ClassifyDeskEntityID(idx.snap, author) != AnonDeskClassNewsroom {
		return false
	}
	if author == NewsroomFrontEntityID {
		return true
	}
	if !IsNewsroomBeat(author) {
		return false
	}
	if _, ok := idx.snap.Entities[author]; !ok {
		return false
	}
	visited := map[string]bool{beatID: true}
	cur := idx.beatParentID(beatID)
	for IsNewsroomBeat(cur) && !visited[cur] {
		if cur == author {
			return true
		}
		visited[cur] = true
		cur = idx.beatParentID(cur)
	}
	return false
}

// IsBeatStructuralEvent reports whether ev is a beat lifecycle or beat
// promotion record. These are bookkeeping about the graph, not world claims:
// they are excluded from anonymous aggregates and retrievable predictions
// (alongside IsCaptureCompressionEvent) and are never forecasts, so they never
// enter Brier or prominence scoring. It matches on markers only, so forged
// look-alikes are excluded too.
func IsBeatStructuralEvent(ev Event) bool {
	if ev.Payload != nil && ev.Payload.Claim != nil {
		switch ev.Payload.Claim.TargetKind {
		case NewsroomBeatLifecycleTargetKind, NewsroomBeatPromotionTargetKind:
			return true
		}
	}
	for _, tag := range ev.Envelope.TopicTags {
		switch strings.ToLower(strings.TrimSpace(tag)) {
		case NewsroomBeatLifecycleTag, NewsroomBeatPromotionTag:
			return true
		}
	}
	return false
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
	return ResolveBeat(buildRoutingIndex(snap), entities, tags)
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

// ---------------------------------------------------------------------------
// K15 slice 3b: lifecycle writers, split crystallization, dormant folding.
// ---------------------------------------------------------------------------

const (
	// NewsroomBeatValueTag and NewsroomBeatValueTargetKind mark the value
	// forecast a beat commits at seed, promotion and re-warm: "I will receive
	// >= m external arrivals and have a story with prominence >= p by horizon
	// H." It is a plain forecast settled by the Law L3 horizon sweep.
	NewsroomBeatValueTag        = "newsroom:beat_value"
	NewsroomBeatValueTargetKind = "newsroom_beat_value"

	beatValueMinArrivalsTagPrefix   = "value_m:"
	beatValueMinProminenceTagPrefix = "value_p:"

	// Initial thresholds (precommitted; see the claims cited in the file
	// header). They are parameters of detectors, not caps on live beats or on
	// model calls.
	DefaultBeatSplitMinEvents     = 5
	DefaultBeatSplitMinSources    = 4
	DefaultBeatWindowDays         = 7
	DefaultBeatSplitTheta         = 0.50
	DefaultBeatSplitThetaVector   = 0.55
	beatSplitMinVectors           = 3
	DefaultBeatKLow               = 2
	DefaultBeatKHigh              = 5
	DefaultBeatQuietWindows       = 4
	DefaultBeatValueMinArrivals   = 3
	DefaultBeatValueMinProminence = 0.25
	DefaultBeatValueHorizon       = 14 * 24 * time.Hour
	DefaultBeatValueProbability   = 0.60
	DefaultBeatSeedProbability    = 0.50

	// beatPromoteBucket is the window bucket of the one lifecycle event and
	// value forecast written when a split child is promoted, so a deferred
	// promotion retried in a later window still writes them exactly once.
	beatPromoteBucket = "promote"
	beatSeedBucket    = "seed"
)

// ErrBeatSplitDeferred is returned by PromoteBeatSplit, with nothing written,
// while the learned pacer reports provider backoff. The proposal is still
// derivable from stored state, so the split is deferred and never dropped.
var ErrBeatSplitDeferred = errors.New("worldmachine: beat split deferred while provider backoff is active")

// NewsroomBeatValueForecastEventID returns the deterministic ID of a beat's
// value forecast for one window bucket.
func NewsroomBeatValueForecastEventID(beatID, windowBucket string) string {
	key := canonicalNewsroomDeskID(beatID) + "|" + strings.TrimSpace(windowBucket)
	return "wm:newsroom:beatvalue:" + captureShortHash(key)
}

// beatWindowBucket names the window containing now: w<N> with N the count of
// whole windowDays since the Unix epoch.
func beatWindowBucket(now time.Time, windowDays int) string {
	if windowDays <= 0 {
		windowDays = DefaultBeatWindowDays
	}
	return "w" + strconv.FormatInt(now.UTC().Unix()/int64(windowDays*86400), 10)
}

// BeatSplitEvidence is the compact counts carried in a lifecycle event's
// summary ("split_evidence"). All fields are plain counts or 2-decimal shares;
// it names no source, outlet or story.
type BeatSplitEvidence struct {
	Events       int     `json:"events"`
	Sources      int     `json:"sources"`
	Outlets      int     `json:"outlets"`
	WindowDays   int     `json:"window_days"`
	TopShare     float64 `json:"top_share,omitempty"`
	Cosine       float64 `json:"cosine,omitempty"`
	Density      int     `json:"density,omitempty"`
	QuietWindows int     `json:"quiet_windows,omitempty"`
}

func (e BeatSplitEvidence) String() string {
	return fmt.Sprintf("ev=%d src=%d out=%d win=%dd share=%.2f cos=%.2f dens=%d quiet=%d",
		e.Events, e.Sources, e.Outlets, e.WindowDays, e.TopShare, e.Cosine, e.Density, e.QuietWindows)
}

// BeatLifecycleInput describes one lifecycle event to append.
type BeatLifecycleInput struct {
	BeatID       string
	State        BeatLifecycleState
	WindowBucket string
	Evidence     BeatSplitEvidence
	At           time.Time
}

// RecordBeatLifecycle appends the append-once lifecycle event for (beat, state,
// window bucket), authored by the beat's parent desk (its parent beat, or
// desk:newsroom:front for a top-level beat). It never writes a citation: a
// CiteSupports edge would propagate L9 outlets. Idempotent on the
// deterministic event ID.
func RecordBeatLifecycle(ctx context.Context, wm *Store, in BeatLifecycleInput) (Event, error) {
	if wm == nil {
		return Event{}, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	beatID := canonicalNewsroomDeskID(in.BeatID)
	if !IsNewsroomBeat(beatID) {
		return Event{}, fmt.Errorf("%w: %q is not a beat desk", ErrInvalidInput, in.BeatID)
	}
	if !in.State.Valid() {
		return Event{}, fmt.Errorf("%w: invalid beat lifecycle state %q", ErrInvalidInput, in.State)
	}
	bucket := strings.TrimSpace(in.WindowBucket)
	if bucket == "" {
		return Event{}, fmt.Errorf("%w: lifecycle window bucket is required", ErrInvalidInput)
	}
	snap, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return Event{}, err
	}
	defer release()
	ent, ok := snap.Entities[beatID]
	if !ok {
		return Event{}, fmt.Errorf("%w: beat %s is not registered", ErrInvalidInput, beatID)
	}
	parentID := canonicalNewsroomDeskID(ent.ParentEntityID)
	if parentID == "" {
		parentID = canonicalNewsroomDeskID(NewsroomBeatParentEntityID(beatID))
	}
	if !IsNewsroomParentDesk(parentID) {
		return Event{}, fmt.Errorf("%w: beat %s has no newsroom parent desk", ErrInvalidInput, beatID)
	}
	at := in.At.UTC()
	if in.At.IsZero() {
		at = time.Now().UTC()
	}
	summary := clipCaptureText(fmt.Sprintf("lifecycle=%s window=%s %s", in.State, bucket, in.Evidence.String()), maxNewsroomSummaryLen)
	ev := Event{
		Envelope: EventEnvelope{
			ID:               NewsroomBeatLifecycleEventID(beatID, in.State, bucket),
			AuthorEntityID:   parentID,
			Stroke:           StrokeOutcome,
			Tense:            TenseNowcast,
			BackingKind:      BackingClaim,
			InterventionMode: InterventionBaseline,
			CreatedAt:        at,
			JoinedEntities:   normalizeIDs([]string{parentID, beatID}),
			TopicTags: normalizeIDs([]string{
				NewsroomBeatLifecycleTag,
				"beat:" + NewsroomBeatSlug(beatID),
				"lifecycle:" + string(in.State),
			}),
		},
		Payload: &EventPayload{
			Claim: &ClaimSpec{
				Probability: 1.0,
				TargetKind:  NewsroomBeatLifecycleTargetKind,
				Summary:     summary,
			},
		},
	}
	release()
	if err := wm.Call(ctx, ev); err != nil && !errors.Is(err, ErrAlreadyExists) {
		return Event{}, err
	}
	return ev, nil
}

// BeatValueOptions are the terms of a beat's value forecast. The zero value
// means the precommitted defaults. A non-zero struct is taken as given except
// that unset MinArrivals, Horizon and Probability fall back to defaults, while
// MinProminence 0 waives the prominence leg.
type BeatValueOptions struct {
	MinArrivals   int
	MinProminence float64
	Horizon       time.Duration
	Probability   float64
}

func (o BeatValueOptions) normalized(defaultProbability float64) BeatValueOptions {
	if o == (BeatValueOptions{}) {
		return BeatValueOptions{
			MinArrivals:   DefaultBeatValueMinArrivals,
			MinProminence: DefaultBeatValueMinProminence,
			Horizon:       DefaultBeatValueHorizon,
			Probability:   defaultProbability,
		}
	}
	if o.MinArrivals <= 0 {
		o.MinArrivals = DefaultBeatValueMinArrivals
	}
	if o.Horizon <= 0 {
		o.Horizon = DefaultBeatValueHorizon
	}
	if o.Probability <= 0 {
		o.Probability = defaultProbability
	}
	if o.Probability > 0.99 {
		o.Probability = 0.99
	}
	if o.MinProminence < 0 {
		o.MinProminence = 0
	}
	return o
}

// BeatValueForecastInput describes one beat value forecast to commit.
type BeatValueForecastInput struct {
	BeatID       string
	WindowBucket string
	At           time.Time
	Options      BeatValueOptions
}

// IsBeatValueForecastEvent reports whether ev is a beat value forecast.
func IsBeatValueForecastEvent(ev Event) bool {
	if ev.Envelope.Stroke != StrokeForecast {
		return false
	}
	if ev.Payload != nil && ev.Payload.Claim != nil && ev.Payload.Claim.TargetKind == NewsroomBeatValueTargetKind {
		return true
	}
	for _, tag := range ev.Envelope.TopicTags {
		if tag == NewsroomBeatValueTag {
			return true
		}
	}
	return false
}

// RecordBeatValueForecast commits the beat's value forecast (Law L4: before
// the outcome). The beat authors it over its subtree's topic entities; it is
// settled by the horizon sweep through BeatValueCheck. Idempotent on the
// deterministic ID per (beat, window bucket).
func RecordBeatValueForecast(ctx context.Context, wm *Store, in BeatValueForecastInput) (Event, error) {
	if wm == nil {
		return Event{}, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	beatID := canonicalNewsroomDeskID(in.BeatID)
	if !IsNewsroomBeat(beatID) {
		return Event{}, fmt.Errorf("%w: %q is not a beat desk", ErrInvalidInput, in.BeatID)
	}
	bucket := strings.TrimSpace(in.WindowBucket)
	if bucket == "" {
		return Event{}, fmt.Errorf("%w: value forecast window bucket is required", ErrInvalidInput)
	}
	snap, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return Event{}, err
	}
	defer release()
	if _, ok := snap.Entities[beatID]; !ok {
		return Event{}, fmt.Errorf("%w: beat %s is not registered", ErrInvalidInput, beatID)
	}
	at := in.At.UTC()
	if in.At.IsZero() {
		at = time.Now().UTC()
	}
	opts := in.Options.normalized(DefaultBeatValueProbability)
	idx := buildRoutingIndex(snap)
	joined := []string{beatID}
	for e := range idx.subtreeTopics[beatID].entities {
		if isNewsroomTopicEntity(e) {
			joined = append(joined, e)
		}
	}
	sort.Strings(joined)
	horizon := at.Add(opts.Horizon)
	ev := Event{
		Envelope: EventEnvelope{
			ID:               NewsroomBeatValueForecastEventID(beatID, bucket),
			AuthorEntityID:   beatID,
			Stroke:           StrokeForecast,
			Tense:            TenseForecast,
			BackingKind:      BackingClaim,
			InterventionMode: InterventionBaseline,
			CreatedAt:        at,
			Horizon:          horizon,
			JoinedEntities:   normalizeIDs(joined),
			TopicTags: normalizeIDs([]string{
				NewsroomBeatValueTag,
				"beat:" + NewsroomBeatSlug(beatID),
				beatValueMinArrivalsTagPrefix + strconv.Itoa(opts.MinArrivals),
				beatValueMinProminenceTagPrefix + strconv.FormatFloat(opts.MinProminence, 'f', 2, 64),
			}),
		},
		Payload: &EventPayload{
			Claim: &ClaimSpec{
				Probability:  opts.Probability,
				Distribution: map[string]float64{"yes": opts.Probability, "no": 1 - opts.Probability},
				Horizon:      horizon,
				TargetKind:   NewsroomBeatValueTargetKind,
				Summary: clipCaptureText(fmt.Sprintf("beat %s receives >= %d external arrivals and a story with prominence >= %.2f by %s",
					NewsroomBeatSlug(beatID), opts.MinArrivals, opts.MinProminence, horizon.Format(time.RFC3339)), maxNewsroomSummaryLen),
			},
		},
	}
	release()
	if err := wm.Call(ctx, ev); err != nil && !errors.Is(err, ErrAlreadyExists) {
		return Event{}, err
	}
	return ev, nil
}

// BeatValueCheckResult is the pure verdict input for a beat value forecast.
type BeatValueCheckResult struct {
	ForecastID      string
	BeatID          string
	Arrivals        int
	MinArrivals     int
	BestProminence  float64
	MinProminence   float64
	LiveMet         bool
	WitnessSourceID string
	WitnessEventID  string
	Superseded      bool
}

func beatValueTerms(ev Event) (minArrivals int, minProminence float64) {
	minArrivals = 1
	for _, tag := range ev.Envelope.TopicTags {
		switch {
		case strings.HasPrefix(tag, beatValueMinArrivalsTagPrefix):
			if n, err := strconv.Atoi(strings.TrimPrefix(tag, beatValueMinArrivalsTagPrefix)); err == nil && n > 0 {
				minArrivals = n
			}
		case strings.HasPrefix(tag, beatValueMinProminenceTagPrefix):
			if f, err := strconv.ParseFloat(strings.TrimPrefix(tag, beatValueMinProminenceTagPrefix), 64); err == nil && f > 0 {
				minProminence = f
			}
		}
	}
	return minArrivals, minProminence
}

// BeatValueCheck evaluates a beat value forecast purely from snap: it is met
// when at least m distinct external, non-private sources arrived strictly after
// the forecast, inside its horizon, mentioning its topic entities, AND (when p
// > 0) some story under the beat's subtree has WM6 prominence >= p at now.
func BeatValueCheck(snap *Snapshot, forecastID string, now time.Time) (BeatValueCheckResult, error) {
	if snap == nil {
		return BeatValueCheckResult{}, fmt.Errorf("%w: nil snapshot", ErrInvalidInput)
	}
	fc, ok := snap.Events[forecastID]
	if !ok {
		return BeatValueCheckResult{}, fmt.Errorf("%w: forecast %s", ErrNotFound, forecastID)
	}
	if !IsBeatValueForecastEvent(fc) {
		return BeatValueCheckResult{}, fmt.Errorf("%w: %s is not a beat value forecast", ErrInvalidInput, forecastID)
	}
	res := BeatValueCheckResult{ForecastID: forecastID, BeatID: canonicalNewsroomDeskID(fc.Envelope.AuthorEntityID)}
	res.MinArrivals, res.MinProminence = beatValueTerms(fc)
	if supBy := supersederOf(snap, forecastID); supBy != "" {
		res.Superseded = true
	}
	var witness Source
	witnessEvent := ""
	srcIDs := make([]string, 0, len(snap.Backings))
	for srcID := range snap.Backings {
		srcIDs = append(srcIDs, srcID)
	}
	sort.Strings(srcIDs)
	for _, srcID := range srcIDs {
		src, ok := snap.Sources[srcID]
		if !ok || IsOwnerPrivateSource(src) || strings.TrimSpace(src.SourceDeskID) != "" {
			continue
		}
		if !sourceMatchesForecast(fc, src) {
			continue
		}
		res.Arrivals++
		if witnessEvent == "" || src.ArrivedAt.Before(witness.ArrivedAt) || (src.ArrivedAt.Equal(witness.ArrivedAt) && src.ID < witness.ID) {
			witness = src
			witnessEvent = snap.Backings[srcID].EventID
		}
	}
	if res.MinProminence > 0 {
		// Law L4: only prominence committed inside [fc.CreatedAt, horizon]
		// counts, evaluated no later than the horizon, so a delayed sweep can
		// neither credit pre-forecast prominence nor post-horizon prominence.
		wsnap, wnow := beatValueWindowSnapshot(snap, fc, now)
		idx := buildRoutingIndex(wsnap)
		for _, storyID := range idx.subtreeStoryIDs(res.BeatID) {
			if sc := StoryProminenceScore(wsnap, NewsroomStoryDocID(storyID), wnow); sc.HasProminence && sc.Score > res.BestProminence {
				res.BestProminence = sc.Score
			}
		}
	}
	res.LiveMet = res.Arrivals >= res.MinArrivals && (res.MinProminence <= 0 || res.BestProminence >= res.MinProminence)
	if res.LiveMet {
		res.WitnessSourceID = witness.ID
		res.WitnessEventID = witnessEvent
	}
	return res, nil
}

// beatValueWindowSnapshot returns a shallow copy of snap whose prominence
// events are limited to those created in [fc.CreatedAt, fc.EffectiveHorizon()]
// (supersessions by an excluded event are dropped so an in-window event is not
// hidden by a later out-of-window one), and the evaluation time clamped to the
// horizon. The input snapshot is never mutated.
func beatValueWindowSnapshot(snap *Snapshot, fc Event, now time.Time) (*Snapshot, time.Time) {
	start, horizon := fc.Envelope.CreatedAt, fc.EffectiveHorizon()
	out := *snap
	out.derived = nil
	out.Events = make(map[string]Event, len(snap.Events))
	for id, ev := range snap.Events {
		if IsProminenceEvent(ev) {
			at := ev.Envelope.CreatedAt
			if at.Before(start) || (!horizon.IsZero() && at.After(horizon)) {
				continue
			}
		}
		out.Events[id] = ev
	}
	out.Supersessions = make(map[string]string, len(snap.Supersessions))
	for target, by := range snap.Supersessions {
		if _, ok := out.Events[by]; ok {
			out.Supersessions[target] = by
		}
	}
	if !horizon.IsZero() && now.After(horizon) {
		now = horizon
	}
	return &out, now
}

// subtreeStoryIDs returns every story attached at or below beatID (including
// stories of dormant descendants, which stay where they are).
func (idx *newsroomIndex) subtreeStoryIDs(beatID string) []string {
	var out []string
	visited := map[string]bool{}
	var walk func(string)
	walk = func(id string) {
		if visited[id] {
			return
		}
		visited[id] = true
		out = append(out, idx.storiesByParent[id]...)
		for _, child := range idx.beatsByParent[id] {
			walk(child)
		}
	}
	walk(canonicalNewsroomDeskID(beatID))
	sort.Strings(out)
	return out
}

// RecordBeatSeed records the initial seed lifecycle event and the initial value
// forecast of a freshly seeded beat. It is idempotent and writes nothing for a
// beat that already carries a lifecycle event or any activity, so re-seeding an
// active beat can never demote it.
func RecordBeatSeed(ctx context.Context, wm *Store, beatID string, at time.Time) error {
	if wm == nil {
		return fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	beatID = canonicalNewsroomDeskID(beatID)
	snap, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return err
	}
	defer release()
	if _, ok := snap.Entities[beatID]; !ok || !IsNewsroomBeat(beatID) {
		return fmt.Errorf("%w: beat %s is not registered", ErrInvalidInput, beatID)
	}
	idx := beatLifecycleIndexFor(snap)
	if rec, ok := idx.latest[beatID]; ok && rec.state != "" {
		return nil
	}
	if idx.stateFor(beatID) != BeatLifecycleSeed {
		return nil
	}
	release()
	if _, err := RecordBeatLifecycle(ctx, wm, BeatLifecycleInput{BeatID: beatID, State: BeatLifecycleSeed, WindowBucket: beatSeedBucket, At: at}); err != nil {
		return err
	}
	_, err = RecordBeatValueForecast(ctx, wm, BeatValueForecastInput{
		BeatID: beatID, WindowBucket: beatSeedBucket, At: at,
		Options: BeatValueOptions{
			MinArrivals: DefaultBeatValueMinArrivals, MinProminence: DefaultBeatValueMinProminence,
			Horizon: DefaultBeatValueHorizon, Probability: DefaultBeatSeedProbability,
		},
	})
	return err
}

// ---- arrivals ----

type beatArrival struct {
	src      Source
	entities []string // topic entities the arrival mentions
	outlet   string   // sanitized external publisher, "" when none
	eventID  string   // backing event, or the source ID when unbacked
}

// externalArrivals returns the non-private, internal-desk-free sources that
// arrived in (from, to], in deterministic ID order.
func (idx *newsroomIndex) externalArrivals(from, to time.Time) []beatArrival {
	snap := idx.snap
	ids := make([]string, 0, len(snap.Sources))
	for id := range snap.Sources {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []beatArrival
	for _, id := range ids {
		src := snap.Sources[id]
		if IsOwnerPrivateSource(src) || strings.TrimSpace(src.SourceDeskID) != "" {
			continue
		}
		if !src.ArrivedAt.After(from) || src.ArrivedAt.After(to) {
			continue
		}
		var ents []string
		for _, m := range src.Mentions {
			if isNewsroomTopicEntity(m) {
				ents = append(ents, m)
			}
		}
		ents = normalizeIDs(ents)
		if len(ents) == 0 {
			continue
		}
		evID := id
		if b, ok := snap.Backings[id]; ok && strings.TrimSpace(b.EventID) != "" {
			evID = b.EventID
		}
		out = append(out, beatArrival{src: src, entities: ents, outlet: sanitizeExternalPublisher(src.OriginPublisher), eventID: evID})
	}
	return out
}

func (idx *newsroomIndex) beatDepth(beatID string) int {
	return strings.Count(NewsroomBeatSlug(beatID), "/") + 1
}

// ---- split detection ----

// BeatSplitOptions are the detector thresholds. Zero fields take the
// precommitted defaults. MinOutlets is floored to the Law L9 minimum.
type BeatSplitOptions struct {
	MinEvents   int
	MinSources  int
	WindowDays  int
	MinOutlets  int
	Theta       float64
	ThetaVector float64
}

func (o BeatSplitOptions) normalized() BeatSplitOptions {
	if o.MinEvents <= 0 {
		o.MinEvents = DefaultBeatSplitMinEvents
	}
	if o.MinSources <= 0 {
		o.MinSources = DefaultBeatSplitMinSources
	}
	if o.WindowDays <= 0 {
		o.WindowDays = DefaultBeatWindowDays
	}
	if o.MinOutlets < CorroborationMinOutlets {
		o.MinOutlets = CorroborationMinOutlets
	}
	if o.Theta <= 0 {
		o.Theta = DefaultBeatSplitTheta
	}
	if o.ThetaVector <= 0 {
		o.ThetaVector = DefaultBeatSplitThetaVector
	}
	return o
}

// BeatSplitProposal is a pure proposal for a new child beat. Detecting it
// writes nothing.
type BeatSplitProposal struct {
	EmergentBeatProposal
	Evidence     BeatSplitEvidence `json:"evidence"`
	WindowBucket string            `json:"window_bucket"`
}

// DetectBeatSplits generalizes emergent-beat detection. It clusters the
// external arrivals of the last WindowDays whose terminal node (ResolveBeat) is
// any live beat B, or offbeats, and whose unowned entity cluster C belongs to
// none of B's children, and proposes the child B/<slug(C)> only when
// density (>= K events from >= N sources), independence (>= 2 distinct
// sanitized external outlets, the Law L9 floor), coherence (top-1 share >=
// theta or mean pairwise cosine >= theta_v) and depth (<= 4) all hold. It is a
// pure read: ResolveBeat never creates siblings, and neither does this.
func DetectBeatSplits(snap *Snapshot, now time.Time, opts BeatSplitOptions) []BeatSplitProposal {
	if snap == nil {
		return nil
	}
	return detectBeatSplitsIndexed(buildRoutingIndex(snap), now, opts)
}

func detectBeatSplitsIndexed(idx *newsroomIndex, now time.Time, opts BeatSplitOptions) []BeatSplitProposal {
	opts = opts.normalized()
	now = now.UTC()
	window := time.Duration(opts.WindowDays) * 24 * time.Hour
	arrivals := idx.externalArrivals(now.Add(-window), now)

	type residueArrival struct {
		a        beatArrival
		unowned  []string
		terminal string
	}
	byTerminal := make(map[string][]residueArrival)
	for _, a := range arrivals {
		if a.outlet == "" {
			continue // not independent external evidence (aggregator, Choir-owned, unknown)
		}
		terminal, _ := ResolveBeat(idx, a.entities, nil)
		var unowned []string
		for _, e := range a.entities {
			if !idx.ownedByAnyBeat[e] {
				unowned = append(unowned, e)
			}
		}
		if len(unowned) == 0 {
			continue
		}
		byTerminal[terminal] = append(byTerminal[terminal], residueArrival{a: a, unowned: unowned, terminal: terminal})
	}

	terminals := make([]string, 0, len(byTerminal))
	for t := range byTerminal {
		terminals = append(terminals, t)
	}
	sort.Strings(terminals)

	type cand struct {
		prop BeatSplitProposal
		sig  string
	}
	var cands []cand
	for _, terminal := range terminals {
		residue := byTerminal[terminal]
		parentID := NewsroomFrontEntityID
		parentSlug := ""
		if IsNewsroomBeat(terminal) {
			parentID = terminal
			parentSlug = NewsroomBeatSlug(terminal)
		}
		buckets := make(map[string][]int)
		for i, r := range residue {
			for _, e := range r.unowned {
				buckets[e] = append(buckets[e], i)
			}
		}
		anchors := make([]string, 0, len(buckets))
		for e := range buckets {
			anchors = append(anchors, e)
		}
		sort.Strings(anchors)
		for _, anchor := range anchors {
			members := buckets[anchor]
			backingSet := map[string]struct{}{}
			arrivalSet := map[string]struct{}{}
			docSet := map[string]struct{}{}
			outletSet := map[string]struct{}{}
			coCount := map[string]int{}
			var vectors [][]float64
			for _, i := range members {
				r := residue[i]
				backingSet[r.a.eventID] = struct{}{}
				arrivalSet[r.a.src.ID] = struct{}{}
				docSet[beatArrivalDocKey(r.a.src)] = struct{}{}
				outletSet[r.a.outlet] = struct{}{}
				for _, e := range r.unowned {
					coCount[e]++
				}
				if len(r.a.src.Vector) > 0 {
					vectors = append(vectors, r.a.src.Vector)
				}
			}
			// 1. Density: events are distinct arrivals; sources are distinct
			//    documents (the capture dedupe key), so one document ingested
			//    under several capture ids is one source.
			if len(arrivalSet) < opts.MinEvents || len(docSet) < opts.MinSources {
				continue
			}
			// 2. Independence (Law L9).
			if len(outletSet) < opts.MinOutlets {
				continue
			}
			// 3. Coherence.
			share := float64(len(members)) / float64(len(residue))
			cosine := 0.0
			if len(vectors) >= beatSplitMinVectors {
				cosine = meanPairwiseCosine(vectors)
			}
			if share < opts.Theta && !(len(vectors) >= beatSplitMinVectors && cosine >= opts.ThetaVector) {
				continue
			}
			// 4. Depth <= 4 and no collision with an existing beat.
			seg := topicEntityToSlug(anchor)
			if seg == "" {
				continue
			}
			slug := seg
			if parentSlug != "" {
				slug = parentSlug + "/" + seg
			}
			normSlug, err := NormalizeBeatSlug(slug)
			if err != nil {
				continue
			}
			if idx.beatClusterKeys[normSlug] || idx.beatClusterKeys[strings.ToLower(anchor)] {
				continue
			}
			proposedID := NewsroomBeatPrefix + normSlug
			if _, exists := idx.snap.Entities[proposedID]; exists {
				continue
			}
			topicEnts := []string{anchor}
			for co, n := range coCount {
				if co != anchor && n >= 2 {
					topicEnts = append(topicEnts, co)
				}
			}
			evIDs, srcIDs, outlets := mapKeysSorted(backingSet), mapKeysSorted(arrivalSet), mapKeysSorted(outletSet)
			cands = append(cands, cand{
				prop: BeatSplitProposal{
					EmergentBeatProposal: EmergentBeatProposal{
						ClusterKey:       normSlug,
						ProposedSlug:     normSlug,
						ProposedEntityID: proposedID,
						ParentDeskID:     parentID,
						Label:            strings.ReplaceAll(seg, "-", " "),
						TopicEntities:    normalizeIDs(topicEnts),
						EventIDs:         evIDs,
						SourceIDs:        srcIDs,
						DistinctOutlets:  outlets,
						EventCount:       len(srcIDs),
						OutletCount:      len(outlets),
					},
					Evidence: BeatSplitEvidence{
						Events: len(srcIDs), Sources: len(docSet), Outlets: len(outlets), WindowDays: opts.WindowDays,
						TopShare: math.Round(share*100) / 100, Cosine: math.Round(cosine*100) / 100,
					},
					WindowBucket: beatWindowBucket(now, opts.WindowDays),
				},
				sig: strings.Join(srcIDs, ","),
			})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i].prop, cands[j].prop
		if a.OutletCount != b.OutletCount {
			return a.OutletCount > b.OutletCount
		}
		if a.EventCount != b.EventCount {
			return a.EventCount > b.EventCount
		}
		return a.ProposedSlug < b.ProposedSlug
	})
	seen := map[string]bool{}
	var out []BeatSplitProposal
	for _, c := range cands {
		if seen[c.sig] {
			continue
		}
		seen[c.sig] = true
		out = append(out, c.prop)
	}
	return out
}

func beatArrivalDocKey(src Source) string {
	if h := strings.TrimSpace(src.Metadata["doc_hash"]); h != "" {
		return "doc:" + h
	}
	if u := strings.TrimSpace(src.Metadata["url"]); u != "" {
		return "url:" + u
	}
	return "src:" + src.ID
}

func meanPairwiseCosine(vecs [][]float64) float64 {
	var sum float64
	n := 0
	for i := 0; i < len(vecs); i++ {
		for j := i + 1; j < len(vecs); j++ {
			sum += CosineSimilarity(vecs[i], vecs[j])
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

// BeatPromoteOptions control PromoteBeatSplit.
type BeatPromoteOptions struct {
	// ProviderBackoffActive is true while the learned pacer reports an active
	// provider refusal. The split is then deferred (nothing written, never
	// dropped). It is a learned backoff, not a cap on beats or on calls.
	ProviderBackoffActive bool
	// Value overrides the child's value forecast terms (zero = defaults).
	Value BeatValueOptions
}

// BeatSplitPromotion is what PromoteBeatSplit wrote.
type BeatSplitPromotion struct {
	Beat      Entity
	Promotion Event
	Lifecycle Event
	Value     Event
}

// PromoteBeatSplit writes a proposed split: the child beat and its promotion
// audit event (PromoteEmergentBeat, which re-verifies L9 independence from the
// stored sources), an active lifecycle event authored by the parent desk, and a
// value forecast committed before any outcome. All writes are idempotent. It
// returns ErrBeatSplitDeferred, having written nothing, while provider backoff
// is active.
func PromoteBeatSplit(ctx context.Context, wm *Store, prop BeatSplitProposal, opts BeatPromoteOptions, at time.Time) (BeatSplitPromotion, error) {
	var res BeatSplitPromotion
	if wm == nil {
		return res, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	if opts.ProviderBackoffActive {
		return res, ErrBeatSplitDeferred
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	beat, promo, err := PromoteEmergentBeat(ctx, wm, prop.EmergentBeatProposal, at)
	if err != nil {
		return res, err
	}
	res.Beat, res.Promotion = beat, promo
	life, err := RecordBeatLifecycle(ctx, wm, BeatLifecycleInput{
		BeatID: beat.ID, State: BeatLifecycleActive, WindowBucket: beatPromoteBucket, Evidence: prop.Evidence, At: at,
	})
	if err != nil {
		return res, err
	}
	res.Lifecycle = life
	val, err := RecordBeatValueForecast(ctx, wm, BeatValueForecastInput{
		BeatID: beat.ID, WindowBucket: beatPromoteBucket, At: at, Options: opts.Value,
	})
	if err != nil {
		return res, err
	}
	res.Value = val
	return res, nil
}

// ---- dormant folding and re-warming ----

// BeatLifecycleOptions are the fold/re-warm thresholds. Zero fields take the
// precommitted defaults; KHigh is forced above KLow (the hysteresis gap).
type BeatLifecycleOptions struct {
	WindowDays   int
	KLow         int
	KHigh        int
	QuietWindows int
}

func (o BeatLifecycleOptions) normalized() BeatLifecycleOptions {
	if o.WindowDays <= 0 {
		o.WindowDays = DefaultBeatWindowDays
	}
	if o.KLow <= 0 {
		o.KLow = DefaultBeatKLow
	}
	if o.KHigh <= 0 {
		o.KHigh = DefaultBeatKHigh
	}
	if o.KHigh <= o.KLow {
		o.KHigh = o.KLow + 1
	}
	if o.QuietWindows <= 0 {
		o.QuietWindows = DefaultBeatQuietWindows
	}
	return o
}

// BeatLifecycleTransition is a proposed lifecycle change. Detecting it writes
// nothing.
type BeatLifecycleTransition struct {
	BeatID       string             `json:"beat_id"`
	From         BeatLifecycleState `json:"from"`
	To           BeatLifecycleState `json:"to"`
	WindowBucket string             `json:"window_bucket"`
	Evidence     BeatSplitEvidence  `json:"evidence"`
}

// beatWindowCounts returns, for every beat, the subtree-matching arrival count
// in each of the last n windows (index 0 = latest). An arrival counts for the
// deepest beat its entities match and for every ancestor of it, dormant or not,
// so dormant beats can re-warm.
func (idx *newsroomIndex) beatWindowCounts(now time.Time, windowDays, n int) map[string][]int {
	counts := make(map[string][]int)
	window := time.Duration(windowDays) * 24 * time.Hour
	for _, a := range idx.externalArrivals(now.Add(-time.Duration(n)*window), now) {
		k := int(now.Sub(a.src.ArrivedAt) / window)
		if k < 0 || k >= n {
			continue
		}
		cur := idx.matchDeepestBeatSubtree(NewsroomFrontEntityID, a.entities, nil)
		visited := map[string]bool{}
		for IsNewsroomBeat(cur) && !visited[cur] {
			visited[cur] = true
			if counts[cur] == nil {
				counts[cur] = make([]int, n)
			}
			counts[cur][k]++
			cur = idx.beatParentID(cur)
		}
	}
	return counts
}

func (idx *newsroomIndex) sortedBeatIDs() []string {
	ids := make([]string, 0)
	for id := range idx.snap.Entities {
		if IsNewsroomBeat(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// storyActivity returns the latest creation or authored-event time, no later
// than now, of any story at or below beatID, and whether any story exists.
// Events stamped after now (clock skew) are ignored so they cannot block
// folding forever.
func (idx *newsroomIndex) storyActivity(beatID string, now time.Time) (time.Time, bool) {
	var latest time.Time
	found := false
	for _, storyID := range idx.subtreeStoryIDs(beatID) {
		found = true
		if t := idx.snap.Entities[storyID].CreatedAt; t.After(latest) && !t.After(now) {
			latest = t
		}
	}
	if !found {
		return latest, false
	}
	stories := map[string]bool{}
	for _, id := range idx.subtreeStoryIDs(beatID) {
		stories[id] = true
	}
	for _, ev := range idx.snap.Events {
		if stories[ev.Envelope.AuthorEntityID] && ev.Envelope.CreatedAt.After(latest) && !ev.Envelope.CreatedAt.After(now) {
			latest = ev.Envelope.CreatedAt
		}
	}
	return latest, true
}

// valueForecastBlocksFold reports whether beatID has a value forecast that is
// still open at now, or met within the last cutoff, i.e. one that keeps the
// beat's bet alive. A forecast that lapsed or was missed does not.
func (idx *newsroomIndex) valueForecastBlocksFold(beatID string, now, cutoff time.Time) bool {
	for id, ev := range idx.snap.Events {
		if !IsBeatValueForecastEvent(ev) || canonicalNewsroomDeskID(ev.Envelope.AuthorEntityID) != beatID {
			continue
		}
		if supersederOf(idx.snap, id) != "" {
			continue
		}
		st, settled := idx.snap.Settlements[id]
		if !settled {
			if !now.After(ev.EffectiveHorizon().Add(ev.EffectiveGrace())) {
				return true // open
			}
			continue // past horizon, awaiting the sweep: lapsed in effect
		}
		if st.Verdict == VerdictMet && st.SettledAt.After(cutoff) {
			return true
		}
	}
	return false
}

// DetectDormantBeats proposes dormant events for beats that are quiet: for
// QuietWindows consecutive windows subtree arrival density is below k_low, no
// story under the beat was created or revised, its value forecast is neither
// open nor recently met, and it has had no lifecycle event of its own inside
// those windows (so a beat just re-warmed cannot flap). Pure; deletes nothing.
func DetectDormantBeats(snap *Snapshot, now time.Time, opts BeatLifecycleOptions) []BeatLifecycleTransition {
	if snap == nil {
		return nil
	}
	return detectDormantIndexed(buildRoutingIndex(snap), now, opts)
}

func detectDormantIndexed(idx *newsroomIndex, now time.Time, opts BeatLifecycleOptions) []BeatLifecycleTransition {
	opts = opts.normalized()
	now = now.UTC()
	span := time.Duration(opts.QuietWindows*opts.WindowDays) * 24 * time.Hour
	cutoff := now.Add(-span)
	counts := idx.beatWindowCounts(now, opts.WindowDays, opts.QuietWindows)
	var out []BeatLifecycleTransition
	for _, beatID := range idx.sortedBeatIDs() {
		state := idx.beatLifecycleFor(beatID)
		if state == BeatLifecycleDormant {
			continue
		}
		ent := idx.snap.Entities[beatID]
		if ent.CreatedAt.IsZero() || ent.CreatedAt.After(cutoff) {
			continue // too young to have proved anything for T windows
		}
		if rec, ok := idx.beatLifecycleLatest[beatID]; ok && rec.createdAt.After(cutoff) {
			continue // hysteresis: no re-fold inside T windows of its own last change
		}
		total, quiet := 0, true
		for _, c := range counts[beatID] {
			total += c
			if c >= opts.KLow {
				quiet = false
			}
		}
		if !quiet {
			continue
		}
		if last, ok := idx.storyActivity(beatID, now); ok && last.After(cutoff) {
			continue
		}
		if idx.valueForecastBlocksFold(beatID, now, cutoff) {
			continue
		}
		out = append(out, BeatLifecycleTransition{
			BeatID: beatID, From: state, To: BeatLifecycleDormant,
			WindowBucket: beatWindowBucket(now, opts.WindowDays),
			Evidence:     BeatSplitEvidence{WindowDays: opts.WindowDays, Density: total, QuietWindows: opts.QuietWindows},
		})
	}
	return out
}

// DetectRewarmBeats proposes active events for dormant beats (re-warm) and seed
// beats (activation) whose latest window carries subtree-matching arrival
// density >= k_high; a seed beat that has gained a story activates too. The
// gap between k_low and k_high is the hysteresis that stops flapping. Pure.
func DetectRewarmBeats(snap *Snapshot, now time.Time, opts BeatLifecycleOptions) []BeatLifecycleTransition {
	if snap == nil {
		return nil
	}
	return detectRewarmIndexed(buildRoutingIndex(snap), now, opts)
}

func detectRewarmIndexed(idx *newsroomIndex, now time.Time, opts BeatLifecycleOptions) []BeatLifecycleTransition {
	opts = opts.normalized()
	now = now.UTC()
	counts := idx.beatWindowCounts(now, opts.WindowDays, 1)
	var out []BeatLifecycleTransition
	for _, beatID := range idx.sortedBeatIDs() {
		state := idx.beatLifecycleFor(beatID)
		if state != BeatLifecycleDormant && state != BeatLifecycleSeed {
			continue
		}
		density := 0
		if c := counts[beatID]; len(c) > 0 {
			density = c[0]
		}
		warm := density >= opts.KHigh
		if !warm && state == BeatLifecycleSeed && idx.beatSubtreeStories[beatID] > 0 {
			// A seed beat activates on a story only when that story was created
			// or revised inside the latest window; a stale seed with old stories
			// would otherwise activate just before the dormant pass folds it.
			window := time.Duration(opts.WindowDays) * 24 * time.Hour
			if last, ok := idx.storyActivity(beatID, now); ok && last.After(now.Add(-window)) {
				warm = true
			}
		}
		if !warm {
			continue
		}
		out = append(out, BeatLifecycleTransition{
			BeatID: beatID, From: state, To: BeatLifecycleActive,
			WindowBucket: beatWindowBucket(now, opts.WindowDays),
			Evidence:     BeatSplitEvidence{WindowDays: opts.WindowDays, Density: density},
		})
	}
	return out
}

// ApplyBeatLifecycleTransition appends the transition's lifecycle event. A
// transition to active also commits a fresh value forecast (the beat's new bet).
func ApplyBeatLifecycleTransition(ctx context.Context, wm *Store, tr BeatLifecycleTransition, at time.Time, value BeatValueOptions) (Event, error) {
	ev, err := RecordBeatLifecycle(ctx, wm, BeatLifecycleInput{
		BeatID: tr.BeatID, State: tr.To, WindowBucket: tr.WindowBucket, Evidence: tr.Evidence, At: at,
	})
	if err != nil {
		return Event{}, err
	}
	if tr.To == BeatLifecycleActive {
		if _, err := RecordBeatValueForecast(ctx, wm, BeatValueForecastInput{
			BeatID: tr.BeatID, WindowBucket: tr.WindowBucket, At: at, Options: value,
		}); err != nil {
			return ev, err
		}
	}
	return ev, nil
}

// ---- sweep ----

// BeatLifecycleSweepOptions configure one sweep.
type BeatLifecycleSweepOptions struct {
	Split     BeatSplitOptions
	Lifecycle BeatLifecycleOptions
	// ProviderBackoffActive defers split promotions (never drops them).
	ProviderBackoffActive bool
}

// BeatLifecycleSweepResult lists what one sweep appended.
type BeatLifecycleSweepResult struct {
	Activated []string `json:"activated,omitempty"` // seed -> active
	Rewarmed  []string `json:"rewarmed,omitempty"`  // dormant -> active
	Dormant   []string `json:"dormant,omitempty"`   // active|seed -> dormant
	Promoted  []string `json:"promoted,omitempty"`  // new split children
	Deferred  []string `json:"deferred,omitempty"`  // split proposals held back
	Errors    []string `json:"errors,omitempty"`
}

// RunBeatLifecycleSweep is one pure scan of stored hypergraph state (Law L6):
// from a single snapshot it activates or re-warms beats, folds quiet beats and
// promotes split-grade clusters. It reads time only from now, resumes nothing a
// crash interrupted, and every write has a deterministic ID, so running it
// again at the same or a later instant appends nothing already appended.
func RunBeatLifecycleSweep(ctx context.Context, wm *Store, now time.Time, opts BeatLifecycleSweepOptions) (BeatLifecycleSweepResult, error) {
	var res BeatLifecycleSweepResult
	if wm == nil {
		return res, fmt.Errorf("%w: nil worldmachine store", ErrInvalidInput)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	snap, release, err := wm.AcquireSharedSnapshot(ctx)
	if err != nil {
		return res, err
	}
	defer release()
	if _, ok := snap.Entities[NewsroomFrontEntityID]; !ok {
		return res, nil
	}
	idx := buildRoutingIndex(snap)
	fail := func(what string, err error) {
		if !errors.Is(err, context.Canceled) {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", what, err))
		}
	}
	// A beat transitions at most once per sweep: both detectors read the same
	// pre-update index, so without this a stale seed could append active and
	// dormant with identical timestamps.
	transitioned := map[string]bool{}
	for _, tr := range detectRewarmIndexed(idx, now, opts.Lifecycle) {
		if _, err := ApplyBeatLifecycleTransition(ctx, wm, tr, now, BeatValueOptions{}); err != nil {
			fail("activate "+tr.BeatID, err)
			continue
		}
		transitioned[tr.BeatID] = true
		if tr.From == BeatLifecycleDormant {
			res.Rewarmed = append(res.Rewarmed, tr.BeatID)
		} else {
			res.Activated = append(res.Activated, tr.BeatID)
		}
	}
	folded := map[string]bool{}
	for _, tr := range detectDormantIndexed(idx, now, opts.Lifecycle) {
		if transitioned[tr.BeatID] {
			continue
		}
		if _, err := ApplyBeatLifecycleTransition(ctx, wm, tr, now, BeatValueOptions{}); err != nil {
			fail("fold "+tr.BeatID, err)
			continue
		}
		folded[tr.BeatID] = true
		res.Dormant = append(res.Dormant, tr.BeatID)
	}
	for _, prop := range detectBeatSplitsIndexed(idx, now, opts.Split) {
		if folded[prop.ParentDeskID] {
			continue
		}
		_, err := PromoteBeatSplit(ctx, wm, prop, BeatPromoteOptions{ProviderBackoffActive: opts.ProviderBackoffActive}, now)
		switch {
		case errors.Is(err, ErrBeatSplitDeferred):
			res.Deferred = append(res.Deferred, prop.ProposedEntityID)
		case err != nil:
			fail("promote "+prop.ProposedEntityID, err)
		default:
			res.Promoted = append(res.Promoted, prop.ProposedEntityID)
		}
	}
	return res, nil
}

// WarmBeatRouting starts the same shared load as ResolveSubbeat without
// waiting for a cold JSON fallback on the boot path.
func (s *Store) WarmBeatRouting(ctx context.Context) {
	if s.checkReady() == nil && s.cache != nil && ctx.Err() == nil {
		s.cache.startBeatRouting(ctx, s.scope, s.loadBeatRouting)
	}
}

// ResolveSubbeat uses desk lineage, parent outcomes and Beat forecasts.
// Forecast joins can add topics even when the original seed lacked them.
func (s *Store) ResolveSubbeat(ctx context.Context, topics []string) (string, error) {
	if err := s.checkReady(); err != nil {
		return "", err
	}
	if s.cache == nil {
		snap, err := s.loadBeatRouting(ctx)
		if err != nil {
			return "", err
		}
		_, slug := ResolveBeat(snap.build(), topics, nil)
		return slug, nil
	}
	idx, err := s.cache.getBeatRoutingIndex(ctx, s.scope, s.loadBeatRouting)
	if err != nil {
		return "", err
	}
	// ResolveBeat only reads the precomputed subtree and lifecycle maps.
	// Never use this shared index for lazy lesson or source lookups.
	_, slug := ResolveBeat(idx, topics, nil)
	return slug, nil
}

func (s *Store) loadBeatRouting(ctx context.Context) (beatRoutingRows, error) {
	objects, err := s.backend.LoadBeatRouting(ctx, s.scope.OwnerID, s.scope.ComputerID)
	if err != nil {
		return nil, err
	}
	rows := make(beatRoutingRows, len(objects))
	for _, obj := range objects {
		if obj.Tombstone {
			continue
		}
		apply, _, err := decodeSnapshotObject(obj)
		if err != nil {
			return nil, err
		}
		rows[obj.CanonicalID] = apply
	}
	return rows, nil
}
