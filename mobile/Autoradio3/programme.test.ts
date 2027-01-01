import { expect, test } from 'bun:test'
import { readFileSync } from 'node:fs'
import {
  buildProgrammeRequest,
  parseProgrammeStream,
  segmentsToTracks,
  mergeProgrammeStretch,
  pruneOrphanTransitions,
  selectProgrammeInputs,
  programmeClient,
  storySeenKey,
  filterUnseenTracks,
  sheetToTracks,
  buildSheetOps,
  sheetClient,
  sheetOpsClient,
  timeOfDayPhrase,
  buildWelcomeTrack,
  type ProgrammeTrack,
} from './programme.ts'
import { playableClip } from './playable-clip.ts'
import { getPublicClipsFeed, resetStoryCacheForTest, setPublicClipsCache } from './story-cache.ts'

const baseTrack = (over: Partial<ProgrammeTrack> = {}): ProgrammeTrack => ({
  imageUrl: 'https://choir.news/img/a.jpg',
  imageAlt: 'Alt A',
  imageCredit: 'Credit A',
  id: 'story-a',
  title: 'Story A Headline',
  dek: 'Dek for story A.',
  route: 'story-a',
  clipVersion: 0,
  articleRevision: 3,
  show: '',
  episodeTitle: '',
  quote: 'Dek for story A.',
  record: '',
  start: 0,
  end: 0,
  durationSeconds: 0,
  ...over,
})

test('F1: buildProgrammeRequest emits strict server schema with no unknown fields', () => {
  const clipRec = JSON.stringify({
    clip_id: 'clip-0123456789abcdef',
    show: 'The Daily Show',
    episode_title: 'Episode 42',
    audio_url: 'https://cdn.example/ep42.mp3',
    start: 10,
    end: 55,
    duration_seconds: 45,
    quote: 'A sharp quote from the host.',
    story: { route: 'story-b', version: 2, title: 'Story B' },
  })
  const candidates: ProgrammeTrack[] = [
    baseTrack({ id: 'a1', route: 'story-a', title: 'Story A\nwith control\tchars', dek: '', quote: '', articleRevision: 4 }),
    baseTrack({ id: 'a1-dup', route: 'story-a', title: 'Story A dup', dek: 'dup', articleRevision: 4 }),
    baseTrack({ id: 'b1', route: 'story-b', title: 'Story B', dek: 'Story B dek', articleRevision: 2, record: clipRec }),
    baseTrack({ id: 'bad', route: 'bad route with spaces', title: 'Invalid route', dek: 'x', articleRevision: 1 }),
  ]
  const body = buildProgrammeRequest(
    'req-12345',
    'extend',
    ['Currently Playing\nTitle', '  '],
    candidates,
    new Date('2026-12-31T21:30:00.123Z'),
    'America/New_York',
    0,
  )
  expect(Object.keys(body).sort()).toEqual(['ahead_titles', 'candidates', 'cause', 'local_time', 'request_id', 'tz'])
  expect(body.request_id).toBe('req-12345')
  expect(body.cause).toBe('extend')
  expect(body.local_time).toBe('2026-12-31T21:30:00Z')
  expect(body.tz).toBe('America/New_York')
  expect(body.ahead_titles).toEqual(['Currently Playing Title'])

  const cands = body.candidates as Array<Record<string, unknown>>
  expect(cands.length).toBe(2)
  // Empty dek falls back to title (server requires 1..1000 bytes).
  expect(cands[0]).toEqual({
    route: 'story-a',
    version: 4,
    title: 'Story A with control chars',
    dek: 'Story A with control chars',
  })
  expect(cands[1]).toEqual({
    route: 'story-b',
    version: 2,
    title: 'Story B',
    dek: 'Story B dek',
    clips: [
      {
        clip_id: 'clip-0123456789abcdef',
        show: 'The Daily Show',
        episode_title: 'Episode 42',
        seconds: 45,
        quote: 'A sharp quote from the host.',
      },
    ],
  })
})

test('F2: parseProgrammeStream decodes SSE segments, between, cites, clips and legacy aliases', () => {
  const sse = [
    ': autoradio',
    'event: stretch',
    'data: {"stretch_id":"sabc123","written_for":"extend","request_id":"r1"}',
    '',
    'event: segment',
    'data: {"stretch_id":"sabc123","segment_id":"sabc123.s0","entry_id":"d-sabc123.s0","kind":"bridge","title":"","text":"From Kharkiv to California [1].","cites":[],"between":{"after_segment":"ahead:1","before_segment":"sabc123.s1"}}',
    '',
    'event: segment',
    'data: {"stretch_id":"sabc123","segment_id":"sabc123.s1","entry_id":"d-sabc123.s1","kind":"story","title":"Chip bust","text":"Police recovered stolen chips.","cites":[{"ref":"pub:chips-bust@v2","role":"subject","label":"Chip bust"}]}',
    '',
    'event: segment',
    'data: {"stretch_id":"sabc123","segment_id":"sabc123.s2","kind":"unknown_kind","text":"drop me"}',
    '',
    'event: done',
    'data: {"stretch_id":"sabc123","status":"completed"}',
    '',
  ].join('\r\n')

  const segs = parseProgrammeStream(sse)
  expect(segs.length).toBe(2)
  expect(segs[0].kind).toBe('transition')
  expect(segs[0].entry_id).toBe('d-sabc123.s0')
  expect(segs[0].between).toEqual({ after: 'ahead:1', before: 'sabc123.s1' })
  expect(segs[1].kind).toBe('story')
  expect(segs[1].cites).toEqual([{ ref: 'pub:chips-bust@v2', role: 'subject', label: 'Chip bust' }])
})

