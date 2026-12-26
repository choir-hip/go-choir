package worldmachine

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// OutcomeView is the pure computed summary of a source-backed outcome event
// (spec section 4.4: span, entities, and mean vector computed from attached
// sources).
type OutcomeView struct {
	EventID   string    `json:"event_id"`
	SourceIDs []string  `json:"source_ids,omitempty"`
	Entities  []string  `json:"entities,omitempty"`
	Span      TimeSpan  `json:"span,omitempty"`
	Vector    []float64 `json:"vector,omitempty"`
}

// OutcomeEventView computes the span, mentioned entities, and mean vector of an
// outcome event purely from snap.Backings and snap.Sources (Law L1).
func OutcomeEventView(snap *Snapshot, eventID string) OutcomeView {
	if snap == nil {
		return OutcomeView{EventID: eventID}
	}
	var srcIDs []string
	for srcID, b := range snap.Backings {
		if b.EventID == eventID {
			srcIDs = append(srcIDs, srcID)
		}
	}
	return outcomeEventViewFromSourceIDs(snap, eventID, srcIDs)
}

func buildBackingsByEvent(snap snapReader) map[string][]string {
	if snap == nil || snap.backingCount() == 0 {
		return nil
	}
	if s, ok := snap.(*Snapshot); ok {
		if d := s.derivedFor(); d != nil {
			return d.getBackingsByEvent(s)
		}
	}
	byEvent := make(map[string][]string)
	snap.eachBacking(func(srcID string, b Backing) {
		byEvent[b.EventID] = append(byEvent[b.EventID], srcID)
	})
	return byEvent
}

func computeSortedBackingsByEvent(snap *Snapshot) map[string][]string {
	if snap == nil || len(snap.Backings) == 0 {
		return nil
	}
	byEvent := make(map[string][]string)
	for srcID, b := range snap.Backings {
		byEvent[b.EventID] = append(byEvent[b.EventID], srcID)
	}
	for _, list := range byEvent {
		if len(list) > 1 {
			slices.Sort(list)
		}
	}
	return byEvent
}

func getSupersededMap(snap *Snapshot) map[string]bool {
	if d := snap.derivedFor(); d != nil {
		return d.getSuperseded(snap)
	}
	return buildSupersededMap(snap)
}

func computeLessonEvents(snap *Snapshot) []Event {
	if snap == nil {
		return nil
	}
	var out []Event
	for _, ev := range snap.Events {
		if ev.Envelope.Stroke == StrokeLesson && ev.Payload != nil && ev.Payload.Lesson != nil {
			out = append(out, ev)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Envelope.ID < out[j].Envelope.ID
	})
	return out
}

func getLessonEvents(snap *Snapshot) []Event {
	if d := snap.derivedFor(); d != nil {
		return d.getLessons(snap)
	}
	return computeLessonEvents(snap)
}

func outcomeEventViewIndexed(snap snapReader, eventID string, backingsByEvent map[string][]string) OutcomeView {
	if snap == nil {
		return OutcomeView{EventID: eventID}
	}
	if backingsByEvent == nil {
		var ids []string
		snap.eachBacking(func(srcID string, b Backing) {
			if b.EventID == eventID {
				ids = append(ids, srcID)
			}
		})
		return outcomeEventViewFromSourceIDs(snap, eventID, ids)
	}
	rawIDs := backingsByEvent[eventID]
	if len(rawIDs) == 0 {
		return OutcomeView{EventID: eventID}
	}
	srcIDs := make([]string, len(rawIDs))
	copy(srcIDs, rawIDs)
	return outcomeEventViewFromSourceIDs(snap, eventID, srcIDs)
}

func outcomeEventViewFromSourceIDs(snap snapReader, eventID string, srcIDs []string) OutcomeView {
	out := OutcomeView{EventID: eventID}
	sort.Strings(srcIDs)
	out.SourceIDs = srcIDs

	entSet := make(map[string]struct{})
	var vecSum []float64
	vecCount := 0
	for _, srcID := range srcIDs {
		src, ok := snap.source(srcID)
		if !ok {
			continue
		}
		if out.Span.Start.IsZero() || src.ArrivedAt.Before(out.Span.Start) {
			out.Span.Start = src.ArrivedAt.UTC()
		}
		if out.Span.End.IsZero() || src.ArrivedAt.After(out.Span.End) {
			out.Span.End = src.ArrivedAt.UTC()
		}
		for _, ent := range src.Mentions {
			entSet[ent] = struct{}{}
		}
		if len(src.Vector) > 0 {
			if vecCount == 0 {
				vecSum = make([]float64, len(src.Vector))
			}
			if len(src.Vector) == len(vecSum) {
				for i, x := range src.Vector {
					vecSum[i] += x
				}
				vecCount++
			}
		}
	}
	if len(entSet) > 0 {
		out.Entities = make([]string, 0, len(entSet))
		for e := range entSet {
			out.Entities = append(out.Entities, e)
		}
		sort.Strings(out.Entities)
	}
	if vecCount > 0 {
		for i := range vecSum {
			vecSum[i] /= float64(vecCount)
		}
		out.Vector = vecSum
	}
	return out
}

// ForecastCheck is the pure evaluation of a forecast or lesson's claim under
// strict per-source Law L4 and Law L3 grace-buffered settlement.
type ForecastCheck struct {
	ForecastID      string             `json:"forecast_id"`
	Settled         bool               `json:"settled"`
	Settlement      *HorizonSettlement `json:"settlement,omitempty"`
	LiveMet         bool               `json:"live_met"`
	EffectiveMet    bool               `json:"effective_met"`
	WitnessSourceID string             `json:"witness_source_id,omitempty"`
	WitnessEventID  string             `json:"witness_event_id,omitempty"`
	Superseded      bool               `json:"superseded"`
	SupersededBy    string             `json:"superseded_by,omitempty"`
}

