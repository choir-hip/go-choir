// Choir-in-Choir live telemetry (`choir.telemetry.v0`), written before it (docs/design/choir-desk-rlm-api-v0-2026-12-22.md).
// Failure list:
//  T1 the schema accepts one complete `choir.telemetry.v0` document and drops unknown fields.
//  T2 wrong version, missing fields, non-finite numbers and invalid enums reject the whole document.
//  T3 the tier fence: a public document carrying owner diagnostics is rejected; owner documents are kept.
//  T4 staleness: older than STALE_AFTER_MS, missing or unparseable measuredAt, or no nowMs is stale; stale is never healthy.
//  T5 telemetryFromSnapshot is the safe public-tier fallback (source snapshot, no owner figures, activity from releases).
//  T6 the live read asks the owner route, validates, and derives health tone and words; server Date is the clock when nowMs is 0.
//  T7 signed out, 401, 403, 404, offline or malformed answers fall back to public snapshot/unavailable with zero owner figures.
//  T8 account generation resets the cached live reading (same account may see its last live read on offline; another account or sign-out never can).
//  T9 no clock or randomness is read in the module.
//  T10 B1: staleness covers every source's own measuredAt and the contract never tones a stale computer green; clock selection prefers the later of the radio clock and the server Date with 60s of future-skew tolerance.
import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { bindStore, HTTPError, nextGeneration, resetSeam, SignedOutError } from './api.ts';
import { clock } from './clock.ts';
import { normalizeSnapshot } from './choir-desk.ts';
import {
  choirTelemetry, fetchChoirTelemetry, fetchPublicChoirTelemetry, forgetChoirTelemetry, healthTone, healthToneOf, healthWordOf, isStaleTimestamp, normalizeTelemetry,
  PUBLIC_TELEMETRY_PATH, STALE_AFTER_MS, TELEMETRY_PATH, TELEMETRY_SCHEMA_VERSION, telemetryFromSnapshot, telemetryView, type TelemetryNet,
} from './choir-desk-telemetry.ts';
import shipped from './choir-desk-snapshot.json';
import { code } from './contract-rules.ts';

const NOW = Date.parse('2026-12-22T12:00:00Z');
const MEASURED = '2026-12-22T11:58:00Z';
const copy = <T>(v: T): T => JSON.parse(JSON.stringify(v));
const ownerRaw = (over: Record<string, unknown> = {}) => ({
  schemaVersion: 'choir.telemetry.v0',
  tier: 'owner',
  measuredAt: MEASURED,
  stale: false,
  sources: [
    { name: 'paper guest', status: 'ok', measuredAt: MEASURED, detail: 'Read from the guest.' },
    { name: 'host deploy', status: 'stale', measuredAt: '2026-12-22T11:40:00Z', detail: 'Last deploy reading.' },
  ],
  health: {
    status: 'ok', summary: 'Everything answering.', newestStoryMin: 2.5,
    diskUsedPct: 42.5, walMiB: 12.25, pendingRoutes: 0, lastFlushAt: MEASURED,
  },
  computers: [
    { id: 'comp-1', label: 'Paper guest', role: 'paper', state: 'running', commit: 'abc123', rssGiB: 3.25, diskUsedPct: 42.5 },
  ],
  activity: [
    { at: MEASURED, kind: 'deploy', title: 'Deployed staging', detail: 'release 1.2', commit: 'abc123' },
  ],
  ...over,
});
const publicRaw = (over: Record<string, unknown> = {}) => ownerRaw({
  tier: 'public',
  computers: [],
  health: {
    status: 'ok', summary: 'Public health summary.', newestStoryMin: 2.5,
    diskUsedPct: -1, walMiB: -1, pendingRoutes: -1, lastFlushAt: '',
  },
  ...over,
});
const snapshot = normalizeSnapshot(shipped)!;
const zeroOwner = (v: { computers: unknown[]; health: { diskUsedPct: number; walMiB: number; pendingRoutes: number; lastFlushAt: string } }) => {
  expect(v.computers).toEqual([]);
  expect(v.health.diskUsedPct).toBe(-1);
  expect(v.health.walMiB).toBe(-1);
  expect(v.health.pendingRoutes).toBe(-1);
  expect(v.health.lastFlushAt).toBe('');
};

