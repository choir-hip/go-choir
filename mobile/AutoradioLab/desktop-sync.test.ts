// Per-account desktop state sync (desktop-sync.ts) across Web and Mobile.
// Failure list, written before implementation:
//  D1 Codec round-trip: canonical window_id, app_id, title, integer geometry, mode, restored_geometry, ascending z_index 1..N,
//     active_window_id, and app_context { exact_v: 1, address, opener, pinned, has_geometry }.
//  D2 Mobile mutations preserve surviving Web windows' geometry, restored_geometry, mode and has_geometry verbatim;
//     pages newly opened on Mobile get has_geometry: false with valid 600x400 integer placeholder geometry.
//  D3 Web restore keeps saved geometry (clamped to viewport) for has_geometry: true windows and omits has_geometry: false
//     windows from frames so desk reconciliation auto-places them via defaultFrame without moving existing windows.
//  D4 Non-Exact Svelte windows (lacking app_context.exact_v === 1) pass through untouched across Web and Mobile PUTs.
//  D5 Signed-out: zero calls to /api/desktop/state (no 401s); local files stay local-only offline state.
//  D6 Signed-in pull is single-flight per generation/account, updates local cache, and degrades gracefully to local cache on transient error.
//  D7 Mutations coalesce via debounced PUT /api/desktop/state with driver: true; unchanged restored state skips redundant PUT.
//  D8 Sign-out / generation move cancels pending PUTs, drops stale in-flight GET/PUT replies, clears snapshot + passthrough,
//     and signing in from signed-out does not leak signed-out local windows to the signed-in account.
//  D9 End-to-end Web -> Mobile -> Web cross-device sync preserves Web coordinates/mode, adds Mobile pages, and keeps Svelte passthrough.

import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import {
  beginSignOut, abortSignOut, bindNative, nextGeneration, resetSeam,
} from './api.ts';
import * as P from './pages.ts';
import { DESK_FRAMES_FILE, loadDesktop, saveDeskFrames, syncFrames, type Viewport } from './desk-layout.ts';
import { emptyDeskStage, openWindow, moveWindow, resizeWindow, maximizeWindow, minimizeWindow, focusWindow } from './desk-stage.ts';
import { desktopSession } from './web-stage.ts';
import { WIPES } from './account.ts';
import {
  DESKTOP_STATE_PATH,
  PLACEHOLDER_GEOMETRY,
  buildDesktopPayload,
  flushDesktopSync,
  parseServerDesktopState,
  pullDesktopState,
  resetDesktopSyncForTest,
  setDesktopSyncDebounceForTest,
  wipeDesktopSync,
  type ServerWindowState,
} from './desktop-sync.ts';

const DESK: Viewport = { width: 1440, height: 900 };
const origFetch = globalThis.fetch;

function memStorage() {
  const files = new Map<string, Uint8Array>();
  const storage = {
    fs: {
      readFile: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return b.slice().buffer; },
      atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d.slice()); },
      rm: async (p: string) => { files.delete(p); },
      stat: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return { size: b.byteLength, modifiedMs: 0 }; },
    },
  } as never;
  return { files, storage };
}

function bindSignedIn(key = 'choir_sk_test-sync-key-a', computerId = 'comp-sync-a') {
  bindNative({
    available: true,
    later: async (r: { op: string }) => {
      if (r.op === 'keystate') return { state: 'present' };
      if (r.op === 'session') return { found: true, value: key, computerId };
      return { found: false };
    },
  } as never);
}

function bindSignedOut() {
  bindNative({
    available: true,
    later: async (r: { op: string }) => {
      if (r.op === 'keystate') return { state: 'absent' };
      if (r.op === 'session') return { found: false };
      return { found: false };
    },
  } as never);
}

const SVELTE_WINDOW: ServerWindowState = {
  window_id: 'legacy-svelte-term-1',
  app_id: 'terminal',
  title: 'Legacy Terminal',
  geometry: { x: 40, y: 50, width: 700, height: 420 },
  mode: 'normal',
  z_index: 9,
  app_context: { cwd: '/home/choir', shell: 'zsh' },
};

