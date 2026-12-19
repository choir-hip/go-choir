// Shows (Slice 1a): the launcher's Podcasts square becomes Shows. One home (`shows:`, with `podcasts:` resolving to it), five text tabs, the whole podcast app kept, and an official YouTube
// player page (`youtube:video/<id>`). Everything here is shared Exact code; nothing native is added, and no Google sign-in is part of this slice (the YouTube tab opens any pasted link).
// Failure list, written before the code:
//  Y1 parseYouTubeUrl takes watch?v=, youtu.be/, shorts/, live/, embed/, m. and music. hosts, with or without a scheme or www; t= / start= as 95, 95s, 1m30s, 1h2m3s; clamped to a whole, non-negative number.
//  Y2 it refuses an id that is not exactly 11 of [A-Za-z0-9_-], a look-alike host (youtube.com.evil.example, evilyoutube.com, youtu.be.evil.example, youtube.com@evil.example), javascript:, data:, file:, ftp:, a port,
//     credentials, a page that is not a video (/results, /@channel, /playlist), and anything over 2048 characters.
//  Y3 the embed URL and the outbound watch URL are exactly the official forms; a start of 0 still writes start=0 in the embed and no t= in the watch link.
//  Y4 the address `youtube:video/<id>` (and `@<sec>`) round-trips, and a damaged address is nothing.
//  Y5 `shows:` is the one home and `podcasts:` resolves to it (pages.ts canonical, an open page file, the launcher's place); podcast:show/ and podcast:episode/ addresses are untouched and both homes run the podcast home.
//  Y6 the launcher names the square Shows (label and accessible name), keeps its slot, glyph and test id; search finds it as "shows" and as "podcasts".
//  Y7 recents: kept in app:/data/shows-youtube-recents.json, newest first, one per video (the newer start wins), capped at 50, a damaged file is empty, a stranger's field is dropped, and a write that
//     began before a sign-out is refused (account generation); sign-out removes the file (WIPES and wipedPaths name it); the grants name it.
//  Y8 opening a video page (the resource) records it once and answers the player facts; a bad address answers a plain sentence; pasting a link answers the address to open or a sentence.
//  Y9 one audible source: queueAct('pause') pauses what plays and only that (nothing on air: nothing starts); the contract sends it when a youtube page is in front, once per page.
//  Y10 the YouTube page: the official iframe is mounted only while the page is in front, at least 220 tall and the full width, no `allow` (Exact 2's iframe has none: residual), nothing laid over it; the
//      "Open in YouTube" link and "Back to Shows" are there; no stream, caption or ad code anywhere in the shared source.
//  Y11 five tabs, in order (Latest, Podcasts, YouTube, Playlists, Subscriptions), each a ChoiceWord with the page header "Shows"; no 1px, no border, no pill; Color Field tokens only; the podcast pages stay.
//  Y12 the podcast home answers on `shows:` and on `podcasts:`; suggestions only on the Podcasts tab.
import { beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync, readdirSync } from 'node:fs';
import * as Y from './shows-youtube-model.ts';
import * as S from './shows-youtube.ts';
import * as P from './podcast.ts';
import * as M from './podcast-model.ts';
import * as Pg from './pages.ts';
import * as C from './cards.ts';
import { WIPES, wipeAll, wipedPaths } from './account.ts';
import { adoptNative, bindNative, nextGeneration, resetSeam, resetSession } from './api.ts';
import { forgetOnboarding } from './onboarding.ts';
import { queueAct, radioPlayAudio, wipeRadio } from './radio-bridge.ts';

const src = (f: string): string => readFileSync(new URL(f, import.meta.url), 'utf8');
const ID = 'dQw4w9WgXcQ';

// ---- Y1 .. Y4 the parser and the addresses

describe('Y1 the links that open', () => {
  const ok = (raw: string, sec = 0, id = ID): void => {
    const p = Y.parseYouTubeUrl(raw);
    expect(p, raw).not.toBeNull();
    expect(p!.videoId, raw).toBe(id); expect(p!.startSec, raw).toBe(sec);
  };
  test('watch, short link, shorts, live, embed, mobile and music hosts', () => {
    ok(`https://www.youtube.com/watch?v=${ID}`);
    ok(`https://youtube.com/watch?v=${ID}`);
    ok(`http://youtube.com/watch?v=${ID}`);
    ok(`https://m.youtube.com/watch?v=${ID}`);
    ok(`https://music.youtube.com/watch?v=${ID}&list=RDAMVM${ID}`);
    ok(`https://youtu.be/${ID}`);
    ok(`https://youtu.be/${ID}?si=abc123`);
    ok(`https://www.youtube.com/shorts/${ID}`);
    ok(`https://www.youtube.com/live/${ID}?feature=share`);
    ok(`https://www.youtube.com/embed/${ID}`);
    ok(`https://m.youtube.com/shorts/${ID}/`);
    ok(`  https://youtu.be/${ID}\n`);
  });
  test('a link pasted without its scheme', () => {
    ok(`youtube.com/watch?v=${ID}`); ok(`www.youtube.com/watch?v=${ID}`); ok(`youtu.be/${ID}`); ok(`m.youtube.com/shorts/${ID}`);
  });
  test('a hyphen and an underscore are part of an id', () => { ok('https://youtu.be/a-b_c-d_e-f', 0, 'a-b_c-d_e-f'); });
  test('the start: seconds, 95s, 1m30s, 1h2m3s, start=, a fragment', () => {
    ok(`https://youtu.be/${ID}?t=95`, 95);
    ok(`https://youtu.be/${ID}?t=95s`, 95);
    ok(`https://youtu.be/${ID}?t=1m30s`, 90);
    ok(`https://youtu.be/${ID}?t=1h2m3s`, 3723);
    ok(`https://youtu.be/${ID}?t=2m`, 120);
    ok(`https://www.youtube.com/watch?v=${ID}&t=1m30s`, 90);
    ok(`https://www.youtube.com/watch?v=${ID}&start=42`, 42);
    ok(`https://www.youtube.com/watch?v=${ID}#t=75`, 75);
    ok(`https://www.youtube.com/watch?v=${ID}&t=0`, 0);
  });
  test('a start that is not a time is zero, a negative one is zero, a huge one is held to a day', () => {
    ok(`https://youtu.be/${ID}?t=soon`, 0); ok(`https://youtu.be/${ID}?t=-30`, 0); ok(`https://youtu.be/${ID}?t=1.5e3`, 0); ok(`https://youtu.be/${ID}?t=1m1m`, 0);
    expect(Y.parseYouTubeUrl(`https://youtu.be/${ID}?t=99999999999`)!.startSec).toBe(Y.MAX_START);
    expect(Y.MAX_START).toBeLessThanOrEqual(86400);
    expect(Number.isInteger(Y.parseYouTubeUrl(`https://youtu.be/${ID}?t=12`)!.startSec)).toBe(true);
  });
});

