// Pure headline and excerpt formatting shared by both readers.
const HEADLINE_MAX = 90;
const EXCERPT_MAX = 240;
export const clean = (s: string): string => s.replace(/[\s ]+/g, ' ').trim();
/** An http(s) URL, or '' (a reference's URL comes from the server and is opened in the page's web layer). */
export const safeUrl = (u: string): string => (/^https?:\/\/[^\s]+$/i.test(u.trim()) ? u.trim() : '');
export const hostKey = (h: string): string => h.trim().toLowerCase().replace(/^www\./, '');
function cutWord(s: string, max: number): { head: string; used: number } {
  if (s.length <= max) return { head: s, used: s.length };
  let i = s.lastIndexOf(' ', max);
  if (i < max / 2) i = max;
  return { head: s.slice(0, i).replace(/[\s,;:–—-]+$/, ''), used: i };
}
/** The excerpt as the page shows it: one line of text, at most EXCERPT_MAX characters, cut at a word with an ellipsis. */
export function cleanExcerpt(s: string): string {
  const t = clean(s);
  if (t.length <= EXCERPT_MAX) return t;
  return `${cutWord(t, EXCERPT_MAX).head}…`;
}
/** The first sentence or clause of a text, at most HEADLINE_MAX characters, and how much of the text it consumed. */
function firstClause(text: string): { head: string; used: number } {
  const m = /^(.+?[.!?…]["'”’)]*)(?:\s|$)/.exec(text);
  const sentence = m ? m[1] : text;
  if (sentence.length <= HEADLINE_MAX) return { head: sentence, used: sentence.length };
  const window = sentence.slice(0, HEADLINE_MAX + 1);
  const at = Math.max(window.lastIndexOf(', '), window.lastIndexOf('; '), window.lastIndexOf(': '), window.lastIndexOf(' – '), window.lastIndexOf(' — '));
  if (at >= 30) return { head: window.slice(0, at), used: at + 1 };
  const cut = cutWord(sentence, HEADLINE_MAX);
  return { head: `${cut.head}…`, used: cut.used };
}
function slugHeadline(url: string): string {
  const path = safeUrl(url).replace(/^https?:\/\/[^/]+/i, '').replace(/[?#].*$/, '');
  const segs = path.split('/').filter((x) => x !== '');
  for (let i = segs.length - 1; i >= 0; i--) {
    let seg = segs[i]; try { seg = decodeURIComponent(seg); } catch { /* keep */ }
    const words = seg.replace(/\.[a-z0-9]{2,5}$/i, '').split(/[-_+]+/).filter((w) => w !== '');
    if (words.length >= 2 && words.some((w) => /[a-z]{3,}/i.test(w))) { const t = words.join(' '); return t.charAt(0).toUpperCase() + t.slice(1); }
  }
  return '';
}
export const bareHost = (title: string, host: string): boolean => { const t = hostKey(title); return t === '' || t === 'source' || (host !== '' && t === hostKey(host)) || /^[a-z0-9.-]+\.[a-z]{2,}$/i.test(t); };

/** The headline and the rest of the excerpt: a real title stays; an empty one, or a bare host, is taken from the excerpt (or the first quote), then the URL's slug, then the host. */
export function headlineAndRest(title: string, host: string, excerpt: string, quotes: string[], url: string): { title: string; excerpt: string } {
  const t = clean(title);
  const text = clean(excerpt) !== '' ? clean(excerpt) : clean(quotes[0] ?? '');
  if (!bareHost(t, host)) return { title: t, excerpt: cleanExcerpt(text) };
  if (text !== '') { const c = firstClause(text); return { title: c.head, excerpt: cleanExcerpt(text.slice(c.used)) }; }
  const slug = slugHeadline(url);
  if (slug !== '') return { title: slug, excerpt: '' };
  return { title: t !== '' && t !== 'Source' ? t : host !== '' ? host : 'Source', excerpt: '' };
}
export function headlineOf(title: string, host: string, excerpt: string, quotes: string[], url: string): string { return headlineAndRest(title, host, excerpt, quotes, url).title; }
