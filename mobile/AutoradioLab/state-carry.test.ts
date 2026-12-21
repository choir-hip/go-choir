// State carry (K21 O4) under bun test: SC1 to SC10 of state-carry.ts. A signed-out listener's picks, queue and heard history go to the Choir computer as readable text at the first sign-in,
// once, without touching what the notebook already says, and nothing of it outlives a sign-out.
import { beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { buildStateCarryText, boundSnapshot, mergeCarryText, cleanTitle, sheetTitles, captureSignedOutState, carrySignedOutStateOnSignIn, settleInterests, wipeCarry, carryView, carryAct, readSnapshot, forgetCarry,
  CARRY_FILE, SHEET_PATH, LIMITS, HEADINGS, type Deps, type Snapshot } from './state-carry.ts';
import { surveyAct, SURVEY_FILE, readSurvey } from './onboarding-survey.ts';
import { SHEET_FILE } from './radio-bridge.ts';
import { WIPES, wipeAll, wipedPaths } from './account.ts';
import { nextGeneration, resetSeam, HTTPError } from './api.ts';
import { parse } from './notebook.ts';

const files = new Map<string, Uint8Array>();
const storage = { fs: {
  readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
  atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); },
  rm: async (p: string) => { files.delete(p); },
  stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return {}; },
} } as never;
const text = (p: string): string => new TextDecoder().decode(files.get(p)!);
const kept = (): { v: number; pending: Snapshot | null; delivered: string } => JSON.parse(text(CARRY_FILE));

// ---- a fake computer: one notebook (or none), its revisions, and the editor's answer
let account: 'signedOut' | 'signedIn' | 'unknown'; let notebook: string | null; let exists: boolean; let askable: boolean; let editor: 'saved' | 'busy' | 'failed';
let writes: { address: string; text: string; from: string | null }[]; let created: number; let during: (() => void) | undefined; let refusal: Error | null; let asked: number;
const deps = (): Deps => ({
  account: async () => account,
  net: { json: async (path, opts) => {
    during?.(); asked++;
    if (refusal) throw refusal;
    if (path === '/api/texture/edition') { if (!askable) throw new Error('offline'); return { body: exists ? { found: true, doc_id: 'doc1' } : { found: false } }; }
    if (path === '/api/texture/documents/doc1') return { body: { document: { current_revision_id: 'r1' } } };
    if (path === '/api/texture/revisions/r1') return { body: { revision: { content: notebook ?? '' } } };
    if (path === '/api/texture/documents' && opts?.method === 'POST') { created++; exists = true; notebook = null; return { body: { doc_id: 'doc1' } }; }
    throw new Error(`unexpected ${path}`);
  } },
  writeAutomatic: async (address, t, from) => { writes.push({ address, text: t, from }); if (editor === 'saved') notebook = t; return editor; },
});
const SHEET = (entries: unknown[]): string => JSON.stringify({ sheet: { version: 3, position_seconds: 0, entries, applied_ops: [], master_version: 0, sheet_epoch: 0 }, pending: [], epoch: 0 });
const entry = (id: string, kind: string, state: string, title: string, extra: Record<string, unknown> = {}) => ({ id, kind, placed_by: 'desk', state, title, est_seconds: 30, revision: 1, ...(kind === 'story' ? { text: 'words' } : {}), ...extra });
beforeEach(() => { files.clear(); resetSeam(); account = 'signedOut'; notebook = null; exists = false; askable = true; editor = 'saved'; writes = []; created = 0; during = undefined; refusal = null; asked = 0; forgetCarry(); });
const seedSurvey = async (): Promise<void> => { await surveyAct('set', 'Jazz', '3', 'Jazz\nChess', storage, { signedOut: async () => true }); await surveyAct('set', 'Chess', '1', 'Jazz\nChess', storage, { signedOut: async () => true }); };
const seedSheet = (): void => { files.set(SHEET_PATH, new TextEncoder().encode(SHEET([
  entry('h1', 'story', 'heard', 'First heard story'), entry('h2', 'story', 'heard', 'Second heard story'), entry('sk', 'story', 'skipped', 'A skipped one'), entry('on', 'story', 'on_air', 'On air now'),
  entry('a1', 'story', 'ahead', 'Up next one'), entry('a2', 'transition', 'ahead', 'A spoken bridge'), entry('a3', 'clip', 'ahead', 'Up next clip')]))); };

