// Shared per-account desktop-state sync across Web, iOS, and Android (no native code, no backend changes).
// Syncs open pages, focus/recency, pinned flags, openers, and Web window geometry/mode/restored_geometry through the
// existing authenticated `/api/desktop/state` endpoint (`GET` / `PUT`, `driver: true`).
//
// Invariants (desktop-sync.test.ts D1-D9):
//  - Signed-out: ZERO requests to `/api/desktop/state` (no 401s); local files stay local-only signed-out state.
//  - Signed-in: local files act as fast offline cache; single-flight generation-fenced GET on boot/sign-in/account settle;
//    debounced/coalesced generation-fenced PUT on mutations; transient errors degrade to local cache without throwing.
//  - Web writes `has_geometry: true` with real integer geometry, `mode`, `restored_geometry`, and `z_index` 1..N.
//  - Mobile preserves surviving addresses' `geometry`, `restored_geometry`, `mode`, and `has_geometry` verbatim from the
//    last remote snapshot; pages newly opened on Mobile get `has_geometry: false` with server-valid 600x400 placeholder
//    geometry so Web auto-places them via `defaultFrame(...)`.
//  - Non-Exact Svelte windows (lacking `app_context.exact_v === 1`) pass through untouched across every PUT.
//  - Sign-out / account switch cancels pending PUTs immediately, drops stale in-flight GET/PUT replies, and wipes
//    in-memory snapshot/passthrough entries (`account.ts` WIPES `desktop-sync`).

import type { Storage } from './app.contract.d.ts';
import {
  accountGeneration,
  apiOrigin,
  authedJSON,
  keyState,
  onSignOutBegin,
  rejectedDigest,
  sealingBlocked,
} from './api.ts';
import { webCookieEligible } from './origin.ts';
import {
  MAX_WINDOWS,
  saveDesktopCache,
  wipeDeskFrames,
  type DeskFrame,
} from './desk-layout.ts';
import type { DeskStageState } from './desk-stage.ts';
import { canonical, defaultTitle, kindOf, PAGES_FILE, type Page } from './pages.ts';

export const DESKTOP_STATE_PATH = '/api/desktop/state';
export const EXACT_WINDOW_VERSION = 1;
export const DEFAULT_PUT_DEBOUNCE_MS = 250;
export const PLACEHOLDER_GEOMETRY: ServerWindowGeometry = { x: 100, y: 100, width: 600, height: 400 };

export type ServerWindowMode = 'normal' | 'minimized' | 'maximized';
export type ServerWindowGeometry = { x: number; y: number; width: number; height: number };
export type ExactWindowContext = {
  exact_v: 1;
  address: string;
  opener: string;
  pinned: boolean;
  has_geometry: boolean;
};
export type ServerWindowState = {
  window_id: string;
  app_id: string;
  title: string;
  geometry: ServerWindowGeometry;
  restored_geometry?: ServerWindowGeometry;
  mode: ServerWindowMode;
  z_index: number;
  app_context?: Record<string, unknown>;
  created_at?: string;
  updated_at?: string;
};
export type DesktopSavePayload = {
  windows: ServerWindowState[];
  active_window_id: string;
  driver: true;
};

export type ParsedRemoteDesktop = {
  hasExact: boolean;
  pages: Page[];
  recency: string[];
  frames: DeskFrame[];
  focus: string;
  minimized: string[];
  maximized: string;
  maxSaved: DeskFrame[];
  passthrough: ServerWindowState[];
  byAddress: Map<string, ServerWindowState>;
};

const finite = (v: unknown): v is number => typeof v === 'number' && Number.isFinite(v);

function validGeometry(raw: unknown): ServerWindowGeometry | null {
  if (!raw || typeof raw !== 'object') return null;
  const g = raw as Record<string, unknown>;
  if (!finite(g.x) || !finite(g.y) || !finite(g.width) || !finite(g.height)) return null;
  const width = Math.round(g.width);
  const height = Math.round(g.height);
  if (width <= 0 || height <= 0) return null;
  return { x: Math.round(g.x), y: Math.round(g.y), width, height };
}

