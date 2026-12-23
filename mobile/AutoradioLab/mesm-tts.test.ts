// Failure list for mesm-tts.ts (written before the module). No network, audio hardware or real weights: the loader, the modules and the audio are injected.
//  M1 sentences split after a title or an initial.
//  M2 the joins differ from the publisher's rule: the first lead is cut, a later lead is kept, a gap is not scaled, the last tail is cut.
//  M3 gain or a bad sample gives NaN, Infinity or a level past 1.
//  M4 an asset base on another origin, or one that climbs out of its folder, is accepted.
//  M5 the manifest names GPL code, or bytes that are not the pinned ones are used.
//  M6 a stopped or superseded turn still reaches the speaker.
//  M7 Stop, a hung load or a late failure leaves a promise hanging or unhandled.
//  M8 a missing deploy, no WebAudio or no WebAssembly reads as ready, or throws.
//  M9 the browser loader runs unverified weights, or a Phonon voice does not get the shared front end's ids.
//  M10 the browser audio overlaps chunks, or stop leaves a waiter. One shared AudioContext is kept alive across items.
//  B1 a dropped setTimeout hangs the player between sentences.
import { describe, expect, test } from 'bun:test';
import { createHash } from 'node:crypto';
import {
  MESM_ASSETS, MESM_ASSET_BASE, MesmTtsPlayer, MesmUnavailable, applyVoiceGainAndJoins, createWebAudioOutput, createWebMesmLoader,
  mesmAssetsFor, splitSentences, verifyMesmAsset, verifyMesmAssetBase, type MesmAudioOutput, type MesmEngine,
} from './mesm-tts.ts';
import { VOICES, resolveVoice } from './voice-choice.ts';

const F = 240;
const sound = (frames: number, v = 0.5) => new Float32Array(frames * F).fill(v);
const sentence = (lead: number, speech: number, tail: number) => { const y = new Float32Array((lead + speech + tail) * F); y.set(sound(speech), lead * F); return y; };
const gained = (v: number, db: number) => v * 10 ** (db / 20);
const tick = () => new Promise((r) => setTimeout(r, 0));
const never = <T>() => new Promise<T>(() => undefined);

describe('text and level', () => {
  test('M1 titles and initials do not end a sentence', () => {
    expect(splitSentences('  Dr. Smith met J. R. Tolkien.   He left! "Why?" she asked. ')).toEqual(['Dr. Smith met J. R. Tolkien.', 'He left!', '"Why?" she asked.']);
    expect(splitSentences('   ')).toEqual([]);
  });
  test('M2 joins: the first lead and the last tail stay; later leads are cut to 20 ms; earlier tails are scaled', () => {
    const v = resolveVoice('hadley');                                   // gap scale 0.496
    const out = applyVoiceGainAndJoins([sentence(10, 5, 10), sentence(10, 5, 10)], v);
    const first = 10 * F + 5 * F + Math.trunc(10 * F * 0.496);
    const second = 480 + 5 * F + 10 * F;
    expect(out.length).toBe(first + second);
    expect(out[10 * F - 1]).toBe(0);
    expect(out[10 * F]).toBeCloseTo(gained(0.5, v.gainDb), 5);
    expect(out[first + 480]).toBeCloseTo(gained(0.5, v.gainDb), 5);
  });
  test('M2 gap scale 1 (Heart) is plain concatenation', () => {
    expect(applyVoiceGainAndJoins([sentence(10, 5, 10), sentence(10, 5, 10)], resolveVoice('heart')).length).toBe(50 * F);
  });
  test('M2 a silent or tiny sentence is left as it is', () => {
    expect(applyVoiceGainAndJoins([new Float32Array(100), new Float32Array(0), new Float32Array(3 * F)], resolveVoice('wren')).length).toBe(100 + 3 * F);
  });
  test('M3 every sample is finite and within [-1, 1]; the input is not changed', () => {
    const raw = Float32Array.from([NaN, Infinity, -Infinity, 40, -40, 1.5, -1.5, 0.1]);
    const before = raw.slice();
    for (const v of VOICES) for (const s of applyVoiceGainAndJoins([raw, raw], v)) { expect(Number.isFinite(s)).toBe(true); expect(Math.abs(s)).toBeLessThanOrEqual(1); }
    expect(new Uint32Array(raw.buffer)).toEqual(new Uint32Array(before.buffer));
    expect(applyVoiceGainAndJoins([Float32Array.of(0.1)], resolveVoice('edwin'))[0]).toBeCloseTo(gained(0.1, -1.8), 6);
  });
});

