import assert from 'node:assert/strict';
import test from 'node:test';
import {
  sha256Bytes,
  sha256Hex,
  bytesToHex,
  rothkoFieldParams,
  createPrng,
  clamp,
  srgbToLinearRgb,
  linearRgbToSrgb,
  linearRgbToOklab,
  oklabToLinearRgb,
  oklchToOklab,
  oklabToOklch,
  gamutMapOklch,
  oklchToColor,
  oklchToSrgb,
  rgb01ToHex,
  hexToRgb01,
  contrastRatio,
  relativeLuminance,
  pickReadableInk,
  sampleRothkoGamut,
  ROTHKO_GAMUT_PRESETS,
  ROTHKO_NEIGHBOR_FAMILIES,
  DEFAULT_GAMUT,
  fieldIdentity,
  selectIdentityGamut,
  evalRothkoFieldSDF,
  evalRothkoFieldAlpha,
  sampleRothkoFieldGrid,
  resolveFieldGeometry,
  FIELD_MIN_CONTRAST,
  generateRothkoFieldPath,
  generateRothkoUndercoatPath,
  generateRothkoMaskSVG,
  fitGamutToInks,
  quantizeFieldDimension,
  makeFieldCacheKey,
  createFieldCache,
  ROTHKO_VERTEX_SHADER,
  ROTHKO_FRAGMENT_SHADER,
  ROTHKO_UNIFORM_NAMES,
  ROTHKO_ATTRIBUTE_NAMES,
  MEDIUM_IDS,
  createRothkoWebGLRenderer,
} from '../src/lib/surface/index.js';

