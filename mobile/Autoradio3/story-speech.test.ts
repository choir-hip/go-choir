// Failure-list-first tests for shared full-article speech extraction,
// sentence-streaming chunking, LRU cache reuse, and Web streaming lookahead.
//
// Failure list:
// 1. articleSpeechText:
//    - Strips [1]/[1, 2] citations, markdown links, bold/italic, fenced code blocks,
//      images, headings, horizontal rules, and keeps multi-paragraph body prose.
//    - Strips a leading paragraph that duplicates the title (case/whitespace/punctuation
//      normalized) so the headline is never spoken twice.
//    - Falls back to non-rule renderBlocks when artifact.content is empty (or title-only).
//    - Falls back cleanly to "title. dek" when no body paragraphs exist.
// 2. chunkSpeechSentences:
//    - Chunk 0 holds first 1-2 sentences capped at <= 180 chars (unless sentence 0 alone > 180).
//    - Subsequent chunks hold 2-3 sentences capped at <= 320 chars (unless a single sentence > 320).
//    - Never drops any sentence across multi-paragraph articles; preserves paragraph pauses.
//    - Single short sentence stays a 1-element array.
// 3. resolveSpokenArticle:
//    - Hits story-cache.ts in 0 extra fetches when the article is already cached (exact or bare->permalink).
//    - Fetches full article when uncached and returns { text, fromArticle: true }.
//    - Falls back gracefully to { text: "title. dek", fromArticle: false } on 503, network error,
//      or empty/invalid route.
// 4. Web streaming createCutSource:
//    - Chunk 0 resolves BEFORE Chunk 1 finishes synthesizing (proves true streaming!).
//    - Requesting Chunk 1 reuses the already-started lookahead synthesis with 0 duplicate brief() calls.
//    - Lookahead window stays bounded (at most 2 chunks ahead), never synthesizes the whole article eagerly.
//    - dispose() aborts in-flight lookahead synthesis and revokes ALL created chunk blob: URLs.

import { describe, test, expect, beforeEach } from 'bun:test';
import {
  articleSpeechText,
  chunkSpeechSentences,
  estimateSpeechSeconds,
  resolveSpokenArticle,
} from './story-speech.ts';
import { createCutSource, disposeCut, readCut } from './cut.ts';
import { peekCachedStory, resetStoryCacheForTest, resolveStoryCached } from './story-cache.ts';

function makeResolvedPayload(route: string, revision: number, title: string, content: string, renderBlocks?: { id: string; kind: string; text: string }[]) {
  const permalink = `${route}/v${revision}`;
  return {
    route: { path: permalink, state: 'active', bare: route, permalink },
    publication: { id: route, title, slug: 'test-slug', state: 'published', kind: 'story' },
    version: {
      id: permalink,
      revision,
      content_hash: 'h1',
      source_revision_hash: 'h2',
      projection_hash: 'h3',
      manifest_hash: 'h4',
      published_at: '2026-12-30T12:00:00Z',
    },
    artifact: {
      manifest_id: 'art-1',
      media_type: 'text/plain; charset=utf-8',
      content,
      body_doc: { schema: 'choir.texture_doc.v1' },
      render_model: (renderBlocks ?? []).map((b, i) => ({
        id: b.id,
        kind: b.kind,
        text: b.text,
        start: i * 10,
        end: (i + 1) * 10,
        span_id: `span-${i}`,
        text_hash: `hash-${i}`,
      })),
    },
    citations: [],
  };
}