beforeEach(() => {
  resetSeam();
  P.forget();
  resetDesktopSyncForTest();
  setDesktopSyncDebounceForTest(5);
  globalThis.fetch = origFetch;
});

afterEach(() => {
  setDesktopSyncDebounceForTest(undefined);
  globalThis.fetch = origFetch;
});

describe('D1-D4 pure codec and geometry preservation', () => {
  test('D1 Web encode -> parse round-trips geometry, mode, restored_geometry, z_index 1..N, active_window_id and app_context', () => {
    const pages: P.Page[] = [
      { address: 'radio:', kind: 'radio', title: 'Autoradio', opener: '', pinned: false },
      { address: 'paper:front', kind: 'paper', title: 'Paper', opener: 'radio:', pinned: true },
      { address: 'mailbox:inbox', kind: 'mailbox', title: 'Mail', opener: 'paper:front', pinned: false },
      { address: 'textures:', kind: 'textures', title: 'Textures', opener: 'radio:', pinned: false },
    ];
    let stage = openWindow(emptyDeskStage(), 'radio:', DESK);
    stage = openWindow(stage, 'paper:front', DESK);
    stage = moveWindow(stage, 'paper:front', 77.4, 33.6, DESK);
    stage = resizeWindow(stage, 'paper:front', -40.2, 20.8, DESK);
    stage = openWindow(stage, 'mailbox:inbox', DESK);
    stage = maximizeWindow(stage, 'mailbox:inbox', DESK);
    stage = openWindow(stage, 'textures:', DESK);
    stage = minimizeWindow(stage, 'textures:');
    stage = focusWindow(stage, 'paper:front');

    const payload = buildDesktopPayload({
      mode: 'web',
      pages,
      recency: ['paper:front', 'mailbox:inbox', 'radio:', 'textures:'],
      stage,
      passthrough: [],
      previousByAddress: new Map(),
    });

    expect(payload.driver).toBe(true);
    expect(payload.active_window_id).toBe('paper:front');
    expect(payload.windows).toHaveLength(4);
    for (const w of payload.windows) {
      expect(Number.isInteger(w.geometry.x)).toBe(true);
      expect(Number.isInteger(w.geometry.y)).toBe(true);
      expect(Number.isInteger(w.geometry.width)).toBe(true);
      expect(Number.isInteger(w.geometry.height)).toBe(true);
      expect(w.geometry.width).toBeGreaterThan(0);
      expect(w.geometry.height).toBeGreaterThan(0);
      expect(w.z_index).toBeGreaterThanOrEqual(1);
      expect(w.app_context?.exact_v).toBe(1);
      expect(w.app_context?.has_geometry).toBe(true);
    }
    const mailWin = payload.windows.find((w) => w.window_id === 'mailbox:inbox')!;
    expect(mailWin.mode).toBe('maximized');
    expect(mailWin.restored_geometry).toBeDefined();
    expect(mailWin.restored_geometry!.width).toBeGreaterThan(0);
    const texWin = payload.windows.find((w) => w.window_id === 'textures:')!;
    expect(texWin.mode).toBe('minimized');

    const parsed = parseServerDesktopState({
      owner_id: 'u1',
      desktop_id: 'primary',
      windows: payload.windows,
      active_window_id: payload.active_window_id,
    });
    expect(parsed.hasExact).toBe(true);
    expect(parsed.focus).toBe('paper:front');
    expect(parsed.pages.find((p) => p.address === 'paper:front')).toMatchObject({ opener: 'radio:', pinned: true });
    expect(parsed.minimized).toEqual(['textures:']);
    expect(parsed.maximized).toBe('mailbox:inbox');
    expect(parsed.maxSaved).toHaveLength(1);
    expect(parsed.maxSaved[0].address).toBe('mailbox:inbox');
    expect(parsed.frames.find((f) => f.address === 'paper:front')).toMatchObject({
      x: Math.round(stage.frames.find((f) => f.address === 'paper:front')!.x),
      y: Math.round(stage.frames.find((f) => f.address === 'paper:front')!.y),
    });
  });

  test('D2+D3 Mobile open/pin/focus preserves surviving Web geometry/mode and marks new Mobile pages has_geometry:false', () => {
    const webPayload = buildDesktopPayload({
      mode: 'web',
      pages: [
        { address: 'radio:', kind: 'radio', title: 'Autoradio', opener: '', pinned: false },
        { address: 'paper:front', kind: 'paper', title: 'Paper', opener: 'radio:', pinned: false },
      ],
      recency: ['paper:front', 'radio:'],
      stage: {
        ...emptyDeskStage(),
        frames: [
          { address: 'radio:', x: 20, y: 24, w: 500, h: 420, z: 0 },
          { address: 'paper:front', x: 180, y: 90, w: 660, h: 540, z: 1 },
        ],
        focus: 'paper:front',
        maximized: 'paper:front',
        maxSaved: [{ address: 'paper:front', x: 150, y: 70, w: 620, h: 480, z: 0 }],
      },
      passthrough: [SVELTE_WINDOW],
      previousByAddress: new Map(),
    });
    const remote = parseServerDesktopState({ windows: webPayload.windows, active_window_id: webPayload.active_window_id });

    // Mobile opens a new story and pins paper:front, focusing the story.
    const mobilePayload = buildDesktopPayload({
      mode: 'pages',
      pages: [
        { address: 'radio:', kind: 'radio', title: 'Autoradio', opener: '', pinned: false },
        { address: 'paper:front', kind: 'paper', title: 'Paper', opener: 'radio:', pinned: true },
        { address: 'pub:/pub/texture/mobile-story', kind: 'reader', title: 'Mobile Story', opener: 'paper:front', pinned: false },
      ],
      recency: ['pub:/pub/texture/mobile-story', 'paper:front', 'radio:'],
      passthrough: remote.passthrough,
      previousByAddress: remote.byAddress,
    });

    // D4: Legacy Svelte window untouched.
    expect(mobilePayload.windows.find((w) => w.window_id === SVELTE_WINDOW.window_id)).toEqual(SVELTE_WINDOW);

    // D2: Surviving Web windows keep exact geometry, mode, restored_geometry, has_geometry: true.
    const paperWin = mobilePayload.windows.find((w) => w.window_id === 'paper:front')!;
    expect(paperWin.geometry).toEqual({ x: 180, y: 90, width: 660, height: 540 });
    expect(paperWin.mode).toBe('maximized');
    expect(paperWin.restored_geometry).toEqual({ x: 150, y: 70, width: 620, height: 480 });
    expect(paperWin.app_context).toMatchObject({ exact_v: 1, pinned: true, has_geometry: true });

    // D2: Newly opened Mobile page gets has_geometry: false and 600x400 valid placeholder.
    const storyWin = mobilePayload.windows.find((w) => w.window_id === 'pub:/pub/texture/mobile-story')!;
    expect(storyWin.geometry).toEqual(PLACEHOLDER_GEOMETRY);
    expect(storyWin.app_context).toMatchObject({ exact_v: 1, has_geometry: false, opener: 'paper:front' });
    expect(mobilePayload.active_window_id).toBe('pub:/pub/texture/mobile-story');

    // D3: Web parsing mobilePayload keeps saved frames for radio: and paper:front, omits mobile-story from frames
    // so syncFrames / deskReconcileFrames auto-places it via defaultFrame while keeping paper:front's coordinates.
    const backOnWeb = parseServerDesktopState({ windows: mobilePayload.windows, active_window_id: mobilePayload.active_window_id });
    expect(backOnWeb.pages.map((p) => p.address)).toContain('pub:/pub/texture/mobile-story');
    expect(backOnWeb.recency[0]).toBe('pub:/pub/texture/mobile-story');
    expect(backOnWeb.frames.map((f) => f.address)).toEqual(['radio:', 'paper:front']);
    const reconciled = syncFrames(backOnWeb.frames, backOnWeb.recency, DESK);
    expect(reconciled.find((f) => f.address === 'paper:front')).toMatchObject({ x: 180, y: 90, w: 660, h: 540 });
    expect(reconciled.find((f) => f.address === 'pub:/pub/texture/mobile-story')).toBeDefined();
  });
});

