package texturedoc

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// The scenario block (design 2.4). Its `expr` is an AST of a closed grammar, evaluated here for the text projection and by mobile/AutoradioLab/texture-scenario.ts
// on the phone. The two are held equal by mobile/fixtures/texture-v2/scenario-eval.json. Nothing here is code: there is no name outside the block's own params,
// no string, no loop, no call.
//
// Both evaluators do exactly the same IEEE-754 double arithmetic, in the same order: add, sub, mul and div as written; min and max as comparisons; clamp as
// min(max(x, lo), hi); abs; pow as repeated multiplication (never a library power, whose last bit differs between implementations); if as a comparison. A
// result of negative zero is zero. A result that is not finite or whose magnitude exceeds MaxExprMagnitude is an overflow.

// ---- validation ----

// scenario validates a scenario block inside a document.
func (d *docV2) scenario(s *Scenario, path string) error {
	if err := d.claimID(path, s.ID); err != nil {
		return err
	}
	if err := checkPlain(path+".caption", s.Caption, MaxCaptionRunes, false); err != nil {
		return err
	}
	if err := requireDate(path+".as_of", s.AsOf); err != nil {
		return err
	}
	if err := s.ValidateMath(); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	refs := d.newBlockRefs()
	for i, ref := range s.refs() {
		if err := refs.use(ref, fmt.Sprintf("%s.refs[%d]", path, i)); err != nil {
			return err
		}
	}
	for i, p := range s.Params {
		if err := checkPlain(fmt.Sprintf("%s.params[%d].unit", path, i), p.Unit, MaxUnitRunes, false); err != nil {
			return err
		}
	}
	for i, o := range s.Outputs {
		if err := checkPlain(fmt.Sprintf("%s.outputs[%d].unit", path, i), o.Unit, MaxUnitRunes, false); err != nil {
			return err
		}
	}
	return refs.derived(s.DerivedFrom, true, path)
}

// refs lists every source ref the scenario uses: its params' and its constants'.
func (s *Scenario) refs() []Ref {
	var out []Ref
	for _, p := range s.Params {
		if p.Ref != nil {
			out = append(out, *p.Ref)
		}
	}
	var walk func(n *ExprNode)
	walk = func(n *ExprNode) {
		if n.Ref != nil {
			out = append(out, *n.Ref)
		}
		for i := range n.Args {
			walk(&n.Args[i])
		}
	}
	for i := range s.Outputs {
		walk(&s.Outputs[i].Expr)
	}
	return out
}

// interval is the closed range an expression can take as the params move through theirs.
type interval struct{ lo, hi float64 }

func (a interval) contains(v float64) bool { return a.lo <= v && v <= a.hi }

