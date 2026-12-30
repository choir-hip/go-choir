// The phone reads a choir.texture_doc.v2 revision (K19 T4; the server's half is internal/texturedoc/v2*.go, the shapes are texture-blocks.contract, the evaluator is texture-scenario.ts). Reading only: nothing here writes v2.
// A typed block is data the phone draws under the theme: this file turns the wire's JSON into the contract's shapes, applies the public view, writes each block's text (what Listen and the voice read, and what a
// block this phone cannot draw falls back to) and answers a scenario for the values a listener chose. It holds no look: no colour, size, class or URL ever comes from a field here.
// Ways it can fail (texture-v2.test.ts names each): a block kind the phone does not know, or a known kind whose fields are malformed, that is dropped instead of shown as text; a claims row that is not `supported` reaching
// a public reader (D1: the server stores the verdict, a public view hides the row, the ledger when no row is left, the derived refs only those a visible row holds, and the `changed` block's ids to what the public document shows);
// a scenario value outside its param's range, an expression that was not checked before it ran, a stepper that lands off the grid (0.1 + 0.2) or an output that disagrees with the server's `scenario-eval.json`; a text
// that is not the server's projection of the same block; a model string that becomes markup, a colour or a link (every field is data, and only text nodes are drawn).
import { checkScenario, evalFlat, flattenExpr, formatNumber, type FlatNode, type Scenario } from './texture-scenario.ts';
import { stateAt } from './texture-v4-state.ts';

export type Obj = Record<string, unknown>;
export type Audience = 'public' | 'owner';
export const V2_SCHEMA = 'choir.texture_doc.v2';
export const V4_SCHEMA = 'choir.texture_doc.v4';
export const BLOCK_KINDS = ['para', 'claims', 'matrix', 'timeline', 'scenario', 'clip', 'figure', 'changed', 'frame', 'transclusion', 'chart', 'graph', 'scene'] as const;
const V4_ONLY_KINDS = new Set<string>(['chart', 'graph', 'scene']);
export type BlockKind = (typeof BLOCK_KINDS)[number];

export type Ref = { source_entity_id: string; selector?: number };
export type Span = { kind: string; text?: string; ref?: Ref; value?: number; unit?: string; as_of?: string; entity_id?: string };
export type ClaimRow = { id: string; claim: string; refs: Ref[]; verdict: string; as_of: string };
export type Cell = { value: string; unit?: string; ref?: Ref; as_of?: string };
export type Event = { id: string; at: string; text: string; refs: Ref[]; status: string; resolves_by?: string };
export type FlatParam = { name: string; unit: string; min: number; max: number; default: number; ref?: Ref; assumption?: boolean };
export type FlatOutput = { name: string; unit: string; expr: FlatNode[] };
export type ChartPoint = { x: string; y: number; label?: string; ref?: Ref };
export type ChartSeries = { id: string; label: string; tone: string; points: ChartPoint[]; ref?: Ref };
export type ChartAnnotation = { id: string; x: string; label: string; tone: string; ref?: Ref };
export type GraphNode = { id: string; label: string; group?: string; status: string; detail?: string; ref?: Ref; target_block_id?: string };
export type GraphEdge = { from: string; to: string; label?: string; kind: string; weight?: number };
export type SceneParamOverride = { name: string; value: number };
export type SceneCue = { id: string; start_frame: number; end_frame: number; target_block_id: string; focus_ids: string[]; param_overrides: SceneParamOverride[]; spoken_text: string; refs: Ref[] };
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
  chart?: { type: string; id: string; kind: string; x_mode: string; caption: string; x_label?: string; y_label?: string; y_unit?: string; series: ChartSeries[]; annotations: ChartAnnotation[]; derived_from: Ref[] };
  graph?: { type: string; id: string; layout: string; caption: string; nodes: GraphNode[]; edges: GraphEdge[]; derived_from: Ref[] };
  scene?: { type: string; id: string; caption: string; fps: number; duration_frames: number; cues: SceneCue[]; derived_from: Ref[] };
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
  if (b.chart) {
    const start = out.length;
    for (const s of b.chart.series) {
      add([s.ref]);
      for (const p of s.points) add([p.ref]);
    }
    for (const a of b.chart.annotations) add([a.ref]);
    if (out.length === start) add(b.chart.derived_from);
  }
  if (b.graph) {
    const start = out.length;
    for (const n of b.graph.nodes) add([n.ref]);
    if (out.length === start) add(b.graph.derived_from);
  }
  if (b.scene) {
    const start = out.length;
    for (const c of b.scene.cues) add(c.refs);
    if (out.length === start) add(b.scene.derived_from);
  }
  return out;
}

// ---------------------------------------------------------------------------------------------------------------- the public view (D1)

const PROSE_KINDS = new Set(['paragraph', 'heading', 'bullet_list', 'ordered_list', 'list_item', 'blockquote', 'code_block', 'horizontal_rule', 'embed']);

