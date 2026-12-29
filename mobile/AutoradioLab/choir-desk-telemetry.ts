// Choir-in-Choir live telemetry (`choir.telemetry.v0`, docs/design/choir-desk-rlm-api-v0-2026-12-22.md):
// the strict schema, fail-closed staleness (every reading is judged against an explicit `nowMs`, never a clock read here),
// the public tier fence, the safe public-snapshot fallback and the owner-only live read. Failure list: choir-desk-telemetry.test.ts.
import shipped from './choir-desk-snapshot.json';
import { accountGeneration, authedJSON, getJSON, HTTPError, isSignedOut } from './api.ts';
import { clock } from './clock.ts';
import { normalizeSnapshot, type ChoirDeskSnapshot } from './choir-desk.ts';

export * from './telemetry-model.ts';
import { TELEMETRY_SCHEMA_VERSION, TELEMETRY_PATH, PUBLIC_TELEMETRY_PATH, isStaleTimestamp,
  normalizeTelemetry, telemetryView, type ChoirTelemetryDocument, type ChoirTelemetryView,
  type ChoirTelemetrySourceInfo, type ChoirTelemetryActivity } from './telemetry-model.ts';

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
