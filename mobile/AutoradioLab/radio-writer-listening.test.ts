// The listening-only path of the writer ends its turn after each placement (radio-writer.ts), as the desk's path does. The failure list, written first:
//  L1 with N stories to place in listening mode, the turn is ended N times for the placements (and once before, after the front list).
//  L2 a sign-out (the generation moves) during the k-th placement's yield places no more: k entries stand, not N.
//  L3 without a scheduler (Bun) nothing changes: all N are placed.
import { afterEach, beforeEach, expect, test } from 'bun:test';
import { Writer, type WriterDeps } from './radio-writer.ts';
import { RadioRuntime } from './radio-runtime.ts';
import type { DeckPort, DeckState } from './deck.ts';

const NOW = new Date('2023-11-14T22:00:00Z');
const EMPTY: DeckState = { why: 'empty', item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] };
const deck: DeckPort = { state: async () => EMPTY, play: async () => EMPTY, enqueue: async () => EMPTY, act: async () => EMPTY, ack: async () => EMPTY, wipe: async () => EMPTY };
const row = (route: string) => ({ route, title: `Title ${route}`, dek: `Dek of ${route}.`, importance: 5, sources: 3, version_count: 2, updated_at: '2023-11-14T20:00:00Z' });
const g = globalThis as { scheduler?: unknown };
let rt: RadioRuntime, w: Writer, gen: number, yields: number, onYield: (n: number) => void;
beforeEach(() => {
  gen = 1; yields = 0; onYield = () => undefined;
  rt = new RadioRuntime({ deck, now: () => NOW });
  const d: WriterDeps = {
    rt, front: async () => ({ stories: ['a', 'b', 'c', 'd', 'e', 'f'].map((s) => row(`/pub/${s}`)) }), texts: async () => ({}),
    takes: async () => ({ takes: [], kept: { ids: [], handle: '', muted: [] } }), edition: async () => '', mode: async () => 'listening',
    post: async () => { throw new Error('a listening writer asks no desk'); }, now: () => NOW, tz: () => 'UTC', requestId: () => 'r', generation: () => gen, offlineFill: () => [],
  };
  w = new Writer(d);
});
afterEach(() => { delete g.scheduler; });
const settle = async () => { await w.settle(); await new Promise((r) => setTimeout(r, 0)); await w.settle(); };
const withScheduler = (): void => { g.scheduler = { yield: async () => { yields += 1; onYield(yields); } }; };

test('L1 the turn is ended after each of the placed stories', async () => {
  withScheduler();
  const log = console.log; console.log = () => undefined;
  try { w.openAhead(); await settle(); } finally { console.log = log; }
  expect(rt.store.ahead().length).toBe(4);
  expect(yields).toBe(1 + 4);        // after the front list, then once per placement
});
test('L2 a sign-out during the k-th yield places no more', async () => {
  withScheduler();
  onYield = (n) => { if (n === 1 + 2) gen = 2; };     // the yield after the 2nd placement
  const log = console.log; console.log = () => undefined;
  try { w.openAhead(); await settle(); } finally { console.log = log; }
  expect(rt.store.ahead().length).toBe(2);
});
test('L3 with no scheduler all are placed', async () => {
  const log = console.log; console.log = () => undefined;
  try { w.openAhead(); await settle(); } finally { console.log = log; }
  expect(rt.store.ahead().length).toBe(4);
});