test('F3: segmentsToTracks resolves between refs, copies story art/route, and drops orphan transitions & unplayable clips', () => {
  const frontA = baseTrack({ id: 'front-a', route: 'story-a', title: 'Story A' })
  const frontB = baseTrack({ id: 'front-b', route: 'story-b', title: 'Story B', imageUrl: 'https://choir.news/img/b.jpg', articleRevision: 5 })
  const segs = parseProgrammeStream([
    'event: segment',
    'data: {"stretch_id":"s1","segment_id":"s1.s0","entry_id":"d-s1.s0","kind":"transition","title":"","text":"Heading next to Story B.","cites":[],"between":{"after_segment":"ahead:1","before_segment":"s1.s1"}}',
    '',
    'event: segment',
    'data: {"stretch_id":"s1","segment_id":"s1.s1","entry_id":"d-s1.s1","kind":"story","title":"Story B on air","text":"Here is what happened in Story B [1].","cites":[{"ref":"pub:story-b@v5","role":"subject","label":"Story B"}]}',
    '',
    // Transition pointing into an unplayable clip -> both must be dropped.
    'event: segment',
    'data: {"stretch_id":"s1","segment_id":"s1.s2","entry_id":"d-s1.s2","kind":"transition","title":"","text":"Here is a clip.","cites":[],"between":{"after_segment":"s1.s1","before_segment":"s1.s3"}}',
    '',
    'event: segment',
    'data: {"stretch_id":"s1","segment_id":"s1.s3","entry_id":"d-s1.s3","kind":"podcast_clip","title":"Missing clip","text":"Clip intro","cites":[],"clip":{"clip_id":"clip-deadbeef0000","story_ref":"pub:story-b@v5","seconds":30}}',
    '',
    // Trailing transition pointing to a segment that never arrived -> must be dropped.
    'event: segment',
    'data: {"stretch_id":"s1","segment_id":"s1.s4","entry_id":"d-s1.s4","kind":"transition","title":"","text":"Trailing orphan.","cites":[],"between":{"after_segment":"s1.s1","before_segment":"s1.s5"}}',
    '',
  ].join('\n'))

  const tracks = segmentsToTracks(segs, [frontA, frontB], ['front-a'])
  expect(tracks.map(t => t.id)).toEqual(['d-s1.s0', 'd-s1.s1'])
  expect(tracks[0].record).toBe('desk:transition|front-a|d-s1.s1')
  expect(tracks[0].title).toBe('Autoradio')
  expect(tracks[0].show).toBe('Autoradio')
  expect(tracks[0].quote).toBe('Heading next to Story B.')
  expect(tracks[0].route).toBe('')

  expect(tracks[1].record).toBe('desk:story')
  expect(tracks[1].route).toBe('story-b')
  expect(tracks[1].articleRevision).toBe(5)
  expect(tracks[1].imageUrl).toBe('https://choir.news/img/b.jpg')
  expect(tracks[1].quote).toBe('Here is what happened in Story B.')
})

test('F4: mergeProgrammeStretch splices after anchor, dedupes fallback stories, and prunes broken transitions', () => {
  const t0 = baseTrack({ id: 'front-a', route: 'story-a', title: 'Story A' })
  const t1 = baseTrack({ id: 'front-b', route: 'story-b', title: 'Story B' })
  const t2 = baseTrack({ id: 'front-c', route: 'story-c', title: 'Story C' })
  const tr0 = baseTrack({
    id: 'd-s1.s0',
    title: 'Autoradio',
    show: 'Autoradio',
    route: '',
    articleRevision: 0,
    quote: 'Transition A to B.',
    record: 'desk:transition|front-a|d-s1.s1',
  })
  const st1 = baseTrack({
    id: 'd-s1.s1',
    title: 'Story B desk',
    route: 'story-b',
    articleRevision: 3,
    quote: 'Desk copy for B.',
    record: 'desk:story',
  })

  // Case 1: listener still on t0 -> transition A->B stays right after t0, raw t1 deduped, t2 kept as fallback.
  const merged = mergeProgrammeStretch([t0, t1, t2], 0, [tr0, st1], 'front-a')
  expect(merged.map(t => t.id)).toEqual(['front-a', 'd-s1.s0', 'd-s1.s1', 'front-c'])

  // Case 2a: listener jumped to a different story (t2 = story-c) before response arrived -> tr0 (after=front-a) is pruned, st1 (story-b) kept!
  const mergedLateOther = mergeProgrammeStretch([t0, t2, t1], 1, [tr0, st1], 'front-a')
  expect(mergedLateOther.map(t => t.id)).toEqual(['front-a', 'front-c', 'd-s1.s1'])

  // Case 2b: listener jumped to the exact same story (t1 = story-b) -> neither tr0 nor duplicate st1 plays back-to-back!
  const mergedLateSame = mergeProgrammeStretch([t0, t1, t2], 1, [tr0, st1], 'front-a')
  expect(mergedLateSame.map(t => t.id)).toEqual(['front-a', 'front-b', 'front-c'])

  // Case 3: removing st1 prunes tr0 because its before neighbor disappeared.
  const afterRemove = pruneOrphanTransitions([t0, tr0, t2], 0)
  expect(afterRemove.map(t => t.id)).toEqual(['front-a', 'front-c'])
})

test('F5: programmeClient verifies owner + computer and posts to /api/autoradio/programme', async () => {
  const seen: { url: string; headers: Record<string, string>; body?: string }[] = []
  const fakeFetch = (async (input: string, init: RequestInit = {}) => {
    const headers = Object.fromEntries(Object.entries((init.headers ?? {}) as Record<string, string>).map(([k, v]) => [k.toLowerCase(), String(v)]))
    seen.push({ url: input, headers, body: typeof init.body === 'string' ? init.body : undefined })
    if (input.endsWith('/auth/session')) {
      return new Response(JSON.stringify({ authenticated: true, user: { id: 'owner-1' } }), { status: 200 })
    }
    if (input.endsWith('/api/compute/status')) {
      return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-9', kind: 'interactive', current: true }] }), { status: 200 })
    }
    if (input.endsWith('/api/autoradio/programme')) {
      const sse = [
        'event: stretch',
        'data: {"stretch_id":"s9","written_for":"extend","request_id":"req"}',
        '',
        'event: segment',
        'data: {"stretch_id":"s9","segment_id":"s9.s0","entry_id":"d-s9.s0","kind":"transition","title":"","text":"Moving right along.","cites":[],"between":{"after_segment":"ahead:1","before_segment":"s9.s1"}}',
        '',
        'event: segment',
        'data: {"stretch_id":"s9","segment_id":"s9.s1","entry_id":"d-s9.s1","kind":"story","title":"Story B","text":"Desk text for story B.","cites":[{"ref":"pub:story-b@v3","role":"subject","label":"Story B"}]}',
        '',
        'event: done',
        'data: {"stretch_id":"s9","status":"completed"}',
        '',
      ].join('\n')
      return new Response(sse, { status: 200, headers: { 'content-type': 'text/event-stream' } })
    }
    return new Response('not found', { status: 404 })
  }) as unknown as typeof fetch

  const client = programmeClient(fakeFetch, 'https://choir.news')
  const t0 = baseTrack({ id: 'front-a', route: 'story-a', title: 'Story A' })
  const t1 = baseTrack({ id: 'front-b', route: 'story-b', title: 'Story B' })
  const res = await client('owner-1', 'extend', [t0], [t1], 7)

  expect(res.state).toBe('ok')
  expect(res.owner).toBe('owner-1')
  expect(res.generation).toBe(7)
  expect(res.anchorId).toBe('front-a')
  expect(res.tracks.map(t => t.id)).toEqual(['d-s9.s0', 'd-s9.s1'])
  const postCall = seen.find(c => c.url.endsWith('/api/autoradio/programme'))
  expect(postCall?.headers['x-choir-computer']).toBe('comp-9')
  expect(postCall?.headers['accept']).toBe('text/event-stream')
  expect(JSON.parse(postCall!.body!).cause).toBe('extend')
})

