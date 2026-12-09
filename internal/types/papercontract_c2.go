//go:build papercontract

package types

import "time"

// Paper contract, cluster C2 (ForecastCore): the proposed T4 record bodies as
// real Go values. Nothing here is wired; with the tag off none of it exists.
// Every name carries the PaperC2 prefix so another cluster's file in this
// package cannot collide with it.

// PaperC2ForecastKind is T4's ForecastKind (the eight kinds of the task,
// SPINE 1 and 11 R6).
type PaperC2ForecastKind string

const (
	PaperC2Read         PaperC2ForecastKind = "read"
	PaperC2Prominence   PaperC2ForecastKind = "prominence"
	PaperC2Child        PaperC2ForecastKind = "child"
	PaperC2LessonEffect PaperC2ForecastKind = "lesson_effect"
	PaperC2Collision    PaperC2ForecastKind = "collision"
	PaperC2Retire       PaperC2ForecastKind = "retire"
	PaperC2Commitment   PaperC2ForecastKind = "commitment"
	PaperC2Delegation   PaperC2ForecastKind = "delegation"
)

// PaperC2AllKinds is the eight kinds in the order the task lists them.
var PaperC2AllKinds = []PaperC2ForecastKind{
	PaperC2Read, PaperC2Prominence, PaperC2Child, PaperC2LessonEffect,
	PaperC2Collision, PaperC2Retire, PaperC2Commitment, PaperC2Delegation,
}

// PaperC2NonClaimKinds is SPINE 5's claims-query exclusion list plus retire
// (SPINE 11 R6): the kinds that must not read as an open claim.
var PaperC2NonClaimKinds = []PaperC2ForecastKind{
	PaperC2Collision, PaperC2Prominence, PaperC2Child, PaperC2LessonEffect, PaperC2Read, PaperC2Retire,
}

// PaperC2SurpriseP is SPINE 12's SurpriseP default.
const PaperC2SurpriseP = 0.2

// PaperC2NodeRef is one node a forecast names (T4 contract).
type PaperC2NodeRef struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// PaperC2Binding is a collision's bind to an open forecast (T4 close 6).
type PaperC2Binding struct {
	ForecastID string  `json:"forecast_id"`
	Conflict   float64 `json:"conflict"`
}

// PaperC2Precommit is today's CommitmentPrecommit plus the fields T4 adds.
// Embedding keeps the JSON a strict superset of today's body.
type PaperC2Precommit struct {
	CommitmentPrecommit
	AuthorDesk   string              `json:"author_desk,omitempty"`
	ForecastKind PaperC2ForecastKind `json:"forecast_kind,omitempty"`
	Nodes        []PaperC2NodeRef    `json:"nodes,omitempty"`
	Horizon      string              `json:"horizon,omitempty"`
	Basis        string              `json:"basis,omitempty"`
	MeasureKind  PaperC2ForecastKind `json:"measure_kind,omitempty"`
	SourceID     string              `json:"source_id,omitempty"`
	Uncertainty  *float64            `json:"uncertainty,omitempty"`
	Binds        []PaperC2Binding    `json:"binds,omitempty"`
}

// PaperC2Resolve is today's CommitmentResolve plus the score fields T4 adds.
type PaperC2Resolve struct {
	CommitmentResolve
	Outcome           string   `json:"outcome,omitempty"`
	Basis             string   `json:"basis,omitempty"`
	ScorerDesk        string   `json:"scorer_desk,omitempty"`
	Self              bool     `json:"self,omitempty"`
	TargetAuthorDesk  string   `json:"target_author_desk,omitempty"`
	TargetKind        string   `json:"target_kind,omitempty"`
	SourceID          string   `json:"source_id,omitempty"`
	Horizon           string   `json:"horizon,omitempty"`
	Probability       *float64 `json:"probability,omitempty"`
	TargetCommittedAt string   `json:"target_committed_at,omitempty"`
	Surprise          bool     `json:"surprise,omitempty"`
}

// PaperC2ResolverFor is SPINE 5's correction: every forecast carries a
// Resolver, because typedCommitmentPrecommit refuses a precommit without one.
func PaperC2ResolverFor(kind PaperC2ForecastKind, delegate string) string {
	switch kind {
	case PaperC2Prominence, PaperC2Child, PaperC2LessonEffect, PaperC2Retire:
		return "host:settle"
	case PaperC2Collision:
		return "consumer"
	case PaperC2Read:
		return "host:read"
	}
	return delegate // commitment and delegation: as today, the cell names the desk
}

// PaperC2ForecastRefs is the one carrier of the proposed fields that exists
// today without editing a type: the record's SubjectRefs map (key regexp
// ^[a-z][a-z0-9_]{0,39}$). It survives the store round trip; it is not
// indexed, so it cannot serve node lookup.
func PaperC2ForecastRefs(kind PaperC2ForecastKind, author, horizon, nodeKey string) map[string]string {
	return map[string]string{"forecast_kind": string(kind), "author_desk": author, "horizon": horizon, "node": nodeKey}
}

// PaperC2SettleSurprise is the design-fix for residual line 65: an outcome the
// distribution has no bin for (expired, host:insufficient) has no probability,
// so it is never a surprise. The record carries no p, and Surprise stays false.
func PaperC2SettleSurprise(distribution map[string]float64, outcome string) (p float64, hasP, surprise bool) {
	p, hasP = distribution[outcome]
	if !hasP {
		return 0, false, false
	}
	return p, true, p < PaperC2SurpriseP
}

// PaperC2DelegationOutcome derives yes or no for a delegation from fields a
// delegate's answer already carries: a final Report's StopReason, or a Reply.
// ok is false when nothing has been answered. It uses only existing fields;
// CommitmentReport has no verdict.
func PaperC2DelegationOutcome(answer CommitmentRecord) (outcome string, ok bool) {
	if answer.RecordKind() != CommitmentKindReport {
		return "", false
	}
	if answer.Report == nil {
		return "yes", true // a Reply (Report nil, RelatedIDs set) is the answer itself
	}
	if !answer.Final {
		return "", false // progress, not an outcome
	}
	switch answer.Report.StopReason {
	case TaskClosureDone, "completed", "final", "empty":
		return "yes", true
	}
	return "no", true // deadline, cancelled, expired_in_queue, run_*, interrupted_by_restart, ...
}

// PaperC2DelegationSettle is the derivation DESIGN-FIX 3 asks for: the host's
// settle outcome for one delegation from its answers and the horizon. An
// answer settles yes or no through PaperC2DelegationOutcome; with no answer
// the outcome is "expired" once now has reached the horizon, and ok is false
// before it. Expired carries no probability, so it is never a surprise.
func PaperC2DelegationSettle(answers []CommitmentRecord, horizon, now time.Time) (outcome string, ok bool) {
	for _, a := range answers {
		if o, answered := PaperC2DelegationOutcome(a); answered {
			return o, true
		}
	}
	if !now.Before(horizon) {
		return "expired", true
	}
	return "", false
}
