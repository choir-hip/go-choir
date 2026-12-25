// One shared document reader for Imported documents (`doc:<id>`) and Files (`file:/path`): PDF pages and text, EPUB chapters,
// table of contents, pictures written under the cache, saved reading places and read-aloud. Failure list, written before the code:
//  D1 a `file:/Docs/report.pdf` document opens ready with its original copied to the cache (src) and the computer's text; a section, read aloud and a saved place work and survive forget().
//  D2 a `file:/Docs/book.epub` is parsed from its own bytes: toc chapter titles, text, a local raster picture written under the cache and named by its block; read aloud skips the picture.
//  D3 the same EPUB in the Imported documents folder (`doc:`) uses the same parser and writes its picture, so pictures are not missing for imported books.
//  D4 a PDF with no extracted text still opens its pages (ready, src copy, one Page 1 section, the no-text sentence); read aloud has nothing to hand.
//  D5 a missing file says so in one sentence; a malformed, encrypted or oversized EPUB says why in one plain sentence; scripts and remote images never enter text or blocks.
//  D6 Files' open route: fileResolve answers a PDF/EPUB with its own address (no texture open); fileOpen copies them and an unsupported file to the cache so the page can show or offer Download/Share.
//  D7 the pages reuse DocPage (no second reader): Files sends PDF/EPUB/text/Markdown/code to it, never FileWaiting; DocPage shows pictures and PDF Open/Download/Share and a retry; NoPreview says one sentence and offers Download/Share or Try again.
import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import * as I from './imported.ts';
import * as M from './imported-model.ts';
import * as F from './files.ts';
import * as FM from './files-model.ts';
import { SignedOutError, type Reply } from './api.ts';
import { PNG, book as makeBook } from './test-epub.ts';
import { readFileSync } from 'node:fs';

const NOW = Date.parse('2026-11-21T12:00:00Z');
let folders: Map<string, Map<string, { size: number; modified: string; bytes?: Uint8Array }>>;
let texts: Map<string, string>;
let files: Map<string, Uint8Array>;
let sizes: Map<string, number>;
let calls: { method: string; path: string; body?: unknown }[];
let fail: ((c: { method: string; path: string }) => unknown) | null;
const storage = {
  fs: {
    readFile: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT ' + p); return b; },
    atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); },
    writeFile: async (p: string, d: Uint8Array) => { files.set(p, d); },
    stat: async (p: string) => { if (sizes.has(p)) return { size: sizes.get(p)! }; const b = files.get(p); if (!b) throw new Error('ENOENT'); return { size: b.length }; },
    mkdir: async () => {},
    rm: async (p: string) => { files.delete(p); sizes.delete(p); },
  },
} as never;
const enc = (s: string): Uint8Array => new TextEncoder().encode(s);
const putFile = (dir: string, name: string, bytes: Uint8Array, modified = '2026-11-20T10:00:00Z'): void => {
  if (!folders.has(dir)) folders.set(dir, new Map());
  folders.get(dir)!.set(name, { size: bytes.length, modified, bytes });
};
const entriesOf = (dir: string): { name: string; type: string; size: number; modified: string }[] =>
  [...(folders.get(dir) ?? new Map()).entries()].map(([name, v]) => ({ name, type: 'file', size: v.size, modified: v.modified }));
