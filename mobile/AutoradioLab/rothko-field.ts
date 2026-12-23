// Expanding Rothko transclusion fields: the paint of a source field, in shared code (design 2026-12-23, section 4.4-4.5).
// The digest is a zero-dependency port of frontend/src/lib/surface/digest.js so the Svelte surface and the Exact surface pick
// the same colour family for the same identity on web and iPhone (failure F3). A source always keeps its family: identity
// (the host, or the document id for a Texture) picks the family and the block order; content (the quote) moves the split
// between the upper and main blocks by up to 8% and turns the cool seam on or off.
//
// Failure list (written before the code; rothko-field.test.ts names each):
//  F3 the same host gets different families on two stories, or on web and iPhone.
//  F4 a text and block pair falls below the section 4.4 gates: body/quote ivory 7:1, muted 4.5:1, upper-block ivory 4.5:1.
import { ratio, rgb } from './themes.ts';

export type FieldPaint = {
  top: string;
  body: string;
  seam: string;
  glow: string;
  shade: string;
  topPct: number;
  seamPct: number;
  flat: boolean;
};

export type FieldTheme = {
  id?: string;
  paper2?: string;
  accent2?: string;
  accent?: string;
  fieldElevated?: string;
  fieldMode?: string;
};

export type RothkoFamily = { name: string; top: string; body: string; seam: string; baseTopPct: number };

/** The six red Rothko families of section 4.4. Ratios are ivory #F4ECE2 on the flat text block. */
export const ROTHKO_FAMILIES: readonly RothkoFamily[] = [
  { name: 'Vermilion', top: '#A8321F', body: '#241A1B', seam: '#27475A', baseTopPct: 34 },
  { name: 'Venetian', top: '#7A1518', body: '#5A0F13', seam: '#1C3240', baseTopPct: 36 },
  { name: 'Maroon', top: '#5A0F13', body: '#241A1B', seam: '#7A1518', baseTopPct: 32 },
  { name: 'Umber', top: '#7A1518', body: '#33201A', seam: '#27475A', baseTopPct: 38 },
  { name: 'Ochre', top: '#6B4414', body: '#4A2E12', seam: '#5A1613', baseTopPct: 40 },
  { name: 'Cerulean', top: '#27475A', body: '#1C3240', seam: '#7A1518', baseTopPct: 30 },
];

/** Warm glow and dark shade of the red families. At full strength (0.22) Vermilion's upper block keeps 4.9:1 for ivory. */
export const ROTHKO_GLOW = 'rgba(200,130,70,0.22)';
export const ROTHKO_SHADE = 'rgba(0,0,0,0.22)';

export const IVORY = '#F4ECE2';
export const SAND = '#D6BEA6';

// ---- Pure SHA-256 (ported from frontend/src/lib/surface/digest.js; no node: imports, no WebCrypto)

const K = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
]);

const H0 = new Uint32Array([
  0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19,
]);

/** Coerce a string or bytes-like into a Uint8Array view. */
export function toBytes(input: string | Uint8Array | ArrayBuffer | ArrayBufferView | null | undefined): Uint8Array {
  if (typeof input === 'string') return new TextEncoder().encode(input);
  if (input instanceof Uint8Array) return input;
  if (input instanceof ArrayBuffer) return new Uint8Array(input);
  if (ArrayBuffer.isView(input)) return new Uint8Array(input.buffer, input.byteOffset, input.byteLength);
  if (input === null || input === undefined) return new Uint8Array(0);
  return new TextEncoder().encode(String(input));
}

