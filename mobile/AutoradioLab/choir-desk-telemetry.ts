// Choir-in-Choir live telemetry (`choir.telemetry.v0`, docs/design/choir-desk-rlm-api-v0-2026-12-22.md):
// the strict schema, fail-closed staleness (every reading is judged against an explicit `nowMs`, never a clock read here),
// the public tier fence, the safe public-snapshot fallback and the owner-only live read. Failure list: choir-desk-telemetry.test.ts.
import shipped from './choir-desk-snapshot.json';
import { accountGeneration, authedJSON, getJSON, HTTPError, isSignedOut } from './api.ts';
import { clock } from './clock.ts';
import { normalizeSnapshot, type ChoirDeskSnapshot } from './choir-desk.ts';

export const TELEMETRY_SCHEMA_VERSION = 'choir.telemetry.v0';
export const TELEMETRY_PATH = '/api/desk/choir/telemetry';
export const PUBLIC_TELEMETRY_PATH = '/api/desk/choir/public-telemetry';
export const STALE_AFTER_MS = 10 * 60 * 1000;
/** A reading timestamp slightly ahead of the chosen clock is skew, not a future-dated reading. */
export const FUTURE_SKEW_MS = 60 * 1000;

export type ChoirTelemetrySourceInfo = { name: string; status: string; measuredAt: string; detail: string };
export type ChoirTelemetryHealth = {
  status: string; summary: string; newestStoryMin: number;
  diskUsedPct: number; walMiB: number; pendingRoutes: number; lastFlushAt: string;
};
export type ChoirTelemetryComputer = { id: string; label: string; role: string; state: string; commit: string; rssGiB: number; diskUsedPct: number };
export type ChoirTelemetryActivity = { at: string; kind: string; title: string; detail: string; commit: string };
export type ChoirTelemetryDocument = {
  schemaVersion: string; tier: string; measuredAt: string; stale: boolean;
  sources: ChoirTelemetrySourceInfo[]; health: ChoirTelemetryHealth;
  computers: ChoirTelemetryComputer[]; activity: ChoirTelemetryActivity[];
};
export type ChoirTelemetryView = ChoirTelemetryDocument & {
  origin: string; source: string; note: string;
  healthTone: string; healthWord: string; measureWord: string;
};

// ---- validation: every declared field with its type, nothing else (same fail-closed rule as choir.desk.snapshot.v0) ----

type Check<T> = (v: unknown) => T;
const fail = (): never => { throw new Error('choir telemetry: not the declared shape'); };
const s: Check<string> = (v) => (typeof v === 'string' ? v : fail());
const n: Check<number> = (v) => (typeof v === 'number' && Number.isFinite(v) ? v : fail());
const b: Check<boolean> = (v) => (typeof v === 'boolean' ? v : fail());
const oneOf = <T extends string>(values: readonly T[]): Check<T> => (v) => (typeof v === 'string' && (values as readonly string[]).includes(v) ? (v as T) : fail());
const list = <T>(c: Check<T>): Check<T[]> => (v) => (Array.isArray(v) ? v.map(c) : fail());
type Shaped<F extends Record<string, Check<unknown>>> = { [K in keyof F]: ReturnType<F[K]> };
const shape = <F extends Record<string, Check<unknown>>>(fields: F): Check<Shaped<F>> => (v) => {
  if (typeof v !== 'object' || v === null || Array.isArray(v)) return fail();
  const out: Record<string, unknown> = {};
  for (const key of Object.keys(fields)) out[key] = fields[key]((v as Record<string, unknown>)[key]);
  return out as Shaped<F>;
};

