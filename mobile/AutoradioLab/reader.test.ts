// The shared reader (reader.ts): the story or document at an address, held for the session, and the page's actions. Failure list, written first:
//  R1 a `pub:` story: the public route (no key) and its related list are asked; blocks, title, related and the permalink come back; status ready.
//  R2 failures say so in words: a failed story is an error doc (never a spinner); a document with no key, a locked phone, a refused key and an unknown state each have their words.
//  R3 an address that is not a story or a document is "loading" (another page owns it) and nothing is asked.
//  R4 a `texture:` document: the document, its revision and its revision list are asked with the key; the head is editable and carries its Markdown and id; versions, revising and the trajectory come through.
//  R5 the document route's answer wrapped in {document} or {revision} reads the same as a bare one; a failed revision list still opens the document; a failed related list still opens the story.
//  R6 held: a story is fetched once for two asks; a document's head is asked again each time (it changes); a document at a revision is held; a failed ask shows the held copy.
//  R7 accounts: a held story is dropped at a new account generation; an answer that began under an older generation is never held and is not shown.
//  R8 prefetch: the neighbours that are stories and not held are fetched once each, an ask for one in flight shares the request, the empty address and other pages are skipped, a failure is kept nowhere.
//  R9 at most 40 held, the least recently used goes first.
//  R10 reload forgets; restore posts the revision as latest and forgets, the head is already the latest; stop cancels the trajectory (a 409 or 404 is fine) and forgets; each says whether it worked.
//  R13 the page in front is handed to the native voice (it holds the page text the turn reads): its blocks with sentences, once per ask, only a ready document, nothing when there is no native module, never from another account.
//  R14 the log says "handed" only when native answered that it held the page; a refusal is logged.
//  R11 "Hear it": the story's clips come with it; a failing clip route gives none and does not fail the story.   R12 a document the desk is revising says so.
//  W1  two Reader windows keep distinct documents by address; a background ask reuses the focused window's cached document with no extra fetch.
//  W2  sign-out / account generation clears every per-window document cache and drops a stale in-flight completion (never held or shown).
//  W3  reset/forget clears the window cache (the sign-out wipe's in-memory reader wipe).
import { beforeEach, describe, expect, test } from 'bun:test';
import * as R from './reader.ts';
import { HTTPError, SignedOutError, accountGeneration, nextGeneration, resetSeam, type Reply } from './api.ts';

const reply = (body: unknown): Reply => ({ body, serverTime: 0, raw: '' });
const bundle = (title: string, text = 'The council voted.') => ({ publication: { title, kind: 'story' }, route: { bare: 'pub/x', permalink: 'pub/x/v1' }, artifact: { content: `# ${title}\n\n${text}` }, nav: { revision: 1, latest: 1 } });
type Call = { path: string; method: string; query?: Record<string, unknown>; body?: unknown; authed: boolean };
function fake(over: { pub?: (path: string, q: Record<string, unknown>) => unknown; authed?: (path: string, o: { method?: string; body?: unknown }) => unknown; clips?: (a: string) => unknown[] } = {}) {
  const calls: Call[] = [];
  const net: R.Net = {
    pub: async (path, q = {}) => { calls.push({ path, method: 'GET', query: q, authed: false }); const v = over.pub ? over.pub(path, q) : path.endsWith('/related') ? { links: [{ title: 'Next', route: '/pub/n', dek: 'd' }] } : bundle('Harbor barrier'); if (v instanceof Error) throw v; return reply(v); },
    authed: async (path, o = {}) => { calls.push({ path, method: o.method ?? 'GET', body: o.body, authed: true }); const v = over.authed ? over.authed(path, o) : defaultAuthed(path); if (v instanceof Error) throw v; return reply(v); },
    clips: async (a) => (over.clips ? over.clips(a) : []) as never,
  };
  return { net, calls, count: (p: string) => calls.filter((c) => c.path.includes(p)).length };
}
function defaultAuthed(path: string): unknown {
  if (path.endsWith('/revisions')) return { revisions: [{ revision_id: 'r2', version_number: 1, author_label: 'appagent', created_at: '2026-11-09T10:00:00Z' }, { revision_id: 'r1', version_number: 0, author_label: 'you', created_at: '2026-11-08T10:00:00Z' }] };
  if (path.startsWith('/api/texture/revisions/')) return { revision_id: path.endsWith('r1') ? 'r1' : 'r2', version_number: path.endsWith('r1') ? 0 : 1, content: '## Notes\n\nSome text.', created_at: '2026-11-09T10:00:00Z' };
  return { doc_id: 'd1', title: 'Plan', current_revision_id: 'r2', trajectory_id: 'traj-1' };
}
beforeEach(() => { resetSeam(); R.resetReaderForTest(); });

