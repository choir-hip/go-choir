// EPUB archive reader, shared by Imported documents and Files (no native code, no DOM, no network).
// An EPUB is an untrusted ZIP: the central directory is read with bounds checks, only stored/deflated entries are opened,
// declared sizes and CRCs are checked, encryption is refused (font obfuscation excepted), paths never escape the archive,
// no script/style/SVG/MathML or remote resource is read, XML scanning is linear (indexOf, no lazy backtracking regexes),
// repeated spine entries are skipped, total XML bytes and blocks are capped, and only referenced raster images are inflated.
// Failure list: epub.test.ts (E1 to E11). The messages a person sees are plain sentences from EpubError.message.
export const MAX_ENTRIES = 5000;
export const MAX_ENTRY_BYTES = 32_000_000;
export const MAX_TOTAL_BYTES = 128_000_000;
export const MAX_CONTAINER_BYTES = 256_000;
export const MAX_META_BYTES = 2_000_000;
export const MAX_XML_BYTES = 24_000_000;
export const MAX_BLOCKS = 50_000;
export const MAX_CHAPTERS = 400;
export const MAX_IMAGES = 300;
export const MAX_IMAGE_BYTES = 48_000_000;
export const MAX_PATH_BYTES = 1024;
export const MAX_TAGS = 1_500_000;
export const MAX_IMG_TAGS = 20_000;
const MAX_ATTR_CHARS = 1024;
const MAX_META_CHARS = 8192;
const MAX_NAV_LABEL_CHARS = 1024;
const MAX_TOC_ENTRIES = MAX_ENTRIES;
const MAX_WARNINGS = 100;
type ParseBudget = { tags: number; imgTags: number };

export type EpubBlock = { kind: 'heading' | 'paragraph' | 'quote' | 'item' | 'code' | 'rule' | 'image'; level: number; text: string; marker: string; image: string };
export type EpubChapter = { id: string; href: string; title: string; blocks: EpubBlock[] };
export type EpubImage = { bytes: Uint8Array; mime: string; ext: string };
export type EpubBook = { title: string; author: string; language: string; chapters: EpubChapter[]; images: Record<string, EpubImage>; warnings: string[] };

export type EpubErrorKind = 'notAZip' | 'truncated' | 'unsupported' | 'tooLarge' | 'corrupt' | 'missing' | 'protected';
export class EpubError extends Error {
  constructor(public kind: EpubErrorKind, public detail: string) {
    const messages = new Map(Object.entries({
      notAZip: 'This file is not a readable e-book (it is not a ZIP).',
      truncated: 'This e-book file is cut short or damaged.',
      unsupported: `This e-book uses something that cannot be read here yet: ${detail}.`,
      tooLarge: `This e-book is too large to open: ${detail}.`,
      corrupt: `This e-book is damaged: ${detail}.`,
      missing: `This e-book is incomplete: ${detail} is missing.`,
      protected: 'This book is protected and cannot be opened.',
    } satisfies Record<EpubErrorKind, string>));
    super(messages.get(kind));
    this.name = 'EpubError';
  }
}

const enc = new TextDecoder('utf-8');
const u16 = (d: Uint8Array, o: number): number | null => (o >= 0 && o + 2 <= d.length ? d[+o] | (d[+(o + 1)] << 8) : null);
const u32 = (d: Uint8Array, o: number): number | null => (o >= 0 && o + 4 <= d.length ? (d[+o] | (d[+(o + 1)] << 8) | (d[+(o + 2)] << 16) | (d[+(o + 3)] << 24)) >>> 0 : null);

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

