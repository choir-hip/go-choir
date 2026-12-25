package worldmachine

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

// Failure list (live Paper alloc_space profile at 2026-12-25T06:50Z, minute
// 11, alloc_space 140.30 GB):
//  1. worldmachine.DetectEmergentBeats allocated 39.81 GB (27.71% of all
//     allocations on the live Paper):
//     - detectEmergentBeatsIndexed.func1 (addItem) 22.44 GB (15.62%)
//     - detectEmergentBeatsIndexed flat 10.45 GB (7.27%)
//     - detectEmergentBeatsIndexed.func2 -> normalizeIDs 6.69 GB (4.66%)
//  2. addItem allocated a fresh seen map + output slice through normalizeIDs
//     for every event's entities, source IDs and outlets, grew an unowned
//     filter slice, and grew the items slice without bound.
//  3. The event scan allocated per-event outlet maps, outlet lists and joined
//     entity copies; Case 3 materialized a full OutcomeView (losing its
//     Entities/Vector) only to read SourceIDs.
//  4. entityItems held a map[string][]int with one growing backing slice per
//     anchor entity.
//  5. The optimized detector must return the exact same
//     []EmergentBeatProposal (ordering, entities, sources, outlets, owner
//     private rejection, Law L9 citations) as the frozen reference logic and
//     stay far below the old allocation volume.

