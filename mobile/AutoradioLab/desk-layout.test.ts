// The WIMP desk's pure foundation (desk-layout.ts): breakpoint, frame geometry, tiling, sync, persistence, URL codec.
// Failure list: L1-L10 and U1-U3 at the top of desk-layout.ts; one test per item below.
import { beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { nextGeneration, resetSeam } from './api.ts';
import {
  clampFrame, defaultFrame, deskMode, DESK_BOTTOM_CLEARANCE, DESK_BREAKPOINT, DESK_FRAMES_FILE, DESK_FRAMES_MAX_BYTES, formatDeskURL,
  FRAME_GAP, FRAME_MARGIN, FRAME_MIN_H, FRAME_MIN_W, loadDeskFrames, MAX_WINDOWS, moveFrame, parseDeskURL,
  raiseFrame, resizeFrame, SAFE_PAGE_KINDS, saveDeskFrames, syncFrames, tileFrames, wipeDeskFrames,
  type DeskFrame, type Viewport,
} from './desk-layout.ts';

const DESK: Viewport = { width: 1440, height: 900 };
const WIDE: Viewport = { width: 840, height: 700 };
const PHONE: Viewport = { width: 393, height: 852 };
const enc = (s: string): Uint8Array => new TextEncoder().encode(s);

const files = new Map<string, Uint8Array>();
const storage = {
  fs: {
    readFile: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return b; },
    atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); },
    rm: async (p: string) => { files.delete(p); },
  },
} as never;

beforeEach(() => { files.clear(); resetSeam(); });

const rect = (f: DeskFrame) => ({ x: f.x, y: f.y, w: f.w, h: f.h });
function overlaps(a: DeskFrame, b: DeskFrame): boolean {
  return a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
}
function inside(f: DeskFrame, vp: Viewport): boolean {
  return f.x >= FRAME_MARGIN && f.y >= FRAME_MARGIN && f.x + f.w <= vp.width - FRAME_MARGIN && f.y + f.h <= vp.height - FRAME_MARGIN;
}
function aboveBar(f: DeskFrame, vp: Viewport): boolean {
  return f.y + f.h <= vp.height - FRAME_MARGIN - DESK_BOTTOM_CLEARANCE;
}

describe('L1 deskMode', () => {
  test('compact below 840, desk at 840 and above', () => {
    expect(deskMode(0)).toBe('compact');
    expect(deskMode(393)).toBe('compact');
    expect(deskMode(839)).toBe('compact');
    expect(deskMode(DESK_BREAKPOINT)).toBe('desk');
    expect(deskMode(840)).toBe('desk');
    expect(deskMode(1440)).toBe('desk');
    expect(deskMode(NaN)).toBe('compact');
  });
});

describe('L2 defaultFrame', () => {
  test('inside the viewport margins, at least 320x240, and cascades with the index', () => {
    const first = defaultFrame(0, DESK);
    expect(first.x).toBe(FRAME_MARGIN); expect(first.y).toBe(FRAME_MARGIN);
    expect(first.w).toBeGreaterThanOrEqual(FRAME_MIN_W); expect(first.h).toBeGreaterThanOrEqual(FRAME_MIN_H);
    const later = defaultFrame(3, DESK);
    expect(later.x).toBeGreaterThan(first.x); expect(later.y).toBeGreaterThan(first.y);
    for (let i = 0; i < MAX_WINDOWS; i++) {
      const f = { address: `paper:${i}`, ...defaultFrame(i, DESK), z: i };
      expect(inside(f, DESK)).toBe(true);
      expect(aboveBar(f, DESK)).toBe(true);
      expect(f.w).toBeGreaterThanOrEqual(FRAME_MIN_W);
      expect(f.h).toBeGreaterThanOrEqual(FRAME_MIN_H);
    }
    const phone = defaultFrame(0, PHONE);
    expect(phone.w).toBe(FRAME_MIN_W); expect(phone.h).toBeGreaterThanOrEqual(FRAME_MIN_H);
    expect(inside({ address: 'x', ...phone, z: 0 }, PHONE)).toBe(true);
    // Story (`reader`) and document (`doc`) windows open at a comfortable content width (688 px), never 64% of a wide monitor;
    // other kinds (Autoradio, Paper, Settings, Files, Mail, Choir Desk) keep their normal default width.
    for (const address of ['pub:/pub/texture/first-story', 'texture:doc-1', 'doc:notes/1']) {
      const r = defaultFrame(0, DESK, address);
      expect(r.w).toBe(688);
      expect(r.h).toBe(Math.round((DESK.height - 2 * FRAME_MARGIN - DESK_BOTTOM_CLEARANCE) * 0.86));
      expect(inside({ address, ...r, z: 0 }, DESK)).toBe(true);
      expect(aboveBar({ address, ...r, z: 0 }, DESK)).toBe(true);
      const wide = defaultFrame(0, { width: 1920, height: 1080 }, address);
      expect(wide.w).toBe(688);
      expect(wide.h).toBe(Math.round((1080 - 2 * FRAME_MARGIN - DESK_BOTTOM_CLEARANCE) * 0.86));
    }
    for (const address of ['radio:', 'paper:front', 'settings:root', 'file:/Docs', 'mailbox:inbox', 'choir-desk:']) {
      const r = defaultFrame(0, DESK, address);
      expect(r.w).toBe(Math.round((DESK.width - 2 * FRAME_MARGIN) * 0.64));
      expect(r.h).toBe(Math.round((DESK.height - 2 * FRAME_MARGIN - DESK_BOTTOM_CLEARANCE) * 0.68));
    }
  });
});


