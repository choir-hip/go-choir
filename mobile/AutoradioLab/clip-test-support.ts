// Test-only fixtures for clip fingerprinting and locating: synthetic non-musical PCM, a WAV stand-in container, fake ranged hosts.
import { ClipFetchError, type ClipContainer, type ClipDecoding, type ClipFetchResult, type ClipRangeFetching } from './clip-locator.ts';
import { pack, track, type ClipFingerprintRecord } from './clip-fingerprint.ts';

export class LCG {
  constructor(private x: number) {}
  next(): number { this.x = (Math.imul(this.x, 1664525) + 1013904223) >>> 0; return this.x; }
  unit(): number { return (this.next() >>> 8) / (1 << 24) * 2 - 1; }
}

/** Deterministic noise with a speech-like, band-varying envelope: no third-party sound. */
export function synth(seconds: number, seed: number): Int16Array {
  const g = new LCG(seed);
  const n = Math.round(seconds * 16_000);
  const out = new Int16Array(n);
  let i = 0;
  while (i < n) {
    const len = Math.min(n - i, 2400 + (g.next() % 4000));
    const amp = 2000 + (g.next() % 9000);
    const a = 0.05 + 0.9 * (g.next() % 100) / 100;
    let y = 0;
    for (let k = 0; k < len; k++) { y = a * y + (1 - a) * g.unit(); out[i + k] = Math.max(-32768, Math.min(32767, Math.trunc(y * amp * 3))); }
    i += len;
  }
  return out;
}

export function wav(pcm: Int16Array | number[]): Uint8Array {
  const samples = pcm instanceof Int16Array ? pcm : Int16Array.from(pcm);
  const out = new Uint8Array(44 + samples.length * 2);
  const dv = new DataView(out.buffer);
  const ascii = (at: number, s: string): void => { for (let i = 0; i < s.length; i++) out[at + i] = s.charCodeAt(i); };
  ascii(0, 'RIFF'); dv.setUint32(4, 36 + samples.length * 2, true); ascii(8, 'WAVE'); ascii(12, 'fmt ');
  dv.setUint32(16, 16, true); dv.setUint16(20, 1, true); dv.setUint16(22, 1, true);
  dv.setUint32(24, 16_000, true); dv.setUint32(28, 32_000, true); dv.setUint16(32, 2, true); dv.setUint16(34, 16, true);
  ascii(36, 'data'); dv.setUint32(40, samples.length * 2, true);
  for (let i = 0; i < samples.length; i++) dv.setInt16(44 + i * 2, samples[i], true);
  return out;
}

export function wavPcm(bytes: Uint8Array): Int16Array {
  if (bytes.length < 46 || bytes[0] !== 0x52 || bytes[1] !== 0x49 || bytes[2] !== 0x46 || bytes[3] !== 0x46) throw new Error('not a wav');
  let at = 12, dataAt = -1, dataLen = 0;
  while (at + 8 <= bytes.length) {
    const id = String.fromCharCode(bytes[at], bytes[at + 1], bytes[at + 2], bytes[at + 3]);
    const len = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength).getUint32(at + 4, true);
    if (id === 'data') { dataAt = at + 8; dataLen = Math.min(len, bytes.length - dataAt); break; }
    at += 8 + len + (len % 2);
  }
  if (dataAt < 0) throw new Error('no data chunk');
  const n = Math.floor(dataLen / 2);
  const out = new Int16Array(n);
  const dv = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  for (let i = 0; i < n; i++) out[i] = dv.getInt16(dataAt + i * 2, true);
  return out;
}

/** The fetch returns raw PCM bytes after the WAV header; align wraps them as a WAV and cut slices the WAV's samples. */
export const PcmContainer: ClipContainer = {
  fileExtension: 'wav',
  align(window) { return window.length >= 3200 ? wavBytesToPcmWav(window) : null; },
  cut(aligned, from, to) {
    const pcm = wavPcm(aligned);
    const a = Math.max(0, Math.round(from * 16_000));
    const b = Math.min(pcm.length, Math.round(to * 16_000));
    return b > a ? wav(pcm.subarray(a, b)) : null;
  },
};

function wavBytesToPcmWav(raw: Uint8Array): Uint8Array {
  const n = Math.floor(raw.length / 2);
  const pcm = new Int16Array(n);
  const dv = new DataView(raw.buffer, raw.byteOffset, raw.byteLength);
  for (let i = 0; i < n; i++) pcm[i] = dv.getInt16(i * 2, true);
  return wav(pcm);
}

