import { stripCitations } from '../AutoradioLab/citation-text.ts'
import { playableClip } from './playable-clip.ts'
import { withDeadline } from './timeout-host.ts'

export type ProgrammeTrack = {
  imageUrl: string
  imageAlt: string
  imageCredit: string
  id: string
  title: string
  dek: string
  route: string
  clipVersion: number
  articleRevision: number
  show: string
  episodeTitle: string
  quote: string
  record: string
  start: number
  end: number
  durationSeconds: number
}

export type ProgrammeCite = {
  ref: string
  role: string
  label: string
}

export type ProgrammeClipRef = {
  clip_id: string
  story_ref: string
  seconds: number
  audio_url?: string
  start?: number
  end?: number
  show?: string
  episode_title?: string
  story_title?: string
  route?: string
  version?: number
  relocatable?: boolean
}

export type ProgrammeSegment = {
  stretch_id: string
  segment_id: string
  entry_id: string
  kind: string
  title: string
  text: string
  cites: ProgrammeCite[]
  between?: { after: string; before: string }
  clip?: ProgrammeClipRef
}

export type ProgrammeResult = {
  state: string
  owner: string
  generation: number
  anchorId: string
  tracks: ProgrammeTrack[]
}

export type SheetResult = {
  state: string
  owner: string
  generation: number
  version: number
  epoch: number
  onAirId: string
  activeTracks: ProgrammeTrack[]
  heardTracks: ProgrammeTrack[]
  heardKeys: string[]
}

export type SheetOpsResult = {
  state: string
  owner: string
  version: number
  epoch: number
}

export type SheetOpPayload = {
  op_id: string
  by: 'phone' | 'listener'
  op: 'aired' | 'remove'
  id: string
  state?: 'on_air' | 'heard' | 'skipped'
  ended?: { outcome: 'finished' | 'skipped' | 'failed'; at: string; last_block: number }
  base_version: number
}