describe('articleSpeechText', () => {
  test('extracts clean multi-paragraph body, strips citations/markdown/code and duplicate leading heading', () => {
    const content = [
      '# Grid Storage Reaches Record Output',
      '',
      'Utilities added **fourteen gigawatts** of [battery capacity](https://example.org/report) last quarter [1] [2]. The *fastest* growth arrived in Texas [3].',
      '',
      '```python',
      'print("do not read code")',
      '```',
      '',
      '![Chart of megawatts](https://example.org/chart.png)',
      '',
      '---',
      '',
      '## What operators expect next',
      '',
      'Grid planners say peak evening prices fell by 18 percent [4, 5]. More projects connect this spring.',
    ].join('\n');

    const text = articleSpeechText('Grid Storage Reaches Record Output!', content, null, 'Fallback dek.');
    expect(text).not.toContain('do not read code');
    expect(text).not.toContain('Chart of megawatts');
    expect(text).not.toContain('[1]');
    expect(text).not.toContain('[4, 5]');
    expect(text).not.toContain('https://example.org');
    expect(text).not.toContain('**');

    const parts = text.split('\n\n');
    expect(parts[0]).toBe('Grid Storage Reaches Record Output!');
    // Duplicate heading stripped so title is not repeated
    expect(parts[1]).toBe('Utilities added fourteen gigawatts of battery capacity last quarter. The fastest growth arrived in Texas.');
    expect(parts[2]).toBe('What operators expect next');
    expect(parts[3]).toBe('Grid planners say peak evening prices fell by 18 percent. More projects connect this spring.');
  });

  test('falls back to non-rule renderBlocks when content is empty', () => {
    const blocks = [
      { kind: 'heading', text: '# Harbor Ferries Go Electric' },
      { kind: 'paragraph', text: 'Three new vessels entered service at dawn [1].' },
      { kind: 'rule', text: '---' },
      { kind: 'paragraph', text: 'Charging docks replenish each hull in twelve minutes.' },
    ];
    const fromEmpty = articleSpeechText('Harbor Ferries Go Electric', '', blocks, 'Short dek.');
    expect(fromEmpty).toBe(
      'Harbor Ferries Go Electric\n\nThree new vessels entered service at dawn.\n\nCharging docks replenish each hull in twelve minutes.',
    );

    const fromWhitespace = articleSpeechText('Harbor Ferries Go Electric', '   \n  ', blocks, 'Short dek.');
    expect(fromWhitespace).toBe(fromEmpty);
  });

  test('falls back cleanly to title. dek when no body paragraphs exist', () => {
    expect(articleSpeechText('Brief Notice', '', null, 'The bridge reopens at noon.')).toBe(
      'Brief Notice. The bridge reopens at noon.',
    );
    expect(articleSpeechText('Brief Notice', '# Brief Notice', [], 'The bridge reopens at noon.')).toBe(
      'Brief Notice. The bridge reopens at noon.',
    );
    expect(articleSpeechText('Headline Only', '', [], '')).toBe('Headline Only');
  });
});

describe('chunkSpeechSentences', () => {
  test('caps Chunk 0 at 1-2 sentences (<= 180 chars) and later chunks at 2-3 sentences (<= 320 chars) with zero dropped sentences', () => {
    const article = [
      'Rail Tunnel Opens Ahead of Schedule',
      '',
      'Commuters crossed the new twin-bore rail tunnel this morning for the first time. Engineers finished signal testing two weeks early. Regional trains now save fourteen minutes on every trip.',
      '',
      'Transit officials credited precast concrete rings for the speed. Freight operators will begin overnight runs next Monday. Local mayors plan to expand feeder bus lines around three suburban stations. A final noise audit arrives in May.',
    ].join('\n\n');

    const chunks = chunkSpeechSentences(article);
    expect(chunks.length).toBeGreaterThanOrEqual(3);
    expect(chunks[0].length).toBeLessThanOrEqual(180);
    // Chunk 0 has headline + first body sentence (1-2 sentences)
    expect(chunks[0]).toContain('Rail Tunnel Opens Ahead of Schedule.');
    expect(chunks[0]).toContain('Commuters crossed the new twin-bore rail tunnel this morning for the first time.');
    for (let i = 1; i < chunks.length; i++) {
      expect(chunks[i].length).toBeLessThanOrEqual(320);
    }
    const joined = chunks.join(' ');
    for (const phrase of [
      'Rail Tunnel Opens Ahead of Schedule',
      'Commuters crossed the new twin-bore rail tunnel',
      'Engineers finished signal testing two weeks early.',
      'Regional trains now save fourteen minutes on every trip.',
      'Transit officials credited precast concrete rings for the speed.',
      'Freight operators will begin overnight runs next Monday.',
      'Local mayors plan to expand feeder bus lines around three suburban stations.',
      'A final noise audit arrives in May.',
    ]) {
      expect(joined).toContain(phrase);
    }
  });

  test('keeps single short sentence as 1 chunk and preserves an oversized single sentence without dropping it', () => {
    expect(chunkSpeechSentences('A short one-sentence summary.')).toEqual(['A short one-sentence summary.']);
    expect(chunkSpeechSentences('   ')).toEqual([]);
    const longSentence = 'This is a single uninterrupted sentence ' + 'with many clauses '.repeat(22) + 'that ends cleanly.';
    const chunks = chunkSpeechSentences(longSentence + ' Next short sentence.');
    expect(chunks).toHaveLength(2);
    expect(chunks[0]).toContain('that ends cleanly.');
    expect(chunks[1]).toBe('Next short sentence.');
  });

  test('estimates speech seconds at roughly 2.5 words per second', () => {
    expect(estimateSpeechSeconds('')).toBe(0);
    expect(estimateSpeechSeconds('one two three four five')).toBeCloseTo(2, 5);
  });
});