describe('L2b short work areas keep vertical travel', () => {
  const SHORT: Viewport = { width: 844, height: 390 };
  const IPAD: Viewport = { width: 1180, height: 820 };
  const workH = (vp: Viewport): number => vp.height - 2 * FRAME_MARGIN - DESK_BOTTOM_CLEARANCE;
  test('844x390 gives a default window at least a third of the work area of vertical travel', () => {
    const availH = workH(SHORT);
    expect(availH).toBe(262);
    expect(FRAME_MIN_H).toBe(240);
    for (const address of ['radio:', 'paper:front', 'settings:root', 'pub:/pub/texture/story-a']) {
      const f = defaultFrame(0, SHORT, address);
      expect(f.h).toBeLessThanOrEqual(Math.floor((availH * 2) / 3));
      expect((availH - f.h) / availH).toBeGreaterThanOrEqual(1 / 3);
      const placed = clampFrame({ address, ...f, z: 0 }, SHORT);
      expect(placed.y).toBe(FRAME_MARGIN);
      // The whole vertical work area is reachable: dragging to the far edge puts the top at its lower bound and
      // leaves the title bar (40px) on screen above the bar.
      const low = clampFrame({ ...placed, y: 99999 }, SHORT);
      const travel = low.y - placed.y;
      expect(travel).toBe(availH - placed.h);
      expect(travel * 3).toBeGreaterThanOrEqual(availH);
      expect(low.y).toBeGreaterThanOrEqual(FRAME_MARGIN);
      expect(low.y + low.h).toBeLessThanOrEqual(SHORT.height - FRAME_MARGIN - DESK_BOTTOM_CLEARANCE);
      expect(low.y + 40).toBeLessThanOrEqual(SHORT.height - FRAME_MARGIN - DESK_BOTTOM_CLEARANCE);
    }
  });
  test('the default height grows smoothly with the work area: no jump where the minimum reaches 240', () => {
    for (const address of ['radio:', 'pub:/pub/texture/story-a']) for (let height = 300; height < 1000; height++) {
      const a = defaultFrame(0, { width: 1000, height }, address).h, b = defaultFrame(0, { width: 1000, height: height + 1 }, address).h;
      expect(b - a).toBeGreaterThanOrEqual(0); expect(b - a).toBeLessThanOrEqual(3);
    }
  });
  test('a short work area lowers the minimum height by work area; tall desktop and iPad keep 240 and unchanged frames', () => {
    const shortTiny = clampFrame({ address: 'a', x: 12, y: 12, w: 300, h: 1, z: 0 }, SHORT);
    expect(shortTiny.h).toBe(Math.floor((workH(SHORT) * 2) / 3));
    expect(clampFrame({ address: 'a', x: 12, y: 12, w: 300, h: 1, z: 0 }, DESK).h).toBe(FRAME_MIN_H);
    expect(clampFrame({ address: 'a', x: 12, y: 12, w: 300, h: 1, z: 0 }, IPAD).h).toBe(FRAME_MIN_H);
    // Desktop and iPad default frames are exactly the old 64% x 68% / 688 x 86% geometry.
    for (const vp of [DESK, IPAD]) {
      const normal = defaultFrame(0, vp, 'radio:');
      expect(normal.h).toBe(Math.round(workH(vp) * 0.68));
      expect(normal.w).toBe(Math.round((vp.width - 2 * FRAME_MARGIN) * 0.64));
      const reader = defaultFrame(0, vp, 'pub:/pub/texture/story-a');
      expect(reader.h).toBe(Math.round(workH(vp) * 0.86));
      expect(reader.w).toBe(Math.min(688, vp.width - 2 * FRAME_MARGIN));
    }
  });
});

