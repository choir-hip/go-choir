package worldmachine

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

const maxInternMetadataValueLen = 128

// stringInterner deduplicates repeated strings within one snapshot load or
// write-through batch without retaining a permanent global table. Newly seen
// strings are cloned on insertion so no caller can pin a larger backing buffer.
type stringInterner struct {
	m map[string]string
}

func newStringInterner(hint int) *stringInterner {
	if hint < 0 {
		hint = 0
	}
	return &stringInterner{m: make(map[string]string, hint)}
}

func (p *stringInterner) intern(s string) string {
	if s == "" || p == nil {
		return s
	}
	if canon, ok := p.m[s]; ok {
		return canon
	}
	cloned := strings.Clone(s)
	p.m[cloned] = cloned
	return cloned
}

func canonicalEntityKind(k EntityKind) EntityKind {
	switch k {
	case EntityPerson:
		return EntityPerson
	case EntityOrg:
		return EntityOrg
	case EntityPlace:
		return EntityPlace
	case EntityOutlet:
		return EntityOutlet
	case EntitySoftwareHandle:
		return EntitySoftwareHandle
	case EntityDesk:
		return EntityDesk
	case EntityCorpus:
		return EntityCorpus
	case EntityTopic:
		return EntityTopic
	case EntityOther:
		return EntityOther
	default:
		return k
	}
}

func canonicalStroke(s Stroke) Stroke {
	switch s {
	case StrokeForecast:
		return StrokeForecast
	case StrokeOutcome:
		return StrokeOutcome
	case StrokeLesson:
		return StrokeLesson
	case StrokeTrust:
		return StrokeTrust
	default:
		return s
	}
}

func canonicalTense(t Tense) Tense {
	switch t {
	case TensePast:
		return TensePast
	case TenseNowcast:
		return TenseNowcast
	case TenseForecast:
		return TenseForecast
	default:
		return t
	}
}

func canonicalBackingKind(b BackingKind) BackingKind {
	switch b {
	case BackingSources:
		return BackingSources
	case BackingClaim:
		return BackingClaim
	case BackingEvents:
		return BackingEvents
	default:
		return b
	}
}

func canonicalInterventionMode(m InterventionMode) InterventionMode {
	switch m {
	case InterventionBaseline:
		return InterventionBaseline
	case InterventionPost:
		return InterventionPost
	default:
		return m
	}
}

func canonicalCollisionRelation(r CollisionRelation) CollisionRelation {
	switch r {
	case CollisionConfirms:
		return CollisionConfirms
	case CollisionAdds:
		return CollisionAdds
	case CollisionRepeats:
		return CollisionRepeats
	case CollisionContradicts:
		return CollisionContradicts
	default:
		return r
	}
}

func canonicalScoreDirection(d ScoreDirection) ScoreDirection {
	switch d {
	case ScoreSelf:
		return ScoreSelf
	case ScoreSupervisory:
		return ScoreSupervisory
	case ScoreInverse:
		return ScoreInverse
	case ScoreCrossDesk:
		return ScoreCrossDesk
	case ScoreWorld:
		return ScoreWorld
	case ScoreHostRule:
		return ScoreHostRule
	case ScoreTextureVsCapture:
		return ScoreTextureVsCapture
	default:
		return d
	}
}

func canonicalSettlementVerdict(v SettlementVerdict) SettlementVerdict {
	switch v {
	case VerdictMet:
		return VerdictMet
	case VerdictLapsed:
		return VerdictLapsed
	default:
		return v
	}
}

func canonicalCitationKind(k string, p *stringInterner) string {
	switch k {
	case "":
		return ""
	case CiteDefault:
		return CiteDefault
	case CiteTranscludes:
		return CiteTranscludes
	case CiteSupports:
		return CiteSupports
	case CitePrediction:
		return CitePrediction
	case CiteSupersedes:
		return CiteSupersedes
	case CiteLessonEvidence:
		return CiteLessonEvidence
	case CiteRetractsLesson:
		return CiteRetractsLesson
	case CiteScoreOf:
		return CiteScoreOf
	case CiteCollisionPrefix + string(CollisionConfirms):
		return CiteCollisionPrefix + string(CollisionConfirms)
	case CiteCollisionPrefix + string(CollisionAdds):
		return CiteCollisionPrefix + string(CollisionAdds)
	case CiteCollisionPrefix + string(CollisionRepeats):
		return CiteCollisionPrefix + string(CollisionRepeats)
	case CiteCollisionPrefix + string(CollisionContradicts):
		return CiteCollisionPrefix + string(CollisionContradicts)
	default:
		return p.intern(k)
	}
}