test('F5b: programmeClient fails closed on owner mismatch or free-tier without computer', async () => {
  const noComputerFetch = (async (input: string) => {
    if (input.endsWith('/auth/session')) {
      return new Response(JSON.stringify({ authenticated: true, user: { id: 'owner-1' } }), { status: 200 })
    }
    if (input.endsWith('/api/compute/status')) {
      return new Response(JSON.stringify({ computers: [] }), { status: 200 })
    }
    throw Error('should not post without computer')
  }) as unknown as typeof fetch

  const client = programmeClient(noComputerFetch, 'https://choir.news')
  const res = await client('owner-1', 'extend', [baseTrack()], [baseTrack({ id: 'b', route: 'b' })], 1)
  expect(res.state).toBe('unavailable')
  expect(res.tracks).toEqual([])
})

test('F3b: server-attached podcast_clip without local fingerprint is dropped; verified local clip is kept', () => {
  const template = Buffer.from([1, 8, 0, 120, ...new Uint8Array(960)]).toString('base64')
  const validFp = {
    version: 1,
    head: template,
    tail: template,
    head_at: 10,
    tail_at: 28,
    start: 10,
    end: 40,
    bitrate_kbps: 128,
    seekable_by_bitrate: true,
  }
  const verifiedClipRecord = JSON.stringify({
    clip_id: 'clip-111111111111',
    story: { route: 'story-b', version: 5, title: 'Story B' },
    show: 'Good Show',
    episode_title: 'Ep 1',
    audio_url: 'https://cdn.example/ep1.mp3',
    duration_seconds: 30,
    start: 10,
    end: 40,
    quote: 'Verified quote.',
    fingerprint: validFp,
  })
  const localClipTrack = baseTrack({
    id: 'clip-111111111111',
    route: 'story-b',
    articleRevision: 5,
    show: 'Good Show',
    episodeTitle: 'Ep 1',
    quote: 'Verified quote.',
    record: verifiedClipRecord,
    start: 10,
    end: 40,
    durationSeconds: 30,
  })
  const segs = parseProgrammeStream([
    // Server-attached clip with audio_url + relocatable:true, NOT in local store -> must drop BOTH clip and lead-in!
    'event: segment',
    'data: {"stretch_id":"s2","segment_id":"s2.s0","entry_id":"d-s2.s0","kind":"transition","title":"","text":"Unverified clip intro.","cites":[],"between":{"after_segment":"ahead:1","before_segment":"s2.s1"}}',
    '',
    'event: segment',
    'data: {"stretch_id":"s2","segment_id":"s2.s1","entry_id":"d-s2.s1","kind":"podcast_clip","title":"No fingerprint","text":"Intro","cites":[],"clip":{"clip_id":"clip-999999999999","story_ref":"pub:story-a@v1","seconds":30,"audio_url":"https://cdn.example/ep9.mp3","start":5,"end":35,"relocatable":true}}',
    '',
    // Verified local clip with fingerprint -> kept WITH lead-in transition!
    'event: segment',
    'data: {"stretch_id":"s2","segment_id":"s2.s2","entry_id":"d-s2.s2","kind":"transition","title":"","text":"Here is Good Show on Story B.","cites":[],"between":{"after_segment":"ahead:1","before_segment":"s2.s3"}}',
    '',
    'event: segment',
    'data: {"stretch_id":"s2","segment_id":"s2.s3","entry_id":"d-s2.s3","kind":"podcast_clip","title":"Good Show on B","text":"Verified quote.","cites":[{"ref":"pub:story-b@v5","role":"quoted","label":"Story B"}],"clip":{"clip_id":"clip-111111111111","story_ref":"pub:story-b@v5","seconds":30}}',
    '',
  ].join('\n'))

  const tracks = segmentsToTracks(segs, [localClipTrack], ['front-a'])
  expect(tracks.map(t => t.id)).toEqual(['d-s2.s2', 'd-s2.s3'])
  expect(playableClip(tracks[1].record)).not.toBeNull()

  // Also verify public-clips cache lookup requires a positive clipsGen (gen=0 returns empty).
  resetStoryCacheForTest()
  const gen = setPublicClipsCache({
    generated_at: '2026-12-31T21:00:00Z',
    clips: [
      {
        clip_id: 'clip-222222222222',
        story: { route: 'story-c', version: 2, title: 'Story C' },
        show: 'Cache Show',
        episode_title: 'Ep 2',
        audio_url: 'https://cdn.example/ep2.mp3',
        duration_seconds: 25,
        start: 10,
        end: 35,
        quote: 'Cached verified quote.',
        fingerprint: validFp,
      },
    ],
  })
  expect(gen).toBeGreaterThan(0)
  expect(getPublicClipsFeed(0).clips.length).toBe(0)
  expect(getPublicClipsFeed(gen).clips.length).toBe(1)
  const extraFromCache: ProgrammeTrack[] = getPublicClipsFeed(gen).clips
    .map(c => ({ raw: JSON.stringify(c), c }))
    .filter(({ raw }) => playableClip(raw) !== null)
    .map(({ raw, c }) => ({
      imageUrl: '',
      imageAlt: '',
      imageCredit: '',
      id: c.clip_id,
      title: c.story?.title || c.episode_title || c.show || '',
      dek: '',
      route: c.story?.route || '',
      clipVersion: c.story?.version || 0,
      articleRevision: c.story?.version || 0,
      show: c.show || '',
      episodeTitle: c.episode_title || '',
      quote: c.quote || '',
      record: raw,
      start: c.start || 0,
      end: c.end || 0,
      durationSeconds: c.duration_seconds || 0,
    }))
  const segFromCache = parseProgrammeStream(
    'event: segment\ndata: {"stretch_id":"s2c","segment_id":"s2c.s0","entry_id":"d-s2c.s0","kind":"podcast_clip","title":"Cache Show","text":"Cached verified quote.","cites":[{"ref":"pub:story-c@v2","role":"quoted","label":"Story C"}],"clip":{"clip_id":"clip-222222222222","story_ref":"pub:story-c@v2","seconds":25}}\n\n',
  )
  const resolvedFromCache = segmentsToTracks(segFromCache, extraFromCache, ['front-a'])
  expect(resolvedFromCache.map(t => t.id)).toEqual(['d-s2c.s0'])
  expect(playableClip(resolvedFromCache[0].record)).not.toBeNull()
  resetStoryCacheForTest()
})

