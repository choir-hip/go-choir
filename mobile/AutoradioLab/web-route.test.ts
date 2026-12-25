// The web address and the open pages (web-route.ts, applied by pages.ts). Failure list:
//  W1 an address is read from the path, `?page=` or `#/p/...`; the desk root, unknown kinds, kinds with no page and malformed addresses name nothing.
//  W2 a short address opens its page: /p/paper is the Paper front, /p/mailbox the inbox, /p/settings the root, /p/file the root folder.
//  W3 a launch at /p/choir-desk lands on the desk over the radio; at / (or an unknown address) on the radio; a reload of the set after sign-out does not read it again.
//  W4 the page in front is written to the address: / for the radio and for pages with no address; other query words are kept, a `#/` hash dropped;
//     the path form only after a launch on a path (the server answers it), else `?page=`, and either form reads back as the same page.
//  W5 popstate (Back, Forward, a hand edit) brings the named page forward, and / the radio; it is announced once, under the open-page file the
//     open-page source reads on every web ask (so the runtime watches it).
//  W7 a launch that named a page is not covered by the first-run offer.
//  W6 with no bridge (native, Bun) or an origin that is not http(s), nothing is read or written; a refused replaceState is not thrown.
//  W8 under a deployment base (the document's <base href>, /exact/) an address is read from below the base; /exact and /exact/ are the root; a path
//     outside the base names nothing; a base that is not a path on this origin is /.
//  W9 every address written stays under the base, never escaping to /.
//  W10 a change of page adds a history entry. The launch write, the same page in another form, the write after Back or Forward and the one after an
//     account wipe replace; asking for the set again writes nothing. A page with no readable address is written as the root.
//  W11 Back and Forward walk the pages: the named page comes forward without a new entry (Forward survives a Back), and nothing is written over the
//     address before it is applied.
import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import * as P from './pages.ts';
import { resetSeam } from './api.ts';
import { launchedOnAPage, launchRoute, resetWebRoute, ROUTE_TOPIC, routeFromLocation, showRoute, takePoppedRoute } from './web-route.ts';

const read = (f: string): string => readFileSync(new URL(f, import.meta.url), 'utf8');
const files = new Map<string, Uint8Array>();
const storage = {
  fs: {
    readFile: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return b; },
    atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); },
    rm: async (p: string) => { files.delete(p); },
  },
} as never;

const g = globalThis as { choirWeb?: unknown; exact?: unknown };
let written: string[] = [];
let kinds: string[] = [];                                                    // 'push' or 'replace', one per write
let announced: string[] = [];
let pop: () => void = () => {};
let entries: string[] = [];                                                  // the browser's history
let index = 0;
let back: () => void = () => {};
let forward: () => void = () => {};
type Loc = { protocol: string; pathname: string; search: string; hash: string };
function visit(href: string, base?: string): Loc {
  const loc: Loc = { protocol: '', pathname: '', search: '', hash: '' };
  const go = (next: string): void => { const u = new URL(next, href); loc.protocol = u.protocol; loc.pathname = u.pathname; loc.search = u.search; loc.hash = u.hash; };
  go(href);
  const host = new URL(href).host;
  const full = (): string => `${loc.protocol}//${host}${loc.pathname}${loc.search}${loc.hash}`;
  entries = [full()]; index = 0;
  const walk = (to: number): void => { if (to < 0 || to >= entries.length) return; index = to; go(entries[index]!); pop(); };
  back = () => walk(index - 1);
  forward = () => walk(index + 1);
  g.choirWeb = {
    href: full,
    base: base === undefined ? undefined : () => base,
    replace: (url: string) => { written.push(url); kinds.push('replace'); go(url); entries[index] = full(); },
    push: (url: string) => { written.push(url); kinds.push('push'); go(url); entries.splice(index + 1); entries.push(full()); index += 1; },
    onPop: (listener: () => void) => { pop = listener; },
  };
  return loc;
}

beforeEach(() => {
  files.clear(); P.forget(); resetSeam(); resetWebRoute(); written = []; kinds = []; announced = []; pop = () => {}; entries = []; index = 0;
  g.exact = { announceModule: (topic: string) => { announced.push(topic); } };
});
afterEach(() => { delete g.choirWeb; delete g.exact; resetWebRoute(); P.forget(); });

