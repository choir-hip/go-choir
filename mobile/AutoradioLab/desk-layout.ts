// The choir.news Exact Web WIMP desk's pure foundation: breakpoint, frame geometry, tiling, persistence and URL routes.
// Shared Exact code (no Swift/Kotlin), dependency-free except the storage seam, runs under Bun tests and Exact Web.
//
// Geometry model: `DeskFrame` is `{ address, x, y, w, h, z }`; `frames` is ordered bottom-to-top (later paints above,
// last is focused) and `z` equals the frame's index, so array order and z never disagree. Every geometry function is
// pure: inputs are never mutated and a new array is returned.
//
// Failure list (desk-layout.test.ts):
//  L1  deskMode is compact below 840 and desk at 840 and above.
//  L2  defaultFrame stays inside the viewport margins, respects the work-area-dependent minimum height (240 where the work
//      area is comfortably tall; on a short landscape phone the minimum and default height both fall to two thirds of the
//      work area so a default window travels at least a third of it, while desktop and iPad default frames stay unchanged),
//      and cascades with the index.
//  L3  clampFrame pulls off-screen frames back, enforces size bounds, keeps the title bar on screen, and never emits non-finite coordinates.
//  L4  moveFrame and resizeFrame clamp the moved/resized frame only and leave the input array untouched.
//  L5  raiseFrame promotes the addressed frame to the top (end, highest z), deterministically.
//  L6  tileFrames: 1 fills the work area, 2 is side by side, 3 is one tall left + two stacked right, 4+ is a grid.
//  L7  syncFrames keeps geometry of open frames, drops closed ones, adds defaults for new ones, caps at 16 windows.
//  L8  loadDeskFrames tolerates missing, corrupt, oversized and malformed files; saveDeskFrames stays <= 16 KB.
//  L9  saveDeskFrames is generation-checked: a write that lands after a sign-out generation move is removed.
//  L10 wipeDeskFrames removes the file; account.ts wipes it and app.ts grants it.
//  U1  parseDeskURL: `/` desk, story `/pub/texture/<slug>[/v<n>]`, window `/p/<kind>/<rest>`.
//  U2  traversal, query, fragment, whitespace, unknown kind and malformed escapes answer `notfound`.
//  U3  formatDeskURL round-trips every route and rejects unsupported addresses to `/`.

import type { Storage } from './app.contract.d.ts';
import { accountGeneration, writeCurrent } from './api.ts';
import { refusedHere } from './refused.ts';

// ---- breakpoint and frame geometry ----

/** Exact's own desktop breakpoint (docs/design/choir-news-exact-wimp-lens-2026-12-21.md, G4). */
export const DESK_BREAKPOINT = 840;
export const FRAME_MARGIN = 12;
export const FRAME_MIN_W = 320;
export const FRAME_MIN_H = 240;
export const FRAME_GAP = 8;
/** Space kept clear at the bottom of the desktop stage for the floating bar (and the minimized dock), mirrored in members-deskstage.contract. */
export const DESK_BOTTOM_CLEARANCE = 104;
export const MAX_WINDOWS = 16;

export type Viewport = { width: number; height: number };
export type FrameGeometry = { x: number; y: number; w: number; h: number };
export type DeskFrame = { address: string; x: number; y: number; w: number; h: number; z: number };

/** The stage mode for a viewport width: desk frames at 840 px and above, the compact phone stage below. */
export function deskMode(viewportWidth: number): 'desk' | 'compact' {
  return Number.isFinite(viewportWidth) && viewportWidth >= DESK_BREAKPOINT ? 'desk' : 'compact';
}

const finite = (v: unknown): v is number => typeof v === 'number' && Number.isFinite(v);
const clampNum = (v: number, lo: number, hi: number): number => (v < lo ? lo : v > hi ? hi : v);

type WorkArea = { width: number; height: number; availW: number; availH: number; minW: number; maxW: number; minH: number; maxH: number };

