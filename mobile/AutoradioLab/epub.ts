// EPUB archive reader, shared by Imported documents and Files (no native code, no DOM, no network).
// An EPUB is an untrusted ZIP: the central directory is read with bounds checks, only stored/deflated entries are opened,
// declared sizes and CRCs are checked, encryption is refused (font obfuscation excepted), paths never escape the archive,
// no script/style/SVG/MathML or remote resource is read, and only referenced raster images are inflated (bounded).
// Failure list: epub.test.ts (E1 to E9). The messages a person sees are plain sentences from EpubError.message.
export const MAX_ENTRIES = 5000;
export const MAX_ENTRY_BYTES = 32_000_000;
export const MAX_TOTAL_BYTES = 128_000_000;
export const MAX_CHAPTERS = 400;
export const MAX_IMAGES = 300;
export const MAX_IMAGE_BYTES = 48_000_000;

export type EpubBlock = { kind: 'heading' | 'paragraph' | 'quote' | 'item' | 'code' | 'rule' | 'image'; level: number; text: string; marker: string; image: string };
export type EpubChapter = { id: string; href: string; title: string; blocks: EpubBlock[] };
export type EpubImage = { bytes: Uint8Array; mime: string; ext: string };
export type EpubBook = { title: string; author: string; language: string; chapters: EpubChapter[]; images: Record<string, EpubImage>; warnings: string[] };

export type EpubErrorKind = 'notAZip' | 'truncated' | 'unsupported' | 'tooLarge' | 'corrupt' | 'missing' | 'protected';
export class EpubError extends Error {
  constructor(public kind: EpubErrorKind, public detail: string) {
    const messages: Record<EpubErrorKind, string> = {
      notAZip: 'This file is not a readable e-book (it is not a ZIP).',
      truncated: 'This e-book file is cut short or damaged.',
      unsupported: `This e-book uses something that cannot be read here yet: ${detail}.`,
      tooLarge: `This e-book is too large to open: ${detail}.`,
      corrupt: `This e-book is damaged: ${detail}.`,
      missing: `This e-book is incomplete: ${detail} is missing.`,
      protected: 'This book is protected and cannot be opened.',
    };
    super(messages[kind]);
    this.name = 'EpubError';
  }
}

const enc = new TextDecoder('utf-8');
const u16 = (d: Uint8Array, o: number): number | null => (o >= 0 && o + 2 <= d.length ? d[o] | (d[o + 1] << 8) : null);
const u32 = (d: Uint8Array, o: number): number | null => (o >= 0 && o + 4 <= d.length ? (d[o] | (d[o + 1] << 8) | (d[o + 2] << 16) | (d[o + 3] << 24)) >>> 0 : null);

let crcTable: Uint32Array | null = null;
function crc32(data: Uint8Array): number {
  if (!crcTable) {
    crcTable = new Uint32Array(256);
    for (let n = 0; n < 256; n++) {
      let c = n;
      for (let k = 0; k < 8; k++) c = (c & 1) !== 0 ? (0xedb88320 ^ (c >>> 1)) >>> 0 : c >>> 1;
      crcTable[n] = c >>> 0;
    }
  }
  let c = 0xffffffff;
  for (let i = 0; i < data.length; i++) c = (crcTable[(c ^ data[i]) & 0xff] ^ (c >>> 8)) >>> 0;
  return (c ^ 0xffffffff) >>> 0;
}

type ZipEntry = { name: string; method: number; flags: number; crc: number; compressedSize: number; size: number; localOffset: number };

/** Safe archive path: no backslash, no leading /, no empty/. segments, and no ".." escaping the root. */
function safeName(name: string): boolean {
  if (name === '' || name.startsWith('/') || name.includes('\0') || name.includes('\\')) return false;
  const parts = name.split('/');
  if (parts.some((p) => p === '..' || p === '.')) return false;
  return true;
}
/** Resolve an href relative to a base archive path, refusing escapes, schemes (http:, data:, …) and traversal above the root. */
export function resolveArchivePath(base: string, href: string): string | null {
  let h = String(href ?? '').trim();
  if (h === '') return null;
  h = h.split('#', 1)[0].split('?', 1)[0];
  if (h === '' || h.includes('\0') || h.includes('\\') || /^[A-Za-z][A-Za-z0-9+.-]*:/.test(h)) return null;
  try { h = decodeURIComponent(h); } catch { return null; }
  if (h.includes('\0') || h.includes('\\')) return null;
  const out: string[] = [];
  if (!h.startsWith('/')) for (const p of base.split('/').slice(0, -1)) if (p !== '') out.push(p);
  for (const p of h.split('/')) {
    if (p === '' || p === '.') continue;
    if (p === '..') { if (out.length === 0) return null; out.pop(); continue; }
    out.push(p);
  }
  return out.length === 0 ? null : out.join('/');
}

