// The phone's side of the v2 block vocabulary (K19 T3). The server's validator and its lock (internal/texturedoc/v2*.go, internal/texturedoc/lock/<version>.json) are the vocabulary; this file's
// contract (texture-blocks.contract) is its Exact shapes; mobile/fixtures/texture-v2/projection.json holds authored documents with the text the server projects (written by the Go test).
// Ways it can fail, written before the code: a block kind, field or enum value added on the server that the shapes do not name (a renderer that drops it silently); a shape field the server does not
// have; a field named for a look (colour, size, font, class, style, markup, URL); an optional field the shape cannot leave out; a fixture that stops covering a block kind; a projection fixture whose
// text the Go test did not write; an old phone that drops, reorders or flattens a v2 block when the listener edits a prose block next to it.
import { describe, expect, test } from 'bun:test';
import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { merge, projectBody, topNodes, type Body, type Node } from './texture-body.ts';

const HERE = import.meta.dir;
const LOCKS = join(HERE, '../../internal/texturedoc/lock');
const CONTRACT = join(HERE, 'texture-blocks.contract');
const PROJECTION = join(HERE, '../fixtures/texture-v2/projection.json');

type LockField = { type: string; json: string; optional?: boolean };
type LockName = { kind: string; fields?: Record<string, LockField>; values?: Record<string, string>; value?: string; quota?: boolean };
const versionOf = (f: string) => f.replace(/\.json$/, '').split('.').map(Number);
const latest = readdirSync(LOCKS).filter((f) => f.endsWith('.json')).sort((a, b) => { const x = versionOf(a), y = versionOf(b); return x[0] - y[0] || x[1] - y[1] || x[2] - y[2]; }).pop() as string;
const lock: { version: string; names: Record<string, LockName> } = JSON.parse(readFileSync(join(LOCKS, latest), 'utf8'));
const enumValues = (name: string): string[] => Object.values(lock.names[`texturedoc.${name}`].values ?? {}).sort();

type Shape = { name: string; fields: Map<string, string> };
function shapes(): Map<string, Shape> {
  const out = new Map<string, Shape>();
  let cur: Shape | null = null;
  for (const raw of readFileSync(CONTRACT, 'utf8').split('\n')) {
    const line = raw.replace(/\/\/.*$/, '').trimEnd();
    if (line.trim() === '') continue;
    const head = /^shape (\w+)$/.exec(line);
    if (head) { cur = { name: head[1], fields: new Map() }; out.set(cur.name, cur); continue; }
    const field = /^ {2}(\w+): (.+)$/.exec(line);
    if (field && cur) { cur.fields.set(field[1], field[2].trim()); continue; }
    throw new Error(`texture-blocks.contract holds something that is not a shape or a field: ${raw}`);
  }
  return out;
}
const SHAPES = shapes();

/** The shape type a Go field type reads as: the wire's scalar and list types, a named struct as its `Texture` shape; `optional` is `option<T>` (a list has no absent form). */
function expected(goType: string, optional: boolean, field: string, owner: string): string {
  // the expression tree is held as a flat arena (finite, nonrecursive shapes): `args` index earlier nodes, `expr` is the arena
  if (owner === 'ExprNode' && field === 'args') return 'number[]';
  if (owner === 'ScenarioOutput' && field === 'expr') return 'TextureExprNode[]';
  let t = goType;
  let list = false;
  if (t.startsWith('[]')) { list = true; t = t.slice(2); }
  t = t.replace(/^\*/, '').replace(/^texturedoc\./, '');
  const base = t === 'string' ? 'string' : t === 'bool' ? 'bool' : /^(float64|int|int64)$/.test(t) ? 'number' : `Texture${t}`;
  if (list) return `${base}[]`;
  return optional ? `option<${base}>` : base;
}

// The document wrappers have no shape, nor has a prose source_ref's quote span: a prose block stays its raw node here, so the attrs are carried, not decoded.
describe('the shapes are the lock\'s vocabulary', () => {
  const structs = Object.entries(lock.names).filter(([n, v]) => v.kind === 'struct' && !['DocV2', 'RootV2', 'RootAttrs', 'QuoteSpan', 'QuoteRange'].includes(n.replace('texturedoc.', '')));
  test('the lock holds the structs this test reads', () => expect(structs.length).toBeGreaterThanOrEqual(18));
  for (const [full, struct] of structs) {
    const goName = full.replace('texturedoc.', '');
    test(`${goName} is the shape Texture${goName}, field for field`, () => {
      const shape = SHAPES.get(`Texture${goName}`);
      expect(shape, `texture-blocks.contract has no shape Texture${goName}`).toBeDefined();
      const want = new Map(Object.values(struct.fields!).map((f) => [f.json, expected(f.type, f.optional === true, f.json, goName)]));
      expect([...shape!.fields.keys()].sort()).toEqual([...want.keys()].sort());
      for (const [name, type] of want) expect(shape!.fields.get(name), `Texture${goName}.${name}`).toBe(type);
    });
  }
  test('TextureBlock holds one typed member per block kind', () => {
    const block = SHAPES.get('TextureBlock')!;
    const members = [...block.fields.keys()].filter((k) => k !== 'type' && k !== 'id').sort();
    expect(members).toEqual(enumValues('BlockKinds'));
    for (const k of members) expect(block.fields.get(k)).toMatch(/^option<Texture\w+>$/);
  });
  test('every shape in the file is a shape of the lock or a block-level read model', () => {
    const known = new Set(structs.map(([n]) => 'Texture' + n.replace('texturedoc.', '')).concat(['TextureBlock', 'TextureBlocks']));
    for (const name of SHAPES.keys()) expect(known.has(name), `${name} is in the contract and not in the lock`).toBe(true);
  });
});

