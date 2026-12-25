// The phone reads a choir.texture_doc.v2 revision (K19 T4; the server's half is internal/texturedoc/v2*.go, the shapes are texture-blocks.contract, the evaluator is texture-scenario.ts). Reading only: nothing here writes v2.
// A typed block is data the phone draws under the theme: this file turns the wire's JSON into the contract's shapes, applies the public view, writes each block's text (what Listen and the voice read, and what a
// block this phone cannot draw falls back to) and answers a scenario for the values a listener chose. It holds no look: no colour, size, class or URL ever comes from a field here.
// Ways it can fail (texture-v2.test.ts names each): a block kind the phone does not know, or a known kind whose fields are malformed, that is dropped instead of shown as text; a claims row that is not `supported` reaching
// a public reader (D1: the server stores the verdict, a public view hides the row, the ledger when no row is left, the derived refs only those a visible row holds, and the `changed` block's ids to what the public document shows);
// a scenario value outside its param's range, an expression that was not checked before it ran, a stepper that lands off the grid (0.1 + 0.2) or an output that disagrees with the server's `scenario-eval.json`; a text
// that is not the server's projection of the same block; a model string that becomes markup, a colour or a link (every field is data, and only text nodes are drawn).
import { checkScenario, evalFlat, flattenExpr, formatNumber, type FlatNode, type Scenario } from './texture-scenario.ts';

export type Obj = Record<string, unknown>;
export type Audience = 'public' | 'owner';
export const V2_SCHEMA = 'choir.texture_doc.v2';
export const BLOCK_KINDS = ['para', 'claims', 'matrix', 'timeline', 'scenario', 'clip', 'figure', 'changed', 'frame', 'transclusion'] as const;
export type BlockKind = (typeof BLOCK_KINDS)[number];

export type Ref = { source_entity_id: string; selector?: number };
export type Span = { kind: string; text?: string; ref?: Ref; value?: number; unit?: string; as_of?: string; entity_id?: string };
export type ClaimRow = { id: string; claim: string; refs: Ref[]; verdict: string; as_of: string };
export type Cell = { value: string; unit?: string; ref?: Ref; as_of?: string };
export type Event = { id: string; at: string; text: string; refs: Ref[]; status: string; resolves_by?: string };
export type FlatParam = { name: string; unit: string; min: number; max: number; default: number; ref?: Ref; assumption?: boolean };
export type FlatOutput = { name: string; unit: string; expr: FlatNode[] };
export type TypedBlock = {
  type: string; id: string;
  para?: { type: string; id: string; spans: Span[]; derived_from: Ref[] };
  claims?: { type: string; id: string; rows: ClaimRow[]; derived_from: Ref[] };
  matrix?: { type: string; id: string; caption?: string; columns: { label: string; numeric: boolean }[]; rows: { cells: Cell[] }[]; derived_from: Ref[] };
  timeline?: { type: string; id: string; events: Event[]; derived_from: Ref[] };
  scenario?: { type: string; id: string; caption: string; as_of: string; params: FlatParam[]; outputs: FlatOutput[]; derived_from: Ref[] };
  clip?: { type: string; id: string; source: Ref; start_ms: number; end_ms: number; fingerprint: string; caption: string; derived_from: Ref[] };
  figure?: { type: string; id: string; image: string; caption: string; alt: string; ref: Ref; derived_from: Ref[] };
  changed?: { type: string; id: string; since: string; added: string[]; retired: string[]; reworded: string[] };
  frame?: { type: string; id: string; text: string; from: string; to: string; derived_from: Ref[] };
  transclusion?: { type: string; id: string; ref: Ref; quote: string; caption?: string; derived_from: Ref[] };
};

export type Para = NonNullable<TypedBlock['para']>;

const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);
const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const arr = (v: unknown): Obj[] => (Array.isArray(v) ? v.filter(isObj) : []);
const strs = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : []);
const num = (v: unknown): number | undefined => (typeof v === 'number' && Number.isFinite(v) ? v : undefined);
const trim = (s: string): string => s.replace(/^[\s ]+|[\s ]+$/g, '');