test('F3c: unanchored transitions are bound to concrete neighbours and trailing unanchored transitions are dropped', () => {
  const segs = parseProgrammeStream([
    'event: segment',
    'data: {"stretch_id":"s3","segment_id":"s3.s0","entry_id":"d-s3.s0","kind":"transition","title":"","text":"Bridge into next story.","cites":[]}',
    '',
    'event: segment',
    'data: {"stretch_id":"s3","segment_id":"s3.s1","entry_id":"d-s3.s1","kind":"story","title":"Next story","text":"Body text.","cites":[{"ref":"pub:story-b@v2","role":"subject","label":"Next"}]}',
    '',
    'event: segment',
    'data: {"stretch_id":"s3","segment_id":"s3.s2","entry_id":"d-s3.s2","kind":"transition","title":"","text":"Trailing bridge to nowhere.","cites":[]}',
    '',
  ].join('\n'))
  const tracks = segmentsToTracks(segs, [baseTrack({ id: 'front-b', route: 'story-b', articleRevision: 2 })], ['front-a'])
  expect(tracks.map(t => t.id)).toEqual(['d-s3.s0', 'd-s3.s1'])
  expect(tracks[0].record).toBe('desk:transition|front-a|d-s3.s1')
})

test('F4b: selectProgrammeInputs never re-offers explicitly removed routes', () => {
  const t0 = baseTrack({ id: 'front-a', route: 'story-a' })
  const t1 = baseTrack({ id: 'front-b', route: 'story-b' })
  const { candidates } = selectProgrammeInputs([t0], 0, [], [t0, t1], ['story-b'])
  expect(candidates.map(c => c.route)).toEqual(['story-a'])
})

test('F6: contract enables native-only auto-play on launch, desk speech, heard cleanup, and transition pruning on reorders', () => {
  const contract = readFileSync(new URL('./app.contract', import.meta.url), 'utf8')
  const stage = readFileSync(new URL('./stage-app.sh', import.meta.url), 'utf8')
  expect(contract).toContain('state autoPlayedOnLaunch = false')
  expect(contract).toContain('page.platform != "web" && !autoPlayedOnLaunch')
  expect(contract).toContain('track.record.startsWith("desk:")')
  expect(contract).toContain('mutation programmeReply as shape ProgrammeResult')
  expect(contract).toContain('page.platform == "web" || !playing || deckPlayedSeq > 0')
  expect(contract).toContain('heard = []')
  expect(contract).toContain('deck.itemId.startsWith("d-")')
  expect(contract).toContain('tracks = pruneTransitions(past.concat([item]).concat(future), past.length)')
  expect(stage).toContain('programme')
})

test('S1: storySeenKey versions by revision and filterUnseenTracks skips heard stories with empty fallback', () => {
  const aV3 = baseTrack({ id: 'a3', route: 'story-a', articleRevision: 3 })
  const aV4 = baseTrack({ id: 'a4', route: 'story-a', articleRevision: 4 })
  const bV1 = baseTrack({ id: 'b1', route: 'story-b', articleRevision: 1 })
  const bridge = baseTrack({ id: 'd-s1.s0', route: '', articleRevision: 0, record: 'desk:transition' })

  expect(storySeenKey(aV3)).toBe('story-a@v3')
  expect(storySeenKey(aV4)).toBe('story-a@v4')
  expect(storySeenKey(bridge)).toBe('')

  // Hearing story-a at v3 skips aV3, keeps bV1, AND still plays newer version aV4!
  expect(filterUnseenTracks([aV3, bV1], ['story-a@v3']).map(t => t.id)).toEqual(['b1'])
  expect(filterUnseenTracks([aV4, bV1], ['story-a@v3']).map(t => t.id)).toEqual(['a4', 'b1'])

  // Bare route in seenKeys matches any revision of that route
  expect(filterUnseenTracks([aV4, bV1], ['story-a']).map(t => t.id)).toEqual(['b1'])

  // If every track has been heard, fall back cleanly to the full list (never empty radio)
  expect(filterUnseenTracks([aV3, bV1], ['story-a@v3', 'story-b@v1']).map(t => t.id)).toEqual(['a3', 'b1'])
})