describe('no field asks for a look', () => {
  const forbidden = ['style', 'class', 'classname', 'css', 'html', 'color', 'colour', 'background', 'font', 'fontsize', 'size', 'width', 'height', 'href', 'url', 'src', 'link', 'align', 'theme', 'density', 'icon', 'onclick'];
  test('no shape names one', () => {
    for (const shape of SHAPES.values()) for (const f of shape.fields.keys()) expect(forbidden.includes(f.toLowerCase().replace(/_/g, '')), `${shape.name}.${f}`).toBe(false);
  });
  test('the lock closes its enums and names its bounds', () => {
    for (const n of ['BlockKinds', 'SpanKinds', 'Verdicts', 'EventStatuses', 'ExprOps', 'Comparators']) expect(lock.names[`texturedoc.${n}`].kind).toBe('enum');
    expect(lock.names['texturedoc.MaxExprNodes'].quota).toBe(true);
    expect(lock.names['texturedoc.MaxExprNodes'].value).toBe('40');
  });
});

describe('the projection fixture covers the vocabulary', () => {
  type Case = { name: string; entities: unknown[]; body_doc: { schema: string; doc: { content: Node[] } }; content: string; public_content: string };
  const cases: Case[] = JSON.parse(readFileSync(PROJECTION, 'utf8')).cases;
  test('every block kind of the lock is in a fixture document', () => {
    const seen = new Set(cases.flatMap((c) => c.body_doc.doc.content.map((b) => String(b.type))));
    for (const kind of enumValues('BlockKinds')) expect(seen.has(kind), `no fixture holds a ${kind}`).toBe(true);
    for (const kind of enumValues('ProseKinds').filter((k) => k !== 'list_item')) expect(seen.has(kind), `no fixture holds a ${kind}`).toBe(true);
  });
  test('every document says v2 or v4 and every block kind is of the vocabulary', () => {
    const kinds = new Set([...enumValues('BlockKinds'), ...enumValues('ProseKinds')]);
    for (const c of cases) {
      expect(['choir.texture_doc.v2', 'choir.texture_doc.v4']).toContain(c.body_doc.schema);
      for (const b of c.body_doc.doc.content) expect(kinds.has(String(b.type)), `${c.name}: ${String(b.type)}`).toBe(true);
    }
  });
  test('the server wrote every text, and none is raw markup', () => {
    for (const c of cases) {
      expect(c.content.trim(), c.name).not.toBe('');
      expect(c.public_content.trim(), c.name).not.toBe('');
      for (const bad of ['{{', '}}', '<', '](', 'undefined', '[object']) expect(c.content.includes(bad), `${c.name} holds ${bad}`).toBe(false);
    }
  });
  test('the public text hides every claims row that is not supported, the owner text shows them', () => {
    const c = cases.find((x) => x.name.startsWith('a claims ledger with every verdict'))!;
    for (const hidden of ['seven to four', 'will veto the budget', 'library hours']) {
      expect(c.content).toContain(hidden);
      expect(c.public_content).not.toContain(hidden);
    }
    expect(c.public_content).toContain('approved the 2027 budget');
  });
  test('the public text never names a private row, a retired id or a hidden ledger\'s id', () => {
    for (const c of cases) {
      for (const priv of ['c1r2', 'c1r3', 'c1r4', 'c0r9']) {
        if (c.content.includes(priv) && c.name === 'every block kind in one document') expect(c.public_content, `${c.name} leaks ${priv}`).not.toContain(priv);
      }
    }
    const all = cases.find((x) => x.name === 'every block kind in one document')!;
    expect(all.content).toContain('c1r2');
    expect(all.public_content).not.toContain('c1r2');
    expect(all.public_content).toContain('reworded 1 (p1)');
  });
  test('a v1 story is the same text under v2: the prose case projects as the phone projects v1', () => {
    const c = cases.find((x) => x.name.startsWith('the v1 prose subset'))!;
    const v1 = { ...c.body_doc, schema: 'choir.texture_doc.v1' } as unknown as Body;
    expect(projectBody(v1)).toBe(c.content);
  });
});

describe('an old phone edits nearby and keeps every v2 block byte for byte', () => {
  const cases = JSON.parse(readFileSync(PROJECTION, 'utf8')).cases as { name: string; body_doc: Body; content: string }[];
  const everything = cases.find((c) => c.name === 'every block kind in one document')!;
  test('the phone does not know the typed blocks, and an edit to a prose block next to them leaves them alone', () => {
    const head = structuredClone(everything.body_doc);
    const before = topNodes(head);
    const heading = before.find((n) => n.type === 'heading') as Node;
    const text = projectBody(head);
    const edited = text.replace('## What happened', '## What happened next');
    expect(edited).not.toBe(text);
    const merged = merge(head, text, edited);
    const after = topNodes(merged.body);
    const typed = (n: Node) => !['heading', 'paragraph'].includes(String(n.type));
    // every typed block is the original node, in the original order
    expect(after.filter(typed)).toEqual(before.filter(typed));
    expect(after.map((n) => n.type)).toEqual(before.map((n) => n.type));
    expect(heading).toBeDefined();
  });
});