function blockSourceEntityIDs(b: Obj): Set<string> {
  const ids = new Set<string>();
  const addRef = (v: unknown): void => { const r = refOf(v); if (r) ids.add(r.source_entity_id); };
  const addRefs = (v: unknown): void => { for (const r of refs(v)) ids.add(r.source_entity_id); };
  const walkExpr = (v: unknown): void => {
    if (!isObj(v)) return;
    addRef(v.ref);
    if (Array.isArray(v.args)) for (const a of v.args) walkExpr(a);
  };
  const walkProse = (n: unknown): void => {
    if (!isObj(n)) return;
    if (n.type === 'source_ref' && isObj(n.attrs) && str(n.attrs.source_entity_id) !== '') ids.add(str(n.attrs.source_entity_id));
    if (Array.isArray(n.content)) for (const c of n.content) walkProse(c);
  };
  const type = str(b.type);
  if (PROSE_KINDS.has(type)) { walkProse(b); return ids; }
  addRefs(b.derived_from);
  if (type === 'para') for (const s of arr(b.spans)) addRef(s.ref);
  else if (type === 'claims') for (const r of arr(b.rows)) addRefs(r.refs);
  else if (type === 'matrix') for (const row of arr(b.rows)) for (const c of arr(row.cells)) addRef(c.ref);
  else if (type === 'timeline') for (const e of arr(b.events)) addRefs(e.refs);
  else if (type === 'scenario') {
    for (const p of arr(b.params)) addRef(p.ref);
    for (const o of arr(b.outputs)) walkExpr(o.expr);
  } else if (type === 'clip') addRef(b.source);
  else if (type === 'figure' || type === 'transclusion') addRef(b.ref);
  else if (type === 'chart') {
    for (const s of arr(b.series)) { addRef(s.ref); for (const p of arr(s.points)) addRef(p.ref); }
    for (const a of arr(b.annotations)) addRef(a.ref);
  } else if (type === 'graph') for (const n of arr(b.nodes)) addRef(n.ref);
  else if (type === 'scene') for (const c of arr(b.cues)) addRefs(c.refs);
  return ids;
}

function publicDerived(d: Ref, visible: Ref[]): Ref | null {
  const same = visible.filter((v) => v.source_entity_id === d.source_entity_id);
  if (same.length === 0) return null;
  return same.some((v) => refKey(v) === refKey(d)) ? d : d.selector === undefined ? d : same[0];
}
const blockID = (b: Obj): string => str(b.id) || (isObj(b.attrs) ? str(b.attrs.id) : '');

/** What a public reader may see of the document's top-level blocks, as internal/texturedoc/v2_project.go PublicViewV2: a claims row that is not `supported` is removed and a ledger left with no row goes; a ledger's
 *  derived_from keeps only refs its visible rows hold (a selector only when a visible row holds that very one; a source cited only at another selector is named by that row's ref); scene visibility resolves to a fixed point
 *  and strips hidden-only sources from derived_from; graph target_block_id pointers to removed blocks are cleared; and a `changed` block keeps only the `added` and `reworded` ids the public document shows, and no `retired` id. */