test('S2: sheetToTracks and sheetClient hydrate on_air, ahead, heard, and heardKeys from /api/autoradio/sheet', async () => {
  const frontA = baseTrack({ id: 'front-a', route: 'story-a', title: 'Story A', articleRevision: 3 })
  const frontB = baseTrack({ id: 'front-b', route: 'story-b', title: 'Story B', articleRevision: 5, imageUrl: 'https://choir.news/img/b.jpg' })
  const frontC = baseTrack({ id: 'front-c', route: 'story-c', title: 'Story C', articleRevision: 2 })

  const serverSheet = {
    version: 14,
    sheet_epoch: 0,
    on_air: 'd-s9.s1',
    position_seconds: 12,
    entries: [
      {
        id: 'd-s8.s0',
        kind: 'story',
        placed_by: 'desk',
        state: 'heard',
        title: 'Story A already heard',
        text: 'Old desk text for A.',
        cites: [{ ref: 'pub:story-a@v3', role: 'subject', label: 'Story A' }],
        est_seconds: 40,
        revision: 0,
      },
      {
        id: 'd-s9.s1',
        kind: 'story',
        placed_by: 'desk',
        state: 'on_air',
        title: 'Story B on air',
        text: 'Desk script for Story B [1].',
        cites: [{ ref: 'pub:story-b@v5', role: 'subject', label: 'Story B' }],
        est_seconds: 50,
        revision: 0,
      },
      {
        id: 'd-s9.s2',
        kind: 'transition',
        placed_by: 'desk',
        state: 'ahead',
        title: '',
        text: 'From B over to C.',
        between: { after: 'd-s9.s1', before: 'd-s9.s3' },
        est_seconds: 6,
        revision: 0,
      },
      {
        id: 'd-s9.s3',
        kind: 'story',
        placed_by: 'desk',
        state: 'ahead',
        title: 'Story C ahead',
        text: 'Desk script for Story C.',
        cites: [{ ref: 'pub:story-c@v2', role: 'subject', label: 'Story C' }],
        est_seconds: 45,
        revision: 0,
      },
      // Unverified clip without local fingerprint must be dropped along with its transition
      {
        id: 'd-s9.s4',
        kind: 'transition',
        placed_by: 'desk',
        state: 'ahead',
        title: '',
        text: 'Into missing clip.',
        between: { after: 'd-s9.s3', before: 'd-s9.s5' },
        est_seconds: 4,
        revision: 0,
      },
      {
        id: 'd-s9.s5',
        kind: 'clip',
        placed_by: 'desk',
        state: 'ahead',
        title: 'Unverified clip',
        text: 'Clip intro',
        source: { ref: 'clip:clip-deadbeef9999', label: 'Show', clip_id: 'clip-deadbeef9999' },
        est_seconds: 30,
        revision: 0,
      },
    ],
  }

  const parsed = sheetToTracks(serverSheet, [frontA, frontB, frontC])
  expect(parsed.activeTracks.map(t => t.id)).toEqual(['d-s9.s1', 'd-s9.s2', 'd-s9.s3'])
  expect(parsed.activeTracks[0].imageUrl).toBe('https://choir.news/img/b.jpg')
  expect(parsed.activeTracks[0].quote).toBe('Desk script for Story B.')
  expect(parsed.activeTracks[1].record).toBe('desk:transition|d-s9.s1|d-s9.s3')
  expect(parsed.heardTracks.map(t => t.id)).toEqual(['d-s8.s0'])
  expect(parsed.heardKeys).toContain('story-a@v3')

  const seenUrls: string[] = []
  const fakeFetch = (async (input: string) => {
    seenUrls.push(input)
    if (input.endsWith('/auth/session')) return new Response(JSON.stringify({ authenticated: true, user: { id: 'owner-1' } }), { status: 200 })
    if (input.endsWith('/api/compute/status')) return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-9', kind: 'interactive', current: true }] }), { status: 200 })
    if (input.endsWith('/api/autoradio/sheet')) return new Response(JSON.stringify(serverSheet), { status: 200 })
    return new Response('not found', { status: 404 })
  }) as unknown as typeof fetch

  const res = await sheetClient(fakeFetch, 'https://choir.news')('owner-1', [frontA, frontB, frontC], 3)
  expect(res.state).toBe('ok')
  expect(res.version).toBe(14)
  expect(res.activeTracks.map(t => t.id)).toEqual(['d-s9.s1', 'd-s9.s2', 'd-s9.s3'])
  expect(res.heardKeys).toContain('story-a@v3')
  expect(seenUrls.some(u => u.endsWith('/api/autoradio/sheet'))).toBe(true)
})

test('S3: buildSheetOps and sheetOpsClient emit valid settlement ops for desk tracks only', async () => {
  const now = new Date('2026-12-31T22:40:00Z')
  // Non-desk track produces 0 server ops
  expect(buildSheetOps('finished', 'summary:story-a', 'Para 1.\n\nPara 2.', now)).toEqual([])

  // Desk finished emits 2-op self-healing batch (aired on_air + aired heard with explicit ended.outcome=finished)
  const fin = buildSheetOps('finished', 'd-s9.s1', 'Para 1.\n\nPara 2.\n\nPara 3.', now)
  expect(fin.length).toBe(2)
  expect(fin[0]).toMatchObject({ by: 'phone', op: 'aired', id: 'd-s9.s1', state: 'on_air', base_version: 0 })
  expect(fin[1]).toMatchObject({
    by: 'phone',
    op: 'aired',
    id: 'd-s9.s1',
    state: 'heard',
    ended: { outcome: 'finished', at: '2026-12-31T22:40:00Z', last_block: 2 },
    base_version: 0,
  })

  // Desk skipped emits 2-op batch (aired on_air + aired skipped with explicit ended.outcome=skipped)
  const sk = buildSheetOps('skipped', 'd-s9.s1', 'Para 1.', now)
  expect(sk.length).toBe(2)
  expect(sk[1]).toMatchObject({
    by: 'phone',
    op: 'aired',
    id: 'd-s9.s1',
    state: 'skipped',
    ended: { outcome: 'skipped', at: '2026-12-31T22:40:00Z', last_block: 0 },
    base_version: 0,
  })

  // Desk remove emits 1 listener remove op
  const rm = buildSheetOps('remove', 'd-s9.s3', '', now)
  expect(rm.length).toBe(1)
  expect(rm[0]).toMatchObject({ by: 'listener', op: 'remove', id: 'd-s9.s3', base_version: 0 })

  // Verify POST /api/autoradio/sheet/ops carries X-Choir-Computer and { ops }
  let postedBody = ''
  let postedComp = ''
  const fakeFetch = (async (input: string, init: RequestInit = {}) => {
    const h = Object.fromEntries(Object.entries((init.headers ?? {}) as Record<string, string>).map(([k, v]) => [k.toLowerCase(), String(v)]))
    if (input.endsWith('/auth/session')) return new Response(JSON.stringify({ authenticated: true, user: { id: 'owner-1' } }), { status: 200 })
    if (input.endsWith('/api/compute/status')) return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-9', kind: 'interactive', current: true }] }), { status: 200 })
    if (input.endsWith('/api/autoradio/sheet/ops')) {
      postedBody = String(init.body ?? '')
      postedComp = h['x-choir-computer'] ?? ''
      return new Response(JSON.stringify({ version: 15, results: [] }), { status: 200 })
    }
    return new Response('not found', { status: 404 })
  }) as unknown as typeof fetch

  const opRes = await sheetOpsClient(fakeFetch, 'https://choir.news')('owner-1', 'finished', 'd-s9.s1', 'Para 1.\n\nPara 2.')
  expect(opRes.state).toBe('ok')
  expect(postedComp).toBe('comp-9')
  expect(JSON.parse(postedBody).ops.length).toBe(2)
})