const at = (href: string): string | null => { const u = new URL(href, 'http://localhost:8080'); return routeFromLocation(u); };

describe('reading an address', () => {
  test('W1 path, query and hash; what names nothing', () => {
    for (const href of ['/p/choir-desk', '/p/choir-desk/', '/?page=choir-desk', '/?agent=1&page=/p/choir-desk', '/#/p/choir-desk']) expect(at(href)).toBe('choir-desk:');
    expect(at('/p/radio')).toBe('radio:');
    expect(at('/pub/texture/a-story')).toBe('pub:/pub/texture/a-story');
    for (const href of ['/', '/index.html', '/p/nothing', '/p/takes', '/p/reader', '/p/paper/%2e%2e', '/?page=nothing', '/#/p/%']) expect(at(href)).toBeNull();
  });
  test('W2 short addresses', () => {
    expect(at('/p/paper')).toBe('paper:front');
    expect(at('/p/mailbox')).toBe('mailbox:inbox');
    expect(at('/p/settings')).toBe('settings:root');
    expect(at('/p/file')).toBe('file:/');
  });
});

describe('the open pages follow the address', () => {
  test('W3 a launch at /p/choir-desk lands on the desk', async () => {
    visit('http://localhost:8080/p/choir-desk');
    const v = await P.pagesView(storage);
    expect(v.top).toBe('choir-desk:'); expect(v.topKind).toBe('choir-desk'); expect(v.topTitle).toBe('Choir Desk');
    expect(v.rows.map((r) => r.address)).toEqual(['choir-desk:', 'radio:']);
    P.forget(); files.clear();
    expect((await P.pagesView(storage)).top).toBe('radio:');                 // the launch address was read once
  });
  test('W3 /p/paper, and the fallback', async () => {
    visit('http://localhost:8080/p/paper');
    expect((await P.pagesView(storage)).top).toBe('paper:front');
    for (const href of ['http://localhost:8080/', 'http://localhost:8080/p/nothing']) {
      P.forget(); files.clear(); resetWebRoute(); visit(href);
      expect((await P.pagesView(storage)).top).toBe('radio:');
    }
  });
  test('W4 after a launch on a path, switching pages rewrites the path', async () => {
    const loc = visit('http://localhost:8080/p/choir-desk?agent=1');
    await P.pagesView(storage);
    expect(loc.pathname + loc.search).toBe('/p/choir-desk?agent=1');
    await P.pagesOpen(storage, 'paper:front', ''); expect(loc.pathname).toBe('/p/paper');
    await P.pagesFocus(storage, 'radio:'); expect(loc.pathname).toBe('/');
    await P.pagesOpen(storage, 'activity:', ''); expect(loc.pathname).toBe('/');
    await P.pagesOpen(storage, 'pub:/pub/texture/a', 'A'); expect(loc.pathname).toBe('/pub/texture/a');
    await P.pagesClose(storage, 'pub:/pub/texture/a'); expect(loc.pathname).toBe('/');
    expect(loc.search).toBe('?agent=1');
  });
  test('W4 after a launch at /, the page is in ?page= and reads back', async () => {
    const loc = visit('http://localhost:8080/?agent=1#/p/choir-desk');
    await P.pagesView(storage);
    expect(loc.pathname + loc.search + loc.hash).toBe('/?agent=1&page=choir-desk');
    for (const address of ['paper:front', 'pub:/pub/texture/a', 'file:/docs/a.md', 'settings:learned']) {
      await P.pagesOpen(storage, address, '');
      expect(loc.pathname).toBe('/');
      expect(routeFromLocation(loc)).toBe(address);
    }
    await P.pagesFocus(storage, 'radio:'); expect(loc.pathname + loc.search).toBe('/?agent=1');
  });
  test('W5 popstate brings the named page forward', async () => {
    const loc = visit('http://localhost:8080/');
    const read: string[] = [];
    const watching = { fs: { ...(storage as { fs: object }).fs, readFile: async (p: string) => { read.push(p); return (storage as any).fs.readFile(p); } } } as never;
    await P.pagesView(watching); await P.pagesView(watching);
    expect(read.filter((p) => p === P.PAGES_FILE).length).toBeGreaterThanOrEqual(2);
    expect(ROUTE_TOPIC).toBe(P.PAGES_FILE);
    loc.pathname = '/p/choir-desk'; pop();
    expect(announced).toEqual([ROUTE_TOPIC]);
    expect((await P.pagesView(watching)).top).toBe('choir-desk:');
    loc.pathname = '/'; loc.search = ''; pop();
    expect((await P.pagesView(watching)).top).toBe('radio:');
    expect(loc.pathname).toBe('/');
    loc.pathname = '/p/nothing'; pop();
    expect(announced.length).toBe(2);
    expect(takePoppedRoute()).toBeNull();
  });
});