const TIERS = ['public', 'owner'] as const;
const SOURCE_STATUS = ['ok', 'stale', 'unavailable', 'unknown'] as const;
const HEALTH_STATUS = ['ok', 'degraded', 'broken', 'unknown'] as const;
const telemetryShape = shape({
  schemaVersion: oneOf([TELEMETRY_SCHEMA_VERSION]),
  tier: oneOf(TIERS),
  measuredAt: s,
  stale: b,
  sources: list(shape({ name: s, status: oneOf(SOURCE_STATUS), measuredAt: s, detail: s })),
  health: shape({
    status: oneOf(HEALTH_STATUS), summary: s, newestStoryMin: n,
    diskUsedPct: n, walMiB: n, pendingRoutes: n, lastFlushAt: s,
  }),
  computers: list(shape({ id: s, label: s, role: s, state: s, commit: s, rssGiB: n, diskUsedPct: n })),
  activity: list(shape({ at: s, kind: s, title: s, detail: s, commit: s })),
});

const parseTimestamp = (value: unknown): number | null => {
  if (typeof value !== 'string') return null;
  const text = value.trim();
  if (text === '' || !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})$/.test(text)) return null;
  const ms = Date.parse(text);
  return Number.isFinite(ms) ? ms : null;
};

/** Fail-closed: missing or unparseable time, no usable nowMs, anything more than FUTURE_SKEW_MS ahead or older than STALE_AFTER_MS is stale. */
export function isStaleTimestamp(measuredAt: string, nowMs: number): boolean {
  const at = parseTimestamp(measuredAt);
  if (at === null || !Number.isFinite(nowMs) || nowMs <= 0) return true;
  if (at - nowMs > FUTURE_SKEW_MS) return true;
  return nowMs - at > STALE_AFTER_MS;
}

const ownerDiagnostics = (doc: ChoirTelemetryDocument): boolean =>
  doc.health.diskUsedPct >= 0 || doc.health.walMiB >= 0 || doc.health.pendingRoutes >= 0 || doc.health.lastFlushAt !== ''
  || doc.computers.some((c) => c.rssGiB >= 0 || c.diskUsedPct >= 0);

/** The document as `choir.telemetry.v0`, or null: another version, a missing or wrong field, or a public document with owner diagnostics rejects it all. */
export function normalizeTelemetry(raw: unknown, nowMs: number): ChoirTelemetryDocument | null {
  try {
    const doc = telemetryShape(raw);
    if (doc.tier === 'public' && ownerDiagnostics(doc)) return null;
    return { ...doc, stale: doc.stale || isStaleTimestamp(doc.measuredAt, nowMs) };
  } catch { return null; }
}

// ---- derived words for display: a stale or unavailable reading is never called healthy ----

export function healthToneOf(stale: boolean, status: string, origin = 'live'): string {
  if (origin === 'unavailable' || status === 'unknown') return 'neutral';
  if (origin === 'snapshot' && stale) return 'neutral';
  if (status === 'broken') return 'bad';
  if (status === 'degraded') return 'warn';
  if (status === 'ok') return stale ? 'neutral' : 'ok';
  return 'neutral';
}

export function healthWordOf(stale: boolean, status: string, origin = 'live'): string {
  if (origin === 'unavailable') return 'Unavailable';
  if (origin === 'snapshot' && stale) return 'Unmeasured';
  if (status === 'broken') return stale ? 'Broken, stale' : 'Broken';
  if (status === 'degraded') return stale ? 'Degraded, stale' : 'Degraded';
  if (status === 'ok') return stale ? 'Stale' : 'Healthy';
  return 'Unmeasured';
}

export function measureWordOf(origin: string, stale: boolean): string {
  if (origin === 'unavailable') return 'Unavailable';
  if (origin === 'live') return stale ? 'Stale' : 'Measured';
  if (origin === 'cached') return stale ? 'Stale last read' : 'Last live read';
  if (origin === 'snapshot') return stale ? 'Stale snapshot' : 'Public snapshot';
  return 'Unavailable';
}

export function healthTone(view: { stale: boolean; health: { status: string }; origin?: string }): string {
  return healthToneOf(view.stale, view.health?.status ?? 'unknown', view.origin ?? 'live');
}

/** The view with staleness recomputed for `nowMs` and its words derived from the fail-closed tone. A stale view or a source whose own
 *  `measuredAt` is stale, missing or unparseable downgrades that source from `ok` to `stale` (never green). */
