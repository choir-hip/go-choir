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
import { emptyDeskStage, openWindow, closeWindow, moveWindow, resizeWindow, maximizeWindow, minimizeWindow, focusWindow } from './desk-stage.ts';
import { desktopSession } from './web-stage.ts';
import { WIPES, wipedPaths } from './account.ts';
import { resetWebRoute } from './web-route.ts';
import {
  DESKTOP_STATE_PATH,
  DESK_SYNC_RECOVERY_FILE,
  DESK_SYNC_HELD_FILE,
  DESKTOP_SYNC_AMBIGUOUS_MESSAGE,
  DESKTOP_SYNC_AMBIGUOUS_SCOPE,
  PLACEHOLDER_GEOMETRY,
  buildDesktopPayload,
  cachedRemoteDesktop,
  confirmVerifiedLocalOwner,
  desktopSyncDeltaSeq,
  desktopSyncEpoch,
  desktopSnapshotRevision,
  desktopHasAmbiguousDelta,
  desktopAmbiguousNotice,
  desktopSyncRecoveryView,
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
  resetDesktopSyncForTest();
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
    expect(deskTxt).toContain('match dssReapply { case some(r) => r.message, case none => "" }');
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
    // The retried attempt stages its taken delta in recovery before the fresh GET returns.
    const restored = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_RECOVERY_FILE)!));
    expect(restored.staged).toBe(true);
    expect(restored.ownerDigest).toBe(sha256('choir_sk_test-r9-1b'));
    expect(restored.delta.opened.map((p: { address: string }) => p.address)).toEqual(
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
    // Sent delta is retained in the separate durable recovery file; live delta is empty (no newer edits).
    expect(files.has(DELTA_FILE)).toBe(false);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    const recovery = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_RECOVERY_FILE)!));
    expect(recovery.ownerDigest).toBe(sha256('choir_sk_test-r9-skew-ack-bounded'));
    expect(recovery.baseRevision).toBe(tok(1));
    expect(recovery.delta.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect(desktopAmbiguousNotice().active).toBe(false);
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
    expect(files.has(DELTA_FILE)).toBe(false);
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    const held = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!));
    expect(held.ownerDigest).toBe(owner);
    expect(held.held).toBe(true);
    expect(held.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');

    // Reload/old-server/fresh pull does not resurrect W; held stays owner-tagged and notice is active.
    P.forget();
    resetDesktopSyncForTest();
    await P.syncPagesFromServer(storage);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
    expect(cachedRemoteDesktop()?.remote.byAddress.has('mailbox:inbox')).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(puts).toBe(1);
    const notice = await desktopSyncRecoveryView(storage);
    expect(notice).toEqual({ active: true, message: DESKTOP_SYNC_AMBIGUOUS_MESSAGE, scope: DESKTOP_SYNC_AMBIGUOUS_SCOPE });
    expect(desktopAmbiguousNotice().active).toBe(true);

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
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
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
    expect(files.has(DELTA_FILE)).toBe(false);
    const heldBytes = new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!);
    expect(JSON.parse(heldBytes).held).toBe(true);

    const discarded = await discardAmbiguousDesktopDelta(storage);
    expect(discarded).toBe(true);
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect(puts).toBe(1);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    expect(files.has(DELTA_FILE)).toBe(false);
    await flushDesktopDeltaWrites();

    // Foreign held/recovery bytes are never touched by discard on another owner.
    const foreign = new TextEncoder().encode(JSON.stringify({
      ownerDigest: 'web-cookie:foreign-owner',
      opened: [{ address: 'pub:/pub/texture/foreign', kind: 'reader', title: 'Foreign', opener: 'radio:', pinned: false }],
      closed: [], pinned: [], focused: 'pub:/pub/texture/foreign', frameOps: [], stageFocus: null, seq: 3, held: true,
    }));
    files.set(DESK_SYNC_HELD_FILE, foreign);
    files.set(DESK_SYNC_RECOVERY_FILE, foreign);
    files.delete(P.PAGES_FILE);
    files.delete(DESK_FRAMES_FILE);
    expect(await discardAmbiguousDesktopDelta(storage)).toBe(false);
    expect(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!)).toBe(new TextDecoder().decode(foreign));
    expect(new TextDecoder().decode(files.get(DESK_SYNC_RECOVERY_FILE)!)).toBe(new TextDecoder().decode(foreign));
    await wipeDesktopSync(storage);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
  });
});

describe('Shared Exact desktop sync: separate inflight recovery, held slot, and live pending', () => {
  const DELTA_FILE = 'app:/data/desk-sync-delta.json';
  const tok = (n: number) => `sha256:${n.toString(16).padStart(64, '0')}`;
  const desktop = (extra: Record<string, unknown> = {}) => ({
    owner_id: 'u-sep',
    desktop_id: 'primary',
    active_window_id: 'radio:',
    windows: [
      exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
      exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
    ],
    ...extra,
  });

  test('uncertain PUT failures retain durable inflight; edit X during PUT stays live pending and both push after reconciliation', async () => {
    const modes = ['network', 'abort', '503', 'non-json'] as const;
    for (let i = 0; i < modes.length; i += 1) {
      const mode = modes[i];
      P.forget();
      resetDesktopSyncForTest();
      const key = `choir_sk_test-sep-uncertain-${mode}`;
      bindSignedIn(key, `comp-sep-uncertain-${mode}`);
      const { storage, files } = memStorage();
      let serverRevision = tok(1);
      let serverDesktop: Record<string, any> = desktop({ owner_id: `u-sep-${i}` });
      let puts = 0;
      let failFirstPut = true;
      let releasePut!: () => void;
      let putStarted!: () => void;
      const putGate = new Promise<void>((r) => { releasePut = r; });
      const started = new Promise<void>((r) => { putStarted = r; });
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') {
          puts += 1;
          const body = JSON.parse(String(init.body));
          if (failFirstPut) {
            failFirstPut = false;
            putStarted();
            await putGate;
            if (mode === 'network') throw new Error('network: down');
            if (mode === 'abort') throw Object.assign(new Error('aborted'), { name: 'AbortError' });
            if (mode === '503') return new Response('{"error":"down"}', { status: 503 });
            return new Response('not json', { status: 200 });
          }
          expect(body.expected_revision).toBe(serverRevision);
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(2);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;

      await P.syncPagesFromServer(storage);
      await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
      const epochBefore = desktopSyncEpoch();
      const snapBefore = desktopSnapshotRevision();
      const cacheBefore = new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!);
      const pushP = P.syncPagesToServer(storage, { allowWebProbe: false });
      await started;
      // Newer edit X arrives while W's PUT is in flight.
      await P.pagesOpen(storage, 'pub:/pub/texture/x-during-put', 'X');
      await flushDesktopDeltaWrites();
      releasePut();
      const out = await pushP;
      expect(out.ok).toBe(false);
      expect(puts).toBe(1);
      expect(desktopSyncEpoch()).toBe(epochBefore);
      expect(desktopSnapshotRevision()).toBe(snapBefore);
      expect(new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!)).toBe(cacheBefore);
      expect(hasPendingDesktopDelta()).toBe(true);
      expect(desktopHasAmbiguousDelta()).toBe(false);
      await flushDesktopDeltaWrites();
      const recovery = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_RECOVERY_FILE)!));
      expect(recovery.ownerDigest).toBe(sha256(key));
      expect(recovery.baseRevision).toBe(tok(1));
      expect(recovery.delta.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');
      expect(recovery.delta.opened.map((p: { address: string }) => p.address)).not.toContain('pub:/pub/texture/x-during-put');
      const live = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
      expect(live.ownerDigest).toBe(sha256(key));
      expect(live.opened.map((p: { address: string }) => p.address)).toContain('pub:/pub/texture/x-during-put');
      expect(live.opened.map((p: { address: string }) => p.address)).not.toContain('mailbox:inbox');

      // Next push reconciles unchanged base: W retries alone with a conditional PUT, X stays live pending and pushes after.
      const retry = await P.syncPagesToServer(storage, { allowWebProbe: false });
      expect(retry.ok).toBe(true);
      expect(puts).toBe(3);
      expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);
      expect(serverDesktop.windows.some((w: any) => w.window_id === 'pub:/pub/texture/x-during-put')).toBe(true);
      await flushDesktopDeltaWrites();
      expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
      expect(files.has(DELTA_FILE)).toBe(false);
      expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
      expect(desktopHasAmbiguousDelta()).toBe(false);
    }
  });

  test('reload after uncertain PUT with failed GET retains inflight; later absorbed GET clears it with no replay PUT', async () => {
    const key = 'choir_sk_test-sep-reload-get-fail';
    bindSignedIn(key, 'comp-sep-reload-get-fail');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-sep-reload' });
    let puts = 0;
    let getFails = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        // The ACK is invalid and the immediate reconcile GET fails too.
        getFails = true;
        return new Response(JSON.stringify({ ok: true }), { status: 200 });
      }
      if (getFails) return new Response('{"error":"down"}', { status: 503 });
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    const out = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(out.ok).toBe(false);
    expect(puts).toBe(1);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(true);

    // Reload; GET fails before reconciliation.
    P.forget();
    resetDesktopSyncForTest();
    getFails = true;
    const failed = await P.syncPagesFromServer(storage);
    expect(failed.ok).toBe(false);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(true);
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect(puts).toBe(1);

    // GET recovers: server already has W (absorbed) -> clear inflight, commit fresh remote, no replay PUT.
    getFails = false;
    const recovered = await P.syncPagesFromServer(storage);
    expect(recovered.ok).toBe(true);
    expect(puts).toBe(1);
    expect(cachedRemoteDesktop()?.remote.revision).toBe(tok(2));
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('mailbox:inbox');
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    expect(files.has(DELTA_FILE)).toBe(false);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
  });

  test('old-server/missing revision after uncertain inflight quarantines sent as held, commits read authority without delta, sends no PUT', async () => {
    const key = 'choir_sk_test-sep-old-server-inflight';
    bindSignedIn(key, 'comp-sep-old-server-inflight');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-sep-old' });
    let puts = 0;
    let oldServer = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        // Uncertain network failure: inflight record must be retained durably.
        throw new Error('network: down');
      }
      if (oldServer) {
        // Old binary: no revision field, and W is absent.
        return new Response(JSON.stringify({ ...serverDesktop }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    const out = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(out.ok).toBe(false);
    expect(puts).toBe(1);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(true);

    // Next push sees old server/missing revision: sent becomes held, fresh remote committed without delta, no PUT.
    oldServer = true;
    const next = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(next.ok).toBe(false);
    expect(puts).toBe(1);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(hasPendingDesktopDelta()).toBe(false);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
    expect(cachedRemoteDesktop()?.remote.revision).toBe('');
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    expect(files.has(DELTA_FILE)).toBe(false);
    const held = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!));
    expect(held.ownerDigest).toBe(sha256(key));
    expect(held.held).toBe(true);
    expect(held.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');
  });

  test('absorption checks sent operations only: unrelated B focus/move does not false-quarantine', async () => {
    const key = 'choir_sk_test-sep-absorbed-unrelated';
    bindSignedIn(key, 'comp-sep-absorbed-unrelated');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-sep-absorbed' });
    let puts = 0;
    let bChanged = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true }), { status: 200 });
      }
      if (!bChanged && puts === 1) {
        bChanged = true;
        // B moves paper:front and focuses it, while A's opened W remains present.
        serverDesktop = {
          ...serverDesktop,
          active_window_id: 'paper:front',
          windows: (serverDesktop.windows as any[]).map((w) => w.window_id === 'paper:front'
            ? { ...w, geometry: { ...w.geometry, x: 333, y: 222 } }
            : w),
        };
        serverRevision = tok(3);
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    const out = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(out.ok).toBe(true);
    expect(puts).toBe(1);
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect(cachedRemoteDesktop()?.remote.revision).toBe(tok(3));
    expect(cachedRemoteDesktop()?.remote.byAddress.has('mailbox:inbox')).toBe(true);
    expect(cachedRemoteDesktop()?.remote.byAddress.get('paper:front')?.geometry).toEqual({ x: 333, y: 222, width: 600, height: 460 });
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    expect(files.has(DELTA_FILE)).toBe(false);
  });

  test('newer X during ambiguous W PUT stays live pending and pushes conditionally; discard clears only held W', async () => {
    const key = 'choir_sk_test-sep-ambiguous-x';
    bindSignedIn(key, 'comp-sep-ambiguous-x');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-sep-ambiguous-x' });
    let puts = 0;
    let releasePut!: () => void;
    let putStarted!: () => void;
    const putGate = new Promise<void>((r) => { releasePut = r; });
    const started = new Promise<void>((r) => { putStarted = r; });
    let bClosed = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        if (puts === 1) {
          putStarted();
          await putGate;
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(2);
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        expect(body.expected_revision).toBe(tok(3));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(4);
        return new Response(JSON.stringify({ ok: true, revision: tok(4) }), { status: 200 });
      }
      if (!bClosed && puts === 1) {
        bClosed = true;
        // B closes W before reconciliation GET.
        serverDesktop = {
          ...serverDesktop,
          windows: (serverDesktop.windows as any[]).filter((w) => w.window_id !== 'mailbox:inbox'),
        };
        serverRevision = tok(3);
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    const pushP = P.syncPagesToServer(storage, { allowWebProbe: false });
    await started;
    // Newer X opened while W's PUT is in flight.
    await P.pagesOpen(storage, 'pub:/pub/texture/x-newer', 'X Newer');
    await flushDesktopDeltaWrites();
    releasePut();
    const out = await pushP;
    expect(out.ok).toBe(false);
    expect(puts).toBe(2); // W PUT, then X conditional PUT; no W replay
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'pub:/pub/texture/x-newer')).toBe(true);
    expect(cachedRemoteDesktop()?.remote.revision).toBe(tok(4));
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('pub:/pub/texture/x-newer');
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(hasPendingDesktopDelta()).toBe(false);
    await flushDesktopDeltaWrites();
    expect(files.has(DELTA_FILE)).toBe(false);
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    const held = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!));
    expect(held.held).toBe(true);
    expect(held.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');
    expect(held.opened.map((p: { address: string }) => p.address)).not.toContain('pub:/pub/texture/x-newer');

    // Discard clears only held W; newer X remains on server and pages.
    expect(await discardAmbiguousDesktopDelta(storage)).toBe(true);
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect(puts).toBe(2);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'pub:/pub/texture/x-newer')).toBe(true);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('pub:/pub/texture/x-newer');
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
  });

  test('reapply merges held W into live newer X and pushes both conditionally; newer edits never lost', async () => {
    const key = 'choir_sk_test-sep-reapply-x';
    bindSignedIn(key, 'comp-sep-reapply-x');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-sep-reapply-x' });
    let puts = 0;
    let closeW = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        if (puts === 1) {
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(2);
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        expect(body.expected_revision).toBe(tok(3));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(4);
        return new Response(JSON.stringify({ ok: true, revision: tok(4) }), { status: 200 });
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
    // Newer X opened after held W; do not push it yet, reapply explicitly merges W (older) + X (newer).
    await P.pagesOpen(storage, 'pub:/pub/texture/x-after-held', 'X After Held');
    await flushDesktopDeltaWrites();
    expect(files.has(DELTA_FILE)).toBe(true);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);
    const reapplied = await reapplyAmbiguousDesktopDelta(storage);
    expect(reapplied).toBe(true);
    expect(puts).toBe(2);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'pub:/pub/texture/x-after-held')).toBe(true);
    expect(cachedRemoteDesktop()?.remote.revision).toBe(tok(4));
    await flushDesktopDeltaWrites();
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect(hasPendingDesktopDelta()).toBe(false);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    expect(files.has(DELTA_FILE)).toBe(false);
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
  });

  test('foreign recovery/held bytes are never exposed: non-strict view/actions leave them untouched, verified sync clears mismatch, wipe removes all', async () => {
    const key = 'choir_sk_test-sep-foreign';
    bindSignedIn(key, 'comp-sep-foreign');
    const { storage, files } = memStorage();
    const foreign = new TextEncoder().encode(JSON.stringify({
      ownerDigest: 'web-cookie:foreign-owner',
      baseRevision: tok(9),
      delta: {
        ownerDigest: 'web-cookie:foreign-owner', opened: [], closed: ['pub:/pub/texture/foreign'],
        pinned: [], focused: '', frameOps: [], stageFocus: null, seq: 2, held: false,
      },
      opened: [{ address: 'pub:/pub/texture/foreign', kind: 'reader', title: 'Foreign', opener: 'radio:', pinned: false }],
      closed: [], pinned: [], focused: 'pub:/pub/texture/foreign', frameOps: [], stageFocus: null, seq: 2, held: true,
    }));
    files.set(DESK_SYNC_RECOVERY_FILE, foreign);
    files.set(DESK_SYNC_HELD_FILE, foreign);
    // Non-strict view/actions do not expose or delete another owner's bytes, and do not latch hydration.
    expect(await desktopSyncRecoveryView(storage)).toEqual({ active: false, message: '', scope: '' });
    expect(desktopAmbiguousNotice().active).toBe(false);
    expect(await discardAmbiguousDesktopDelta(storage)).toBe(false);
    expect(await reapplyAmbiguousDesktopDelta(storage)).toBe(false);
    expect(new TextDecoder().decode(files.get(DESK_SYNC_RECOVERY_FILE)!)).toBe(new TextDecoder().decode(foreign));
    expect(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!)).toBe(new TextDecoder().decode(foreign));
    // Verified pull applies the normal owner rule: mismatched recovery/held are removed, never loaded or shown.
    await P.syncPagesFromServer(storage);
    expect(await desktopSyncRecoveryView(storage)).toEqual({ active: false, message: '', scope: '' });
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('pub:/pub/texture/foreign');
    // Wipe removes all three (including bytes written by any owner).
    files.set(DESK_SYNC_RECOVERY_FILE, foreign);
    files.set(DESK_SYNC_HELD_FILE, foreign);
    await wipeDesktopSync(storage);
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    expect(files.has(DELTA_FILE)).toBe(false);
  });
});

describe('Shared Exact desktop sync app.ts source wiring', () => {
  const tok = (n: number) => `sha256:${n.toString(16).padStart(64, '0')}`;
  test('app.ts grants and sources expose recovery view plus explicit discard/reapply for verified owner', async () => {
    const key = 'choir_sk_test-app-recovery';
    const owner = sha256(key);
    bindSignedIn(key, 'comp-app-recovery');
    const { storage, files } = memStorage();
    const { answer } = await import('./app.ts');
    const { resetSettled } = await import('./account.ts');
    resetSettled();
    const store = {
      get: (name: string) => name === 'choir.key' ? key : name === 'choir.key-id' ? 'key-id-app' : name === 'choir.computer-id' ? 'comp-app-recovery' : null,
      set: () => {},
      forget: () => {},
    };
    const native = {
      available: true,
      later: async (r: { op: string }) => {
        if (r.op === 'keystate') return { state: 'present' };
        if (r.op === 'session') return { found: true, value: key, computerId: 'comp-app-recovery' };
        return { ok: true };
      },
    };
    const held = {
      ownerDigest: owner,
      opened: [{ address: 'mailbox:inbox', kind: 'mailbox', title: 'Mail', opener: 'radio:', pinned: false }],
      closed: [], pinned: [], focused: 'mailbox:inbox', frameOps: [], stageFocus: null, seq: 1, held: true,
    };
    files.set(DESK_SYNC_HELD_FILE, new TextEncoder().encode(JSON.stringify(held)));
    confirmVerifiedLocalOwner(owner);
    const view = await answer('desktopSyncRecoveryView', [0], store as never, storage, native as never);
    expect(view).toEqual({ active: true, message: DESKTOP_SYNC_AMBIGUOUS_MESSAGE, scope: DESKTOP_SYNC_AMBIGUOUS_SCOPE });
    const discarded = await answer('desktopSyncDiscardRun', ['signedIn'], store as never, storage, native as never);
    expect((discarded as { ok: boolean }).ok).toBe(true);
    expect(typeof (discarded as { message: unknown }).message).toBe('string');
    expect(await answer('desktopSyncRecoveryView', [0], store as never, storage, native as never)).toEqual({ active: false, message: '', scope: '' });
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);

    // Reapply source merges held into live pending and pushes conditionally.
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = {
      owner_id: 'u-app-recovery', desktop_id: 'primary', revision: serverRevision, active_window_id: 'radio:',
      windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)],
    };
    let puts = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        expect(body.expected_revision).toBe(tok(1));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    // Simulate reload: hydration state resets, then the held file is hydrated for the verified owner.
    resetDesktopSyncForTest();
    files.set(DESK_SYNC_HELD_FILE, new TextEncoder().encode(JSON.stringify(held)));
    confirmVerifiedLocalOwner(owner);
    const reapplied = await answer('desktopSyncReapplyRun', ['signedIn'], store as never, storage, native as never);
    expect((reapplied as { ok: boolean }).ok).toBe(true);
    expect(typeof (reapplied as { message: unknown }).message).toBe('string');
    expect(puts).toBe(1);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('mailbox:inbox');
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    expect(files.has('app:/data/desk-sync-delta.json')).toBe(false);
  });
});

