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
  beginSignOut, abortSignOut, bindNative, nextGeneration, resetSeam, authedJSON, accountGeneration,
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
  confirmVerifiedLocalOwner,
  desktopSyncDeltaSeq,
  desktopSyncEpoch,
  desktopSnapshotRevision,
  desktopHasAmbiguousDelta,
  discardAmbiguousDesktopDelta,
  reapplyAmbiguousDesktopDelta,
  flushDesktopDeltaWrites,
  hasPendingDesktopDelta,
  markAccountTransition,
  mergeDeltaOntoRemote,
  notePageOp,
  parseServerDesktopState,
  pullDesktopState,
  readAuthIdentity,
  resetDesktopSyncForTest,
  setLocalCacheOwnerDigest,
  syncDesktopPush,
  verifiedOwnerDigest,
  wipeDesktopSync,
  type ServerWindowState,
} from './desktop-sync.ts';

const DESK: Viewport = { width: 1440, height: 900 };
const origFetch = globalThis.fetch;
const sha256 = (s: string): string => createHash('sha256').update(s).digest('hex');
const REV = (n: number): string => `sha256:${n.toString(16).padStart(64, '0')}`;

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
          revision: REV(1),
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
    const p2 = desktopSession(storage).restore(DESK, true);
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
      revision: REV(1),
      active_window_id: 'radio:',
      windows: [SVELTE_WINDOW, exactWin('radio:', { x: 12, y: 12, width: 520, height: 420 }, 1)],
    };

    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          puts.push(body);
          serverState = { ...serverState, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverState.revision }), { status: 200 });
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
        if (init?.method === 'PUT') { puts++; return new Response(JSON.stringify({ ok: true, revision: REV(2) }), { status: 200 }); }
        return new Response(JSON.stringify({ owner_id: 'u1', desktop_id: 'primary', revision: REV(1), windows: [SVELTE_WINDOW], active_window_id: '' }), { status: 200 });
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
          owner_id: 'old', desktop_id: 'primary', revision: REV(1), active_window_id: 'paper:front',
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
      revision: REV(1),
      active_window_id: '',
      windows: [SVELTE_WINDOW] as ServerWindowState[],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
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
      revision: REV(1),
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
        desktop = { ...desktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
        return new Response(JSON.stringify({ ok: true, revision: desktop.revision }), { status: 200 });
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
      revision: REV(1),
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
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(3) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    await P.syncPagesFromServer(storage);
    // Another device mutates the server: closes Svelte1 & textures:, opens Svelte2 & mailbox:inbox.
    serverDesktop = {
      ...serverDesktop,
      revision: REV(2),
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
        if (init?.method === 'PUT') { puts.push(JSON.parse(String(init.body))); return new Response(JSON.stringify({ ok: true, revision: REV(2) }), { status: 200 }); }
        return new Response(JSON.stringify({ owner_id: 'b2', desktop_id: 'primary', revision: REV(1), windows: [SVELTE_WINDOW], active_window_id: '' }), { status: 200 });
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
        return new Response(JSON.stringify({ owner_id: 'b3', desktop_id: 'primary', revision: REV(1), windows: [SVELTE_WINDOW], active_window_id: '' }), { status: 200 });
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
          revision: REV(1),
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
      revision: REV(1),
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
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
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
      revision: REV(1),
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
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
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
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(3) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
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
      owner_id: 'b', desktop_id: 'primary', revision: REV(1), active_window_id: 'radio:',
      windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)],
    };
    let active: 'A' | 'B' = 'A';
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          if (active === 'A') {
            oldPutStarted();
            await oldPutGate;
            return new Response(JSON.stringify({ ok: true, revision: REV(2) }), { status: 200 });
          }
          const body = JSON.parse(String(init.body));
          acctBServer = { ...acctBServer, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: acctBServer.revision }), { status: 200 });
        }
        return new Response(JSON.stringify(active === 'A'
          ? { owner_id: 'a', desktop_id: 'primary', revision: REV(1), active_window_id: 'radio:', windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)] }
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
          acctBServer = { ...acctBServer, windows: body.windows, active_window_id: body.active_window_id, revision: REV(3) };
          return new Response(JSON.stringify({ ok: true, revision: acctBServer.revision }), { status: 200 });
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
          return new Response(JSON.stringify({ ok: true, revision: REV(2) }), { status: 200 });
        }
        getStarted();
        await getGate;
        return new Response(JSON.stringify({ owner_id: 'acct-a', desktop_id: 'primary', revision: REV(1), windows: [SVELTE_WINDOW], active_window_id: '' }), { status: 200 });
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
        return new Response(JSON.stringify({ ok: true, revision: REV(2) }), { status: 200 });
      }
      if (path === DESKTOP_STATE_PATH) {
        return new Response(JSON.stringify({
          owner_id: ownerOnServer,
          desktop_id: 'primary',
          revision: REV(1),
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
      revision: REV(1),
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
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(3) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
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
      revision: REV(2),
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
      revision: REV(1),
      active_window_id: 'paper:front',
      windows: [exactWin('paper:front', { x: 1900, y: 100, width: 1600, height: 1100 }, 1)],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') { puts.push(JSON.parse(String(init.body))); return new Response(JSON.stringify({ ok: true, revision: REV(2) }), { status: 200 }); }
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
      revision: REV(1),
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
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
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
      revision: REV(1),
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
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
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
      revision: REV(1),
      active_window_id: 'radio:',
      windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)],
    };
    let revN = 1;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          revN += 1;
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(revN) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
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
        if (init?.method === 'PUT') return new Response(JSON.stringify({ ok: true, revision: REV(2) }), { status: 200 });
        return new Response(JSON.stringify({
          owner_id: 'u1',
          desktop_id: 'primary',
          revision: REV(1),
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
          revision: REV(1),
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
        if (init?.method === 'PUT') { putsAfterTransition++; return new Response(JSON.stringify({ ok: true, revision: REV(2) }), { status: 200 }); }
        return new Response(JSON.stringify({ owner_id: 'u2', desktop_id: 'primary', revision: REV(1), active_window_id: 'radio:', windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)] }), { status: 200 });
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
          owner_id: 'u1', desktop_id: 'primary', revision: REV(1), active_window_id: 'radio:',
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

describe('Round 5 structural shifts 1-4', () => {
  test('R5-1A deferred commit during initial GET cannot stamp/save untagged x=77 after wipeDeskFrames', async () => {
    const { storage, files } = memStorage();
    let releaseSlowWrite!: () => void;
    let slowWriteStarted!: () => void;
    const slowGate = new Promise<void>((r) => { releaseSlowWrite = r; });
    const startedWrite = new Promise<void>((r) => { slowWriteStarted = r; });
    let holdNextWrite = false;
    const wrappedStorage = {
      fs: {
        readFile: storage.fs.readFile,
        rm: storage.fs.rm,
        stat: storage.fs.stat,
        atomicWriteFile: async (p: string, d: Uint8Array) => {
          if (p === DESK_FRAMES_FILE && holdNextWrite) {
            holdNextWrite = false;
            slowWriteStarted();
            await slowGate;
          }
          await storage.fs.atomicWriteFile(p, d);
        },
      },
    } as never;

    bindSignedOut();
    await P.pagesOpen(wrappedStorage, 'pub:/pub/texture/private-signed-out', 'Private');
    await saveDeskFrames(wrappedStorage, [
      { address: 'radio:', x: 77, y: 40, w: 500, h: 400, z: 0 },
      { address: 'pub:/pub/texture/private-signed-out', x: 120, y: 60, w: 520, h: 420, z: 1 },
    ], DESK, 'pub:/pub/texture/private-signed-out');
    // Re-arm slow write for the queued pre-GET commit.
    holdNextWrite = true;

    let releaseGet!: () => void;
    let getStarted!: () => void;
    const getGate = new Promise<void>((r) => { releaseGet = r; });
    const startedGet = new Promise<void>((r) => { getStarted = r; });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') return new Response(JSON.stringify({ ok: true, revision: REV(2) }), { status: 200 });
        getStarted();
        await getGate;
        return new Response(JSON.stringify({
          owner_id: 'acct-a', desktop_id: 'primary', revision: REV(1), windows: [SVELTE_WINDOW], active_window_id: '',
        }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    // First slow commit holds web-stage's serialized `pending` queue.
    const slowSess = desktopSession(wrappedStorage);
    const firstCommit = slowSess.commit({
      ...emptyDeskStage(),
      frames: [{ address: 'radio:', x: 77, y: 40, w: 500, h: 400, z: 0 }],
      focus: 'radio:',
    }, DESK);
    await startedWrite;

    markAccountTransition();
    const keyA = 'choir_sk_test-r5-1a';
    const digestA = sha256(keyA);
    bindSignedIn(keyA, 'comp-r5-1a');
    const pullP = P.syncPagesFromServer(wrappedStorage);
    await startedGet;

    // Second commit queued behind firstCommit while GET is in flight (still untagged, verifiedOwner === '').
    const queuedCommit = desktopSession(wrappedStorage).commit({
      ...emptyDeskStage(),
      frames: [
        { address: 'radio:', x: 77, y: 40, w: 500, h: 400, z: 0 },
        { address: 'pub:/pub/texture/private-signed-out', x: 120, y: 60, w: 520, h: 420, z: 1 },
      ],
      focus: 'radio:',
    }, DESK);

    // Let GET resolve (wipes untagged DESK_FRAMES_FILE and sets verifiedOwner = digestA), then release slow write.
    releaseGet();
    await new Promise((r) => setTimeout(r, 10));
    releaseSlowWrite();
    await pullP;
    const results = await Promise.all([firstCommit, queuedCommit]);

    expect(results).toEqual([false, false]);
    const raw = files.get(DESK_FRAMES_FILE);
    if (raw) {
      const parsed = JSON.parse(new TextDecoder().decode(raw));
      expect(parsed.ownerDigest).not.toBe(digestA);
      expect((parsed.frames ?? []).some((f: { address: string; x: number }) => f.address === 'radio:' && f.x === 77)).toBe(false);
      expect((parsed.frames ?? []).some((f: { address: string }) => f.address === 'pub:/pub/texture/private-signed-out')).toBe(false);
    }
  });

  test('R5-1B refused hydratePersistedDelta does not latch and recovers story-1 on 2nd pull', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const key = 'choir_sk_test-r5-1b';
    const ownerDigest = sha256(key);
    bindSignedIn(key, 'comp-r5-1b');
    const { storage, files } = memStorage();
    files.set(DELTA_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest,
      opened: [{ address: 'pub:/pub/texture/story-1', kind: 'reader', title: 'Story 1', opener: 'radio:', pinned: false }],
      closed: [],
      pinned: [],
      focused: 'pub:/pub/texture/story-1',
      frameOps: [],
      stageFocus: null,
      seq: 1,
    })));
    let refuseDelta = true;
    const wrapped = {
      fs: {
        atomicWriteFile: storage.fs.atomicWriteFile,
        rm: storage.fs.rm,
        stat: storage.fs.stat,
        readFile: async (p: string) => {
          if (p === DELTA_FILE && refuseDelta) {
            throw new Error('storage.readFile() called outside an answer: it was never run');
          }
          return storage.fs.readFile(p);
        },
      },
    } as never;

    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') return new Response(JSON.stringify({ ok: true, revision: REV(2) }), { status: 200 });
        return new Response(JSON.stringify({
          owner_id: 'u-1b', desktop_id: 'primary', revision: REV(1), active_window_id: 'radio:',
          windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)],
        }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    const first = await pullDesktopState(wrapped, { force: true });
    expect(first).toBeNull();
    refuseDelta = false;
    const second = await pullDesktopState(wrapped, { force: true });
    expect(second?.remote.pages.map((p) => p.address)).toContain('pub:/pub/texture/story-1');
  });

  test('R5-1C refused loadDesktop never calls wipeDeskFrames', async () => {
    const key = 'choir_sk_test-r5-1c';
    const ownerDigest = sha256(key);
    bindSignedIn(key, 'comp-r5-1c');
    const { storage, files } = memStorage();
    files.set(DESK_FRAMES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest,
      frames: [{ address: 'paper:front', x: 150, y: 90, w: 600, h: 450, z: 0 }],
      focus: 'paper:front',
    })));
    let rmCalls = 0;
    const wrapped = {
      fs: {
        atomicWriteFile: storage.fs.atomicWriteFile,
        stat: storage.fs.stat,
        rm: async (p: string) => {
          if (p === DESK_FRAMES_FILE) rmCalls++;
          await storage.fs.rm(p);
        },
        readFile: async (p: string) => {
          if (p === DESK_FRAMES_FILE) {
            throw new Error('storage.readFile() called outside an answer: it was never run');
          }
          return storage.fs.readFile(p);
        },
      },
    } as never;
    globalThis.fetch = (async (u: string) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        return new Response(JSON.stringify({ owner_id: 'u-1c', desktop_id: 'primary', revision: REV(1), windows: [SVELTE_WINDOW], active_window_id: '' }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    const pulled = await pullDesktopState(wrapped, { force: true });
    expect(pulled).toBeNull();
    expect(rmCalls).toBe(0);
    expect(files.has(DESK_FRAMES_FILE)).toBe(true);
  });

  test('R5-1K tap before hydration merges persisted story-1 with story-2 and refuses overwrite on read error', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const key = 'choir_sk_test-r5-1k';
    const ownerDigest = sha256(key);
    bindSignedIn(key, 'comp-r5-1k');
    const { storage, files } = memStorage();
    let serverDesktop = {
      owner_id: 'u-1k', desktop_id: 'primary', revision: REV(1), active_window_id: 'radio:',
      windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    const seedDelta = () => files.set(DELTA_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest,
      opened: [{ address: 'pub:/pub/texture/story-1', kind: 'reader', title: 'Story 1', opener: 'radio:', pinned: false }],
      closed: [],
      pinned: [],
      focused: 'pub:/pub/texture/story-1',
      frameOps: [],
      stageFocus: null,
      seq: 1,
    })));

    // First verify refused read aborts overwrite so story-1 stays intact on disk.
    seedDelta();
    confirmVerifiedLocalOwner(ownerDigest);
    const refusingStorage = {
      fs: {
        atomicWriteFile: storage.fs.atomicWriteFile,
        rm: storage.fs.rm,
        stat: storage.fs.stat,
        readFile: async (p: string) => {
          if (p === DELTA_FILE) throw new Error('storage.readFile() called outside an answer: it was never run');
          return storage.fs.readFile(p);
        },
      },
    } as never;
    await P.pagesOpen(refusingStorage, 'pub:/pub/texture/story-2', 'Story 2');
    await new Promise((r) => setTimeout(r, 20));
    const afterRefused = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
    expect(afterRefused.opened.map((p: { address: string }) => p.address)).toEqual(['pub:/pub/texture/story-1']);

    // Now fresh restart with readable disk: tap before hydration merges story-1 + story-2.
    P.forget();
    resetDesktopSyncForTest();
    seedDelta();
    confirmVerifiedLocalOwner(ownerDigest);
    await P.pagesOpen(storage, 'pub:/pub/texture/story-2', 'Story 2');
    await new Promise((r) => setTimeout(r, 20));
    const mergedDisk = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
    const diskAddrs = mergedDisk.opened.map((p: { address: string }) => p.address).sort();
    expect(diskAddrs).toEqual(['pub:/pub/texture/story-1', 'pub:/pub/texture/story-2']);
    await P.syncPagesToServer(storage);
    const serverIds = serverDesktop.windows.map((w) => w.window_id);
    expect(serverIds).toContain('pub:/pub/texture/story-1');
    expect(serverIds).toContain('pub:/pub/texture/story-2');
  });

  test('R5-2B1 narrow restore -> passive commit keeps unclamped disk -> widen -> focus preserves large-screen geometry', async () => {
    bindSignedIn();
    const { storage, files } = memStorage();
    const puts: Array<{ windows: ServerWindowState[] }> = [];
    let serverDesktop = {
      owner_id: 'u1', desktop_id: 'primary', revision: REV(1), active_window_id: 'paper:front',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 100, y: 80, width: 1200, height: 700 }, 2),
      ],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          puts.push(body);
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    const small: Viewport = { width: 900, height: 600 };
    const wide: Viewport = { width: 1600, height: 1000 };
    await P.syncPagesFromServer(storage);
    const session = desktopSession(storage);
    const clamped = await session.restore(small);
    expect(clamped.frames.find((f) => f.address === 'paper:front')).toMatchObject({ x: 12, y: 12, w: 876, h: 472 });

    // Passive commit with appliedToken keeps unclamped server coords on disk (Seat 1 NB #2).
    await (session.commit as (s: typeof clamped, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>)(clamped, small, { appliedToken: 3 });
    const diskAfterPassive = JSON.parse(new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!));
    expect(diskAfterPassive.frames.find((f: { address: string }) => f.address === 'paper:front')).toMatchObject({ x: 100, y: 80, w: 1200, h: 700 });

    // Widen viewport (restore runs without re-applying saved frames to UI) and focus radio:.
    await session.restore(wide);
    const focusedRadio = focusWindow(clamped, 'radio:');
    await (session.commit as (s: typeof focusedRadio, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>)(focusedRadio, wide, { appliedToken: 3 });
    await P.syncPagesToServer(storage);
    expect(serverDesktop.windows.find((w) => w.window_id === 'paper:front')?.geometry).toEqual({ x: 100, y: 80, width: 1200, height: 700 });
    expect(puts.every((p) => {
      const pf = p.windows.find((w) => w.window_id === 'paper:front');
      return pf?.geometry.x === 100 && pf?.geometry.width === 1200;
    })).toBe(true);
  });

  test('R5-2B2 Repro X2 (shrink+focus) and Repro X4 (push absorbs B -> bumps epoch + 10px resize + focus)', async () => {
    bindSignedIn();
    const { storage } = memStorage();
    let serverDesktop = {
      owner_id: 'u1', desktop_id: 'primary', revision: REV(1), active_window_id: 'paper:front',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 900, y: 80, width: 600, height: 460 }, 2),
      ],
    };
    let revN = 1;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          revN += 1;
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(revN) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    const wide: Viewport = { width: 1600, height: 1000 };
    const small: Viewport = { width: 900, height: 600 };
    await P.syncPagesFromServer(storage);
    const s1 = desktopSession(storage);
    const commitT = s1.commit as (s: Awaited<ReturnType<typeof s1.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;

    // X2: restore at 1600x1000, passive commit, Device B moves paper:front to (200, 50), shrink to 900x600, focus radio:.
    const initial = await s1.restore(wide);
    await commitT(initial, wide, { appliedToken: 1 });
    revN += 1;
    serverDesktop = {
      ...serverDesktop,
      revision: REV(revN),
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 200, y: 50, width: 600, height: 460 }, 2),
      ],
    };
    await s1.restore(small);
    await commitT(focusWindow(initial, 'radio:'), small, { appliedToken: 1 });
    await P.syncPagesToServer(storage);
    expect(serverDesktop.windows.find((w) => w.window_id === 'paper:front')?.geometry).toEqual({ x: 200, y: 50, width: 600, height: 460 });

    // X4: reset, Device B moves paper:front to (200, 50), user drags radio: to (40, 40) and pushes.
    P.forget();
    resetDesktopSyncForTest();
    revN += 1;
    serverDesktop = {
      owner_id: 'u1', desktop_id: 'primary', revision: REV(revN), active_window_id: 'paper:front',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 900, y: 80, width: 600, height: 460 }, 2),
      ],
    };
    await P.syncPagesFromServer(storage);
    const s2 = desktopSession(storage);
    const commitT2 = s2.commit as (s: Awaited<ReturnType<typeof s2.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
    const boot2 = await s2.restore(wide);
    await commitT2(boot2, wide, { appliedToken: 1 });
    revN += 1;
    serverDesktop = {
      ...serverDesktop,
      revision: REV(revN),
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 200, y: 50, width: 600, height: 460 }, 2),
      ],
    };
    const epochBefore = desktopSyncEpoch();
    const dragged = { ...boot2, frames: boot2.frames.map((f) => (f.address === 'radio:' ? { ...f, x: 40, y: 40 } : f)) };
    await commitT2(dragged, wide, { appliedToken: 1 });
    await P.syncPagesToServer(storage);
    expect(desktopSyncEpoch()).toBeGreaterThan(epochBefore);

    // (a) 10px resize + focus before UI reload does NOT revert B.
    const almostWide: Viewport = { width: 1590, height: 1000 };
    await s2.restore(almostWide);
    await commitT2(focusWindow(dragged, 'radio:'), almostWide, { appliedToken: 1 });
    await P.syncPagesToServer(storage);
    expect(serverDesktop.windows.find((w) => w.window_id === 'paper:front')?.geometry).toEqual({ x: 200, y: 50, width: 600, height: 460 });

    // (b) Reload with new appliedToken displays Device B's (200, 50) and keeps it after passive commit + focus.
    const reloaded = await s2.restore(almostWide);
    expect(reloaded.frames.find((f) => f.address === 'paper:front')).toMatchObject({ x: 200, y: 50 });
    await commitT2(reloaded, almostWide, { appliedToken: 2 });
    await commitT2(focusWindow(reloaded, 'radio:'), almostWide, { appliedToken: 2 });
    await P.syncPagesToServer(storage);
    expect(serverDesktop.windows.find((w) => w.window_id === 'paper:front')?.geometry).toEqual({ x: 200, y: 50, width: 600, height: 460 });
  });

  test('R5-2B3 three successive drags yield strictly monotonic desktopSyncDeltaSeq values', async () => {
    bindSignedIn();
    const { storage } = memStorage();
    let serverDesktop = {
      owner_id: 'u1', desktop_id: 'primary', revision: REV(1), active_window_id: 'paper:front',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
      ],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    await P.syncPagesFromServer(storage);
    const s = desktopSession(storage);
    const commitT = s.commit as (st: Awaited<ReturnType<typeof s.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
    let cur = await s.restore(DESK);
    await commitT(cur, DESK, { appliedToken: 1 });

    const seqs: number[] = [];
    for (const nextX of [150, 220, 310]) {
      cur = { ...cur, frames: cur.frames.map((f) => (f.address === 'paper:front' ? { ...f, x: nextX } : f)) };
      await commitT(cur, DESK, { appliedToken: 1 });
      seqs.push(desktopSyncDeltaSeq());
      await P.syncPagesToServer(storage);
    }
    expect(seqs[0]).toBeGreaterThan(0);
    expect(seqs[1]).toBeGreaterThan(seqs[0]);
    expect(seqs[2]).toBeGreaterThan(seqs[1]);
  });

  test('R5-2B4 Web cookie offline cold-start drag with allowWebProbe=false on boot persists delta and pushes on recovery', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
    const ownerDigest = `web-cookie:${sha256('user:cookie-b4')}`;
    const { storage, files } = memStorage();
    let offline = true;
    let serverDesktop = {
      owner_id: 'cookie-b4', desktop_id: 'primary', revision: REV(1), active_window_id: 'paper:front',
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

    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      const path = new URL(String(u)).pathname;
      if (path === '/auth/session') {
        return new Response(JSON.stringify({ authenticated: true, user: { id: 'cookie-b4', email: 'b4@example.com' } }), { status: 200 });
      }
      if (path === '/api/compute/status') {
        return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-web-b4', current: true }] }), { status: 200 });
      }
      if (path === DESKTOP_STATE_PATH) {
        if (offline) return new Response('{"error":"down"}', { status: 503 });
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    try {
      const s = desktopSession(storage);
      const commitT = s.commit as (st: Awaited<ReturnType<typeof s.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
      // entry.txt boots with allowWebProbe=false.
      const boot = await s.restore(DESK, false);
      expect(boot.frames.find((f) => f.address === 'paper:front')?.x).toBe(100);
      await commitT(boot, DESK, { appliedToken: 1 });

      // Background pull resolves signedIn, then GET /api/desktop/state fails with 503.
      const failedPull = await P.syncPagesFromServer(storage, { allowWebProbe: true });
      expect(failedPull.ok).toBe(false);

      // User drags paper:front to x=333 offline.
      const dragged = { ...boot, frames: boot.frames.map((f) => (f.address === 'paper:front' ? { ...f, x: 333 } : f)) };
      await commitT(dragged, DESK, { appliedToken: 1 });
      await new Promise((r) => setTimeout(r, 20));
      expect(files.has(DELTA_FILE)).toBe(true);
      expect((await s.restore(DESK, false)).frames.find((f) => f.address === 'paper:front')?.x).toBe(333);

      // Network recovers -> pull auto-pushes x=333.
      offline = false;
      const recovered = await P.syncPagesFromServer(storage, { allowWebProbe: true });
      expect(recovered.ok).toBe(true);
      expect(serverDesktop.windows.find((w) => w.window_id === 'paper:front')?.geometry.x).toBe(333);
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('R5-2N1 signed-out geometry never uploads on focus-only after sign-in GET resolves before reload', async () => {
    const { storage } = memStorage();
    const puts: Array<{ windows: ServerWindowState[] }> = [];
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          puts.push(JSON.parse(String(init.body)));
          return new Response(JSON.stringify({ ok: true, revision: REV(2) }), { status: 200 });
        }
        return new Response(JSON.stringify({
          owner_id: 'u-n1', desktop_id: 'primary', revision: REV(1), active_window_id: 'paper:front',
          windows: [
            exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
            exactWin('paper:front', { x: 200, y: 100, width: 640, height: 480 }, 2),
          ],
        }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    bindSignedIn('choir_sk_test-r5-n1', 'comp-n1');
    await P.syncPagesFromServer(storage);

    // No restore() called on this session; commit signed-out frames with focus flipped to radio:.
    const signedOutFrames = {
      ...emptyDeskStage(),
      frames: [
        { address: 'radio:', x: 77, y: 40, w: 500, h: 400, z: 0 },
        { address: 'paper:front', x: 50, y: 50, w: 320, h: 240, z: 1 },
      ],
      focus: 'radio:',
    };
    const s = desktopSession(storage);
    await s.commit(signedOutFrames, DESK);
    await P.syncPagesToServer(storage);
    expect(puts).toHaveLength(0);
  });

  test('R5-2N2 early tap during /auth/session + initial GET survives while untagged file entries are discarded', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
    const { storage, files } = memStorage();
    files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
      pages: [
        { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
        { address: 'settings:root', title: 'Untagged Old', opener: 'radio:', pinned: false },
      ],
      recency: ['settings:root', 'radio:'],
    })));
    let serverDesktop = {
      owner_id: 'cookie-n2', desktop_id: 'primary', revision: REV(1), active_window_id: 'paper:front',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 120, y: 80, width: 640, height: 480 }, 2),
      ],
    };
    let releaseSession!: () => void;
    let sessionStarted!: () => void;
    const sessionGate = new Promise<void>((r) => { releaseSession = r; });
    const startedSession = new Promise<void>((r) => { sessionStarted = r; });
    let holdSession = true;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      const path = new URL(String(u)).pathname;
      if (path === '/auth/session') {
        if (holdSession) {
          holdSession = false;
          sessionStarted();
          await sessionGate;
        }
        return new Response(JSON.stringify({ authenticated: true, user: { id: 'cookie-n2', email: 'n2@example.com' } }), { status: 200 });
      }
      if (path === '/api/compute/status') {
        return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-web-n2', current: true }] }), { status: 200 });
      }
      if (path === DESKTOP_STATE_PATH) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    try {
      await P.pagesView(storage);
      const pullP = P.syncPagesFromServer(storage, { allowWebProbe: true });
      await startedSession;
      await P.pagesOpen(storage, 'textures:', 'Textures');
      releaseSession();
      const synced = await pullP;
      expect(synced.ok).toBe(true);
      expect(synced.pages.rows.map((r) => r.address)).toContain('textures:');
      expect(synced.pages.rows.map((r) => r.address)).not.toContain('settings:root');
      await P.syncPagesToServer(storage, { allowWebProbe: true });
      expect(serverDesktop.windows.some((w) => w.window_id === 'textures:')).toBe(true);
      expect(serverDesktop.windows.some((w) => w.window_id === 'settings:root')).toBe(false);
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('R5-2N3 preOwner deep-link branch records open and trimmed close ops', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/pub/texture/deep-31', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
    const key = 'choir_sk_test-r5-n3';
    const ownerDigest = sha256(key);
    bindSignedIn(key, 'comp-n3');
    const { storage, files } = memStorage();
    const pagesSeed = [
      { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
      ...Array.from({ length: 30 }, (_, i) => ({
        address: `pub:/pub/texture/seed-${i + 1}`,
        title: `Seed ${i + 1}`,
        opener: 'radio:',
        pinned: false,
      })),
    ];
    files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest,
      pages: pagesSeed,
      recency: pagesSeed.slice().reverse().map((p) => p.address),
    })));
    let serverDesktop = {
      owner_id: 'u-n3', desktop_id: 'primary', revision: REV(1), active_window_id: 'radio:',
      windows: [SVELTE_WINDOW] as ServerWindowState[],
    };
    let getCount = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(3) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
        }
        getCount += 1;
        const body = JSON.stringify(serverDesktop);
        if (getCount === 1) {
          // Inject seed-1 after GET #1 so only an explicit close op can keep it out on PUT.
          serverDesktop = {
            ...serverDesktop,
            revision: REV(2),
            windows: [
              SVELTE_WINDOW,
              exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
              exactWin('pub:/pub/texture/seed-1', { x: 40, y: 40, width: 500, height: 400 }, 2),
            ],
          };
        }
        return new Response(body, { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    try {
      const synced = await P.syncPagesFromServer(storage, { allowWebProbe: true });
      expect(synced.ok).toBe(true);
      expect(synced.pages.rows.map((r) => r.address)).toContain('pub:/pub/texture/deep-31');
      expect(synced.pages.rows.length).toBeLessThanOrEqual(P.LIMIT + 1);
      await P.syncPagesToServer(storage, { allowWebProbe: true });
      const ids = serverDesktop.windows.filter((w) => w.app_context?.exact_v === 1).map((w) => w.window_id);
      expect(ids).toContain('pub:/pub/texture/deep-31');
      expect(ids).not.toContain('pub:/pub/texture/seed-1');
      expect(ids.length).toBeLessThanOrEqual(P.LIMIT + 1);
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('R5-NBs fail-closed owner_id, 30-page cap in mergeDeltaOntoRemote, and concurrent mid-PUT delta drain', async () => {
    // NB #1: expectedOwnerId known + remote owner_id empty => fail closed.
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
    const { storage } = memStorage();
    globalThis.fetch = (async (u: string) => {
      const path = new URL(String(u)).pathname;
      if (path === '/auth/session') {
        return new Response(JSON.stringify({ authenticated: true, user: { id: 'u-nb1', email: 'nb1@example.com' } }), { status: 200 });
      }
      if (path === '/api/compute/status') {
        return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-nb1', current: true }] }), { status: 200 });
      }
      if (path === DESKTOP_STATE_PATH) {
        return new Response(JSON.stringify({
          owner_id: '', desktop_id: 'primary', revision: REV(1), active_window_id: 'radio:',
          windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)],
        }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;
    try {
      const pulled = await P.syncPagesFromServer(storage, { allowWebProbe: true });
      expect(pulled.ok).toBe(false);
    } finally {
      host.choirWeb = prevWeb;
    }

    // NB #4: mergeDeltaOntoRemote caps merged Exact unpinned pages at LIMIT (30) + radio:.
    const remote28 = parseServerDesktopState({
      owner_id: 'u-nb4',
      active_window_id: 'pub:/pub/texture/r-28',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        ...Array.from({ length: 28 }, (_, i) => exactWin(`pub:/pub/texture/r-${i + 1}`, { x: 100, y: 80, width: 600, height: 460 }, i + 2)),
      ],
    });
    const opened6 = new Map(Array.from({ length: 6 }, (_, i) => [
      `pub:/pub/texture/n-${i + 1}`,
      { address: `pub:/pub/texture/n-${i + 1}`, kind: 'reader', title: `New ${i + 1}`, opener: 'radio:', pinned: false },
    ]));
    const mergedCap = mergeDeltaOntoRemote(remote28, {
      ownerDigest: 'd-nb4',
      opened: opened6,
      closed: new Set(),
      pinned: new Map(),
      focused: 'pub:/pub/texture/n-6',
      frameOps: new Map(),
      stageFocus: null,
      dirty: true,
      seq: 1,
    } as never);
    const mergedIds = mergedCap.windows.map((w) => w.window_id);
    expect(mergedIds.length).toBeLessThanOrEqual(P.LIMIT + 1);
    expect(mergedIds).toContain('radio:');
    expect(mergedIds).toContain('pub:/pub/texture/n-6');
    expect(mergedIds).not.toContain('pub:/pub/texture/r-1');

    // NB #5: concurrent edit during in-flight PUT drains ONLY the new delta (never replays applying.frameOps).
    resetDesktopSyncForTest();
    P.forget();
    bindSignedIn('choir_sk_test-r5-nb5', 'comp-nb5');
    const st5 = memStorage();
    let putCount = 0;
    let releasePut1!: () => void;
    let put1Started!: () => void;
    const put1Gate = new Promise<void>((r) => { releasePut1 = r; });
    const put1Ready = new Promise<void>((r) => { put1Started = r; });
    let serverDesktop = {
      owner_id: 'u-nb5', desktop_id: 'primary', revision: REV(1), active_window_id: 'radio:',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
        exactWin('textures:', { x: 140, y: 90, width: 560, height: 420 }, 3),
      ],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          putCount++;
          const body = JSON.parse(String(init.body));
          if (putCount === 1) {
            put1Started();
            await put1Gate;
            serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
            // Device B moves paper:front to x=777 right after PUT #1 lands (before PUT #2 GET).
            serverDesktop = {
              ...serverDesktop,
              revision: REV(3),
              windows: serverDesktop.windows.map((w) => (w.window_id === 'paper:front' ? { ...w, geometry: { ...w.geometry, x: 777 } } : w)),
            };
            return new Response(JSON.stringify({ ok: true, revision: REV(2) }), { status: 200 });
          }
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(4) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    await P.syncPagesFromServer(st5.storage);
    const s5 = desktopSession(st5.storage);
    const commit5 = s5.commit as (st: Awaited<ReturnType<typeof s5.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
    const boot5 = await s5.restore(DESK);
    await commit5(boot5, DESK, { appliedToken: 1 });
    const moveA = { ...boot5, frames: boot5.frames.map((f) => (f.address === 'paper:front' ? { ...f, x: 300 } : f)) };
    await commit5(moveA, DESK, { appliedToken: 1 });
    const pushP = P.syncPagesToServer(st5.storage);
    await put1Ready;

    // Concurrent edit to window B while PUT #1 is in flight.
    const moveB = { ...moveA, frames: moveA.frames.map((f) => (f.address === 'textures:' ? { ...f, x: 400 } : f)) };
    await commit5(moveB, DESK, { appliedToken: 1 });
    releasePut1();
    await pushP;

    expect(putCount).toBe(2);
    expect(serverDesktop.windows.find((w) => w.window_id === 'textures:')?.geometry.x).toBe(400);
    expect(serverDesktop.windows.find((w) => w.window_id === 'paper:front')?.geometry.x).toBe(777);
  });
});

describe('Round 6 blockers and NBs', () => {
  test('R6-2B1 signed-out taps with no active pull are never uploaded after cross-tab sign-in', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
    const { storage } = memStorage();
    let puts = 0;
    let serverDesktop = {
      owner_id: 'cookie-r6-2b1', desktop_id: 'primary', revision: REV(1), active_window_id: 'paper:front',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 120, y: 80, width: 640, height: 480 }, 2),
      ],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      const path = new URL(String(u)).pathname;
      if (path === '/auth/session') {
        return new Response(JSON.stringify({ authenticated: true, user: { id: 'cookie-r6-2b1', email: 'r6@example.com' } }), { status: 200 });
      }
      if (path === '/api/compute/status') {
        return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-r6-2b1', current: true }] }), { status: 200 });
      }
      if (path === DESKTOP_STATE_PATH) {
        if (init?.method === 'PUT') {
          puts += 1;
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    try {
      await P.pagesView(storage);
      await P.pagesOpen(storage, 'pub:/pub/texture/signed-out-private', 'Private');
      // Cross-tab sign-in: NO markAccountTransition() called in this tab.
      const synced = await P.syncPagesFromServer(storage, { allowWebProbe: true });
      await P.syncPagesToServer(storage, { allowWebProbe: true });
      expect(puts).toBe(0);
      expect(synced.pages.rows.map((r) => r.address)).not.toContain('pub:/pub/texture/signed-out-private');
      expect(serverDesktop.windows.some((w) => w.window_id === 'pub:/pub/texture/signed-out-private')).toBe(false);
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('R6-1B1 cold restart restore(DESK, false) hydrates same-owner delta without removing foreign delta files', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const ownerDigest = `web-cookie:${sha256('user:cookie-r6-1b1')}`;
    const { storage, files } = memStorage();
    files.set(DESK_FRAMES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest,
      frames: [
        { address: 'radio:', x: 12, y: 12, w: 500, h: 400, z: 0 },
        { address: 'paper:front', x: 100, y: 80, w: 600, h: 460, z: 1 },
      ],
      focus: 'paper:front',
    })));
    files.set(DELTA_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest,
      opened: [],
      closed: [],
      pinned: [],
      focused: '',
      frameOps: [['paper:front', { x: 333, y: 80, w: 600, h: 460, mode: 'normal' }]],
      stageFocus: null,
      seq: 1,
    })));

    resetDesktopSyncForTest();
    const restored = await desktopSession(storage).restore(DESK, false);
    expect(restored.frames.find((f) => f.address === 'paper:front')?.x).toBe(333);

    // Foreign delta file must NOT be deleted by unauthenticated local restore(DESK, false).
    resetDesktopSyncForTest();
    files.set(DELTA_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: `web-cookie:${sha256('user:someone-else')}`,
      opened: [{ address: 'pub:/pub/texture/foreign', kind: 'reader', title: 'Foreign', opener: 'radio:', pinned: false }],
      closed: [],
      pinned: [],
      focused: '',
      frameOps: [],
      stageFocus: null,
      seq: 1,
    })));
    const withForeign = await desktopSession(storage).restore(DESK, false);
    expect(withForeign.frames.find((f) => f.address === 'paper:front')?.x).toBe(100);
    expect(files.has(DELTA_FILE)).toBe(true);
  });

  test('R6-2B2 offline drag during /auth/session 503 persists, survives reload, pushes on recovery, and wipes on User B', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
    const ownerA = `web-cookie:${sha256('user:cookie-r6-b2-a')}`;
    const { storage, files } = memStorage();
    files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: ownerA,
      pages: [
        { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
        { address: 'paper:front', title: 'Paper', opener: 'radio:', pinned: false },
      ],
      recency: ['paper:front', 'radio:'],
    })));
    files.set(DESK_FRAMES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: ownerA,
      frames: [
        { address: 'radio:', x: 12, y: 12, w: 500, h: 400, z: 0 },
        { address: 'paper:front', x: 100, y: 80, w: 600, h: 460, z: 1 },
      ],
      focus: 'paper:front',
    })));

    let authStatus = 503;
    let activeUser = 'cookie-r6-b2-a';
    let serverDesktop = {
      owner_id: 'cookie-r6-b2-a', desktop_id: 'primary', revision: REV(1), active_window_id: 'paper:front',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
      ],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      const path = new URL(String(u)).pathname;
      if (path === '/auth/session') {
        if (authStatus !== 200) return new Response('{"error":"down"}', { status: authStatus });
        return new Response(JSON.stringify({ authenticated: true, user: { id: activeUser, email: `${activeUser}@example.com` } }), { status: 200 });
      }
      if (path === '/api/compute/status') {
        return new Response(JSON.stringify({ computers: [{ computer_id: `comp-${activeUser}`, current: true }] }), { status: 200 });
      }
      if (path === DESKTOP_STATE_PATH) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
        }
        return new Response(JSON.stringify({ ...serverDesktop, owner_id: activeUser }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    try {
      const s = desktopSession(storage);
      const commitT = s.commit as (st: Awaited<ReturnType<typeof s.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
      const boot = await s.restore(DESK, false);
      expect(boot.frames.find((f) => f.address === 'paper:front')?.x).toBe(100);
      await commitT(boot, DESK, { appliedToken: 1 });
      await P.syncPagesFromServer(storage, { allowWebProbe: true });

      const dragged = { ...boot, frames: boot.frames.map((f) => (f.address === 'paper:front' ? { ...f, x: 333 } : f)) };
      expect(await commitT(dragged, DESK, { appliedToken: 1 })).toBe(true);
      await new Promise((r) => setTimeout(r, 20));
      const diskDesk = JSON.parse(new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!));
      expect(diskDesk.frames.find((f: { address: string }) => f.address === 'paper:front')?.x).toBe(333);
      const diskDelta = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
      expect(diskDelta.ownerDigest).toBe(ownerA);
      expect(diskDelta.frameOps[0]?.[1]?.x).toBe(333);

      // Cold reload offline preserves x=333.
      P.forget();
      resetDesktopSyncForTest();
      expect((await desktopSession(storage).restore(DESK, false)).frames.find((f) => f.address === 'paper:front')?.x).toBe(333);

      // Later /auth/session 200 + GET (server x=100) keeps and pushes x=333.
      authStatus = 200;
      const recovered = await P.syncPagesFromServer(storage, { allowWebProbe: true });
      expect(recovered.ok).toBe(true);
      expect(serverDesktop.windows.find((w) => w.window_id === 'paper:front')?.geometry.x).toBe(333);

      // Cross-account switch: User A drags offline to x=444, then User B signs in -> A's delta/frames wiped.
      P.forget();
      resetDesktopSyncForTest();
      resetSeam();
      authStatus = 503;
      const sA2 = desktopSession(storage);
      const commitA2 = sA2.commit as (st: Awaited<ReturnType<typeof sA2.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
      const bootA2 = await sA2.restore(DESK, false);
      await commitA2(bootA2, DESK, { appliedToken: 1 });
      await commitA2({ ...bootA2, frames: bootA2.frames.map((f) => (f.address === 'paper:front' ? { ...f, x: 444 } : f)) }, DESK, { appliedToken: 1 });
      await new Promise((r) => setTimeout(r, 20));
      expect(files.has(DELTA_FILE)).toBe(true);

      authStatus = 200;
      activeUser = 'cookie-r6-b2-b';
      let putsB = 0;
      serverDesktop = {
        owner_id: 'cookie-r6-b2-b', desktop_id: 'primary', revision: REV(1), active_window_id: 'radio:',
        windows: [SVELTE_WINDOW],
      };
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        const path = new URL(String(u)).pathname;
        if (path === '/auth/session') {
          return new Response(JSON.stringify({ authenticated: true, user: { id: 'cookie-r6-b2-b', email: 'b@example.com' } }), { status: 200 });
        }
        if (path === '/api/compute/status') {
          return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-cookie-r6-b2-b', current: true }] }), { status: 200 });
        }
        if (path === DESKTOP_STATE_PATH) {
          if (init?.method === 'PUT') { putsB += 1; return new Response(JSON.stringify({ ok: true, revision: REV(2) }), { status: 200 }); }
          return new Response(JSON.stringify(serverDesktop), { status: 200 });
        }
        return new Response('{}', { status: 404 });
      }) as never;

      await P.syncPagesFromServer(storage, { allowWebProbe: true });
      await P.syncPagesToServer(storage, { allowWebProbe: true });
      expect(putsB).toBe(0);
      expect(files.has(DELTA_FILE)).toBe(false);
      expect(files.has(DESK_FRAMES_FILE)).toBe(false);
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('R6-1B2 saveDesktopCache enforces expectedWipeEpoch and stale saveDeskFrames cannot unlink newer saveDesktopCache', async () => {
    const { currentDeskWipeEpoch, wipeDeskFrames } = await import('./desk-layout.ts');
    const { storage, files } = memStorage();
    let releaseFirst!: () => void;
    let firstStarted!: () => void;
    const gate = new Promise<void>((r) => { releaseFirst = r; });
    const started = new Promise<void>((r) => { firstStarted = r; });
    let hold = true;
    const wrapped = {
      fs: {
        readFile: storage.fs.readFile,
        rm: storage.fs.rm,
        stat: storage.fs.stat,
        atomicWriteFile: async (p: string, d: Uint8Array) => {
          if (p === DESK_FRAMES_FILE && hold) {
            hold = false;
            firstStarted();
            await gate;
          }
          await storage.fs.atomicWriteFile(p, d);
        },
      },
    } as never;

    const ep1 = currentDeskWipeEpoch();
    const cacheP = (saveDesktopCache as (...args: unknown[]) => Promise<boolean>)(
      wrapped, 0, [{ address: 'radio:', x: 10, y: 10, w: 500, h: 400, z: 0 }], 'radio:', [], '', [], 'd1', ep1,
    );
    await started;
    const wipeP = wipeDeskFrames(wrapped);
    releaseFirst();
    const [cacheOk] = await Promise.all([cacheP, wipeP]);
    expect(cacheOk).toBe(false);
    expect(files.has(DESK_FRAMES_FILE)).toBe(false);

    // Part (b): slow saveDeskFrames must not unlink a newer saveDesktopCache after wipeDeskFrames bumps epoch.
    let releaseOld!: () => void;
    let oldStarted!: () => void;
    const oldGate = new Promise<void>((r) => { releaseOld = r; });
    const oldReady = new Promise<void>((r) => { oldStarted = r; });
    let holdOld = true;
    const wrapped2 = {
      fs: {
        readFile: storage.fs.readFile,
        rm: storage.fs.rm,
        stat: storage.fs.stat,
        atomicWriteFile: async (p: string, d: Uint8Array) => {
          if (p === DESK_FRAMES_FILE && holdOld) {
            holdOld = false;
            oldStarted();
            await oldGate;
          }
          await storage.fs.atomicWriteFile(p, d);
        },
      },
    } as never;
    const oldEp = currentDeskWipeEpoch();
    const oldSave = saveDeskFrames(wrapped2, [{ address: 'radio:', x: 77, y: 77, w: 500, h: 400, z: 0 }], DESK, 'radio:', { expectedWipeEpoch: oldEp });
    await oldReady;
    const wipeP2 = wipeDeskFrames(wrapped2);
    const newerEp = currentDeskWipeEpoch();
    const newerCache = (saveDesktopCache as (...args: unknown[]) => Promise<boolean>)(
      wrapped2, 0, [{ address: 'paper:front', x: 120, y: 80, w: 600, h: 460, z: 0 }], 'paper:front', [], '', [], 'd2', newerEp,
    );
    releaseOld();
    const [oldOk, , newerOk] = await Promise.all([oldSave, wipeP2, newerCache]);
    expect(oldOk).toBe(false);
    expect(newerOk).toBe(true);
    expect(files.has(DESK_FRAMES_FILE)).toBe(true);
    const kept = JSON.parse(new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!));
    expect(kept.ownerDigest).toBe('d2');
    expect(kept.frames[0]?.address).toBe('paper:front');
  });

  test('R6-NB1 stableJson key sorting prevents false syncEpoch reload on Go-sorted app_context keys', async () => {
    bindSignedIn('choir_sk_test-r6-nb1', 'comp-nb1');
    const { storage } = memStorage();
    let serverDesktop = {
      owner_id: 'u-r6-nb1', desktop_id: 'primary', revision: REV(1), active_window_id: 'paper:front',
      windows: [{
        window_id: 'paper:front',
        app_id: 'paper',
        title: 'Paper',
        geometry: { x: 100, y: 80, width: 600, height: 460 },
        mode: 'normal' as const,
        z_index: 1,
        app_context: { exact_v: 1, z_key: 1, a_key: 2, address: 'paper:front', opener: '', pinned: false, has_geometry: true },
      }],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          // Re-order app_context keys alphabetically like Go's encoding/json.
          const sortedWindows = body.windows.map((w: ServerWindowState) => ({
            ...w,
            app_context: w.app_context
              ? Object.fromEntries(Object.keys(w.app_context).sort().map((k) => [k, w.app_context![k]]))
              : undefined,
          }));
          serverDesktop = { ...serverDesktop, windows: sortedWindows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    await P.syncPagesFromServer(storage);
    await P.pagesPin(storage, 'paper:front');
    await P.syncPagesToServer(storage);
    const epochAfterPush = desktopSyncEpoch();
    await pullDesktopState(storage, { force: true });
    expect(desktopSyncEpoch()).toBe(epochAfterPush);
  });

  test('R6-NB3 oversized local cache and delta files do not wedge pullDesktopState', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    bindSignedIn('choir_sk_test-r6-nb3', 'comp-nb3');
    const { storage, files } = memStorage();
    files.set(DESK_FRAMES_FILE, new Uint8Array(20 * 1024).fill(65));
    files.set(DELTA_FILE, new Uint8Array(40 * 1024).fill(66));
    globalThis.fetch = (async (u: string) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        return new Response(JSON.stringify({
          owner_id: 'u-nb3', desktop_id: 'primary', revision: REV(1), active_window_id: 'radio:',
          windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)],
        }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    const pulled = await pullDesktopState(storage, { force: true });
    expect(pulled?.remote.hasExact).toBe(true);
    expect(files.has(DELTA_FILE)).toBe(false);
    expect((files.get(DESK_FRAMES_FILE)?.byteLength ?? 999999)).toBeLessThan(16 * 1024);
  });

  test('R6-NB4 restore(DESK, false) never invokes pullDesktopState or network fetch', async () => {
    bindSignedIn('choir_sk_test-r6-nb4', 'comp-nb4');
    const { storage } = memStorage();
    let fetches = 0;
    globalThis.fetch = (async () => { fetches += 1; return new Response('{}', { status: 200 }); }) as never;
    const restored = await desktopSession(storage).restore(DESK, false);
    expect(fetches).toBe(0);
    expect(restored.frames).toEqual([]);
  });
});

describe('Round 7 blockers and NBs', () => {
  test('R7-1B1 stale write + bumpDeskWipeEpoch() + failed newer write leaves no stale file', async () => {
    const { bumpDeskWipeEpoch, currentDeskWipeEpoch } = await import('./desk-layout.ts');
    const { storage, files } = memStorage();
    // Seed an initial committed file at epoch 0 so Round-6 lastCommittedDesk bug triggers.
    expect(await saveDeskFrames(storage, [{ address: 'radio:', x: 20, y: 20, w: 500, h: 400, z: 0 }], DESK, 'radio:')).toBe(true);
    let releaseStale!: () => void;
    let staleStarted!: () => void;
    const staleGate = new Promise<void>((r) => { releaseStale = r; });
    const staleReady = new Promise<void>((r) => { staleStarted = r; });
    let writeNum = 0;
    const wrapped = {
      fs: {
        readFile: storage.fs.readFile,
        rm: storage.fs.rm,
        stat: storage.fs.stat,
        atomicWriteFile: async (p: string, d: Uint8Array) => {
          if (p === DESK_FRAMES_FILE) {
            writeNum += 1;
            if (writeNum === 1) {
              staleStarted();
              await staleGate;
              await storage.fs.atomicWriteFile(p, d);
              return;
            }
            if (writeNum === 2) {
              throw new Error('ENOSPC');
            }
          }
          await storage.fs.atomicWriteFile(p, d);
        },
      },
    } as never;

    const ep0 = currentDeskWipeEpoch();
    const staleP = saveDeskFrames(wrapped, [{ address: 'radio:', x: 77, y: 77, w: 500, h: 400, z: 0 }], DESK, 'radio:', { expectedWipeEpoch: ep0 });
    await staleReady;
    bumpDeskWipeEpoch();
    const ep1 = currentDeskWipeEpoch();
    const newerP = (saveDesktopCache as (...args: unknown[]) => Promise<boolean>)(
      wrapped, 0, [{ address: 'paper:front', x: 120, y: 80, w: 600, h: 460, z: 0 }], 'paper:front', [], '', [], 'd2', ep1,
    );
    releaseStale();
    expect(await Promise.all([staleP, newerP])).toEqual([false, false]);
    expect(files.has(DESK_FRAMES_FILE)).toBe(false);
  });

  test('R7-1B2 wipeDeskFrames() during in-flight write never resurrects wiped bytes', async () => {
    const { currentDeskWipeEpoch, wipeDeskFrames } = await import('./desk-layout.ts');
    const { storage, files } = memStorage();
    let removals = 0;
    let releaseWrite!: () => void;
    let writeStarted!: () => void;
    const gate = new Promise<void>((r) => { releaseWrite = r; });
    const ready = new Promise<void>((r) => { writeStarted = r; });
    const wrapped = {
      fs: {
        readFile: storage.fs.readFile,
        rm: async (p: string) => { removals++; await storage.fs.rm(p); },
        stat: storage.fs.stat,
        atomicWriteFile: async (p: string, d: Uint8Array) => {
          if (p === DESK_FRAMES_FILE) {
            writeStarted();
            await gate;
          }
          await storage.fs.atomicWriteFile(p, d);
        },
      },
    } as never;

    const ep0 = currentDeskWipeEpoch();
    const writeP = saveDeskFrames(wrapped, [{ address: 'radio:', x: 99, y: 40, w: 500, h: 400, z: 0 }], DESK, 'radio:', { expectedWipeEpoch: ep0 });
    await ready;
    const wipeP = wipeDeskFrames(wrapped);
    expect(currentDeskWipeEpoch()).toBe(ep0 + 1);
    releaseWrite();
    const [saved] = await Promise.all([writeP, wipeP]);
    expect(saved).toBe(false);
    expect(removals).toBe(1);
    expect(files.has(DESK_FRAMES_FILE)).toBe(false);
  });

  test('R7-1B3 unfenced write starting before wipe never survives or stamps post-wipe epoch', async () => {
    const { currentDeskWipeEpoch, wipeDeskFrames } = await import('./desk-layout.ts');
    const { storage, files } = memStorage();
    let releaseWrite!: () => void;
    let writeStarted!: () => void;
    const gate = new Promise<void>((r) => { releaseWrite = r; });
    const ready = new Promise<void>((r) => { writeStarted = r; });
    const wrapped = {
      fs: {
        readFile: storage.fs.readFile,
        rm: storage.fs.rm,
        stat: storage.fs.stat,
        atomicWriteFile: async (p: string, d: Uint8Array) => {
          if (p === DESK_FRAMES_FILE) {
            writeStarted();
            await gate;
          }
          await storage.fs.atomicWriteFile(p, d);
        },
      },
    } as never;

    const ep0 = currentDeskWipeEpoch();
    const unfencedP = saveDeskFrames(wrapped, [{ address: 'radio:', x: 88, y: 55, w: 500, h: 400, z: 0 }], DESK, 'radio:');
    await ready;
    const wipeP = wipeDeskFrames(wrapped);
    expect(currentDeskWipeEpoch()).toBe(ep0 + 1);
    releaseWrite();
    const [saved] = await Promise.all([unfencedP, wipeP]);
    expect(saved).toBe(false);
    expect(files.has(DESK_FRAMES_FILE)).toBe(false);
  });

  test('R7-2N3 wasUnverified bumps deskWipeEpoch even when DESK_FRAMES_FILE is absent', async () => {
    const { currentDeskWipeEpoch } = await import('./desk-layout.ts');
    bindSignedIn('choir_sk_test-r7-2n3', 'comp-r7-2n3');
    const { storage, files } = memStorage();
    expect(files.has(DESK_FRAMES_FILE)).toBe(false);
    let releaseWrite!: () => void;
    let writeStarted!: () => void;
    const gate = new Promise<void>((r) => { releaseWrite = r; });
    const ready = new Promise<void>((r) => { writeStarted = r; });
    const wrapped = {
      fs: {
        readFile: storage.fs.readFile,
        rm: storage.fs.rm,
        stat: storage.fs.stat,
        atomicWriteFile: async (p: string, d: Uint8Array) => {
          if (p === DESK_FRAMES_FILE) {
            writeStarted();
            await gate;
          }
          await storage.fs.atomicWriteFile(p, d);
        },
      },
    } as never;
    globalThis.fetch = (async (u: string) => {
      if (String(u).endsWith(DESKTOP_STATE_PATH)) {
        return new Response(JSON.stringify({
          owner_id: 'u-r7-2n3', desktop_id: 'primary', revision: REV(1), active_window_id: '', windows: [SVELTE_WINDOW],
        }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    const ep0 = currentDeskWipeEpoch();
    const preGetWrite = saveDeskFrames(wrapped, [{ address: 'radio:', x: 77, y: 77, w: 500, h: 400, z: 0 }], DESK, 'radio:');
    await ready;
    const pulled = await pullDesktopState(wrapped, { force: true });
    expect(pulled?.remote.hasExact).toBe(false);
    expect(currentDeskWipeEpoch()).toBeGreaterThan(ep0);
    releaseWrite();
    expect(await preGetWrite).toBe(false);
    expect(files.has(DESK_FRAMES_FILE)).toBe(false);
  });

  test('R7-2B1 owner-tagged preBindOps preserve early and offline signed-in taps and respect N4 ordering', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };

    const makeCookieFetch = (
      userId: string,
      getStatus: () => number,
      getDesktop: () => { owner_id: string; desktop_id: string; active_window_id: string; windows: ServerWindowState[] },
      setDesktop: (w: ServerWindowState[], a: string) => void,
      onPut?: () => void,
    ) => {
      let rev = 1;
      return (async (u: string, init?: RequestInit) => {
      const path = new URL(String(u)).pathname;
      if (path === '/auth/session') {
        const st = getStatus();
        if (st !== 200) return new Response('{"error":"down"}', { status: st });
        return new Response(JSON.stringify({ authenticated: true, user: { id: userId, email: `${userId}@example.com` } }), { status: 200 });
      }
      if (path === '/api/compute/status') {
        return new Response(JSON.stringify({ computers: [{ computer_id: `comp-${userId}`, current: true }] }), { status: 200 });
      }
      if (path === DESKTOP_STATE_PATH) {
        if (init?.method === 'PUT') {
          onPut?.();
          const body = JSON.parse(String(init.body));
          setDesktop(body.windows, body.active_window_id);
          rev += 1;
          return new Response(JSON.stringify({ ok: true, revision: REV(rev) }), { status: 200 });
        }
        return new Response(JSON.stringify({ ...getDesktop(), revision: REV(rev) }), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;
    };

    try {
      // X1: tagged PAGES_FILE -> pagesView -> pagesOpen('early') before pull starts -> pull + push keeps and uploads early.
      const ownerA = `web-cookie:${sha256('user:cookie-r7-x1')}`;
      const stX1 = memStorage();
      stX1.files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
        ownerDigest: ownerA,
        pages: [
          { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
          { address: 'paper:front', title: 'Paper', opener: 'radio:', pinned: false },
        ],
        recency: ['paper:front', 'radio:'],
      })));
      let deskX1 = {
        owner_id: 'cookie-r7-x1', desktop_id: 'primary', active_window_id: 'paper:front',
        windows: [
          exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
          exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
        ],
      };
      globalThis.fetch = makeCookieFetch('cookie-r7-x1', () => 200, () => deskX1, (w, a) => { deskX1 = { ...deskX1, windows: w, active_window_id: a }; });

      await P.pagesView(stX1.storage);
      await P.pagesOpen(stX1.storage, 'pub:/pub/texture/early', 'Early');
      const syncedX1 = await P.syncPagesFromServer(stX1.storage, { allowWebProbe: true });
      expect(syncedX1.ok).toBe(true);
      expect(syncedX1.pages.rows.map((r) => r.address)).toContain('pub:/pub/texture/early');
      await P.syncPagesToServer(stX1.storage, { allowWebProbe: true });
      expect(deskX1.windows.some((w) => w.window_id === 'pub:/pub/texture/early')).toBe(true);

      // Foreign User B signing in instead drops User A's tagged early tap with 0 PUTs.
      P.forget();
      resetDesktopSyncForTest();
      resetSeam();
      const stX1B = memStorage();
      stX1B.files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
        ownerDigest: ownerA,
        pages: [
          { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
          { address: 'paper:front', title: 'Paper', opener: 'radio:', pinned: false },
        ],
        recency: ['paper:front', 'radio:'],
      })));
      let putsB = 0;
      let deskB = {
        owner_id: 'cookie-r7-x1-b', desktop_id: 'primary', active_window_id: 'radio:',
        windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)],
      };
      globalThis.fetch = makeCookieFetch('cookie-r7-x1-b', () => 200, () => deskB, (w, a) => { deskB = { ...deskB, windows: w, active_window_id: a }; }, () => { putsB += 1; });
      await P.pagesView(stX1B.storage);
      await P.pagesOpen(stX1B.storage, 'pub:/pub/texture/early', 'Early');
      const syncedB = await P.syncPagesFromServer(stX1B.storage, { allowWebProbe: true });
      await P.syncPagesToServer(stX1B.storage, { allowWebProbe: true });
      expect(putsB).toBe(0);
      expect(syncedB.pages.rows.map((r) => r.address)).not.toContain('pub:/pub/texture/early');
      expect(deskB.windows.some((w) => w.window_id === 'pub:/pub/texture/early')).toBe(false);

      // X2: /auth/session 503 cold start on tagged cache -> open + close -> retry while still 503 -> recover -> both changes kept.
      P.forget();
      resetDesktopSyncForTest();
      resetSeam();
      const ownerX2 = `web-cookie:${sha256('user:cookie-r7-x2')}`;
      const stX2 = memStorage();
      stX2.files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
        ownerDigest: ownerX2,
        pages: [
          { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
          { address: 'paper:front', title: 'Paper', opener: 'radio:', pinned: false },
        ],
        recency: ['paper:front', 'radio:'],
      })));
      let authStatusX2 = 503;
      let deskX2 = {
        owner_id: 'cookie-r7-x2', desktop_id: 'primary', active_window_id: 'paper:front',
        windows: [
          exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
          exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
        ],
      };
      globalThis.fetch = makeCookieFetch('cookie-r7-x2', () => authStatusX2, () => deskX2, (w, a) => { deskX2 = { ...deskX2, windows: w, active_window_id: a }; });
      expect((await P.syncPagesFromServer(stX2.storage, { allowWebProbe: true })).ok).toBe(false);
      await P.pagesOpen(stX2.storage, 'pub:/pub/texture/offline-open', 'Offline Open');
      await P.pagesClose(stX2.storage, 'paper:front');
      expect((await P.syncPagesFromServer(stX2.storage, { allowWebProbe: true })).ok).toBe(false);
      authStatusX2 = 200;
      const recoveredX2 = await P.syncPagesFromServer(stX2.storage, { allowWebProbe: true });
      expect(recoveredX2.ok).toBe(true);
      await P.syncPagesToServer(stX2.storage, { allowWebProbe: true });
      expect(deskX2.windows.some((w) => w.window_id === 'pub:/pub/texture/offline-open')).toBe(true);
      expect(deskX2.windows.some((w) => w.window_id === 'paper:front')).toBe(false);

      // N4: failed hydration on pull #1 + newer close while bound -> pull #2 keeps newer close on top of older preBindOps open.
      P.forget();
      resetDesktopSyncForTest();
      resetSeam();
      const ownerN4 = `web-cookie:${sha256('user:cookie-r7-n4')}`;
      const stN4 = memStorage();
      stN4.files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
        ownerDigest: ownerN4,
        pages: [
          { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
          { address: 'paper:front', title: 'Paper', opener: 'radio:', pinned: false },
        ],
        recency: ['paper:front', 'radio:'],
      })));
      let refuseDelta = true;
      const wrappedN4 = {
        fs: {
          atomicWriteFile: stN4.storage.fs.atomicWriteFile,
          rm: stN4.storage.fs.rm,
          stat: stN4.storage.fs.stat,
          readFile: async (p: string) => {
            if (p === DELTA_FILE && refuseDelta) throw new Error('storage.readFile() called outside an answer: it was never run');
            return stN4.storage.fs.readFile(p);
          },
        },
      } as never;
      let deskN4 = {
        owner_id: 'cookie-r7-n4', desktop_id: 'primary', active_window_id: 'paper:front',
        windows: [
          exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
          exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
        ],
      };
      globalThis.fetch = makeCookieFetch('cookie-r7-n4', () => 200, () => deskN4, (w, a) => { deskN4 = { ...deskN4, windows: w, active_window_id: a }; });

      await P.pagesView(wrappedN4);
      await P.pagesOpen(wrappedN4, 'pub:/pub/texture/n4-story', 'N4 Story');
      // Pull #1 binds currentSessionDigest then fails on refused delta read before replayPreBindOps.
      expect((await P.syncPagesFromServer(wrappedN4, { allowWebProbe: true })).ok).toBe(false);
      // Newer close runs while currentSessionDigest is bound.
      await P.pagesClose(wrappedN4, 'pub:/pub/texture/n4-story');
      refuseDelta = false;
      const syncedN4 = await P.syncPagesFromServer(wrappedN4, { allowWebProbe: true });
      expect(syncedN4.ok).toBe(true);
      await P.syncPagesToServer(wrappedN4, { allowWebProbe: true });
      expect(deskN4.windows.some((w) => w.window_id === 'pub:/pub/texture/n4-story')).toBe(false);
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('R7-1B4 unverified offline drag never deletes or overwrites foreign, corrupt, or oversize DESK_SYNC_DELTA_FILE', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const ownerA = `web-cookie:${sha256('user:cookie-r7-1b4-a')}`;
    const ownerB = `web-cookie:${sha256('user:cookie-r7-1b4-b')}`;
    const { storage, files } = memStorage();
    files.set(DESK_FRAMES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: ownerA,
      frames: [
        { address: 'radio:', x: 12, y: 12, w: 500, h: 400, z: 0 },
        { address: 'paper:front', x: 100, y: 80, w: 600, h: 460, z: 1 },
      ],
      focus: 'paper:front',
    })));
    const foreignPayload = JSON.stringify({
      ownerDigest: ownerB,
      opened: [{ address: 'pub:/pub/texture/user-b-offline', kind: 'reader', title: 'User B', opener: 'radio:', pinned: false }],
      closed: [],
      pinned: [],
      focused: 'pub:/pub/texture/user-b-offline',
      frameOps: [],
      stageFocus: null,
      seq: 1,
    });
    files.set(DELTA_FILE, new TextEncoder().encode(foreignPayload));

    const s = desktopSession(storage);
    const commitT = s.commit as (st: Awaited<ReturnType<typeof s.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
    const boot = await s.restore(DESK, false);
    await commitT(boot, DESK, { appliedToken: 1 });
    await commitT({ ...boot, frames: boot.frames.map((f) => (f.address === 'paper:front' ? { ...f, x: 333 } : f)) }, DESK, { appliedToken: 1 });
    await new Promise((r) => setTimeout(r, 20));
    expect(files.has(DELTA_FILE)).toBe(true);
    const afterForeign = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
    expect(afterForeign.ownerDigest).toBe(ownerB);
    expect(afterForeign.opened.map((p: { address: string }) => p.address)).toEqual(['pub:/pub/texture/user-b-offline']);

    // Corrupt delta file must not be deleted or overwritten while unverified.
    resetDesktopSyncForTest();
    files.set(DELTA_FILE, new TextEncoder().encode('{not-json'));
    const s2 = desktopSession(storage);
    const commit2 = s2.commit as (st: Awaited<ReturnType<typeof s2.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
    const boot2 = await s2.restore(DESK, false);
    await commit2(boot2, DESK, { appliedToken: 1 });
    await commit2({ ...boot2, frames: boot2.frames.map((f) => (f.address === 'paper:front' ? { ...f, x: 355 } : f)) }, DESK, { appliedToken: 1 });
    await new Promise((r) => setTimeout(r, 20));
    expect(new TextDecoder().decode(files.get(DELTA_FILE)!)).toBe('{not-json');

    // Oversize delta file must not be deleted or overwritten while unverified.
    resetDesktopSyncForTest();
    const bigBytes = new Uint8Array(40 * 1024).fill(66);
    files.set(DELTA_FILE, bigBytes);
    const s3 = desktopSession(storage);
    const commit3 = s3.commit as (st: Awaited<ReturnType<typeof s3.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
    const boot3 = await s3.restore(DESK, false);
    await commit3(boot3, DESK, { appliedToken: 1 });
    await commit3({ ...boot3, frames: boot3.frames.map((f) => (f.address === 'paper:front' ? { ...f, x: 377 } : f)) }, DESK, { appliedToken: 1 });
    await new Promise((r) => setTimeout(r, 20));
    expect(files.get(DELTA_FILE)?.byteLength).toBe(40 * 1024);
  });

  test('R7-1B5 stale loadedOwnerDigest from Account A cannot write or leak when currentSessionDigest is Account B', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
    const ownerA = `web-cookie:${sha256('user:cookie-r7-1b5-a')}`;
    const { storage, files } = memStorage();
    files.set(DESK_FRAMES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: ownerA,
      frames: [
        { address: 'radio:', x: 12, y: 12, w: 500, h: 400, z: 0 },
        { address: 'paper:front', x: 100, y: 80, w: 600, h: 460, z: 1 },
      ],
      focus: 'paper:front',
    })));
    let releaseGetB!: () => void;
    let getBStarted!: () => void;
    const getBGate = new Promise<void>((r) => { releaseGetB = r; });
    const getBReady = new Promise<void>((r) => { getBStarted = r; });
    let holdGetB = true;
    let serverDesktopB = {
      owner_id: 'cookie-r7-1b5-b', desktop_id: 'primary', revision: REV(1), active_window_id: 'radio:',
      windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      const path = new URL(String(u)).pathname;
      if (path === '/auth/session') {
        return new Response(JSON.stringify({ authenticated: true, user: { id: 'cookie-r7-1b5-b', email: 'b@example.com' } }), { status: 200 });
      }
      if (path === '/api/compute/status') {
        return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-r7-1b5-b', current: true }] }), { status: 200 });
      }
      if (path === DESKTOP_STATE_PATH) {
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          serverDesktopB = { ...serverDesktopB, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktopB.revision }), { status: 200 });
        }
        if (holdGetB) {
          holdGetB = false;
          getBStarted();
          await getBGate;
        }
        return new Response(JSON.stringify(serverDesktopB), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    try {
      const sA = desktopSession(storage);
      const commitA = sA.commit as (st: Awaited<ReturnType<typeof sA.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
      const bootA = await sA.restore(DESK, false);
      await commitA(bootA, DESK, { appliedToken: 1 });

      // Account B starts pulling; GET is held so currentSessionDigest === ownerB and verifiedOwner === ''.
      const pullB = P.syncPagesFromServer(storage, { allowWebProbe: true });
      await getBReady;
      await P.pagesOpen(storage, 'textures:', 'Textures');

      const draggedA = { ...bootA, frames: bootA.frames.map((f) => (f.address === 'paper:front' ? { ...f, x: 444 } : f)) };
      expect(await commitA(draggedA, DESK, { appliedToken: 1 })).toBe(false);
      const diskBefore = JSON.parse(new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!));
      expect(diskBefore.frames.find((f: { address: string }) => f.address === 'paper:front')?.x).toBe(100);

      releaseGetB();
      const syncedB = await pullB;
      expect(syncedB.ok).toBe(true);
      await P.syncPagesToServer(storage, { allowWebProbe: true });
      expect(serverDesktopB.windows.some((w) => w.window_id === 'textures:')).toBe(true);
      expect(serverDesktopB.windows.some((w) => w.window_id === 'paper:front' && w.geometry.x === 444)).toBe(false);
      expect(serverDesktopB.windows.some((w) => w.window_id === 'paper:front')).toBe(false);
    } finally {
      host.choirWeb = prevWeb;
    }
  });
});

