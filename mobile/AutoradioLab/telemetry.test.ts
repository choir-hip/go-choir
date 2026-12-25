// Failure list (written before the code; each line has a test below):
//  T1  the ring buffer is bounded (<= 500 events and <= 256 KiB), coalesces normal writes, flushes at once on a loop
//      detection/error, and reloads from app:/data/telemetry.json across instances.
//  T2  every stored event is allowlisted and sanitized: URLs/queries/tokens/emails/note bodies/secret keys never reach a
//      stored event or the diagnostic bundle; route templates have no query or token; native audio and MetricKit summaries
//      are allowlisted and bounded.
//  T3  playback-loop anomaly detection fires on >= 3 starts of the same entry/segment inside 60 s and on repeated
//      error/recover cycling; three starts spread outside the window do not fire.
//  T4  lap warnings record >= 50 ms as warn and >= 100 ms as overrun risk; below 50 ms records nothing.
//  T5  api.ts records HTTP route templates, methods, status codes and latencies (using the passed clock fact) and never
//      records query strings, tokens, Authorization headers or keys.
//  T6  the report upload goes to the authenticated user's own Choir computer: POST /api/files/Reports (409 means the
//      folder already exists), then PUT /api/files/Reports/autoradio-diag-<YYYYMMDDTHHMMSSZ>.json with the exact bundle.
//  T7  native MetricKit payloads are acknowledged ONLY after the HTTP 2xx upload succeeds; a failed upload keeps them
//      pending; newly arrived native payloads are not wiped.
//  T8  native diagnostics degrade gracefully: a missing/refusing/timing-out native module answers native unavailable,
//      never hangs, and the ring buffer is still uploaded.
//  T9  signed out returns a clear message and sends no request; upload failures are concise and never leak secrets.
// T10  the bundle is hard-capped at 512 KiB, carries app/build info, loop summary, sanitized events and native data,
//      and sets truncated/dropped_events when events are dropped.
// T11  radio-runtime.ts records playback transitions (play/end/error/ran_dry) with entry/kind/segment/clip/track IDs and
//      reason codes only, and triggers playback_loop_detected on repeated starts.
// T12  sign-out wipes app:/data/telemetry.json, clears in-memory telemetry/status, and clears pending native diagnostics.
// T13  routeTemplate redacts user folder/file names, message/document IDs, and story slugs while preserving static Choir API paths.
// T14  sanitizeNativeMetric extracts threadCount, frameCount, and binaries from the nested callStack JSON emitted by DiagnosticsCollector.swift.
// T15  sign-out or account switch mid-upload cancels before PUT, leaves status idle, never recreates telemetry.json, and never acks native payloads.
// T16  ensureTelemetryLoaded racing wipeTelemetry discards old events and never repopulates post-wipe state.
// T17  getJSON non-JSON response records a single not_json event (never ok + not_json) and drops stale-generation responses after sign-out.
// T18  flushTelemetry(..., true) racing wipeTelemetry during initial load or an in-flight write never recreates app:/data/telemetry.json.
// T19  voice-rotation measurement records zero-PII voice events and aggregates segments, rotations, consecutive repeats,
//      distinct voices and max switch time; sign-out/wipe and reset clear the summary.
// T20  explicitly pinned-voice segments are excluded from consecutiveRepeats so an accessibility pin does not look like a rotation fault.
import { afterEach, beforeEach, describe, expect, test } from 'bun:test';
import { clock } from './clock.ts';
import { bindNative, getJSON, nextGeneration, resetSeam, ORIGIN } from './api.ts';
import { lapAt, resetLapClock } from './lap.ts';
import { RadioRuntime } from './radio-runtime.ts';
import type { DeckEvent, DeckItem, DeckOp, DeckPort, DeckState } from './deck.ts';
import type { Entry } from './runsheet-model.ts';
import { paperStory } from './runsheet-entries.ts';
import {
  TELEMETRY_FILE, MAX_EVENTS, MAX_TELEMETRY_BYTES, MAX_REPORT_BYTES,
  ensureTelemetryLoaded, flushTelemetry, resetTelemetryForTest, bindTelemetryStorage, wipeTelemetry,
  recordPlayback, recordSlowLap, recordHttp, recordCache, telemetryEvents, loopSummary, routeTemplate,
  sanitizeNativeMetric, sanitizeNativeAudio, sanitizeEvent, buildDiagnosticBundle,
  recordVoiceSegment, voiceRotationStats, resetVoiceRotation,
} from './telemetry.ts';
import {
  sendDiagnosticReport, diagnosticsStatus, wipeDiagnostics, resetDiagnosticReportForTest,
  readNativeDiagnostics, ackNativeDiagnostics, formatDiagStamp, DIAGNOSTIC_DIR,
} from './telemetry-report.ts';

const KEY = 'choir_sk_test-secret-key-not-real';
const enc = (s: string) => new TextEncoder().encode(s);
const dec = (b: Uint8Array) => new TextDecoder().decode(b);

function memFs(seed: Record<string, string> = {}) {
  const files = new Map<string, Uint8Array>();
  for (const [p, t] of Object.entries(seed)) files.set(p, enc(t));
  const storage = {
    fs: {
      atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
      writeFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
      readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('no ' + p), { code: 'ENOENT' }); return b; },
      rm: async (p: string) => { files.delete(p); },
      stat: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: b.length }; },
      mkdir: async () => undefined,
      readdir: async () => [],
    },
  } as never;
  return { files, storage };
}

type FetchCall = { url: string; method: string; headers: Record<string, string>; body: unknown };
let fetchCalls: FetchCall[] = [];
let fetchHandler: (c: FetchCall) => Response | Promise<Response>;
const realFetch = globalThis.fetch;

const bindKey = (): void => {
  bindNative({ available: true, later: async (r: { op?: string }) => {
    if (r.op === 'session') return { found: true, value: KEY, computerId: 'comp-1' };
    if (r.op === 'keystate') return { state: 'present' };
    return { found: false };
  } } as never);
};
const bindNoKey = (): void => {
  bindNative({ available: true, later: async (r: { op?: string }) => (r.op === 'keystate' ? { state: 'absent' } : { found: false }) } as never);
};

type NativeCall = { action: string; ids: string };
let nativeCalls: NativeCall[] = [];
type NativeScript = (call: NativeCall) => Promise<unknown> | unknown;
const installNative = (script: NativeScript): void => {
  (globalThis as typeof globalThis & { __autoradioDeckPackage?: unknown }).__autoradioDeckPackage = async (name: string, args: Record<string, unknown>) => {
    if (name !== 'diagnostics') throw Object.assign(new Error('unexpected package ' + name), { name: 'NotSupportedError' });
    const call: NativeCall = { action: String(args.action ?? ''), ids: String(args.ids ?? '') };
    nativeCalls.push(call);
    return script(call);
  };
};
const clearNative = (): void => { delete (globalThis as typeof globalThis & { __autoradioDeckPackage?: unknown }).__autoradioDeckPackage; };

