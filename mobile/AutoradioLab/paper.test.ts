// The paper page's data module under bun test: `paperFront` with a canned server and a fake storage.
// Failure list, written before the code (each line has a test below; V1 to V10 and layout 1 to 10 are the Swift lists this replaced):
//  F1 the real front answer (fixtures/paper/front-live-2026-11-18.json, captured from choir.news) becomes a ready page: the newest 60, once each, the
//     live sections in house order with counts from the whole list, the request public and exact (limit=100, no credentials).
//  F2 an empty front is "empty" with its own line, the sections still there.     F3 a server error is "error" with a plain line, never an empty page of nothing.
//  F4 a server error with a saved list is "offline" and shows the saved list.    F5 a malformed body (not JSON, not the object) is an error, never a throw.
//  F6 a story without title or route is dropped; nanosecond timestamps parse.    F7 one ask per list: a view switch asks nothing, a pull to refresh asks again.
//  F8 a category asks `?section=` and uses that list; when it fails the front list is filtered.
//  F9 ordering: higher weight first, ties by newer then route; input order does not matter; opinion never leads.
//  F10 My edition: no picks, picks matching nothing, category pick, subtopic whole words, plural/synonym, more picks first (V1 to V3, V5, V8, V9).
//  F11 a pair that does not fit degrades to a stack narrow and sits side by side wide.  F12 the saved list is written only for the front list.
//  F13 the paper not on top (`focus` away: the radio's page at launch) asks nothing: the held list answers at once (an empty page with none), and the paper coming on top asks the server.
import { beforeEach, describe, expect, test } from 'bun:test';
import { paperFront, forget, composeFront, CACHE_FILE, type PaperArgs, type PaperFront } from './paper.ts';
import { parseDate, parseList, parseStory, buildMine, sections, parseLiveSections, HOUSE } from './paper-model.ts';
import { ORIGIN } from './api.ts';
import { compose, approxMeasurer } from './paper-layout.ts';
import real from '../fixtures/paper/front-live-2026-11-18.json';
import dayBig from '../fixtures/paper/day-big.json';
import dayEven from '../fixtures/paper/day-even.json';
import dayThin from '../fixtures/paper/day-thin.json';

const args = (o: Partial<PaperArgs> = {}): PaperArgs => ({ view: 'front', width: 393, tick: 0, focus: 'paper', picks: '', ...o });
const NOW = Date.parse('2026-11-18T13:00:00Z');

type Call = { url: string; init?: RequestInit };
let calls: Call[] = [];
let handler: (url: URL) => Response;
const files = new Map<string, Uint8Array>();
const storage = {
  fs: {
    readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('no'), { code: 'ENOENT' }); return b; },
    atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); },
  },
} as never;

const json = (body: unknown, status = 200, headers: Record<string, string> = { date: new Date(NOW).toUTCString() }): Response =>
  new Response(typeof body === 'string' ? body : JSON.stringify(body), { status, headers });

beforeEach(() => {
  forget(); calls = []; files.clear();
  handler = () => json(real);
  globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    calls.push({ url: String(input), init });
    return handler(new URL(String(input)));
  }) as typeof fetch;
});

const st = (route: string, title: string, o: Record<string, unknown> = {}) => ({ title, route: { bare: route }, section: 'world', sections: ['world'], importance: 5, ...o });
const body = (stories: unknown[], live: unknown = HOUSE) => ({ stories, sections: live });
const routesOf = (f: PaperFront) => f.bands.flatMap((b) => b.items.map((i) => i.route));

