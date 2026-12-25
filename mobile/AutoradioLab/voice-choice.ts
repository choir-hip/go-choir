// The speaking voice the listener chose: the catalog of the ten Apache-2.0 mesm-tts voices (docs/reference/MESM-TTS.md), the choice kept on the phone,
// natural multi-voice DJ rotation across segments (default, never a single voice; Settings can pin any of the ten for accessibility), and the seam
// a later multi-voice script uses. The level and join settings are the publisher's `voices.json` (revision in mesm-tts.ts MESM_REVISION).
// An unknown, corrupt or unreadable file is natural rotation ('auto'), whose single-voice compatibility voice is Heart; nothing here throws on bad data.
// A sign-out removes the file and resets to rotation (account.ts). Failure list: voice-choice.test.ts.
import type { Storage } from './app.contract.d.ts';
import { accountGeneration, writeCurrent } from './api.ts';
import { defaultVoicePreviewer, type VoicePreviewer } from './voice-demo.ts';

export const VOICE_CHOICE_FILE = 'app:/data/voice-choice.json';

export type VoiceAccent = 'us' | 'uk';
export type VoiceEngine = 'heart-v3' | 'phonon';
export type Voice = Readonly<{
  id: string; label: string; accent: VoiceAccent; engine: VoiceEngine; sampleRateHz: 24000;
  gainDb: number;
  /** Silence kept before every sentence after the first. Not used when `trailingGapScale` is 1. */
  leadingSilenceMs: number;
  /** The share of a sentence's trailing silence kept before the next one; 1 is plain concatenation. */
  trailingGapScale: number;
  /** May be named by a multi-voice script (resolveSpeakerVoice). */
  multiVoiceReady: true;
}>;

const voice = (id: string, label: string, accent: VoiceAccent, engine: VoiceEngine, gainDb: number, trailingGapScale: number): Voice =>
  Object.freeze({ id, label, accent, engine, sampleRateHz: 24000 as const, gainDb, leadingSilenceMs: 20, trailingGapScale, multiVoiceReady: true as const });

const HEART = voice('heart', 'Heart', 'us', 'heart-v3', 2.4, 1);
export const VOICES: readonly Voice[] = Object.freeze([
  HEART,
  voice('wren', 'Wren', 'us', 'phonon', 1.4, 0.787),
  voice('everly', 'Everly', 'us', 'phonon', 1.7, 0.741),
  voice('hadley', 'Hadley', 'us', 'phonon', 2.2, 0.496),
  voice('miles', 'Miles', 'us', 'phonon', 2.8, 0.597),
  voice('trevor', 'Trevor', 'us', 'phonon', 1.2, 0.905),
  voice('bryony', 'Bryony', 'uk', 'phonon', 0.1, 0.75),
  voice('maeve', 'Maeve', 'uk', 'phonon', 1.4, 0.756),
  voice('edwin', 'Edwin', 'uk', 'phonon', -1.8, 0.92),
  voice('hugh', 'Hugh', 'uk', 'phonon', -1.8, 0.898),
]);
export const DEFAULT_VOICE_ID = HEART.id;

/** The listening preference for natural DJ rotation: no single pinned voice. Stored as voice-choice.json {"v":1,"voice":"auto"}. */
export const AUTO_VOICE_ID = 'auto';
/** The DJ rotation cast: alternates US and UK voices and timbres, starting on Heart so the first spoken segment keeps cold-start fast. */
export const DJ_ROTATION_CAST: readonly string[] = Object.freeze(['heart', 'miles', 'maeve', 'hadley', 'edwin', 'wren', 'trevor', 'bryony', 'everly', 'hugh']);
/** The low-memory / fast-mode cast: four voices instead of fetching all ten weight files. */
export const COMPACT_ROTATION_CAST: readonly string[] = Object.freeze(['heart', 'miles', 'maeve', 'hadley']);
/** Native deck mapping for Phase 2: each shared catalog voice has one iOS Kokoro voice and one Android TTS slot. */
export const NATIVE_VOICE_MAP: Readonly<Record<string, { iosKokoro: string; androidSlot: number }>> = Object.freeze({
  heart: Object.freeze({ iosKokoro: 'af_heart', androidSlot: 0 }),
  wren: Object.freeze({ iosKokoro: 'af_sky', androidSlot: 1 }),
  everly: Object.freeze({ iosKokoro: 'af_bella', androidSlot: 2 }),
  hadley: Object.freeze({ iosKokoro: 'af_sarah', androidSlot: 3 }),
  miles: Object.freeze({ iosKokoro: 'am_michael', androidSlot: 4 }),
  trevor: Object.freeze({ iosKokoro: 'am_puck', androidSlot: 5 }),
  bryony: Object.freeze({ iosKokoro: 'bf_emma', androidSlot: 6 }),
  maeve: Object.freeze({ iosKokoro: 'bf_isabella', androidSlot: 7 }),
  edwin: Object.freeze({ iosKokoro: 'bm_george', androidSlot: 8 }),
  hugh: Object.freeze({ iosKokoro: 'bm_lewis', androidSlot: 9 }),
});

