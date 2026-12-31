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
    expect(layers[0].width).toBe(w + 2 * expected.bleed)
    expect(layers[0].height).toBe(419.5 + 2 * expected.bleed)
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

import { pageCoats } from './app.ts'
test('page paints the Exact 2 ground in order and respects reduced transparency', () => {
  for (const {colors:c} of [night,day]) {
    const inks=[c.fg,c.muted,c.accent,c.accent2,c.onAccent,c.success,c.danger].join(';')
    expect(pageCoats(c.paper,c.paper2,inks,false)).toEqual(brushPaint(c.paper+'|'+c.paper2+'|ground',c).coats)
    expect(pageCoats(c.paper,c.paper2,inks,true)).toEqual([])
  }
})

import { groundTones } from '../AutoradioLab/rothko-field.ts'
test('launcher and bar use shared veil geometry, contrast and brush colors', () => {
  for (const {colors:c} of [night,day]) {
    const inks=[c.fg,c.muted,c.accent,c.accent2,c.onAccent,c.success,c.danger].join(';')
    const tones=groundTones(c)
    for (const [seed,room,h] of [['bar','~14x8',80],['launcher-layer','~20x12',540]] as const) {
      const g=groundPaint(seed+'|392x'+h+room)
      const layers=fieldLayers(seed,390,h,c.paper2,inks,false,c.paper)
      const under=g.warm ? tones.deepWarm : tones.deep
      expect(layers.map(l=>[l.ink,l.alpha,l.d===g.coats[l.id]?.d])).toEqual(g.coats.map(coat=>[
        coat.role==='body'?c.paper:coat.role==='halo'?tones.halo:under,tones.veil[coat.id]??coat.opacity,true]))
      expect(layers[0].pigment).toBe(brushPaint(c.paper+'|'+under+'|',c).pigment)
      const flat=fieldLayers(seed,390,h,c.paper2,inks,true,c.paper)
      expect(flat[0].pigment).toBe('')
      expect(flat[0].d).toBe(groundPaint(seed+'|392x'+h).coats[0].d)
    }
  }
})

test('Paper scrolls vertically while its sections keep their horizontal viewport', async () => {
  const ui = await Bun.file(import.meta.dir + '/app.contract').text()
  expect(ui).toMatch(/scroll .*testId="paper-page" overflow-x="hidden" overflow-y="auto"/)
  expect(ui).toMatch(/scroll testId="paper-sections".*overflow-x="auto" overflow-y="hidden"/)
})

test('Settings previews paint the sample palette and use editorial type', async () => {
  const ui = await Bun.file(import.meta.dir + '/app.contract').text()
  expect(ui).toContain('layers=card.layers')
  expect(ui).toContain('text card.name class=settingsRead')
  expect(ui).toContain('tag="settings-voice-field"')
})

// A short summary must never replace a matching full story or borrow another revision.
test('the deck reads the same public revision as the Reader, even without spans', async () => {
  const {narrationTexts} = await import('./app.ts')
  const route = '/pub/texture/story-pub0123456789'
  const track = {route, articleRevision:4, record:'', title:'Title', dek:'Summary'}
  const view = {route:{bare:route,permalink:route+'/v4',state:'active'},publication:{title:'Title',state:'published'},
    version:{revision:4},artifact:{content:'Full report. More reporting.',render_model:[]}}
  expect(narrationTexts([track],[view])[0]).toContain('Full report.')
  for (const bad of [{...view,version:{revision:5}},{...view,publication:{state:'withdrawn'}},{...view,route:{...view.route,bare:'/other'}}]) {
    expect(narrationTexts([track],[bad])).toEqual([''])
  }
})

test('generated Settings keeps Web labels and all hosts retain editorial deletion copy', async () => {
  const fs = await import('node:fs')
  const path = await import('node:path')
  const os = await import('node:os')
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'settings-contract-'))
  try {
    for (const flags of [['--web'], [], ['--android-serif']]) {
      const file = path.join(dir, 'app.contract')
      fs.copyFileSync(import.meta.dir + '/app.contract', file)
      const result = Bun.spawnSync(['bun', import.meta.dir + '/theme-data.mjs', file, ...flags])
      expect(result.exitCode).toBe(0)
      const ui = fs.readFileSync(file, 'utf8').split('\n')
      for (const paragraph of ['You lose access', 'Published stories remain', 'Removal waits']) {
        expect(ui.find(line => line.includes('text "' + paragraph))).toContain('class=')
      }
      expect(ui.find(line => line.includes('text (card == "rothko-daylight" ? "Rothko Daylight"'))?.includes('class=')).toBe(!flags.includes('--web'))
    }
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})
