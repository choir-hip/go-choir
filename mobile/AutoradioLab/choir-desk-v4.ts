// Choir Desk v4 Textures (Slice V4-2): fetches validated choir.texture_doc.v4
// bundles from the proxy (/api/desk/choir/owner-textures when signed in,
// falling back to public /api/desk/choir/textures, and offline to deterministic
// schema-valid v4 fallback bundles — zero HTML/Markdown scraping).
import { accountGeneration, authedJSON, getJSON, HTTPError, isSignedOut, signedOutStatus, unreadableWords } from './api.ts';
import { isStaleTimestamp, laterNow } from './choir-desk-telemetry.ts';
import { clock } from './clock.ts';
import { localPageWithoutAPI } from './origin.ts';
const PUBLIC_TEXTURES_PATH = '/api/desk/choir/textures';
const OWNER_TEXTURES_PATH = '/api/desk/choir/owner-textures';
const DEADLINE_MS = 8000;
import { normalizeChoirDeskV4Response as project, fallbackChoirDeskV4View, type ChoirDeskV4View } from './choir-desk-v4-model.ts';
export * from './choir-desk-v4-model.ts';
export function normalizeChoirDeskV4Response(raw: unknown, v4State: string, note = '', allowedTier: 'public' | 'owner' = 'owner', nowMs: number = clock.ms): ChoirDeskV4View | null {
  return project(raw, v4State, note, allowedTier, nowMs);
}
type FetchResult = { status: number; body: unknown; unreadableNote?: string; serverTime?: number | null };
type FetchFn = (path: string) => Promise<FetchResult>;
const defaultFetch: FetchFn = async (path) => {
  try {
    const reply = path === OWNER_TEXTURES_PATH
      ? await authedJSON(path, { timeoutMs: DEADLINE_MS })
      : await getJSON(path, {}, DEADLINE_MS);
    return { status: 200, body: reply.body, serverTime: reply.serverTime };
  } catch (e) {
    if (isSignedOut(e)) {
      return { status: signedOutStatus(e), body: null, unreadableNote: unreadableWords(e) ?? undefined };
    }
    if (e instanceof HTTPError) return { status: e.status, body: null };
    throw e;
  }
};

/** `fresh` is how the reply read when it arrived: only a fresh entry that has since turned stale is asked for again. */
let cache: { gen: number; signedIn: boolean; tick: number; allowedTier: 'public' | 'owner'; raw: unknown; serverTime: number; measuredAt: string; fresh: boolean } | null = null;

/** Tests and account wipe: clear cached network response. */
export function forgetChoirDeskV4(): void { cache = null; }

export async function choirDeskV4(
  input: { signedIn: boolean; tick: number; v4State: string },
  fetchJSON: FetchFn = defaultFetch,
  nowMs: number = clock.ms,
): Promise<ChoirDeskV4View> {
  const { signedIn, tick, v4State } = input;
  if (localPageWithoutAPI()) {
    return fallbackChoirDeskV4View(v4State, 'Local preview without API — showing offline v4 fallback bundles.');
  }
  const gen = accountGeneration();
  if (!signedIn && cache && (cache.signedIn || cache.gen !== gen)) {
    cache = null;
  }
  if (cache && cache.gen === gen && cache.gen === accountGeneration() && cache.tick === tick && cache.signedIn === signedIn) {
    const refNow = laterNow(nowMs, cache.serverTime);
    if (!(cache.fresh && isStaleTimestamp(cache.measuredAt, refNow))) {
      const view = normalizeChoirDeskV4Response(cache.raw, v4State, '', cache.allowedTier, refNow);
      if (view) return view;
    }
  }
  const paths = signedIn ? [OWNER_TEXTURES_PATH, PUBLIC_TEXTURES_PATH] : [PUBLIC_TEXTURES_PATH];
  let unreadableNote = '';
  let ownerTransient = false;
  for (const path of paths) {
    try {
      const res = await fetchJSON(path);
      if (gen !== accountGeneration()) {
        cache = null;
        return fallbackChoirDeskV4View(v4State, 'Account changed while reading v4 bundles — showing offline fallback.');
      }
      if (res.status === 200) {
        const allowedTier: 'public' | 'owner' = path === OWNER_TEXTURES_PATH ? 'owner' : 'public';
        const note = unreadableNote !== '' ? unreadableNote : (ownerTransient ? 'Owner telemetry temporarily unavailable — showing public view.' : '');
        const serverTime = res.serverTime ?? 0;
        const view = normalizeChoirDeskV4Response(res.body, v4State, note, allowedTier, laterNow(nowMs, serverTime));
        if (view) {
          if (unreadableNote === '' && !ownerTransient) {
            cache = { gen, signedIn, tick, allowedTier, raw: res.body, serverTime, measuredAt: view.measuredAt, fresh: !view.stale };
          }
          return view;
        }
      }
      if (path === OWNER_TEXTURES_PATH && (res.status === 503 || res.unreadableNote)) {
        unreadableNote = res.unreadableNote ?? 'Could not check your sign-in key right now.';
        continue;
      }
      if (path === OWNER_TEXTURES_PATH && (res.status === 401 || res.status === 403)) continue;
      if (path === OWNER_TEXTURES_PATH) { ownerTransient = true; continue; }
    } catch {
      if (gen !== accountGeneration()) {
        cache = null;
        return fallbackChoirDeskV4View(v4State, 'Account changed while reading v4 bundles — showing offline fallback.');
      }
      if (path === OWNER_TEXTURES_PATH) ownerTransient = true;
      // Fall through to public route or offline v4 fallback.
    }
  }
  return fallbackChoirDeskV4View(v4State, unreadableNote !== '' ? unreadableNote : (ownerTransient ? 'Owner telemetry temporarily unavailable — showing offline fallback.' : 'Live v4 bundles unavailable — showing offline fallback.'));
}
