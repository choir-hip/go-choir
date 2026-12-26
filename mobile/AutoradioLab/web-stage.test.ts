// Failures: lost open set/focus or geometry on reload, stale writes after sign-out,
// unsafe cue reuse across segments, compact/paused playback retaining a visual.
import { afterEach, beforeEach, expect, test } from 'bun:test';
import { createHash } from 'node:crypto';
import { nextGeneration, resetSeam } from './api.ts';
import { flushDesktopDeltaWrites, resetDesktopSyncForTest } from './desktop-sync.ts';
import { desktopSession, directVisual } from './web-stage.ts';
import { DESK_FRAMES_FILE, loadDesktop, type Viewport } from './desk-layout.ts';
import * as P from './pages.ts';
import { emptyDeskStage, openWindow, focusWindow, moveWindow, resizeWindow, closeWindow } from './desk-stage.ts';

beforeEach(() => {
  resetSeam();
  resetDesktopSyncForTest();
});

afterEach(() => {
  resetSeam();
  resetDesktopSyncForTest();
});

const view = {width:1440,height:900};
test('restore the last committed desktop, clamp, then fence old writers', async () => {
  let data: Uint8Array | undefined;
  const storage = {fs:{
    atomicWriteFile: async (_:string, bytes:Uint8Array) => { data = bytes; },
    readFile: async () => data,
    rm: async () => { data = undefined; },
  }} as never;
  const session = desktopSession(storage);
  let state = openWindow(emptyDeskStage(),'radio:',view);
  state = openWindow(state,'pub:/pub/texture/t',view);
  state = focusWindow(state,'radio:');
  state = moveWindow(state,'radio:',100,30,view);
  state = resizeWindow(state,'radio:',40,30,view);
  await session.commit(state,view);
  const restored = await desktopSession(storage).restore(view);
  expect(restored.focus).toBe('radio:');
  expect(restored.frames).toEqual([...state.frames].sort((a,b)=>a.z-b.z));
  expect((await session.restore({width:850,height:600})).frames.every(f=>f.x+f.w<=850)).toBe(true);
  await session.commit(closeWindow(state,'pub:/pub/texture/t'),view);
  expect((await session.restore(view)).frames).toHaveLength(1);
  nextGeneration();
  expect(await session.commit(state,view)).toBe(false);
  expect((await session.restore(view)).frames).toHaveLength(0);
});
test('only current, playing widescreen visuals survive', () => {
  const facts = {segmentId:'a',kind:'page',airRoute:'/pub/texture/a',playing:true,sentence:2,timeMs:450};
  const cue = {segmentId:'a',route:'/pub/texture/b',atMs:450,sentence:2};
  expect(directVisual(facts,840)?.route).toBe(facts.airRoute);
  expect(directVisual({...facts,kind:'story'},840)?.route).toBe(facts.airRoute);
  expect(directVisual(facts,840,[cue])?.route).toBe(cue.route);
  expect(directVisual({...facts,timeMs:449},840,[cue])?.route).toBe(facts.airRoute);
  expect(directVisual({...facts,segmentId:'b'},840,[cue])?.route).toBe(facts.airRoute);
  for (const kind of ['clip','take','interlude']) expect(directVisual({...facts,kind},840)).toBeNull();
  expect(directVisual(facts,839)).toBeNull();
  expect(directVisual({...facts,playing:false},840,[cue])).toBeNull();
});

test('retired writes cannot remove a newer account snapshot', async () => {
  let release!: () => void;
  let started!: () => void;
  const blocked = new Promise<void>(resolve => {release=resolve;});
  const writing = new Promise<void>(resolve => {started=resolve;});
  let data: Uint8Array | undefined;
  const storage = {fs:{
    atomicWriteFile: async (_:string, bytes:Uint8Array) => { started(); await blocked; data=bytes; },
    readFile: async () => data,
    rm: async () => { data=undefined; },
  }} as never;
  const old = desktopSession(storage);
  const inFlight = old.commit(openWindow(emptyDeskStage(),'pub:/pub/texture/old',view),view);
  await writing;
  const queued = old.commit(openWindow(emptyDeskStage(),'pub:/pub/texture/queued',view),view);
  nextGeneration();
  const current=desktopSession(storage);
  const saved=current.commit(openWindow(emptyDeskStage(),'radio:',view),view);
  release();
  expect(await Promise.all([inFlight,queued,saved])).toEqual([false,false,true]);
  expect((await current.restore(view)).frames.map(f=>f.address)).toEqual(['radio:']);
});

