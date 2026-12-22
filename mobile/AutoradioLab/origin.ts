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

/** The web runtime's `location.origin` when there is one; undefined on native hosts and in Bun tests. */
export function currentLocationOrigin(): unknown {
  try {
    const loc = (globalThis as { location?: { origin?: unknown } }).location;
    return loc && typeof loc === 'object' ? loc.origin : undefined;
  } catch { return undefined; }
}

/** The configured origin for this runtime, with `fallback` as its last resort (api.ts passes its ORIGIN). */
export function configuredOrigin(fallback: string): string {
  return resolveOrigin({ envBase: ENV_BASE, locationOrigin: currentLocationOrigin(), fallback });
}
