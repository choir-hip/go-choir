// Pure Story Viewer navigation (swipe prev/next across the current Autopaper
// edition or Autoradio queue) and Related Stories selection (ported from
// Exact 2's radio-related.ts and axis.contract).
import { storyImage } from '../AutoradioLab/artwork.ts';
import { episodeKey } from '../AutoradioLab/podcast-model.ts';
import { clean, cleanExcerpt, hostKey } from '../AutoradioLab/reader-source-text.ts';
import { playableClip } from './playable-clip.ts';
import { publicationRoute, verifiedRevision } from './publication-route.ts';

export type NavStoryItem = {
  route: string;
  title: string;
  dek: string;
  articleRevision: number;
  record?: string;
};

type NavFrontStory = {
  title: string;
  dek: string;
  section?: string | null;
  sections?: string[] | null;
  entities?: { id: string; label: string }[] | null;
  latest_revision: number;
  updated_at?: string | null;
  image_url?: string | null;
  image_alt?: string | null;
  image_provenance?: unknown;
  route: { bare: string; permalink: string };
};

type NavFrontFeed = {
  edition_id?: string | null;
  edition_published_at?: string | null;
  sections?: { id: string; label: string }[] | null;
  stories: NavFrontStory[];
};

type NavClip = {
  fingerprint?: unknown;
  clip_id: string;
  story: { route: string; version: number; title: string };
  show: string;
  episode_title?: string;
  audio_url: string;
  feed_url?: string | null;
  episode_guid?: string | null;
  duration_seconds?: number;
  start: number;
  end: number;
  quote?: string;
};

type NavClipFeed = {
  clips: NavClip[];
};

export type HearItTrack = {
  imageUrl: string;
  imageAlt: string;
  imageCredit: string;
  id: string;
  title: string;
  dek: string;
  route: string;
  clipVersion: number;
  articleRevision: number;
  show: string;
  episodeTitle: string;
  quote: string;
  record: string;
  start: number;
  end: number;
  durationSeconds: number;
};

export type HearItClip = {
  clipID: string;
  quote: string;
  show: string;
  episode: string;
  length: string;
  audioUrl: string;
  feedUrl: string;
  episodeGuid: string;
  episodeKey: string;
  start: number;
  end: number;
  durationSeconds: number;
  record: string;
  track: HearItTrack;
};

export type SourceInput = {
  excerpt: string;
  numbers: string;
  url: string;
  host: string;
  title: string;
};

export type UnifiedRef = {
  key: string;
  kind: string;
  eyebrow: string;
  title: string;
  excerpt: string;
  url: string;
  route: string;
  page: string;
  imageUrl: string;
  imageAlt: string;
  imageCredit: string;
};

export type VersionStepInput = {
  route: string;
  label: string;
  number: number;
  source: string;
};

export type StoryVersionRow = {
  number: number;
  route: string;
  label: string;
  subline: string;
  current: boolean;
};

type NavReference = {
  kind?: string | null;
  target_kind?: string | null;
  route?: string | null;
  title?: string | null;
  excerpt?: string | null;
};

export type StoryNav = {
  index: number;
  count: number;
  prevRoute: string;
  prevPage: string;
  prevTitle: string;
  prevLabel: string;
  nextRoute: string;
  nextPage: string;
  nextTitle: string;
  nextLabel: string;
  sectionLabel: string;
  dek: string;
  publishedLabel: string;
  publishedAge: string;
};

export type PaperFreshness = {
  editionLabel: string;
  storyMeta: string[];
};

export type RelatedStory = {
  route: string;
  page: string;
  title: string;
  dek: string;
  metaLabel: string;
  imageUrl: string;
  imageAlt: string;
  imageCredit: string;
};

