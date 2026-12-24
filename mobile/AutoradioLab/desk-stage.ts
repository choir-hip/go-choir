// The choir.news Exact Web WIMP desk's address-scoped window state coordinator, built on desk-layout.ts's pure frame geometry.
// Shared Exact code (no Swift/Kotlin), dependency-free except the account generation seam, runs under Bun tests and Exact Web.
//
// State model: `DeskStageState` is `{ frames, focus }`. `frames` is kept in stable creation order and each frame's geometry
// (`x`, `y`, `w`, `h`) is keyed by its `address`, never by its current position in the list. `z` is the paint order rank
// (0 at the bottom, `frames.length - 1` on top); raising or focusing a window changes only `z` and `focus`, never the
// array order or any window's geometry, so title bars are never reshuffled or covered by a recency reorder. Every function
// is pure: inputs are never mutated and a new state is returned. Windows are address-scoped: the open set is keyed by
// address (never a duplicate), and every window's resource state lives in a `WindowResourceMap<T>` keyed by `address`
// under the account generation, with generation-checked writes so a completion captured before a sign-out is discarded.
// The fixed key pages (Autoradio, Paper, Textures, Files, Mail, Settings; ui.contract `isFixed`) cannot be closed.
//
// Web-only boundary: the desk stage exists only on a web host at 840 px and wider (desk-layout.ts `deskMode`). Native hosts and
// narrow web viewports stay 100% on the single-stage stack; there is no switch and no native code.
//
// Failure list (desk-stage.test.ts):
//  S1  isWebDeskStage is true only on a web host at 840 px and above; native hosts and narrow web stay compact.
//  S2  openWindow opens cascaded frames in creation order, raises an existing address without duplicating or moving it,
//      ignores bad input, and caps at 16.
//  S3  closeWindow removes a non-fixed frame, reindexes z, and hands focus to the topmost remaining frame (or empty when
//      none); fixed addresses are refused cleanly.
//  S4  focusWindow raises only paint order (`z`) and focus; every window's (x, y, w, h) and stable order are unchanged.
//  S5  tileOpenWindows tiles every open frame cleanly via tileFrames and keeps the top window focused.
//  S6  moveWindow and resizeWindow are pure wrappers around moveFrame and resizeFrame.
//  S7  WindowResourceMap isolates slots per address; set is generation-checked so a late async write captured before a
//      sign-out is discarded after accountGeneration advances.
//  S8  readingMeasureWidth stays inside the frame bounds and caps at a comfortable 65-75ch reading measure on wide windows.
//  S9  desk-stage.contract is the component foundation positioned from explicit DeskFrame fields (f.x, f.y, f.w, f.h,
//      f.z) with fixed windows hiding Close; pages.contract mounts it only when deskOn (web host at 840 px and wider) and
//      keeps the exact single-stage stack otherwise; members-deskstage.contract mirrors this coordinator over pg.rows/vp.
//  S10 Reader, File and Mail windows are address-scoped by address prop (PageHost passes each window its own doc/info/msg from
//      the focused resource or the desk-only background lists rdocs/fvInfos/mmsgs; those lists are empty below the breakpoint).
//  S11 A sign-out generation move clears every per-window cache (WindowResourceMap) and drops stale in-flight completions;
//      the focused window's answer is cached for the background list so losing focus never shows a skeleton.
//  S12 Focusing raises only z and leaves every frame's geometry and stable order unchanged; fixed pages refuse close.
//  S19 A short landscape work area (844x390) lowers the minimum window height with the work area because desk-layout's
//      clampFrame/defaultFrame (mirrored by members-deskstage.contract) give a default window at least a third of the work
//      area of vertical travel while keeping the title bar on screen; desktop and iPad frames are unchanged.

import { accountGeneration } from './api.ts';
import {
  defaultFrame, deskMode, maximizedFrameGeometry, moveFrame, resizeFrame, tileFrames,
  MAX_WINDOWS, type DeskFrame, type Viewport,
} from './desk-layout.ts';

export const MAX_ADDRESS_LENGTH = 2048;

/** Comfortable reading measure: 65-75 characters per line, about 68-72ch in the 17px body face. */
export const READING_MEASURE_MAX = 680;
/** Inner padding of a window body: 16px on each side. */
export const READING_MEASURE_PADDING_X = 32;