// ValidateMath checks everything about a scenario except its source refs and its dates: param names, units, ranges and sources; each output's name and
// expression against the grammar, the depth and node bounds, the names it may use, the constants' sources, and, by interval analysis over the params'
// ranges, that nothing divides by a range that includes zero and nothing can overflow.
func (s *Scenario) ValidateMath() error {
	if len(s.Params) == 0 || len(s.Params) > MaxScenarioParams {
		return fmt.Errorf("a scenario has from 1 to %d params, this one has %d", MaxScenarioParams, len(s.Params))
	}
	if len(s.Outputs) == 0 || len(s.Outputs) > MaxScenarioOutputs {
		return fmt.Errorf("a scenario has from 1 to %d outputs, this one has %d", MaxScenarioOutputs, len(s.Outputs))
	}
	ranges := map[string]interval{}
	for i, p := range s.Params {
		at := fmt.Sprintf("params[%d]", i)
		if !namePattern.MatchString(p.Name) {
			return fmt.Errorf("%s.name %q must be 1 to %d lowercase letters, digits and '_', starting with a letter", at, p.Name, MaxNameRunes)
		}
		if _, dup := ranges[p.Name]; dup {
			return fmt.Errorf("%s: param name %q is used twice", at, p.Name)
		}
		if p.Unit == "" {
			return fmt.Errorf("%s.unit is required (a number says what it counts)", at)
		}
		if p.Min == nil || p.Max == nil || p.Default == nil {
			return fmt.Errorf("%s needs min, max and default", at)
		}
		for name, v := range map[string]float64{"min": *p.Min, "max": *p.Max, "default": *p.Default} {
			if !finite(v) || math.Abs(v) > MaxExprMagnitude {
				return fmt.Errorf("%s.%s %v is out of range (overflow past %g)", at, name, v, MaxExprMagnitude)
			}
		}
		if !(*p.Min < *p.Max) {
			return fmt.Errorf("%s.min %v must be below max %v", at, *p.Min, *p.Max)
		}
		if *p.Default < *p.Min || *p.Default > *p.Max {
			return fmt.Errorf("%s.default %v is outside %v to %v", at, *p.Default, *p.Min, *p.Max)
		}
		if err := sourcedOrAssumed(at, p.Ref != nil, p.Assumption); err != nil {
			return err
		}
		ranges[p.Name] = interval{*p.Min, *p.Max}
	}
	outs := map[string]bool{}
	for i, o := range s.Outputs {
		at := fmt.Sprintf("outputs[%d]", i)
		if !namePattern.MatchString(o.Name) {
			return fmt.Errorf("%s.name %q must be 1 to %d lowercase letters, digits and '_', starting with a letter", at, o.Name, MaxNameRunes)
		}
		if outs[o.Name] {
			return fmt.Errorf("%s: output name %q is used twice", at, o.Name)
		}
		outs[o.Name] = true
		if o.Unit == "" {
			return fmt.Errorf("%s.unit is required", at)
		}
		c := &exprCheck{ranges: ranges}
		if _, err := c.node(&o.Expr, 1, at+".expr"); err != nil {
			return err
		}
	}
	return nil
}

func sourcedOrAssumed(at string, hasRef, assumption bool) error {
	switch {
	case hasRef && assumption:
		return fmt.Errorf("%s has both a ref and assumption: it is sourced or it is an assumption, not both", at)
	case !hasRef && !assumption:
		return fmt.Errorf("%s has no ref and is not marked assumption: true: a number is sourced or declared an assumption", at)
	}
	return nil
}

type exprCheck struct {
	ranges map[string]interval
	nodes  int
}

// arity is the number of args each op takes.
var arity = map[string]int{OpAdd: 2, OpSub: 2, OpMul: 2, OpDiv: 2, OpMin: 2, OpMax: 2, OpClamp: 3, OpAbs: 1, OpPow: 1, OpIf: 4}

