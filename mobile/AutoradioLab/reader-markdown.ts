// Pure Markdown parsing shared by the installed reader and the clean client.
const trim = (s: string): string => s.replace(/^[\s ]+|[\s ]+$/g, '');
const CJK_OR_DIGIT = /[0-9぀-ヿ㐀-鿿가-힯]/;
const wordCh = (c: string): boolean => c !== undefined && (c.toLowerCase() !== c.toUpperCase() || CJK_OR_DIGIT.test(c));

// Markdown (a document with no body_doc: a legacy revision, a story's text). Conservative: anything it does not recognise is literal text.

export type MdBlock = { kind: string; text: string; level: number; depth: number; marker: string; rows: string[][]; header: boolean };
const mdb = (kind: string, o: Partial<MdBlock> = {}): MdBlock => ({ kind, text: '', level: 0, depth: 0, marker: '', rows: [], header: false, ...o });
const trimST = (s: string): string => s.replace(/^[ \t]+|[ \t]+$/g, '');
function isRule(l: string): boolean { const t = l.split(' ').join(''); return t.length >= 3 && (t[0] === '-' || t[0] === '*' || t[0] === '_') && [...t].every((c) => c === t[0]); }
function heading(l: string): { level: number; text: string } | null {
  let n = 0; while (n < l.length && l[n] === '#') n++;
  if (n < 1 || n > 6 || l.length <= n || l[n] !== ' ') return null;
  return { level: n, text: trim(trim(l.slice(n)).replace(/^#+|#+$/g, '')) };
}
const isSeparator = (l: string): boolean => { const t = trim(l); return t.includes('-') && (t.includes('|') || t.startsWith(':')) && /^[|\-: ]+$/.test(t); };
function cells(l: string): string[] { let t = trim(l); if (t.startsWith('|')) t = t.slice(1); if (t.endsWith('|')) t = t.slice(0, -1); return t.split('|').map(trim); }
function listItem(raw: string): { text: string; depth: number; marker: string } | null {
  let indent = 0; for (const c of raw) { if (c === ' ') indent += 1; else if (c === '\t') indent += 4; else break; }
  const t = trimST(raw), depth = 1 + Math.floor(indent / 2);
  if (t.length >= 2 && '-*+'.includes(t[0]) && t[1] === ' ' && !isRule(t)) return { text: trim(t.slice(2)), depth, marker: depth % 2 === 1 ? '•' : '–' };
  const m = /^(\d{1,4})\. /.exec(t);
  return m ? { text: trim(t.slice(m[0].length)), depth, marker: `${m[1]}.` } : null;
}
export function mdBlocks(src: string): MdBlock[] {
  const lines = src.split('\r\n').join('\n').split('\n');
  const out: MdBlock[] = []; let para: string[] = [];
  const flush = (): void => { if (para.length > 0) { out.push(mdb('p', { text: para.join(' ') })); para = []; } };
  let i = 0;
  while (i < lines.length) {
    const raw = lines[i], line = trimST(raw);
    if (line.startsWith('```')) {
      flush(); const code: string[] = []; i++;
      while (i < lines.length && !trimST(lines[i]).startsWith('```')) { code.push(lines[i]); i++; }
      out.push(mdb('code', { text: code.join('\n') })); i++; continue;
    }
    if (line === '') { flush(); i++; continue; }
    if (isRule(line)) { flush(); out.push(mdb('rule')); i++; continue; }
    const h = heading(line); if (h) { flush(); out.push(mdb('h', { text: h.text, level: h.level })); i++; continue; }
    if (line.includes('|') && i + 1 < lines.length && isSeparator(lines[i + 1]) && cells(line).length > 1) {
      flush(); const rows = [cells(line)]; i += 2;
      while (i < lines.length && lines[i].includes('|') && trim(lines[i]) !== '') { rows.push(cells(lines[i])); i++; }
      out.push(mdb('table', { rows, header: true })); continue;
    }
    if (line.startsWith('>')) {
      flush(); let depth = 0, rest = line;
      while (rest.startsWith('>')) { depth++; rest = rest.slice(1).replace(/^ +/, ''); }
      if (rest !== '') out.push(mdb('quote', { text: rest, depth }));
      i++; continue;
    }
    const li = listItem(raw); if (li) { flush(); out.push(mdb('li', li)); i++; continue; }
    para.push(line); i++;
  }
  flush();
  const merged: MdBlock[] = [];
  for (const b of out) { const l = merged[merged.length - 1]; if (b.kind === 'quote' && l && l.kind === 'quote' && l.depth === b.depth) l.text += ` ${b.text}`; else merged.push(b); }
  return merged;
}
/** Strong, emphasis, code and links; every unmatched marker is literal. */
type Inline = {id:string,text:string,kind:string,weight:number,slant:string,href:string}
export function inlineParts(s: string, idPrefix: string): Inline[] {
  const runs: Inline[] = [];
  const add = (text: string, weight: number, slant: string, kind = 't', href = ''): void => { if (text !== '') runs.push({id:`${idPrefix}-${runs.length}`, text, kind, weight, slant, href }); };
  const parse = (text: string, weight: number, slant: string): void => {
    const chars = Array.from(text); let buf = ''; let i = 0;
    // The next place of a marker at or after `from`, from a table built once per marker (O(n) each, O(1) a look): an unmatched marker never rescans to the end of the text.
    const tables = new Map<string, Int32Array>();
    const nextOf = (key: string, hit: (k: number) => boolean, from: number): number => {
      let t = tables.get(key);
      if (!t) { t = new Int32Array(chars.length + 1); t[+chars.length] = -1; for (let k = chars.length - 1; k >= 0; k--) t[+k] = hit(k) ? k : t[+(k + 1)]; tables.set(key, t); }
      return from >= chars.length ? -1 : t[+Math.max(0, from)];
    };
    const find = (_a: string[], c: string, from: number): number => nextOf(c, (k) => chars[+k] === c, from);
    const findPair = (_a: string[], p: string, from: number): number => nextOf(p + p, (k) => chars[+k] === p[0] && chars[+(k + 1)] === p[1], from);
    const spaceIn = (a: number, b: number): boolean => { const k = nextOf(' ', (x) => chars[+x] === ' ', a); return k >= 0 && k < b; };
    const flush = (): void => { add(buf, weight, slant); buf = ''; };
    const before = (idx: number, c: string): boolean => idx === 0 ? true : c === '*' ? true : !wordCh(chars[idx - 1]);
    const after = (j: number, c: string): boolean => j + 1 >= chars.length ? true : c === '*' ? true : !wordCh(chars[+(j + 1)]);
    while (i < chars.length) {
      const c = chars[+i];
      if (c === '`') { const j = find(chars, '`', i + 1); if (j > i + 1) { flush(); add(chars.slice(i + 1, j).join(''), weight, slant, 'code'); i = j + 1; continue; } }
      if (c === '*' && chars[+(i + 1)] === '*') { const j = findPair(chars, '**', i + 2); if (j > i + 2) { flush(); parse(chars.slice(i + 2, j).join(''), 700, slant); i = j + 2; continue; } }
      if ((c === '*' || c === '_') && i + 1 < chars.length && !/\s/.test(chars[+(i + 1)]) && before(i, c)) {
        const j = find(chars, c, i + 1);
        if (j > i + 1 && !/\s/.test(chars[j - 1]) && after(j, c)) { flush(); parse(chars.slice(i + 1, j).join(''), weight, 'italic'); i = j + 1; continue; }
      }
      if (c === '[') {
        const close = find(chars, ']', i + 1);
        if (close >= 0 && close + 1 < chars.length && chars[+(close + 1)] === '(') {
          const end = find(chars, ')', close + 2);
          if (end >= 0) {
            // label and href are tested by position first: the slices are made only for a link that is taken
            if (close > i + 1 && end > close + 2 && !spaceIn(close + 2, end)) { flush(); add(chars.slice(i + 1, close).join(''), weight, slant, 'link', chars.slice(close + 2, end).join('')); i = end + 1; continue; }
          }
        }
      }
      buf += c; i++;
    }
    flush();
  };
  parse(s, 400, 'normal');
  return runs;
}
