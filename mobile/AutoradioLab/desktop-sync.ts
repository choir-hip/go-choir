// Shared per-account desktop-state sync across Web, iOS, and Android (no native code, no backend changes).
// Syncs open pages, focus/recency, pinned flags, openers, and Web window geometry/mode/restored_geometry through the
// existing authenticated `/api/desktop/state` endpoint (`GET` / `PUT`, `driver: true`).
//
// Design invariants (desktop-sync.test.ts D1-D10, B1-B8, S1-3, TZ):
//  - ZERO unawaited setTimeout calls: sync runs strictly inside Contract-awaited mutations/tasks (`spine.contract`, `desktop.txt`).
//  - Local-first: `pages.ts` `load()` reads ONLY local cache (never blocks on network GET).
//  - Every local cache file carries `ownerDigest`. Untagged legacy files are treated as signed-out/unowned and NEVER uploaded.
//  - `sawSignedOut` flips true ONLY on confirmed `keyState().state === 'absent'` (never on deferred web probe or unreadable/transient).
//  - Every `PUT` verifies fresh auth (bypassing the 2 s Web cookie cache), performs a fresh `GET /api/desktop/state` first,
//    merges ONLY the local delta on top (preserving remote Svelte passthrough + other devices' Exact windows & geometry),
//    and updates the cached remote snapshot + local cache post-`PUT`.
//  - Mobile preserves surviving addresses' `geometry`, `restored_geometry`, `mode`, and `has_geometry` verbatim;
//    newly opened Mobile pages get `has_geometry: false` with server-valid 600x400 placeholder geometry.
//  - Monotonic `putRunId` lets `wipeDesktopSync()` clear `putFlight` immediately across account switches.

import type { Storage } from './app.contract.d.ts';
import {
  accountGeneration,
  apiOrigin,
  authedJSON,
  keyState,
  onSignOutBegin,
  probeWebSession,
  rejectedDigest,
  sealingBlocked,
  webCookieMode,
} from './api.ts';
import { webCookieEligible } from './origin.ts';
import {
  MAX_WINDOWS,
  loadDesktop,
  saveDesktopCache,
  wipeDeskFrames,
  type DeskFrame,
} from './desk-layout.ts';
import type { DeskStageState } from './desk-stage.ts';
import { canonical, defaultTitle, kindOf, type Page } from './pages.ts';

export const DESKTOP_STATE_PATH = '/api/desktop/state';
export const EXACT_WINDOW_VERSION = 1;
export const PLACEHOLDER_GEOMETRY: ServerWindowGeometry = { x: 100, y: 100, width: 600, height: 400 };
const RADIO_ADDRESS = 'radio:';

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

export type AuthIdentity =
  | { kind: 'signedIn'; digest: string }
  | { kind: 'signedOut' }
  | { kind: 'deferred' }
  | { kind: 'unreadable' };

