package texturedoc

// The scenario block's expression grammar is data, never code (design 2.4): number literals, param references, + - * /, min, max, clamp, abs,
// pow (integer exponent 0..4), if(cmp, a, b); depth at most 8, at most 40 nodes; no names outside the block's own params. These tests are the
// failure list's #3 and #4, and the Go half of the shared fixture mobile/fixtures/texture-v2/scenario-eval.json (the Exact half is
// mobile/AutoradioLab/texture-scenario.test.ts). The fixture's `outputs` are WRITTEN by this test (UPDATE_TEXTURE_V2=1) from the Go evaluator, never
// by hand and never by the TypeScript side; the inputs are authored.

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
)

const scenarioEvalFixture = "../../mobile/fixtures/texture-v2/scenario-eval.json"

func num(v float64) map[string]any {
	return map[string]any{"op": "num", "value": v, "assumption": true}
}
func par(n string) map[string]any { return map[string]any{"op": "param", "name": n} }
func op(o string, args ...any) map[string]any {
	return map[string]any{"op": o, "args": args}
}

// scenarioWith replaces the rich document's scenario outputs with one output holding expr.
func scenarioWith(t *testing.T, expr any) string {
	t.Helper()
	return mutated(t, richV2, func(m map[string]any) {
		s := block(t, m, "scenario")
		s["outputs"] = []any{map[string]any{"name": "out", "unit": "u", "expr": expr}}
	})
}

// tree is a balanced add-tree of exactly n nodes (n odd), every constant an assumption.
func tree(n int) any {
	if n <= 1 {
		return num(1)
	}
	left := (n - 1) / 2
	if left%2 == 0 {
		left--
	}
	return op("add", tree(left), tree(n-1-left))
}

// chain is abs(abs(...(1))) of exactly the given depth.
func chain(depth int) any {
	var e any = num(1)
	for i := 1; i < depth; i++ {
		e = op("abs", e)
	}
	return e
}

func TestScenarioExpressionBounds(t *testing.T) {
	accepts(t, scenarioWith(t, chain(8)))
	refuses(t, scenarioWith(t, chain(9)), "depth")
	accepts(t, scenarioWith(t, tree(39)))
	accepts(t, scenarioWith(t, tree(MaxExprNodes-1)))
	refuses(t, scenarioWith(t, tree(MaxExprNodes+1)), "nodes")
	refuses(t, scenarioWith(t, tree(61)), "nodes")
}

func TestScenarioExpressionIsClosed(t *testing.T) {
	cases := []struct {
		name string
		expr any
		want string
	}{
		{"an unknown op", op("sqrt", num(4)), "sqrt"},
		{"a call by name", map[string]any{"op": "call", "name": "alert", "args": []any{num(1)}}, "call"},
		{"a string literal", map[string]any{"op": "num", "value": "1", "assumption": true}, ""},
		{"an unknown param", par("nope"), "nope"},
		{"a param named like a global", par("constructor"), "constructor"},
		{"an unknown field on a node", map[string]any{"op": "param", "name": "rate", "code": "1+1"}, "code"},
		{"too few args", op("add", num(1)), "args"},
		{"too many args", op("add", num(1), num(1), num(1)), "args"},
		{"clamp with two args", op("clamp", par("rate"), num(1)), "args"},
		{"abs with two args", op("abs", num(1), num(2)), "args"},
		{"args on a num", map[string]any{"op": "num", "value": 1, "assumption": true, "args": []any{num(1)}}, "args"},
		{"a name on a num", map[string]any{"op": "num", "value": 1, "assumption": true, "name": "rate"}, "name"},
		{"pow without exp", op("pow", par("rate")), "exp"},
		{"pow with exp 5", map[string]any{"op": "pow", "exp": 5, "args": []any{par("rate")}}, "exp"},
		{"pow with a negative exp", map[string]any{"op": "pow", "exp": -1, "args": []any{par("rate")}}, "exp"},
		{"pow with a fractional exp", map[string]any{"op": "pow", "exp": 0.5, "args": []any{par("rate")}}, ""},
		{"exp on an add", map[string]any{"op": "add", "exp": 2, "args": []any{num(1), num(1)}}, "exp"},
		{"if with no cmp", map[string]any{"op": "if", "args": []any{par("rate"), num(1), num(1), num(2)}}, "cmp"},
		{"if with a bad cmp", map[string]any{"op": "if", "cmp": "!=", "args": []any{par("rate"), num(1), num(1), num(2)}}, "cmp"},
		{"if with three args", map[string]any{"op": "if", "cmp": "<", "args": []any{par("rate"), num(1), num(1)}}, "args"},
		{"cmp on an add", map[string]any{"op": "add", "cmp": "<", "args": []any{num(1), num(1)}}, "cmp"},
		{"a missing value", map[string]any{"op": "num", "assumption": true}, "value"},
		{"an empty op", map[string]any{"args": []any{}}, "op"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { refuses(t, scenarioWith(t, c.expr), c.want) })
	}
	// every legal op and comparator is accepted
	accepts(t, scenarioWith(t, op("add", op("sub", par("rate"), num(1)), op("mul", par("lanes"), num(2)))))
	accepts(t, scenarioWith(t, op("min", par("rate"), par("lanes"))))
	accepts(t, scenarioWith(t, op("clamp", par("rate"), num(2), num(8))))
	accepts(t, scenarioWith(t, map[string]any{"op": "pow", "exp": 4, "args": []any{par("lanes")}}))
	accepts(t, scenarioWith(t, map[string]any{"op": "pow", "exp": 0, "args": []any{par("lanes")}}))
	for _, cmp := range []string{"<", "<=", ">", ">=", "=="} {
		accepts(t, scenarioWith(t, map[string]any{"op": "if", "cmp": cmp, "args": []any{par("rate"), num(5), num(1), num(2)}}))
	}
}

