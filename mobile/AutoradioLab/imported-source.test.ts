// C-3 of the train review: a voice answer must never wait on the network listing of the Imported documents folder (up to 120 s on a dead link).
//  X1 docs() answers at once with what the source last read, whatever the loader is doing; the first call starts one read in the background.
//  X2 one read at a time: calls while a read is in flight start no second one; a read that finds a change calls `changed` once.
//  X3 a read that fails keeps what was held; a read that lands after the account moved is dropped.
// The folder is listed only when something that can change it has happened (docs/problems/the-phone-lists-a-folder-on-every-index-pass-and-files-keeps-a-503-2026-11-28.md, defect 1):
//  X4 N reads in a row make one load (a folder that answered empty is remembered the same way).   X5 an invalidation (an import or removal here, the Imported page opened) makes the next read load, once.
//  X6 five minutes after the last load one more read loads (another device may have changed the folder); 4 min 59 s does not.   X7 a change of account generation loads on the next read and shows nothing of the old account.
//  X10 an invalidation within 15 s of a failure loads at the next read (the 15 s wait is for the automatic retry only).   X11 a clock that reads 0 never locks the source: a failure at clock 0 is retried and an invalidation loads.
//  X12 a load that fails because nobody is signed in arms no wait: the next account's first read loads.   X13 an invalidation that arrives during a load that then finds nothing new (or fails) is followed up at once (changed() is called).
//  X8 a load that throws is tried again on the next read but not within 15 s of the failure, and keeps what was held.   X9 an invalidation that arrives while a load is running is not lost.
import { describe, expect, test } from 'bun:test';
import { ImportedSource } from './imported-source.ts';
import type { Doc } from './search.ts';

const d = (id: string): Doc => ({ id, kind: 'document', title: id, text: '', date: 1, source: 'Imported documents', address: `imported:${id}`, key: id });
const tick = (): Promise<void> => new Promise((r) => setTimeout(r, 0));

describe('the imported documents source', () => {
  test('X1 a loader that never answers does not hold the answer', async () => {
    let started = 0;
    const s = new ImportedSource(() => { started++; return new Promise<Doc[]>(() => undefined); }, () => 0, () => undefined, () => 0);
    const t = performance.now();
    expect(await s.docs()).toEqual([]);
    expect(await s.docs()).toEqual([]);
    expect(performance.now() - t).toBeLessThan(50);
    expect(started).toBe(1);
  });
  test('X2 one read at a time, and a change is announced once', async () => {
    let n = 0, changed = 0; let release: (v: Doc[]) => void = () => undefined;
    const s = new ImportedSource(() => { n++; return new Promise<Doc[]>((r) => { release = r; }); }, () => 0, () => { changed++; });
    await s.docs(); await s.docs();
    release([d('a')]); await tick();
    expect(changed).toBe(1);
    expect((await s.docs()).map((x) => x.id)).toEqual(['a']);        // held now; no next read starts (X4)
    expect(n).toBe(1);
    s.invalidate(); await s.docs(); expect(n).toBe(2);
    release([d('a')]); await tick();
    expect(changed).toBe(1);                                         // nothing changed
  });
  test('X3 a failed read keeps what was held; a stale account drops the read', async () => {
    let gen = 0; let mode: 'ok' | 'fail' = 'ok';
    const s = new ImportedSource(async () => { if (mode === 'fail') throw new Error('down'); const g = gen; await tick(); gen = g === 0 ? gen : gen; return [d('a')]; }, () => gen, () => undefined);
    await s.docs(); await tick(); await tick();
    expect((await s.docs()).length).toBe(1);
    mode = 'fail'; await tick(); await tick();
    expect((await s.docs()).length).toBe(1);
    await tick(); await tick();
    const late = new ImportedSource(async () => { await tick(); return [d('z')]; }, () => gen, () => undefined);
    await late.docs(); gen++; await tick(); await tick();
    expect(await late.docs()).toEqual([]);
  });
});