describe('a story', () => {
  test('R1 the public route and the related list; no key', async () => {
    const f = fake();
    const d = await R.loadReader('pub:pub/x', f.net);
    expect(d.status).toBe('ready'); expect(d.title).toBe('Harbor barrier'); expect(d.address).toBe('pub:pub/x');
    expect(d.blocks.map((b) => b.text)).toEqual(['The council voted.']); expect(d.permalink).toBe('pub/x/v1'); expect(d.related).toEqual([{ address: 'pub:pub/n', title: 'Next', dek: 'd', imageUrl: '', imageAlt: '', imageCredit: '' }]);
    expect(f.calls.every((c) => !c.authed)).toBe(true); expect(f.count('/publications/resolve')).toBe(1); expect(f.count('/publications/related')).toBe(1);
    expect(f.calls.find((c) => c.path.endsWith('/resolve'))?.query).toEqual({ route: 'pub/x' });
  });
  test('R2 failures have words', async () => {
    const bad = fake({ pub: (p) => (p.endsWith('/resolve') ? new Error('down') : {}) });
    const d = await R.loadReader('pub:pub/x', bad.net);
    expect(d.status).toBe('error'); expect(d.message).toMatch(/^Could not open this page\./);
    for (const [reason, want] of [['none', 'Sign in to open your documents.'], ['locked', 'Unlock your phone to continue.'], ['refused', 'Sign in again to open your documents.']] as const) {
      const f = fake({ authed: () => new SignedOutError('x', reason) });
      const t = await R.loadReader('texture:d1', f.net);
      expect([t.status, t.message]).toEqual(['error', want]);
    }
    const u = await R.loadReader('texture:d1', fake({ authed: () => new SignedOutError('x', 'unknown') }).net);
    expect(u.message).toBe('Could not check your sign-in just now. Try again in a moment.');
    const h = await R.loadReader('texture:d1', fake({ authed: () => new HTTPError(500, 'HTTP 500') }).net);
    expect(h.message).toBe('Could not open this page. HTTP 500');
  });
  test('R3 another address is loading and nothing is asked', async () => {
    const f = fake();
    for (const a of ['paper:front', '', 'pub:', 'texture:', 'texture:@r']) { const d = await R.loadReader(a, f.net); expect(d.status).toBe('loading'); expect(d.address).toBe(a); expect(d.blocks).toEqual([]); }
    expect(f.calls.length).toBe(0);
  });
  test('R5 a failed related list still opens the story', async () => {
    const f = fake({ pub: (p) => (p.endsWith('/related') ? new Error('404') : bundle('T')) });
    const d = await R.loadReader('pub:pub/x', f.net);
    expect(d.status).toBe('ready'); expect(d.related).toEqual([]);
  });
});

describe('a document', () => {
  test('R4b a document with no revision yet (a new one) opens ready, empty, and editable', async () => {
    const f = fake({ authed: (path) => (path.endsWith('/revisions') ? { revisions: [] } : { doc_id: 'new1', title: 'Untitled Texture', current_revision_id: '' }) });
    const d = await R.loadReader('texture:new1', f.net);
    expect(d.status).toBe('ready'); expect(d.editable).toBe(true); expect(d.source).toBe(''); expect(d.docId).toBe('new1');
  });
  test('R4 the head is editable and carries its text; versions and the trajectory', async () => {
    const f = fake();
    const d = await R.loadReader('texture:d1', f.net);
    expect(d.status).toBe('ready'); expect(d.title).toBe('Plan'); expect(d.editable).toBe(true); expect(d.docId).toBe('d1'); expect(d.source).toBe('## Notes\n\nSome text.');
    expect(d.versions.map((v) => v.address)).toEqual(['texture:d1', 'texture:d1@r1']); expect(d.trajectory).toBe('traj-1');
    expect(f.calls.every((c) => c.authed)).toBe(true);
    expect(f.calls.map((c) => c.path).sort()).toEqual(['/api/texture/documents/d1', '/api/texture/documents/d1/revisions', '/api/texture/revisions/r2']);
    const old = await R.loadReader('texture:d1@r1', f.net);
    expect(old.editable).toBe(false); expect(old.newer).toBe(true);
  });
  test('R5 wrapped answers read the same; a failed revision list opens the document', async () => {
    const f = fake({ authed: (p) => (p.endsWith('/revisions') ? new HTTPError(500, 'x') : p.startsWith('/api/texture/revisions/') ? { revision: { revision_id: 'r2', content: 'Body text.' } } : { document: { doc_id: 'd1', title: 'Wrapped', current_revision_id: 'r2' } }) });
    const d = await R.loadReader('texture:d1', f.net);
    expect([d.status, d.title, d.source, d.versions.length]).toEqual(['ready', 'Wrapped', 'Body text.', 0]);
  });
  test('R12 a document the desk is revising says so', async () => {
    const f = fake({ authed: (p) => (p.endsWith('/revisions') ? { revisions: [] } : p.startsWith('/api/texture/revisions/') ? { revision_id: 'r2', content: 'x' } : { doc_id: 'd1', title: 'P', current_revision_id: 'r2', agent_revision_pending: true, trajectory_id: 'tj' }) });
    const d = await R.loadReader('texture:d1', f.net);
    expect([d.revising, d.revisingNote]).toEqual([true, 'The desk is writing a new version.']);
  });
});

