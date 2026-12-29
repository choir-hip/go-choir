// Pure voice metadata shared by browser synthesis and preference handling.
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

export const HEART = voice('heart', 'Heart', 'us', 'heart-v3', 2.4, 1);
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

export const known = (id: unknown): Voice | undefined => VOICES.find((v) => v.id === id);
export const resolveVoice = (id: unknown): Voice => known(id) ?? HEART;

/** The line a newly chosen voice speaks, so every one of the ten is heard when chosen. */
export const voiceSampleLine = (v: Voice): string => `Hi, I'm ${v.label}. This is how Autoradio sounds with my voice.`;