// node validates n at the given depth and returns the interval of its value.
func (c *exprCheck) node(n *ExprNode, depth int, at string) (interval, error) {
	if depth > MaxExprDepth {
		return interval{}, fmt.Errorf("%s is nested deeper than %d (depth)", at, MaxExprDepth)
	}
	if c.nodes++; c.nodes > MaxExprNodes {
		return interval{}, fmt.Errorf("%s: an expression has at most %d nodes (nodes)", at, MaxExprNodes)
	}
	at = at + "." + n.Op
	if n.Op == "" {
		return interval{}, fmt.Errorf("%s: a node needs an op", at)
	}
	if !containsString(V2ExprOps, n.Op) {
		return interval{}, fmt.Errorf("%s: op %q is not part of the expression grammar (%s)", at, n.Op, strings.Join(V2ExprOps, ", "))
	}
	has := func(field string, present bool, ok bool) error {
		if present && !ok {
			return fmt.Errorf("%s: a %s node does not carry %s", at, n.Op, field)
		}
		return nil
	}
	isNum, isParam, isPow, isIf := n.Op == OpNum, n.Op == OpParam, n.Op == OpPow, n.Op == OpIf
	for _, check := range []error{
		has("value", n.Value != nil, isNum),
		has("ref", n.Ref != nil, isNum),
		has("assumption", n.Assumption, isNum),
		has("name", n.Name != "", isParam),
		has("exp", n.Exp != nil, isPow),
		has("cmp", n.Cmp != "", isIf),
		has("args", len(n.Args) != 0, !isNum && !isParam),
	} {
		if check != nil {
			return interval{}, check
		}
	}
	var out interval
	switch n.Op {
	case OpNum:
		if n.Value == nil {
			return interval{}, fmt.Errorf("%s needs a value", at)
		}
		if !finite(*n.Value) || math.Abs(*n.Value) > MaxExprMagnitude {
			return interval{}, fmt.Errorf("%s: the constant %v is out of range (overflow past %g)", at, *n.Value, MaxExprMagnitude)
		}
		if err := sourcedOrAssumed(at, n.Ref != nil, n.Assumption); err != nil {
			return interval{}, err
		}
		return interval{*n.Value, *n.Value}, nil
	case OpParam:
		r, ok := c.ranges[n.Name]
		if !ok {
			return interval{}, fmt.Errorf("%s: %q is not a param of this scenario", at, n.Name)
		}
		return r, nil
	}
	if len(n.Args) != arity[n.Op] {
		return interval{}, fmt.Errorf("%s takes %d args, this has %d", at, arity[n.Op], len(n.Args))
	}
	args := make([]interval, len(n.Args))
	for i := range n.Args {
		iv, err := c.node(&n.Args[i], depth+1, fmt.Sprintf("%s.args[%d]", at, i))
		if err != nil {
			return interval{}, err
		}
		args[i] = iv
	}
	switch n.Op {
	case OpAdd:
		out = interval{args[0].lo + args[1].lo, args[0].hi + args[1].hi}
	case OpSub:
		out = interval{args[0].lo - args[1].hi, args[0].hi - args[1].lo}
	case OpMul:
		out = hull(products(args[0], args[1]))
	case OpDiv:
		if args[1].contains(0) {
			return interval{}, fmt.Errorf("%s divides by a value whose range %g to %g includes zero: guard it with max, min or clamp", at, args[1].lo, args[1].hi)
		}
		out = hull([]float64{args[0].lo / args[1].lo, args[0].lo / args[1].hi, args[0].hi / args[1].lo, args[0].hi / args[1].hi})
	case OpMin:
		out = interval{math.Min(args[0].lo, args[1].lo), math.Min(args[0].hi, args[1].hi)}
	case OpMax:
		out = interval{math.Max(args[0].lo, args[1].lo), math.Max(args[0].hi, args[1].hi)}
	case OpClamp:
		m := interval{math.Max(args[0].lo, args[1].lo), math.Max(args[0].hi, args[1].hi)}
		out = interval{math.Min(m.lo, args[2].lo), math.Min(m.hi, args[2].hi)}
	case OpAbs:
		switch a := args[0]; {
		case a.lo >= 0:
			out = a
		case a.hi <= 0:
			out = interval{-a.hi, -a.lo}
		default:
			out = interval{0, math.Max(-a.lo, a.hi)}
		}
	case OpPow:
		if n.Exp == nil {
			return interval{}, fmt.Errorf("%s needs exp, an integer from 0 to %d", at, MaxExprPow)
		}
		if *n.Exp < 0 || *n.Exp > MaxExprPow {
			return interval{}, fmt.Errorf("%s: exp %d must be an integer from 0 to %d", at, *n.Exp, MaxExprPow)
		}
		out = powInterval(args[0], *n.Exp)
	case OpIf:
		if !containsString(V2Comparators, n.Cmp) {
			return interval{}, fmt.Errorf("%s needs cmp, one of %s", at, strings.Join(V2Comparators, " "))
		}
		out = interval{math.Min(args[2].lo, args[3].lo), math.Max(args[2].hi, args[3].hi)}
	}
	if !finite(out.lo) || !finite(out.hi) || math.Abs(out.lo) > MaxExprMagnitude || math.Abs(out.hi) > MaxExprMagnitude {
		return interval{}, fmt.Errorf("%s can overflow: its range %g to %g passes %g", at, out.lo, out.hi, MaxExprMagnitude)
	}
	return out, nil
}