/** Safe archive path: bounded length, no backslash, no leading /, no empty/. segments, and no ".." escaping the root. */
function safeName(name: string): boolean {
  if (name === '' || name.length > MAX_PATH_BYTES || name.startsWith('/') || name.includes('\0') || name.includes('\\')) return false;
  const parts = name.split('/');
  if (parts.some((p) => p === '..' || p === '.')) return false;
  return true;
}
function baseDirPartsOf(base: string): string[] | null {
  if (base.length > MAX_PATH_BYTES) return null;
  return base.split('/').slice(0, -1).filter((p) => p !== '');
}
function resolveFromBase(baseDirParts: string[], href: string): string | null {
  if (href.length > MAX_PATH_BYTES) return null;
  let h = String(href ?? '').trim();
  if (h === '') return null;
  h = h.split('#', 1)[0].split('?', 1)[0];
  if (h === '' || h.includes('\0') || h.includes('\\') || /^[A-Za-z][A-Za-z0-9+.-]*:/.test(h)) return null;
  try { h = decodeURIComponent(h); } catch { return null; }
  if (h.includes('\0') || h.includes('\\')) return null;
  const out = h.startsWith('/') ? [] : baseDirParts.slice();
  for (const p of h.split('/')) {
    if (p === '' || p === '.') continue;
    if (p === '..') { if (out.length === 0) return null; out.pop(); continue; }
    out.push(p);
  }
  if (out.length === 0) return null;
  const joined = out.join('/');
  return joined.length > MAX_PATH_BYTES ? null : joined;
}
/** Resolve an href relative to a base archive path, refusing escapes, schemes (http:, data:, …), oversized paths, and traversal above the root. */
export function resolveArchivePath(base: string, href: string): string | null {
  if (base.length > MAX_PATH_BYTES || href.length > MAX_PATH_BYTES) return null;
  const parts = baseDirPartsOf(base);
  return parts ? resolveFromBase(parts, href) : null;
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
    const seenOffsets = new Set<number>();
    let p = cdOff, totalDeclared = 0;
    for (let i = 0; i < total; i++) {
      if (u32(d, p) !== 0x02014b50) throw new EpubError('truncated', '');
      const flags = u16(d, p + 8), method = u16(d, p + 10), crc = u32(d, p + 16);
      const cs = u32(d, p + 20), us = u32(d, p + 24), nl = u16(d, p + 28), el = u16(d, p + 30), cl = u16(d, p + 32), lo = u32(d, p + 42);
      if (flags === null || method === null || crc === null || cs === null || us === null || nl === null || el === null || cl === null || lo === null || p + 46 + nl > d.length) throw new EpubError('truncated', '');
      if (seenOffsets.has(lo)) throw new EpubError('corrupt', 'overlapping archive entries');
      seenOffsets.add(lo);
      const name = nl > MAX_PATH_BYTES ? '' : enc.decode(d.subarray(p + 46, p + 46 + nl)).replaceAll('\\', '/');
      totalDeclared += us;
      if (totalDeclared > MAX_TOTAL_BYTES) throw new EpubError('tooLarge', 'it has too much uncompressed data');
      entries.push({ name, method, flags, crc, compressedSize: cs, size: us, localOffset: lo });
      p += 46 + nl + el + cl;
    }
    return { zip: new Zip(d, entries), entries };
  }
  find(path: string): ZipEntry | undefined { if (path.length > MAX_PATH_BYTES) return undefined; return this.map.get(path) ?? this.lower.get(path.toLowerCase()); }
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

// ---------------------------------------------------------------- linear XML scanner (O(N), zero lazy regexes)

