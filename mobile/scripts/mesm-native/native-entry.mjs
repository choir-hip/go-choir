// Built at resource-staging time with the publisher's unmodified web/v3 and
// web/pv modules into mesm.bundle.js (generated glue lives outside the
// checked asset root). Produces 24 kHz Float32 PCM from local pinned bytes.
//
// One shared JS context/runtime: the Heart v3 front end/engine is created once
// for every voice; each installed Phonon voice gets one engine lazily. This
// matches mesm-tts.ts and avoids duplicating the Heart engine per voice.
import './polyfills.mjs';
import { loadParadee } from './v3/paradee.mjs';
import { createEngine as createPvEngine, relaxedSimdSupported } from './pv/engine/pdn.mjs';

let heartRuntime = null;
const pvEngines = new Map();

async function ensureHeart() {
  if (!heartRuntime) {
    const base = 'https://mesm.local/v3/';
    const model = __bytesFromBase64(__mesmReadBase64('/v3/models/v3.pdn'));
    const wasm = __bytesFromBase64(__mesmReadBase64('/v3/engine/pdn.wasm'));
    const p = loadParadee({ model, wasm, int8: 2, relaxed: false, base });
    heartRuntime = p;
    p.catch(() => { if (heartRuntime === p) heartRuntime = null; });
  }
  return heartRuntime;
}

async function engineFor(voice) {
  const heart = await ensureHeart();
  if (!voice || voice === 'heart') return heart.engine;
  let p = pvEngines.get(voice);
  if (!p) {
    p = (async () => {
      const pvWasm = __bytesFromBase64(__mesmReadBase64('/pv/engine/pdn.wasm'));
      const weight = __bytesFromBase64(__mesmReadBase64('/voices/' + voice + '.pdn'));
      // JavaScriptCore has no V8-style tier-up to warm in effect here; the dummy warmup synthesis only doubles cold Phonon load.
      return createPvEngine(weight, { wasm: pvWasm, int8: false, relaxed: false, warmup: false });
    })();
    pvEngines.set(voice, p);
    p.catch(() => { if (pvEngines.get(voice) === p) pvEngines.delete(voice); });
  }
  return p;
}

async function synth(voice, text, rate) {
  const heart = await ensureHeart();
  const engine = await engineFor(voice);
  const parts = [];
  let n = 0;
  for (const p of await heart.plan(text)) {
    if (!p.ids || p.ids.length <= 2) continue;
    const y = engine.synth(p.ids, rate || 1);
    parts.push(y);
    n += y.length;
  }
  if (n === 0) return new Float32Array(0);
  const out = new Float32Array(n);
  let o = 0;
  for (const p of parts) { out.set(p, o); o += p.length; }
  return out;
}

async function synthBase64(voice, text, rate) {
  const y = await synth(voice, text, rate);
  if (y.length === 0) return '';
  const bytes = new Uint8Array(y.buffer, y.byteOffset, y.byteLength);
  let bin = '';
  for (let i = 0; i < bytes.length; i += 0x8000) {
    bin += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
  }
  return btoa(bin);
}

globalThis.MesmNative = {
  synthBase64,
  relaxedSimdSupported,
  engineCount: () => pvEngines.size + (heartRuntime ? 1 : 0),
};
