// The web reader's drawing of a choir.texture_doc.v2 revision (K19 T4; the server's half is internal/texturedoc/v2*.go, the phone's is mobile/AutoradioLab/texture-v2.ts and texture-block-views.contract).
// Reading only: nothing here writes v2. A typed block is data the reader draws under the theme: this file turns it into escaped HTML with fixed class names, and nothing a model wrote is ever markup, a class, a style,
// a colour or a link. Every model string passes `esc` (text and attribute alike); the only attributes that carry a value carry a number this file formatted or a token from a closed list; a source's pill and popover are
// the existing `renderInlineSourceRef` (the host passes it in), so a citation here is the citation everywhere else; the one link, a clip's "Open source", is the source entity's own http(s) address, never a block's field.
// Ways it can fail (frontend/tests/texture-v2.test.mjs names each): a block kind this reader does not know, or a known kind whose fields are malformed, that is dropped instead of shown as its words; a claims row that is
// not `supported` reaching a public reader (D1: the public view removes the row, a ledger left with none, the derived refs only a visible row holds and the ids `changed` names that the public document does not show);
// a scenario computed by anything but the shared closed grammar (texture-v2-scenario.js, held to the server's doubles by the shared fixture), a value outside its param's range, an expression that runs unchecked; markup,
// a script, a handler, a style, a class or a javascript: link made out of a model string; the v1 prose subset changed by sitting beside typed blocks; two numberings of one source on one page.
import { checkScenario, evaluate, formatNumber } from './texture-v2-scenario.js';
import { stateAt } from './texture-v4-state.js';

export const TEXTURE_DOC_SCHEMA_V2 = 'choir.texture_doc.v2';
export const TEXTURE_DOC_SCHEMA_V4 = 'choir.texture_doc.v4';
export const BLOCK_KINDS = ['para', 'claims', 'matrix', 'timeline', 'scenario', 'clip', 'figure', 'transclusion', 'changed', 'frame', 'chart', 'graph', 'scene'];
const V4_ONLY_KINDS = new Set(['chart', 'graph', 'scene']);
const PROSE_KINDS = ['paragraph', 'heading', 'bullet_list', 'ordered_list', 'list_item', 'blockquote', 'code_block', 'horizontal_rule', 'embed'];
const VERDICTS = ['supported', 'partial', 'contested', 'unsupported'];
const STATUSES = ['reported', 'confirmed', 'forecast'];
const SPAN_KINDS = ['text', 'strong', 'emph', 'entity', 'quote', 'qty', 'ref'];
const CHART_KINDS = ['line', 'bar', 'area', 'scatter'];
const CHART_X_MODES = ['category', 'date', 'number'];
const TONES = ['primary', 'secondary', 'ok', 'warn', 'bad', 'neutral'];
const GRAPH_LAYOUTS = ['dag', 'hierarchy', 'radial', 'flow'];
const GRAPH_STATUSES = ['ok', 'warn', 'bad', 'pending', 'neutral'];
const GRAPH_EDGE_KINDS = ['flows', 'depends', 'cites', 'owns', 'measures'];

const isObj = (v) => typeof v === 'object' && v !== null && !Array.isArray(v);
const str = (v) => (typeof v === 'string' ? v : '');
const arr = (v) => (Array.isArray(v) ? v.filter(isObj) : []);
const strs = (v) => (Array.isArray(v) ? v.filter((x) => typeof x === 'string') : []);
const num = (v) => (typeof v === 'number' && Number.isFinite(v) ? v : undefined);
const trim = (s) => s.replace(/^[\s ]+|[\s ]+$/g, '');

