// Owner UI polish rulings on Autoradio Build 5 (2026-12-18):
//  G1 no double top safe-area: inside a full-bleed native scroll the scroller already clears the band, so its content column uses
//     var(--exact-safe-area-inset-top, 0px) (0 on native, still the document inset on web), never env(safe-area-inset-top) again.
//  G2 tighter bottom dock clearance: the floating lens sits 14pt from the bottom on a home-indicator iPhone (10pt floor elsewhere),
//     and the end-of-scroll BarClear and content-row clearance follow it without leaving a dead tail.
//  G3 true native Liquid Glass: the lens and Layer use Exact's "glass"/"glass-clear" material with uniform four-corner radius
//     (so UIGlassEffect clips cleanly with no corner triangles), the optional wash is exactly th.lensWash (0 for native glass),
//     and there is no opaque frost gradient or heavy inner white stroke over the glass.
//  G4 the tetramark's launcher menu is as glassy as the bottom input area (owner, 2026-12-18): the Layer's page-colour backing is a whisper
//     (the lens's own clarity), not the 0.86-0.88 paper slab, with the lens's floating shadow; the launcher's inner wells are a faint wash and a
//     wash over the glass (no outline: the design rule), not solid card slabs, and keep their test ids and touch targets.
// Web (owner QA, 2026-12-23: the menu showed the windows through it on the glass themes; the web draws no UIGlassEffect):
//  G5 on the web the Layer and the lens name no material, draw no backdrop-filter blur and carry a fully opaque page-colour backing on
//     every theme; the 20px blur behind a 0.96/0.98 backing was removed (a likely contributor to iPad stutter, NOT a proven cause:
//     on a Mac the frame times are the same with and without it); native (inBrowser false) keeps the material, no blur and the old
//     whisper (0.14/0.10, and th.lensWash).
//  G6 on the web no Card is a transparent glass card.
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
    expect(reader).toContain('padding-top=`calc(var(--exact-safe-area-inset-top, 0px) + ${doc.revising ? 66 : 6}px)`');
    expect(reader).not.toContain('padding-top=`calc(env(safe-area-inset-top) + ${rdoc.revising ? 72 : 12}px)`');
    // the revising overlay is outside the scroller and keeps the document inset
    expect(reader).toContain('top="calc(env(safe-area-inset-top) + 8px)"');
  });
  test('the Radio page has no opaque status-bar band so the whole page flows into the top safe area', () => {
    const radio = read('radio.contract');
    expect(radio).not.toContain('testId="radio-statusbar-band"');
  });
  test('K18 axis pages keep BarClear at the foot of every vertical pane and the safe-area inset at the top', () => {
    const paper = read('paper.contract'), shows = read('podcasts.contract'), reader = read('reader.contract');
    expect(paper).toContain('BarClear()'); expect(paper).toContain(localTop);
    expect(shows).toContain('BarClear()'); expect(shows).toContain(localTop);
    expect(reader).toContain('BarClear()');
    // the Reader's header and axis moved inside its scroller (2026-12-21), so the one inset is the scroller's own (the revising-aware template), once per pane scroller
    expect(reader).toContain('padding-top=`calc(var(--exact-safe-area-inset-top, 0px) + ${doc.revising ? 66 : 6}px)`');
    expect(reader).not.toContain(localTop);
    expect((shows.match(/BarClear\(\)/g) ?? []).length).toBeGreaterThanOrEqual(5);   // five panes each clear the bar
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
    expect(bar).toContain('backgroundMaterial=(th.lensStyle == "B" or inBrowser ? "none" : (th.lensStyle == "C" ? "glass-clear" : "glass"))');
    expect(bar).not.toContain('"ultra-thin"');
    expect(bar).not.toContain('"thin"');
    expect(bar).toContain('border-radius=(th.radiusCard * 1.9)');
    expect(bar).not.toContain('border-top-left-radius');
    expect(bar).not.toContain('border-top-right-radius');
  });
  test('the lens wash is exactly th.lensWash and the frost gradient and heavy inner strokes are gone', () => {
    const bar = read('bar.contract');
    expect(bar).toContain('background-color=th.paper opacity=(inBrowser ? 1 : th.lensWash)');
    expect(bar).toContain('background-image=(th.fieldMode == "color-field" ? th.fieldSheetCrown : "none")');
    expect(bar).not.toContain('max(th.lensWash');
    expect(bar).not.toContain('background-image="linear-gradient(180deg');
    expect(bar).toContain('box-shadow=(th.fieldMode == "color-field" ? th.shadow2 : (th.scheme == "dark" ? "0 12px 32px rgba(0,0,0,0.42)" : "0 10px 28px rgba(14,38,64,0.12)"))');
    expect(bar).not.toContain('inset 0 1px 0');
    expect(bar).not.toContain('inset 0 0 0 1px');
  });
  test('Layer is native glass with uniform corners and only a whisper of backing (the lens\'s clarity)', () => {
    const ui = read('ui.contract');
    const layer = ui.slice(ui.indexOf('component Layer'), ui.indexOf('component PaperCard'));
    expect(layer).toContain('backgroundMaterial=(nativeGlass and inBrowser == false ? "glass" : "none")');
    expect(layer).toContain('derive nativeGlass = th.material3 == "glass" and th.lensStyle != "B"');
    expect(layer).toContain('border-radius=(th.radiusCard * 1.6)');
    expect(layer).toContain('opacity=(inBrowser ? 1 : (th.lensStyle == "B" ? th.layerBacking : (th.scheme == "dark" ? 0.14 : 0.10)))');
    expect(layer).not.toContain('opacity=th.layerBacking\n');                      // the heavy slab is only for the opaque lens style
    expect(layer).toContain('box-shadow=(th.fieldMode == "color-field" ? th.shadow3 : (th.scheme == "dark" ? "0 14px 36px rgba(0,0,0,0.44)" : "0 12px 32px rgba(14,38,64,0.14)"))');
    expect(layer).not.toContain('box-shadow=th.shadow3');
    expect(ui).not.toContain('backgroundMaterial=(th.material3 == "glass" ? "thin" : "none")');
  });
});

