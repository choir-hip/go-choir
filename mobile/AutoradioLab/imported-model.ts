// The imported documents' pure half: documents, slides, web pages, Markdown, plain text and pasted text the person imports to read and hear. An imported document is a FILE ON THE
// PERSON'S COMPUTER (in the folder FOLDER, put there through the Files client, files.ts); the phone reads small text directly (fileBytes) and the computer reads rich formats
// (internal/content/extract.go: pdftotext, pandoc, RTF/ODT projections) and this file turns that text into sections and blocks the reader page draws, searches and hands to the
// player, plus the pure helpers that make a web address or pasted text a safe Markdown file name and document. Nothing here reads the clock, the network or a file.
import * as F from './files-model.ts';

/** The folder of the person's computer the imported documents live in. */
export const FOLDER = '/Imported documents';

export type DocKind = 'pdf' | 'epub' | 'docx' | 'pptx' | 'html' | 'md' | 'txt';
export type Block = { kind: 'heading' | 'paragraph' | 'quote' | 'item' | 'code' | 'rule' | 'image'; level: number; text: string; marker: string; section: number; image?: string };
export type Section = { title: string; start: number; count: number };
export type DocText = { sections: Section[]; blocks: Block[] };

// ---------------------------------------------------------------- names and addresses

const KIND_OF_EXT = new Map(Object.entries({
  pdf: 'pdf', epub: 'epub', docx: 'docx', pptx: 'pptx',
  html: 'html', htm: 'html', xhtml: 'html',
  md: 'md', markdown: 'md',
  txt: 'txt', text: 'txt', rtf: 'txt', odt: 'txt', rst: 'txt', org: 'txt', tex: 'txt', csv: 'txt', tsv: 'txt', json: 'txt',
} satisfies Record<string, DocKind>));
export function kindOfName(name: string): DocKind | null {
  return KIND_OF_EXT.get(F.extOf(name)) ?? null;
}
/** True for a small text file the phone reads straight from its bytes (Markdown, plain text and tables); false for rich formats the computer extracts. */
export function isDirectTextName(name: string): boolean {
  const k = kindOfName(name);
  if (k === 'md') return true;
  if (k !== 'txt') return false;
  const e = F.extOf(name);
  return e !== 'rtf' && e !== 'odt';
}
/** A web address: http(s), or a bare domain that becomes https. Other schemes, spaces and garbage are refused (null). */
function bareHost(host: string): boolean {
  if (host === '' || /[\s\\]/.test(host)) return false;
  let name = host;
  const port = /:(\d+)$/.exec(name);
  if (port) { name = name.slice(0, port.index); const n = Number(port[1]); if (!(n >= 1 && n <= 65535)) return false; }
  if (name === 'localhost') return true;
  if (/^\d{1,3}(?:\.\d{1,3}){3}$/.test(name)) return name.split('.').every((x) => Number(x) <= 255);
  return /^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)+$/.test(name);
}
export function normalizeImportUrl(raw: string): string | null {
  const t = String(raw ?? '').trim();
  if (t === '' || /[\s\u0000-\u001f\u007f]/.test(t)) return null;
  const scheme = /^([A-Za-z][A-Za-z0-9+.-]*):/.exec(t);
  if (scheme) {
    const s = scheme[1].toLowerCase(), rest = t.slice(scheme[0].length);
    if (s === 'http' || s === 'https') {
      if (!rest.startsWith('//')) return null;
      const authority = rest.slice(2).split(/[/?#]/)[0];
      const host = authority.replace(/^[^@]*@/, '');
      if (host === '' || /[\s\\]/.test(host) || host.startsWith('.') || host.startsWith(':')) return null;
      return `${s}://${rest.slice(2)}`;
    }
    if (!/^\d+(?:[/?#]|$)/.test(rest)) return null;                       // a host with a port, not a scheme like javascript: or file:
  }
  const host = t.split(/[/?#]/)[0].replace(/^[^@]*@/, '');
  if (!bareHost(host)) return null;
  return `https://${t}`;
}
export function hostOfUrl(url: string): string {
  const m = /^[A-Za-z][A-Za-z0-9+.-]*:\/\/([^/?#]+)/.exec(String(url ?? '').trim());
  return m ? m[1].replace(/^[^@]*@/, '').toLowerCase() : '';
}
/** A file name for a document title: path characters and controls become spaces, runs collapse, the stem is capped at 80 characters, and it is never empty. */
export function safeDocFileName(title: string, fallback: string, ext = '.md'): string {
  const clean = (s: string): string => s
    .replace(/[\u0000-\u001f\u007f]/g, ' ')
    .replace(/[/\\:*?"<>|]/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
    .replace(/^\.+|\.+$/g, '')
    .trim();
  let stem = clean(String(title ?? ''));
  if (ext !== '' && stem.toLowerCase().endsWith(ext.toLowerCase())) stem = stem.slice(0, -ext.length).trim();
  const fb = clean(String(fallback ?? '')) || 'Imported document';
  let out = Array.from(stem === '' || stem === '.' || stem === '..' ? fb : stem).slice(0, 80).join('').trim().replace(/^\.+|\.+$/g, '').trim();
  if (out === '' || out === '.' || out === '..') out = 'Imported document';
  return out + ext;
}
/** A parsed web page as Markdown: its title, a source link that reads as the host, and the readable body. */
export function formatImportedUrlMarkdown(title: string, sourceUrl: string, text: string): string {
  const host = hostOfUrl(sourceUrl);
  const clean = String(title ?? '').replace(/\s+/g, ' ').trim() || host || 'Imported page';
  const source = host !== '' ? `Source: [${host}](${sourceUrl})` : `Source: ${sourceUrl}`;
  const body = String(text ?? '').trim();
  return `# ${clean}\n\n${source}\n\n${body}\n`;
}
function pastedTitleFirstLine(line: string): string {
  let s = line.trim().replace(/^>\s?/, '').replace(/^([-*+•]|\d+[.)])\s+/, '').replace(/[#*_`>]/g, ' ').replace(/\s+/g, ' ').trim();
  const stop = s.search(/[.!?](?:\s|$)/);
  if (stop > 0) s = s.slice(0, stop).trim();
  else if (s.length > 60) {
    const head = s.slice(0, 60), sp = head.lastIndexOf(' ');
    s = (sp > 20 ? head.slice(0, sp) : head).trim();
  }
  return s || 'Pasted note';
}
/** Pasted text as Markdown: an explicit title, else a leading # heading or the first meaningful line/clause, else "Pasted note". */
export function formatPastedTextMarkdown(title: string, body: string): { fileName: string; content: string } {
  const given = String(title ?? '').replace(/\s+/g, ' ').trim();
  const normalized = String(body ?? '').replace(/\r\n?/g, '\n');
  let docTitle = given, docBody = normalized.trim();
  if (given === '') {
    const lines = normalized.split('\n');
    const at = lines.findIndex((l) => l.trim() !== '');
    if (at < 0) { docTitle = 'Pasted note'; docBody = ''; }
    else {
      const first = lines[at].trim();
      const heading = /^#{1,6}\s+(.+?)(?:\s+#+)?\s*$/.exec(first);
      if (heading) {
        docTitle = heading[1].replace(/[#*_`>]/g, ' ').replace(/\s+/g, ' ').trim() || 'Pasted note';
        docBody = [...lines.slice(0, at), ...lines.slice(at + 1)].join('\n').trim();
      } else {
        docTitle = pastedTitleFirstLine(first);
      }
    }
  }
  const clean = docTitle || 'Pasted note';
  const fileName = safeDocFileName(clean, 'Pasted note');
  const content = docBody === '' ? `# ${clean}\n` : `# ${clean}\n\n${docBody}\n`;
  return { fileName, content };
}
/** The id of a document is its file name, percent-encoded: no "@" (an address's block mark) and no "/" in it. */
export const idOf = (name: string): string => encodeURIComponent(name);
export function nameOfId(id: string): string | null {
  if (id === '') return null;
  try { const n = decodeURIComponent(id); return n === '' ? null : n; } catch { return null; }
}
export const addressOf = (id: string, block?: number): string => 'doc:' + id + (block === undefined ? '' : '@' + Math.trunc(block));
/** "doc:<id>" or "doc:<id>@<block>". */
export function parseAddress(address: string): { id: string; block: number | null } | null {
  if (!address.startsWith('doc:')) return null;
  const rest = address.slice(4), at = rest.indexOf('@');
  const id = at < 0 ? rest : rest.slice(0, at);
  if (id === '') return null;
  const tail = at < 0 ? '' : rest.slice(at + 1);
  return { id, block: /^\d+$/.test(tail) ? parseInt(tail, 10) : null };
}
/** `name` unless taken; else "stem 2.ext", "stem 3.ext". */
export function uniqueName(name: string, taken: Set<string>): string {
  if (!taken.has(name)) return name;
  const dot = name.lastIndexOf('.');
  const stem = dot > 0 ? name.slice(0, dot) : name, ext = dot > 0 ? name.slice(dot) : '';
  for (let n = 2; ; n++) { const c = `${stem} ${n}${ext}`; if (!taken.has(c)) return c; }
}
export function titleOf(name: string): string {
  const dot = name.lastIndexOf('.');
  return (dot > 0 ? name.slice(0, dot) : name).replace(/_/g, ' ').trim();
}

// ---------------------------------------------------------------- text to blocks

/** A block's text has Markdown marks, links, images and attribute groups; the reader keeps plain words. A backslash escapes the next character. */
export function plain(s: string): string {
  let t = s;
  t = t.replace(/(?<!\\)!\[[^\]]*\]\([^)]*\)(\{[^}]*\})?/g, '');          // an image has no words
  t = t.replace(/(?<!\\)\[\^[^\]]*\]/g, '');                               // a footnote mark
  t = t.replace(/(?<!\\)\[([^\]]*)\]\([^)]*\)/g, '$1');                   // [text](url "title")
  t = t.replace(/(?<!\\)\[([^\]]*)\]\[[^\]]*\]/g, '$1');                  // [text][ref]
  t = t.replace(/(?<!\\)\[([^\]]*)\]\{[^}]*\}/g, '$1');                   // [text]{.class}
  t = t.replace(/(?<![\\\w])\{[#.][^}]*\}/g, '');                          // {#id .class}
  t = t.replace(/<\/?[A-Za-z][^>]*>/g, '');                                // html tags
  let out = '';
  for (let i = 0; i < t.length; i++) {
    const c = t[i];
    if (c === '\\') { if (i + 1 < t.length) { out += t[i + 1]; i++; } else out += ' '; }
    else if (c === '*' || c === '`') continue;
    else out += c;
  }
  return out.replace(/\s+/g, ' ').trim();
}

function cut(s: string, about: number): string[] {
  const out: string[] = [];
  let cur = '', sentence = '';
  for (const ch of s) {
    sentence += ch;
    if ('.!?'.includes(ch)) { cur += sentence; sentence = ''; if (cur.length >= about) { out.push(cur.trim()); cur = ''; } }
  }
  cur += sentence;
  if (cur.trim() !== '') out.push(cur.trim());
  return out;
}

/** One page's text as paragraphs: a blank line (spaces allowed) ends a paragraph; otherwise lines are joined (a hyphen at the end of a line joins the word
 * when the next starts in lower case); a page with no blank lines is cut at sentence ends into pieces of about 500 characters. */
export function paragraphs(page: string): string[] {
  const text = page.replace(/\r\n?/g, '\n');
  const join = (chunk: string): string => {
    let out = '';
    for (const line of chunk.split('\n')) {
      const l = line.trim();
      if (l === '') continue;
      if (out.endsWith('-') && /^\p{Ll}/u.test(l)) out = out.slice(0, -1) + l;
      else if (out === '') out = l;
      else out += ' ' + l;
    }
    return out;
  };
  let parts = text.split(/\n[ \t]*\n/).map(join).filter((p) => p !== '');
  if (parts.length === 1 && parts[0].length > 900) parts = cut(parts[0], 500);
  return parts;
}

/** The blocks per section when a document has no better sections of its own. */
export const PART_BLOCKS = 40;

/** Sections of PART_BLOCKS blocks each, titled "Part N". */
function parts(blocks: Block[]): DocText {
  const sections: Section[] = [];
  for (let i = 0; i < blocks.length; i += PART_BLOCKS) {
    const count = Math.min(PART_BLOCKS, blocks.length - i);
    sections.push({ title: `Part ${sections.length + 1}`, start: i, count });
    for (let k = i; k < i + count; k++) blocks[k].section = sections.length - 1;
  }
  return { sections, blocks };
}

/** A PDF's text (the computer's pdftotext: a form feed ends a page): a section per page that has words, titled "Page N" with N the real page number. */
export function fromPdfText(text: string): DocText { return runSteps(pdfSteps(text)); }
/** The same, ending the turn between pages (`tick`: Exact's scheduler.yield): a 400-page PDF is read in many short turns, not one long one (a turn is about 100 ms of CPU, and Hermes is slow). */
export function fromPdfTextAsync(text: string, tick: () => Promise<void>): Promise<DocText> { return runStepsAsync(pdfSteps(text), tick); }
function* pdfSteps(text: string): Generator<void, DocText, void> {
  const sections: Section[] = [], blocks: Block[] = [];
  const pages = text.split('\f');
  yield;
  if (pages.length === 1) {
    for (const p of paragraphs(text)) blocks.push({ kind: 'paragraph', level: 0, text: p, marker: '', section: 0 });
    return parts(blocks);
  }
  let work = 0;
  for (let i = 0; i < pages.length; i++) {
    const ps = paragraphs(pages[i]);
    work += pages[i].length;
    if (work >= WORK_CHARS) { work = 0; yield; }
    if (ps.length === 0) continue;
    const start = blocks.length;
    for (const p of ps) blocks.push({ kind: 'paragraph', level: 0, text: p, marker: '', section: sections.length });
    sections.push({ title: `Page ${i + 1}`, start, count: ps.length });
  }
  return { sections, blocks };
}

/** Plain text (txt, CSV, JSON, RST, ORG, TEX …) becomes paragraphs and parts, not pages. */
export function fromPlainText(text: string): DocText { return runSteps(plainSteps(text)); }
export function fromPlainTextAsync(text: string, tick: () => Promise<void>): Promise<DocText> { return runStepsAsync(plainSteps(text), tick); }
function* plainSteps(text: string): Generator<void, DocText, void> {
  const ps = paragraphs(String(text ?? '').replace(/\f/g, '\n'));
  const blocks: Block[] = [];
  let work = 0;
  yield;
  for (const p of ps) {
    blocks.push({ kind: 'paragraph', level: 0, text: p, marker: '', section: 0 });
    work += p.length; if (work >= WORK_CHARS) { work = 0; yield; }
  }
  return parts(blocks);
}

/** Characters of text worked through between two yields at most. */
export const WORK_CHARS = 10000;
function runSteps<T>(g: Generator<void, T, void>): T { let r = g.next(); while (!r.done) r = g.next(); return r.value; }
async function runStepsAsync<T>(g: Generator<void, T, void>, tick: () => Promise<void>): Promise<T> { let r = g.next(); while (!r.done) { await tick(); r = g.next(); } return r.value; }

/** An e-book's text as the computer's pandoc writes it (Markdown). Chapters are the level of heading that repeats. */
export function fromMarkdown(md: string): DocText { return runSteps(markdownSteps(md)); }
export function fromMarkdownAsync(md: string, tick: () => Promise<void>): Promise<DocText> { return runStepsAsync(markdownSteps(md), tick); }
function* markdownSteps(md: string): Generator<void, DocText, void> {
  const blocks: Block[] = [];
  const push = (kind: Block['kind'], level: number, raw: string, marker = ''): void => {
    const text = kind === 'code' ? raw : plain(raw);
    if (text !== '') blocks.push({ kind, level, text, marker, section: 0 });
  };
  let para: string[] = [], quote: string[] = [], item: { marker: string; text: string } | null = null, code: string[] | null = null;
  const flushItem = (): void => { if (item) { push('item', 0, item.text, item.marker); item = null; } };
  const flush = (): void => {
    if (para.length > 0) push('paragraph', 0, para.join(' '));
    if (quote.length > 0) push('quote', 0, quote.join(' '));
    para = []; quote = []; flushItem();
  };
  let work = 0;
  for (const raw of md.replace(/\r\n?/g, '\n').split('\n')) {
    work += raw.length + 1; if (work >= WORK_CHARS) { work = 0; yield; }
    const t = raw.trim();
    if (code) {
      if (/^(```|~~~)/.test(t)) { push('code', 0, code.join('\n')); code = null; } else code.push(raw);
      continue;
    }
    if (/^(```|~~~)/.test(t)) { flush(); code = []; continue; }
    if (t === '') { flush(); continue; }
    if (/^:{3,}/.test(t)) { flush(); continue; }                                     // a pandoc div
    if (/^([-*_]\s*){3,}$/.test(t)) { flush(); continue; }                           // a rule
    if (/^=+$/.test(t) && para.length === 1) { const h = para[0]; para = []; push('heading', 1, h); continue; }
    const h = /^(#{1,6})\s+(.*?)(\s+#+)?$/.exec(t);
    if (h) { flush(); push('heading', h[1].length, h[2]); continue; }
    if (/^!\[[^\]]*\]\([^)]*\)(\{[^}]*\})?$/.test(t)) { flush(); continue; }         // a picture on a line of its own
    if (/^[+|][-=+| :]*$/.test(t)) continue;                                         // a table's rule
    const li = /^(\s*)([-*+•]|\d+[.)])\s+(.*)$/.exec(raw);
    if (li) { flush(); item = { marker: /^\d/.test(li[2]) ? li[2].replace(')', '.') + ' ' : '• ', text: li[3] }; continue; }
    if (item && /^\s+\S/.test(raw)) { item.text += ' ' + t; continue; }
    if (t.startsWith('>')) { if (para.length > 0) { push('paragraph', 0, para.join(' ')); para = []; } flushItem(); quote.push(t.replace(/^>\s?/, '')); continue; }
    if (quote.length > 0) { push('quote', 0, quote.join(' ')); quote = []; }
    flushItem();
    para.push(t);
  }
  flush();
  if (code) push('code', 0, (code as string[]).join('\n'));

  const headings = blocks.map((b, i) => ({ b, i })).filter((x) => x.b.kind === 'heading');
  let level = 0;
  for (let l = 1; l <= 4 && level === 0; l++) if (headings.filter((x) => x.b.level === l).length >= 2) level = l;
  if (level === 0) return parts(blocks);
  const sections: Section[] = [];
  let cur: Section | null = null;
  blocks.forEach((b, i) => {
    const chapter = b.kind === 'heading' && b.level === level;
    if (!cur || chapter) {
      // Text before the first chapter is the front matter: titled by the heading that opens it (a book's title), else "Beginning".
      cur = { title: chapter || b.kind === 'heading' ? b.text : 'Beginning', start: i, count: 0 };
      sections.push(cur);
    }
    cur.count++; b.section = sections.length - 1;
  });
  return { sections, blocks };
}

export function sectionOf(t: DocText, block: number): number {
  return t.blocks.length === 0 ? 0 : t.blocks[Math.min(Math.max(block, 0), t.blocks.length - 1)].section;
}
export const clampBlock = (block: number, length: number): number => Math.min(Math.max(Math.trunc(block), 0), Math.max(0, length - 1));

/** The words to read aloud from `block` to the end, one line per block. */
export function spokenFrom(t: DocText, block: number): string[] {
  if (t.blocks.length === 0) return [];
  return t.blocks.slice(clampBlock(block, t.blocks.length)).filter((b) => b.kind !== 'image').map((b) => b.text.replace(/\s*\n\s*/g, ' '));
}
/** Where reading aloud starts: the chosen block when it lies in the section on screen, else that section's first block; null when there is nothing to read. */
export function startBlock(t: DocText, section: number, block: number): number | null {
  if (t.sections.length === 0) return null;
  const s = t.sections[Math.min(Math.max(Math.trunc(section), 0), t.sections.length - 1)];
  return block >= s.start && block < s.start + s.count ? block : s.start;
}

// ---------------------------------------------------------------- search

const fold = (s: string): string => s.normalize('NFKD').replace(/\p{M}/gu, '').toLowerCase();
/** Lower case, accents and widths folded; anything that is not a letter or digit separates. */
export const tokens = (s: string): string[] => fold(s).split(/[^\p{L}\p{N}]+/u).filter((t) => t !== '');

export type Index = { sets: Set<string>[]; lists: string[][]; norms: string[] };
export function buildIndex(blocks: Block[]): Index { return runSteps(indexSteps(blocks)); }
export function buildIndexAsync(blocks: Block[], tick: () => Promise<void>): Promise<Index> { return runStepsAsync(indexSteps(blocks), tick); }
function* indexSteps(blocks: Block[]): Generator<void, Index, void> {
  const lists: string[][] = [], sets: Set<string>[] = [], norms: string[] = [];
  let work = 0;
  for (const b of blocks) {
    const l = tokens(b.text); lists.push(l); sets.push(new Set(l)); norms.push(l.join(' '));
    work += b.text.length; if (work >= WORK_CHARS) { work = 0; yield; }
  }
  return { lists, sets, norms };
}
/** Blocks holding every word of the query (the last word may be the start of a word), phrase matches first, then in order. */
export function search(ix: Index, query: string, limit: number): number[] {
  const q = tokens(query);
  if (q.length === 0 || limit <= 0) return [];
  const phrase = q.join(' ');
  const scored: [number, number][] = [];
  for (let i = 0; i < ix.sets.length; i++) {
    const ok = q.every((t, n) => (n === q.length - 1 ? ix.lists[i].some((x) => x.startsWith(t)) : ix.sets[i].has(t)));
    if (!ok) continue;
    scored.push([i, q.length === 1 || ix.norms[i].includes(phrase) ? 2 : 1]);
  }
  scored.sort((a, b) => (a[1] !== b[1] ? b[1] - a[1] : a[0] - b[0]));
  return scored.slice(0, limit).map((s) => s[0]);
}

/** The words around the first match (60 before, 80 after), with an ellipsis where it is cut; no match is the start of the text. */
export function snippet(text: string, query: string): string {
  const one = text.split(/\s+/).filter((w) => w !== '').join(' ');
  const word = tokens(query)[0];
  const head = (): string => (one.length > 140 ? one.slice(0, 139) + '…' : one);
  if (!word) return head();
  let folded = '';
  const at: number[] = [];                                   // folded offset -> offset in `one`
  for (let i = 0; i < one.length; i++) { const f = fold(one[i]); for (let k = 0; k < f.length; k++) at.push(i); folded += f; }
  const hit = folded.indexOf(word);
  if (hit < 0) return head();
  const pos = at[hit];
  const from = Math.max(0, pos - 60), to = Math.min(one.length, pos + 80);
  return (from > 0 ? '…' : '') + one.slice(from, to) + (to < one.length ? '…' : '');
}

// ---------------------------------------------------------------- places and labels

export type Place = { block: number; length: number };
export const progressOf = (p: Place | undefined): number => (p && p.length > 1 ? Math.min(1, Math.max(0, p.block / (p.length - 1))) : 0);
export function progressLabel(p: Place | undefined): string {
  const x = progressOf(p);
  return x > 0 ? `${Math.round(x * 100)}% read` : 'Not started';
}
const KIND_LABELS: Record<DocKind, string> = { pdf: 'PDF', epub: 'EPUB', docx: 'Word', pptx: 'Slides', html: 'Web page', md: 'Markdown', txt: 'Text' };
export const kindLabel = (k: DocKind): string => KIND_LABELS[k] ?? 'Document';
