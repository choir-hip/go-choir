// Shared playback / loading telemetry: the bounded ring buffer, allowlist redaction, loop anomaly detection and the
// diagnostic bundle formatter. Pure TypeScript (no api.ts import, no clock reads beyond the passed clock fact).
// Failure list: telemetry.test.ts (T1 to T12).
//
// Redaction is by allowlist: every field is constructed here or re-validated by sanitizeEvent/sanitizeNative* on load
// and before upload. Strings are accepted only when they match the small identifier/code character sets below;
// anything containing a URL separator, query marker, '@', whitespace (except lap labels and metric termination
// reasons, which have their own strict sets) or control character is refused whole, never partly kept. A refused value
// is omitted, never truncated to a prefix that might still carry a token.
import type { Storage } from './app.contract.d.ts';
import { clock } from './clock.ts';

export const TELEMETRY_FILE = 'app:/data/telemetry.json';
export const MAX_EVENTS = 500;
export const MAX_TELEMETRY_BYTES = 256 * 1024;
export const MAX_REPORT_BYTES = 512 * 1024;
export const LOOP_WINDOW_MS = 60_000;
export const LOOP_MIN_REPEATS = 3;
export const LAP_WARN_MS = 50;
export const LAP_OVERRUN_MS = 100;
export const NATIVE_METRIC_MAX_BYTES = 64 * 1024;
export const NATIVE_METRICS_MAX = 5;
export const NATIVE_AUDIO_MAX = 100;

export type PlaybackAction = 'play' | 'pause' | 'resume' | 'advance' | 'seek' | 'recover' | 'hold' | 'end' | 'error' | 'ran_dry';
const PLAYBACK_ACTIONS: readonly PlaybackAction[] = ['play', 'pause', 'resume', 'advance', 'seek', 'recover', 'hold', 'end', 'error', 'ran_dry'];
const LOOP_TRIGGERS = ['repeat_start', 'error_recover_cycle'] as const;
const HTTP_METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'OTHER'] as const;
const HTTP_OUTCOMES = ['ok', 'http_error', 'network', 'timeout', 'not_json'] as const;
const NATIVE_AUDIO_KINDS = ['interruption_began', 'interruption_ended', 'route_change', 'media_services_reset'] as const;
const NATIVE_METRIC_KINDS = ['crash', 'hang', 'cpu_exception', 'disk_write_exception', 'app_launch', 'other'] as const;

export type PlaybackTelemetryEvent = { seq: number; at: number; type: 'playback'; action: PlaybackAction; entry: string; kind: string; segment: string; clip: string; track: string; reason: string; position?: number };
export type LoopStep = { action: PlaybackAction; entry: string; at: number };
export type LoopTelemetryEvent = { seq: number; at: number; type: 'playback_loop_detected'; entry: string; kind: string; segment: string; repeats: number; window_ms: number; trigger: (typeof LOOP_TRIGGERS)[number]; reason: string; sequence: LoopStep[] };
export type LapTelemetryEvent = { seq: number; at: number; type: 'lap'; level: 'warn' | 'overrun_risk'; label: string; prev_label: string; ms: number };
export type HttpTelemetryEvent = { seq: number; at: number; type: 'http'; method: (typeof HTTP_METHODS)[number]; route: string; status: number; latency_ms: number; outcome: (typeof HTTP_OUTCOMES)[number] };
export type CacheTelemetryEvent = { seq: number; at: number; type: 'cache'; name: string; hit: boolean; latency_ms: number };
export type ReportTelemetryEvent = { seq: number; at: number; type: 'report'; action: 'sent' | 'failed'; status: number; filename: string; bytes: number };
export type VoiceTelemetryEvent = { seq: number; at: number; type: 'voice'; voiceId: string; segment: string; rotated: boolean; distinctVoices: number; switchMs: number };
export type TelemetryEvent = PlaybackTelemetryEvent | LoopTelemetryEvent | LapTelemetryEvent | HttpTelemetryEvent | CacheTelemetryEvent | ReportTelemetryEvent | VoiceTelemetryEvent;

export type NativeMetricSummary = {
  threadCount?: number; frameCount?: number; exceptionType?: number; exceptionCode?: number; signal?: number;
  hangDurationMs?: number; totalCPUTimeMs?: number; totalSampledTimeMs?: number; totalWritesCaused?: number; totalWritesBytes?: number;
  terminationReason?: string; binaries?: string[]; truncated?: boolean; parse_error?: boolean; bytes?: number;
};
export type NativeMetric = { id: string; kind: string; received_at: number; app_version: string; app_build: string; summary: NativeMetricSummary };
export type NativeAudioEvent = { id: string; at: number; kind: (typeof NATIVE_AUDIO_KINDS)[number]; reason: number; category: string; inputs: string[]; outputs: string[] };
export type NativeSnapshot = { status: 'ok' | 'unavailable'; metrics: NativeMetric[]; audio: NativeAudioEvent[]; remaining: number };

// ---------------------------------------------------------------------------------------------------------------- safe strings

const enc = new TextEncoder();
const bytesOf = (s: string): number => enc.encode(s).length;
const finiteNum = (v: unknown): number | undefined => (typeof v === 'number' && Number.isFinite(v) ? v : undefined);
const intOr = (v: unknown, d = 0): number => { const n = finiteNum(v); return n === undefined ? d : Math.trunc(n); };
const boolOr = (v: unknown, d = false): boolean => (typeof v === 'boolean' ? v : d);