describe('Round 8 blockers: ownership, snapshot ordering, and deletion invariants', () => {
  test('R8-1 A-owned visible pages cannot enter B pending delta or auto-PUT while B GET is held (disposable persisted state)', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
    const ownerA = `web-cookie:${sha256('user:r8-a')}`;
    const ownerB = `web-cookie:${sha256('user:r8-b')}`;
    const { storage, files } = memStorage();
    files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: ownerA,
      pages: [
        { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
        { address: 'paper:front', title: 'Paper', opener: 'radio:', pinned: false },
        { address: 'textures:', title: 'Textures', opener: 'radio:', pinned: false },
      ],
      recency: ['textures:', 'paper:front', 'radio:'],
    })));

    let releaseGet!: () => void;
    let getStarted!: () => void;
    const getGate = new Promise<void>((r) => { releaseGet = r; });
    const started = new Promise<void>((r) => { getStarted = r; });
    let holdGet = true;
    let serverDesktop = {
      owner_id: 'r8-b', desktop_id: 'primary', revision: REV(1), active_window_id: 'textures:',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
        exactWin('textures:', { x: 140, y: 90, width: 560, height: 420 }, 3),
      ],
    };
    let puts = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      const path = new URL(String(u)).pathname;
      if (path === '/auth/session') {
        return new Response(JSON.stringify({ authenticated: true, user: { id: 'r8-b', email: 'r8-b@example.com' } }), { status: 200 });
      }
      if (path === '/api/compute/status') {
        return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-r8-b', current: true }] }), { status: 200 });
      }
      if (path === DESKTOP_STATE_PATH) {
        if (init?.method === 'PUT') {
          puts += 1;
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
          return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
        }
        if (holdGet) {
          holdGet = false;
          getStarted();
          await getGate;
        }
        return new Response(JSON.stringify(serverDesktop), { status: 200 });
      }
      return new Response('{}', { status: 404 });
    }) as never;

    try {
      const visible = await P.pagesView(storage);
      expect(visible.rows.map((r) => r.address)).toEqual(['radio:', 'textures:', 'paper:front']);
      const pullB = P.syncPagesFromServer(storage, { allowWebProbe: true });
      await started;

      // Account A's still-visible deck mutates while B's desktop GET is held.
      await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
      await P.pagesClose(storage, 'paper:front');
      await P.pagesFocus(storage, 'radio:');
      await P.pagesPin(storage, 'textures:');
      await new Promise((r) => setTimeout(r, 20));

      const rawDelta = files.get(DELTA_FILE);
      if (rawDelta) {
        const delta = JSON.parse(new TextDecoder().decode(rawDelta));
        expect(delta.ownerDigest).not.toBe(ownerB);
        expect(delta.opened.map((p: { address: string }) => p.address)).not.toContain('mailbox:inbox');
        expect(delta.closed).not.toContain('paper:front');
        expect(delta.pinned.some((pair: [string, boolean]) => pair[0] === 'textures:' && pair[1] === true)).toBe(false);
      }

      releaseGet();
      const syncedB = await pullB;
      expect(syncedB.ok).toBe(true);
      expect(puts).toBe(0);
      expect(syncedB.pages.rows.map((r) => r.address).sort()).toEqual(['paper:front', 'radio:', 'textures:']);
      expect(syncedB.pages.rows.find((r) => r.address === 'textures:')?.pinned).toBe(false);
      expect(serverDesktop.windows.map((w) => w.window_id).sort()).toEqual(['paper:front', 'radio:', 'textures:']);
      expect(serverDesktop.windows.find((w) => w.window_id === 'paper:front')?.app_context?.pinned).toBe(false);
      expect(files.has(DELTA_FILE)).toBe(false);
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('R8-1 valid early edits on B-owned and untagged fresh pages still survive during a held B GET', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
    const ownerB = `web-cookie:${sha256('user:r8-b')}`;
    try {
      for (const tagged of [true, false]) {
        if (!tagged) {
          P.forget();
          resetDesktopSyncForTest();
          resetSeam();
        }
        const { storage, files } = memStorage();
        if (tagged) {
          files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
            ownerDigest: ownerB,
            pages: [
              { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
              { address: 'paper:front', title: 'Paper', opener: 'radio:', pinned: false },
            ],
            recency: ['paper:front', 'radio:'],
          })));
        }
        let releaseGet!: () => void;
        let getStarted!: () => void;
        const getGate = new Promise<void>((r) => { releaseGet = r; });
        const started = new Promise<void>((r) => { getStarted = r; });
        let holdGet = true;
        let serverDesktop = {
          owner_id: 'r8-b', desktop_id: 'primary', revision: REV(1), active_window_id: 'paper:front',
          windows: [
            exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
            exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
          ],
        };
        let puts = 0;
        globalThis.fetch = (async (u: string, init?: RequestInit) => {
          const path = new URL(String(u)).pathname;
          if (path === '/auth/session') {
            return new Response(JSON.stringify({ authenticated: true, user: { id: 'r8-b', email: 'r8-b@example.com' } }), { status: 200 });
          }
          if (path === '/api/compute/status') {
            return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-r8-b', current: true }] }), { status: 200 });
          }
          if (path === DESKTOP_STATE_PATH) {
            if (init?.method === 'PUT') {
              puts += 1;
              const body = JSON.parse(String(init.body));
              serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
              return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
            }
            if (holdGet) {
              holdGet = false;
              getStarted();
              await getGate;
            }
            return new Response(JSON.stringify(serverDesktop), { status: 200 });
          }
          return new Response('{}', { status: 404 });
        }) as never;

        await P.pagesView(storage);
        const pullB = P.syncPagesFromServer(storage, { allowWebProbe: true });
        await started;
        await P.pagesOpen(storage, 'pub:/pub/texture/early-b', 'Early B');
        releaseGet();
        const synced = await pullB;
        expect(synced.ok).toBe(true);
        await P.syncPagesToServer(storage, { allowWebProbe: true });
        expect(puts).toBeGreaterThan(0);
        expect(synced.pages.rows.map((r) => r.address)).toContain('pub:/pub/texture/early-b');
        expect(serverDesktop.windows.some((w) => w.window_id === 'pub:/pub/texture/early-b')).toBe(true);
      }
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('R8-2 held forced GET S0 cannot overwrite newer GET+PUT S1 frames, pages, or files across reload', async () => {
    const key = 'choir_sk_test-r8-2';
    const digest = sha256(key);
    bindSignedIn(key, 'comp-r8-2');
    const { storage, files } = memStorage();
    let serverDesktop = {
      owner_id: 'u-r8-2', desktop_id: 'primary', revision: REV(1), active_window_id: 'paper:front',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
      ],
    };
    let releaseS0!: () => void;
    let s0Started!: () => void;
    const s0Gate = new Promise<void>((r) => { releaseS0 = r; });
    const started = new Promise<void>((r) => { s0Started = r; });
    let holdNextGet = true;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(3) };
        return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
      }
      if (holdNextGet) {
        holdNextGet = false;
        const captured = JSON.stringify(serverDesktop);
        s0Started();
        await s0Gate;
        return new Response(captured, { status: 200 });
      }
      return new Response(JSON.stringify(serverDesktop), { status: 200 });
    }) as never;

    const s0 = P.syncPagesFromServer(storage, { force: true });
    await started;
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    serverDesktop = {
      ...serverDesktop,
      revision: REV(2),
      active_window_id: 'textures:',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 260, y: 120, width: 620, height: 500 }, 2),
        exactWin('textures:', { x: 300, y: 160, width: 540, height: 420 }, 3),
      ],
    };
    const s1 = await P.syncPagesFromServer(storage, { force: true });
    expect(s1.ok).toBe(true);
    expect(s1.pages.rows.map((r) => r.address)).toEqual(expect.arrayContaining(['textures:', 'mailbox:inbox']));

    releaseS0();
    const s0Result = await s0;
    expect(s0Result.ok).toBe(false);
    expect(s0Result.pages.rows.map((r) => r.address)).toEqual(expect.arrayContaining(['textures:', 'mailbox:inbox']));
    expect(cachedRemoteDesktop()?.remote.frames.find((f) => f.address === 'paper:front')?.x).toBe(260);
    expect(cachedRemoteDesktop()?.remote.byAddress.has('textures:')).toBe(true);
    expect(serverDesktop.windows.find((w) => w.window_id === 'paper:front')?.geometry.x).toBe(260);
    expect(serverDesktop.windows.some((w) => w.window_id === 'textures:')).toBe(true);
    expect(serverDesktop.windows.some((w) => w.window_id === 'mailbox:inbox')).toBe(true);

    const dec = new TextDecoder();
    const diskFrames = JSON.parse(dec.decode(files.get(DESK_FRAMES_FILE)!));
    expect(diskFrames.ownerDigest).toBe(digest);
    expect(diskFrames.frames.find((f: { address: string }) => f.address === 'paper:front')?.x).toBe(260);
    expect(diskFrames.frames.some((f: { address: string }) => f.address === 'textures:')).toBe(true);
    const diskPages = JSON.parse(dec.decode(files.get(P.PAGES_FILE)!));
    expect(diskPages.ownerDigest).toBe(digest);
    expect(diskPages.pages.map((p: { address: string }) => p.address)).toEqual(
      expect.arrayContaining(['radio:', 'paper:front', 'textures:', 'mailbox:inbox']),
    );

    // Reload offline reads only the newer files.
    P.forget();
    resetDesktopSyncForTest();
    globalThis.fetch = (async () => new Response('{"error":"down"}', { status: 503 })) as never;
    const offlinePages = await P.pagesView(storage);
    const offlineDesk = await desktopSession(storage).restore(DESK, false);
    expect(offlinePages.rows.map((r) => r.address)).toEqual(
      expect.arrayContaining(['radio:', 'paper:front', 'textures:', 'mailbox:inbox']),
    );
    expect(offlineDesk.frames.find((f) => f.address === 'paper:front')?.x).toBe(260);
    expect(offlineDesk.frames.some((f) => f.address === 'textures:')).toBe(true);
  });

  test('R8-2 reverse two forced pulls: older commit first then newer wins, and stale older never wins after newer', async () => {
    const key = 'choir_sk_test-r8-2-rev';
    bindSignedIn(key, 'comp-r8-2-rev');
    const { storage, files } = memStorage();
    let serverDesktop = {
      owner_id: 'u-r8-2-rev', desktop_id: 'primary', revision: REV(1), active_window_id: 'paper:front',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
      ],
    };
    let release0!: () => void;
    let started0!: () => void;
    const wait0 = new Promise<void>((r) => { release0 = r; });
    const ready0 = new Promise<void>((r) => { started0 = r; });
    let release1!: () => void;
    let started1!: () => void;
    const wait1 = new Promise<void>((r) => { release1 = r; });
    const ready1 = new Promise<void>((r) => { started1 = r; });
    let gets = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
        return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
      }
      gets += 1;
      if (gets === 1) {
        const captured = JSON.stringify(serverDesktop);
        started0();
        await wait0;
        return new Response(captured, { status: 200 });
      }
      if (gets === 2) {
        const captured = JSON.stringify(serverDesktop);
        started1();
        await wait1;
        return new Response(captured, { status: 200 });
      }
      return new Response(JSON.stringify(serverDesktop), { status: 200 });
    }) as never;

    const s0 = P.syncPagesFromServer(storage, { force: true });
    await ready0;
    serverDesktop = {
      ...serverDesktop,
      revision: REV(3),
      active_window_id: 'textures:',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 260, y: 120, width: 620, height: 500 }, 2),
        exactWin('textures:', { x: 300, y: 160, width: 540, height: 420 }, 3),
      ],
    };
    const s1 = P.syncPagesFromServer(storage, { force: true });
    await ready1;

    // Reverse completion order: older S0 commits first, newer S1 second.
    release0();
    const first = await s0;
    expect(first.ok).toBe(true);
    release1();
    const second = await s1;
    expect(second.ok).toBe(true);
    expect(cachedRemoteDesktop()?.remote.frames.find((f) => f.address === 'paper:front')?.x).toBe(260);
    expect(second.pages.rows.map((r) => r.address)).toContain('textures:');
    const diskFrames = JSON.parse(new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!));
    expect(diskFrames.frames.find((f: { address: string }) => f.address === 'paper:front')?.x).toBe(260);

    // And the opposite completion order still keeps the newer snapshot last.
    resetDesktopSyncForTest();
    P.forget();
    let g2Rel!: () => void;
    let g2Start!: () => void;
    const g2Gate = new Promise<void>((r) => { g2Rel = r; });
    const g2Ready = new Promise<void>((r) => { g2Start = r; });
    serverDesktop = {
      ...serverDesktop,
      revision: REV(4),
      active_window_id: 'radio:',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
      ],
    };
    let holdFirst = true;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') return new Response(JSON.stringify({ ok: true, revision: REV(5) }), { status: 200 });
      if (holdFirst) {
        holdFirst = false;
        const captured = JSON.stringify(serverDesktop);
        g2Start();
        await g2Gate;
        return new Response(captured, { status: 200 });
      }
      return new Response(JSON.stringify(serverDesktop), { status: 200 });
    }) as never;
    const a0 = P.syncPagesFromServer(storage, { force: true });
    await g2Ready;
    serverDesktop = {
      ...serverDesktop,
      revision: REV(6),
      active_window_id: 'textures:',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 280, y: 140, width: 620, height: 500 }, 2),
        exactWin('textures:', { x: 310, y: 170, width: 540, height: 420 }, 3),
      ],
    };
    const a1 = await P.syncPagesFromServer(storage, { force: true });
    expect(a1.ok).toBe(true);
    g2Rel();
    const a0Result = await a0;
    expect(a0Result.ok).toBe(false);
    expect(cachedRemoteDesktop()?.remote.frames.find((f) => f.address === 'paper:front')?.x).toBe(280);
  });

  test('R8-2 coordinate stale push GET with newer forced pull: local delta retries onto newer snapshot without clobber', async () => {
    const key = 'choir_sk_test-r8-2-push';
    bindSignedIn(key, 'comp-r8-2-push');
    const { storage, files } = memStorage();
    let serverDesktop = {
      owner_id: 'u-r8-2-push', desktop_id: 'primary', revision: REV(1), active_window_id: 'paper:front',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
      ],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
        return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
      }
      return new Response(JSON.stringify(serverDesktop), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');

    let releasePushGet!: () => void;
    let pushGetStarted!: () => void;
    const pushGate = new Promise<void>((r) => { releasePushGet = r; });
    const pushStarted = new Promise<void>((r) => { pushGetStarted = r; });
    let holdPushGet = true;
    let heldBody = '';
    let gets = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(4) };
        return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
      }
      gets += 1;
      if (holdPushGet) {
        holdPushGet = false;
        heldBody = JSON.stringify(serverDesktop);
        pushGetStarted();
        await pushGate;
        return new Response(heldBody, { status: 200 });
      }
      return new Response(JSON.stringify(serverDesktop), { status: 200 });
    }) as never;

    const pushP = P.syncPagesToServer(storage);
    await pushStarted;
    serverDesktop = {
      ...serverDesktop,
      revision: REV(3),
      active_window_id: 'textures:',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 260, y: 120, width: 620, height: 500 }, 2),
        exactWin('textures:', { x: 300, y: 160, width: 540, height: 420 }, 3),
      ],
    };
    const pullP = P.syncPagesFromServer(storage, { force: true });
    for (let i = 0; i < 100 && !cachedRemoteDesktop()?.remote.byAddress.has('textures:'); i++) {
      await new Promise((r) => setTimeout(r, 2));
    }
    expect(cachedRemoteDesktop()?.remote.byAddress.has('textures:')).toBe(true);
    releasePushGet();
    const [pushResult, pullResult] = await Promise.all([pushP, pullP]);
    expect(pushResult.ok).toBe(true);
    expect(pullResult.ok).toBe(true);
    expect(serverDesktop.windows.some((w) => w.window_id === 'textures:')).toBe(true);
    expect(serverDesktop.windows.some((w) => w.window_id === 'mailbox:inbox')).toBe(true);
    expect(serverDesktop.windows.find((w) => w.window_id === 'paper:front')?.geometry.x).toBe(260);
    expect(cachedRemoteDesktop()?.remote.frames.find((f) => f.address === 'paper:front')?.x).toBe(260);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toEqual(
      expect.arrayContaining(['textures:', 'mailbox:inbox', 'paper:front']),
    );
    const diskFrames = JSON.parse(new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!));
    expect(diskFrames.frames.some((f: { address: string }) => f.address === 'textures:')).toBe(true);
    expect(diskFrames.frames.find((f: { address: string }) => f.address === 'paper:front')?.x).toBe(260);
  });

  test('R8-3 offline close of a nonfocused window records the deletion, prunes desk cache, and does not resurrect on reload', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const key = 'choir_sk_test-r8-3';
    const digest = sha256(key);
    bindSignedIn(key, 'comp-r8-3');
    const { storage, files } = memStorage();
    let offline = false;
    let serverDesktop = {
      owner_id: 'u-r8-3', desktop_id: 'primary', revision: REV(1), active_window_id: 'radio:',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('pub:/pub/texture/r8-close', { x: 100, y: 80, width: 600, height: 460 }, 2),
        exactWin('textures:', { x: 140, y: 90, width: 560, height: 420 }, 3),
      ],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (offline) return new Response('{"error":"down"}', { status: 503 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
        return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
      }
      return new Response(JSON.stringify(serverDesktop), { status: 200 });
    }) as never;

    await P.syncPagesFromServer(storage);
    const s = desktopSession(storage);
    const commitT = s.commit as (st: Awaited<ReturnType<typeof s.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
    const boot = await s.restore(DESK, false);
    expect(boot.frames.map((f) => f.address).sort()).toEqual(['pub:/pub/texture/r8-close', 'radio:', 'textures:']);
    expect(boot.focus).toBe('radio:');
    await commitT(boot, DESK, { appliedToken: 1 });

    offline = true;
    // External close path: pagesClose removes the nonfocused story; desk stage commits surviving frames with focus unchanged.
    await P.pagesClose(storage, 'pub:/pub/texture/r8-close');
    const keepClose = boot.frames.filter((f) => f.address !== 'pub:/pub/texture/r8-close');
    const closed = { ...boot, frames: keepClose, floatFrames: keepClose, focus: 'radio:' };
    await commitT(closed, DESK, { appliedToken: 1 });
    await new Promise((r) => setTimeout(r, 20));

    const deskAfter = await loadDesktop(storage, DESK);
    expect(deskAfter.frames.some((f) => f.address === 'pub:/pub/texture/r8-close')).toBe(false);
    expect(deskAfter.frames.some((f) => f.address === 'textures:')).toBe(true);
    const delta = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
    expect(delta.ownerDigest).toBe(digest);
    expect(delta.closed).toContain('pub:/pub/texture/r8-close');

    // Offline reload: pages and staged desk cache agree that the closed story is gone.
    P.forget();
    resetDesktopSyncForTest();
    const reloadPages = await P.pagesView(storage);
    const reloadDesk = await desktopSession(storage).restore(DESK, false);
    expect(reloadPages.rows.map((r) => r.address)).not.toContain('pub:/pub/texture/r8-close');
    expect(reloadDesk.frames.some((f) => f.address === 'pub:/pub/texture/r8-close')).toBe(false);
    expect(reloadDesk.frames.some((f) => f.address === 'textures:')).toBe(true);

    // Recovery pushes the deletion and keeps the other window.
    offline = false;
    await P.syncPagesFromServer(storage);
    await P.syncPagesToServer(storage);
    expect(serverDesktop.windows.some((w) => w.window_id === 'pub:/pub/texture/r8-close')).toBe(false);
    expect(serverDesktop.windows.some((w) => w.window_id === 'textures:')).toBe(true);
  });

  test('R8-3 desk close path (pagesClose + desk commit) also prunes cache with focus unchanged', async () => {
    const key = 'choir_sk_test-r8-3-desk';
    bindSignedIn(key, 'comp-r8-3-desk');
    const { storage } = memStorage();
    let offline = false;
    let serverDesktop = {
      owner_id: 'u-r8-3-desk', desktop_id: 'primary', revision: REV(1), active_window_id: 'radio:',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('pub:/pub/texture/r8-desk', { x: 100, y: 80, width: 600, height: 460 }, 2),
        exactWin('textures:', { x: 140, y: 90, width: 560, height: 420 }, 3),
      ],
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (offline) return new Response('{"error":"down"}', { status: 503 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
        return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
      }
      return new Response(JSON.stringify(serverDesktop), { status: 200 });
    }) as never;

    await P.syncPagesFromServer(storage);
    const s = desktopSession(storage);
    const commitT = s.commit as (st: Awaited<ReturnType<typeof s.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
    const boot = await s.restore(DESK, false);
    await commitT(boot, DESK, { appliedToken: 1 });
    offline = true;
    // Staged deskClose sends pagesClose and removes the nonfocused frame; focus stays radio:.
    await P.pagesClose(storage, 'pub:/pub/texture/r8-desk');
    const keepDesk = boot.frames.filter((f) => f.address !== 'pub:/pub/texture/r8-desk');
    const closed = { ...boot, frames: keepDesk, floatFrames: keepDesk, focus: 'radio:' };
    await commitT(closed, DESK, { appliedToken: 1 });
    await new Promise((r) => setTimeout(r, 20));
    const deskAfter = await loadDesktop(storage, DESK);
    expect(deskAfter.frames.some((f) => f.address === 'pub:/pub/texture/r8-desk')).toBe(false);
    expect(deskAfter.frames.some((f) => f.address === 'textures:')).toBe(true);
  });

  test('R8-3 partial or limited stage views never delete unrelated windows still open', async () => {
    const key = 'choir_sk_test-r8-3-partial';
    bindSignedIn(key, 'comp-r8-3-partial');
    const { storage, files } = memStorage();
    let serverDesktop = {
      owner_id: 'u-r8-3-partial', desktop_id: 'primary', revision: REV(1), active_window_id: 'radio:',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        ...Array.from({ length: 18 }, (_, i) => exactWin(`pub:/pub/texture/r8-${i + 1}`, { x: 40 + i, y: 60 + i, width: 520, height: 400 }, i + 2)),
      ],
    };
    const originalIds = serverDesktop.windows.map((w) => w.window_id).sort();
    let puts = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id, revision: REV(2) };
        return new Response(JSON.stringify({ ok: true, revision: serverDesktop.revision }), { status: 200 });
      }
      return new Response(JSON.stringify(serverDesktop), { status: 200 });
    }) as never;

    await P.syncPagesFromServer(storage);
    const s = desktopSession(storage);
    const commitT = s.commit as (st: Awaited<ReturnType<typeof s.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
    const boot = await s.restore(DESK, false);
    expect(boot.frames).toHaveLength(16);
    await commitT(boot, DESK, { appliedToken: 1 });

    // A limited/partial view that shows only three frames while full open pages still own the rest.
    const partial = {
      ...boot,
      frames: boot.frames.slice(0, 3).map((f) => (f.address === 'radio:' ? { ...f, x: f.x + 7 } : f)),
      floatFrames: boot.frames.slice(0, 3).map((f) => (f.address === 'radio:' ? { ...f, x: f.x + 7 } : f)),
      focus: 'radio:',
    };
    await commitT(partial, DESK, { appliedToken: 1 });
    await P.syncPagesToServer(storage);
    expect(puts).toBe(0);
    expect(serverDesktop.windows.map((w) => w.window_id).sort()).toEqual(originalIds);
    expect(serverDesktop.windows.find((w) => w.window_id === 'radio:')?.geometry.x).toBe(12);
    expect((await loadDesktop(storage, DESK)).frames).toHaveLength(16);
    const diskPages = JSON.parse(new TextDecoder().decode(files.get(P.PAGES_FILE)!));
    expect(diskPages.pages.length).toBeGreaterThan(16);
  });
});

