// Failure list for Story Viewer navigation (swipe prev/next) and related stories:
//  N1 Route normalization: strips pub:, leading/trailing slashes and /vN version suffixes; rejects unsafe routes.
//  N2 Sequence priority: resolves neighbors from current Paper listings first, then story Radio tracks (skipping youtube/episode), then front feed.
//  N3 Boundaries & metadata: first/last/missing stories handle empty neighbors cleanly; extracts clipped labels (<=24 chars), section label, dek and date.
//  N4 Swipe math: horizontal lock requires >8pt and |dx|>|dy|; rubber-bands at 0.35x on missing sides; commits past 25% width or 600 pt/s.
//  R1 Related exclusion & dedupe: excludes current story (versioned or title-matched) and deduplicates across references, front and category.
//  R2 Ranking: keeps server kind='related' stories first, then ranks local candidates by section (+10), shared entities (+6) and content tokens (+3).
//  R3 Annotation & artwork: annotates matched podcast clips with show and duration, else section; preserves verified artwork.
//  R4 Safety: rejects malformed/unsafe routes and non-story references.
import { expect, test } from 'bun:test';
import {
  axisCommitDirection,
  axisLocks,
  axisPanDx,
  canonicalStoryRoute,
  clipAxisTitle,
  formatPublishedDate,
  relatedStories,
  storyNavigation,
} from './reader-nav.ts';

const mkStory = (
  slug: string,
  title: string,
  opts: {
    dek?: string;
    section?: string;
    sections?: string[];
    entities?: { id: string; label: string }[];
    rev?: number;
    imageUrl?: string;
    imageAlt?: string;
  } = {},
) => ({
  title,
  dek: opts.dek ?? '',
  section: opts.section ?? '',
  sections: opts.sections ?? null,
  entities: opts.entities ?? null,
  latest_revision: opts.rev ?? 2,
  image_url: opts.imageUrl ?? null,
  image_alt: opts.imageAlt ?? null,
  image_provenance: opts.imageUrl ? { ai_generated: true } : null,
  route: {
    bare: `/pub/texture/${slug}`,
    permalink: `/pub/texture/${slug}/v${opts.rev ?? 2}`,
  },
});

const mkTrack = (slug: string, title: string, opts: { dek?: string; rev?: number; record?: string } = {}) => ({
  route: `/pub/texture/${slug}`,
  title,
  dek: opts.dek ?? '',
  articleRevision: opts.rev ?? 2,
  record: opts.record ?? '',
});

test('N1: canonicalStoryRoute normalizes pub:, slashes and revision suffixes and rejects unsafe paths', () => {
  expect(canonicalStoryRoute('/pub/texture/harbor-fire/v4')).toBe('/pub/texture/harbor-fire');
  expect(canonicalStoryRoute('pub:/pub/texture/harbor-fire/v12')).toBe('/pub/texture/harbor-fire');
  expect(canonicalStoryRoute('pub:pub/texture/harbor-fire/')).toBe('/pub/texture/harbor-fire');
  expect(canonicalStoryRoute('/pub/texture/harbor-fire')).toBe('/pub/texture/harbor-fire');
  expect(canonicalStoryRoute('javascript:alert(1)')).toBe('');
  expect(canonicalStoryRoute('/pub/texture/../etc')).toBe('');
  expect(canonicalStoryRoute('https://evil.example/pub/texture/x')).toBe('');
  expect(canonicalStoryRoute('')).toBe('');
});