export type PendingDelta = {
  ownerDigest: string;
  opened: Map<string, Page>;
  closed: Set<string>;
  pinned: Map<string, boolean>;
  focused: string;
  stageFrames: Map<string, DeskFrame>;
  stageMinimized: string[] | null;
  stageMaximized: string | null;
  stageMaxSaved: DeskFrame[] | null;
  stageFocus: string | null;
  stageDirty: boolean;
  dirty: boolean;
  seq: number;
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

function emptyDelta(ownerDigest = ''): PendingDelta {
  return {
    ownerDigest,
    opened: new Map(),
    closed: new Set(),
    pinned: new Map(),
    focused: '',
    stageFrames: new Map(),
    stageMinimized: null,
    stageMaximized: null,
    stageMaxSaved: null,
    stageFocus: null,
    stageDirty: false,
    dirty: false,
    seq: 0,
  };
}

function cloneDelta(d: PendingDelta): PendingDelta {
  return {
    ownerDigest: d.ownerDigest,
    opened: new Map([...d.opened.entries()].map(([k, v]) => [k, { ...v }])),
    closed: new Set(d.closed),
    pinned: new Map(d.pinned),
    focused: d.focused,
    stageFrames: new Map([...d.stageFrames.entries()].map(([k, v]) => [k, { ...v }])),
    stageMinimized: d.stageMinimized ? d.stageMinimized.slice() : null,
    stageMaximized: d.stageMaximized,
    stageMaxSaved: d.stageMaxSaved ? d.stageMaxSaved.map((f) => ({ ...f })) : null,
    stageFocus: d.stageFocus,
    stageDirty: d.stageDirty,
    dirty: d.dirty,
    seq: d.seq,
  };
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

  // Web frames: ONLY windows with `has_geometry: true`, ordered bottom-to-top by z_index, keeping topmost MAX_WINDOWS.
  const geomEntries = exactEntries
    .filter((e) => e.hasGeometry)
    .sort((a, b) => a.win.z_index - b.win.z_index || a.seq - b.seq)
    .slice(-MAX_WINDOWS);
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

/** Merge ONLY the local delta onto a fresh remote snapshot (preserving remote Svelte passthrough and other devices' Exact windows & geometry). */
export function mergeDeltaOntoRemote(
  remote: ParsedRemoteDesktop,
  delta: PendingDelta,
  localFallback?: { pages: readonly Page[]; recency: readonly string[]; ownerDigest: string },
): DesktopSavePayload {
  const useLocalSeed = !remote.hasExact && !!localFallback && localFallback.ownerDigest !== '' && localFallback.ownerDigest === delta.ownerDigest;
  const basePages = useLocalSeed ? localFallback!.pages : remote.pages;
  const baseRecency = useLocalSeed ? localFallback!.recency : remote.recency;

  const pageMap = new Map<string, Page>();
  for (const p of basePages) {
    const addr = canonical(p.address);
    if (addr === '' || addr.length > 2048 || (addr !== RADIO_ADDRESS && delta.closed.has(addr))) continue;
    pageMap.set(addr, { ...p, address: addr, kind: kindOf(addr), opener: p.opener ? canonical(p.opener) : '' });
  }
  for (const [addr, p] of delta.opened) {
    if (addr === '' || addr.length > 2048 || (addr !== RADIO_ADDRESS && delta.closed.has(addr))) continue;
    pageMap.set(addr, { ...p, address: addr, kind: kindOf(addr), opener: p.opener ? canonical(p.opener) : '' });
  }
  for (const [addr, pinned] of delta.pinned) {
    const existing = pageMap.get(addr);
    if (existing) pageMap.set(addr, { ...existing, pinned });
  }
  if (pageMap.size > 0 && !pageMap.has(RADIO_ADDRESS)) {
    pageMap.set(RADIO_ADDRESS, { address: RADIO_ADDRESS, kind: 'radio', title: 'Autoradio', opener: '', pinned: false });
  }

  const recency: string[] = [];
  const pushRec = (raw: string) => {
    const c = canonical(raw);
    if (pageMap.has(c) && !recency.includes(c)) recency.push(c);
  };
  if (delta.focused !== '') pushRec(delta.focused);
  for (const [addr] of [...delta.opened.entries()].reverse()) pushRec(addr);
  for (const r of baseRecency) pushRec(r);
  for (const addr of pageMap.keys()) pushRec(addr);

  const stageActive = delta.stageDirty;
  const stageMinSet = delta.stageMinimized ? new Set(delta.stageMinimized.map(canonical)) : null;
  const stageMaxAddr = delta.stageMaximized !== null ? (delta.stageMaximized === '' ? '' : canonical(delta.stageMaximized)) : null;
  const stageMaxSavedMap = new Map<string, DeskFrame>();
  if (delta.stageMaxSaved) {
    for (const f of delta.stageMaxSaved) {
      const c = canonical(f.address);
      if (c !== '') stageMaxSavedMap.set(c, f);
    }
  }
  const stageFocusAddr = delta.stageFocus !== null && delta.stageFocus !== '' ? canonical(delta.stageFocus) : '';
  const recencyRank = new Map<string, number>();
  recency.forEach((a, i) => recencyRank.set(a, i));

  const ordered = [...pageMap.values()].sort((a, b) => {
    if (stageActive) {
      const aFocus = stageFocusAddr !== '' && a.address === stageFocusAddr && !(stageMinSet?.has(a.address) ?? false);
      const bFocus = stageFocusAddr !== '' && b.address === stageFocusAddr && !(stageMinSet?.has(b.address) ?? false);
      if (aFocus !== bFocus) return aFocus ? 1 : -1;
      const fa = delta.stageFrames.get(a.address);
      const fb = delta.stageFrames.get(b.address);
      if (fa && fb) return fa.z - fb.z;
      if (fa !== fb) return fa ? 1 : -1;
    }
    return (recencyRank.get(b.address) ?? 0) - (recencyRank.get(a.address) ?? 0);
  });

  const exactWindows: ServerWindowState[] = ordered.map((page, i) => {
    const prev = remote.byAddress.get(page.address);
    const frame = stageActive ? delta.stageFrames.get(page.address) : undefined;
    if (frame) {
      const isMin = stageMinSet ? stageMinSet.has(page.address) : prev?.mode === 'minimized';
      const isMax = !isMin && (stageMaxAddr !== null ? stageMaxAddr === page.address : prev?.mode === 'maximized');
      const mode: ServerWindowMode = isMin ? 'minimized' : isMax ? 'maximized' : 'normal';
      let restoredGeometry: ServerWindowGeometry | undefined;
      if (mode === 'maximized') {
        const saved = stageMaxSavedMap.get(page.address);
        if (saved) restoredGeometry = intGeometry(saved.x, saved.y, saved.w, saved.h);
        else if (prev?.restored_geometry) restoredGeometry = intGeometry(prev.restored_geometry.x, prev.restored_geometry.y, prev.restored_geometry.width, prev.restored_geometry.height);
      }
      return {
        window_id: page.address,
        app_id: page.kind,
        title: page.title,
        geometry: intGeometry(frame.x, frame.y, frame.w, frame.h),
        ...(restoredGeometry ? { restored_geometry: restoredGeometry } : {}),
        mode,
        z_index: i + 1,
        app_context: {
          exact_v: EXACT_WINDOW_VERSION,
          address: page.address,
          opener: page.opener,
          pinned: page.pinned,
          has_geometry: true,
        },
      };
    }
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
    windows: [...remote.passthrough.map(cloneWindow), ...exactWindows],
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

function remoteSignature(remote: ParsedRemoteDesktop): string {
  const sortedExact = [...remote.byAddress.values()].sort((a, b) => a.z_index - b.z_index);
  return payloadSignature({ windows: [...remote.passthrough, ...sortedExact], active_window_id: remote.focus });
}

// ---- stateful sync coordinator (local-first, owner-tagged, Contract-awaited, monotonic putRunId) ----

let passthrough: ServerWindowState[] = [];
let byAddress = new Map<string, ServerWindowState>();
let lastSyncedSig = '';
let lastAppliedSig = '';
let pulled: { gen: number; digest: string; remote: ParsedRemoteDesktop } | null = null;
let pullFlight: { gen: number; digest: string; runId: number; p: Promise<{ digest: string; remote: ParsedRemoteDesktop; wipeLocal: boolean } | null> } | null = null;
let syncEpoch = 0;
let lastAuthDigest = '';
let localCacheOwnerDigest = '';
let sawSignedOut = false;
let pendingDelta: PendingDelta = emptyDelta('');

let putRunId = 0;
let putFlight: Promise<boolean> | null = null;
let putFlightRunId = -1;

let signOutHooked = false;
function ensureSignOutHook(): void {
  if (signOutHooked) return;
  signOutHooked = true;
  onSignOutBegin(() => {
    putRunId += 1;
    putFlight = null;
    putFlightRunId = -1;
    pendingDelta = emptyDelta('');
  });
}

function resetAccountMemory(): void {
  putRunId += 1;
  putFlight = null;
  putFlightRunId = -1;
  passthrough = [];
  byAddress.clear();
  lastSyncedSig = '';
  lastAppliedSig = '';
  pulled = null;
  pullFlight = null;
  pendingDelta = emptyDelta('');
  lastAuthDigest = '';
  localCacheOwnerDigest = '';
  sawSignedOut = false;
}

export function desktopSyncEpoch(): number { return syncEpoch; }
export function syncedAccountDigest(): string { return pulled && pulled.gen === accountGeneration() && !sealingBlocked() ? pulled.digest : ''; }
export function cachedRemoteDesktop(): { gen: number; digest: string; remote: ParsedRemoteDesktop } | null {
  return pulled && pulled.gen === accountGeneration() && !sealingBlocked() ? pulled : null;
}
export function activeOwnerDigest(): string {
  return lastAuthDigest || pullFlight?.digest || localCacheOwnerDigest || '';
}
export function noteLocalOwnerDigest(digest: string): void {
  if (typeof digest === 'string' && digest !== '') localCacheOwnerDigest = digest;
}
export function hasPendingDesktopDelta(): boolean {
  return pendingDelta.dirty;
}

/** Tri-state auth identity check. NEVER maps deferred or unreadable/transient states to `signedOut`. */
export async function readAuthIdentity(opts: { allowWebProbe?: boolean; freshWeb?: boolean } = {}): Promise<AuthIdentity> {
  if (sealingBlocked()) return { kind: 'deferred' };
  const webEligible = webCookieEligible(apiOrigin());
  if (webEligible && !opts.allowWebProbe && lastAuthDigest === '') return { kind: 'deferred' };
  try {
    if (opts.freshWeb && webEligible && (await webCookieMode())) {
      const s = await probeWebSession(true);
      if ('transient' in s) return { kind: 'unreadable' };
      if (!s.authenticated) return { kind: 'signedOut' };
    }
    const k = await keyState();
    if (k.state === 'absent') return { kind: 'signedOut' };
    if (k.state !== 'present' || k.digest === '') return { kind: 'unreadable' };
    if (rejectedDigest() !== '' && rejectedDigest() === k.digest) return { kind: 'unreadable' };
    return { kind: 'signedIn', digest: k.digest };
  } catch {
    return { kind: 'unreadable' };
  }
}

function ensureDeltaOwner(): PendingDelta {
  ensureSignOutHook();
  const owner = activeOwnerDigest();
  if (pendingDelta.ownerDigest !== owner) {
    pendingDelta = emptyDelta(owner);
  }
  return pendingDelta;
}

/** Record an open-page mutation synchronously (zero timers, zero fetches). */
export function notePageOp(
  op: 'open' | 'close' | 'focus' | 'pin' | 'reopen',
  data: { page?: Page; address?: string; pinned?: boolean; openerFocus?: string },
  _pages: readonly Page[],
  _recency: readonly string[],
  gen: number,
): void {
  if (sealingBlocked() || gen !== accountGeneration()) return;
  const d = ensureDeltaOwner();
  if (op === 'open' || op === 'reopen') {
    if (!data.page) return;
    const addr = canonical(data.page.address);
    d.closed.delete(addr);
    d.opened.set(addr, { ...data.page, address: addr, kind: kindOf(addr), opener: data.page.opener ? canonical(data.page.opener) : '' });
    d.focused = addr;
  } else if (op === 'close') {
    const addr = data.address ? canonical(data.address) : '';
    if (addr === '' || addr === RADIO_ADDRESS) return;
    d.closed.add(addr);
    d.opened.delete(addr);
    d.pinned.delete(addr);
    d.stageFrames.delete(addr);
    if (d.stageMinimized) d.stageMinimized = d.stageMinimized.filter((a) => canonical(a) !== addr);
    if (d.stageMaximized && canonical(d.stageMaximized) === addr) d.stageMaximized = '';
    if (d.stageMaxSaved) d.stageMaxSaved = d.stageMaxSaved.filter((f) => canonical(f.address) !== addr);
    if (d.focused === addr) d.focused = data.openerFocus ? canonical(data.openerFocus) : '';
    if (d.stageFocus && canonical(d.stageFocus) === addr) d.stageFocus = d.focused;
  } else if (op === 'focus') {
    const addr = data.address ? canonical(data.address) : '';
    if (addr === '') return;
    d.focused = addr;
    if (d.stageDirty) d.stageFocus = addr;
  } else if (op === 'pin') {
    const addr = data.address ? canonical(data.address) : '';
    if (addr === '') return;
    d.pinned.set(addr, data.pinned === true);
    const opened = d.opened.get(addr);
    if (opened) d.opened.set(addr, { ...opened, pinned: data.pinned === true });
  }
  d.dirty = true;
  d.seq += 1;
}

/** Record a Web desk stage mutation synchronously (geometry, mode, focus; zero timers). */
export function noteWebStageChanged(
  _storage: Storage | undefined,
  stage: DeskStageState,
  gen: number,
): void {
  if (sealingBlocked() || gen !== accountGeneration()) return;
  const d = ensureDeltaOwner();
  d.stageFrames = new Map(stage.frames.map((f) => [canonical(f.address), { ...f, address: canonical(f.address) }]));
  d.stageMinimized = stage.minimized.map(canonical);
  d.stageMaximized = stage.maximized ? canonical(stage.maximized) : '';
  d.stageMaxSaved = stage.maxSaved.map((f) => ({ ...f, address: canonical(f.address) }));
  d.stageFocus = stage.focus ? canonical(stage.focus) : '';
  d.stageDirty = true;
  d.dirty = true;
  d.seq += 1;
}

/** Single-flight generation-fenced GET /api/desktop/state for the signed-in account. */
export async function pullDesktopState(
  storage: Storage | undefined,
  opts: { allowWebProbe?: boolean; force?: boolean } = {},
): Promise<{ digest: string; remote: ParsedRemoteDesktop; wipeLocal: boolean } | null> {
  ensureSignOutHook();
  const gen = accountGeneration();
  const myRun = putRunId;
  const auth = await readAuthIdentity({ allowWebProbe: opts.allowWebProbe === true });
  if (gen !== accountGeneration() || sealingBlocked() || myRun !== putRunId) return null;
  if (auth.kind === 'signedOut') {
    sawSignedOut = true;
    return null;
  }
  if (auth.kind !== 'signedIn') return null;

  if (lastAuthDigest !== '' && lastAuthDigest !== auth.digest) {
    resetAccountMemory();
  }
  const activeRun = putRunId;
  if (!opts.force && pulled && pulled.gen === gen && pulled.digest === auth.digest) {
    return { digest: auth.digest, remote: pulled.remote, wipeLocal: false };
  }
  if (!opts.force && pullFlight && pullFlight.gen === gen && pullFlight.digest === auth.digest && pullFlight.runId === activeRun) {
    return pullFlight.p;
  }

  // Record owner digest BEFORE awaiting GET so mutations during in-flight GET or offline fallback bind to this account (B6).
  lastAuthDigest = auth.digest;
  if (pendingDelta.ownerDigest !== auth.digest) {
    pendingDelta = emptyDelta(auth.digest);
  }

  let p!: Promise<{ digest: string; remote: ParsedRemoteDesktop; wipeLocal: boolean } | null>;
  p = (async (): Promise<{ digest: string; remote: ParsedRemoteDesktop; wipeLocal: boolean } | null> => {
    try {
      const reply = await authedJSON(DESKTOP_STATE_PATH, { method: 'GET' });
      if (gen !== accountGeneration() || sealingBlocked() || activeRun !== putRunId) return null;
      const parsed = parseServerDesktopState(reply.body);
      const localDesk = await loadDesktop(storage, { width: 1440, height: 900 });
      if (gen !== accountGeneration() || sealingBlocked() || activeRun !== putRunId) return null;

      const untaggedOrForeignDesk = localDesk.ownerDigest !== auth.digest;
      const wipeLocal = sawSignedOut || (untaggedOrForeignDesk && (localDesk.frames.length > 0 || !parsed.hasExact));
      sawSignedOut = false;

      if (pendingDelta.ownerDigest !== auth.digest) {
        pendingDelta = emptyDelta(auth.digest);
      }

      let effectiveRemote = parsed;
      if (parsed.hasExact) {
        if (pendingDelta.dirty && pendingDelta.ownerDigest === auth.digest) {
          const mergedPayload = mergeDeltaOntoRemote(parsed, pendingDelta);
          effectiveRemote = parseServerDesktopState({ windows: mergedPayload.windows, active_window_id: mergedPayload.active_window_id });
        }
        passthrough = effectiveRemote.passthrough.map(cloneWindow);
        byAddress = new Map([...effectiveRemote.byAddress.entries()].map(([k, v]) => [k, cloneWindow(v)]));
        pulled = { gen, digest: auth.digest, remote: effectiveRemote };
        lastSyncedSig = remoteSignature(parsed);
        const effSig = remoteSignature(effectiveRemote);
        if (effectiveRemote.frames.length > 0 || effectiveRemote.minimized.length > 0 || effectiveRemote.maximized !== '') {
          await saveDesktopCache(storage, gen, effectiveRemote.frames, effectiveRemote.focus, effectiveRemote.minimized, effectiveRemote.maximized, effectiveRemote.maxSaved, auth.digest);
          if (gen !== accountGeneration() || sealingBlocked() || activeRun !== putRunId) return null;
        }
        localCacheOwnerDigest = auth.digest;
        if (effSig !== lastAppliedSig) {
          lastAppliedSig = effSig;
          syncEpoch += 1;
        }
      } else {
        passthrough = parsed.passthrough.map(cloneWindow);
        byAddress.clear();
        pulled = { gen, digest: auth.digest, remote: parsed };
        lastSyncedSig = remoteSignature(parsed);
        if (untaggedOrForeignDesk) {
          await wipeDeskFrames(storage);
          if (gen !== accountGeneration() || sealingBlocked() || activeRun !== putRunId) return null;
          localCacheOwnerDigest = auth.digest;
        } else {
          localCacheOwnerDigest = localDesk.ownerDigest;
        }
        if (lastAppliedSig !== lastSyncedSig) {
          lastAppliedSig = lastSyncedSig;
          syncEpoch += 1;
        }
      }
      return { digest: auth.digest, remote: effectiveRemote, wipeLocal };
    } catch {
      return null;
    } finally {
      if (pullFlight?.p === p) pullFlight = null;
    }
  })();
  pullFlight = { gen, digest: auth.digest, runId: activeRun, p };
  return p;
}

/** Contract-awaited push: verify fresh auth, GET latest remote (preserving Svelte + other devices' Exact windows),
 *  merge ONLY local delta, PUT with `driver: true`, and update cached remote snapshot + local cache post-PUT. */
export async function syncDesktopPush(
  storage: Storage | undefined,
  opts: {
    allowWebProbe?: boolean;
    localPages?: { pages: readonly Page[]; recency: readonly string[]; ownerDigest: string };
  } = {},
): Promise<boolean> {
  ensureSignOutHook();
  const gen = accountGeneration();
  const myRun = putRunId;
  if (putFlight && putFlightRunId === myRun) {
    await putFlight;
    if (gen !== accountGeneration() || sealingBlocked() || myRun !== putRunId) return false;
    if (!pendingDelta.dirty) return true;
  }

  let run!: Promise<boolean>;
  run = (async (): Promise<boolean> => {
    let ok = true;
    while (pendingDelta.dirty) {
      if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return false;
      const auth = await readAuthIdentity({ allowWebProbe: opts.allowWebProbe !== false, freshWeb: true });
      if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return false;
      if (auth.kind === 'signedOut') {
        sawSignedOut = true;
        return false;
      }
      if (auth.kind !== 'signedIn') return false;
      if (lastAuthDigest !== '' && lastAuthDigest !== auth.digest) {
        resetAccountMemory();
        return false;
      }
      if (pendingDelta.ownerDigest !== auth.digest) {
        pendingDelta = emptyDelta(auth.digest);
        return false;
      }

      const applying = cloneDelta(pendingDelta);
      const applyingSeq = pendingDelta.seq;
      let freshRemote: ParsedRemoteDesktop;
      try {
        const getReply = await authedJSON(DESKTOP_STATE_PATH, { method: 'GET' });
        if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return false;
        freshRemote = parseServerDesktopState(getReply.body);
      } catch {
        return false;
      }

      const freshSig = remoteSignature(freshRemote);
      const payload = mergeDeltaOntoRemote(freshRemote, applying, opts.localPages);
      const exactCount = payload.windows.filter(isExactWindow).length;
      if (exactCount === 0) {
        if (pendingDelta.seq === applyingSeq) pendingDelta = emptyDelta(auth.digest);
        break;
      }

      const nextSig = payloadSignature(payload);
      if (nextSig !== freshSig) {
        try {
          await authedJSON(DESKTOP_STATE_PATH, { method: 'PUT', body: payload });
          if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return false;
        } catch {
          ok = false;
          return false;
        }
      }

      const updatedRemote = parseServerDesktopState({ windows: payload.windows, active_window_id: payload.active_window_id });
      lastAuthDigest = auth.digest;
      passthrough = updatedRemote.passthrough.map(cloneWindow);
      byAddress = new Map([...updatedRemote.byAddress.entries()].map(([k, v]) => [k, cloneWindow(v)]));
      pulled = { gen, digest: auth.digest, remote: updatedRemote };
      lastSyncedSig = nextSig;
      lastAppliedSig = nextSig;
      localCacheOwnerDigest = auth.digest;
      if (updatedRemote.frames.length > 0 || updatedRemote.minimized.length > 0 || updatedRemote.maximized !== '') {
        await saveDesktopCache(storage, gen, updatedRemote.frames, updatedRemote.focus, updatedRemote.minimized, updatedRemote.maximized, updatedRemote.maxSaved, auth.digest);
        if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return false;
      }
      if (pendingDelta.seq === applyingSeq) {
        pendingDelta = emptyDelta(auth.digest);
      } else {
        // Newer mutation landed while PUT was in flight; continue draining loop.
        continue;
      }
    }
    return ok;
  })();

  putFlight = run;
  putFlightRunId = myRun;
  try {
    return await run;
  } finally {
    if (putFlight === run) {
      putFlight = null;
      putFlightRunId = -1;
    }
  }
}

/** Flush helper for callers/tests (awaits Contract-style push directly, zero timers). */
export async function flushDesktopSync(storage?: Storage): Promise<boolean> {
  return syncDesktopPush(storage);
}

/** Called when a sign-in adopts a new account so any signed-out pending delta is discarded cleanly. */
export function markAccountTransition(): void {
  putRunId += 1;
  putFlight = null;
  putFlightRunId = -1;
  if (pendingDelta.ownerDigest === '') pendingDelta = emptyDelta('');
  pulled = null;
  pullFlight = null;
}

/** Sign-out / account-switch wipe (`account.ts` WIPES `desktop-sync`): bump putRunId, drop all remote state & pending deltas. */
export function wipeDesktopSync(): void {
  resetAccountMemory();
  syncEpoch += 1;
}

/** For unit tests: reset all module state to a clean launch. */
export function resetDesktopSyncForTest(): void {
  resetAccountMemory();
  syncEpoch = 0;
}
