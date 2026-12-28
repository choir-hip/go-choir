// Finding a podcast clip again in the file the host serves now (docs/reference/PODCAST-CLIP-FINGERPRINT.md section 2).
// Shared code: the same algorithm as iOS ClipLocator.swift and Android ClipLocator.kt. The browser fetches one ranged window and decodes it
// with Web Audio; a host that does not answer a 206 range with CORS is refused, never played by raw timestamps or as a whole episode.
import {
  FP_FPS, FP_FRAME_LEN, FP_HOP, FP_SAMPLE_RATE, Mp3Container, mp3Batches,
  byteAt, jointRefusal, locate, secondsAtByte, track, unpack, usableFingerprint,
  type ClipContainer, type ClipFingerprintRecord, type Match, type PodcastClip,
} from './clip-fingerprint.ts';

export type { ClipContainer } from './clip-fingerprint.ts';

export type ClipFetchResult = { bytes: Uint8Array; resolvedURL?: string; totalBytes?: number };

export class ClipFetchError extends Error {
  readonly status?: number;
  readonly transient: boolean;
  readonly totalBytes?: number;
  readonly resolvedURL?: string;
  constructor(message: string, status?: number, transient = false, totalBytes?: number, resolvedURL?: string) {
    super(message);
    this.name = 'ClipFetchError';
    this.status = status;
    this.transient = transient;
    this.totalBytes = totalBytes;
    this.resolvedURL = resolvedURL;
  }
}

export interface ClipRangeFetching {
  /** One ranged GET (redirects followed by the transport), streamed. Rejects with ClipFetchError. */
  fetch(url: string, range: { lo: number; hi: number }, deadlineSeconds: number, signal?: AbortSignal): Promise<ClipFetchResult>;
}

export type ClipDecoding = (bytes: Uint8Array, fileExtension: string, signal?: AbortSignal) => Promise<Int16Array>;

export type LocatedClip = {
  bytes: Uint8Array;
  fileExtension: string;
  mime: string;
  seconds: number;
  /** Where the clip starts in the served file minus where it started in the fingerprinted file (an estimate for the log). */
  offsetSeconds: number;
  /** Where the clip ends in the episode the host serves now. */
  clipEndInEpisode: number;
  /** The URL the host finally served after redirects, when known. */
  resolvedURL?: string;
};

export type ClipLocation = { located: LocatedClip } | { refused: string };

export interface ClipLocating {
  locate(clip: PodcastClip, signal?: AbortSignal): Promise<ClipLocation>;
  /** Forget anything kept for this clip (the Web locator holds no files; the deck drops its bytes and object URL). */
  discard(clip: PodcastClip): void;
  /** Sign-out: every temporary the locator holds. */
  wipe(): void;
}

export const MAX_PLAUSIBLE_TOTAL_BYTES = 2 ** 40;
export const MAX_WINDOW_BYTES = 32 << 20;

/** The concrete total in a Content-Range header (a range or a star range, over total); null for a star total, implausible or malformed values. */
export function contentRangeTotal(value: string | null | undefined): number | null {
  if (typeof value !== 'string') return null;
  const header = value.trim();
  const space = header.search(/\s/);
  if (space <= 0 || header.slice(0, space).toLowerCase() !== 'bytes') return null;
  const rest = header.slice(space + 1).trim();
  const slash = rest.split('/');
  if (slash.length !== 2) return null;
  const range = slash[0].trim(), totalText = slash[1].trim();
  if (!/^\d+$/.test(totalText)) return null;
  if (totalText.length > String(MAX_PLAUSIBLE_TOTAL_BYTES).length) return null;
  const total = Number(totalText);
  if (!Number.isSafeInteger(total) || total <= 0 || total > MAX_PLAUSIBLE_TOTAL_BYTES) return null;
  if (range === '*') return total;
  const bounds = range.split('-');
  if (bounds.length !== 2 || !/^\d+$/.test(bounds[0]) || !/^\d+$/.test(bounds[1])) return null;
  if (bounds[0].length > 16 || bounds[1].length > 16) return null;
  const lo = Number(bounds[0]), hi = Number(bounds[1]);
  if (!Number.isSafeInteger(lo) || !Number.isSafeInteger(hi) || hi < lo) return null;
  return total;
}