func products(a, b interval) []float64 {
	return []float64{a.lo * b.lo, a.lo * b.hi, a.hi * b.lo, a.hi * b.hi}
}

func hull(vs []float64) interval {
	out := interval{vs[0], vs[0]}
	for _, v := range vs[1:] {
		out.lo, out.hi = math.Min(out.lo, v), math.Max(out.hi, v)
	}
	return out
}

func powInterval(a interval, n int) interval {
	p := func(x float64) float64 { return powInt(x, n) }
	switch {
	case n == 0:
		return interval{1, 1}
	case n%2 == 1:
		return interval{p(a.lo), p(a.hi)}
	case a.contains(0):
		return interval{0, math.Max(p(a.lo), p(a.hi))}
	}
	return hull([]float64{p(a.lo), p(a.hi)})
}

// powInt is x to the integer power n by repeated multiplication, the one definition both evaluators use.
func powInt(x float64, n int) float64 {
	r := 1.0
	for i := 0; i < n; i++ {
		r *= x
	}
	return r
}

// ---- evaluation ----

// Evaluate computes the outputs, in declaration order, for one value of each param. Every param must be given, within its range; a name outside the
// scenario is refused.
func (s *Scenario) Evaluate(values map[string]float64) ([]float64, error) {
	env := make(map[string]float64, len(s.Params))
	for _, p := range s.Params {
		v, ok := values[p.Name]
		if !ok {
			return nil, fmt.Errorf("param %q has no value", p.Name)
		}
		if !finite(v) || p.Min == nil || p.Max == nil || v < *p.Min || v > *p.Max {
			return nil, fmt.Errorf("param %q = %v is outside its range", p.Name, v)
		}
		env[p.Name] = v
	}
	for name := range values {
		if _, ok := env[name]; !ok {
			return nil, fmt.Errorf("%q is not a param of this scenario", name)
		}
	}
	out := make([]float64, len(s.Outputs))
	for i := range s.Outputs {
		v, err := evalExpr(&s.Outputs[i].Expr, env, 1)
		if err != nil {
			return nil, fmt.Errorf("output %q: %w", s.Outputs[i].Name, err)
		}
		out[i] = v
	}
	return out, nil
}

