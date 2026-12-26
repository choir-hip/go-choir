// Choir Desk v4 Textures (Slice V4-2): fetches validated choir.texture_doc.v4
// bundles from the proxy (/api/desk/choir/owner-textures when signed in,
// falling back to public /api/desk/choir/textures, and offline to deterministic
// schema-valid v4 fallback bundles — zero HTML/Markdown scraping).
import { accountGeneration, authedJSON, getJSON, HTTPError, isSignedOut, signedOutStatus, unreadableWords } from './api.ts';
import { isStaleTimestamp, laterNow } from './choir-desk-telemetry.ts';
import { clock } from './clock.ts';
import { localPageWithoutAPI } from './origin.ts';
import { publicView, toTyped, typedText, V4_SCHEMA, v4View, type V4ChartView, type V4GraphView, type V4SceneView } from './texture-v2.ts';
import type { TypedBlock } from './texture-v2.ts';

export const CHOIR_DESK_V4_SCHEMA = 'choir.desk.textures.v4';
const PUBLIC_TEXTURES_PATH = '/api/desk/choir/textures';
const OWNER_TEXTURES_PATH = '/api/desk/choir/owner-textures';
const DEADLINE_MS = 8000;

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => v !== null && typeof v === 'object' && !Array.isArray(v);
const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const arr = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);

export type ChoirDeskTextureBundle = {
  id: string;
  title: string;
  tier: 'public' | 'owner';
  origin: 'server' | 'custodian' | 'fallback';
  revisionId: string;
  routePath?: string;
  measuredAt: string;
  stale: boolean;
  spokenText: string;
  bodyDoc: { schema: string; doc: { type: string; attrs?: Obj; content: Obj[] } };
  sourceEntities: Obj[];
};

export type V4ClaimRowView = { id: string; claim: string; verdict: string; asOf: string };
export type V4ClaimsView = { block: string; rows: V4ClaimRowView[] };

export type ChoirDeskV4View = {
  origin: string;
  tier: string;
  measuredAt: string;
  stale: boolean;
  note: string;
  briefingRef: string;
  briefingSpoken: string;
  briefingScenes: V4SceneView[];
  briefingCharts: V4ChartView[];
  briefingGraphs: V4GraphView[];
  briefingClaims: V4ClaimsView[];
  healthRef: string;
  healthSpoken: string;
  healthCharts: V4ChartView[];
  healthScenes: V4SceneView[];
  healthClaims: V4ClaimsView[];
  archRef: string;
  archSpoken: string;
  archGraphs: V4GraphView[];
  archScenes: V4SceneView[];
  archClaims: V4ClaimsView[];
};

export function applyChoirDeskV4State(current: string, key: string, value: string): string {
  const k = str(key).trim();
  if (k === '') return current;
  return str(current)
    .split(';')
    .filter((x) => x !== '' && !x.startsWith(`${k}=`))
    .concat([`${k}=${value}`])
    .join(';');
}

function sourceEntity(id: string, uri: string, title: string): Obj {
  return {
    source_entity_id: id,
    target: { kind: 'web_url', uri },
    selectors: [{ kind: 'whole_resource' }],
    display: { mode: 'numbered_ref', title },
    evidence: { state: 'available', open_surface: 'source' },
    provenance: { created_by: 'choir-desk' },
  };
}

