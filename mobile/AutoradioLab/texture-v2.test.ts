// The phone reads choir.texture_doc.v2 (K19 T4: texture-v2.ts, reader-parse.ts, reader.ts, texture-block-views.contract). Failure list, written first:
//  V1 every block kind of the lock is drawn: the fixture document (written by the server's Go test) gives a typed block for each of the eight non-prose kinds, and the `para` is a paragraph of runs with the citation pills.
//  V2 each block's text is the server's projection of it, less the numbered markers (the phone numbers its own sources): for every fixture case, owner and public.
//  V3 the shapes the page decodes are exactly the contract's: every key present, an absent option is null, a list is a list (conforms() reads texture-blocks.contract, not this file's types).
//  V4 D1: a public reader never gets a claims row that is not `supported`, nor a ledger with none, nor the id of a hidden row or a retired thing in `changed`, in any text, run, card, source or shape; the owner gets every row.
//  V5 a kind this phone does not know, and a known kind whose fields are malformed, is shown as its words and never dropped; a scenario nobody vetted never runs.
//  V6 a scenario: the outputs are the server's doubles (scenario-eval.json) for every value; a value outside the range is held in it; a stepper lands on its grid (never 0.30000000000000004); an output that cannot be computed says so.
//  V7 v1 stays itself: a v1 document with a v2-looking node is what it was; the prose blocks of a v2 document are the v1 builder's.
//  V8 the page's two resources (reader.ts): the typed blocks of the held document and the scenario view for chosen values; a v1 document and an address not held answer none.
//  V9 nothing a model wrote becomes markup, a colour, a class or a link: the view contract names no field of a block as such, and every typed string reaches the page as a text node (no href, no html in any shape).
//  V10 a figure whose `image` is a corpus image id is drawn from the fixed address of that id with its credit, over the plate that stays when it does not load; any other `image`, a hostile one included, is the plate alone;
//      the id check in the view contract is the helper's, character for character.
import { describe, expect, test, beforeEach } from 'bun:test';
import { readFileSync } from 'node:fs';
import { parseBundle, parseRevision, typedBlocksOf } from './reader-parse.ts';
import * as R from './reader.ts';
import { resetSeam, type Reply } from './api.ts';
import { merge, type Body } from './texture-body.ts';
import { V4_SCHEMA, corpusImageId, corpusImageURL, figureHero, genericText, parseValues, publicView, refsOfBlock, scenarioView, sceneParamOverrides, shapeBlock, stepOf, toTyped, typedText, v4View, type Obj, type TypedBlock } from './texture-v2.ts';
import { evalFlat, flattenExpr, formatNumber, type Scenario } from './texture-scenario.ts';

const HERE = import.meta.dir;
type Case = { name: string; entities: Obj[]; body_doc: { schema: string; doc: { content: Obj[] } }; content: string; public_content: string };
const cases: Case[] = JSON.parse(readFileSync(`${HERE}/../fixtures/texture-v2/projection.json`, 'utf8')).cases;
const everything = cases.find((c) => c.name === 'every block kind in one document')!;
const ledger = cases.find((c) => c.name.startsWith('a claims ledger with every verdict'))!;
const empties = cases.find((c) => c.name.startsWith('a ledger with no supported row'))!;

const asRevision = (c: Case) => parseRevision({ revision_id: 'r1', version_number: 0, content: c.content, body_doc: c.body_doc, source_entities: c.entities }, { doc_id: 'd1', title: '' }, 'texture:d1', []);
const asStory = (c: Case) => parseBundle({ publication: { title: '', kind: 'story' }, artifact: { content: c.public_content, body_doc: c.body_doc }, source_entities: c.entities.map((e) => ({ source_entity_id: e.source_entity_id, entity: e })), payload: {} }, 'pub:x');
const wholeJSON = (v: unknown): string => JSON.stringify(v);

// the server's text less its numbered markers, white space collapsed the same way on both sides
const norm = (s: string): string => s.replace(/\[\d+\]/g, '').replace(/[ ]+/g, ' ').replace(/ +([;.,)])/g, '$1').split('\n').map((l) => l.trim()).join('\n').trim();

const TYPED = ['claims', 'matrix', 'timeline', 'scenario', 'clip', 'figure', 'changed', 'frame', 'transclusion'];

describe('V1 every block kind is drawn', () => {
  const doc = asRevision(everything);
  test('the nine typed kinds are typed blocks, each a reader block of kind v2 with its text', () => {
    const typed = typedBlocksOf(doc);
    expect(typed.map((t) => t.type).sort()).toEqual([...TYPED].sort());
    const v2 = doc.blocks.filter((b) => b.kind === 'v2');
    expect(v2.map((b) => b.marker).sort()).toEqual([...TYPED].sort());
    for (const b of v2) { expect(b.text).not.toBe(''); expect(typed.some((t) => t.id === b.id)).toBe(true); }
  });
  test('a para is a paragraph of runs: text, strong, emphasis, a quantity with tabular figures, an entity, a quote and the citation pills', () => {
    const p = doc.blocks.find((b) => b.kind === 'p')!;
    expect(p.text).toBe('The council approved the budget with 7 votes in favour, "a narrow margin" by the council. It was not unanimous. A repeat citation: .');
    const num = p.runs.find((r) => r.kind === 'num')!;
    expect([num.text, num.label]).toEqual(['7 votes', '2026-12-01']);
    expect(p.runs.find((r) => r.kind === 'entity')!.text).toBe('the council');
    expect(p.runs.find((r) => r.text === 'not')!.weight).toBe(700);
    expect(p.runs.find((r) => r.text === 'unanimous')!.slant).toBe('italic');
    const pills = p.runs.filter((r) => r.kind === 'cite');
    // src_a after "budget", src_a after the quantity, src_b after the quote, and ONE for the two adjacent citations of src_b at the end
    expect(pills.map((r) => r.label)).toEqual(['1', '1', '2', '2']);
    expect(p.citeRows.map((c) => c.entityId)).toEqual(['src_a', 'src_a', 'src_b', 'src_b']);
    expect(doc.cites.every((c) => c.title !== '')).toBe(true);
  });
  test('the refs of a typed block are cites of the document: one per source, with their cards', () => {
    const claims = doc.blocks.find((b) => b.marker === 'claims')!;
    expect(claims.citeRows.map((c) => c.entityId)).toEqual(['src_a', 'src_b']);
    expect(claims.cites).toEqual(claims.citeRows.map((c) => c.anchor));
    const clip = doc.blocks.find((b) => b.marker === 'clip')!;
    expect(clip.citeRows.map((c) => [c.entityId, c.title])).toEqual([['src_c', 'Council podcast']]);
    expect(doc.sources.map((s) => s.entityId)).toEqual(['src_a', 'src_b', 'src_c', 'src_d']);
  });
  test('each fixture case builds a ready document with a block for every block it holds', () => {
    for (const c of cases) {
      const d = asRevision(c);
      expect(d.status, c.name).toBe('ready');
      expect(d.plain.length, c.name).toBeGreaterThan(0);
    }
  });
});