beforeEach(() => { clock.ms = 0; resetSeam(); forgetChoirTelemetry(); });
afterEach(() => { clock.ms = 0; });

describe('T1, T2 the choir.telemetry.v0 schema', () => {
  test('T1 a complete document validates and unknown fields are dropped', () => {
    expect(TELEMETRY_SCHEMA_VERSION).toBe('choir.telemetry.v0');
    expect(TELEMETRY_PATH).toBe('/api/desk/choir/telemetry');
    const doc = normalizeTelemetry(ownerRaw(), NOW);
    expect(doc).not.toBeNull();
    expect(doc!.schemaVersion).toBe('choir.telemetry.v0');
    expect(doc!.tier).toBe('owner');
    expect(doc!.stale).toBe(false);
    expect(doc!.sources.length).toBe(2);
    expect(doc!.health).toEqual(ownerRaw().health);
    expect(doc!.computers).toEqual(ownerRaw().computers);
    expect(doc!.activity).toEqual(ownerRaw().activity);
    const extra = ownerRaw({ extra: 'x', health: { ...ownerRaw().health, extra: 1 } });
    expect(normalizeTelemetry(extra, NOW)).toEqual(doc);
    for (const bad of [null, 7, 'x', [], {}]) expect(normalizeTelemetry(bad, NOW)).toBeNull();
  });

  test('T2 wrong version, missing fields, non-finite numbers and invalid enums reject the whole document', () => {
    expect(normalizeTelemetry(ownerRaw({ schemaVersion: 'choir.telemetry.v1' }), NOW)).toBeNull();
    const drop = (key: string) => { const v = ownerRaw() as Record<string, any>; delete v[key]; expect(normalizeTelemetry(v, NOW)).toBeNull(); };
    for (const key of ['schemaVersion', 'tier', 'measuredAt', 'stale', 'sources', 'health', 'computers', 'activity']) drop(key);
    const m = ownerRaw() as any; delete m.health.diskUsedPct; expect(normalizeTelemetry(m, NOW)).toBeNull();
    const c = ownerRaw() as any; delete c.computers[0].rssGiB; expect(normalizeTelemetry(c, NOW)).toBeNull();
    const a = ownerRaw() as any; delete a.activity[0].title; expect(normalizeTelemetry(a, NOW)).toBeNull();
    for (const n of [NaN, Infinity, -Infinity, '5', null]) {
      expect(normalizeTelemetry(ownerRaw({ health: { ...ownerRaw().health, pendingRoutes: n } }), NOW)).toBeNull();
      expect(normalizeTelemetry(ownerRaw({ computers: [{ ...ownerRaw().computers[0], rssGiB: n }] }), NOW)).toBeNull();
    }
    expect(normalizeTelemetry(ownerRaw({ tier: 'admin' }), NOW)).toBeNull();
    expect(normalizeTelemetry(ownerRaw({ sources: [{ ...ownerRaw().sources[0], status: 'fine' }] }), NOW)).toBeNull();
    expect(normalizeTelemetry(ownerRaw({ health: { ...ownerRaw().health, status: 'healthy' } }), NOW)).toBeNull();
    expect(normalizeTelemetry(ownerRaw({ stale: 'no' }), NOW)).toBeNull();
  });
});