/** A wire ref, or undefined when it names no source. */
export function refOf(v: unknown): Ref | undefined {
  if (!isObj(v) || str(v.source_entity_id) === '') return undefined;
  const sel = num(v.selector);
  return sel !== undefined && Number.isInteger(sel) && sel >= 0 ? { source_entity_id: str(v.source_entity_id), selector: sel } : { source_entity_id: str(v.source_entity_id) };
}
const refs = (v: unknown): Ref[] => (Array.isArray(v) ? v.map(refOf).filter((r): r is Ref => r !== undefined) : []);
const refKey = (r: Ref): string => `${r.source_entity_id}#${r.selector ?? ''}`;

/** The refs of a block, in order of appearance, one per source (the order the server numbers them in). */
export function refsOfBlock(b: TypedBlock): Ref[] {
  const out: Ref[] = [];
  const add = (list: (Ref | undefined)[]): void => { for (const r of list) if (r !== undefined) out.push(r); };
  if (b.para) add(b.para.spans.map((s) => s.ref));
  if (b.claims) for (const r of b.claims.rows) add(r.refs);
  if (b.matrix) for (const r of b.matrix.rows) add(r.cells.map((c) => c.ref));
  if (b.timeline) for (const e of b.timeline.events) add(e.refs);
  if (b.scenario) add(b.scenario.params.map((p) => p.ref));
  if (b.clip) add([b.clip.source]);
  if (b.figure) add([b.figure.ref]);
  if (b.transclusion) add([b.transclusion.ref]);
  return out;
}

// ---------------------------------------------------------------------------------------------------------------- the public view (D1)

/** What a public reader may see of the document's top-level blocks, as internal/texturedoc/v2_project.go PublicViewV2: a claims row that is not `supported` is removed and a ledger left with no row goes; a ledger's
 *  derived_from keeps only refs its visible rows hold (a selector only when a visible row holds that very one; a source cited only at another selector is named by that row's ref); and a `changed` block keeps only the
 *  `added` and `reworded` ids the public document shows, and no `retired` id (it names a thing no longer in the document, which cannot be shown to have been public). The owner sees every block as written. */
export function publicView(content: Obj[]): Obj[] {
  const out: Obj[] = [];
  for (const b of content) {
    if (str(b.type) !== 'claims') { out.push(b); continue; }
    const rows = arr(b.rows).filter((r) => str(r.verdict) === 'supported');
    if (rows.length === 0) continue;
    const visible = rows.flatMap((r) => refs(r.refs));
    const derived: Ref[] = [];
    for (const d of refs(b.derived_from)) {
      const same = visible.filter((v) => v.source_entity_id === d.source_entity_id);
      if (same.length === 0) continue;
      derived.push(same.some((v) => refKey(v) === refKey(d)) ? d : d.selector === undefined ? d : same[0]);
    }
    out.push({ ...b, rows, derived_from: derived });
  }
  const shown = new Set<string>();
  for (const b of out) {
    if (str(b.type) === 'changed') continue;
    if (str(b.id) !== '') shown.add(str(b.id));
    for (const r of arr(b.rows)) if (str(b.type) === 'claims') shown.add(str(r.id));
    if (str(b.type) === 'timeline') for (const e of arr(b.events)) shown.add(str(e.id));
  }
  return out.map((b) => (str(b.type) === 'changed' ? { ...b, added: strs(b.added).filter((i) => shown.has(i)), reworded: strs(b.reworded).filter((i) => shown.has(i)), retired: [] } : b));
}

// ---------------------------------------------------------------------------------------------------------------- the wire to the shapes

const VERDICTS = ['supported', 'partial', 'contested', 'unsupported'];
const STATUSES = ['reported', 'confirmed', 'forecast'];
const SPAN_KINDS = ['text', 'strong', 'emph', 'entity', 'quote', 'qty', 'ref'];

