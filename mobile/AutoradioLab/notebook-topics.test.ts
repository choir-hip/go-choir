// The listener's topics become the first lines of "What you asked for" in the notebook (it was Swift: NotebookStore.writeTopics; a Texture canonical write). Failure list, written before the code:
//  T1 no notebook yet: one is made (POST /api/texture/documents, title "My notebook") and the seed with the topics is saved into it.   T2 a notebook: the missing topics are appended to its section, nothing else changes.
//  T3 the marker: the same topics again ask the server nothing.                T4 the server cannot say whether there is a notebook: nothing is created on a guess, no marker.
//  T5 no topics: nothing.                                                      T6 the account moved on while it ran: no marker, nothing of it is kept.
//  T7 a refused save: false, no marker (the page asks again).                  T8 two asks at once make one document.
import { beforeEach, describe, expect, test } from 'bun:test';
import { writeTopics, realDeps, shapedPicks, forgetTopicsWrite, MARKER } from './notebook-topics.ts';
import { PICKS_FILE, forgetPicks } from './edition-picks.ts';
import { surveyAct } from './onboarding-survey.ts';
import { Editor, type Net } from './texture-edit.ts';
import { HTTPError, resetSeam, nextGeneration } from './api.ts';

const files = new Map<string, Uint8Array>();
const storage = { fs: {
  readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('no'), { code: 'ENOENT' }); return b; },
  atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); },
  rm: async (p: string) => { files.delete(p); },
} } as never;
type Call = { method: string; path: string; body?: Record<string, unknown> };
let calls: Call[]; let edition: unknown; let docs: Map<string, { rev: string; content: string }>; let revs: Map<string, string>; let created = 0; let refuse = false;
const reply = (body: unknown) => ({ body, serverTime: null, raw: '' });
const net: Net = { json: async (path, opts) => {
  const method = opts?.method ?? 'GET';
  calls.push({ method, path, body: opts?.body as Record<string, unknown> | undefined });
  if (path === '/api/texture/edition') { if (edition === null) throw new Error('down'); return reply(edition); }
  if (method === 'POST' && path === '/api/texture/documents') { created += 1; const id = `nb-${created}`; docs.set(id, { rev: '', content: '' }); return reply({ doc_id: id }); }
  let m = path.match(/^\/api\/texture\/documents\/([^/]+)$/);
  if (m) { const d = docs.get(m[1])!; return reply({ document: { doc_id: m[1], current_revision_id: d.rev } }); }
  m = path.match(/^\/api\/texture\/revisions\/([^/]+)$/);
  if (m) return reply({ revision: { revision_id: m[1], content: revs.get(m[1]) ?? '', version_number: 0 } });
  m = path.match(/^\/api\/texture\/documents\/([^/]+)\/revisions$/);
  if (m && method === 'POST') {
    if (refuse) throw new HTTPError(403, '403');
    const id = `rv-${calls.length}`; revs.set(id, String(opts!.body && (opts!.body as Record<string, unknown>).content)); docs.get(m[1])!.rev = id; return reply({ revision: { revision_id: id, version_number: 0 } });
  }
  throw new Error('unexpected ' + method + ' ' + path);
} };
const live = (topics: string[]) => { const editor = new Editor({ net, storage, account: 'acct-1' }); return { net, writeAutomatic: (a: string, x: string, f: string | null) => editor.writeAutomatic(a, x, f), topics: async () => topics }; };
const posts = (): Call[] => calls.filter((c) => c.method === 'POST' && c.path.endsWith('/revisions'));
beforeEach(() => { resetSeam(); files.clear(); calls = []; edition = { found: false }; docs = new Map(); revs = new Map(); created = 0; refuse = false; });

