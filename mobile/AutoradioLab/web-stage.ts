import type { Storage } from './app.contract.d.ts';
import { accountGeneration, sealingBlocked } from './api.ts';
import { DESK_BREAKPOINT, loadDesktop, parseDeskURL, saveDeskFrames, validatedFrames, type Viewport } from './desk-layout.ts';
import { emptyDeskStage, type DeskStageState } from './desk-stage.ts';
import {
  activeOwnerDigest,
  cachedRemoteDesktop,
  noteWebStageChanged,
  pullDesktopState,
  readAuthIdentity,
} from './desktop-sync.ts';

// Bind once after account settlement. A retired session cannot adopt a new generation.
// Serialize across sessions so a stale write's cleanup precedes the new account's save.
let pending = Promise.resolve(false);
function remoteToStage(remote: NonNullable<ReturnType<typeof cachedRemoteDesktop>>['remote'], viewport: Viewport): DeskStageState {
  const frames = validatedFrames(remote.frames, viewport);
  const present = new Set(frames.map((f) => f.address));
  const minimized = remote.minimized.filter((a) => present.has(a));
  const maximized = remote.maximized !== '' && present.has(remote.maximized) && !minimized.includes(remote.maximized) ? remote.maximized : '';
  const maxSaved = maximized !== '' ? validatedFrames(remote.maxSaved, viewport).filter((f) => f.address === maximized) : [];
  return {
    ...emptyDeskStage(),
    frames,
    floatFrames: frames,
    focus: remote.focus,
    minimized,
    maximized,
    maxSaved,
  };
}
export function desktopSession(storage: Storage | undefined) {
  const generation = accountGeneration();
  const current = () => !sealingBlocked() && generation === accountGeneration();
  return {
    async restore(viewport: Viewport, allowWebProbe = false): Promise<DeskStageState> {
      await pending;
      if (!current()) return emptyDeskStage();
      // Always prefer the cached remote snapshot (updated post-PUT, B5).
      const cached = cachedRemoteDesktop();
      if (cached && cached.remote.hasExact) return remoteToStage(cached.remote, viewport);
      const auth = await readAuthIdentity({ allowWebProbe });
      if (!current()) return emptyDeskStage();
      if (auth.kind === 'signedIn') {
        const pulled = await pullDesktopState(storage, { allowWebProbe });
        if (!current()) return emptyDeskStage();
        if (pulled && pulled.remote.hasExact) return remoteToStage(pulled.remote, viewport);
        const saved = await loadDesktop(storage, viewport);
        if (!current()) return emptyDeskStage();
        return saved.ownerDigest === auth.digest
          ? { ...emptyDeskStage(), ...saved, floatFrames: saved.frames }
          : emptyDeskStage();
      }
      const saved = await loadDesktop(storage, viewport);
      return current() ? { ...emptyDeskStage(), ...saved, floatFrames: saved.frames } : emptyDeskStage();
    },
    commit(state: DeskStageState, viewport: Viewport): Promise<boolean> {
      const frames = state.frames.map(frame => ({ ...frame }));
      const floatFrames = state.floatFrames.map(frame => ({ ...frame }));
      const minimized = state.minimized.slice();
      const maxSaved = state.maxSaved.map(frame => ({ ...frame }));
      const { focus, maximized, tiled } = state;
      const size = { ...viewport };
      pending = pending.then(async () => {
        if (!current()) return false;
        const ownerDigest = activeOwnerDigest();
        const ok = await saveDeskFrames(storage, frames, size, focus, { minimized, maximized, maxSaved, ownerDigest });
        if (ok && current()) {
          noteWebStageChanged(storage, { frames, floatFrames, focus, tiled, minimized, maximized, maxSaved }, generation);
        }
        return ok;
      }).catch(() => false);
      return pending;
    },
  };
}

export type PlaybackFacts = {
  segmentId: string;
  kind: string;
  airRoute: string;
  playing: boolean;
  sentence: number;
  timeMs: number;
};
export type AutoradioVisualCue = {
  segmentId: string;
  route: string;
  atMs: number;
  sentence: number;
};
export type VisualDirector = (facts: PlaybackFacts, width: number, cues?: readonly AutoradioVisualCue[]) =>
  { kind: 'texture'; route: string; segmentId: string; timeMs: number } | null;

// Cues are in script order. Recompute on seek, including backwards, without mutating desktop state.
export const directVisual: VisualDirector = (facts, width, cues = []) => {
  if (!facts.playing || !(width >= DESK_BREAKPOINT) || !facts.segmentId) return null;
  let route = (facts.kind === 'page' || facts.kind === 'story') ? facts.airRoute : '';
  for (const cue of cues) {
    if (cue.segmentId === facts.segmentId && cue.atMs >= 0 && cue.atMs <= facts.timeMs &&
        cue.sentence >= 0 && cue.sentence <= facts.sentence && parseDeskURL(cue.route).kind === 'story') route = cue.route;
  }
  return parseDeskURL(route).kind === 'story'
    ? { kind: 'texture', route, segmentId: facts.segmentId, timeMs: facts.timeMs } : null;
};

/** Feed the reader's StateAt evaluator a separate clock for each declared scene. */
export function sceneClock(blocks: readonly {id:string; scene?:{fps:number; duration_frames:number} | null}[], seconds:number) {
  const at = Number.isFinite(seconds) ? Math.max(seconds,0) : 0;
  return blocks.flatMap(({id,scene}) => scene && scene.fps > 0 && scene.duration_frames > 0 && !/[;=]/.test(id)
    ? ['fr:'+id+'='+Math.min(scene.duration_frames-1,Math.floor(at*scene.fps))] : []).join(';');
}