describe('the imported documents source lists the folder only when it can have changed', () => {
  const R = 300_000, RETRY = 15_000;
  const rig = (docs: Doc[] = [d('a')]) => {
    const r = { t: 1_000, gen: 0, loads: 0, fail: false, docs, changed: 0 };
    const s = new ImportedSource(async () => { r.loads++; if (r.fail) throw new Error('down'); return r.docs; }, () => r.gen, () => { r.changed++; }, () => r.t);
    return { r, s };
  };
  test('X4 reads in a row make one load, an empty folder included', async () => {
    const { r, s } = rig();
    for (let i = 0; i < 10; i++) { await s.docs(); await tick(); r.t += 8_000; }
    expect(r.loads).toBe(1);
    const e = rig([]);
    for (let i = 0; i < 10; i++) { await e.s.docs(); await tick(); e.r.t += 8_000; }
    expect(e.r.loads).toBe(1);
  });
  test('X5 an invalidation makes the next read load, once', async () => {
    const { r, s } = rig();
    await s.docs(); await tick(); await s.docs(); await tick(); expect(r.loads).toBe(1);
    s.invalidate(); await s.docs(); await tick(); await s.docs(); await tick();
    expect(r.loads).toBe(2);
  });
  test('X6 five minutes after the last load one more read loads', async () => {
    const { r, s } = rig();
    await s.docs(); await tick();
    r.t += R - 1; await s.docs(); await tick(); expect(r.loads).toBe(1);
    r.t += 1; await s.docs(); await tick(); expect(r.loads).toBe(2);
    await s.docs(); await tick(); expect(r.loads).toBe(2);
  });
  test('X7 a new account generation loads on the next read and shows nothing of the old one', async () => {
    const { r, s } = rig();
    await s.docs(); await tick(); expect((await s.docs()).length).toBe(1);
    r.gen++; r.docs = [];
    expect(await s.docs()).toEqual([]); await tick();
    expect(r.loads).toBe(2);
  });
  test('X8 a load that throws is tried again on the next read, but not within 15 s', async () => {
    const { r, s } = rig();
    await s.docs(); await tick(); expect((await s.docs()).length).toBe(1);
    r.fail = true; r.t += R; await s.docs(); await tick(); expect(r.loads).toBe(2);       // due, and it fails
    r.t += 1_000; await s.docs(); await tick(); expect(r.loads).toBe(2);                   // too soon
    r.t += RETRY - 1_000 - 1; await s.docs(); await tick(); expect(r.loads).toBe(2);
    r.t += 1; r.fail = false; await s.docs(); await tick(); expect(r.loads).toBe(3);       // 15 s after the failure
    expect((await s.docs()).length).toBe(1);
    await s.docs(); await tick(); expect(r.loads).toBe(3);                                 // and it is remembered again
    const f = rig();
    f.r.fail = true; await f.s.docs(); await tick(); await f.s.docs(); expect(f.r.loads).toBe(1);   // a first load that fails is not repeated at once either
    f.r.t += RETRY; await f.s.docs(); await tick(); expect(f.r.loads).toBe(2);
  });
  test('X9 an invalidation during a load is not lost', async () => {
    let release: (v: Doc[]) => void = () => undefined; let loads = 0;
    const s = new ImportedSource(() => { loads++; return new Promise<Doc[]>((r) => { release = r; }); }, () => 0, () => undefined, () => 1_000);
    await s.docs(); s.invalidate(); release([d('a')]); await tick();
    await s.docs(); expect(loads).toBe(2);
  });
  test('X10 an invalidation loads at the next read even right after a failure', async () => {
    const { r, s } = rig();
    r.fail = true; await s.docs(); await tick(); expect(r.loads).toBe(1);
    r.t += 1_000; await s.docs(); await tick(); expect(r.loads).toBe(1);        // the automatic retry still waits
    s.invalidate(); r.fail = false; await s.docs(); await tick(); expect(r.loads).toBe(2);
    expect((await s.docs()).length).toBe(1);
  });
  test('X11 a clock that reads 0 never locks the source', async () => {
    const { r, s } = rig();
    r.t = 0; r.fail = true; await s.docs(); await tick(); expect(r.loads).toBe(1);
    await s.docs(); await tick(); expect(r.loads).toBe(2);                      // no clock, no wait: the next read is the retry
    await s.docs(); await tick(); expect(r.loads).toBe(3);
  });
  test('X11b a clock that moved back after a failure armed a wait does not lock the source', async () => {
    const { r, s } = rig();
    r.t = 1_000_000; r.fail = true; await s.docs(); await tick(); expect(r.loads).toBe(1);     // the wait is armed for 1,015,000
    r.t = 1_001_000; await s.docs(); await tick(); expect(r.loads).toBe(1);                    // a real wait: 14 s to go
    r.t = 10; r.fail = false; const before = r.loads;                                          // the clock moved back; no invalidation
    await s.docs(); await tick(); expect(r.loads).toBe(before + 1);
    expect((await s.docs()).length).toBe(1);
  });
  test('X12 a failure while signed out arms no wait', async () => {
    const { r, s } = rig();
    let signedOut = true;
    const t = new ImportedSource(async () => { r.loads++; if (signedOut) throw Object.assign(new Error('not signed in'), { name: 'SignedOutError' }); return r.docs; }, () => r.gen, () => undefined, () => r.t);
    await t.docs(); await tick(); expect(r.loads).toBe(1);
    signedOut = false; r.t += 1_000; await t.docs(); await tick(); expect(r.loads).toBe(2);
    expect((await t.docs()).length).toBe(1); void s;
  });
  test('X13 an invalidation during a load that finds nothing new is followed up at once', async () => {
    let release: (v: Doc[]) => void = () => undefined; let changed = 0;
    const s = new ImportedSource(() => new Promise<Doc[]>((rs) => { release = rs; }), () => 0, () => { changed++; }, () => 1_000);
    await s.docs(); release([]); await tick(); changed = 0;                      // loaded: empty, nothing new
    s.invalidate(); await s.docs(); s.invalidate(); release([]); await tick();   // second load in flight when the invalidation arrived
    expect(changed).toBe(1);
  });
  test('X13b the runtime reading again from inside `changed` starts the next read at once', async () => {
    let release: (v: Doc[]) => void = () => undefined; let loads = 0;
    const s: ImportedSource = new ImportedSource(() => { loads++; return new Promise<Doc[]>((rs) => { release = rs; }); }, () => 0, () => { void s.docs(); }, () => 1_000);
    await s.docs(); s.invalidate(); expect(loads).toBe(1);                       // an invalidation arrives while the first read runs
    release([d('a')]); await tick();
    expect(loads).toBe(2);                                                       // `changed` read again and that read was not refused as "one in flight"
  });
  test('X13c an invalidation during a read that fails is followed up at once, with no wait', async () => {
    let fail: (e: unknown) => void = () => undefined; let loads = 0; let changed = 0; let t = 1_000;
    const s = new ImportedSource(() => { loads++; return new Promise<Doc[]>((_, rj) => { fail = rj; }); }, () => 0, () => { changed++; }, () => t);
    await s.docs(); s.invalidate(); fail(new Error('down')); await tick();
    expect(changed).toBe(1);
    t += 1; await s.docs(); expect(loads).toBe(2);                               // no 15 s wait was armed
  });
});
