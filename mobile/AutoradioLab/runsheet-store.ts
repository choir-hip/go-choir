// The phone's copy of the run sheet: the ONE source of what plays next. Ported from RunSheetStore.swift.
// Everything that changes what is heard is an op applied here by the one reducer (runsheet-model.ts): skip, the next button, a swipe on
// the now-playing card and the lock screen's next are all `skip(on air)`; "play this" is `place now`; "queue this" is `place queued`.
// Opening Mail or a book applies nothing.
//
// The phone plays from this copy without waiting for the computer. Each op the phone makes is also kept as pending, with its op_id, and
// posted to POST /api/autoradio/sheet/ops. A 404 ("not yet") or no network leaves it pending; pending ops survive a relaunch and are
// sent when the route answers (a replay of an op_id changes nothing on the server).
//
// Ways this can fail (each has a test in runsheet-store.test.ts):
//  1. A dropped op is posted or remembered as pending: only applied ops are.
//  2. The ahead list grows past 100: the phone bounds it. A listener's own placement takes the last entry's place; the desk's is refused.
//  3. A relaunch finds an entry still "on air" (the app died mid-entry): it stays on air, unjudged (never `left`, never a choice, never heard),
//     and the runtime takes it up where the listener was (radio-runtime.ts `recover`, listen-place.ts). That is the listener's place, not
//     computer work resumed: the entry is the same one, so its forecast is scored once, when it really ends.
//  4. The same op is applied twice (a retry): the reducer's op_id memory drops the second.
//  5. A post answers 404 or fails: the ops stay pending, in order, and are sent again; none is lost or sent twice after an answer.
//  6. A batch is over 64 ops or 256 KB: it is sent in several posts.
//  7. A transition whose neighbours changed is hidden or removed by the phone: it is shown stale (`isStale`), never changed by the phone.
import { now as clockNow } from './clock.ts';
import { utf8Length } from './bytes.ts';
import { lap } from './lap.ts';
import { boundedOp, mintId, refTooLong } from './runsheet-entries.ts';
import { refusedHere } from './refused.ts';
import {
  apply, decodeOp, decodeSheet, emptySheet, onAirEntry, ahead as aheadOf, heard as heardOf, entryById,
  type At, type By, type Entry, type Op, type Outcome, type Result, type Sheet, type State,
} from './runsheet-model.ts';

export const MAX_AHEAD = 100;
export const MAX_BATCH_OPS = 64;
export const MAX_BATCH_BYTES = 256 * 1024;
/** After a post the route did not take, the next waits the route's Retry-After, or 30 s doubling to 5 min (a 429 or an offline phone is not posted to every tick). The sign-out's settle posts whatever this says. */
export const POST_BACKOFF_BASE_MS = 30_000, POST_BACKOFF_MAX_MS = 300_000;
/** The pending list is bounded: past this many ops the oldest WHOLE ENTRIES' chains are dropped (see `bound`), said in the log and counted in `lostPending`. About 700 entries offline. */
export const MAX_PENDING = 2000;

/** Where an entry was when it left the air: the server block being spoken (`last_block`) and the seconds into the entry. */
export type AirReport = { block: number; seconds: number; /** When the deck wrote the line (RFC 3339): the verdict is stamped with the deck's time, never the pump's. */ at?: string };
export const NO_REPORT: AirReport = { block: 0, seconds: 0 };

export type PostOutcome =
  | { kind: 'answered'; results: Result[] }          // the route answered 200: every op of the batch is now the server's
  | { kind: 'answeredEpoch'; results: Result[]; epoch: number }   // 200 with a `sheet_epoch`: the server's sheet was repaired; take it
  | { kind: 'notYet'; retryAfterMs?: number }       // 404, 501, 5xx, 429: the ops stay pending; `retryAfterMs` is the route's Retry-After when it sent one
  | { kind: 'offline' }                              // no network or the computer did not answer: the ops stay pending
  | { kind: 'unsent' };                              // Exact refused the request (its answer was let go: refused.ts), so it was never made: no failure, nothing backs off, the ops stay pending

