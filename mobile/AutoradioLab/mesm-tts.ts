// Speech in the browser with self-hosted mesm-tts (docs/reference/MESM-TTS.md): sentences, the publisher's joins and levels, a player whose Stop is final,
// the pinned asset list, and the two browser seams (loader, audio). Everything outside the seams is pure. One call site (desk-listen.ts); the assets are not deployed.
//
// The assets are the publisher's `web/` folder served under one same-origin path (MESM_ASSET_BASE), with LICENSE and NOTICE beside it. Heart runs on the
// v3 engine; the nine Phonon voices run on the `pv` engine. Both take their phoneme ids from the v3 front end, which needs no eSpeak NG. The publisher's own
// page feeds the pv engine from the v2 front end instead; how the Phonon voices sound on v3 ids has not been judged by ear.
// Failure list: mesm-tts.test.ts.
import { resolveVoice, type Voice } from './voice-choice.ts';

export const SAMPLE_RATE = 24000;

// ---- Text ------------------------------------------------------------------------------------------------------------

const ABBREV = /(?:^|[\s"“(])(?:Mr|Mrs|Ms|Dr|St|Jr|Sr|Prof|Rev|Gen|Gov|Sen|Rep|Capt|Lt|Col|Sgt|Adm|Mt|Ft|No|Nos|vs|etc|Inc|Ltd|Co|Corp|Bros|Jan|Feb|Mar|Apr|Jun|Jul|Aug|Sep|Sept|Oct|Nov|Dec|[A-Z]|(?:[A-Za-z]\.)+[A-Za-z])\.$/;
/** The publisher's rule (web/v3/paradee.mjs), the unit the voices were trained on. */
export function splitSentences(text: string): string[] {
  const out: string[] = [];
  for (const p of text.replace(/\s+/g, ' ').trim().split(/(?<=[.!?…]["”’')\]]*)\s+(?=[A-Z"“(\d])/)) {
    if (out.length && ABBREV.test(out[out.length - 1])) out[out.length - 1] += ' ' + p; else out.push(p);
  }
  return out.map((s) => s.trim()).filter(Boolean);
}

// ---- Joins and level (web/pv/flow.mjs and tts.py `level`) -------------------------------------------------------------

const FRAME = 240;                                             // 10 ms
const fadeIn = (i: number): number => i / (FRAME - 1);

/** [first sample of speech, end of the last speech frame]: frames within 35 dB of the loudest. Undefined when shorter than one frame. */
function edges(y: Float32Array): [number, number] | undefined {
  const db: number[] = [];
  for (let o = 0; o + FRAME <= y.length; o += FRAME) {
    let sum = 0;
    for (let i = o; i < o + FRAME; i++) sum += y[i] * y[i];
    db.push(10 * Math.log10(sum / FRAME + 1e-12));
  }
  if (!db.length) return undefined;
  const floor = db.reduce((a, b) => Math.max(a, b), -Infinity) - 35;
  return [db.findIndex((d) => d > floor) * FRAME, (db.findLastIndex((d) => d > floor) + 1) * FRAME];
}

/** One sentence of a joined text, level applied: a later sentence keeps `leadingSilenceMs` of its lead, an earlier one `trailingGapScale` of its tail.
 *  Bad samples become silence; the output is within [-1, 1]. */
function joinSentence(raw: Float32Array, index: number, last: boolean, v: Voice): Float32Array {
  let y = raw.map((s) => (Number.isFinite(s) ? s : 0));
  const e = v.trailingGapScale === 1 ? undefined : edges(y);
  if (e) {
    const lead = Math.round((v.leadingSilenceMs / 1000) * SAMPLE_RATE);
    if (index > 0 && e[0] > lead) {
      y = y.slice(e[0] - lead);
      for (let k = 0; k < FRAME && k < y.length; k++) y[k] *= fadeIn(k);
    }
    const end = edges(y)?.[1] ?? y.length;
    const keep = Math.trunc((y.length - end) * v.trailingGapScale);
    if (!last && keep < y.length - end) {
      y = y.slice(0, end + keep);
      for (let k = 0; k < FRAME && k < y.length; k++) y[y.length - 1 - k] *= fadeIn(k);
    }
  }
  const gain = 10 ** (v.gainDb / 20);
  for (let i = 0; i < y.length; i++) {
    const s = y[i] * gain, a = Math.abs(s);
    y[i] = a <= 0.9 ? s : Math.max(-1, Math.min(1, Math.sign(s) * (0.9 + 0.1 * Math.tanh((a - 0.9) / 0.1))));
  }
  return y;
}

export function applyVoiceGainAndJoins(sentences: readonly Float32Array[], v: Voice): Float32Array {
  const parts = sentences.map((y, i) => joinSentence(y, i, i === sentences.length - 1, v));
  const out = new Float32Array(parts.reduce((n, p) => n + p.length, 0));
  let o = 0;
  for (const p of parts) { out.set(p, o); o += p.length; }
  return out;
}

// ---- The assets -------------------------------------------------------------------------------------------------------

/** huggingface.co/mesmertech/mesm-tts, Apache-2.0. The sizes and SHA-256 sums below are of the files at this revision. */
export const MESM_REVISION = '40a3b2aa25ac9f1eea64b7ecb1da39891590820e';
export const MESM_ASSET_BASE = '/mesm-tts/';

export type MesmAsset = Readonly<{ path: string; bytes: number; sha256: string }>;
const asset = (path: string, bytes: number, sha256: string): MesmAsset => Object.freeze({ path, bytes, sha256 });

const SHARED: readonly MesmAsset[] = [
  asset('LICENSE', 11358, 'cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30'),
  asset('NOTICE', 1886, '1df35dd3f7517ba2932c6c56e837ed55c8bc59a4173966b341e95bc5d39c545d'),
  asset('v3/paradee.mjs', 5605, '6b964570039a01d72b3fa2fc1a3ca4d17e9ee0b0907cafb5343647797d982216'),
  asset('v3/engine/pdn.mjs', 6140, '0d48f1ccecc514cdd37fd8b2893b780838a2e19156b34555cca451ab1cc1d3fe'),
  asset('v3/engine/pdn.wasm', 208710, '365dd49e1199b20abb84dfafbc1239d1685d005fd6cac9c3ed8b2d3b8d25f609'),
  asset('v3/engine/pdn_r.wasm', 217039, 'cc76ad216722eb2f55b50e3407a2ff1263b4e6c94f7f1f2beb6a00bea5acbe12'),
  asset('v3/frontend/plx2.mjs', 19308, '396892e5b8fc1756d41603dc9387ea3106fd6046a7cd87fd02cb99207f91d8f2'),
  asset('v3/frontend/plx2_nn.wasm', 10897, '9c4e8ce5d0f93888e975ed70cf116e28c64f90a0896e5d49fa3d024000c88081'),
  asset('v3/frontend/us.plx2', 487707, 'a3e44ebb3d2c72cd6ac8cbd5b41382bfab169346486e1a44fc782718adee25ab'),
  asset('v3/frontend/misaki_lite.mjs', 24562, '0972110a5a89eda1f73f25ae0c0e8f070443cdf5be6f1daa3e2f68e2caa3f300'),
  asset('v3/frontend/misaki.js', 1568, '84072f9db03f1139448044ca2549271de1e29d9e7b43da09607cd2cc413a5e39'),
  asset('v3/frontend/espeak_chain.mjs', 1240, '5d2c1c339329c3fa9276e0e00b620ccfed1c6c36fcce001b0513b872a5798593'),  // Apache adapter the runtime imports; no eSpeak NG is served
  asset('v3/frontend/tokenizer.mjs', 864, 'f01427283e594601308c188902ac6bc132c964ab049e78dcfa9c4c57b34a0192'),
  asset('v3/frontend/tokenizer.json', 3497, '77a02c8e164413299b4b4c403b14f8e0e1c1b727db4d46a09d6327b861060a34'),
  asset('v3/models/v3.pdn', 929992, 'b851978ac240b355025d6d5279e84a2c96d3e1c052eec6d5bac17241ec8e91a0'),
];
const PHONON: readonly MesmAsset[] = [
  asset('pv/engine/pdn.mjs', 7372, '67e3fa9e6f112128d578a6ce808e2455d0968b3d7605db15b2f58e6502c15d8a'),
  asset('pv/engine/pdn.wasm', 149288, '0f30244af41ad3d707e4279e65c5b81506aea2e9abf6bd5b1a7ce2b78439590f'),
  asset('pv/engine/pdn_r.wasm', 149486, 'd3754f7ba5c249ca2fadb4aa4a96e1290cb0593f9f953a83ada1da8d8984dc9d'),
];
const weights = (id: string, sha256: string, bytes = 5753308): [string, MesmAsset] => [id, asset(`voices/${id}.pdn`, bytes, sha256)];
const WEIGHTS = new Map<string, MesmAsset>([
  weights('wren', '9a48ecf23b295d7d1c6f5f59d87bcf88fa0b8d43b88d2f04bc77530e4b6b6340'),
  weights('everly', 'a3a06359a091039a0e4a18822a93b9da7819b87e8ec8ef7be30cae32ad7b05ec'),
  weights('hadley', '585aea65fef7f6b7482b738da9810c60424c41d2ded416e558a21911ab01b4d4'),
  weights('miles', '6a7d64b949e11cc03d6997f723c6cc4c431a9d8e337efc41e0e7c796d89db54e'),
  weights('trevor', '44423ad1ebf9bbcd50fd10abc5b7718d26edecf2a7875eed0b32dfbbd4129055'),
  weights('bryony', '78e91f5027a260912d360632f7e72f5e1121b69f3a371a3b520a48c893e25c32'),
  weights('maeve', 'ae22f81f29eef92d9908fff3b57ee1a293fd3a32de558bedc8768905005b4b90'),
  weights('edwin', '504402db4acb29f69e73247a8782b13d9ef22a881de94f53c2f6802c51f5d38c', 6914412),
  weights('hugh', '4d6e7ec992c973ef097fbc08b838367160708f6f1a1ce0ddc31eef086f94e328'),
]);
export const MESM_ASSETS: readonly MesmAsset[] = [...SHARED, ...PHONON, ...WEIGHTS.values()];

export function mesmAssetsFor(voiceId: string): MesmAsset[] {
  const own = WEIGHTS.get(resolveVoice(voiceId).id);
  return own ? [...SHARED, ...PHONON, own] : [...SHARED];
}

/** An absolute folder path on this origin, spelled plainly: no scheme, host, query, escape or `..`. */
export function verifyMesmAssetBase(base: unknown): base is string {
  return typeof base === 'string' && /^\/(?:[A-Za-z0-9._~-]+\/)+$/.test(base) && !base.split('/').some((s) => s === '.' || s === '..');
}

export async function verifyMesmAsset(a: MesmAsset, bytes: Uint8Array): Promise<boolean> {
  if (bytes.byteLength !== a.bytes) return false;
  const sum = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes as Uint8Array<ArrayBuffer>));
  return [...sum].map((b) => b.toString(16).padStart(2, '0')).join('') === a.sha256;
}

// ---- The player -------------------------------------------------------------------------------------------------------

/** One loaded voice: raw 24 kHz mono audio for one sentence, before joins and level. `speed` is the pitch-preserving neural rate (0.5..3). */
export type MesmEngine = { synth(sentence: string, speed?: number): Promise<Float32Array> };
export type MesmLoader = (voice: Voice) => Promise<MesmEngine>;
export type MesmAudioOutput = {
  /** Queue after what is already queued, synthesized at `synthSpeed` (default the output's current rate). A promise holds the writer back while the queue is long. */
  write(samples: Float32Array, synthSpeed?: number): void | Promise<void>;
  /** Settles when everything queued has played, or on stop. */
  drain(): Promise<void>;
  pause(): void; resume(): void;
  /** Stops what is queued and resets its schedule, keeping a shared browser device alive for the next item. */
  stop(): void;
  /** Changes the playback rate now: scheduled audio keeps its sample offset, and later sentences use the new rate at natural pitch. */
  setSpeed?(speed: number): void;
  /** False while the browser's audio context is suspended (autoplay policy): nothing written can be heard. */
  audible?: () => boolean;
};

const clampPlayback = (speed: unknown): number => {
  const n = typeof speed === 'number' ? speed : Number(speed);
  return Number.isFinite(n) && n > 0 ? Math.min(3, Math.max(0.5, n)) : 1;
};

export type MesmAvailability = 'ready' | 'unavailable' | 'error';
export type MesmPlayback = 'idle' | 'loading' | 'playing' | 'paused';
export type MesmOutcome = 'ended' | 'cancelled' | 'unavailable' | 'error';
/** `unavailable` with an empty message: nothing has been tried yet. */
export type MesmReport = { availability: MesmAvailability; playback: MesmPlayback; message: string };

/** The speech cannot run here (not deployed, no WebAssembly, no audio), as against broke while running. */
export class MesmUnavailable extends Error { constructor(message: string) { super(message); this.name = 'MesmUnavailable'; } }

const CANCELLED = Symbol('cancelled');
type Turn = { token: number; out: MesmAudioOutput; cancel: () => void; cancelled: Promise<typeof CANCELLED>; phase: 'loading' | 'playing'; paused: boolean };
type Timer = ReturnType<typeof setTimeout>;
/** A timer if this host allows one here. Exact Web refuses timers outside an answer (background work), and speech there still plays: the
 *  deadline is then absent and the turn waits on its work and cancellation. */
function armTimer(fn: () => void, ms: number): Timer | undefined {
  try { return setTimeout(fn, ms); } catch { return undefined; }
}
function clearTimer(t: Timer | undefined): void {
  if (t === undefined) return;
  try { clearTimeout(t); } catch { /* no timer */ }
}
/** A real page task so a tap on Stop can run between sentences. Exact Web drops setTimeout timers when an answer settles, so a timer must
 *  never be the yield: the host's scheduler.yield() and a MessageChannel message are tasks it does not own. */
function yieldTask(): Promise<void> {
  const sched = (globalThis as { scheduler?: { yield?: () => Promise<void> } }).scheduler;
  if (typeof sched?.yield === 'function') {
    try {
      const p = sched.yield();
      if (p && typeof (p as Promise<void>).then === 'function') return Promise.resolve(p).then(() => undefined, () => channelYield());
      return Promise.resolve();
    } catch { /* fall through to a MessageChannel */ }
  }
  return channelYield();
}
function channelYield(): Promise<void> {
  const Channel = (globalThis as {
    MessageChannel?: new () => { port1: { onmessage: (() => void) | null; close?: () => void }; port2: { postMessage(v: unknown): void; close?: () => void } };
  }).MessageChannel;
  if (typeof Channel !== 'function') return Promise.resolve();
  try {
    return new Promise<void>((resolve) => {
      const ch = new Channel();
      ch.port1.onmessage = () => { try { ch.port1.close?.(); ch.port2.close?.(); } catch { /* gone */ } resolve(); };
      ch.port2.postMessage(0);
    });
  } catch { return Promise.resolve(); }
}

export class MesmTtsPlayer {
  private token = 0;
  private turn: Turn | null = null;
  private held: { id: string; engine: Promise<MesmEngine> } | null = null;
  private availability: MesmAvailability = 'unavailable';
  private message = '';
  private speed = 1;

  constructor(private readonly seams: { load: MesmLoader; open: () => MesmAudioOutput | null; deadlineMs?: number }) {}

  report(): MesmReport {
    return { availability: this.availability, playback: !this.turn ? 'idle' : this.turn.paused ? 'paused' : this.turn.phase, message: this.message };
  }

  /** The playback speed for this player (0.5..3, default 1). Live: an in-flight turn changes rate at once. */
  setSpeed(speed: number): void {
    const next = clampPlayback(speed);
    if (next === this.speed) return;
    this.speed = next;
    if (this.turn) { try { this.turn.out.setSpeed?.(next); } catch { /* the device is gone */ } }
  }
  pause(): void { if (this.turn) { this.turn.paused = true; try { this.turn.out.pause(); } catch { /* the device is gone */ } } }
  resume(): void { if (this.turn) { this.turn.paused = false; try { this.turn.out.resume(); } catch { /* the device is gone */ } } }
  stop(): void {
    const t = this.turn;
    this.token += 1; this.turn = null;
    if (!t) return;
    t.cancel();
    try { t.out.stop(); } catch { /* already closed */ }
  }

  /** Speaks `text`, ending whatever was speaking. Never rejects. Call it from the person's tap: the audio device opens before any wait. */
  async play(text: string, voiceId: string, speed?: number): Promise<MesmOutcome> {
    if (speed !== undefined) this.speed = clampPlayback(speed);
    this.stop();
    const sentences = splitSentences(text);
    if (!sentences.length) return 'ended';
    const v = resolveVoice(voiceId);
    let out: MesmAudioOutput | null = null;
    try { out = this.seams.open(); } catch { /* blocked */ }
    if (!out) return this.failed(new MesmUnavailable('This browser cannot play the audio.'));
    let cancel!: () => void;
    const cancelled = new Promise<typeof CANCELLED>((r) => { cancel = () => r(CANCELLED); });
    const t: Turn = { token: this.token, out, cancel, cancelled, phase: 'loading', paused: false };
    this.turn = t;
    try { out.setSpeed?.(this.speed); } catch { /* the device is gone */ }
    /** The value, or CANCELLED once this turn is over. With `ms`, a wait that runs out is a failure. */
    const wait = async <T>(p: T | Promise<T>, ms?: number): Promise<T | typeof CANCELLED> => {
      let timer: Timer | undefined;
      const late = ms === undefined ? [] : [new Promise<never>((_, reject) => {
        timer = armTimer(() => reject(new Error('The voice did not answer in time.')), ms);
      })];
      try {
        const value = await Promise.race([p, t.cancelled, ...late]);
        return t.token === this.token ? value : CANCELLED;
      } finally { clearTimer(timer); }
    };
    const deadline = this.seams.deadlineMs ?? 60_000;
    try {
      const engine = await wait(this.engine(v), deadline);
      if (engine === CANCELLED) return 'cancelled';
      this.availability = 'ready'; this.message = '';
      for (let i = 0; i < sentences.length; i++) {
        const speed = this.speed;
        const raw = await wait(engine.synth(sentences[i], speed), deadline);
        if (raw === CANCELLED) return 'cancelled';
        // no deadline: a paused queue holds the writer for as long as the listener likes
        if ((await wait(out.write(joinSentence(raw, i, i === sentences.length - 1, v), speed))) === CANCELLED) return 'cancelled';
        t.phase = 'playing';
        if ((await wait(yieldTask())) === CANCELLED) return 'cancelled';   // lets a tap on Stop in without a timer Exact would drop
      }
      return (await wait(out.drain())) === CANCELLED ? 'cancelled' : 'ended';
    } catch (e) {
      if (t.token !== this.token) return 'cancelled';
      this.held = null;                                        // load afresh next time
      return this.failed(e);
    } finally {
      if (this.turn === t) { this.turn = null; try { out.stop(); } catch { /* already closed */ } }
    }
  }

  private failed(e: unknown): MesmOutcome {
    this.availability = e instanceof MesmUnavailable ? 'unavailable' : 'error';
    this.message = e instanceof Error ? e.message : 'The voice failed.';
    return this.availability === 'unavailable' ? 'unavailable' : 'error';
  }

  /** One voice is held at a time (a Phonon voice is about 6 MB of weights). */
  private engine(v: Voice): Promise<MesmEngine> {
    if (this.held?.id === v.id) return this.held.engine;
    const engine = Promise.resolve().then(() => this.seams.load(v));
    const held = { id: v.id, engine };
    this.held = held;
    engine.catch(() => { if (this.held === held) this.held = null; });
    return engine;
  }
}

// ---- The browser seams -------------------------------------------------------------------------------------------------

export type MesmWebEnv = {
  wasm: boolean;
  /** The engine's relaxed-SIMD build may be used. */
  relaxed?: boolean;
  fetch: (url: string) => Promise<{ ok: boolean; arrayBuffer(): Promise<ArrayBuffer> }>;
  importModule: (url: string) => Promise<unknown>;
  verify?: (a: MesmAsset, bytes: Uint8Array) => Promise<boolean>;
};

/** The publisher's probe (web/v3/engine/pdn.mjs): a module whose one function uses a relaxed vector instruction. */
const RELAXED_PROBE = [0,97,115,109,1,0,0,0,1,6,1,96,1,125,1,125,3,2,1,0,4,5,1,112,1,1,1,5,3,1,0,1,7,14,2,6,109,101,109,111,114,121,2,0,1,102,0,0,10,22,1,20,1,1,123,32,0,253,19,34,1,32,1,32,1,253,133,2,253,31,0,11];

/** Imports one of the publisher's served modules by address. The call is made at run time from a string because the Hermes compiler (iPhone, Android)
 *  refuses the `import()` syntax and fails the whole app bundle, and Exact's `Function` throws; a function's own constructor still runs on the web
 *  (Exact reference, "Limits"). Only a host with an AudioContext gets this far: the player opens audio first. */
function importServed(url: string): Promise<unknown> {
  const make = (() => undefined).constructor as unknown as (arg: string, body: string) => (url: string) => Promise<unknown>;
  return make('url', 'return import(url)')(url);
}

export function browserMesmEnv(): MesmWebEnv {
  const wasm = typeof WebAssembly === 'object';
  return {
    wasm, relaxed: wasm && WebAssembly.validate(new Uint8Array(RELAXED_PROBE)),
    fetch: (url) => globalThis.fetch(url),
    importModule: importServed,
  };
}

type Pdn = { synth(ids: number[], speed: number): Float32Array };
type Paradee = {
  loadParadee(o: { model: Uint8Array; wasm: Uint8Array; int8: number; relaxed: boolean }): Promise<{ plan(text: string): Promise<{ ids: number[] }[]>; engine: Pdn }>;
};
type Phonon = { createEngine(model: Uint8Array, o: { wasm: Uint8Array; int8: boolean; relaxed: boolean; warmup: boolean }): Promise<Pdn> };

/** Fetches a voice's files from `base`, checks each against the pinned sum, then loads the publisher's runtime. The weights and engine it runs are the very bytes checked. */
export function createWebMesmLoader(env: MesmWebEnv = browserMesmEnv(), base: string = MESM_ASSET_BASE): MesmLoader {
  return async (v) => {
    if (!verifyMesmAssetBase(base)) throw new MesmUnavailable('The voice files must be served by this site.');
    if (!env.wasm) throw new MesmUnavailable('This browser has no WebAssembly.');
    const relaxed = env.relaxed === true;
    const unused = relaxed ? '/pdn.wasm' : '/pdn_r.wasm';
    const files = new Map<string, Uint8Array>();
    await Promise.all(mesmAssetsFor(v.id).filter((a) => !a.path.endsWith(unused)).map(async (a) => {
      let bytes: Uint8Array;
      try {
        const r = await env.fetch(base + a.path);
        if (!r.ok) throw new Error('not found');
        bytes = new Uint8Array(await r.arrayBuffer());
      } catch { throw new MesmUnavailable(`The voice files are not here (${a.path}).`); }
      if (!(await (env.verify ?? verifyMesmAsset)(a, bytes))) throw new Error(`A voice file is not the expected one (${a.path}).`);
      files.set(a.path, bytes);
    }));
    const wasm = (dir: string): Uint8Array => files.get(`${dir}/engine/${relaxed ? 'pdn_r' : 'pdn'}.wasm`)!;
    const load = async (path: string): Promise<unknown> => {
      try { return await env.importModule(base + path); } catch { throw new MesmUnavailable(`This page cannot load the voice (${path}).`); }
    };
    const paradee = (await load('v3/paradee.mjs')) as Paradee;
    const heart = await paradee.loadParadee({ model: files.get('v3/models/v3.pdn')!, wasm: wasm('v3'), int8: 2, relaxed });
    let pdn = heart.engine;
    if (v.engine === 'phonon') {
      const pv = (await load('pv/engine/pdn.mjs')) as Phonon;
      pdn = await pv.createEngine(files.get(`voices/${v.id}.pdn`)!, { wasm: wasm('pv'), int8: false, relaxed, warmup: true });
    }
    return {
      synth: async (sentence, speed = 1) => {
        const rate = clampPlayback(speed);
        const parts = (await heart.plan(sentence)).filter((p) => p.ids.length > 2).map((p) => pdn.synth(p.ids, rate));
        const out = new Float32Array(parts.reduce((n, p) => n + p.length, 0));
        let o = 0;
        for (const p of parts) { out.set(p, o); o += p.length; }
        return out;
      },
    };
  };
}

type WebBuffer = { duration: number; copyToChannel(samples: Float32Array, channel: number): void };
type WebSource = { buffer: WebBuffer | null; onended: (() => void) | null; connect(to: unknown): void; start(at: number, offset?: number): void; stop?: () => void; disconnect?: () => void; playbackRate?: { value: number } };
type WebContext = {
  currentTime: number; destination: unknown; state?: string;
  createBuffer(channels: number, length: number, rate: number): WebBuffer;
  createBufferSource(): WebSource;
  suspend(): Promise<void>; resume(): Promise<void>; close(): Promise<void>;
};
type WebContextCtor = new () => WebContext;

const AHEAD_S = 4;                                             // keep only ~1–2 sentences queued ahead so live speed changes transition to natural neural speech quickly

// One browser AudioContext for speech and the deck: browsers unlock it inside a real user gesture and keep it running across sentences and
// auto-advanced items. A new context per item was suspended (silent) outside a gesture and cost one per sentence. Never closed between items.
let sharedContext: WebContext | undefined;
let sharedCtor: WebContextCtor | undefined;

function audioContextCtor(): WebContextCtor | undefined {
  const g = globalThis as { AudioContext?: WebContextCtor; webkitAudioContext?: WebContextCtor };
  return typeof g.AudioContext === 'function' ? g.AudioContext : typeof g.webkitAudioContext === 'function' ? g.webkitAudioContext : undefined;
}
function contextSuspended(ctx: WebContext): boolean {
  const state = (ctx as { state?: unknown }).state;
  return state === 'suspended' || state === 'interrupted' || state === 'closed';
}
/** The one shared AudioContext, created if needed. Null where there is no AudioContext (a worker, an old browser). */
export function sharedWebAudioContext(Ctor: WebContextCtor | undefined = audioContextCtor()): WebContext | null {
  if (!Ctor) return null;
  if (sharedContext && sharedCtor === Ctor) return sharedContext;
  try {
    const ctx = new Ctor();
    sharedContext = ctx; sharedCtor = Ctor;
    return ctx;
  } catch { return null; }
}
/** True once the shared browser audio context exists and is not suspended: speech may start and is audible. */
export function webAudioAudible(): boolean {
  const Ctor = audioContextCtor();
  if (!Ctor || !sharedContext || sharedCtor !== Ctor) return false;
  return !contextSuspended(sharedContext);
}
/** Creates/resumes the shared AudioContext synchronously inside a user gesture. Returns whether audio is running now. */
export function unlockWebAudio(): boolean {
  const Ctor = audioContextCtor();
  if (!Ctor) return false;
  const ctx = sharedWebAudioContext(Ctor);
  if (!ctx) return false;
  try {
    const p = ctx.resume();
    if (p && typeof (p as Promise<void>).catch === 'function') (p as Promise<void>).catch(() => undefined);
  } catch { /* refused by the browser */ }
  return !contextSuspended(ctx);
}
/** Tests: forget the shared context so a new fake AudioContext is constructed. */
export function resetSharedWebAudioForTest(): void {
  sharedContext = undefined; sharedCtor = undefined;
}

/** WebAudio: buffers scheduled end to end on the one shared AudioContext. Pause stops and holds only this output's unplayed
 *  audio so the shared context stays running (unlock clicks, queue edits and other speakers cannot un-pause it). Stop stops its
 *  own sources and resets its schedule; it never closes the context. Null where there is no AudioContext (a worker, an old browser). */
export function createWebAudioOutput(Context: WebContextCtor | undefined = audioContextCtor()): MesmAudioOutput | null {
  if (!Context) return null;
  const ctx = sharedWebAudioContext(Context);
  if (!ctx) return null;
  const quiet = (run: () => Promise<void>): void => { try { const p = run(); p?.catch?.(() => undefined); } catch { /* gone */ } };
  quiet(() => ctx.resume());
  type Chunk = { samples: Float32Array; synthSpeed: number };
  type Scheduled = Chunk & { startAt: number; duration: number; relRate: number; source: WebSource };
  let end = 0, stopped = false, paused = false, rate = 1;
  const scheduled: Scheduled[] = [];
  const held: Chunk[] = [];
  let room: (() => void)[] = [], empty: (() => void)[] = [];
  const statsFor = (chunk: Chunk): { relRate: number; wall: number } => {
    const relRate = rate / (chunk.synthSpeed > 0 && Number.isFinite(chunk.synthSpeed) ? chunk.synthSpeed : rate);
    const wall = (chunk.samples.length / SAMPLE_RATE) / (relRate > 0 ? relRate : 1);
    return { relRate, wall };
  };
  const wallDuration = (chunk: Chunk): number => statsFor(chunk).wall;
  const aheadSeconds = (): number => {
    const playing = scheduled.length > 0 ? Math.max(0, end - ctx.currentTime) : 0;
    let queued = 0;
    for (const chunk of held) queued += wallDuration(chunk);
    return playing + queued;
  };
  const release = (): void => {
    if (stopped || (!paused && aheadSeconds() <= AHEAD_S)) room.splice(0).forEach((r) => r());
    if (stopped || (!paused && scheduled.length === 0 && held.length === 0)) empty.splice(0).forEach((r) => r());
  };
  const stopSource = (source: WebSource): void => {
    try { source.onended = null; } catch { /* gone */ }
    try { source.stop?.(); } catch { /* already ended */ }
    try { source.disconnect?.(); } catch { /* already gone */ }
  };
  /** The unplayed audio of a scheduled entry at `now`, in buffer samples after its current playback rate. */
  const remainingOf = (entry: Scheduled, now: number): Float32Array | undefined => {
    if (now <= entry.startAt) return entry.samples;
    if (now >= entry.startAt + entry.duration) return undefined;
    const playedBufferSeconds = (now - entry.startAt) * entry.relRate;
    const played = Math.min(entry.samples.length, Math.max(0, Math.floor(playedBufferSeconds * SAMPLE_RATE)));
    return played < entry.samples.length ? entry.samples.subarray(played) : undefined;
  };
  const schedule = (chunk: Chunk): void => {
    if (stopped || paused || !chunk.samples.length) return;
    const { relRate, wall } = statsFor(chunk);
    const buffer = ctx.createBuffer(1, chunk.samples.length, SAMPLE_RATE);
    buffer.copyToChannel(chunk.samples, 0);
    const source = ctx.createBufferSource();
    source.buffer = buffer;
    try { if (source.playbackRate) source.playbackRate.value = relRate; } catch { /* fixed rate */ }
    source.connect(ctx.destination);
    const at = Math.max(ctx.currentTime, end);
    end = at + wall;
    const entry: Scheduled = { samples: chunk.samples, synthSpeed: chunk.synthSpeed, startAt: at, duration: wall, relRate, source };
    scheduled.push(entry);
    source.onended = () => {
      const idx = scheduled.indexOf(entry);
      if (idx >= 0) scheduled.splice(idx, 1);
      if (scheduled.length === 0) end = 0;
      if (stopped || paused) return;
      release();
    };
    source.start(at);
  };
  const reschedule = (chunks: Chunk[]): void => {
    for (const chunk of chunks) schedule(chunk);
    release();
  };
  return {
    write(samples, synthSpeed) {
      if (stopped || !samples.length) return;
      const chunk: Chunk = { samples, synthSpeed: typeof synthSpeed === 'number' && Number.isFinite(synthSpeed) && synthSpeed > 0 ? synthSpeed : rate };
      if (paused) held.push(chunk); else schedule(chunk);
      if (aheadSeconds() > AHEAD_S) return new Promise<void>((r) => { room.push(r); });
    },
    drain: () => (stopped || (!paused && scheduled.length === 0 && held.length === 0) ? Promise.resolve() : new Promise<void>((r) => { empty.push(r); })),
    pause: () => {
      if (stopped || paused) return;
      paused = true;
      const now = ctx.currentTime;
      const remaining: Chunk[] = [];
      for (const entry of scheduled.splice(0)) {
        stopSource(entry.source);
        const left = remainingOf(entry, now);
        if (left && left.length > 0) remaining.push({ samples: left, synthSpeed: entry.synthSpeed });
      }
      end = 0;
      if (remaining.length > 0) held.unshift(...remaining);
    },
    resume: () => {
      if (stopped || !paused) return;
      paused = false;
      quiet(() => ctx.resume());
      reschedule(held.splice(0));
    },
    setSpeed: (speed) => {
      if (stopped) return;
      const next = clampPlayback(speed);
      if (next === rate) return;
      if (paused || scheduled.length === 0) { rate = next; release(); return; }
      const now = ctx.currentTime;
      const keeping: Chunk[] = [];
      for (const entry of scheduled.splice(0)) {
        stopSource(entry.source);
        const left = remainingOf(entry, now);
        if (left && left.length > 0) keeping.push({ samples: left, synthSpeed: entry.synthSpeed });
      }
      end = 0;
      rate = next;
      reschedule(keeping);
    },
    stop: () => {
      if (stopped) return;
      stopped = true; paused = false;
      for (const entry of scheduled.splice(0)) stopSource(entry.source);
      held.length = 0;
      end = 0;
      release();
    },
    audible: () => !contextSuspended(ctx),
  };
}
