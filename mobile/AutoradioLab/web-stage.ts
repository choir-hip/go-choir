import type { Storage } from './app.contract.d.ts';
import { accountGeneration, sealingBlocked } from './api.ts';
import {
  DESK_BREAKPOINT,
  currentDeskWipeEpoch,
  loadDesktop,
  parseDeskURL,
  saveDeskFrames,
  saveDesktopCache,
  validatedFrames,
  type Viewport,
} from './desk-layout.ts';
import { emptyDeskStage, type DeskStageState } from './desk-stage.ts';
import {
  cachedRemoteDesktop,
  confirmVerifiedLocalOwner,
  ensurePagesOpenSet,
  flushDesktopDeltaWrites,
  hydratePersistedDelta,
  noteLocalOwnerDigest,
  noteWebStageChanged,
  overlayPendingDelta,
  overlayPendingFramesOnLocal,
  pullDesktopState,
  readAuthIdentity,
  seedDirectBaseline,
  sessionOwnerDigest,
  verifiedOwnerDigest,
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
  let loadedOwnerDigest = '';
  let restoreSeq = 0;
  let appliedRestoreSeq = 0;
  const claimRestore = (seq: number): boolean => {
    if (!current() || seq <= appliedRestoreSeq) return false;
    appliedRestoreSeq = seq;
    return true;
  };
  return {
    async restore(viewport: Viewport, allowWebProbe = false): Promise<DeskStageState> {
      await pending;
      if (!current()) return emptyDeskStage();
      const seq = ++restoreSeq;
      // Always prefer the cached remote snapshot overlaid with pending delta (B4, B5).
      const cached = cachedRemoteDesktop();
      if (cached && cached.remote.hasExact) {
        await hydratePersistedDelta(storage, cached.digest, generation, { removeMismatch: allowWebProbe });
        if (!current()) return emptyDeskStage();
        // Re-read after the await: a newer snapshot commit may have replaced or invalidated the captured one.
        const latest = cachedRemoteDesktop();
        if (latest && latest.remote.hasExact) {
          if (!claimRestore(seq)) return emptyDeskStage();
          const overlaid = overlayPendingDelta(latest.remote, latest.digest);
          const stage = remoteToStage(overlaid, viewport);
          loadedOwnerDigest = latest.digest;
          ensurePagesOpenSet(latest.digest, stage.frames.map((f) => f.address));
          seedDirectBaseline(stage, latest.digest);
          return stage;
        }
        // Invalidated during hydration: fall through instead of returning the stale captured snapshot.
      }
      const auth = await readAuthIdentity({ allowWebProbe });
      if (!current()) return emptyDeskStage();
      if (auth.kind === 'signedIn') {
        if (allowWebProbe) await pullDesktopState(storage, { allowWebProbe });
        if (!current()) return emptyDeskStage();
        // Apply only the committed snapshot revision, never a stale pull from an older caller.
        const latest = cachedRemoteDesktop();
        if (latest && latest.remote.hasExact) {
          if (!claimRestore(seq)) return emptyDeskStage();
          const overlaid = overlayPendingDelta(latest.remote, latest.digest);
          const stage = remoteToStage(overlaid, viewport);
          loadedOwnerDigest = latest.digest;
          ensurePagesOpenSet(latest.digest, overlaid.pages.map((p) => p.address));
          seedDirectBaseline(stage, latest.digest);
          return stage;
        }
        const saved = await loadDesktop(storage, viewport);
        if (!current()) return emptyDeskStage();
        if (saved.ownerDigest === auth.digest) {
          confirmVerifiedLocalOwner(auth.digest);
          await hydratePersistedDelta(storage, auth.digest, generation, { removeMismatch: allowWebProbe });
          if (!current()) return emptyDeskStage();
          if (!claimRestore(seq)) return emptyDeskStage();
          const overlaidLocal = overlayPendingFramesOnLocal(saved, auth.digest, viewport);
          const stage = { ...emptyDeskStage(), ...overlaidLocal, floatFrames: overlaidLocal.frames };
          loadedOwnerDigest = auth.digest;
          ensurePagesOpenSet(auth.digest, stage.frames.map((f) => f.address));
          seedDirectBaseline(stage, auth.digest);
          return stage;
        }
        if (!claimRestore(seq)) return emptyDeskStage();
        loadedOwnerDigest = '';
        seedDirectBaseline(emptyDeskStage(), auth.digest);
        return emptyDeskStage();
      }
      const saved = await loadDesktop(storage, viewport);
      if (!current()) return emptyDeskStage();
      if (saved.ownerDigest !== '') {
        await hydratePersistedDelta(storage, saved.ownerDigest, generation, { removeMismatch: false });
        if (!current()) return emptyDeskStage();
      }
      if (!claimRestore(seq)) return emptyDeskStage();
      loadedOwnerDigest = saved.ownerDigest;
      if (saved.ownerDigest !== '') noteLocalOwnerDigest(saved.ownerDigest);
      const overlaidLocal = saved.ownerDigest !== ''
        ? overlayPendingFramesOnLocal(saved, saved.ownerDigest, viewport)
        : saved;
      const stage = { ...emptyDeskStage(), ...overlaidLocal, floatFrames: overlaidLocal.frames };
      ensurePagesOpenSet(saved.ownerDigest, stage.frames.map((f) => f.address));
      seedDirectBaseline(stage, saved.ownerDigest);
      return stage;
    },
    commit(state: DeskStageState, viewport: Viewport, opts?: { appliedToken?: number }): Promise<boolean> {
      const frames = state.frames.map(frame => ({ ...frame }));
      const floatFrames = state.floatFrames.map(frame => ({ ...frame }));
      const minimized = state.minimized.slice();
      const maxSaved = state.maxSaved.map(frame => ({ ...frame }));
      const { focus, maximized, tiled } = state;
      const size = { ...viewport };
      // Capture provenance digest and wipe epoch synchronously BEFORE queuing onto `pending`.
      const writeEpoch = currentDeskWipeEpoch();
      const sess = sessionOwnerDigest();
      if (loadedOwnerDigest !== '' && sess !== '' && sess !== loadedOwnerDigest) {
        pending = pending.then(() => false, () => false);
        return pending;
      }
      const ownerDigest = verifiedOwnerDigest() || (loadedOwnerDigest !== '' && (sess === '' || sess === loadedOwnerDigest) ? loadedOwnerDigest : '');
      // Record per-window delta synchronously before awaiting disk I/O (avoids the 300 ms deskWrite race).
      const change = current()
        ? noteWebStageChanged(
            storage,
            { frames, floatFrames, focus, tiled, minimized, maximized, maxSaved },
            size,
            generation,
            { appliedToken: opts?.appliedToken, loadedOwnerDigest },
          )
        : { changed: false, passive: false };
      if (ownerDigest !== '' && !change.changed) {
        // Passive commit for an owned cache: keep unclamped remote coordinates intact on disk.
        pending = pending.then(async () => {
          if (!current()) return false;
          await flushDesktopDeltaWrites();
          return current();
        }, () => false);
        return pending;
      }
      pending = pending.then(async () => {
        if (!current() || writeEpoch !== currentDeskWipeEpoch()) return false;
        let saved = false;
        if (ownerDigest !== '') {
          const cached = cachedRemoteDesktop();
          if (cached && cached.digest === ownerDigest && cached.remote.hasExact) {
            const overlaid = overlayPendingDelta(cached.remote, ownerDigest);
            saved = await saveDesktopCache(storage, generation, overlaid.frames, overlaid.focus, overlaid.minimized, overlaid.maximized, overlaid.maxSaved, ownerDigest, writeEpoch);
          } else {
            saved = await saveDeskFrames(storage, frames, size, focus, { minimized, maximized, maxSaved, ownerDigest, expectedWipeEpoch: writeEpoch });
          }
        } else {
          saved = await saveDeskFrames(storage, frames, size, focus, { minimized, maximized, maxSaved, ownerDigest, expectedWipeEpoch: writeEpoch });
        }
        // Commit completes only after the durable owner-tagged delta write lands.
        await flushDesktopDeltaWrites();
        return saved;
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
