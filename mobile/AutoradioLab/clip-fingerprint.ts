// Podcast clip fingerprint, version 1 (docs/reference/PODCAST-CLIP-FINGERPRINT.md): pure shared code over 16 kHz mono s16 PCM.
// The same definition is implemented in Swift (AutoradioKit/Choir/ClipFingerprint.swift) for iOS and Kotlin
// (exact-package/android/ClipFingerprint.kt) for Android; mobile/fixtures/podcast-clip-fingerprint-v1.json pins all three byte for byte.

import { FP_VERSION, FP_BANDS, type ClipFingerprintRecord } from './clip-record.ts';
export { FP_VERSION, FP_BANDS, FP_FRAMES, unpack, decodeBase64, parseClipFingerprintRecord, parsePodcastClip,
  usableFingerprint, isRelocatableClip, type ClipFingerprintRecord, type PodcastClip } from './clip-record.ts';

export const FP_SAMPLE_RATE = 16_000;
export const FP_FRAME_LEN = 1024;
export const FP_HOP = 1600;
export const FP_FPS = 10;
export const BAND_BINS: readonly number[] = [6, 10, 16, 25, 39, 62, 98, 154, 243];
export const FOUND_PEAK = 0.80, FOUND_MARGIN = 0.19, SECOND_EXCLUSION = 15;
export const WEAK_PEAK = 0.68, WEAK_MARGIN = 0.15;
export const SYMMETRIC_PEAK = 0.72, SYMMETRIC_MARGIN = 0.18;
export const AGREE_SECONDS = 0.3;

export type ClipContainer = {
  fileExtension: string;
  /** The bytes from the first frame boundary on (leading bytes of a cut frame dropped); null when there is no audio in them. */
  align(window: Uint8Array): Uint8Array | null;
  /** A playable file of the seconds [from, to) of aligned bytes (counted from the start of `aligned`). */
  cut(aligned: Uint8Array, from: number, to: number): Uint8Array | null;
};

export type Match = { pos: number; peak: number; second: number; margin: number; found: boolean; seconds: number };

const clampByte = (n: number): number => Math.max(0, Math.min(255, n));

const WINDOW: Float64Array = (() => {
  const w = new Float64Array(FP_FRAME_LEN);
  for (let n = 0; n < FP_FRAME_LEN; n++) w[n] = 0.5 - 0.5 * Math.cos((2 * Math.PI * n) / FP_FRAME_LEN);
  return w;
})();
const TWIDDLE_RE: Float64Array = new Float64Array(FP_FRAME_LEN / 2);
const TWIDDLE_IM: Float64Array = new Float64Array(FP_FRAME_LEN / 2);
for (let k = 0; k < FP_FRAME_LEN / 2; k++) {
  const a = (-2 * Math.PI * k) / FP_FRAME_LEN;
  TWIDDLE_RE[k] = Math.cos(a);
  TWIDDLE_IM[k] = Math.sin(a);
}
const REVERSE: Int32Array = (() => {
  const r = new Int32Array(FP_FRAME_LEN);
  let j = 0;
  for (let i = 1; i < FP_FRAME_LEN; i++) {
    let bit = FP_FRAME_LEN >> 1;
    while ((j & bit) !== 0) { j ^= bit; bit >>= 1; }
    j ^= bit;
    r[i] = j;
  }
  return r;
})();
const RE = new Float64Array(FP_FRAME_LEN);
const IM = new Float64Array(FP_FRAME_LEN);

/** Frame k covers samples [1600k, 1600k + 1024), emitted only when complete. Frame-major, 8 bytes a frame. */
export function track(pcm: ArrayLike<number>): Uint8Array {
  if (pcm.length < FP_FRAME_LEN) return new Uint8Array(0);
  const frames = Math.floor((pcm.length - FP_FRAME_LEN) / FP_HOP) + 1;
  const out = new Uint8Array(frames * FP_BANDS);
  let at = 0;
  for (let f = 0; f < frames; f++) {
    const start = f * FP_HOP;
    IM.fill(0);
    for (let n = 0; n < FP_FRAME_LEN; n++) RE[REVERSE[n]] = (Number(pcm[start + n]) / 32768) * WINDOW[n];
    let size = 2;
    while (size <= FP_FRAME_LEN) {
      const half = size / 2, step = FP_FRAME_LEN / size;
      for (let st = 0; st < FP_FRAME_LEN; st += size) {
        for (let k = 0; k < half; k++) {
          const wr = TWIDDLE_RE[k * step], wi = TWIDDLE_IM[k * step];
          const a = st + k, b = st + k + half;
          const tr = RE[b] * wr - IM[b] * wi, ti = RE[b] * wi + IM[b] * wr;
          RE[b] = RE[a] - tr; IM[b] = IM[a] - ti;
          RE[a] += tr; IM[a] += ti;
        }
      }
      size <<= 1;
    }
    for (let b = 0; b < FP_BANDS; b++) {
      let sum = 0;
      for (let k = BAND_BINS[b]; k < BAND_BINS[b + 1]; k++) sum += RE[k] * RE[k] + IM[k] * IM[k];
      const mean = sum / (BAND_BINS[b + 1] - BAND_BINS[b]) / (FP_FRAME_LEN * FP_FRAME_LEN);
      const db = 10 * Math.log10(mean + 1e-10);
      out[at++] = clampByte(Math.floor((db + 100) * 2.55 + 0.5));
    }
  }
  return out;
}

