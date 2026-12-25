// The imported documents' data module under bun test: the source called with a fake computer (the signed-in seam stubbed) and a fake storage.
// The failure list, written before the code (each line has a test below; the Swift lists this replaced were ShelfStoreTests, ShelfPDFTests and the Joins import tests):
//  I1 an import puts the picked file on the computer, in the Imported documents folder, through the Files client; the list then names it, and nothing is stored only on the phone.
//  I2 nothing chosen, a name that is not a PDF or an e-book, a file over what the phone can send: a sentence, nothing sent.
//  I3 the same file twice is one document (nothing uploaded again); another file with a taken name gets a numbered name and nothing is overwritten.
//  I4 the folder is made when it is missing, once.   I5 an upload that fails says why in plain words and does not claim "Imported".
//  I6 a file with no text is kept on the computer and the person is told it has no text; a book with no chapters too.
//  I7 the list is read from the computer: another device's import appears; a missing folder is an empty list; a refused key says to sign in; each row has a plain title, a kind, a size and where the person is.
//  I8 opening a document: its text is the computer's (the texture open then the revision), sections are pages or chapters, the place left off is kept and comes back after a relaunch.
//  I9 a second open of the same file version asks the computer nothing; a changed file (size) is asked again; the text copy survives a relaunch of the module.
//  I10 a document gone from the computer says so, and does not show another; a document opened while signed out says to sign in.
//  I11 a section is its blocks with their numbers; a PDF section knows its real page; find folds case and accents; the voice's block is placed in its section.
//  I12 a position beyond the end or below zero is clamped; a place for a section start (block < 0) is that section's first block; the place is wiped with the account and in the wipe list.
//  I13 read aloud and queue answer the words from the chosen block (when it is in the section on screen), else the section's start, as data for the native player; a document with no text hands nothing.
//  I14 the original is copied under the cache for the page view and the share sheet, the bytes never in JavaScript; too large a copy is not made.
//  I15 nothing here deletes a file of the computer, and no word of the page says books, shelf or library.
//  I23 every supported document format can be imported and read (Word, slides, web pages, Markdown and plain text along with PDF and EPUB); plain text and Markdown are read directly from their bytes, rich formats through the computer's extraction, and each has its own kind label and empty-text sentence.
//  I24 a web address is fetched through POST /api/content/import-url with only its url, its readable text is saved as Markdown in /Imported documents/<Title>.md, a bad address or empty text or failed fetch says why and uploads nothing, a taken title gets a number, and the saved page is listed, read and searched like any other document.
//  I25 pasted text is saved as Markdown under an explicit title, a leading # heading or its first meaningful line; blank text is refused and a taken title gets a number.
//  I27 EPUB is read from its own archive bytes by the shared parser (toc, chapters, pictures), not the computer's Markdown; a PDF keeps its pages even when no text was extracted; a malformed/encrypted/oversized EPUB ends in one plain sentence.
import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import * as I from './imported.ts';
import * as F from './files.ts';
import * as M from './imported-model.ts';
import { RadioRuntime } from './radio-runtime.ts';
import { book as bookEntry } from './runsheet-entries.ts';
import type { DeckItem, DeckPort, DeckState } from './deck.ts';
import type { Entry } from './runsheet-model.ts';
import { SignedOutError, nextGeneration, type Reply } from './api.ts';
import { readFileSync } from 'node:fs';
import { WIPES, wipedPaths } from './account.ts';
import { book as makeBook } from './test-epub.ts';

