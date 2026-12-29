import { createWebMesmLoader, applyVoiceGainAndJoins, splitSentences, SAMPLE_RATE, SILENT_PEAK, type MesmLoader, type MesmEngine } from '../AutoradioLab/mesm-tts.ts';
import { resolveVoice } from '../AutoradioLab/voice-catalog.ts';

// Keep one idle engine. A renderer using it owns the lease until its last
// sentence finishes, so a late cancellation cannot release a newer engine.
export function createBriefingRenderer(load: MesmLoader) {
  let idle: { id: string; engine: MesmEngine } | undefined;
  let generation = 0;
  function dispose() {
    generation++;
    idle?.engine.release?.();
    idle = undefined;
  }
  async function render(text: string, signal: AbortSignal, id: string) {
    signal.throwIfAborted();
    const voice = resolveVoice(id);
    if (idle && idle.id !== voice.id) dispose();
    const owner = ++generation;
    const ready = idle;
    idle = undefined;
    const engine = ready?.engine ?? await load(voice, signal);
    try {
      signal.throwIfAborted();
      if (owner !== generation) throw new Error('Selection changed.');
      const bytes = await synthesize(text, signal, engine, voice);
      if (owner !== generation) throw new Error('Selection changed.');
      idle = { id: voice.id, engine };
      return bytes;
    } finally {
      if (owner !== generation || !idle) engine.release?.();
    }
  }
  return { render, dispose };
}

let loader: MesmLoader | undefined;
export function createNarrationSources(load: MesmLoader) {
  return {
    programme: createBriefingRenderer(load),
    sample: (text: string, signal: AbortSignal, id: string) => renderBriefing(text, signal, load, id),
  }
}
const sources = createNarrationSources((voice, signal) =>
  (loader ??= createWebMesmLoader())(voice, signal));

export const briefings = sources.programme
export const renderSample = sources.sample

export async function renderBriefing(text: string, signal: AbortSignal, load: MesmLoader, id = 'heart') {
  const renderer = createBriefingRenderer(load);
  try { return await renderer.render(text, signal, id); }
  finally { renderer.dispose(); }
}

async function synthesize(text: string, signal: AbortSignal, engine: MesmEngine, voice: ReturnType<typeof resolveVoice>) {
  const chunks: Float32Array[] = [];
  for (const sentence of splitSentences(text)) {
    signal.throwIfAborted();
    const pcm = await engine.synth(sentence);
    signal.throwIfAborted();
    if (pcm.some(v => Math.abs(v) >= SILENT_PEAK)) chunks.push(pcm);
  }
  if (!chunks.length) throw new Error('No audible summary');
  const pcm = applyVoiceGainAndJoins(chunks, voice);
  const bytes = new Uint8Array(44 + pcm.length * 2);
  const data = new DataView(bytes.buffer);
  const tag = (offset: number, name: string) => bytes.set(new TextEncoder().encode(name), offset);
  tag(0,'RIFF');
  data.setUint32(4,bytes.length-8,true);
  tag(8,'WAVEfmt ');
  data.setUint32(16,16,true);
  data.setUint16(20,1,true);
  data.setUint16(22,1,true);
  data.setUint32(24,SAMPLE_RATE,true);
  data.setUint32(28,SAMPLE_RATE*2,true);
  data.setUint16(32,2,true);
  data.setUint16(34,16,true);
  tag(36,'data');
  data.setUint32(40,pcm.length*2,true);
  for (let i=0;i<pcm.length;i++) data.setInt16(44+i*2, Math.round(pcm[i]*32767), true);
  return bytes;
}