describe('F1 the real front answer', () => {
  test('becomes a ready page, public and exact', async () => {
    const f = await paperFront(args(), storage);
    expect(calls.length).toBe(1);
    expect(calls[0].url).toBe('https://choir.news/api/platform/publications/front?limit=100');
    expect(JSON.stringify(calls[0].init)).not.toMatch(/authorization|cookie/i);
    expect(f.status).toBe('ready');
    expect(f.viewId).toBe('front'); expect(f.viewLabel).toBe('Front page');
    expect(f.count).toBe(60);
    expect(f.routes.length).toBe(new Set(f.routes).size);
    expect(f.routes).toEqual(routesOf(f));
    expect(f.routes.length).toBe(f.titles.length);
    expect(f.sections.map((s) => s.id)).toEqual(['world', 'us', 'politics', 'business', 'tech_ai', 'science', 'health', 'climate', 'culture', 'sports']);
    const all = parseList(real);
    expect(f.sections.find((s) => s.id === 'world')!.count).toBe(all.filter((s) => s.section === 'world' || s.sections.includes('world')).length);
    expect(f.dateLine).toMatch(/^(Tue 17|Wed 18|Thu 19) Nov$/);       // the reader's local date: a day either side of the fixture's UTC day
    expect(f.updated).toMatch(/^Updated /);
    expect(f.bands[0].items[0].size).toBeGreaterThan(0);
  });
});

describe('F2 to F5 the page when the list is empty or the server fails', () => {
  test('F2 an empty front', async () => {
    handler = () => json(body([]));
    const f = await paperFront(args(), storage);
    expect(f.status).toBe('empty'); expect(f.message).toBe('Nothing on the front page yet.');
    expect(f.sections.length).toBe(10); expect(f.bands).toEqual([]);
    expect(files.size).toBe(0);
  });
  test('F3 a server error is an error with a plain line', async () => {
    handler = () => json({ error: 'failed to list stories' }, 500);
    const f = await paperFront(args(), storage);
    expect(f.status).toBe('error');   // the page shows its Try again button for "error", not for "empty"
    expect(f.message).toBe('Could not reach choir.news. Pull to try again.');
    expect(f.message).not.toMatch(/loading/i);
    expect(f.count).toBe(0);
  });
  test('F3 a transport failure is the same', async () => {
    globalThis.fetch = (async () => { throw new TypeError('offline'); }) as typeof fetch;
    const f = await paperFront(args(), storage);
    expect(f.message).toBe('Could not reach choir.news. Pull to try again.');
    expect(f.bands).toEqual([]);
  });
  test('F4 a server error with a saved list is offline and shows it', async () => {
    await paperFront(args(), storage);
    expect(files.has(CACHE_FILE)).toBe(true);
    forget();
    handler = () => json('', 503);
    const f = await paperFront(args(), storage);
    expect(f.status).toBe('offline'); expect(f.message).toBe('Offline. Showing the last front page.');
    expect(f.count).toBe(60);
  });
  test('F5 malformed bodies', async () => {
    for (const b of ['not json', '[1,2]', '{"stories":"x"}', '']) {
      forget(); handler = () => json(b);
      const f = await paperFront(args(), storage);
      expect(f.message).toBe('Could not reach choir.news. Pull to try again.');
      expect(f.bands).toEqual([]);
    }
  });
  test('F5 a corrupt saved list is ignored', async () => {
    files.set(CACHE_FILE, new TextEncoder().encode('{nope'));
    handler = () => json('', 500);
    const f = await paperFront(args(), storage);
    expect(f.message).toBe('Could not reach choir.news. Pull to try again.');
  });
});