test('scene clocks use each scene fps, seek backwards and stop at its last frame', async()=>{
  const {sceneClock}=await import('./web-stage.ts');
  const scenes=[{id:'a',scene:{fps:24,duration_frames:30}},{id:'b',scene:{fps:10,duration_frames:100}}];
  expect(sceneClock(scenes,2)).toBe('fr:a=29;fr:b=20');
  expect(sceneClock(scenes,0.5)).toBe('fr:a=12;fr:b=5');
});

const sha256Hex = (s: string): string => createHash('sha256').update(s).digest('hex');
function memFiles() {
  const files = new Map<string, Uint8Array>();
  const storage = {
    fs: {
      readFile: async (p: string) => { const b = files.get(p); if (!b) throw new DOMException('File does not exist', 'NotFoundError'); return b.slice().buffer; },
      atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d.slice()); },
      rm: async (p: string) => { files.delete(p); },
      stat: async (p: string) => { const b = files.get(p); if (!b) throw new DOMException('File does not exist', 'NotFoundError'); return { size: b.byteLength, modifiedMs: 0 }; },
    },
  } as never;
  return { files, storage };
}
const exactWindow = (address: string, geom: { x: number; y: number; width: number; height: number }, z: number) => ({
  window_id: address,
  app_id: address.split(':')[0] || 'unknown',
  title: address,
  geometry: geom,
  mode: 'normal',
  z_index: z,
  app_context: { exact_v: 1, address, opener: address === 'radio:' ? '' : 'radio:', pinned: false, has_geometry: true },
});

