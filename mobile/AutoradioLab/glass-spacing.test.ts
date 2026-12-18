// Owner UI polish rulings on Autoradio Build 5 (2026-12-18):
//  G1 no double top safe-area: inside a full-bleed native scroll the scroller already clears the band, so its content column uses
//     var(--exact-safe-area-inset-top, 0px) (0 on native, still the document inset on web), never env(safe-area-inset-top) again.
//  G2 tighter bottom dock clearance: the floating lens sits 14pt from the bottom on a home-indicator iPhone (10pt floor elsewhere),
//     and the end-of-scroll BarClear and content-row clearance follow it without leaving a dead tail.
//  G3 true native Liquid Glass: the lens and Layer use Exact's "glass"/"glass-clear" material with uniform four-corner radius
//     (so UIGlassEffect clips cleanly with no corner triangles), the optional wash is exactly th.lensWash (0 for native glass),
//     and there is no opaque frost gradient or heavy inner white stroke over the glass.
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';

const lab = import.meta.dir;
const read = (f: string): string => readFileSync(join(lab, f), 'utf8');
const count = (s: string, needle: string): number => s.split(needle).length - 1;

describe('G1 no double top safe area inside full-bleed scrollers', () => {
  const localTop = 'padding-top="calc(var(--exact-safe-area-inset-top, 0px) + 6px)"';
  test('radio and paper content columns use the local safe-area inset', () => {
    expect(read('radio.contract')).toContain(localTop);
    expect(read('paper.contract')).toContain(localTop);
    expect(read('radio.contract')).not.toContain('padding-top="calc(env(safe-area-inset-top) + 12px)"');
    expect(read('paper.contract')).not.toContain('padding-top="calc(env(safe-area-inset-top) + 12px)"');
  });
  test('ToolScroll and PageScroll use the local safe-area inset', () => {
    const ui = read('ui.contract');
    expect(count(ui, localTop)).toBe(2);
    expect(ui).not.toContain('padding-top="calc(env(safe-area-inset-top) + 12px)"');
  });
  test('the Reader scroll uses the local safe-area inset and still clears the revising overlay', () => {
    const reader = read('reader.contract');
    expect(reader).toContain('padding-top=`calc(var(--exact-safe-area-inset-top, 0px) + ${rdoc.revising ? 66 : 6}px)`');
    expect(reader).not.toContain('padding-top=`calc(env(safe-area-inset-top) + ${rdoc.revising ? 72 : 12}px)`');
    // the revising overlay is outside the scroller and keeps the document inset
    expect(reader).toContain('top="calc(env(safe-area-inset-top) + 8px)"');
  });
  test('the Radio status-bar band outside the scroller keeps the document inset', () => {
    const radio = read('radio.contract');
    expect(radio).toContain('top=0 left=0 right=0 height="env(safe-area-inset-top)"');
    expect(radio).toContain('testId="radio-statusbar-band"');
  });
});

describe('G2 tightened bottom dock clearance', () => {
  test('bar-stack floats at max(10px, safe-bottom - 20px) with side margins', () => {
    const bar = read('bar.contract');
    expect(bar).toContain('padding-left=10 padding-right=10 padding-bottom="max(10px, calc(env(safe-area-inset-bottom) - 20px))"');
    expect(bar).not.toContain('padding-bottom="calc(env(safe-area-inset-bottom) + 6px)"');
  });
  test('BarClear follows the tightened lens height on both home-indicator and non-notch devices', () => {
    const ui = read('ui.contract');
    expect(ui).toContain('"calc(max(10px, calc(env(safe-area-inset-bottom) - 20px)) + 208px)"');
    expect(ui).toContain('"calc(max(10px, calc(env(safe-area-inset-bottom) - 20px)) + 144px)"');
    expect(ui).not.toContain('"calc(env(safe-area-inset-bottom) + 214px)"');
    expect(ui).not.toContain('"calc(env(safe-area-inset-bottom) + 150px)"');
  });
  test('content-row clearance uses the same tightened bottom pad', () => {
    const content = read('members-content.contract');
    expect(content).toContain('bi.state == "idle" ? 118 : 162');
    const pad = 'calc(max(10px, calc(env(safe-area-inset-bottom) - 20px)) + ${ctlClear}px)';
    expect(read('reader.contract')).toContain(pad);
    expect(read('imported-docs.contract')).toContain(pad);
    expect(read('queue.contract')).toContain(pad);
  });
});

describe('G3 native Liquid Glass lens and Layer', () => {
  test('the lens uses native glass/glass-clear and uniform four-corner radius', () => {
    const bar = read('bar.contract');
    expect(bar).toContain('backgroundMaterial=(th.lensStyle == "B" ? "none" : (th.lensStyle == "C" ? "glass-clear" : "glass"))');
    expect(bar).not.toContain('"ultra-thin"');
    expect(bar).not.toContain('"thin"');
    expect(bar).toContain('border-radius=(th.radiusCard * 1.9)');
    expect(bar).not.toContain('border-top-left-radius');
    expect(bar).not.toContain('border-top-right-radius');
  });
  test('the lens wash is exactly th.lensWash and the frost gradient and heavy inner strokes are gone', () => {
    const bar = read('bar.contract');
    expect(bar).toContain('background-color=th.paper opacity=th.lensWash');
    expect(bar).not.toContain('max(th.lensWash');
    expect(bar).not.toContain('background-image="linear-gradient(180deg');
    expect(bar).toContain('box-shadow=(th.scheme == "dark" ? "0 12px 32px rgba(0,0,0,0.42)" : "0 10px 28px rgba(14,38,64,0.12)")');
    expect(bar).not.toContain('inset 0 1px 0');
    expect(bar).not.toContain('inset 0 0 0 1px');
  });
  test('Layer is native glass with uniform corners and a legible theme backing', () => {
    const ui = read('ui.contract');
    expect(ui).toContain('backgroundMaterial=(th.material3 == "glass" ? "glass" : "none")');
    expect(ui).toContain('border-radius=(th.radiusCard * 1.6)');
    expect(ui).toContain('background-color=th.paper opacity=th.layerBacking');
    expect(ui).not.toContain('backgroundMaterial=(th.material3 == "glass" ? "thin" : "none")');
  });
});