describe('outside a web page', () => {
  test('W6 no bridge, a non-http origin and a refused write', async () => {
    delete g.choirWeb;
    expect(launchRoute()).toBeNull();
    showRoute('choir-desk:');
    expect((await P.pagesView(storage)).top).toBe('radio:');
    visit('exact://app/p/choir-desk');
    expect(launchRoute()).toBeNull();
    showRoute('paper:front'); expect(written).toEqual([]);
    visit('http://localhost:8080/');
    (g.choirWeb as { replace: () => void }).replace = () => { throw new Error('SecurityError'); };
    expect(() => showRoute('paper:front')).not.toThrow();
  });
  test('W7 the first-run offer does not cover a page the address asked for', () => {
    visit('http://localhost:8080/?page=choir-desk');
    expect(launchedOnAPage()).toBe(true);                                   // asked before the pages were read
    launchRoute(); expect(launchedOnAPage()).toBe(true);
    resetWebRoute(); visit('http://localhost:8080/p/radio'); launchRoute(); expect(launchedOnAPage()).toBe(false);
    expect(read('./onboarding.ts')).toContain('if (launchedOnAPage()) return;');
    expect(read('./app.json')).toContain('window.choirWeb=');
  });
});

describe('under a deployment base', () => {
  const under = (href: string): string | null => routeFromLocation(new URL(href, 'https://choir.news'), '/exact/');
  test('W8 addresses are read from below the base', () => {
    for (const href of ['/exact/p/choir-desk', '/exact/p/choir-desk/', '/exact/?page=choir-desk', '/exact/?page=/p/choir-desk', '/exact/#/p/choir-desk']) {
      expect(under(href)).toBe('choir-desk:');
    }
    expect(under('/exact/p/paper')).toBe('paper:front');
    expect(under('/exact/p/file/docs/a.md')).toBe('file:docs/a.md');
    expect(under('/exact/pub/texture/a-story/v2')).toBe('pub:/pub/texture/a-story/v2');
    for (const href of ['/exact', '/exact/', '/exact/index.html', '/p/paper', '/pub/texture/a-story', '/exactly/p/paper', '/exact/exact/p/paper']) {
      expect(under(href)).toBeNull();
    }
  });
  test('W8 a launch under the base lands on its page, and the offer sees it', async () => {
    visit('https://choir.news/exact/p/paper', '/exact/');
    expect(launchedOnAPage()).toBe(true);
    expect((await P.pagesView(storage)).top).toBe('paper:front');
    for (const href of ['https://choir.news/exact', 'https://choir.news/exact/', 'https://choir.news/exact/p/nothing']) {
      P.forget(); files.clear(); resetWebRoute(); visit(href, '/exact/');
      expect(launchedOnAPage()).toBe(false);
      expect((await P.pagesView(storage)).top).toBe('radio:');
    }
  });
  test('W8 the base the page reports: a generation folder is not part of it, anything else odd is /', async () => {
    for (const [base, path, next] of [
      ['/exact/.exact/gen/abc123/', '/exact/p/choir-desk', '/exact/p/paper'],
      ['/exact/index.html', '/exact/p/choir-desk', '/exact/p/paper'],
      ['//evil.example/', '/p/choir-desk', '/p/paper'],
      ['exact', '/p/choir-desk', '/p/paper'],
      ['', '/p/choir-desk', '/p/paper'],
    ] as const) {
      P.forget(); files.clear(); resetWebRoute();
      const loc = visit(`https://choir.news${path}`, base);
      expect((await P.pagesView(storage)).top).toBe('choir-desk:');
      await P.pagesOpen(storage, 'paper:front', '');
      expect(loc.pathname).toBe(next);
    }
  });
  test('W9 a path launch keeps every address under the base', async () => {
    const loc = visit('https://choir.news/exact/p/choir-desk?agent=1', '/exact/');
    await P.pagesView(storage);
    for (const [address, path] of [
      ['paper:front', '/exact/p/paper'], ['radio:', '/exact/'], ['pub:/pub/texture/a', '/exact/pub/texture/a'],
      ['activity:', '/exact/'], ['file:docs/a.md', '/exact/p/file/docs/a.md'],
    ] as const) {
      await P.pagesOpen(storage, address, '');
      expect(loc.pathname).toBe(path);
    }
    expect(loc.search).toBe('?agent=1');
    for (const url of written) expect(url.startsWith('/exact/')).toBe(true);
  });
  test('W9 a launch at the base writes ?page= there and reads it back', async () => {
    const loc = visit('https://choir.news/exact/', '/exact/');
    await P.pagesView(storage);
    for (const address of ['paper:front', 'pub:/pub/texture/a', 'settings:learned']) {
      await P.pagesOpen(storage, address, '');
      expect(loc.pathname).toBe('/exact/');
      expect(routeFromLocation(loc, '/exact/')).toBe(address);
    }
    await P.pagesFocus(storage, 'radio:');
    expect(loc.pathname + loc.search).toBe('/exact/');
    for (const url of written) expect(url.startsWith('/exact/')).toBe(true);
  });
});

