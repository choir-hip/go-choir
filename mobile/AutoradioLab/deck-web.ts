// The deck on Exact Web: the browser's DeckPort, in shared code. Speech goes through mesm-tts (self-hosted Apache-2.0 voices at /mesm-tts/,
// rotating naturally across segments by default, or in the listener's explicitly pinned voice from voice-choice.ts); podcast episodes and clips
// go through an HTML audio element. Nothing here is native: on iPhone and Android `isWebDeckHost()` is false (no AudioContext) and
// deck-native.ts keeps the native package deck.
//
// Exact Web hides `window`, `location` and the DOM from app code and exposes the browser's own constructors (AudioContext, Audio) through
// its app global; AudioContext is the one capability probe (the same one createWebAudioOutput and desk-listen use). A host without it is
// not a browser deck host.
//
// "playing" is a claim about sound: speech is "starting" until a non-silent sample has begun to play by the context's own clock, and again when that clock stops moving;
// its position is the share of the words whose audio has played, never the wall clock. A voice that gets no sound out fails with a reason, judged at each read of the state
// (Exact Web refuses timers). What a page cannot know, a volume at zero or a muted tab, it does not claim to.
// Failure list: deck-web.test.ts (W1 to W8, W10), deck-web-audible.test.ts (A1 to A12).
import { DECK_HELD_MAX, NO_PLACE, deckRunning, type DeckEnd, type DeckEvent, type DeckItem, type DeckOp, type DeckPlace, type DeckPort, type DeckState, type DeckWhy } from './deck.ts';
import { createWebAudioOutput, createWebMesmLoader, MesmTtsPlayer, prefetchMesmVoice, resetSharedWebAudioForTest, unlockWebAudio as unlockAudioContext, webAudioAudible, type MesmOutcome, type MesmProgress, type MesmReport } from './mesm-tts.ts';
import { DEFAULT_VOICE_ID, VOICES, currentVoicePreference, isDataSaverConnection, pickSegmentVoice, resolveVoice, webHostSlow } from './voice-choice.ts';
import { recordVoiceSegment, resetVoiceRotation } from './telemetry.ts';
import { currentWebSpeed, snapWebSpeed } from './web-speed.ts';
import { isRelocatableClip, parsePodcastClip, type ClipFingerprintRecord, type PodcastClip } from './clip-fingerprint.ts';
import { createClipLocator, type ClipLocation, type ClipLocating, type LocatedClip } from './clip-locator.ts';

/** What the deck needs of a speech player: MesmTtsPlayer is one, a test passes a fake. */
export type SpeechPlayer = {
  /** `now` is the deck's millisecond clock, passed so a real player can stamp first-sound onset in the same time base. */
  play(text: string, voiceId: string, speed?: number, now?: () => number): Promise<MesmOutcome>;
  pause(): void;
  resume(): void;
  stop(): void;
  report(): MesmReport;
  progress(): MesmProgress;
  /** The voice's load missed its deadline: kept once, dropped the second time. */
  loadWasLate?(): void;
  /** Abort an in-flight voice load superseded by skip/replace/stop/wipe (a loaded voice is kept). */
  cancelLoad?(): void;
  setSpeed?(speed: number): void;
  /** The deck-clock timestamp when the current/last play first produced sound, when the player can tell. */
  firstSoundAt?(): number | undefined;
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
  /** A fixed voice override for unit tests; when present no rotation happens. Absent: natural rotation or the listener's pin. */
  voice?: () => string;
  /** The listener's voice preference: 'auto' (natural rotation) or one pinned voice id (default currentVoicePreference). */
  preference?: () => string;
  /** Use the four-voice compact cast on low-memory / slow devices (default: choirWeb.slow() === true). */
  compact?: () => boolean;
  /** Data-saver / 2G budget: single Heart voice, no multi-voice downloads or prefetch (default isDataSaverConnection). */
  dataSaver?: () => boolean;
  /** Warm the next held speech voice's files (best-effort; tests pass a spy). Default prefetchMesmVoice. */
  prefetch?: (voiceId: string) => unknown;
  /** The listener's playback speed, read when the deck is made (default currentWebSpeed). */
  speed?: () => number;
  /** Milliseconds clock for the journal and for how long no sound has come (tests pass a fake). */
  now?: () => number;
  /** Whether browser audio may start now (a user gesture unlocked the shared AudioContext). Default: true off a browser host, else the shared context is running. */
  audioReady?: () => boolean;
  /** Locator for podcast clips (default: the shared browser locator over ranged fetch and Web Audio decode). */
  locator?: ClipLocating;
  /** Object URL maker for a located clip's bytes (default URL.createObjectURL(Blob)); tests pass a map. */
  objectURL?: (bytes: Uint8Array, mime: string) => { url: string; revoke: () => void };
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

/** Sound that has not advanced for this long is not playing (a gap between sentences is shorter). */
const STALL_MS = 1500;
/** An item that has made no new sound for this long, while meant to play, has failed. */
const NO_SOUND_MS = 60_000;
/** The most one read adds to that wait: a page that was asleep is not judged on the time it slept. */
const MAX_STEP_MS = 2000;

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
/** Eight silent samples. It must hold some: WebKit cannot decode a WAV whose data is empty. */
export const SILENT_WAV = 'data:audio/wav;base64,UklGRjQAAABXQVZFZm10IBAAAAABAAEAgD4AAAB9AAACABAAZGF0YRAAAAAAAAAAAAAAAAAAAAAAAAAA';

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

/** The most item ids whose assigned voice is remembered per session. */
const ITEM_VOICE_MAX = 256;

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
  // Opening the audio output holds the page still (60 ms on a fast Mac, 370 ms at a sixth of its speed), and the first press is mostly not for sound. In
  // Chromium it is opened when the page is next idle: there one press allows sound for the whole visit, and a press that plays something still opens it
  // itself, at once. Every other browser opens it inside the press, as Safari demands. The page does the waiting (app.json, `choirWeb.idle`), for Exact
  // gives a data module a `requestIdleCallback` that throws; whatever goes wrong there, the output is opened here.
  let waiting = false;
  const unlock = (): void => {
    if (waiting) return;
    let opened = false;
    waiting = true;
    try {
      const waits = (globalThis as { choirWeb?: { idle?: (fn: () => void) => boolean } }).choirWeb?.idle?.(() => { opened = true; waiting = false; unlockWebAudio(); });
      if (waits !== true) waiting = false;
    } catch { waiting = false; }
    if (!waiting && !opened) unlockWebAudio();
  };
  for (const type of ['pointerdown', 'keydown']) {
    try { target.addEventListener(type, unlock, { capture: true, passive: true }); }
    catch { try { target.addEventListener(type, unlock, true); } catch { /* no gesture listener */ } }
  }
}