describe('the text (SC1 to SC3)', () => {
  test('SC1 plain markdown with three headings and one bullet per item; a section with nothing is not written; nothing at all is the empty text', () => {
    const t = buildStateCarryText({ interests: [{ label: 'Jazz', level: 3 }, { label: 'Chess', level: 0 }, { label: 'Space', level: 1 }, { label: 'Food', level: 2 }], queue: ['Up next one'], heard: ['Second', 'First'] });
    expect(t).toBe('## Interests & intensity\n- Jazz: deep\n- Chess: skip\n- Space: light\n- Food: steady\n\n## Listening queue\n- Up next one\n\n## Recently heard\n- Second\n- First\n');
    expect(buildStateCarryText({ interests: [], queue: ['Only a queue'], heard: [] })).toBe('## Listening queue\n- Only a queue\n');
    expect(buildStateCarryText({ interests: [], queue: [], heard: [] })).toBe('');
    expect(buildStateCarryText({ interests: [{ label: '  ', level: 2 }], queue: ['', '\n'], heard: [] })).toBe('');
    expect(HEADINGS).toEqual({ interests: 'Interests & intensity', queue: 'Listening queue', heard: 'Recently heard' });
  });
  test('SC1 the notebook reads it back: three sections of bullet lines the person can edit', () => {
    const doc = parse('# My notebook\n\n' + buildStateCarryText({ interests: [{ label: 'Jazz', level: 3 }], queue: ['A'], heard: ['B'] }));
    expect(doc.sections.map((s) => [s.heading, s.lines.map((l) => l.text)])).toEqual([['Interests & intensity', ['Jazz: deep']], ['Listening queue', ['A']], ['Recently heard', ['B']]]);
  });
  test('SC2 bounded: 40 interests, 25 queued, 40 heard, 120 characters a title, 6 KB in all; a title is named once', () => {
    const many = (n: number, p: string): string[] => Array.from({ length: n }, (_, i) => `${p} ${i} ${'word '.repeat(60)}`);
    const t = buildStateCarryText({ interests: many(100, 'Topic').map((label) => ({ label, level: 2 })), queue: many(100, 'Q'), heard: many(100, 'H') });
    expect(new TextEncoder().encode(t).length).toBeLessThanOrEqual(LIMITS.bytes);
    const doc = parse(t);
    for (const s of doc.sections) for (const l of s.lines) expect([...l.text].length).toBeLessThanOrEqual(LIMITS.title + 20);
    expect(doc.sections.find((s) => s.heading === HEADINGS.interests)!.lines.length).toBeLessThanOrEqual(LIMITS.interests);
    const small = buildStateCarryText({ interests: Array.from({ length: 100 }, (_, i) => ({ label: `T${i}`, level: 2 })), queue: Array.from({ length: 100 }, (_, i) => `Q${i}`), heard: Array.from({ length: 100 }, (_, i) => `H${i}`) });
    const d2 = parse(small);
    expect(d2.sections.map((s) => s.lines.length)).toEqual([LIMITS.interests, LIMITS.queue, LIMITS.heard]);
    expect(buildStateCarryText({ interests: [], queue: ['Same', 'same!', 'SAME'], heard: [] })).toBe('## Listening queue\n- Same\n');
  });
  test('SC2 when 6 KB is not enough the oldest heard go first, then the queue\'s tail', () => {
    const long = (p: string, i: number): string => `${p}${i} ${'word '.repeat(20)}`;
    const t = buildStateCarryText({ interests: [{ label: 'Jazz', level: 3 }], queue: Array.from({ length: 25 }, (_, i) => long('Q', i)), heard: Array.from({ length: 40 }, (_, i) => long('H', i)) });
    const doc = parse(t);
    expect(doc.sections[0].lines[0].text).toBe('Jazz: deep'); expect(doc.sections[1].lines.length).toBe(25);
    expect(doc.sections[2].lines.at(0)!.text.startsWith('H0')).toBe(true); expect(doc.sections[2].lines.length).toBeLessThan(40);
  });
  test('SC3 no link, token, key or long run of characters gets in', () => {
    const secret = 'ck_live_ABCDEFGHIJKLMNOP1234567890';
    const t = buildStateCarryText({ interests: [{ label: `Jazz ${secret}`, level: 2 }], queue: ['Read https://choir.news/p/abc?token=SECRETSECRET1234 now', `Bearer ${secret}`, 'www.example.com/path?key=1', 'A'.repeat(40), 'sk-ABCDEFGH12345678 story'],
      heard: ['0123456789abcdef0123456789abcdef0123456789abcdef', 'A plain title'] });
    expect(t).not.toMatch(/https?:|www\.|token|Bearer|ck_live|sk-|ABCDEFGH|0123456789abcdef|AAAAAAAA/);
    expect(t).toContain('- Jazz: steady'); expect(t).toContain('- Read now'); expect(t).toContain('- A plain title'); expect(t).toContain('- story');
    expect(cleanTitle('a\u0000b\u0007c')).toBe('a b c'); expect(cleanTitle(42)).toBe(''); expect(cleanTitle('  many   spaces ')).toBe('many spaces');
    expect([...cleanTitle('é'.repeat(500))].length).toBe(LIMITS.title);
  });
});

