// The deck on Exact Web: the browser's DeckPort, in shared code. Speech goes through mesm-tts (self-hosted Apache-2.0 voices at /mesm-tts/,
// in the listener's chosen voice, voice-choice.ts); podcast episodes and clips go through an HTML audio element. Nothing here is native:
// on iPhone and Android `isWebDeckHost()` is false (no AudioContext) and deck-native.ts keeps the native package deck.
//
// Exact Web hides `window`, `location` and the DOM from app code and exposes the browser's own constructors (AudioContext, Audio) through
// its app global; AudioContext is the one capability probe (the same one createWebAudioOutput and desk-listen use). A host without it is
// not a browser deck host.
//
// Failure list: deck-web.test.ts (W1 to W8).
import { DECK_HELD_MAX, NO_PLACE, type DeckEnd, type DeckEvent, type DeckItem, type DeckOp, type DeckPlace, type DeckPort, type DeckState, type DeckWhy } from './deck.ts';
import { createWebAudioOutput, createWebMesmLoader, MesmTtsPlayer, resetSharedWebAudioForTest, unlockWebAudio as unlockAudioContext, webAudioAudible, type MesmOutcome, type MesmReport } from './mesm-tts.ts';
import { currentVoiceId } from './voice-choice.ts';
import { currentWebSpeed, snapWebSpeed } from './web-speed.ts';

/** What the deck needs of a speech player: MesmTtsPlayer is one, a test passes a fake. */
export type SpeechPlayer = {
  play(text: string, voiceId: string, speed?: number): Promise<MesmOutcome>;
  pause(): void;
  resume(): void;
  stop(): void;
  report(): MesmReport;
  setSpeed?(speed: number): void;
};

/** What the deck needs of an HTML audio element: the browser's Audio is one, a test passes a fake. */
export type WebAudioElement = {
  src: string;
  currentTime: number;
  duration: number;
  playbackRate?: number;
  preservesPitch?: boolean;
  mozPreservesPitch?: boolean;
  webkitPreservesPitch?: boolean;
  ended?: boolean;
  preload?: string;
  play(): Promise<void> | void;
  pause(): void;
  addEventListener?(type: string, listener: () => void): void;
  removeEventListener?(type: string, listener: () => void): void;
};

export type WebDeckDeps = {
  /** A speech player (or one made on first speech). */
  player?: SpeechPlayer;
  createPlayer?: () => SpeechPlayer;
  /** An audio element for `kind === 'audio'`; null means the host has none (the item fails and the deck plays on). */
  createAudio?: (url: string) => WebAudioElement | null;
  /** The listener's chosen voice id, read synchronously when a speech item starts (default currentVoiceId). */
  voice?: () => string;
  /** The listener's playback speed, read when the deck is made (default currentWebSpeed). */
  speed?: () => number;
  /** Milliseconds clock for speech elapsed time (tests pass a fake). */
  now?: () => number;
  /** Whether browser audio may start now (a user gesture unlocked the shared AudioContext). Default: true off a browser host, else the shared context is running. */
  audioReady?: () => boolean;
};

export type WebDeck = DeckPort & {
  /** The state as it is now, synchronously (effectiveDeckState reads this on each radio tick). */
  snapshot(): DeckState;
  /** The playback speed now (0.5..3, default 1). */
  speed(): number;
  /** Change the playback speed now: speech is synthesized again at the new speed, audio sets its element's playbackRate with pitch held, and speech elapsed follows. */
  setSpeed(speed: number): DeckState;
};

/** True only in a browser main thread that can play audio: Exact Web hides `window` from app code, so AudioContext is the capability
 *  probe (the same one createWebAudioOutput uses). Native iOS and Android have none, and neither does Bun under a test. */
export function isWebDeckHost(): boolean {
  try {
    return typeof (globalThis as { AudioContext?: unknown }).AudioContext === 'function';
  } catch { return false; }
}

