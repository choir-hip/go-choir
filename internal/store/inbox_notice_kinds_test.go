package store

import (
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// ST1: a notice body is parsed by its "kind" (nine kinds). Anything
// else is a plain notice, exactly as before.

func noticeWithBody(id, from, to, body string) types.CommitmentRecord {
	rec := inboxRecord(id, from, to)
	rec.Kind = types.CommitmentKindDirective
	rec.Directive = &types.CommitmentDirective{Subtype: types.CommitmentDirectiveNotice, Body: body}
	return rec
}

func TestInboxNoticeKindsAdmitValidBodies(t *testing.T) {
	cases := []struct {
		name, from, to, body string
		system               bool
	}{
		{"delivery", "host:delivery", "beat:world", `{"kind":"delivery","reason":"match","wake":true,"items":[{"collision_id":"c1","capture_id":"cap1","nodes":["story:d1"],"conflict_mass":0.4,"forecast_id":"f1","doc":"d1","expected_1d":2.5}]}`, true},
		{"rollup", "beat:world", "front:o", `{"kind":"rollup","stories":[{"doc":"d1"},{"doc":"d2","expected_1d":3}],"surprise":true,"supersedes":"r0"}`, false},
		{"rollup empty", "beat:world", "front:o", `{"kind":"rollup","stories":[]}`, false},
		{"reparent", "offbeat:beat:world", "texture:s1", `{"kind":"reparent","from":"offbeat:beat:world","to":"beat:world.tech"}`, false},
		{"retire", "beat:world", "texture:s1", `{"kind":"retire","why":"quiet"}`, false},
		{"trust", "front:o", "ledger:front:o", `{"kind":"trust","truster":"front:o","trustee":"beat:world","claim_kind":"prominence"}`, false},
		{"trust stamped", "front:o", "ledger:front:o", `{"kind":"trust","truster":"front:o","trustee":"capture:o","claim_kind":"collision","source_key":"rss","accuracy":0.8,"accuracy_n":10,"difference":-0.1,"difference_n":4}`, false},
		{"lesson", "texture:s1", "ledger:texture:s1", `{"kind":"lesson","text":"read twice","about_kind":"read","effect":{"better":0.6,"same":0.3,"worse":0.1}}`, false},
		{"source lesson", "texture:s1", "ledger:texture:s1", `{"kind":"lesson","text":"x","about_kind":"source","source_key":"rss","effect":{"better":1}}`, false},
		{"order", "front:o", "ledger:front:o", `{"kind":"order","entries":[{"doc_id":"d1"},{"doc_id":"d2"}],"why":"departs"}`, false},
		{"order empty", "front:o", "ledger:front:o", `{"kind":"order","entries":[]}`, false},
		{"graphed", "capture:o", "source:rss", `{"kind":"graphed","captures":["cap1"],"change":{"event_id":"e1","entity_keys":["entity:a"]}}`, false},
		{"retract", "texture:s1", "ledger:texture:s1", `{"kind":"retract","lesson_id":"rec-9"}`, false},
	}
	s := openTestStore(t)
	for i, c := range cases {
		rec := noticeWithBody("kind-ok-"+string(rune('a'+i)), c.from, c.to, c.body)
		if c.system {
			rec.EmitterKind = types.CommitmentEmitterSystem
		}
		if _, err := commitInbox(t, s, "kind-ok-cmd-"+string(rune('a'+i)), nil, rec); err != nil {
			t.Errorf("%s: valid body refused: %v", c.name, err)
		}
	}
}

func TestInboxNoticeKindsRefuseBadShapes(t *testing.T) {
	cases := []struct{ name, from, to, body, want string }{
		{"delivery reason", "host:delivery", "beat:world", `{"kind":"delivery","reason":"x","wake":true,"items":[{"doc":"d"}]}`, "reason"},
		{"delivery no items", "host:delivery", "beat:world", `{"kind":"delivery","reason":"match","wake":false,"items":[]}`, "at least one item"},
		{"delivery mass", "host:delivery", "beat:world", `{"kind":"delivery","reason":"match","wake":false,"items":[{"collision_id":"c","conflict_mass":2}]}`, "conflict_mass"},
		{"delivery unknown key", "host:delivery", "beat:world", `{"kind":"delivery","reason":"match","wake":false,"items":[{"collision_id":"c"}],"extra":1}`, "unknown field"},
		{"rollup duplicate", "beat:world", "front:o", `{"kind":"rollup","stories":[{"doc":"d1"},{"doc":"d1"}]}`, "twice"},
		{"rollup no doc", "beat:world", "front:o", `{"kind":"rollup","stories":[{"doc":""}]}`, "no doc"},
		{"reparent same", "beat:world", "texture:s1", `{"kind":"reparent","from":"beat:a","to":"beat:a"}`, "distinct"},
		{"reparent bad address", "beat:world", "texture:s1", `{"kind":"reparent","from":"beat","to":"beat:a"}`, "desk:subject"},
		{"retire no why", "beat:world", "texture:s1", `{"kind":"retire"}`, "why"},
		{"trust no kind", "front:o", "ledger:front:o", `{"kind":"trust","truster":"front:o","trustee":"beat:w"}`, "claim_kind"},
		{"lesson sum", "texture:s1", "ledger:texture:s1", `{"kind":"lesson","text":"x","about_kind":"read","effect":{"better":0.5,"same":0.1}}`, "sum"},
		{"lesson bin", "texture:s1", "ledger:texture:s1", `{"kind":"lesson","text":"x","about_kind":"read","effect":{"great":1}}`, "bin"},
		{"lesson no text", "texture:s1", "ledger:texture:s1", `{"kind":"lesson","text":"","about_kind":"read","effect":{"better":1}}`, "needs text"},
		{"source lesson no source", "texture:s1", "ledger:texture:s1", `{"kind":"lesson","text":"x","about_kind":"source","effect":{"better":1}}`, "names its source"},
		{"non-source lesson with source", "texture:s1", "ledger:texture:s1", `{"kind":"lesson","text":"x","about_kind":"read","source_key":"rss","effect":{"better":1}}`, "names no source"},
		{"order duplicate", "front:o", "ledger:front:o", `{"kind":"order","entries":[{"doc_id":"d"},{"doc_id":"d"}]}`, "twice"},
		{"graphed no capture", "capture:o", "source:rss", `{"kind":"graphed","captures":[]}`, "at least one capture"},
		{"retract other author", "texture:s2", "ledger:texture:s1", `{"kind":"retract","lesson_id":"rec-9"}`, "ledger:texture:s2"},
		{"retract no id", "texture:s1", "ledger:texture:s1", `{"kind":"retract"}`, "lesson_id"},
		{"kind not first", "beat:w", "texture:s1", `{"reason":"match","kind":"delivery","items":[]}`, "at least one item"},
		{"retire unknown key", "beat:w", "texture:s1", `{"kind":"retire","reason":"done"}`, "unknown field"},
	}
	s := openTestStore(t)
	for i, c := range cases {
		rec := noticeWithBody("kind-bad-"+string(rune('a'+i)), c.from, c.to, c.body)
		if strings.HasPrefix(c.from, "host:") {
			rec.EmitterKind = types.CommitmentEmitterSystem
		}
		_, err := commitInbox(t, s, "kind-bad-cmd-"+string(rune('a'+i)), nil, rec)
		if err == nil || !strings.Contains(err.Error(), "refused") || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want a refusal naming %q, got %v", c.name, c.want, err)
		}
	}
}

