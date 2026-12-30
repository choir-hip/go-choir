// The scenario block of choir.texture_doc.v2 (K19 T3; internal/texturedoc/v2_expr.go is the server's half). A scenario's `expr` is an AST of a closed grammar, never code: number literals,
// param references, + - * /, min, max, clamp, abs, pow (integer exponent 0 to 4), if(cmp, a, b) with < <= > >= ==; depth at most 8, at most 40 nodes, no name outside the block's own params.
// This file evaluates it for the phone and holds the client's own structural check (the server validates before a revision exists; the phone checks before it evaluates, so an unvetted tree
// never runs). It must give the server's doubles to the last bit: both do the same IEEE-754 arithmetic in the same order (pow by repeated multiplication, clamp as min(max(x, lo), hi), a
// result of negative zero is zero), held equal by mobile/fixtures/texture-v2/scenario-eval.json, whose `outputs` the Go test writes.
// Ways it can fail, written before the code: an evaluator that rounds (0.1 + 0.2), one that uses Math.pow or Math.min (negative zero, last-bit differences), one that runs a node the grammar does
// not have, one that divides by zero and shows Infinity, one that is asked for a value outside a param's range.

export type Ref = { source_entity_id: string; selector?: number };
export type ExprNode = { op: string; value?: number; name?: string; args?: ExprNode[]; exp?: number; cmp?: string; ref?: Ref; assumption?: boolean };
export type Param = { name: string; unit: string; min: number; max: number; default: number; ref?: Ref; assumption?: boolean };
export type Output = { name: string; unit: string; expr: ExprNode };
export type Scenario = { type?: string; id?: string; caption?: string; as_of?: string; params: Param[]; outputs: Output[]; derived_from?: Ref[] };
export type SweepRow = { label: string; outputs: number[] };

export const MAX_DEPTH = 8;
export const MAX_NODES = 40;
export const MAX_POW = 4;
export const MAX_MAGNITUDE = 1e12;
export const MAX_PARAMS = 6;
export const MAX_OUTPUTS = 4;

const OPS = ['num', 'param', 'add', 'sub', 'mul', 'div', 'min', 'max', 'clamp', 'abs', 'pow', 'if'];
const ARITY = new Map(Object.entries({ add: 2, sub: 2, mul: 2, div: 2, min: 2, max: 2, clamp: 3, abs: 1, pow: 1, if: 4 }));
const CMPS = ['<', '<=', '>', '>=', '=='];
const NAME = /^[a-z][a-z0-9_]{0,31}$/;
const SCENARIO_KEYS = ['type', 'id', 'caption', 'as_of', 'params', 'outputs', 'derived_from'];
const PARAM_KEYS = ['name', 'unit', 'min', 'max', 'default', 'ref', 'assumption'];
const OUTPUT_KEYS = ['name', 'unit', 'expr'];
const NODE_KEYS = ['op', 'value', 'name', 'args', 'exp', 'cmp', 'ref', 'assumption'];

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);
const finite = (v: unknown): v is number => typeof v === 'number' && Number.isFinite(v);
const REF_KEYS = ['source_entity_id', 'selector'];

function checkRefField(v: unknown, at: string): string | null {
  if (v === undefined || v === null) return null;
  if (!isObject(v)) return `${at}.ref must be an object`;
  const u = unknownField(v, REF_KEYS, `${at}.ref`);
  if (u) return u;
  if (typeof v.source_entity_id !== 'string' || v.source_entity_id === '') return `${at}.ref.source_entity_id is required`;
  if (v.selector !== undefined && v.selector !== null && !(typeof v.selector === 'number' && Number.isInteger(v.selector) && v.selector >= 0)) {
    return `${at}.ref.selector must be a non-negative integer`;
  }
  return null;
}

function checkNodeFieldTypes(n: Record<string, unknown>, at: string): string | null {
  if (n.value !== undefined && n.value !== null && !finite(n.value)) return `${at}.value must be a finite number`;
  if (n.name !== undefined && n.name !== null && typeof n.name !== 'string') return `${at}.name must be a string`;
  if (n.exp !== undefined && n.exp !== null && typeof n.exp !== 'number') return `${at}.exp must be a number`;
  if (n.cmp !== undefined && n.cmp !== null && typeof n.cmp !== 'string') return `${at}.cmp must be a string`;
  if (n.assumption !== undefined && n.assumption !== null && typeof n.assumption !== 'boolean') return `${at}.assumption must be a boolean`;
  return checkRefField(n.ref, at);
}