describe('L3 clampFrame', () => {
  test('pulls off-screen frames into the margins, enforces size bounds and never emits non-finite values', () => {
    const small = clampFrame({ address: 'a', x: -200, y: -50, w: 100, h: 50, z: 2 }, DESK);
    expect(small).toEqual({ address: 'a', x: FRAME_MARGIN, y: FRAME_MARGIN, w: FRAME_MIN_W, h: FRAME_MIN_H, z: 2 });
    const huge = clampFrame({ address: 'b', x: 99999, y: 99999, w: 99999, h: 99999, z: 0 }, DESK);
    expect(inside(huge, DESK)).toBe(true);
    expect(aboveBar(huge, DESK)).toBe(true);
    expect(huge.w).toBe(DESK.width - 2 * FRAME_MARGIN); expect(huge.h).toBe(DESK.height - 2 * FRAME_MARGIN - DESK_BOTTOM_CLEARANCE);
    const nan = clampFrame({ address: 'c', x: NaN, y: Infinity, w: NaN, h: -Infinity, z: NaN }, DESK);
    expect(Object.values(rect(nan)).every(Number.isFinite)).toBe(true);
    expect(nan.x).toBe(FRAME_MARGIN); expect(nan.y).toBe(FRAME_MARGIN); expect(nan.w).toBe(FRAME_MIN_W); expect(nan.h).toBe(FRAME_MIN_H);
  });
});

describe('L4 moveFrame and resizeFrame', () => {
  const base = (): DeskFrame[] => [
    { address: 'paper:front', ...defaultFrame(0, DESK), z: 0 },
    { address: 'mailbox:inbox', ...defaultFrame(1, DESK), z: 1 },
  ];
  test('move translates the addressed frame, clamps at bounds, leaves the input and other frames alone', () => {
    const frames = base(); const snapshot = JSON.parse(JSON.stringify(frames)) as DeskFrame[];
    const moved = moveFrame(frames, 'mailbox:inbox', 20, 10, DESK);
    expect(frames).toEqual(snapshot);
    expect(moved[0]).toBe(frames[0]);
    expect(moved[1].x).toBe(frames[1].x + 20); expect(moved[1].y).toBe(frames[1].y + 10);
    const far = moveFrame(frames, 'mailbox:inbox', -99999, -99999, DESK);
    expect(far[1].x).toBe(FRAME_MARGIN); expect(far[1].y).toBe(FRAME_MARGIN);
    const edge = moveFrame(frames, 'mailbox:inbox', 99999, 99999, DESK);
    expect(inside(edge[1], DESK)).toBe(true);
    expect(aboveBar(edge[1], DESK)).toBe(true);
    expect(moveFrame(frames, 'missing:page', 10, 10, DESK)).toEqual(frames);
  });
  test('resize grows and shrinks the addressed frame within min/max bounds', () => {
    const frames = base(); const snapshot = JSON.parse(JSON.stringify(frames)) as DeskFrame[];
    const grown = resizeFrame(frames, 'paper:front', 100, 50, DESK);
    expect(frames).toEqual(snapshot);
    expect(grown[0].w).toBe(frames[0].w + 100); expect(grown[0].h).toBe(frames[0].h + 50);
    expect(grown[1]).toBe(frames[1]);
    const tiny = resizeFrame(frames, 'paper:front', -99999, -99999, DESK);
    expect(tiny[0].w).toBe(FRAME_MIN_W); expect(tiny[0].h).toBe(FRAME_MIN_H);
    const huge = resizeFrame(frames, 'paper:front', 99999, 99999, DESK);
    expect(inside(huge[0], DESK)).toBe(true);
    expect(aboveBar(huge[0], DESK)).toBe(true);
    expect(huge[0].w).toBe(DESK.width - 2 * FRAME_MARGIN); expect(huge[0].h).toBe(DESK.height - 2 * FRAME_MARGIN - DESK_BOTTOM_CLEARANCE);
  });
});

