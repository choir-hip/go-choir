// Shared per-account desktop-state sync across Web, iOS, and Android (no native code, no backend changes).
// Syncs open pages, focus/recency, pinned flags, openers, and Web window geometry/mode/restored_geometry through the
// existing authenticated `/api/desktop/state` endpoint (`GET` / `PUT`, `driver: true`).
//
// Design invariants (desktop-sync.test.ts D1-D10, B1-B8, S1-3, TZ, R4-A1..D3, R5-1A..NBs):
//  - ZERO unawaited setTimeout calls and ZERO `void` calls: sync runs strictly inside Contract-awaited mutations/tasks.
//  - Local-first: `pages.ts` `load()` reads ONLY local cache (never blocks on network GET).
//  - Strict provenance: `verifiedOwnerDigest` is set ONLY after initial GET resolves (and discards untagged/foreign local caches)
//    or when local files already carried `ownerDigest === auth.digest` (including pre-GET check on Web cookie offline cold start).
//  - Early tap buffer: intentional user page ops taken before initial auth bind wait in generation-tagged `preBindOps`
//    and replay once the same generation binds (cleared on confirmed signed-out or `markAccountTransition()`).
//  - Cross-tab safety: server `owner_id` returned by `GET /api/desktop/state` is checked against `/auth/session` `user.id`
//    (and prior `verifiedServerOwnerId`), failing closed when expected owner is known and remote `owner_id` is empty.
//  - Commit-to-commit UI baseline per applied generation: passive first commit records actual UI stage (zero PUTs, no disk clobber);
//    subsequent commits diff UI-rect to UI-rect with zero viewport re-clamping, so editing window A never clobbers window B.
//  - Strict read semantics (`readJsonStrict`): refused/I/O errors never masquerade as missing files, never latch hydration,
//    and never trigger `wipeDeskFrames`. `enqueueDeltaWrite` hydrates same-owner persisted deltas before writing.
//  - Monotonic module-level `nextDeltaSeq` (never reset by `emptyDelta()` or PUT) keeps `desktopRemotePush` armed across drags.
//  - `inFlightDelta` keeps mid-PUT edits strictly separate so draining loops never replay already-applied `frameOps`.
//  - `sawSignedOut` flips true ONLY on confirmed `keyState().state === 'absent'` or unauthenticated `/auth/session`.
//  - Every `PUT` verifies fresh auth, performs a fresh `GET /api/desktop/state` first (preserving remote Svelte passthrough,
//    other devices' Exact windows & geometry, and extra `app_context` keys), merges ONLY the local delta (capped at `LIMIT`),
//    bumps `syncEpoch` when absorbing newer remote changes, updates cached snapshot + `DESK_FRAMES_FILE` (even when empty).
//  - Monotonic `putRunId` lets `wipeDesktopSync()` / `markAccountTransition()` reset state immediately across account switches.

import type { Storage } from './app.contract.d.ts';
import {
  accountGeneration,
  apiOrigin,
  authedJSON,
  HTTPError,
  keyState,
  onSignOutBegin,
  probeWebSession,
  rejectedDigest,
  sealingBlocked,
  webCookieMode,
  writeCurrent,
} from './api.ts';
import { webCookieEligible } from './origin.ts';
import { refusedHere } from './refused.ts';
import {
  DESK_FRAMES_FILE,
  MAX_WINDOWS,
  bumpDeskWipeEpoch,
  clampFrame,
  currentDeskWipeEpoch,
  loadDesktopStrict,
  maximizedFrameGeometry,
  readJsonStrict,
  saveDesktopCache,
  wipeDeskFrames,
  type DeskFrame,
  type Viewport,
} from './desk-layout.ts';
import type { DeskStageState } from './desk-stage.ts';
import { LIMIT, PAGES_FILE, canonical, defaultTitle, kindOf, type Page } from './pages.ts';

export const DESKTOP_STATE_PATH = '/api/desktop/state';
export const DESK_SYNC_DELTA_FILE = 'app:/data/desk-sync-delta.json';
const DESK_SYNC_DELTA_MAX_BYTES = 32 * 1024;
const PAGES_OWNER_MAX_BYTES = 256 * 1024;
const MAX_PRE_BIND_OPS = 64;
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
  [key: string]: unknown;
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
  expected_revision?: string;
};