const nativeReply = (metrics: unknown[] = [], audio: unknown[] = []): Record<string, unknown> => ({
  native: 'ok', metrics: JSON.stringify(metrics), audio: JSON.stringify(audio), remaining: metrics.length,
});

beforeEach(() => {
  resetSeam(); bindNative(undefined); clearNative();
  resetTelemetryForTest(); resetDiagnosticReportForTest(); resetLapClock();
  clock.ms = 0; fetchCalls = []; nativeCalls = [];
  fetchHandler = () => new Response(JSON.stringify({ status: 'updated' }), { status: 200 });
  globalThis.fetch = (async (u: string, init?: RequestInit) => {
    const headers: Record<string, string> = {};
    const hs = init?.headers as Record<string, string> | undefined;
    if (hs) for (const [k, v] of Object.entries(hs)) headers[k.toLowerCase()] = String(v);
    const c: FetchCall = { url: String(u), method: String(init?.method ?? 'GET'), headers, body: init?.body };
    fetchCalls.push(c);
    return fetchHandler(c);
  }) as never;
});

afterEach(() => { globalThis.fetch = realFetch; delete (globalThis as typeof globalThis & { __autoradioDeckPackage?: unknown }).__autoradioDeckPackage; });

// ---------------------------------------------------------------------------------------------------------------- T1

describe('T1 bounded ring buffer, debounce, urgent flush, reload', () => {
  test('caps at 500 events and <= 256 KiB, persists, and reloads across instances', async () => {
    const { files, storage } = memFs();
    bindTelemetryStorage(storage);
    await ensureTelemetryLoaded(storage);
    for (let i = 0; i < 520; i++) recordPlayback('play', { entry: `entry-${i}`, kind: 'story', segment: 'story', reason: 'start', at: 1000 + i });
    const ev = telemetryEvents();
    expect(ev.length).toBe(MAX_EVENTS);
    expect(ev[0].seq).toBeGreaterThan(1);
    expect((ev.at(-1) as { entry?: string }).entry).toBe('entry-519');
    await flushTelemetry(storage, true);
    const bytes = files.get(TELEMETRY_FILE)!;
    expect(bytes.length).toBeLessThanOrEqual(MAX_TELEMETRY_BYTES);
    const saved = JSON.parse(dec(bytes));
    expect(saved.events.length).toBe(MAX_EVENTS);
    expect(saved.events.at(-1).entry).toBe('entry-519');
    // a new process: same file, empty memory
    resetTelemetryForTest(); bindTelemetryStorage(storage); await ensureTelemetryLoaded(storage);
    expect(telemetryEvents().length).toBe(MAX_EVENTS);
    expect((telemetryEvents().at(-1) as { entry?: string }).entry).toBe('entry-519');
  });

  test('coalesces normal events, flushes at once on loop detection, and trims old events to stay under the byte cap', async () => {
    const { files, storage } = memFs();
    bindTelemetryStorage(storage); await ensureTelemetryLoaded(storage);
    clock.ms = 5000;
    recordPlayback('play', { entry: 'a', kind: 'story', segment: 'story', reason: 'start', at: 5000 });
    // clock did not move past the one-second debounce: no write yet
    expect(await flushTelemetry(storage, false)).toBe(false);
    expect(files.has(TELEMETRY_FILE)).toBe(false);
    // third start of the same entry inside the window: urgent flush
    recordPlayback('play', { entry: 'a', kind: 'story', segment: 'story', reason: 'restart', at: 6000 });
    recordPlayback('play', { entry: 'a', kind: 'story', segment: 'story', reason: 'restart', at: 7000 });
    expect(await flushTelemetry(storage, false)).toBe(true);
    expect(files.has(TELEMETRY_FILE)).toBe(true);
    const saved = JSON.parse(dec(files.get(TELEMETRY_FILE)!));
    expect(saved.events.some((e: { type: string }) => e.type === 'playback_loop_detected')).toBe(true);
    // fill with large loop events to exercise the byte cap on disk
    for (let k = 0; k < 80; k++) {
      for (let r = 0; r < 3; r++) recordPlayback('play', { entry: `e-${k}`, kind: 'story', segment: 'opening', reason: 'start', at: 8000 + k * 100 + r });
    }
    await flushTelemetry(storage, true);
    expect(files.get(TELEMETRY_FILE)!.length).toBeLessThanOrEqual(MAX_TELEMETRY_BYTES);
  });
});

// ---------------------------------------------------------------------------------------------------------------- T2