function intGeometry(x: number, y: number, w: number, h: number): ServerWindowGeometry {
  return {
    x: finite(x) ? Math.round(x) : PLACEHOLDER_GEOMETRY.x,
    y: finite(y) ? Math.round(y) : PLACEHOLDER_GEOMETRY.y,
    width: finite(w) ? Math.max(1, Math.round(w)) : PLACEHOLDER_GEOMETRY.width,
    height: finite(h) ? Math.max(1, Math.round(h)) : PLACEHOLDER_GEOMETRY.height,
  };
}

function cloneWindow(w: ServerWindowState): ServerWindowState {
  const out: ServerWindowState = {
    ...w,
    geometry: w.geometry && typeof w.geometry === 'object' ? { ...w.geometry } : { ...PLACEHOLDER_GEOMETRY },
  };
  if (w.restored_geometry && typeof w.restored_geometry === 'object') {
    out.restored_geometry = { ...w.restored_geometry };
  }
  if (w.app_context && typeof w.app_context === 'object') {
    out.app_context = { ...w.app_context };
  }
  return out;
}

export function isExactWindow(raw: unknown): raw is ServerWindowState {
  if (!raw || typeof raw !== 'object') return false;
  const ctx = (raw as { app_context?: unknown }).app_context;
  return !!ctx && typeof ctx === 'object' && (ctx as Record<string, unknown>).exact_v === EXACT_WINDOW_VERSION;
}

/** Parse a `GET /api/desktop/state` response into Exact pages/frames + untouched Svelte passthrough windows. */
export function parseServerDesktopState(raw: unknown): ParsedRemoteDesktop {
  const obj = raw && typeof raw === 'object' ? (raw as Record<string, unknown>) : {};
  const list = Array.isArray(obj.windows) ? obj.windows : [];
  const rawActive = typeof obj.active_window_id === 'string' ? obj.active_window_id.trim() : '';

  const passthrough: ServerWindowState[] = [];
  const byAddress = new Map<string, ServerWindowState>();
  const exactEntries: Array<{
    page: Page;
    win: ServerWindowState;
    hasGeometry: boolean;
    seq: number;
  }> = [];
  const seenExact = new Set<string>();

  list.forEach((item, seq) => {
    if (!item || typeof item !== 'object') return;
    if (!isExactWindow(item)) {
      passthrough.push(cloneWindow(item as ServerWindowState));
      return;
    }
    const w = item as Record<string, unknown>;
    const ctx = w.app_context as Record<string, unknown>;
    const rawAddr = typeof ctx.address === 'string' && ctx.address.trim() !== ''
      ? ctx.address
      : typeof w.window_id === 'string'
        ? w.window_id
        : '';
    const address = rawAddr.trim() === '' ? '' : canonical(rawAddr);
    if (address === '' || address.length > 2048 || seenExact.has(address)) return;
    seenExact.add(address);

    const rawOpener = typeof ctx.opener === 'string' && ctx.opener.trim() !== '' ? ctx.opener : '';
    const opener = rawOpener === '' ? '' : canonical(rawOpener);
    const pinned = ctx.pinned === true;
    const geom = validGeometry(w.geometry);
    const hasGeometry = ctx.has_geometry === true && geom !== null;
    const geometry = geom ?? { ...PLACEHOLDER_GEOMETRY };
    const restoredGeometry = validGeometry(w.restored_geometry) ?? undefined;
    const mode: ServerWindowMode = w.mode === 'minimized' || w.mode === 'maximized' ? w.mode : 'normal';
    const zIndex = finite(w.z_index) ? Math.max(1, Math.trunc(w.z_index)) : seq + 1;
    const title = typeof w.title === 'string' && w.title !== '' ? w.title : defaultTitle(address);

    const normalized: ServerWindowState = {
      window_id: address,
      app_id: kindOf(address),
      title,
      geometry,
      ...(restoredGeometry ? { restored_geometry: restoredGeometry } : {}),
      mode,
      z_index: zIndex,
      app_context: {
        exact_v: EXACT_WINDOW_VERSION,
        address,
        opener,
        pinned,
        has_geometry: hasGeometry,
      },
    };
    byAddress.set(address, normalized);
    exactEntries.push({
      page: { address, kind: kindOf(address), title, opener, pinned },
      win: normalized,
      hasGeometry,
      seq,
    });
  });

  const hasExact = exactEntries.length > 0;
  const activeCanonical = rawActive === '' ? '' : canonical(rawActive);

  // Recency: most recent / focused first (highest z_index first).
  const byRecency = exactEntries.slice().sort((a, b) => b.win.z_index - a.win.z_index || b.seq - a.seq);
  const recency = byRecency.map((e) => e.page.address);
  if (activeCanonical !== '') {
    const activeEntry = exactEntries.find((e) => e.page.address === activeCanonical);
    if (activeEntry && activeEntry.win.mode !== 'minimized') {
      const idx = recency.indexOf(activeCanonical);
      if (idx > 0) {
        recency.splice(idx, 1);
        recency.unshift(activeCanonical);
      }
    }
  }

  const pages = exactEntries.map((e) => e.page);

  // Web frames: ONLY windows with `has_geometry: true`, ordered bottom-to-top by z_index.
  const geomEntries = exactEntries
    .filter((e) => e.hasGeometry)
    .sort((a, b) => a.win.z_index - b.win.z_index || a.seq - b.seq)
    .slice(0, MAX_WINDOWS);
  const frames: DeskFrame[] = geomEntries.map((e, i) => ({
    address: e.page.address,
    x: e.win.geometry.x,
    y: e.win.geometry.y,
    w: e.win.geometry.width,
    h: e.win.geometry.height,
    z: i,
  }));

  const minimized = exactEntries.filter((e) => e.win.mode === 'minimized').map((e) => e.page.address);
  const maxCandidates = exactEntries
    .filter((e) => e.win.mode === 'maximized')
    .sort((a, b) => b.win.z_index - a.win.z_index || b.seq - a.seq);
  const maxEntry = maxCandidates[0];
  const maximized = maxEntry ? maxEntry.page.address : '';
  const maxSaved: DeskFrame[] = maxEntry?.win.restored_geometry
    ? [{
        address: maximized,
        x: maxEntry.win.restored_geometry.x,
        y: maxEntry.win.restored_geometry.y,
        w: maxEntry.win.restored_geometry.width,
        h: maxEntry.win.restored_geometry.height,
        z: 0,
      }]
    : [];

  const minSet = new Set(minimized);
  const focus = activeCanonical !== '' && byAddress.has(activeCanonical) && !minSet.has(activeCanonical)
    ? activeCanonical
    : recency.find((a) => !minSet.has(a)) ?? '';

  return { hasExact, pages, recency, frames, focus, minimized, maximized, maxSaved, passthrough, byAddress };
}

