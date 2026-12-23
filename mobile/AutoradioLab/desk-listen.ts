// Listen on a Choir Desk doc: the preview's words in the listener's chosen voice (voice-choice.ts), through the browser speech adapter (mesm-tts.ts).
// A host that cannot play (no AudioContext: iPhone and Android) or has no voice files answers `unavailable` with a line to show; nothing here throws.
// The answer stays open until the speech ends, because the player's timers belong to it; Stop is another answer. Failure list: desk-listen.test.ts.
import type { Storage } from './app.contract.d.ts';
import { loadVoiceChoice } from './voice-choice.ts';
import { createWebAudioOutput, createWebMesmLoader, MesmTtsPlayer, unlockWebAudio } from './mesm-tts.ts';

export type ChoirListen = { state: string; message: string; ref: string };

let shared: MesmTtsPlayer | undefined;
/** Made on first use: the loader probes WebAssembly, which app launch has no need of. */
const player = (): MesmTtsPlayer => (shared ??= new MesmTtsPlayer({ load: createWebMesmLoader(), open: () => createWebAudioOutput() }));
/** Counts Listen and Stop presses, so a Stop that comes while the chosen voice is still being read is obeyed. */
let asked = 0;

const beforeListenHooks: (() => void)[] = [];
/** Register a callback invoked before Choir Desk Listen starts (e.g. to stop a voice demo so two voices never overlap). */
export function onDeskListenStart(fn: () => void): void {
  if (!beforeListenHooks.includes(fn)) beforeListenHooks.push(fn);
}

export async function deskListen(ref: string, words: string, storage: Storage | undefined, p: MesmTtsPlayer = player()): Promise<ChoirListen> {
  unlockWebAudio();                                              // the browser AudioContext must resume inside this tap, before any await
  for (const fn of beforeListenHooks) { try { fn(); } catch { /* ignored */ } }
  const turn = ++asked;
  p.stop();
  const voice = await loadVoiceChoice(storage);
  if (turn !== asked) return { state: 'cancelled', message: '', ref };
  const state = await p.play(words, voice);
  const why = p.report().message;
  const message = state === 'unavailable' ? `Listening is not available here. ${why}` : state === 'error' ? `The voice failed. ${why}` : '';
  return { state, message, ref };
}

export function deskHush(p: MesmTtsPlayer = player()): ChoirListen {
  asked += 1;
  p.stop();
  return { state: 'stopped', message: '', ref: '' };
}