describe('held documents', () => {
  test('R6 a story once; a head again; a revision once; a failure shows the copy held', async () => {
    const f = fake();
    await R.readerDocShared('pub:pub/x/v1', 'in', false, f.net); await R.readerDocShared('pub:pub/x/v1', 'in', false, f.net);
    expect(f.count('/publications/resolve')).toBe(1);                   // a versioned story never changes
    await R.readerDocShared('texture:d1', 'in', false, f.net); await R.readerDocShared('texture:d1', 'in', false, f.net);
    expect(f.count('/api/texture/documents/d1')).toBe(4);               // the document and its list, twice
    await R.readerDocShared('texture:d1@r1', 'in', false, f.net); await R.readerDocShared('texture:d1@r1', 'in', false, f.net);
    expect(f.count('/api/texture/revisions/r1')).toBe(1);
    const down = fake({ authed: () => new HTTPError(503, 'HTTP 503') });
    const held = await R.readerDocShared('texture:d1', 'in', false, down.net);
    expect([held.status, held.title]).toEqual(['ready', 'Plan']);
    const cold = await R.readerDocShared('texture:other', 'in', false, down.net);
    expect(cold.status).toBe('error');
  });
  test('R7 a new account never sees the old one\'s documents; a stale answer is not held', async () => {
    const f = fake();
    await R.readerDocShared('pub:pub/x', 'in', false, f.net);
    nextGeneration();
    await R.readerDocShared('pub:pub/x', 'in', false, f.net);
    expect(f.count('/publications/resolve')).toBe(2);
    const flip: R.Net = { ...fake().net, pub: async (p) => (p.endsWith('/resolve') ? (nextGeneration(), reply(bundle('Old account story'))) : reply({})) };
    const pending = R.readerDocShared('pub:pub/slow', 'in', false, flip);
    const d = await pending;
    expect(d.status).toBe('loading'); expect(JSON.stringify(d)).not.toContain('Old account story');
    const again = fake(); await R.readerDocShared('pub:pub/slow', 'in', false, again.net);
    expect(again.count('/publications/resolve')).toBe(1);
  });
  test('R7 a held private revision is not shown to the next account either', async () => {
    const f = fake();
    expect((await R.readerDocShared('texture:d1@r1', 'in', false, f.net)).status).toBe('ready');
    await R.readerDocShared('texture:d1@r1', 'in', false, f.net);
    expect(f.count('/api/texture/revisions/r1')).toBe(1);                      // held for the account that read it
    nextGeneration();
    const other = fake({ authed: (p) => (p.startsWith('/api/texture/revisions/') ? { revision_id: 'r1', content: 'The new account\u2019s own text.' } : p.endsWith('/revisions') ? { revisions: [] } : { doc_id: 'd1', title: 'Theirs', current_revision_id: 'r1' }) });
    const d = await R.readerDocShared('texture:d1@r1', 'in', false, other.net);
    expect(other.count('/api/texture/revisions/r1')).toBe(1);                  // asked again with the new account's key
    expect(JSON.stringify(d)).not.toContain('Some text.'); expect(d.title).toBe('Theirs');
  });
  test('R9 at most 40 are held, the least recently used goes first', async () => {
    const f = fake();
    for (let i = 0; i < 41; i++) await R.readerDocShared(`pub:pub/s${i}/v1`, 'in', false, f.net);
    expect(R.heldCount()).toBe(40);
    const before = f.count('/publications/resolve');
    await R.readerDocShared('pub:pub/s1/v1', 'in', false, f.net); expect(f.count('/publications/resolve')).toBe(before);
    await R.readerDocShared('pub:pub/s0/v1', 'in', false, f.net); expect(f.count('/publications/resolve')).toBe(before + 1);
  });
  test('R8 prefetch: stories not held, once each, sharing an ask in flight', async () => {
    const f = fake();
    await R.readerDocShared('pub:pub/held', 'in', false, f.net);
    const asks = f.count('/publications/resolve');
    const ack = await R.readerPrefetch('pub:pub/held', 'pub:pub/n1', f.net);
    expect(ack.ok).toBe(true); expect(f.count('/publications/resolve')).toBe(asks + 1);
    await R.readerPrefetch('', 'texture:d1', f.net); await R.readerPrefetch('paper:front', 'pub:pub/n1', f.net);
    expect(f.count('/publications/resolve')).toBe(asks + 1); expect(f.count('/api/texture/documents/d1')).toBe(0);
    const g = fake({ pub: (p) => (p.endsWith('/resolve') ? new Error('down') : {}) });
    await R.readerPrefetch('pub:pub/z', '', g.net); await R.readerPrefetch('pub:pub/z', '', g.net);
    expect(g.count('/publications/resolve')).toBe(2);                           // a failure is kept nowhere
    const h = fake();
    await Promise.all([R.readerPrefetch('pub:pub/q', '', h.net), R.readerDocShared('pub:pub/q', 'in', false, h.net)]);
    expect(h.count('/publications/resolve')).toBe(1);
  });
});

