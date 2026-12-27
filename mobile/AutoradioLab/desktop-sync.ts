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
export const DESK_SYNC_RECOVERY_FILE = 'app:/data/desk-sync-recovery.json';
export const DESK_SYNC_HELD_FILE = 'app:/data/desk-sync-held.json';
const DESK_SYNC_DELTA_MAX_BYTES = 512 * 1024;
const DESK_SYNC_RECOVERY_MAX_BYTES = 512 * 1024;
const DESK_SYNC_HELD_MAX_BYTES = 512 * 1024;
const PAGES_OWNER_MAX_BYTES = 512 * 1024;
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

export type PageBaseline = {
  present: boolean;
  pinned: boolean;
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
  /** Only true in the separate held slot; live pending and inflight sent deltas are always false. */
  held: boolean;
  /** State of each page before the first local page/pin operation in this delta (for held page-effect restoration). */
  baseline: Map<string, PageBaseline>;
};

export type LocalPagesSnapshot = {
  pages: Page[];
  recency: string[];
  ownerDigest: string;
  verified?: boolean;
};

export type InflightRecord = {
  ownerDigest: string;
  baseRevision: string;
  delta: PendingDelta;
  localPages?: LocalPagesSnapshot;
  /** True only while the pre-PUT GET is running: the taken delta is durable but no PUT has been sent yet. */
  staged?: boolean;
  /** In-memory only: this real recovery record has not yet been allowed to send a PUT, so its delta is still unsent. */
  unsent?: boolean;
  /** Fallback copy of held intent when its own file could not be written; restored on hydration. */
  preservedHeld?: PendingDelta;
};

export type DesktopSyncNotice = {
  active: boolean;
  message: string;
  scope: string;
};

export const DESKTOP_SYNC_AMBIGUOUS_MESSAGE = 'An unconfirmed desktop layout change is waiting for your choice.';
export const DESKTOP_SYNC_AMBIGUOUS_SCOPE = 'THIS account only. Other accounts and devices are untouched until you choose.';
const EMPTY_DESKTOP_SYNC_NOTICE: DesktopSyncNotice = { active: false, message: '', scope: '' };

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
  data: { page?: Page; address?: string; pinned?: boolean; openerFocus?: string; baseline?: PageBaseline };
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
    baseline: new Map(),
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
    baseline: new Map([...d.baseline.entries()].map(([k, v]) => [k, { ...v }])),
  };
}

function recomputeDeltaDirty(d: PendingDelta): void {
  d.dirty = d.opened.size > 0
    || d.closed.size > 0
    || d.pinned.size > 0
    || d.focused !== ''
    || d.frameOps.size > 0
    || d.stageFocus !== null;
}

/** Supersede older delta operations with newer ones per operation, not by deleting every op on the address:
 *  close cancels open/pin/frame/close; open cancels close; pin supersedes pin; frame supersedes frame;
 *  any newer focus supersedes held focus only. A focus/pin never deletes an unconfirmed open. */
function supersedeHeldByNewerDelta(held: PendingDelta, newer: PendingDelta, opts: { keepOpenOnNewerOpen?: boolean } = {}): boolean {
  let changed = false;
  for (const addr of newer.closed) {
    if (held.opened.delete(addr)) changed = true;
    if (held.pinned.delete(addr)) changed = true;
    if (held.frameOps.delete(addr)) changed = true;
    if (held.closed.delete(addr)) changed = true;
    if (held.focused === addr) { held.focused = ''; changed = true; }
    if (held.stageFocus === addr) { held.stageFocus = null; changed = true; }
  }
  for (const addr of newer.opened.keys()) {
    if (held.closed.delete(addr)) changed = true;
    // Retry comparison: a repeated tap/open of the same still-unconfirmed page is not newer intent
    // to drop the owed sent open (which carries its explicit pin/frame); only a close supersedes it.
    if (!opts.keepOpenOnNewerOpen && held.opened.delete(addr)) changed = true;
  }
  for (const [addr, pin] of newer.pinned) {
    if (held.pinned.delete(addr)) changed = true;
    // Interacting with the page (pin/unpin) is newer same-device intent over an older held close:
    // Reapply must not remove a page the user kept using/synced after the close was quarantined.
    if (held.closed.delete(addr)) changed = true;
    const opened = held.opened.get(addr);
    if (opened) {
      // An unconfirmed open replayed by Reapply must carry the newer explicit pin: mergeDeltaOntoRemote
      // ignores opened.pinned for a page absent from the base and reads only delta.pinned.
      if (held.pinned.get(addr) !== pin) {
        held.pinned.set(addr, pin);
        changed = true;
      }
      if (opened.pinned !== pin) {
        held.opened.set(addr, { ...opened, pinned: pin });
        changed = true;
      }
    }
  }
  for (const [addr, op] of newer.frameOps) {
    if (held.frameOps.delete(addr)) changed = true;
    if (held.closed.delete(addr)) changed = true;
    if (held.opened.has(addr)) {
      // A newer drag on an unconfirmed open must travel with the replayed open: mergeDeltaOntoRemote
      // ignores a frame op for a page absent from the server base, so Reapply would otherwise send a placeholder.
      held.frameOps.set(addr, cloneFrameOp(op));
      changed = true;
    }
  }
  if (newer.focused !== '' || newer.stageFocus !== null) {
    if (newer.focused !== '' && held.closed.delete(newer.focused)) changed = true;
    if (newer.stageFocus !== null && newer.stageFocus !== '' && held.closed.delete(newer.stageFocus)) changed = true;
    if (held.focused !== '') { held.focused = ''; changed = true; }
    if (held.stageFocus !== null) { held.stageFocus = null; changed = true; }
  }
  if (changed) recomputeDeltaDirty(held);
  return changed;
}

function deltaJson(d: PendingDelta): Record<string, unknown> {
  return {
    ownerDigest: d.ownerDigest,
    opened: [...d.opened.values()],
    closed: [...d.closed.values()],
    pinned: [...d.pinned.entries()],
    focused: d.focused,
    frameOps: [...d.frameOps.entries()],
    stageFocus: d.stageFocus,
    seq: d.seq,
    held: d.held === true,
    ...(d.baseline.size > 0 ? { baseline: [...d.baseline.entries()] } : {}),
  };
}

function encodeDelta(d: PendingDelta): Uint8Array {
  return new TextEncoder().encode(JSON.stringify(deltaJson(d)));
}

function encodeInflight(rec: InflightRecord, includeLocalPages = true): Uint8Array {
  return new TextEncoder().encode(JSON.stringify({
    ownerDigest: rec.ownerDigest,
    baseRevision: rec.baseRevision,
    ...(rec.staged === true ? { staged: true } : {}),
    delta: deltaJson(rec.delta),
    ...(includeLocalPages && rec.localPages ? {
      localPages: {
        pages: rec.localPages.pages,
        recency: rec.localPages.recency,
        ownerDigest: rec.localPages.ownerDigest,
        verified: rec.localPages.verified === true,
      },
    } : {}),
    ...(rec.preservedHeld && rec.preservedHeld.dirty ? {
      preservedHeld: deltaJson(rec.preservedHeld),
    } : {}),
  }));
}

function decodeLocalPages(raw: unknown): LocalPagesSnapshot | undefined {
  if (!raw || typeof raw !== 'object') return undefined;
  const o = raw as Record<string, unknown>;
  const ownerDigest = typeof o.ownerDigest === 'string' ? o.ownerDigest : '';
  if (ownerDigest === '' || !Array.isArray(o.pages) || !Array.isArray(o.recency)) return undefined;
  const pages: Page[] = [];
  for (const item of o.pages) {
    if (!item || typeof item !== 'object') continue;
    const p = item as Record<string, unknown>;
    if (typeof p.address !== 'string' || p.address.trim() === '') continue;
    const address = canonical(p.address);
    if (address === '' || address.length > 2048) continue;
    pages.push({
      address,
      kind: kindOf(address),
      title: typeof p.title === 'string' && p.title !== '' ? p.title : defaultTitle(address),
      opener: typeof p.opener === 'string' && p.opener.trim() !== '' ? canonical(p.opener) : '',
      pinned: p.pinned === true,
    });
  }
  const recency: string[] = [];
  for (const item of o.recency) {
    if (typeof item !== 'string' || item.trim() === '') continue;
    const address = canonical(item);
    if (address !== '' && address.length <= 2048 && !recency.includes(address)) recency.push(address);
  }
  return { pages, recency, ownerDigest, ...(o.verified === true ? { verified: true } : {}) };
}

/** Retry seed pages must not resurrect a page newer live pending already closed or reverted a pin on. */
function pruneRetryLocalPages(lp: LocalPagesSnapshot | undefined, newer: PendingDelta): LocalPagesSnapshot | undefined {
  if (!lp) return undefined;
  if (newer.ownerDigest !== lp.ownerDigest || !newer.dirty) return lp;
  const pages = lp.pages
    .filter((p) => !newer.closed.has(canonical(p.address)))
    .map((p) => {
      const addr = canonical(p.address);
      const pin = newer.pinned.get(addr);
      return { ...p, address: addr, ...(pin !== undefined ? { pinned: pin } : {}) };
    });
  const present = new Set(pages.map((p) => p.address));
  const recency = lp.recency.map(canonical).filter((a) => present.has(a));
  return { pages, recency, ownerDigest: lp.ownerDigest, ...(lp.verified === true ? { verified: true } : {}) };
}