// detectEmergentBeatsIndexedReference freezes the pre-optimization behavior of
// detectEmergentBeatsIndexed. It calls lawL9Index.underlyingOutlets directly
// instead of the memoized newsroomIndex helper so it stays a pure reference.
func detectEmergentBeatsIndexedReference(idx *newsroomIndex, minClusterEvents, minDistinctOutlets int) []EmergentBeatProposal {
	snap := idx.snap
	if minClusterEvents <= 0 {
		minClusterEvents = DefaultEmergentMinEvents
	}
	if minDistinctOutlets < CorroborationMinOutlets {
		minDistinctOutlets = CorroborationMinOutlets
	}

	type offbeatItem struct {
		eventID             string
		fromSurpriseCast    bool
		parentBeatID        string
		entities            []string
		sourceIDs           []string
		outlets             []string
		ownerPrivateTouched bool
	}
	var items []offbeatItem
	seenItemEvents := make(map[string]bool)
	mergeOutlets := func(dst map[string]struct{}, oc OutletCorroboration) bool {
		for _, pub := range oc.Outlets {
			dst[pub] = struct{}{}
		}
		return oc.OwnerPrivateTouched
	}

	addItem := func(evID string, fromCast bool, parentBeat string, ents, srcIDs, outlets []string, outletsNormalized, ownerPrivateTouched bool) {
		if evID == "" || seenItemEvents[evID] {
			return
		}
		if len(ents) == 0 || (len(outlets) == 0 && !ownerPrivateTouched) {
			return
		}
		var unowned []string
		for _, e := range normalizeIDs(ents) {
			if isNewsroomTopicEntity(e) && !idx.ownedByAnyBeat[e] {
				unowned = append(unowned, e)
			}
		}
		if len(unowned) == 0 {
			return
		}
		normOutlets := outlets
		if !outletsNormalized {
			normOutlets = normalizeIDs(outlets)
		}
		seenItemEvents[evID] = true
		items = append(items, offbeatItem{
			eventID:             evID,
			fromSurpriseCast:    fromCast,
			parentBeatID:        parentBeat,
			entities:            unowned,
			sourceIDs:           normalizeIDs(srcIDs),
			outlets:             normOutlets,
			ownerPrivateTouched: ownerPrivateTouched,
		})
	}

	eventIDs := make([]string, 0, len(snap.Events))
	for id := range snap.Events {
		eventIDs = append(eventIDs, id)
	}
	sort.Strings(eventIDs)

	refUnderlyingOutlets := func(eventID string) OutletCorroboration {
		return idx.l9.underlyingOutlets(snap, eventID)
	}

	for _, id := range eventIDs {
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
			if !ok || IsOwnerPrivateSource(src) || strings.TrimSpace(src.SourceDeskID) != "" {
				continue
			}
			outlets := map[string]struct{}{}
			if pub := sanitizeExternalPublisher(src.OriginPublisher); pub != "" {
				outlets[pub] = struct{}{}
			}
			ownerPrivateTouched := false
			if b, ok := snap.Backings[srcID]; ok {
				if mergeOutlets(outlets, refUnderlyingOutlets(b.EventID)) {
					ownerPrivateTouched = true
				}
			}
			if mergeOutlets(outlets, refUnderlyingOutlets(id)) {
				ownerPrivateTouched = true
			}
			if len(outlets) == 0 && !ownerPrivateTouched {
				continue
			}
			var outletList []string
			for o := range outlets {
				outletList = append(outletList, o)
			}
			parentBeat := ""
			if IsNewsroomBeat(ev.Envelope.AuthorEntityID) {
				parentBeat = ev.Envelope.AuthorEntityID
			}
			ents := append([]string{}, ev.Envelope.JoinedEntities...)
			ents = append(ents, src.Mentions...)
			addItem(id, true, parentBeat, ents, []string{srcID}, outletList, false, ownerPrivateTouched)
			continue
		}

		// Case 2: Collision event targeting an offbeat tree event.
		if ev.Payload != nil && ev.Payload.Collision != nil {
			col := ev.Payload.Collision
			target, ok := snap.Events[col.TargetEventID]
			if !ok || IsOwnerPrivateEvent(target) {
				continue
			}
			src, ok := snap.Sources[col.CaptureSourceID]
			if !ok || IsOwnerPrivateSource(src) || strings.TrimSpace(src.SourceDeskID) != "" {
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
			outlets := map[string]struct{}{}
			if pub := sanitizeExternalPublisher(src.OriginPublisher); pub != "" {
				outlets[pub] = struct{}{}
			}
			ownerPrivateTouched := false
			if b, ok := snap.Backings[src.ID]; ok {
				if mergeOutlets(outlets, refUnderlyingOutlets(b.EventID)) {
					ownerPrivateTouched = true
				}
			}
			if mergeOutlets(outlets, refUnderlyingOutlets(id)) {
				ownerPrivateTouched = true
			}
			if len(outlets) == 0 && !ownerPrivateTouched {
				continue
			}
			var outletList []string
			for o := range outlets {
				outletList = append(outletList, o)
			}
			ents := append([]string{}, src.Mentions...)
			ents = append(ents, ev.Envelope.JoinedEntities...)
			addItem(id, false, "", ents, []string{src.ID}, outletList, false, ownerPrivateTouched)
			continue
		}

		// Case 3: Source-backed outcome event in offbeats (or unowned).
		if ev.Envelope.BackingKind == BackingSources {
			author := ev.Envelope.AuthorEntityID
			if IsNewsroomBeat(author) {
				continue
			}
			if IsNewsroomStory(author) {
				if p := snap.Entities[author].ParentEntityID; IsNewsroomBeat(p) {
					continue
				}
			}
			oc := refUnderlyingOutlets(id)
			outlets := oc.Outlets
			ownerPrivateTouched := oc.OwnerPrivateTouched
			if len(outlets) == 0 && !ownerPrivateTouched {
				continue
			}
			ov := outcomeEventViewIndexed(snap, id, idx.backingsByEvent)
			var cleanSrcIDs []string
			var ents []string
			ents = append(ents, ev.Envelope.JoinedEntities...)
			for _, srcID := range ov.SourceIDs {
				src, ok := snap.Sources[srcID]
				if !ok || IsOwnerPrivateSource(src) || strings.TrimSpace(src.SourceDeskID) != "" {
					continue
				}
				cleanSrcIDs = append(cleanSrcIDs, srcID)
				ents = append(ents, src.Mentions...)
			}
			if len(cleanSrcIDs) == 0 {
				continue
			}
			owned := false
			for _, e := range ents {
				if idx.ownedByAnyBeat[e] {
					owned = true
					break
				}
			}
			if owned {
				continue
			}
			addItem(id, false, "", ents, cleanSrcIDs, outlets, true, ownerPrivateTouched)
		}
	}

	if len(items) == 0 {
		return nil
	}

	entityItems := make(map[string][]int)
	for i, it := range items {
		for _, ent := range it.entities {
			entityItems[ent] = append(entityItems[ent], i)
		}
	}
	anchors := make([]string, 0, len(entityItems))
	for anchor := range entityItems {
		anchors = append(anchors, anchor)
	}
	sort.Strings(anchors)

	type rawCandidate struct {
		anchor         string
		seg            string
		parentDeskID   string
		normSlug       string
		proposedID     string
		itemIdxs       []int
		eventSig       [sha256.Size]byte
		effectiveCount int
		outletCount    int
	}
	var candidates []rawCandidate
	var sigBuf []byte
	sourceSet := make(map[string]struct{})
	outletSet := make(map[string]struct{})
	parentBeats := make(map[string]int)

	for _, anchor := range anchors {
		itemIdxs := entityItems[anchor]
		if len(itemIdxs) < minClusterEvents {
			continue
		}
		seg := topicEntityToSlug(anchor)
		if seg == "" {
			continue
		}
		if idx.beatClusterKeys[strings.ToLower(anchor)] {
			continue
		}

		clear(sourceSet)
		clear(outletSet)
		clear(parentBeats)
		surpriseCastCount := 0
		rejectedPrivate := false
		for _, idxPos := range itemIdxs {
			it := items[idxPos]
			if it.ownerPrivateTouched {
				rejectedPrivate = true
				break
			}
			for _, sid := range it.sourceIDs {
				sourceSet[sid] = struct{}{}
			}
			for _, o := range it.outlets {
				outletSet[o] = struct{}{}
			}
			if it.fromSurpriseCast {
				surpriseCastCount++
				if it.parentBeatID != "" {
					parentBeats[it.parentBeatID]++
				}
			}
		}
		if rejectedPrivate {
			continue
		}

		effectiveCount := len(itemIdxs)
		if len(sourceSet) > 0 && len(sourceSet) < effectiveCount {
			effectiveCount = len(sourceSet)
		}
		if effectiveCount < minClusterEvents || len(outletSet) < minDistinctOutlets {
			continue
		}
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
			continue
		}
		if idx.beatClusterKeys[normSlug] || idx.beatClusterKeys[strings.ToLower(anchor)] {
			continue
		}
		proposedID := NewsroomBeatPrefix + normSlug
		if _, exists := snap.Entities[proposedID]; exists {
			continue
		}

		sigBuf = sigBuf[:0]
		for _, idxPos := range itemIdxs {
			sigBuf = binary.AppendUvarint(sigBuf, uint64(idxPos))
		}
		candidates = append(candidates, rawCandidate{
			anchor:         anchor,
			seg:            seg,
			parentDeskID:   parentDeskID,
			normSlug:       normSlug,
			proposedID:     proposedID,
			itemIdxs:       itemIdxs,
			eventSig:       sha256.Sum256(sigBuf),
			effectiveCount: effectiveCount,
			outletCount:    len(outletSet),
		})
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

	seenSigs := make(map[[sha256.Size]byte]bool, len(candidates))
	coEntityCnt := make(map[string]int)
	var out []EmergentBeatProposal
	for _, c := range candidates {
		if seenSigs[c.eventSig] {
			continue
		}
		seenSigs[c.eventSig] = true

		evIDs := make([]string, len(c.itemIdxs))
		clear(sourceSet)
		clear(outletSet)
		clear(coEntityCnt)
		for pos, idxPos := range c.itemIdxs {
			it := items[idxPos]
			evIDs[pos] = it.eventID
			for _, sid := range it.sourceIDs {
				sourceSet[sid] = struct{}{}
			}
			for _, o := range it.outlets {
				outletSet[o] = struct{}{}
			}
			for _, co := range it.entities {
				coEntityCnt[co]++
			}
		}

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
			SourceIDs:        mapKeysSorted(sourceSet),
			DistinctOutlets:  mapKeysSorted(outletSet),
			EventCount:       c.effectiveCount,
			OutletCount:      c.outletCount,
		})
	}
	return out
}