/** Deterministic offline fallback bundles built strictly from the v4 typed block schema. */
export function fallbackChoirDeskV4Bundles(): ChoirDeskTextureBundle[] {
  const refPaper = { source_entity_id: 'src_paper' };
  const refArch = { source_entity_id: 'src_arch' };
  const srcPaper = sourceEntity('src_paper', 'https://choir.news/paper', 'Autopaper live status');
  const srcArch = sourceEntity('src_arch', 'https://choir.news/docs/current-architecture', 'Choir pipeline architecture');
  return [
    {
      id: 'briefing',
      title: 'Choir Desk Briefing',
      tier: 'public',
      origin: 'fallback',
      revisionId: 'chd-v4-fallback',
      measuredAt: '',
      stale: true,
      spokenText: 'Offline fallback briefing. Live paper status has not been measured yet.',
      bodyDoc: {
        schema: V4_SCHEMA,
        doc: {
          type: 'doc',
          attrs: { id: 'choir-desk-briefing' },
          content: [
            { type: 'claims', id: 'cl_brief', rows: [
              { id: 'r_paper_status', claim: 'Live paper status has not been measured yet (offline fallback).', refs: [refPaper], verdict: 'supported', as_of: '2026-12-25' },
            ], derived_from: [refPaper] },
            { type: 'graph', id: 'g_brief', layout: 'flow', caption: 'Autopaper consolidated pipeline',
              nodes: [
                { id: 'capture', label: 'Capture', status: 'neutral', detail: 'Shared capture ingest' },
                { id: 'corpus', label: 'Corpus', status: 'neutral', detail: 'Deduplicated object graph' },
                { id: 'n_research', label: 'Research', status: 'neutral', detail: 'Read-only evidence desk' },
                { id: 'n_texture', label: 'Texture', status: 'neutral', detail: 'Canonical revision custodian' },
                { id: 'publish', label: 'Publish', status: 'neutral', detail: 'Public Autopaper front' },
              ],
              edges: [
                { from: 'capture', to: 'corpus', kind: 'flows', label: 'stores' },
                { from: 'corpus', to: 'n_research', kind: 'flows', label: 'feeds' },
                { from: 'n_research', to: 'n_texture', kind: 'cites', label: 'reports' },
                { from: 'n_texture', to: 'publish', kind: 'flows', label: 'publishes' },
              ],
              derived_from: [refArch] },
            { type: 'scene', id: 'sc_brief', caption: 'Choir Desk Briefing (offline)', fps: 10, duration_frames: 60,
              cues: [
                { id: 'q_pipeline', start_frame: 0, end_frame: 30, target_block_id: 'g_brief', focus_ids: ['n_texture'], spoken_text: 'Choir runs one pipeline from capture through corpus, research, Texture custody, and publication.', refs: [refArch] },
                { id: 'q_status', start_frame: 30, end_frame: 60, target_block_id: 'cl_brief', focus_ids: ['r_paper_status'], spoken_text: 'Live paper status is unavailable offline.', refs: [refPaper] },
              ],
              derived_from: [refArch, refPaper] },
          ],
        },
      },
      sourceEntities: [srcPaper, srcArch],
    },
    {
      id: 'health',
      title: 'Paper Health',
      tier: 'public',
      origin: 'fallback',
      revisionId: 'chd-v4-fallback',
      measuredAt: '',
      stale: true,
      spokenText: 'Live paper health has not been measured yet.',
      bodyDoc: {
        schema: V4_SCHEMA,
        doc: {
          type: 'doc',
          attrs: { id: 'choir-desk-health' },
          content: [
            { type: 'claims', id: 'cl_health', rows: [
              { id: 'r_health_state', claim: 'Live paper health has not been measured yet (offline fallback).', refs: [refPaper], verdict: 'supported', as_of: '2026-12-25' },
            ], derived_from: [refPaper] },
            { type: 'scene', id: 'sc_health', caption: 'Health Walkthrough (offline)', fps: 10, duration_frames: 30,
              cues: [{ id: 'qh_claims', start_frame: 0, end_frame: 30, target_block_id: 'cl_health', focus_ids: ['r_health_state'], spoken_text: 'Live paper health is unavailable offline.', refs: [refPaper] }],
              derived_from: [refPaper] },
          ],
        },
      },
      sourceEntities: [srcPaper],
    },
    {
      id: 'architecture',
      title: 'Choir Architecture',
      tier: 'public',
      origin: 'fallback',
      revisionId: 'chd-v4-fallback',
      measuredAt: '',
      stale: true,
      spokenText: 'Choir Desk renders validated choir.texture_doc.v4 data blocks with zero model HTML or scripts.',
      bodyDoc: {
        schema: V4_SCHEMA,
        doc: {
          type: 'doc',
          attrs: { id: 'choir-desk-architecture' },
          content: [
            { type: 'graph', id: 'g_arch', layout: 'flow', caption: 'Choir Desk and Autopaper architecture',
              nodes: [
                { id: 'ingest', label: 'Ingest', group: 'core', status: 'neutral', detail: 'Shared capture router and feed polling' },
                { id: 'graph', label: 'Object Graph', group: 'core', status: 'neutral', detail: 'Canonical immutable objects and edges' },
                { id: 'n_research', label: 'Research Desk', group: 'desk', status: 'neutral', detail: 'Read-only evidence and visual inspection' },
                { id: 'n_texture', label: 'Texture Desk', group: 'desk', status: 'neutral', detail: 'Sole custodian of Texture revisions' },
                { id: 'v4', label: 'Exact v4', group: 'surface', status: 'neutral', detail: 'Declarative chart, graph, and scene views' },
                { id: 'radio', label: 'Autoradio', group: 'surface', status: 'neutral', detail: 'Shared reading-order speech and audio playback' },
              ],
              edges: [
                { from: 'ingest', to: 'graph', kind: 'flows', label: 'writes' },
                { from: 'graph', to: 'n_research', kind: 'flows', label: 'feeds' },
                { from: 'n_research', to: 'n_texture', kind: 'cites', label: 'evidence' },
                { from: 'n_texture', to: 'graph', kind: 'owns', label: 'custody' },
                { from: 'n_texture', to: 'v4', kind: 'flows', label: 'renders' },
                { from: 'v4', to: 'radio', kind: 'measures', label: 'projects' },
              ],
              derived_from: [refArch] },
            { type: 'scene', id: 'sc_arch', caption: 'Architecture Walkthrough', fps: 10, duration_frames: 60,
              cues: [
                { id: 'qa_custody', start_frame: 0, end_frame: 30, target_block_id: 'g_arch', focus_ids: ['n_texture'], spoken_text: 'Evidence flows through Research to Texture, the sole revision custodian.', refs: [refArch] },
                { id: 'qa_exact', start_frame: 30, end_frame: 60, target_block_id: 'g_arch', focus_ids: ['v4', 'radio'], spoken_text: 'Validated v4 blocks drive both Exact visual panels and Autoradio speech projection.', refs: [refArch] },
              ],
              derived_from: [refArch] },
          ],
        },
      },
      sourceEntities: [srcArch],
    },
  ];
}