describe('Shared Exact desktop sync contract UI wiring pins', () => {
  test('signedout recovery card, bannerOn, keyed resource, actions and app.ts grants are wired', () => {
    const read = (file: string) => readFileSync(new URL(`./${file}`, import.meta.url), 'utf8');
    expect(DESKTOP_SYNC_AMBIGUOUS_MESSAGE).toContain('unconfirmed desktop layout change');
    expect(DESKTOP_SYNC_AMBIGUOUS_SCOPE).toContain('THIS account only');
    expect(DESKTOP_SYNC_AMBIGUOUS_SCOPE).toContain('Other accounts and devices are untouched until you choose');
    const signedout = read('signedout.contract');
    for (const id of [
      'desktop-sync-recovery',
      'desktop-sync-recovery-message',
      'desktop-sync-recovery-scope',
      'desktop-sync-recovery-discard',
      'desktop-sync-recovery-reapply',
    ]) expect(signedout).toContain(`testId="${id}"`);
    expect(signedout).toContain('text dss.message');
    expect(signedout).toContain('text dss.scope');
    expect(signedout).toContain('TextBtn(label="Discard", wide=false)');
    expect(signedout).toContain('TextBtn(label="Reapply", wide=false)');
    expect(signedout).toContain('if dss.active');
    expect(read('account.contract')).toContain('bannerOn = (acs.message != "" or dss.active)');
    const members = read('members-exactsync.contract');
    expect(members).toContain('resource dss = desktopSyncRecoveryView(`${signedOutTick}|${dsyncPullOkRev}|${pg.top}|${pg.count}|${dssTick}`)');
    expect(members).toContain('mutation dssDiscard as shape SettingsAck refreshes dss, pgs then bumpDss');
    expect(members).toContain('mutation dssReapply as shape SettingsAck refreshes dss, pgs then bumpDss');
    expect(members).toContain('send dssDiscard = desktopSyncDiscardRun(acs.state)');
    expect(members).toContain('send dssReapply = desktopSyncReapplyRun(acs.state)');
    expect(read('spine.contract')).toContain('mutation dsyncPull as shape SettingsAck refreshes pgs, dss');
    expect(read('spine.contract')).toContain('mutation dsyncPush as shape SettingsAck refreshes pgs, dss');
    const appContract = read('app.contract');
    expect(appContract).toContain('members "./members-exactsync.contract"');
    expect(appContract).toContain('\n    dss\n');
    expect(appContract).toContain('\n    desktopSyncDiscard\n');
    expect(appContract).toContain('\n    desktopSyncReapply\n');
    const types = read('desktop-sync-types.contract');
    expect(types).toContain('shape DesktopSyncNotice');
    expect(types).toContain('active: bool');
    expect(types).toContain('message: string');
    expect(types).toContain('scope: string');
    const appSrc = read('app.ts');
    expect(appSrc).toContain('fs.read app:/data/desk-sync-recovery.json');
    expect(appSrc).toContain('fs.write app:/data/desk-sync-recovery.json');
    expect(appSrc).toContain('fs.read app:/data/desk-sync-held.json');
    expect(appSrc).toContain('fs.write app:/data/desk-sync-held.json');
    expect(appSrc).toContain('desktopSyncRecoveryView:');
    expect(appSrc).toContain('desktopSyncDiscardRun:');
    expect(appSrc).toContain('desktopSyncReapplyRun:');
  });
});