describe('the scrub (SC3, B3)', () => {
  test('SC3 e-mail addresses and mailto: links are dropped', () => {
    expect(cleanTitle('Write to jane@example.com about jazz')).toBe('Write to about jazz');
    expect(cleanTitle('Reply mailto:bob@example.org today')).toBe('Reply today');
    expect(cleanTitle('mailto:bob@example.org')).toBe(''); expect(cleanTitle('jane@example.com')).toBe('');
    const t = buildStateCarryText({ interests: [], queue: ['jane@example.com', 'mailto:bob@example.org', 'A plain one'], heard: [] });
    expect(t).not.toMatch(/@|mailto|example/); expect(t).toContain('- A plain one');
  });
  test('SC3 a link with no scheme is dropped with its path and query', () => {
    expect(cleanTitle('example.com/path?token=SECRET123')).toBe(''); expect(cleanTitle('See www.example.com/foo now')).toBe('See now');
    expect(cleanTitle('Go to news.example.co.uk/a/b#frag then')).toBe('Go to then'); expect(cleanTitle('open localhost:8080/x?k=1')).toBe('open');
    expect(cleanTitle('Read example.org today')).toBe('Read today');
    expect(cleanTitle('token=SECRET123 and key=abc')).toBe('and');
    expect(buildStateCarryText({ interests: [], queue: ['example.com/path?token=SECRET123'], heard: [] })).toBe('');
  });
  test('SC3 a key as it is written is dropped: choir_sk_..., sk-..., ck_live_..., pk_... and a long hex run', () => {
    expect(cleanTitle('choir_sk_ABCDEFGH')).toBe(''); expect(cleanTitle('my choir_sk_ABCDEFGH key')).toBe('my key');
    expect(cleanTitle('x sk-ABCDEFGH12 y')).toBe('x y'); expect(cleanTitle('pk_live_abcdef123456')).toBe(''); expect(cleanTitle('token_abcdef1234')).toBe('');
    expect(cleanTitle('0123456789abcdef0123')).toBe('');
    for (const probe of ['choir_sk_ABCDEFGH', 'jane@example.com', 'mailto:bob@example.org', 'example.com/path?token=SECRET123']) {
      const t = buildStateCarryText({ interests: [{ label: `Jazz ${probe}`, level: 2 }], queue: [`Up ${probe}`], heard: [`Heard ${probe}`] });
      expect(t).not.toMatch(/choir_|sk_|@|mailto|example|SECRET|token/); expect(t).toContain('- Jazz: steady');
    }
  });
  test('SC3 ordinary titles are kept', () => {
    for (const ok of ['Node.js weekly', 'The key to jazz', 'Mr. Smith at 5 p.m.', 'Skate-boarding tips', 'Tokyo-style ramen', 'Cats @ home']) expect(cleanTitle(ok)).toBe(ok);
  });
});

describe('the phone\'s queue and heard (SC4)', () => {
  test('SC4 only listenable entries count: heard newest first, the queue in order, nothing from on air, skipped or a spoken bridge', () => {
    seedSheet();
    expect(sheetTitles(text(SHEET_PATH))).toEqual({ queue: ['Up next one', 'Up next clip'], heard: ['Second heard story', 'First heard story'] });
  });
  test('SC4 a missing, corrupt or wrong-shaped sheet is nothing and never throws', () => {
    for (const bad of [undefined, '', '{', 'null', '[]', '{"sheet":3}', '{"sheet":{"entries":"x"}}']) expect(sheetTitles(bad)).toEqual({ queue: [], heard: [] });
  });
  test('SC4 the sheet path is the run sheet\'s file', () => { expect(SHEET_PATH).toBe(SHEET_FILE); });
  test('SC4 the snapshot joins the survey (signed-out picks only) and the sheet', async () => {
    seedSheet(); await seedSurvey();
    expect(await readSnapshot(storage)).toEqual({ interests: [{ label: 'Jazz', level: 3 }, { label: 'Chess', level: 1 }], queue: ['Up next one', 'Up next clip'], heard: ['Second heard story', 'First heard story'] });
    await surveyAct('step', 'Jazz', '1', 'Jazz\nChess', storage, { signedOut: async () => false });         // now the account's picks
    expect((await readSnapshot(storage)).interests).toEqual([]);
    expect(await readSnapshot(undefined)).toEqual({ interests: [], queue: [], heard: [] });
  });
});