/** A rough spoken length in seconds (~155 words a minute, at least 2 s), or `given` when the item carries one. */
export function estimateSpeechSeconds(paragraphs: string, given = 0): number {
  if (typeof given === 'number' && Number.isFinite(given) && given > 0) return given;
  const words = paragraphs.split(/\s+/).filter((w) => w !== '').length;
  return Math.max(2, (words * 60) / 155);
}

/** The digest radio-follow.ts checks a place against: length, colon, 32-bit FNV-1a in eight hex digits. Kept here rather than imported from
 *  radio-follow.ts, which imports deck-native.ts (which imports this module). */
function digestOf(text: string): string {
  let h = 0x811c9dc5;
  for (let i = 0; i < text.length; i++) h = Math.imul(h ^ text.charCodeAt(i), 0x01000193);
  return `${text.length}:${(h >>> 0).toString(16).padStart(8, '0')}`;
}

const clamp = (n: number, lo: number, hi: number): number => Math.min(hi, Math.max(lo, n));
const finite = (n: unknown): number => (typeof n === 'number' && Number.isFinite(n) ? n : 0);

/** RFC 3339 without milliseconds, the shape the native journal writes (deck.ts DeckEvent.at). */
function stamp(ms: number): string {
  try {
    const d = new Date(Number.isFinite(ms) && ms > 0 ? ms : 0);
    const iso = d.toISOString();
    return iso.replace(/\.\d{3}Z$/, 'Z');
  } catch { return ''; }
}

function listen(el: WebAudioElement, type: string, fn: () => void): () => void {
  if (typeof el.addEventListener === 'function') {
    el.addEventListener(type, fn);
    return () => { try { el.removeEventListener?.(type, fn); } catch { /* gone */ } };
  }
  const o = el as unknown as Record<string, unknown>;
  const key = 'on' + type;
  const prev = o[key];
  o[key] = fn;
  return () => { if (o[key] === fn) o[key] = typeof prev === 'function' ? prev : null; };
}

/** Plays an element at `speed` with its pitch held: browsers default to this, and the flags say so where a default or an older name differs. */
function applyAudioSpeed(el: WebAudioElement, speed: number): void {
  try { el.preservesPitch = true; } catch { /* not settable */ }
  try { el.mozPreservesPitch = true; } catch { /* not settable */ }
  try { el.webkitPreservesPitch = true; } catch { /* not settable */ }
  try { el.playbackRate = speed; } catch { /* not settable */ }
}

// One HTML audio element for every `audio` item: a browser unlocks it inside the first user gesture; a fresh element per item stayed blocked.
let sharedAudioElement: WebAudioElement | undefined;
const SILENT_WAV = 'data:audio/wav;base64,UklGRiQAAABXQVZFZm10IBAAAAABAAEAgD4AAAB9AAACABAAZGF0YQAAAAA=';

function sharedWebAudioElement(): WebAudioElement | null {
  if (sharedAudioElement) return sharedAudioElement;
  try {
    const Ctor = (globalThis as { Audio?: new () => WebAudioElement }).Audio;
    if (typeof Ctor !== 'function') return null;
    const el = new Ctor();
    el.preload = 'auto';
    sharedAudioElement = el;
    return el;
  } catch { return null; }
}

function unlockSharedAudioElement(): void {
  const el = sharedWebAudioElement();
  if (!el) return;
  try {
    if (!el.src) {
      el.src = SILENT_WAV;
      const p = el.play();
      if (p && typeof (p as Promise<void>).catch === 'function') (p as Promise<void>).catch(() => undefined);
    }
  } catch { /* unlock is best-effort */ }
}

/** Creates/resumes the shared browser AudioContext (and unlocks the shared HTML audio element) synchronously inside a user gesture.
 *  Call it at the very start of a user-initiated play action, before any await. */
export function unlockWebAudio(): boolean {
  const running = unlockAudioContext();
  unlockSharedAudioElement();
  return running;
}

