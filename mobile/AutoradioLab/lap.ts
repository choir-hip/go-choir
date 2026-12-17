// The instrument for a turn that overran. Exact refuses every clock in shared code (no `Date.now()`, no `performance.now()`: docs/reference.md:2774), so a stretch cannot be timed here; and its own
// overrun message names only the mutation and its total ("`radioWrite` took 152.6 ms"), not which stretch. A `lap(label)` at each place where the turn is ended writes one line to the shared console; the
// platform log stamps every console line with its own time, and the proof (scripts/proof-real.sh, "laps over 50 ms") prints each gap between two lap lines over 50 ms with the labels at both ends.
// On the phone: the same lines are in the device log. It costs one console line per yield point (a few per story, one per 64 blocks in a long one).
// The same marks also feed the shared ring buffer: when two marks inside one answer carry a later clock fact (or an explicit lapTimed), a gap of >= 50 ms is a slow-turn warning and >= 100 ms an overrun risk (telemetry.ts).
import { clock } from './clock.ts';
import { recordSlowLap } from './telemetry.ts';

let lastLabel = '';
let lastAt = 0;

/** Ends the turn (Exact gives one about 100 ms of CPU; Bun has no scheduler) and marks where the next stretch begins. */
export async function lapYield(label: string): Promise<void> {
  const sc = (globalThis as { scheduler?: { yield?: () => Promise<void> } }).scheduler;
  if (sc?.yield) { lapAt(label, clock.ms); console.log(`lap: ${label}`); await sc.yield(); resetLapClock(); }
}
/** A mark with no yield (a stretch's end that is not a turn's end). */
export function lap(label: string): void { lapAt(label, clock.ms); console.log(`lap: ${label}`); }
/** A mark with a passed timestamp (a test or a host that has one): records a warning or overrun-risk event when the gap is >= 50 ms. */
export function lapAt(label: string, at: number): void {
  if (lastAt > 0 && at > lastAt) {
    const ms = at - lastAt;
    if (ms >= 50) recordSlowLap(label, lastLabel, ms, at);
  }
  if (at >= lastAt) { lastAt = at; lastLabel = label; }
}
/** A mark with a measured duration (a caller that already timed the stretch): recorded only at >= 50 ms. */
export function lapTimed(label: string, ms: number, prev = ''): void { recordSlowLap(label, prev, ms, clock.ms); }
/** A new answer starts with no previous lap mark (a cross-answer clock gap is not a slow turn). */
export function resetLapClock(): void { lastAt = 0; lastLabel = ''; }