async function inflateRaw(raw: Uint8Array, expectSize: number): Promise<Uint8Array> {
  if (typeof DecompressionStream !== 'function') throw new EpubError('unsupported', 'compressed text');
  let out: Uint8Array;
  try {
    const stream = new Blob([raw as unknown as BlobPart]).stream().pipeThrough(new DecompressionStream('deflate-raw'));
    const reader = stream.getReader();
    const chunks: Uint8Array[] = [];
    let total = 0;
    for (;;) {
      const step = await reader.read();
      if (step.done) break;
      const chunk: Uint8Array = step.value ?? new Uint8Array(0);
      total += chunk.length;
      // A ZIP bomb declares a small size; never inflate past the declared size plus one byte.
      if (total > expectSize) {
        await reader.cancel().catch(() => {});
        throw new EpubError('corrupt', 'a file inflates past its declared size');
      }
      chunks.push(chunk);
    }
    out = new Uint8Array(total);
    let at = 0;
    for (const c of chunks) { out.set(c, at); at += c.length; }
  } catch (err) {
    if (err instanceof EpubError) throw err;
    throw new EpubError('corrupt', 'the compressed data cannot be read');
  }
  if (out.length !== expectSize) throw new EpubError('corrupt', 'a file has the wrong size');
  return out;
}

class Zip {
  private map = new Map<string, ZipEntry>();
  private lower = new Map<string, ZipEntry>();
  constructor(private d: Uint8Array, entries: ZipEntry[]) {
    for (const e of entries) {
      if (e.name.endsWith('/') || !safeName(e.name)) continue;
      if (!this.map.has(e.name)) this.map.set(e.name, e);
      const k = e.name.toLowerCase();
      if (!this.lower.has(k)) this.lower.set(k, e);
    }
  }
  static async parse(d: Uint8Array): Promise<{ zip: Zip; entries: ZipEntry[] }> {
    if (d.length < 22) throw new EpubError('notAZip', '');
    if (u32(d, 0) !== 0x04034b50 && u32(d, 0) !== 0x06054b50) throw new EpubError('notAZip', '');
    let eocd = -1;
    const stop = Math.max(0, d.length - 22 - 65535);
    for (let i = d.length - 22; i >= stop; i--) if (u32(d, i) === 0x06054b50) { eocd = i; break; }
    if (eocd < 0) throw new EpubError('truncated', '');
    const total = u16(d, eocd + 10), cdSize = u32(d, eocd + 12), cdOff = u32(d, eocd + 16);
    if (total === null || cdSize === null || cdOff === null) throw new EpubError('truncated', '');
    if (total === 0xffff || cdOff === 0xffffffff || cdSize === 0xffffffff) throw new EpubError('unsupported', 'ZIP64');
    if (total > MAX_ENTRIES) throw new EpubError('tooLarge', `${total} files inside`);
    if (cdOff + cdSize > d.length) throw new EpubError('truncated', '');
    const entries: ZipEntry[] = [];
    let p = cdOff, totalDeclared = 0;
    for (let i = 0; i < total; i++) {
      if (u32(d, p) !== 0x02014b50) throw new EpubError('truncated', '');
      const flags = u16(d, p + 8), method = u16(d, p + 10), crc = u32(d, p + 16);
      const cs = u32(d, p + 20), us = u32(d, p + 24), nl = u16(d, p + 28), el = u16(d, p + 30), cl = u16(d, p + 32), lo = u32(d, p + 42);
      if (flags === null || method === null || crc === null || cs === null || us === null || nl === null || el === null || cl === null || lo === null || p + 46 + nl > d.length) throw new EpubError('truncated', '');
      const name = enc.decode(d.subarray(p + 46, p + 46 + nl)).replaceAll('\\', '/');
      totalDeclared += us;
      if (totalDeclared > MAX_TOTAL_BYTES) throw new EpubError('tooLarge', 'it has too much uncompressed data');
      entries.push({ name, method, flags, crc, compressedSize: cs, size: us, localOffset: lo });
      p += 46 + nl + el + cl;
    }
    return { zip: new Zip(d, entries), entries };
  }
  find(path: string): ZipEntry | undefined { return this.map.get(path) ?? this.lower.get(path.toLowerCase()); }
  async read(e: ZipEntry): Promise<Uint8Array> {
    if ((e.flags & 1) !== 0) throw new EpubError('unsupported', 'an encrypted file');
    if (e.size > MAX_ENTRY_BYTES) throw new EpubError('tooLarge', `${e.name} is ${e.size} bytes`);
    const d = this.d;
    const sig = u32(d, e.localOffset);
    if (sig === null || sig !== 0x04034b50) throw new EpubError('truncated', '');
    const nl = u16(d, e.localOffset + 26), el = u16(d, e.localOffset + 28);
    if (nl === null || el === null) throw new EpubError('truncated', '');
    const start = e.localOffset + 30 + nl + el;
    if (start < 0 || start + e.compressedSize > d.length) throw new EpubError('truncated', '');
    const raw = d.subarray(start, start + e.compressedSize);
    let out: Uint8Array;
    if (e.method === 0) out = raw.slice();
    else if (e.method === 8) out = e.size === 0 ? new Uint8Array() : await inflateRaw(raw, e.size);
    else throw new EpubError('unsupported', `compression method ${e.method}`);
    if (out.length !== e.size) throw new EpubError('corrupt', `${e.name} has the wrong size`);
    if (crc32(out) !== e.crc) throw new EpubError('corrupt', `${e.name} failed its checksum`);
    return out;
  }
}