describe('T3 the public vs owner tier fence', () => {
  test('a public document with owner diagnostics is rejected; a public summary without them is kept', () => {
    expect(normalizeTelemetry(publicRaw(), NOW)).not.toBeNull();
    expect(normalizeTelemetry(ownerRaw({ tier: 'public' }), NOW)).toBeNull();
    expect(normalizeTelemetry(publicRaw(), NOW)!.computers).toEqual([]);
    // A public computer summary is allowed only without memory or disk figures.
    const summary = publicRaw() as any;
    summary.computers = [{ id: 'comp-1', label: 'Paper guest', role: 'paper', state: 'running', commit: 'abc123', rssGiB: -1, diskUsedPct: -1 }];
    expect(normalizeTelemetry(summary, NOW)!.computers.length).toBe(1);
    summary.computers[0].rssGiB = 2;
    expect(normalizeTelemetry(summary, NOW)).toBeNull();
    for (const bad of [
      { health: { ...publicRaw().health, diskUsedPct: 10 } },
      { health: { ...publicRaw().health, walMiB: 1 } },
      { health: { ...publicRaw().health, pendingRoutes: 3 } },
      { health: { ...publicRaw().health, lastFlushAt: MEASURED } },
    ]) expect(normalizeTelemetry(publicRaw(bad), NOW)).toBeNull();
  });
});

describe('T4 staleness and health helpers', () => {
  test('older than STALE_AFTER_MS, missing or unparseable measuredAt, or no nowMs is stale', () => {
    expect(STALE_AFTER_MS).toBe(10 * 60 * 1000);
    expect(normalizeTelemetry(ownerRaw(), NOW)!.stale).toBe(false);
    expect(normalizeTelemetry(ownerRaw({ measuredAt: '2026-12-22T11:50:00Z' }), NOW)!.stale).toBe(false);
    expect(normalizeTelemetry(ownerRaw({ measuredAt: '2026-12-22T11:49:59Z' }), NOW)!.stale).toBe(true);
    for (const measuredAt of ['', 'not-a-date', '2026-12-22 11:58:00']) expect(normalizeTelemetry(ownerRaw({ measuredAt }), NOW)!.stale).toBe(true);
    expect(normalizeTelemetry(ownerRaw(), 0)!.stale).toBe(true);
    expect(normalizeTelemetry(ownerRaw(), Number.NaN)!.stale).toBe(true);
    // A server claiming stale=false on an old reading still fails closed; claiming stale=true stays stale.
    expect(normalizeTelemetry(ownerRaw({ stale: true }), NOW)!.stale).toBe(true);
    expect(normalizeTelemetry(ownerRaw({ stale: false, measuredAt: '2026-12-22T10:00:00Z' }), NOW)!.stale).toBe(true);
  });

  test('a stale or unavailable reading is never reported healthy', () => {
    const fresh = telemetryView(normalizeTelemetry(ownerRaw(), NOW)!, NOW);
    expect(fresh.healthTone).toBe('ok');
    expect(fresh.healthWord).toBe('Healthy');
    expect(fresh.measureWord).toBe('Measured');
    const stale = telemetryView(normalizeTelemetry(ownerRaw({ measuredAt: '2026-12-22T10:00:00Z' }), NOW)!, NOW, 'live', '');
    expect(stale.stale).toBe(true);
    expect(stale.healthTone).toBe('neutral');
    expect(stale.healthTone).not.toBe('ok');
    expect(stale.healthWord).not.toBe('Healthy');
    expect(stale.measureWord).toBe('Stale');
    expect(healthTone(stale)).not.toBe('ok');
    expect(healthWordOf(true, 'ok', 'live')).not.toBe('Healthy');
    expect(healthTone(telemetryView(normalizeTelemetry(ownerRaw({ measuredAt: '2026-12-22T10:00:00Z', health: { ...ownerRaw().health, status: 'broken' } }), NOW)!, NOW))).toBe('bad');
  });
});

