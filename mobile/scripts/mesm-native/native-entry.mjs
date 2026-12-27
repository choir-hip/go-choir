// Built at resource-staging time with the publisher's unmodified web/v3 and
// web/pv modules into mesm.bundle.js (generated glue lives outside the
// checked asset root). Produces 24 kHz Float32 PCM from local pinned bytes.
import './polyfills.mjs';
import { loadParadee } from './v3/paradee.mjs';
import { createEngine as createPvEngine, relaxedSimdSupported } from './pv/engine/pdn.mjs';

async function createMesm(voice, speed) {
  const base = 'https://mesm.local/v3/';
  const model = __bytesFromBase64(__mesmReadBase64('/v3/models/v3.pdn'));
  const wasm = __bytesFromBase64(__mesmReadBase64('/v3/engine/pdn.wasm'));
  const heart = await loadParadee({ model, wasm, int8: 2, relaxed: false, base });
  let engine = heart.engine;
  if (voice && voice !== 'heart') {
    const pvWasm = __bytesFromBase64(__mesmReadBase64('/pv/engine/pdn.wasm'));
    const weight = __bytesFromBase64(__mesmReadBase64('/voices/' + voice + '.pdn'));
    engine = await createPvEngine(weight, { wasm: pvWasm, int8: false, relaxed: false, warmup: true });
  }
  return { heart, engine, voice: voice || 'heart', speed: speed || 1 };
}

async function synth(handle, text, rate) {
  const parts = [];
  let n = 0;
  for (const p of await handle.heart.plan(text)) {
    if (!p.ids || p.ids.length <= 2) continue;
    const y = handle.engine.synth(p.ids, rate || handle.speed || 1);
    parts.push(y);
    n += y.length;
  }
  const out = new Float32Array(n);
  let o = 0;
  for (const p of parts) { out.set(p, o); o += p.length; }
  return out;
}

async function synthBase64(handle, text, rate) {
  const y = await synth(handle, text, rate);
  const bytes = new Uint8Array(y.buffer, y.byteOffset, y.byteLength);
  let bin = '';
  for (let i = 0; i < bytes.length; i += 0x8000) {
    bin += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
  }
  return btoa(bin);
}

globalThis.MesmNative = { createMesm, synthBase64, relaxedSimdSupported };
