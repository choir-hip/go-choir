import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { stateAt, type ResolvedScene } from './texture-v4-state.ts';

type GoldenFile = {
  scenes: {
    name: string;
    scene: ResolvedScene;
    cases: { name: string; frame: number; want: Record<string, unknown> }[];
  }[];
};

const GOLDEN = join(import.meta.dir, '../fixtures/texture-v2/v4-state-eval.json');
const fixture: GoldenFile = JSON.parse(readFileSync(GOLDEN, 'utf8'));

describe('Exact TS stateAt matches mobile/fixtures/texture-v2/v4-state-eval.json bit-for-bit', () => {
  test('fixture holds scenes', () => expect(fixture.scenes.length).toBeGreaterThan(0));
  for (const sc of fixture.scenes) {
    for (const tc of sc.cases) {
      test(`${sc.name}/${tc.name}`, () => {
        const got = stateAt(sc.scene, tc.frame);
        expect(got).toEqual(tc.want as typeof got);
        expect(Object.is(got.progress, tc.want.progress)).toBe(true);
      });
    }
  }
  test('ignores non-finite overrides and tolerates missing cues / null overrides', () => {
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
          null as unknown as { name: string; value: number },
          { name: 'nan', value: Number.NaN },
          { name: 'pinf', value: Number.POSITIVE_INFINITY },
          { name: 'ninf', value: Number.NEGATIVE_INFINITY },
          { name: 'ok', value: 42 },
        ],
      }],
    }, 5);
    expect(got.param_values).toEqual({ ok: 42 });
    expect(stateAt({ id: 'empty', fps: 10, duration_frames: 10, cues: undefined as unknown as [] }, 0).active_cue_id).toBe('');
  });
});