const WORD = /[\p{L}\p{N}]+/gu;
const NON_WORD = /[^\p{L}\p{N}]+/gu;
const STOP = new Set([
  'the', 'and', 'for', 'with', 'that', 'this', 'from', 'into', 'about', 'after',
  'before', 'over', 'under', 'again', 'against', 'between', 'during', 'through',
  'above', 'below', 'its', 'are', 'was', 'were', 'been', 'being', 'has', 'have',
  'had', 'does', 'did', 'will', 'would', 'can', 'could', 'should', 'not', 'but',
  'out', 'off', 'all', 'any', 'more', 'most', 'some', 'such', 'only', 'own',
  'same', 'too', 'very', 'just', 'also', 'new', 'says', 'said',
]);
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/** Normalizes a story route or pub: address to its canonical bare `/pub/texture/<slug>` form, or '' if invalid. */
export function canonicalStoryRoute(raw: string): string {
  let s = (raw ?? '').trim();
  if (!s) return '';
  if (s.startsWith('pub:')) s = s.slice(4).trim();
  s = s.replace(/@[^/]*$/, '').replace(/\/+$/, '').replace(/\/v[1-9][0-9]*$/, '');
  if (!s.startsWith('/')) s = '/' + s;
  return publicationRoute.test(s) ? s : '';
}

/** One line, at most 24 characters, matching Exact 2's axisClipTitle. */
export function clipAxisTitle(title: string, fallback: string): string {
  const s = (title ?? '').trim() || fallback;
  return s.length > 24 ? s.slice(0, 23) + '…' : s;
}

/** Formats an ISO timestamp into a concise newspaper date ("Dec 27, 2026"), or '' if invalid. */
export function formatPublishedDate(iso: string): string {
  const s = (iso ?? '').trim();
  if (!s) return '';
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(s);
  if (!m) return '';
  const year = Number(m[1]);
  const month = Number(m[2]);
  const day = Number(m[3]);
  if (month < 1 || month > 12 || day < 1 || day > 31) return '';
  return `${MONTHS.at(month - 1) ?? ''} ${day}, ${year}`;
}

function parseIsoMs(iso: string | null | undefined): number | null {
  const s = (iso ?? '').trim();
  if (!s) return null;
  const normalized = s.replace(/\.(\d+)(?=(Z|[+-]\d{2}:\d{2})$)/i, (_m, frac: string) => '.' + frac.slice(0, 3).padEnd(3, '0'));
  const ms = Date.parse(normalized);
  return Number.isFinite(ms) ? ms : null;
}

/** Compact relative age ("just now", "18m ago", "5h ago", "3d ago", "2mo ago") without Intl. */
export function formatRelativeAge(iso: string | null | undefined, nowMs = Date.now()): string {
  const ms = parseIsoMs(iso);
  if (ms === null || !Number.isFinite(nowMs)) return '';
  const diffSec = Math.floor((nowMs - ms) / 1000);
  if (diffSec < 90) return 'just now';
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}m ago`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}h ago`;
  const days = Math.floor(diffSec / 86400);
  if (days < 30) return `${days}d ago`;
  return `${Math.floor(days / 30)}mo ago`;
}

/** Extracts a short edition version badge ("v30") from an edition_id ending in `-v<N>`. */
export function editionVersionLabel(editionId: string | null | undefined): string {
  const m = /-v([1-9]\d*)$/.exec((editionId ?? '').trim());
  return m ? `v${m[1]}` : '';
}