func TestScenarioConstantsNeedARefOrAnAssumption(t *testing.T) {
	bare := map[string]any{"op": "num", "value": 3}
	refuses(t, scenarioWith(t, op("add", par("rate"), bare)), "assumption")
	both := map[string]any{"op": "num", "value": 3, "assumption": true, "ref": map[string]any{"source_entity_id": "src_a"}}
	refuses(t, scenarioWith(t, op("add", par("rate"), both)), "both")
	falseAssumption := map[string]any{"op": "num", "value": 3, "assumption": false}
	refuses(t, scenarioWith(t, op("add", par("rate"), falseAssumption)), "assumption")
	sourced := map[string]any{"op": "num", "value": 3, "ref": map[string]any{"source_entity_id": "src_a"}}
	accepts(t, scenarioWith(t, op("add", par("rate"), sourced)))
	// a sourced constant's ref must also be in the block's derived_from
	other := map[string]any{"op": "num", "value": 3, "ref": map[string]any{"source_entity_id": "src_b"}}
	refuses(t, scenarioWith(t, op("add", par("rate"), other)), "derived_from")
	// a param with neither
	refuses(t, mutated(t, richV2, func(m map[string]any) {
		p := block(t, m, "scenario")["params"].([]any)[0].(map[string]any)
		delete(p, "ref")
	}), "assumption")
	refuses(t, mutated(t, richV2, func(m map[string]any) {
		p := block(t, m, "scenario")["params"].([]any)[1].(map[string]any)
		p["ref"] = map[string]any{"source_entity_id": "src_a"}
	}), "both")
}

func TestScenarioDivisionIsGuarded(t *testing.T) {
	// rate ranges 1..10, lanes 1..8: neither includes zero
	accepts(t, scenarioWith(t, op("div", num(1), par("rate"))))
	// a param whose range includes zero
	zero := mutated(t, richV2, func(m map[string]any) {
		p := block(t, m, "scenario")["params"].([]any)[1].(map[string]any)
		p["min"] = -2.0
		p["max"] = 8.0
		p["default"] = 4.0
		block(t, m, "scenario")["outputs"] = []any{map[string]any{"name": "out", "unit": "u", "expr": op("div", num(1), par("lanes"))}}
	})
	refuses(t, zero, "zero")
	// guarded by max/min/clamp/abs-plus-constant it is accepted
	guarded := func(e any) string {
		return mutated(t, zero, func(m map[string]any) {
			block(t, m, "scenario")["outputs"].([]any)[0].(map[string]any)["expr"] = op("div", num(1), e)
		})
	}
	accepts(t, guarded(op("max", par("lanes"), num(0.5))))
	accepts(t, guarded(op("clamp", par("lanes"), num(1), num(8))))
	accepts(t, guarded(op("add", op("abs", par("lanes")), num(1))))
	// a literal zero divisor, and a divisor that only looks guarded
	refuses(t, guarded(num(0)), "zero")
	refuses(t, guarded(op("sub", par("lanes"), par("lanes"))), "zero")
}

