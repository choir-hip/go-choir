// The web address and the open pages (web-route.ts, applied by pages.ts). Failure list:
//  W1 an address is read from the path, `?page=` or `#/p/...`; the desk root, unknown kinds, kinds with no page and malformed addresses name nothing.
//  W2 a short address opens its page: /p/paper is the Paper front, /p/mailbox the inbox, /p/settings the root, /p/file the root folder.
//  W3 a launch at /p/choir-desk lands on the desk over the radio; at / (or an unknown address) on the radio; a reload of the set after sign-out does not read it again.
//  W4 the page in front is written with replaceState: / for the radio and for pages with no address; other query words are kept, a `#/` hash dropped;
//     the path form only after a launch on a path (the server answers it), else `?page=`, and either form reads back as the same page.
//  W5 popstate (Back, Forward, a hand edit) brings the named page forward, and / the radio; it is announced once, under the open-page file the
//     open-page source reads on every web ask (so the runtime watches it).
//  W7 a launch that named a page is not covered by the first-run offer.
//  W6 with no bridge (native, Bun) or an origin that is not http(s), nothing is read or written; a refused replaceState is not thrown.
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
let announced: string[] = [];
let pop: () => void = () => {};
type Loc = { protocol: string; pathname: string; search: string; hash: string };
function visit(href: string): Loc {
  const loc: Loc = { protocol: '', pathname: '', search: '', hash: '' };
  const go = (next: string): void => { const u = new URL(next, href); loc.protocol = u.protocol; loc.pathname = u.pathname; loc.search = u.search; loc.hash = u.hash; };
  go(href);
  const host = new URL(href).host;
  g.choirWeb = {
    href: () => `${loc.protocol}//${host}${loc.pathname}${loc.search}${loc.hash}`,
    replace: (url: string) => { written.push(url); go(url); },
    onPop: (listener: () => void) => { pop = listener; },
  };
  return loc;
}

beforeEach(() => {
  files.clear(); P.forget(); resetSeam(); resetWebRoute(); written = []; announced = []; pop = () => {};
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