const TOKEN = /^[A-Za-z0-9_.:@+-]{1,96}$/;
const TOKEN_NO_AT = /^[A-Za-z0-9_.:+-]{1,96}$/;
const CODE = /^[A-Za-z0-9_.:-]{1,64}$/;
const LABEL = /^[A-Za-z0-9 _.:-]{1,64}$/;
const REASON_TEXT = /^[A-Za-z0-9 _.:()+-]{1,120}$/;
const BINARY = /^[A-Za-z0-9_.+-]{1,64}$/;
const CATEGORY = /^[A-Za-z0-9_.:-]{1,64}$/;
const PORT = /^[A-Za-z0-9_.-]{1,32}$/;
const COMMIT = /^[0-9a-f]{7,64}$/;

/** A strict identifier: safe characters only, no '@', no '/', no '?', no '=', no '%', no whitespace. Anything else is refused whole. */
export function safeToken(v: unknown, max = 96): string {
  if (typeof v !== 'string' && typeof v !== 'number') return '';
  const s = String(v);
  if (s === '' || s.length > max * 2 || !TOKEN_NO_AT.test(s)) return '';
  return s.slice(0, max);
}
/** A reason/route-free code: lower-case code characters only (a code is never user text). */
export function safeCode(v: unknown, max = 64): string {
  if (typeof v !== 'string') return '';
  const s = v.trim();
  if (s === '' || s.length > max * 2 || !CODE.test(s)) return '';
  return s.slice(0, max);
}
/** A code label (lap names, commit dates) with spaces, no '@', '/', '?', '='. */
export function safeLabel(v: unknown, max = 64): string {
  if (typeof v !== 'string') return '';
  const s = v.trim();
  if (s === '' || s.length > max * 2 || !LABEL.test(s)) return '';
  return s.slice(0, max);
}
const safeReasonText = (v: unknown): string => {
  if (typeof v !== 'string') return '';
  const s = v.trim();
  return s !== '' && s.length <= 240 && REASON_TEXT.test(s) ? s.slice(0, 120) : '';
};

// Known static Choir API/path segments that never carry user folder names, titles or account identifiers.
const STATIC_ROUTE_SEGS = new Set([
  'api', 'autoradio', 'programme', 'turns', 'runsheet', 'ops', 'stream', 'platform', 'publications', 'front',
  'resolve', 'search', 'podcast-clips', 'podcast-feeds', 'podcast-transcript', 'podcast-popular', 'podcast',
  'subscriptions', 'texture', 'documents', 'revisions', 'edition', 'mail', 'email', 'messages', 'drafts',
  'threads', 'folders', 'account', 'auth', 'passkeys', 'session', 'computer', 'computers', 'compute', 'status',
  'health', 'takes', 'system1', 'judgments', 'learning', 'scorecard', 'worldmachine', 'events', 'files',
  'public', 'pub', 'story', 'stories', 'read', 'v1', 'v2',
]);