export interface Poster {
  /** `world` is the account generation the batch was made under: a poster refuses (offline) when the account has moved on. */
  post(ops: Op[], epoch: number, world?: number): Promise<PostOutcome>;
  /** GET /api/autoradio/sheet: the server's whole sheet, or undefined when it cannot be had. */
  fetchSheet(): Promise<Sheet | undefined>;
}

/** Where the store keeps itself between launches: a file's text, or nothing. */
export interface Storage { read(): Promise<string | undefined>; write(text: string): Promise<void>; remove(): Promise<void>; }

export type Requester = (path: string, opts?: { method?: 'GET' | 'POST'; body?: unknown; /** the account generation the request is for (api.ts `opts.world`) */ world?: number }) => Promise<{ body: unknown }>;
const statusOf = (e: unknown): number | undefined => {
  const s = (e as { status?: unknown })?.status;
  if (typeof s === 'number') return s;
  const m = /answered (\d{3})/.exec(String((e as Error)?.message ?? ''));
  return m ? Number(m[1]) : undefined;
};

/** The run sheet route on the listener's computer (signed in: pass `authedJSON`). `generation` is the account generation now: a batch made under an older one is never sent.
 *  What a status means: 404/501/503/429/5xx and 403/408/409 and every 4xx not named below are "not yet" (the ops stay pending and are sent again); only a body the server will
 *  never take (400, 413, 422) drops ops, and for a batch of more than one the ops are sent one at a time first, so only the op the server refuses is dropped. */
export function routePoster(request: Requester, generation?: () => number): Poster {
  const send = async (ops: Op[], epoch: number, world?: number): Promise<PostOutcome | { kind: 'refused'; status: number }> => {
    if (world !== undefined && generation && generation() !== world) return { kind: 'offline' };
    try {
      const r = await request('/api/autoradio/sheet/ops', { method: 'POST', body: epoch > 0 ? { ops, sheet_epoch: epoch } : { ops }, ...(world !== undefined ? { world } : {}) });
      const b = (r.body ?? {}) as { results?: Result[]; sheet_epoch?: number };
      const results = Array.isArray(b.results) ? b.results : [];
      if (typeof b.sheet_epoch === 'number' && b.sheet_epoch > 0) return { kind: 'answeredEpoch', results, epoch: b.sheet_epoch };
      return { kind: 'answered', results };
    } catch (e) {
      if (refusedHere(e)) return { kind: 'unsent' };
      const st = statusOf(e);
      if (st === 400 || st === 413 || st === 422) return { kind: 'refused', status: st };
      if (st !== undefined) { const ra = (e as { retryAfter?: unknown })?.retryAfter; return typeof ra === 'number' && ra > 0 ? { kind: 'notYet', retryAfterMs: Math.min(ra, 3600) * 1000 } : { kind: 'notYet' }; }     // 404, 5xx, 429, 403, 408, 409 and the rest: the route may take it later (its Retry-After, when it said)
      return { kind: 'offline' };
    }
  };
  return {
    async post(ops, epoch, world) {
      const out = await send(ops, epoch, world);
      if (out.kind !== 'refused') return out;
      if (ops.length <= 1) return { kind: 'answered', results: ops.map((o) => ({ op_id: o.op_id, applied: false, dropped: 'refused_' + out.status, version: 0 })) };
      // One at a time: the op the server refuses is dropped; the rest are taken (an op_id the server already has changes nothing). A route that does not answer leaves the whole batch pending.
      const results: Result[] = []; let epochOut = 0;
      for (const op of ops) {
        const one = await send([op], epoch, world);
        if (one.kind === 'refused') { results.push({ op_id: op.op_id, applied: false, dropped: 'refused_' + one.status, version: 0 }); continue; }
        if (one.kind === 'notYet' || one.kind === 'offline' || one.kind === 'unsent') return one;
        results.push(...one.results);
        if (one.kind === 'answeredEpoch') epochOut = one.epoch;
      }
      return epochOut > 0 ? { kind: 'answeredEpoch', results, epoch: epochOut } : { kind: 'answered', results };
    },
    async fetchSheet() {
      try { return decodeSheet((await request('/api/autoradio/sheet')).body); } catch { return undefined; }
    },
  };
}