describe('T2 allowlist redaction', () => {
  test('ids, reasons, labels and routes drop URLs, tokens, emails and query strings', () => {
    const email = 'alice@example.com';
    const secret = 'TOKEN-SECRET-123';
    expect(routeTemplate(`/api/platform/takes/abc?token=${secret}`)).toBe('/api/platform/takes/:id');
    expect(routeTemplate(`/api/files/Reports/${'x'.repeat(40)}.json?access=${secret}`)).toBe('/api/files/:path');
    expect(routeTemplate(`/api/users/${email}`)).toBe('/api/:id/:id');
    expect(routeTemplate('https://evil.example/x?token=a')).toBe('/[invalid]');
    for (const bad of [`https://x/y?token=${secret}`, email, `tok=${secret}`, 'note body words']) expect(routeTemplate('/x/' + encodeURIComponent(bad))).not.toContain(secret);

    const e = recordPlayback('play', {
      entry: `https://x/y?token=${secret}`, kind: 'story', segment: 'opening', clip: email,
      track: `ep:${secret}?token=1`, reason: `tok=${secret}`, at: 1000,
    });
    const text = JSON.stringify(e);
    expect(text).not.toContain(secret); expect(text).not.toContain(email); expect(text).not.toContain('?');
    expect(e.entry).toBe(''); expect(e.clip).toBe(''); expect(e.track).toBe(''); // a value with a query marker is refused whole
    const h = recordHttp({ method: 'GET', path: `/api/platform/takes/abc?token=${secret}`, status: 200, latencyMs: 12, outcome: 'ok', at: 1000 });
    expect(JSON.stringify(h)).not.toContain(secret);
    expect((h as { route: string }).route).toBe('/api/platform/takes/:id');
    const lap = recordSlowLap(`label ${email} ${secret}`, `prev ${secret}`, 60, 1000);
    expect(lap).toBeNull(); // a label with disallowed characters is refused whole
  });

  test('a tampered telemetry file and native diagnostics are allowlisted and bounded', async () => {
    const malicious = {
      v: 1, nextSeq: 99,
      events: [
        { seq: 1, at: 1000, type: 'playback', action: 'play', entry: `https://x?token=SECRET`, kind: 'story', segment: 'story', clip: '', track: '', reason: 'tok=SECRET', email: 'alice@example.com', body: 'private note text', auth: 'Bearer SECRET' },
        { seq: 2, at: 1001, type: 'unknown_event', secret: 'SECRET' },
        { seq: 3, at: 1002, type: 'http', method: 'GET', route: '/api/x?token=SECRET', status: 200, latency_ms: 4, outcome: 'ok', authorization: `Bearer ${KEY}` },
      ],
    };
    const { files, storage } = memFs({ [TELEMETRY_FILE]: JSON.stringify(malicious) });
    bindTelemetryStorage(storage); await ensureTelemetryLoaded(storage);
    const ev = telemetryEvents();
    expect(ev.length).toBe(2);
    expect(JSON.stringify(ev)).not.toContain('SECRET'); expect(JSON.stringify(ev)).not.toContain('alice@example.com'); expect(JSON.stringify(ev)).not.toContain('private note');
    expect(JSON.stringify(ev)).not.toContain(KEY);

    const metric = sanitizeNativeMetric({
      id: 'm1', kind: 'crash', received_at: 1234, app_version: '1.2', app_build: '9',
      summary: JSON.stringify({ threadCount: 3, frameCount: 12, exceptionType: 1, exceptionCode: 2, signal: 11, terminationReason: 'alice@example.com', binaries: ['Autoradio', '/Users/wiz/secret', 'UIKit'], body: 'private note' }),
      email: 'alice@example.com', auth: 'Bearer SECRET',
    });
    expect(metric).not.toBeNull();
    expect(JSON.stringify(metric)).not.toContain('alice@example.com'); expect(JSON.stringify(metric)).not.toContain('SECRET'); expect(JSON.stringify(metric)).not.toContain('private note');
    expect((metric as { summary: { binaries: string[] } }).summary.binaries).toEqual(['Autoradio', 'UIKit']);
    // oversize summary is cut to the payload cap
    const huge = sanitizeNativeMetric({ id: 'huge', kind: 'hang', received_at: 1, app_version: '1', app_build: '1', summary: JSON.stringify({ binaries: ['A'.repeat(100000)] }) });
    expect(JSON.stringify(huge).length).toBeLessThanOrEqual(64 * 1024 + 1024);

    const audio = sanitizeNativeAudio({ id: 'a1', at: 5, kind: 'route_change', reason: 2, category: 'AVAudioSessionCategoryPlayback', inputs: ['MicrophoneBuiltIn', 'alice@example.com'], outputs: ['Speaker'], portName: 'Alice’s AirPods' });
    expect(audio).not.toBeNull();
    expect(JSON.stringify(audio)).not.toContain('alice@example.com'); expect(JSON.stringify(audio)).not.toContain('AirPods');
    expect((audio as { outputs: string[] }).outputs).toEqual(['Speaker']);
    expect(sanitizeNativeAudio({ id: 'a2', at: 5, kind: 'made_up' })).toBeNull();
    // extra raw fields in a stored event are dropped by sanitizeEvent
    expect(Object.keys(sanitizeEvent({ ...malicious.events[0], entry: 'e1', reason: 'start' })!).sort()).toEqual(['action', 'at', 'clip', 'entry', 'kind', 'reason', 'segment', 'seq', 'track', 'type']);
    expect(recordCache('story_words', true, 1, 2000)).toMatchObject({ type: 'cache', name: 'story_words', hit: true });
  });
});

// ---------------------------------------------------------------------------------------------------------------- T3

describe('T3 playback-loop anomaly detection', () => {
  test('three starts of the same entry inside 60 s record one high-signal loop event', () => {
    clock.ms = 10_000;
    recordPlayback('play', { entry: 'e1', kind: 'story', segment: 'story', clip: 'c1', reason: 'start', at: 10_000 });
    recordPlayback('play', { entry: 'e1', kind: 'story', segment: 'story', clip: 'c1', reason: 'restart', at: 12_000 });
    recordPlayback('play', { entry: 'e1', kind: 'story', segment: 'story', clip: 'c1', reason: 'restart', at: 15_000 });
    const loops = telemetryEvents().filter((e) => e.type === 'playback_loop_detected') as Array<Record<string, unknown>>;
    expect(loops.length).toBe(1);
    expect(loops[0]).toMatchObject({ entry: 'e1', kind: 'story', segment: 'story', repeats: 3, window_ms: 5000, trigger: 'repeat_start' });
    expect((loops[0].sequence as unknown[]).length).toBe(3);
    expect(loopSummary().count).toBe(1);
    expect((loopSummary().entries as Array<{ entry: string; repeats: number }>)[0]).toMatchObject({ entry: 'e1', repeats: 3 });
  });

  test('starts spread past the 60 s window do not fire', () => {
    recordPlayback('play', { entry: 'e1', kind: 'story', reason: 'start', at: 1000 });
    recordPlayback('play', { entry: 'e1', kind: 'story', reason: 'start', at: 40_000 });
    recordPlayback('play', { entry: 'e1', kind: 'story', reason: 'start', at: 70_000 });
    expect(telemetryEvents().filter((e) => e.type === 'playback_loop_detected').length).toBe(0);
  });

  test('repeated error/recover cycling records a loop event', () => {
    recordPlayback('error', { entry: 'e2', kind: 'episode', segment: 'story', reason: 'engine_lost', at: 1000 });
    recordPlayback('recover', { entry: 'e2', kind: 'episode', segment: 'story', reason: 'session_back', at: 2000 });
    recordPlayback('error', { entry: 'e2', kind: 'episode', segment: 'story', reason: 'engine_lost', at: 3000 });
    recordPlayback('recover', { entry: 'e2', kind: 'episode', segment: 'story', reason: 'session_back', at: 4000 });
    const loops = telemetryEvents().filter((e) => e.type === 'playback_loop_detected') as Array<Record<string, unknown>>;
    expect(loops.some((l) => l.entry === 'e2' && l.trigger === 'error_recover_cycle')).toBe(true);
  });
});

// ---------------------------------------------------------------------------------------------------------------- T4