func canonicalTargetKind(k string, p *stringInterner) string {
	switch k {
	case "":
		return ""
	case ProminenceTargetKind:
		return ProminenceTargetKind
	case CaptureCompressionTargetKind:
		return CaptureCompressionTargetKind
	case NewsroomGroundTargetKind:
		return NewsroomGroundTargetKind
	case NewsroomSurpriseCastTargetKind:
		return NewsroomSurpriseCastTargetKind
	case NewsroomBeatPromotionTargetKind:
		return NewsroomBeatPromotionTargetKind
	case NewsroomBeatLifecycleTargetKind:
		return NewsroomBeatLifecycleTargetKind
	case NewsroomBeatValueTargetKind:
		return NewsroomBeatValueTargetKind
	case laneCITargetKind:
		return laneCITargetKind
	default:
		return p.intern(k)
	}
}

func canonicalEntityID(id string, p *stringInterner) string {
	switch id {
	case "":
		return ""
	case CorpusEntityID:
		return CorpusEntityID
	case CaptureDeskEntityID:
		return CaptureDeskEntityID
	case NewsroomFrontEntityID:
		return NewsroomFrontEntityID
	case NewsroomOffbeatsEntityID:
		return NewsroomOffbeatsEntityID
	case WorldScorerEntityID:
		return WorldScorerEntityID
	case HostRuleScorerEntityID:
		return HostRuleScorerEntityID
	default:
		return p.intern(id)
	}
}

func canonicalTopicTag(tag string, p *stringInterner) string {
	switch tag {
	case "":
		return ""
	case ProminenceTopicTag:
		return ProminenceTopicTag
	case laneCITopicTag:
		return laneCITopicTag
	default:
		return p.intern(tag)
	}
}

func canonicalProvenanceLabel(lbl string, p *stringInterner) string {
	switch lbl {
	case "":
		return ""
	case WorldUntrustedLabel:
		return WorldUntrustedLabel
	case OwnerPrivateCaptureLabel:
		return OwnerPrivateCaptureLabel
	default:
		return p.intern(lbl)
	}
}

func canonicalMetadataKey(k string, p *stringInterner) string {
	switch k {
	case "title":
		return "title"
	case "url":
		return "url"
	case "doc_hash":
		return "doc_hash"
	case "provenance_labels":
		return "provenance_labels"
	case "owner_private":
		return "owner_private"
	case NewsroomRoleKey:
		return NewsroomRoleKey
	case NewsroomBeatSlugKey:
		return NewsroomBeatSlugKey
	case NewsroomTopicsKey:
		return NewsroomTopicsKey
	case NewsroomTopicTagsKey:
		return NewsroomTopicTagsKey
	case NewsroomEmergentKey:
		return NewsroomEmergentKey
	case NewsroomClusterKeyMeta:
		return NewsroomClusterKeyMeta
	case NewsroomStoryDocIDKey:
		return NewsroomStoryDocIDKey
	case NewsroomBeatOriginKey:
		return NewsroomBeatOriginKey
	case NewsroomSeedRefKey:
		return NewsroomSeedRefKey
	default:
		return p.intern(k)
	}
}

func canonicalMetadataValue(v string, p *stringInterner) string {
	switch v {
	case "":
		return ""
	case "true":
		return "true"
	case "false":
		return "false"
	case "TRUE":
		return "TRUE"
	case "FALSE":
		return "FALSE"
	case WorldUntrustedLabel:
		return WorldUntrustedLabel
	case OwnerPrivateCaptureLabel:
		return OwnerPrivateCaptureLabel
	case "world_untrusted,capture":
		return "world_untrusted,capture"
	case string(BeatOriginOwnerSeed):
		return string(BeatOriginOwnerSeed)
	default:
		if len(v) <= maxInternMetadataValueLen {
			return p.intern(v)
		}
		return v
	}
}

