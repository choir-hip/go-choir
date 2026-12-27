// The App Dock (app-dock.contract, app-dock.ts). Failure list, written first:
//  D1 a page's paint changes with where or when it is docked, or two pages share one paint record.
//  D2 the dock names a field of FieldPaint, so a change to the paint breaks it.
//  D3 the row wraps or clips instead of scrolling sideways, or a long title pushes the others off.
//  D4 an open-pages or minimized dock shows outside the Simplex menu, or the bar reserves room for a tray.
//  D5 the desk keeps no minimized-dock tray or reserved tray room; minimized windows stay in the menu's open-pages dock.
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { dockPaintFor } from './app-dock.ts';
import { contrastRatio, fieldPaint, hexToRgb01 } from './rothko-field.ts';

const read = (f: string): string => readFileSync(new URL(f, import.meta.url), 'utf8');
const theme = { id: 'rothko', paper2: '#560D13', fieldMode: 'color-field' };
const dock = read('./app-dock.contract');

describe('App Dock', () => {
  test('D1 the paint is fieldPaint of the address and the title, and carries its address', () => {
    expect(dockPaintFor('radio:', 'Autoradio', theme)).toEqual({ address: 'radio:', paint: fieldPaint('radio:', 'Autoradio', theme) });
    expect(dockPaintFor('radio:', 'Autoradio', theme)).toEqual(dockPaintFor('radio:', 'Autoradio', theme));
    const paints = ['radio:', 'paper:front', 'textures:', 'file:/', 'mailbox:inbox', 'settings:root'].map((a) => JSON.stringify(dockPaintFor(a, a, theme).paint));
    expect(new Set(paints).size).toBeGreaterThan(2);
  });
  test('D1b a no-field theme dock paint receives its paper/accent tokens and paints the organic field', () => {
    const t = { id: 'newsprint', scheme: 'light', paper: '#F7F5F0', paper2: '#EDEAE2', fg: '#111111', accent: '#B3261E', accent2: '#7F1A15', fieldMode: '' };
    const p = dockPaintFor('radio:', 'Autoradio', t).paint;
    expect(p.seed).toMatch(/^[0-9a-f]{16}$/);
    expect(contrastRatio(p.body, hexToRgb01(t.paper))).toBeGreaterThanOrEqual(1.45);
    expect(contrastRatio(p.body, hexToRgb01(t.paper2))).toBeGreaterThanOrEqual(1.45);
  });
  test('D2 the paint goes to RothkoField whole', () => {
    expect(dock).toContain('RothkoField(paint=p.paint,');
    for (const f of [dock, read('./app-dock.ts'), read('./members-dock.contract')]) expect(f).not.toMatch(/paint\.[a-z]|FieldPaint\(/);
  });
  test('D3 one row that scrolls sideways, with names cut at one line', () => {
    expect(dock).toContain('overflow-x="auto" overflow-y="hidden"');
    expect(dock).toContain('max-width="12rem" flex-shrink=0');
    expect(dock).toContain('line-clamp=1');
    expect(dock).not.toContain('flex-wrap');
  });
  test('D4 the open pages dock is mounted by the menu sheet alone, and the sheet by layer "menu" alone', () => {
    expect(read('./launcher.contract').match(/OpenPagesDock\(\)/g)?.length).toBe(1);
    for (const f of ['./bar.contract', './app.contract', './pages.contract']) expect(read(f)).not.toContain('OpenPagesDock()');
    expect(read('./bar.contract')).toMatch(/if layer == "menu"\n\s+column testId="launcher"[^\n]*\n\s+Launcher\(\)/);
    const bar = read('./bar.contract');
    expect(bar).not.toContain('MinimizedDock');
    expect(bar).not.toContain('deskMinimized');
    for (const f of [dock, bar, read('./app.contract')]) expect(f).not.toContain('MinimizedDock');
  });
  test('D5 the desk keeps the dock\'s 52px row, the bar column\'s 12px gap and reserves no tray room', () => {
    expect(dock).toContain('row position="relative" height=52');
    expect(dock).toContain('min-width="100%" padding="10px 12px"');                 // the rims of the fields are inside the scroller, so it does not cut them
    expect(read('./bar.contract')).toMatch(/testId="bar-stack"[^\n]*\n[^\n]* gap=12 /);
    const desk = read('./members-deskstage.contract');
    expect(desk).not.toContain('deskDockSpace');
    expect(desk).not.toContain('barLensH');
    expect(desk).not.toContain('barSized');
    expect(desk).toContain('derive deskShown = deskOn == false ? [] : deskFrames');
  });
});