describe('Round 9: conditional desktop save boundary and durable offline owner edits', () => {
  test('R9-1B parseServerDesktopState carries opaque string token and defaults to empty', () => {
    const token = `sha256:${'a'.repeat(64)}`;
    expect(parseServerDesktopState({ revision: token }).revision).toBe(token);
    expect(parseServerDesktopState({ revision: '12' }).revision).toBe('');
    expect(parseServerDesktopState({}).revision).toBe('');
    expect(parseServerDesktopState({ revision: 7 }).revision).toBe('');
    expect(parseServerDesktopState({ revision: '   ' }).revision).toBe('');
  });

  test('R9-1B PUT sends expected_revision token and a 409 restores delta merged with a concurrent local edit onto fresh remote', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const tok = (n: number) => `sha256:${n.toString(16).padStart(64, '0')}`;
    const T3 = tok(3), T4 = tok(4), T5 = tok(5);
    bindSignedIn('choir_sk_test-r9-1b', 'comp-r9-1b');
    const { storage, files } = memStorage();
    let serverRevision = T3;
    let serverDesktop = {
      owner_id: 'u-r9-1b', desktop_id: 'primary', active_window_id: 'paper:front',
      windows: [
        exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
        exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
      ],
    };
    const putBodies: Array<Record<string, any>> = [];
    let releaseFirstPut!: () => void;
    let firstPutStarted!: () => void;
    const firstPutGate = new Promise<void>((r) => { releaseFirstPut = r; });
    const firstPutSeen = new Promise<void>((r) => { firstPutStarted = r; });
    let releaseRetryGet!: () => void;
    let retryGetStarted!: () => void;
    const retryGetGate = new Promise<void>((r) => { releaseRetryGet = r; });
    const retryGetSeen = new Promise<void>((r) => { retryGetStarted = r; });
    let gets = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        putBodies.push(body);
        if (putBodies.length === 1) {
          firstPutStarted();
          await firstPutGate;
          // Another device committed token T4 while this PUT was in flight.
          serverDesktop = {
            ...serverDesktop,
            windows: [
              ...serverDesktop.windows,
              exactWin('pub:/pub/texture/external', { x: 220, y: 120, width: 520, height: 420 }, 3),
            ],
          };
          serverRevision = T4;
          return new Response('{"error":"desktop state changed; refetch and retry"}', { status: 409 });
        }
        if (body.expected_revision !== serverRevision) {
          return new Response('{"error":"desktop state changed; refetch and retry"}', { status: 409 });
        }
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = T5;
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      gets += 1;
      if (gets === 3) {
        retryGetStarted();
        await retryGetGate;
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;

    await P.syncPagesFromServer(storage);
    expect(cachedRemoteDesktop()?.remote.revision).toBe(T3);
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    const epochBefore = desktopSyncEpoch();
    const snapshotRevBefore = desktopSnapshotRevision();
    const cacheBefore = new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!);

    const pushP = P.syncPagesToServer(storage, { allowWebProbe: false });
    await firstPutSeen;
    // A newer local edit arrives while the conflicting PUT is in flight.
    await P.pagesOpen(storage, 'pub:/pub/texture/fresh-local', 'Fresh Local');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect(putBodies[0].expected_revision).toBe(T3);

    releaseFirstPut();
    await retryGetSeen;
    // The conflict itself wrote no snapshot, epoch, or cache bytes.
    expect(desktopSyncEpoch()).toBe(epochBefore);
    expect(desktopSnapshotRevision()).toBe(snapshotRevBefore);
    expect(cachedRemoteDesktop()?.remote.revision).toBe(T3);
    expect(cachedRemoteDesktop()?.remote.byAddress.has('pub:/pub/texture/external')).toBe(false);
    expect(new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!)).toBe(cacheBefore);
    const restored = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
    expect(restored.ownerDigest).toBe(sha256('choir_sk_test-r9-1b'));
    expect(restored.opened.map((p: { address: string }) => p.address)).toEqual(
      expect.arrayContaining(['mailbox:inbox', 'pub:/pub/texture/fresh-local']),
    );

    releaseRetryGet();
    expect((await pushP).ok).toBe(true);
    expect(putBodies).toHaveLength(2);
    expect(putBodies[1].expected_revision).toBe(T4);
    expect(putBodies[1].windows.map((w: { window_id: string }) => w.window_id)).toEqual(
      expect.arrayContaining(['radio:', 'paper:front', 'pub:/pub/texture/external', 'mailbox:inbox', 'pub:/pub/texture/fresh-local']),
    );
    expect(putBodies[1].driver).toBe(true);
    expect(serverRevision).toBe(T5);
    expect(serverDesktop.windows.map((w) => w.window_id)).toEqual(
      expect.arrayContaining(['radio:', 'paper:front', 'pub:/pub/texture/external', 'mailbox:inbox', 'pub:/pub/texture/fresh-local']),
    );
    expect(cachedRemoteDesktop()?.remote.revision).toBe(T5);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toEqual(
      expect.arrayContaining(['radio:', 'paper:front', 'pub:/pub/texture/external', 'mailbox:inbox', 'pub:/pub/texture/fresh-local']),
    );
    await flushDesktopDeltaWrites();
    expect(hasPendingDesktopDelta()).toBe(false);
    expect(files.has(DELTA_FILE)).toBe(false);
  });

  test('R9-1B persistent 409 conflict is bounded, does not spin, and leaves delta restored and persisted dirty', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const T0 = `sha256:${'b'.repeat(64)}`;
    bindSignedIn('choir_sk_test-r9-1b-bound', 'comp-r9-1b-bound');
    const { storage, files } = memStorage();
    let serverDesktop = {
      owner_id: 'u-r9-1b-bound', desktop_id: 'primary', active_window_id: 'radio:',
      windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)],
    };
    let puts = 0;
    let gets = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        expect(body.expected_revision).toBe(T0);
        return new Response('{"error":"desktop state changed; refetch and retry"}', { status: 409 });
      }
      gets += 1;
      return new Response(JSON.stringify({ ...serverDesktop, revision: T0 }), { status: 200 });
    }) as never;

    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    const outcome = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(outcome.ok).toBe(false);
    expect(puts).toBe(5);
    expect(gets).toBe(6);
    expect(hasPendingDesktopDelta()).toBe(true);
    expect(desktopSyncDeltaSeq()).toBeGreaterThan(0);
    await flushDesktopDeltaWrites();
    const delta = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
    expect(delta.ownerDigest).toBe(sha256('choir_sk_test-r9-1b-bound'));
    expect(delta.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');
  });

  test('R9-2B offline /auth/session 503 on a tagged cache persists owner-bound page edits durably and ignores foreign provenance', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    host.choirWeb = { href: () => 'https://choir.news/', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
    const ownerA = `web-cookie:${sha256('user:r9-b2-a')}`;
    const ownerB = `web-cookie:${sha256('user:r9-b2-b')}`;
    const { storage, files } = memStorage();
    files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: ownerA,
      pages: [
        { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
        { address: 'paper:front', title: 'Paper', opener: 'radio:', pinned: false },
        { address: 'pub:/pub/texture/background', title: 'Background', opener: 'radio:', pinned: false },
      ],
      recency: ['radio:', 'pub:/pub/texture/background', 'paper:front'],
    })));
    files.set(DESK_FRAMES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: ownerA,
      frames: [
        { address: 'radio:', x: 12, y: 12, w: 500, h: 400, z: 0 },
        { address: 'paper:front', x: 100, y: 80, w: 600, h: 460, z: 1 },
        { address: 'pub:/pub/texture/background', x: 140, y: 90, w: 520, h: 420, z: 2 },
      ],
      focus: 'radio:',
    })));
    let fetchCalls = 0;
    globalThis.fetch = (async () => {
      fetchCalls += 1;
      return new Response('{"error":"down"}', { status: 503 });
    }) as never;

    try {
      await P.pagesView(storage);
      await P.pagesClose(storage, 'pub:/pub/texture/background');
      const deltaAfterClose = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
      expect(deltaAfterClose.ownerDigest).toBe(ownerA);
      expect(deltaAfterClose.closed).toContain('pub:/pub/texture/background');
      expect(hasPendingDesktopDelta()).toBe(true);
      expect(verifiedOwnerDigest()).toBe('');

      await P.pagesOpen(storage, 'pub:/pub/texture/offline-open', 'Offline Open');
      await P.flushPages();
      await flushDesktopDeltaWrites();
      const deltaAfterOpen = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
      expect(deltaAfterOpen.ownerDigest).toBe(ownerA);
      expect(deltaAfterOpen.opened.map((p: { address: string }) => p.address)).toContain('pub:/pub/texture/offline-open');
      expect(deltaAfterOpen.closed).toContain('pub:/pub/texture/background');

      const seqBefore = desktopSyncDeltaSeq();
      const bytesBefore = new TextDecoder().decode(files.get(DELTA_FILE)!);
      notePageOp('open', {
        page: { address: 'pub:/pub/texture/foreign-a', kind: 'reader', title: 'Foreign', opener: '', pinned: false },
      }, [], [], accountGeneration(), storage, ownerB);
      await flushDesktopDeltaWrites();
      const deltaAfterForeign = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
      expect(deltaAfterForeign.opened.map((p: { address: string }) => p.address)).not.toContain('pub:/pub/texture/foreign-a');
      expect(desktopSyncDeltaSeq()).toBe(seqBefore);
      expect(new TextDecoder().decode(files.get(DELTA_FILE)!)).toBe(bytesBefore);
      expect(fetchCalls).toBe(0);
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('R9-2B never-signed-in untagged visitor with no active pull writes no delta file and no PUT', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    delete host.choirWeb;
    const { storage, files } = memStorage();
    files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
      pages: [
        { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
        { address: 'paper:front', title: 'Paper', opener: 'radio:', pinned: false },
      ],
      recency: ['radio:', 'paper:front'],
    })));
    let fetchCalls = 0;
    globalThis.fetch = (async () => {
      fetchCalls += 1;
      return new Response('{}', { status: 404 });
    }) as never;
    try {
      await P.pagesView(storage);
      await P.pagesOpen(storage, 'pub:/pub/texture/visitor', 'Visitor');
      await P.flushPages();
      await flushDesktopDeltaWrites();
      expect(files.has(DELTA_FILE)).toBe(false);
      expect(desktopSyncDeltaSeq()).toBe(0);
      expect(hasPendingDesktopDelta()).toBe(false);
      expect(fetchCalls).toBe(0);
    } finally {
      host.choirWeb = prevWeb;
    }
  });
});