/** Builds version + relative age captions for the Paper front/category header and story cards. */
export function paperFreshness(
  feed: NavFrontFeed | null | undefined,
  rows: NavStoryItem[],
  sectionId: string,
  sectionLabel: string,
  mineOpen: boolean,
  nowMs = Date.now(),
): PaperFreshness {
  const visibleRoutes = mineOpen
    ? new Set((rows ?? []).map((r) => canonicalStoryRoute(r.route)).filter(Boolean))
    : null;
  const updatedByRoute = new Map<string, string>();
  let newestMs: number | null = null;
  let newestIso = '';
  for (const s of feed?.stories ?? []) {
    const bare = canonicalStoryRoute(s.route?.bare ?? '');
    const u = (s.updated_at ?? '').trim();
    if (bare && u && !updatedByRoute.has(bare)) updatedByRoute.set(bare, u);
    if (visibleRoutes && (!bare || !visibleRoutes.has(bare))) continue;
    const ms = parseIsoMs(u);
    if (ms !== null && (newestMs === null || ms > newestMs)) {
      newestMs = ms;
      newestIso = u;
    }
  }

  const versionPart = !mineOpen ? editionVersionLabel(feed?.edition_id) : '';
  const editionIso = !mineOpen && parseIsoMs(feed?.edition_published_at) !== null
    ? (feed?.edition_published_at ?? '').trim()
    : newestIso;
  const agePart = formatRelativeAge(editionIso, nowMs);
  const scopeLabel = mineOpen ? 'My edition' : (sectionId ? (sectionLabel.trim() || sectionId) : 'Front page');
  const editionParts = [scopeLabel, versionPart, agePart].filter(Boolean);
  const editionLabel = versionPart || agePart ? editionParts.join(' · ') : '';

  const storyMeta = (rows ?? []).map((row) => {
    const bare = canonicalStoryRoute(row.route);
    const rev = Number.isSafeInteger(row.articleRevision) && row.articleRevision > 0 ? `v${row.articleRevision}` : '';
    const age = bare ? formatRelativeAge(updatedByRoute.get(bare), nowMs) : '';
    return [rev, age].filter(Boolean).join(' · ');
  });

  return { editionLabel, storyMeta };
}

/** Pure swipe gesture math (shared with app.contract Story Viewer axis). */
export function axisLocks(locked: boolean, dx: number, dy: number): boolean {
  if (locked) return true;
  const ax = Math.abs(dx);
  const ay = Math.abs(dy);
  return (ax > 8 || ay > 8) && ax > ay;
}

export function axisPanDx(hasPrev: boolean, hasNext: boolean, raw: number, width: number): number {
  const clampedW = Math.max(1, width);
  const resisted = (raw > 0 && !hasPrev) || (raw < 0 && !hasNext) ? raw * 0.35 : raw;
  return Math.min(Math.max(resisted, -clampedW), clampedW);
}

export function axisCommitDirection(dx: number, vx: number, width: number, hasPrev: boolean, hasNext: boolean): -1 | 0 | 1 {
  const threshold = Math.max(1, width) * 0.25;
  if (hasPrev && (dx > threshold || vx > 600)) return -1;
  if (hasNext && (dx < -threshold || vx < -600)) return 1;
  return 0;
}

function pageFor(route: string, rev: number): string {
  return rev > 0 ? `${route}/v${rev}` : route;
}

function sectionLabelMap(front?: NavFrontFeed | null, category?: NavFrontFeed | null): Map<string, string> {
  const labels = new Map<string, string>();
  for (const feed of [front, category]) {
    for (const s of feed?.sections ?? []) {
      const id = (s.id ?? '').trim();
      const label = (s.label ?? '').trim();
      if (id && label) labels.set(id, label);
    }
  }
  return labels;
}

function feedStoryEntries(front?: NavFrontFeed | null, category?: NavFrontFeed | null): NavFrontStory[] {
  const seen = new Set<string>();
  const out: NavFrontStory[] = [];
  for (const feed of [category, front]) {
    for (const s of feed?.stories ?? []) {
      const bare = canonicalStoryRoute(s.route?.bare ?? '');
      if (!bare || seen.has(bare)) continue;
      seen.add(bare);
      out.push(s);
    }
  }
  return out;
}