/** Route template: path only (no query, no fragment, no origin). User paths (/api/files/*) collapse to /api/files/:path and any non-allowlisted segment collapses to ':id'. */
export function routeTemplate(path: unknown): string {
  if (typeof path !== 'string') return '/[invalid]';
  let s = path;
  const q = s.search(/[?#]/);
  if (q >= 0) s = s.slice(0, q);
  if (!s.startsWith('/') || s.startsWith('//') || s.length > 512) return '/[invalid]';
  const rawSegs = s.split('/').slice(1);
  if (rawSegs[0] === 'api' && rawSegs[1] === 'files' && rawSegs.length > 2) return '/api/files/:path';
  const segs = rawSegs.map((seg) => {
    if (seg === '') return '';
    return STATIC_ROUTE_SEGS.has(seg) ? seg : ':id';
  });
  const out = '/' + segs.join('/');
  return out.length > 120 ? out.slice(0, 120) : out;
}

// ---------------------------------------------------------------------------------------------------------------- state and ring buffer

type HistoryEntry = { action: PlaybackAction; entry: string; kind: string; segment: string; at: number; order: number };
type VoiceRotationState = { segments: number; rotations: number; consecutiveRepeats: number; distinct: Set<string>; lastVoiceId: string; switchMsMax: number };
const emptyVoiceRotation = (): VoiceRotationState => ({ segments: 0, rotations: 0, consecutiveRepeats: 0, distinct: new Set<string>(), lastVoiceId: '', switchMsMax: 0 });
type State = {
  loaded: boolean; loading: Promise<void> | null; events: TelemetryEvent[]; bytes: number; nextSeq: number;
  dirty: boolean; urgent: boolean; eventsSinceSave: number; lastSavedAt: number; firstDirtyAt: number;
  saving: Promise<boolean> | null; version: number; epoch: number;
  history: HistoryEntry[]; order: number; loopStamps: Map<string, number>; cycleStamps: Map<string, number>;
  voice: VoiceRotationState;
};
let globalEpoch = 0;
const freshState = (): State => ({
  loaded: false, loading: null, events: [], bytes: 0, nextSeq: 1, dirty: false, urgent: false, eventsSinceSave: 0, lastSavedAt: 0, firstDirtyAt: 0,
  saving: null, version: 0, epoch: ++globalEpoch, history: [], order: 0, loopStamps: new Map(), cycleStamps: new Map(), voice: emptyVoiceRotation(),
});
let state: State = freshState();
let boundStorage: Storage | undefined;

export function resetTelemetryForTest(): void { state = freshState(); boundStorage = undefined; }
export function bindTelemetryStorage(storage: Storage | undefined): void { boundStorage = storage; }
export function telemetryEpoch(): number { return state.epoch; }

function timeOf(at: unknown): number {
  const n = finiteNum(at);
  if (n !== undefined && n >= 0) return n;
  return clock.ms > 0 ? clock.ms : 0;
}

function trimRing(): void {
  while (state.events.length > MAX_EVENTS || state.bytes > MAX_TELEMETRY_BYTES) {
    const ev = state.events.shift();
    if (!ev) break;
    state.bytes -= bytesOf(JSON.stringify(ev));
  }
  if (state.bytes < 0) state.bytes = 0;
}

function pushEvent<T extends TelemetryEvent>(event: Omit<T, 'seq'>): T {
  const e = { ...event, seq: state.nextSeq } as T;
  state.nextSeq += 1;
  state.events.push(e);
  state.bytes += bytesOf(JSON.stringify(e));
  state.version += 1;
  if (!state.dirty) state.firstDirtyAt = clock.ms > 0 ? clock.ms : 0;
  state.dirty = true;
  state.eventsSinceSave += 1;
  trimRing();
  return e;
}

export function telemetryEvents(): TelemetryEvent[] {
  return state.events.map((e) => ({ ...e })) as TelemetryEvent[];
}
export function telemetryEventBytes(): number { return state.bytes; }

// ---------------------------------------------------------------------------------------------------------------- sanitizers

export function sanitizeEvent(raw: unknown): TelemetryEvent | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const o = raw as Record<string, unknown>;
  const type = o.type;
  const seq = intOr(o.seq, 0);
  const at = Math.max(0, intOr(o.at, 0));
  if (type === 'playback') {
    const action = PLAYBACK_ACTIONS.includes(o.action as PlaybackAction) ? (o.action as PlaybackAction) : null;
    if (!action) return null;
    const ev: PlaybackTelemetryEvent = {
      seq, at, type, action, entry: safeToken(o.entry, 96), kind: safeCode(o.kind, 32), segment: safeCode(o.segment, 32),
      clip: safeToken(o.clip, 96), track: safeToken(o.track, 96), reason: safeCode(o.reason, 48),
    };
    const pos = finiteNum(o.position);
    if (pos !== undefined) ev.position = pos;
    return ev;
  }
  if (type === 'playback_loop_detected') {
    const trigger = LOOP_TRIGGERS.includes(o.trigger as (typeof LOOP_TRIGGERS)[number]) ? (o.trigger as (typeof LOOP_TRIGGERS)[number]) : 'repeat_start';
    const seqRaw = Array.isArray(o.sequence) ? o.sequence : [];
    const sequence: LoopStep[] = [];
    for (const item of seqRaw.slice(0, 12)) {
      if (!item || typeof item !== 'object') continue;
      const it = item as Record<string, unknown>;
      const action = PLAYBACK_ACTIONS.includes(it.action as PlaybackAction) ? (it.action as PlaybackAction) : null;
      if (!action) continue;
      sequence.push({ action, entry: safeToken(it.entry, 96), at: Math.max(0, intOr(it.at, 0)) });
    }
    return {
      seq, at, type, entry: safeToken(o.entry, 96), kind: safeCode(o.kind, 32), segment: safeCode(o.segment, 32),
      repeats: Math.max(0, Math.min(1000, intOr(o.repeats, 0))), window_ms: Math.max(0, Math.min(600_000, intOr(o.window_ms, 0))),
      trigger, reason: safeCode(o.reason, 48), sequence,
    };
  }
  if (type === 'lap') {
    const level = o.level === 'warn' || o.level === 'overrun_risk' ? o.level : null;
    if (!level) return null;
    const ms = finiteNum(o.ms);
    if (ms === undefined || ms < 0) return null;
    const label = safeLabel(o.label); const prev = safeLabel(o.prev_label);
    if (label === '') return null;
    return { seq, at, type, level, label, prev_label: prev, ms: Math.round(ms) };
  }
  if (type === 'http') {
    const method = HTTP_METHODS.includes(o.method as (typeof HTTP_METHODS)[number]) ? (o.method as (typeof HTTP_METHODS)[number]) : 'OTHER';
    const outcome = HTTP_OUTCOMES.includes(o.outcome as (typeof HTTP_OUTCOMES)[number]) ? (o.outcome as (typeof HTTP_OUTCOMES)[number]) : 'http_error';
    return {
      seq, at, type, method, route: routeTemplate(o.route), status: Math.max(0, Math.min(599, intOr(o.status, 0))),
      latency_ms: Math.max(0, Math.round(finiteNum(o.latency_ms) ?? 0)), outcome,
    };
  }
  if (type === 'cache') {
    const name = safeCode(o.name, 48);
    if (name === '') return null;
    return { seq, at, type, name, hit: boolOr(o.hit, false), latency_ms: Math.max(0, Math.round(finiteNum(o.latency_ms) ?? 0)) };
  }
  if (type === 'report') {
    const action = o.action === 'sent' || o.action === 'failed' ? o.action : null;
    if (!action) return null;
    return { seq, at, type, action, status: Math.max(0, Math.min(599, intOr(o.status, 0))), filename: safeToken(o.filename, 96), bytes: Math.max(0, Math.min(10_000_000, intOr(o.bytes, 0))) };
  }
  if (type === 'voice') {
    const voiceId = safeToken(o.voiceId, 32);
    if (voiceId === '') return null;
    return {
      seq, at, type, voiceId, segment: safeCode(o.segment, 32), rotated: boolOr(o.rotated, false),
      distinctVoices: Math.max(0, Math.min(1000, intOr(o.distinctVoices, 0))), switchMs: Math.max(0, Math.min(600_000, intOr(o.switchMs, 0))),
    };
  }
  return null;
}

export function sanitizeNativeMetric(raw: unknown): NativeMetric | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const o = raw as Record<string, unknown>;
  const id = safeToken(o.id, 64);
  if (id === '') return null;
  const kind = NATIVE_METRIC_KINDS.includes(o.kind as (typeof NATIVE_METRIC_KINDS)[number]) ? (o.kind as string) : null;
  if (!kind) return null;
  let parsed: Record<string, unknown> = {};
  let parseError = false;
  if (typeof o.summary === 'string') {
    try { const v = JSON.parse(o.summary); parsed = v && typeof v === 'object' && !Array.isArray(v) ? v as Record<string, unknown> : {}; }
    catch { parseError = true; }
  } else if (o.summary && typeof o.summary === 'object' && !Array.isArray(o.summary)) parsed = o.summary as Record<string, unknown>;
  const summary: NativeMetricSummary = {};
  if (parseError) { summary.parse_error = true; summary.bytes = bytesOf(typeof o.summary === 'string' ? o.summary : ''); }
  const cs = parsed.callStack && typeof parsed.callStack === 'object' && !Array.isArray(parsed.callStack)
    ? (parsed.callStack as Record<string, unknown>) : null;
  for (const key of ['threadCount', 'frameCount', 'exceptionType', 'exceptionCode', 'signal', 'hangDurationMs', 'totalCPUTimeMs', 'totalSampledTimeMs', 'totalWritesCaused', 'totalWritesBytes'] as const) {
    const rawVal = parsed[key] !== undefined ? parsed[key] : (cs && (key === 'threadCount' || key === 'frameCount') ? cs[key] : undefined);
    const n = finiteNum(rawVal);
    if (n !== undefined) summary[key] = n;
  }
  const reason = safeReasonText(parsed.terminationReason);
  if (reason !== '') summary.terminationReason = reason;
  const rawBins = Array.isArray(parsed.binaries) ? parsed.binaries : (cs && Array.isArray(cs.binaries) ? cs.binaries : null);
  if (rawBins) {
    const bins: string[] = [];
    for (const b of rawBins) {
      if (typeof b !== 'string' || !BINARY.test(b.slice(0, 65)) || b.length > 64) continue;
      if (!bins.includes(b) && bins.length < 12) bins.push(b);
    }
    summary.binaries = bins;
  }
  if (parsed.truncated === true) summary.truncated = true;
  const metric: NativeMetric = {
    id, kind, received_at: Math.max(0, intOr(o.received_at ?? o.receivedAt, 0)),
    app_version: safeCode(o.app_version ?? o.appVersion, 32), app_build: safeCode(o.app_build ?? o.appBuild, 32), summary,
  };
  if (bytesOf(JSON.stringify(metric)) > NATIVE_METRIC_MAX_BYTES) {
    metric.summary = { truncated: true, bytes: bytesOf(JSON.stringify(metric.summary)), ...(metric.summary.binaries ? { binaries: metric.summary.binaries.slice(0, 4) } : {}) };
  }
  return metric;
}

