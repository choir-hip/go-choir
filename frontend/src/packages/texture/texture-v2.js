// The web reader's drawing of a choir.texture_doc.v2 revision (K19 T4; the server's half is internal/texturedoc/v2*.go, the phone's is mobile/AutoradioLab/texture-v2.ts and texture-block-views.contract).
// Reading only: nothing here writes v2. A typed block is data the reader draws under the theme: this file turns it into escaped HTML with fixed class names, and nothing a model wrote is ever markup, a class, a style,
// a colour or a link. Every model string passes `esc` (text and attribute alike); the only attributes that carry a value carry a number this file formatted or a token from a closed list; a source's pill and popover are
// the existing `renderInlineSourceRef` (the host passes it in), so a citation here is the citation everywhere else; the one link, a clip's "Open source", is the source entity's own http(s) address, never a block's field.
// Ways it can fail (frontend/tests/texture-v2.test.mjs names each): a block kind this reader does not know, or a known kind whose fields are malformed, that is dropped instead of shown as its words; a claims row that is
// not `supported` reaching a public reader (D1: the public view removes the row, a ledger left with none, the derived refs only a visible row holds and the ids `changed` names that the public document does not show);
// a scenario computed by anything but the shared closed grammar (texture-v2-scenario.js, held to the server's doubles by the shared fixture), a value outside its param's range, an expression that runs unchecked; markup,
// a script, a handler, a style, a class or a javascript: link made out of a model string; the v1 prose subset changed by sitting beside typed blocks; two numberings of one source on one page.
import { checkScenario, evaluate, formatNumber } from './texture-v2-scenario.js';

export const TEXTURE_DOC_SCHEMA_V2 = 'choir.texture_doc.v2';
export const BLOCK_KINDS = ['para', 'claims', 'matrix', 'timeline', 'scenario', 'clip', 'figure', 'transclusion', 'changed', 'frame'];
const PROSE_KINDS = ['paragraph', 'heading', 'bullet_list', 'ordered_list', 'list_item', 'blockquote', 'code_block', 'horizontal_rule', 'embed'];
const VERDICTS = ['supported', 'partial', 'contested', 'unsupported'];
const STATUSES = ['reported', 'confirmed', 'forecast'];
const SPAN_KINDS = ['text', 'strong', 'emph', 'entity', 'quote', 'qty', 'ref'];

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

/** What a public reader may see of the document's top-level blocks, as internal/texturedoc/v2_project.go PublicViewV2 (and the phone's texture-v2.ts publicView): a claims row that is not `supported` is removed and a ledger
 *  left with no row goes; a ledger's derived_from keeps only refs its visible rows hold; a `changed` block keeps only the `added` and `reworded` ids the public document shows and no `retired` id. */
export function publicView(content) {
  const out = [];
  for (const b of content) {
    if (str(b.type) !== 'claims') { out.push(b); continue; }
    const rows = arr(b.rows).filter((r) => str(r.verdict) === 'supported');
    if (rows.length === 0) continue;
    const visible = rows.flatMap((r) => refs(r.refs));
    const derived = [];
    for (const d of refs(b.derived_from)) {
      const same = visible.filter((v) => v.source_entity_id === d.source_entity_id);
      if (same.length === 0) continue;
      derived.push(same.some((v) => refKey(v) === refKey(d)) ? d : d.selector === undefined ? d : same[0]);
    }
    out.push({ ...b, rows, derived_from: derived });
  }
  const shown = new Set();
  for (const b of out) {
    if (str(b.type) === 'changed') continue;
    if (str(b.id) !== '') shown.add(str(b.id));
    if (str(b.type) === 'claims') for (const r of arr(b.rows)) shown.add(str(r.id));
    if (str(b.type) === 'timeline') for (const e of arr(b.events)) shown.add(str(e.id));
  }
  return out.map((b) => (str(b.type) === 'changed' ? { ...b, added: strs(b.added).filter((i) => shown.has(i)), reworded: strs(b.reworded).filter((i) => shown.has(i)), retired: [] } : b));
}
/** The v2 document's top-level blocks for an audience (`public` or `owner`). */
export const viewContent = (content, audience) => (audience === 'public' ? publicView(content) : content);

// ---------------------------------------------------------------------------------------------------------------- text

const TEXT_KEYS = new Set(['text', 'caption', 'alt', 'claim', 'label', 'value', 'quote', 'title', 'summary', 'description', 'note', 'headline']);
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
    default:
  }
  return out;
}

/** Null when the block is drawable as its kind, else the reason it is not. A scenario is checked by the closed grammar's own check, and computed at its defaults, before it is drawn. */
export function checkBlock(b) {
  switch (str(b.type)) {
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
    case 'changed': return null;
    case 'frame': return str(b.text) !== '' ? null : 'frame text';
    default: return `kind ${str(b.type)}`;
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
const REGISTRY_MAX = 200;
function hashOf(s) {
  let h = 5381;
  for (let i = 0; i < s.length; i++) h = ((h << 5) + h + s.charCodeAt(i)) | 0;
  return (h >>> 0).toString(36);
}
function register(block) {
  const key = `v2s-${token(block.id) || 'x'}-${hashOf(JSON.stringify(block))}`;
  registry.delete(key);
  registry.set(key, block);
  while (registry.size > REGISTRY_MAX) registry.delete(registry.keys().next().value);
  return key;
}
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

/** The words of a block this reader cannot draw, a paragraph a line. */
function renderWords(b) {
  return genericText(b).split('\n').filter((l) => l !== '').map((l) => `<p class="v2-words" data-v2-kind="text">${esc(l)}</p>`).join('');
}

function renderTyped(b, ctx, audience) {
  const kind = str(b.type);
  if (checkBlock(b) !== null) return renderWords(b);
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
    default: return renderWords(b);
  }
}

/** The minimal prose renderer a host that passes none gets (tests): paragraphs and headings as escaped text. The Texture window passes the v1 renderer, so the prose subset is drawn exactly as v1 draws it. */
function plainProse(doc) {
  const text = (n) => (isObj(n) ? (n.type === 'text' ? str(n.text) : n.type === 'hard_break' ? ' ' : Array.isArray(n.content) ? n.content.map(text).join(['paragraph', 'heading', 'list_item'].includes(str(n.type)) ? '' : ' ') : '') : '');
  return doc.doc.content.map((n) => {
    const level = Math.min(6, Math.max(1, Number(n.attrs?.level) || 2));
    return n.type === 'heading' ? `<h${level}>${esc(text(n))}</h${level}>` : `<p>${esc(text(n))}</p>`;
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
  if (!isObj(bodyDoc) || bodyDoc.schema !== TEXTURE_DOC_SCHEMA_V2 || !isObj(bodyDoc.doc) || bodyDoc.doc.type !== 'doc') return '';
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
    const drawn = renderTyped(b, ctx, audience);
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
function handle(event) {
  const root = scenarioRoot(event.target);
  if (!root) return;
  const block = registry.get(root.getAttribute('data-v2-scenario'));
  if (!block) return;
  const target = event.target;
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
  if (!root || hydrated.has(root) || typeof root.addEventListener !== 'function') return;
  hydrated.add(root);
  root.addEventListener('input', handle);
  root.addEventListener('click', handle);
  // A figure's picture that fails to load is hidden, leaving the plate under it. An `error` event does not bubble, so it is heard on the way down.
  root.addEventListener('error', hideFailedPhoto, true);
}
function hideFailedPhoto(event) {
  const img = event?.target;
  if (img && typeof img.matches === 'function' && img.matches('img.v2-photo')) img.hidden = true;
}
