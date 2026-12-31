import { episodeMedia } from './shows.ts';
import type { PodcastClip } from '../AutoradioLab/clip-record.ts';
import { playableClip } from './playable-clip.ts';
export { playableClip } from './playable-clip.ts';
import { createClipLocator, type ClipLocation } from '../AutoradioLab/clip-locator.ts';
import { publicationRoute } from './publication-route.ts';
import {
  chunkSpeechSentences,
  estimateSpeechSeconds,
  resolveSpokenArticle,
} from './story-speech.ts';
import { briefings, renderSample } from './briefing.ts';

type Locate = (clip: PodcastClip, signal: AbortSignal) => Promise<ClipLocation>;
type Brief = typeof briefings.render;
export type ResolveSpeech = (
  route: string,
  articleRevision: number,
  title: string,
  dek: string,
  signal: AbortSignal,
) => Promise<string>;

export type Cut = {
  key: string;
  url: string;
  seconds: number;
  reason: string;
  chunkIndex: number;
  chunkCount: number;
  baseSeconds: number;
  totalSeconds: number;
  chunkStarts: number[];
};

type ChunkEntry = { url: string; seconds: number };
type ChunkWaiter = { resolve: (entry: ChunkEntry) => void; reject: (err: unknown) => void };
type SpeechSession = {
  id: string;
  voice: string;
  controller: AbortController;
  chunks: string[];
  estSeconds: number[];
  ready: Map<number, ChunkEntry>;
  urls: string[];
  errors: Map<number, unknown>;
  waiters: Map<number, ChunkWaiter[]>;
  maxRequested: number;
  priorityIndex: number;
  pumpRunning: boolean;
  initPromise?: Promise<void>;
};

const LOOKAHEAD_CHUNKS = 2;

function raceSignal<T>(promise: Promise<T>, signal: AbortSignal): Promise<T> {
  if (signal.aborted) return Promise.reject(new Error('Selection changed.'));
  return new Promise<T>((resolve, reject) => {
    const onAbort = () => reject(new Error('Selection changed.'));
    signal.addEventListener('abort', onAbort, { once: true });
    promise.then(
      (value) => {
        signal.removeEventListener('abort', onAbort);
        resolve(value);
      },
      (err) => {
        signal.removeEventListener('abort', onAbort);
        reject(err);
      },
    );
  });
}

const defaultResolveSpeech: ResolveSpeech = async (route, articleRevision, title, dek, signal) => {
  const result = await resolveSpokenArticle(route, articleRevision, title, dek, undefined, undefined, signal);
  return result.text;
};

