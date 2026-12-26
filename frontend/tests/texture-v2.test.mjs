// node --test frontend/tests/texture-v2.test.mjs
//
// The web reader draws choir.texture_doc.v2 (K19 T4: src/packages/texture/texture-v2.js and texture-v2-scenario.js; the phone's twin is mobile/AutoradioLab/texture-v2.ts). Reading only.
// FAILURE LIST (written before the code):
//  W1 every block kind is drawn: the shared fixture (mobile/fixtures/texture-v2/projection.json, written by the server's Go test) gives each of the ten kinds a block with its own markup; transclusion renders quoted text, citation marker, and optional caption instead of unattributed prose.
//  W2 each block carries every word of the server's text projection of it (less the numbered markers): owner and public, every fixture case.
//  W3 D1: a public reader never gets a claims row that is not `supported`, a ledger with none, or the id of a hidden row or a retired thing in `changed`; the owner gets every row, each with its status named.
//  W4 a kind this reader does not know, and a known kind with malformed fields (including transclusion missing ref or with empty/whitespace quote), is shown as its words and never dropped; a scenario outside the grammar or one that cannot be computed never runs.
//  W5 a scenario: the outputs are the server's doubles (the shared scenario-eval.json) for every case; a value outside the range is held in it; the page's delegated handler recomputes the outputs from the inputs.
//  W6 nothing a model wrote is markup, a script, a handler, a style, a class or a link: every tag and attribute of every fixture and of a hostile document (including transclusion quote and caption) is of a closed list, every value is escaped, the only href is the source's own https address.
//  W7 one source has one number on a page: the prose's and the typed blocks' markers are drawn from one ordered list, in order of first citation across the whole document; the prose subset is the host's v1 renderer, once.
//  W8 a v1 document, a document that is not a document and an unknown schema draw nothing here (v1 stays v1, byte for byte, in the host's own renderer).
//  W9 the stylesheet reads colour from the theme only (no hex literal; every token without a fallback is one a theme defines) and writes no radius or shadow (Rothko-flat).
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { TEXTURE_DOC_SCHEMA_V2, TEXTURE_DOC_SCHEMA_V4, checkBlock, corpusImageId, corpusImageURL, esc, genericText, hydrateTextureV2, publicView, registeredScenarioCount, renderTextureV2HTML, scenarioOutputs, stepOf } from '../src/packages/texture/texture-v2.js';
import { checkScenario, formatNumber } from '../src/packages/texture/texture-v2-scenario.js';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const fixtures = join(root, '..', 'mobile', 'fixtures', 'texture-v2');
const cases = JSON.parse(readFileSync(join(fixtures, 'projection.json'), 'utf8')).cases;
const scenarioFixture = JSON.parse(readFileSync(join(fixtures, 'scenario-eval.json'), 'utf8'));
const byName = (prefix) => cases.find((c) => c.name.startsWith(prefix));
const everything = byName('every block kind in one document');
const ledger = byName('a claims ledger with every verdict');
const noSupported = byName('a ledger with no supported row');

const entityID = (e) => e.source_entity_id;
const draw = (c, audience, opts = {}) => renderTextureV2HTML(c.body_doc, c.entities, { audience, sourceEntityID: entityID, ...opts });
/** The visible words of an HTML string: tags gone, entities decoded, white space collapsed. */
const words = (html) => html.replace(/<[^>]*>/g, ' ').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&amp;/g, '&').replace(/\s+/g, ' ').trim();
const tokens = (text) => text.replace(/\[\d+\]/g, ' ').split(/[^\p{L}\p{N}.]+/u).filter((t) => /[\p{L}\p{N}]/u.test(t)).map((t) => t.replace(/^\.+|\.+$/g, '').toLowerCase()).filter(Boolean);