function workArea(viewport: Viewport): WorkArea {
  const width = finite(viewport?.width) ? Math.max(1, Math.trunc(viewport.width)) : 1;
  const height = finite(viewport?.height) ? Math.max(1, Math.trunc(viewport.height)) : 1;
  const availW = Math.max(1, width - 2 * FRAME_MARGIN);
  const availH = Math.max(1, height - 2 * FRAME_MARGIN - DESK_BOTTOM_CLEARANCE);
  const minW = Math.max(1, Math.min(FRAME_MIN_W, availW));
  // Where the work area is comfortably tall (availH >= 360) the minimum stays 240; a short landscape work area
  // (844x390 gives availH = 262) lowers it to two thirds of the work area, leaving a third for vertical travel.
  const minH = Math.max(1, Math.min(FRAME_MIN_H, Math.floor((availH * 2) / 3)));
  return { width, height, availW, availH, minW, maxW: availW, minH, maxH: availH };
}

/** The full desktop work area a maximized window fills (margins kept, bottom bar clearance reserved). */
export function maximizedFrameGeometry(viewport: Viewport): FrameGeometry {
  const a = workArea(viewport);
  return { x: FRAME_MARGIN, y: FRAME_MARGIN, w: a.availW, h: a.availH };
}

/** Clamp one frame inside the viewport's margins (including the bottom bar clearance) and size bounds (title bar on screen, never NaN). */
export function clampFrame(frame: DeskFrame, viewport: Viewport): DeskFrame {
  const a = workArea(viewport);
  const w = clampNum(Math.round(finite(frame.w) ? frame.w : a.minW), a.minW, a.maxW);
  const h = clampNum(Math.round(finite(frame.h) ? frame.h : a.minH), a.minH, a.maxH);
  const maxX = Math.max(FRAME_MARGIN, a.width - FRAME_MARGIN - w);
  const maxY = Math.max(FRAME_MARGIN, a.height - FRAME_MARGIN - DESK_BOTTOM_CLEARANCE - h);
  const x = clampNum(Math.round(finite(frame.x) ? frame.x : FRAME_MARGIN), FRAME_MARGIN, maxX);
  const y = clampNum(Math.round(finite(frame.y) ? frame.y : FRAME_MARGIN), FRAME_MARGIN, maxY);
  const z = finite(frame.z) ? Math.max(0, Math.trunc(frame.z)) : 0;
  return { ...frame, x, y, w, h, z };
}

/** Comfortable content-width default frame for story and document windows (kind `reader` or `doc`). */
export const READER_DEFAULT_W = 688;

/** True for story and document page addresses (kindOf `reader`/`doc`): pub:, texture: and doc:. */
export function isReaderWindowAddress(address: string): boolean {
  return typeof address === 'string' && (address.startsWith('pub:') || address.startsWith('texture:') || address.startsWith('doc:'));
}

/** A smart cascaded initial geometry for the window at `index`, inside the viewport margins (min 320 x work-area minH).
 *  Reader and doc windows open at a comfortable content width (688 px, 86% of work-area height); other kinds keep 64% x 68%.
 *  On a short work area (up to SHORT_WORK_H) the default height is minH, so a default window keeps a third of the work area
 *  as vertical travel; above it the cap rises 2 px per px, with no jump, and is gone by 421. Desktop and iPad frames are unchanged. */
const SHORT_WORK_H = 360;
export function defaultFrame(index: number, viewport: Viewport, address = ''): FrameGeometry {
  const a = workArea(viewport);
  const reader = isReaderWindowAddress(address);
  const w = reader
    ? clampNum(Math.min(READER_DEFAULT_W, a.availW), a.minW, a.maxW)
    : clampNum(Math.round(a.availW * 0.64), a.minW, a.maxW);
  const rawH = Math.round(a.availH * (reader ? 0.86 : 0.68));
  const h = clampNum(Math.min(rawH, a.minH + 2 * Math.max(0, a.availH - SHORT_WORK_H)), a.minH, a.maxH);
  const spanX = Math.max(0, a.availW - w);
  const spanY = Math.max(0, a.availH - h);
  const step = 28;
  const k = finite(index) ? Math.max(0, Math.floor(index)) : 0;
  const stepsX = Math.max(1, Math.floor(spanX / step) + 1);
  const stepsY = Math.max(1, Math.floor(spanY / step) + 1);
  const x = FRAME_MARGIN + Math.min(spanX, (k % stepsX) * step);
  const y = FRAME_MARGIN + Math.min(spanY, (k % stepsY) * step);
  return { x, y, w, h };
}