type FetchOptions = { fetch?: typeof fetch; retryBackoff?: number; sleep?: (ms: number) => Promise<void>; now?: () => number };

/** The browser/other ranged fetcher: one 206 window, a 200 refused unread, a transient 5xx or transport error retried once. */
export function createBrowserFetcher(options: FetchOptions = {}): ClipRangeFetching {
  const getFetch = (): typeof fetch | undefined => options.fetch ?? (typeof globalThis.fetch === 'function' ? globalThis.fetch.bind(globalThis) : undefined);
  const backoff = options.retryBackoff ?? 500;
  const now = options.now ?? (() => Date.now());
  // Exact Web drops setTimeout timers when a data answer settles; a dropped timer would strand the retry promise.
  // The one retry is therefore immediate by default; callers/tests may pass a real sleep.
  const sleep = options.sleep ?? (async (_ms: number) => undefined);
  const attempt = async (url: string, range: { lo: number; hi: number }, signal: AbortSignal): Promise<ClipFetchResult> => {
    const fetchFn = getFetch();
    if (!fetchFn) throw new ClipFetchError('transport(fetch unavailable)', undefined, false);
    const effective = signal;
    const limit = range.hi - range.lo + 1;
    if (!Number.isSafeInteger(limit) || limit < 1 || limit > MAX_WINDOW_BYTES) throw new ClipFetchError('invalid range', undefined, false);
    let res: Response;
    try {
      res = await fetchFn(url, { method: 'GET', headers: { Range: `bytes=${range.lo}-${range.hi}` }, credentials: 'omit', signal: effective } as RequestInit);
    } catch (e) {
      const name = (e as { name?: unknown } | null)?.name;
      if (signal?.aborted || name === 'AbortError' || name === 'TimeoutError') throw new ClipFetchError('deadline', undefined, false);
      throw new ClipFetchError(`transport(${(e as Error)?.message ?? String(e)})`, undefined, true);
    }
    const resolvedURL = res.url && res.url !== '' ? res.url : undefined;
    const header = res.headers?.get?.('content-range') ?? null;
    const totalBytes = res.status === 206 || res.status === 416 ? (contentRangeTotal(header) ?? undefined) : undefined;
    if (res.status !== 206) {
      try { await res.body?.cancel?.(); } catch { /* unread body dropped */ }
      throw new ClipFetchError(`status(${res.status})`, res.status, [502, 503, 504].includes(res.status), totalBytes, resolvedURL);
    }
    const reader = res.body?.getReader();
    if (!reader) throw new ClipFetchError('missing response stream', undefined, false);
    const bytes = new Uint8Array(limit);
    let used = 0;
    try {
      while (used < limit) {
        const {done, value} = await reader.read();
        if (done) break;
        const part = value.subarray(0, limit - used);
        bytes.set(part, used);
        used += part.length;
      }
    } catch (e) {
      if (signal?.aborted) throw new ClipFetchError('deadline', undefined, false);
      throw new ClipFetchError(`transport(${(e as Error)?.message ?? String(e)})`, undefined, true);
    } finally {
      await reader.cancel().catch(() => {});
      reader.releaseLock();
    }
    return { bytes: bytes.subarray(0, used), resolvedURL, totalBytes };
  };
  return {
    async fetch(url, range, deadlineSeconds, signal) {
      const began = now();
      const controller = new AbortController();
      const abort = () => controller.abort();
      const ms = Math.ceil(Math.min(deadlineSeconds, 90) * 1000);
      const deadline = typeof AbortSignal.timeout === 'function' ? AbortSignal.timeout(ms) : undefined;
      const timer = deadline ? undefined : setTimeout(abort, ms);
      deadline?.addEventListener('abort', abort, { once: true });
      signal?.addEventListener('abort', abort, { once: true });
      try {
        for (let retry = 0; ; retry++) {
          if (signal?.aborted || controller.signal.aborted || now() - began >= ms) throw new ClipFetchError('deadline', undefined, false);
          try { return await attempt(url, range, controller.signal); }
          catch (e) {
            const err = e instanceof ClipFetchError ? e : new ClipFetchError(`transport(${(e as Error)?.message ?? String(e)})`, undefined, true);
            if (!err.transient || retry || ms - (now() - began) <= backoff || controller.signal.aborted) throw err;
            await sleep(backoff);
          }
        }
      } finally {
        if (timer !== undefined) clearTimeout(timer);
        deadline?.removeEventListener('abort', abort);
        signal?.removeEventListener('abort', abort);
      }
    },
  };
}