/** The six key pages the launcher never removes (mirrors ui.contract `isFixed`, one list for both hosts). */
export const FIXED_WINDOW_ADDRESSES = ['radio:', 'paper:front', 'textures:', 'file:/', 'mailbox:inbox', 'settings:root'] as const;
const FIXED_WINDOW_SET = new Set<string>(FIXED_WINDOW_ADDRESSES);

/** True when the address is one of the fixed key pages that cannot be closed from the stage. */
export function isFixedWindow(address: string): boolean {
  return typeof address === 'string' && FIXED_WINDOW_SET.has(address);
}

export type DeskStageState = {
  frames: DeskFrame[];
  focus: string;
  tiled: boolean;
  floatFrames: DeskFrame[];
  minimized: string[];
  maximized: string;
  maxSaved: DeskFrame[];
};

/** The web-only desk stage is open only on a web host at 840 px and wider; native hosts (even wide tablets) stay compact. */
export function isWebDeskStage(isWebHost: boolean, viewportWidth: number): boolean {
  return isWebHost === true && deskMode(viewportWidth) === 'desk';
}

/** Comfortable reading width for story and document content inside a window: inside the frame's inner padding, capped at 680px. */
export function readingMeasureWidth(frameWidth: number): number {
  if (typeof frameWidth !== 'number' || !Number.isFinite(frameWidth) || frameWidth <= 0) return 0;
  const inner = Math.floor(frameWidth) - READING_MEASURE_PADDING_X;
  if (inner <= 0) return 0;
  return Math.min(inner, READING_MEASURE_MAX);
}

/** An empty stage: no frames, no focus, no tiled/minimized/maximized windows. */
export function emptyDeskStage(): DeskStageState {
  return { frames: [], focus: '', tiled: false, floatFrames: [], minimized: [], maximized: '', maxSaved: [] };
}

/** Rank `z` to a unique 0..n-1 paint order by existing z (ties keep stable array order); array order is never changed. */
function ranked(frames: DeskFrame[]): DeskFrame[] {
  const order = frames.map((f, i) => ({ i, z: f.z })).sort((a, b) => a.z - b.z || a.i - b.i);
  const zByIndex: number[] = new Array(frames.length);
  order.forEach((entry, rank) => { zByIndex[entry.i] = rank; });
  return frames.map((f, i) => (f.z === zByIndex[i] ? f : { ...f, z: zByIndex[i] }));
}

/** The address of the topmost frame (highest z), or "" when the list is empty. */
function topAddress(frames: readonly DeskFrame[]): string {
  let best: DeskFrame | undefined;
  for (const f of frames) if (!best || f.z > best.z) best = f;
  return best ? best.address : '';
}

/** The address of the topmost visible (not minimized) frame, or "" when none is visible. */
function topVisibleAddress(frames: readonly DeskFrame[], minimized: readonly string[]): string {
  return topAddress(frames.filter((f) => !minimized.includes(f.address)));
}

/** Raise an address to the top of paint order: only its z (and the re-rank of the others) changes, never geometry/order. */
function raised(frames: DeskFrame[], address: string): DeskFrame[] {
  if (!frames.some((f) => f.address === address)) return ranked(frames);
  const topZ = frames.length;
  return ranked(frames.map((f) => (f.address === address ? { ...f, z: topZ } : f)));
}

function sanitizedFrames(raw: unknown): DeskFrame[] {
  const list = Array.isArray(raw) ? (raw as DeskFrame[]) : [];
  const seen = new Set<string>();
  const out: DeskFrame[] = [];
  for (const f of list) {
    if (!f || typeof f.address !== 'string' || f.address === '' || f.address.length > MAX_ADDRESS_LENGTH || seen.has(f.address)) continue;
    seen.add(f.address);
    const z = typeof f.z === 'number' && Number.isFinite(f.z) ? Math.max(0, Math.trunc(f.z)) : out.length;
    out.push({ ...f, z });
  }
  return out;
}

