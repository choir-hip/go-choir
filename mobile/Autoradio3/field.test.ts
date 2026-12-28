import { test, expect } from 'bun:test'
import { fieldLayers } from './app.ts'
import { rothkoGround } from '../AutoradioLab/rothko-field.ts'

// Failures: page texture alone, one stretched contour, a different seed,
// or a dependency on the signed-in client's API in the clean renderer.
test('on-air field follows the Exact 2 contour at each measured size', () => {
  for (const w of [288,358,700]) {
    const expected = rothkoGround('radio-onair-stage',w,420)
    const layers = fieldLayers('radio-onair-stage',w,420)
    expect(layers.map(l=>l.d)).toEqual(expected.coats.slice(0,9).map(c=>c.d))
    expect(layers[0].view).toBe(`0 0 ${expected.fullWidth} ${expected.fullHeight}`)
  }
})