const ENTITIES = new Map(Object.entries({
  amp: '&', lt: '<', gt: '>', quot: '"', apos: "'", nbsp: ' ', mdash: '—', ndash: '–', hellip: '…', lsquo: '‘', rsquo: '’', ldquo: '“',
  rdquo: '”', copy: '©', reg: '®', trade: '™', eacute: 'é', egrave: 'è', agrave: 'à', aacute: 'á', ccedil: 'ç', ouml: 'ö', uuml: 'ü',
  auml: 'ä', ntilde: 'ñ', times: '×', middot: '·', bull: '•', deg: '°', laquo: '«', raquo: '»', shy: '­', thinsp: ' ', ensp: ' ',
  emsp: ' ', euro: '€', pound: '£', para: '¶', sect: '§', dagger: '†', zwj: '', zwnj: '', lrm: '', rlm: '',
} satisfies Record<string, string>));
function decodeEntities(s: string): string {
  if (!s.includes('&')) return s;
  return s.replace(/&(#x[0-9a-fA-F]+|#\d+|[A-Za-z][A-Za-z0-9]+);/g, (_whole, ref: string) => {
    if (ref[0] === '#') {
      const n = ref[1] === 'x' || ref[1] === 'X' ? parseInt(ref.slice(2), 16) : parseInt(ref.slice(1), 10);
      if (!Number.isFinite(n) || n <= 0 || n > 0x10ffff) return '';
      try { return String.fromCodePoint(n); } catch { return ''; }
    }
    return ENTITIES.get(ref) ?? ENTITIES.get(ref.toLowerCase()) ?? '';
  });
}
const localName = (n: string): string => (n.includes(':') ? n.slice(n.lastIndexOf(':') + 1) : n).toLowerCase();
const isWs = (c: number): boolean => c === 32 || c === 9 || c === 10 || c === 13 || c === 12;
const isNameStart = (c: number): boolean => (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || c === 95 || c === 58;

/** Linear, zero-copy-for-non-matching bounded attribute scan over a single opening tag string. Matches `name` (any prefix) or an explicit `prefix:name`. */
function attr(tag: string, name: string, maxLen = MAX_ATTR_CHARS, rejectOverMax = false): string {
  const wanted = name.toLowerCase();
  const hasPrefix = wanted.includes(':');
  const len = tag.length;
  let i = 1;
  while (i < len && !isWs(tag.charCodeAt(i)) && tag[+i] !== '>' && tag[+i] !== '/') i++;
  while (i < len) {
    while (i < len && (isWs(tag.charCodeAt(i)) || tag[+i] === '/' || tag[+i] === '>')) i++;
    if (i >= len) break;
    const ns = i;
    while (i < len && !isWs(tag.charCodeAt(i)) && tag[+i] !== '=' && tag[+i] !== '>' && tag[+i] !== '/') i++;
    const ne = i;
    if (ne === ns) { i++; continue; }
    const rawName = tag.slice(ns, ne);
    while (i < len && isWs(tag.charCodeAt(i))) i++;
    if (i >= len || tag[+i] !== '=') continue;
    i++;
    while (i < len && isWs(tag.charCodeAt(i))) i++;
    let valStart = i;
    let valEnd = i;
    if (i < len && (tag[+i] === '"' || tag[+i] === "'")) {
      const q = tag[i++];
      valStart = i;
      const close = tag.indexOf(q, i);
      if (close < 0) { valEnd = len; i = len; }
      else { valEnd = close; i = close + 1; }
    } else {
      valStart = i;
      while (i < len && !isWs(tag.charCodeAt(i)) && tag[+i] !== '>') i++;
      valEnd = i;
    }
    const matched = hasPrefix ? rawName.toLowerCase() === wanted : localName(rawName) === wanted;
    if (matched) {
      const vlen = valEnd - valStart;
      if (rejectOverMax && vlen > maxLen) return '';
      return decodeEntities(tag.slice(valStart, valStart + Math.min(vlen, maxLen)));
    }
  }
  return '';
}

const SKIP_TAGS = new Set(['script', 'style', 'svg', 'math']);
const RAW_SKIP_TAGS = new Set(['script', 'style']);

/** Advance past the matching closing tag of a raw-text element (`script` or `style`), ignoring quotes/comments inside it. */
function findRawClose(src: string, from: number, targetLocal: string): number {
  const len = src.length;
  let p = src.indexOf('</', from);
  while (p >= 0) {
    let q = p + 2;
    while (q < len && isWs(src.charCodeAt(q))) q++;
    const ns = q;
    while (q < len && !isWs(src.charCodeAt(q)) && src[+q] !== '>' && src[+q] !== '/' && src[+q] !== '<') q++;
    if (q > ns && localName(src.slice(ns, q)) === targetLocal) {
      while (q < len && isWs(src.charCodeAt(q))) q++;
      if (q < len && src[+q] === '>') return q + 1;
    }
    p = src.indexOf('</', src[+q] === '<' ? q : (q > p ? q : p + 2));
  }
  return -1;
}

type Tag = { end: boolean; name: string; full: string; self: boolean };

const trimNewlines = (s: string): string => {
  let a = 0;
  let b = s.length;
  while (a < b && s.charCodeAt(a) === 10) a++;
  while (b > a && s.charCodeAt(b - 1) === 10) b--;
  return a === 0 && b === s.length ? s : s.slice(a, b);
};

/** Tokenise XML/XHTML in O(N) using indexOf scans, dropping comments, declarations, PIs, and script/style/svg/math subtrees (including prefixed and nested ones). */
function scanTokens(src: string, budget?: ParseBudget): (Tag | { text: string })[] {
  const out: (Tag | { text: string })[] = [];
  const skipStack: string[] = [];
  const skipCounts = new Map<string, number>();
  const hitTag = (): void => {
    if (budget && ++budget.tags > MAX_TAGS) throw new EpubError('tooLarge', 'it has too much markup to open');
  };
  const len = src.length;
  let i = 0;
  while (i < len) {
    const top = skipStack.length > 0 ? skipStack[skipStack.length - 1] : '';
    if (RAW_SKIP_TAGS.has(top)) {
      const end = findRawClose(src, i, top);
      if (end < 0) break;
      skipStack.pop();
      skipCounts.set(top, skipCounts.get(top)! - 1);
      i = end;
      continue;
    }
    const ch = src[+i];
    if (ch !== '<') {
      const next = src.indexOf('<', i);
      const stop = next < 0 ? len : next;
      if (skipStack.length === 0) out.push({ text: decodeEntities(src.slice(i, stop)) });
      i = stop;
      continue;
    }
    if (src.startsWith('<![CDATA[', i)) {
      hitTag();
      const end = src.indexOf(']]>', i + 9);
      const stop = end < 0 ? len : end;
      if (skipStack.length === 0) out.push({ text: src.slice(i + 9, stop) });
      if (end < 0) break;
      i = end + 3;
      continue;
    }
    if (src.startsWith('<!--', i)) {
      hitTag();
      const end = src.indexOf('-->', i + 4);
      if (end < 0) break;
      i = end + 3;
      continue;
    }
    if (src.startsWith('<?', i)) {
      hitTag();
      const end = src.indexOf('?>', i + 2);
      if (end < 0) break;
      i = end + 2;
      continue;
    }
    if (src.startsWith('<!', i)) {
      hitTag();
      let j = i + 2;
      let quote = '';
      let depth = 0;
      while (j < len) {
        const c = src[j++];
        if (quote !== '') {
          if (c === quote) quote = '';
        } else if (c === '"' || c === "'") {
          quote = c;
        } else if (c === '[') {
          depth++;
        } else if (c === ']' && depth > 0) {
          depth--;
        } else if (c === '>' && depth === 0) {
          break;
        }
      }
      i = j;
      continue;
    }
    // Start or end tag: skip quoted strings when locating '>' so title="<script" cannot break parsing.
    const nextChar = i + 1 < len ? src.charCodeAt(i + 1) : 0;
    if (nextChar !== 47 && !isNameStart(nextChar)) {
      hitTag();
      if (skipStack.length === 0) out.push({ text: '<' });
      i++;
      continue;
    }
    hitTag();
    let j = i + 1;
    let quote = '';
    let found = false;
    while (j < len) {
      const c = src[+j];
      if (quote !== '') {
        if (c === quote) quote = '';
      } else if (c === '"' || c === "'") {
        quote = c;
      } else if (c === '>') {
        found = true;
        break;
      }
      j++;
    }
    if (!found) break;
    const full = src.slice(i, j + 1);
    i = j + 1;
    if (full[1] === '/') {
      let ns = 2;
      while (ns < full.length - 1 && isWs(full.charCodeAt(ns))) ns++;
      let ne = ns;
      while (ne < full.length - 1 && !isWs(full.charCodeAt(ne)) && full[ne] !== '>') ne++;
      const name = localName(full.slice(ns, ne));
      if (name === '') continue;
      if (SKIP_TAGS.has(name)) {
        if ((skipCounts.get(name) ?? 0) > 0) {
          while (skipStack.length > 0) {
            const popped = skipStack.pop()!;
            skipCounts.set(popped, skipCounts.get(popped)! - 1);
            if (popped === name) break;
          }
        }
      } else if (skipStack.length === 0) {
        out.push({ end: true, name, full, self: false });
      }
    } else {
      const self = full.endsWith('/>');
      const bodyEnd = self ? full.length - 2 : full.length - 1;
      let ns = 1;
      while (ns < bodyEnd && isWs(full.charCodeAt(ns))) ns++;
      let ne = ns;
      while (ne < bodyEnd && !isWs(full.charCodeAt(ne)) && full[ne] !== '/') ne++;
      const name = localName(full.slice(ns, ne));
      if (name === '') continue;
      if (SKIP_TAGS.has(name)) {
        if (!self) { skipStack.push(name); skipCounts.set(name, (skipCounts.get(name) ?? 0) + 1); }
      } else if (skipStack.length === 0) {
        out.push({ end: false, name, full, self });
      }
    }
  }
  return out;
}

// ---------------------------------------------------------------- package, TOC, XHTML

function parseContainer(xml: string, budget?: ParseBudget): string {
  for (const t of scanTokens(xml, budget)) {
    if ('text' in t || t.end || t.name !== 'rootfile') continue;
    const p = attr(t.full, 'full-path', MAX_PATH_BYTES, true);
    if (p !== '') return p;
  }
  return '';
}

type OpfItem = { href: string; path: string | null; isNav: boolean; isNcx: boolean; isXmlLike: boolean };
type Opf = { items: Map<string, OpfItem>; spine: { idref: string; linear: boolean }[]; title: string; author: string; language: string };

function parseOpf(xml: string, opfPath: string, budget?: ParseBudget): Opf {
  const items = new Map<string, OpfItem>();
  const spine: { idref: string; linear: boolean }[] = [];
  const seenIdrefs = new Set<string>();
  const opfDirParts = baseDirPartsOf(opfPath) ?? [];
  const meta = new Map<string, string>();
  let curMeta = '';
  const metaParts: string[] = [];
  let metaLen = 0;
  for (const t of scanTokens(xml, budget)) {
    if ('text' in t) {
      if (curMeta !== '' && metaLen < MAX_META_CHARS) {
        const slice = t.text.slice(0, MAX_META_CHARS - metaLen);
        metaParts.push(slice);
        metaLen += slice.length;
      }
      continue;
    }
    if (t.end) {
      if (curMeta !== '' && t.name === curMeta) {
        const cleaned = metaParts.join('').replace(/\s+/g, ' ').trim();
        if (cleaned !== '' && !meta.has(curMeta)) meta.set(curMeta, cleaned);
        curMeta = '';
        metaParts.length = 0;
        metaLen = 0;
      }
      continue;
    }
    if (t.name === 'item') {
      const id = attr(t.full, 'id', MAX_PATH_BYTES, true), href = attr(t.full, 'href', MAX_PATH_BYTES, true);
      if (id !== '' && href !== '') {
        const mediaType = attr(t.full, 'media-type', MAX_ATTR_CHARS, false).toLowerCase();
        const properties = attr(t.full, 'properties', MAX_ATTR_CHARS, false);
        const isNav = properties.split(/\s+/).includes('nav');
        const isNcx = mediaType.includes('ncx');
        const isXmlLike = mediaType === '' || mediaType.includes('html') || mediaType.includes('xml');
        const path = resolveFromBase(opfDirParts, href);
        items.set(id, { href, path, isNav, isNcx, isXmlLike });
      }
    } else if (t.name === 'itemref') {
      const idref = attr(t.full, 'idref', MAX_PATH_BYTES, true);
      const linear = attr(t.full, 'linear', 32, false).toLowerCase() !== 'no';
      if (linear && idref !== '' && !seenIdrefs.has(idref)) {
        seenIdrefs.add(idref);
        spine.push({ idref, linear: true });
      }
    } else if (!t.self && (t.name === 'title' || t.name === 'creator' || t.name === 'language')) {
      curMeta = meta.has(t.name) ? '' : t.name;
      metaParts.length = 0;
      metaLen = 0;
    }
  }
  return { items, spine, title: meta.get('title') ?? '', author: meta.get('creator') ?? '', language: meta.get('language') ?? '' };
}

function parseXhtml(src: string, chapterPath: string, zip: Zip, maxBlocks = MAX_BLOCKS, budget?: ParseBudget): { title: string; blocks: EpubBlock[]; images: string[] } {
  const toks = scanTokens(src, budget);
  const baseDirParts = baseDirPartsOf(chapterPath);
  const imgCache = new Map<string, ZipEntry | null>();
  const seenChapterImages = new Set<string>();
  const hasBody = toks.some((t) => 'name' in t && !t.end && t.name === 'body');
  let inBody = !hasBody, inTitle = false, inPre = false, quote = 0;
  const titleParts: string[] = [];
  let titleLen = 0;
  const curParts: string[] = [];
  let tailSpace = true;
  const lists: { ordered: boolean; n: number }[] = [];
  const blocks: EpubBlock[] = [];
  const images: string[] = [];
  let kind: EpubBlock['kind'] | null = null, level = 0, marker = '';
  let cellStart = true;
  const pushBlock = (b: EpubBlock): void => {
    if (blocks.length >= maxBlocks) throw new EpubError('tooLarge', 'it has too many sections to open');
    blocks.push(b);
  };
  const flush = (): void => {
    const cur = curParts.join('');
    curParts.length = 0;
    tailSpace = true;
    const text = inPre ? trimNewlines(cur) : cur.replace(/\s+/g, ' ').trim();
    const k = kind ?? (quote > 0 ? 'quote' : 'paragraph'), l = level, mk = marker;
    kind = null; level = 0; marker = '';
    if (text === '' || (!inPre && /^[*`_\s]+$/.test(text))) return;
    pushBlock({ kind: k, level: l, text, marker: mk, image: '' });
  };
  const addImage = (full: string): void => {
    if (budget && ++budget.imgTags > MAX_IMG_TAGS) throw new EpubError('tooLarge', 'it has too many picture tags to open');
    const srcAttr = attr(full, 'src', MAX_PATH_BYTES, true);
    const alt = attr(full, 'alt', MAX_ATTR_CHARS, false).replace(/\s+/g, ' ').trim();
    let entry: ZipEntry | null = null;
    if (srcAttr !== '' && baseDirParts) {
      if (imgCache.has(srcAttr)) {
        entry = imgCache.get(srcAttr)!;
      } else {
        const path = resolveFromBase(baseDirParts, srcAttr);
        entry = path ? (zip.find(path) ?? null) : null;
        if (imgCache.size < 10_000) imgCache.set(srcAttr, entry);
      }
    }
    if (entry && /\.(png|jpe?g|gif|webp)$/i.test(entry.name)) {
      flush();
      pushBlock({ kind: 'image', level: 0, text: alt, marker: '', image: entry.name });
      if (!seenChapterImages.has(entry.name)) {
        seenChapterImages.add(entry.name);
        images.push(entry.name);
      }
    } else {
      if (!tailSpace) curParts.push(' ');
      curParts.push(alt === '' ? '[image]' : `[image: ${alt}]`);
      tailSpace = false;
    }
  };
  for (const t of toks) {
    if ('text' in t) {
      if (inTitle) {
        if (titleLen < MAX_META_CHARS) {
          const slice = t.text.slice(0, MAX_META_CHARS - titleLen);
          titleParts.push(slice);
          titleLen += slice.length;
        }
        continue;
      }
      if (!inBody) continue;
      if (inPre) {
        if (t.text.length > 0) {
          curParts.push(t.text);
          const last = t.text.charCodeAt(t.text.length - 1);
          tailSpace = last === 32 || last === 10;
        }
        continue;
      }
      const s = t.text;
      let runStart = -1;
      let out = '';
      for (let k = 0; k < s.length; k++) {
        const c = s.charCodeAt(k);
        const ws = c === 32 || c === 9 || c === 10 || c === 13 || c === 12 || c === 160;
        if (ws) {
          if (runStart >= 0) { out += s.slice(runStart, k); runStart = -1; }
          if (!tailSpace) { out += ' '; tailSpace = true; }
        } else {
          if (runStart < 0) runStart = k;
          tailSpace = false;
        }
      }
      if (runStart >= 0) out += s.slice(runStart);
      if (out.length > 0) curParts.push(out);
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
    else if (n === 'hr') { flush(); pushBlock({ kind: 'rule', level: 0, text: '· · ·', marker: '', image: '' }); }
    else if (n === 'br') { curParts.push('\n'); tailSpace = true; }
    else if (n === 'img') addImage(full);
    else if (n === 'tr') { flush(); cellStart = true; }
    else if (n === 'td' || n === 'th') { if (!cellStart) { curParts.push(' | '); tailSpace = true; } cellStart = false; }
    else if (n === 'div' || n === 'section' || n === 'article' || n === 'aside' || n === 'figure' || n === 'figcaption' || n === 'dd' || n === 'dt' || n === 'table' || n === 'nav' || n === 'header' || n === 'footer') flush();
  }
  flush();
  return { title: titleParts.join('').replace(/\s+/g, ' ').trim(), blocks, images };
}

function parseToc(src: string, basePath: string, budget?: ParseBudget): Map<string, string> {
  const titles = new Map<string, string>();
  const baseDirParts = baseDirPartsOf(basePath);
  if (!baseDirParts) return titles;
  const hrefCache = new Map<string, string | null>();
  const toks = scanTokens(src, budget);
  let inNav = false, navDone = false, anchorHref = '', inLabel = false, pendingLabel = '';
  const anchorParts: string[] = [];
  let anchorLen = 0;
  const labelParts: string[] = [];
  let labelLen = 0;
  const LABEL_BUF_CAP = MAX_NAV_LABEL_CHARS * 4;
  const add = (href: string, title: string, normalized = false): void => {
    if (titles.size >= MAX_TOC_ENTRIES || href === '') return;
    let path: string | null;
    if (hrefCache.has(href)) {
      path = hrefCache.get(href)!;
    } else {
      path = resolveFromBase(baseDirParts, href);
      if (hrefCache.size < MAX_TOC_ENTRIES) hrefCache.set(href, path);
    }
    if (!path || titles.has(path)) return;
    const t = normalized ? title : title.replace(/\s+/g, ' ').trim().slice(0, MAX_NAV_LABEL_CHARS);
    if (t === '') return;
    titles.set(path, t);
  };
  for (const t of toks) {
    if ('text' in t) {
      if (anchorHref !== '' && anchorLen < LABEL_BUF_CAP) {
        const slice = t.text.slice(0, LABEL_BUF_CAP - anchorLen);
        anchorParts.push(slice);
        anchorLen += slice.length;
      }
      if (inLabel && labelLen < LABEL_BUF_CAP) {
        const slice = t.text.slice(0, LABEL_BUF_CAP - labelLen);
        labelParts.push(slice);
        labelLen += slice.length;
      }
      continue;
    }
    const n = t.name;
    if (t.end) {
      if (n === 'nav' && inNav) { inNav = false; navDone = true; }
      else if (n === 'a' && anchorHref !== '') {
        add(anchorHref, anchorParts.join(''));
        anchorHref = '';
        anchorParts.length = 0;
        anchorLen = 0;
      } else if (n === 'navlabel') {
        inLabel = false;
        pendingLabel = labelParts.join('').replace(/\s+/g, ' ').trim().slice(0, MAX_NAV_LABEL_CHARS);
        labelParts.length = 0;
        labelLen = 0;
      }
      continue;
    }
    if (n === 'nav') {
      const type = (attr(t.full, 'type', 64, false) || attr(t.full, 'epub:type', 64, false)).toLowerCase();
      if (!navDone && (type === '' || type.split(/\s+/).includes('toc'))) inNav = true;
    } else if (n === 'a' && inNav) {
      anchorHref = attr(t.full, 'href', MAX_PATH_BYTES, true);
      anchorParts.length = 0;
      anchorLen = 0;
    } else if (n === 'navlabel') {
      inLabel = true;
      labelParts.length = 0;
      labelLen = 0;
    } else if (n === 'content') {
      const src = attr(t.full, 'src', MAX_PATH_BYTES, true);
      if (src !== '' && pendingLabel !== '') add(src, pendingLabel, true);
    }
  }
  return titles;
}

function isProtected(xml: string, budget?: ParseBudget): boolean {
  const algorithms: string[] = [];
  let hasEncryptedData = false;
  for (const t of scanTokens(xml, budget)) {
    if ('text' in t || t.end) continue;
    if (t.name === 'encrypteddata') hasEncryptedData = true;
    if (t.name === 'encryptionmethod') {
      const a = attr(t.full, 'Algorithm', MAX_ATTR_CHARS, false) || attr(t.full, 'algorithm', MAX_ATTR_CHARS, false);
      if (a !== '') algorithms.push(a);
    }
  }
  const fonts = new Set(['http://www.idpf.org/2008/embedding', 'http://ns.adobe.com/pdf/enc#RC']);
  if (algorithms.length === 0) return hasEncryptedData;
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
  const readXml = async (p: string, missing: string, maxBytes: number): Promise<string> => {
    const e = find(p);
    if (!e) throw new EpubError('missing', missing);
    if (e.size > maxBytes) throw new EpubError('tooLarge', `${p} is too big`);
    return enc.decode(await zip.read(e));
  };
  const budget: ParseBudget = { tags: 0, imgTags: 0 };
  const encEntry = find('META-INF/encryption.xml');
  if (encEntry) {
    if (encEntry.size > MAX_CONTAINER_BYTES) throw new EpubError('tooLarge', 'META-INF/encryption.xml is too big');
    const raw = enc.decode(await zip.read(encEntry));
    if (isProtected(raw, budget)) throw new EpubError('protected', '');
  }
  const container = await readXml('META-INF/container.xml', 'META-INF/container.xml', MAX_CONTAINER_BYTES);
  const rootfile = parseContainer(container, budget);
  if (rootfile === '') throw new EpubError('missing', 'the package file');
  const opfPath = resolveArchivePath('', rootfile);
  if (opfPath === null) throw new EpubError('corrupt', 'the package path');
  const opf = parseOpf(await readXml(opfPath, 'the package file', MAX_META_BYTES), opfPath, budget);

  // TOC titles from the EPUB 3 nav document or EPUB 2 NCX.
  const toc = new Map<string, string>();
  const seenToc = new Set<ZipEntry>();
  let totalTocBytes = 0;
  for (const item of opf.items.values()) {
    if (!item.isNav && !item.isNcx) continue;
    const path = item.path;
    if (!path) continue;
    const e = find(path);
    if (!e || seenToc.has(e)) continue;
    seenToc.add(e);
    if (e.size > MAX_META_BYTES) throw new EpubError('tooLarge', `${path} is too big`);
    totalTocBytes += e.size;
    if (totalTocBytes > MAX_META_BYTES) throw new EpubError('tooLarge', 'the table of contents is too big');
    let raw: string;
    try { raw = enc.decode(await zip.read(e)); } catch { continue; }
    const found = parseToc(raw, path, budget);
    for (const [k, v] of found) if (!toc.has(k)) toc.set(k, v);
  }

  const readable = opf.spine.filter((r) => {
    const item = opf.items.get(r.idref);
    return !!item && !item.isNav && item.isXmlLike;
  });
  if (readable.length === 0) throw new EpubError('missing', 'the reading order');

  const chapters: EpubChapter[] = [];
  const warnings: string[] = [];
  const warn = (w: string): void => { if (warnings.length < MAX_WARNINGS) warnings.push(w); };
  const usedImages: string[] = [];
  const seenImages = new Set<string>();
  const seenChapters = new Set<ZipEntry>();
  let totalXmlBytes = 0;
  let totalBlocks = 0;
  let spineSteps = 0;
  for (const ref of readable) {
    if (tick && (++spineSteps % 500 === 0)) await tick();
    if (seenChapters.size >= MAX_CHAPTERS) break;
    const item = opf.items.get(ref.idref)!;
    const path = item.path;
    if (!path) { warn('bad chapter path'); continue; }
    const e = find(path);
    if (!e) { warn(`missing ${path}`); continue; }
    if (seenChapters.has(e)) continue;
    seenChapters.add(e);
    totalXmlBytes += e.size;
    if (totalXmlBytes > MAX_XML_BYTES) throw new EpubError('tooLarge', 'it has too much text to open');
    let raw: string;
    try { raw = enc.decode(await zip.read(e)); } catch (err) { warn(`could not read ${path}`); if (err instanceof EpubError && (err.kind === 'tooLarge' || err.kind === 'corrupt')) throw err; continue; }
    const parsed = parseXhtml(raw, path, zip, MAX_BLOCKS - totalBlocks, budget);
    if (parsed.blocks.length === 0) continue;
    totalBlocks += parsed.blocks.length;
    const headTitle = parsed.blocks.find((b) => b.kind === 'heading')?.text ?? '';
    let title = toc.get(path) ?? (headTitle || parsed.title || `Chapter ${chapters.length + 1}`);
    title = title.replace(/[\\*`]/g, '').trim() || `Chapter ${chapters.length + 1}`;
    for (const img of parsed.images) if (!seenImages.has(img)) { seenImages.add(img); usedImages.push(img); }
    chapters.push({ id: ref.idref, href: path, title, blocks: parsed.blocks });
    if (tick) await tick();
  }

  const images = new Map<string, EpubImage>();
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
    images.set(path, { bytes, mime: mime.mime, ext: mime.ext });
  }
  // A picture whose bytes were missing or refused falls back to its alt text.
  for (const chapter of chapters) {
    for (const b of chapter.blocks) if (b.kind === 'image' && !images.has(b.image)) { b.kind = 'paragraph'; b.text = b.text === '' ? '[image]' : `[image: ${b.text}]`; b.image = ''; }
  }
  return { title: opf.title, author: opf.author, language: opf.language, chapters, images: Object.fromEntries(images), warnings };
}

// The original-file reader shares these bounded archive and token primitives.
export {Zip, scanTokens, attr, imageMime}
