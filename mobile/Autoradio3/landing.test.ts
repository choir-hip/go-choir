// Failure list for the Exact 3 Public Landing Page edition helper (landing.ts):
//  L1 Prompt clamping & normalization: collapses whitespace, preserves UTF-8 char boundaries at <=300 bytes, never splits surrogate pairs.
//  L2 Default prompt & chip matching: empty/whitespace/smart-quoted/case-varied default prompt is default; all 6 example chips match loosely and unmatched prompts return null.
//  L3 Ask URL builder: encodes clamped query, bounds limit to [1, 24], returns empty string for blank input.
//  L4 Reciprocal-rank fusion + recency weighting: fuses keyword_rank and vector_rank (k=60), weights by 3-day half-life, drops >14-day stories when fresher stories exist, keeps oldest-freshest fallback for niche topics, deduplicates by publication_id and bare route, drops rows without valid /pub/texture/<slug>, and maps to Exact 3 Track shape including artwork.
//  L5 Status & date formatting: singular/plural/zero counts, clamped quoted query, non-empty human-readable date label.
//  L6 Network fetch & error handling: askPaperEdition hits /api/platform/publications/ask with credentials:'omit', forwards AbortSignal, throws on non-200 without returning fake empty edition; composeLandingEdition returns front chip with 0 fetches for default prompt and aborts superseded in-flight asks.

import { describe, expect, test } from 'bun:test';
import {
  AUTORADIO_APP_STORE_URL,
  DEFAULT_PROMPT,
  EDITION_STORY_LIMIT,
  EXAMPLE_CHIPS,
  PROMPT_MAX_BYTES,
  askPaperEdition,
  askPath,
  cancelLandingAsk,
  chipForPrompt,
  clampPrompt,
  composeLandingEdition,
  editionStatusText,
  formatLandingDate,
  isDefaultPrompt,
  landingInfo,
  mapAskStoriesToTracks,
  recencyWeight,
  storyAgeDays,
} from './landing.ts';

const NOW = Date.parse('2026-12-31T12:00:00Z');
const DAY = 24 * 60 * 60 * 1000;
const isoAgo = (days: number) => new Date(NOW - days * DAY).toISOString();