type Call = { method: string; path: string; body?: unknown };
let calls: Call[] = [];
let folder: Map<string, { size: number; modified: string }> | null;       // the Imported documents folder: null = does not exist
let texts: Map<string, string>;                                           // file name -> what the computer read of it
let folderBytes: Map<string, Uint8Array>;                                 // file name -> the bytes the folder holds (read directly by small text files)
let bytesFailOnce: Map<string, number>;                                   // a file whose next byte reads fail (to exercise the computer's fallback)
let urlItem: ((body: unknown) => unknown) | null;                         // POST /api/content/import-url's answer
let fail: ((c: Call) => unknown) | null;
const files = new Map<string, Uint8Array>();
const sizes = new Map<string, number>();
const storage = {
  fs: {
    readFile: async (p: string) => { const b = files.get(p); if (!b) throw new Error('no ' + p); return b; },
    atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); },
    writeFile: async (p: string, d: Uint8Array) => { files.set(p, d); },
    stat: async (p: string) => { if (sizes.has(p)) return { size: sizes.get(p)! }; const b = files.get(p); if (!b) throw new Error('no'); return { size: b.length }; },
    mkdir: async () => {},
    rm: async (p: string) => { for (const m of [files, sizes]) for (const k of [...m.keys()]) if (k === p || k.startsWith(p + '/')) m.delete(k); },       // a folder goes with what is in it, as the host's rm does
  },
} as never;
const NOW = Date.parse('2026-11-21T12:00:00Z');
const dec = (p: string): string => decodeURIComponent(p);
const net: F.Net = {
  json: async (path: string, o: any = {}): Promise<Reply> => {
    const c: Call = { method: o.method ?? 'GET', path: dec(path), body: o.body };
    calls.push(c);
    const f = fail?.(c); if (f) throw f;
    const reply = (body: unknown): Reply => ({ body, serverTime: NOW, raw: '' });
    if (c.path === '/api/files' && c.method === 'GET') return reply(folder ? [{ name: 'Imported documents', type: 'directory', size: 0, modified: '2026-11-21T00:00:00Z' }] : []);
    if (c.path === '/api/files/Imported documents') {
      if (c.method === 'POST') { if (folder) throw Object.assign(new Error('x'), { status: 409 }); folder = new Map(); return reply({ ok: true }); }
      if (!folder) throw Object.assign(new Error('nf'), { status: 404 });
      return reply([...folder].map(([name, v]) => ({ name, type: 'file', size: v.size, modified: v.modified })));
    }
    if (c.path.startsWith('/api/files/Imported documents/') && c.method === 'PUT') {
      if (!folder) throw Object.assign(new Error('nf'), { status: 404 });
      const name = c.path.slice('/api/files/Imported documents/'.length);
      const put_ = o.body as Uint8Array;
      folder.set(name, { size: put_.length, modified: '2026-11-21T10:00:00Z' });
      folderBytes.set(name, new Uint8Array(put_));
      return reply({ ok: true });
    }
    if (c.path === '/api/content/import-url' && c.method === 'POST') {
      if (!urlItem) throw Object.assign(new Error('nf'), { status: 404 });
      return reply(urlItem(o.body));
    }
    if (c.path === '/api/texture/files/open') {
      const src = (c.body as { source_path: string }).source_path;
      if (!folder?.has(src.replace('Imported documents/', ''))) throw Object.assign(new Error('nf'), { status: 404 });
      return reply({ doc_id: 'd:' + src, current_revision_id: 'r:' + src, created: true });
    }
    if (c.path.startsWith('/api/texture/documents/')) return reply({ document: { doc_id: c.path, current_revision_id: 'r:' + c.path.slice('/api/texture/documents/d:'.length) } });
    if (c.path.startsWith('/api/texture/revisions/r:Imported documents/')) return reply({ revision: { content: texts.get(c.path.slice('/api/texture/revisions/r:Imported documents/'.length)) ?? '' } });
    return reply({ ok: true });
  },
  bytes: async (path: string): Promise<{ bytes: Uint8Array; contentType: string }> => {
    const c: Call = { method: 'GET', path: dec(path) };
    calls.push(c);
    const f = fail?.(c); if (f) throw f;
    const prefix = '/api/files/Imported documents/';
    if (!c.path.startsWith(prefix)) throw Object.assign(new Error('nf'), { status: 404 });
    const name = c.path.slice(prefix.length);
    const left = bytesFailOnce.get(name) ?? 0;
    if (left > 0) { bytesFailOnce.set(name, left - 1); throw Object.assign(new Error('nf'), { status: 404 }); }
    const b = folderBytes.get(name);
    if (!b) throw Object.assign(new Error('nf'), { status: 404 });
    return { bytes: b, contentType: '' };
  },
};
let downloads: string[] = [];
(net as { toFile: F.Net['toFile'] }).toFile = async (path, dest) => {
  const name = dec(path).replace('/api/files/Imported documents/', '');
  downloads.push(name);
  const v = folder?.get(name); if (!v) throw Object.assign(new Error('nf'), { status: 404 });
  sizes.set(dest, v.size);
  const raw = folderBytes.get(name); if (raw) files.set(dest, raw);
  return { bytes: v.size, contentType: '' };
};
const bytes = (n: number): Uint8Array => new Uint8Array(n).fill(7);
const enc = (s: string): Uint8Array => new TextEncoder().encode(s);
const put = (name: string, size = 100, text = '', modified = '2026-11-20T10:00:00Z'): void => { (folder ??= new Map()).set(name, { size, modified }); texts.set(name, text); };
const putRaw = (name: string, raw: Uint8Array, text = '', modified = '2026-11-20T10:00:00Z'): void => { (folder ??= new Map()).set(name, { size: raw.length, modified }); folderBytes.set(name, raw); texts.set(name, text); };
const putBook = (name: string, raw: Uint8Array, modified = '2026-11-20T10:00:00Z'): void => putRaw(name, raw, '', modified);
const PDF = 'First line\nsecond line\n\nNew paragraph here\f\fThird page text';
const BOOK = '# One\n\nThe *lantern* was lit.\n\nThe harbour at dawn.\n\n# Two\n\nQuoted words here.\n';
const BOOK_EPUB = makeBook({ nav: '<nav epub:type="toc"><a href="ch1.xhtml">One</a><a href="ch2.xhtml">Two</a></nav>' });
const EMPTY_EPUB = makeBook({ chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: '<body><script>x</script></body>' }], nav: '<nav epub:type="toc"><a href="ch1.xhtml">E</a></nav>' });
const id = M.idOf;
const realSleep = F.retry.sleep;
afterEach(() => { F.retry.sleep = realSleep; });
beforeEach(() => {
  F.retry.sleep = async () => {};
  I.forget(); F.forget(); calls = []; downloads = []; files.clear(); sizes.clear(); folder = null; texts = new Map(); folderBytes = new Map(); bytesFailOnce = new Map(); urlItem = null; fail = null;
});
const list = () => I.importedList('imported:', storage, net);
const open = (name: string, block?: number) => I.importedDoc(M.addressOf(id(name), block), storage, net);