describe('T4 slow laps', () => {
  test('50 ms is a warning, 100 ms is overrun risk, below 50 ms records nothing', () => {
    expect(recordSlowLap('hold: pump', 'hold: start', 49, 1000)).toBeNull();
    const warn = recordSlowLap('hold: pump', 'hold: start', 50, 1000);
    expect(warn).toMatchObject({ type: 'lap', level: 'warn', ms: 50, label: 'hold: pump', prev_label: 'hold: start' });
    const over = recordSlowLap('radioWrite: done', 'radioWrite: start', 100, 1001);
    expect(over).toMatchObject({ type: 'lap', level: 'overrun_risk', ms: 100 });
    resetLapClock(); clock.ms = 1000; lapAt('a: start', 1000); clock.ms = 1060; lapAt('a: end', 1060);
    expect(telemetryEvents().some((e) => e.type === 'lap' && e.ms === 60)).toBe(true);
  });
});

// ---------------------------------------------------------------------------------------------------------------- T5

describe('T5 HTTP telemetry from api.ts', () => {
  test('records route templates, status and latency; never query, token or Authorization header', async () => {
    const { getJSON, authedJSON } = await import('./api.ts');
    bindKey();
    resetTelemetryForTest();
    clock.ms = 5000;
    fetchHandler = () => { clock.ms = 5132; return new Response(JSON.stringify({ ok: true }), { status: 200, headers: { date: 'Wed, 16 Dec 2026 12:00:00 GMT' } }); };
    await getJSON('/api/platform/publications/resolve', { route: '/pub/x', token: 'QUERY-SECRET' });
    let http = telemetryEvents().filter((e) => e.type === 'http') as Array<Record<string, unknown>>;
    expect(http.length).toBe(1);
    expect(http[0]).toMatchObject({ method: 'GET', route: '/api/platform/publications/resolve', status: 200, latency_ms: 132, outcome: 'ok' });
    expect(JSON.stringify(http)).not.toContain('QUERY-SECRET');
    expect(JSON.stringify(http)).not.toContain('resolve?');
    // authed send: the key and computer header are sent, never recorded
    clock.ms = 6000;
    fetchHandler = () => { clock.ms = 6025; return new Response('{}', { status: 200 }); };
    await authedJSON('/api/files/Reports', { method: 'PUT', query: { token: 'QUERY-SECRET' }, body: enc('{}'), headers: { 'content-type': 'application/json' } });
    expect(fetchCalls.at(-1)!.headers.authorization).toBe(`Bearer ${KEY}`);
    expect(fetchCalls.at(-1)!.headers['x-choir-computer']).toBe('comp-1');
    expect(fetchCalls.at(-1)!.url).toContain('QUERY-SECRET');
    http = telemetryEvents().filter((e) => e.type === 'http') as Array<Record<string, unknown>>;
    expect(http.at(-1)).toMatchObject({ method: 'PUT', route: '/api/files/:path', status: 200, latency_ms: 25, outcome: 'ok' });
    expect(JSON.stringify(telemetryEvents())).not.toContain(KEY);
    expect(JSON.stringify(telemetryEvents())).not.toContain('QUERY-SECRET');
    // transport failure and HTTP failure
    clock.ms = 7000;
    fetchHandler = () => { clock.ms = 7400; throw new Error('offline'); };
    await getJSON('/api/platform/publications/front').catch(() => undefined);
    http = telemetryEvents().filter((e) => e.type === 'http') as Array<Record<string, unknown>>;
    expect(http.at(-1)).toMatchObject({ route: '/api/platform/publications/front', status: 0, latency_ms: 400, outcome: 'network' });
    clock.ms = 8000;
    fetchHandler = () => { clock.ms = 8010; return new Response('{"error":"nope"}', { status: 503 }); };
    await getJSON('/health').catch(() => undefined);
    http = telemetryEvents().filter((e) => e.type === 'http') as Array<Record<string, unknown>>;
    expect(http.at(-1)).toMatchObject({ route: '/health', status: 503, outcome: 'http_error' });
  });
});

// ---------------------------------------------------------------------------------------------------------------- T6-T10

const setupReport = (handlers?: { onPut?: (c: FetchCall) => Response | Promise<Response> }) => {
  const m = memFs();
  bindKey();
  const metric = { id: 'm1', kind: 'crash', received_at: 1234, app_version: '1.2.3', app_build: '45', summary: JSON.stringify({ threadCount: 2, frameCount: 7, exceptionType: 1, exceptionCode: 2, signal: 11, binaries: ['Autoradio', 'UIKit'] }) };
  const audio = { id: 'a1', at: 999, kind: 'interruption_began', reason: 1, category: 'AVAudioSessionCategoryPlayback', inputs: [], outputs: ['Speaker'] };
  const order: string[] = [];
  installNative((call) => {
    if (call.action === 'read') return nativeReply([metric], [audio]);
    if (call.action === 'ack') { order.push('ack'); return { native: 'ok', metrics: '[]', audio: '[]', remaining: 0 }; }
    if (call.action === 'wipe') { order.push('wipe'); return { native: 'ok', metrics: '[]', audio: '[]', remaining: 0 }; }
    return { native: 'unavailable', metrics: '[]', audio: '[]', remaining: 0 };
  });
  fetchHandler = (c) => {
    if (c.url.endsWith('/api/files/Reports') && c.method === 'POST') { order.push('mkdir'); return new Response('{"error":"directory already exists"}', { status: 409 }); }
    if (c.url.includes('/api/files/Reports/') && c.method === 'PUT') {
      order.push('put');
      if (handlers?.onPut) return handlers.onPut(c);
      return new Response('{"status":"updated","message":"file saved"}', { status: 200 });
    }
    return new Response('{}', { status: 200 });
  };
  return { ...m, metric, audio, order };
};
const bodyText = (body: unknown): string => body instanceof Uint8Array ? dec(body) : String(body ?? '');

