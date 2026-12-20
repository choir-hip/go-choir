// The phone's half of the shared scenario fixture (mobile/fixtures/texture-v2/scenario-eval.json; the server's half is internal/texturedoc/v2_expr_test.go). The Go test WRITES each case's
// `outputs` and each `format` text from the server's evaluator (UPDATE_TEXTURE_V2=1); this test never writes the fixture. The two evaluators must give the same doubles, to the last bit
// (Object.is: so 0.1 + 0.2 stays 0.30000000000000004 and a negative zero is a failure), and the same text for a number.
// Ways it can fail: an evaluator that rounds, that uses Math.pow or Math.min, that accepts a node the grammar does not have, that shows Infinity for a division by zero, that evaluates a value outside
// a param's range; a phone that formats a negative half differently from the server; a scenario line the phone computes that is not the line in the server's `content`.
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { checkScenario, evalExpr, evalFlat, evaluate, flattenExpr, formatNumber, outputLines, sweep, type ExprNode, type FlatNode, type Scenario } from './texture-scenario.ts';

const FIXTURE = new URL('../fixtures/texture-v2/scenario-eval.json', import.meta.url).pathname;
const PROJECTION = new URL('../fixtures/texture-v2/projection.json', import.meta.url).pathname;
type Fixture = {
  evaluate: { name: string; scenario: Scenario; cases: { values: Record<string, number>; outputs: number[] }[] }[];
  format: { value: number; text: string }[];
  refused_at_eval: { name: string; scenario: Scenario; values: Record<string, number>; error: string }[];
  refused_at_validation: { name: string; scenario: unknown; go: string; ts?: string }[];
};
const fx: Fixture = JSON.parse(readFileSync(FIXTURE, 'utf8'));

describe('the shared fixture is whole', () => {
  test('it has cases, and the Go test wrote their outputs', () => {
    expect(fx.evaluate.length).toBeGreaterThanOrEqual(8);
    expect(fx.refused_at_eval.length).toBeGreaterThanOrEqual(3);
    expect(fx.refused_at_validation.length).toBeGreaterThanOrEqual(10);
    expect(fx.format.length).toBeGreaterThanOrEqual(20);
    for (const c of fx.evaluate) for (const k of c.cases) expect(k.outputs.length).toBe(c.scenario.outputs.length);
    for (const f of fx.format) expect(f.text).not.toBe('');
  });
});

describe('the phone evaluates to the server\'s doubles', () => {
  for (const c of fx.evaluate) {
    test(c.name, () => {
      expect(checkScenario(c.scenario)).toBeNull();
      for (const k of c.cases) {
        const got = evaluate(c.scenario, k.values);
        expect(got.length).toBe(k.outputs.length);
        got.forEach((g, i) => expect(Object.is(g, k.outputs[i]), `${c.name} ${JSON.stringify(k.values)} output ${i}: phone ${g}, server ${k.outputs[i]}`).toBe(true));
        // the flat arena an Exact shape holds gives the same doubles as the tree
        c.scenario.outputs.forEach((o, i) => expect(Object.is(evalFlat(flattenExpr(o.expr), k.values), k.outputs[i])).toBe(true));
      }
    });
  }
});