// directories: putDir('/') entry for a subfolder
const dirs: Record<string, string[]> = {};
const listing = (path: string) => {
  const out = entriesOf(path);
  for (const d of dirs[path] ?? []) out.push({ name: d, type: 'directory', size: 0, modified: '2026-11-20T10:00:00Z' });
  return out;
};
const net: F.Net = {
  json: async (path: string, o: any = {}): Promise<Reply> => {
    const c = { method: o.method ?? 'GET', path: decodeURIComponent(path), body: o.body };
    calls.push(c);
    const f = fail?.(c); if (f) throw f;
    if (c.path === '/api/texture/files/open') {
      const src = (c.body as { source_path: string }).source_path;
      const key = src.replace('Imported documents/', '');
      if (src.startsWith('Docs/')) {
        const name = src.slice('Docs/'.length);
        if (!folders.get('/Docs')?.has(name)) throw Object.assign(new Error('nf'), { status: 404 });
        return { body: { doc_id: 'doc-' + name, current_revision_id: 'rev-' + name }, serverTime: NOW, raw: '' };
      }
      if (!folders.get('/Imported documents')?.has(key)) throw Object.assign(new Error('nf'), { status: 404 });
      return { body: { doc_id: 'doc-' + key, current_revision_id: 'rev-' + key }, serverTime: NOW, raw: '' };
    }
    if (c.path.startsWith('/api/texture/documents/doc-')) {
      const id = c.path.slice('/api/texture/documents/doc-'.length);
      return { body: { document: { doc_id: 'doc-' + id, current_revision_id: 'rev-' + id } }, serverTime: NOW, raw: '' };
    }
    if (c.path.startsWith('/api/texture/revisions/rev-')) {
      const id = c.path.slice('/api/texture/revisions/rev-'.length);
      return { body: { revision: { content: texts.get(id) ?? '' } }, serverTime: NOW, raw: '' };
    }
    if (c.method === 'GET') return { body: listing(c.path.replace(/^\/api\/files/, '') || '/'), serverTime: NOW, raw: '' };
    return { body: { ok: true }, serverTime: NOW, raw: '' };
  },
  bytes: async (path: string) => {
    calls.push({ method: 'GET', path });
    const name = decodeURIComponent(path).split('/').pop()!;
    for (const dir of folders.values()) { const f = dir.get(name); if (f?.bytes) return { bytes: f.bytes, contentType: '' }; }
    if (name === 'report.pdf') return { bytes: enc('%PDF-1.4\n'), contentType: 'application/pdf' };
    throw Object.assign(new Error('nf'), { status: 404 });
  },
  toFile: async (path: string, dest: string = '') => {
    calls.push({ method: 'GET', path });
    const dir = decodeURIComponent(path).replace('/api/files', '').split('/').slice(0, -1).join('/') || '/';
    const name = decodeURIComponent(path).split('/').pop()!;
    const f = folders.get(dir)?.get(name);
    if (!f) throw Object.assign(new Error('nf'), { status: 404 });
    sizes.set(dest, f.size);
    if (f.bytes) files.set(dest, f.bytes);
    return { bytes: f.size, contentType: '' };
  },
} as F.Net;
const PDF_TEXT = 'First page words.\fSecond page words.';
const LAMP_EPUB = makeBook({
  chapters: [
    { id: 'c1', file: 'chapters/ch1.xhtml', xhtml: '<html><head><title>Ignored</title><script>alert("boom")</script></head><body><h1>One</h1><p>The <em>lantern</em> was lit.</p><img src="../images/pic.png" alt="Lamp"/><img src="https://evil.example/x.png" alt="Remote"/></body></html>' },
    { id: 'c2', file: 'chapters/ch2.xhtml', xhtml: '<body><h1>Two</h1><p>The harbour at dawn.</p></body></html>' },
  ],
  nav: '<nav epub:type="toc"><a href="chapters/ch1.xhtml">One</a><a href="chapters/ch2.xhtml">Two</a></nav>',
  extra: [{ name: 'OEBPS/images/pic.png', data: PNG }],
});
const EMPTY_EPUB = makeBook({ chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: '<body><script>x</script></body>' }], nav: '<nav epub:type="toc"><a href="ch1.xhtml">E</a></nav>' });
const BROKEN_EPUB = enc('not a zip at all');
const PDF = enc('%PDF-1.4\nfake bytes');
const realSleep = F.retry.sleep;
afterEach(() => { F.retry.sleep = realSleep; });
beforeEach(() => {
  F.retry.sleep = async () => {};
  I.forget(); F.forget(); calls = []; files = new Map(); sizes = new Map(); texts = new Map(); fail = null;
  folders = new Map(); dirs['/'] = [];
  putFile('/Docs', 'report.pdf', PDF); putFile('/Docs', 'scan.pdf', PDF); putFile('/Docs', 'book.epub', LAMP_EPUB); putFile('/Docs', 'broken.epub', BROKEN_EPUB); putFile('/Docs', 'empty.epub', EMPTY_EPUB); putFile('/Docs', 'archive.bin', enc('binary'));
  dirs['/'] = ['Docs', 'Imported documents'];
  putFile('/Imported documents', 'lamp.epub', LAMP_EPUB);
  texts.set('report.pdf', PDF_TEXT);
  texts.set('Docs/report.pdf', PDF_TEXT);
  texts.set('scan.pdf', '');
  texts.set('Docs/scan.pdf', '');
});

