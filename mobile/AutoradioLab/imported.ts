// The imported documents' data: documents, slides, web pages, Markdown, plain text and pasted notes the person imports to read and hear. An imported document is a FILE ON THE
// PERSON'S COMPUTER, in the folder FOLDER (imported-model.ts); it is put there through the Files client (files.ts: fileUpload), listed by it (fileEntries), and its text is what
// the phone read directly (fileBytes) or what the computer read (files.ts fileTexture: POST /api/texture/files/open, then GET /api/texture/revisions/{id}: the server's
// pdftotext and pandoc, internal/content/extract.go). A web address is parsed by the computer's POST /api/content/import-url into readable text and saved here as Markdown,
// and pasted text is saved here as Markdown too. So the list is the same on every device signed in to the same computer, and an imported document is never deleted from here:
// it is the person's file; the Files page deletes. The phone keeps only what it can fetch again (under app:/cache/files/<key>/: the text as blocks, and the original for the
// page view and the share sheet) and the reading place of each document (app:/data/imported-places.json: small, per device).
//
// `importedReadAloud` and `importedQueue` answer the words (one line per block from a block to the end) as data; the page hands them to the shared radio (radioHandWords).
//
// Ways this can fail (each is a test in imported.test.ts):
//  1. Nothing chosen, a name that is not a PDF or an e-book, a file over what the phone can send: refused with a sentence, nothing sent.
//  2. The same file imported twice (the same name and size): one document, nothing uploaded again. Another file with a taken name gets a numbered name; nothing is overwritten.
//  3. The folder does not exist yet: it is made, once.
//  4. An upload that failed says why in plain words; one that did not land is not "added".
//  5. A file with no text (a scan) is kept on the computer, and the person is told it has no text to read.
//  6. A document that is gone from the computer says so; a document opened while signed out says to sign in; neither shows another document.
//  7. A position beyond the end or below zero is clamped; a place is kept across relaunches and wiped with the account.
//  8. The words handed to the player start at the chosen block when it is in the section on screen.
//  9. The text is fetched once per file version; a changed file (size or time) is fetched again.
// Logs carry counts and kinds, never a file name.
import type { Storage } from './app.contract.d.ts';
import { accountGeneration, authedJSON, writeCurrent } from './api.ts';
import * as F from './files.ts';
import * as FM from './files-model.ts';
import { textureSource } from './content.ts';
import * as M from './imported-model.ts';
import { EpubError, parseEpub } from './epub.ts';
import { lapYield } from './lap.ts';
/** Ends the turn between slices of a long read (Exact's scheduler.yield; a no-op under Bun). */
const lapTick = (): Promise<void> => lapYield('imported');
import type { Result } from './app.contract.d.ts';

export type ImportedList = Result<'importedList'>;
export type ImportedDocInfo = Result<'importedDoc'>;
export type ImportedSection = Result<'importedSection'>;
export type ImportedFind = Result<'importedFind'>;
export type ImportedAck = Result<'importedPlace'>;

export const PLACES_FILE = 'app:/data/imported-places.json';
/** The most the phone uploads: the file is read into JavaScript to be sent (files.ts fileUpload), and the engine's heap is 64 MiB. */
export const UPLOAD_MAX = FM.MEMORY_MAX;
/** The most the phone keeps a copy of, for the page view and the share sheet. A bigger document is still read (its text is the computer's). */
export const COPY_MAX = 100_000_000;
/** The most of an EPUB read into JavaScript to parse its chapters and pictures (the engine heap is 64 MiB). */
export const EPUB_MAX = 32_000_000;
const CACHE_VERSION = 2;
const OPEN_DOCUMENTS = 3;
/**
 * THE CACHE RULE (app:/cache/files, where the Files page keeps its own copies too). For imported documents: the original is kept for the COPY_KEEP documents opened last (it can be tens of megabytes),
 * the small text of every opened document stays (it is what the search reads), and a changed file's old version is removed whole. The record is `imported-lru.json` in the cache folder itself,
 * so the Files wipe removes it with the rest.
 */
export const COPY_KEEP = 6;
export const LRU_FILE = 'app:/cache/files/imported-lru.json';
const LRU_MAX = 200;

const NO_PLAY = { op: '', id: '', title: '', at: 0, text: '' };
const ack = (ok: boolean, message: string, play = NO_PLAY): ImportedAck => ({ ok, message, play });
const EMPTY_MESSAGE = 'Import a file, web page, or pasted text to read it here, hear it read aloud and search it. It is kept on your computer.';
const NO_TEXT: Record<M.DocKind, string> = {
  pdf: 'This PDF has no text to read.',
  epub: 'This EPUB has no readable chapters.',
  docx: 'This Word document has no readable text.',
  pptx: 'This presentation has no readable slides.',
  html: 'This web page has no readable text.',
  md: 'This Markdown file has no text to read.',
  txt: 'This file has no text to read.',
};
const GONE = 'This document is not on your computer any more.';