describe('what both refuse at evaluation', () => {
  for (const c of fx.refused_at_eval) {
    test(c.name, () => {
      expect(checkScenario(c.scenario)).toBeNull();
      expect(() => evaluate(c.scenario, c.values)).toThrow(c.error);
    });
  }
  test('a division by zero is an error, never Infinity', () => {
    const s: Scenario = { params: [{ name: 'x', unit: 'u', min: -1, max: 1, default: 0, assumption: true }], outputs: [{ name: 'o', unit: 'u', expr: { op: 'div', args: [{ op: 'num', value: 1, assumption: true }, { op: 'param', name: 'x' }] } }] };
    expect(() => evaluate(s, { x: 0 })).toThrow('division by zero');
    expect(evaluate(s, { x: 0.5 })).toEqual([2]);
  });
  test('an overflow is an error', () => {
    const s: Scenario = { params: [{ name: 'x', unit: 'u', min: 0, max: 1e12, default: 1, assumption: true }], outputs: [{ name: 'o', unit: 'u', expr: { op: 'mul', args: [{ op: 'param', name: 'x' }, { op: 'param', name: 'x' }] } }] };
    expect(() => evaluate(s, { x: 1e12 })).toThrow('overflow');
    expect(evaluate(s, { x: 1e6 })).toEqual([1e12]);
  });
  test('a value is not a number of the grammar: NaN and Infinity are refused', () => {
    const s: Scenario = { params: [{ name: 'x', unit: 'u', min: 0, max: 1, default: 0, assumption: true }], outputs: [{ name: 'o', unit: 'u', expr: { op: 'param', name: 'x' } }] };
    expect(() => evaluate(s, { x: NaN })).toThrow('outside its range');
    expect(() => evaluate(s, { x: Infinity })).toThrow('outside its range');
  });
});

describe('what the phone\'s own check refuses before it evaluates', () => {
  for (const c of fx.refused_at_validation.filter((x) => x.ts)) {
    test(c.name, () => {
      const why = checkScenario(c.scenario);
      expect(why, `the phone accepted ${c.name}`).not.toBeNull();
      expect(why).toContain(c.ts as string);
    });
  }
  test('the closed grammar: a name the block does not have, a constructor, a prototype key', () => {
    const base = fx.evaluate[0].scenario;
    for (const name of ['constructor', '__proto__', 'toString', 'hasOwnProperty']) {
      const s = structuredClone(base);
      s.outputs[0].expr = { op: 'param', name };
      expect(checkScenario(s), name).not.toBeNull();
    }
    expect(() => evaluate(base, { a: 0.1, b: 0.2, constructor: 1 } as Record<string, number>)).toThrow('is not a param');
  });
});

describe('numbers read in text as the server writes them', () => {
  for (const f of fx.format) test(`${f.value} is ${f.text}`, () => expect(formatNumber(f.value)).toBe(f.text));
  test('a negative half rounds away from zero, as Go does (Math.round would give 0)', () => expect(formatNumber(-0.00005)).toBe('-0.0001'));
});

describe('the scenario lines of a server projection are the phone\'s', () => {
  const projection: { cases: { name: string; body_doc: { doc: { content: ({ type: string } & Record<string, unknown>)[] } }; content: string }[] } = JSON.parse(readFileSync(PROJECTION, 'utf8'));
  const withScenario = projection.cases.filter((c) => c.body_doc.doc.content.some((b) => b.type === 'scenario'));
  test('the projection fixture holds scenarios', () => expect(withScenario.length).toBeGreaterThanOrEqual(2));
  for (const c of withScenario) {
    test(c.name, () => {
      for (const b of c.body_doc.doc.content.filter((x) => x.type === 'scenario')) {
        const s = b as unknown as Scenario;
        expect(checkScenario(s)).toBeNull();
        const lines = outputLines(s);
        expect(lines.length).toBe(s.outputs.length);
        for (const line of lines) expect(c.content, `the server's content lacks the phone's line ${line}`).toContain(line);
        expect(c.content).toContain(`Scenario: ${s.caption} (as of ${s.as_of})`);
        expect(sweep(s)[0].label).toBe('default');
      }
    });
  }
});

// ---- the review of rev1: what an unvalidated tree or arena may not do ----

const num = (value: number): ExprNode => ({ op: 'num', value, assumption: true });
const px: ExprNode = { op: 'param', name: 'x' };
const one = (expr: ExprNode): Scenario => ({ params: [{ name: 'x', unit: 'u', min: 0, max: 10, default: 5, assumption: true }], outputs: [{ name: 'o', unit: 'u', expr }] });