export function sanitizeNativeAudio(raw: unknown): NativeAudioEvent | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const o = raw as Record<string, unknown>;
  const id = safeToken(o.id, 64);
  if (id === '') return null;
  const kind = NATIVE_AUDIO_KINDS.includes(o.kind as (typeof NATIVE_AUDIO_KINDS)[number]) ? (o.kind as (typeof NATIVE_AUDIO_KINDS)[number]) : null;
  if (!kind) return null;
  const cat = typeof o.category === 'string' && o.category.length <= 128 && CATEGORY.test(o.category) ? o.category.slice(0, 64) : '';
  const ports = (v: unknown): string[] => {
    if (!Array.isArray(v)) return [];
    const out: string[] = [];
    for (const p of v) if (typeof p === 'string' && PORT.test(p.slice(0, 33)) && p.length <= 32 && !out.includes(p) && out.length < 6) out.push(p);
    return out;
  };
  return { id, at: Math.max(0, intOr(o.at, 0)), kind, reason: Math.max(0, Math.min(999, intOr(o.reason, 0))), category: cat, inputs: ports(o.inputs), outputs: ports(o.outputs) };
}

// ---------------------------------------------------------------------------------------------------------------- recording

export type PlaybackInfo = { entry?: unknown; kind?: unknown; segment?: unknown; clip?: unknown; track?: unknown; reason?: unknown; position?: unknown; at?: unknown };
const START_ACTIONS = new Set<PlaybackAction>(['play', 'advance']);

function sameKey(a: { entry: string; segment: string }, entry: string, segment: string): boolean {
  if (entry !== '') return a.entry === entry && (segment === '' || a.segment === '' || a.segment === segment);
  return segment !== '' && a.segment === segment;
}
function inWindow(prevAt: number, nowAt: number, prevOrder: number, nowOrder: number): boolean {
  if (prevAt > 0 && nowAt > 0) return nowAt >= prevAt && nowAt - prevAt <= LOOP_WINDOW_MS;
  return nowOrder - prevOrder <= 20;
}

