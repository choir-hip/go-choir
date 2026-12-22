// The address bar and the open pages, on Exact Web only (desk-layout.ts holds the codec). Exact hides `window`, `location` and `history` from app code on
// web, so the page hands over the three things needed: app.json's `host.web.head` script sets `window.choirWeb` (`href`, `replace`, `onPop`), which app
// code reads through `globalThis`. Native hosts never read `host.web`, so there is no bridge there and every call here does nothing.
// pages.ts applies what is read: the page an address names at launch, and the page a Back, Forward or hand edit of the address names (`popstate`,
// announced to the runtime under the open-page file's name, which the open-page resource watches by reading it, so it is asked again). Failure list:
// web-route.test.ts.
//
// Addresses read, in this order: `#/p/<kind>[/<rest>]` or `#/pub/texture/<slug>`, `?page=<kind>[/<rest>]` (or `?page=/p/...`), then the path.
// Written with a replace, so the app adds no history entries of its own; other query parameters are kept (Exact's drive parameters among them). The
// radio, and a page with no address, is `/`. Any other page is its path (`/p/<kind>`, `/pub/texture/<slug>`) only when the launch was on such a path,
// which shows that the server answers them; otherwise `/?page=<kind>`, which a reload can always load (Exact's dev server answers 404 to a path).

import { formatDeskURL, parseDeskURL } from './desk-layout.ts';

/** The topic a `popstate` announces: the open-page file's (pages.ts PAGES_FILE; an app file's topic is its path). */
export const ROUTE_TOPIC = 'app:/data/open-pages-shared.json';

type Loc = { protocol?: string; pathname?: string; search?: string; hash?: string };
export type WebBridge = { href: () => string; replace: (url: string) => void; onPop: (listener: () => void) => void };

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

/** The page an address names, or null: the desk root, an unknown kind or a malformed address. */
export function routeFromLocation(loc: Loc): string | null {
  const hash = loc.hash ?? '';
  if (hash.startsWith('#/p/') || hash.startsWith('#/pub/')) return fromPath(hash.slice(1));
  let page: string | null = null;
  try { page = new URLSearchParams(loc.search ?? '').get('page'); } catch { page = null; }
  if (page) return fromPath(page.startsWith('/') ? page : `/p/${page}`);
  return fromPath(loc.pathname ?? '/');
}

const isRoot = (loc: Loc): boolean => (loc.pathname === '/' || loc.pathname === '') && !(loc.hash ?? '').startsWith('#/') && !/[?&]page=/.test(loc.search ?? '');

let launched = false;
let paths = false;
let named = false;
let popped: string | null = null;

/** The page the launch address names, answered once per launch: a later reload of the open-page set (after a sign-out) does not read it again. */
export function launchRoute(): string | null {
  const at = where();
  if (!at || launched) return null;
  launched = true;
  paths = /^\/(p|pub)\//.test(at.pathname);
  try {
    bridge()?.onPop(() => {
      const now = where();
      if (!now) return;
      popped = routeFromLocation(now) ?? (isRoot(now) ? 'radio:' : null);
      if (popped !== null) (globalThis as { exact?: { announceModule?: (topic: string) => void } }).exact?.announceModule?.(ROUTE_TOPIC);
    });
  } catch { /* no events: the address is still read at launch */ }
  const route = routeFromLocation(at);
  named = isPage(route);
  return route;
}

const isPage = (route: string | null): boolean => route !== null && route !== 'radio:';

/** True when this launch's address named a page: an unasked-for page (the first-run offer) must not open over it. The offer may be asked before
 * the open pages are read, so until `launchRoute` has run the address is read here (nothing has rewritten it yet). */
export function launchedOnAPage(): boolean {
  if (launched) return named;
  const at = where();
  return at !== null && isPage(routeFromLocation(at));
}

/** The page a `popstate` named and that is not yet applied, once. */
export function takePoppedRoute(): string | null { const p = popped; popped = null; return p; }

/** Put the page in front in the address bar. A refused replace (an opaque or restricted origin) leaves the address as it was. */
export function showRoute(address: string): void {
  const at = where();
  if (!at || address === '') return;
  try {
    const route = SHORT[address] ?? formatDeskURL(address);
    const path = paths ? route : '/';
    const page = paths || route === '/' ? [] : [`page=${encodeURIComponent(route.startsWith('/p/') ? route.slice(3) : route).replaceAll('%2F', '/')}`];
    const query = [...at.search.slice(1).split('&').filter((part) => part !== '' && part !== 'page' && !part.startsWith('page=')), ...page].join('&');
    const hash = at.hash.startsWith('#/') ? '' : at.hash;
    const next = `${path}${query === '' ? '' : `?${query}`}${hash}`;
    if (next !== `${at.pathname}${at.search}${at.hash}`) bridge()?.replace(next);
  } catch { /* the address stays */ }
}

/** Tests, and nothing else. */
export function resetWebRoute(): void { launched = false; paths = false; named = false; popped = null; }