/** A field is present as Go reads it: not undefined, not null (a JSON null is an absent pointer, so `"ref": null` is no ref), and not the zero a Go `omitempty` drops (`false`, `""`). Zero is present. */
const present = (v: unknown): boolean => v !== undefined && v !== null && v !== false && v !== '';

function unknownField(o: Record<string, unknown>, allowed: string[], at: string): string | null {
  for (const k of Object.keys(o)) if (!allowed.includes(k)) return `${at}: unknown field "${k}" is not part of the grammar`;
  return null;
}

/** The structural check: null when the scenario is within the grammar and its bounds, else why not. It is the server's ValidateMath without the interval analysis (the server did that before the
 *  revision existed); division by zero and overflow are still refused at evaluation. */
export function checkScenario(s: unknown): string | null {
  if (!isObject(s)) return 'a scenario is an object';
  const bad = unknownField(s, SCENARIO_KEYS, 'scenario');
  if (bad) return bad;
  const { params, outputs } = s as { params?: unknown; outputs?: unknown };
  if (!Array.isArray(params) || params.length === 0 || params.length > MAX_PARAMS) return `a scenario has from 1 to ${MAX_PARAMS} params`;
  if (!Array.isArray(outputs) || outputs.length === 0 || outputs.length > MAX_OUTPUTS) return `a scenario has from 1 to ${MAX_OUTPUTS} outputs`;
  const names = new Set<string>();
  for (const [i, p] of params.entries()) {
    const at = `params[${i}]`;
    if (!isObject(p)) return `${at} is an object`;
    const u = unknownField(p, PARAM_KEYS, at);
    if (u) return u;
    if (typeof p.name !== 'string' || !NAME.test(p.name)) return `${at}.name is 1 to 32 lowercase letters, digits and _`;
    if (names.has(p.name)) return `${at}: param name "${p.name}" is used twice`;
    names.add(p.name);
    if (typeof p.unit !== 'string' || p.unit === '') return `${at}.unit is required`;
    if (!finite(p.min) || !finite(p.max) || !finite(p.default)) return `${at} needs min, max and default`;
    if (Math.abs(p.min) > MAX_MAGNITUDE || Math.abs(p.max) > MAX_MAGNITUDE) return `${at}: overflow past ${MAX_MAGNITUDE}`;
    if (!(p.min < p.max)) return `${at}.min must be below max`;
    if (p.default < p.min || p.default > p.max) return `${at}.default ${p.default} is outside ${p.min} to ${p.max}`;
    const pRefErr = checkRefField(p.ref, at);
    if (pRefErr) return pRefErr;
    if (p.assumption !== undefined && p.assumption !== null && typeof p.assumption !== 'boolean') return `${at}.assumption must be a boolean`;
    const sourced = sourcedOrAssumed(at, present(p.ref), p.assumption === true);
    if (sourced) return sourced;
  }
  const outNames = new Set<string>();
  for (const [i, o] of outputs.entries()) {
    const at = `outputs[${i}]`;
    if (!isObject(o)) return `${at} is an object`;
    const u = unknownField(o, OUTPUT_KEYS, at);
    if (u) return u;
    if (typeof o.name !== 'string' || !NAME.test(o.name)) return `${at}.name is 1 to 32 lowercase letters, digits and _`;
    if (outNames.has(o.name)) return `${at}: output name "${o.name}" is used twice`;
    outNames.add(o.name);
    if (typeof o.unit !== 'string' || o.unit === '') return `${at}.unit is required`;
    const counter = { nodes: 0 };
    const why = checkNode(o.expr, 1, `${at}.expr`, names, counter);
    if (why) return why;
  }
  return null;
}

function sourcedOrAssumed(at: string, hasRef: boolean, assumption: boolean): string | null {
  if (hasRef && assumption) return `${at} has both a ref and assumption: it is sourced or it is an assumption, not both`;
  if (!hasRef && !assumption) return `${at} has no ref and is not marked assumption: true`;
  return null;
}