export function telemetryView(doc: ChoirTelemetryDocument, nowMs: number, origin = 'live', note = ''): ChoirTelemetryView {
  const stale = doc.stale || isStaleTimestamp(doc.measuredAt, nowMs);
  const status = origin === 'unavailable' ? 'unknown' : doc.health.status;
  const sources = doc.sources.map((source) =>
    source.status === 'ok' && (stale || isStaleTimestamp(source.measuredAt, nowMs)) ? { ...source, status: 'stale' } : source);
  return {
    ...doc,
    stale,
    sources,
    health: origin === 'unavailable' ? { ...doc.health, status } : doc.health,
    origin,
    source: origin,
    note,
    healthTone: healthToneOf(stale, status, origin),
    healthWord: healthWordOf(stale, status, origin),
    measureWord: measureWordOf(origin, stale),
  };
}

// ---- safe public-tier views ----

const healthStatusOf = (value: string): string => (value === 'ok' || value === 'degraded' || value === 'broken' || value === 'unknown' ? value : 'unknown');

/** A clearly-labeled unavailable view: nothing measured, never healthy. */
export function unavailableTelemetry(reason = 'Live telemetry is unavailable.'): ChoirTelemetryView {
  const doc: ChoirTelemetryDocument = {
    schemaVersion: TELEMETRY_SCHEMA_VERSION,
    tier: 'public',
    measuredAt: '',
    stale: true,
    sources: [{ name: 'live telemetry', status: 'unavailable', measuredAt: '', detail: reason }],
    health: {
      status: 'unknown', summary: 'No health measurement is available.', newestStoryMin: -1,
      diskUsedPct: -1, walMiB: -1, pendingRoutes: -1, lastFlushAt: '',
    },
    computers: [],
    activity: [],
  };
  return telemetryView(doc, 0, 'unavailable', reason);
}

/** The public-tier fallback derived from a `choir.desk.snapshot.v0`: coarse health, newest story age and releases; no exact owner figures.
 *  A stale snapshot never reports 'broken' or 'ok' — it reports unmeasured/unknown. */
export function telemetryFromSnapshot(snapshot: ChoirDeskSnapshot, nowMs = 0, note = '', liveDetail = ''): ChoirTelemetryView {
  const measuredAt = snapshot.meta.generatedAt;
  const stale = isStaleTimestamp(measuredAt, nowMs);
  const measured = snapshot.paper.measured === true && !stale;
  const status = measured ? healthStatusOf(snapshot.paper.healthStatus) : 'unknown';
  const newestStoryMin = measured && Number.isFinite(snapshot.paper.newestStoryMin) ? snapshot.paper.newestStoryMin : -1;
  const summary = stale
    ? 'Shipped snapshot is stale; live paper health has not been measured.'
    : !measured
      ? 'Paper health was not measured in the shipped snapshot.'
      : `Shipped snapshot health is ${status}${newestStoryMin >= 0 ? `; newest story ${newestStoryMin} min old.` : '.'}`;
  const sources: ChoirTelemetrySourceInfo[] = [
    { name: 'shipped snapshot', status: stale ? 'stale' : 'ok', measuredAt, detail: 'Public tier snapshot shipped with the app; not a live host reading.' },
    { name: 'live telemetry', status: 'unavailable', measuredAt: '', detail: liveDetail || 'The owner live telemetry route is not available in this view.' },
  ];
  const activity: ChoirTelemetryActivity[] = snapshot.campaign.releases.map((r) => ({
    at: measuredAt,
    kind: 'release',
    title: `${r.version} ${r.title}`.trim() || r.version,
    detail: [r.status, r.client].filter((x) => x !== '').join(' \u00b7 '),
    commit: '',
  }));
  const doc: ChoirTelemetryDocument = {
    schemaVersion: TELEMETRY_SCHEMA_VERSION,
    tier: 'public',
    measuredAt,
    stale,
    sources,
    health: {
      status, summary, newestStoryMin,
      diskUsedPct: -1, walMiB: -1, pendingRoutes: -1, lastFlushAt: '',
    },
    computers: [],
    activity,
  };
  return telemetryView(doc, nowMs, 'snapshot', note);
}

