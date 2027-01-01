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
  expect(contract).toContain('heard = heard.filter(t => !isDeskTrack(t))')
  expect(contract).toContain('deck.itemId.startsWith("d-")')
  expect(contract).toContain('tracks = pruneTransitions(past.concat([item]).concat(future), past.length)')
  expect(stage).toContain('programme')
})