describe('I1 to I6 importing', () => {
  test('I1 an import puts the picked file on the computer and the list names it', async () => {
    files.set('app:/tmp/picked/My_Notes.pdf', bytes(300)); texts.set('My_Notes.pdf', PDF);
    const l = await I.importedAdd({ from: 'app:/tmp/picked/My_Notes.pdf', name: 'My_Notes.pdf' }, storage, net);
    const put_ = calls.find((c) => c.method === 'PUT')!;
    expect(put_.path).toBe('/api/files/Imported documents/My_Notes.pdf'); expect((put_.body as Uint8Array).length).toBe(300);
    expect(l.message).toBe('Imported “My Notes”.');
    expect(l.rows.map((r) => r.title)).toEqual(['My Notes']);
    expect(l.rows[0]).toMatchObject({ id: id('My_Notes.pdf'), address: 'doc:' + id('My_Notes.pdf'), kindLabel: 'PDF', detail: 'PDF · 300 B · Not started', progress: 0 });
    // the computer read the file: the text is kept for the page
    expect(calls.some((c) => c.path === '/api/texture/files/open')).toBe(true);
    // a second device signed in to the same computer sees it without the phone's help
    I.forget(); F.forget();
    expect((await list()).rows.map((r) => r.title)).toEqual(['My Notes']);
  });
  test('I2 nothing chosen, a wrong kind, too large: a sentence and nothing sent', async () => {
    expect((await I.importedAdd({ from: '', name: '' }, storage, net)).message).toBe('Nothing was chosen to add.');
    files.set('app:/tmp/picked/a.exe', bytes(3));
    expect((await I.importedAdd({ from: 'app:/tmp/picked/a.exe', name: 'a.exe' }, storage, net)).message).toBe('Only documents, slides, web pages, Markdown and text files can be imported.');
    expect((await I.importedAdd({ from: 'app:/tmp/picked/gone.pdf', name: 'gone.pdf' }, storage, net)).message).toBe('Nothing was chosen to add.');
    sizes.set('app:/tmp/picked/big.pdf', I.UPLOAD_MAX + 1);
    expect((await I.importedAdd({ from: 'app:/tmp/picked/big.pdf', name: 'big.pdf' }, storage, net)).message).toContain('too large to import from this phone');
    expect(calls.filter((c) => c.method === 'PUT' || c.method === 'POST').length).toBe(0);
  });
  test('I3 the same file twice is one document; another file with a taken name does not overwrite', async () => {
    files.set('app:/tmp/picked/a.pdf', bytes(300)); texts.set('a.pdf', PDF);
    await I.importedAdd({ from: 'app:/tmp/picked/a.pdf', name: 'a.pdf' }, storage, net);
    calls = [];
    files.set('app:/tmp/picked/a.pdf', bytes(300));                       // the picker makes a fresh copy for each pick; the first was removed once it landed
    const again = await I.importedAdd({ from: 'app:/tmp/picked/a.pdf', name: 'a.pdf' }, storage, net);
    expect(again.message).toBe('“a” is already imported.'); expect(again.count).toBe(1); expect(calls.some((c) => c.method === 'PUT')).toBe(false);
    files.set('app:/tmp/picked/other.pdf', bytes(400)); texts.set('a 2.pdf', PDF);
    const other = await I.importedAdd({ from: 'app:/tmp/picked/other.pdf', name: 'a.pdf' }, storage, net);
    expect(calls.find((c) => c.method === 'PUT')!.path).toBe('/api/files/Imported documents/a 2.pdf');
    expect(other.rows.map((r) => r.title).sort()).toEqual(['a', 'a 2']); expect(folder!.get('a.pdf')!.size).toBe(300);
  });
  test('I4 the folder is made when it is missing, once', async () => {
    files.set('app:/tmp/picked/a.pdf', bytes(10)); files.set('app:/tmp/picked/b.pdf', bytes(11)); texts.set('a.pdf', PDF); texts.set('b.pdf', PDF);
    await I.importedAdd({ from: 'app:/tmp/picked/a.pdf', name: 'a.pdf' }, storage, net);
    await I.importedAdd({ from: 'app:/tmp/picked/b.pdf', name: 'b.pdf' }, storage, net);
    expect(calls.filter((c) => c.method === 'POST' && c.path === '/api/files/Imported documents').length).toBe(1);
    expect((await list()).count).toBe(2);
  });
  test('I5 an upload that fails says why and does not claim it', async () => {
    files.set('app:/tmp/picked/a.pdf', bytes(10));
    fail = (c) => (c.method === 'PUT' ? Object.assign(new Error('x'), { status: 403 }) : null);
    const l = await I.importedAdd({ from: 'app:/tmp/picked/a.pdf', name: 'a.pdf' }, storage, net);
    expect(l.message).toBe('This device is not allowed to read files.'); expect(l.message).not.toContain('Imported');
    fail = (c) => (c.method === 'PUT' ? new SignedOutError('x') : null);
    expect((await I.importedAdd({ from: 'app:/tmp/picked/a.pdf', name: 'a.pdf' }, storage, net)).message).toContain('Sign in');
  });
  test('I6 a file with no text stays on the computer and the person is told', async () => {
    files.set('app:/tmp/picked/scan.pdf', bytes(50)); texts.set('scan.pdf', '');
    const l = await I.importedAdd({ from: 'app:/tmp/picked/scan.pdf', name: 'scan.pdf' }, storage, net);
    expect(l.message).toBe('“scan” is on your computer. This PDF has no text to read.');
    expect(l.count).toBe(1); expect(calls.some((c) => c.method === 'DELETE')).toBe(false);
    files.set('app:/tmp/picked/e.epub', EMPTY_EPUB); texts.set('e.epub', '');
    expect((await I.importedAdd({ from: 'app:/tmp/picked/e.epub', name: 'e.epub' }, storage, net)).message).toBe('“e” is on your computer. This EPUB has no readable chapters.');
    const d = await open('scan.pdf');
    expect(d).toMatchObject({ status: 'ready', message: 'This PDF has no text to read.', title: 'scan' });
    expect(d.src).toMatch(/scan\.pdf$/);
    expect(d.sections).toEqual([{ index: 0, title: 'Page 1' }]);
  });
});

describe('I7 the list', () => {
  test('a missing folder is an empty list with the words for it; documents of other kinds are not listed', async () => {
    const l = await list();
    expect(l).toMatchObject({ status: 'empty', count: 0 }); expect(l.message).toContain('Import a file, web page, or pasted text');
    put('a.pdf'); put('notes.exe'); put('b.epub', 2_500_000, '', '2026-11-21T09:00:00Z');
    const l2 = await list();
    expect(l2.rows.map((r) => r.title)).toEqual(['b', 'a']);               // newest first
    expect(l2.rows[0].detail).toBe('EPUB · 2.5 MB · Not started');
  });
  test('a refused key says to sign in and lists nothing', async () => {
    fail = () => new SignedOutError('x');
    const l = await list(); expect(l.status).toBe('error'); expect(l.message).toContain('Sign in'); expect(l.rows).toEqual([]);
  });
});

describe('I8 to I10 opening', () => {
  test('I8 sections are pages; the text is the computer\'s; the place is kept and comes back after a relaunch', async () => {
    put('r.pdf', 1000, PDF);
    const d = await open('r.pdf');
    expect(d).toMatchObject({ status: 'ready', title: 'r', kind: 'pdf', kindLabel: 'PDF', blockCount: 3, position: 0, resumeSection: 0, resumeBlock: -1 + 1 });
    expect(d.sections).toEqual([{ index: 0, title: 'Page 1' }, { index: 1, title: 'Page 3' }]);
    const open_ = calls.find((c) => c.path === '/api/texture/files/open')!; expect(open_.body).toMatchObject({ source_path: 'Imported documents/r.pdf' });
    expect((await I.importedPlace({ address: d.address, section: 1, block: 2 }, storage, net)).ok).toBe(true);
    I.forget();
    const back = await open('r.pdf');
    expect(back).toMatchObject({ position: 2, resumeSection: 1, resumeBlock: 2 });
    expect((await list()).rows[0].detail).toContain('100% read');
  });
  test('an address with a block opens there once', async () => {
    put('r.pdf', 1000, PDF);
    expect((await open('r.pdf', 1)).position).toBe(1);
    expect((await open('r.pdf', 99)).position).toBe(2);
  });
  test('I9 the text is asked of the computer once per file version; a changed file is asked again; the copy survives a relaunch', async () => {
    put('r.pdf', 1000, PDF);
    await open('r.pdf'); await open('r.pdf');
    expect(calls.filter((c) => c.path === '/api/texture/files/open').length).toBe(1);
    I.forget(); F.forget(); calls = [];
    await open('r.pdf');
    expect(calls.some((c) => c.path === '/api/texture/files/open')).toBe(false);          // read from the phone's copy
    I.forget(); F.forget(); calls = [];
    put('r.pdf', 1001, PDF + '\fFourth');
    expect((await open('r.pdf')).blockCount).toBe(4);
    expect(calls.some((c) => c.path === '/api/texture/files/open')).toBe(true);
  });
  test('I10 a document gone from the computer says so; signed out says to sign in', async () => {
    put('r.pdf', 1000, PDF);
    expect(await open('gone.pdf')).toMatchObject({ status: 'notfound', message: 'This document is not on your computer any more.', id: id('gone.pdf') });
    expect((await I.importedDoc('doc:', storage, net)).status).toBe('loading');
    expect((await I.importedDoc('pub:x', storage, net)).status).toBe('loading');
    expect((await I.importedDoc('doc:' + encodeURIComponent('x.txt'), storage, net)).status).toBe('notfound');
    fail = () => new SignedOutError('x');
    const d = await open('r.pdf'); expect(d.status).toBe('error'); expect(d.message).toContain('Sign in');
  });
});

