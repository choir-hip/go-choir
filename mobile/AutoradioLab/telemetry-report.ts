// The diagnostic report: reads the shared ring buffer and the thin native diagnostics bridge, formats one redacted bounded
// JSON bundle, uploads it to the signed-in listener's own Choir computer through the existing authenticated Files API
// (internal/autoputer/files.go: POST /api/files/Reports makes the folder, 409 means it exists; PUT /api/files/Reports/<name>
// writes the raw JSON body), and acknowledges native MetricKit payloads ONLY after the HTTP 2xx upload succeeds.
// Native diagnostics are platform-only (MetricKit crash/hang payloads and AVAudioSession notices): a missing, refusing
// or slow native package degrades to native: "unavailable" and never hangs the report or the ring buffer.
import type { Storage } from './app.contract.d.ts';
import { diagnostics } from '@choir/autoradio';
import { accountGeneration, authedJSON, HTTPError, isSignedOut, unreadableWords } from './api.ts';
import { BUILD_INFO } from './build-info.gen.ts';
import { clock } from './clock.ts';
import {
  NATIVE_AUDIO_MAX, NATIVE_METRICS_MAX, buildDiagnosticBundle, bindTelemetryStorage, ensureTelemetryLoaded,
  flushTelemetry, loopSummary, recordReport, sanitizeNativeAudio, sanitizeNativeMetric, telemetryEvents, wipeTelemetry,
  type NativeAudioEvent, type NativeMetric, type NativeSnapshot,
} from './telemetry.ts';

export const DIAGNOSTIC_DIR = 'Reports';
export const DIAGNOSTIC_NATIVE_TIMEOUT_MS = 1500;
export const DIAGNOSTIC_UPLOAD_TIMEOUT_MS = 15000;

export type DiagnosticStatus = { status: 'idle' | 'sent' | 'error' | 'signedout' | 'busy'; message: string };
let lastStatus: DiagnosticStatus = { status: 'idle', message: '' };
let sending = false;
let reportEpoch = 0;

export function resetDiagnosticReportForTest(): void { lastStatus = { status: 'idle', message: '' }; sending = false; reportEpoch += 1; }
export function diagnosticsStatus(): DiagnosticStatus { return { ...lastStatus }; }
const setStatus = (status: DiagnosticStatus['status'], message: string): DiagnosticStatus => { lastStatus = { status, message }; return { ...lastStatus }; };

type NativeCall = (options: Record<string, unknown>) => Promise<unknown>;
function nativeDiagnostics(): NativeCall | null {
  const fn = diagnostics as unknown;
  return typeof fn === 'function' ? (fn as NativeCall) : null;
}

/** Call the native package with a deadline. A missing package, a throw or a hang answers null (native unavailable). */
async function callNative(action: 'read' | 'ack' | 'wipe', ids: string, timeoutMs: number): Promise<Record<string, unknown> | null> {
  const fn = nativeDiagnostics();
  if (!fn) return null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    const call = Promise.resolve().then(() => fn({ action, ids, tick: 0 })).then((v) => (v && typeof v === 'object' && !Array.isArray(v) ? v as Record<string, unknown> : null));
    const timeout = new Promise<null>((resolve) => { timer = setTimeout(() => resolve(null), Math.max(1, timeoutMs)); });
    const out = await Promise.race([call, timeout]);
    return out;
  } catch {
    return null;
  } finally {
    if (timer !== undefined) clearTimeout(timer);
  }
}

function parseJsonArray(v: unknown): unknown[] {
  if (Array.isArray(v)) return v;
  if (typeof v !== 'string' || v === '') return [];
  try { const p = JSON.parse(v); return Array.isArray(p) ? p : []; } catch { return []; }
}

export async function readNativeDiagnostics(timeoutMs = DIAGNOSTIC_NATIVE_TIMEOUT_MS): Promise<NativeSnapshot> {
  const r = await callNative('read', '', timeoutMs);
  if (!r || r.native !== 'ok') return { status: 'unavailable', metrics: [], audio: [], remaining: 0 };
  const metrics: NativeMetric[] = [];
  for (const raw of parseJsonArray(r.metrics).slice(0, NATIVE_METRICS_MAX)) {
    const m = sanitizeNativeMetric(raw);
    if (m) metrics.push(m);
  }
  const audio: NativeAudioEvent[] = [];
  for (const raw of parseJsonArray(r.audio).slice(-NATIVE_AUDIO_MAX)) {
    const a = sanitizeNativeAudio(raw);
    if (a) audio.push(a);
  }
  const remaining = typeof r.remaining === 'number' && Number.isFinite(r.remaining) ? Math.max(0, Math.trunc(r.remaining)) : metrics.length;
  return { status: 'ok', metrics, audio, remaining };
}

/** Clear only the acknowledged MetricKit payload ids (new payloads that arrived meanwhile stay pending). */
export async function ackNativeDiagnostics(ids: string[], timeoutMs = 1000): Promise<boolean> {
  const clean = ids.filter((id) => typeof id === 'string' && /^[A-Za-z0-9_.:+-]{1,96}$/.test(id)).slice(0, NATIVE_METRICS_MAX);
  if (clean.length === 0) return false;
  const r = await callNative('ack', JSON.stringify(clean), timeoutMs);
  return !!r && r.native === 'ok';
}

export async function wipeNativeDiagnostics(timeoutMs = 500): Promise<boolean> {
  const r = await callNative('wipe', '', timeoutMs);
  return !!r && r.native === 'ok';
}