// ---------------------------------------------------------------- small XML helpers

const ENTITIES: Record<string, string> = {
  amp: '&', lt: '<', gt: '>', quot: '"', apos: "'", nbsp: ' ', mdash: '—', ndash: '–', hellip: '…', lsquo: '‘', rsquo: '’', ldquo: '“',
  rdquo: '”', copy: '©', reg: '®', trade: '™', eacute: 'é', egrave: 'è', agrave: 'à', aacute: 'á', ccedil: 'ç', ouml: 'ö', uuml: 'ü',
  auml: 'ä', ntilde: 'ñ', times: '×', middot: '·', bull: '•', deg: '°', laquo: '«', raquo: '»', shy: '­', thinsp: ' ', ensp: ' ',
  emsp: ' ', euro: '€', pound: '£', para: '¶', sect: '§', dagger: '†', zwj: '', zwnj: '', lrm: '', rlm: '',
};
function decodeEntities(s: string): string {
  if (!s.includes('&')) return s;
  return s.replace(/&(#x[0-9a-fA-F]+|#\d+|[A-Za-z][A-Za-z0-9]+);/g, (whole, ref: string) => {
    if (ref[0] === '#') {
      const n = ref[1] === 'x' || ref[1] === 'X' ? parseInt(ref.slice(2), 16) : parseInt(ref.slice(1), 10);
      if (!Number.isFinite(n) || n <= 0 || n > 0x10ffff) return '';
      try { return String.fromCodePoint(n); } catch { return ''; }
    }
    return ENTITIES[ref] ?? ENTITIES[ref.toLowerCase()] ?? '';
  });
}
const localName = (n: string): string => (n.includes(':') ? n.slice(n.lastIndexOf(':') + 1) : n).toLowerCase();
function attr(tag: string, name: string): string {
  const re = new RegExp(`(?:^|\\s)(?:[A-Za-z0-9_-]+:)?${name}\\s*=\\s*(?:"([^"]*)"|'([^']*)'|([^\\s>]+))`, 'i');
  const m = re.exec(tag);
  return m ? decodeEntities(m[1] ?? m[2] ?? m[3] ?? '') : '';
}
function cleanMarkup(s: string, tags: string[]): string {
  let t = s.replace(/<!--[\s\S]*?-->/g, '');
  for (const tag of tags) {
    const re = new RegExp(`<${tag}\\b[^>]*>[\\s\\S]*?<\\/${tag}\\s*>|<${tag}\\b[^>]*\\/>`, 'gi');
    t = t.replace(re, '');
    // an unclosed script/style never runs or leaks its body as text
    const open = new RegExp(`<${tag}\\b`, 'i').exec(t);
    if (open) t = t.slice(0, open.index);
  }
  return t;
}
function xmlText(s: string): string { return decodeEntities(cleanMarkup(s, ['script', 'style', 'svg', 'math']).replace(/<[^>]*>/g, ' ')).replace(/\s+/g, ' ').trim(); }
function elementText(xml: string, names: string[]): string {
  for (const name of names) {
    const m = new RegExp(`<(?:[A-Za-z0-9_-]+:)?${name}\\b[^>]*>([\\s\\S]*?)<\\/(?:[A-Za-z0-9_-]+:)?${name}\\s*>`, 'i').exec(xml);
    const t = m ? xmlText(m[1]) : '';
    if (t !== '') return t;
  }
  return '';
}