/** Nothing the phone posts names a place on the phone: a `file://` address, the phone's home or its temporary folder. */
const DEVICE_PATHS = ['file://', '/private/var/', '/var/mobile/'] as const;
function hasDevicePath(v: unknown, home: string, tmp: string): boolean {
  if (typeof v === 'string') {
    for (const n of DEVICE_PATHS) if (v.includes(n)) return true;
    return (home.length > 4 && v.includes(home)) || (tmp.length > 4 && v.includes(tmp));
  }
  if (Array.isArray(v)) { for (const x of v) if (hasDevicePath(x, home, tmp)) return true; return false; }
  if (v && typeof v === 'object') { for (const k of Object.keys(v)) if (hasDevicePath((v as Record<string, unknown>)[k], home, tmp)) return true; }
  return false;
}
export function namesDevicePath(op: Op, home = '', tmp = ''): boolean { return hasDevicePath(op, home, tmp); }

export type StoreOptions = {
  storage?: Storage; poster?: Poster;
  /** The clock for `ended.at`. The reducer reads none. */
  now?: () => Date;
  /** The monotonic-like clock (ms) for post backoff; defaults to `now().getTime()`. */
  backoffNow?: () => number;
  /** Where the phone's home and temp folders are, so a path of the phone is never posted. */
  home?: string; tmp?: string;
  /** The account generation now; an op from the desk made under an older one is refused. */
  generation?: () => number;
};

export class RunSheetStore {
  sheet: Sheet = emptySheet();
  /** Ops the phone applied that the server has not answered yet, oldest first. */
  pending: Op[] = [];
  /** The server's `sheet_epoch` the phone holds (0: none): sent with every post; when the server's differs, the phone takes the server's sheet. */
  sheetEpoch = 0;
  onChange?: () => void;
  poster?: Poster;
  now: () => Date;
  /** Tests wait on this. */
  flushTask?: Promise<void>;
  /** A post is in flight now. */
  get isFlushing(): boolean { return this.flushing; }
  private storage?: Storage;
  private flushing = false;
  private holdUntil = 0; private postFails = 0;
  private backoffNow: () => number;
  /** How many pending air reports the bound dropped (the phone was offline for days): for the log and the Account screen to say. */
  lostPending = 0;
  private home: string; private tmp: string;
  private generation: () => number;
  /** Moves at every wipe: an answer that was awaited across a wipe belongs to the account that left and is dropped. */
  private era = 0;
  private savePromise: Promise<void> | null = null;
  private saveDirty = false;
  private opBytes = new WeakMap<Op, number>();

  constructor(o: StoreOptions = {}) {
    this.storage = o.storage; this.poster = o.poster; this.now = o.now ?? clockNow;
    this.backoffNow = o.backoffNow ?? (() => this.now().getTime());
    this.home = o.home ?? ''; this.tmp = o.tmp ?? ''; this.generation = o.generation ?? (() => 0);
  }

  // ---- views ----
  onAir = (): Entry | undefined => onAirEntry(this.sheet);
  ahead = (limit = Infinity): Entry[] => aheadOf(this.sheet, limit);
  heard = (limit = Infinity): Entry[] => heardOf(this.sheet, limit);
  entry = (id: string): Entry | undefined => entryById(this.sheet, id);
  /** The seconds the entries ahead will take, by their estimates. */
  get aheadSeconds(): number { return this.ahead().reduce((a, e) => a + e.est_seconds, 0); }