describe('landing.ts pure helpers (L1-L5)', () => {
  test('L1: clampPrompt normalizes spaces and enforces 300 UTF-8 bytes without breaking multibyte chars', () => {
    expect(clampPrompt('  hello\n\t  world  ')).toBe('hello world');
    expect(clampPrompt('')).toBe('');
    const ascii = 'a'.repeat(350);
    expect(new TextEncoder().encode(clampPrompt(ascii)).length).toBe(PROMPT_MAX_BYTES);
    // 3-byte CJK chars: 101 chars = 303 bytes -> must clamp to 100 chars = 300 bytes
    const cjk = '東'.repeat(101);
    const clampedCjk = clampPrompt(cjk);
    expect(clampedCjk.length).toBe(100);
    expect(new TextEncoder().encode(clampedCjk).length).toBe(300);
    // 4-byte emoji: 76 emojis = 304 bytes -> must clamp to 75 emojis = 300 bytes (no lone surrogate)
    const emoji = '🌐'.repeat(76);
    const clampedEmoji = clampPrompt(emoji);
    expect([...clampedEmoji].length).toBe(75);
    expect(new TextEncoder().encode(clampedEmoji).length).toBe(300);
  });

  test('L2: isDefaultPrompt and chipForPrompt match all 6 example chips loosely', () => {
    expect(EXAMPLE_CHIPS).toHaveLength(6);
    expect(EXAMPLE_CHIPS.map((c) => c.id)).toEqual([
      'front',
      'ai',
      'chips-energy',
      'diplomacy',
      'markets',
      'science',
    ]);
    expect(isDefaultPrompt('')).toBe(true);
    expect(isDefaultPrompt('   ')).toBe(true);
    expect(isDefaultPrompt(DEFAULT_PROMPT)).toBe(true);
    expect(isDefaultPrompt(DEFAULT_PROMPT.replace("'", '’').toUpperCase() + '!!')).toBe(true);
    expect(isDefaultPrompt('AI and agents')).toBe(false);

    for (const chip of EXAMPLE_CHIPS) {
      expect(chipForPrompt(chip.prompt)?.id).toBe(chip.id);
      expect(chipForPrompt(`  ${chip.prompt.toUpperCase()}.  `)?.id).toBe(chip.id);
    }
    expect(chipForPrompt('Quantum batteries in cold climates')).toBeNull();
    expect(chipForPrompt('')).toBeNull();
  });

  test('L3: askPath builds clean query URL with bounded limit', () => {
    expect(askPath('')).toBe('');
    expect(askPath('   ')).toBe('');
    expect(askPath('AI & agents')).toBe(
      `/api/platform/publications/ask?q=AI+%26+agents&limit=${EDITION_STORY_LIMIT}`,
    );
    expect(askPath('chips', 99)).toBe('/api/platform/publications/ask?q=chips&limit=24');
    expect(askPath('chips', 0)).toBe(`/api/platform/publications/ask?q=chips&limit=${EDITION_STORY_LIMIT}`);
    expect(askPath('chips', 5)).toBe('/api/platform/publications/ask?q=chips&limit=5');
  });

  test('L4: mapAskStoriesToTracks fuses keyword+vector ranks with recency, deduplicates, drops invalid routes, and shapes Tracks', () => {
    expect(storyAgeDays('', NOW)).toBe(Infinity);
    expect(storyAgeDays('not-a-date', NOW)).toBe(Infinity);
    expect(storyAgeDays(new Date(NOW + DAY).toISOString(), NOW)).toBe(0);
    expect(recencyWeight(0)).toBe(1);
    expect(recencyWeight(3)).toBeCloseTo(0.5, 6);
    expect(recencyWeight(Infinity)).toBe(0);

    const payload = {
      stories: [
        // Older than 14 days -> dropped because fresher stories exist
        {
          publication_id: 'old-1',
          title: 'Ancient dispatch',
          dek: 'Old news',
          updated_at: isoAgo(20),
          latest_revision: 1,
          keyword_rank: 1,
          vector_rank: 1,
          route: { bare: '/pub/texture/ancient', permalink: '/pub/texture/ancient/v1' },
        },
        // Fresh, strong keyword + vector rank -> should be #1
        {
          publication_id: 'pub-a',
          title: 'Frontier model benchmark',
          dek: 'New safety eval results.',
          updated_at: isoAgo(0.5),
          latest_revision: 3,
          keyword_rank: 1,
          vector_rank: 2,
          section: 'AI',
          image_url: 'https://choir.news/api/media/a.jpg',
          image_alt: 'Server rack',
          route: { bare: '/pub/texture/frontier-eval', permalink: '/pub/texture/frontier-eval/v3' },
        },
        // Duplicate publication_id -> dropped
        {
          publication_id: 'pub-a',
          title: 'Duplicate ID',
          dek: '',
          updated_at: isoAgo(0.1),
          latest_revision: 4,
          keyword_rank: 1,
          vector_rank: 1,
          route: { bare: '/pub/texture/dup-id', permalink: '/pub/texture/dup-id/v4' },
        },
        // Duplicate bare route -> dropped
        {
          publication_id: 'pub-dup-route',
          title: 'Duplicate route',
          dek: '',
          updated_at: isoAgo(0.1),
          latest_revision: 2,
          keyword_rank: 1,
          vector_rank: 1,
          route: { bare: '/pub/texture/frontier-eval', permalink: '/pub/texture/frontier-eval/v2' },
        },
        // Only permalink provided -> bare derived cleanly
        {
          publication_id: 'pub-b',
          title: 'Chip fab power grid',
          dek: 'Grid upgrades announced.',
          updated_at: isoAgo(4),
          latest_revision: 2,
          keyword_rank: 2,
          vector_rank: 0,
          route: { bare: '', permalink: '/pub/texture/chip-fab/v2' },
        },
        // Invalid route -> dropped
        {
          publication_id: 'pub-bad',
          title: 'External spoof',
          dek: '',
          updated_at: isoAgo(0.1),
          latest_revision: 1,
          keyword_rank: 1,
          vector_rank: 1,
          route: { bare: 'https://evil.example/story', permalink: 'https://evil.example/story' },
        },
      ],
    };

    const tracks = mapAskStoriesToTracks(payload, 18, { now: NOW });
    expect(tracks.map((t) => t.route)).toEqual(['/pub/texture/frontier-eval', '/pub/texture/chip-fab']);
    expect(tracks[0]).toMatchObject({
      id: 'ask:/pub/texture/frontier-eval',
      title: 'Frontier model benchmark',
      dek: 'New safety eval results.',
      route: '/pub/texture/frontier-eval',
      articleRevision: 3,
      clipVersion: 0,
      show: 'AI',
      record: '',
      imageUrl: 'https://choir.news/api/media/a.jpg',
      imageAlt: 'Server rack',
    });
    expect(tracks[1].articleRevision).toBe(2);

    // Niche prompt with ONLY >14-day stories keeps them, freshest first (never empty)
    const oldOnly = mapAskStoriesToTracks(
      {
        stories: [
          {
            publication_id: 'o1',
            title: 'Older niche',
            dek: '',
            updated_at: isoAgo(40),
            latest_revision: 1,
            keyword_rank: 1,
            vector_rank: 1,
            route: { bare: '/pub/texture/niche-old', permalink: '/pub/texture/niche-old/v1' },
          },
          {
            publication_id: 'o2',
            title: 'Newer niche',
            dek: '',
            updated_at: isoAgo(20),
            latest_revision: 1,
            keyword_rank: 5,
            vector_rank: 0,
            route: { bare: '/pub/texture/niche-newer', permalink: '/pub/texture/niche-newer/v1' },
          },
        ],
      },
      18,
      { now: NOW },
    );
    expect(oldOnly.map((t) => t.route)).toEqual(['/pub/texture/niche-newer', '/pub/texture/niche-old']);
    expect(mapAskStoriesToTracks(null)).toEqual([]);
  });

  test('L5: editionStatusText, formatLandingDate, and landingInfo return clean metadata', () => {
    expect(editionStatusText('AI & agents', 0)).toBe('No published stories match “AI & agents” yet');
    expect(editionStatusText('AI & agents', 1)).toBe('Custom edition for “AI & agents” · 1 cited story');
    expect(editionStatusText('AI & agents', 7)).toBe('Custom edition for “AI & agents” · 7 cited stories');
    expect(formatLandingDate(NOW)).toContain('2026');
    const info = landingInfo();
    expect(info.defaultPrompt).toBe(DEFAULT_PROMPT);
    expect(info.appStoreUrl).toBe(AUTORADIO_APP_STORE_URL);
    expect(info.chips).toHaveLength(6);
    expect(info.todayLabel.length).toBeGreaterThan(5);
  });
});