/** Tile addresses while preserving the z rank each address already had in `source`. */
function tilePreservingZ(source: DeskFrame[], viewport: Viewport): DeskFrame[] {
  const zByAddress = new Map<string, number>();
  for (const f of source) zByAddress.set(f.address, f.z);
  const tiled = tileFrames(source.map((f) => f.address), viewport);
  return ranked(tiled.map((f) => ({ ...f, z: zByAddress.has(f.address) ? (zByAddress.get(f.address) as number) : f.z })));
}

/** Normalize an input state into a new state: fresh frames in stable order, z ranked bottom-to-top, focus on a visible open frame. */
function normalized(state: DeskStageState | undefined): DeskStageState {
  const rawFrames = sanitizedFrames(state && Array.isArray(state.frames) ? state.frames : []);
  const frames = ranked(rawFrames);
  const present = new Set(frames.map((f) => f.address));
  const tiled = state?.tiled === true && frames.length > 0;
  let floatFrames = frames.map((f) => ({ ...f }));
  if (tiled && state && Array.isArray(state.floatFrames)) {
    const floatMap = new Map(sanitizedFrames(state.floatFrames).map((f) => [f.address, f] as const));
    floatFrames = frames.map((f) => {
      const g = floatMap.get(f.address);
      return g ? { ...f, x: g.x, y: g.y, w: g.w, h: g.h } : { ...f };
    });
  }
  const minimized: string[] = [];
  const minRaw = state && Array.isArray(state.minimized) ? state.minimized : [];
  for (const a of minRaw) if (typeof a === 'string' && present.has(a) && !minimized.includes(a)) minimized.push(a);
  const maxRaw = state && typeof state.maximized === 'string' ? state.maximized : '';
  const maximized = maxRaw !== '' && present.has(maxRaw) && !minimized.includes(maxRaw) ? maxRaw : '';
  const savedRaw = state && Array.isArray(state.maxSaved) ? sanitizedFrames(state.maxSaved) : [];
  const maxSaved = savedRaw.filter((f) => present.has(f.address));
  const visible = frames.filter((f) => !minimized.includes(f.address));
  const focusRaw = state && typeof state.focus === 'string' ? state.focus : '';
  const focus = focusRaw !== '' && present.has(focusRaw) && !minimized.includes(focusRaw) ? focusRaw : topAddress(visible);
  return { frames, focus, tiled, floatFrames, minimized, maximized, maxSaved };
}

/** The visible (not minimized) windows in stable creation order. */
export function visibleFrames(state: DeskStageState): DeskFrame[] {
  const base = normalized(state);
  return base.frames.filter((f) => !base.minimized.includes(f.address));
}

/** Restore a maximized/tiled window list to its floating geometry, restoring the addressed window's pre-maximize rect too. */
function exitToFloat(base: DeskStageState, address: string): DeskStageState {
  let source = base.tiled ? base.floatFrames : base.frames;
  let maxSaved = base.maxSaved;
  let maximized = base.maximized;
  if (maximized === address) {
    const saved = maxSaved.find((f) => f.address === address);
    if (saved) source = source.map((f) => (f.address === address ? { ...f, x: saved.x, y: saved.y, w: saved.w, h: saved.h } : f));
    maxSaved = maxSaved.filter((f) => f.address !== address);
    maximized = '';
  }
  return { ...base, frames: source, floatFrames: source, tiled: false, maximized, maxSaved };
}

/** Open a window by address (stable creation order), or raise it if already open. Invalid addresses are ignored; at 16 windows a new one is refused. */
export function openWindow(state: DeskStageState, address: string, viewport: Viewport): DeskStageState {
  const base = normalized(state);
  if (typeof address !== 'string' || address === '' || address.length > MAX_ADDRESS_LENGTH) return base;
  if (base.frames.some((f) => f.address === address)) {
    const source = base.tiled ? base.floatFrames : base.frames;
    const raisedSource = raised(source, address);
    const frames = base.tiled ? tilePreservingZ(raisedSource, viewport) : raisedSource;
    return { ...base, frames, floatFrames: raisedSource, minimized: base.minimized.filter((a) => a !== address), focus: address };
  }
  if (base.frames.length >= MAX_WINDOWS) return base;
  const index = base.frames.length;
  const frame: DeskFrame = { address, ...defaultFrame(index, viewport, address), z: base.frames.length };
  const floatSource = ranked(base.frames.concat([frame]));
  const frames = base.tiled ? tilePreservingZ(floatSource, viewport) : floatSource;
  return { ...base, frames, floatFrames: floatSource, focus: address };
}

