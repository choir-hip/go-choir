// The small hook the landing page calls inside the frame (web-embed.ts, app.json
// window.choirWeb, radio-bridge.ts). Failure list:
//  H1 no bridge (native, Bun, a host without window.choirWeb) does nothing and throws nothing.
//  H2 app.json's head script exposes press(testId), which clicks the control with that test id and answers false when absent.
//  H3 the shared radio bridge registers embed.play, embed.pause and embed.state on window.choirWeb.
//  H4 play clicks the bar's Play control only when not already playing or starting; pause clicks it only when playing or starting.
//  H5 state is true: starting, playing (with title), paused, error (with message), idle; ready only once the radio is restored.
//  H6 the hook is a registered press control (the bar's Play button: data-testid bar-play), not a search by visible words.
import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import {
  embedStateOf,
  installWebEmbed,
  type EmbedBridge,
  type EmbedState,
} from './web-embed.ts';

const read = (f: string): string => readFileSync(new URL(f, import.meta.url), 'utf8');
const g = globalThis as { choirWeb?: unknown };

beforeEach(() => { delete g.choirWeb; });
afterEach(() => { delete g.choirWeb; });

describe('embedStateOf', () => {
  test('H5 maps the radio view to the landing line honestly', () => {
    expect(embedStateOf(undefined, false)).toEqual({ ready: false, state: 'idle', title: '', message: '' });
    expect(embedStateOf({ playing: false, starting: true, paused: false, current: 'Opening' }, true))
      .toEqual({ ready: true, state: 'starting', title: 'Opening', message: '' });
    expect(embedStateOf({ playing: true, starting: false, paused: false, current: 'A story' }, true))
      .toEqual({ ready: true, state: 'playing', title: 'A story', message: '' });
    expect(embedStateOf({ playing: false, starting: false, paused: true, current: 'A story' }, true))
      .toEqual({ ready: true, state: 'paused', title: 'A story', message: '' });
    expect(embedStateOf({ playing: false, starting: false, paused: false, current: '', message: 'Can’t speak: the voice failed' }, true))
      .toEqual({ ready: true, state: 'error', title: '', message: 'Can’t speak: the voice failed' });
    expect(embedStateOf({ playing: false, starting: false, paused: false, current: '' }, true))
      .toEqual({ ready: true, state: 'idle', title: '', message: '' });
  });
});

describe('installWebEmbed', () => {
  const state = (s: Partial<EmbedState>): EmbedState => ({ ready: true, state: 'paused', title: '', message: '', ...s });

  test('H1 H3 H4 play and pause call the bar Play control through press, guarded by the true state', () => {
    const pressed: string[] = [];
    let now = state({ state: 'paused' });
    const bridge: EmbedBridge = { press: (id: string) => { pressed.push(id); return true; } };
    installWebEmbed(bridge, () => now);
    expect(typeof bridge.embed?.play).toBe('function');
    expect(typeof bridge.embed?.pause).toBe('function');
    expect(typeof bridge.embed?.state).toBe('function');
    expect(bridge.embed!.state()).toEqual(now);
    expect(bridge.embed!.play()).toBe(true);
    expect(pressed).toEqual(['bar-play']);
    expect(bridge.embed!.pause()).toBe(true);
    expect(pressed).toEqual(['bar-play']);                       // paused: nothing to pause
    now = state({ state: 'playing', title: 'A story' });
    expect(bridge.embed!.play()).toBe(true);
    expect(pressed).toEqual(['bar-play']);                       // already playing: Play does not pause
    expect(bridge.embed!.pause()).toBe(true);
    expect(pressed).toEqual(['bar-play', 'bar-play']);
    now = state({ state: 'starting', title: 'Opening' });
    expect(bridge.embed!.pause()).toBe(true);
    expect(pressed).toEqual(['bar-play', 'bar-play', 'bar-play']);
    now = state({ state: 'paused' });
    expect(bridge.embed!.play()).toBe(true);                     // error/idle/paused can start
    now = state({ state: 'error', message: 'bad' });
    expect(bridge.embed!.play()).toBe(true);
    expect(pressed.length).toBe(5);
  });

  test('H2 H1 play answers false and presses nothing while the control is not mounted', () => {
    const bridge: EmbedBridge = { press: () => false };
    installWebEmbed(bridge, () => state({ state: 'paused' }));
    expect(bridge.embed!.play()).toBe(false);
    expect(bridge.embed!.pause()).toBe(true);
    expect(installWebEmbed(undefined, () => state({}))).toBe(false);
  });

  test('H2 H6 app.json exposes press(testId) by data-testid and the placeholder embed', () => {
    const head = JSON.parse(read('./app.json')).host.web.head as { script?: { text: string } }[];
    const script = head.map((h) => h.script?.text ?? '').find((t) => t.startsWith('window.choirWeb='))!;
    expect(script).toContain('press:');
    expect(script).toContain('[data-testid=');                     // test id lookup, never a visible word
    expect(script).toContain('embed:null');
    expect(read('./web-embed.ts')).toContain("testId = 'bar-play'");
    const clicked: string[] = [];
    const el = { click: () => clicked.push('bar-play') };
    const other = { click: () => clicked.push('other') };
    const window: { choirWeb?: { press: (id: string) => boolean; embed: unknown } } = {};
    const document = {
      querySelector: (q: string) => (q === '[data-testid="bar-play"]' ? el : q === '[data-testid="settings-signout"]' ? other : null),
    };
    new Function(
      'window', 'location', 'history', 'document', 'addEventListener', 'navigator', 'requestIdleCallback',
      script,
    )(window, { href: 'https://choir.news/exact/' }, { replaceState: () => {}, pushState: () => {}, state: null }, document, () => {}, {}, () => {});
    expect(window.choirWeb!.press('bar-play')).toBe(true);
    expect(clicked).toEqual(['bar-play']);
    expect(window.choirWeb!.press('settings-signout')).toBe(false);
    expect(window.choirWeb!.press('missing')).toBe(false);
    expect(clicked).toEqual(['bar-play']);
    expect('embed' in window.choirWeb!).toBe(true);
  });

  test('H3 the shared radio bridge registers the hook on window.choirWeb', () => {
    const source = read('./radio-bridge.ts');
    expect(source).toContain('installWebEmbed');
    expect(source).toContain('webEmbedState');
    expect(source).toContain('attachWebEmbed();');
  });
});