const known = (id: unknown): Voice | undefined => VOICES.find((v) => v.id === id);
export const resolveVoice = (id: unknown): Voice => known(id) ?? HEART;

// The choice in memory, so a Play tap on Exact Web can open speech with the listener's voice synchronously (the audio device must open
// inside the tap's turn, before any await). Kept under the account generation: a sign-out resets it to natural rotation even before the file wipe runs.
// `id` is the listener's preference: AUTO_VOICE_ID for natural rotation, or one of the ten pinned voice ids.
let voiceVersion = 0;
let cachedVoice: { gen: number; id: string; version: number; loaded: boolean } = { gen: -1, id: AUTO_VOICE_ID, version: 0, loaded: false };
/** The preference now, synchronously: `'auto'` (natural rotation) until a voice was explicitly pinned under this account. */
export function currentVoicePreference(): string {
  const gen = accountGeneration();
  return cachedVoice.gen === gen ? cachedVoice.id : AUTO_VOICE_ID;
}
/** The chosen voice id now, synchronously: Heart when natural rotation is on or until a choice was loaded, else the pinned voice. */
export function currentVoiceId(): string {
  const pref = currentVoicePreference();
  return pref === AUTO_VOICE_ID ? DEFAULT_VOICE_ID : resolveVoice(pref).id;
}
function rememberVoice(id: string, gen = accountGeneration()): void {
  if (id !== AUTO_VOICE_ID && !known(id)) return;
  voiceVersion += 1;
  cachedVoice = { gen, id, version: voiceVersion, loaded: true };
}
/** Sign-out: forget the in-memory preference, back to natural rotation (the file wipe is wipeVoiceChoice). */
export function forgetVoiceChoice(): void {
  voiceVersion += 1;
  cachedVoice = { gen: accountGeneration(), id: AUTO_VOICE_ID, version: voiceVersion, loaded: false };
}

/** The voice for one speaker of a script: the script's override when it names a voice in the catalog, else the listener's own. */
export function resolveSpeakerVoice(speaker: string, userDefault: unknown, scriptOverrides?: Readonly<Record<string, unknown>>): Voice {
  const named = scriptOverrides && Object.hasOwn(scriptOverrides, speaker) ? known(scriptOverrides[speaker]) : undefined;
  return named ?? resolveVoice(userDefault);
}

export async function loadVoicePreference(storage: Storage | undefined): Promise<string> {
  const gen = accountGeneration(), version = voiceVersion;
  const remember = (id: string): string => {
    if (gen === accountGeneration() && version === voiceVersion) cachedVoice = { gen, id, version, loaded: true };
    return id;
  };
  if (!storage) return remember(AUTO_VOICE_ID);
  try {
    const kept = JSON.parse(new TextDecoder().decode(await storage.fs.readFile(VOICE_CHOICE_FILE))) as { v?: unknown; voice?: unknown } | null;
    if (gen !== accountGeneration() || kept?.v !== 1) return remember(AUTO_VOICE_ID);
    if (kept.voice === AUTO_VOICE_ID) return remember(AUTO_VOICE_ID);
    const v = known(kept.voice);
    return remember(v ? v.id : AUTO_VOICE_ID);
  } catch { return remember(AUTO_VOICE_ID); }
}

/** The single-voice compatibility read: Heart when natural rotation is on, or the pinned voice. */
export async function loadVoiceChoice(storage: Storage | undefined): Promise<string> {
  const pref = await loadVoicePreference(storage);
  return pref === AUTO_VOICE_ID ? DEFAULT_VOICE_ID : pref;
}