/** Build a canonical `PUT /api/desktop/state` payload from Web or Mobile state while preserving passthrough windows. */
export function buildDesktopPayload(args: {
  mode: 'web' | 'pages';
  pages: readonly Page[];
  recency: readonly string[];
  stage?: DeskStageState;
  passthrough: readonly ServerWindowState[];
  previousByAddress: ReadonlyMap<string, ServerWindowState>;
}): DesktopSavePayload {
  const uniquePages: Page[] = [];
  const seen = new Set<string>();
  for (const p of args.pages) {
    const addr = canonical(p.address);
    if (addr === '' || addr.length > 2048 || seen.has(addr)) continue;
    seen.add(addr);
    uniquePages.push({
      address: addr,
      kind: kindOf(addr),
      title: p.title !== '' ? p.title : defaultTitle(addr),
      opener: p.opener !== '' ? canonical(p.opener) : '',
      pinned: p.pinned === true,
    });
  }

  const recencyOrder: string[] = [];
  for (const raw of args.recency) {
    const c = canonical(raw);
    if (seen.has(c) && !recencyOrder.includes(c)) recencyOrder.push(c);
  }
  for (const p of uniquePages) {
    if (!recencyOrder.includes(p.address)) recencyOrder.push(p.address);
  }
  const recencyRank = new Map<string, number>();
  recencyOrder.forEach((a, i) => recencyRank.set(a, i));

  let ordered: Page[];
  let exactWindows: ServerWindowState[];

  if (args.mode === 'web' && args.stage) {
    const frameMap = new Map<string, DeskFrame>();
    for (const f of args.stage.frames) {
      const c = canonical(f.address);
      if (c !== '' && !frameMap.has(c)) frameMap.set(c, f);
    }
    // Only synthesize pages from stage frames when called standalone without pages.ts state.
    if (uniquePages.length === 0) {
      for (const [addr] of frameMap) {
        if (!seen.has(addr)) {
          seen.add(addr);
          uniquePages.push({ address: addr, kind: kindOf(addr), title: defaultTitle(addr), opener: '', pinned: false });
          recencyRank.set(addr, recencyRank.size);
        }
      }
    }
    const maxSavedMap = new Map<string, DeskFrame>();
    for (const s of args.stage.maxSaved) {
      const c = canonical(s.address);
      if (c !== '' && !maxSavedMap.has(c)) maxSavedMap.set(c, s);
    }
    const minSet = new Set(args.stage.minimized.map(canonical));
    const maxAddr = args.stage.maximized ? canonical(args.stage.maximized) : '';
    const focusAddr = args.stage.focus ? canonical(args.stage.focus) : '';

    // Order bottom-to-top: non-frame pages first (oldest->newest), then framed windows by frame.z ascending,
    // with the focused non-minimized window guaranteed at the top so server topVisibleWindowID matches.
    ordered = uniquePages.slice().sort((a, b) => {
      const aFocus = focusAddr !== '' && a.address === focusAddr && !minSet.has(a.address);
      const bFocus = focusAddr !== '' && b.address === focusAddr && !minSet.has(b.address);
      if (aFocus !== bFocus) return aFocus ? 1 : -1;
      const fa = frameMap.get(a.address);
      const fb = frameMap.get(b.address);
      if (fa && fb) return fa.z - fb.z;
      if (fa !== fb) return fa ? 1 : -1;
      return (recencyRank.get(b.address) ?? 0) - (recencyRank.get(a.address) ?? 0);
    });

    exactWindows = ordered.map((page, i) => {
      const frame = frameMap.get(page.address);
      const prev = args.previousByAddress.get(page.address);
      let mode: ServerWindowMode = 'normal';
      let geometry: ServerWindowGeometry;
      let restoredGeometry: ServerWindowGeometry | undefined;
      let hasGeometry: boolean;

      if (frame) {
        mode = minSet.has(page.address) ? 'minimized' : maxAddr === page.address ? 'maximized' : 'normal';
        geometry = intGeometry(frame.x, frame.y, frame.w, frame.h);
        if (mode === 'maximized') {
          const saved = maxSavedMap.get(page.address);
          if (saved) restoredGeometry = intGeometry(saved.x, saved.y, saved.w, saved.h);
        }
        hasGeometry = true;
      } else if (prev) {
        mode = prev.mode;
        geometry = intGeometry(prev.geometry.x, prev.geometry.y, prev.geometry.width, prev.geometry.height);
        restoredGeometry = prev.restored_geometry
          ? intGeometry(prev.restored_geometry.x, prev.restored_geometry.y, prev.restored_geometry.width, prev.restored_geometry.height)
          : undefined;
        hasGeometry = prev.app_context?.has_geometry === true;
      } else {
        geometry = { ...PLACEHOLDER_GEOMETRY };
        hasGeometry = false;
      }

      return {
        window_id: page.address,
        app_id: page.kind,
        title: page.title,
        geometry,
        ...(restoredGeometry ? { restored_geometry: restoredGeometry } : {}),
        mode,
        z_index: i + 1,
        app_context: {
          exact_v: EXACT_WINDOW_VERSION,
          address: page.address,
          opener: page.opener,
          pinned: page.pinned,
          has_geometry: hasGeometry,
        },
      };
    });
  } else {
    // Mobile / pages-only mode: reverse recency (least recent = z 1, most recent = z N), preserving surviving Web
    // geometry, restored_geometry, mode, and has_geometry verbatim from `previousByAddress`.
    ordered = uniquePages
      .slice()
      .sort((a, b) => (recencyRank.get(b.address) ?? 0) - (recencyRank.get(a.address) ?? 0));

    exactWindows = ordered.map((page, i) => {
      const prev = args.previousByAddress.get(page.address);
      if (prev) {
        const restored = prev.restored_geometry
          ? intGeometry(prev.restored_geometry.x, prev.restored_geometry.y, prev.restored_geometry.width, prev.restored_geometry.height)
          : undefined;
        return {
          window_id: page.address,
          app_id: page.kind,
          title: page.title,
          geometry: intGeometry(prev.geometry.x, prev.geometry.y, prev.geometry.width, prev.geometry.height),
          ...(restored ? { restored_geometry: restored } : {}),
          mode: prev.mode,
          z_index: i + 1,
          app_context: {
            exact_v: EXACT_WINDOW_VERSION,
            address: page.address,
            opener: page.opener,
            pinned: page.pinned,
            has_geometry: prev.app_context?.has_geometry === true,
          },
        };
      }
      return {
        window_id: page.address,
        app_id: page.kind,
        title: page.title,
        geometry: { ...PLACEHOLDER_GEOMETRY },
        mode: 'normal',
        z_index: i + 1,
        app_context: {
          exact_v: EXACT_WINDOW_VERSION,
          address: page.address,
          opener: page.opener,
          pinned: page.pinned,
          has_geometry: false,
        },
      };
    });
  }

  let activeWindowId = '';
  let activeZ = -1;
  for (const w of exactWindows) {
    if (w.mode === 'minimized') continue;
    if (activeWindowId === '' || w.z_index >= activeZ) {
      activeWindowId = w.window_id;
      activeZ = w.z_index;
    }
  }

  return {
    windows: [...args.passthrough.map(cloneWindow), ...exactWindows],
    active_window_id: activeWindowId,
    driver: true,
  };
}