describe('Round 9 B2 matching provenance and single delta slot', () => {
  test('R9-2B untagged visible pages beside a tagged cache are not attributed to the tagged owner', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const ownerA = `web-cookie:${sha256('user:r9-prov-a')}`;
    const { storage, files } = memStorage();
    files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
      pages: [
        { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
        { address: 'paper:front', title: 'Paper', opener: 'radio:', pinned: false },
      ],
      recency: ['radio:', 'paper:front'],
    })));
    files.set(DESK_FRAMES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: ownerA,
      frames: [
        { address: 'radio:', x: 12, y: 12, w: 500, h: 400, z: 0 },
        { address: 'paper:front', x: 100, y: 80, w: 600, h: 460, z: 1 },
      ],
      focus: 'radio:',
    })));
    await desktopSession(storage).restore(DESK, false);
    await P.pagesView(storage);
    await P.pagesOpen(storage, 'pub:/pub/texture/untagged-open', 'Untagged');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect(files.has(DELTA_FILE)).toBe(false);
    expect(desktopSyncDeltaSeq()).toBe(0);

    // Direct provenance mismatch: tagged local cache digest but unowned visible snapshot is ignored.
    resetDesktopSyncForTest();
    setLocalCacheOwnerDigest(ownerA);
    notePageOp('open', {
      page: { address: 'pub:/pub/texture/unowned-open', kind: 'reader', title: 'Unowned', opener: '', pinned: false },
    }, [], [], accountGeneration(), storage, '');
    await flushDesktopDeltaWrites();
    expect(files.has(DELTA_FILE)).toBe(false);
    expect(desktopSyncDeltaSeq()).toBe(0);
  });

  test('R9-2B foreign owner delta occupying the sole slot leaves A memory-pending and foreign bytes untouched', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const ownerA = `web-cookie:${sha256('user:r9-slot-a')}`;
    const ownerB = `web-cookie:${sha256('user:r9-slot-b')}`;
    const { storage, files } = memStorage();
    files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: ownerA,
      pages: [
        { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
        { address: 'pub:/pub/texture/background', title: 'Background', opener: 'radio:', pinned: false },
        { address: 'paper:front', title: 'Paper', opener: 'radio:', pinned: false },
      ],
      recency: ['radio:', 'pub:/pub/texture/background', 'paper:front'],
    })));
    const foreignBytes = new TextEncoder().encode(JSON.stringify({
      ownerDigest: ownerB,
      opened: [{ address: 'pub:/pub/texture/b-only', kind: 'reader', title: 'B Only', opener: 'radio:', pinned: false }],
      closed: [],
      pinned: [],
      focused: 'pub:/pub/texture/b-only',
      frameOps: [],
      stageFocus: null,
      seq: 7,
    }));
    files.set(DELTA_FILE, foreignBytes);
    await P.pagesView(storage);
    await P.pagesClose(storage, 'pub:/pub/texture/background');
    await flushDesktopDeltaWrites();
    expect(new TextDecoder().decode(files.get(DELTA_FILE)!)).toBe(new TextDecoder().decode(foreignBytes));
    expect(hasPendingDesktopDelta()).toBe(true);
    expect(desktopSyncDeltaSeq()).toBeGreaterThan(0);
    expect(verifiedOwnerDigest()).toBe('');
  });

  test('R9-2B A delta written first is owner-tagged with no foreign leak and foreign slot stays absent', async () => {
    const DELTA_FILE = 'app:/data/desk-sync-delta.json';
    const ownerA = `web-cookie:${sha256('user:r9-slot-a2')}`;
    const { storage, files } = memStorage();
    files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: ownerA,
      pages: [
        { address: 'radio:', title: 'Autoradio', opener: '', pinned: false },
        { address: 'pub:/pub/texture/background', title: 'Background', opener: 'radio:', pinned: false },
        { address: 'paper:front', title: 'Paper', opener: 'radio:', pinned: false },
      ],
      recency: ['radio:', 'pub:/pub/texture/background', 'paper:front'],
    })));
    await P.pagesView(storage);
    await P.pagesClose(storage, 'pub:/pub/texture/background');
    await flushDesktopDeltaWrites();
    const delta = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
    expect(delta.ownerDigest).toBe(ownerA);
    expect(delta.closed).toContain('pub:/pub/texture/background');
    expect(JSON.stringify(delta)).not.toContain('foreign');
  });
});