/** The chosen voice id, reading the kept choice first when this account has not loaded or saved one yet (a page reload). */
export async function ensureVoiceChoice(storage: Storage | undefined): Promise<string> {
  const gen = accountGeneration();
  if (cachedVoice.gen === gen && cachedVoice.loaded) return currentVoiceId();
  return loadVoiceChoice(storage);
}

let saving: Promise<unknown> = Promise.resolve();
/** False when the id is not a voice (or 'auto'), the write failed, or a sign-out came since `gen`. Writes run in the order they were asked. */
export function saveVoiceChoice(storage: Storage | undefined, id: string, gen: number = accountGeneration()): Promise<boolean> {
  const canonical = id === AUTO_VOICE_ID ? AUTO_VOICE_ID : known(id)?.id;
  if (canonical === undefined) return Promise.resolve(false);
  const run = saving.then(() => writeCurrent(gen, storage, VOICE_CHOICE_FILE, new TextEncoder().encode(JSON.stringify({ v: 1, voice: canonical }))));
  saving = run.catch(() => undefined);
  return run.then((ok) => { if (ok && gen === accountGeneration()) rememberVoice(canonical, gen); return ok; });
}

export type SegmentVoiceOptions = {
  itemId?: string;
  segment?: string;
  /** The listener's preference: a pinned voice id, or 'auto'/absent/corrupt for natural rotation. */
  preference?: unknown;
  lastVoiceId?: unknown;
  castIndex?: number;
  compact?: boolean;
  /** Force the single Heart voice (data-saver / 2G or single-voice budget): no multi-voice rotation. */
  singleVoice?: boolean;
  /** Voices unavailable this session (failed loads/syntheses), skipped by natural rotation. */
  exclude?: ReadonlySet<string> | readonly string[];
  /** A script's named speaker voice; when in the catalog it overrides both rotation and the listener's pin. */
  scriptVoice?: unknown;
};
export type SegmentVoicePick = { voice: Voice; rotated: boolean; nextIndex: number };

/** Pick the voice for one speech segment. Script voice wins, then an explicit single-voice budget or pin, else natural rotation.
 *  Rotation advances through the cast from `castIndex`, skips excluded/unavailable voices, and never repeats `lastVoiceId`
 *  when another voice is available, so adjacent segments switch cleanly. */
export function pickSegmentVoice(opts: SegmentVoiceOptions = {}): SegmentVoicePick {
  const castIndex = typeof opts.castIndex === 'number' && Number.isFinite(opts.castIndex) ? Math.trunc(opts.castIndex) : 0;
  const last = typeof opts.lastVoiceId === 'string' ? opts.lastVoiceId : '';
  const script = known(opts.scriptVoice);
  if (script) return { voice: script, rotated: false, nextIndex: castIndex };
  if (opts.singleVoice === true) return { voice: HEART, rotated: false, nextIndex: castIndex };
  const pin = known(opts.preference);
  if (pin) return { voice: pin, rotated: false, nextIndex: castIndex };
  const cast = opts.compact === true ? COMPACT_ROTATION_CAST : DJ_ROTATION_CAST;
  const len = cast.length;
  const exclude = opts.exclude instanceof Set ? opts.exclude : new Set(opts.exclude ?? []);
  const startIndex = ((castIndex % len) + len) % len;
  let index = startIndex;
  let chosen: string | undefined;
  if (last !== '' && len > 1) {
    for (let tries = 0; tries < len; tries++) {
      const id = cast[index];
      if (!exclude.has(id) && id !== last) { chosen = id; break; }
      index = (index + 1) % len;
    }
    if (chosen === undefined) {
      index = startIndex;
      for (let tries = 0; tries < len; tries++) {
        const id = cast[index];
        if (!exclude.has(id)) { chosen = id; break; }
        index = (index + 1) % len;
      }
    }
  } else {
    for (let tries = 0; tries < len; tries++) {
      const id = cast[index];
      if (!exclude.has(id)) { chosen = id; break; }
      index = (index + 1) % len;
    }
  }
  if (chosen === undefined) {
    const voice = HEART;
    return { voice, rotated: last !== '' && voice.id !== last, nextIndex: castIndex };
  }
  const voice = resolveVoice(chosen);
  const rotated = last !== '' && voice.id !== last;
  return { voice, rotated, nextIndex: (index + 1) % len };
}

// ---- The device voice budget ------------------------------------------------------------------------------------------