describe('the evaluator and the arena refuse what the grammar does not have', () => {
  test('a fractional, negative, forward or self index in the arena', () => {
    const arena = (args: number[]): FlatNode[] => [{ op: 'num', value: 1, args: [] }, { op: 'num', value: 2, args: [] }, { op: 'add', args }];
    expect(evalFlat(arena([0, 1]), {})).toBe(3);
    for (const bad of [[0.5, 1], [0, 1.5], [-1, 1], [0, 2], [0, 3], [NaN, 1], [0, Infinity]]) expect(() => evalFlat(arena(bad), {}), JSON.stringify(bad)).toThrow();
  });
  test('a leaf that carries args, and an op with the wrong number of them', () => {
    expect(() => evalFlat([{ op: 'num', value: 1, args: [0] }], {})).toThrow();
    expect(() => evalFlat([{ op: 'param', name: 'x', args: [0] }], { x: 1 })).toThrow();
    expect(() => evalFlat([{ op: 'num', value: 1, args: [] }, { op: 'add', args: [0] }], {})).toThrow('args');
    expect(() => evalFlat([{ op: 'num', value: 1, args: [] }, { op: 'abs', args: [0, 0] }], {})).toThrow('args');
  });
  test('a comparator the grammar does not have is an error, not ==', () => {
    for (const cmp of ['!=', '', undefined, '=', '<>']) {
      const n: ExprNode = { op: 'if', cmp, args: [num(1), num(1), num(7), num(9)] };
      expect(() => evalExpr(n, {}), String(cmp)).toThrow('cmp');
      expect(() => evalFlat(flattenExpr(n), {}), String(cmp)).toThrow('cmp');
      expect(checkScenario(one(n)), String(cmp)).not.toBeNull();
    }
  });
  test('an exponent that is not an integer from 0 to 4', () => {
    for (const exp of [-1, 5, 2.5, NaN, undefined, null as unknown as number]) {
      const n: ExprNode = { op: 'pow', exp, args: [px] };
      expect(() => evalExpr(n, { x: 2 }), String(exp)).toThrow('exp');
      expect(() => evalFlat(flattenExpr(n), { x: 2 }), String(exp)).toThrow('exp');
      expect(checkScenario(one(n)), String(exp)).not.toBeNull();
    }
    expect(evalExpr({ op: 'pow', exp: 4, args: [px] }, { x: 2 })).toBe(16);
  });
  test('an unknown op, a missing value and a tree deeper than the grammar', () => {
    expect(() => evalExpr({ op: 'eval', args: [num(1)] }, {})).toThrow('grammar');
    expect(() => evalExpr({ op: 'num' }, {})).toThrow('value');
    let deep: ExprNode = num(1);
    for (let i = 0; i < 40; i++) deep = { op: 'abs', args: [deep] };
    expect(() => evalExpr(deep, {})).toThrow('depth');
  });
});

describe('a null is an absent field, as it is in Go', () => {
  test('"ref": null is not a source', () => {
    const n = { op: 'num', value: 3, ref: null } as unknown as ExprNode;
    expect(checkScenario(one({ op: 'add', args: [px, n] }))).toContain('assumption');
  });
  test('"ref": null with assumption: true is an assumption', () => {
    const n = { op: 'num', value: 3, ref: null, assumption: true } as unknown as ExprNode;
    expect(checkScenario(one({ op: 'add', args: [px, n] }))).toBeNull();
  });
  test('a param with "ref": null', () => {
    const s = one(px);
    (s.params[0] as unknown as Record<string, unknown>).ref = null;
    expect(checkScenario(s)).toBeNull(); // assumption: true carries it
    delete (s.params[0] as unknown as Record<string, unknown>).assumption;
    expect(checkScenario(s)).toContain('assumption');
  });
  test('null on a field the op does not carry is absent, not a refusal', () => {
    const n = { op: 'add', exp: null, cmp: null, name: null, value: null, args: [num(1), num(2)] } as unknown as ExprNode;
    expect(checkScenario(one(n))).toBeNull();
    expect(evalExpr(n, {})).toBe(3);
  });
});

// ---- rev3: leaves, arena bounds, absence as Go reads it ----