describe('the browser history', () => {
  test('W10 a change of page pushes; the launch write and a re-ask do not', async () => {
    const loc = visit('https://choir.news/exact/#/p/choir-desk', '/exact/');
    await P.pagesView(storage);
    expect(kinds).toEqual(['replace']);
    await P.pagesView(storage); await P.pagesView(storage);
    expect(kinds).toEqual(['replace']);
    await P.pagesOpen(storage, 'paper:front', '');
    await P.pagesOpen(storage, 'paper:front', '');
    await P.pagesOpen(storage, 'mailbox:inbox', '');
    await P.pagesClose(storage, 'mailbox:inbox');
    expect(kinds).toEqual(['replace', 'push', 'push', 'push']);
    expect(entries.map((e) => e.slice('https://choir.news'.length))).toEqual([
      '/exact/?page=choir-desk', '/exact/?page=paper', '/exact/?page=mailbox', '/exact/?page=paper',
    ]);
    loc.hash = '#/p/nowhere';                                                // another form of the page in front
    await P.pagesView(storage);
    expect(kinds.at(-1)).toBe('replace');
    expect(entries.length).toBe(4);
  });
  test('W10 a page with no readable address is the root; a wipe replaces', async () => {
    const loc = visit('https://choir.news/exact/p/paper', '/exact/');
    await P.pagesView(storage);
    await P.pagesOpen(storage, 'reader:abc', '');
    expect(loc.pathname).toBe('/exact/');
    await P.pagesOpen(storage, 'settings:root', '');
    const depth = entries.length;
    await P.wipePages(storage);
    await P.pagesView(storage);
    expect(loc.pathname).toBe('/exact/');
    expect(kinds.at(-1)).toBe('replace');
    expect(entries.length).toBe(depth);
  });
  test('W11 Back and Forward walk the pages without new entries', async () => {
    const loc = visit('https://choir.news/exact/p/paper', '/exact/');
    await P.pagesView(storage);
    await P.pagesOpen(storage, 'mailbox:inbox', '');
    await P.pagesOpen(storage, 'settings:root', '');
    expect(entries.length).toBe(3);
    const writes = written.length;
    back();
    expect((await P.pagesView(storage)).top).toBe('mailbox:inbox');
    back();
    expect((await P.pagesView(storage)).top).toBe('paper:front');
    forward();
    expect((await P.pagesView(storage)).top).toBe('mailbox:inbox');
    forward();
    expect((await P.pagesView(storage)).top).toBe('settings:root');
    expect(written.length).toBe(writes);
    expect(entries.length).toBe(3);
    expect(loc.pathname).toBe('/exact/p/settings');
    back();
    await P.pagesView(storage);
    await P.pagesOpen(storage, 'choir-desk:', '');                           // a new page after Back drops what was ahead
    expect(kinds.at(-1)).toBe('push');
    expect(entries.map((e) => new URL(e).pathname)).toEqual(['/exact/p/paper', '/exact/p/mailbox', '/exact/p/choir-desk']);
  });
  test('W11 nothing writes over a popped address before it is applied', async () => {
    const loc = visit('https://choir.news/exact/p/paper', '/exact/');
    await P.pagesView(storage);
    await P.pagesOpen(storage, 'mailbox:inbox', '');
    back();
    await P.pagesPin(storage, 'mailbox:inbox');                              // another ask lands first
    expect(loc.pathname).toBe('/exact/p/paper');
    expect(entries.length).toBe(2);
    expect((await P.pagesView(storage)).top).toBe('paper:front');
    forward();
    expect((await P.pagesView(storage)).top).toBe('mailbox:inbox');
  });
  test('W11 Back to the root brings the radio', async () => {
    visit('https://choir.news/exact/', '/exact/');
    await P.pagesView(storage);
    await P.pagesOpen(storage, 'paper:front', '');
    back();
    expect((await P.pagesView(storage)).top).toBe('radio:');
    forward();
    expect((await P.pagesView(storage)).top).toBe('paper:front');
    expect(entries.length).toBe(2);
  });
});