export function storyNavigation(
  currentPage: string,
  listings: NavStoryItem[],
  tracks: NavStoryItem[],
  front?: NavFrontFeed | null,
  category?: NavFrontFeed | null,
  publishedAt = '',
  nowMs = Date.now(),
): StoryNav {
  const current = canonicalStoryRoute(currentPage);
  const labels = sectionLabelMap(front, category);
  const allFeed = feedStoryEntries(front, category);
  const feedByRoute = new Map<string, NavFrontStory>(
    allFeed.map((s) => [canonicalStoryRoute(s.route?.bare ?? ''), s]),
  );

  // Build ordered candidate lists (current Paper listings -> story Radio tracks -> front stories).
  const toSeq = (items: NavStoryItem[]) => {
    const seen = new Set<string>();
    const out: { route: string; page: string; title: string; dek: string }[] = [];
    for (const it of items ?? []) {
      if (it.record && (it.record.startsWith('youtube:') || it.record.startsWith('episode:'))) continue;
      const bare = canonicalStoryRoute(it.route);
      if (!bare || seen.has(bare)) continue;
      seen.add(bare);
      out.push({
        route: bare,
        page: pageFor(bare, it.articleRevision ?? 0),
        title: (it.title ?? '').trim(),
        dek: (it.dek ?? '').trim(),
      });
    }
    return out;
  };

  const paperSeq = toSeq(listings);
  const trackSeq = toSeq(tracks);
  const feedSeq = allFeed.map((s) => {
    const bare = canonicalStoryRoute(s.route?.bare ?? '');
    const rev = verifiedRevision(bare, s.route?.permalink ?? '', s.latest_revision ?? 0);
    return { route: bare, page: pageFor(bare, rev), title: (s.title ?? '').trim(), dek: (s.dek ?? '').trim() };
  });

  let seq = paperSeq;
  let idx = current ? seq.findIndex((x) => x.route === current) : -1;
  if (idx < 0) {
    seq = trackSeq;
    idx = current ? seq.findIndex((x) => x.route === current) : -1;
  }
  if (idx < 0) {
    seq = feedSeq;
    idx = current ? seq.findIndex((x) => x.route === current) : -1;
  }

  const metaStory = current ? feedByRoute.get(current) : undefined;
  const rawSection = (metaStory?.section || metaStory?.sections?.[0] || '').trim();
  const sectionLabel = rawSection ? (labels.get(rawSection) ?? rawSection) : '';
  const matchSeq = idx >= 0 ? seq.at(idx) : undefined;
  const dek = (metaStory?.dek || matchSeq?.dek || '').trim();

  const prev = idx > 0 ? seq.at(idx - 1) : undefined;
  const next = idx >= 0 && idx < seq.length - 1 ? seq.at(idx + 1) : undefined;

  const pinnedRevMatch = /\/v([1-9]\d*)$/.exec((currentPage ?? '').trim());
  const pinnedRev = pinnedRevMatch ? Number(pinnedRevMatch[1]) : 0;
  const latestFeedRev = metaStory?.latest_revision ?? 0;
  const allowFeedFallback = pinnedRev === 0 || latestFeedRev === 0 || pinnedRev >= latestFeedRev;
  const effectivePublishedAt = publishedAt || (allowFeedFallback ? (metaStory?.updated_at ?? '') : '');

  return {
    index: idx,
    count: idx >= 0 ? seq.length : 0,
    prevRoute: prev?.route ?? '',
    prevPage: prev?.page ?? '',
    prevTitle: prev?.title ?? '',
    prevLabel: prev ? clipAxisTitle(prev.title, 'Previous story') : '',
    nextRoute: next?.route ?? '',
    nextPage: next?.page ?? '',
    nextTitle: next?.title ?? '',
    nextLabel: next ? clipAxisTitle(next.title, 'Next story') : '',
    sectionLabel,
    dek,
    publishedLabel: formatPublishedDate(effectivePublishedAt),
    publishedAge: formatRelativeAge(effectivePublishedAt, nowMs),
  };
}

function wordsOf(s: string): string[] {
  const out: string[] = [];
  for (const w of s.toLowerCase().match(WORD) ?? []) {
    if (w.length >= 3 && !STOP.has(w)) out.push(w);
  }
  return out;
}

const titleKey = (s: string): string => s.toLowerCase().replace(NON_WORD, ' ').trim();

function formatClipDuration(start: number, end: number): string {
  const sec = Math.max(0, Math.round(end - start));
  if (!Number.isFinite(sec) || sec <= 0) return '';
  const m = Math.floor(sec / 60);
  const s = sec % 60;
  return `${m}:${s < 10 ? '0' : ''}${s}`;
}