/** Close a non-fixed window and hand focus to the topmost remaining visible frame (or "" when none remain). Fixed key pages are refused. */
export function closeWindow(state: DeskStageState, address: string): DeskStageState {
  const base = normalized(state);
  if (isFixedWindow(address)) return base;
  if (!base.frames.some((f) => f.address === address)) return base;
  const frames = ranked(base.frames.filter((f) => f.address !== address));
  const floatFrames = ranked(base.floatFrames.filter((f) => f.address !== address));
  const minimized = base.minimized.filter((a) => a !== address);
  const maximized = base.maximized === address ? '' : base.maximized;
  const maxSaved = base.maxSaved.filter((f) => f.address !== address);
  const focus = topVisibleAddress(frames, minimized);
  return { ...base, frames, floatFrames, minimized, maximized, maxSaved, focus, tiled: base.tiled && frames.length > 0 };
}

/** Focus a window: raise its paint order (`z`) to the top, and un-minimize it if it was hidden. Geometry, array order and every other window's (x, y, w, h) stay put. */
export function focusWindow(state: DeskStageState, address: string): DeskStageState {
  const base = normalized(state);
  if (!base.frames.some((f) => f.address === address)) return base;
  const frames = raised(base.frames, address);
  const floatFrames = base.tiled ? raised(base.floatFrames, address) : frames;
  return { ...base, frames, floatFrames, minimized: base.minimized.filter((a) => a !== address), focus: address };
}

/** Tile every open window cleanly in the viewport in stable creation order, preserving paint order and keeping the top visible window focused.
 *  Tiling clears any maximized window (restoring its saved floating rect first) so focusing a tiled window never re-fills it over the tiles. */
export function tileOpenWindows(state: DeskStageState, viewport: Viewport): DeskStageState {
  const base = normalized(state);
  if (base.frames.length === 0) return { ...base, tiled: false, floatFrames: [], focus: '' };
  let source = base.tiled ? base.floatFrames : base.frames;
  if (base.maximized !== '') {
    const saved = base.maxSaved.find((f) => f.address === base.maximized);
    if (saved) source = source.map((f) => (f.address === base.maximized ? { ...f, x: saved.x, y: saved.y, w: saved.w, h: saved.h } : f));
  }
  const frames = tilePreservingZ(source, viewport);
  return { ...base, frames, floatFrames: source, tiled: true, maximized: '', maxSaved: [], focus: topVisibleAddress(frames, base.minimized) };
}

/** Drag one window by (dx, dy): raises/focuses it, exits tiled or maximized mode to floating geometry, and clamps inside the stage bounds. */
export function moveWindow(state: DeskStageState, address: string, dx: number, dy: number, viewport: Viewport): DeskStageState {
  const base = normalized(state);
  if (!base.frames.some((f) => f.address === address)) return base;
  const exited = exitToFloat(base, address);
  const moved = moveFrame(exited.frames, address, dx, dy, viewport);
  const frames = ranked(raised(moved, address));
  return { ...exited, frames, floatFrames: frames, minimized: exited.minimized.filter((a) => a !== address), focus: address };
}

/** Resize one window by (dw, dh): raises/focuses it, exits tiled or maximized mode to floating geometry, and clamps to min/max bounds. */
export function resizeWindow(state: DeskStageState, address: string, dw: number, dh: number, viewport: Viewport): DeskStageState {
  const base = normalized(state);
  if (!base.frames.some((f) => f.address === address)) return base;
  const exited = exitToFloat(base, address);
  const resized = resizeFrame(exited.frames, address, dw, dh, viewport);
  const frames = ranked(raised(resized, address));
  return { ...exited, frames, floatFrames: frames, minimized: exited.minimized.filter((a) => a !== address), focus: address };
}

/** Resize one window from an edge handle: "e" (right edge, width), "s" (bottom edge, height) or "se" (both). */
export function resizeWindowEdge(state: DeskStageState, address: string, edge: string, dx: number, dy: number, viewport: Viewport): DeskStageState {
  const dw = edge === 'e' || edge === 'se' ? dx : 0;
  const dh = edge === 's' || edge === 'se' ? dy : 0;
  return resizeWindow(state, address, dw, dh, viewport);
}