export function publicView(content: Obj[]): Obj[] {
  const visibleBlockIDs = new Set<string>();
  const hiddenSubIDs = new Map<string, Set<string>>();
  const hiddenClaimSources = new Set<string>();
  const visibleBlockSources = new Set<string>();
  const keptClaims = new Map<number, Obj>();
  content.forEach((b, i) => {
    const type = str(b.type);
    const id = blockID(b);
    if (type === 'claims') {
      const hidden = new Set<string>();
      const rows: Obj[] = [];
      const visibleRefs: Ref[] = [];
      for (const r of arr(b.rows)) {
        if (str(r.verdict) === 'supported') {
          rows.push(r);
          for (const ref of refs(r.refs)) { visibleRefs.push(ref); visibleBlockSources.add(ref.source_entity_id); }
        } else {
          if (str(r.id) !== '') hidden.add(str(r.id));
          for (const ref of refs(r.refs)) hiddenClaimSources.add(ref.source_entity_id);
        }
      }
      if (hidden.size > 0 && id !== '') hiddenSubIDs.set(id, hidden);
      if (rows.length > 0) {
        const derived: Ref[] = [];
        for (const d of refs(b.derived_from)) {
          const kept = publicDerived(d, visibleRefs);
          if (kept) derived.push(kept);
        }
        keptClaims.set(i, { ...b, rows, derived_from: derived });
        if (id !== '') visibleBlockIDs.add(id);
      }
      return;
    }
    if (type === 'changed' || type === 'scene') return;
    if (type === 'chart') {
      for (const s of arr(b.series)) {
        const sr = refOf(s.ref);
        if (sr) visibleBlockSources.add(sr.source_entity_id);
        for (const p of arr(s.points)) {
          const pr = refOf(p.ref);
          if (pr) visibleBlockSources.add(pr.source_entity_id);
        }
      }
      return;
    }
    if (id !== '') visibleBlockIDs.add(id);
    for (const srcId of blockSourceEntityIDs(b)) visibleBlockSources.add(srcId);
  });
  const hiddenClaimOnlySources = new Set<string>();
  for (const id of hiddenClaimSources) if (!visibleBlockSources.has(id)) hiddenClaimOnlySources.add(id);

  const keptCharts = new Map<number, Obj>();
  content.forEach((b, i) => {
    if (str(b.type) !== 'chart') return;
    const id = blockID(b);
    const keptChartRefs: Ref[] = [];
    for (const s of arr(b.series)) {
      const sr = refOf(s.ref);
      if (sr) keptChartRefs.push(sr);
      for (const p of arr(s.points)) {
        const pr = refOf(p.ref);
        if (pr) keptChartRefs.push(pr);
      }
    }
    const droppedAnnSources = new Set<string>();
    const annotations: Obj[] = [];
    for (const a of arr(b.annotations)) {
      const ar = refOf(a.ref);
      if (ar && hiddenClaimOnlySources.has(ar.source_entity_id)) {
        droppedAnnSources.add(ar.source_entity_id);
        if (id !== '' && str(a.id) !== '') {
          let set = hiddenSubIDs.get(id);
          if (!set) { set = new Set<string>(); hiddenSubIDs.set(id, set); }
          set.add(str(a.id));
        }
        continue;
      }
      annotations.push(a);
      if (ar) keptChartRefs.push(ar);
    }
    const origDerived = refs(b.derived_from);
    const derived: Ref[] = [];
    for (const d of origDerived) {
      const kept = publicDerived(d, keptChartRefs);
      if (kept) derived.push(kept);
      else if (!droppedAnnSources.has(d.source_entity_id) && !hiddenClaimOnlySources.has(d.source_entity_id)) derived.push(d);
    }
    if (origDerived.length > 0 && derived.length === 0) return;
    keptCharts.set(i, { ...b, annotations, derived_from: derived });
    if (id !== '') visibleBlockIDs.add(id);
  });

  const filterScene = (b: Obj): Obj | null => {
    const cues: Obj[] = [];
    const keptCueRefs: Ref[] = [];
    const droppedCueSources = new Set<string>();
    for (const c of arr(b.cues)) {
      const origRefs = refs(c.refs);
      const target = str(c.target_block_id);
      let keep = visibleBlockIDs.has(target);
      let nextCue = c;
      if (keep) {
        const hidden = hiddenSubIDs.get(target);
        const fids = strs(c.focus_ids);
        if (hidden && fids.length > 0) {
          const kept = fids.filter((id) => !hidden.has(id));
          if (kept.length === 0) keep = false;
          else nextCue = { ...c, focus_ids: kept };
        }
      }
      if (keep && origRefs.length > 0) {
        const filteredRefs = origRefs.filter((ref) => !hiddenClaimOnlySources.has(ref.source_entity_id));
        if (filteredRefs.length === 0) keep = false;
        else nextCue = { ...nextCue, refs: filteredRefs };
      }
      if (!keep) {
        for (const ref of origRefs) droppedCueSources.add(ref.source_entity_id);
        continue;
      }
      for (const ref of refs(nextCue.refs)) keptCueRefs.push(ref);
      cues.push(nextCue);
    }
    if (cues.length === 0) return null;
    const origDerived = refs(b.derived_from);
    const derived: Ref[] = [];
    for (const d of origDerived) {
      const kept = publicDerived(d, keptCueRefs);
      if (kept) derived.push(kept);
      else if (!droppedCueSources.has(d.source_entity_id) && !hiddenClaimOnlySources.has(d.source_entity_id)) derived.push(d);
    }
    if (origDerived.length > 0 && derived.length === 0) return null;
    return { ...b, cues, derived_from: derived };
  };

  const visibleScenes = new Set<number>();
  for (let progressed = true; progressed;) {
    progressed = false;
    content.forEach((b, i) => {
      if (str(b.type) !== 'scene' || visibleScenes.has(i)) return;
      if (filterScene(b)) {
        visibleScenes.add(i);
        if (str(b.id) !== '') visibleBlockIDs.add(str(b.id));
        progressed = true;
      }
    });
  }

  const out: Obj[] = [];
  content.forEach((b, i) => {
    const type = str(b.type);
    if (type === 'claims') {
      const kept = keptClaims.get(i);
      if (kept) out.push(kept);
      return;
    }
    if (type === 'chart') {
      const kept = keptCharts.get(i);
      if (kept) out.push(kept);
      return;
    }
    if (type === 'graph') {
      const nodes = arr(b.nodes).map((n) => (str(n.target_block_id) !== '' && !visibleBlockIDs.has(str(n.target_block_id)) ? { ...n, target_block_id: '' } : n));
      out.push({ ...b, nodes });
      return;
    }
    if (type === 'scene') {
      if (!visibleScenes.has(i)) return;
      const kept = filterScene(b);
      if (kept) out.push(kept);
      return;
    }
    out.push(b);
  });
  const shown = new Set<string>();
  for (const b of out) {
    const type = str(b.type);
    if (type === 'changed') continue;
    const id = blockID(b);
    if (id !== '') shown.add(id);
    if (type === 'claims') for (const r of arr(b.rows)) shown.add(str(r.id));
    if (type === 'timeline') for (const e of arr(b.events)) shown.add(str(e.id));
    if (type === 'chart') {
      for (const s of arr(b.series)) if (str(s.id) !== '') shown.add(`${str(b.id)}.${str(s.id)}`);
      for (const a of arr(b.annotations)) if (str(a.id) !== '') shown.add(`${str(b.id)}.${str(a.id)}`);
    }
    if (type === 'graph') for (const n of arr(b.nodes)) if (str(n.id) !== '') shown.add(`${str(b.id)}.${str(n.id)}`);
    if (type === 'scene') for (const c of arr(b.cues)) if (str(c.id) !== '') shown.add(`${str(b.id)}.${str(c.id)}`);
  }
  return out.map((b) => (str(b.type) === 'changed' ? { ...b, added: strs(b.added).filter((i) => shown.has(i)), reworded: strs(b.reworded).filter((i) => shown.has(i)), retired: [] } : b));
}

// ---------------------------------------------------------------------------------------------------------------- the wire to the shapes

const VERDICTS = ['supported', 'partial', 'contested', 'unsupported'];
const STATUSES = ['reported', 'confirmed', 'forecast'];
const SPAN_KINDS = ['text', 'strong', 'emph', 'entity', 'quote', 'qty', 'ref'];
const CHART_KINDS = ['line', 'bar', 'area', 'scatter'];
const CHART_X_MODES = ['category', 'date', 'number'];
const TONES = ['primary', 'secondary', 'ok', 'warn', 'bad', 'neutral'];
const GRAPH_LAYOUTS = ['dag', 'hierarchy', 'radial', 'flow'];
const GRAPH_STATUSES = ['ok', 'warn', 'bad', 'pending', 'neutral'];
const GRAPH_EDGE_KINDS = ['flows', 'depends', 'cites', 'owns', 'measures'];