function defaultCreateAudio(url: string): WebAudioElement | null {
  const el = sharedWebAudioElement();
  if (!el) return null;
  try { el.pause(); } catch { /* gone */ }
  try { el.preload = 'auto'; el.src = url; } catch { /* a fake may not keep it */ }
  return el;
}

/** Off a browser host (tests, a phone with the native deck) audio is ready; on a browser host it is ready only once a gesture unlocked the shared context. */
function defaultAudioReady(): boolean {
  return !isWebDeckHost() || webAudioAudible();
}

const gestureTargets = new Set<object>();
function installGestureUnlock(): void {
  const g = globalThis as {
    window?: { addEventListener?: (type: string, listener: () => void, options?: unknown) => void };
    addEventListener?: (type: string, listener: () => void, options?: unknown) => void;
  };
  const win = typeof g.window === 'object' && g.window !== null ? g.window : undefined;
  if (!win && !isWebDeckHost()) return;
  const target = win && typeof win.addEventListener === 'function' ? win : (typeof g.addEventListener === 'function' ? g : undefined);
  if (!target || typeof target.addEventListener !== 'function' || gestureTargets.has(target)) return;
  gestureTargets.add(target);
  const unlock = (): void => { unlockWebAudio(); };
  for (const type of ['pointerdown', 'keydown']) {
    try { target.addEventListener(type, unlock, { capture: true, passive: true }); }
    catch { try { target.addEventListener(type, unlock, true); } catch { /* no gesture listener */ } }
  }
}

function defaultPlayer(): SpeechPlayer {
  return new MesmTtsPlayer({ load: createWebMesmLoader(), open: () => createWebAudioOutput() });
}

const reasonOf = (e: unknown): string => (e instanceof Error ? e.message : typeof e === 'string' ? e : '');

type Current = {
  item: DeckItem;
  kind: 'speech' | 'audio';
  /** Speech: the estimated length in seconds. Audio: the media's length when known (recomputed from the element). */
  duration: number;
  /** Seconds reached at `since` (speech) or the last known position (audio without a readable currentTime). */
  elapsed: number;
  /** The clock (ms) when running began, or null while paused. */
  since: number | null;
  token: number;
  rendered: boolean;
  speech?: SpeechPlayer;
  audio?: WebAudioElement;
  /** Audio: the clip end in media seconds (0: to the media's end). */
  end: number;
  /** Audio: where playback began (media seconds). */
  startAt: number;
  /** Waiting for browser audio to be unlocked (no media started yet, why paused_listener). */
  pending?: boolean;
  cleanup?: () => void;
};

class WebDeckImpl implements WebDeck {
  private why: DeckWhy = 'empty';
  private current: Current | undefined;
  private held: DeckItem[] = [];
  private seq = 0;
  private acked = 0;
  private journal: DeckEvent[] = [];
  private token = 0;
  private silentRun = 0;
  private lastHeard = false;
  private speech: SpeechPlayer | undefined;
  private readonly now: () => number;
  private readonly voice: () => string;
  private readonly createAudio: (url: string) => WebAudioElement | null;
  private readonly audioReady: () => boolean;
  private curSpeed: number;

  constructor(private readonly deps: WebDeckDeps) {
    this.now = deps.now ?? (() => Date.now());
    this.voice = deps.voice ?? currentVoiceId;
    this.createAudio = deps.createAudio ?? defaultCreateAudio;
    this.audioReady = deps.audioReady ?? defaultAudioReady;
    this.curSpeed = snapWebSpeed((deps.speed ?? currentWebSpeed)());
  }

  absent(): boolean { return false; }

  speed(): number { return this.curSpeed; }

  setSpeed(speed: number): DeckState {
    const next = snapWebSpeed(speed);
    if (next === this.curSpeed) return this.snapshot();
    const cur = this.current;
    if (cur && this.why === 'playing' && cur.since !== null && cur.kind === 'speech') {
      cur.elapsed = this.elapsedOf(cur);
      cur.since = this.now();
    }
    this.curSpeed = next;
    if (cur) {
      if (cur.kind === 'audio' && cur.audio) applyAudioSpeed(cur.audio, next);
      if (cur.kind === 'speech') { try { cur.speech?.setSpeed?.(next); } catch { /* gone */ } }
    }
    return this.snapshot();
  }