/** HTML text and attribute escape: the only way a model string reaches the page. */
export function esc(value) {
  return String(value ?? '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}
/** A token for a `data-` attribute or a class suffix: letters, digits, `_` and `-`, nothing else. */
const token = (s) => String(s ?? '').replace(/[^A-Za-z0-9_-]/g, '').slice(0, 64);

const refOf = (v) => (isObj(v) && str(v.source_entity_id) !== '' ? { source_entity_id: str(v.source_entity_id), selector: Number.isInteger(v.selector) && v.selector >= 0 ? v.selector : undefined } : undefined);
const refs = (v) => (Array.isArray(v) ? v.map(refOf).filter(Boolean) : []);
const refKey = (r) => `${r.source_entity_id}#${r.selector ?? ''}`;

// ---------------------------------------------------------------------------------------------------------------- the public view (D1)

function blockSourceEntityIDs(b) {
  const ids = new Set();
  const addRef = (v) => { const r = refOf(v); if (r) ids.add(r.source_entity_id); };
  const addRefs = (v) => { for (const r of refs(v)) ids.add(r.source_entity_id); };
  const walkExpr = (v) => {
    if (!isObj(v)) return;
    addRef(v.ref);
    if (Array.isArray(v.args)) for (const a of v.args) walkExpr(a);
  };
  const walkProse = (n) => {
    if (!isObj(n)) return;
    if (n.type === 'source_ref' && isObj(n.attrs) && str(n.attrs.source_entity_id) !== '') ids.add(str(n.attrs.source_entity_id));
    if (Array.isArray(n.content)) for (const c of n.content) walkProse(c);
  };
  const type = str(b.type);
  if (PROSE_KINDS.includes(type)) { walkProse(b); return ids; }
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

function publicDerived(d, visible) {
  const same = visible.filter((v) => v.source_entity_id === d.source_entity_id);
  if (same.length === 0) return null;
  return same.some((v) => refKey(v) === refKey(d)) ? d : d.selector === undefined ? d : same[0];
}
const blockID = (b) => str(b.id) || (isObj(b.attrs) ? str(b.attrs.id) : '');

/** What a public reader may see of the document's top-level blocks, as internal/texturedoc/v2_project.go PublicViewV2 (and the phone's texture-v2.ts publicView): a claims row that is not `supported` is removed and a ledger
 *  left with no row goes; a ledger's derived_from keeps only refs its visible rows hold; scene visibility resolves to a fixed point and strips hidden-only sources from derived_from; graph target_block_id pointers to removed
 *  blocks are cleared; and a `changed` block keeps only the `added` and `reworded` ids the public document shows and no `retired` id. */
export function publicView(content) {
  const visibleBlockIDs = new Set();
  const hiddenSubIDs = new Map();
  const hiddenClaimSources = new Set();
  const visibleBlockSources = new Set();
  const keptClaims = new Map();
  content.forEach((b, i) => {
    const type = str(b.type);
    const id = blockID(b);
    if (type === 'claims') {
      const hidden = new Set();
      const rows = [];
      const visibleRefs = [];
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
        const derived = [];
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
  const hiddenClaimOnlySources = new Set();
  for (const id of hiddenClaimSources) if (!visibleBlockSources.has(id)) hiddenClaimOnlySources.add(id);

  const keptCharts = new Map();
  content.forEach((b, i) => {
    if (str(b.type) !== 'chart') return;
    const id = blockID(b);
    const keptChartRefs = [];
    for (const s of arr(b.series)) {
      const sr = refOf(s.ref);
      if (sr) keptChartRefs.push(sr);
      for (const p of arr(s.points)) {
        const pr = refOf(p.ref);
        if (pr) keptChartRefs.push(pr);
      }
    }
    const droppedAnnSources = new Set();
    const annotations = [];
    for (const a of arr(b.annotations)) {
      const ar = refOf(a.ref);
      if (ar && hiddenClaimOnlySources.has(ar.source_entity_id)) {
        droppedAnnSources.add(ar.source_entity_id);
        if (id !== '' && str(a.id) !== '') {
          let set = hiddenSubIDs.get(id);
          if (!set) { set = new Set(); hiddenSubIDs.set(id, set); }
          set.add(str(a.id));
        }
        continue;
      }
      annotations.push(a);
      if (ar) keptChartRefs.push(ar);
    }
    const origDerived = refs(b.derived_from);
    const derived = [];
    for (const d of origDerived) {
      const kept = publicDerived(d, keptChartRefs);
      if (kept) derived.push(kept);
      else if (!droppedAnnSources.has(d.source_entity_id) && !hiddenClaimOnlySources.has(d.source_entity_id)) derived.push(d);
    }
    if (origDerived.length > 0 && derived.length === 0) return;
    keptCharts.set(i, { ...b, annotations, derived_from: derived });
    if (id !== '') visibleBlockIDs.add(id);
  });

  const filterScene = (b) => {
    const cues = [];
    const keptCueRefs = [];
    const droppedCueSources = new Set();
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
    const derived = [];
    for (const d of origDerived) {
      const kept = publicDerived(d, keptCueRefs);
      if (kept) derived.push(kept);
      else if (!droppedCueSources.has(d.source_entity_id) && !hiddenClaimOnlySources.has(d.source_entity_id)) derived.push(d);
    }
    if (origDerived.length > 0 && derived.length === 0) return null;
    return { ...b, cues, derived_from: derived };
  };

  const visibleScenes = new Set();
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

  const out = [];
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
  const shown = new Set();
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
/** The v2 document's top-level blocks for an audience (`public` or `owner`). */
export const viewContent = (content, audience) => (audience === 'public' ? publicView(content) : content);

// ---------------------------------------------------------------------------------------------------------------- text

const TEXT_KEYS = new Set(['text', 'caption', 'alt', 'claim', 'label', 'value', 'quote', 'title', 'summary', 'description', 'note', 'headline', 'spoken_text', 'detail']);
/** The words a block of a kind this reader does not know (or a known kind it cannot draw) carries: every text-like string in it, in order, one line each. */
export function genericText(raw) {
  const lines = [];
  const walk = (v, key, depth) => {
    if (depth > 6) return;
    if (typeof v === 'string') { if (TEXT_KEYS.has(key) && trim(v) !== '') lines.push(trim(v)); return; }
    if (Array.isArray(v)) { for (const x of v) walk(x, key, depth + 1); return; }
    if (isObj(v)) for (const [k, x] of Object.entries(v)) walk(x, k, depth + 1);
  };
  if (isObj(raw)) for (const [k, x] of Object.entries(raw)) walk(x, k, 0);
  return lines.join('\n');
}

const unitSep = (u) => (/^[\p{L}\p{N}]/u.test(u) ? ' ' : '');
const withUnit = (value, unit) => `${value}${unit ? unitSep(unit) + unit : ''}`;
const pad2 = (n) => String(n).padStart(2, '0');
/** m:ss, or h:mm:ss from an hour on. */
export function clock(ms) {
  const total = Math.trunc(ms / 1000), h = Math.trunc(total / 3600), m = Math.trunc(total / 60) % 60, s = total % 60;
  return h > 0 ? `${h}:${pad2(m)}:${pad2(s)}` : `${Math.trunc(total / 60)}:${pad2(s)}`;
}

// ---------------------------------------------------------------------------------------------------------------- checks: a known kind with malformed fields is shown as its words

/** The refs of a raw block, in order of appearance. */
export function refsOfBlock(b) {
  const out = [];
  switch (str(b.type)) {
    case 'para': for (const s of arr(b.spans)) { const r = refOf(s.ref); if (r) out.push(r); } break;
    case 'claims': for (const r of arr(b.rows)) out.push(...refs(r.refs)); break;
    case 'matrix': for (const r of arr(b.rows)) for (const c of arr(r.cells)) { const x = refOf(c.ref); if (x) out.push(x); } break;
    case 'timeline': for (const e of arr(b.events)) out.push(...refs(e.refs)); break;
    case 'scenario': for (const p of arr(b.params)) { const x = refOf(p.ref); if (x) out.push(x); } break;
    case 'clip': { const x = refOf(b.source); if (x) out.push(x); break; }
    case 'figure': { const x = refOf(b.ref); if (x) out.push(x); break; }
    case 'transclusion': { const x = refOf(b.ref); if (x) out.push(x); break; }
    case 'chart': {
      for (const s of arr(b.series)) {
        const sr = refOf(s.ref); if (sr) out.push(sr);
        for (const p of arr(s.points)) { const pr = refOf(p.ref); if (pr) out.push(pr); }
      }
      for (const a of arr(b.annotations)) { const ar = refOf(a.ref); if (ar) out.push(ar); }
      if (out.length === 0) out.push(...refs(b.derived_from));
      break;
    }
    case 'graph': {
      for (const n of arr(b.nodes)) { const nr = refOf(n.ref); if (nr) out.push(nr); }
      if (out.length === 0) out.push(...refs(b.derived_from));
      break;
    }
    case 'scene': {
      for (const c of arr(b.cues)) out.push(...refs(c.refs));
      if (out.length === 0) out.push(...refs(b.derived_from));
      break;
    }
    default:
  }
  return out;
}

/** Null when the block is drawable as its kind, else the reason it is not. A scenario is checked by the closed grammar's own check, and computed at its defaults, before it is drawn. */
export function checkBlock(b, schema = TEXTURE_DOC_SCHEMA_V4) {
  const type = str(b.type);
  if (V4_ONLY_KINDS.has(type) && schema !== TEXTURE_DOC_SCHEMA_V4) return `kind ${type} requires ${TEXTURE_DOC_SCHEMA_V4}`;
  switch (type) {
    case 'para': {
      const spans = arr(b.spans);
      if (spans.length === 0) return 'a para has spans';
      for (const s of spans) {
        const kind = str(s.kind);
        if (!SPAN_KINDS.includes(kind)) return `span kind ${kind}`;
        if ((kind === 'quote' || kind === 'qty' || kind === 'ref') && !refOf(s.ref)) return `a ${kind} span needs a ref`;
        if (kind === 'qty' && num(s.value) === undefined) return 'a qty span needs a value';
      }
      return null;
    }
    case 'claims': {
      const rows = arr(b.rows);
      return rows.length > 0 && rows.every((r) => str(r.claim) !== '' && VERDICTS.includes(str(r.verdict))) ? null : 'claims rows';
    }
    case 'matrix': {
      const cols = arr(b.columns), rows = arr(b.rows);
      return cols.length > 0 && rows.length > 0 && rows.every((r) => arr(r.cells).length === cols.length) ? null : 'matrix shape';
    }
    case 'timeline': {
      const ev = arr(b.events);
      return ev.length > 0 && ev.every((e) => str(e.text) !== '' && str(e.at) !== '' && STATUSES.includes(str(e.status))) ? null : 'timeline events';
    }
    case 'scenario': {
      const why = checkScenario(b);
      if (why) return why;
      try { evaluate(b, Object.fromEntries(b.params.map((p) => [p.name, p.default]))); } catch (e) { return e.message; }
      return null;
    }
    case 'clip': {
      const s = num(b.start_ms), e = num(b.end_ms);
      return refOf(b.source) && s !== undefined && e !== undefined && s >= 0 && e > s ? null : 'clip range';
    }
    case 'figure': return refOf(b.ref) && str(b.alt) !== '' ? null : 'figure needs a ref and alt text';
    case 'transclusion': return refOf(b.ref) && trim(str(b.quote)) !== '' ? null : 'transclusion needs a ref and quote';
    case 'chart': {
      if (!CHART_KINDS.includes(str(b.kind)) || !CHART_X_MODES.includes(str(b.x_mode)) || trim(str(b.caption)) === '') return 'chart header';
      const series = arr(b.series);
      if (series.length === 0) return 'chart series';
      for (const s of series) {
        if (str(s.id) === '' || trim(str(s.label)) === '' || !TONES.includes(str(s.tone))) return 'chart series fields';
        const pts = arr(s.points);
        if (pts.length === 0 || pts.some((p) => str(p.x) === '' || num(p.y) === undefined)) return 'chart points';
      }
      for (const a of arr(b.annotations)) {
        if (str(a.id) === '' || str(a.x) === '' || trim(str(a.label)) === '' || !TONES.includes(str(a.tone))) return 'chart annotation';
      }
      return null;
    }
    case 'graph': {
      if (!GRAPH_LAYOUTS.includes(str(b.layout)) || trim(str(b.caption)) === '') return 'graph header';
      const nodes = arr(b.nodes);
      if (nodes.length === 0 || nodes.some((n) => str(n.id) === '' || trim(str(n.label)) === '' || !GRAPH_STATUSES.includes(str(n.status)))) return 'graph nodes';
      const ids = new Set(nodes.map((n) => str(n.id)));
      for (const e of arr(b.edges)) {
        if (!ids.has(str(e.from)) || !ids.has(str(e.to)) || !GRAPH_EDGE_KINDS.includes(str(e.kind))) return 'graph edge';
      }
      return null;
    }
    case 'scene': {
      const fps = num(b.fps), dur = num(b.duration_frames);
      if (trim(str(b.caption)) === '' || !Number.isInteger(fps) || fps < 1 || !Number.isInteger(dur) || dur < 1) return 'scene header';
      const cues = arr(b.cues);
      if (cues.length === 0) return 'scene cues';
      for (const c of cues) {
        const sf = num(c.start_frame), ef = num(c.end_frame);
        if (str(c.id) === '' || !Number.isInteger(sf) || !Number.isInteger(ef) || sf < 0 || sf >= ef || ef > dur || str(c.target_block_id) === '' || trim(str(c.spoken_text)) === '') return 'scene cue';
      }
      return null;
    }
    case 'changed': return null;
    case 'frame': return str(b.text) !== '' ? null : 'frame text';
    default: return `kind ${type}`;
  }
}

// ---------------------------------------------------------------------------------------------------------------- scenarios

/** A nice step for a param: the largest of 1, 2 or 5 times a power of ten that gives at least ten steps across the range. */
export function stepOf(min, max) {
  const raw = (max - min) / 20;
  if (!(raw > 0) || !Number.isFinite(raw)) return 1;
  const p = Math.pow(10, Math.floor(Math.log10(raw)));
  const f = raw / p;
  return (f >= 5 ? 5 : f >= 2 ? 2 : 1) * p;
}
const clamp = (v, lo, hi) => (v < lo ? lo : v > hi ? hi : v);

/** The outputs of a checked scenario for chosen values (held in each param's range), as numbers and the server's text for each: `{ok, text}` per output. */
export function scenarioOutputs(s, chosen) {
  const values = {};
  for (const p of s.params) {
    const want = Object.prototype.hasOwnProperty.call(chosen, p.name) ? Number(chosen[p.name]) : p.default;
    values[p.name] = clamp(Number.isFinite(want) ? want : p.default, p.min, p.max);
  }
  const defaults = Object.fromEntries(s.params.map((p) => [p.name, p.default]));
  return s.outputs.map((o, i) => {
    const one = { ...s, outputs: [o] };
    try {
      const now = evaluate(one, values)[0], was = evaluate(one, defaults)[0];
      return { name: o.name, unit: o.unit, ok: true, now, was, text: formatNumber(now), wasText: formatNumber(was), index: i };
    } catch (e) {
      return { name: o.name, unit: o.unit, ok: false, now: 0, was: 0, text: '', wasText: '', error: e.message, index: i };
    }
  });
}
const barPct = (v, a, b) => {
  const peak = Math.max(Math.abs(a), Math.abs(b));
  return peak === 0 ? 0 : Math.round((Math.abs(v) / peak) * 1000) / 10;
};

/** The registry the page's delegated handler reads: nothing about a scenario is carried in the DOM but a key, and the key is made of a token and a hash of the scenario, so a copy of the same scenario is the same entry. */
const registry = new Map();
const sceneRegistry = new Map();
const REGISTRY_MAX = 200;
function hashOf(s) {
  let h = 5381;
  for (let i = 0; i < s.length; i++) h = ((h << 5) + h + s.charCodeAt(i)) | 0;
  return (h >>> 0).toString(36);
}
function registerIn(map, prefix, block) {
  const key = `${prefix}-${token(block.id) || 'x'}-${hashOf(JSON.stringify(block))}`;
  map.delete(key);
  map.set(key, block);
  while (map.size > REGISTRY_MAX) map.delete(map.keys().next().value);
  return key;
}
function register(block) { return registerIn(registry, 'v2s', block); }
function registerScene(block) { return registerIn(sceneRegistry, 'v4sc', block); }
export const registeredScenarioCount = () => registry.size;

// ---------------------------------------------------------------------------------------------------------------- the blocks as HTML

/** A host's way to draw a source's marker (the existing numbered pill and popover); the default is a plain numbered mark. */
function defaultRef(entityID, ordered, entityIDOf) {
  const n = ordered.findIndex((e) => entityIDOf(e) === entityID) + 1;
  return `<span class="v2-ref">${n > 0 ? n : esc('source')}</span>`;
}

function makeContext(content, sourceEntities, opts) {
  const entityIDOf = opts.sourceEntityID || ((e) => String(e?.entity_id || e?.source_entity_id || e?.entity?.entity_id || e?.entity?.source_entity_id || '').trim());
  // The entities in the order the document first cites them (the v1 renderer's own rule, so a source has one number on a page), the rest after.
  const ordered = [];
  const seen = new Set();
  for (const b of content) {
    for (const r of str(b.type) === 'para' || BLOCK_KINDS.includes(str(b.type)) ? refsOfBlock(b) : proseRefs(b)) {
      const entity = sourceEntities.find((e) => entityIDOf(e) === r.source_entity_id);
      if (entity && !seen.has(entity)) { seen.add(entity); ordered.push(entity); }
    }
  }
  const all = [...ordered, ...sourceEntities.filter((e) => !seen.has(e))];
  const renderRef = opts.renderRef || ((id, list) => defaultRef(id, list, entityIDOf));
  return { all, renderRef: (id) => renderRef(id, all), entityIDOf, entities: sourceEntities };
}
function proseRefs(node) {
  const out = [];
  const visit = (n) => {
    if (!isObj(n)) return;
    if (n.type === 'source_ref') { const id = str(isObj(n.attrs) ? n.attrs.source_entity_id : '').trim(); if (id) out.push({ source_entity_id: id }); }
    for (const c of Array.isArray(n.content) ? n.content : []) visit(c);
  };
  visit(node);
  return out;
}

const markers = (ctx, list) => {
  const seen = new Set();
  const out = [];
  for (const r of list) { if (r && !seen.has(r.source_entity_id)) { seen.add(r.source_entity_id); out.push(ctx.renderRef(r.source_entity_id)); } }
  return out.length === 0 ? '' : `<span class="v2-refs">${out.join('')}</span>`;
};
const label = (name, detail = '') => `<div class="v2-label"><span class="v2-kind">${esc(name)}</span>${detail ? `<span class="v2-detail">${esc(detail)}</span>` : ''}</div>`;

function renderPara(b, ctx) {
  let html = '';
  let previous = '';
  const cite = (r) => {
    if (r.source_entity_id === previous) return;                                    // adjacent citations of one source read as one marker
    previous = r.source_entity_id;
    html += ctx.renderRef(r.source_entity_id);
  };
  for (const s of arr(b.spans)) {
    const kind = str(s.kind);
    const text = str(s.text);
    if (kind === 'text') html += esc(text);
    else if (kind === 'strong') html += `<strong>${esc(text)}</strong>`;
    else if (kind === 'emph') html += `<em>${esc(text)}</em>`;
    else if (kind === 'entity') html += `<span class="v2-entity">${esc(text)}</span>`;
    else if (kind === 'quote') html += `<q class="v2-quote">${esc(text)}</q>`;
    else if (kind === 'qty') {
      const asOf = str(s.as_of);
      html += `<span class="v2-num"${asOf ? ` title="${esc(`as of ${asOf}`)}"` : ''}>${esc(withUnit(formatNumber(num(s.value) ?? 0), str(s.unit)))}</span>`;
    }
    if (trim(kind === 'qty' ? 'x' : text) !== '') previous = '';                    // words (or a quantity) between two citations make them two markers
    if (kind === 'quote' || kind === 'qty' || kind === 'ref') { const r = refOf(s.ref); if (r) cite(r); }
  }
  return `<p class="v2-para" data-v2-kind="para">${html}</p>`;
}

const verdictLabel = (v) => (v === 'supported' ? 'Supported' : v === 'partial' ? 'Partial' : v === 'contested' ? 'Contested' : 'Unsupported');

function renderClaims(b, ctx, audience) {
  const rows = arr(b.rows);
  const hiddenFromPublic = audience === 'owner' && rows.some((r) => str(r.verdict) !== 'supported');
  const items = rows.map((r) => {
    const verdict = VERDICTS.includes(str(r.verdict)) ? str(r.verdict) : 'unsupported';
    const status = audience === 'owner' || verdict !== 'supported' ? `<span class="v2-verdict" data-verdict="${verdict}">${esc(verdictLabel(verdict))}</span>` : `<span class="v2-verdict" data-verdict="supported">${esc('Supported')}</span>`;
    return `<li class="v2-claim" data-verdict="${verdict}"><span class="v2-claim-text">${esc(r.claim)}</span><span class="v2-claim-meta">${status}<span class="v2-detail">${esc(`as of ${str(r.as_of)}`)}</span>${markers(ctx, refs(r.refs))}</span></li>`;
  }).join('');
  const note = hiddenFromPublic ? `<p class="v2-note">${esc('Only you see the rows that are not supported, until they are resolved. Readers of the published story do not.')}</p>` : '';
  return `<section class="v2-block v2-claims" data-v2-kind="claims">${label('Claims', String(rows.length))}<ol class="v2-claim-list">${items}</ol>${note}</section>`;
}

function renderMatrix(b, ctx) {
  const cols = arr(b.columns).map((c) => ({ label: str(c.label), numeric: c.numeric === true }));
  const head = cols.map((c) => `<th scope="col"${c.numeric ? ' class="v2-numeric"' : ''}>${esc(c.label)}</th>`).join('');
  const body = arr(b.rows).map((r) => `<tr>${arr(r.cells).map((c, i) => {
    const unit = str(c.unit), asOf = str(c.as_of), ref = refOf(c.ref);
    return `<td${cols[i]?.numeric ? ' class="v2-numeric"' : ''}><span class="v2-cell">${esc(withUnit(str(c.value), unit))}</span>${asOf ? `<span class="v2-detail">${esc(`as of ${asOf}`)}</span>` : ''}${ref ? markers(ctx, [ref]) : ''}</td>`;
  }).join('')}</tr>`).join('');
  const caption = str(b.caption) ? `<caption>${esc(b.caption)}</caption>` : '';
  return `<section class="v2-block v2-matrix" data-v2-kind="matrix">${label('Comparison')}<table class="v2-table">${caption}<thead><tr>${head}</tr></thead><tbody>${body}</tbody></table></section>`;
}

function renderTimeline(b, ctx) {
  const items = arr(b.events).map((e) => {
    const status = STATUSES.includes(str(e.status)) ? str(e.status) : 'reported';
    const by = str(e.resolves_by);
    const badge = status === 'confirmed' ? 'Confirmed' : status === 'forecast' ? (by ? `Forecast · resolves by ${by}` : 'Forecast') : 'Reported';
    return `<li class="v2-event" data-status="${status}"><span class="v2-at">${esc(e.at)}</span><span class="v2-event-text">${esc(e.text)}</span><span class="v2-event-meta"><span class="v2-status" data-status="${status}">${esc(badge)}</span>${markers(ctx, refs(e.refs))}</span></li>`;
  }).join('');
  return `<section class="v2-block v2-timeline" data-v2-kind="timeline">${label('Timeline')}<ol class="v2-event-list">${items}</ol></section>`;
}

function renderScenario(b, ctx) {
  const key = register(b);
  const params = b.params;
  const controls = params.map((p, i) => {
    const step = stepOf(p.min, p.max);
    const state = p.assumption === true ? 'Assumption' : 'Sourced input';
    const ref = refOf(p.ref);
    return `<div class="v2-param" data-v2-param-row="${i}"><label class="v2-param-label"><span class="v2-param-name">${esc(p.name.replace(/_/g, ' '))}</span><span class="v2-detail" data-assumption="${p.assumption === true ? 'true' : 'false'}">${esc(state)}</span></label>`
      + `<span class="v2-stepper"><button type="button" class="v2-step" data-v2-step="-1" data-v2-index="${i}" aria-label="${esc(`Decrease ${p.name.replace(/_/g, ' ')}`)}">−</button>`
      + `<input class="v2-range" type="range" data-v2-param="${i}" min="${p.min}" max="${p.max}" step="${step}" value="${p.default}" aria-label="${esc(p.name.replace(/_/g, ' '))}">`
      + `<button type="button" class="v2-step" data-v2-step="1" data-v2-index="${i}" aria-label="${esc(`Increase ${p.name.replace(/_/g, ' ')}`)}">+</button></span>`
      + `<output class="v2-value" data-v2-value="${i}">${esc(withUnit(formatNumber(p.default), p.unit))}</output>`
      + `<span class="v2-detail">${esc(`from ${formatNumber(p.min)} to ${formatNumber(p.max)}`)}</span>${ref ? markers(ctx, [ref]) : ''}</div>`;
  }).join('');
  const outs = scenarioOutputs(b, {});
  const outputs = outs.map((o) => `<div class="v2-output" data-v2-output-row="${o.index}"><span class="v2-output-name">${esc(o.name.replace(/_/g, ' '))}</span>`
    + `<output class="v2-output-value" data-v2-output="${o.index}">${esc(o.ok ? withUnit(o.text, o.unit) : 'Cannot be computed here')}</output>`
    + `<svg class="v2-bars" viewBox="0 0 100 9" preserveAspectRatio="none" aria-hidden="true" focusable="false"><rect class="v2-bar-now" data-v2-bar="now" x="0" y="0" width="${barPct(o.now, o.now, o.was)}" height="4"></rect><rect class="v2-bar-was" x="0" y="5" width="${barPct(o.was, o.now, o.was)}" height="4"></rect></svg>`
    + `<span class="v2-detail" data-v2-was="${o.index}">${esc(`Default ${o.wasText}`)}</span></div>`).join('');
  return `<section class="v2-block v2-scenario" data-v2-kind="scenario" data-v2-scenario="${esc(key)}">${label('Scenario', `as of ${str(b.as_of)}`)}<p class="v2-caption">${esc(b.caption)}</p>${controls}<div class="v2-outputs">${outputs}</div>`
    + `<button type="button" class="v2-reset" data-v2-reset hidden>${esc('Reset to defaults')}</button></section>`;
}

/** A source's own address, for the one link a block draws: http(s) only, no whitespace/control chars or credentials, from the source entity's record, never from a block. */
function entityURL(ctx, id) {
  const entity = ctx.entities.find((e) => ctx.entityIDOf(e) === id);
  const record = isObj(entity?.entity) ? entity.entity : entity;
  const uri = str(record?.target?.uri);
  if (uri === '' || /[\s\u0000-\u001f\u007f]/.test(uri)) return '';
  try {
    const u = new URL(uri);
    if (u.protocol !== 'https:' && u.protocol !== 'http:') return '';
    if (u.username !== '' || u.password !== '') return '';
    return u.href;
  } catch { return ''; }
}
function entityTitle(ctx, id) {
  const entity = ctx.entities.find((e) => ctx.entityIDOf(e) === id);
  const record = isObj(entity?.entity) ? entity.entity : entity;
  return str(record?.display?.title) || str(record?.display?.label) || '';
}

function renderClip(b, ctx) {
  const source = refOf(b.source);
  const url = entityURL(ctx, source.source_entity_id);
  const title = entityTitle(ctx, source.source_entity_id);
  const range = `${clock(num(b.start_ms))}–${clock(num(b.end_ms))}`;
  return `<figure class="v2-block v2-clip" data-v2-kind="clip">${label('Clip', range)}<figcaption class="v2-clip-caption">${esc(b.caption)}</figcaption>`
    + `<div class="v2-clip-source">${title ? `<span class="v2-detail">${esc(title)}</span>` : ''}${url ? `<a class="v2-open" href="${esc(url)}" target="_blank" rel="noopener noreferrer">${esc('Open source')}</a>` : ''}${markers(ctx, [source])}</div></figure>`;
}

// A figure's picture is a corpus image: the id the research desk's choir.EntityVisual returns for a rights-checked Wikimedia picture, `img-` and the 64 lowercase hex digits of the original's SHA-256. The lock validates
// `image` as a digest or a Files path, and an `img-<hex>` id is one of the latter, so the id rides in `image` with no schema change. Anything else (a Files path, a `sha256:` digest, a URL, any other string) is not a picture
// this reader fetches: the figure is its plate. The address is built here from the checked id (the page's own origin, the platform's image route); no block names a host, a path or a query.
const CORPUS_IMAGE_ID = /^img-[0-9a-f]{64}$/;
export const corpusImageId = (v) => (typeof v === 'string' && CORPUS_IMAGE_ID.test(v) ? v : '');
export const corpusImageURL = (id) => (corpusImageId(id) !== '' ? `/api/platform/images/${id}/web` : '');

function figureCredit(b, ctx) {
  const ref = refOf(b.ref);
  if (!ref) return '';
  let host = '';
  try { host = new URL(entityURL(ctx, ref.source_entity_id)).hostname; } catch { host = ''; }
  const line = [entityTitle(ctx, ref.source_entity_id), host].filter((x) => x !== '').join(' · ');
  return line === '' ? '' : `<p class="v2-alt v2-credit">${esc(`Source: ${line}`)}</p>`;
}

function renderFigure(b, ctx) {
  const plate = '<svg class="v2-plate" viewBox="0 0 100 40" preserveAspectRatio="none" aria-hidden="true" focusable="false"><path class="v2-plate-corner" d="M4 8 L4 4 L8 4 M92 4 L96 4 L96 8 M96 32 L96 36 L92 36 M8 36 L4 36 L4 32" fill="none"></path><path class="v2-plate-base" d="M14 30 L86 30" fill="none"></path><rect class="v2-plate-a" x="20" y="18" width="8" height="12"></rect><rect class="v2-plate-b" x="34" y="12" width="8" height="18"></rect><rect class="v2-plate-c" x="48" y="22" width="8" height="8"></rect><rect class="v2-plate-a" x="62" y="8" width="8" height="22"></rect></svg>';
  // A picture is drawn only with its credit: the caption states it, and the source it came from is the figure's own ref. The plate is always drawn and the picture lies over it, so a picture that does not
  // load (an id the corpus does not hold, a withdrawn picture, no network) is the plate: hydrateTextureV2 hides a picture whose load fails.
  const id = corpusImageId(b.image);
  const shown = id !== '' && trim(str(b.caption)) !== '';
  const hero = shown && b.hero === true;
  const frame = shown ? `<div class="v2-photo-frame">${plate}<img class="v2-photo" src="${esc(corpusImageURL(id))}" alt="" loading="lazy" decoding="async" referrerpolicy="no-referrer"></div>` : plate;
  const credit = shown ? figureCredit(b, ctx) : '';
  return `<figure class="v2-block v2-figure${hero ? ' v2-figure-hero' : ''}" data-v2-kind="figure"${hero ? ' data-v2-hero="true"' : ''}>${label('Figure')}${frame}<figcaption class="v2-caption">${esc(b.caption)}</figcaption><p class="v2-alt">${esc(b.alt)}</p>${credit}${markers(ctx, [refOf(b.ref)])}</figure>`;
}

function renderTransclusion(b, ctx) {
  const ref = refOf(b.ref);
  const cap = trim(str(b.caption));
  const caption = cap ? `<figcaption class="v2-transclusion-caption">${esc(cap)}</figcaption>` : '';
  return `<figure class="v2-block v2-transclusion" data-v2-kind="transclusion">${label('Excerpt')}<p class="v2-transclusion-quote"><q class="v2-quote">${esc(b.quote)}</q>${markers(ctx, [ref])}</p>${caption}</figure>`;
}

function renderChanged(b) {
  const lines = [['Added', strs(b.added)], ['Reworded', strs(b.reworded)], ['Retired', strs(b.retired)]].filter(([, ids]) => ids.length > 0)
    .map(([name, ids]) => `<div class="v2-changed-line"><span class="v2-changed-name">${esc(`${name} ${ids.length}`)}</span><span class="v2-detail">${esc(ids.join(', '))}</span></div>`).join('');
  return `<aside class="v2-block v2-changed" data-v2-kind="changed">${label('What changed', `since ${str(b.since)}`)}${lines || `<p class="v2-note">${esc('Nothing changed.')}</p>`}</aside>`;
}

function renderFrame(b) {
  const during = str(b.from) || str(b.to) ? `${str(b.from)} – ${str(b.to)}` : '';
  return `<section class="v2-block v2-frame" data-v2-kind="frame">${label('Framing', during)}<p class="v2-frame-text">${esc(b.text)}</p></section>`;
}

// ---------------------------------------------------------------------------------------------------------------- v4 visualizations (chart, graph, scene)

const toneToken = (t) => (TONES.includes(str(t)) ? str(t) : 'neutral');
const graphStatusToken = (s) => (GRAPH_STATUSES.includes(str(s)) ? str(s) : 'neutral');
const graphEdgeToken = (k) => (GRAPH_EDGE_KINDS.includes(str(k)) ? str(k) : 'flows');
const r1 = (n) => Math.round(n * 10) / 10;

function renderChart(b, ctx) {
  const series = arr(b.series);
  const annotations = arr(b.annotations);
  const xOrder = [];
  const seenX = new Set();
  let minY = Infinity, maxY = -Infinity;
  for (const s of series) {
    for (const p of arr(s.points)) {
      const x = str(p.x);
      if (!seenX.has(x)) { seenX.add(x); xOrder.push(x); }
      const y = num(p.y) ?? 0;
      if (y < minY) minY = y;
      if (y > maxY) maxY = y;
    }
  }
  for (const a of annotations) {
    const x = str(a.x);
    if (!seenX.has(x)) { seenX.add(x); xOrder.push(x); }
  }
  if (!Number.isFinite(minY)) { minY = 0; maxY = 1; }
  if (str(b.kind) === 'bar' && minY > 0) minY = 0;
  if (maxY === minY) maxY = minY + 1;
  const W = 360, H = 160, padL = 28, padR = 14, padT = 14, padB = 22;
  const plotW = W - padL - padR, plotH = H - padT - padB;
  const xIndex = new Map(xOrder.map((x, i) => [x, i]));
  const kind = str(b.kind);
  const xCount = Math.max(1, xOrder.length);
  const bandW = plotW / xCount;
  const xAt = (x) => {
    const i = xIndex.get(x) ?? 0;
    if (kind === 'bar') return padL + (i + 0.5) * bandW;
    return xOrder.length <= 1 ? padL + plotW / 2 : padL + (i / (xOrder.length - 1)) * plotW;
  };
  const yAt = (y) => padT + plotH - ((y - minY) / (maxY - minY)) * plotH;
  const zeroY = yAt(Math.max(minY, Math.min(maxY, 0)));

  let svgBody = `<line class="v4-axis" x1="${padL}" y1="${padT}" x2="${padL}" y2="${padT + plotH}"></line>`
    + `<line class="v4-axis" x1="${padL}" y1="${padT + plotH}" x2="${padL + plotW}" y2="${padT + plotH}"></line>`;
  for (const a of annotations) {
    const ax = r1(xAt(str(a.x)));
    svgBody += `<line class="v4-annotation-line v4-tone-${toneToken(a.tone)}" data-v4-focus-id="${esc(str(a.id))}" x1="${ax}" y1="${padT}" x2="${ax}" y2="${padT + plotH}"></line>`;
  }

  const chips = [];
  const unit = str(b.y_unit);
  const groupW = bandW * 0.82;
  const barStep = groupW / Math.max(1, series.length);
  const barW = Math.max(2, Math.min(36, barStep * 0.85));
  const seriesSummaries = [];
  series.forEach((s, si) => {
    const tone = toneToken(s.tone);
    const pts = arr(s.points);
    const coords = pts.map((p) => [r1(xAt(str(p.x))), r1(yAt(num(p.y) ?? 0))]);
    if (pts.length > 0) {
      const first = pts[0], last = pts[pts.length - 1];
      let sMin = num(first.y) ?? 0, sMax = sMin;
      for (const p of pts) { const yv = num(p.y) ?? 0; if (yv < sMin) sMin = yv; if (yv > sMax) sMax = yv; }
      seriesSummaries.push(`<li class="v2-detail v4-tone-${tone}" data-v4-focus-id="${esc(str(s.id))}">${esc(`${str(s.label)}: first=${str(first.x)}:${withUnit(formatNumber(num(first.y) ?? 0), unit)}, min=${withUnit(formatNumber(sMin), unit)}, max=${withUnit(formatNumber(sMax), unit)}, last=${str(last.x)}:${withUnit(formatNumber(num(last.y) ?? 0), unit)}`)}</li>`);
    }
    if (kind === 'bar') {
      pts.forEach((p) => {
        const yv = num(p.y) ?? 0;
        const bx = xAt(str(p.x)) - groupW / 2 + si * barStep + (barStep - barW) / 2;
        const py = yAt(yv);
        const barTop = Math.min(py, zeroY), bh = Math.max(1, Math.abs(zeroY - py));
        svgBody += `<rect class="v4-bar v4-tone-${tone}" data-v4-focus-id="${esc(str(s.id))}" x="${r1(bx)}" y="${r1(barTop)}" width="${r1(barW)}" height="${r1(bh)}"></rect>`;
      });
    } else if (kind === 'line' || kind === 'area') {
      const linePts = coords.map(([x, y]) => `${x},${y}`).join(' ');
      if (kind === 'area' && coords.length > 0) {
        const firstX = coords[0][0], lastX = coords[coords.length - 1][0];
        svgBody += `<polygon class="v4-area v4-tone-${tone}" data-v4-focus-id="${esc(str(s.id))}" points="${firstX},${r1(zeroY)} ${linePts} ${lastX},${r1(zeroY)}"></polygon>`;
      }
      svgBody += `<polyline class="v4-line v4-tone-${tone}" data-v4-focus-id="${esc(str(s.id))}" points="${linePts}"></polyline>`;
    }
    pts.forEach((p, pi) => {
      const [cx, cy] = coords[pi];
      const yv = num(p.y) ?? 0;
      const valText = withUnit(formatNumber(yv), unit);
      const ptLabel = str(p.label) || `${str(s.label)} · ${str(p.x)}`;
      const ptDetail = `${ptLabel}: ${valText}`;
      const ptKey = `${str(s.id)}:${pi}`;
      svgBody += `<circle class="v4-dot v4-tone-${tone}" data-v4-focus-id="${esc(str(s.id))}" cx="${cx}" cy="${cy}" r="3.2"></circle>`;
      if (chips.length < 24) {
        chips.push(`<button type="button" class="v4-chip" data-v4-chart-point="${esc(ptKey)}" data-v4-focus-id="${esc(str(s.id))}" data-v4-detail="${esc(ptDetail)}">${esc(`${str(p.x)}: ${valText}`)}</button>`);
      }
    });
  });

  const annRows = annotations.map((a) => `<span class="v4-tag v4-tone-${toneToken(a.tone)}" data-v4-focus-id="${esc(str(a.id))}">${esc(`Note at ${str(a.x)}: ${str(a.label)}`)}</span>`).join('');
  const axisDetail = [str(b.x_label) ? `x=${str(b.x_label)}` : '', str(b.y_label) ? `y=${str(b.y_label)}` : '', unit].filter(Boolean).join(' · ');
  const chartRefs = refsOfBlock(b);
  return `<figure class="v2-block v4-chart" data-v2-kind="chart" data-v4-block="${esc(str(b.id))}">`
    + `${label(`Chart (${kind})`, axisDetail)}`
    + `<figcaption class="v2-caption">${esc(b.caption)}</figcaption>`
    + `<svg class="v4-svg" viewBox="0 0 ${W} ${H}" preserveAspectRatio="xMidYMid meet" aria-hidden="true" focusable="false">${svgBody}</svg>`
    + (seriesSummaries.length ? `<ul class="v4-edge-list">${seriesSummaries.join('')}</ul>` : '')
    + (annRows ? `<div class="v4-tags">${annRows}</div>` : '')
    + `<div class="v4-chips">${chips.join('')}</div>`
    + `<output class="v4-readout" data-v4-chart-readout>${esc('Select a point to inspect its value.')}</output>`
    + `${markers(ctx, chartRefs)}</figure>`;
}

function layoutGraphNodes(layout, nodes, edges, W, H) {
  const padX = 46, padY = 30;
  const usableW = W - padX * 2, usableH = H - padY * 2;
  const pos = new Map();
  if (layout === 'radial') {
    const cx = W / 2, cy = H / 2;
    const rad = Math.min(usableW, usableH) * 0.42;
    nodes.forEach((n, i) => {
      const ang = (Math.PI * 2 * i) / Math.max(1, nodes.length) - Math.PI / 2;
      pos.set(str(n.id), [r1(cx + Math.cos(ang) * rad), r1(cy + Math.sin(ang) * rad)]);
    });
    return pos;
  }
  const layer = new Map(nodes.map((n) => [str(n.id), 0]));
  const ids = new Set(nodes.map((n) => str(n.id)));
  for (let pass = 0; pass < nodes.length; pass++) {
    let changed = false;
    for (const e of edges) {
      const f = str(e.from), t = str(e.to);
      if (!ids.has(f) || !ids.has(t)) continue;
      const cand = Math.min(nodes.length - 1, (layer.get(f) ?? 0) + 1);
      if (cand > (layer.get(t) ?? 0)) { layer.set(t, cand); changed = true; }
    }
    if (!changed) break;
  }
  const buckets = new Map();
  for (const n of nodes) {
    const lv = layer.get(str(n.id)) ?? 0;
    if (!buckets.has(lv)) buckets.set(lv, []);
    buckets.get(lv).push(str(n.id));
  }
  const levels = [...buckets.keys()].sort((a, b) => a - b);
  levels.forEach((lv, li) => {
    const group = buckets.get(lv);
    group.forEach((nid, gi) => {
      const a = levels.length <= 1 ? 0.5 : li / (levels.length - 1);
      const b = group.length <= 1 ? 0.5 : gi / (group.length - 1);
      if (layout === 'hierarchy') pos.set(nid, [r1(padX + b * usableW), r1(padY + a * usableH)]);
      else pos.set(nid, [r1(padX + a * usableW), r1(padY + b * usableH)]);
    });
  });
  return pos;
}

function renderGraph(b, ctx) {
  const nodes = arr(b.nodes);
  const edges = arr(b.edges);
  const layout = GRAPH_LAYOUTS.includes(str(b.layout)) ? str(b.layout) : 'dag';
  const W = 360, H = 180;
  const pos = layoutGraphNodes(layout, nodes, edges, W, H);
  const labelById = new Map(nodes.map((n) => [str(n.id), str(n.label)]));
  let svgBody = '';
  for (const e of edges) {
    const p1 = pos.get(str(e.from)), p2 = pos.get(str(e.to));
    if (!p1 || !p2) continue;
    svgBody += `<line class="v4-edge v4-edge-${graphEdgeToken(e.kind)}" x1="${p1[0]}" y1="${p1[1]}" x2="${p2[0]}" y2="${p2[1]}"></line>`;
  }
  for (const n of nodes) {
    const p = pos.get(str(n.id));
    if (!p) continue;
    svgBody += `<rect class="v4-node-shape v4-status-${graphStatusToken(n.status)}" data-v4-focus-id="${esc(str(n.id))}" x="${r1(p[0] - 18)}" y="${r1(p[1] - 10)}" width="36" height="20"></rect>`;
  }
  const nodeBtns = nodes.map((n) => {
    const status = graphStatusToken(n.status);
    const detail = str(n.detail) ? `${str(n.label)} (${status}): ${str(n.detail)}` : `${str(n.label)} (${status})`;
    return `<button type="button" class="v4-chip v4-node-btn v4-status-${status}" data-v4-graph-node="${esc(str(n.id))}" data-v4-focus-id="${esc(str(n.id))}" data-v4-detail="${esc(detail)}">${esc(`${str(n.label)} · ${status}`)}</button>`;
  }).join('');
  const nodeDetails = nodes.map((n) => `<li class="v2-detail" data-v4-focus-id="${esc(str(n.id))}">${esc(`${str(n.label)} (${graphStatusToken(n.status)})${str(n.detail) ? `: ${str(n.detail)}` : ''}`)}</li>`).join('');
  const edgeItems = edges.map((e) => `<li class="v2-detail">${esc(`${labelById.get(str(e.from)) || str(e.from)} ${graphEdgeToken(e.kind)} ${labelById.get(str(e.to)) || str(e.to)}${str(e.label) ? ` (${str(e.label)})` : ''}`)}</li>`).join('');
  return `<figure class="v2-block v4-graph" data-v2-kind="graph" data-v4-block="${esc(str(b.id))}">`
    + `${label(`Graph (${layout})`, `${nodes.length} nodes · ${edges.length} edges`)}`
    + `<figcaption class="v2-caption">${esc(b.caption)}</figcaption>`
    + `<svg class="v4-svg" viewBox="0 0 ${W} ${H}" preserveAspectRatio="xMidYMid meet" aria-hidden="true" focusable="false">${svgBody}</svg>`
    + `<div class="v4-chips">${nodeBtns}</div>`
    + `<output class="v4-readout" data-v4-graph-readout>${esc('Select a node to inspect its status and detail.')}</output>`
    + (nodeDetails ? `<ul class="v4-edge-list">${nodeDetails}</ul>` : '')
    + (edgeItems ? `<ul class="v4-edge-list">${edgeItems}</ul>` : '')
    + `${markers(ctx, refsOfBlock(b))}</figure>`;
}

function renderScene(b, ctx) {
  const key = registerScene(b);
  const cues = arr(b.cues);
  const fps = num(b.fps) ?? 1;
  const dur = num(b.duration_frames) ?? 1;
  const initialFrame = cues[0] ? num(cues[0].start_frame) ?? 0 : 0;
  const st = stateAt(b, initialFrame);
  const cueBtns = cues.map((c, i) => `<button type="button" class="v4-chip" data-v4-scene-cue="${esc(str(c.id))}" data-v4-cue-frame="${num(c.start_frame) ?? 0}">${esc(`${i + 1}. ${formatNumber((num(c.start_frame) ?? 0) / fps)}s`)}</button>`).join('');
  const cueList = cues.map((c) => `<li class="v2-detail">${esc(`[${formatNumber((num(c.start_frame) ?? 0) / fps)}s-${formatNumber((num(c.end_frame) ?? 0) / fps)}s] ${str(c.spoken_text)}`)}</li>`).join('');
  const durSec = formatNumber(dur / fps);
  const nowSec = formatNumber(st.clamped_frame / fps);
  const focusSummary = st.focus_ids.length > 0 ? ` (${st.focus_ids.join(', ')})` : '';
  return `<section class="v2-block v4-scene" data-v2-kind="scene" data-v4-block="${esc(str(b.id))}" data-v4-scene="${esc(key)}">`
    + `${label('Scene', `${durSec}s at ${fps} fps`)}`
    + `<p class="v2-caption">${esc(b.caption)}</p>`
    + `<div class="v4-scene-controls">`
    + `<button type="button" class="v2-step" data-v4-scene-step="-1" aria-label="${esc('Previous cue')}">${esc('Prev')}</button>`
    + `<input class="v2-range" type="range" data-v4-scene-frame min="0" max="${dur}" step="1" value="${st.clamped_frame}" aria-label="${esc('Scene frame')}">`
    + `<button type="button" class="v2-step" data-v4-scene-step="1" aria-label="${esc('Next cue')}">${esc('Next')}</button>`
    + `<button type="button" class="v2-reset" data-v4-scene-reset>${esc('Reset')}</button>`
    + `</div>`
    + `<div class="v4-chips">${cueBtns}</div>`
    + `<div class="v4-scene-state">`
    + `<span class="v2-detail" data-v4-scene-clock>${esc(`Frame ${st.clamped_frame}/${dur} · ${nowSec}s`)}</span>`
    + `<span class="v2-detail" data-v4-scene-target>${esc(st.target_block_id ? `Target: ${st.target_block_id}${focusSummary}` : 'Gap (no active cue)')}</span>`
    + `</div>`
    + `<p class="v4-spoken" data-v4-scene-spoken>${esc(st.spoken_text || 'No active cue at this frame.')}</p>`
    + (cueList ? `<ol class="v4-edge-list">${cueList}</ol>` : '')
    + `${markers(ctx, refsOfBlock(b))}</section>`;
}

/** The words of a block this reader cannot draw, a paragraph a line. */
function renderWords(b) {
  return genericText(b).split('\n').filter((l) => l !== '').map((l) => `<p class="v2-words" data-v2-kind="text">${esc(l)}</p>`).join('');
}

function renderTyped(b, ctx, audience, schema = TEXTURE_DOC_SCHEMA_V4) {
  const kind = str(b.type);
  if (checkBlock(b, schema) !== null) return renderWords(b);
  switch (kind) {
    case 'para': return renderPara(b, ctx);
    case 'claims': return renderClaims(b, ctx, audience);
    case 'matrix': return renderMatrix(b, ctx);
    case 'timeline': return renderTimeline(b, ctx);
    case 'scenario': return renderScenario(b, ctx);
    case 'clip': return renderClip(b, ctx);
    case 'figure': return renderFigure(b, ctx);
    case 'transclusion': return renderTransclusion(b, ctx);
    case 'changed': return renderChanged(b);
    case 'frame': return renderFrame(b);
    case 'chart': return renderChart(b, ctx);
    case 'graph': return renderGraph(b, ctx);
    case 'scene': return renderScene(b, ctx);
    default: return renderWords(b);
  }
}

/** The minimal prose renderer a host that passes none gets (tests): paragraphs and headings as escaped text. The Texture window passes the v1 renderer, so the prose subset is drawn exactly as v1 draws it. */
function plainProse(doc) {
  const text = (n) => (isObj(n) ? (n.type === 'text' ? str(n.text) : n.type === 'hard_break' ? ' ' : Array.isArray(n.content) ? n.content.map(text).join(['paragraph', 'heading', 'list_item'].includes(str(n.type)) ? '' : ' ') : '') : '');
  return doc.doc.content.map((n) => {
    const level = Math.min(6, Math.max(1, Number(n.attrs?.level) || 2));
    const id = str(n.attrs?.id);
    const idAttr = id !== '' && !id.startsWith('v2-placeholder-') ? ` data-v4-block="${esc(id)}"` : '';
    return n.type === 'heading' ? `<h${level}${idAttr}>${esc(text(n))}</h${level}>` : `<p${idAttr}>${esc(text(n))}</p>`;
  }).join('\n');
}

let renderSeq = 0;
function uniqueSentinel(content) {
  let raw = '';
  try { raw = JSON.stringify(content); } catch { raw = ''; }
  let token = `⟦v2-${++renderSeq}-${Math.random().toString(36).slice(2, 10)}`;
  while (raw.includes(token)) token += 'x';
  return token;
}

/**
 * The document as HTML, or '' when it is not a choir.texture_doc.v2 revision. `audience` is `owner` (every block as written) or `public` (D1). The v1 prose subset is drawn by `opts.renderProse(v1Doc)`, once for the whole
 * document, with each typed block standing in as a placeholder paragraph that carries its refs, so a source is numbered by first appearance across the whole page; each placeholder is then replaced by the block's HTML.
 * `opts.renderRef(entityID, orderedEntities)` draws a source's marker (the existing pill and popover); `opts.sourceEntityID(entity)` names an entity.
 */
export function renderTextureV2HTML(bodyDoc, sourceEntities = [], opts = {}) {
  if (!isObj(bodyDoc) || (bodyDoc.schema !== TEXTURE_DOC_SCHEMA_V2 && bodyDoc.schema !== TEXTURE_DOC_SCHEMA_V4) || !isObj(bodyDoc.doc) || bodyDoc.doc.type !== 'doc') return '';
  const schema = bodyDoc.schema;
  const audience = opts.audience === 'public' ? 'public' : 'owner';
  const content = viewContent(arr(bodyDoc.doc.content), audience);
  const ctx = makeContext(content, Array.isArray(sourceEntities) ? sourceEntities : [], opts);
  const sentinel = uniqueSentinel(content);
  const typed = [];
  const nodes = content.map((b) => {
    if (PROSE_KINDS.includes(str(b.type))) return b;
    const i = typed.length;
    typed.push(b);
    const marks = (BLOCK_KINDS.includes(str(b.type)) ? refsOfBlock(b) : []).map((r) => ({ type: 'source_ref', attrs: { source_entity_id: r.source_entity_id } }));
    return { type: 'paragraph', attrs: { id: `v2-placeholder-${i}` }, content: [{ type: 'text', text: `${sentinel}:${i}⟧` }, ...marks] };
  });
  const prose = opts.renderProse || plainProse;
  let html = prose({ schema: 'choir.texture_doc.v1', doc: { type: 'doc', content: nodes } });
  typed.forEach((b, i) => {
    let drawn = renderTyped(b, ctx, audience, schema);
    if (schema === TEXTURE_DOC_SCHEMA_V4 && str(b.id) !== '' && !drawn.includes('data-v4-block=')) {
      drawn = drawn.replace(/^(<[a-z0-9]+(?:\s+[^>]*)?)>/i, `$1 data-v4-block="${esc(str(b.id))}">`);
    }
    html = html.replace(new RegExp(`<p>${sentinel}:${i}⟧[\\s\\S]*?</p>`), () => drawn);
  });
  return html;
}

// ---------------------------------------------------------------------------------------------------------------- the one delegated handler

const hydrated = new WeakSet();
function scenarioRoot(el) { return el?.closest?.('[data-v2-scenario]') || null; }
function chosenValues(root, block) {
  const chosen = {};
  root.querySelectorAll('input[data-v2-param]').forEach((input) => {
    const p = block.params[Number(input.getAttribute('data-v2-param'))];
    if (p) chosen[p.name] = clamp(Number(input.value), p.min, p.max);
  });
  return chosen;
}
function refresh(root, block) {
  const chosen = chosenValues(root, block);
  let moved = false;
  block.params.forEach((p, i) => {
    const v = Object.prototype.hasOwnProperty.call(chosen, p.name) ? chosen[p.name] : p.default;
    const out = root.querySelector(`[data-v2-value="${i}"]`);
    if (out) out.textContent = withUnit(formatNumber(v), p.unit);
    if (v !== p.default) moved = true;
  });
  const results = scenarioOutputs(block, chosen);
  for (const o of results) {
    const out = root.querySelector(`[data-v2-output="${o.index}"]`);
    if (out) out.textContent = o.ok ? withUnit(o.text, o.unit) : 'Cannot be computed here';
    const row = root.querySelector(`[data-v2-output-row="${o.index}"]`);
    const now = row?.querySelector('[data-v2-bar="now"]');
    const was = row?.querySelector('.v2-bar-was');
    if (now) now.setAttribute('width', String(o.ok ? barPct(o.now, o.now, o.was) : 0));
    if (was) was.setAttribute('width', String(o.ok ? barPct(o.was, o.now, o.was) : 0));
  }
  const reset = root.querySelector('[data-v2-reset]');
  if (reset) reset.hidden = !moved;
}
function applySceneFrame(docRoot, sceneEl, scene, frame, applyOverrides = true) {
  const st = stateAt(scene, frame);
  const fps = num(scene.fps) ?? 1;
  const dur = num(scene.duration_frames) ?? 1;
  const input = sceneEl.querySelector?.('[data-v4-scene-frame]');
  if (input) input.value = String(st.clamped_frame);
  const clockEl = sceneEl.querySelector?.('[data-v4-scene-clock]');
  if (clockEl) clockEl.textContent = `Frame ${st.clamped_frame}/${dur} · ${formatNumber(st.clamped_frame / fps)}s`;
  const targetEl = sceneEl.querySelector?.('[data-v4-scene-target]');
  if (targetEl) {
    const focusSummary = st.focus_ids.length > 0 ? ` (${st.focus_ids.join(', ')})` : '';
    targetEl.textContent = st.target_block_id ? `Target: ${st.target_block_id}${focusSummary}` : 'Gap (no active cue)';
  }
  const spokenEl = sceneEl.querySelector?.('[data-v4-scene-spoken]');
  if (spokenEl) spokenEl.textContent = st.spoken_text || 'No active cue at this frame.';
  sceneEl.querySelectorAll?.('[data-v4-scene-cue]').forEach((btn) => {
    btn.setAttribute?.('data-v4-active', btn.getAttribute('data-v4-scene-cue') === st.active_cue_id ? 'true' : 'false');
  });
  docRoot.querySelectorAll?.('[data-v4-block]').forEach((el) => {
    const active = st.target_block_id !== '' && el.getAttribute('data-v4-block') === st.target_block_id;
    el.setAttribute?.('data-v4-active', active ? 'true' : 'false');
    el.querySelectorAll?.('[data-v4-focus-id]').forEach((child) => {
      const focused = active && st.focus_ids.includes(child.getAttribute('data-v4-focus-id'));
      child.setAttribute?.('data-v4-focus', focused ? 'true' : 'false');
    });
    if (applyOverrides && el.hasAttribute?.('data-v2-scenario')) {
      const sblock = registry.get(el.getAttribute('data-v2-scenario'));
      if (sblock) {
        const blockId = el.getAttribute('data-v4-block');
        const sceneControlsScenario = arr(scene.cues).some((c) => str(c.target_block_id) === blockId && arr(c.param_overrides).length > 0);
        if (sceneControlsScenario) {
          el.querySelectorAll?.('input[data-v2-param]').forEach((inp) => {
            const p = sblock.params[Number(inp.getAttribute('data-v2-param'))];
            if (!p) return;
            if (active && Object.prototype.hasOwnProperty.call(st.param_values, p.name)) {
              inp.value = String(clamp(st.param_values[p.name], p.min, p.max));
            } else {
              inp.value = String(p.default);
            }
          });
          refresh(el, sblock);
        }
      }
    }
  });
}

function handle(event) {
  const target = event.target;
  const docRoot = event.currentTarget || target?.closest?.('.rendered-doc') || (target?.ownerDocument || null);

  if (event.type === 'click') {
    const chartBtn = target.closest?.('[data-v4-chart-point]');
    if (chartBtn) {
      const chartRoot = chartBtn.closest?.('[data-v2-kind="chart"]');
      const out = chartRoot?.querySelector?.('[data-v4-chart-readout]');
      if (out) out.textContent = chartBtn.getAttribute('data-v4-detail') || '';
      chartRoot?.querySelectorAll?.('[data-v4-chart-point]').forEach((el) => el.setAttribute?.('data-v4-selected', el === chartBtn ? 'true' : 'false'));
      event.stopPropagation?.();
      return;
    }
    const graphBtn = target.closest?.('[data-v4-graph-node]');
    if (graphBtn) {
      const graphRoot = graphBtn.closest?.('[data-v2-kind="graph"]');
      const out = graphRoot?.querySelector?.('[data-v4-graph-readout]');
      if (out) out.textContent = graphBtn.getAttribute('data-v4-detail') || '';
      graphRoot?.querySelectorAll?.('[data-v4-graph-node]').forEach((el) => el.setAttribute?.('data-v4-selected', el === graphBtn ? 'true' : 'false'));
      event.stopPropagation?.();
      return;
    }
  }

  const sceneEl = target.closest?.('[data-v4-scene]');
  if (sceneEl) {
    const scene = sceneRegistry.get(sceneEl.getAttribute('data-v4-scene'));
    if (scene) {
      const cues = arr(scene.cues);
      if (event.type === 'click') {
        const cueBtn = target.closest?.('[data-v4-scene-cue]');
        const stepBtn = target.closest?.('[data-v4-scene-step]');
        const resetBtn = target.closest?.('[data-v4-scene-reset]');
        if (cueBtn) {
          applySceneFrame(docRoot, sceneEl, scene, Number(cueBtn.getAttribute('data-v4-cue-frame')));
          event.stopPropagation?.();
          return;
        }
        if (stepBtn && cues.length > 0) {
          const inp = sceneEl.querySelector?.('[data-v4-scene-frame]');
          const cur = stateAt(scene, Number(inp?.value ?? 0));
          let idx = cues.findIndex((c) => str(c.id) === cur.active_cue_id);
          const dir = Number(stepBtn.getAttribute('data-v4-scene-step'));
          if (idx < 0) idx = dir >= 0 ? 0 : cues.length - 1;
          else idx = clamp(idx + dir, 0, cues.length - 1);
          applySceneFrame(docRoot, sceneEl, scene, num(cues[idx].start_frame) ?? 0);
          event.stopPropagation?.();
          return;
        }
        if (resetBtn) {
          applySceneFrame(docRoot, sceneEl, scene, cues[0] ? num(cues[0].start_frame) ?? 0 : 0);
          event.stopPropagation?.();
          return;
        }
      } else if (target.matches?.('[data-v4-scene-frame]')) {
        applySceneFrame(docRoot, sceneEl, scene, Number(target.value));
        event.stopPropagation?.();
        return;
      }
    }
  }

  const root = scenarioRoot(target);
  if (!root) return;
  const block = registry.get(root.getAttribute('data-v2-scenario'));
  if (!block) return;
  if (event.type === 'click') {
    const stepper = target.closest?.('[data-v2-step]');
    if (stepper) {
      const i = Number(stepper.getAttribute('data-v2-index'));
      const input = root.querySelector(`input[data-v2-param="${i}"]`);
      const p = block.params[i];
      if (input && p) {
        const step = stepOf(p.min, p.max);
        const next = clamp(Number(input.value) + Number(stepper.getAttribute('data-v2-step')) * step, p.min, p.max);
        input.value = String(Number(next.toFixed(12)));
      }
    } else if (target.closest?.('[data-v2-reset]')) {
      root.querySelectorAll('input[data-v2-param]').forEach((input) => { const p = block.params[Number(input.getAttribute('data-v2-param'))]; if (p) input.value = String(p.default); });
    } else return;
  } else if (!target.matches?.('input[data-v2-param]')) return;
  event.stopPropagation?.();
  refresh(root, block);
}
/** Attach the one handler of the typed blocks to a rendered document (idempotent): range inputs and steppers recompute a scenario on the page, from the registry, with the shared evaluator. */
export function hydrateTextureV2(root) {
  if (!root) return;
  if (!hydrated.has(root) && typeof root.addEventListener === 'function') {
    hydrated.add(root);
    root.addEventListener('input', handle);
    root.addEventListener('click', handle);
    // A figure's picture that loads hides its fallback plate (via data-v2-loaded on the frame); one that fails to load is hidden, leaving the plate under it. Neither event bubbles, so both are heard on the way down.
    root.addEventListener('load', markLoadedPhoto, true);
    root.addEventListener('error', hideFailedPhoto, true);
  }
  root.querySelectorAll?.('img.v2-photo').forEach?.((img) => {
    if (img.complete && img.naturalWidth > 0 && !img.hidden) {
      img.closest?.('.v2-photo-frame')?.setAttribute?.('data-v2-loaded', 'true');
    }
  });
  // Apply initial Cue 0 visual highlights without mutating scenario input defaults (matches Exact initial state).
  root.querySelectorAll?.('[data-v4-scene]').forEach?.((sceneEl) => {
    const scene = sceneRegistry.get(sceneEl.getAttribute?.('data-v4-scene'));
    if (!scene) return;
    const cues = arr(scene.cues);
    const frame = cues[0] ? num(cues[0].start_frame) ?? 0 : 0;
    applySceneFrame(root, sceneEl, scene, frame, false);
  });
}
function markLoadedPhoto(event) {
  const img = event?.target;
  if (img && typeof img.matches === 'function' && img.matches('img.v2-photo')) {
    img.hidden = false;
    img.closest?.('.v2-photo-frame')?.setAttribute?.('data-v2-loaded', 'true');
  }
}
function hideFailedPhoto(event) {
  const img = event?.target;
  if (img && typeof img.matches === 'function' && img.matches('img.v2-photo')) {
    img.hidden = true;
    img.closest?.('.v2-photo-frame')?.removeAttribute?.('data-v2-loaded');
  }
}