describe('T5 telemetryFromSnapshot', () => {
  test('builds a safe public-tier view and never reports Broken from a stale snapshot', () => {
    const staleSnap = copy(snapshot);
    staleSnap.meta.generatedAt = '2026-12-22T09:00:44Z';
    staleSnap.paper.measured = true;
    staleSnap.paper.healthStatus = 'broken';
    staleSnap.paper.newestStoryMin = 0.9;
    const v = telemetryFromSnapshot(staleSnap, NOW);
    expect(v.origin).toBe('snapshot');
    expect(v.source).toBe('snapshot');
    expect(v.tier).toBe('public');
    expect(v.schemaVersion).toBe('choir.telemetry.v0');
    expect(v.measuredAt).toBe(staleSnap.meta.generatedAt);
    expect(v.stale).toBe(true);
    expect(v.health.status).toBe('unknown');
    expect(v.health.newestStoryMin).toBe(-1);
    expect(v.healthTone).toBe('neutral');
    expect(v.healthWord).toBe('Unmeasured');
    expect(v.healthWord).not.toContain('Broken');
    expect(v.measureWord).toBe('Stale snapshot');
    expect(healthToneOf(true, 'broken', 'snapshot')).toBe('neutral');
    expect(healthWordOf(true, 'broken', 'snapshot')).toBe('Unmeasured');
    zeroOwner(v);
    expect(v.activity.length).toBe(snapshot.campaign.releases.length);
    expect(v.activity[0].kind).toBe('release');
    expect(v.activity[0].title).toContain(snapshot.campaign.releases[0].version);
    expect(v.activity[0].commit).toBe('');
    expect(v.sources.some((s) => s.name.includes('snapshot') && s.status === 'stale')).toBe(true);
    expect(v.sources.some((s) => s.name.includes('live') && s.status === 'unavailable')).toBe(true);
    const fresh = telemetryFromSnapshot(staleSnap, Date.parse(staleSnap.meta.generatedAt) + 60_000);
    expect(fresh.stale).toBe(false);
    expect(fresh.health.status).toBe('broken');
    expect(fresh.health.newestStoryMin).toBe(0.9);
    expect(fresh.healthTone).toBe('bad');
    expect(fresh.healthWord).toBe('Broken');
    const unmeasured = copy(snapshot); unmeasured.paper.measured = false;
    const u = telemetryFromSnapshot(unmeasured, NOW);
    expect(u.health.status).toBe('unknown');
    expect(u.healthTone).toBe('neutral');
    expect(u.healthWord).toBe('Unmeasured');
    expect(u.health.newestStoryMin).toBe(-1);
    const blank = copy(snapshot); blank.meta.generatedAt = '';
    expect(telemetryFromSnapshot(blank, NOW).stale).toBe(true);
    expect(telemetryFromSnapshot(blank, NOW).healthTone).toBe('neutral');
    expect(telemetryFromSnapshot(staleSnap).stale).toBe(true);  // no nowMs: fail closed
    expect(telemetryFromSnapshot(staleSnap).health.status).toBe('unknown');
  });
});

describe('T6 the live read', () => {
  test('asks the owner route, validates, derives tone and words, and uses the server Date when nowMs is 0', async () => {
    const asked: string[] = [];
    const net: TelemetryNet = async (path) => { asked.push(path); return { body: ownerRaw(), serverTime: NOW }; };
    const v = await fetchChoirTelemetry(0, net);
    expect(asked).toEqual(['/api/desk/choir/telemetry']);
    expect(v.origin).toBe('live');
    expect(v.tier).toBe('owner');
    expect(v.stale).toBe(false);
    expect(v.healthTone).toBe('ok');
    expect(v.healthWord).toBe('Healthy');
    expect(v.measureWord).toBe('Measured');
    expect(v.computers.length).toBe(1);
    expect(v.activity[0].title).toBe('Deployed staging');
    expect(v.health.pendingRoutes).toBe(0);
    const denied = await fetchChoirTelemetry(0, async () => ({ body: ownerRaw({ schemaVersion: 'x' }), serverTime: NOW }), null);
    expect(denied.origin).toBe('unavailable');
    expect(denied.healthTone).toBe('neutral');
  });

  test('the default net reads authedJSON on /api/desk/choir/telemetry', async () => {
    const calls: string[] = [];
    const items = new Map<string, string>([['choir.key', 'choir_sk_test-not-a-real-key'], ['choir.key-id', 'ak_test'], ['choir.computer-id', 'comp-1']]);
    bindStore({ get: (n) => items.get(n) ?? null, set: (n, v) => { items.set(n, v); }, forget: (n) => { items.delete(n); } });
    const before = globalThis.fetch;
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      calls.push(String(input));
      return new Response(JSON.stringify(ownerRaw()), { status: 200, headers: { 'content-type': 'application/json', date: 'Tue, 22 Dec 2026 12:00:00 GMT' } });
    }) as typeof fetch;
    try {
      const v = await fetchChoirTelemetry(NOW);
      expect(calls).toEqual(['https://choir.news/api/desk/choir/telemetry']);
      expect(v.origin).toBe('live');
      expect(v.tier).toBe('owner');
      expect(v.healthTone).toBe('ok');
    } finally { globalThis.fetch = before; }
  });
});