describe('Y2 the links that never open', () => {
  const no = (raw: string): void => { expect(Y.parseYouTubeUrl(raw), raw).toBeNull(); };
  test('an id that is not eleven of the allowed characters', () => {
    no('https://youtu.be/short'); no(`https://youtu.be/${ID}x`); no('https://youtu.be/dQw4w9WgXc!'); no('https://youtu.be/dQw4w9WgXc '); no('https://youtu.be/dQw4w9WgXc.');
    no('https://www.youtube.com/watch?v='); no('https://www.youtube.com/watch?v=dQw4w9WgXc'); no('https://www.youtube.com/watch'); no(`https://www.youtube.com/watch?x=${ID}`);
    no('https://www.youtube.com/watch?v=dQw4w9WgXc%20'); no('https://www.youtube.com/watch?v=dQw4w9WgXc%00'); no('https://youtu.be/dQw4w9WgXcé');
  });
  test('look-alike hosts', () => {
    no(`https://youtube.com.evil.example/watch?v=${ID}`); no(`https://www.youtube.com.evil.example/watch?v=${ID}`); no(`https://evilyoutube.com/watch?v=${ID}`);
    no(`https://notyoutu.be/${ID}`); no(`https://youtu.be.evil.example/${ID}`); no(`https://evil.example/youtube.com/watch?v=${ID}`); no(`https://evil.example/?u=https://youtu.be/${ID}`);
    no(`https://youtube.com@evil.example/watch?v=${ID}`); no(`https://xn--youtube-9ta.com/watch?v=${ID}`); no(`https://youtubе.com/watch?v=${ID}`); no(`https://www.youtube-nocookie.com/embed/${ID}`);
    no(`https://youtube.co/watch?v=${ID}`); no(`https://yo.utube.com/watch?v=${ID}`); no(`https://studio.youtube.com/watch?v=${ID}`);
  });
  test('other schemes, ports, credentials, and pages that are not a video', () => {
    no(`javascript:alert(1)//youtube.com/watch?v=${ID}`); no(`JavaScript:fetch('//x')`); no(`data:text/html,<iframe src="https://youtu.be/${ID}">`); no(`file:///youtube.com/watch?v=${ID}`);
    no(`ftp://youtube.com/watch?v=${ID}`); no(`vbscript:youtu.be/${ID}`); no(`//youtu.be/${ID}`);
    no(`https://youtu.be:8443/${ID}`); no(`https://user:pass@youtu.be/${ID}`); no(`https://user@www.youtube.com/watch?v=${ID}`);
    no('https://www.youtube.com/results?search_query=cats'); no('https://www.youtube.com/@somechannel'); no('https://www.youtube.com/playlist?list=PL1234567890A'); no('https://www.youtube.com/channel/UC1234567890abcdefghijkl'); no('https://youtu.be/');
    no(`https://www.youtube.com/watch/${ID}`); no(`https://www.youtube.com/embed/${ID}/extra`); no(`https://www.youtube.com/live/`);
  });
  test('nothing, a word, a sentence, a huge string', () => {
    no(''); no('   '); no('hello'); no('not a link at all'); no(`https://youtu.be/${ID} and more words`); no('https://youtu.be/' + 'a'.repeat(3000)); no(`https://www.youtube.com/watch?v=${ID}&x=${'y'.repeat(2100)}`);
    no(undefined as never); no(7 as never); no(null as never);
  });
});

describe('Y3 the official forms', () => {
  test('the embed URL and the watch link', () => {
    const p = Y.parseYouTubeUrl(`https://youtu.be/${ID}?t=1m30s`)!;
    expect(p.embedUrl).toBe(`https://www.youtube.com/embed/${ID}?playsinline=1&controls=1&enablejsapi=1&rel=0&start=90`);
    expect(p.watchUrl).toBe(`https://www.youtube.com/watch?v=${ID}&t=90s`);
  });
  test('a start of zero: start=0 in the embed, no t= in the watch link', () => {
    const p = Y.parseYouTubeUrl(`https://www.youtube.com/shorts/${ID}`)!;
    expect(p.embedUrl).toBe(`https://www.youtube.com/embed/${ID}?playsinline=1&controls=1&enablejsapi=1&rel=0&start=0`);
    expect(p.watchUrl).toBe(`https://www.youtube.com/watch?v=${ID}`);
  });
  test('the page has no other way to build a player address', () => {
    expect(Y.embedUrl('x')).toBeNull(); expect(Y.watchUrl('x', 5)).toBeNull();
    expect(Y.embedUrl(ID, 3.9)).toBe(`https://www.youtube.com/embed/${ID}?playsinline=1&controls=1&enablejsapi=1&rel=0&start=3`);
  });
});