describe('T6-T10 diagnostic report upload, ack, redaction and failures', () => {
  test('T6 creates Reports when needed, uploads to Reports/autoradio-diag-<stamp>.json with auth and exact bundle, then acks', async () => {
    const { storage, order } = setupReport();
    bindTelemetryStorage(storage); await ensureTelemetryLoaded(storage);
    clock.ms = Date.UTC(2026, 11, 16, 12, 34, 56);
    recordPlayback('play', { entry: 'e1', kind: 'story', segment: 'story', clip: 'clip-1', reason: 'start', at: clock.ms });
    const out = await sendDiagnosticReport({ signedIn: true, appVersion: '2.4.0', platform: 'ios' }, storage);
    expect(out).toEqual({ status: 'sent', message: 'Saved to Reports/autoradio-diag-20261216T123456Z.json' });
    expect(diagnosticsStatus()).toEqual(out);
    const mk = fetchCalls.find((c) => c.method === 'POST');
    expect(mk && new URL(mk.url).pathname).toBe('/api/files/Reports');
    expect(mk!.url.startsWith(ORIGIN)).toBe(true);
    const put = fetchCalls.find((c) => c.method === 'PUT')!;
    expect(new URL(put.url).pathname).toBe('/api/files/Reports/autoradio-diag-20261216T123456Z.json');
    expect(put.headers.authorization).toBe(`Bearer ${KEY}`);
    expect(put.headers['x-choir-computer']).toBe('comp-1');
    expect(put.headers['content-type']).toBe('application/json');
    const body = bodyText(put.body);
    expect(enc(body).length).toBeLessThanOrEqual(MAX_REPORT_BYTES);
    const bundle = JSON.parse(body);
    expect(bundle.schema).toBe('autoradio-diagnostic/v1');
    expect(bundle.app).toMatchObject({ version: '2.4.0', platform: 'ios' });
    expect(bundle.app.commit).toBeTruthy();
    expect(bundle.events.some((e: { type: string; action?: string }) => e.type === 'playback' && e.action === 'play')).toBe(true);
    expect(bundle.loop_summary).toBeDefined();
    expect(bundle.native.status).toBe('ok');
    expect(bundle.native.metrics.length).toBe(1);
    expect(bundle.native.metrics[0].id).toBe('m1');
    expect(bundle.native.metrics[0].summary.binaries).toEqual(['Autoradio', 'UIKit']);
    expect(bundle.native.audio[0].kind).toBe('interruption_began');
    expect(order.indexOf('put')).toBeLessThan(order.indexOf('ack'));
    expect(nativeCalls.filter((c) => c.action === 'ack').length).toBe(1);
    expect(nativeCalls.find((c) => c.action === 'ack')!.ids).toBe(JSON.stringify(['m1']));
    expect(body).not.toContain(KEY);
    expect(new URL(put.url).pathname).not.toContain('?');
  });

  test('T6 a missing Reports folder is created (201), and PUT carries the same path', async () => {
    const { storage } = setupReport();
    fetchHandler = (c) => {
      if (c.method === 'POST' && c.url.endsWith('/api/files/Reports')) return new Response('{"status":"created"}', { status: 201 });
      if (c.method === 'PUT') return new Response('{"status":"updated"}', { status: 200 });
      return new Response('{}', { status: 200 });
    };
    clock.ms = Date.UTC(2026, 0, 2, 3, 4, 5);
    const out = await sendDiagnosticReport({ signedIn: true, appVersion: '1' }, storage, { nativeTimeoutMs: 100 });
    expect(out.status).toBe('sent');
    expect(out.message).toBe('Saved to Reports/autoradio-diag-20260102T030405Z.json');
    expect(fetchCalls.map((c) => c.method)).toEqual(['POST', 'PUT']);
  });

  test('T7 a failed upload keeps native payloads pending (no ack) and reports a concise error', async () => {
    const { storage } = setupReport({ onPut: () => new Response('{"error":"boom"}', { status: 500 }) });
    clock.ms = Date.UTC(2026, 11, 16, 12, 0, 0);
    const out = await sendDiagnosticReport({ signedIn: true, appVersion: '1' }, storage, { nativeTimeoutMs: 100 });
    expect(out.status).toBe('error');
    expect(out.message).toContain('500');
    expect(nativeCalls.filter((c) => c.action === 'ack').length).toBe(0);
    expect(diagnosticsStatus().status).toBe('error');
    // network failure: still no ack
    fetchHandler = () => { throw new Error('offline'); };
    const out2 = await sendDiagnosticReport({ signedIn: true, appVersion: '1' }, storage, { nativeTimeoutMs: 100 });
    expect(out2.status).toBe('error');
    expect(out2.message).not.toContain(KEY);
    expect(nativeCalls.filter((c) => c.action === 'ack').length).toBe(0);
  });

  test('T7 a folder POST failure other than 409 stops before PUT and ack', async () => {
    const { storage } = setupReport();
    fetchHandler = (c) => (c.method === 'POST' ? new Response('{"error":"nope"}', { status: 403 }) : new Response('{}', { status: 200 }));
    const out = await sendDiagnosticReport({ signedIn: true, appVersion: '1' }, storage, { nativeTimeoutMs: 100 });
    expect(out.status).toBe('error'); expect(out.message).toContain('403');
    expect(fetchCalls.some((c) => c.method === 'PUT')).toBe(false);
    expect(nativeCalls.filter((c) => c.action === 'ack').length).toBe(0);
  });

  test('T8 native unavailable, throwing or timing out degrades gracefully and still uploads', async () => {
    const { storage } = memFs();
    bindKey();
    clock.ms = Date.UTC(2026, 11, 16, 12, 0, 0);
    installNative(() => ({ native: 'unavailable', metrics: '[]', audio: '[]', remaining: 0 }));
    const out = await sendDiagnosticReport({ signedIn: true, appVersion: '1' }, storage, { nativeTimeoutMs: 50 });
    expect(out.status).toBe('sent');
    const put = fetchCalls.find((c) => c.method === 'PUT')!;
    expect(JSON.parse(bodyText(put.body)).native.status).toBe('unavailable');
    // throwing package
    fetchCalls = []; clearNative();
    (globalThis as typeof globalThis & { __autoradioDeckPackage?: unknown }).__autoradioDeckPackage = async () => { throw Object.assign(new Error('no native'), { name: 'NotSupportedError' }); };
    const out2 = await sendDiagnosticReport({ signedIn: true, appVersion: '1' }, storage, { nativeTimeoutMs: 30 });
    expect(out2.status).toBe('sent');
    expect(JSON.parse(bodyText(fetchCalls.find((c) => c.method === 'PUT')!.body)).native.status).toBe('unavailable');
    // never answers: bounded timeout
    fetchCalls = []; clearNative();
    (globalThis as typeof globalThis & { __autoradioDeckPackage?: unknown }).__autoradioDeckPackage = () => new Promise(() => undefined);
    const t0 = Date.now();
    const out3 = await sendDiagnosticReport({ signedIn: true, appVersion: '1' }, storage, { nativeTimeoutMs: 25 });
    expect(out3.status).toBe('sent'); expect(Date.now() - t0).toBeLessThan(2000);
    expect(JSON.parse(bodyText(fetchCalls.find((c) => c.method === 'PUT')!.body)).native.status).toBe('unavailable');
  });

  test('T9 signed out: no request, clear message; API read functions handle defaults', async () => {
    const { storage } = memFs();
    bindNoKey(); resetSeam(); bindNoKey();
    const out = await sendDiagnosticReport({ signedIn: false }, storage);
    expect(out.status).toBe('signedout'); expect(out.message.toLowerCase()).toContain('sign in');
    expect(fetchCalls.length).toBe(0);
    const snap = await readNativeDiagnostics(20);
    expect(snap).toEqual({ status: 'unavailable', metrics: [], audio: [], remaining: 0 });
    expect(await ackNativeDiagnostics(['m1'], 20)).toBe(false);
    expect(formatDiagStamp(0)).toBe('19700101T000000Z');
    expect(DIAGNOSTIC_DIR).toBe('Reports');
  });

  test('T10 bundle is hard-capped at 512 KiB, sanitizes raw inputs, and reports truncation', () => {
    const events: unknown[] = [];
    for (let i = 0; i < 3000; i++) events.push({ seq: i, at: 1000 + i, type: 'playback', action: 'play', entry: 'entry-' + 'x'.repeat(70), kind: 'story', segment: 'story', clip: 'c', track: 't', reason: 'start' });
    const bundle = buildDiagnosticBundle({
      events: events as never,
      loopSummary: { count: 0, entries: [], recent: [] },
      native: { status: 'ok', metrics: [{ id: 'm1', kind: 'crash', received_at: 1, app_version: '1', app_build: '1', summary: '{"binaries":["Autoradio"]}' }], audio: [] },
      app: { version: '1.2.3', commit: 'abcdef0123456789', dirty: false, committed: '2026-12-16 12:00', platform: 'ios' },
      generatedAt: Date.UTC(2026, 11, 16, 12, 0, 0),
    });
    expect(enc(bundle.body).length).toBeLessThanOrEqual(MAX_REPORT_BYTES);
    const parsed = JSON.parse(bundle.body);
    expect(parsed.truncated).toBe(true);
    expect(parsed.dropped_events).toBeGreaterThan(0);
    expect(parsed.events.length).toBeLessThan(events.length);
    expect(parsed.native.metrics[0].summary.binaries).toEqual(['Autoradio']);
    expect(bundle.dropped).toBeGreaterThan(0);
  });
});