function parseBundle(raw: unknown): ChoirDeskTextureBundle | null {
  if (!isObj(raw)) return null;
  const id = str(raw.id);
  const title = str(raw.title);
  const bodyDoc = raw.bodyDoc;
  if (id === '' || title === '' || !isObj(bodyDoc) || str(bodyDoc.schema) !== V4_SCHEMA) return null;
  const doc = bodyDoc.doc;
  if (!isObj(doc) || !Array.isArray(doc.content)) return null;
  if (raw.tier !== 'public' && raw.tier !== 'owner') return null;
  const tier = raw.tier;
  const origin = raw.origin === 'custodian' ? 'custodian' : (raw.origin === 'fallback' ? 'fallback' : 'server');
  return {
    id,
    title,
    tier,
    origin,
    revisionId: str(raw.revisionId),
    routePath: str(raw.routePath) || undefined,
    measuredAt: str(raw.measuredAt),
    stale: raw.stale === true,
    spokenText: str(raw.spokenText),
    bodyDoc: { schema: V4_SCHEMA, doc: { type: str(doc.type) || 'doc', attrs: isObj(doc.attrs) ? doc.attrs : undefined, content: doc.content.filter(isObj) } },
    sourceEntities: arr(raw.sourceEntities).filter(isObj),
  };
}

const OWNER_CLAIM_IDS = new Set(['r_owner_diag', 'r_health_owner_summary']);
const OWNER_CHART_XS = new Set(['RSSGiB', 'DiskPct', 'WALMiB', 'Pending']);

function containsOwnerMarker(v: unknown): boolean {
  if (Array.isArray(v)) return v.some(containsOwnerMarker);
  if (!isObj(v)) return false;
  if (v.source_entity_id === 'src_owner_diag') return true;
  if (typeof v.id === 'string' && OWNER_CLAIM_IDS.has(v.id)) return true;
  if (typeof v.x === 'string' && OWNER_CHART_XS.has(v.x)) return true;
  return Object.values(v).some(containsOwnerMarker);
}

function hasOwnerLeak(raw: Obj, bundles: ChoirDeskTextureBundle[]): boolean {
  if (raw.tier !== 'public') return true;
  if (arr(raw.textures).some((t) => !isObj(t) || t.tier !== 'public')) return true;
  for (const b of bundles) {
    if (b.tier !== 'public') return true;
    if (containsOwnerMarker(b.sourceEntities)) return true;
    if (containsOwnerMarker(b.bodyDoc.doc.content)) return true;
  }
  return false;
}

