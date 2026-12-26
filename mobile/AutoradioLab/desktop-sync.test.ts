// Per-account desktop state sync (desktop-sync.ts) across Web and Mobile.
// Failure list:
//  D1 Codec round-trip: canonical window_id, app_id, title, integer geometry, mode, restored_geometry, ascending z_index 1..N,
//     active_window_id, and app_context { exact_v: 1, address, opener, pinned, has_geometry }.
//  D2 Mobile mutations preserve surviving Web windows' geometry, restored_geometry, mode and has_geometry verbatim;
//     pages newly opened on Mobile get has_geometry: false with valid 600x400 integer placeholder geometry.
//  D3 Web restore keeps saved geometry (clamped to viewport) for has_geometry: true windows and omits has_geometry: false
//     windows from frames so desk reconciliation auto-places them via defaultFrame without moving existing windows.
//  D4 Non-Exact Svelte windows (lacking app_context.exact_v === 1) pass through untouched across Web and Mobile PUTs.
//  D5 Signed-out: zero calls to /api/desktop/state (no 401s); local files stay local-only offline state.
//  D6 Signed-in pull is single-flight per generation/account, updates local cache, and degrades gracefully to local cache on transient error.
//  D7 Mutations coalesce into one PUT with driver: true; unchanged restored state skips redundant PUT.
//  D8 Sign-out / generation move cancels pending PUTs, drops stale in-flight GET/PUT replies, clears snapshot + passthrough.
//  D9 End-to-end Web -> Mobile -> Web cross-device sync preserves Web coordinates/mode, adds Mobile pages, and keeps Svelte passthrough.
//  D10 Same-origin Web cookie session pulls and puts /api/desktop/state with credentials:include and zero Bearer.
//  B1 Cross-device GET-before-PUT delta merge keeps newly opened Svelte/Exact windows and does not resurrect closed ones.
//  B2 Signed-out browsing never leaks or uploads after sign-in (in-session AND untagged legacy cache across reload).
//  B3 Signed-in boot preserves same-account tagged local desktop when remote has hasExact:false; deferred/unreadable never wipe.
//  B4 Signed-in Web deep link survives first authenticated remote apply without URL rewrite.
//  B5 Subsequent restore() returns post-PUT layout, not boot-time layout.
//  B6 Local mutations during in-flight GET and while offline survive merge and push.
//  B7 Contract-awaited sync with zero unawaited setTimeout in desktop-sync.ts.
//  B8 pages.ts load() is strictly local-first and never blocks on network GET.
//  S1-3 putRunId unblocks Account B after Account A's hung PUT and transient 503 leaves pendingDelta dirty for retry.
//  TZ parseServerDesktopState slices the topmost MAX_WINDOWS framed windows by z_index.

import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import {
  beginSignOut, abortSignOut, bindNative, nextGeneration, resetSeam, authedJSON,
} from './api.ts';
import * as P from './pages.ts';
import { DESK_FRAMES_FILE, loadDesktop, saveDeskFrames, saveDesktopCache, validatedFrames, type Viewport, syncFrames } from './desk-layout.ts';
import { emptyDeskStage, openWindow, moveWindow, resizeWindow, maximizeWindow, minimizeWindow, focusWindow } from './desk-stage.ts';
import { desktopSession } from './web-stage.ts';
import { WIPES, wipedPaths } from './account.ts';
import { resetWebRoute } from './web-route.ts';
import {
  DESKTOP_STATE_PATH,
  PLACEHOLDER_GEOMETRY,
  buildDesktopPayload,
  cachedRemoteDesktop,
  hasPendingDesktopDelta,
  markAccountTransition,
  mergeDeltaOntoRemote,
  parseServerDesktopState,
  pullDesktopState,
  readAuthIdentity,
  resetDesktopSyncForTest,
  syncDesktopPush,
  verifiedOwnerDigest,
  wipeDesktopSync,
  type ServerWindowState,
} from './desktop-sync.ts';

const DESK: Viewport = { width: 1440, height: 900 };
const origFetch = globalThis.fetch;
const sha256 = (s: string): string => createHash('sha256').update(s).digest('hex');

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

