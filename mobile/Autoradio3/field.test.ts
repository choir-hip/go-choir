import { test, expect } from 'bun:test'
import { fieldLayers } from './app.ts'
import { rothkoGround } from '../AutoradioLab/rothko-field.ts'

// Failures: page texture alone, one stretched contour, a different seed,
// or a dependency on the signed-in client's API in the clean renderer.
test('on-air field follows the Exact 2 contour at each measured size', () => {
  for (const w of [288,358,358.2,700]) {
    const expected = rothkoGround('radio-onair-stage',Math.ceil(w/4)*4,420)
    const layers = fieldLayers('radio-onair-stage',w,419.5)
    expect(layers.map(l=>l.d)).toEqual(expected.coats.slice(0,9).map(c=>c.d))
    expect(layers[0].view).toBe(`0 0 ${expected.fullWidth} ${expected.fullHeight}`)
  }
})

import { groundPaint } from '../AutoradioLab/rothko-field.ts'
import { brushPaint } from '../AutoradioLab/rothko-brush.ts'
import night from '../AutoradioLab/themes/rothko.json'
import day from '../AutoradioLab/themes/rothko-daylight.json'
test('card wash uses the shared clip, seeded tiles and contrast gate', () => {
  for (const {colors} of [night,day]) {
    const g = groundPaint('launcher-key-card|360x420')
    const ink = [colors.fg,colors.muted,colors.accent,colors.accent2,colors.onAccent,colors.success,colors.danger].join(';')
    const first = fieldLayers('launcher-key-card',358,420,colors.paper2,ink,false)[0]
    expect(first.clip).toBe(g.clip)
    expect(first.px).toBe(g.bleed+g.px)
    expect(first.pigment).toBe(brushPaint(colors.paper2+'|'+first.under+'|'+ink,{}).pigment)
    expect(fieldLayers('launcher-key-card',358,420,colors.paper2,ink,true)[0].pigment).toBe('')
  }
})

test('short and full fields paint every shared coat with an opaque body', () => {
  for (const h of [32,52,60,420]) {
    const g = groundPaint('x|360x'+h)
    const layers = fieldLayers('x',360,h,night.colors.paper2,night.colors.fg,false,night.colors.paper)
    expect(layers.map(c=>c.alpha)).toEqual(g.coats.map(c=>c.opacity))
    expect(layers.findLast(c=>c.alpha===1)?.ink).toBe(night.colors.paper2)
  }
})