func isSelfOrAncestor(snap snapReader, actorID, targetDeskID string) bool {
	actorID = strings.TrimSpace(actorID)
	targetDeskID = strings.TrimSpace(targetDeskID)
	if actorID == "" || targetDeskID == "" {
		return false
	}
	if actorID == targetDeskID {
		return true
	}
	if snap == nil {
		return false
	}
	visited := map[string]bool{targetDeskID: true}
	cur := targetDeskID
	for {
		ent, ok := snap.entity(cur)
		if !ok {
			return false
		}
		parent := strings.TrimSpace(ent.ParentEntityID)
		if parent == "" || visited[parent] {
			return false
		}
		if parent == actorID {
			return true
		}
		visited[parent] = true
		cur = parent
	}
}

func supersederOf(snap snapReader, forecastID string) string {
	target, ok := snap.event(forecastID)
	if !ok || target.Envelope.Stroke != StrokeForecast {
		return ""
	}
	if supID, ok := snap.supersession(forecastID); ok && supID != "" {
		if ev, exists := snap.event(supID); exists &&
			ev.Envelope.Stroke == StrokeForecast &&
			ev.Envelope.AuthorEntityID == target.Envelope.AuthorEntityID &&
			ev.Envelope.SupersedesEventID == forecastID {
			return supID
		}
	}
	return ""
}

func sourceMatchesForecast(fc Event, src Source) bool {
	// Strict per-source Law L4: the source itself must arrive strictly AFTER
	// the forecast's call time, within the forecast span and horizon, and
	// itself mention at least one joined entity.
	if !src.ArrivedAt.After(fc.Envelope.CreatedAt) {
		return false
	}
	if !fc.Envelope.Span.Start.IsZero() && src.ArrivedAt.Before(fc.Envelope.Span.Start) {
		return false
	}
	horizon := fc.EffectiveHorizon()
	if !horizon.IsZero() && src.ArrivedAt.After(horizon) {
		return false
	}
	if !fc.Envelope.Span.End.IsZero() && src.ArrivedAt.After(fc.Envelope.Span.End) {
		return false
	}
	if len(fc.Envelope.JoinedEntities) == 0 || len(src.Mentions) == 0 {
		return false
	}
	return hasIntersection(fc.Envelope.JoinedEntities, src.Mentions)
}

// hasIntersection compares pairwise: both lists are a handful of entity IDs,
// and callers run it once per candidate source, so it must not allocate.
func hasIntersection(a, b []string) bool {
	for _, y := range b {
		if slices.Contains(a, y) {
			return true
		}
	}
	return false
}

func intersection(a, b []string) []string {
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(a))
	for _, x := range a {
		set[x] = struct{}{}
	}
	var out []string
	seen := make(map[string]struct{})
	for _, y := range b {
		if _, ok := set[y]; ok {
			if _, dup := seen[y]; !dup {
				seen[y] = struct{}{}
				out = append(out, y)
			}
		}
	}
	sort.Strings(out)
	return out
}

// attachedSource is what a forecast check reads of one attached source.
type attachedSource struct {
	arrivedAt time.Time
	id        string
	eventID   string
}

// entitySources holds the attached sources mentioning one entity. They are
// ordered by (arrival, ID) on the first check that reads them: most entities
// are never asked about.
type entitySources struct {
	ordered bool
	items   []attachedSource
}

// sourceIndex maps an entity ID to its attached sources. It belongs to one
// goroutine (or is pre-sorted inside snapshotDerived for shared read-only use).
type sourceIndex map[string]*entitySources

// witnessLookup finds the earliest attached source witnessing a forecast for an entity.
type witnessLookup interface {
	firstWitness(fc Event, ent string) (attachedSource, bool)
}

// layeredSourceIndex combines the immutable cached base index with a
// per-goroutine extra sourceIndex holding staged additions.
type layeredSourceIndex struct {
	base  sourceSegments
	extra sourceIndex
}

func (l layeredSourceIndex) firstWitness(fc Event, ent string) (attachedSource, bool) {
	b, okB := l.base.firstWitness(fc, ent)
	e, okE := l.extra.firstWitness(fc, ent)
	switch {
	case okB && okE:
		if compareAttachedSources(e, b) < 0 {
			return e, true
		}
		return b, true
	case okB:
		return b, true
	case okE:
		return e, true
	default:
		return attachedSource{}, false
	}
}

func buildSourcesByEntity(snap snapReader) witnessLookup {
	if s, ok := snap.(*Snapshot); ok {
		if d := s.derivedFor(); d != nil {
			return d.getSources(s)
		}
	}
	return computeSourcesByEntityFor(snap, nil)
}

// buildSourcesByEntityFor is buildSourcesByEntity restricted to the entities in
// only (nil for all): a forecast check reads just its joined entities.
func buildSourcesByEntityFor(snap snapReader, only map[string]bool) witnessLookup {
	if only == nil {
		if s, ok := snap.(*Snapshot); ok {
			if d := s.derivedFor(); d != nil {
				return d.getSources(s)
			}
		}
	}
	return computeSourcesByEntityFor(snap, only)
}

func computeSourcesByEntityFor(snap snapReader, only map[string]bool) sourceIndex {
	if snap == nil || snap.backingCount() == 0 {
		return nil
	}
	byEnt := make(sourceIndex)
	snap.eachBacking(func(srcID string, b Backing) {
		src, ok := snap.source(srcID)
		if !ok {
			return
		}
		if only == nil {
			byEnt.add(src, b.EventID)
			return
		}
		item := attachedSource{arrivedAt: src.ArrivedAt, id: src.ID, eventID: b.EventID}
		for _, ent := range src.Mentions {
			if only[ent] {
				byEnt.append(ent, item)
			}
		}
	})
	return byEnt
}

