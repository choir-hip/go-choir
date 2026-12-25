// The landing page's field (frontend/src/lib/surface) and the app's (rothko-field.ts) are one generator in two files. Failure list:
//  P1 a digest, a tonal family or a coat's colour differs between them.
//  P2 a contour differs at any size, so the same story has two shapes.
// It lives here and not under `node --test` because only bun loads the app's TypeScript as it is.
import assert from 'node:assert/strict';
import { test } from 'bun:test';
import * as mobile from './rothko-field.ts';
// @ts-ignore plain JavaScript modules
import { ROTHKO_NEIGHBOR_FAMILIES, fieldIdentity, fieldSeed, fitGamutToInks, hexToRgb01, rothkoGround, sampleRothkoGamut, selectIdentityGamut, sha256Hex } from '../../frontend/src/lib/surface/index.js';

test('canonical frontend surface and Exact rothko-field.ts agree byte-for-byte on digest, gamut and contour', () => {
  // SHA-256, fieldIdentity and the single-tone neighbouring families.
  for (const input of ['', 'abc', 'Rothko ✓ 色', 'texture:doc-9@rev-2']) {
    assert.equal(mobile.sha256Hex(input), sha256Hex(input), `sha256Hex(${input})`);
    assert.equal(mobile.fieldIdentity(input), fieldIdentity(input), `fieldIdentity(${input})`);
  }
  assert.deepEqual(
    Object.fromEntries(Object.entries(ROTHKO_NEIGHBOR_FAMILIES).map(([k, list]) => [k, list.map((f: any) => ({ ...f }))])),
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
    for (const k of ['undercoat', 'body', 'halo', 'band'] as const) {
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
      assert.deepEqual(mobile.rothkoGround(`q ${id}`, w, h, { identity: id, tier: 1 }), rothkoGround(`q ${id}`, w, h, { identity: id, tier: 1 }), `tier 1 ${w}x${h} ${id}`);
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
    assert.deepEqual(m.gamut.coats.map((c: any) => c.hex), f.gamut.coats.map((c: any) => c.hex));
  }
});