/** A block of the wire as the shapes hold it, or null when the phone cannot draw it: a kind it does not know, or a known kind whose fields are malformed. The caller then shows the block's text. */
export function toTyped(raw: Obj, id: string, schema: string = V4_SCHEMA): TypedBlock | null {
  const type = str(raw.type);
  if (V4_ONLY_KINDS.has(type) && schema !== V4_SCHEMA) return null;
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
    case 'chart': {
      const kind = str(raw.kind), x_mode = str(raw.x_mode), caption = str(raw.caption);
      if (!CHART_KINDS.includes(kind) || !CHART_X_MODES.includes(x_mode) || trim(caption) === '') return null;
      const rawSeries = arr(raw.series);
      if (rawSeries.length === 0) return null;
      const series: ChartSeries[] = [];
      for (const s of rawSeries) {
        const sid = str(s.id), slabel = str(s.label), tone = str(s.tone);
        const rawPts = arr(s.points);
        if (sid === '' || trim(slabel) === '' || !TONES.includes(tone) || rawPts.length === 0) return null;
        const points: ChartPoint[] = [];
        for (const p of rawPts) {
          const x = str(p.x), y = num(p.y);
          if (x === '' || y === undefined) return null;
          const pt: ChartPoint = { x, y };
          if (typeof p.label === 'string' && p.label !== '') pt.label = p.label;
          const pr = refOf(p.ref); if (pr) pt.ref = pr;
          points.push(pt);
        }
        const sr: ChartSeries = { id: sid, label: slabel, tone, points };
        const sref = refOf(s.ref); if (sref) sr.ref = sref;
        series.push(sr);
      }
      const annotations: ChartAnnotation[] = [];
      for (const a of arr(raw.annotations)) {
        const aid = str(a.id), ax = str(a.x), alabel = str(a.label), tone = str(a.tone);
        if (aid === '' || ax === '' || trim(alabel) === '' || !TONES.includes(tone)) return null;
        const ann: ChartAnnotation = { id: aid, x: ax, label: alabel, tone };
        const aref = refOf(a.ref); if (aref) ann.ref = aref;
        annotations.push(ann);
      }
      const ch: NonNullable<TypedBlock['chart']> = { type, id, kind, x_mode, caption, series, annotations, derived_from: derived };
      if (typeof raw.x_label === 'string' && raw.x_label !== '') ch.x_label = raw.x_label;
      if (typeof raw.y_label === 'string' && raw.y_label !== '') ch.y_label = raw.y_label;
      if (typeof raw.y_unit === 'string' && raw.y_unit !== '') ch.y_unit = raw.y_unit;
      return { type, id, chart: ch };
    }
    case 'graph': {
      const layout = str(raw.layout), caption = str(raw.caption);
      if (!GRAPH_LAYOUTS.includes(layout) || trim(caption) === '') return null;
      const rawNodes = arr(raw.nodes);
      if (rawNodes.length === 0) return null;
      const nodeIds = new Set<string>();
      const nodes: GraphNode[] = [];
      for (const n of rawNodes) {
        const nid = str(n.id), nlabel = str(n.label), status = str(n.status);
        if (nid === '' || trim(nlabel) === '' || !GRAPH_STATUSES.includes(status)) return null;
        nodeIds.add(nid);
        const node: GraphNode = { id: nid, label: nlabel, status };
        if (typeof n.group === 'string' && n.group !== '') node.group = n.group;
        if (typeof n.detail === 'string' && n.detail !== '') node.detail = n.detail;
        const nr = refOf(n.ref); if (nr) node.ref = nr;
        if (typeof n.target_block_id === 'string' && n.target_block_id !== '') node.target_block_id = n.target_block_id;
        nodes.push(node);
      }
      const edges: GraphEdge[] = [];
      for (const e of arr(raw.edges)) {
        const from = str(e.from), to = str(e.to), kind = str(e.kind);
        if (!nodeIds.has(from) || !nodeIds.has(to) || !GRAPH_EDGE_KINDS.includes(kind)) return null;
        const edge: GraphEdge = { from, to, kind };
        if (typeof e.label === 'string' && e.label !== '') edge.label = e.label;
        const w = num(e.weight); if (w !== undefined) edge.weight = w;
        edges.push(edge);
      }
      return { type, id, graph: { type, id, layout, caption, nodes, edges, derived_from: derived } };
    }
    case 'scene': {
      const caption = str(raw.caption), fps = num(raw.fps), duration_frames = num(raw.duration_frames);
      if (trim(caption) === '' || fps === undefined || !Number.isInteger(fps) || fps < 1 || duration_frames === undefined || !Number.isInteger(duration_frames) || duration_frames < 1) return null;
      const rawCues = arr(raw.cues);
      if (rawCues.length === 0) return null;
      const cues: SceneCue[] = [];
      for (const c of rawCues) {
        const cid = str(c.id), sf = num(c.start_frame), ef = num(c.end_frame), target = str(c.target_block_id), spoken = str(c.spoken_text);
        if (cid === '' || sf === undefined || !Number.isInteger(sf) || ef === undefined || !Number.isInteger(ef) || sf < 0 || sf >= ef || ef > duration_frames || target === '' || trim(spoken) === '') return null;
        const param_overrides: SceneParamOverride[] = [];
        for (const ov of arr(c.param_overrides)) {
          const name = str(ov.name), val = num(ov.value);
          if (name !== '' && val !== undefined) param_overrides.push({ name, value: val });
        }
        cues.push({ id: cid, start_frame: sf, end_frame: ef, target_block_id: target, focus_ids: strs(c.focus_ids), param_overrides, spoken_text: spoken, refs: refs(c.refs) });
      }
      return { type, id, scene: { type, id, caption, fps, duration_frames, cues, derived_from: derived } };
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
  if (b.chart) {
    const c = b.chart;
    const axes: string[] = [];
    if (c.x_label) axes.push(`x=${c.x_label}`);
    if (c.y_label) axes.push(c.y_unit ? `y=${c.y_label} (${c.y_unit})` : `y=${c.y_label}`);
    else if (c.y_unit) axes.push(`unit=${c.y_unit}`);
    const head = `Chart (${c.kind}): ${c.caption}${axes.length ? ` [${axes.join(', ')}]` : ''}`;
    const fmt = (v: number): string => (c.y_unit ? `${formatNumber(v)}${unitSeparator(c.y_unit)}${c.y_unit}` : formatNumber(v));
    const lines = [head];
    for (const s of c.series) {
      if (s.points.length === 0) continue;
      const first = s.points[0], last = s.points[s.points.length - 1];
      let lo = first.y, hi = first.y;
      for (const p of s.points) { if (p.y < lo) lo = p.y; if (p.y > hi) hi = p.y; }
      lines.push(`- ${s.label}: first=${first.x}:${fmt(first.y)}, min=${fmt(lo)}, max=${fmt(hi)}, last=${last.x}:${fmt(last.y)}`);
    }
    for (const a of c.annotations) lines.push(`- Note at ${a.x}: ${a.label}`);
    return lines.join('\n');
  }
  if (b.graph) {
    const g = b.graph;
    const labels = new Map<string, string>();
    const lines = [`Graph (${g.layout}): ${g.caption}`];
    for (const n of g.nodes) {
      labels.set(n.id, n.label);
      lines.push(`- ${n.label} (${n.status})${n.detail ? `: ${n.detail}` : ''}`);
    }
    for (const e of g.edges) lines.push(`- ${labels.get(e.from) ?? e.from} ${e.kind} ${labels.get(e.to) ?? e.to}${e.label ? ` (${e.label})` : ''}`);
    return lines.join('\n');
  }
  if (b.scene) {
    const s = b.scene;
    const lines = [`Scene: ${s.caption} (${formatNumber(s.duration_frames / s.fps)}s at ${s.fps} fps)`];
    for (const c of s.cues) lines.push(`- [${formatNumber(c.start_frame / s.fps)}s-${formatNumber(c.end_frame / s.fps)}s] ${c.spoken_text}`);
    return lines.join('\n');
  }
  return '';
}

const TEXT_KEYS = new Set(['text', 'caption', 'alt', 'claim', 'label', 'value', 'quote', 'title', 'summary', 'description', 'note', 'headline', 'spoken_text', 'detail']);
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
  const defaults = new Map(s.params.map(p => [p.name, p.default] as const));
  const rows = [{ label: 'the defaults', env: defaults }];
  for (const p of s.params) for (const end of [p.min, p.max]) rows.push({ label: `${p.name}=${formatNumber(end)}`, env: new Map(defaults).set(p.name, end) });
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
  const out = new Map<string, number>();
  for (const part of s.split(';')) {
    const i = part.lastIndexOf('=');
    if (i <= 0) continue;
    const v = Number(part.slice(i + 1));
    if (Number.isFinite(v)) out.set(part.slice(0, i), v);
  }
  return Object.fromEntries(out);
}