// ---------------------------------------------------------------- state between answers (cleared by forget())

type Loaded = { key: string; text: M.DocText; index: M.Index | null };
let places: Record<string, M.Place> | null = null;
let folderKnown = false;                              // the folder was listed, so it exists
const known = new Map<string, FM.Entry>();           // id -> the entry the last list or open saw
let open: Loaded[] = [];                              // the last few documents held in memory, newest last
let lastList: ImportedList | null = null;            // the last successful listing for this account generation: shown while another page is on top (never on an error or after a write)
let lastListEpoch = 0;
const clearLastList = (): void => { lastList = null; lastListEpoch++; };

let cacheGen = -1;
export function forget(): void { folderKnown = false; places = null; known.clear(); open = []; clearLastList(); cacheGen = accountGeneration(); }
/** The caches belong to the account generation they were made in: the first touch after it moved empties them. A late answer is checked against its own captured generation before it inserts. */
const sync = (): void => { if (cacheGen !== accountGeneration()) forget(); };
F.onFolderChange(clearLastList);

/** Sign-out (account.ts): the places and what this session holds. The cache is under app:/cache/files, which the Files wipe removes. Never throws. */
export async function wipeImported(storage: Storage | undefined): Promise<void> {
  forget();
  if (!storage) return;
  try { await storage.fs.rm(PLACES_FILE); } catch { /* absent */ }
}

async function loadPlaces(storage: Storage | undefined): Promise<Record<string, M.Place>> {
  sync();
  if (places) return places;
  const gen = accountGeneration();
  const mine: Record<string, M.Place> = {};
  places = mine;
  if (!storage) return mine;
  try {
    const v = JSON.parse(new TextDecoder().decode(await storage.fs.readFile(PLACES_FILE)));
    if (v && typeof v === 'object' && !Array.isArray(v)) {
      for (const [k, p] of Object.entries(v as Record<string, { block?: unknown; length?: unknown }>)) {
        if (p && typeof p.block === 'number' && typeof p.length === 'number') mine[k] = { block: p.block, length: p.length };
      }
    }
  } catch { /* none kept yet */ }
  if (gen !== accountGeneration()) { if (places === mine) places = null; return {}; }            // the account moved while the file was read: nothing of it is kept or shown
  return mine;
}
async function setPlace(storage: Storage | undefined, id: string, block: number, length: number, gen: number): Promise<void> {
  const all = await loadPlaces(storage);
  if (gen !== accountGeneration()) return;
  const b = M.clampBlock(block, length);
  if (all[id] && all[id].block === b && all[id].length === length) return;
  all[id] = { block: b, length };
  await writeCurrent(gen, storage, PLACES_FILE, new TextEncoder().encode(JSON.stringify(all)));
}

// ---------------------------------------------------------------- addresses (Imported documents or any Files document)

/** A document address: `doc:<id>[@block]` in the Imported documents folder, or `file:/path` anywhere in Files. */
type DocAddress = { kind: 'doc' | 'file'; id: string; key: string; path: string; block: number | null };
function docAddress(address: string): DocAddress | null {
  const parsed = M.parseAddress(address);
  if (parsed) {
    const name = M.nameOfId(parsed.id);
    if (name === null || !FM.validName(name)) return null;
    return { kind: 'doc', id: parsed.id, key: parsed.id, path: FM.join(M.FOLDER, name), block: parsed.block };
  }
  const file = FM.fromAddress(address);
  if (file && !file.isDirectory) {
    const name = FM.nameOf(file.path);
    const kind = name === '' ? null : M.kindOfName(name);
    if (kind !== 'pdf' && kind !== 'epub') return null;
    return { kind: 'file', id: address, key: 'file:' + file.path, path: file.path, block: null };
  }
  return null;
}
async function entryOfAddress(d: DocAddress, net: F.Net, refresh = false): Promise<FM.Entry | null> {
  if (d.kind === 'doc') return entryOf(d.id, net, refresh);
  const listed = await F.fileEntries(FM.parent(d.path), net);
  return listed.entries.find((e) => e.path === d.path && !e.isDirectory) ?? null;
}

// ---------------------------------------------------------------- the computer's folder

