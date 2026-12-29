package newsroom

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

// Current carries scalar state. Histories are appended or replaced independently,
// and sets carry their changed entries. New incidents still use a full snapshot.
type incidentChange struct {
	Base               string                             `json:"base"`
	Current            durableIncidentSnapshot            `json:"current"`
	Entities           *durableSliceDelta[string]         `json:"entities,omitempty"`
	Tokens             map[string]bool                    `json:"tokens,omitempty"`
	TokensDelete       []string                           `json:"tokens_delete,omitempty"`
	Captures           *durableSliceDelta[string]         `json:"captures,omitempty"`
	CaptureSet         map[string]bool                    `json:"capture_set,omitempty"`
	CaptureSetDelete   []string                           `json:"capture_set_delete,omitempty"`
	Accounted          map[string]bool                    `json:"accounted,omitempty"`
	AccountedDelete    []string                           `json:"accounted_delete,omitempty"`
	Publishers         *durableSliceDelta[string]         `json:"publishers,omitempty"`
	PublisherSet       map[string]bool                    `json:"publisher_set,omitempty"`
	PublisherSetDelete []string                           `json:"publisher_set_delete,omitempty"`
	Corrections        *durableSliceDelta[string]         `json:"corrections,omitempty"`
	Beliefs            *durableSliceDelta[BeliefRecord]   `json:"beliefs,omitempty"`
	Disputes           *durableSliceDelta[DisputedFact]   `json:"disputes,omitempty"`
	OpenQuestions      *durableSliceDelta[OpenQuestion]   `json:"open_questions,omitempty"`
	Decisions          *durableSliceDelta[DecisionRecord] `json:"decisions,omitempty"`
	PriorDecisions     *durableSliceDelta[DecisionRecord] `json:"prior_decisions,omitempty"`
	RevisionIDs        *durableSliceDelta[string]         `json:"revision_ids,omitempty"`
	PublicationIDs     *durableSliceDelta[string]         `json:"publication_ids,omitempty"`
	NominationIDs      *durableSliceDelta[string]         `json:"nomination_ids,omitempty"`
	ResearchIDs        *durableSliceDelta[string]         `json:"research_ids,omitempty"`
	Citations          *durableSliceDelta[string]         `json:"citations,omitempty"`
	CitedSet           map[string]bool                    `json:"cited_set,omitempty"`
	CitedSetDelete     []string                           `json:"cited_set_delete,omitempty"`
}

