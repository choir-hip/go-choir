// The Files client asks a read again when the server's own front answers 502, 503 or 504, or the network fails (docs/problems/the-phone-lists-a-folder-on-every-index-pass-and-files-keeps-a-503-2026-11-28.md, defect 2).
// The failure list, written before the code:
//  R9 a sign-out (or another account) during the wait ends the retry with the first error and sends nothing more.   R10 a statusless error that is not a transport failure (malformed answer, abort, an answer let go) is one try; "network: ..." and "timeout: ..." are asked again.
//  R11 a rename and a download to disk that get a 503 are one try; the delete is exactly one.   R12 a late answer for the folder left is that folder's own listing (its path), never the new folder's.
//  R1 a 503 then a 200 shows the list (one retry, after 1 s).   R2 a 503 three times shows the error after exactly three tries, waits 1 s then 3 s.
//  R3 a 404 is one try.   R4 a 401, 403 and 500 are one try.   R5 an upload that gets a 503 is one try (a write is never asked again); so are mkdir, delete and rename.
//  R6 a network error (no status) is asked again; a sign-out error is not.   R7 a 502 and a 504 are asked again.   R8 a file fetch (a read) is asked again too.
import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import { SignedOutError, nextGeneration, HTTPError } from './api.ts';
import * as F from './files.ts';

let calls: { method: string; path: string }[] = [];
let script: unknown[] = [];            // what each GET does in turn: a status number throws it, 'ok' answers the list
let waits: number[] = [];
const status = (n: number) => Object.assign(new Error('s' + n), { status: n });
const net: F.Net = {
  json: async (path: string, o: any = {}) => {
    calls.push({ method: o.method ?? 'GET', path });
    const s = (o.method ?? 'GET') === 'GET' ? script.shift() ?? 'ok' : script.shift() ?? 'ok';
    if (s === 'ok') return { body: [{ name: 'a.txt', type: 'file', size: 1, modified: '2026-11-18T10:00:00Z' }], serverTime: 1, raw: '' };
    throw typeof s === 'number' ? status(s) : s;
  },
  bytes: async (path: string) => {
    calls.push({ method: 'GET', path });
    const s = script.shift() ?? 'ok';
    if (s !== 'ok') throw typeof s === 'number' ? status(s) : s;
    return { bytes: new Uint8Array([1]), contentType: '' };
  },
  toFile: async () => ({ bytes: 0, contentType: '' }),
};
const storage = { fs: { readFile: async () => new Uint8Array([1]), atomicWriteFile: async () => {}, writeFile: async () => {}, stat: async () => ({ size: 1 }), mkdir: async () => {}, rm: async () => {} } } as never;
const realSleep = F.retry.sleep;
afterEach(() => { F.retry.sleep = realSleep; });
beforeEach(() => { F.forget(); calls = []; script = []; waits = []; F.retry.sleep = async (ms) => { waits.push(ms); }; });
const list = () => F.fileList({ path: '/', mode: 'browse', sort: 'name', desc: false, query: '' }, storage, net);