describe('L5 raiseFrame', () => {
  test('moves the addressed frame to the end (top) and reindexes z deterministically; missing is a no-op copy', () => {
    const frames: DeskFrame[] = ['paper:front', 'mailbox:inbox', 'textures:'].map((address, i) => ({ address, ...defaultFrame(i, DESK), z: i }));
    const snapshot = JSON.parse(JSON.stringify(frames)) as DeskFrame[];
    const raised = raiseFrame(frames, 'paper:front');
    expect(frames).toEqual(snapshot);
    expect(raised.map((f) => f.address)).toEqual(['mailbox:inbox', 'textures:', 'paper:front']);
    expect(raised.map((f) => f.z)).toEqual([0, 1, 2]);
    expect(raiseFrame(raised, 'paper:front').map((f) => f.address)).toEqual(['mailbox:inbox', 'textures:', 'paper:front']);
    const same = raiseFrame(frames, 'missing:page');
    expect(same).toEqual(frames); expect(same).not.toBe(frames);
  });
});

describe('L6 tileFrames', () => {
  test('1 fills the work area; 2 is side by side', () => {
    const one = tileFrames(['radio:'], DESK);
    expect(one).toHaveLength(1);
    expect(rect(one[0])).toEqual({ x: FRAME_MARGIN, y: FRAME_MARGIN, w: DESK.width - 2 * FRAME_MARGIN, h: DESK.height - 2 * FRAME_MARGIN - DESK_BOTTOM_CLEARANCE });
    expect(aboveBar(one[0], DESK)).toBe(true);
    const two = tileFrames(['paper:front', 'mailbox:inbox'], DESK);
    expect(two.map((f) => f.address)).toEqual(['paper:front', 'mailbox:inbox']);
    expect(two[0].y).toBe(two[1].y); expect(two[0].h).toBe(two[1].h);
    expect(two[1].x - (two[0].x + two[0].w)).toBe(FRAME_GAP);
    expect(two[0].w + two[1].w + FRAME_GAP).toBe(DESK.width - 2 * FRAME_MARGIN);
    expect(overlaps(two[0], two[1])).toBe(false);
    expect(two.every((f) => inside(f, DESK))).toBe(true);
    expect(two.every((f) => aboveBar(f, DESK))).toBe(true);
  });
  test('3 is one tall left and two stacked right; 4+ is a balanced non-overlapping grid', () => {
    const three = tileFrames(['radio:', 'paper:front', 'mailbox:inbox'], DESK);
    expect(three.every((f) => inside(f, DESK))).toBe(true);
    expect(three.every((f) => aboveBar(f, DESK))).toBe(true);
    expect(three[0].h).toBe(DESK.height - 2 * FRAME_MARGIN - DESK_BOTTOM_CLEARANCE);
    expect(three[1].h + three[2].h + FRAME_GAP).toBe(DESK.height - 2 * FRAME_MARGIN - DESK_BOTTOM_CLEARANCE);
    expect(three[1].x).toBe(three[2].x);
    for (let i = 0; i < 3; i++) for (let j = i + 1; j < 3; j++) expect(overlaps(three[i], three[j])).toBe(false);

    const four = tileFrames(['a', 'b', 'c', 'd'], DESK);
    expect(four).toHaveLength(4);
    expect(four.map((f) => f.z)).toEqual([0, 1, 2, 3]);
    expect(four.every((f) => inside(f, DESK) && f.w >= FRAME_MIN_W && f.h >= FRAME_MIN_H)).toBe(true);
    for (let i = 0; i < 4; i++) for (let j = i + 1; j < 4; j++) expect(overlaps(four[i], four[j])).toBe(false);
    expect(four[0].y).toBe(four[1].y); expect(four[2].y).toBe(four[3].y);
    expect(four[0].x).toBe(four[2].x); expect(four[1].x).toBe(four[3].x);
    expect(four[1].x).toBeGreaterThan(four[0].x); expect(four[2].y).toBeGreaterThan(four[0].y);

    const withGap = tileFrames(['a', 'b', 'c'], WIDE);
    expect(withGap.every((f) => inside(f, WIDE))).toBe(true);
    for (let i = 0; i < 3; i++) for (let j = i + 1; j < 3; j++) expect(overlaps(withGap[i], withGap[j])).toBe(false);
  });
  test('dedupes addresses, gives each a frame, and caps at 16', () => {
    const deduped = tileFrames(['a', 'a', '', 'b'], DESK);
    expect(deduped.map((f) => f.address)).toEqual(['a', 'b']);
    const many = Array.from({ length: 20 }, (_, i) => `paper:s${i}`);
    const tiled = tileFrames(many, DESK);
    expect(tiled).toHaveLength(MAX_WINDOWS);
    expect(tiled.every((f) => inside(f, DESK))).toBe(true);
    expect(tileFrames([], DESK)).toEqual([]);
  });
});