describe('I11 to I13 reading, finding, placing and handing words to the player', () => {
  test('I11 a section is its blocks; a PDF section knows its page; find folds; the voice\'s block is placed', async () => {
    putBook('b.epub', BOOK_EPUB); put('r.pdf', 1000, PDF);
    const d = await open('b.epub');
    expect(d.sections.map((s) => s.title)).toEqual(['One', 'Two']);
    const s1 = await I.importedSection(d.address, 1, storage, net);
    expect(s1).toMatchObject({ index: 1, count: 2, title: 'Two', start: 3, status: 'ready' });
    expect(s1.blocks.map((b) => [b.n, b.kind, b.text])).toEqual([[3, 'heading', 'Two'], [4, 'paragraph', 'Quoted words here.']]);
    const pd = await open('r.pdf');
    expect((await I.importedSection(pd.address, 1, storage, net)).page).toBe(3);
    expect((await I.importedSection(pd.address, 99, storage, net)).index).toBe(1);
    expect((await I.importedSection('doc:nothing', 0, storage, net)).status).toBe('loading');
    const f = await I.importedFind(d.address, 'HARBOUR', storage, net);
    expect(f.hits).toEqual([{ block: 2, section: 0, label: 'One', snippet: 'The harbour at dawn.' }]);
    expect((await I.importedFind(d.address, 'zebra', storage, net)).message).toBe('Nothing in this document matches “zebra”.');
    expect(await I.importedFind(d.address, '  ', storage, net)).toEqual({ query: '', hits: [], message: '' });
  });
  test('I12 a place is clamped; a section start is its first block; the store is wiped with the account', async () => {
    put('r.pdf', 1000, PDF);
    const d = await open('r.pdf');
    await I.importedPlace({ address: d.address, section: 0, block: 999 }, storage, net); expect((await open('r.pdf')).position).toBe(2);
    await I.importedPlace({ address: d.address, section: 0, block: -4 + 0 }, storage, net);          // block < 0: the start of section 0
    expect((await open('r.pdf')).position).toBe(0);
    await I.importedPlace({ address: d.address, section: 1, block: -1 }, storage, net); expect((await open('r.pdf')).position).toBe(2);
    expect((await I.importedPlace({ address: 'doc:' + id('gone.pdf'), section: 0, block: 1 }, storage, net)).ok).toBe(false);
    expect(files.has(I.PLACES_FILE)).toBe(true);
    await I.wipeImported(storage); expect(files.has(I.PLACES_FILE)).toBe(false);
    expect(WIPES.map((w) => w.name)).toContain('imported-documents'); expect(wipedPaths()).toContain(I.PLACES_FILE);
  });
  test('I13 read aloud and queue hand the words from the chosen block as data for the native player', async () => {
    putBook('b.epub', BOOK_EPUB);
    const d = await open('b.epub');
    const play = await I.importedReadAloud({ address: d.address, section: 0, block: 2 }, storage, net);
    expect(play).toMatchObject({ ok: true, message: '', play: { op: 'play', id: id('b.epub'), title: 'b', at: 2, text: 'The harbour at dawn.\nTwo\nQuoted words here.' } });
    expect((await I.importedReadAloud({ address: d.address, section: 1, block: 0 }, storage, net)).play.at).toBe(3);          // the block is not in the section on screen
    const q = await I.importedQueue({ address: d.address, section: 1, block: -1 }, storage, net);
    expect(q).toMatchObject({ ok: true, message: 'Added to the queue.', play: { op: 'queue', at: 3 } });
    expect(await I.importedReadAloud({ address: 'doc:' + id('gone.pdf'), section: 0, block: 0 }, storage, net)).toEqual({ ok: false, message: 'This document has nothing to read.', play: { op: '', id: '', title: '', at: 0, text: '' } });
  });
});

describe('I14 and I15 the original and the words', () => {
  test('I14 the original is copied under the cache by the host; a large one is not; the share sheet gets the copy of an e-book too', async () => {
    put('r.pdf', 1000, PDF); putBook('b.epub', BOOK_EPUB); put('huge.pdf', I.COPY_MAX + 1, PDF);
    const pdf = await open('r.pdf');
    expect(pdf.src).toMatch(/^app:\/cache\/files\/[0-9a-f]+\/r\.pdf$/); expect(pdf.shareSrc).toBe(pdf.src); expect(pdf.message).toBe('');
    const epub = await open('b.epub');
    expect(epub.src).toBe(''); expect(epub.shareSrc).toMatch(/b\.epub$/);
    await open('r.pdf'); expect(downloads.filter((n) => n === 'r.pdf').length).toBe(1);          // not again
    const huge = await open('huge.pdf');
    expect(huge).toMatchObject({ status: 'ready', src: '', shareSrc: '' }); expect(huge.message).toBe('The original PDF could not be shown, so its text is here.');
  });
  test('I15 nothing deletes a file of the computer, and the words say no book, shelf or library', async () => {
    put('r.pdf', 1000, PDF);
    await list(); await open('r.pdf'); await I.importedPlace({ address: 'doc:' + id('r.pdf'), section: 0, block: 1 }, storage, net);
    expect(calls.some((c) => c.method === 'DELETE' || c.method === 'PATCH')).toBe(false);
    // every string a person can see: the literals of the module and of the page
    for (const f of ['imported.ts', 'imported-model.ts', 'imported-docs.contract', 'members-imported.contract']) {
      const t = readFileSync(new URL('./' + f, import.meta.url), 'utf8').split('\n').filter((l) => !l.trim().startsWith('//') && !l.trim().startsWith('/**')).join('\n');
      const strings = t.match(/'[^'\n]*'|"[^"\n]*"|`[^`\n]*`/g) ?? [];
      expect(strings.filter((x) => /\b(books?|shelf|library)\b/i.test(x))).toEqual([]);
    }
  });
});