/** Web Audio decode of the fetched MP3 window to 16 kHz mono s16 samples (the same PCM contract as ffmpeg on the worker). */
export function createBrowserDecoder(): ClipDecoding {
  // The shared Exact type environment does not include browser-only Web Audio.
  type OfflineAudioContext = {
    decodeAudioData(data: ArrayBuffer): Promise<{
      numberOfChannels: number; length: number; sampleRate: number;
      getChannelData(channel: number): Float32Array;
    }>;
  };
  return async (bytes, _extension, signal) => {
    const g = globalThis as unknown as {
      OfflineAudioContext?: new (channels: number, length: number, rate: number) => OfflineAudioContext;
      webkitOfflineAudioContext?: new (channels: number, length: number, rate: number) => OfflineAudioContext;
    };
    const Offline = g.OfflineAudioContext ?? g.webkitOfflineAudioContext;
    if (typeof Offline !== 'function') throw new Error('OfflineAudioContext unavailable');
    let ctx: OfflineAudioContext;
    try { ctx = new Offline(1, 1, FP_SAMPLE_RATE); }
    catch { ctx = new Offline(1, 1, 48_000); }
    if (signal?.aborted) throw new Error('cancelled');
    const batches = mp3Batches(bytes);
    const out = new Int16Array(batches[batches.length - 1]?.end ?? 0);
    for (const batch of batches) {
      if (signal?.aborted) throw new Error('cancelled');
      const decoded = await ctx.decodeAudioData(bytes.slice(batch.from, batch.to).buffer);
      const { numberOfChannels: channels, length: n, sampleRate: rate } = decoded;
      if ((channels !== 1 && channels !== 2) || (rate !== 16000 && rate !== 48000)
          || !Number.isSafeInteger(n) || n <= 0 || n > 22 * rate) throw new Error('unsupported decoded audio format');
      const left = decoded.getChannelData(0);
      let mono = left;
      if (channels === 2) {
        const right = decoded.getChannelData(1);
        mono = new Float32Array(n);
        for (let i = 0; i < n; i++) mono[i] = (left[i] + right[i]) * 0.5;
      }
      const pcm = rate === FP_SAMPLE_RATE ? mono : resampleTo16k(mono, rate);
      // Align at the end of the last complete frame. This discards reservoir
      // warmup and keeps the timeline stable across decoder rounding.
      const count = batch.end - batch.start;
      if (pcm.length + 2 * FP_HOP < count) throw new Error('short MP3 decode');
      const offset = Math.max(0, pcm.length - count);
      for (let i = 0; i < Math.min(count, pcm.length); i++)
        out[batch.start + i] = Math.max(-32768, Math.min(32767, Math.round(pcm[offset + i] * 32768)));
    }
    return out;
  };
}

function resampleTo16k(input: Float32Array, rate: number): Float32Array {
  if (rate === FP_SAMPLE_RATE) return input;
  const ratio = rate / FP_SAMPLE_RATE;
  const outLen = Math.max(1, Math.round(input.length / ratio));
  const out = new Float32Array(outLen);
  const half = 6;
  const fc = Math.min(0.49, 7200 / rate);
  const sinc = (x: number): number => (x === 0 ? 1 : Math.sin(Math.PI * x) / (Math.PI * x));
  for (let i = 0; i < outLen; i++) {
    const center = i * ratio;
    let sum = 0, weight = 0;
    const first = Math.floor(center) - half + 1;
    for (let j = first; j <= first + half * 2 - 1; j++) {
      if (j < 0 || j >= input.length) continue;
      const t = center - j;
      if (Math.abs(t) > half) continue;
      const w = 0.5 + 0.5 * Math.cos((Math.PI * t) / half);
      const c = 2 * fc * sinc(2 * fc * t) * w;
      sum += input[j] * c; weight += c;
    }
    out[i] = weight !== 0 ? sum / weight : 0;
  }
  return out;
}