/** Maximize one window to fill the work area at top z, or restore its saved floating frame when it is already maximized. */
export function maximizeWindow(state: DeskStageState, address: string, viewport: Viewport): DeskStageState {
  const base = normalized(state);
  if (!base.frames.some((f) => f.address === address)) return base;
  const minimized = base.minimized.filter((a) => a !== address);
  if (base.maximized === address) {
    const saved = base.maxSaved.find((f) => f.address === address);
    let frames = base.frames;
    if (saved) frames = frames.map((f) => (f.address === address ? { ...f, x: saved.x, y: saved.y, w: saved.w, h: saved.h } : f));
    const raisedFrames = ranked(raised(frames, address));
    return { ...base, frames: raisedFrames, floatFrames: raisedFrames, tiled: false, maximized: '', maxSaved: base.maxSaved.filter((f) => f.address !== address), minimized, focus: address };
  }
  const fill = maximizedFrameGeometry(viewport);
  let source = base.tiled ? base.floatFrames : base.frames;
  let maxSaved = base.maxSaved;
  if (base.maximized !== '' && base.maximized !== address) {
    const prevSaved = maxSaved.find((f) => f.address === base.maximized);
    if (prevSaved) source = source.map((f) => (f.address === base.maximized ? { ...f, x: prevSaved.x, y: prevSaved.y, w: prevSaved.w, h: prevSaved.h } : f));
    maxSaved = maxSaved.filter((f) => f.address !== base.maximized);
  }
  const cur = source.find((f) => f.address === address) as DeskFrame;
  const savedFrame: DeskFrame = { ...cur, z: 0 };
  maxSaved = maxSaved.filter((f) => f.address !== address).concat([savedFrame]);
  const filled = source.map((f) => (f.address === address ? { ...f, x: fill.x, y: fill.y, w: fill.w, h: fill.h } : f));
  const frames = ranked(raised(filled, address));
  return { ...base, frames, floatFrames: frames, tiled: false, maximized: address, maxSaved, minimized, focus: address };
}

/** Minimize a window: hide it from the visible set without closing its page/frame; moves focus to the next topmost visible one. */
export function minimizeWindow(state: DeskStageState, address: string): DeskStageState {
  const base = normalized(state);
  if (!base.frames.some((f) => f.address === address)) return base;
  if (base.minimized.includes(address)) return base;
  let frames = base.frames;
  let floatFrames = base.floatFrames;
  let maxSaved = base.maxSaved;
  let maximized = base.maximized;
  if (maximized === address) {
    const saved = maxSaved.find((f) => f.address === address);
    if (saved) {
      const restore = (list: DeskFrame[]): DeskFrame[] => list.map((f) => (f.address === address ? { ...f, x: saved.x, y: saved.y, w: saved.w, h: saved.h } : f));
      frames = restore(frames);
      floatFrames = restore(floatFrames);
    }
    maxSaved = maxSaved.filter((f) => f.address !== address);
    maximized = '';
  }
  const minimized = base.minimized.concat([address]);
  const focus = base.focus === address ? topVisibleAddress(frames, minimized) : base.focus;
  return { ...base, frames, floatFrames, minimized, maximized, maxSaved, focus };
}

/** Restore a minimized window from the dock and bring it to the top focused. */
export function restoreWindow(state: DeskStageState, address: string): DeskStageState {
  const base = normalized(state);
  if (!base.frames.some((f) => f.address === address)) return base;
  const minimized = base.minimized.filter((a) => a !== address);
  const frames = ranked(raised(base.frames, address));
  const floatFrames = base.tiled ? raised(base.floatFrames, address) : frames;
  return { ...base, frames, floatFrames, minimized, focus: address };
}