function decodeInflight(raw: unknown): InflightRecord | null {
  if (!raw || typeof raw !== 'object') return null;
  const o = raw as Record<string, unknown>;
  const ownerDigest = typeof o.ownerDigest === 'string' ? o.ownerDigest : '';
  const baseRevision = typeof o.baseRevision === 'string' ? o.baseRevision : '';
  const staged = o.staged === true;
  if (ownerDigest === '' || (staged ? baseRevision !== '' : baseRevision === '')) return null;
  const decoded = decodeDelta(o.delta, true);
  const delta = decoded && decoded.ownerDigest === ownerDigest ? decoded : null;
  if (delta) delta.held = false;
  const localPages = decodeLocalPages(o.localPages);
  let preservedHeld: PendingDelta | undefined;
  if (o.preservedHeld && typeof o.preservedHeld === 'object') {
    const held = decodeDelta(o.preservedHeld);
    if (held && held.ownerDigest === ownerDigest && held.dirty) {
      held.held = true;
      preservedHeld = held;
    }
  }
  // An empty delta is valid for a sent record: it records an owed conditional fence PUT after newer live ops superseded sent ops.
  if (!delta && !preservedHeld) return null;
  if (staged && (!delta || !delta.dirty)) return null;
  return {
    ownerDigest,
    baseRevision,
    ...(staged ? { staged: true } : {}),
    delta: delta ?? emptyDelta(ownerDigest),
    ...(localPages ? { localPages } : {}),
    ...(preservedHeld ? { preservedHeld } : {}),
  };
}

function decodeDelta(raw: unknown, allowEmpty = false): PendingDelta | null {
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
  if (Array.isArray(o.baseline)) {
    for (const pair of o.baseline) {
      if (!Array.isArray(pair) || pair.length !== 2 || typeof pair[0] !== 'string' || !pair[1] || typeof pair[1] !== 'object') continue;
      const address = canonical(pair[0]);
      if (address === '' || address.length > 2048) continue;
      const v = pair[1] as Record<string, unknown>;
      d.baseline.set(address, { present: v.present === true, pinned: v.pinned === true });
    }
  }
  d.seq = finite(o.seq) ? Math.max(1, Math.trunc(o.seq)) : 1;
  d.held = o.held === true;
  d.dirty = d.opened.size > 0 || d.closed.size > 0 || d.pinned.size > 0 || d.focused !== '' || d.frameOps.size > 0 || d.stageFocus !== null;
  return d.dirty || allowEmpty ? d : null;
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
    // An open/focus op on a page the base already has must not overwrite the base pinned state;
    // only delta.pinned may change it (except for a newly-created page).
    const existing = pageMap.get(addr);
    const pinOverride = delta.pinned.get(addr);
    const pinned = pinOverride !== undefined ? pinOverride : (existing ? existing.pinned : false);
    pageMap.set(addr, { ...p, address: addr, kind: kindOf(addr), opener: p.opener ? canonical(p.opener) : '', pinned });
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
let committedPageSnapshot: { owner: string; pages: Map<string, boolean> | null } | null = null;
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
let inflightRecord: InflightRecord | null = null;
let heldDelta: PendingDelta | null = null;
let liveFileForeign = false;
let recoveryFileForeign = false;
let heldFileForeign = false;
let heldWriteFailed = false;
let heldPersistedOwner = '';
let heldPersistedBytes: Uint8Array | null = null;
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
  for (const [addr, b] of top.baseline) {
    if (!merged.baseline.has(addr)) merged.baseline.set(addr, { ...b });
  }
  const maxSeq = Math.max(base.seq, top.seq);
  if (maxSeq > nextDeltaSeq) nextDeltaSeq = maxSeq;
  merged.seq = maxSeq;
  merged.held = false;
  merged.dirty = merged.opened.size > 0
    || merged.closed.size > 0
    || merged.pinned.size > 0
    || merged.focused !== ''
    || merged.frameOps.size > 0
    || merged.stageFocus !== null;
  return merged;
}

/** Effective delta for overlay/merge/push: inflight sent + live pending, never held. */
function effectiveDeltaFor(owner: string): PendingDelta | null {
  if (owner === '') return null;
  const fly = inFlightDelta && inFlightDelta.ownerDigest === owner && inFlightDelta.dirty ? inFlightDelta : null;
  const cur = pendingDelta.ownerDigest === owner && pendingDelta.dirty ? pendingDelta : null;
  if (fly && cur) return mergeDeltas(fly, cur);
  return cur ?? fly;
}

/** Live pending delta only (persisted to DESK_SYNC_DELTA_FILE; inflight and held are separate files). */
function liveDeltaFor(owner: string): PendingDelta | null {
  if (owner === '') return null;
  return pendingDelta.ownerDigest === owner && pendingDelta.dirty ? pendingDelta : null;
}

function setInflight(rec: InflightRecord | null): void {
  inflightRecord = rec;
  inFlightDelta = rec ? cloneDelta(rec.delta) : null;
}

/** Keep a taken delta visible/durable during the pre-PUT GET, before a base revision exists for a real recovery record. */
function setStagedApplying(delta: PendingDelta): void {
  inflightRecord = null;
  inFlightDelta = cloneDelta(delta);
  inFlightDelta.held = false;
}

function clearInflight(): void {
  inflightRecord = null;
  inFlightDelta = null;
}

/** A later local delta supersedes matching older held operations per operation. */
function pruneHeldByDelta(owner: string, newer: PendingDelta): boolean {
  if (owner === '' || !heldDelta || heldDelta.ownerDigest !== owner || !heldDelta.dirty) return false;
  const changed = supersedeHeldByNewerDelta(heldDelta, newer);
  if (changed && !heldDelta.dirty) heldDelta = null;
  else if (changed && heldDelta) heldDelta.seq = ++nextDeltaSeq;
  return changed;
}

/** A newer live (or actively inflight) pin override for a page; held-state stripping must never revert it. */
function livePagePinFor(addr: string, owner: string): boolean | undefined {
  if (owner === '') return undefined;
  const eff = effectiveDeltaFor(owner);
  return eff ? eff.pinned.get(canonical(addr)) : undefined;
}

export function desktopLivePagePin(addr: string, ownerDigest = verifiedOwner || currentSessionDigest): boolean | undefined {
  return livePagePinFor(addr, ownerDigest);
}

/** Held opens/pins for the page layer, with each page's pre-edit baseline (present/pinned) to restore. */
export function desktopHeldPageEffects(ownerDigest = verifiedOwner || currentSessionDigest): {
  opened: Set<string>;
  pinned: Map<string, boolean>;
  baseline: Map<string, PageBaseline>;
} | null {
  if (!heldDelta || !heldDelta.dirty) return null;
  if (ownerDigest !== '' && heldDelta.ownerDigest !== ownerDigest) return null;
  return {
    opened: new Set(heldDelta.opened.keys()),
    pinned: new Map(heldDelta.pinned),
    baseline: new Map([...heldDelta.baseline.entries()].map(([k, v]) => [k, { ...v }])),
  };
}

function stripHeldFromLocalPagesSnapshot(
  lp: { pages: readonly Page[]; recency: readonly string[]; ownerDigest: string; verified?: boolean },
  owner: string,
): { pages: Page[]; recency: string[]; ownerDigest: string; verified?: boolean } {
  const effects = desktopHeldPageEffects(owner);
  if (!effects || (effects.opened.size === 0 && effects.pinned.size === 0)) return { ...lp, pages: lp.pages.map((p) => ({ ...p })), recency: lp.recency.slice() };
  const pages: Page[] = [];
  for (const p of lp.pages) {
    const addr = canonical(p.address);
    const heldOpen = addr !== RADIO_ADDRESS && effects.opened.has(addr);
    const heldPin = effects.pinned.has(addr);
    if (!heldOpen && !heldPin) {
      pages.push({ ...p });
      continue;
    }
    const base = effects.baseline.get(addr);
    if (heldOpen) {
      if (!base) continue; // legacy held files: a held open not known to preexist stays out
      if (!base.present) continue;
    }
    let pinned = p.pinned;
    const livePin = livePagePinFor(addr, owner);
    if (livePin !== undefined) pinned = livePin;
    else if (base) pinned = base.pinned;
    else if (heldPin) {
      const target = effects.pinned.get(addr)!;
      if (pinned === target) pinned = !target;
    }
    pages.push(pinned === p.pinned ? { ...p } : { ...p, pinned });
  }
  const present = new Set(pages.map((p) => canonical(p.address)));
  const recency = lp.recency.map(canonical).filter((a) => present.has(a));
  return { pages, recency, ownerDigest: lp.ownerDigest, ...(lp.verified === true ? { verified: true } : {}) };
}

function pageOpDelta(owner: string, op: 'open' | 'close' | 'focus' | 'pin' | 'reopen', data: { page?: Page; address?: string; pinned?: boolean; openerFocus?: string; baseline?: PageBaseline }): PendingDelta {
  const d = emptyDelta(owner);
  applyPageOpToDelta(d, op, data);
  if (op === 'close' && data.openerFocus) d.focused = canonical(data.openerFocus);
  recomputeDeltaDirty(d);
  return d;
}

function cloneLocalPages(lp?: { pages: readonly Page[]; recency: readonly string[]; ownerDigest: string; verified?: boolean }): LocalPagesSnapshot | undefined {
  if (!lp) return undefined;
  return {
    pages: lp.pages.map((p) => ({ ...p })),
    recency: lp.recency.slice(),
    ownerDigest: lp.ownerDigest,
    ...(lp.verified === true ? { verified: true } : {}),
  };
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
    inflightRecord = null;
    heldDelta = null;
    liveFileForeign = false;
    recoveryFileForeign = false;
    heldFileForeign = false;
    heldWriteFailed = false;
    heldPersistedOwner = '';
    heldPersistedBytes = null;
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
    committedPageSnapshot = null;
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
  inflightRecord = null;
  heldDelta = null;
  liveFileForeign = false;
  recoveryFileForeign = false;
  heldFileForeign = false;
  heldWriteFailed = false;
  heldPersistedOwner = '';
  heldPersistedBytes = null;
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
  committedPageSnapshot = null;
}

