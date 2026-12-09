//go:build papercontract

package types

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Paper contract, cluster C1 (PlannerReach): proposed types and the proposed
// pure raw-share check (T6 close 1, T4 bases). Nothing here is wired; the
// tests in internal/store/papercontract_c1_test.go push the carried records
// through the existing path and run the check over what the planner can see.

// C1BasisKind is the admission class of a score's basis string.
type C1BasisKind string

const (
	C1BasisRaw   C1BasisKind = "raw"
	C1BasisLater C1BasisKind = "later"
	C1BasisHost  C1BasisKind = "host"
)

// C1Basis is a parsed basis: raw:<capture id>[#<span>], later:<id>[,<id>...],
// host:<name>.
type C1Basis struct {
	Kind      C1BasisKind
	CaptureID string
	Span      string
	RecordIDs []string
	Host      string
}

// C1ParseBasis parses the shape only. It cannot say a raw span exists or was
// read: that needs the capture body or a read ledger, neither of which the
// store has.
func C1ParseBasis(s string) (C1Basis, error) {
	kind, rest, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok || strings.TrimSpace(rest) == "" {
		return C1Basis{}, fmt.Errorf("basis %q is not raw:, later: or host:", s)
	}
	switch C1BasisKind(kind) {
	case C1BasisRaw:
		id, span, _ := strings.Cut(rest, "#")
		if strings.TrimSpace(id) == "" {
			return C1Basis{}, fmt.Errorf("basis %q names no capture", s)
		}
		return C1Basis{Kind: C1BasisRaw, CaptureID: id, Span: span}, nil
	case C1BasisLater:
		ids := strings.Split(rest, ",")
		for _, id := range ids {
			if strings.TrimSpace(id) == "" {
				return C1Basis{}, fmt.Errorf("basis %q has an empty record id", s)
			}
		}
		return C1Basis{Kind: C1BasisLater, RecordIDs: ids}, nil
	case C1BasisHost:
		return C1Basis{Kind: C1BasisHost, Host: rest}, nil
	}
	return C1Basis{}, fmt.Errorf("basis %q is not raw:, later: or host:", s)
}

// C1ScoreBody is the proposed body of a score (SPINE 1: Resolve plus T4's
// fields plus Surprise). CommitmentResolve has Verdict and EvidenceRefs only;
// P, Basis and Surprise have no field.
type C1ScoreBody struct {
	ForecastID string
	Outcome    string
	P          float64
	Basis      string
	Surprise   bool
}

// C1CarryScore is the only serialisation today's fields allow: the target is
// ParentID, the outcome is Resolve.Verdict, the basis is Resolve.EvidenceRefs.
// P and Surprise are dropped (they have nowhere to go).
func C1CarryScore(rec CommitmentRecord, b C1ScoreBody) CommitmentRecord {
	rec.Kind = CommitmentKindResolve
	rec.ParentID = b.ForecastID
	rec.Resolve = &CommitmentResolve{Verdict: b.Outcome, EvidenceRefs: []string{b.Basis}}
	return rec
}

// C1BasisOf reads the basis back from a carried score.
func C1BasisOf(rec CommitmentRecord) string {
	if rec.Resolve == nil || len(rec.Resolve.EvidenceRefs) == 0 {
		return ""
	}
	return rec.Resolve.EvidenceRefs[0]
}

// C1DeliveryItem and C1Delivery are SPINE 1's delivery body.
type C1DeliveryItem struct {
	CollisionID string   `json:"collision_id"`
	CaptureID   string   `json:"capture_id"`
	Nodes       []string `json:"nodes,omitempty"`
}

type C1Delivery struct {
	Reason string           `json:"reason"`
	Wake   bool             `json:"wake"`
	Items  []C1DeliveryItem `json:"items"`
}

// C1Used is one collision named in a delivery or route record in the desk's
// inbox over the command's cursor range.
type C1Used struct {
	CollisionID string
	Uncertainty float64
	Seq         int64
	// CaptureID is the capture the collision was raised on, read by the
	// planner from the collision record it already loads.
	CaptureID string
	// Exempt is set by the planner when the collision is already governed or
	// expired, or its capture is known unreadable (DESIGN-FIX in C1.md).
	Exempt bool
}

// C1ShareInput is everything T6 close 1 needs, and all of it is a record the
// planner can read or the command itself.
type C1ShareInput struct {
	RecordID  string
	Used      []C1Used
	RawScored map[string]bool // collision ids with a raw: resolve staged in this command
	// RawCaptures, when non-nil, maps a collision id to the capture its staged
	// raw: basis names; a raw score counts only when that capture is the
	// collision's own (the one check on a forged raw basis the planner can make).
	RawCaptures map[string]string
	Accuracy    float64 // trustee capture, kind collision
	Floor       float64 // RawFloor
}

// C1Share is max(floor, 1 - accuracy).
func C1Share(accuracy, floor float64) float64 { return math.Max(floor, 1-accuracy) }

// C1Required is 0 when nothing is used, else max(1, ceil(share*|used|)).
func C1Required(used int, share float64) int {
	if used == 0 {
		return 0
	}
	n := int(math.Ceil(share*float64(used) - 1e-9))
	if n < 1 {
		n = 1
	}
	return n
}

// C1CheckRawShare is the proposed planner check. Its text is close 1's.
func C1CheckRawShare(in C1ShareInput) error {
	var due []C1Used
	for _, u := range in.Used {
		if !u.Exempt {
			due = append(due, u)
		}
	}
	required := C1Required(len(due), C1Share(in.Accuracy, in.Floor))
	scored := 0
	var missing []C1Used
	for _, u := range due {
		counts := in.RawScored[u.CollisionID]
		if counts && in.RawCaptures != nil && u.CaptureID != "" && in.RawCaptures[u.CollisionID] != u.CaptureID {
			counts = false
		}
		if counts {
			scored++
		} else {
			missing = append(missing, u)
		}
	}
	if scored >= required {
		return nil
	}
	sort.SliceStable(missing, func(i, j int) bool {
		if missing[i].Uncertainty != missing[j].Uncertainty {
			return missing[i].Uncertainty > missing[j].Uncertainty
		}
		return missing[i].Seq < missing[j].Seq
	})
	picks := make([]string, 0, len(missing))
	for _, u := range missing {
		picks = append(picks, u.CollisionID)
	}
	return fmt.Errorf("record %s: %d raw reads required, %d staged; read raw: %s", in.RecordID, required, scored, strings.Join(picks, ", "))
}