describe('D1 and D4 PDF from a file address', () => {
  test('D1 a path PDF opens with its copied original and text; read aloud and saved place work', async () => {
    const d = await I.importedDoc('file:/Docs/report.pdf', storage, net);
    expect(d).toMatchObject({ status: 'ready', kind: 'pdf', kindLabel: 'PDF', title: 'report', id: 'file:/Docs/report.pdf' });
    expect(d.src).toMatch(/^app:\/cache\/files\/[0-9a-f]+\/report\.pdf$/);
    expect(files.get(d.src)?.length).toBe(PDF.length);
    expect(d.sections.map((s) => s.title)).toEqual(['Page 1', 'Page 2']);
    expect(d.blockCount).toBe(2); expect(d.resumeSection).toBe(0);
    const sec = await I.importedSection('file:/Docs/report.pdf', 1, storage, net);
    expect(sec).toMatchObject({ status: 'ready', title: 'Page 2', page: 2 });
    expect(sec.blocks.map((b) => b.text)).toEqual(['Second page words.']);
    const play = await I.importedReadAloud({ address: 'file:/Docs/report.pdf', section: 0, block: 0 }, storage, net);
    expect(play).toMatchObject({ ok: true, play: { op: 'play', id: 'file:/Docs/report.pdf', at: 0, text: 'First page words.\nSecond page words.' } });
    expect((await I.importedPlace({ address: 'file:/Docs/report.pdf', section: 1, block: -1 }, storage, net)).ok).toBe(true);
    I.forget(); F.forget();
    const back = await I.importedDoc('file:/Docs/report.pdf', storage, net);
    expect(back.resumeSection).toBe(1); expect(back.position).toBe(1);
  });
  test('D4 scan PDF with no text still shows its pages; empty book says no readable chapters', async () => {
    const d = await I.importedDoc('file:/Docs/scan.pdf', storage, net);
    expect(d).toMatchObject({ status: 'ready', kind: 'pdf', message: 'This PDF has no text to read.' });
    expect(d.src).toMatch(/scan\.pdf$/); expect(d.sections).toEqual([{ index: 0, title: 'Page 1' }]); expect(d.blockCount).toBe(0);
    expect(await I.importedReadAloud({ address: 'file:/Docs/scan.pdf', section: 0, block: 0 }, storage, net)).toMatchObject({ ok: false, message: 'This document has nothing to read.' });
    const empty = await I.importedDoc('file:/Docs/empty.epub', storage, net);
    expect(empty).toMatchObject({ status: 'empty', kind: 'epub', message: 'This EPUB has no readable chapters.' });
  });
});