/** Drag the addressed frame by (dx, dy), clamped to the viewport; every other frame is unchanged. */
export function moveFrame(frames: readonly DeskFrame[], address: string, dx: number, dy: number, viewport: Viewport): DeskFrame[] {
  const ddx = finite(dx) ? dx : 0;
  const ddy = finite(dy) ? dy : 0;
  return frames.map((f) => (f.address === address ? clampFrame({ ...f, x: f.x + ddx, y: f.y + ddy }, viewport) : f));
}

/** Resize the addressed frame by (dw, dh), clamped to the viewport and minimum size; others unchanged. */
export function resizeFrame(frames: readonly DeskFrame[], address: string, dw: number, dh: number, viewport: Viewport): DeskFrame[] {
  const ddw = finite(dw) ? dw : 0;
  const ddh = finite(dh) ? dh : 0;
  return frames.map((f) => (f.address === address ? clampFrame({ ...f, w: f.w + ddw, h: f.h + ddh }, viewport) : f));
}

function reindex(frames: DeskFrame[]): DeskFrame[] {
  return frames.map((f, i) => (f.z === i ? f : { ...f, z: i }));
}

/** Focus / raise: move the addressed frame to the end (top) of the paint order and reindex z. */
export function raiseFrame(frames: readonly DeskFrame[], address: string): DeskFrame[] {
  const i = frames.findIndex((f) => f.address === address);
  if (i < 0) return frames.slice();
  const out = frames.slice();
  const [hit] = out.splice(i, 1);
  out.push(hit);
  return reindex(out);
}

/** Automatic tiling (`Mod+\`): fill for 1, side-by-side for 2, one tall + two stacked for 3, balanced grid for 4+. */
export function tileFrames(addresses: readonly string[], viewport: Viewport): DeskFrame[] {
  const unique: string[] = [];
  for (const a of addresses) {
    if (typeof a !== 'string' || a === '' || unique.includes(a)) continue;
    unique.push(a);
    if (unique.length >= MAX_WINDOWS) break;
  }
  const n = unique.length;
  if (n === 0) return [];
  const a = workArea(viewport);
  const x0 = FRAME_MARGIN, y0 = FRAME_MARGIN, W = a.availW, H = a.availH, gap = FRAME_GAP;
  const rects: FrameGeometry[] = [];
  if (n === 1) {
    rects.push({ x: x0, y: y0, w: W, h: H });
  } else if (n === 2) {
    const left = Math.round((W - gap) / 2);
    const right = W - gap - left;
    rects.push({ x: x0, y: y0, w: left, h: H }, { x: x0 + left + gap, y: y0, w: right, h: H });
  } else if (n === 3) {
    const left = Math.round((W - gap) / 2);
    const right = W - gap - left;
    const top = Math.round((H - gap) / 2);
    const bottom = H - gap - top;
    rects.push(
      { x: x0, y: y0, w: left, h: H },
      { x: x0 + left + gap, y: y0, w: right, h: top },
      { x: x0 + left + gap, y: y0 + top + gap, w: right, h: bottom },
    );
  } else {
    const maxCols = Math.max(1, Math.floor((W + gap) / (FRAME_MIN_W + gap)));
    const cols = Math.max(1, Math.min(n, Math.min(Math.ceil(Math.sqrt(n)), maxCols)));
    const rows = Math.ceil(n / cols);
    const cellW = Math.max(1, Math.floor((W - gap * (cols - 1)) / cols));
    const cellH = Math.max(1, Math.floor((H - gap * (rows - 1)) / rows));
    for (let i = 0; i < n; i++) {
      const col = i % cols, row = Math.floor(i / cols);
      const x = x0 + col * (cellW + gap);
      const y = y0 + row * (cellH + gap);
      const w = col === cols - 1 ? W - col * (cellW + gap) : cellW;
      const h = row === rows - 1 ? H - row * (cellH + gap) : cellH;
      rects.push({ x, y, w: Math.max(1, w), h: Math.max(1, h) });
    }
  }
  return rects.map((r, i) => clampFrame({ address: unique[i], ...r, z: i }, viewport));
}