/** Pure synchronous SHA-256 returning a fresh 32-byte Uint8Array. */
export function sha256Bytes(input: string | Uint8Array | ArrayBuffer | ArrayBufferView | null | undefined): Uint8Array {
  const data = toBytes(input);
  const bitLength = data.length * 8;
  const total = ((data.length + 9 + 63) >> 6) << 6;
  const padded = new Uint8Array(total);
  padded.set(data);
  padded[data.length] = 0x80;
  const hi = Math.floor(bitLength / 4294967296);
  const lo = bitLength >>> 0;
  padded[total - 8] = (hi >>> 24) & 0xff;
  padded[total - 7] = (hi >>> 16) & 0xff;
  padded[total - 6] = (hi >>> 8) & 0xff;
  padded[total - 5] = hi & 0xff;
  padded[total - 4] = (lo >>> 24) & 0xff;
  padded[total - 3] = (lo >>> 16) & 0xff;
  padded[total - 2] = (lo >>> 8) & 0xff;
  padded[total - 1] = lo & 0xff;

  const w = new Uint32Array(64);
  const h = new Uint32Array(H0);

  for (let offset = 0; offset < total; offset += 64) {
    for (let i = 0; i < 16; i += 1) {
      const o = offset + i * 4;
      w[i] = ((padded[o] << 24) | (padded[o + 1] << 16) | (padded[o + 2] << 8) | padded[o + 3]) >>> 0;
    }
    for (let i = 16; i < 64; i += 1) {
      const x = w[i - 15];
      const y = w[i - 2];
      const s0 = ((x >>> 7) | (x << 25)) ^ ((x >>> 18) | (x << 14)) ^ (x >>> 3);
      const s1 = ((y >>> 17) | (y << 15)) ^ ((y >>> 19) | (y << 13)) ^ (y >>> 10);
      w[i] = (w[i - 16] + s0 + w[i - 7] + s1) >>> 0;
    }

    let a = h[0], b = h[1], c = h[2], d = h[3], e = h[4], f = h[5], g = h[6], hh = h[7];
    for (let i = 0; i < 64; i += 1) {
      const S1 = ((e >>> 6) | (e << 26)) ^ ((e >>> 11) | (e << 21)) ^ ((e >>> 25) | (e << 7));
      const ch = (e & f) ^ (~e & g);
      const temp1 = (hh + S1 + ch + K[i] + w[i]) >>> 0;
      const S0 = ((a >>> 2) | (a << 30)) ^ ((a >>> 13) | (a << 19)) ^ ((a >>> 22) | (a << 10));
      const maj = (a & b) ^ (a & c) ^ (b & c);
      const temp2 = (S0 + maj) >>> 0;
      hh = g;
      g = f;
      f = e;
      e = (d + temp1) >>> 0;
      d = c;
      c = b;
      b = a;
      a = (temp1 + temp2) >>> 0;
    }
    h[0] = (h[0] + a) >>> 0;
    h[1] = (h[1] + b) >>> 0;
    h[2] = (h[2] + c) >>> 0;
    h[3] = (h[3] + d) >>> 0;
    h[4] = (h[4] + e) >>> 0;
    h[5] = (h[5] + f) >>> 0;
    h[6] = (h[6] + g) >>> 0;
    h[7] = (h[7] + hh) >>> 0;
  }

  const out = new Uint8Array(32);
  for (let i = 0; i < 8; i += 1) {
    out[i * 4] = (h[i] >>> 24) & 0xff;
    out[i * 4 + 1] = (h[i] >>> 16) & 0xff;
    out[i * 4 + 2] = (h[i] >>> 8) & 0xff;
    out[i * 4 + 3] = h[i] & 0xff;
  }
  return out;
}

export function bytesToHex(bytes: Uint8Array): string {
  let hex = '';
  for (let i = 0; i < bytes.length; i += 1) hex += bytes[i].toString(16).padStart(2, '0');
  return hex;
}

/** Pure synchronous SHA-256 hex digest (64 lowercase hex characters). */
export function sha256Hex(input: string | Uint8Array | ArrayBuffer | ArrayBufferView | null | undefined): string {
  return bytesToHex(sha256Bytes(input));
}

/** Read a big-endian uint32 from digest bytes at a byte offset (wraps). */
export function digestWord(bytes: Uint8Array, offset = 0): number {
  const n = bytes.length;
  if (!n) return 0;
  const at = (i: number): number => bytes[(((offset + i) % n) + n) % n];
  return ((at(0) << 24) | (at(1) << 16) | (at(2) << 8) | at(3)) >>> 0;
}

/** The identity of a field: a host, or the document id of a Texture (the revision does not change the family). */
export function fieldIdentity(identity: string): string {
  const s = identity.trim();
  if (!s.startsWith('texture:')) return s;
  const rest = s.slice('texture:'.length);
  const at = rest.indexOf('@');
  return at < 0 ? rest : rest.slice(0, at);
}