describe('the topics write', () => {
  test('T1 no notebook: one is made and the seed saved into it', async () => {
    expect(await writeTopics(storage, live(['Space', 'Chess']))).toBe(true);
    expect(calls.find((c) => c.method === 'POST' && c.path === '/api/texture/documents')!.body).toEqual({ title: 'My notebook' });
    expect(posts().length).toBe(1);
    expect(posts()[0].body!.content).toBe('# My notebook\n\n## What you asked for\n- Space\n- Chess');                // the server's own projection of the body: no trailing newline (it refuses another)
    expect(files.has(MARKER)).toBe(true);
  });
  test('T2 a notebook: the missing topics are appended, the rest is untouched', async () => {
    edition = { found: true, doc_id: 'nb-0' };
    const text = '# My notebook\n\n## What you asked for\n- Space\n\n## What Autoradio has learned\n- A thing. [L2 · heard 1 of 2]\n';
    docs.set('nb-0', { rev: 'r0', content: text }); revs.set('r0', text);
    expect(await writeTopics(storage, live(['Space', 'Chess']))).toBe(true);
    expect(created).toBe(0);
    expect(posts()[0].body!.content).toBe('# My notebook\n\n## What you asked for\n- Space\n- Chess\n\n## What Autoradio has learned\n- A thing. [L2 · heard 1 of 2]');
    expect(posts()[0].body!.parent_revision_id).toBe('r0');
  });
  test('T2b every topic already there: nothing is posted, the marker is written', async () => {
    edition = { found: true, doc_id: 'nb-0' };
    const text = '# My notebook\n\n## What you asked for\n- Space\n'; docs.set('nb-0', { rev: 'r0', content: text }); revs.set('r0', text);
    expect(await writeTopics(storage, live(['space']))).toBe(true);
    expect(posts().length).toBe(0); expect(files.has(MARKER)).toBe(true);
  });
  test('T3 the same topics again ask nothing', async () => {
    await writeTopics(storage, live(['Space']));
    calls = [];
    expect(await writeTopics(storage, live(['space']))).toBe(true);
    expect(calls).toEqual([]);
  });
  test('T4 the server cannot say: nothing is created on a guess, no marker', async () => {
    edition = null;
    expect(await writeTopics(storage, live(['Space']))).toBe(false);
    expect(created).toBe(0); expect(files.has(MARKER)).toBe(false);
  });
  test('T5 no topics: nothing', async () => {
    expect(await writeTopics(storage, live([]))).toBe(true);
    expect(calls).toEqual([]);
  });
  test('T6 the account moved on while it ran: no marker', async () => {
    const d = live(['Space']);
    const lookup = net.json;
    (net as { json: Net['json'] }).json = async (p, o) => { const r = await lookup(p, o); if (p === '/api/texture/edition') nextGeneration(); return r; };
    expect(await writeTopics(storage, d)).toBe(false);
    (net as { json: Net['json'] }).json = lookup;
    expect(files.has(MARKER)).toBe(false); expect(created).toBe(0);
  });
  test('T7 a refused save is false and leaves no marker', async () => {
    refuse = true;
    expect(await writeTopics(storage, live(['Space']))).toBe(false);
    expect(files.has(MARKER)).toBe(false);
  });
  test('T7b a failed write leaves no unsent text of the notebook: the automated merge is not the listener\'s, and is not retried or shown as kept', async () => {
    refuse = true;
    expect(await writeTopics(storage, live(['Space']))).toBe(false);
    expect([...files.keys()].filter((k) => k.startsWith('app:/data/texture-pending'))).toEqual([]);
  });
  test('T8 two asks at once make one document', async () => {
    const d = live(['Space']);
    const [a, b] = await Promise.all([writeTopics(storage, d), writeTopics(storage, d)]);
    expect(a && b).toBe(true); expect(created).toBe(1); expect(posts().length).toBe(1);
  });
});

describe('the topics write across a sign-out', () => {
  test('T9 the old write ending does not forget the new account\'s write: the next ask joins it', async () => {
    let release: () => void = () => undefined; const gate = new Promise<void>((r) => { release = r; });
    const slow = { ...live(['Space']), topics: async () => { await gate; return ['Space']; } };
    const old = writeTopics(storage, slow);
    forgetTopicsWrite();                                                                         // sign-out: the old write is let go
    let release2: () => void = () => undefined; const gate2 = new Promise<void>((r) => { release2 = r; });
    const fresh = writeTopics(storage, { ...live(['Chess']), topics: async () => { await gate2; return ['Chess']; } });
    release(); await old.catch(() => undefined);
    expect(writeTopics(storage, live(['Chess']))).toBe(fresh);                                   // the new account's write is still the one in flight
    release2(); await fresh;
  });
});

describe('the survey shapes every write of the notebook\'s asked-for topics (B2)', () => {
  const seed = async (): Promise<void> => {
    forgetPicks(); files.set(PICKS_FILE, new TextEncoder().encode(JSON.stringify({ v: 1, topics: ['Space', 'Chess', 'Jazz', 'Food'] })));
    const out = { signedOut: async () => true };
    await surveyAct('set', 'Chess', '0', 'Space\nChess\nJazz\nFood', storage, out); await surveyAct('set', 'Jazz', '3', 'Space\nChess\nJazz\nFood', storage, out); await surveyAct('set', 'Food', '1', 'Space\nChess\nJazz\nFood', storage, out);
  };
  test('B2 the picks the notebook page asks for leave Skip out and put Deep first; with no survey they are as they were', async () => {
    forgetPicks(); files.set(PICKS_FILE, new TextEncoder().encode(JSON.stringify({ v: 1, topics: ['Space', 'Chess'] })));
    expect(await shapedPicks(storage)).toEqual(['Space', 'Chess']);
    await seed();
    expect(await shapedPicks(storage)).toEqual(['Jazz', 'Space', 'Food']);
    expect(await realDeps(storage).topics()).toEqual(['Jazz', 'Space', 'Food']);
  });
  test('B2 first run writes the shaped list, and the notebook page\'s next write (writeTopics(storage) reading the picks) does not put a skipped topic back', async () => {
    await seed();
    expect(await writeTopics(storage, live(await shapedPicks(storage)))).toBe(true);                    // first run: the shaped list (writeTopicsOf names the same list)
    expect(posts()[0].body!.content).toBe('# My notebook\n\n## What you asked for\n- Jazz\n- Space\n- Food');
    const doc = created; const text = String(posts()[0].body!.content); docs.set('nb-1', { rev: 'r9', content: text }); revs.set('r9', text); edition = { found: true, doc_id: 'nb-1' };
    files.delete(MARKER); calls = [];
    const net2 = realDeps(storage); net2.net = net; net2.writeAutomatic = live([]).writeAutomatic;      // the page's ask: the same default topics, a notebook that exists
    expect(await writeTopics(storage, net2)).toBe(true);
    expect(posts().length).toBe(0);                                                                      // nothing added: Chess (skipped) is not in the picks it reads
    expect(created).toBe(doc);
    // a change of level Skip -> Steady brings it in, once
    await surveyAct('set', 'Chess', '2', 'Space\nChess\nJazz\nFood', storage, { signedOut: async () => true });
    expect(await writeTopics(storage, net2)).toBe(true);
    expect(posts()[0].body!.content).toBe('# My notebook\n\n## What you asked for\n- Jazz\n- Space\n- Food\n- Chess');
  });
});