describe('A-2 a bare route is the latest version, which changes', () => {
  const v = (n: number) => ({ publication: { title: `Version ${n}`, kind: 'story' }, route: { bare: 'pub/x', permalink: `pub/x/v${n}` }, artifact: { content: `# T\n\nText ${n}.` }, nav: { revision: n, latest: n } });
  test('a bare route is asked again for each open, and a new version is seen without a restart', async () => {
    let latest = 1;
    const f = fake({ pub: (p) => (p.endsWith('/resolve') ? v(latest) : {}) });
    expect((await R.readerDocShared('pub:pub/x', 'in', false, f.net)).title).toBe('Version 1');
    latest = 2;
    expect((await R.readerDocShared('pub:pub/x', 'in', false, f.net)).title).toBe('Version 2');
  });
  test('a failed ask shows the copy held; a prefetched copy is served once, then asked again', async () => {
    const f = fake();
    await R.readerPrefetch('pub:pub/p', '', f.net);
    expect(f.count('/publications/resolve')).toBe(1);
    await R.readerDocShared('pub:pub/p', 'in', false, f.net);
    expect(f.count('/publications/resolve')).toBe(1);                   // the prefetched copy is what the swipe shows
    await R.readerDocShared('pub:pub/p', 'in', false, f.net);
    expect(f.count('/publications/resolve')).toBe(2);
    const down = fake({ pub: () => new Error('down') });
    expect((await R.readerDocShared('pub:pub/p', 'in', false, down.net)).status).toBe('ready');
  });
});

describe('A-3 the page is handed to native once, not on every evaluation', () => {
  test('the same document is not sent again; a reload, another page, or a refusal is', async () => {
    const sent: unknown[] = []; let ok = true;
    R.setHandOverForTest(async (r) => { sent.push(r); return { ok }; });
    const f = fake();
    await R.readerDocShared('pub:pub/x/v1', 'in', false, f.net);
    await R.readerDocShared('pub:pub/x/v1', 'out', true, f.net); await R.readerDocShared('pub:pub/x/v1', 'in', true, f.net);
    await new Promise((r) => setTimeout(r, 0));
    expect(sent.length).toBe(1);
    await R.readerDocShared('pub:pub/y/v1', 'in', false, f.net);
    await R.readerDocShared('pub:pub/x/v1', 'in', false, f.net);        // the voice holds the last page: x again is handed again
    expect(sent.length).toBe(3);
    ok = false;
    await R.readerDocShared('pub:pub/z/v1', 'in', false, f.net); await new Promise((r) => setTimeout(r, 0));
    await R.readerDocShared('pub:pub/z/v1', 'in', false, f.net);        // a refusal is not remembered as handed
    expect(sent.length).toBe(5);
  });
});

describe('A-10 a reload does not share an ask already in flight', () => {
  test('the document read after a reload is the new one, and the old ask does not overwrite it', async () => {
    let n = 0; const gate: (() => void)[] = [];
    const f = fake({ authed: (p) => { if (p === '/api/texture/documents/d1') n++; return defaultAuthed(p); } });
    const slow: R.Net = { ...f.net, authed: async (p, o) => { if (p === '/api/texture/documents/d1' && n === 0) await new Promise<void>((r) => gate.push(r)); return f.net.authed(p, o); } };
    const first = R.readerDocShared('texture:d1', 'in', false, slow);
    await new Promise((r) => setTimeout(r, 0));
    await R.readerReload('texture:d1');
    const second = await R.readerDocShared('texture:d1', 'in', false, f.net);
    gate.forEach((g) => g()); await first;
    expect(f.count('/api/texture/documents/d1')).toBeGreaterThanOrEqual(2);
    expect(second.status).toBe('ready');
  });
});

describe('A-8 the lap lines carry no title', () => {
  test('a story whose slug is its title is never in the log', async () => {
    const lines: string[] = []; const log = console.log; console.log = (...a: unknown[]) => { lines.push(a.join(' ')); };
    (globalThis as { scheduler?: unknown }).scheduler = { yield: async () => undefined };
    try { await R.readerDocShared('pub:the-secret-title-of-a-story', 'in', false, fake().net); } finally { console.log = log; delete (globalThis as { scheduler?: unknown }).scheduler; }
    expect(lines.some((l) => l.startsWith('lap:'))).toBe(true);
    expect(lines.filter((l) => l.includes('secret-title'))).toEqual([]);
  });
});