describe('G5/G6 the web is never see-through; native glass is as it was', () => {
  const ui = read('ui.contract'), bar = read('bar.contract');
  const layer = ui.slice(ui.indexOf('component Layer'), ui.indexOf('component PaperCard'));
  // the contracts' own expressions, evaluated for a host and a theme
  const value = (src: string, attr: string, env: Record<string, unknown>): unknown => {
    const at = src.indexOf(`${attr}=(`); expect(at).toBeGreaterThanOrEqual(0);
    let i = at + attr.length + 2, depth = 1; const from = i;
    for (; depth > 0; i++) depth += src[i] === '(' ? 1 : src[i] === ')' ? -1 : 0;
    const js = src.slice(from, i - 1).replace(/\band\b/g, '&&').replace(/\bor\b/g, '||');
    return new Function(...Object.keys(env), `return (${js});`)(...Object.values(env));
  };
  for (const [scheme, native] of [['dark', 0.14], ['light', 0.10]] as const) {
    test(`Layer, ${scheme} glass theme`, () => {
      const th = { material3: 'glass', lensStyle: 'A', scheme, layerBacking: 0.86, paper2: '#111' };
      const on = (inBrowser: boolean) => ({ th, inBrowser, nativeGlass: true });
      expect(value(layer, 'opacity', on(true))).toBe(1);
      expect(value(layer, 'backgroundMaterial', on(true))).toBe('none');
      expect(layer).not.toMatch(/backdrop-filter=/);
      expect(layer).not.toContain('blur(20px)');
      expect(value(layer, 'opacity', on(false))).toBe(native);
      expect(value(layer, 'backgroundMaterial', on(false))).toBe('glass');
    });
  }
  test('the lens: fully opaque on the web with no blur, exactly the theme\'s own material and wash natively', () => {
    expect(bar).not.toContain('webFrost');
    expect(bar).not.toMatch(/backdrop-filter=/);
    expect(layer).not.toMatch(/backdrop-filter=/);
    expect(bar).not.toContain('blur(20px)');
    expect(layer).not.toContain('blur(20px)');
    for (const scheme of ['dark', 'light']) {
      const th = { lensStyle: 'A', scheme, lensWash: 0 };
      expect(value(bar, 'background-color=th.paper opacity', { th, inBrowser: true })).toBe(1);
      expect(value(bar, 'background-color=th.paper opacity', { th, inBrowser: false })).toBe(0);
      expect(value(bar, 'backgroundMaterial', { th, inBrowser: true })).toBe('none');
      expect(value(bar, 'backgroundMaterial', { th, inBrowser: false })).toBe('glass');
      const thB = { lensStyle: 'B', scheme, lensWash: 0.96 };
      expect(value(bar, 'background-color=th.paper opacity', { th: thB, inBrowser: true })).toBe(1);
      expect(value(bar, 'background-color=th.paper opacity', { th: thB, inBrowser: false })).toBe(0.96);
    }
  });
  test('a Card is never glass on the web', () => {
    expect(ui).toContain('derive glass = level >= 3 and th.material3 == "glass" and inBrowser == false');
  });
});