describe('I23 to I25 more formats, a web address and pasted text', () => {
  test('I23 DOCX, HTML, Markdown and plain text import and read as blocks; plain text uses its bytes directly and falls back to the computer', async () => {
    files.set('app:/tmp/picked/brief.docx', bytes(120)); texts.set('brief.docx', '# One\n\nWord body here.\n\n# Two\n\nMore words.\n');
    const l1 = await I.importedAdd({ from: 'app:/tmp/picked/brief.docx', name: 'brief.docx' }, storage, net);
    expect(l1.message).toBe('Imported “brief”.');
    const docx = await open('brief.docx');
    expect(docx).toMatchObject({ status: 'ready', kind: 'docx', kindLabel: 'Word', title: 'brief' });
    expect(docx.sections.map((s) => s.title)).toEqual(['One', 'Two']);
    expect((await I.importedSection(docx.address, 1, storage, net)).blocks.map((b) => b.text)).toEqual(['Two', 'More words.']);

    files.set('app:/tmp/picked/page.html', bytes(90)); texts.set('page.html', '# Web Page\n\nReadable *words* here.\n');
    expect((await I.importedAdd({ from: 'app:/tmp/picked/page.html', name: 'page.html' }, storage, net)).message).toBe('Imported “page”.');
    const html = await open('page.html');
    expect(html).toMatchObject({ status: 'ready', kind: 'html', kindLabel: 'Web page' });
    expect((await I.importedSection(html.address, 0, storage, net)).blocks.map((b) => b.text)).toEqual(['Web Page', 'Readable words here.']);

    const mdRaw = enc('# One\n\nHello *world*.\n\n# Two\n\nSecond *part*.');
    files.set('app:/tmp/picked/note.md', mdRaw); texts.set('note.md', 'WRONG FROM SERVER');
    calls = [];
    const l3 = await I.importedAdd({ from: 'app:/tmp/picked/note.md', name: 'note.md' }, storage, net);
    expect(l3.message).toBe('Imported “note”.');
    expect(calls.some((c) => c.path === '/api/texture/files/open')).toBe(false);              // read straight from the file's bytes
    const md = await open('note.md');
    expect(md).toMatchObject({ status: 'ready', kind: 'md', kindLabel: 'Markdown', title: 'note' });
    expect(md.sections.map((s) => s.title)).toEqual(['One', 'Two']);
    expect((await I.importedSection(md.address, 0, storage, net)).blocks.map((b) => b.text)).toEqual(['One', 'Hello world.']);

    files.set('app:/tmp/picked/notes.txt', enc('First line\nsecond line\n\nNew paragraph.'));
    calls = [];
    const l4 = await I.importedAdd({ from: 'app:/tmp/picked/notes.txt', name: 'notes.txt' }, storage, net);
    expect(l4.message).toBe('Imported “notes”.');
    expect(calls.some((c) => c.path === '/api/texture/files/open')).toBe(false);
    const txt = await open('notes.txt');
    expect(txt).toMatchObject({ status: 'ready', kind: 'txt', kindLabel: 'Text', title: 'notes' });
    expect((await I.importedSection(txt.address, 0, storage, net)).blocks.map((b) => b.text)).toEqual(['First line second line', 'New paragraph.']);

    putRaw('fallback.txt', enc('Fallback words\n\nSecond paragraph.'), 'Fallback words\n\nSecond paragraph.');
    bytesFailOnce.set('fallback.txt', 1);                                                   // the direct read fails once; the computer's reader answers
    calls = [];
    const fb = await open('fallback.txt');
    expect(fb).toMatchObject({ status: 'ready', kind: 'txt', kindLabel: 'Text' });
    expect(calls.some((c) => c.path === '/api/texture/files/open')).toBe(true);             // the computer's reader
    expect((await I.importedSection(fb.address, 0, storage, net)).blocks.map((b) => b.text)).toEqual(['Fallback words', 'Second paragraph.']);
  });
  test('I23 each new kind has its own empty sentence and detail label', async () => {
    for (const [name, sentence] of [
      ['a.docx', 'This Word document has no readable text.'],
      ['b.pptx', 'This presentation has no readable slides.'],
      ['c.html', 'This web page has no readable text.'],
      ['d.md', 'This Markdown file has no text to read.'],
      ['e.txt', 'This file has no text to read.'],
    ]) {
      files.set('app:/tmp/picked/' + name, name.endsWith('.md') || name.endsWith('.txt') ? enc('') : bytes(10));
      texts.set(name, '');
      const l = await I.importedAdd({ from: 'app:/tmp/picked/' + name, name }, storage, net);
      expect(l.message).toBe(`“${name.slice(0, 1)}” is on your computer. ${sentence}`);
    }
    put('brief.docx', 10); put('deck.pptx', 10); put('page.html', 10); put('note.md', 10); put('notes.txt', 10);
    const l = await list();
    const detail = (title: string) => l.rows.find((r) => r.title === title)!.detail;
    expect(detail('brief')).toMatch(/^Word · /); expect(detail('deck')).toMatch(/^Slides · /);
    expect(detail('page')).toMatch(/^Web page · /); expect(detail('note')).toMatch(/^Markdown · /); expect(detail('notes')).toMatch(/^Text · /);
  });
  test('I24 a web address is fetched with only its url, saved as Markdown, listed and read; errors explain and upload nothing', async () => {
    const item = (over: Record<string, unknown> = {}) => ({ content_id: 'c1', title: 'A Report', source_url: 'https://example.com/a', canonical_url: 'https://example.com/a', media_type: 'text/markdown', text_content: 'First paragraph.\n\nSecond paragraph.', metadata: {}, ...over });
    let bodies: unknown[] = [];
    urlItem = (body) => { bodies.push(body); return item(); };
    const l = await I.importedAddUrl('  example.com/a  ', storage, net);
    expect(bodies).toEqual([{ url: 'https://example.com/a' }]);
    expect(Object.keys(bodies[0] as object)).toEqual(['url']);
    expect(calls.find((c) => c.path === '/api/content/import-url')).toMatchObject({ method: 'POST', body: { url: 'https://example.com/a' } });
    expect(l.message).toBe('Imported “A Report”.');
    expect(l.rows.map((r) => r.title)).toEqual(['A Report']);
    expect(l.rows[0].detail).toMatch(/^Markdown · .+ · Not started$/);
    expect(new TextDecoder().decode(folderBytes.get('A Report.md')!)).toBe('# A Report\n\nSource: [example.com](https://example.com/a)\n\nFirst paragraph.\n\nSecond paragraph.\n');
    expect(calls.some((c) => c.method === 'PUT' && c.path === '/api/files/Imported documents/A Report.md')).toBe(true);
    expect([...files.keys()].some((k) => /\/imported-\d+\.md$/.test(k))).toBe(false);
    const d = await open('A Report.md');
    expect(d).toMatchObject({ status: 'ready', kind: 'md', kindLabel: 'Markdown', title: 'A Report' });
    expect((await I.importedSection(d.address, 0, storage, net)).blocks.map((b) => b.text)).toEqual(['A Report', 'Source: example.com', 'First paragraph.', 'Second paragraph.']);
    expect((await I.importedFind(d.address, 'second', storage, net)).hits.length).toBe(1);

    let asked = 0; urlItem = (body) => { asked++; return item(); };
    for (const bad of ['', '   ', 'javascript:alert(1)', 'file:/etc/passwd', 'two words']) {
      const r = await I.importedAddUrl(bad, storage, net);
      expect(r.message).toContain('web address');
    }
    expect(asked).toBe(0);
    calls = [];
    urlItem = () => item({ text_content: '   ' });
    expect((await I.importedAddUrl('https://example.com/empty', storage, net)).message).toBe('No readable text was found at that address.');
    expect(calls.some((c) => c.method === 'PUT')).toBe(false);
    fail = (c) => (c.path === '/api/content/import-url' ? Object.assign(new Error('down'), { status: 502 }) : null);
    expect((await I.importedAddUrl('https://example.com/down', storage, net)).message).toContain('could not be reached');
    fail = (c) => (c.path === '/api/content/import-url' ? new SignedOutError('x') : null);
    expect((await I.importedAddUrl('https://example.com/a', storage, net)).message).toContain('Sign in');
    fail = null;
  });
  test('I24 a title with path characters is made safe and a taken title gets a number', async () => {
    urlItem = () => ({ title: 'A/B: C?', source_url: 'https://example.com/a', text_content: 'Body.' });
    const l1 = await I.importedAddUrl('https://example.com/a', storage, net);
    expect(l1.message).toBe('Imported “A B C”.');
    expect(folder?.has('A B C.md')).toBe(true);
    const l2 = await I.importedAddUrl('https://example.com/a', storage, net);
    expect(l2.message).toBe('Imported “A B C 2”.');
    expect(folder?.has('A B C 2.md')).toBe(true);
  });
  test('I25 pasted text saves with an explicit title, a heading, or its first line; duplicates get numbers and blanks are refused', async () => {
    const l1 = await I.importedAddText('My Note', 'First paragraph.\n\nSecond paragraph.', storage, net);
    expect(l1.message).toBe('Saved “My Note”.');
    expect(new TextDecoder().decode(folderBytes.get('My Note.md')!)).toBe('# My Note\n\nFirst paragraph.\n\nSecond paragraph.\n');
    const d = await open('My Note.md');
    expect(d).toMatchObject({ status: 'ready', kind: 'md', kindLabel: 'Markdown', title: 'My Note' });
    expect((await I.importedSection(d.address, 0, storage, net)).blocks.map((b) => b.text)).toEqual(['My Note', 'First paragraph.', 'Second paragraph.']);
    const l2 = await I.importedAddText('', '# Heading\n\nBody from heading.', storage, net);
    expect(l2.message).toBe('Saved “Heading”.');
    expect(new TextDecoder().decode(folderBytes.get('Heading.md')!)).toBe('# Heading\n\nBody from heading.\n');
    const l3 = await I.importedAddText('', 'Shopping list\nmilk\neggs', storage, net);
    expect(l3.message).toBe('Saved “Shopping list”.');
    expect(new TextDecoder().decode(folderBytes.get('Shopping list.md')!)).toBe('# Shopping list\n\nShopping list\nmilk\neggs\n');
    const l4 = await I.importedAddText('My Note', 'Another note.', storage, net);
    expect(l4.message).toBe('Saved “My Note 2”.');
    expect(folder?.has('My Note 2.md')).toBe(true);
    expect((await I.importedAddText('Title', '   \n\t ', storage, net)).message).toBe('Paste some text to import.');
    expect([...files.keys()].some((k) => /\/imported-\d+\.md$/.test(k))).toBe(false);
  });
});

