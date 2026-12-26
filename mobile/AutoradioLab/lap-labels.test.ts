// The lap marks that locate the cost of a placement, a hold and a sign-out (docs/problems/turns-run-over-exacts-100-ms-budget-and-are-dropped-2026-11-28.md). The failure list, written first:
//  P1 a placement into a store with a file lays marks in order: `op: before apply`, `op: after apply`, `save: before stringify`, `save: after stringify, <n> chars` (n is the saved text's length), `save: after write`.
//  P2 no mark carries content: a title, an entry's id or a wipe's content never appears in a lap line.
//  P3 a hold lays a mark at each phase (`hold: restored`, `hold: pumped`, `hold: inbox drained`, `hold: peeked`), in order.
//  P4 a sign-out's wipe lays a mark before and after each wipe, named by the wipe, and around the generation announcement.
import { afterAll, beforeAll, expect, test } from 'bun:test';
import { RunSheetStore, type Storage } from './runsheet-store.ts';
import { wipeAll } from './account.ts';
import { radioHold, setRadioTimeoutsForTest, wipeRadio } from './radio-bridge.ts';

beforeAll(() => { setRadioTimeoutsForTest({ settlePendingMs: 0 }); });
afterAll(async () => { await wipeRadio(undefined); setRadioTimeoutsForTest(undefined); });
import { resetSeam, resetBootForTest } from './api.ts';
import type { Entry } from './runsheet-model.ts';

const captured = async (f: () => Promise<void>): Promise<string[]> => {
  const out: string[] = [], log = console.log; console.log = (...a: unknown[]) => { out.push(a.join(' ')); };
  try { await f(); } finally { console.log = log; }
  return out;
};
const laps = (lines: string[]): string[] => lines.filter((l) => l.startsWith('lap: ')).map((l) => l.slice(5));
const inOrder = (all: string[], want: RegExp[]): boolean => { let i = 0; for (const l of all) if (i < want.length && want[i].test(l)) i += 1; return i === want.length; };
const TITLE = 'The Distinctive Harbour Scandal';
const memory = (): Storage & { text?: string } => { const m: Storage & { text?: string } = { text: undefined, read: async () => m.text, write: async (t) => { m.text = t; }, remove: async () => { m.text = undefined; } }; return m; };

test('P1 and P2 a placement lays its marks in order and they carry no content', async () => {
  const st = memory(), s = new RunSheetStore({ storage: st });
  const e: Entry = { id: 'secret-id-77', kind: 'story', placed_by: 'phone', state: 'ahead', title: TITLE, text: 'Words about the harbour.', est_seconds: 10, revision: 0 };
  const out = await captured(async () => { s.place(e, 'end'); await s.save(); });
  const l = laps(out);
  expect(inOrder(l, [/^op: before apply$/, /^op: after apply$/, /^save: before stringify$/, /^save: after stringify, \d+ chars$/, /^save: after write$/])).toBe(true);
  const n = Number(/^save: after stringify, (\d+) chars$/.exec(l.find((x) => x.startsWith('save: after stringify')) ?? '')?.[1]);
  expect(n).toBe(st.text?.length);
  for (const line of out) { expect(line).not.toContain(TITLE); expect(line).not.toContain('secret-id-77'); expect(line).not.toContain('harbour'); }
});

test('P3 a hold lays a mark at each phase', async () => {
  resetSeam(); resetBootForTest(); await wipeRadio(undefined);
  const out = await captured(async () => { await radioHold(undefined, undefined); });
  expect(inOrder(laps(out), [/^hold: restored$/, /^hold: pumped$/, /^hold: inbox drained$/, /^hold: peeked$/])).toBe(true);
});

test('P4 a wipe is marked before and after, by its name, and the announcement too', async () => {
  const out = await captured(async () => { await wipeAll(undefined, undefined, [{ name: 'alpha', run: async () => undefined }, { name: 'beta', run: async () => undefined }]); });
  expect(inOrder(laps(out), [/^signout: wipe alpha$/, /^signout: wiped alpha$/, /^signout: wipe beta$/, /^signout: wiped beta$/, /^signout: announce generation$/, /^signout: generation announced$/])).toBe(true);
});