// compactStrings interns each element and returns a nil slice when empty or an
// exact-length copy when cap(s) > len(s) so over-allocated reflect.growslice
// backing arrays are released immediately.
func compactStrings(s []string, p *stringInterner, fn func(string, *stringInterner) string) []string {
	if len(s) == 0 {
		return nil
	}
	if cap(s) > len(s) {
		out := make([]string, len(s))
		for i, v := range s {
			out[i] = fn(v, p)
		}
		return out
	}
	for i, v := range s {
		s[i] = fn(v, p)
	}
	return s
}

func internPlainString(s string, p *stringInterner) string {
	return p.intern(s)
}

func compactFloat64s(s []float64) []float64 {
	if len(s) == 0 {
		return nil
	}
	if cap(s) > len(s) {
		out := make([]float64, len(s))
		copy(out, s)
		return out
	}
	return s
}

func compactMetadata(m map[string]string, p *stringInterner) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[canonicalMetadataKey(k, p)] = canonicalMetadataValue(v, p)
	}
	return out
}

func compactDistribution(m map[string]float64, p *stringInterner) map[string]float64 {
	if len(m) == 0 {
		return nil
	}
	if p == nil {
		return m
	}
	out := make(map[string]float64, len(m))
	for k, v := range m {
		out[p.intern(k)] = v
	}
	return out
}

func internEntity(e *Entity, p *stringInterner) {
	e.ID = canonicalEntityID(e.ID, p)
	e.Kind = canonicalEntityKind(e.Kind)
	e.OriginPublisher = p.intern(e.OriginPublisher)
	e.ParentEntityID = canonicalEntityID(e.ParentEntityID, p)
	e.Metadata = compactMetadata(e.Metadata, p)
}

func internSource(src *Source, p *stringInterner) {
	src.ID = p.intern(src.ID)
	src.OriginPublisher = p.intern(src.OriginPublisher)
	src.SourceDeskID = canonicalEntityID(src.SourceDeskID, p)
	src.Mentions = compactStrings(src.Mentions, p, canonicalEntityID)
	src.Vector = compactFloat64s(src.Vector)
	src.Metadata = compactMetadata(src.Metadata, p)
}

func internEvent(ev *Event, p *stringInterner) {
	env := &ev.Envelope
	env.ID = p.intern(env.ID)
	env.AuthorEntityID = canonicalEntityID(env.AuthorEntityID, p)
	env.Stroke = canonicalStroke(env.Stroke)
	env.Tense = canonicalTense(env.Tense)
	env.BackingKind = canonicalBackingKind(env.BackingKind)
	env.InterventionMode = canonicalInterventionMode(env.InterventionMode)
	env.JoinedEntities = compactStrings(env.JoinedEntities, p, canonicalEntityID)
	env.SupersedesEventID = p.intern(env.SupersedesEventID)
	env.ParentLessonIDs = compactStrings(env.ParentLessonIDs, p, internPlainString)
	env.TopicTags = compactStrings(env.TopicTags, p, canonicalTopicTag)
	env.ProvenanceLabels = compactStrings(env.ProvenanceLabels, p, canonicalProvenanceLabel)
	env.Vector = compactFloat64s(env.Vector)
	if ev.Payload != nil {
		if cl := ev.Payload.Claim; cl != nil {
			cl.Distribution = compactDistribution(cl.Distribution, p)
			cl.TargetKind = canonicalTargetKind(cl.TargetKind, p)
		}
		if l := ev.Payload.Lesson; l != nil {
			l.ScopeDeskID = canonicalEntityID(l.ScopeDeskID, p)
			l.TargetEntities = compactStrings(l.TargetEntities, p, canonicalEntityID)
			l.RetractsLessonID = p.intern(l.RetractsLessonID)
			l.ProvenanceLabels = compactStrings(l.ProvenanceLabels, p, canonicalProvenanceLabel)
		}
		if sc := ev.Payload.Score; sc != nil {
			sc.ForecastEventID = p.intern(sc.ForecastEventID)
			sc.Direction = canonicalScoreDirection(sc.Direction)
			sc.ScorerEntityID = canonicalEntityID(sc.ScorerEntityID, p)
			sc.SubjectEntityID = canonicalEntityID(sc.SubjectEntityID, p)
		}
		if col := ev.Payload.Collision; col != nil {
			col.CaptureSourceID = p.intern(col.CaptureSourceID)
			col.TargetEventID = p.intern(col.TargetEventID)
			col.Relation = canonicalCollisionRelation(col.Relation)
		}
	}
}