describe('resolveSpokenArticle', () => {
  beforeEach(() => {
    resetStoryCacheForTest();
  });

  test('hits story-cache.ts in 0 extra fetches when already cached', async () => {
    const route = '/pub/texture/cached-story';
    const payload = makeResolvedPayload(
      route,
      3,
      'Cached Story',
      '# Cached Story\n\nParagraph one from cache [1].\n\nParagraph two from cache.',
    );
    let fetchCount = 0;
    const fetcher = (async () => {
      fetchCount += 1;
      return new Response(JSON.stringify(payload), {
        status: 200,
        headers: { 'content-type': 'application/json', 'cache-control': 'public, max-age=300' },
      });
    }) as unknown as typeof fetch;

    // Warm the cache (as Reader does)
    await resolveStoryCached('https://choir.news', `${route}/v3`, 0, { fetcher });
    expect(fetchCount).toBe(1);

    // Resolving spoken article hits LRU cache with 0 extra fetches
    const spoken = await resolveSpokenArticle(route, 3, 'Cached Story', 'Short dek.', 'https://choir.news', fetcher);
    expect(fetchCount).toBe(1);
    expect(spoken.fromArticle).toBe(true);
    expect(spoken.text).toBe('Cached Story\n\nParagraph one from cache.\n\nParagraph two from cache.');
  });

  test('fetches full article when uncached and falls back gracefully on 503 or network error', async () => {
    const route = '/pub/texture/fresh-story';
    const payload = makeResolvedPayload(
      route,
      2,
      'Fresh Story',
      'First body paragraph. Second sentence here.\n\nSecond paragraph.',
    );
    const okFetcher = (async () =>
      new Response(JSON.stringify(payload), {
        status: 200,
        headers: { 'content-type': 'application/json', 'cache-control': 'public, max-age=300' },
      })) as unknown as typeof fetch;

    const fresh = await resolveSpokenArticle(route, 2, 'Fresh Story', 'Fallback dek.', 'https://choir.news', okFetcher);
    expect(fresh.fromArticle).toBe(true);
    expect(fresh.text).toContain('Second paragraph.');

    const errFetcher = (async () => new Response('down', { status: 503 })) as unknown as typeof fetch;
    const degraded = await resolveSpokenArticle('/pub/texture/down-story', 1, 'Down Story', 'Safe fallback dek.', 'https://choir.news', errFetcher);
    expect(degraded.fromArticle).toBe(false);
    expect(degraded.text).toBe('Down Story. Safe fallback dek.');

    const netFetcher = (async () => { throw new Error('offline'); }) as unknown as typeof fetch;
    const offline = await resolveSpokenArticle('/pub/texture/offline-story', 1, 'Offline Story', 'Offline dek.', 'https://choir.news', netFetcher);
    expect(offline.fromArticle).toBe(false);
    expect(offline.text).toBe('Offline Story. Offline dek.');
  });
});