export function pack(frames: Uint8Array): Uint8Array | null {
  if (frames.length === 0 || frames.length % FP_BANDS !== 0 || frames.length / FP_BANDS > 0xFFFF) return null;
  const n = frames.length / FP_BANDS;
  const out = new Uint8Array(4 + frames.length);
  out[0] = FP_VERSION; out[1] = FP_BANDS; out[2] = n >> 8; out[3] = n & 0xFF;
  out.set(frames, 4);
  return out;
}

/** Normalised cross-correlation of `template` over every position of `window` (both frame tracks); null when the window is shorter. */
export function locate(template: Uint8Array, window: Uint8Array): Match | null {
  if (template.length === 0 || template.length % FP_BANDS !== 0 || window.length % FP_BANDS !== 0) return null;
  const n = template.length / FP_BANDS, m = window.length / FP_BANDS;
  if (n === 0 || m < n) return null;
  const N = n * FP_BANDS;
  let mt = 0;
  for (let i = 0; i < N; i++) mt += template[i];
  mt /= N;
  const tz = new Float64Array(N);
  let tt = 0;
  for (let i = 0; i < N; i++) { tz[i] = template[i] - mt; tt += tz[i] * tz[i]; }
  const w = new Float64Array(m * FP_BANDS);
  for (let i = 0; i < w.length; i++) w[i] = window[i];
  const P = new Float64Array(m + 1), Q = new Float64Array(m + 1);
  for (let x = 0; x < m; x++) {
    let s = 0, s2 = 0;
    for (let b = 0; b < FP_BANDS; b++) { const v = w[x * FP_BANDS + b]; s += v; s2 += v * v; }
    P[x + 1] = P[x] + s; Q[x + 1] = Q[x] + s2;
  }
  const count = m - n + 1;
  const scores = new Float64Array(count);
  let best = 0;
  for (let p = 0; p < count; p++) {
    const sx = P[p + n] - P[p], sxx = Q[p + n] - Q[p];
    let dot = 0;
    const base = p * FP_BANDS;
    for (let i = 0; i < N; i++) dot += tz[i] * w[base + i];
    const variance = sxx - (sx * sx) / N;
    if (variance > 1e-9 && tt > 1e-9) scores[p] = dot / Math.sqrt(tt * variance);
    if (scores[p] > scores[best]) best = p;
  }
  let second = 0;
  for (let p = 0; p < count; p++) if (p < best - SECOND_EXCLUSION || p > best + SECOND_EXCLUSION) second = Math.max(second, scores[p]);
  const peak = scores[best];
  return { pos: best, peak, second, margin: peak - second, found: peak >= FOUND_PEAK && peak - second >= FOUND_MARGIN, seconds: best / FP_FPS };
}

export function byteAt(rec: ClipFingerprintRecord, seconds: number): number {
  return rec.firstFrameOffset + Math.round(Math.min(9e15, Math.max(0, seconds) * rec.bitrateKbps * 125));
}

export function secondsAtByte(rec: ClipFingerprintRecord, byte: number): number {
  const rate = rec.bitrateKbps * 125;
  return rate > 0 ? (byte - rec.firstFrameOffset) / rate : 0;
}

/** nil when head and tail together locate the clip, else why not (the iOS measured joint rule). */
export function jointRefusal(head: Match, tail: Match, offHead: number, offTail: number): string | null {
  const gap = Math.abs(offHead - offTail);
  const agree = gap <= AGREE_SECONDS;
  const disagree = (): string => `head and tail disagree by ${gap.toFixed(1)} s (something is inside the clip)`;
  if (head.found && tail.found) return agree ? null : disagree();
  if (head.found || tail.found) {
    const weak = head.found ? tail : head;
    const end = head.found ? 'tail' : 'head';
    if (weak.peak < WEAK_PEAK || weak.margin < WEAK_MARGIN) return `the ${end} of the clip is not in the window`;
    return agree ? null : disagree();
  }
  if (head.peak >= SYMMETRIC_PEAK && head.margin >= SYMMETRIC_MARGIN && tail.peak >= SYMMETRIC_PEAK && tail.margin >= SYMMETRIC_MARGIN) {
    return agree ? null : disagree();
  }
  return head.peak <= tail.peak ? 'the head of the clip is not in the window' : 'the tail of the clip is not in the window';
}