describe('a leaf carries no args, whatever they are', () => {
  test('a string, an object, a number and a non-empty array on a leaf are refused and never throw a TypeError', () => {
    for (const args of ['x', { 0: 1 }, 5, true, [num(1)], [0]] as unknown[]) {
      for (const leaf of [{ op: 'num', value: 1, assumption: true, args }, { op: 'param', name: 'x', args }] as unknown as ExprNode[]) {
        let why: string | null = null;
        expect(() => { why = checkScenario(one({ op: 'add', args: [leaf, num(1)] })); }, JSON.stringify(args)).not.toThrow();
        expect(why, JSON.stringify(args)).not.toBeNull();
        expect(() => flattenExpr(leaf), JSON.stringify(args)).toThrow(/args/);
        try { flattenExpr(leaf); } catch (e) { expect(e).not.toBeInstanceOf(TypeError); }
      }
    }
    // null and undefined args are absent
    expect(checkScenario(one({ op: 'add', args: [{ op: 'num', value: 1, assumption: true, args: null } as unknown as ExprNode, num(1)] }))).toBeNull();
  });
});

describe('evalFlat holds the arena to the grammar\'s bounds', () => {
  const chain = (n: number): FlatNode[] => {
    const nodes: FlatNode[] = [{ op: 'num', value: 1, args: [] }];
    for (let i = 1; i < n; i++) nodes.push({ op: 'abs', args: [i - 1] });
    return nodes;
  };
  test('depth 8 is allowed, depth 9 is not', () => {
    expect(evalFlat(chain(8), {})).toBe(1);
    expect(() => evalFlat(chain(9), {})).toThrow('depth');
  });
  test('40 nodes are allowed, 41 are not', () => {
    const wide = (n: number): FlatNode[] => {
      const nodes: FlatNode[] = [];
      for (let i = 0; i < n; i++) nodes.push({ op: 'num', value: 1, args: [] }); // leaves, then none of them used: only the last is the root
      return nodes;
    };
    expect(evalFlat(wide(40), {})).toBe(1);
    expect(() => evalFlat(wide(41), {})).toThrow('nodes');
  });
});

describe('absence is what Go reads as absent', () => {
  test('assumption: false, an empty name and an empty cmp on an op that does not carry them are absent', () => {
    const n = { op: 'add', assumption: false, name: '', cmp: '', args: [num(1), num(2)] } as unknown as ExprNode;
    expect(checkScenario(one(n))).toBeNull();
    expect(evalExpr(n, {})).toBe(3);
  });
  test('a constant with assumption: false and no ref is still unsourced', () => {
    const n = { op: 'num', value: 3, assumption: false } as unknown as ExprNode;
    expect(checkScenario(one({ op: 'add', args: [px, n] }))).toContain('assumption');
  });
  test('zero is present: exp 0 and value 0 are not absent', () => {
    expect(evalExpr({ op: 'pow', exp: 0, args: [px] }, { x: 3 })).toBe(1);
    expect(checkScenario(one({ op: 'pow', exp: 0, args: [px] }))).toBeNull();
    expect(checkScenario(one({ op: 'add', args: [px, num(0)] }))).toBeNull();
  });
  test('wrong-typed fields are refused before absence rules, and evalExpr rejects leaf args', () => {
    expect(checkScenario(one({ op: 'num', value: 7, ref: true } as unknown as ExprNode))).not.toBeNull();
    expect(checkScenario(one({ op: 'param', name: 'x', exp: false } as unknown as ExprNode))).not.toBeNull();
    expect(checkScenario(one({ op: 'num', value: 7, assumption: true, ref: false } as unknown as ExprNode))).not.toBeNull();
    expect(() => evalExpr({ op: 'num', value: 7, args: 'x' } as unknown as ExprNode, {})).toThrow(/args/);
    expect(() => evalExpr({ op: 'param', name: 'x', args: 'x' } as unknown as ExprNode, { x: 1 })).toThrow(/args/);
  });
});
