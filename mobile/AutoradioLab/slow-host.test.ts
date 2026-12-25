// The one decision "this machine is slow" (frontend/src/lib/slow-host.js, and the same text in app.json for /exact). Failure list:
//  S1 a phone with 4 GB (the Galaxy A13, eight cores) is taken for a capable one; or a desktop, or a browser that says nothing (Safari, Firefox), for a slow one.
//  S2 data saving or a 2G line is not heeded.
//  S3 late frames are not noticed, or one bad moment, a hidden tab or an iPhone in Low Power Mode (30 frames a second) makes a machine slow.
//  S4 the verdict of the frames is forgotten on the next page, or never.
//  S5 frames are asked for while nothing moves, or for ever.
//  S6 the copy in app.json differs from the module.
//  S7 a browser without storage stops the page.
import { expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
// @ts-ignore plain JavaScript module
import { slowHost } from '../../frontend/src/lib/slow-host.js';

function host(nav: object, stored: string | null = null, storage = true) {
  let now = 1000, scrolled: (() => void) | undefined;
  const attrs = new Set<string>(), frames: ((t: number) => void)[] = [], store = new Map<string, string>(stored ? [['choir.slowFrames', stored]] : []);
  let asked = 0;
  const w = {
    navigator: nav, document: { documentElement: { setAttribute: (k: string) => attrs.add(k) } }, performance: { now: () => now },
    get localStorage() { if (!storage) throw new Error('denied'); return { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => store.set(k, v) }; },
    requestAnimationFrame: (f: (t: number) => void) => { asked += 1; frames.push(f); },
    addEventListener: (_: string, f: () => void) => { scrolled = f; }, removeEventListener: () => { scrolled = undefined; },
  };
  slowHost(w);
  // one scroll of `n` frames, each `ms` long, then stillness
  const scroll = (n: number, ms: number | ((i: number) => number)) => {
    for (let i = 0; i < n; i += 1) { scrolled?.(); now += typeof ms === 'number' ? ms : ms(i); frames.splice(0).forEach((f) => f(now)); }
    now += 500; for (let i = 0; i < 3; i += 1) { now += 16; frames.splice(0).forEach((f) => f(now)); }
  };
  return { slow: () => attrs.has('data-slow'), scroll, store, asked: () => asked, listening: () => !!scrolled, pending: () => frames.length };
}

test('S1 S2: what the machine says of itself', () => {
  for (const nav of [{ deviceMemory: 4, hardwareConcurrency: 8 }, { deviceMemory: 2 }, { deviceMemory: 8, connection: { saveData: true } }, { connection: { effectiveType: '2g' } }, { connection: { effectiveType: 'slow-2g' } }]) expect(host(nav).slow()).toBe(true);
  for (const nav of [{}, { deviceMemory: 8 }, { deviceMemory: 16, connection: { effectiveType: '3g', saveData: false } }]) expect(host(nav).slow()).toBe(false);
});

test('S3: two scrolls of late frames make it slow; one, a pause, or Low Power Mode does not', () => {
  const bad = host({}); bad.scroll(30, 60); expect(bad.slow()).toBe(false); bad.scroll(30, 60); expect(bad.slow()).toBe(true);
  for (const ms of [16.7, 8.3, 33.4]) { const h = host({}); for (let i = 0; i < 6; i += 1) h.scroll(45, ms); expect(h.slow()).toBe(false); }
  const pause = host({}); for (let i = 0; i < 4; i += 1) pause.scroll(30, (n) => (n === 9 ? 3000 : 16.7)); expect(pause.slow()).toBe(false);
});

test('S3: a flick so slow that it draws only nine frames counts; one step of a wheel does not', () => {
  const flick = host({}); flick.scroll(9, 120); flick.scroll(9, 120); expect(flick.slow()).toBe(true);
  const step = host({}); for (let i = 0; i < 6; i += 1) step.scroll(1, 60); expect(step.slow()).toBe(false);
});

test('S4: the verdict holds for a day', () => {
  const h = host({}); h.scroll(30, 60); h.scroll(30, 60);
  const said = h.store.get('choir.slowFrames')!;
  expect(host({}, said).slow()).toBe(true);
  expect(host({}, String(Number(said) - 25 * 3600e3)).slow()).toBe(false);
});

test('S5: no frame is asked for before a scroll or after it, and it stops listening', () => {
  const h = host({}); expect(h.asked()).toBe(0);
  h.scroll(20, 16.7); expect(h.pending()).toBe(0);
  for (let i = 0; i < 5; i += 1) h.scroll(45, 16.7);
  expect(h.listening()).toBe(false);
  expect(host({ deviceMemory: 4 }).listening()).toBe(false);
});

test('S6: app.json carries the same function', () => {
  const src = readFileSync(new URL('../../frontend/src/lib/slow-host.js', import.meta.url), 'utf8');
  const squash = (s: string) => s.replace(/\/\*.*?\*\//g, '').replace(/\s+/g, '');
  const text = squash(src.slice(src.indexOf('function slowHost'), src.indexOf('/** Whether the root')));
  const app = JSON.parse(readFileSync(new URL('./app.json', import.meta.url), 'utf8'));
  const heads: string[] = app.host.web.head.map((h: any) => h.script?.text ?? '');
  expect(heads.filter((h) => squash(h) === `(${text})(window)`)).toHaveLength(1);
});

test('S7: no storage', () => { const h = host({}, null, false); h.scroll(30, 60); h.scroll(30, 60); expect(h.slow()).toBe(true); });