// ---- the owner-only live route with fail-closed fallbacks and a generation-keyed cache ----

export type TelemetryReply = { body: unknown; serverTime?: number | null };
export type TelemetryNet = (path: string) => Promise<TelemetryReply>;

let shippedDoc: ChoirDeskSnapshot | null | undefined;
const shippedSnapshot = (): ChoirDeskSnapshot | null => {
  if (shippedDoc === undefined) shippedDoc = normalizeSnapshot(shipped);
  return shippedDoc;
};

const defaultNet: TelemetryNet = async (path) => {
  const r = await authedJSON(path);
  return { body: r.body, serverTime: r.serverTime };
};

const defaultPublicNet: TelemetryNet = async (path) => {
  const r = await getJSON(path, {}, 8000);
  return { body: r.body, serverTime: r.serverTime };
};

let cache: { gen: number; view: ChoirTelemetryView } | null = null;
/** Tests, and nothing else: forget the last live reading. */
export function forgetChoirTelemetry(): void { cache = null; }

const failureDetail = (e: unknown): string => {
  if (isSignedOut(e)) return 'Sign in with the owner key to read live telemetry.';
  if (e instanceof HTTPError) {
    if (e.status === 401) return 'This phone\u2019s sign-in is no longer accepted.';
    if (e.status === 403) return 'This account may not read the owner\u2019s live telemetry.';
    if (e.status === 404) return 'The live telemetry route is not available.';
    return `Live telemetry answered HTTP ${e.status}.`;
  }
  return 'Live telemetry could not be reached.';
};

const snapshotFallback = (snapshot: ChoirDeskSnapshot | null, nowMs: number, note: string, detail: string): ChoirTelemetryView =>
  (snapshot ? telemetryFromSnapshot(snapshot, nowMs, note, detail) : unavailableTelemetry(note));

const failureView = (e: unknown, nowMs: number, snapshot: ChoirDeskSnapshot | null, gen: number): ChoirTelemetryView => {
  const detail = failureDetail(e);
  const fenced = isSignedOut(e) || (e instanceof HTTPError && (e.status === 401 || e.status === 403 || e.status === 404));
  if (fenced || gen !== accountGeneration()) {
    cache = null;
    return snapshotFallback(snapshot, nowMs, fenced ? `${detail} Showing the public snapshot.` : 'The account changed while reading live telemetry; showing the public snapshot.', detail);
  }
  if (cache && cache.gen === gen && cache.gen === accountGeneration()) {
    return telemetryView(cache.view, nowMs, 'cached', 'Live telemetry could not be reached; showing the last live reading.');
  }
  return snapshotFallback(snapshot, nowMs, `${detail} Showing the public snapshot.`, detail);
};

/** The fresh-reading clock: the later usable of the radio clock and the server's Date header, so a frozen radio clock does not misjudge freshness. */
export const laterNow = (clockMs: number, serverMs: number): number => {
  const local = Number.isFinite(clockMs) && clockMs > 0 ? clockMs : 0;
  const server = Number.isFinite(serverMs) && serverMs > 0 ? serverMs : 0;
  return Math.max(local, server);
};

