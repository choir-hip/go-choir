import assert from 'node:assert/strict';
import test from 'node:test';
import {
  sha256Bytes,
  fieldSeed,
  rothkoGround,
  sha256Hex,
  bytesToHex,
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
  FIELD_MIN_CONTRAST,
  fitGamutToInks,
  quantizeFieldDimension,
  makeFieldCacheKey,
  createFieldCache,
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



// ---------- Aspect-ratio invariance ----------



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
    const spec = { digest: sha256Hex(`parity quote for ${id}`) };
    const specM = { digest: mobile.sha256Hex(`parity quote for ${id}`) };
    assert.equal(mobile.fieldSeed('q', id), fieldSeed('q', id));

    const g = sampleRothkoGamut(spec.digest, gain);
    const gm = mobile.sampleRothkoGamut(specM.digest, mobile.selectIdentityGamut(id, 'rothko-triad-cinnabar'));
    for (const k of ['undercoat', 'body', 'halo', 'band']) {
      assert.equal(gm[k].hex, g[k].hex, `${id} ${k} hex`);
      assert.ok(Math.abs(gm[k].oklch.l - g[k].oklch.l) < 1e-12);
      assert.ok(Math.abs(gm[k].oklch.c - g[k].oklch.c) < 1e-12);
      assert.ok(Math.abs(gm[k].oklch.h - g[k].oklch.h) < 1e-12);
    }

  }
  // The contour and every coat, at the sizes both surfaces use.
  for (const [w, h] of [[8, 8], [108, 52], [350, 56], [340, 380], [960, 640]]) {
    for (const id of identities) {
      assert.deepEqual(mobile.rothkoGround(`q ${id}`, w, h, { identity: id }), rothkoGround(`q ${id}`, w, h, { identity: id }), `${w}x${h} ${id}`);
    }
  }
  // Daylight luminous undercoat parity between the Svelte surface and the Exact port.
  {
    const digest = sha256Hex('daylight parity');
    const ink = hexToRgb01('#2B0709');
    const f = fitGamutToInks(digest, 'rothko-daylight-ochre', [ink]);
    const m = mobile.fitGamutToInks(digest, 'rothko-daylight-ochre', [ink]);
    assert.equal(m.gamut.undercoat.hex, f.gamut.undercoat.hex);
    assert.equal(m.gamut.body.hex, f.gamut.body.hex);
    assert.deepEqual(m.gamut.coats.map((c) => c.hex), f.gamut.coats.map((c) => c.hex));
  }
});


test('Daylight undercoat is a warm luminous veil close to body lightness, not a murky grey shadow', () => {
  const daylightInk = hexToRgb01('#2B0709');
  for (let i = 0; i < 12; i += 1) {
    const spec = { digest: sha256Hex(`daylight-${i}`) };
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