func TestScenarioOverflowAndParams(t *testing.T) {
	big := num(1e12)
	refuses(t, scenarioWith(t, op("mul", big, num(10))), "overflow")
	refuses(t, scenarioWith(t, op("mul", par("rate"), op("mul", big, par("lanes")))), "overflow")
	refuses(t, scenarioWith(t, map[string]any{"op": "num", "value": 1e13, "assumption": true}), "overflow")
	refuses(t, scenarioWith(t, map[string]any{"op": "pow", "exp": 4, "args": []any{num(1e4)}}), "overflow")
	accepts(t, scenarioWith(t, map[string]any{"op": "pow", "exp": 4, "args": []any{num(1e2)}}))

	param := func(edit func(p map[string]any)) string {
		return mutated(t, richV2, func(m map[string]any) { edit(block(t, m, "scenario")["params"].([]any)[0].(map[string]any)) })
	}
	refuses(t, param(func(p map[string]any) { p["default"] = 11.0 }), "default")
	refuses(t, param(func(p map[string]any) { p["default"] = 0.0 }), "default")
	refuses(t, param(func(p map[string]any) { p["min"] = 10.0 }), "min")
	refuses(t, param(func(p map[string]any) { p["max"] = 1e13 }), "overflow")
	refuses(t, param(func(p map[string]any) { p["name"] = "Rate" }), "name")
	refuses(t, param(func(p map[string]any) { p["name"] = "rate; drop" }), "name")
	refuses(t, param(func(p map[string]any) { p["name"] = "lanes" }), "lanes")
	refuses(t, param(func(p map[string]any) { delete(p, "unit") }), "unit")
	refuses(t, mutated(t, richV2, func(m map[string]any) { block(t, m, "scenario")["params"] = []any{} }), "param")
	refuses(t, mutated(t, richV2, func(m map[string]any) { block(t, m, "scenario")["outputs"] = []any{} }), "output")
	refuses(t, mutated(t, richV2, func(m map[string]any) {
		o := block(t, m, "scenario")["outputs"].([]any)
		o[1].(map[string]any)["name"] = "load"
	}), "load")
}

// ---- the evaluator ----

func scenarioOf(t *testing.T, raw string) Scenario {
	t.Helper()
	doc := mustParseV2(t, raw)
	for _, b := range doc.Doc.Content {
		if b.Scenario != nil {
			return *b.Scenario
		}
	}
	t.Fatal("no scenario")
	return Scenario{}
}