describe('Shared Exact version skew: token validation, unconfirmed PUT/ACK, ambiguous reconciliation', () => {
  const DELTA_FILE = 'app:/data/desk-sync-delta.json';
  const tok = (n: number) => `sha256:${n.toString(16).padStart(64, '0')}`;
  const skewDesktop = (extra: Record<string, unknown> = {}) => ({
    owner_id: 'u-skew',
    desktop_id: 'primary',
    active_window_id: 'radio:',
    windows: [
      exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
      exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
    ],
    ...extra,
  });

  test('validator matches server format: trim, sha256:, 64 hex case-insensitive; malformed rejected', () => {
    const mixed = `sha256:${'aB'.repeat(32)}`;
    expect(parseServerDesktopState({ revision: mixed }).revision).toBe(mixed);
    expect(parseServerDesktopState({ revision: `  ${mixed}  ` }).revision).toBe(mixed);
    const upper = `sha256:${'A'.repeat(64)}`;
    expect(parseServerDesktopState({ revision: upper }).revision).toBe(upper);
    const bad: unknown[] = [
      '', '   ', '12', 7, null, undefined,
      `sha256:${'a'.repeat(63)}`, `sha256:${'a'.repeat(65)}`,
      `sha256:${'g'.repeat(64)}`, `SHA256:${'a'.repeat(64)}`, `md5:${'a'.repeat(64)}`,
      `sha256-${'a'.repeat(64)}`,
    ];
    for (const revision of bad) expect(parseServerDesktopState({ revision }).revision).toBe('');
  });

  test('old-server GET without revision: reads/cache work, edit durable across reload, zero PUT; upgrade recovery sends conditional PUT', async () => {
    const key = 'choir_sk_test-r9-skew-old';
    const owner = sha256(key);
    bindSignedIn(key, 'comp-r9-skew-old');
    const { storage, files } = memStorage();
    let serverRevision = '';
    let serverDesktop: Record<string, unknown> = skewDesktop({ owner_id: 'u-r9-skew-old' });
    let puts = 0;
    const putBodies: Array<Record<string, any>> = [];
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        putBodies.push(body);
        if (serverRevision === '') return new Response(JSON.stringify({ ok: true }), { status: 200 });
        if (body.expected_revision !== serverRevision) return new Response('{"error":"desktop state changed"}', { status: 409 });
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(20 + puts);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, ...(serverRevision ? { revision: serverRevision } : {}) }), { status: 200 });
    }) as never;

    await P.syncPagesFromServer(storage);
    expect(cachedRemoteDesktop()?.remote.revision).toBe('');
    expect(files.has(DESK_FRAMES_FILE)).toBe(true);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toEqual(
      expect.arrayContaining(['radio:', 'paper:front']),
    );
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await flushDesktopDeltaWrites();
    const epochBefore = desktopSyncEpoch();
    const snapBefore = desktopSnapshotRevision();
    const cacheBefore = new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!);
    const outcome = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(outcome.ok).toBe(false);
    expect(puts).toBe(0);
    expect(desktopSyncEpoch()).toBe(epochBefore);
    expect(desktopSnapshotRevision()).toBe(snapBefore);
    expect(new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!)).toBe(cacheBefore);
    expect(hasPendingDesktopDelta()).toBe(true);
    await flushDesktopDeltaWrites();
    const delta = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
    expect(delta.ownerDigest).toBe(owner);
    expect(delta.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');
    expect(delta.held).not.toBe(true);

    // Reload without the server upgrade: remains durable, no PUT.
    P.forget();
    resetDesktopSyncForTest();
    const oldAgain = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(oldAgain.ok).toBe(false);
    expect(puts).toBe(0);
    expect(desktopHasAmbiguousDelta()).toBe(false);

    // Upgraded server with valid revision: conditional PUT applies durable edit and clears delta.
    serverRevision = tok(1);
    const upgraded = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(upgraded.ok).toBe(true);
    expect(puts).toBe(1);
    expect(putBodies[0].expected_revision).toBe(tok(1));
    expect(putBodies[0].windows.map((w: { window_id: string }) => w.window_id)).toContain('mailbox:inbox');
    expect(cachedRemoteDesktop()?.remote.revision).toBe(tok(21));
    await flushDesktopDeltaWrites();
    expect(hasPendingDesktopDelta()).toBe(false);
    expect(files.has(DELTA_FILE)).toBe(false);
  });

  test('malformed GET revision tokens behave like old server: reads work, edit durable, zero PUT', async () => {
    const malformed = [
      '12',
      `sha256:${'a'.repeat(63)}`,
      `sha256:${'g'.repeat(64)}`,
      `SHA256:${'a'.repeat(64)}`,
      `md5:${'a'.repeat(64)}`,
    ];
    for (let i = 0; i < malformed.length; i += 1) {
      P.forget();
      resetDesktopSyncForTest();
      const key = `choir_sk_test-r9-skew-bad-${i}`;
      bindSignedIn(key, `comp-r9-skew-bad-${i}`);
      const { storage, files } = memStorage();
      let puts = 0;
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') { puts += 1; return new Response('{"ok":true}', { status: 200 }); }
        return new Response(JSON.stringify({ ...skewDesktop({ owner_id: 'u-skew' }), revision: malformed[i] }), { status: 200 });
      }) as never;
      await P.syncPagesFromServer(storage);
      expect(cachedRemoteDesktop()?.remote.revision).toBe('');
      expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('radio:');
      await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
      const res = await P.syncPagesToServer(storage, { allowWebProbe: false });
      expect(res.ok).toBe(false);
      expect(puts).toBe(0);
      await flushDesktopDeltaWrites();
      const delta = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
      expect(delta.ownerDigest).toBe(sha256(key));
      expect(delta.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');
      expect(desktopHasAmbiguousDelta()).toBe(false);
    }
  });

  test('missing/invalid ACK: no premature commit; accepted payload reconciles via fresh GET with no second PUT', async () => {
    const key = 'choir_sk_test-r9-skew-ack-absorbed';
    bindSignedIn(key, 'comp-r9-skew-ack-absorbed');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = skewDesktop({ owner_id: 'u-skew' });
    let puts = 0;
    let gets = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        expect(body.expected_revision).toBe(tok(1));
        // Write lands on server, but ACK has no valid revision.
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true }), { status: 200 });
      }
      gets += 1;
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    const out = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(out.ok).toBe(true);
    expect(puts).toBe(1);
    expect(gets).toBe(3); // pull + pre-PUT GET + reconcile GET
    expect(cachedRemoteDesktop()?.remote.revision).toBe(tok(2));
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('mailbox:inbox');
    await flushDesktopDeltaWrites();
    expect(hasPendingDesktopDelta()).toBe(false);
    expect(files.has(DELTA_FILE)).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(false);
  });

  test('unaccepted empty ACK with unchanged valid base retries conditionally with valid fresh revision', async () => {
    bindSignedIn('choir_sk_test-r9-skew-ack-retry', 'comp-r9-skew-ack-retry');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = skewDesktop({ owner_id: 'u-skew' });
    let puts = 0;
    const expected: string[] = [];
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        expected.push(body.expected_revision);
        expect(body.expected_revision).toBe(tok(1));
        if (puts === 1) return new Response(JSON.stringify({ ok: true }), { status: 200 });
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true, revision: tok(2) }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    const out = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(out.ok).toBe(true);
    expect(puts).toBe(2);
    expect(expected).toEqual([tok(1), tok(1)]);
    expect(cachedRemoteDesktop()?.remote.revision).toBe(tok(2));
    await flushDesktopDeltaWrites();
    expect(hasPendingDesktopDelta()).toBe(false);
    expect(files.has(DELTA_FILE)).toBe(false);
  });

  test('persistent malformed/missing ACK is bounded, leaves snapshot/cache/epoch unchanged and delta restored persisted dirty', async () => {
    bindSignedIn('choir_sk_test-r9-skew-ack-bounded', 'comp-r9-skew-ack-bounded');
    const { storage, files } = memStorage();
    const serverRevision = tok(1);
    const serverDesktop: Record<string, any> = skewDesktop({ owner_id: 'u-skew' });
    let puts = 0;
    const acks: Array<Record<string, unknown>> = [{ ok: true }, { ok: true, revision: '12' }, { ok: true, revision: 7 }, { ok: true, revision: `sha256:${'g'.repeat(64)}` }, { ok: true, revision: `sha256:${'a'.repeat(63)}` }];
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const ack = acks[Math.min(puts, acks.length - 1)];
        puts += 1;
        return new Response(JSON.stringify(ack), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await flushDesktopDeltaWrites();
    const epochBefore = desktopSyncEpoch();
    const snapBefore = desktopSnapshotRevision();
    const cacheBefore = new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!);
    const out = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(out.ok).toBe(false);
    expect(puts).toBe(5); // bounded MAX_UNCONFIRMED_ACK_RECONCILES=4 -> 5 attempts
    expect(desktopSyncEpoch()).toBe(epochBefore);
    expect(desktopSnapshotRevision()).toBe(snapBefore);
    expect(cachedRemoteDesktop()?.remote.revision).toBe(tok(1));
    expect(new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!)).toBe(cacheBefore);
    expect(hasPendingDesktopDelta()).toBe(true);
    await flushDesktopDeltaWrites();
    const delta = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
    expect(delta.ownerDigest).toBe(sha256('choir_sk_test-r9-skew-ack-bounded'));
    expect(delta.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');
    expect(desktopHasAmbiguousDelta()).toBe(false);
  });

  test('ambiguous ACK: A opens W, ACK invalid, B closes W before reconcile GET -> fresh no-W committed, held durable, no replay/resurrection, explicit reapply/discard', async () => {
    const key = 'choir_sk_test-r9-skew-ambiguous';
    const owner = sha256(key);
    bindSignedIn(key, 'comp-r9-skew-ambiguous');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = skewDesktop({ owner_id: 'u-skew' });
    let puts = 0;
    const putBodies: Array<Record<string, any>> = [];
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        putBodies.push(body);
        // A's first PUT is accepted but the ACK has no valid revision; explicit reapply gets a real ACK.
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        if (puts === 1) {
          serverRevision = tok(2);
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        serverRevision = tok(4);
        return new Response(JSON.stringify({ ok: true, revision: tok(4) }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await flushDesktopDeltaWrites();
    // After A's PUT is accepted but before reconciliation GET, B closes W and advances the revision.
    let closedByB = false;
    const baseFetch = globalThis.fetch as unknown as (u: string, init?: RequestInit) => Promise<Response>;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!closedByB && puts === 1 && String(u).endsWith(DESKTOP_STATE_PATH) && init?.method !== 'PUT') {
        closedByB = true;
        serverDesktop = {
          ...serverDesktop,
          windows: (serverDesktop.windows as any[]).filter((w) => w.window_id !== 'mailbox:inbox'),
        };
        serverRevision = tok(3);
      }
      return baseFetch(u, init);
    }) as never;
    const out = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(out.ok).toBe(false);
    expect(puts).toBe(1); // no automatic replay/second PUT
    expect(cachedRemoteDesktop()?.remote.revision).toBe(tok(3));
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
    expect(cachedRemoteDesktop()?.remote.byAddress.has('mailbox:inbox')).toBe(false);
    expect(hasPendingDesktopDelta()).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    await flushDesktopDeltaWrites();
    const delta = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
    expect(delta.ownerDigest).toBe(owner);
    expect(delta.held).toBe(true);
    expect(delta.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');

    // Reload/old-server/fresh pull does not resurrect W; held stays owner-tagged.
    P.forget();
    resetDesktopSyncForTest();
    await P.syncPagesFromServer(storage);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
    expect(cachedRemoteDesktop()?.remote.byAddress.has('mailbox:inbox')).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(puts).toBe(1);

    // Explicit reapply clears held and conditionally sends W with the current fresh revision.
    const reapplied = await reapplyAmbiguousDesktopDelta(storage);
    expect(reapplied).toBe(true);
    expect(puts).toBe(2);
    expect(putBodies[1].expected_revision).toBe(tok(3));
    expect(cachedRemoteDesktop()?.remote.revision).toBe(tok(4));
    expect(cachedRemoteDesktop()?.remote.byAddress.has('mailbox:inbox')).toBe(true);
    await P.syncPagesFromServer(storage);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('mailbox:inbox');
    await flushDesktopDeltaWrites();
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect(hasPendingDesktopDelta()).toBe(false);
    expect(files.has(DELTA_FILE)).toBe(false);
  });

  test('ambiguous held delta: explicit discard clears held/file without PUT; foreign bytes untouched and wipe removes held', async () => {
    const key = 'choir_sk_test-r9-skew-discard';
    const owner = sha256(key);
    bindSignedIn(key, 'comp-r9-skew-discard');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = skewDesktop({ owner_id: 'u-skew' });
    let puts = 0;
    let closeW = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true }), { status: 200 });
      }
      if (closeW && puts === 1) {
        closeW = false;
        serverDesktop = { ...serverDesktop, windows: (serverDesktop.windows as any[]).filter((w) => w.window_id !== 'mailbox:inbox') };
        serverRevision = tok(3);
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    closeW = true;
    const out = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(out.ok).toBe(false);
    expect(puts).toBe(1);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    await flushDesktopDeltaWrites();
    const heldBytes = new TextDecoder().decode(files.get(DELTA_FILE)!);
    expect(JSON.parse(heldBytes).held).toBe(true);

    const discarded = await discardAmbiguousDesktopDelta(storage);
    expect(discarded).toBe(true);
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect(puts).toBe(1);
    expect(files.has(DELTA_FILE)).toBe(false);
    await flushDesktopDeltaWrites();

    // Foreign delta bytes are never touched by discard on another owner.
    const foreign = new TextEncoder().encode(JSON.stringify({
      ownerDigest: 'web-cookie:foreign-owner',
      opened: [{ address: 'pub:/pub/texture/foreign', kind: 'reader', title: 'Foreign', opener: 'radio:', pinned: false }],
      closed: [], pinned: [], focused: 'pub:/pub/texture/foreign', frameOps: [], stageFocus: null, seq: 3, held: true,
    }));
    files.set(DELTA_FILE, foreign);
    files.delete(P.PAGES_FILE);
    files.delete(DESK_FRAMES_FILE);
    expect(await discardAmbiguousDesktopDelta(storage)).toBe(false);
    expect(new TextDecoder().decode(files.get(DELTA_FILE)!)).toBe(new TextDecoder().decode(foreign));
    await wipeDesktopSync(storage);
    expect(files.has(DELTA_FILE)).toBe(false);
  });
});