describe('G4 the launcher menu is glassy like the bottom dock', () => {
  const launcher = read('launcher.contract');
  test('the sheet is a Layer and its wells are not solid cards (glass themes stay a faint wash; Color Field gets nested pigment wells)', () => {
    expect(launcher).toContain('Layer(testId="launcher-layer")');
    expect(launcher).not.toContain('Card(level=');
    for (const id of ['launcher-hits-card', 'launcher-key-card', 'launcher-more-card']) expect(launcher).toContain(`GlassWell(testId="${id}", minHeight=0)`);
  });
  test('a well is a faint wash over the glass, with no outline; the Color Field nested well is conditional on fieldMode', () => {
    const well = launcher.slice(launcher.indexOf('component GlassWell'), launcher.indexOf('component PlaceRow'));
    expect(well).not.toContain('border-color');
    expect(well).not.toContain('border-style');
    expect(well).toContain('background-color=th.fg opacity=(inBrowser ? 0.06 : 0.05)');
    expect(well).toContain('background-color=(th.fieldMode == "color-field" ? th.paper2 : "transparent")');
    expect(well).toContain('background-image=(th.fieldMode == "color-field" ? th.fieldCard : "none")');
    expect(well).not.toContain('backgroundMaterial');                                 // the sheet is the glass; a second glass inside it would stack
  });
  test('the search field is the same wash, with its test id and 44pt height kept', () => {
    expect(launcher).toContain('testId="launcher-search"');
    expect(launcher).toContain('min-height=44');
    const field = launcher.slice(launcher.indexOf('testId="launcher-search"') - 700, launcher.indexOf('testId="launcher-search"'));
    expect(field).toContain('background-color=th.fg opacity=0.05');
  });
  test('the key glyphs, the Gzhel ornament between groups (no divider line) and the open pages are kept', () => {
    expect(launcher).toContain('CeramicOrnament()'); expect(launcher).not.toContain('CeramicDivider');
    expect(launcher).toContain('stroke=th.accent');
    expect(launcher).toContain('min-height=64 padding="6px 2px"');
    expect(read('app-dock.contract')).toContain('testId=`launcher-open-${a}`');
  });
  test('opening the launcher casts no grey veil over the screen while keeping tap-outside-to-close', () => {
    const app = read('app.contract');
    const line = app.split('\n').find((l) => l.includes('testId="layer-scrim"')) ?? '';
    expect(line).toContain('background-color="transparent"');
    expect(line).toContain('press=hideLayer');
    expect(line).not.toContain('background-color=th.fg');
    expect(line).not.toContain('behindDim3');
    expect(line).not.toContain('opacity=');
  });
});