describe('the self-hosted assets', () => {
  test('M4 only a same-origin folder path is accepted', () => {
    for (const ok of ['/mesm-tts/', '/static/mesm-tts/r40a3b2a/', MESM_ASSET_BASE]) expect(verifyMesmAssetBase(ok)).toBe(true);
    for (const bad of ['', '/', 'mesm-tts/', './mesm/', 'https://huggingface.co/x/', '//cdn.example/x/', '/a//b/', '/a/../b/', '/a/./b/', '/a/%2e%2e/b/', '/a\\b/', '/a/?v=1', '/a/#x', '/a', 'data:text/plain,/', '/ a/', 7, null])
      expect(verifyMesmAssetBase(bad as string)).toBe(false);
  });
  test('M5 every voice has its weights, engine, front end and notices; no eSpeak package is served', () => {
    for (const v of VOICES) {
      const paths = mesmAssetsFor(v.id).map((a) => a.path);
      expect(paths).toContain('LICENSE'); expect(paths).toContain('NOTICE'); expect(paths).toContain('v3/frontend/us.plx2');
      expect(paths).toContain(v.engine === 'heart-v3' ? 'v3/models/v3.pdn' : `voices/${v.id}.pdn`);
      if (v.engine === 'phonon') expect(paths).toContain('pv/engine/pdn.wasm');
    }
    for (const a of MESM_ASSETS) {
      expect(a.sha256).toMatch(/^[0-9a-f]{64}$/); expect(a.bytes).toBeGreaterThan(0);
      expect(a.path).not.toMatch(/^\/|:|\.\.|espeak\.mjs|phonemizer|kokoro/);
    }
    expect(new Set(MESM_ASSETS.map((a) => a.path)).size).toBe(MESM_ASSETS.length);
  });
  test('M5 wrong size or wrong hash is refused', async () => {
    const good = new TextEncoder().encode('weights');
    const asset = { path: 'x', bytes: good.length, sha256: createHash('sha256').update(good).digest('hex') };
    expect(await verifyMesmAsset(asset, good)).toBe(true);
    expect(await verifyMesmAsset(asset, new TextEncoder().encode('weightz'))).toBe(false);
    expect(await verifyMesmAsset(asset, good.slice(1))).toBe(false);
  });
});

/** An output that records what reached the speaker. */
function speaker() {
  const outputs: (MesmAudioOutput & { written: number[]; log: string[]; stopped: boolean })[] = [];
  const open = () => {
    const o = {
      written: [] as number[], log: [] as string[], stopped: false,
      write(y: Float32Array) { if (o.stopped) throw new Error('write after stop'); o.written.push(y.length); },
      async drain() { o.log.push('drain'); },
      pause() { o.log.push('pause'); }, resume() { o.log.push('resume'); },
      stop() { o.stopped = true; o.log.push('stop'); },
    };
    outputs.push(o);
    return o;
  };
  return { outputs, open };
}
const engine = (size = F): MesmEngine => ({ synth: async () => sound(size / F) });
const two = 'One thing. Another thing.';