/** Reconcile frames with the open page set: keep geometry of open frames, drop closed ones, add defaults, cap at 16. */
export function syncFrames(frames: readonly DeskFrame[], openAddresses: readonly string[], viewport: Viewport): DeskFrame[] {
  const target: string[] = [];
  for (const a of openAddresses) {
    if (typeof a !== 'string' || a === '' || a.length > 2048 || target.includes(a)) continue;
    target.push(a);
    if (target.length >= MAX_WINDOWS) break;
  }
  const out: DeskFrame[] = [];
  const seen = new Set<string>();
  for (const f of frames) {
    if (!target.includes(f.address) || seen.has(f.address)) continue;
    seen.add(f.address);
    out.push(f);
  }
  for (const a of target) {
    if (seen.has(a)) continue;
    seen.add(a);
    out.push({ address: a, ...defaultFrame(out.length, viewport, a), z: out.length });
  }
  return reindex(out);
}

// ---- persistence (bounded 16 KB, corrupt-file tolerant, account-generation checked) ----

export const DESK_FRAMES_FILE = 'app:/data/desk-frames.json';
export const DESK_FRAMES_MAX_BYTES = 16 * 1024;
export const DESK_FRAMES_MAX_ADDRESS = 2048;

export type StrictJsonRead =
  | { kind: 'ok'; bytes: Uint8Array; text: string }
  | { kind: 'missing' }
  | { kind: 'oversize' }
  | { kind: 'error'; refused: boolean };

function isMissingFileError(e: unknown): boolean {
  if (refusedHere(e)) return false;
  const obj = e as { code?: unknown; name?: unknown; message?: unknown } | null;
  if (obj?.code === 'ENOENT' || obj?.name === 'NotFoundError') return true;
  const msg = String(obj?.message ?? e ?? '');
  return /\bENOENT\b|no such file|file not found|does not exist/i.test(msg);
}

/** Strict file reader that distinguishes genuine missing files, oversize files, and refused/I/O errors (`answers-let-go.md`). */
export async function readJsonStrict(storage: Storage | undefined, path: string, maxBytes: number): Promise<StrictJsonRead> {
  if (!storage) return { kind: 'missing' };
  let buf: ArrayBuffer;
  try {
    buf = await storage.fs.readFile(path);
  } catch (e) {
    if (isMissingFileError(e)) return { kind: 'missing' };
    return { kind: 'error', refused: refusedHere(e) };
  }
  if (!buf || typeof (buf as { byteLength?: unknown }).byteLength !== 'number') return { kind: 'missing' };
  const bytes = new Uint8Array(buf);
  if (bytes.byteLength === 0) return { kind: 'missing' };
  if (bytes.byteLength > maxBytes) return { kind: 'oversize' };
  return { kind: 'ok', bytes, text: new TextDecoder().decode(bytes) };
}

let deskWipeEpoch = 0;
let deskFileChain: Promise<unknown> = Promise.resolve();
export function currentDeskWipeEpoch(): number { return deskWipeEpoch; }
// An epoch-only transition must also retire an atomic write already handed
// to storage. Queue its wipe now, before any new-owner save can be queued.
let writingDesk: Storage | undefined;
export function bumpDeskWipeEpoch(): void {
  invalidateDesk(writingDesk);
}
function invalidateDesk(storage: Storage | undefined): void {
  deskWipeEpoch += 1;
  writingDesk = undefined;
  if (storage) {
    deskFileChain = deskFileChain.then(async () => {
      try { await storage.fs.rm(DESK_FRAMES_FILE); } catch { /* absent */ }
    });
  }
}