export const WavDecoder: ClipDecoding = async (bytes) => wavPcm(bytes);

/** The record for the clip [start, end] seconds of `source`, cut at the 0.1 s grid; 256 kbps = 32000 bytes/s. */
export function fpRecord(source: Int16Array, start = 100, end = 130): ClipFingerprintRecord {
  const frames = track(source);
  const f0 = Math.round(start * 10), f1 = Math.round(end * 10), n = Math.min(120, f1 - f0);
  const cut = (a: number, b: number): Uint8Array => { const p = pack(frames.subarray(a * 8, b * 8)); if (!p) throw new Error('pack'); return p; };
  return {
    version: 1, head: cut(f0, f0 + n), tail: cut(f1 - n, f1), headAt: f0 / 10, tailAt: (f1 - n) / 10, start, end,
    fileBytes: source.length * 2 + 44, fileSeconds: source.length / 16_000, firstFrameOffset: 44, bitrateKbps: 256, seekableByBitrate: true,
  };
}

export function clipOf(rec: ClipFingerprintRecord | null, id = 'clip-0000000000c1', topStart?: number, topEnd?: number, audioURL = 'https://example.test/ep.mp3') {
  return {
    clipID: id, audioURL, start: topStart ?? rec?.start ?? 100, end: topEnd ?? rec?.end ?? 130,
    fingerprint: rec,
  };
}

export class ServedFile implements ClipRangeFetching {
  calls = 0;
  lastRange: { lo: number; hi: number } | undefined;
  readonly bytes: Uint8Array;
  constructor(pcm: Int16Array | Uint8Array, private readonly status = 206, private readonly reportedTotal?: number, private readonly resolvedURL?: string) {
    this.bytes = pcm instanceof Uint8Array ? pcm : wav(pcm);
  }
  async fetch(url: string, range: { lo: number; hi: number }, _deadline: number, signal?: AbortSignal): Promise<ClipFetchResult> {
    this.calls++; this.lastRange = range;
    if (signal?.aborted) throw new ClipFetchError('deadline', undefined, false);
    if (this.status !== 206) throw new ClipFetchError(`status(${this.status})`, this.status, false, this.reportedTotal, this.resolvedURL);
    const lo = Math.min(range.lo, this.bytes.length), hi = Math.min(range.hi + 1, this.bytes.length);
    return { bytes: this.bytes.subarray(lo, hi), totalBytes: this.reportedTotal ?? this.bytes.length, resolvedURL: this.resolvedURL };
  }
}

export class DriftFile implements ClipRangeFetching {
  readonly bytes: Uint8Array;
  private recorded: { lo: number; hi: number }[] = [];
  constructor(pcm: Int16Array | Uint8Array, private readonly reportsTotal = true) { this.bytes = pcm instanceof Uint8Array ? pcm : wav(pcm); }
  get calls(): number { return this.recorded.length; }
  get ranges(): { lo: number; hi: number }[] { return this.recorded; }
  async fetch(_url: string, range: { lo: number; hi: number }, _deadline: number, signal?: AbortSignal): Promise<ClipFetchResult> {
    this.recorded.push(range);
    if (signal?.aborted) throw new ClipFetchError('deadline', undefined, false);
    if (range.lo >= this.bytes.length) throw new ClipFetchError('status(416)', 416, false, this.reportsTotal ? this.bytes.length : undefined);
    const lo = range.lo, hi = Math.min(range.hi + 1, this.bytes.length);
    return { bytes: this.bytes.subarray(lo, hi), totalBytes: this.reportsTotal ? this.bytes.length : undefined };
  }
}

export class GatedFetch implements ClipRangeFetching {
  readonly bytes: Uint8Array;
  entered = false;
  aborted = false;
  private release!: () => void;
  private readonly gate = new Promise<void>((r) => { this.release = r; });
  constructor(pcm: Int16Array) { this.bytes = wav(pcm); }
  async fetch(_url: string, range: { lo: number; hi: number }, _deadline: number, signal?: AbortSignal): Promise<ClipFetchResult> {
    this.entered = true;
    signal?.addEventListener('abort', () => { this.aborted = true; }, { once: true });
    await this.gate;
    if (signal?.aborted) throw new ClipFetchError('deadline', undefined, false);
    const lo = Math.min(range.lo, this.bytes.length), hi = Math.min(range.hi + 1, this.bytes.length);
    return { bytes: this.bytes.subarray(lo, hi), totalBytes: this.bytes.length };
  }
  releaseGate(): void { this.release(); }
}