type PassOutcome = { kind: 'located'; located: LocatedClip } | { kind: 'miss'; why: string } | { kind: 'refused'; why: string };
type PassResult = {
  outcome: PassOutcome; bytes: number; fetchMs: number; decodeMs: number; fpMs: number;
  h?: Match; t?: Match; offset: number; resolvedURL?: string; liveTotalBytes?: number;
};

export type ClipLocatorOptions = {
  fetcher?: ClipRangeFetching;
  decoder?: ClipDecoding;
  container?: ClipContainer;
  margin?: number;
  fetchDeadline?: number;
  maxWindowBytes?: number;
  now?: () => number;
  log?: (line: string) => void;
};

export class ClipLocator implements ClipLocating {
  readonly fetcher: ClipRangeFetching;
  readonly decoder: ClipDecoding;
  readonly container: ClipContainer;
  margin: number;
  fetchDeadline: number;
  maxWindowBytes: number;
  log: (line: string) => void;
  private readonly now: () => number;

  constructor(options: ClipLocatorOptions = {}) {
    this.fetcher = options.fetcher ?? createBrowserFetcher();
    this.decoder = options.decoder ?? createBrowserDecoder();
    this.container = options.container ?? Mp3Container;
    this.margin = options.margin ?? 300;
    this.fetchDeadline = options.fetchDeadline ?? 90;
    this.maxWindowBytes = options.maxWindowBytes ?? MAX_WINDOW_BYTES;
    this.now = options.now ?? (() => Date.now());
    this.log = options.log ?? ((line) => { try { console.log(line); } catch { /* no console */ } });
  }

  discard(_clip: PodcastClip): void { /* the Web locator holds no files: the deck drops the cut bytes and its object URL */ }
  wipe(): void { /* nothing on disk in the browser */ }

  private refuse(clip: PodcastClip, why: string, bytes = 0, fetchMs = 0, decodeMs = 0, fpMs = 0, h?: Match, t?: Match, offset = 0, shiftedDelta?: number): ClipLocation {
    const shift = shiftedDelta !== undefined ? ` shifted_delta_bytes=${shiftedDelta}` : '';
    this.log(`AUTORADIO clip locate id=${clip.clipID} bytes=${bytes} fetch_ms=${fetchMs} decode_ms=${decodeMs} fp_ms=${fpMs} head_peak=${f(h?.peak ?? 0)} head_margin=${f(h?.margin ?? 0)} tail_peak=${f(t?.peak ?? 0)} offset_s=${f(offset)}${shift} ok=false why=${why}`);
    return { refused: why };
  }