describe('actions', () => {
  test('R10 reload, restore, stop', async () => {
    const f = fake();
    await R.readerDocShared('pub:pub/x', 'in', false, f.net);
    expect((await R.readerReload('pub:pub/x')).ok).toBe(true);
    await R.readerDocShared('pub:pub/x', 'in', false, f.net); expect(f.count('/publications/resolve')).toBe(2);
    await R.readerDocShared('texture:d1', 'in', false, f.net);
    expect((await R.readerRestore('texture:d1', 'texture:d1@r1', f.net)).ok).toBe(true);
    const post = f.calls.find((c) => c.method === 'POST')!;
    expect(post.path).toBe('/api/texture/documents/d1/restore'); expect(post.body).toEqual({ revision_id: 'r1', mode: 'restore_as_latest' });
    const n = f.calls.length;
    expect((await R.readerRestore('texture:d1', 'texture:d1', f.net)).ok).toBe(true); expect(f.calls.length).toBe(n);
    expect((await R.readerRestore('pub:pub/x', 'pub:pub/x/v1', f.net)).ok).toBe(false);
    const fail = fake({ authed: (p, o) => (o.method === 'POST' ? new HTTPError(500, 'x') : defaultAuthed(p)) });
    expect((await R.readerRestore('texture:d1', 'texture:d1@r1', fail.net)).ok).toBe(false);
    await R.readerDocShared('texture:d1', 'in', false, f.net);
    expect((await R.readerStop('texture:d1', f.net)).ok).toBe(true);
    expect(f.calls.filter((c) => c.method === 'POST').pop()!.path).toBe('/api/texture/lifecycle/traj-1/cancel');
    const done = fake({ authed: (p, o) => (o.method === 'POST' ? new HTTPError(409, 'HTTP 409') : defaultAuthed(p)) });
    await R.readerDocShared('texture:d1', 'in', false, done.net);
    expect((await R.readerStop('texture:d1', done.net)).ok).toBe(true);
  });
});

describe('the voice holds the page in front', () => {
  type Sent = { op: string; address: string; title: string; dek: string; kind: string; blocks: { id: string; kind: string; text: string; sentences?: string[] }[] };
  test('R13 a ready document is handed over with its blocks (no sentences: the follow is shared code); others are not', async () => {
    const sent: Sent[] = [];
    R.setHandOverForTest(async (r) => { sent.push(r as Sent); return { ok: true }; });
    const f = fake({ pub: (p) => (p.endsWith('/resolve') ? { publication: { title: 'Harbor', kind: 'story', dek: 'A dek.' }, artifact: { content: 'First sentence here. Second one follows.\n\n```\ncode\n```' }, nav: {} } : {}) });
    await R.readerDocShared('pub:pub/x', 'in', false, f.net);
    expect(sent.length).toBe(1);
    expect(sent[0]).toMatchObject({ op: 'pageText', address: 'pub:pub/x', title: 'Harbor', dek: 'A dek.', kind: 'story' });
    expect(sent[0].blocks[0]).toMatchObject({ kind: 'p', text: 'First sentence here. Second one follows.', });
    expect(sent[0].blocks[0].sentences).toBeUndefined();
    expect(sent[0].blocks.map((b) => b.kind)).toContain('code');
    await R.readerDocShared('pub:pub/x', 'in', false, f.net);               // held: handed again (the voice may have dropped it)
    expect(sent.length).toBe(2);
    await R.readerDocShared('paper:front', 'in', false, f.net); await R.readerDocShared('pub:pub/gone', 'in', false, fake({ pub: () => new Error('down') }).net);
    expect(sent.length).toBe(2);
  });
  test('D-2 the hand-over carries the account generation the page was read under, so native can drop one that lands after a sign-out', async () => {
    const sent: { gen?: number }[] = [];
    R.setHandOverForTest(async (r) => { sent.push(r as { gen?: number }); return { ok: true }; });
    const g = accountGeneration();
    await R.readerDocShared('pub:pub/gen', 'in', false, fake().net);
    expect(sent.length).toBe(1);
    expect(sent[0].gen).toBe(g);
    nextGeneration();
    await R.readerDocShared('pub:pub/gen2', 'in', false, fake().net);
    expect(sent[sent.length - 1].gen).toBe(g + 1);
  });
  test('R13 no native module is fine; a hand-over that fails does not fail the page; a stale account is not handed over', async () => {
    R.setHandOverForTest(null);
    expect((await R.readerDocShared('pub:pub/x', 'in', false, fake().net)).status).toBe('ready');
    R.setHandOverForTest(async () => { throw new Error('native down'); });
    expect((await R.readerDocShared('pub:pub/y', 'in', false, fake().net)).status).toBe('ready');
    const sent: unknown[] = []; R.setHandOverForTest(async (r) => { sent.push(r); return {}; });
    const flip: R.Net = { ...fake().net, pub: async (p) => (p.endsWith('/resolve') ? (nextGeneration(), reply(bundle('Old'))) : reply({})) };
    await R.readerDocShared('pub:pub/z', 'in', false, flip);
    expect(sent.length).toBe(0);
  });
  test('R14 "handed" is logged only when native held it, a refusal is logged', async () => {
    const lines: string[] = []; const real = console.log; console.log = (...a: unknown[]) => { lines.push(a.join(' ')); };
    try {
      let answer: unknown = { ok: true };
      R.setHandOverForTest(async () => answer);
      await R.readerDocShared('pub:pub/x', 'in', false, fake().net); await new Promise((r) => setTimeout(r, 5));
      expect(lines.some((l) => l.startsWith('reader: handed to the voice'))).toBe(true);
      lines.length = 0; answer = { ok: false };
      await R.readerDocShared('pub:pub/x', 'in', false, fake().net); await new Promise((r) => setTimeout(r, 5));
      expect(lines.some((l) => l.startsWith('reader: handed to the voice'))).toBe(false);
      expect(lines.some((l) => l.startsWith('reader: the voice did not take the page'))).toBe(true);
    } finally { console.log = real; }
  });
});