type Tag = { end: boolean; name: string; full: string; self: boolean };

/** Tokenise into start/end tags and text, with script/style/svg/math already removed. */
function tokens(src: string): (Tag | { text: string })[] {
  const out: (Tag | { text: string })[] = [];
  const s = cleanMarkup(src.replace(/<\?[\s\S]*?\?>/g, '').replace(/<!DOCTYPE[^>]*>/gi, ''), ['script', 'style', 'svg', 'math']);
  const re = /<[^>]*>|[^<]+/g;
  let m: RegExpExecArray | null;
  while ((m = re.exec(s))) {
    const t = m[0];
    if (t[0] !== '<') { out.push({ text: decodeEntities(t) }); continue; }
    if (t.startsWith('</')) {
      const name = localName(t.slice(2).replace(/>$/, '').trim().split(/\s/, 1)[0] ?? '');
      if (name !== '') out.push({ end: true, name, full: t, self: false });
    } else if (t.startsWith('<!') || t.startsWith('<?')) {
      // comment or declaration: already stripped comments; skip
    } else {
      const body = t.slice(1, t.endsWith('/>') ? -2 : -1).trim();
      const name = localName((body.split(/\s/, 1)[0] ?? ''));
      if (name !== '') out.push({ end: false, name, full: t, self: t.endsWith('/>') });
    }
  }
  return out;
}

// ---------------------------------------------------------------- package, TOC, XHTML

function parseContainer(xml: string): string {
  const re = /<([A-Za-z0-9_-]+:)?rootfile\b[^>]*>/gi;
  let m: RegExpExecArray | null;
  while ((m = re.exec(xml))) { const p = attr(m[0], 'full-path'); if (p !== '') return p; }
  return '';
}

type OpfItem = { href: string; mediaType: string; properties: string };
type Opf = { items: Map<string, OpfItem>; spine: { idref: string; linear: boolean }[]; title: string; author: string; language: string };

function parseOpf(xml: string): Opf {
  const items = new Map<string, OpfItem>();
  const spine: { idref: string; linear: boolean }[] = [];
  const re = /<(?:[A-Za-z0-9_-]+:)?(item|itemref)\b[^>]*>/gi;
  let m: RegExpExecArray | null;
  while ((m = re.exec(xml))) {
    const kind = m[1].toLowerCase(), full = m[0];
    if (kind === 'item') {
      const id = attr(full, 'id'), href = attr(full, 'href');
      if (id !== '' && href !== '') items.set(id, { href, mediaType: attr(full, 'media-type'), properties: attr(full, 'properties') });
    } else {
      const idref = attr(full, 'idref');
      if (idref !== '') spine.push({ idref, linear: attr(full, 'linear').toLowerCase() !== 'no' });
    }
  }
  return { items, spine, title: elementText(xml, ['title']), author: elementText(xml, ['creator']), language: elementText(xml, ['language']) };
}