/** Page addresses and committed pinned state from the last committed remote Exact snapshot (not a local overlay). */
export function committedRemotePageState(ownerDigest = verifiedOwner || currentSessionDigest): Map<string, boolean> | null {
  if (!committedPageSnapshot || committedPageSnapshot.owner !== ownerDigest || !committedPageSnapshot.pages) return null;
  return new Map(committedPageSnapshot.pages);
}

export function committedRemotePageAddresses(ownerDigest = verifiedOwner || currentSessionDigest): string[] | null {
  const pages = committedRemotePageState(ownerDigest);
  return pages ? [...pages.keys()] : null;
}

export function desktopSyncEpoch(): number { return syncEpoch; }
export function desktopSyncDeltaSeq(): number { if (pendingDelta.dirty && pendingDelta.ownerDigest !== '') return pendingDelta.seq; return inFlightDelta && inFlightDelta.dirty && inFlightDelta.ownerDigest !== '' ? inFlightDelta.seq : 0; }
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
  return (pendingDelta.dirty && pendingDelta.ownerDigest !== '') || (!!inFlightDelta && inFlightDelta.dirty && inFlightDelta.ownerDigest !== '');
}

/** True when the current verified/current owner has a held ambiguous delta awaiting explicit reapply/discard. */
export function desktopHasAmbiguousDelta(): boolean {
  const owner = verifiedOwner || currentSessionDigest;
  if (owner === '') return false;
  return !!heldDelta && heldDelta.dirty && heldDelta.ownerDigest === owner;
}

/** The current owner's recovery notice (inactive for unsigned/foreign owners). */
export function desktopAmbiguousNotice(): DesktopSyncNotice {
  return desktopHasAmbiguousDelta()
    ? { active: true, message: DESKTOP_SYNC_AMBIGUOUS_MESSAGE, scope: DESKTOP_SYNC_AMBIGUOUS_SCOPE }
    : { ...EMPTY_DESKTOP_SYNC_NOTICE };
}