  private player(): SpeechPlayer {
    if (this.deps.player) return this.deps.player;
    if (!this.speech) this.speech = (this.deps.createPlayer ?? defaultPlayer)();
    return this.speech;
  }

  private emit(type: DeckEvent['type'], cur: Current | undefined, fields: Partial<DeckEvent> = {}): DeckEvent {
    this.seq += 1;
    const event: DeckEvent = {
      seq: this.seq, type, item: cur?.item.id ?? '', at: stamp(this.now()), block: 0, seconds: 0, final: 0,
      rendered: false, end: '', command: '', reason: '', ...fields,
    };
    this.journal.push(event);
    return event;
  }

  private elapsedOf(cur: Current): number {
    if (cur.kind === 'audio' && cur.audio) {
      const t = Number(cur.audio.currentTime);
      if (Number.isFinite(t) && t >= 0) return t;
    }
    const extra = cur.since !== null ? Math.max(0, (this.now() - cur.since) / 1000) * this.curSpeed : 0;
    return cur.elapsed + extra;
  }

  private durationOf(cur: Current): number {
    if (cur.kind === 'speech') return cur.duration;
    if (cur.end > 0) return cur.end;
    const d = cur.audio ? Number(cur.audio.duration) : 0;
    return Number.isFinite(d) && d > 0 ? d : 0;
  }

  private placeOf(cur: Current, elapsed: number): DeckPlace {
    if (cur.kind !== 'speech') return NO_PLACE;
    const text = cur.item.paragraphs;
    return { entry: cur.item.id, digest: digestOf(text), start: 0, length: text.length, seconds: elapsed, total: cur.duration };
  }

  private markSounding(cur: Current): void {
    if (cur.rendered || this.current !== cur || this.why !== 'playing') return;
    cur.rendered = true;
    this.emit('sounding', cur, { block: 0, seconds: clamp(this.elapsedOf(cur), 0, Math.max(0, this.durationOf(cur)) || Number.MAX_SAFE_INTEGER), final: 0, rendered: true });
  }

  private checkAudioEnd(cur: Current): void {
    if (this.current !== cur || cur.kind !== 'audio' || !cur.audio) return;
    const el = cur.audio;
    const t = Number(el.currentTime);
    const dur = this.durationOf(cur);
    if (el.ended === true) { this.endCurrent('finished', { rendered: true, seconds: dur > 0 ? dur : (Number.isFinite(t) ? t : 0) }, true); return; }
    if (cur.end > 0 && Number.isFinite(t) && t >= cur.end) { this.endCurrent('finished', { rendered: true, seconds: cur.end }, true); return; }
    if (dur > 0 && Number.isFinite(t) && t >= dur) this.endCurrent('finished', { rendered: true, seconds: dur }, true);
  }

  /** Hold the item where it is without claiming playing while the browser's audio is suspended. */
  private holdCurrent(cur: Current): void {
    if (cur.pending) { this.why = 'paused_listener'; return; }
    if (this.why === 'playing') {
      cur.elapsed = this.elapsedOf(cur);
      cur.since = null;
      if (cur.kind === 'speech') { try { cur.speech?.pause(); } catch { /* gone */ } }
      else { try { cur.audio?.pause(); } catch { /* gone */ } }
    }
    this.why = 'paused_listener';
  }

  /** Update what the deck observes (sounding, a clip reaching its end) before answering or acting. */
  private refresh(): void {
    const cur = this.current;
    if (!cur) return;
    if (!this.audioReady()) { this.holdCurrent(cur); return; }
    if (cur.kind === 'speech') {
      if (!cur.rendered && this.why === 'playing' && cur.speech?.report().playback === 'playing') this.markSounding(cur);
      return;
    }
    if (this.why === 'playing') this.checkAudioEnd(cur);
  }