describe('the player', () => {
  test('plays each sentence and reports ready', async () => {
    const s = speaker();
    const p = new MesmTtsPlayer({ load: async () => engine(), open: s.open });
    expect(await p.play(two, 'heart')).toBe('ended');
    expect(s.outputs[0].written).toEqual([F, F]);
    expect(s.outputs[0].log).toEqual(['drain', 'stop']);
    expect(p.report()).toEqual({ availability: 'ready', playback: 'idle', message: '' });
  });
  test('empty text neither loads nor opens audio', async () => {
    const s = speaker(); let loads = 0;
    const p = new MesmTtsPlayer({ load: async () => { loads++; return engine(); }, open: s.open });
    expect(await p.play('  ', 'heart')).toBe('ended');
    expect([loads, s.outputs.length]).toEqual([0, 0]);
  });
  test('an unknown voice plays as Heart, and a loaded voice is not loaded again', async () => {
    const s = speaker(); const asked: string[] = [];
    const p = new MesmTtsPlayer({ load: async (v) => { asked.push(v.id); return engine(); }, open: s.open });
    await p.play(two, 'nobody'); await p.play(two, 'heart'); await p.play(two, 'wren');
    expect(asked).toEqual(['heart', 'wren']);
  });
  test('M6 a second play silences the first: a slow sentence of the old turn never reaches the speaker', async () => {
    const s = speaker(); let release!: (y: Float32Array) => void;
    const slow: MesmEngine = { synth: (t) => (t.startsWith('Old') ? new Promise((r) => { release = r; }) : Promise.resolve(sound(2))) };
    const p = new MesmTtsPlayer({ load: async () => slow, open: s.open });
    const old = p.play('Old story. More of it.', 'heart');
    while (!release) await tick();
    const next = p.play('New story.', 'heart');
    release(sound(1));
    expect(await old).toBe('cancelled');
    expect(await next).toBe('ended');
    expect(s.outputs[0].written).toEqual([]); expect(s.outputs[0].stopped).toBe(true);
    expect(s.outputs[1].written).toEqual([2 * F]);
  });
  test('M6 M7 stop during a load or a synthesis that never answers settles the turn', async () => {
    for (const load of [() => never<MesmEngine>(), async () => ({ synth: () => never<Float32Array>() })]) {
      const s = speaker();
      const p = new MesmTtsPlayer({ load, open: s.open });
      const turn = p.play(two, 'heart'); await tick();
      p.stop();
      expect(await turn).toBe('cancelled');
      expect(s.outputs[0].stopped).toBe(true);
      expect(p.report().playback).toBe('idle');
    }
  });
  test('M6 stop between sentences writes nothing more', async () => {
    const s = speaker();
    const p: MesmTtsPlayer = new MesmTtsPlayer({ load: async () => ({ synth: async (t: string) => { if (t === 'Another thing.') p.stop(); return sound(1); } }), open: s.open });
    expect(await p.play(two, 'heart')).toBe('cancelled');
    expect(s.outputs[0].written).toEqual([F]);
  });
  test('pause and resume reach the output, during loading too', async () => {
    const s = speaker(); let done!: (e: MesmEngine) => void;
    const p = new MesmTtsPlayer({ load: () => new Promise((r) => { done = r; }), open: s.open });
    const turn = p.play(two, 'heart');
    p.pause(); expect(p.report().playback).toBe('paused');
    p.resume(); expect(p.report().playback).toBe('loading');
    await tick(); done(engine()); await turn;
    expect(s.outputs[0].log.slice(0, 2)).toEqual(['pause', 'resume']);
    p.pause(); p.resume(); p.stop();                                    // nothing to act on: quiet
  });
  test('M8 no audio output is unavailable and nothing is loaded', async () => {
    for (const open of [() => null, () => { throw new Error('blocked'); }]) {
      let loads = 0;
      const p = new MesmTtsPlayer({ load: async () => { loads++; return engine(); }, open });
      expect(await p.play(two, 'heart')).toBe('unavailable');
      expect([loads, p.report().availability, p.report().playback]).toEqual([0, 'unavailable', 'idle']);
    }
  });
  test('M7 M8 a failed load or synthesis is reported, never thrown, and the next play tries again', async () => {
    const s = speaker(); let n = 0;
    const p = new MesmTtsPlayer({
      load: async () => {
        n++;
        if (n === 1) throw new MesmUnavailable('not deployed');
        if (n === 2) throw new Error('corrupt');
        return n === 3 ? { synth: async () => { throw new Error('engine trap'); } } : engine();
      }, open: s.open,
    });
    expect(await p.play(two, 'heart')).toBe('unavailable');
    expect(p.report()).toEqual({ availability: 'unavailable', playback: 'idle', message: 'not deployed' });
    expect(await p.play(two, 'heart')).toBe('error');
    expect(await p.play(two, 'heart')).toBe('error');
    expect(await p.play(two, 'heart')).toBe('ended');
    expect(s.outputs.every((o) => o.stopped)).toBe(true);
  });
  test('M7 a load past its deadline is an error, and its late failure is swallowed', async () => {
    let fail!: (e: Error) => void;
    const p = new MesmTtsPlayer({ load: () => new Promise((_, r) => { fail = r; }), open: speaker().open, deadlineMs: 5 });
    expect(await p.play(two, 'heart')).toBe('error');
    fail(new Error('late')); await tick();
  });
  test('M7 an output that throws on write is an error', async () => {
    const p = new MesmTtsPlayer({ load: async () => engine(), open: () => ({ write: () => { throw new Error('device'); }, drain: async () => undefined, pause: () => undefined, resume: () => undefined, stop: () => undefined }) });
    expect(await p.play(two, 'heart')).toBe('error');
  });
  test('B1 a three-sentence item writes every sentence and finishes when setTimeout silently never fires (Exact Web drops timers)', async () => {
    const s = speaker();
    const p = new MesmTtsPlayer({ load: async () => ({ synth: async () => sound(1) }), open: s.open });
    const realSetTimeout = globalThis.setTimeout;
    const dropped: unknown[] = [];
    (globalThis as { setTimeout: typeof setTimeout }).setTimeout = ((fn: () => void) => { dropped.push(fn); return 1 as unknown as ReturnType<typeof setTimeout>; }) as typeof setTimeout;
    try {
      expect(await p.play('One thing. Another thing. Third thing.', 'heart')).toBe('ended');
      expect(s.outputs[0].written).toEqual([F, F, F]);
      expect(s.outputs[0].log).toEqual(['drain', 'stop']);
      expect(p.report()).toEqual({ availability: 'ready', playback: 'idle', message: '' });
      expect(dropped.length).toBeGreaterThan(0);                             // the deadline timers were armed and never fired: neither the yield nor the turn waited on them
    } finally {
      (globalThis as { setTimeout: typeof setTimeout }).setTimeout = realSetTimeout;
    }
  });
  test('M11 the player passes the chosen speed to synth, clamps it, and forwards live setSpeed to the output', async () => {
    const speeds: number[] = [];
    const setSpeeds: number[] = [];
    const out: MesmAudioOutput = {
      write: () => undefined, drain: async () => undefined, pause: () => undefined, resume: () => undefined, stop: () => undefined,
      setSpeed: (n) => { setSpeeds.push(n); },
    };
    let release!: (e: MesmEngine) => void;
    const p = new MesmTtsPlayer({ load: () => new Promise<MesmEngine>((r) => { release = r; }), open: () => out });
    const turn = p.play(two, 'heart', 1.5);
    await Promise.resolve();
    p.setSpeed(2.5);
    expect(setSpeeds).toContain(2.5);
    p.setSpeed(9); expect(setSpeeds[setSpeeds.length - 1]).toBe(3);
    p.setSpeed(0.1); expect(setSpeeds[setSpeeds.length - 1]).toBe(0.5);
    p.setSpeed(2.5);
    release({ synth: async (_s, speed) => { speeds.push(speed ?? -1); return sound(1); } });
    expect(await turn).toBe('ended');
    expect(speeds).toEqual([2.5, 2.5]);
    expect(setSpeeds[0]).toBe(1.5);
    const defaults: number[] = [];
    for (const s of [undefined, Number.NaN]) {
      const q = new MesmTtsPlayer({ load: async () => ({ synth: async (_t, speed) => { defaults.push(speed ?? -1); return sound(1); } }), open: () => ({ ...out, setSpeed: undefined }) });
      expect(await q.play('One.', 'heart', s)).toBe('ended');
    }
    expect(defaults).toEqual([1, 1]);
  });
});