  async locate(clip: PodcastClip, signal?: AbortSignal): Promise<ClipLocation> {
    const rec = clip.fingerprint;
    if (!rec || !usableFingerprint(rec)) return this.refuse(clip, 'the clip has no usable fingerprint');
    const head = unpack(rec.head), tail = unpack(rec.tail);
    if (!head || !tail) return this.refuse(clip, 'the clip has no usable fingerprint');
    const t0 = this.now();
    const baseFrom = Math.max(0, rec.start - this.margin), baseTo = rec.end + this.margin;
    const lo = byteAt(rec, baseFrom);
    let hi = byteAt(rec, baseTo);
    hi = Math.min(hi, lo + this.maxWindowBytes - 1);
    if (!(hi > lo)) return this.refuse(clip, 'the window is empty');

    let result = await this.runWindow(clip, rec, head, tail, lo, hi, baseFrom, this.fetchDeadline, signal);
    let shiftedDelta: number | undefined;
    if (result.outcome.kind === 'miss' && !signal?.aborted && result.liveTotalBytes !== undefined && result.liveTotalBytes > 0
      && result.liveTotalBytes <= MAX_PLAUSIBLE_TOTAL_BYTES && rec.fileBytes > 0) {
      const delta = result.liveTotalBytes - rec.fileBytes;
      if (Math.abs(delta) >= 65_536) {
        const rawLo2 = byteAt(rec, baseFrom) + delta;
        const rawHi2 = byteAt(rec, baseTo) + delta;
        const lo2 = Math.max(0, rawLo2);
        const maxHi2 = lo2 + this.maxWindowBytes - 1;
        const lastLiveByte = result.liveTotalBytes - 1;
        const hi2 = Math.min(lastLiveByte, Math.min(rawHi2, maxHi2));
        const from2 = Math.max(0, secondsAtByte(rec, lo2));
        const remaining = this.fetchDeadline - (this.now() - t0) / 1000;
        if (Number.isSafeInteger(lo2) && Number.isSafeInteger(hi2) && hi2 > lo2 && (lo2 !== lo || hi2 !== hi) && remaining > 0) {
          shiftedDelta = delta;
          result = await this.runWindow(clip, rec, head, tail, lo2, hi2, from2, remaining, signal);
        }
      }
    }
    const shift = shiftedDelta !== undefined ? ` shifted_delta_bytes=${shiftedDelta}` : '';
    if (result.outcome.kind === 'located') {
      const loc = result.outcome.located;
      this.log(`AUTORADIO clip locate id=${clip.clipID} bytes=${result.bytes} fetch_ms=${result.fetchMs} decode_ms=${result.decodeMs} fp_ms=${result.fpMs} head_peak=${f(result.h?.peak ?? 0)} head_margin=${f(result.h?.margin ?? 0)} tail_peak=${f(result.t?.peak ?? 0)} offset_s=${f(result.offset)}${shift} ok=true why=`);
      return { located: loc };
    }
    return this.refuse(clip, result.outcome.why, result.bytes, result.fetchMs, result.decodeMs, result.fpMs, result.h, result.t, result.offset, shiftedDelta);
  }