func buildNewsroomEmergentAllocFixture() *Snapshot {
	t0 := time.Date(2026, 12, 25, 6, 50, 0, 0, time.UTC)
	snap := &Snapshot{
		Entities:      map[string]Entity{},
		Sources:       map[string]Source{},
		Events:        map[string]Event{},
		Backings:      map[string]Backing{},
		Citations:     map[string]Citation{},
		Supersessions: map[string]string{},
		Settlements:   map[string]HorizonSettlement{},
	}

	ent := func(id, parent string, meta map[string]string) {
		snap.Entities[id] = Entity{ID: id, Kind: EntityDesk, Label: id, ParentEntityID: parent, CreatedAt: t0, Metadata: meta}
	}
	ent(NewsroomFrontEntityID, "", map[string]string{NewsroomRoleKey: NewsroomRoleFront})
	ent(NewsroomOffbeatsEntityID, NewsroomFrontEntityID, map[string]string{NewsroomRoleKey: NewsroomRoleOffbeats})
	ent("desk:newsroom:beat:energy", NewsroomFrontEntityID, map[string]string{
		NewsroomRoleKey:        NewsroomRoleBeat,
		NewsroomBeatSlugKey:    "energy",
		NewsroomTopicsKey:      "entity:power_grid,entity:owned_solar",
		NewsroomTopicTagsKey:   "Energy",
		NewsroomClusterKeyMeta: "existing-cluster",
	})
	ent("desk:newsroom:beat:energy/grid", "desk:newsroom:beat:energy", map[string]string{
		NewsroomRoleKey:     NewsroomRoleBeat,
		NewsroomBeatSlugKey: "energy/grid",
		NewsroomTopicsKey:   "entity:grid_balance",
	})
	ent("desk:newsroom:beat:climate", NewsroomFrontEntityID, map[string]string{
		NewsroomRoleKey:     NewsroomRoleBeat,
		NewsroomBeatSlugKey: "climate",
		NewsroomTopicsKey:   "entity:carbon_sink",
	})
	ent("desk:newsroom:beat:fusion-reactor", NewsroomFrontEntityID, map[string]string{
		NewsroomRoleKey:     NewsroomRoleBeat,
		NewsroomBeatSlugKey: "fusion-reactor",
		NewsroomTopicsKey:   "entity:fusion_plasma",
	})
	ent("desk:texture:doc-energy-1", "desk:newsroom:beat:energy", map[string]string{
		NewsroomRoleKey:       NewsroomRoleStory,
		NewsroomStoryDocIDKey: "doc-energy-1",
	})
	ent("desk:texture:doc-offbeat-1", NewsroomOffbeatsEntityID, map[string]string{
		NewsroomRoleKey:       NewsroomRoleStory,
		NewsroomStoryDocIDKey: "doc-offbeat-1",
	})

	// addSourceEvent records a source-backed outcome event with one backing.
	addSourceEvent := func(evID, author string, joined []string, srcID, pub string, mentions []string, at time.Time) {
		snap.Sources[srcID] = Source{
			ID: srcID, BodyRef: "capture:" + srcID, OriginPublisher: pub,
			Mentions: mentions, ArrivedAt: at,
		}
		snap.Events[evID] = Event{
			Envelope: EventEnvelope{
				ID: evID, AuthorEntityID: author, Stroke: StrokeOutcome, Tense: TenseNowcast,
				BackingKind: BackingSources, CreatedAt: at, JoinedEntities: joined,
			},
		}
		snap.Backings[srcID] = Backing{SourceID: srcID, EventID: evID, AttachedAt: at, AttachedBy: author}
	}

	// Forecast event authored by a beat owns entities (including a raw-key
	// whitespace quirk to pin old map-key semantics).
	snap.Events["ev:energy:forecast"] = Event{
		Envelope: EventEnvelope{
			ID: "ev:energy:forecast", AuthorEntityID: "desk:newsroom:beat:energy",
			Stroke: StrokeForecast, Tense: TenseForecast, BackingKind: BackingClaim,
			CreatedAt: t0.Add(time.Second),
			JoinedEntities: []string{
				"entity:forecast_owned", " entity:trimmed_owned ", "entity:grid_balance",
			},
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.7, TargetKind: NewsroomGroundTargetKind}},
	}

	// Choir self-citation chain: base event backed by two independent outlets,
	// then a Choir story transcludes it.
	addSourceEvent("ev:choir-base", CaptureDeskEntityID, []string{"entity:choir_base_topic"},
		"src-choir-base-ap", "apnews.com", []string{"entity:choir_base_topic"}, t0.Add(2*time.Minute))
	snap.Sources["src-choir-base-bbc"] = Source{
		ID: "src-choir-base-bbc", BodyRef: "capture:src-choir-base-bbc", OriginPublisher: "bbc.co.uk",
		Mentions: []string{"entity:choir_base_topic"}, ArrivedAt: t0.Add(2 * time.Minute),
	}
	snap.Backings["src-choir-base-bbc"] = Backing{
		SourceID: "src-choir-base-bbc", EventID: "ev:choir-base",
		AttachedAt: t0.Add(2 * time.Minute), AttachedBy: CaptureDeskEntityID,
	}
	snap.Events["ev:choir-story"] = Event{
		Envelope: EventEnvelope{
			ID: "ev:choir-story", AuthorEntityID: "desk:texture:doc-choir-cited",
			Stroke: StrokeOutcome, Tense: TenseNowcast, BackingKind: BackingClaim,
			CreatedAt: t0.Add(3 * time.Minute), JoinedEntities: []string{"entity:choir_base_topic"},
			TopicTags: []string{"document:write"},
		},
	}
	snap.Citations[citationKey("ev:choir-story", "ev:choir-base")] = Citation{
		FromEventID: "ev:choir-story", ToEventID: "ev:choir-base", Kind: CiteTranscludes,
		CreatedAt: t0.Add(3 * time.Minute), AuthorEntityID: "desk:texture:doc-choir-cited",
	}

	// Qualifying top-level cluster A with 3 outlets across 4 events; two
	// anchors share the same event set so signature dedupe drops one.
	for i, pub := range []string{"reuters.com", "apnews.com", "ft.com", "reuters.com"} {
		id := fmt.Sprintf("ev:grid-%d", i)
		srcID := fmt.Sprintf("src-grid-%d", i)
		ents := []string{"entity:solid_state_grid", "entity:battery_storage", fmt.Sprintf("entity:grid_co_%d", i)}
		if i == 0 {
			ents = append(ents, "entity:grid_oneoff")
		}
		addSourceEvent(id, CaptureDeskEntityID, ents, srcID, pub, ents, t0.Add(time.Duration(10+i)*time.Minute))
	}
	// Two anchors whose slugs normalize to the same beat slug (grid-storage),
	// while an existing owned beat also lives at energy/grid.
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("ev:slug-%d", i)
		srcID := fmt.Sprintf("src-slug-%d", i)
		pub := []string{"reuters.com", "apnews.com", "ft.com"}[i]
		ents := []string{"entity:grid_storage", "entity:grid-storage"}
		addSourceEvent(id, CaptureDeskEntityID, ents, srcID, pub, ents, t0.Add(time.Duration(20+i)*time.Minute))
	}

	// Qualifying sub-beat cluster B from surprise casts authored by energy.
	for i, pub := range []string{"reuters.com", "apnews.com", "bbc.co.uk"} {
		id := fmt.Sprintf("ev:cast-tidal-%d", i)
		srcID := fmt.Sprintf("src-tidal-%d", i)
		ents := []string{"entity:tidal_turbines"}
		if i > 0 {
			ents = append(ents, "entity:tidal_co")
		}
		snap.Sources[srcID] = Source{
			ID: srcID, BodyRef: "capture:" + srcID, OriginPublisher: pub,
			Mentions: ents, ArrivedAt: t0.Add(time.Duration(30+i) * time.Minute),
		}
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID: id, AuthorEntityID: "desk:newsroom:beat:energy",
				Stroke: StrokeOutcome, Tense: TenseNowcast, BackingKind: BackingClaim,
				CreatedAt:      t0.Add(time.Duration(30+i) * time.Minute),
				JoinedEntities: ents,
				TopicTags: []string{
					NewsroomSurpriseCastTag,
					"newsroom:child:" + NewsroomOffbeatsEntityID,
					"newsroom:source:" + srcID,
				},
			},
			Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.8, TargetKind: NewsroomSurpriseCastTargetKind}},
		}
	}

	// Surprise cast cluster whose source backing points at the Choir story,
	// adding cited outlets under Law L9 traversal.
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("ev:cast-cited-%d", i)
		srcID := fmt.Sprintf("src-cast-cited-%d", i)
		snap.Sources[srcID] = Source{
			ID: srcID, BodyRef: "capture:" + srcID, OriginPublisher: "reuters.com",
			Mentions: []string{"entity:cited_capture"}, ArrivedAt: t0.Add(time.Duration(40+i) * time.Minute),
		}
		snap.Backings[srcID] = Backing{
			SourceID: srcID, EventID: "ev:choir-story",
			AttachedAt: t0.Add(time.Duration(40+i) * time.Minute), AttachedBy: "desk:newsroom:beat:energy",
		}
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID: id, AuthorEntityID: "desk:newsroom:beat:energy",
				Stroke: StrokeOutcome, Tense: TenseNowcast, BackingKind: BackingClaim,
				CreatedAt:      t0.Add(time.Duration(40+i) * time.Minute),
				JoinedEntities: []string{"entity:cited_capture"},
				TopicTags: []string{
					NewsroomSurpriseCastTag,
					"newsroom:child:" + NewsroomOffbeatsEntityID,
					"newsroom:source:" + srcID,
				},
			},
			Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.8, TargetKind: NewsroomSurpriseCastTargetKind}},
		}
	}

	// Surprise casts from two parent beats remain top-level under front.
	for i, pb := range []string{"desk:newsroom:beat:energy", "desk:newsroom:beat:climate", "desk:newsroom:beat:energy"} {
		id := fmt.Sprintf("ev:cast-mixed-%d", i)
		srcID := fmt.Sprintf("src-mixed-%d", i)
		pub := []string{"reuters.com", "apnews.com", "ft.com"}[i]
		snap.Sources[srcID] = Source{
			ID: srcID, BodyRef: "capture:" + srcID, OriginPublisher: pub,
			Mentions: []string{"entity:mixed_parent_topic"}, ArrivedAt: t0.Add(time.Duration(50+i) * time.Minute),
		}
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID: id, AuthorEntityID: pb, Stroke: StrokeOutcome, Tense: TenseNowcast, BackingKind: BackingClaim,
				CreatedAt:      t0.Add(time.Duration(50+i) * time.Minute),
				JoinedEntities: []string{"entity:mixed_parent_topic"},
				TopicTags: []string{
					NewsroomSurpriseCastTag, "newsroom:child:" + NewsroomOffbeatsEntityID, "newsroom:source:" + srcID,
				},
			},
			Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.8, TargetKind: NewsroomSurpriseCastTargetKind}},
		}
	}

	// Surprise cast cluster tainted through a transitive owner-private backing.
	snap.Sources["src-priv-chain"] = Source{
		ID: "src-priv-chain", BodyRef: "capture:src-priv-chain",
		Metadata: map[string]string{"owner_private": "true"}, Mentions: []string{"entity:cast_tainted"},
		ArrivedAt: t0.Add(time.Minute),
	}
	snap.Events["ev:priv-backed"] = Event{
		Envelope: EventEnvelope{
			ID: "ev:priv-backed", AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome,
			BackingKind: BackingSources, CreatedAt: t0.Add(time.Minute), JoinedEntities: []string{"entity:cast_tainted"},
		},
	}
	snap.Backings["src-priv-chain"] = Backing{SourceID: "src-priv-chain", EventID: "ev:priv-backed", AttachedAt: t0.Add(time.Minute)}
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("ev:cast-tainted-%d", i)
		srcID := fmt.Sprintf("src-cast-tainted-%d", i)
		pub := []string{"reuters.com", "apnews.com", "ft.com"}[i]
		snap.Sources[srcID] = Source{
			ID: srcID, BodyRef: "capture:" + srcID, OriginPublisher: pub,
			Mentions: []string{"entity:cast_tainted"}, ArrivedAt: t0.Add(time.Duration(60+i) * time.Minute),
		}
		if i == 0 {
			snap.Backings[srcID] = Backing{
				SourceID: srcID, EventID: "ev:priv-backed",
				AttachedAt: t0.Add(time.Duration(60+i) * time.Minute),
			}
		}
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID: id, AuthorEntityID: "desk:newsroom:beat:energy", Stroke: StrokeOutcome,
				Tense: TenseNowcast, BackingKind: BackingClaim, CreatedAt: t0.Add(time.Duration(60+i) * time.Minute),
				JoinedEntities: []string{"entity:cast_tainted"},
				TopicTags: []string{
					NewsroomSurpriseCastTag, "newsroom:child:" + NewsroomOffbeatsEntityID, "newsroom:source:" + srcID,
				},
			},
			Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.8, TargetKind: NewsroomSurpriseCastTargetKind}},
		}
	}

	// Collision cluster targeting an offbeats-authored event.
	addSourceEvent("ev:coll-target-offbeats", NewsroomOffbeatsEntityID, []string{"entity:collision_topic"},
		"src-coll-target", "reuters.com", []string{"entity:collision_topic"}, t0.Add(70*time.Minute))
	// Targets: story under a beat (ignored), story under offbeats (accepted).
	snap.Events["ev:coll-target-energy-story"] = Event{
		Envelope: EventEnvelope{
			ID: "ev:coll-target-energy-story", AuthorEntityID: "desk:texture:doc-energy-1",
			Stroke: StrokeOutcome, BackingKind: BackingClaim, CreatedAt: t0.Add(70 * time.Minute),
			JoinedEntities: []string{"entity:collision_topic"},
		},
	}
	snap.Events["ev:coll-target-offbeat-story"] = Event{
		Envelope: EventEnvelope{
			ID: "ev:coll-target-offbeat-story", AuthorEntityID: "desk:texture:doc-offbeat-1",
			Stroke: StrokeOutcome, BackingKind: BackingClaim, CreatedAt: t0.Add(70 * time.Minute),
			JoinedEntities: []string{"entity:coll_story_topic"},
		},
	}
	for i, pub := range []string{"reuters.com", "apnews.com", "bbc.co.uk"} {
		id := fmt.Sprintf("ev:coll-%d", i)
		capID := fmt.Sprintf("src-coll-cap-%d", i)
		snap.Sources[capID] = Source{
			ID: capID, BodyRef: "capture:" + capID, OriginPublisher: pub,
			Mentions: []string{"entity:collision_topic"}, ArrivedAt: t0.Add(time.Duration(71+i) * time.Minute),
		}
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID: id, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome, Tense: TenseNowcast,
				BackingKind: BackingClaim, CreatedAt: t0.Add(time.Duration(71+i) * time.Minute),
				JoinedEntities: []string{"entity:collision_topic"}, TopicTags: []string{"capture:collision"},
			},
			Payload: &EventPayload{Collision: &CollisionSpec{
				CaptureSourceID: capID, TargetEventID: "ev:coll-target-offbeats",
				Relation: CollisionAdds, Uncertainty: 0.2, Summary: "offbeat collision",
			}},
		}
		snap.Events[fmt.Sprintf("ev:coll-ignored-%d", i)] = Event{
			Envelope: EventEnvelope{
				ID: fmt.Sprintf("ev:coll-ignored-%d", i), AuthorEntityID: CaptureDeskEntityID,
				Stroke: StrokeOutcome, Tense: TenseNowcast, BackingKind: BackingClaim,
				CreatedAt:      t0.Add(time.Duration(71+i) * time.Minute),
				JoinedEntities: []string{"entity:collision_topic"},
			},
			Payload: &EventPayload{Collision: &CollisionSpec{
				CaptureSourceID: capID, TargetEventID: "ev:coll-target-energy-story",
				Relation: CollisionAdds, Uncertainty: 0.2,
			}},
		}
	}
	for i, pub := range []string{"reuters.com", "apnews.com", "ft.com"} {
		id := fmt.Sprintf("ev:coll-story-%d", i)
		capID := fmt.Sprintf("src-coll-story-cap-%d", i)
		snap.Sources[capID] = Source{
			ID: capID, BodyRef: "capture:" + capID, OriginPublisher: pub,
			Mentions: []string{"entity:coll_story_topic"}, ArrivedAt: t0.Add(time.Duration(81+i) * time.Minute),
		}
		snap.Events[id] = Event{
			Envelope: EventEnvelope{
				ID: id, AuthorEntityID: CaptureDeskEntityID, Stroke: StrokeOutcome, Tense: TenseNowcast,
				BackingKind: BackingClaim, CreatedAt: t0.Add(time.Duration(81+i) * time.Minute),
				JoinedEntities: []string{"entity:coll_story_topic"},
			},
			Payload: &EventPayload{Collision: &CollisionSpec{
				CaptureSourceID: capID, TargetEventID: "ev:coll-target-offbeat-story",
				Relation: CollisionContradicts, Uncertainty: 0.3,
			}},
		}
	}

	// Case 3 tainted cluster: one event also has an owner-private backing source.
	snap.Sources["src-tainted-priv"] = Source{
		ID: "src-tainted-priv", BodyRef: "capture:src-tainted-priv",
		Metadata: map[string]string{"owner_private": "true"}, Mentions: []string{"entity:outcome_tainted"},
		ArrivedAt: t0.Add(90 * time.Minute),
	}
	for i, pub := range []string{"reuters.com", "apnews.com", "ft.com"} {
		id := fmt.Sprintf("ev:outcome-tainted-%d", i)
		srcID := fmt.Sprintf("src-outcome-tainted-%d", i)
		addSourceEvent(id, CaptureDeskEntityID, []string{"entity:outcome_tainted"},
			srcID, pub, []string{"entity:outcome_tainted"}, t0.Add(time.Duration(90+i)*time.Minute))
		if i == 0 {
			snap.Backings["src-tainted-priv"] = Backing{
				SourceID: "src-tainted-priv", EventID: id,
				AttachedAt: t0.Add(90 * time.Minute),
			}
		}
	}

	// Existing beat slug + cluster key must skip detection.
	for i := 0; i < 3; i++ {
		pub := []string{"reuters.com", "apnews.com", "ft.com"}[i]
		addSourceEvent(fmt.Sprintf("ev:fusion-%d", i), CaptureDeskEntityID,
			[]string{"entity:fusion_reactor", "entity:existing_cluster"},
			fmt.Sprintf("src-fusion-%d", i), pub,
			[]string{"entity:fusion_reactor", "entity:existing_cluster"}, t0.Add(time.Duration(100+i)*time.Minute))
	}
	// Owned entities must not propose.
	for i := 0; i < 3; i++ {
		pub := []string{"reuters.com", "apnews.com", "ft.com"}[i]
		addSourceEvent(fmt.Sprintf("ev:owned-%d", i), CaptureDeskEntityID,
			[]string{"entity:owned_solar", "entity:power_grid"},
			fmt.Sprintf("src-owned-%d", i), pub, []string{"entity:owned_solar"}, t0.Add(time.Duration(110+i)*time.Minute))
	}
	// Raw-key whitespace ownership quirk: beat forecast owns the raw key with
	// spaces, while the normalized trimmed topic could still qualify.
	for i := 0; i < 3; i++ {
		pub := []string{"reuters.com", "apnews.com", "ft.com"}[i]
		addSourceEvent(fmt.Sprintf("ev:spaced-%d", i), CaptureDeskEntityID,
			[]string{"entity:trimmed_owned"},
			fmt.Sprintf("src-spaced-%d", i), pub, []string{"entity:trimmed_owned"}, t0.Add(time.Duration(120+i)*time.Minute))
	}

	// Dense single-outlet noise (many anchors with >= 3 events).
	const noiseEvents = 300
	for i := 0; i < noiseEvents; i++ {
		evID := fmt.Sprintf("ev:noise-%04d", i)
		srcID := fmt.Sprintf("src-noise-%04d", i)
		ents := []string{
			fmt.Sprintf("entity:noise_unique_%04d", i),
			fmt.Sprintf("entity:noise_hub_%02d", i%17),
			"entity:noise_common",
		}
		if i%7 == 0 {
			ents = append(ents, fmt.Sprintf("entity:noise_co_%02d", i%5))
		}
		addSourceEvent(evID, CaptureDeskEntityID, ents, srcID, "reuters.com", ents, t0.Add(time.Duration(200+i)*time.Minute))
	}
	// Single-outlet cluster via a Choir citation chain collapses to one outlet.
	addSourceEvent("ev:choir-only-base", CaptureDeskEntityID, []string{"entity:one_outlet"},
		"src-one-base", "reuters.com", []string{"entity:one_outlet"}, t0.Add(500*time.Minute))
	snap.Events["ev:choir-cite-story"] = Event{
		Envelope: EventEnvelope{
			ID: "ev:choir-cite-story", AuthorEntityID: "desk:texture:doc-choir-story2",
			Stroke: StrokeOutcome, BackingKind: BackingClaim, CreatedAt: t0.Add(501 * time.Minute),
			JoinedEntities: []string{"entity:one_outlet"},
		},
	}
	snap.Citations[citationKey("ev:choir-cite-story", "ev:choir-only-base")] = Citation{
		FromEventID: "ev:choir-cite-story", ToEventID: "ev:choir-only-base", Kind: CiteTranscludes,
		CreatedAt: t0.Add(501 * time.Minute), AuthorEntityID: "desk:texture:doc-choir-story2",
	}
	for i := 0; i < 3; i++ {
		addSourceEvent(fmt.Sprintf("ev:cite-only-%d", i), CaptureDeskEntityID, []string{"entity:one_outlet"},
			fmt.Sprintf("src-cite-only-%d", i), "reuters.com", []string{"entity:one_outlet"}, t0.Add(time.Duration(510+i)*time.Minute))
	}

	// Owner-private events are skipped at the top of the scan.
	for i := 0; i < 3; i++ {
		pub := []string{"reuters.com", "apnews.com", "ft.com"}[i]
		srcID := fmt.Sprintf("src-private-evt-%d", i)
		snap.Sources[srcID] = Source{
			ID: srcID, BodyRef: "capture:" + srcID, OriginPublisher: pub,
			Mentions: []string{"entity:owned_private_topic"}, ArrivedAt: t0.Add(time.Duration(600+i) * time.Minute),
		}
		snap.Events[fmt.Sprintf("ev:private-%d", i)] = Event{
			Envelope: EventEnvelope{
				ID: fmt.Sprintf("ev:private-%d", i), AuthorEntityID: CaptureDeskEntityID,
				Stroke: StrokeOutcome, Tense: TenseNowcast, BackingKind: BackingSources,
				CreatedAt:      t0.Add(time.Duration(600+i) * time.Minute),
				JoinedEntities: []string{"entity:owned_private_topic"},
				TopicTags:      []string{"owner_private:secret"},
			},
		}
	}

	return snap
}