/** A fake deploy: every pinned asset answers with its own bytes; hashing is injected, so no real weights are needed. */
function deploy(over: { missing?: string; corrupt?: string } = {}) {
  const asked: string[] = [], imported: string[] = [], speeds: number[] = [], made: { which: string; model: string; wasm: string; ids?: number[] }[] = [];
  const text = (b: Uint8Array) => new TextDecoder().decode(b);
  const env = {
    wasm: true,
    fetch: async (url: string) => {
      asked.push(url);
      const path = url.slice(MESM_ASSET_BASE.length);
      if (path === over.missing) return { ok: false, arrayBuffer: async () => new ArrayBuffer(0) };
      return { ok: true, arrayBuffer: async () => new TextEncoder().encode(path === over.corrupt ? 'tampered' : path).buffer as ArrayBuffer };
    },
    verify: async (a: { path: string }, b: Uint8Array) => text(b) === a.path,
    importModule: async (url: string): Promise<unknown> => {
      imported.push(url);
      if (url.endsWith('v3/paradee.mjs')) {
        return { loadParadee: async (o: { model: Uint8Array; wasm: Uint8Array }) => ({
          plan: async (t: string) => [{ ids: [0, t.length, 0] }, { ids: [0, 0] }],
          engine: { synth: (ids: number[], speed: number) => { speeds.push(speed); made.push({ which: 'heart', model: text(o.model), wasm: text(o.wasm), ids }); return sound(1); } },
        }) };
      }
      return {
        relaxedSimdSupported: () => false,
        createEngine: async (model: Uint8Array, o: { wasm: Uint8Array }) => ({ synth: (ids: number[], speed: number) => { speeds.push(speed); made.push({ which: 'phonon', model: text(model), wasm: text(o.wasm), ids }); return sound(2); } }),
      };
    },
  };
  return { env, asked, imported, speeds, made };
}