describe('capture (SC5)', () => {
  test('SC5 signed out it keeps the picks, queue and heard text as the pending copy; a survey step captures by itself', async () => {
    seedSheet();
    await surveyAct('step', 'Jazz', '1', 'Jazz', storage, { signedOut: async () => true, changed: (s) => captureSignedOutState(s, deps()).then(() => undefined) });
    expect(kept()).toEqual({ v: 1, pending: { interests: [{ label: 'Jazz', level: 3 }], queue: ['Up next one', 'Up next clip'], heard: ['Second heard story', 'First heard story'] }, delivered: '' });
    for (const k of Object.keys(JSON.parse(text(CARRY_FILE)))) expect(['v', 'pending', 'delivered']).toContain(k);
  });
  test('SC5 it refuses when the key cannot be read (unknown), and when signed in with nothing waiting (the notebook is the listener\'s), and writes nothing', async () => {
    seedSheet(); await seedSurvey();
    for (const a of ['signedIn', 'unknown'] as const) { account = a; expect(await captureSignedOutState(storage, deps())).toBe(false); }
    expect(files.has(CARRY_FILE)).toBe(false);
    expect(await captureSignedOutState(undefined, deps())).toBe(false);
  });
  test('SC5 nothing to carry clears the pending copy; what was already delivered is kept', async () => {
    seedSheet(); await seedSurvey();
    await captureSignedOutState(storage, deps()); expect(kept().pending).not.toBeNull();
    files.delete(SHEET_PATH); files.delete(SURVEY_FILE);
    await captureSignedOutState(storage, deps()); expect(kept().pending).toBeNull();
    files.set(CARRY_FILE, new TextEncoder().encode(JSON.stringify({ v: 1, pending: null, delivered: 'abc' })));
    await captureSignedOutState(storage, deps()); expect(kept().delivered).toBe('abc');
  });
  test('SC5 a corrupt kept file is read as nothing pending', async () => {
    files.set(CARRY_FILE, new TextEncoder().encode('{nope')); expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('later');
    account = 'signedIn'; expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('nothing');
    for (const bad of ['[]', 'null', '{"pending":3}', '{"pending":{"interests":[1,{"label":4}],"queue":"x","heard":[1]}}']) { files.set(CARRY_FILE, new TextEncoder().encode(bad)); expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('nothing'); }
  });
});

describe('delivery (SC6, SC7)', () => {
  const capture = async (): Promise<void> => { seedSheet(); await seedSurvey(); await captureSignedOutState(storage, deps()); };
  test('SC6 the sections go into an existing notebook after its own text, which is not touched; the pending copy is cleared and the text named', async () => {
    await capture(); account = 'signedIn'; exists = true; notebook = '# My notebook\n\n## What you asked for\n- Space\n\n## What I learned\n- I like long reads [L1 · heard 2 of 3]\n';
    const was = notebook;
    expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('carried');
    expect(writes.length).toBe(1); expect(writes[0].address).toBe('texture:doc1'); expect(writes[0].from).toBe(was);
    expect(notebook!.startsWith(was!.replace(/\s+$/, ''))).toBe(true);
    const doc = parse(notebook!);
    expect(doc.sections.map((s) => s.heading)).toEqual(['What you asked for', 'What I learned', 'Interests & intensity', 'Listening queue', 'Recently heard']);
    expect(doc.sections[2].lines.map((l) => l.text)).toEqual(['Jazz: deep', 'Chess: light']);
    expect(kept().pending).toBeNull(); expect(kept().delivered).toMatch(/^[0-9a-f]{24}$/);
    expect(created).toBe(0);
  });
  test('SC6 a section the notebook already holds is the listener\'s: skipped, not rewritten; the others are added', async () => {
    await capture(); account = 'signedIn'; exists = true; notebook = '# My notebook\n\n## Interests & intensity\n- Jazz: light (I changed my mind)\n';
    expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('carried');
    const doc = parse(notebook!);
    expect(doc.sections.map((s) => s.heading)).toEqual(['Interests & intensity', 'Listening queue', 'Recently heard']);
    expect(doc.sections[0].lines.map((l) => l.text)).toEqual(['Jazz: light (I changed my mind)']);
  });
  test('SC6 with no notebook (the computer says none) one is made and holds the text', async () => {
    await capture(); account = 'signedIn'; exists = false;
    expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('carried');
    expect(created).toBe(1); expect(writes[0].from).toBeNull();
    expect(notebook!.startsWith('# My notebook\n\n## Interests & intensity\n- Jazz: deep')).toBe(true);
  });
  test('SC6 merging by hand: every section already there is the same text; an empty notebook is the seed', () => {
    const t = '## Interests & intensity\n- A: steady\n';
    expect(mergeCarryText('# My notebook\n\n## Interests & Intensity\n- other\n', t)).toBe('# My notebook\n\n## Interests & Intensity\n- other\n');
    expect(mergeCarryText(null, t)).toBe('# My notebook\n\n## Interests & intensity\n- A: steady\n'); expect(mergeCarryText('  \n', t)).toBe(mergeCarryText(null, t));
    expect(mergeCarryText('# N\r\n\r\n## Other\r\n- x\r\n', t)).toBe('# N\r\n\r\n## Other\r\n- x\n\n## Interests & intensity\n- A: steady\n');
  });
  test('SC7 once: a second call finds nothing pending; the same text captured again is not delivered again', async () => {
    await capture(); account = 'signedIn'; exists = true; notebook = '# My notebook\n';
    expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('carried');
    expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('nothing');
    account = 'signedOut'; await captureSignedOutState(storage, deps()); expect(kept().pending).toBeNull();     // the same text is already delivered
    expect(writes.length).toBe(1);
  });
  test('SC7 a notebook that already holds the text writes nothing and still clears the pending copy (a write whose answer was lost)', async () => {
    await capture(); account = 'signedIn'; exists = true; notebook = '# My notebook\n\n' + buildStateCarryText(kept().pending!);
    expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('already');
    expect(writes).toEqual([]); expect(kept().pending).toBeNull();
  });
  test('SC7 two calls at once are one', async () => {
    await capture(); account = 'signedIn'; exists = true; notebook = '# My notebook\n';
    const [a, b] = await Promise.all([carrySignedOutStateOnSignIn(storage, deps()), carrySignedOutStateOnSignIn(storage, deps())]);
    expect([a, b]).toEqual(['carried', 'carried']); expect(writes.length).toBe(1);
  });
  test('SC7 signed out nothing is delivered and the copy waits', async () => {
    await capture(); expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('later');
    expect(kept().pending).not.toBeNull(); expect(writes).toEqual([]);
  });
});