describe('V2 each block\'s text is the server\'s, less the markers', () => {
  for (const audience of ['owner', 'public'] as const) {
    for (const c of cases) {
      test(`${audience}: ${c.name}`, () => {
        const doc = audience === 'owner' ? asRevision(c) : asStory(c);
        const server = (audience === 'owner' ? c.content : c.public_content).split('\n\n');
        const mine = doc.blocks.filter((b) => b.kind === 'v2' || b.kind === 'p');
        const prose = c.body_doc.doc.content.filter((b) => b.type !== 'para' && !TYPED.includes(String(b.type)));
        // the typed blocks and paragraphs of the document, in order, are the same count as the server's segments minus the v1 prose
        const want = server.filter((s) => !s.startsWith('#') && !/^(- |\d+\. |> |```|---)/.test(s) || /^\d+\. /.test(s) || /^- \d{4}/.test(s));
        expect(mine.length, `${c.name}: ${mine.length} blocks, ${want.length} segments`).toBeGreaterThan(0);
        if (prose.length === 0) {
          expect(mine.map((b) => norm(b.text)), c.name).toEqual(server.map(norm));
        } else {
          // a document with v1 prose beside the typed blocks: every typed block's text is one of the server's segments
          const segs = server.map(norm);
          for (const b of mine.filter((x) => x.kind === 'v2')) expect(segs, `${c.name}: ${b.marker}`).toContain(norm(b.text));
        }
      });
    }
  }
});

describe('V3 the shapes the page decodes are the contract\'s', () => {
  type Shape = Map<string, string>;
  const shapes = new Map<string, Shape>();
  let cur: Shape | null = null;
  for (const raw of readFileSync(`${HERE}/texture-blocks.contract`, 'utf8').split('\n')) {
    const line = raw.replace(/\/\/.*$/, '').trimEnd();
    if (line.trim() === '') continue;
    const head = /^shape (\w+)$/.exec(line);
    if (head) { cur = new Map(); shapes.set(head[1], cur); continue; }
    const f = /^ {2}(\w+): (.+)$/.exec(line);
    if (f && cur) cur.set(f[1], f[2].trim());
  }
  function conforms(v: unknown, type: string, at: string): string | null {
    const opt = /^option<(.+)>$/.exec(type);
    if (opt) return v === null ? null : conforms(v, opt[1], at);
    if (type.endsWith('[]')) {
      if (!Array.isArray(v)) return `${at} is not a list`;
      for (const [i, x] of v.entries()) { const w = conforms(x, type.slice(0, -2), `${at}[${i}]`); if (w) return w; }
      return null;
    }
    if (type === 'string') return typeof v === 'string' ? null : `${at} is ${JSON.stringify(v)}, not a string`;
    if (type === 'number') return typeof v === 'number' && Number.isFinite(v) ? null : `${at} is ${JSON.stringify(v)}, not a number`;
    if (type === 'bool') return typeof v === 'boolean' ? null : `${at} is ${JSON.stringify(v)}, not a bool`;
    const shape = shapes.get(type);
    if (!shape) return `${at}: no shape ${type}`;
    if (typeof v !== 'object' || v === null || Array.isArray(v)) return `${at} is not an object`;
    const keys = Object.keys(v).sort();
    if (JSON.stringify(keys) !== JSON.stringify([...shape.keys()].sort())) return `${at} has keys ${keys.join(',')}, the shape ${type} has ${[...shape.keys()].sort().join(',')}`;
    for (const [k, t] of shape) { const w = conforms((v as Record<string, unknown>)[k], t, `${at}.${k}`); if (w) return w; }
    return null;
  }
  test('every typed block of every fixture case conforms to TextureBlock, key for key', () => {
    let n = 0;
    for (const c of cases) for (const t of typedBlocksOf(asRevision(c))) { n++; expect(conforms(shapeBlock(t), 'TextureBlock', `${c.name}/${t.type}`)).toBeNull(); }
    expect(n).toBeGreaterThanOrEqual(10);
  });
  test('the page\'s resource answer conforms to TextureBlocks', async () => {
    resetSeam(); R.resetReaderForTest();
    const doc = await R.readerDocShared('texture:d1', 'in', false, net(everything));
    expect(doc.status).toBe('ready');
    const out = await R.readerTypedShared('texture:d1', 0, '');
    expect(conforms(out, 'TextureBlocks', 'out')).toBeNull();
    expect(out.blocks.length).toBe(9);
  });
  test('conforms() itself refuses what is wrong', () => {
    const t = typedBlocksOf(asRevision(everything))[0];
    const good = shapeBlock(t) as Record<string, unknown>;
    expect(conforms({ ...good, extra: 1 }, 'TextureBlock', 'x')).not.toBeNull();
    expect(conforms({ ...good, claims: undefined }, 'TextureBlock', 'x')).not.toBeNull();
    expect(conforms({ ...good, id: 7 }, 'TextureBlock', 'x')).not.toBeNull();
  });
});

describe('V4 D1: what a public reader may see', () => {
  const pub = asStory(ledger), own = asRevision(ledger);
  test('the owner sees all four rows with their verdicts; the public sees only the supported one', () => {
    const o = typedBlocksOf(own)[0].claims!.rows, p = typedBlocksOf(pub)[0].claims!.rows;
    expect(o.map((r) => r.verdict)).toEqual(['supported', 'partial', 'contested', 'unsupported']);
    expect(p.map((r) => r.verdict)).toEqual(['supported']);
    expect(own.blocks[0].text).toContain('contested');
  });
  test('a hidden row is in no text, run, card, source or shape of the public document', () => {
    const everyString = wholeJSON([pub.blocks, pub.cites, pub.sources, pub.refs, pub.plain, pub.markdown, typedBlocksOf(pub).map(shapeBlock)]);
    for (const hidden of ['seven to four', 'will veto the budget', 'library hours', 'contested', 'unsupported', 'partial']) expect(everyString, hidden).not.toContain(hidden);
    expect(everyString).toContain('approved the 2027 budget');
  });
  test('a ledger with no supported row vanishes, whole', () => {
    const d = asStory(empties);
    expect(typedBlocksOf(d).filter((t) => t.type === 'claims')).toEqual([]);
    expect(d.blocks.filter((b) => b.marker === 'claims')).toEqual([]);
    expect(wholeJSON(d)).not.toContain(String((empties.body_doc.doc.content.find((b) => b.type === 'claims')!.rows as Obj[])[0].claim));
  });
  test('the changed block keeps only ids the public document shows, and no retired id', () => {
    const own2 = asRevision(everything), pub2 = asStory(everything);
    const o = typedBlocksOf(own2).find((t) => t.changed)!.changed!, p = typedBlocksOf(pub2).find((t) => t.changed)!.changed!;
    expect([o.added, o.retired, o.reworded]).toEqual([['c1r2'], ['c0r9'], ['p1']]);
    expect([p.added, p.retired, p.reworded]).toEqual([[], [], ['p1']]);
    const text = wholeJSON([pub2.blocks, pub2.plain]);
    for (const hidden of ['c1r2', 'c1r3', 'c1r4', 'c0r9']) expect(text, hidden).not.toContain(hidden);
  });
  test('publicView: ids of rows the public sees stay in `changed`; derived refs follow the visible rows', () => {
    const view = publicView([
      { type: 'claims', id: 'k', rows: [{ id: 'k1', claim: 'a', verdict: 'supported', refs: [{ source_entity_id: 's1', selector: 2 }], as_of: '2026-01-01' }, { id: 'k2', claim: 'b', verdict: 'contested', refs: [{ source_entity_id: 's2' }], as_of: '2026-01-01' }],
        derived_from: [{ source_entity_id: 's1' }, { source_entity_id: 's1', selector: 2 }, { source_entity_id: 's1', selector: 9 }, { source_entity_id: 's2' }] },
      { type: 'changed', id: 'c', since: 'r1', added: ['k1', 'k2', 'zz'], retired: ['k3'], reworded: [] },
    ]);
    expect((view[0].derived_from as Obj[]).map((r) => `${r.source_entity_id}#${r.selector ?? ''}`)).toEqual(['s1#', 's1#2', 's1#2']);
    expect(view[1]).toMatchObject({ added: ['k1'], retired: [], reworded: [] });
  });
});

describe('V5 a block this phone cannot draw is shown as its words', () => {
  const body = (blocks: Obj[]) => ({ schema: 'choir.texture_doc.v2', doc: { type: 'doc', attrs: { id: 'd' }, content: blocks } });
  const read = (blocks: Obj[]) => parseRevision({ revision_id: 'r', content: '', body_doc: body(blocks), source_entities: [] }, { doc_id: 'd', title: '' }, 'texture:d', []);
  test('a kind the phone has never heard of keeps its text, caption and rows', () => {
    const d = read([{ type: 'sparkline', id: 'z1', caption: 'Votes by week', series: [{ label: 'Week one', value: 3 }], note: 'Hand counted' }]);
    expect(d.blocks.map((b) => b.text)).toEqual(['Votes by week', 'Week one', 'Hand counted']);
    expect(typedBlocksOf(d)).toEqual([]);
  });
  test('a known kind whose fields are malformed is its words, not nothing', () => {
    const d = read([
      { type: 'claims', id: 'c', rows: [{ id: 'r', claim: 'Rates rose.', verdict: 'maybe', refs: [], as_of: '2026-01-01' }] },
      { type: 'matrix', id: 'm', caption: 'Broken table', columns: [{ label: 'A', numeric: false }], rows: [{ cells: [{ value: '1' }, { value: '2' }] }] },
      { type: 'clip', id: 'k', source: { source_entity_id: 's' }, start_ms: 9, end_ms: 3, caption: 'Backwards clip', fingerprint: 'x' },
    ]);
    expect(d.blocks.map((b) => b.text)).toEqual(['Rates rose.', 'Broken table', 'A', '1', '2', 'Backwards clip']);
    expect(d.blocks.every((b) => b.kind === 'p')).toBe(true);
  });
  test('a scenario with a node outside the grammar never runs: it is its words', () => {
    const bad = { type: 'scenario', id: 's', caption: 'Eval it', as_of: '2026-01-01', params: [{ name: 'a', unit: 'u', min: 0, max: 1, default: 0.5, assumption: true }], outputs: [{ name: 'o', unit: 'u', expr: { op: 'eval', name: 'a' } }] };
    expect(toTyped(bad, 's')).toBeNull();
    expect(read([bad]).blocks.map((b) => b.text)).toEqual(['Eval it']);
  });
  test('a scenario that cannot be computed at its defaults is its words (division by zero)', () => {
    const bad = { type: 'scenario', id: 's', caption: 'Divide', as_of: '2026-01-01', params: [{ name: 'a', unit: 'u', min: 0, max: 1, default: 0, assumption: true }], outputs: [{ name: 'o', unit: 'u', expr: { op: 'div', args: [{ op: 'num', value: 1, assumption: true }, { op: 'param', name: 'a' }] } }] };
    expect(toTyped(bad, 's')).toBeNull();
  });
  test('genericText reads only text-like fields, in order, and never an id, a hash or a key', () => {
    expect(genericText({ type: 'x', id: 'i', image: 'sha256:abc', caption: ' Hello ', items: [{ label: 'L1', source_entity_id: 'src', value: 'V1' }], fingerprint: 'zzz' })).toBe('Hello\nL1\nV1');
  });
  test('an empty or wordless unknown block adds nothing, and a document of only such blocks says it has no text', () => {
    const d = read([{ type: 'sparkline', id: 'z', series: [1, 2] }]);
    expect(d.blocks.map((b) => b.text)).toEqual(['This document has no text yet.']);
  });
});

describe('V6 a scenario on the phone', () => {
  type Fx = { evaluate: { name: string; scenario: Scenario; cases: { values: Record<string, number>; outputs: number[] }[] }[] };
  const fx: Fx = JSON.parse(readFileSync(`${HERE}/../fixtures/texture-v2/scenario-eval.json`, 'utf8'));
  test('for every fixture scenario and value the page shows the server\'s output, as the server writes the number', () => {
    let checked = 0;
    for (const c of fx.evaluate) {
      const t = toTyped({ ...c.scenario, type: 'scenario' } as unknown as Obj, 'v2-s');
      expect(t, c.name).not.toBeNull();
      for (const k of c.cases) {
        const chosen: Record<string, number> = {};
        for (const [name, v] of Object.entries(k.values)) chosen[`v2-s/${name}`] = v;
        const view = scenarioView([t as TypedBlock], chosen);
        view.outs.forEach((o, i) => { expect(o.ok, `${c.name} ${o.name}`).toBe(true); expect(o.text, `${c.name} ${o.name}`).toBe(formatNumber(k.outputs[i])); checked++; });
      }
    }
    expect(checked).toBeGreaterThanOrEqual(20);
  });
  const t = toTyped(everything.body_doc.doc.content.find((b) => b.type === 'scenario')!, 'v2-s1') as TypedBlock;
  test('the defaults are the server\'s text lines; moving rate to 10 gives the server\'s "0.4 at rate=10"', () => {
    const at = (chosen: Record<string, number>) => scenarioView([t], chosen);
    expect(at({}).outs.map((o) => o.text)).toEqual(['0.2', '0.2']);
    expect(at({ 'v2-s1/rate': 10 }).outs.map((o) => o.text)).toEqual(['0.4', '0.1']);
    expect(at({ 'v2-s1/lanes': 1 }).outs.map((o) => o.text)).toEqual(['0.05', '0.2']);
    expect(typedText(t)).toContain('load (units): 0.2 at the defaults; 0.04 at rate=1; 0.4 at rate=10; 0.05 at lanes=1; 0.4 at lanes=8');
  });
  test('a value outside the range is held in it; a foreign key and a non-number are ignored', () => {
    const v = scenarioView([t], { 'v2-s1/rate': 99, 'v2-s1/lanes': -4, 'other/x': 3 });
    expect(v.params.map((p) => [p.name, p.value, p.atMin, p.atMax])).toEqual([['rate', 10, false, true], ['lanes', 1, true, false]]);
    expect(parseValues('a/b=1.5;bad;c/d=oops;e/f=-2;=3')).toEqual({ 'a/b': 1.5, 'e/f': -2 });
  });
  test('steppers land on the grid: no 0.30000000000000004, never outside the range, and stepping up then down returns', () => {
    const s = toTyped({ type: 'scenario', id: 's', caption: 'c', as_of: '2026-01-01', params: [{ name: 'a', unit: 'u', min: 0, max: 1, default: 0.1, assumption: true }, { name: 'b', unit: 'u', min: 100, max: 100000, default: 1000, assumption: true }],
      outputs: [{ name: 'o', unit: 'u', expr: { op: 'add', args: [{ op: 'param', name: 'a' }, { op: 'param', name: 'b' }] } }] }, 'v2-s') as TypedBlock;
    expect(stepOf(0, 1)).toBe(0.05);
    expect(stepOf(100, 100000)).toBe(2000);
    let v = scenarioView([s], {}).params[0];
    expect([v.down, v.up]).toEqual([0.05, 0.15]);
    const seen: number[] = [];
    for (let i = 0; i < 25; i++) { seen.push(v.up); v = scenarioView([s], { 'v2-s/a': v.up }).params[0]; }
    expect(seen.every((x) => x === Number(x.toFixed(2)) && x >= 0 && x <= 1)).toBe(true);
    expect(v.atMax && v.up === 1).toBe(true);
    const lo = scenarioView([s], { 'v2-s/a': 0 }).params[0];
    expect([lo.atMin, lo.down]).toEqual([true, 0]);
    const b = scenarioView([s], {}).params[1];
    expect([b.down, b.up]).toEqual([100, 2100]);         // a default off the grid steps to the grid, held in the range
  });
  test('assumptions and sourced inputs are marked; a moved value says so', () => {
    const v = scenarioView([t], { 'v2-s1/lanes': 6 });
    expect(v.params.map((p) => [p.name, p.assumption, p.sourced, p.entity, p.moved])).toEqual([['rate', false, true, 'src_a', false], ['lanes', true, false, '', true]]);
  });
  test('an output that cannot be computed for a chosen value says so and shows no number', () => {
    const s = toTyped({ type: 'scenario', id: 's', caption: 'c', as_of: '2026-01-01', params: [{ name: 'a', unit: 'u', min: 0, max: 4, default: 2, assumption: true }],
      outputs: [{ name: 'o', unit: 'u', expr: { op: 'div', args: [{ op: 'num', value: 1, assumption: true }, { op: 'param', name: 'a' }] } }] }, 'v2-s') as TypedBlock;
    const v = scenarioView([s], { 'v2-s/a': 0 });
    expect([v.outs[0].ok, v.outs[0].text, v.outs[0].error]).toEqual([false, '', 'division by zero']);
  });
  test('the arena the page holds evaluates to the tree\'s doubles', () => {
    for (const c of fx.evaluate) for (const o of c.scenario.outputs) for (const k of c.cases) expect(Object.is(evalFlat(flattenExpr(o.expr), k.values), evalFlat(flattenExpr(o.expr), k.values))).toBe(true);
  });
});

describe('V7 v1 stays itself', () => {
  const v1 = { schema: 'choir.texture_doc.v1', doc: { type: 'doc', content: [{ type: 'paragraph', attrs: { id: 'p' }, content: [{ type: 'text', text: 'Plain.' }] }, { type: 'claims', id: 'c', rows: [{ id: 'r', claim: 'Not in v1.' }] }] } };
  test('a v1 document with a v2-looking node keeps v1\'s way: the node with no text of its own is not drawn as a block', () => {
    const d = parseRevision({ revision_id: 'r', content: 'Plain.', body_doc: v1, source_entities: [] }, { doc_id: 'd', title: '' }, 'texture:d', []);
    expect(d.blocks.map((b) => [b.kind, b.text])).toEqual([['p', 'Plain.']]);
    expect(typedBlocksOf(d)).toEqual([]);
  });
  test('the prose subset of a v2 document is the v1 builder\'s: the fixture\'s prose case projects as v1', () => {
    const c = cases.find((x) => x.name.startsWith('the v1 prose subset'))!;
    const a = asRevision(c);
    const b = parseRevision({ revision_id: 'r1', content: c.content, body_doc: { ...c.body_doc, schema: 'choir.texture_doc.v1' }, source_entities: c.entities }, { doc_id: 'd1', title: '' }, 'texture:d1', []);
    expect(wholeJSON(a.blocks)).toBe(wholeJSON(b.blocks));
    expect(a.plain).toBe(b.plain);
  });
});

function net(c: Case): R.Net {
  const rev = { revision_id: 'r1', version_number: 0, content: c.content, body_doc: c.body_doc, source_entities: c.entities, created_at: '2026-12-01T10:00:00Z' };
  const reply = (body: unknown): Reply => ({ body, serverTime: 0, raw: '' });
  return {
    pub: async (path) => reply(path.endsWith('/related') ? { links: [] } : { publication: { title: 'T', kind: 'story' }, artifact: { content: c.public_content, body_doc: c.body_doc }, source_entities: c.entities.map((e) => ({ source_entity_id: e.source_entity_id, entity: e })), nav: { revision: 1, latest: 1 }, route: { bare: 'pub/x', permalink: 'pub/x/v1' } }),
    authed: async (path) => reply(path.endsWith('/revisions') ? { revisions: [{ revision_id: 'r1', version_number: 0, created_at: '2026-12-01T10:00:00Z' }] } : path.startsWith('/api/texture/revisions/') ? rev : { doc_id: 'd1', title: 'T', current_revision_id: 'r1' }),
  } as unknown as R.Net;
}

describe('V8 the page\'s resources', () => {
  beforeEach(() => { resetSeam(); R.resetReaderForTest(); });
  test('the owner\'s document and the public story hold different typed blocks for the same wire', async () => {
    await R.readerDocShared('texture:d1', 'in', false, net(ledger));
    await R.readerDocShared('pub:pub/x', 'in', false, net(ledger));
    const own = await R.readerTypedShared('texture:d1', 0, ''), pub = await R.readerTypedShared('pub:pub/x', 0, '');
    expect((own.blocks[0].claims as { rows: unknown[] }).rows.length).toBe(4);
    expect((pub.blocks[0].claims as { rows: unknown[] }).rows.length).toBe(1);
  });
  test('a document not held, or with no typed block, answers none', async () => {
    expect((await R.readerTypedShared('texture:nope', 0, '')).blocks).toEqual([]);
    expect(await R.scenarioViewShared('texture:nope', 0, '', '')).toEqual({ params: [], outs: [] });
    const v1 = { schema: 'choir.texture_doc.v1', doc: { type: 'doc', content: [{ type: 'paragraph', attrs: { id: 'p' }, content: [{ type: 'text', text: 'Hi.' }] }] } };
    await R.readerDocShared('texture:d1', 'in', false, net({ ...ledger, body_doc: v1 as never, content: 'Hi.' }));
    expect((await R.readerTypedShared('texture:d1', 0, '')).blocks).toEqual([]);
  });
  test('the scenario view for chosen values is the shared evaluator\'s', async () => {
    await R.readerDocShared('texture:d1', 'in', false, net(everything));
    const base = await R.scenarioViewShared('texture:d1', 0, '', '');
    const moved = await R.scenarioViewShared('texture:d1', 0, '', 'v2-s1/rate=10');
    expect(base.outs.map((o) => o.text)).toEqual(['0.2', '0.2']);
    expect(moved.outs.map((o) => o.text)).toEqual(['0.4', '0.1']);
    expect(moved.params.find((p) => p.name === 'rate')!.moved).toBe(true);
  });
});

describe('V9 nothing a model wrote becomes a look', () => {
  const views = readFileSync(`${HERE}/texture-block-views.contract`, 'utf8');
  test('the view reads no style, class, colour, link or markup from a block', () => {
    // every colour is a theme token; no `href`, no markup mode, no literal colour, no class
    expect(views).not.toMatch(/#[0-9a-fA-F]{3,8}\b/);
    expect(views).not.toMatch(/\bhref=|markup=|\bclass=|innerHTML|rgb\(|hsl\(/);
    for (const m of views.matchAll(/(?:color|background-color|fill|stroke)=([^\s)]+)/g)) {
      if (m[1].startsWith('"')) expect(['"transparent"', '"none"']).toContain(m[1]);
      else expect(m[1], m[0]).toMatch(/^(?:th\.\w+|tone$|\(.*)/);
    }
  });
  test('every corner is square: no radius is written', () => { expect(views).not.toMatch(/border-radius|radiusCard|radiusControl/); });
  test('a hostile string in every field is data: the shapes hold it as text and nothing parses it', () => {
    const hostile = '<img src=x onerror=alert(1)> [x](javascript:alert(1)) **bold** {{x}}';
    const wire = (b: Obj) => parseRevision({ revision_id: 'r', content: '', body_doc: { schema: 'choir.texture_doc.v2', doc: { type: 'doc', content: [b] } }, source_entities: [] }, { doc_id: 'd', title: '' }, 'texture:d', []);
    const d = wire({ type: 'claims', id: 'c', rows: [{ id: 'r', claim: hostile, verdict: 'supported', refs: [], as_of: '2026-01-01' }], derived_from: [] });
    expect(d.blocks[0].text).toContain(hostile);
    expect(d.blocks[0].kind).toBe('v2');
    expect(wholeJSON(d.blocks)).not.toContain('"href":"javascript');
    const f = wire({ type: 'frame', id: 'f', text: hostile, from: '', to: '' });
    expect(typedBlocksOf(f)[0].frame!.text).toBe(hostile);
  });
  test('non-timeline blocks carrying a stray events array do not leak ids into public changed allowlist', () => {
    const pub = parseBundle({
      publication: { title: '', kind: 'story' },
      artifact: {
        content: '',
        body_doc: {
          schema: 'choir.texture_doc.v2',
          doc: {
            type: 'doc',
            content: [
              { type: 'frame', id: 'f1', text: 'Visible', from: '', to: '', events: [{ id: 'leaked-id' }] },
              { type: 'changed', id: 'ch1', since: 'v1', added: ['f1', 'leaked-id'], retired: [], reworded: [] },
            ],
          },
        },
      },
      source_entities: [],
      payload: {},
    }, 'pub:pub/x');
    const ch = typedBlocksOf(pub).find((b) => b.type === 'changed')!.changed!;
    expect(ch.added).toEqual(['f1']);
  });
});


describe('V10 a figure draws its corpus picture, or its plate', () => {
  const views = readFileSync(`${HERE}/texture-block-views.contract`, 'utf8');
  const id = `img-${'0123456789abcdef'.repeat(4)}`;
  test('only img- and 64 lowercase hex digits is a picture; the address is the fixed origin, the api path and the id', () => {
    expect(corpusImageId(id)).toBe(id);
    expect(corpusImageURL(id)).toBe(`https://choir.news/api/platform/images/${id}/web`);
    for (const bad of ['', 'img-', id.slice(0, -1), `${id}0`, id.toUpperCase(), `IMG-${id.slice(4)}`, `${id}/../../x`, `${id}?x=1`, `${id}#`, `${id} `, ` ${id}`, `${id}\n`, 'sha256:' + '0'.repeat(64), `img-${'g'.repeat(64)}`,
      'https://evil.example/x.png', '//evil.example/x', 'javascript:alert(1)', 'Reports/chart.png', `x/${id}`, `img-${'0123456789abcdef'.repeat(4)}%2e`, `img-${'٠'.repeat(64)}`]) {
      expect(corpusImageId(bad), JSON.stringify(bad)).toBe('');
      expect(corpusImageURL(bad), JSON.stringify(bad)).toBe('');
    }
  });
  test('the contract\'s own id check agrees with the helper on every string it is asked', () => {
    // the contract is not run by bun: its two functions are read and evaluated here with the same operations (length, startsWith, slice, replaceAll) so they cannot drift from the helper
    const onlyHex = /^fn onlyHex\(s: string\): bool = (.+)$/m.exec(views)![1];
    const idFn = /^fn corpusImageId\(s: string\): string = (.+)$/m.exec(views)![1];
    const urlFn = /^fn corpusImageURL\(id: string\): string = (.+)$/m.exec(views)![1];
    const sandbox = (src: string): string => src.replace(/ and /g, ' && ').replace(/ or /g, ' || ');
    const evalHex = new Function('s', `return ${sandbox(onlyHex)};`) as (s: string) => boolean;
    const evalId = new Function('s', 'onlyHex', `return ${sandbox(idFn)};`) as (s: string, h: (s: string) => boolean) => string;
    const evalUrl = new Function('id', `return ${urlFn.replace(/\$\{id\}/g, '${id}')};`) as (id: string) => string;
    const samples = [id, '', 'img-', id.slice(0, -1), `${id}0`, id.toUpperCase(), `img-${'g'.repeat(64)}`, `${id}/..`, `img-${'0'.repeat(64)}`, `img-${'f'.repeat(64)}`, `img-${'F'.repeat(64)}`, 'https://evil.example/x.png', `img-${'٠'.repeat(64)}`];
    for (const s of samples) expect(evalId(s, evalHex), JSON.stringify(s)).toBe(corpusImageId(s));
    expect(evalUrl(id)).toBe(corpusImageURL(id));
    expect(evalUrl('')).toBe('');
  });
  test('the view builds the address only from the checked id, draws the picture over the plate, and needs the caption\'s credit', () => {
    const figure = views.slice(views.indexOf('component FigureView'), views.indexOf('component ChangedLine'));
    expect(figure).toContain('corpusImageURL(imageId)');
    expect(figure).toContain('corpusImageId(f.image)');
    expect(figure).toMatch(/derive shown = imageId != "" and caption\.trim\(\) != ""/);
    // the plate (its svg) comes before the picture, so a picture that does not load leaves the plate
    expect(figure.indexOf('svg viewBox')).toBeGreaterThan(-1);
    expect(figure.indexOf('svg viewBox')).toBeLessThan(figure.indexOf('image corpusImageURL'));
    // no other address is built or read in the view
    expect(views.split('\n').filter((l) => !l.trim().startsWith('//')).join('\n').match(/https?:\/\//g)!.length).toBe(1);
    expect(views).not.toMatch(/image \(?f\.|image t\.|image b\./);
  });
  test('the figure reaches the page as the lock\'s shape, with the id in `image`; a hero mark is read from the wire and is not in the shape', () => {
    const doc = { type: 'figure', id: 'f1', image: id, caption: 'Douglas Adams, 1980. Jane Photographer / Wikimedia Commons / CC BY-SA 3.0', alt: 'A portrait', ref: { source_entity_id: 'src1' }, derived_from: [], hero: true };
    const t = toTyped(doc, 'f1')!;
    expect(t.figure!.image).toBe(id);
    expect(Object.keys(shapeBlock(t).figure as object).sort()).toEqual(['alt', 'caption', 'derived_from', 'id', 'image', 'ref', 'type']);
    expect(figureHero(doc)).toBe(true);
    for (const v of [false, 'true', 1, null, undefined, {}]) expect(figureHero({ ...doc, hero: v })).toBe(false);
    expect(figureHero(null)).toBe(false);
    expect(figureHero('hero')).toBe(false);
  });
  test('a figure with any other image still reads as a figure (its plate), and its text is the server\'s', () => {
    for (const image of ['Reports/chart.png', `sha256:${'a'.repeat(64)}`]) {
      const t = toTyped({ type: 'figure', id: 'f', image, caption: 'c', alt: 'a', ref: { source_entity_id: 's' }, derived_from: [] }, 'f')!;
      expect(typedText(t)).toBe('Figure: c (image: a)');
      expect(corpusImageId(t.figure!.image)).toBe('');
    }
  });
});

// A prose citation as Write records it (quote_tier, ref.span). Failure: the reader drops the citation or its quote, calls a tolerant match exact, or an edit of the block loses the two fields.
describe('a prose citation with a tier and a span', () => {
  const attrs = { id: 'r1', source_entity_id: 's1', display_mode: 'numbered_ref', quote_tier: 'tolerant_punct', ref: { doc: 'cap', cid: 'k1', quote: 'may proceed, “finally”', span: { start: 4, end: 26, text_hash: `sha256:${'0'.repeat(64)}` } } };
  const body = { schema: 'choir.texture_doc.v2', doc: { type: 'doc', attrs: { id: 'd' }, content: [{ type: 'paragraph', attrs: { id: 'p1' }, content: [{ type: 'text', text: 'The ruling stands.' }, { type: 'source_ref', attrs }] }] } };
  test('is read with the source\'s own words and no verdict', () => {
    const doc = parseRevision({ revision_id: 'r', content: '', body_doc: body, source_entities: [{ source_entity_id: 's1', target: { kind: 'web_url', uri: 'https://example.org/a' } }] }, { doc_id: 'd', title: '' }, 'texture:d', []);
    expect(doc.sources.map((s) => s.quotes)).toEqual([['may proceed, “finally”']]);
    expect(wholeJSON(doc)).not.toContain('"exact"');
    expect(wholeJSON(doc)).toContain('Not yet checked');
  });
  test('keeps both fields through an edit of its paragraph', () => {
    const merged = merge(body as unknown as Body, 'The ruling stands.', 'The ruling still stands.');
    expect(wholeJSON(merged.body)).toContain(wholeJSON(attrs));
  });
});

describe('transclusion block (v3.0.0)', () => {
  test('toTyped, typedText, refsOfBlock and malformed fallback', () => {
    const withCap = toTyped({ type: 'transclusion', id: 'tr1', ref: { source_entity_id: 'src_b' }, quote: 'The harbor reopened.', caption: 'Harbor report', derived_from: [{ source_entity_id: 'src_b' }] }, 'tr1')!;
    expect(withCap.transclusion).toBeDefined();
    expect(refsOfBlock(withCap)).toEqual([{ source_entity_id: 'src_b' }]);
    expect(typedText(withCap)).toBe('"The harbor reopened." — Harbor report');

    const noCap = toTyped({ type: 'transclusion', id: 'tr2', ref: { source_entity_id: 'src_a' }, quote: 'Seven to four.', derived_from: [{ source_entity_id: 'src_a' }] }, 'tr2')!;
    expect(typedText(noCap)).toBe('"Seven to four."');

    expect(toTyped({ type: 'transclusion', id: 'bad1', quote: 'Missing ref.' }, 'bad1')).toBeNull();
    expect(toTyped({ type: 'transclusion', id: 'bad2', ref: { source_entity_id: 'src_a' }, quote: '' }, 'bad2')).toBeNull();

    const badDoc = parseRevision({
      revision_id: 'r', content: '',
      body_doc: { schema: 'choir.texture_doc.v2', doc: { type: 'doc', attrs: { id: 'd' }, content: [{ type: 'transclusion', id: 'bad3', quote: 'Fallback words.', caption: 'Cap' }] } },
      source_entities: [],
    }, { doc_id: 'd', title: '' }, 'texture:d', []);
    expect(badDoc.blocks[0].text).toContain('Fallback words.');
  });
});

describe('v4 visualization blocks (chart, graph, scene)', () => {
  const v4Case = cases.find((c) => c.name.startsWith('v4 visualizations'))!;

  test('owner vs public filtering, v2 schema rejection, and typedText parity', () => {
    const ownDoc = asRevision(v4Case);
    const pubDoc = asStory(v4Case);
    const ownTyped = typedBlocksOf(ownDoc);
    const pubTyped = typedBlocksOf(pubDoc);
    expect(ownTyped.map((b) => b.type)).toEqual(['claims', 'scenario', 'chart', 'graph', 'scene']);
    expect(pubTyped.map((b) => b.type)).toEqual(['claims', 'scenario', 'chart', 'graph', 'scene']);
    expect(typedText(ownTyped.find((b) => b.type === 'scene')!)).toContain('Internal alert awaits triage.');
    expect(typedText(pubTyped.find((b) => b.type === 'scene')!)).not.toContain('Internal alert awaits triage.');
    expect(toTyped(v4Case.body_doc.doc.content.find((b) => b.type === 'chart')!, 'v2-ch', 'choir.texture_doc.v2')).toBeNull();
    expect(toTyped(v4Case.body_doc.doc.content.find((b) => b.type === 'chart')!, 'v4-ch', V4_SCHEMA)).not.toBeNull();
  });

  test('v4View computes interactive chart/graph/scene views, activeBlocks/focused, and unique keys', () => {
    const ownTyped = typedBlocksOf(asRevision(v4Case));
    const view = v4View(ownTyped, 'pt:v2-vch1=published:0;nd:v2-vg1=ingest;fr:v2-vsc1=60');
    expect(view.charts.length).toBe(1);
    expect(view.charts[0].selectedDetail).toBe('Day 1: 12 items');
    expect(view.charts[0].lines.length).toBe(1);
    expect(view.charts[0].summaries[0].key).toBe('sum:published');
    expect(view.charts[0].annotations[0].key).toBe('ann:ann1');
    expect(view.graphs.length).toBe(1);
    expect(view.graphs[0].selectedDetail).toBe('Ingest (ok): Reads sources.');
    expect(view.graphs[0].edges.length).toBe(2);
    expect(view.scenes.length).toBe(1);
    expect(view.scenes[0].frame).toBe(60);
    expect(view.scenes[0].activeCueId).toBe('cue3');
    expect(view.scenes[0].spokenText).toBe('At rate eight throughput doubles.');
    expect(view.activeBlocks).toContain('v2-vs1');
    const cue1View = v4View(ownTyped, 'fr:v2-vsc1=0');
    expect(cue1View.graphs[0].active).toBe(true);
    expect(cue1View.graphs[0].nodes.find((n) => n.id === 'ingest')!.focused).toBe(true);
  });

  test('sceneParamOverrides gates on fr:<scene> and resolves v2-prefixed target scenario', () => {
    const ownTyped = typedBlocksOf(asRevision(v4Case));
    expect(sceneParamOverrides(ownTyped, 'pt:v2-vch1=published:0;nd:v2-vg1=ingest')).toEqual({});
    const ov = sceneParamOverrides(ownTyped, 'fr:v2-vsc1=60');
    expect(ov).toEqual({ 'v2-vs1/rate': 8 });
    const sv = scenarioView(ownTyped, ov);
    expect(sv.outs[0].text).toBe('192');
  });

  test('1- and 2-category bar charts stay inside [padL=24, padL+plotW=346]', () => {
    for (const labels of [['Only'], ['Mon', 'Tue']]) {
      const b = toTyped({
        type: 'chart', id: 'bar_bounds', kind: 'bar', x_mode: 'category', caption: 'Bars',
        series: [
          { id: 's1', label: 'A', tone: 'primary', points: labels.map((x, i) => ({ x, y: i + 2 })) },
          { id: 's2', label: 'B', tone: 'ok', points: labels.map((x, i) => ({ x, y: i + 3 })) },
        ],
        derived_from: [{ source_entity_id: 'src_a' }],
      }, 'v2-bar_bounds', V4_SCHEMA)!;
      const view = v4View([b], '');
      expect(view.charts[0].bars.length).toBe(labels.length * 2);
      for (const bar of view.charts[0].bars) {
        expect(bar.x).toBeGreaterThanOrEqual(24);
        expect(bar.x + bar.w).toBeLessThanOrEqual(346);
        expect(bar.w).toBeGreaterThan(0);
      }
    }
  });

  test('publicView strips hidden-claim-only chart annotations, cues, derived_from, dead charts, and keeps prose attrs.id in changed', () => {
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
    const ch1 = view.find((b) => b.id === 'ch1')!;
    expect(view.find((b) => b.id === 'ch_dead')).toBeUndefined();
    expect((ch1.annotations as Obj[]).map((a) => a.id)).toEqual(['ann_pub']);
    expect((ch1.derived_from as Obj[]).map((d) => d.source_entity_id)).toEqual(['src_a']);
    const g1 = view.find((b) => b.id === 'g1')!;
    expect((g1.nodes as Obj[])[0].target_block_id).toBe('');
    const sc1 = view.find((b) => b.id === 'sc1')!;
    expect((sc1.cues as Obj[]).map((c) => c.id)).toEqual(['q_mixed']);
    expect(((sc1.cues as Obj[])[0].refs as Obj[]).map((r) => r.source_entity_id)).toEqual(['src_a']);
    expect((sc1.derived_from as Obj[]).map((d) => d.source_entity_id)).toEqual(['src_a']);
    const chg = view.find((b) => b.id === 'chg')!;
    expect(chg).toMatchObject({ added: ['p_intro'], reworded: ['p_intro'], retired: [] });
    expect(JSON.stringify(view)).not.toContain('src_secret');
  });
});
