// The composer's dictation controller and caret splice (design 2026-12-20, 4.4;
// mapped from Scripta liveComposer.ts / useDictation.ts). Shared Exact owns the
// state machine, caret splice and plain error lines; native owns only the
// microphone and speech recogniser through one narrow `voiceDictate` op
// (a voice* name, covered by the native voice list; graceful fallback when the
// host answers nothing). Dictation NEVER sends: the caller decides what to do
// with the returned text. Nothing here reads the wall clock: elapsed time comes
// from the clock fact the caller passes.
import { accountGeneration, nativeLater } from './api.ts';
import { clock } from './clock.ts';
import { MIC_OFF_LINE } from './micask.ts';

/** The words heard so far while dictating live: confirmed text, then the tail that may still change. */
export type LiveTranscript = { confirmed: string; volatile: string };
export function liveTextOf({ confirmed, volatile }: LiveTranscript): string {
  return [confirmed.trim(), volatile.trim()].filter(Boolean).join(' ');
}

/**
 * The composer's text with `inserted` placed between what came before the
 * caret and what follows it, adding a space on a side only where the words
 * would otherwise run together (not before closing punctuation, and not when
 * the person's own text already has the space). Nothing is added for empty
 * `inserted`.
 */
export function spliceDictation(before: string, inserted: string, after: string): string {
  if (!inserted) return before + after;
  const lead = before && !/\s$/.test(before) ? ' ' : '';
  const trail = after && !/^[\s.,;:!?)\]}]/.test(after) ? ' ' : '';
  return before + lead + inserted + trail + after;
}

export type CaretInsert = { text: string; caret: number };

/** Insert `inserted` at the caret (clamped to the text), using the dictation spacing rules. */
export function insertAtCaret(text: string, caret: number, inserted: string): CaretInsert {
  const at = Math.min(Math.max(Math.trunc(Number.isFinite(caret) ? caret : 0), 0), text.length);
  if (!inserted) return { text, caret: at };
  const before = text.slice(0, at);
  const after = text.slice(at);
  const lead = before && !/\s$/.test(before) ? ' ' : '';
  const trail = after && !/^[\s.,;:!?)\]}]/.test(after) ? ' ' : '';
  return { text: before + lead + inserted + trail + after, caret: at + lead.length + inserted.length + trail.length };
}

export type DictationStatus = 'idle' | 'starting' | 'dictating' | 'stopping' | 'error';

export type DictationView = {
  status: string;
  active: boolean;
  confirmed: string;
  volatile: string;
  line: string;
  elapsed: number;
  error: string;
};

export type DictationResult = {
  status: string;
  inserted: boolean;
  text: string;
  caret: number;
  line: string;
  error: string;
};

export type DictationPort = {
  start(): Promise<{ ok: boolean; error?: string }>;
  stop(): Promise<{ ok: boolean; confirmed?: string; volatile?: string; error?: string }>;
  cancel(): Promise<void>;
  poll?(): Promise<{ confirmed?: string; volatile?: string; error?: string }>;
};

export const DICTATION_UNAVAILABLE = 'Dictation is not available on this phone yet.';
export const DICTATION_NO_SPEECH = "I didn't hear anything. Try again.";
export const DICTATION_FAILED = 'Dictation could not start. Try again.';

type Mem = {
  gen: number;
  status: DictationStatus;
  confirmed: string;
  volatile: string;
  startedAt: number;
  error: string;
  token: number;
  startPromise: Promise<void> | null;
  stopPromise: Promise<DictationResult> | null;
};

let mem: Mem | null = null;
const fresh = (gen: number): Mem => ({ gen, status: 'idle', confirmed: '', volatile: '', startedAt: 0, error: '', token: 0, startPromise: null, stopPromise: null });
const cur = (): Mem => {
  const gen = accountGeneration();
  if (!mem || mem.gen !== gen) mem = fresh(gen);
  return mem;
};

const str = (v: unknown): string => (typeof v === 'string' ? v : '');

/** Forget the dictation state (tests, sign-out). */
export function forgetDictation(): void { mem = null; }