function evaluateBundle(bundle: ChoirDeskTextureBundle, tier: 'public' | 'owner', v4State: string) {
  const rawBlocks = tier === 'public' ? publicView(bundle.bodyDoc.doc.content) : bundle.bodyDoc.doc.content;
  const typed: TypedBlock[] = [];
  for (const b of rawBlocks) {
    const id = str(b.id) || (isObj(b.attrs) ? str(b.attrs.id) : '');
    const t = toTyped(b, id === '' ? `${bundle.id}-${typed.length}` : id, V4_SCHEMA);
    if (t) typed.push(t);
  }
  const view = v4View(typed, v4State);
  // The rows of the blocks above: a public bundle has already lost its non-supported rows (publicView).
  const claims: V4ClaimsView[] = typed.flatMap((t) => (t.claims
    ? [{ block: t.id, rows: t.claims.rows.map((r) => ({ id: r.id, claim: r.claim, verdict: r.verdict, asOf: r.as_of })) }]
    : []));
  const derivedSpoken = typed.map((t) => typedText(t)).filter(Boolean).join('\n');
  const spoken = tier === 'public' ? derivedSpoken : (bundle.spokenText !== '' ? bundle.spokenText : derivedSpoken);
  return { ref: `choir:desk:v4:${bundle.id}`, spoken, view, claims };
}

/** The view, or null when the reply is not a valid v4 envelope for `allowedTier`. It is stale when the server says so or `measuredAt` is older than
 *  ten minutes, more than a minute ahead, or unreadable at `nowMs` (choir-desk-telemetry.ts `isStaleTimestamp`; 0 is no clock, so stale). */
export function normalizeChoirDeskV4Response(raw: unknown, v4State: string, note = '', allowedTier: 'public' | 'owner' = 'owner', nowMs: number = clock.ms): ChoirDeskV4View | null {
  if (!isObj(raw) || str(raw.schemaVersion) !== CHOIR_DESK_V4_SCHEMA) return null;
  const parsed = arr(raw.textures).map(parseBundle).filter((b): b is ChoirDeskTextureBundle => b !== null);
  if (allowedTier === 'public' && hasOwnerLeak(raw, parsed)) return null;
  const tier: 'public' | 'owner' = allowedTier === 'owner' && raw.tier === 'owner' ? 'owner' : 'public';
  const byId = new Map<string, ChoirDeskTextureBundle>();
  for (const b of parsed) byId.set(b.id, b);
  const briefB = byId.get('briefing'), healthB = byId.get('health'), archB = byId.get('architecture');
  if (!briefB || !healthB || !archB) return null;
  const brief = evaluateBundle(briefB, tier, v4State);
  const health = evaluateBundle(healthB, tier, v4State);
  const arch = evaluateBundle(archB, tier, v4State);
  return {
    origin: briefB.origin,
    tier,
    measuredAt: str(raw.measuredAt),
    stale: raw.stale === true || isStaleTimestamp(str(raw.measuredAt), nowMs),
    note,
    briefingRef: brief.ref,
    briefingSpoken: brief.spoken,
    briefingScenes: brief.view.scenes,
    briefingCharts: brief.view.charts,
    briefingGraphs: brief.view.graphs,
    briefingClaims: brief.claims,
    healthRef: health.ref,
    healthSpoken: health.spoken,
    healthCharts: health.view.charts,
    healthScenes: health.view.scenes,
    healthClaims: health.claims,
    archRef: arch.ref,
    archSpoken: arch.spoken,
    archGraphs: arch.view.graphs,
    archScenes: arch.view.scenes,
    archClaims: arch.claims,
  };
}

export function fallbackChoirDeskV4View(v4State: string, note = ''): ChoirDeskV4View {
  const bundles = fallbackChoirDeskV4Bundles();
  return normalizeChoirDeskV4Response({
    schemaVersion: CHOIR_DESK_V4_SCHEMA,
    tier: 'public',
    measuredAt: '',
    stale: true,
    textures: bundles,
  }, v4State, note)!;
}

