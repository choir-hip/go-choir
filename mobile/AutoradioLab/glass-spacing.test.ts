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
import { groundPaint } from './rothko-field.ts';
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
  test('the lens is native glass with one radius natively, and a paper field everywhere else', () => {
    const bar = read('bar.contract');
    expect(bar).toContain('derive lensGlass = th.lensStyle != "B" and inBrowser == false');
    expect(bar).toContain('backgroundMaterial=(lensGlass ? (th.lensStyle == "C" ? "glass-clear" : "glass") : "none")');
    expect(bar).toContain('border-radius=(lensGlass ? th.radiusCard * 1.9 : 0)');
    expect(bar).toContain('Ground(seed="bar", tone="paper")');
    expect(bar).toContain('FieldGround(seed="bar", body=tint');                     // the tint has the lens's own contour
    expect(bar).toContain('background-color=th.paper opacity=th.lensWash');
    for (const bad of ['"ultra-thin"', '"thin"', 'border-top-left-radius', 'border-top-right-radius', 'max(th.lensWash', 'background-image="linear-gradient(180deg', 'box-shadow']) expect(bar).not.toContain(bad);
  });
  test('Layer is native glass with a whisper of backing, and a paper field everywhere else', () => {
    const ui = read('ui.contract');
    const layer = ui.slice(ui.indexOf('component Layer'), ui.indexOf('component PaperCard'));
    expect(layer).toContain('derive glass = th.material3 == "glass" and th.lensStyle != "B" and inBrowser == false');
    expect(layer).toContain('backgroundMaterial=(glass ? "glass" : "none")');
    expect(layer).toContain('border-radius=(glass ? th.radiusCard * 1.6 : 0)');
    expect(layer).toContain('opacity=(th.scheme == "dark" ? 0.14 : 0.10)');
    expect(layer).toMatch(/if glass\n[\s\S]*?\n      else\n        Ground\(seed=testId, tone="paper"\)/);
    expect(layer).not.toContain('box-shadow');
  });
});

describe('G5/G6 the web is never see-through; native glass is as it was', () => {
  const ui = read('ui.contract'), bar = read('bar.contract');
  const layer = ui.slice(ui.indexOf('component Layer'), ui.indexOf('component PaperCard'));
  // the contracts' own conditions, evaluated for a host and a theme
  const derive = (src: string, name: string, env: Record<string, unknown>): unknown => {
    const js = src.match(new RegExp(`derive ${name} = ([^\\n]+)`))![1].replace(/\band\b/g, '&&').replace(/\bor\b/g, '||');
    return new Function(...Object.keys(env), `return (${js});`)(...Object.values(env));
  };
  test('on the web the sheet and the lens are never glass, whatever the theme; natively only the opaque style (B) is not', () => {
    for (const lensStyle of ['A', 'B', 'C']) {
      const th = { material3: 'glass', lensStyle };
      expect(derive(layer, 'glass', { th, inBrowser: true })).toBe(false);
      expect(derive(bar, 'lensGlass', { th, inBrowser: true })).toBe(false);
      expect(derive(layer, 'glass', { th, inBrowser: false })).toBe(lensStyle !== 'B');
      expect(derive(bar, 'lensGlass', { th, inBrowser: false })).toBe(lensStyle !== 'B');
    }
  });
  test('no blur behind either: it had to be recomputed whenever a window moved', () => {
    for (const src of [bar, layer]) { expect(src).not.toMatch(/backdrop-filter=/); expect(src).not.toContain('blur(20px)'); expect(src).not.toContain('webFrost'); }
  });
  test('a field\'s body is opaque', () => { expect(groundPaint('bar|390x120').coats.find((c) => c.role === 'body' && c.opacity === 1)).toBeDefined(); });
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
  test('a well is a card field, with no outline, radius or second glass', () => {
    const well = launcher.slice(launcher.indexOf('component GlassWell'), launcher.indexOf('component PlaceRow'));
    expect(well).toContain('Ground(seed=testId, tone="card")');
    for (const bad of ['border-', 'box-shadow', 'backgroundMaterial', 'background-']) expect(well).not.toContain(bad);
  });
  test('the search field is a field too, with its test id and 44pt height kept', () => {
    expect(launcher).toContain('testId="launcher-search"');
    expect(launcher).toContain('min-height=44');
    expect(launcher).toContain('Ground(seed="launcher-search", tone="card")');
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