function parseXhtml(src: string, chapterPath: string, zip: Zip): { title: string; blocks: EpubBlock[]; images: string[] } {
  const toks = tokens(src);
  const hasBody = toks.some((t) => 'name' in t && !t.end && t.name === 'body');
  let inBody = !hasBody, inTitle = false, inPre = false, quote = 0;
  let title = '', cur = '';
  const lists: { ordered: boolean; n: number }[] = [];
  const blocks: EpubBlock[] = [];
  const images: string[] = [];
  let kind: EpubBlock['kind'] | null = null, level = 0, marker = '';
  let cellStart = true;
  const flush = (): void => {
    const text = inPre ? cur.replace(/^\n+|\n+$/g, '') : cur.replace(/\s+/g, ' ').trim();
    cur = '';
    const k = kind ?? (quote > 0 ? 'quote' : 'paragraph'), l = level, mk = marker;
    kind = null; level = 0; marker = '';
    if (text === '' || (!inPre && /^[*`_\s]+$/.test(text))) return;
    blocks.push({ kind: k, level: l, text, marker: mk, image: '' });
  };
  const addImage = (full: string): void => {
    const srcAttr = attr(full, 'src'), alt = attr(full, 'alt').replace(/\s+/g, ' ').trim();
    const path = resolveArchivePath(chapterPath, srcAttr);
    const entry = path ? zip.find(path) : undefined;
    if (path && entry && /\.(png|jpe?g|gif|webp)$/i.test(entry.name)) {
      flush();
      blocks.push({ kind: 'image', level: 0, text: alt, marker: '', image: entry.name });
      images.push(entry.name);
    } else {
      cur += (cur !== '' && !cur.endsWith(' ') ? ' ' : '') + (alt === '' ? '[image]' : `[image: ${alt}]`);
    }
  };
  for (const t of toks) {
    if ('text' in t) {
      if (inTitle) { title += t.text; continue; }
      if (!inBody) continue;
      if (inPre) { cur += t.text; continue; }
      let out = '';
      let lastSpace = cur === '' || /[ \n]$/.test(cur);
      for (const ch of t.text) {
        if (/\s/.test(ch)) { if (!lastSpace) { out += ' '; lastSpace = true; } }
        else { out += ch; lastSpace = false; }
      }
      cur += out;
      continue;
    }
    if (t.end) {
      const n = t.name;
      if (n === 'title') { inTitle = false; continue; }
      if (!inBody) continue;
      if (n === 'h1' || n === 'h2' || n === 'h3' || n === 'h4' || n === 'h5' || n === 'h6' || n === 'p' || n === 'li' || n === 'tr' || n === 'div' || n === 'section' || n === 'article' || n === 'aside' || n === 'figure' || n === 'figcaption' || n === 'dd' || n === 'dt' || n === 'table' || n === 'nav' || n === 'header' || n === 'footer') flush();
      else if (n === 'pre') { flush(); inPre = false; }
      else if (n === 'blockquote') { flush(); quote = Math.max(0, quote - 1); }
      else if (n === 'ul' || n === 'ol') { flush(); lists.pop(); }
      else if (n === 'body') flush();
      continue;
    }
    const n = t.name, full = t.full;
    if (n === 'title') { inTitle = true; continue; }
    if (n === 'body') { inBody = true; continue; }
    if (!inBody) continue;
    if (n === 'h1' || n === 'h2' || n === 'h3' || n === 'h4' || n === 'h5' || n === 'h6') { flush(); kind = 'heading'; level = Number(n.slice(1)); }
    else if (n === 'p') { flush(); kind = quote > 0 ? 'quote' : 'paragraph'; }
    else if (n === 'blockquote') { flush(); quote += 1; }
    else if (n === 'ul' || n === 'ol') { flush(); lists.push({ ordered: n === 'ol', n: 0 }); }
    else if (n === 'li') {
      flush(); kind = 'item';
      const l = lists.pop();
      if (l) { l.n += 1; lists.push(l); marker = l.ordered ? `${l.n}. ` : '• '; }
      else marker = '• ';
    } else if (n === 'pre') { flush(); kind = 'code'; inPre = true; }
    else if (n === 'hr') { flush(); blocks.push({ kind: 'rule', level: 0, text: '· · ·', marker: '', image: '' }); }
    else if (n === 'br') cur += '\n';
    else if (n === 'img') addImage(full);
    else if (n === 'tr') { flush(); cellStart = true; }
    else if (n === 'td' || n === 'th') { if (!cellStart) cur += ' | '; cellStart = false; }
    else if (n === 'div' || n === 'section' || n === 'article' || n === 'aside' || n === 'figure' || n === 'figcaption' || n === 'dd' || n === 'dt' || n === 'table' || n === 'nav' || n === 'header' || n === 'footer') flush();
  }
  flush();
  return { title: title.replace(/\s+/g, ' ').trim(), blocks, images };
}

function parseToc(src: string, basePath: string): Map<string, string> {
  const titles = new Map<string, string>();
  const toks = tokens(src);
  let inNav = false, navDone = false, anchorHref = '', anchorText = '', inLabel = false, labelText = '', pendingLabel = '';
  const add = (href: string, title: string): void => {
    const t = title.replace(/\s+/g, ' ').trim();
    const path = resolveArchivePath(basePath, href);
    if (!path || t === '') return;
    if (!titles.has(path)) titles.set(path, t);
  };
  for (const t of toks) {
    if ('text' in t) {
      if (anchorHref !== '') anchorText += t.text;
      if (inLabel) labelText += t.text;
      continue;
    }
    const n = t.name;
    if (t.end) {
      if (n === 'nav' && inNav) { inNav = false; navDone = true; }
      else if (n === 'a' && anchorHref !== '') { add(anchorHref, anchorText); anchorHref = ''; anchorText = ''; }
      else if (n === 'navlabel') { inLabel = false; pendingLabel = labelText; }
      continue;
    }
    if (n === 'nav') {
      const type = (attr(t.full, 'type') || attr(t.full, 'epub:type')).toLowerCase();
      if (!navDone && (type === '' || type.split(/\s+/).includes('toc'))) inNav = true;
    } else if (n === 'a' && inNav) { anchorHref = attr(t.full, 'href'); anchorText = ''; }
    else if (n === 'navlabel') { inLabel = true; labelText = ''; }
    else if (n === 'content') { const src = attr(t.full, 'src'); if (src !== '') add(src, pendingLabel); }
  }
  return titles;
}

function isProtected(xml: string): boolean {
  const algorithms: string[] = [];
  const re = /<(?:[A-Za-z0-9_-]+:)?EncryptionMethod\b[^>]*>/gi;
  let m: RegExpExecArray | null;
  while ((m = re.exec(xml))) { const a = attr(m[0], 'Algorithm') || attr(m[0], 'algorithm'); if (a !== '') algorithms.push(a); }
  const fonts = new Set(['http://www.idpf.org/2008/embedding', 'http://ns.adobe.com/pdf/enc#RC']);
  if (algorithms.length === 0) return /EncryptedData/i.test(xml);
  return algorithms.some((a) => !fonts.has(a));
}

function imageMime(data: Uint8Array): { mime: string; ext: string } | null {
  if (data.length >= 8 && data[0] === 0x89 && data[1] === 0x50 && data[2] === 0x4e && data[3] === 0x47) return { mime: 'image/png', ext: 'png' };
  if (data.length >= 3 && data[0] === 0xff && data[1] === 0xd8 && data[2] === 0xff) return { mime: 'image/jpeg', ext: 'jpg' };
  if (data.length >= 6 && data[0] === 0x47 && data[1] === 0x49 && data[2] === 0x46 && data[3] === 0x38) return { mime: 'image/gif', ext: 'gif' };
  if (data.length >= 12 && data[0] === 0x52 && data[1] === 0x49 && data[2] === 0x46 && data[3] === 0x46 && data[8] === 0x57 && data[9] === 0x45 && data[10] === 0x42 && data[11] === 0x50) return { mime: 'image/webp', ext: 'webp' };
  return null;
}

export async function parseEpub(data: Uint8Array, tick?: () => Promise<void>): Promise<EpubBook> {
  if (data.length < 22) throw new EpubError('notAZip', '');
  const { zip } = await Zip.parse(data);
  const find = (p: string): ZipEntry | undefined => zip.find(p);
  const readXml = async (p: string, missing: string): Promise<string> => {
    const e = find(p);
    if (!e) throw new EpubError('missing', missing);
    return enc.decode(await zip.read(e));
  };
  const encEntry = find('META-INF/encryption.xml');
  if (encEntry) {
    const raw = enc.decode(await zip.read(encEntry));
    if (isProtected(raw)) throw new EpubError('protected', '');
  }
  const container = await readXml('META-INF/container.xml', 'META-INF/container.xml');
  const rootfile = parseContainer(container);
  if (rootfile === '') throw new EpubError('missing', 'the package file');
  const opfPath = resolveArchivePath('', rootfile);
  if (opfPath === null) throw new EpubError('corrupt', 'the package path');
  const opf = parseOpf(await readXml(opfPath, 'the package file'));
  const opfDir = opfPath.split('/').slice(0, -1).join('/');

  // TOC titles from the EPUB 3 nav document or EPUB 2 NCX.
  const toc = new Map<string, string>();
  for (const item of opf.items.values()) {
    const props = item.properties.split(/\s+/);
    if (!props.includes('nav') && !item.mediaType.toLowerCase().includes('ncx')) continue;
    const path = resolveArchivePath(opfDir === '' ? 'x' : opfDir + '/x', item.href);
    if (!path) continue;
    const e = find(path);
    if (!e) continue;
    let raw: string;
    try { raw = enc.decode(await zip.read(e)); } catch { continue; }
    const found = parseToc(raw, path);
    for (const [k, v] of found) if (!toc.has(k)) toc.set(k, v);
  }

  const readable = opf.spine.filter((r) => {
    if (!r.linear) return false;
    const item = opf.items.get(r.idref);
    if (!item) return false;
    if (item.properties.split(/\s+/).includes('nav')) return false;
    const t = item.mediaType.toLowerCase();
    return t === '' || t.includes('html') || t.includes('xml');
  });
  if (readable.length === 0) throw new EpubError('missing', 'the reading order');

  const chapters: EpubChapter[] = [];
  const warnings: string[] = [];
  const usedImages: string[] = [];
  const seenImages = new Set<string>();
  for (const ref of readable.slice(0, MAX_CHAPTERS)) {
    const item = opf.items.get(ref.idref)!;
    const path = resolveArchivePath(opfDir === '' ? 'x' : opfDir + '/x', item.href);
    if (!path) { warnings.push('bad chapter path'); continue; }
    const e = find(path);
    if (!e) { warnings.push(`missing ${path}`); continue; }
    let raw: string;
    try { raw = enc.decode(await zip.read(e)); } catch (err) { warnings.push(`could not read ${path}`); if (err instanceof EpubError && (err.kind === 'tooLarge' || err.kind === 'corrupt')) throw err; continue; }
    const parsed = parseXhtml(raw, path, zip);
    if (parsed.blocks.length === 0) continue;
    const headTitle = parsed.blocks.find((b) => b.kind === 'heading')?.text ?? '';
    let title = toc.get(path) ?? (headTitle || parsed.title || `Chapter ${chapters.length + 1}`);
    title = title.replace(/[\\*`]/g, '').trim() || `Chapter ${chapters.length + 1}`;
    for (const img of parsed.images) if (!seenImages.has(img)) { seenImages.add(img); usedImages.push(img); }
    chapters.push({ id: ref.idref, href: path, title, blocks: parsed.blocks });
    if (tick) await tick();
  }

  const images: Record<string, EpubImage> = {};
  if (usedImages.length > MAX_IMAGES) throw new EpubError('tooLarge', `it has more than ${MAX_IMAGES} pictures`);
  let imageBytes = 0;
  for (const path of usedImages) {
    const e = find(path);
    if (!e) continue;
    if (e.size > MAX_ENTRY_BYTES) throw new EpubError('tooLarge', `the picture ${path} is too big`);
    imageBytes += e.size;
    if (imageBytes > MAX_IMAGE_BYTES) throw new EpubError('tooLarge', 'its pictures are too large');
    const bytes = await zip.read(e);
    const mime = imageMime(bytes);
    if (!mime) continue;
    images[path] = { bytes, mime: mime.mime, ext: mime.ext };
  }
  // A picture whose bytes were missing or refused falls back to its alt text.
  for (const chapter of chapters) {
    for (const b of chapter.blocks) if (b.kind === 'image' && !images[b.image]) { b.kind = 'paragraph'; b.text = b.text === '' ? '[image]' : `[image: ${b.text}]`; b.image = ''; }
  }
  return { title: opf.title, author: opf.author, language: opf.language, chapters, images, warnings };
}