  /** A transition was written for two neighbours. It is stale when the entry before it or the entry after it is no longer the one it was
   *  written for. The phone only shows that; the desk's next write may rewrite it. */
  isStale(e: Entry): boolean {
    if (e.kind !== 'transition' || e.state !== 'ahead' || !e.between) return false;
    const es = this.sheet.entries, i = es.findIndex((x) => x.id === e.id);
    if (i < 0) return false;
    const before = i > 0 ? es[i - 1].id : '', after = i + 1 < es.length ? es[i + 1].id : '';
    return before !== e.between.after || after !== e.between.before;
  }

  // ---- applying ----

  /** The one way the phone changes the sheet. An applied op is kept pending and posted. */
  apply(op: Op): Result { return this.run(op, false); }

  /** An op that came from the desk's side (the feed, later the master stream): applied here, never posted back. */
  applyFromDesk(op: Op, generation?: number): Result {
    if (generation !== undefined && generation !== this.generation()) return { op_id: op.op_id, applied: false, dropped: 'stale_account', version: this.sheet.version };
    return this.run(op, true);
  }

  private run(input: Op, remote: boolean): Result {
    let op = boundedOp(input);            // the server's field bounds: cut here, never dropped there
    if (op.op === 'place' && op.entry && op.entry.state === 'ahead' && op.at !== 'now' && this.ahead().length >= MAX_AHEAD) {
      // The reducer does not cap the ahead list; the phone does. A listener's own placement is never refused: it takes the place of the
      // last entry. The desk's is refused.
      const last = this.ahead().at(-1);
      if (op.by !== 'listener' || !last) return { op_id: op.op_id, applied: false, dropped: 'ahead_full', version: this.sheet.version };
      this.run({ op_id: this.mintOpId(), by: 'phone', op: 'remove', id: last.id, base_version: 0, reason: "ahead_full: a listener's placement took the last place" }, false);
    }
    // A ref cannot be cut (it names the thing): an entry whose ref is over the server's bound is not placed, and the listener is told in plain words.
    if (!remote && op.op === 'place' && op.entry && refTooLong(op.entry)) return { op_id: op.op_id, applied: false, dropped: 'ref_too_long', version: this.sheet.version };
    if (!remote && namesDevicePath(op, this.home, this.tmp)) return { op_id: op.op_id, applied: false, dropped: 'local_path', version: this.sheet.version };
    if ((op.op === 'previous' || op.op === 'clear') && !remote) op = { ...op, base_version: this.sheet.version };
    lap('op: before apply');
    const { sheet, result } = apply(this.sheet, op);
    lap('op: after apply');
    if (!result.applied) { console.log(`runsheet: ${op.op}${op.at ? ' ' + op.at : ''} refused: ${result.dropped ?? 'no reason given'}`); return result; }
    this.sheet = sheet;
    if (!remote) { this.pending.push(op); this.bound(); }
    void this.save();
    this.onChange?.();
    if (!remote) this.flush();
    return result;
  }

