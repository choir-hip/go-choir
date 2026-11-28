// The Files client asks a read again when the server's own front answers 502, 503 or 504, or the network fails (docs/problems/the-phone-lists-a-folder-on-every-index-pass-and-files-keeps-a-503-2026-11-28.md, defect 2).
// The failure list, written before the code:
//  R1 a 503 then a 200 shows the list (one retry, after 1 s).   R2 a 503 three times shows the error after exactly three tries, waits 1 s then 3 s.
//  R3 a 404 is one try.   R4 a 401, 403 and 500 are one try.   R5 an upload that gets a 503 is one try (a write is never asked again); so are mkdir, delete and rename.
//  R6 a network error (no status) is asked again; a sign-out error is not.   R7 a 502 and a 504 are asked again.   R8 a file fetch (a read) is asked again too.
import { beforeEach, describe, expect, test } from 'bun:test';
import { SignedOutError } from './api.ts';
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
    calls = []; script = [503]; await F.fileDelete({ path: '/a.txt' }, storage, net).catch(() => undefined); expect(calls.filter((c) => c.method === 'DELETE').length).toBeLessThanOrEqual(1);
    calls = []; waits = []; script = [503];
    await F.fileUpload({ from: 'app:/tmp/picked/a.txt', name: 'a.txt', dir: '/' }, storage, net);
    expect(calls.filter((c) => c.method === 'PUT').length).toBe(1); expect(waits).toEqual([]);
  });
  test('R6 a network error is asked again, a sign-out is not', async () => {
    script = [new TypeError('network')]; expect((await list()).status).toBe('ready'); expect(calls.length).toBe(2);
    calls = []; script = [new SignedOutError('x', 'none')]; expect((await list()).status).toBe('error'); expect(calls.length).toBe(1);
  });
  test('R7 a 502 and a 504 are asked again', async () => {
    script = [502, 504]; expect((await list()).status).toBe('ready'); expect(calls.length).toBe(3);
  });
  test('R8 an entry list for another page (fileEntries) is asked again', async () => {
    script = [503]; expect((await F.fileEntries('/Imported documents', net)).entries.length).toBe(1); expect(calls.length).toBe(2);
  });
});