describe('a try that does not land (SC8)', () => {
  const ready = async (): Promise<void> => { seedSheet(); await seedSurvey(); await captureSignedOutState(storage, deps()); account = 'signedIn'; exists = true; notebook = '# My notebook\n'; };
  test('SC8 a computer that cannot answer: nothing is created, nothing marked, the next call tries again', async () => {
    await ready(); askable = false;
    expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('later');
    expect(created).toBe(0); expect(writes).toEqual([]); expect(kept().pending).not.toBeNull(); expect(kept().delivered).toBe('');
    askable = true; expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('carried');
  });
  test('SC8 a busy editor and a refused write leave the pending copy', async () => {
    await ready();
    for (const e of ['busy', 'failed'] as const) { editor = e; expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('later'); expect(kept().pending).not.toBeNull(); expect(kept().delivered).toBe(''); }
    editor = 'saved'; expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('carried');
  });
  test('SC8 an unreadable key delivers nothing', async () => {
    await ready(); account = 'unknown'; expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('later'); expect(writes).toEqual([]);
  });
  test('SC8 the page\'s view says a copy is waiting until it lands, and what the try said', async () => {
    await ready(); editor = 'busy';
    expect(await carryView(storage)).toEqual({ pending: true, parked: false, status: '' });
    expect(await carryAct(storage, deps())).toEqual({ pending: true, parked: false, status: 'later' });
    editor = 'saved'; expect(await carryAct(storage, deps())).toEqual({ pending: false, parked: false, status: 'carried' });
  });
});

describe('the account moves on (SC9)', () => {
  test('SC9 an account that signed out during the delivery gets no notebook line and no file', async () => {
    seedSheet(); await seedSurvey(); await captureSignedOutState(storage, deps()); account = 'signedIn'; exists = true; notebook = '# My notebook\n';
    let n = 0; during = () => { if (++n === 2) nextGeneration(); };                                        // the computer is asked, and the account moves while it answers
    expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('later');
    expect(writes).toEqual([]);
    expect(kept().delivered).toBe('');
  });
  test('SC9 a write that is saved just as the account moves on leaves no marker', async () => {
    seedSheet(); await seedSurvey(); await captureSignedOutState(storage, deps()); account = 'signedIn'; exists = true; notebook = '# My notebook\n';
    const d = deps(); const w = d.writeAutomatic; d.writeAutomatic = async (a, t, f) => { const r = await w(a, t, f); nextGeneration(); return r; };
    expect(await carrySignedOutStateOnSignIn(storage, d)).toBe('later');
    expect(kept().delivered).toBe('');                                                                     // the wipe (sign-out) owns the file now; nothing new was written under the new generation
  });
  test('SC9 a capture begun for an account that moved on writes nothing', async () => {
    seedSheet(); await seedSurvey();
    const d = deps(); d.account = async () => { nextGeneration(); return 'signedOut'; };
    expect(await captureSignedOutState(storage, d)).toBe(false); expect(files.has(CARRY_FILE)).toBe(false);
  });
});

