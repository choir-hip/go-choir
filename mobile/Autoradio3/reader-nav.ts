// Pure Story Viewer navigation (swipe prev/next across the current Autopaper
// edition or Autoradio queue) and Related Stories selection (ported from
// Exact 2's radio-related.ts and axis.contract).
import { storyImage } from '../AutoradioLab/artwork.ts';
import { clean, cleanExcerpt } from '../AutoradioLab/reader-source-text.ts';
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
  image_url?: string | null;
  image_alt?: string | null;
  image_provenance?: unknown;
  route: { bare: string; permalink: string };
};

type NavFrontFeed = {
  sections?: { id: string; label: string }[] | null;
  stories: NavFrontStory[];
};

type NavClip = {
  clip_id: string;
  story: { route: string; version: number; title: string };
  show: string;
  audio_url: string;
  start: number;
  end: number;
};

type NavClipFeed = {
  clips: NavClip[];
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
    publishedLabel: formatPublishedDate(publishedAt),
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