describe('T7 fail-closed fallbacks', () => {
  test('signed out never calls the owner route and falls back to stale-safe public snapshot when public live fails', async () => {
    let ownerAsked = 0;
    const net: TelemetryNet = async () => { ownerAsked++; return { body: ownerRaw(), serverTime: NOW }; };
    const offlinePublic: TelemetryNet = async () => { throw new Error('offline'); };
    const v = await choirTelemetry({ signedIn: false, tick: 0 }, net, snapshot, offlinePublic);
    expect(ownerAsked).toBe(0);
    expect(v.origin).toBe('snapshot');
    expect(v.tier).toBe('public');
    zeroOwner(v);
    expect(v.healthWord).not.toContain('Broken');
    expect(v.sources.some((s) => s.status === 'unavailable')).toBe(true);
    expect(v.note).toContain('signed out');
  });

  test('401, 403, 404, signed out, offline or malformed answers never show owner figures', async () => {
    const errors: unknown[] = [new SignedOutError(), new HTTPError(401, 'no'), new HTTPError(403, 'forbidden'), new HTTPError(404, 'missing'), new Error('offline')];
    for (const e of errors) {
      const v = await fetchChoirTelemetry(NOW, async () => { throw e; });
      expect(['snapshot', 'unavailable']).toContain(v.origin);
      expect(v.tier).toBe('public');
      zeroOwner(v);
      expect(v.healthTone).not.toBe('ok');
      expect(v.sources.some((s) => s.status === 'unavailable')).toBe(true);
      expect(JSON.stringify(v)).not.toContain('abc123');
    }
    const bad = await fetchChoirTelemetry(NOW, async () => ({ body: ownerRaw({ tier: 'public' }), serverTime: NOW }));
    expect(bad.origin).toBe('snapshot');
    expect(bad.tier).toBe('public');
    zeroOwner(bad);
    const noSnapshot = await fetchChoirTelemetry(NOW, async () => { throw new HTTPError(404, 'x'); }, null);
    expect(noSnapshot.origin).toBe('unavailable');
    expect(noSnapshot.health.status).toBe('unknown');
    expect(noSnapshot.healthTone).toBe('neutral');
    expect(noSnapshot.computers).toEqual([]);
  });
});

describe('T8 account generation resets the cached telemetry', () => {
  test('same account gets its last live read on an offline failure; a sign-out or another account never does', async () => {
    let offline = false;
    let body: unknown = ownerRaw();
    const net: TelemetryNet = async () => { if (offline) throw new Error('offline'); return { body: copy(body), serverTime: NOW }; };
    const live = await fetchChoirTelemetry(NOW, net);
    expect(live.origin).toBe('live');
    expect(live.computers.length).toBe(1);
    offline = true;
    const cached = await fetchChoirTelemetry(NOW + 60_000, net);
    expect(cached.origin).toBe('cached');
    expect(cached.computers.length).toBe(1);
    expect(cached.measureWord.toLowerCase()).toContain('last');
    expect(cached.stale).toBe(false);
    // 401/403 clears the cache and never serves it.
    const denied = await fetchChoirTelemetry(NOW + 60_000, async () => { throw new HTTPError(403, 'no'); });
    expect(denied.origin).toBe('snapshot');
    zeroOwner(denied);
    // a new generation never sees the old account's cache
    offline = false; body = ownerRaw(); await fetchChoirTelemetry(NOW, net);
    nextGeneration();
    offline = true;
    const moved = await fetchChoirTelemetry(NOW + 120_000, net);
    expect(moved.origin).toBe('snapshot');
    expect(moved.tier).toBe('public');
    zeroOwner(moved);
    // a live answer that lands after the generation moved is dropped
    nextGeneration();
    let resolveNet!: (r: { body: unknown; serverTime: number }) => void;
    const pending = fetchChoirTelemetry(NOW, () => new Promise((r) => { resolveNet = r; }));
    nextGeneration();
    resolveNet({ body: ownerRaw(), serverTime: NOW });
    const late = await pending;
    expect(late.origin).toBe('snapshot');
    expect(late.tier).toBe('public');
    zeroOwner(late);
    // forget also clears
    offline = false; await fetchChoirTelemetry(NOW, net);
    forgetChoirTelemetry(); offline = true;
    const forgotten = await fetchChoirTelemetry(NOW + 1000, net);
    expect(forgotten.origin).toBe('snapshot');
    zeroOwner(forgotten);
  });
});