/** A block of the wire as the shapes hold it, or null when the phone cannot draw it: a kind it does not know, or a known kind whose fields are malformed. The caller then shows the block's text. */
export function toTyped(raw: Obj, id: string): TypedBlock | null {
  const type = str(raw.type);
  const derived = refs(raw.derived_from);
  switch (type) {
    case 'para': {
      const spans: Span[] = [];
      for (const s of arr(raw.spans)) {
        const kind = str(s.kind);
        if (!SPAN_KINDS.includes(kind)) return null;
        const span: Span = { kind };
        if (typeof s.text === 'string') span.text = s.text;
        const r = refOf(s.ref); if (r) span.ref = r;
        const v = num(s.value); if (v !== undefined) span.value = v;
        if (typeof s.unit === 'string') span.unit = s.unit;
        if (typeof s.as_of === 'string' && s.as_of !== '') span.as_of = s.as_of;
        if (typeof s.entity_id === 'string') span.entity_id = s.entity_id;
        if ((kind === 'quote' || kind === 'qty' || kind === 'ref') && !span.ref) return null;
        if (kind === 'qty' && span.value === undefined) return null;
        spans.push(span);
      }
      return spans.length === 0 ? null : { type, id, para: { type, id, spans, derived_from: derived } };
    }
    case 'claims': {
      const rows = arr(raw.rows).map((r): ClaimRow => ({ id: str(r.id), claim: str(r.claim), refs: refs(r.refs), verdict: str(r.verdict), as_of: str(r.as_of) }));
      if (rows.length === 0 || rows.some((r) => r.claim === '' || !VERDICTS.includes(r.verdict))) return null;
      return { type, id, claims: { type, id, rows, derived_from: derived } };
    }
    case 'matrix': {
      const columns = arr(raw.columns).map((c) => ({ label: str(c.label), numeric: c.numeric === true }));
      const rows = arr(raw.rows).map((r) => ({ cells: arr(r.cells).map((c): Cell => {
        const cell: Cell = { value: str(c.value) };
        if (typeof c.unit === 'string' && c.unit !== '') cell.unit = c.unit;
        const rf = refOf(c.ref); if (rf) cell.ref = rf;
        if (typeof c.as_of === 'string' && c.as_of !== '') cell.as_of = c.as_of;
        return cell;
      }) }));
      if (columns.length === 0 || rows.length === 0 || rows.some((r) => r.cells.length !== columns.length)) return null;
      const m: NonNullable<TypedBlock['matrix']> = { type, id, columns, rows, derived_from: derived };
      if (typeof raw.caption === 'string' && raw.caption !== '') m.caption = raw.caption;
      return { type, id, matrix: m };
    }
    case 'timeline': {
      const events = arr(raw.events).map((e): Event => {
        const ev: Event = { id: str(e.id), at: str(e.at), text: str(e.text), refs: refs(e.refs), status: str(e.status) };
        if (typeof e.resolves_by === 'string' && e.resolves_by !== '') ev.resolves_by = e.resolves_by;
        return ev;
      });
      if (events.length === 0 || events.some((e) => e.text === '' || e.at === '' || !STATUSES.includes(e.status))) return null;
      return { type, id, timeline: { type, id, events, derived_from: derived } };
    }
    case 'scenario': {
      if (checkScenario(raw) !== null) return null;          // an unvetted tree never runs
      const s = raw as unknown as Scenario;
      let outputs: FlatOutput[];
      try { outputs = s.outputs.map((o) => ({ name: o.name, unit: o.unit, expr: flattenExpr(o.expr) })); } catch { return null; }
      const params = s.params.map((p): FlatParam => { const q: FlatParam = { name: p.name, unit: p.unit, min: p.min, max: p.max, default: p.default }; const rf = refOf(p.ref); if (rf) q.ref = rf; if (p.assumption === true) q.assumption = true; return q; });
      const typed: TypedBlock = { type, id, scenario: { type, id, caption: str(raw.caption), as_of: str(raw.as_of), params, outputs, derived_from: derived } };
      try { scenarioView([typed], {}); } catch { return null; }   // a scenario that cannot be computed at its defaults is shown as its text, as the server does ("the outputs cannot be computed")
      return typed;
    }
    case 'clip': {
      const source = refOf(raw.source); const start = num(raw.start_ms), end = num(raw.end_ms);
      if (!source || start === undefined || end === undefined || end <= start || start < 0) return null;
      return { type, id, clip: { type, id, source, start_ms: start, end_ms: end, fingerprint: str(raw.fingerprint), caption: str(raw.caption), derived_from: derived } };
    }
    case 'figure': {
      const rf = refOf(raw.ref);
      if (!rf || str(raw.alt) === '') return null;
      return { type, id, figure: { type, id, image: str(raw.image), caption: str(raw.caption), alt: str(raw.alt), ref: rf, derived_from: derived } };
    }
    case 'changed': return { type, id, changed: { type, id, since: str(raw.since), added: strs(raw.added), retired: strs(raw.retired), reworded: strs(raw.reworded) } };
    case 'frame': return str(raw.text) === '' ? null : { type, id, frame: { type, id, text: str(raw.text), from: str(raw.from), to: str(raw.to), derived_from: derived } };
    case 'transclusion': {
      const rf = refOf(raw.ref);
      if (!rf || str(raw.quote) === '') return null;
      const tr: NonNullable<TypedBlock['transclusion']> = { type, id, ref: rf, quote: str(raw.quote), derived_from: derived };
      if (typeof raw.caption === 'string' && raw.caption !== '') tr.caption = raw.caption;
      return { type, id, transclusion: tr };
    }
  }
  return null;
}

