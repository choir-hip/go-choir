import { createWebMesmLoader, applyVoiceGainAndJoins, splitSentences, SAMPLE_RATE, SILENT_PEAK, type MesmLoader } from '../AutoradioLab/mesm-tts.ts';
import { resolveVoice } from '../AutoradioLab/voice-catalog.ts';

let loader: MesmLoader | undefined;
export async function renderBriefing(text: string, signal: AbortSignal, load?: MesmLoader, id = 'heart') {
  signal.throwIfAborted();
  const voice = resolveVoice(id);
  const engine = await (load ?? (loader ??= createWebMesmLoader()))(voice, signal);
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