describe('F6 parsing', () => {
  test('drops a story without title or route; reads nanoseconds and the route as string', () => {
    expect(parseStory({ title: '', route: { bare: 'r' } })).toBeNull();
    expect(parseStory({ title: 'T' })).toBeNull();
    expect(parseStory({ title: 'T', route: 'plain' })!.route).toBe('plain');
    expect(parseDate('2026-11-18T12:19:13.769525189Z')).toBe(Date.parse('2026-11-18T12:19:13.769Z'));
    expect(parseDate('2026-11-18T12:19:13+01:00')).toBe(Date.parse('2026-11-18T11:19:13Z'));
    expect(parseDate('yesterday')).toBeNull();
    const s = parseStory({ title: 'T', route: { bare: 'r' }, entities: [{ id: 'a', label: 'A' }, { id: '', label: '' }], sections: ['world', '', 3], source_count: 27, version_count: 22, prominence: 0.7, promo: true })!;
    expect(s.entities).toEqual([{ id: 'a', label: 'A' }]); expect(s.sections).toEqual(['world']); expect(s.sources).toBe(27); expect(s.prominence).toBe(0.7); expect(s.promo).toBe(true);
    expect(parseStory({ title: 'T', route: { bare: 'r' } })!.versions).toBe(1);
    expect(parseStory({ title: 'a', dek: 'Abu Dhabi . The Kremlin earlier: .', route: 'r' })!.dek).toBe('Abu Dhabi. The Kremlin earlier:');
  });
  test('live sections: unique, ordered, labelled', () => {
    expect(parseLiveSections({ sections: [{ id: 'us', label: 'U.S.' }, { id: 'us', label: 'dup' }, { id: '' }, { label: 'x' }, { id: 'tech_ai' }] }))
      .toEqual([{ id: 'us', label: 'U.S.' }, { id: 'tech_ai', label: 'Technology' }]);
  });
});

describe('F7 one ask per list', () => {
  test('a view switch asks nothing; a pull to refresh asks again', async () => {
    await paperFront(args(), storage);
    await paperFront(args({ view: 'mine', focus: 'article' }), storage);
    await paperFront(args({ width: 430 }), storage);
    expect(calls.length).toBe(1);
    await paperFront(args({ tick: 1 }), storage);
    expect(calls.length).toBe(2);
  });
});

describe('F8 categories', () => {
  test('asks ?section= and uses that list', async () => {
    handler = (u) => json(u.searchParams.get('section') === 'sports'
      ? body([st('sp1', 'Sports story one today', { section: 'sports', sections: ['sports'] }), st('sp2', 'Sports story two today', { section: 'sports', sections: ['sports'] })])
      : body([st('w1', 'A world story today')]));
    const f = await paperFront(args({ view: 'sports' }), storage);
    expect(calls.map((c) => new URL(c.url).search)).toEqual(['?limit=100', '?limit=100&section=sports']);
    expect(f.viewId).toBe('sports'); expect(f.sectionLabel).toBe('Sports'); expect(f.count).toBe(2);
    expect(f.routes.sort()).toEqual(['sp1', 'sp2']);
    expect(files.size).toBe(1);                                     // F12 only the front list is saved
    expect(new TextDecoder().decode(files.get(CACHE_FILE)!)).toContain('A world story today');
  });
  test('a category that cannot be asked filters the front list', async () => {
    handler = (u) => (u.searchParams.get('section') ? json({ error: 'invalid section' }, 400) : json(body([
      st('a', 'World one today'), st('b', 'Also sports story', { section: 'world', sections: ['world', 'sports'] })])));
    const f = await paperFront(args({ view: 'sports' }), storage);
    expect(f.routes).toEqual(['b']);
  });
  test('V5/V6/V7: a page of one, a friendly empty category, an unknown id, a slug', () => {
    const live = HOUSE;
    const one = composeFront(parseList(body([st('a', 'World one'), st('b', 'The only sports story', { section: 'sports', sections: ['sports'] })])),
      { view: 'sports', picks: [], category: null, live, width: 393, now: NOW, status: 'ready', message: '' });
    expect(one.routes).toEqual(['b']);
    const none = composeFront(parseList(body([st('a', 'World one')])), { view: 'climate', picks: [], category: null, live, width: 393, now: NOW, status: 'ready', message: '' });
    expect(none.status).toBe('empty'); expect(none.message).toBe('Nothing in Climate yet.');
    const odd = composeFront(parseList(body([st('a', 'World one')])), { view: 'no_such_section', picks: [], category: null, live, width: 393, now: NOW, status: 'ready', message: '' });
    expect(odd.viewId).toBe('no_such_section'); expect(odd.viewLabel).toBe('No such section'); expect(odd.count).toBe(0);
    const slug = composeFront(parseList(body([st('a', 'Tech one', { section: 'tech_ai', sections: ['tech_ai'] })])), { view: 'tech-ai', picks: [], category: null, live, width: 393, now: NOW, status: 'ready', message: '' });
    expect(slug.viewId).toBe('tech_ai'); expect(slug.count).toBe(1);
  });
  test('the switcher does not change with the view', async () => {
    const a = await paperFront(args(), storage), b = await paperFront(args({ view: 'sports' }), storage), c = await paperFront(args({ view: 'mine', picks: 'AI' }), storage);
    expect(b.sections).toEqual(a.sections); expect(c.sections).toEqual(a.sections);
  });
  test('without a live list the switcher comes from the stories in house order', () => {
    const s = parseList(body([st('a', 'A', { section: 'Sports' }), st('b', 'B', { section: 'Politics' }), st('c', 'C', { section: 'Zoology' }), st('d', 'D', { section: 'World' })]));
    expect(sections([], s).map((x) => x.label)).toEqual(['World', 'Politics', 'Sports', 'Zoology']);
    expect(sections([], s).map((x) => x.id)).toEqual(['world', 'politics', 'sports', 'zoology']);
  });
});