  snapshot(): DeckState {
    this.refresh();
    const cur = this.current;
    let seconds = 0, duration = 0, place = NO_PLACE;
    if (cur) {
      duration = Math.max(0, this.durationOf(cur));
      const elapsed = Math.max(0, this.elapsedOf(cur));
      seconds = duration > 0 ? Math.min(elapsed, duration) : elapsed;
      if (cur.kind === 'speech') place = this.placeOf(cur, seconds);
    }
    return {
      why: this.why, item: cur?.item.id ?? '', block: 0, seconds, duration, place,
      held: this.held.map((h) => h.id), seq: this.seq, acked: this.acked,
      journal: this.journal.filter((l) => l.seq > this.acked).map((l) => ({ ...l })),
    };
  }

  private stopMedia(cur: Current): void {
    if (cur.kind === 'speech') {
      try { cur.speech?.stop(); } catch { /* gone */ }
    } else if (cur.audio) {
      try { cur.cleanup?.(); } catch { /* gone */ }
      cur.cleanup = undefined;
      try { cur.audio.pause(); } catch { /* gone */ }
      try { cur.audio.src = ''; } catch { /* gone */ }
    }
    cur.since = null;
  }

  private startItem(item: DeckItem): void {
    const kind: Current['kind'] = item.kind === 'audio' ? 'audio' : 'speech';
    const startAt = kind === 'audio' ? (item.seconds > 0 ? item.seconds : (item.start > 0 ? item.start : 0)) : 0;
    const cur: Current = {
      item, kind,
      duration: kind === 'speech' ? estimateSpeechSeconds(item.paragraphs, item.seconds) : 0,
      elapsed: kind === 'audio' ? startAt : 0,
      since: null,
      token: ++this.token,
      rendered: false,
      end: kind === 'audio' && item.end > 0 ? item.end : 0,
      startAt,
    };
    this.current = cur;
    if (!this.audioReady()) {
      // A browser launch (or a resume from a suspended context) has no unlocked audio yet: wait as paused, never start silently.
      cur.pending = true;
      this.why = 'paused_listener';
      return;
    }
    this.beginCurrent(cur);
  }

  /** Actually start the current item's media (after the audio gate) and journal its start. */
  private beginCurrent(cur: Current): void {
    if (this.current !== cur) return;
    notifyBeforePlay();
    cur.pending = false;
    cur.since = this.now();
    this.why = 'playing';
    this.emit('started', cur, { block: cur.item.block || 0, seconds: cur.kind === 'audio' ? cur.startAt : 0, final: 0, rendered: false });
    if (cur.kind === 'speech') this.startSpeech(cur);
    else this.startAudio(cur);
  }

  private startSpeech(cur: Current): void {
    let player: SpeechPlayer;
    try { player = this.player(); } catch (e) { this.endCurrent('failed', { rendered: false, seconds: 0, reason: reasonOf(e) || 'the voice could not start' }, true); return; }
    cur.speech = player;
    const voice = this.voice();
    let outcome: Promise<MesmOutcome>;
    try { player.setSpeed?.(this.curSpeed); outcome = player.play(cur.item.paragraphs, voice, this.curSpeed); } catch (e) {
      this.endCurrent('failed', { rendered: false, seconds: 0, reason: reasonOf(e) || 'the voice could not start' }, true);
      return;
    }
    const token = cur.token;
    const done = (o: MesmOutcome, why = ''): void => { this.speechOutcome(token, o, why); };
    try {
      const maybe = outcome as unknown as { then?: (yes: (o: MesmOutcome) => void, no: (e: unknown) => void) => unknown } | MesmOutcome | undefined;
      if (maybe && typeof (maybe as { then?: unknown }).then === 'function') {
        (maybe as { then: (yes: (o: MesmOutcome) => void, no: (e: unknown) => void) => unknown }).then((o) => done(o), (e) => done('error', reasonOf(e)));
      } else done(maybe as MesmOutcome);
    } catch (e) { done('error', reasonOf(e)); }
  }