describe('R the Files client asks a refused read again', () => {
  test('R1 a 503 then a 200 shows the list', async () => {
    script = [503];
    const l = await list();
    expect(l.status).toBe('ready'); expect(l.count).toBe(1); expect(calls.length).toBe(2); expect(waits).toEqual([1000]);
  });
  test('R2 three 503s show the error after exactly three tries', async () => {
    script = [503, 503, 503];
    const l = await list();
    expect(l.status).toBe('error'); expect(l.message).toBe('Could not read your files.'); expect(calls.length).toBe(3); expect(waits).toEqual([1000, 3000]);
  });
  test('R3 a 404 is one try', async () => {
    script = [404]; const l = await list();
    expect(l.status).toBe('error'); expect(calls.length).toBe(1); expect(waits).toEqual([]);
  });
  test('R4 other 4xx and a 500 are one try each', async () => {
    for (const s of [401, 403, 409, 500]) { calls = []; script = [s]; await list(); expect(calls.length).toBe(1); }
  });
  test('R5 a write that gets a 503 is one try', async () => {
    script = [503]; await F.fileMkdir({ dir: '/', name: 'x' }, storage, net); expect(calls.filter((c) => c.method === 'POST').length).toBe(1);
    calls = []; script = [503]; await F.fileDelete({ path: '/a.txt' }, storage, net).catch(() => undefined); expect(calls.filter((c) => c.method === 'DELETE').length).toBe(1);
    calls = []; waits = []; script = [503];
    await F.fileUpload({ from: 'app:/tmp/picked/a.txt', name: 'a.txt', dir: '/' }, storage, net);
    expect(calls.filter((c) => c.method === 'PUT').length).toBe(1); expect(waits).toEqual([]);
  });
  test('R6 a network error is asked again, a sign-out is not', async () => {
    script = [new Error('network: request failed')]; expect((await list()).status).toBe('ready'); expect(calls.length).toBe(2);
    calls = []; script = [new SignedOutError('x', 'none')]; expect((await list()).status).toBe('error'); expect(calls.length).toBe(1);
  });
  test('R7 a 502 and a 504 are asked again', async () => {
    script = [502, 504]; expect((await list()).status).toBe('ready'); expect(calls.length).toBe(3);
  });
  test('R8 an entry list for another page (fileEntries) and a file fetch (net.bytes) are asked again', async () => {
    script = [503]; expect((await F.fileEntries('/Imported documents', net)).entries.length).toBe(1); expect(calls.length).toBe(2);
    calls = []; script = [503]; await F.fileTexture({ name: 'a.txt', path: '/a.txt', isDirectory: false, size: 1, modified: null }, storage, net);
    expect(calls.filter((c) => c.method === 'GET' && c.path === '/api/files/a.txt').length).toBe(2);
  });
  test('R9 a sign-out during the wait ends the retry with the first error and sends nothing more', async () => {
    script = [503]; F.retry.sleep = async (ms) => { waits.push(ms); nextGeneration(); };
    const l = await list();
    expect(l.status).toBe('error'); expect(l.message).toBe('Could not read your files.'); expect(calls.length).toBe(1);
  });
  test('R10 only a transport failure and the three statuses are asked again', async () => {
    for (const e of [new Error('/api/files answered a body that is not JSON'), new SyntaxError('x'), Object.assign(new Error('aborted'), { name: 'AbortError' }), new Error('the answer was let go before this fetch'), new HTTPError(429, 'rate limited')]) {
      calls = []; script = [e]; const l = await list(); expect(l.status).toBe('error'); expect(calls.length).toBe(1);
    }
    for (const m of ['network: request failed', 'timeout: request failed']) { calls = []; script = [new Error(m)]; expect((await list()).status).toBe('ready'); expect(calls.length).toBe(2); }
  });
  test('R11 a rename and a download are one try', async () => {
    script = [503]; await F.fileRename({ path: '/a.txt', name: 'b.txt' }, storage, net); expect(calls.filter((c) => c.method === 'PATCH').length).toBe(1);
    const t = net.toFile; let tries = 0; (net as { toFile: F.Net['toFile'] }).toFile = async () => { tries++; throw status(503); };
    await F.fileDownload('/a.mp4', 'app:/cache/files/x/a.mp4', storage, net).catch(() => undefined); (net as { toFile: F.Net['toFile'] }).toFile = t;
    expect(tries).toBe(1);
  });
  test('R12 the answer that comes late for the folder left says it is that folder\'s', async () => {
    let letGo: () => void = () => undefined;
    F.retry.sleep = (ms) => { waits.push(ms); return new Promise<void>((r) => { letGo = r; }); };   // the wait of /Old's retry is held open
    script = [503];
    const old = F.fileList({ path: '/Old', mode: 'browse', sort: 'name', desc: false, query: '' }, storage, net);
    for (let i = 0; i < 20 && waits.length === 0; i++) await Promise.resolve();
    expect(waits).toEqual([1000]);                                                                   // /Old was refused and is waiting
    F.retry.sleep = async () => {};
    const b = await F.fileList({ path: '/New', mode: 'browse', sort: 'name', desc: false, query: '' }, storage, net);
    expect(b.path).toBe('/New');                                                                     // the folder moved to answered while /Old waits
    letGo(); const a = await old;
    expect(a.path).toBe('/Old');                                                                     // the late answer names its own folder, so nothing can take it for /New's
    expect(calls.filter((c) => c.method === 'GET').length).toBe(3);
  });
});
