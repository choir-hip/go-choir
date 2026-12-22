// The address bar and the open pages, on Exact Web only (desk-layout.ts holds the codec). Exact hides `window`, `location`, `history` and `document`
// from app code on web, so the page hands over what is needed: app.json's `host.web.head` script sets `window.choirWeb` (`href`, `replace`, `push`,
// `base`, `onPop`), which app code reads through `globalThis`. Native hosts never read `host.web`, so there is no bridge there and every call here does
// nothing. pages.ts applies what is read: the page an address names at launch, and the page a Back, Forward or hand edit of the address names
// (`popstate`, announced to the runtime under the open-page file's name, which the open-page resource watches by reading it, so it is asked again).
// Failure list: web-route.test.ts.
//
// The app may be deployed below the origin's root (/exact/): the base is the document's <base href>, and every address is read from below it and
// written under it. Addresses read, in this order: `#/p/<kind>[/<rest>]` or `#/pub/texture/<slug>`, `?page=<kind>[/<rest>]` (or `?page=/p/...`), then
// the path below the base. A change of page adds a history entry; the launch write, another form of the same page and the write after Back or Forward
// replace. Other query parameters are kept (Exact's drive parameters among them). The radio, and a page with no readable address, is the base itself.
// Any other page is its path (`<base>p/<kind>`, `<base>pub/texture/<slug>`) only when the launch was on such a path, which shows that the server
// answers them; otherwise `<base>?page=<kind>`, which a reload can always load (Exact's dev server answers 404 to a path).

import { formatDeskURL, parseDeskURL } from './desk-layout.ts';

/** The topic a `popstate` announces: the open-page file's (pages.ts PAGES_FILE; an app file's topic is its path). */
export const ROUTE_TOPIC = 'app:/data/open-pages-shared.json';

type Loc = { protocol?: string; pathname?: string; search?: string; hash?: string };
export type WebBridge = { href: () => string; replace: (url: string) => void; push?: (url: string) => void; base?: () => string; onPop: (listener: () => void) => void };

function bridge(): WebBridge | null {
  try {
    const b = (globalThis as { choirWeb?: Partial<WebBridge> }).choirWeb;
    return b && typeof b.href === 'function' && typeof b.replace === 'function' && typeof b.onPop === 'function' ? (b as WebBridge) : null;
  } catch { return null; }
}

/** The page's address, or null: no bridge (native, Bun), or an origin that is not http(s). */
function where(): URL | null {
  try {
    const b = bridge();
    if (!b) return null;
    const url = new URL(b.href());
    return url.protocol === 'http:' || url.protocol === 'https:' ? url : null;
  } catch { return null; }
}

/** The path the app is deployed under, ending in '/'. The document's <base href> (Exact writes host.web.base there), without the generation folder
 * Exact's own server may add; '/' when the page reports none or something that is not a path on this origin. */
function basePath(): string {
  try {
    const reported = (bridge()?.base?.() ?? '/').replace(/\.exact\/.*$/, '');
    if (!reported.startsWith('/') || reported.startsWith('//')) return '/';
    return reported.slice(0, reported.lastIndexOf('/') + 1);
  } catch { return '/'; }
}

/** A pathname as a path from '/' below the base, or null outside it. */
function below(pathname: string, base: string): string | null {
  if (base === '/') return pathname;
  if (`${pathname}/` === base) return '/';
  return pathname.startsWith(base) ? pathname.slice(base.length - 1) : null;
}

/** True on Exact Web (and nowhere else). */
export const onWeb = (): boolean => where() !== null;

/** The short address a page kind's URL stands for, where the kind alone is not a page. */
const ALIASES: Record<string, string> = { 'paper:': 'paper:front', 'mailbox:': 'mailbox:inbox', 'settings:': 'settings:root', 'file:': 'file:/' };
const SHORT: Record<string, string> = { 'radio:': '/', 'paper:front': '/p/paper', 'mailbox:inbox': '/p/mailbox', 'settings:root': '/p/settings', 'file:/': '/p/file' };
/** Kinds the codec knows that have no page of their own (yet). */
const NO_PAGE = new Set(['takes:', 'reader:']);

function fromPath(path: string): string | null {
  const route = parseDeskURL(path);
  if (route.kind !== 'window' && route.kind !== 'story') return null;
  if (NO_PAGE.has(route.address.slice(0, route.address.indexOf(':') + 1))) return null;
  return ALIASES[route.address] ?? route.address;
}