  private speechOutcome(token: number, outcome: MesmOutcome, why = ''): void {
    const cur = this.current;
    if (!cur || cur.token !== token || cur.kind !== 'speech') return;
    if (outcome === 'cancelled') return;
    if (outcome === 'ended') {
      if (!cur.rendered) this.markSounding(cur);
      this.endCurrent('finished', { rendered: true, seconds: this.elapsedOf(cur) }, true);
      return;
    }
    const message = why || cur.speech?.report().message || '';
    this.endCurrent('failed', {
      rendered: cur.rendered,
      seconds: this.elapsedOf(cur),
      reason: message || (outcome === 'unavailable' ? 'the voice is not available here' : 'the voice failed'),
    }, true);
  }

  private startAudio(cur: Current): void {
    let el: WebAudioElement | null = null;
    try { el = this.createAudio(cur.item.url); } catch { el = null; }
    if (!el) {
      this.endCurrent('failed', { rendered: false, seconds: 0, reason: 'the audio could not play' }, true);
      return;
    }
    cur.audio = el;
    try { el.preload = 'auto'; el.src = cur.item.url; } catch { /* a fake may not keep it */ }
    applyAudioSpeed(el, this.curSpeed);
    const token = cur.token;
    const cleanups: (() => void)[] = [];
    const on = (type: string, fn: () => void): void => { cleanups.push(listen(el as WebAudioElement, type, () => {
      const now = this.current;
      if (!now || now.token !== token) return;
      fn();
    })); };
    on('playing', () => { const c = this.current; if (c && c.token === token) this.markSounding(c); });
    on('ended', () => {
      const c = this.current;
      if (!c || c.token !== token) return;
      const t = Number(el?.currentTime);
      this.endCurrent('finished', { rendered: true, seconds: c.end > 0 ? c.end : (Number.isFinite(t) && t > 0 ? t : this.durationOf(c)) }, true);
    });
    on('error', () => {
      const c = this.current;
      if (!c || c.token !== token) return;
      this.endCurrent('failed', { rendered: c.rendered, seconds: this.elapsedOf(c), reason: 'the audio could not play' }, true);
    });
    on('timeupdate', () => { const c = this.current; if (c && c.token === token) this.checkAudioEnd(c); });
    on('loadedmetadata', () => {
      const c = this.current;
      if (!c || c.token !== token) return;
      if (el) applyAudioSpeed(el, this.curSpeed);
      try { if (c.startAt > 0 && el && Number(el.currentTime) === 0) el.currentTime = c.startAt; } catch { /* ignored */ }
    });
    cur.cleanup = () => { for (const f of cleanups) { try { f(); } catch { /* gone */ } } };
    try { if (cur.startAt > 0) el.currentTime = cur.startAt; } catch { /* not seekable yet */ }
    let playing: Promise<void> | void;
    try { playing = el.play(); } catch (e) {
      this.audioFailed(cur, e);
      return;
    }
    if (playing && typeof (playing as Promise<void>).then === 'function') {
      (playing as Promise<void>).then(
        () => { const c = this.current; if (c && c.token === token) this.markSounding(c); },
        (e) => { const c = this.current; if (c && c.token === token) this.audioFailed(c, e); },
      );
    } else {
      this.markSounding(cur);
    }
  }

  /** End the current item (journal line, engine stopped, current cleared), and optionally play on through held items. */
  private endCurrent(end: DeckEnd, o: { rendered?: boolean; seconds?: number; reason?: string }, advance: boolean): void {
    const cur = this.current;
    if (!cur) return;
    const seconds = o.seconds ?? this.elapsedOf(cur);
    const rendered = end === 'finished' ? true : (o.rendered ?? cur.rendered);
    const dur = this.durationOf(cur);
    this.emit('ended', cur, {
      block: 0, seconds: dur > 0 ? Math.min(Math.max(0, seconds), dur) : Math.max(0, seconds), final: 0,
      rendered, end, reason: o.reason ?? '',
    });
    this.stopMedia(cur);
    this.current = undefined;
    this.token += 1;
    this.lastHeard = end === 'finished' && rendered;
    this.silentRun = rendered ? 0 : this.silentRun + 1;
    this.why = 'empty';
    if (advance) this.advance();
  }