// ---------------------------------------------------------------------------------------------------------------- text (what Listen, the voice and a block this phone cannot draw read)

const unitSeparator = (unit: string): string => (/^[\p{L}\p{N}]/u.test(unit) ? ' ' : '');
const qty = (v: number, unit: string): string => formatNumber(v) + (unit === '' ? '' : unitSeparator(unit) + unit);
const pad2 = (n: number): string => String(n).padStart(2, '0');
/** m:ss, or h:mm:ss from an hour on (the server's formatClock). */
/**
 * A figure's picture is a corpus image: the id the research desk's choir.EntityVisual returns for a rights-checked Wikimedia picture, `img-` and the 64 lowercase hex digits of the original's SHA-256. The lock
 * validates `image` as a digest or a Files path, and an `img-<hex>` id is one of the latter, so the id rides in `image` with no schema change. Anything else (a Files path, a `sha256:` digest, a URL, any other string) is
 * not a picture this reader fetches: the figure is its plate. The address is built here from a fixed origin and the checked id; no block names a host, a path or a query.
 */
export const CORPUS_IMAGE_ORIGIN = 'https://choir.news';
const CORPUS_IMAGE_ID = /^img-[0-9a-f]{64}$/;
export function corpusImageId(image: string): string { return CORPUS_IMAGE_ID.test(image) ? image : ''; }
export function corpusImageURL(id: string): string { return CORPUS_IMAGE_ID.test(id) ? `${CORPUS_IMAGE_ORIGIN}/api/platform/images/${id}/web` : ''; }
/**
 * Whether a figure carries `hero: true`: the Texture's own mark that this picture may stand as the story's lead on the front page (owner, 2026-12-21: "Promote hero only"). The lock's figure has no such field yet, so it is read
 * from the wire block and is not part of the shape the view draws; a missing or non-true value is not a hero.
 */
export function figureHero(raw: unknown): boolean { return isObj(raw) && raw.hero === true; }

export function clock(ms: number): string {
  const total = Math.trunc(ms / 1000), h = Math.trunc(total / 3600), m = Math.trunc(total / 60) % 60, s = total % 60;
  return h > 0 ? `${h}:${pad2(m)}:${pad2(s)}` : `${Math.trunc(total / 60)}:${pad2(s)}`;
}