function checkNode(n: unknown, depth: number, at: string, params: Set<string>, counter: { nodes: number }): string | null {
  if (depth > MAX_DEPTH) return `${at} is nested deeper than ${MAX_DEPTH} (depth)`;
  if (++counter.nodes > MAX_NODES) return `${at}: an expression has at most ${MAX_NODES} nodes (nodes)`;
  if (!isObject(n)) return `${at} is an object`;
  const u = unknownField(n, NODE_KEYS, at);
  if (u) return u;
  const op = n.op;
  if (typeof op !== 'string' || op === '') return `${at}: a node needs an op`;
  at = `${at}.${op}`;
  if (!OPS.includes(op)) return `${at}: op "${op}" is not part of the expression grammar`;
  const typeErr = checkNodeFieldTypes(n, at);
  if (typeErr) return typeErr;
  const carries = (field: string, value: unknown, ok: boolean): string | null => (present(value) && !ok ? `${at}: a ${op} node does not carry ${field}` : null);
  const extra = carries('value', n.value, op === 'num') ?? carries('ref', n.ref, op === 'num') ??
    carries('assumption', n.assumption, op === 'num') ?? carries('name', n.name, op === 'param') ??
    carries('exp', n.exp, op === 'pow') ?? carries('cmp', n.cmp, op === 'if') ??
    ((op === 'num' || op === 'param') && !emptyArgs(n.args) ? `${at}: a ${op} node does not carry args` : null);
  if (extra) return extra;
  if (op === 'num') {
    if (!finite(n.value)) return `${at} needs a value`;
    if (Math.abs(n.value) > MAX_MAGNITUDE) return `${at}: the constant ${n.value} is out of range (overflow past ${MAX_MAGNITUDE})`;
    return sourcedOrAssumed(at, present(n.ref), n.assumption === true);
  }
  if (op === 'param') return typeof n.name === 'string' && params.has(n.name) ? null : `${at}: "${String(n.name)}" is not a param of this scenario`;
  const args = n.args;
  if (!Array.isArray(args) || args.length !== ARITY.get(op)) return `${at} takes ${ARITY.get(op)} args, this has ${Array.isArray(args) ? args.length : 0}`;
  for (const [i, a] of args.entries()) {
    const why = checkNode(a, depth + 1, `${at}.args[${i}]`, params, counter);
    if (why) return why;
  }
  if (op === 'pow' && !(Number.isInteger(n.exp) && (n.exp as number) >= 0 && (n.exp as number) <= MAX_POW)) return `${at}: exp ${String(n.exp)} must be an integer from 0 to ${MAX_POW}`;
  if (op === 'if' && !(typeof n.cmp === 'string' && CMPS.includes(n.cmp))) return `${at} needs cmp, one of ${CMPS.join(' ')}`;
  return null;
}

// ---- evaluation ----

/** A leaf's args are absent (undefined, null) or an empty list, as Go reads them; anything else is refused. */
const emptyArgs = (a: unknown): boolean => a === undefined || a === null || (Array.isArray(a) && a.length === 0);

const minF = (a: number, b: number): number => (b < a ? b : a);
const maxF = (a: number, b: number): number => (b > a ? b : a);

/** x to the integer power n by repeated multiplication: the one definition both evaluators use (a library power differs in the last bit between implementations). */
export function powInt(x: number, n: number): number {
  let r = 1;
  for (let i = 0; i < n; i++) r *= x;
  return r;
}

/** Every node's result is checked and negative zero is zero, as on the server. */
function settle(v: number): number {
  if (!Number.isFinite(v) || Math.abs(v) > MAX_MAGNITUDE) throw new Error(`overflow: ${v} passes ${MAX_MAGNITUDE}`);
  return v === 0 ? 0 : v;
}

