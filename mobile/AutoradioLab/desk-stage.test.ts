// The WIMP desktop stage coordinator (desk-stage.ts) and its web-only contract chrome foundation (desk-stage.contract), written before them.
// Failure list:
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
//      f.z) with fixed windows hiding Close; pages.contract activates it only when deskOn (web host at 840 px and wider)
//      and keeps the exact single-stage stack otherwise; members-deskstage.contract mirrors the coordinator over pg.rows/vp.
//  S10 Reader/File/Mail windows are address-scoped: PageHost passes each window its own doc/info/msg from the focused resource
//      or the desk-only background list (rdocs/fvInfos/mmsgs), and those lists are empty below the desk breakpoint (no extra fetch).
//  S11 A sign-out generation move clears all per-window caches in reader.ts/files.ts/mail.ts (WindowResourceMap) and drops stale
//      in-flight completions; the focused window's answer is cached for the background list so losing focus never skeletons.
//  S12 Focusing a window raises only z and leaves every frame's geometry and stable order unchanged; fixed pages refuse close.
//  S13 Background windows are inert under a focus-catcher cover; Reader v2 blocks/hear-clips and Mail toggles/note are gated to
//      the focused address (no bleed into a background window); Reader/Files duplicate DOM ids are scoped to the focused window;
//      unfocused video windows are paused; background mail loads preserve the focused message's mail-*.html original.
import { beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { accountGeneration, nextGeneration, resetSeam } from './api.ts';
import {
  closeWindow, emptyDeskStage, FIXED_WINDOW_ADDRESSES, focusWindow, isFixedWindow, isWebDeskStage, moveWindow,
  openWindow, readingMeasureWidth, reconcileOpenWindows, resizeWindow, tileOpenWindows, WindowResourceMap,
} from './desk-stage.ts';
import {
  defaultFrame, DESK_BREAKPOINT, FRAME_MARGIN, FRAME_MIN_H, FRAME_MIN_W, MAX_WINDOWS, type DeskFrame, type Viewport,
} from './desk-layout.ts';

const DESK: Viewport = { width: 1440, height: 900 };
const WIDE: Viewport = { width: 840, height: 700 };
const PHONE: Viewport = { width: 393, height: 852 };
const read = (f: string): string => readFileSync(new URL(f, import.meta.url), 'utf8');

const rect = (f: DeskFrame) => ({ x: f.x, y: f.y, w: f.w, h: f.h });
const rectsByAddress = (s: { frames: DeskFrame[] }): Record<string, ReturnType<typeof rect>> =>
  Object.fromEntries(s.frames.map((f) => [f.address, rect(f)]));
const frameOf = (s: { frames: DeskFrame[] }, address: string): DeskFrame => s.frames.find((f) => f.address === address) as DeskFrame;
function inside(f: DeskFrame, vp: Viewport): boolean {
  return f.x >= FRAME_MARGIN && f.y >= FRAME_MARGIN && f.x + f.w <= vp.width - FRAME_MARGIN && f.y + f.h <= vp.height - FRAME_MARGIN;
}
function overlaps(a: DeskFrame, b: DeskFrame): boolean {
  return a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
}
const snapshot = (s: unknown): string => JSON.stringify(s);

beforeEach(() => { resetSeam(); });

describe('S1 isWebDeskStage', () => {
  test('true only on web at 840 px and above', () => {
    expect(DESK_BREAKPOINT).toBe(840);
    expect(isWebDeskStage(true, 840)).toBe(true);
    expect(isWebDeskStage(true, 1440)).toBe(true);
    expect(isWebDeskStage(true, 839)).toBe(false);
    expect(isWebDeskStage(true, 393)).toBe(false);
    expect(isWebDeskStage(true, NaN)).toBe(false);
    expect(isWebDeskStage(false, 1440)).toBe(false);
    expect(isWebDeskStage(false, 393)).toBe(false);
    expect(isWebDeskStage(false, 840)).toBe(false);
  });
});

describe('S2-S6 window state coordinator', () => {
  test('S2 openWindow opens cascaded frames in creation order, never duplicates and caps at 16', () => {
    const start = emptyDeskStage();
    const snap = snapshot(start);
    const a = openWindow(start, 'pub:/pub/texture/story-a', DESK);
    expect(snapshot(start)).toBe(snap);
    expect(a.frames).toHaveLength(1);
    expect(a.focus).toBe('pub:/pub/texture/story-a');
    expect(rect(a.frames[0])).toEqual(defaultFrame(0, DESK));
    expect(a.frames[0].z).toBe(0);

    const b = openWindow(a, 'pub:/pub/texture/story-b', DESK);
    expect(b.frames.map((f) => f.address)).toEqual(['pub:/pub/texture/story-a', 'pub:/pub/texture/story-b']);
    expect(rect(b.frames[1])).toEqual(defaultFrame(1, DESK));
    expect(b.focus).toBe('pub:/pub/texture/story-b');

    const again = openWindow(b, 'pub:/pub/texture/story-a', DESK);
    // Stable creation order: raising an existing window changes only z and focus, never the frame list or geometry.
    expect(again.frames).toHaveLength(2);
    expect(again.frames.map((f) => f.address)).toEqual(['pub:/pub/texture/story-a', 'pub:/pub/texture/story-b']);
    expect(again.frames.map((f) => f.z)).toEqual([1, 0]);
    expect(again.focus).toBe('pub:/pub/texture/story-a');
    expect(rect(frameOf(again, 'pub:/pub/texture/story-a'))).toEqual(rect(frameOf(a, 'pub:/pub/texture/story-a')));
    expect(rect(frameOf(again, 'pub:/pub/texture/story-b'))).toEqual(rect(frameOf(b, 'pub:/pub/texture/story-b')));

    expect(openWindow(again, '', DESK)).toEqual(again);
    expect(openWindow(again, 'x'.repeat(2049), DESK)).toEqual(again);

    let many = emptyDeskStage();
    for (let i = 0; i < MAX_WINDOWS; i++) many = openWindow(many, `file:/Docs/f${i}.md`, DESK);
    expect(many.frames).toHaveLength(MAX_WINDOWS);
    expect(many.frames.every((f, i) => f.z === i && inside(f, DESK))).toBe(true);
    const capped = openWindow(many, 'file:/Docs/overflow.md', DESK);
    expect(capped.frames).toHaveLength(MAX_WINDOWS);
    expect(capped.frames.map((f) => f.address)).toEqual(many.frames.map((f) => f.address));
    expect(capped.focus).toBe(many.focus);
    // an already-open address still raises at the cap
    const raised = openWindow(many, 'file:/Docs/f0.md', DESK);
    expect(raised.frames).toHaveLength(MAX_WINDOWS);
    expect(raised.frames.map((f) => f.address)).toEqual(many.frames.map((f) => f.address));
    expect(raised.focus).toBe('file:/Docs/f0.md');
    expect(frameOf(raised, 'file:/Docs/f0.md').z).toBe(MAX_WINDOWS - 1);
  });

  test('S3 closeWindow hands focus to the topmost remaining frame and never leaves a dangling focus', () => {
    let state = openWindow(emptyDeskStage(), 'pub:/pub/texture/a', DESK);
    state = openWindow(state, 'pub:/pub/texture/b', DESK);
    state = openWindow(state, 'choir-desk:', DESK);
    const snap = snapshot(state);
    const closedTop = closeWindow(state, 'choir-desk:');
    expect(snapshot(state)).toBe(snap);
    expect(closedTop.frames.map((f) => f.address)).toEqual(['pub:/pub/texture/a', 'pub:/pub/texture/b']);
    expect(closedTop.frames.map((f) => f.z)).toEqual([0, 1]);
    expect(closedTop.focus).toBe('pub:/pub/texture/b');

    const closedMiddle = closeWindow(state, 'pub:/pub/texture/b');
    expect(closedMiddle.frames.map((f) => f.address)).toEqual(['pub:/pub/texture/a', 'choir-desk:']);
    expect(closedMiddle.frames.map((f) => f.z)).toEqual([0, 1]);
    expect(closedMiddle.focus).toBe('choir-desk:');

    const closedAll = closeWindow(closeWindow(closeWindow(state, 'pub:/pub/texture/a'), 'pub:/pub/texture/b'), 'choir-desk:');
    expect(closedAll.frames).toEqual([]);
    expect(closedAll.focus).toBe('');
    const missing = closeWindow(state, 'nope:');
    expect(missing.frames.map((f) => f.address)).toEqual(state.frames.map((f) => f.address));
    expect(missing.focus).toBe('choir-desk:');
  });

  test('S3b closeWindow refuses fixed key pages cleanly (ui.contract isFixed)', () => {
    expect(FIXED_WINDOW_ADDRESSES).toEqual(['radio:', 'paper:front', 'textures:', 'file:/', 'mailbox:inbox', 'settings:root']);
    const ui = read('./ui.contract');
    for (const a of FIXED_WINDOW_ADDRESSES) expect(ui).toContain(`"${a}"`);
    let state = emptyDeskStage();
    for (const a of FIXED_WINDOW_ADDRESSES) {
      expect(isFixedWindow(a)).toBe(true);
      state = openWindow(state, a, DESK);
    }
    state = focusWindow(state, 'file:/');
    const snap = snapshot(state);
    for (const a of FIXED_WINDOW_ADDRESSES) {
      const closed = closeWindow(state, a);
      expect(closed.frames.map((f) => f.address)).toEqual(state.frames.map((f) => f.address));
      expect(closed.focus).toBe(state.focus);
      expect(closed.frames.map((f) => f.z)).toEqual(state.frames.map((f) => f.z));
      expect(snapshot(closed)).toBe(snap);
    }
    expect(isFixedWindow('pub:/pub/texture/story-a')).toBe(false);
    expect(isFixedWindow('choir-desk:')).toBe(false);
  });

  test('S4 focusWindow raises only paint order; missing is a no-op copy', () => {
    let state = openWindow(emptyDeskStage(), 'file:/Docs', DESK);
    state = openWindow(state, 'choir-desk:', DESK);
    state = openWindow(state, 'pub:/pub/texture/a', DESK);
    const snap = snapshot(state);
    const raised = focusWindow(state, 'file:/Docs');
    expect(snapshot(state)).toBe(snap);
    // Stable creation order: focusing never moves frames in the list; only z changes.
    expect(raised.frames.map((f) => f.address)).toEqual(['file:/Docs', 'choir-desk:', 'pub:/pub/texture/a']);
    expect(raised.frames.map((f) => f.z)).toEqual([2, 0, 1]);
    expect(raised.focus).toBe('file:/Docs');
    const same = focusWindow(raised, 'nope:');
    expect(same.frames).toEqual(raised.frames);
    expect(same.focus).toBe(raised.focus);
    expect(same.frames).not.toBe(raised.frames);
  });

  test('S4b raising a window leaves every window\u2019s (x, y, w, h) and stable order unchanged', () => {
    let state = openWindow(emptyDeskStage(), 'pub:/pub/texture/a', DESK);
    state = openWindow(state, 'file:/Docs', DESK);
    state = openWindow(state, 'choir-desk:', DESK);
    state = moveWindow(state, 'file:/Docs', 40, 25, DESK);
    state = resizeWindow(state, 'choir-desk:', -60, 50, DESK);
    const beforeRects = rectsByAddress(state);
    const beforeOrder = state.frames.map((f) => f.address);
    for (const target of ['pub:/pub/texture/a', 'choir-desk:', 'file:/Docs']) {
      const focused = focusWindow(state, target);
      expect(focused.frames.map((f) => f.address)).toEqual(beforeOrder);
      expect(rectsByAddress(focused)).toEqual(beforeRects);
      expect(focused.focus).toBe(target);
      expect(frameOf(focused, target).z).toBe(beforeOrder.length - 1);
    }
    // The same holds when an already-open address is raised through openWindow.
    const reopened = openWindow(state, 'pub:/pub/texture/a', DESK);
    expect(reopened.frames.map((f) => f.address)).toEqual(beforeOrder);
    expect(rectsByAddress(reopened)).toEqual(beforeRects);
  });

  test('S5 tileOpenWindows tiles every open frame and keeps the top window focused', () => {
    let state = openWindow(emptyDeskStage(), 'pub:/pub/texture/a', DESK);
    state = openWindow(state, 'pub:/pub/texture/b', DESK);
    state = openWindow(state, 'choir-desk:', DESK);
    state = focusWindow(state, 'pub:/pub/texture/a');
    const snap = snapshot(state);
    const tiled = tileOpenWindows(state, DESK);
    expect(snapshot(state)).toBe(snap);
    // Geometry tiles in stable creation order; paint order (z and focus) is preserved.
    expect(tiled.frames.map((f) => f.address)).toEqual(['pub:/pub/texture/a', 'pub:/pub/texture/b', 'choir-desk:']);
    expect(tiled.frames.map((f) => f.z)).toEqual([2, 0, 1]);
    expect(tiled.focus).toBe('pub:/pub/texture/a');
    expect(tiled.frames.every((f) => inside(f, DESK))).toBe(true);
    for (let i = 0; i < tiled.frames.length; i++) for (let j = i + 1; j < tiled.frames.length; j++) expect(overlaps(tiled.frames[i], tiled.frames[j])).toBe(false);

    const empty = tileOpenWindows(emptyDeskStage(), WIDE);
    expect(empty).toEqual({ frames: [], focus: '' });
  });

  test('S6 moveWindow and resizeWindow wrap moveFrame and resizeFrame purely', () => {
    let state = openWindow(emptyDeskStage(), 'paper:front', DESK);
    state = openWindow(state, 'mailbox:inbox', DESK);
    const snap = snapshot(state);
    const moved = moveWindow(state, 'mailbox:inbox', 30, 20, DESK);
    expect(snapshot(state)).toBe(snap);
    expect(moved.frames[0]).toEqual(state.frames[0]);
    expect(moved.frames[1].x).toBe(state.frames[1].x + 30);
    expect(moved.frames[1].y).toBe(state.frames[1].y + 20);
    expect(moved.focus).toBe(state.focus);
    const far = moveWindow(state, 'mailbox:inbox', -99999, -99999, DESK);
    expect(far.frames[1].x).toBe(FRAME_MARGIN);
    expect(far.frames[1].y).toBe(FRAME_MARGIN);

    const grown = resizeWindow(state, 'paper:front', 80, 40, DESK);
    expect(snapshot(state)).toBe(snap);
    expect(grown.frames[0].w).toBe(state.frames[0].w + 80);
    expect(grown.frames[0].h).toBe(state.frames[0].h + 40);
    expect(grown.frames[1]).toEqual(state.frames[1]);
    const tiny = resizeWindow(state, 'paper:front', -99999, -99999, DESK);
    expect(tiny.frames[0].w).toBe(FRAME_MIN_W);
    expect(tiny.frames[0].h).toBe(FRAME_MIN_H);
    expect(inside(moveWindow(state, 'paper:front', 99999, 99999, DESK).frames[0], DESK)).toBe(true);
  });

  test('reconcileOpenWindows keeps geometry and stable order, drops closed, appends new defaults', () => {
    let state = openWindow(emptyDeskStage(), 'pub:/pub/texture/a', DESK);
    state = openWindow(state, 'choir-desk:', DESK);
    state = focusWindow(state, 'pub:/pub/texture/a');
    const beforeA = rect(frameOf(state, 'pub:/pub/texture/a'));
    const reconciled = reconcileOpenWindows(state, ['pub:/pub/texture/a', 'file:/Docs'], DESK);
    expect(reconciled.frames.map((f) => f.address)).toEqual(['pub:/pub/texture/a', 'file:/Docs']);
    expect(rect(frameOf(reconciled, 'pub:/pub/texture/a'))).toEqual(beforeA);
    expect(rect(frameOf(reconciled, 'file:/Docs'))).toEqual(defaultFrame(1, DESK));
    expect(reconciled.frames.every((f) => inside(f, DESK))).toBe(true);
  });
});

describe('S7 WindowResourceMap address-scoped state', () => {
  test('two Reader addresses keep independent states; closing one leaves the other; a generation move clears all', () => {
    const map = new WindowResourceMap<{ scroll: number; draft: string }>();
    const gen = map.currentGeneration();
    const a = 'pub:/pub/texture/story-a';
    const b = 'pub:/pub/texture/story-b';
    const slotA = { scroll: 120, draft: 'note a' };
    const slotB = { scroll: 480, draft: 'note b' };
    expect(map.get(a)).toBeUndefined();
    expect(map.set(a, slotA, gen)).toBe(true);
    expect(map.set(b, slotB, gen)).toBe(true);
    expect(map.get(a)).toBe(slotA);
    expect(map.get(b)).toBe(slotB);
    expect(map.get(a)).not.toBe(map.get(b));
    expect(map.size()).toBe(2);
    expect(map.addresses()).toEqual([a, b]);
    expect(map.has(a)).toBe(true);

    // Updating one slot never changes the other.
    map.update(a, (prev) => ({ ...prev!, scroll: 999 }));
    expect(map.get(a)).toEqual({ scroll: 999, draft: 'note a' });
    expect(map.get(b)).toBe(slotB);

    // Closing one window removes only its slot.
    expect(map.delete(b)).toBe(true);
    expect(map.has(b)).toBe(false);
    expect(map.get(a)).toEqual({ scroll: 999, draft: 'note a' });
    expect(map.delete(b)).toBe(false);
    expect(map.size()).toBe(1);

    expect(map.set('choir-desk:', { scroll: 0, draft: '' }, gen)).toBe(true);
    expect(map.set('mailbox:inbox', { scroll: 0, draft: '' }, gen)).toBe(true);
    expect(map.size()).toBe(3);

    // Sign-out advances the account generation: every cached window slot is invalidated at once.
    nextGeneration();
    expect(map.size()).toBe(0);
    expect(map.get(a)).toBeUndefined();
    expect(map.has(a)).toBe(false);
    expect(map.addresses()).toEqual([]);
    expect(map.delete(a)).toBe(false);

    // The same addresses can be used again under the new generation, cleanly.
    const freshGen = map.currentGeneration();
    expect(freshGen).not.toBe(gen);
    expect(map.set(a, { scroll: 12, draft: 'new account' }, freshGen)).toBe(true);
    expect(map.get(a)).toEqual({ scroll: 12, draft: 'new account' });
    expect(map.get(b)).toBeUndefined();
  });

  test('set is generation-checked: a late async write captured before sign-out is discarded', () => {
    const map = new WindowResourceMap<{ loaded: boolean }>();
    const address = 'pub:/pub/texture/story-a';
    // The async read starts under this generation.
    const capturedGen = accountGeneration();
    expect(capturedGen).toBe(map.currentGeneration());
    // Sign-out lands while the read is in flight.
    nextGeneration();
    expect(accountGeneration()).not.toBe(capturedGen);
    // The stale completion is dropped instead of repopulating the cleared map.
    expect(map.set(address, { loaded: true }, capturedGen)).toBe(false);
    expect(map.get(address)).toBeUndefined();
    expect(map.size()).toBe(0);
    // A write carrying the current generation succeeds, and a wrong generation is refused without clobbering it.
    const current = map.currentGeneration();
    expect(map.set(address, { loaded: true }, current)).toBe(true);
    expect(map.set(address, { loaded: false }, current + 7)).toBe(false);
    expect(map.get(address)).toEqual({ loaded: true });
  });

  test('getOrCreate creates once per address and generation and rebuilds on invalidation', () => {
    const map = new WindowResourceMap<{ folder: string }>();
    let calls = 0;
    const one = map.getOrCreate('file:/Docs', () => { calls++; return { folder: 'Docs' }; });
    const again = map.getOrCreate('file:/Docs', () => { calls++; return { folder: 'Other' }; });
    const other = map.getOrCreate('file:/Music', () => { calls++; return { folder: 'Music' }; });
    expect(calls).toBe(2);
    expect(again).toBe(one);
    expect(other).not.toBe(one);
    nextGeneration();
    const fresh = map.getOrCreate('file:/Docs', () => { calls++; return { folder: 'Docs fresh' }; });
    expect(calls).toBe(3);
    expect(fresh).not.toBe(one);
    expect(fresh).toEqual({ folder: 'Docs fresh' });
  });
});

describe('S8 readingMeasureWidth', () => {
  test('stays inside the frame with inner padding and caps at a comfortable 65-75ch measure', () => {
    expect(readingMeasureWidth(1440)).toBe(680);
    expect(readingMeasureWidth(1000)).toBe(680);
    expect(readingMeasureWidth(800)).toBe(680);
    expect(readingMeasureWidth(712)).toBe(680);
    expect(readingMeasureWidth(600)).toBe(568);
    expect(readingMeasureWidth(FRAME_MIN_W)).toBe(FRAME_MIN_W - 32);
    expect(readingMeasureWidth(32)).toBe(0);
    expect(readingMeasureWidth(10)).toBe(0);
    expect(readingMeasureWidth(0)).toBe(0);
    expect(readingMeasureWidth(-50)).toBe(0);
    expect(readingMeasureWidth(NaN)).toBe(0);
    expect(readingMeasureWidth(Infinity)).toBe(0);
    for (const w of [320, 400, 600, 840, 1024, 1440, 2560]) {
      const m = readingMeasureWidth(w);
      expect(m).toBeGreaterThan(0);
      expect(m).toBeLessThanOrEqual(w);
      expect(m).toBeLessThanOrEqual(680);
    }
  });
});

describe('S9 contract foundation and single-stage host', () => {
  test('desk-stage.contract positions from explicit DeskFrame fields and hides Close on fixed pages', () => {
    const c = read('./desk-stage.contract');
    expect(c).toContain('shape DeskFrame');
    expect(c).toContain('f: DeskFrame');
    expect(c).toContain('component DeskStage');
    expect(c).toContain('component DeskWindowChrome');
    expect(c).toContain('fn deskStageOn(isWeb: bool, width: number): bool = isWeb and width >= 840');
    expect(c).toContain('min(max(frameWidth - 32, 0), 680)');
    expect(c).toContain('testId="desk-stage"');
    expect(c).toContain('testId=`desk-window-${f.address}`');
    expect(c).toContain('testId=`desk-window-bar-${f.address}`');
    expect(c).toContain('testId=`desk-window-focus-${f.address}`');
    expect(c).toContain('testId=`desk-window-tile-${f.address}`');
    expect(c).toContain('testId=`desk-window-close-${f.address}`');
    // Positioned from explicit frame fields, never from a recency loop index.
    expect(c).toContain('left=f.x top=f.y width=f.w height=f.h z-index=f.z');
    expect(c).not.toContain('deskFrameX');
    expect(c).not.toContain('deskFrameY');
    expect(c).not.toContain('deskFrameW');
    expect(c).not.toContain('deskFrameH');
    expect(c).not.toContain('for p, i');
    // Close is only rendered for non-fixed addresses (same ui.contract isFixed list as the coordinator).
    expect(c).toContain('use isFixed from "./ui.contract"');
    expect(c).toContain('if isFixed(f.address) == false');
    expect(c).toMatch(/if isFixed\(f\.address\) == false\n\s+button press=deskClose\(f\.address\)/);
    expect(c).toMatch(/column|row|text|button/);
    for (const bad of ['<div', '<span', '<svg', '<script', '<iframe', 'web-page', 'innerHTML']) expect(c, bad).not.toContain(bad);
    // The live pages.contract mount: wide-web desk stage when deskOn, the exact single-stage stack otherwise.
    const pages = read('./pages.contract');
    expect(pages).toContain('use DeskStage, DeskWindowChrome, DeskFrame, deskFrameAt from "./desk-stage.contract"');
    expect(pages).toContain('if deskOn');
    expect(pages).toContain('DeskStage()');
    expect(pages).toContain('derive deskAddrs = deskFrames.map(f => f.address)');
    expect(pages).toContain('for g in deskAddrs key=g');
    expect(pages).toContain('DeskWindowChrome(f=deskFrameAt(deskFrames, g)');
    expect(pages).toContain('PageFrame(address=g, onbd=onbd)');
    const stage = pages.slice(pages.indexOf('component PageStage'));
    expect(stage).toContain('derive kept = unfoldRoot.startsWith("paper:") ? unfoldRoot : ""');
    expect(stage).toContain('derive frames = kept == "" ? [pg.top] : (pg.top == kept or pg.top == "" ? [kept] : [kept, pg.top])');
    expect(stage).toContain('for g in frames key=g');
    expect(stage).toContain('opacity=(g == pg.top ? 1 : 0) inert=(g != pg.top) aria-hidden=(g != pg.top)');
    expect(stage).toContain('PageFrame(address=g, onbd=onbd)');
    // The desk coordinator lives in members-deskstage.contract, wired to pg.rows and the viewport; only wide web opens it.
    const desk = read('./members-deskstage.contract');
    expect(desk).toContain('derive deskOn = deskStageOn(inBrowser, vp.width)');
    expect(desk).toContain('derive deskOpenAddrs = pg.rows.map(r => r.address)');
    expect(desk).toContain('task deskSync when deskOn key=`${pg.top}|${deskOpenAddrs.join("\\n")}|${vp.width}|${vp.height}`');
    expect(desk).toContain('change(deskReconcileNow)');
    expect(desk).toContain('action deskFocus(address: string)');
    expect(desk).toContain('action deskTile');
    expect(desk).toContain('action deskClose(address: string)');
    expect(desk).toContain('if isFixed(address) == false and deskFrames');
    expect(desk).toContain('focusPage(address)');
    expect(desk).toContain('send pcs = pagesClose(address)');
    expect(desk).toContain('deskRaiseFrames');
    expect(desk).toContain('deskTileOpen');
    expect(desk).toContain('deskReconcileFrames');
    const app = read('./app.contract');
    expect(app).toContain('members "./members-deskstage.contract"');
    for (const name of ['deskOn', 'deskFrames', 'deskTiled', 'deskFocus', 'deskTile', 'deskClose', 'rdocs', 'fvInfos', 'mmsgs']) expect(app).toContain(name);
  });

  test('the coordinator is pure: no clock, randomness, DOM or storage writes', () => {
    const src = read('./desk-stage.ts');
    for (const bad of ['Date.now', 'new Date(', 'Math.random', 'performance.now', 'document.', 'window.', 'localStorage']) expect(src).not.toContain(bad);
  });
});

describe('S10-S12 address-scoped window resources and desk-only background lists', () => {
  test('S10 PageHost resolves each Reader/File/Mail window by its own address from the focused or background resource', () => {
    const pages = read('./pages.contract');
    expect(pages).toContain('rdoc: ReaderDoc');
    expect(pages).toContain('rdocs: ReaderDoc[]');
    expect(pages).toContain('fvInfo: FileInfo');
    expect(pages).toContain('fvInfos: FileInfo[]');
    expect(pages).toContain('mmsg: MailMessageView');
    expect(pages).toContain('mmsgs: MailMessageView[]');
    expect(pages).toContain('ReaderPage(address=address, title=title, doc=readerDocAt([rdoc].concat(rdocs), address))');
    expect(pages).toContain('FilePage(address=address, title=title, info=fileInfoAt([fvInfo].concat(fvInfos), address))');
    expect(pages).toContain('MailPage(address=address, title=title, msg=mailMessageAt([mmsg].concat(mmsgs), address))');
    // The page components and viewers use their own address-scoped value, never the focused global only.
    expect(read('./reader.contract')).toContain('component ReaderPage');
    expect(read('./reader.contract')).toContain('doc: ReaderDoc');
    expect(read('./reader.contract')).toContain('ReaderBody(address=address, doc=doc)');
    expect(read('./files.contract')).toContain('info: FileInfo');
    expect(read('./files.contract')).toContain('ImageViewer(info=info)');
    expect(read('./viewers.contract')).toContain('queueFilePlay("now", info.address, info.local, info.name)');
    expect(read('./mail.contract')).toContain('msg: MailMessageView');
    expect(read('./mail.contract')).toContain('MailMessage(address=address, title=title, msg=msg)');
    // Background lists exist only on the wide-web desk stage (empty on phones/narrow web = no extra fetch).
    const reader = read('./members-reader.contract');
    expect(reader).toContain('derive readerBgAddrs = deskOn ? deskOpenAddrs.filter(a => a != pg.top and (a.startsWith("pub:") or a.startsWith("texture:"))).slice(0, 15) : []');
    expect(reader).toContain('resource rdocs = readerWindowDoc(a, acs.state) for a in readerBgAddrs as shape ReaderDoc');
    expect(reader).toContain('mutation rack as shape ReaderAck refreshes tlist, rdoc, rdocs');
    const files = read('./members-files.contract');
    expect(files).toContain('derive fileBgAddrs = deskOn ? deskOpenAddrs.filter(a => a != pg.top and a.startsWith("file:") and a.endsWith("/") == false).slice(0, 15) : []');
    expect(files).toContain('resource fvInfos = fileWindowInfo(a, acs.state) for a in fileBgAddrs as shape FileInfo');
    expect(files).toContain('mutation fsM as shape FileListing refreshes fsList, fvInfo, fvInfos');
    const mail = read('./members-mail.contract');
    expect(mail).toContain('derive mailBgAddrs = deskOn ? deskOpenAddrs.filter(');
    expect(mail).toContain('resource mmsgs = mailWindowMessage(a, acs.state) for a in mailBgAddrs as shape MailMessageView');
    expect(mail).toContain('mutation mun as shape MailAck refreshes mbx, mfr, mmsg, mmsgs');
    // app.ts answers the three background window sources.
    const app = read('./app.ts');
    expect(app).toContain('readerWindowDoc: ([address, acc]) => readerWindowDoc(');
    expect(app).toContain('fileWindowInfo: ([address, _acct], _s, storage) => fileWindowInfo(');
    expect(app).toContain('mailWindowMessage: ([address, _acct], _store, storage) => mail.mailWindowMessage(');
  });

  test('S11 the shared window caches are generation-fenced and cleared by every wipe/forget path', () => {
    for (const [file, fn] of [['reader.ts', 'readerWindowDoc'], ['files.ts', 'fileWindowInfo'], ['mail.ts', 'mailWindowMessage']] as const) {
      const src = read(`./${file}`);
      expect(src).toContain('WindowResourceMap');
      expect(src).toContain('export async function ' + fn);
    }
    const reader = read('./reader.ts');
    expect(reader).toContain('windowDocs.set(address, { doc: d, state: accState }, gen)');
    expect(reader).toContain('windowDocs.clear()');
    expect(reader).toContain('windowDocs.delete(address)');
    const files = read('./files.ts');
    expect(files).toContain('windowInfos.set(a.address, { info, state: a.accState ?? \'\' }, gen)');
    expect(files).toContain('windowInfos.clear()');
    const mail = read('./mail.ts');
    expect(mail).toContain('windowMessages.set(address, { view, state: accState, original: wantOriginal }, gen)');
    expect(mail).toContain('windowMessages.clear()');
  });

  test('S12 contract test exercises the live wide-web desk stage, compact stack, fixed close hiding and two stories', () => {
    const t = read('./desk-stage.test.contract');
    expect(t).toContain('size 393x852');
    expect(t).toContain('expect state deskOn == false');
    expect(t).toContain('expect tree missing "desk-stage"');
    expect(t).toContain('size 1440x900');
    expect(t).toContain('expect tree missing "desk-window-close-radio:"');
    expect(t).toContain('expect tree missing "desk-window-close-paper:front"');
    expect(t).toContain('expect state deskFrames.0.z == 1');
    expect(t).toContain('expect state deskFrames.1.z == 0');
    expect(t).toContain('expect state deskTiled == true');
    expect(t).toContain('expect state rdocs.0.title == "First story of the day"');
    expect(t).toContain('expect tree missing "reader-loading"');
    expect(t).toContain('expect tree has "desk-window-cover-radio:"');
    expect(t).toContain('expect tree missing "desk-window-cover-paper:front"');
    expect(t).toContain('tap "desk-window-cover-radio:" at 8 160');
  });

  test('S13 background windows are inert under a focus cover; Reader v2/hear-clips and Mail toggles are address-gated', () => {
    const c = read('./desk-stage.contract');
    expect(c).toContain('inert=(focused == false)');
    expect(c).toContain('pointer-events=(focused ? "auto" : "none")');
    expect(c).toContain('testId=`desk-window-cover-${f.address}`');
    expect(c).toContain('press=deskFocus(f.address) testId=`desk-window-cover-${f.address}` position="absolute" inset=0');
    expect(c).toContain('aria-label=`Focus ${title}`');
    expect(c).toMatch(/if focused == false\n\s+button press=deskFocus\(f\.address\) testId=`desk-window-cover-\$\{f\.address\}`/);
    const reader = read('./reader.contract');
    expect(reader).toContain('use Theme, ReaderDoc, ReaderBlock, ReaderRun, ReaderCite, ReaderRef, ReaderPicture, PageList from "@choir/autoradio"');
    expect(reader).toContain('V2Block(b=b, address=address, size=size, lh=lh, live=(address == pg.top))');
    expect(reader).toContain('if address == pg.top and hearClips.rows.length > 0');
    expect(reader).toContain('column id=(address == pg.top ? "reader-sources" : `reader-sources-${address}`)');
    expect((reader.match(/scroll id=\(address == pg\.top \? "reader-scroll" : `reader-scroll-\$\{address\}`\)/g) ?? []).length).toBe(2);
    const blockViews = read('./texture-block-views.contract');
    expect(blockViews).toContain('derive found = live and rtyped.id == address ? rtyped.blocks.filter(t => t.id == b.id) : []');
    expect(blockViews).toContain('derive params = live ? rscn.params.filter(p => p.block == t.id) : []');
    expect(blockViews).toContain('derive outs = live ? rscn.outs.filter(o => o.block == t.id) : []');
    const mail = read('./mail.contract');
    expect(mail).toContain('derive mailQuoted = mailQuotedFor == address');
    expect(mail).toContain('derive mailOriginal = mailOriginalFor == address');
    expect(mail).toContain('derive mailNote = mailNoteFor == address ? mailNoteRaw : ""');
    const viewers = read('./viewers.contract');
    expect(viewers).toContain('derive transformId = info.address == pg.top ? "viewer-transform" : `viewer-transform-${info.address}`');
    expect(viewers).toContain('id=transformId');
    expect(viewers).toContain('transformDragFor=transformId');
    expect(viewers).toContain('video info.src id=(info.address == pg.top ? "viewer-video" : `viewer-video-${info.address}`)');
    expect(viewers).toContain('paused=(info.address != pg.top or fvHold)');
  });
});