/** Read the owner-only live telemetry route. `nowMs` is the caller's clock fact; 0 falls back to the reply's Date header for freshness. */
export async function fetchChoirTelemetry(
  nowMs: number,
  net: TelemetryNet = defaultNet,
  snapshot: ChoirDeskSnapshot | null = shippedSnapshot(),
): Promise<ChoirTelemetryView> {
  const gen = accountGeneration();
  let reply: TelemetryReply;
  try {
    reply = await net(TELEMETRY_PATH);
  } catch (e) {
    return failureView(e, nowMs, snapshot, gen);
  }
  if (gen !== accountGeneration()) {
    cache = null;
    return snapshotFallback(snapshot, nowMs, 'The account changed while reading live telemetry; showing the public snapshot.', 'Stale answer dropped after the account changed.');
  }
  const serverTime = typeof reply?.serverTime === 'number' && Number.isFinite(reply.serverTime) && reply.serverTime > 0 ? reply.serverTime : 0;
  const ref = laterNow(nowMs, serverTime);
  const doc = normalizeTelemetry(reply?.body, ref);
  if (!doc) {
    cache = null;
    return snapshotFallback(snapshot, nowMs, 'The live telemetry answer was not a valid choir.telemetry.v0 document. Showing the public snapshot.', 'The live answer was not a valid choir.telemetry.v0 document.');
  }
  const view = telemetryView(doc, ref, 'live', '');
  cache = { gen, view };
  return view;
}

/** Read coarse public live paper health with zero credentials. Rejects non-public replies fail-closed. */
export async function fetchPublicChoirTelemetry(
  nowMs: number,
  publicNet: TelemetryNet = defaultPublicNet,
  snapshot: ChoirDeskSnapshot | null = shippedSnapshot(),
  note = '',
  liveDetail = '',
  fallbackNote = '',
): Promise<ChoirTelemetryView> {
  let reply: TelemetryReply;
  try {
    reply = await publicNet(PUBLIC_TELEMETRY_PATH);
  } catch {
    return snapshotFallback(
      snapshot,
      nowMs,
      fallbackNote || 'Live paper health could not be reached; showing the public snapshot.',
      liveDetail || 'Public live paper health could not be reached.',
    );
  }
  const serverTime = typeof reply?.serverTime === 'number' && Number.isFinite(reply.serverTime) && reply.serverTime > 0 ? reply.serverTime : 0;
  const ref = laterNow(nowMs, serverTime);
  const doc = normalizeTelemetry(reply?.body, ref);
  if (!doc || doc.tier !== 'public') {
    return snapshotFallback(
      snapshot,
      nowMs,
      fallbackNote || 'Live paper health answered an unexpected shape; showing the public snapshot.',
      liveDetail || 'Public live paper health was not a valid public choir.telemetry.v0 document.',
    );
  }
  const activity = doc.activity.length > 0 || !snapshot
    ? doc.activity
    : snapshot.campaign.releases.map((r) => ({
      at: snapshot.meta.generatedAt,
      kind: 'release',
      title: `${r.version} ${r.title}`.trim() || r.version,
      detail: [r.status, r.client].filter((x) => x !== '').join(' \u00b7 '),
      commit: '',
    }));
  return telemetryView({ ...doc, activity }, ref, 'live', note || 'Public live paper health (sign in as owner for full diagnostics).');
}

/** The Choir Desk Live source: signed out reads only the public live route (never the owner route); signed in reads the owner route and falls back to public live health when fenced (401/403/404/signed-out). */
export async function choirTelemetry(
  args: { signedIn: boolean; tick?: number },
  net: TelemetryNet = defaultNet,
  snapshot: ChoirDeskSnapshot | null = shippedSnapshot(),
  publicNet: TelemetryNet = defaultPublicNet,
): Promise<ChoirTelemetryView> {
  const nowMs = clock.ms;
  if (!args.signedIn) {
    cache = null;
    return fetchPublicChoirTelemetry(
      nowMs,
      publicNet,
      snapshot,
      'Signed out: showing public live paper health.',
      'Sign in to read the owner\u2019s live telemetry.',
      'This phone is signed out: showing the shipped public snapshot.',
    );
  }
  const ownerView = await fetchChoirTelemetry(nowMs, net, snapshot);
  if (ownerView.origin === 'live' || ownerView.origin === 'cached') return ownerView;
  const fallbackNote = ownerView.note;
  return fetchPublicChoirTelemetry(
    nowMs,
    publicNet,
    snapshot,
    'Showing public live paper health (owner diagnostics unavailable).',
    ownerView.sources.find((s) => s.name === 'live telemetry')?.detail || 'The owner live telemetry route is not available in this view.',
    fallbackNote,
  );
}