describe('F9 ordering', () => {
  const comp = (xs: unknown[], width = 393) => compose(parseList(body(xs)), width, NOW);
  test('the front page shows the newest 60 only', async () => {
    handler = () => json(body(Array.from({ length: 90 }, (_, i) => st(`s${i}`, `Story number ${i} of the day`))));
    expect((await paperFront(args(), storage)).count).toBe(60);
  });
  test('input order does not matter; each story once; none invented', () => {
    for (const d of [dayBig, dayEven, dayThin]) {
      const s = parseList(d);
      const a = compose(s, 393, NOW), b = compose([...s].reverse(), 393, NOW);
      expect(a).toEqual(b);
      const r = a.flatMap((x) => x.items.map((i) => i.route));
      expect(r.length).toBe(new Set(r).size);
      expect(r.every((x) => s.some((y) => y.route === x))).toBe(true);
    }
    const dup = comp([st('a', 'A story'), st('a', 'A story again')]);
    expect(dup.flatMap((b) => b.items.map((i) => i.route))).toEqual(['a']);
  });
  test('prominence leads when half the list is scored; otherwise fresh news beats old importance and source count', () => {
    const b = comp([st('x', 'Low', { prominence: 0.2, updated_at: '2026-11-18T12:00:00Z' }), st('y', 'High', { prominence: 0.8, source_count: 12, updated_at: '2026-11-18T12:00:00Z' })]);
    expect(b[0].items[0].route).toBe('y');
    const fresh = comp([
      st('old-rich', 'Old rich', { importance: 10, source_count: 126, updated_at: '2026-11-16T12:00:00Z' }),
      st('new', 'New today', { importance: 1, source_count: 1, updated_at: '2026-11-18T12:00:00Z' }),
    ]);
    expect(fresh[0].items[0].route).toBe('new');
    const t = comp([st('b', 'Same', { updated_at: '2026-11-18T10:00:00Z' }), st('a', 'Same', { updated_at: '2026-11-18T10:00:00Z' }), st('c', 'Same', { updated_at: '2026-11-18T12:00:00Z' })]);
    expect(t.flatMap((x) => x.items.map((i) => i.route))[0]).toBe('c');
  });
  test('empty, one and two stories', () => {
    expect(comp([])).toEqual([]);
    expect(comp([st('a', 'Only story')]).map((b) => b.module)).toEqual(['lead']);
    expect(comp([st('a', 'First story here'), st('b', 'Second story here')]).flatMap((b) => b.items.map((i) => i.route)).sort()).toEqual(['a', 'b']);
  });
  test('opinion never leads; defaults hold', () => {
    const b = comp([st('o', 'A column', { section: 'Opinion', importance: 10, source_count: 30, kind: 'opinion' }), st('n', 'A news story', { section: '' })]);
    expect(b[0].items[0].route).toBe('n'); expect(b[0].items[0].section).toBe('News'); expect(b[b.length - 1].module).toBe('opinion');
  });
  test('a headline too long for any step is clamped at the smallest', () => {
    const it = comp([st('a', 'word '.repeat(80).trim())])[0].items[0];
    expect(it.size).toBe(27); expect(it.lines).toBeLessThanOrEqual(5);
  });
  test('width zero never divides by zero', () => { expect(comp([st('a', 'Story'), st('b', 'Story two')], 0).length).toBeGreaterThan(0); });
});