// add indexes one source attached to eventID under every entity it mentions.
func (idx sourceIndex) add(src Source, eventID string) {
	item := attachedSource{arrivedAt: src.ArrivedAt, id: src.ID, eventID: eventID}
	for _, ent := range src.Mentions {
		idx.append(ent, item)
	}
}

func (idx sourceIndex) append(ent string, item attachedSource) {
	list := idx[ent]
	if list == nil {
		list = &entitySources{}
		idx[ent] = list
	}
	list.items = append(list.items, item)
	list.ordered = false
}

func compareAttachedSources(a, b attachedSource) int {
	if c := a.arrivedAt.Compare(b.arrivedAt); c != 0 {
		return c
	}
	return strings.Compare(a.id, b.id)
}

// firstWitness returns the earliest-arriving source, then the smallest ID, that
// mentions ent and arrived inside fc's bounds: the bounds of
// sourceMatchesForecast, whose entity test the index already answers.
func (idx sourceIndex) firstWitness(fc Event, ent string) (attachedSource, bool) {
	list := idx[ent]
	if list == nil {
		return attachedSource{}, false
	}
	if !list.ordered {
		slices.SortFunc(list.items, compareAttachedSources)
		list.ordered = true
	}
	created, span, horizon := fc.Envelope.CreatedAt, fc.Envelope.Span, fc.EffectiveHorizon()
	i := sort.Search(len(list.items), func(i int) bool {
		at := list.items[i].arrivedAt
		return at.After(created) && (span.Start.IsZero() || !at.Before(span.Start))
	})
	if i == len(list.items) {
		return attachedSource{}, false
	}
	// Every later source arrived no earlier, so if this one is past an upper
	// bound they all are.
	first := list.items[i]
	if !horizon.IsZero() && first.arrivedAt.After(horizon) {
		return attachedSource{}, false
	}
	if !span.End.IsZero() && first.arrivedAt.After(span.End) {
		return attachedSource{}, false
	}
	return first, true
}

func checkForecastIndexed(snap snapReader, fc Event, sources witnessLookup) ForecastCheck {
	forecastID := fc.Envelope.ID
	chk := ForecastCheck{ForecastID: forecastID}
	if supBy := supersederOf(snap, forecastID); supBy != "" {
		chk.Superseded = true
		chk.SupersededBy = supBy
	}

	var witness attachedSource
	found := false
	for _, ent := range fc.Envelope.JoinedEntities {
		cand, ok := sources.firstWitness(fc, ent)
		if ok && (!found || compareAttachedSources(cand, witness) < 0) {
			witness, found = cand, true
		}
	}
	if found {
		chk.LiveMet = true
		chk.WitnessSourceID = witness.id
		chk.WitnessEventID = witness.eventID
	}

	if st, settled := snap.settlement(forecastID); settled {
		stCopy := st
		chk.Settled = true
		chk.Settlement = &stCopy
		chk.EffectiveMet = st.Verdict == VerdictMet
	} else {
		chk.EffectiveMet = chk.LiveMet
	}
	return chk
}

func intersectionWithSet(set map[string]struct{}, b []string) []string {
	if len(set) == 0 || len(b) == 0 {
		return nil
	}
	var out []string
	var seen map[string]struct{}
	for _, y := range b {
		if _, ok := set[y]; ok {
			if seen == nil {
				seen = make(map[string]struct{}, 4)
			}
			if _, dup := seen[y]; !dup {
				seen[y] = struct{}{}
				out = append(out, y)
			}
		}
	}
	if len(out) > 1 {
		sort.Strings(out)
	}
	return out
}

// CheckForecast evaluates forecastID purely from snap (Law L1, L3, L4, L5).
// LiveMet reflects the strict per-source L4 witness across all currently
// attached sources (matching SWitness in FourStroke.tla). EffectiveMet locks to
// the stamped HorizonSettlement once settled so verdicts never flip (Law L3),
// while keeping LiveMet inspectable over the preserved raw append-only sources.
func CheckForecast(snap *Snapshot, forecastID string) (ForecastCheck, error) {
	if snap == nil {
		return ForecastCheck{}, fmt.Errorf("%w: nil snapshot", ErrInvalidInput)
	}
	fc, ok := snap.Events[forecastID]
	if !ok {
		return ForecastCheck{}, fmt.Errorf("%w: forecast %s", ErrNotFound, forecastID)
	}
	chk := ForecastCheck{ForecastID: forecastID}
	if supBy := supersederOf(snap, forecastID); supBy != "" {
		chk.Superseded = true
		chk.SupersededBy = supBy
	}

	// Deterministic earliest-arriving, then lexicographically smallest witness.
	var witnessSource Source
	var witnessEventID string
	found := false
	for srcID, b := range snap.Backings {
		src, ok := snap.Sources[srcID]
		if !ok {
			continue
		}
		if !sourceMatchesForecast(fc, src) {
			continue
		}
		if !found || src.ArrivedAt.Before(witnessSource.ArrivedAt) || (src.ArrivedAt.Equal(witnessSource.ArrivedAt) && src.ID < witnessSource.ID) {
			found = true
			witnessSource = src
			witnessEventID = b.EventID
		}
	}
	if found {
		chk.LiveMet = true
		chk.WitnessSourceID = witnessSource.ID
		chk.WitnessEventID = witnessEventID
	}

	if st, settled := snap.Settlements[forecastID]; settled {
		stCopy := st
		chk.Settled = true
		chk.Settlement = &stCopy
		chk.EffectiveMet = st.Verdict == VerdictMet
	} else {
		chk.EffectiveMet = chk.LiveMet
	}
	return chk, nil
}