describe('landing.ts network ask (L6)', () => {
  test('L6: askPaperEdition calls /api/platform/publications/ask with credentials omit and rejects on non-200', async () => {
    const requests: { url: string; credentials?: RequestCredentials }[] = [];
    const mockFetch = (async (input: string | URL | Request, init?: RequestInit) => {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url;
      requests.push({ url, credentials: init?.credentials });
      if (url.includes('fail')) return new Response('Unavailable', { status: 503 });
      return new Response(
        JSON.stringify({
          stories: [
            {
              publication_id: 'p1',
              title: 'Chip supply update',
              dek: 'Fabs expand output.',
              updated_at: isoAgo(1),
              latest_revision: 2,
              keyword_rank: 1,
              vector_rank: 1,
              route: { bare: '/pub/texture/chip-supply', permalink: '/pub/texture/chip-supply/v2' },
            },
          ],
        }),
        { status: 200, headers: { 'content-type': 'application/json' } },
      );
    }) as typeof fetch;

    const rows = await askPaperEdition('Semiconductors', {
      origin: 'https://choir.news',
      fetchImpl: mockFetch,
      now: NOW,
    });
    expect(rows).toHaveLength(1);
    expect(rows[0].route).toBe('/pub/texture/chip-supply');
    expect(requests[0].url).toBe('https://choir.news/api/platform/publications/ask?q=Semiconductors&limit=18');
    expect(requests[0].credentials).toBe('omit');

    await expect(
      askPaperEdition('fail query', { origin: 'https://choir.news', fetchImpl: mockFetch }),
    ).rejects.toThrow('ask returned 503');

    // Default prompt via composeLandingEdition makes 0 fetches
    const defaultRes = await composeLandingEdition(DEFAULT_PROMPT, 1, {
      origin: 'https://choir.news',
      fetchImpl: mockFetch,
    });
    expect(defaultRes.rows).toEqual([]);
    expect(defaultRes.chipId).toBe('front');
    expect(requests).toHaveLength(2);

    // Custom prompt via composeLandingEdition returns statusText and matched chipId
    const aiChip = EXAMPLE_CHIPS.find((c) => c.id === 'ai')!;
    const customRes = await composeLandingEdition(aiChip.prompt, 2, {
      origin: 'https://choir.news',
      fetchImpl: mockFetch,
      now: NOW,
    });
    expect(customRes.chipId).toBe('ai');
    expect(customRes.rows).toHaveLength(1);
    expect(customRes.statusText).toContain('1 cited story');
  });

  test('L7: composeLandingEdition aborts superseded requests on new query, empty reset, and cancelLandingAsk', async () => {
    const signals: AbortSignal[] = [];
    const deferredFetch = ((_input: string | URL | Request, init?: RequestInit) =>
      new Promise<Response>((resolve, reject) => {
        const sig = init?.signal;
        if (sig) {
          signals.push(sig);
          sig.addEventListener('abort', () => {
            reject(new DOMException('aborted', 'AbortError'));
          });
        }
        void resolve;
      })) as typeof fetch;

    const first = composeLandingEdition('First topic', 1, {
      origin: 'https://choir.news',
      fetchImpl: deferredFetch,
    });
    expect(signals).toHaveLength(1);
    expect(signals[0].aborted).toBe(false);

    const second = composeLandingEdition('Second topic', 2, {
      origin: 'https://choir.news',
      fetchImpl: deferredFetch,
    });
    expect(signals).toHaveLength(2);
    expect(signals[0].aborted).toBe(true);
    expect(signals[1].aborted).toBe(false);
    await expect(first).rejects.toThrow('aborted');

    const reset = await composeLandingEdition('', 3, {
      origin: 'https://choir.news',
      fetchImpl: deferredFetch,
    });
    expect(signals).toHaveLength(2);
    expect(signals[1].aborted).toBe(true);
    expect(reset.rows).toEqual([]);
    expect(reset.chipId).toBe('front');
    await expect(second).rejects.toThrow('aborted');

    const third = composeLandingEdition('Third topic', 4, {
      origin: 'https://choir.news',
      fetchImpl: deferredFetch,
    });
    expect(signals).toHaveLength(3);
    expect(signals[2].aborted).toBe(false);
    expect(cancelLandingAsk()).toBe(true);
    expect(signals[2].aborted).toBe(true);
    expect(cancelLandingAsk()).toBe(false);
    await expect(third).rejects.toThrow('aborted');
  });
});