describe('Y4 the address of a video page', () => {
  test('round trip', () => {
    expect(Y.youtubeAddress(ID, 0)).toBe(`youtube:video/${ID}`);
    expect(Y.youtubeAddress(ID, 95)).toBe(`youtube:video/${ID}@95`);
    expect(Y.parseYouTubeAddress(`youtube:video/${ID}`)).toEqual({ videoId: ID, startSec: 0 });
    expect(Y.parseYouTubeAddress(`youtube:video/${ID}@95`)).toEqual({ videoId: ID, startSec: 95 });
  });
  test('a damaged address is nothing', () => {
    for (const a of ['youtube:video/', 'youtube:video/short', `youtube:video/${ID}@x`, `youtube:video/${ID}@-5`, `youtube:video/${ID}@1@2`, `youtube:video/${ID}/more`, `youtube:${ID}`, `shows:`, `podcast:show/x`, `javascript:youtube:video/${ID}`, ''])
      expect(Y.parseYouTubeAddress(a), a).toBeNull();
    expect(Y.youtubeAddress('bad', 3)).toBe('');
  });
});

// ---- Y5, Y6 the home and the launcher

describe('Y5 shows: is the home and podcasts: resolves to it', () => {
  test('the one canonical form', () => {
    expect(Pg.canonical('podcasts:')).toBe('shows:'); expect(Pg.canonical('shows:')).toBe('shows:'); expect(Y.SHOWS_HOME).toBe('shows:'); expect(M.HOME).toBe('shows:');
    expect(Y.canonicalShows('podcasts:')).toBe('shows:');
    expect(Pg.canonical('podcast:show/abc')).toBe('podcast:show/abc'); expect(Pg.canonical('podcast:episode/abc/def?at=5')).toBe('podcast:episode/abc/def?at=5');
    expect(Pg.canonical(`youtube:video/${ID}@5`)).toBe(`youtube:video/${ID}@5`);
  });
  test('kinds and titles', () => {
    for (const a of ['shows:', 'podcasts:', 'podcast:show/x', 'podcast:episode/x/y', `youtube:video/${ID}`]) expect(Pg.kindOf(a), a).toBe('podcast');
    expect(Pg.defaultTitle('shows:')).toBe('Shows'); expect(Pg.defaultTitle('podcasts:')).toBe('Shows');
    expect(Pg.defaultTitle(`youtube:video/${ID}`)).toBe('YouTube video');
    expect(Pg.defaultTitle('podcast:show/x')).toBe('Show'); expect(Pg.defaultTitle('podcast:episode/x')).toBe('Episode');
  });
  test('an old address opens the new home once, and a saved page file with the old address loads as the new', async () => {
    const files = new Map<string, Uint8Array>();
    const st = { fs: { readFile: async (p: string) => { const b = files.get(p); if (!b) throw new Error('no'); return b; }, atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); }, rm: async (p: string) => { files.delete(p); }, mkdir: async () => {} } } as never;
    Pg.forget(); resetSession();
    files.set(Pg.PAGES_FILE, new TextEncoder().encode(JSON.stringify({ pages: [{ address: 'podcasts:', title: 'Podcasts' }, { address: 'shows:', title: 'Shows' }], recency: ['podcasts:'] })));
    let v = await Pg.pagesView(st);
    expect(v.rows.map((r) => r.address).sort()).toEqual(['radio:', 'shows:']);
    v = await Pg.pagesOpen(st, 'podcasts:', 'Podcasts');
    expect(v.rows.filter((r) => r.address === 'shows:').length).toBe(1); expect(v.top).toBe('shows:');
    await Pg.wipePages(st);
  });
});

describe('Y6 the launcher', () => {
  test('the place is called Shows, keeps its slug and opens shows:', () => {
    const p = C.places(undefined).find((x) => x.slug === 'podcasts')!;
    expect(p).toBeDefined(); expect(p.name).toBe('Shows'); expect(p.address).toBe('shows:');
    expect(C.places(undefined).map((r) => r.slug)).toEqual(['paper', 'textures', 'files', 'mail', 'podcasts', 'activity', 'settings']);
  });
  test('search finds it as shows and as podcasts', () => {
    const pl = C.places(undefined);
    expect(C.localHits('shows', [], pl, [], [])[0].address).toBe('shows:');
    expect(C.localHits('podcast', [], pl, [], [])[0].address).toBe('shows:');
    expect(C.localHits('youtube', [], pl, [], [])[0].address).toBe('shows:');
  });
  test('the nine keys keep their order and the glyph; the label and the accessible name say Shows', () => {
    const t = src('launcher.contract');
    expect(t).toContain('KeyGlyph(slug="podcasts", name="Shows", address="shows:", cols=3)');
    expect(t).not.toContain('name="Podcasts"');
    const keys = [...t.matchAll(/KeyGlyph\(slug="([a-z]+)"/g)].map((m) => m[1]);
    expect(keys).toEqual(['radio', 'notebook', 'paper', 'textures', 'files', 'mail', 'imported', 'podcasts', 'settings']);
    expect(t).toContain('aria-label=`Open ${name}`'); expect(t).toContain('testId=`place-${slug}`');
    expect(t).toContain('M6 11a6 6 0 0 0 12 0M12 17.5v3.5M9 21h6');
  });
  test('the real-device proof still looks for the place it drives', () => {
    const p = readFileSync(new URL('../scripts/proof-real.sh', import.meta.url), 'utf8');
    expect(p).toMatch(/shows-\[a-z-\]\+/); expect(p).toContain('place podcasts 900; step "tap shows-tab-podcasts"');
  });
});

// ---- Y7, Y8 the recents store

type Files = Map<string, Uint8Array>;
const files: Files = new Map();
let slowWrite: Promise<void> | null = null;
const storage = {
  fs: {
    readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('no'), { code: 'ENOENT' }); return b; },
    atomicWriteFile: async (p: string, d: Uint8Array) => { if (slowWrite) await slowWrite; files.set(p, d); },
    mkdir: async () => {},
    rm: async (p: string) => { for (const k of [...files.keys()]) if (k === p || k.startsWith(p + '/')) files.delete(k); },
  },
} as never;
const stored = (): { items: { id: string; start: number; at: number }[] } => JSON.parse(new TextDecoder().decode(files.get(S.RECENTS_FILE)!));
const vid = (n: number): string => `v${String(n).padStart(10, '0')}`;
const open = (id: string, sec = 0, tick = 0) => S.youtubeVideo({ address: Y.youtubeAddress(id, sec), tick }, storage);