describe('a story with artwork', () => {
  const withImage = (o: Record<string, unknown>) => ({ ...bundle('Harbor barrier'), ...o });
  test('image_url, image_alt and the credit from image_provenance reach the document', async () => {
    const f = fake({ pub: (p) => (p.endsWith('/related') ? {} : withImage({ image_url: 'http://upload.wikimedia.org/harbor.jpg', image_alt: 'The harbor barrier',
      image_provenance: { rights: 'source-licensed', creator: 'Jane Photo', license: 'CC BY-SA 4.0', source_url: 'https://commons.wikimedia.org/wiki/File:Harbor.jpg', ai_generated: false } })) });
    const d = await R.loadReader('pub:pub/x', f.net);
    expect(d.imageUrl).toBe('https://upload.wikimedia.org/harbor.jpg');
    expect(d.imageAlt).toBe('The harbor barrier');
    expect(d.imageCredit).toBe('Photo: Jane Photo · CC BY-SA 4.0');
  });
  test('a file photo says so, and the collection reaches Sources with caption, credit and licence', async () => {
    const picture = { corpus_image_id: 'img-1', image_url: 'https://choir.news/api/platform/images/img-1/web', caption: 'Ada Lovelace', label: 'File photo', creator: 'Jane Photo', license: 'CC BY 4.0', source_url: 'https://commons.wikimedia.org/wiki/File:Ada.jpg' };
    const f = fake({ pub: (p) => (p.endsWith('/related') ? {} : withImage({ image_url: picture.image_url, image_provenance: { creator: 'Jane Photo', license: 'CC BY 4.0', label: 'File photo' },
      media_candidates: [picture, { ...picture, image_url: 'javascript:alert(1)' }, null] })) });
    const d = await R.loadReader('pub:pub/x', f.net);
    expect(d.imageCredit).toBe('File photo: Jane Photo · CC BY 4.0');
    expect(d.pictures).toEqual([{ key: 'img-1', url: picture.image_url, alt: 'Ada Lovelace', caption: 'Ada Lovelace', credit: 'File photo: Jane Photo · CC BY 4.0', sourceUrl: picture.source_url, host: 'commons.wikimedia.org' }]);
    const c = require('node:fs').readFileSync(new URL('./reader.contract', import.meta.url), 'utf8') as string;
    expect(c).toContain('for p in doc.pictures key=p.key');
  });
  test('an AI illustration says so; a missing alt falls back to the title', async () => {
    const f = fake({ pub: (p) => (p.endsWith('/related') ? {} : withImage({ image_url: 'https://choir.news/api/platform/images/img-1/web', image_provenance: { rights: 'generated', ai_generated: true } })) });
    const d = await R.loadReader('pub:pub/x', f.net);
    expect(d.imageCredit).toBe('AI illustration'); expect(d.imageAlt).toBe('Harbor barrier');
  });
  test('a story with no image, or a nested image_url, has none', async () => {
    const plain = await R.loadReader('pub:pub/x', fake().net);
    expect(plain.imageUrl).toBe(''); expect(plain.imageAlt).toBe(''); expect(plain.imageCredit).toBe('');
    R.resetReaderForTest();
    const nested = fake({ pub: (p) => (p.endsWith('/related') ? {} : { ...bundle('Harbor barrier'), publication: { title: 'Harbor barrier', kind: 'story', image_url: 'https://x.example/nested.jpg' } }) });
    expect((await R.loadReader('pub:pub/x', nested.net)).imageUrl).toBe('');
  });
  test('a hostile address (non-web, spaced) is dropped', async () => {
    const f = fake({ pub: (p) => (p.endsWith('/related') ? {} : withImage({ image_url: 'javascript:alert(1)' })) });
    expect((await R.loadReader('pub:pub/x', f.net)).imageUrl).toBe('');
  });
  test('reader.contract draws the image uncropped under the head, overlapping up behind the text only when there is one, with the credit under it', () => {
    const c = require('node:fs').readFileSync(new URL('./reader.contract', import.meta.url), 'utf8') as string;
    expect(c).toContain('if doc.imageUrl != ""');
    expect(c).toContain('image doc.imageUrl width="100%" height=280 max-height=340 object-fit="contain" aria-label=doc.imageAlt');
    expect(c).toContain('Ground(seed=doc.imageUrl, tone="paper")');
    expect(c).not.toMatch(/image (doc\.imageUrl|p\.url)[^\n]*"cover"/);
    // the text block stays strictly above the picture, which is pulled up only inside the `if`
    const head = c.slice(c.indexOf('component ReaderHead'), c.indexOf('component ReaderArticle'));
    expect(head).toMatch(/column [^\n]*position="relative" z-index=2/);
    expect(head).toMatch(/if doc\.imageUrl != ""\n\s+column [^\n]*position="relative" z-index=1 margin-top=-28 testId="reader-image"/);
    expect(head.match(/margin-top=-/g)).toHaveLength(1);
    expect(head).toContain('box testId="reader-image-overlap-veil" position="absolute" top=0 left=0 right=0 height=48 pointer-events="none" aria-hidden=true');
    expect(head).toContain('background-image=`linear-gradient(180deg, ${th.paper} 0%, ${tint(th.paper, "cc")} 58%, transparent 100%)`');
    expect(c).toContain('if doc.imageCredit != ""');
    expect(c).toContain('testId="reader-image-credit"');
  });
  test('reader.contract shows source pictures uncropped and a thumbnail with credit only on a related row that has a picture', () => {
    const c = require('node:fs').readFileSync(new URL('./reader.contract', import.meta.url), 'utf8') as string;
    expect(c).toContain('image p.url width="100%" height=220 max-height=260 object-fit="contain" aria-label=p.alt');
    expect(c).toMatch(/if r\.imageUrl != ""\n\s+box width=76 height=56 flex-shrink=0 position="relative" z-index=0\n\s+Ground\(seed=r\.imageUrl, tone="card"\)\n\s+image r\.imageUrl width=76 height=56 object-fit="contain" aria-label=\(r\.imageAlt != "" \? r\.imageAlt : r\.title\) testId=`reader-reference-img-\$\{r\.key\}`/);
    expect(c).toMatch(/if r\.imageUrl != "" and r\.imageCredit != ""\n\s+text r\.imageCredit testId=`reader-reference-credit-\$\{r\.key\}`/);
  });
});