function checkLoops(ev: PlaybackTelemetryEvent): void {
  const entry = ev.entry, segment = ev.segment;
  if (entry === '' && segment === '') return;
  const recent = state.history.filter((h) => sameKey(h, entry, segment) && inWindow(h.at, ev.at, h.order, state.order));
  if (START_ACTIONS.has(ev.action)) {
    const starts = recent.filter((h) => START_ACTIONS.has(h.action));
    if (starts.length >= LOOP_MIN_REPEATS) {
      const key = `${entry}|${segment}`;
      const last = state.loopStamps.get(key) ?? 0;
      if (starts.length >= last + LOOP_MIN_REPEATS) {
        state.loopStamps.set(key, starts.length);
        const times = starts.map((s) => s.at).filter((t) => t > 0);
        const window = times.length >= 2 ? Math.max(...times) - Math.min(...times) : 0;
        const seqSteps: LoopStep[] = recent.filter((h) => START_ACTIONS.has(h.action)).slice(-12).map((h) => ({ action: h.action, entry: h.entry || h.segment, at: h.at }));
        const loopEv = pushEvent<LoopTelemetryEvent>({
          at: ev.at, type: 'playback_loop_detected', entry, kind: ev.kind, segment, repeats: starts.length,
          window_ms: window, trigger: 'repeat_start', reason: ev.reason || 'repeat_start', sequence: seqSteps,
        });
        void loopEv;
        state.urgent = true;
      }
    }
  }
  if (ev.action === 'error' || ev.action === 'recover') {
    const errors = recent.filter((h) => h.action === 'error').length;
    const recovers = recent.filter((h) => h.action === 'recover').length;
    if (errors >= 2 && recovers >= 2 && ev.action === 'recover') {
      const key = `cycle|${entry}|${segment}`;
      const total = errors + recovers;
      const last = state.cycleStamps.get(key) ?? 0;
      if (total >= last + 4) {
        state.cycleStamps.set(key, total);
        const window = (() => { const ts = recent.map((h) => h.at).filter((t) => t > 0); return ts.length >= 2 ? Math.max(...ts) - Math.min(...ts) : 0; })();
        pushEvent<LoopTelemetryEvent>({
          at: ev.at, type: 'playback_loop_detected', entry, kind: ev.kind, segment, repeats: total, window_ms: window,
          trigger: 'error_recover_cycle', reason: 'error_recover_cycle',
          sequence: recent.filter((h) => h.action === 'error' || h.action === 'recover').slice(-12).map((h) => ({ action: h.action, entry: h.entry || h.segment, at: h.at })),
        });
        state.urgent = true;
      }
    }
  }
}

export function recordPlayback(action: PlaybackAction, info: PlaybackInfo = {}): PlaybackTelemetryEvent {
  const act = PLAYBACK_ACTIONS.includes(action) ? action : 'error';
  const at = timeOf(info.at);
  const base = {
    at, type: 'playback' as const, action: act, entry: safeToken(info.entry, 96), kind: safeCode(info.kind, 32), segment: safeCode(info.segment, 32),
    clip: safeToken(info.clip, 96), track: safeToken(info.track, 96), reason: safeCode(info.reason, 48),
  };
  const pos = finiteNum(info.position);
  const ev = pushEvent<PlaybackTelemetryEvent>(pos !== undefined ? { ...base, position: pos } : base);
  if (action === 'error') state.urgent = true;
  state.order += 1;
  state.history.push({ action: act, entry: ev.entry, kind: ev.kind, segment: ev.segment, at, order: state.order });
  if (state.history.length > 200) state.history.splice(0, state.history.length - 200);
  checkLoops(ev);
  trimRing();
  return ev;
}

export function recordLoopEvent(entry: string, kind: string, segment: string, repeats: number, windowMs: number, trigger: (typeof LOOP_TRIGGERS)[number], sequence: LoopStep[] = [], at?: number): LoopTelemetryEvent {
  const ev = pushEvent<LoopTelemetryEvent>({
    at: timeOf(at), type: 'playback_loop_detected', entry: safeToken(entry, 96), kind: safeCode(kind, 32), segment: safeCode(segment, 32),
    repeats: Math.max(0, Math.min(1000, Math.trunc(repeats))), window_ms: Math.max(0, Math.round(windowMs)), trigger,
    reason: trigger, sequence: sequence.slice(0, 12).map((s) => ({ action: s.action, entry: safeToken(s.entry, 96), at: Math.max(0, Math.trunc(s.at)) })),
  });
  state.urgent = true;
  trimRing();
  return ev;
}

export function recordSlowLap(label: string, prevLabel: string, ms: number, at?: number): LapTelemetryEvent | null {
  if (!Number.isFinite(ms) || ms < LAP_WARN_MS) return null;
  const clean = safeLabel(label); if (clean === '') return null;
  const level = ms >= LAP_OVERRUN_MS ? 'overrun_risk' : 'warn';
  const ev = pushEvent<LapTelemetryEvent>({ at: timeOf(at), type: 'lap', level, label: clean, prev_label: safeLabel(prevLabel), ms: Math.round(ms) });
  if (level === 'overrun_risk') state.urgent = true;
  return ev;
}