  private async runWindow(clip: PodcastClip, rec: ClipFingerprintRecord, head: Uint8Array, tail: Uint8Array,
    lo: number, hi: number, from: number, deadlineSeconds: number, signal?: AbortSignal): Promise<PassResult> {
    const t0 = this.now();
    const ms = (since: number): number => Math.round(this.now() - since);
    const base = (outcome: PassOutcome, o: Partial<PassResult> = {}): PassResult => ({
      outcome, bytes: 0, fetchMs: 0, decodeMs: 0, fpMs: 0, offset: 0, ...o,
    });
    if (signal?.aborted) return base({ kind: 'refused', why: 'cancelled' }, { fetchMs: ms(t0) });
    let fetched: ClipFetchResult;
    try { fetched = await this.fetcher.fetch(clip.audioURL, { lo, hi }, deadlineSeconds, signal); }
    catch (error) {
      const e = error as ClipFetchError;
      const liveTotal = e?.totalBytes, resolvedURL = e?.resolvedURL;
      if (signal?.aborted) return base({ kind: 'refused', why: 'cancelled' }, { fetchMs: ms(t0), resolvedURL, liveTotalBytes: liveTotal });
      const why = `fetch failed (${e?.message ?? String(error)})`;
      const status416 = e?.status === 416;
      const miss = status416 && liveTotal !== undefined && rec.fileBytes > 0 && liveTotal < rec.fileBytes;
      return base({ kind: miss ? 'miss' : 'refused', why }, { fetchMs: ms(t0), resolvedURL, liveTotalBytes: liveTotal });
    }
    const fetchMs = ms(t0);
    const resolvedURL = fetched.resolvedURL;
    const liveTotal = fetched.totalBytes;
    const aligned = this.container.align(fetched.bytes);
    if (!aligned) return base({ kind: 'miss', why: 'no audio frame in the fetched bytes' }, { bytes: fetched.bytes.length, fetchMs, resolvedURL, liveTotalBytes: liveTotal });
    const t1 = this.now();
    let pcm: Int16Array;
    try { pcm = await this.decoder(aligned, this.container.fileExtension, signal); }
    catch (error) {
      if (signal?.aborted) return base({ kind: 'refused', why: 'cancelled' }, { bytes: aligned.length, fetchMs, decodeMs: ms(t1), resolvedURL, liveTotalBytes: liveTotal });
      const message = error instanceof Error ? error.message : String(error);
      return base({ kind: 'refused', why: `decode failed (${message})` }, { bytes: aligned.length, fetchMs, decodeMs: ms(t1), resolvedURL, liveTotalBytes: liveTotal });
    }
    const decodeMs = ms(t1);
    if (signal?.aborted) return base({ kind: 'refused', why: 'cancelled' }, { bytes: aligned.length, fetchMs, decodeMs, resolvedURL, liveTotalBytes: liveTotal });
    const t2 = this.now();
    let bestH: Match | undefined, bestT: Match | undefined, bestPhase = 0;
    let bestRefusal: string | null = 'the window is shorter than the fingerprint';
    let bestScore = -1;
    for (const phase of [0, FP_HOP / 2, FP_HOP / 4, (FP_HOP * 3) / 4]) {
      if (pcm.length <= phase + FP_FRAME_LEN) continue;
      const frames = track(pcm.subarray(phase));
      const ch = locate(head, frames), ct = locate(tail, frames);
      if (!ch || !ct) continue;
      const phaseSec = phase / FP_SAMPLE_RATE;
      const offH = ch.seconds + phaseSec - rec.headAt, offT = ct.seconds + phaseSec - rec.tailAt;
      const ref = jointRefusal(ch, ct, offH, offT);
      const score = Math.min(ch.peak, ct.peak);
      if (ref === null && ch.found && ct.found) { bestH = ch; bestT = ct; bestPhase = phase; bestRefusal = null; break; }
      if (ref === null && (bestRefusal !== null || score > bestScore)) {
        bestScore = score; bestH = ch; bestT = ct; bestPhase = phase; bestRefusal = null;
      } else if (bestRefusal !== null && score > bestScore) {
        bestScore = score; bestH = ch; bestT = ct; bestPhase = phase; bestRefusal = ref;
      }
    }
    const fpMs = ms(t2);
    if (!bestH || !bestT) {
      return base({ kind: 'miss', why: 'the window is shorter than the fingerprint' }, { bytes: aligned.length, fetchMs, decodeMs, fpMs, resolvedURL, liveTotalBytes: liveTotal });
    }
    const phaseSec = bestPhase / FP_SAMPLE_RATE;
    const offHead = bestH.seconds + phaseSec - rec.headAt;
    const est = from + offHead;
    const fail = (why: string, retryable: boolean): PassResult => base({ kind: retryable ? 'miss' : 'refused', why },
      { bytes: aligned.length, fetchMs, decodeMs, fpMs, h: bestH, t: bestT, offset: est, resolvedURL, liveTotalBytes: liveTotal });
    if (bestRefusal !== null) {
      const retryable = bestRefusal === 'the head of the clip is not in the window' || bestRefusal === 'the tail of the clip is not in the window';
      return fail(bestRefusal, retryable);
    }
    const s0 = bestH.seconds + phaseSec;
    const s1 = bestT.seconds + phaseSec + (tail.length / 8) / FP_FPS;
    const length = s1 - s0;
    if (!(length > 0) || s1 > pcm.length / 16_000 + 0.2) return fail('the clip runs past the window', true);
    const bytes = this.container.cut(aligned, s0, s1);
    if (bytes === null) return fail('no whole frames for the clip', false);
    if (signal?.aborted) return base({ kind: 'refused', why: 'cancelled' }, { bytes: aligned.length, fetchMs, decodeMs, fpMs, h: bestH, t: bestT, offset: est, resolvedURL, liveTotalBytes: liveTotal });
    const fileExtension = this.container.fileExtension;
    const mime = fileExtension.toLowerCase() === 'mp3' ? 'audio/mpeg' : fileExtension.toLowerCase() === 'wav' ? 'audio/wav' : 'application/octet-stream';
    const located: LocatedClip = {
      bytes, fileExtension, mime, seconds: length, offsetSeconds: est,
      clipEndInEpisode: Math.max(0, rec.start + est + length),
      resolvedURL,
    };
    return base({ kind: 'located', located }, { bytes: aligned.length, fetchMs, decodeMs, fpMs, h: bestH, t: bestT, offset: est, resolvedURL, liveTotalBytes: liveTotal });
  }
}

/** The browser locator: one ranged fetch, Web Audio decode, the shared fingerprint and MP3 container. */
export function createClipLocator(options: ClipLocatorOptions = {}): ClipLocator {
  return new ClipLocator(options);
}

const f = (v: number): string => v.toFixed(2);
