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
//  P1 speed moves the pitch: some source's playbackRate is not 1.
//  P2 a mid-sentence speed change waits for the next sentence, restarts the sentence, clicks at the splice, or a stopped source reports completion.
//  P3 after a pause or a second change the place in the sentence drifts.
//  P4 a change during the last drain is ignored or the turn ends early, or hangs.
//  P5 a change while paused starts sound, or resume plays the old speed.
//  P6 a synth overtaken by a newer change is still played.
//  P7 an output without position/replace throws or has its audio cut.
//  P8 the old sentence moved on or played out while the new audio was made, and words are repeated or another sentence's audio is spliced in.
// Review fixes (written before the change):
//  M12 switching voices aborts the superseded pending load's signal (rapid skip) and releases the previous loaded voice engine.
//  M13 the browser loader reuses verified shared assets, modules and the shared v3 runtime across voice switches, fetching only the new voice's weights.
import { describe, expect, test } from 'bun:test';
import { createHash } from 'node:crypto';
import {
  MESM_ASSETS, MESM_ASSET_BASE, MesmTtsPlayer, MesmUnavailable, applyVoiceGainAndJoins, createWebAudioOutput, createWebMesmLoader,
  mesmAssetsFor, resetSharedWebAudioForTest, splitSentences, verifyMesmAsset, verifyMesmAssetBase, type MesmAudioOutput, type MesmEngine,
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
  test('M12 switching voices aborts a superseded load signal and releases the previous loaded voice engine', async () => {
    const signals: Record<string, AbortSignal | undefined> = {};
    const loads: string[] = [];
    let resolveMiles!: (e: MesmEngine) => void;
    const p = new MesmTtsPlayer({
      load: (v, signal) => {
        loads.push(v.id); signals[v.id] = signal;
        if (v.id === 'miles') return new Promise<MesmEngine>((r) => { resolveMiles = r; });
        return new Promise<MesmEngine>((_, reject) => { signal?.addEventListener('abort', () => reject(new Error('aborted'))); });
      },
      open: speaker().open,
    });
    const first = p.play(two, 'heart');
    await tick();
    expect(loads).toEqual(['heart']);
    expect(signals.heart?.aborted).toBe(false);
    const second = p.play(two, 'miles');
    expect(signals.heart?.aborted).toBe(true);
    expect(await first).toBe('cancelled');
    resolveMiles(engine());
    expect(await second).toBe('ended');
    expect(loads).toEqual(['heart', 'miles']);
    const released: string[] = [];
    const rp = new MesmTtsPlayer({ load: async (v) => ({ synth: async () => sound(1), release: () => { released.push(v.id); } }), open: speaker().open });
    expect(await rp.play(two, 'heart')).toBe('ended');
    expect(await rp.play(two, 'wren')).toBe('ended');
    await tick();
    expect(released).toEqual(['heart']);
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
  test('M11 the player passes the chosen speed to synth and clamps it', async () => {
    const speeds: number[] = [];
    const out: MesmAudioOutput = { write: () => undefined, drain: async () => undefined, pause: () => undefined, resume: () => undefined, stop: () => undefined };
    for (const [set, want] of [[2.5, 2.5], [9, 3], [0.1, 0.5]]) {
      let release!: (e: MesmEngine) => void;
      const p = new MesmTtsPlayer({ load: () => new Promise<MesmEngine>((r) => { release = r; }), open: () => out });
      const turn = p.play(two, 'heart', 1.5);
      await Promise.resolve();
      p.setSpeed(set);                                                        // while the voice is still loading
      release({ synth: async (_s, speed) => { speeds.push(speed ?? -1); return sound(1); } });
      expect(await turn).toBe('ended');
      expect(speeds.splice(0)).toEqual([want, want]);
    }
    for (const s of [undefined, Number.NaN]) {
      const q = new MesmTtsPlayer({ load: async () => ({ synth: async (_t, speed) => { speeds.push(speed ?? -1); return sound(1); } }), open: () => out });
      expect(await q.play('One.', 'heart', s)).toBe('ended');
    }
    expect(speeds).toEqual([1, 1]);
  });
  test('P7 an output without position or replace plays on through speed changes, mid-sentences and during drain', async () => {
    let finish!: () => void;
    const written: number[] = [], log: string[] = [], speeds: number[] = [];
    const out: MesmAudioOutput = {
      write: (y) => { written.push(y.length); }, drain: () => new Promise<void>((r) => { finish = r; }),
      pause: () => undefined, resume: () => undefined, stop: () => { log.push('stop'); },
    };
    const p = new MesmTtsPlayer({
      load: async () => ({ synth: async (_t, speed) => { speeds.push(speed!); if (speeds.length === 2) await never(); return sound(1); } }), open: () => out,
    });
    let outcome = '';
    const turn = p.play(two, 'heart').then((o) => { outcome = o; });
    await until(() => speeds.length === 2);
    p.setSpeed(2);                                                            // while the second sentence is being made
    await until(() => written.length === 2 && finish !== undefined);
    p.setSpeed(1.5);
    await tick();
    expect(outcome).toBe('');
    expect(log).toEqual([]);                                                  // not cut while still sounding
    finish();
    await turn;
    expect(outcome).toBe('ended');
    expect(written).toEqual([F, F]);
    expect(speeds).toEqual([1, 1, 2]);
  });
});

async function until(done: () => boolean): Promise<void> {
  for (let n = 0; n < 200 && !done(); n++) await tick();
  expect(done()).toBe(true);
}

/** A fake deploy: every pinned asset answers with its own bytes; hashing is injected, so no real weights are needed. */
function deploy(over: { missing?: string; corrupt?: string } = {}) {
  const asked: string[] = [], imported: string[] = [], speeds: number[] = [], made: { which: string; model: string; wasm: string; ids?: number[] }[] = [];
  let paradeeLoads = 0;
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
        return { loadParadee: async (o: { model: Uint8Array; wasm: Uint8Array }) => {
          paradeeLoads += 1;
          return {
            plan: async (t: string) => [{ ids: [0, t.length, 0] }, { ids: [0, 0] }],
            engine: { synth: (ids: number[], speed: number) => { speeds.push(speed); made.push({ which: 'heart', model: text(o.model), wasm: text(o.wasm), ids }); return sound(1); } },
          };
        } };
      }
      return {
        relaxedSimdSupported: () => false,
        createEngine: async (model: Uint8Array, o: { wasm: Uint8Array }) => ({ synth: (ids: number[], speed: number) => { speeds.push(speed); made.push({ which: 'phonon', model: text(model), wasm: text(o.wasm), ids }); return sound(2); } }),
      };
    },
  };
  return { env, asked, imported, speeds, made, paradeeLoads: () => paradeeLoads };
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
  test('M13 the loader reuses shared assets, modules and the v3 runtime across voice switches', async () => {
    const d = deploy();
    const loader = createWebMesmLoader(d.env);
    const heart = await loader(resolveVoice('heart'));
    await heart.synth('Hi.');
    const maeve = await loader(resolveVoice('maeve'));
    await maeve.synth('Hi.');
    const heartAgain = await loader(resolveVoice('heart'));
    await heartAgain.synth('Hi.');
    expect(d.paradeeLoads()).toBe(1);
    expect(d.imported.filter((u) => u.endsWith('v3/paradee.mjs')).length).toBe(1);
    expect(d.imported.filter((u) => u.endsWith('pv/engine/pdn.mjs')).length).toBe(1);
    expect(d.asked.filter((u) => u.endsWith('v3/models/v3.pdn')).length).toBe(1);
    expect(d.asked.filter((u) => u.endsWith('voices/maeve.pdn')).length).toBe(1);
    expect(d.asked.some((u) => u.endsWith('voices/heart.pdn'))).toBe(false);
    maeve.release?.();
    await expect(maeve.synth('Hi.')).rejects.toThrow();
    const hd = deploy();
    await createWebMesmLoader(hd.env)(resolveVoice('heart'));
    expect(hd.asked.every((u) => !u.includes('/pv/') && !u.includes('/voices/'))).toBe(true);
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
  test('M13 concurrent voice loads deduplicate in-flight shared/phonon fetches and aborting skips/drops Phonon WASM heaps', async () => {
    let releaseShared!: () => void;
    const sharedGate = new Promise<void>((r) => { releaseShared = r; });
    let verifyCount = 0;
    const d = deploy();
    const loader = createWebMesmLoader({
      ...d.env,
      fetch: async (url, init) => {
        if (url.includes('/v3/') || url.includes('/pv/')) await sharedGate;
        return d.env.fetch(url, init);
      },
      verify: async (a, bytes) => { verifyCount += 1; return d.env.verify!(a, bytes); },
    });
    const p1 = loader(resolveVoice('maeve'));
    const p2 = loader(resolveVoice('miles'));
    releaseShared();
    const [e1, e2] = await Promise.all([p1, p2]);
    expect((await e1.synth('Hi.')).length).toBe(2 * F);
    expect((await e2.synth('Hi.')).length).toBe(2 * F);
    expect(d.asked.filter((u) => u.endsWith('v3/models/v3.pdn')).length).toBe(1);
    expect(d.asked.filter((u) => u.endsWith('pv/engine/pdn.wasm')).length).toBe(1);
    expect(d.asked.filter((u) => u.endsWith('voices/maeve.pdn')).length).toBe(1);
    expect(d.asked.filter((u) => u.endsWith('voices/miles.pdn')).length).toBe(1);
    // Shared + phonon assets verified once, plus 2 voice weights
    expect(verifyCount).toBe(d.asked.length);

    // Abort while heartRuntime is pending: never invokes pv.createEngine
    let releaseParadee!: () => void;
    const paradeeGate = new Promise<void>((r) => { releaseParadee = r; });
    let phononCreates = 0;
    const d2 = deploy();
    const loader2 = createWebMesmLoader({
      ...d2.env,
      importModule: async (url) => {
        const mod = (await d2.env.importModule(url)) as Record<string, unknown>;
        if (url.endsWith('paradee.mjs')) {
          const orig = mod.loadParadee as (...a: unknown[]) => Promise<unknown>;
          return { ...mod, loadParadee: async (...a: unknown[]) => { await paradeeGate; return orig(...a); } };
        }
        if (url.endsWith('pv/engine/pdn.mjs')) {
          const orig = mod.createEngine as (...a: unknown[]) => Promise<unknown>;
          return { ...mod, createEngine: async (...a: unknown[]) => { phononCreates += 1; return orig(...a); } };
        }
        return mod;
      },
    });
    const ac1 = new AbortController();
    const cancelledDuringHeart = loader2(resolveVoice('maeve'), ac1.signal);
    await tick(); await tick();
    ac1.abort();
    await expect(cancelledDuringHeart).rejects.toBeInstanceOf(MesmUnavailable);
    releaseParadee();
    await tick(); await tick();
    expect(phononCreates).toBe(0);

    // Abort while pv.createEngine is pending: rejects with MesmUnavailable instead of returning an orphaned engine
    let releaseCreate!: () => void;
    const createGate = new Promise<void>((r) => { releaseCreate = r; });
    let enteredCreate!: () => void;
    const inCreate = new Promise<void>((r) => { enteredCreate = r; });
    const d3 = deploy();
    const loader3 = createWebMesmLoader({
      ...d3.env,
      importModule: async (url) => {
        const mod = (await d3.env.importModule(url)) as Record<string, unknown>;
        if (url.endsWith('pv/engine/pdn.mjs')) {
          const orig = mod.createEngine as (...a: unknown[]) => Promise<unknown>;
          return { ...mod, createEngine: async (...a: unknown[]) => { enteredCreate(); await createGate; return orig(...a); } };
        }
        return mod;
      },
    });
    const ac2 = new AbortController();
    const cancelledDuringCreate = loader3(resolveVoice('maeve'), ac2.signal);
    await inCreate;
    ac2.abort();
    releaseCreate();
    await expect(cancelledDuringCreate).rejects.toBeInstanceOf(MesmUnavailable);
  });
});