describe('I16 the search sees the documents the phone holds the text of', () => {
  test('a read document is a Doc with a part per section and the block it starts at; an unread one is not indexed', async () => {
    const S = await import('./imported-search.ts');
    putBook('b.epub', BOOK_EPUB); put('r.pdf', 1000, PDF);
    await open('b.epub');
    const docs = await S.importedDocs(storage, net);
    expect(docs.map((d) => d.title)).toEqual(['b']);
    expect(docs[0]).toMatchObject({ kind: 'document', address: 'doc:' + id('b.epub'), source: 'Imported documents' });
    expect(docs[0].parts!.map((p) => [p.label, p.block])).toEqual([['chapter 1: One', 0], ['chapter 2: Two', 3]]);
    expect(await S.importedDocs(undefined, net)).toEqual([]);
  });
  test('Markdown, plain text, Word and slides are indexed with their kind word', async () => {
    const S = await import('./imported-search.ts');
    putRaw('a.txt', enc('Alpha words\n\nBeta words'), 'Alpha words\n\nBeta words');
    put('brief.docx', 50, '# One\n\nWord body.\n\n# Two\n\nMore words.');
    put('deck.pptx', 50, '# Slide One\n\nOne.\n\n# Slide Two\n\nTwo.');
    await open('a.txt'); await open('brief.docx'); await open('deck.pptx');
    const docs = await S.importedDocs(storage, net);
    const labels = (title: string) => docs.find((d) => d.title === title)!.parts!.map((p) => p.label);
    expect(labels('a')).toEqual(['section 1: Part 1']);
    expect(labels('brief')).toEqual(['section 1: One', 'section 2: Two']);
    expect(labels('deck')).toEqual(['slide 1: Slide One', 'slide 2: Slide Two']);
  });
});

