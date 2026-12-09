//go:build papercontract

package types

import (
	"math"
	"strings"
)

// Paper contract C5 (Trust): proposed types only. Nothing here is wired.
// Names carry a C5 prefix so other clusters' files in this package cannot
// collide with them.

// C5CommitmentTrust is T6's Trust body per the closing note (item 3):
// Trust{Truster, Trustee, ClaimKind, SourceKey?} plus the stats the planner
// fills in. It would be a pointer field `Trust` on CommitmentRecord; that field
// does not exist today (types/commitment.go CommitmentRecord).
type C5CommitmentTrust struct {
	Truster     string  `json:"truster,omitempty"` // stamped by the planner from SenderInbox
	Trustee     string  `json:"trustee"`           // a full desk address: capture:<owner>, beat:<id>
	ClaimKind   string  `json:"claim_kind"`        // collision, prominence, ...
	SourceKey   string  `json:"source_key,omitempty"`
	Accuracy    float64 `json:"accuracy"`
	AccuracyN   int     `json:"accuracy_n"`
	Difference  float64 `json:"difference"`
	DifferenceN int     `json:"difference_n"`
}

// C5TrustRecord is a CommitmentRecord as the design would put it on the wire:
// the existing record with the proposed `trust` pointer field beside it.
type C5TrustRecord struct {
	CommitmentRecord
	Trust *C5CommitmentTrust `json:"trust,omitempty"`
}

// C5TrustSubtype is the proposed directive subtype. It is not in
// IsValidDirectiveSubtype today.
const C5TrustSubtype CommitmentDirectiveSubtype = "trust"

// C5ScoreRow is one stored score as TrustStats reads it. Every stamp is T4's
// (host-written from the target forecast); none is on CommitmentResolve today.
type C5ScoreRow struct {
	RecordID         string
	ForecastID       string // the scored forecast's record id
	TargetAuthorDesk string // full address of the forecast's author
	TargetKind       string
	TargetSourceKey  string  // bare source id; empty for non-collisions
	Self             bool    // scorer == author
	Governing        bool    // the host settle, or the first external score
	Expired          bool    // expired or lapse settle: no probability
	Probability      float64 // probability the author gave the outcome that came
}

// C5Stats is TrustStats' result.
type C5Stats struct {
	Accuracy    float64
	AccuracyN   int
	Difference  float64
	DifferenceN int
}

// C5TrustStats is the proposed pure function (closing note item 2).
//
//	Accuracy   = exp(mean ln max(p, 0.01)) over governing external scores of
//	             forecasts with TargetAuthorDesk == trustee and TargetKind ==
//	             claimKind (and TargetSourceKey == sourceKey when set);
//	             expired and lapse settles are excluded.
//	Difference = mean(self p - external p) over forecasts that have both.
//
// With no rows Accuracy is 0 and AccuracyN 0 (the caller applies its prior).
func C5TrustStats(scores []C5ScoreRow, trustee, claimKind, sourceKey string) C5Stats {
	var out C5Stats
	var logSum float64
	external := map[string]float64{}
	self := map[string]float64{}
	for _, r := range scores {
		if r.TargetAuthorDesk != trustee || r.TargetKind != claimKind || r.Expired {
			continue
		}
		if sourceKey != "" && r.TargetSourceKey != sourceKey {
			continue
		}
		if r.Self {
			self[r.ForecastID] = r.Probability
			continue
		}
		if !r.Governing {
			continue
		}
		logSum += math.Log(math.Max(r.Probability, 0.01))
		out.AccuracyN++
		external[r.ForecastID] = r.Probability
	}
	if out.AccuracyN > 0 {
		out.Accuracy = math.Exp(logSum / float64(out.AccuracyN))
	}
	var diff float64
	for id, e := range external {
		if s, ok := self[id]; ok {
			diff += s - e
			out.DifferenceN++
		}
	}
	if out.DifferenceN > 0 {
		out.Difference = diff / float64(out.DifferenceN)
	}
	return out
}

// C5SourceKeyOfInbox is the proposed source key: the bare source id, the
// inbox suffix after "source:", the same form as Captures.SourceID.
func C5SourceKeyOfInbox(inbox string) (string, bool) {
	k, ok := strings.CutPrefix(inbox, "source:")
	return k, ok && strings.TrimSpace(k) != ""
}