export function relatedStories(
  currentRoute: string,
  currentTitle: string,
  refs: NavReference[] | null,
  front?: NavFrontFeed | null,
  category?: NavFrontFeed | null,
  clips?: NavClipFeed | null,
  limit = 4,
): RelatedStory[] {
  const cap = Math.max(0, Math.min(8, limit));
  if (cap === 0) return [];

  const selfRoute = canonicalStoryRoute(currentRoute);
  const selfTitleKey = titleKey(currentTitle ?? '');
  const labels = sectionLabelMap(front, category);

  // Index podcast clips by canonical route and normalized title.
  const clipByRoute = new Map<string, { show: string; length: string }>();
  const clipByTitle = new Map<string, { show: string; length: string }>();
  for (const c of clips?.clips ?? []) {
    if (!c.clip_id?.trim() || !/^https?:\/\//i.test(c.audio_url ?? '')) continue;
    const note = { show: clean(c.show ?? ''), length: formatClipDuration(c.start ?? 0, c.end ?? 0) };
    const r = canonicalStoryRoute(c.story?.route ?? '');
    if (r && !clipByRoute.has(r)) clipByRoute.set(r, note);
    const tk = titleKey(c.story?.title ?? '');
    if (tk && !clipByTitle.has(tk)) clipByTitle.set(tk, note);
  }

  // Gather candidate stories from front + category feeds.
  type Candidate = {
    route: string;
    page: string;
    title: string;
    dek: string;
    sections: string[];
    sectionLabel: string;
    entities: string[];
    imageUrl: string;
    imageAlt: string;
    imageCredit: string;
    rank: number;
  };
  const candidates: Candidate[] = [];
  const candidateByRoute = new Map<string, Candidate>();
  for (const feed of [front, category]) {
    for (const s of feed?.stories ?? []) {
      const bare = canonicalStoryRoute(s.route?.bare ?? '');
      const title = clean(s.title ?? '');
      if (!bare || !title || candidateByRoute.has(bare)) continue;
      const rev = verifiedRevision(bare, s.route?.permalink ?? '', s.latest_revision ?? 0);
      const secs = Array.from(
        new Set(
          [s.section ?? '', ...(s.sections ?? [])]
            .map((x) => x.trim())
            .filter(Boolean),
        ),
      );
      const primarySec = secs[0] ?? '';
      const art = storyImage(s.image_url, s.image_alt, s.image_provenance);
      const item: Candidate = {
        route: bare,
        page: pageFor(bare, rev),
        title,
        dek: cleanExcerpt(s.dek ?? ''),
        sections: secs,
        sectionLabel: primarySec ? (labels.get(primarySec) ?? primarySec) : '',
        entities: (s.entities ?? []).map((e) => (e.label ?? '').trim().toLowerCase()).filter(Boolean),
        imageUrl: art?.url ?? '',
        imageAlt: art?.alt ?? '',
        imageCredit: art?.credit ?? '',
        rank: candidates.length,
      };
      candidates.push(item);
      candidateByRoute.set(bare, item);
    }
  }

  const out: RelatedStory[] = [];
  const seen = new Set<string>();
  if (selfRoute) seen.add(selfRoute);

  const labelFor = (route: string, title: string, sectionLabel: string): string => {
    const clip = clipByRoute.get(route) ?? clipByTitle.get(titleKey(title));
    if (clip && clip.show) {
      return ['PODCAST', clip.show.toUpperCase(), clip.length].filter(Boolean).join(' · ');
    }
    return sectionLabel ? `RELATED STORY · ${sectionLabel.toUpperCase()}` : 'RELATED STORY';
  };

  // 1. Server-supplied kind='related' story references come first.
  for (const ref of refs ?? []) {
    if (out.length >= cap) break;
    if (ref?.kind !== 'related' || ref.target_kind !== 'story') continue;
    const bare = canonicalStoryRoute(ref.route ?? '');
    if (!bare || seen.has(bare)) continue;
    const existing = candidateByRoute.get(bare);
    const title = clean(ref.title ?? '') || existing?.title || '';
    if (!title || (selfTitleKey && titleKey(title) === selfTitleKey)) continue;
    seen.add(bare);
    const rawRefRoute = (ref.route ?? '').trim();
    const pinnedRefPage = /^\/pub\/texture\/[A-Za-z0-9._-]+\/v[1-9][0-9]*$/.test(rawRefRoute) ? rawRefRoute : bare;
    out.push({
      route: bare,
      page: existing?.page ?? pinnedRefPage,
      title,
      dek: cleanExcerpt(ref.excerpt ?? '') || existing?.dek || '',
      metaLabel: labelFor(bare, title, existing?.sectionLabel ?? ''),
      imageUrl: existing?.imageUrl ?? '',
      imageAlt: existing?.imageAlt ?? '',
      imageCredit: existing?.imageCredit ?? '',
    });
  }

  if (out.length >= cap || candidates.length === 0) return out;

  // 2. Local topical ranking ported from Exact 2's radio-related.ts.
  const currentSections = new Set<string>();
  const currentEntities = new Set<string>();
  const currentCandidate = selfRoute ? candidateByRoute.get(selfRoute) : undefined;
  for (const it of candidates) {
    if (it.route !== selfRoute && (!selfTitleKey || titleKey(it.title) !== selfTitleKey)) continue;
    for (const sec of it.sections) currentSections.add(sec);
    for (const ent of it.entities) currentEntities.add(ent);
  }
  const currentTokens = new Set<string>([
    ...wordsOf(currentTitle ?? ''),
    ...wordsOf(currentCandidate?.dek ?? ''),
  ]);

  const scored: { item: Candidate; score: number }[] = [];
  for (const item of candidates) {
    if (seen.has(item.route)) continue;
    if (selfTitleKey && titleKey(item.title) === selfTitleKey) continue;
    const sameSection = item.sections.some((sec) => currentSections.has(sec));
    const sharedEntities = item.entities.filter((ent) => currentEntities.has(ent)).length;
    const itemTokens = new Set<string>([...wordsOf(item.title), ...wordsOf(item.dek)]);
    const shared = [...currentTokens].filter((w) => itemTokens.has(w));
    const strong = sameSection || sharedEntities > 0 || shared.length >= 2 || (shared.length === 1 && shared[0].length >= 6);
    if (!strong) continue;
    scored.push({
      item,
      score: (sameSection ? 10 : 0) + sharedEntities * 6 + shared.length * 3,
    });
  }
  scored.sort((a, b) => b.score - a.score || a.item.rank - b.item.rank);

  for (const { item } of scored) {
    if (out.length >= cap) break;
    seen.add(item.route);
    out.push({
      route: item.route,
      page: item.page,
      title: item.title,
      dek: item.dek,
      metaLabel: labelFor(item.route, item.title, item.sectionLabel),
      imageUrl: item.imageUrl,
      imageAlt: item.imageAlt,
      imageCredit: item.imageCredit,
    });
  }

  return out;
}

function safeHttpsUrl(raw: string | null | undefined): string {
  const s = (raw ?? '').trim();
  if (!s) return '';
  try {
    const u = new URL(s);
    return u.protocol === 'https:' && !u.username && !u.password ? u.href : '';
  } catch {
    return '';
  }
}

function trimQuoteMarks(raw: string): string {
  let s = clean(raw ?? '');
  while (s.length >= 2) {
    const first = s.charAt(0);
    const last = s.charAt(s.length - 1);
    const paired =
      (first === '"' && last === '"') ||
      (first === '“' && last === '”') ||
      (first === '“' && last === '"') ||
      (first === '"' && last === '”') ||
      (first === "'" && last === "'") ||
      (first === '‘' && last === '’');
    if (!paired) break;
    s = s.slice(1, -1).trim();
  }
  return s;
}

/** Playable "Hear it" podcast clips matching the current story's canonical bare route, best-first, deduped, capped at limit. */
export function storyHearIt(bareRoute: string, clips?: NavClipFeed | null, limit = 3): HearItClip[] {
  const target = canonicalStoryRoute(bareRoute);
  const cap = Math.max(0, Math.min(10, limit));
  if (!target || cap === 0) return [];

  const seen = new Set<string>();
  const out: HearItClip[] = [];

  for (const clip of clips?.clips ?? []) {
    if (out.length >= cap) break;
    const clipID = (clip.clip_id ?? '').trim();
    if (!clipID || seen.has(clipID)) continue;
    const audioUrl = safeHttpsUrl(clip.audio_url);
    if (!audioUrl) continue;
    const start = clip.start;
    const end = clip.end;
    if (
      typeof start !== 'number' ||
      typeof end !== 'number' ||
      !Number.isFinite(start) ||
      !Number.isFinite(end) ||
      start < 0 ||
      end <= start
    ) {
      continue;
    }
    const route = canonicalStoryRoute(clip.story?.route ?? '');
    if (route !== target) continue;

    seen.add(clipID);
    const show = clean(clip.show ?? '');
    const episode = clean(clip.episode_title ?? '');
    const quote = trimQuoteMarks(clip.quote ?? '');
    const length = formatClipDuration(start, end) || '0:01';
    const feedUrl = safeHttpsUrl(clip.feed_url);
    const episodeGuid = (clip.episode_guid ?? '').trim();
    const epKey = feedUrl ? episodeKey(feedUrl, episodeGuid || audioUrl) : '';
    const durationSeconds =
      typeof clip.duration_seconds === 'number' && Number.isFinite(clip.duration_seconds) && clip.duration_seconds > 0
        ? clip.duration_seconds
        : Math.round(end - start);
    const raw = JSON.stringify(clip);
    const record = playableClip(raw) !== null ? raw : `episode:${audioUrl}`;
    const storyTitle = clean(clip.story?.title ?? '');
    const track: HearItTrack = {
      imageUrl: '',
      imageAlt: '',
      imageCredit: '',
      id: clipID,
      title: storyTitle || episode || show || 'Podcast clip',
      dek: quote,
      route: target,
      clipVersion: typeof clip.story?.version === 'number' && Number.isFinite(clip.story.version) ? clip.story.version : 0,
      articleRevision: 0,
      show,
      episodeTitle: episode,
      quote,
      record,
      start,
      end,
      durationSeconds,
    };

    out.push({
      clipID,
      quote,
      show,
      episode,
      length,
      audioUrl,
      feedUrl,
      episodeGuid,
      episodeKey: epKey,
      start,
      end,
      durationSeconds,
      record,
      track,
    });
  }

  return out;
}

const COLLAPSED_REFS = 6;
const CITED_FIRST = 4;

function choirStoryRouteOfUrl(rawUrl: string): string {
  const m = /^https:\/\/(?:www\.)?choir\.news(\/pub\/texture\/[^?#]*)/i.exec((rawUrl ?? '').trim());
  if (!m) return '';
  try {
    return canonicalStoryRoute(decodeURIComponent(m[1]));
  } catch {
    return '';
  }
}

function relatedEyebrow(metaLabel: string): string {
  const cleanMeta = clean(metaLabel ?? '').toUpperCase();
  if (!cleanMeta) return 'RELATED STORY';
  if (cleanMeta.startsWith('RELATED STORY')) return cleanMeta;
  if (cleanMeta.startsWith('PODCAST · ')) return `RELATED STORY · ${cleanMeta.slice('PODCAST · '.length)}`;
  return `RELATED STORY · ${cleanMeta}`;
}

/** Merges cited sources and related stories into one deduplicated, balanced list (first 6 rows show up to 4 cited + at least 2 related). */
export function storyRefs(sources: SourceInput[] | null, related: RelatedStory[] | null): UnifiedRef[] {
  const relByRoute = new Map<string, RelatedStory>();
  for (const r of related ?? []) {
    const bare = canonicalStoryRoute(r.route);
    if (bare && !relByRoute.has(bare)) relByRoute.set(bare, r);
  }

  const cited: UnifiedRef[] = [];
  const seenRoutes = new Set<string>();
  const seenUrls = new Set<string>();

  for (const s of sources ?? []) {
    const url = safeHttpsUrl(s.url);
    if (!url) continue;
    const nums = clean(s.numbers ?? '');
    const prefix = nums ? `${nums} · ` : '';
    const storyRoute = choirStoryRouteOfUrl(url);

    if (storyRoute) {
      if (seenRoutes.has(storyRoute)) continue;
      seenRoutes.add(storyRoute);
      const overlap = relByRoute.get(storyRoute);
      const eyebrow = overlap ? `${prefix}CITED STORY · RELATED` : `${prefix}CITED STORY`;
      cited.push({
        key: `story:${storyRoute}`,
        kind: 'story',
        eyebrow,
        title: clean(s.title ?? '') || overlap?.title || storyRoute,
        excerpt: cleanExcerpt(s.excerpt ?? '') || overlap?.dek || '',
        url: '',
        route: storyRoute,
        page: overlap?.page || storyRoute,
        imageUrl: overlap?.imageUrl ?? '',
        imageAlt: overlap?.imageAlt ?? '',
        imageCredit: overlap?.imageCredit ?? '',
      });
      continue;
    }

    const urlNorm = url.toLowerCase();
    if (seenUrls.has(urlNorm)) continue;
    seenUrls.add(urlNorm);
    const bareHost = hostKey(s.host || '').toUpperCase();
    const eyebrow = bareHost ? `${prefix}SOURCE · ${bareHost}` : `${prefix}SOURCE`;
    cited.push({
      key: `ext:${url}`,
      kind: 'external',
      eyebrow,
      title: clean(s.title ?? '') || bareHost || url,
      excerpt: cleanExcerpt(s.excerpt ?? ''),
      url,
      route: '',
      page: '',
      imageUrl: '',
      imageAlt: '',
      imageCredit: '',
    });
  }

  const relOnly: UnifiedRef[] = [];
  for (const r of related ?? []) {
    const bare = canonicalStoryRoute(r.route);
    if (!bare || seenRoutes.has(bare)) continue;
    seenRoutes.add(bare);
    relOnly.push({
      key: `story:${bare}`,
      kind: 'story',
      eyebrow: relatedEyebrow(r.metaLabel),
      title: clean(r.title ?? ''),
      excerpt: cleanExcerpt(r.dek ?? ''),
      url: '',
      route: bare,
      page: r.page || bare,
      imageUrl: r.imageUrl ?? '',
      imageAlt: r.imageAlt ?? '',
      imageCredit: r.imageCredit ?? '',
    });
  }

  let c = Math.min(cited.length, CITED_FIRST);
  const relCount = Math.min(relOnly.length, COLLAPSED_REFS - c);
  c = Math.min(cited.length, COLLAPSED_REFS - relCount);

  return [
    ...cited.slice(0, c),
    ...relOnly.slice(0, relCount),
    ...cited.slice(c),
    ...relOnly.slice(relCount),
  ];
}

/** Builds latest-first verified version rows (never fabricating missing gap revisions). */
export function storyVersions(
  currentRevision: number,
  latestRevision: number,
  publishedLabel: string,
  steps: VersionStepInput[] | null,
): StoryVersionRow[] {
  if (!Number.isSafeInteger(currentRevision) || currentRevision < 1) return [];

  let latest = Math.max(currentRevision, Number.isSafeInteger(latestRevision) ? latestRevision : 0);
  const byNumber = new Map<number, { route: string; subline: string; current: boolean }>();
  byNumber.set(currentRevision, { route: '', subline: clean(publishedLabel ?? ''), current: true });

  for (const step of steps ?? []) {
    const num = step?.number;
    const route = (step?.route ?? '').trim();
    if (!Number.isSafeInteger(num) || num < 1 || !route || byNumber.has(num)) continue;
    if (num > latest) latest = num;
    byNumber.set(num, { route, subline: '', current: false });
  }

  return Array.from(byNumber.entries())
    .sort((a, b) => b[0] - a[0])
    .map(([num, info]) => ({
      number: num,
      route: info.route,
      label: num === latest ? `Version ${num} · Latest` : `Version ${num}`,
      subline: info.subline,
      current: info.current,
    }));
}