/** Reconcile the open set with a list of open addresses: keep geometry and stable order, drop closed, append new defaults, cap at 16. */
export function reconcileOpenWindows(state: DeskStageState, openAddresses: readonly string[], viewport: Viewport): DeskStageState {
  const base = normalized(state);
  const wanted: string[] = [];
  for (const a of openAddresses) {
    if (typeof a !== 'string' || a === '' || a.length > MAX_ADDRESS_LENGTH || wanted.includes(a)) continue;
    wanted.push(a);
    if (wanted.length >= MAX_WINDOWS) break;
  }
  const source = base.tiled ? base.floatFrames : base.frames;
  const kept = source.filter((f) => wanted.includes(f.address));
  const keptAddresses = new Set(kept.map((f) => f.address));
  const additions = wanted.filter((a) => !keptAddresses.has(a));
  // Cascade each new window by its creation slot (existing count + its order among additions) and paint it above kept frames.
  const appended: DeskFrame[] = additions.map((a, i) => ({ address: a, ...defaultFrame(kept.length + i, viewport, a), z: base.frames.length + i }));
  const floatFrames = ranked(kept.concat(appended));
  const minimized = base.minimized.filter((a) => wanted.includes(a));
  const hasMax = base.maximized !== '' && wanted.includes(base.maximized) && !minimized.includes(base.maximized);
  const maximized = hasMax ? base.maximized : '';
  const maxSaved = base.maxSaved.filter((f) => wanted.includes(f.address) && (maximized !== '' || f.address !== base.maximized));
  let frames = base.tiled ? tilePreservingZ(floatFrames, viewport) : floatFrames;
  if (maximized !== '') {
    const fill = maximizedFrameGeometry(viewport);
    frames = ranked(raised(frames.map((f) => (f.address === maximized ? { ...f, x: fill.x, y: fill.y, w: fill.w, h: fill.h } : f)), maximized));
  }
  const hasFocus = base.focus !== '' && frames.some((f) => f.address === base.focus) && !minimized.includes(base.focus);
  const focus = hasFocus ? base.focus : topVisibleAddress(frames, minimized);
  return { ...base, frames, floatFrames, minimized, maximized, maxSaved, focus };
}

// ---- address-scoped resource slots ----

/**
 * Per-window resource state isolated by address and fenced by the account generation.
 * Two open Reader stories (`pub:/pub/texture/story-a`, `pub:/pub/texture/story-b`) each get their own slot; deleting one leaves
 * the other intact. Every write carries the generation captured when the async work started: after a sign-out (or another
 * account) advances `accountGeneration`, the cache clears and the stale write is dropped instead of repopulating the map.
 */
export class WindowResourceMap<T> {
  private slots = new Map<string, T>();
  private generation = -1;

  constructor(initialGeneration?: number) {
    if (initialGeneration !== undefined) this.generation = initialGeneration;
  }

  /** Clear every slot when the account generation moved; returns the current generation. */
  private sync(): number {
    const gen = accountGeneration();
    if (gen !== this.generation) {
      this.slots.clear();
      this.generation = gen;
    }
    return this.generation;
  }

  /** The account generation these slots currently belong to. */
  currentGeneration(): number {
    return this.sync();
  }

  get(address: string): T | undefined {
    this.sync();
    return this.slots.get(address);
  }

  has(address: string): boolean {
    this.sync();
    return this.slots.has(address);
  }

  /**
   * Store a slot only when the caller's captured `expectedGen` is still the current account generation.
   * Returns false (dropping the value) when a sign-out advanced the generation while the caller was awaiting.
   */
  set(address: string, value: T, expectedGen: number): boolean {
    const gen = this.sync();
    if (expectedGen !== gen) return false;
    this.slots.set(address, value);
    return true;
  }

  /** Replace or create the value for one address; the updater sees undefined when no slot exists. Synchronous under one generation. */
  update(address: string, updater: (current: T | undefined) => T): T {
    this.sync();
    const next = updater(this.slots.get(address));
    this.slots.set(address, next);
    return next;
  }

  /** Read the slot for an address, creating it on first use (and again under a new account generation). */
  getOrCreate(address: string, create: () => T): T {
    this.sync();
    if (this.slots.has(address)) return this.slots.get(address) as T;
    const value = create();
    this.slots.set(address, value);
    return value;
  }

  delete(address: string): boolean {
    this.sync();
    return this.slots.delete(address);
  }

  clear(): void {
    this.sync();
    this.slots.clear();
  }

  size(): number {
    this.sync();
    return this.slots.size;
  }

  addresses(): string[] {
    this.sync();
    return Array.from(this.slots.keys());
  }

  entries(): Array<[string, T]> {
    this.sync();
    return Array.from(this.slots.entries());
  }
}