describe('sign-out (SC10)', () => {
  test('SC10 the wipe list removes the survey and the carry (and the paths are in wipedPaths); a delivery in flight is forgotten', async () => {
    seedSheet(); await seedSurvey(); await captureSignedOutState(storage, deps());
    expect(files.has(CARRY_FILE) && files.has(SURVEY_FILE)).toBe(true);
    expect(wipedPaths()).toContain(CARRY_FILE); expect(wipedPaths()).toContain(SURVEY_FILE);
    expect(WIPES.map((w) => w.name)).toEqual(expect.arrayContaining(['onboarding-survey', 'state-carry']));
    const failed = await wipeAll(storage, undefined, WIPES);
    expect(failed).toEqual([]); expect(files.has(CARRY_FILE)).toBe(false); expect(files.has(SURVEY_FILE)).toBe(false); expect(files.has(SHEET_PATH)).toBe(false);
    expect(await carryView(storage)).toEqual({ pending: false, parked: false, status: '' });
    await wipeCarry(storage); await wipeCarry(undefined);
    const stuck = { fs: { rm: async () => { throw new Error('EIO'); }, stat: async () => ({}) } } as never;
    await expect(wipeCarry(stuck)).rejects.toThrow('EIO');
  });
  test('SC10 signed in, the finished topics step writes the readable interests section once; a section already there is the listener\'s', async () => {
    account = 'signedIn'; exists = true; notebook = '# My notebook\n\n## What you asked for\n- Jazz\n';
    await surveyAct('set', 'Jazz', '3', 'Jazz\nChess', storage, { signedOut: async () => false });
    await settleInterests(storage, ['Jazz', 'Chess'], deps());
    expect(parse(notebook!).sections.map((s) => [s.heading, s.lines.map((l) => l.text)])).toEqual([['What you asked for', ['Jazz']], ['Interests & intensity', ['Jazz: deep', 'Chess: steady']]]);
    await surveyAct('set', 'Jazz', '0', 'Jazz\nChess', storage, { signedOut: async () => false });
    await settleInterests(storage, ['Jazz', 'Chess'], deps());
    expect(parse(notebook!).sections[1].lines.map((l) => l.text)).toEqual(['Jazz: deep', 'Chess: steady']);   // not rewritten
    expect(writes.length).toBe(1);
  });
  test('SC10 signed out, the finished topics step only keeps the picks and the pending copy; nothing is sent', async () => {
    seedSheet(); await settleInterests(storage, ['Space', 'Chess'], deps());
    expect((await readSurvey(storage)).picks).toEqual([{ label: 'Space', level: 2 }, { label: 'Chess', level: 2 }]);
    expect(kept().pending).toMatchObject({ interests: [{ label: 'Space', level: 2 }, { label: 'Chess', level: 2 }], queue: ['Up next one', 'Up next clip'] });
    expect(writes).toEqual([]); expect(created).toBe(0);
  });
  test('SC10 signed in with a signed-out copy not yet delivered, the first run adds its interests to the same copy and keeps the queue', async () => {
    seedSheet(); await seedSurvey(); await captureSignedOutState(storage, deps());
    account = 'signedIn'; exists = true; notebook = '# My notebook\n'; editor = 'busy';
    await settleInterests(storage, ['Jazz', 'Chess'], deps());
    expect(kept().pending).toMatchObject({ queue: ['Up next one', 'Up next clip'], heard: ['Second heard story', 'First heard story'] });
    editor = 'saved'; expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('carried');
    expect(parse(notebook!).sections.map((s) => s.heading)).toEqual(['Interests & intensity', 'Listening queue', 'Recently heard']);
  });
  test('SC10 the first run never throws on the survey: a refusing computer is a quiet no-op', async () => {
    account = 'signedIn'; const d = deps(); d.net.json = async () => { throw new Error('down'); };
    await settleInterests(storage, ['Jazz'], d); await settleInterests(undefined, ['Jazz'], d);
    expect(writes).toEqual([]);
  });
});

const refused403 = (): HTTPError => new HTTPError(403, '403: the key lacks the scope for /api/texture/edition: cloud_computer_not_entitled');
const inn = { signedOut: async () => false, changed: (s: never) => captureSignedOutState(s, deps()).then(() => undefined) };