func TestDetectEmergentBeatsIndexedMatchesReference(t *testing.T) {
	t.Parallel()
	snap := buildNewsroomEmergentAllocFixture()
	idx := buildNewsroomIndex(snap)

	cases := []struct {
		minEvents  int
		minOutlets int
	}{
		{3, 2},
		{3, 3},
		{4, 2},
		{0, 0},
	}
	for _, tc := range cases {
		want := detectEmergentBeatsIndexedReference(idx, tc.minEvents, tc.minOutlets)
		got := detectEmergentBeatsIndexed(idx, tc.minEvents, tc.minOutlets)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("minEvents=%d minOutlets=%d:\n got=%#v\nwant=%#v", tc.minEvents, tc.minOutlets, got, want)
		}
		// Public entry point must agree with the frozen reference as well.
		gotDetect := DetectEmergentBeats(snap, tc.minEvents, tc.minOutlets)
		if !reflect.DeepEqual(gotDetect, want) {
			t.Fatalf("DetectEmergentBeats minEvents=%d minOutlets=%d:\n got=%#v\nwant=%#v", tc.minEvents, tc.minOutlets, gotDetect, want)
		}
	}

	want := detectEmergentBeatsIndexedReference(idx, 3, 2)
	slugs := make(map[string]bool, len(want))
	for _, p := range want {
		slugs[p.ProposedSlug] = true
	}
	for _, required := range []string{"battery-storage", "energy/tidal-turbines", "collision-topic", "coll-story-topic"} {
		if !slugs[required] {
			t.Fatalf("fixture missing expected proposal %q; got %v", required, slugs)
		}
	}
	for _, forbidden := range []string{"cast-tainted", "outcome-tainted", "fusion-reactor", "existing-cluster", "owned-solar", "power-grid"} {
		if slugs[forbidden] {
			t.Fatalf("fixture unexpectedly proposed %q: %#v", forbidden, want)
		}
	}
	if t.Failed() {
		return
	}
	// Owner-private and single-outlet clusters must be absent.
	for _, p := range want {
		if strings.Contains(p.ProposedSlug, "tainted") || strings.Contains(p.ProposedSlug, "one-outlet") {
			t.Fatalf("forbidden proposal leaked: %#v", p)
		}
	}
}