test('N2: storyNavigation resolves prev/next from listings, falls back to story tracks and skips non-story items', () => {
  const listings = [
    mkTrack('alpha', 'Alpha summit begins in Geneva with delegates', { dek: 'Talks open.', rev: 3 }),
    mkTrack('beta', 'Beta rail corridor opens', { dek: 'High-speed line launches.', rev: 5 }),
    mkTrack('gamma', 'Gamma power grid upgrade', { dek: 'New batteries online.', rev: 1 }),
  ];
  const feed = {
    sections: [{ id: 'world', label: 'World' }, { id: 'tech', label: 'Technology' }],
    stories: [
      mkStory('alpha', 'Alpha summit begins in Geneva with delegates', { section: 'world', dek: 'Talks open.', rev: 3 }),
      mkStory('beta', 'Beta rail corridor opens', { section: 'tech', dek: 'High-speed line launches.', rev: 5 }),
      mkStory('gamma', 'Gamma power grid upgrade', { section: 'tech', dek: 'New batteries online.', rev: 1 }),
    ],
  };

  const mid = storyNavigation('/pub/texture/beta/v5', listings, [], feed, { stories: [] }, '2026-12-27T20:00:00Z');
  expect(mid.index).toBe(1);
  expect(mid.count).toBe(3);
  expect(mid.prevRoute).toBe('/pub/texture/alpha');
  expect(mid.prevPage).toBe('/pub/texture/alpha/v3');
  expect(mid.prevLabel).toBe(clipAxisTitle('Alpha summit begins in Geneva with delegates', 'Previous story'));
  expect(mid.prevLabel.length).toBeLessThanOrEqual(24);
  expect(mid.nextRoute).toBe('/pub/texture/gamma');
  expect(mid.nextPage).toBe('/pub/texture/gamma/v1');
  expect(mid.nextLabel).toBe('Gamma power grid upgrade');
  expect(mid.sectionLabel).toBe('Technology');
  expect(mid.dek).toBe('High-speed line launches.');
  expect(mid.publishedLabel).toBe('Dec 27, 2026');

  // Falls back to tracks when listings do not contain the story, skipping youtube/episode records.
  const tracks = [
    mkTrack('one', 'First story', { rev: 1 }),
    { route: 'https://youtube.com/watch?v=123', title: 'Video', dek: '', articleRevision: 0, record: 'youtube:123' },
    mkTrack('two', 'Second story', { rev: 4 }),
    { route: 'https://feeds.example/ep.xml', title: 'Podcast ep', dek: '', articleRevision: 0, record: 'episode:ep1' },
    mkTrack('three', 'Third story', { rev: 2 }),
  ];
  const fromTracks = storyNavigation('/pub/texture/two/v4', [], tracks, { stories: [] }, { stories: [] }, '');
  expect(fromTracks.index).toBe(1);
  expect(fromTracks.count).toBe(3);
  expect(fromTracks.prevRoute).toBe('/pub/texture/one');
  expect(fromTracks.nextRoute).toBe('/pub/texture/three');
});

test('N3: storyNavigation handles boundaries and missing stories cleanly', () => {
  const listings = [
    mkTrack('first', 'First story', { rev: 1 }),
    mkTrack('last', 'Last story', { rev: 2 }),
  ];
  const atStart = storyNavigation('/pub/texture/first', listings, [], { stories: [] }, { stories: [] }, '');
  expect(atStart.index).toBe(0);
  expect(atStart.prevPage).toBe('');
  expect(atStart.nextPage).toBe('/pub/texture/last/v2');

  const atEnd = storyNavigation('/pub/texture/last/v2', listings, [], { stories: [] }, { stories: [] }, '');
  expect(atEnd.index).toBe(1);
  expect(atEnd.prevPage).toBe('/pub/texture/first/v1');
  expect(atEnd.nextPage).toBe('');

  const missing = storyNavigation('/pub/texture/unknown', listings, [], { stories: [] }, { stories: [] }, 'bad-date');
  expect(missing.index).toBe(-1);
  expect(missing.count).toBe(0);
  expect(missing.prevPage).toBe('');
  expect(missing.nextPage).toBe('');
  expect(missing.publishedLabel).toBe('');
  expect(formatPublishedDate('2026-01-05T12:00:00Z')).toBe('Jan 5, 2026');
});

test('N4: swipe gesture helpers enforce horizontal lock, boundary rubber-band and commit thresholds', () => {
  expect(axisLocks(false, 4, 2)).toBe(false);
  expect(axisLocks(false, 10, 12)).toBe(false);
  expect(axisLocks(false, 10, 4)).toBe(true);
  expect(axisLocks(true, 1, 20)).toBe(true);

  expect(axisPanDx(false, true, 100, 390)).toBeCloseTo(35, 5);
  expect(axisPanDx(true, false, -100, 390)).toBeCloseTo(-35, 5);
  expect(axisPanDx(true, true, 120, 390)).toBe(120);
  expect(axisPanDx(true, true, 500, 390)).toBe(390);

  expect(axisCommitDirection(110, 0, 390, true, true)).toBe(-1); // swipe right -> prev
  expect(axisCommitDirection(-110, 0, 390, true, true)).toBe(1); // swipe left -> next
  expect(axisCommitDirection(40, 700, 390, true, true)).toBe(-1); // flick right -> prev
  expect(axisCommitDirection(-40, -700, 390, true, true)).toBe(1); // flick left -> next
  expect(axisCommitDirection(40, 100, 390, true, true)).toBe(0); // below threshold
  expect(axisCommitDirection(150, 800, 390, false, true)).toBe(0); // no prev boundary
  expect(axisCommitDirection(-150, -800, 390, true, false)).toBe(0); // no next boundary
});