export function recordHttp(info: { method?: unknown; path?: unknown; route?: unknown; status?: unknown; latencyMs?: unknown; outcome?: unknown; at?: unknown }): HttpTelemetryEvent {
  const methodRaw = typeof info.method === 'string' ? info.method.toUpperCase() : 'OTHER';
  const method = HTTP_METHODS.includes(methodRaw as (typeof HTTP_METHODS)[number]) ? (methodRaw as (typeof HTTP_METHODS)[number]) : 'OTHER';
  const outcome = HTTP_OUTCOMES.includes(info.outcome as (typeof HTTP_OUTCOMES)[number]) ? (info.outcome as (typeof HTTP_OUTCOMES)[number]) : 'http_error';
  const status = Math.max(0, Math.min(599, Math.trunc(finiteNum(info.status) ?? 0)));
  const ev = pushEvent<HttpTelemetryEvent>({
    at: timeOf(info.at), type: 'http', method, route: routeTemplate(info.route ?? info.path), status,
    latency_ms: Math.max(0, Math.round(finiteNum(info.latencyMs) ?? 0)), outcome,
  });
  if (outcome === 'network' || outcome === 'timeout' || outcome === 'http_error' || status >= 500) state.urgent = true;
  return ev;
}

export function recordCache(name: string, hit: boolean, latencyMs = 0, at?: number): CacheTelemetryEvent | null {
  const clean = safeCode(name, 48); if (clean === '') return null;
  return pushEvent<CacheTelemetryEvent>({ at: timeOf(at), type: 'cache', name: clean, hit: hit === true, latency_ms: Math.max(0, Math.round(finiteNumber(latencyMs))) });
}
function finiteNumber(v: unknown): number { return finiteNum(v) ?? 0; }

export function recordReport(action: 'sent' | 'failed', status: number, filename: string, bytes: number, at?: number): ReportTelemetryEvent {
  const ev = pushEvent<ReportTelemetryEvent>({
    at: timeOf(at), type: 'report', action, status: Math.max(0, Math.min(599, Math.trunc(status))),
    filename: safeToken(filename, 96), bytes: Math.max(0, Math.min(10_000_000, Math.trunc(bytes))),
  });
  if (action === 'failed') state.urgent = true;
  return ev;
}

// Voice-rotation measurement: zero-PII allowlisted events and a compact summary (reset at sign-out/wipe).

export type VoiceSegmentInfo = { voiceId?: unknown; segment?: unknown; rotated?: unknown; switchMs?: unknown; pinned?: unknown; at?: unknown };
export type VoiceRotationStats = { segments: number; rotations: number; consecutiveRepeats: number; distinctVoices: number; switchMsMax: number };

export function recordVoiceSegment(info: VoiceSegmentInfo = {}): VoiceTelemetryEvent | null {
  const voiceId = safeToken(info.voiceId, 32);
  if (voiceId === '') return null;
  const segment = safeCode(info.segment, 32);
  const rotated = info.rotated === true;
  const pinned = info.pinned === true;
  const switchMs = Math.max(0, Math.min(600_000, Math.round(finiteNum(info.switchMs) ?? 0)));
  const v = state.voice;
  v.segments += 1;
  if (rotated) v.rotations += 1;
  if (!pinned && v.lastVoiceId !== '' && v.lastVoiceId === voiceId) v.consecutiveRepeats += 1;
  v.distinct.add(voiceId);
  v.lastVoiceId = voiceId;
  if (switchMs > v.switchMsMax) v.switchMsMax = switchMs;
  return pushEvent<VoiceTelemetryEvent>({ at: timeOf(info.at), type: 'voice', voiceId, segment, rotated, distinctVoices: v.distinct.size, switchMs });
}

export function voiceRotationStats(): VoiceRotationStats {
  const v = state.voice;
  return { segments: v.segments, rotations: v.rotations, consecutiveRepeats: v.consecutiveRepeats, distinctVoices: v.distinct.size, switchMsMax: v.switchMsMax };
}

export function resetVoiceRotation(): void { state.voice = emptyVoiceRotation(); }

// ---------------------------------------------------------------------------------------------------------------- loop summary and bundle

export function loopSummaryFrom(events: TelemetryEvent[]): { count: number; entries: Array<{ entry: string; kind: string; segment: string; repeats: number; trigger: string; at: number; count: number }>; recent: LoopTelemetryEvent[] } {
  const loops = events.filter((e): e is LoopTelemetryEvent => e.type === 'playback_loop_detected');
  const byKey = new Map<string, { entry: string; kind: string; segment: string; repeats: number; trigger: string; at: number; count: number }>();
  for (const l of loops) {
    const key = `${l.entry}|${l.segment}|${l.trigger}`;
    const cur = byKey.get(key);
    if (!cur) byKey.set(key, { entry: l.entry, kind: l.kind, segment: l.segment, repeats: l.repeats, trigger: l.trigger, at: l.at, count: 1 });
    else { cur.repeats = Math.max(cur.repeats, l.repeats); cur.at = Math.max(cur.at, l.at); cur.count += 1; }
  }
  return { count: loops.length, entries: [...byKey.values()], recent: loops.slice(-10) };
}

export function loopSummary() { return loopSummaryFrom(state.events); }

function sanitizeApp(app: { version?: unknown; buildNumber?: unknown; commit?: unknown; dirty?: unknown; committed?: unknown; platform?: unknown } | undefined) {
  const a = app ?? {};
  const bn = typeof a.buildNumber === 'string' && /^[1-9][0-9]{0,8}$/.test(a.buildNumber) ? a.buildNumber : '';
  return {
    version: safeToken(a.version, 32) || 'dev',
    ...(bn ? { build_number: bn } : {}),
    commit: typeof a.commit === 'string' && COMMIT.test(a.commit) ? a.commit : 'unknown',
    dirty: a.dirty === true,
    committed: safeLabel(a.committed, 32),
    platform: safeCode(a.platform, 24),
  };
}