func internBacking(b *Backing, p *stringInterner) {
	b.SourceID = p.intern(b.SourceID)
	b.EventID = p.intern(b.EventID)
	b.AttachedBy = canonicalEntityID(b.AttachedBy, p)
}

func internCitation(c *Citation, p *stringInterner) {
	c.FromEventID = p.intern(c.FromEventID)
	c.ToEventID = p.intern(c.ToEventID)
	c.Kind = canonicalCitationKind(c.Kind, p)
	c.AuthorEntityID = canonicalEntityID(c.AuthorEntityID, p)
}

func internSettlement(st *HorizonSettlement, p *stringInterner) {
	st.ForecastEventID = p.intern(st.ForecastEventID)
	st.Verdict = canonicalSettlementVerdict(st.Verdict)
	st.WitnessSourceID = p.intern(st.WitnessSourceID)
	st.WitnessEventID = p.intern(st.WitnessEventID)
}

func decodeEntity(obj objectgraph.Object, p *stringInterner) (Entity, error) {
	var e Entity
	if err := json.Unmarshal(obj.Body, &e); err != nil {
		return Entity{}, fmt.Errorf("decode entity %s: %w", obj.CanonicalID, err)
	}
	internEntity(&e, p)
	return e, nil
}

func decodeSource(obj objectgraph.Object, p *stringInterner) (Source, error) {
	var src Source
	if err := json.Unmarshal(obj.Body, &src); err != nil {
		return Source{}, fmt.Errorf("decode source %s: %w", obj.CanonicalID, err)
	}
	internSource(&src, p)
	return src, nil
}

func decodeEvent(obj objectgraph.Object, p *stringInterner) (Event, error) {
	var ev Event
	if err := json.Unmarshal(obj.Body, &ev); err != nil {
		return Event{}, fmt.Errorf("decode event %s: %w", obj.CanonicalID, err)
	}
	internEvent(&ev, p)
	return ev, nil
}

func decodeBacking(obj objectgraph.Object, p *stringInterner) (Backing, error) {
	var b Backing
	if err := json.Unmarshal(obj.Body, &b); err != nil {
		return Backing{}, fmt.Errorf("decode backing %s: %w", obj.CanonicalID, err)
	}
	internBacking(&b, p)
	return b, nil
}

func decodeCitation(obj objectgraph.Object, p *stringInterner) (Citation, error) {
	var c Citation
	if err := json.Unmarshal(obj.Body, &c); err != nil {
		return Citation{}, fmt.Errorf("decode citation %s: %w", obj.CanonicalID, err)
	}
	internCitation(&c, p)
	return c, nil
}

func decodeSettlement(obj objectgraph.Object, p *stringInterner) (HorizonSettlement, error) {
	var st HorizonSettlement
	if err := json.Unmarshal(obj.Body, &st); err != nil {
		return HorizonSettlement{}, fmt.Errorf("decode settlement %s: %w", obj.CanonicalID, err)
	}
	internSettlement(&st, p)
	return st, nil
}

func decodeAndApplySnapshotObject(obj objectgraph.Object, snap *Snapshot, p *stringInterner) error {
	switch obj.ObjectKind {
	case KindEntity:
		e, err := decodeEntity(obj, p)
		if err != nil {
			return err
		}
		snap.Entities[e.ID] = e
		return nil
	case KindSource:
		src, err := decodeSource(obj, p)
		if err != nil {
			return err
		}
		snap.Sources[src.ID] = src
		return nil
	case KindEvent:
		ev, err := decodeEvent(obj, p)
		if err != nil {
			return err
		}
		snap.Events[ev.Envelope.ID] = ev
		return nil
	case KindBacking:
		b, err := decodeBacking(obj, p)
		if err != nil {
			return err
		}
		snap.Backings[b.SourceID] = b
		snap.backingHashes[b.SourceID] = obj.ContentHash
		return nil
	case KindCitation:
		c, err := decodeCitation(obj, p)
		if err != nil {
			return err
		}
		if c.Kind == CiteSupersedes {
			snap.Supersessions[c.ToEventID] = c.FromEventID
		} else {
			snap.Citations[citationKey(c.FromEventID, c.ToEventID)] = c
		}
		return nil
	case KindSettlement:
		st, err := decodeSettlement(obj, p)
		if err != nil {
			return err
		}
		snap.Settlements[st.ForecastEventID] = st
		return nil
	}
	return fmt.Errorf("decode %s: unknown world-machine kind %q", obj.CanonicalID, obj.ObjectKind)
}