describe('I21 what can change the folder is announced (the search source lists the folder again only then)', () => {
  test('the Imported page being read, an import, and a Files-page write each say so; a failed write does not', async () => {
    let n = 0; const off = F.onFolderChange(() => { n++; });
    await list(); expect(n).toBe(1);
    files.set('app:/tmp/picked/q.pdf', bytes(300)); texts.set('q.pdf', PDF);
    n = 0; await I.importedAdd({ from: 'app:/tmp/picked/q.pdf', name: 'q.pdf' }, storage, net); expect(n).toBeGreaterThan(0);
    n = 0; await F.fileDelete({ path: '/Imported documents/q.pdf' }, storage, net); expect(n).toBe(1);
    n = 0; fail = (c) => (c.method === 'DELETE' ? Object.assign(new Error('x'), { status: 500 }) : null); await F.fileDelete({ path: '/Imported documents/q.pdf' }, storage, net); fail = null; expect(n).toBe(0);
    off();
  });
  test('the search source lets a failed list through, so the source retries it, and still reads a missing folder as empty', async () => {
    const S = await import('./imported-search.ts');
    expect(await S.importedDocs(storage, net)).toEqual([]);                                                // 404: no folder, no documents
    fail = () => Object.assign(new Error('x'), { status: 503 });
    await expect(S.importedDocs(storage, net)).rejects.toBeDefined(); fail = null;
  });
});

describe('the picked copy', () => {
  test('is removed once the import landed, and kept when it did not', async () => {
    files.set('app:/tmp/picked/p.pdf', bytes(300)); texts.set('p.pdf', PDF);
    await I.importedAdd({ from: 'app:/tmp/picked/p.pdf', name: 'p.pdf' }, storage, net);
    expect(files.has('app:/tmp/picked/p.pdf')).toBe(false);
    files.set('app:/tmp/picked/q.pdf', bytes(300));
    fail = (c) => (c.method === 'PUT' ? Object.assign(new Error('x'), { status: 500 }) : null);
    await I.importedAdd({ from: 'app:/tmp/picked/q.pdf', name: 'q.pdf' }, storage, net);
    expect(files.has('app:/tmp/picked/q.pdf')).toBe(true);
  });
});

describe('C-7 the files cache has an eviction rule', () => {
  const originals = (): string[] => [...sizes.keys()].filter((k) => k.startsWith(F.CACHE_DIR + '/'));
  const texts_ = (): string[] => [...files.keys()].filter((k) => k.endsWith('/text.json'));
  test('only the last COPY_KEEP originals are kept; the small text of the others stays, and a reopened one is fetched again', async () => {
    for (let i = 0; i < I.COPY_KEEP + 3; i++) put(`b${i}.pdf`, 100 + i, PDF);
    for (let i = 0; i < I.COPY_KEEP + 3; i++) await open(`b${i}.pdf`);
    expect(originals().length).toBe(I.COPY_KEEP);
    expect(texts_().length).toBe(I.COPY_KEEP + 3);
    downloads = [];
    await open('b0.pdf');
    expect(downloads).toEqual(['b0.pdf']);
    expect(originals().length).toBe(I.COPY_KEEP);
    downloads = []; await open('b0.pdf');
    expect(downloads).toEqual([]);                                         // an open of a held copy downloads nothing
  });
  test('a changed file leaves nothing of its old version behind', async () => {
    put('c.pdf', 100, PDF); await open('c.pdf');
    const before = [...files.keys(), ...sizes.keys()].filter((k) => k.startsWith(F.CACHE_DIR + '/') && !k.endsWith('lru.json'));
    expect(before.length).toBe(2);
    put('c.pdf', 150, PDF); await open('c.pdf');
    const after = [...files.keys(), ...sizes.keys()].filter((k) => k.startsWith(F.CACHE_DIR + '/') && !k.endsWith('lru.json'));
    expect(after.length).toBe(2);
    expect(after.some((k) => before.includes(k))).toBe(false);
  });
});

describe('C-4 a large document is read over several turns', () => {
  test('a long PDF text and a long e-book end the turn many times; the result is the same', async () => {
    const page = Array.from({ length: 20 }, (_, i) => `Paragraph ${i} of a page with some words in it to make it long enough to count.`).join('\n\n');
    const pdf = Array.from({ length: 400 }, () => page).join('\f');
    let a = 0, b = 0, c = 0;
    const t1 = await M.fromPdfTextAsync(pdf, async () => { a++; });
    expect(t1).toEqual(M.fromPdfText(pdf)); expect(a).toBeGreaterThan(20);
    const md = Array.from({ length: 300 }, (_, i) => `# Chapter ${i}\n\n${page}`).join('\n\n');
    expect(await M.fromMarkdownAsync(md, async () => { b++; })).toEqual(M.fromMarkdown(md)); expect(b).toBeGreaterThan(20);
    const ix = await M.buildIndexAsync(t1.blocks, async () => { c++; });
    expect(ix.norms).toEqual(M.buildIndex(t1.blocks).norms); expect(c).toBeGreaterThan(20);
  });
});

// The list is a root resource asked with the address of whatever page is on top (members-imported.contract: importedList(pg.top, acs.state)), so every page change asked the
// server for the folder: 113 requests in each of two proof runs of 29 drives (2026-11-28), 404 every time on an account with no such folder, and it marked the folder changed
// each time, which made the search list it once more.
//  I22 a page that is not the imported place asks the server nothing and announces nothing; the place itself still lists, and an import still answers with the list (I1).
describe('I22 only the imported documents place lists the folder', () => {
  test('I22 another page on top is no request and no announcement', async () => {
    let told = 0; const off = F.onFolderChange(() => { told++; });
    for (const at of ['', 'paper:', 'file:/', 'doc:abc', 'settings:voice', 'mail:']) {     // '' is no page on top (the home): not the place either
      const l = await I.importedList(at, storage, net);
      expect(l.status).toBe('loading'); expect(l.rows).toEqual([]);
    }
    expect(calls.length).toBe(0); expect(told).toBe(0);
    put('A.pdf');
    expect((await I.importedList('imported:', storage, net)).rows.length).toBe(1);
    expect(calls.filter((c) => c.method === 'GET').length).toBe(1); expect(told).toBe(1);
    off?.();
  });
});

