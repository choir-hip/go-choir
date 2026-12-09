package types

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
)

// Notice body kinds (paper redesign ST1, SPINE.v3 13.5 D1). A notice's
// Directive.Body may be a typed JSON object with a "kind". The
// nine kinds below are validated here, as pure checks on shape, keys, sums
// and enums. A notice whose body is not such an object, or whose first key is
// not "kind", or whose kind is not one of the nine, is not touched: it is a
// plain notice, exactly as before. No producer writes these yet.
const (
	NoticeKindDelivery = "delivery"
	NoticeKindRollup   = "rollup"
	NoticeKindReparent = "reparent"
	NoticeKindRetire   = "retire"
	NoticeKindTrust    = "trust"
	NoticeKindLesson   = "lesson"
	NoticeKindOrder    = "order"
	NoticeKindGraphed  = "graphed"
	NoticeKindRetract  = "retract"
)

// NoticeBodyKinds is the nine kinds.
var NoticeBodyKinds = []string{
	NoticeKindDelivery, NoticeKindRollup, NoticeKindReparent, NoticeKindRetire, NoticeKindTrust,
	NoticeKindLesson, NoticeKindOrder, NoticeKindGraphed, NoticeKindRetract,
}

// NoticeDeliveryItem is one entry of a delivery body.
type NoticeDeliveryItem struct {
	CollisionID  string   `json:"collision_id,omitempty"`
	CaptureID    string   `json:"capture_id,omitempty"`
	Nodes        []string `json:"nodes,omitempty"`
	ConflictMass float64  `json:"conflict_mass,omitempty"`
	ForecastID   string   `json:"forecast_id,omitempty"`
	Doc          string   `json:"doc,omitempty"`
	Expected1D   float64  `json:"expected_1d,omitempty"`
}

// NoticeDelivery is the body of kind delivery. Reason is match, lapse,
// child_change or tree; Wake says whether the delivery wakes its desk.
type NoticeDelivery struct {
	Kind   string               `json:"kind"`
	Reason string               `json:"reason"`
	Wake   bool                 `json:"wake"`
	Items  []NoticeDeliveryItem `json:"items"`
}

// NoticeRollupStory is one story of a rollup. The beat's cell names the doc;
// the host stamps the expected counts per horizon.
type NoticeRollupStory struct {
	Doc         string  `json:"doc"`
	Expected1D  float64 `json:"expected_1d,omitempty"`
	Expected7D  float64 `json:"expected_7d,omitempty"`
	Expected30D float64 `json:"expected_30d,omitempty"`
}

// NoticeRollup is the body of kind rollup.
type NoticeRollup struct {
	Kind       string              `json:"kind"`
	Stories    []NoticeRollupStory `json:"stories"`
	Surprise   bool                `json:"surprise,omitempty"`
	Supersedes string              `json:"supersedes,omitempty"`
}

// NoticeReparent is the body of kind reparent.
type NoticeReparent struct {
	Kind string `json:"kind"`
	From string `json:"from"`
	To   string `json:"to"`
}

// NoticeRetire is the body of kind retire. The target is the notice's inbox.
type NoticeRetire struct {
	Kind string `json:"kind"`
	Why  string `json:"why"`
}

// NoticeTrust is the body of kind trust: identity fields from the truster's
// cell. The statistics are stamped by the host and optional here.
type NoticeTrust struct {
	Kind        string   `json:"kind"`
	Truster     string   `json:"truster"`
	Trustee     string   `json:"trustee"`
	ClaimKind   string   `json:"claim_kind"`
	SourceKey   string   `json:"source_key,omitempty"`
	Accuracy    *float64 `json:"accuracy,omitempty"`
	AccuracyN   int      `json:"accuracy_n,omitempty"`
	Difference  *float64 `json:"difference,omitempty"`
	DifferenceN int      `json:"difference_n,omitempty"`
}

// NoticeLessonSource is the about_kind of a lesson about one source.
const NoticeLessonSource = "source"

// NoticeLesson is the body of kind lesson. Effect is the author's
// distribution over better, same and worse.
type NoticeLesson struct {
	Kind      string             `json:"kind"`
	Text      string             `json:"text"`
	AboutKind string             `json:"about_kind"`
	SourceKey string             `json:"source_key,omitempty"`
	Effect    map[string]float64 `json:"effect"`
}

// NoticeOrderEntry is one publication slot of a front order, by doc id.
type NoticeOrderEntry struct {
	DocID string `json:"doc_id"`
}

