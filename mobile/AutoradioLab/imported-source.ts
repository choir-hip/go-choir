// The imported documents as a source the retrieval runtime reads without waiting on the network (C-3 of the train review). No imports but a type: it sits outside the api/app cycle.
import type { Doc } from './search.ts';

/** Another device may have changed the folder, and nothing here hears of it: so the list is read again after this long even when nothing on this phone changed it. */
export const REREAD_MS = 5 * 60_000;
/** A list that failed is not tried again sooner than this (the next read after it is the retry). */
export const RETRY_MS = 15_000;

/**
 * The source the retrieval runtime reads on every ask and every index pass (retrieval-live.ts). Reading the folder is a signed-in network list (up to 120 s on a dead link), and a voice answer must never wait on it:
 * `docs()` answers at once with what the last read found, and starts ONE read in the background only when the folder can have changed since: the first read after a launch or a sign-in (the account `generation`
 * moved), `invalidate()` (an import or removal on this phone, the Imported documents page opened: imported.ts `onFolderTouched`), and otherwise no sooner than REREAD_MS after the last read (another device).
 * A read between those returns what is held without a request, a folder that answered nothing included (a drill account has no such folder: 111 of 113 requests in one run were that 404).
 * A read that found a change says so (`changed`: the runtime indexes again). A read that fails keeps what was held and is tried at the next read no sooner than RETRY_MS after (not for a sign-out, not with no clock, and never for an invalidation); one that lands after the account moved is dropped.
 * `now` is the device's clock fact (clock.ts: 0 until native has said), so with no clock only the first read, the generation and `invalidate()` cause a read.
 */
export class ImportedSource {
  private held: Doc[] = [];
  private heldGen: number | null = null;
  private reading: Promise<void> | null = null;
  private readingGen = -1;
  private loadedAt: number | null = null;
  private dirty = false;
  private retryAt = 0;
  private invalidations = 0;
  constructor(private load: () => Promise<Doc[]>, private generation: () => number, private changed: () => void, private now: () => number = () => 0) {}
  /** Something that can change the folder has happened here: the next read lists it again. */
  invalidate(): void { this.dirty = true; this.invalidations++; this.retryAt = 0; }    // the 15 s wait is for the automatic retry only: something that can have changed the folder always loads at the next read
  async docs(): Promise<Doc[]> {
    const g = this.generation();
    if (this.heldGen !== null && this.heldGen !== g) { this.held = []; this.loadedAt = null; this.dirty = false; this.retryAt = 0; }      // another account: nothing of the last one is shown
    this.heldGen = g;
    const t = this.now();
    const due = this.loadedAt === null || this.dirty || t - this.loadedAt >= REREAD_MS;
    const waiting = this.retryAt > t && this.retryAt - t <= RETRY_MS;        // a wait further off than RETRY_MS is a clock that moved back: not a wait
    if (due && !waiting && (this.reading === null || this.readingGen !== g)) {
      this.dirty = false; const seen = this.invalidations;
      // The read is over before `changed` is told: a runtime that reads again from inside `changed` must be able to start the next one.
      const over = (): void => { if (this.reading === p) this.reading = null; };
      const p: Promise<void> = this.load().then((docs) => {
        over();
        if (g !== this.generation()) return;
        const same = docs.length === this.held.length && docs.every((d, i) => d.id === this.held[i].id && d.key === this.held[i].key);
        this.held = docs; this.loadedAt = this.now(); this.retryAt = 0;
        if (!same || this.invalidations !== seen) this.changed();        // an invalidation arrived while this read ran: the runtime reads again now, not at the next ask
      }, (e: unknown) => {
        over();
        if (g !== this.generation()) return;
        this.dirty = true;
        const signedOut = (e as { name?: string } | null)?.name === 'SignedOutError';                    // nobody to list for: no wait (the next account's first read must load)
        const t0 = this.now();
        if (this.invalidations !== seen) { this.changed(); return; }
        if (!signedOut && t0 > 0) this.retryAt = t0 + RETRY_MS;                                            // no clock (0): no wait, so a clock that is not there never locks the source
      }).finally(over);
      this.reading = p; this.readingGen = g;
    }
    return this.held;
  }
  /** The titles last read (the launcher's rows). */
  get titles(): Doc[] { return this.held; }
  reset(): void { this.held = []; this.reading = null; this.heldGen = null; this.loadedAt = null; this.dirty = false; this.retryAt = 0; }
}