test('R9-2B cold 503 tagged cache close+commit persists durable delta, does not resurrect offline, and recovery pushes deletion', async () => {
  const DELTA_FILE = 'app:/data/desk-sync-delta.json';
  const host = globalThis as { choirWeb?: unknown };
  const prevWeb = host.choirWeb;
  host.choirWeb = { href: () => 'https://choir.news/', replace: () => {}, push: () => {}, base: () => '/', onPop: () => {} };
  const ownerA = `web-cookie:${sha256Hex('user:alice')}`;
  const { storage, files } = memFiles();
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
  const token = (n: number) => `sha256:${n.toString(16).padStart(64, '0')}`;
  let authStatus = 503;
  let online = false;
  let serverRevision = token(2);
  let serverDesktop = {
    owner_id: 'alice', desktop_id: 'primary', active_window_id: 'radio:',
    windows: [
      exactWindow('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1),
      exactWindow('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2),
      exactWindow('pub:/pub/texture/background', { x: 140, y: 90, width: 520, height: 420 }, 3),
    ],
  };
  globalThis.fetch = (async (u: string, init?: RequestInit) => {
    const path = new URL(String(u)).pathname;
    if (path === '/auth/session') {
      if (authStatus !== 200) return new Response('{"error":"down"}', { status: authStatus });
      return new Response(JSON.stringify({ authenticated: true, user: { id: 'alice', email: 'alice@example.com' } }), { status: 200 });
    }
    if (path === '/api/compute/status') {
      if (!online) return new Response('{"error":"down"}', { status: 503 });
      return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-r9-b2', current: true }] }), { status: 200 });
    }
    if (path === '/api/desktop/state') {
      if (!online) return new Response('{"error":"down"}', { status: 503 });
      if (init?.method === 'PUT') {
        const body = JSON.parse(String(init.body));
        if (body.expected_revision !== serverRevision) {
          return new Response('{"error":"desktop state changed; refetch and retry"}', { status: 409 });
        }
        serverDesktop = { ...serverDesktop, windows: body.windows, active_window_id: body.active_window_id };
        serverRevision = token(parseInt(serverRevision.slice(-1), 16) + 1);
        return new Response(JSON.stringify({ ok: true, revision: serverRevision }), { status: 200 });
      }
      return new Response(JSON.stringify({ ...serverDesktop, revision: serverRevision }), { status: 200 });
    }
    return new Response('{}', { status: 404 });
  }) as never;

  try {
    // Cold offline boot: /auth/session 503, tagged local cache visible.
    P.forget();
    await P.pagesView(storage);
    const session = desktopSession(storage);
    const boot = await session.restore(view, true);
    expect(boot.frames.map((f) => f.address)).toEqual(expect.arrayContaining(['pub:/pub/texture/background', 'radio:']));
    await session.commit(boot, view, { appliedToken: 1 });

    // Close the nonfocused window externally and commit the surviving stage.
    await P.pagesClose(storage, 'pub:/pub/texture/background');
    const keep = boot.frames.filter((f) => f.address !== 'pub:/pub/texture/background');
    const closed = { ...boot, frames: keep, floatFrames: keep, focus: 'radio:' };
    expect(await session.commit(closed, view, { appliedToken: 1 })).toBe(true);
    await flushDesktopDeltaWrites();

    const delta = JSON.parse(new TextDecoder().decode(files.get(DELTA_FILE)!));
    expect(delta.ownerDigest).toBe(ownerA);
    expect(delta.closed).toContain('pub:/pub/texture/background');
    const cached = await loadDesktop(storage, view);
    expect(cached.frames.some((f) => f.address === 'pub:/pub/texture/background')).toBe(false);
    expect(cached.frames.some((f) => f.address === 'paper:front')).toBe(true);

    // Cold offline reload: no resurrection.
    P.forget();
    resetDesktopSyncForTest();
    resetSeam();
    const reloadPages = await P.pagesView(storage);
    expect(reloadPages.rows.map((r) => r.address)).not.toContain('pub:/pub/texture/background');
    const reloadStage = await desktopSession(storage).restore(view, true);
    expect(reloadStage.frames.some((f) => f.address === 'pub:/pub/texture/background')).toBe(false);
    expect(reloadStage.frames.some((f) => f.address === 'paper:front')).toBe(true);

    // Recovery online: session alice, pull+push removes the closed window on the server.
    authStatus = 200;
    online = true;
    const pulled = await P.syncPagesFromServer(storage, { allowWebProbe: true, force: true });
    expect(pulled.ok).toBe(true);
    await P.syncPagesToServer(storage, { allowWebProbe: true });
    expect(serverDesktop.windows.some((w) => w.window_id === 'pub:/pub/texture/background')).toBe(false);
    expect(serverDesktop.windows.some((w) => w.window_id === 'paper:front')).toBe(true);
    expect((await P.pagesView(storage)).rows.map((r) => r.address)).not.toContain('pub:/pub/texture/background');
  } finally {
    host.choirWeb = prevWeb;
  }
});

test('R9-3B older restore resuming last cannot clobber newer owner digest, baseline, or commit', async () => {
  const ownerA = `web-cookie:${sha256Hex('user:r9-restore-a')}`;
  const ownerB = `web-cookie:${sha256Hex('user:r9-restore-b')}`;
  const { storage, files } = memFiles();
  const savedDesk = (ownerDigest: string, radioX: number) => new TextEncoder().encode(JSON.stringify({
    ownerDigest,
    frames: [
      { address: 'radio:', x: radioX, y: 12, w: 500, h: 400, z: 0 },
      { address: 'paper:front', x: 100, y: 80, w: 600, h: 460, z: 1 },
    ],
    focus: 'radio:',
  }));
  files.set(DESK_FRAMES_FILE, savedDesk(ownerA, 12));
  let holdRead = true;
  let releaseRead!: () => void;
  let readStarted!: () => void;
  const gate = new Promise<void>((r) => { releaseRead = r; });
  const started = new Promise<void>((r) => { readStarted = r; });
  const wrappedStorage = {
    fs: {
      readFile: async (p: string) => {
        if (p === DESK_FRAMES_FILE && holdRead) {
          holdRead = false;
          readStarted();
          await gate;
        }
        return (storage as any).fs.readFile(p);
      },
      atomicWriteFile: (storage as any).fs.atomicWriteFile,
      rm: (storage as any).fs.rm,
      stat: (storage as any).fs.stat,
    },
  } as never;
  const session = desktopSession(wrappedStorage);
  const olderPromise = session.restore(view, false);
  await started;
  // A newer restore lands with owner B while the older restore is parked on the local cache read.
  files.set(DESK_FRAMES_FILE, savedDesk(ownerB, 212));
  const newer = await session.restore(view, false);
  expect(newer.frames.find((f) => f.address === 'radio:')?.x).toBe(212);
  releaseRead();
  const older = await olderPromise;
  // Older restore resumes last but is superseded: it returns empty and does not overwrite owner/baseline/commit state.
  expect(older.frames).toEqual([]);
  expect((await session.commit(newer, view, { appliedToken: 1 }))).toBe(true);
  const moved = newer.frames.map((f) => (f.address === 'radio:' ? { ...f, x: 242 } : f));
  expect(await session.commit({ ...newer, frames: moved, floatFrames: moved }, view, { appliedToken: 1 })).toBe(true);
  await flushDesktopDeltaWrites();
  const delta = JSON.parse(new TextDecoder().decode(files.get('app:/data/desk-sync-delta.json')!));
  expect(delta.ownerDigest).toBe(ownerB);
  const radioOp = delta.frameOps.find(([addr]: [string, any]) => addr === 'radio:');
  expect(radioOp).toBeTruthy();
  expect(radioOp[1].x).toBe(242);
});