describe('D5-D9 network, offline cache, fencing, and cross-device flows', () => {
  test('D5 signed-out makes zero /api/desktop/state requests and stays local-only', async () => {
    bindSignedOut();
    let calls = 0;
    globalThis.fetch = (async () => { calls++; return new Response('{}', { status: 200 }); }) as never;
    const { storage } = memStorage();

    await P.pagesView(storage);
    await P.pagesOpen(storage, 'paper:front', 'Paper');
    await P.pagesPin(storage, 'paper:front');
    await P.pagesFocus(storage, 'radio:');
    const session = desktopSession(storage);
    await session.restore(DESK);
    await session.commit(openWindow(emptyDeskStage(), 'radio:', DESK), DESK);
    await flushDesktopSync();

    expect(calls).toBe(0);
  });

  test('D6 single-flight GET on signed-in boot, caches locally, and degrades gracefully on 503', async () => {
    bindSignedIn();
    const { storage } = memStorage();
    let gets = 0;
    let release!: () => void;
    const gate = new Promise<void>((r) => { release = r; });

    globalThis.fetch = (async (u: string) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        gets++;
        await gate;
        return new Response(JSON.stringify({
          owner_id: 'u1',
          desktop_id: 'primary',
          active_window_id: 'paper:front',
          windows: [
            SVELTE_WINDOW,
            {
              window_id: 'radio:', app_id: 'radio', title: 'Autoradio',
              geometry: { x: 12, y: 12, width: 520, height: 420 }, mode: 'normal', z_index: 1,
              app_context: { exact_v: 1, address: 'radio:', opener: '', pinned: false, has_geometry: true },
            },
            {
              window_id: 'paper:front', app_id: 'paper', title: 'Paper',
              geometry: { x: 140, y: 70, width: 640, height: 500 }, mode: 'normal', z_index: 2,
              app_context: { exact_v: 1, address: 'paper:front', opener: 'radio:', pinned: true, has_geometry: true },
            },
          ],
        }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    const p1 = P.pagesView(storage);
    const p2 = desktopSession(storage).restore(DESK);
    await new Promise((r) => setTimeout(r, 10));
    release();
    const [pg, desk] = await Promise.all([p1, p2]);

    expect(gets).toBe(1);
    expect(pg.rows.map((r) => r.address)).toContain('paper:front');
    expect(pg.rows.find((r) => r.address === 'paper:front')?.pinned).toBe(true);
    expect(desk.frames.find((f) => f.address === 'paper:front')).toMatchObject({ x: 140, y: 70, w: 640, h: 500 });

    // Reboot offline (503): local cache still restores cleanly without throwing.
    P.forget();
    resetDesktopSyncForTest();
    globalThis.fetch = (async () => new Response('{"error":"down"}', { status: 503 })) as never;
    const offlinePg = await P.pagesView(storage);
    const offlineDesk = await desktopSession(storage).restore(DESK);
    expect(offlinePg.rows.map((r) => r.address)).toContain('paper:front');
    expect(offlineDesk.frames.find((f) => f.address === 'paper:front')).toMatchObject({ x: 140, y: 70, w: 640, h: 500 });
  });

  test('D7 rapid mutations coalesce into one PUT with driver:true and unchanged restore sends no PUT', async () => {
    bindSignedIn();
    const { storage } = memStorage();
    setDesktopSyncDebounceForTest(25);
    const puts: Array<{ windows: ServerWindowState[]; active_window_id: string; driver: boolean }> = [];
    let serverState = {
      owner_id: 'u1',
      desktop_id: 'primary',
      active_window_id: 'radio:',
      windows: [
        SVELTE_WINDOW,
        {
          window_id: 'radio:', app_id: 'radio', title: 'Autoradio',
          geometry: { x: 12, y: 12, width: 520, height: 420 }, mode: 'normal' as const, z_index: 1,
          app_context: { exact_v: 1, address: 'radio:', opener: '', pinned: false, has_geometry: true },
        },
      ],
    };

    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          puts.push(body);
          serverState = { ...serverState, windows: body.windows, active_window_id: body.active_window_id };
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        return new Response(JSON.stringify(serverState), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    await P.pagesView(storage);
    const session = desktopSession(storage);
    const restored = await session.restore(DESK);
    // Committing the identical restored state must not fire a redundant PUT.
    await session.commit(restored, DESK);
    await flushDesktopSync();
    expect(puts).toHaveLength(0);

    // Burst of rapid mutations coalesces into ONE PUT.
    await P.pagesOpen(storage, 'paper:front', 'Paper');
    await session.commit({
      ...emptyDeskStage(),
      frames: [
        { address: 'radio:', x: 12, y: 12, w: 520, h: 420, z: 0 },
        { address: 'paper:front', x: 90, y: 60, w: 600, h: 480, z: 1 },
      ],
      focus: 'paper:front',
    }, DESK);
    await session.commit({
      ...emptyDeskStage(),
      frames: [
        { address: 'radio:', x: 12, y: 12, w: 520, h: 420, z: 0 },
        { address: 'paper:front', x: 200, y: 110, w: 620, h: 500, z: 1 },
      ],
      focus: 'paper:front',
    }, DESK);
    await flushDesktopSync();

    expect(puts).toHaveLength(1);
    expect(puts[0].driver).toBe(true);
    expect(puts[0].active_window_id).toBe('paper:front');
    expect(puts[0].windows.find((w) => w.window_id === SVELTE_WINDOW.window_id)).toEqual(SVELTE_WINDOW);
    expect(puts[0].windows.find((w) => w.window_id === 'paper:front')?.geometry).toEqual({ x: 200, y: 110, width: 620, height: 500 });
  });

  test('D8 sign-out cancels pending PUTs, drops stale GET/PUT, wipes passthrough, and is registered in account WIPES', async () => {
    expect(WIPES.some((w) => w.name === 'desktop-sync')).toBe(true);
    bindSignedIn();
    const { storage } = memStorage();
    setDesktopSyncDebounceForTest(40);
    let puts = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') { puts++; return new Response(JSON.stringify({ ok: true }), { status: 200 }); }
        return new Response(JSON.stringify({ owner_id: 'u1', desktop_id: 'primary', windows: [SVELTE_WINDOW], active_window_id: '' }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    await P.pagesView(storage);
    await P.pagesOpen(storage, 'paper:front', 'Paper');
    // Sign-out starts before the debounced PUT fires.
    await beginSignOut();
    try {
      await wipeDesktopSync();
      await new Promise((r) => setTimeout(r, 60));
      await flushDesktopSync();
      expect(puts).toBe(0);
    } finally {
      abortSignOut(true);
    }

    // Stale in-flight GET whose generation moved mid-request is discarded.
    resetDesktopSyncForTest();
    let releaseGet!: () => void;
    const getGate = new Promise<void>((r) => { releaseGet = r; });
    globalThis.fetch = (async (u: string) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        await getGate;
        return new Response(JSON.stringify({
          owner_id: 'old', desktop_id: 'primary', active_window_id: 'paper:front',
          windows: [{ window_id: 'paper:front', app_id: 'paper', title: 'Old Account Paper', geometry: { x: 10, y: 10, width: 500, height: 400 }, mode: 'normal', z_index: 1, app_context: { exact_v: 1, address: 'paper:front', opener: '', pinned: false, has_geometry: true } }],
        }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;
    const stalePull = pullDesktopState(storage);
    await new Promise((r) => setTimeout(r, 10));
    nextGeneration();
    releaseGet();
    expect(await stalePull).toBeNull();
  });

  test('D8b signing in from signed-out wipes signed-out local pages/frames instead of leaking them to the account', async () => {
    bindSignedOut();
    const { storage, files } = memStorage();
    await P.pagesOpen(storage, 'paper:front', 'Signed-out Paper');
    await saveDeskFrames(storage, [{ address: 'paper:front', x: 50, y: 50, w: 500, h: 400, z: 0 }], DESK, 'paper:front');
    expect(files.has(DESK_FRAMES_FILE)).toBe(true);

    // User signs in to an account with an empty server desktop (plus a legacy Svelte window).
    bindSignedIn('choir_sk_test-fresh-acct', 'comp-fresh');
    const puts: unknown[] = [];
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') { puts.push(JSON.parse(String(init.body))); return new Response('{"ok":true}', { status: 200 }); }
        return new Response(JSON.stringify({ owner_id: 'fresh', desktop_id: 'primary', windows: [SVELTE_WINDOW], active_window_id: '' }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    const pg = await P.pagesView(storage);
    const desk = await loadDesktop(storage, DESK);
    expect(pg.rows.map((r) => r.address)).toEqual(['radio:']);
    expect(desk.frames).toEqual([]);
    expect(puts).toHaveLength(0);
  });

  test('D9 end-to-end Web -> Mobile -> Web preserves Web geometry/mode and Svelte passthrough across devices', async () => {
    let serverDesktop = {
      owner_id: 'u1',
      desktop_id: 'primary',
      active_window_id: '',
      windows: [SVELTE_WINDOW] as ServerWindowState[],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    // Device A: Web arranges windows and maximizes mailbox:inbox.
    bindSignedIn();
    const webA = memStorage();
    await P.pagesView(webA.storage);
    await P.pagesOpen(webA.storage, 'paper:front', 'Paper');
    await P.pagesOpen(webA.storage, 'mailbox:inbox', 'Mail');
    const sessA = desktopSession(webA.storage);
    await sessA.restore(DESK);
    await sessA.commit({
      ...emptyDeskStage(),
      frames: [
        { address: 'radio:', x: 12, y: 12, w: 500, h: 420, z: 0 },
        { address: 'paper:front', x: 120, y: 80, w: 640, h: 500, z: 1 },
        { address: 'mailbox:inbox', x: 12, y: 12, w: 1416, h: 772, z: 2 },
      ],
      focus: 'mailbox:inbox',
      maximized: 'mailbox:inbox',
      maxSaved: [{ address: 'mailbox:inbox', x: 220, y: 100, w: 600, h: 450, z: 0 }],
    }, DESK);
    await flushDesktopSync();

    // Device B: Mobile (fresh storage, fresh in-memory state) opens a story and pins paper:front.
    P.forget();
    resetDesktopSyncForTest();
    const mobileB = memStorage();
    const mobView = await P.pagesView(mobileB.storage);
    expect(mobView.rows.map((r) => r.address).sort()).toEqual(['mailbox:inbox', 'paper:front', 'radio:']);
    await P.pagesPin(mobileB.storage, 'paper:front');
    await P.pagesOpen(mobileB.storage, 'pub:/pub/texture/from-phone', 'From Phone');
    await flushDesktopSync();

    // Device C: Fresh Web browser at 1200x800 restores everything.
    P.forget();
    resetDesktopSyncForTest();
    const webC = memStorage();
    const webCPages = await P.pagesView(webC.storage);
    const webCDesk = await desktopSession(webC.storage).restore({ width: 1200, height: 800 });

    expect(webCPages.rows.map((r) => r.address)).toContain('pub:/pub/texture/from-phone');
    expect(webCPages.rows.find((r) => r.address === 'paper:front')?.pinned).toBe(true);
    expect(webCDesk.frames.find((f) => f.address === 'paper:front')).toMatchObject({ x: 120, y: 80, w: 640, h: 500 });
    expect(webCDesk.maximized).toBe('mailbox:inbox');
    expect(webCDesk.maxSaved[0]).toMatchObject({ address: 'mailbox:inbox', x: 220, y: 100, w: 600, h: 450 });
    // Mobile-opened story has has_geometry:false -> omitted from saved frames so Web auto-places it.
    expect(webCDesk.frames.some((f) => f.address === 'pub:/pub/texture/from-phone')).toBe(false);
    // Legacy Svelte window survived all hops untouched.
    expect(serverDesktop.windows.find((w) => w.window_id === SVELTE_WINDOW.window_id)).toEqual(SVELTE_WINDOW);

    // Closing a page on Web before desktopCommit fires must not resurrect the closed page from lastStage.
    await P.pagesClose(webC.storage, 'pub:/pub/texture/from-phone');
    await flushDesktopSync();
    expect(serverDesktop.windows.some((w) => w.window_id === 'pub:/pub/texture/from-phone')).toBe(false);
    expect(serverDesktop.windows.find((w) => w.window_id === SVELTE_WINDOW.window_id)).toEqual(SVELTE_WINDOW);
  });

  test('D10 same-origin Web cookie session pulls and puts /api/desktop/state with credentials:include and zero Bearer', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
    const { storage } = memStorage();
    const seen: Array<{ method: string; path: string; credentials?: RequestCredentials; auth?: string }> = [];
    let desktop = {
      owner_id: 'cookie-user',
      desktop_id: 'primary',
      active_window_id: 'paper:front',
      windows: [
        SVELTE_WINDOW,
        {
          window_id: 'radio:', app_id: 'radio', title: 'Autoradio',
          geometry: { x: 12, y: 12, width: 500, height: 400 }, mode: 'normal' as const, z_index: 1,
          app_context: { exact_v: 1, address: 'radio:', opener: '', pinned: false, has_geometry: true },
        },
        {
          window_id: 'paper:front', app_id: 'paper', title: 'Paper',
          geometry: { x: 110, y: 60, width: 640, height: 480 }, mode: 'normal' as const, z_index: 2,
          app_context: { exact_v: 1, address: 'paper:front', opener: 'radio:', pinned: false, has_geometry: true },
        },
      ],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      const path = new URL(String(u)).pathname;
      const headers = (init?.headers ?? {}) as Record<string, string>;
      seen.push({ method: init?.method ?? 'GET', path, credentials: init?.credentials, auth: headers.Authorization });
      if (path === '/auth/session') {
        return new Response(JSON.stringify({ authenticated: true, user: { id: 'cookie-user', email: 'u@example.com' } }), { status: 200 });
      }
      if (path === '/api/compute/status') {
        return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-web-1', current: true }] }), { status: 200 });
      }
      if (path === DESKTOP_STATE_PATH && init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        desktop = { ...desktop, windows: body.windows, active_window_id: body.active_window_id };
        return new Response(JSON.stringify({ ok: true }), { status: 200 });
      }
      if (path === DESKTOP_STATE_PATH) {
        return new Response(JSON.stringify(desktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    try {
      // Signed-out hint (before choirAuth resolves): zero network calls.
      const beforeAuth = await P.pagesView(storage, { allowWebProbe: false });
      expect(beforeAuth.rows.map((r) => r.address)).toEqual(['radio:']);
      expect(seen).toHaveLength(0);

      // Auth resolves signed-in: allowWebProbe:true pulls /api/desktop/state via cookie.
      const pg = await P.pagesView(storage, { allowWebProbe: true });
      const desk = await desktopSession(storage).restore(DESK, true);
      expect(pg.rows.map((r) => r.address)).toContain('paper:front');
      expect(desk.frames.find((f) => f.address === 'paper:front')).toMatchObject({ x: 110, y: 60, w: 640, h: 480 });

      // Mutation pushes PUT /api/desktop/state with cookie credentials and no Authorization header.
      await desktopSession(storage).commit({
        ...desk,
        frames: desk.frames.map((f) => (f.address === 'paper:front' ? { ...f, x: 250, y: 120 } : f)),
      }, DESK);
      await flushDesktopSync();

      const desktopCalls = seen.filter((c) => c.path === DESKTOP_STATE_PATH);
      expect(desktopCalls.map((c) => c.method)).toEqual(['GET', 'PUT']);
      expect(desktopCalls.every((c) => c.credentials === 'include' && c.auth === undefined)).toBe(true);
      expect(desktop.windows.find((w) => w.window_id === 'paper:front')?.geometry).toEqual({ x: 250, y: 120, width: 640, height: 480 });
    } finally {
      host.choirWeb = prevWeb;
    }
  });
});