describe('the bridge the page hands over', () => {
  test('app.json pushes, replaces, reports the base element and whether the machine is slow, and nothing else is read from the page', () => {
    const head = JSON.parse(read('./app.json')).host.web.head as { script?: { text: string } }[];
    const script = head.map((h) => h.script?.text ?? '').find((t) => t.startsWith('window.choirWeb='))!;
    const calls: unknown[][] = [];
    const window: { choirWeb?: { push: (u: string) => void; replace: (u: string) => void; base: () => string; slow: () => boolean } } = {};
    const history = { state: { exact: 1 }, pushState: (...a: unknown[]) => { calls.push(['push', ...a]); }, replaceState: (...a: unknown[]) => { calls.push(['replace', ...a]); } };
    let baseElement: object | null = {};
    let marked = false;
    const document = { documentElement: { hasAttribute: (k: string) => { expect(k).toBe('data-slow'); return marked; } }, querySelector: (q: string) => { expect(q).toBe('base[href]'); return baseElement; }, baseURI: 'https://choir.news/exact/' };
    new Function('window', 'location', 'history', 'document', 'addEventListener', script)(window, { href: 'x' }, history, document, () => {});
    window.choirWeb!.push('/exact/p/paper'); window.choirWeb!.replace('/exact/');
    expect(calls).toEqual([['push', null, '', '/exact/p/paper'], ['replace', { exact: 1 }, '', '/exact/']]);
    expect(window.choirWeb!.base()).toBe('/exact/');
    expect(window.choirWeb!.slow()).toBe(false); marked = true; expect(window.choirWeb!.slow()).toBe(true);
    // the page waits for an idle moment only where one press allows sound for the whole visit (Chromium says userAgentData; Safari and Firefox do not)
    for (const [navigator, waits] of [[{ userAgentData: {} }, true], [{}, false]] as const) {
      const asked: unknown[] = [], w: { choirWeb?: { idle: (f: () => void) => boolean } } = {};
      new Function('window', 'location', 'history', 'document', 'addEventListener', 'navigator', 'requestIdleCallback', script)(w, { href: 'x' }, history, document, () => {}, navigator, (f: () => void, o: unknown) => { asked.push(o); f(); return 7; });
      let ran = 0; expect(w.choirWeb!.idle(() => { ran += 1; })).toBe(waits);
      expect([ran, asked]).toEqual(waits ? [1, [{ timeout: 2000 }]] : [0, []]);
    }
    baseElement = null;                                                      // no <base>: the document's own address is not a base
    expect(window.choirWeb!.base()).toBe('/');
  });
});