describe('T10 B1 source staleness, contract tone, and clock selection', () => {
  test('a last live read three hours later downgrades an ok source to stale and a stale computer is never toned ok', async () => {
    const live = await fetchChoirTelemetry(NOW, async () => ({ body: ownerRaw(), serverTime: NOW }));
    expect(live.stale).toBe(false);
    expect(live.sources[0].status).toBe('ok');
    const later = NOW + 3 * 60 * 60 * 1000;
    const cached = await fetchChoirTelemetry(later, async () => { throw new Error('offline'); });
    expect(cached.origin).toBe('cached');
    expect(cached.stale).toBe(true);
    expect(cached.sources[0].status).toBe('stale');
    expect(cached.healthTone).not.toBe('ok');
    expect(cached.computers.length).toBe(1);
    const contract = readFileSync(new URL('./choir-desk.contract', import.meta.url), 'utf8');
    const line = contract.split('\n').find((l) => l.includes('choir-desk-live-computer-'))!;
    expect(line).toBeDefined();
    // A stale view must use a neutral tone for computers even when state is running / ok / ready.
    expect(line).toContain('tone=(cht.stale ? "neutral" :');
  });

  test('a fresh top-level document with a source measured two days earlier (or undated) downgrades that source to stale', () => {
    const twoDaysEarlier = new Date(NOW - 2 * 24 * 60 * 60 * 1000).toISOString();
    const raw = ownerRaw({
      sources: [
        { name: 'paper guest', status: 'ok', measuredAt: twoDaysEarlier, detail: 'Read two days ago.' },
        { name: 'host deploy', status: 'stale', measuredAt: twoDaysEarlier, detail: 'Already stale.' },
      ],
    });
    const doc = normalizeTelemetry(raw, NOW)!;
    expect(doc.stale).toBe(false);
    const view = telemetryView(doc, NOW);
    expect(view.stale).toBe(false);
    expect(view.healthTone).toBe('ok');
    expect(view.sources[0].status).toBe('stale');
    expect(view.sources[1].status).toBe('stale');
    const undated = telemetryView(normalizeTelemetry(ownerRaw({
      sources: [{ name: 'paper guest', status: 'ok', measuredAt: '', detail: 'No date.' }],
    }), NOW)!, NOW);
    expect(undated.stale).toBe(false);
    expect(undated.sources[0].status).toBe('stale');
  });

  test('clock selection prefers the later of the radio clock and server Date, with 60s future-skew tolerance', async () => {
    const frozenRadioClock = NOW - 2 * 60 * 60 * 1000;
    const v = await fetchChoirTelemetry(frozenRadioClock, async () => ({ body: ownerRaw(), serverTime: NOW }));
    expect(v.stale).toBe(false);
    expect(v.sources[0].status).toBe('ok');
    expect(isStaleTimestamp('2026-12-22T12:00:30Z', NOW)).toBe(false);
    expect(isStaleTimestamp('2026-12-22T12:01:00Z', NOW)).toBe(false);
    expect(isStaleTimestamp('2026-12-22T12:01:01Z', NOW)).toBe(true);
  });
});