beforeEach(() => { S.forget(); files.clear(); slowWrite = null; resetSession(); bindNative(null); });

describe('Y7 recents', () => {
  test('the file, newest first, one per video, the newer start wins', async () => {
    expect(S.RECENTS_FILE).toBe('app:/data/shows-youtube-recents.json');
    await open(vid(1)); await open(vid(2), 30); await open(vid(1), 90);
    const list = await S.youtubeRecents({ address: 'shows:', tab: 'youtube', tick: 0 }, storage);
    expect(list.rows.map((r) => r.videoId)).toEqual([vid(1), vid(2)]);
    expect(list.rows[0].startSec).toBe(90);
    expect(stored().items.map((i) => i.id)).toEqual([vid(1), vid(2)]);
  });
  test('opening the video that is already in front writes nothing again', async () => {
    await open(vid(1)); const first = files.get(S.RECENTS_FILE); files.delete(S.RECENTS_FILE);
    await open(vid(1));
    expect(files.has(S.RECENTS_FILE)).toBe(false); expect(first).toBeDefined();
  });
  test('at most 50', async () => {
    expect(Y.RECENTS_MAX).toBe(50);
    for (let i = 0; i < 60; i++) await open(vid(i));
    const l = await S.youtubeRecents({ address: 'shows:', tab: 'youtube', tick: 0 }, storage);
    expect(l.rows.length).toBe(50); expect(l.rows[0].videoId).toBe(vid(59)); expect(l.rows[49].videoId).toBe(vid(10));
    expect(stored().items.length).toBe(50);
  });
  test('the pure list: capped, deduped, a stranger dropped', () => {
    let l: Y.Recent[] = [];
    for (let i = 0; i < 120; i++) l = Y.noteRecent(l, { id: vid(i % 70), start: i, at: i });
    expect(l.length).toBe(50); expect(new Set(l.map((r) => r.id)).size).toBe(50);
    const d = Y.decodeRecents({ items: [{ id: ID, start: 5, at: 1 }, { id: 'bad', start: 0, at: 2 }, { id: ID, start: 9, at: 3 }, { id: vid(1), start: -4, at: 'x' }, null, 7, { id: vid(2), start: 1e12, at: 1 }, { id: vid(3), start: 0, at: 1, token: 'secret' }] });
    expect(d.map((r) => r.id)).toEqual([ID, vid(1), vid(2), vid(3)]);
    expect(d[1].start).toBe(0); expect(d[2].start).toBe(Y.MAX_START); expect(d[3]).toEqual({ id: vid(3), start: 0, at: 1 });
    expect(Y.decodeRecents('garbage')).toEqual([]); expect(Y.decodeRecents({ items: 'x' })).toEqual([]); expect(Y.decodeRecents(null)).toEqual([]);
  });
  test('a damaged file is an empty list, never a crash', async () => {
    files.set(S.RECENTS_FILE, new TextEncoder().encode('{not json'));
    const l = await S.youtubeRecents({ address: 'shows:', tab: 'youtube', tick: 0 }, storage);
    expect(l.rows).toEqual([]);
    await open(vid(1)); expect(stored().items.length).toBe(1);
  });
  test('the rows are not read off the YouTube tab or the Latest tab', async () => {
    await open(vid(1));
    for (const tab of ['podcasts', 'playlists', 'subscriptions']) expect((await S.youtubeRecents({ address: 'shows:', tab, tick: 0 }, storage)).rows, tab).toEqual([]);
    expect((await S.youtubeRecents({ address: 'shows:', tab: 'latest', tick: 0 }, storage)).rows.length).toBe(1);
    expect((await S.youtubeRecents({ address: 'radio:', tab: 'youtube', tick: 0 }, storage)).rows).toEqual([]);
  });
  test('a write that began before a sign-out is refused and leaves no file', async () => {
    let release!: () => void; slowWrite = new Promise<void>((r) => { release = r; });
    const pending = open(vid(1));
    await new Promise((r) => setTimeout(r, 5));
    nextGeneration(); release(); await pending; await new Promise((r) => setTimeout(r, 5));
    expect(files.has(S.RECENTS_FILE)).toBe(false);
    const l = await S.youtubeRecents({ address: 'shows:', tab: 'youtube', tick: 0 }, storage);
    expect(l.rows).toEqual([]);
  });
  test('sign-out removes the file and the memory; the wipe list names the path', async () => {
    await open(vid(1)); expect(files.has(S.RECENTS_FILE)).toBe(true);
    expect(WIPES.some((w) => w.name === 'shows-youtube')).toBe(true); expect(wipedPaths()).toContain(S.RECENTS_FILE);
    const failed = await wipeAll(storage, undefined, WIPES.filter((w) => w.name === 'shows-youtube'));
    expect(failed).toEqual([]); expect(files.has(S.RECENTS_FILE)).toBe(false);
    expect((await S.youtubeRecents({ address: 'shows:', tab: 'youtube', tick: 0 }, storage)).rows).toEqual([]);
  });
  test('the real wipes leave nothing of it either', async () => {
    await open(vid(1));
    const failed = await wipeAll(storage, undefined, WIPES);
    expect(failed).toEqual([]); expect([...files.keys()].filter((k) => k.includes('shows-youtube'))).toEqual([]);
  });
  test('the grants name the file (app.ts)', () => {
    const t = src('app.ts');
    expect(t).toContain('fs.read app:/data/shows-youtube-recents.json'); expect(t).toContain('fs.write app:/data/shows-youtube-recents.json');
  });
  test('the file and its code are shared: no native source names it', () => {
    const root = new URL('../', import.meta.url).pathname;
    const bad: string[] = [];
    for (const d of ['AutoradioKit/Sources', 'exact-package/apple']) {
      const walk = (p: string): void => { for (const e of readdirSync(p, { withFileTypes: true })) { const f = `${p}/${e.name}`; if (e.isDirectory()) walk(f); else if (/\.(swift|kt)$/.test(e.name) && /shows-youtube|youtube\.com|youtu\.be|YouTube/i.test(readFileSync(f, 'utf8'))) bad.push(f); } };
      try { walk(root + d); } catch { /* absent */ }
    }
    expect(bad).toEqual([]);
  });
});

