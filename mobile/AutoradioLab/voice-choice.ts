// The speaking voice the listener chose: the catalog of the ten Apache-2.0 mesm-tts voices (docs/reference/MESM-TTS.md), the choice kept on the phone,
// and the seam a later multi-voice script uses. The level and join settings are the publisher's `voices.json` (revision in mesm-tts.ts MESM_REVISION).
// An unknown, corrupt or unreadable choice is Heart; nothing here throws on bad data. A sign-out removes the file (account.ts).
// Failure list: voice-choice.test.ts.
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

const known = (id: unknown): Voice | undefined => VOICES.find((v) => v.id === id);
export const resolveVoice = (id: unknown): Voice => known(id) ?? HEART;

// The choice in memory, so a Play tap on Exact Web can open speech with the listener's voice synchronously (the audio device must open
// inside the tap's turn, before any await). Kept under the account generation: a sign-out resets it to Heart even before the file wipe runs.
let voiceVersion = 0;
let cachedVoice: { gen: number; id: string; version: number; loaded: boolean } = { gen: -1, id: DEFAULT_VOICE_ID, version: 0, loaded: false };
/** The chosen voice id now, synchronously: Heart until a choice was loaded or saved under this account. */
export function currentVoiceId(): string {
  const gen = accountGeneration();
  return cachedVoice.gen === gen ? cachedVoice.id : DEFAULT_VOICE_ID;
}
function rememberVoice(id: string, gen = accountGeneration()): void {
  const v = known(id);
  if (!v) return;
  voiceVersion += 1;
  cachedVoice = { gen, id: v.id, version: voiceVersion, loaded: true };
}
/** Sign-out: forget the in-memory voice, back to Heart (the file wipe is wipeVoiceChoice). */
export function forgetVoiceChoice(): void {
  voiceVersion += 1;
  cachedVoice = { gen: accountGeneration(), id: DEFAULT_VOICE_ID, version: voiceVersion, loaded: false };
}

/** The voice for one speaker of a script: the script's override when it names a voice in the catalog, else the listener's own. */
export function resolveSpeakerVoice(speaker: string, userDefault: unknown, scriptOverrides?: Readonly<Record<string, unknown>>): Voice {
  const named = scriptOverrides && Object.hasOwn(scriptOverrides, speaker) ? known(scriptOverrides[speaker]) : undefined;
  return named ?? resolveVoice(userDefault);
}

export async function loadVoiceChoice(storage: Storage | undefined): Promise<string> {
  const gen = accountGeneration(), version = voiceVersion;
  const remember = (id: string): string => {
    if (gen === accountGeneration() && version === voiceVersion) cachedVoice = { gen, id, version, loaded: true };
    return id;
  };
  if (!storage) return remember(DEFAULT_VOICE_ID);
  try {
    const kept = JSON.parse(new TextDecoder().decode(await storage.fs.readFile(VOICE_CHOICE_FILE))) as { v?: unknown; voice?: unknown } | null;
    if (gen !== accountGeneration() || kept?.v !== 1) return remember(DEFAULT_VOICE_ID);
    return remember(resolveVoice(kept.voice).id);
  } catch { return remember(DEFAULT_VOICE_ID); }
}

/** The chosen voice id, reading the kept choice first when this account has not loaded or saved one yet (a page reload). */
export async function ensureVoiceChoice(storage: Storage | undefined): Promise<string> {
  const gen = accountGeneration();
  if (cachedVoice.gen === gen && cachedVoice.loaded) return cachedVoice.id;
  return loadVoiceChoice(storage);
}

let saving: Promise<unknown> = Promise.resolve();
/** False when the id is not a voice, the write failed, or a sign-out came since `gen`. Writes run in the order they were asked. */
export function saveVoiceChoice(storage: Storage | undefined, id: string, gen: number = accountGeneration()): Promise<boolean> {
  if (!known(id)) return Promise.resolve(false);
  const run = saving.then(() => writeCurrent(gen, storage, VOICE_CHOICE_FILE, new TextEncoder().encode(JSON.stringify({ v: 1, voice: id }))));
  saving = run.catch(() => undefined);
  return run.then((ok) => { if (ok && gen === accountGeneration()) rememberVoice(id, gen); return ok; });
}

// ---- the Settings picker (settings.contract) -------------------------------------------------------------------------

export type VoicePickerRow = { id: string; label: string; accent: string; selected: boolean };
export type VoicePicker = { rows: VoicePickerRow[]; message: string };

const picker = (chosen: string, message = ''): VoicePicker => ({
  rows: VOICES.map((v) => ({ id: v.id, label: v.label, accent: v.accent === 'uk' ? 'British English' : 'American English', selected: v.id === chosen })),
  message,
});

export async function voicePickerView(storage: Storage | undefined): Promise<VoicePicker> {
  return picker(await loadVoiceChoice(storage));
}

/** The line a newly chosen voice speaks, so every one of the ten is heard when chosen. */
export const voiceSampleLine = (v: Voice): string => `Hi, I'm ${v.label}. This is how Autoradio sounds with my voice.`;

let previewSeq = 0;
let lastPreviewer: VoicePreviewer = defaultVoicePreviewer;

/** Keep `id` and answer what is now kept; a refused or failed save leaves the old choice and says so. A saved choice is demoed at once,
 *  with the unlock and the stop of any earlier demo already done synchronously in this tap's turn. */
export async function voicePickerChoose(id: string, storage: Storage | undefined, previewer: VoicePreviewer = defaultVoicePreviewer): Promise<VoicePicker> {
  lastPreviewer = previewer;
  const v = known(id);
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
  return picker(await loadVoiceChoice(storage), saved ? '' : 'That voice could not be saved.');
}

export async function wipeVoiceChoice(storage: Storage | undefined): Promise<void> {
  forgetVoiceChoice();
  try { lastPreviewer.stop(); } catch { /* gone */ }
  if (lastPreviewer !== defaultVoicePreviewer) { try { defaultVoicePreviewer.stop(); } catch { /* gone */ } }
  if (!storage) return;
  try { await storage.fs.rm(VOICE_CHOICE_FILE); } catch (e) { try { await storage.fs.stat(VOICE_CHOICE_FILE); } catch { return; } throw e; }
}
