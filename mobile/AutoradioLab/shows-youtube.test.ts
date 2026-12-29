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
//      "Open in Safari / YouTube" link and "Back to Shows" are there; no stream, caption or ad code anywhere in the shared source.
//  Y11 five tabs, in order (Latest, Podcasts, YouTube, Playlists, Subscriptions), each a ChoiceWord with the page header "Shows"; no 1px, no border, no pill; Color Field tokens only; the podcast pages stay.
//  Y12 the podcast home answers on `shows:` and on `podcasts:`; suggestions only on the Podcasts tab.
// Slice 2 (flat Shows), failure list written before the code:
//  F1 `youtube:list/<id>` is a page of its own (strict id, same alphabet as a playlist id); `youtube:video/` keeps working; the default title is "YouTube list"; no nested accordion remains.
//  F2 the latest and search answers are read strictly: a stranger is dropped, a thumbnail is https or nothing, a bad video id is no row, the next page token is kept, `published` is the server's own time.
//  F3 Latest (GET latest) is asked only while connected and only for the tabs/pages that read it, once per tick, with `refresh=1` only on an explicit refresh; a refusal is a sentence; the answer is the account's.
//  F4 Search (GET search?q=) is asked only for a SUBMITTED, non-empty query (never while typing), only while connected, pages by the server's token; the smart bar sends a YouTube link to its page and anything else to search.
//  F5 the playlists list shows "Liked videos" first as the server sends it; a playlist or channel drills into `youtube:list/<id>`; the list page reads its videos from its own address, on any tab.
//  F6 the subscriptions filter is local: typing asks nothing of YouTube; the filtered rows are a subset in order.
//  F7 recommendations are pure ranking over the latest rows by the queue's topics and recency: no call, stable, bounded, never a row twice.
//  F8 the connected strip is one line (Connected: <channel> · Refresh · Disconnect); every other state keeps its full prompt.
//  F9 a video row plays in Autoradio on a tap and queues from its own + button (aria-label "Queue <title>"); Queue all queues up to 15 playable videos; the video page offers Play in Autoradio and Queue and keeps its one official iframe.
//  F10 sign-out and a new account empty every new cache and state (latest, search, filter, list page).
import { afterAll, beforeAll, beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync, readdirSync } from 'node:fs';
import * as Y from './shows-youtube-model.ts';
import * as S from './shows-youtube.ts';
import * as P from './podcast.ts';
import * as M from './podcast-model.ts';
import * as Pg from './pages.ts';
import * as C from './cards.ts';
import { WIPES, wipeAll, wipedPaths } from './account.ts';
import { adoptNative, bindNative, nextGeneration, rejectedDigest, resetSeam, resetSession } from './api.ts';
import { forgetOnboarding } from './onboarding.ts';
import { queueAct, radioPlayAudio, setRadioTimeoutsForTest, wipeRadio } from './radio-bridge.ts';