describe('Y8 the video page and the paste field', () => {
  test('a good address answers the player facts and is recorded', async () => {
    const v = await open(ID, 90);
    expect(v.status).toBe('ready'); expect(v.videoId).toBe(ID); expect(v.startSec).toBe(90);
    expect(v.embedUrl).toBe(`https://www.youtube.com/embed/${ID}?playsinline=1&controls=1&enablejsapi=1&rel=0&start=90`);
    expect(v.watchUrl).toBe(`https://www.youtube.com/watch?v=${ID}&t=90s`); expect(v.message).toBe('');
    expect(stored().items[0]).toMatchObject({ id: ID, start: 90 });
  });
  test('a bad address, or another page, answers a sentence and records nothing', async () => {
    const v = await S.youtubeVideo({ address: 'youtube:video/nope', tick: 0 }, storage);
    expect(v.status).toBe('invalid'); expect(v.embedUrl).toBe(''); expect(v.watchUrl).toBe(''); expect(v.message).not.toBe('');
    expect((await S.youtubeVideo({ address: 'shows:', tick: 0 }, storage)).status).toBe('');
    expect((await S.youtubeVideo({ address: 'podcast:show/x', tick: 0 }, storage)).status).toBe('');
    expect(files.has(S.RECENTS_FILE)).toBe(false);
  });
  test('pasting a link answers the page to open, or a plain sentence', async () => {
    const a = await S.youtubeOpenLink(`https://youtu.be/${ID}?t=1m30s`);
    expect(a).toEqual({ status: 'ok', message: '', open: `youtube:video/${ID}@90`, openTitle: 'YouTube video' });
    for (const bad of ['', 'cats', 'https://example.com/watch?v=' + ID, `javascript:alert(1)`]) {
      const b = await S.youtubeOpenLink(bad);
      expect(b.status, bad).toBe('error'); expect(b.open, bad).toBe(''); expect(b.message, bad).not.toBe('');
    }
    expect((await S.youtubeOpenLink('')).message).toMatch(/paste/i);
  });
});

// ---- Y9 one audible source