// ---------------------------------------------------------------------------------------------------------------- T11

function makeDeck() {
  let seq = 0; let why: DeckState['why'] = 'empty'; let item = ''; let current: DeckItem | undefined; const journal: DeckEvent[] = []; let acked = 0;
  const line = (type: DeckEvent['type'], it: string, o: Partial<DeckEvent> = {}) => {
    seq += 1; journal.push({ seq, type, item: it, at: '2026-12-16T12:00:00Z', block: 0, seconds: 0, final: 0, rendered: false, end: '', command: '', reason: '', ...o });
  };
  const state = async (): Promise<DeckState> => ({ why, item, block: 0, seconds: 0, duration: 0, held: [], seq, acked, journal: journal.filter((l) => l.seq > acked) });
  const deck: DeckPort = {
    state,
    play: async (it: DeckItem) => { current = it; item = it.id; why = 'playing'; line('started', it.id); return state(); },
    enqueue: async () => state(),
    act: async (_op: DeckOp) => state(),
    ack: async (through: number) => { acked = Math.max(acked, through); return state(); },
    wipe: async () => { current = undefined; item = ''; why = 'empty'; journal.length = 0; return state(); },
  };
  return {
    deck,
    end(end: DeckEvent['end'], reason = ''): void { if (!current) return; line('ended', current.id, { end, rendered: end === 'finished', reason }); current = undefined; item = ''; why = 'empty'; },
    system(command: DeckEvent['command']): void { line('system', current?.id ?? '', { command }); },
    restarted(id: string): void { line('started', id); },
  };
}

describe('T11 radio-runtime playback transitions', () => {
  test('records play/end/error/ran_dry with IDs and reason codes, and loop detection on repeated starts', async () => {
    resetTelemetryForTest();
    clock.ms = 20_000;
    const d = makeDeck();
    const entry = (id: string): Entry => ({ ...paperStory('/pub/test/' + id, 'Title ' + id), id, kind: 'story', text: 'Words of ' + id, placed_by: 'listener' });
    const resolvers = { story: async () => ({ title: 'T', paragraphs: ['Words of e1.'] }) };
    const rt = new RadioRuntime({ deck: d.deck, resolvers, native: { facts: async () => ({ turnOpen: false, remainder: '', position: { block: 0, seconds: 0 }, wants: false, foreground: true }) } });
    const story = entry('e1');
    rt.play(story);
    for (let i = 0; i < 4; i++) await new Promise((r) => setTimeout(r, 0));
    await rt.pump();
    let ev = telemetryEvents().filter((e) => e.type === 'playback') as Array<Record<string, unknown>>;
    expect(ev.some((e) => e.action === 'play' && e.entry === story.id && e.kind === 'story' && e.segment === 'story')).toBe(true);
    expect(JSON.stringify(ev)).not.toContain('Words of'); // never the text
    // failed end records end + error with a sanitized reason code
    d.end('failed', 'the engine could not start it');
    await rt.pump();
    ev = telemetryEvents().filter((e) => e.type === 'playback') as Array<Record<string, unknown>>;
    expect(ev.some((e) => e.action === 'end' && e.entry === story.id && e.reason === 'failed')).toBe(true);
    expect(ev.some((e) => e.action === 'error' && e.entry === story.id)).toBe(true);
    expect(JSON.stringify(ev)).not.toContain('the engine could not start it');
    // ran dry from the deck's system journal line
    d.system('held-dry');
    await rt.pump();
    ev = telemetryEvents().filter((e) => e.type === 'playback') as Array<Record<string, unknown>>;
    expect(ev.some((e) => e.action === 'ran_dry')).toBe(true);
    // three starts of the same entry inside the window trigger a loop event
    resetTelemetryForTest(); clock.ms = 30_000;
    const rt2 = new RadioRuntime({ deck: d.deck, resolvers, native: { facts: async () => ({ turnOpen: false, remainder: '', position: { block: 0, seconds: 0 }, wants: false, foreground: true }) } });
    const e1 = entry('loop-1');
    rt2.play(e1);
    for (let i = 0; i < 6; i++) await new Promise((r) => setTimeout(r, 0));
    await rt2.pump();
    for (let k = 0; k < 2; k++) { d.restarted('loop-1'); await rt2.pump(); }
    const loops = telemetryEvents().filter((e) => e.type === 'playback_loop_detected') as Array<Record<string, unknown>>;
    expect(loops.length).toBeGreaterThanOrEqual(1);
    expect(loops[0].entry).toBe('loop-1');
  });
});

// ---------------------------------------------------------------------------------------------------------------- T12

