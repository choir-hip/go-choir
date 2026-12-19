// Shows and YouTube, the pure part: the addresses (`shows:` and `youtube:video/<id>[@<sec>]`), the strict reader of a pasted YouTube link, the two official player addresses built from a
// validated id, the five tabs, and the list of recently opened videos (newest first, one per video, at most 50). No file, no network, no clock: shows-youtube.ts keeps the file.
// Shared Exact code on every host. Nothing here asks YouTube for anything: the page shows YouTube's own player and links to YouTube (App Store guideline 5.2.3: YouTube's player is shown whole,
// and none of its media is ever taken into the app's own audio or speech paths).

/** The one home of the Shows page. `podcasts:` (the old home: saved links, tests, the voice) resolves to it. */
export const SHOWS_HOME = 'shows:';
export const LEGACY_HOME = 'podcasts:';
export const canonicalShows = (address: string): string => (address === LEGACY_HOME ? SHOWS_HOME : address);
export const isShowsHome = (address: string): boolean => address === SHOWS_HOME || address === LEGACY_HOME;

export const SHOWS_TABS: { key: string; label: string }[] = [
  { key: 'latest', label: 'Latest' }, { key: 'podcasts', label: 'Podcasts' }, { key: 'youtube', label: 'YouTube' }, { key: 'playlists', label: 'Playlists' }, { key: 'subscriptions', label: 'Subscriptions' },
];

/** A video's start, whole seconds, held to a day: a pasted `t=99999999999` is a link that opens at the start of a day-long video's last hour, never a number the player is handed raw. */
export const MAX_START = 86400;
export const RECENTS_MAX = 50;
export const MAX_LINK = 2048;

const ID = /^[A-Za-z0-9_-]{11}$/;
export const isVideoId = (s: unknown): s is string => typeof s === 'string' && ID.test(s);

/** The exact hosts of YouTube's own sites. A host is compared whole, as written: a look-alike (youtube.com.evil.example, evilyoutube.com, a punycode or a lookalike letter) is not in the list. */
const HOSTS = new Set(['youtube.com', 'www.youtube.com', 'm.youtube.com', 'music.youtube.com', 'youtu.be']);

const clampStart = (n: number): number => (Number.isFinite(n) && n > 0 ? Math.min(Math.floor(n), MAX_START) : n === Infinity ? MAX_START : 0);

/** `95`, `95s`, `1m30s`, `1h2m3s`, `2m`: whole seconds. Anything else (a sign, a fraction, an exponent, a repeated unit, words) is no time, which is the start of the video. */
export function parseStart(raw: string | undefined): number {
  if (raw === undefined) return 0;
  if (/^\d+$/.test(raw)) return clampStart(Number(raw));
  const m = /^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$/.exec(raw);
  if (!m || (m[1] === undefined && m[2] === undefined && m[3] === undefined)) return 0;
  return clampStart(Number(m[1] ?? 0) * 3600 + Number(m[2] ?? 0) * 60 + Number(m[3] ?? 0));
}

/** The official player's address for a validated id: YouTube's own embed, inline, with its controls. */
export function embedUrl(videoId: string, startSec = 0): string | null {
  if (!isVideoId(videoId)) return null;
  return `https://www.youtube.com/embed/${videoId}?playsinline=1&controls=1&enablejsapi=1&rel=0&start=${clampStart(startSec)}`;
}
/** The page on YouTube itself (a restricted embed, a player that cannot picture-in-picture): the canonical link, at the same second. */
export function watchUrl(videoId: string, startSec = 0): string | null {
  if (!isVideoId(videoId)) return null;
  const s = clampStart(startSec);
  return `https://www.youtube.com/watch?v=${videoId}${s > 0 ? `&t=${s}s` : ''}`;
}

export type YouTubeLink = { videoId: string; startSec: number; watchUrl: string; embedUrl: string };

function queryOf(q: string | undefined): Map<string, string> {
  const out = new Map<string, string>();
  if (!q) return out;
  for (const pair of q.split('&')) {
    const eq = pair.indexOf('=');
    const k = eq < 0 ? pair : pair.slice(0, eq), v = eq < 0 ? '' : pair.slice(eq + 1);
    if (k !== '' && !out.has(k)) out.set(k, v);
  }
  return out;
}

/**
 * A pasted link as a video, or null. Strict on purpose: the scheme is http or https (or none), the host is one of YouTube's own written exactly, no port, no credentials, the path is one of the
 * video forms (watch?v=, youtu.be/, shorts/, live/, embed/) and the id is exactly 11 of A-Z a-z 0-9 - _. No URL parser: the text is read as written, so no host is rewritten (punycode, case folding
 * of a lookalike, a userinfo) into one that passes. The start comes from t= or start= (or a #t= fragment).
 */
