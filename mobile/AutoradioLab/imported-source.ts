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
 * A read that found a change says so (`changed`: the runtime indexes again). A read that fails keeps what was held and is tried at the next read no sooner than RETRY_MS after; one that lands after the account moved is dropped.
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
  constructor(private load: () => Promise<Doc[]>, private generation: () => number, private changed: () => void, private now: () => number = () => 0) {}
  /** Something that can change the folder has happened here: the next read lists it again. */
  invalidate(): void { this.dirty = true; }
  async docs(): Promise<Doc[]> {
    const g = this.generation();
    if (this.heldGen !== null && this.heldGen !== g) { this.held = []; this.loadedAt = null; this.dirty = false; this.retryAt = 0; }      // another account: nothing of the last one is shown
    this.heldGen = g;
    const t = this.now();
    const due = this.loadedAt === null || this.dirty || t - this.loadedAt >= REREAD_MS;
    if (due && t >= this.retryAt && (this.reading === null || this.readingGen !== g)) {
      this.dirty = false;
      const p: Promise<void> = this.load().then((docs) => {
        if (g !== this.generation()) return;
        const same = docs.length === this.held.length && docs.every((d, i) => d.id === this.held[i].id && d.key === this.held[i].key);
        this.held = docs; this.loadedAt = this.now(); this.retryAt = 0;
        if (!same) this.changed();
      }, () => { if (g === this.generation()) { this.dirty = true; this.retryAt = this.now() + RETRY_MS; } }).finally(() => { if (this.reading === p) this.reading = null; });
      this.reading = p; this.readingGen = g;
    }
    return this.held;
  }
  /** The titles last read (the launcher's rows). */
  get titles(): Doc[] { return this.held; }
  reset(): void { this.held = []; this.reading = null; this.heldGen = null; this.loadedAt = null; this.dirty = false; this.retryAt = 0; }
}