// NoticeOrder is the body of kind order. An empty order is the front's own
// act and is valid.
type NoticeOrder struct {
	Kind    string             `json:"kind"`
	Entries []NoticeOrderEntry `json:"entries"`
	Why     string             `json:"why,omitempty"`
}

// NoticeGraphChange is the graph change a graphed body carries.
type NoticeGraphChange struct {
	EventID    string   `json:"event_id,omitempty"`
	EntityKeys []string `json:"entity_keys,omitempty"`
	LabelKeys  []string `json:"label_keys,omitempty"`
}

// NoticeGraphed is the body of kind graphed.
type NoticeGraphed struct {
	Kind     string            `json:"kind"`
	Captures []string          `json:"captures"`
	Change   NoticeGraphChange `json:"change"`
}

// NoticeRetract is the body of kind retract: an author withdraws one of its
// own lessons.
type NoticeRetract struct {
	Kind     string `json:"kind"`
	LessonID string `json:"lesson_id"`
}

// NoticeBodyKind returns the kind of a notice body when the body is a JSON
// object with a string "kind" that is one of the nine kinds. Anything else
// returns "", false: such a notice is a plain notice. The design says the kind
// is the first field; it is read here from any position, because Go maps and
// most encoders do not keep key order, and a kind that is found is checked
// the same either way.
func NoticeBodyKind(body string) (string, bool) {
	var probe struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal([]byte(body), &probe); err != nil {
		return "", false
	}
	for _, k := range NoticeBodyKinds {
		if k == probe.Kind {
			return k, true
		}
	}
	return "", false
}

// ValidateNoticeBody checks a notice record's typed body. It returns nil for
// a record that is not a notice or whose body is not one of the nine kinds.
// For a typed body it checks the shape (unknown keys refused), enums, sums
// and, for retract, that the record is addressed to the sender's own ledger. It reads only the record. What needs the store (that a lesson to
// retract exists and is the author's own, that a delivery names real
// collisions) belongs to the planner stations.
func ValidateNoticeBody(rec CommitmentRecord) error {
	if rec.Directive == nil || !rec.Directive.Subtype.IsNotice() {
		return nil
	}
	body := rec.Directive.Body
	kind, ok := NoticeBodyKind(body)
	if !ok {
		return nil
	}
	if err := validateNoticeShape(kind, body, rec); err != nil {
		return fmt.Errorf("%s notice %s: %w", kind, rec.RecordID, err)
	}
	return nil
}

func decodeStrict(body string, into any) error {
	dec := json.NewDecoder(strings.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("trailing data after the body")
	}
	return nil
}