test('S4: contract persists seenStories, loads server run sheet on launch, and reports ops on playback events', () => {
  const contract = readFileSync(new URL('./app.contract', import.meta.url), 'utf8')
  expect(contract).toContain('state seenStories: string[160] = [] persist')
  expect(contract).toContain('state seenOwner = "" persist')
  expect(contract).toContain('mutation sheetReply as shape SheetResult')
  expect(contract).toContain('mutation sheetOpsReply as shape SheetOpsResult queue')
  expect(contract).toContain('loadRunSheet(')
  expect(contract).toContain('reportSheetOps(')
  // B1/B2: native applyDeck diffs cumulative deck.endedIds against deckEndedSeen and reverses newest-first endedIds to oldest-first for server settlement
  expect(contract).toContain('state deckEndedSeen: string[] = []')
  expect(contract).toContain('let freshEndedIds = diffEndedIds(deck.endedIds, deckEndedSeen)')
  expect(contract).toContain('deckEndedSeen = deckEndedSeen.concat(freshEndedIds)')
  expect(contract).toContain('let finishedDesk = reverseTracks(finishedRows.filter(t => t.id.startsWith("d-")))')
  // N5: account switch / sign-in clears seenStories and waits for desk clear before loading new owner sheet
  expect(contract).toContain('derive pendingSeenClear =')
  expect(contract).toContain('derive pendingDeskClear =')
  expect(contract).toContain('!pendingSeenClear && !pendingDeskClear')
  // N6: epoch repair triggers run-sheet re-fetch
  expect(contract).toContain('task syncSheetEpoch when')
})

test('S5: B1/N1/N2/N3/N4/N6 edge cases (heard-anchored transitions, mentioned cites, failed outcome, epoch + owner confirm)', async () => {
  const frontA = baseTrack({ id: 'summary:story-a', route: 'story-a', articleRevision: 3, title: 'Story A' })
  const frontB = baseTrack({ id: 'summary:story-b', route: 'story-b', articleRevision: 1, title: 'Story B' })
  const frontC = baseTrack({ id: 'summary:story-c', route: 'story-c', articleRevision: 2, title: 'Story C' })

  // N1 + N2: leading transition anchored to immediately preceding heard entry survives;
  // role="mentioned" cite is excluded from heardKeys while role="subject" is included.
  const serverSheet = {
    version: 20,
    sheet_epoch: 2,
    on_air: '',
    entries: [
      {
        id: 'd-s9.s0',
        kind: 'story',
        placed_by: 'desk',
        state: 'heard',
        title: 'Heard A',
        text: 'Heard script.',
        source: { ref: 'pub:story-c@v2', label: 'Mentioned source fallback' },
        cites: [
          { ref: 'pub:story-a@v3', role: 'subject', label: 'Story A' },
          { ref: 'pub:story-c@v2', role: 'mentioned', label: 'Story C mentioned only' },
        ],
      },
      {
        id: 'd-s9.s1',
        kind: 'transition',
        placed_by: 'desk',
        state: 'ahead',
        title: '',
        text: 'From Story A into Story B.',
        between: { after: 'd-s9.s0', before: 'd-s9.s2' },
      },
      {
        id: 'd-s9.s2',
        kind: 'story',
        placed_by: 'desk',
        state: 'ahead',
        title: 'Story B',
        text: 'Desk script for Story B.',
        cites: [{ ref: 'pub:story-b@v1', role: 'subject', label: 'Story B' }],
      },
      // Two consecutive unanchored trailing transitions must BOTH be dropped
      {
        id: 'd-s9.s3',
        kind: 'transition',
        placed_by: 'desk',
        state: 'ahead',
        title: '',
        text: 'Trailing bridge 1.',
      },
      {
        id: 'd-s9.s4',
        kind: 'transition',
        placed_by: 'desk',
        state: 'ahead',
        title: '',
        text: 'Trailing bridge 2.',
      },
    ],
  }
  const parsed = sheetToTracks(serverSheet, [frontA, frontB, frontC])
  expect(parsed.activeTracks.map(t => t.id)).toEqual(['d-s9.s1', 'd-s9.s2'])
  expect(parsed.activeTracks[0].record).toBe('desk:transition|d-s9.s0|d-s9.s2')
  expect(parsed.heardKeys).toContain('story-a@v3')
  expect(parsed.heardKeys).not.toContain('story-c@v2')

  // N3: failed outcome settles no forecast (state: skipped, ended.outcome: failed)
  const now = new Date('2026-12-31T22:55:00Z')
  const failOps = buildSheetOps('failed', 'd-s9.s2', 'Desk script.', now)
  expect(failOps.length).toBe(2)
  expect(failOps[1]).toMatchObject({
    by: 'phone',
    op: 'aired',
    id: 'd-s9.s2',
    state: 'skipped',
    ended: { outcome: 'failed', at: '2026-12-31T22:55:00Z', last_block: 0 },
  })

  // N6: sheetOpsClient returns sheet_epoch and fails closed if owner changed before response settles
  let sessionReads = 0
  const okFetch = (async (input: string) => {
    if (input.endsWith('/auth/session')) {
      sessionReads++
      return new Response(JSON.stringify({ authenticated: true, user: { id: 'owner-1' } }), { status: 200 })
    }
    if (input.endsWith('/api/compute/status')) return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-9', kind: 'interactive', current: true }] }), { status: 200 })
    if (input.endsWith('/api/autoradio/sheet/ops')) return new Response(JSON.stringify({ version: 21, sheet_epoch: 3, results: [] }), { status: 200 })
    return new Response('not found', { status: 404 })
  }) as unknown as typeof fetch
  const okRes = await sheetOpsClient(okFetch, 'https://choir.news')('owner-1', 'failed', 'd-s9.s2', 'Desk script.')
  expect(okRes).toEqual({ state: 'ok', owner: 'owner-1', version: 21, epoch: 3 })
  expect(sessionReads).toBe(2)

  // Owner switched mid-flight between preflight and POST settlement -> returns 'out'
  let driftReads = 0
  const driftFetch = (async (input: string) => {
    if (input.endsWith('/auth/session')) {
      driftReads++
      const id = driftReads === 1 ? 'owner-1' : 'owner-2'
      return new Response(JSON.stringify({ authenticated: true, user: { id } }), { status: 200 })
    }
    if (input.endsWith('/api/compute/status')) return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-9', kind: 'interactive', current: true }] }), { status: 200 })
    if (input.endsWith('/api/autoradio/sheet/ops')) return new Response(JSON.stringify({ version: 21, sheet_epoch: 3, results: [] }), { status: 200 })
    return new Response('not found', { status: 404 })
  }) as unknown as typeof fetch
  const driftRes = await sheetOpsClient(driftFetch, 'https://choir.news')('owner-1', 'finished', 'd-s9.s2', 'Desk script.')
  expect(driftRes.state).toBe('out')
})

