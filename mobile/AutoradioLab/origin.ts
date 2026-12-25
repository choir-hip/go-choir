// Where the app's API lives (G8): the default origin is choir.news (app.ts's ORIGIN, which the build reads
// statically from the net.fetch grant), but the same Exact Web build serves staging, a candidate computer,
// and localhost. A baked API_BASE_URL setting wins when it is a plain http(s) origin; otherwise a web runtime
// uses its own window origin (same-origin on choir.news and every https preview, no CORS); otherwise the
// fallback stands, which is the native and unit-test behaviour (choir.news).
//
// The setting is read once at module load as the top-level const Exact's settings scan allows
// (`import.meta.env.API_BASE_URL`, declared in app.json's env).
const ENV_BASE = import.meta.env.API_BASE_URL ?? '';

/** The production origin, the fallback when neither the baked setting nor the page gives a usable one. */
export const DEFAULT_ORIGIN = 'https://choir.news';

/** A parsed http(s) origin, or null: must be a bare origin (no credentials, path, query, fragment or spaces). */
export function validOrigin(value: unknown): string | null {
  if (typeof value !== 'string') return null;
  const raw = value;
  if (raw === '' || raw.length > 2048) return null;
  if (/[\s\u0000-\u001f\u007f\\?#@]/.test(raw)) return null;
  if (!/^https?:\/\/[^/]+\/?$/i.test(raw)) return null;                     // one optional trailing slash only, no path
  try {
    const u = new URL(raw);
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return null;
    if (u.username !== '' || u.password !== '') return null;
    if (u.search !== '' || u.hash !== '') return null;
    if (u.pathname !== '/' && u.pathname !== '') return null;
    if (u.host === '') return null;
    return u.origin;
  } catch { return null; }
}

export type OriginInputs = { envBase?: unknown; locationOrigin?: unknown; fallback?: unknown };

/** Pick the API origin: a valid baked API_BASE_URL, else a valid page origin (rejecting null, file:, exact:,
 * capacitor:), else the fallback (choir.news). Every candidate is normalized to scheme://host[:port]. */
export function resolveOrigin({ envBase, locationOrigin, fallback }: OriginInputs = {}): string {
  return validOrigin(envBase)
    ?? validOrigin(locationOrigin)
    ?? validOrigin(fallback)
    ?? DEFAULT_ORIGIN;
}

/** The web runtime's `location.origin` when there is one; undefined on native hosts, in Bun tests, and on a built Exact Web app, which hides
 * `location` from app code (docs/problems/exact-web-hides-location-from-app-code-2026-12-22.md: requests there go to the fallback). */
export function currentLocationOrigin(): unknown {
  try {
    const loc = (globalThis as { location?: { origin?: unknown } }).location;
    return loc && typeof loc === 'object' ? loc.origin : undefined;
  } catch { return undefined; }
}

/** The origin of the page the person is looking at: `currentLocationOrigin`, else the web bridge's address (web-route.ts). */
function pageOrigin(): unknown {
  try {
    const bridge = (globalThis as { choirWeb?: { href?: () => string } }).choirWeb;
    return currentLocationOrigin() ?? (typeof bridge?.href === 'function' ? new URL(bridge.href()).origin : undefined);
  } catch { return undefined; }
}

/** True when there is a page in a browser (http or https) at all: a phone and `bun test` without a stand-in page have none. */
export function inBrowser(): boolean { return validOrigin(pageOrigin()) !== null; }

/** True only for a web page whose own origin is the API's: the one place the browser's HttpOnly session cookie may be sent (api.ts). A native host has
 * no page, so it is never true there; a preview or a local page, whose requests go to another origin, is not either. */
export function webCookieEligible(api: string): boolean {
  return validOrigin(pageOrigin()) === api;
}

/** True for a web page served from this machine with no API_BASE_URL baked: a developer's local run, which choir.news (no CORS header) does not answer. */
export function localPageWithoutAPI(envBase: unknown = ENV_BASE, locationOrigin: unknown = pageOrigin()): boolean {
  const page = validOrigin(locationOrigin);
  return validOrigin(envBase) === null && page !== null && ['localhost', '127.0.0.1', '[::1]'].includes(new URL(page).hostname);
}

/** The configured origin for this runtime, with `fallback` as its last resort (api.ts passes its ORIGIN). On Exact Web
 * `location` is hidden, so the page's own origin comes from the web bridge (`choirWeb.href`), else the fallback. */
export function configuredOrigin(fallback: string): string {
  return resolveOrigin({ envBase: ENV_BASE, locationOrigin: pageOrigin(), fallback });
}