describe('W multi-window address-scoped documents (desk stage)', () => {
  const twoStories = (label: string) => fake({
    pub: (p, q) => {
      if (p.endsWith('/related')) return { links: [] };
      return bundle(String(q.route).includes('story-b') ? `${label} B` : `${label} A`);
    },
  });
  test('W1 two addresses keep distinct documents; the focused answer is cached for a background window with no extra fetch', async () => {
    const f = twoStories('Story');
    const a = await R.readerDocShared('pub:pub/story-a', 'signedIn', false, f.net);
    const b = await R.readerWindowDoc('pub:pub/story-b', 'signedIn', f.net);
    expect(a.address).toBe('pub:pub/story-a'); expect(a.title).toBe('Story A');
    expect(b.address).toBe('pub:pub/story-b'); expect(b.title).toBe('Story B');
    expect(a.blocks.length).toBeGreaterThan(0); expect(b.blocks.length).toBeGreaterThan(0);
    const before = f.count('/publications/resolve');
    const cachedA = await R.readerWindowDoc('pub:pub/story-a', 'signedIn', f.net);
    const cachedB = await R.readerWindowDoc('pub:pub/story-b', 'signedIn', f.net);
    expect(cachedA.title).toBe('Story A'); expect(cachedB.title).toBe('Story B');
    expect(f.count('/publications/resolve')).toBe(before);
  });
  test('W2 sign-out generation clears every background window and drops a stale in-flight completion', async () => {
    const f = twoStories('Account');
    await R.readerDocShared('pub:pub/story-a', 'signedIn', false, f.net);
    expect((await R.readerWindowDoc('pub:pub/story-b', 'signedIn', f.net)).title).toBe('Account B');
    nextGeneration();
    const before = f.count('/publications/resolve');
    const again = await R.readerWindowDoc('pub:pub/story-b', 'signedIn', f.net);
    expect(again.title).toBe('Account B');
    expect(f.count('/publications/resolve')).toBe(before + 1);
    const gate: (() => void)[] = [];
    const slow: R.Net = {
      ...fake().net,
      pub: async (p) => { if (p.endsWith('/resolve')) await new Promise<void>((r) => gate.push(r)); return p.endsWith('/related') ? reply({}) : reply(bundle('Old account story')); },
    };
    const pending = R.readerWindowDoc('pub:pub/story-c', 'signedIn', slow);
    await new Promise((r) => setTimeout(r, 0));
    nextGeneration();
    gate.forEach((g) => g());
    const stale = await pending;
    expect(stale.status).toBe('loading'); expect(stale.title).toBe(''); expect(JSON.stringify(stale)).not.toContain('Old account story');
    const fresh = twoStories('Fresh account');
    expect((await R.readerWindowDoc('pub:pub/story-c', 'signedIn', fresh.net)).title).toBe('Fresh account A');
    expect(fresh.count('/publications/resolve')).toBe(1);
  });
  test('W3 reset clears the window cache (the sign-out wipe)', async () => {
    const f = twoStories('Story');
    await R.readerWindowDoc('pub:pub/story-a', 'signedIn', f.net);
    const before = f.count('/publications/resolve');
    R.resetReaderForTest();
    await R.readerWindowDoc('pub:pub/story-a', 'signedIn', f.net);
    expect(f.count('/publications/resolve')).toBe(before + 1);
  });
});