export type ParsedRemoteDesktop = {
  ownerId: string;
  revision: string;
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

const DESKTOP_REVISION_TOKEN_RE = /^sha256:[0-9a-fA-F]{64}$/;

/** Validate a server desktop revision token exactly like internal/desktopstate/handler.go
 *  validDesktopToken: trim spaces, require `sha256:` prefix, 64 hex digits (case-insensitive). */
function revisionToken(raw: unknown): string | null {
  if (typeof raw !== 'string') return null;
  const token = raw.trim();
  return DESKTOP_REVISION_TOKEN_RE.test(token) ? token : null;
}

export type AuthIdentity =
  | { kind: 'signedIn'; digest: string; expectedOwnerId?: string }
  | { kind: 'signedOut' }
  | { kind: 'deferred' }
  | { kind: 'unreadable' };

export type WindowFrameOp = {
  x: number;
  y: number;
  w: number;
  h: number;
  mode: ServerWindowMode;
  restored?: ServerWindowGeometry;
};

export type PendingDelta = {
  ownerDigest: string;
  opened: Map<string, Page>;
  closed: Set<string>;
  pinned: Map<string, boolean>;
  focused: string;
  frameOps: Map<string, WindowFrameOp>;
  stageFocus: string | null;
  dirty: boolean;
  seq: number;
  /** Quarantined ambiguous ACK intent: persisted durably but ignored by overlay/merge/push until explicit reapply/discard. */
  held: boolean;
};

type WindowStageSnapshot = {
  x: number;
  y: number;
  w: number;
  h: number;
  mode: ServerWindowMode;
  restored?: ServerWindowGeometry;
};

type CommittedStageBaseline = {
  ownerDigest: string;
  appliedToken: number;
  windows: Map<string, WindowStageSnapshot>;
  focus: string;
};

type BufferedPageOp = {
  gen: number;
  tag: string;
  op: 'open' | 'close' | 'focus' | 'pin' | 'reopen';
  data: { page?: Page; address?: string; pinned?: boolean; openerFocus?: string };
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

function geomEq(a: ServerWindowGeometry | undefined, b: ServerWindowGeometry | undefined): boolean {
  if (!a && !b) return true;
  if (!a || !b) return false;
  return a.x === b.x && a.y === b.y && a.width === b.width && a.height === b.height;
}

function cloneWindowSnapMap(src: ReadonlyMap<string, WindowStageSnapshot>): Map<string, WindowStageSnapshot> {
  return new Map([...src.entries()].map(([k, v]) => [k, cloneFrameOp(v)]));
}

function snapshotStage(stage: DeskStageState): { windows: Map<string, WindowStageSnapshot>; focus: string } {
  const windows = new Map<string, WindowStageSnapshot>();
  const minSet = new Set(stage.minimized.map(canonical));
  const maxAddr = stage.maximized ? canonical(stage.maximized) : '';
  const maxSavedMap = new Map<string, DeskFrame>();
  for (const s of stage.maxSaved) maxSavedMap.set(canonical(s.address), s);
  for (const f of stage.frames) {
    const addr = canonical(f.address);
    if (addr === '' || addr.length > 2048) continue;
    const mode: ServerWindowMode = minSet.has(addr) ? 'minimized' : maxAddr === addr ? 'maximized' : 'normal';
    const saved = mode === 'maximized' ? maxSavedMap.get(addr) : undefined;
    windows.set(addr, {
      x: Math.round(f.x),
      y: Math.round(f.y),
      w: Math.max(1, Math.round(f.w)),
      h: Math.max(1, Math.round(f.h)),
      mode,
      ...(saved ? { restored: intGeometry(saved.x, saved.y, saved.w, saved.h) } : {}),
    });
  }
  return { windows, focus: stage.focus ? canonical(stage.focus) : '' };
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

function buildAppContext(
  prev: ServerWindowState | undefined,
  address: string,
  opener: string,
  pinned: boolean,
  hasGeometry: boolean,
): Record<string, unknown> {
  const base = prev?.app_context && typeof prev.app_context === 'object' ? { ...prev.app_context } : {};
  return {
    ...base,
    exact_v: EXACT_WINDOW_VERSION,
    address,
    opener,
    pinned,
    has_geometry: hasGeometry,
  };
}

function emptyDelta(ownerDigest = ''): PendingDelta {
  return {
    ownerDigest,
    opened: new Map(),
    closed: new Set(),
    pinned: new Map(),
    focused: '',
    frameOps: new Map(),
    stageFocus: null,
    dirty: false,
    seq: 0,
    held: false,
  };
}

function cloneFrameOp(op: WindowFrameOp): WindowFrameOp {
  return {
    x: op.x,
    y: op.y,
    w: op.w,
    h: op.h,
    mode: op.mode,
    ...(op.restored ? { restored: { ...op.restored } } : {}),
  };
}

function cloneDelta(d: PendingDelta): PendingDelta {
  return {
    ownerDigest: d.ownerDigest,
    opened: new Map([...d.opened.entries()].map(([k, v]) => [k, { ...v }])),
    closed: new Set(d.closed),
    pinned: new Map(d.pinned),
    focused: d.focused,
    frameOps: new Map([...d.frameOps.entries()].map(([k, v]) => [k, cloneFrameOp(v)])),
    stageFocus: d.stageFocus,
    dirty: d.dirty,
    seq: d.seq,
    held: d.held === true,
  };
}

function encodeDelta(d: PendingDelta): Uint8Array {
  return new TextEncoder().encode(JSON.stringify({
    ownerDigest: d.ownerDigest,
    opened: [...d.opened.values()],
    closed: [...d.closed.values()],
    pinned: [...d.pinned.entries()],
    focused: d.focused,
    frameOps: [...d.frameOps.entries()],
    stageFocus: d.stageFocus,
    seq: d.seq,
    held: d.held === true,
  }));
}

function decodeDelta(raw: unknown): PendingDelta | null {
  if (!raw || typeof raw !== 'object') return null;
  const o = raw as Record<string, unknown>;
  const ownerDigest = typeof o.ownerDigest === 'string' ? o.ownerDigest : '';
  if (ownerDigest === '') return null;
  const d = emptyDelta(ownerDigest);
  if (Array.isArray(o.opened)) {
    for (const item of o.opened) {
      if (!item || typeof item !== 'object') continue;
      const p = item as Record<string, unknown>;
      if (typeof p.address !== 'string' || p.address.trim() === '') continue;
      const address = canonical(p.address);
      if (address === '' || address.length > 2048) continue;
      const opener = typeof p.opener === 'string' && p.opener.trim() !== '' ? canonical(p.opener) : '';
      d.opened.set(address, {
        address,
        kind: kindOf(address),
        title: typeof p.title === 'string' && p.title !== '' ? p.title : defaultTitle(address),
        opener,
        pinned: p.pinned === true,
      });
    }
  }
  if (Array.isArray(o.closed)) {
    for (const item of o.closed) {
      if (typeof item !== 'string' || item.trim() === '') continue;
      const address = canonical(item);
      if (address !== '' && address !== RADIO_ADDRESS && address.length <= 2048) d.closed.add(address);
    }
  }
  if (Array.isArray(o.pinned)) {
    for (const pair of o.pinned) {
      if (!Array.isArray(pair) || pair.length !== 2 || typeof pair[0] !== 'string') continue;
      const address = canonical(pair[0]);
      if (address !== '' && address.length <= 2048) d.pinned.set(address, pair[1] === true);
    }
  }
  if (typeof o.focused === 'string' && o.focused.trim() !== '') d.focused = canonical(o.focused);
  if (Array.isArray(o.frameOps)) {
    for (const pair of o.frameOps) {
      if (!Array.isArray(pair) || pair.length !== 2 || typeof pair[0] !== 'string' || !pair[1] || typeof pair[1] !== 'object') continue;
      const address = canonical(pair[0]);
      if (address === '' || address.length > 2048) continue;
      const v = pair[1] as Record<string, unknown>;
      if (!finite(v.x) || !finite(v.y) || !finite(v.w) || !finite(v.h)) continue;
      const mode: ServerWindowMode = v.mode === 'minimized' || v.mode === 'maximized' ? v.mode : 'normal';
      const restored = validGeometry(v.restored) ?? undefined;
      d.frameOps.set(address, {
        x: Math.round(v.x),
        y: Math.round(v.y),
        w: Math.max(1, Math.round(v.w)),
        h: Math.max(1, Math.round(v.h)),
        mode,
        ...(restored ? { restored } : {}),
      });
    }
  }
  d.stageFocus = typeof o.stageFocus === 'string' ? (o.stageFocus === '' ? '' : canonical(o.stageFocus)) : null;
  d.seq = finite(o.seq) ? Math.max(1, Math.trunc(o.seq)) : 1;
  d.held = o.held === true;
  d.dirty = d.opened.size > 0 || d.closed.size > 0 || d.pinned.size > 0 || d.focused !== '' || d.frameOps.size > 0 || d.stageFocus !== null;
  return d.dirty ? d : null;
}

export function isExactWindow(raw: unknown): raw is ServerWindowState {
  if (!raw || typeof raw !== 'object') return false;
  const ctx = (raw as { app_context?: unknown }).app_context;
  return !!ctx && typeof ctx === 'object' && (ctx as Record<string, unknown>).exact_v === EXACT_WINDOW_VERSION;
}

/** Parse a `GET /api/desktop/state` response into Exact pages/frames + untouched Svelte passthrough windows. */
export function parseServerDesktopState(raw: unknown): ParsedRemoteDesktop {
  const obj = raw && typeof raw === 'object' ? (raw as Record<string, unknown>) : {};
  const ownerId = typeof obj.owner_id === 'string' ? obj.owner_id.trim() : '';
  const revision = revisionToken(obj.revision) ?? '';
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
        ...ctx,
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

  return { ownerId, revision, hasExact, pages, recency, frames, focus, minimized, maximized, maxSaved, passthrough, byAddress };
}

/** Build a canonical `PUT /api/desktop/state` payload from Web or Mobile state while preserving passthrough windows and extra `app_context` keys. */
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
        app_context: buildAppContext(prev, page.address, page.opener, page.pinned, hasGeometry),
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
          app_context: buildAppContext(prev, page.address, page.opener, page.pinned, prev.app_context?.has_geometry === true),
        };
      }
      return {
        window_id: page.address,
        app_id: page.kind,
        title: page.title,
        geometry: { ...PLACEHOLDER_GEOMETRY },
        mode: 'normal',
        z_index: i + 1,
        app_context: buildAppContext(undefined, page.address, page.opener, page.pinned, false),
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

/** Merge ONLY the per-window/per-page local delta onto a fresh remote snapshot.
 *  Preserves remote Svelte passthrough, extra `app_context` keys, and every untouched Exact window's geometry/mode. */
export function mergeDeltaOntoRemote(
  remote: ParsedRemoteDesktop,
  delta: PendingDelta,
  localFallback?: { pages: readonly Page[]; recency: readonly string[]; ownerDigest: string; verified?: boolean },
): DesktopSavePayload {
  const useLocalSeed = !remote.hasExact
    && !!localFallback
    && localFallback.verified === true
    && localFallback.ownerDigest !== ''
    && localFallback.ownerDigest === delta.ownerDigest;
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
  const focusTarget = delta.stageFocus !== null && delta.stageFocus !== ''
    ? canonical(delta.stageFocus)
    : delta.focused !== ''
      ? canonical(delta.focused)
      : '';
  if (focusTarget !== '') pushRec(focusTarget);
  for (const [addr] of [...delta.opened.entries()].reverse()) pushRec(addr);
  for (const r of baseRecency) pushRec(r);
  for (const addr of pageMap.keys()) pushRec(addr);

  const recencyRank = new Map<string, number>();
  recency.forEach((a, i) => recencyRank.set(a, i));

  // Cap merged unpinned non-radio pages at LIMIT (30) so concurrent multi-device opens cannot grow unbounded.
  for (;;) {
    let unpinned = 0;
    for (const p of pageMap.values()) {
      if (!p.pinned && p.address !== RADIO_ADDRESS) unpinned += 1;
    }
    if (unpinned <= LIMIT) break;
    const oldest = [...recency].reverse().find((a) => {
      if (a === RADIO_ADDRESS) return false;
      const p = pageMap.get(a);
      return !!p && !p.pinned;
    });
    if (oldest === undefined) break;
    pageMap.delete(oldest);
    const rIdx = recency.indexOf(oldest);
    if (rIdx >= 0) recency.splice(rIdx, 1);
  }

  // Keep relative z-order of untouched windows; only raise `focusTarget` when explicitly changed.
  const ordered = [...pageMap.values()].sort((a, b) => {
    if (focusTarget !== '') {
      const aOp = delta.frameOps.get(a.address);
      const bOp = delta.frameOps.get(b.address);
      const aMode = aOp?.mode ?? remote.byAddress.get(a.address)?.mode ?? 'normal';
      const bMode = bOp?.mode ?? remote.byAddress.get(b.address)?.mode ?? 'normal';
      const aFocus = a.address === focusTarget && aMode !== 'minimized';
      const bFocus = b.address === focusTarget && bMode !== 'minimized';
      if (aFocus !== bFocus) return aFocus ? 1 : -1;
    }
    return (recencyRank.get(b.address) ?? 0) - (recencyRank.get(a.address) ?? 0);
  });

  const exactWindows: ServerWindowState[] = ordered.map((page, i) => {
    const prev = remote.byAddress.get(page.address);
    const op = delta.frameOps.get(page.address);
    if (op) {
      let restoredGeometry: ServerWindowGeometry | undefined;
      if (op.mode === 'maximized') {
        if (op.restored) restoredGeometry = intGeometry(op.restored.x, op.restored.y, op.restored.width, op.restored.height);
        else if (prev?.restored_geometry) restoredGeometry = intGeometry(prev.restored_geometry.x, prev.restored_geometry.y, prev.restored_geometry.width, prev.restored_geometry.height);
      }
      return {
        window_id: page.address,
        app_id: page.kind,
        title: page.title,
        geometry: intGeometry(op.x, op.y, op.w, op.h),
        ...(restoredGeometry ? { restored_geometry: restoredGeometry } : {}),
        mode: op.mode,
        z_index: i + 1,
        app_context: buildAppContext(prev, page.address, page.opener, page.pinned, true),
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
        app_context: buildAppContext(prev, page.address, page.opener, page.pinned, prev.app_context?.has_geometry === true),
      };
    }
    return {
      window_id: page.address,
      app_id: page.kind,
      title: page.title,
      geometry: { ...PLACEHOLDER_GEOMETRY },
      mode: 'normal',
      z_index: i + 1,
      app_context: buildAppContext(undefined, page.address, page.opener, page.pinned, false),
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

function stableJson(value: unknown): string {
  if (value === null || typeof value !== 'object') return JSON.stringify(value);
  if (Array.isArray(value)) return `[${value.map((v) => (v === undefined ? 'null' : stableJson(v))).join(',')}]`;
  const obj = value as Record<string, unknown>;
  const keys = Object.keys(obj).filter((k) => obj[k] !== undefined).sort();
  return `{${keys.map((k) => `${JSON.stringify(k)}:${stableJson(obj[k])}`).join(',')}}`;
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
  return stableJson({ windows: normalized, active_window_id: payload.active_window_id });
}

function remoteSignature(remote: ParsedRemoteDesktop): string {
  const sortedExact = [...remote.byAddress.values()].sort((a, b) => a.z_index - b.z_index);
  return payloadSignature({ windows: [...remote.passthrough, ...sortedExact], active_window_id: remote.focus });
}

// ---- stateful sync coordinator (local-first, provenance-gated, per-window diff, durable delta, let-go safe) ----

type PullOutcome =
  | { ok: true; digest: string; remote: ParsedRemoteDesktop; rev: number; order: number }
  | { ok: false; refused: boolean; stale?: boolean };
type PutOutcome = { ok: boolean; refused: boolean };
type RemoteSnapshot = { gen: number; digest: string; remote: ParsedRemoteDesktop; rev: number };

let passthrough: ServerWindowState[] = [];
let byAddress = new Map<string, ServerWindowState>();
let lastSyncedSig = '';
let lastAppliedSig = '';
let pulled: RemoteSnapshot | null = null;
let pullFlight: { gen: number; digest: string; runId: number; p: Promise<PullOutcome> } | null = null;
let syncEpoch = 0;

// Monotonic order of remote GET/PUT transactions and the last committed snapshot order.
// A stale response is dropped before touching `pulled`, caches, files, or caller apply.
let nextRemoteOrder = 0;
let committedOrder = 0;
let snapshotRevision = 0;

// Authoritative open-page sets by owner digest (loaded pages or merged remote snapshots).
// Deletion inference is fenced against this set so partial/limited views never close unrelated windows.
const openPageSets = new Map<string, Set<string>>();

// Separate session identity (for binding intentional post-sign-in delta ops while initial GET is in flight)
// from `verifiedOwnerDigest` (set ONLY after initial GET resolves and discards untagged/foreign caches).
let currentSessionDigest = '';
let verifiedOwner = '';
let verifiedServerOwnerId = '';
let localCacheOwnerDigest = '';
let sawSignedOut = false;
let sawOwnerMismatch = false;

// Monotonic module-level sequence for `desktopRemotePush` keys; NEVER reset by `emptyDelta()` or PUT.
let nextDeltaSeq = 0;
let pendingDelta: PendingDelta = emptyDelta('');
let inFlightDelta: PendingDelta | null = null;
let preBindOps: BufferedPageOp[] = [];
let activePullCount = 0;
let activePullGen = -1;
let deltaHydratedFor = '';
let deltaSaveChain: Promise<void> = Promise.resolve();
let prevCommittedStage: CommittedStageBaseline | null = null;
let directSeedBaseline: { ownerDigest: string; windows: Map<string, WindowStageSnapshot>; focus: string } | null = null;

let putRunId = 0;
let putFlight: Promise<PutOutcome> | null = null;
let putFlightRunId = -1;

function bumpDeltaSeq(d: PendingDelta): void {
  nextDeltaSeq += 1;
  d.seq = nextDeltaSeq;
  d.dirty = true;
}

function mergeDeltas(base: PendingDelta, top: PendingDelta): PendingDelta {
  const merged = cloneDelta(base);
  merged.ownerDigest = top.ownerDigest || base.ownerDigest;
  for (const addr of top.closed) {
    merged.closed.add(addr);
    merged.opened.delete(addr);
    merged.pinned.delete(addr);
    merged.frameOps.delete(addr);
  }
  for (const [addr, p] of top.opened) {
    merged.closed.delete(addr);
    merged.opened.set(addr, { ...p });
  }
  for (const [addr, pin] of top.pinned) merged.pinned.set(addr, pin);
  for (const [addr, op] of top.frameOps) merged.frameOps.set(addr, cloneFrameOp(op));
  if (top.focused !== '') merged.focused = top.focused;
  if (top.stageFocus !== null) merged.stageFocus = top.stageFocus;
  const maxSeq = Math.max(base.seq, top.seq);
  if (maxSeq > nextDeltaSeq) nextDeltaSeq = maxSeq;
  merged.seq = maxSeq;
  merged.held = base.held === true || top.held === true;
  merged.dirty = merged.opened.size > 0
    || merged.closed.size > 0
    || merged.pinned.size > 0
    || merged.focused !== ''
    || merged.frameOps.size > 0
    || merged.stageFocus !== null;
  return merged;
}

/** Non-held delta effective for overlay/merge/push (held ambiguous delta is invisible here). */
function effectiveDeltaFor(owner: string): PendingDelta | null {
  if (owner === '') return null;
  const fly = inFlightDelta && inFlightDelta.ownerDigest === owner && inFlightDelta.dirty && !inFlightDelta.held ? inFlightDelta : null;
  const cur = pendingDelta.ownerDigest === owner && pendingDelta.dirty && !pendingDelta.held ? pendingDelta : null;
  if (fly && cur) return mergeDeltas(fly, cur);
  return cur ?? fly;
}

/** Durable delta for storage writer: includes held ambiguous intent. */
function durableDeltaFor(owner: string): PendingDelta | null {
  if (owner === '') return null;
  const fly = inFlightDelta && inFlightDelta.ownerDigest === owner && inFlightDelta.dirty ? inFlightDelta : null;
  const cur = pendingDelta.ownerDigest === owner && pendingDelta.dirty ? pendingDelta : null;
  if (fly && cur) return mergeDeltas(fly, cur);
  return cur ?? fly;
}

let signOutHooked = false;
function ensureSignOutHook(): void {
  if (signOutHooked) return;
  signOutHooked = true;
  onSignOutBegin(() => {
    bumpDeskWipeEpoch();
    putRunId += 1;
    putFlight = null;
    putFlightRunId = -1;
    pullFlight = null;
    pendingDelta = emptyDelta('');
    inFlightDelta = null;
    preBindOps = [];
    activePullCount = 0;
    activePullGen = -1;
    deltaHydratedFor = '';
    prevCommittedStage = null;
    directSeedBaseline = null;
    verifiedOwner = '';
    verifiedServerOwnerId = '';
    currentSessionDigest = '';
    localCacheOwnerDigest = '';
    openPageSets.clear();
    nextRemoteOrder = 0;
    committedOrder = 0;
    snapshotRevision = 0;
  });
}

function resetAccountMemory(): void {
  bumpDeskWipeEpoch();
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
  inFlightDelta = null;
  preBindOps = [];
  activePullCount = 0;
  activePullGen = -1;
  deltaHydratedFor = '';
  prevCommittedStage = null;
  directSeedBaseline = null;
  currentSessionDigest = '';
  verifiedOwner = '';
  verifiedServerOwnerId = '';
  localCacheOwnerDigest = '';
  sawSignedOut = false;
  openPageSets.clear();
  nextRemoteOrder = 0;
  committedOrder = 0;
  snapshotRevision = 0;
}

export function desktopSyncEpoch(): number { return syncEpoch; }
export function desktopSyncDeltaSeq(): number { return pendingDelta.dirty && pendingDelta.ownerDigest !== '' ? pendingDelta.seq : 0; }
export function desktopSnapshotRevision(): number { return snapshotRevision; }
/** Record the authoritative open-page set for an owner (from persisted pages or a committed remote snapshot). */
export function notePagesOpenSet(ownerDigest: string, addresses: readonly string[]): void {
  const key = typeof ownerDigest === 'string' ? ownerDigest : '';
  const set = new Set<string>();
  for (const raw of addresses) {
    if (typeof raw !== 'string') continue;
    const addr = canonical(raw);
    if (addr !== '' && addr.length <= 2048) set.add(addr);
  }
  openPageSets.set(key, set);
}
/** Ensure a restored local desk has an open-page set for deletion fencing without overwriting a fuller snapshot set. */
export function ensurePagesOpenSet(ownerDigest: string, addresses: readonly string[]): void {
  if (typeof ownerDigest !== 'string' || ownerDigest === '' || openPageSets.has(ownerDigest)) return;
  notePagesOpenSet(ownerDigest, addresses);
}
export function syncedAccountDigest(): string { return pulled && pulled.gen === accountGeneration() && !sealingBlocked() ? pulled.digest : ''; }
export function sessionOwnerDigest(): string { return !sealingBlocked() ? currentSessionDigest : ''; }
export function verifiedOwnerDigest(): string { return !sealingBlocked() ? verifiedOwner : ''; }
/** Confirm a local cache already tagged with the signed-in account's digest (e.g. offline cold start). */
export function confirmVerifiedLocalOwner(digest: string): void {
  if (!sealingBlocked() && digest !== '' && (currentSessionDigest === '' || currentSessionDigest === digest)) {
    currentSessionDigest = digest;
    verifiedOwner = digest;
  }
}
export function cachedRemoteDesktop(): { gen: number; digest: string; remote: ParsedRemoteDesktop } | null {
  return pulled && pulled.gen === accountGeneration() && !sealingBlocked() ? pulled : null;
}
export function activeOwnerDigest(): string {
  return verifiedOwner || currentSessionDigest || pullFlight?.digest || localCacheOwnerDigest || '';
}
export function noteLocalOwnerDigest(digest: string): void {
  if (typeof digest === 'string' && digest !== '') localCacheOwnerDigest = digest;
}
export function setLocalCacheOwnerDigest(digest: string): void {
  localCacheOwnerDigest = typeof digest === 'string' ? digest : '';
}
export function hasPendingDesktopDelta(): boolean {
  const owner = verifiedOwner || currentSessionDigest;
  if (owner !== '') return effectiveDeltaFor(owner) !== null;
  return pendingDelta.dirty && pendingDelta.ownerDigest !== '' && !pendingDelta.held;
}

/** True when the current owner has a persisted held (ambiguous ACK) delta awaiting explicit reapply/discard. */
export function desktopHasAmbiguousDelta(): boolean {
  const owner = verifiedOwner || currentSessionDigest;
  const heldFor = (d: PendingDelta | null, o: string): boolean =>
    !!d && d.dirty && d.held === true && (o === '' || d.ownerDigest === o);
  if (heldFor(inFlightDelta, owner)) return true;
  if (heldFor(pendingDelta, owner)) return true;
  return false;
}

async function readPagesOwnerStrict(
  storage: Storage | undefined,
): Promise<{ kind: 'ok'; ownerDigest: string } | { kind: 'missing' } | { kind: 'oversize' } | { kind: 'error'; refused: boolean }> {
  const res = await readJsonStrict(storage, PAGES_FILE, PAGES_OWNER_MAX_BYTES);
  if (res.kind !== 'ok') return res;
  try {
    const raw = JSON.parse(res.text) as { ownerDigest?: unknown } | null;
    return { kind: 'ok', ownerDigest: typeof raw?.ownerDigest === 'string' ? raw.ownerDigest : '' };
  } catch {
    return { kind: 'ok', ownerDigest: '' };
  }
}

/** Hydrate persisted owner-tagged `pendingDelta` inside the caller's serialized `deltaSaveChain` turn.
 *  NEVER latches `deltaHydratedFor` on refused or I/O read errors so later calls retry cleanly. */
async function hydratePersistedDeltaLocked(
  storage: Storage | undefined,
  ownerDigest: string,
  gen: number,
  run: number,
  opts: { removeMismatch?: boolean } = {},
): Promise<{ ok: boolean; refused: boolean }> {
  const removeMismatch = opts.removeMismatch !== false;
  if (!storage || ownerDigest === '' || sealingBlocked() || gen !== accountGeneration() || run !== putRunId) {
    return { ok: false, refused: false };
  }
  if (deltaHydratedFor === ownerDigest) return { ok: true, refused: false };
  const res = await readJsonStrict(storage, DESK_SYNC_DELTA_FILE, DESK_SYNC_DELTA_MAX_BYTES);
  if (sealingBlocked() || gen !== accountGeneration() || run !== putRunId) return { ok: false, refused: false };
  if (res.kind === 'error') return { ok: false, refused: res.refused };
  if (res.kind === 'oversize') {
    if (!removeMismatch) return { ok: false, refused: false };
    try { await storage.fs.rm(DESK_SYNC_DELTA_FILE); } catch { /* absent */ }
    deltaHydratedFor = ownerDigest;
    return { ok: true, refused: false };
  }
  if (res.kind === 'missing') {
    if (removeMismatch) deltaHydratedFor = ownerDigest;
    return { ok: true, refused: false };
  }
  let raw: unknown;
  try { raw = JSON.parse(res.text); } catch {
    if (!removeMismatch) return { ok: false, refused: false };
    try { await storage.fs.rm(DESK_SYNC_DELTA_FILE); } catch { /* absent */ }
    deltaHydratedFor = ownerDigest;
    return { ok: true, refused: false };
  }
  const loaded = decodeDelta(raw);
  if (!loaded || loaded.ownerDigest !== ownerDigest) {
    if (!removeMismatch) return { ok: false, refused: false };
    try { await storage.fs.rm(DESK_SYNC_DELTA_FILE); } catch { /* absent */ }
    deltaHydratedFor = ownerDigest;
    return { ok: true, refused: false };
  }
  deltaHydratedFor = ownerDigest;
  if (loaded.seq > nextDeltaSeq) nextDeltaSeq = loaded.seq;
  if (pendingDelta.ownerDigest !== ownerDigest || !pendingDelta.dirty) {
    pendingDelta = loaded;
  } else {
    pendingDelta = mergeDeltas(loaded, pendingDelta);
  }
  return { ok: true, refused: false };
}

function enqueueDeltaWrite(storage: Storage | undefined, gen: number): void {
  if (!storage || sealingBlocked() || gen !== accountGeneration()) return;
  const run = putRunId;
  const step = async (): Promise<void> => {
    if (sealingBlocked() || gen !== accountGeneration() || run !== putRunId) return;
    const owner = pendingDelta.ownerDigest || inFlightDelta?.ownerDigest || '';
    if (owner !== '' && deltaHydratedFor !== owner) {
      const hyd = await hydratePersistedDeltaLocked(storage, owner, gen, run, { removeMismatch: verifiedOwner === owner });
      if (!hyd.ok || sealingBlocked() || gen !== accountGeneration() || run !== putRunId) return;
    }
    const snapshot = owner !== '' ? durableDeltaFor(owner) : null;
    if (!snapshot || !snapshot.dirty) {
      try { await storage.fs.rm(DESK_SYNC_DELTA_FILE); } catch { /* absent */ }
      return;
    }
    const bytes = encodeDelta(snapshot);
    if (bytes.byteLength > DESK_SYNC_DELTA_MAX_BYTES) return;
    await writeCurrent(gen, storage, DESK_SYNC_DELTA_FILE, bytes);
  };
  deltaSaveChain = deltaSaveChain.then(step, step);
}

/** Await every queued durable desktop-delta write (including writes queued while awaiting). */
export async function flushDesktopDeltaWrites(): Promise<void> {
  let prev: Promise<void>;
  do {
    prev = deltaSaveChain;
    await prev;
  } while (prev !== deltaSaveChain);
}

/** Hydrate persisted owner-tagged `pendingDelta` once per owner digest; delete mismatched/foreign files unless disabled. */
export async function hydratePersistedDelta(
  storage: Storage | undefined,
  ownerDigest: string,
  gen = accountGeneration(),
  opts: { removeMismatch?: boolean } = {},
): Promise<{ ok: boolean; refused: boolean }> {
  if (!storage || ownerDigest === '' || sealingBlocked() || gen !== accountGeneration()) {
    return { ok: false, refused: false };
  }
  if (deltaHydratedFor === ownerDigest) return { ok: true, refused: false };
  const run = putRunId;
  let result: { ok: boolean; refused: boolean } = { ok: false, refused: false };
  const step = async (): Promise<void> => {
    result = await hydratePersistedDeltaLocked(storage, ownerDigest, gen, run, opts);
  };
  const mine = deltaSaveChain.then(step, step);
  deltaSaveChain = mine;
  await mine;
  return result;
}

/** Explicitly discard the current owner's held ambiguous ACK delta (owner-tagged file only; foreign bytes untouched). */
export async function discardAmbiguousDesktopDelta(storage?: Storage): Promise<boolean> {
  const owner = verifiedOwner || currentSessionDigest || pendingDelta.ownerDigest || inFlightDelta?.ownerDigest || '';
  if (owner === '') return false;
  if (storage && deltaHydratedFor !== owner) {
    await hydratePersistedDelta(storage, owner, accountGeneration(), { removeMismatch: false });
  }
  let dropped = false;
  if (inFlightDelta && inFlightDelta.ownerDigest === owner && inFlightDelta.held === true) {
    inFlightDelta = null;
    dropped = true;
  }
  if (pendingDelta.ownerDigest === owner && pendingDelta.dirty && pendingDelta.held === true) {
    pendingDelta = emptyDelta(owner);
    dropped = true;
  }
  if (dropped) {
    enqueueDeltaWrite(storage, accountGeneration());
    await flushDesktopDeltaWrites();
  }
  return dropped;
}

/** Explicitly clear the held flag on the current owner's ambiguous delta and run normal fresh-GET conditional push. */
export async function reapplyAmbiguousDesktopDelta(storage?: Storage): Promise<boolean> {
  const owner = verifiedOwner || currentSessionDigest || pendingDelta.ownerDigest || inFlightDelta?.ownerDigest || '';
  if (owner === '') return false;
  if (storage && deltaHydratedFor !== owner) {
    await hydratePersistedDelta(storage, owner, accountGeneration(), { removeMismatch: false });
  }
  let changed = false;
  if (inFlightDelta && inFlightDelta.ownerDigest === owner && inFlightDelta.held === true) {
    inFlightDelta.held = false;
    changed = true;
  }
  if (pendingDelta.ownerDigest === owner && pendingDelta.dirty && pendingDelta.held === true) {
    pendingDelta.held = false;
    changed = true;
  }
  if (!changed) return false;
  enqueueDeltaWrite(storage, accountGeneration());
  await flushDesktopDeltaWrites();
  return syncDesktopPush(storage);
}

/** Tri-state auth identity check. NEVER maps deferred or unreadable/transient states to `signedOut`. */
export async function readAuthIdentity(opts: { allowWebProbe?: boolean; freshWeb?: boolean } = {}): Promise<AuthIdentity> {
  if (sealingBlocked()) return { kind: 'deferred' };
  const webEligible = webCookieEligible(apiOrigin());
  if (webEligible && !opts.allowWebProbe && currentSessionDigest === '' && verifiedOwner === '') return { kind: 'deferred' };
  try {
    let expectedOwnerId: string | undefined;
    if (webEligible && (await webCookieMode())) {
      const s = await probeWebSession(opts.freshWeb === true);
      if ('transient' in s) return { kind: 'unreadable' };
      if (!s.authenticated) return { kind: 'signedOut' };
      if (s.userId !== '') expectedOwnerId = s.userId;
    }
    const k = await keyState();
    if (k.state === 'absent') return { kind: 'signedOut' };
    if (k.state !== 'present' || k.digest === '') return { kind: 'unreadable' };
    const rej = rejectedDigest();
    if (rej !== '' && (rej === k.digest || (rej === 'web-cookie' && k.digest.startsWith('web-cookie:')))) {
      return { kind: 'unreadable' };
    }
    return { kind: 'signedIn', digest: k.digest, ...(expectedOwnerId ? { expectedOwnerId } : {}) };
  } catch {
    return { kind: 'unreadable' };
  }
}

function ownerMatchesServer(auth: Extract<AuthIdentity, { kind: 'signedIn' }>, remoteOwnerId: string): boolean {
  if (auth.expectedOwnerId && remoteOwnerId !== auth.expectedOwnerId) return false;
  if (verifiedServerOwnerId !== '' && remoteOwnerId !== verifiedServerOwnerId) return false;
  return true;
}

function ensureDeltaOwner(ownerOverride?: string): PendingDelta {
  ensureSignOutHook();
  const owner = ownerOverride || verifiedOwner || currentSessionDigest;
  if (pendingDelta.ownerDigest !== owner) {
    pendingDelta = emptyDelta(owner);
  }
  return pendingDelta;
}

/** Apply ONLY post-sign-in verified page deltas on top of a clean page list (never adopting untagged pages). */
export function applyPendingPageDelta(
  basePages: readonly Page[],
  baseRecency: readonly string[],
): { pages: Page[]; recency: string[] } {
  const owner = verifiedOwner || currentSessionDigest;
  const eff = effectiveDeltaFor(owner);
  if (!eff) {
    return { pages: basePages.map((p) => ({ ...p })), recency: baseRecency.slice() };
  }
  const pageMap = new Map<string, Page>();
  for (const p of basePages) {
    const addr = canonical(p.address);
    if (addr === '' || (addr !== RADIO_ADDRESS && eff.closed.has(addr))) continue;
    pageMap.set(addr, { ...p, address: addr, kind: kindOf(addr) });
  }
  for (const [addr, p] of eff.opened) {
    if (addr === '' || (addr !== RADIO_ADDRESS && eff.closed.has(addr))) continue;
    pageMap.set(addr, { ...p, address: addr, kind: kindOf(addr) });
  }
  for (const [addr, pin] of eff.pinned) {
    const ex = pageMap.get(addr);
    if (ex) pageMap.set(addr, { ...ex, pinned: pin });
  }
  const recency: string[] = [];
  const pushRec = (raw: string) => {
    const c = canonical(raw);
    if (pageMap.has(c) && !recency.includes(c)) recency.push(c);
  };
  if (eff.focused !== '') pushRec(eff.focused);
  for (const [addr] of [...eff.opened.entries()].reverse()) pushRec(addr);
  for (const r of baseRecency) pushRec(r);
  for (const addr of pageMap.keys()) pushRec(addr);
  return { pages: [...pageMap.values()], recency };
}

/** Overlay pending same-owner delta onto a remote desktop snapshot for `web-stage.ts` `restore()` (B4). */
export function overlayPendingDelta(remote: ParsedRemoteDesktop, ownerDigest: string): ParsedRemoteDesktop {
  const eff = effectiveDeltaFor(ownerDigest);
  if (!eff) return remote;
  const merged = mergeDeltaOntoRemote(remote, eff);
  return parseServerDesktopState({
    owner_id: remote.ownerId,
    revision: remote.revision,
    windows: merged.windows,
    active_window_id: merged.active_window_id,
  });
}

/** Overlay pending frameOps onto a same-owner local desktop snapshot when remote has `hasExact: false`. */
export function overlayPendingFramesOnLocal(
  saved: { frames: DeskFrame[]; focus: string; minimized: string[]; maximized: string; maxSaved: DeskFrame[] },
  ownerDigest: string,
  viewport: Viewport,
): { frames: DeskFrame[]; focus: string; minimized: string[]; maximized: string; maxSaved: DeskFrame[] } {
  const eff = effectiveDeltaFor(ownerDigest);
  if (!eff) return saved;
  const frameMap = new Map<string, DeskFrame>();
  for (const f of saved.frames) frameMap.set(canonical(f.address), { ...f, address: canonical(f.address) });
  const minSet = new Set(saved.minimized.map(canonical));
  let maxAddr = saved.maximized ? canonical(saved.maximized) : '';
  const maxSavedMap = new Map<string, DeskFrame>();
  for (const s of saved.maxSaved) maxSavedMap.set(canonical(s.address), { ...s, address: canonical(s.address) });

  for (const addr of eff.closed) {
    frameMap.delete(addr);
    minSet.delete(addr);
    if (maxAddr === addr) maxAddr = '';
    maxSavedMap.delete(addr);
  }
  for (const [addr, op] of eff.frameOps) {
    const prevZ = frameMap.get(addr)?.z ?? frameMap.size;
    frameMap.set(addr, clampFrame({ address: addr, x: op.x, y: op.y, w: op.w, h: op.h, z: prevZ }, viewport));
    if (op.mode === 'minimized') { minSet.add(addr); if (maxAddr === addr) maxAddr = ''; }
    else if (op.mode === 'maximized') {
      minSet.delete(addr);
      maxAddr = addr;
      if (op.restored) maxSavedMap.set(addr, clampFrame({ address: addr, x: op.restored.x, y: op.restored.y, w: op.restored.width, h: op.restored.height, z: 0 }, viewport));
    } else {
      minSet.delete(addr);
      if (maxAddr === addr) maxAddr = '';
      maxSavedMap.delete(addr);
    }
  }
  const frames = [...frameMap.values()].sort((a, b) => a.z - b.z).map((f, i) => ({ ...f, z: i }));
  const focus = eff.stageFocus !== null && eff.stageFocus !== '' && frameMap.has(eff.stageFocus)
    ? eff.stageFocus
    : saved.focus;
  return {
    frames,
    focus,
    minimized: [...minSet].filter((a) => frameMap.has(a)),
    maximized: maxAddr !== '' && frameMap.has(maxAddr) && !minSet.has(maxAddr) ? maxAddr : '',
    maxSaved: maxAddr !== '' && maxSavedMap.has(maxAddr) ? [maxSavedMap.get(maxAddr)!] : [],
  };
}

/** Seed a one-time baseline for unkeyed direct callers (`restore()` -> `commit()` without `appliedToken`).
 *  Never overwrites an existing baseline for the same owner on resize `restore()`. */
export function seedDirectBaseline(stage: DeskStageState, ownerDigest: string): void {
  if (ownerDigest === '') return;
  if (prevCommittedStage && prevCommittedStage.ownerDigest === ownerDigest) return;
  if (directSeedBaseline && directSeedBaseline.ownerDigest === ownerDigest) return;
  const snap = snapshotStage(stage);
  directSeedBaseline = { ownerDigest, windows: snap.windows, focus: snap.focus };
}

function applyPageOpToDelta(
  d: PendingDelta,
  op: 'open' | 'close' | 'focus' | 'pin' | 'reopen',
  data: { page?: Page; address?: string; pinned?: boolean; openerFocus?: string },
): void {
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
    d.frameOps.delete(addr);
    if (d.focused === addr) d.focused = data.openerFocus ? canonical(data.openerFocus) : '';
    if (d.stageFocus && canonical(d.stageFocus) === addr) d.stageFocus = d.focused;
  } else if (op === 'focus') {
    const addr = data.address ? canonical(data.address) : '';
    if (addr === '') return;
    d.focused = addr;
    if (d.stageFocus !== null) d.stageFocus = addr;
  } else if (op === 'pin') {
    const addr = data.address ? canonical(data.address) : '';
    if (addr === '') return;
    d.pinned.set(addr, data.pinned === true);
    const opened = d.opened.get(addr);
    if (opened) d.opened.set(addr, { ...opened, pinned: data.pinned === true });
  }
}

function replayPreBindOps(gen: number, storage: Storage | undefined, persistNow: boolean): void {
  if (preBindOps.length === 0) return;
  const owner = verifiedOwner || currentSessionDigest;
  if (owner === '') return;
  const queued = preBindOps;
  preBindOps = [];
  const matching = queued.filter((e) => e.gen === gen && (e.tag === '' || e.tag === owner));
  if (matching.length === 0) return;
  const d = ensureDeltaOwner(owner);
  for (const e of matching) applyPageOpToDelta(d, e.op, e.data);
  bumpDeltaSeq(d);
  if (persistNow && d.ownerDigest !== '') enqueueDeltaWrite(storage, gen);
}

function noteOpenSetOp(ownerDigest: string, op: 'open' | 'close' | 'focus' | 'pin' | 'reopen', address: string | undefined): void {
  const set = openPageSets.get(ownerDigest);
  if (!set || !address) return;
  const addr = canonical(address);
  if (addr === '' || addr.length > 2048) return;
  if (op === 'close') set.delete(addr);
  else if (op === 'open' || op === 'reopen') set.add(addr);
}

/** Record an open-page mutation synchronously (zero timers, zero fetches, durable when signed in).
 *  `stateOwner` is the provenance of the visible pages snapshot (persisted PAGES_FILE owner or applied remote digest).
 *  A foreign-owned visible snapshot can never write into the newly bound session's pending delta or persisted file. */
export function notePageOp(
  op: 'open' | 'close' | 'focus' | 'pin' | 'reopen',
  data: { page?: Page; address?: string; pinned?: boolean; openerFocus?: string },
  _pages: readonly Page[],
  _recency: readonly string[],
  gen: number,
  storage?: Storage,
  stateOwner = '',
): void {
  if (sealingBlocked() || gen !== accountGeneration()) return;
  ensureSignOutHook();
  const owner = verifiedOwner || currentSessionDigest;
  const provenance = typeof stateOwner === 'string' ? stateOwner : '';
  if (owner !== '') {
    if (provenance !== '' && provenance !== owner) return;
    if (preBindOps.length > 0) replayPreBindOps(gen, storage, false);
    const d = ensureDeltaOwner();
    applyPageOpToDelta(d, op, data);
    bumpDeltaSeq(d);
    noteOpenSetOp(owner, op, data.address ?? data.page?.address);
    if (d.ownerDigest !== '') enqueueDeltaWrite(storage, gen);
    return;
  }
  if (provenance !== '' && provenance !== localCacheOwnerDigest) return;
  // Offline/cold-start provisional owner: a tagged local cache (PAGES_FILE or
  // desk-frames.json) is sufficient provenance for its own edits. Record the
  // op into the durable owner-tagged delta immediately rather than waiting in
  // memory-only preBindOps, so a 503 cold start never loses close/open edits.
  if (!sawSignedOut && !sawOwnerMismatch
    && localCacheOwnerDigest !== ''
    && (currentSessionDigest === '' || currentSessionDigest === localCacheOwnerDigest)
    && provenance === localCacheOwnerDigest) {
    const d = ensureDeltaOwner(localCacheOwnerDigest);
    applyPageOpToDelta(d, op, data);
    bumpDeltaSeq(d);
    noteOpenSetOp(localCacheOwnerDigest, op, data.address ?? data.page?.address);
    if (d.ownerDigest !== '') enqueueDeltaWrite(storage, gen);
    return;
  }
  // Unknown owner: buffer only untagged early pull taps; never adopt foreign provenance.
  if (!sawSignedOut && !sawOwnerMismatch
    && activePullCount > 0 && activePullGen === gen
    && provenance === ''
    && preBindOps.length < MAX_PRE_BIND_OPS) {
    preBindOps.push({
      gen,
      tag: '',
      op,
      data: { ...data, ...(data.page ? { page: { ...data.page } } : {}) },
    });
  }
}

/** Diff a committed Web stage per-window against `prevCommittedStage` (commit-to-commit, zero viewport re-clamping).
 *  The first commit for a new applied generation is passive (zero delta, zero PUTs, no disk clobber). */
export function noteWebStageChanged(
  storage: Storage | undefined,
  stage: DeskStageState,
  viewport: Viewport,
  gen: number,
  opts: { appliedToken?: number; loadedOwnerDigest?: string } = {},
): { changed: boolean; passive: boolean } {
  if (sealingBlocked() || gen !== accountGeneration()) return { changed: false, passive: false };
  const fallbackOwner = !sawSignedOut
    && !sawOwnerMismatch
    && opts.loadedOwnerDigest
    && (currentSessionDigest === '' || currentSessionDigest === opts.loadedOwnerDigest)
    ? opts.loadedOwnerDigest
    : '';
  const owner = verifiedOwner || fallbackOwner;
  if (owner === '') return { changed: false, passive: false };
  if (opts.loadedOwnerDigest && opts.loadedOwnerDigest !== owner) return { changed: false, passive: false };
  if (preBindOps.length > 0 && (owner === verifiedOwner || owner === currentSessionDigest)) {
    replayPreBindOps(gen, storage, false);
  }
  const nextSnap = snapshotStage(stage);

  if (opts.appliedToken !== undefined) {
    if (!prevCommittedStage || prevCommittedStage.ownerDigest !== owner || prevCommittedStage.appliedToken !== opts.appliedToken) {
      prevCommittedStage = { ownerDigest: owner, appliedToken: opts.appliedToken, ...nextSnap };
      return { changed: false, passive: true };
    }
  } else if (!prevCommittedStage || prevCommittedStage.ownerDigest !== owner) {
    if (directSeedBaseline && directSeedBaseline.ownerDigest === owner) {
      prevCommittedStage = {
        ownerDigest: owner,
        appliedToken: -1,
        windows: cloneWindowSnapMap(directSeedBaseline.windows),
        focus: directSeedBaseline.focus,
      };
    } else {
      // Never synthesize a baseline from `pulled.remote` when the UI has not reloaded (prevents signed-out leak).
      prevCommittedStage = { ownerDigest: owner, appliedToken: -1, ...nextSnap };
      return { changed: false, passive: true };
    }
  }

  const maxRect = maximizedFrameGeometry(viewport);
  const fillGeom = intGeometry(maxRect.x, maxRect.y, maxRect.w, maxRect.h);

  // Walk deletions before survivors. A missing window is a real close only when it is not still
  // referenced by this stage and not still open in the owner's authoritative page set; otherwise
  // this is a partial/limited view and must not delete unrelated windows (nor prune the cache).
  const removed: string[] = [];
  for (const addr of prevCommittedStage.windows.keys()) {
    if (!nextSnap.windows.has(addr)) removed.push(addr);
  }
  if (removed.length > 0) {
    const openSet = openPageSets.get(owner);
    const stillReferenced = (addr: string): boolean =>
      addr === RADIO_ADDRESS
      || (openSet !== undefined && openSet.has(addr))
      || (Array.isArray(stage.minimized) && stage.minimized.includes(addr))
      || (stage.maximized === addr)
      || (Array.isArray(stage.maxSaved) && stage.maxSaved.some((f) => canonical(f.address) === addr))
      || (Array.isArray(stage.floatFrames) && stage.floatFrames.some((f) => canonical(f.address) === addr));
    if (stage.frames.length === 0 || removed.some(stillReferenced)) {
      return { changed: false, passive: true };
    }
  }

  const d = ensureDeltaOwner(owner);
  let changed = false;
  for (const addr of removed) {
    applyPageOpToDelta(d, 'close', { address: addr, openerFocus: nextSnap.focus });
    changed = true;
  }

  for (const [addr, cur] of nextSnap.windows) {
    const prev = prevCommittedStage.windows.get(addr);
    if (!prev) {
      const remoteWin = pulled?.digest === owner ? pulled.remote.byAddress.get(addr) : undefined;
      if (remoteWin && remoteWin.app_context?.has_geometry !== true && !d.opened.has(addr)) {
        prevCommittedStage.windows.set(addr, cloneFrameOp(cur));
        continue;
      }
      d.frameOps.set(addr, cloneFrameOp(cur));
      changed = true;
      continue;
    }
    const modeChanged = cur.mode !== prev.mode;
    const restoredChanged = cur.mode === 'maximized' && !geomEq(cur.restored, prev.restored);
    let geomChanged: boolean;
    if (cur.mode === 'maximized' && !modeChanged) {
      const curGeom = intGeometry(cur.x, cur.y, cur.w, cur.h);
      geomChanged = !geomEq(curGeom, fillGeom) && (cur.x !== prev.x || cur.y !== prev.y || cur.w !== prev.w || cur.h !== prev.h);
    } else {
      geomChanged = cur.x !== prev.x || cur.y !== prev.y || cur.w !== prev.w || cur.h !== prev.h;
    }
    if (modeChanged || geomChanged || restoredChanged) {
      d.frameOps.set(addr, cloneFrameOp(cur));
      changed = true;
    }
  }

  if (nextSnap.focus !== '' && nextSnap.focus !== prevCommittedStage.focus) {
    d.stageFocus = nextSnap.focus;
    d.focused = nextSnap.focus;
    changed = true;
  }

  prevCommittedStage = {
    ownerDigest: owner,
    appliedToken: prevCommittedStage.appliedToken,
    windows: nextSnap.windows,
    focus: nextSnap.focus,
  };
  if (changed) {
    bumpDeltaSeq(d);
    enqueueDeltaWrite(storage, gen);
  }
  return { changed, passive: false };
}

/** Single-flight generation-fenced GET /api/desktop/state for the signed-in account.
 *  Let-go safe: if the answer holding `pullFlight` is let go, waiting answers clear the flight and retry. */
export async function pullDesktopState(
  storage: Storage | undefined,
  opts: { allowWebProbe?: boolean; force?: boolean } = {},
): Promise<{ digest: string; remote: ParsedRemoteDesktop; rev: number } | null> {
  ensureSignOutHook();
  const gen = accountGeneration();
  const pullTrackRun = putRunId;
  let boundInPull = false;
  activePullCount += 1;
  activePullGen = gen;

  try {
    for (;;) {
      const myRun = putRunId;
      const auth = await readAuthIdentity({ allowWebProbe: opts.allowWebProbe === true });
      if (gen !== accountGeneration() || sealingBlocked() || myRun !== putRunId) return null;
      if (auth.kind === 'signedOut') {
        sawSignedOut = true;
        preBindOps = [];
        return null;
      }
      if (auth.kind !== 'signedIn') {
        return null;
      }

      if (currentSessionDigest !== '' && currentSessionDigest !== auth.digest) {
        resetAccountMemory();
      }
      const activeRun = putRunId;
      if (!opts.force && pulled && pulled.gen === gen && pulled.digest === auth.digest) {
        boundInPull = true;
        return { digest: auth.digest, remote: pulled.remote, rev: pulled.rev };
      }
      if (!opts.force && pullFlight && pullFlight.gen === gen && pullFlight.digest === auth.digest && pullFlight.runId === activeRun) {
        const joined = await pullFlight.p;
        if (gen !== accountGeneration() || sealingBlocked() || activeRun !== putRunId) return null;
        if (joined.ok) {
          boundInPull = true;
          if (joined.rev === snapshotRevision) return { digest: joined.digest, remote: joined.remote, rev: joined.rev };
          continue;
        }
        if (joined.stale || joined.refused) continue;
        return null;
      }

      // Bind `currentSessionDigest` for post-sign-in intentional page ops, but keep `verifiedOwner` empty until
      // local tagged provenance matches OR initial GET resolves.
      currentSessionDigest = auth.digest;
      boundInPull = true;
      if (pendingDelta.ownerDigest !== auth.digest) {
        pendingDelta = emptyDelta(auth.digest);
        deltaHydratedFor = '';
      }

      let p!: Promise<PullOutcome>;
      p = (async (): Promise<PullOutcome> => {
        try {
          // Offline Web cookie cold start: verify already-tagged local cache BEFORE GET so a 503 GET still enables offline drags.
          if (verifiedOwner !== auth.digest) {
            const preDesk = await loadDesktopStrict(storage, { width: 1440, height: 900 });
            if (gen !== accountGeneration() || sealingBlocked() || activeRun !== putRunId) return { ok: false, refused: false };
            if (preDesk.kind === 'error' && preDesk.refused) return { ok: false, refused: true };
            const prePages = await readPagesOwnerStrict(storage);
            if (gen !== accountGeneration() || sealingBlocked() || activeRun !== putRunId) return { ok: false, refused: false };
            if (prePages.kind === 'error' && prePages.refused) return { ok: false, refused: true };
            if ((preDesk.kind === 'ok' && preDesk.data.ownerDigest === auth.digest)
              || (preDesk.kind === 'missing' && prePages.kind === 'ok' && prePages.ownerDigest === auth.digest)) {
              confirmVerifiedLocalOwner(auth.digest);
            }
          }

          const hyd = await hydratePersistedDelta(storage, auth.digest, gen);
          if (gen !== accountGeneration() || sealingBlocked() || activeRun !== putRunId) return { ok: false, refused: false };
          if (!hyd.ok) return { ok: false, refused: hyd.refused };

          replayPreBindOps(gen, storage, verifiedOwner === auth.digest);

          const order = ++nextRemoteOrder;
          const reply = await authedJSON(DESKTOP_STATE_PATH, { method: 'GET' });
          if (gen !== accountGeneration() || sealingBlocked() || activeRun !== putRunId) return { ok: false, refused: false };
          if (order <= committedOrder) return { ok: false, refused: false, stale: true };
          const parsed = parseServerDesktopState(reply.body);
          if (!ownerMatchesServer(auth, parsed.ownerId)) {
            resetAccountMemory();
            sawOwnerMismatch = true;
            return { ok: false, refused: false };
          }

          const localDeskStrict = await loadDesktopStrict(storage, { width: 1440, height: 900 });
          if (gen !== accountGeneration() || sealingBlocked() || activeRun !== putRunId) return { ok: false, refused: false };
          if (order <= committedOrder) return { ok: false, refused: false, stale: true };
          if (localDeskStrict.kind === 'error') {
            return { ok: false, refused: localDeskStrict.refused };
          }
          sawOwnerMismatch = false;
          if (parsed.ownerId !== '') verifiedServerOwnerId = parsed.ownerId;
          const untaggedOrForeignDesk = localDeskStrict.kind === 'oversize'
            || (localDeskStrict.kind === 'ok' && localDeskStrict.data.ownerDigest !== auth.digest);
          const wasUnverified = verifiedOwner === '';
          sawSignedOut = false;

          let effectiveRemote = parsed;
          if (parsed.hasExact) {
            committedOrder = order;
            const rev = ++snapshotRevision;
            if (untaggedOrForeignDesk || wasUnverified) bumpDeskWipeEpoch();
            verifiedOwner = auth.digest;
            if (pendingDelta.dirty && pendingDelta.ownerDigest === auth.digest) {
              enqueueDeltaWrite(storage, gen);
            }
            const eff = effectiveDeltaFor(auth.digest);
            if (eff) {
              const mergedPayload = mergeDeltaOntoRemote(parsed, eff);
              effectiveRemote = parseServerDesktopState({
                owner_id: parsed.ownerId,
                revision: parsed.revision,
                windows: mergedPayload.windows,
                active_window_id: mergedPayload.active_window_id,
              });
            }
            passthrough = effectiveRemote.passthrough.map(cloneWindow);
            byAddress = new Map([...effectiveRemote.byAddress.entries()].map(([k, v]) => [k, cloneWindow(v)]));
            pulled = { gen, digest: auth.digest, remote: effectiveRemote, rev };
            notePagesOpenSet(auth.digest, effectiveRemote.pages.map((p) => p.address));
            lastSyncedSig = remoteSignature(parsed);
            const effSig = remoteSignature(effectiveRemote);
            const cacheEpoch = currentDeskWipeEpoch();
            // Always overwrite DESK_FRAMES_FILE even when framed list becomes empty.
            await saveDesktopCache(storage, gen, effectiveRemote.frames, effectiveRemote.focus, effectiveRemote.minimized, effectiveRemote.maximized, effectiveRemote.maxSaved, auth.digest, cacheEpoch);
            if (gen !== accountGeneration() || sealingBlocked() || activeRun !== putRunId) return { ok: false, refused: false };
            if (order !== committedOrder && pulled) {
              return { ok: true, digest: pulled.digest, remote: pulled.remote, rev: pulled.rev, order };
            }
            localCacheOwnerDigest = auth.digest;
            if (effSig !== lastAppliedSig) {
              lastAppliedSig = effSig;
              syncEpoch += 1;
            }
          } else {
            if (untaggedOrForeignDesk) {
              await wipeDeskFrames(storage);
              if (gen !== accountGeneration() || sealingBlocked() || activeRun !== putRunId) return { ok: false, refused: false };
              if (order <= committedOrder) return { ok: false, refused: false, stale: true };
            }
            committedOrder = order;
            const rev = ++snapshotRevision;
            passthrough = parsed.passthrough.map(cloneWindow);
            byAddress.clear();
            pulled = { gen, digest: auth.digest, remote: parsed, rev };
            notePagesOpenSet(auth.digest, parsed.pages.map((p) => p.address));
            lastSyncedSig = remoteSignature(parsed);
            if (untaggedOrForeignDesk) {
              localCacheOwnerDigest = auth.digest;
            } else {
              if (wasUnverified) bumpDeskWipeEpoch();
              localCacheOwnerDigest = localDeskStrict.kind === 'ok' ? localDeskStrict.data.ownerDigest : auth.digest;
            }
            verifiedOwner = auth.digest;
            if (pendingDelta.dirty && pendingDelta.ownerDigest === auth.digest) {
              enqueueDeltaWrite(storage, gen);
            }
            if (lastAppliedSig !== lastSyncedSig) {
              lastAppliedSig = lastSyncedSig;
              syncEpoch += 1;
            }
          }
          const rev = pulled && pulled.gen === gen && pulled.digest === auth.digest ? pulled.rev : snapshotRevision;
          return { ok: true, digest: auth.digest, remote: effectiveRemote, rev, order };
        } catch (e) {
          return { ok: false, refused: refusedHere(e) };
        } finally {
          if (pullFlight?.p === p) pullFlight = null;
        }
      })();
      pullFlight = { gen, digest: auth.digest, runId: activeRun, p };
      const outcome = await p;
      if (outcome.ok) return { digest: outcome.digest, remote: outcome.remote, rev: outcome.rev };
      if (outcome.stale) {
        if (opts.force) return null;
        continue;
      }
      if (outcome.refused) return null;
      return null;
    }
  } finally {
    if (putRunId === pullTrackRun) {
      activePullCount = Math.max(0, activePullCount - 1);
      if (activePullCount === 0 && !boundInPull && verifiedOwner === '' && currentSessionDigest === '') {
        preBindOps = preBindOps.filter((e) => e.tag !== '');
      }
    }
  }
}

/** Contract-awaited push: verify fresh auth & server `owner_id`, GET latest remote (preserving Svelte + other devices' Exact windows
 *  and extra `app_context` keys), merge ONLY local delta, PUT with `driver: true`, update cached snapshot + local cache (even when empty),
 *  bump `syncEpoch` when absorbing concurrent remote changes, and drain only newly queued deltas. Let-go safe. */
export async function syncDesktopPush(
  storage: Storage | undefined,
  opts: {
    allowWebProbe?: boolean;
    localPages?: { pages: readonly Page[]; recency: readonly string[]; ownerDigest: string; verified?: boolean };
  } = {},
): Promise<boolean> {
  ensureSignOutHook();
  const gen = accountGeneration();
  let conflictRetries = 0;
  const MAX_PUSH_CONFLICT_RETRIES = 4;

  for (;;) {
    const myRun = putRunId;
    if (putFlight && putFlightRunId === myRun) {
      const joined = await putFlight;
      if (gen !== accountGeneration() || sealingBlocked() || myRun !== putRunId) return false;
      if (joined.refused) continue;
      if (!pendingDelta.dirty) return joined.ok;
    }

    let run!: Promise<PutOutcome>;
    run = (async (): Promise<PutOutcome> => {
      const authPre = await readAuthIdentity({ allowWebProbe: opts.allowWebProbe !== false, freshWeb: true });
      if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
      if (authPre.kind === 'signedOut') {
        sawSignedOut = true;
        preBindOps = [];
        return { ok: false, refused: false };
      }
      if (authPre.kind !== 'signedIn') return { ok: false, refused: false };
      if (currentSessionDigest !== '' && currentSessionDigest !== authPre.digest) {
        resetAccountMemory();
        return { ok: false, refused: false };
      }
      if (sawOwnerMismatch) return { ok: false, refused: false };
      if (deltaHydratedFor !== authPre.digest) {
        const hyd = await hydratePersistedDelta(storage, authPre.digest, gen);
        if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
        if (!hyd.ok) return { ok: false, refused: hyd.refused };
      }
      if (preBindOps.length > 0 && (verifiedOwner === authPre.digest || currentSessionDigest === authPre.digest)) {
        replayPreBindOps(gen, storage, verifiedOwner === authPre.digest);
      }
      if (pendingDelta.ownerDigest === authPre.digest && pendingDelta.dirty && pendingDelta.held === true) {
        return { ok: false, refused: false };
      }

      let ok = true;
      let pendingAckBaseRevision: string | null = null;
      let ackReconcileRetries = 0;
      const MAX_UNCONFIRMED_ACK_RECONCILES = 4;
      while (pendingDelta.dirty) {
        if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
        const auth = await readAuthIdentity({ allowWebProbe: opts.allowWebProbe !== false, freshWeb: true });
        if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
        if (auth.kind === 'signedOut') {
          sawSignedOut = true;
          preBindOps = [];
          return { ok: false, refused: false };
        }
        if (auth.kind !== 'signedIn') return { ok: false, refused: false };
        if (currentSessionDigest !== '' && currentSessionDigest !== auth.digest) {
          resetAccountMemory();
          return { ok: false, refused: false };
        }
        if (pendingDelta.ownerDigest !== auth.digest) {
          pendingDelta = emptyDelta(auth.digest);
          return { ok: false, refused: false };
        }
        if (pendingDelta.held === true) return { ok: false, refused: false };

        const applying = cloneDelta(pendingDelta);
        inFlightDelta = applying;
        pendingDelta = emptyDelta(auth.digest);

        const restoreApplying = () => {
          if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return;
          if (currentSessionDigest !== '' && currentSessionDigest !== auth.digest) return;
          inFlightDelta = null;
          pendingDelta = pendingDelta.dirty && pendingDelta.ownerDigest === auth.digest
            ? mergeDeltas(applying, pendingDelta)
            : applying;
          enqueueDeltaWrite(storage, gen);
        };

        let freshRemote: ParsedRemoteDesktop;
        const order = ++nextRemoteOrder;
        try {
          const getReply = await authedJSON(DESKTOP_STATE_PATH, { method: 'GET' });
          if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
          freshRemote = parseServerDesktopState(getReply.body);
          if (!ownerMatchesServer(auth, freshRemote.ownerId)) {
            resetAccountMemory();
            sawOwnerMismatch = true;
            return { ok: false, refused: false };
          }
        } catch (e) {
          restoreApplying();
          return { ok: false, refused: refusedHere(e) };
        }
        if (order <= committedOrder) {
          restoreApplying();
          continue;
        }
        if (freshRemote.ownerId !== '') verifiedServerOwnerId = freshRemote.ownerId;

        const freshRevision = revisionToken(freshRemote.revision);
        const freshSig = remoteSignature(freshRemote);
        const absorbedRemote = freshSig !== lastSyncedSig && (lastSyncedSig !== '' || freshRemote.hasExact);
        const payload = mergeDeltaOntoRemote(freshRemote, applying, opts.localPages);
        const exactCount = payload.windows.filter(isExactWindow).length;
        const nextSig = payloadSignature(payload);
        let commitFreshOnly = false;

        if (pendingAckBaseRevision !== null) {
          if (!freshRevision) {
            // Old server / still invalid revision: leave the ordinary durable delta for upgrade recovery; no PUT.
            restoreApplying();
            await deltaSaveChain;
            return { ok: false, refused: false };
          }
          if (freshRevision !== pendingAckBaseRevision) {
            if (nextSig !== freshSig) {
              // Ambiguous: changed revision and applying delta not absorbed (e.g. another device closed W).
              // Commit fresh remote authority WITHOUT applying delta; quarantine intent durably as held.
              const heldApplying = cloneDelta(applying);
              heldApplying.held = true;
              inFlightDelta = null;
              pendingDelta = pendingDelta.dirty && pendingDelta.ownerDigest === auth.digest
                ? mergeDeltas(heldApplying, pendingDelta)
                : heldApplying;
              pendingAckBaseRevision = null;
              committedOrder = order;
              const rev = ++snapshotRevision;
              const updatedRemote = freshRemote;
              currentSessionDigest = auth.digest;
              verifiedOwner = auth.digest;
              passthrough = updatedRemote.passthrough.map(cloneWindow);
              byAddress = new Map([...updatedRemote.byAddress.entries()].map(([k, v]) => [k, cloneWindow(v)]));
              pulled = { gen, digest: auth.digest, remote: updatedRemote, rev };
              notePagesOpenSet(auth.digest, updatedRemote.pages.map((p) => p.address));
              lastSyncedSig = freshSig;
              lastAppliedSig = freshSig;
              localCacheOwnerDigest = auth.digest;
              if (absorbedRemote) syncEpoch += 1;
              const cacheEpoch = currentDeskWipeEpoch();
              await saveDesktopCache(storage, gen, updatedRemote.frames, updatedRemote.focus, updatedRemote.minimized, updatedRemote.maximized, updatedRemote.maxSaved, auth.digest, cacheEpoch);
              if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
              enqueueDeltaWrite(storage, gen);
              await deltaSaveChain;
              return { ok: false, refused: false };
            }
            // Changed revision and applying delta absorbed/present: commit fresh remote valid revision, no PUT.
            pendingAckBaseRevision = null;
            commitFreshOnly = true;
          } else {
            // Unchanged valid base revision: PUT did not land; safe conditional retry with this fresh token.
            pendingAckBaseRevision = null;
          }
        }

        if (nextSig !== freshSig && !freshRevision) {
          // No valid fresh revision: refuse PUT fail-closed, restore durable pending delta, no commit/cache/epoch.
          restoreApplying();
          await deltaSaveChain;
          return { ok: false, refused: false };
        }
        if (exactCount === 0 && !commitFreshOnly) {
          inFlightDelta = null;
          enqueueDeltaWrite(storage, gen);
          await deltaSaveChain;
          break;
        }

        let serverRevision = commitFreshOnly ? (freshRevision as string) : freshRemote.revision;
        if (nextSig !== freshSig) {
          let putReply: { body?: unknown } | null = null;
          try {
            putReply = await authedJSON(DESKTOP_STATE_PATH, {
              method: 'PUT',
              body: { ...payload, expected_revision: freshRevision },
            });
            if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
          } catch (e) {
            if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
            if (e instanceof HTTPError && e.status === 409) {
              // Revision conflict: restore delta merged with newer local edits and loop to fresh GET.
              pendingAckBaseRevision = null;
              if (conflictRetries >= MAX_PUSH_CONFLICT_RETRIES) {
                restoreApplying();
                await deltaSaveChain;
                return { ok: false, refused: false };
              }
              conflictRetries += 1;
              restoreApplying();
              continue;
            }
            ok = false;
            restoreApplying();
            return { ok: false, refused: refusedHere(e) };
          }
          const putBody = putReply?.body && typeof putReply.body === 'object' ? putReply.body as Record<string, unknown> : null;
          const returnedRevision = revisionToken(putBody?.revision);
          if (!returnedRevision) {
            // Missing/invalid ACK: not confirmed; no snapshot/cache/syncEpoch/delta clear.
            restoreApplying();
            await deltaSaveChain;
            if (ackReconcileRetries >= MAX_UNCONFIRMED_ACK_RECONCILES) return { ok: false, refused: false };
            ackReconcileRetries += 1;
            pendingAckBaseRevision = freshRevision;
            continue;
          }
          serverRevision = returnedRevision;
          pendingAckBaseRevision = null;
        }
        if (order <= committedOrder) {
          inFlightDelta = null;
          enqueueDeltaWrite(storage, gen);
          await deltaSaveChain;
          continue;
        }

        committedOrder = order;
        const rev = ++snapshotRevision;
        inFlightDelta = null;
        const updatedRemote = commitFreshOnly
          ? freshRemote
          : parseServerDesktopState({
              owner_id: freshRemote.ownerId,
              revision: serverRevision,
              windows: payload.windows,
              active_window_id: payload.active_window_id,
            });
        currentSessionDigest = auth.digest;
        verifiedOwner = auth.digest;
        passthrough = updatedRemote.passthrough.map(cloneWindow);
        byAddress = new Map([...updatedRemote.byAddress.entries()].map(([k, v]) => [k, cloneWindow(v)]));
        pulled = { gen, digest: auth.digest, remote: updatedRemote, rev };
        notePagesOpenSet(auth.digest, updatedRemote.pages.map((p) => p.address));
        lastSyncedSig = commitFreshOnly ? freshSig : nextSig;
        lastAppliedSig = commitFreshOnly ? freshSig : nextSig;
        localCacheOwnerDigest = auth.digest;
        if (absorbedRemote) syncEpoch += 1;
        const cacheEpoch = currentDeskWipeEpoch();
        // Always overwrite DESK_FRAMES_FILE even when framed list becomes empty.
        await saveDesktopCache(storage, gen, updatedRemote.frames, updatedRemote.focus, updatedRemote.minimized, updatedRemote.maximized, updatedRemote.maxSaved, auth.digest, cacheEpoch);
        if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
        // Persist ONLY any newer edits that arrived mid-PUT (or delete file if empty).
        enqueueDeltaWrite(storage, gen);
        await deltaSaveChain;
      }
      return { ok, refused: false };
    })();

    putFlight = run;
    putFlightRunId = myRun;
    let outcome: PutOutcome;
    try {
      outcome = await run;
    } finally {
      if (putFlight === run) {
        putFlight = null;
        putFlightRunId = -1;
      }
    }
    if (outcome.refused && gen === accountGeneration() && !sealingBlocked() && myRun === putRunId) {
      return false;
    }
    return outcome.ok;
  }
}

/** Flush helper for callers/tests (awaits Contract-style push directly, zero timers). */
export async function flushDesktopSync(storage?: Storage): Promise<boolean> {
  return syncDesktopPush(storage);
}

/** Called when a sign-in adopts a new account: unconditionally clear prior account state & flights. */
export function markAccountTransition(): void {
  resetAccountMemory();
  sawOwnerMismatch = false;
}

/** Sign-out / account-switch wipe (`account.ts` WIPES `desktop-sync`): bump putRunId, drop all remote state & pending deltas, remove persisted delta file. */
export async function wipeDesktopSync(storage?: Storage): Promise<void> {
  resetAccountMemory();
  sawOwnerMismatch = false;
  syncEpoch += 1;
  await deltaSaveChain;
  if (!storage) return;
  try { await storage.fs.rm(DESK_SYNC_DELTA_FILE); } catch { /* absent */ }
}

/** For unit tests: reset all module state to a clean launch. */
export function resetDesktopSyncForTest(): void {
  resetAccountMemory();
  sawOwnerMismatch = false;
  syncEpoch = 0;
  nextDeltaSeq = 0;
}