function apply(node: { op: string; value?: number; exp?: number | null; cmp?: string | null }, a: number[]): number {
  const want = ARITY.get(node.op);
  if (want === undefined) throw new Error(`op "${node.op}" is not part of the expression grammar`);
  if (a.length !== want) throw new Error(`op "${node.op}" takes ${want} args, this has ${a.length}`);
  switch (node.op) {
    case 'add': return a[0] + a[1];
    case 'sub': return a[0] - a[1];
    case 'mul': return a[0] * a[1];
    case 'div': if (a[1] === 0) throw new Error('division by zero'); return a[0] / a[1];
    case 'min': return minF(a[0], a[1]);
    case 'max': return maxF(a[0], a[1]);
    case 'clamp': return minF(maxF(a[0], a[1]), a[2]);
    case 'abs': return a[0] < 0 ? -a[0] : a[0];
    case 'pow': {
      if (!(typeof node.exp === 'number' && Number.isInteger(node.exp) && node.exp >= 0 && node.exp <= MAX_POW)) throw new Error(`pow needs an exp, an integer from 0 to ${MAX_POW}`);
      return powInt(a[0], node.exp);
    }
    case 'if': {
      if (typeof node.cmp !== 'string' || !CMPS.includes(node.cmp)) throw new Error(`if needs a cmp, one of ${CMPS.join(' ')}`);
      const c = node.cmp === '<' ? a[0] < a[1] : node.cmp === '<=' ? a[0] <= a[1] : node.cmp === '>' ? a[0] > a[1] : node.cmp === '>=' ? a[0] >= a[1] : a[0] === a[1];
      return c ? a[2] : a[3];
    }
  }
  throw new Error(`op "${node.op}" is not part of the expression grammar`);
}

/** Evaluates a tree. It never trusts it: a caller may hand it a scenario nobody checked, so the depth, the value of a num, the arity, the exp and the cmp are checked as it goes. */
export function evalExpr(n: ExprNode, env: Record<string, number>, depth = 1): number {
  if (depth > MAX_DEPTH) throw new Error(`an expression is nested deeper than ${MAX_DEPTH} (depth)`);
  if (n.op === 'num') {
    if (!emptyArgs(n.args)) throw new Error('a num node does not carry args');
    if (!finite(n.value)) throw new Error('a num node has no value');
    return settle(n.value);
  }
  if (n.op === 'param') {
    if (!emptyArgs(n.args)) throw new Error('a param node does not carry args');
    if (!Object.prototype.hasOwnProperty.call(env, n.name as string)) throw new Error(`"${n.name}" is not a param`);
    return settle(env[n.name as string]);
  }
  return settle(apply(n, (Array.isArray(n.args) ? n.args : []).map((x) => evalExpr(x, env, depth + 1))));
}

/** The values bound to the params, checked: every param given, within its range, nothing else. */
function bind(s: Scenario, values: Record<string, number>): Record<string, number> {
  const env: Record<string, number> = {};
  for (const p of s.params) {
    if (!Object.prototype.hasOwnProperty.call(values, p.name)) throw new Error(`param "${p.name}" has no value`);
    const v = values[p.name];
    if (!Number.isFinite(v) || v < p.min || v > p.max) throw new Error(`param "${p.name}" = ${v} is outside its range`);
    env[p.name] = v;
  }
  for (const k of Object.keys(values)) if (!Object.prototype.hasOwnProperty.call(env, k)) throw new Error(`"${k}" is not a param of this scenario`);
  return env;
}

/** The outputs, in declaration order, for one value of each param. Throws on a value outside a range, a missing or foreign param, a division by zero and an overflow. */
export function evaluate(s: Scenario, values: Record<string, number>): number[] {
  const env = bind(s, values);
  return s.outputs.map((o) => {
    try { return evalExpr(o.expr, env); } catch (e) { throw new Error(`output "${o.name}": ${(e as Error).message}`); }
  });
}

/** The outputs at the defaults, then, per param in order, at its min and at its max with the others at their defaults (what the text projection shows). */
export function sweep(s: Scenario): SweepRow[] {
  const defaults: Record<string, number> = {};
  for (const p of s.params) defaults[p.name] = p.default;
  const rows: SweepRow[] = [{ label: 'default', outputs: evaluate(s, defaults) }];
  for (const p of s.params) for (const end of [p.min, p.max]) rows.push({ label: `${p.name}=${formatNumber(end)}`, outputs: evaluate(s, { ...defaults, [p.name]: end }) });
  return rows;
}

// ---- text ----