export type BundleInput = {
  events: unknown[];
  loopSummary?: unknown;
  native?: { status?: unknown; metrics?: unknown[]; audio?: unknown[] };
  app?: { version?: unknown; buildNumber?: unknown; commit?: unknown; dirty?: unknown; committed?: unknown; platform?: unknown };
  generatedAt?: number;
};
export type BundleResult = { body: string; bytes: number; truncated: boolean; dropped: number };

export function buildDiagnosticBundle(input: BundleInput): BundleResult {
  const all = input.events.map(sanitizeEvent).filter((e): e is TelemetryEvent => e !== null);
  let dropped = Math.max(0, all.length - MAX_EVENTS);
  let events = all.slice(-MAX_EVENTS);
  const nativeIn = input.native ?? {};
  const nstatus = nativeIn.status === 'ok' ? 'ok' : 'unavailable';
  const metricsAll = (Array.isArray(nativeIn.metrics) ? nativeIn.metrics : []).map(sanitizeNativeMetric).filter((m): m is NativeMetric => m !== null);
  let metrics = metricsAll.slice(0, NATIVE_METRICS_MAX);
  if (metricsAll.length > metrics.length) dropped += metricsAll.length - metrics.length;
  const audioAll = (Array.isArray(nativeIn.audio) ? nativeIn.audio : []).map(sanitizeNativeAudio).filter((a): a is NativeAudioEvent => a !== null);
  let audio = audioAll.slice(0, NATIVE_AUDIO_MAX);
  if (audioAll.length > audio.length) dropped += audioAll.length - audio.length;
  const atMs = finiteNum(input.generatedAt) ?? 0;
  let generated = '1970-01-01T00:00:00.000Z';
  try { generated = new Date(atMs > 0 ? atMs : 0).toISOString(); } catch { /* out-of-range clock fact falls back to epoch 0 */ }
  const app = sanitizeApp(input.app);
  let truncated = dropped > 0;
  const encode = (evs: TelemetryEvent[], ms: NativeMetric[], au: NativeAudioEvent[], extraDropped: number): string => JSON.stringify({
    schema: 'autoradio-diagnostic/v1',
    generated_at: generated,
    generated_at_ms: Math.max(0, Math.trunc(atMs)),
    app,
    events: evs,
    loop_summary: loopSummaryFrom(evs),
    native: { status: nstatus, metrics: ms, audio: au },
    truncated: truncated || extraDropped > 0,
    dropped_events: extraDropped,
  });
  let extraDropped = dropped;
  let body = encode(events, metrics, audio, extraDropped);
  if (bytesOf(body) > MAX_REPORT_BYTES && events.length > 0) {
    // drop the oldest events: binary search the largest suffix that fits
    let lo = 0, hi = events.length;
    while (lo < hi) {
      const mid = Math.ceil((lo + hi) / 2);
      const cand = encode(events.slice(events.length - mid), metrics, audio, dropped + (events.length - mid));
      if (bytesOf(cand) <= MAX_REPORT_BYTES) lo = mid; else hi = mid - 1;
    }
    const drop = events.length - lo;
    events = events.slice(drop);
    extraDropped = dropped + drop;
    truncated = true;
    body = encode(events, metrics, audio, extraDropped);
  }
  if (bytesOf(body) > MAX_REPORT_BYTES && audio.length > 0) {
    let lo = 0, hi = audio.length;
    while (lo < hi) { const mid = Math.ceil((lo + hi) / 2); if (bytesOf(encode(events, metrics, audio.slice(audio.length - mid), extraDropped)) <= MAX_REPORT_BYTES) lo = mid; else hi = mid - 1; }
    extraDropped += audio.length - lo; audio = audio.slice(audio.length - lo); truncated = true;
    body = encode(events, metrics, audio, extraDropped);
  }
  if (bytesOf(body) > MAX_REPORT_BYTES && metrics.length > 0) {
    // keep the newest crash payloads first
    while (metrics.length > 0 && bytesOf(body) > MAX_REPORT_BYTES) { metrics = metrics.slice(1); extraDropped += 1; truncated = true; body = encode(events, metrics, audio, extraDropped); }
  }
  if (bytesOf(body) > MAX_REPORT_BYTES) {
    body = JSON.stringify({
      schema: 'autoradio-diagnostic/v1', generated_at: generated, generated_at_ms: Math.max(0, Math.trunc(atMs)), app,
      events: [], loop_summary: { count: 0, entries: [], recent: [] }, native: { status: nstatus, metrics: [], audio: [] },
      truncated: true, dropped_events: extraDropped,
    });
  }
  return { body, bytes: bytesOf(body), truncated, dropped: extraDropped };
}

// ---------------------------------------------------------------------------------------------------------------- persistence

function parseStored(raw: string): { events: TelemetryEvent[]; nextSeq: number } {
  try {
    const v = JSON.parse(raw);
    if (!v || typeof v !== 'object' || Array.isArray(v)) return { events: [], nextSeq: 1 };
    const arr = Array.isArray((v as { events?: unknown }).events) ? (v as { events: unknown[] }).events : [];
    const events: TelemetryEvent[] = [];
    for (const item of arr) { const e = sanitizeEvent(item); if (e) events.push(e); }
    let nextSeq = Math.max(1, intOr((v as { nextSeq?: unknown }).nextSeq, 1));
    for (const e of events) nextSeq = Math.max(nextSeq, e.seq + 1);
    return { events, nextSeq };
  } catch { return { events: [], nextSeq: 1 }; }
}