const dk = { why: 'empty', item: '', base: 0, seq: 0 };
const calls: string[] = [];
const native = {
  available: true,
  later: async (r: { op: string; name?: string; args?: Record<string, unknown> }) => {
    calls.push(`${r.op}:${r.name ?? ''}:${String(r.args?.op ?? '')}`);
    if (r.op === 'radioFacts') return { foreground: true, at: 1_700_000_000_000, ready: true, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, inbox: [], sentences: [], sentenceIndex: 0, progress: 0 };
    if (r.op === 'deck') {
      const a = r.args ?? {};
      if (r.name === 'deckPlay') { dk.item = String(a.id); dk.why = 'playing'; dk.seq += 1; }
      if (r.name === 'deckAct') { if (a.op === 'pause') dk.why = 'paused_listener'; if (a.op === 'resume') dk.why = 'playing'; }
      return { why: dk.why, item: dk.item, block: 0, seconds: 1, duration: 240, held: [], seq: dk.seq, acked: 0, journal: [] };
    }
    return {};
  },
};
describe('Y9 one audible source', () => {
  beforeEach(async () => { forgetOnboarding(); await wipeRadio(undefined); adoptNative(native as never, 'test'); Object.assign(dk, { why: 'empty', item: '', base: 0, seq: 0 }); calls.length = 0; });
  test('pause pauses what plays, and a second pause does not resume it', async () => {
    await radioPlayAudio(undefined, native as never, 'play', 'ep1', 'https://x.test/ep1.mp3', 'Episode', 'Show', 0);
    expect(dk.why).toBe('playing');
    await queueAct(undefined, native as never, 'pause', ''); expect(dk.why).toBe('paused_listener');
    await queueAct(undefined, native as never, 'pause', ''); expect(dk.why).toBe('paused_listener');
  });
  test('with nothing playing, pause starts nothing', async () => {
    await queueAct(undefined, native as never, 'pause', '');
    expect(dk.why).toBe('empty'); expect(calls.some((c) => c.includes('deckPlay'))).toBe(false);
  });
  test('pause never delegates to toggle and never resumes or starts when deck state changes mid-await', async () => {
    await radioPlayAudio(undefined, native as never, 'play', 'ep1', 'https://x.test/ep1.mp3', 'Episode', 'Show', 0);
    expect(dk.why).toBe('playing');
    // First deckState reports 'playing'; if a second deckState were ever issued (as toggle() did), deck has transitioned to paused_listener.
    let stateReads = 0;
    const racingNative = {
      available: true,
      later: async (r: { op: string; name?: string; args?: Record<string, unknown> }) => {
        calls.push(`race:${r.op}:${r.name ?? ''}:${String(r.args?.op ?? '')}`);
        if (r.op === 'deck' && r.name === 'deckState') {
          stateReads += 1;
          const why = stateReads === 1 ? 'playing' : 'paused_listener';
          dk.why = why;
          return { why, item: dk.item, block: 0, seconds: 1, duration: 240, held: [], seq: dk.seq, acked: 0, journal: [] };
        }
        return native.later(r);
      },
    };
    adoptNative(racingNative as never, 'test');
    calls.length = 0;
    await queueAct(undefined, racingNative as never, 'pause', '');
    const pauseIdx = calls.findIndex((c) => c.endsWith(':pause'));
    expect(pauseIdx).toBeGreaterThanOrEqual(0);
    // pauseIfPlaying reads deckState once before acting; toggle() would have issued a second deckState read before acting and resumed.
    const readsBeforePause = calls.slice(0, pauseIdx).filter((c) => c.includes(':deckState:')).length;
    expect(readsBeforePause).toBe(1);
    expect(dk.why).toBe('paused_listener');
    expect(calls.some((c) => c.endsWith(':resume'))).toBe(false);
    expect(calls.some((c) => c.includes('deckPlay'))).toBe(false);
    // And verify pauseIfPlaying itself never calls this.toggle().
    const rt = src('radio-runtime.ts');
    const body = rt.slice(rt.indexOf('async pauseIfPlaying()'), rt.indexOf('async act('));
    expect(body).not.toContain('this.toggle(');
    expect(body).not.toContain('advanceIfIdle(');
    expect(body).not.toContain("'resume'");
  });
  test('the contract sends it once when a youtube page comes to the front, and re-guards inside the action', () => {
    const t = src('members-shows.contract');
    expect(t).toMatch(/task ytPauseRadio when pg\.top\.startsWith\("youtube:"\) and ytPaused != pg\.top key=pg\.top\n\s+after\(1, ytPauseRadioNow\)/);
    expect(t).toMatch(/action ytPauseRadioNow\n\s+if pg\.top\.startsWith\("youtube:"\)\n\s+ytPaused = pg\.top\n\s+queueDo\("pause", ""\)\n\s+radioPipStop\(\)/);
  });
});

// ---- Y10, Y11 the pages

const podcasts = src('podcasts.contract');
const sliceOf = (name: string): string => { const i = podcasts.indexOf(`component ${name}\n`); if (i < 0) throw new Error('no ' + name); const n = podcasts.indexOf('\ncomponent ', i + 1); return podcasts.slice(i, n < 0 ? undefined : n); };