test('W1 every block kind is drawn with its own markup', () => {
  const html = draw(everything, 'owner');
  for (const kind of ['para', 'claims', 'matrix', 'timeline', 'scenario', 'clip', 'figure', 'transclusion', 'changed', 'frame']) assert.match(html, new RegExp(`data-v2-kind="${kind}"`), kind);
  assert.match(html, /<table class="v2-table"><caption>Budget lines<\/caption>/);
  assert.match(html, /<th scope="col" class="v2-numeric">2026<\/th>/);
  assert.match(html, /<td class="v2-numeric"><span class="v2-cell">12\.5 M<\/span>/);
  assert.match(html, /<span class="v2-num" title="as of 2026-12-01">7 votes<\/span>/);
  assert.match(html, /<strong>not<\/strong> <em>unanimous<\/em>/);
  assert.match(html, /<q class="v2-quote">a narrow margin<\/q>/);
  assert.match(html, /<span class="v2-entity">the council<\/span>/);
  assert.match(html, /<span class="v2-at">2026-12-03\/2026-12-05<\/span>/);
  assert.match(html, /Forecast · resolves by 2026-12-12/);
  assert.match(html, /clip">?[\s\S]*12:03–12:41/);
  assert.match(html, /<svg class="v2-plate"/);
  assert.match(html, /data-v2-kind="transclusion"[\s\S]*<q class="v2-quote">A narrow margin carried the vote\.<\/q>[\s\S]*<span class="v2-ref">/);
  assert.match(html, /Changed|What changed/);
});

test('W1 transclusion renders quote, citation marker, optional caption, and shared numbering across owner and public', () => {
  const trCase = byName('a transclusion block');
  for (const audience of ['owner', 'public']) {
    const html = draw(trCase, audience);
    assert.match(html, /<figure class="v2-block v2-transclusion" data-v2-kind="transclusion">/);
    assert.match(html, /<q class="v2-quote">A narrow margin carried the vote\.<\/q>/);
    assert.match(html, /<span class="v2-refs"><span class="v2-ref">1<\/span><\/span>/);
    assert.match(html, /<figcaption class="v2-transclusion-caption">Vote report<\/figcaption>/);
    assert.deepEqual(audit(html), []);
  }
  const noCap = renderTextureV2HTML({
    schema: TEXTURE_DOC_SCHEMA_V2,
    doc: {
      type: 'doc',
      content: [
        { type: 'paragraph', attrs: { id: 'p0' }, content: [{ type: 'text', text: 'First cites ' }, { type: 'source_ref', attrs: { source_entity_id: 's1' } }] },
        { type: 'transclusion', id: 'tr_nocap', ref: { source_entity_id: 's2' }, quote: 'Quoted line.', derived_from: [{ source_entity_id: 's2' }] },
      ],
    },
  }, [{ source_entity_id: 's1' }, { source_entity_id: 's2' }], {
    audience: 'public',
    sourceEntityID: entityID,
    renderRef: (id, ordered) => `<span class="v2-ref">${ordered.findIndex((e) => entityID(e) === id) + 1}</span>`,
  });
  assert.ok(!noCap.includes('v2-transclusion-caption'), `empty caption must omit figcaption: ${noCap}`);
  assert.match(noCap, /<q class="v2-quote">Quoted line\.<\/q><span class="v2-refs"><span class="v2-ref">2<\/span><\/span>/);
  assert.deepEqual(audit(noCap), []);
});

for (const audience of ['owner', 'public']) {
  for (const c of cases.filter((x) => !x.name.startsWith('the v1 prose subset'))) {      // the prose subset is the host's v1 renderer, held to v1's own tests
    test(`W2 ${audience}: ${c.name} carries every word of the server's projection`, () => {
      const text = words(draw(c, audience));
      // the server's scaffolding is not content: list numbers, "(image: …)", and the scenario's sweep lines (the page has the live controls instead of the sweep)
      const server = (audience === 'owner' ? c.content : c.public_content).split('\n').filter((l) => !/ at (the defaults|[a-z_]+=)/.test(l)).filter((l) => !l.startsWith('```')).map((l) => l.replace(/^\d+\. /, '').replace(/\(image: /, '(').replace(/ runs /g, ' from ').replace(/\(an assumption\)/g, 'Assumption')).join('\n');
      const have = new Set(tokens(text));
      for (const t of tokens(server)) assert.ok(have.has(t), `"${t}" is in the server's text and not on the page: ${text.slice(0, 200)}`);
    });
  }
}

test('W3 D1: a public reader never sees what is not supported', () => {
  const pub = draw(ledger, 'public'), own = draw(ledger, 'owner');
  for (const hidden of ['seven to four', 'will veto the budget', 'library hours', 'Contested', 'Unsupported', 'Partial']) {
    assert.ok(!pub.includes(hidden), `${hidden} is on the public page`);
    assert.ok(own.includes(hidden), `${hidden} is not on the owner's page`);
  }
  assert.match(pub, /approved the 2027 budget/);
  assert.equal((own.match(/class="v2-claim"/g) || []).length, 4);
  assert.equal((pub.match(/class="v2-claim"/g) || []).length, 1);
  assert.match(own, /Only you see the rows that are not supported/);
  assert.ok(!pub.includes('Only you see'));
});
test('W3 a ledger with no supported row vanishes from the public page, and the retired and hidden ids leave `changed`', () => {
  assert.ok(!draw(noSupported, 'public').includes('v2-claims'));
  assert.match(draw(noSupported, 'owner'), /v2-claims/);
  const pub = draw(everything, 'public'), own = draw(everything, 'owner');
  for (const hidden of ['c1r2', 'c1r3', 'c1r4', 'c0r9']) { assert.ok(!pub.includes(hidden), hidden); }
  assert.match(own, /c1r2/);
  assert.match(own, /c0r9/);
  assert.match(pub, /Reworded 1/);
});
test('W3 publicView keeps the derived refs a visible row holds and the ids the public document shows', () => {
  const view = publicView([
    { type: 'claims', id: 'k', rows: [{ id: 'k1', claim: 'a', verdict: 'supported', refs: [{ source_entity_id: 's1', selector: 2 }], as_of: '2026-01-01' }, { id: 'k2', claim: 'b', verdict: 'contested', refs: [{ source_entity_id: 's2' }], as_of: '2026-01-01' }],
      derived_from: [{ source_entity_id: 's1' }, { source_entity_id: 's1', selector: 2 }, { source_entity_id: 's1', selector: 9 }, { source_entity_id: 's2' }] },
    { type: 'changed', id: 'c', since: 'r1', added: ['k1', 'k2', 'zz'], retired: ['k3'], reworded: [] },
  ]);
  assert.deepEqual(view[0].derived_from.map((r) => `${r.source_entity_id}#${r.selector ?? ''}`), ['s1#', 's1#2', 's1#2']);
  assert.deepEqual([view[1].added, view[1].retired, view[1].reworded], [['k1'], [], []]);
});

const v2 = (blocks, schema = TEXTURE_DOC_SCHEMA_V2) => ({ schema, doc: { type: 'doc', content: blocks } });
test('W4 a block this reader cannot draw is shown as its words, never dropped', () => {
  const html = renderTextureV2HTML(v2([
    { type: 'sparkline', id: 'z1', caption: 'Votes by week', series: [{ label: 'Week one', value: 3 }], note: 'Hand counted' },
    { type: 'claims', id: 'c', rows: [{ id: 'r', claim: 'Rates rose.', verdict: 'maybe', refs: [], as_of: '2026-01-01' }] },
    { type: 'matrix', id: 'm', caption: 'Broken table', columns: [{ label: 'A', numeric: false }], rows: [{ cells: [{ value: '1' }, { value: '2' }] }] },
    { type: 'clip', id: 'k', source: { source_entity_id: 's' }, start_ms: 9, end_ms: 3, caption: 'Backwards clip', fingerprint: 'x' },
    { type: 'transclusion', id: 'tr_noref', quote: 'Missing source quote', caption: 'Missing source caption' },
    { type: 'transclusion', id: 'tr_empty', ref: { source_entity_id: 's' }, quote: '   ', caption: 'Empty quote caption' },
  ]), [], { audience: 'owner' });
  for (const word of ['Votes by week', 'Week one', 'Hand counted', 'Rates rose.', 'Broken table', 'Backwards clip', 'Missing source quote', 'Missing source caption', 'Empty quote caption']) assert.ok(words(html).includes(word), word);
  assert.ok(!html.includes('data-v2-kind="claims"'));
  assert.ok(!html.includes('data-v2-kind="transclusion"'));
  assert.equal((html.match(/class="v2-words"/g) || []).length, 12);
  assert.equal(genericText({ type: 'x', id: 'i', image: 'sha256:abc', caption: ' Hello ', items: [{ label: 'L1', source_entity_id: 'src', value: 'V1' }], fingerprint: 'zzz' }), 'Hello\nL1\nV1');
});
test('W4 a scenario outside the grammar or one that cannot be computed is its words', () => {
  const bad = { type: 'scenario', id: 's', caption: 'Eval it', as_of: '2026-01-01', params: [{ name: 'a', unit: 'u', min: 0, max: 1, default: 0.5, assumption: true }], outputs: [{ name: 'o', unit: 'u', expr: { op: 'eval', name: 'a' } }] };
  const divide = { type: 'scenario', id: 's', caption: 'Divide', as_of: '2026-01-01', params: [{ name: 'a', unit: 'u', min: 0, max: 1, default: 0, assumption: true }], outputs: [{ name: 'o', unit: 'u', expr: { op: 'div', args: [{ op: 'num', value: 1, assumption: true }, { op: 'param', name: 'a' }] } }] };
  assert.notEqual(checkBlock(bad), null);
  assert.equal(checkBlock(divide), 'output "o": division by zero');
  for (const b of [bad, divide]) assert.ok(!renderTextureV2HTML(v2([b]), [], { audience: 'owner' }).includes('v2-scenario'));
});

test('W5 the outputs are the server\'s doubles for every fixture case, as the server writes the number', () => {
  let n = 0;
  for (const c of scenarioFixture.evaluate) {
    assert.equal(checkScenario(c.scenario), null, c.name);
    for (const k of c.cases) {
      const got = scenarioOutputs(c.scenario, k.values);
      got.forEach((o, i) => { assert.ok(o.ok, `${c.name} ${o.name}`); assert.ok(Object.is(o.now, k.outputs[i]), `${c.name} ${JSON.stringify(k.values)} output ${i}: page ${o.now}, server ${k.outputs[i]}`); assert.equal(o.text, formatNumber(k.outputs[i])); n++; });
    }
  }
  assert.ok(n >= 20);
  for (const f of scenarioFixture.format) assert.equal(formatNumber(f.value), f.text);
  for (const r of scenarioFixture.refused_at_validation) if (r.ts) assert.match(String(checkScenario(r.scenario)), new RegExp(r.ts.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')), r.name);
});
test('W5 a value outside the range is held in it, and a step is a grid step', () => {
  const s = everything.body_doc.doc.content.find((b) => b.type === 'scenario');
  assert.deepEqual(scenarioOutputs(s, {}).map((o) => o.text), ['0.2', '0.2']);
  assert.deepEqual(scenarioOutputs(s, { rate: 10 }).map((o) => o.text), ['0.4', '0.1']);
  assert.deepEqual(scenarioOutputs(s, { rate: 99, lanes: -4 }).map((o) => o.text), scenarioOutputs(s, { rate: 10, lanes: 1 }).map((o) => o.text));
  assert.equal(stepOf(0, 1), 0.05);
  assert.equal(stepOf(100, 100000), 2000);
});

// a page of the smallest kind the handler needs: elements by the attributes the markup carries
function fakeScenarioPage(html) {
  const grab = (re) => [...html.matchAll(re)];
  const listeners = {};
  const mk = (props) => ({ hidden: false, textContent: '', value: '', attrs: {}, getAttribute(k) { return this.attrs[k] ?? null; }, setAttribute(k, v) { this.attrs[k] = String(v); }, closest() { return null; }, matches() { return false; }, ...props });
  const inputs = grab(/<input class="v2-range" type="range" data-v2-param="(\d+)" min="([^"]+)" max="([^"]+)" step="([^"]+)" value="([^"]+)"/g).map((m) => mk({ kind: 'input', index: m[1], value: m[5], attrs: { 'data-v2-param': m[1] }, matches: (sel) => sel === 'input[data-v2-param]' }));
  const values = grab(/data-v2-value="(\d+)"/g).map((m) => mk({ kind: 'value', index: m[1] }));
  const outputs = grab(/data-v2-output="(\d+)"/g).map((m) => mk({ kind: 'output', index: m[1] }));
  const bars = grab(/data-v2-output-row="(\d+)"/g).map((m) => ({ now: mk({}), was: mk({}), index: m[1] }));
  const reset = mk({ kind: 'reset', hidden: true });
  const key = html.match(/data-v2-scenario="([^"]+)"/)[1];
  const scenarioEl = mk({ attrs: { 'data-v2-scenario': key },
    querySelectorAll(sel) { return sel === 'input[data-v2-param]' ? inputs : []; },
    querySelector(sel) {
      let m;
      if (sel === '[data-v2-reset]') return reset;
      if ((m = /^input\[data-v2-param="(\d+)"\]$/.exec(sel))) return inputs.find((i) => i.index === m[1]) || null;
      if ((m = /^\[data-v2-value="(\d+)"\]$/.exec(sel))) return values.find((i) => i.index === m[1]) || null;
      if ((m = /^\[data-v2-output="(\d+)"\]$/.exec(sel))) return outputs.find((i) => i.index === m[1]) || null;
      if ((m = /^\[data-v2-output-row="(\d+)"\]$/.exec(sel))) { const b = bars.find((x) => x.index === m[1]); return b ? { querySelector: (q) => (q === '[data-v2-bar="now"]' ? b.now : b.was) } : null; }
      return null;
    } });
  const rootEl = { addEventListener(type, fn) { listeners[type] = fn; } };
  for (const e of [...inputs, reset]) e.closest = (sel) => (sel === '[data-v2-scenario]' ? scenarioEl : sel === '[data-v2-reset]' && e === reset ? e : null);
  scenarioEl.closest = () => scenarioEl;
  return { rootEl, listeners, inputs, outputs, values, reset, bars };
}
test('W5 the page\'s delegated handler recomputes the outputs from the inputs, with the shared evaluator', () => {
  const html = draw(everything, 'owner');
  const page = fakeScenarioPage(html);
  hydrateTextureV2(page.rootEl);
  hydrateTextureV2(page.rootEl);                                                                  // idempotent
  assert.deepEqual(Object.keys(page.listeners).sort(), ['click', 'error', 'input', 'load']);
  const rate = page.inputs[0];
  rate.value = '10';
  page.listeners.input({ type: 'input', target: rate });
  assert.deepEqual(page.outputs.map((o) => o.textContent), ['0.4 units', '0.1 units']);
  assert.equal(page.values[0].textContent, '10%');
  assert.equal(page.reset.hidden, false);
  rate.value = '1000';                                                                           // outside the range: held in it
  page.listeners.input({ type: 'input', target: rate });
  assert.equal(page.outputs[0].textContent, '0.4 units');
  assert.ok(registeredScenarioCount() >= 1);
});

const TAGS = new Set(['p', 'section', 'ol', 'ul', 'li', 'span', 'div', 'strong', 'em', 'q', 'table', 'caption', 'thead', 'tbody', 'tr', 'th', 'td', 'figure', 'figcaption', 'aside', 'a', 'svg', 'rect', 'path', 'line', 'polyline', 'polygon', 'circle', 'img', 'label', 'input', 'output', 'button', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6']);
const ATTRS = new Set(['class', 'data-v2-kind', 'data-verdict', 'data-status', 'data-assumption', 'data-v2-scenario', 'data-v2-param', 'data-v2-param-row', 'data-v2-step', 'data-v2-index', 'data-v2-value', 'data-v2-output', 'data-v2-output-row', 'data-v2-bar', 'data-v2-was', 'data-v2-reset',
  'data-v4-block', 'data-v4-focus-id', 'data-v4-chart-point', 'data-v4-detail', 'data-v4-chart-readout', 'data-v4-graph-node', 'data-v4-graph-readout', 'data-v4-scene', 'data-v4-scene-step', 'data-v4-scene-frame', 'data-v4-scene-reset', 'data-v4-scene-cue', 'data-v4-cue-frame', 'data-v4-scene-clock', 'data-v4-scene-target', 'data-v4-scene-spoken', 'data-v4-active', 'data-v4-focus', 'data-v4-selected',
  'title', 'aria-label', 'aria-hidden', 'focusable', 'src', 'alt', 'loading', 'decoding', 'referrerpolicy', 'data-v2-hero', 'scope', 'type', 'min', 'max', 'step', 'value', 'hidden', 'viewBox', 'preserveAspectRatio', 'x', 'y', 'x1', 'y1', 'x2', 'y2', 'cx', 'cy', 'r', 'points', 'width', 'height', 'd', 'fill', 'href', 'target', 'rel']);
function audit(html) {
  const problems = [];
  for (const m of html.matchAll(/<(\/?)([a-zA-Z][a-zA-Z0-9]*)((?:\s+[^\s=>]+(?:="[^"<>]*")?)*)\s*\/?>/g)) {
    if (!TAGS.has(m[2].toLowerCase())) problems.push(`tag ${m[2]}`);
    for (const a of m[3].matchAll(/\s+([^\s=>]+)(?:="([^"]*)")?/g)) {
      if (!ATTRS.has(a[1]) && !/^data-texture-/.test(a[1])) problems.push(`attribute ${a[1]}`);
      if (/^on/i.test(a[1]) || a[1] === 'style') problems.push(`attribute ${a[1]}`);
      if (a[1] === 'href' && !/^https?:\/\//.test(a[2] || '')) problems.push(`href ${a[2]}`);
      if (a[1] === 'src' && !(m[2].toLowerCase() === 'img' && /^\/api\/platform\/images\/img-[0-9a-f]{64}\/web$/.test(a[2] || ''))) problems.push(`src ${a[2]}`);
      if (a[1] === 'class' && !/^[a-z0-9 _-]+$/.test(a[2] || '')) problems.push(`class ${a[2]}`);
    }
  }
  const opens = (html.match(/<(?!\/)[a-zA-Z]/g) || []).length;
  const wellFormed = (html.match(/<(\/?)([a-zA-Z][a-zA-Z0-9]*)((?:\s+[^\s=>]+(?:="[^"<>]*")?)*)\s*\/?>/g) || []).filter((t) => !t.startsWith('</')).length;
  if (opens !== wellFormed) problems.push(`a tag that is not well formed: ${opens} opened, ${wellFormed} parsed`);
  return problems;
}
test('W6 every tag and attribute of every fixture is of the closed list, and every class is a fixed token', () => {
  for (const audience of ['owner', 'public']) for (const c of cases) assert.deepEqual(audit(draw(c, audience, { renderRef: (id) => `<span class="v2-ref">${esc(id)}</span>` })), [], `${audience}: ${c.name}`);
});
test('W6 a hostile string in every field of every block is text, and the only href is the source\'s own', () => {
  const h = '"><img src=x onerror=alert(1)> <script>alert(1)</script> javascript:alert(1) \' style=color:red ';
  const ref = { source_entity_id: 'src_h' };
  const doc = v2([
    { type: 'para', id: 'p', spans: [{ kind: 'text', text: h }, { kind: 'strong', text: h }, { kind: 'emph', text: h }, { kind: 'entity', text: h, entity_id: h }, { kind: 'quote', text: h, ref }, { kind: 'qty', value: 3, unit: h, as_of: h, ref }, { kind: 'ref', ref }] },
    { type: 'claims', id: 'c', rows: [{ id: h, claim: h, verdict: 'supported', refs: [ref], as_of: h }, { id: 'r2', claim: h, verdict: 'contested', refs: [], as_of: h }] },
    { type: 'matrix', id: 'm', caption: h, columns: [{ label: h, numeric: true }], rows: [{ cells: [{ value: h, unit: h, as_of: h, ref }] }] },
    { type: 'timeline', id: 't', events: [{ id: 'e', at: h, text: h, refs: [ref], status: 'forecast', resolves_by: h }] },
    { type: 'scenario', id: h, caption: h, as_of: h, params: [{ name: 'a', unit: h, min: 0, max: 1, default: 0.5, ref }], outputs: [{ name: 'o', unit: h, expr: { op: 'param', name: 'a' } }] },
    { type: 'clip', id: 'k', source: ref, start_ms: 0, end_ms: 5000, caption: h, fingerprint: h },
    { type: 'figure', id: 'f', image: h, caption: h, alt: h, ref },
    { type: 'transclusion', id: 'tr_h', ref, quote: h, caption: h, derived_from: [ref] },
    { type: 'changed', id: 'ch', since: h, added: [h], retired: [h], reworded: [h] },
    { type: 'frame', id: 'fr', text: h, from: h, to: h },
    { type: h, id: 'u', caption: h },
  ]);
  const entities = [{ source_entity_id: 'src_h', target: { kind: 'web_url', uri: 'javascript:alert(1)' }, display: { title: h } }];
  const html = renderTextureV2HTML(doc, entities, { audience: 'owner', sourceEntityID: entityID });
  assert.deepEqual(audit(html), []);
  assert.ok(!/<(img|script)/i.test(html));
  assert.ok(!/\sonerror=/i.test(html.replace(/&quot;[^<]*/g, '')));
  assert.ok(!/href="javascript/i.test(html));
  assert.ok(words(html).includes(h.trim().slice(0, 12)));
  const safe = [{ source_entity_id: 'src_h', target: { kind: 'web_url', uri: 'https://example.com/a?b=1&c="x"' }, display: { title: 'T' } }];
  const clip = renderTextureV2HTML(v2([{ type: 'clip', id: 'k', source: ref, start_ms: 0, end_ms: 5000, caption: 'c', fingerprint: 'x' }]), safe, { audience: 'owner', sourceEntityID: entityID });
  assert.match(clip, /<a class="v2-open" href="https:\/\/example\.com\/a\?b=1&amp;c=%22x%22" target="_blank" rel="noopener noreferrer">Open source<\/a>/);
  assert.deepEqual(audit(clip), []);
});

test('W7 one source has one number on a page: the markers are drawn from one list in order of first citation across the whole document', () => {
  const entities = [{ source_entity_id: 'a' }, { source_entity_id: 'b' }, { source_entity_id: 'c' }];
  const seen = [];
  const prose = (doc) => doc.doc.content.map((n) => (n.type === 'paragraph' ? `<p>${n.content.map((x) => (x.type === 'text' ? esc(x.text) : `<i data-ref="${x.attrs.source_entity_id}"></i>`)).join('')}</p>` : '')).join('\n');
  const html = renderTextureV2HTML(v2([
    { type: 'paragraph', attrs: { id: 'p0' }, content: [{ type: 'text', text: 'Prose cites ' }, { type: 'source_ref', attrs: { source_entity_id: 'c' } }] },
    { type: 'claims', id: 'k', rows: [{ id: 'k1', claim: 'Claim', verdict: 'supported', refs: [{ source_entity_id: 'a' }, { source_entity_id: 'c' }], as_of: '2026-01-01' }] },
    { type: 'paragraph', attrs: { id: 'p1' }, content: [{ type: 'text', text: 'More prose' }] },
  ]), entities, { audience: 'owner', sourceEntityID: entityID, renderProse: prose, renderRef: (id, ordered) => { seen.push(ordered.map(entityID).join('')); return `<span class="v2-ref">${ordered.findIndex((e) => entityID(e) === id) + 1}</span>`; } });
  assert.ok(seen.length > 0 && seen.every((s) => s === 'cab'), `the ordered list is the first-citation order, then the rest: ${seen}`);
  assert.match(html, /^<p>Prose cites <i data-ref="c"><\/i><\/p>\n<section class="v2-block v2-claims"/);
  assert.match(html, /<span class="v2-refs"><span class="v2-ref">2<\/span><span class="v2-ref">1<\/span><\/span>/);
  assert.match(html, /<\/section>\n<p>More prose<\/p>$/);
  assert.ok(!html.includes('⟦v2:'));
});
test('W7 adjacent citations of one source in a para are one marker, and words between them are two', () => {
  const ref = { source_entity_id: 'a' };
  const html = renderTextureV2HTML(v2([{ type: 'para', id: 'p', spans: [{ kind: 'text', text: 'x' }, { kind: 'ref', ref }, { kind: 'ref', ref: { source_entity_id: 'a', selector: 1 } }, { kind: 'text', text: ' and ' }, { kind: 'ref', ref }] }]), [{ source_entity_id: 'a' }], { audience: 'owner', sourceEntityID: entityID });
  assert.equal((html.match(/class="v2-ref"/g) || []).length, 2);
});

test('W8 v1 documents and anything else draw nothing here', () => {
  assert.equal(renderTextureV2HTML(v2([{ type: 'paragraph', content: [] }], 'choir.texture_doc.v1'), []), '');
  assert.equal(renderTextureV2HTML(null, []), '');
  assert.equal(renderTextureV2HTML({ schema: 'choir.texture_doc.v3', doc: { type: 'doc', content: [] } }, []), '');
  assert.equal(renderTextureV2HTML({ schema: TEXTURE_DOC_SCHEMA_V2, doc: { type: 'nope', content: [] } }, []), '');
  assert.equal(renderTextureV2HTML('{"schema":"choir.texture_doc.v2"}', []), '');
});

test('W9 the stylesheet takes colour from the theme and draws flat', () => {
  const css = readFileSync(join(root, 'src', 'packages', 'texture', 'texture-v2.css'), 'utf8');
  assert.ok(!/#[0-9a-fA-F]{3,8}\b/.test(css.replace(/\/\*[\s\S]*?\*\//g, '')), 'a hex colour');
  assert.ok(!/rgba?\(|hsla?\(/.test(css), 'a colour function');
  assert.ok(!/box-shadow|border-radius:\s*[1-9]/.test(css), 'a shadow or a radius');
  const theme = readFileSync(join(root, 'src', 'lib', 'theme.ts'), 'utf8');
  const defined = new Set([...theme.matchAll(/'(--choir-[a-z0-9-]+)'/g)].map((m) => m[1]));
  for (const m of css.matchAll(/var\(\s*(--choir-[a-z0-9-]+)\s*([,)])/g)) if (m[2] === ')') assert.ok(defined.has(m[1]), `${m[1]} is not a theme token`);
});

test('W10 rev2 hardening: clip URLs reject credentials/whitespace/control chars, sentinel cannot collide, non-timeline events stay out of changed, App.svelte guards v2 from input/autosave/save', () => {
  const ref = { source_entity_id: 'src_u' };
  for (const bad of [
    'https://user:pass@example.com/a',
    'https://user@example.com/a',
    ' https://example.com/a',
    'https://example.com/a\tb',
    'https://example.com/a\nb',
    'https://example.com/a\x00b',
  ]) {
    const html = renderTextureV2HTML(v2([{ type: 'clip', id: 'k', source: ref, start_ms: 0, end_ms: 1000, caption: 'c', fingerprint: 'x' }]), [{ source_entity_id: 'src_u', target: { kind: 'web_url', uri: bad }, display: { title: 'S' } }], { audience: 'owner', sourceEntityID: entityID });
    assert.ok(!html.includes('v2-open'), `must reject unsafe clip URI: ${JSON.stringify(bad)}`);
  }

  // Sentinel collision: literal "⟦v2:0⟧" in prose must remain prose and not steal typed block 0's position.
  const collisionHtml = renderTextureV2HTML(v2([
    { type: 'paragraph', attrs: { id: 'p0' }, content: [{ type: 'text', text: '⟦v2:0⟧ literal prose stays first' }] },
    { type: 'frame', id: 'f0', text: 'Real typed frame second', from: '', to: '' },
  ]), [], { audience: 'owner', sourceEntityID: entityID });
  const prosePos = collisionHtml.indexOf('⟦v2:0⟧ literal prose stays first');
  const framePos = collisionHtml.indexOf('Real typed frame second');
  assert.ok(prosePos >= 0 && framePos > prosePos, `prose must stay before frame: ${collisionHtml}`);

  // Non-timeline block carrying a stray events array must not inject IDs into public changed allowlist.
  const hostileEvents = v2([
    { type: 'frame', id: 'f1', text: 'Ok', from: '', to: '', events: [{ id: 'secret-id' }] },
    { type: 'changed', id: 'ch1', since: 'v1', added: ['f1', 'secret-id'], retired: [], reworded: [] },
  ]);
  const pubHtml = renderTextureV2HTML(hostileEvents, [], { audience: 'public', sourceEntityID: entityID });
  assert.ok(pubHtml.includes('f1') && !pubHtml.includes('secret-id'), `non-timeline events leaked into changed: ${pubHtml}`);

  // App.svelte read-only guard on v2 across handleEditorInput, shouldAutosave, ensureCurrentRevisionSaved, saveUserVersion.
  const appSrc = readFileSync(join(root, 'src', 'packages', 'texture', 'App.svelte'), 'utf8');
  assert.match(appSrc, /function handleEditorInput\(\)\s*\{\s*if\s*\(isEditorReadOnly\s*\|\|\s*isTypedDocument/);
  assert.match(appSrc, /function shouldAutosave\(\)\s*\{[\s\S]*?isTypedDocument[\s\S]*?return false;/);
  assert.match(appSrc, /async function ensureCurrentRevisionSaved[\s\S]*?if\s*\(isTypedDocument[\s\S]*?return currentRevision;/);
  assert.match(appSrc, /async function saveUserVersion\(\)\s*\{\s*if\s*\(isTypedDocument[\s\S]*?return currentRevision;/);
});

// ---------------------------------------------------------------------------------------------------------------- a figure's corpus picture (Capture Desk slice 2)
const PHOTO_ID = `img-${'0123456789abcdef'.repeat(4)}`;
const photoDoc = (figure) => v2([{ type: 'figure', id: 'f1', image: PHOTO_ID, caption: 'Douglas Adams, 1980. Jane Photographer / Wikimedia Commons / CC BY-SA 3.0', alt: 'A portrait', ref: { source_entity_id: 'src1' }, derived_from: [], ...figure }]);
const photoEntities = [{ source_entity_id: 'src1', target: { kind: 'web_url', uri: 'https://commons.wikimedia.org/wiki/File:Adams.jpg' }, display: { title: 'File:Adams.jpg' } }];
const drawPhoto = (figure, entities = photoEntities) => renderTextureV2HTML(photoDoc(figure), entities, { audience: 'public', sourceEntityID: entityID });

test('W9 a figure with a corpus image id draws the platform\'s image route over its plate, with its caption and the credit of its source', () => {
  const html = drawPhoto({});
  assert.match(html, new RegExp(`<img class="v2-photo" src="/api/platform/images/${PHOTO_ID}/web" alt="" loading="lazy" decoding="async" referrerpolicy="no-referrer">`));
  assert.ok(html.indexOf('class="v2-plate"') < html.indexOf('class="v2-photo"'), 'the plate is under the picture');
  assert.ok(words(html).includes('Douglas Adams, 1980. Jane Photographer / Wikimedia Commons / CC BY-SA 3.0'));
  assert.ok(words(html).includes('A portrait'));
  assert.ok(words(html).includes('Source: File:Adams.jpg · commons.wikimedia.org'));
  assert.deepEqual(audit(html), []);
  assert.ok(!html.includes('v2-figure-hero') && !html.includes('data-v2-hero'));
});
test('W9 hero: true is the wider frame, and only a literal true', () => {
  assert.match(drawPhoto({ hero: true }), /<figure class="v2-block v2-figure v2-figure-hero" data-v2-kind="figure" data-v2-hero="true">/);
  for (const hero of [false, 'true', 1, 'yes', null, {}]) assert.ok(!drawPhoto({ hero }).includes('v2-figure-hero'), JSON.stringify(hero));
  assert.deepEqual(audit(drawPhoto({ hero: true })), []);
  // a hero mark on a figure with no picture draws nothing more than the plate
  assert.ok(!drawPhoto({ hero: true, image: 'Reports/chart.png' }).includes('v2-figure-hero'));
});
test('W9 any other image, or no caption, is the plate alone: never a fetch of a model\'s address', () => {
  const hostile = ['https://evil.example/x.png', '//evil.example/x', 'javascript:alert(1)', 'data:image/png;base64,AAAA', 'Reports/chart.png', `sha256:${'a'.repeat(64)}`, PHOTO_ID.slice(0, -1), `${PHOTO_ID}0`, PHOTO_ID.toUpperCase(),
    `${PHOTO_ID}/../../x`, `${PHOTO_ID}?x=1`, `${PHOTO_ID}"><img src=x onerror=alert(1)>`, `${PHOTO_ID}\n`, ` ${PHOTO_ID}`, '', null, 7, { id: PHOTO_ID }];
  for (const image of hostile) {
    const html = drawPhoto({ image });
    assert.ok(!/<img/i.test(html), JSON.stringify(image));
    assert.ok(html.includes('class="v2-plate"'), JSON.stringify(image));
    assert.deepEqual(audit(html), [], JSON.stringify(image));
  }
  for (const caption of ['', '   ', '  ']) assert.ok(!/<img/i.test(drawPhoto({ caption })), JSON.stringify(caption));
  assert.equal(corpusImageId(PHOTO_ID), PHOTO_ID);
  assert.equal(corpusImageURL(PHOTO_ID), `/api/platform/images/${PHOTO_ID}/web`);
  assert.equal(corpusImageURL(`${PHOTO_ID}/x`), '');
  assert.equal(corpusImageURL(undefined), '');
});
test('W9 the credit comes from the figure\'s own source, never from a field, and a source with no address names only its title', () => {
  assert.ok(words(drawPhoto({}, [{ source_entity_id: 'src1', display: { title: 'A title' } }])).includes('Source: A title'));
  const none = drawPhoto({}, []);
  assert.ok(!none.includes('v2-credit'));
  assert.ok(/<img /.test(none));
  // a javascript: source address is no host
  assert.ok(!drawPhoto({}, [{ source_entity_id: 'src1', target: { kind: 'web_url', uri: 'javascript:alert(1)' }, display: { title: 'T' } }]).includes('javascript'));
});
test('W9 a picture that fails to load is hidden and the plate shows; nothing else is touched', () => {
  const page = fakeScenarioPage(draw(everything, 'owner'));
  hydrateTextureV2(page.rootEl);
  assert.equal(typeof page.listeners.error, 'function');
  const photo = { hidden: false, matches: (sel) => sel === 'img.v2-photo' };
  page.listeners.error({ type: 'error', target: photo });
  assert.equal(photo.hidden, true);
  const other = { hidden: false, matches: () => false };
  page.listeners.error({ type: 'error', target: other });
  page.listeners.error({ type: 'error', target: null });
  page.listeners.error({ type: 'error', target: { hidden: false } });
  assert.equal(other.hidden, false);
});

// What this shows is the hand-over only: how the host renderer draws a tier is not tested here.
test('a prose citation is handed to the host renderer with its quote_tier and ref.span unchanged', () => {
  for (const quote_tier of ['exact', 'tolerant_ws_case', 'tolerant_punct']) {
    const attrs = { id: 'r1', source_entity_id: 's1', display_mode: 'numbered_ref', quote_tier, ref: { quote: 'may proceed', span: { start: 4, end: 15, text_hash: `sha256:${'0'.repeat(64)}` } } };
    const body = { schema: TEXTURE_DOC_SCHEMA_V2, doc: { type: 'doc', attrs: { id: 'd' }, content: [{ type: 'paragraph', attrs: { id: 'p1' }, content: [{ type: 'source_ref', attrs: structuredClone(attrs) }] }] } };
    let seen;
    renderTextureV2HTML(body, [{ source_entity_id: 's1' }], { sourceEntityID: entityID, renderProse: (v1) => { seen = v1.doc.content[0].content[0].attrs; return ''; } });
    assert.deepEqual(seen, attrs);
  }
});

test('V4 chart, graph, and scene render safely, obey D1 public filtering, reject v2 schema, and support interactive stepping', () => {
  const v4Case = byName('v4 visualizations');
  const own = draw(v4Case, 'owner');
  const pub = draw(v4Case, 'public');
  for (const kind of ['chart', 'graph', 'scene']) {
    assert.match(own, new RegExp(`data-v2-kind="${kind}"`));
    assert.match(pub, new RegExp(`data-v2-kind="${kind}"`));
  }
  assert.ok(own.includes('Internal alert awaits triage.'));
  assert.ok(!pub.includes('Internal alert awaits triage.'));
  assert.deepEqual(audit(own), []);
  assert.deepEqual(audit(pub), []);

  // v2 schema refuses to draw v4-only blocks and falls back to their plain words.
  const downgraded = renderTextureV2HTML({ ...v4Case.body_doc, schema: TEXTURE_DOC_SCHEMA_V2 }, v4Case.entities, { audience: 'owner', sourceEntityID: entityID });
  assert.ok(!downgraded.includes('data-v2-kind="chart"'));
  assert.ok(downgraded.includes('Published stories per day'));

  // Hostile strings stay escaped across chart, graph, and scene.
  const h = '"><script>alert(1)</script><img src=x onerror=alert(1)>';
  const hostile = renderTextureV2HTML({
    schema: TEXTURE_DOC_SCHEMA_V4,
    doc: {
      type: 'doc',
      content: [
        { type: 'chart', id: h, kind: 'bar', x_mode: 'category', caption: h, y_unit: h, series: [{ id: h, label: h, tone: 'primary', points: [{ x: h, y: 3, label: h }] }], annotations: [{ id: h, x: h, label: h, tone: 'ok' }], derived_from: [] },
        { type: 'graph', id: 'g', layout: 'radial', caption: h, nodes: [{ id: h, label: h, status: 'ok', detail: h }], edges: [{ from: h, to: h, kind: 'flows', label: h }], derived_from: [] },
        { type: 'scene', id: 's', caption: h, fps: 10, duration_frames: 20, cues: [{ id: h, start_frame: 0, end_frame: 20, target_block_id: 'g', focus_ids: [h], spoken_text: h }], derived_from: [] },
      ],
    },
  }, [], { audience: 'owner', sourceEntityID: entityID });
  assert.deepEqual(audit(hostile), []);
  assert.ok(!/<script|<img/i.test(hostile));

  // Interactive chart point selection, graph node selection, and scene frame stepping + scenario override.
  const mkEl = (props = {}) => ({
    attrs: {}, textContent: '', value: '', hidden: false,
    getAttribute(k) { return this.attrs[k] ?? null; },
    setAttribute(k, v) { this.attrs[k] = String(v); },
    hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); },
    closest() { return null; }, matches() { return false; },
    querySelector() { return null; }, querySelectorAll() { return []; },
    ...props,
  });
  const chartReadout = mkEl();
  const chartBtn = mkEl({ attrs: { 'data-v4-chart-point': 'published:0', 'data-v4-detail': 'Day 1: 12 items' } });
  const chartEl = mkEl({ querySelector: (s) => (s === '[data-v4-chart-readout]' ? chartReadout : null), querySelectorAll: () => [chartBtn] });
  chartBtn.closest = (s) => (s === '[data-v4-chart-point]' ? chartBtn : s === '[data-v2-kind="chart"]' ? chartEl : null);

  const graphReadout = mkEl();
  const graphBtn = mkEl({ attrs: { 'data-v4-graph-node': 'ingest', 'data-v4-detail': 'Ingest (ok): Reads sources.' } });
  const graphFocusNode = mkEl({ attrs: { 'data-v4-focus-id': 'ingest' } });
  const graphEl = mkEl({ attrs: { 'data-v4-block': 'vg1' }, querySelector: (s) => (s === '[data-v4-graph-readout]' ? graphReadout : null), querySelectorAll: (s) => (s === '[data-v4-focus-id]' ? [graphFocusNode] : [graphBtn]) });
  graphBtn.closest = (s) => (s === '[data-v4-graph-node]' ? graphBtn : s === '[data-v2-kind="graph"]' ? graphEl : null);

  const scnKey = own.match(/data-v2-scenario="([^"]+)"/)[1];
  const scnInput = mkEl({ value: '4', attrs: { 'data-v2-param': '0' } });
  const scnVal = mkEl();
  const scnOut = mkEl();
  const scnBlock = mkEl({
    attrs: { 'data-v4-block': 'vs1', 'data-v2-scenario': scnKey },
    querySelectorAll: (s) => (s === 'input[data-v2-param]' ? [scnInput] : []),
    querySelector: (s) => (s === '[data-v2-value="0"]' ? scnVal : s === '[data-v2-output="0"]' ? scnOut : null),
  });

  const sceneKey = own.match(/data-v4-scene="([^"]+)"/)[1];
  const sceneFrame = mkEl({ value: '0', matches: (s) => s === '[data-v4-scene-frame]' });
  const sceneClock = mkEl();
  const sceneTarget = mkEl();
  const sceneSpoken = mkEl();
  const cueBtn = mkEl({ attrs: { 'data-v4-scene-cue': 'cue3', 'data-v4-cue-frame': '60' } });
  const sceneEl = mkEl({
    attrs: { 'data-v4-scene': sceneKey },
    querySelector: (s) => ({ '[data-v4-scene-frame]': sceneFrame, '[data-v4-scene-clock]': sceneClock, '[data-v4-scene-target]': sceneTarget, '[data-v4-scene-spoken]': sceneSpoken }[s] ?? null),
    querySelectorAll: () => [cueBtn],
  });
  cueBtn.closest = (s) => (s === '[data-v4-scene-cue]' ? cueBtn : s === '[data-v4-scene]' ? sceneEl : null);
  sceneFrame.closest = (s) => (s === '[data-v4-scene]' ? sceneEl : null);

  const listeners = {};
  const docRoot = {
    addEventListener(type, fn) { listeners[type] = fn; },
    querySelectorAll: (s) => (s === '[data-v4-block]' ? [graphEl, scnBlock] : []),
  };
  hydrateTextureV2(docRoot);
  listeners.click({ type: 'click', target: chartBtn, currentTarget: docRoot });
  assert.equal(chartReadout.textContent, 'Day 1: 12 items');
  assert.equal(chartBtn.getAttribute('data-v4-selected'), 'true');
  listeners.click({ type: 'click', target: graphBtn, currentTarget: docRoot });
  assert.equal(graphReadout.textContent, 'Ingest (ok): Reads sources.');
  assert.equal(graphBtn.getAttribute('data-v4-selected'), 'true');
  // Cue 3 targets scenario vs1 with rate override 8 -> daily output becomes 192 stories.
  listeners.click({ type: 'click', target: cueBtn, currentTarget: docRoot });
  assert.equal(sceneFrame.value, '60');
  assert.equal(sceneSpoken.textContent, 'At rate eight throughput doubles.');
  assert.equal(scnBlock.getAttribute('data-v4-active'), 'true');
  assert.equal(graphEl.getAttribute('data-v4-active'), 'false');
  assert.equal(scnInput.value, '8');
  assert.equal(scnOut.textContent, '192 stories');
  // Scrubbing to frame 10 activates cue 1 on vg1 and focuses ingest node.
  sceneFrame.value = '10';
  listeners.input({ type: 'input', target: sceneFrame, currentTarget: docRoot });
  assert.equal(graphEl.getAttribute('data-v4-active'), 'true');
  assert.equal(graphFocusNode.getAttribute('data-v4-focus'), 'true');
  assert.equal(scnBlock.getAttribute('data-v4-active'), 'false');

  // 1- and 2-category bar charts keep every bar strictly inside plot bounds [padL=28, padL+plotW=346].
  for (const labels of [['Only'], ['Mon', 'Tue']]) {
    const barHtml = renderTextureV2HTML({
      schema: TEXTURE_DOC_SCHEMA_V4,
      doc: {
        type: 'doc',
        content: [{
          type: 'chart', id: 'bar_bounds', kind: 'bar', x_mode: 'category', caption: 'Bars',
          series: [
            { id: 's1', label: 'A', tone: 'primary', points: labels.map((x, idx) => ({ x, y: idx + 2 })) },
            { id: 's2', label: 'B', tone: 'ok', points: labels.map((x, idx) => ({ x, y: idx + 3 })) },
          ],
          derived_from: [{ source_entity_id: 'src_a' }],
        }],
      },
    }, [], { audience: 'public', sourceEntityID: entityID });
    const rects = [...barHtml.matchAll(/<rect class="v4-bar [^"]+"[^>]*x="([^"]+)"[^>]*width="([^"]+)"/g)];
    assert.equal(rects.length, labels.length * 2);
    for (const [, xs, ws] of rects) {
      const x = Number(xs), w = Number(ws);
      assert.ok(x >= 28 && x + w <= 346 && w > 0, `bar out of bounds: x=${x}, w=${w}`);
    }
  }

  // Order-independent publicView preserves forward scene targets and strips hidden-only sources from Scene.derived_from.
  const ordPub = renderTextureV2HTML({
    schema: TEXTURE_DOC_SCHEMA_V4,
    doc: {
      type: 'doc',
      content: [
        { type: 'paragraph', attrs: { id: 'p_intro' }, content: [{ type: 'text', text: 'Intro prose.' }] },
        { type: 'claims', id: 'cl', rows: [
          { id: 'rp', claim: 'Kept.', refs: [{ source_entity_id: 'src_a' }], verdict: 'supported', as_of: '2026-12-25' },
          { id: 'rh', claim: 'Secret.', refs: [{ source_entity_id: 'src_secret' }], verdict: 'partial', as_of: '2026-12-25' },
        ], derived_from: [{ source_entity_id: 'src_a' }, { source_entity_id: 'src_secret' }] },
        { type: 'scene', id: 'sc_early', caption: 'Early', fps: 10, duration_frames: 30, cues: [
          { id: 'q1', start_frame: 0, end_frame: 10, target_block_id: 'p_intro', spoken_text: 'Prose cue.', refs: [{ source_entity_id: 'src_a' }] },
          { id: 'q2', start_frame: 10, end_frame: 20, target_block_id: 'sc_late', spoken_text: 'Forward cue.' },
          { id: 'q3', start_frame: 20, end_frame: 30, target_block_id: 'cl', focus_ids: ['rh'], spoken_text: 'Hidden cue.', refs: [{ source_entity_id: 'src_secret' }] },
        ], derived_from: [{ source_entity_id: 'src_a' }, { source_entity_id: 'src_secret' }] },
        { type: 'scene', id: 'sc_late', caption: 'Late', fps: 10, duration_frames: 10, cues: [
          { id: 'ql', start_frame: 0, end_frame: 10, target_block_id: 'cl', focus_ids: ['rp'], spoken_text: 'Late public.' },
        ], derived_from: [{ source_entity_id: 'src_a' }] },
      ],
    },
  }, [{ source_entity_id: 'src_a' }, { source_entity_id: 'src_secret' }], { audience: 'public', sourceEntityID: entityID });
  assert.ok(ordPub.includes('data-v4-block="p_intro"'), 'plainProse must emit data-v4-block');
  assert.ok(ordPub.includes('Forward cue.') && !ordPub.includes('Hidden cue.') && !ordPub.includes('src_secret'));

  // hydrateTextureV2 applies initial Cue 0 visual highlights without mutating scenario input values.
  const initScnInput = mkEl({ value: '4', attrs: { 'data-v2-param': '0' } });
  const initScnBlock = mkEl({
    attrs: { 'data-v4-block': 'vs1', 'data-v2-scenario': scnKey },
    querySelectorAll: (s) => (s === 'input[data-v2-param]' ? [initScnInput] : []),
  });
  const initSceneCue = mkEl({ attrs: { 'data-v4-scene-cue': 'cue1' } });
  const initSceneEl = mkEl({
    attrs: { 'data-v4-scene': sceneKey },
    querySelectorAll: (s) => (s === '[data-v4-scene-cue]' ? [initSceneCue] : []),
  });
  const initRoot = {
    addEventListener() {},
    querySelectorAll: (s) => (s === '[data-v4-scene]' ? [initSceneEl] : s === '[data-v4-block]' ? [graphEl, initScnBlock] : []),
  };
  hydrateTextureV2(initRoot);
  assert.equal(initSceneCue.getAttribute('data-v4-active'), 'true');
  assert.equal(graphEl.getAttribute('data-v4-active'), 'true');
  assert.equal(initScnInput.value, '4');

  // Re-calling hydrateTextureV2 on a reused root applies initial Cue 0 highlights without duplicating listeners.
  let listenerAdds = 0;
  const reusedCue = mkEl({ attrs: { 'data-v4-scene-cue': 'cue1' } });
  const reusedSceneEl = mkEl({
    attrs: { 'data-v4-scene': sceneKey },
    querySelectorAll: (s) => (s === '[data-v4-scene-cue]' ? [reusedCue] : []),
  });
  let currentScenes = [initSceneEl];
  let currentBlocks = [graphEl, initScnBlock];
  const reusedRoot = {
    addEventListener() { listenerAdds++; },
    querySelectorAll: (s) => (s === '[data-v4-scene]' ? currentScenes : s === '[data-v4-block]' ? currentBlocks : []),
  };
  hydrateTextureV2(reusedRoot);
  assert.equal(listenerAdds, 4);
  currentScenes = [reusedSceneEl];
  currentBlocks = [graphEl];
  hydrateTextureV2(reusedRoot);
  assert.equal(listenerAdds, 4, 'listeners must be attached only once per root');
  assert.equal(reusedCue.getAttribute('data-v4-active'), 'true', 're-render must receive initial Cue 0 highlight');

  // Scrubbing away from an overriding cue (frame 60 -> rate=8) to a cue without overrides (frame 10) resets scenario input to default (4).
  sceneFrame.value = '60';
  listeners.input({ type: 'input', target: sceneFrame, currentTarget: docRoot });
  assert.equal(scnInput.value, '8');
  sceneFrame.value = '10';
  listeners.input({ type: 'input', target: sceneFrame, currentTarget: docRoot });
  assert.equal(scnInput.value, '4');
});

test('V4 publicView strips hidden-claim-only chart annotations, cues, dead charts, derived_from, and keeps prose attrs.id in changed', () => {
  const view = publicView([
    { type: 'paragraph', attrs: { id: 'p_intro' }, content: [{ type: 'text', text: 'Intro.' }] },
    { type: 'claims', id: 'c1', rows: [
      { id: 'r_pub', claim: 'Public.', refs: [{ source_entity_id: 'src_a' }], verdict: 'supported', as_of: '2026-12-25' },
      { id: 'r_priv', claim: 'Hidden.', refs: [{ source_entity_id: 'src_secret' }], verdict: 'partial', as_of: '2026-12-25' },
    ], derived_from: [{ source_entity_id: 'src_a' }, { source_entity_id: 'src_secret' }] },
    { type: 'chart', id: 'ch1', kind: 'bar', x_mode: 'category', caption: 'Kept chart',
      series: [{ id: 's1', label: 'Pub', tone: 'primary', points: [{ x: 'Mon', y: 5, ref: { source_entity_id: 'src_a' } }], ref: { source_entity_id: 'src_a' } }],
      annotations: [
        { id: 'ann_pub', x: 'Mon', label: 'Public ann', tone: 'ok', ref: { source_entity_id: 'src_a' } },
        { id: 'ann_priv', x: 'Mon', label: 'SECRET ANN', tone: 'warn', ref: { source_entity_id: 'src_secret' } },
      ],
      derived_from: [{ source_entity_id: 'src_a' }, { source_entity_id: 'src_secret' }] },
    { type: 'chart', id: 'ch_dead', kind: 'bar', x_mode: 'category', caption: 'Dead chart',
      series: [{ id: 'sd', label: 'Unref', tone: 'neutral', points: [{ x: 'Mon', y: 1 }] }],
      annotations: [{ id: 'ann_only', x: 'Mon', label: 'SECRET DEAD', tone: 'bad', ref: { source_entity_id: 'src_secret' } }],
      derived_from: [{ source_entity_id: 'src_secret' }] },
    { type: 'graph', id: 'g1', layout: 'dag', caption: 'Links',
      nodes: [{ id: 'n_dead', label: 'Dead link', status: 'warn', target_block_id: 'ch_dead' }],
      edges: [], derived_from: [{ source_entity_id: 'src_a' }] },
    { type: 'scene', id: 'sc1', caption: 'Narration', fps: 10, duration_frames: 100,
      cues: [
        { id: 'q_ledger_norefs', start_frame: 0, end_frame: 20, target_block_id: 'c1', spoken_text: 'HIDDEN LEDGER', refs: [{ source_entity_id: 'src_secret' }] },
        { id: 'q_chart_hidden', start_frame: 20, end_frame: 40, target_block_id: 'ch1', spoken_text: 'HIDDEN CHART', refs: [{ source_entity_id: 'src_secret' }] },
        { id: 'q_chart_ann', start_frame: 40, end_frame: 60, target_block_id: 'ch1', focus_ids: ['ann_priv'], spoken_text: 'HIDDEN ANN FOCUS' },
        { id: 'q_dead_chart', start_frame: 60, end_frame: 80, target_block_id: 'ch_dead', spoken_text: 'HIDDEN DEAD CHART' },
        { id: 'q_mixed', start_frame: 80, end_frame: 100, target_block_id: 'ch1', spoken_text: 'Public mixed.', refs: [{ source_entity_id: 'src_a' }, { source_entity_id: 'src_secret' }] },
      ],
      derived_from: [{ source_entity_id: 'src_a' }, { source_entity_id: 'src_secret' }] },
    { type: 'changed', id: 'chg', since: 'r1', added: ['p_intro', 'ch_dead'], reworded: ['p_intro'], retired: ['r_priv'] },
  ]);
  const ch1 = view.find((b) => b.id === 'ch1');
  assert.equal(view.find((b) => b.id === 'ch_dead'), undefined);
  assert.deepEqual(ch1.annotations.map((a) => a.id), ['ann_pub']);
  assert.deepEqual(ch1.derived_from.map((d) => d.source_entity_id), ['src_a']);
  assert.equal(view.find((b) => b.id === 'g1').nodes[0].target_block_id, '');
  const sc1 = view.find((b) => b.id === 'sc1');
  assert.deepEqual(sc1.cues.map((c) => c.id), ['q_mixed']);
  assert.deepEqual(sc1.cues[0].refs.map((r) => r.source_entity_id), ['src_a']);
  assert.deepEqual(sc1.derived_from.map((d) => d.source_entity_id), ['src_a']);
  assert.deepEqual(view.find((b) => b.id === 'chg'), { type: 'changed', id: 'chg', since: 'r1', added: ['p_intro'], reworded: ['p_intro'], retired: [] });
  assert.ok(!JSON.stringify(view).includes('src_secret'));

  const html = renderTextureV2HTML({ schema: TEXTURE_DOC_SCHEMA_V4, doc: { type: 'doc', content: view } }, [{ source_entity_id: 'src_a' }, { source_entity_id: 'src_secret' }], { audience: 'public', sourceEntityID: entityID });
  assert.ok(!html.includes('SECRET') && !html.includes('src_secret') && html.includes('Public mixed.'));
});

test('W9 figure CSS uses natural contain framing, hides failed photos and loaded plates, and defines a real hero veil token', () => {
  const css = readFileSync(join(root, 'src', 'packages', 'texture', 'texture-v2.css'), 'utf8');
  assert.ok(!css.includes('object-fit: cover'));
  assert.ok(!css.includes('aspect-ratio: 3 / 2'));
  assert.ok(!css.includes('aspect-ratio: 16 / 9'));
  assert.ok(!css.includes('--choir-bg-surface'));
  assert.match(css, /\.rendered-doc\s+\.v2-photo\s*\{[^}]*object-fit:\s*contain;/);
  assert.match(css, /\.rendered-doc\s+\.v2-photo\[hidden\]\s*\{[^}]*display:\s*none;/);
  assert.match(css, /\.rendered-doc\s+\.v2-photo-frame\[data-v2-loaded='true'\]\s+\.v2-plate\s*\{[^}]*display:\s*none;/);
  assert.match(css, /\.rendered-doc\s+\.v2-figure-hero\s+\.v2-photo-frame\s*\{[^}]*background:\s*var\(--choir-surface-document\);/);
  assert.match(css, /\.rendered-doc\s+\.v2-figure-hero\s+\.v2-photo-frame::after\s*\{[^}]*var\(--choir-surface-document\)/);
});

test('W9 hydrateTextureV2 toggles data-v2-loaded on photo load, error, and already-complete images', () => {
  const makeFrame = () => {
    const attrs = new Map();
    return {
      attrs,
      setAttribute: (k, v) => attrs.set(k, v),
      removeAttribute: (k) => attrs.delete(k),
    };
  };
  const makePhoto = ({ complete = false, naturalWidth = 0, hidden = false } = {}) => {
    const frame = makeFrame();
    return {
      frame,
      complete,
      naturalWidth,
      hidden,
      matches: (sel) => sel === 'img.v2-photo',
      closest: (sel) => (sel === '.v2-photo-frame' ? frame : null),
    };
  };

  const preloaded = makePhoto({ complete: true, naturalWidth: 800, hidden: false });
  const pending = makePhoto({ complete: false, naturalWidth: 0, hidden: false });
  const failedPreload = makePhoto({ complete: true, naturalWidth: 0, hidden: false });
  const listeners = {};
  const rootEl = {
    addEventListener: (type, fn) => { listeners[type] = fn; },
    querySelectorAll: (sel) => (sel === 'img.v2-photo' ? [preloaded, pending, failedPreload] : []),
  };

  hydrateTextureV2(rootEl);
  assert.equal(preloaded.frame.attrs.get('data-v2-loaded'), 'true');
  assert.equal(pending.frame.attrs.has('data-v2-loaded'), false);
  assert.equal(failedPreload.frame.attrs.has('data-v2-loaded'), false);
  assert.equal(typeof listeners.load, 'function');
  assert.equal(typeof listeners.error, 'function');

  pending.hidden = true;
  listeners.load({ type: 'load', target: pending });
  assert.equal(pending.hidden, false);
  assert.equal(pending.frame.attrs.get('data-v2-loaded'), 'true');

  listeners.error({ type: 'error', target: pending });
  assert.equal(pending.hidden, true);
  assert.equal(pending.frame.attrs.has('data-v2-loaded'), false);

  const otherFrame = makeFrame();
  const other = { hidden: false, matches: () => false, closest: () => otherFrame };
  listeners.load({ type: 'load', target: other });
  listeners.error({ type: 'error', target: other });
  assert.equal(other.hidden, false);
  assert.equal(otherFrame.attrs.has('data-v2-loaded'), false);
});