func TestDetectEmergentBeatsAllocationBudget(t *testing.T) {
	snap := buildNewsroomEmergentAllocFixture()
	idx := buildNewsroomIndex(snap)

	allocs := testing.AllocsPerRun(3, func() {
		clear(idx.outletsCache)
		_ = detectEmergentBeatsIndexed(idx, 3, 2)
	})
	if allocs > 500 {
		t.Fatalf("detectEmergentBeatsIndexed allocs/op = %.0f (> 500 budget; old code allocated ~8932)", allocs)
	}

	clear(idx.outletsCache)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_ = detectEmergentBeatsIndexed(idx, 3, 2)
	runtime.ReadMemStats(&after)
	allocBytes := after.TotalAlloc - before.TotalAlloc
	t.Logf("detectEmergentBeatsIndexed allocated %d bytes, %.0f allocs/op", allocBytes, allocs)
	if allocBytes > 96<<10 {
		t.Fatalf("detectEmergentBeatsIndexed allocated %d bytes (> 96 KiB budget; old code allocated ~690 KiB)", allocBytes)
	}
}

func TestDetectEmergentBeatsMultiSourceEventCached(t *testing.T) {
	t.Parallel()
	const k = 1000
	t0 := time.Date(2026, 12, 25, 6, 50, 0, 0, time.UTC)
	snap := &Snapshot{
		Entities: map[string]Entity{
			NewsroomFrontEntityID:    {ID: NewsroomFrontEntityID, Kind: EntityDesk, Label: NewsroomFrontEntityID, CreatedAt: t0, Metadata: map[string]string{NewsroomRoleKey: NewsroomRoleFront}},
			NewsroomOffbeatsEntityID: {ID: NewsroomOffbeatsEntityID, Kind: EntityDesk, Label: NewsroomOffbeatsEntityID, ParentEntityID: NewsroomFrontEntityID, CreatedAt: t0, Metadata: map[string]string{NewsroomRoleKey: NewsroomRoleOffbeats}},
		},
		Sources:       make(map[string]Source, k),
		Events:        make(map[string]Event, k+1),
		Backings:      make(map[string]Backing, k),
		Citations:     map[string]Citation{},
		Supersessions: map[string]string{},
		Settlements:   map[string]HorizonSettlement{},
	}
	snap.Events["ev-many-sources"] = Event{
		Envelope: EventEnvelope{
			ID:             "ev-many-sources",
			AuthorEntityID: CaptureDeskEntityID,
			Stroke:         StrokeOutcome,
			Tense:          TenseNowcast,
			BackingKind:    BackingSources,
			CreatedAt:      t0,
			JoinedEntities: []string{"entity:quantum_sensors"},
		},
	}
	pubs := []string{"reuters.com", "apnews.com", "bbc.com"}
	for i := 0; i < k; i++ {
		srcID := fmt.Sprintf("src-many-%04d", i)
		pub := pubs[i%len(pubs)]
		at := t0.Add(time.Duration(i) * time.Second)
		snap.Sources[srcID] = Source{
			ID:              srcID,
			BodyRef:         "capture:" + srcID,
			OriginPublisher: pub,
			Mentions:        []string{"entity:quantum_sensors"},
			ArrivedAt:       at,
		}
		snap.Backings[srcID] = Backing{
			SourceID:   srcID,
			EventID:    "ev-many-sources",
			AttachedAt: at,
			AttachedBy: CaptureDeskEntityID,
		}
		colID := fmt.Sprintf("ev-col-%04d", i)
		snap.Events[colID] = Event{
			Envelope: EventEnvelope{
				ID:             colID,
				AuthorEntityID: CaptureDeskEntityID,
				Stroke:         StrokeOutcome,
				Tense:          TenseNowcast,
				BackingKind:    BackingEvents,
				CreatedAt:      at,
				JoinedEntities: []string{"entity:quantum_sensors"},
			},
			Payload: &EventPayload{
				Collision: &CollisionSpec{
					CaptureSourceID: srcID,
					TargetEventID:   "ev-many-sources",
					Relation:        CollisionConfirms,
				},
			},
		}
	}

	idx := buildNewsroomIndex(snap)
	got := detectEmergentBeatsIndexed(idx, 3, 2)
	want := detectEmergentBeatsIndexedReference(idx, 3, 2)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("multi-source mismatch:\ngot:  %#v\nwant: %#v", got, want)
	}
	cached, ok := idx.outletsCache["ev-many-sources"]
	if !ok {
		t.Fatalf("ev-many-sources (0 cites, %d backings) was not cached in outletsCache", k)
	}
	wantOutlets := []string{"apnews.com", "bbc.com", "reuters.com"}
	if cached.ownerPrivateTouched || !reflect.DeepEqual(cached.outlets, wantOutlets) {
		t.Fatalf("cached ev-many-sources = {touched:%t outlets:%v}, want {touched:false outlets:%v}",
			cached.ownerPrivateTouched, cached.outlets, wantOutlets)
	}
}