describe('the browser loader', () => {
  test('M9 Heart runs the verified v3 weights and SIMD engine', async () => {
    const d = deploy();
    const e = await createWebMesmLoader(d.env)(resolveVoice('heart'));
    expect((await e.synth('Hi.')).length).toBe(F);
    expect(d.made).toEqual([{ which: 'heart', model: 'v3/models/v3.pdn', wasm: 'v3/engine/pdn.wasm', ids: [0, 3, 0] }]);
    expect(d.asked.every((u) => u.startsWith('/mesm-tts/'))).toBe(true);
    expect(d.imported).toEqual(['/mesm-tts/v3/paradee.mjs']);
  });
  test('M9 a Phonon voice runs its own weights on the pv engine with the shared front end\'s ids', async () => {
    const d = deploy();
    const e = await createWebMesmLoader(d.env)(resolveVoice('maeve'));
    expect((await e.synth('Hi.')).length).toBe(2 * F);
    expect(d.made).toEqual([{ which: 'phonon', model: 'voices/maeve.pdn', wasm: 'pv/engine/pdn.wasm', ids: [0, 3, 0] }]);
  });
  test('M8 a missing asset, a bad base or no WebAssembly is unavailable and imports nothing', async () => {
    const d = deploy({ missing: 'voices/maeve.pdn' });
    await expect(createWebMesmLoader(d.env)(resolveVoice('maeve'))).rejects.toBeInstanceOf(MesmUnavailable);
    expect(d.imported).toEqual([]);
    const e = deploy();
    await expect(createWebMesmLoader(e.env, 'https://cdn.example/')(resolveVoice('heart'))).rejects.toBeInstanceOf(MesmUnavailable);
    await expect(createWebMesmLoader({ ...e.env, wasm: false })(resolveVoice('heart'))).rejects.toBeInstanceOf(MesmUnavailable);
    await expect(createWebMesmLoader({ ...e.env, fetch: async () => { throw new TypeError('offline'); } })(resolveVoice('heart'))).rejects.toBeInstanceOf(MesmUnavailable);
    expect(e.asked).toEqual([]);
  });
  test('M9 bytes that are not the pinned ones are refused before anything is imported', async () => {
    const d = deploy({ corrupt: 'v3/engine/pdn.wasm' });
    const err = await createWebMesmLoader(d.env)(resolveVoice('heart')).then(() => null, (e: Error) => e);
    expect(err).toBeInstanceOf(Error); expect(err).not.toBeInstanceOf(MesmUnavailable);
    expect(err!.message).toContain('v3/engine/pdn.wasm');
    expect(d.imported).toEqual([]);
  });
  test('M11 the browser loader passes the requested speed to the publisher engine (pitch-preserving rate)', async () => {
    const d = deploy();
    const e = await createWebMesmLoader(d.env)(resolveVoice('heart'));
    await e.synth('Hi.', 1.5);
    await e.synth('Hi.');
    expect(d.speeds).toEqual([1.5, 1]);
    const p = deploy();
    const pe = await createWebMesmLoader(p.env)(resolveVoice('maeve'));
    await pe.synth('Hi.', 2.5);
    await pe.synth('Hi.', 9);
    expect(p.speeds).toEqual([2.5, 3]);
  });
});

