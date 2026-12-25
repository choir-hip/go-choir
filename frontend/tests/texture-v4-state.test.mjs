// node --test frontend/tests/texture-v4-state.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { stateAt } from '../src/packages/texture/texture-v4-state.js';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const goldenPath = join(root, '..', 'mobile', 'fixtures', 'texture-v2', 'v4-state-eval.json');
const fixture = JSON.parse(readFileSync(goldenPath, 'utf8'));

test('web stateAt matches mobile/fixtures/texture-v2/v4-state-eval.json bit-for-bit', () => {
  assert.ok(fixture.scenes.length > 0);
  for (const sc of fixture.scenes) {
    for (const tc of sc.cases) {
      const got = stateAt(sc.scene, tc.frame);
      assert.deepEqual(got, tc.want, `${sc.name}/${tc.name}`);
      assert.ok(Object.is(got.progress, tc.want.progress), `${sc.name}/${tc.name}: progress bits differ`);
    }
  }
});

test('web stateAt ignores non-finite param overrides', () => {
  const got = stateAt({
    id: 'sc-nf',
    fps: 10,
    duration_frames: 20,
    cues: [{
      id: 'q1',
      start_frame: 0,
      end_frame: 20,
      target_block_id: 's1',
      spoken_text: 'Check.',
      param_overrides: [
        { name: 'nan', value: Number.NaN },
        { name: 'pinf', value: Number.POSITIVE_INFINITY },
        { name: 'ninf', value: Number.NEGATIVE_INFINITY },
        { name: 'ok', value: 42 },
      ],
    }],
  }, 5);
  assert.deepEqual(got.param_values, { ok: 42 });
});