  private advance(): void {
    if (this.silentRun >= 2) { this.why = 'stopped'; return; }
    while (this.held.length > 0) {
      const next = this.held.shift() as DeckItem;
      if (next.requiresPreviousHeard && !this.lastHeard) continue;
      this.startItem(next);
      return;
    }
    this.why = 'empty';
  }

  private audioFailed(cur: Current, e?: unknown): void {
    if (this.current !== cur) return;
    // A pause during a pending el.play() rejects it with AbortError; that is the listener's pause, not a failed item.
    if ((e as { name?: unknown } | null)?.name === 'AbortError') return;
    if (this.why !== 'playing') return;
    this.endCurrent('failed', { rendered: cur.rendered, seconds: this.elapsedOf(cur), reason: reasonOf(e) || 'the audio could not play' }, true);
  }

  // ---- DeckPort ----

  state(): Promise<DeckState> { return Promise.resolve(this.snapshot()); }

  play(item: DeckItem): Promise<DeckState> {
    if (this.current) this.endCurrent('replaced', { rendered: this.current.rendered, seconds: this.elapsedOf(this.current) }, false);
    this.silentRun = 0;
    this.startItem(item);
    return Promise.resolve(this.snapshot());
  }

  enqueue(item: DeckItem, at?: number): Promise<DeckState> {
    this.held = this.held.filter((h) => h.id !== item.id);
    if (at !== undefined && at >= 0 && at < this.held.length) this.held.splice(at);
    if (this.held.length < DECK_HELD_MAX) this.held.push(item);
    return Promise.resolve(this.snapshot());
  }

  act(op: DeckOp, value?: number): Promise<DeckState> {
    const v = typeof value === 'number' && Number.isFinite(value) ? value : 0;
    const cur = this.current;
    switch (op) {
      case 'pause': {
        if (cur) {
          this.holdCurrent(cur);
          this.emit('remote', cur, { command: 'pause', seconds: cur.elapsed });
        }
        break;
      }
      case 'resume': {
        if (!cur) {
          if (this.held.length > 0 && this.why !== 'stopped') { this.why = 'empty'; this.advance(); }
          break;
        }
        if (cur.pending) {
          if (!this.audioReady()) { this.why = 'paused_listener'; break; }
          this.beginCurrent(cur);
          this.emit('remote', cur, { command: 'play', seconds: this.elapsedOf(cur) });
          break;
        }
        if (this.why !== 'playing') {
          if (!this.audioReady()) { this.why = 'paused_listener'; break; }
          notifyBeforePlay();
          cur.since = this.now();
          if (cur.kind === 'speech') { try { cur.speech?.resume(); } catch { /* gone */ } }
          else {
            try {
              const p = cur.audio?.play();
              if (p && typeof (p as Promise<void>).then === 'function') (p as Promise<void>).then(
                () => { if (this.current === cur) this.markSounding(cur); },
                (e) => this.audioFailed(cur, e),
              );
            } catch (e) { this.audioFailed(cur, e); }
          }
          this.why = 'playing';
          this.emit('remote', cur, { command: 'play', seconds: this.elapsedOf(cur) });
        }
        break;
      }
      case 'stop': {
        if (cur) this.endCurrent('stopped', { rendered: cur.rendered, seconds: this.elapsedOf(cur) }, false);
        this.held = [];
        this.why = 'stopped';
        break;
      }
      case 'skip': {
        if (cur) this.endCurrent('skipped', { rendered: cur.rendered, seconds: this.elapsedOf(cur) }, false);
        this.advance();
        break;
      }
      case 'seekTo': {
        if (!cur) break;
        const target = Math.max(0, v);
        if (cur.kind === 'audio') {
          const dur = this.durationOf(cur);
          const t = dur > 0 ? Math.min(target, dur) : target;
          try { if (cur.audio) cur.audio.currentTime = t; } catch { /* not seekable */ }
          cur.elapsed = t;
          if (cur.since !== null) cur.since = this.now();
        } else {
          const dur = cur.duration;
          cur.elapsed = dur > 0 ? Math.min(target, dur) : target;
          cur.since = this.why === 'playing' ? this.now() : null;
        }
        break;
      }
      case 'seekBy': {
        if (!cur) break;
        const target = Math.max(0, this.elapsedOf(cur) + v);
        if (cur.kind === 'audio') {
          const dur = this.durationOf(cur);
          const t = dur > 0 ? Math.min(target, dur) : target;
          try { if (cur.audio) cur.audio.currentTime = t; } catch { /* not seekable */ }
          cur.elapsed = t;
          if (cur.since !== null) cur.since = this.now();
        } else {
          const dur = cur.duration;
          cur.elapsed = dur > 0 ? Math.min(target, dur) : target;
          cur.since = this.why === 'playing' ? this.now() : null;
        }
        break;
      }
      case 'trim': {
        const n = Math.max(0, Math.floor(v));
        if (this.held.length > n) this.held.splice(n);
        break;
      }
      case 'clearEnd': {
        if (cur && cur.kind === 'audio') cur.end = 0;
        break;
      }
      default: break;
    }
    return Promise.resolve(this.snapshot());
  }