/** A WebAudio stand-in that records where each buffer was scheduled and which context was constructed. */
function fakeContext() {
  const sources: { at: number; duration: number; data: Float32Array; playbackRate: { value: number }; stopped: boolean; disconnected: boolean; onended: null | (() => void) }[] = [];
  const log: string[] = [];
  const contexts: unknown[] = [];
  class Ctx {
    currentTime = 0; destination = {};
    constructor() { contexts.push(this); }
    createBuffer(_c: number, length: number, rate: number) {
      const b = { duration: length / rate, data: new Float32Array(length), copyToChannel: (y: Float32Array) => { b.data = y.slice(); } };
      return b;
    }
    createBufferSource() {
      const rec = { at: 0, duration: 0, data: new Float32Array(0), playbackRate: { value: 1 }, stopped: false, disconnected: false, get onended() { return s.onended; }, set onended(fn: null | (() => void)) { s.onended = fn; } };
      const s = { buffer: null as null | { duration: number; data: Float32Array }, onended: null as null | (() => void), playbackRate: { value: 1 }, connect: () => undefined,
        start: (at: number) => { rec.at = at; rec.data = s.buffer!.data; rec.playbackRate = s.playbackRate; rec.duration = s.buffer!.duration / s.playbackRate.value; sources.push(rec); },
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
});

/** A player on the real browser output over a fake context. The voice says any sentence in `4 / speed` seconds, filled with `speed / 10`. */
function live(o: { gate?: (speed: number, call: number) => Promise<void> | void } = {}) {
  resetSharedWebAudioForTest();
  const f = fakeContext();
  const calls: [string, number][] = [];
  const player = new MesmTtsPlayer({
    load: async () => ({ synth: async (t: string, speed = 1) => {
      calls.push([t, speed]);
      await o.gate?.(speed, calls.length);
      return new Float32Array(Math.round((4 * 24000) / speed)).fill(speed / 10);
    } }),
    open: () => createWebAudioOutput(f.Ctx as never),
  });
  const ctx = (): { currentTime: number } => f.contexts[0] as { currentTime: number };
  const end = (i: number): void => { f.sources[i].onended?.(); };
  const rates = (): number[] => [...new Set(f.sources.map((s) => s.playbackRate.value))];
  return { ...f, calls, player, ctx, end, rates };
}
const one = 'Only thing.';
const level = gained(1, resolveVoice('heart').gainDb);                       // heart's gain on a full-scale sample

describe('constant pitch', () => {
  test('P1 P2 a change mid-sentence says it again at the new speed from the same place, fades in, and re-synthesizes what follows', async () => {
    const h = live();
    const turn = h.player.play(two, 'heart');
    await until(() => h.sources.length === 2);                                // sentence 1 (4 s) and 2 queued
    h.ctx().currentTime = 1;                                                  // a quarter of sentence 1
    h.player.setSpeed(2);
    await until(() => h.sources.length === 4);
    expect(h.calls.slice(2)).toEqual([['One thing.', 2], ['Another thing.', 2]]);
    for (const s of h.sources.slice(0, 2)) expect([s.stopped, s.disconnected, s.onended]).toEqual([true, true, null]);
    const [, , tail, after] = h.sources;
    expect([tail.at, tail.duration]).toEqual([1, 1.5]);                       // three quarters of a 2 s sentence
    expect(tail.data[0]).toBe(0);
    expect(tail.data[120]).toBeCloseTo(0.2 * level * 0.5, 5);
    expect(tail.data[240]).toBeCloseTo(0.2 * level, 5);
    expect([after.at, after.duration]).toEqual([2.5, 2]);
    expect(after.data[0]).toBeCloseTo(0.2 * level, 5);
    expect(h.rates()).toEqual([1]);
    h.end(2); h.end(3);
    expect(await turn).toBe('ended');
  });
  test('P1 P3 every speed plays at rate 1, and the place in the sentence is kept over changes and a pause', async () => {
    const h = live();
    const turn = h.player.play(one, 'heart', 0.5);                            // 8 s
    await until(() => h.sources.length === 1);
    h.ctx().currentTime = 2;                                                  // 0.25
    h.player.setSpeed(1);                                                     // 4 s: 3 s left
    await until(() => h.sources.length === 2);
    expect(h.sources[1].duration).toBeCloseTo(3, 4);
    h.ctx().currentTime = 3;                                                  // 0.25 + 0.25
    h.player.setSpeed(2);                                                     // 2 s: 1 s left
    await until(() => h.sources.length === 3);
    expect(h.sources[2].duration).toBeCloseTo(1, 4);
    h.ctx().currentTime = 3.2;                                                // 0.6
    h.player.pause(); h.ctx().currentTime = 10; h.player.resume();
    expect(h.sources[3].duration).toBeCloseTo(0.8, 4);
    h.ctx().currentTime = 10.2;                                               // 0.7
    h.player.setSpeed(3);                                                     // 4/3 s: 0.4 s left
    await until(() => h.sources.length === 5);
    expect(h.sources[4].duration).toBeCloseTo(0.4, 4);
    h.player.setSpeed(1.5);
    await until(() => h.sources.length === 6);
    expect(h.sources[5].duration).toBeCloseTo(0.8, 4);
    expect(h.calls.map((c) => c[1])).toEqual([0.5, 1, 2, 3, 1.5]);
    expect(h.rates()).toEqual([1]);
    h.end(5);
    expect(await turn).toBe('ended');
  });
  test('P4 a change during the final drain says the rest again and then ends', async () => {
    const h = live();
    let outcome = '';
    const turn = h.player.play(one, 'heart').then((o) => { outcome = o; });
    await until(() => h.sources.length === 1);
    await tick(); await tick();                                               // now draining
    h.ctx().currentTime = 2;
    h.player.setSpeed(2);
    await until(() => h.sources.length === 2);
    await tick();
    expect(outcome).toBe('');
    expect(h.sources[1].duration).toBeCloseTo(1, 4);
    h.end(1);
    await turn;
    expect(outcome).toBe('ended');
  });
  test('P5 a change while paused stays silent, and resume speaks at the new speed', async () => {
    const h = live();
    const turn = h.player.play(two, 'heart');
    await until(() => h.sources.length === 2);
    h.ctx().currentTime = 2;
    h.player.pause();
    h.player.setSpeed(2);
    await until(() => h.calls.length === 4);
    await tick();
    expect(h.sources.length).toBe(2);
    expect(h.player.report().playback).toBe('paused');
    h.ctx().currentTime = 9;
    h.player.resume();
    expect(h.sources.length).toBe(4);
    expect([h.sources[2].at, h.sources[2].duration, h.sources[3].duration]).toEqual([9, 1, 2]);
    expect(h.sources[2].data[240]).toBeCloseTo(0.2 * level, 5);
    expect(h.rates()).toEqual([1]);
    h.end(2); h.end(3);
    expect(await turn).toBe('ended');
  });
  test('P6 a synth overtaken by a newer change is never played', async () => {
    let late!: () => void;
    const h = live({ gate: (speed) => (speed === 2 ? new Promise<void>((r) => { late = r; }) : undefined) });
    const turn = h.player.play(one, 'heart');
    await until(() => h.sources.length === 1);
    h.ctx().currentTime = 1;
    h.player.setSpeed(2);
    await until(() => h.calls.length === 2);
    expect(h.sources[0].stopped).toBe(false);                                 // the old audio runs on while the new is made
    h.player.setSpeed(1.25);
    await until(() => h.sources.length === 2);
    late();
    await tick(); await tick();
    expect(h.sources.length).toBe(2);
    expect(h.sources[1].data[240]).toBeCloseTo(0.125 * level, 5);
    h.end(1);
    expect(await turn).toBe('ended');
  });
  test('P8 playback that moves into the next sentence while the voice works is redone for that sentence', async () => {
    const h: ReturnType<typeof live> = live({ gate: (_s, call) => { if (call === 3) h.ctx().currentTime = 5; } });
    const turn = h.player.play(two, 'heart');
    await until(() => h.sources.length === 2);
    h.ctx().currentTime = 3.9;
    h.player.setSpeed(2);
    await until(() => h.sources.length === 3);
    expect(h.calls.slice(2)).toEqual([['One thing.', 2], ['Another thing.', 2]]);
    expect([h.sources[2].at, h.sources[2].duration]).toEqual([5, 1.5]);       // 1 s into 4 s is a quarter
    h.end(2);
    expect(await turn).toBe('ended');
  });
  test('P8 playback that ran out while the voice worked is not repeated', async () => {
    const h: ReturnType<typeof live> = live({ gate: (_s, call) => { if (call === 2) h.ctx().currentTime = 5; } });
    const turn = h.player.play(one, 'heart');
    await until(() => h.sources.length === 1);
    h.ctx().currentTime = 3.9;
    h.player.setSpeed(2);
    await until(() => h.calls.length === 2);
    await tick(); await tick();
    expect(h.sources.length).toBe(1);
    h.end(0);
    expect(await turn).toBe('ended');
  });
  test('P2 P3 the output reports its place with or without meta, and replace keeps pause, wakes the writer and reports no completion', async () => {
    resetSharedWebAudioForTest();
    const f = fakeContext(); const o = createWebAudioOutput(f.Ctx as never)!;
    const ctx = f.contexts[0] as { currentTime: number };
    expect(o.position!()).toBeNull();
    await o.write(new Float32Array(24000));
    ctx.currentTime = 0.5;
    expect(o.position!()).toEqual({ sentence: 0, fraction: 0.5 });
    let room = false;
    const w = Promise.resolve(o.write(new Float32Array(24000 * 8), { sentence: 1, totalSamples: 24000 * 10, offsetSamples: 24000 * 2 })).then(() => { room = true; });
    ctx.currentTime = 2;
    expect(o.position!()).toEqual({ sentence: 1, fraction: 0.3 });            // 2 s offset + 1 s played of 10 s
    o.pause();
    expect(o.position!()).toEqual({ sentence: 1, fraction: 0.3 });
    o.replace!();
    await w;
    expect(room).toBe(true);
    expect(o.position!()).toBeNull();
    await o.write(new Float32Array(100), { sentence: 2, totalSamples: 100, offsetSamples: 0 });
    expect(f.sources.length).toBe(2);                                         // still paused: held, not started
    o.resume();
    expect(f.sources.length).toBe(3);
    expect(f.sources.slice(0, 2).map((s) => s.onended)).toEqual([null, null]);
    o.stop();
    expect(o.position!()).toBeNull();
  });
});