function bindUnreadable() {
  bindNative({
    available: true,
    later: async (r: { op: string }) => {
      if (r.op === 'keystate') return { state: 'unreadable' };
      if (r.op === 'session') return { found: false, unreadable: true };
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

const SVELTE_WINDOW_2: ServerWindowState = {
  window_id: 'legacy-svelte-files-2',
  app_id: 'files',
  title: 'Legacy Files',
  geometry: { x: 80, y: 90, width: 640, height: 480 },
  mode: 'normal',
  z_index: 10,
  app_context: { path: '/docs' },
};

const exactWin = (address: string, geom: { x: number; y: number; width: number; height: number }, z: number, extra?: Partial<ServerWindowState>): ServerWindowState => ({
  window_id: address,
  app_id: address.split(':')[0] || 'unknown',
  title: address,
  geometry: geom,
  mode: 'normal',
  z_index: z,
  app_context: { exact_v: 1, address, opener: '', pinned: false, has_geometry: true },
  ...extra,
});

beforeEach(() => {
  resetSeam();
  resetWebRoute();
  P.forget();
  resetDesktopSyncForTest();
  globalThis.fetch = origFetch;
});

afterEach(() => {
  resetWebRoute();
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

    expect(mobilePayload.windows.find((w) => w.window_id === SVELTE_WINDOW.window_id)).toEqual(SVELTE_WINDOW);
    const paperWin = mobilePayload.windows.find((w) => w.window_id === 'paper:front')!;
    expect(paperWin.geometry).toEqual({ x: 180, y: 90, width: 660, height: 540 });
    expect(paperWin.mode).toBe('maximized');
    expect(paperWin.restored_geometry).toEqual({ x: 150, y: 70, width: 620, height: 480 });
    expect(paperWin.app_context).toMatchObject({ exact_v: 1, pinned: true, has_geometry: true });

    const storyWin = mobilePayload.windows.find((w) => w.window_id === 'pub:/pub/texture/mobile-story')!;
    expect(storyWin.geometry).toEqual(PLACEHOLDER_GEOMETRY);
    expect(storyWin.app_context).toMatchObject({ exact_v: 1, has_geometry: false, opener: 'paper:front' });
    expect(mobilePayload.active_window_id).toBe('pub:/pub/texture/mobile-story');

    const backOnWeb = parseServerDesktopState({ windows: mobilePayload.windows, active_window_id: mobilePayload.active_window_id });
    expect(backOnWeb.pages.map((p) => p.address)).toContain('pub:/pub/texture/mobile-story');
    expect(backOnWeb.recency[0]).toBe('pub:/pub/texture/mobile-story');
    expect(backOnWeb.frames.map((f) => f.address)).toEqual(['radio:', 'paper:front']);
    const reconciled = syncFrames(backOnWeb.frames, backOnWeb.recency, DESK);
    expect(reconciled.find((f) => f.address === 'paper:front')).toMatchObject({ x: 180, y: 90, w: 660, h: 540 });
    expect(reconciled.find((f) => f.address === 'pub:/pub/texture/mobile-story')).toBeDefined();
  });

  test('TZ parseServerDesktopState keeps the topmost MAX_WINDOWS framed windows by z_index', () => {
    const windows = Array.from({ length: 18 }, (_, i) =>
      exactWin(`pub:/pub/texture/s-${i + 1}`, { x: 12 + i, y: 12 + i, width: 400, height: 300 }, i + 1));
    const parsed = parseServerDesktopState({ windows, active_window_id: 'pub:/pub/texture/s-18' });
    expect(parsed.frames).toHaveLength(16);
    expect(parsed.frames.map((f) => f.address)).toEqual(
      Array.from({ length: 16 }, (_, i) => `pub:/pub/texture/s-${i + 3}`),
    );
  });
});

describe('D5-D10 network, offline cache, fencing, and cross-device flows', () => {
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
    await P.syncPagesFromServer(storage);
    await P.syncPagesToServer(storage);

    expect(calls).toBe(0);
  });

  test('D6 single-flight GET on signed-in sync, caches locally, and degrades gracefully on 503', async () => {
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
            exactWin('radio:', { x: 12, y: 12, width: 520, height: 420 }, 1),
            {
              ...exactWin('paper:front', { x: 140, y: 70, width: 640, height: 500 }, 2),
              app_context: { exact_v: 1, address: 'paper:front', opener: 'radio:', pinned: true, has_geometry: true },
            },
          ],
        }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    const p1 = P.syncPagesFromServer(storage);
    const p2 = desktopSession(storage).restore(DESK);
    await new Promise((r) => setTimeout(r, 10));
    release();
    const [synced, desk] = await Promise.all([p1, p2]);

    expect(gets).toBe(1);
    expect(synced.ok).toBe(true);
    expect(synced.pages.rows.map((r) => r.address)).toContain('paper:front');
    expect(synced.pages.rows.find((r) => r.address === 'paper:front')?.pinned).toBe(true);
    expect(desk.frames.find((f) => f.address === 'paper:front')).toMatchObject({ x: 140, y: 70, w: 640, h: 500 });

    // Reboot offline (503): local cache still restores cleanly without throwing.
    P.forget();
    resetDesktopSyncForTest();
    globalThis.fetch = (async () => new Response('{"error":"down"}', { status: 503 })) as never;
    const offlinePg = await P.pagesView(storage);
    await P.syncPagesFromServer(storage);
    const offlineDesk = await desktopSession(storage).restore(DESK);
    expect(offlinePg.rows.map((r) => r.address)).toContain('paper:front');
    expect(offlineDesk.frames.find((f) => f.address === 'paper:front')).toMatchObject({ x: 140, y: 70, w: 640, h: 500 });
  });

  test('D7 rapid mutations coalesce into one PUT with driver:true and unchanged restore sends no PUT', async () => {
    bindSignedIn();
    const { storage } = memStorage();
    const puts: Array<{ windows: ServerWindowState[]; active_window_id: string; driver: boolean }> = [];
    let serverState = {
      owner_id: 'u1',
      desktop_id: 'primary',
      active_window_id: 'radio:',
      windows: [SVELTE_WINDOW, exactWin('radio:', { x: 12, y: 12, width: 520, height: 420 }, 1)],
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

    await P.syncPagesFromServer(storage);
    const session = desktopSession(storage);
    const restored = await session.restore(DESK);
    await session.commit(restored, DESK);
    await P.syncPagesToServer(storage);
    expect(puts).toHaveLength(0);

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
    await P.syncPagesToServer(storage);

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
    let puts = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') { puts++; return new Response(JSON.stringify({ ok: true }), { status: 200 }); }
        return new Response(JSON.stringify({ owner_id: 'u1', desktop_id: 'primary', windows: [SVELTE_WINDOW], active_window_id: '' }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'paper:front', 'Paper');
    await beginSignOut();
    try {
      wipeDesktopSync();
      await P.syncPagesToServer(storage);
      expect(puts).toBe(0);
    } finally {
      abortSignOut(true);
    }

    resetDesktopSyncForTest();
    let releaseGet!: () => void;
    const getGate = new Promise<void>((r) => { releaseGet = r; });
    globalThis.fetch = (async (u: string) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        await getGate;
        return new Response(JSON.stringify({
          owner_id: 'old', desktop_id: 'primary', active_window_id: 'paper:front',
          windows: [exactWin('paper:front', { x: 10, y: 10, width: 500, height: 400 }, 1)],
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

    bindSignedIn();
    const webA = memStorage();
    await P.syncPagesFromServer(webA.storage);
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
    await P.syncPagesToServer(webA.storage);

    P.forget();
    resetDesktopSyncForTest();
    const mobileB = memStorage();
    const mobSync = await P.syncPagesFromServer(mobileB.storage);
    expect(mobSync.pages.rows.map((r) => r.address).sort()).toEqual(['mailbox:inbox', 'paper:front', 'radio:']);
    await P.pagesPin(mobileB.storage, 'paper:front');
    await P.pagesOpen(mobileB.storage, 'pub:/pub/texture/from-phone', 'From Phone');
    await P.syncPagesToServer(mobileB.storage);

    P.forget();
    resetDesktopSyncForTest();
    const webC = memStorage();
    const webCSync = await P.syncPagesFromServer(webC.storage);
    const webCDesk = await desktopSession(webC.storage).restore({ width: 1200, height: 800 });

    expect(webCSync.pages.rows.map((r) => r.address)).toContain('pub:/pub/texture/from-phone');
    expect(webCSync.pages.rows.find((r) => r.address === 'paper:front')?.pinned).toBe(true);
    expect(webCDesk.frames.find((f) => f.address === 'paper:front')).toMatchObject({ x: 120, y: 80, w: 640, h: 500 });
    expect(webCDesk.maximized).toBe('mailbox:inbox');
    expect(webCDesk.maxSaved[0]).toMatchObject({ address: 'mailbox:inbox', x: 220, y: 100, w: 600, h: 450 });
    expect(webCDesk.frames.some((f) => f.address === 'pub:/pub/texture/from-phone')).toBe(false);
    expect(serverDesktop.windows.find((w) => w.window_id === SVELTE_WINDOW.window_id)).toEqual(SVELTE_WINDOW);

    await P.pagesClose(webC.storage, 'pub:/pub/texture/from-phone');
    await P.syncPagesToServer(webC.storage);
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
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 110, y: 60, width: 640, height: 480 }, 2),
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
      const beforeAuth = await P.pagesView(storage);
      expect(beforeAuth.rows.map((r) => r.address)).toEqual(['radio:']);
      expect(seen).toHaveLength(0);

      const synced = await P.syncPagesFromServer(storage, { allowWebProbe: true });
      const desk = await desktopSession(storage).restore(DESK, true);
      expect(synced.pages.rows.map((r) => r.address)).toContain('paper:front');
      expect(desk.frames.find((f) => f.address === 'paper:front')).toMatchObject({ x: 110, y: 60, w: 640, h: 480 });

      await desktopSession(storage).commit({
        ...desk,
        frames: desk.frames.map((f) => (f.address === 'paper:front' ? { ...f, x: 250, y: 120 } : f)),
      }, DESK);
      await P.syncPagesToServer(storage, { allowWebProbe: true });

      const desktopCalls = seen.filter((c) => c.path === DESKTOP_STATE_PATH);
      expect(desktopCalls[0]?.method).toBe('GET');
      expect(desktopCalls.at(-1)?.method).toBe('PUT');
      expect(desktopCalls.every((c) => c.credentials === 'include' && c.auth === undefined)).toBe(true);
      expect(desktop.windows.find((w) => w.window_id === 'paper:front')?.geometry).toEqual({ x: 250, y: 120, width: 640, height: 480 });
    } finally {
      host.choirWeb = prevWeb;
    }
  });
});

describe('RED re-review blockers B1-B8 and Seat 1 #3', () => {
  test('B1 GET-before-PUT delta merge keeps newly opened Svelte/Exact windows and never resurrects closed ones', async () => {
    bindSignedIn();
    const { storage } = memStorage();
    const ops: string[] = [];
    let serverDesktop = {
      owner_id: 'u1',
      desktop_id: 'primary',
      active_window_id: 'paper:front',
      windows: [
        SVELTE_WINDOW,
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 100, y: 60, width: 620, height: 480 }, 2),
        exactWin('textures:', { x: 140, y: 90, width: 600, height: 440 }, 3),
      ],
    };

    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        const m = init?.method ?? 'GET';
        ops.push(m);
        if (m === 'PUT') {
          const body = JSON.parse(String(init!.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    await P.syncPagesFromServer(storage);
    // Another device mutates the server: closes Svelte1 & textures:, opens Svelte2 & mailbox:inbox.
    serverDesktop = {
      ...serverDesktop,
      active_window_id: 'mailbox:inbox',
      windows: [
        SVELTE_WINDOW_2,
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 300, y: 150, width: 640, height: 500 }, 2),
        exactWin('mailbox:inbox', { x: 200, y: 120, width: 600, height: 460 }, 3),
      ],
    };

    ops.length = 0;
    await P.pagesOpen(storage, 'settings:root', 'Settings');
    await P.syncPagesToServer(storage);

    expect(ops).toEqual(['GET', 'PUT']);
    const ids = serverDesktop.windows.map((w) => w.window_id);
    expect(ids).toContain(SVELTE_WINDOW_2.window_id);
    expect(ids).not.toContain(SVELTE_WINDOW.window_id);
    expect(ids).toContain('mailbox:inbox');
    expect(ids).not.toContain('textures:');
    expect(ids).toContain('settings:root');
    // Surviving Web geometry updated by the other device must stay intact after Mobile open.
    expect(serverDesktop.windows.find((w) => w.window_id === 'paper:front')?.geometry).toEqual({ x: 300, y: 150, width: 640, height: 500 });
    expect(serverDesktop.windows.find((w) => w.window_id === 'settings:root')?.app_context?.has_geometry).toBe(false);
  });

  test('B2 signed-out browsing never leaks or uploads after sign-in (reload untagged cache AND in-session)', async () => {
    // Reload variant: legacy untagged PAGES_FILE and DESK_FRAMES_FILE on disk.
    const { storage, files } = memStorage();
    files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
      pages: [
        { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
        { address: 'paper:front', title: 'Signed-out Paper', opener: 'radio:', pinned: false },
      ],
      recency: ['paper:front', 'radio:'],
    })));
    files.set(DESK_FRAMES_FILE, new TextEncoder().encode(JSON.stringify({
      frames: [{ address: 'paper:front', x: 50, y: 50, w: 500, h: 400, z: 0 }],
      focus: 'paper:front',
    })));

    bindSignedIn('choir_sk_test-b2-acct', 'comp-b2');
    const puts: unknown[] = [];
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') { puts.push(JSON.parse(String(init.body))); return new Response('{"ok":true}', { status: 200 }); }
        return new Response(JSON.stringify({ owner_id: 'b2', desktop_id: 'primary', windows: [SVELTE_WINDOW], active_window_id: '' }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    const synced = await P.syncPagesFromServer(storage);
    const desk = await desktopSession(storage).restore(DESK);
    await P.syncPagesToServer(storage);
    expect(synced.pages.rows.map((r) => r.address)).toEqual(['radio:']);
    expect(desk.frames).toEqual([]);
    expect(puts).toHaveLength(0);

    // In-session variant: signed-out user opens paper:front, then signs in to account with hasExact:false.
    P.forget();
    resetDesktopSyncForTest();
    files.clear();
    bindSignedOut();
    await P.pagesOpen(storage, 'paper:front', 'Signed-out In-Session');
    await saveDeskFrames(storage, [{ address: 'paper:front', x: 80, y: 80, w: 520, h: 420, z: 0 }], DESK, 'paper:front');

    markAccountTransition();
    bindSignedIn('choir_sk_test-b2-session', 'comp-b2s');
    const synced2 = await P.syncPagesFromServer(storage);
    const desk2 = await desktopSession(storage).restore(DESK);
    await P.syncPagesToServer(storage);
    expect(synced2.pages.rows.map((r) => r.address)).toEqual(['radio:']);
    expect(desk2.frames).toEqual([]);
    expect(puts).toHaveLength(0);
  });

  test('B3 signed-in boot preserves same-account tagged local desktop when remote has hasExact:false and unreadable/deferred never wipe', async () => {
    const key = 'choir_sk_test-b3-key';
    const ownerDigest = sha256(key);
    const { storage, files } = memStorage();
    files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest,
      pages: [
        { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
        { address: 'paper:front', title: 'Account A Paper', opener: 'radio:', pinned: true },
      ],
      recency: ['paper:front', 'radio:'],
    })));
    files.set(DESK_FRAMES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest,
      frames: [{ address: 'paper:front', x: 160, y: 95, w: 610, h: 470, z: 0 }],
      focus: 'paper:front',
    })));

    // Deferred web probe & unreadable key must NOT set sawSignedOut or wipe cache.
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
    try {
      await P.syncPagesFromServer(storage, { allowWebProbe: false });
      expect(files.has(DESK_FRAMES_FILE)).toBe(true);
    } finally {
      host.choirWeb = prevWeb;
    }

    bindUnreadable();
    await P.syncPagesFromServer(storage);
    expect(files.has(DESK_FRAMES_FILE)).toBe(true);

    // Now signed in as Account A; server has no Exact windows yet.
    bindSignedIn(key, 'comp-b3');
    globalThis.fetch = (async (u: string) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        return new Response(JSON.stringify({ owner_id: 'b3', desktop_id: 'primary', windows: [SVELTE_WINDOW], active_window_id: '' }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    const synced = await P.syncPagesFromServer(storage);
    const desk = await desktopSession(storage).restore(DESK);
    expect(synced.pages.rows.map((r) => r.address)).toContain('paper:front');
    expect(desk.frames.find((f) => f.address === 'paper:front')).toMatchObject({ x: 160, y: 95, w: 610, h: 470 });
  });

  test('B4 signed-in Web deep link survives first authenticated remote apply without URL rewrite', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    const rewritten: string[] = [];
    host.choirWeb = {
      href: () => 'https://choir.news/pub/texture/deep-story',
      replace: (u: string) => { rewritten.push(u); },
      push: (u: string) => { rewritten.push(u); },
      base: () => '/',
      onPop: () => {},
    };
    bindSignedIn();
    const { storage } = memStorage();
    globalThis.fetch = (async (u: string) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        return new Response(JSON.stringify({
          owner_id: 'u1',
          desktop_id: 'primary',
          active_window_id: 'paper:front',
          windows: [
            exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
            exactWin('paper:front', { x: 120, y: 80, width: 640, height: 480 }, 2),
          ],
        }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    try {
      const initial = await P.pagesView(storage);
      expect(initial.top).toBe('pub:/pub/texture/deep-story');
      rewritten.length = 0;

      const synced = await P.syncPagesFromServer(storage, { allowWebProbe: true });
      expect(synced.ok).toBe(true);
      expect(synced.pages.top).toBe('pub:/pub/texture/deep-story');
      expect(synced.pages.rows.map((r) => r.address)).toContain('paper:front');
      expect(rewritten.some((u) => u.includes('/p/paper'))).toBe(false);
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('B5 subsequent restore() returns post-PUT layout rather than boot-time layout', async () => {
    bindSignedIn();
    const { storage } = memStorage();
    let serverDesktop = {
      owner_id: 'u1',
      desktop_id: 'primary',
      active_window_id: 'paper:front',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 100, y: 100, width: 500, height: 400 }, 2),
      ],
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

    await P.syncPagesFromServer(storage);
    const s1 = desktopSession(storage);
    const boot = await s1.restore(DESK);
    await s1.commit({
      ...boot,
      frames: boot.frames.map((f) => (f.address === 'paper:front' ? { ...f, x: 260, y: 140, w: 680, h: 520 } : f)),
      focus: 'paper:front',
    }, DESK);
    await P.syncPagesToServer(storage);

    const after = await desktopSession(storage).restore(DESK);
    expect(after.frames.find((f) => f.address === 'paper:front')).toMatchObject({ x: 260, y: 140, w: 680, h: 520 });
  });

  test('B6 local mutations during in-flight GET and while offline survive merge and push', async () => {
    bindSignedIn();
    const { storage } = memStorage();
    let releaseGet!: () => void;
    const getGate = new Promise<void>((r) => { releaseGet = r; });
    let serverDesktop = {
      owner_id: 'u1',
      desktop_id: 'primary',
      active_window_id: 'paper:front',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
      ],
    };
    let gateNextGet = true;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        if (gateNextGet) { gateNextGet = false; await getGate; }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    const pullPromise = P.syncPagesFromServer(storage);
    await new Promise((r) => setTimeout(r, 10));
    await P.pagesOpen(storage, 'pub:/pub/texture/during-get', 'During Get');
    releaseGet();
    const synced = await pullPromise;
    expect(synced.pages.rows.map((r) => r.address)).toContain('pub:/pub/texture/during-get');
    await P.syncPagesToServer(storage);
    expect(serverDesktop.windows.some((w) => w.window_id === 'pub:/pub/texture/during-get')).toBe(true);

    // Offline 503 mutation survives once network returns.
    P.forget();
    resetDesktopSyncForTest();
    let offline = true;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (offline) return new Response('{"error":"down"}', { status: 503 });
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;
    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'pub:/pub/texture/offline-open', 'Offline Open');
    offline = false;
    await P.syncPagesToServer(storage);
    expect(serverDesktop.windows.some((w) => w.window_id === 'pub:/pub/texture/offline-open')).toBe(true);
  });

  test('B7 sync is Contract-awaited with zero unawaited setTimeout in desktop-sync.ts', () => {
    const syncSrc = readFileSync(new URL('./desktop-sync.ts', import.meta.url), 'utf8');
    expect(syncSrc).not.toContain('setTimeout(');
    const spine = readFileSync(new URL('./spine.contract', import.meta.url), 'utf8');
    expect(spine).toContain('mutation dsyncPull as shape SettingsAck');
    expect(spine).toContain('mutation dsyncPush as shape SettingsAck');
    expect(spine).toContain('send dsyncPull = desktopSyncPull(acs.state)');
    expect(spine).toContain('send dsyncPush = desktopSyncPush(acs.state)');
    const deskTxt = readFileSync(new URL('../exact3-web/desktop.txt', import.meta.url), 'utf8');
    expect(deskTxt).toContain('desktopRemotePush');
    expect(deskTxt).toContain('desktopSyncPush(acs.state)');
  });

  test('B8 pages.ts load() is strictly local-first and never blocks on a hung network GET', async () => {
    bindSignedIn();
    const { storage } = memStorage();
    globalThis.fetch = (() => new Promise(() => undefined)) as never;
    const outcome = await Promise.race([
      (async () => {
        const v = await P.pagesView(storage);
        const o = await P.pagesOpen(storage, 'paper:front', 'Paper');
        return { viewTop: v.top, openTop: o.top };
      })(),
      new Promise<string>((r) => setTimeout(() => r('hung'), 100)),
    ]);
    expect(outcome).toEqual({ viewTop: 'radio:', openTop: 'paper:front' });
  });

  test('S1-3 putRunId unblocks Account B after Account A hung PUT and retries after transient 503', async () => {
    bindSignedIn('choir_sk_test-s13-a', 'comp-a');
    const { storage } = memStorage();
    let releaseOldPut!: () => void;
    let oldPutStarted!: () => void;
    const oldPutGate = new Promise<void>((r) => { releaseOldPut = r; });
    const oldStarted = new Promise<void>((r) => { oldPutStarted = r; });
    let acctBServer = {
      owner_id: 'b', desktop_id: 'primary', active_window_id: 'radio:',
      windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)],
    };
    let active: 'A' | 'B' = 'A';
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          if (active === 'A') {
            oldPutStarted();
            await oldPutGate;
            return new Response(JSON.stringify({ ok: true }), { status: 200 });
          }
          const body = JSON.parse(String(init.body));
          acctBServer = { ...acctBServer, windows: body.windows, active_window_id: body.active_window_id };
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        return new Response(JSON.stringify(active === 'A'
          ? { owner_id: 'a', desktop_id: 'primary', active_window_id: 'radio:', windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)] }
          : acctBServer), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'paper:front', 'Old A Paper');
    const oldPush = P.syncPagesToServer(storage);
    await oldStarted;

    // Switch to Account B while A's PUT is still hung.
    wipeDesktopSync();
    P.forget();
    nextGeneration();
    active = 'B';
    bindSignedIn('choir_sk_test-s13-b', 'comp-b');
    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'textures:', 'Account B Textures');
    const bResult = await Promise.race([
      P.syncPagesToServer(storage),
      new Promise<{ ok: boolean; message: string }>((r) => setTimeout(() => r({ ok: false, message: 'blocked' }), 200)),
    ]);
    expect(bResult.ok).toBe(true);
    expect(acctBServer.windows.some((w) => w.window_id === 'textures:')).toBe(true);

    // Releasing A's old PUT must not corrupt B's snapshot.
    releaseOldPut();
    await oldPush;
    const bAfter = await desktopSession(storage).restore(DESK);
    expect(bAfter.frames.some((f) => f.address === 'paper:front')).toBe(false);

    // Transient 503 on PUT leaves pendingDelta dirty so retry succeeds.
    let failPut = true;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          if (failPut) return new Response('{"error":"busy"}', { status: 503 });
          const body = JSON.parse(String(init.body));
          acctBServer = { ...acctBServer, windows: body.windows, active_window_id: body.active_window_id };
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        return new Response(JSON.stringify(acctBServer), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;
    await P.pagesOpen(storage, 'settings:root', 'Retry Settings');
    expect((await P.syncPagesToServer(storage)).ok).toBe(false);
    expect(acctBServer.windows.some((w) => w.window_id === 'settings:root')).toBe(false);
    failPut = false;
    expect((await P.syncPagesToServer(storage)).ok).toBe(true);
    expect(acctBServer.windows.some((w) => w.window_id === 'settings:root')).toBe(true);
  });
});