describe('L7 syncFrames', () => {
  test('keeps geometry of open frames, drops closed ones, adds default frames for new pages, caps at 16', () => {
    const vp = DESK;
    const frames = tileFrames(['radio:', 'paper:front', 'textures:', 'file:/'], vp);
    const snapshot = JSON.parse(JSON.stringify(frames)) as DeskFrame[];
    const next = syncFrames(frames, ['paper:front', 'file:/', 'mailbox:inbox', 'mailbox:inbox'], vp);
    expect(frames).toEqual(snapshot);
    expect(next.map((f) => f.address)).toEqual(['paper:front', 'file:/', 'mailbox:inbox']);
    expect(next.map((f) => f.z)).toEqual([0, 1, 2]);
    expect(rect(next[0])).toEqual(rect(frames.find((f) => f.address === 'paper:front')!));
    expect(rect(next[1])).toEqual(rect(frames.find((f) => f.address === 'file:/')!));
    expect(rect(next[2])).toEqual(defaultFrame(2, vp));
    expect(syncFrames(next, ['paper:front', 'file:/', 'mailbox:inbox'], vp)).toEqual(next);          // idempotent

    const many = Array.from({ length: 20 }, (_, i) => `paper:s${i}`);
    const capped = syncFrames([], many, vp);
    expect(capped).toHaveLength(MAX_WINDOWS);
    expect(capped.map((f) => f.address)).toEqual(many.slice(0, MAX_WINDOWS));
    expect(capped.every((f, i) => f.z === i && inside(f, vp))).toBe(true);
    expect(syncFrames([], ['radio:', ''], vp).map((f) => f.address)).toEqual(['radio:']);
  });
});