// DeliveryMatch describes one eligible forecast subscription matched by a source.
// When SuppressDeliver is true (sender == receiver), Law L8 forbids emitting a
// desk-to-desk deliver inbox record while the host wake still proceeds,
// matching DoMatch in FourStroke.tla.
type DeliveryMatch struct {
	SourceID        string   `json:"source_id"`
	ForecastEventID string   `json:"forecast_event_id"`
	ReceiverDeskID  string   `json:"receiver_desk_id"`
	SenderEntityID  string   `json:"sender_entity_id,omitempty"`
	MatchedEntities []string `json:"matched_entities"`
	SuppressDeliver bool     `json:"suppress_deliver,omitempty"`
}

// MatchSource returns every live, unsuperseded, unsettled forecast subscribed
// to sourceID under strict per-source Law L4 and Law L8. When senderEntityID is
// empty it defaults to src.SourceDeskID; when sender == forecast author,
// SuppressDeliver is set true (suppressing the L8 self-delivery while keeping
// the host wake, matching FourStroke.tla). Works on sealed forecasts because
// routing uses Envelope fields only.
func MatchSource(snap *Snapshot, sourceID, senderEntityID string) []DeliveryMatch {
	if snap == nil {
		return nil
	}
	src, ok := snap.Sources[sourceID]
	if !ok {
		return nil
	}
	senderEntityID = strings.TrimSpace(senderEntityID)
	if senderEntityID == "" {
		senderEntityID = strings.TrimSpace(src.SourceDeskID)
	}

	var out []DeliveryMatch
	for _, ev := range snap.Events {
		if ev.Envelope.Stroke != StrokeForecast {
			continue
		}
		if IsCaptureCompressionEvent(ev) || IsBeatStructuralEvent(ev) {
			continue
		}
		if _, settled := snap.Settlements[ev.Envelope.ID]; settled {
			continue
		}
		if supersederOf(snap, ev.Envelope.ID) != "" {
			continue
		}
		if !sourceMatchesForecast(ev, src) {
			continue
		}
		suppress := senderEntityID != "" && senderEntityID == ev.Envelope.AuthorEntityID
		out = append(out, DeliveryMatch{
			SourceID:        src.ID,
			ForecastEventID: ev.Envelope.ID,
			ReceiverDeskID:  ev.Envelope.AuthorEntityID,
			SenderEntityID:  senderEntityID,
			MatchedEntities: intersection(ev.Envelope.JoinedEntities, src.Mentions),
			SuppressDeliver: suppress,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ForecastEventID < out[j].ForecastEventID
	})
	return out
}

// effectiveEventGeometry returns an event's entities, span, and vector
// combining Envelope fields with OutcomeEventView for source-backed events.
func effectiveEventGeometry(snap *Snapshot, ev Event) (entities []string, span TimeSpan, vec []float64) {
	return effectiveEventGeometryIndexed(snap, ev, nil)
}

func effectiveEventGeometryIndexed(snap snapReader, ev Event, backingsByEvent map[string][]string) (entities []string, span TimeSpan, vec []float64) {
	var ids []string
	if ev.Envelope.BackingKind == BackingSources {
		ids = backingIDsOf(snap, ev.Envelope.ID, backingsByEvent)
	}
	return eventGeometry(snap, ev, ids)
}

// backingIDsOf is eventID's attached sources from backingsByEvent, or from a
// scan of snap when that is nil.
func backingIDsOf(snap snapReader, eventID string, backingsByEvent map[string][]string) []string {
	if backingsByEvent != nil {
		return backingsByEvent[eventID]
	}
	var ids []string
	snap.eachBacking(func(srcID string, b Backing) {
		if b.EventID == eventID {
			ids = append(ids, srcID)
		}
	})
	return ids
}

// eventGeometry is effectiveEventGeometryIndexed given ev's attached sources,
// which are read only for a source-backed event.
func eventGeometry(snap snapReader, ev Event, sourceIDs []string) (entities []string, span TimeSpan, vec []float64) {
	span = ev.Envelope.Span
	vec = ev.Envelope.Vector
	var mentioned []string
	if ev.Envelope.BackingKind == BackingSources {
		ov := sourceGeometry(snap, sourceIDs)
		mentioned = ov.mentions
		if !ov.span.Start.IsZero() {
			span = ov.span
		}
		if len(vec) == 0 && len(ov.vec) > 0 {
			vec = ov.vec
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
	return geometryEntities(ev.Envelope.JoinedEntities, mentioned), span, vec
}

// geometryEntities is the sorted, distinct union of joined and mentioned, nil
// when both are empty. When joined is already sorted and distinct and covers
// mentioned it is returned as is, capped so an append cannot write into it: the
// caller must not change the elements.
func geometryEntities(joined, mentioned []string) []string {
	ordered := true
	for i := 1; i < len(joined); i++ {
		if joined[i-1] >= joined[i] {
			ordered = false
			break
		}
	}
	if ordered {
		for _, e := range mentioned {
			if _, found := slices.BinarySearch(joined, e); !found {
				ordered = false
				break
			}
		}
	}
	if ordered {
		if len(joined) == 0 {
			return nil
		}
		return joined[:len(joined):len(joined)]
	}
	out := make([]string, 0, len(joined)+len(mentioned))
	out = append(append(out, joined...), mentioned...)
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) == 0 {
		return nil
	}
	return out
}

type sourceBackedGeometry struct {
	mentions []string // of every attached source, unsorted, may repeat
	span     TimeSpan
	vec      []float64
}

// sourceGeometry is the mentions, span and mean vector OutcomeEventView reads
// from an event's attached sources, without its sets and copies when the event
// has one source.
func sourceGeometry(snap snapReader, ids []string) (g sourceBackedGeometry) {
	// The mean vector and a zero arrival time depend on the order, which is
	// by source ID.
	if len(ids) > 1 && !slices.IsSorted(ids) {
		ids = slices.Clone(ids)
		slices.Sort(ids)
	}
	var (
		vecSum   []float64
		vecCount int
		first    []float64
	)
	if len(ids) > 1 {
		totalMentions := 0
		for _, id := range ids {
			if src, ok := snap.source(id); ok {
				totalMentions += len(src.Mentions)
			}
		}
		if totalMentions > 0 {
			g.mentions = make([]string, 0, totalMentions)
		}
	}
	for _, id := range ids {
		src, ok := snap.source(id)
		if !ok {
			continue
		}
		if g.span.Start.IsZero() || src.ArrivedAt.Before(g.span.Start) {
			g.span.Start = src.ArrivedAt.UTC()
		}
		if g.span.End.IsZero() || src.ArrivedAt.After(g.span.End) {
			g.span.End = src.ArrivedAt.UTC()
		}
		if len(ids) == 1 {
			g.mentions = src.Mentions
		} else {
			g.mentions = append(g.mentions, src.Mentions...)
		}
		if len(src.Vector) == 0 {
			continue
		}
		switch {
		case vecCount == 0:
			first, vecCount = src.Vector, 1
		case len(src.Vector) == len(first):
			if vecSum == nil {
				vecSum = slices.Clone(first)
			}
			for i, x := range src.Vector {
				vecSum[i] += x
			}
			vecCount++
		}
	}
	switch {
	case vecSum != nil:
		for i := range vecSum {
			vecSum[i] /= float64(vecCount)
		}
		g.vec = vecSum
	case vecCount == 1:
		g.vec = first[:len(first):len(first)]
	}
	return g
}

func spansOverlap(a, b TimeSpan) bool {
	if a.Start.IsZero() || b.Start.IsZero() {
		return true
	}
	aEnd := a.End
	if aEnd.IsZero() {
		aEnd = a.Start
	}
	bEnd := b.End
	if bEnd.IsZero() {
		bEnd = b.Start
	}
	return !aEnd.Before(b.Start) && !bEnd.Before(a.Start)
}

func spanContains(outer, inner TimeSpan) bool {
	if outer.Start.IsZero() || inner.Start.IsZero() {
		return false
	}
	outerEnd := outer.End
	if outerEnd.IsZero() {
		outerEnd = outer.Start
	}
	innerEnd := inner.End
	if innerEnd.IsZero() {
		innerEnd = inner.Start
	}
	return !inner.Start.Before(outer.Start) && !innerEnd.After(outerEnd)
}

// CoOccurrence describes two events sharing entities and overlapping spans (R68).
type CoOccurrence struct {
	EventID        string   `json:"event_id"`
	SharedEntities []string `json:"shared_entities"`
	ContainsOther  bool     `json:"contains_other"`
	ContainedBy    bool     `json:"contained_by"`
}

// CoOccurrences computes all events sharing at least one entity and overlapping
// time span with eventID (R68; pure function, no stored meta-edges).
func CoOccurrences(snap *Snapshot, eventID string) []CoOccurrence {
	if snap == nil {
		return nil
	}
	base, ok := snap.Events[eventID]
	if !ok {
		return nil
	}
	backingsByEvent := buildBackingsByEvent(snap)
	baseEnts, baseSpan, _ := effectiveEventGeometryIndexed(snap, base, backingsByEvent)
	if len(baseEnts) == 0 {
		return nil
	}
	var out []CoOccurrence
	for id, ev := range snap.Events {
		if id == eventID {
			continue
		}
		ents, span, _ := effectiveEventGeometryIndexed(snap, ev, backingsByEvent)
		shared := intersection(baseEnts, ents)
		if len(shared) == 0 || !spansOverlap(baseSpan, span) {
			continue
		}
		out = append(out, CoOccurrence{
			EventID:        id,
			SharedEntities: shared,
			ContainsOther:  spanContains(baseSpan, span),
			ContainedBy:    spanContains(span, baseSpan),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].SharedEntities) != len(out[j].SharedEntities) {
			return len(out[i].SharedEntities) > len(out[j].SharedEntities)
		}
		return out[i].EventID < out[j].EventID
	})
	return out
}

// CosineSimilarity computes cosine similarity in [-1, 1] between two equal-length
// non-zero vectors. Returns 0 when lengths differ or either vector has zero norm.
func CosineSimilarity(a, b []float64) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		dot += a[i] * b[i]
		normA += a[i] * a[i]
		normB += b[i] * b[i]
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	sim := dot / (math.Sqrt(normA) * math.Sqrt(normB))
	if math.IsNaN(sim) || math.IsInf(sim, 0) {
		return 0
	}
	return sim
}