/** The family an identity keeps on every surface. */
export function familyFor(identity: string): RothkoFamily {
  const bytes = sha256Bytes(fieldIdentity(identity));
  return ROTHKO_FAMILIES[digestWord(bytes, 0) % ROTHKO_FAMILIES.length];
}

/** The paint of a source field: `fieldPaint(identity, content, theme)` (section 4.4). */
export function fieldPaint(identity: string, content: string, theme: FieldTheme): FieldPaint {
  const contentBytes = sha256Bytes(content ?? '');
  const shift = (digestWord(contentBytes, 0) % 17) - 8;          // -8 .. +8
  const seamOn = (digestWord(contentBytes, 4) % 2) === 1;
  const seamPct = seamOn ? 3 : 0;
  const red = theme.id === 'rothko' || theme.id === undefined || theme.id === '';
  if (red) {
    const f = familyFor(identity ?? '');
    return {
      top: f.top, body: f.body, seam: f.seam, glow: ROTHKO_GLOW, shade: ROTHKO_SHADE,
      topPct: f.baseTopPct + shift, seamPct, flat: false,
    };
  }
  const paper2 = theme.paper2 || '#3A070B';
  const elevated = theme.fieldElevated || paper2;
  const hasField = theme.fieldMode === 'color-field';
  const base = 34 + shift;
  // Non-Rothko themes keep seamPct=0 (seam=paper2) so accent2 never cuts behind fg text with low contrast.
  if (hasField) {
    return { top: elevated, body: paper2, seam: paper2, glow: 'transparent', shade: 'transparent', topPct: base, seamPct: 0, flat: false };
  }
  // A theme without `field` gets flat square blocks (no soft mask, no gradients, no accent seam).
  return { top: paper2, body: paper2, seam: paper2, glow: 'transparent', shade: 'transparent', topPct: base, seamPct: 0, flat: true };
}

export type FieldCiteLike = { anchor?: string; kind?: string; target?: string; host?: string; quote?: string };
export type FieldDocLike = {
  address?: string;
  cites?: readonly FieldCiteLike[];
};

/** Resolve deterministic FieldPaint for one "<address>|<anchor>" key across all mounted Reader windows. */
export function fieldPaintForCite(key: string, docs: readonly FieldDocLike[] | null | undefined, theme: FieldTheme): FieldPaint {
  const sep = key.indexOf('|');
  const address = sep < 0 ? '' : key.slice(0, sep);
  const anchor = sep < 0 ? key : key.slice(sep + 1);
  if (Array.isArray(docs)) {
    for (const d of docs) {
      if (!d || d.address !== address || !Array.isArray(d.cites)) continue;
      const c = d.cites.find((x: FieldCiteLike) => Boolean(x && x.anchor === anchor));
      if (c) {
        const id = c.kind === 'texture' ? (c.target || '') : (c.host || '');
        return fieldPaint(id, c.quote || '', theme);
      }
    }
  }
  return fieldPaint(address || key, '', theme);
}

/** Parse the rgba() glow's first colour and alpha; null when it names no colour. */
export function parseRgba(value: string): { rgb: [number, number, number]; a: number } | null {
  const m = /^rgba\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*,\s*([\d.]+)\s*\)$/.exec(value.trim());
  if (!m) return null;
  return { rgb: [Number(m[1]), Number(m[2]), Number(m[3])], a: Number(m[4]) };
}

/** A colour under a glow at full strength: the glow composited over the block in sRGB. */
export function glowOver(hex: string, glow: string): [number, number, number] {
  const base = rgb(hex);
  if (!base) return [0, 0, 0];
  const g = parseRgba(glow);
  if (!g) return base;
  const a = Math.max(0, Math.min(1, g.a));
  return base.map((v, i) => Math.round(v * (1 - a) + g.rgb[i] * a)) as [number, number, number];
}

/** WCAG contrast of two colours. */
export function contrast(a: [number, number, number], b: [number, number, number]): number {
  return ratio(a, b);
}