  /** The pending list's bound (`MAX_PENDING`). The rule: whole entries go, never single ops. The ops of one entry (its place, its air reports, its end) are one chain; an end kept without its place, or an `on_air` dropped with its `heard`
   *  kept, would be refused by the server. Chains of entries that are over (heard or skipped, or a skip) go first, then chains that are only reports, then the oldest of the rest, and the newest chain only if that is not enough; a listener's act (place, remove, move, skip, clear, previous) is not a report; an op that names no entry is a chain of its own. Said in the log and
   *  counted in `lostPending` (the pulse's log line carries it). */
  private bound(): void {
    const over = this.pending.length - MAX_PENDING;
    if (over <= 0) return;
    const key = (o: Op): string => o.entry?.id ?? o.id ?? o.op_id;
    const order: string[] = [], size = new Map<string, number>(), finished = new Set<string>(), acts = new Set<string>();
    for (const o of this.pending) {
      const k = key(o); if (!size.has(k)) order.push(k); size.set(k, (size.get(k) ?? 0) + 1);
      if ((o.op === 'aired' && (o.state === 'heard' || o.state === 'skipped')) || o.op === 'skip') finished.add(k);       // the entry is over (a skip of the one on air ends it)
      if (o.op !== 'aired') acts.add(k);                                                                                  // a place, remove, move, skip, clear or previous is the listener's act: not a report
    }
    // Over entries first, then chains that are only reports, then the oldest of the rest, and last (only if the excess is still not met) the newest chain.
    const newest = key(this.pending[this.pending.length - 1]);
    const rank = (k: string): number => (finished.has(k) ? 0 : !acts.has(k) ? 1 : 2);
    const victims = [...order.filter((k) => k !== newest)].sort((x, y) => rank(x) - rank(y)).concat(order.includes(newest) ? [newest] : []);
    const drop = new Set<string>(); let n = 0;
    for (const k of victims) { if (n >= over) break; drop.add(k); n += size.get(k) ?? 0; }
    if (n === 0) return;
    this.pending = this.pending.filter((o) => !drop.has(key(o)));
    this.lostPending += n;
    console.log(`runsheet: ${this.pending.length + n} ops were pending offline, past ${MAX_PENDING}: ${n} ops of ${drop.size} whole entries (the oldest) were dropped (${this.lostPending} in all this launch)`);
  }
  mintOpId = (): string => mintId('p-');
  /** The deck's own time when it gave one (RFC 3339, the fraction cut), else the clock's. */
  private stamp = (at?: string): string => (at && !Number.isNaN(Date.parse(at)) ? new Date(at).toISOString() : this.now().toISOString()).replace(/\.\d{3}Z$/, 'Z');

  // ---- the ops the app makes (each is one op with a fresh op_id) ----

  /** `place now` cuts the entry on air: the cut is reported with where it was cut (`ended.last_block`, `position_seconds`). */
  place(e: Entry, at: At, o: { after?: string; by?: By; reason?: string; cutting?: AirReport } = {}): Result {
    const by = o.by ?? e.placed_by;
    const op: Op = { op_id: this.mintOpId(), by, op: 'place', at, entry: e, base_version: 0 };
    if (o.after !== undefined) op.after = o.after;
    if (o.cutting) { op.ended = { outcome: 'cut', at: this.stamp(o.cutting.at), last_block: o.cutting.block }; op.position_seconds = o.cutting.seconds; }
    const reason = by === 'desk' ? (o.reason ?? 'the desk wrote it') : o.reason;
    if (reason !== undefined) op.reason = reason;
    return this.apply(op);
  }
  /** A listener's removal is by the listener. The phone's own rules (a stale entry, an orphaned transition, a replaced opening) are `by: phone` with a reason. */
  remove(id: string, by: By = 'listener', reason?: string): Result {
    return this.apply({ op_id: this.mintOpId(), by, op: 'remove', id, base_version: 0, ...(reason !== undefined ? { reason } : {}) });
  }
  move(id: string, at: At, after?: string): Result {
    return this.apply({ op_id: this.mintOpId(), by: 'listener', op: 'move', at, id, base_version: 0, ...(after !== undefined ? { after } : {}) });
  }
  /** Skip, the next button, a swipe on the now-playing card, the lock screen's next and "skip" by voice: all this one op. Undefined when nothing is on air. */
  skipOnAir(report: AirReport = NO_REPORT, by: By = 'listener'): Result | undefined {
    const e = this.onAir();
    if (!e) return undefined;
    return this.apply({ op_id: this.mintOpId(), by, op: 'skip', id: e.id, base_version: 0, ended: { outcome: 'skipped', at: this.stamp(report.at), last_block: report.block }, position_seconds: report.seconds });
  }
  previous(by: By = 'listener'): Result { return this.apply({ op_id: this.mintOpId(), by, op: 'previous', base_version: this.sheet.version }); }
  clearAhead(by: By = 'listener', reason?: string): Result {
    return this.apply({ op_id: this.mintOpId(), by, op: 'clear', base_version: this.sheet.version, ...(reason !== undefined ? { reason } : {}) });
  }
  /** The phone reports that an entry is now on air. */
  airedOnAir(id: string, positionSeconds = 0): Result {
    return this.apply({ op_id: this.mintOpId(), by: 'phone', op: 'aired', id, state: 'on_air', position_seconds: positionSeconds, base_version: 0 });
  }
  /** The phone reports how the entry on air ended: heard (it finished, or was left or cut) or skipped. */
  airedEnded(id: string, state: State, outcome: Outcome, report: AirReport = NO_REPORT, reason?: string): Result {
    return this.apply({
      op_id: this.mintOpId(), by: 'phone', op: 'aired', id, state, ended: { outcome, at: this.stamp(report.at), last_block: report.block },
      position_seconds: report.seconds, base_version: 0, ...(reason !== undefined ? { reason } : {}),
    });
  }