func validateNoticeShape(kind, body string, rec CommitmentRecord) error {
	switch kind {
	case NoticeKindDelivery:
		var b NoticeDelivery
		if err := decodeStrict(body, &b); err != nil {
			return err
		}
		switch b.Reason {
		case "match", "lapse", "child_change", "tree":
		default:
			return fmt.Errorf("reason %q is not match, lapse, child_change or tree", b.Reason)
		}
		if len(b.Items) == 0 {
			return fmt.Errorf("a delivery names at least one item")
		}
		for i, it := range b.Items {
			if strings.TrimSpace(it.CollisionID) == "" && strings.TrimSpace(it.ForecastID) == "" && strings.TrimSpace(it.Doc) == "" {
				return fmt.Errorf("item %d names no collision, forecast or doc", i)
			}
			if !finiteIn(it.ConflictMass, 0, 1) {
				return fmt.Errorf("item %d conflict_mass %v is not in [0,1]", i, it.ConflictMass)
			}
			if !finiteIn(it.Expected1D, 0, math.MaxFloat64) {
				return fmt.Errorf("item %d expected_1d %v is negative or not finite", i, it.Expected1D)
			}
		}
	case NoticeKindRollup:
		var b NoticeRollup
		if err := decodeStrict(body, &b); err != nil {
			return err
		}
		seen := map[string]bool{}
		for i, st := range b.Stories {
			if strings.TrimSpace(st.Doc) == "" {
				return fmt.Errorf("story %d names no doc", i)
			}
			if seen[st.Doc] {
				return fmt.Errorf("story %s appears twice", st.Doc)
			}
			seen[st.Doc] = true
			for _, v := range []float64{st.Expected1D, st.Expected7D, st.Expected30D} {
				if !finiteIn(v, 0, math.MaxFloat64) {
					return fmt.Errorf("story %s has an expected count %v that is negative or not finite", st.Doc, v)
				}
			}
		}
	case NoticeKindReparent:
		var b NoticeReparent
		if err := decodeStrict(body, &b); err != nil {
			return err
		}
		if !deskAddress(b.From) || !deskAddress(b.To) || b.From == b.To {
			return fmt.Errorf("reparent needs two distinct desk:subject addresses (%q, %q)", b.From, b.To)
		}
	case NoticeKindRetire:
		var b NoticeRetire
		if err := decodeStrict(body, &b); err != nil {
			return err
		}
		if strings.TrimSpace(b.Why) == "" {
			return fmt.Errorf("a retire states why")
		}
	case NoticeKindTrust:
		var b NoticeTrust
		if err := decodeStrict(body, &b); err != nil {
			return err
		}
		if !deskAddress(b.Truster) || !deskAddress(b.Trustee) {
			return fmt.Errorf("trust needs desk:subject truster and trustee (%q, %q)", b.Truster, b.Trustee)
		}
		if strings.TrimSpace(b.ClaimKind) == "" {
			return fmt.Errorf("trust names a claim_kind")
		}
		if b.Accuracy != nil && !finiteIn(*b.Accuracy, 0, 1) {
			return fmt.Errorf("accuracy %v is not in [0,1]", *b.Accuracy)
		}
		if b.Difference != nil && (math.IsNaN(*b.Difference) || math.IsInf(*b.Difference, 0)) {
			return fmt.Errorf("difference is not finite")
		}
		if b.AccuracyN < 0 || b.DifferenceN < 0 {
			return fmt.Errorf("a count is negative")
		}
	case NoticeKindLesson:
		var b NoticeLesson
		if err := decodeStrict(body, &b); err != nil {
			return err
		}
		if strings.TrimSpace(b.Text) == "" || strings.TrimSpace(b.AboutKind) == "" || len(b.Effect) == 0 {
			return fmt.Errorf("a lesson needs text, an about kind and its effect bins")
		}
		isSource := b.AboutKind == NoticeLessonSource
		if isSource && strings.TrimSpace(b.SourceKey) == "" {
			return fmt.Errorf("a source lesson names its source")
		}
		if !isSource && b.SourceKey != "" {
			return fmt.Errorf("a non-source lesson names no source")
		}
		sum := 0.0
		for bin, p := range b.Effect {
			if bin != "better" && bin != "same" && bin != "worse" {
				return fmt.Errorf("effect bin %q is not better, same or worse", bin)
			}
			if !finiteIn(p, 0, 1) {
				return fmt.Errorf("effect bin %s probability %v is not in [0,1]", bin, p)
			}
			sum += p
		}
		if math.Abs(sum-1) > 1e-6 {
			return fmt.Errorf("effect bins sum to %v, not 1", sum)
		}
	case NoticeKindOrder:
		var b NoticeOrder
		if err := decodeStrict(body, &b); err != nil {
			return err
		}
		seen := map[string]bool{}
		for i, e := range b.Entries {
			if strings.TrimSpace(e.DocID) == "" {
				return fmt.Errorf("entry %d names no doc", i)
			}
			if seen[e.DocID] {
				return fmt.Errorf("entry %s appears twice", e.DocID)
			}
			seen[e.DocID] = true
		}
	case NoticeKindGraphed:
		var b NoticeGraphed
		if err := decodeStrict(body, &b); err != nil {
			return err
		}
		if len(b.Captures) == 0 {
			return fmt.Errorf("a graphed notice names at least one capture")
		}
		seen := map[string]bool{}
		for _, c := range b.Captures {
			if strings.TrimSpace(c) == "" || seen[c] {
				return fmt.Errorf("capture %q is empty or repeated", c)
			}
			seen[c] = true
		}
	case NoticeKindRetract:
		var b NoticeRetract
		if err := decodeStrict(body, &b); err != nil {
			return err
		}
		if strings.TrimSpace(b.LessonID) == "" {
			return fmt.Errorf("a retract names its lesson_id")
		}
		return ownLedger(rec)
	}
	return nil
}

// ownLedger requires a record to sit in the ledger of the desk that sent it:
// inbox "ledger:<author>" from sender <author>. Only retract is held to this
// shape here (X3: author-only); the ledger-sender rule for every other ledger
// record, and the check that the lesson exists and is the author's, are ST7.
func ownLedger(rec CommitmentRecord) error {
	if rec.Inbox != "ledger:"+rec.SenderInbox {
		return fmt.Errorf("this kind goes to ledger:%s, not %s", rec.SenderInbox, rec.Inbox)
	}
	return nil
}

func deskAddress(a string) bool {
	desk, subject, ok := strings.Cut(a, ":")
	return ok && strings.TrimSpace(desk) != "" && strings.TrimSpace(subject) != ""
}

func finiteIn(v, lo, hi float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= lo && v <= hi
}
