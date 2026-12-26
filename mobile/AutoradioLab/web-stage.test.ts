// Failures: lost open set/focus or geometry on reload, stale writes after sign-out,
// unsafe cue reuse across segments, compact/paused playback retaining a visual.
import { afterEach, beforeEach, expect, test } from 'bun:test';
import { nextGeneration, resetSeam } from './api.ts';
import { resetDesktopSyncForTest } from './desktop-sync.ts';
import { desktopSession, directVisual } from './web-stage.ts';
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