export async function ensureTelemetryLoaded(storage?: Storage): Promise<void> {
  const s = storage ?? boundStorage;
  if (s) boundStorage = s;
  if (state.loaded) return;
  if (!s) { state.loaded = true; return; }
  if (state.loading) return state.loading;
  const cur = state;
  const epoch = cur.epoch;
  const run = (async (): Promise<void> => {
    let text = '';
    try { text = new TextDecoder().decode(await s.fs.readFile(TELEMETRY_FILE)); } catch (e) {
      const msg = String((e as Error | null)?.message ?? e ?? '');
      // Missing file is a clean empty start; transient read errors leave loaded=false so we don't clobber history.
      if (/ENOENT|not found|no such/i.test(msg)) { if (state === cur && state.epoch === epoch) state.loaded = true; }
      return;
    }
    if (state !== cur || state.epoch !== epoch) return;
    state.loaded = true;
    if (text === '') return;
    const parsed = parseStored(text);
    if (parsed.events.length === 0) return;
    const existing = state.events;
    state.events = [...parsed.events, ...existing];
    state.nextSeq = Math.max(state.nextSeq, parsed.nextSeq);
    for (const e of existing) state.nextSeq = Math.max(state.nextSeq, e.seq + 1);
    state.bytes = state.events.reduce((n, e) => n + bytesOf(JSON.stringify(e)), 0);
    trimRing();
    // loaded events are the persisted truth: nothing to save unless new in-memory events were kept
    state.dirty = existing.length > 0 ? state.dirty : false;
  })().finally(() => { if (cur.loading === run) cur.loading = null; });
  cur.loading = run;
  return run;
}

function dueForSave(): boolean {
  if (!state.dirty) return false;
  if (state.urgent) return true;
  if (state.eventsSinceSave >= 16) return true;
  const at = clock.ms;
  if (at > 0 && state.firstDirtyAt > 0 && at - state.firstDirtyAt >= 1000) return true;
  return false;
}

export function telemetryFlushDue(): boolean { return dueForSave(); }

export async function flushTelemetry(storage?: Storage, force = false): Promise<boolean> {
  const s = storage ?? boundStorage;
  if (!s) return false;
  boundStorage = s;
  const startEpoch = state.epoch;
  await ensureTelemetryLoaded(s);
  if (state.epoch !== startEpoch) return false;
  if (!force && !dueForSave()) return false;
  if (state.saving) {
    if (!force) return false;
    try { await state.saving; } catch { /* retry below */ }
    if (state.epoch !== startEpoch) return false;
  }
  if (!state.dirty && !force) return false;
  const epoch = state.epoch;
  if (epoch !== startEpoch) return false;
  const version = state.version;
  const savedSeq = state.nextSeq;
  let keptEvents = state.events.slice(-MAX_EVENTS);
  let text = JSON.stringify({ v: 1, nextSeq: state.nextSeq, events: keptEvents });
  while (keptEvents.length > 0 && bytesOf(text) > MAX_TELEMETRY_BYTES) {
    keptEvents = keptEvents.slice(Math.max(1, Math.ceil(keptEvents.length / 10)));
    text = JSON.stringify({ v: 1, nextSeq: state.nextSeq, events: keptEvents });
  }
  const bytes = new TextEncoder().encode(text);
  const run = (async (): Promise<boolean> => {
    if (epoch !== state.epoch) return false;
    try {
      const fs = s.fs as { atomicWriteFile?: (p: string, b: Uint8Array) => Promise<void>; writeFile?: (p: string, b: Uint8Array) => Promise<void> };
      if (typeof fs.atomicWriteFile === 'function') await fs.atomicWriteFile(TELEMETRY_FILE, bytes);
      else if (typeof fs.writeFile === 'function') await fs.writeFile(TELEMETRY_FILE, bytes);
      else return false;
    } catch { return false; }
    if (epoch !== state.epoch) {
      try { await s.fs.rm(TELEMETRY_FILE); } catch { /* the wipe removes it */ }
      return false;
    }
    state.lastSavedAt = clock.ms;
    if (version === state.version) { state.dirty = false; state.urgent = false; state.eventsSinceSave = 0; state.firstDirtyAt = 0; }
    else { state.eventsSinceSave = Math.max(0, state.nextSeq - savedSeq); state.firstDirtyAt = clock.ms > 0 ? clock.ms : 0; }
    return true;
  })();
  state.saving = run;
  try { return await run; } finally { if (state.saving === run) state.saving = null; }
}

export async function flushTelemetryIfDue(storage?: Storage): Promise<boolean> {
  try { return await flushTelemetry(storage, false); } catch { return false; }
}

export async function wipeTelemetry(storage?: Storage): Promise<void> {
  const s = storage ?? boundStorage;
  const prevSaving = state.saving;
  const next = freshState();          // bumps globalEpoch monotonically so any in-flight flush sees epoch !== state.epoch
  next.loaded = true;
  state = next;
  boundStorage = s;
  if (prevSaving) { try { await prevSaving; } catch { /* ignore */ } }
  if (s) {
    try { await s.fs.rm(TELEMETRY_FILE); } catch (e) {
      const msg = String((e as Error | null)?.message ?? e ?? '');
      if (!/ENOENT|not found|no such/i.test(msg)) throw e;
    }
  }
}