describe('F11 compositions', () => {
  test('the three sample days compose differently from one document', () => {
    const c = (d: unknown) => composeFront(parseList(d), { view: 'front', picks: [], category: null, live: parseLiveSections(d), width: 393, now: null, status: 'ready', message: '' });
    const big = c(dayBig);
    expect(big.composition.startsWith('colead+cluster+pair(stack)+briefs+river')).toBe(true);
    expect(big.composition.endsWith('opinion')).toBe(true);
    expect(big.bands[0].items[0].route).toBe('sample-harbor-barrier'); expect(big.bands[0].items[0].size).toBe(27);
    const cluster = big.bands.find((b) => b.module === 'cluster')!;
    expect(cluster.label).toBe('Developing'); expect(cluster.items.length).toBe(3); expect(cluster.items.every((i) => i.indent)).toBe(true);
    expect(c(dayEven).composition).toBe('colead+pair+briefs+river+opinion');
    expect(c(dayThin).composition).toBe('pair+river');
  });
  test('a pair degrades narrow and sits side by side wide', () => {
    const s = parseList(dayBig);
    const pair = (w: number) => compose(s, w, Date.parse('2026-11-10T07:00:00Z')).find((b) => b.module === 'pair')!;
    expect(pair(393).side).toBe(false); expect(pair(900).side).toBe(true);
  });
  test('the measurer counts lines', () => {
    expect(approxMeasurer('', 17, 600, 300)).toBe(0);
    expect(approxMeasurer('one two', 17, 600, 300)).toBe(1);
    expect(approxMeasurer('word '.repeat(40), 34, 700, 300)).toBeGreaterThan(5);
  });
});