export type RotationTier = 'full' | 'compact' | 'single';

/** True when the browser reports data saving or a 2G line: keep Autoradio on Heart, no multi-voice downloads or prefetch. */
export function isDataSaverConnection(): boolean {
  try {
    const nav = (globalThis as { navigator?: { connection?: { saveData?: unknown; effectiveType?: unknown } } }).navigator;
    const conn = nav?.connection;
    if (!conn) return false;
    if (conn.saveData === true) return true;
    return conn.effectiveType === '2g' || conn.effectiveType === 'slow-2g';
  } catch { return false; }
}

/** True on low-memory / slow hosts marked by the page head script (choirWeb.slow, the same source as slow-host.ts). */
export function webHostSlow(): boolean {
  try { return (globalThis as { choirWeb?: { slow?: () => boolean } }).choirWeb?.slow?.() === true; } catch { return false; }
}

/** Active playback tier: ranked single (saveData/2g) over compact (slow/low-memory) over full (ten voices). */
export function currentRotationTier(): RotationTier {
  if (isDataSaverConnection()) return 'single';
  return webHostSlow() ? 'compact' : 'full';
}

// ---- the Settings picker (settings.contract) -------------------------------------------------------------------------

export type VoicePickerRow = { id: string; label: string; accent: string; selected: boolean };
export type VoicePicker = { rows: VoicePickerRow[]; message: string };

const rotationAccent = (tier: RotationTier): string =>
  tier === 'single' ? 'Uses one voice, Heart, to save data' : tier === 'compact' ? 'Rotates across four voices' : 'Rotates across all ten voices';

const picker = (chosen: string, message = '', tier: RotationTier = currentRotationTier()): VoicePicker => ({
  rows: [
    { id: AUTO_VOICE_ID, label: 'Natural rotation', accent: rotationAccent(tier), selected: chosen === AUTO_VOICE_ID },
    ...VOICES.map((v) => ({ id: v.id, label: v.label, accent: v.accent === 'uk' ? 'British English' : 'American English', selected: v.id === chosen })),
  ],
  message,
});

export async function voicePickerView(storage: Storage | undefined): Promise<VoicePicker> {
  return picker(await loadVoicePreference(storage));
}

/** The line a newly chosen voice speaks, so every one of the ten is heard when chosen. */
export const voiceSampleLine = (v: Voice): string => `Hi, I'm ${v.label}. This is how Autoradio sounds with my voice.`;

let previewSeq = 0;
let lastPreviewer: VoicePreviewer | undefined;

/** Keep `id` and answer what is now kept; a refused or failed save leaves the old choice and says so. A saved choice is demoed at once,
 *  with the unlock and the stop of any earlier demo already done synchronously in this tap's turn. 'auto' previews Heart as the next cast example. */
export async function voicePickerChoose(id: string, storage: Storage | undefined, previewer: VoicePreviewer = defaultVoicePreviewer): Promise<VoicePicker> {
  lastPreviewer = previewer;
  const v = known(id) ?? (id === AUTO_VOICE_ID ? HEART : undefined);
  let token = 0;
  if (v) {
    token = ++previewSeq;
    try { previewer.arm(); } catch { /* preview never breaks the picker */ }
  }
  let saved = false;
  try { saved = await saveVoiceChoice(storage, id); } catch { /* said below */ }
  if (saved && v && token === previewSeq) {
    try {
      const started = previewer.play(v, voiceSampleLine(v));
      if (started && typeof (started as Promise<unknown>).catch === 'function') (started as Promise<unknown>).catch(() => undefined);
    } catch { /* the sample is a courtesy, never a failure */ }
  }
  return picker(await loadVoicePreference(storage), saved ? '' : 'That voice could not be saved.');
}

export async function wipeVoiceChoice(storage: Storage | undefined): Promise<void> {
  forgetVoiceChoice();
  try { if (lastPreviewer) lastPreviewer.stop(); } catch { /* gone */ }
  if (lastPreviewer !== undefined && lastPreviewer !== defaultVoicePreviewer) { try { defaultVoicePreviewer.stop(); } catch { /* gone */ } }
  if (!storage) return;
  try { await storage.fs.rm(VOICE_CHOICE_FILE); } catch (e) { try { await storage.fs.stat(VOICE_CHOICE_FILE); } catch { return; } throw e; }
}