describe('Y10 the YouTube page', () => {
  const page = sliceOf('YouTubeVideoPage');
  test('the official player: the iframe, its size and its permissions', () => {
    expect(page).toContain('iframe');
    expect(page).not.toMatch(/\ballow=/);                       // Exact 2's iframe has no `allow` (the compiler refuses it: lower-unknown-attr); picture in picture and full screen are the web view's own, see the contract's note
    expect(podcasts).toMatch(/no `allow` attribute/);
    expect(page).toMatch(/src=ytVideo\.embedUrl/);
    expect(page).toMatch(/width="100%"/);
    const h = [...page.matchAll(/iframe[^\n]*\bheight=(\d+)/g)].map((m) => Number(m[1]));
    expect(h.length).toBe(1); expect(h[0]).toBeGreaterThanOrEqual(220);
    expect(page).toContain('title="YouTube video player"'); expect(page).toContain('testId="youtube-player"');
  });
  test('mounted only while the page is in front, so leaving the page stops the video', () => {
    expect(page).toMatch(/if pg\.top == address\n\s+[\s\S]*iframe/);
    expect(page.indexOf('if pg.top == address')).toBeLessThan(page.indexOf('iframe'));
    expect(sliceOf('PodcastPage')).toContain('YouTubeVideoPage');
  });
  test('nothing is laid over the player, and nothing around it reaches into it', () => {
    const i = page.indexOf('iframe'); const line = page.slice(page.lastIndexOf('\n', i), page.indexOf('\n', i));
    expect(line).not.toMatch(/z-index|position="absolute"|opacity|pointer-events/);
    expect(page).not.toMatch(/z-index|position="absolute"|position="fixed"|-exact-exit-animation/);
    expect(page).not.toMatch(/sandbox/);
  });
  test('Open in YouTube (the timestamped link), Back to Shows, and a sentence when the player cannot show it', () => {
    expect(page).toContain('Open in YouTube'); expect(page).toContain('testId="youtube-open"'); expect(page).toContain('press=ytOpenOnYouTube'); expect(src('members-shows.contract')).toMatch(/action ytOpenOnYouTube\n\s+openURL\(ytVideo\.watchUrl\)/);
    expect(page).toContain('Back to Shows'); expect(page).toContain('testId="youtube-back"'); expect(page).toMatch(/openPage\("shows:", "Shows"\)/);
    expect(page).toMatch(/restricted|unavailable|does not allow/i);
  });
  test('no stream extraction, caption overlay, ad handling or YouTube media in the radio deck or the transcription path (App Store 5.2.3)', () => {
    const own = ['shows-youtube-model.ts', 'shows-youtube.ts', 'members-shows.contract', 'shows-types.contract'].map(src).join('\n') + page;
    expect(own).not.toMatch(/googlevideo|videoplayback|get_video_info|youtubei|ytInitialPlayerResponse|youtube-dl|yt-dlp|adblock|skipAd|hideAd|captionOverlay|transcri/i);
    expect(own).not.toMatch(/radioPlay|radioHandWords|queueAdd|audioEntry|deckPlay|enclosure/);
    const radio = ['radio-bridge.ts', 'runsheet-entries.ts', 'podcast.ts', 'podcast-feed.ts'].map(src).join('\n');
    expect(radio).not.toMatch(/youtube\.com|youtu\.be/i);
  });
  test('no native file was added for Shows', () => {
    const root = new URL('../', import.meta.url).pathname;
    const out: string[] = [];
    const walk = (p: string): void => { for (const e of readdirSync(p, { withFileTypes: true })) { const f = `${p}/${e.name}`; if (e.isDirectory()) walk(f); else if (/shows/i.test(e.name) && /\.(swift|kt)$/.test(e.name)) out.push(f); } };
    for (const d of ['AutoradioKit', 'exact-package/apple', 'AutoradioLab/modules']) { try { walk(root + d); } catch { /* absent */ } }
    expect(out).toEqual([]);
  });
});