func reuseEntityID(id string, snap *Snapshot) string {
	if id == "" || snap == nil {
		return id
	}
	if ent, ok := snap.Entities[id]; ok {
		return ent.ID
	}
	return id
}

func reuseSourceID(id string, snap *Snapshot) string {
	if id == "" || snap == nil {
		return id
	}
	if src, ok := snap.Sources[id]; ok {
		return src.ID
	}
	return id
}

func reuseEventID(id string, snap *Snapshot) string {
	if id == "" || snap == nil {
		return id
	}
	if ev, ok := snap.Events[id]; ok {
		return ev.Envelope.ID
	}
	return id
}

func reuseEntityFromSnapshot(e *Entity, snap *Snapshot) {
	e.ParentEntityID = reuseEntityID(e.ParentEntityID, snap)
}

func reuseSourceFromSnapshot(src *Source, snap *Snapshot) {
	src.SourceDeskID = reuseEntityID(src.SourceDeskID, snap)
	for i, id := range src.Mentions {
		src.Mentions[i] = reuseEntityID(id, snap)
	}
}

func reuseEventFromSnapshot(ev *Event, snap *Snapshot) {
	env := &ev.Envelope
	env.AuthorEntityID = reuseEntityID(env.AuthorEntityID, snap)
	for i, id := range env.JoinedEntities {
		env.JoinedEntities[i] = reuseEntityID(id, snap)
	}
	env.SupersedesEventID = reuseEventID(env.SupersedesEventID, snap)
	for i, id := range env.ParentLessonIDs {
		env.ParentLessonIDs[i] = reuseEventID(id, snap)
	}
	if ev.Payload != nil {
		if l := ev.Payload.Lesson; l != nil {
			l.ScopeDeskID = reuseEntityID(l.ScopeDeskID, snap)
			for i, id := range l.TargetEntities {
				l.TargetEntities[i] = reuseEntityID(id, snap)
			}
			l.RetractsLessonID = reuseEventID(l.RetractsLessonID, snap)
		}
		if sc := ev.Payload.Score; sc != nil {
			sc.ForecastEventID = reuseEventID(sc.ForecastEventID, snap)
			sc.ScorerEntityID = reuseEntityID(sc.ScorerEntityID, snap)
			sc.SubjectEntityID = reuseEntityID(sc.SubjectEntityID, snap)
		}
		if col := ev.Payload.Collision; col != nil {
			col.CaptureSourceID = reuseSourceID(col.CaptureSourceID, snap)
			col.TargetEventID = reuseEventID(col.TargetEventID, snap)
		}
	}
}

func reuseBackingFromSnapshot(b *Backing, snap *Snapshot) {
	b.SourceID = reuseSourceID(b.SourceID, snap)
	b.EventID = reuseEventID(b.EventID, snap)
	b.AttachedBy = reuseEntityID(b.AttachedBy, snap)
}

func reuseCitationFromSnapshot(c *Citation, snap *Snapshot) {
	c.FromEventID = reuseEventID(c.FromEventID, snap)
	c.ToEventID = reuseEventID(c.ToEventID, snap)
	c.AuthorEntityID = reuseEntityID(c.AuthorEntityID, snap)
}

func reuseSettlementFromSnapshot(st *HorizonSettlement, snap *Snapshot) {
	st.ForecastEventID = reuseEventID(st.ForecastEventID, snap)
	st.WitnessSourceID = reuseSourceID(st.WitnessSourceID, snap)
	st.WitnessEventID = reuseEventID(st.WitnessEventID, snap)
}
