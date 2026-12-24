// Owner UI polish rulings on Autoradio Build 5 (2026-12-18):
//  G1 no double top safe-area: inside a full-bleed native scroll the scroller already clears the band, so its content column uses
//     var(--exact-safe-area-inset-top, 0px) (0 on native, still the document inset on web), never env(safe-area-inset-top) again.
//  G2 tighter bottom dock clearance: the floating lens sits 14pt from the bottom on a home-indicator iPhone (10pt floor elsewhere),
//     and the end-of-scroll BarClear and content-row clearance follow it without leaving a dead tail.
//  G3 the lens and the menu sheet are Rothko fields on EVERY platform and theme (owner, 2026-12-24: "I want the simplex menu to use Rothko fields
//     on all platforms"); this replaces the native Liquid Glass of 2026-12-18. No contract names a native material, so none can come back by a theme.
//  G4 the launcher's wells are card fields on the sheet's paper field, and keep their test ids and touch targets.
//  G5 no backdrop blur: it was recomputed whenever a window moved beneath it.
import { describe, expect, test } from 'bun:test';
import { groundPaint } from './rothko-field.ts';
import { readdirSync, readFileSync } from 'node:fs';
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

describe('G3/G5 the lens, the sheet and the cards are fields on every platform', () => {
  const ui = read('ui.contract'), bar = read('bar.contract');
  const part = (name: string): string => ui.slice(ui.indexOf(`component ${name}\n`), ui.indexOf('\ncomponent ', ui.indexOf(`component ${name}\n`) + 5));
  test('each is one field, with no condition on the host or the theme', () => {
    for (const [name, field] of [['Layer', 'Veil(seed=testId, room="~20x12")'], ['Card', 'Ground(seed=testId, tone="card")'], ['PaperCard', 'Ground(seed=testId, tone="card")']]) {
      expect(part(name)).toContain(field);
      expect(part(name)).not.toMatch(/\bif\b|inBrowser|border-radius|box-shadow|blur/);
    }
    expect(bar).toMatch(/background-color="transparent"\n        Veil\(seed="bar", room="~14x8"\)/);
    expect(bar).toMatch(/opacity=tintOn .*\n          if veiled\n            FieldGround\(seed="bar", body=tint/);                     // the tint has the lens's own contour
    expect(bar).not.toMatch(/inBrowser|backdrop-filter=|blur\(|box-shadow/);
  });
  test('no contract of the app names a native material', () => {
    const files = readdirSync(lab).filter((f) => f.endsWith('.contract'));
    expect(files.length).toBeGreaterThan(20);
    expect(files.filter((f) => /backgroundMaterial=|lensGlass|th\.lens|th\.material3/.test(read(f)))).toEqual([]);
  });
  test('a field\'s body is opaque', () => { expect(groundPaint('bar|390x120').coats.find((c) => c.role === 'body' && c.opacity === 1)).toBeDefined(); });
});

describe('G4 the launcher menu', () => {
  const launcher = read('launcher.contract');
  test('the sheet is a Layer and its wells are not solid cards', () => {
    expect(launcher).toContain('Layer(testId="launcher-layer")');
    expect(launcher).not.toContain('Card(level=');
    for (const id of ['launcher-hits-card', 'launcher-key-card', 'launcher-more-card']) expect(launcher).toContain(`LauncherWell(testId="${id}", minHeight=0)`);
  });
  test('a well is a card field, with no outline or radius', () => {
    const well = launcher.slice(launcher.indexOf('component LauncherWell'), launcher.indexOf('component PlaceRow'));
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