// Dormancy: a notice with no kind, a kind not first, an unknown kind, a body
// that is not an object, or a malformed kind-less object is admitted and
// wakes exactly as a plain note does.
func TestInboxNoticeKindsLeaveTodaysNoticesAlone(t *testing.T) {
	s := openTestStore(t)
	plain := mustCommitInbox(t, s, "plain-cmd", nil, inboxNote("plain", "beat:world", "texture:s1"))
	bodies := []string{
		`just words`,
		`{"why":"quiet"}`,
		`{"kind":"unknown_kind","x":1}`,
		`{"kind":7}`,
		`["kind","delivery"]`,
		`{"kind":"delivery"`,
		`{"kind":"retract","lesson_id":"r"} {}`,
	}
	for i, b := range bodies {
		id := "alone-" + string(rune('a'+i))
		got, err := commitInbox(t, s, id+"-cmd", nil, noticeWithBody(id, "beat:world", "texture:s1", b))
		if err != nil {
			t.Errorf("%q refused: %v", b, err)
			continue
		}
		if (got.Records[0].WakeID == "") != (plain.Records[0].WakeID == "") {
			t.Errorf("%q woke differently from a plain note", b)
		}
	}
	// A valid typed notice mints the same wake a plain note does: ST1 adds no
	// wake rule (the wake rules are ST3).
	typed := mustCommitInbox(t, s, "typed-cmd", nil, noticeWithBody("typed", "beat:world", "texture:s1", `{"kind":"retire","why":"quiet"}`))
	if (typed.Records[0].WakeID == "") != (plain.Records[0].WakeID == "") {
		t.Errorf("a typed notice woke differently from a plain note")
	}
}