describe('L8-L10 desk frame persistence', () => {
  const framesFor = (): DeskFrame[] => syncFrames([], ['radio:', 'paper:front', 'file:/Docs/a.md'], DESK);
  test('L8 save/load round-trips inside viewport; corrupt, malformed, duplicate, oversized and long files tolerated or bounded', async () => {
    const frames = framesFor();
    expect(await saveDeskFrames(storage, frames, DESK)).toBe(true);
    expect(await loadDeskFrames(storage, DESK)).toEqual(frames);

    files.set(DESK_FRAMES_FILE, enc('not json'));
    expect(await loadDeskFrames(storage, DESK)).toEqual([]);
    files.set(DESK_FRAMES_FILE, enc('{"frames":"nope"}'));
    expect(await loadDeskFrames(storage, DESK)).toEqual([]);
    files.set(DESK_FRAMES_FILE, new Uint8Array(DESK_FRAMES_MAX_BYTES + 1));
    expect(await loadDeskFrames(storage, DESK)).toEqual([]);
    expect(await loadDeskFrames(undefined, DESK)).toEqual([]);

    files.set(DESK_FRAMES_FILE, enc(JSON.stringify({ frames: [
      { address: 'paper:front', x: 20, y: 30, w: 400, h: 300, z: 0 },
      { address: '', x: 1, y: 1, w: 400, h: 300, z: 1 },
      null, 7, { address: 'bad:x', x: 'no', y: 1, w: 400, h: 300, z: 1 },
      { address: 'paper:front', x: 300, y: 300, w: 500, h: 400, z: 2 },
      { address: 'textures:', x: -500, y: -500, w: 9999, h: 9999, z: 3 },
    ] })));
    const parsed = await loadDeskFrames(storage, DESK);
    expect(parsed.map((f) => f.address)).toEqual(['paper:front', 'textures:']);
    expect(rect(parsed[0])).toEqual({ x: 20, y: 30, w: 400, h: 300 });
    expect(inside(parsed[1], DESK)).toBe(true);
    expect(parsed[1].w).toBe(DESK.width - 2 * FRAME_MARGIN);

    const twenty = Array.from({ length: 20 }, (_, i) => ({ address: `paper:s${i}`, ...defaultFrame(i, DESK), z: i }));
    files.set(DESK_FRAMES_FILE, enc(JSON.stringify({ frames: twenty })));
    const capped = await loadDeskFrames(storage, DESK);
    expect(capped).toHaveLength(MAX_WINDOWS);
    expect(capped.map((f) => f.address)).toEqual(twenty.slice(0, MAX_WINDOWS).map((f) => f.address));

    const long = Array.from({ length: MAX_WINDOWS }, (_, i) => `paper:${'a'.repeat(1990)}${String(i).padStart(2, '0')}`);
    const big = long.map((address, i) => ({ address, ...defaultFrame(i, DESK), z: i }));
    expect(await saveDeskFrames(storage, big, DESK)).toBe(true);
    const stored = files.get(DESK_FRAMES_FILE)!;
    expect(stored.byteLength).toBeLessThanOrEqual(DESK_FRAMES_MAX_BYTES);
    const json = JSON.parse(new TextDecoder().decode(stored)) as { frames: DeskFrame[] };
    expect(json.frames.length).toBeGreaterThan(0);
    expect(json.frames.length).toBeLessThan(MAX_WINDOWS);
    const reloaded = await loadDeskFrames(storage, DESK);
    expect(reloaded.map((f) => f.address)).toEqual(long.slice(long.length - reloaded.length));
    expect(reloaded.every((f, i) => f.z === i)).toBe(true);
  });
  test('L9 a generation change during write removes the file and returns false; during read returns []', async () => {
    const frames = framesFor();
    let moved = false;
    const racingWrite = {
      fs: {
        readFile: storage.fs.readFile,
        atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); if (!moved) { moved = true; nextGeneration(); } },
        rm: async (p: string) => { files.delete(p); },
      },
    } as never;
    expect(await saveDeskFrames(racingWrite, frames, DESK)).toBe(false);
    expect(files.has(DESK_FRAMES_FILE)).toBe(false);

    resetSeam();
    expect(await saveDeskFrames(storage, frames, DESK)).toBe(true);
    const racingRead = {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); nextGeneration(); return b; },
        atomicWriteFile: storage.fs.atomicWriteFile,
        rm: storage.fs.rm,
      },
    } as never;
    expect(await loadDeskFrames(racingRead, DESK)).toEqual([]);
  });
  test('L10 wipeDeskFrames removes the file; account.ts wipes and app.ts grants it', async () => {
    await saveDeskFrames(storage, framesFor(), DESK);
    expect(files.has(DESK_FRAMES_FILE)).toBe(true);
    await wipeDeskFrames(storage);
    expect(files.has(DESK_FRAMES_FILE)).toBe(false);
    await wipeDeskFrames(undefined);

    await saveDeskFrames(storage, framesFor(), DESK);
    const account = await import('./account.ts');
    const entry = account.WIPES.find((w) => w.name === 'desk-frames');
    expect(entry).toBeTruthy();
    expect(account.wipedPaths()).toContain(DESK_FRAMES_FILE);
    await entry!.run(storage, undefined);
    expect(files.has(DESK_FRAMES_FILE)).toBe(false);
    const app = readFileSync(new URL('./app.ts', import.meta.url), 'utf8');
    expect(app).toContain(`fs.read ${DESK_FRAMES_FILE}`);
    expect(app).toContain(`fs.write ${DESK_FRAMES_FILE}`);
  });
});