/** Go's half rounds away from zero; Math.round rounds half toward +Infinity, which differs for a negative half: this is exact for doubles. */
function roundHalfAway(x: number): number {
  const t = Math.trunc(x);
  return Math.abs(x - t) >= 0.5 ? t + Math.sign(x) : t;
}

/** How a number reads in text: an integer as an integer, anything else rounded to four decimals with no trailing zeros, negative zero as 0 (internal/texturedoc FormatNumber). */
export function formatNumber(v: number): string {
  if (v === 0) return '0';
  if (v === Math.trunc(v)) return String(v);
  const r = roundHalfAway(v * 1e4) / 1e4;
  return r === 0 ? '0' : String(r);
}

/** The output lines of a scenario's text projection, as the server writes them (the param line carries source numbers only the whole document knows, so it is not here). */
export function outputLines(s: Scenario): string[] {
  const rows = sweep(s);
  return s.outputs.map((o, i) => `- ${o.name} (${o.unit}): ` + rows.map((r, j) => `${formatNumber(r.outputs[i])} at ${j === 0 ? 'the defaults' : r.label}`).join('; '));
}

// ---- the flat arena (what an Exact shape can hold) ----

export type FlatNode = { op: string; value?: number; name?: string; args: number[]; exp?: number; cmp?: string; ref?: Ref; assumption?: boolean };

/** The tree as nodes in postfix order, every node after its args, the root last: shapes are finite and nonrecursive (texture-blocks.contract TextureExprNode). */
export function flattenExpr(root: ExprNode): FlatNode[] {
  const out: FlatNode[] = [];
  const walk = (n: ExprNode): number => {
    const leaf = n.op === 'num' || n.op === 'param';
    if (leaf && !emptyArgs(n.args)) throw new Error(`a ${n.op} node does not carry args`);
    if (!leaf && !Array.isArray(n.args)) throw new Error(`a ${n.op} node needs args, a list`);
    const args = leaf ? [] : (n.args as ExprNode[]).map(walk);
    const node: FlatNode = { op: n.op, args };
    if (n.value !== undefined) node.value = n.value;
    if (n.name !== undefined) node.name = n.name;
    if (n.exp !== undefined) node.exp = n.exp;
    if (n.cmp !== undefined) node.cmp = n.cmp;
    if (n.ref !== undefined) node.ref = n.ref;
    if (n.assumption !== undefined) node.assumption = n.assumption;
    out.push(node);
    return out.length - 1;
  };
  walk(root);
  return out;
}

/** Evaluates a flat arena to the same double as the tree it came from. An arg is an integer index of an EARLIER node (never itself, never later, never fractional), and a leaf carries none. */
export function evalFlat(nodes: FlatNode[], env: Record<string, number> | Map<string, number>): number {
  if (!Array.isArray(nodes)) throw new Error('an arena is a list of nodes');
  if (nodes.length > MAX_NODES) throw new Error(`an expression has at most ${MAX_NODES} nodes (nodes)`);
  const params = env instanceof Map ? env : new Map(Object.entries(env));
  const v: number[] = [];
  const depth: number[] = [];
  for (const n of nodes) {
    if (!emptyArgs(n.args) && !Array.isArray(n.args)) throw new Error(`a ${n.op} node's args are a list`);
    const args = Array.isArray(n.args) ? n.args : [];
    if (n.op === 'num' || n.op === 'param') {
      if (args.length > 0) throw new Error(`a ${n.op} node does not carry args`);
      if (n.op === 'num') {
        if (!finite(n.value)) throw new Error('a num node has no value');
        v.push(settle(n.value));
      } else {
        if (!params.has(n.name as string)) throw new Error(`"${n.name}" is not a param`);
        v.push(settle(params.get(n.name as string)!));
      }
      depth.push(1);
      continue;
    }
    for (const i of args) if (!(Number.isInteger(i) && i >= 0 && i < v.length)) throw new Error('an arg must be the integer index of an earlier node');
    const d = 1 + Math.max(0, ...args.map((i) => depth[+i]));
    if (d > MAX_DEPTH) throw new Error(`an expression is nested deeper than ${MAX_DEPTH} (depth)`);
    depth.push(d);
    v.push(settle(apply(n, args.map((i) => v[+i]))));
  }
  if (v.length === 0) throw new Error('an empty expression');
  return v[v.length - 1];
}