type FetchResult = { status: number; body: unknown; unreadableNote?: string; serverTime?: number | null };
type FetchFn = (path: string) => Promise<FetchResult>;
const defaultFetch: FetchFn = async (path) => {
  try {
    const reply = path === OWNER_TEXTURES_PATH
      ? await authedJSON(path, { timeoutMs: DEADLINE_MS })
      : await getJSON(path, {}, DEADLINE_MS);
    return { status: 200, body: reply.body, serverTime: reply.serverTime };
  } catch (e) {
    if (isSignedOut(e)) {
      return { status: signedOutStatus(e), body: null, unreadableNote: unreadableWords(e) ?? undefined };
    }
    if (e instanceof HTTPError) return { status: e.status, body: null };
    throw e;
  }
};

/** `fresh` is how the reply read when it arrived: only a fresh entry that has since turned stale is asked for again. */
let cache: { gen: number; signedIn: boolean; tick: number; allowedTier: 'public' | 'owner'; raw: unknown; serverTime: number; measuredAt: string; fresh: boolean } | null = null;

/** Tests and account wipe: clear cached network response. */
export function forgetChoirDeskV4(): void { cache = null; }

export async function choirDeskV4(
  input: { signedIn: boolean; tick: number; v4State: string },
  fetchJSON: FetchFn = defaultFetch,
  nowMs: number = clock.ms,
): Promise<ChoirDeskV4View> {
  const { signedIn, tick, v4State } = input;
  if (localPageWithoutAPI()) {
    return fallbackChoirDeskV4View(v4State, 'Local preview without API — showing offline v4 fallback bundles.');
  }
  const gen = accountGeneration();
  if (!signedIn && cache && (cache.signedIn || cache.gen !== gen)) {
    cache = null;
  }
  if (cache && cache.gen === gen && cache.gen === accountGeneration() && cache.tick === tick && cache.signedIn === signedIn) {
    const refNow = laterNow(nowMs, cache.serverTime);
    if (!(cache.fresh && isStaleTimestamp(cache.measuredAt, refNow))) {
      const view = normalizeChoirDeskV4Response(cache.raw, v4State, '', cache.allowedTier, refNow);
      if (view) return view;
    }
  }
  const paths = signedIn ? [OWNER_TEXTURES_PATH, PUBLIC_TEXTURES_PATH] : [PUBLIC_TEXTURES_PATH];
  let unreadableNote = '';
  let ownerTransient = false;
  for (const path of paths) {
    try {
      const res = await fetchJSON(path);
      if (gen !== accountGeneration()) {
        cache = null;
        return fallbackChoirDeskV4View(v4State, 'Account changed while reading v4 bundles — showing offline fallback.');
      }
      if (res.status === 200) {
        const allowedTier: 'public' | 'owner' = path === OWNER_TEXTURES_PATH ? 'owner' : 'public';
        const note = unreadableNote !== '' ? unreadableNote : (ownerTransient ? 'Owner telemetry temporarily unavailable — showing public view.' : '');
        const serverTime = res.serverTime ?? 0;
        const view = normalizeChoirDeskV4Response(res.body, v4State, note, allowedTier, laterNow(nowMs, serverTime));
        if (view) {
          if (unreadableNote === '' && !ownerTransient) {
            cache = { gen, signedIn, tick, allowedTier, raw: res.body, serverTime, measuredAt: view.measuredAt, fresh: !view.stale };
          }
          return view;
        }
      }
      if (path === OWNER_TEXTURES_PATH && (res.status === 503 || res.unreadableNote)) {
        unreadableNote = res.unreadableNote ?? 'Could not check your sign-in key right now.';
        continue;
      }
      if (path === OWNER_TEXTURES_PATH && (res.status === 401 || res.status === 403)) continue;
      if (path === OWNER_TEXTURES_PATH) { ownerTransient = true; continue; }
    } catch {
      if (gen !== accountGeneration()) {
        cache = null;
        return fallbackChoirDeskV4View(v4State, 'Account changed while reading v4 bundles — showing offline fallback.');
      }
      if (path === OWNER_TEXTURES_PATH) ownerTransient = true;
      // Fall through to public route or offline v4 fallback.
    }
  }
  return fallbackChoirDeskV4View(v4State, unreadableNote !== '' ? unreadableNote : (ownerTransient ? 'Owner telemetry temporarily unavailable — showing offline fallback.' : 'Live v4 bundles unavailable — showing offline fallback.'));
}
