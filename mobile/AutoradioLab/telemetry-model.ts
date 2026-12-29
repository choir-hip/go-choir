export const TELEMETRY_SCHEMA_VERSION = 'choir.telemetry.v0';
export const TELEMETRY_PATH = '/api/desk/choir/telemetry';
export const PUBLIC_TELEMETRY_PATH = '/api/desk/choir/public-telemetry';
import { isStaleTimestamp, STALE_AFTER_MS, FUTURE_SKEW_MS } from './telemetry-time.ts';
export { isStaleTimestamp, STALE_AFTER_MS, FUTURE_SKEW_MS };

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
