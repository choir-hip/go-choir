package newsroom

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/yusefmosiah/go-choir/internal/editorial"
)

const legacyEngineDeltaSchema = "choir.newsroom-durable-engine-delta.v1"
const durableEngineDeltaSchema = "choir.newsroom-durable-engine-delta.v2"
const legacyDeskDeltaSchema = "choir.newsroom-durable-desk-delta.v1"
const durableDeskDeltaSchema = "choir.newsroom-durable-desk-delta.v2"
const durableFrontDeltaSchema = "choir.newsroom-durable-front-delta.v1"

type durableSliceDelta[T any] struct {
	Append     []T  `json:"append,omitempty"`
	Replace    []T  `json:"replace,omitempty"`
	ReplaceSet bool `json:"replace_set,omitempty"`
}

func jsonBytesEqual(a, b any) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return bytes.Equal(ja, jb)
}

func diffSlice[T any](oldV, newV []T) *durableSliceDelta[T] {
	if len(oldV) == 0 && len(newV) == 0 {
		return nil
	}
	if len(newV) >= len(oldV) {
		prefix := true
		for i := range oldV {
			if !jsonBytesEqual(oldV[i], newV[i]) {
				prefix = false
				break
			}
		}
		if prefix {
			if len(newV) == len(oldV) {
				return nil
			}
			return &durableSliceDelta[T]{Append: append([]T(nil), newV[len(oldV):]...)}
		}
	}
	return &durableSliceDelta[T]{Replace: append([]T(nil), newV...), ReplaceSet: true}
}

func applySlice[T any](target []T, d *durableSliceDelta[T]) []T {
	if d == nil {
		return target
	}
	if d.ReplaceSet {
		if len(d.Replace) == 0 {
			return nil
		}
		return append([]T(nil), d.Replace...)
	}
	if len(d.Append) == 0 {
		return target
	}
	return append(target, d.Append...)
}

func diffStringMap[V any](oldV, newV map[string]V) (map[string]V, []string) {
	upsert := map[string]V{}
	for k, v := range newV {
		old, ok := oldV[k]
		if !ok || !jsonBytesEqual(old, v) {
			upsert[k] = v
		}
	}
	var del []string
	for k := range oldV {
		if _, ok := newV[k]; !ok {
			del = append(del, k)
		}
	}
	sort.Strings(del)
	if len(upsert) == 0 {
		upsert = nil
	}
	return upsert, del
}

func applyStringMap[V any](target map[string]V, upsert map[string]V, del []string) map[string]V {
	if target == nil {
		target = map[string]V{}
	}
	for k, v := range upsert {
		target[k] = v
	}
	for _, k := range del {
		delete(target, k)
	}
	return target
}

func diffBoolSet(oldV, newV map[string]bool) (map[string]bool, []string) {
	upsert := map[string]bool{}
	for k, v := range newV {
		if v && !oldV[k] {
			upsert[k] = true
		}
	}
	var del []string
	for k, v := range oldV {
		if v && !newV[k] {
			del = append(del, k)
		}
	}
	sort.Strings(del)
	if len(upsert) == 0 {
		upsert = nil
	}
	return upsert, del
}

func applyBoolSet(target map[string]bool, upsert map[string]bool, del []string) map[string]bool {
	if target == nil {
		target = map[string]bool{}
	}
	for k, v := range upsert {
		target[k] = v
	}
	for _, k := range del {
		delete(target, k)
	}
	return target
}

func diffStringSliceSet(oldV, newV []string) []string {
	oldSet := map[string]bool{}
	for _, v := range oldV {
		oldSet[v] = true
	}
	var out []string
	for _, v := range newV {
		if !oldSet[v] {
			out = append(out, v)
		}
	}
	return out
}

type durablePublicationMeta struct {
	PublicationID string `json:"publication_id"`
	DocID         string `json:"doc_id"`
	RoutePath     string `json:"route_path"`
	Title         string `json:"title"`
	BeatID        string `json:"beat_id"`
	BeatSlug      string `json:"beat_slug"`
	IncidentID    string `json:"incident_id"`
	Angle         string `json:"angle"`
	Relationship  string `json:"relationship"`
	SiblingOf     string `json:"sibling_of,omitempty"`
	Reason        string `json:"reason"`
}

func pubMeta(p *PublicationRecord) durablePublicationMeta {
	if p == nil {
		return durablePublicationMeta{}
	}
	return durablePublicationMeta{
		PublicationID: p.PublicationID, DocID: p.DocID, RoutePath: p.RoutePath, Title: p.Title,
		BeatID: p.BeatID, BeatSlug: p.BeatSlug, IncidentID: p.IncidentID, Angle: p.Angle,
		Relationship: p.Relationship, SiblingOf: p.SiblingOf, Reason: p.Reason,
	}
}

type researchSuffix struct {
	Base     string            `json:"base"`
	Requests []ResearchRequest `json:"requests"`
	Reuses   []ResearchReuse   `json:"reuses"`
}