  // ---- posting ----

  /** Send what is pending. One post at a time; in order; the batch is at most 64 ops and 256 KB. No timer sends again: a timer belongs to the answer that arms it, and Exact refuses it once that answer is let go
   *  or has replied (docs/problems/radio-restore-empty-after-let-go-2026-11-25.md). The radio's pulse says `write` while `canPost`, and `radioWrite` (a mutation) flushes. */
  flush(force = false): void {
    if (this.flushing || !this.poster || this.pending.length === 0) return;
    if (!force && this.held()) return;
    this.flushing = true;
    this.flushTask = (async () => {
      try {
        for (;;) {
          const poster = this.poster;
          if (!poster || this.pending.length === 0) return;
          const batch = this.nextBatch();
          const era = this.era, world = this.generation();
          const out = await poster.post(batch, this.sheetEpoch, world);
          if (era !== this.era || this.poster !== poster || this.generation() !== world) return;   // signed out meanwhile: the answer is the old account's
          if (out.kind === 'answered') { this.postFails = 0; this.holdUntil = 0; this.acknowledge(batch, out.results); }
          else if (out.kind === 'answeredEpoch') {
            this.postFails = 0; this.holdUntil = 0; this.acknowledge(batch, out.results);
            if (out.epoch !== this.sheetEpoch) await this.takeServerSheet(poster, out.epoch);
          } else if (out.kind === 'unsent') return;
          else { this.failedPost(out.kind === 'notYet' ? out.retryAfterMs : undefined); return; }
        }
      } finally { this.flushing = false; }
    })();
  }

  /** The server answered these ops. They leave the pending list. An entry the server dropped (it is not on the sheet and never was: the
   *  server's bound, a replay that could not fold it, a record too large) is taken off the local sheet, quietly. A `duplicate` is the server
   *  already having it. The version is never taken from a result. */
  acknowledge(batch: Op[], results: Result[]): void {
    const ids = new Set(batch.map((o) => o.op_id));
    this.pending = this.pending.filter((o) => !ids.has(o.op_id));
    const byId = new Map(results.map((r) => [r.op_id, r]));
    let changed = false;
    for (const op of batch) {
      if (op.op !== 'place') continue;
      const r = byId.get(op.op_id), id = op.entry?.id;
      if (!r || r.applied || !id) continue;
      if (r.dropped === 'duplicate_id') {
        // The server already has this id (a kept entry, written by the desk): its copy stays, and so does ours. A place-now put ours on air
        // here, but the server only airs an entry through `aired on_air` (its takeover rule); without it the server's copy would stay ahead
        // forever and the later end op would be refused (ahead -> heard is bad_transition). It goes first among what is pending.
        if (op.at === 'now' && this.entry(id)) this.pending.unshift({ op_id: this.mintOpId(), by: 'phone', op: 'aired', id, state: 'on_air', position_seconds: 0, base_version: 0 });
        continue;
      }
      if (r.dropped === 'duplicate') continue;
      const i = this.sheet.entries.findIndex((e) => e.id === id);
      if (i < 0 || this.sheet.entries[i].state !== 'ahead') continue;
      this.sheet.entries.splice(i, 1); changed = true;
    }
    void this.save();
    if (changed) this.onChange?.();
  }