function defaultPlayer(): SpeechPlayer {
  return new MesmTtsPlayer({ load: createWebMesmLoader(), open: () => createWebAudioOutput() });
}

function defaultObjectURL(bytes: Uint8Array, mime: string): { url: string; revoke: () => void } {
  const U = typeof URL !== 'undefined' ? URL : undefined;
  if (!U || typeof U.createObjectURL !== 'function' || typeof Blob !== 'function') throw new Error('object URLs are unavailable');
  const url = U.createObjectURL(new Blob([bytes.slice().buffer], { type: mime }));
  return { url, revoke: () => { try { U.revokeObjectURL(url); } catch { /* gone */ } } };
}

const reasonOf = (e: unknown): string => (e instanceof Error ? e.message : typeof e === 'string' ? e : '');

type Prefetch = { owner: string; clip: PodcastClip; controller: AbortController; promise: Promise<ClipLocation> };

type Current = {
  item: DeckItem;
  kind: 'speech' | 'audio';
  /** Speech: samples heard when last read, when that last rose, when last read, and how long it has not risen. */
  seen: number;
  movedAt: number;
  checkedAt: number;
  waited: number;
  /** Speech: the estimated length in seconds. Audio: the media's length when known (recomputed from the element). */
  duration: number;
  /** Speech: the seconds heard. Audio: the position at `since`, or the last known one when currentTime cannot be read. */
  elapsed: number;
  /** Audio: the clock (ms) when running began, or null while paused. */
  since: number | null;
  token: number;
  rendered: boolean;
  speech?: SpeechPlayer;
  audio?: WebAudioElement;
  /** Audio: the clip end in media seconds (0: to the media's end). */
  end: number;
  /** Audio: where playback began (media seconds). */
  startAt: number;
  /** A podcast clip located by fingerprint (cut bytes, never the raw episode timestamps). */
  clip?: {
    clip: PodcastClip;
    record: ClipFingerprintRecord;
    phase: 'locating' | 'clip';
    located?: LocatedClip;
    kept: boolean;
  };
  /** Revokes the located clip's object URL when the media ends, is skipped or is wiped. */
  revokeURL?: () => void;
  /** Fingerprint episode length: position and duration on a located clip are episode-time, as on iOS. */
  episodeDuration?: number;
  /** A seek asked while the clip was still locating (episode seconds). */
  pendingSeek?: number;
  awaitingEpisodeMetadata?: boolean;
  /** The seconds to report if the Keep-listening handoff cannot start the full episode. */
  continuedClipStart?: number;
  continuationSeconds?: number;
  /** Waiting for browser audio to be unlocked (no media started yet, why paused_listener). */
  pending?: boolean;
  cleanup?: () => void;
  /** Speech: the chosen voice for this segment, whether it was auto-chosen (eligible for fallback), whether it rotated from the previous one, whether it came from a listener pin, tried voices, when startSpeech began (ms), and whether it was recorded. */
  voiceId?: string;
  voiceAuto?: boolean;
  voiceRotated?: boolean;
  voicePinned?: boolean;
  voiceTried?: Set<string>;
  /** Non-Heart voices that failed before sound on this item; promoted to session unavailableVoices only once a fallback proves the item speakable. */
  voiceFailedCandidates?: string[];
  /** True when a fallback voice was parked while paused and must start on explicit resume, never while paused. */
  voiceRetryOnResume?: boolean;
  voiceStartedAt?: number;
  voiceRecorded?: boolean;
  voiceOnsetAt?: number;
  voiceSwitchMs?: number;
  /** Speech: intervals paused before the first sound, excluded from the voice switch measurement. */
  voicePauses?: { start: number; end?: number }[];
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
  private readonly explicitVoice: (() => string) | undefined;
  private readonly preference: () => string;
  private readonly compact: () => boolean;
  private readonly dataSaver: () => boolean;
  private readonly prefetch: (voiceId: string) => unknown;
  private readonly createAudio: (url: string) => WebAudioElement | null;
  private readonly audioReady: () => boolean;
  private readonly locator: ClipLocating;
  private readonly objectURL: (bytes: Uint8Array, mime: string) => { url: string; revoke: () => void };
  /** Deduplicated in-flight clip locations by queue entry, prefetched while the preceding item plays. */
  private prefetches = new Map<string, Prefetch>();
  private curSpeed: number;
  /** Natural rotation state: the last voice used and the next cast index (both reset on wipe). */
  private lastSpokenVoice = '';
  private castIndex = 0;
  /** Session rotation memory and availability: bounded itemId -> voice assignment, failed voices, last good voice, loaded/prefetched voices. */
  private itemVoices = new Map<string, string>();
  private unavailableVoices = new Set<string>();
  private lastGoodVoice = '';
  private loadedVoices = new Set<string>();
  private prefetchedVoices = new Set<string>();
  private prefetchInflight = new Set<string>();
  private wipeGen = 0;

  constructor(private readonly deps: WebDeckDeps) {
    this.now = deps.now ?? (() => Date.now());
    this.explicitVoice = deps.voice;
    this.preference = deps.preference ?? currentVoicePreference;
    this.compact = deps.compact ?? webHostSlow;
    this.dataSaver = deps.dataSaver ?? isDataSaverConnection;
    this.prefetch = deps.prefetch ?? ((id) => prefetchMesmVoice(id));
    this.createAudio = deps.createAudio ?? defaultCreateAudio;
    this.audioReady = deps.audioReady ?? defaultAudioReady;
    this.locator = deps.locator ?? createClipLocator();
    this.objectURL = deps.objectURL ?? defaultObjectURL;
    this.curSpeed = snapWebSpeed((deps.speed ?? currentWebSpeed)());
  }

  absent(): boolean { return false; }
  readonly saysWhy = true;

  speed(): number { return this.curSpeed; }

  setSpeed(speed: number): DeckState {
    const next = snapWebSpeed(speed);
    if (next === this.curSpeed) return this.snapshot();
    const cur = this.current;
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

  private heardOf(cur: Current): boolean {
    return cur.rendered || (cur.speech?.progress().heard ?? false);
  }

  private elapsedOf(cur: Current): number {
    if (cur.kind === 'speech') {
      if (cur.speech) cur.elapsed = Math.max(cur.elapsed, cur.speech.progress().at * cur.duration);
      return cur.elapsed;
    }
    if (cur.awaitingEpisodeMetadata) return cur.pendingSeek ?? cur.elapsed;
    if (cur.clip?.phase === 'locating') return cur.elapsed;
    if (cur.clip?.phase === 'clip') {
      if (cur.audio) {
        const local = Number(cur.audio.currentTime);
        if (Number.isFinite(local) && local >= 0) return cur.clip.record.start + local;
      }
      const extra = cur.since !== null ? Math.max(0, (this.now() - cur.since) / 1000) * this.curSpeed : 0;
      return cur.elapsed + extra;
    }
    if (cur.audio) {
      const t = Number(cur.audio.currentTime);
      if (Number.isFinite(t) && t >= 0) return t;
    }
    const extra = cur.since !== null ? Math.max(0, (this.now() - cur.since) / 1000) * this.curSpeed : 0;
    return cur.elapsed + extra;
  }

  private durationOf(cur: Current): number {
    if (cur.kind === 'speech') return cur.duration;
    if (cur.episodeDuration !== undefined && cur.episodeDuration > 0) return cur.episodeDuration;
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
    if (this.current !== cur || !deckRunning(this.why)) return;
    this.why = 'playing';
    if (cur.rendered) return;
    cur.rendered = true;
    if (cur.kind === 'speech') this.stampVoiceOnset(cur);
    this.emit('sounding', cur, { block: 0, seconds: clamp(this.elapsedOf(cur), 0, Math.max(0, this.durationOf(cur)) || Number.MAX_SAFE_INTEGER), final: 0, rendered: true });
  }

  /** Stamp the segment's voice, rotation flag and switch time at real first sound onset, excluding paused time before sound. */
  private stampVoiceOnset(cur: Current): void {
    if (cur.voiceRecorded || !cur.voiceId) return;
    const started = cur.voiceStartedAt ?? this.now();
    const playerOnset = cur.speech?.firstSoundAt?.();
    const onset = cur.voiceOnsetAt ?? (typeof playerOnset === 'number' && Number.isFinite(playerOnset) ? playerOnset : this.now());
    cur.voiceOnsetAt = onset;
    let paused = 0;
    for (const span of cur.voicePauses ?? []) {
      const a = Math.max(started, span.start);
      const b = Math.min(onset, span.end ?? onset);
      if (b > a) paused += b - a;
    }
    const switchMs = Math.max(0, Math.round(onset - started - paused));
    cur.voiceSwitchMs = switchMs;
    for (const bad of cur.voiceFailedCandidates ?? []) {
      if (bad && bad !== DEFAULT_VOICE_ID && bad !== cur.voiceId) this.unavailableVoices.add(bad);
    }
    cur.voiceFailedCandidates = undefined;
    this.lastGoodVoice = cur.voiceId;
    this.loadedVoices.add(cur.voiceId);
    cur.voiceRecorded = true;
    try { recordVoiceSegment({ voiceId: cur.voiceId, segment: cur.item.segment, rotated: cur.voiceRotated === true, pinned: cur.voicePinned === true, switchMs }); } catch { /* measurement never breaks playback */ }
  }

  private openVoicePause(cur: Current): void {
    if (cur.kind !== 'speech' || cur.rendered) return;
    const spans = (cur.voicePauses ??= []);
    if (spans.some((s) => s.end === undefined)) return;
    spans.push({ start: this.now() });
  }

  private closeVoicePause(cur: Current): void {
    if (cur.kind !== 'speech' || cur.rendered) return;
    const open = cur.voicePauses?.find((s) => s.end === undefined);
    if (open) open.end = this.now();
  }

  private rememberItemVoice(id: string, voiceId: string): void {
    if (!id) return;
    if (this.itemVoices.has(id)) this.itemVoices.delete(id);
    this.itemVoices.set(id, voiceId);
    while (this.itemVoices.size > ITEM_VOICE_MAX) {
      const first = this.itemVoices.keys().next().value;
      if (first === undefined) break;
      this.itemVoices.delete(first);
    }
  }

  private warmVoice(voiceId: string): void {
    if (!voiceId || this.unavailableVoices.has(voiceId)) return;
    if (this.loadedVoices.has(voiceId) || this.prefetchedVoices.has(voiceId) || this.prefetchInflight.has(voiceId)) return;
    try {
      const gen = this.wipeGen;
      const p = this.prefetch(voiceId);
      if (p && typeof (p as Promise<unknown>).then === 'function') {
        this.prefetchInflight.add(voiceId);
        (p as Promise<unknown>).then((ok) => {
          if (gen === this.wipeGen && ok !== false) this.prefetchedVoices.add(voiceId);
        }, () => undefined).finally(() => { if (gen === this.wipeGen) this.prefetchInflight.delete(voiceId); });
      } else {
        this.prefetchedVoices.add(voiceId);
      }
    } catch { /* prefetch is best-effort */ }
  }

  private checkAudioEnd(cur: Current): void {
    if (this.current !== cur || cur.kind !== 'audio' || !cur.audio) return;
    const el = cur.audio;
    const t = Number(el.currentTime);
    if (cur.clip?.phase === 'clip') {
      const loc = cur.clip.located;
      if (el.ended === true || (loc && Number.isFinite(t) && t >= loc.seconds - 0.05)) this.finishClipEnd(cur);
      return;
    }
    const dur = this.durationOf(cur);
    if (el.ended === true) { this.endCurrent('finished', { rendered: true, seconds: dur > 0 ? dur : (Number.isFinite(t) ? t : 0) }, true); return; }
    if (cur.end > 0 && Number.isFinite(t) && t >= cur.end) { this.endCurrent('finished', { rendered: true, seconds: cur.end }, true); return; }
    if (dur > 0 && Number.isFinite(t) && t >= dur) this.endCurrent('finished', { rendered: true, seconds: dur }, true);
  }

  /** Hold the item where it is without claiming playing while the browser's audio is suspended. */
  private holdCurrent(cur: Current): void {
    if (cur.pending) { this.why = 'paused_listener'; return; }
    if (deckRunning(this.why)) {
      cur.elapsed = this.elapsedOf(cur);
      cur.since = null;
      if (cur.kind === 'speech') { try { cur.speech?.pause(); } catch { /* gone */ } this.openVoicePause(cur); }
      else { try { cur.audio?.pause(); } catch { /* gone */ } }
    }
    this.why = 'paused_listener';
  }

  /** Update what the deck observes (sounding, a clip reaching its end) before answering or acting. */
  private refresh(): void {
    const cur = this.current;
    if (!cur) return;
    if (!this.audioReady()) { this.holdCurrent(cur); return; }
    if (cur.kind === 'speech') { this.listenToSpeech(cur); return; }
    if (deckRunning(this.why)) this.checkAudioEnd(cur);
  }

  /** Whether sound is coming out of this speech item now: it has been heard and the heard samples are still rising. */
  private listenToSpeech(cur: Current): void {
    const player = cur.speech;
    if (!player || !deckRunning(this.why)) return;
    const now = this.now(), p = player.progress();
    if (p.samples > cur.seen) { cur.seen = p.samples; cur.movedAt = now; cur.waited = 0; }
    else cur.waited += clamp(now - cur.checkedAt, 0, MAX_STEP_MS);
    cur.checkedAt = now;
    if (p.heard && now - cur.movedAt < STALL_MS) { this.markSounding(cur); return; }
    this.why = 'starting';
    if (cur.waited < NO_SOUND_MS) return;
    const loading = player.report().playback === 'loading';
    if (loading) player.loadWasLate?.();
    if (!p.heard && this.recoverAutoVoice(cur)) return;
    const reason = loading ? 'The voice did not arrive in time.' : p.heard ? 'The sound stopped and did not come back.' : 'No sound came out of the browser.';
    this.endCurrent('failed', { rendered: p.heard, reason }, true);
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
    if (cur.revokeURL) { try { cur.revokeURL(); } catch { /* gone */ } cur.revokeURL = undefined; }
    if (cur.clip?.phase === 'locating') this.dropPrefetch(cur.item.id);
    cur.since = null;
  }

  private startItem(item: DeckItem): void {
    const kind: Current['kind'] = item.kind === 'audio' ? 'audio' : 'speech';
    const startAt = kind === 'audio' ? (item.seconds > 0 ? item.seconds : (item.start > 0 ? item.start : 0)) : 0;
    const cur: Current = {
      item, kind,
      seen: 0, movedAt: -Infinity, checkedAt: 0, waited: 0,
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
    cur.checkedAt = cur.since;
    this.why = 'starting';
    this.emit('started', cur, { block: cur.item.block || 0, seconds: cur.kind === 'audio' ? cur.startAt : 0, final: 0, rendered: false });
    if (cur.kind === 'speech') this.startSpeech(cur);
    else this.startAudio(cur);
  }

  private startSpeech(cur: Current): void {
    cur.voiceStartedAt = this.now();
    let player: SpeechPlayer;
    try { player = this.player(); } catch (e) { this.endCurrent('failed', { rendered: false, seconds: 0, reason: reasonOf(e) || 'the voice could not start' }, true); return; }
    cur.speech = player;
    const picked = this.chooseVoiceForItem(cur.item);
    cur.voiceId = picked.voice;
    cur.voiceAuto = picked.auto;
    cur.voiceRotated = picked.rotated;
    cur.voicePinned = picked.pinned;
    cur.voiceTried = new Set([picked.voice]);
    if (picked.nextIndex !== undefined) this.castIndex = picked.nextIndex;
    this.lastSpokenVoice = picked.voice;
    this.prefetchNextHeld();
    this.beginSpeechAttempt(cur, picked.voice);
  }

  /** Choose the voice for a starting item: fixed test voice, explicit accessibility pin, data-saver Heart, stable item assignment, then rotation. */
  private chooseVoiceForItem(item: DeckItem): { voice: string; auto: boolean; rotated: boolean; pinned: boolean; nextIndex?: number } {
    if (this.explicitVoice) return { voice: resolveVoice(this.explicitVoice()).id, auto: false, rotated: false, pinned: false };
    const preference = this.preference();
    const pin = VOICES.find((v) => v.id === preference);
    if (pin) return { voice: pin.id, auto: false, rotated: false, pinned: true };
    if (this.dataSaver()) return { voice: DEFAULT_VOICE_ID, auto: false, rotated: false, pinned: false };
    const mapped = item.id ? this.itemVoices.get(item.id) : undefined;
    if (mapped && !this.unavailableVoices.has(mapped) && VOICES.some((v) => v.id === mapped)) {
      return { voice: mapped, auto: true, rotated: false, pinned: false };
    }
    const picked = pickSegmentVoice({
      itemId: item.id, segment: item.segment, preference, lastVoiceId: this.lastSpokenVoice,
      castIndex: this.castIndex, compact: this.compact(), exclude: this.unavailableVoices,
    });
    if (item.id) this.rememberItemVoice(item.id, picked.voice.id);
    return { voice: picked.voice.id, auto: true, rotated: picked.rotated, pinned: false, nextIndex: picked.nextIndex };
  }

  /** The voice auto rotation would assign to `item` next, without mutating rotation state; undefined when pinned/data-saver/fixed. */
  private predictAutoVoice(item: DeckItem): string | undefined {
    if (this.explicitVoice || this.dataSaver()) return undefined;
    const preference = this.preference();
    if (VOICES.some((v) => v.id === preference)) return undefined;
    const mapped = item.id ? this.itemVoices.get(item.id) : undefined;
    if (mapped && !this.unavailableVoices.has(mapped) && VOICES.some((v) => v.id === mapped)) return mapped;
    return pickSegmentVoice({
      itemId: item.id, segment: item.segment, preference, lastVoiceId: this.lastSpokenVoice,
      castIndex: this.castIndex, compact: this.compact(), exclude: this.unavailableVoices,
    }).voice.id;
  }

  /** Warm the next held speech item's rotated voice when it differs from the current voice (no speculative fetch on data-saver). */
  private prefetchNextHeld(): void {
    if (this.explicitVoice || this.dataSaver()) return;
    const preference = this.preference();
    if (VOICES.some((v) => v.id === preference)) return;
    const nextSpeech = this.held.find((h) => h.kind !== 'audio');
    if (!nextSpeech) return;
    const nextVoice = this.predictAutoVoice(nextSpeech);
    if (!nextVoice) return;
    const currentVoice = this.current?.kind === 'speech' && this.current.voiceId ? this.current.voiceId : this.lastSpokenVoice;
    if (nextVoice !== currentVoice) this.warmVoice(nextVoice);
  }

  private beginSpeechAttempt(cur: Current, voice: string): void {
    const player = cur.speech;
    if (!player) { this.endCurrent('failed', { rendered: false, seconds: 0, reason: 'the voice could not start' }, true); return; }
    let outcome: Promise<MesmOutcome>;
    try {
      player.setSpeed?.(this.curSpeed);
      outcome = player.play(cur.item.paragraphs, voice, this.curSpeed, this.now);
    } catch (e) { this.speechOutcome(cur.token, 'error', reasonOf(e)); return; }
    const token = cur.token;
    const done = (o: MesmOutcome, why = ''): void => { this.speechOutcome(token, o, why); };
    try {
      const maybe = outcome as unknown as { then?: (yes: (o: MesmOutcome) => void, no: (e: unknown) => void) => unknown } | MesmOutcome | undefined;
      if (maybe && typeof (maybe as { then?: unknown }).then === 'function') {
        (maybe as { then: (yes: (o: MesmOutcome) => void, no: (e: unknown) => void) => unknown }).then((o) => done(o), (e) => done('error', reasonOf(e)));
      } else done(maybe as MesmOutcome);
    } catch (e) { done('error', reasonOf(e)); }
    // Observe an async player's immediate first sound without waiting for a state poll (Exact Web refuses timers; a microtask is not one).
    try {
      Promise.resolve().then(() => {
        if (this.current === cur && cur.token === token && !cur.rendered) this.refresh();
      }).catch(() => undefined);
    } catch { /* no microtask */ }
  }

  /** An auto-chosen voice failed or timed out before any sound: cascade lastGood -> Heart on the SAME item without banning Heart or unspeakable-item voices; park if paused. */
  private recoverAutoVoice(cur: Current): boolean {
    if (cur.voiceAuto !== true || cur.rendered || this.heardOf(cur)) return false;
    const failed = cur.voiceId;
    if (!failed) return false;
    const tried = cur.voiceTried ?? (cur.voiceTried = new Set<string>());
    tried.add(failed);
    const lastGood = this.lastGoodVoice ? resolveVoice(this.lastGoodVoice).id : '';
    const fallback = (lastGood && !this.unavailableVoices.has(lastGood) && !tried.has(lastGood))
      ? lastGood
      : (!tried.has(DEFAULT_VOICE_ID) ? DEFAULT_VOICE_ID : '');
    if (!fallback) return false;
    if (failed !== DEFAULT_VOICE_ID) (cur.voiceFailedCandidates ??= []).push(failed);
    tried.add(fallback);
    if (cur.item.id) this.rememberItemVoice(cur.item.id, fallback);
    cur.token = ++this.token;
    try { cur.speech?.stop(); } catch { /* gone */ }
    cur.rendered = false;
    cur.voiceRecorded = false;
    cur.seen = 0; cur.movedAt = -Infinity; cur.waited = 0; cur.checkedAt = this.now(); cur.elapsed = 0;
    cur.voiceOnsetAt = undefined; cur.voiceSwitchMs = undefined;
    cur.voiceId = fallback;
    cur.voiceAuto = true;
    cur.voiceRotated = false;
    cur.voicePinned = false;
    this.lastSpokenVoice = fallback;
    if (!deckRunning(this.why)) {
      cur.voiceRetryOnResume = true;
      return true;
    }
    cur.voiceRetryOnResume = false;
    this.beginSpeechAttempt(cur, fallback);
    return true;
  }

  private speechOutcome(token: number, outcome: MesmOutcome, why = ''): void {
    const cur = this.current;
    if (!cur || cur.token !== token || cur.kind !== 'speech') return;
    if (outcome === 'cancelled') return;
    const running = deckRunning(this.why);
    const heldWhy = this.why;
    if (outcome === 'ended') {
      // An end with nothing heard is no end: never finished, never rendered.
      if (!this.heardOf(cur)) {
        if (this.recoverAutoVoice(cur)) return;
        this.endCurrent('failed', { rendered: false, reason: 'The voice made no sound.' }, running);
        if (!running) this.why = heldWhy;
        return;
      }
      this.markSounding(cur);
      this.endCurrent('finished', { rendered: true, seconds: cur.duration }, running);
      if (!running) this.why = heldWhy;
      return;
    }
    if (this.recoverAutoVoice(cur)) return;
    const message = why || cur.speech?.report().message || '';
    this.endCurrent('failed', {
      rendered: this.heardOf(cur),
      seconds: this.elapsedOf(cur),
      reason: message || (outcome === 'unavailable' ? 'the voice is not available here' : 'the voice failed'),
    }, running);
    if (!running) this.why = heldWhy;
  }

  private startAudio(cur: Current): void {
    if (cur.item.clipRecord !== '') { this.startClip(cur); return; }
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

  // ---- Fingerprint-matched podcast clips ----

  private prefetchFor(owner: string, clip: PodcastClip): Prefetch {
    const existing = this.prefetches.get(owner);
    if (existing && existing.clip.clipID === clip.clipID && existing.clip.audioURL === clip.audioURL) return existing;
    if (existing) this.dropPrefetch(owner, existing);
    const controller = new AbortController();
    let started: Promise<ClipLocation>;
    try { started = this.locator.locate(clip, controller.signal); }
    catch (e) { started = Promise.resolve({ refused: `locator error: ${reasonOf(e) || 'failed'}` }); }
    const promise = started.then((r) => r, (e) => ({ refused: `locator error: ${reasonOf(e) || 'failed'}` }));
    const entry = { owner, clip, controller, promise };
    this.prefetches.set(owner, entry);
    return entry;
  }

  private dropPrefetch(owner: string, only?: Prefetch): void {
    const entry = this.prefetches.get(owner);
    if (!entry || (only && entry !== only)) return;
    this.prefetches.delete(owner);
    try { entry.controller.abort(); } catch { /* gone */ }
    try { this.locator.discard(entry.clip); } catch { /* gone */ }
  }

  /** Drop prefetches for clips that are neither on air nor still held. */
  private prunePrefetch(): void {
    const keep = new Set<string>();
    const cur = this.current;
    if (cur?.clip?.phase === 'locating') keep.add(cur.item.id);
    let next: PodcastClip | undefined, owner = "";
    for (const h of this.held) {
      if (cur?.clip?.phase === "locating") break;
      if (h.kind !== 'audio' || h.clipRecord === '') continue;
      const c = parsePodcastClip(h.clipRecord);
      if (c && isRelocatableClip(c)) { next = c; owner = h.id; keep.add(owner); break; }
    }
    for (const [id, entry] of [...this.prefetches]) {
      if (keep.has(id)) continue;
      this.prefetches.delete(id);
      try { entry.controller.abort(); } catch { /* gone */ }
      try { this.locator.discard(entry.clip); } catch { /* gone */ }
    }
    if (next) this.prefetchFor(owner, next);
  }

  private startClip(cur: Current): void {
    const parsed = parsePodcastClip(cur.item.clipRecord);
    if (!parsed || !isRelocatableClip(parsed)) {
      this.endCurrent('failed', { rendered: false, seconds: 0, reason: 'clip fingerprint unusable' }, true);
      return;
    }
    const rec = parsed.fingerprint as ClipFingerprintRecord;
    cur.episodeDuration = rec.fileSeconds > 0 ? rec.fileSeconds : undefined;
    cur.clip = { clip: parsed, record: rec, phase: 'locating', kept: false };
    const token = cur.token;
    const task = this.prefetchFor(cur.item.id, parsed);
    task.promise.then((result) => this.clipLocated(cur, token, task, result));
  }

  private clipLocated(cur: Current, token: number, task: Prefetch, result: ClipLocation): void {
    if (this.current !== cur || cur.token !== token || !cur.clip) return;
    if ('refused' in result) {
      this.dropPrefetch(task.owner, task);
      this.endCurrent('failed', { rendered: false, seconds: 0, reason: `clip locate failed: ${result.refused}` }, true);
      return;
    }
    if (this.prefetches.get(task.owner) === task) this.prefetches.delete(task.owner);
    const loc = result.located;
    const rec = cur.clip.record;
    cur.clip.phase = 'clip';
    cur.clip.located = loc;
    this.prunePrefetch();
    cur.episodeDuration = rec.fileSeconds > 0 ? rec.fileSeconds : rec.start + loc.seconds;
    this.emit('system', cur, { command: `clip-located offset_s=${loc.offsetSeconds.toFixed(2)}` });
    const base = rec.start;
    const target = cur.pendingSeek !== undefined ? cur.pendingSeek : cur.item.seconds;
    let localStart = 0;
    if (target > base) localStart = cur.pendingSeek !== undefined ? target - base : Math.min(Math.max(0, loc.seconds - 0.5), target - base);
    localStart = clamp(localStart, 0, loc.seconds);
    cur.pendingSeek = undefined;
    cur.startAt = localStart;
    cur.end = 0;
    cur.elapsed = base + localStart;
    let obj: { url: string; revoke: () => void };
    try { obj = this.objectURL(loc.bytes, loc.mime); }
    catch { this.endCurrent('failed', { rendered: false, seconds: 0, reason: 'the audio could not play' }, true); return; }
    cur.revokeURL = obj.revoke;
    cur.since = deckRunning(this.why) ? this.now() : null;
    this.attachClipAudio(cur, obj.url, localStart, deckRunning(this.why) && this.audioReady());
  }

  /** Play the located cut file (the browser's local file), never the raw episode URL or its worker timestamps. */
  private attachClipAudio(cur: Current, url: string, startSeconds: number, autoplay: boolean): void {
    let el: WebAudioElement | null = null;
    try { el = this.createAudio(url); } catch { el = null; }
    if (!el) { this.endCurrent('failed', { rendered: false, seconds: 0, reason: 'the audio could not play' }, true); return; }
    cur.audio = el;
    try { el.preload = 'auto'; el.src = url; } catch { /* a fake may not keep it */ }
    applyAudioSpeed(el, this.curSpeed);
    const token = cur.token;
    const live = (): boolean => this.current === cur && cur.token === token && cur.audio === el;
    const cleanups: (() => void)[] = [];
    const on = (type: string, fn: () => void): void => { cleanups.push(listen(el as WebAudioElement, type, () => { if (!live()) return; fn(); })); };
    on('playing', () => { const c = this.current; if (c) this.markSounding(c); });
    on('ended', () => { const c = this.current; if (c) this.finishClipEnd(c); });
    on('error', () => { const c = this.current; if (c) this.audioFailed(c); });
    on('timeupdate', () => { const c = this.current; if (c) this.checkAudioEnd(c); });
    on('loadedmetadata', () => {
      const c = this.current;
      if (!c) return;
      if (el) applyAudioSpeed(el, this.curSpeed);
      try { if (c.startAt > 0 && el && Number(el.currentTime) === 0) el.currentTime = c.startAt; } catch { /* ignored */ }
    });
    cur.cleanup = () => { for (const f of cleanups) { try { f(); } catch { /* gone */ } } };
    try { if (startSeconds > 0) el.currentTime = startSeconds; } catch { /* not seekable yet */ }
    if (!autoplay) return;
    let playing: Promise<void> | void;
    try { playing = el.play(); } catch (e) { if (live()) this.audioFailed(cur, e); return; }
    if (playing && typeof (playing as Promise<void>).then === 'function') {
      (playing as Promise<void>).then(
        () => { const c = this.current; if (live() && c) this.markSounding(c); },
        (e) => { if (live()) this.audioFailed(cur, e); },
      );
    } else {
      this.markSounding(cur);
    }
  }

  /** The local cut clip reached its end: finish it, or on Keep listening continue the full episode at the measured end. */
  private finishClipEnd(cur: Current): void {
    if (this.current !== cur) return;
    const clip = cur.clip;
    if (!clip || clip.phase !== 'clip') return;
    if (clip.kept) { this.startContinuation(cur); return; }
    const loc = clip.located;
    const local = Number(cur.audio?.currentTime);
    const played = Number.isFinite(local) && local > 0 ? Math.min(local, loc?.seconds ?? local) : (loc?.seconds ?? 0);
    this.endCurrent('finished', { rendered: true, seconds: clip.record.start + played }, true);
  }

  private startContinuation(cur: Current): void {
    const active = cur.clip;
    if (!active || active.phase !== 'clip' || !active.located) return;
    const rec = active.record, loc = active.located, clip = active.clip;
    try { cur.cleanup?.(); } catch { /* gone */ }
    cur.cleanup = undefined;
    try { cur.audio?.pause(); } catch { /* gone */ }
    try { if (cur.audio) cur.audio.src = ''; } catch { /* gone */ }
    cur.audio = undefined;
    if (cur.revokeURL) { try { cur.revokeURL(); } catch { /* gone */ } cur.revokeURL = undefined; }
    cur.clip = undefined;
    cur.item = { ...cur.item, clipRecord: '' };
    cur.continuedClipStart = Math.max(0, rec.start + loc.offsetSeconds);
    cur.continuationSeconds = rec.start + loc.seconds;
    cur.episodeDuration = undefined;
    cur.end = 0;
    cur.startAt = loc.clipEndInEpisode;
    cur.elapsed = loc.clipEndInEpisode;
    const urls: string[] = [];
    if (loc.resolvedURL) urls.push(loc.resolvedURL);
    if (clip.audioURL && !urls.includes(clip.audioURL)) urls.push(clip.audioURL);
    if (urls.length === 0 && cur.item.url) urls.push(cur.item.url);
    this.startContinuationAttempt(cur, urls, 0, loc.clipEndInEpisode);
  }

  private startContinuationAttempt(cur: Current, urls: string[], index: number, startSeconds: number): void {
    if (this.current !== cur) return;
    const advanceOrFinish = (): void => {
      if (this.current !== cur) return;
      if (index + 1 < urls.length) { this.startContinuationAttempt(cur, urls, index + 1, cur.pendingSeek ?? startSeconds); return; }
      this.endCurrent('finished', { rendered: true, seconds: cur.continuationSeconds ?? cur.elapsed }, true);
    };
    try { cur.cleanup?.(); } catch { /* gone */ }
    cur.cleanup = undefined;
    if (cur.audio) {
      try { cur.audio.pause(); } catch { /* gone */ }
      try { cur.audio.src = ''; } catch { /* gone */ }
      cur.audio = undefined;
    }
    cur.awaitingEpisodeMetadata = true;
    const url = urls[index];
    let el: WebAudioElement | null = null;
    try { el = this.createAudio(url); } catch { el = null; }
    if (!el) { advanceOrFinish(); return; }
    cur.audio = el;
    try { el.preload = 'auto'; el.src = url; } catch { /* a fake may not keep it */ }
    applyAudioSpeed(el, this.curSpeed);
    const token = cur.token;
    const live = (): boolean => this.current === cur && cur.token === token && cur.audio === el;
    const cleanups: (() => void)[] = [];
    const on = (type: string, fn: () => void): void => { cleanups.push(listen(el as WebAudioElement, type, () => { if (!live()) return; fn(); })); };
    on('playing', () => { const c = this.current; if (c) this.markSounding(c); });
    on('ended', () => {
      const c = this.current;
      if (!c) return;
      const t = Number(el?.currentTime);
      this.endCurrent('finished', { rendered: true, seconds: c.end > 0 ? c.end : (Number.isFinite(t) && t > 0 ? t : this.durationOf(c)) }, true);
    });
    on('error', () => advanceOrFinish());
    on('timeupdate', () => { const c = this.current; if (c) this.checkAudioEnd(c); });
    const applyPendingPosition = (): void => {
      const c = this.current;
      if (!c) return;
      if (el) applyAudioSpeed(el, this.curSpeed);
      if (!cur.awaitingEpisodeMetadata) return;
      try {
        if (el && (cur.pendingSeek !== undefined || Number(el.currentTime) === 0)) el.currentTime = cur.pendingSeek ?? startSeconds;
      } catch { return; }
      cur.awaitingEpisodeMetadata = false;
      cur.pendingSeek = undefined;
    };
    on('loadedmetadata', applyPendingPosition);
    on('canplay', applyPendingPosition);
    cur.cleanup = () => { for (const f of cleanups) { try { f(); } catch { /* gone */ } } };
    cur.elapsed = startSeconds;
    cur.since = deckRunning(this.why) ? this.now() : null;
    try { if (startSeconds > 0) el.currentTime = startSeconds; } catch { /* not seekable yet */ }
    if (!deckRunning(this.why) || !this.audioReady()) return;
    let playing: Promise<void> | void;
    try { playing = el.play(); } catch (e) { void e; advanceOrFinish(); return; }
    if (playing && typeof (playing as Promise<void>).then === 'function') {
      (playing as Promise<void>).then(
        () => { const c = this.current; if (live() && c) this.markSounding(c); },
        (e) => { if ((e as { name?: unknown } | null)?.name === 'AbortError') return; if (live()) advanceOrFinish(); },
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
    this.prunePrefetch();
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
    if (!deckRunning(this.why)) return;
    this.endCurrent('failed', { rendered: cur.rendered, seconds: this.elapsedOf(cur), reason: reasonOf(e) || 'the audio could not play' }, true);
  }

  // ---- DeckPort ----

  state(): Promise<DeckState> { return Promise.resolve(this.snapshot()); }

  play(item: DeckItem): Promise<DeckState> {
    if (this.current) {
      const old = this.current;
      this.endCurrent('replaced', { rendered: this.heardOf(old), seconds: this.elapsedOf(old) }, false);
      try { old.speech?.cancelLoad?.(); } catch { /* gone */ }
    }
    this.silentRun = 0;
    this.startItem(item);
    return Promise.resolve(this.snapshot());
  }

  enqueue(item: DeckItem, at?: number): Promise<DeckState> {
    this.held = this.held.filter((h) => h.id !== item.id);
    if (at !== undefined && at >= 0 && at < this.held.length) this.held.splice(at);
    if (this.held.length < DECK_HELD_MAX) this.held.push(item);
    if (this.current && this.current.kind === 'speech' && this.current.voiceId) this.prefetchNextHeld();
    // Prefetch a held clip's location while the preceding item plays (one fetch per clip id; pruned when it leaves the list).

    this.prunePrefetch();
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
        if (!deckRunning(this.why)) {
          if (!this.audioReady()) { this.why = 'paused_listener'; break; }
          this.closeVoicePause(cur);
          notifyBeforePlay();
          cur.since = this.now();
          cur.movedAt = cur.since; cur.checkedAt = cur.since; cur.waited = 0;
          // Heard before the pause: playing at once, and `listenToSpeech` takes the word back if the sound does not move.
          this.why = cur.rendered ? 'playing' : 'starting';
          if (cur.kind === 'speech') {
            if (cur.voiceRetryOnResume && cur.voiceId) {
              cur.voiceRetryOnResume = false;
              this.beginSpeechAttempt(cur, cur.voiceId);
            } else {
              try { cur.speech?.resume(); } catch { /* gone */ }
            }
          }
          else if (cur.audio) {
            try {
              const p = cur.audio.play();
              if (p && typeof (p as Promise<void>).then === 'function') (p as Promise<void>).then(
                () => { if (this.current === cur) this.markSounding(cur); },
                (e) => this.audioFailed(cur, e),
              );
              else this.markSounding(cur);
            } catch (e) { this.audioFailed(cur, e); }
          } else {
            // A clip still locating: stay starting; when it lands deckRunning(why) is true so it starts at once.
            cur.since = this.now();
          }
          this.emit('remote', cur, { command: 'play', seconds: this.elapsedOf(cur) });
        }
        break;
      }
      case 'stop': {
        if (cur) {
          this.endCurrent('stopped', { rendered: this.heardOf(cur), seconds: this.elapsedOf(cur) }, false);
          try { cur.speech?.cancelLoad?.(); } catch { /* gone */ }
        }
        this.held = [];
        this.prunePrefetch();
        this.why = 'stopped';
        break;
      }
      case 'skip': {
        if (cur) {
          this.endCurrent('skipped', { rendered: this.heardOf(cur), seconds: this.elapsedOf(cur) }, false);
          try { cur.speech?.cancelLoad?.(); } catch { /* gone */ }
        }
        this.advance();
        break;
      }
      // Speech has no seek: its position is the audio played, and the voice is not moved by moving a number.
      case 'seekStart':
      case 'seekTo':
      case 'seekBy': {
        if (!cur || cur.kind !== 'audio') break;
        const target = Math.max(0, op === 'seekStart' ? (cur.continuedClipStart ?? cur.clip?.record.start ?? cur.item.start) : op === 'seekTo' ? v : this.elapsedOf(cur) + v);
        const dur = this.durationOf(cur);
        const t = dur > 0 ? Math.min(target, dur) : target;
        if (cur.clip?.phase === 'clip' && cur.audio) {
          const base = cur.clip.record.start;
          const local = clamp(t - base, 0, cur.clip.located?.seconds ?? 0);
          try { cur.audio.currentTime = local; } catch { /* not seekable */ }
          cur.elapsed = base + local;
          if (cur.since !== null) cur.since = this.now();
          break;
        }
        if (cur.clip?.phase === 'locating' && !cur.audio) {
          cur.pendingSeek = t;
          cur.elapsed = t;
          if (cur.since !== null) cur.since = this.now();
          break;
        }
        if (cur.awaitingEpisodeMetadata) cur.pendingSeek = t;
        try { if (cur.audio) cur.audio.currentTime = t; } catch { /* not seekable */ }
        cur.elapsed = t;
        if (cur.since !== null) cur.since = this.now();
        break;
      }
      case 'trim': {
        const n = Math.max(0, Math.floor(v));
        if (this.held.length > n) this.held.splice(n);
        this.prunePrefetch();
        break;
      }
      case 'clearEnd': {
        if (cur && cur.kind === 'audio') {
          if (cur.clip) {
            // Keep listening: let the local cut play out, then continue the full episode at its measured end.
            cur.clip.kept = true;
            cur.item = { ...cur.item, clipRecord: '' };
          } else if (!cur.clip) {
            cur.end = 0;
          }
        }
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
    for (const entry of this.prefetches.values()) { try { entry.controller.abort(); } catch { /* gone */ } }
    this.prefetches.clear();
    try { this.locator.wipe(); } catch { /* gone */ }
    try { this.speech?.cancelLoad?.(); } catch { /* gone */ }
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
    this.lastSpokenVoice = '';
    this.castIndex = 0;
    this.itemVoices.clear();
    this.unavailableVoices.clear();
    this.lastGoodVoice = '';
    this.loadedVoices.clear();
    this.prefetchedVoices.clear();
    this.prefetchInflight.clear();
    this.wipeGen += 1;
    resetVoiceRotation();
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