function payloadSignature(payload: { windows: readonly ServerWindowState[]; active_window_id: string }): string {
  const normalized = payload.windows.map((w) => {
    if (!isExactWindow(w)) return w;
    return {
      window_id: w.window_id,
      app_id: w.app_id,
      title: w.title,
      geometry: w.geometry,
      ...(w.restored_geometry ? { restored_geometry: w.restored_geometry } : {}),
      mode: w.mode,
      z_index: w.z_index,
      app_context: w.app_context,
    };
  });
  return JSON.stringify({ windows: normalized, active_window_id: payload.active_window_id });
}

// ---- stateful sync coordinator (generation-fenced, single-flight GET, debounced/coalesced PUT) ----

let passthrough: ServerWindowState[] = [];
let byAddress = new Map<string, ServerWindowState>();
let lastPages: { pages: Page[]; recency: string[] } | null = null;
let lastStage: DeskStageState | null = null;
let lastSyncedSig = '';
let pulled: { gen: number; digest: string; remote: ParsedRemoteDesktop } | null = null;
let pullFlight: { gen: number; digest: string; p: Promise<ParsedRemoteDesktop | null> } | null = null;
let syncEpoch = 0;
let lastAuthDigest = '';
let sawSignedOut = false;

let debounceMs = DEFAULT_PUT_DEBOUNCE_MS;
let putTimer: ReturnType<typeof setTimeout> | null = null;
let putFlight: Promise<void> | null = null;
let putDirty = false;
let putGen = -1;
let putStorage: Storage | undefined;