function mapDictationError(raw: unknown): string {
  const msg = (raw instanceof Error ? raw.message : typeof raw === 'string' ? raw : '').toLowerCase();
  if (msg.includes('permission') || msg.includes('denied') || msg.includes('refused') || msg.includes('microphone')) return MIC_OFF_LINE;
  if (msg.includes('model')) return 'The voice model is not on this phone yet.';
  if (msg.includes('notsupport') || msg.includes('not supported') || msg.includes('unavailable') || msg.includes('unknown op') || msg.includes('not found')) return DICTATION_UNAVAILABLE;
  if (msg === '') return DICTATION_FAILED;
  return DICTATION_FAILED;
}

function nativePort(): DictationPort | null {
  const later = nativeLater();
  if (!later) return null;
  return {
    async start() {
      try {
        const r = await later({ op: 'voiceDictate', action: 'start' });
        if (r && typeof r === 'object') {
          const o = r as { ok?: unknown; error?: unknown };
          if (o.ok === false || (typeof o.error === 'string' && o.error !== '')) return { ok: false, error: str(o.error) || 'start failed' };
        }
        return { ok: true };
      } catch (e) { return { ok: false, error: e instanceof Error ? e.message : String(e) }; }
    },
    async stop() {
      try {
        const r = await later({ op: 'voiceDictate', action: 'stop' });
        const o = r && typeof r === 'object' ? (r as { ok?: unknown; confirmed?: unknown; volatile?: unknown; error?: unknown }) : {};
        if (o.ok === false || (typeof o.error === 'string' && o.error !== '')) return { ok: false, error: str(o.error) || 'stop failed' };
        return { ok: true, confirmed: str(o.confirmed), volatile: str(o.volatile) };
      } catch (e) { return { ok: false, error: e instanceof Error ? e.message : String(e) }; }
    },
    async cancel() { try { await later({ op: 'voiceDictate', action: 'cancel' }); } catch { /* nothing to cancel */ } },
    async poll() {
      try {
        const r = await later({ op: 'voiceDictate', action: 'poll' });
        const o = r && typeof r === 'object' ? (r as { confirmed?: unknown; volatile?: unknown }) : {};
        return { confirmed: str(o.confirmed), volatile: str(o.volatile) };
      } catch { return {}; }
    },
  };
}

/** The current dictation view, using the passed clock fact for elapsed seconds (never a wall clock). */
export function dictationView(nowMs: number = clock.ms): DictationView {
  const m = mem && mem.gen === accountGeneration() ? mem : fresh(accountGeneration());
  const active = m.status === 'starting' || m.status === 'dictating' || m.status === 'stopping';
  const partial = liveTextOf({ confirmed: m.confirmed, volatile: m.volatile });
  const line = m.status === 'error' ? m.error : (active ? (partial || (m.status === 'starting' ? 'Starting…' : (m.status === 'stopping' ? 'Finishing…' : 'Listening…'))) : '');
  const elapsed = active && m.startedAt > 0 ? Math.max(0, Math.floor((nowMs - m.startedAt) / 1000)) : 0;
  return { status: m.status, active, confirmed: m.confirmed, volatile: m.volatile, line, elapsed, error: m.error };
}

function resultOf(m: Mem, inserted: boolean, text: string, caret: number): DictationResult {
  const v = dictationView();
  return { status: m.status, inserted, text, caret, line: inserted ? '' : v.line, error: m.error };
}

function resetCapture(m: Mem): void {
  m.confirmed = '';
  m.volatile = '';
  m.startedAt = 0;
  m.error = '';
  m.startPromise = null;
  m.stopPromise = null;
}

async function stopNow(m: Mem, text: string, caret: number, port: DictationPort | null, token: number): Promise<DictationResult> {
  m.status = 'stopping';
  if (!port) { m.status = 'error'; m.error = DICTATION_UNAVAILABLE; return resultOf(m, false, text, caret); }
  let r: { ok: boolean; confirmed?: string; volatile?: string; error?: string };
  try { r = await port.stop(); } catch (e) { r = { ok: false, error: e instanceof Error ? e.message : String(e) }; }
  if (m.token !== token) return { status: m.status, inserted: false, text, caret, line: dictationView().line, error: m.error };
  if (!r.ok) {
    m.status = 'error';
    m.error = mapDictationError(r.error);
    resetCapture(m);
    return resultOf(m, false, text, caret);
  }
  const finalText = liveTextOf({ confirmed: r.confirmed ?? m.confirmed, volatile: r.volatile ?? '' });
  m.status = 'idle';
  resetCapture(m);
  if (finalText === '') {
    m.status = 'idle';
    m.error = '';
    const out = resultOf(m, false, text, caret);
    out.line = DICTATION_NO_SPEECH;
    out.error = DICTATION_NO_SPEECH;
    return out;
  }
  const next = insertAtCaret(text, caret, finalText);
  return { status: 'idle', inserted: true, text: next.text, caret: next.caret, line: '', error: '' };
}