// VirtualEdge is a computed vector-similarity edge (R69).
type VirtualEdge struct {
	TargetKind string  `json:"target_kind"` // "event" or "source"
	TargetID   string  `json:"target_id"`
	Similarity float64 `json:"similarity"`
}

// VirtualVectorEdges returns events and sources whose embedding vectors have
// cosine similarity >= minSimilarity with queryVector (R69).
func VirtualVectorEdges(snap *Snapshot, queryVector []float64, minSimilarity float64, limit int) []VirtualEdge {
	if snap == nil || len(queryVector) == 0 {
		return nil
	}
	backingsByEvent := buildBackingsByEvent(snap)
	var out []VirtualEdge
	for id, ev := range snap.Events {
		_, _, vec := effectiveEventGeometryIndexed(snap, ev, backingsByEvent)
		if len(vec) != len(queryVector) {
			continue
		}
		if sim := CosineSimilarity(queryVector, vec); sim >= minSimilarity {
			out = append(out, VirtualEdge{TargetKind: "event", TargetID: id, Similarity: sim})
		}
	}
	for id, src := range snap.Sources {
		if len(src.Vector) != len(queryVector) {
			continue
		}
		if sim := CosineSimilarity(queryVector, src.Vector); sim >= minSimilarity {
			out = append(out, VirtualEdge{TargetKind: "source", TargetID: id, Similarity: sim})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Similarity != out[j].Similarity {
			return out[i].Similarity > out[j].Similarity
		}
		if out[i].TargetKind != out[j].TargetKind {
			return out[i].TargetKind < out[j].TargetKind
		}
		return out[i].TargetID < out[j].TargetID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// NeighborhoodQuery specifies the local region for unified neighborhood retrieval
// (R51 capture local-region compression + R65 Texture overlap/prediction lookup).
type NeighborhoodQuery struct {
	Entities       []string
	TopicTags      []string
	Vector         []float64
	MinSimilarity  float64
	Window         *TimeSpan
	ExcludeEventID string
	Limit          int
}

// NeighborhoodItem is one ranked event in a Neighborhood result.
type NeighborhoodItem struct {
	Event            Event          `json:"event"`
	SharedEntities   []string       `json:"shared_entities,omitempty"`
	SharedTopics     []string       `json:"shared_topics,omitempty"`
	VectorSimilarity float64        `json:"vector_similarity,omitempty"`
	RankScore        float64        `json:"rank_score"`
	Check            *ForecastCheck `json:"check,omitempty"`
}

// Neighborhood returns ranked events sharing entities, topic tags, or virtual
// vector similarity with query (R51, R65, R69).
func Neighborhood(snap *Snapshot, query NeighborhoodQuery) []NeighborhoodItem {
	return neighborhoodFiltered(snap, query, nil, nil)
}

func neighborhoodFiltered(snap *Snapshot, query NeighborhoodQuery, filter func(Event) bool, backingsByEvent map[string][]string) []NeighborhoodItem {
	if snap == nil {
		return nil
	}
	if backingsByEvent == nil {
		backingsByEvent = buildBackingsByEvent(snap)
	}
	return rankNeighborhood(snap, query, filter,
		func(_, _ []string, _ bool, visit func(string, Event)) {
			for key, ev := range snap.Events {
				visit(key, ev)
			}
		},
		func(_ string, ev Event) ([]string, TimeSpan, []float64) {
			return effectiveEventGeometryIndexed(snap, ev, backingsByEvent)
		},
		func() witnessLookup { return buildSourcesByEntity(snap) })
}

// neighborhoodCandidates calls visit at most once per event, and at least for
// every event of snap.Events that can match the query.
type neighborhoodCandidates func(entities, tags []string, hasVector bool, visit func(key string, ev Event))

// rankNeighborhood is the one ranking of a neighbourhood: the full scan and a
// batch's region index differ only in which events they offer and where the
// geometry comes from.
func rankNeighborhood(
	snap snapReader,
	query NeighborhoodQuery,
	filter func(Event) bool,
	candidates neighborhoodCandidates,
	geometry func(key string, ev Event) ([]string, TimeSpan, []float64),
	sources func() witnessLookup,
) []NeighborhoodItem {
	qEnts := normalizeIDs(query.Entities)
	qTags := normalizeIDs(query.TopicTags)
	qEntSet := make(map[string]struct{}, len(qEnts))
	for _, e := range qEnts {
		qEntSet[e] = struct{}{}
	}
	qTagSet := make(map[string]struct{}, len(qTags))
	for _, t := range qTags {
		qTagSet[t] = struct{}{}
	}
	// Only the events that survive the limit are copied into items.
	type hit struct {
		key, id   string
		entities  []string
		sim, rank float64
	}
	compareHits := func(a, b hit) int {
		if a.rank != b.rank {
			if a.rank > b.rank {
				return -1
			}
			return 1
		}
		return strings.Compare(a.id, b.id)
	}
	// With a limit, hits stays ordered and holds only the best so far.
	var hits []hit

	candidates(qEnts, qTags, len(query.Vector) > 0, func(key string, ev Event) {
		if key == query.ExcludeEventID {
			return
		}
		if filter != nil && !filter(ev) {
			return
		}
		ents, span, vec := geometry(key, ev)
		if query.Window != nil && !spansOverlap(*query.Window, span) {
			return
		}
		nEnts := countShared(qEntSet, ents)
		nTags := countShared(qTagSet, ev.Envelope.TopicTags)
		var sim float64
		if len(query.Vector) > 0 && len(vec) == len(query.Vector) {
			sim = CosineSimilarity(query.Vector, vec)
		}
		matchedByVec := len(query.Vector) > 0 && sim >= query.MinSimilarity && sim > 0
		if nEnts == 0 && nTags == 0 && !matchedByVec {
			return
		}
		rank := float64(nEnts)*2.0 + float64(nTags)*0.5
		if sim > 0 {
			rank += sim
		}
		h := hit{key: key, id: ev.Envelope.ID, entities: ents, sim: sim, rank: rank}
		if query.Limit <= 0 {
			hits = append(hits, h)
			return
		}
		full := len(hits) == query.Limit
		if full && compareHits(h, hits[len(hits)-1]) >= 0 {
			return
		}
		i, _ := slices.BinarySearchFunc(hits, h, compareHits)
		if full {
			hits = hits[:len(hits)-1]
		}
		hits = slices.Insert(hits, i, h)
	})
	if query.Limit <= 0 {
		slices.SortFunc(hits, compareHits)
	}
	if len(hits) == 0 {
		return nil
	}
	out := make([]NeighborhoodItem, len(hits))
	var sourcesByEntity witnessLookup
	builtSources := false
	for i, h := range hits {
		ev, _ := snap.event(h.key)
		out[i] = NeighborhoodItem{
			Event:            ev,
			SharedEntities:   intersectionWithSet(qEntSet, h.entities),
			SharedTopics:     intersectionWithSet(qTagSet, ev.Envelope.TopicTags),
			VectorSimilarity: h.sim,
			RankScore:        h.rank,
		}
		if ev.Envelope.Stroke == StrokeForecast || ev.Envelope.Stroke == StrokeLesson {
			if !builtSources {
				sourcesByEntity = sources()
				builtSources = true
			}
			chk := checkForecastIndexed(snap, ev, sourcesByEntity)
			out[i].Check = &chk
		}
	}
	return out
}

// OutletCorroboration is the Law L9 underlying external-outlet audit for an event.
type OutletCorroboration struct {
	EventID       string   `json:"event_id"`
	Outlets       []string `json:"outlets,omitempty"`
	VisitedEvents []string `json:"visited_events,omitempty"`
	// OwnerPrivateTouched reports that the direct or transitive traversal
	// reached an owner-private source or owner-private event. Such provenance
	// never counts toward Law L9 corroboration, and emergent-beat proposals
	// touching it are rejected.
	OwnerPrivateTouched bool `json:"owner_private_touched,omitempty"`
}

// Corroborated reports whether the event rests on at least minOutlets distinct
// independent original external publishers (Law L9: default CorroborationMinOutlets = 2).
func (o OutletCorroboration) Corroborated(minOutlets int) bool {
	if minOutlets <= 0 {
		minOutlets = CorroborationMinOutlets
	}
	return len(o.Outlets) >= minOutlets
}

// lawL9Index prebuilds the backing and corroborating-citation indexes Law L9
// walks, so callers that audit many events against one snapshot (the emergent
// beat detector and promoter) share one exact traversal without rebuilding the
// citation index per call.
type lawL9Index struct {
	backingsByEvent map[string][]string
	citesByFrom     map[string][]string
}

func newLawL9Index(snap *Snapshot) *lawL9Index {
	idx := &lawL9Index{
		backingsByEvent: make(map[string][]string),
		citesByFrom:     make(map[string][]string),
	}
	if snap == nil {
		return idx
	}
	for srcID, b := range snap.Backings {
		idx.backingsByEvent[b.EventID] = append(idx.backingsByEvent[b.EventID], srcID)
	}
	for evID := range idx.backingsByEvent {
		sort.Strings(idx.backingsByEvent[evID])
	}
	for _, c := range snap.Citations {
		// Law L9: only content/transclusion citations authored by the citing
		// event's own author propagate external outlet corroboration, and an
		// owner-private citing event never contributes shared provenance.
		if !isCorroboratingCitation(c.Kind) {
			continue
		}
		fromEv, ok := snap.Events[c.FromEventID]
		if !ok || IsOwnerPrivateEvent(fromEv) {
			continue
		}
		if strings.TrimSpace(c.AuthorEntityID) == "" || strings.TrimSpace(c.AuthorEntityID) != fromEv.Envelope.AuthorEntityID {
			continue
		}
		idx.citesByFrom[c.FromEventID] = append(idx.citesByFrom[c.FromEventID], c.ToEventID)
	}
	for fromID := range idx.citesByFrom {
		sort.Strings(idx.citesByFrom[fromID])
	}
	return idx
}

// underlyingOutlets walks backs and cites recursively (cycle-safe) using the
// prebuilt index. It collects every distinct independent external
// OriginPublisher and records whether any direct or transitive source/event in
// the traversal was owner-private.
func (idx *lawL9Index) underlyingOutlets(snap *Snapshot, eventID string) OutletCorroboration {
	res := OutletCorroboration{EventID: eventID}
	if snap == nil || idx == nil || eventID == "" {
		return res
	}
	rootEv, ok := snap.Events[eventID]
	if !ok {
		return res
	}
	if IsOwnerPrivateEvent(rootEv) {
		res.OwnerPrivateTouched = true
		return res
	}

	visited := make(map[string]bool)
	outlets := make(map[string]struct{})
	queue := []string{eventID}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if visited[cur] {
			continue
		}
		visited[cur] = true

		for _, srcID := range idx.backingsByEvent[cur] {
			src, ok := snap.Sources[srcID]
			if !ok {
				continue
			}
			// Owner-private sources never count toward L9 corroboration or
			// leak into publication hold messages; record that the
			// provenance was touched so callers can reject it.
			if IsOwnerPrivateSource(src) {
				res.OwnerPrivateTouched = true
				continue
			}
			// Internal Choir desk source or Choir-owned host never counts as an
			// independent external outlet (Law L9).
			if strings.TrimSpace(src.SourceDeskID) != "" {
				continue
			}
			// Sanitize through the same publisher-key rule as
			// PromoteEmergentBeat and story_publish so platform hosts
			// (github.com), shorteners, aggregators and Choir-owned hosts
			// never count as independent external outlets.
			if pub := sanitizeExternalPublisher(src.OriginPublisher); pub != "" {
				outlets[pub] = struct{}{}
			}
		}

		for _, nxt := range idx.citesByFrom[cur] {
			if visited[nxt] {
				continue
			}
			nxtEv, exists := snap.Events[nxt]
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

	res.VisitedEvents = make([]string, 0, len(visited))
	for id := range visited {
		res.VisitedEvents = append(res.VisitedEvents, id)
	}
	sort.Strings(res.VisitedEvents)

	if len(outlets) > 0 {
		res.Outlets = make([]string, 0, len(outlets))
		for pub := range outlets {
			res.Outlets = append(res.Outlets, pub)
		}
		sort.Strings(res.Outlets)
	}
	return res
}

// UnderlyingOutlets walks backs and cites recursively (with cycle protection)
// from eventID to collect every distinct independent external OriginPublisher.
// Sources with non-empty SourceDeskID are internal Choir artifacts and do NOT
// self-count as external outlets; cited Choir stories count strictly as their
// underlying external outlets (Law L9, ratified 2026-12-16).
func UnderlyingOutlets(snap *Snapshot, eventID string) OutletCorroboration {
	return newLawL9Index(snap).underlyingOutlets(snap, eventID)
}

// CitedBy is the pure inverse citation index over snap.Citations returning
// every citation pointing to eventID (filtered by kinds when non-empty),
// strictly excluding owner-private citing events (Laws L1, L5, L7, R84).
// Late citations stack passively in the store without waking old stories and
// surface lazily whenever CitedBy is queried.
func CitedBy(snap *Snapshot, eventID string, kinds []string) []Citation {
	if snap == nil || strings.TrimSpace(eventID) == "" {
		return nil
	}
	eventID = strings.TrimSpace(eventID)
	var kindSet map[string]bool
	if len(kinds) > 0 {
		kindSet = make(map[string]bool, len(kinds))
		for _, k := range kinds {
			if nk := strings.TrimSpace(k); nk != "" {
				kindSet[nk] = true
			}
		}
	}
	var out []Citation
	for _, c := range snap.Citations {
		if c.ToEventID != eventID {
			continue
		}
		if len(kindSet) > 0 && !kindSet[strings.TrimSpace(c.Kind)] {
			continue
		}
		fromEv, ok := snap.Events[c.FromEventID]
		if !ok || IsOwnerPrivateEvent(fromEv) {
			continue
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		if out[i].FromEventID != out[j].FromEventID {
			return out[i].FromEventID < out[j].FromEventID
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

// ActiveLesson is one active, unretracted world-modeling lesson applicable to a
// desk (either authored for the desk or handed down from an ancestor desk, R28),
// annotated with its own forecast evaluation (R55).
type ActiveLesson struct {
	Event     Event         `json:"event"`
	Inherited bool          `json:"inherited"`
	FromDesk  string        `json:"from_desk"`
	Check     ForecastCheck `json:"check"`
}

// WorldModelLessons returns every active, unretracted world-modeling lesson for
// deskEntityID plus lessons handed down from ancestor desks via
// Entity.ParentEntityID (cycle-guarded, R28). Lessons are about world modeling,
// separate from SourceTrust (ratified 2026-12-16).
func WorldModelLessons(snap *Snapshot, deskEntityID string) []ActiveLesson {
	if snap == nil || strings.TrimSpace(deskEntityID) == "" {
		return nil
	}
	deskEntityID = strings.TrimSpace(deskEntityID)

	// Walk desk lineage (self -> parent -> grandparent ...), cycle-guarded.
	lineage := map[string]bool{deskEntityID: true}
	cur := deskEntityID
	for {
		ent, ok := snap.Entities[cur]
		if !ok || strings.TrimSpace(ent.ParentEntityID) == "" {
			break
		}
		parent := strings.TrimSpace(ent.ParentEntityID)
		if lineage[parent] {
			break
		}
		lineage[parent] = true
		cur = parent
	}

	lessons := getLessonEvents(snap)
	if len(lessons) == 0 {
		return nil
	}

	// Collect authenticated retracted lesson IDs (only the lesson's scope desk
	// or its ancestor may retract it).
	retracted := make(map[string]bool)
	for _, ev := range lessons {
		r := strings.TrimSpace(ev.Payload.Lesson.RetractsLessonID)
		if r == "" {
			continue
		}
		target, ok := snap.Events[r]
		if !ok || target.Envelope.Stroke != StrokeLesson || target.Payload == nil || target.Payload.Lesson == nil {
			continue
		}
		targetScope := strings.TrimSpace(target.Payload.Lesson.ScopeDeskID)
		if targetScope == "" {
			targetScope = target.Envelope.AuthorEntityID
		}
		if isSelfOrAncestor(snap, ev.Envelope.AuthorEntityID, targetScope) {
			retracted[r] = true
		}
	}

	var out []ActiveLesson
	d := snap.derivedFor()
	var sources witnessLookup
	for _, ev := range lessons {
		if retracted[ev.Envelope.ID] {
			continue
		}
		scopeDesk := strings.TrimSpace(ev.Payload.Lesson.ScopeDeskID)
		if scopeDesk == "" {
			scopeDesk = ev.Envelope.AuthorEntityID
		}
		if !isSelfOrAncestor(snap, ev.Envelope.AuthorEntityID, scopeDesk) {
			continue
		}
		if !lineage[scopeDesk] {
			continue
		}
		var chk ForecastCheck
		if d != nil {
			if sources == nil {
				sources = d.getSources(snap)
			}
			chk = checkForecastIndexed(snap, ev, sources)
		} else {
			chk, _ = CheckForecast(snap, ev.Envelope.ID)
		}
		out = append(out, ActiveLesson{
			Event:     ev,
			Inherited: scopeDesk != deskEntityID,
			FromDesk:  scopeDesk,
			Check:     chk,
		})
	}
	return out
}
