// A short spoken sample when a speaking voice is chosen (voice-choice.ts voicePickerChoose): every one of the ten mesm-tts voices
// is demoed in its own voice. The unlock and the stop of a previous demo happen synchronously inside the tap turn; playback runs on
// after the picker answers and never blocks or throws into it. Failure list: voice-demo.test.ts.
import { createWebAudioOutput, createWebMesmLoader, MesmTtsPlayer, unlockWebAudio, type MesmOutcome } from './mesm-tts.ts';
import { deckRunning } from './deck.ts';
import { isWebDeckHost, onWebDeckStart, webDeck } from './deck-web.ts';
import { deskHush, onDeskListenStart } from './desk-listen.ts';
import type { Voice } from './voice-choice.ts';

/** What the picker needs of the demo seam: MesmTtsPlayer is one, a test passes a fake. */
export type VoicePreviewPlayer = {
  play(text: string, voiceId: string, speed?: number): Promise<MesmOutcome>;
  stop(): void;
};

export type VoicePreviewer = {
  /** Synchronously before any await: unlock audio, stop the previous demo, and hush the radio so two voices never overlap. */
  arm(): void;
  /** Speak the sample in this voice. Only called after the choice saved and no newer press came; never rejects. */
  play(voice: Voice, text: string): Promise<unknown> | void;
  /** Stop any sounding demo (sign-out and replacement). */
  stop(): void;
};

export type VoicePreviewDeps = {
  isHost: () => boolean;
  unlock: () => boolean;
  createPlayer: () => VoicePreviewPlayer;
  pauseRadio: () => void;
  onArm?: () => void;
};

export function createVoicePreviewer(deps: VoicePreviewDeps): VoicePreviewer {
  let token = 0;
  let player: VoicePreviewPlayer | undefined;
  const stopPlayer = (): void => {
    const p = player;
    if (!p) return;
    try { p.stop(); } catch { /* gone */ }
  };
  return {
    arm(): void {
      token += 1;
      try { deps.onArm?.(); } catch { /* ignored */ }
      try { deps.unlock(); } catch { /* blocked */ }
      stopPlayer();
      if (deps.isHost()) { try { deps.pauseRadio(); } catch { /* the radio is gone */ } }
    },
    play(voice: Voice, text: string): Promise<unknown> | void {
      if (!deps.isHost()) return;
      const mine = token;
      try {
        if (!player) player = deps.createPlayer();
        const p = player;
        return Promise.resolve(p.play(text, voice.id, 1)).then((outcome) => (mine === token ? outcome : 'cancelled'), () => undefined);
      } catch { return Promise.resolve('error'); }
    },
    stop(): void {
      token += 1;
      stopPlayer();
    },
  };
}

function hushRadio(): void {
  try {
    const d = webDeck();
    if (deckRunning(d.snapshot().why)) {
      const p = d.act('pause');
      if (p && typeof (p as Promise<unknown>).catch === 'function') (p as Promise<unknown>).catch(() => undefined);
    }
  } catch { /* no deck */ }
  try { deskHush(); } catch { /* no listener */ }
}

let stopHooksBound = false;
function bindStopHooks(): void {
  if (stopHooksBound) return;
  stopHooksBound = true;
  onWebDeckStart(() => { defaultVoicePreviewer.stop(); });
  onDeskListenStart(() => { defaultVoicePreviewer.stop(); });
}

/** The browser's demo: the shared AudioContext, unlocked now, one preview player for every selection. */
export const defaultVoicePreviewer: VoicePreviewer = createVoicePreviewer({
  isHost: () => isWebDeckHost(),
  unlock: () => unlockWebAudio(),
  createPlayer: () => new MesmTtsPlayer({ load: createWebMesmLoader(), open: () => createWebAudioOutput() }),
  pauseRadio: hushRadio,
  onArm: bindStopHooks,
});