func TestEvaluatorRefusesAtRuntime(t *testing.T) {
	s := scenarioOf(t, richV2)
	if _, err := s.Evaluate(map[string]float64{"rate": 5, "lanes": 4}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []map[string]float64{
		{"rate": 5},                         // a missing param
		{"rate": 5, "lanes": 4, "extra": 1}, // a name outside the block
		{"rate": 11, "lanes": 4},            // outside its range
		{"rate": math.NaN(), "lanes": 4},
		{"rate": math.Inf(1), "lanes": 4},
	} {
		if _, err := s.Evaluate(bad); err == nil {
			t.Errorf("evaluated %v", bad)
		}
	}
}

func TestEvaluatorValues(t *testing.T) {
	s := scenarioOf(t, richV2)
	got, err := s.Evaluate(map[string]float64{"rate": 5, "lanes": 4})
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != 0.2 || got[1] != 0.2 {
		t.Errorf("outputs at the defaults = %v", got)
	}
	// 0.1 + 0.2 is the double 0.30000000000000004 in every IEEE implementation: the evaluators must not round it
	a, b := 0.1, 0.2
	sum := scenarioOf(t, scenarioWith(t, op("add", num(a), num(b))))
	out, err := sum.Evaluate(map[string]float64{"rate": 5, "lanes": 4})
	if err != nil || out[0] != a+b || out[0] == 0.3 {
		t.Errorf("0.1 + 0.2 = %v, %v", out, err)
	}
	// negative zero is zero
	zero := scenarioOf(t, scenarioWith(t, op("mul", num(0), num(-1))))
	out, _ = zero.Evaluate(map[string]float64{"rate": 5, "lanes": 4})
	if math.Signbit(out[0]) {
		t.Error("an output of negative zero")
	}
}

func TestSweepIsDefaultThenEachParamsMinAndMax(t *testing.T) {
	s := scenarioOf(t, richV2)
	sw, err := s.Sweep()
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, row := range sw {
		labels = append(labels, row.Label)
	}
	if fmt.Sprint(labels) != "[default rate=1 rate=10 lanes=1 lanes=8]" {
		t.Errorf("sweep rows = %v", labels)
	}
}

// ---- the shared fixture ----

type evalCase struct {
	Values  map[string]float64 `json:"values"`
	Outputs []float64          `json:"outputs"`
}

type evalScenario struct {
	Name     string     `json:"name"`
	Scenario Scenario   `json:"scenario"`
	Cases    []evalCase `json:"cases"`
}

type refusedEval struct {
	Name     string             `json:"name"`
	Scenario Scenario           `json:"scenario"`
	Values   map[string]float64 `json:"values"`
	Error    string             `json:"error"`
}

type refusedScenario struct {
	Name     string          `json:"name"`
	Scenario json.RawMessage `json:"scenario"`
	Go       string          `json:"go"`
	TS       string          `json:"ts,omitempty"`
}

type formatCase struct {
	Value float64 `json:"value"`
	Text  string  `json:"text"`
}

type scenarioEvalFile struct {
	Comment  string            `json:"comment"`
	Evaluate []evalScenario    `json:"evaluate"`
	Format   []formatCase      `json:"format"`
	Refused  []refusedEval     `json:"refused_at_eval"`
	Invalid  []refusedScenario `json:"refused_at_validation"`
}

func TestScenarioEvalFixture(t *testing.T) {
	raw, err := os.ReadFile(scenarioEvalFixture)
	if err != nil {
		t.Fatal(err)
	}
	var f scenarioEvalFile
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		t.Fatal(err)
	}
	if len(f.Evaluate) < 8 || len(f.Refused) < 3 || len(f.Invalid) < 10 || len(f.Format) < 20 {
		t.Fatalf("the fixture has %d evaluate, %d refused-at-eval, %d refused-at-validation cases", len(f.Evaluate), len(f.Refused), len(f.Invalid))
	}
	update := os.Getenv("UPDATE_TEXTURE_V2") == "1"
	for i := range f.Evaluate {
		c := &f.Evaluate[i]
		if err := c.Scenario.ValidateMath(); err != nil {
			t.Errorf("%s: the Go validator refuses a fixture scenario: %v", c.Name, err)
			continue
		}
		for j := range c.Cases {
			got, err := c.Scenario.Evaluate(c.Cases[j].Values)
			if err != nil {
				t.Errorf("%s case %d: %v", c.Name, j, err)
				continue
			}
			if update {
				c.Cases[j].Outputs = got
				continue
			}
			if len(got) != len(c.Cases[j].Outputs) {
				t.Errorf("%s case %d: %d outputs, fixture has %d", c.Name, j, len(got), len(c.Cases[j].Outputs))
				continue
			}
			for k := range got {
				if got[k] != c.Cases[j].Outputs[k] {
					t.Errorf("%s case %d output %d: Go %v, fixture %v", c.Name, j, k, got[k], c.Cases[j].Outputs[k])
				}
			}
		}
	}
	for i := range f.Format {
		got := FormatNumber(f.Format[i].Value)
		if update {
			f.Format[i].Text = got
		} else if got != f.Format[i].Text {
			t.Errorf("FormatNumber(%v) = %q, fixture %q", f.Format[i].Value, got, f.Format[i].Text)
		}
	}
	for _, c := range f.Refused {
		if err := c.Scenario.ValidateMath(); err != nil {
			t.Errorf("%s: it should validate and refuse at evaluation: %v", c.Name, err)
			continue
		}
		if _, err := c.Scenario.Evaluate(c.Values); err == nil || !strings.Contains(err.Error(), c.Error) {
			t.Errorf("%s: evaluate = %v, want an error mentioning %q", c.Name, err, c.Error)
		}
	}
	for _, c := range f.Invalid {
		var s Scenario
		dec := json.NewDecoder(strings.NewReader(string(c.Scenario)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&s); err != nil {
			if !strings.Contains(err.Error(), c.Go) {
				t.Errorf("%s: decode refused with %q, want %q", c.Name, err, c.Go)
			}
			continue
		}
		if err := s.ValidateMath(); err == nil || !strings.Contains(err.Error(), c.Go) {
			t.Errorf("%s: validate = %v, want an error mentioning %q", c.Name, err, c.Go)
		}
	}
	if update {
		out, err := json.MarshalIndent(f, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(scenarioEvalFixture, append(out, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