test('O1: timeOfDayPhrase and buildWelcomeTrack craft clean local greetings without polluting sheet ops', () => {
  expect(timeOfDayPhrase(new Date(2026, 11, 31, 8, 15))).toBe('Good morning')
  expect(timeOfDayPhrase(new Date(2026, 11, 31, 14, 0))).toBe('Good afternoon')
  expect(timeOfDayPhrase(new Date(2026, 11, 31, 20, 30))).toBe('Good evening')
  expect(timeOfDayPhrase(new Date(2026, 11, 31, 23, 45))).toBe('Good evening')

  const s1 = baseTrack({ id: 'd-s1', route: 'story-a', title: 'Markets steady after rate pause.' })
  const bridge = baseTrack({ id: 'd-b1', route: '', title: 'Autoradio', record: 'desk:transition|d-s1|d-s2' })
  const s2 = baseTrack({ id: 'd-s2', route: 'story-b', title: 'New fusion milestone' })
  const s3 = baseTrack({ id: 'd-s3', route: 'story-c', title: 'Antarctic ice survey' })
  const clip = baseTrack({ id: 'd-c1', route: 'story-a', title: 'Episode 12', show: 'The Ezra Show', record: '{"clip_id":"clip-1234567890ab"}' })

  // Fresh launch greeting
  const fresh = buildWelcomeTrack([s1, bridge, s2, s3], false, new Date(2026, 11, 31, 21, 0))
  expect(fresh).not.toBeNull()
  expect(fresh!.id).toBe('welcome-back-d-s1')
  expect(fresh!.id.startsWith('d-')).toBe(false)
  expect(fresh!.record).toBe('desk:opening')
  expect(fresh!.title).toBe('Welcome to Autoradio')
  expect(fresh!.show).toBe('Autoradio')
  expect(fresh!.route).toBe('')
  expect(fresh!.quote).toBe('Good evening, welcome to Autoradio — starting with Markets steady after rate pause, and after that, New fusion milestone and Antarctic ice survey.')
  expect(buildSheetOps('finished', fresh!.id, fresh!.quote)).toEqual([])

  // Resuming greeting uses podcast show name when first item is a clip/episode
  const resuming = buildWelcomeTrack([clip, s2], true, new Date(2026, 11, 31, 9, 0))
  expect(resuming).not.toBeNull()
  expect(resuming!.title).toBe('Welcome back')
  expect(resuming!.quote).toBe('Good morning, welcome back to Autoradio — picking up with The Ezra Show, and after that, New fusion milestone.')

  // Returns null if queue is empty, already starts with opening/transition, or starts with YouTube
  expect(buildWelcomeTrack([], false)).toBeNull()
  expect(buildWelcomeTrack([bridge, s2], true)).toBeNull()
  expect(buildWelcomeTrack([baseTrack({ id: 'd-open', record: 'desk:opening', quote: 'Hi' }), s1], true)).toBeNull()
  expect(buildWelcomeTrack([baseTrack({ id: 'youtube:abc', record: 'youtube:abc' })], false)).toBeNull()
})

test('O2: sheetClient requests cause=open on empty run sheet when allowOpen is true and falls back cleanly on error', async () => {
  const s1 = baseTrack({ id: 'front-a', route: 'story-a', articleRevision: 2, title: 'Story A' })
  const s2 = baseTrack({ id: 'front-b', route: 'story-b', articleRevision: 1, title: 'Story B' })
  let postedBody: Record<string, unknown> | null = null
  let progCalls = 0
  const okOpenFetch = (async (input: string, init: RequestInit = {}) => {
    if (input.endsWith('/auth/session')) return new Response(JSON.stringify({ authenticated: true, user: { id: 'owner-1' } }), { status: 200 })
    if (input.endsWith('/api/compute/status')) return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-1', kind: 'interactive', current: true }] }), { status: 200 })
    if (input.endsWith('/api/autoradio/sheet')) return new Response(JSON.stringify({ version: 1, sheet_epoch: 0, on_air: '', entries: [] }), { status: 200 })
    if (input.endsWith('/api/autoradio/programme')) {
      progCalls++
      postedBody = JSON.parse(String(init.body ?? '{}'))
      const sse = [
        'event: stretch',
        'data: {"stretch_id":"st-open"}',
        '',
        'event: segment',
        'data: {"segment_id":"st-open.s0","entry_id":"d-st-open.s0","kind":"opening","title":"","text":"Good evening, welcome to Autoradio. Two stories lead tonight."}',
        '',
        'event: done',
        'data: {}',
        '',
      ].join('\n')
      return new Response(sse, { status: 200, headers: { 'content-type': 'text/event-stream' } })
    }
    return new Response('not found', { status: 404 })
  }) as unknown as typeof fetch

  // allowOpen=true calls cause=open and returns the desk opening track
  const res = await sheetClient(okOpenFetch, 'https://choir.news')('owner-1', [s1, s2], 1, [], [], true, true)
  expect(res.state).toBe('ok')
  expect(progCalls).toBe(1)
  expect(postedBody?.cause).toBe('open')
  expect(res.activeTracks.length).toBe(1)
  expect(res.activeTracks[0]).toMatchObject({
    id: 'd-st-open.s0',
    record: 'desk:opening',
    title: 'Opening',
    show: 'Autoradio',
    quote: 'Good evening, welcome to Autoradio. Two stories lead tonight.',
  })

  // allowOpen=false (e.g. mid-session epoch refresh) does NOT call cause=open or prepend welcome
  progCalls = 0
  const noOpenRes = await sheetClient(okOpenFetch, 'https://choir.news')('owner-1', [s1, s2], 2, [], [], false, true)
  expect(noOpenRes.state).toBe('ok')
  expect(progCalls).toBe(0)
  expect(noOpenRes.activeTracks).toEqual([])

  // If cause=open fails (500) and includeWelcome=true, falls back to local welcome track instead of failing launch
  const failOpenFetch = (async (input: string) => {
    if (input.endsWith('/auth/session')) return new Response(JSON.stringify({ authenticated: true, user: { id: 'owner-1' } }), { status: 200 })
    if (input.endsWith('/api/compute/status')) return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-1', kind: 'interactive', current: true }] }), { status: 200 })
    if (input.endsWith('/api/autoradio/sheet')) return new Response(JSON.stringify({ version: 1, sheet_epoch: 0, on_air: '', entries: [] }), { status: 200 })
    if (input.endsWith('/api/autoradio/programme')) return new Response('boom', { status: 500 })
    return new Response('not found', { status: 404 })
  }) as unknown as typeof fetch
  const fallbackRes = await sheetClient(failOpenFetch, 'https://choir.news')('owner-1', [s1, s2], 3, [], [], true, true)
  expect(fallbackRes.state).toBe('ok')
  expect(fallbackRes.activeTracks.length).toBe(1)
  expect(fallbackRes.activeTracks[0].id).toBe('welcome-back-front-a')
  expect(fallbackRes.activeTracks[0].record).toBe('desk:opening')

  // If cause=open returns 401 (signed out mid-flight), fail closed with state='out'
  const outOpenFetch = (async (input: string) => {
    if (input.endsWith('/auth/session')) return new Response(JSON.stringify({ authenticated: true, user: { id: 'owner-1' } }), { status: 200 })
    if (input.endsWith('/api/compute/status')) return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-1', kind: 'interactive', current: true }] }), { status: 200 })
    if (input.endsWith('/api/autoradio/sheet')) return new Response(JSON.stringify({ version: 1, sheet_epoch: 0, on_air: '', entries: [] }), { status: 200 })
    if (input.endsWith('/api/autoradio/programme')) return new Response('unauth', { status: 401 })
    return new Response('not found', { status: 404 })
  }) as unknown as typeof fetch
  const outRes = await sheetClient(outOpenFetch, 'https://choir.news')('owner-1', [s1, s2], 4, [], [], true, true)
  expect(outRes.state).toBe('out')
})