  /** The server's sheet replaces the local one (its epoch is then the phone's); what the phone has done since and the server has not answered
   *  is applied on top again, in order. */
  async takeServerSheet(poster: Poster, epoch: number): Promise<void> {
    const era = this.era;
    const theirs = await poster.fetchSheet();
    if (!theirs || era !== this.era || this.poster !== poster) return;     // a wipe came while it was fetched: never written for the next account
    this.adopt(theirs, theirs.sheet_epoch > 0 ? theirs.sheet_epoch : epoch);
  }
  /** Replace the local sheet with `theirs` (a GET, or a full `sheet` stream event) and remember its epoch; pending ops are applied again on top. */
  adopt(theirs: Sheet, epoch: number): void {
    let s = theirs;
    for (const op of this.pending) s = apply(s, op).sheet;
    this.sheet = s; this.sheetEpoch = epoch;
    void this.save(); this.onChange?.();
  }

  private nextBatch(): Op[] {
    const out: Op[] = [];
    let bytes = 0;
    for (const op of this.pending) {
      let n = this.opBytes.get(op);
      if (n === undefined) { n = utf8Length(JSON.stringify(op)); this.opBytes.set(op, n); }
      if (out.length > 0 && (out.length >= MAX_BATCH_OPS || bytes + n > MAX_BATCH_BYTES)) break;
      out.push(op); bytes += n;
    }
    return out;
  }
  /** Waiting out a Retry-After or a backoff (by the backoff clock; with no time known a failed post holds until time advances or a forced flush, never a pulse loop). */
  private held(): boolean { const t = this.backoffNow(); return this.holdUntil > 0 && (t <= 0 || t < this.holdUntil); }
  /** Whether a post would be tried now: the pulse does not call for one while the store backs off. */
  get canPost(): boolean { return this.pending.length > 0 && !this.flushing && !this.held(); }
  private failedPost(retryAfterMs?: number): void {
    this.postFails += 1;
    const wait = Math.max(retryAfterMs ?? 0, Math.min(POST_BACKOFF_MAX_MS, POST_BACKOFF_BASE_MS * 2 ** (this.postFails - 1)));
    const t = this.backoffNow();
    this.holdUntil = Math.max(1, t) + wait;
  }

  // ---- sign-out ----

  /** Sign-out, after playback stopped: wait up to `timeoutMs` for the pending ops (the "left" report among them) to reach the computer while
   *  the old key is still held. What is not answered by then is dropped by `wipe()`: pending ops are never sent under a later account. */
  // The one timer left in the store: a 50 ms poll, only at sign-out (rt.signOut, from wipeRadio or the hold's `stopAll`). Not safe if that answer is let go meanwhile: the next setTimeout throws, the
  // sign-out rejects before `wipe()`, and in the `stopAll` path the sheet is not wiped in memory (wipeRadio still removes the file in its `finally`). Recorded, not changed here.
  async settlePending(timeoutMs: number): Promise<void> {
    this.flush(true);
    for (let waited = 0; this.pending.length > 0 && waited < timeoutMs; waited += 50) await new Promise((r) => setTimeout(r, 50));
  }
  /** Sign-out: the sheet, its heard tail, the pending ops and the epoch go, in memory and on disk; the poster goes too, so nothing of this
   *  account is posted afterwards. */
  async wipe(): Promise<void> {
    this.era += 1;
    this.sheet = emptySheet(); this.pending = []; this.sheetEpoch = 0; this.poster = undefined; this.saveDirty = false;
    const storage = this.storage;
    if (storage) {
      // A write already started lands first, then the file goes; the write loop sees saveDirty false and stops.
      await (this.savePromise ?? Promise.resolve()).catch(() => undefined);
      try { await storage.remove(); } catch { /* absent */ }
    }
    this.onChange?.();
  }

  // ---- saving ----