describe('a free-tier listener keeps listening (B1: signed in, no computer)', () => {
  test('B1 the pending copy follows the listener while the computer cannot take it: today\'s picks, queue and heard, not the day of sign-up', async () => {
    seedSheet(); await seedSurvey(); await captureSignedOutState(storage, deps());
    account = 'signedIn'; exists = true; refusal = refused403();
    expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('no_computer');
    expect(kept().pending!.interests).toEqual([{ label: 'Jazz', level: 3 }, { label: 'Chess', level: 1 }]);
    // time passes on the phone: a new story heard, one queued, and the survey moved (the account's picks now)
    files.set(SHEET_PATH, new TextEncoder().encode(SHEET([entry('h9', 'story', 'heard', 'Heard while free'), entry('h1', 'story', 'heard', 'First heard story'), entry('a9', 'story', 'ahead', 'Queued while free')])));
    await surveyAct('set', 'Chess', '0', 'Jazz\nChess', storage, inn as never);
    expect(kept().pending).toEqual({ interests: [{ label: 'Jazz', level: 3 }, { label: 'Chess', level: 0 }], queue: ['Queued while free'], heard: ['First heard story', 'Heard while free'] });
    // a computer comes (an upgrade, an invitation): the latest text is what lands
    refusal = null; notebook = '# My notebook\n';
    expect(await carryAct(storage, deps())).toEqual({ pending: false, parked: false, status: 'carried' });
    expect(parse(notebook!).sections.map((s) => [s.heading, s.lines.map((l) => l.text)])).toEqual([['Interests & intensity', ['Jazz: deep', 'Chess: skip']], ['Listening queue', ['Queued while free']], ['Recently heard', ['First heard story', 'Heard while free']]]);
  });
  test('B1 a listener who signed in with nothing to carry and finishes the topics step has the copy kept (parked) and keeps it current', async () => {
    account = 'signedIn'; exists = true; refusal = refused403(); seedSheet();
    await settleInterests(storage, ['Space', 'Chess'], deps());                                           // settle: current queue and heard from the sheet, the account's picks
    expect(kept().pending).toMatchObject({ interests: [{ label: 'Space', level: 2 }, { label: 'Chess', level: 2 }], queue: ['Up next one', 'Up next clip'], heard: ['Second heard story', 'First heard story'] });
    expect(await carryView(storage)).toEqual({ pending: true, parked: true, status: '' });
    files.set(SHEET_PATH, new TextEncoder().encode(SHEET([entry('a7', 'story', 'ahead', 'Later queue')])));
    await surveyAct('set', 'Space', '3', 'Space\nChess', storage, inn as never);
    expect(kept().pending).toEqual({ interests: [{ label: 'Space', level: 3 }, { label: 'Chess', level: 2 }], queue: ['Later queue'], heard: [] });
  });
  test('B1 an unknown key captures nothing even with a copy pending; a delivered account with nothing waiting captures nothing', async () => {
    seedSheet(); await seedSurvey(); await captureSignedOutState(storage, deps());
    const was = text(CARRY_FILE); account = 'unknown';
    await surveyAct('set', 'Jazz', '0', 'Jazz\nChess', storage, { signedOut: async () => false, changed: (s) => captureSignedOutState(s as never, deps()).then(() => undefined) });
    expect(text(CARRY_FILE)).toBe(was);
    account = 'signedIn'; exists = true; notebook = '# My notebook\n'; expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('carried');
    const after = text(CARRY_FILE);
    await surveyAct('set', 'Jazz', '1', 'Jazz\nChess', storage, inn as never); expect(text(CARRY_FILE)).toBe(after);   // the notebook is the listener's now
  });
});

describe('an account that moves on while the first run settles (B4)', () => {
  test('B4 a sign-out during the survey read aborts settleInterests: no pending copy, no notebook line', async () => {
    account = 'signedIn'; exists = true; notebook = '# My notebook\n'; seedSheet();
    let reads = 0;
    const inner = (storage as unknown as { fs: { readFile(p: string): Promise<Uint8Array> } }).fs;
    const racing = { fs: { ...inner, readFile: async (p: string) => { const n = p === SURVEY_FILE ? ++reads : 0; try { return await inner.readFile(p); } finally { if (n === 2) nextGeneration(); } } } } as never;   // the second read of the survey is the one settleInterests makes for its snapshot
    await settleInterests(racing, ['Jazz', 'Chess'], deps());
    expect(reads).toBe(2); expect(files.has(CARRY_FILE)).toBe(false); expect(writes).toEqual([]); expect(asked).toBe(0);
  });
  test('B4 a sign-out while the topics are kept (before the account is read) also stops it', async () => {
    account = 'signedIn'; exists = true; notebook = '# My notebook\n'; seedSheet();
    const d = deps(); d.account = async () => { nextGeneration(); return 'signedIn'; };
    await settleInterests(storage, ['Jazz'], d);
    expect(files.has(CARRY_FILE)).toBe(false); expect(writes).toEqual([]);
  });
});