test('R1-R4: relatedStories ranks by section, entities and tokens, merges server refs, annotates clips and rejects unsafe routes', () => {
  const front = {
    sections: [
      { id: 'science', label: 'Science' },
      { id: 'world', label: 'World' },
      { id: 'sports', label: 'Sports' },
    ],
    stories: [
      mkStory('fusion-milestone', 'Fusion reactor achieves net energy milestone', {
        section: 'science',
        dek: 'Plasma confinement holds steady at ITER.',
        entities: [{ id: 'e1', label: 'ITER' }, { id: 'e2', label: 'Plasma' }],
        rev: 4,
      }),
      mkStory('iter-magnets', 'Superconducting magnets arrive at ITER facility', {
        section: 'science',
        dek: 'New coils prepare for plasma experiments.',
        entities: [{ id: 'e1', label: 'ITER' }],
        rev: 2,
        imageUrl: 'https://choir.news/media/iter.jpg',
        imageAlt: 'ITER hall',
      }),
      mkStory('fusion-budget', 'Lawmakers weigh fusion reactor funding bill', {
        section: 'world',
        dek: 'Energy committee debates research grants.',
        rev: 3,
      }),
      mkStory('telescope-launch', 'Deep space telescope begins infrared survey', {
        section: 'science',
        dek: 'First light images arrive next month.',
        rev: 1,
      }),
      mkStory('soccer-final', 'City club wins championship final in overtime', {
        section: 'sports',
        dek: 'Striker scores twice in extra time.',
        rev: 1,
      }),
    ],
  };

  const clips = {
    generated_at: '2026-12-30T00:00:00Z',
    clips: [
      {
        clip_id: 'clip-iter',
        story: { route: '/pub/texture/iter-magnets', version: 2, title: 'Superconducting magnets arrive at ITER facility' },
        show: 'Science Friday',
        episode_title: 'Fusion Update',
        audio_url: 'https://media.example/iter.mp3',
        duration_seconds: 1200,
        start: 10,
        end: 145,
        quote: 'Magnets installed.',
      },
    ],
  };

  const serverRefs = [
    {
      kind: 'related',
      target_kind: 'story',
      route: '/pub/texture/reactor-materials',
      title: 'Tungsten wall tests complete',
      excerpt: 'Heat shield survives test run.',
    },
    // Unsafe route must be rejected
    {
      kind: 'related',
      target_kind: 'story',
      route: '/pub/texture/../secret',
      title: 'Bad route',
      excerpt: 'Should never appear.',
    },
    // Duplicate of current story must be excluded
    {
      kind: 'related',
      target_kind: 'story',
      route: '/pub/texture/fusion-milestone/v4',
      title: 'Fusion reactor achieves net energy milestone',
    },
    // External non-story ref is not a related story card
    {
      kind: 'cited',
      target_kind: 'external',
      url: 'https://example.org/paper',
      title: 'External journal',
    },
  ];

  const rows = relatedStories(
    '/pub/texture/fusion-milestone/v4',
    'Fusion reactor achieves net energy milestone',
    serverRefs,
    front,
    { stories: [] },
    clips,
    4,
  );

  // Server related comes first, then local ranked: iter-magnets (section+entity+tokens), telescope-launch (section), fusion-budget (tokens).
  // soccer-final is unrelated and excluded.
  expect(rows.map(r => r.route)).toEqual([
    '/pub/texture/reactor-materials',
    '/pub/texture/iter-magnets',
    '/pub/texture/telescope-launch',
    '/pub/texture/fusion-budget',
  ]);
  expect(rows[0]).toMatchObject({
    route: '/pub/texture/reactor-materials',
    page: '/pub/texture/reactor-materials',
    title: 'Tungsten wall tests complete',
    dek: 'Heat shield survives test run.',
    metaLabel: 'RELATED STORY',
  });
  // Podcast clip annotation + verified artwork on iter-magnets
  expect(rows[1].metaLabel).toBe('PODCAST · SCIENCE FRIDAY · 2:15');
  expect(rows[1].page).toBe('/pub/texture/iter-magnets/v2');
  expect(rows[1].imageUrl).toBe('https://choir.news/media/iter.jpg');
  expect(rows[1].imageAlt).toBe('ITER hall');
  expect(rows[1].imageCredit).toBe('AI illustration');
  expect(rows[2].metaLabel).toBe('RELATED STORY · SCIENCE');
  expect(rows[3].metaLabel).toBe('RELATED STORY · WORLD');
});