const say = F.say;
const isMissing = (e: unknown): boolean => (e as { status?: number })?.status === 404;
const cacheKey = (e: FM.Entry): string => FM.hash(`${e.path}|${e.size}|${e.modified ?? ''}`);

/** The documents in the folder (PDFs and e-books), newest first; a folder that does not exist yet holds none. */
async function entries(net: F.Net): Promise<FM.Entry[]> {
  sync();
  const gen = accountGeneration();
  let listed;
  try { listed = await F.fileEntries(M.FOLDER, net); if (gen === accountGeneration()) folderKnown = true; } catch (e) { if (isMissing(e)) { if (gen === accountGeneration()) folderKnown = false; return []; } throw e; }
  if (gen !== accountGeneration()) return [];                                                       // a late list of the previous account's folder is not kept
  const docs = listed.entries.filter((e) => !e.isDirectory && M.kindOfName(e.name) !== null)
    .sort((a, b) => (b.modified ?? 0) - (a.modified ?? 0) || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
  for (const e of docs) known.set(M.idOf(e.name), e);
  return docs;
}
/** The documents of the folder (for the search's document source, imported-search.ts). */
export const entriesOf = entries;
async function entryOf(id: string, net: F.Net, refresh = false): Promise<FM.Entry | null> {
  const name = M.nameOfId(id);
  if (name === null || M.kindOfName(name) === null) return null;
  if (!refresh) { const k = known.get(id); if (k) return k; }
  known.delete(id);
  await entries(net);
  return known.get(id) ?? null;
}

// ---------------------------------------------------------------- the text

type Text = { status: 'ready' | 'empty' | 'error'; message: string; doc?: Loaded };
const remember = (l: Loaded, gen: number): Loaded => { if (gen !== accountGeneration()) return l; sync(); open = [...open.filter((o) => o.key !== l.key), l].slice(-OPEN_DOCUMENTS); return l; };

/** The text of a document: held in memory, else read from the phone's copy of what the computer read, else read directly (small text) or asked of the computer (and kept). */
async function computerText(e: FM.Entry, kind: M.DocKind, storage: Storage | undefined, net: F.Net): Promise<{ ok: true; text: M.DocText } | { ok: false; message: string }> {
  try {
    const r = await F.fileTexture(e, storage, net);
    if (r.status !== 'ready' || !r.target.startsWith('texture:')) return { ok: false, message: r.message === '' ? 'Your computer could not read this document.' : r.message };
    const md = await textureSource(r.target.slice('texture:'.length), async (p) => (await net.json(p)).body);
    const text = kind === 'pdf' ? await M.fromPdfTextAsync(md ?? '', lapTick) : await M.fromMarkdownAsync(md ?? '', lapTick);
    return { ok: true, text };
  } catch (err) {
    return { ok: false, message: say(err) };
  }
}
async function readEpubBytes(e: FM.Entry, storage: Storage | undefined, net: F.Net, copy: string): Promise<{ ok: true; bytes: Uint8Array } | { ok: false; message: string }> {
  if (e.size > EPUB_MAX) return { ok: false, message: `This EPUB is ${FM.sizeLabel(e.size)}, too large to open on this phone.` };
  let bytes: Uint8Array | null = null;
  if (copy !== '' && storage) {
    try {
      const b = await storage.fs.readFile(copy);
      bytes = b instanceof Uint8Array ? b : new Uint8Array(b as ArrayBuffer);
    } catch { /* fetched directly below */ }
  }
  if (!bytes) {
    if (e.size > FM.MEMORY_MAX) return { ok: false, message: `This EPUB is ${FM.sizeLabel(e.size)}, too large to open on this phone.` };
    try { bytes = await F.fileBytes(e.path, storage, net); } catch (err) { return { ok: false, message: say(err) }; }
  }
  if (bytes.length > EPUB_MAX) return { ok: false, message: `This EPUB is ${FM.sizeLabel(bytes.length)}, too large to open on this phone.` };
  return { ok: true, bytes };
}
async function epubText(e: FM.Entry, kind: M.DocKind, storage: Storage | undefined, net: F.Net, key: string, gen: number): Promise<{ ok: true; text: M.DocText } | { ok: false; status: 'error' | 'empty'; message: string }> {
  const copy = await copyOf(e, storage, net);
  const read = await readEpubBytes(e, storage, net, copy);
  if (!read.ok) return { ok: false, status: 'error', message: read.message };
  let book;
  try { book = await parseEpub(read.bytes, lapTick); }
  catch (err) { return { ok: false, status: 'error', message: err instanceof EpubError ? err.message : say(err) }; }
  const images = new Map<string, string>();
  if (storage && gen === accountGeneration()) {
    let n = 0;
    for (const [path, img] of Object.entries(book.images)) {
      n++;
      const dest = `${F.CACHE_DIR}/${key}/epub-${n}.${img.ext}`;
      try {
        await storage.fs.mkdir(`${F.CACHE_DIR}/${key}`).catch(() => {});
        if (await writeCurrent(gen, storage, dest, img.bytes)) images.set(path, dest);
      } catch { /* a missing picture falls back to its alt text */ }
    }
  }
  const blocks: M.Block[] = [];
  const sections: M.Section[] = [];
  for (const ch of book.chapters) {
    const start = blocks.length;
    for (const b of ch.blocks) {
      blocks.push({ kind: b.kind, level: b.level, text: b.text, marker: b.marker, section: sections.length, image: b.kind === 'image' ? (images.get(b.image) ?? '') : '' });
    }
    if (blocks.length > start) sections.push({ title: ch.title, start, count: blocks.length - start });
  }
  if (blocks.length === 0) return { ok: false, status: 'empty', message: NO_TEXT[kind] };
  return { ok: true, text: { sections, blocks } };
}

async function textOf(e: FM.Entry, storage: Storage | undefined, net: F.Net): Promise<Text> {
  sync();
  const gen = accountGeneration();
  const key = cacheKey(e), kind = M.kindOfName(e.name)!;
  const held = open.find((o) => o.key === key);
  if (held) return { status: 'ready', message: '', doc: remember(held, gen) };
  const file = `${F.CACHE_DIR}/${key}/text.json`;
  if (storage) {
    try {
      const v = JSON.parse(new TextDecoder().decode(await storage.fs.readFile(file)));
      await lapTick();
      if ((kind !== 'epub' || v?.v === CACHE_VERSION) && Array.isArray(v?.sections) && Array.isArray(v?.blocks) && v.blocks.length > 0) {
        return { status: 'ready', message: '', doc: remember({ key, text: { sections: v.sections, blocks: v.blocks }, index: null }, gen) };
      }
    } catch { /* not kept yet */ }
  }
  try {
    let text: M.DocText | null = null;
    if (kind === 'epub') {
      const r = await epubText(e, kind, storage, net, key, gen);
      if (!r.ok) return { status: r.status, message: r.message };
      text = r.text;
    } else if (M.isDirectTextName(e.name) && e.size <= FM.MEMORY_MAX) {
      try {
        const raw = new TextDecoder('utf-8', { fatal: true }).decode(await F.fileBytes(e.path, storage, net));
        text = kind === 'md' ? await M.fromMarkdownAsync(raw, lapTick) : await M.fromPlainTextAsync(raw, lapTick);
      } catch { text = null; }                                        // bytes not had or not UTF-8: the computer's reader is asked instead
    }
    if (!text) {
      const r = await computerText(e, kind, storage, net);
      if (!r.ok) return { status: 'error', message: r.message };
      text = r.text;
    }
    if (text.blocks.length === 0) return { status: 'empty', message: NO_TEXT[kind] };
    await lapTick();
    if (storage && gen === accountGeneration()) {
      try { await storage.fs.mkdir(`${F.CACHE_DIR}/${key}`).catch(() => {}); await writeCurrent(gen, storage, file, new TextEncoder().encode(JSON.stringify(kind === 'epub' ? { v: CACHE_VERSION, ...text } : text))); } catch { /* a full disk loses only the copy */ }
    }
    console.log(`imported: text kind=${kind} blocks=${text.blocks.length} sections=${text.sections.length}`);
    return { status: 'ready', message: '', doc: remember({ key, text, index: null }, gen) };
  } catch (err) {
    return { status: 'error', message: say(err) };
  }
}
const indexOf = async (d: Loaded): Promise<M.Index> => (d.index ??= await M.buildIndexAsync(d.text.blocks, lapTick));

/** The original, for the page view of a PDF and the share sheet: shares one in-flight download with Files (`files.ts`). '' when it cannot be had. */
async function copyOf(e: FM.Entry, storage: Storage | undefined, net: F.Net): Promise<string> {
  const cap = M.kindOfName(e.name) === 'epub' ? EPUB_MAX : COPY_MAX;
  if (!storage || e.size > cap) return '';
  try { return await F.ensureCachedCopy(e, storage, net, cap, true); } catch { return ''; }
}

type Kept = { path: string; key: string; name: string; copy: boolean };
/** Note that this version was just used: drop the old versions of the same file, keep the original of the last COPY_KEEP, forget the oldest past LRU_MAX. Never throws. */
async function keepCache(e: FM.Entry, storage: Storage | undefined, gen: number): Promise<void> {
  if (!storage || gen !== accountGeneration()) return;
  const key = cacheKey(e);
  let list: Kept[] = [];
  try { const v = JSON.parse(new TextDecoder().decode(await storage.fs.readFile(LRU_FILE))); if (Array.isArray(v)) list = v.filter((k): k is Kept => k && typeof k.path === 'string' && typeof k.key === 'string' && typeof k.name === 'string'); } catch { /* none yet */ }
  const rm = async (p: string): Promise<void> => { try { await storage.fs.rm(p); } catch { /* absent */ } };
  for (const k of list.filter((k) => k.path === e.path && k.key !== key)) await rm(`${F.CACHE_DIR}/${k.key}`);
  list = list.filter((k) => k.key !== key && k.path !== e.path);
  list.push({ path: e.path, key, name: e.name, copy: true });
  while (list.length > LRU_MAX) { const old = list.shift()!; await rm(`${F.CACHE_DIR}/${old.key}`); }
  for (const k of list.slice(0, Math.max(0, list.length - COPY_KEEP))) if (k.copy) { await rm(`${F.CACHE_DIR}/${k.key}/${F.cachedOriginalName(k.name)}`); k.copy = false; }
  if (gen === accountGeneration()) { try { await writeCurrent(gen, storage, LRU_FILE, new TextEncoder().encode(JSON.stringify(list))); } catch { /* the rule runs again next open */ } }
}

// ---------------------------------------------------------------- the list

const rowOf = (e: FM.Entry, p: Record<string, M.Place>): ImportedList['rows'][number] => {
  const id = M.idOf(e.name), kind = M.kindOfName(e.name)!;
  return { id, address: M.addressOf(id), title: M.titleOf(e.name), kindLabel: M.kindLabel(kind), detail: [M.kindLabel(kind), FM.sizeLabel(e.size), M.progressLabel(p[id])].join(' · '), progress: M.progressOf(p[id]) };
};
const listing = (rows: ImportedList['rows'], message = '', status?: string): ImportedList => ({
  status: status ?? (rows.length === 0 ? 'empty' : 'ready'), message: message === '' && rows.length === 0 && status !== 'error' ? EMPTY_MESSAGE : message, count: rows.length, rows,
});

/** The address of the place (launcher.contract; pages.ts). */
export const PLACE = 'imported:';

/**
 * The place's list. The contract asks it with the address of whatever page is on top (members-imported.contract), so it is asked on every page change: only the place itself reads the folder
 * (an import answers as the place). Any other page gets the last successful listing of this account generation when one is held (no "0 documents" flash after the first load), else an empty
 * "loading" record, with no request and nothing announced (as importedDoc answers an address that is not a document). On 2026-11-28 each page change was a request: 113 in a proof run, 404 every time.
 */
export async function importedList(at: string, storage?: Storage, net: F.Net = F.realNet, message = ''): Promise<ImportedList> {
  sync();
  if (at !== PLACE) return lastList ?? listing([], '', 'loading');
  const gen = accountGeneration();
  F.folderChanged();                    // the page is read: the search's copy of the folder is read again at its next read (imported-source.ts); any cached list is stale
  const epoch = lastListEpoch;
  try {
    const docs = await entries(net);
    const p = await loadPlaces(storage);
    const out = listing(docs.map((e) => rowOf(e, p)), message);
    if (gen === accountGeneration() && epoch === lastListEpoch) lastList = out;
    return out;
  } catch (e) { return listing([], say(e), 'error'); }
}

// ---------------------------------------------------------------- a document

const blankInfo = (address: string): ImportedDocInfo => ({
  address, id: '', title: '', fileName: '', kind: '', kindLabel: '', status: 'loading', message: '', src: '', shareSrc: '', sections: [], blockCount: 0, position: 0, resumeSection: 0, resumeBlock: -1,
});

export async function importedDoc(address: string, storage?: Storage, net: F.Net = F.realNet): Promise<ImportedDocInfo> {
  const parsed = docAddress(address);
  if (!parsed) {
    if (address.startsWith('file:') && !address.endsWith('/')) {
      return { ...blankInfo(address), status: 'error', message: 'This file cannot be opened in the document reader.' };
    }
    return blankInfo(address);
  }
  const gen = accountGeneration();
  const base = { ...blankInfo(address), id: parsed.id };
  const e = await entryOfAddress(parsed, net, true).catch((err): Error => (err instanceof Error ? err : new Error('read')));
  if (e instanceof Error) return { ...base, status: 'error', message: say(e) };
  if (!e) return { ...base, status: 'notfound', message: parsed.kind === 'file' ? 'That file is not there any more.' : GONE };
  const kind = M.kindOfName(e.name)!;
  const head = { ...base, title: M.titleOf(e.name), fileName: e.name, kind, kindLabel: M.kindLabel(kind) };
  if (kind === 'epub' && e.size > EPUB_MAX) {
    return { ...head, status: 'error', message: `This EPUB is ${FM.sizeLabel(e.size)}, too large to open on this phone.`, shareSrc: '' };
  }
  const copy = await copyOf(e, storage, net);
  const t = await textOf(e, storage, net);
  await keepCache(e, storage, gen);
  if (t.status !== 'ready' || !t.doc) {
    // A PDF whose original is here still shows its pages when the computer has no text for it.
    if (kind === 'pdf' && copy !== '') {
      return {
        ...head, status: 'ready', message: t.status === 'empty' ? NO_TEXT.pdf : (t.message || ''), src: copy, shareSrc: copy,
        sections: [{ index: 0, title: 'Page 1' }], blockCount: 0, position: 0, resumeSection: 0, resumeBlock: -1,
      };
    }
    return { ...head, status: t.status === 'empty' ? 'empty' : 'error', message: t.message, shareSrc: copy };
  }
  const text = t.doc.text;
  const p = await loadPlaces(storage);
  if (parsed.block !== null) await setPlace(storage, parsed.key, parsed.block, text.blocks.length, gen);
  else if (p[parsed.key] && p[parsed.key].length !== text.blocks.length) await setPlace(storage, parsed.key, p[parsed.key].block, text.blocks.length, gen);
  const position = M.clampBlock((await loadPlaces(storage))[parsed.key]?.block ?? 0, text.blocks.length);
  const src = kind === 'pdf' ? copy : '';
  return {
    ...head, status: 'ready', message: kind === 'pdf' && src === '' ? 'The original PDF could not be shown, so its text is here.' : '', src, shareSrc: copy,
    sections: text.sections.map((s, i) => ({ index: i, title: s.title })), blockCount: text.blocks.length, position, resumeSection: M.sectionOf(text, position), resumeBlock: position,
  };
}

async function held(address: string, storage: Storage | undefined, net: F.Net): Promise<{ id: string; key: string; e: FM.Entry; d: Loaded } | null> {
  const parsed = docAddress(address);
  if (!parsed) return null;
  const e = await entryOfAddress(parsed, net).catch(() => null);
  if (!e) return null;
  const t = await textOf(e, storage, net);
  return t.doc ? { id: parsed.kind === 'doc' ? parsed.id : address, key: parsed.key, e, d: t.doc } : null;
}

export async function importedSection(address: string, index: number, storage?: Storage, net: F.Net = F.realNet): Promise<ImportedSection> {
  const none: ImportedSection = { index: 0, count: 0, title: '', start: 0, page: 1, status: 'loading', blocks: [] };
  const h = await held(address, storage, net);
  if (!h || h.d.text.sections.length === 0) return none;
  const t = h.d.text;
  const i = Math.min(Math.max(Math.trunc(index) || 0, 0), t.sections.length - 1), s = t.sections[i];
  const blocks = t.blocks.slice(s.start, s.start + s.count).map((b, k) => ({ n: s.start + k, kind: b.kind, level: b.level, text: b.text, marker: b.marker, image: b.image ?? '' }));
  // A PDF's section is titled "Page N" with N the real page (pages without text are not sections).
  const page = parseInt(s.title.replace('Page ', ''), 10);
  return { index: i, count: t.sections.length, title: s.title, start: s.start, page: Number.isFinite(page) ? page : i + 1, status: 'ready', blocks };
}

export async function importedFind(address: string, query: string, storage?: Storage, net: F.Net = F.realNet): Promise<ImportedFind> {
  const q = query.trim();
  const none: ImportedFind = { query: '', hits: [], message: '' };
  if (q === '') return none;
  const h = await held(address, storage, net);
  if (!h) return none;
  const t = h.d.text;
  const hits = M.search(await indexOf(h.d), q, 50).map((n) => ({ block: n, section: t.blocks[n].section, label: t.sections[t.blocks[n].section]?.title ?? '', snippet: M.snippet(t.blocks[n].text, q) }));
  return { query: q, hits, message: hits.length === 0 ? `Nothing in this document matches “${q}”.` : '' };
}

/** The place left off. block < 0: the start of `section` (a chapter or page just opened). */
export async function importedPlace(a: { address: string; section: number; block: number }, storage?: Storage, net: F.Net = F.realNet): Promise<ImportedAck> {
  const gen = accountGeneration();
  const h = await held(a.address, storage, net);
  if (!h) return ack(false, GONE);
  const t = h.d.text;
  const b = a.block >= 0 ? a.block : (t.sections.length === 0 ? 0 : t.sections[Math.min(Math.max(Math.trunc(a.section), 0), t.sections.length - 1)].start);
  await setPlace(storage, h.key, b, t.blocks.length, gen);
  return ack(true, '');
}

async function hand(op: 'play' | 'queue', a: { address: string; section: number; block: number }, storage: Storage | undefined, net: F.Net): Promise<ImportedAck> {
  const h = await held(a.address, storage, net);
  const at = h ? M.startBlock(h.d.text, a.section, a.block) : null;
  if (!h || at === null) return ack(false, 'This document has nothing to read.');
  const words = M.spokenFrom(h.d.text, at);
  return ack(true, op === 'queue' ? 'Added to the queue.' : '', { op, id: h.id, title: M.titleOf(h.e.name), at, text: words.join('\n') });
}
export const importedReadAloud = (a: { address: string; section: number; block: number }, storage?: Storage, net: F.Net = F.realNet): Promise<ImportedAck> => hand('play', a, storage, net);
export const importedQueue = (a: { address: string; section: number; block: number }, storage?: Storage, net: F.Net = F.realNet): Promise<ImportedAck> => hand('queue', a, storage, net);

/** Spoken words for an imported document from block `at`, used by the radio runtime when a persisted `document` entry starts without in-memory `provided` words (e.g. after relaunch or sync). */
export async function importedWords(id: string, at: number, storage?: Storage, net: F.Net = F.realNet): Promise<{ title: string; paragraphs: string[] } | undefined> {
  if (id === '') return undefined;
  const h = await held(id.startsWith('file:') ? id : M.addressOf(id), storage, net);
  if (!h) return undefined;
  const paragraphs = M.spokenFrom(h.d.text, at);
  if (paragraphs.length === 0) return undefined;
  return { title: M.titleOf(h.e.name), paragraphs };
}

// ---------------------------------------------------------------- importing

export async function importedAdd(a: { from: string; name: string }, storage?: Storage, net: F.Net = F.realNet): Promise<ImportedList> {
  const again = (message: string): Promise<ImportedList> => importedList(PLACE, storage, net, message);
  clearLastList();
  if (a.from === '' || !storage) return again('Nothing was chosen to add.');
  const kind = M.kindOfName(a.name);
  if (!kind) return again('Only documents, slides, web pages, Markdown and text files can be imported.');
  let size: number;
  try { size = (await storage.fs.stat(a.from)).size; } catch { return again('Nothing was chosen to add.'); }
  if (size > UPLOAD_MAX) return again(`This file is ${FM.sizeLabel(size)}, too large to import from this phone (the limit is ${FM.sizeLabel(UPLOAD_MAX)}).`);
  let existing: FM.Entry[];
  try { existing = await entries(net); } catch (e) { return again(say(e)); }
  const same = existing.find((e) => e.name === a.name && e.size === size);
  if (same) return again(`“${M.titleOf(same.name)}” is already imported.`);
  const name = M.uniqueName(a.name, new Set(existing.map((e) => e.name)));
  if (!FM.validName(name)) return again('That name cannot be used. Avoid slashes and empty names.');
  if (!folderKnown) { try { await F.fileMkdir({ dir: '/', name: M.FOLDER.slice(1) }, storage, net); } catch { /* the upload says why not */ } }
  const up = await F.fileUpload({ from: a.from, name, dir: M.FOLDER }, storage, net);
  let landed: FM.Entry | undefined;
  try { landed = (await entries(net)).find((e) => e.name === name && e.size === size); } catch { /* the list below says */ }
  if (!landed) return again(up.message.startsWith('Added') ? 'The file could not be imported.' : up.message);
  try { await storage.fs.rm(a.from); } catch { /* the picker's copy goes with sign-out at the latest */ }          // the file is on the computer now: the phone keeps no second copy of it
  const t = await textOf(landed, storage, net);
  console.log(`imported: added kind=${kind} text=${t.status}`);
  const title = M.titleOf(name);
  return again(t.status === 'ready' ? `Imported “${title}”.` : `“${title}” is on your computer. ${t.message}`);
}

// ---------------------------------------------------------------- importing a web address or pasted text as Markdown

let uploadSeq = 0;
const urlError = (e: unknown): string => {
  const status = (e as { status?: number })?.status;
  if (status === 400) return 'That web address could not be read.';
  if (status === 404) return 'This computer cannot import web pages yet.';
  if (status === 502 || status === 503 || status === 504) return 'That web page could not be reached. Check the address and try again.';
  if (typeof status === 'number' && status !== 401) return 'That web page could not be imported. Check the address and try again.';
  return say(e);
};
/** Write generated Markdown as a `.md` file in the person's Imported documents folder through the Files client (staged under the cache, never a second copy kept). */
async function saveImportedMarkdown(fileName: string, content: string, storage: Storage, net: F.Net, succeeded: (title: string) => string): Promise<ImportedList> {
  const again = (message: string): Promise<ImportedList> => importedList(PLACE, storage, net, message);
  clearLastList();
  const payload = new TextEncoder().encode(content);
  if (payload.length > UPLOAD_MAX) return again(`This is ${FM.sizeLabel(payload.length)}, too large to import from this phone (the limit is ${FM.sizeLabel(UPLOAD_MAX)}).`);
  let existing: FM.Entry[];
  try { existing = await entries(net); } catch (e) { return again(say(e)); }
  const name = M.uniqueName(fileName, new Set(existing.map((e) => e.name)));
  if (!FM.validName(name)) return again('That name cannot be used. Avoid slashes and empty names.');
  if (!folderKnown) { try { await F.fileMkdir({ dir: '/', name: M.FOLDER.slice(1) }, storage, net); } catch { /* the upload says why not */ } }
  const temp = `${F.CACHE_DIR}/imported-${++uploadSeq}.md`;
  try {
    await storage.fs.mkdir(F.CACHE_DIR).catch(() => {});
    await storage.fs.writeFile(temp, payload);
    const up = await F.fileUpload({ from: temp, name, dir: M.FOLDER }, storage, net);
    let landed: FM.Entry | undefined;
    try { landed = (await entries(net)).find((e) => e.name === name && e.size === payload.length); } catch { /* the list below says */ }
    if (!landed) return again(up.message.startsWith('Added') ? 'The document could not be imported.' : up.message);
    F.folderChanged();
    const t = await textOf(landed, storage, net);
    const title = M.titleOf(name);
    console.log(`imported: added kind=${M.kindOfName(name)} text=${t.status}`);
    return again(t.status === 'ready' ? succeeded(title) : `“${title}” is on your computer. ${t.message}`);
  } catch (e) {
    return again(say(e));
  } finally {
    try { await storage.fs.rm(temp); } catch { /* absent */ }
  }
}
/** Import a web page: POST /api/content/import-url with { url } only, save the parsed text as /Imported documents/<Title>.md. */
export async function importedAddUrl(rawUrl: string, storage?: Storage, net: F.Net = F.realNet): Promise<ImportedList> {
  const again = (message: string): Promise<ImportedList> => importedList(PLACE, storage, net, message);
  const target = M.normalizeImportUrl(rawUrl);
  if (!target) return again('Enter a web address that starts with http:// or https://.');
  if (!storage) return again('Sign in to import a web page.');
  let reply;
  try { reply = await net.json('/api/content/import-url', { method: 'POST', body: { url: target } }); }
  catch (e) { return again(urlError(e)); }
  const item = reply?.body && typeof reply.body === 'object' ? (reply.body as Record<string, unknown>) : null;
  const text = item && typeof item.text_content === 'string' ? item.text_content.trim() : '';
  if (text === '') return again('No readable text was found at that address.');
  const sourceUrl = item && typeof item.source_url === 'string' && item.source_url.trim() !== '' ? item.source_url.trim() : target;
  const rawTitle = item && typeof item.title === 'string' ? item.title.trim() : '';
  const title = rawTitle !== '' ? rawTitle : (M.hostOfUrl(sourceUrl) || 'Imported page');
  const md = M.formatImportedUrlMarkdown(title, sourceUrl, text);
  const fileName = M.safeDocFileName(title, M.hostOfUrl(sourceUrl) || 'Imported page');
  return saveImportedMarkdown(fileName, md, storage, net, (t) => `Imported “${t}”.`);
}
/** Save pasted text or Markdown as /Imported documents/<Title>.md, inferring a title when none is given. */
export async function importedAddText(title: string, rawText: string, storage?: Storage, net: F.Net = F.realNet): Promise<ImportedList> {
  const again = (message: string): Promise<ImportedList> => importedList(PLACE, storage, net, message);
  const body = String(rawText ?? '');
  if (body.trim() === '') return again('Paste some text to import.');
  if (!storage) return again('Sign in to save a pasted note.');
  const made = M.formatPastedTextMarkdown(String(title ?? ''), body);
  return saveImportedMarkdown(made.fileName, made.content, storage, net, (t) => `Saved “${t}”.`);
}