// Only paired additions to an otherwise identical run can omit the prefix.
// Corrections, first writes and other mutations retain the full upsert.
func (d *durableEngineDelta) compactResearch(previous map[string]*ResearchRun) {
	for key, next := range d.ResearchUpsert {
		old := previous[key]
		if old == nil || next == nil {
			continue
		}
		n, m := len(old.Requests), len(old.Reuses)
		if len(next.Requests) <= n || len(next.Requests)-n != len(next.Reuses)-m {
			continue
		}
		prefix := *next
		prefix.Requests = next.Requests[:n]
		prefix.Reuses = next.Reuses[:m]
		if n == 0 {
			prefix.Requests = old.Requests
		}
		if m == 0 {
			prefix.Reuses = old.Reuses
		}
		a, err := json.Marshal(old)
		if err != nil {
			continue
		}
		b, err := json.Marshal(prefix)
		if err != nil || !bytes.Equal(a, b) {
			continue
		}
		if d.ResearchAppend == nil {
			d.ResearchAppend = make(map[string]researchSuffix)
		}
		d.ResearchAppend[key] = researchSuffix{Base: fmt.Sprintf("%x", sha256.Sum256(a)), Requests: slices.Clone(next.Requests[n:]), Reuses: slices.Clone(next.Reuses[m:])}
		delete(d.ResearchUpsert, key)
	}
}

type durableEngineDelta struct {
	ResearchAppend     map[string]researchSuffix `json:"research_append,omitempty"`
	Schema             string                    `json:"schema"`
	Version            uint64                    `json:"version"`
	BaseVersion        uint64                    `json:"base_version"`
	BatchID            string                    `json:"batch_id,omitempty"`
	BatchDigest        string                    `json:"batch_digest,omitempty"`
	ScenarioCoreDigest string                    `json:"scenario_core_digest"`
	ProjectionEvents   []editorial.Event         `json:"projection_events,omitempty"`
	ProcessedBatches   int                       `json:"processed_batches"`
	LastBatchAt        time.Time                 `json:"last_batch_at,omitempty"`
	ProjSeq            uint64                    `json:"proj_seq"`
	ProjectionCursor   editorial.Cursor          `json:"projection_cursor"`
	IntentInbox        string                    `json:"intent_inbox,omitempty"`
	IntentInboxSeq     int64                     `json:"intent_inbox_seq,omitempty"`
	NoOpInbox          string                    `json:"noop_inbox,omitempty"`
	NoOpInboxSeq       int64                     `json:"noop_inbox_seq,omitempty"`
	NoOpAuditDigest    string                    `json:"noop_audit_digest,omitempty"`
	BatchIndexRoot     string                    `json:"batch_index_root,omitempty"`
	BatchIndexCount    uint64                    `json:"batch_index_count,omitempty"`
	Restart            *RestartRecord            `json:"restart,omitempty"`
	RestartSet         bool                      `json:"restart_set,omitempty"`

	ProcessedBatchIDsAdd     []string                                      `json:"processed_batch_ids_add,omitempty"`
	ProcessedBatchDigestsAdd map[string]string                             `json:"processed_batch_digests_add,omitempty"`
	InterruptedBatchesAdd    map[string]InterruptedBatchRecord             `json:"interrupted_batches_add,omitempty"`
	SourceKeysUpsert         map[string]string                             `json:"source_keys_upsert,omitempty"`
	SourceKeysDelete         []string                                      `json:"source_keys_delete,omitempty"`
	CapturesUpsert           map[string]*durableCaptureSnapshot            `json:"captures_upsert,omitempty"`
	CapturesDelete           []string                                      `json:"captures_delete,omitempty"`
	PredictionsUpsert        map[string]*PredictionRecord                  `json:"predictions_upsert,omitempty"`
	PredictionsDelete        []string                                      `json:"predictions_delete,omitempty"`
	PredictionOrderAppend    []string                                      `json:"prediction_order_append,omitempty"`
	WakesAppend              []WakeRecord                                  `json:"wakes_append,omitempty"`
	ResearchUpsert           map[string]*ResearchRun                       `json:"research_upsert,omitempty"`
	ResearchDelete           []string                                      `json:"research_delete,omitempty"`
	ResearchOrderAppend      []string                                      `json:"research_order_append,omitempty"`
	PublicationsUpsert       map[string]durablePublicationMeta             `json:"publications_upsert,omitempty"`
	PublicationRevisions     map[string]*durableSliceDelta[RevisionRecord] `json:"publication_revisions,omitempty"`
	PublicationOrderAppend   []string                                      `json:"publication_order_append,omitempty"`
	StoriesByDocUpsert       map[string]string                             `json:"stories_by_doc_upsert,omitempty"`
	StoriesByDocDelete       []string                                      `json:"stories_by_doc_delete,omitempty"`
	StoryByIncidentUpsert    map[string]string                             `json:"story_by_incident_upsert,omitempty"`
	StoryByIncidentDelete    []string                                      `json:"story_by_incident_delete,omitempty"`
	ProminenceByEventUpsert  map[string]durableProminenceSnapshot          `json:"prominence_by_event_upsert,omitempty"`
	NominationsAppend        []NominationRecord                            `json:"nominations_append,omitempty"`
	NominationByIDUpsert     map[string]NominationRecord                   `json:"nomination_by_id_upsert,omitempty"`
	EditionsAppend           []EditionRecord                               `json:"editions_append,omitempty"`
	WitnessStatesAppend      []durableWitnessSnapshot                      `json:"witness_states_append,omitempty"`
	LessonsAppend            []LessonRecord                                `json:"lessons_append,omitempty"`
	LessonSeenAdd            []string                                      `json:"lesson_seen_add,omitempty"`
	ScoresAppend             []ScoreRecord                                 `json:"scores_append,omitempty"`
	DeliveryOutcomesAppend   []DeliveryOutcome                             `json:"delivery_outcomes_append,omitempty"`
	ConflictsAppend          []ConflictRecord                              `json:"conflicts_append,omitempty"`
	NoOpsAppend              []NoOpRecord                                  `json:"noops_append,omitempty"`
	OpenObligationsUpsert    map[string]Obligation                         `json:"open_obligations_upsert,omitempty"`
	OpenObligationsDelete    []string                                      `json:"open_obligations_delete,omitempty"`
	ObligationOrderAppend    []string                                      `json:"obligation_order_append,omitempty"`
	EmittedUpsert            map[string]string                             `json:"emitted_upsert,omitempty"`
	EmittedDelete            []string                                      `json:"emitted_delete,omitempty"`
	CommitmentIDsAdd         []string                                      `json:"commitment_ids_add,omitempty"`
	IncidentOrderAppend      []string                                      `json:"incident_order_append,omitempty"`
}