  /** Writes are coalesced per synchronous stretch: every op calls save() and the first call schedules one drain on the next
   *  microtask, so forty placements in one turn make ONE stringify and ONE write. A save asked while a write runs makes ONE
   *  trailing write with the state then. */
  save(): Promise<void> {
    const storage = this.storage;
    if (!storage) return Promise.resolve();
    this.saveDirty = true;
    if (this.savePromise) return this.savePromise;
    const era = this.era;
    let mine!: Promise<void>;
    mine = (async (): Promise<void> => {
      await Promise.resolve();                                  // let the synchronous turn's ops land before snapshotting
      try {
        while (this.saveDirty && era === this.era) {
          this.saveDirty = false;
          lap('save: before stringify');
          const text = JSON.stringify({ sheet: this.sheet, pending: this.pending, epoch: this.sheetEpoch });
          lap(`save: after stringify, ${text.length} chars`);        // a length only, never content
          if (era !== this.era) break;
          await storage.write(text).catch(() => undefined);
          lap('save: after write');
        }
      } finally { if (this.savePromise === mine) this.savePromise = null; }
    })();
    this.savePromise = mine;
    return mine;
  }

  /** The sheet and the pending ops from the last launch. Nothing plays here. An entry that was on air when the app died stays on air: it was
   *  neither heard nor skipped, and the runtime (its `recover`) takes it up at the listener's place or, if the listener had paused it, leaves it
   *  waiting for Play. Nothing is posted for it until it really ends. */
  async restore(recover?: (store: RunSheetStore) => void): Promise<void> { this.restoreFrom(await this.readSaved(), recover); }
  /** The saved text, or undefined when there is none. A read that fails throws: a refused read is not an empty sheet, and the caller restores again later. */
  readSaved(): Promise<string | undefined> { return this.storage ? this.storage.read() : Promise.resolve(undefined); }
  /** The restore on text already read. Synchronous, so a caller decides after its reads whether to take it (radio-runtime.ts `restore`). It starts no post of its own; an op it applies (a verdict the
   *  deck journalled, applied by `recover`) starts one through `run`, as every applied op does, in the hold that restores. */
  restoreFrom(text: string | undefined, recover?: (store: RunSheetStore) => void): void {
    if (!text) return;
    let saved: { sheet: unknown; pending: unknown[]; epoch?: number };
    let sheet: Sheet; const pending: Op[] = []; let lost = 0;
    try { saved = JSON.parse(text); sheet = decodeSheet(saved.sheet); }
    catch (e) { console.log(`runsheet: restore: the saved sheet could not be decoded (${e instanceof Error ? e.message : 'not JSON'}): the radio starts with an empty sheet and the next save replaces the file`); return; }          // nothing half-restored
    for (const raw of Array.isArray(saved.pending) ? saved.pending : []) { try { pending.push(decodeOp(raw)); } catch { lost += 1; } }
    if (lost > 0) console.log(`runsheet: restore: ${lost} pending op${lost === 1 ? '' : 's'} could not be read and ${lost === 1 ? 'was' : 'were'} dropped; ${pending.length} kept`);
    this.sheet = sheet; this.pending = pending; this.sheetEpoch = saved.epoch ?? 0;
    this.bound();                                                                       // a file written before the bound, or by a longer offline stretch, is trimmed by the same rule
    recover?.(this);                      // what the deck journalled while shared code was not running (the runtime reads it): a verdict heard stays, and the entry left on air is taken up
    void this.save();
    this.onChange?.();
  }
}

// ---- the seam to the signed-in routes, and sign-out ----

/** The store's requester over the signed-in seam (`authedJSON`): pass `routePoster(signedInRequester(authedJSON))` as the poster. HTTP errors
 *  carry `status`, which `routePoster` reads; a signed-out call (no session) is "offline": the ops stay pending and nothing is lost. */
export const signedInRequester = (authedJSON: (path: string, o?: { method?: 'GET' | 'POST'; body?: unknown }) => Promise<{ body: unknown }>): Requester =>
  (path, opts) => authedJSON(path, opts);