beforeAll(() => { setRadioTimeoutsForTest({ settlePendingMs: 0 }); });
afterAll(async () => { await wipeRadio(undefined); setRadioTimeoutsForTest(undefined); });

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
    expect(p.embedUrl).toBe(`https://www.youtube.com/embed/${ID}?playsinline=1&controls=1&enablejsapi=1&rel=0&fs=1&autoplay=1&start=90`);
    expect(p.watchUrl).toBe(`https://www.youtube.com/watch?v=${ID}&t=90s`);
  });
  test('a start of zero: start=0 in the embed, no t= in the watch link', () => {
    const p = Y.parseYouTubeUrl(`https://www.youtube.com/shorts/${ID}`)!;
    expect(p.embedUrl).toBe(`https://www.youtube.com/embed/${ID}?playsinline=1&controls=1&enablejsapi=1&rel=0&fs=1&autoplay=1&start=0`);
    expect(p.watchUrl).toBe(`https://www.youtube.com/watch?v=${ID}`);
  });
  test('the page has no other way to build a player address', () => {
    expect(Y.embedUrl('x')).toBeNull(); expect(Y.watchUrl('x', 5)).toBeNull();
    expect(Y.embedUrl(ID, 3.9)).toBe(`https://www.youtube.com/embed/${ID}?playsinline=1&controls=1&enablejsapi=1&rel=0&fs=1&autoplay=1&start=3`);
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
    expect(p).toMatch(/shows-\[a-z-\]\+/); expect(p).toContain('place podcasts 900; step "tap shows-axis-item-podcasts"');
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
    expect(v.embedUrl).toBe(`https://www.youtube.com/embed/${ID}?playsinline=1&controls=1&enablejsapi=1&rel=0&fs=1&autoplay=1&start=90`);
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
    expect(t).toMatch(/task ytPauseRadio when pg\.top\.startsWith\("youtube:video\/"\) and ytPaused != pg\.top key=pg\.top\n\s+after\(1, ytPauseRadioNow\)/);
    expect(t).toMatch(/action ytPauseRadioNow\n\s+if pg\.top\.startsWith\("youtube:video\/"\)\n\s+ytPaused = pg\.top\n\s+queueDo\("pause", ""\)\n\s+radioPipStop\(\)/);
    expect(t).toMatch(/task ytPauseReset when pg\.top\.startsWith\("youtube:video\/"\) == false and ytPaused != ""/);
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
  test('Open in Safari / YouTube (the timestamped link), Back to Shows, and a sentence when the player cannot show it', () => {
    expect(page).toContain('Open in Safari / YouTube'); expect(page).toContain('testId="youtube-open"'); expect(page).toContain('press=ytOpenOnYouTube'); expect(src('members-shows.contract')).toMatch(/action ytOpenOnYouTube\n\s+openURL\(ytVideo\.watchUrl\)/);
    expect(page).toContain('Back to Shows'); expect(page).toContain('testId="youtube-back"'); expect(page).toMatch(/openPage\("shows:", "Shows"\)/);
    expect(page).toMatch(/restricted|unavailable|does not allow/i);
  });
  test('no stream extraction, caption overlay, ad handling or YouTube media in the radio deck or the transcription path (App Store 5.2.3)', () => {
    const own = ['shows-youtube-model.ts', 'shows-youtube.ts', 'members-shows.contract', 'shows-types.contract'].map(src).join('\n') + page;
    expect(own).not.toMatch(/googlevideo|videoplayback|get_video_info|youtubei|ytInitialPlayerResponse|youtube-dl|yt-dlp|adblock|skipAd|hideAd|captionOverlay|transcri/i);
    expect(own).not.toMatch(/radioPlayAudio|radioHandWords|queueAdd|audioEntry|deckPlay|enclosure/);        // a video is a run sheet video entry (radioPlayVideo: the official embed on the radio stage); never audio or media of YouTube's
    const radio = ['radio-bridge.ts', 'runsheet-entries.ts', 'podcast.ts', 'podcast-feed.ts', 'shows-normalize.ts'].map(src).join('\n');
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
  test('five panes in order under one horizontal section strip showing every section, no tab roles', () => {
    expect(Y.SHOWS_TABS.map((t) => t.label)).toEqual(['Latest', 'Podcasts', 'YouTube', 'Playlists', 'Subscriptions']);
    expect(Y.SHOWS_TABS.map((t) => t.key)).toEqual(['latest', 'podcasts', 'youtube', 'playlists', 'subscriptions']);
    expect(home).toContain('derive viewLabels = ["Latest", "Podcasts", "YouTube", "Playlists", "Subscriptions"]');
    expect(home).not.toContain('GzhelAxis');
    expect(home).toContain('scroll testId="shows-axis" overflow-x="auto" overflow-y="hidden"');
    expect(home).toContain('for v, vi in viewIds key=v');
    expect(home).toContain('press=showsAxisJump(vi) testId=`shows-axis-item-${v}`');
    expect(home).toContain('AxisView(testId="shows-axis-view"');
    expect(home).toContain('PageHeader(title="Shows"');
    for (const t of Y.SHOWS_TABS) expect(home).toContain(`testId="shows-pane-${t.key}"`);
    expect(home).not.toContain('shows-tabs'); expect(home).not.toContain('shows-tab-');
    expect(home).not.toContain('role="tab"');
  });
  test('each pane keeps its own scroll id', () => { for (const t of Y.SHOWS_TABS) expect(home).toContain(`scroll id="shows-${t.key}" overflow-x="hidden"`); });
  test('Latest: filter words, continue listening, the YouTube subscriptions stream, recent episodes and recently opened: separate, labeled shelves', () => {
    const t = sliceOf('ShowsLatestTab');
    for (const w of ['Continue listening', 'Latest from Subscriptions', 'Recent episodes', 'Recently opened on YouTube']) expect(t, w).toContain(w);
    const at = (w: string): number => t.indexOf(w);
    expect(at('Continue listening')).toBeLessThan(at('Latest from Subscriptions')); expect(at('Latest from Subscriptions')).toBeLessThan(at('Recent episodes')); expect(at('Recent episodes')).toBeLessThan(at('Recently opened on YouTube'));
    expect(t).not.toMatch(/\.concat\(|\.\.\./);
    for (const f of ['all', 'podcasts', 'youtube']) expect(t, f).toContain(`showsLatestFilterTo("${f}")`);
    expect([...t.matchAll(/ChoiceWord\(label="([A-Za-z]+)"/g)].map((m) => m[1])).toEqual(['All', 'Podcasts', 'YouTube']);
    expect(t).toMatch(/showsLatestFilter == "all" or showsLatestFilter == "podcasts"[\s\S]*Continue listening/);
    expect(t).toMatch(/showsLatestFilter == "all" or showsLatestFilter == "youtube"[\s\S]*Latest from Subscriptions/);
    expect(t).toContain('ytLatest.rows');
  });
  test('YouTube: one smart bar (a link or a search), explicit submit, results, Liked videos, recommendations and recent links', () => {
    const t = sliceOf('ShowsYouTubeTab');
    expect(t).toContain('testId="youtube-link"'); expect(t).toContain('testId="youtube-link-open"'); expect(t).toContain('testId="youtube-recents"');
    expect(t).toMatch(/placeholder="Paste a YouTube link or search"/); expect(t).toMatch(/submit=ytSubmit/);
    expect(t).toContain('testId="youtube-search-results"'); expect(t).toContain('testId="shows-yt-more-search"'); expect(t).toContain('testId="youtube-liked"'); expect(t).toContain('testId="youtube-recommended"');
    expect(t).toContain('Recommended from your subscriptions'); expect(t).toContain('Liked videos');
    expect(t).toMatch(/Google/); expect(t).toMatch(/ShowsYouTubeAccount\(\)/);
  });
  test('Playlists and Subscriptions: the disconnected state, the follows with Manage, YouTube read-only', () => {
    const p = sliceOf('ShowsPlaylistsTab'), s = sliceOf('ShowsSubscriptionsTab');
    expect(p).toMatch(/playlists/i); expect(p).toMatch(/Watch Later/); expect(p).toContain('testId="shows-playlists-disconnected"');
    expect(s).toContain('Podcasts you follow'); expect(s).toContain('YouTube channels'); expect(s).toContain('Manage'); expect(s).toContain('testId="shows-subscriptions-youtube"');
    expect(s).toMatch(/without (a )?Google|work without/i); expect(s).toMatch(/read.only/i);
    expect(p).toContain('ShowsYouTubeAccount()'); expect(s).toContain('ShowsYouTubeAccount()');
    expect(s).toContain('placeholder="Filter channels"'); expect(s).toContain('testId="shows-subscriptions-filter"');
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
    const mine = ['ShowsHome', 'ShowsLatestTab', 'ShowsPodcastsTab', 'ShowsYouTubeTab', 'ShowsPlaylistsTab', 'ShowsSubscriptionsTab', 'YouTubeVideoPage', 'ShowsNote', 'ShowsYouTubeAccount', 'ShowsYtListState', 'YtVideoRow', 'YtThumb', 'YtListEntry', 'YouTubeListPage'].map(sliceOf).join('\n');
    expect(mine).not.toMatch(/1px|border-width=[1-9]|border-style|border-color|border=|outline|th\.radiusPill|border-radius=(1[3-9]|[2-9]\d|\d{3})|box-shadow|border-top|border-bottom|th\.rule/);
    expect(mine).not.toMatch(/#[0-9a-fA-F]{3,8}\b|rgb\(|rgba\(/);
    expect(mine).toMatch(/Ground\(seed=/); expect(mine).toMatch(/th\.muted/); expect(mine).toMatch(/PodAction|th\.accent/);   // the accent comes through PodAction (th.accent text, no capsule)
    expect(mine).toMatch(/PageScroll/); expect(mine).toMatch(/PageHeader/); expect(mine).toMatch(/SectionHeader/); expect(mine).toMatch(/PlainList/); expect(mine).toMatch(/EmptyState/);
    expect(mine).not.toMatch(/\bCard\(/); expect(mine).not.toMatch(/primary=true/);
  });
  test('the five-view axis state and jump live in members-shows with showsTab derived from showsAxis', () => {
    const m = src('members-shows.contract');
    expect(m).toContain('state showsAxis = 0');
    expect(m).toContain('derive showsViewIds = ["latest", "podcasts", "youtube", "playlists", "subscriptions"]');
    expect(m).toContain('derive showsTab = showsViewIds.slice(showsAxis, showsAxis + 1).join("")');
    expect(m).toContain('action showsAxisJump(index: number)');
    expect(m).toContain('action showsAxisPan(dx: number, dy: number)');
    expect(m).toContain('action showsAxisRelease(vx: number, vy: number)');
    expect(m).not.toContain('state showsTab');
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


// ---- Slice 1c: the live YouTube account.
// Failure list, written before the code:
//  L1 status: not_configured (200 configured:false, no login faked), disconnected, connected (channel, dates), revoked and expired (read from a list's 401, then status), a sign-in that cannot hold the grant
//     (403 "a signed-in session is required"), signed out, unavailable (502); a list's quota (429) is a sentence, not a status.
//  L2 a 401 with a `youtube_*` code is the Google grant's answer: it never marks the Choir key refused; a plain 401 still does.
//  L3 subscriptions, playlists and a playlist's videos: asked only on their own tab and only while connected; pages chain by next_page_token; a duplicate video stays (keyed by the playlist item);
//     an unavailable entry is a row that opens nothing; a video opens `youtube:video/<id>`; a stale answer says so.
//  L4 connect: start (app, then web when the server has no verified app link), only Google's own address is opened, the binding goes back with the handle, the channel is shown before it is attached, the
//     handle is read from a return address, an error code is a sentence, a handle with no start is refused, Not this one drops it.
//  L5 disconnect empties the memory first, posts `{}`, and a failure is told plainly.
//  L6 sign-out and an account change empty every bit of it, and an answer in flight is dropped; nothing of Google is written to a file or kept by the phone.
//  L7 the pages: no line or border, the iframe is hatched `youtube`, the native hook is eight lines, platform-only, and sets exactly the three flags.
type Hit = { method: string; path: string; query: Record<string, string>; body: unknown; auth: string };
const hits: Hit[] = [];
type Answer = { status: number; body?: unknown };
let answer: (h: Hit) => Answer | Promise<Answer> = () => ({ status: 404, body: { error: 'not found' } });
const signedIn = (on = true): void => {
  bindNative(on ? { later: async ({ op }: { op?: string }) => (op === 'session' ? { found: true, value: 'test-key', computerId: 'computer-1' } : { found: false }) } as never : null);
};
const live = (): void => {
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    const u = new URL(String(input));
    const raw = typeof init?.body === 'string' ? init.body : '';
    const h: Hit = { method: init?.method ?? 'GET', path: u.pathname, query: Object.fromEntries(u.searchParams), body: raw === '' ? null : JSON.parse(raw), auth: String((init?.headers as Record<string, string> | undefined)?.Authorization ?? '') };
    hits.push(h);
    const a = await answer(h);
    return new Response(a.body === undefined ? '' : JSON.stringify(a.body), { status: a.status, headers: { 'content-type': 'application/json' } });
  }) as typeof fetch;
};
const BASE = '/api/platform/youtube/';
const tabArgs = (tab: string, tick = 0) => ({ address: 'shows:', tab, tick });
const listArgs = (tab: string, over: Partial<{ connected: boolean; tick: number; pages: number }> = {}) => ({ address: 'shows:', tab, connected: true, tick: 0, pages: 1, ...over });
const reset = (): void => { S.forget(); files.clear(); resetSeam(); signedIn(); hits.length = 0; answer = () => ({ status: 404, body: { error: 'not found' } }); live(); };
const connectedStatus = { configured: true, connected: true, grant_epoch: 2, channel_title: 'Synthetic Channel', channel_id: 'UC123', connected_at: '2026-12-19T10:00:00Z', expires_at: '2027-01-18T10:00:00Z' };
const sub = (n: number) => ({ subscription_id: `s${n}`, channel_id: `UCx${n}`, title: `Channel ${n}`, uploads_playlist_id: `UUx${n}`, subscriber_count: 1500 * n, video_count: 12 });
const pl = (n: number) => ({ playlist_id: `PLx${n}`, title: `List ${n}`, item_count: n, privacy_status: 'private' });
const item = (n: number, over: Record<string, unknown> = {}) => ({ playlist_item_id: `pi${n}`, video_id: vid(n), title: `Video ${n}`, channel_title: 'Some Channel', position: n, available: true, ...over });

describe('L1 the connection, in every state', () => {
  beforeEach(reset);
  test('not configured: said plainly, nothing faked, and the lists are not asked', async () => {
    answer = () => ({ status: 200, body: { configured: false, connected: false, grant_epoch: 0 } });
    const v = await S.youtubeStatus(tabArgs('playlists'));
    expect(v.state).toBe('not_configured'); expect(v.message).toMatch(/not set up/i); expect(v.channelTitle).toBe('');
    expect(hits.map((h) => `${h.method} ${h.path}`)).toEqual([`GET ${BASE}status`]);
    expect((await S.youtubePlaylists(listArgs('playlists', { connected: v.state === 'connected' }))).status).toBe('idle');
    expect(hits.length).toBe(1);
  });
  test('a server that answers 503 not_configured to a write says the same', async () => {
    answer = () => ({ status: 503, body: { error: 'not_configured', configured: false } });
    const a = await S.youtubeConnect();
    expect(a.status).toBe('error'); expect(a.message).toMatch(/not set up/i); expect(a.openUrl).toBe('');
  });
  test('disconnected, with the read-only promise', async () => {
    answer = () => ({ status: 200, body: { configured: true, connected: false, grant_epoch: 0 } });
    const v = await S.youtubeStatus(tabArgs('subscriptions'));
    expect(v.state).toBe('disconnected'); expect(v.message).toMatch(/never changes anything on YouTube/);
  });
  test('connected: the channel and the two dates, no id and no token', async () => {
    answer = () => ({ status: 200, body: connectedStatus });
    const v = await S.youtubeStatus(tabArgs('playlists'));
    expect(v).toEqual({ owner: '', state: 'connected', message: '', channelTitle: 'Synthetic Channel', connectedAt: '2026-12-19', expiresAt: '2027-01-18', pendingTitle: '' });
    expect(JSON.stringify(v)).not.toMatch(/UC123/);
  });
  test('not asked off the tabs that read it (Latest, YouTube, Playlists, Subscriptions) and the list page, or off the Shows home', async () => {
    for (const a of [tabArgs('podcasts'), { address: 'radio:', tab: 'playlists', tick: 0 }, { address: 'radio:', tab: 'latest', tick: 0 }, { address: 'podcast:show/x', tab: 'youtube', tick: 0 }]) expect((await S.youtubeStatus(a)).state, a.tab).toBe('idle');
    expect(hits).toEqual([]);
    answer = () => ({ status: 200, body: connectedStatus });
    for (const a of [tabArgs('latest'), tabArgs('youtube'), { address: 'youtube:list/LL', tab: 'latest', tick: 0 }]) expect((await S.youtubeStatus(a)).state, a.address + a.tab).toBe('connected');
    expect(hits.length).toBe(3);
  });
  test('revoked by Google: a list says so, then the status (which only knows "not connected") names it, until the next connect', async () => {
    answer = (h) => (h.path.endsWith('/playlists') ? { status: 401, body: { error: 'youtube_revoked' } } : { status: 200, body: { configured: true, connected: false, grant_epoch: 3 } });
    const l = await S.youtubePlaylists(listArgs('playlists'));
    expect(l.status).toBe('revoked'); expect(l.message).toMatch(/Connect YouTube again/);
    const v = await S.youtubeStatus(tabArgs('playlists', 1));
    expect(v.state).toBe('revoked'); expect(v.message).toMatch(/deleted/);
  });
  test('expired after 30 days', async () => {
    answer = (h) => (h.path.endsWith('/subscriptions') ? { status: 401, body: { error: 'youtube_expired' } } : { status: 200, body: { configured: true, connected: false, grant_epoch: 3 } });
    expect((await S.youtubeSubscriptions(listArgs('subscriptions'))).status).toBe('expired');
    const v = await S.youtubeStatus(tabArgs('subscriptions', 1));
    expect(v.state).toBe('expired'); expect(v.message).toMatch(/30 days/);
  });
  test('a sign-in that cannot hold a Google grant (the proxy answers 403 to a key)', async () => {
    answer = () => ({ status: 403, body: { error: 'a signed-in session is required' } });
    const v = await S.youtubeStatus(tabArgs('playlists'));
    expect(v.state).toBe('session_required'); expect(v.message).toMatch(/Sign out and sign back in with your passkey/);
    const a = await S.youtubeConnect();
    expect(a.status).toBe('error'); expect(a.message).toMatch(/Sign out and sign back in with your passkey/); expect(a.openUrl).toBe('');
  });
  test('signed out, unreachable, and a sentence for a body that is not a status', async () => {
    signedIn(false);
    expect((await S.youtubeStatus(tabArgs('playlists'))).state).toBe('signed_out');
    signedIn();
    answer = () => ({ status: 502, body: { error: 'youtube service unavailable' } });
    expect((await S.youtubeStatus(tabArgs('playlists'))).state).toBe('unavailable');
    answer = () => ({ status: 200, body: { nope: true } });
    expect((await S.youtubeStatus(tabArgs('playlists'))).state).toBe('error');
    answer = () => ({ status: 500, body: { error: 'youtube_failed' } });
    expect((await S.youtubeStatus(tabArgs('playlists'))).state).toBe('error');
  });
  test('quota is a list sentence, never a status', async () => {
    answer = () => ({ status: 429, body: { error: 'youtube_quota' } });
    const l = await S.youtubePlaylists(listArgs('playlists'));
    expect(l.status).toBe('quota'); expect(l.message).toMatch(/daily limit/); expect(l.rows).toEqual([]);
    expect((await S.youtubeStatus(tabArgs('playlists'))).state).toBe('error');
  });
  test('the call carries the listener\'s own key and nothing of Google, on the one prefix', async () => {
    answer = () => ({ status: 200, body: connectedStatus });
    await S.youtubeStatus(tabArgs('playlists'));
    expect(hits[0].auth).toBe('Bearer test-key'); expect(hits[0].path.startsWith(BASE)).toBe(true);
  });
});

describe('L2 a Google answer is not a refusal of the Choir key', () => {
  beforeEach(reset);
  test('401 youtube_revoked leaves the key accepted; a plain 401 marks it refused', async () => {
    answer = () => ({ status: 401, body: { error: 'youtube_revoked' } });
    await S.youtubePlaylists(listArgs('playlists'));
    expect(rejectedDigest()).toBe('');
    answer = () => ({ status: 401, body: { error: 'sign_in_required' } });
    expect((await S.youtubeStatus(tabArgs('playlists'))).state).toBe('signed_out');
    expect(rejectedDigest()).not.toBe('');
  });
  test('youtube_not_connected is "not connected", not a sign-out', async () => {
    answer = () => ({ status: 401, body: { error: 'youtube_not_connected' } });
    expect((await S.youtubePlaylists(listArgs('playlists'))).status).toBe('disconnected');
    expect(rejectedDigest()).toBe('');
  });
});

describe('L3 subscriptions, playlists and their videos', () => {
  beforeEach(reset);
  test('subscriptions: channel lines with counts, uploads list for a tap, read-only, one page', async () => {
    answer = () => ({ status: 200, body: { items: [sub(1), sub(2)], next_page_token: 'CAUQAA', fetched_at: '2026-12-19T10:00:00Z', stale: false } });
    const l = await S.youtubeSubscriptions(listArgs('subscriptions'));
    expect(l.status).toBe('ready'); expect(l.more).toBe(true); expect(l.stale).toBe(false);
    expect(l.rows[0]).toEqual({ key: 's1', id: 'UUx1', title: 'Channel 1', detail: '1.5K subscribers · 12 videos', address: '', playable: false, videoId: '', channel: '', published: '', thumb: '' });
    expect(hits.map((h) => `${h.method} ${h.path}`)).toEqual([`GET ${BASE}subscriptions`]);
    expect(hits[0].query).toEqual({});
  });
  test('only on its own tab and only while connected: nothing is asked otherwise', async () => {
    answer = () => ({ status: 200, body: { items: [sub(1)] } });
    for (const a of [listArgs('latest'), listArgs('playlists'), listArgs('youtube'), listArgs('subscriptions', { connected: false }), { ...listArgs('subscriptions'), address: 'radio:' }]) expect((await S.youtubeSubscriptions(a)).status).toBe('idle');
    expect(await S.youtubePlaylists(listArgs('subscriptions'))).toMatchObject({ status: 'idle', rows: [] });
    expect((await S.youtubePlaylistItems({ ...listArgs('playlists'), playlist: '../x' })).status).toBe('idle');
    expect((await S.youtubePlaylistItems({ ...listArgs('latest'), playlist: 'PLx1' })).status).toBe('idle');
    expect((await S.youtubePlaylistItems({ ...listArgs('latest'), address: 'radio:', playlist: 'PLx1' })).status).toBe('idle');
    expect(hits).toEqual([]);
  });
  test('pages chain by the server\'s own token; a later page is asked only when wanted; a repeat row is one', async () => {
    answer = (h) => (h.query.page_token === 'T2' ? { status: 200, body: { items: [pl(3), pl(2)] } } : { status: 200, body: { items: [pl(1), pl(2)], next_page_token: 'T2' } });
    const one = await S.youtubePlaylists(listArgs('playlists'));
    expect(one.rows.map((r) => r.id)).toEqual(['PLx1', 'PLx2']); expect(one.more).toBe(true); expect(hits.length).toBe(1);
    const two = await S.youtubePlaylists(listArgs('playlists', { pages: 2 }));
    expect(two.rows.map((r) => r.id)).toEqual(['PLx1', 'PLx2', 'PLx3']); expect(two.more).toBe(false);
    expect(hits.length).toBe(2); expect(hits[1].query).toEqual({ page_token: 'T2' });
    expect(two.rows[0].detail).toBe('1 video · Private');
  });
  test('a refresh (the tick) asks again; the same tick does not', async () => {
    answer = () => ({ status: 200, body: { items: [pl(1)] } });
    await S.youtubePlaylists(listArgs('playlists')); await S.youtubePlaylists(listArgs('playlists')); expect(hits.length).toBe(1);
    await S.youtubePlaylists(listArgs('playlists', { tick: 1 })); expect(hits.length).toBe(2);
  });
  test('a playlist\'s videos open `youtube:video/<id>`; a duplicate stays; an unavailable one opens nothing', async () => {
    answer = () => ({ status: 200, body: { playlist_id: 'PLx1', items: [item(1), item(2), item(1, { playlist_item_id: 'pi9', position: 9 }), item(3, { available: false, video_id: '', title: 'Deleted video' }), item(4, { video_id: 'bad id' })] } });
    const l = await S.youtubePlaylistItems({ ...listArgs('playlists'), playlist: 'PLx1' });
    expect(hits[0].path).toBe(`${BASE}playlist-items`); expect(hits[0].query).toEqual({ playlist_id: 'PLx1' });
    expect(l.rows.map((r) => r.key)).toEqual(['pi1', 'pi2', 'pi9', 'pi3', 'pi4']);
    expect(l.rows[0]).toMatchObject({ address: `youtube:video/${vid(1)}`, playable: true, title: 'Video 1', detail: 'Some Channel' });
    expect(l.rows[2].address).toBe(`youtube:video/${vid(1)}`);
    expect(l.rows[3]).toMatchObject({ playable: false, address: '', title: 'Unavailable video' });
    expect(l.rows[4]).toMatchObject({ playable: false, address: '' });
    expect(Y.parseYouTubeAddress(l.rows[0].address)).toEqual({ videoId: vid(1), startSec: 0 });
  });
  test('a channel\'s uploads open from the Subscriptions tab the same way', async () => {
    answer = () => ({ status: 200, body: { items: [item(5)] } });
    const l = await S.youtubePlaylistItems({ ...listArgs('subscriptions'), playlist: 'UUx1' });
    expect(l.rows[0].address).toBe(`youtube:video/${vid(5)}`); expect(hits[0].query.playlist_id).toBe('UUx1');
  });
  test('a saved copy is said to be one; an empty list is empty; a missing playlist is a sentence', async () => {
    answer = () => ({ status: 200, body: { items: [pl(1)], stale: true, fetched_at: '2026-12-01T00:00:00Z' } });
    expect((await S.youtubePlaylists(listArgs('playlists'))).stale).toBe(true);
    S.forget(); live();
    answer = () => ({ status: 200, body: { items: [] } });
    expect((await S.youtubePlaylists(listArgs('playlists'))).status).toBe('empty');
    answer = () => ({ status: 404, body: { error: 'youtube_not_found' } });
    expect((await S.youtubePlaylistItems({ ...listArgs('playlists'), playlist: 'PLgone' })).status).toBe('not_found');
  });
  test('a page that fails after one was read keeps what was read', async () => {
    answer = (h) => (h.query.page_token ? { status: 429, body: { error: 'youtube_quota' } } : { status: 200, body: { items: [pl(1)], next_page_token: 'T2' } });
    const l = await S.youtubePlaylists(listArgs('playlists', { pages: 2 }));
    expect(l.status).toBe('ready'); expect(l.rows.length).toBe(1); expect(l.more).toBe(true);
  });
  test('the pure readers: strangers dropped, counts compact, a bad answer is nothing', () => {
    expect(Y.compact(999)).toBe('999'); expect(Y.compact(1500)).toBe('1.5K'); expect(Y.compact(2_300_000)).toBe('2.3M'); expect(Y.compact(undefined)).toBe(''); expect(Y.compact(-1)).toBe('');
    expect(Y.decodePlaylists('x')).toBeNull(); expect(Y.decodeSubscriptions({ items: 'x' })).toBeNull(); expect(Y.decodePlaylistItems(null)).toBeNull();
    expect(Y.decodePlaylists({ items: [{ playlist_id: 'a b', title: 'x' }, { playlist_id: 'PLok', title: '' }, null, { playlist_id: 'PLok2', title: 'Fine', token: 'x' }] })!.rows.map((r) => r.id)).toEqual(['PLok2']);
    expect(Y.decodeSubscriptions({ items: [{ subscription_id: 's', title: 'T', uploads_playlist_id: 'has space' }] })!.rows[0].id).toBe('');
    expect(Y.dateOf('2026-12-19T10:00:00Z')).toBe('2026-12-19'); expect(Y.dateOf('soon')).toBe('');
  });
});

describe('L4 connecting', () => {
  beforeEach(reset);
  const GOOGLE = 'https://accounts.google.com/o/oauth2/v2/auth?client_id=x&state=y';
  const start = (over: Record<string, unknown> = {}): void => { answer = (h) => (h.path === `${BASE}connect/start` ? { status: 200, body: { authorize_url: GOOGLE, expires_at: '2026-12-19T10:10:00Z', session_binding: 'bind-1', ...over } } : { status: 404, body: { error: 'x' } }); };
  test('start asks for the app return, opens only Google\'s own address, and keeps the binding in memory', async () => {
    start();
    const a = await S.youtubeConnect();
    expect(a.status).toBe('opened'); expect(a.openUrl).toBe(GOOGLE);
    expect(hits[0]).toMatchObject({ method: 'POST', path: `${BASE}connect/start`, body: { return_target: 'app' } });
    expect(JSON.stringify(a)).not.toContain('bind-1');
    expect(files.size).toBe(0);
  });
  // Losing state, redeeming without confirmation, or accepting a stale sheet would cross the account boundary.
  test('the sheet gets fresh state and inspects the returned handle before confirmation', async () => {
    const states = new Set<string>();
    for (let i = 0; i < 2; i++) {
      start();
      const result = await S.youtubeConnect(async (url, options) => {
        expect(url).toBe(GOOGLE);
        expect(options.callback).toBe('https://choir.news/app/shows');
        expect(options.state).toMatch(/^[A-Za-z0-9._-]{1,128}$/);
        expect(hits.at(-1)?.body).toEqual({ return_target: 'app', client_state: options.state });
        states.add(options.state);
        answer = () => ({ status: 200, body: { channel_id: 'UC9', channel_title: 'Synthetic Channel' } });
        return options.callback + '?state=' + options.state + '&youtube_connect=hand-1';
      });
      expect(result).toMatchObject({ status: 'pending', openUrl: '' });
      expect(result.message).toContain('Connect Synthetic Channel?');
      expect(hits.at(-1)).toMatchObject({ path: BASE + 'connect/inspect', body: { handle: 'hand-1', session_binding: 'bind-1' } });
    }
    expect(states.size).toBe(2);
    expect(hits.length).toBe(4);
  });
  test('only a missing host falls back, cancellation and failure discard the binding', async () => {
    for (const status of [499, 502, 500, 501]) {
      start();
      const result = await S.youtubeConnect(async () => { throw { status }; });
      expect(result.status).toBe(status === 501 ? 'opened' : status === 499 ? 'cancelled' : 'error');
      expect(result.openUrl).toBe(status === 501 ? GOOGLE : '');
      if (status !== 501) expect((await S.youtubeHandle('hand-1')).message).toContain('not started');
    }
  });
  test('a stale sheet cannot inspect a handle or report an error to another account', async () => {
    for (const wipe of [S.forget, nextGeneration]) {
      start();
      const result = await S.youtubeConnect(async () => { wipe(); return 'https://choir.news/app/shows?youtube_connect=hand-1'; });
      expect(result.status).toBe('');
    }
    expect(hits.length).toBe(2);
  });
  test('a denial from the sheet ends the attempt', async () => {
    start();
    const result = await S.youtubeConnect(async () => 'https://choir.news/app/shows?youtube_connect_error=access_denied');
    expect(result.message).toContain('not granted');
    expect((await S.youtubeHandle('hand-1')).message).toContain('not started');
  });
  test('no verified app link on the server: the web return is asked next', async () => {
    answer = (h) => (h.body && (h.body as { return_target: string }).return_target === 'app' ? { status: 400, body: { error: 'youtube_bad_return_target' } } : { status: 200, body: { authorize_url: GOOGLE, session_binding: 'bind-1' } });
    const a = await S.youtubeConnect(async () => { throw new Error('unexpected sheet'); });
    expect(a.status).toBe('opened'); expect(hits.map((h) => (h.body as { return_target: string }).return_target)).toEqual(['app', 'web']);
  });
  test('an address that is not Google\'s, or a binding that is not one, is refused and nothing opens', async () => {
    for (const over of [{ authorize_url: 'https://evil.example/o/oauth2/v2/auth' }, { authorize_url: 'http://accounts.google.com/x' }, { authorize_url: 'https://accounts.google.com.evil.example/x' }, { authorize_url: 'javascript:alert(1)' }, { session_binding: 'has space' }, { session_binding: 5 }]) {
      start(over); const a = await S.youtubeConnect();
      expect(a.status, JSON.stringify(over)).toBe('error'); expect(a.openUrl).toBe('');
    }
    expect(Y.authorizeOk(GOOGLE)).toBe(true);
  });
  test('the return address, a bare handle and a refusal code are read', () => {
    expect(Y.readHandle('H-andle_1.2~3')).toEqual({ handle: 'H-andle_1.2~3', error: '' });
    expect(Y.readHandle('https://choir.news/shows?youtube_connect=abc-123_x&other=1')).toEqual({ handle: 'abc-123_x', error: '' });
    expect(Y.readHandle('  https://choir.news/shows?x=1&youtube_connect=abc#frag ').handle).toBe('abc');
    expect(Y.readHandle('https://choir.news/shows?youtube_connect_error=access_denied')).toEqual({ handle: '', error: 'access_denied' });
    expect(Y.readHandle('https://choir.news/shows?youtube_connect_error=%3Cscript%3E').error).toBe('failed');
    for (const bad of ['', 'two words', 'https://choir.news/shows', 'a'.repeat(129), '<script>', 'a=b']) expect(Y.readHandle(bad), bad).toEqual({ handle: '', error: '' });
  });
  test('inspect shows the channel, the yes attaches it with the binding and the channel id; the handle then leaves memory', async () => {
    start(); await S.youtubeConnect(); hits.length = 0;
    answer = (h) => (h.path === `${BASE}connect/inspect` ? { status: 200, body: { channel_id: 'UC9', channel_title: 'Synthetic Channel', expires_at: 'x' } } : h.path === `${BASE}connect/redeem` ? { status: 200, body: connectedStatus } : { status: 404, body: { error: 'x' } });
    const p = await S.youtubeHandle('https://choir.news/shows?youtube_connect=hand-1');
    expect(p.status).toBe('pending'); expect(p.message).toMatch(/Connect Synthetic Channel\?/); expect(p.message).toMatch(/only read/);
    expect(hits[0].body).toEqual({ handle: 'hand-1', session_binding: 'bind-1' });
    const view = await S.youtubeStatus(tabArgs('playlists')); expect(view.pendingTitle).toBe('Synthetic Channel');
    answer = (h) => (h.path === `${BASE}connect/redeem` ? { status: 200, body: connectedStatus } : { status: 200, body: connectedStatus });
    const c = await S.youtubeConfirm();
    expect(c.status).toBe('connected'); expect(c.message).toMatch(/never changes anything on YouTube/);
    const redeem = hits.find((h) => h.path === `${BASE}connect/redeem`)!;
    expect(redeem).toMatchObject({ method: 'POST', body: { handle: 'hand-1', session_binding: 'bind-1', confirm_channel_id: 'UC9' } });
    expect((await S.youtubeConfirm()).status).toBe('error');                          // nothing left to confirm
    expect((await S.youtubeHandle('hand-1')).status).toBe('error');                   // the binding is gone with the transaction
  });
  test('a handle with no start on this device, a nonsense paste and Google\'s refusal are sentences, and call nothing', async () => {
    expect((await S.youtubeHandle('hand-1')).message).toMatch(/not started on this device/);
    start(); await S.youtubeConnect(); hits.length = 0;
    expect((await S.youtubeHandle('two words')).message).toMatch(/not a connection link/);
    expect((await S.youtubeHandle('')).message).toMatch(/Paste/);
    expect((await S.youtubeHandle('https://choir.news/shows?youtube_connect_error=access_denied')).message).toMatch(/not granted/);
    expect(hits).toEqual([]);
  });
  test('the server\'s handle refusals are told, and burn the held start', async () => {
    const cases: [number, string, RegExp][] = [[410, 'youtube_handle_expired', /expired/], [404, 'youtube_handle_invalid', /not one this account started/], [403, 'youtube_handle_forbidden', /another sign-in/], [400, 'youtube_bad_request', /not a connection link/]];
    for (const [status, code, re] of cases) {
      start(); await S.youtubeConnect();
      answer = () => ({ status, body: { error: code } });
      const a = await S.youtubeHandle('hand-1');
      expect(a.status, code).toBe('error'); expect(a.message, code).toMatch(re);
      expect((await S.youtubeHandle('hand-1')).message, code).toMatch(/not started on this device/);
    }
  });
  test('a channel that changed under the yes: nothing is connected', async () => {
    start(); await S.youtubeConnect();
    answer = (h) => (h.path === `${BASE}connect/inspect` ? { status: 200, body: { channel_id: 'UC9', channel_title: 'C' } } : { status: 409, body: { error: 'youtube_channel_mismatch' } });
    await S.youtubeHandle('hand-1');
    const c = await S.youtubeConfirm(); expect(c.status).toBe('error'); expect(c.message).toMatch(/channel changed/);
  });
  test('Not this one drops the held channel', async () => {
    start(); await S.youtubeConnect();
    answer = () => ({ status: 200, body: { channel_id: 'UC9', channel_title: 'C' } });
    await S.youtubeHandle('hand-1');
    expect((await S.youtubeCancel()).status).toBe('cancelled');
    expect((await S.youtubeConfirm()).status).toBe('error');
    answer = () => ({ status: 200, body: { configured: true, connected: false, grant_epoch: 1 } });
    expect((await S.youtubeStatus(tabArgs('playlists'))).pendingTitle).toBe('');
  });
});

describe('L5 disconnecting', () => {
  beforeEach(reset);
  test('disconnect carries the identity supplied with the visible channel', async () => {
    const requests: Headers[]=[]
    globalThis.fetch=(async (_url,init)=>{
      requests.push(new Headers(init?.headers))
      return Response.json(requests.length===1?connectedStatus:{disconnected:true},{headers:{'X-Choir-YouTube-Owner':'listener'}})
    }) as typeof fetch
    const view=await S.youtubeStatus(tabArgs('youtube'))
    expect(view.owner).toBe('listener')
    await S.youtubeDisconnect(view.owner)
    expect(requests.at(-1)?.get('X-Choir-Expected-Owner')).toBe('listener')
  })
  test('the lists leave memory first, then `{}` is posted, and the next read asks the server again', async () => {
    answer = () => ({ status: 200, body: { items: [pl(1)] } });
    await S.youtubePlaylists(listArgs('playlists')); expect(hits.length).toBe(1);
    let during = -1;
    answer = (h) => { if (h.path === `${BASE}disconnect`) during = hits.length; return { status: 200, body: { disconnected: true } }; };
    const a = await S.youtubeDisconnect();
    expect(a.status).toBe('disconnected'); expect(a.message).toMatch(/deleted/);
    expect(hits[hits.length - 1]).toMatchObject({ method: 'POST', path: `${BASE}disconnect`, body: {} }); expect(during).toBe(2);
    answer = () => ({ status: 200, body: { items: [pl(1)] } });
    await S.youtubePlaylists(listArgs('playlists')); expect(hits.length).toBe(3);        // not served from the memory the disconnect emptied
  });
  test('a failure is told, and the screen still holds nothing of the account', async () => {
    answer = () => ({ status: 200, body: { items: [pl(1)] } });
    await S.youtubePlaylists(listArgs('playlists'));
    answer = () => ({ status: 502, body: { error: 'youtube service unavailable' } });
    const a = await S.youtubeDisconnect();
    expect(a.status).toBe('error'); expect(a.message).toMatch(/could not be disconnected/); expect(a.message).toMatch(/tap Disconnect again/);
    answer = () => ({ status: 200, body: { items: [pl(1)] } });
    const n = hits.length; await S.youtubePlaylists(listArgs('playlists')); expect(hits.length).toBe(n + 1);
  });
});

describe('L6 sign-out and a new account', () => {
  beforeEach(reset);
  test('the wipe empties the memory: no start, no pending channel, no lists', async () => {
    answer = (h) => (h.path.endsWith('connect/start') ? { status: 200, body: { authorize_url: 'https://accounts.google.com/x', session_binding: 'bind-1' } } : h.path.endsWith('connect/inspect') ? { status: 200, body: { channel_id: 'UC9', channel_title: 'C' } } : { status: 200, body: { items: [pl(1)] } });
    await S.youtubeConnect(); await S.youtubeHandle('hand-1'); await S.youtubePlaylists(listArgs('playlists'));
    expect(WIPES.some((w) => w.name === 'shows-youtube')).toBe(true);
    expect(await wipeAll(storage, undefined, WIPES.filter((w) => w.name === 'shows-youtube'))).toEqual([]);
    expect((await S.youtubeConfirm()).status).toBe('error');
    expect((await S.youtubeHandle('hand-1')).message).toMatch(/not started on this device/);
    hits.length = 0; await S.youtubePlaylists(listArgs('playlists')); expect(hits.length).toBe(1);
  });
  test('another account: a start made under the old generation is not used', async () => {
    answer = () => ({ status: 200, body: { authorize_url: 'https://accounts.google.com/x', session_binding: 'bind-1' } });
    await S.youtubeConnect(); nextGeneration();
    expect((await S.youtubeHandle('hand-1')).message).toMatch(/not started on this device/);
  });
  test('an answer that was in flight at sign-out is dropped, never shown to the next account', async () => {
    let release!: () => void; const gate = new Promise<void>((r) => { release = r; });
    answer = async () => { await gate; return { status: 200, body: { items: [pl(1), pl(2)] } }; };
    const pending = S.youtubePlaylists(listArgs('playlists'));
    await new Promise((r) => setTimeout(r, 5));
    nextGeneration(); release();
    expect((await pending).status).toBe('idle');
    const st = (() => { answer = async () => { await gate; return { status: 200, body: connectedStatus }; }; return S.youtubeStatus(tabArgs('playlists')); })();
    nextGeneration(); expect((await st).state).toBe('idle');
  });
  test('the phone holds no Google credential: nothing is written, and no file or source names a token', () => {
    expect(files.size).toBe(0);
    const code = ['shows-youtube.ts', 'shows-youtube-model.ts'].map(src).join('\n').replace(/\/\/[^\n]*/g, '');
    expect(code).not.toMatch(/access_token|refresh_token|id_token|client_secret|localStorage|sessionStorage|document\.cookie|secret\.keep|keychain/i);
    expect(code).not.toMatch(/googleapis\.com|oauth2\.googleapis|accounts\.google\.com\/o\/oauth2\/(token|revoke)/);
    expect(src('app.ts')).not.toMatch(/fs\.(read|write) app:\/data\/[a-z-]*youtube-(token|grant|account)/);
  });
});

describe('L7 the pages, and the native hook', () => {
  const swift = (): string => readFileSync(new URL('./modules/apple/YouTubeEmbedModule.swift', import.meta.url), 'utf8');
  test('the iframe is hatched `youtube` and the app names the hatch for iOS only', () => {
    expect(sliceOf('YouTubeVideoPage')).toMatch(/iframe[^\n]*testId="youtube-player" hatch="youtube"/);
    expect(JSON.parse(src('app.json')).hatches).toEqual({ youtube: ['ios'] });
    expect(podcasts.split('\n').filter((l) => !l.trim().startsWith('//') && /\bhatch="/.test(l)).length).toBe(1);
  });
  test('the native hook: iOS WebKit only, the one hatch word, exactly the three flags, and nothing else', () => {
    const t = swift();
    expect(t).toMatch(/platform-only/); expect(t).toMatch(/#if os\(iOS\) && canImport\(WebKit\)/);
    expect(t).toContain('override func elementConfiguration(_ element: ExactElement, _ configuration: AnyObject)');
    expect(t).toContain('element.hatch?.name == "youtube"'); expect(t).toContain('configuration as? WKWebViewConfiguration');
    expect(t).toContain('cfg.allowsInlineMediaPlayback = true'); expect(t).toContain('cfg.allowsPictureInPictureMediaPlayback = true');
    const flags = [...t.matchAll(/cfg\.(\w+) =/g)].map((m) => m[1]).sort();
    expect(flags).toEqual(['allowsInlineMediaPlayback', 'allowsPictureInPictureMediaPlayback', 'mediaTypesRequiringUserActionForPlayback']);
    expect(t.split('\n').filter((l) => l.trim() !== '' && !l.trim().startsWith('//')).length).toBeLessThanOrEqual(18);
    expect(t).not.toMatch(/URLSession|userContentController|WKUserScript|evaluateJavaScript|AVAudioSession|googlevideo/);
    expect(readFileSync(new URL('./modules/apple/ModelsEntry.swift', import.meta.url), 'utf8')).toMatch(/final class ModelsModule: YouTubeEmbedModule \{/);
  });
  test('the contract: every state has a testId, the lists are for a connected account only, and a tap opens the page', () => {
    const acc = sliceOf('ShowsYouTubeAccount');
    for (const id of ['shows-yt-skeleton', 'shows-yt-refresh', 'shows-yt-disconnect', 'shows-yt-not-configured', 'shows-yt-problem', 'shows-yt-state', 'shows-yt-connect', 'shows-yt-pending', 'shows-yt-confirm', 'shows-yt-cancel', 'shows-yt-handle', 'shows-yt-handle-open', 'shows-yt-note']) expect(acc, id).toContain(`"${id}"`);
    for (const st of ['not_configured', 'disconnected', 'revoked', 'expired', 'session_required', 'signed_out', 'unavailable', 'connected']) expect(acc, st).toContain(`"${st}"`);
    expect(sliceOf('YtVideoRow')).toContain('press=ytPlayVideo(videoId, title, channel, 0, published)');
    expect(sliceOf('YtListEntry')).toContain('press=openPage(`youtube:list/${id}`, title)');
    expect(sliceOf('ShowsPlaylistsTab')).toMatch(/if ytStatus\.state == "connected"[\s\S]*ytLists/);
    expect(sliceOf('ShowsSubscriptionsTab')).toMatch(/if ytStatus\.state == "connected"[\s\S]*ytSubs/);
    const m = src('members-shows.contract');
    expect(m).toContain('resource ytStatus = youtubeStatus(pg.top, showsTab, ytAuthTick, ytAcctKey)');
    expect(m).toMatch(/resource ytSubs = youtubeSubscriptions\(pg\.top, showsTab, ytStatus\.state == "connected"/);
    expect(m).toMatch(/action ytDisconnect\n\s+ytAckEpoch = ytAccountEpoch\n\s+send ytAccountAck = youtubeDisconnect\(ytStatus\.owner\)/);
    expect(m).toMatch(/openURL\(ytAccountOpen\)/);
    expect(m).toMatch(/action showsAxisJump\(index: number\)\n\s+let n = min\(max\(index, 0\), 4\)/);
    expect(m).toMatch(/action showsAxisJump[\s\S]*?ytSubsPages = 1/);
    expect(m).not.toContain('ytOpenList'); expect(m).not.toContain('ytPlaylist');
    for (const n of ['ytStatus', 'ytSubs', 'ytLists', 'ytItems', 'ytConnect', 'ytHandleSubmit', 'ytConfirm', 'ytCancel', 'ytDisconnect', 'ytRefresh', 'ytAccountNote', 'ytAccountStatus', 'ytMoreSubs', 'ytMoreLists', 'ytMoreItems', 'editYtHandle', 'ytHandle'])
      expect(src('app.contract'), n).toMatch(new RegExp(`^\\s+${n}$`, 'm'));
    const t = src('app.ts');
    for (const f of ['youtubeStatus', 'youtubeSubscriptions', 'youtubePlaylists', 'youtubePlaylistItems', 'youtubeConnect', 'youtubeHandle', 'youtubeConfirm', 'youtubeCancel', 'youtubeDisconnect']) expect(t, f).toMatch(new RegExp(`${f}: \\(`));
  });
  test('the routes the code calls are exactly the proxy\'s (internal/proxy/youtube.go)', () => {
    const go = readFileSync(new URL('../../internal/proxy/youtube.go', import.meta.url), 'utf8');
    expect(go).toContain('youtubePublicPrefix = "/api/platform/youtube/"'); expect(Y.YT_BASE).toBe('/api/platform/youtube/');
    const code = src('shows-youtube.ts');
    const routes = [...code.matchAll(/call\('([a-z\/-]+)'/g)].map((m) => m[1]);
    expect(new Set(routes)).toEqual(new Set(['status', 'connect/start', 'connect/inspect', 'connect/redeem', 'disconnect']));
    for (const r of [...routes, 'subscriptions', 'playlists', 'playlist-items']) expect(go, r).toContain(`"${r}"`);
    // Slice 1d's two routes (latest, search) are paged() routes of the same prefix; the server lands them separately, so they are named here and not checked against the Go table yet.
    expect(code).toMatch(/paged\('latest', ''[^\n]*'latest'/); expect(code).toMatch(/paged\('search', [^\n]*'search'/);
  });

  test('L11 sign-out and account switch clear all live YouTube contract state and gate stale acks', () => {
    const acct = src('account.contract');
    for (const action of ['action signOut', 'action finishAuth']) {
      const start = acct.indexOf(action);
      const next = acct.indexOf('\n  action ', start + 10);
      const body = acct.slice(start, next === -1 ? undefined : next);
      expect(body).toContain('ytHandle = ""');
      for (const reset of ['ytLink = ""', 'ytSearchTerm = ""', 'ytSearchPages = 1', 'ytSubFilter = ""', 'ytLatestTick = 0', 'showsLatestFilter = "all"']) expect(body, reset).toContain(reset);
      expect(body).toContain('ytAccountEpoch = ytAccountEpoch + 1');
      expect(body).toContain('ytAuthTick = ytAuthTick + 1');
    }
    const members = src('members-shows.contract');
    expect(members).toContain('derive ytAcctKey = `${signedOutTick}|${ytAccountEpoch}`');
    expect(members).toContain('youtubeStatus(pg.top, showsTab, ytAuthTick, ytAcctKey)');
    expect(members).toContain('youtubeSubscriptions(pg.top, showsTab, ytStatus.state == "connected", ytAuthTick, ytSubsPages, ytSubFilter, ytAcctKey)');
    expect(members).toContain('youtubePlaylists(pg.top, showsTab, ytStatus.state == "connected", ytAuthTick, ytListPages, ytAcctKey)');
    expect(members).toContain('youtubePlaylistItems(pg.top, showsTab, ytStatus.state == "connected", ytAuthTick, ytItemPages, ytListId, ytAcctKey)');
    expect(members).toContain('youtubeLatest(pg.top, showsTab, ytStatus.state == "connected", ytAuthTick, ytLatestTick, ytAcctKey)');
    expect(members).toContain('youtubeSearch(pg.top, showsTab, ytStatus.state == "connected", ytSearchTerm, ytSearchPages, ytAuthTick, ytAcctKey)');
    expect(members).toContain('derive ytAckFresh = ytAckEpoch == ytAccountEpoch');
    expect(members).toContain('derive ytAccountNote = ytAckFresh ?');
    expect(members).toContain('derive ytAccountOpen = ytAckFresh ?');
    expect(members).toContain('derive ytAccountStatus = ytAckFresh ?');
  });
});

// ---- Slice 2: the flat Shows (F1 .. F10)

const lat = (n: number, over: Record<string, unknown> = {}) => ({ video_id: vid(n), title: `Latest ${n}`, channel_id: `UCc${n}`, channel_title: `Chan ${n}`, published_at: `2026-12-${String(10 + n).padStart(2, '0')}T01:00:00Z`, thumbnail: `https://i.ytimg.com/vi/${vid(n)}/mqdefault.jpg`, ...over });
const found = (n: number, over: Record<string, unknown> = {}) => ({ ...lat(n), live_broadcast_content: 'none', ...over });
const latestArgs = (over: Partial<{ address: string; tab: string; connected: boolean; tick: number; refresh: boolean }> = {}) => ({ address: 'shows:', tab: 'latest', connected: true, tick: 0, refresh: false, ...over });
const searchArgs = (query: string, over: Partial<{ address: string; tab: string; connected: boolean; tick: number; pages: number }> = {}) => ({ address: 'shows:', tab: 'youtube', connected: true, query, tick: 0, pages: 1, ...over });

describe('F1 the list page address', () => {
  test('youtube:list/<id> round-trips with the playlist alphabet, and nothing else is a list', () => {
    expect(Y.youtubeListAddress('LL')).toBe('youtube:list/LL'); expect(Y.youtubeListAddress('UUx1-_a')).toBe('youtube:list/UUx1-_a');
    expect(Y.parseYouTubeListAddress('youtube:list/PLabc123')).toBe('PLabc123'); expect(Y.parseYouTubeListAddress('youtube:list/LL')).toBe('LL');
    for (const bad of ['', 'a', 'x'.repeat(65), 'a b', '../x', 'a/b', 'a?b', 'a@1', 'a\n']) { expect(Y.youtubeListAddress(bad), bad).toBe(''); expect(Y.parseYouTubeListAddress('youtube:list/' + bad), bad).toBeNull(); }
    expect(Y.parseYouTubeListAddress('youtube:video/' + ID)).toBeNull(); expect(Y.parseYouTubeListAddress('shows:')).toBeNull(); expect(Y.parseYouTubeListAddress(undefined as never)).toBeNull();
    expect(Y.parseYouTubeAddress('youtube:list/LL')).toBeNull();                        // a list is not a video page
    expect(Y.parseYouTubeAddress(`youtube:video/${ID}@30`)).toEqual({ videoId: ID, startSec: 30 });
  });
  test('the page host: one default title, the podcast page kind, and no nested accordion in the contract', () => {
    expect(Pg.defaultTitle('youtube:list/LL')).toBe('YouTube list'); expect(Pg.defaultTitle(`youtube:video/${ID}`)).toBe('YouTube video');
    expect(Pg.kindOf('youtube:list/LL')).toBe('podcast'); expect(Pg.canonical('youtube:list/LL')).toBe('youtube:list/LL');
    expect(sliceOf('PodcastPage')).toMatch(/if address\.startsWith\("youtube:list\/"\)\n\s+YouTubeListPage\(address=address, title=title\)/);
    expect(sliceOf('PodcastPage')).toMatch(/if address\.startsWith\("youtube:video\/"\)\n\s+YouTubeVideoPage\(address=address, title=title\)/);
    expect(podcasts).not.toContain('component YtOpenItems'); expect(podcasts).not.toContain('aria-expanded'); expect(src('members-shows.contract')).not.toMatch(/ytOpenList|ytPlaylist\b/);
    expect(src('ui.contract')).toContain('a.startsWith("youtube:")');                    // kindOf / kindWord / rawTitle already take every youtube: address
  });
  test('the list page: header from the page title, Queue all, flat rows, more, the states', () => {
    const t = sliceOf('YouTubeListPage');
    expect(t).toContain('PageHeader(title=title'); expect(t).toContain('testId="youtube-list-queue-all"'); expect(t).toContain('Queue all'); expect(t).toContain('press=ytQueueAll');
    expect(t).toContain('ShowsYtListState(status=ytItems.status'); expect(t).toContain('YtVideoRow('); expect(t).toContain('testId="shows-yt-more-items"');
    expect(t).toContain('testId="youtube-list-back"'); expect(t).not.toMatch(/iframe/);
  });
});

describe('F2 the strict readers', () => {
  test('latest: rows with a safe thumbnail, a channel and a date; strangers and bad ids dropped', () => {
    const p = Y.decodeLatest({ items: [lat(1), lat(2, { thumbnail: 'http://i.ytimg.com/x.jpg' }), lat(3, { video_id: 'bad id' }), lat(4, { title: '' }), null, lat(5, { thumbnail: 'https://a b/x' }), lat(6, { secret: 'x' })], fetched_at: '2026-12-20T04:00:00Z', stale: true, channels_checked: 20 })!;
    expect(p.rows.map((r) => r.videoId)).toEqual([vid(1), vid(2), vid(5), vid(6)]);
    expect(p.rows[0]).toEqual({ key: vid(1), id: '', title: 'Latest 1', detail: 'Chan 1 · 2026-12-11', address: `youtube:video/${vid(1)}`, playable: true, videoId: vid(1), channel: 'Chan 1', published: '2026-12-11T01:00:00Z', thumb: `https://i.ytimg.com/vi/${vid(1)}/mqdefault.jpg` });
    expect(p.rows[1].thumb).toBe(''); expect(p.rows[2].thumb).toBe(''); expect(p.stale).toBe(true);
    expect(Y.decodeLatest('x')).toBeNull(); expect(Y.decodeLatest({ items: 'x' })).toBeNull();
  });
  test('search: the same rows, a live badge, the next page token', () => {
    const p = Y.decodeSearch({ query: 'q', items: [found(1), found(2, { live_broadcast_content: 'live' }), found(3, { live_broadcast_content: 'upcoming' })], next_page_token: 'CAUQAA', fetched_at: 'x', stale: false })!;
    expect(p.rows.map((r) => r.detail)).toEqual(['Chan 1 · 2026-12-11', 'Live · Chan 2 · 2026-12-12', 'Upcoming · Chan 3 · 2026-12-13']);
    expect(p.next).toBe('CAUQAA'); expect(Y.decodeSearch({ items: [found(1)], next_page_token: 'bad token!' })!.next).toBe('');
  });
  test('the safe thumbnail is https with a host and a path, or nothing', () => {
    expect(Y.safeThumb('https://i.ytimg.com/vi/x/mq.jpg')).toBe('https://i.ytimg.com/vi/x/mq.jpg');
    for (const bad of ['http://i.ytimg.com/x.jpg', 'javascript:alert(1)', 'https://user@evil.example/x', 'https://x/"onload=1', '//x/y', '', 42, null, 'https://i.ytimg.com/' + 'a'.repeat(600)]) expect(Y.safeThumb(bad as never), String(bad)).toBe('');
  });
  test('the playlists the server sends keep Liked videos first; playlist items carry the picture and channel', () => {
    const p = Y.decodePlaylists({ items: [{ playlist_id: 'LL', title: 'Liked videos', privacy_status: 'private' }, pl(1)] })!;
    expect(p.rows.map((r) => r.id)).toEqual(['LL', 'PLx1']); expect(p.rows[0].detail).toBe('Private');
    const i = Y.decodePlaylistItems({ items: [item(1, { thumbnail: 'https://i.ytimg.com/a.jpg', published_at: '2026-12-01T00:00:00Z' })] })!;
    expect(i.rows[0]).toMatchObject({ videoId: vid(1), channel: 'Some Channel', thumb: 'https://i.ytimg.com/a.jpg', published: '2026-12-01T00:00:00Z' });
  });
});

describe('F3 latest from subscriptions', () => {
  beforeEach(reset);
  test('asked once, only while connected, for the Latest and YouTube tabs; nothing otherwise', async () => {
    answer = () => ({ status: 200, body: { items: [lat(1), lat(2)], channels_checked: 20, fetched_at: '2026-12-20T04:00:00Z', stale: false } });
    const l = await S.youtubeLatest(latestArgs());
    expect(l.status).toBe('ready'); expect(l.rows.map((r) => r.videoId)).toEqual([vid(1), vid(2)]);
    expect(hits.map((h) => `${h.method} ${h.path}`)).toEqual([`GET ${BASE}latest`]); expect(hits[0].query).toEqual({});
    await S.youtubeLatest(latestArgs()); expect(hits.length).toBe(1);                         // the same tick: the answer is kept
    for (const a of [latestArgs({ tab: 'podcasts' }), latestArgs({ connected: false }), latestArgs({ address: 'radio:' })]) expect((await S.youtubeLatest(a)).status).toBe('idle');
    expect((await S.youtubeLatest(latestArgs({ tab: 'youtube' }))).status).toBe('ready'); expect(hits.length).toBe(1);   // the same list serves both tabs
    expect(hits.length).toBe(1);
  });
  test('refresh=1 only when the listener pressed refresh; a new tick without it asks plainly', async () => {
    answer = () => ({ status: 200, body: { items: [lat(1)] } });
    await S.youtubeLatest(latestArgs());
    await S.youtubeLatest(latestArgs({ tick: 1, refresh: true })); expect(hits[1].query).toEqual({ refresh: '1' });
    await S.youtubeLatest(latestArgs({ tick: 2, refresh: false })); expect(hits[2].query).toEqual({});
  });
  test('a saved copy is said to be one; quota and an unreachable YouTube are sentences', async () => {
    answer = () => ({ status: 200, body: { items: [lat(1)], stale: true } }); expect((await S.youtubeLatest(latestArgs())).stale).toBe(true);
    S.forget(); live(); answer = () => ({ status: 429, body: { error: 'youtube_quota' } });
    const q = await S.youtubeLatest(latestArgs()); expect(q.status).toBe('quota'); expect(q.message).toMatch(/limit/);
    S.forget(); live(); answer = () => ({ status: 502, body: { error: 'youtube_unavailable' } }); expect((await S.youtubeLatest(latestArgs())).status).toBe('unavailable');
  });
  test('the list page asks it too: the latest is also the home of recommendations (the YouTube tab)', async () => {
    answer = () => ({ status: 200, body: { items: [lat(1)] } });
    expect((await S.youtubeLatest(latestArgs({ tab: 'youtube' }))).rows.length).toBe(1);
  });
});

describe('F4 search: only when submitted', () => {
  beforeEach(reset);
  test('an empty or blank query asks nothing; a submitted one asks once with q', async () => {
    answer = () => ({ status: 200, body: { query: 'cats', items: [found(1), found(2)], next_page_token: 'T2' } });
    for (const q of ['', '   ', '\n']) expect((await S.youtubeSearch(searchArgs(q))).status).toBe('idle');
    expect(hits).toEqual([]);
    const r = await S.youtubeSearch(searchArgs('  cats  '));
    expect(r.status).toBe('ready'); expect(r.more).toBe(true); expect(r.rows.map((x) => x.videoId)).toEqual([vid(1), vid(2)]);
    expect(hits.map((h) => `${h.method} ${h.path}`)).toEqual([`GET ${BASE}search`]); expect(hits[0].query).toEqual({ q: 'cats' });
    await S.youtubeSearch(searchArgs('cats')); expect(hits.length).toBe(1);
  });
  test('not while disconnected, off the YouTube tab, or off the Shows home; a long query is cut', async () => {
    answer = () => ({ status: 200, body: { items: [found(1)] } });
    for (const a of [searchArgs('x', { connected: false }), searchArgs('x', { tab: 'latest' }), searchArgs('x', { address: 'radio:' })]) expect((await S.youtubeSearch(a)).status).toBe('idle');
    expect(hits).toEqual([]);
    await S.youtubeSearch(searchArgs('y'.repeat(500))); expect(hits[0].query.q.length).toBe(200);
  });
  test('more results chain by the server token; a new query is a new list', async () => {
    answer = (h) => (h.query.page_token === 'T2' ? { status: 200, body: { items: [found(3)] } } : { status: 200, body: { items: [found(1), found(2)], next_page_token: 'T2' } });
    await S.youtubeSearch(searchArgs('a'));
    const two = await S.youtubeSearch(searchArgs('a', { pages: 2 }));
    expect(two.rows.map((r) => r.videoId)).toEqual([vid(1), vid(2), vid(3)]); expect(two.more).toBe(false); expect(hits[1].query).toEqual({ q: 'a', page_token: 'T2' });
    await S.youtubeSearch(searchArgs('b')); expect(hits[2].query).toEqual({ q: 'b' });
  });
  test('the smart bar: a YouTube link opens its page, anything else is a search term', async () => {
    const a = await S.youtubeSubmit(`https://youtu.be/${ID}?t=30`);
    expect(a).toEqual({ status: 'link', message: '', open: `youtube:video/${ID}@30`, openTitle: 'YouTube video', search: '' });
    expect(await S.youtubeSubmit('  lofi hip hop  ')).toEqual({ status: 'search', message: '', open: '', openTitle: '', search: 'lofi hip hop' });
    expect((await S.youtubeSubmit('')).status).toBe('error'); expect((await S.youtubeSubmit('   ')).status).toBe('error');
    expect((await S.youtubeSubmit('javascript:alert(1)')).status).toBe('search');                // not a YouTube link: it is only ever text
    expect(hits).toEqual([]);                                                                  // deciding is local; nothing is asked
  });
});

describe('F4b typing never searches', () => {
  test('the contract: the search term is set by the submit and cleared by Clear, and by nothing the field does', () => {
    const m = src('members-shows.contract');
    expect(m).toMatch(/action editYtLink\(v: string\)\n\s+ytLink = v\n/);
    expect([...m.matchAll(/^\s+ytSearchTerm = (.*)$/gm)].map((x) => x[1])).toEqual(['ytSearchAsk', '""']);
    expect(sliceOf('ShowsYouTubeTab')).toMatch(/input type="search" value=ytLink input=editYtLink submit=ytSubmit/);
    expect(src('app.ts')).toMatch(/youtubeSubmit: \(\[text\]\) => youtubeSubmit\(text\)/);
  });
});

describe('F5 F6 the lists, flat', () => {
  beforeEach(reset);
  test('the list page reads its own videos from its address, on any tab', async () => {
    answer = () => ({ status: 200, body: { items: [item(1), item(2)] } });
    const a = { address: 'youtube:list/LL', tab: 'latest', connected: true, tick: 0, pages: 1, playlist: 'LL' };
    const l = await S.youtubePlaylistItems(a);
    expect(l.rows.map((r) => r.videoId)).toEqual([vid(1), vid(2)]); expect(hits[0].query).toEqual({ playlist_id: 'LL' });
    expect((await S.youtubePlaylistItems({ ...a, playlist: 'PLx9', address: 'youtube:list/LL' })).status).toBe('ready');
    expect((await S.youtubePlaylistItems({ ...a, address: 'youtube:video/' + ID })).status).toBe('idle');
    expect((await S.youtubePlaylistItems({ ...a, address: 'youtube:list/../x' })).status).toBe('idle');
    expect((await S.youtubePlaylistItems({ address: 'shows:', tab: 'playlists', connected: true, tick: 0, pages: 1, playlist: '../x' })).status).toBe('idle');
  });
  test('the subscriptions filter is local: it asks nothing and keeps order', async () => {
    answer = () => ({ status: 200, body: { items: [sub(1), sub(2), { ...sub(3), title: 'Another one' }] } });
    const all = await S.youtubeSubscriptions(listArgs('subscriptions')); expect(all.rows.length).toBe(3);
    const f = await S.youtubeSubscriptions({ ...listArgs('subscriptions'), filter: 'chan' });
    expect(f.rows.map((r) => r.title)).toEqual(['Channel 1', 'Channel 2']);
    expect((await S.youtubeSubscriptions({ ...listArgs('subscriptions'), filter: '  ANOTHER ' })).rows.map((r) => r.title)).toEqual(['Another one']);
    expect((await S.youtubeSubscriptions({ ...listArgs('subscriptions'), filter: 'zzz' })).status).toBe('empty');
    expect(hits.length).toBe(1);
  });
  test('the contract: playlists and channels open the list page flat; the filter is a field with its own state', () => {
    const m = src('members-shows.contract');
    expect(m).toContain('derive ytListId = pg.top.startsWith("youtube:list/") ? pg.top.slice(13) : ""');
    expect(m).toMatch(/state ytSubFilter = ""/); expect(m).toMatch(/action editYtSubFilter\(v: string\)\n\s+ytSubFilter = v/);
    expect(m).toContain('youtubeSubscriptions(pg.top, showsTab, ytStatus.state == "connected", ytAuthTick, ytSubsPages, ytSubFilter, ytAcctKey)');
    expect(sliceOf('ShowsSubscriptionsTab')).toMatch(/input[^\n]*value=ytSubFilter input=editYtSubFilter/);
    expect(sliceOf('ShowsPlaylistsTab')).toContain('YtListEntry('); expect(sliceOf('ShowsSubscriptionsTab')).toContain('YtListEntry(');
  });
});

describe('F7 recommendations are a ranking, not a call', () => {
  const row = (n: number, title: string, channel: string, published: string): Y.YtRow => ({ key: vid(n), id: '', title, detail: channel, address: `youtube:video/${vid(n)}`, playable: true, videoId: vid(n), channel, published, thumb: '' });
  const rows = [
    row(1, 'Gardening tips for spring', 'Green Thumb', '2026-12-19T00:00:00Z'),
    row(2, 'The budget fight, explained', 'The Daily Show', '2026-12-10T00:00:00Z'),
    row(3, 'Cooking pasta', 'Chef Joy', '2026-12-20T00:00:00Z'),
    row(4, 'Budget talks continue', 'News Hour', '2026-12-18T00:00:00Z'),
  ];
  test('a topic of the queue lifts the matching videos; recency orders the rest; stable', () => {
    const r = Y.recommend(rows, ['The Daily Show', 'budget fight'], 8);
    expect(r.map((x) => x.videoId)).toEqual([vid(2), vid(4), vid(3), vid(1)]);
    expect(Y.recommend(rows, ['The Daily Show', 'budget fight'], 8).map((x) => x.key)).toEqual(r.map((x) => x.key));
  });
  test('no topics is plain recency; a bound is kept; a row is never twice; nothing in is nothing out', () => {
    expect(Y.recommend(rows, [], 8).map((x) => x.videoId)).toEqual([vid(3), vid(1), vid(4), vid(2)]);
    expect(Y.recommend(rows, [], 2).length).toBe(2);
    expect(Y.recommend([...rows, rows[0]], [], 20).length).toBe(4);
    expect(Y.recommend([], ['x'], 8)).toEqual([]);
    expect(Y.recommend(rows.map((r) => ({ ...r, playable: false })), [], 8)).toEqual([]);
  });
  test('the source is pure: no route, no fetch', () => {
    const f = Y.recommend.toString();
    expect(f).not.toMatch(/call\(|fetch|authedJSON/);
    expect(src('members-shows.contract')).toMatch(/resource ytRecommended = youtubeRecommended\(ytLatest, ytTopics\) as shape ShowsYtList else empty\(\)/);
  });
});

describe('F8 F9 the strip, the rows and the video page', () => {
  test('connected: one line with Refresh and Disconnect; no paragraph about dates or promises', () => {
    const a = sliceOf('ShowsYouTubeAccount');
    const i = a.indexOf('if ytStatus.state == "connected"'); const block = a.slice(i, a.indexOf('if ytStatus.state == "not_configured"'));
    expect(block).toContain('testId="shows-yt-connected"'); expect(block).toContain('`Connected: ${ytStatus.channelTitle}`'); expect(block).toContain('testId="shows-yt-refresh"'); expect(block).toContain('testId="shows-yt-disconnect"');
    expect(block).not.toMatch(/LineRow|Since |Kept until|Read-only: Choir/);
    expect(block.split('\n').filter((l) => /^\s+row /.test(l)).length).toBe(1);               // one row holds all three
    for (const st of ['not_configured', 'disconnected', 'revoked', 'expired']) expect(a, st).toContain(`"${st}"`);
  });
  test('a video row: the whole row plays in Autoradio, the + queues it, with a safe thumbnail', () => {
    const r = sliceOf('YtVideoRow');
    expect(r).toContain('press=ytPlayVideo(videoId, title, channel, 0, published)'); expect(r).toContain('testId=`shows-yt-video-${rowKey}`');
    expect(r).toContain('press=ytQueueVideo(videoId, title, channel, published)'); expect(r).toContain('aria-label=`Queue ${title}`'); expect(r).toContain('testId=`shows-yt-queue-${rowKey}`');
    expect(r).toContain('YtThumb('); expect(r).toMatch(/if playable == false/);
    const th = sliceOf('YtThumb'); expect(th).toContain('width=64'); expect(th).toContain('height=40'); expect(th).toMatch(/if src != ""/); expect(th).toContain('object-fit="cover"');
  });
  test('Queue all: up to 15 playable videos', () => {
    const m = src('members-shows.contract');
    expect(m).toContain('derive ytQueueable = ytItems.rows.filter(r => r.playable).slice(0, 15)');
    expect(m).toMatch(/action ytQueueAll\n[\s\S]*?send ytPlayAck = radioQueueVideos\(ytQueueable\.map\(r => r\.videoId\)\.join\(","\), ytQueueable\.map\(r => r\.title\)\.join\("\\u001F"\), ytQueueable\.map\(r => r\.channel\)\.join\("\\u001F"\), ytQueueable\.map\(r => r\.published\)\.join\("\\u001F"\)\)/);
    expect(src('app.ts')).toMatch(/radioQueueVideos/);
    expect(src('radio-bridge.ts')).toMatch(/export async function radioQueueVideos/);
  });
  test('the video page: Play in Autoradio and Queue beside the one official iframe', () => {
    const p = sliceOf('YouTubeVideoPage');
    expect(p).toContain('testId="youtube-play-radio"'); expect(p).toContain('Play in Autoradio'); expect(p).toContain('testId="youtube-queue"'); expect(p).toContain('press=ytPlayVideo(ytVideo.videoId, title, "YouTube", ytVideo.startSec, "")'); expect(p).toContain('press=ytQueueVideo(ytVideo.videoId, title, "YouTube", "")');
    expect(p).toMatch(/iframe src=ytVideo\.embedUrl title="YouTube video player" width="100%" height=240 testId="youtube-player" hatch="youtube"/);
    expect(podcasts.split('\n').filter((l) => !l.trim().startsWith('//') && /\bhatch="/.test(l)).length).toBe(1);
  });
  test('the actions: play and queue send one account-gated ack, a play opens the radio stage, a queue stays on Shows with a note', () => {
    const m = src('members-shows.contract');
    expect(m).toMatch(/mutation ytPlayAck as shape ShowsPlayAck then afterYtPlay/);
    expect(m).toContain('derive ytPlayFresh = ytPlayEpoch == ytAccountEpoch');
    expect(m).toMatch(/action ytPlayVideo\(videoId: string, title: string, channel: string, startSec: number, published: string\)\n[\s\S]*?send ytPlayAck = radioPlayVideo\("now", videoId, title, channel, startSec, published\)/);
    expect(m).toMatch(/action ytQueueVideo\(videoId: string, title: string, channel: string, published: string\)\n[\s\S]*?send ytPlayAck = radioPlayVideo\("queued", videoId, title, channel, 0, published\)/);
    expect(m).toMatch(/action afterYtPlay\n\s+if ytPlayFresh and ytPlayStatus == "ok"\n\s+openPage\("radio:", "Autoradio"\)/);
    expect(m).toContain('derive ytPlayNote'); expect(sliceOf('ShowsYouTubeTab')).toContain('ytPlayNote');
  });
});

describe('F10 the account\'s state is the account\'s', () => {
  beforeEach(reset);
  test('forget empties latest and search; a read in flight at sign-out is dropped', async () => {
    answer = () => ({ status: 200, body: { items: [lat(1)] } });
    await S.youtubeLatest(latestArgs()); await S.youtubeSearch(searchArgs('x')); expect(hits.length).toBe(2);
    S.forget(); live();
    await S.youtubeLatest(latestArgs()); await S.youtubeSearch(searchArgs('x')); expect(hits.length).toBe(4);       // nothing of the old account was kept
    let release!: () => void; const gate = new Promise<void>((r) => { release = r; });
    answer = async () => { await gate; return { status: 200, body: { items: [lat(2)] } }; };
    const pending = S.youtubeSearch(searchArgs('y')); await new Promise((r) => setTimeout(r, 5)); nextGeneration(); release();
    expect((await pending).status).toBe('idle');
  });
  test('the contract names every new state to clear on sign-out and on a new account', () => {
    const acct = src('account.contract');
    for (const action of ['action signOut', 'action finishAuth']) {
      const start = acct.indexOf(action), next = acct.indexOf('\n  action ', start + 10), body = acct.slice(start, next === -1 ? undefined : next);
      for (const reset of ['ytLink = ""', 'ytSearchTerm = ""', 'ytSearchPages = 1', 'ytSubFilter = ""', 'ytLatestTick = 0', 'ytPlayNoteFor = ""']) expect(body, action + reset).toContain(reset);
    }
  });
});

// Single-tap playback, failure list: A1 opening a video (or a video going on air) needs a second tap inside the player: the address asks for autoplay and the web view lets media start by itself.
// A2 the way to Picture in Picture is not said, or is drawn over the player: one line below the frame, on iOS only.
describe('A1 A2 single-tap playback', () => {
  test('A1 the player address autoplays and allows full screen; autoplay can be left off', () => {
    expect(Y.embedUrl(ID)).toContain('&fs=1&autoplay=1&');
    expect(Y.embedUrl(ID, 0, false)).toContain('&fs=1&autoplay=0&');
  });
  test('A1 the web view starts media without a second tap', () => {
    expect(src('modules/apple/YouTubeEmbedModule.swift')).toContain('cfg.mediaTypesRequiringUserActionForPlayback = []');
  });
  test('A2 one hint under each player, iOS only, never over it', () => {
    for (const [file, id] of [['radio.contract', 'radio-youtube-pip-hint'], ['podcasts.contract', 'youtube-pip-hint']] as const) {
      const t = src(file), at = t.indexOf(`testId="${id}"`);
      expect(at).toBeGreaterThan(t.indexOf('iframe src='));
      expect(t.slice(t.lastIndexOf('\n', t.lastIndexOf('\n', at) - 1), at)).toContain('if simplexOn');
      expect(t.slice(t.lastIndexOf('\n', at), at)).not.toMatch(/position=|z-index/);
    }
  });
});