/** A WebAudio stand-in that records where each buffer was scheduled and which context was constructed. */
function fakeContext() {
  const sources: { at: number; duration: number; bufferDuration: number; rate: number; stopped: boolean; disconnected: boolean; onended: null | (() => void) }[] = [];
  const log: string[] = [];
  const contexts: unknown[] = [];
  class Ctx {
    currentTime = 0; destination = {};
    constructor() { contexts.push(this); }
    createBuffer(_c: number, length: number, rate: number) { return { duration: length / rate, copyToChannel: () => undefined }; }
    createBufferSource() {
      const rec = { at: 0, duration: 0, bufferDuration: 0, rate: 1, stopped: false, disconnected: false, get onended() { return s.onended; }, set onended(fn: null | (() => void)) { s.onended = fn; } };
      const s = { buffer: null as null | { duration: number }, onended: null as null | (() => void), playbackRate: { value: 1 }, connect: () => undefined,
        start: (at: number) => { rec.at = at; rec.bufferDuration = s.buffer!.duration; rec.rate = s.playbackRate.value; rec.duration = s.buffer!.duration / s.playbackRate.value; sources.push(rec); },
        stop: () => { rec.stopped = true; },
        disconnect: () => { rec.disconnected = true; } };
      return s;
    }
    async suspend() { log.push('suspend'); }
    async resume() { log.push('resume'); }
    async close() { log.push('close'); }
  }
  return { Ctx, sources, log, contexts };
}