function writeDeskBytes(
  gen: number,
  storage: Storage,
  bytes: Uint8Array,
  expectedWipeEpoch?: number,
): Promise<boolean> {
  const startWipeEpoch = expectedWipeEpoch ?? deskWipeEpoch;
  if (gen !== accountGeneration() || startWipeEpoch !== deskWipeEpoch) {
    return Promise.resolve(false);
  }
  const run = deskFileChain.then(async (): Promise<boolean> => {
    if (gen !== accountGeneration() || startWipeEpoch !== deskWipeEpoch) return false;
    writingDesk = storage;
    try {
      const ok = await writeCurrent(gen, storage, DESK_FRAMES_FILE, bytes);
      return ok && gen === accountGeneration() && startWipeEpoch === deskWipeEpoch;
    } finally { writingDesk = undefined; }
  }, () => false);
  deskFileChain = run.then(() => undefined, () => undefined);
  return run;
}

/** Validate stored frames entry by entry: drop malformed entries and duplicates, clamp to viewport, order by z, cap 16. */
export function validatedFrames(raw: unknown, viewport: Viewport): DeskFrame[] {
  const entries = Array.isArray(raw)
    ? raw
    : raw && typeof raw === 'object' && Array.isArray((raw as { frames?: unknown }).frames) ? (raw as { frames: unknown[] }).frames : [];
  const candidates: { frame: DeskFrame; seq: number }[] = [];
  entries.forEach((entry, seq) => {
    if (!entry || typeof entry !== 'object') return;
    const o = entry as Record<string, unknown>;
    if (typeof o.address !== 'string' || o.address === '' || o.address.length > DESK_FRAMES_MAX_ADDRESS) return;
    if (!finite(o.x) || !finite(o.y) || !finite(o.w) || !finite(o.h)) return;
    const z = finite(o.z) ? Math.max(0, Math.trunc(o.z)) : seq;
    candidates.push({ frame: clampFrame({ address: o.address, x: o.x, y: o.y, w: o.w, h: o.h, z }, viewport), seq });
  });
  candidates.sort((a, b) => a.frame.z - b.frame.z || a.seq - b.seq);
  const out: DeskFrame[] = [];
  const seen = new Set<string>();
  for (const c of candidates) {
    if (seen.has(c.frame.address)) continue;
    seen.add(c.frame.address);
    out.push(c.frame);
  }
  return reindex(out.slice(-MAX_WINDOWS));
}

function encodeFrames(
  list: DeskFrame[],
  focus?: string,
  extra?: { minimized?: readonly string[]; maximized?: string; maxSaved?: readonly DeskFrame[]; ownerDigest?: string },
): Uint8Array {
  const payload: Record<string, unknown> = { frames: list, focus };
  if (extra?.minimized && extra.minimized.length > 0) payload.minimized = extra.minimized;
  if (extra?.maximized) payload.maximized = extra.maximized;
  if (extra?.maxSaved && extra.maxSaved.length > 0) payload.maxSaved = extra.maxSaved;
  if (extra?.ownerDigest) payload.ownerDigest = extra.ownerDigest;
  return new TextEncoder().encode(JSON.stringify(payload));
}

export type LoadedDesktop = {
  frames: DeskFrame[];
  focus: string;
  minimized: string[];
  maximized: string;
  maxSaved: DeskFrame[];
  ownerDigest: string;
};

/** Read the saved desk frames; missing, corrupt, oversized or malformed files answer [] (never a throw). */
export async function loadDeskFrames(storage: Storage | undefined, viewport: Viewport): Promise<DeskFrame[]> {
  return (await loadDesktop(storage, viewport)).frames;
}