describe('Y11 the five tabs', () => {
  const home = sliceOf('ShowsHome');
  const all = podcasts;
  test('the tabs, in order, as ChoiceWords in one scrolling row, 44 tall', () => {
    expect(Y.SHOWS_TABS.map((t) => t.label)).toEqual(['Latest', 'Podcasts', 'YouTube', 'Playlists', 'Subscriptions']);
    expect(Y.SHOWS_TABS.map((t) => t.key)).toEqual(['latest', 'podcasts', 'youtube', 'playlists', 'subscriptions']);
    for (const t of Y.SHOWS_TABS) expect(home, t.label).toContain(`ChoiceWord(label="${t.label}", selected=(showsTab == "${t.key}"))`);
    const labels = [...home.matchAll(/ChoiceWord\(label="([A-Za-z]+)"/g)].map((m) => m[1]);
    expect(labels).toEqual(['Latest', 'Podcasts', 'YouTube', 'Playlists', 'Subscriptions']);
    expect(home).toMatch(/scroll[^\n]*overflow-x="auto"|overflow-x="auto"/);
    expect(home).toContain('PageHeader(title="Shows"');
    for (const t of Y.SHOWS_TABS) expect(home).toContain(`testId="shows-tab-${t.key}"`);
    expect(home).toMatch(/aria-selected|aria-pressed|aria-current/);
  });
  test('each tab keeps its own scroll', () => { expect(home).toMatch(/PageScroll\(id=`shows-\$\{showsTab\}`\)/); });
  test('Latest: continue listening, recent podcast episodes, and recent YouTube videos, as three shelves, never blended', () => {
    const t = sliceOf('ShowsLatestTab');
    expect(t).toContain('Continue listening'); expect(t).toContain('Recent episodes'); expect(t).toContain('Recently opened on YouTube');
    expect(t.indexOf('Continue listening')).toBeLessThan(t.indexOf('Recent episodes')); expect(t.indexOf('Recent episodes')).toBeLessThan(t.indexOf('Recently opened on YouTube'));
    expect(t).not.toMatch(/\.concat\(|\.\.\./);
  });
  test('YouTube: a paste field, Open, the recent links, and the plain note about connecting later', () => {
    const t = sliceOf('ShowsYouTubeTab');
    expect(t).toContain('testId="youtube-link"'); expect(t).toContain('testId="youtube-link-open"'); expect(t).toContain('testId="youtube-recents"');
    expect(t).toMatch(/subscriptions and playlists/i); expect(t).toMatch(/Google/); expect(t).toMatch(/pasted? (a )?(YouTube )?link|any YouTube link/i);
  });
  test('Playlists and Subscriptions: the disconnected state, the follows with Manage, YouTube read-only', () => {
    const p = sliceOf('ShowsPlaylistsTab'), s = sliceOf('ShowsSubscriptionsTab');
    expect(p).toMatch(/playlists/i); expect(p).toMatch(/Watch Later/); expect(p).toContain('testId="shows-playlists-disconnected"');
    expect(s).toContain('Podcasts you follow'); expect(s).toContain('YouTube channels'); expect(s).toContain('Manage'); expect(s).toContain('testId="shows-subscriptions-youtube"');
    expect(s).toMatch(/without (a )?Google|work without/i); expect(s).toMatch(/read.only/i);
  });
  test('Podcasts: the whole existing home is kept on its tab (search, shows, suggestions, sync note)', () => {
    const t = sliceOf('ShowsPodcastsTab');
    for (const id of ['podcasts-search', 'podcasts-results', 'podcasts-shows', 'podcasts-suggestions', 'podcasts-empty', 'podcasts-sync', 'podcasts-skeleton']) expect(t, id).toContain(`"${id}"`);
    expect(t).toContain('Search podcasts');
  });
  test('the podcast pages are still there, with every test id', () => {
    for (const id of ['podcast-subscribe', 'podcast-unsubscribe', 'podcast-episode-', 'podcast-play-', 'podcast-resume', 'podcast-play', 'podcast-queue', 'podcast-keep', 'podcast-playing-from', 'podcast-retry', 'podcast-notes', 'podcast-clips'])
      expect(all, id).toContain(id);
    expect(sliceOf('PodcastPage')).toMatch(/address == "shows:" or address == "podcasts:"/);
    expect(sliceOf('PodcastPage')).toContain('address.startsWith("podcast:show/")'); expect(sliceOf('PodcastPage')).toContain('address.startsWith("podcast:episode/")');
  });
  test('design: no line, no border, no pill, no 1px, only the theme\'s paper and accent', () => {
    const mine = ['ShowsHome', 'ShowsLatestTab', 'ShowsPodcastsTab', 'ShowsYouTubeTab', 'ShowsPlaylistsTab', 'ShowsSubscriptionsTab', 'YouTubeVideoPage', 'ShowsNote'].map(sliceOf).join('\n');
    expect(mine).not.toMatch(/1px|border-width=[1-9]|border-style|border-color|border=|outline|th\.radiusPill|border-radius=(1[3-9]|[2-9]\d|\d{3})|box-shadow|border-top|border-bottom|th\.rule/);
    expect(mine).not.toMatch(/#[0-9a-fA-F]{3,8}\b|rgb\(|rgba\(/);
    expect(mine).toMatch(/th\.paper2/); expect(mine).toMatch(/th\.muted/); expect(mine).toMatch(/PodAction|th\.accent/);   // the accent comes through PodAction (th.accent text, no capsule)
    expect(mine).toMatch(/PageScroll/); expect(mine).toMatch(/PageHeader/); expect(mine).toMatch(/SectionHeader/); expect(mine).toMatch(/PlainList/); expect(mine).toMatch(/EmptyState/);
    expect(mine).not.toMatch(/\bCard\(/); expect(mine).not.toMatch(/primary=true/);
  });
  test('the page host, the types and the members file are wired', () => {
    expect(src('app.contract')).toContain('members "./members-shows.contract"');
    expect(src('ui.contract')).toContain('a.startsWith("youtube:")'); expect(src('ui.contract')).toContain('a.startsWith("shows:")');
    expect(src('members-shows.contract')).toContain('resource ytVideo = youtubeVideo(pg.top, ytTick)');
    expect(src('members-podcasts.contract')).toContain('podcastHome(podQ, pg.top, podTick, showsTab)');
  });
});

// ---- Y12 the podcast home on both addresses

describe('Y12 the podcast home', () => {
  const FEED_URL = 'https://feeds.example.com/show.xml';
  beforeEach(() => {
    P.forget(); P.search.pause = 0;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const u = new URL(String(input));
      calls.push('fetch ' + u.host + u.pathname);
      if (u.host === 'feeds.example.com') return new Response('<rss version="2.0"><channel><title>Synthetic</title></channel></rss>', { status: 200 });
      return new Response('', { status: 404 });
    }) as typeof fetch;
    calls.length = 0;
  });
  test('shows: and podcasts: both answer the home; another page answers idle', async () => {
    const a = await P.podcastHome({ q: '', address: 'shows:', tick: 0 }, storage), b = await P.podcastHome({ q: '', address: 'podcasts:', tick: 0 }, storage);
    expect(a.status).not.toBe('idle'); expect(b.status).not.toBe('idle');
    expect((await P.podcastHome({ q: '', address: 'radio:', tick: 0 }, storage)).status).toBe('idle');
    expect((await P.podcastHome({ q: '', address: `youtube:video/${ID}`, tick: 0 }, storage)).status).toBe('idle');
  });
  test('the popular list is asked only on the Podcasts tab; the other tabs read the library', async () => {
    await P.podcastHome({ q: '', address: 'shows:', tick: 0, suggest: false }, storage);
    expect(calls.filter((c) => c.includes('podcast-popular') || c.includes('marketingtools'))).toEqual([]);
    P.forget();
    await P.podcastHome({ q: '', address: 'shows:', tick: 0 }, storage);
    expect(calls.some((c) => c.includes('podcast-popular') || c.includes('marketingtools'))).toBe(true);
    expect(src('app.ts')).toMatch(/podcastHome: \(\[q, address, tick, tab\]/);
  });
  test('podcastLatest: nothing for another page; for the home, a continue shelf and a recent shelf, as two lists', async () => {
    const l = await P.podcastLatest({ address: 'radio:', tick: 0, tab: 'latest', rev: 0 }, storage);
    expect(l.status).toBe('idle'); expect(l.continuing).toEqual([]); expect(l.recent).toEqual([]);
    const h = await P.podcastLatest({ address: 'shows:', tick: 0, tab: 'latest', rev: 0 }, storage);
    expect(h.status).toBe('empty'); expect(Array.isArray(h.continuing)).toBe(true); expect(Array.isArray(h.recent)).toBe(true);
    const other = await P.podcastLatest({ address: 'shows:', tick: 0, tab: 'youtube', rev: 0 }, storage);
    expect(other.status).toBe('idle');
    expect(FEED_URL).toContain('example.com');
  });
});