export function desktopSyncEpoch(): number { return syncEpoch; }
export function syncedAccountDigest(): string { return pulled && pulled.gen === accountGeneration() ? pulled.digest : ''; }

export function setDesktopSyncDebounceForTest(ms: number | undefined): void {
  debounceMs = ms ?? DEFAULT_PUT_DEBOUNCE_MS;
}

function cancelPendingPut(): void {
  if (putTimer !== null) {
    clearTimeout(putTimer);
    putTimer = null;
  }
  putDirty = false;
  putGen = -1;
}

let signOutHooked = false;
function ensureSignOutHook(): void {
  if (signOutHooked) return;
  signOutHooked = true;
  onSignOutBegin(() => { cancelPendingPut(); });
}

async function signedInDigest(allowWebProbe = false): Promise<string | null> {
  if (sealingBlocked()) return null;
  if (webCookieEligible(apiOrigin()) && !allowWebProbe && lastAuthDigest === '') return null;
  try {
    const k = await keyState();
    if (k.state !== 'present' || k.digest === '') return null;
    if (rejectedDigest() !== '' && rejectedDigest() === k.digest) return null;
    return k.digest;
  } catch {
    return null;
  }
}

/** Single-flight generation-fenced GET /api/desktop/state for the signed-in account.
 *  Returns null when signed out (with ZERO network calls), when generation moved, or on transient error. */
