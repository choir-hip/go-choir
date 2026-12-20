// Show normalization: which podcast episode, if any, is the same show as a YouTube video. The phone matches a video's channel, title and publish time against the podcast episodes it ALREADY holds in
// memory (podcast.ts `cachedCandidates`: nothing is fetched here or for this), so a video queued in Autoradio has an audio twin to play when the phone is locked and YouTube's player cannot run.
// Pure shared Exact code: no network, no clock, no file. The rules (owner: "as much exact as possible"): the channel is the show (equal once normalized, or token Jaccard >= 0.6); the video's title is
// the episode's (token Jaccard >= 0.65, after the prefixes and channel suffixes are stripped); when both have a date they are within 72 hours. A match is a hint for background audio and nothing more:
// the foreground never switches from the video to audio (radio-runtime.ts).

/** One episode the phone holds, as the matcher reads it. `publishedAt` is an RFC 3339 string or epoch milliseconds; `url` must be https audio. */
export type PodcastCandidate = { show: string; title: string; publishedAt?: string | number | null; url: string; episodeId?: string; playable?: boolean };
/** The podcast audio that stands in for the video. */
export type AudioTwin = { url: string; title: string; show: string; episodeId?: string };

export const SHOW_OVERLAP = 0.6;
export const EPISODE_JACCARD = 0.65;
export const DATE_WINDOW_MS = 72 * 3600 * 1000;
/** A normalized title this short is a word, not a name: it is not matched on its own. */
export const MIN_NAME = 6;
const MAX_TEXT = 500;

/** Lowercase, `Ep. 12:` / `Episode 12 -` / `#12` prefixes and `| Channel` / ` - Channel` suffixes gone, punctuation gone, one space between words. */
export function normalizeTitle(raw: unknown): string {
  if (typeof raw !== 'string') return '';
  let s = raw.slice(0, MAX_TEXT).trim().toLowerCase();
  s = s.replace(/^\s*(?:ep(?:isode)?\.?\s*#?\d+\s*[:\-–—.]?\s*|#\d+\s*[:\-–—.]?\s*)/u, '');      // `ep. 12:`, `episode 12 -`, `#12`
  s = s.replace(/\s+[|]\s+[^|]*$/u, '').replace(/\s+[-–—]\s+[^-–—]*$/u, (m) => (m.trim().split(/\s+/).length <= 5 ? '' : m));   // `| Channel`; ` - Channel` of up to a few words
  s = s.replace(/[^\p{L}\p{N}\s]+/gu, ' ').replace(/\s+/g, ' ').trim();
  return s;
}

const tokens = (s: string): Set<string> => new Set(s.split(' ').filter((t) => t !== ''));
/** |A ∩ B| / |A ∪ B| over the words of two normalized strings; 0 when either is empty. */
export function jaccard(a: string, b: string): number {
  const x = tokens(a), y = tokens(b);
  if (x.size === 0 || y.size === 0) return 0;
  let both = 0;
  for (const t of x) if (y.has(t)) both++;
  return both / (x.size + y.size - both);
}

const timeOf = (v: string | number | null | undefined): number | null => {
  if (typeof v === 'number') return Number.isFinite(v) && v > 0 ? v : null;
  if (typeof v !== 'string' || v === '') return null;
  const t = Date.parse(v);
  return Number.isFinite(t) ? t : null;
};
const httpsAudio = (u: unknown): boolean => typeof u === 'string' && /^https:\/\/[^\s]+$/.test(u) && u.length <= 2048;

/** The podcast episode that is this video, or null. The best title overlap wins; a tie keeps the first candidate. */
export function findAudioTwin(video: { title: string; channel: string; publishedAt?: string }, podcastEpisodes: readonly PodcastCandidate[]): AudioTwin | null {
  if (typeof video !== 'object' || video === null || !Array.isArray(podcastEpisodes)) return null;
  const title = normalizeTitle(video.title), channel = normalizeTitle(video.channel);
  if (title === '' || channel === '') return null;
  const at = timeOf(video.publishedAt);
  let best: { c: PodcastCandidate; score: number } | null = null;
  for (const c of podcastEpisodes) {
    if (typeof c !== 'object' || c === null || c.playable === false || !httpsAudio(c.url)) continue;
    const show = normalizeTitle(c.show), name = normalizeTitle(c.title);
    if (show === '' || name === '') continue;
    if (show !== channel && jaccard(show, channel) < SHOW_OVERLAP) continue;
    const same = name === title;
    const score = same ? 1 : jaccard(name, title);
    if (same ? name.length < MIN_NAME : (tokens(name).size < 2 || tokens(title).size < 2 || score < EPISODE_JACCARD)) continue;
    const when = timeOf(c.publishedAt);
    if (at !== null && when !== null && Math.abs(at - when) > DATE_WINDOW_MS) continue;
    if (!best || score > best.score) best = { c, score };
  }
  return best ? { url: best.c.url, title: best.c.title, show: best.c.show, ...(best.c.episodeId ? { episodeId: best.c.episodeId } : {}) } : null;
}