const ORIGIN = 'https://choir.news'
const MAX_CANDIDATES = 40
const MAX_AHEAD = 20
const MAX_TITLE_BYTES = 300
const MAX_DEK_BYTES = 1000
const MAX_CLIP_LINE_BYTES = 200
const MAX_CLIP_QUOTE_BYTES = 400
const MAX_TZ_BYTES = 64
const VALID_CLIP_ID = /^clip-[0-9a-f]{12,64}$/
const VALID_ROUTE = /^[^\s@#\u0000-\u001f\u007f]{1,256}$/
const VALID_REQUEST_ID = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/
const KNOWN_KINDS = new Set([
  'opening',
  'ident',
  'transition',
  'bridge',
  'story',
  'update',
  'headlines',
  'podcast_clip',
])

const encoder = new TextEncoder()

function utf8Bytes(s: string): number {
  return encoder.encode(s).length
}

function cutUtf8(s: string, maxBytes: number): string {
  if (utf8Bytes(s) <= maxBytes) return s
  let out = ''
  let used = 0
  for (const ch of s) {
    const n = utf8Bytes(ch)
    if (used + n > maxBytes) break
    out += ch
    used += n
  }
  return out.trim()
}

function oneLine(s: string, maxBytes: number): string {
  const cleaned = s.replace(/[\u0000-\u001f\u007f]+/g, ' ').replace(/\s+/g, ' ').trim()
  return cutUtf8(cleaned, maxBytes)
}

function sanitizeEntryId(segmentId: string): string {
  let out = 'd-'
  for (const ch of segmentId) {
    const code = ch.charCodeAt(0)
    const ok =
      (code >= 0x30 && code <= 0x39) ||
      (code >= 0x41 && code <= 0x5a) ||
      (code >= 0x61 && code <= 0x7a) ||
      code === 0x5f ||
      code === 0x2e ||
      code === 0x2d
    out += ok ? ch : '-'
    if (out.length >= 64) break
  }
  return out
}

function parseClipFromTrack(track: ProgrammeTrack): {
  clip_id: string
  show: string
  episode_title: string
  seconds: number
  quote: string
} | null {
  if (!track.record || !track.record.startsWith('{')) return null
  try {
    const raw = JSON.parse(track.record) as Record<string, unknown>
    const clipId = typeof raw.clip_id === 'string' ? raw.clip_id.trim() : ''
    if (!VALID_CLIP_ID.test(clipId)) return null
    const show = oneLine(typeof raw.show === 'string' ? raw.show : track.show, MAX_CLIP_LINE_BYTES)
    const episodeTitle = oneLine(
      typeof raw.episode_title === 'string' ? raw.episode_title : track.episodeTitle,
      MAX_CLIP_LINE_BYTES,
    )
    const quote = oneLine(typeof raw.quote === 'string' ? raw.quote : track.quote, MAX_CLIP_QUOTE_BYTES)
    const start = typeof raw.start === 'number' && Number.isFinite(raw.start) ? raw.start : track.start
    const end = typeof raw.end === 'number' && Number.isFinite(raw.end) ? raw.end : track.end
    const rawSec =
      end > start
        ? end - start
        : typeof raw.duration_seconds === 'number' && Number.isFinite(raw.duration_seconds)
          ? raw.duration_seconds
          : track.durationSeconds
    const seconds = Math.round(rawSec)
    if (!show || !episodeTitle || !quote || seconds < 5 || seconds > 900) return null
    return { clip_id: clipId, show, episode_title: episodeTitle, seconds, quote }
  } catch {
    return null
  }
}

function localTimeRFC3339(now: Date, tzOffsetMinutes?: number): string {
  const offsetMin = tzOffsetMinutes ?? now.getTimezoneOffset()
  if (!Number.isFinite(offsetMin) || offsetMin === 0) {
    return now.toISOString().replace(/\.\d{3}Z$/, 'Z')
  }
  const shifted = new Date(now.getTime() - offsetMin * 60_000)
  const sign = offsetMin > 0 ? '-' : '+'
  const abs = Math.abs(Math.round(offsetMin))
  const hh = String(Math.floor(abs / 60)).padStart(2, '0')
  const mm = String(abs % 60).padStart(2, '0')
  return shifted.toISOString().replace(/\.\d{3}Z$/, `${sign}${hh}:${mm}`)
}

export function buildProgrammeRequest(
  requestId: string,
  cause: string,
  aheadTitles: string[],
  candidates: ProgrammeTrack[],
  now: Date = new Date(),
  tz = '',
  tzOffsetMinutes?: number,
): Record<string, unknown> {
  const safeCause = cause === 'open' || cause === 'extend' ? cause : 'extend'
  const safeRequestId = VALID_REQUEST_ID.test(requestId) ? requestId : 'req-' + Date.now()
  const safeTz = tz ? oneLine(tz, MAX_TZ_BYTES) : ''

  const cleanAhead = aheadTitles
    .map(t => oneLine(t, MAX_TITLE_BYTES))
    .filter(t => t !== '')
    .slice(0, MAX_AHEAD)

  const seenRefs = new Set<string>()
  const seenClipIds = new Set<string>()
  const outCandidates: Array<Record<string, unknown>> = []

  for (const track of candidates) {
    if (outCandidates.length >= MAX_CANDIDATES) break
    const route = (track.route || '').trim()
    if (!route || !VALID_ROUTE.test(route) || utf8Bytes(route) > 256) continue
    const version = Number.isSafeInteger(track.articleRevision) && track.articleRevision > 0 ? track.articleRevision : 1
    const ref = `pub:${route}@v${version}`
    if (seenRefs.has(ref)) continue
    const title = oneLine(track.title || '', MAX_TITLE_BYTES)
    if (!title) continue
    const dek = oneLine(track.dek || track.quote || title, MAX_DEK_BYTES) || title

    const entry: Record<string, unknown> = { route, version, title, dek }
    const clip = parseClipFromTrack(track)
    if (clip && !seenClipIds.has(clip.clip_id)) {
      seenClipIds.add(clip.clip_id)
      entry.clips = [clip]
    }
    seenRefs.add(ref)
    outCandidates.push(entry)
  }

  const body: Record<string, unknown> = {
    request_id: safeRequestId,
    cause: safeCause,
    local_time: localTimeRFC3339(now, tzOffsetMinutes),
    candidates: outCandidates,
  }
  if (safeTz) {
    body.tz = safeTz
  }
  if (cleanAhead.length > 0) {
    body.ahead_titles = cleanAhead
  }
  return body
}

function parseJsonObject(raw: string): Record<string, unknown> | null {
  try {
    const val = JSON.parse(raw)
    return val && typeof val === 'object' && !Array.isArray(val) ? (val as Record<string, unknown>) : null
  } catch {
    return null
  }
}

export function parseProgrammeStream(raw: string): ProgrammeSegment[] {
  const segments: ProgrammeSegment[] = []
  const lines = raw.replace(/\r\n/g, '\n').replace(/\r/g, '\n').split('\n')
  let sseEvent = 'message'
  let stretchId = 'local'
  let seen = 0

  const handleObject = (eventName: string, obj: Record<string, unknown>) => {
    if (eventName === 'stretch') {
      if (typeof obj.stretch_id === 'string' && obj.stretch_id.trim()) {
        stretchId = obj.stretch_id.trim()
      }
      return
    }
    if (eventName !== 'segment' && eventName !== 'message') return

    const rawKind = typeof obj.kind === 'string' ? obj.kind.trim() : ''
    if (!KNOWN_KINDS.has(rawKind)) return
    const kind = rawKind === 'ident' ? 'opening' : rawKind === 'bridge' ? 'transition' : rawKind
    const text = typeof obj.text === 'string' ? obj.text.trim() : ''
    if (!text) return

    const n = seen++
    const st = typeof obj.stretch_id === 'string' && obj.stretch_id.trim() ? obj.stretch_id.trim() : stretchId
    const segId = typeof obj.segment_id === 'string' && obj.segment_id.trim() ? obj.segment_id.trim() : `${st}.s${n}`
    const entryId =
      typeof obj.entry_id === 'string' && obj.entry_id.trim()
        ? obj.entry_id.trim().slice(0, 64)
        : sanitizeEntryId(segId)
    const title = typeof obj.title === 'string' ? obj.title.trim() : ''

    const cites: ProgrammeCite[] = []
    if (Array.isArray(obj.cites)) {
      for (const c of obj.cites) {
        if (typeof c === 'string' && c.trim()) {
          cites.push({ ref: c.trim(), role: 'mentioned', label: '' })
        } else if (c && typeof c === 'object') {
          const d = c as Record<string, unknown>
          const ref = typeof d.ref === 'string' ? d.ref.trim() : ''
          if (ref) {
            cites.push({
              ref,
              role: typeof d.role === 'string' ? d.role.trim() : 'mentioned',
              label: typeof d.label === 'string' ? d.label.trim() : '',
            })
          }
        }
      }
    }

    let between: ProgrammeSegment['between']
    const b = obj.between
    if (b && typeof b === 'object' && !Array.isArray(b)) {
      const bo = b as Record<string, unknown>
      const after = typeof bo.after_segment === 'string' ? bo.after_segment.trim() : typeof bo.after === 'string' ? bo.after.trim() : ''
      const before = typeof bo.before_segment === 'string' ? bo.before_segment.trim() : typeof bo.before === 'string' ? bo.before.trim() : ''
      if (after && before) between = { after, before }
    }

    let clip: ProgrammeClipRef | undefined
    const c = obj.clip
    if (c && typeof c === 'object' && !Array.isArray(c)) {
      const co = c as Record<string, unknown>
      const clipId = typeof co.clip_id === 'string' ? co.clip_id.trim() : ''
      if (clipId) {
        clip = {
          clip_id: clipId,
          story_ref: typeof co.story_ref === 'string' ? co.story_ref.trim() : '',
          seconds: typeof co.seconds === 'number' && Number.isFinite(co.seconds) ? co.seconds : 0,
          audio_url: typeof co.audio_url === 'string' ? co.audio_url.trim() : undefined,
          start: typeof co.start === 'number' && Number.isFinite(co.start) ? co.start : undefined,
          end: typeof co.end === 'number' && Number.isFinite(co.end) ? co.end : undefined,
          show: typeof co.show === 'string' ? co.show.trim() : undefined,
          episode_title: typeof co.episode_title === 'string' ? co.episode_title.trim() : undefined,
          story_title: typeof co.story_title === 'string' ? co.story_title.trim() : undefined,
          route: typeof co.route === 'string' ? co.route.trim().replace(/^\/+/, '') : undefined,
          version: typeof co.version === 'number' && Number.isSafeInteger(co.version) ? co.version : undefined,
          relocatable: typeof co.relocatable === 'boolean' ? co.relocatable : undefined,
        }
      }
    }

    if (kind === 'podcast_clip' && !clip) return

    segments.push({
      stretch_id: st,
      segment_id: segId,
      entry_id: entryId,
      kind,
      title,
      text,
      cites,
      between,
      clip,
    })
  }

  for (const line of lines) {
    if (line.startsWith(':')) continue
    if (line.trim() === '') {
      sseEvent = 'message'
      continue
    }
    if (line.startsWith('event:')) {
      sseEvent = line.slice(6).trim() || 'message'
      continue
    }
    if (line.startsWith('data:')) {
      let payload = line.slice(5)
      if (payload.startsWith(' ')) payload = payload.slice(1)
      const name = sseEvent
      sseEvent = 'message'
      const obj = parseJsonObject(payload)
      if (obj) handleObject(name, obj)
      continue
    }
    if (line.startsWith('{')) {
      const obj = parseJsonObject(line)
      if (obj) {
        const name = typeof obj.type === 'string' ? obj.type : typeof obj.event === 'string' ? obj.event : 'segment'
        handleObject(name, obj)
      }
    }
  }

  return segments
}

function parsePubRef(ref: string): { route: string; version: number } | null {
  if (!ref.startsWith('pub:')) return null
  const rest = ref.slice(4)
  const at = rest.indexOf('@v')
  if (at > 0) {
    const route = rest.slice(0, at).trim()
    const version = Number.parseInt(rest.slice(at + 2), 10)
    return route ? { route, version: Number.isSafeInteger(version) && version > 0 ? version : 0 } : null
  }
  const route = rest.trim()
  return route ? { route, version: 0 } : null
}

function transitionParts(record: string): { after: string; before: string } | null {
  if (!record.startsWith('desk:transition')) return null
  const parts = record.split('|')
  if (parts.length < 3) return { after: '', before: '' }
  return { after: parts[1] ?? '', before: parts[2] ?? '' }
}

export function isDeskTrack(track: ProgrammeTrack): boolean {
  return track.record.startsWith('desk:') || track.id.startsWith('d-')
}

export function pruneOrphanTransitions(rows: ProgrammeTrack[], floorIdx: number): ProgrammeTrack[] {
  const keepAt = (list: ProgrammeTrack[], pos: number): boolean => {
    const row = list.at(pos)
    if (!row || pos <= floorIdx) return true
    const pair = transitionParts(row.record)
    if (!pair) return true
    const prevId = pos > 0 ? list.at(pos - 1)?.id ?? '' : ''
    const nextId = pos + 1 < list.length ? list.at(pos + 1)?.id ?? '' : ''
    if (pair.after && prevId !== pair.after) return false
    if (pair.before && nextId !== pair.before) return false
    return true
  }
  let cur = rows.slice()
  for (let pass = 0; pass < 3; pass++) {
    const next = cur.filter((_, i) => keepAt(cur, i))
    if (next.length === cur.length) return next
    cur = next
  }
  return cur
}

export function segmentsToTracks(
  segments: ProgrammeSegment[],
  referenceTracks: ProgrammeTrack[],
  aheadTrackIds: string[],
): ProgrammeTrack[] {
  const byRoute = new Map<string, ProgrammeTrack>()
  const byClipId = new Map<string, ProgrammeTrack>()
  for (const t of referenceTracks) {
    if (t.route && !byRoute.has(t.route)) byRoute.set(t.route, t)
    const clip = parseClipFromTrack(t)
    if (clip && !byClipId.has(clip.clip_id)) byClipId.set(clip.clip_id, t)
  }

  // First pass: materialize non-transition tracks so we know which segment IDs survive.
  const segIdToEntryId = new Map<string, string>()
  const materialized = new Map<number, ProgrammeTrack>()

  for (let i = 0; i < segments.length; i++) {
    const seg = segments.at(i)
    if (!seg || seg.kind === 'transition') continue

    const spoken = stripCitations(seg.text).trim()
    if (!spoken) continue

    if (seg.kind === 'podcast_clip') {
      const refClip = seg.clip
      if (!refClip) continue
      const local = byClipId.get(refClip.clip_id)
      // Playback on Web (cut.ts) and native (Provider.swift / Deck.kt) requires a
      // verified fingerprint; never synthesize a fingerprint-less clip record.
      if (local && local.record.startsWith('{') && playableClip(local.record) !== null) {
        const citedPub = seg.cites.map(c => parsePubRef(c.ref)).find(Boolean) ?? parsePubRef(refClip.story_ref)
        const storyMatch =
          (refClip.route ? byRoute.get(refClip.route) : undefined) ??
          (citedPub ? byRoute.get(citedPub.route) : undefined) ??
          local
        const track: ProgrammeTrack = {
          ...local,
          imageUrl: local.imageUrl || storyMatch?.imageUrl || '',
          imageAlt: local.imageAlt || storyMatch?.imageAlt || '',
          imageCredit: local.imageCredit || storyMatch?.imageCredit || '',
          route: local.route || refClip.route || citedPub?.route || storyMatch?.route || '',
          articleRevision: local.articleRevision || storyMatch?.articleRevision || refClip.version || citedPub?.version || 0,
          id: seg.entry_id,
          title: oneLine(seg.title || local.title || refClip.episode_title || refClip.show || 'Podcast clip', MAX_TITLE_BYTES),
          quote: local.quote || spoken,
        }
        materialized.set(i, track)
        segIdToEntryId.set(seg.segment_id, track.id)
      }
      continue
    }

    if (seg.kind === 'opening') {
      const track: ProgrammeTrack = {
        imageUrl: '',
        imageAlt: '',
        imageCredit: '',
        id: seg.entry_id,
        title: 'Opening',
        dek: '',
        route: '',
        clipVersion: 0,
        articleRevision: 0,
        show: 'Autoradio',
        episodeTitle: '',
        quote: spoken,
        record: 'desk:opening',
        start: 0,
        end: 0,
        durationSeconds: 0,
      }
      materialized.set(i, track)
      segIdToEntryId.set(seg.segment_id, track.id)
      continue
    }

    // story, update, headlines
    const citedPub = seg.cites.map(c => parsePubRef(c.ref)).find(Boolean)
    const matched = citedPub ? byRoute.get(citedPub.route) : undefined
    const route = matched?.route ?? citedPub?.route ?? ''
    const articleRevision = matched?.articleRevision ?? citedPub?.version ?? 0
    const title = oneLine(seg.title || matched?.title || 'Autoradio', MAX_TITLE_BYTES)

    const track: ProgrammeTrack = {
      imageUrl: matched?.imageUrl ?? '',
      imageAlt: matched?.imageAlt ?? '',
      imageCredit: matched?.imageCredit ?? '',
      id: seg.entry_id,
      title,
      dek: matched?.dek ?? '',
      route,
      clipVersion: 0,
      articleRevision,
      show: '',
      episodeTitle: '',
      quote: spoken,
      record: 'desk:story',
      start: 0,
      end: 0,
      durationSeconds: 0,
    }
    materialized.set(i, track)
    segIdToEntryId.set(seg.segment_id, track.id)
  }

  const resolveNeighbour = (ref: string, stretchId: string): string | null => {
    if (!ref) return null
    if (ref.startsWith('ahead:')) {
      const n = Number.parseInt(ref.slice(6), 10)
      if (!Number.isSafeInteger(n) || n < 1 || n > aheadTrackIds.length) return null
      return aheadTrackIds.at(n - 1) || null
    }
    const direct = segIdToEntryId.get(ref)
    if (direct) return direct
    if (/^s\d+$/.test(ref)) {
      const qualified = segIdToEntryId.get(`${stretchId}.${ref}`)
      if (qualified) return qualified
    }
    return null
  }

  // Second pass: assemble final ordered list, validating each transition's between refs.
  const out: ProgrammeTrack[] = []
  for (let i = 0; i < segments.length; i++) {
    const seg = segments.at(i)
    if (!seg) continue
    if (seg.kind !== 'transition') {
      const tr = materialized.get(i)
      if (tr) out.push(tr)
      continue
    }
    const spoken = stripCitations(seg.text).trim()
    if (!spoken) continue

    let record = 'desk:transition'
    if (seg.between) {
      const afterId = resolveNeighbour(seg.between.after, seg.stretch_id)
      const beforeId = resolveNeighbour(seg.between.before, seg.stretch_id)
      if (!afterId || !beforeId || afterId === beforeId) continue
      record = `desk:transition|${afterId}|${beforeId}`
    }

    const track: ProgrammeTrack = {
      imageUrl: '',
      imageAlt: '',
      imageCredit: '',
      id: seg.entry_id,
      title: 'Autoradio',
      dek: '',
      route: '',
      clipVersion: 0,
      articleRevision: 0,
      show: 'Autoradio',
      episodeTitle: '',
      quote: spoken,
      record,
      start: 0,
      end: 0,
      durationSeconds: 0,
    }
    out.push(track)
    segIdToEntryId.set(seg.segment_id, track.id)
  }

  // Verify internal adjacency against a synthetic anchor prefix if the first
  // transition anchors to an ahead track; keep transitions whose `after` is an
  // ahead track (validated at splice time against the real queue). Bind
  // unanchored transitions to their concrete neighbours and drop trailing ones.
  const aheadSet = new Set(aheadTrackIds)
  const lastAheadId = aheadTrackIds.at(-1) ?? ''
  const validated: ProgrammeTrack[] = []
  for (let idx = 0; idx < out.length; idx++) {
    const row = out.at(idx)
    if (!row) continue
    const pair = transitionParts(row.record)
    if (!pair) {
      validated.push(row)
      continue
    }
    const prevId = idx > 0 ? out.at(idx - 1)?.id ?? '' : lastAheadId
    const nextId = idx + 1 < out.length ? out.at(idx + 1)?.id ?? '' : ''
    if (!nextId) continue
    if (pair.before && nextId !== pair.before) continue
    if (pair.after) {
      if (idx === 0) {
        if (!aheadSet.has(pair.after)) continue
      } else if (prevId !== pair.after) {
        continue
      }
      validated.push(row)
    } else if (prevId) {
      validated.push({ ...row, record: `desk:transition|${prevId}|${nextId}` })
    }
  }
  return validated
}

export function mergeProgrammeStretch(
  rows: ProgrammeTrack[],
  curIdx: number,
  incoming: ProgrammeTrack[],
  anchorId: string,
): ProgrammeTrack[] {
  const played = rows.slice(0, curIdx + 1)
  const future = rows.slice(curIdx + 1)
  const existingIds = new Set(rows.map(t => t.id))
  const currentRoute = rows.at(curIdx)?.route ?? ''
  const fresh = incoming.filter(
    t => !existingIds.has(t.id) && !(t.record === 'desk:story' && currentRoute !== '' && t.route === currentRoute),
  )
  if (fresh.length === 0) return rows

  const incomingIds = new Set(fresh.map(t => t.id))
  const coveredRoutes = new Set(fresh.filter(t => t.route !== '').map(t => t.route))
  const anchorPos = anchorId ? future.findIndex(t => t.id === anchorId) : -1
  const deskAhead = anchorPos >= 0 ? future.slice(0, anchorPos + 1) : future.filter(t => isDeskTrack(t))
  const deskIds = new Set(deskAhead.map(t => t.id))
  const fallback = future.filter(
    t => !deskIds.has(t.id) && !incomingIds.has(t.id) && (t.route === '' || !coveredRoutes.has(t.route)),
  )
  return pruneOrphanTransitions([...played, ...deskAhead, ...fresh, ...fallback], curIdx)
}

function mintRequestId(): string {
  return crypto.randomUUID()
}

export function selectProgrammeInputs(
  tracks: ProgrammeTrack[],
  index: number,
  heard: ProgrammeTrack[],
  prepared: ProgrammeTrack[],
  removedRoutes: string[],
  seenKeys: string[] = [],
): { ahead: ProgrammeTrack[]; candidates: ProgrammeTrack[] } {
  const isBridge = (t: ProgrammeTrack) =>
    t.record.startsWith('desk:transition') || t.record.startsWith('desk:opening')
  const played = tracks.slice(0, index + 1)
  const upcoming = tracks.slice(index + 1)
  const pastAnchor = played.filter(t => !isBridge(t)).slice(-1)
  const deskAhead = upcoming.filter(t => isDeskTrack(t) && !isBridge(t))
  const ahead = [...pastAnchor, ...deskAhead]

  const removedSet = new Set<string>(removedRoutes)
  const usedRoutes = new Set<string>(removedRoutes)
  const seenKeySet = new Set<string>(seenKeys.filter(Boolean))
  for (const t of [...played, ...heard, ...deskAhead]) {
    if (t.route) usedRoutes.add(t.route)
  }
  const isSeen = (t: ProgrammeTrack): boolean => {
    if (t.route && seenKeySet.has(t.route)) return true
    const key = storySeenKey(t)
    return key !== '' && seenKeySet.has(key)
  }
  const filtered = prepared.filter(t => t.route !== '' && !usedRoutes.has(t.route) && !isSeen(t))
  const unremoved = prepared.filter(t => t.route !== '' && !removedSet.has(t.route))
  return { ahead, candidates: filtered.length > 0 ? filtered : unremoved }
}

export function storySeenKey(track: ProgrammeTrack): string {
  if (!track.route || track.record.startsWith('episode:') || track.record.startsWith('youtube:') || track.record.startsWith('desk:transition') || track.record.startsWith('desk:opening')) {
    return ''
  }
  const route = track.route.trim()
  if (!route) return ''
  return Number.isSafeInteger(track.articleRevision) && track.articleRevision > 0
    ? `${route}@v${track.articleRevision}`
    : route
}

export function filterUnseenTracks(tracks: ProgrammeTrack[], seenKeys: string[]): ProgrammeTrack[] {
  if (tracks.length === 0 || seenKeys.length === 0) return tracks
  const set = new Set<string>(seenKeys.filter(Boolean))
  if (set.size === 0) return tracks
  const unseen = tracks.filter(t => {
    const route = (t.route || '').trim()
    if (route && set.has(route)) return false
    const key = storySeenKey(t)
    if (key && set.has(key)) return false
    return true
  })
  return unseen.length > 0 ? unseen : tracks
}

function countTextBlocks(text: string): number {
  const parts = text
    .replace(/\r\n/g, '\n')
    .replace(/\r/g, '\n')
    .split(/\n\s*\n+/)
    .map(p => p.trim())
    .filter(Boolean)
  return Math.max(1, parts.length)
}

export function sheetToTracks(
  raw: unknown,
  referenceTracks: ProgrammeTrack[],
): { version: number; epoch: number; onAirId: string; activeTracks: ProgrammeTrack[]; heardTracks: ProgrammeTrack[]; heardKeys: string[] } {
  const empty = { version: 0, epoch: 0, onAirId: '', activeTracks: [], heardTracks: [], heardKeys: [] }
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return empty
  const sheet = raw as Record<string, unknown>
  const entries = Array.isArray(sheet.entries) ? sheet.entries : []
  const version = typeof sheet.version === 'number' && Number.isSafeInteger(sheet.version) ? sheet.version : 0
  const epoch = typeof sheet.sheet_epoch === 'number' && Number.isSafeInteger(sheet.sheet_epoch) ? sheet.sheet_epoch : 0
  const onAirId = typeof sheet.on_air === 'string' ? sheet.on_air.trim() : ''

  const byRoute = new Map<string, ProgrammeTrack>()
  const byClipId = new Map<string, ProgrammeTrack>()
  for (const t of referenceTracks) {
    if (t.route && !byRoute.has(t.route)) byRoute.set(t.route, t)
    const clip = parseClipFromTrack(t)
    if (clip && !byClipId.has(clip.clip_id)) byClipId.set(clip.clip_id, t)
  }

  const extractPubRefs = (entry: Record<string, unknown>, includeMentioned = false): Array<{ route: string; version: number }> => {
    const out: Array<{ route: string; version: number }> = []
    const mentioned = new Set<string>()
    if (Array.isArray(entry.cites)) {
      for (const c of entry.cites) {
        if (c && typeof c === 'object') {
          const obj = c as Record<string, unknown>
          const role = typeof obj.role === 'string' ? obj.role.trim() : ''
          const ref = typeof obj.ref === 'string' ? obj.ref.trim() : ''
          const parsed = parsePubRef(ref)
          if (!parsed) continue
          if (!includeMentioned && role === 'mentioned') {
            mentioned.add(parsed.version > 0 ? `${parsed.route}@v${parsed.version}` : parsed.route)
            mentioned.add(parsed.route)
            continue
          }
          out.push(parsed)
        }
      }
    }
    const src = entry.source
    if (src && typeof src === 'object') {
      const ref = typeof (src as Record<string, unknown>).ref === 'string' ? ((src as Record<string, unknown>).ref as string).trim() : ''
      const parsed = parsePubRef(ref)
      if (parsed) {
        const key = parsed.version > 0 ? `${parsed.route}@v${parsed.version}` : parsed.route
        if (includeMentioned || (!mentioned.has(key) && !mentioned.has(parsed.route))) {
          out.push(parsed)
        }
      }
    }
    return out
  }

  const entryToTrack = (entry: Record<string, unknown>): ProgrammeTrack | null => {
    const id = typeof entry.id === 'string' ? entry.id.trim() : ''
    const kind = typeof entry.kind === 'string' ? entry.kind.trim() : ''
    if (!id || !kind) return null
    const rawText = typeof entry.text === 'string' ? stripCitations(entry.text).trim() : ''
    const rawTitle = typeof entry.title === 'string' ? entry.title.trim() : ''
    const pubRefs = extractPubRefs(entry)
    const primaryPub = pubRefs.at(0) ?? null
    const matched = primaryPub ? byRoute.get(primaryPub.route) : undefined

    if (kind === 'transition') {
      if (!rawText) return null
      let record = 'desk:transition'
      const b = entry.between
      if (b && typeof b === 'object' && !Array.isArray(b)) {
        const bo = b as Record<string, unknown>
        const after = typeof bo.after === 'string' ? bo.after.trim() : ''
        const before = typeof bo.before === 'string' ? bo.before.trim() : ''
        if (after && before && after !== before) {
          record = `desk:transition|${after}|${before}`
        }
      }
      return {
        imageUrl: '',
        imageAlt: '',
        imageCredit: '',
        id,
        title: 'Autoradio',
        dek: '',
        route: '',
        clipVersion: 0,
        articleRevision: 0,
        show: 'Autoradio',
        episodeTitle: '',
        quote: rawText,
        record,
        start: 0,
        end: 0,
        durationSeconds: 0,
      }
    }

    if (kind === 'opening') {
      if (!rawText) return null
      return {
        imageUrl: '',
        imageAlt: '',
        imageCredit: '',
        id,
        title: 'Opening',
        dek: '',
        route: '',
        clipVersion: 0,
        articleRevision: 0,
        show: 'Autoradio',
        episodeTitle: '',
        quote: rawText,
        record: 'desk:opening',
        start: 0,
        end: 0,
        durationSeconds: 0,
      }
    }

    if (kind === 'clip') {
      const src = entry.source && typeof entry.source === 'object' ? (entry.source as Record<string, unknown>) : null
      const clipIdFromField = typeof src?.clip_id === 'string' ? src.clip_id.trim() : ''
      const srcRef = typeof src?.ref === 'string' ? src.ref.trim() : ''
      const clipId = clipIdFromField || (srcRef.startsWith('clip:') ? srcRef.slice(5) : '')
      if (!clipId) return null
      const local = byClipId.get(clipId)
      if (!local || !local.record.startsWith('{') || playableClip(local.record) === null) return null
      return {
        ...local,
        imageUrl: local.imageUrl || matched?.imageUrl || '',
        imageAlt: local.imageAlt || matched?.imageAlt || '',
        imageCredit: local.imageCredit || matched?.imageCredit || '',
        route: local.route || primaryPub?.route || matched?.route || '',
        articleRevision: local.articleRevision || matched?.articleRevision || primaryPub?.version || 0,
        id,
        title: oneLine(rawTitle || local.title || 'Podcast clip', MAX_TITLE_BYTES),
        quote: local.quote || rawText,
      }
    }

    if (kind === 'story' || kind === 'update' || kind === 'headlines' || kind === 'answer' || kind === 'result') {
      if (!rawText) return null
      const route = matched?.route ?? primaryPub?.route ?? ''
      const articleRevision = matched?.articleRevision ?? primaryPub?.version ?? 0
      return {
        imageUrl: matched?.imageUrl ?? '',
        imageAlt: matched?.imageAlt ?? '',
        imageCredit: matched?.imageCredit ?? '',
        id,
        title: oneLine(rawTitle || matched?.title || 'Autoradio', MAX_TITLE_BYTES),
        dek: matched?.dek ?? '',
        route,
        clipVersion: 0,
        articleRevision,
        show: '',
        episodeTitle: '',
        quote: rawText,
        record: 'desk:story',
        start: 0,
        end: 0,
        durationSeconds: 0,
      }
    }

    return null
  }

  const onAirTracks: ProgrammeTrack[] = []
  const aheadTracks: ProgrammeTrack[] = []
  const heardRaw: ProgrammeTrack[] = []
  const heardKeySet = new Set<string>()
  let lastHeardAnchor: ProgrammeTrack | null = null

  for (const item of entries) {
    if (!item || typeof item !== 'object' || Array.isArray(item)) continue
    const entry = item as Record<string, unknown>
    const state = typeof entry.state === 'string' ? entry.state.trim() : ''
    const entryId = typeof entry.id === 'string' ? entry.id.trim() : ''

    if (state === 'heard' || state === 'skipped') {
      for (const ref of extractPubRefs(entry, false)) {
        heardKeySet.add(ref.version > 0 ? `${ref.route}@v${ref.version}` : ref.route)
      }
      if (entryId) {
        lastHeardAnchor = {
          imageUrl: '',
          imageAlt: '',
          imageCredit: '',
          id: entryId,
          title: '',
          dek: '',
          route: '',
          clipVersion: 0,
          articleRevision: 0,
          show: '',
          episodeTitle: '',
          quote: '',
          record: 'desk:story',
          start: 0,
          end: 0,
          durationSeconds: 0,
        }
      }
      if (state === 'heard') {
        const tr = entryToTrack(entry)
        if (tr && !tr.record.startsWith('desk:transition') && !tr.record.startsWith('desk:opening')) {
          heardRaw.push(tr)
        }
      }
      continue
    }

    if (state === 'on_air') {
      const tr = entryToTrack(entry)
      if (tr) onAirTracks.push(tr)
    } else if (state === 'ahead') {
      const tr = entryToTrack(entry)
      if (tr) aheadTracks.push(tr)
    }
  }

  const combined = [...onAirTracks, ...aheadTracks]
  // Preserve transitions anchored to the immediately preceding heard/skipped entry while
  // still pruning orphan transitions and dropping trailing transitions.
  const anchored = lastHeardAnchor ? [lastHeardAnchor, ...combined] : combined
  const prunedWithAnchor = pruneOrphanTransitions(anchored, lastHeardAnchor ? 0 : -1)
  const prunedBody = lastHeardAnchor ? prunedWithAnchor.slice(1) : prunedWithAnchor
  const pruned = [...prunedBody]
  while (pruned.length > 0 && (pruned.at(-1)?.record ?? '').startsWith('desk:transition')) {
    pruned.pop()
  }

  return {
    version,
    epoch,
    onAirId,
    activeTracks: pruned,
    heardTracks: heardRaw.reverse().slice(0, 8),
    heardKeys: Array.from(heardKeySet),
  }
}

export function buildSheetOps(
  event: 'start' | 'finished' | 'skipped' | 'failed' | 'remove',
  entryId: string,
  text = '',
  now: Date = new Date(),
): SheetOpPayload[] {
  const id = (entryId || '').trim()
  if (!id || !id.startsWith('d-') || id.length > 64) return []
  const at = now.toISOString().replace(/\.\d{3}Z$/, 'Z')

  if (event === 'start') {
    return [{ op_id: mintRequestId(), by: 'phone', op: 'aired', id, state: 'on_air', base_version: 0 }]
  }
  if (event === 'remove') {
    return [{ op_id: mintRequestId(), by: 'listener', op: 'remove', id, base_version: 0 }]
  }
  if (event === 'finished') {
    const lastBlock = Math.max(0, countTextBlocks(text) - 1)
    return [
      { op_id: mintRequestId(), by: 'phone', op: 'aired', id, state: 'on_air', base_version: 0 },
      {
        op_id: mintRequestId(),
        by: 'phone',
        op: 'aired',
        id,
        state: 'heard',
        ended: { outcome: 'finished', at, last_block: lastBlock },
        base_version: 0,
      },
    ]
  }
  if (event === 'skipped' || event === 'failed') {
    return [
      { op_id: mintRequestId(), by: 'phone', op: 'aired', id, state: 'on_air', base_version: 0 },
      {
        op_id: mintRequestId(),
        by: 'phone',
        op: 'aired',
        id,
        state: 'skipped',
        ended: { outcome: event, at, last_block: 0 },
        base_version: 0,
      },
    ]
  }
  return []
}

async function resolveOwnerComputer(
  request: typeof fetch,
  origin: string,
  owner: string,
): Promise<{ state: 'ok'; computer: string } | { state: 'out' | 'unavailable' | 'failed' }> {
  if (!owner || origin !== ORIGIN) return { state: 'unavailable' }
  const readJson = async (path: string): Promise<any> => {
    const r = await request(origin + path, {
      method: 'GET',
      headers: { accept: 'application/json' },
      credentials: 'include',
      redirect: 'error',
      cache: 'no-store',
      ...withDeadline(15000),
    })
    if (r.status === 401 || r.status === 403) throw Object.assign(Error('Signed out'), { kind: 'out' })
    if (!r.ok) throw Error('Unavailable')
    return r.json()
  }
  try {
    const sess = await readJson('/auth/session')
    if (!(sess?.authenticated === true && sess.user?.id === owner)) return { state: 'out' }
    const status = await readJson('/api/compute/status')
    const list = Array.isArray(status?.computers)
      ? status.computers.filter(
          (c: { kind?: string; computer_id?: string }) =>
            (c?.kind ?? 'interactive') === 'interactive' && typeof c?.computer_id === 'string' && c.computer_id,
        )
      : []
    const selected = (list.find((c: { current?: boolean }) => c.current === true) ?? list.at(0))?.computer_id ?? ''
    if (!selected) return { state: 'unavailable' }
    return { state: 'ok', computer: selected }
  } catch (err) {
    if (err && typeof err === 'object' && 'kind' in err && (err as { kind?: string }).kind === 'out') {
      return { state: 'out' }
    }
    return { state: 'failed' }
  }
}

async function confirmSameOwner(request: typeof fetch, origin: string, owner: string): Promise<boolean> {
  try {
    const r = await request(origin + '/auth/session', {
      method: 'GET',
      headers: { accept: 'application/json' },
      credentials: 'include',
      redirect: 'error',
      cache: 'no-store',
      ...withDeadline(15000),
    })
    if (!r.ok) return false
    const body = await r.json()
    return body?.authenticated === true && body.user?.id === owner
  } catch {
    return false
  }
}

export function timeOfDayPhrase(now: Date = new Date()): string {
  const h = now.getHours()
  if (h < 12) return 'Good morning'
  if (h < 18) return 'Good afternoon'
  return 'Good evening'
}

function crispTrackName(track: ProgrammeTrack): string {
  const isClipOrEpisode = track.record.startsWith('episode:') || track.record.startsWith('{')
  const raw = isClipOrEpisode ? (track.show.trim() || track.title.trim()) : track.title.trim()
  return oneLine(raw, 120).replace(/[.!?…]+$/u, '').trim()
}

export function buildWelcomeTrack(
  rows: ProgrammeTrack[],
  resuming: boolean,
  now: Date = new Date(),
): ProgrammeTrack | null {
  const first = rows.at(0)
  if (!first || !first.id) return null
  if (
    first.record.startsWith('desk:opening') ||
    first.record.startsWith('desk:transition') ||
    first.record.startsWith('youtube:')
  ) {
    return null
  }
  const opener = timeOfDayPhrase(now)
  const firstName = crispTrackName(first)
  const nextNames: string[] = []
  for (let i = 1; i < rows.length && nextNames.length < 2; i++) {
    const row = rows.at(i)
    if (!row) continue
    if (
      row.record.startsWith('desk:opening') ||
      row.record.startsWith('desk:transition') ||
      row.record.startsWith('youtube:')
    ) {
      continue
    }
    const name = crispTrackName(row)
    if (name && name !== firstName && !nextNames.includes(name)) {
      nextNames.push(name)
    }
  }
  const tail = nextNames.length > 0 ? `, and after that, ${nextNames.join(' and ')}` : ''
  const lead = resuming
    ? `${opener}, welcome back to Autoradio — picking up ${firstName ? `with ${firstName}` : 'where you left off'}${tail}.`
    : `${opener}, welcome to Autoradio${firstName ? ` — starting with ${firstName}${tail}` : ''}.`

  return {
    imageUrl: '',
    imageAlt: '',
    imageCredit: '',
    id: `welcome-back-${first.id}`.slice(0, 64),
    title: resuming ? 'Welcome back' : 'Welcome to Autoradio',
    dek: '',
    route: '',
    clipVersion: 0,
    articleRevision: 0,
    show: 'Autoradio',
    episodeTitle: '',
    quote: lead,
    record: 'desk:opening',
    start: 0,
    end: 0,
    durationSeconds: 0,
  }
}

export function sheetClient(request: typeof fetch, origin: string) {
  return async (
    owner: string,
    referenceTracks: ProgrammeTrack[],
    generation: number,
    extraClips: ProgrammeTrack[] = [],
    seenKeys: string[] = [],
    allowOpen = false,
    includeWelcome = false,
  ): Promise<SheetResult> => {
    const empty = (state: string): SheetResult => ({
      state,
      owner,
      generation,
      version: 0,
      epoch: 0,
      onAirId: '',
      activeTracks: [],
      heardTracks: [],
      heardKeys: [],
    })
    const target = await resolveOwnerComputer(request, origin, owner)
    if (target.state !== 'ok') return empty(target.state)

    try {
      const response = await request(origin + '/api/autoradio/sheet', {
        method: 'GET',
        headers: {
          accept: 'application/json',
          'X-Choir-Computer': target.computer,
        },
        credentials: 'include',
        redirect: 'error',
        cache: 'no-store',
        ...withDeadline(15000),
      })
      if (response.status === 401 || response.status === 403) return empty('out')
      if (!response.ok) return empty('failed')

      const body = await response.json()
      if (!(await confirmSameOwner(request, origin, owner))) return empty('out')

      const allRef = [...referenceTracks, ...extraClips]
      const parsed = sheetToTracks(body, allRef)
      let activeTracks = parsed.activeTracks

      if (allowOpen) {
        if (activeTracks.length === 0) {
          const storyCandidates = referenceTracks.filter(
            t =>
              t.route &&
              !t.record.startsWith('episode:') &&
              !t.record.startsWith('youtube:') &&
              !t.record.startsWith('desk:transition') &&
              !t.record.startsWith('desk:opening'),
          )
          const unseenCandidates = filterUnseenTracks(storyCandidates, [...seenKeys, ...parsed.heardKeys])
          if (unseenCandidates.length > 0) {
            try {
              const reqBody = buildProgrammeRequest(mintRequestId(), 'open', [], unseenCandidates)
              const openResp = await request(origin + '/api/autoradio/programme', {
                method: 'POST',
                headers: {
                  'content-type': 'application/json',
                  accept: 'text/event-stream, application/json',
                  'X-Choir-Computer': target.computer,
                },
                credentials: 'include',
                redirect: 'error',
                ...withDeadline(20000),
                body: JSON.stringify(reqBody),
              })
              if (openResp.status === 401 || openResp.status === 403) return empty('out')
              if (openResp.ok) {
                const rawOpen = await openResp.text()
                if (!(await confirmSameOwner(request, origin, owner))) return empty('out')
                const openSegs = parseProgrammeStream(rawOpen)
                const openTracks = segmentsToTracks(openSegs, allRef, []).filter(t => t.record === 'desk:opening')
                if (openTracks.length > 0) {
                  activeTracks = openTracks.slice(0, 1)
                }
              }
            } catch {
              // Fall back cleanly below if the opening LLM call times out or fails.
            }
          }
          if (activeTracks.length === 0 && includeWelcome && unseenCandidates.length > 0) {
            const fallbackWelcome = buildWelcomeTrack(unseenCandidates, false)
            if (fallbackWelcome) activeTracks = [fallbackWelcome]
          }
        } else if (includeWelcome) {
          const welcome = buildWelcomeTrack(activeTracks, true)
          if (welcome) activeTracks = [welcome, ...activeTracks]
        }
      }

      return {
        state: 'ok',
        owner,
        generation,
        ...parsed,
        activeTracks,
      }
    } catch {
      return empty('failed')
    }
  }
}

export function sheetOpsClient(request: typeof fetch, origin: string) {
  return async (
    owner: string,
    event: 'start' | 'finished' | 'skipped' | 'failed' | 'remove',
    entryIds: string | string[],
    texts: string | string[] = '',
  ): Promise<SheetOpsResult> => {
    const empty = (state: string): SheetOpsResult => ({ state, owner, version: 0, epoch: 0 })
    const ids = Array.isArray(entryIds) ? entryIds : [entryIds]
    const quoteList = Array.isArray(texts) ? texts : [texts]
    const ops: SheetOpPayload[] = []
    const now = new Date()
    for (let i = 0; i < ids.length; i++) {
      const built = buildSheetOps(event, ids.at(i) ?? '', quoteList.at(i) ?? '', now)
      for (const op of built) ops.push(op)
    }
    if (ops.length === 0) return empty('noop')

    const target = await resolveOwnerComputer(request, origin, owner)
    if (target.state !== 'ok') return empty(target.state)

    try {
      const response = await request(origin + '/api/autoradio/sheet/ops', {
        method: 'POST',
        headers: {
          'content-type': 'application/json',
          accept: 'application/json',
          'X-Choir-Computer': target.computer,
        },
        credentials: 'include',
        redirect: 'error',
        ...withDeadline(15000),
        body: JSON.stringify({ ops }),
      })
      if (response.status === 401 || response.status === 403) return empty('out')
      if (!response.ok) return empty('failed')
      const body = await response.json().catch(() => ({}))
      if (!(await confirmSameOwner(request, origin, owner))) return empty('out')
      const version = typeof body?.version === 'number' && Number.isSafeInteger(body.version) ? body.version : 0
      const epoch = typeof body?.sheet_epoch === 'number' && Number.isSafeInteger(body.sheet_epoch) ? body.sheet_epoch : 0
      return { state: 'ok', owner, version, epoch }
    } catch {
      return empty('failed')
    }
  }
}

export function programmeClient(request: typeof fetch, origin: string) {
  return async (
    owner: string,
    cause: string,
    aheadTracks: ProgrammeTrack[],
    candidates: ProgrammeTrack[],
    generation: number,
    extraClips: ProgrammeTrack[] = [],
  ): Promise<ProgrammeResult> => {
    const empty = (state: string): ProgrammeResult => ({
      state,
      owner,
      generation,
      anchorId: '',
      tracks: [],
    })
    if (!owner || origin !== ORIGIN || candidates.length === 0) return empty('unavailable')

    async function readJson(path: string): Promise<any> {
      const r = await request(origin + path, {
        method: 'GET',
        headers: { accept: 'application/json' },
        credentials: 'include',
        redirect: 'error',
        cache: 'no-store',
        ...withDeadline(15000),
      })
      if (r.status === 401 || r.status === 403) throw Object.assign(Error('Signed out'), { kind: 'out' })
      if (!r.ok) throw Error('Unavailable')
      return r.json()
    }

    async function sameOwner(): Promise<boolean> {
      const body = await readJson('/auth/session')
      return body?.authenticated === true && body.user?.id === owner
    }

    try {
      if (!(await sameOwner())) return empty('out')
      const status = await readJson('/api/compute/status')
      const list = Array.isArray(status?.computers)
        ? status.computers.filter(
            (c: { kind?: string; computer_id?: string }) =>
              (c?.kind ?? 'interactive') === 'interactive' && typeof c?.computer_id === 'string' && c.computer_id,
          )
        : []
      const selected = (list.find((c: { current?: boolean }) => c.current === true) ?? list[0])?.computer_id ?? ''
      if (!selected) return empty('unavailable')

      const validAhead = aheadTracks.filter(t => t.id !== '' && oneLine(t.title, MAX_TITLE_BYTES) !== '').slice(-MAX_AHEAD)
      const aheadTitles = validAhead.map(t => t.title)
      const aheadIds = validAhead.map(t => t.id)
      const anchorId = aheadIds.at(-1) ?? ''
      const body = buildProgrammeRequest(mintRequestId(), cause, aheadTitles, candidates, new Date())
      if (!Array.isArray(body.candidates) || body.candidates.length === 0) return empty('unavailable')

      const response = await request(origin + '/api/autoradio/programme', {
        method: 'POST',
        headers: {
          'content-type': 'application/json',
          accept: 'text/event-stream',
          'X-Choir-Computer': selected,
        },
        credentials: 'include',
        redirect: 'error',
        ...withDeadline(135000),
        body: JSON.stringify(body),
      })

      if (response.status === 401 || response.status === 403) return empty('out')
      if (!response.ok) return empty('failed')

      const raw = await response.text()
      if (!(await sameOwner())) return empty('out')

      const segments = parseProgrammeStream(raw)
      const tracks = segmentsToTracks(segments, [...aheadTracks, ...candidates, ...extraClips], aheadIds)
      if (tracks.length === 0) return empty('empty')

      return {
        state: 'ok',
        owner,
        generation,
        anchorId,
        tracks,
      }
    } catch (err) {
      if (err && typeof err === 'object' && 'kind' in err && (err as { kind?: string }).kind === 'out') {
        return empty('out')
      }
      return empty('failed')
    }
  }
}