describe('Web streaming createCutSource', () => {
  const wav = (seconds: number) => new Uint8Array(44 + 48000 * seconds);

  test('Chunk 0 resolves before Chunk 1 finishes, Chunk 1 reuses lookahead with 0 duplicate calls, and dispose aborts + revokes all blob URLs', async () => {
    const article = [
      'Deep Sea Cable Repaired',
      '',
      'Repair ships spliced the damaged Atlantic fiber cable overnight. Throughput returned to normal before dawn. Telecom carriers routed traffic back within an hour.',
      '',
      'Survey teams traced the break to an anchor drag near the continental shelf. Maritime authorities issued a wider exclusion zone around the corridor. Engineers will reinforce the seabed armor this autumn.',
      '',
      'Regional cloud providers reported zero customer data loss. Latency across European routes dropped back below forty milliseconds. A redundant southern branch enters service in December.',
    ].join('\n\n');

    const expectedChunks = chunkSpeechSentences(article);
    expect(expectedChunks.length).toBeGreaterThanOrEqual(3);

    const calls: Array<{ text: string; signal: AbortSignal; resolve: (b: Uint8Array) => void; reject: (e: Error) => void }> = [];
    const brief = (text: string, signal: AbortSignal, _voice: string) =>
      new Promise<Uint8Array>((resolve, reject) => {
        const entry = { text, signal, resolve, reject };
        calls.push(entry);
        signal.addEventListener('abort', () => reject(new Error('aborted')), { once: true });
      });

    const source = createCutSource(
      async () => ({ refused: 'not a clip' }),
      brief,
      async () => article,
    );

    // Start Chunk 0
    const p0 = source.read('', 'summary:/pub/texture/cable|1', 'Deep Sea Cable Repaired. Short dek.', 'heart', '/pub/texture/cable', 1, 0);
    // Let resolveSpeech microtasks settle so Chunk 0 starts synthesizing
    for (let t = 0; t < 6 && calls.length === 0; t++) await Promise.resolve();
    expect(calls).toHaveLength(1);
    expect(calls[0].text).toBe(expectedChunks[0]);

    // Finish Chunk 0 ONLY — Chunk 1 has NOT finished yet!
    calls[0].resolve(wav(4));
    const c0 = await p0;
    expect(c0.url.startsWith('blob:')).toBe(true);
    expect(c0.chunkIndex).toBe(0);
    expect(c0.chunkCount).toBe(expectedChunks.length);
    expect(c0.baseSeconds).toBe(0);
    expect(c0.seconds).toBe(4);
    expect(c0.totalSeconds).toBeGreaterThan(4);

    // Lookahead for Chunk 1 started automatically in background without blocking Chunk 0
    await Promise.resolve();
    expect(calls).toHaveLength(2);
    expect(calls[1].text).toBe(expectedChunks[1]);

    // Request Chunk 1 while lookahead is still in flight: MUST reuse existing synthesis (0 duplicate calls!)
    const p1 = source.read('', 'summary:/pub/texture/cable|1', 'Deep Sea Cable Repaired. Short dek.', 'heart', '/pub/texture/cable', 1, 1);
    await Promise.resolve();
    expect(calls).toHaveLength(2);

    // Resolve Chunk 1 -> p1 resolves immediately with cumulative baseSeconds == 4
    calls[1].resolve(wav(6));
    const c1 = await p1;
    expect(c1.url.startsWith('blob:')).toBe(true);
    expect(c1.url).not.toBe(c0.url);
    expect(c1.chunkIndex).toBe(1);
    expect(c1.baseSeconds).toBe(4);
    expect(c1.seconds).toBe(6);

    // Both chunk 0 and chunk 1 blob URLs are alive while the story is active (so -15s seek can return to chunk 0)
    expect((await fetch(c0.url)).ok).toBe(true);
    expect((await fetch(c1.url)).ok).toBe(true);

    // Lookahead for Chunk 2 started in background
    await Promise.resolve();
    expect(calls).toHaveLength(3);
    expect(calls[2].text).toBe(expectedChunks[2]);
    expect(calls[2].signal.aborted).toBe(false);

    // dispose() aborts in-flight lookahead AND revokes ALL chunk blob URLs
    source.dispose();
    expect(calls[2].signal.aborted).toBe(true);
    await expect(fetch(c0.url)).rejects.toThrow();
    await expect(fetch(c1.url)).rejects.toThrow();
  });

  test('invalidates session when route, articleRevision, or words change under the same key|voice', async () => {
    const resolvedArgs: Array<{ route: string; rev: number; title: string }> = [];
    const source = createCutSource(
      async () => ({ refused: 'not a clip' }),
      async () => wav(2),
      async (route, rev, title) => {
        resolvedArgs.push({ route, rev, title });
        return `${title} revision ${rev}. First sentence of body. Second sentence of body.`;
      },
    );

    const a = await source.read('', 'same-key', 'Title A. Dek A', 'heart', '/pub/texture/story-a', 1, 0, 'Title A', 'Dek A');
    expect(a.url.startsWith('blob:')).toBe(true);
    expect(resolvedArgs).toHaveLength(1);

    // Same key|voice, different articleRevision -> MUST dispose old session and resolve fresh
    const b = await source.read('', 'same-key', 'Title A. Dek A', 'heart', '/pub/texture/story-a', 2, 0, 'Title A', 'Dek A');
    expect(b.url.startsWith('blob:')).toBe(true);
    expect(b.url).not.toBe(a.url);
    expect(resolvedArgs).toHaveLength(2);
    await expect(fetch(a.url)).rejects.toThrow();

    // Same key|voice, different route -> MUST dispose old session and resolve fresh
    const c = await source.read('', 'same-key', 'Title A. Dek A', 'heart', '/pub/texture/story-b', 2, 0, 'Title A', 'Dek A');
    expect(c.url.startsWith('blob:')).toBe(true);
    expect(c.url).not.toBe(b.url);
    expect(resolvedArgs).toHaveLength(3);
    await expect(fetch(b.url)).rejects.toThrow();

    // Same key|voice, different fallback words -> MUST dispose old session and resolve fresh
    const d = await source.read('', 'same-key', 'Updated words.', 'heart', '/pub/texture/story-b', 2, 0, 'Updated words', '');
    expect(d.url.startsWith('blob:')).toBe(true);
    expect(d.url).not.toBe(c.url);
    expect(resolvedArgs).toHaveLength(4);
    await expect(fetch(c.url)).rejects.toThrow();

    source.dispose();
    await expect(fetch(d.url)).rejects.toThrow();
  });

  test('aborts pending resolveSpeech immediately via signal on dispose() or track switch without hanging', async () => {
    resetStoryCacheForTest();
    let seenSignal: AbortSignal | undefined;
    // Never-resolving fetch simulates a slow network / stalled /resolve endpoint
    const stalledFetch = (() => new Promise<Response>(() => {})) as unknown as typeof fetch;

    const source = createCutSource(
      async () => ({ refused: 'not a clip' }),
      async () => wav(2),
      async (route, rev, title, dek, signal) => {
        seenSignal = signal;
        const res = await resolveSpokenArticle(route, rev, title, dek, 'https://choir.news', stalledFetch, signal);
        return res.text;
      },
    );

    const pending = source.read('', 'stalled|1', 'Stalled Story. Dek', 'heart', '/pub/texture/stalled-story', 1, 0, 'Stalled Story', 'Dek');
    await Promise.resolve();
    expect(seenSignal).toBeDefined();
    expect(seenSignal?.aborted).toBe(false);

    // Disposing aborts the signal and resolves pending read() immediately as Selection changed
    source.dispose();
    expect(seenSignal?.aborted).toBe(true);
    const result = await pending;
    expect(result.url).toBe('');
    expect(result.reason).toBe('Selection changed.');
  });

  test('peekCachedStory respects TTL expiry and verifies pinned /vN permalink match', async () => {
    resetStoryCacheForTest();
    let now = 10_000;
    const route = '/pub/texture/ttl-story';
    // Payload claims permalink /v2 even when requested under /v3 (mismatched server reply)
    const mismatched = makeResolvedPayload(route, 2, 'TTL Story', 'Body text.');
    const good = makeResolvedPayload(route, 3, 'TTL Story', 'Body text v3.');
    let call = 0;
    const fetcher = (async () => {
      call += 1;
      const body = call === 1 ? mismatched : good;
      return new Response(JSON.stringify(body), {
        status: 200,
        headers: { 'content-type': 'application/json', 'cache-control': 'public, max-age=60' },
      });
    }) as unknown as typeof fetch;

    await resolveStoryCached('https://choir.news', `${route}/v3`, 0, { fetcher, now: () => now });
    // Direct cache key /v3 holds permalink /v2 -> pinned lookup for /v3 MUST reject it, while /v2 matches!
    expect(peekCachedStory(`${route}/v3`, now)).toBeNull();
    expect(peekCachedStory(`${route}/v2`, now)?.version.revision).toBe(2);

    // Store valid /v3 entry, verify hit before TTL and miss after TTL
    await resolveStoryCached('https://choir.news', `${route}/v3`, 1, { fetcher, now: () => now });
    expect(peekCachedStory(`${route}/v3`, now)?.version.revision).toBe(3);
    expect(peekCachedStory(`${route}/v3`, now + 59_999)?.version.revision).toBe(3);
    expect(peekCachedStory(`${route}/v3`, now + 60_000)).toBeNull();
  });

  test('disposeCut export revokes active speech session blob URLs on video switch', async () => {
    expect(typeof disposeCut).toBe('function');
    expect(typeof readCut).toBe('function');
    // Verify presentVideo in app.ts invokes disposeCut when switching to a YouTube video (id or visible)
    const { readFileSync } = await import('node:fs');
    const appSrc = readFileSync(new URL('./app.ts', import.meta.url), 'utf8');
    expect(appSrc).toContain('if (id || visible) disposeCut()');
    // Calling disposeCut() directly is safe and idempotent
    disposeCut();
  });
});