describe('K18 G1 the Reader article axis within the current view', () => {
  const read = (f: string): string => require('node:fs').readFileSync(new URL(f, import.meta.url), 'utf8');
  test('members-reader owns readerAxis state/actions over pfront.routes and prefetches the neighbours', () => {
    const m = read('./members-reader.contract');
    expect(m).toContain('state readerAxis = 0');
    expect(m).toContain('action readerAxisJump(index: number)');
    expect(m).toContain('action readerAxisPan(dx: number, dy: number)');
    expect(m).toContain('action readerAxisRelease(vx: number, vy: number)');
    expect(m).toContain('derive readerInPaper = readerRoute != "" and pfront.routes.indexOf(readerRoute) >= 0');
    expect(m).toContain('readerPrevAddr');
    expect(m).toContain('readerNextAddr');
    expect(m).toContain('readerPrefetchShared(readerPrevAddr, readerNextAddr)');
    expect(m).toContain('openPage(`pub:${go}`, goTitle)');
  });
  test('reader.contract draws the axis under the header only for paper stories, wraps story content in the pager, keeps web-page untouched', () => {
    const c = read('./reader.contract');
    expect(c).toContain('GzhelAxis(testId="reader-axis"');
    expect(c).toContain('AxisView(testId="reader-axis-view"');
    expect(c).toContain('if readerInPaper');
    expect(c).toContain('leftLabel=readerPrevLabel, rightLabel=readerNextLabel');
    expect(c).toContain('for r, ri in pfront.routes key=r');
    expect(c.match(/scroll id=\(address == pg\.top \? "reader-scroll" : `reader-scroll-\$\{address\}`\) testId=\(address == pg\.top \? "reader-scroll" : `reader-scroll-\$\{address\}`\) overflow-x="hidden"/g) ?? []).toHaveLength(2);
    expect(c).toContain('web-page page=webUrl message=webMsg testId="reader-web-view"');
    expect(c).toContain('padding-top=`calc(var(--exact-safe-area-inset-top, 0px) + ${doc.revising ? 66 : 6}px)`');
  });
  test('reader.contract WebLayer renders an iframe + Open in new tab + Close on Exact Web and keeps native web-page', () => {
    const c = read('./reader.contract');
    expect(c).toContain('inBrowser: bool');
    expect(c).toContain('if inBrowser');
    expect(c).toContain('web-page page=webUrl message=webMsg testId="reader-web-view"');
    expect(c).toContain('testId="reader-web-toolbar"');
    expect(c).toContain('testId="reader-web-open-external"');
    expect(c).toContain('openWebTab(webUrl)');
    expect(c).toContain('press=closeWeb testId="reader-web-close"');
    expect(c).toContain('iframe src=webUrl title="Source page" testId="reader-web-frame" width="100%" flex=1 min-height=0 background-color="#ffffff" sandbox="allow-scripts allow-same-origin allow-forms allow-popups"');
    expect(c).not.toContain('allow-top-navigation');
    expect(c).toContain('Some publishers block embedded viewing. Use Open in new tab if this page stays blank.');
    expect(c).toContain('bottom=(deskOn ? "0px" : `calc(max(10px, calc(env(safe-area-inset-bottom) - 20px)) + ${ctlClear}px)`)');
    const q = read('./queue.contract');
    expect(q).toContain('inBrowser: bool');
    expect(q).toContain('if inBrowser');
    expect(q).toContain('web-page page=qv.webUrl message=webMsg testId="bar-web-view" width="100%" flex=1 min-height=0');
    expect(q).toContain('testId="bar-web-toolbar"');
    expect(q).toContain('testId="bar-web-open-external"');
    expect(q).toContain('openWebTab(qv.webUrl)');
    expect(q).toContain('press=closeBarWeb testId="bar-web-close"');
    expect(q).toContain('iframe src=qv.webUrl title="Source page" testId="bar-web-frame" width="100%" flex=1 min-height=0 background-color="#ffffff" sandbox="allow-scripts allow-same-origin allow-forms allow-popups"');
    expect(q).not.toContain('allow-top-navigation');
    expect(q).toContain('Some publishers block embedded viewing. Use Open in new tab if this page stays blank.');
    const m = read('./members-reader.contract');
    expect(m).toContain('action openWebTab(u: string)');
    expect(m).toContain('openURL(u)');
    const app = read('./app.contract');
    expect(app).toContain('openWebTab');
  });
});