describe('Shared Exact desktop sync: absorbed X, discard-only-held, and frameOps absorption', () => {
  const tok = (n: number) => `sha256:${n.toString(16).padStart(64, '0')}`;
  const desktop = (extra: Record<string, unknown> = {}) => ({
    owner_id: 'u-extra',
    desktop_id: 'primary',
    active_window_id: 'radio:',
    windows: [
      exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
      exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
    ],
    ...extra,
  });

  test('absorbed W clears sent and pushes newer X conditionally with no replay of W', async () => {
    const key = 'choir_sk_test-extra-absorbed-x';
    bindSignedIn(key, 'comp-extra-absorbed-x');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-extra-absorbed-x' });
    let puts = 0;
    let releasePut!: () => void;
    let putStarted!: () => void;
    const putGate = new Promise<void>((r) => { releasePut = r; });
    const started = new Promise<void>((r) => { putStarted = r; });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        if (puts === 1) {
          putStarted();
          await putGate;
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(2);
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        expect(body.expected_revision).toBe(tok(2));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(3);
        return new Response(JSON.stringify({ ok: true, revision: tok(3) }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage);
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    const pushP = P.syncPagesToServer(storage, { allowWebProbe: false });
    await started;
    await P.pagesOpen(storage, 'pub:/pub/texture/x-absorbed', 'X Absorbed');
    await flushDesktopDeltaWrites();
    releasePut();
    const out = await pushP;
    expect(out.ok).toBe(true);
    expect(puts).toBe(2); // W PUT, then X conditional PUT; sent W not replayed
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'pub:/pub/texture/x-absorbed')).toBe(true);
    expect(cachedRemoteDesktop()?.remote.revision).toBe(tok(3));
    await flushDesktopDeltaWrites();
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    expect(files.has('app:/data/desk-sync-delta.json')).toBe(false);
  });

  test('discard clears only held W while newer live X stays pending and pushes on the next sync', async () => {
    const key = 'choir_sk_test-extra-discard-x';
    bindSignedIn(key, 'comp-extra-discard-x');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-extra-discard-x' });
    let puts = 0;
    let closeW = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        if (puts === 1) {
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(2);
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        expect(body.expected_revision).toBe(tok(3));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(4);
        return new Response(JSON.stringify({ ok: true, revision: tok(4) }), { status: 200 });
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
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await P.pagesOpen(storage, 'pub:/pub/texture/x-pending-after-discard', 'X Pending');
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);
    expect(files.has('app:/data/desk-sync-delta.json')).toBe(true);
    expect(await discardAmbiguousDesktopDelta(storage)).toBe(true);
    expect(desktopHasAmbiguousDelta()).toBe(false);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    expect(files.has('app:/data/desk-sync-delta.json')).toBe(true);
    expect(hasPendingDesktopDelta()).toBe(true);
    // Newer live X still syncs independently after held W is discarded.
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    expect(puts).toBe(2);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'pub:/pub/texture/x-pending-after-discard')).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    await flushDesktopDeltaWrites();
    expect(files.has('app:/data/desk-sync-delta.json')).toBe(false);
  });

  test('frameOps absorption requires geometry/mode match and ignores unrelated moves; same-window conflict quarantines', async () => {
    for (const conflict of [false, true]) {
      P.forget();
      resetDesktopSyncForTest();
      const key = `choir_sk_test-extra-frameops-${conflict ? 'conflict' : 'absorbed'}`;
      bindSignedIn(key, `comp-extra-frameops-${conflict ? 'conflict' : 'absorbed'}`);
      const { storage, files } = memStorage();
      let serverRevision = tok(1);
      let serverDesktop: Record<string, any> = desktop({ owner_id: `u-extra-frameops-${conflict}` });
      let puts = 0;
      let bMoved = false;
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') {
          puts += 1;
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(2);
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        if (!bMoved && puts === 1) {
          bMoved = true;
          if (conflict) {
            // B moves the same window differently before reconciliation.
            serverDesktop = {
              ...serverDesktop,
              windows: (serverDesktop.windows as any[]).map((w) => w.window_id === 'paper:front'
                ? { ...w, geometry: { ...w.geometry, x: 444, y: 333 } }
                : w),
            };
            serverRevision = tok(3);
          } else {
            // B moves/focuses an unrelated window; A's frameOp on paper:front still matches.
            serverDesktop = {
              ...serverDesktop,
              active_window_id: 'radio:',
              windows: (serverDesktop.windows as any[]).map((w) => w.window_id === 'radio:'
                ? { ...w, geometry: { ...w.geometry, x: 222, y: 111 } }
                : w),
            };
            serverRevision = tok(3);
          }
        }
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      await P.syncPagesFromServer(storage);
      // A moves paper:front to 300,90 (frameOp).
      await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
      // Trigger a desk frameOp on paper:front through web-stage commit.
      const session = desktopSession(storage);
      const stage = await session.restore(DESK, true);
      await session.commit(stage, DESK, { appliedToken: 1 });
      await session.commit({
        ...stage,
        frames: stage.frames.map((f) => f.address === 'paper:front' ? { ...f, x: 300, y: 90 } : f),
        focus: 'paper:front',
      }, DESK, { appliedToken: 1 });
      const out = await P.syncPagesToServer(storage, { allowWebProbe: false });
      if (conflict) {
        expect(out.ok).toBe(false);
        expect(desktopHasAmbiguousDelta()).toBe(true);
        expect(puts).toBe(1);
      } else {
        expect(out.ok).toBe(true);
        expect(desktopHasAmbiguousDelta()).toBe(false);
        expect(puts).toBe(1);
        expect(cachedRemoteDesktop()?.remote.byAddress.get('paper:front')?.geometry).toEqual({ x: 300, y: 90, width: 600, height: 460 });
      }
      await flushDesktopDeltaWrites();
      expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    }
  });

  test('a concurrent pull during an in-flight PUT does not clear inflight; invalid ACK + B closing W holds W with no second PUT', async () => {
    bindSignedIn('choir_sk_test-put-pull-race', 'comp-put-pull-race');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-put-pull-race' });
    let puts = 0;
    let releasePut!: () => void;
    let putStarted!: () => void;
    const putGate = new Promise<void>((r) => { releasePut = r; });
    const started = new Promise<void>((r) => { putStarted = r; });
    let closeBeforeGet = false;
    let bClosed = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        if (puts === 1) {
          putStarted();
          await putGate;
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(2);
          // Accepted but no valid revision in the ACK.
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(4);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      if (closeBeforeGet && puts === 1 && !bClosed) {
        bClosed = true;
        serverDesktop = {
          ...serverDesktop,
          windows: (serverDesktop.windows as any[]).filter((w) => w.window_id !== 'mailbox:inbox'),
        };
        serverRevision = tok(3);
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    const pushP = P.syncPagesToServer(storage, { allowWebProbe: false });
    await started;
    // A concurrent pull while PUT is actually in flight must not treat the pre-PUT GET as proof W failed.
    const during = await pullDesktopState(storage, { force: true, allowWebProbe: false });
    expect(during).not.toBeNull();
    closeBeforeGet = true;
    releasePut();
    const out = await pushP;
    expect(out.ok).toBe(false);
    expect(puts).toBe(1);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
  });

  test('reload with uncertain inflight W + live X under old/missing-revision server: W held, X stays visible and syncs after upgrade without replaying W', async () => {
    bindSignedIn('choir_sk_test-inflight-x-old', 'comp-inflight-x-old');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-inflight-x-old' });
    let puts = 0;
    let failGet = false;
    let oldServer = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        expect(body.expected_revision).toBe(serverRevision);
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        if (puts === 1) {
          serverRevision = tok(2);
          failGet = true;
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        serverRevision = tok(6);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      if (failGet) return new Response('{"error":"down"}', { status: 503 });
      if (oldServer) {
        const { revision: _drop, ...noRevision } = serverDesktop;
        return new Response(JSON.stringify(noRevision), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    const first = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(first.ok).toBe(false);
    expect(puts).toBe(1);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(true);
    // Newer independent X arrives while W is still inflight/unreconciled.
    await P.pagesOpen(storage, 'pub:/pub/texture/x-visible', 'X Visible');
    await flushDesktopDeltaWrites();
    expect(files.has('app:/data/desk-sync-delta.json')).toBe(true);

    // Reload against an old server without revision: W becomes held (rollback ambiguity), and live X must stay visible and durable.
    P.forget();
    resetDesktopSyncForTest();
    failGet = false;
    oldServer = true;
    // Simulate rollback/uncertain old state without W or X.
    serverDesktop = {
      ...serverDesktop,
      windows: (serverDesktop.windows as any[]).filter((w) => w.window_id !== 'mailbox:inbox' && w.window_id !== 'pub:/pub/texture/x-visible'),
      revision: '',
    };
    const pulled = await P.syncPagesFromServer(storage, { allowWebProbe: false });
    expect(pulled.ok).toBe(true);
    expect(puts).toBe(1);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('pub:/pub/texture/x-visible');
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
    expect(hasPendingDesktopDelta()).toBe(true);
    await flushDesktopDeltaWrites();
    expect(files.has('app:/data/desk-sync-delta.json')).toBe(true);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);

    // Server upgrades to a valid revision: only live X is pushed (expected fresh revision), held W stays held, no replay of W.
    oldServer = false;
    serverRevision = tok(5);
    const upgraded = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(upgraded.ok).toBe(true);
    expect(puts).toBe(2);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'pub:/pub/texture/x-visible')).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('pub:/pub/texture/x-visible');
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
  });

  test('recovery view before pull with foreign recovery/held bytes neither latches nor blocks own held persistence; strict pull clears mismatch', async () => {
    const key = 'choir_sk_test-foreign-then-own';
    const owner = sha256(key);
    bindSignedIn(key, 'comp-foreign-then-own');
    const { storage, files } = memStorage();
    const foreign = new TextEncoder().encode(JSON.stringify({
      ownerDigest: 'web-cookie:foreign-owner',
      baseRevision: tok(9),
      delta: {
        ownerDigest: 'web-cookie:foreign-owner', opened: [], closed: ['pub:/pub/texture/foreign'],
        pinned: [], focused: '', frameOps: [], stageFocus: null, seq: 2, held: false,
      },
      opened: [{ address: 'pub:/pub/texture/foreign', kind: 'reader', title: 'Foreign', opener: 'radio:', pinned: false }],
      closed: [], pinned: [], focused: 'pub:/pub/texture/foreign', frameOps: [], stageFocus: null, seq: 2, held: true,
    }));
    files.set(DESK_SYNC_RECOVERY_FILE, foreign);
    files.set(DESK_SYNC_HELD_FILE, foreign);
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-foreign-then-own' });
    let puts = 0;
    let closeW = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        closeW = true;
        return new Response(JSON.stringify({ ok: true }), { status: 200 });
      }
      if (closeW && puts === 1) {
        closeW = false;
        serverDesktop = { ...serverDesktop, windows: (serverDesktop.windows as any[]).filter((w) => w.window_id !== 'mailbox:inbox') };
        serverRevision = tok(3);
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    expect(await desktopSyncRecoveryView(storage)).toEqual({ active: false, message: '', scope: '' });
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    const out = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(out.ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    await flushDesktopDeltaWrites();
    const held = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!));
    expect(held.ownerDigest).toBe(owner);
    expect(held.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');
    expect(held.opened.map((p: { address: string }) => p.address)).not.toContain('pub:/pub/texture/foreign');
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);

    P.forget();
    resetDesktopSyncForTest();
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    expect(await desktopSyncRecoveryView(storage)).toEqual({
      active: true, message: DESKTOP_SYNC_AMBIGUOUS_MESSAGE, scope: DESKTOP_SYNC_AMBIGUOUS_SCOPE,
    });
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('pub:/pub/texture/foreign');
  });

  test('pre-PUT recovery write failure aborts before any PUT and restores durable live W', async () => {
    bindSignedIn('choir_sk_test-preput-write-fail', 'comp-preput-write-fail');
    const files = new Map<string, Uint8Array>();
    let failRecoveryWrite = false;
    const storage = {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return b.slice().buffer; },
        atomicWriteFile: async (p: string, d: Uint8Array) => {
          if (failRecoveryWrite && p === DESK_SYNC_RECOVERY_FILE) throw new Error('disk full');
          files.set(p, d.slice());
        },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return { size: b.byteLength, modifiedMs: 0 }; },
      },
    } as never;
    const serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-preput-write-fail' });
    let puts = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') { puts += 1; return new Response(JSON.stringify({ ok: true, revision: tok(2) }), { status: 200 }); }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await flushDesktopDeltaWrites();
    const epochBefore = desktopSyncEpoch();
    const snapBefore = desktopSnapshotRevision();
    const cacheBefore = new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!);
    failRecoveryWrite = true;
    const out = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(out.ok).toBe(false);
    expect(puts).toBe(0);
    expect(desktopSyncEpoch()).toBe(epochBefore);
    expect(desktopSnapshotRevision()).toBe(snapBefore);
    expect(new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!)).toBe(cacheBefore);
    expect(hasPendingDesktopDelta()).toBe(true);
    expect(desktopHasAmbiguousDelta()).toBe(false);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    const live = JSON.parse(new TextDecoder().decode(files.get('app:/data/desk-sync-delta.json')!));
    expect(live.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');
    failRecoveryWrite = false;
    const retry = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(retry.ok).toBe(true);
    expect(puts).toBe(1);
  });

  test('pinning a window that B closes before reconciliation is ambiguous held, not silently absorbed', async () => {
    bindSignedIn('choir_sk_test-pin-absent', 'comp-pin-absent');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-pin-absent' });
    let puts = 0;
    let closePaper = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        closePaper = true;
        return new Response(JSON.stringify({ ok: true }), { status: 200 });
      }
      if (closePaper && puts === 1) {
        closePaper = false;
        serverDesktop = { ...serverDesktop, windows: (serverDesktop.windows as any[]).filter((w) => w.window_id !== 'paper:front') };
        serverRevision = tok(3);
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesPin(storage, 'paper:front');
    await flushDesktopDeltaWrites();
    const out = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(out.ok).toBe(false);
    expect(puts).toBe(1);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('paper:front');
    await flushDesktopDeltaWrites();
    const held = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!));
    expect(held.pinned).toEqual(expect.arrayContaining([['paper:front', true]]));
  });

  test('discardDesktopRecovery clears held W, keeps and conditionally syncs live X, and leaves pages showing X only', async () => {
    bindSignedIn('choir_sk_test-discard-wrapper-x', 'comp-discard-wrapper-x');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-discard-wrapper-x' });
    let puts = 0;
    let closeW = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        if (puts === 1) {
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(2);
          closeW = true;
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        expect(body.expected_revision).toBe(tok(3));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(4);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      if (closeW && puts === 1) {
        closeW = false;
        serverDesktop = { ...serverDesktop, windows: (serverDesktop.windows as any[]).filter((w) => w.window_id !== 'mailbox:inbox') };
        serverRevision = tok(3);
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    await P.pagesOpen(storage, 'pub:/pub/texture/x-discard-wrapper', 'X Discard');
    await flushDesktopDeltaWrites();
    expect(files.has('app:/data/desk-sync-delta.json')).toBe(true);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);
    expect(await P.discardDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
    expect(puts).toBe(2);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'pub:/pub/texture/x-discard-wrapper')).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('pub:/pub/texture/x-discard-wrapper');
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    expect(files.has('app:/data/desk-sync-delta.json')).toBe(false);
  });

  test('non-strict view with foreign live bytes cannot make discard/reapply resurrect the held file', async () => {
    const key = 'choir_sk_test-nonstrict-discard-reapply';
    const owner = sha256(key);
    bindSignedIn(key, 'comp-nonstrict-discard-reapply');
    const { storage, files } = memStorage();
    const enc = new TextEncoder();
    const heldOwn = {
      ownerDigest: owner,
      opened: [{ address: 'mailbox:inbox', kind: 'mailbox', title: 'Mail', opener: 'radio:', pinned: false }],
      closed: [], pinned: [], focused: 'mailbox:inbox', frameOps: [], stageFocus: null, seq: 1, held: true,
    };
    const foreignLive = {
      ownerDigest: 'web-cookie:foreign-owner',
      opened: [{ address: 'pub:/pub/texture/foreign', kind: 'reader', title: 'Foreign', opener: 'radio:', pinned: false }],
      closed: [], pinned: [], focused: 'pub:/pub/texture/foreign', frameOps: [], stageFocus: null, seq: 2, held: false,
    };
    files.set(DESK_SYNC_HELD_FILE, enc.encode(JSON.stringify(heldOwn)));
    files.set('app:/data/desk-sync-delta.json', enc.encode(JSON.stringify(foreignLive)));
    confirmVerifiedLocalOwner(owner);
    expect((await desktopSyncRecoveryView(storage)).active).toBe(true);
    expect(await discardAmbiguousDesktopDelta(storage)).toBe(true);
    await flushDesktopDeltaWrites();
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    expect(files.has('app:/data/desk-sync-delta.json')).toBe(false);
    expect((await desktopSyncRecoveryView(storage)).active).toBe(false);

    // Same deferred-hydration path through explicit reapply: held clears and is not rehydrated while pushing.
    resetDesktopSyncForTest();
    confirmVerifiedLocalOwner(owner);
    files.set(DESK_SYNC_HELD_FILE, enc.encode(JSON.stringify(heldOwn)));
    files.set('app:/data/desk-sync-delta.json', enc.encode(JSON.stringify(foreignLive)));
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-nonstrict-discard-reapply' });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    expect((await desktopSyncRecoveryView(storage)).active).toBe(true);
    expect(await reapplyAmbiguousDesktopDelta(storage, { allowWebProbe: false })).toBe(true);
    await flushDesktopDeltaWrites();
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    expect(files.has('app:/data/desk-sync-delta.json')).toBe(false);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'pub:/pub/texture/foreign')).toBe(false);
  });

  test('a pre-PUT pull GET answered after an uncertain PUT settles is stale and cannot replay W after B closes it', async () => {
    bindSignedIn('choir_sk_test-preput-pull-stale', 'comp-preput-pull-stale');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-preput-pull-stale' });
    let puts = 0;
    let holdNextGet = false;
    let releaseGet!: () => void;
    let getHeld!: () => void;
    const getGate = new Promise<void>((r) => { releaseGet = r; });
    const getStarted = new Promise<void>((r) => { getHeld = r; });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        expect(body.expected_revision).toBe(tok(1));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        // PUT accepted by the server, ACK lost to 503.
        return new Response('boom', { status: 503 });
      }
      const snapshot = JSON.stringify({ ...serverDesktop, revision: serverRevision });
      if (holdNextGet) {
        holdNextGet = false;
        getHeld();
        await getGate;
      }
      return new Response(snapshot, { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    holdNextGet = true;
    const pull = P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await getStarted;
    const push = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(push.ok).toBe(false);
    expect(puts).toBe(1);
    // B closes W after the uncertain PUT, before the old pre-PUT GET response arrives.
    serverDesktop = { ...serverDesktop, windows: (serverDesktop.windows as any[]).filter((w) => w.window_id !== 'mailbox:inbox') };
    serverRevision = tok(3);
    releaseGet();
    await pull;
    expect(puts).toBe(1); // old GET must not classify the record or retry W
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(true);
    // A fresh push reconciles the retained record: changed incompatible remote becomes held, no second PUT.
    const reconciled = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(reconciled.ok).toBe(false);
    expect(puts).toBe(1);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);
  });

  test('three overlapping push callers never have two PUTs outstanding over the single recovery record', async () => {
    bindSignedIn('choir_sk_test-single-flight-recovery', 'comp-single-flight-recovery');
    const { storage } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-single-flight-recovery' });
    let puts = 0;
    let outstanding = 0;
    let maxOutstanding = 0;
    let firstStarted!: () => void;
    let releaseFirst!: () => void;
    const started = new Promise<void>((r) => { firstStarted = r; });
    const firstGate = new Promise<void>((r) => { releaseFirst = r; });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const n = ++puts;
        outstanding += 1;
        maxOutstanding = Math.max(maxOutstanding, outstanding);
        try {
          const body = JSON.parse(String(init.body));
          if (n === 1) {
            firstStarted();
            await firstGate;
            return new Response('x', { status: 503 });
          }
          await new Promise((r) => setTimeout(r, 10));
          if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(serverRevision.endsWith('1') ? 2 : 3);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        } finally {
          outstanding -= 1;
        }
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    const p1 = P.syncPagesToServer(storage, { allowWebProbe: false });
    await started;
    const p2 = P.syncPagesToServer(storage, { allowWebProbe: false });
    const p3 = P.syncPagesToServer(storage, { allowWebProbe: false });
    await new Promise((r) => setTimeout(r, 10));
    releaseFirst();
    await Promise.all([p1, p2, p3]);
    await flushDesktopDeltaWrites();
    expect(maxOutstanding).toBe(1);
    expect(puts).toBe(2);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect(hasPendingDesktopDelta()).toBe(false);
  });

  test('later same-page open/close synced after held W supersedes held W; reapply does not reopen it', async () => {
    bindSignedIn('choir_sk_test-held-superseded-open', 'comp-held-superseded-open');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-held-superseded-open' });
    let puts = 0;
    let closeWOnGet = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        if (puts === 1) {
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(2);
          closeWOnGet = true;
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        expect(body.expected_revision).toBe(serverRevision);
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(serverRevision === tok(3) ? 4 : 5);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      if (closeWOnGet && puts === 1) {
        closeWOnGet = false;
        serverDesktop = { ...serverDesktop, windows: (serverDesktop.windows as any[]).filter((w) => w.window_id !== 'mailbox:inbox') };
        serverRevision = tok(3);
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(puts).toBe(1);
    // Newer intent: open W again then close it; both sync. A newer open supersedes the held open.
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);
    await P.pagesClose(storage, 'mailbox:inbox');
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    const putsBefore = puts;
    expect(await P.reapplyDesktopRecovery(storage, { allowWebProbe: false })).toBe(false);
    expect(puts).toBe(putsBefore);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
  });

  test('quarantine holds only unabsorbed sent ops; newer synced unpin is not overwritten by reapply', async () => {
    bindSignedIn('choir_sk_test-held-filter-pin', 'comp-held-filter-pin');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-held-filter-pin' });
    let puts = 0;
    let closeWOnGet = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        if (puts === 1) {
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(2);
          closeWOnGet = true;
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        expect(body.expected_revision).toBe(serverRevision);
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox') ? 4 : 5);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      if (closeWOnGet && puts === 1) {
        closeWOnGet = false;
        serverDesktop = { ...serverDesktop, windows: (serverDesktop.windows as any[]).filter((w) => w.window_id !== 'mailbox:inbox') };
        serverRevision = tok(3);
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await P.pagesPin(storage, 'paper:front'); // sent in same PUT as W's open
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    await flushDesktopDeltaWrites();
    const held = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!));
    expect(held.pinned).toEqual([]); // paper pin was absorbed and is not part of held
    expect(held.opened.map((p: { address: string }) => p.address)).toEqual(['mailbox:inbox']);
    // Newer unpin syncs while W stays held.
    await P.pagesPin(storage, 'paper:front');
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    const pinOf = () => serverDesktop.windows.find((w: any) => w.window_id === 'paper:front')?.app_context?.pinned;
    expect(pinOf()).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(await P.reapplyDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);
    expect(pinOf()).toBe(false); // reapply of held W does not re-pin paper
  });

  test('newer live edit on W during W PUT supersedes quarantining W (no held resurrection)', async () => {
    bindSignedIn('choir_sk_test-live-same-address', 'comp-live-same-address');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-live-same-address' });
    let puts = 0;
    let releasePut!: () => void;
    let putStarted!: () => void;
    const gate = new Promise<void>((r) => { releasePut = r; });
    const started = new Promise<void>((r) => { putStarted = r; });
    let closeOnGet = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        if (puts === 1) {
          putStarted();
          await gate;
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(2);
          closeOnGet = true;
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(4);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      if (closeOnGet && puts === 1) {
        closeOnGet = false;
        serverDesktop = { ...serverDesktop, windows: (serverDesktop.windows as any[]).filter((w) => w.window_id !== 'mailbox:inbox') };
        serverRevision = tok(3);
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    const pushP = P.syncPagesToServer(storage, { allowWebProbe: false });
    await started;
    // User closes W locally while W's PUT is in flight.
    await P.pagesClose(storage, 'mailbox:inbox');
    await flushDesktopDeltaWrites();
    releasePut();
    const out = await pushP;
    expect(out.ok).toBe(true); // newer close supersedes W intent; final server state matches
    expect(puts).toBe(1);
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
  });

  test('failed held write leaves recovery intact; reload re-quarantines and shows the notice', async () => {
    bindSignedIn('choir_sk_test-held-write-fail', 'comp-held-write-fail');
    const files = new Map<string, Uint8Array>();
    const fail = new Set<string>([DESK_SYNC_HELD_FILE]);
    const storage = {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return b.slice().buffer; },
        atomicWriteFile: async (p: string, d: Uint8Array) => { if (fail.has(p)) throw new Error('EIO'); files.set(p, d.slice()); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return { size: b.byteLength, modifiedMs: 0 }; },
      },
    } as never;
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-held-write-fail' });
    let puts = 0;
    let closeWOnGet = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        closeWOnGet = true;
        return new Response(JSON.stringify({ ok: true }), { status: 200 });
      }
      if (closeWOnGet && puts === 1) {
        closeWOnGet = false;
        serverDesktop = { ...serverDesktop, windows: (serverDesktop.windows as any[]).filter((w) => w.window_id !== 'mailbox:inbox') };
        serverRevision = tok(3);
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(true); // recovery kept because held write failed

    P.forget();
    resetDesktopSyncForTest();
    fail.clear();
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect((await desktopSyncRecoveryView(storage)).active).toBe(true);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    expect(puts).toBe(1);
  });

  test('a held delta larger than 32 KiB is written durably rather than silently skipped', async () => {
    bindSignedIn('choir_sk_test-held-oversize', 'comp-held-oversize');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-held-oversize' });
    let puts = 0;
    let closeLongOnGet = false;
    const longAddrs = Array.from({ length: 25 }, (_, i) => `pub:/pub/texture/${'x'.repeat(1500)}${i}`);
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        closeLongOnGet = true;
        return new Response(JSON.stringify({ ok: true }), { status: 200 });
      }
      if (closeLongOnGet && puts === 1) {
        closeLongOnGet = false;
        serverDesktop = {
          ...serverDesktop,
          windows: (serverDesktop.windows as any[]).filter((w) => w.window_id === 'radio:' || w.window_id === 'paper:front'),
        };
        serverRevision = tok(3);
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    for (const addr of longAddrs) await P.pagesOpen(storage, addr, 'Long');
    await flushDesktopDeltaWrites();
    expect(files.get('app:/data/desk-sync-delta.json')!.byteLength).toBeGreaterThan(32 * 1024);
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(puts).toBe(1);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);
    const heldBytes = files.get(DESK_SYNC_HELD_FILE)!;
    expect(heldBytes.byteLength).toBeGreaterThan(32 * 1024);
    const held = JSON.parse(new TextDecoder().decode(heldBytes));
    expect(held.opened.length).toBe(25);
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    P.forget();
    resetDesktopSyncForTest();
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect((await desktopSyncRecoveryView(storage)).active).toBe(true);
    expect(puts).toBe(1);
  });

  test('timeout then unchanged GET retry does not treat 409 as definite rejection; late commit + B close becomes held with no resurrection', async () => {
    bindSignedIn('choir_sk_test-timeout-retry-409', 'comp-timeout-retry-409');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-timeout-retry-409' });
    let puts = 0;
    let parked: any = null;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        if (puts === 1) {
          parked = body;
          throw new Error('timeout');
        }
        // Delayed PUT1 lands on the server, then B closes W before this retry is evaluated.
        if (parked) {
          serverDesktop = { ...serverDesktop, windows: parked.windows, active_window_id: parked.active_window_id };
          parked = null;
          serverRevision = tok(2);
          serverDesktop = { ...serverDesktop, windows: (serverDesktop.windows as any[]).filter((w) => w.window_id !== 'mailbox:inbox') };
          serverRevision = tok(3);
        }
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(4);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(puts).toBe(2);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
  });

  test('newer X merged into an uncertain retry returns to live pending on definite 409; only W is held and X syncs', async () => {
    bindSignedIn('choir_sk_test-retry409-live-x', 'comp-retry409-live-x');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = {
      owner_id: 'u-retry409-live-x', desktop_id: 'primary', revision: serverRevision,
      active_window_id: 'radio:', windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)],
    };
    let puts = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        if (puts === 1) throw new Error('timeout');
        if (puts === 2) {
          // Unrelated concurrent write: the retry (which carries W+X) is definitely rejected.
          serverRevision = tok(2);
          return new Response('{}', { status: 409 });
        }
        expect(body.expected_revision).toBe(tok(2));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(3);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await P.pagesOpen(storage, 'paper:front', 'X Newer');
    const out = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(out.ok).toBe(false);
    expect(puts).toBe(3);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'paper:front')).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('paper:front');
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(hasPendingDesktopDelta()).toBe(false);
    await flushDesktopDeltaWrites();
    const held = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!));
    expect(held.opened.map((p: { address: string }) => p.address)).toEqual(['mailbox:inbox']);
    expect(files.has('app:/data/desk-sync-delta.json')).toBe(false);
  });

  test('closing uncertain W with an unchanged remote sends a conditional fence PUT; late old PUT is rejected and W stays closed', async () => {
    bindSignedIn('choir_sk_test-uncertain-close-fence', 'comp-uncertain-close-fence');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-uncertain-close-fence' });
    let puts = 0;
    let parked: any = null;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        if (puts === 1) {
          parked = body;
          throw new Error('timeout');
        }
        expect(body.expected_revision).toBe(serverRevision);
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await P.pagesClose(storage, 'mailbox:inbox');
    const second = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(second.ok).toBe(true);
    expect(puts).toBe(2); // PUT1 timeout followed by conditional fence PUT2 even though its payload equals remote
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(false);
    // The delayed PUT1 carries the old base revision and is rejected by the server.
    expect(parked.expected_revision).toBe(tok(1));
    if (parked.expected_revision === serverRevision) {
      serverDesktop = { ...serverDesktop, windows: parked.windows };
      serverRevision = tok(3);
    }
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    expect(serverRevision).toBe(tok(2));
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
  });

  test('newer focus/pin on uncertain W keeps the unconfirmed open in held instead of dropping it', async () => {
    for (const op of ['focus', 'pin'] as const) {
      resetSeam();
      P.forget();
      resetDesktopSyncForTest();
      const key = `choir_sk_test-newer-${op}-open`;
      bindSignedIn(key, `comp-newer-${op}-open`);
      const { storage, files } = memStorage();
      let serverRevision = tok(1);
      let serverDesktop: Record<string, any> = {
        owner_id: `u-newer-${op}-open`, desktop_id: 'primary', revision: serverRevision,
        active_window_id: 'radio:', windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)],
      };
      let puts = 0;
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') {
          puts += 1;
          if (puts === 1) throw new Error('timeout');
          const body = JSON.parse(String(init.body));
          if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox') ? 3 : 4);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      await P.syncPagesFromServer(storage, { allowWebProbe: false });
      await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
      expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
      if (op === 'focus') await P.pagesFocus(storage, 'mailbox:inbox');
      else await P.pagesPin(storage, 'mailbox:inbox');
      serverRevision = tok(2); // unrelated remote write before retry
      await P.syncPagesToServer(storage, { allowWebProbe: false });
      await flushDesktopDeltaWrites();
      expect(desktopHasAmbiguousDelta()).toBe(true);
      const held = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!));
      expect(held.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');
      expect((await desktopSyncRecoveryView(storage)).active).toBe(true);
      expect(puts).toBe(1); // retry was classified changed; no blind second PUT
    }
  });

  test('empty remote with focus-only no-op delta finishes one GET without loop', async () => {
    bindSignedIn('choir_sk_test-empty-noop', 'comp-empty-noop');
    const { storage } = memStorage();
    let serverRevision = tok(1);
    const serverDesktop: Record<string, any> = { owner_id: 'u-empty-noop', desktop_id: 'primary', revision: serverRevision, windows: [], active_window_id: '' };
    globalThis.fetch = (async () => new Response('{}', { status: 503 })) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    await P.pagesClose(storage, 'mailbox:inbox');
    let gets = 0;
    let puts = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') { puts += 1; return new Response('{}', { status: 405 }); }
      gets += 1;
      if (gets > 20) throw new Error('GET storm');
      return new Response(JSON.stringify(serverDesktop), { status: 200 });
    }) as never;
    const out = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(out.ok).toBe(true);
    expect(puts).toBe(0);
    expect(gets).toBeLessThanOrEqual(2);
  });

  test('hydration prunes held pin when a newer unpin was made offline before the first pull; reapply stays unpinned', async () => {
    const key = 'choir_sk_test-hydrate-unpin';
    const owner = sha256(key);
    bindSignedIn(key, 'comp-hydrate-unpin');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-hydrate-unpin' });
    serverDesktop.windows = serverDesktop.windows.map((w: any) => w.window_id === 'paper:front'
      ? { ...w, app_context: { ...w.app_context, pinned: true } }
      : w);
    const pinOf = () => serverDesktop.windows.find((w: any) => w.window_id === 'paper:front')?.app_context?.pinned;
    let puts = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        if (puts === 1) {
          serverRevision = tok(2); // rev moves but pin is not applied
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(3);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    expect(pinOf()).toBe(true);
    await P.pagesPin(storage, 'paper:front'); // true -> false (held pin false, baseline true)
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await flushDesktopDeltaWrites();
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(pinOf()).toBe(true);

    // Reload offline: baseline restores local pinned=true; a newer local unpin writes pending before sync.
    P.forget();
    resetDesktopSyncForTest();
    await P.pagesView(storage);
    expect((await P.pagesView(storage)).rows.find((r) => r.address === 'paper:front')?.pinned).toBe(true);
    await P.pagesPin(storage, 'paper:front'); // newer unpin true -> false
    await flushDesktopDeltaWrites();
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await flushDesktopDeltaWrites();
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    expect(await P.reapplyDesktopRecovery(storage, { allowWebProbe: false })).toBe(false);
    expect(pinOf()).toBe(false);
  });

  test('a plain focus does not discard held pin intent', async () => {
    bindSignedIn('choir_sk_test-focus-keeps-held-pin', 'comp-focus-keeps-held-pin');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-focus-keeps-held-pin' });
    let puts = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        if (puts === 1) {
          serverRevision = tok(2);
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(3);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesPin(storage, 'paper:front');
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    await P.pagesFocus(storage, 'paper:front');
    await flushDesktopDeltaWrites();
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);
    const held = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!));
    expect(held.pinned).toEqual(expect.arrayContaining([['paper:front', true]]));
  });

  test('when held file writes keep failing, later PUT recovery preserves held fallback across reload', async () => {
    bindSignedIn('choir_sk_test-held-fallback-recovery', 'comp-held-fallback-recovery');
    const files = new Map<string, Uint8Array>();
    let failHeld = true;
    const storage = {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return b.slice().buffer; },
        atomicWriteFile: async (p: string, d: Uint8Array) => { if (p === DESK_SYNC_HELD_FILE && failHeld) throw new Error('quota'); files.set(p, d.slice()); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return { size: b.byteLength, modifiedMs: 0 }; },
      },
    } as never;
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-held-fallback-recovery' });
    let puts = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        if (puts === 1) {
          serverRevision = tok(2); // W not applied
          return new Response(JSON.stringify({ ok: true }), { status: 200 });
        }
        expect(body.expected_revision).toBe(serverRevision);
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(3);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await flushDesktopDeltaWrites();
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(true);
    // Newer X syncs via a PUT; the recovery record must not erase the only durable held copy.
    await P.pagesOpen(storage, 'paper:front', 'X');
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(true);
    const rec = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_RECOVERY_FILE)!));
    expect(rec.preservedHeld.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');
    // Reload with held write still failing: the fallback restores W held and the notice survives.
    P.forget();
    resetDesktopSyncForTest();
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect((await desktopSyncRecoveryView(storage)).active).toBe(true);
  });

  test('preservedHeld fallback replaces stale held file after a supersession deletion instead of resurrecting it', async () => {
    bindSignedIn('choir_sk_test-held-fallback-superseded', 'comp-held-fallback-superseded');
    const files = new Map<string, Uint8Array>();
    let failHeld = false;
    const storage = {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return b.slice().buffer; },
        atomicWriteFile: async (p: string, d: Uint8Array) => {
          if (p === DESK_SYNC_HELD_FILE && failHeld) throw new Error('quota');
          files.set(p, d.slice());
        },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return { size: b.byteLength, modifiedMs: 0 }; },
      },
    } as never;
    let serverRevision = tok(1);
    let nextRevision = 2;
    let rejectFirstPut = true;
    const serverDesktop: Record<string, any> = desktop({ owner_id: 'u-held-fallback-superseded' });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (rejectFirstPut) {
          rejectFirstPut = false;
          return new Response('{}', { status: 413 });
        }
        const body = JSON.parse(String(init.body));
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop.windows = body.windows; serverDesktop.active_window_id = body.active_window_id;
        serverRevision = tok(nextRevision++);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    await P.pagesOpen(storage, 'notebook:', 'N');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false); // 413 -> held W+N
    await flushDesktopDeltaWrites();
    expect(desktopHasAmbiguousDelta()).toBe(true);
    const heldOpen = () => JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!)).opened
      .map((p: { address: string }) => p.address).sort();
    expect(heldOpen()).toEqual(['mailbox:inbox', 'notebook:']);
    failHeld = true;
    // Newer live open+close supersedes held open N in memory while the held file stays stale W+N.
    await P.pagesOpen(storage, 'notebook:', 'N');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    await P.pagesClose(storage, 'notebook:');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    await flushDesktopDeltaWrites();
    const rec = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_RECOVERY_FILE)!));
    expect(rec.preservedHeld.opened.map((p: { address: string }) => p.address)).toEqual(['mailbox:inbox']);
    expect(heldOpen()).toEqual(['mailbox:inbox', 'notebook:']); // stale disk file (write failed)
    P.forget();
    resetDesktopSyncForTest();
    bindSignedIn('choir_sk_test-held-fallback-superseded', 'comp-held-fallback-superseded');
    failHeld = false;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await flushDesktopDeltaWrites();
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(await P.reapplyDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
    await flushDesktopDeltaWrites();
    expect((serverDesktop.windows as any[]).some((w) => w.window_id === 'mailbox:inbox')).toBe(true);
    expect((serverDesktop.windows as any[]).some((w) => w.window_id === 'notebook:')).toBe(false);
  });

  test('empty-delta fence recovery survives reload and rejects a late timed-out open after W was closed', async () => {
    bindSignedIn('choir_sk_test-empty-fence-reload', 'comp-empty-fence-reload');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-empty-fence-reload' });
    let mode: 'ok' | 'park' | 'down' = 'ok';
    let puts = 0;
    let parked: any = null;
    const applyBody = (body: any): boolean => {
      if (body.expected_revision !== serverRevision) return false;
      serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
      serverRevision = tok(serverRevision === tok(1) ? 2 : 3);
      return true;
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        if (mode === 'park') { parked = body; throw new Error('timeout'); }
        if (mode === 'down') throw new Error('offline');
        if (!applyBody(body)) return new Response('{}', { status: 409 });
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    mode = 'park';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await P.pagesClose(storage, 'mailbox:inbox');
    mode = 'down';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await flushDesktopDeltaWrites();
    const saved = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_RECOVERY_FILE)!));
    expect(saved.delta.opened).toEqual([]);
    expect(saved.delta.closed).toEqual([]);

    // Reload: the empty-delta recovery must decode and still owe the conditional fence PUT.
    P.forget();
    resetDesktopSyncForTest();
    mode = 'ok';
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    expect(serverRevision).toBe(tok(2)); // fence moved revision
    // The late original open W carries the old base revision and is rejected.
    expect(parked.expected_revision).toBe(tok(1));
    expect(applyBody(parked)).toBe(false);
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
    expect(desktopHasAmbiguousDelta()).toBe(false);
  });

  test('pin then unpin uncertain with offline fence: empty-delta recovery reload still fences the late pin', async () => {
    bindSignedIn('choir_sk_test-pin-fence-reload', 'comp-pin-fence-reload');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-pin-fence-reload' });
    let mode: 'ok' | 'park' | 'down' = 'ok';
    let parked: any = null;
    const pinOf = () => serverDesktop.windows.find((w: any) => w.window_id === 'paper:front')?.app_context?.pinned;
    const applyBody = (body: any): boolean => {
      if (body.expected_revision !== serverRevision) return false;
      serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
      serverRevision = tok(serverRevision === tok(1) ? 2 : 3);
      return true;
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        if (mode === 'park') { parked = body; throw new Error('timeout'); }
        if (mode === 'down') throw new Error('offline');
        if (!applyBody(body)) return new Response('{}', { status: 409 });
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesPin(storage, 'paper:front'); // true
    mode = 'park';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await P.pagesPin(storage, 'paper:front'); // false (newer)
    mode = 'down';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await flushDesktopDeltaWrites();
    const saved = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_RECOVERY_FILE)!));
    expect(saved.delta.pinned).toEqual([]);

    P.forget();
    resetDesktopSyncForTest();
    mode = 'ok';
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    expect(serverRevision).toBe(tok(2));
    expect(applyBody(parked)).toBe(false); // late pin with old base rejected
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    expect(pinOf()).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(false);
  });

  test('empty-remote fence after closing W does not seed the closed W back into the PUT', async () => {
    bindSignedIn('choir_sk_test-empty-seed-close', 'comp-empty-seed-close');
    const { storage } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = { owner_id: 'u-empty-seed-close', desktop_id: 'primary', revision: serverRevision, windows: [], active_window_id: '' };
    let mode: 'ok' | 'park' = 'ok';
    const putBodies: Array<Record<string, any>> = [];
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        putBodies.push(body);
        if (mode === 'park') throw new Error('timeout');
        expect(body.expected_revision).toBe(serverRevision);
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    mode = 'park';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await P.pagesClose(storage, 'mailbox:inbox');
    mode = 'ok';
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(putBodies.length).toBeGreaterThanOrEqual(2);
    const fence = putBodies[1];
    expect(fence.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
  });

  test('held open W then newer synced reopen+pin: Reapply does not unpin', async () => {
    bindSignedIn('choir_sk_test-reapply-reopen-pin', 'comp-reapply-reopen-pin');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-reapply-reopen-pin' });
    let mode: 'ok' | 'park' = 'ok';
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        if (mode === 'park') throw new Error('timeout');
        expect(body.expected_revision).toBe(serverRevision);
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(serverRevision === tok(1) ? 2 : serverRevision === tok(2) ? 3 : 4);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    mode = 'park';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    serverRevision = tok(2);
    mode = 'ok';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    // Newer synced reopen + pin replace the held open; Reapply must not revert the pin.
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    await P.pagesPin(storage, 'mailbox:inbox');
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    const pinOf = () => serverDesktop.windows.find((w: any) => w.window_id === 'mailbox:inbox')?.app_context?.pinned;
    expect(pinOf()).toBe(true);
    expect(await P.reapplyDesktopRecovery(storage, { allowWebProbe: false })).toBe(false);
    expect(pinOf()).toBe(true);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
  });

  test('held W on a Svelte-only remote is kept out of local pages and later pushes; Discard and reload remove it', async () => {
    for (const mode of ['none', 'discard', 'reload-discard'] as const) {
      resetSeam();
      P.forget();
      resetDesktopSyncForTest();
      const key = `choir_sk_test-held-seed-${mode}`;
      bindSignedIn(key, `comp-held-seed-${mode}`);
      const { storage, files } = memStorage();
      let serverRevision = tok(1);
      let serverDesktop: Record<string, any> = {
        owner_id: `u-held-seed-${mode}`, desktop_id: 'primary', revision: serverRevision,
        active_window_id: SVELTE_WINDOW.window_id, windows: [SVELTE_WINDOW],
      };
      let putMode: 'ok' | 'park' = 'ok';
      let puts = 0;
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') {
          puts += 1;
          const body = JSON.parse(String(init.body));
          if (putMode === 'park') throw new Error('timeout');
          expect(body.expected_revision).toBe(serverRevision);
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(serverRevision === tok(1) ? 2 : serverRevision === tok(2) ? 3 : 4);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      await P.syncPagesFromServer(storage, { allowWebProbe: false });
      await P.pagesOpen(storage, 'mailbox:inbox', 'W');
      putMode = 'park';
      expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
      serverRevision = tok(2); // legacy Svelte tab saves, revision moves, still no Exact windows
      putMode = 'ok';
      expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
      expect(desktopHasAmbiguousDelta()).toBe(true);
      expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
      if (mode !== 'none' && mode === 'reload-discard') {
        P.forget();
        resetDesktopSyncForTest();
        await P.syncPagesFromServer(storage, { allowWebProbe: false });
        expect(desktopHasAmbiguousDelta()).toBe(true);
        expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
      }
      if (mode !== 'none') {
        expect(await P.discardDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
        expect(desktopHasAmbiguousDelta()).toBe(false);
        expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
      }
      await P.pagesOpen(storage, 'settings:', 'S');
      await P.syncPagesToServer(storage, { allowWebProbe: false });
      await flushDesktopDeltaWrites();
      expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
      expect(serverDesktop.windows.some((w: any) => w.window_id === 'settings:')).toBe(true);
      expect(puts).toBeLessThanOrEqual(4);
      expect(files.has(DESK_SYNC_HELD_FILE)).toBe(mode === 'none');
    }
  });

  test('held pin on a Svelte-only remote is not seeded and reverts local pin; preexisting local pages stay', async () => {
    const key = 'choir_sk_test-held-pin-seed';
    const owner = sha256(key);
    bindSignedIn(key, 'comp-held-pin-seed');
    const { storage, files } = memStorage();
    files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: owner,
      pages: [
        { address: 'radio:', kind: 'radio', title: 'Autoradio', opener: '', pinned: false },
        { address: 'paper:front', kind: 'paper', title: 'Paper', opener: 'radio:', pinned: false },
      ],
      recency: ['paper:front', 'radio:'],
    })));
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = {
      owner_id: 'u-held-pin-seed', desktop_id: 'primary', revision: serverRevision,
      active_window_id: SVELTE_WINDOW.window_id, windows: [SVELTE_WINDOW],
    };
    let putMode: 'ok' | 'park' = 'ok';
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        if (putMode === 'park') throw new Error('timeout');
        expect(body.expected_revision).toBe(serverRevision);
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(serverRevision === tok(1) ? 2 : serverRevision === tok(2) ? 3 : 4);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('paper:front');
    await P.pagesPin(storage, 'paper:front'); // true
    putMode = 'park';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    serverRevision = tok(2);
    putMode = 'ok';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    const paperRow = (await P.pagesView(storage)).rows.find((r) => r.address === 'paper:front');
    expect(paperRow?.pinned).toBe(false); // page kept, held pin removed from local view
    await P.pagesOpen(storage, 'settings:', 'S');
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    const paperWin = serverDesktop.windows.find((w: any) => w.window_id === 'paper:front');
    expect(paperWin?.app_context?.pinned).toBe(false);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);
  });

  test('pin then unpin baseline restores unpinned and reopen keeps a preexisting Svelte-only page', async () => {
    for (const variant of ['pin-unpin', 'reopen'] as const) {
      resetSeam();
      P.forget();
      resetDesktopSyncForTest();
      const key = `choir_sk_test-baseline-${variant}`;
      const owner = sha256(key);
      bindSignedIn(key, `comp-baseline-${variant}`);
      const { storage, files } = memStorage();
      files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
        ownerDigest: owner,
        pages: [
          { address: 'radio:', kind: 'radio', title: 'Autoradio', opener: '', pinned: false },
          { address: 'paper:front', kind: 'paper', title: 'Paper', opener: 'radio:', pinned: false },
        ],
        recency: ['paper:front', 'radio:'],
      })));
      let serverRevision = tok(1);
      let serverDesktop: Record<string, any> = {
        owner_id: `u-baseline-${variant}`, desktop_id: 'primary', revision: serverRevision,
        active_window_id: SVELTE_WINDOW.window_id, windows: [SVELTE_WINDOW],
      };
      let putMode: 'ok' | 'park' = 'ok';
      let puts = 0;
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') {
          puts += 1;
          const body = JSON.parse(String(init.body));
          if (putMode === 'park') throw new Error('timeout');
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(serverRevision === tok(1) ? 2 : serverRevision === tok(2) ? 3 : 4);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      await P.syncPagesFromServer(storage, { allowWebProbe: false });
      if (variant === 'pin-unpin') {
        await P.pagesPin(storage, 'paper:front'); // true
        await P.pagesPin(storage, 'paper:front'); // false: net unpinned
      } else {
        await P.pagesOpen(storage, 'paper:front', 'Paper'); // preexisting page reopened
      }
      putMode = 'park';
      expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
      serverRevision = tok(2);
      putMode = 'ok';
      expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
      expect(desktopHasAmbiguousDelta()).toBe(true);
      const during = (await P.pagesView(storage)).rows.find((r) => r.address === 'paper:front');
      expect(during).toBeTruthy(); // preexisting page not deleted
      expect(during?.pinned).toBe(false); // baseline pin restored, not inverted by held pin
      expect(await P.discardDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
      const after = (await P.pagesView(storage)).rows.find((r) => r.address === 'paper:front');
      expect(after).toBeTruthy();
      expect(after?.pinned).toBe(false);
      const disk = JSON.parse(new TextDecoder().decode(files.get(P.PAGES_FILE)!));
      expect(disk.pages.map((p: { address: string }) => p.address)).toContain('paper:front');
      await P.pagesOpen(storage, 'settings:', 'S');
      await P.syncPagesToServer(storage, { allowWebProbe: false });
      const paperWin = serverDesktop.windows.find((w: any) => w.window_id === 'paper:front');
      expect(paperWin?.app_context?.pinned).toBe(false);
      expect(puts).toBeLessThanOrEqual(4);
    }
  });

  test('desk commit dropping held W leaves held intent and notice intact; Reapply restores W', async () => {
    for (const kind of ['exact', 'svelte-only'] as const) {
      resetSeam();
      P.forget();
      resetDesktopSyncForTest();
      const key = `choir_sk_test-desk-held-${kind}`;
      const owner = sha256(key);
      bindSignedIn(key, `comp-desk-held-${kind}`);
      const { storage, files } = memStorage();
      const exact = (a: string, z: number) => exactWin(a, { x: 1, y: 1, width: 600, height: 400 }, z, { app_context: { exact_v: 1, address: a, opener: '', pinned: false, has_geometry: false } });
      const initialWindows = kind === 'exact' ? [exact('radio:', 1), exact('paper:front', 2)] : [SVELTE_WINDOW];
      let serverRevision = tok(1);
      let serverDesktop: Record<string, any> = {
        owner_id: `u-desk-held-${kind}`, desktop_id: 'primary', revision: serverRevision,
        active_window_id: kind === 'exact' ? 'radio:' : SVELTE_WINDOW.window_id, windows: initialWindows,
      };
      let putMode: 'ok' | 'park' = 'ok';
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          if (putMode === 'park') throw new Error('timeout');
          expect(body.expected_revision).toBe(serverRevision);
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(serverRevision === tok(1) ? 2 : serverRevision === tok(2) ? 3 : 4);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      if (kind === 'svelte-only') {
        files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
          ownerDigest: owner,
          pages: [
            { address: 'radio:', kind: 'radio', title: 'Autoradio', opener: '', pinned: false },
            { address: 'paper:front', kind: 'paper', title: 'Paper', opener: 'radio:', pinned: false },
          ],
          recency: ['paper:front', 'radio:'],
        })));
      }
      await P.syncPagesFromServer(storage, { allowWebProbe: false });
      const session = desktopSession(storage);
      let stage = await session.restore(DESK, false);
      stage = openWindow(stage, 'paper:front', DESK);
      await session.commit(stage, DESK, { appliedToken: 10 });
      const W = 'pub:/pub/texture/desk-held-w';
      await P.pagesOpen(storage, W, 'W');
      stage = openWindow(stage, W, DESK);
      await session.commit(stage, DESK, { appliedToken: 10 });
      putMode = 'park';
      expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
      serverRevision = tok(2);
      putMode = 'ok';
      expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
      expect(desktopHasAmbiguousDelta()).toBe(true);
      // Desk reconcile drops W because it is no longer in pages; commit must not turn that into a user close.
      stage = closeWindow(stage, W);
      await session.commit(stage, DESK, { appliedToken: 10 });
      await flushDesktopDeltaWrites();
      expect(desktopHasAmbiguousDelta()).toBe(true);
      expect(desktopAmbiguousNotice().active).toBe(true);
      expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);
      expect(await P.reapplyDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
      expect(serverDesktop.windows.some((w: any) => w.window_id === W)).toBe(true);
    }
  });

  test('remote Exact page opened by another device is not stripped by a failed local push', async () => {
    const key = 'choir_sk_test-m1-exact-other';
    bindSignedIn(key, 'comp-m1-exact-other');
    const { storage } = memStorage();
    const exact = (a: string, z: number) => exactWin(a, { x: 1, y: 1, width: 600, height: 400 }, z, { app_context: { exact_v: 1, address: a, opener: '', pinned: false, has_geometry: false } });
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = {
      owner_id: 'u-m1-exact-other', desktop_id: 'primary', revision: serverRevision,
      active_window_id: 'radio:', windows: [exact('radio:', 1)],
    };
    let putMode: 'ok' | 'park' | 'down' = 'ok';
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (putMode === 'down') throw new Error('offline');
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        if (putMode === 'park') throw new Error('timeout');
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(serverRevision === tok(1) ? 2 : 3);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    putMode = 'park';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    serverRevision = tok(2);
    putMode = 'ok';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    // Another device really opens the same page; pull shows it as read authority.
    serverDesktop = { ...serverDesktop, windows: [exact('radio:', 1), exact('mailbox:inbox', 2)], active_window_id: 'mailbox:inbox' };
    serverRevision = tok(3);
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('mailbox:inbox');
    await P.pagesOpen(storage, 'settings:', 'S');
    putMode = 'down';
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    const rows = (await P.pagesView(storage)).rows.map((r) => r.address);
    expect(rows).toContain('mailbox:inbox');
    expect(rows).toContain('settings:');
    // Offline reload after the remote Exact page was pulled must keep that page (persisted Exact marker).
    P.forget();
    resetDesktopSyncForTest();
    putMode = 'down';
    const reloaded = (await P.pagesView(storage)).rows.map((r) => r.address);
    expect(reloaded).toContain('mailbox:inbox');
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('mailbox:inbox');
  });

  test('reload on the held page URL does not supersede held open or push W', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    try {
      for (const kind of ['exact', 'svelte-only'] as const) {
        resetSeam();
        resetWebRoute();
        P.forget();
        resetDesktopSyncForTest();
        const key = `choir_sk_test-url-held-${kind}`;
        const owner = sha256(key);
        bindSignedIn(key, `comp-url-held-${kind}`);
        const { storage, files } = memStorage();
        files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
          ownerDigest: owner,
          pages: [
            { address: 'radio:', kind: 'radio', title: 'Autoradio', opener: '', pinned: false },
            { address: 'paper:front', kind: 'paper', title: 'Paper', opener: 'radio:', pinned: false },
          ],
          recency: ['paper:front', 'radio:'],
        })));
        const exact = (a: string, z: number) => exactWin(a, { x: 1, y: 1, width: 600, height: 400 }, z, { app_context: { exact_v: 1, address: a, opener: '', pinned: false, has_geometry: false } });
        let serverRevision = tok(1);
        let serverDesktop: Record<string, any> = {
          owner_id: `u-url-held-${kind}`, desktop_id: 'primary', revision: serverRevision,
          active_window_id: kind === 'exact' ? 'radio:' : SVELTE_WINDOW.window_id,
          windows: kind === 'exact' ? [exact('radio:', 1), exact('paper:front', 2)] : [SVELTE_WINDOW],
        };
        let href = 'https://preview.example/';
        host.choirWeb = { href: () => href, replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
        let putMode: 'ok' | 'park' = 'ok';
        globalThis.fetch = (async (u: string, init?: RequestInit) => {
          if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
          if (init?.method === 'PUT') {
            const body = JSON.parse(String(init.body));
            if (putMode === 'park') throw new Error('timeout');
            serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
            serverRevision = tok(serverRevision === tok(1) ? 2 : serverRevision === tok(2) ? 3 : 4);
            return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
          }
          return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
        }) as never;
        await P.syncPagesFromServer(storage, { allowWebProbe: false });
        await P.pagesOpen(storage, 'mailbox:inbox', 'W');
        putMode = 'park';
        expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
        serverRevision = tok(2);
        putMode = 'ok';
        expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
        expect(desktopHasAmbiguousDelta()).toBe(true);
        resetWebRoute();
        P.forget();
        resetDesktopSyncForTest();
        href = 'https://preview.example/?page=mailbox';
        await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
        await flushDesktopDeltaWrites();
        expect(desktopHasAmbiguousDelta()).toBe(true);
        expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);
        expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
        expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
        expect(serverDesktop.windows.some((w: any) => w.window_id === 'paper:front')).toBe(kind === 'exact');
      }
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('launch URL baseline preserves preexisting page and does not seed a held newly-launched page', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    try {
      // Preexisting paper: URL launch records no open that could be held/deleted.
      resetSeam();
      resetWebRoute();
      P.forget();
      resetDesktopSyncForTest();
      const keyA = 'choir_sk_test-url-paper';
      bindSignedIn(keyA, 'comp-url-paper');
      const { storage, files } = memStorage();
      files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
        ownerDigest: sha256(keyA),
        pages: [
          { address: 'radio:', kind: 'radio', title: 'Autoradio', opener: '', pinned: false },
          { address: 'paper:front', kind: 'paper', title: 'Paper', opener: 'radio:', pinned: false },
        ],
        recency: ['paper:front', 'radio:'],
      })));
      let serverRevision = tok(1);
      let serverDesktop: Record<string, any> = {
        owner_id: 'u-url-paper', desktop_id: 'primary', revision: serverRevision,
        active_window_id: SVELTE_WINDOW.window_id, windows: [SVELTE_WINDOW],
      };
      let href = 'https://preview.example/?page=paper';
      host.choirWeb = { href: () => href, replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(2);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      await P.syncPagesFromServer(storage, { allowWebProbe: false });
      expect(desktopHasAmbiguousDelta()).toBe(false);
      expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('paper:front');
      expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('radio:');

      // Newly launched page then pinned: held baseline present=false removes it and never seeds it.
      resetSeam();
      resetWebRoute();
      P.forget();
      resetDesktopSyncForTest();
      const keyB = 'choir_sk_test-url-new-pin';
      const ownerB = sha256(keyB);
      bindSignedIn(keyB, 'comp-url-new-pin');
      const memB = memStorage();
      memB.files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
        ownerDigest: ownerB,
        pages: [
          { address: 'radio:', kind: 'radio', title: 'Autoradio', opener: '', pinned: false },
          { address: 'paper:front', kind: 'paper', title: 'Paper', opener: 'radio:', pinned: false },
        ],
        recency: ['paper:front', 'radio:'],
      })));
      serverRevision = tok(1);
      serverDesktop = {
        owner_id: 'u-url-new-pin', desktop_id: 'primary', revision: serverRevision,
        active_window_id: SVELTE_WINDOW.window_id, windows: [SVELTE_WINDOW],
      };
      href = 'https://preview.example/?page=mailbox';
      let park = true;
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') {
          if (park) throw new Error('timeout');
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(serverRevision === tok(1) ? 2 : 3);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      await P.syncPagesFromServer(memB.storage, { allowWebProbe: false });
      await P.pagesPin(memB.storage, 'mailbox:inbox');
      await P.syncPagesToServer(memB.storage, { allowWebProbe: false });
      serverRevision = tok(2);
      park = false;
      expect((await P.syncPagesToServer(memB.storage, { allowWebProbe: false })).ok).toBe(false);
      expect(desktopHasAmbiguousDelta()).toBe(true);
      expect((await P.pagesView(memB.storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
      await P.pagesOpen(memB.storage, 'settings:', 'S');
      await P.syncPagesToServer(memB.storage, { allowWebProbe: false });
      expect(desktopHasAmbiguousDelta()).toBe(true);
      expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
      expect(serverDesktop.windows.some((w: any) => w.window_id === 'settings:')).toBe(true);
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('first offline pagesView after reload hydrates held state and strips held W', async () => {
    const key = 'choir_sk_test-reload-first-view';
    const owner = sha256(key);
    bindSignedIn(key, 'comp-reload-first-view');
    const { storage, files } = memStorage();
    files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: owner,
      pages: [
        { address: 'radio:', kind: 'radio', title: 'Autoradio', opener: '', pinned: false },
        { address: 'paper:front', kind: 'paper', title: 'Paper', opener: 'radio:', pinned: false },
      ],
      recency: ['paper:front', 'radio:'],
    })));
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = {
      owner_id: 'u-reload-first-view', desktop_id: 'primary', revision: serverRevision,
      active_window_id: SVELTE_WINDOW.window_id, windows: [SVELTE_WINDOW],
    };
    let putMode: 'ok' | 'park' | 'down' = 'ok';
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (putMode === 'down') throw new Error('offline');
      if (init?.method === 'PUT') {
        if (putMode === 'park') throw new Error('timeout');
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    putMode = 'park';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await flushDesktopDeltaWrites();
    const preStripPages = files.get(P.PAGES_FILE)!.slice();
    serverRevision = tok(2);
    putMode = 'ok';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
    // Simulate a crash before the stripped pages file was saved.
    files.set(P.PAGES_FILE, preStripPages);
    P.forget();
    resetDesktopSyncForTest();
    putMode = 'down';
    const first = (await P.pagesView(storage)).rows.map((r) => r.address);
    expect(first).not.toContain('mailbox:inbox');
    expect(first).toContain('paper:front');
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    expect(desktopHasAmbiguousDelta()).toBe(true);
  });

  test('offline reload with stale Exact pages file strips held W and offline Discard really removes it', async () => {
    bindSignedIn('choir_sk_test-exact-stale-discard', 'comp-exact-stale-discard');
    const { storage, files } = memStorage();
    const exact = (a: string, z: number) => exactWin(a, { x: 1, y: 1, width: 600, height: 400 }, z, { app_context: { exact_v: 1, address: a, opener: '', pinned: false, has_geometry: false } });
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = {
      owner_id: 'u-exact-stale-discard', desktop_id: 'primary', revision: serverRevision,
      active_window_id: 'radio:', windows: [exact('radio:', 1), exact('paper:front', 2)],
    };
    let putMode: 'ok' | 'park' | 'down' = 'ok';
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (putMode === 'down') throw new Error('offline');
      if (init?.method === 'PUT') {
        if (putMode === 'park') throw new Error('timeout');
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(serverRevision === tok(1) ? 2 : 3);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    putMode = 'park';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await flushDesktopDeltaWrites();
    const stalePages = files.get(P.PAGES_FILE)!.slice(); // includes W and the previous remote Exact marker
    serverRevision = tok(2);
    putMode = 'ok';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
    files.set(P.PAGES_FILE, stalePages); // simulate crash before stripped pages saved
    P.forget();
    resetDesktopSyncForTest();
    putMode = 'down';
    const first = (await P.pagesView(storage)).rows.map((r) => r.address);
    expect(first).not.toContain('mailbox:inbox');
    expect(first).toContain('paper:front');
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(await P.discardDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('mailbox:inbox');
    const disk = JSON.parse(new TextDecoder().decode(files.get(P.PAGES_FILE)!));
    expect(disk.pages.map((p: { address: string }) => p.address)).not.toContain('mailbox:inbox');
    expect(disk.remoteExactAddresses).toEqual(expect.arrayContaining(['radio:', 'paper:front']));
    expect(disk.remoteExactAddresses).not.toContain('mailbox:inbox');
  });

  test('exact remote crash-gap stale pages restore committed pin, and offline Discard or tapping cannot resurrect a held pin', async () => {
    for (const variant of ['discard', 'tap-while-held'] as const) {
      resetSeam();
      P.forget();
      resetDesktopSyncForTest();
      const key = `choir_sk_test-exact-pin-stale-${variant}`;
      bindSignedIn(key, `comp-exact-pin-stale-${variant}`);
      const { storage, files } = memStorage();
      const exact = (a: string, z: number) => exactWin(a, { x: 1, y: 1, width: 600, height: 400 }, z, { app_context: { exact_v: 1, address: a, opener: '', pinned: false, has_geometry: false } });
      let serverRevision = tok(1);
      let serverDesktop: Record<string, any> = {
        owner_id: `u-exact-pin-stale-${variant}`, desktop_id: 'primary', revision: serverRevision,
        active_window_id: 'radio:', windows: [exact('radio:', 1), exact('paper:front', 2)],
      };
      let putMode: 'ok' | 'park' | 'down' = 'ok';
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (putMode === 'down') throw new Error('offline');
        if (init?.method === 'PUT') {
          if (putMode === 'park') throw new Error('timeout');
          const body = JSON.parse(String(init.body));
          if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(serverRevision === tok(1) ? 2 : 3);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      const pinOf = () => serverDesktop.windows.find((w: any) => w.window_id === 'paper:front')?.app_context?.pinned;
      await P.syncPagesFromServer(storage, { allowWebProbe: false });
      await P.pagesPin(storage, 'paper:front'); // true
      const stalePages = files.get(P.PAGES_FILE)!.slice(); // has paper pinned true and committed pins false
      putMode = 'park';
      expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
      serverRevision = tok(2);
      putMode = 'ok';
      expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
      expect(desktopHasAmbiguousDelta()).toBe(true);
      expect((await P.pagesView(storage)).rows.find((r) => r.address === 'paper:front')?.pinned).toBe(false);
      files.set(P.PAGES_FILE, stalePages);
      P.forget();
      resetDesktopSyncForTest();
      putMode = 'down';
      expect((await P.pagesView(storage)).rows.find((r) => r.address === 'paper:front')?.pinned).toBe(false);
      await P.syncPagesFromServer(storage, { allowWebProbe: false });
      expect(desktopHasAmbiguousDelta()).toBe(true);
      if (variant === 'discard') {
        expect(await P.discardDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
        expect(desktopHasAmbiguousDelta()).toBe(false);
        expect((await P.pagesView(storage)).rows.find((r) => r.address === 'paper:front')?.pinned).toBe(false);
      } else {
        // Tapping the remote-backed page while held does not push stale pinned state.
        await P.pagesOpen(storage, 'paper:front', 'Paper');
        putMode = 'ok';
        await P.syncPagesToServer(storage, { allowWebProbe: false });
        expect(pinOf()).toBe(false);
        expect(desktopHasAmbiguousDelta()).toBe(true);
        expect(await P.discardDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
      }
      const disk = JSON.parse(new TextDecoder().decode(files.get(P.PAGES_FILE)!));
      expect(disk.pages.find((p: { address: string }) => p.address === 'paper:front')?.pinned).toBe(false);
      expect(disk.remoteExactPins).toEqual(expect.arrayContaining([['paper:front', false]]));
      expect(pinOf()).toBe(false);
    }
  });

  test('tapping a page before its unconfirmed pin is classified held cannot push the stale pin', async () => {
    bindSignedIn('choir_sk_test-tap-before-held-pin', 'comp-tap-before-held-pin');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-tap-before-held-pin' });
    const pinOf = () => serverDesktop.windows.find((w: any) => w.window_id === 'paper:front')?.app_context?.pinned;
    let putMode: 'ok' | 'park' = 'ok';
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (putMode === 'park') throw new Error('timeout');
        const body = JSON.parse(String(init.body));
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(serverRevision === tok(1) ? 2 : 3);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesPin(storage, 'paper:front'); // true
    putMode = 'park';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    serverRevision = tok(2); // unrelated server revision move, pin not applied
    await P.pagesOpen(storage, 'paper:front', 'Paper'); // tap before held classification
    putMode = 'ok';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(pinOf()).toBe(false); // tap/open did not carry the unconfirmed pin
    expect(await P.discardDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect(pinOf()).toBe(false);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
  });

  test('pin, close, then reopen before push preserves the pin via explicit delta.pinned', async () => {
    bindSignedIn('choir_sk_test-pin-close-reopen', 'comp-pin-close-reopen');
    const { storage } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-pin-close-reopen' });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesPin(storage, 'paper:front'); // true
    await P.pagesClose(storage, 'paper:front');
    await P.pagesReopen(storage);
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    const paper = serverDesktop.windows.find((w: any) => w.window_id === 'paper:front');
    expect(paper).toBeTruthy();
    expect(paper?.app_context?.pinned).toBe(true);
  });

  test('tapping a newly opened pinned page before held classification cannot push the pin', async () => {
    bindSignedIn('choir_sk_test-tap-new-page-pin', 'comp-tap-new-page-pin');
    const { storage } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-tap-new-page-pin' });
    let putMode: 'ok' | 'park' = 'ok';
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (putMode === 'park') throw new Error('timeout');
        const body = JSON.parse(String(init.body));
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(serverRevision === tok(1) ? 2 : 3);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    await P.pagesPin(storage, 'mailbox:inbox'); // true, server lacks mailbox
    putMode = 'park';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    serverRevision = tok(2); // unrelated revision move
    await P.pagesOpen(storage, 'mailbox:inbox', 'W'); // tap before held classification
    putMode = 'ok';
    const out = await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(out.ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    const win = serverDesktop.windows.find((w: any) => w.window_id === 'mailbox:inbox');
    expect(win).toBeTruthy();
    expect(win?.app_context?.pinned).toBe(false); // tap/open did not carry unconfirmed pin
    expect(await P.discardDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
    expect(desktopHasAmbiguousDelta()).toBe(false);
    expect(serverDesktop.windows.find((w: any) => w.window_id === 'mailbox:inbox')?.app_context?.pinned).toBe(false);
  });

  test('tapping a page another device closed before held classification cannot push the unconfirmed pin', async () => {
    bindSignedIn('choir_sk_test-tap-closed-remote-pin', 'comp-tap-closed-remote-pin');
    const { storage } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-tap-closed-remote-pin' });
    let putMode: 'ok' | 'park' = 'ok';
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (putMode === 'park') throw new Error('timeout');
        const body = JSON.parse(String(init.body));
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(serverRevision === tok(1) ? 2 : 3);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesPin(storage, 'paper:front'); // true
    putMode = 'park';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    // Another device closes paper:front while pin is unconfirmed.
    serverDesktop = { ...serverDesktop, windows: serverDesktop.windows.filter((w: any) => w.window_id !== 'paper:front') };
    serverRevision = tok(2);
    await P.pageRequested(storage, 1, 'paper:front', 'Paper'); // tap/request before next sync
    putMode = 'ok';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    const paper = serverDesktop.windows.find((w: any) => w.window_id === 'paper:front');
    expect(paper).toBeTruthy();
    expect(paper?.app_context?.pinned).toBe(false);
    expect(await P.discardDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
    expect(serverDesktop.windows.find((w: any) => w.window_id === 'paper:front')?.app_context?.pinned).toBe(false);
  });

  test('reopen after a synced close keeps a confirmed pin via explicit delta.pinned', async () => {
    bindSignedIn('choir_sk_test-reopen-synced-close-pin', 'comp-reopen-synced-close-pin');
    const { storage } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-reopen-synced-close-pin' });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(serverRevision === tok(1) ? 2 : serverRevision === tok(2) ? 3 : 4);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesPin(storage, 'paper:front'); // confirmed pinned
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    expect(serverDesktop.windows.find((w: any) => w.window_id === 'paper:front')?.app_context?.pinned).toBe(true);
    await P.pagesClose(storage, 'paper:front');
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'paper:front')).toBe(false);
    await P.pagesReopen(storage);
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    const paper = serverDesktop.windows.find((w: any) => w.window_id === 'paper:front');
    expect(paper).toBeTruthy();
    expect(paper?.app_context?.pinned).toBe(true);
    expect((await P.pagesView(storage)).rows.find((r) => r.address === 'paper:front')?.pinned).toBe(true);
  });

  test('a taken delta is visible and durably staged during pre-PUT GET, survives reload, and concurrent pull cannot hide it', async () => {
    const key = 'choir_sk_test-preput-get-durable';
    bindSignedIn(key, 'comp-preput-get-durable');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-preput-get-durable' });
    let holdGet = false;
    let releaseGet!: () => void;
    let getStarted!: () => void;
    const getGate = new Promise<void>((r) => { releaseGet = r; });
    const started = new Promise<void>((r) => { getStarted = r; });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(serverRevision === tok(1) ? 2 : serverRevision === tok(2) ? 3 : 4);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      if (holdGet) {
        holdGet = false;
        getStarted();
        await getGate;
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    await P.flushPages();
    holdGet = true;
    const push = P.syncPagesToServer(storage, { allowWebProbe: false });
    await started;
    // The taken delta is visible and staged durably before the GET can return.
    expect(hasPendingDesktopDelta()).toBe(true);
    const staged = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_RECOVERY_FILE)!));
    expect(staged.staged).toBe(true);
    expect(staged.baseRevision).toBe('');
    expect(staged.delta.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');
    expect(files.has('app:/data/desk-sync-delta.json')).toBe(false);
    // A pull racing the pre-PUT GET must keep the live staged page visible.
    const pull = P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await new Promise((r) => setTimeout(r, 20));
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('mailbox:inbox');
    // Newer edit X during GET stays in the live file while W remains staged.
    await P.pagesOpen(storage, 'pub:/pub/texture/x-preput-get', 'X');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    const live = JSON.parse(new TextDecoder().decode(files.get('app:/data/desk-sync-delta.json')!));
    expect(live.opened.map((p: { address: string }) => p.address)).toContain('pub:/pub/texture/x-preput-get');
    expect(live.opened.map((p: { address: string }) => p.address)).not.toContain('mailbox:inbox');
    const staged2 = JSON.parse(new TextDecoder().decode(files.get(DESK_SYNC_RECOVERY_FILE)!));
    expect(staged2.staged).toBe(true);
    expect(staged2.delta.opened.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');

    // Process dies while the GET is still outstanding, then relaunches and syncs.
    P.forget();
    resetDesktopSyncForTest();
    bindSignedIn(key, 'comp-preput-get-durable');
    releaseGet();
    await push;
    await pull;
    await P.pagesView(storage);
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'pub:/pub/texture/x-preput-get')).toBe(true);
    const rows = (await P.pagesView(storage)).rows.map((r) => r.address);
    expect(rows).toContain('mailbox:inbox');
    expect(rows).toContain('pub:/pub/texture/x-preput-get');
  });

  test('a stale pre-PUT GET failure after account switch cannot overwrite the new account pending edit', async () => {
    bindSignedIn('choir_sk_test-stale-get-a', 'comp-stale-get-a');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-stale-get' });
    let down = false;
    let holdGet = false;
    let failGet!: (e: Error) => void;
    let getStarted!: () => void;
    const getGate = new Promise<void>((_r, j) => { failGet = j; });
    const started = new Promise<void>((r) => { getStarted = r; });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (down) throw new Error('offline');
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      if (holdGet) {
        holdGet = false;
        getStarted();
        await getGate;
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'paper:a-private', 'A private');
    await P.flushPages();
    holdGet = true;
    const pushA = P.syncPagesToServer(storage, { allowWebProbe: false });
    await started;

    // Switch to account B and make an offline B edit while A's old GET is still outstanding.
    nextGeneration();
    markAccountTransition();
    await wipeDesktopSync(storage);
    await P.wipePages(storage);
    bindSignedIn('choir_sk_test-stale-get-b', 'comp-stale-get-b');
    serverDesktop = desktop({ owner_id: 'u-stale-get', windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1)] });
    serverRevision = tok(1);
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    down = true;
    await P.pagesOpen(storage, 'pub:/pub/texture/b-edit', 'B edit');
    const seqBefore = desktopSyncDeltaSeq();
    expect(hasPendingDesktopDelta()).toBe(true);
    expect(seqBefore).toBeGreaterThan(0);
    failGet(new Error('network'));
    await pushA;
    expect(hasPendingDesktopDelta()).toBe(true);
    expect(desktopSyncDeltaSeq()).toBe(seqBefore);
    const live = JSON.parse(new TextDecoder().decode(files.get('app:/data/desk-sync-delta.json')!));
    expect(live.opened.map((p: { address: string }) => p.address)).toContain('pub:/pub/texture/b-edit');
    expect(live.opened.map((p: { address: string }) => p.address)).not.toContain('paper:a-private');

    down = false;
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'pub:/pub/texture/b-edit')).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'paper:a-private')).toBe(false);
    const rows = (await P.pagesView(storage)).rows.map((r) => r.address);
    expect(rows).toContain('pub:/pub/texture/b-edit');
    expect(rows).not.toContain('paper:a-private');
  });

  test('a newer pin on a remote-backed held page stays visible on the next pagesView', async () => {
    bindSignedIn('choir_sk_test-held-remote-live-pin', 'comp-held-remote-live-pin');
    const { storage } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-held-remote-live-pin' });
    let putMode: 'ok' | 'fail' = 'ok';
    let noRevision = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (noRevision) return new Response(JSON.stringify({ ok: true }), { status: 200 });
        const body = JSON.parse(String(init.body));
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        if (putMode === 'fail') throw new Error('lost ack');
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, ...(noRevision ? {} : { revision: serverRevision }) }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    putMode = 'fail';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    // Roll back to a server without a revision: the landed-but-unconfirmed open becomes held.
    noRevision = true;
    putMode = 'ok';
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);

    await P.pagesPin(storage, 'mailbox:inbox'); // newer live pin true
    const pinnedView = await P.pagesView(storage);
    expect(pinnedView.rows.find((r) => r.address === 'mailbox:inbox')?.pinned).toBe(true);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    // Tapping again unpins rather than appearing to pin again.
    await P.pagesPin(storage, 'mailbox:inbox');
    const unpinnedView = await P.pagesView(storage);
    expect(unpinnedView.rows.find((r) => r.address === 'mailbox:inbox')?.pinned).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
  });

  test('a slow reconcile recovery write cannot regress a newer pull snapshot or committed order', async () => {
    const key = 'choir_sk_test-reconcile-order-fence';
    const owner = sha256(key);
    bindSignedIn(key, 'comp-reconcile-order-fence');
    const { storage, files } = memStorage();
    const seedSent = {
      ownerDigest: owner,
      opened: [{ address: 'mailbox:inbox', kind: 'mailbox', title: 'Mail', opener: '', pinned: false }],
      closed: [],
      pinned: [],
      focused: 'mailbox:inbox',
      frameOps: [],
      stageFocus: null,
      seq: 1,
      held: false,
    };
    files.set(DESK_SYNC_RECOVERY_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: owner,
      baseRevision: tok(1),
      delta: seedSent,
    })));
    let serverRevision = tok(2);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-reconcile-order-fence' });
    let gateHit!: () => void;
    let releaseGate!: () => void;
    const hit = new Promise<void>((r) => { gateHit = r; });
    const gate = new Promise<void>((r) => { releaseGate = r; });
    let armed = true;
    const fsAny = (storage as any).fs;
    const origWrite = fsAny.atomicWriteFile;
    fsAny.atomicWriteFile = async (p: string, d: Uint8Array) => {
      if (armed && p === DESK_SYNC_HELD_FILE) {
        armed = false;
        gateHit();
        await gate;
      }
      return origWrite(p, d);
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') return new Response('{}', { status: 500 });
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;

    const push = P.syncPagesToServer(storage, { allowWebProbe: false });
    await hit; // push resolved inflight, committed rev2, and is paused in durable write
    serverRevision = tok(3);
    serverDesktop = {
      ...serverDesktop,
      windows: [
        ...serverDesktop.windows,
        exactWin('pub:/pub/texture/z-reconcile', { x: 220, y: 120, width: 520, height: 420 }, 3),
      ],
    };
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    expect(cachedRemoteDesktop()?.remote.revision).toBe(tok(3));
    releaseGate();
    expect((await push).ok).toBe(false);
    expect(cachedRemoteDesktop()?.remote.revision).toBe(tok(3));
    expect(cachedRemoteDesktop()?.remote.byAddress.has('pub:/pub/texture/z-reconcile')).toBe(true);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('pub:/pub/texture/z-reconcile');
  });

  test('a slow pull inflight recovery write cannot commit an older snapshot over a newer pull', async () => {
    const key = 'choir_sk_test-pull-order-fence';
    const owner = sha256(key);
    bindSignedIn(key, 'comp-pull-order-fence');
    const { storage, files } = memStorage();
    files.set(DESK_SYNC_RECOVERY_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: owner,
      baseRevision: tok(1),
      delta: {
        ownerDigest: owner,
        opened: [{ address: 'mailbox:inbox', kind: 'mailbox', title: 'Mail', opener: '', pinned: false }],
        closed: [],
        pinned: [],
        focused: 'mailbox:inbox',
        frameOps: [],
        stageFocus: null,
        seq: 1,
        held: false,
      },
    })));
    let serverRevision = tok(2);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-pull-order-fence' });
    let gateHit!: () => void;
    let releaseGate!: () => void;
    const hit = new Promise<void>((r) => { gateHit = r; });
    const gate = new Promise<void>((r) => { releaseGate = r; });
    let armed = true;
    const fsAny = (storage as any).fs;
    const origWrite = fsAny.atomicWriteFile;
    fsAny.atomicWriteFile = async (p: string, d: Uint8Array) => {
      if (armed && p === DESK_SYNC_HELD_FILE) {
        armed = false;
        gateHit();
        await gate;
      }
      return origWrite(p, d);
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') return new Response('{}', { status: 500 });
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;

    const first = pullDesktopState(storage, { allowWebProbe: false, force: true });
    await hit; // first pull resolved inflight and is paused in durable write after claiming order
    serverRevision = tok(3);
    serverDesktop = {
      ...serverDesktop,
      windows: [
        ...serverDesktop.windows,
        exactWin('pub:/pub/texture/z-pull-fence', { x: 240, y: 140, width: 500, height: 420 }, 3),
      ],
    };
    const second = await pullDesktopState(storage, { allowWebProbe: false, force: true });
    expect(second?.remote.revision).toBe(tok(3));
    expect(cachedRemoteDesktop()?.remote.revision).toBe(tok(3));
    releaseGate();
    const older = await first;
    expect(older?.remote.revision).toBe(tok(3));
    expect(cachedRemoteDesktop()?.remote.revision).toBe(tok(3));
    expect(cachedRemoteDesktop()?.remote.byAddress.has('pub:/pub/texture/z-pull-fence')).toBe(true);
  });

  test('a slow held write cannot delete the only durable copy of a change taken by a concurrent push', async () => {
    const key = 'choir_sk_test-held-write-durable';
    bindSignedIn(key, 'comp-held-write-durable');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let nextRevision = 2;
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-held-write-durable' });
    let putFail = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(nextRevision++);
        if (putFail) throw new Error('lost ack');
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'textures:', 'H');
    putFail = true;
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    putFail = false;
    serverDesktop = desktop({ owner_id: 'u-held-write-durable' });
    serverRevision = tok(3);
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);

    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect(new TextDecoder().decode(files.get('app:/data/desk-sync-delta.json')!)).toContain('mailbox:inbox');

    let releaseHeld!: () => void;
    let heldStarted!: () => void;
    const heldGate = new Promise<void>((r) => { releaseHeld = r; });
    const heldSeen = new Promise<void>((r) => { heldStarted = r; });
    let gated = false;
    let durable = true;
    const bad: string[] = [];
    const hasW = (): boolean => {
      for (const p of ['app:/data/desk-sync-delta.json', DESK_SYNC_RECOVERY_FILE, DESK_SYNC_HELD_FILE]) {
        const b = files.get(p);
        if (b && new TextDecoder().decode(b).includes('mailbox:inbox')) return true;
      }
      return serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox');
    };
    const observe = (op: string): void => {
      const now = hasW();
      if (durable && !now) bad.push(op);
      if (now) durable = true;
    };
    const fsAny = (storage as any).fs;
    const origWrite = fsAny.atomicWriteFile;
    const origRm = fsAny.rm;
    fsAny.atomicWriteFile = async (p: string, d: Uint8Array) => {
      if (!gated && p === DESK_SYNC_HELD_FILE) {
        gated = true;
        heldStarted();
        await heldGate;
      }
      await origWrite(p, d);
      observe(`write ${p}`);
    };
    fsAny.rm = async (p: string) => {
      await origRm(p);
      observe(`rm ${p}`);
    };

    const focus = P.pagesFocus(storage, 'mailbox:inbox');
    await heldSeen; // older write is waiting in its held-file write
    const push = P.syncPagesToServer(storage, { allowWebProbe: false });
    await new Promise((r) => setTimeout(r, 20)); // push took W into staged recovery and queued behind the slow write
    releaseHeld();
    await focus;
    expect((await push).ok).toBe(true);
    await flushDesktopDeltaWrites();
    expect(bad).toEqual([]);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);
  });

  test('a failed recovery write keeps staged and newer live edits durable in the live fallback', async () => {
    const key = 'choir_sk_test-recovery-failure-fallback';
    bindSignedIn(key, 'comp-recovery-failure-fallback');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-recovery-failure-fallback' });
    let holdGet = false;
    let releaseGet!: () => void;
    let getStarted!: () => void;
    const getGate = new Promise<void>((r) => { releaseGet = r; });
    const started = new Promise<void>((r) => { getStarted = r; });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(serverRevision === tok(1) ? 2 : 3);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      if (holdGet) {
        holdGet = false;
        getStarted();
        await getGate;
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    await P.flushPages();
    await flushDesktopDeltaWrites();

    let failRecovery = true;
    const fsAny = (storage as any).fs;
    const origWrite = fsAny.atomicWriteFile;
    fsAny.atomicWriteFile = async (p: string, d: Uint8Array) => {
      if (failRecovery && p === DESK_SYNC_RECOVERY_FILE) throw new Error('disk full');
      return origWrite(p, d);
    };
    holdGet = true;
    const push = P.syncPagesToServer(storage, { allowWebProbe: false });
    await started; // staging recovery failed; live fallback must still hold W
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    expect(new TextDecoder().decode(files.get('app:/data/desk-sync-delta.json')!)).toContain('mailbox:inbox');
    await P.pagesOpen(storage, 'pub:/pub/texture/x-recovery-failure', 'X');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    const fallback = new TextDecoder().decode(files.get('app:/data/desk-sync-delta.json')!);
    expect(fallback).toContain('mailbox:inbox');
    expect(fallback).toContain('pub:/pub/texture/x-recovery-failure');

    P.forget();
    resetDesktopSyncForTest();
    bindSignedIn(key, 'comp-recovery-failure-fallback');
    failRecovery = false;
    releaseGet();
    await push;
    await P.pagesView(storage);
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'pub:/pub/texture/x-recovery-failure')).toBe(true);
  });

  test('a concurrent quarantine during a slow held write never deletes the only durable copy of W', async () => {
    for (const trigger of ['pull', 'push-reconcile'] as const) {
      P.forget();
      resetDesktopSyncForTest();
      const key = `choir_sk_test-quarantine-held-write-${trigger}`;
      bindSignedIn(key, `comp-quarantine-held-write-${trigger}`);
      const { storage, files } = memStorage();
      let serverRevision = tok(1);
      let nextRevision = 2;
      let serverDesktop: Record<string, any> = desktop({ owner_id: `u-quarantine-${trigger}` });
      let putFail = false;
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') {
          if (putFail) throw new Error('lost');
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(nextRevision++);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      const dec = (p: string): string => files.get(p) ? new TextDecoder().decode(files.get(p)!) : '';
      await P.syncPagesFromServer(storage, { allowWebProbe: false });
      await P.pagesOpen(storage, 'textures:', 'H');
      putFail = true;
      await P.syncPagesToServer(storage, { allowWebProbe: false });
      putFail = false;
      serverDesktop = desktop({ owner_id: `u-quarantine-${trigger}` });
      serverRevision = tok(20);
      await P.syncPagesToServer(storage, { allowWebProbe: false });
      expect(desktopHasAmbiguousDelta()).toBe(true);
      await P.pagesOpen(storage, 'mailbox:inbox', 'W');
      putFail = true;
      await P.syncPagesToServer(storage, { allowWebProbe: false });
      putFail = false;
      await P.flushPages();
      await flushDesktopDeltaWrites();
      expect(dec(DESK_SYNC_RECOVERY_FILE)).toContain('mailbox:inbox');
      serverDesktop = desktop({ owner_id: `u-quarantine-${trigger}` });
      serverRevision = tok(30);

      let releaseHeld!: () => void;
      let heldStarted!: () => void;
      const heldGate = new Promise<void>((r) => { releaseHeld = r; });
      const heldSeen = new Promise<void>((r) => { heldStarted = r; });
      let gated = false;
      const bad: string[] = [];
      const hasW = (): boolean => ['app:/data/desk-sync-delta.json', DESK_SYNC_RECOVERY_FILE, DESK_SYNC_HELD_FILE]
        .some((p) => dec(p).includes('mailbox:inbox'));
      const fsAny = (storage as any).fs;
      const origWrite = fsAny.atomicWriteFile;
      const origRm = fsAny.rm;
      const observe = (op: string): void => { if (!hasW()) bad.push(op); };
      fsAny.atomicWriteFile = async (p: string, d: Uint8Array) => {
        if (!gated && p === DESK_SYNC_HELD_FILE) {
          gated = true;
          heldStarted();
          await heldGate;
        }
        await origWrite(p, d);
        observe(`write ${p}`);
      };
      fsAny.rm = async (p: string) => {
        await origRm(p);
        observe(`rm ${p}`);
      };

      const edit = P.pagesFocus(storage, 'radio:');
      await heldSeen;
      const sync = trigger === 'pull'
        ? P.syncPagesFromServer(storage, { allowWebProbe: false, force: true })
        : P.syncPagesToServer(storage, { allowWebProbe: false });
      await new Promise((r) => setTimeout(r, 20));
      releaseHeld();
      await edit;
      await sync;
      await flushDesktopDeltaWrites();
      expect(bad).toEqual([]);
      expect(hasW()).toBe(true);
    }
  });

  test('a failed recovery rewrite of an already-sent delta never copies it into live pending', async () => {
    const key = 'choir_sk_test-sent-recovery-failure';
    bindSignedIn(key, 'comp-sent-recovery-failure');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let nextRevision = 2;
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-sent-recovery-failure' });
    let putFail = false;
    const puts: string[][] = [];
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        puts.push(body.windows.map((w: any) => w.window_id));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(nextRevision++);
        if (putFail) throw new Error('lost ack');
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    const dec = (p: string): string => files.get(p) ? new TextDecoder().decode(files.get(p)!) : '';
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    putFail = true;
    await P.syncPagesToServer(storage, { allowWebProbe: false }); // server applied W, ACK lost
    putFail = false;
    await P.flushPages();
    await flushDesktopDeltaWrites();

    const fsAny = (storage as any).fs;
    const origWrite = fsAny.atomicWriteFile;
    fsAny.atomicWriteFile = async (p: string, d: Uint8Array) => {
      if (p === DESK_SYNC_RECOVERY_FILE) throw new Error('disk full');
      return origWrite(p, d);
    };
    await P.pagesOpen(storage, 'textures:', 'Y');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    fsAny.atomicWriteFile = origWrite;
    const liveAfterFailure = JSON.parse(dec('app:/data/desk-sync-delta.json'));
    expect(liveAfterFailure.opened.map((p: { address: string }) => p.address)).not.toContain('mailbox:inbox');

    serverDesktop = desktop({ owner_id: 'u-sent-recovery-failure' }); // another device closed W
    serverRevision = tok(50);
    P.forget();
    resetDesktopSyncForTest();
    bindSignedIn(key, 'comp-sent-recovery-failure');
    puts.length = 0;
    await P.pagesView(storage);
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(puts.flat()).not.toContain('mailbox:inbox');
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
  });

  test('failed staged and pre-PUT recovery writes keep unsent W in live and send no PUT', async () => {
    const key = 'choir_sk_test-double-recovery-failure';
    bindSignedIn(key, 'comp-double-recovery-failure');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-double-recovery-failure' });
    let puts = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    const fsAny = (storage as any).fs;
    const origWrite = fsAny.atomicWriteFile;
    fsAny.atomicWriteFile = async (p: string, d: Uint8Array) => {
      if (p === DESK_SYNC_RECOVERY_FILE) throw new Error('disk full');
      return origWrite(p, d);
    };
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(puts).toBe(0);
    expect(new TextDecoder().decode(files.get('app:/data/desk-sync-delta.json')!)).toContain('mailbox:inbox');
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    fsAny.atomicWriteFile = origWrite;
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);
  });

  test('a quarantine during empty held-slot removal keeps recovery until held is written', async () => {
    for (const trigger of ['pull', 'push-reconcile'] as const) {
      P.forget();
      resetDesktopSyncForTest();
      const key = `choir_sk_test-empty-held-quarantine-${trigger}`;
      bindSignedIn(key, `comp-empty-held-quarantine-${trigger}`);
      const { storage, files } = memStorage();
      let serverRevision = tok(1);
      let serverDesktop: Record<string, any> = desktop({ owner_id: `u-empty-held-${trigger}` });
      let loseNextPut = false;
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') {
          if (loseNextPut) {
            loseNextPut = false;
            throw new Error('lost before apply');
          }
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(serverRevision === tok(1) ? 3 : 4);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      const dec = (p: string): string => files.get(p) ? new TextDecoder().decode(files.get(p)!) : '';
      await P.syncPagesFromServer(storage, { allowWebProbe: false });
      await P.pagesOpen(storage, 'mailbox:inbox', 'W');
      await P.flushPages();
      await flushDesktopDeltaWrites();
      loseNextPut = true;
      expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
      await flushDesktopDeltaWrites();
      expect(dec(DESK_SYNC_RECOVERY_FILE)).toContain('mailbox:inbox');
      expect(desktopHasAmbiguousDelta()).toBe(false);
      serverDesktop = desktop({ owner_id: `u-empty-held-${trigger}` });
      serverRevision = tok(30);

      let releaseHeldRead!: () => void;
      let heldReadStarted!: () => void;
      const heldReadGate = new Promise<void>((r) => { releaseHeldRead = r; });
      const heldReadSeen = new Promise<void>((r) => { heldReadStarted = r; });
      let gated = false;
      const bad: string[] = [];
      const hasW = (): boolean => ['app:/data/desk-sync-delta.json', DESK_SYNC_RECOVERY_FILE, DESK_SYNC_HELD_FILE]
        .some((p) => dec(p).includes('mailbox:inbox'));
      const fsAny = (storage as any).fs;
      const origStat = fsAny.stat;
      const origRead = fsAny.readFile;
      const origWrite = fsAny.atomicWriteFile;
      const origRm = fsAny.rm;
      const hold = async (p: string): Promise<void> => {
        if (!gated && p === DESK_SYNC_HELD_FILE) {
          gated = true;
          heldReadStarted();
          await heldReadGate;
        }
      };
      fsAny.stat = async (p: string) => { await hold(p); return origStat(p); };
      fsAny.readFile = async (p: string) => { await hold(p); return origRead(p); };
      fsAny.atomicWriteFile = async (p: string, d: Uint8Array) => {
        await origWrite(p, d);
        if (!hasW()) bad.push(`write ${p}`);
      };
      fsAny.rm = async (p: string) => {
        await origRm(p);
        if (!hasW()) bad.push(`rm ${p}`);
      };

      const edit = P.pagesFocus(storage, 'radio:');
      await heldReadSeen;
      const sync = trigger === 'pull'
        ? P.syncPagesFromServer(storage, { allowWebProbe: false, force: true })
        : P.syncPagesToServer(storage, { allowWebProbe: false });
      await new Promise((r) => setTimeout(r, 20));
      releaseHeldRead();
      await edit;
      await sync;
      await flushDesktopDeltaWrites();
      expect(bad).toEqual([]);
      expect(hasW()).toBe(true);
    }
  });

  test('a staged GET failure or 4xx restore while a write is past live retains recovery until live is written', async () => {
    for (const mode of ['get-failure', '400-rejection'] as const) {
      P.forget();
      resetDesktopSyncForTest();
      const key = `choir_sk_test-restore-mid-write-${mode}`;
      bindSignedIn(key, `comp-restore-mid-write-${mode}`);
      const { storage, files } = memStorage();
      let serverRevision = tok(1);
      let serverDesktop: Record<string, any> = desktop({ owner_id: `u-restore-mid-${mode}` });
      let getGate: Promise<void> | null = null;
      let failGet = false;
      let getStarted!: () => void;
      const getSeen = new Promise<void>((r) => { getStarted = r; });
      let putGate: Promise<void> | null = null;
      let putStarted!: () => void;
      let releasePut!: () => void;
      const putSeen = new Promise<void>((r) => { putStarted = r; });
      let firstPut = true;
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') {
          if (mode === '400-rejection' && firstPut) {
            firstPut = false;
            putStarted();
            await putGate;
            return new Response('{}', { status: 400 });
          }
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(2);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        if (getGate) {
          getStarted();
          await getGate;
        }
        if (failGet) throw new Error('get failed');
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      const dec = (p: string): string => files.get(p) ? new TextDecoder().decode(files.get(p)!) : '';
      await P.syncPagesFromServer(storage, { allowWebProbe: false });
      await P.pagesOpen(storage, 'mailbox:inbox', 'W');
      await P.flushPages();
      await flushDesktopDeltaWrites();

      let releaseGet!: () => void;
      if (mode === 'get-failure') {
        getGate = new Promise<void>((r) => { releaseGet = r; });
        failGet = true;
      } else {
        putGate = new Promise<void>((r) => { releasePut = r; });
      }
      const push = P.syncPagesToServer(storage, { allowWebProbe: false });
      if (mode === 'get-failure') {
        await getSeen;
      } else {
        await putSeen;
      }

      let releaseHeldRead!: () => void;
      let heldReadStarted!: () => void;
      const heldReadGate = new Promise<void>((r) => { releaseHeldRead = r; });
      const heldReadSeen = new Promise<void>((r) => { heldReadStarted = r; });
      let gated = false;
      const bad: string[] = [];
      const hasW = (): boolean => ['app:/data/desk-sync-delta.json', DESK_SYNC_RECOVERY_FILE, DESK_SYNC_HELD_FILE]
        .some((p) => dec(p).includes('mailbox:inbox'));
      const fsAny = (storage as any).fs;
      const origStat = fsAny.stat;
      const origRead = fsAny.readFile;
      const origWrite = fsAny.atomicWriteFile;
      const origRm = fsAny.rm;
      const hold = async (p: string): Promise<void> => {
        if (!gated && p === DESK_SYNC_HELD_FILE) {
          gated = true;
          heldReadStarted();
          await heldReadGate;
        }
      };
      fsAny.stat = async (p: string) => { await hold(p); return origStat(p); };
      fsAny.readFile = async (p: string) => { await hold(p); return origRead(p); };
      fsAny.atomicWriteFile = async (p: string, d: Uint8Array) => {
        await origWrite(p, d);
        if (!hasW()) bad.push(`write ${p}`);
      };
      fsAny.rm = async (p: string) => {
        await origRm(p);
        if (!hasW()) bad.push(`rm ${p}`);
      };

      const edit = P.pagesFocus(storage, 'radio:');
      await heldReadSeen;
      if (mode === 'get-failure') {
        releaseGet();
      } else {
        releasePut();
      }
      await new Promise((r) => setTimeout(r, 20));
      releaseHeldRead();
      await edit;
      await push;
      await flushDesktopDeltaWrites();
      expect(bad).toEqual([]);
    }
  });

  test('a failed live cleanup before PUT prevents the PUT with no resurrection copy left in live', async () => {
    const key = 'choir_sk_test-cleanup-live-failure';
    bindSignedIn(key, 'comp-cleanup-live-failure');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-cleanup-live-failure' });
    let puts = 0;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    await P.flushPages();
    await flushDesktopDeltaWrites();

    const fsAny = (storage as any).fs;
    const origWrite = fsAny.atomicWriteFile;
    const origRm = fsAny.rm;
    let recoveryWrites = 0;
    let failCleanupRm = true;
    fsAny.atomicWriteFile = async (p: string, d: Uint8Array) => {
      if (p === DESK_SYNC_RECOVERY_FILE) {
        recoveryWrites += 1;
        if (recoveryWrites === 2) throw new Error('transient recovery write failure');
      }
      return origWrite(p, d);
    };
    fsAny.rm = async (p: string) => {
      if (failCleanupRm && p === 'app:/data/desk-sync-delta.json' && recoveryWrites >= 3) {
        throw new Error('transient live rm failure');
      }
      return origRm(p);
    };
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(puts).toBe(0);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    expect(new TextDecoder().decode(files.get('app:/data/desk-sync-delta.json')!)).toContain('mailbox:inbox');
    fsAny.atomicWriteFile = origWrite;
    fsAny.rm = origRm;
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);
  });

  test('a failed live write after GET failure or 400 rejection keeps recovery so open/close intent is not lost', async () => {
    for (const variant of [
      { op: 'open', mode: 'get-one' },
      { op: 'open', mode: 'get-all' },
      { op: 'close', mode: 'get-one' },
      { op: 'close', mode: 'get-all' },
      { op: 'open', mode: '400-one' },
    ] as const) {
      P.forget();
      resetDesktopSyncForTest();
      const key = `choir_sk_test-live-write-loss-${variant.op}-${variant.mode}`;
      bindSignedIn(key, `comp-live-write-loss-${variant.op}-${variant.mode}`);
      const { storage, files } = memStorage();
      let serverRevision = tok(1);
      let nextRevision = 2;
      let serverDesktop: Record<string, any> = desktop({ owner_id: `u-live-write-${variant.op}-${variant.mode}` });
      if (variant.op === 'close') {
        serverDesktop = {
          ...serverDesktop,
          windows: [...serverDesktop.windows, exactWin('mailbox:inbox', { x: 1, y: 1, width: 600, height: 400 }, 3)],
        };
      }
      let getGate: Promise<void> | null = null;
      let getStarted!: () => void;
      const getSeen = new Promise<void>((r) => { getStarted = r; });
      let failGet = false;
      const fsAny = (storage as any).fs;
      const origWrite = fsAny.atomicWriteFile;
      let failedLiveWrites = 0;
      let failAllWrites = false;
      let firstPut = true;
      const installLiveFailure = (): void => {
        fsAny.atomicWriteFile = async (p: string, d: Uint8Array) => {
          if (failAllWrites) throw new Error('ENOSPC');
          if (p === 'app:/data/desk-sync-delta.json' && failedLiveWrites++ === 0) throw new Error('ENOSPC');
          return origWrite(p, d);
        };
      };
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') {
          if (variant.mode === '400-one' && firstPut) {
            firstPut = false;
            installLiveFailure();
            return new Response('{}', { status: 400 });
          }
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(nextRevision++);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        if (getGate) {
          getStarted();
          await getGate;
        }
        if (failGet) throw new Error('get failed');
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      const dec = (p: string): string => files.get(p) ? new TextDecoder().decode(files.get(p)!) : '';
      const durableW = (): boolean => ['app:/data/desk-sync-delta.json', DESK_SYNC_RECOVERY_FILE, DESK_SYNC_HELD_FILE]
        .some((p) => dec(p).includes('mailbox:inbox'));
      await P.syncPagesFromServer(storage, { allowWebProbe: false });
      if (variant.op === 'open') await P.pagesOpen(storage, 'mailbox:inbox', 'W');
      else await P.pagesClose(storage, 'mailbox:inbox');
      await P.flushPages();
      await flushDesktopDeltaWrites();

      let releaseGet!: () => void;
      if (variant.mode.startsWith('get')) {
        getGate = new Promise<void>((r) => { releaseGet = r; });
        failGet = true;
      }
      const push = P.syncPagesToServer(storage, { allowWebProbe: false });
      if (variant.mode.startsWith('get')) {
        await getSeen;
        if (variant.mode === 'get-all') failAllWrites = true;
        installLiveFailure();
        releaseGet();
      }
      await push;
      await flushDesktopDeltaWrites();
      fsAny.atomicWriteFile = origWrite;
      expect(durableW()).toBe(true);

      P.forget();
      resetDesktopSyncForTest();
      bindSignedIn(key, `comp-live-write-loss-${variant.op}-${variant.mode}`);
      failGet = false;
      getGate = null;
      await P.pagesView(storage);
      await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
      await P.syncPagesToServer(storage, { allowWebProbe: false });
      const onServer = serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox');
      if (variant.mode === '400-one') {
        // Permanent first-attempt 4xx now quarantines the intent as held (notice + choice) instead of
        // silently retrying it forever on every later push.
        expect(onServer).toBe(false);
        expect(desktopHasAmbiguousDelta()).toBe(true);
        expect(await P.reapplyDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
        expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);
      } else {
        expect(onServer).toBe(variant.op === 'open');
      }
    }
  });

  test('a newer pin during GET with failing live writes sends no PUT and keeps W durable', async () => {
    const key = 'choir_sk_test-put-cleanup-write-failure';
    bindSignedIn(key, 'comp-put-cleanup-write-failure');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-put-cleanup-write-failure' });
    let puts = 0;
    let holdGet = false;
    let releaseGet!: () => void;
    let getStarted!: () => void;
    const getGate = new Promise<void>((r) => { releaseGet = r; });
    const getSeen = new Promise<void>((r) => { getStarted = r; });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        puts += 1;
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      if (holdGet) {
        holdGet = false;
        getStarted();
        await getGate;
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    holdGet = true;
    const push = P.syncPagesToServer(storage, { allowWebProbe: false });
    await getSeen;
    await P.pagesPin(storage, 'paper:front');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    const fsAny = (storage as any).fs;
    const origWrite = fsAny.atomicWriteFile;
    fsAny.atomicWriteFile = async (p: string, d: Uint8Array) => {
      if (p === 'app:/data/desk-sync-delta.json') throw new Error('ENOSPC');
      return origWrite(p, d);
    };
    releaseGet();
    expect((await push).ok).toBe(false);
    await flushDesktopDeltaWrites();
    expect(puts).toBe(0);
    const durable = [DESK_SYNC_RECOVERY_FILE, DESK_SYNC_HELD_FILE, 'app:/data/desk-sync-delta.json']
      .some((p) => (files.get(p) ? new TextDecoder().decode(files.get(p)!) : '').includes('mailbox:inbox'));
    expect(durable).toBe(true);
  });

  test('a staged write replacing recovery preserves held W when held changed during the slow held write', async () => {
    const key = 'choir_sk_test-held-preserved-staged';
    bindSignedIn(key, 'comp-held-preserved-staged');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let nextRevision = 2;
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-held-preserved-staged' });
    let putFail = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (putFail) throw new Error('lost');
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(nextRevision++);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    const dec = (p: string): string => files.get(p) ? new TextDecoder().decode(files.get(p)!) : '';
    const durableW = (): boolean => ['app:/data/desk-sync-delta.json', DESK_SYNC_RECOVERY_FILE, DESK_SYNC_HELD_FILE]
      .some((p) => dec(p).includes('mailbox:inbox'));
    await P.syncPagesFromServer(storage, { allowWebProbe: false });
    await P.pagesOpen(storage, 'textures:', 'H');
    putFail = true;
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    putFail = false;
    serverDesktop = desktop({ owner_id: 'u-held-preserved-staged' });
    serverRevision = tok(20);
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(desktopHasAmbiguousDelta()).toBe(true);
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    putFail = true;
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    putFail = false;
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect(dec(DESK_SYNC_RECOVERY_FILE)).toContain('mailbox:inbox');
    serverDesktop = desktop({ owner_id: 'u-held-preserved-staged' });
    serverRevision = tok(30);

    let releaseHeld!: () => void;
    let heldStarted!: () => void;
    const heldGate = new Promise<void>((r) => { releaseHeld = r; });
    const heldSeen = new Promise<void>((r) => { heldStarted = r; });
    let gated = false;
    const bad: string[] = [];
    const fsAny = (storage as any).fs;
    const origWrite = fsAny.atomicWriteFile;
    const origRm = fsAny.rm;
    fsAny.atomicWriteFile = async (p: string, d: Uint8Array) => {
      if (!gated && p === DESK_SYNC_HELD_FILE) {
        gated = true;
        heldStarted();
        await heldGate;
      }
      await origWrite(p, d);
      if (!durableW()) bad.push(`write ${p}`);
    };
    fsAny.rm = async (p: string) => {
      await origRm(p);
      if (!durableW()) bad.push(`rm ${p}`);
    };
    const edit = P.pagesFocus(storage, 'radio:');
    await heldSeen;
    const pull = P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await new Promise((r) => setTimeout(r, 30));
    const push = P.syncPagesToServer(storage, { allowWebProbe: false });
    await new Promise((r) => setTimeout(r, 30));
    releaseHeld();
    await edit;
    await pull;
    await push;
    await flushDesktopDeltaWrites();
    expect(bad).toEqual([]);
    expect(durableW()).toBe(true);
  });

  test('reopening a pinned page whose close is in an inflight push keeps the pin removed across failures and reload', async () => {
    for (const mode of ['get-fail', '400', 'lost-put', 'crash-get', 'push-success', 'close-open-before-push'] as const) {
      P.forget();
      resetDesktopSyncForTest();
      const key = `choir_sk_test-inflight-close-reopen-${mode}`;
      bindSignedIn(key, `comp-inflight-close-reopen-${mode}`);
      const { storage } = memStorage();
      let serverRevision = tok(1);
      let nextRevision = 2;
      const textures = exactWin('textures:', { x: 30, y: 30, width: 500, height: 400 }, 3);
      const pinnedTextures = { ...textures, app_context: { ...textures.app_context, pinned: true } };
      let serverDesktop: Record<string, any> = desktop({
        owner_id: `u-inflight-close-reopen-${mode}`,
        windows: [...desktop({ owner_id: 'x' }).windows, pinnedTextures],
      });
      let holdGet = false;
      let getGate: Promise<void> | null = null;
      let releaseGet!: () => void;
      let getStarted!: () => void;
      const getSeen = new Promise<void>((r) => { getStarted = r; });
      let failGet = false;
      let firstPut = true;
      let return400 = false;
      let losePut = false;
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') {
          if (firstPut && return400) {
            firstPut = false;
            return new Response('{}', { status: 400 });
          }
          if (firstPut && losePut) {
            firstPut = false;
            throw new Error('lost before apply');
          }
          firstPut = false;
          const body = JSON.parse(String(init.body));
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(nextRevision++);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        if (holdGet) {
          holdGet = false;
          getStarted();
          await getGate;
        }
        if (failGet) throw new Error('get failed');
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      const serverPinned = (): boolean | undefined =>
        serverDesktop.windows.find((w: any) => w.window_id === 'textures:')?.app_context?.pinned;
      await P.syncPagesFromServer(storage, { allowWebProbe: false });
      expect((await P.pagesView(storage)).rows.find((r) => r.address === 'textures:')?.pinned).toBe(true);
      await P.pagesClose(storage, 'textures:');
      await P.flushPages();
      await flushDesktopDeltaWrites();

      if (mode === 'close-open-before-push') {
        await P.pagesOpen(storage, 'textures:', 'Textures');
        expect((await P.pagesView(storage)).rows.find((r) => r.address === 'textures:')?.pinned).toBe(false);
        expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
      } else {
        holdGet = true;
        getGate = new Promise<void>((r) => { releaseGet = r; });
        if (mode === 'get-fail') failGet = true;
        if (mode === '400') return400 = true;
        if (mode === 'lost-put') losePut = true;
        const push = P.syncPagesToServer(storage, { allowWebProbe: false });
        await getSeen;
        await P.pagesOpen(storage, 'textures:', 'Textures');
        await P.flushPages();
        await flushDesktopDeltaWrites();
        if (mode === 'crash-get') {
          P.forget();
          resetDesktopSyncForTest();
          bindSignedIn(key, `comp-inflight-close-reopen-${mode}`);
          releaseGet();
          await push;
        } else {
          releaseGet();
          await push;
        }
        await flushDesktopDeltaWrites();
        if (mode !== 'crash-get') {
          P.forget();
          resetDesktopSyncForTest();
          bindSignedIn(key, `comp-inflight-close-reopen-${mode}`);
        }
        failGet = false;
        return400 = false;
        losePut = false;
        getGate = null;
        await P.pagesView(storage);
        await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
        await P.syncPagesToServer(storage, { allowWebProbe: false });
      }
      expect(serverPinned()).toBe(false);
      const rows = (await P.pagesView(storage)).rows;
      expect(rows.find((r) => r.address === 'textures:')?.pinned).toBe(false);
    }
  });

  test('non-forced cached pull keeps live and staged pending pages visible and in PAGES_FILE', async () => {
    const key = 'choir_sk_test-nonforced-cached-pull';
    bindSignedIn(key, 'comp-nonforced-cached-pull');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-nonforced-cached-pull' });
    let offline = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (offline) throw new Error('offline');
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await P.pagesOpen(storage, 'textures:', 'Textures');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    offline = true;
    const res = await P.syncPagesFromServer(storage, { allowWebProbe: false });
    expect(res.ok).toBe(true);
    const rows = (await P.pagesView(storage)).rows.map((r) => r.address);
    expect(rows).toContain('mailbox:inbox');
    expect(rows).toContain('textures:');
    const disk = JSON.parse(new TextDecoder().decode(files.get(P.PAGES_FILE)!));
    expect(disk.pages.map((p: { address: string }) => p.address)).toEqual(expect.arrayContaining(['mailbox:inbox', 'textures:']));
    expect(hasPendingDesktopDelta()).toBe(true);

    // Staged pre-PUT delta (inflightRecord still null) is also overlaid by a non-forced cached pull.
    offline = false;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.pagesOpen(storage, 'pub:/pub/texture/staged-cached', 'Staged Cached');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    let holdGet = true;
    let releaseGet!: () => void;
    let getStarted!: () => void;
    const getGate = new Promise<void>((r) => { releaseGet = r; });
    const getSeen = new Promise<void>((r) => { getStarted = r; });
    const baseFetch = globalThis.fetch as unknown as (u: string, init?: RequestInit) => Promise<Response>;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (holdGet && String(u).endsWith(DESKTOP_STATE_PATH) && init?.method !== 'PUT') {
        holdGet = false;
        getStarted();
        await getGate;
      }
      return baseFetch(u, init);
    }) as never;
    const push = P.syncPagesToServer(storage, { allowWebProbe: false });
    await getSeen;
    const cached = await pullDesktopState(storage, { allowWebProbe: false });
    expect(cached?.remote.byAddress.has('pub:/pub/texture/staged-cached')).toBe(true);
    releaseGet();
    await push;
    await flushDesktopDeltaWrites();
  });

  test('Reapply that commits bumps the desktop sync epoch for web desk reload', async () => {
    const key = 'choir_sk_test-reapply-epoch';
    bindSignedIn(key, 'comp-reapply-epoch');
    const { storage } = memStorage();
    let serverRevision = tok(1);
    let nextRevision = 2;
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-reapply-epoch' });
    let losePut = true;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (losePut) {
          losePut = false;
          throw new Error('lost before apply');
        }
        const body = JSON.parse(String(init.body));
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(nextRevision++);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    serverDesktop = desktop({ owner_id: 'u-reapply-epoch' });
    serverRevision = tok(20);
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    expect(desktopHasAmbiguousDelta()).toBe(true);
    const epochBefore = desktopSyncEpoch();
    expect(await P.reapplyDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
    expect(desktopSyncEpoch()).toBeGreaterThan(epochBefore);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(true);
  });

  test('failed Reapply writes keep the held file so the change and notice survive reload', async () => {
    const key = 'choir_sk_test-reapply-storage-failure';
    bindSignedIn(key, 'comp-reapply-storage-failure');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let nextRevision = 2;
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-reapply-storage-failure' });
    let losePut = true;
    let offline = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (offline) throw new Error('offline');
      if (init?.method === 'PUT') {
        if (losePut) {
          losePut = false;
          throw new Error('lost before apply');
        }
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(nextRevision++);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    serverDesktop = desktop({ owner_id: 'u-reapply-storage-failure' });
    serverRevision = tok(20);
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!)).toContain('mailbox:inbox');
    const fsAny = (storage as any).fs;
    const origWrite = fsAny.atomicWriteFile;
    fsAny.atomicWriteFile = async () => { throw new Error('ENOSPC'); };
    offline = true;
    const epochBeforeFailedReapply = desktopSyncEpoch();
    expect(await P.reapplyDesktopRecovery(storage, { allowWebProbe: false })).toBe(false);
    expect(desktopSyncEpoch()).toBeGreaterThan(epochBeforeFailedReapply);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);
    expect(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!)).toContain('mailbox:inbox');
    fsAny.atomicWriteFile = origWrite;
    offline = false;
    P.forget();
    resetDesktopSyncForTest();
    bindSignedIn(key, 'comp-reapply-storage-failure');
    await P.pagesView(storage);
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    expect((await desktopSyncRecoveryView(storage)).active).toBe(true);
  });

  test('opening a page while a forced pull saves the desk cache leaves the page visible and saved', async () => {
    const key = 'choir_sk_test-pull-cache-open-race';
    bindSignedIn(key, 'comp-pull-cache-open-race');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-pull-cache-open-race' });
    let offline = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (offline) throw new Error('offline');
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(2);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    let releaseDeskWrite!: () => void;
    let deskWriteStarted!: () => void;
    const deskGate = new Promise<void>((r) => { releaseDeskWrite = r; });
    const deskSeen = new Promise<void>((r) => { deskWriteStarted = r; });
    let gated = false;
    const fsAny = (storage as any).fs;
    const origWrite = fsAny.atomicWriteFile;
    fsAny.atomicWriteFile = async (p: string, d: Uint8Array) => {
      if (!gated && p === DESK_FRAMES_FILE) {
        gated = true;
        deskWriteStarted();
        await deskGate;
      }
      return origWrite(p, d);
    };
    const pull = P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await deskSeen;
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    offline = true;
    releaseDeskWrite();
    await pull;
    fsAny.atomicWriteFile = origWrite;
    expect(hasPendingDesktopDelta()).toBe(true);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('mailbox:inbox');
    const disk = JSON.parse(new TextDecoder().decode(files.get(P.PAGES_FILE)!));
    expect(disk.pages.map((p: { address: string }) => p.address)).toContain('mailbox:inbox');
    offline = false;
  });

  test('cached non-forced pull over a Svelte-only desktop keeps preexisting local pages plus pending opens', async () => {
    const key = 'choir_sk_test-svelte-cached-preserve';
    bindSignedIn(key, 'comp-svelte-cached-preserve');
    const { storage, files } = memStorage();
    files.set(P.PAGES_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: sha256(key),
      pages: [
        { address: 'radio:', kind: 'radio', title: 'Autoradio', opener: '', pinned: false },
        { address: 'paper:front', kind: 'paper', title: 'Paper', opener: 'radio:', pinned: true },
        { address: 'textures:', kind: 'textures', title: 'Textures', opener: 'radio:', pinned: false },
      ],
      recency: ['textures:', 'paper:front', 'radio:'],
    })));
    let serverRevision = tok(1);
    let serverDesktop: Record<string, any> = {
      owner_id: 'u-svelte-cached-preserve', desktop_id: 'primary', active_window_id: '', windows: [SVELTE_WINDOW],
    };
    let offline = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (offline) throw new Error('offline');
      if (init?.method === 'PUT') return new Response('{}', { status: 500 });
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    const before = (await P.pagesView(storage)).rows;
    expect(before.map((r) => r.address)).toEqual(expect.arrayContaining(['radio:', 'paper:front', 'textures:']));
    expect(before.find((r) => r.address === 'paper:front')?.pinned).toBe(true);
    offline = true;
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    const res = await P.syncPagesFromServer(storage, { allowWebProbe: false });
    expect(res.ok).toBe(true);
    const rows = (await P.pagesView(storage)).rows;
    expect(rows.map((r) => r.address)).toEqual(expect.arrayContaining(['radio:', 'paper:front', 'textures:', 'mailbox:inbox']));
    expect(rows.find((r) => r.address === 'paper:front')?.pinned).toBe(true);
    const disk = JSON.parse(new TextDecoder().decode(files.get(P.PAGES_FILE)!));
    expect(disk.pages.map((p: { address: string }) => p.address)).toEqual(expect.arrayContaining(['radio:', 'paper:front', 'textures:', 'mailbox:inbox']));
    expect(disk.exactRemote).not.toBe(true);
  });

  test('a permanent non-409 4xx on retry quarantines the sent intent as held and lets newer live pending sync', async () => {
    const key = 'choir_sk_test-permanent-4xx-retry';
    bindSignedIn(key, 'comp-permanent-4xx-retry');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let nextRevision = 2;
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-permanent-4xx-retry' });
    let firstPut503 = true;
    let rejectW413 = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (firstPut503) {
          firstPut503 = false;
          return new Response('{}', { status: 503 });
        }
        const body = JSON.parse(String(init.body));
        if (rejectW413 && (body.windows as any[]).some((w) => w.window_id === 'mailbox:inbox')) {
          return new Response('{}', { status: 413 });
        }
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(nextRevision++);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false); // 503, W kept inflight
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(true);
    rejectW413 = true;
    await P.pagesOpen(storage, 'pub:/pub/texture/x-after-413', 'X');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!)).toContain('mailbox:inbox');
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'pub:/pub/texture/x-after-413')).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
  });

  test('hydration loading a stored close after an open keeps the open pin explicit', async () => {
    const key = 'choir_sk_test-hydration-close-open-pin';
    bindSignedIn(key, 'comp-hydration-close-open-pin');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let nextRevision = 2;
    const textures = exactWin('textures:', { x: 30, y: 30, width: 500, height: 400 }, 3);
    const pinnedTextures = { ...textures, app_context: { ...textures.app_context, pinned: true } };
    let serverDesktop: Record<string, any> = desktop({
      owner_id: 'u-hydration-close-open-pin',
      windows: [...desktop({ owner_id: 'x' }).windows, pinnedTextures],
    });
    let losePut = true;
    let failRecoveryRead = false;
    const fsAny = (storage as any).fs;
    const origRead = fsAny.readFile;
    const origWrite = fsAny.atomicWriteFile;
    fsAny.readFile = async (p: string) => {
      if (failRecoveryRead && p === DESK_SYNC_RECOVERY_FILE) {
        failRecoveryRead = false;
        const err = new Error('EIO'); (err as any).code = 'EIO'; throw err;
      }
      return origRead(p);
    };
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (losePut) {
          losePut = false;
          throw new Error('lost before apply');
        }
        const body = JSON.parse(String(init.body));
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(nextRevision++);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    const pinOf = () => serverDesktop.windows.find((w: any) => w.window_id === 'textures:')?.app_context?.pinned;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    expect((await P.pagesView(storage)).rows.find((r) => r.address === 'textures:')?.pinned).toBe(true);
    await P.pagesClose(storage, 'textures:');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await flushDesktopDeltaWrites();
    expect(new TextDecoder().decode(files.get(DESK_SYNC_RECOVERY_FILE)!)).toContain('textures:');

    P.forget();
    resetDesktopSyncForTest();
    bindSignedIn(key, 'comp-hydration-close-open-pin');
    failRecoveryRead = true;
    await P.pagesView(storage); // recovery read EIO: hydration not latched yet
    await P.pagesOpen(storage, 'textures:', 'Textures');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect(failRecoveryRead).toBe(false);
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(pinOf()).toBe(false);
    expect((await P.pagesView(storage)).rows.find((r) => r.address === 'textures:')?.pinned).toBe(false);
    fsAny.readFile = origRead;
    fsAny.atomicWriteFile = origWrite;
  });

  test('pinning a URL-previewed page before any pull records its open and keeps the pin through push', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    try {
      const key = 'choir_sk_test-url-preview-pin';
      bindSignedIn(key, 'comp-url-preview-pin');
      const { storage, files } = memStorage();
      let serverRevision = tok(1);
      let nextRevision = 2;
      const targetAddr = 'pub:/pub/texture/url-pin';
      let serverDesktop: Record<string, any> = desktop({
        owner_id: 'u-url-preview-pin',
        windows: [...desktop({ owner_id: 'x' }).windows, exactWin(targetAddr, { x: 30, y: 30, width: 500, height: 400 }, 3)],
      });
      let losePut = true;
      let offline = false;
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (offline) throw new Error('offline');
        if (init?.method === 'PUT') {
          if (losePut) {
            losePut = false;
            throw new Error('lost before apply');
          }
          const body = JSON.parse(String(init.body));
          if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(nextRevision++);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
      await P.pagesClose(storage, targetAddr);
      await P.flushPages();
      await flushDesktopDeltaWrites();
      expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
      await flushDesktopDeltaWrites();
      expect(new TextDecoder().decode(files.get(DESK_SYNC_RECOVERY_FILE)!)).toContain(targetAddr);

      host.choirWeb = { href: () => 'https://choir.news/pub/texture/url-pin', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
      P.forget();
      resetDesktopSyncForTest();
      bindSignedIn(key, 'comp-url-preview-pin');
      offline = true;
      const preview = await P.pagesView(storage);
      expect(preview.rows.map((r) => r.address)).toContain(targetAddr);
      await P.syncPagesFromServer(storage, { allowWebProbe: true, force: true });
      await P.pagesPin(storage, targetAddr); // true
      await P.flushPages();
      await flushDesktopDeltaWrites();
      offline = false;
      await P.syncPagesToServer(storage, { allowWebProbe: true });
      const win = serverDesktop.windows.find((w: any) => w.window_id === targetAddr);
      expect(win).toBeTruthy();
      expect(win?.app_context?.pinned).toBe(true);
      expect((await P.pagesView(storage)).rows.find((r) => r.address === targetAddr)?.pinned).toBe(true);
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('Reapply joining an in-flight push still raises the epoch and syncs both held and newer edits', async () => {
    const key = 'choir_sk_test-reapply-join-inflight';
    bindSignedIn(key, 'comp-reapply-join-inflight');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let nextRevision = 2;
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-reapply-join-inflight' });
    let losePut = true;
    let holdGet = false;
    let getReleased = false;
    let releaseGet!: () => void;
    let getStarted!: () => void;
    const getGate = new Promise<void>((r) => { releaseGet = r; });
    const getSeen = new Promise<void>((r) => { getStarted = r; });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (losePut) {
          losePut = false;
          throw new Error('lost before apply');
        }
        const body = JSON.parse(String(init.body));
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(nextRevision++);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      if (holdGet) {
        holdGet = false;
        getStarted();
        await getGate;
        getReleased = true;
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Held');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    serverDesktop = desktop({ owner_id: 'u-reapply-join-inflight' });
    serverRevision = tok(20);
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(new TextDecoder().decode(files.get(DESK_SYNC_HELD_FILE)!)).toContain('mailbox:inbox');

    await P.pagesOpen(storage, 'pub:/pub/texture/older-live', 'Older Live');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    holdGet = true;
    const push = P.syncPagesToServer(storage, { allowWebProbe: false });
    await getSeen;
    const epochBefore = desktopSyncEpoch();
    const reapply = P.reapplyDesktopRecovery(storage, { allowWebProbe: false });
    await new Promise((r) => setTimeout(r, 20));
    expect(desktopSyncEpoch()).toBeGreaterThan(epochBefore); // rose while the other push is still blocked
    expect(getReleased).toBe(false);
    releaseGet();
    await push;
    await reapply;
    await flushDesktopDeltaWrites();
    const ids = serverDesktop.windows.map((w: any) => w.window_id);
    expect(ids).toEqual(expect.arrayContaining(['mailbox:inbox', 'pub:/pub/texture/older-live']));
  });

  test('Discard after a reconnect pull and rejected retry removes the discarded open/pin/close and bumps epoch', async () => {
    for (const intent of ['open', 'pin', 'close'] as const) {
      P.forget();
      resetDesktopSyncForTest();
      const key = `choir_sk_test-discard-after-413-${intent}`;
      bindSignedIn(key, `comp-discard-after-413-${intent}`);
      const { storage, files } = memStorage();
      let serverRevision = tok(1);
      let nextRevision = 2;
      let serverDesktop: Record<string, any> = desktop({ owner_id: `u-discard-after-413-${intent}` });
      let firstPut503 = true;
      let reject413 = false;
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') {
          if (firstPut503) {
            firstPut503 = false;
            return new Response('{}', { status: 503 });
          }
          if (reject413) return new Response('{}', { status: 413 });
          const body = JSON.parse(String(init.body));
          if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
          serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
          serverRevision = tok(nextRevision++);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
      if (intent === 'open') await P.pagesOpen(storage, 'mailbox:inbox', 'W');
      else if (intent === 'pin') await P.pagesPin(storage, 'paper:front');
      else await P.pagesClose(storage, 'paper:front');
      await P.flushPages();
      await flushDesktopDeltaWrites();
      expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
      reject413 = true;
      const pulled = await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
      expect(pulled.ok).toBe(true);
      expect(desktopHasAmbiguousDelta()).toBe(true);
      const epochBefore = desktopSyncEpoch();
      expect(await P.discardDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
      expect(desktopSyncEpoch()).toBeGreaterThan(epochBefore);
      expect(desktopHasAmbiguousDelta()).toBe(false);
      const rows = (await P.pagesView(storage)).rows;
      if (intent === 'open') {
        expect(rows.map((r) => r.address)).not.toContain('mailbox:inbox');
        expect(cachedRemoteDesktop()?.remote.byAddress.has('mailbox:inbox')).toBe(false);
      } else if (intent === 'pin') {
        expect(rows.find((r) => r.address === 'paper:front')?.pinned).toBe(false);
        expect(serverDesktop.windows.find((w: any) => w.window_id === 'paper:front')?.app_context?.pinned).toBe(false);
      } else {
        expect(rows.map((r) => r.address)).toContain('paper:front');
        expect(serverDesktop.windows.some((w: any) => w.window_id === 'paper:front')).toBe(true);
      }
      await P.syncPagesToServer(storage, { allowWebProbe: false });
      await flushDesktopDeltaWrites();
      expect(files.has(DESK_SYNC_HELD_FILE)).toBe(false);
    }
  });

  test('Discard rewrites desk-frames cache to raw committed geometry so a discarded drag does not survive offline reload', async () => {
    const key = 'choir_sk_test-discard-desk-cache';
    const owner = sha256(key);
    bindSignedIn(key, 'comp-discard-desk-cache');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let nextRevision = 2;
    const serverDesktop: Record<string, any> = desktop({ owner_id: 'u-discard-desk-cache' });
    let firstPut413 = true;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (firstPut413) {
          firstPut413 = false;
          return new Response('{}', { status: 413 });
        }
        const body = JSON.parse(String(init.body));
        serverDesktop.windows = body.windows; serverDesktop.active_window_id = body.active_window_id;
        serverRevision = tok(nextRevision++);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    // A pending desk drag was cached into desk-frames.json (x=300) while the push rejected it as held.
    const rawDesk = JSON.parse(new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!));
    rawDesk.frames = rawDesk.frames.map((f: any) => f.address === 'paper:front' ? { ...f, x: 300, y: 180 } : f);
    files.set(DESK_FRAMES_FILE, new TextEncoder().encode(JSON.stringify(rawDesk)));
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(await P.discardDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
    await flushDesktopDeltaWrites();
    const rewritten = JSON.parse(new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!));
    expect(rewritten.ownerDigest).toBe(owner);
    expect(rewritten.frames.find((f: any) => f.address === 'paper:front')?.x).toBe(100);
    expect(rewritten.frames.find((f: any) => f.address === 'paper:front')?.y).toBe(80);
  });

  test('absorbed recovery record is removed on push before any pull when owner hint is known', async () => {
    const key = 'choir_sk_test-absorbed-no-pull-recovery';
    const owner = sha256(key);
    bindSignedIn(key, 'comp-absorbed-no-pull-recovery');
    const { storage, files } = memStorage();
    files.set(DESK_SYNC_RECOVERY_FILE, new TextEncoder().encode(JSON.stringify({
      ownerDigest: owner,
      baseRevision: tok(1),
      delta: {
        ownerDigest: owner,
        opened: [{ address: 'mailbox:inbox', kind: 'mailbox', title: 'W', opener: '', pinned: false }],
        closed: [],
        pinned: [],
        focused: 'mailbox:inbox',
        frameOps: [],
        stageFocus: null,
        seq: 1,
        held: false,
      },
    })));
    let serverRevision = tok(2);
    const serverDesktop = desktop({ owner_id: 'u-absorbed-no-pull-recovery' });
    serverDesktop.windows = [
      ...serverDesktop.windows,
      exactWin('mailbox:inbox', { x: 70, y: 70, width: 600, height: 400 }, 3),
    ];
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') return new Response('{}', { status: 500 });
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    await flushDesktopDeltaWrites();
    expect(files.has(DESK_SYNC_RECOVERY_FILE)).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(false);
  });

  test('Reapply of a still-rejected held record keeps it held and discard/new edits do not wedge', async () => {
    const key = 'choir_sk_test-reapply-still-rejected';
    bindSignedIn(key, 'comp-reapply-still-rejected');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let nextRevision = 2;
    let serverDesktop: Record<string, any> = desktop({ owner_id: 'u-reapply-still-rejected' });
    let loseNextPut = true;
    let rejectW413 = false;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        if (rejectW413 && (body.windows as any[]).some((w) => w.window_id === 'mailbox:inbox')) {
          return new Response('{}', { status: 413 });
        }
        if (loseNextPut) {
          loseNextPut = false;
          throw new Error('lost before apply');
        }
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = tok(nextRevision++);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false); // lost ACK/inflight W
    rejectW413 = true;
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false); // retry 413 -> held W
    expect(desktopHasAmbiguousDelta()).toBe(true);
    await P.pagesOpen(storage, 'textures:', 'X');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'textures:')).toBe(true);
    // Reapply while still rejected must return to held, not wedge live pending.
    expect(await P.reapplyDesktopRecovery(storage, { allowWebProbe: false })).toBe(false);
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(await P.discardDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
    expect(desktopHasAmbiguousDelta()).toBe(false);
    await P.pagesOpen(storage, 'activity:', 'Y');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'activity:')).toBe(true);
    // Reload: subsequent edits still sync; held W was discarded and refused reapply did not wedge.
    P.forget();
    resetDesktopSyncForTest();
    bindSignedIn(key, 'comp-reapply-still-rejected');
    rejectW413 = false;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.pagesOpen(storage, 'notebook:', 'Z');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'notebook:')).toBe(true);
    expect(serverDesktop.windows.some((w: any) => w.window_id === 'mailbox:inbox')).toBe(false);
    expect(files.has('app:/data/desk-sync-delta.json')).toBe(false);
  });

  test('launch preview with a missing cache pinned before any pull survives the first pull', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    try {
      for (const remoteHasExact of [true, false] as const) {
        resetSeam();
        resetWebRoute();
        P.forget();
        resetDesktopSyncForTest();
        const key = `choir_sk_test-launch-preview-no-cache-${remoteHasExact}`;
        bindSignedIn(key, `comp-launch-preview-no-cache-${remoteHasExact}`);
        const { storage } = memStorage();
        const targetAddr = 'pub:/pub/texture/preview-no-cache';
        host.choirWeb = { href: () => 'https://choir.news/pub/texture/preview-no-cache', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
        let serverRevision = tok(1);
        const serverDesktop: Record<string, any> = remoteHasExact
          ? desktop({ owner_id: `u-launch-preview-no-cache-${remoteHasExact}` })
          : { owner_id: `u-launch-preview-no-cache-${remoteHasExact}`, desktop_id: 'primary', active_window_id: '', windows: [] };
        globalThis.fetch = (async (u: string, init?: RequestInit) => {
          if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
          if (init?.method === 'PUT') {
            const body = JSON.parse(String(init.body));
            serverDesktop.windows = body.windows; serverDesktop.active_window_id = body.active_window_id;
            serverRevision = tok(2);
            return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
          }
          return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
        }) as never;
        const preview = await P.pagesView(storage);
        expect(preview.rows.map((r) => r.address)).toContain(targetAddr);
        const pinned = await P.pagesPin(storage, targetAddr);
        expect(pinned.rows.find((r) => r.address === targetAddr)?.pinned).toBe(true);
        await P.flushPages();
        const synced = await P.syncPagesFromServer(storage, { allowWebProbe: true, force: true });
        expect(synced.ok).toBe(true);
        expect(synced.pages.rows.find((r) => r.address === targetAddr)?.pinned).toBe(true);
        const win = (serverDesktop.windows as any[]).find((w) => w.window_id === targetAddr);
        expect(win).toBeTruthy();
        expect(win?.app_context?.pinned).toBe(true);
      }
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('Reapply of a held unconfirmed open keeps a newer pin made while the PUT was in flight', async () => {
    const key = 'choir_sk_test-held-open-pin-reapply';
    bindSignedIn(key, 'comp-held-open-pin-reapply');
    const { storage } = memStorage();
    let serverRevision = tok(1);
    let nextRevision = 2;
    let loseFirstPut = true;
    const serverDesktop: Record<string, any> = desktop({ owner_id: 'u-held-open-pin-reapply' });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (loseFirstPut) {
          loseFirstPut = false;
          throw new Error('timeout before apply');
        }
        const body = JSON.parse(String(init.body));
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop.windows = body.windows; serverDesktop.active_window_id = body.active_window_id;
        serverRevision = tok(nextRevision++);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.pagesOpen(storage, 'mailbox:inbox', 'W');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false); // timeout; inflight open W
    await P.pagesPin(storage, 'mailbox:inbox');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    // Another client advances the revision without W; the next push classifies W as held while
    // the newer live pin still has to survive Reapply on the page absent from the base.
    serverRevision = tok(2);
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await flushDesktopDeltaWrites();
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect((serverDesktop.windows as any[]).some((w) => w.window_id === 'mailbox:inbox')).toBe(false);
    expect(await P.reapplyDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
    await flushDesktopDeltaWrites();
    const win = (serverDesktop.windows as any[]).find((w) => w.window_id === 'mailbox:inbox');
    expect(win).toBeTruthy();
    expect(win?.app_context?.pinned).toBe(true);
    expect((await P.pagesView(storage)).rows.find((r) => r.address === 'mailbox:inbox')?.pinned).toBe(true);
  });

  test('Reapply does not close a page pinned, focused or dragged after its close became held', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    try {
      for (const op of ['pin', 'focus', 'drag'] as const) {
        resetSeam();
        resetWebRoute();
        P.forget();
        resetDesktopSyncForTest();
        const key = `choir_sk_test-held-close-newer-${op}`;
        bindSignedIn(key, `comp-held-close-newer-${op}`);
        const { storage } = memStorage();
        let serverRevision = tok(1);
        let nextRevision = 2;
        let rejectPut413 = true;
        const serverDesktop: Record<string, any> = desktop({
          owner_id: `u-held-close-newer-${op}`,
          windows: [...desktop({ owner_id: 'x' }).windows, exactWin('textures:', { x: 30, y: 30, width: 500, height: 400 }, 3)],
        });
        globalThis.fetch = (async (u: string, init?: RequestInit) => {
          if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
          if (init?.method === 'PUT') {
            if (rejectPut413) return new Response('{}', { status: 413 });
            const body = JSON.parse(String(init.body));
            serverDesktop.windows = body.windows; serverDesktop.active_window_id = body.active_window_id;
            serverRevision = tok(nextRevision++);
            return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
          }
          return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
        }) as never;
        await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
        await P.pagesClose(storage, 'textures:');
        await P.flushPages();
        await flushDesktopDeltaWrites();
        expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
        expect(desktopHasAmbiguousDelta()).toBe(true);
        rejectPut413 = false;
        await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
        expect((await P.pagesView(storage)).rows.map((r) => r.address)).toContain('textures:');
        if (op === 'pin') {
          await P.pagesPin(storage, 'textures:');
        } else if (op === 'focus') {
          await P.pagesFocus(storage, 'textures:');
        } else {
          const s = desktopSession(storage);
          const commitT = s.commit as (st: Awaited<ReturnType<typeof s.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
          const boot = await s.restore(DESK, false);
          await commitT(boot, DESK, { appliedToken: 1 });
          await commitT(moveWindow(boot, 'textures:', 50, 20, DESK), DESK, { appliedToken: 1 });
        }
        await P.flushPages();
        await flushDesktopDeltaWrites();
        await P.syncPagesToServer(storage, { allowWebProbe: false });
        await flushDesktopDeltaWrites();
        expect(desktopHasAmbiguousDelta()).toBe(false); // newer same-page intent supersedes the held close
        expect((serverDesktop.windows as any[]).some((w) => w.window_id === 'textures:')).toBe(true);
        await P.reapplyDesktopRecovery(storage, { allowWebProbe: false });
        await flushDesktopDeltaWrites();
        const kept = (serverDesktop.windows as any[]).find((w) => w.window_id === 'textures:');
        expect(kept).toBeTruthy();
        if (op === 'pin') expect(kept?.app_context?.pinned).toBe(true);
        if (op === 'drag') expect(kept?.geometry?.x).toBe(80);
      }
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('reconciling an uncertain PUT on a Svelte-only remote preserves the local Exact desk layout', async () => {
    const key = 'choir_sk_test-svelte-only-layout';
    const owner = sha256(key);
    bindSignedIn(key, 'comp-svelte-only-layout');
    const { storage, files } = memStorage();
    const enc = new TextEncoder();
    files.set(P.PAGES_FILE, enc.encode(JSON.stringify({
      ownerDigest: owner,
      pages: [
        { address: 'radio:', kind: 'radio', title: 'Autoradio', opener: '', pinned: false },
        { address: 'paper:front', kind: 'paper', title: 'Paper', opener: 'radio:', pinned: true },
      ],
      recency: ['paper:front', 'radio:'],
    })));
    files.set(DESK_FRAMES_FILE, enc.encode(JSON.stringify({
      ownerDigest: owner,
      focus: 'paper:front',
      frames: [
        { address: 'radio:', x: 10, y: 10, w: 500, h: 400, z: 0 },
        { address: 'paper:front', x: 100, y: 80, w: 600, h: 460, z: 1 },
      ],
    })));
    let serverRevision = tok(1);
    const serverDesktop: Record<string, any> = {
      owner_id: 'u-svelte-only-layout', desktop_id: 'primary', active_window_id: SVELTE_WINDOW.window_id, windows: [SVELTE_WINDOW],
    };
    let loseFirstPut = true;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (loseFirstPut) {
          loseFirstPut = false;
          throw new Error('timeout before apply');
        }
        return new Response('{}', { status: 409 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    serverRevision = tok(2);
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await flushDesktopDeltaWrites();
    expect(desktopHasAmbiguousDelta()).toBe(true);
    const disk = JSON.parse(new TextDecoder().decode(files.get(DESK_FRAMES_FILE)!));
    expect(disk.frames.find((f: any) => f.address === 'paper:front')).toMatchObject({ x: 100, y: 80, w: 600, h: 460 });
    expect(disk.frames.some((f: any) => f.address === 'radio:')).toBe(true);
  });

  test('pin on a launch preview before pull and focus during a slow first pull keeps the pin', async () => {
    const host = globalThis as { choirWeb?: unknown };
    const prevWeb = host.choirWeb;
    try {
      const key = 'choir_sk_test-preview-slow-focus';
      bindSignedIn(key, 'comp-preview-slow-focus');
      const { storage } = memStorage();
      const targetAddr = 'pub:/pub/texture/preview-slow-focus';
      host.choirWeb = { href: () => 'https://choir.news/pub/texture/preview-slow-focus', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
      let serverRevision = tok(1);
      let nextRevision = 2;
      let slowGet = true;
      let releaseGet!: () => void;
      let getStarted!: () => void;
      const gate = new Promise<void>((r) => { releaseGet = r; });
      const started = new Promise<void>((r) => { getStarted = r; });
      const serverDesktop: Record<string, any> = desktop({ owner_id: 'u-preview-slow-focus' });
      globalThis.fetch = (async (u: string, init?: RequestInit) => {
        if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
        if (init?.method === 'PUT') {
          const body = JSON.parse(String(init.body));
          if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
          serverDesktop.windows = body.windows; serverDesktop.active_window_id = body.active_window_id;
          serverRevision = tok(nextRevision++);
          return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
        }
        if (slowGet) {
          slowGet = false;
          getStarted();
          await gate;
        }
        return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
      }) as never;
      const preview = await P.pagesView(storage);
      expect(preview.rows.map((r) => r.address)).toContain(targetAddr);
      const pinned = await P.pagesPin(storage, targetAddr);
      expect(pinned.rows.find((r) => r.address === targetAddr)?.pinned).toBe(true);
      await P.flushPages();
      const pullP = P.syncPagesFromServer(storage, { allowWebProbe: true, force: true });
      await started;
      // The pull bound the session owner before its slow GET; focusing the same preview now materializes it.
      await P.pagesFocus(storage, targetAddr);
      releaseGet();
      const synced = await pullP;
      expect(synced.ok).toBe(true);
      await flushDesktopDeltaWrites();
      expect(synced.pages.rows.find((r) => r.address === targetAddr)?.pinned).toBe(true);
      const win = (serverDesktop.windows as any[]).find((w) => w.window_id === targetAddr);
      expect(win).toBeTruthy();
      expect(win?.app_context?.pinned).toBe(true);
    } finally {
      host.choirWeb = prevWeb;
    }
  });

  test('Reapply of a held unconfirmed open preserves a newer drag geometry', async () => {
    const key = 'choir_sk_test-held-open-drag-reapply';
    bindSignedIn(key, 'comp-held-open-drag-reapply');
    const { storage } = memStorage();
    let serverRevision = tok(1);
    let nextRevision = 2;
    let loseFirstPut = true;
    const serverDesktop: Record<string, any> = desktop({ owner_id: 'u-held-open-drag-reapply' });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (loseFirstPut) {
          loseFirstPut = false;
          throw new Error('timeout before apply');
        }
        const body = JSON.parse(String(init.body));
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop.windows = body.windows; serverDesktop.active_window_id = body.active_window_id;
        serverRevision = tok(nextRevision++);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    const s = desktopSession(storage);
    const commitT = s.commit as (st: Awaited<ReturnType<typeof s.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
    const boot = await s.restore(DESK, false);
    await commitT(boot, DESK, { appliedToken: 1 });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false); // timeout; inflight open W
    const dragged = moveWindow(openWindow(boot, 'mailbox:inbox', DESK), 'mailbox:inbox', 60, 30, DESK);
    const target = dragged.frames.find((f) => f.address === 'mailbox:inbox')!;
    await commitT(dragged, DESK, { appliedToken: 1 });
    await P.flushPages();
    await flushDesktopDeltaWrites();
    serverRevision = tok(2);
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    await flushDesktopDeltaWrites();
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(await P.reapplyDesktopRecovery(storage, { allowWebProbe: false })).toBe(true);
    await flushDesktopDeltaWrites();
    const win = (serverDesktop.windows as any[]).find((w) => w.window_id === 'mailbox:inbox');
    expect(win).toBeTruthy();
    expect(win?.app_context?.has_geometry).toBe(true);
    expect(win?.geometry).toMatchObject({ x: target.x, y: target.y, width: target.w, height: target.h });
  });

  test('unchanged-base retry keeps a pin on an unconfirmed open when the page is opened again', async () => {
    const key = 'choir_sk_test-retry-open-pin';
    bindSignedIn(key, 'comp-retry-open-pin');
    const { storage } = memStorage();
    let serverRevision = tok(1);
    let nextRevision = 2;
    let loseFirstPut = true;
    const serverDesktop: Record<string, any> = desktop({ owner_id: 'u-retry-open-pin' });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (loseFirstPut) {
          loseFirstPut = false;
          throw new Error('timeout before apply');
        }
        const body = JSON.parse(String(init.body));
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop.windows = body.windows; serverDesktop.active_window_id = body.active_window_id;
        serverRevision = tok(nextRevision++);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    await P.pagesPin(storage, 'mailbox:inbox');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false); // timeout; inflight open+pin
    expect(desktopHasAmbiguousDelta()).toBe(false);
    // Tapping the already-open page records a newer open while the base revision is unchanged.
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    await flushDesktopDeltaWrites();
    const win = (serverDesktop.windows as any[]).find((w) => w.window_id === 'mailbox:inbox');
    expect(win).toBeTruthy();
    expect(win?.app_context?.pinned).toBe(true);
    expect((await P.pagesView(storage)).rows.find((r) => r.address === 'mailbox:inbox')?.pinned).toBe(true);
  });

  test('unchanged-base retry keeps geometry of an unconfirmed open dragged before a repeated open', async () => {
    const key = 'choir_sk_test-retry-open-drag';
    bindSignedIn(key, 'comp-retry-open-drag');
    const { storage } = memStorage();
    let serverRevision = tok(1);
    let nextRevision = 2;
    let loseFirstPut = true;
    const serverDesktop: Record<string, any> = desktop({ owner_id: 'u-retry-open-drag' });
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (loseFirstPut) {
          loseFirstPut = false;
          throw new Error('timeout before apply');
        }
        const body = JSON.parse(String(init.body));
        if (body.expected_revision !== serverRevision) return new Response('{}', { status: 409 });
        serverDesktop.windows = body.windows; serverDesktop.active_window_id = body.active_window_id;
        serverRevision = tok(nextRevision++);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    const s = desktopSession(storage);
    const commitT = s.commit as (st: Awaited<ReturnType<typeof s.restore>>, v: Viewport, o?: { appliedToken?: number }) => Promise<boolean>;
    const boot = await s.restore(DESK, false);
    await commitT(boot, DESK, { appliedToken: 1 });
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    const dragged = moveWindow(openWindow(boot, 'mailbox:inbox', DESK), 'mailbox:inbox', 60, 30, DESK);
    const target = dragged.frames.find((f) => f.address === 'mailbox:inbox')!;
    await commitT(dragged, DESK, { appliedToken: 1 });
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false); // timeout; inflight open+drag
    expect(desktopHasAmbiguousDelta()).toBe(false);
    await P.pagesOpen(storage, 'mailbox:inbox', 'Mail');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(true);
    await flushDesktopDeltaWrites();
    const win = (serverDesktop.windows as any[]).find((w) => w.window_id === 'mailbox:inbox');
    expect(win).toBeTruthy();
    expect(win?.app_context?.has_geometry).toBe(true);
    expect(win?.geometry).toMatchObject({ x: target.x, y: target.y, width: target.w, height: target.h });
  });

  test('reopening a pinned page after its close was quarantined held keeps the server pin removed', async () => {
    const key = 'choir_sk_test-held-close-reopen-pin';
    bindSignedIn(key, 'comp-held-close-reopen-pin');
    const { storage, files } = memStorage();
    let serverRevision = tok(1);
    let nextRevision = 2;
    const textures = exactWin('textures:', { x: 30, y: 30, width: 500, height: 400 }, 3);
    const pinned = { ...textures, app_context: { ...textures.app_context, pinned: true } };
    const serverDesktop: Record<string, any> = desktop({
      owner_id: 'u-held-close-reopen-pin',
      windows: [...desktop({ owner_id: 'x' }).windows, pinned],
    });
    let rejectClose413 = true;
    globalThis.fetch = (async (u: string, init?: RequestInit) => {
      if (!String(u).endsWith(DESKTOP_STATE_PATH)) return new Response('{}', { status: 404 });
      if (init?.method === 'PUT') {
        if (rejectClose413) return new Response('{}', { status: 413 });
        const body = JSON.parse(String(init.body));
        serverDesktop.windows = body.windows; serverDesktop.active_window_id = body.active_window_id;
        serverRevision = tok(nextRevision++);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }) as never;
    await P.syncPagesFromServer(storage, { allowWebProbe: false, force: true });
    await P.pagesClose(storage, 'textures:');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    expect((await P.syncPagesToServer(storage, { allowWebProbe: false })).ok).toBe(false);
    rejectClose413 = false;
    expect(desktopHasAmbiguousDelta()).toBe(true);
    expect(files.has(DESK_SYNC_HELD_FILE)).toBe(true);
    await P.pagesOpen(storage, 'textures:', 'Textures');
    await P.flushPages();
    await flushDesktopDeltaWrites();
    await P.syncPagesToServer(storage, { allowWebProbe: false });
    const win = serverDesktop.windows.find((w: any) => w.window_id === 'textures:');
    expect(win).toBeTruthy();
    expect(win?.app_context?.pinned).toBe(false);
    expect((await P.pagesView(storage)).rows.find((r) => r.address === 'textures:')?.pinned).toBe(false);
  });
});