const finite = (v) => typeof v === 'number' && Number.isFinite(v);
const in01 = (v) => finite(v) && v >= 0 && v <= 1;
const hueDelta = (a, b) => {
  const d = Math.abs(((a - b) % 360 + 540) % 360 - 180);
  return d;
};
const assertColorValid = (color, label = 'color') => {
  assert.ok(color && color.rgb01 && color.oklch, `${label}: shape`);
  for (const ch of ['r', 'g', 'b']) {
    assert.ok(in01(color.rgb01[ch]), `${label}.rgb01.${ch}=${color.rgb01[ch]}`);
  }
  assert.equal(color.rgb.length, 3);
  for (const v of color.rgb) assert.ok(in01(v), `${label}.rgb in [0,1]`);
  assert.match(color.hex, /^#[0-9a-f]{6}$/);
  assert.ok(finite(color.oklch.l) && finite(color.oklch.c) && finite(color.oklch.h));
  assert.ok(color.oklch.c >= 0);
};

// ---------- SHA-256 ----------

test('SHA-256 matches NIST vectors for strings, bytes and multi-block input', () => {
  const vectors = [
    ['', 'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855'],
    ['abc', 'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad'],
    [
      'abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq',
      '248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1',
    ],
    [
      'abcdefghbcdefghicdefghijdefghijkefghijklfghijklmghijklmnhijklmnoijklmnopjklmnopqklmnopqrlmnopqrsmnopqrstnopqrstu',
      'cf5b16a778af8380036ce59e7b0492370b249b11e8f07a51afac45037afee9d1',
    ],
  ];
  for (const [input, expected] of vectors) {
    assert.equal(sha256Hex(input), expected, `string vector len ${input.length}`);
    assert.equal(sha256Hex(new TextEncoder().encode(input)), expected, `bytes vector len ${input.length}`);
    assert.equal(bytesToHex(sha256Bytes(input)), expected);
  }
  // 1,000,000 'a' (NIST long message).
  assert.equal(
    sha256Hex('a'.repeat(1_000_000)),
    'cdc76e5c9914fb9281a1c7e284d73e67f1809a48a497200e046d39ccc7112cd0',
  );
  assert.equal(sha256Bytes('abc').length, 32);
  // UTF-8 non-ASCII matches the hex of its encoded bytes.
  assert.equal(sha256Hex('Rothko ✓ 色'), bytesToHex(sha256Bytes(new TextEncoder().encode('Rothko ✓ 色'))));
});

// ---------- Determinism & avalanche sensitivity ----------

test('rothkoFieldParams is deterministic and 1-byte content edits subtly shift geometry/color within bounds', () => {
  const opts = { width: 320, height: 180 };
  const a = rothkoFieldParams('Rothko field content', opts);
  const a2 = rothkoFieldParams('Rothko field content', opts);
  const b = rothkoFieldParams('Rothko field contenT', opts);

  assert.equal(a.digest, a2.digest);
  assert.deepEqual(a.harmonics, a2.harmonics);
  assert.deepEqual(a.cornerRadiiPx, a2.cornerRadiiPx);
  assert.deepEqual(a.bleed, a2.bleed);
  assert.notEqual(a.digest, b.digest);
  assert.notEqual(a.seed, b.seed);

  // Geometry stays inside the same layout bounds and harmonic amplitudes stay bounded.
  for (const p of [a, b]) {
    assert.equal(p.width, 320);
    assert.equal(p.height, 180);
    assert.ok(p.featherPx > 0 && p.featherPx <= Math.min(p.width, p.height) * 0.18 + 1e-9);
    assert.ok(p.insetPx <= Math.min(p.width, p.height) * 0.42 + 1e-9);
    assert.ok(p.innerHalfW > 0 && p.innerHalfH > 0);
    assert.ok(p.innerHalfW < p.width / 2 && p.innerHalfH < p.height / 2);
    let ampSum = 0;
    for (const h of p.harmonics) {
      assert.ok(finite(h.amp) && finite(h.fx) && finite(h.fy) && finite(h.phase));
      assert.ok(Math.abs(h.amp) <= p.ampMax + 1e-9);
      ampSum += Math.abs(h.amp);
    }
    assert.ok(ampSum <= p.ampMax + 1e-6);
    for (const r of p.cornerRadiiPx) {
      assert.ok(r >= 0 && r <= Math.min(p.innerHalfW, p.innerHalfH) * 0.95 + 1e-9);
    }
    for (const side of ['left', 'right', 'top', 'bottom']) {
      assert.ok(Math.abs(p.bleed[side]) <= 0.14 + 1e-9);
    }
    for (const c of p.coatOffsets) {
      assert.ok(Math.abs(c.dx) <= 0.08 + 1e-9);
      assert.ok(Math.abs(c.dy) <= 0.08 + 1e-9);
      assert.ok(c.seed >= 0 && c.seed <= 1);
    }
    assert.ok(p.band.center > 0 && p.band.center < 1);
    assert.ok(p.band.height > 0 && p.band.height < 0.5);
  }

  // The 1-byte edit changes the field but not its envelope/aspect or layout bounds.
  assert.ok(a.aspect === b.aspect && a.minDim === b.minDim);
  assert.ok(a.featherPx === b.featherPx);
  const gridA = sampleRothkoFieldGrid(a, { cols: 48, rows: 32 }).alphas;
  const gridB = sampleRothkoFieldGrid(b, { cols: 48, rows: 32 }).alphas;
  let maxDiff = 0;
  let sumDiff = 0;
  for (let i = 0; i < gridA.length; i += 1) {
    const d = Math.abs(gridA[i] - gridB[i]);
    maxDiff = Math.max(maxDiff, d);
    sumDiff += d;
  }
  const meanDiff = sumDiff / gridA.length;
  assert.ok(meanDiff > 1e-4, `expected visible alpha shift, meanDiff=${meanDiff}`);
  assert.ok(maxDiff < 0.85, `expected bounded alpha shift, maxDiff=${maxDiff}`);

  const ga = sampleRothkoGamut(a.digest, ROTHKO_GAMUT_PRESETS['rothko-triad-cinnabar']);
  const gb = sampleRothkoGamut(b.digest, ROTHKO_GAMUT_PRESETS['rothko-triad-cinnabar']);
  assertColorValid(ga.body);
  assertColorValid(gb.body);
  assert.notEqual(ga.body.hex + ga.halo.hex + ga.undercoat.hex, gb.body.hex + gb.halo.hex + gb.undercoat.hex);

  // Optional identity bytes deterministically alter macro temperament.
  const withIdentity1 = rothkoFieldParams('Rothko field content', { ...opts, identityBytes: 'entity-1' });
  const withIdentity2 = rothkoFieldParams('Rothko field content', { ...opts, identityBytes: 'entity-1' });
  assert.equal(withIdentity1.identityDigest, withIdentity2.identityDigest);
  assert.deepEqual(withIdentity1.harmonics, withIdentity2.harmonics);
  assert.equal(withIdentity1.digest, a.digest); // content digest stays the content's digest
  assert.notEqual(withIdentity1.identityDigest, a.identityDigest);
  assert.notEqual(withIdentity1.seed, a.seed);
  assert.notEqual(JSON.stringify(withIdentity1.harmonics), JSON.stringify(a.harmonics));
});

test('parameter options are deterministic and safely clamped; PRNG is stable', () => {
  const low = rothkoFieldParams('x', { width: 100, height: 100, irregularity: 0 });
  const high = rothkoFieldParams('x', { width: 100, height: 100, irregularity: 5, featherPx: 999 });
  assert.ok(low.irregularity === 0);
  assert.ok(high.irregularity === 1);
  assert.ok(high.featherPx <= 100 * 0.18 + 1e-9);
  assert.ok(low.ampMax < high.ampMax);
  const pill = rothkoFieldParams('x', { width: 384, height: 24, shape: 'pill' });
  assert.equal(pill.shape, 'pill');
  assert.ok(pill.cornerRadiiPx.every((r) => r > 0));
  const seal = rothkoFieldParams('x', { width: 120, height: 120, shape: 'seal' });
  assert.equal(seal.shape, 'seal');

  const r1 = createPrng(12345);
  const r2 = createPrng(12345);
  for (let i = 0; i < 10; i += 1) {
    const v = r1();
    assert.equal(v, r2());
    assert.ok(v >= 0 && v < 1);
  }
  assert.equal(clamp(5, 0, 1), 1);
  assert.equal(clamp(-5, 0, 1), 0);
});

// ---------- Aspect-ratio invariance ----------

test('Rothko field geometry is aspect-ratio invariant with feathered margin inside the box', () => {
  const cases = [
    { label: '16:9 hero', opts: { width: 320, height: 180 } },
    { label: '1:1 tile', opts: { width: 200, height: 200 } },
    { label: '3:4 article', opts: { width: 180, height: 240 } },
    { label: '9:16 phone', opts: { width: 150, height: 267 } },
    { label: '18:1 pill', opts: { width: 384, height: 24, shape: 'pill' } },
    { label: '1:1 seal', opts: { width: 120, height: 120, shape: 'seal' } },
  ];
  for (const c of cases) {
    const spec = rothkoFieldParams(`aspect-${c.label}`, { ...c.opts, irregularity: 0.7 });
    const { width: w, height: h } = spec;
    // Center is fully opaque and inside; border is fully transparent so the feather margin sits inside.
    assert.ok(evalRothkoFieldAlpha(w / 2, h / 2, spec) > 0.99, `${c.label} center alpha`);
    assert.ok(evalRothkoFieldSDF(w / 2, h / 2, spec) < 0, `${c.label} center sdf`);
    for (let i = 0; i <= 20; i += 1) {
      const t = i / 20;
      for (const [px, py] of [
        [t * w, 0],
        [t * w, h],
        [0, t * h],
        [w, t * h],
      ]) {
        const a = evalRothkoFieldAlpha(px, py, spec);
        assert.ok(a >= 0 && a <= 1, `${c.label} alpha range at (${px},${py})=${a}`);
        assert.ok(a < 1e-4, `${c.label} border alpha at (${px},${py})=${a}`);
      }
    }
    for (const [px, py] of [[0, 0], [w, 0], [0, h], [w, h]]) {
      assert.ok(evalRothkoFieldAlpha(px, py, spec) < 1e-4, `${c.label} corner alpha`);
    }
    // Outside the box is always transparent.
    assert.equal(evalRothkoFieldAlpha(-10, h / 2, spec), 0);
    assert.equal(evalRothkoFieldAlpha(w + 10, h / 2, spec), 0);
    assert.equal(evalRothkoFieldAlpha(w / 2, -10, spec), 0);
    assert.equal(evalRothkoFieldAlpha(w / 2, h + 10, spec), 0);

    // Grid is finite, bounded and has a substantial opaque interior with a feathered skirt.
    const grid = sampleRothkoFieldGrid(spec, { cols: 40, rows: 30 });
    let min = Infinity;
    let max = -Infinity;
    for (const a of grid.alphas) {
      assert.ok(Number.isFinite(a) && a >= 0 && a <= 1, `${c.label} grid alpha`);
      min = Math.min(min, a);
      max = Math.max(max, a);
    }
    assert.ok(max > 0.99, `${c.label} max alpha`);
    assert.ok(grid.coverage > 0.25 && grid.coverage < 0.99, `${c.label} coverage=${grid.coverage}`);
    assert.ok(min < 0.2, `${c.label} has feathered edge samples`);
    assert.ok(Number.isFinite(evalRothkoFieldSDF(1, 1, spec)));
    assert.ok(evalRothkoFieldSDF(w - 1, h - 1, spec) > 0);

    // Seal corners are outside the ellipse.
    if (spec.shape === 'seal') {
      assert.equal(evalRothkoFieldAlpha(2, 2, spec), 0);
      assert.ok(evalRothkoFieldSDF(2, 2, spec) > 0);
    }
    // Pill (18:1) is rounded at its ends: near the extreme left edge midpoint alpha is near 0.
    if (spec.shape === 'pill') {
      assert.ok(evalRothkoFieldAlpha(0.5, h / 2, spec) < 0.05, 'pill left tip is feather-rounded');
    }
  }
});

test('resolveFieldGeometry derives the same bounds from a raw minimal spec', () => {
  const prepared = rothkoFieldParams('raw-spec', { width: 240, height: 120 });
  const raw = {
    width: 240,
    height: 120,
    featherPx: prepared.featherPx,
    harmonics: prepared.harmonics,
    bleed: prepared.bleed,
    cornerRadiiNorm: prepared.cornerRadiiNorm,
    shape: 'rect',
  };
  const resolved = resolveFieldGeometry(raw);
  assert.ok(Math.abs(resolved.innerHalfW - prepared.innerHalfW) < 1e-9);
  assert.ok(Math.abs(resolved.innerHalfH - prepared.innerHalfH) < 1e-9);
  assert.ok(evalRothkoFieldAlpha(120, 60, raw) > 0.99);
  assert.ok(evalRothkoFieldSDF(120, 60, raw) < 0);
  const bare = resolveFieldGeometry({ width: 200, height: 100 });
  assert.equal(bare.shape, 'rect');
  assert.ok(bare.featherPx > 0);
});

// ---------- OKLCH gamut & contrast ----------

test('OKLCH/OKLab/linear-sRGB conversions round-trip and gamut clamping stays in [0,1] without hue shift', () => {
  const samples = [
    { l: 0.627, c: 0.5, h: 29 }, // high chroma red hue
    { l: 0.866, c: 0.5, h: 143 },
    { l: 0.452, c: 0.5, h: 264 },
    { l: 0.7, c: 0.35, h: 80 },
    { l: 0.35, c: 0.3, h: 310 },
  ];
  for (const src of samples) {
    const mapped = gamutMapOklch(src);
    assertColorValid(mapped);
    assert.ok(mapped.chromaClamped, `chroma should clamp for ${JSON.stringify(src)}`);
    assert.ok(hueDelta(mapped.oklch.h, src.h) < 1e-6, 'gamut mapping must not shift hue');
    assert.ok(Math.abs(mapped.oklch.l - src.l) < 1e-9, 'gamut mapping keeps lightness');
    assert.ok(mapped.oklch.c <= src.c + 1e-9);
    // Round-trip the mapped sRGB through the full conversion chain.
    const lin = srgbToLinearRgb(mapped.rgb01);
    const lab = linearRgbToOklab(lin);
    const back = oklabToOklch(lab);
    assert.ok(Math.abs(back.l - mapped.oklch.l) < 2e-3);
    assert.ok(Math.abs(back.c - mapped.oklch.c) < 5e-3);
    assert.ok(hueDelta(back.h, mapped.oklch.h) < 1.5);
    assert.ok(oklabToLinearRgb(lab).r >= -1e-3 && oklabToLinearRgb(lab).r <= 1 + 1e-3);
    const srgbBack = linearRgbToSrgb(oklabToLinearRgb(oklchToOklab(mapped.oklch)));
    assert.ok(Math.abs(srgbBack.r - mapped.rgb01.r) < 5e-3);
    assert.ok(Math.abs(srgbBack.g - mapped.rgb01.g) < 5e-3);
    assert.ok(Math.abs(srgbBack.b - mapped.rgb01.b) < 5e-3);
  }

  // A low-chroma in-gamut color is returned untouched (no chroma clamp).
  const inGamut = gamutMapOklch({ l: 0.6, c: 0.02, h: 29 });
  assert.equal(inGamut.chromaClamped, false);
  assert.ok(Math.abs(inGamut.oklch.c - 0.02) < 1e-9);

  // l=0 and l=1 clamp chroma to zero/valid sRGB.
  for (const l of [0, 1, 1.2, -0.2]) {
    const m = gamutMapOklch({ l, c: 0.4, h: 40 });
    assertColorValid(m);
    assert.ok(m.rgb01.r >= 0 && m.rgb01.r <= 1);
  }
  const RGB = { r: 0.25, g: 0.6, b: 0.35 };
  const direct = oklabToOklch(linearRgbToOklab(srgbToLinearRgb(RGB)));
  const round = oklchToSrgb(direct);
  assert.ok(Math.abs(round.r - RGB.r) < 2e-3 && Math.abs(round.g - RGB.g) < 2e-3 && Math.abs(round.b - RGB.b) < 2e-3);
  assert.equal(rgb01ToHex({ r: 1, g: 0, b: 0 }), '#ff0000');
  assert.deepEqual(hexToRgb01('#00ff80'), { r: 0, g: 1, b: 128 / 255 });
  assert.equal(oklchToColor({ l: 0.5, c: 0, h: 0 }).hex, oklchToColor({ l: 0.5, c: 0, h: 200 }).hex);
});

test('sampleRothkoGamut respects monochrome, tonal, duotone and polychrome modes with valid bounds', () => {
  const digestA = rothkoFieldParams('gamut-content-a', { width: 200, height: 120 }).digest;
  const digestB = rothkoFieldParams('gamut-content-b', { width: 200, height: 120 }).digest;
  const baseSpec = {
    base: { l: 0.48, c: 0.12, h: 40 },
    range: { l: 0.16, c: 0.05, h: 18 },
    accentHueOffset: 150,
    substrate: 'linen',
  };

  for (const mode of ['monochrome', 'tonal', 'duotone', 'polychrome']) {
    const gamut = sampleRothkoGamut(digestA, { ...baseSpec, mode });
    assert.equal(gamut.mode, mode);
    assert.equal(gamut.digest, digestA);
    assert.equal(gamut.coats.length, 4);
    for (const coat of [gamut.undercoat, gamut.body, gamut.halo, gamut.band]) assertColorValid(coat, `${mode} coat`);
    assert.ok(gamut.ink.rgb01 && gamut.ink.rgb01.r >= 0 && gamut.ink.rgb01.r <= 1);
    assert.ok(gamut.ink.contrast >= 1 && gamut.ink.contrast <= 21);
    assert.equal(gamut.ink.meetsAA, gamut.ink.contrast >= 4.5);
    assert.ok(Math.abs(gamut.contrast.bodyInk - gamut.ink.contrast) < 1e-9);
    // Deterministic for the same digest.
    const again = sampleRothkoGamut(digestA, { ...baseSpec, mode });
    assert.deepEqual(again, gamut);
  }

  const mono = sampleRothkoGamut(digestA, { ...baseSpec, mode: 'monochrome' });
  for (const coat of [mono.undercoat, mono.body, mono.halo, mono.band]) {
    assert.ok(hueDelta(coat.oklch.h, baseSpec.base.h) < 1e-6, 'monochrome keeps one hue');
  }

  const tonal = sampleRothkoGamut(digestA, { ...baseSpec, mode: 'tonal' });
  for (const coat of [tonal.undercoat, tonal.body, tonal.halo, tonal.band]) {
    assert.ok(hueDelta(coat.oklch.h, baseSpec.base.h) <= baseSpec.range.h + 1e-6, `tonal hue within range: ${coat.oklch.h}`);
    assert.ok(coat.oklch.c <= baseSpec.base.c + baseSpec.range.c + 1e-6);
  }

  const duo = sampleRothkoGamut(digestA, { ...baseSpec, mode: 'duotone' });
  const secondaryHue = (baseSpec.base.h + baseSpec.accentHueOffset) % 360;
  assert.ok(hueDelta(duo.undercoat.oklch.h, baseSpec.base.h) <= baseSpec.range.h + 1e-6);
  assert.ok(hueDelta(duo.body.oklch.h, baseSpec.base.h) <= baseSpec.range.h + 1e-6);
  assert.ok(hueDelta(duo.halo.oklch.h, secondaryHue) <= baseSpec.range.h + 1e-6);
  assert.ok(hueDelta(duo.band.oklch.h, secondaryHue) <= baseSpec.range.h + 1e-6);
  assert.ok(hueDelta(duo.undercoat.oklch.h, duo.halo.oklch.h) > 20, 'duotone has two hue families');

  const poly = sampleRothkoGamut(digestA, { ...baseSpec, mode: 'polychrome' });
  const hues = [poly.undercoat.oklch.h, poly.body.oklch.h, poly.halo.oklch.h, poly.band.oklch.h];
  let distinctPairs = 0;
  for (let i = 0; i < hues.length; i += 1) {
    for (let j = i + 1; j < hues.length; j += 1) {
      if (hueDelta(hues[i], hues[j]) > 10) distinctPairs += 1;
    }
  }
  assert.ok(distinctPairs >= 3, `polychrome should spread hues, got ${hues.join(', ')}`);

  // Different digests produce different pigment choices.
  const gA = sampleRothkoGamut(digestA, { ...baseSpec, mode: 'tonal' });
  const gB = sampleRothkoGamut(digestB, { ...baseSpec, mode: 'tonal' });
  assert.notEqual(
    [gA.undercoat.hex, gA.body.hex, gA.halo.hex, gA.band.hex].join(),
    [gB.undercoat.hex, gB.body.hex, gB.halo.hex, gB.band.hex].join(),
  );

  // Every shipped preset produces valid colors in all modes.
  for (const [name, preset] of Object.entries(ROTHKO_GAMUT_PRESETS)) {
    for (const mode of ['monochrome', 'tonal', 'duotone', 'polychrome']) {
      const g = sampleRothkoGamut(digestB, { ...preset, mode });
      for (const coat of g.coats) assertColorValid(coat, `${name}/${mode}`);
      assert.ok(g.ink.contrast > 1);
    }
  }
  // Substrate and defaults are preserved.
  assert.equal(sampleRothkoGamut(digestA, {}).substrate, DEFAULT_GAMUT.substrate);
  assert.equal(sampleRothkoGamut(digestA, { mode: 'tonal', substrate: 'eink' }).substrate, 'eink');
  // Accepts raw content strings/bytes as digest input too.
  assert.equal(sampleRothkoGamut('hello').digest.length, 64);
});

test('WCAG contrast helpers and readable ink selection are accurate', () => {
  assert.ok(Math.abs(contrastRatio('#ffffff', '#000000') - 21) < 1e-6);
  assert.ok(Math.abs(contrastRatio('#fff', '#fff') - 1) < 1e-9);
  // #767676 on white is the classic WCAG AA boundary (~4.54:1).
  const gray = contrastRatio('#767676', '#ffffff');
  assert.ok(gray > 4.5 && gray < 4.6, `gray contrast ${gray}`);
  assert.ok(Math.abs(relativeLuminance('#ffffff') - 1) < 1e-6);
  assert.ok(Math.abs(relativeLuminance('#000000') - 0) < 1e-9);
  assert.ok(Number.isFinite(contrastRatio({ r: 0.2, g: 0.3, b: 0.4 }, [0.9, 0.9, 0.9])));

  const onDark = pickReadableInk('#2a0b0d');
  assert.equal(onDark.hex, '#f7f1e6');
  assert.ok(onDark.meetsAA && onDark.contrast >= 4.5);
  assert.ok(onDark.contrast === Math.max(onDark.light.contrast, onDark.dark.contrast));
  const onLight = pickReadableInk('#fbf1dc');
  assert.equal(onLight.hex, '#1a1210');
  assert.ok(onLight.meetsAAA);
  // Custom ink candidates are honored.
  const custom = pickReadableInk('#808080', { light: '#ffffff', dark: '#000000' });
  assert.ok(Math.abs(custom.contrast - contrastRatio('#808080', custom.hex)) < 1e-9);
});

// ---------- SVG mask & cache ----------

test('generateRothkoFieldPath and generateRothkoMaskSVG produce valid organic masks for img/video', () => {
  const specA = rothkoFieldParams('mask-content-a', { width: 320, height: 180 });
  const specB = rothkoFieldParams('mask-content-b', { width: 320, height: 180 });
  const traced = generateRothkoFieldPath(specA, { samplesPerEdge: 10 });
  assert.ok(traced.path.startsWith('M'));
  assert.ok(traced.path.endsWith('Z'));
  assert.equal(traced.path.match(/C/g).length, traced.points.length);
  assert.match(traced.filterId, /^rothko-feather-[0-9a-f]{8}$/);
  assert.ok(traced.filterDef.includes('<filter') && traced.filterDef.includes('<feGaussianBlur'));
  assert.ok(traced.svg.includes(`id="${traced.filterId}"`));
  assert.ok(traced.svg.includes(`fill="url(#${traced.filterId})"`) === false);
  for (const p of traced.points) {
    assert.ok(p.x >= 0 && p.x <= specA.width, `path x in bounds: ${p.x}`);
    assert.ok(p.y >= 0 && p.y <= specA.height, `path y in bounds: ${p.y}`);
  }

  const mask = generateRothkoMaskSVG(specA, { samplesPerEdge: 10 });
  assert.match(mask.svg, /^<svg xmlns="http:\/\/www\.w3\.org\/2000\/svg"/);
  assert.ok(mask.svg.includes(`width="${specA.width}"`) && mask.svg.includes(`height="${specA.height}"`));
  assert.ok(mask.svg.includes(`viewBox="0 0 ${specA.width} ${specA.height}"`));
  assert.ok(mask.svg.includes('<filter') && mask.svg.includes('<feGaussianBlur') && mask.svg.includes('<path'));
  assert.ok(mask.svg.includes('fill="#fff"'));
  assert.ok(mask.dataUri.startsWith('data:image/svg+xml;charset=utf-8,'));
  assert.ok(!mask.dataUri.includes('#'), 'data URI must encode # characters');
  assert.equal(decodeURIComponent(mask.dataUri.slice('data:image/svg+xml;charset=utf-8,'.length)), mask.svg);
  assert.equal(mask.cssMaskImage, `url("${mask.dataUri}")`);
  assert.ok(mask.cssMaskImage.startsWith('url("data:image/svg+xml'));
  assert.ok(mask.svg.length < 12000, `lightweight mask svg (${mask.svg.length} bytes)`);
  assert.ok(mask.dataUri.length < 20000, `lightweight data URI (${mask.dataUri.length} bytes)`);
  assert.equal(mask.width, 320);
  assert.equal(mask.height, 180);
  assert.equal(mask.filterId, traced.filterId);

  const maskB = generateRothkoMaskSVG(specB, { samplesPerEdge: 10 });
  assert.notEqual(mask.path, maskB.path);
  assert.ok(maskB.svg.length < 12000);

  // Stamp/pill masks use the same data-URI contract and stay inside bounds.
  const pill = rothkoFieldParams('pill-mask', { width: 384, height: 24, shape: 'pill' });
  const pillMask = generateRothkoMaskSVG(pill, { samplesPerEdge: 8 });
  assert.ok(pillMask.svg.startsWith('<svg'));
  assert.ok(pillMask.svg.length < 9000);
});

test('bounded LRU field cache hits, evicts and keys on quantized dimensions', () => {
  const cache = createFieldCache({ maxEntries: 3 });
  assert.equal(cache.maxEntries, 3);
  cache.set('a', 1);
  cache.set('b', 2);
  cache.set('c', 3);
  assert.equal(cache.size, 3);
  assert.equal(cache.get('a'), 1); // a becomes most recently used
  assert.equal(cache.get('missing'), undefined);
  cache.set('d', 4); // evicts b
  assert.equal(cache.size, 3);
  assert.equal(cache.keys().join(','), 'c,a,d');
  const stats = cache.stats;
  assert.equal(stats.hits, 1);
  assert.equal(stats.misses, 1);
  assert.equal(stats.evictions, 1);
  assert.equal(stats.maxEntries, 3);

  let computed = 0;
  cache.resetStats();
  const first = cache.getOrCompute('x', () => {
    computed += 1;
    return { value: 42 };
  });
  const second = cache.getOrCompute('x', () => {
    computed += 1;
    return { value: 99 };
  });
  assert.equal(computed, 1);
  assert.equal(first, second);
  assert.equal(first.value, 42);
  assert.equal(cache.stats.hits, 1);
  assert.equal(cache.stats.misses, 1);
  assert.equal(cache.delete('x'), true);
  assert.equal(cache.size, 2);

  // Strictly bounded under many inserts.
  for (let i = 0; i < 500; i += 1) cache.set(`k${i}`, i);
  assert.equal(cache.size, 3);
  assert.ok(cache.keys().every((k) => k.startsWith('k4')));
  cache.clear();
  assert.equal(cache.size, 0);

  // Quantized dimension keys: near-identical sizes share a bucket, different digests/gamuts do not.
  assert.equal(quantizeFieldDimension(321, 8), 320);
  assert.equal(quantizeFieldDimension(320, 8), 320);
  const k1 = makeFieldCacheKey('abc', 320, 180, 'tonal');
  const k2 = makeFieldCacheKey('abc', 321, 181, 'tonal');
  assert.equal(quantizeFieldDimension(320, 8), quantizeFieldDimension(321, 8));
  assert.equal(quantizeFieldDimension(180, 8), quantizeFieldDimension(181, 8));
  assert.equal(k1, k2);
  assert.notEqual(k1, makeFieldCacheKey('abd', 320, 180, 'tonal'));
  assert.notEqual(k1, makeFieldCacheKey('abc', 320, 180, 'monochrome'));
  assert.notEqual(makeFieldCacheKey('abc', 328, 180, 'tonal'), k1);

  // Repeated identical content/dimensions/gamut recompute zero times and stay bounded.
  const contentCache = createFieldCache({ maxEntries: 16 });
  let builds = 0;
  const keys = [];
  for (let i = 0; i < 100; i += 1) {
    const spec = rothkoFieldParams('cache-content', { width: 300, height: 200 });
    const gamut = sampleRothkoGamut(spec.digest, ROTHKO_GAMUT_PRESETS['rothko-triad-cinnabar']);
    const key = makeFieldCacheKey(spec.digest, spec.width, spec.height, gamut.mode);
    keys.push(key);
    contentCache.getOrCompute(key, () => {
      builds += 1;
      return { spec, gamut, mask: generateRothkoMaskSVG(spec) };
    });
  }
  assert.equal(builds, 1);
  assert.equal(new Set(keys).size, 1);
  assert.equal(contentCache.size, 1);
  assert.equal(contentCache.stats.hits, 99);
  assert.equal(contentCache.stats.misses, 1);
});

// ---------- WebGL2 shader contract ----------

function balanced(source, open, close) {
  let depth = 0;
  for (const ch of source) {
    if (ch === open) depth += 1;
    else if (ch === close) depth -= 1;
    if (depth < 0) return false;
  }
  return depth === 0;
}

test('WebGL2 GLSL shaders satisfy the GLSL ES 3.00 syntax and uniform contract', () => {
  for (const [name, src] of [['vertex', ROTHKO_VERTEX_SHADER], ['fragment', ROTHKO_FRAGMENT_SHADER]]) {
    assert.ok(src.startsWith('#version 300 es\n'), `${name} must start with #version 300 es`);
    assert.ok(src.includes('precision highp float;'), `${name} precision`);
    assert.ok(balanced(src, '{', '}'), `${name} braces balanced`);
    assert.ok(balanced(src, '(', ')'), `${name} parens balanced`);
    assert.ok(balanced(src, '[', ']'), `${name} brackets balanced`);
    assert.ok(!/\btexture2D\s*\(/.test(src), `${name} uses GLSL ES 3 texture()`);
    assert.ok(!/\bgl_FragColor\b/.test(src), `${name} no legacy gl_FragColor`);
    assert.ok(!/\b(attribute|varying)\b/.test(src), `${name} no legacy qualifiers`);
    assert.ok(!/uniform\s+\w+\s+\w+\s*=\s*/.test(src), `${name} uniform initializers are invalid in GLSL ES`);
  }

  // Vertex attribute + varyings.
  for (const attr of ROTHKO_ATTRIBUTE_NAMES) {
    assert.match(ROTHKO_VERTEX_SHADER, new RegExp(`\\bin\\s+\\w+\\s+${attr}\\s*;`));
  }
  assert.match(ROTHKO_VERTEX_SHADER, /\bout\s+vec2\s+vUv\s*;/);
  assert.match(ROTHKO_FRAGMENT_SHADER, /\bin\s+vec2\s+vUv\s*;/);
  assert.match(ROTHKO_FRAGMENT_SHADER, /\bout\s+vec4\s+fragColor\s*;/);
  assert.match(ROTHKO_VERTEX_SHADER, /gl_Position\s*=/);
  assert.match(ROTHKO_FRAGMENT_SHADER, /fragColor\s*=/);

  // Uniform declarations in fragment shader match the exported contract list exactly.
  const declared = [];
  for (const m of ROTHKO_FRAGMENT_SHADER.matchAll(/^\s*uniform\s+\w+\s+(\w+)(?:\[(\d+)\])?\s*;/gm)) {
    declared.push({ name: m[1], array: m[2] ? Number(m[2]) : 0 });
  }
  assert.deepEqual(
    declared.map((d) => d.name).sort(),
    [...ROTHKO_UNIFORM_NAMES].sort(),
    'fragment uniforms must match ROTHKO_UNIFORM_NAMES',
  );
  const byName = Object.fromEntries(declared.map((d) => [d.name, d]));
  assert.equal(byName.uHarmonics.array, 4);
  assert.equal(byName.uCoatLab.array, 4);
  assert.equal(byName.uMediaTex.array, 0);
  assert.match(ROTHKO_FRAGMENT_SHADER, /uniform\s+sampler2D\s+uMediaTex\s*;/);
  assert.match(ROTHKO_FRAGMENT_SHADER, /uniform\s+vec4\s+uHarmonics\[4\]\s*;/);
  assert.match(ROTHKO_FRAGMENT_SHADER, /uniform\s+vec3\s+uCoatLab\[4\]\s*;/);

  // Required shader features exist in source.
  assert.ok(ROTHKO_FRAGMENT_SHADER.includes('fieldAlpha'));
  assert.ok(ROTHKO_FRAGMENT_SHADER.includes('fieldSDF'));
  assert.ok(ROTHKO_FRAGMENT_SHADER.includes('oklabToLinearRgb'));
  assert.ok(ROTHKO_FRAGMENT_SHADER.includes('mediumGrain'));
  assert.ok(ROTHKO_FRAGMENT_SHADER.includes('uWorldOrigin + px'));
  assert.ok(ROTHKO_FRAGMENT_SHADER.includes('texture(uMediaTex'));
  assert.ok(ROTHKO_FRAGMENT_SHADER.includes('uHasMedia > 0.5'));
  assert.ok(ROTHKO_FRAGMENT_SHADER.includes('uBand'));
  assert.ok(ROTHKO_FRAGMENT_SHADER.includes('uCoatLab[3]'));
  assert.ok(ROTHKO_FRAGMENT_SHADER.includes('TAU'));
  assert.ok(/for\s*\(\s*int\s+i\s*=\s*0\s*;\s*i\s*<\s*4\s*;/.test(ROTHKO_FRAGMENT_SHADER));
  assert.equal(MEDIUM_IDS.linen, 1);
  assert.equal(MEDIUM_IDS.eink, 4);

  // Geometry SDF constants used by the shader agree with JS (same harmonic loop, insets).
  const spec = rothkoFieldParams('shader-contract', { width: 300, height: 180 });
  assert.ok(spec.harmonics.length <= 4);
  assert.ok(Number.isFinite(spec.innerHalfW) && Number.isFinite(spec.innerHalfH));
  assert.equal(spec.cornerRadiiPx.length, 4);

  // Renderer API guards without a DOM.
  assert.equal(typeof createRothkoWebGLRenderer, 'function');
  assert.throws(() => createRothkoWebGLRenderer(null), TypeError);
});

// ---------- Cross-surface parity: frontend/src/lib/surface and mobile/AutoradioLab/rothko-field.ts ----------

test('canonical frontend surface and Exact rothko-field.ts agree byte-for-byte on digest, gamut and organic geometry', async () => {
  const mobile = await import('../../mobile/AutoradioLab/rothko-field.ts');

  // SHA-256, fieldIdentity and the single-tone neighbouring families.
  for (const input of ['', 'abc', 'Rothko ✓ 色', 'texture:doc-9@rev-2']) {
    assert.equal(mobile.sha256Hex(input), sha256Hex(input), `sha256Hex(${input})`);
    assert.equal(mobile.fieldIdentity(input), fieldIdentity(input), `fieldIdentity(${input})`);
  }
  assert.deepEqual(
    Object.fromEntries(Object.entries(ROTHKO_NEIGHBOR_FAMILIES).map(([k, list]) => [k, list.map((f) => ({ ...f }))])),
    JSON.parse(JSON.stringify(mobile.ROTHKO_NEIGHBOR_FAMILIES)),
  );
  const identities = ['politico.com', 'reuters.com', 'apnews.com', 'texture:doc-1@r2', 'host-7.example'];
  for (const preset of ['rothko-triad-cinnabar', 'rothko-daylight-ochre']) {
    for (const id of identities) {
      const f = selectIdentityGamut(id, preset);
      const m = mobile.selectIdentityGamut(id, preset);
      assert.equal(m.name, f.name);
      assert.deepEqual({ base: f.base, range: f.range, mode: f.mode }, { base: m.base, range: m.range, mode: m.mode });
    }
  }

  // OKLCH gamut sampling matches coat-for-coat, including the four single-tone coats.
  for (const id of identities) {
    const gain = selectIdentityGamut(id, 'rothko-triad-cinnabar');
    const spec = rothkoFieldParams(`parity quote for ${id}`, { width: 320, height: 200, shape: 'rect', irregularity: 0.65, identityBytes: fieldIdentity(id) });
    const specM = mobile.rothkoFieldParams(`parity quote for ${id}`, { width: 320, height: 200, shape: 'rect', irregularity: 0.65, identityBytes: mobile.fieldIdentity(id) });
    assert.equal(specM.digest, spec.digest);
    assert.equal(specM.seed, spec.seed);
    assert.deepEqual(specM.harmonics, spec.harmonics);
    assert.deepEqual(specM.cornerRadiiPx, spec.cornerRadiiPx);
    assert.deepEqual(specM.cornerOffsets, spec.cornerOffsets);
    assert.deepEqual(specM.bleed, spec.bleed);
    assert.deepEqual(specM.coatOffsets, spec.coatOffsets);
    assert.equal(specM.insetPx, spec.insetPx);
    assert.equal(specM.innerHalfW, spec.innerHalfW);
    assert.equal(specM.innerHalfH, spec.innerHalfH);

    const g = sampleRothkoGamut(spec.digest, gain);
    const gm = mobile.sampleRothkoGamut(specM.digest, mobile.selectIdentityGamut(id, 'rothko-triad-cinnabar'));
    for (const k of ['undercoat', 'body', 'halo', 'band']) {
      assert.equal(gm[k].hex, g[k].hex, `${id} ${k} hex`);
      assert.ok(Math.abs(gm[k].oklch.l - g[k].oklch.l) < 1e-12);
      assert.ok(Math.abs(gm[k].oklch.c - g[k].oklch.c) < 1e-12);
      assert.ok(Math.abs(gm[k].oklch.h - g[k].oklch.h) < 1e-12);
    }

    // Organic Catmull-Rom cubic Bézier path and feather filter definition are identical.
    const traced = generateRothkoFieldPath(spec, { samplesPerEdge: 12, precision: 1 });
    const tracedM = mobile.generateRothkoFieldPath(specM, { samplesPerEdge: 12, precision: 1 });
    assert.equal(tracedM.path, traced.path, `${id} organic path`);
    assert.equal(tracedM.d, traced.d);
    assert.equal(tracedM.filterId, traced.filterId);
    assert.equal(tracedM.filterDef, traced.filterDef);
    assert.equal(tracedM.svg, traced.svg);
    assert.deepEqual(tracedM.points, traced.points);
    assert.equal(mobile.generateRothkoUndercoatPath(specM, { samplesPerEdge: 24, precision: 1 }), generateRothkoUndercoatPath(spec, { samplesPerEdge: 24, precision: 1 }));
  }
  for (const [w, h] of [[640, 220], [720, 900]]) {
    const spec = rothkoFieldParams(`aspect parity ${w}`, { width: w, height: h, shape: 'rect', irregularity: 0.65, identityBytes: 'politico.com' });
    const specM = mobile.rothkoFieldParams(`aspect parity ${w}`, { width: w, height: h, shape: 'rect', irregularity: 0.65, identityBytes: 'politico.com' });
    const traced = generateRothkoFieldPath(spec, { samplesPerEdge: 24, precision: 1 });
    const tracedM = mobile.generateRothkoFieldPath(specM, { samplesPerEdge: 24, precision: 1 });
    assert.equal(tracedM.path, traced.path, `${w}x${h} organic path`);
    assert.equal(tracedM.filterDef, traced.filterDef, `${w}x${h} filter def`);
    assert.deepEqual(tracedM.points, traced.points);
    assert.equal(mobile.generateRothkoUndercoatPath(specM, { samplesPerEdge: 24, precision: 1 }), generateRothkoUndercoatPath(spec, { samplesPerEdge: 24, precision: 1 }));
  }
  // Daylight luminous undercoat parity between the Svelte surface and the Exact port.
  {
    const digest = rothkoFieldParams('daylight parity', { width: 640, height: 220, irregularity: 0.65 }).digest;
    const ink = hexToRgb01('#2B0709');
    const f = fitGamutToInks(digest, 'rothko-daylight-ochre', [ink]);
    const m = mobile.fitGamutToInks(digest, 'rothko-daylight-ochre', [ink]);
    assert.equal(m.gamut.undercoat.hex, f.gamut.undercoat.hex);
    assert.equal(m.gamut.body.hex, f.gamut.body.hex);
    assert.deepEqual(m.gamut.coats.map((c) => c.hex), f.gamut.coats.map((c) => c.hex));
  }
});


// ---------- Content-addressed painterly silhouette quality & text containment ----------

const pathCoords = (path) => {
  const nums = [...path.matchAll(/-?\d+(?:\.\d+)?/g)].map((m) => Number(m[0]));
  const pts = [];
  for (let i = 0; i + 1 < nums.length; i += 2) pts.push({ x: nums[i], y: nums[i + 1] });
  return pts;
};
const insidePoly = (x, y, pts) => {
  let inside = false;
  for (let i = 0, j = pts.length - 1; i < pts.length; j = i++) {
    const xi = pts[i].x, yi = pts[i].y, xj = pts[j].x, yj = pts[j].y;
    if ((yi > y) !== (yj > y) && x < ((xj - xi) * (y - yi)) / (yj - yi) + xi) inside = !inside;
  }
  return inside;
};
const minDistToPoly = (x, y, pts) => {
  let best = Infinity;
  for (let i = 0; i < pts.length; i += 1) {
    const a = pts[i], b = pts[(i + 1) % pts.length];
    const dx = b.x - a.x, dy = b.y - a.y;
    const l2 = dx * dx + dy * dy;
    let t = l2 ? ((x - a.x) * dx + (y - a.y) * dy) / l2 : 0;
    t = Math.max(0, Math.min(1, t));
    const d = Math.hypot(x - (a.x + t * dx), y - (a.y + t * dy));
    if (d < best) best = d;
  }
  return best;
};
const edgeUndulation = (points, width, height) => {
  const pp = (values) => Math.max(...values) - Math.min(...values);
  const top = points.filter((p) => p.x > width * 0.12 && p.x < width * 0.88 && p.y < height / 2).map((p) => p.y);
  const bottom = points.filter((p) => p.x > width * 0.12 && p.x < width * 0.88 && p.y > height / 2).map((p) => p.y);
  const left = points.filter((p) => p.y > height * 0.12 && p.y < height * 0.88 && p.x < width / 2).map((p) => p.x);
  const right = points.filter((p) => p.y > height * 0.12 && p.y < height * 0.88 && p.x > width / 2).map((p) => p.x);
  return { top: pp(top), bottom: pp(bottom), left: pp(left), right: pp(right) };
};

test('B3 every field has visible edge undulation, corner asymmetry and content-distinct silhouettes', () => {
  for (const box of [{ width: 640, height: 220 }, { width: 720, height: 900 }]) {
    for (const id of ['politico.com', 'reuters.com', 'apnews.com', 'texture:doc-1']) {
      for (let i = 0; i < 4; i += 1) {
        const content = `quote-${i}`;
        const spec = rothkoFieldParams(content, { width: box.width, height: box.height, shape: 'rect', irregularity: 0.65, identityBytes: fieldIdentity(id) });
        const traced = generateRothkoFieldPath(spec, { samplesPerEdge: 24, precision: 1 });
        const edge = edgeUndulation(traced.points, box.width, box.height);
        for (const side of ['top', 'bottom', 'left', 'right']) {
          assert.ok(edge[side] > 4, `${box.width}x${box.height} ${id} ${content} ${side} pp=${edge[side]}`);
        }
        const dxs = spec.cornerOffsets.map((c) => c.dx);
        const dys = spec.cornerOffsets.map((c) => c.dy);
        assert.ok(Math.max(...dxs) - Math.min(...dxs) > 4, `${id} corner X cant`);
        assert.ok(Math.max(...dys) - Math.min(...dys) > 4, `${id} corner Y cant`);
        const radii = spec.cornerRadiiPx;
        assert.ok(Math.max(...radii) - Math.min(...radii) > 2, `${id} distinct corner radii`);
        const otherSpec = rothkoFieldParams(`${content} altered`, { width: box.width, height: box.height, shape: 'rect', irregularity: 0.65, identityBytes: fieldIdentity(id) });
        const other = generateRothkoFieldPath(otherSpec, { samplesPerEdge: 24, precision: 1 });
        assert.equal(other.points.length, traced.points.length);
        let maxDelta = 0;
        for (let k = 0; k < traced.points.length; k += 1) {
          const a = traced.points[k], b = other.points[k];
          maxDelta = Math.max(maxDelta, Math.hypot(a.x - b.x, a.y - b.y));
        }
        const blur = (1.0 + 0.4 * 0.65) * Math.max(0.35, Math.min(1, Math.min(box.width, box.height) / 220));
        assert.ok(maxDelta > 4 * blur, `${id} silhouette delta ${maxDelta} vs blur ${blur}`);
        assert.notEqual(other.path, traced.path);
      }
    }
  }
});

test('B2 the feathered organic contour encloses the text padding at every card size and the undercoat halo never clips', () => {
  const boxes = [
    { box: { width: 640, height: 220 }, w: 320, h: 120, padT: 34, padL: 30 },
    { box: { width: 640, height: 220 }, w: 480, h: 180, padT: 42, padL: 42 },
    { box: { width: 640, height: 220 }, w: 680, h: 220, padT: 42, padL: 42 },
    { box: { width: 720, height: 900 }, w: 680, h: 620, padT: 56, padL: 54 },
    { box: { width: 720, height: 900 }, w: 680, h: 1000, padT: 56, padL: 54 },
    { box: { width: 720, height: 900 }, w: 840, h: 900, padT: 56, padL: 54 },
    { box: { width: 720, height: 900 }, w: 320, h: 1200, padT: 56, padL: 30 },
  ];
  for (const id of ['politico.com', 'reuters.com', 'apnews.com', 'texture:doc-1']) {
    for (let i = 0; i < 3; i += 1) {
      const content = `quote-${i}`;
      for (const b of boxes) {
        const spec = rothkoFieldParams(content, { width: b.box.width, height: b.box.height, shape: 'rect', irregularity: 0.65, identityBytes: fieldIdentity(id) });
        const traced = generateRothkoFieldPath(spec, { samplesPerEdge: 24, precision: 1 });
        const pts = traced.points;
        for (const pt of pts) {
          assert.ok(pt.x > 0.5 && pt.x < b.box.width - 0.5 && pt.y > 0.5 && pt.y < b.box.height - 0.5);
        }
        const irr = spec.irregularity;
        const fs = Math.max(0.35, Math.min(1, Math.min(b.box.width, b.box.height) / 220));
        const dispScale = Math.max(0.6, Math.min(4, (1.8 + 1.2 * irr) * fs));
        const blur = Math.max(0.2, (1.0 + 0.4 * irr) * fs);
        const haloBlur = Math.max(0.2, (1.5 + 0.5 * irr) * fs);
        const f = dispScale / 2 + 3 * blur;
        const sx = b.w / b.box.width;
        const sy = b.h / b.box.height;
        const x0 = b.padL / sx, x1 = b.box.width - b.padL / sx;
        const y0 = b.padT / sy, y1 = b.box.height - b.padT / sy;
        for (let t = 0; t <= 20; t += 1) {
          const u = t / 20;
          for (const [x, y] of [[x0 + (x1 - x0) * u, y0], [x0 + (x1 - x0) * u, y1], [x0, y0 + (y1 - y0) * u], [x1, y0 + (y1 - y0) * u]]) {
            assert.ok(insidePoly(x, y, pts), `${b.w}x${b.h} ${id} padding point outside contour`);
            assert.ok(minDistToPoly(x, y, pts) - f > 1, `${b.w}x${b.h} ${id} feathered contour reaches padding`);
          }
        }
        const under = pathCoords(generateRothkoUndercoatPath(spec, { samplesPerEdge: 24, precision: 1 }));
        const haloReach = 3 * haloBlur + dispScale / 2;
        for (const pt of under) {
          assert.ok(
            pt.x > haloReach && pt.x < b.box.width - haloReach && pt.y > haloReach && pt.y < b.box.height - haloReach,
            `${b.w}x${b.h} undercoat halo clipped at (${pt.x},${pt.y})`,
          );
        }
      }
    }
  }
});

test('Daylight undercoat is a warm luminous veil close to body lightness, not a murky grey shadow', () => {
  const daylightInk = hexToRgb01('#2B0709');
  for (let i = 0; i < 12; i += 1) {
    const spec = rothkoFieldParams(`daylight-${i}`, { width: 640, height: 220, irregularity: 0.65 });
    const day = fitGamutToInks(spec.digest, 'rothko-daylight-ochre', [daylightInk]);
    assert.ok(day.gamut.body.oklch.l >= 0.62);
    assert.ok(day.gamut.undercoat.oklch.l > day.gamut.body.oklch.l, 'edge veil is luminous, never darker/greyer');
    assert.ok(day.gamut.undercoat.oklch.l - day.gamut.body.oklch.l < 0.05, 'edge veil stays close to body lightness');
    assert.ok(day.gamut.undercoat.oklch.l > 0.7, 'edge veil is a light tint');
    assert.ok(hueDelta(day.gamut.undercoat.oklch.h, day.gamut.body.oklch.h) < 1, 'edge veil keeps the warm family hue');
    assert.ok(day.worst >= FIELD_MIN_CONTRAST);
    const dark = fitGamutToInks(spec.digest, 'rothko-triad-cinnabar', [hexToRgb01('#F7F1E6')]);
    assert.ok(dark.gamut.undercoat.oklch.l < dark.gamut.body.oklch.l, 'dark Rothko keeps its deep undercoat');
  }
});
