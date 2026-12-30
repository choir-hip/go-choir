// Wire validation shared with hosts that do not run the FFT or decode audio.
export const FP_VERSION = 1;
export const FP_BANDS = 8;
export const FP_FRAMES = 120;

export type ClipFingerprintRecord = {
  version: number;
  /** Packed fingerprints (version, bands, uint16 frame count, frames). */
  head: Uint8Array;
  tail: Uint8Array;
  /** Where head and tail begin in the fingerprinted file, seconds. */
  headAt: number;
  tailAt: number;
  /** The clip's bounds in the fingerprinted file, seconds. */
  start: number;
  end: number;
  fileBytes: number;
  fileSeconds: number;
  firstFrameOffset: number;
  bitrateKbps: number;
  seekableByBitrate: boolean;
};

export type PodcastClip = {
  clipID: string;
  audioURL: string;
  start: number;
  end: number;
  fingerprint: ClipFingerprintRecord | null;
};

export function unpack(packed: Uint8Array): Uint8Array | null {
  if (packed.length < 4 + FP_BANDS || packed[0] !== FP_VERSION || packed[1] !== FP_BANDS) return null;
  const n = (packed[2] << 8) | packed[3];
  if (n <= 0 || packed.length !== 4 + n * FP_BANDS) return null;
  return packed.slice(4);
}

/** Strict standard base64 decoder (padded); null for anything malformed. */
export function decodeBase64(s: string): Uint8Array | null {
  if (typeof s !== 'string' || s.length % 4 !== 0) return null;
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
  const out: number[] = [];
  for (let i = 0; i < s.length; i += 4) {
    const c0 = s[i], c1 = s[i + 1], c2 = s[i + 2], c3 = s[i + 3];
    const a = alphabet.indexOf(c0), b = alphabet.indexOf(c1);
    if (a < 0 || b < 0) return null;
    const pad2 = c2 === '=', pad3 = c3 === '=';
    if (pad2 && !pad3) return null;
    if (pad2 && i + 4 !== s.length) return null;
    const c = pad2 ? 0 : alphabet.indexOf(c2), d = pad3 ? 0 : alphabet.indexOf(c3);
    if ((!pad2 && c < 0) || (!pad3 && d < 0)) return null;
    out.push((a << 2) | (b >> 4));
    if (!pad2) out.push(((b & 15) << 4) | (c >> 2));
    if (!pad3) out.push(((c & 3) << 6) | d);
  }
  return Uint8Array.from(out);
}

function obj(v: unknown): Record<string, unknown> | null {
  return typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Record<string, unknown>) : null;
}

/** The record's additive `fingerprint` object; null when it does not decode. */
export function parseClipFingerprintRecord(value: unknown): ClipFingerprintRecord | null {
  const o = obj(value);
  if (!o) return null;
  const num = (v: unknown): number | null => typeof v === 'number' && Number.isFinite(v) ? v : null;
  const bytes = (v: unknown): Uint8Array | null => typeof v === 'string' ? decodeBase64(v) : null;
  const versionN = num(o.version), ha = num(o.head_at), ta = num(o.tail_at), s = num(o.start), e = num(o.end);
  const head = bytes(o.head), tail = bytes(o.tail);
  if (versionN === null || ha === null || ta === null || s === null || e === null || head === null || tail === null) return null;
  const whole = (x: number | null): number | null => (x !== null && Math.trunc(x) === x && x >= -9e15 && x <= 9e15 ? x : null);
  const version = whole(versionN);
  const ffo = whole(num(o.first_frame_offset) ?? 0);
  const kbps = whole(num(o.bitrate_kbps) ?? 0);
  const fb = whole(num(o.file_bytes) ?? 0);
  if (version === null || ffo === null || kbps === null || fb === null) return null;
  return {
    version, head, tail, headAt: ha, tailAt: ta, start: s, end: e, fileBytes: fb, fileSeconds: num(o.file_seconds) ?? 0,
    firstFrameOffset: ffo, bitrateKbps: kbps, seekableByBitrate: o.seekable_by_bitrate === true,
  };
}

/** The clip a shared page handed over (a JSON row, or an already parsed object); null when it is not one. */
export function parsePodcastClip(value: string | Record<string, unknown>): PodcastClip | null {
  let parsed: unknown = value;
  if (typeof value === 'string') {
    try { parsed = JSON.parse(value); } catch { return null; }
  }
  const o = obj(parsed);
  if (!o) return null;
  const id = o.clip_id;
  const audio = o.audio_url;
  const start = o.start, end = o.end;
  if (typeof id !== 'string' || id === '' || typeof audio !== 'string') return null;
  let url: URL;
  try { url = new URL(audio); } catch { return null; }
  if ((url.protocol !== 'http:' && url.protocol !== 'https:') || url.hostname === '') return null;
  if (typeof start !== 'number' || typeof end !== 'number' || !Number.isFinite(start) || !Number.isFinite(end) || start < 0 || end <= start) return null;
  const fp = obj(o.fingerprint);
  return { clipID: id, audioURL: audio, start, end, fingerprint: fp ? parseClipFingerprintRecord(fp) : null };
}

export function usableFingerprint(rec: ClipFingerprintRecord | null): boolean {
  if (!rec || rec.version !== FP_VERSION || !rec.seekableByBitrate || rec.bitrateKbps <= 0 || rec.end <= rec.start) return false;
  const h = unpack(rec.head), t = unpack(rec.tail);
  return h !== null && t !== null && h.length === FP_FRAMES * FP_BANDS && t.length === FP_FRAMES * FP_BANDS;
}

export function isRelocatableClip(clip: PodcastClip | null): boolean {
  return clip !== null && usableFingerprint(clip.fingerprint);
}