describe('T12 sign-out wipe', () => {
  test('removes the persisted file, clears memory/status and clears pending native diagnostics', async () => {
    const { files, storage } = setupReport();
    bindTelemetryStorage(storage); await ensureTelemetryLoaded(storage);
    clock.ms = Date.UTC(2026, 11, 16, 12, 0, 0);
    recordPlayback('play', { entry: 'e1', kind: 'story', segment: 'story', reason: 'start', at: clock.ms });
    await flushTelemetry(storage, true);
    expect(files.has(TELEMETRY_FILE)).toBe(true);
    await sendDiagnosticReport({ signedIn: true, appVersion: '1' }, storage, { nativeTimeoutMs: 100 });
    expect(diagnosticsStatus().status).toBe('sent');
    nativeCalls = [];
    await wipeDiagnostics(storage);
    expect(files.has(TELEMETRY_FILE)).toBe(false);
    expect(telemetryEvents().length).toBe(0);
    expect(diagnosticsStatus()).toEqual({ status: 'idle', message: '' });
    expect(nativeCalls.some((c) => c.action === 'wipe')).toBe(true);
    bindTelemetryStorage(storage); await ensureTelemetryLoaded(storage);
    expect(telemetryEvents().length).toBe(0);
  });
});

// ---------------------------------------------------------------------------------------------------------------- T13-T16