export function parseYouTubeUrl(raw: string): YouTubeLink | null {
  if (typeof raw !== 'string') return null;
  const text = raw.trim();
  if (text === '' || text.length > MAX_LINK) return null;
  let rest = text;
  if (/^[A-Za-z][A-Za-z0-9+.-]*:/.test(rest)) {
    const s = /^https?:\/\//i.exec(rest);
    if (!s) return null;                                                    // javascript:, data:, file:, ftp:, vbscript: and a host with a port and no scheme (youtube.com:443/x)
    rest = rest.slice(s[0].length);
  } else if (rest.startsWith('//')) return null;
  const m = /^([^/?#\s]*)([^?#\s]*)(?:\?([^#\s]*))?(?:#(\S*))?$/.exec(rest);
  if (!m) return null;                                                      // a space anywhere, or text after the link
  const host = m[1].toLowerCase();
  if (!HOSTS.has(host)) return null;                                        // also refuses `user@host`, `host:port` and an empty host
  let path = m[2];
  if (path.endsWith('/')) path = path.slice(0, -1);
  const segs = path === '' ? [] : path.slice(1).split('/');
  if (path !== '' && !path.startsWith('/')) return null;
  const query = queryOf(m[3]);
  let id: string | undefined;
  if (host === 'youtu.be') { if (segs.length === 1) id = segs[0]; }
  else if (segs.length === 1 && segs[0] === 'watch') id = query.get('v');
  else if (segs.length === 2 && (segs[0] === 'shorts' || segs[0] === 'live' || segs[0] === 'embed')) id = segs[1];
  if (!isVideoId(id)) return null;
  const fragment = m[4] !== undefined ? queryOf(m[4].startsWith('t=') || m[4].startsWith('start=') ? m[4] : '') : new Map<string, string>();
  const startSec = parseStart(query.get('t') ?? query.get('start') ?? fragment.get('t') ?? fragment.get('start'));
  return { videoId: id, startSec, watchUrl: watchUrl(id, startSec) as string, embedUrl: embedUrl(id, startSec) as string };
}

// ---- the address of a video page

/** `youtube:video/<id>` and, from a second on, `youtube:video/<id>@<sec>`. Empty when the id is not a video id. */
export function youtubeAddress(videoId: string, startSec = 0): string {
  if (!isVideoId(videoId)) return '';
  const s = clampStart(startSec);
  return `youtube:video/${videoId}${s > 0 ? `@${s}` : ''}`;
}
export function parseYouTubeAddress(address: string): { videoId: string; startSec: number } | null {
  if (typeof address !== 'string') return null;
  const m = /^youtube:video\/([A-Za-z0-9_-]{11})(?:@(\d{1,12}))?$/.exec(address);
  return m ? { videoId: m[1], startSec: m[2] === undefined ? 0 : clampStart(Number(m[2])) } : null;
}

/** `1:30`, `1:02:03`: a start for a line of text. */
export function startLabel(sec: number): string {
  const s = clampStart(sec);
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), r = s % 60;
  const two = (n: number): string => String(n).padStart(2, '0');
  return h > 0 ? `${h}:${two(m)}:${two(r)}` : `${m}:${two(r)}`;
}

// ---- the recent videos

export type Recent = { id: string; start: number; at: number };

/** The list with this video first: the same video is one row (the newer start wins), and no more than 50 are kept. */
export function noteRecent(list: Recent[], e: Recent): Recent[] {
  if (!isVideoId(e.id)) return list;
  return [{ id: e.id, start: clampStart(e.start), at: e.at }, ...list.filter((r) => r.id !== e.id)].slice(0, RECENTS_MAX);
}

/** What a stored file holds, entry by entry: a stranger's field is dropped, a bad entry is skipped, the first of a repeated video stays; a damaged file is nothing. */
export function decodeRecents(raw: unknown): Recent[] {
  const items = typeof raw === 'object' && raw !== null && Array.isArray((raw as { items?: unknown }).items) ? (raw as { items: unknown[] }).items : [];
  const out: Recent[] = []; const seen = new Set<string>();
  for (const q of items) {
    if (typeof q !== 'object' || q === null) continue;
    const e = q as { id?: unknown; start?: unknown; at?: unknown };
    if (!isVideoId(e.id) || seen.has(e.id)) continue;
    seen.add(e.id);
    out.push({ id: e.id, start: typeof e.start === 'number' ? clampStart(e.start) : 0, at: typeof e.at === 'number' && Number.isFinite(e.at) ? e.at : 0 });
    if (out.length >= RECENTS_MAX) break;
  }
  return out;
}