export async function pullDesktopState(storage: Storage | undefined, allowWebProbe = false): Promise<ParsedRemoteDesktop | null> {
  const gen = accountGeneration();
  const digest = await signedInDigest(allowWebProbe);
  if (!digest) {
    sawSignedOut = true;
    return null;
  }
  if (gen !== accountGeneration() || sealingBlocked()) return null;
  if (pulled && pulled.gen === gen && pulled.digest === digest) return pulled.remote;
  if (pullFlight && pullFlight.gen === gen && pullFlight.digest === digest) return pullFlight.p;

  let p!: Promise<ParsedRemoteDesktop | null>;
  p = (async (): Promise<ParsedRemoteDesktop | null> => {
    try {
      const reply = await authedJSON(DESKTOP_STATE_PATH, { method: 'GET' });
      if (gen !== accountGeneration() || sealingBlocked()) return null;
      const parsed = parseServerDesktopState(reply.body);

      // Signing in from signed-out (or another digest): wipe signed-out local files before adopting remote.
      if (sawSignedOut || (lastAuthDigest !== '' && lastAuthDigest !== digest)) {
        sawSignedOut = false;
        await wipeDeskFrames(storage);
        if (storage) { try { await storage.fs.rm(PAGES_FILE); } catch { /* absent */ } }
      }
      lastAuthDigest = digest;
      passthrough = parsed.passthrough.map(cloneWindow);
      byAddress = new Map([...parsed.byAddress.entries()].map(([k, v]) => [k, cloneWindow(v)]));
      pulled = { gen, digest, remote: parsed };

      if (parsed.hasExact) {
        lastPages = { pages: parsed.pages.map((x) => ({ ...x })), recency: parsed.recency.slice() };
        if (parsed.frames.length > 0 || parsed.minimized.length > 0 || parsed.maximized !== '') {
          await saveDesktopCache(storage, gen, parsed.frames, parsed.focus, parsed.minimized, parsed.maximized, parsed.maxSaved);
        }
        const sortedExact = [...byAddress.values()].sort((a, b) => a.z_index - b.z_index);
        lastSyncedSig = payloadSignature({ windows: [...passthrough, ...sortedExact], active_window_id: parsed.focus });
      } else {
        lastSyncedSig = payloadSignature({ windows: passthrough, active_window_id: '' });
      }
      syncEpoch += 1;
      return parsed;
    } catch {
      return null;
    } finally {
      if (pullFlight?.p === p) pullFlight = null;
    }
  })();
  pullFlight = { gen, digest, p };
  return p;
}

/** Check whether auth transitioned from signed-out (or another account) to a signed-in account needing a fresh remote pull. */
export async function pullIfAuthChanged(
  storage: Storage | undefined,
  loadedDigest: string,
  allowWebProbe = false,
): Promise<{ digest: string; remote: ParsedRemoteDesktop } | null> {
  const digest = await signedInDigest(allowWebProbe);
  if (!digest) {
    sawSignedOut = true;
    return null;
  }
  if (digest === loadedDigest && pulled && pulled.gen === accountGeneration() && pulled.digest === digest) return null;
  const remote = await pullDesktopState(storage, allowWebProbe);
  if (!remote) return null;
  return { digest, remote };
}

function schedulePush(storage: Storage | undefined, gen: number): void {
  if (sealingBlocked() || gen !== accountGeneration()) return;
  ensureSignOutHook();
  putStorage = storage;
  putGen = gen;
  putDirty = true;
  if (putTimer !== null) clearTimeout(putTimer);
  putTimer = setTimeout(() => {
    putTimer = null;
    drainPush().catch(() => undefined);
  }, debounceMs);
}