describe('D2 D3 EPUB shared pictures and chapters', () => {
  test('D2 a path EPUB parses chapters, toc and writes its picture; read aloud skips pictures', async () => {
    const d = await I.importedDoc('file:/Docs/book.epub', storage, net);
    expect(d).toMatchObject({ status: 'ready', kind: 'epub', kindLabel: 'EPUB', title: 'book' });
    expect(d.sections.map((s) => s.title)).toEqual(['One', 'Two']);
    expect(d.blockCount).toBe(6);
    const sec = await I.importedSection('file:/Docs/book.epub', 0, storage, net);
    const img = sec.blocks.find((b) => b.kind === 'image');
    expect(img).toMatchObject({ kind: 'image', text: 'Lamp' });
    expect(img?.image).toMatch(/^app:\/cache\/files\/[0-9a-f]+\/epub-1\.png$/);
    expect(files.get(img!.image)?.length).toBe(PNG.length);
    expect(sec.blocks.map((b) => b.text).join(' ')).not.toContain('alert');
    expect(sec.blocks.map((b) => b.text).join(' ')).toContain('[image: Remote]');
    const play = await I.importedReadAloud({ address: 'file:/Docs/book.epub', section: 0, block: 0 }, storage, net);
    expect(play.ok).toBe(true);
    expect(play.play.text).toBe('One\nThe lantern was lit.\n[image: Remote]\nTwo\nThe harbour at dawn.');
    expect((await I.importedFind('file:/Docs/book.epub', 'HARBOUR', storage, net)).hits.length).toBe(1);
  });
  test('D3 the same book imported as doc: uses the same reader and writes the same picture', async () => {
    const address = M.addressOf(M.idOf('lamp.epub'));
    const d = await I.importedDoc(address, storage, net);
    expect(d).toMatchObject({ status: 'ready', kind: 'epub', title: 'lamp' });
    expect(d.sections.map((s) => s.title)).toEqual(['One', 'Two']);
    const sec = await I.importedSection(address, 0, storage, net);
    const img = sec.blocks.find((b) => b.kind === 'image');
    expect(img?.image).toMatch(/^app:\/cache\/files\/[0-9a-f]+\/epub-1\.png$/);
    expect(files.get(img!.image)?.length).toBe(PNG.length);
    expect(sec.blocks.map((b) => b.text).join(' ')).not.toContain('alert');
  });
  test('D3 a changed EPUB re-reads its picture under its new cache entry', async () => {
    const d1 = await I.importedDoc('file:/Docs/book.epub', storage, net);
    const sec1 = await I.importedSection('file:/Docs/book.epub', 0, storage, net);
    const p1 = sec1.blocks.find((b) => b.kind === 'image')!.image;
    const changed = makeBook({
      chapters: [{ id: 'c1', file: 'ch1.xhtml', xhtml: '<body><h1>Updated</h1><img src="images/pic.png" alt="Lamp"/></body>' }],
      nav: '<nav epub:type="toc"><a href="ch1.xhtml">Updated</a></nav>',
      extra: [{ name: 'OEBPS/images/pic.png', data: new Uint8Array([...PNG, 0]) }],
    });
    putFile('/Docs', 'book.epub', changed, '2026-11-21T10:00:00Z');
    const d2 = await I.importedDoc('file:/Docs/book.epub', storage, net);
    expect(d2.sections.map((s) => s.title)).toEqual(['Updated']);
    const p2 = (await I.importedSection('file:/Docs/book.epub', 0, storage, net)).blocks.find((b) => b.kind === 'image')!.image;
    expect(p2).not.toBe(p1); expect(files.get(p2)?.length).toBe(PNG.length + 1);
  });
});

describe('D5 failures', () => {
  test('missing file and broken EPUB end in one plain sentence; signed-out keeps the message', async () => {
    expect(await I.importedDoc('file:/Docs/ghost.pdf', storage, net)).toMatchObject({ status: 'notfound', message: 'That file is not there any more.' });
    const bad = await I.importedDoc('file:/Docs/broken.epub', storage, net);
    expect(bad.status).toBe('error'); expect(bad.message).toMatch(/not a readable e-book/i);
    fail = () => new SignedOutError('x');
    const out = await I.importedDoc('file:/Docs/report.pdf', storage, net);
    expect(out.status).toBe('error'); expect(out.message).toContain('Sign in');
    fail = null;
    expect((await I.importedSection('file:/Docs/ghost.epub', 0, storage, net)).status).toBe('loading');
    expect((await I.importedFind('file:/Docs/ghost.epub', 'x', storage, net)).hits).toEqual([]);
  });
});

