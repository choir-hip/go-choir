package worldmachine

import (
	"math"
	"sort"
	"strings"
)

// Frozen copies of the pre-Wave-P3 routing and geometry code. Parity tests
// compare the optimized paths with them; they must not be edited to match new
// behaviour.

func evaluateSurpriseRoutingReference(idx *newsroomIndex, opts SurpriseCastOptions) []NewsroomCastDecision {
	snap := idx.snap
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
	//    and index them by joined entity for O(1) lookup.
	activeForecasts := make(map[string]Event)
	forecastsByEntity := make(map[string][]string)
	for id, ev := range snap.Events {
		if !isActiveParentGroundForecast(snap, id, ev) {
			continue
		}
		activeForecasts[id] = ev
		for _, ent := range ev.Envelope.JoinedEntities {
			forecastsByEntity[ent] = append(forecastsByEntity[ent], id)
		}
	}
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
	pairBest := make(map[string]candidate)
	pairKey := func(fcID, srcID string) string { return fcID + "|" + srcID }

	// 2. Scan recorded collision events targeting active parent forecasts.
	for id, ev := range snap.Events {
		if ev.Payload == nil || ev.Payload.Collision == nil || IsOwnerPrivateEvent(ev) {
			continue
		}
		col := ev.Payload.Collision
		fc, ok := activeForecasts[col.TargetEventID]
		if !ok {
			continue
		}
		if filterSources != nil && !filterSources[col.CaptureSourceID] {
			continue
		}
		src, ok := snap.Sources[col.CaptureSourceID]
		if !ok || IsOwnerPrivateSource(src) {
			continue
		}
		// Strict Law L4: only post-call captures produce surprises against fc.
		if !src.ArrivedAt.After(fc.Envelope.CreatedAt) {
			continue
		}
		k := pairKey(col.TargetEventID, col.CaptureSourceID)
		cand := candidate{
			forecastID:  col.TargetEventID,
			sourceID:    col.CaptureSourceID,
			collisionID: id,
			relation:    col.Relation,
			uncertainty: col.Uncertainty,
		}
		if prev, exists := pairBest[k]; !exists ||
			(cand.relation == CollisionContradicts && prev.relation != CollisionContradicts) ||
			(cand.relation == prev.relation && cand.collisionID < prev.collisionID) {
			pairBest[k] = cand
		}
	}

	// 3. Also evaluate post-call non-private sources mentioning a parent
	//    forecast's entities when no explicit collision event was recorded yet.
	for srcID, src := range snap.Sources {
		if filterSources != nil && !filterSources[srcID] {
			continue
		}
		if IsOwnerPrivateSource(src) || len(src.Mentions) == 0 {
			continue
		}
		seenFc := make(map[string]bool)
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
				k := pairKey(fcID, srcID)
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

	if len(pairBest) == 0 {
		return nil
	}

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

func effectiveEventGeometryReference(snap *Snapshot, ev Event, backingsByEvent map[string][]string) (entities []string, span TimeSpan, vec []float64) {
	entSet := make(map[string]struct{}, len(ev.Envelope.JoinedEntities))
	for _, e := range ev.Envelope.JoinedEntities {
		entSet[e] = struct{}{}
	}
	span = ev.Envelope.Span
	vec = ev.Envelope.Vector
	if ev.Envelope.BackingKind == BackingSources {
		ov := outcomeEventViewIndexed(snap, ev.Envelope.ID, backingsByEvent)
		for _, e := range ov.Entities {
			entSet[e] = struct{}{}
		}
		if !ov.Span.Start.IsZero() {
			span = ov.Span
		}
		if len(vec) == 0 && len(ov.Vector) > 0 {
			vec = ov.Vector
		}
	}
	if span.Start.IsZero() {
		span.Start = ev.Envelope.CreatedAt
	}
	if span.End.IsZero() {
		if h := ev.EffectiveHorizon(); !h.IsZero() {
			span.End = h
		} else {
			span.End = span.Start
		}
	}
	if len(entSet) > 0 {
		entities = make([]string, 0, len(entSet))
		for e := range entSet {
			entities = append(entities, e)
		}
		sort.Strings(entities)
	}
	return entities, span, vec
}