func incidentBase(old durableIncidentSnapshot) string {
	raw, err := json.Marshal(old)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
func changeIncident(old, next durableIncidentSnapshot) incidentChange {
	d := incidentChange{Base: incidentBase(old), Current: next}
	d.Entities = diffSlice(old.Entities, next.Entities)
	d.Current.Entities = nil
	d.Tokens, d.TokensDelete = diffStringMap(old.Tokens, next.Tokens)
	d.Current.Tokens = nil
	d.Captures = diffSlice(old.Captures, next.Captures)
	d.Current.Captures = nil
	d.CaptureSet, d.CaptureSetDelete = diffStringMap(old.CaptureSet, next.CaptureSet)
	d.Current.CaptureSet = nil
	d.Accounted, d.AccountedDelete = diffStringMap(old.Accounted, next.Accounted)
	d.Current.Accounted = nil
	d.Publishers = diffSlice(old.Publishers, next.Publishers)
	d.Current.Publishers = nil
	d.PublisherSet, d.PublisherSetDelete = diffStringMap(old.PublisherSet, next.PublisherSet)
	d.Current.PublisherSet = nil
	d.Corrections = diffSlice(old.Corrections, next.Corrections)
	d.Current.Corrections = nil
	d.Beliefs = diffSlice(old.Beliefs, next.Beliefs)
	d.Current.Beliefs = nil
	d.Disputes = diffSlice(old.Disputes, next.Disputes)
	d.Current.Disputes = nil
	d.OpenQuestions = diffSlice(old.OpenQuestions, next.OpenQuestions)
	d.Current.OpenQuestions = nil
	d.Decisions = diffSlice(old.Decisions, next.Decisions)
	d.Current.Decisions = nil
	d.PriorDecisions = diffSlice(old.PriorDecisions, next.PriorDecisions)
	d.Current.PriorDecisions = nil
	d.RevisionIDs = diffSlice(old.RevisionIDs, next.RevisionIDs)
	d.Current.RevisionIDs = nil
	d.PublicationIDs = diffSlice(old.PublicationIDs, next.PublicationIDs)
	d.Current.PublicationIDs = nil
	d.NominationIDs = diffSlice(old.NominationIDs, next.NominationIDs)
	d.Current.NominationIDs = nil
	d.ResearchIDs = diffSlice(old.ResearchIDs, next.ResearchIDs)
	d.Current.ResearchIDs = nil
	d.Citations = diffSlice(old.Citations, next.Citations)
	d.Current.Citations = nil
	d.CitedSet, d.CitedSetDelete = diffStringMap(old.CitedSet, next.CitedSet)
	d.Current.CitedSet = nil
	return d
}
func (d incidentChange) apply(old durableIncidentSnapshot) durableIncidentSnapshot {
	out := d.Current
	out.Entities = applySlice(slices.Clip(old.Entities), d.Entities)
	out.Tokens = applyStringMap(maps.Clone(old.Tokens), d.Tokens, d.TokensDelete)
	out.Captures = applySlice(slices.Clip(old.Captures), d.Captures)
	out.CaptureSet = applyStringMap(maps.Clone(old.CaptureSet), d.CaptureSet, d.CaptureSetDelete)
	out.Accounted = applyStringMap(maps.Clone(old.Accounted), d.Accounted, d.AccountedDelete)
	out.Publishers = applySlice(slices.Clip(old.Publishers), d.Publishers)
	out.PublisherSet = applyStringMap(maps.Clone(old.PublisherSet), d.PublisherSet, d.PublisherSetDelete)
	out.Corrections = applySlice(slices.Clip(old.Corrections), d.Corrections)
	out.Beliefs = applySlice(slices.Clip(old.Beliefs), d.Beliefs)
	out.Disputes = applySlice(slices.Clip(old.Disputes), d.Disputes)
	out.OpenQuestions = applySlice(slices.Clip(old.OpenQuestions), d.OpenQuestions)
	out.Decisions = applySlice(slices.Clip(old.Decisions), d.Decisions)
	out.PriorDecisions = applySlice(slices.Clip(old.PriorDecisions), d.PriorDecisions)
	out.RevisionIDs = applySlice(slices.Clip(old.RevisionIDs), d.RevisionIDs)
	out.PublicationIDs = applySlice(slices.Clip(old.PublicationIDs), d.PublicationIDs)
	out.NominationIDs = applySlice(slices.Clip(old.NominationIDs), d.NominationIDs)
	out.ResearchIDs = applySlice(slices.Clip(old.ResearchIDs), d.ResearchIDs)
	out.Citations = applySlice(slices.Clip(old.Citations), d.Citations)
	out.CitedSet = applyStringMap(maps.Clone(old.CitedSet), d.CitedSet, d.CitedSetDelete)
	return out
}
func applyIncidentChanges(base *durableDeskSnapshot, d *durableDeskDelta) error {
	if len(d.IncidentChanges) == 0 {
		return nil
	}
	index := map[string]int{}
	for i, inc := range base.Incidents {
		index[inc.ID] = i
	}
	for _, inc := range d.IncidentsUpsert {
		delete(index, inc.ID)
	}
	updated := slices.Clone(base.Incidents)
	for _, change := range d.IncidentChanges {
		id := change.Current.ID
		i, ok := index[id]
		if !ok || change.Base == "" || incidentBase(base.Incidents[i]) != change.Base {
			return fmt.Errorf("invalid incident base %q", id)
		}
		delete(index, id)
		updated[i] = change.apply(base.Incidents[i])
	}
	base.Incidents = updated
	return nil
}