describe('the browser audio', () => {
  test('M8 no AudioContext is no output', () => { expect(createWebAudioOutput(undefined)).toBeNull(); });
  test('M10 buffers are scheduled end to end and drain waits for the last one', async () => {
    const f = fakeContext(); const o = createWebAudioOutput(f.Ctx as never)!;
    await o.write(new Float32Array(24000)); await o.write(new Float32Array(12000)); await o.write(new Float32Array(0));
    expect(f.sources.map((s) => [s.at, s.duration])).toEqual([[0, 1], [1, 0.5]]);
    let drained = false; const d = Promise.resolve(o.drain()).then(() => { drained = true; });
    f.sources[0].onended!(); await tick(); expect(drained).toBe(false);
    f.sources[1].onended!(); await d; expect(drained).toBe(true);
  });
  test('M10 a long queue holds the writer back, pause holds only this output without suspending the shared context, and stop keeps the shared context alive', async () => {
    const f = fakeContext(); const o = createWebAudioOutput(f.Ctx as never)!;
    let done = false; const w = Promise.resolve(o.write(new Float32Array(24000 * 40))).then(() => { done = true; });
    await tick(); expect(done).toBe(false);
    o.pause();
    expect(f.sources[0].stopped).toBe(true);
    expect(f.log).toEqual(['resume']);                                        // pause never suspends the shared AudioContext
    o.resume();
    expect(f.sources.length).toBe(2);                                         // remaining audio rescheduled on resume
    expect(f.sources[1].duration).toBeCloseTo(40, 5);
    const d = o.drain(); o.stop(); await w; await d;
    expect(f.log).toEqual(['resume', 'resume']);                              // stop never closes or suspends the shared AudioContext
    expect(f.sources[1].stopped).toBe(true); expect(f.sources[1].disconnected).toBe(true);
    const next = createWebAudioOutput(f.Ctx as never)!;
    await next.write(new Float32Array(24000));
    f.sources[f.sources.length - 1].onended!();
    await next.drain();
    expect(f.contexts.length).toBe(1);                                        // one AudioContext for every output (sentences and auto-advanced items)
    expect(f.log.filter((x) => x === 'close').length).toBe(0);
    o.stop(); expect(f.sources.filter((s) => s.stopped).length).toBeGreaterThanOrEqual(2);
  });
  test('M10 pausing mid-sentence holds the unplayed tail while another output plays on the same shared context', async () => {
    const f = fakeContext();
    const o1 = createWebAudioOutput(f.Ctx as never)!;
    const ctx = f.contexts[0] as { currentTime: number };
    await o1.write(new Float32Array(24000));                                  // 1.0 s at t = 0
    ctx.currentTime = 0.4;                                                    // 0.4 s played
    o1.pause();
    await o1.write(new Float32Array(12000));                                  // written while paused: held, not started
    expect(f.sources.length).toBe(1);                                         // nothing new started while paused
    const o2 = createWebAudioOutput(f.Ctx as never)!;                         // e.g. Choir Desk Listen on the same context
    await o2.write(new Float32Array(24000));
    expect(f.sources.length).toBe(2);
    f.sources[1].onended!();
    await o2.drain();
    expect(f.sources.length).toBe(2);                                         // o1 stayed silent while o2 ran and resumed ctx
    let drained = false;
    const d1 = Promise.resolve(o1.drain()).then(() => { drained = true; });
    await tick(); expect(drained).toBe(false);
    ctx.currentTime = 2.0;
    o1.resume();
    expect(f.sources.length).toBe(4);                                         // remaining 0.6 s tail + held 0.5 s chunk
    expect(f.sources[2].at).toBeCloseTo(2.0, 5);
    expect(f.sources[2].duration).toBeCloseTo(0.6, 5);
    expect(f.sources[3].at).toBeCloseTo(2.6, 5);
    expect(f.sources[3].duration).toBeCloseTo(0.5, 5);
    f.sources[2].onended!(); await tick(); expect(drained).toBe(false);
    f.sources[3].onended!(); await d1; expect(drained).toBe(true);
  });
  test('M12 setSpeed changes live playback rate at the exact sample offset and reschedules without gaps', async () => {
    const f = fakeContext();
    const o = createWebAudioOutput(f.Ctx as never)!;
    const ctx = f.contexts[0] as { currentTime: number };
    await o.write(new Float32Array(48000), 1);                                // 2.0 s synthesized at 1x
    expect([f.sources[0].at, f.sources[0].duration, f.sources[0].rate]).toEqual([0, 2, 1]);
    ctx.currentTime = 0.5;                                                    // 0.5 s played at 1x (12000 samples)
    o.setSpeed!(2);
    expect(f.sources[0].stopped).toBe(true);
    expect(f.sources[0].onended).toBe(null);                                  // stop never triggers false completion
    expect(f.sources.length).toBe(2);
    expect(f.sources[1].at).toBeCloseTo(0.5, 5);
    expect(f.sources[1].bufferDuration).toBeCloseTo(1.5, 5);                  // 1.5 s buffer left
    expect(f.sources[1].rate).toBe(2);                                        // relative playbackRate new / synthSpeed
    expect(f.sources[1].duration).toBeCloseTo(0.75, 5);                       // wall time at 2x
    await o.write(new Float32Array(24000), 2);                                // next sentence synthesized at 2x
    expect(f.sources[2].rate).toBe(1);                                        // natural pitch, no double speed
    expect(f.sources[2].duration).toBeCloseTo(1, 5);
    expect(f.sources[2].at).toBeCloseTo(1.25, 5);                             // back-to-back after the remaining chunk
    ctx.currentTime = 1.25;
    o.setSpeed!(1);
    expect(f.sources[3].at).toBeCloseTo(1.25, 5);
    expect(f.sources[3].rate).toBeCloseTo(0.5, 5);                            // 1x over a 2x-synthesized buffer: relative 0.5
    expect(f.sources[3].bufferDuration).toBeCloseTo(1, 5);
    expect(f.sources[3].duration).toBeCloseTo(2, 5);
  });
  test('M12 pause at 2x slices the played buffer by playbackRate and resumes at the same word', async () => {
    const f = fakeContext();
    const o = createWebAudioOutput(f.Ctx as never)!;
    const ctx = f.contexts[0] as { currentTime: number };
    await o.write(new Float32Array(48000), 1);                                // 2.0 s at 1x: 2.0 s wall
    o.setSpeed!(2);                                                           // reschedules at 2x: 1.0 s wall
    expect(f.sources[1].duration).toBeCloseTo(1, 5);
    ctx.currentTime = 0.25;                                                   // 0.25 s wall at 2x = 0.5 s buffer = 12000 samples
    o.pause();
    expect(f.sources[1].stopped).toBe(true);
    await o.write(new Float32Array(12000), 2);                                // written while paused
    const drained = o.drain();
    ctx.currentTime = 1.0;
    o.resume();
    expect(f.sources[2].at).toBeCloseTo(1.0, 5);
    expect(f.sources[2].rate).toBe(2);
    expect(f.sources[2].bufferDuration).toBeCloseTo(1.5, 5);                  // 1.5 s left, not 1.75 s
    expect(f.sources[2].duration).toBeCloseTo(0.75, 5);
    expect(f.sources[3].at).toBeCloseTo(1.75, 5);
    expect(f.sources[3].rate).toBe(1);                                        // held chunk synthesized at 2x plays naturally
    expect(f.sources[3].duration).toBeCloseTo(0.5, 5);
    f.sources[2].onended!(); await tick();
    f.sources[3].onended!(); await drained;
    expect(f.sources.length).toBe(4);
  });
});