export type StrictLoadedDesktop =
  | { kind: 'ok'; data: LoadedDesktop }
  | { kind: 'missing'; data: LoadedDesktop }
  | { kind: 'oversize'; data: LoadedDesktop }
  | { kind: 'error'; refused: boolean };

/** Strict desktop cache loader: NEVER mistakes a refused or I/O read failure for an absent/untagged file. */
export async function loadDesktopStrict(storage: Storage | undefined, viewport: Viewport): Promise<StrictLoadedDesktop> {
  const empty: LoadedDesktop = { frames: [], focus: '', minimized: [], maximized: '', maxSaved: [], ownerDigest: '' };
  if (!storage) return { kind: 'missing', data: empty };
  const gen = accountGeneration();
  const res = await readJsonStrict(storage, DESK_FRAMES_FILE, DESK_FRAMES_MAX_BYTES);
  if (res.kind === 'missing') return { kind: 'missing', data: empty };
  if (res.kind === 'oversize') return { kind: 'oversize', data: empty };
  if (res.kind === 'error') return { kind: 'error', refused: res.refused };
  if (gen !== accountGeneration()) return { kind: 'error', refused: false };
  let raw: unknown;
  try { raw = JSON.parse(res.text); } catch { return { kind: 'ok', data: empty }; }
  const frames = validatedFrames(raw, viewport);
  const obj = raw && typeof raw === 'object' ? (raw as Record<string, unknown>) : {};
  const focus = obj.focus;
  const ownerDigest = typeof obj.ownerDigest === 'string' ? obj.ownerDigest : '';
  const minimized = Array.isArray(obj.minimized)
    ? [...new Set(obj.minimized.filter((a): a is string => typeof a === 'string' && a !== '' && a.length <= DESK_FRAMES_MAX_ADDRESS && frames.some((f) => f.address === a)))]
    : [];
  const rawMax = typeof obj.maximized === 'string' ? obj.maximized : '';
  const maximized = rawMax !== '' && frames.some((f) => f.address === rawMax) && !minimized.includes(rawMax) ? rawMax : '';
  const maxSaved = maximized !== '' ? validatedFrames(obj.maxSaved, viewport).filter((f) => f.address === maximized) : [];
  return {
    kind: 'ok',
    data: {
      frames,
      focus: typeof focus === 'string' && (focus === '' || frames.some((f) => f.address === focus))
        ? focus : frames.at(-1)?.address ?? '',
      minimized,
      maximized,
      maxSaved,
      ownerDigest,
    },
  };
}

export async function loadDesktop(storage: Storage | undefined, viewport: Viewport): Promise<LoadedDesktop> {
  const empty: LoadedDesktop = { frames: [], focus: '', minimized: [], maximized: '', maxSaved: [], ownerDigest: '' };
  const res = await loadDesktopStrict(storage, viewport);
  return res.kind === 'error' ? empty : res.data;
}

/** Write the desk frames (bounded to 16 KB, keeping the top windows when trimming). Returns false when absent, oversized or stale. */
export async function saveDeskFrames(
  storage: Storage | undefined,
  frames: readonly DeskFrame[],
  viewport: Viewport,
  focus?: string,
  extra?: { minimized?: readonly string[]; maximized?: string; maxSaved?: readonly DeskFrame[]; ownerDigest?: string; expectedWipeEpoch?: number },
): Promise<boolean> {
  if (!storage) return false;
  const startWipeEpoch = extra?.expectedWipeEpoch ?? deskWipeEpoch;
  if (startWipeEpoch !== deskWipeEpoch) return false;
  const gen = accountGeneration();
  const list = validatedFrames({ frames }, viewport);
  const cleanExtra = extra ? {
    minimized: (extra.minimized ?? []).filter((a) => typeof a === 'string' && list.some((f) => f.address === a)),
    maximized: typeof extra.maximized === 'string' && list.some((f) => f.address === extra.maximized) ? extra.maximized : '',
    maxSaved: extra.maxSaved ? validatedFrames({ frames: extra.maxSaved }, viewport).filter((f) => f.address === extra.maximized) : [],
    ownerDigest: typeof extra.ownerDigest === 'string' ? extra.ownerDigest : '',
  } : undefined;
  let n = list.length;
  let bytes = encodeFrames(list, focus, cleanExtra);
  while (n > 1 && bytes.byteLength > DESK_FRAMES_MAX_BYTES) { n -= 1; bytes = encodeFrames(reindex(list.slice(list.length - n)), focus, cleanExtra ? { ownerDigest: cleanExtra.ownerDigest } : undefined); }
  if (bytes.byteLength > DESK_FRAMES_MAX_BYTES) return false;
  return writeDeskBytes(gen, storage, bytes, startWipeEpoch);
}