describe('a computer that says no (B5: 403 cloud_computer_not_entitled)', () => {
  const ready = async (): Promise<void> => { seedSheet(); await seedSurvey(); await captureSignedOutState(storage, deps()); account = 'signedIn'; exists = true; notebook = '# My notebook\n'; };
  test('B5 a 403 is parked: the copy is kept as it is, the view says parked (so the page stops its 30 second poll), and the try is quiet', async () => {
    await ready(); const was = text(CARRY_FILE); refusal = refused403();
    expect(await carryAct(storage, deps())).toEqual({ pending: true, parked: true, status: 'no_computer' });
    expect(text(CARRY_FILE)).toBe(was); expect(writes).toEqual([]); expect(created).toBe(0);
    const n = asked;
    await settleInterests(storage, ['Jazz', 'Chess'], deps());                                           // the first run's finish does not ask a parked computer again
    expect(asked).toBe(n);
    expect(await carryView(storage)).toEqual({ pending: true, parked: true, status: 'no_computer' });
  });
  test('B5 the contract\'s slow poll waits for a copy that is not parked, and the first try is once', () => {
    const src = readFileSync(new URL('./members-onboarding.contract', import.meta.url), 'utf8');
    expect(src).toMatch(/task obCarrySlow when [^\n]*carry\.pending and not carry\.parked and carryTick > 0/); expect(src).toMatch(/task obCarryFirst when [^\n]*carryTick == 0/);
    expect(readFileSync(new URL('./onboarding-survey.contract', import.meta.url), 'utf8')).toMatch(/shape CarryView\n  pending: bool\n  parked: bool\n  status: string/);
  });
  test('B5 a 403 on the notebook\'s own text is parked the same way', async () => {
    await ready(); const d = deps(); const j = d.net.json; d.net.json = async (path, opts) => { if (path.startsWith('/api/texture/documents/')) throw refused403(); return j(path, opts); };
    expect(await carrySignedOutStateOnSignIn(storage, d)).toBe('no_computer'); expect(kept().pending).not.toBeNull();
  });
  test('B5 a 403 on making the notebook is parked the same way', async () => {
    await ready(); exists = false; const d = deps(); const j = d.net.json; d.net.json = async (path, opts) => { if (path === '/api/texture/documents') throw refused403(); return j(path, opts); };
    expect(await carrySignedOutStateOnSignIn(storage, d)).toBe('no_computer'); expect(kept().pending).not.toBeNull(); expect(created).toBe(0);
  });
  test('B5 a 5xx, a 429 and a network error are `later`: not parked, tried again', async () => {
    await ready();
    for (const e of [new HTTPError(503, 'HTTP 503'), new HTTPError(500, 'HTTP 500'), new HTTPError(429, '429: rate limited', 5), new Error('offline')]) {
      refusal = e; expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('later');
      expect(await carryView(storage)).toEqual({ pending: true, parked: false, status: '' });
    }
    refusal = null; expect(await carrySignedOutStateOnSignIn(storage, deps())).toBe('carried');
  });
  test('B5 an explicit try goes through when parked, and a computer that can take the copy carries it and unparks', async () => {
    await ready(); refusal = refused403(); await carryAct(storage, deps()); const n = asked;
    await carryAct(storage, deps()); expect(asked).toBeGreaterThan(n);                                    // the explicit try asks once more
    refusal = null; expect(await carryAct(storage, deps())).toEqual({ pending: false, parked: false, status: 'carried' });
  });
  test('B5 a sign-out forgets the parking (a new account asks again)', async () => {
    await ready(); refusal = refused403(); await carryAct(storage, deps());
    expect((await carryView(storage)).parked).toBe(true);
    await wipeCarry(storage); expect((await carryView(storage)).parked).toBe(false);
    await ready(); refusal = refused403(); await carryAct(storage, deps()); nextGeneration(); expect((await carryView(storage)).parked).toBe(false);
  });
});

describe('the raw pending copy is bounded when it is written (SC12)', () => {
  test('SC12 an oversized, unscrubbed snapshot is kept as 40/25/40 clean items in at most 6 KB', async () => {
    const many = (n: number, p: string): string[] => Array.from({ length: n }, (_, i) => `${p} ${i} jane@example.com ${'word '.repeat(40)}`);
    const snap: Snapshot = { interests: Array.from({ length: 100 }, (_, i) => ({ label: `Topic ${i} choir_sk_ABCDEFGH`, level: 2 })), queue: many(100, 'Q'), heard: many(100, 'H') };
    expect(await captureSignedOutState(storage, deps(), snap)).toBe(true);
    const raw = text(CARRY_FILE);
    expect(raw).not.toMatch(/jane@|choir_sk_/);
    const p = kept().pending!;
    expect(p.interests.length).toBeLessThanOrEqual(LIMITS.interests); expect(p.queue.length).toBeLessThanOrEqual(LIMITS.queue); expect(p.heard.length).toBeLessThanOrEqual(LIMITS.heard);
    expect(new TextEncoder().encode(buildStateCarryText(p)).length).toBeLessThanOrEqual(LIMITS.bytes);
    expect(boundSnapshot(p)).toEqual(p); expect(buildStateCarryText(p)).toBe(buildStateCarryText(snap));
  });
  test('SC12 the surveyEnv answers signedOut only for a key that is absent (unknown is not signed out)', async () => {
    const { surveyEnv } = await import('./state-carry.ts');
    for (const [a, out] of [['signedOut', true], ['signedIn', false], ['unknown', false]] as const) { account = a; expect(await surveyEnv(storage, deps()).signedOut!()).toBe(out); }
  });
});