func diffDesks(prev, cur map[string]*durableDeskSnapshot) map[string]*durableDeskDelta {
	out := map[string]*durableDeskDelta{}
	for deskID, curDesk := range cur {
		dd := diffDeskSnapshot(prev[deskID], curDesk)
		if dd != nil {
			out[deskID] = dd
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func diffEngineSnapshot(prev, cur *durableEngineSnapshot, version uint64, batch Batch, batchDigest string, events []editorial.Event) *durableEngineDelta {
	d := &durableEngineDelta{
		Schema: durableEngineDeltaSchema, Version: version, BaseVersion: prev.PersistVersion,
		BatchID: batch.ID, BatchDigest: batchDigest, ScenarioCoreDigest: cur.ScenarioCoreDigest,
		ProjectionEvents: append([]editorial.Event(nil), events...),
		ProcessedBatches: cur.ProcessedBatches, LastBatchAt: cur.LastBatchAt,
		ProjSeq: cur.ProjSeq, ProjectionCursor: cur.ProjectionCursor,
		IntentInbox: cur.IntentInbox, IntentInboxSeq: cur.IntentInboxSeq,
		NoOpInbox: cur.NoOpInbox, NoOpInboxSeq: cur.NoOpInboxSeq,
		NoOpAuditDigest: cur.NoOpAuditDigest,
		BatchIndexRoot:  cur.BatchIndexRoot, BatchIndexCount: cur.BatchIndexCount,
	}
	if !jsonBytesEqual(prev.Restart, cur.Restart) {
		d.Restart = cur.Restart
		d.RestartSet = true
	}
	d.ProcessedBatchIDsAdd = diffStringSliceSet(prev.ProcessedBatchIDs, cur.ProcessedBatchIDs)
	d.ProcessedBatchDigestsAdd, _ = diffStringMap(prev.ProcessedBatchDigests, cur.ProcessedBatchDigests)
	d.InterruptedBatchesAdd, _ = diffStringMap(prev.InterruptedBatches, cur.InterruptedBatches)
	d.SourceKeysUpsert, d.SourceKeysDelete = diffStringMap(prev.SourceKeys, cur.SourceKeys)
	d.CapturesUpsert, d.CapturesDelete = diffStringMap(prev.Captures, cur.Captures)
	d.PredictionsUpsert, d.PredictionsDelete = diffStringMap(prev.Predictions, cur.Predictions)
	d.PredictionOrderAppend = diffStringSliceSet(prev.PredictionOrder, cur.PredictionOrder)
	d.WakesAppend = append([]WakeRecord(nil), cur.Wakes[len(prev.Wakes):]...)
	d.ResearchUpsert, d.ResearchDelete = diffStringMap(prev.Research, cur.Research)
	d.compactResearch(prev.Research)
	d.ResearchOrderAppend = diffStringSliceSet(prev.ResearchOrder, cur.ResearchOrder)
	// Publications: metadata and revision history are incremental deltas.
	pubMetaUpsert := map[string]durablePublicationMeta{}
	pubRevs := map[string]*durableSliceDelta[RevisionRecord]{}
	for id, curPub := range cur.Publications {
		if curPub == nil {
			continue
		}
		prevPub := prev.Publications[id]
		if prevPub == nil || !jsonBytesEqual(pubMeta(prevPub), pubMeta(curPub)) {
			pubMetaUpsert[id] = pubMeta(curPub)
		}
		var prevRevs []RevisionRecord
		if prevPub != nil {
			prevRevs = prevPub.Revisions
		}
		if rd := diffSlice(prevRevs, curPub.Revisions); rd != nil {
			pubRevs[id] = rd
		}
	}
	if len(pubMetaUpsert) > 0 {
		d.PublicationsUpsert = pubMetaUpsert
	}
	if len(pubRevs) > 0 {
		d.PublicationRevisions = pubRevs
	}
	d.PublicationOrderAppend = diffStringSliceSet(prev.PublicationOrder, cur.PublicationOrder)
	d.StoriesByDocUpsert, d.StoriesByDocDelete = diffStringMap(prev.StoriesByDoc, cur.StoriesByDoc)
	d.StoryByIncidentUpsert, d.StoryByIncidentDelete = diffStringMap(prev.StoryByIncident, cur.StoryByIncident)
	d.ProminenceByEventUpsert, _ = diffStringMap(prev.ProminenceByEvent, cur.ProminenceByEvent)
	d.NominationsAppend = append([]NominationRecord(nil), cur.Nominations[len(prev.Nominations):]...)
	d.NominationByIDUpsert, _ = diffStringMap(prev.NominationByID, cur.NominationByID)
	d.EditionsAppend = append([]EditionRecord(nil), cur.Editions[len(prev.Editions):]...)
	d.WitnessStatesAppend = append([]durableWitnessSnapshot(nil), cur.WitnessStates[len(prev.WitnessStates):]...)
	d.LessonsAppend = append([]LessonRecord(nil), cur.Lessons[len(prev.Lessons):]...)
	lessonAdds, _ := diffBoolSet(prev.LessonSeen, cur.LessonSeen)
	d.LessonSeenAdd = boolSetKeys(lessonAdds)
	d.ScoresAppend = append([]ScoreRecord(nil), cur.Scores[len(prev.Scores):]...)
	d.DeliveryOutcomesAppend = append([]DeliveryOutcome(nil), cur.DeliveryOutcomes[len(prev.DeliveryOutcomes):]...)
	d.ConflictsAppend = append([]ConflictRecord(nil), cur.Conflicts[len(prev.Conflicts):]...)
	if len(cur.NoOps) > len(prev.NoOps) {
		d.NoOpsAppend = append([]NoOpRecord(nil), cur.NoOps[len(prev.NoOps):]...)
	}
	d.OpenObligationsUpsert, d.OpenObligationsDelete = diffStringMap(prev.OpenObligations, cur.OpenObligations)
	d.ObligationOrderAppend = diffStringSliceSet(prev.ObligationOrder, cur.ObligationOrder)
	d.EmittedUpsert, d.EmittedDelete = diffStringMap(prev.Emitted, cur.Emitted)
	commitAdds, _ := diffBoolSet(prev.CommitmentIDs, cur.CommitmentIDs)
	d.CommitmentIDsAdd = boolSetKeys(commitAdds)
	d.IncidentOrderAppend = diffStringSliceSet(prev.IncidentOrder, cur.IncidentOrder)
	return d
}

func boolSetKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k, v := range m {
		if v {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func applyEngineDelta(s *durableEngineSnapshot, d *durableEngineDelta) error {
	if d == nil {
		return fmt.Errorf("nil engine delta")
	}
	if d.Schema != durableEngineDeltaSchema && !(d.Schema == legacyEngineDeltaSchema && len(d.ResearchAppend) == 0) {
		return fmt.Errorf("unknown engine delta schema %q", d.Schema)
	}
	if d.BaseVersion != s.PersistVersion || d.Version != s.PersistVersion+1 {
		return fmt.Errorf("engine delta version %d/base %d does not follow persisted version %d", d.Version, d.BaseVersion, s.PersistVersion)
	}
	if d.ScenarioCoreDigest != s.ScenarioCoreDigest {
		return fmt.Errorf("engine delta scenario core digest %s does not match %s", d.ScenarioCoreDigest, s.ScenarioCoreDigest)
	}
	// Validate every dependency before advancing any field of the snapshot.
	for key, tail := range d.ResearchAppend {
		old := s.Research[key]
		_, replaced := d.ResearchUpsert[key]
		raw, err := json.Marshal(old)
		if old == nil || replaced || slices.Contains(d.ResearchDelete, key) || len(tail.Requests) == 0 || len(tail.Requests) != len(tail.Reuses) || err != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != tail.Base {
			return fmt.Errorf("invalid research suffix for %q", key)
		}
	}
	s.PersistVersion = d.Version
	s.ProcessedBatches = d.ProcessedBatches
	s.LastBatchAt = d.LastBatchAt
	s.ProjSeq = d.ProjSeq
	s.ProjectionCursor = d.ProjectionCursor
	if d.IntentInbox != "" {
		if s.IntentInbox != "" && s.IntentInbox != d.IntentInbox {
			return fmt.Errorf("engine delta intent_inbox %q does not match %q", d.IntentInbox, s.IntentInbox)
		}
		s.IntentInbox = d.IntentInbox
	}
	if d.IntentInboxSeq < s.IntentInboxSeq {
		return fmt.Errorf("engine delta intent_inbox_seq %d regressed below %d", d.IntentInboxSeq, s.IntentInboxSeq)
	}
	if d.IntentInboxSeq > 0 {
		s.IntentInboxSeq = d.IntentInboxSeq
	}
	if d.NoOpInbox != "" {
		if s.NoOpInbox != "" && s.NoOpInbox != d.NoOpInbox {
			return fmt.Errorf("engine delta noop_inbox %q does not match %q", d.NoOpInbox, s.NoOpInbox)
		}
		s.NoOpInbox = d.NoOpInbox
	}
	if d.NoOpInboxSeq < s.NoOpInboxSeq {
		return fmt.Errorf("engine delta noop_inbox_seq %d regressed below %d", d.NoOpInboxSeq, s.NoOpInboxSeq)
	}
	if d.NoOpInboxSeq == s.NoOpInboxSeq {
		if d.NoOpAuditDigest != s.NoOpAuditDigest {
			return fmt.Errorf("engine delta noop_audit_digest changed from %q to %q without seq advance (%d)", s.NoOpAuditDigest, d.NoOpAuditDigest, s.NoOpInboxSeq)
		}
	} else {
		if d.NoOpInbox == "" && s.NoOpInbox == "" {
			return fmt.Errorf("engine delta advanced noop_inbox_seq to %d without noop_inbox", d.NoOpInboxSeq)
		}
		if d.NoOpInboxSeq != s.NoOpInboxSeq+1 {
			return fmt.Errorf("engine delta noop_inbox_seq jumped from %d to %d", s.NoOpInboxSeq, d.NoOpInboxSeq)
		}
		if !isValidSHA256Hex(d.NoOpAuditDigest) || d.NoOpAuditDigest == s.NoOpAuditDigest {
			return fmt.Errorf("engine delta noop_audit_digest %q invalid for seq %d", d.NoOpAuditDigest, d.NoOpInboxSeq)
		}
		s.NoOpInboxSeq = d.NoOpInboxSeq
		s.NoOpAuditDigest = d.NoOpAuditDigest
	}
	if s.NoOpInboxSeq == 0 && s.NoOpAuditDigest != "" {
		return fmt.Errorf("engine delta carries noop_audit_digest %q with zero noop_inbox_seq", s.NoOpAuditDigest)
	}
	if d.BatchIndexCount < s.BatchIndexCount {
		return fmt.Errorf("engine delta batch_index_count %d regressed below %d", d.BatchIndexCount, s.BatchIndexCount)
	}
	if d.BatchIndexCount == s.BatchIndexCount {
		if d.BatchIndexRoot != s.BatchIndexRoot {
			return fmt.Errorf("engine delta batch_index_root changed from %q to %q without count advance (%d)", s.BatchIndexRoot, d.BatchIndexRoot, s.BatchIndexCount)
		}
	} else {
		if !isValidSHA256Hex(d.BatchIndexRoot) || d.BatchIndexRoot == s.BatchIndexRoot {
			return fmt.Errorf("engine delta batch_index_root %q invalid for count %d", d.BatchIndexRoot, d.BatchIndexCount)
		}
		s.BatchIndexCount = d.BatchIndexCount
		s.BatchIndexRoot = d.BatchIndexRoot
	}
	if s.BatchIndexCount == 0 && s.BatchIndexRoot != "" {
		return fmt.Errorf("engine delta carries batch_index_root %q with zero batch_index_count", s.BatchIndexRoot)
	}
	if d.RestartSet {
		s.Restart = d.Restart
	}
	if s.BatchIndexRoot != "" {
		if len(d.ProcessedBatchIDsAdd) > 0 || len(d.ProcessedBatchDigestsAdd) > 0 {
			return fmt.Errorf("engine delta unexpectedly carries inline processed batch maps alongside authenticated batch_index_root")
		}
		s.ProcessedBatchIDs = nil
		s.ProcessedBatchDigests = nil
	} else {
		s.ProcessedBatchIDs = append(s.ProcessedBatchIDs, d.ProcessedBatchIDsAdd...)
		sort.Strings(s.ProcessedBatchIDs)
		s.ProcessedBatchDigests = applyStringMap(s.ProcessedBatchDigests, d.ProcessedBatchDigestsAdd, nil)
	}
	s.InterruptedBatches = applyStringMap(s.InterruptedBatches, d.InterruptedBatchesAdd, nil)
	s.SourceKeys = applyStringMap(s.SourceKeys, d.SourceKeysUpsert, d.SourceKeysDelete)
	s.Captures = applyStringMap(s.Captures, d.CapturesUpsert, d.CapturesDelete)
	s.Predictions = applyStringMap(s.Predictions, d.PredictionsUpsert, d.PredictionsDelete)
	s.PredictionOrder = append(s.PredictionOrder, d.PredictionOrderAppend...)
	s.Wakes = append(s.Wakes, d.WakesAppend...)
	s.Research = applyStringMap(s.Research, d.ResearchUpsert, d.ResearchDelete)
	for key, tail := range d.ResearchAppend {
		run := *s.Research[key]
		run.Requests = append(slices.Clip(run.Requests), tail.Requests...)
		run.Reuses = append(slices.Clip(run.Reuses), tail.Reuses...)
		s.Research[key] = &run
	}
	s.ResearchOrder = append(s.ResearchOrder, d.ResearchOrderAppend...)
	if s.Publications == nil {
		s.Publications = map[string]*PublicationRecord{}
	}
	for id, meta := range d.PublicationsUpsert {
		p := s.Publications[id]
		if p == nil {
			p = &PublicationRecord{PublicationID: id}
			s.Publications[id] = p
		}
		p.PublicationID = meta.PublicationID
		p.DocID = meta.DocID
		p.RoutePath = meta.RoutePath
		p.Title = meta.Title
		p.BeatID = meta.BeatID
		p.BeatSlug = meta.BeatSlug
		p.IncidentID = meta.IncidentID
		p.Angle = meta.Angle
		p.Relationship = meta.Relationship
		p.SiblingOf = meta.SiblingOf
		p.Reason = meta.Reason
	}
	for id, rd := range d.PublicationRevisions {
		p := s.Publications[id]
		if p == nil {
			p = &PublicationRecord{PublicationID: id}
			s.Publications[id] = p
		}
		p.Revisions = applySlice(p.Revisions, rd)
	}
	s.PublicationOrder = append(s.PublicationOrder, d.PublicationOrderAppend...)
	s.StoriesByDoc = applyStringMap(s.StoriesByDoc, d.StoriesByDocUpsert, d.StoriesByDocDelete)
	s.StoryByIncident = applyStringMap(s.StoryByIncident, d.StoryByIncidentUpsert, d.StoryByIncidentDelete)
	s.ProminenceByEvent = applyStringMap(s.ProminenceByEvent, d.ProminenceByEventUpsert, nil)
	s.Nominations = append(s.Nominations, d.NominationsAppend...)
	s.NominationByID = applyStringMap(s.NominationByID, d.NominationByIDUpsert, nil)
	s.Editions = append(s.Editions, d.EditionsAppend...)
	s.WitnessStates = append(s.WitnessStates, d.WitnessStatesAppend...)
	s.Lessons = append(s.Lessons, d.LessonsAppend...)
	s.LessonSeen = applyBoolSet(s.LessonSeen, toBoolAdds(d.LessonSeenAdd), nil)
	s.Scores = append(s.Scores, d.ScoresAppend...)
	s.DeliveryOutcomes = append(s.DeliveryOutcomes, d.DeliveryOutcomesAppend...)
	s.Conflicts = append(s.Conflicts, d.ConflictsAppend...)
	if s.NoOpInbox != "" && len(d.NoOpsAppend) == 0 {
		s.NoOps = nil
	} else {
		s.NoOps = append(s.NoOps, d.NoOpsAppend...)
	}
	s.OpenObligations = applyStringMap(s.OpenObligations, d.OpenObligationsUpsert, d.OpenObligationsDelete)
	s.ObligationOrder = append(s.ObligationOrder, d.ObligationOrderAppend...)
	s.Emitted = applyStringMap(s.Emitted, d.EmittedUpsert, d.EmittedDelete)
	s.CommitmentIDs = applyBoolSet(s.CommitmentIDs, toBoolAdds(d.CommitmentIDsAdd), nil)
	s.IncidentOrder = append(s.IncidentOrder, d.IncidentOrderAppend...)
	return nil
}

func toBoolAdds(ids []string) map[string]bool {
	if len(ids) == 0 {
		return nil
	}
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

type durableDeskDelta struct {
	IncidentChanges []incidentChange                   `json:"incident_changes,omitempty"`
	Schema          string                             `json:"schema"`
	ID              string                             `json:"id"`
	Slug            string                             `json:"slug"`
	Label           string                             `json:"label"`
	Policy          BeatPolicy                         `json:"policy"`
	TopicEntities   map[string]bool                    `json:"topic_entities,omitempty"`
	IncidentOrder   *durableSliceDelta[string]         `json:"incident_order,omitempty"`
	IncidentsUpsert []durableIncidentSnapshot          `json:"incidents_upsert,omitempty"`
	Decisions       *durableSliceDelta[DecisionRecord] `json:"decisions,omitempty"`
	OpenQuestions   *durableSliceDelta[OpenQuestion]   `json:"open_questions,omitempty"`
	Lessons         *durableSliceDelta[LessonRecord]   `json:"lessons,omitempty"`
	ForecastIDs     *durableSliceDelta[string]         `json:"forecast_ids,omitempty"`
}

func diffDeskSnapshot(prev, cur *durableDeskSnapshot) *durableDeskDelta {
	if cur == nil {
		return nil
	}
	if prev == nil {
		prev = &durableDeskSnapshot{ID: cur.ID, TopicEntities: map[string]bool{}}
	}
	d := &durableDeskDelta{
		Schema: durableDeskDeltaSchema, ID: cur.ID, Slug: cur.Slug, Label: cur.Label,
		Policy: cur.Policy, TopicEntities: cloneSet(cur.TopicEntities),
		IncidentOrder: diffSlice(prev.IncidentOrder, cur.IncidentOrder),
		Decisions:     diffSlice(prev.Decisions, cur.Decisions),
		OpenQuestions: diffSlice(prev.OpenQuestions, cur.OpenQuestions),
		Lessons:       diffSlice(prev.Lessons, cur.Lessons),
		ForecastIDs:   diffSlice(prev.ForecastIDs, cur.ForecastIDs),
	}
	prevInc := map[string]durableIncidentSnapshot{}
	for _, inc := range prev.Incidents {
		prevInc[inc.ID] = inc
	}
	for _, inc := range cur.Incidents {
		old, ok := prevInc[inc.ID]
		if ok {
			if !jsonBytesEqual(old, inc) {
				change := changeIncident(old, inc)
				if change.Base == "" {
					d.IncidentsUpsert = append(d.IncidentsUpsert, inc)
				} else {
					d.IncidentChanges = append(d.IncidentChanges, change)
				}
			}
		} else {
			d.IncidentsUpsert = append(d.IncidentsUpsert, inc)
		}
	}
	empty := len(d.IncidentChanges) == 0 && d.IncidentOrder == nil && len(d.IncidentsUpsert) == 0 && d.Decisions == nil &&
		d.OpenQuestions == nil && d.Lessons == nil && d.ForecastIDs == nil &&
		prev.Slug == cur.Slug && prev.Label == cur.Label && jsonBytesEqual(prev.Policy, cur.Policy) &&
		jsonBytesEqual(prev.TopicEntities, cur.TopicEntities)
	if empty {
		return nil
	}
	return d
}

func applyDeskDelta(base *durableDeskSnapshot, d *durableDeskDelta) error {
	if base == nil || d == nil || (d.Schema != durableDeskDeltaSchema && !(d.Schema == legacyDeskDeltaSchema && len(d.IncidentChanges) == 0)) || (base.ID != "" && base.ID != d.ID) {
		return fmt.Errorf("incompatible desk delta")
	}
	if err := applyIncidentChanges(base, d); err != nil {
		return err
	}
	base.ID = d.ID
	base.Slug = d.Slug
	base.Label = d.Label
	base.Policy = d.Policy
	base.TopicEntities = cloneSet(d.TopicEntities)
	base.IncidentOrder = applySlice(base.IncidentOrder, d.IncidentOrder)
	base.Decisions = applySlice(base.Decisions, d.Decisions)
	base.OpenQuestions = applySlice(base.OpenQuestions, d.OpenQuestions)
	base.Lessons = applySlice(base.Lessons, d.Lessons)
	base.ForecastIDs = applySlice(base.ForecastIDs, d.ForecastIDs)
	if len(d.IncidentsUpsert) > 0 {
		index := map[string]int{}
		for i := range base.Incidents {
			index[base.Incidents[i].ID] = i
		}
		for _, inc := range d.IncidentsUpsert {
			if i, ok := index[inc.ID]; ok {
				base.Incidents[i] = inc
			} else {
				index[inc.ID] = len(base.Incidents)
				base.Incidents = append(base.Incidents, inc)
			}
		}
	}
	return nil
}

type durableFrontDelta struct {
	Schema                     string                                   `json:"schema"`
	DeskID                     string                                   `json:"desk_id"`
	LastNominationID           string                                   `json:"last_nomination_id,omitempty"`
	NoOpNominations            int                                      `json:"no_op_nominations"`
	SeenNominationAdd          map[string]bool                          `json:"seen_nomination_add,omitempty"`
	SeenNominationDelete       []string                                 `json:"seen_nomination_delete,omitempty"`
	Pending                    *durableSliceDelta[string]               `json:"pending,omitempty"`
	PendingSetUpsert           map[string]bool                          `json:"pending_set_upsert,omitempty"`
	PendingSetDelete           []string                                 `json:"pending_set_delete,omitempty"`
	Inbox                      *durableSliceDelta[string]               `json:"inbox,omitempty"`
	NominationByIDUpsert       map[string]NominationRecord              `json:"nomination_by_id_upsert,omitempty"`
	Reconciliations            *durableSliceDelta[ReconciliationRecord] `json:"reconciliations,omitempty"`
	Challenges                 *durableSliceDelta[ChallengeRecord]      `json:"challenges,omitempty"`
	Commissions                *durableSliceDelta[CommissionRecord]     `json:"commissions,omitempty"`
	Editions                   *durableSliceDelta[string]               `json:"editions,omitempty"`
	Predictions                *durableSliceDelta[string]               `json:"predictions,omitempty"`
	Lessons                    *durableSliceDelta[LessonRecord]         `json:"lessons,omitempty"`
	Decisions                  *durableSliceDelta[DecisionRecord]       `json:"decisions,omitempty"`
	LatestByIncidentUpsert     map[string]NominationRecord              `json:"latest_by_incident_upsert,omitempty"`
	ChallengeByIncidentUpsert  map[string]int                           `json:"challenge_by_incident_upsert,omitempty"`
	CommissionByIncidentUpsert map[string]int                           `json:"commission_by_incident_upsert,omitempty"`
	ReconciledPairsAdd         map[string]bool                          `json:"reconciled_pairs_add,omitempty"`
}

func diffFrontSnapshot(prev, cur *durableFrontSnapshot) *durableFrontDelta {
	if cur == nil {
		return nil
	}
	if prev == nil {
		prev = &durableFrontSnapshot{DeskID: cur.DeskID, SeenNomination: map[string]bool{}, PendingSet: map[string]bool{}, NominationByID: map[string]NominationRecord{}, LatestByIncident: map[string]NominationRecord{}, ChallengeByIncident: map[string]int{}, CommissionByIncident: map[string]int{}, ReconciledPairs: map[string]bool{}}
	}
	d := &durableFrontDelta{
		Schema: durableFrontDeltaSchema, DeskID: cur.DeskID,
		LastNominationID: cur.LastNominationID, NoOpNominations: cur.NoOpNominations,
		Pending:         diffSlice(prev.Pending, cur.Pending),
		Inbox:           diffSlice(prev.Inbox, cur.Inbox),
		Reconciliations: diffSlice(prev.Reconciliations, cur.Reconciliations),
		Challenges:      diffSlice(prev.Challenges, cur.Challenges),
		Commissions:     diffSlice(prev.Commissions, cur.Commissions),
		Editions:        diffSlice(prev.Editions, cur.Editions),
		Predictions:     diffSlice(prev.Predictions, cur.Predictions),
		Lessons:         diffSlice(prev.Lessons, cur.Lessons),
		Decisions:       diffSlice(prev.Decisions, cur.Decisions),
	}
	d.SeenNominationAdd, d.SeenNominationDelete = diffBoolSet(prev.SeenNomination, cur.SeenNomination)
	d.PendingSetUpsert, d.PendingSetDelete = diffBoolSet(prev.PendingSet, cur.PendingSet)
	d.NominationByIDUpsert, _ = diffStringMap(prev.NominationByID, cur.NominationByID)
	d.LatestByIncidentUpsert, _ = diffStringMap(prev.LatestByIncident, cur.LatestByIncident)
	d.ChallengeByIncidentUpsert, _ = diffStringMap(prev.ChallengeByIncident, cur.ChallengeByIncident)
	d.CommissionByIncidentUpsert, _ = diffStringMap(prev.CommissionByIncident, cur.CommissionByIncident)
	d.ReconciledPairsAdd, _ = diffBoolSet(prev.ReconciledPairs, cur.ReconciledPairs)
	return d
}

func applyFrontDelta(base *durableFrontSnapshot, d *durableFrontDelta) {
	if base == nil || d == nil {
		return
	}
	if d.Schema != "" && d.Schema != durableFrontDeltaSchema {
		return
	}
	base.DeskID = d.DeskID
	base.LastNominationID = d.LastNominationID
	base.NoOpNominations = d.NoOpNominations
	base.SeenNomination = applyBoolSet(base.SeenNomination, d.SeenNominationAdd, d.SeenNominationDelete)
	base.Pending = applySlice(base.Pending, d.Pending)
	base.PendingSet = applyBoolSet(base.PendingSet, d.PendingSetUpsert, d.PendingSetDelete)
	base.Inbox = applySlice(base.Inbox, d.Inbox)
	base.NominationByID = applyStringMap(base.NominationByID, d.NominationByIDUpsert, nil)
	base.Reconciliations = applySlice(base.Reconciliations, d.Reconciliations)
	base.Challenges = applySlice(base.Challenges, d.Challenges)
	base.Commissions = applySlice(base.Commissions, d.Commissions)
	base.Editions = applySlice(base.Editions, d.Editions)
	base.Predictions = applySlice(base.Predictions, d.Predictions)
	base.Lessons = applySlice(base.Lessons, d.Lessons)
	base.Decisions = applySlice(base.Decisions, d.Decisions)
	base.LatestByIncident = applyStringMap(base.LatestByIncident, d.LatestByIncidentUpsert, nil)
	base.ChallengeByIncident = applyStringMap(base.ChallengeByIncident, d.ChallengeByIncidentUpsert, nil)
	base.CommissionByIncident = applyStringMap(base.CommissionByIncident, d.CommissionByIncidentUpsert, nil)
	base.ReconciledPairs = applyBoolSet(base.ReconciledPairs, d.ReconciledPairsAdd, nil)
}
