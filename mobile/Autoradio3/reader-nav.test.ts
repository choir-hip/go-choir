// Failure list for Story Viewer navigation (swipe prev/next), related stories, Hear It clips, unified refs, and versions:
//  N1 Route normalization: strips pub:, leading/trailing slashes and /vN version suffixes; rejects unsafe routes.
//  N2 Sequence priority: resolves neighbors from current Paper listings first, then story Radio tracks (skipping youtube/episode), then front feed.
//  N3 Boundaries & metadata: first/last/missing stories handle empty neighbors cleanly; extracts clipped labels (<=24 chars), section label, dek and date.
//  N4 Swipe math: horizontal lock requires >8pt and |dx|>|dy|; rubber-bands at 0.35x on missing sides; commits past 25% width or 600 pt/s.
//  R1 Related exclusion & dedupe: excludes current story (versioned or title-matched) and deduplicates across references, front and category.
//  R2 Ranking: keeps server kind='related' stories first, then ranks local candidates by section (+10), shared entities (+6) and content tokens (+3).
//  R3 Annotation & artwork: annotates matched podcast clips with show and duration, else section; preserves verified artwork.
//  R4 Safety: rejects malformed/unsafe routes and non-story references.
//  H1 Hear It matching & cap: matches canonical bare story route (with or without /vN), preserves server best-first order, dedupes clip_id, caps at 3.
//  H2 Hear It validation & formatting: rejects missing clip_id, non-https audio_url, invalid start/end ranges; strips outer quotes; formats m:ss length; preserves feed_url & episode_guid.
//  U1 Unified refs labeling & dedupe: labels external sources `N · SOURCE · HOST`, cited stories `N · CITED STORY`, overlapping cited+related stories once as `N · CITED STORY · RELATED`, and related stories `RELATED STORY` (preserving show/section context).
//  U2 Unified refs balanced preview: places up to 4 cited items then at least 2 related stories in the first 6 collapsed rows, followed by remaining cited then remaining related.
//  V1 Versions ordering & gap preservation: orders latest-first, marks latest with `Version N · Latest`, marks current as `Viewing`, never fabricates missing intermediate revisions, and still shows single-version stories cleanly.
import { expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import {
  axisCommitDirection,
  axisLocks,
  axisPanDx,
  canonicalStoryRoute,
  clipAxisTitle,
  formatPublishedDate,
  relatedStories,
  storyHearIt,
  storyNavigation,
  storyRefs,
  storyVersions,
  formatRelativeAge,
  editionVersionLabel,
  paperFreshness,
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

test('H1-H2: storyHearIt matches bare route, keeps server order, dedupes, caps at 3, validates audio/range and preserves feed/guid', () => {
  const validFp = {
    version: 1,
    head: Buffer.from([1, 8, 0, 120, ...new Array(120 * 8).fill(7)]).toString('base64'),
    tail: Buffer.from([1, 8, 0, 120, ...new Array(120 * 8).fill(9)]).toString('base64'),
    head_at: 10,
    tail_at: 76,
    start: 10,
    end: 88,
    file_bytes: 500000,
    file_seconds: 1200,
    first_frame_offset: 0,
    bitrate_kbps: 128,
    seekable_by_bitrate: true,
  };
  const clipFeed = {
    generated_at: '2026-12-30T00:00:00Z',
    clips: [
      // Valid #1 (with /v3 suffix on clip route, surrounding quotes, feed_url + episode_guid + usable fingerprint)
      {
        clip_id: 'clip-a',
        story: { route: '/pub/texture/harbor-fire/v3', version: 3, title: 'Harbor fire report' },
        show: 'Coastal Dispatch',
        episode_title: 'Morning Briefing',
        audio_url: 'https://cdn.example/ep1.mp3',
        feed_url: 'https://feeds.example/coastal.xml',
        episode_guid: 'guid-ep-1',
        duration_seconds: 1800,
        start: 10,
        end: 88,
        quote: '  “Crews contained the blaze before dawn.”  ',
        fingerprint: validFp,
      },
      // Duplicate clip_id must be skipped
      {
        clip_id: 'clip-a',
        story: { route: '/pub/texture/harbor-fire', version: 3, title: 'Harbor fire report' },
        show: 'Duplicate Show',
        episode_title: 'Dup',
        audio_url: 'https://cdn.example/ep1.mp3',
        duration_seconds: 1800,
        start: 10,
        end: 88,
        quote: 'Duplicate',
      },
      // Invalid: non-https audio_url must be rejected
      {
        clip_id: 'clip-http',
        story: { route: '/pub/texture/harbor-fire', version: 3, title: 'Harbor fire report' },
        show: 'Insecure Show',
        episode_title: 'Ep',
        audio_url: 'http://cdn.example/insecure.mp3',
        duration_seconds: 600,
        start: 5,
        end: 45,
        quote: 'Http audio.',
      },
      // Invalid: end <= start must be rejected
      {
        clip_id: 'clip-bad-range',
        story: { route: '/pub/texture/harbor-fire', version: 3, title: 'Harbor fire report' },
        show: 'Bad Range',
        episode_title: 'Ep',
        audio_url: 'https://cdn.example/bad.mp3',
        duration_seconds: 600,
        start: 50,
        end: 50,
        quote: 'Zero length.',
      },
      // Invalid: empty clip_id must be rejected
      {
        clip_id: '   ',
        story: { route: '/pub/texture/harbor-fire', version: 3, title: 'Harbor fire report' },
        show: 'No ID',
        episode_title: 'Ep',
        audio_url: 'https://cdn.example/noid.mp3',
        duration_seconds: 600,
        start: 0,
        end: 30,
        quote: 'No id.',
      },
      // Unrelated story must be skipped
      {
        clip_id: 'clip-other',
        story: { route: '/pub/texture/other-story', version: 1, title: 'Other' },
        show: 'Other Show',
        episode_title: 'Ep',
        audio_url: 'https://cdn.example/other.mp3',
        duration_seconds: 600,
        start: 0,
        end: 30,
        quote: 'Other quote.',
      },
      // Valid #2 (no fingerprint -> episode fallback record; no episode_guid -> audioUrl fallback)
      {
        clip_id: 'clip-b',
        story: { route: '/pub/texture/harbor-fire', version: 2, title: 'Harbor fire report' },
        show: 'City Desk',
        episode_title: 'Dockside',
        audio_url: 'https://cdn.example/ep2.mp3',
        feed_url: 'https://feeds.example/city.xml',
        episode_guid: '',
        duration_seconds: 900,
        start: 100,
        end: 155,
        quote: '"Port traffic resumes at noon."',
      },
      // Valid #3
      {
        clip_id: 'clip-c',
        story: { route: '/pub/texture/harbor-fire', version: 2, title: 'Harbor fire report' },
        show: 'Maritime Weekly',
        episode_title: 'Safety Review',
        audio_url: 'https://cdn.example/ep3.mp3',
        feed_url: 'javascript:alert(1)', // unsafe feed_url rejected to ''
        episode_guid: 'guid-3',
        duration_seconds: 1200,
        start: 0,
        end: 65,
        quote: 'Inspectors check the pier.',
      },
      // Valid #4 (should be capped out by default limit=3)
      {
        clip_id: 'clip-d',
        story: { route: '/pub/texture/harbor-fire', version: 2, title: 'Harbor fire report' },
        show: 'Fourth Show',
        episode_title: 'Extra',
        audio_url: 'https://cdn.example/ep4.mp3',
        duration_seconds: 1200,
        start: 0,
        end: 40,
        quote: 'Fourth clip should be excluded.',
      },
    ],
  };

  const rows = storyHearIt('/pub/texture/harbor-fire/v5', clipFeed);
  expect(rows.map((r) => r.clipID)).toEqual(['clip-a', 'clip-b', 'clip-c']);
  expect(rows[0]).toMatchObject({
    clipID: 'clip-a',
    quote: 'Crews contained the blaze before dawn.',
    show: 'Coastal Dispatch',
    episode: 'Morning Briefing',
    length: '1:18',
    audioUrl: 'https://cdn.example/ep1.mp3',
    feedUrl: 'https://feeds.example/coastal.xml',
    episodeGuid: 'guid-ep-1',
    start: 10,
    end: 88,
    durationSeconds: 1800,
  });
  expect(rows[0].record.startsWith('{')).toBe(true);
  expect(rows[0].track.id).toBe('clip-a');
  expect(rows[0].track.record).toBe(rows[0].record);
  expect(rows[0].episodeKey).toContain('pod:');

  expect(rows[1]).toMatchObject({
    clipID: 'clip-b',
    quote: 'Port traffic resumes at noon.',
    length: '0:55',
    feedUrl: 'https://feeds.example/city.xml',
    episodeGuid: '',
    record: 'episode:https://cdn.example/ep2.mp3',
  });
  expect(rows[2]).toMatchObject({
    clipID: 'clip-c',
    length: '1:05',
    feedUrl: '',
    episodeGuid: 'guid-3',
  });
  expect(storyHearIt('javascript:alert(1)', clipFeed)).toEqual([]);
});

test('U1-U2: storyRefs formats eyebrows, dedupes cited+related stories, and balances 4 cited + 2 related in first 6 rows', () => {
  const sources = [
    { numbers: '1', url: 'https://www.in.gov.br/diario/1', host: 'www.in.gov.br', title: 'Official Decree', excerpt: 'Published Monday.' },
    { numbers: '2', url: 'https://agenciabrasil.ebc.com.br/news/2', host: 'agenciabrasil.ebc.com.br', title: 'Agency Dispatch', excerpt: 'Details follow.' },
    { numbers: '3', url: 'https://choir.news/pub/texture/overlap-story', host: 'choir.news', title: 'Overlap Coverage', excerpt: 'Earlier cited story.' },
    { numbers: '4', url: 'https://choir.news/pub/texture/cited-only', host: 'choir.news', title: 'Cited Only Story', excerpt: 'Context piece.' },
    { numbers: '5', url: 'https://reuters.com/world/5', host: 'reuters.com', title: 'Fifth Source', excerpt: 'Should move past first 6.' },
  ];
  const related = [
    { route: '/pub/texture/overlap-story', page: '/pub/texture/overlap-story/v3', title: 'Overlap Coverage', dek: 'Updated dek', metaLabel: 'RELATED STORY · WORLD', imageUrl: 'https://choir.news/img/ov.jpg', imageAlt: 'Overlap', imageCredit: 'Photo' },
    { route: '/pub/texture/rel-1', page: '/pub/texture/rel-1/v2', title: 'Related One', dek: 'First related.', metaLabel: 'PODCAST · SCIENCE FRIDAY · 2:15', imageUrl: '', imageAlt: '', imageCredit: '' },
    { route: '/pub/texture/rel-2', page: '/pub/texture/rel-2/v1', title: 'Related Two', dek: 'Second related.', metaLabel: 'RELATED STORY', imageUrl: '', imageAlt: '', imageCredit: '' },
    { route: '/pub/texture/rel-3', page: '/pub/texture/rel-3/v1', title: 'Related Three', dek: 'Third related.', metaLabel: 'RELATED STORY · TECH', imageUrl: '', imageAlt: '', imageCredit: '' },
  ];

  const unified = storyRefs(sources, related);
  // 5 cited (one overlapped with related) + 3 non-overlapping related = 8 total.
  expect(unified.length).toBe(8);
  // First 6 must contain first 4 cited + first 2 related, then remaining cited (5th) + remaining related (3rd).
  expect(unified.slice(0, 6).map((r) => r.title)).toEqual([
    'Official Decree',
    'Agency Dispatch',
    'Overlap Coverage',
    'Cited Only Story',
    'Related One',
    'Related Two',
  ]);
  expect(unified.slice(6).map((r) => r.title)).toEqual([
    'Fifth Source',
    'Related Three',
  ]);

  expect(unified[0]).toMatchObject({ kind: 'external', eyebrow: '1 · SOURCE · IN.GOV.BR', url: 'https://www.in.gov.br/diario/1' });
  expect(unified[1]).toMatchObject({ kind: 'external', eyebrow: '2 · SOURCE · AGENCIABRASIL.EBC.COM.BR' });
  expect(unified[2]).toMatchObject({
    kind: 'story',
    eyebrow: '3 · CITED STORY · RELATED',
    route: '/pub/texture/overlap-story',
    page: '/pub/texture/overlap-story/v3',
    imageUrl: 'https://choir.news/img/ov.jpg',
  });
  expect(unified[3]).toMatchObject({
    kind: 'story',
    eyebrow: '4 · CITED STORY',
    route: '/pub/texture/cited-only',
    page: '/pub/texture/cited-only',
  });
  expect(unified[4]).toMatchObject({ kind: 'story', eyebrow: 'RELATED STORY · SCIENCE FRIDAY · 2:15' });
  expect(unified[5]).toMatchObject({ kind: 'story', eyebrow: 'RELATED STORY' });

  // Unicode cited story URL (percent-encoded by URL.href) must still classify as an internal story and dedupe with related.
  const unicodeUnified = storyRefs(
    [
      { numbers: '1', url: 'https://choir.news/pub/texture/bolsa-fam%C3%ADlia-2026', host: 'choir.news', title: 'Bolsa Família update', excerpt: 'Earlier dispatch.' },
      { numbers: '2', url: 'https://choir.news/pub/texture/malformed-%E0%A4%A', host: 'choir.news', title: 'Malformed percent', excerpt: 'Should not throw.' },
    ],
    [
      { route: '/pub/texture/bolsa-família-2026', page: '/pub/texture/bolsa-família-2026/v2', title: 'Bolsa Família update', dek: 'Dek', metaLabel: 'RELATED STORY', imageUrl: '', imageAlt: '', imageCredit: '' },
    ],
  );
  expect(unicodeUnified.length).toBe(2);
  expect(unicodeUnified[0]).toMatchObject({
    kind: 'story',
    eyebrow: '1 · CITED STORY · RELATED',
    route: '/pub/texture/bolsa-família-2026',
    page: '/pub/texture/bolsa-família-2026/v2',
  });
  expect(unicodeUnified[1]).toMatchObject({ kind: 'external' });
});

test('V1: storyVersions orders latest-first, preserves gaps, and handles single-version stories', () => {
  const steps = [
    { route: '/pub/texture/compare/v1', label: 'Earlier', number: 1, source: '/pub/texture/compare/v2' },
    { route: '/pub/texture/compare/v4', label: 'Latest', number: 4, source: '/pub/texture/compare/v2' },
  ];
  const rows = storyVersions(2, 4, 'Dec 27, 2026', steps);
  expect(rows.map((r) => r.number)).toEqual([4, 2, 1]); // v3 gap NEVER fabricated
  expect(rows[0]).toEqual({ number: 4, route: '/pub/texture/compare/v4', label: 'Version 4 · Latest', subline: '', current: false });
  expect(rows[1]).toEqual({ number: 2, route: '', label: 'Version 2', subline: 'Dec 27, 2026', current: true });
  expect(rows[2]).toEqual({ number: 1, route: '/pub/texture/compare/v1', label: 'Version 1', subline: '', current: false });

  // Single-version story still displays current row cleanly
  const single = storyVersions(1, 1, 'Dec 30, 2026', []);
  expect(single).toEqual([
    { number: 1, route: '', label: 'Version 1 · Latest', subline: 'Dec 30, 2026', current: true },
  ]);
});

test('T2-T4: formatRelativeAge, editionVersionLabel, storyNavigation publishedAge, and paperFreshness', () => {
  const now = Date.parse('2026-12-31T22:00:00Z');

  expect(formatRelativeAge('', now)).toBe('');
  expect(formatRelativeAge('not-a-date', now)).toBe('');
  expect(formatRelativeAge('2026-12-31T22:01:00Z', now)).toBe('just now'); // slight clock skew
  expect(formatRelativeAge('2026-12-31T21:59:10Z', now)).toBe('just now');
  expect(formatRelativeAge('2026-12-31T21:42:00Z', now)).toBe('18m ago');
  expect(formatRelativeAge('2026-12-31T21:41:59.5Z', now)).toBe('18m ago');
  expect(formatRelativeAge('2026-12-31T23:41:59.12+02:00', now)).toBe('18m ago');
  expect(formatRelativeAge('2026-12-31T16:48:11.523208243Z', now)).toBe('5h ago');
  expect(formatRelativeAge('2026-12-28T22:00:00Z', now)).toBe('3d ago');
  expect(formatRelativeAge('2026-10-15T22:00:00Z', now)).toBe('2mo ago');

  expect(editionVersionLabel('pub-bfbaf3187149df5c9fcd964b96f6c25d-v30')).toBe('v30');
  expect(editionVersionLabel('pub-aa383d132e5421de6e91c6f3b4cf5542-v14')).toBe('v14');
  expect(editionVersionLabel('beat-world-0123456789abcdef01234567')).toBe('');
  expect(editionVersionLabel('plain-id')).toBe('');
  expect(editionVersionLabel('')).toBe('');

  const feed = {
    edition_id: 'pub-bfbaf3187149df5c9fcd964b96f6c25d-v30',
    edition_published_at: '2026-12-31T21:42:00Z',
    sections: [{ id: 'world', label: 'World' }],
    stories: [
      {
        title: 'Alpha',
        dek: 'Dek A',
        section: 'world',
        latest_revision: 4,
        updated_at: '2026-12-31T16:48:11.523208243Z',
        route: { bare: '/pub/texture/alpha', permalink: '/pub/texture/alpha/v4' },
      },
      {
        title: 'Beta',
        dek: 'Dek B',
        section: 'world',
        latest_revision: 2,
        updated_at: '2026-12-31T21:30:00Z',
        route: { bare: '/pub/texture/beta', permalink: '/pub/texture/beta/v2' },
      },
    ],
  };
  const rows = [
    { route: '/pub/texture/alpha', title: 'Alpha', dek: 'Dek A', articleRevision: 4 },
    { route: '/pub/texture/beta', title: 'Beta', dek: 'Dek B', articleRevision: 2 },
  ];

  // Front page uses edition_id version + edition_published_at
  const frontFresh = paperFreshness(feed, rows, '', '', false, now);
  expect(frontFresh.editionLabel).toBe('Front page · v30 · 18m ago');
  expect(frontFresh.storyMeta).toEqual(['v4 · 5h ago', 'v2 · 30m ago']);

  // Category edition with -v14 falls back to newest story updated_at when edition_published_at is absent
  const catFeed = { ...feed, edition_id: 'pub-aa383d13-v14', edition_published_at: null };
  const catFresh = paperFreshness(catFeed, rows, 'world', 'World', false, now);
  expect(catFresh.editionLabel).toBe('World · v14 · 30m ago');

  // Legacy/unversioned beat edition ID omits vN cleanly while still showing relative age
  const legacyCatFeed = { ...feed, edition_id: 'beat-world-0123456789abcdef01234567', edition_published_at: '2026-12-31T21:15:00Z' };
  const legacyCatFresh = paperFreshness(legacyCatFeed, rows, 'world', 'World', false, now);
  expect(legacyCatFresh.editionLabel).toBe('World · 45m ago');

  // My edition uses ONLY the visible My-edition rows' newest updated_at (ignoring Beta which is excluded here)
  const mineFresh = paperFreshness(feed, [rows[0]], '', '', true, now);
  expect(mineFresh.editionLabel).toBe('My edition · 5h ago');

  // Story Viewer nav carries relative publishedAge alongside date label
  const nav = storyNavigation('/pub/texture/alpha/v4', rows, [], feed, null, '2026-12-31T16:48:11.523208243Z', now);
  expect(nav.publishedAge).toBe('5h ago');
  expect(nav.publishedLabel).toBe('Dec 31, 2026');

  // Older pinned revision without published_at does NOT borrow latest revision's updated_at
  const oldRevNav = storyNavigation('/pub/texture/alpha/v1', rows, [], feed, null, '', now);
  expect(oldRevNav.publishedAge).toBe('');
  expect(oldRevNav.publishedLabel).toBe('');

  // Contract wiring guards: passes listingFeed (not displayedFront) and avoids paper-story- testId collision
  const contract = readFileSync(new URL('./app.contract', import.meta.url), 'utf8');
  expect(contract).toContain('paperTimestamps(listingFeed, listings, sectionId, activeSectionLabel, mineOpen, freshMinute)');
  expect(contract).toContain('testId=`paper-meta-${n}`');
  expect(contract).not.toContain('paper-story-meta-');
});