describe('U1-U3 URL route codec', () => {
  test('U1/parse: desk, story (bare and pinned), and known safe window kinds', () => {
    expect(parseDeskURL('/')).toEqual({ kind: 'desk', address: '' });
    expect(parseDeskURL('/pub/texture/foo')).toEqual({ kind: 'story', address: 'pub:/pub/texture/foo' });
    expect(parseDeskURL('/pub/texture/foo/v2')).toEqual({ kind: 'story', address: 'pub:/pub/texture/foo/v2' });
    expect(parseDeskURL('/pub/texture/my-story_2.part~x')).toEqual({ kind: 'story', address: 'pub:/pub/texture/my-story_2.part~x' });
    expect(parseDeskURL('/p/paper/front')).toEqual({ kind: 'window', address: 'paper:front' });
    expect(parseDeskURL('/p/mailbox/inbox')).toEqual({ kind: 'window', address: 'mailbox:inbox' });
    expect(parseDeskURL('/p/radio')).toEqual({ kind: 'window', address: 'radio:' });
    expect(parseDeskURL('/p/radio/')).toEqual({ kind: 'window', address: 'radio:' });
    expect(parseDeskURL('/p/file//Docs/a.md')).toEqual({ kind: 'window', address: 'file:/Docs/a.md' });
    expect(parseDeskURL('/p/notebook/topics/x')).toEqual({ kind: 'window', address: 'notebook:topics/x' });
    for (const kind of SAFE_PAGE_KINDS) expect(parseDeskURL(`/p/${kind}`)).toEqual({ kind: 'window', address: `${kind}:` });
  });
  test('U2 traversal, query, fragment, whitespace, XSS and unknown kinds answer notfound', () => {
    for (const bad of [
      '', 'desk', 'https://choir.news/', '//', 'nope', '/nope', '/pub', '/pub/texture', '/pub/texture/',
      '/pub/texture/foo/', '/pub/texture/../secret', '/pub/texture/%2e%2e/secret', '/pub/texture/foo/..',
      '/pub/texture/foo/bar', '/pub/texture/foo/v', '/pub/texture/foo/v2/extra', '/pub/texture/foo/v2%20',
      '/pub/texture/foo?v=2', '/pub/texture/foo#x', '/pub/texture/%3Cscript%3E',
      '/pub/texture/foo%20bar', '/pub/texture/foo\\bar', '/pub/texture/a%2fb', '/pub/texture/%',
      '/p/unknown/x', '/p/Paper/front', '/p/', '/p//x',
      '/p/paper/../secret', '/p/paper/%2e%2e/secret', '/p/paper/a%2fb', '/p/paper/a%5cb',
      '/p/paper/front?x=1', '/p/paper/front#h', '/p/paper/a%20b', '/p/paper/%3Cimg%3E',
      '/p/paper/%22%3E%3Cscript%3E', '/p/paper/%',
    ]) expect(parseDeskURL(bad), bad).toEqual({ kind: 'notfound', address: '' });
  });
  test('U3 formatDeskURL round-trips every route and rejects unsupported addresses to /', () => {
    expect(formatDeskURL('')).toBe('/');
    expect(formatDeskURL('pub:/pub/texture/foo')).toBe('/pub/texture/foo');
    expect(formatDeskURL('pub:/pub/texture/foo/v2')).toBe('/pub/texture/foo/v2');
    expect(formatDeskURL('paper:front')).toBe('/p/paper/front');
    expect(formatDeskURL('mailbox:inbox')).toBe('/p/mailbox/inbox');
    expect(formatDeskURL('radio:')).toBe('/p/radio');
    expect(formatDeskURL('file:/Docs/a.md')).toBe('/p/file//Docs/a.md');
    expect(formatDeskURL('notebook:topics/x')).toBe('/p/notebook/topics/x');
    for (const kind of SAFE_PAGE_KINDS) expect(formatDeskURL(`${kind}:`)).toBe(`/p/${kind}`);
    for (const address of ['', 'pub:/pub/texture/foo', 'pub:/pub/texture/foo/v2', 'paper:front', 'mailbox:inbox', 'radio:', 'file:/Docs/a.md', 'textures:', 'settings:root', 'shows:', 'notebook:topics/x', 'takes:', 'reader:abc', 'imported:']) {
      const url = formatDeskURL(address);
      const parsed = parseDeskURL(url);
      if (address === '') expect(parsed).toEqual({ kind: 'desk', address: '' });
      else if (address.startsWith('pub:')) expect(parsed).toEqual({ kind: 'story', address });
      else expect(parsed).toEqual({ kind: 'window', address });
    }
    for (const bad of ['unknown:x', 'https://evil.example/', 'paper:../x', 'paper:a b', 'paper:a%2fb/../c', 'pub:/pub/texture/%2e%2e', 'pub:/pub/texture/<script>', 'file:/a?b'])
      expect(formatDeskURL(bad), bad).toBe('/');
    expect(formatDeskURL('paper:a%2fb')).toBe('/p/paper/a%252fb');
    expect(parseDeskURL(formatDeskURL('paper:a%2fb'))).toEqual({ kind: 'window', address: 'paper:a%2fb' });
  });
});