/** Every scenario block's controls and outputs for the chosen values. A value is held inside its param's range (the evaluator refuses a value outside it); an output that cannot be computed says why and shows no number. */
export function scenarioView(blocks: TypedBlock[], chosen: Record<string, number>): ScenarioViewOut {
  const params: ParamView[] = [], outs: OutView[] = [];
  const choices = new Map(Object.entries(chosen));
  for (const b of blocks) {
    const s = b.scenario;
    if (!s) continue;
    const values = new Map<string, number>(), defaults = new Map<string, number>();
    for (const p of s.params) {
      const key = `${b.id}/${p.name}`;
      const step = stepOf(p.min, p.max);
      const want = choices.get(key) ?? p.default;
      const value = clamp(Number.isFinite(want) ? want : p.default, p.min, p.max);
      values.set(p.name, value); defaults.set(p.name, p.default);
      params.push({
        block: b.id, key, name: p.name, unit: p.unit, value, text: formatNumber(value), min: p.min, max: p.max, minText: formatNumber(p.min), maxText: formatNumber(p.max),
        down: clamp(onGrid(value - step, step, p.min), p.min, p.max), up: clamp(onGrid(value + step, step, p.min), p.min, p.max),
        assumption: p.assumption === true, sourced: p.ref !== undefined, entity: p.ref?.source_entity_id ?? '', atMin: value <= p.min, atMax: value >= p.max, moved: value !== p.default,
      });
    }
    const rows: { out: FlatOutput; now: number | null; was: number | null; error: string }[] = s.outputs.map((o) => {
      let now: number | null = null, was: number | null = null, error = '';
      try { now = evalFlat(o.expr, values); was = evalFlat(o.expr, defaults); } catch (e) { error = (e as Error).message; }
      return { out: o, now, was, error };
    });
    for (const r of rows) {
      if (r.error !== '' && choices.size === 0) throw new Error(`output "${r.out.name}": ${r.error}`);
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
  const out: Record<string, unknown> = { type: b.type, id: b.id, para: null, claims: null, matrix: null, timeline: null, scenario: null, clip: null, figure: null, changed: null, frame: null, transclusion: null, chart: null, graph: null, scene: null };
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
  if (b.chart) {
    const c = b.chart;
    out.chart = {
      type: c.type, id: c.id, kind: c.kind, x_mode: c.x_mode, caption: c.caption, x_label: orNull(c.x_label), y_label: orNull(c.y_label), y_unit: orNull(c.y_unit),
      series: c.series.map((s) => ({ id: s.id, label: s.label, tone: s.tone, ref: ref(s.ref), points: s.points.map((p) => ({ x: p.x, y: p.y, label: orNull(p.label), ref: ref(p.ref) })) })),
      annotations: c.annotations.map((a) => ({ id: a.id, x: a.x, label: a.label, tone: a.tone, ref: ref(a.ref) })),
      derived_from: refList(c.derived_from),
    };
  }
  if (b.graph) {
    const g = b.graph;
    out.graph = {
      type: g.type, id: g.id, layout: g.layout, caption: g.caption,
      nodes: g.nodes.map((n) => ({ id: n.id, label: n.label, group: orNull(n.group), status: n.status, detail: orNull(n.detail), ref: ref(n.ref), target_block_id: orNull(n.target_block_id) })),
      edges: g.edges.map((e) => ({ from: e.from, to: e.to, label: orNull(e.label), kind: e.kind, weight: orNull(e.weight) })),
      derived_from: refList(g.derived_from),
    };
  }
  if (b.scene) {
    const s = b.scene;
    out.scene = {
      type: s.type, id: s.id, caption: s.caption, fps: s.fps, duration_frames: s.duration_frames,
      cues: s.cues.map((c) => ({ id: c.id, start_frame: c.start_frame, end_frame: c.end_frame, target_block_id: c.target_block_id, focus_ids: c.focus_ids, param_overrides: c.param_overrides, spoken_text: c.spoken_text, refs: refList(c.refs) })),
      derived_from: refList(s.derived_from),
    };
  }
  return out;
}

// ---------------------------------------------------------------------------------------------------------------- v4 interactive visualization views

export type V4TextItem = { key: string; text: string; focused: boolean };
export type V4ChartBar = { key: string; x: number; y: number; w: number; h: number; tone: string; focused: boolean };
export type V4ChartLine = { key: string; d: string; tone: string; focused: boolean };
export type V4ChartDot = { key: string; x: number; y: number; tone: string; selected: boolean; focused: boolean };
export type V4ChartPointBtn = { series: string; axis: string; value: string; key: string; stateKey: string; label: string; detail: string; selected: boolean; focused: boolean };
export type V4ChartView = {
  block: string; kind: string; caption: string; axisDetail: string; active: boolean;
  bars: V4ChartBar[]; lines: V4ChartLine[]; dots: V4ChartDot[];
  points: V4ChartPointBtn[]; summaries: V4TextItem[]; annotations: V4TextItem[];
  selectedDetail: string; refIds: string[];
};
export type V4GraphNodeView = { group: string; id: string; stateKey: string; label: string; status: string; detail: string; x: number; y: number; selected: boolean; focused: boolean };
export type V4GraphEdgeView = { from: string; to: string; relation: string; key: string; d: string; summary: string };
export type V4GraphView = {
  block: string; layout: string; caption: string; active: boolean;
  nodes: V4GraphNodeView[]; edges: V4GraphEdgeView[];
  selectedDetail: string; refIds: string[];
};
export type V4SceneCueView = { target: string; focus: string[]; words: string; id: string; label: string; startFrame: number; summary: string; active: boolean };
export type V4SceneView = {
  block: string; caption: string; fps: number; durationFrames: number;
  frame: number; clockLabel: string; targetLabel: string; spokenText: string;
  activeCueId: string; prevFrame: number; nextFrame: number; resetFrame: number;
  hasPrev: boolean; hasNext: boolean; cues: V4SceneCueView[]; refIds: string[];
};
export type V4ViewOut = { charts: V4ChartView[]; graphs: V4GraphView[]; scenes: V4SceneView[]; activeBlocks: string[] };

const r1 = (n: number): number => Math.round(n * 10) / 10;

export function parseV4State(s: string): Record<string, string> {
  return Object.fromEntries(v4Entries(s));
}

function v4Entries(s: string): Map<string, string> {
  const out = new Map<string, string>();
  for (const part of s.split(';')) {
    const i = part.indexOf('=');
    if (i <= 0) continue;
    out.set(part.slice(0, i), part.slice(i + 1));
  }
  return out;
}

/** Active scene cue scenario param overrides (keyed `<target_block_id>/<param>`), applied only once the listener steps or sets `fr:<scene>` in state. */
export function sceneParamOverrides(blocks: TypedBlock[], stateStr: string): Record<string, number> {
  const stMap = v4Entries(stateStr);
  const out = new Map<string, number>();
  for (const b of blocks) {
    const s = b.scene;
    if (!s || s.cues.length === 0) continue;
    if (!stMap.has(`fr:${b.id}`)) continue;
    const rawFrame = stMap.get(`fr:${b.id}`);
    const frame = rawFrame !== undefined && Number.isFinite(Number(rawFrame)) ? Number(rawFrame) : s.cues[0].start_frame;
    const st = stateAt(s, frame);
    if (st.target_block_id === '') continue;
    const targetBlock = blocks.find((cand) => cand.scenario && (cand.id === st.target_block_id || cand.id === `v2-${st.target_block_id}`));
    const targetId = targetBlock ? targetBlock.id : st.target_block_id;
    for (const [name, val] of Object.entries(st.param_values)) {
      out.set(`${targetId}/${name}`, val);
    }
  }
  return Object.fromEntries(out);
}

export function v4View(blocks: TypedBlock[], stateStr: string): V4ViewOut {
  const stMap = v4Entries(stateStr);
  const activeBlockSet = new Set<string>();
  const focusByBlock = new Map<string, Set<string>>();
  const markFocus = (bid: string, fids: string[]): void => {
    if (bid === '') return;
    activeBlockSet.add(bid);
    let set = focusByBlock.get(bid);
    if (!set) { set = new Set<string>(); focusByBlock.set(bid, set); }
    for (const f of fids) set.add(f);
  };
  for (const b of blocks) {
    const s = b.scene;
    if (!s || s.cues.length === 0) continue;
    const rawFrame = stMap.get(`fr:${b.id}`);
    const resetFrame = s.cues[0]?.start_frame ?? 0;
    const frame = rawFrame !== undefined && Number.isFinite(Number(rawFrame)) ? Number(rawFrame) : resetFrame;
    const st = stateAt(s, frame);
    if (st.target_block_id === '') continue;
    markFocus(st.target_block_id, st.focus_ids);
    const matched = blocks.find((cand) => cand.id === st.target_block_id || cand.id === `v2-${st.target_block_id}`);
    if (matched && matched.id !== st.target_block_id) markFocus(matched.id, st.focus_ids);
  }
  const activeBlocks = [...activeBlockSet];
  const charts: V4ChartView[] = [];
  const graphs: V4GraphView[] = [];
  const scenes: V4SceneView[] = [];

  for (const b of blocks) {
    if (b.chart) {
      const c = b.chart;
      const isActive = activeBlockSet.has(b.id);
      const focusedIDs = focusByBlock.get(b.id) ?? new Set<string>();
      const xOrder: string[] = [];
      const seenX = new Set<string>();
      let minY = Infinity, maxY = -Infinity;
      for (const s of c.series) {
        for (const p of s.points) {
          if (!seenX.has(p.x)) { seenX.add(p.x); xOrder.push(p.x); }
          if (p.y < minY) minY = p.y;
          if (p.y > maxY) maxY = p.y;
        }
      }
      for (const a of c.annotations) if (!seenX.has(a.x)) { seenX.add(a.x); xOrder.push(a.x); }
      if (!Number.isFinite(minY)) { minY = 0; maxY = 1; }
      if (c.kind === 'bar' && minY > 0) minY = 0;
      if (maxY === minY) maxY = minY + 1;
      const W = 360, H = 160, padL = 24, padR = 14, padT = 14, padB = 22;
      const plotW = W - padL - padR, plotH = H - padT - padB;
      const xIndex = new Map(xOrder.map((x, i) => [x, i]));
      const bandW = plotW / Math.max(1, xOrder.length);
      const xAt = (x: string): number => {
        const i = xIndex.get(x) ?? 0;
        if (c.kind === 'bar') return padL + (i + 0.5) * bandW;
        return xOrder.length <= 1 ? padL + plotW / 2 : padL + (i / (xOrder.length - 1)) * plotW;
      };
      const yAt = (y: number): number => padT + plotH - ((y - minY) / (maxY - minY)) * plotH;
      const zeroY = yAt(Math.max(minY, Math.min(maxY, 0)));
      const groupW = bandW * 0.82;
      const barStep = groupW / Math.max(1, c.series.length);
      const barW = Math.max(2, Math.min(36, barStep * 0.85));
      const unit = c.y_unit ?? '';
      const fmtVal = (v: number): string => (unit === '' ? formatNumber(v) : `${formatNumber(v)}${unitSeparator(unit)}${unit}`);
      const selectedKey = stMap.get(`pt:${b.id}`) ?? '';
      let selectedDetail = 'Select a point to inspect its value.';
      const bars: V4ChartBar[] = [], lines: V4ChartLine[] = [], dots: V4ChartDot[] = [], points: V4ChartPointBtn[] = [], summaries: V4TextItem[] = [];

      c.series.forEach((s, si) => {
        const sFocused = focusedIDs.has(s.id);
        if (s.points.length > 0) {
          const first = s.points[0], last = s.points[s.points.length - 1];
          let lo = first.y, hi = first.y;
          for (const p of s.points) { if (p.y < lo) lo = p.y; if (p.y > hi) hi = p.y; }
          summaries.push({ key: `sum:${s.id}`, text: `${s.label}: ${fmtVal(first.y)} → ${fmtVal(last.y)} (min ${fmtVal(lo)}, max ${fmtVal(hi)})`, focused: sFocused });
        }
        const coords = s.points.map((p) => [r1(xAt(p.x)), r1(yAt(p.y))]);
        if ((c.kind === 'line' || c.kind === 'area') && coords.length > 0) {
          const d = coords.map(([x, y], i) => `${i === 0 ? 'M' : 'L'}${x} ${y}`).join(' ');
          lines.push({ key: `${b.id}:${s.id}`, d, tone: s.tone, focused: sFocused });
        }
        s.points.forEach((p, pi) => {
          const pkey = `${s.id}:${pi}`;
          const [cx, cy] = coords[+pi];
          const selected = selectedKey === pkey;
          const detail = `${p.label ?? `${s.label} · ${p.x}`}: ${fmtVal(p.y)}`;
          if (selected) selectedDetail = detail;
          if (c.kind === 'bar') {
            const bx = xAt(p.x) - groupW / 2 + si * barStep + (barStep - barW) / 2;
            const top = Math.min(cy, zeroY), bh = Math.max(1, Math.abs(zeroY - cy));
            bars.push({ key: pkey, x: r1(bx), y: r1(top), w: r1(barW), h: r1(bh), tone: s.tone, focused: sFocused });
          }
          dots.push({ key: pkey, x: r1(cx - 3), y: r1(cy - 3), tone: s.tone, selected, focused: sFocused });
          if (points.length < 24) points.push({ series: s.id, axis: String(p.x), value: fmtVal(p.y), key: pkey, stateKey: `pt:${b.id}`, label: `${p.x}: ${fmtVal(p.y)}`, detail, selected, focused: sFocused });
        });
      });
      const annotations: V4TextItem[] = c.annotations.map((a) => ({ key: `ann:${a.id}`, text: `Note at ${a.x}: ${a.label}`, focused: focusedIDs.has(a.id) }));
      const axisDetail = [c.x_label ? `x=${c.x_label}` : '', c.y_label ? `y=${c.y_label}` : '', unit].filter(Boolean).join(' · ');
      charts.push({ block: b.id, kind: c.kind, caption: c.caption, axisDetail, active: isActive, bars, lines, dots, points, summaries, annotations, selectedDetail, refIds: [...new Set(refsOfBlock(b).map((r) => r.source_entity_id))] });
    }
    if (b.graph) {
      const g = b.graph;
      const isActive = activeBlockSet.has(b.id);
      const focusedIDs = focusByBlock.get(b.id) ?? new Set<string>();
      const W = 360, H = 180, padX = 46, padY = 30;
      const usableW = W - padX * 2, usableH = H - padY * 2;
      const pos = new Map<string, [number, number]>();
      if (g.layout === 'radial') {
        const rad = Math.min(usableW, usableH) * 0.42;
        g.nodes.forEach((n, i) => {
          const ang = (Math.PI * 2 * i) / Math.max(1, g.nodes.length) - Math.PI / 2;
          pos.set(n.id, [r1(W / 2 + Math.cos(ang) * rad), r1(H / 2 + Math.sin(ang) * rad)]);
        });
      } else {
        const layer = new Map<string, number>(g.nodes.map((n) => [n.id, 0]));
        const ids = new Set(g.nodes.map((n) => n.id));
        for (let pass = 0; pass < g.nodes.length; pass++) {
          let moved = false;
          for (const e of g.edges) {
            if (!ids.has(e.from) || !ids.has(e.to)) continue;
            const cand = Math.min(g.nodes.length - 1, (layer.get(e.from) ?? 0) + 1);
            if (cand > (layer.get(e.to) ?? 0)) { layer.set(e.to, cand); moved = true; }
          }
          if (!moved) break;
        }
        const buckets = new Map<number, string[]>();
        for (const n of g.nodes) {
          const lv = layer.get(n.id) ?? 0;
          if (!buckets.has(lv)) buckets.set(lv, []);
          buckets.get(lv)!.push(n.id);
        }
        const levels = [...buckets.keys()].sort((a, b) => a - b);
        levels.forEach((lv, li) => {
          const grp = buckets.get(lv)!;
          grp.forEach((nid, gi) => {
            const a = levels.length <= 1 ? 0.5 : li / (levels.length - 1);
            const c2 = grp.length <= 1 ? 0.5 : gi / (grp.length - 1);
            if (g.layout === 'hierarchy') pos.set(nid, [r1(padX + c2 * usableW), r1(padY + a * usableH)]);
            else pos.set(nid, [r1(padX + a * usableW), r1(padY + c2 * usableH)]);
          });
        });
      }
      const selectedId = stMap.get(`nd:${b.id}`) ?? '';
      let selectedDetail = 'Select a node to inspect its status and detail.';
      const labelById = new Map(g.nodes.map((n) => [n.id, n.label]));
      const nodes: V4GraphNodeView[] = g.nodes.map((n) => {
        const [x, y] = pos.get(n.id) ?? [W / 2, H / 2];
        const detail = n.detail ? `${n.label} (${n.status}): ${n.detail}` : `${n.label} (${n.status})`;
        const selected = selectedId === n.id;
        if (selected) selectedDetail = detail;
        return { group: n.group ?? '', id: n.id, stateKey: `nd:${b.id}`, label: n.label, status: n.status, detail, x, y, selected, focused: focusedIDs.has(n.id) };
      });
      const edges: V4GraphEdgeView[] = g.edges.map((e, i) => {
        const p1 = pos.get(e.from) ?? [0, 0], p2 = pos.get(e.to) ?? [0, 0];
        return { from: e.from, to: e.to, relation: e.label || e.kind, key: `${e.from}-${e.to}-${i}`, d: `M${p1[0]} ${p1[1]} L${p2[0]} ${p2[1]}`, summary: `${labelById.get(e.from) ?? e.from} ${e.kind} ${labelById.get(e.to) ?? e.to}${e.label ? ` (${e.label})` : ''}` };
      });
      graphs.push({ block: b.id, layout: g.layout, caption: g.caption, active: isActive, nodes, edges, selectedDetail, refIds: [...new Set(refsOfBlock(b).map((r) => r.source_entity_id))] });
    }
    if (b.scene) {
      const s = b.scene;
      const rawFrame = stMap.get(`fr:${b.id}`);
      const resetFrame = s.cues[0]?.start_frame ?? 0;
      const frame = rawFrame !== undefined && Number.isFinite(Number(rawFrame)) ? Number(rawFrame) : resetFrame;
      const st = stateAt(s, frame);
      const idx = s.cues.findIndex((c) => c.id === st.active_cue_id);
      const hasPrev = idx > 0;
      const hasNext = idx >= 0 && idx < s.cues.length - 1;
      const prevFrame = hasPrev ? s.cues[idx - 1].start_frame : resetFrame;
      const nextFrame = hasNext ? s.cues[+(idx + 1)].start_frame : st.clamped_frame;
      const cues: V4SceneCueView[] = s.cues.map((c, i) => ({
        id: c.id, words: c.spoken_text, target: c.target_block_id, focus: c.focus_ids,
        label: `${i + 1}. ${formatNumber(c.start_frame / s.fps)}s`,
        startFrame: c.start_frame,
        summary: `[${formatNumber(c.start_frame / s.fps)}s-${formatNumber(c.end_frame / s.fps)}s] ${c.spoken_text}`,
        active: c.id === st.active_cue_id,
      }));
      const focusSummary = st.focus_ids.length > 0 ? ` (${st.focus_ids.join(', ')})` : '';
      scenes.push({
        block: b.id, caption: s.caption, fps: s.fps, durationFrames: s.duration_frames,
        frame: st.clamped_frame,
        clockLabel: `Frame ${st.clamped_frame}/${s.duration_frames} · ${formatNumber(st.clamped_frame / s.fps)}s`,
        targetLabel: st.target_block_id ? `Target: ${st.target_block_id}${focusSummary}` : 'Gap (no active cue)',
        spokenText: st.spoken_text || 'No active cue at this frame.',
        activeCueId: st.active_cue_id, prevFrame, nextFrame, resetFrame, hasPrev, hasNext, cues,
        refIds: [...new Set(refsOfBlock(b).map((r) => r.source_entity_id))],
      });
    }
  }
  return { charts, graphs, scenes, activeBlocks };
}