describe('Round 4 structural invariants A-D', () => {
  test('R4-A1 untagged signed-out pages and frames are never stamped or uploaded during in-flight initial GET', async () => {
    const { storage, files } = memStorage();
    bindSignedOut();
    await P.pagesOpen(storage, 'pub:/pub/texture/private-signed-out', 'Private');
    await saveDeskFrames(storage, [
      { address: 'radio:', x: 77, y: 40, w: 500, h: 400, z: 0 },
      { address: 'pub:/pub/texture/private-signed-out', x: 120, y: 60, w: 520, h: 420, z: 1 },
    ], DESK, 'pub:/pub/texture/private-signed-out');

    let releaseGet!: () => void;
    let getStarted!: () => void;
    const getGate = new Promise<void>((r) => { releaseGet = r; });
    const started = new Promise<void>((r) => { getStarted = r; });
    const puts: Array<{ windows: ServerWindowState[] }> = [];
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          puts.push(JSON.parse(String(init.body)));
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        getStarted();
        await getGate;
        return new Response(JSON.stringify({ owner_id: 'acct-a', desktop_id: 'primary', windows: [SVELTE_WINDOW], active_window_id: '' }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    markAccountTransition();
    bindSignedIn('choir_sk_test-r4-a1', 'comp-r4-a1');
    const pullP = P.syncPagesFromServer(storage);
    await started;

    // User taps radio and triggers a desk commit of the untagged frame while initial GET is still in flight.
    await P.pagesFocus(storage, 'radio:');
    const midSession = desktopSession(storage);
    await midSession.commit({
      ...emptyDeskStage(),
      frames: [
        { address: 'radio:', x: 77, y: 40, w: 500, h: 400, z: 0 },
        { address: 'pub:/pub/texture/private-signed-out', x: 120, y: 60, w: 520, h: 420, z: 1 },
      ],
      focus: 'radio:',
    }, DESK);

    // User also intentionally opens a post-sign-in story while GET is in flight.
    await P.pagesOpen(storage, 'pub:/pub/texture/post-signin', 'Post Sign-In');

    releaseGet();
    const synced = await pullP;
    await P.syncPagesToServer(storage);

    expect(synced.pages.rows.map((r) => r.address)).not.toContain('pub:/pub/texture/private-signed-out');
    expect(synced.pages.rows.map((r) => r.address)).toContain('pub:/pub/texture/post-signin');
    const allPutIds = puts.flatMap((p) => p.windows.map((w) => w.window_id));
    expect(allPutIds).not.toContain('pub:/pub/texture/private-signed-out');
    const storedDesk = await loadDesktop(storage, DESK);
    expect(storedDesk.frames.find((f) => f.address === 'radio:' && f.x === 77)).toBeUndefined();
    const serverRadio = puts.flatMap((p) => p.windows).find((w) => w.window_id === 'radio:');
    expect(serverRadio?.geometry.x).not.toBe(77);
    expect(allPutIds).toContain('pub:/pub/texture/post-signin');
    expect(files.has(P.PAGES_FILE)).toBe(true);
  });

  test('R4-A2 cross-tab owner_id mismatch between /auth/session and GET /api/desktop/state refuses pull and PUT', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
    const { storage } = memStorage();
    let puts = 0;
    let ownerOnServer = 'cookie-user-b';
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      const path = new URL(String(u)).pathname;
      if (path === '/auth/session') {
        return new Response(JSON.stringify({ authenticated: true, user: { id: 'cookie-user-a', email: 'a@example.com' } }), { status: 200 });
      }
      if (path === '/api/compute/status') {
        return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-a', current: true }] }), { status: 200 });
      }
      if (path === DESKTOP_STATE_PATH && init?.method === 'PUT') {
        puts++;
        return new Response('{"ok":true}', { status: 200 });
      }
      if (path === DESKTOP_STATE_PATH) {
        return new Response(JSON.stringify({
          owner_id: ownerOnServer,
          desktop_id: 'primary',
          active_window_id: 'paper:front',
          windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1), exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2)],
        }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    try {
      const pulled = await P.syncPagesFromServer(storage, { allowWebProbe: true });
      expect(pulled.ok).toBe(false);
      await P.pagesOpen(storage, 'textures:', 'Textures');
      const pushed = await P.syncPagesToServer(storage, { allowWebProbe: true });
      expect(pushed.ok).toBe(false);
      expect(puts).toBe(0);
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('R4-A3 web-cookie rejectedDigest blocks readAuthIdentity for web-cookie:<sha>', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
    globalThis.fetch = (async (u: string) => {
      const path = new URL(String(u)).pathname;
      if (path === '/auth/session') {
        return new Response(JSON.stringify({ authenticated: true, user: { id: 'cookie-user-rej', email: 'r@example.com' } }), { status: 200 });
      }
      if (path === '/api/compute/status') {
        return new Response(JSON.stringify({ error: 'unauthorized' }), { status: 401 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    try {
      // Trigger web-cookie refusal (sets rejectedDigest() = 'web-cookie').
      await authedJSON(DESKTOP_STATE_PATH).catch(() => undefined);
      const auth = await readAuthIdentity({ allowWebProbe: true });
      expect(auth.kind).toBe('unreadable');
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('R4-B1 passive restore sends 0 PUTs and editing window A never overwrites untouched window B', async () => {
    bindSignedIn();
    const { storage } = memStorage();
    const puts: Array<{ windows: ServerWindowState[]; active_window_id: string }> = [];
    let serverDesktop = {
      owner_id: 'u1',
      desktop_id: 'primary',
      active_window_id: 'radio:',
      windows: [
        SVELTE_WINDOW,
        exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 1),
        exactWin('radio:', { x: 20, y: 20, width: 500, height: 400 }, 2),
      ],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          puts.push(body);
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          return new Response('{"ok":true}', { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    await P.syncPagesFromServer(storage);
    const session = desktopSession(storage);
    const restored = await session.restore(DESK);

    // Device B concurrently moves radio: to (700, 300) and minimizes it.
    serverDesktop = {
      ...serverDesktop,
      windows: [
        SVELTE_WINDOW,
        exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 1),
        exactWin('radio:', { x: 700, y: 300, width: 500, height: 400 }, 2, { mode: 'minimized' }),
      ],
    };

    // Passive commit after restore sends zero PUTs.
    await session.commit(restored, DESK);
    await P.syncPagesToServer(storage);
    expect(puts).toHaveLength(0);

    // User focuses paper:front (changing focus AND z-order) -> sends 1 real PUT, radio: stays at (700, 300) minimized.
    const focusedPaper = focusWindow(restored, 'paper:front');
    await session.commit(focusedPaper, DESK);
    await P.syncPagesToServer(storage);
    expect(puts).toHaveLength(1);
    const radioAfterFocus = serverDesktop.windows.find((w) => w.window_id === 'radio:')!;
    expect(radioAfterFocus.geometry).toEqual({ x: 700, y: 300, width: 500, height: 400 });
    expect(radioAfterFocus.mode).toBe('minimized');

    // User moves paper:front only -> radio: STILL stays at (700, 300) minimized.
    await session.commit({
      ...focusedPaper,
      frames: focusedPaper.frames.map((f) => (f.address === 'paper:front' ? { ...f, x: 240, y: 120 } : f)),
      focus: 'paper:front',
    }, DESK);
    await P.syncPagesToServer(storage);
    const radioAfterMove = serverDesktop.windows.find((w) => w.window_id === 'radio:')!;
    expect(radioAfterMove.geometry).toEqual({ x: 700, y: 300, width: 500, height: 400 });
    expect(radioAfterMove.mode).toBe('minimized');
    expect(serverDesktop.windows.find((w) => w.window_id === 'paper:front')?.geometry).toEqual({ x: 240, y: 120, width: 600, height: 460 });
  });

  test('R4-B2 small viewport clamping on passive restore produces zero PUTs and preserves large-screen geometry', async () => {
    bindSignedIn();
    const { storage } = memStorage();
    const puts: unknown[] = [];
    const serverDesktop = {
      owner_id: 'u1',
      desktop_id: 'primary',
      active_window_id: 'paper:front',
      windows: [exactWin('paper:front', { x: 1900, y: 100, width: 1600, height: 1100 }, 1)],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') { puts.push(JSON.parse(String(init.body))); return new Response('{"ok":true}', { status: 200 }); }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    const small: Viewport = { width: 900, height: 600 };
    await P.syncPagesFromServer(storage);
    const session = desktopSession(storage);
    const clamped = await session.restore(small);
    expect(clamped.frames[0]).toMatchObject({ x: 12, y: 12, w: 876, h: 472 });
    await session.commit(clamped, small);
    await P.syncPagesToServer(storage);
    expect(puts).toHaveLength(0);
    expect(serverDesktop.windows[0].geometry).toEqual({ x: 1900, y: 100, width: 1600, height: 1100 });
  });

  test('R4-B3 extra app_context keys on Exact windows survive parse, buildDesktopPayload, and mergeDeltaOntoRemote', () => {
    const withExtra: ServerWindowState = {
      window_id: 'paper:front',
      app_id: 'paper',
      title: 'Paper',
      geometry: { x: 100, y: 80, width: 600, height: 460 },
      mode: 'normal',
      z_index: 1,
      app_context: { exact_v: 1, address: 'paper:front', opener: '', pinned: false, has_geometry: true, custom_tag: 'keep-me' },
    };
    const parsed = parseServerDesktopState({ owner_id: 'u1', windows: [withExtra], active_window_id: 'paper:front' });
    expect(parsed.byAddress.get('paper:front')?.app_context?.custom_tag).toBe('keep-me');

    const built = buildDesktopPayload({
      mode: 'pages',
      pages: parsed.pages,
      recency: parsed.recency,
      passthrough: parsed.passthrough,
      previousByAddress: parsed.byAddress,
    });
    expect(built.windows[0].app_context?.custom_tag).toBe('keep-me');

    const merged = mergeDeltaOntoRemote(parsed, {
      ownerDigest: 'd1',
      opened: new Map(),
      closed: new Set(),
      pinned: new Map([['paper:front', true]]),
      focused: '',
      frameOps: new Map(),
      stageFocus: null,
      dirty: true,
      seq: 1,
    } as never);
    const mergedPaper = merged.windows.find((w) => w.window_id === 'paper:front')!;
    expect(mergedPaper.app_context?.custom_tag).toBe('keep-me');
    expect(mergedPaper.app_context?.pinned).toBe(true);
  });

  test('R4-C1 durable delta survives restart, auto-pushes on reconnect pull, overlays restore, and wipes on sign-out', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    expect(wipedPaths()).toContain(DELTA_FILE);
    bindSignedIn('choir_sk_test-r4-c1', 'comp-r4-c1');
    const { storage, files } = memStorage();
    let offline = false;
    const puts: Array<{ windows: ServerWindowState[] }> = [];
    let serverDesktop = {
      owner_id: 'u1',
      desktop_id: 'primary',
      active_window_id: 'paper:front',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
        exactWin('textures:', { x: 140, y: 90, width: 560, height: 420 }, 3),
      ],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (offline) return new Response('{"error":"down"}', { status: 503 });
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          puts.push(body);
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          return new Response('{"ok":true}', { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    await P.syncPagesFromServer(storage);
    const s1 = desktopSession(storage);
    const boot = await s1.restore(DESK);

    // Move paper:front to x=300 and verify restore overlays pendingDelta BEFORE PUT and after 503.
    await s1.commit({
      ...boot,
      frames: boot.frames.map((f) => (f.address === 'paper:front' ? { ...f, x: 300 } : f)),
    }, DESK);
    expect((await desktopSession(storage).restore(DESK)).frames.find((f) => f.address === 'paper:front')?.x).toBe(300);

    offline = true;
    await P.pagesOpen(storage, 'pub:/pub/texture/offline-keep', 'Offline Keep');
    await P.pagesClose(storage, 'textures:');
    await P.syncPagesToServer(storage);
    expect((await desktopSession(storage).restore(DESK)).frames.find((f) => f.address === 'paper:front')?.x).toBe(300);
    expect(files.has(DELTA_FILE)).toBe(true);

    // Restart process: forget memory, reconnect, pull -> delta survives, pushes automatically, and server gets all 3 edits.
    P.forget();
    resetDesktopSyncForTest();
    offline = false;
    puts.length = 0;
    const reconnected = await P.syncPagesFromServer(storage);
    expect(reconnected.ok).toBe(true);
    expect(puts.length).toBeGreaterThanOrEqual(1);
    expect(reconnected.pages.rows.map((r) => r.address)).toContain('pub:/pub/texture/offline-keep');
    expect(reconnected.pages.rows.map((r) => r.address)).not.toContain('textures:');
    expect(serverDesktop.windows.some((w) => w.window_id === 'pub:/pub/texture/offline-keep')).toBe(true);
    expect(serverDesktop.windows.some((w) => w.window_id === 'textures:')).toBe(false);
    expect(serverDesktop.windows.find((w) => w.window_id === 'paper:front')?.geometry.x).toBe(300);

    // Sign-out wipe removes DELTA_FILE cleanly.
    await P.pagesOpen(storage, 'settings:root', 'Pending Before Wipe');
    expect(files.has(DELTA_FILE)).toBe(true);
    await WIPES.find((w) => w.name === 'desktop-sync')!.run(storage, undefined);
    expect(files.has(DELTA_FILE)).toBe(false);
  });

  test('R4-C2 offline cold start with same-account tagged cache records drag into durable delta and pushes on reconnect', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const key = 'choir_sk_test-r4-c2';
    const ownerDigest = sha256(key);
    bindSignedIn(key, 'comp-r4-c2');
    const { storage, files } = memStorage();
    let serverDesktop = {
      owner_id: 'u1',
      desktop_id: 'primary',
      active_window_id: 'paper:front',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
      ],
    };
    files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest,
      pages: [
        { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
        { address: 'paper:front', title: 'Paper', opener: 'radio:', pinned: false },
      ],
      recency: ['paper:front', 'radio:'],
    })));
    files.set(DESK_FRAMES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest,
      frames: [
        { address: 'radio:', x: 12, y: 12, w: 500, h: 400, z: 0 },
        { address: 'paper:front', x: 100, y: 80, w: 600, h: 460, z: 1 },
      ],
      focus: 'paper:front',
    })));

    // Boot offline (503 on GET).
    let offline = true;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (offline) return new Response('{"error":"down"}', { status: 503 });
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          return new Response('{"ok":true}', { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    const coldSession = desktopSession(storage);
    const restoredOffline = await coldSession.restore(DESK);
    expect(restoredOffline.frames.find((f) => f.address === 'paper:front')?.x).toBe(100);
    await coldSession.commit({
      ...restoredOffline,
      frames: restoredOffline.frames.map((f) => (f.address === 'paper:front' ? { ...f, x: 333 } : f)),
    }, DESK);
    expect(files.has(DELTA_FILE)).toBe(true);

    // Reconnect -> pull auto-pushes x=333 to the server.
    offline = false;
    const synced = await P.syncPagesFromServer(storage);
    expect(synced.ok).toBe(true);
    expect(serverDesktop.windows.find((w) => w.window_id === 'paper:front')?.geometry.x).toBe(333);
  });

  test('R4-D1 30-page cap trim records close ops so sync keeps server capped at radio + 30', async () => {
    bindSignedIn();
    const { storage } = memStorage();
    let serverDesktop = {
      owner_id: 'u1',
      desktop_id: 'primary',
      active_window_id: 'radio:',
      windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          return new Response('{"ok":true}', { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    await P.syncPagesFromServer(storage);
    for (let i = 1; i <= 45; i++) {
      await P.pagesOpen(storage, `pub:/pub/texture/cap-${i}`, `Cap ${i}`);
      if (i % 5 === 0) await P.syncPagesToServer(storage);
    }
    const pulled = await P.syncPagesFromServer(storage);
    expect(pulled.pages.rows.length).toBeLessThanOrEqual(P.LIMIT + 1);
    expect(serverDesktop.windows.length).toBeLessThanOrEqual(P.LIMIT + 1);
    expect(serverDesktop.windows.some((w) => w.window_id === 'pub:/pub/texture/cap-45')).toBe(true);
    expect(serverDesktop.windows.some((w) => w.window_id === 'pub:/pub/texture/cap-1')).toBe(false);
  });

  test('R4-D2 failed boot GET deep link is cleared by close or explicit navigation', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/pub/texture/boot-link', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
    bindSignedIn();
    const { storage } = memStorage();
    let offline = true;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (offline) return new Response('{"error":"down"}', { status: 503 });
        if (init?.method === 'PUT') return new Response('{"ok":true}', { status: 200 });
        return new Response(JSON.stringify({
          owner_id: 'u1',
          desktop_id: 'primary',
          active_window_id: 'paper:front',
          windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1), exactWin('paper:front', { x: 120, y: 80, width: 640, height: 480 }, 2)],
        }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    try {
      // Case 1: user closes boot-link after failed boot GET.
      await P.pagesView(storage);
      await P.syncPagesFromServer(storage, { allowWebProbe: true });
      await P.pagesClose(storage, 'pub:/pub/texture/boot-link');
      await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
      offline = false;
      const afterClose = await P.syncPagesFromServer(storage, { allowWebProbe: true });
      expect(afterClose.pages.rows.map((r) => r.address)).not.toContain('pub:/pub/texture/boot-link');
      expect(afterClose.pages.top).toBe('mailbox:inbox');

      // Case 2: user explicitly navigates to another page without closing boot-link.
      P.forget();
      resetDesktopSyncForTest();
      offline = true;
      await P.pagesView(storage);
      await P.syncPagesFromServer(storage, { allowWebProbe: true });
      await P.pagesOpen(storage, 'textures:', 'Textures');
      offline = false;
      const afterNav = await P.syncPagesFromServer(storage, { allowWebProbe: true });
      expect(afterNav.pages.top).toBe('textures:');
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('R4-D3 markAccountTransition clears signed-in state, empty frames overwrite disk, topmost-16 cache, and let-go flight recovery', async () => {
    // 1. Topmost 16 windows in validatedFrames and saveDesktopCache.
    const { storage, files } = memStorage();
    const twenty = Array.from({ length: 20 }, (_, i) => ({ address: `paper:s${i}`, x: 12 + i, y: 12 + i, w: 400, h: 300, z: i }));
    expect(validatedFrames(twenty, DESK).map((f) => f.address)).toEqual(twenty.slice(-16).map((f) => f.address));
    await saveDesktopCache(storage, 0, twenty, 'paper:s19', [], '', [], 'd1');
    expect((await loadDesktop(storage, DESK)).frames.map((f) => f.address)).toEqual(twenty.slice(-16).map((f) => f.address));

    // 2. Empty framed list overwrites stale DESK_FRAMES_FILE on disk.
    bindSignedIn('choir_sk_test-r4-d3', 'comp-d3');
    files.set(DESK_FRAMES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: sha256('choir_sk_test-r4-d3'),
      frames: [{ address: 'paper:front', x: 100, y: 80, w: 500, h: 400, z: 0 }],
      focus: 'paper:front',
    })));
    globalThis.fetch = (async (u: string) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        return new Response(JSON.stringify({
          owner_id: 'u1',
          desktop_id: 'primary',
          active_window_id: 'radio:',
          windows: [{ ...exactWin('radio:', { x: 100, y: 100, width: 600, height: 400 }, 1), app_context: { exact_v: 1, address: 'radio:', opener: '', pinned: false, has_geometry: false } }],
        }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;
    await pullDesktopState(storage, { force: true });
    expect((await loadDesktop(storage, DESK)).frames).toEqual([]);

    // 3. markAccountTransition unconditionally resets signed-in pendingDelta/pulled/verifiedOwner/stageBaseline
    //    and Account B never picks up or uploads Account A's persisted delta even if wipeDesktopSync has not run yet.
    await P.pagesOpen(storage, 'textures:', 'Old A');
    expect(hasPendingDesktopDelta()).toBe(true);
    expect(verifiedOwnerDigest()).not.toBe('');
    markAccountTransition();
    expect(hasPendingDesktopDelta()).toBe(false);
    expect(verifiedOwnerDigest()).toBe('');
    expect(cachedRemoteDesktop()).toBeNull();
    bindSignedIn('choir_sk_test-r4-d3-b', 'comp-d3-b');
    let putsAfterTransition = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') { putsAfterTransition++; return new Response('{"ok":true}', { status: 200 }); }
        return new Response(JSON.stringify({ owner_id: 'u2', desktop_id: 'primary', active_window_id: 'radio:', windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)] }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;
    await P.syncPagesToServer(storage);
    expect(putsAfterTransition).toBe(0);
    expect(files.has('app:/data/desk-sync-delta.json')).toBe(false);
    bindSignedIn('choir_sk_test-r4-d3', 'comp-d3');

    // 4. Simulated Exact let-go refusal on pullFlight allows a concurrent live answer to succeed.
    resetDesktopSyncForTest();
    let calls = 0;
    let releaseFirst!: () => void;
    const firstGate = new Promise<void>((r) => { releaseFirst = r; });
    globalThis.fetch = (async (u: string) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        calls++;
        if (calls === 1) {
          await firstGate;
          throw new Error('the answer was let go before this fetch');
        }
        return new Response(JSON.stringify({
          owner_id: 'u1', desktop_id: 'primary', active_window_id: 'radio:',
          windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)],
        }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;
    const a1 = pullDesktopState(storage, { force: true });
    const a2 = pullDesktopState(storage);
    releaseFirst();
    const [r1, r2] = await Promise.all([a1, a2]);
    expect(r1).toBeNull();
    expect(r2?.remote.hasExact).toBe(true);
    expect(calls).toBe(2);
  });
});