func TestEmergentOutletsWalkMatchesLawL9Index(t *testing.T) {
	t.Parallel()
	snap := buildNewsroomEmergentAllocFixture()
	idx := buildNewsroomIndex(snap)
	l9 := newLawL9Index(snap)
	for id := range snap.Events {
		want := l9.underlyingOutlets(snap, id)
		got := idx.underlyingOutlets(id)
		if got.OwnerPrivateTouched != want.OwnerPrivateTouched || !reflect.DeepEqual(got.Outlets, want.Outlets) {
			t.Fatalf("underlyingOutlets(%q) = touched=%t outlets=%v, want touched=%t outlets=%v",
				id, got.OwnerPrivateTouched, got.Outlets, want.OwnerPrivateTouched, want.Outlets)
		}
	}
}

func TestOwnerPrivateSourceFastHelperMatches(t *testing.T) {
	t.Parallel()
	metas := []map[string]string{
		nil,
		{},
		{"owner_private": "true"},
		{"owner_private": " TRUE "},
		{"owner_private": "false"},
		{"provenance_labels": ""},
		{"provenance_labels": "owner_private:x"},
		{"provenance_labels": "public,owner_private:secret"},
		{"provenance_labels": "public, owner_private:trimmed "},
		{"provenance_labels": "public,private,owner_private:"},
		{"provenance_labels": "owner_private"},
		{"provenance_labels": "a,b,c"},
	}
	for _, meta := range metas {
		src := Source{ID: "s", Metadata: meta}
		if got, want := isOwnerPrivateSourceForIndex(src), IsOwnerPrivateSource(src); got != want {
			t.Fatalf("metadata %v: fast=%t want=%t", meta, got, want)
		}
	}
}

func BenchmarkDetectEmergentBeatsIndexed(b *testing.B) {
	snap := buildNewsroomEmergentAllocFixture()
	idx := buildNewsroomIndex(snap)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clear(idx.outletsCache)
		_ = detectEmergentBeatsIndexed(idx, 3, 2)
	}
}

func BenchmarkDetectEmergentBeats(b *testing.B) {
	snap := buildNewsroomEmergentAllocFixture()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = DetectEmergentBeats(snap, 3, 2)
	}
}

func BenchmarkDetectEmergentBeatsIndexedReference(b *testing.B) {
	snap := buildNewsroomEmergentAllocFixture()
	idx := buildNewsroomIndex(snap)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = detectEmergentBeatsIndexedReference(idx, 3, 2)
	}
}