test('O3: sheetClient prepends welcome-back on native resume without duplicating openings or breaking Web', async () => {
  const s1 = baseTrack({ id: 'front-a', route: 'story-a', articleRevision: 2, title: 'Story A' })
  const s2 = baseTrack({ id: 'front-b', route: 'story-b', articleRevision: 1, title: 'Story B' })
  let progCalls = 0
  const makeResumeFetch = (entries: unknown[]) => (async (input: string) => {
    if (input.endsWith('/auth/session')) return new Response(JSON.stringify({ authenticated: true, user: { id: 'owner-1' } }), { status: 200 })
    if (input.endsWith('/api/compute/status')) return new Response(JSON.stringify({ computers: [{ computer_id: 'comp-1', kind: 'interactive', current: true }] }), { status: 200 })
    if (input.endsWith('/api/autoradio/sheet')) return new Response(JSON.stringify({ version: 5, sheet_epoch: 0, on_air: 'd-s1', entries }), { status: 200 })
    if (input.endsWith('/api/autoradio/programme')) {
      progCalls++
      return new Response('', { status: 500 })
    }
    return new Response('not found', { status: 404 })
  }) as unknown as typeof fetch

  const storyEntries = [
    { id: 'd-s1', kind: 'story', state: 'on_air', title: 'Story A', text: 'Body A.', cites: [{ ref: 'pub:story-a@v2', role: 'subject', label: 'Story A' }] },
    { id: 'd-t1', kind: 'transition', state: 'ahead', title: '', text: 'Next up B.', between: { after: 'd-s1', before: 'd-s2' } },
    { id: 'd-s2', kind: 'story', state: 'ahead', title: 'Story B', text: 'Body B.', cites: [{ ref: 'pub:story-b@v1', role: 'subject', label: 'Story B' }] },
  ]

  // Native resume (includeWelcome=true) prepends welcome-back before d-s1 and keeps d-t1 intact
  const nativeRes = await sheetClient(makeResumeFetch(storyEntries), 'https://choir.news')('owner-1', [s1, s2], 1, [], [], true, true)
  expect(progCalls).toBe(0)
  expect(nativeRes.activeTracks.map(t => t.id)).toEqual(['welcome-back-d-s1', 'd-s1', 'd-t1', 'd-s2'])
  expect(nativeRes.activeTracks[0].quote).toContain('welcome back to Autoradio')

  // Web resume (includeWelcome=false) returns sheet entries without prepending welcome-back
  const webRes = await sheetClient(makeResumeFetch(storyEntries), 'https://choir.news')('owner-1', [s1, s2], 2, [], [], true, false)
  expect(webRes.activeTracks.map(t => t.id)).toEqual(['d-s1', 'd-t1', 'd-s2'])

  // Sheet that already begins with an opening never gets a duplicate welcome-back
  const alreadyOpening = [
    { id: 'd-open', kind: 'opening', state: 'on_air', title: '', text: 'Good morning, welcome to Autoradio.' },
    { id: 'd-s1', kind: 'story', state: 'ahead', title: 'Story A', text: 'Body A.', cites: [{ ref: 'pub:story-a@v2', role: 'subject', label: 'Story A' }] },
    { id: 'd-t1', kind: 'transition', state: 'ahead', title: '', text: 'Next up B.', between: { after: 'd-s1', before: 'd-s2' } },
    { id: 'd-s2', kind: 'story', state: 'ahead', title: 'Story B', text: 'Body B.', cites: [{ ref: 'pub:story-b@v1', role: 'subject', label: 'Story B' }] },
  ]
  const noDupRes = await sheetClient(makeResumeFetch(alreadyOpening), 'https://choir.news')('owner-1', [s1, s2], 3, [], [], true, true)
  expect(noDupRes.activeTracks.map(t => t.id)).toEqual(['d-open', 'd-s1', 'd-t1', 'd-s2'])
})

test('O4: contract wires local time-of-day greeting for native launch and allowOpen/includeWelcome for run sheet', () => {
  const contract = readFileSync(new URL('./app.contract', import.meta.url), 'utf8')
  expect(contract).toContain('resource greetingPhrase = timeOfDayGreeting()')
  expect(contract).toContain('fn prependLocalWelcome(')
  expect(contract).toContain('loadRunSheet(currentOwner, prepared, allSeenKeys, nextGen, (clips.ready ? clips.gen : 0), !seeded, page.platform != "web")')
  expect(contract).toContain('page.platform != "web" ? prependLocalWelcome(greetingPhrase, baseTracks) : baseTracks')
})