describe('F10 My edition', () => {
  const secs = sections(HOUSE, []);
  const S = (route: string, title: string, o: Record<string, unknown> = {}) => parseStory(st(route, title, o))!;
  const mine = (xs: ReturnType<typeof S>[], picks: string[]) => buildMine(xs, picks, secs);
  const page = (xs: unknown[], picks: string) => paperFront(args({ view: 'mine', picks }), storage);
  test('V1 no picks is the front page with a friendly line', async () => {
    handler = () => json(body(Array.from({ length: 8 }, (_, i) => st(`s${i}`, `Story number ${i} of the day`))));
    const f = await paperFront(args({ view: 'mine', picks: '' }), storage);
    expect(f.mineState).toBe('nopicks'); expect(f.mineFrom).toBe(''); expect(f.note).not.toBe(''); expect(f.status).toBe('ready'); expect(f.count).toBe(8);
    expect((await paperFront(args({ view: 'mine', picks: '  \n...' }), storage)).mineState).toBe('nopicks');
  });
  test('V2 picks that match nothing say so and show the front page', async () => {
    handler = () => json(body([st('a', 'Floods in Spain'), st('b', 'Elections in Peru')]));
    const f = await paperFront(args({ view: 'mine', picks: 'Chess openings' }), storage);
    expect(f.mineState).toBe('nomatch'); expect(f.mineFrom).toBe('Chess openings'); expect(f.note).toContain("Nothing in today's paper");
    expect(f.routes.sort()).toEqual(['a', 'b']);
  });
  test('a category pick takes secondary sections too', () => {
    const r = mine([S('a', 'A', { section: 'world', sections: ['world', 'sports'] }), S('b', 'B'), S('c', 'C', { section: 'business', sections: ['business'] })], ['Sports']);
    expect(r.stories.map((x) => x.route)).toEqual(['a']); expect(r.state).toBe('ready'); expect(r.from).toBe('Sports');
  });
  test('a subtopic matches whole words in title, dek and entities', () => {
    const r = mine([S('a', 'Chipmaker plans new fab', { section: 'business', dek: 'Demand for artificial intelligence hardware' }),
      S('b', 'Said nothing of note'), S('c', 'Regulators meet', { entities: [{ id: 'e', label: 'AI' }] }), S('d', 'Retail sales rise', { section: 'business' })], ['AI']);
    expect(r.stories.map((x) => x.route).sort()).toEqual(['a', 'c']);
  });
  test('V9 plurals, synonyms and one pick said twice', () => {
    const xs = [S('a', 'Election results due'), S('b', 'Voters head to polls')];
    expect(mine(xs, ['Elections']).stories.length).toBe(2); expect(mine(xs, ['election']).stories.length).toBe(2);
    const t = [S('x', 'Phone launch', { section: 'tech_ai', sections: ['tech_ai'] })];
    expect(mine(t, ['Tech', 'Technology']).from).toBe('Technology'); expect(mine(t, ['tech']).stories.length).toBe(1);
  });
  test('V3 odd phrases never throw and never match everything', () => {
    const xs = [S('a', 'Rangers win the derby'), S('b', 'New chess engine beats champions at endgame openings')];
    expect(mine(xs, ['chess openings']).stories.map((x) => x.route)).toEqual(['b']);
    expect(mine(xs, ['x']).state).toBe('nomatch');
    expect(mine(xs, ['\u{1F642} !!']).state).toBe('nopicks');
    expect(mine(xs, ['word '.repeat(80)]).state).toBe('nomatch');
    expect(mine(xs, ['the']).state).toBe('nomatch');
  });
  test('V8 more picks first; equal counts keep the front order', async () => {
    handler = () => json(body([st('a', 'Space agency picks new rocket', { section: 'science', sections: ['science'], importance: 9 }),
      st('b', 'Chip firm backs AI in space', { section: 'tech_ai', sections: ['tech_ai'], importance: 3 }),
      st('c', 'Space telescope sees galaxy', { section: 'science', sections: ['science'], importance: 6 }),
      st('d', 'Mayor opens a bridge', { section: 'us', sections: ['us'], importance: 10 })]));
    const f = await paperFront(args({ view: 'mine', picks: 'Technology\nAI\nSpace' }), storage);
    expect(f.routes).toEqual(['b', 'a', 'c']);
    expect(f.mineFrom).toBe('Technology, AI, Space');
  });
  test('V5 a route twice is listed once; the from line caps at five', () => {
    expect(mine([S('a', 'AI one'), S('a', 'AI one'), S('b', 'AI two')], ['AI']).stories.map((x) => x.route)).toEqual(['a', 'b']);
    expect(mine([S('a', 'AI one')], ['a1', 'b1', 'c1', 'd1', 'e1', 'f1', 'g1']).from).toBe('A1, B1, C1, D1, E1 and 2 more');
  });
  test('the real front with real picks is a selection', async () => {
    const f = await paperFront(args({ view: 'mine', picks: 'Technology\nAI\nSpace' }), storage);
    expect(f.mineState).toBe('ready'); expect(f.count).toBeGreaterThan(3); expect(f.count).toBeLessThan(100);
  });
});