// ---- MPEG audio layer III container (mp3) ----

type Mp3Header = { length: number; samples: number; sampleRate: number };
const BITRATES_1 = [0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0];
const BITRATES_2 = [0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0];
const RATES: readonly (readonly number[])[] = [[11025, 12000, 8000], [], [22050, 24000, 16000], [44100, 48000, 32000]];

function mp3Header(b: Uint8Array, i: number): Mp3Header | null {
  if (i < 0 || i + 4 > b.length || b[i] !== 0xFF || (b[i + 1] & 0xE0) !== 0xE0) return null;
  const ver = (b[i + 1] >> 3) & 3, layer = (b[i + 1] >> 1) & 3;
  if (ver === 1 || layer !== 1) return null;                        // reserved version; layer III only
  const bi = b[i + 2] >> 4, si = (b[i + 2] >> 2) & 3, pad = (b[i + 2] >> 1) & 1;
  if (bi === 0 || bi === 15 || si === 3) return null;
  const kbps = (ver === 3 ? BITRATES_1 : BITRATES_2)[bi], sr = RATES[ver][si];
  const mpeg1 = ver === 3;
  const length = Math.floor(((mpeg1 ? 144 : 72) * kbps * 1000) / sr) + pad;
  return { length, samples: mpeg1 ? 1152 : 576, sampleRate: sr };
}

// Decode whole frames with a reservoir lead-in. Absolute output offsets prevent
// per-batch resampling roundoff from accumulating over a long search window.
export function mp3Batches(bytes: Uint8Array) {
  const batches: { from: number; to: number; start: number; end: number }[] = [];
  let at = 0, seconds = 0, start = 0, from = 0, lead = 0;
  while (at < bytes.length) {
    const h = mp3Header(bytes, at);
    if (!h || at + h.length > bytes.length) throw new Error('invalid audio frame');
    seconds += h.samples / h.sampleRate;
    if (seconds > 1800) throw new Error('audio window too long');
    at += h.length;
    if (seconds - start < 19) lead = at;
    if (seconds - start >= 20 || at === bytes.length) {
      batches.push({ from, to: at, start: Math.round(start * FP_SAMPLE_RATE), end: Math.round(seconds * FP_SAMPLE_RATE) });
      from = lead; start = seconds;
    }
  }
  return batches;
}

export type Mp3ContainerType = ClipContainer & { firstFrame(data: Uint8Array): number | null };
export const Mp3Container: Mp3ContainerType = {
  fileExtension: 'mp3',
  align(window: Uint8Array): Uint8Array | null {
    const i = Mp3Container.firstFrame(window);
    if (i === null) return null;
    // Allow the full 900 s excerpt plus both 300 s search margins and frame rounding. Compressed size alone cannot bound PCM.
    let end = i, seconds = 0;
    while (end < window.length) {
      const frame = mp3Header(window, end);
      if (!frame || end + frame.length > window.length) break;
      seconds += frame.samples / frame.sampleRate;
      if (seconds > 1800) return null;
      end += frame.length;
    }
    return end === i ? null : window.subarray(i, end);
  },
  cut(aligned: Uint8Array, from: number, to: number): Uint8Array | null {
    const offsets: number[] = [], times: number[] = [];
    let i = 0, t = 0;
    for (;;) {
      const h = mp3Header(aligned, i);
      if (!h || i + h.length > aligned.length) break;
      offsets.push(i); times.push(t); i += h.length; t += h.samples / h.sampleRate;
    }
    offsets.push(i);
    if (offsets.length <= 1) return null;
    const n = offsets.length - 1;
    let first = 0;
    for (let k = times.length - 1; k >= 0; k--) if (times[k] <= from) { first = k; break; }
    let lastEx = n;
    for (let k = 0; k < times.length; k++) if (times[k] >= to) { lastEx = k; break; }
    const a = Math.max(0, first - 2);
    if (lastEx <= first) return null;
    return aligned.slice(offsets[a], offsets[lastEx]);
  },
  firstFrame(data: Uint8Array): number | null {
    let i = 0;
    while (i + 4 <= data.length) {
      if (data[i] === 0xFF && (data[i + 1] & 0xE0) === 0xE0 && mp3Header(data, i) !== null) {
        let j = i, run = 0;
        for (;;) {
          const h = mp3Header(data, j);
          if (!h) break;
          run++; j += h.length;
          if (run >= 3 || j >= data.length) break;
        }
        if (run >= 3 || (run >= 1 && j + 4 > data.length && j <= data.length)) return i;
      }
      i++;
    }
    return null;
  },
};