describe('T11 public live paper health read', () => {
  test('signed out reads /api/desk/choir/public-telemetry without calling owner route, keeps zero owner data, and rejects non-public tier', async () => {
    expect(PUBLIC_TELEMETRY_PATH).toBe('/api/desk/choir/public-telemetry');
    let ownerAsked = 0;
    const publicAsked: string[] = [];
    const ownerNet: TelemetryNet = async () => { ownerAsked++; return { body: ownerRaw(), serverTime: NOW }; };
    const pubNet: TelemetryNet = async (path) => {
      publicAsked.push(path);
      return { body: publicRaw({ activity: [] }), serverTime: NOW };
    };
    const v = await choirTelemetry({ signedIn: false, tick: 0 }, ownerNet, snapshot, pubNet);
    expect(ownerAsked).toBe(0);
    expect(publicAsked).toEqual(['/api/desk/choir/public-telemetry']);
    expect(v.origin).toBe('live');
    expect(v.tier).toBe('public');
    expect(v.healthTone).toBe('ok');
    expect(v.healthWord).toBe('Healthy');
    expect(v.health.newestStoryMin).toBe(2.5);
    expect(v.activity.length).toBe(snapshot.campaign.releases.length);
    zeroOwner(v);

    // Explicit clock.ms staleness check (guards against global clock leaks).
    clock.ms = NOW;
    const freshClockView = await choirTelemetry({ signedIn: false, tick: 0 }, ownerNet, snapshot, pubNet);
    expect(freshClockView.stale).toBe(false);
    expect(freshClockView.healthTone).toBe('ok');
    clock.ms = NOW + STALE_AFTER_MS + 1000;
    const staleClockView = await choirTelemetry({ signedIn: false, tick: 0 }, ownerNet, snapshot, pubNet);
    expect(staleClockView.stale).toBe(true);
    expect(staleClockView.healthTone).toBe('neutral');
    clock.ms = 0;

    // A public endpoint response falsely claiming tier=owner is rejected fail-closed.
    const badTier = await fetchPublicChoirTelemetry(NOW, async () => ({ body: ownerRaw(), serverTime: NOW }), snapshot);
    expect(badTier.origin).toBe('snapshot');
    expect(badTier.tier).toBe('public');
    zeroOwner(badTier);

    // Signed-in non-owner (403 on owner route) falls back to live public telemetry with zero owner diagnostics.
    const nonOwner = await choirTelemetry(
      { signedIn: true, tick: 0 },
      async () => { throw new HTTPError(403, 'forbidden'); },
      snapshot,
      pubNet,
    );
    expect(nonOwner.origin).toBe('live');
    expect(nonOwner.tier).toBe('public');
    expect(nonOwner.healthWord).toBe('Healthy');
    zeroOwner(nonOwner);
  });

  test('default public net calls GET /api/desk/choir/public-telemetry without Authorization', async () => {
    const calls: Array<{ url: string; auth: string | null }> = [];
    const before = globalThis.fetch;
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const headers = new Headers(init?.headers);
      calls.push({ url: String(input), auth: headers.get('authorization') });
      return new Response(JSON.stringify(publicRaw()), { status: 200, headers: { 'content-type': 'application/json', date: 'Tue, 22 Dec 2026 12:00:00 GMT' } });
    }) as typeof fetch;
    try {
      const v = await fetchPublicChoirTelemetry(NOW);
      expect(calls).toEqual([{ url: 'https://choir.news/api/desk/choir/public-telemetry', auth: null }]);
      expect(v.origin).toBe('live');
      expect(v.tier).toBe('public');
      expect(v.healthTone).toBe('ok');
    } finally { globalThis.fetch = before; }
  });
});

describe('T9 purity', () => {
  test('no clock or randomness is read in the module', () => {
    const src = readFileSync(new URL('./choir-desk-telemetry.ts', import.meta.url), 'utf8').split('\n').map(code).join('\n');
    expect(src).not.toMatch(/Date\.now|new Date\(|Math\.random|performance\.now/);
  });
});