describe('P the imported documents loading flash and last-known listing cache', () => {
  test('P1 the contract shows the skeleton and never "0 documents" while the list is unloaded or loading', () => {
    const c = readFileSync(new URL('./imported-docs.contract', import.meta.url), 'utf8');
    expect(c).toContain('use SkeletonBody, SkeletonRows from "./transitions.contract"');
    expect(c).toMatch(/if lbList\.status == "" or lbList\.status == "loading"\n\s+SkeletonRows\(rows=6, testId="reader-skeleton"\)/);
    expect(c).toMatch(/derive lbSub = \(lbList\.status == "" or lbList\.status == "loading"\) \? ""/);
    expect(c).toContain('PageHeader(title="Imported documents", subtitle=lbSub, subId="reader-sub")');
    expect(c).not.toContain('subtitle=(lbList.count == 1');
  });
  test('P2 another page gets loading until the place has listed once, then the held listing with no request and no announcement', async () => {
    expect((await I.importedList('paper:', storage, net)).status).toBe('loading');
    expect(calls.length).toBe(0);
    put('A.pdf');
    const first = await list(); expect(first.count).toBe(1);
    const callsBefore = calls.length;
    let told = 0; const off = F.onFolderChange(() => { told++; });
    const again = await I.importedList('paper:', storage, net);
    expect(again).toMatchObject({ status: 'ready', count: 1 });
    expect(again.rows.map((r) => r.title)).toEqual(['A']);
    expect(calls.length).toBe(callsBefore); expect(told).toBe(0);
    off?.();
  });
  test('P3 forget, a sign-out wipe and an account generation change clear the held listing', async () => {
    put('A.pdf'); await list();
    I.forget();
    expect((await I.importedList('paper:', storage, net)).status).toBe('loading');
    await list();
    await I.wipeImported(storage);
    expect((await I.importedList('paper:', storage, net)).status).toBe('loading');
    await list();
    nextGeneration();
    expect((await I.importedList('paper:', storage, net)).status).toBe('loading');
  });
  test('P4 an import write replaces the held listing and an error on the place still answers the error', async () => {
    put('A.pdf'); await list();
    const added = await I.importedAddText('Second', 'Body of the second note.', storage, net);
    expect(added.count).toBe(2);
    const callsBefore = calls.length;
    expect((await I.importedList('paper:', storage, net)).count).toBe(2);
    expect(calls.length).toBe(callsBefore);
    fail = () => Object.assign(new Error('x'), { status: 500 });
    const err = await list();
    expect(err.status).toBe('error'); expect(err.rows).toEqual([]); expect(err.message).toBe('Could not read your files.');
    fail = null;
  });
});

// Regression for Build 15 real-device trace autoradio-diag-20261219T181730Z.json (seq 4193/4198/4205):
// hitting Read aloud on an imported URL document cut the current segment, failed with book_load_failed,
// and skipped straight to the next queued segment because plan() ignored `provided` for kind:'document'
// and resolvers.book returned undefined.
describe('I26 Read aloud on an imported URL document plays it instead of skipping', () => {
  test('I26 importedReadAloud plays the imported URL document on the deck with provided words and via importedWords after relaunch', async () => {
    urlItem = () => ({ content_id: 'u1', title: 'Imported Article', source_url: 'https://example.com/article', canonical_url: 'https://example.com/article', media_type: 'text/markdown', text_content: 'Opening paragraph.\n\nSecond paragraph.', metadata: {} });
    const added = await I.importedAddUrl('https://example.com/article', storage, net);
    expect(added.rows.length).toBe(1);
    const addr = added.rows[0].address;
    const info = await I.importedDoc(addr, storage, net);
    expect(info.status).toBe('ready');
    const hand = await I.importedReadAloud({ address: addr, section: 0, block: -1 }, storage, net);
    expect(hand.ok).toBe(true);
    expect(hand.play.op).toBe('play');
    expect(hand.play.text).toContain('Opening paragraph.');

    const played: DeckItem[] = [];
    let st: DeckState = { why: 'empty', item: '', block: 0, seconds: 0, duration: 0, held: [], seq: 0, acked: 0, journal: [] };
    const deck: DeckPort = {
      state: async () => st,
      play: async (it) => { played.push(it); st = { ...st, why: 'playing', item: it.id, seq: st.seq + 1 }; return st; },
      enqueue: async () => st,
      remove: async () => st,
      replace: async () => st,
      act: async () => st,
      ack: async () => {},
    };
    const rt = new RadioRuntime({
      deck,
      resolvers: { book: async (id, at) => I.importedWords(id, at, storage, net) },
      native: { facts: async () => ({ foreground: true, at: 1_700_000_000_000, ready: true, turnOpen: false, position: { block: 0, seconds: 0 }, wants: false, inbox: [], sentences: [], sentenceIndex: 0, progress: 0 }) },
    });
    rt.markRestored();
    const nextSeg: Entry = { id: 'd-next', kind: 'story', placed_by: 'desk', state: 'ahead', title: 'Next Queue Story', text: 'Queue words.', est_seconds: 10, revision: 0 };
    rt.store.place(nextSeg, 'end');

    // Case 1: immediate Read aloud with provided words (same session)
    const e1 = bookEntry(hand.play.id, hand.play.title, hand.play.at);
    rt.play(e1, { title: hand.play.title, paragraphs: hand.play.text.split('\n').filter((p) => p !== '') });
    await rt.pump();
    expect(rt.store.onAir()?.id).toBe(e1.id);
    expect(played.length).toBe(1);
    expect(played[0].id).toBe(e1.id);
    expect(played[0].paragraphs).toContain('Opening paragraph.');
    expect(rt.store.ahead().map((x) => x.id)).toContain('d-next');

    // Case 2: persisted document entry played without in-memory provided words (relaunch/sync fallback via resolvers.book -> importedWords)
    const e2 = bookEntry(hand.play.id, hand.play.title, 2);
    rt.play(e2);
    await rt.pump();
    expect(rt.store.onAir()?.id).toBe(e2.id);
    expect(played.length).toBe(2);
    expect(played[1].id).toBe(e2.id);
    expect(played[1].paragraphs).toContain('Opening paragraph.');
    expect(played[1].paragraphs).not.toContain('Imported Article');

    // Missing document returns undefined cleanly
    expect(await I.importedWords('no-such-doc', 0, storage, net)).toBeUndefined();
    expect(await I.importedWords('', 0, storage, net)).toBeUndefined();
  });
  test('I27 an in-flight importedList started before folderChanged does not re-populate stale lastList', async () => {
    put('old.pdf');
    const realJson = net.json;
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => { release = r; });
    (net as { json: F.Net['json'] }).json = async (path, o) => { await gate; return realJson(path, o); };
    const inFlight = list();
    await new Promise((r) => setTimeout(r, 5));
    F.folderChanged();
    release();
    await inFlight;
    (net as { json: F.Net['json'] }).json = realJson;
    // Off-page ask after invalidation sees loading (not stale pre-write rows).
    expect((await I.importedList('radio:', storage, net)).status).toBe('loading');
  });
});