async function drainPush(): Promise<void> {
  if (putFlight) return putFlight;
  let run!: Promise<void>;
  run = (async () => {
    while (putDirty) {
      const targetGen = putGen;
      const storage = putStorage;
      putDirty = false;
      if (sealingBlocked() || targetGen !== accountGeneration()) return;
      const digest = await signedInDigest();
      if (!digest || sealingBlocked() || targetGen !== accountGeneration()) return;

      // Always pull first if we haven't seen this account's remote state yet so passthrough + Web geometry are preserved.
      if (!pulled || pulled.gen !== targetGen || pulled.digest !== digest) {
        const fetched = await pullDesktopState(storage, true);
        if (!fetched || sealingBlocked() || targetGen !== accountGeneration()) return;
      }

      const pagesSnapshot = lastPages
        ? { pages: lastPages.pages.map((p) => ({ ...p })), recency: lastPages.recency.slice() }
        : { pages: [], recency: [] };
      const stageSnapshot = lastStage
        ? {
            ...lastStage,
            frames: lastStage.frames.map((f) => ({ ...f })),
            floatFrames: lastStage.floatFrames.map((f) => ({ ...f })),
            minimized: lastStage.minimized.slice(),
            maxSaved: lastStage.maxSaved.map((f) => ({ ...f })),
          }
        : undefined;

      const payload = buildDesktopPayload({
        mode: stageSnapshot ? 'web' : 'pages',
        pages: pagesSnapshot.pages,
        recency: pagesSnapshot.recency,
        stage: stageSnapshot,
        passthrough,
        previousByAddress: byAddress,
      });

      // Avoid writing an empty Exact list when no pages/frames exist.
      const exactCount = payload.windows.filter(isExactWindow).length;
      if (exactCount === 0) continue;

      const sig = payloadSignature(payload);
      if (sig === lastSyncedSig) continue;

      try {
        await authedJSON(DESKTOP_STATE_PATH, { method: 'PUT', body: payload });
        if (targetGen !== accountGeneration() || sealingBlocked()) return;
        lastSyncedSig = sig;
        const nextByAddr = new Map<string, ServerWindowState>();
        for (const w of payload.windows) {
          if (isExactWindow(w)) nextByAddr.set(canonical(w.window_id), cloneWindow(w));
        }
        byAddress = nextByAddr;
      } catch {
        // Transient network/server error: keep local offline cache intact and never poison the Exact runner.
        return;
      }
    }
  })();
  putFlight = run;
  try {
    await run;
  } finally {
    if (putFlight === run) putFlight = null;
  }
}

/** Record an open-page mutation (from pages.ts on Web or Mobile) and schedule a debounced signed-in PUT. */
export function notePagesChanged(
  storage: Storage | undefined,
  pages: readonly Page[],
  recency: readonly string[],
  gen: number,
): void {
  if (sealingBlocked() || gen !== accountGeneration()) return;
  lastPages = { pages: pages.map((p) => ({ ...p })), recency: recency.slice() };
  if (lastStage) {
    const open = new Set(pages.map((p) => canonical(p.address)));
    lastStage = {
      ...lastStage,
      frames: lastStage.frames.filter((f) => open.has(canonical(f.address))),
      floatFrames: lastStage.floatFrames.filter((f) => open.has(canonical(f.address))),
      minimized: lastStage.minimized.filter((a) => open.has(canonical(a))),
      maximized: lastStage.maximized !== '' && open.has(canonical(lastStage.maximized)) ? lastStage.maximized : '',
      maxSaved: lastStage.maxSaved.filter((f) => open.has(canonical(f.address))),
      focus: lastStage.focus !== '' && open.has(canonical(lastStage.focus)) ? lastStage.focus : (recency[0] ?? ''),
    };
  }
  schedulePush(storage, gen);
}

/** Record a Web desk stage mutation (geometry, mode, focus) and schedule a debounced signed-in PUT. */
export function noteWebStageChanged(
  storage: Storage | undefined,
  stage: DeskStageState,
  gen: number,
): void {
  if (sealingBlocked() || gen !== accountGeneration()) return;
  lastStage = {
    ...stage,
    frames: stage.frames.map((f) => ({ ...f })),
    floatFrames: stage.floatFrames.map((f) => ({ ...f })),
    minimized: stage.minimized.slice(),
    maxSaved: stage.maxSaved.map((f) => ({ ...f })),
  };
  schedulePush(storage, gen);
}

/** Flush any pending debounced PUT immediately (used by tests and deterministic verification). */
export async function flushDesktopSync(): Promise<void> {
  if (putTimer !== null) {
    clearTimeout(putTimer);
    putTimer = null;
    await drainPush();
  } else if (putFlight) {
    await putFlight;
  }
  if (putDirty) await drainPush();
}

/** Sign-out / account-switch wipe (`account.ts` WIPES `desktop-sync`): cancel pending PUTs and drop all remote state. */
export function wipeDesktopSync(): void {
  cancelPendingPut();
  passthrough = [];
  byAddress.clear();
  lastPages = null;
  lastStage = null;
  lastSyncedSig = '';
  pulled = null;
  pullFlight = null;
  lastAuthDigest = '';
  sawSignedOut = false;
  syncEpoch += 1;
}

/** For unit tests: reset all module state to a clean launch. */
export function resetDesktopSyncForTest(): void {
  wipeDesktopSync();
  putFlight = null;
  putStorage = undefined;
  syncEpoch = 0;
}