describe('D6 Files route and download', () => {
  test('fileResolve sends PDF and EPUB to their own address, no texture open', async () => {
    calls = [];
    const pdf = await F.fileResolve({ address: 'file:/Docs/report.pdf', title: '' }, storage, net);
    expect(pdf).toEqual({ address: 'file:/Docs/report.pdf', target: 'file:/Docs/report.pdf', title: 'report.pdf', status: 'ready', message: '' });
    const epub = await F.fileResolve({ address: 'file:/Docs/book.epub', title: '' }, storage, net);
    expect(epub.target).toBe('file:/Docs/book.epub');
    expect(calls.some((c) => c.path === '/api/texture/files/open')).toBe(false);
  });
  test('fileOpen copies a PDF, an EPUB and an unsupported file to the cache for show or Download/Share', async () => {
    calls = [];
    const pdf = await F.fileOpen({ address: 'file:/Docs/report.pdf' }, storage, net);
    expect(pdf).toMatchObject({ status: 'ready', kind: 'pdf' });
    expect(pdf.src).toMatch(/report\.pdf$/); expect(files.get(pdf.src)?.length).toBe(PDF.length);
    expect(calls.some((c) => c.path === '/api/texture/files/open')).toBe(false);
    const epub = await F.fileOpen({ address: 'file:/Docs/book.epub' }, storage, net);
    expect(epub).toMatchObject({ status: 'ready', kind: 'epub' });
    expect(epub.src).toMatch(/book\.epub$/); expect(files.get(epub.src)?.length).toBe(LAMP_EPUB.length);
    const other = await F.fileOpen({ address: 'file:/Docs/archive.bin' }, storage, net);
    expect(other).toMatchObject({ status: 'ready', kind: 'other' });
    expect(other.src).toMatch(/archive\.bin$/); expect(new TextDecoder().decode(files.get(other.src))).toBe('binary');
    expect(FM.maxBytes('pdf')).toBeGreaterThan(0); expect(FM.maxBytes('epub')).toBeGreaterThan(0); expect(FM.maxBytes('other')).toBeGreaterThan(0);
    expect(FM.opensElsewhere('pdf')).toBe(false); expect(FM.opensElsewhere('epub')).toBe(false);
  });
  test('fileOpen and importedDoc share one download GET and text.json never collides with extracted text cache', async () => {
    calls = [];
    const [pdfOpen, pdfDoc] = await Promise.all([
      F.fileOpen({ address: 'file:/Docs/report.pdf' }, storage, net),
      I.importedDoc('file:/Docs/report.pdf', storage, net),
    ]);
    expect(pdfOpen.status).toBe('ready');
    expect(pdfDoc.status).toBe('ready');
    expect(calls.filter((c) => c.method === 'GET' && decodeURIComponent(c.path) === '/api/files/Docs/report.pdf').length).toBe(1);

    calls = [];
    const [epubOpen, epubDoc] = await Promise.all([
      F.fileOpen({ address: 'file:/Docs/book.epub' }, storage, net),
      I.importedDoc('file:/Docs/book.epub', storage, net),
    ]);
    expect(epubOpen.status).toBe('ready');
    expect(epubDoc.status).toBe('ready');
    expect(calls.filter((c) => c.method === 'GET' && decodeURIComponent(c.path) === '/api/files/Docs/book.epub').length).toBe(1);

    putFile('/Docs', 'text.json', enc('{"raw":true}'));
    const origPath = F.cachedOriginalPath({ path: '/Docs/text.json', name: 'text.json', size: 12, modified: null, isDirectory: false });
    expect(origPath.endsWith('/orig-text.json')).toBe(true);
    expect(origPath.endsWith('/text.json')).toBe(false);
  });
  test('importedDoc fails cleanly on unsupported direct file extensions with zero network calls', async () => {
    putFile('/Docs', 'x.docx', enc('docx bytes'));
    putFile('/Docs', 'x.pptx', enc('pptx bytes'));
    putFile('/Docs', 'x.md', enc('# hi'));
    putFile('/Docs', 'x.txt', enc('hi'));
    putFile('/Docs', 'x.html', enc('<p>hi</p>'));
    for (const ext of ['docx', 'pptx', 'md', 'txt', 'html', 'py', 'js', 'ts', 'go', 'swift', 'sh', 'yaml', 'toml', 'xml', 'css', 'sql', 'log', 'svg']) {
      calls = [];
      const d = await I.importedDoc(`file:/Docs/x.${ext}`, storage, net);
      expect(d.status).toBe('error');
      expect(calls).toEqual([]);
    }
  });
  test('importedDoc refuses an EPUB over 32 MB before downloading and copyOf discards a wrong-size PDF', async () => {
    folders.get('/Docs')!.set('huge.epub', { size: I.EPUB_MAX + 1, modified: '2026-11-20T10:00:00Z', bytes: enc('x') });
    calls = [];
    const huge = await I.importedDoc('file:/Docs/huge.epub', storage, net);
    expect(huge.status).toBe('error');
    expect(huge.message).toMatch(/too large/i);
    expect(huge.shareSrc).toBe('');
    expect(calls.filter((c) => c.method === 'GET' && decodeURIComponent(c.path) === '/api/files/Docs/huge.epub').length).toBe(0);

    const shortPdf = enc('%PDF-1.4\nshort');
    folders.get('/Docs')!.set('mismatch.pdf', { size: shortPdf.length + 50, modified: '2026-11-20T10:00:00Z', bytes: shortPdf });
    texts.set('mismatch.pdf', PDF_TEXT);
    texts.set('Docs/mismatch.pdf', PDF_TEXT);
    const badNet: F.Net = {
      ...net,
      toFile: async (_path: string, dest: string = '') => {
        sizes.set(dest, shortPdf.length);
        files.set(dest, shortPdf);
        return { bytes: shortPdf.length, contentType: 'application/pdf' };
      },
    } as F.Net;
    const mismatch = await I.importedDoc('file:/Docs/mismatch.pdf', storage, badNet);
    expect(mismatch.src).toBe('');
    expect(mismatch.shareSrc).toBe('');
    const dest = F.cachedOriginalPath({ path: '/Docs/mismatch.pdf', name: 'mismatch.pdf', size: shortPdf.length + 50, modified: Date.parse('2026-11-20T10:00:00Z'), isDirectory: false });
    expect(files.has(dest)).toBe(false);
    expect(sizes.has(dest)).toBe(false);
  });
});

