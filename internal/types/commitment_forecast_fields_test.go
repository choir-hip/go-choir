package types

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

// ST2: today's records must encode byte-identically after the optional
// forecast fields are added. The digests below were taken from the encoder
// before the fields existed.
func TestForecastFieldsLeaveTodaysEncodingUnchanged(t *testing.T) {
	w := 0.5
	cases := []struct {
		name string
		v    any
		want string
	}{
		{"precommit minimal", CommitmentPrecommit{Question: "q", Distribution: map[string]float64{"yes": 0.6, "no": 0.4}, Resolver: "texture:d"}, ""},
		{"precommit full today", CommitmentPrecommit{Question: "q", Distribution: map[string]float64{"a": 1}, Resolver: "host:settle",
			Rule: &PrecommitRule{}, Weight: &w, ImpactClass: "I1", ForecastKind: "read"}, ""},
		{"resolve verdict", CommitmentResolve{Verdict: "met"}, ""},
		{"resolve evidence", CommitmentResolve{Verdict: "not_met", EvidenceRefs: []string{"raw:c1", "later:r2"}}, ""},
	}
	var all strings.Builder
	for _, c := range cases {
		raw, err := json.Marshal(c.v)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(raw)
		all.WriteByte('\n')
	}
	sum := sha256.Sum256([]byte(all.String()))
	const want = "5fd9e1f805fb2ca9133a260a3b556de72735bd78494ca3280d2bd7b1d3df7787"
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("today's precommit/resolve encoding moved:\n%s\ndigest %s, want %s", all.String(), got, want)
	}
	for _, k := range []string{"nodes", "horizon", "basis", "measure_kind", "source_id", "capture_id", "binds", "outcome", "target_forecast_kind"} {
		if strings.Contains(all.String(), `"`+k+`"`) {
			t.Fatalf("a new optional field %s was encoded for today's shapes", k)
		}
	}
}

// ST2: every new field survives the typed round trip, and Basis (the tense)
// takes the three tenses.
func TestForecastFieldsRoundTrip(t *testing.T) {
	in := CommitmentPrecommit{Question: "q", Distribution: map[string]float64{"adds": 0.5, "repeats": 0.3, "conflicts": 0.2}, Resolver: "consumer",
		ForecastKind: "collision", Nodes: []NodeRef{{Kind: "story", ID: "doc1"}, {Kind: "topic", ID: "cyber.ransomware"}},
		Horizon: "7d", Basis: "forecast", MeasureKind: "read", SourceID: "rss:a", CaptureID: "cap-1",
		Binds: []CollisionBinding{{ForecastID: "f1", Conflict: 0.4}}}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var back CommitmentPrecommit
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	again, _ := json.Marshal(back)
	if string(again) != string(raw) {
		t.Fatalf("round trip changed the body:\n%s\n%s", raw, again)
	}
	for _, k := range []string{`"nodes"`, `"horizon":"7d"`, `"basis":"forecast"`, `"measure_kind":"read"`, `"source_id":"rss:a"`, `"capture_id":"cap-1"`, `"binds"`} {
		if !strings.Contains(string(raw), k) {
			t.Fatalf("body lacks %s: %s", k, raw)
		}
	}
	res := CommitmentResolve{Verdict: "met", Outcome: "adds", TargetForecastKind: "collision"}
	raw, _ = json.Marshal(res)
	var rb CommitmentResolve
	if err := json.Unmarshal(raw, &rb); err != nil || rb.Outcome != "adds" || rb.TargetForecastKind != "collision" || rb.Verdict != "met" {
		t.Fatalf("resolve round trip: %+v %v (%s)", rb, err, raw)
	}
}