/** Cache a remote desktop snapshot without prematurely clamping to a viewport (loadDesktop clamps on read). */
export async function saveDesktopCache(
  storage: Storage | undefined,
  gen: number,
  frames: readonly DeskFrame[],
  focus: string,
  minimized: readonly string[],
  maximized: string,
  maxSaved: readonly DeskFrame[],
  ownerDigest = '',
  expectedWipeEpoch?: number,
): Promise<boolean> {
  if (!storage || gen !== accountGeneration()) return false;
  const startWipeEpoch = expectedWipeEpoch ?? deskWipeEpoch;
  if (startWipeEpoch !== deskWipeEpoch) return false;
  const deduped: DeskFrame[] = [];
  const seenAll = new Set<string>();
  for (const f of frames) {
    if (!f || typeof f.address !== 'string' || f.address === '' || f.address.length > DESK_FRAMES_MAX_ADDRESS || seenAll.has(f.address)) continue;
    if (!finite(f.x) || !finite(f.y) || !finite(f.w) || !finite(f.h)) continue;
    seenAll.add(f.address);
    deduped.push({
      address: f.address,
      x: Math.round(f.x),
      y: Math.round(f.y),
      w: Math.max(1, Math.round(f.w)),
      h: Math.max(1, Math.round(f.h)),
      z: finite(f.z) ? Math.max(0, Math.trunc(f.z)) : deduped.length,
    });
  }
  deduped.sort((a, b) => a.z - b.z);
  const cleanFrames = reindex(deduped.slice(-MAX_WINDOWS));
  const seen = new Set(cleanFrames.map((f) => f.address));
  const cleanExtra = {
    minimized: minimized.filter((a) => typeof a === 'string' && seen.has(a)),
    maximized: typeof maximized === 'string' && seen.has(maximized) ? maximized : '',
    maxSaved: maxSaved
      .filter((f) => f && f.address === maximized && finite(f.x) && finite(f.y) && finite(f.w) && finite(f.h))
      .map((f) => ({ address: f.address, x: Math.round(f.x), y: Math.round(f.y), w: Math.max(1, Math.round(f.w)), h: Math.max(1, Math.round(f.h)), z: 0 })),
    ownerDigest,
  };
  let n = cleanFrames.length;
  let bytes = encodeFrames(cleanFrames, focus, cleanExtra);
  while (n > 1 && bytes.byteLength > DESK_FRAMES_MAX_BYTES) { n -= 1; bytes = encodeFrames(reindex(cleanFrames.slice(cleanFrames.length - n)), focus, ownerDigest ? { ownerDigest } : undefined); }
  if (bytes.byteLength > DESK_FRAMES_MAX_BYTES) return false;
  return writeDeskBytes(gen, storage, bytes, startWipeEpoch);
}

/** Sign-out (account.ts `desk-frames`): remove the saved frames; memory is the caller's. */
export async function wipeDeskFrames(storage: Storage | undefined): Promise<void> {
  invalidateDesk(storage ?? writingDesk);
  await deskFileChain;
}

// ---- URL route codec (G5) ----