describe('D7 pages reuse the one document reader', () => {
  const src = (f: string): string => readFileSync(new URL('./' + f, import.meta.url), 'utf8');
  test('FilePage sends PDF and EPUB to DocPage and direct text/code targets to NoPreview with Open in Texture', () => {
    const files = src('files.contract');
    expect(files).toContain('use DocPage from "./imported-docs.contract"');
    expect(files).toContain('else if info.kind == "pdf" or info.kind == "epub"\n      DocPage(address=address, title=title)');
    expect(files).toContain('else if info.target != ""\n      NoPreview(address=address, title=title, message="This file opens in Texture.", info=info)');
    expect(files).not.toContain('kind == "pdf" or info.kind == "epub"\n      FileWaiting');
    expect(files).not.toContain('kind == "markdown" or info.kind == "text" or info.kind == "code"\n      FileWaiting');
    expect(files).toContain('NoPreview(address=address, title=title, message="There is no viewer for this kind of file yet, so it cannot be previewed here.", info=info)');
  });
  test('DocPage draws EPUB pictures, PDF Open/Download/Share and a retry after failure; NoPreview offers Open in Texture, Download/Share and Try again', () => {
    const doc = src('imported-docs.contract');
    for (const s of ['doc-image-', 'doc-open-pdf', 'doc-download-pdf', 'doc-share-pdf', 'doc-missing-retry', 'ldAgain', 'DocBlockView(b=b, address=address, lit=(b.n == block))']) expect(doc).toContain(s);
    expect(doc).toContain('image b.image width="100%" height=240 max-height=360 object-fit="contain"');
    const viewers = src('viewers.contract');
    for (const s of ['nopreview-open-target', 'nopreview-download', 'nopreview-share', 'nopreview-retry', 'fvSave(`file-save-${address}`', 'fvAgain']) expect(viewers).toContain(s);
    const members = src('members-files.contract');
    for (const s of ['fvOpen(name: string, src: string)', 'fvSave(id: string, name: string, src: string)', 'fvAgain', 'fvReload']) expect(members).toContain(s);
    const importedMembers = src('members-imported.contract');
    expect(importedMembers).toContain('task ldSeenTask when ldInfo.address != ldSeen and ldInfo.status == "ready"');
    const importedTypes = src('imported-types.contract');
    expect(importedTypes).toContain('fn docPageAddress(a: string): bool = a.startsWith("doc:") or (a.startsWith("file:") and a.endsWith("/") == false and (a.toLowerCase().endsWith(".pdf") or a.toLowerCase().endsWith(".epub")))');
  });
});