/** Async recovery view for the UI: hydrates held/recovery for the verified/current owner only. */
export async function desktopSyncRecoveryView(storage?: Storage): Promise<DesktopSyncNotice> {
  const owner = verifiedOwner || currentSessionDigest;
  if (owner === '') return { ...EMPTY_DESKTOP_SYNC_NOTICE };
  if (storage && deltaHydratedFor !== owner) {
    const hyd = await hydratePersistedDelta(storage, owner, accountGeneration(), { removeMismatch: false });
    if (!hyd.ok) return { ...EMPTY_DESKTOP_SYNC_NOTICE };
  }
  return desktopAmbiguousNotice();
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
async function removeOwnerFile(
  storage: Storage,
  path: string,
  owner: string,
  maxBytes: number,
  removeMismatch: boolean,
): Promise<void> {
  const res = await readJsonStrict(storage, path, maxBytes);
  if (res.kind === 'missing' || res.kind === 'error') return;
  if (res.kind === 'oversize') {
    if (removeMismatch) { try { await storage.fs.rm(path); } catch { /* absent */ } }
    return;
  }
  let raw: unknown;
  try { raw = JSON.parse(res.text); } catch {
    if (removeMismatch) { try { await storage.fs.rm(path); } catch { /* absent */ } }
    return;
  }
  const fileOwner = raw && typeof raw === 'object' && typeof (raw as Record<string, unknown>).ownerDigest === 'string'
    ? (raw as Record<string, unknown>).ownerDigest as string
    : '';
  if (fileOwner === owner || removeMismatch) {
    try { await storage.fs.rm(path); } catch { /* absent */ }
  }
}

/** Hydrate persisted owner-tagged live delta, inflight recovery record and held slot inside the caller's serialized `deltaSaveChain` turn.
 *  NEVER latches `deltaHydratedFor` on refused or I/O read errors so later calls retry cleanly. */
async function hydratePersistedDeltaLocked(
  storage: Storage | undefined,
  ownerDigest: string,
  gen: number,
  run: number,
  opts: { removeMismatch?: boolean; removeMismatchRecovery?: boolean } = {},
): Promise<{ ok: boolean; refused: boolean }> {
  const removeMismatch = opts.removeMismatch !== false;
  const removeMismatchRecovery = opts.removeMismatchRecovery !== undefined ? opts.removeMismatchRecovery : removeMismatch;
  if (!storage || ownerDigest === '' || sealingBlocked() || gen !== accountGeneration() || run !== putRunId) {
    return { ok: false, refused: false };
  }
  if (deltaHydratedFor === ownerDigest) return { ok: true, refused: false };

  let liveForeign = false;
  let recoveryForeign = false;
  let heldForeign = false;
  let deferHydration = false;
  let fallbackHeld: PendingDelta | null = null;
  const persistedCloses = new Set<string>();

  const discardForeign = async (path: string, remove: boolean, kind: 'live' | 'recovery' | 'held'): Promise<void> => {
    if (remove) {
      try { await storage.fs.rm(path); } catch { /* absent */ }
      return;
    }
    deferHydration = true;
    if (kind === 'live') liveForeign = true;
    else if (kind === 'recovery') recoveryForeign = true;
    else heldForeign = true;
  };

  const liveRes = await readJsonStrict(storage, DESK_SYNC_DELTA_FILE, DESK_SYNC_DELTA_MAX_BYTES);
  if (sealingBlocked() || gen !== accountGeneration() || run !== putRunId) return { ok: false, refused: false };
  if (liveRes.kind === 'error') return { ok: false, refused: liveRes.refused };
  if (liveRes.kind === 'missing') {
    liveForeign = false;
  } else if (liveRes.kind === 'oversize') {
    await discardForeign(DESK_SYNC_DELTA_FILE, removeMismatch, 'live');
  } else {
    let raw: unknown;
    let parsed = false;
    try { raw = JSON.parse(liveRes.text); parsed = true; } catch { /* corrupt */ }
    const loaded = parsed ? decodeDelta(raw) : null;
    if (!loaded || loaded.ownerDigest !== ownerDigest) {
      await discardForeign(DESK_SYNC_DELTA_FILE, removeMismatch, 'live');
    } else {
      liveForeign = false;
      loaded.held = false;
      if (loaded.seq > nextDeltaSeq) nextDeltaSeq = loaded.seq;
      if (pendingDelta.ownerDigest !== ownerDigest || !pendingDelta.dirty) {
        pendingDelta = loaded;
      } else {
        pendingDelta = mergeDeltas(loaded, pendingDelta);
      }
    }
  }

  const recRes = await readJsonStrict(storage, DESK_SYNC_RECOVERY_FILE, DESK_SYNC_RECOVERY_MAX_BYTES);
  if (sealingBlocked() || gen !== accountGeneration() || run !== putRunId) return { ok: false, refused: false };
  if (recRes.kind === 'error') return { ok: false, refused: recRes.refused };
  if (recRes.kind === 'missing') {
    recoveryForeign = false;
  } else if (recRes.kind === 'oversize') {
    await discardForeign(DESK_SYNC_RECOVERY_FILE, removeMismatchRecovery, 'recovery');
  } else {
    let raw: unknown;
    let parsed = false;
    try { raw = JSON.parse(recRes.text); parsed = true; } catch { /* corrupt */ }
    const loaded = parsed ? decodeInflight(raw) : null;
    if (!loaded || loaded.ownerDigest !== ownerDigest) {
      await discardForeign(DESK_SYNC_RECOVERY_FILE, removeMismatchRecovery, 'recovery');
    } else {
      recoveryForeign = false;
      if (loaded.preservedHeld && loaded.preservedHeld.dirty) fallbackHeld = cloneDelta(loaded.preservedHeld);
      delete loaded.preservedHeld;
      for (const addr of loaded.delta.closed) persistedCloses.add(addr);
      if (loaded.staged) {
        // A staged pre-PUT delta was never sent: merge it back beneath any newer live pending.
        const staged = cloneDelta(loaded.delta);
        staged.held = false;
        if (staged.seq > nextDeltaSeq) nextDeltaSeq = staged.seq;
        pendingDelta = pendingDelta.ownerDigest === ownerDigest && pendingDelta.dirty
          ? mergeDeltas(staged, pendingDelta)
          : staged;
        pendingDelta.held = false;
      } else if (!inflightRecord || inflightRecord.ownerDigest !== ownerDigest) setInflight(loaded);
    }
  }

  const heldRes = await readJsonStrict(storage, DESK_SYNC_HELD_FILE, DESK_SYNC_HELD_MAX_BYTES);
  if (sealingBlocked() || gen !== accountGeneration() || run !== putRunId) return { ok: false, refused: false };
  if (heldRes.kind === 'error') return { ok: false, refused: heldRes.refused };
  if (heldRes.kind === 'missing') {
    heldForeign = false;
  } else if (heldRes.kind === 'oversize') {
    await discardForeign(DESK_SYNC_HELD_FILE, removeMismatchRecovery, 'held');
  } else {
    let raw: unknown;
    let parsed = false;
    try { raw = JSON.parse(heldRes.text); parsed = true; } catch { /* corrupt */ }
    const loaded = parsed ? decodeDelta(raw) : null;
    if (!loaded || loaded.ownerDigest !== ownerDigest) {
      await discardForeign(DESK_SYNC_HELD_FILE, removeMismatchRecovery, 'held');
    } else {
      heldForeign = false;
      loaded.held = true;
      for (const addr of loaded.closed) persistedCloses.add(addr);
      if (loaded.seq > nextDeltaSeq) nextDeltaSeq = loaded.seq;
      if (!heldDelta || heldDelta.ownerDigest !== ownerDigest || !heldDelta.dirty) heldDelta = loaded;
    }
  }

  if (fallbackHeld) {
    const restored = cloneDelta(fallbackHeld);
    restored.held = true;
    for (const addr of restored.closed) persistedCloses.add(addr);
    if (heldDelta && heldDelta.ownerDigest === ownerDigest && heldDelta.dirty) {
      // preservedHeld is the complete held snapshot written after a failed/stale held-file write and
      // carries a newer seq for supersession deletions; it must replace stale file contents, not union
      // with them (which would resurrect ops the user already superseded). Keep a genuinely newer disk
      // held delta from a later successful write.
      if (restored.seq >= heldDelta.seq) heldDelta = restored;
    } else {
      heldDelta = restored;
    }
    if (restored.seq > nextDeltaSeq) nextDeltaSeq = restored.seq;
    heldWriteFailed = true; // the held file is not known safe yet; keep preserving the fallback until a write succeeds
  }

  // A newer persisted live edit made before hydration supersedes matching older held ops (per operation).
  if (heldDelta && heldDelta.ownerDigest === ownerDigest && pendingDelta.dirty && pendingDelta.ownerDigest === ownerDigest) {
    const changed = supersedeHeldByNewerDelta(heldDelta, pendingDelta);
    if (changed && !heldDelta.dirty) heldDelta = null;
    else if (changed && heldDelta) heldDelta.seq = ++nextDeltaSeq;
  }

  // If hydration loaded a stored close after live pending already recorded an open of that page
  // (e.g. launch/URL open after a recovery read error), keep the open's current pin explicit so the
  // pre-close remote pin cannot return.
  if (pendingDelta.ownerDigest === ownerDigest && pendingDelta.dirty && persistedCloses.size > 0) {
    for (const addr of persistedCloses) {
      const opened = pendingDelta.opened.get(addr);
      if (opened && !pendingDelta.pinned.has(addr)) {
        pendingDelta.pinned.set(addr, opened.pinned === true);
      }
    }
  }

  liveFileForeign = liveForeign;
  recoveryFileForeign = recoveryForeign;
  heldFileForeign = heldForeign;
  // A non-strict view that met foreign bytes must not latch hydration: the later verified pull
  // re-reads, clears the mismatched file under the normal owner rule, and can then persist this owner's recovery.
  if (!deferHydration) deltaHydratedFor = ownerDigest;
  return { ok: true, refused: false };
}

/** When the held file cannot be written, keep a fallback copy inside the recovery record so a later PUT cannot erase it. */
function inflightForStorage(rec: InflightRecord): InflightRecord {
  if (heldDelta && heldDelta.ownerDigest === rec.ownerDigest && heldDelta.dirty) {
    const held = cloneDelta(heldDelta);
    held.held = true;
    const heldBytes = encodeDelta(held);
    const persistedMatches = heldPersistedOwner === rec.ownerDigest
      && heldPersistedBytes !== null
      && bytesEqual(heldBytes, heldPersistedBytes);
    if (heldWriteFailed || heldFileForeign || !persistedMatches) {
      return { ...rec, preservedHeld: cloneDelta(heldDelta) };
    }
  }
  return rec;
}

function bytesEqual(a: Uint8Array, b: Uint8Array): boolean {
  if (a.byteLength !== b.byteLength) return false;
  for (let i = 0; i < a.byteLength; i++) if (a[i] !== b[i]) return false;
  return true;
}

function enqueueDeltaWrite(storage: Storage | undefined, gen: number, ownerHint = ''): void {
  if (!storage || sealingBlocked() || gen !== accountGeneration()) return;
  const run = putRunId;
  const step = async (): Promise<void> => {
    if (sealingBlocked() || gen !== accountGeneration() || run !== putRunId) return;
    const owner = ownerHint || pendingDelta.ownerDigest || inflightRecord?.ownerDigest || heldDelta?.ownerDigest || inFlightDelta?.ownerDigest || '';
    if (owner === '') return;
    if (deltaHydratedFor !== owner) {
      const hyd = await hydratePersistedDeltaLocked(storage, owner, gen, run, { removeMismatch: verifiedOwner === owner });
      if (!hyd.ok || sealingBlocked() || gen !== accountGeneration() || run !== putRunId) return;
    }
    const removeMismatch = verifiedOwner === owner;
    const heldAtWrite = heldDelta && heldDelta.ownerDigest === owner && heldDelta.dirty ? heldDelta : null;

    // 1. Held first: a failed/crashed held write must leave the recovery record intact.
    let heldSafe = true;
    let heldWrittenBytes: Uint8Array | null = null;
    if (heldAtWrite) {
      if (heldFileForeign) {
        heldSafe = false;
      } else {
        const held = cloneDelta(heldAtWrite);
        held.held = true;
        const bytes = encodeDelta(held);
        heldSafe = bytes.byteLength <= DESK_SYNC_HELD_MAX_BYTES
          && await writeCurrent(gen, storage, DESK_SYNC_HELD_FILE, bytes);
        if (heldSafe) {
          heldWrittenBytes = bytes;
          heldPersistedOwner = owner;
          heldPersistedBytes = bytes.slice();
        }
      }
      heldWriteFailed = !heldSafe;
    } else {
      heldWriteFailed = false;
    }

    // Re-read the sync slots AFTER any held await: a push/edit/quarantine that started meanwhile may
    // have moved live pending into staged/inflight, cleared it, or replaced held intent.
    const real = inflightRecord && inflightRecord.ownerDigest === owner ? inflightRecord : null;
    const stagedDelta = !real && inFlightDelta && inFlightDelta.ownerDigest === owner && inFlightDelta.dirty && !inFlightDelta.held
      ? inFlightDelta
      : null;

    // 2. Recovery next (real sent record or pre-PUT staged record). The staged record keeps the taken
    //    delta durable and visible during GET before any base revision exists; the real record keeps it
    //    durable across PUT/reload. Live removal below never precedes this write when staging/sending.
    let recoveryOk = false;
    if (!recoveryFileForeign) {
      const rec = real ?? (stagedDelta
        ? { ownerDigest: owner, baseRevision: '', staged: true, delta: cloneDelta(stagedDelta) } as InflightRecord
        : null);
      if (rec) {
        const stored = inflightForStorage(rec);
        let bytes = encodeInflight(stored, true);
        if (bytes.byteLength > DESK_SYNC_RECOVERY_MAX_BYTES) bytes = encodeInflight(stored, false);
        if (bytes.byteLength <= DESK_SYNC_RECOVERY_MAX_BYTES) {
          recoveryOk = await writeCurrent(gen, storage, DESK_SYNC_RECOVERY_FILE, bytes);
        }
      }
    }

    // 3. Live pending (newer edits only; the inflight/staged delta lives in recovery). Only never-sent
    //    ops may fall back into live pending when recovery cannot be written; copying a sent real/retry
    //    delta into live could make it look like a newer edit and resurrect a closed window after reload.
    let liveWriteBytes: Uint8Array | null = null;
    if (!liveFileForeign) {
      const live = liveDeltaFor(owner);
      const fallbackSent = stagedDelta ?? (real && real.unsent === true ? real.delta : null);
      const needsFallback = !!fallbackSent && !recoveryOk;
      if (live || needsFallback) {
        let out = live;
        if (needsFallback && fallbackSent) {
          out = live ? mergeDeltas(fallbackSent, live) : cloneDelta(fallbackSent);
          out.held = false;
        }
        if (out) {
          const bytes = encodeDelta(out);
          if (bytes.byteLength <= DESK_SYNC_DELTA_MAX_BYTES && await writeCurrent(gen, storage, DESK_SYNC_DELTA_FILE, bytes)) {
            liveWriteBytes = bytes;
          }
        }
      } else {
        // Only remove the old live copy of a staged/sent delta when that state is gone or its exact
        // recovery write above succeeded. If state changed while awaiting, leave it for the queued write.
        const curReal = inflightRecord && inflightRecord.ownerDigest === owner ? inflightRecord : null;
        const curStaged = !curReal && inFlightDelta && inFlightDelta.ownerDigest === owner && inFlightDelta.dirty && !inFlightDelta.held
          ? inFlightDelta
          : null;
        const coversCurrent = recoveryOk && (
          (real !== null && curReal === real && !curStaged)
          || (real === null && stagedDelta !== null && curReal === null && curStaged === stagedDelta)
        );
        if ((!curReal && !curStaged) || coversCurrent) {
          await removeOwnerFile(storage, DESK_SYNC_DELTA_FILE, owner, DESK_SYNC_DELTA_MAX_BYTES, removeMismatch);
        }
      }
    }

    // 4. Remove slots that are now empty only if the state that was written is still current. In
    //    particular, never delete recovery after a concurrent quarantine moved sent ops into a changed
    //    held delta whose new contents are not yet on disk, after a restore moved ops back into live
    //    pending (a step that started with real/staged state never removes recovery), and re-read held
    //    after the held-slot removal await in case a quarantine landed during that await.
    const curLiveBeforeHeld = liveDeltaFor(owner);
    const liveCleanBeforeHeld = !curLiveBeforeHeld
      || (liveWriteBytes !== null && bytesEqual(encodeDelta(curLiveBeforeHeld), liveWriteBytes));
    const curRealBeforeHeld = inflightRecord && inflightRecord.ownerDigest === owner ? inflightRecord : null;
    const curStagedBeforeHeld = !curRealBeforeHeld && inFlightDelta && inFlightDelta.ownerDigest === owner && inFlightDelta.dirty && !inFlightDelta.held
      ? inFlightDelta
      : null;
    const recoveryCoversBeforeHeld = (!curRealBeforeHeld && !curStagedBeforeHeld) || (recoveryOk && (
      (real !== null && curRealBeforeHeld === real && !curStagedBeforeHeld)
      || (real === null && stagedDelta !== null && curRealBeforeHeld === null && curStagedBeforeHeld === stagedDelta)
    ));
    let curHeld = heldDelta && heldDelta.ownerDigest === owner && heldDelta.dirty ? heldDelta : null;
    if (!curHeld && !heldFileForeign && liveCleanBeforeHeld && recoveryCoversBeforeHeld) {
      await removeOwnerFile(storage, DESK_SYNC_HELD_FILE, owner, DESK_SYNC_HELD_MAX_BYTES, removeMismatch);
      if (heldPersistedOwner === owner) {
        heldPersistedOwner = '';
        heldPersistedBytes = null;
      }
    }
    curHeld = heldDelta && heldDelta.ownerDigest === owner && heldDelta.dirty ? heldDelta : null;
    const heldOnDiskStable = !curHeld || (heldSafe && heldWrittenBytes !== null && (() => {
      const held = cloneDelta(curHeld);
      held.held = true;
      return bytesEqual(encodeDelta(held), heldWrittenBytes);
    })());
    const curReal = inflightRecord && inflightRecord.ownerDigest === owner ? inflightRecord : null;
    const curStaged = !curReal && inFlightDelta && inFlightDelta.ownerDigest === owner && inFlightDelta.dirty && !inFlightDelta.held
      ? inFlightDelta
      : null;
    const curLive = liveDeltaFor(owner);
    const liveOnDiskClean = !curLive || (liveWriteBytes !== null && bytesEqual(encodeDelta(curLive), liveWriteBytes));
    if (!recoveryFileForeign && !real && !stagedDelta && !curReal && !curStaged && heldOnDiskStable && liveOnDiskClean) {
      await removeOwnerFile(storage, DESK_SYNC_RECOVERY_FILE, owner, DESK_SYNC_RECOVERY_MAX_BYTES, removeMismatch);
    }
  };
  deltaSaveChain = deltaSaveChain.then(step, step);
}

/** Verify the exact inflight recovery record reached storage BEFORE the PUT fetch. No durable record, no PUT. */
async function persistInflightDurable(storage: Storage | undefined, gen: number, owner: string): Promise<boolean> {
  if (!storage) return true;
  let ok = false;
  const run = putRunId;
  const step = async (): Promise<void> => {
    if (sealingBlocked() || gen !== accountGeneration() || run !== putRunId) return;
    if (!inflightRecord || inflightRecord.ownerDigest !== owner || recoveryFileForeign) return;
    const stored = inflightForStorage(inflightRecord);
    let bytes = encodeInflight(stored, true);
    if (bytes.byteLength > DESK_SYNC_RECOVERY_MAX_BYTES) bytes = encodeInflight(stored, false);
    if (bytes.byteLength > DESK_SYNC_RECOVERY_MAX_BYTES) return;
    ok = await writeCurrent(gen, storage, DESK_SYNC_RECOVERY_FILE, bytes);
  };
  const mine = deltaSaveChain.then(step, step);
  deltaSaveChain = mine.then(() => undefined, () => undefined);
  await mine;
  return ok;
}

/** Confirm the live file holds ONLY current live pending (or is absent/foreign) before a PUT may leave this device.
 *  A failed cleanup that leaves an unsent fallback copy of sent ops in live would let a later reload treat it as newer intent. */
async function persistLivePendingDurable(storage: Storage | undefined, gen: number, owner: string): Promise<boolean> {
  if (!storage) return true;
  let ok = false;
  const run = putRunId;
  const step = async (): Promise<void> => {
    if (sealingBlocked() || gen !== accountGeneration() || run !== putRunId) return;
    if (liveFileForeign) return;
    const live = liveDeltaFor(owner);
    if (live) {
      const bytes = encodeDelta(live);
      ok = bytes.byteLength <= DESK_SYNC_DELTA_MAX_BYTES
        && await writeCurrent(gen, storage, DESK_SYNC_DELTA_FILE, bytes);
      return;
    }
    await removeOwnerFile(storage, DESK_SYNC_DELTA_FILE, owner, DESK_SYNC_DELTA_MAX_BYTES, verifiedOwner === owner);
    const res = await readJsonStrict(storage, DESK_SYNC_DELTA_FILE, DESK_SYNC_DELTA_MAX_BYTES);
    if (res.kind === 'missing') {
      ok = true;
      return;
    }
    if (res.kind !== 'ok') return;
    try {
      const raw = JSON.parse(res.text) as Record<string, unknown> | null;
      const fileOwner = raw && typeof raw === 'object' && typeof raw.ownerDigest === 'string' ? raw.ownerDigest : '';
      if (fileOwner !== owner) ok = true; // foreign bytes were never ours and remain untouched
    } catch { /* unreadable/corrupt bytes are not proof our live slot is clean */ }
  };
  const mine = deltaSaveChain.then(step, step);
  deltaSaveChain = mine.then(() => undefined, () => undefined);
  await mine;
  return ok;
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
  opts: { removeMismatch?: boolean; removeMismatchRecovery?: boolean } = {},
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

/** Explicitly discard ONLY the current owner's held ambiguous delta (never newer live pending; foreign bytes untouched). */
export async function discardAmbiguousDesktopDelta(storage?: Storage): Promise<boolean> {
  const owner = verifiedOwner || currentSessionDigest;
  if (owner === '') return false;
  if (storage && deltaHydratedFor !== owner) {
    await hydratePersistedDelta(storage, owner, accountGeneration(), { removeMismatch: false });
  }
  if (!heldDelta || heldDelta.ownerDigest !== owner || !heldDelta.dirty) return false;
  if (storage && deltaHydratedFor !== owner) {
    // A non-strict view deferred on foreign/corrupt bytes; normalize under the owner rule before
    // mutating so the queued write cannot rehydrate the held file we are about to clear.
    const strict = await hydratePersistedDelta(storage, owner, accountGeneration(), { removeMismatch: true });
    if (!strict.ok || !heldDelta || heldDelta.ownerDigest !== owner || !heldDelta.dirty) return false;
  }
  heldDelta = null;
  // Discard also raises epoch so a web desk reloads and drops discarded held geometry.
  syncEpoch += 1;
  enqueueDeltaWrite(storage, accountGeneration(), owner);
  await flushDesktopDeltaWrites();
  return true;
}

/** Explicitly merge the current owner's held delta into live pending (held older base, live newer top), clear held, and push conditionally. */
export async function reapplyAmbiguousDesktopDelta(
  storage?: Storage,
  opts: {
    allowWebProbe?: boolean;
    localPages?: { pages: readonly Page[]; recency: readonly string[]; ownerDigest: string; verified?: boolean };
  } = {},
): Promise<boolean> {
  const owner = verifiedOwner || currentSessionDigest;
  if (owner === '') return false;
  if (storage && deltaHydratedFor !== owner) {
    await hydratePersistedDelta(storage, owner, accountGeneration(), { removeMismatch: false });
  }
  if (!heldDelta || heldDelta.ownerDigest !== owner || !heldDelta.dirty) return false;
  if (storage && deltaHydratedFor !== owner) {
    const strict = await hydratePersistedDelta(storage, owner, accountGeneration(), { removeMismatch: true });
    if (!strict.ok || !heldDelta || heldDelta.ownerDigest !== owner || !heldDelta.dirty) return false;
  }
  const held = cloneDelta(heldDelta);
  held.held = false;
  pendingDelta = pendingDelta.dirty && pendingDelta.ownerDigest === owner
    ? mergeDeltas(held, pendingDelta)
    : held;
  pendingDelta.held = false;
  heldDelta = null;
  // Reapply always raises the sync epoch immediately (even if offline/joining/running concurrently)
  // so the web desk reloads its frames from the reapplied pending/held intent instead of recommitting defaults.
  syncEpoch += 1;
  enqueueDeltaWrite(storage, accountGeneration());
  await flushDesktopDeltaWrites();
  return syncDesktopPush(storage, opts);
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
    const existing = pageMap.get(addr);
    const pinOverride = eff.pinned.get(addr);
    const pinned = pinOverride !== undefined ? pinOverride : (existing ? existing.pinned : false);
    pageMap.set(addr, { ...p, address: addr, kind: kindOf(addr), pinned });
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
  data: { page?: Page; address?: string; pinned?: boolean; openerFocus?: string; baseline?: PageBaseline },
): void {
  const recordBaseline = (addr: string): void => {
    if (addr !== '' && data.baseline && !d.baseline.has(addr)) {
      d.baseline.set(addr, { present: data.baseline.present === true, pinned: data.baseline.pinned === true });
    }
  };
  if (op === 'open' || op === 'reopen') {
    if (!data.page) return;
    const addr = canonical(data.page.address);
    recordBaseline(addr);
    const canceledClose = d.closed.delete(addr);
    d.opened.set(addr, { ...data.page, address: addr, kind: kindOf(addr), opener: data.page.opener ? canonical(data.page.opener) : '' });
    if (canceledClose) {
      // close removed the pin op; a reopen that cancels a pending close restores the page's pinned state explicitly.
      d.pinned.set(addr, data.page.pinned === true);
    } else if (op === 'reopen' && data.baseline?.present === false && data.page.pinned === true) {
      // Reopening after a close already synced: the page is absent from the current base, so make the restored pin explicit.
      d.pinned.set(addr, true);
    }
    d.focused = addr;
  } else if (op === 'close') {
    const addr = data.address ? canonical(data.address) : '';
    if (addr === '' || addr === RADIO_ADDRESS) return;
    recordBaseline(addr);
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
    recordBaseline(addr);
    d.pinned.set(addr, data.pinned === true);
    const opened = d.opened.get(addr);
    if (opened) d.opened.set(addr, { ...opened, pinned: data.pinned === true });
  }
}

/** A close already taken into an inflight/staged push no longer lives in live pending. If the user opens the
 *  same page again, make its current pinned value explicit so merging over the pre-close remote cannot restore
 *  a pin the user removed by closing/reopening (unless live pending already recorded a pin op). */
function pinOpenOverInflightClose(owner: string, op: 'open' | 'close' | 'focus' | 'pin' | 'reopen', data: { page?: Page }, d: PendingDelta): void {
  if (op !== 'open' && op !== 'reopen') return;
  if (!data.page) return;
  const addr = canonical(data.page.address);
  if (addr === '') return;
  const closedInflight = !!inFlightDelta && inFlightDelta.ownerDigest === owner && inFlightDelta.closed.has(addr);
  const closedHeld = !!heldDelta && heldDelta.ownerDigest === owner && heldDelta.dirty && heldDelta.closed.has(addr);
  if ((closedInflight || closedHeld) && !d.pinned.has(addr)) {
    d.pinned.set(addr, data.page.pinned === true);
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
  for (const e of matching) {
    applyPageOpToDelta(d, e.op, e.data);
    pinOpenOverInflightClose(owner, e.op, e.data, d);
    pruneHeldByDelta(owner, pageOpDelta(owner, e.op, e.data));
  }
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
  data: { page?: Page; address?: string; pinned?: boolean; openerFocus?: string; baseline?: PageBaseline },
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
    pinOpenOverInflightClose(owner, op, data, d);
    pruneHeldByDelta(owner, pageOpDelta(owner, op, data));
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
    pinOpenOverInflightClose(localCacheOwnerDigest, op, data, d);
    pruneHeldByDelta(localCacheOwnerDigest, pageOpDelta(localCacheOwnerDigest, op, data));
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
  const heldOpen = desktopHeldPageEffects(owner)?.opened ?? new Set<string>();
  for (const addr of prevCommittedStage.windows.keys()) {
    if (!nextSnap.windows.has(addr) && !(addr !== RADIO_ADDRESS && heldOpen.has(addr))) removed.push(addr);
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

  const heldChanged = changed ? pruneHeldByDelta(owner, d) : false;
  prevCommittedStage = {
    ownerDigest: owner,
    appliedToken: prevCommittedStage.appliedToken,
    windows: nextSnap.windows,
    focus: nextSnap.focus,
  };
  if (changed || heldChanged) {
    if (changed) bumpDeltaSeq(d);
    enqueueDeltaWrite(storage, gen);
  }
  return { changed, passive: false };
}

/** Sent operations NOT reflected in the fresh remote (ignoring focus and unrelated moves); only these can be ambiguous. */
function unabsorbedSentDelta(remote: ParsedRemoteDesktop, sent: PendingDelta): PendingDelta {
  const out = emptyDelta(sent.ownerDigest);
  out.seq = sent.seq;
  for (const [addr, page] of sent.opened) {
    if (!remote.byAddress.has(addr)) out.opened.set(addr, { ...page });
  }
  for (const addr of sent.closed) {
    if (remote.byAddress.has(addr)) out.closed.add(addr);
  }
  for (const [addr, pin] of sent.pinned) {
    const w = remote.byAddress.get(addr);
    if (!w || (w.app_context?.pinned === true) !== pin) out.pinned.set(addr, pin);
  }
  for (const [addr, op] of sent.frameOps) {
    const w = remote.byAddress.get(addr);
    let mismatch = !w;
    if (w) {
      const g = w.geometry;
      mismatch = Math.round(g.x) !== Math.round(op.x)
        || Math.round(g.y) !== Math.round(op.y)
        || Math.round(g.width) !== Math.round(op.w)
        || Math.round(g.height) !== Math.round(op.h)
        || w.mode !== op.mode;
    }
    if (mismatch) out.frameOps.set(addr, cloneFrameOp(op));
  }
  for (const [addr, b] of sent.baseline) {
    if (out.opened.has(addr) || out.pinned.has(addr)) out.baseline.set(addr, { ...b });
  }
  recomputeDeltaDirty(out);
  return out;
}

/** Prune held-bound ops already superseded by newer live pending operations (per operation). */
function pruneByLivePending(delta: PendingDelta, record: InflightRecord): PendingDelta {
  if (pendingDelta.dirty && pendingDelta.ownerDigest === record.ownerDigest) {
    supersedeHeldByNewerDelta(delta, pendingDelta);
  }
  return delta;
}

type InflightClass = 'unchanged' | 'absorbed' | 'ambiguous' | 'unknown';

function classifyInflight(record: InflightRecord, freshRemote: ParsedRemoteDesktop): InflightClass {
  const freshRevision = revisionToken(freshRemote.revision);
  if (!freshRevision) return 'unknown';
  if (freshRevision === record.baseRevision) return 'unchanged';
  const remaining = pruneByLivePending(unabsorbedSentDelta(freshRemote, record.delta), record);
  return remaining.dirty ? 'ambiguous' : 'absorbed';
}

function quarantineInflight(record: InflightRecord, sent: PendingDelta): void {
  const toHold = cloneDelta(sent);
  toHold.held = true;
  if (heldDelta && heldDelta.ownerDigest === record.ownerDigest && heldDelta.dirty) {
    const merged = mergeDeltas(heldDelta, toHold);
    merged.held = true;
    heldDelta = merged;
  } else {
    heldDelta = toHold;
  }
  if (pendingDelta.dirty && pendingDelta.ownerDigest === record.ownerDigest) {
    supersedeHeldByNewerDelta(heldDelta, pendingDelta);
    if (!heldDelta.dirty) heldDelta = null;
  }
  if (heldDelta && heldDelta.dirty) heldDelta.seq = ++nextDeltaSeq;
  clearInflight();
}

/** Resolve a quiescent recovery record against fresh remote state. Unchanged bases stay inflight for a guarded retry. */
function resolveInflightAgainstRemote(record: InflightRecord, freshRemote: ParsedRemoteDesktop): InflightClass {
  const kind = classifyInflight(record, freshRemote);
  if (kind === 'unchanged') return kind;
  if (kind === 'absorbed') {
    clearInflight();
    return kind;
  }
  const remaining = kind === 'unknown'
    ? pruneByLivePending(cloneDelta(record.delta), record)
    : pruneByLivePending(unabsorbedSentDelta(freshRemote, record.delta), record);
  if (remaining.dirty) quarantineInflight(record, remaining);
  else clearInflight();
  return kind;
}

/** Restore a taken delta to live pending only for its own still-current account; stale GET failures must never overwrite another owner. */
function restoreApplyingToLive(applying: PendingDelta, ownerDigest: string): boolean {
  if (sealingBlocked()) return false;
  if (pendingDelta.dirty && pendingDelta.ownerDigest !== ownerDigest) return false;
  pendingDelta = pendingDelta.dirty && pendingDelta.ownerDigest === ownerDigest
    ? mergeDeltas(applying, pendingDelta)
    : cloneDelta(applying);
  pendingDelta.held = false;
  if (!inflightRecord && inFlightDelta && inFlightDelta.ownerDigest === ownerDigest) inFlightDelta = null;
  return true;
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
      if (!opts.force && pulled && pulled.gen === gen && pulled.digest === auth.digest && !inflightRecord) {
        boundInPull = true;
        // Only overlay when the cached snapshot already has Exact windows; a Svelte-only/empty cached
        // remote must keep pages.ts's preserving-local-pages branch instead of turning pending opens
        // into a remote Exact list that drops preexisting local pages.
        const remote = pulled.remote.hasExact ? overlayPendingDelta(pulled.remote, auth.digest) : pulled.remote;
        return { digest: auth.digest, remote, rev: pulled.rev };
      }
      if (!opts.force && pullFlight && pullFlight.gen === gen && pullFlight.digest === auth.digest && pullFlight.runId === activeRun && !inflightRecord) {
        const joined = await pullFlight.p;
        if (gen !== accountGeneration() || sealingBlocked() || activeRun !== putRunId) return null;
        if (joined.ok) {
          boundInPull = true;
          if (joined.rev === snapshotRevision) {
            const remote = joined.remote.hasExact ? overlayPendingDelta(joined.remote, auth.digest) : joined.remote;
            return { digest: joined.digest, remote, rev: joined.rev };
          }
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
        if (deltaHydratedFor !== auth.digest) deltaHydratedFor = '';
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

          const hyd = await hydratePersistedDelta(storage, auth.digest, gen, { removeMismatch: true });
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

          // A pull racing an active PUT must not classify the pre-PUT GET: only a quiescent inflight
          // record (previous run/reload after a lost ACK) is reconciled here. While PUT is live its
          // sent delta stays in effectiveDeltaFor for the local view and is cleared only by the PUT result.
          // Resolve only after every pre-commit await and claim committedOrder synchronously before
          // awaiting durable delta/cache writes, so a newer commit cannot be regressed by this GET.
          let inflightWriteQueued = false;
          const resolveQuiescentInflight = (): void => {
            if (inflightRecord && inflightRecord.ownerDigest === auth.digest && putFlight === null) {
              resolveInflightAgainstRemote(inflightRecord, parsed);
              enqueueDeltaWrite(storage, gen);
              inflightWriteQueued = true;
            }
          };

          let effectiveRemote = parsed;
          if (parsed.hasExact) {
            resolveQuiescentInflight();
            committedOrder = order;
            const rev = ++snapshotRevision;
            if (untaggedOrForeignDesk || wasUnverified) bumpDeskWipeEpoch();
            verifiedOwner = auth.digest;
            committedPageSnapshot = { owner: auth.digest, pages: new Map(parsed.pages.map((p) => [canonical(p.address), p.pinned === true])) };
            if (pendingDelta.dirty && pendingDelta.ownerDigest === auth.digest) {
              enqueueDeltaWrite(storage, gen);
            }
            // Held is separate and ignored by effectiveDeltaFor; live newer pending stays visible.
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
            passthrough = parsed.passthrough.map(cloneWindow);
            byAddress = new Map([...parsed.byAddress.entries()].map(([k, v]) => [k, cloneWindow(v)]));
            // Cache the authoritative server snapshot only; callers/cached readers overlay live/inflight
            // pending edits themselves, so Discard or stale-cache reads cannot resurrect uncommitted ops.
            pulled = { gen, digest: auth.digest, remote: parsed, rev };
            notePagesOpenSet(auth.digest, effectiveRemote.pages.map((p) => p.address));
            lastSyncedSig = remoteSignature(parsed);
            const effSig = remoteSignature(effectiveRemote);
            const cacheEpoch = currentDeskWipeEpoch();
            // Always overwrite DESK_FRAMES_FILE even when framed list becomes empty (raw committed remote).
            await saveDesktopCache(storage, gen, parsed.frames, parsed.focus, parsed.minimized, parsed.maximized, parsed.maxSaved, auth.digest, cacheEpoch);
            if (inflightWriteQueued) await deltaSaveChain;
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
            if (order <= committedOrder) return { ok: false, refused: false, stale: true };
            resolveQuiescentInflight();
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
            committedPageSnapshot = { owner: auth.digest, pages: null };
            if (pendingDelta.dirty && pendingDelta.ownerDigest === auth.digest) {
              enqueueDeltaWrite(storage, gen);
            }
            if (lastAppliedSig !== lastSyncedSig) {
              lastAppliedSig = lastSyncedSig;
              syncEpoch += 1;
            }
            if (inflightWriteQueued) await deltaSaveChain;
            if (gen !== accountGeneration() || sealingBlocked() || activeRun !== putRunId) return { ok: false, refused: false };
            if (order !== committedOrder && pulled) {
              return { ok: true, digest: pulled.digest, remote: pulled.remote, rev: pulled.rev, order };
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

async function commitRemoteSnapshot(
  storage: Storage | undefined,
  gen: number,
  authDigest: string,
  remote: ParsedRemoteDesktop,
  order: number,
  opts: { absorbedRemote?: boolean; lastSig?: string } = {},
): Promise<boolean> {
  // Never let a stale transaction regress the monotonic remote-order fence. The caller's
  // synchronous in-memory claims (pulled/snapshotRevision/etc.) must happen before any await.
  if (order < committedOrder) return false;
  committedOrder = order;
  const rev = ++snapshotRevision;
  currentSessionDigest = authDigest;
  verifiedOwner = authDigest;
  passthrough = remote.passthrough.map(cloneWindow);
  byAddress = new Map([...remote.byAddress.entries()].map(([k, v]) => [k, cloneWindow(v)]));
  pulled = { gen, digest: authDigest, remote, rev };
  notePagesOpenSet(authDigest, remote.pages.map((p) => p.address));
  const sig = opts.lastSig ?? remoteSignature(remote);
  lastSyncedSig = sig;
  lastAppliedSig = sig;
  localCacheOwnerDigest = authDigest;
  committedPageSnapshot = { owner: authDigest, pages: remote.hasExact ? new Map(remote.pages.map((p) => [canonical(p.address), p.pinned === true])) : null };
  if (opts.absorbedRemote) syncEpoch += 1;
  const cacheEpoch = currentDeskWipeEpoch();
  if (remote.hasExact) {
    await saveDesktopCache(storage, gen, remote.frames, remote.focus, remote.minimized, remote.maximized, remote.maxSaved, authDigest, cacheEpoch);
  } else if (storage) {
    // Svelte-only remote has no committed Exact frames: preserve the same-owner local layout (matching
    // the pull path), wiping only untagged/foreign/oversize desk bytes.
    const localDesk = await loadDesktopStrict(storage, { width: 1440, height: 900 });
    const untaggedOrForeign = localDesk.kind === 'oversize'
      || (localDesk.kind === 'ok' && localDesk.data.ownerDigest !== authDigest);
    if (untaggedOrForeign) await wipeDeskFrames(storage);
  }
  return true;
}

/** Any PUT outcome (ACK, rejection, or uncertainty) invalidates every GET issued before the PUT settled. */
function markPutSettled(): number {
  const order = ++nextRemoteOrder;
  if (order > committedOrder) committedOrder = order;
  return order;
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
  let ackReconcileRetries = 0;
  const MAX_UNCONFIRMED_ACK_RECONCILES = 4;

  for (;;) {
    const myRun = putRunId;
    if (putFlight && putFlightRunId === myRun) {
      const joined = await putFlight;
      if (gen !== accountGeneration() || sealingBlocked() || myRun !== putRunId) return false;
      if (joined.refused) continue;
      if (!pendingDelta.dirty && !inflightRecord) return joined.ok;
      // Re-evaluate: another waiter may have started a newer run while we joined this one.
      continue;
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

      let ok = true;
      let ambiguousHeld = false;
      let unchangedRetry = false;
      let retryingUncertain = false;

      for (;;) {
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

        // Reconcile a durable inflight sent record before touching live pending.
        if (inflightRecord && inflightRecord.ownerDigest === auth.digest && !unchangedRetry) {
          const order = ++nextRemoteOrder;
          let freshRemote: ParsedRemoteDesktop;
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
            return { ok: false, refused: refusedHere(e) };
          }
          if (order <= committedOrder) continue;
          if (freshRemote.ownerId !== '') verifiedServerOwnerId = freshRemote.ownerId;
          const freshSig = remoteSignature(freshRemote);
          const absorbedRemote = freshSig !== lastSyncedSig && (lastSyncedSig !== '' || freshRemote.hasExact);
          // Resolve and commit the maintained order synchronously before awaiting durable writes;
          // a newer concurrent GET/PUT must never be regressed by this older reconcile response.
          const kind = resolveInflightAgainstRemote(inflightRecord, freshRemote);
          enqueueDeltaWrite(storage, gen, auth.digest);
          if (kind === 'unchanged') {
            // Keep the record inflight and retry only against the same base revision; a 409 later reclassifies.
            await deltaSaveChain;
            if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
            unchangedRetry = true;
            retryingUncertain = true;
            continue;
          }
          const committed = await commitRemoteSnapshot(storage, gen, auth.digest, freshRemote, order, { absorbedRemote, lastSig: freshSig });
          if (!committed) return { ok: false, refused: false };
          if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
          await deltaSaveChain;
          if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
          if (kind === 'absorbed') {
            if (pendingDelta.dirty && pendingDelta.ownerDigest === auth.digest) continue;
            return { ok: true, refused: false };
          }
          if (kind === 'ambiguous') {
            ambiguousHeld = true;
            if (pendingDelta.dirty && pendingDelta.ownerDigest === auth.digest) continue;
            return { ok: false, refused: false };
          }
          // unknown (old server/missing revision): held, commit fresh read authority without delta, no PUT.
          return { ok: false, refused: false };
        }

        let applying: PendingDelta;
        let freshRemote: ParsedRemoteDesktop;
        let order: number;
        let payloadLocalPages = opts.localPages;
        if (unchangedRetry && inflightRecord && inflightRecord.ownerDigest === auth.digest) {
          // Re-check the base right before retrying; never retry over a newer remote state.
          order = ++nextRemoteOrder;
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
            return { ok: false, refused: refusedHere(e) };
          }
          if (order <= committedOrder) continue;
          if (freshRemote.ownerId !== '') verifiedServerOwnerId = freshRemote.ownerId;
          const freshRevisionNow = revisionToken(freshRemote.revision);
          if (!freshRevisionNow || freshRevisionNow !== inflightRecord.baseRevision) {
            unchangedRetry = false;
            retryingUncertain = false;
            continue;
          }
          if (pendingDelta.dirty && pendingDelta.ownerDigest !== auth.digest) pendingDelta = emptyDelta(auth.digest);
          const sent = cloneDelta(inflightRecord.delta);
          sent.held = false;
          // Keep newer live pending completely separate from the retry. Only prune sent ops that the
          // newer local intent directly supersedes (e.g. closing W cancels retrying an unconfirmed open).
          if (pendingDelta.dirty && pendingDelta.ownerDigest === auth.digest) {
            supersedeHeldByNewerDelta(sent, pendingDelta, { keepOpenOnNewerOpen: true });
          }
          applying = sent;
          applying.held = false;
          const retrySeed = pruneRetryLocalPages(inflightRecord.localPages, pendingDelta);
          payloadLocalPages = retrySeed ? stripHeldFromLocalPagesSnapshot(retrySeed, auth.digest) : undefined;
          unchangedRetry = false;
        } else {
          unchangedRetry = false;
          retryingUncertain = false;
          payloadLocalPages = opts.localPages ? stripHeldFromLocalPagesSnapshot(opts.localPages, auth.digest) : undefined;
          if (!pendingDelta.dirty) return { ok: ambiguousHeld ? false : ok, refused: false };
          if (pendingDelta.ownerDigest !== auth.digest) {
            pendingDelta = emptyDelta(auth.digest);
            return { ok: false, refused: false };
          }
          applying = cloneDelta(pendingDelta);
          pendingDelta = emptyDelta(auth.digest);
          setStagedApplying(applying);
          enqueueDeltaWrite(storage, gen);
          await deltaSaveChain;
          if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
          order = ++nextRemoteOrder;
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
            if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
            if (currentSessionDigest !== '' && currentSessionDigest !== auth.digest) return { ok: false, refused: false };
            if (restoreApplyingToLive(applying, auth.digest)) {
              enqueueDeltaWrite(storage, gen);
              await deltaSaveChain;
            }
            return { ok: false, refused: refusedHere(e) };
          }
          if (order <= committedOrder) {
            if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
            if (currentSessionDigest !== '' && currentSessionDigest !== auth.digest) return { ok: false, refused: false };
            if (restoreApplyingToLive(applying, auth.digest)) {
              enqueueDeltaWrite(storage, gen);
              await deltaSaveChain;
            }
            continue;
          }
          if (freshRemote.ownerId !== '') verifiedServerOwnerId = freshRemote.ownerId;
        }

        const freshRevision = revisionToken(freshRemote.revision);
        const freshSig = remoteSignature(freshRemote);
        const absorbedRemote = freshSig !== lastSyncedSig && (lastSyncedSig !== '' || freshRemote.hasExact);
        const payload = mergeDeltaOntoRemote(freshRemote, applying, payloadLocalPages);
        const exactCount = payload.windows.filter(isExactWindow).length;
        const nextSig = payloadSignature(payload);

        if (nextSig !== freshSig && !freshRevision) {
          restoreApplyingToLive(applying, auth.digest);
          enqueueDeltaWrite(storage, gen);
          await deltaSaveChain;
          return { ok: false, refused: false };
        }
        if (exactCount === 0 && !retryingUncertain) {
          // No Exact windows exist on this remote and the local delta has no sendable Exact state:
          // preserve the parent contract (one GET, no PUT, no retry loop).
          clearInflight();
          enqueueDeltaWrite(storage, gen);
          await deltaSaveChain;
          return { ok: ambiguousHeld ? false : true, refused: false };
        }
        if (nextSig === freshSig && !retryingUncertain) {
          clearInflight();
          await commitRemoteSnapshot(storage, gen, auth.digest, freshRemote, order, { absorbedRemote, lastSig: freshSig });
          if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
          enqueueDeltaWrite(storage, gen);
          await deltaSaveChain;
          continue;
        }
        if (!freshRevision) {
          restoreApplyingToLive(applying, auth.digest);
          enqueueDeltaWrite(storage, gen);
          await deltaSaveChain;
          return { ok: false, refused: false };
        }

        // Record the exact sent delta + base revision durably BEFORE the PUT fetch.
        const priorInflight: InflightRecord | null = inflightRecord && inflightRecord.ownerDigest === auth.digest
          ? {
              ownerDigest: inflightRecord.ownerDigest,
              baseRevision: inflightRecord.baseRevision,
              delta: cloneDelta(inflightRecord.delta),
              ...(inflightRecord.localPages ? { localPages: cloneLocalPages(inflightRecord.localPages) } : {}),
            }
          : null;
        const record: InflightRecord = {
          ownerDigest: auth.digest,
          baseRevision: freshRevision,
          delta: cloneDelta(applying),
          ...(!retryingUncertain && !priorInflight ? { unsent: true } : {}),
          ...(payloadLocalPages ? { localPages: cloneLocalPages(payloadLocalPages) } : {}),
        };
        setInflight(record);
        enqueueDeltaWrite(storage, gen);
        await deltaSaveChain;
        if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
        const durable = await persistInflightDurable(storage, gen, auth.digest);
        if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
        if (!durable) {
          // No durable inflight record means no PUT may leave this device.
          if (priorInflight && retryingUncertain) {
            // Preserve the earlier uncertain record; newer live pending was never removed.
            setInflight(priorInflight);
          } else {
            clearInflight();
            restoreApplyingToLive(applying, auth.digest);
          }
          enqueueDeltaWrite(storage, gen);
          await deltaSaveChain;
          return { ok: false, refused: false };
        }
        // Recovery is now durable: from here the record may be sent, so never treat its ops as unsent
        // live fallback. Require live cleanup to hold only newer pending (or be absent) before the fetch.
        if (inflightRecord && inflightRecord.ownerDigest === auth.digest) inflightRecord.unsent = false;
        const liveClean = await persistLivePendingDurable(storage, gen, auth.digest);
        if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
        if (!liveClean) {
          // No clean live slot means no PUT may leave this device with an unsent fallback copy left behind.
          if (priorInflight && retryingUncertain) {
            setInflight(priorInflight);
          } else {
            clearInflight();
            restoreApplyingToLive(applying, auth.digest);
          }
          enqueueDeltaWrite(storage, gen);
          await deltaSaveChain;
          return { ok: false, refused: false };
        }

        let putReply: { body?: unknown } | null = null;
        let settleOrder = 0;
        try {
          putReply = await authedJSON(DESKTOP_STATE_PATH, {
            method: 'PUT',
            body: { ...payload, expected_revision: freshRevision },
          });
          if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
          settleOrder = markPutSettled();
        } catch (e) {
          if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
          settleOrder = markPutSettled();
          if (e instanceof HTTPError && e.status >= 400 && e.status < 500) {
            if (retryingUncertain) {
              // 409 reclassifies the prior uncertain record against fresh remote; 408/425/429 are
              // transient and keep the prior uncertain record for later retry.
              if (e.status === 409) {
                if (priorInflight) setInflight(priorInflight);
                enqueueDeltaWrite(storage, gen);
                await deltaSaveChain;
                if (conflictRetries >= MAX_PUSH_CONFLICT_RETRIES) return { ok: false, refused: false };
                conflictRetries += 1;
                unchangedRetry = false;
                continue;
              }
              if (e.status === 408 || e.status === 425 || e.status === 429) {
                if (priorInflight) setInflight(priorInflight);
                enqueueDeltaWrite(storage, gen);
                await deltaSaveChain;
                return { ok: false, refused: refusedHere(e) };
              }
              // Permanent non-409 4xx (e.g. 400/403/413/422): the uncertain sent intent cannot be
              // retried automatically. Quarantine that prior record as held (notice + explicit
              // Discard/Reapply) so newer live pending edits can sync independently instead of
              // retrying the rejected payload forever and holding the whole queue back.
              const rejectedRecord = priorInflight ?? inflightRecord;
              if (rejectedRecord) {
                quarantineInflight(rejectedRecord, cloneDelta(rejectedRecord.delta));
                if (heldDelta && heldDelta.dirty) ambiguousHeld = true;
              } else {
                clearInflight();
              }
              enqueueDeltaWrite(storage, gen);
              await deltaSaveChain;
              if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
              continue;
            }
            if (e.status === 409) {
              clearInflight();
              restoreApplyingToLive(applying, auth.digest);
              enqueueDeltaWrite(storage, gen);
              await deltaSaveChain;
              if (conflictRetries >= MAX_PUSH_CONFLICT_RETRIES) return { ok: false, refused: false };
              conflictRetries += 1;
              continue;
            }
            if (e.status === 408 || e.status === 425 || e.status === 429) {
              clearInflight();
              restoreApplyingToLive(applying, auth.digest);
              enqueueDeltaWrite(storage, gen);
              await deltaSaveChain;
              return { ok: false, refused: refusedHere(e) };
            }
            // Permanent non-409 4xx on a first attempt (e.g. proxy 403/413): hold the rejected intent
            // with a notice so later edits can sync and Reapply failing again cannot wedge live pending.
            const heldRecord: InflightRecord = {
              ownerDigest: auth.digest,
              baseRevision: freshRevision,
              delta: cloneDelta(applying),
            };
            quarantineInflight(heldRecord, cloneDelta(applying));
            if (heldDelta && heldDelta.dirty) ambiguousHeld = true;
            enqueueDeltaWrite(storage, gen, auth.digest);
            await deltaSaveChain;
            if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
            continue;
          }
          // Uncertain (network/timeout/5xx/non-JSON 200): retain inflight durably; live pending newer stays separate.
          return { ok: false, refused: refusedHere(e) };
        }
        const putBody = putReply?.body && typeof putReply.body === 'object' ? putReply.body as Record<string, unknown> : null;
        const returnedRevision = revisionToken(putBody?.revision);
        if (!returnedRevision) {
          if (ackReconcileRetries >= MAX_UNCONFIRMED_ACK_RECONCILES) return { ok: false, refused: false };
          ackReconcileRetries += 1;
          continue;
        }
        clearInflight();
        const updatedRemote = parseServerDesktopState({
          owner_id: freshRemote.ownerId,
          revision: returnedRevision,
          windows: payload.windows,
          active_window_id: payload.active_window_id,
        });
        await commitRemoteSnapshot(storage, gen, auth.digest, updatedRemote, settleOrder, { absorbedRemote, lastSig: nextSig });
        if (sealingBlocked() || gen !== accountGeneration() || myRun !== putRunId) return { ok: false, refused: false };
        enqueueDeltaWrite(storage, gen);
        await deltaSaveChain;
      }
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
  try { await storage.fs.rm(DESK_SYNC_RECOVERY_FILE); } catch { /* absent */ }
  try { await storage.fs.rm(DESK_SYNC_HELD_FILE); } catch { /* absent */ }
}

/** For unit tests: reset all module state to a clean launch. */
export function resetDesktopSyncForTest(): void {
  resetAccountMemory();
  sawOwnerMismatch = false;
  syncEpoch = 0;
  nextDeltaSeq = 0;
}