/** The text of a typed block as the server projects it, without the numbered markers (the phone numbers its own sources, and a voice does not say "[1]"). */
export function typedText(b: TypedBlock): string {
  if (b.para) return b.para.spans.map((s) => (s.kind === 'quote' ? `"${s.text ?? ''}"` : s.kind === 'qty' ? qty(s.value ?? 0, s.unit ?? '') : s.kind === 'ref' ? '' : (s.text ?? ''))).join('');
  if (b.claims) return b.claims.rows.map((r, i) => `${i + 1}. ${r.claim} (${r.verdict}, as of ${r.as_of})`).join('\n');
  if (b.matrix) {
    const m = b.matrix;
    const head = [m.caption ?? '', `| ${m.columns.map((c) => c.label).join(' | ')} |`, `| ${m.columns.map((c) => (c.numeric ? '---:' : '---')).join(' | ')} |`];
    const rows = m.rows.map((r) => `| ${r.cells.map((c) => c.value + (c.unit ? unitSeparator(c.unit) + c.unit : '') + (c.as_of ? ` (as of ${c.as_of})` : '')).join(' | ')} |`);
    return [...head.filter((l) => l !== ''), ...rows].join('\n');
  }
  if (b.timeline) return b.timeline.events.map((e) => `- ${e.at}${e.status === 'confirmed' ? ' (confirmed)' : e.status === 'forecast' ? ` (forecast, resolves by ${e.resolves_by ?? ''})` : ''}: ${e.text}`).join('\n');
  if (b.scenario) {
    const s = b.scenario;
    const lines = [`Scenario: ${s.caption} (as of ${s.as_of})`];
    try { lines.push(...flatOutputLines(s)); } catch { lines.push('(the outputs cannot be computed)'); }
    lines.push('- ' + s.params.map((p) => `${p.name} (${p.unit}) runs ${formatNumber(p.min)} to ${formatNumber(p.max)}, default ${formatNumber(p.default)}${p.ref ? '' : ' (an assumption)'}`).join('; '));
    return lines.join('\n');
  }
  if (b.clip) return `${b.clip.caption} (clip ${clock(b.clip.start_ms)}-${clock(b.clip.end_ms)})`;
  if (b.figure) return `Figure: ${b.figure.caption} (image: ${b.figure.alt})`;
  if (b.changed) {
    const c = b.changed;
    const parts = ([['added', c.added], ['retired', c.retired], ['reworded', c.reworded]] as [string, string[]][]).filter(([, ids]) => ids.length > 0).map(([n, ids]) => `${n} ${ids.length} (${ids.join(', ')})`);
    return parts.length === 0 ? `Changed since ${c.since}: nothing.` : `Changed since ${c.since}: ${parts.join('; ')}.`;
  }
  if (b.frame) return b.frame.text;
  if (b.transclusion) return b.transclusion.caption ? `"${b.transclusion.quote}" — ${b.transclusion.caption}` : `"${b.transclusion.quote}"`;
  return '';
}

const TEXT_KEYS = new Set(['text', 'caption', 'alt', 'claim', 'label', 'value', 'quote', 'title', 'summary', 'description', 'note', 'headline']);
/** The words a block of a kind this phone does not know (or a known kind it cannot draw) carries: every text-like string in it, in order, one line each. Never nothing for a block that has words. */
export function genericText(raw: unknown): string {
  const lines: string[] = [];
  const walk = (v: unknown, key: string, depth: number): void => {
    if (depth > 6) return;
    if (typeof v === 'string') { if (TEXT_KEYS.has(key) && trim(v) !== '') lines.push(trim(v)); return; }
    if (Array.isArray(v)) { for (const x of v) walk(x, key, depth + 1); return; }
    if (isObj(v)) for (const [k, x] of Object.entries(v)) walk(x, k, depth + 1);
  };
  if (isObj(raw)) for (const [k, x] of Object.entries(raw)) walk(x, k, 0);
  return lines.join('\n');
}

/** A span of a `para` as the reader's inline words. `num` is a quantity (drawn with tabular figures); `entity` a named thing; a citation pill is drawn by the caller. */
export function spanText(s: Span): string {
  switch (s.kind) {
    case 'quote': return `"${s.text ?? ''}"`;
    case 'qty': return qty(s.value ?? 0, s.unit ?? '');
    case 'ref': return '';
    default: return s.text ?? '';
  }
}

// ---------------------------------------------------------------------------------------------------------------- scenarios

/** The scenario's output lines as the server writes them (v2_project.go renderScenario), from the flat arena: the defaults, then each param at its min and at its max with the others at their defaults. */
function flatOutputLines(s: NonNullable<TypedBlock['scenario']>): string[] {
  const defaults: Record<string, number> = {};
  for (const p of s.params) defaults[p.name] = p.default;
  const rows: { label: string; env: Record<string, number> }[] = [{ label: 'the defaults', env: defaults }];
  for (const p of s.params) for (const end of [p.min, p.max]) rows.push({ label: `${p.name}=${formatNumber(end)}`, env: { ...defaults, [p.name]: end } });
  return s.outputs.map((o) => `- ${o.name} (${o.unit}): ` + rows.map((r) => `${formatNumber(evalFlat(o.expr, r.env))} at ${r.label}`).join('; '));
}