/** The page an address names, or null: the desk root, an unknown kind, a malformed address or a path outside the base. */
export function routeFromLocation(loc: Loc, base = '/'): string | null {
  const hash = loc.hash ?? '';
  if (hash.startsWith('#/p/') || hash.startsWith('#/pub/')) return fromPath(hash.slice(1));
  let page: string | null = null;
  try { page = new URLSearchParams(loc.search ?? '').get('page'); } catch { page = null; }
  if (page) return fromPath(page.startsWith('/') ? page : `/p/${page}`);
  const path = below(loc.pathname ?? '/', base);
  return path === null ? null : fromPath(path);
}

const isRoot = (loc: Loc, base: string): boolean => {
  const path = below(loc.pathname ?? '', base);
  return (path === '/' || path === '') && !(loc.hash ?? '').startsWith('#/') && !/[?&]page=/.test(loc.search ?? '');
};

let launched = false;
let paths = false;
let named = false;
let popped: string | null = null;
/** The page the address was last made to name; null when the next write is not a navigation (the launch, after Back or Forward, after a wipe). */
let shown: string | null = null;

/** The page the launch address names, answered once per launch: a later reload of the open-page set (after a sign-out) does not read it again. */
export function launchRoute(): string | null {
  const at = where();
  if (!at || launched) return null;
  launched = true;
  paths = /^\/(p|pub)\//.test(below(at.pathname, basePath()) ?? '');
  try {
    bridge()?.onPop(() => {
      const now = where();
      if (!now) return;
      const base = basePath();
      shown = null;                                                          // the browser moved: what is written next is not a new entry
      popped = routeFromLocation(now, base) ?? (isRoot(now, base) ? 'radio:' : null);
      if (popped !== null) (globalThis as { exact?: { announceModule?: (topic: string) => void } }).exact?.announceModule?.(ROUTE_TOPIC);
    });
  } catch { /* no events: the address is still read at launch */ }
  const route = routeFromLocation(at, basePath());
  named = isPage(route);
  return route;
}

const isPage = (route: string | null): boolean => route !== null && route !== 'radio:';

/** True when this launch's address named a page: an unasked-for page (the first-run offer) must not open over it. The offer may be asked before
 * the open pages are read, so until `launchRoute` has run the address is read here (nothing has rewritten it yet). */
export function launchedOnAPage(): boolean {
  if (launched) return named;
  const at = where();
  return at !== null && isPage(routeFromLocation(at, basePath()));
}

/** The page a `popstate` named and that is not yet applied, once. */
export function takePoppedRoute(): string | null { const p = popped; popped = null; return p; }

/** The open-page set was reset (a sign-out): the next write replaces, and a Back not yet applied is dropped. */
export function forgetShownRoute(): void { shown = null; popped = null; }

/** Put the page in front in the address bar, as a new history entry when the page changed. A refused write (an opaque or restricted origin) leaves the
 * address as it was. */
export function showRoute(address: string): void {
  const at = where();
  if (!at || address === '' || popped !== null) return;                      // a Back not yet applied: the address is ahead of the set
  const navigated = shown !== null && shown !== address;
  shown = address;
  try {
    const base = basePath();
    const formatted = formatDeskURL(address);
    const route = SHORT[address] ?? (fromPath(formatted) === null ? '/' : formatted);   // an address that would not read back is the root
    const path = paths ? `${base}${route.slice(1)}` : base;
    const page = paths || route === '/' ? [] : [`page=${encodeURIComponent(route.startsWith('/p/') ? route.slice(3) : route).replaceAll('%2F', '/')}`];
    const query = [...at.search.slice(1).split('&').filter((part) => part !== '' && part !== 'page' && !part.startsWith('page=')), ...page].join('&');
    const hash = at.hash.startsWith('#/') ? '' : at.hash;
    const next = `${path}${query === '' ? '' : `?${query}`}${hash}`;
    if (next === `${at.pathname}${at.search}${at.hash}`) return;
    const b = bridge();
    if (navigated && b?.push) b.push(next);
    else b?.replace(next);
  } catch { /* the address stays */ }
}

/** Tests, and nothing else. */
export function resetWebRoute(): void { launched = false; paths = false; named = false; popped = null; shown = null; }