  ack(seq: number): Promise<DeckState> {
    const n = Math.min(this.seq, Math.floor(Number.isFinite(seq) ? seq : 0));
    if (n > this.acked) {
      this.acked = n;
      this.journal = this.journal.filter((l) => l.seq > this.acked);
    }
    return Promise.resolve(this.snapshot());
  }

  wipe(): Promise<DeckState> {
    this.token += 1;
    if (this.current) this.stopMedia(this.current);
    try { this.speech?.stop(); } catch { /* gone */ }
    this.curSpeed = 1;
    try { this.deps.player?.setSpeed?.(1); } catch { /* gone */ }
    try { this.speech?.setSpeed?.(1); } catch { /* gone */ }
    this.current = undefined;
    this.held = [];
    this.journal = [];
    this.seq = 0;
    this.acked = 0;
    this.why = 'empty';
    this.silentRun = 0;
    this.lastHeard = false;
    return Promise.resolve(this.snapshot());
  }
}

const beforePlayHooks: (() => void)[] = [];
/** Register a callback invoked before browser deck playback starts or resumes (e.g. to stop a voice demo so two voices never overlap). */
export function onWebDeckStart(fn: () => void): void {
  if (!beforePlayHooks.includes(fn)) beforePlayHooks.push(fn);
}
function notifyBeforePlay(): void {
  for (const fn of beforePlayHooks) { try { fn(); } catch { /* ignored */ } }
}

/** A browser deck over the given seams (tests pass a fake player and audio element; the app takes the defaults). */
export function createWebDeck(deps: WebDeckDeps = {}): WebDeck {
  return new WebDeckImpl(deps);
}

let singleton: WebDeck | undefined;
let forTest: WebDeck | undefined;

/** The app's one browser deck. */
export function webDeck(): WebDeck {
  installGestureUnlock();
  if (forTest) return forTest;
  if (!singleton) singleton = createWebDeck();
  return singleton;
}

/** The live browser deck state synchronously (deck-native.ts effectiveDeckState reads this on each radio tick), or undefined off a browser host. */
export function webDeckSnapshot(): DeckState | undefined {
  return isWebDeckHost() ? webDeck().snapshot() : undefined;
}

/** Tests: replace the singleton (and restore with undefined), or drop the real one. */
export function setWebDeckForTest(deck: WebDeck | undefined): void {
  forTest = deck;
  if (deck === undefined) {
    singleton = undefined;
    sharedAudioElement = undefined;
    resetSharedWebAudioForTest();
  }
}