export type ParamView = { entity: string; block: string; key: string; name: string; unit: string; value: number; text: string; min: number; max: number; minText: string; maxText: string; down: number; up: number; assumption: boolean; sourced: boolean; atMin: boolean; atMax: boolean; moved: boolean };
export type OutView = { block: string; key: string; name: string; unit: string; text: string; ok: boolean; error: string; nowPct: number; wasPct: number; wasText: string };
export type ScenarioViewOut = { params: ParamView[]; outs: OutView[] };

/** A nice step for a param: the largest of 1, 2 or 5 times a power of ten that gives at least 10 steps across the range. */
export function stepOf(min: number, max: number): number {
  const raw = (max - min) / 20;
  if (!(raw > 0) || !Number.isFinite(raw)) return 1;
  const p = Math.pow(10, Math.floor(Math.log10(raw)));
  const f = raw / p;
  return (f >= 5 ? 5 : f >= 2 ? 2 : 1) * p;
}
/** v rounded to the step's grid (and to the digits the step needs), so a stepper never shows 0.30000000000000004. */
const onGrid = (v: number, step: number, min: number): number => {
  const digits = Math.max(0, -Math.floor(Math.log10(step)) + 1);
  return Number((min + Math.round((v - min) / step) * step).toFixed(Math.min(digits, 12)));
};
const clamp = (v: number, lo: number, hi: number): number => (v < lo ? lo : v > hi ? hi : v);

/** The values a listener chose, `key=value` joined by `;` (key is `<block id>/<param>`); anything malformed or unknown is ignored. */
export function parseValues(s: string): Record<string, number> {
  const out: Record<string, number> = {};
  for (const part of s.split(';')) {
    const i = part.lastIndexOf('=');
    if (i <= 0) continue;
    const v = Number(part.slice(i + 1));
    if (Number.isFinite(v)) out[part.slice(0, i)] = v;
  }
  return out;
}

/** Every scenario block's controls and outputs for the chosen values. A value is held inside its param's range (the evaluator refuses a value outside it); an output that cannot be computed says why and shows no number. */
export function scenarioView(blocks: TypedBlock[], chosen: Record<string, number>): ScenarioViewOut {
  const params: ParamView[] = [], outs: OutView[] = [];
  for (const b of blocks) {
    const s = b.scenario;
    if (!s) continue;
    const env: Record<string, number> = {}, base: Record<string, number> = {};
    for (const p of s.params) {
      const key = `${b.id}/${p.name}`;
      const step = stepOf(p.min, p.max);
      const want = Object.prototype.hasOwnProperty.call(chosen, key) ? chosen[key] : p.default;
      const value = clamp(Number.isFinite(want) ? want : p.default, p.min, p.max);
      env[p.name] = value; base[p.name] = p.default;
      params.push({
        block: b.id, key, name: p.name, unit: p.unit, value, text: formatNumber(value), min: p.min, max: p.max, minText: formatNumber(p.min), maxText: formatNumber(p.max),
        down: clamp(onGrid(value - step, step, p.min), p.min, p.max), up: clamp(onGrid(value + step, step, p.min), p.min, p.max),
        assumption: p.assumption === true, sourced: p.ref !== undefined, entity: p.ref?.source_entity_id ?? '', atMin: value <= p.min, atMax: value >= p.max, moved: value !== p.default,
      });
    }
    const rows: { out: FlatOutput; now: number | null; was: number | null; error: string }[] = s.outputs.map((o) => {
      let now: number | null = null, was: number | null = null, error = '';
      try { now = evalFlat(o.expr, env); was = evalFlat(o.expr, base); } catch (e) { error = (e as Error).message; }
      return { out: o, now, was, error };
    });
    for (const r of rows) {
      if (r.error !== '' && Object.keys(chosen).length === 0) throw new Error(`output "${r.out.name}": ${r.error}`);
      const top = Math.max(Math.abs(r.now ?? 0), Math.abs(r.was ?? 0));
      const frac = (v: number | null): number => (v === null || top === 0 ? 0 : Math.abs(v) / top);
      outs.push({
        block: b.id, key: `${b.id}/${r.out.name}`, name: r.out.name, unit: r.out.unit, ok: r.now !== null, error: r.error,
        text: r.now === null ? '' : formatNumber(r.now),
        nowPct: Math.round(frac(r.now) * 1000) / 10, wasPct: Math.round(frac(r.was) * 1000) / 10, wasText: r.was === null ? '' : formatNumber(r.was),
      });
    }
  }
  return { params, outs };
}