/** UTC stamp for the report file name: YYYYMMDDTHHMMSSZ. Uses the passed clock fact (epoch 0 when none is known). */
export function formatDiagStamp(ms: number): string {
  const n = Number.isFinite(ms) && ms > 0 ? ms : 0;
  try {
    const iso = new Date(n).toISOString();       // conversion of a passed timestamp, not a clock read
    return iso.replace(/[-:]/g, '').replace(/\.\d{3}Z$/, 'Z');
  } catch { return '19700101T000000Z'; }
}

export function diagnosticFilename(atMs: number): string {
  return `autoradio-diag-${formatDiagStamp(atMs)}.json`;
}

export type ReportArgs = { signedIn: boolean; appVersion?: string; platform?: string };
export type ReportOptions = { nativeTimeoutMs?: number; uploadTimeoutMs?: number };

export async function sendDiagnosticReport(args: ReportArgs, storage?: Storage, opts: ReportOptions = {}): Promise<DiagnosticStatus> {
  if (!args.signedIn) return setStatus('signedout', 'Sign in to send a diagnostic report.');
  if (sending) return { ...lastStatus, status: 'busy', message: 'A diagnostic report is already being sent.' };
  sending = true;
  const nativeTimeout = opts.nativeTimeoutMs ?? DIAGNOSTIC_NATIVE_TIMEOUT_MS;
  const uploadTimeout = opts.uploadTimeoutMs ?? DIAGNOSTIC_UPLOAD_TIMEOUT_MS;
  const gen = accountGeneration();
  const repEpoch = reportEpoch;
  const isStale = (): boolean => gen !== accountGeneration() || repEpoch !== reportEpoch;
  const ensureSameAccount = (): void => {
    if (isStale()) throw Object.assign(new Error('signed out while sending'), { name: 'SignedOutError', reason: 'none' });
  };
  const atMs = clock.ms > 0 ? clock.ms : 0;
  const filename = diagnosticFilename(atMs);
  let bodyBytes = 0;
  try {
    bindTelemetryStorage(storage);
    await ensureTelemetryLoaded(storage);
    ensureSameAccount();
    // flush the ring buffer immediately before the send (and clear any pending urgent flag)
    await flushTelemetry(storage, true).catch(() => false);
    ensureSameAccount();
    const native = await readNativeDiagnostics(nativeTimeout);
    ensureSameAccount();
    const events = telemetryEvents();
    const bundle = buildDiagnosticBundle({
      events,
      loopSummary: loopSummary(),
      native: { status: native.status, metrics: native.metrics, audio: native.audio },
      app: { version: args.appVersion, buildNumber: BUILD_INFO.buildNumber, commit: BUILD_INFO.commit, dirty: BUILD_INFO.dirty, committed: BUILD_INFO.committed, platform: args.platform },
      generatedAt: atMs,
    });
    bodyBytes = bundle.bytes;
    ensureSameAccount();
    // 1. make the Reports folder (409: it already exists; the existing Files API contract)
    try {
      await authedJSON(`/api/files/${DIAGNOSTIC_DIR}`, { method: 'POST', timeoutMs: uploadTimeout });
    } catch (e) {
      if (!(e instanceof HTTPError && e.status === 409)) throw e;
    }
    ensureSameAccount();
    // 2. write the JSON bundle to the listener's own computer (raw bytes; PUT /api/files/{path})
    await authedJSON(`/api/files/${DIAGNOSTIC_DIR}/${filename}`, {
      method: 'PUT', body: new TextEncoder().encode(bundle.body), headers: { 'content-type': 'application/json' }, timeoutMs: uploadTimeout,
    });
    ensureSameAccount();
    // 3. only after the HTTP 2xx upload: acknowledge the uploaded native MetricKit payloads
    if (native.metrics.length > 0) await ackNativeDiagnostics(native.metrics.map((m) => m.id), Math.min(1000, nativeTimeout)).catch(() => false);
    if (isStale()) return diagnosticsStatus();
    recordReport('sent', 200, filename, bodyBytes);
    await flushTelemetry(storage, true).catch(() => false);
    if (isStale()) return diagnosticsStatus();
    return setStatus('sent', `Saved to ${DIAGNOSTIC_DIR}/${filename}`);
  } catch (e) {
    if (isStale()) return diagnosticsStatus();
    const httpStatus = typeof (e as { status?: unknown } | null)?.status === 'number' ? (e as { status: number }).status : 0;
    recordReport('failed', httpStatus, filename, bodyBytes);
    await flushTelemetry(storage, true).catch(() => false);
    if (isStale()) return diagnosticsStatus();
    if (isSignedOut(e)) {
      const unread = unreadableWords(e);                  // locked / unknown: say what the shared words say, not "sign in"
      if (unread) return setStatus('error', unread);
      const r = (e as { reason?: unknown }).reason;
      return setStatus('signedout', r === 'none' ? 'Sign in to send a diagnostic report.' : 'Sign in again to send a diagnostic report.');
    }
    if (e instanceof HTTPError) return setStatus('error', `Could not send the diagnostic report (HTTP ${e.status}).`);
    if (/timeout/.test(String((e as Error | null)?.message ?? ''))) return setStatus('error', 'Your computer did not answer in time. Try again.');
    return setStatus('error', 'Could not reach choir.news. Check the connection and try again.');
  } finally {
    if (repEpoch === reportEpoch) sending = false;
  }
}

/** Sign-out: remove the persisted ring buffer, clear memory and status, and clear pending native crash/audio events. */
export async function wipeDiagnostics(storage?: Storage): Promise<void> {
  reportEpoch += 1;
  sending = false;
  lastStatus = { status: 'idle', message: '' };
  try {
    await wipeTelemetry(storage);
  } finally {
    try { await wipeNativeDiagnostics(); } catch { /* absent native */ }
  }
}