/**
 * One dictation press: start, stop or cancel. Starting and stopping are
 * single-flight; a second press stops once and returns the final transcript
 * once. `port` is injected by tests; undefined uses the native `voiceDictate`
 * adapter (null when the host has no native module, which maps to a plain
 * unavailable line and keeps the draft).
 */
export async function dictationAct(op: string, text: string, caret: number, port?: DictationPort | null, nowMs: number = clock.ms): Promise<DictationResult> {
  const m = cur();
  const p = port === undefined ? nativePort() : port;
  if (op === 'start') {
    if (m.status === 'starting' || m.status === 'dictating' || m.status === 'stopping') return resultOf(m, false, text, caret);
    m.token += 1;
    const token = m.token;
    resetCapture(m);
    m.status = 'starting';
    m.startedAt = nowMs;
    if (!p) {
      m.status = 'error';
      m.error = DICTATION_UNAVAILABLE;
      return resultOf(m, false, text, caret);
    }
    const sp = (async () => {
      let r: { ok: boolean; error?: string };
      try { r = await p.start(); } catch (e) { r = { ok: false, error: e instanceof Error ? e.message : String(e) }; }
      if (m.token !== token) return;
      if (!r.ok) {
        m.status = 'error';
        m.error = mapDictationError(r.error);
        m.startPromise = null;
        return;
      }
      if (m.status === 'starting' || m.status === 'stopping') m.status = 'dictating';
      m.startPromise = null;
    })();
    m.startPromise = sp;
    await sp;
    return resultOf(m, false, text, caret);
  }
  if (op === 'stop') {
    if (m.stopPromise) return resultOf(m, false, text, caret);
    const token = m.token;
    if (m.status === 'starting' && m.startPromise) {
      const wait = m.startPromise;
      const sp = (async () => {
        await wait;
        if (m.token !== token) return { status: m.status, inserted: false, text, caret, line: dictationView().line, error: m.error };
        if (m.status === 'dictating') return stopNow(m, text, caret, p, token);
        return resultOf(m, false, text, caret);
      })();
      m.stopPromise = sp;
      const out = await sp;
      if (m.stopPromise === sp) m.stopPromise = null;
      return out;
    }
    if (m.status !== 'dictating') return resultOf(m, false, text, caret);
    const sp = stopNow(m, text, caret, p, token);
    m.stopPromise = sp;
    const out = await sp;
    if (m.stopPromise === sp) m.stopPromise = null;
    return out;
  }
  if (op === 'cancel') {
    m.token += 1;
    m.status = 'idle';
    resetCapture(m);
    try { await p?.cancel(); } catch { /* nothing to cancel */ }
    return resultOf(m, false, text, caret);
  }
  return resultOf(m, false, text, caret);
}

/** Ask the port for partial words while a capture is open, then answer the view (contract tick). */
export async function dictationSnapshot(nowMs: number = clock.ms, port?: DictationPort | null): Promise<DictationView> {
  const m = cur();
  const active = m.status === 'starting' || m.status === 'dictating' || m.status === 'stopping';
  if (active && (m.status === 'dictating' || m.status === 'stopping')) {
    const p = port === undefined ? nativePort() : port;
    if (p?.poll) {
      const token = m.token;
      try {
        const r = await p.poll();
        if (m.token === token && m.status === 'dictating') {
          if (typeof r.confirmed === 'string') m.confirmed = r.confirmed;
          if (typeof r.volatile === 'string') m.volatile = r.volatile;
        }
      } catch { /* keep the last partial */ }
    }
  }
  return dictationView(nowMs);
}

/** Sign-out: discard any capture and tell the port to cancel. Never throws. */
export async function wipeDictation(port?: DictationPort | null): Promise<void> {
  const p = port === undefined ? nativePort() : port;
  if (mem) {
    mem.token += 1;
    resetCapture(mem);
  }
  mem = null;
  try { await p?.cancel(); } catch { /* native resets at its own wipe */ }
}