// ---------------------------------------------------------------------------------------------------------------- the document

/** The v2 document's top-level blocks for an audience. The public view is applied to the wire (so a hidden row is in no text, no card and no shape the page holds). */
export function viewContent(content: Obj[], audience: Audience): Obj[] { return audience === 'public' ? publicView(content) : content; }

// ---------------------------------------------------------------------------------------------------------------- the shapes as the page decodes them

/** The shapes' `option<T>` is `T | null` and every key is present (texture-blocks.contract): an absent field is `null`, an absent block member is `null`. This is the block as the page's resource answers it. */
const ref = (r: Ref | undefined): { source_entity_id: string; selector: number | null } | null => (r ? { source_entity_id: r.source_entity_id, selector: r.selector ?? null } : null);
const refList = (l: Ref[]): { source_entity_id: string; selector: number | null }[] => l.map((r) => ref(r)!);
const orNull = <T>(v: T | undefined): T | null => (v === undefined ? null : v);
export function shapeBlock(b: TypedBlock): Record<string, unknown> {
  const out: Record<string, unknown> = { type: b.type, id: b.id, para: null, claims: null, matrix: null, timeline: null, scenario: null, clip: null, figure: null, changed: null, frame: null, transclusion: null };
  if (b.para) out.para = { type: b.para.type, id: b.para.id, spans: b.para.spans.map((s) => ({ kind: s.kind, text: orNull(s.text), ref: ref(s.ref), value: orNull(s.value), unit: orNull(s.unit), as_of: orNull(s.as_of), entity_id: orNull(s.entity_id) })), derived_from: refList(b.para.derived_from) };
  if (b.claims) out.claims = { type: b.claims.type, id: b.claims.id, rows: b.claims.rows.map((r) => ({ ...r, refs: refList(r.refs) })), derived_from: refList(b.claims.derived_from) };
  if (b.matrix) out.matrix = { type: b.matrix.type, id: b.matrix.id, caption: orNull(b.matrix.caption), columns: b.matrix.columns, rows: b.matrix.rows.map((r) => ({ cells: r.cells.map((c) => ({ value: c.value, unit: orNull(c.unit), ref: ref(c.ref), as_of: orNull(c.as_of) })) })), derived_from: refList(b.matrix.derived_from) };
  if (b.timeline) out.timeline = { type: b.timeline.type, id: b.timeline.id, events: b.timeline.events.map((e) => ({ id: e.id, at: e.at, text: e.text, refs: refList(e.refs), status: e.status, resolves_by: orNull(e.resolves_by) })), derived_from: refList(b.timeline.derived_from) };
  if (b.scenario) {
    const s = b.scenario;
    out.scenario = {
      type: s.type, id: s.id, caption: s.caption, as_of: s.as_of, derived_from: refList(s.derived_from),
      params: s.params.map((p) => ({ name: p.name, unit: p.unit, min: p.min, max: p.max, default: p.default, ref: ref(p.ref), assumption: orNull(p.assumption) })),
      outputs: s.outputs.map((o) => ({ name: o.name, unit: o.unit, expr: o.expr.map((n) => ({ op: n.op, value: orNull(n.value), name: orNull(n.name), args: n.args, exp: orNull(n.exp), cmp: orNull(n.cmp), ref: ref(n.ref), assumption: orNull(n.assumption) })) })),
    };
  }
  if (b.clip) out.clip = { ...b.clip, source: ref(b.clip.source), derived_from: refList(b.clip.derived_from) };
  if (b.figure) out.figure = { ...b.figure, ref: ref(b.figure.ref), derived_from: refList(b.figure.derived_from) };
  if (b.changed) out.changed = { ...b.changed };
  if (b.frame) out.frame = { ...b.frame, derived_from: refList(b.frame.derived_from) };
  if (b.transclusion) out.transclusion = { type: b.transclusion.type, id: b.transclusion.id, ref: ref(b.transclusion.ref), quote: b.transclusion.quote, caption: orNull(b.transclusion.caption), derived_from: refList(b.transclusion.derived_from) };
  return out;
}