describe('T13-T16 review regressions: route redaction, nested callStack, cross-account/sign-out races', () => {
  test('T13 routeTemplate redacts user folder/file names and dynamic IDs while preserving static API routes', () => {
    expect(routeTemplate('/api/files/Taxes/Divorce')).toBe('/api/files/:path');
    expect(routeTemplate('/api/files/Medical/Oncology%20notes')).toBe('/api/files/:path');
    expect(routeTemplate('/api/files/SecretNotes')).toBe('/api/files/:path');
    expect(routeTemplate('/api/email/messages/abc123')).toBe('/api/email/messages/:id');
    expect(routeTemplate('/api/public/story/my-private-title')).toBe('/api/public/story/:id');
    expect(routeTemplate('/api/texture/documents/doc123/revisions')).toBe('/api/texture/documents/:id/revisions');
    expect(routeTemplate('/api/autoradio/programme?token=secret')).toBe('/api/autoradio/programme');
    expect(routeTemplate('/api/platform/publications/front?limit=100')).toBe('/api/platform/publications/front');
  });

  test('T14 sanitizeNativeMetric preserves threadCount, frameCount and binaries from nested callStack emitted by DiagnosticsCollector.swift', () => {
    const raw = {
      id: 'm7',
      kind: 'crash',
      receivedAt: 1700000000000,
      appVersion: '1.0',
      appBuild: '473022',
      summary: JSON.stringify({
        callStack: { threadCount: 4, frameCount: 18, binaries: ['Autoradio', 'libsystem_c.dylib'] },
        exceptionType: 1,
        exceptionCode: 0,
        signal: 11,
        terminationReason: 'SIGSEGV',
      }),
    };
    const m = sanitizeNativeMetric(raw);
    expect(m).not.toBeNull();
    expect(m!.summary.threadCount).toBe(4);
    expect(m!.summary.frameCount).toBe(18);
    expect(m!.summary.binaries).toEqual(['Autoradio', 'libsystem_c.dylib']);
    expect(m!.summary.exceptionType).toBe(1);
    expect(m!.summary.signal).toBe(11);
    expect(m!.summary.terminationReason).toBe('SIGSEGV');
  });

  test('T15 sign-out or account switch mid-upload stops before PUT, leaves status idle and telemetry.json absent', async () => {
    const { files, storage } = setupReport();
    bindTelemetryStorage(storage); await ensureTelemetryLoaded(storage);
    clock.ms = Date.UTC(2026, 11, 16, 12, 0, 0);
    recordPlayback('play', { entry: 'old-entry', kind: 'story', segment: 'story', reason: 'start', at: clock.ms });
    let releasePost: () => void = () => undefined;
    const postGate = new Promise<void>((r) => { releasePost = r; });
    fetchHandler = async (c) => {
      if (c.method === 'POST' && c.url.endsWith('/api/files/Reports')) {
        await postGate;
        return new Response('{"status":"exists"}', { status: 409 });
      }
      return new Response('{"status":"updated"}', { status: 200 });
    };
    const sendP = sendDiagnosticReport({ signedIn: true, appVersion: '1.0' }, storage, { nativeTimeoutMs: 100 });
    for (let i = 0; i < 15; i++) await Promise.resolve();
    // Account A signs out (and even if Account B signs in with a new key) while POST is in flight
    nextGeneration();
    await wipeDiagnostics(storage);
    releasePost();
    await sendP;
    expect(fetchCalls.some((c) => c.method === 'PUT')).toBe(false);
    expect(nativeCalls.filter((c) => c.action === 'ack').length).toBe(0);
    expect(files.has(TELEMETRY_FILE)).toBe(false);
    expect(diagnosticsStatus()).toEqual({ status: 'idle', message: '' });
  });

  test('T16 ensureTelemetryLoaded racing wipeTelemetry never repopulates post-wipe state', async () => {
    resetTelemetryForTest();
    let releaseRead: () => void = () => undefined;
    const readGate = new Promise<void>((r) => { releaseRead = r; });
    const oldData = enc(JSON.stringify({ v: 1, nextSeq: 2, events: [{ seq: 1, at: 1000, type: 'playback', action: 'play', entry: 'old-e1', kind: 'story', segment: 'story', clip: '', track: '', reason: 'start' }] }));
    let removed = false;
    const storage = {
      fs: {
        readFile: async (p: string) => {
          if (p !== TELEMETRY_FILE) throw new Error('ENOENT');
          if (!removed) { await readGate; return oldData; }
          throw new Error('ENOENT');
        },
        atomicWriteFile: async () => undefined,
        rm: async () => { removed = true; },
      },
    } as never;
    const loadP = ensureTelemetryLoaded(storage);
    await Promise.resolve();
    await wipeTelemetry(storage);
    releaseRead();
    await loadP;
    expect(telemetryEvents()).toEqual([]);
  });

  test('T17 getJSON non-JSON records once and drops stale-generation responses after sign-out', async () => {
    resetTelemetryForTest();
    clock.ms = 50_000;
    // Normal non-JSON response records exactly one not_json event (no duplicate ok event)
    fetchHandler = async () => new Response('<html>oops</html>', { status: 200 });
    await expect(getJSON('/api/platform/publications/front')).rejects.toThrow(/not JSON/);
    const httpEvs = telemetryEvents().filter((e) => e.type === 'http') as Array<Record<string, unknown>>;
    expect(httpEvs.length).toBe(1);
    expect(httpEvs[0].outcome).toBe('not_json');
    expect(httpEvs[0].status).toBe(200);

    // Stale-generation non-JSON response arriving after sign-out + wipe records nothing
    resetTelemetryForTest();
    let releaseBody: () => void = () => undefined;
    const bodyGate = new Promise<void>((r) => { releaseBody = r; });
    fetchHandler = async () => {
      await bodyGate;
      return new Response('<html>bad</html>', { status: 200 });
    };
    const reqP = getJSON('/api/platform/publications/front');
    await Promise.resolve();
    nextGeneration();
    await wipeTelemetry();
    releaseBody();
    await expect(reqP).rejects.toThrow(/not JSON/);
    expect(telemetryEvents()).toEqual([]);
  });

  test('T18 force flush racing wipeTelemetry during initial load or in-flight save never recreates telemetry.json', async () => {
    // Case A: force flush waiting on ensureTelemetryLoaded while wipeTelemetry runs
    resetTelemetryForTest();
    let releaseRead: () => void = () => undefined;
    const readGate = new Promise<void>((r) => { releaseRead = r; });
    let writes = 0;
    const files = new Map<string, Uint8Array>();
    const storageA = {
      fs: {
        readFile: async (p: string) => {
          if (p !== TELEMETRY_FILE) throw new Error('ENOENT');
          await readGate;
          throw new Error('ENOENT');
        },
        atomicWriteFile: async (p: string, b: Uint8Array) => { writes += 1; files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
      },
    } as never;
    const flushA = flushTelemetry(storageA, true);
    await Promise.resolve();
    await wipeTelemetry(storageA);
    releaseRead();
    expect(await flushA).toBe(false);
    expect(writes).toBe(0);
    expect(files.has(TELEMETRY_FILE)).toBe(false);

    // Case B: second force flush waiting on an in-flight save while wipeTelemetry runs
    resetTelemetryForTest();
    let releaseWrite: () => void = () => undefined;
    const writeGate = new Promise<void>((r) => { releaseWrite = r; });
    let writeCount = 0;
    const filesB = new Map<string, Uint8Array>();
    const storageB = {
      fs: {
        readFile: async () => { throw new Error('ENOENT'); },
        atomicWriteFile: async (p: string, b: Uint8Array) => {
          writeCount += 1;
          if (writeCount === 1) await writeGate;
          filesB.set(p, b);
        },
        rm: async (p: string) => { filesB.delete(p); },
      },
    } as never;
    bindTelemetryStorage(storageB);
    await ensureTelemetryLoaded(storageB);
    recordPlayback('play', { entry: 'e1', kind: 'story', segment: 'story', reason: 'start', at: 1000 });
    const firstSave = flushTelemetry(storageB, true);
    await Promise.resolve();
    const queuedForce = flushTelemetry(storageB, true);
    await Promise.resolve();
    const wipeP = wipeTelemetry(storageB);
    await Promise.resolve();
    releaseWrite();
    await Promise.all([firstSave, queuedForce, wipeP]);
    expect(writeCount).toBe(1);
    expect(filesB.has(TELEMETRY_FILE)).toBe(false);
  });
});

// ---------------------------------------------------------------------------------------------------------------- T19

describe('T19 voice-rotation measurement', () => {
  test('records zero-PII voice events, aggregates diversity and switch time, and resets on wipe', async () => {
    const a = recordVoiceSegment({ voiceId: 'heart', segment: 'opening', rotated: false, switchMs: 0 });
    expect(a).toMatchObject({ type: 'voice', voiceId: 'heart', segment: 'opening', rotated: false, distinctVoices: 1, switchMs: 0 });
    recordVoiceSegment({ voiceId: 'miles', segment: 'story', rotated: true, switchMs: 120 });
    recordVoiceSegment({ voiceId: 'maeve', segment: 'story', rotated: true, switchMs: 80 });
    expect(voiceRotationStats()).toEqual({ segments: 3, rotations: 2, consecutiveRepeats: 0, distinctVoices: 3, switchMsMax: 120 });
    recordVoiceSegment({ voiceId: 'maeve', segment: 'story', rotated: true, switchMs: 30 });
    expect(voiceRotationStats()).toEqual({ segments: 4, rotations: 3, consecutiveRepeats: 1, distinctVoices: 3, switchMsMax: 120 });
    expect(recordVoiceSegment({ voiceId: 'https://evil?token=SECRET', segment: 'story', rotated: true, switchMs: 1 })).toBeNull();
    expect(voiceRotationStats().segments).toBe(4);
    const evs = telemetryEvents().filter((e) => e.type === 'voice');
    expect(evs).toEqual([
      expect.objectContaining({ seq: 1, type: 'voice', voiceId: 'heart', segment: 'opening', rotated: false, distinctVoices: 1, switchMs: 0 }),
      expect.objectContaining({ seq: 2, type: 'voice', voiceId: 'miles', segment: 'story', rotated: true, distinctVoices: 2, switchMs: 120 }),
      expect.objectContaining({ seq: 3, type: 'voice', voiceId: 'maeve', segment: 'story', rotated: true, distinctVoices: 3, switchMs: 80 }),
      expect.objectContaining({ seq: 4, type: 'voice', voiceId: 'maeve', segment: 'story', rotated: true, distinctVoices: 3, switchMs: 30 }),
    ]);
    expect(JSON.stringify(evs)).not.toContain('SECRET');
    expect(Object.keys(sanitizeEvent({ ...evs[0], email: 'alice@example.com', note: 'private body' })!).sort())
      .toEqual(['at', 'distinctVoices', 'rotated', 'segment', 'seq', 'switchMs', 'type', 'voiceId']);
    await wipeTelemetry();
    expect(voiceRotationStats()).toEqual({ segments: 0, rotations: 0, consecutiveRepeats: 0, distinctVoices: 0, switchMsMax: 0 });
    recordVoiceSegment({ voiceId: 'heart', segment: 'story', rotated: false, switchMs: 5 });
    resetVoiceRotation();
    expect(voiceRotationStats().segments).toBe(0);
  });

  test('T20 explicitly pinned-voice segments do not increment consecutiveRepeats', () => {
    recordVoiceSegment({ voiceId: 'edwin', segment: 'story', rotated: false, pinned: true, switchMs: 0 });
    recordVoiceSegment({ voiceId: 'edwin', segment: 'story', rotated: false, pinned: true, switchMs: 0 });
    recordVoiceSegment({ voiceId: 'edwin', segment: 'story', rotated: false, pinned: true, switchMs: 0 });
    expect(voiceRotationStats()).toEqual({ segments: 3, rotations: 0, consecutiveRepeats: 0, distinctVoices: 1, switchMsMax: 0 });
    recordVoiceSegment({ voiceId: 'heart', segment: 'story', rotated: false, switchMs: 0 });
    recordVoiceSegment({ voiceId: 'heart', segment: 'story', rotated: true, switchMs: 0 });
    expect(voiceRotationStats().consecutiveRepeats).toBe(1);
  });
});