export type DeskRoute =
  | { kind: 'desk'; address: '' }
  | { kind: 'story'; address: string }
  | { kind: 'window'; address: string }
  | { kind: 'notfound'; address: '' };

export const SAFE_PAGE_KINDS = ['radio', 'paper', 'textures', 'file', 'mailbox', 'settings', 'shows', 'notebook', 'takes', 'reader', 'imported', 'choir-desk'] as const;
const SAFE_PAGE_KIND_SET = new Set<string>(SAFE_PAGE_KINDS);

const notFound = (): DeskRoute => ({ kind: 'notfound', address: '' });

function decodeSegment(raw: string): string | null {
  if (raw === '') return '';
  let s: string;
  try { s = decodeURIComponent(raw); } catch { return null; }
  if (s === '.' || s === '..') return null;
  if (/[\s\u0000-\u001f\u007f\\/?#<>"'`]/.test(s)) return null;
  return s;
}

function validStorySlug(slug: string): boolean {
  if (slug === '' || slug.length > 200) return false;
  if (slug.includes('..') || slug.includes('/')) return false;
  return /^[A-Za-z0-9][A-Za-z0-9._~-]*$/.test(slug);
}

/** Parse a pathname: `/` desk, `/pub/texture/<slug>[/v<n>]` story, `/p/<kind>[/<rest>]` window, else notfound. */
export function parseDeskURL(pathname: string): DeskRoute {
  if (typeof pathname !== 'string' || pathname === '' || pathname.length > 4096) return notFound();
  if (!pathname.startsWith('/') || /[\s\u0000-\u001f\u007f\\?#]/.test(pathname)) return notFound();
  if (pathname === '/') return { kind: 'desk', address: '' };
  if (pathname.startsWith('/pub/texture/')) {
    const segments = pathname.slice('/pub/texture/'.length).split('/');
    if (segments.length < 1 || segments.length > 2) return notFound();
    const slug = decodeSegment(segments[0]);
    if (slug === null || !validStorySlug(slug)) return notFound();
    let address = `pub:/pub/texture/${slug}`;
    if (segments.length === 2) {
      const ver = segments[1];
      if (!/^v\d{1,6}$/.test(ver)) return notFound();
      address += `/${ver}`;
    }
    return { kind: 'story', address };
  }
  if (pathname.startsWith('/p/')) {
    const rest = pathname.slice(3);
    const slash = rest.indexOf('/');
    const kind = slash < 0 ? rest : rest.slice(0, slash);
    if (!SAFE_PAGE_KIND_SET.has(kind)) return notFound();
    const rawRest = slash < 0 ? '' : rest.slice(slash + 1);
    if (rawRest.length > 2048) return notFound();
    const parts: string[] = [];
    for (const seg of rawRest.split('/')) {
      const decoded = decodeSegment(seg);
      if (decoded === null) return notFound();
      parts.push(decoded);
    }
    return { kind: 'window', address: `${kind}:${parts.join('/')}` };
  }
  return notFound();
}

/** The URL for an address: `/` for the desk, `/pub/texture/...` for a story, `/p/<kind>[/<rest>]` for a page; `/` when unsupported. */
export function formatDeskURL(address: string): string {
  if (typeof address !== 'string' || address === '') return '/';
  if (address.startsWith('pub:')) {
    const rest = address.slice(4);
    const parsed = parseDeskURL(rest);
    return parsed.kind === 'story' && parsed.address === address ? rest : '/';
  }
  const i = address.indexOf(':');
  if (i <= 0) return '/';
  const kind = address.slice(0, i);
  if (!SAFE_PAGE_KIND_SET.has(kind)) return '/';
  const tail = address.slice(i + 1);
  const encoded = tail === '' ? '' : tail.split('/').map(encodeURIComponent).join('/');
  const path = `/p/${kind}${tail === '' ? '' : '/' + encoded}`;
  const parsed = parseDeskURL(path);
  return parsed.kind === 'window' && parsed.address === address ? path : '/';
}
