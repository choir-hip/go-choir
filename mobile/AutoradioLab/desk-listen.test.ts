// Listen on a Choir Desk doc (desk-listen.ts), written before it.
// Failure list:
//  L1 the words are not spoken in the listener's chosen voice.
//  L2 Stop does not end a playing turn, or one asked for before the chosen voice was read.
//  L3 a host that cannot play, has no voice files or breaks throws, or says nothing.
//  L4 the browser loader cannot import the served modules, or its file holds an `import()` the Hermes compiler (iPhone, Android) rejects.
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { deskHush, deskListen } from './desk-listen.ts';
import { browserMesmEnv, MesmTtsPlayer, MesmUnavailable, type MesmAudioOutput } from './mesm-tts.ts';
import { saveVoiceChoice } from './voice-choice.ts';
import { code } from './contract-rules.ts';

function mem() {
  const files = new Map<string, Uint8Array>();
  const fs = {
    atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
    readFile: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return b; },
  };
  return { fs, sqlite: {} } as never;
}
const REF = 'choir:desk:docs/a.md';

function rig(o: { load?: () => Promise<never>; open?: () => MesmAudioOutput | null; hold?: boolean } = {}) {
  const voices: string[] = [], said: string[] = [], log: string[] = [];
  let release!: () => void;
  const held = new Promise<void>((r) => { release = r; });
  const out: MesmAudioOutput = { write: () => undefined, drain: () => (o.hold ? held : Promise.resolve()), pause: () => undefined, resume: () => undefined, stop: () => { log.push('stop'); release(); } };
  const player = new MesmTtsPlayer({
    load: o.load ?? (async (v) => { voices.push(v.id); return { synth: async (s: string) => { said.push(s); return new Float32Array(480).fill(0.3); } }; }),
    open: o.open ?? (() => out),
  });
  return { player, voices, said, log };
}
const tick = () => new Promise((r) => setTimeout(r, 5));

describe('listening to a doc', () => {
  test('L1 the chosen voice speaks the words, then the turn ends', async () => {
    const storage = mem(), r = rig();
    await saveVoiceChoice(storage, 'maeve');
    expect(await deskListen(REF, 'One. Two.', storage, r.player)).toEqual({ state: 'ended', message: '', ref: REF });
    expect(r.voices).toEqual(['maeve']);
    expect(r.said).toEqual(['One.', 'Two.']);
  });
  test('L2 Stop ends a playing turn', async () => {
    const r = rig({ hold: true });
    const turn = deskListen(REF, 'One.', mem(), r.player);
    await tick();
    expect(deskHush(r.player)).toEqual({ state: 'stopped', message: '', ref: '' });
    expect((await turn).state).toBe('cancelled');
    expect(r.log).toContain('stop');
  });
  test('L2 Stop before the voice is read plays nothing', async () => {
    const r = rig();
    const turn = deskListen(REF, 'One.', mem(), r.player);
    deskHush(r.player);
    expect((await turn).state).toBe('cancelled');
    expect(r.voices).toEqual([]);
  });
  test('L3 no audio, no voice files and a broken engine answer plainly and never throw', async () => {
    const silent = await deskListen(REF, 'One.', mem(), rig({ open: () => null }).player);
    expect(silent.state).toBe('unavailable'); expect(silent.message).toStartWith('Listening is not available here.');
    const missing = await deskListen(REF, 'One.', mem(), rig({ load: async () => { throw new MesmUnavailable('The voice files are not here (LICENSE).'); } }).player);
    expect(missing).toEqual({ state: 'unavailable', message: 'Listening is not available here. The voice files are not here (LICENSE).', ref: REF });
    const broken = await deskListen(REF, 'One.', mem(), rig({ load: async () => { throw new Error('boom'); } }).player);
    expect(broken).toEqual({ state: 'error', message: 'The voice failed. boom', ref: REF });
  });
  test('L3 the real seams on a host with no AudioContext say unavailable', async () => {
    const v = await deskListen(REF, 'One.', mem());
    expect(v.state).toBe('unavailable');
  });
});

describe('L4 the served modules', () => {
  test('the loader imports a module by address', async () => {
    const m = (await browserMesmEnv().importModule('data:text/javascript,export const ok = 7;')) as { ok: number };
    expect(m.ok).toBe(7);
  });
  test('no import() in the code the app bundles', () => {
    for (const f of ['./mesm-tts.ts', './desk-listen.ts']) {
      const src = readFileSync(new URL(f, import.meta.url), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '').split('\n').map(code).join('\n').replaceAll("'return import(url)'", "''");   // the one inside a string is not syntax
      expect(src).not.toMatch(/\bimport\s*\(/);
    }
  });
});