describe('the grants', () => {
  test('app.ts grants the one origin and the one saved file the module uses', async () => {
    const app = await Bun.file(new URL('./app.ts', import.meta.url)).text();
    expect(app).toContain("export const ORIGIN = 'https://choir.news';");
    expect(app).toContain('net.fetch ${ORIGIN}');
    expect(app).toContain(`fs.read ${CACHE_FILE}`);
    expect(app).toContain(`fs.write ${CACHE_FILE}`);
    expect(ORIGIN).toBe('https://choir.news');
  });
});

describe('K18 G1 the Paper horizontal view axis', () => {
  const read = (f: string): string => require('node:fs').readFileSync(new URL(f, import.meta.url), 'utf8');
  test('members-paper maps the axis index to paperView and pickView routes through paperAxisJump', () => {
    const m = read('./members-paper.contract');
    expect(m).toContain('derive paperViewIds = ["front", "mine"].concat(pfront.sections.map(s => s.id))');
    expect(m).toContain('state paperAxis = 0');
    expect(m).toContain('action paperAxisJump(index: number)');
    expect(m).toContain('paperView = id == "" ? "front" : id');
    expect(m).toMatch(/action pickView\(v: string\)\n\s+let i = paperViewIds\.indexOf\(v\)\n\s+paperAxisJump\(/);
  });
  test('paper.contract renders a horizontal section strip over every view + AxisView over the view list, active pane scroll keeps refresh and bars, retired chip/segmented controls are gone', () => {
    const c = read('./paper.contract');
    expect(c).not.toContain('GzhelAxis');
    expect(c).toContain('scroll testId="paper-axis" overflow-x="auto" overflow-y="hidden"');
    expect(c).toContain('for v, vi in paperViewIds key=v');
    expect(c).toContain('press=paperAxisJump(vi) testId=`paper-axis-item-${v}`');
    expect(c).toContain('AxisView(testId="paper-axis-view"');
    expect(c).toContain('inset=0');
    expect(c).toContain('testId="paper-scroll"');
    expect(c).toContain('refresh=paperReload refreshing=paperLoading');
    expect(c).toContain('testId=`paper-section-${v}`');
    expect(c).toContain('Band(b=b)');
    expect(c).not.toContain('ViewChip'); expect(c).not.toContain('SegmentedTrack');
    expect(c).not.toContain('secOpen'); expect(c).not.toContain('toggleSections');
    expect(c).not.toContain('paper-views'); expect(c).not.toContain('paper-sections');
  });
});

describe('the paper masthead date is the reader\'s local date', () => {
  test('02:38 UTC on 20 Nov is Thu 19 Nov in New York (the date was UTC: Fri 20 in the evening in the Americas)', () => {
    // a child process with its own zone: the zone of this process is shared with every other test file
    const r = Bun.spawnSync(['bun', '-e', "import('./paper-model.ts').then((m) => console.log(m.dateLine(Date.UTC(2026, 10, 20, 2, 38))))"], { cwd: import.meta.dir, env: { ...process.env, TZ: 'America/New_York' } });
    expect(r.stdout.toString().trim()).toBe('Thu 19 Nov');
  });
});

describe('F13 the paper not on top asks nothing', () => {
  test('away: the held list, no request; on top: the server', async () => {
    const away = await paperFront(args({ focus: 'away' }), storage);
    expect(calls.length).toBe(0);
    expect(away.count).toBe(0);                                             // nothing held yet, and nothing asked
    await paperFront(args(), storage);                                      // the paper on top: asked, and the list kept on the phone
    expect(calls.length).toBe(1);
    forget();
    const held = await paperFront(args({ focus: 'away' }), storage);
    expect(calls.length).toBe(1);                                           // a new launch, the paper not on top: still no request
    expect(held.count).toBe(60); expect(held.status).toBe('ready');
    await paperFront(args({ focus: 'paper' }), storage);
    expect(calls.length).toBe(2);                                           // on top: the server is asked (the held list shows meanwhile)
  });
});

describe('F14 a story with artwork carries the image and its credit onto the page items', () => {
  const photo = { image_url: 'http://upload.wikimedia.org/harbor.jpg', image_alt: 'Harbor solar array',
    image_provenance: { rights: 'cc-by', creator: 'Jane Photo', license: 'CC BY 4.0', source_url: 'https://commons.wikimedia.org/wiki/File:Harbor.jpg', ai_generated: false } };
  const itemsOf = (f: PaperFront) => f.bands.flatMap((b) => b.items);
  test('a photo becomes https imageUrl, its alt and "Photo: creator · license"', async () => {
    handler = () => json(body([st('/pub/a', 'Harbor array opens', photo)]));
    const item = itemsOf(await paperFront(args(), storage))[0];
    expect(item.imageUrl).toBe('https://upload.wikimedia.org/harbor.jpg');
    expect(item.imageAlt).toBe('Harbor solar array');
    expect(item.imageCredit).toBe('Photo: Jane Photo · CC BY 4.0');
  });
  test('an AI illustration is disclosed as such', async () => {
    handler = () => json(body([st('/pub/a', 'Harbor array opens', { image_url: 'https://choir.news/api/platform/images/img-1/web', image_alt: 'Abstract', image_provenance: { rights: 'generated', ai_generated: true, disclosure: 'Illustration generated by AI' } })]));
    const item = itemsOf(await paperFront(args(), storage))[0];
    expect(item.imageUrl).toBe('https://choir.news/api/platform/images/img-1/web');
    expect(item.imageCredit).toBe('AI illustration');
  });
  test('a public-domain image with no named creator credits Wikimedia Commons', async () => {
    handler = () => json(body([st('/pub/a', 'Harbor array opens', { image_url: 'https://upload.wikimedia.org/a.jpg', image_provenance: { rights: 'cc0', license: 'Public domain', source_url: 'https://commons.wikimedia.org/wiki/File:A.jpg' } })]));
    const item = itemsOf(await paperFront(args(), storage))[0];
    expect(item.imageCredit).toBe('Photo: Wikimedia Commons · Public domain');
    expect(item.imageAlt).toBe('Harbor array opens');                       // no alt from the server: the headline reads for the picture
  });
  test('no image, a non-web address or a spaced address leaves the item without artwork (the card draws none)', async () => {
    handler = () => json(body([st('/pub/a', 'One'), st('/pub/b', 'Two', { image_url: 'file:///etc/passwd' }), st('/pub/c', 'Three', { image_url: 'https://x.example/a b.jpg' })]));
    for (const item of itemsOf(await paperFront(args(), storage))) {
      expect(item.imageUrl).toBe(''); expect(item.imageCredit).toBe('');
    }
  });
  test('an image with no stated provenance has no credit line', async () => {
    handler = () => json(body([st('/pub/a', 'One', { image_url: 'https://x.example/a.jpg' })]));
    const item = itemsOf(await paperFront(args(), storage))[0];
    expect(item.imageUrl).toBe('https://x.example/a.jpg'); expect(item.imageCredit).toBe('');
  });
  test('the paper contract draws the image only when the story has one, square-cornered, with the credit under it', () => {
    const c = require('node:fs').readFileSync(new URL('./paper.contract', import.meta.url), 'utf8') as string;
    expect(c).toContain('if art > 0 and s.imageUrl != ""');
    expect(c).toContain('image s.imageUrl width="100%" height=tall object-fit="cover" aria-label=s.imageAlt');
    expect(c).toContain('if s.imageCredit != ""');
    expect(c).toContain('Story(s=s, kicker=true, listen=true, art=200)');          // the lead
    expect(c).not.toMatch(/image s\.imageUrl[^\n]*border-radius/);
    const types = require('node:fs').readFileSync(new URL('./paper-types.contract', import.meta.url), 'utf8') as string;
    for (const f of ['imageUrl: string', 'imageAlt: string', 'imageCredit: string']) expect(types).toContain(f);
  });
});
