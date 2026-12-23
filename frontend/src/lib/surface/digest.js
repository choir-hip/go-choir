// Pure, zero-dependency SHA-256 + deterministic Rothko field parameter extractor.
// Runs unchanged in Node, browsers, Bun/Exact (no node: imports, no WebCrypto).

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

const TAU = Math.PI * 2;

/** Coerce a string / bytes-like into a Uint8Array view. */
export function toBytes(input) {
  if (typeof input === 'string') return new TextEncoder().encode(input);
  if (input instanceof Uint8Array) return input;
  if (input instanceof ArrayBuffer) return new Uint8Array(input);
  if (ArrayBuffer.isView(input)) {
    return new Uint8Array(input.buffer, input.byteOffset, input.byteLength);
  }
  if (input === null || input === undefined) return new Uint8Array(0);
  return new TextEncoder().encode(String(input));
}

/** Pure synchronous SHA-256 returning a fresh 32-byte Uint8Array. */
export function sha256Bytes(input) {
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

export function bytesToHex(bytes) {
  let hex = '';
  for (let i = 0; i < bytes.length; i += 1) hex += bytes[i].toString(16).padStart(2, '0');
  return hex;
}

/** Pure synchronous SHA-256 hex digest (64 lowercase hex characters). */
export function sha256Hex(input) {
  return bytesToHex(sha256Bytes(input));
}

export function clamp(value, min, max) {
  return value < min ? min : value > max ? max : value;
}

/** Mulberry32 PRNG: deterministic, tiny, [0, 1). */
export function createPrng(seed) {
  let state = seed >>> 0;
  return function next() {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/** Read a big-endian uint32 from digest bytes at a byte offset (wraps). */
export function digestWord(bytes, offset = 0) {
  const n = bytes.length;
  if (!n) return 0;
  const at = (i) => bytes[(((offset + i) % n) + n) % n];
  return ((at(0) << 24) | (at(1) << 16) | (at(2) << 8) | at(3)) >>> 0;
}

export const FIELD_SHAPES = Object.freeze(['rect', 'pill', 'seal']);

export const ROTHKO_FIELD_DEFAULTS = Object.freeze({
  width: 320,
  height: 200,
  irregularity: 0.5,
  coats: 3,
  shape: 'rect',
});

/**
 * Deterministic Rothko field parameters from content bytes (and optional identity bytes).
 * Maps SHA-256 digest + dimensions into content-addressed edge harmonics with a guaranteed
 * visible macro-undulation on every edge, independent inward corner cant and hand-rounded
 * corner radii, bleed asymmetry and pigment coat offsets. Changing one content byte changes
 * the digest and visibly reshapes the silhouette while every edge stays inside the viewBox.
 */
export function rothkoFieldParams(contentBytes, options = {}) {
  const width = Number.isFinite(options.width) && options.width > 0 ? options.width : ROTHKO_FIELD_DEFAULTS.width;
  const height = Number.isFinite(options.height) && options.height > 0 ? options.height : ROTHKO_FIELD_DEFAULTS.height;
  const minDim = Math.min(width, height);
  const aspect = width / height;
  const irregularity = clamp(
    Number.isFinite(options.irregularity) ? options.irregularity : ROTHKO_FIELD_DEFAULTS.irregularity,
    0,
    1,
  );
  const shape = FIELD_SHAPES.includes(options.shape) ? options.shape : ROTHKO_FIELD_DEFAULTS.shape;
  const coatCount = clamp(
    Math.round(Number.isFinite(options.coats) ? options.coats : ROTHKO_FIELD_DEFAULTS.coats),
    1,
    3,
  );

  const contentHex = sha256Hex(contentBytes);
  const contentBytes32 = sha256Bytes(contentBytes);
  const identityHex = options.identityBytes !== undefined ? sha256Hex(options.identityBytes) : null;
  const identityBytes32 = identityHex ? sha256Bytes(options.identityBytes) : null;

  // Identity (when present) establishes macro temperament; content digest perturbs it.
  const seed = (digestWord(contentBytes32, 0) ^ (identityBytes32 ? digestWord(identityBytes32, 0) : 0)) >>> 0;
  const rng = createPrng(seed);

  const defaultFeather = clamp(minDim * 0.045, 1.0, 10);
  const featherPx = clamp(
    Number.isFinite(options.featherPx) ? options.featherPx : defaultFeather,
    0.5,
    Math.max(0.5, minDim * 0.18),
  );

  // Painterly macro-undulation: every edge carries a content-addressed wave, and each field
  // picks the best of 12 deterministic harmonic sets so no content cancels onto a flat edge.
  const ampMax = Math.min(minDim * (0.008 + 0.036 * irregularity), 8);
  const fyAspect = aspect >= 1
    ? clamp(1 / Math.sqrt(aspect), 0.55, 1)
    : clamp(Math.sqrt(aspect), 0.55, 1);
  const makeHarmonics = () => {
    const rawWeights = [0, 0, 0, 0].map(() => 0.6 + rng() * 0.9);
    const weightSum = rawWeights.reduce((s, v) => s + v, 0) || 1;
    return rawWeights.map((w) => {
      const fx = 0.55 + rng() * 0.65;
      const fy = clamp((0.55 + rng() * 0.65) * fyAspect, 0.36, 1.25);
      return { amp: (ampMax * w) / weightSum, fx, fy, phase: rng() * TAU };
    });
  };
  const edgeMinPp = (hs) => {
    const n = 32;
    const c = 0.94;
    let worst = Infinity;
    for (let side = 0; side < 4; side += 1) {
      let mn = Infinity;
      let mx = -Infinity;
      for (let i = 0; i <= n; i += 1) {
        const t = -0.85 + (1.7 * i) / n;
        const u = side < 2 ? t : (side === 2 ? -c : c);
        const v = side < 2 ? (side === 0 ? -c : c) : t;
        let d = 0;
        for (let k = 0; k < hs.length; k += 1) {
          const h = hs[k];
          d += h.amp * Math.sin(TAU * (h.fx * u + h.fy * v) + h.phase);
        }
        if (d < mn) mn = d;
        if (d > mx) mx = d;
      }
      if (mx - mn < worst) worst = mx - mn;
    }
    return worst;
  };
  let harmonics = null;
  let bestEdgePp = -1;
  for (let attempt = 0; attempt < 12; attempt += 1) {
    const candidate = makeHarmonics();
    const score = edgeMinPp(candidate);
    if (score > bestEdgePp) {
      bestEdgePp = score;
      harmonics = candidate;
    }
  }

  // Asymmetric edge breath: top/bottom horizons breathe slightly softer where stacked fields
  // meet; left/right stops sit tighter with brisker dry-brush pull.
  const bleedScale = 0.26 * (0.35 + 0.65 * irregularity);
  const bleed = {
    left: (-0.12 + rng() * 0.28) * bleedScale,
    right: (-0.12 + rng() * 0.28) * bleedScale,
    top: (0.06 + rng() * 0.42) * bleedScale,
    bottom: (0.06 + rng() * 0.42) * bleedScale,
  };

  // Content-addressed trapezoidal corner cant: each corner is pulled inward in X and Y by a
  // distinct amount, so one field leans wider at the top and another narrows at a shoulder.
  const cantMax = Math.min(minDim * (0.01 + 0.025 * irregularity), 8);
  const rawCant = [0, 1, 2, 3].map(() => ({ dx: rng(), dy: rng() }));
  const spread = (vals) => {
    const mn = Math.min(...vals);
    const mx = Math.max(...vals);
    const span = mx - mn;
    return vals.map((v, i) => (span > 1e-9 ? cantMax * ((v - mn) / span) : cantMax * (i / 3)));
  };
  const cantX = spread(rawCant.map((c) => c.dx));
  const cantY = spread(rawCant.map((c) => c.dy));
  const cornerOffsets = rawCant.map((_, i) => ({ dx: cantX[i], dy: cantY[i] }));

  // Squared Rothko corners with distinctly different hand-rounded radii (never circular
  // border-radius or ovals): the four drawn values always span a visible radius range.
  const lift = {
    tl: rng(),
    tr: rng(),
    br: rng(),
    bl: rng(),
  };
  let cornerRadiiNorm;
  if (shape === 'pill') {
    cornerRadiiNorm = [0.92, 0.92, 0.92, 0.92];
  } else if (shape === 'seal') {
    cornerRadiiNorm = [0.5, 0.5, 0.5, 0.5];
  } else {
    const baseCorner = 0.04 + rng() * 0.02;
    const lvals = [lift.tl, lift.tr, lift.br, lift.bl];
    const lmin = Math.min(...lvals);
    const lmax = Math.max(...lvals);
    const lspan = lmax - lmin;
    cornerRadiiNorm = lvals.map((l, i) => {
      const t = lspan > 1e-9 ? (l - lmin) / lspan : i / 3;
      return clamp(baseCorner * (0.55 + 0.9 * t), 0.02, 0.08);
    });
  }

  // Pigment coat offsets (normalized to field dimensions): undercoat, body, halo.
  const coatOffsets = [0, 1, 2].map((i) => {
    const maxShift = 0.055 + 0.025 * irregularity;
    return {
      dx: (rng() * 2 - 1) * maxShift,
      dy: (rng() * 2 - 1) * maxShift * clamp(aspect >= 1 ? 1 : aspect, 0.4, 1),
      twist: (rng() * 2 - 1) * 0.35,
      seed: rng(),
      coat: i,
    };
  });

  // Secondary band coat: a horizontal (slightly tilted) Rothko band.
  const band = {
    center: 0.34 + rng() * 0.32,
    height: 0.13 + rng() * 0.14,
    tilt: (rng() * 2 - 1) * 0.08,
    strength: 0.35 + rng() * 0.35,
    seed: rng(),
  };

  const maxBleedAbs = Math.max(
    Math.abs(bleed.left),
    Math.abs(bleed.right),
    Math.abs(bleed.top),
    Math.abs(bleed.bottom),
  );
  const featherMaxPx = featherPx * (1 + 0.7 * maxBleedAbs);
  // Crisp painterly edge: bristle drag displacement plus a modest Gaussian blur, with the
  // opaque inner margin sized so paths, displaced edges and the undercoat halo never clip.
  const filterScale = clamp(minDim / 220, 0.35, 1);
  const blur = (1.0 + 0.4 * irregularity) * filterScale;
  const haloBlur = (1.5 + 0.5 * irregularity) * filterScale;
  const dispScale = (1.8 + 1.2 * irregularity) * filterScale;
  const fBody = dispScale / 2 + 3 * blur;
  const fHalo = dispScale / 2 + 3 * haloBlur;
  const underGrow = 2.6 * filterScale;
  const edgeMargin = Math.max(fBody, underGrow + fHalo) + 0.6 * filterScale;
  const insetPx = Math.min(ampMax + edgeMargin, Math.max(0, minDim * 0.42));
  const innerHalfW = Math.max(0.5, width / 2 - insetPx);
  const innerHalfH = Math.max(0.5, height / 2 - insetPx);
  const cornerRadiiPx = cornerRadiiNorm.map((v) => clamp(v, 0, 0.95) * Math.min(innerHalfW, innerHalfH));

  return {
    digest: contentHex,
    identityDigest: identityHex,
    seed,
    width,
    height,
    aspect,
    minDim,
    shape,
    coatCount,
    irregularity,
    featherPx,
    featherMaxPx,
    ampMax,
    harmonics,
    bleed,
    maxBleedAbs,
    lift,
    cornerRadiiNorm,
    cornerRadiiPx,
    cornerOffsets,
    insetPx,
    innerHalfW,
    innerHalfH,
    coatOffsets,
    band,
  };
}