// The selected row owns the only cut. The queue itself holds no media bytes.
export function createCutSource(
  locate: Locate,
  brief: Brief = briefings.render,
  resolveSpeech: ResolveSpeech = defaultResolveSpeech,
) {
  let active: AbortController | undefined;
  let url = '';
  let speechSession: SpeechSession | undefined;

  function disposeSpeechSession() {
    const old = speechSession;
    speechSession = undefined;
    if (!old) return;
    old.controller.abort();
    for (const u of old.urls) {
      URL.revokeObjectURL(u);
    }
    old.urls.length = 0;
    old.ready.clear();
    const err = new Error('Selection changed.');
    for (const list of old.waiters.values()) {
      for (const w of list) w.reject(err);
    }
    old.waiters.clear();
  }

  function dispose() {
    active?.abort();
    active = undefined;
    if (url) URL.revokeObjectURL(url);
    url = '';
    disposeSpeechSession();
  }

  function nextIndexToSynth(session: SpeechSession): number {
    if (
      session.priorityIndex >= 0 &&
      session.priorityIndex < session.chunks.length &&
      !session.ready.has(session.priorityIndex) &&
      !session.errors.has(session.priorityIndex)
    ) {
      return session.priorityIndex;
    }
    const maxWanted = Math.min(session.chunks.length - 1, session.maxRequested + LOOKAHEAD_CHUNKS);
    for (let i = 0; i <= maxWanted; i++) {
      if (!session.ready.has(i) && !session.errors.has(i)) return i;
    }
    return -1;
  }

  function pumpSession(session: SpeechSession): void {
    if (session.pumpRunning || session.controller.signal.aborted || speechSession !== session) return;
    session.pumpRunning = true;
    const run = async () => {
      try {
        while (!session.controller.signal.aborted && speechSession === session) {
          const idx = nextIndexToSynth(session);
          if (idx < 0) break;
          if (session.priorityIndex === idx) session.priorityIndex = -1;
          try {
            const bytes = await brief(session.chunks[idx], session.controller.signal, session.voice);
            if (session.controller.signal.aborted || speechSession !== session) return;
            const blobUrl = URL.createObjectURL(new Blob([bytes], { type: 'audio/wav' }));
            const seconds = Math.max(0, (bytes.length - 44) / 48000);
            const entry: ChunkEntry = { url: blobUrl, seconds };
            session.urls.push(blobUrl);
            session.ready.set(idx, entry);
            const waiters = session.waiters.get(idx);
            if (waiters) {
              session.waiters.delete(idx);
              for (const w of waiters) w.resolve(entry);
            }
          } catch (err) {
            if (session.controller.signal.aborted || speechSession !== session) return;
            session.errors.set(idx, err);
            const waiters = session.waiters.get(idx);
            if (waiters) {
              session.waiters.delete(idx);
              for (const w of waiters) w.reject(err);
            }
          }
        }
      } finally {
        session.pumpRunning = false;
        if (!session.controller.signal.aborted && speechSession === session && nextIndexToSynth(session) >= 0) {
          pumpSession(session);
        }
      }
    };
    void run();
  }

  function waitForChunk(session: SpeechSession, idx: number): Promise<ChunkEntry> {
    const existing = session.ready.get(idx);
    if (existing) return Promise.resolve(existing);
    if (session.errors.has(idx)) return Promise.reject(session.errors.get(idx));
    return new Promise<ChunkEntry>((resolve, reject) => {
      const list = session.waiters.get(idx);
      if (list) list.push({ resolve, reject });
      else session.waiters.set(idx, [{ resolve, reject }]);
    });
  }

  function buildChunkCut(key: string, session: SpeechSession, idx: number, entry: ChunkEntry): Cut {
    const chunkStarts: number[] = [];
    let acc = 0;
    for (let i = 0; i < session.chunks.length; i++) {
      chunkStarts.push(acc);
      acc += session.ready.get(i)?.seconds ?? session.estSeconds[i] ?? 0;
    }
    const baseSeconds = chunkStarts[idx] ?? 0;
    return {
      key,
      url: entry.url,
      seconds: entry.seconds,
      reason: '',
      chunkIndex: idx,
      chunkCount: session.chunks.length,
      baseSeconds,
      totalSeconds: acc,
      chunkStarts,
    };
  }

  async function read(
    record: string,
    key: string,
    words = '',
    voice = 'heart',
    route = '',
    articleRevision = 0,
    chunkIndex = 0,
    title = '',
    dek = '',
  ): Promise<Cut> {
    const refused = (reason: string): Cut => ({
      key,
      url: '',
      seconds: 0,
      reason,
      chunkIndex: 0,
      chunkCount: 1,
      baseSeconds: 0,
      totalSeconds: 0,
      chunkStarts: [0],
    });
    const enclosure = episodeMedia(record);
    if (enclosure) {
      dispose();
      return {
        key,
        url: enclosure,
        seconds: 0,
        reason: '',
        chunkIndex: 0,
        chunkCount: 1,
        baseSeconds: 0,
        totalSeconds: 0,
        chunkStarts: [0],
      };
    }

    const fallbackText = words.trim() || [title.trim(), dek.trim()].filter(Boolean).join('. ');
    if (!record && (fallbackText || (route && publicationRoute.test(route)))) {
      const sessionId = `${key}|${voice}|${route}|${articleRevision}|${fallbackText}`;
      const requested = Number.isSafeInteger(chunkIndex) && chunkIndex >= 0 ? chunkIndex : 0;
      const canReuse =
        speechSession !== undefined &&
        speechSession.id === sessionId &&
        !(requested === 0 && speechSession.ready.size === 0 && speechSession.errors.size > 0);

      let session: SpeechSession;
      let owner: AbortController;
      if (canReuse) {
        session = speechSession!;
        owner = session.controller;
      } else {
        dispose();
        owner = active = new AbortController();
        session = {
          id: sessionId,
          voice,
          controller: owner,
          chunks: [],
          estSeconds: [],
          ready: new Map(),
          urls: [],
          errors: new Map(),
          waiters: new Map(),
          maxRequested: requested,
          priorityIndex: requested,
          pumpRunning: false,
        };
        speechSession = session;

        const hasValidRoute = Boolean(route && publicationRoute.test(route));
        if (!hasValidRoute) {
          session.chunks = chunkSpeechSentences(fallbackText);
          session.estSeconds = session.chunks.map(estimateSpeechSeconds);
        } else {
          const fallbackTitle = title.trim() || fallbackText;
          const fallbackDek = dek.trim();
          session.initPromise = (async () => {
            let fullText = fallbackText;
            try {
              const resolved = await raceSignal(
                resolveSpeech(
                  route,
                  articleRevision,
                  fallbackTitle,
                  fallbackDek,
                  owner.signal,
                ),
                owner.signal,
              );
              if (resolved && resolved.trim()) fullText = resolved;
            } catch {
              fullText = fallbackText;
            }
            if (owner.signal.aborted || speechSession !== session) return;
            const split = chunkSpeechSentences(fullText);
            session.chunks = split.length > 0 ? split : chunkSpeechSentences(fallbackText);
            session.estSeconds = session.chunks.map(estimateSpeechSeconds);
          })();
        }
      }

      if (session.initPromise) {
        await session.initPromise;
        if (owner !== active || speechSession !== session) return refused('Selection changed.');
      }

      if (session.chunks.length === 0) {
        if (speechSession === session) disposeSpeechSession();
        return refused('Could not read this summary.');
      }

      const idx = Math.max(0, Math.min(requested, session.chunks.length - 1));
      session.maxRequested = Math.max(session.maxRequested, idx);
      if (!session.ready.has(idx)) {
        session.errors.delete(idx);
        session.priorityIndex = idx;
      }

      const waitP = waitForChunk(session, idx);
      pumpSession(session);
      try {
        const entry = await waitP;
        if (owner !== active || speechSession !== session) return refused('Selection changed.');
        return buildChunkCut(key, session, idx, entry);
      } catch {
        const superseded = owner !== active || speechSession !== session;
        if (!superseded && session.ready.size === 0) disposeSpeechSession();
        return refused(superseded ? 'Selection changed.' : 'Could not read this summary.');
      }
    }

    dispose();
    const clip = playableClip(record);
    if (!clip) return refused('No verifiable excerpt.');
    const owner = (active = new AbortController());
    try {
      const result = await locate(clip, owner.signal);
      if (owner !== active) return refused('Selection changed.');
      if ('refused' in result) return refused('Could not verify this excerpt.');
      const cut = result.located;
      url = URL.createObjectURL(new Blob([new Uint8Array(cut.bytes)], { type: cut.mime }));
      return {
        key,
        url,
        seconds: cut.seconds,
        reason: '',
        chunkIndex: 0,
        chunkCount: 1,
        baseSeconds: 0,
        totalSeconds: cut.seconds,
        chunkStarts: [0],
      };
    } catch {
      return refused(owner !== active ? 'Selection changed.' : 'Could not load this excerpt.');
    }
  }
  return { read, dispose };
}

const locator = createClipLocator();
// Sample playback has a separate URL lease. Pausing a story must retain its exact position.
export const samples = createCutSource((clip, signal) => locator.locate(clip, signal), renderSample);
const selected = createCutSource((clip, signal) => locator.locate(clip, signal));
if (typeof window !== 'undefined') {
  window.addEventListener('pagehide', (event) => {
    if (!event.persisted) {
      samples.dispose();
      selected.dispose();
      briefings.dispose();
    }
  });
}
export const readCut = selected.read;
export const disposeCut = selected.dispose;