// evalExpr evaluates a node. It never trusts the tree: a caller may hand it a scenario that was never validated, so every field it reads is checked first
// (a missing value or exp, a wrong arity, an exp outside 0 to 4, a comparator or op the grammar does not have, a tree deeper than the grammar) and a failure is
// an error, never a panic.
func evalExpr(n *ExprNode, env map[string]float64, depth int) (float64, error) {
	if depth > MaxExprDepth {
		return 0, fmt.Errorf("an expression is nested deeper than %d", MaxExprDepth)
	}
	var v float64
	switch n.Op {
	case OpNum:
		if n.Value == nil {
			return 0, fmt.Errorf("a num node has no value")
		}
		v = *n.Value
	case OpParam:
		x, ok := env[n.Name]
		if !ok {
			return 0, fmt.Errorf("%q is not a param", n.Name)
		}
		v = x
	default:
		want, known := arity[n.Op]
		if !known {
			return 0, fmt.Errorf("op %q is not part of the grammar", n.Op)
		}
		if len(n.Args) != want {
			return 0, fmt.Errorf("op %q takes %d args, this has %d", n.Op, want, len(n.Args))
		}
		if n.Op == OpPow && (n.Exp == nil || *n.Exp < 0 || *n.Exp > MaxExprPow) {
			return 0, fmt.Errorf("pow needs an exp from 0 to %d", MaxExprPow)
		}
		if n.Op == OpIf && !containsString(V2Comparators, n.Cmp) {
			return 0, fmt.Errorf("if needs a cmp, one of %s", strings.Join(V2Comparators, " "))
		}
		a := make([]float64, len(n.Args))
		for i := range n.Args {
			x, err := evalExpr(&n.Args[i], env, depth+1)
			if err != nil {
				return 0, err
			}
			a[i] = x
		}
		switch n.Op {
		case OpAdd:
			v = a[0] + a[1]
		case OpSub:
			v = a[0] - a[1]
		case OpMul:
			v = a[0] * a[1]
		case OpDiv:
			if a[1] == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			v = a[0] / a[1]
		case OpMin:
			v = minF(a[0], a[1])
		case OpMax:
			v = maxF(a[0], a[1])
		case OpClamp:
			v = minF(maxF(a[0], a[1]), a[2])
		case OpAbs:
			v = a[0]
			if v < 0 {
				v = -v
			}
		case OpPow:
			v = powInt(a[0], *n.Exp)
		case OpIf:
			var cond bool
			switch n.Cmp {
			case "<":
				cond = a[0] < a[1]
			case "<=":
				cond = a[0] <= a[1]
			case ">":
				cond = a[0] > a[1]
			case ">=":
				cond = a[0] >= a[1]
			case "==":
				cond = a[0] == a[1]
			}
			if cond {
				v = a[2]
			} else {
				v = a[3]
			}
		}
	}
	if !finite(v) || math.Abs(v) > MaxExprMagnitude {
		return 0, fmt.Errorf("overflow: %g passes %g", v, MaxExprMagnitude)
	}
	if v == 0 {
		v = 0 // negative zero is zero
	}
	return v, nil
}

// minF and maxF are comparisons, so -0 and +0 agree with the TypeScript evaluator once zero is normalized.
func minF(a, b float64) float64 {
	if b < a {
		return b
	}
	return a
}

func maxF(a, b float64) float64 {
	if b > a {
		return b
	}
	return a
}

// SweepRow is the outputs at one setting of the params.
type SweepRow struct {
	Label   string
	Outputs []float64
}

// Sweep evaluates the scenario at its defaults and then, for each param in order, at its min and at its max with the others at their defaults: the table
// the text projection shows (design 2.4).
func (s *Scenario) Sweep() ([]SweepRow, error) {
	defaults := make(map[string]float64, len(s.Params))
	for _, p := range s.Params {
		if p.Min == nil || p.Max == nil || p.Default == nil {
			return nil, fmt.Errorf("param %q needs min, max and default", p.Name)
		}
		defaults[p.Name] = *p.Default
	}
	var rows []SweepRow
	add := func(label string, values map[string]float64) error {
		out, err := s.Evaluate(values)
		if err != nil {
			return err
		}
		rows = append(rows, SweepRow{Label: label, Outputs: out})
		return nil
	}
	if err := add("default", defaults); err != nil {
		return nil, err
	}
	for _, p := range s.Params {
		for _, end := range []float64{*p.Min, *p.Max} {
			values := make(map[string]float64, len(defaults))
			for k, v := range defaults {
				values[k] = v
			}
			values[p.Name] = end
			if err := add(p.Name+"="+FormatNumber(end), values); err != nil {
				return nil, err
			}
		}
	}
	return rows, nil
}

// FormatNumber is how a number reads in text: an integer as an integer, anything else rounded to four decimals with no trailing zeros, negative zero as 0.
// The TypeScript twin (texture-scenario.ts formatNumber) is held to it by the fixture.
func FormatNumber(v float64) string {
	if v == 0 {
		return "0"
	}
	if v == math.Trunc(v) {
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	r := math.Round(v*1e4) / 1e4
	if r == 0 {
		return "0"
	}
	return strconv.FormatFloat(r, 'f', -1, 64)
}
