// Failure list for voice-choice.ts (written before the module):
//  V1 the catalog is not the publisher's ten voices, or a gain or join setting differs from voices.json.
//  V2 an unknown, garbled or prototype-named id picks something other than Heart, or throws.
//  V3 an absent, corrupt, wrong-shaped or unreadable file is anything but Heart.
//  V4 an unknown id is written to disk, or a failed write is reported as saved.
//  V5 a save or a read that began before a sign-out lands in the next account.
//  V6 two quick choices land out of order and the first one wins.
//  V7 the wipe leaves the file, or swallows a removal that did not happen.
//  V8 sign-out does not know the file.
//  V9 a script's speaker override picks an unknown voice, or a speaker named like an object property picks a garbage one.
// Settings picker (written before it):
//  V10 the picker leaves a voice out, or marks none or more than one as chosen.
//  V11 choosing one of the ten does not persist, or the next look does not show it.
//  V12 an unknown id or a failed write changes the choice, or says nothing.
//  V13 sign-out leaves the choice.
//  V14 Settings does not draw the section, or does not ask again after a choice or a sign-out.
// Natural multi-voice rotation (written before the change):
//  V19 the DJ cast is not the frozen ten-voice order starting on Heart, or the compact cast is not its four-voice subset.
//  V20 NATIVE_VOICE_MAP does not cover every catalog voice with one distinct Kokoro id and Android slot each.
//  V21 pickSegmentVoice repeats the previous voice, fails to rotate opening/transition into story, ignores script overrides or explicit pins, or breaks on corrupt preferences.
//  V22 preference is not auto by default and after sign-out/wipe, or a pinned voice is not returned by preference/currentVoiceId/loadVoiceChoice.
//  V23 the Settings picker's row 0 is not Natural rotation (selected by default), or choosing it does not return to rotation with a Heart sample.
// Review fixes (written before the change):
//  V24 the Natural rotation subtitle is not truthful for the active tier: ten voices on full, four on compact, one (Heart) on data saver/2g.
import { describe, expect, test } from 'bun:test';
import { nextGeneration } from './api.ts';
import { WIPES, wipeAll, wipedPaths } from './account.ts';
import {
  AUTO_VOICE_ID, COMPACT_ROTATION_CAST, DEFAULT_VOICE_ID, DJ_ROTATION_CAST, NATIVE_VOICE_MAP, VOICE_CHOICE_FILE, VOICES,
  currentVoiceId, currentVoicePreference, ensureVoiceChoice, forgetVoiceChoice, loadVoiceChoice, loadVoicePreference, pickSegmentVoice,
  resolveSpeakerVoice, resolveVoice, saveVoiceChoice, wipeVoiceChoice, voicePickerChoose, voicePickerView, voiceSampleLine,
} from './voice-choice.ts';
import { readFileSync } from 'node:fs';

function mem() {
  const files = new Map<string, Uint8Array>();
  const fs = {
    atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
    readFile: async (p: string) => { const b = files.get(p); if (!b) throw new Error('ENOENT'); return b; },
    stat: async (p: string) => { if (!files.has(p)) throw new Error('ENOENT'); return { size: 1, modifiedMs: 0 }; },
    rm: async (p: string) => { if (!files.delete(p)) throw new Error('ENOENT'); },
  };
  return { files, fs, storage: { fs, sqlite: {} } as never };
}
const bytes = (s: string) => new TextEncoder().encode(s);

describe('the voice catalog', () => {
  test('V1 ten voices with the publisher\'s levels and joins', () => {
    expect(VOICES.map((v) => [v.id, v.label, v.accent, v.engine, v.gainDb, v.trailingGapScale])).toEqual([
      ['heart', 'Heart', 'us', 'heart-v3', 2.4, 1],
      ['wren', 'Wren', 'us', 'phonon', 1.4, 0.787],
      ['everly', 'Everly', 'us', 'phonon', 1.7, 0.741],
      ['hadley', 'Hadley', 'us', 'phonon', 2.2, 0.496],
      ['miles', 'Miles', 'us', 'phonon', 2.8, 0.597],
      ['trevor', 'Trevor', 'us', 'phonon', 1.2, 0.905],
      ['bryony', 'Bryony', 'uk', 'phonon', 0.1, 0.75],
      ['maeve', 'Maeve', 'uk', 'phonon', 1.4, 0.756],
      ['edwin', 'Edwin', 'uk', 'phonon', -1.8, 0.92],
      ['hugh', 'Hugh', 'uk', 'phonon', -1.8, 0.898],
    ]);
    for (const v of VOICES) expect([v.sampleRateHz, v.leadingSilenceMs, v.multiVoiceReady]).toEqual([24000, 20, true]);
    expect(DEFAULT_VOICE_ID).toBe('heart');
    expect(Object.isFrozen(VOICES) && VOICES.every(Object.isFrozen)).toBe(true);
  });
  test('V2 anything unknown resolves to Heart', () => {
    for (const id of ['', 'Wren', 'nobody', '__proto__', 'constructor', 'toString', null, undefined, 7, {}, ['wren']]) expect(resolveVoice(id).id).toBe('heart');
    expect(resolveVoice('hugh').id).toBe('hugh');
  });
});

describe('the kept choice', () => {
  test('V3 absent, corrupt, unknown or unreadable is Heart and auto preference', async () => {
    expect(await loadVoiceChoice(undefined)).toBe('heart');
    expect(await loadVoicePreference(undefined)).toBe('auto');
    expect(await loadVoiceChoice(mem().storage)).toBe('heart');
    expect(await loadVoicePreference(mem().storage)).toBe('auto');
    for (const text of ['', 'not json', 'null', '[]', '"wren"', '{}', '{"v":1}', '{"v":2,"voice":"wren"}', '{"v":1,"voice":"nobody"}', '{"v":1,"voice":7}']) {
      const m = mem(); m.files.set(VOICE_CHOICE_FILE, bytes(text));
      expect(await loadVoiceChoice(m.storage)).toBe('heart');
      expect(await loadVoicePreference(m.storage)).toBe('auto');
    }
    const auto = mem(); auto.files.set(VOICE_CHOICE_FILE, bytes('{"v":1,"voice":"auto"}'));
    expect(await loadVoicePreference(auto.storage)).toBe('auto');
    expect(await loadVoiceChoice(auto.storage)).toBe('heart');
  });
  test('V4 a choice round-trips; an unknown id and a failed write are refused', async () => {
    const m = mem();
    expect(await saveVoiceChoice(m.storage, 'auto')).toBe(true);
    expect(await loadVoicePreference(m.storage)).toBe('auto');
    expect(await loadVoiceChoice(m.storage)).toBe('heart');
    expect(currentVoicePreference()).toBe('auto');
    expect(currentVoiceId()).toBe('heart');
    expect(await saveVoiceChoice(m.storage, 'maeve')).toBe(true);
    expect(await loadVoiceChoice(m.storage)).toBe('maeve');
    expect(await loadVoicePreference(m.storage)).toBe('maeve');
    expect(await saveVoiceChoice(m.storage, 'nobody')).toBe(false);
    expect(await loadVoiceChoice(m.storage)).toBe('maeve');
    expect(await saveVoiceChoice(undefined, 'maeve')).toBe(false);
    m.fs.atomicWriteFile = async () => { throw new Error('disk full'); };
    expect(await saveVoiceChoice(m.storage, 'wren')).toBe(false);
  });
  test('V5 a save from before a sign-out is refused or removed, and a read from before it answers Heart', async () => {
    const m = mem();
    const stale = saveVoiceChoice(m.storage, 'wren'); nextGeneration();
    expect(await stale).toBe(false);
    expect(m.files.size).toBe(0);
    // the sign-out lands while the bytes are being written: the file is removed again
    const write = m.fs.atomicWriteFile;
    m.fs.atomicWriteFile = async (p, b) => { await write(p, b); nextGeneration(); };
    expect(await saveVoiceChoice(m.storage, 'wren')).toBe(false);
    expect(m.files.size).toBe(0);
    m.files.set(VOICE_CHOICE_FILE, bytes('{"v":1,"voice":"wren"}'));
    const read = loadVoiceChoice(m.storage); nextGeneration();
    expect(await read).toBe('heart');
  });
  test('V6 the last of two quick choices wins', async () => {
    const m = mem();
    const write = m.fs.atomicWriteFile;
    let first = true;
    m.fs.atomicWriteFile = async (p, b) => { if (first) { first = false; await new Promise((r) => setTimeout(r, 10)); } await write(p, b); };
    await Promise.all([saveVoiceChoice(m.storage, 'wren'), saveVoiceChoice(m.storage, 'hugh')]);
    expect(await loadVoiceChoice(m.storage)).toBe('hugh');
  });
  test('V7 the wipe removes the file, is quiet when there is none, and says when it could not', async () => {
    const m = mem();
    await wipeVoiceChoice(m.storage); await wipeVoiceChoice(undefined);
    await saveVoiceChoice(m.storage, 'wren');
    await wipeVoiceChoice(m.storage);
    expect(m.files.size).toBe(0);
    await saveVoiceChoice(m.storage, 'wren');
    m.fs.rm = async () => { throw new Error('disk'); };
    await expect(wipeVoiceChoice(m.storage)).rejects.toThrow('disk');
  });
  test('V8 sign-out wipes the file', async () => {
    expect(wipedPaths()).toContain(VOICE_CHOICE_FILE);
    const m = mem();
    await saveVoiceChoice(m.storage, 'wren');
    expect(await wipeAll(m.storage, undefined, WIPES.filter((w) => w.name === 'voice-choice'))).toEqual([]);
    expect(m.files.size).toBe(0);
  });
});

describe('per-speaker voices', () => {
  test('V9 a script override wins when it names a real voice; otherwise the listener\'s own voice', () => {
    const over = { anchor: 'miles', guest: 'nobody' };
    expect(resolveSpeakerVoice('anchor', 'wren', over).id).toBe('miles');
    expect(resolveSpeakerVoice('guest', 'wren', over).id).toBe('wren');
    expect(resolveSpeakerVoice('other', 'wren', over).id).toBe('wren');
    expect(resolveSpeakerVoice('anchor', 'wren').id).toBe('wren');
    for (const s of ['constructor', '__proto__', 'toString']) expect(resolveSpeakerVoice(s, 'wren', over).id).toBe('wren');
    expect(resolveSpeakerVoice('anchor', 'nobody').id).toBe('heart');
  });
});

const chosen = (v: { rows: { id: string; selected: boolean }[] }) => v.rows.filter((r) => r.selected).map((r) => r.id);

describe('the Settings voice picker', () => {
  test('V10 Natural rotation row 0 plus ten voices with name and accent, one chosen: rotation by default', async () => {
    const v = await voicePickerView(mem().storage);
    expect(v.rows.map((r) => [r.id, r.label])).toEqual([['auto', 'Natural rotation'], ...VOICES.map((x) => [x.id, x.label])]);
    expect(v.rows[0].accent).toBe('Rotates across all ten voices');
    expect(v.rows.slice(1).map((r) => r.accent)).toEqual(VOICES.map((x) => (x.accent === 'uk' ? 'British English' : 'American English')));
    expect(chosen(v)).toEqual(['auto']);
    expect(v.message).toBe('');
  });
  test('V11 choosing each of the ten persists and is shown', async () => {
    const m = mem();
    for (const x of VOICES) {
      expect(chosen(await voicePickerChoose(x.id, m.storage))).toEqual([x.id]);
      expect(await loadVoiceChoice(m.storage)).toBe(x.id);
      expect(await loadVoicePreference(m.storage)).toBe(x.id);
      expect(chosen(await voicePickerView(m.storage))).toEqual([x.id]);
    }
  });
  test('V12 an unknown id or a failed write keeps the choice and says so', async () => {
    const m = mem();
    for (const bad of ['', 'nova', '__proto__']) {
      const v = await voicePickerChoose(bad, m.storage);
      expect(chosen(v)).toEqual(['auto']); expect(v.message).not.toBe('');
    }
    expect(m.files.size).toBe(0);
    m.fs.atomicWriteFile = async () => { throw new Error('ENOSPC'); };
    const v = await voicePickerChoose('maeve', m.storage);
    expect(chosen(v)).toEqual(['auto']); expect(v.message).not.toBe('');
  });
  test('V13 sign-out resets to Natural rotation', async () => {
    const m = mem();
    await voicePickerChoose('hugh', m.storage);
    await wipeAll(m.storage, undefined, WIPES.filter((w) => w.name === 'voice-choice'));
    expect(chosen(await voicePickerView(m.storage))).toEqual(['auto']);
    expect(await loadVoicePreference(m.storage)).toBe('auto');
    expect(await loadVoiceChoice(m.storage)).toBe('heart');
  });
  test('V14 Settings draws the web speaking voice section inside Voice and models (inBrowser only) and keeps the phone page off-web', () => {
    const read = (f: string): string => readFileSync(new URL(f, import.meta.url), 'utf8');
    const page = read('./settings.contract'), models = read('./models.contract'), members = read('./members-settings.contract'), app = read('./app.ts');
    expect(page).not.toContain('settings-nav-reading-voice');
    expect(page).toContain('NavRow(address="settings:voice", title="Voice and models", subtitle="Voices, hearing, and on-device models", testId="settings-nav-voice")');
    expect(page).toMatch(/component VoiceScreen[\s\S]*if inBrowser\n\s+ReadingVoiceSection\(\)\n\s+else\n\s+ModelsHome\(\)/);
    expect(models).toContain('testId="settings-voice-section"');
    expect(models).toContain('testId=`settings-voice-${v.id}`');
    expect(models).toContain('component ReadingVoiceSection');
    const home = models.slice(models.indexOf('component ModelsStatus'));
    expect(home).not.toContain('ReadingVoiceSection');
    expect(models).toContain('VoiceRows()');
    expect(members).toContain('resource vpk = voicePicker(signedOutTick) when pg.top == "settings:voice" or pg.top == "settings:reading-voice"');
    expect(members).toContain('mutation vpkm as shape VoicePicker refreshes vpk');
    expect(app).toContain('voicePickerView(');
    expect(app).toContain('voicePickerChoose(');
  });
  test('V15 choosing a voice arms the preview before the write and plays the sample after saving, without waiting for audio', async () => {
    const m = mem();
    const events: string[] = [];
    const write = m.fs.atomicWriteFile;
    m.fs.atomicWriteFile = async (p, b) => { events.push('write'); await write(p, b); };
    const plays: { id: string; text: string }[] = [];
    let arms = 0;
    const previewer = {
      arm: () => { arms += 1; events.push('arm'); },
      play: (v: { id: string }, text: string) => { events.push('play'); plays.push({ id: v.id, text }); return new Promise(() => undefined); },
      stop: () => { events.push('stop'); },
    };
    const v = await voicePickerChoose('maeve', m.storage, previewer);
    expect(events.slice(0, 3)).toEqual(['arm', 'write', 'play']);
    expect(arms).toBe(1);
    expect(plays).toEqual([{ id: 'maeve', text: "Hi, I'm Maeve. This is how Autoradio sounds with my voice." }]);
    expect(plays[0].text).toBe(voiceSampleLine(VOICES.find((x) => x.id === 'maeve')!));
    expect(v.message).toBe('');
    expect(chosen(v)).toEqual(['maeve']);
  });
  test('V16 a failed save, an unknown id or a rapid earlier choice does not play the wrong sample', async () => {
    const m = mem();
    const plays: string[] = [];
    const previewer = { arm: () => undefined, play: (v: { id: string }) => { plays.push(v.id); }, stop: () => undefined };
    const unknown = await voicePickerChoose('nobody', m.storage, previewer);
    expect(unknown.message).not.toBe('');
    expect(plays).toEqual([]);
    const write = m.fs.atomicWriteFile;
    m.fs.atomicWriteFile = async () => { throw new Error('disk'); };
    const failed = await voicePickerChoose('maeve', m.storage, previewer);
    expect(failed.message).not.toBe('');
    expect(plays).toEqual([]);
    const n = mem();
    const nwrite = n.fs.atomicWriteFile;
    let delay = true;
    n.fs.atomicWriteFile = async (p, b) => { if (delay) { delay = false; await new Promise((r) => setTimeout(r, 10)); } await nwrite(p, b); };
    const rapid: string[] = [];
    const rapidPreview = { arm: () => undefined, play: (v: { id: string }) => { rapid.push(v.id); }, stop: () => undefined };
    const [, latest] = await Promise.all([voicePickerChoose('wren', n.storage, rapidPreview), voicePickerChoose('hugh', n.storage, rapidPreview)]);
    expect(rapid).toEqual(['hugh']);
    expect(chosen(latest)).toEqual(['hugh']);
    void write;
  });
  test('V17 sign-out stops any running preview and resets to Natural rotation', async () => {
    const m = mem();
    let stopped = 0;
    const previewer = { arm: () => undefined, play: () => undefined, stop: () => { stopped += 1; } };
    await voicePickerChoose('hugh', m.storage, previewer);
    await wipeVoiceChoice(m.storage);
    expect(stopped).toBeGreaterThan(0);
    expect(chosen(await voicePickerView(m.storage))).toEqual(['auto']);
  });
  test('V18 sign-out stops the default previewer too', () => {
    const read = (f: string): string => readFileSync(new URL(f, import.meta.url), 'utf8');
    const src = read('./voice-choice.ts');
    expect(src).toContain('lastPreviewer.stop()');
    expect(src).toContain('previewer.arm()');
    expect(src).toContain('voiceSampleLine(v)');
  });
});

describe('natural multi-voice rotation', () => {
  test('V19 the cast is frozen, starts on Heart, covers every voice and alternates accents; compact is four voices', () => {
    expect(AUTO_VOICE_ID).toBe('auto');
    expect(Object.isFrozen(DJ_ROTATION_CAST)).toBe(true);
    expect([...DJ_ROTATION_CAST]).toEqual(['heart', 'miles', 'maeve', 'hadley', 'edwin', 'wren', 'trevor', 'bryony', 'everly', 'hugh']);
    expect(new Set(DJ_ROTATION_CAST).size).toBe(VOICES.length);
    expect([...DJ_ROTATION_CAST].sort()).toEqual(VOICES.map((v) => v.id).sort());
    expect(DJ_ROTATION_CAST[0]).toBe(DEFAULT_VOICE_ID);
    const accents = DJ_ROTATION_CAST.map((id) => resolveVoice(id).accent);
    expect(accents.filter((a) => a === 'us').length).toBe(6);
    expect(accents.filter((a) => a === 'uk').length).toBe(4);
    let switches = 0;
    for (let i = 1; i < accents.length; i++) if (accents[i] !== accents[i - 1]) switches += 1;
    expect(switches).toBeGreaterThanOrEqual(5);
    expect(Object.isFrozen(COMPACT_ROTATION_CAST)).toBe(true);
    expect([...COMPACT_ROTATION_CAST]).toEqual(['heart', 'miles', 'maeve', 'hadley']);
    expect(COMPACT_ROTATION_CAST.every((id) => DJ_ROTATION_CAST.includes(id))).toBe(true);
  });

  test('V20 NATIVE_VOICE_MAP maps every catalog voice to unique Kokoro ids and Android slots', () => {
    const ids = Object.keys(NATIVE_VOICE_MAP);
    expect(ids.sort()).toEqual(VOICES.map((v) => v.id).sort());
    const slots = new Set<number>(), kokoro = new Set<string>();
    for (const v of VOICES) {
      const m = NATIVE_VOICE_MAP[v.id];
      expect(m).toBeDefined();
      expect(m.iosKokoro).toMatch(/^(af|am|bf|bm)_[a-z_]+$/);
      expect(Number.isInteger(m.androidSlot) && m.androidSlot >= 0 && m.androidSlot < VOICES.length).toBe(true);
      slots.add(m.androidSlot); kokoro.add(m.iosKokoro);
    }
    expect(slots.size).toBe(VOICES.length);
    expect(kokoro.size).toBe(VOICES.length);
    expect(NATIVE_VOICE_MAP.heart).toEqual({ iosKokoro: 'af_heart', androidSlot: 0 });
  });

  test('V21 pickSegmentVoice rotates without repeats and honours script voices and explicit pins', () => {
    const first = pickSegmentVoice({ itemId: 'a', segment: 'opening', preference: 'auto', lastVoiceId: '', castIndex: 0 });
    expect(first.voice.id).toBe('heart');
    expect(first.rotated).toBe(false);
    expect(first.nextIndex).toBe(1);
    const second = pickSegmentVoice({ itemId: 'b', segment: 'story', preference: 'auto', lastVoiceId: first.voice.id, castIndex: first.nextIndex });
    expect(second.voice.id).toBe('miles');
    expect(second.rotated).toBe(true);
    expect(second.nextIndex).toBe(2);
    const transition = pickSegmentVoice({ preference: 'auto', lastVoiceId: 'heart', castIndex: 0 });
    expect(transition.voice.id).not.toBe('heart');
    expect(transition.rotated).toBe(true);
    const skip = pickSegmentVoice({ preference: 'auto', lastVoiceId: 'miles', castIndex: 1 });
    expect(skip.voice.id).toBe('maeve');
    expect(skip.rotated).toBe(true);
    let last = '', idx = 0;
    const seen: string[] = [];
    for (let i = 0; i < DJ_ROTATION_CAST.length * 2; i++) {
      const p = pickSegmentVoice({ preference: 'auto', lastVoiceId: last, castIndex: idx });
      expect(p.voice.id).not.toBe(last);
      if (last !== '') expect(p.rotated).toBe(true);
      seen.push(p.voice.id);
      last = p.voice.id;
      idx = p.nextIndex;
    }
    expect(new Set(seen.slice(0, DJ_ROTATION_CAST.length))).toEqual(new Set(DJ_ROTATION_CAST));
    for (let i = 1; i < seen.length; i++) expect(seen[i]).not.toBe(seen[i - 1]);
    for (const preference of [undefined, '', 'auto', 'nobody', '__proto__']) {
      const p = pickSegmentVoice({ preference, lastVoiceId: 'bryony', castIndex: 3 });
      expect(p.voice.id).not.toBe('bryony');
      expect(p.rotated).toBe(true);
    }
    for (const v of VOICES) {
      const p = pickSegmentVoice({ preference: v.id, lastVoiceId: v.id, castIndex: 5 });
      expect(p.voice).toBe(v);
      expect(p.rotated).toBe(false);
      expect(p.nextIndex).toBe(5);
    }
    expect(pickSegmentVoice({ preference: 'maeve', scriptVoice: 'trevor', lastVoiceId: 'trevor', castIndex: 2 }))
      .toEqual({ voice: resolveVoice('trevor'), rotated: false, nextIndex: 2 });
    expect(pickSegmentVoice({ scriptVoice: 'nobody', preference: 'auto', lastVoiceId: 'heart', castIndex: 0 }).voice.id).toBe('miles');
    let compactSeen = new Set<string>();
    last = ''; idx = 0;
    for (let i = 0; i < COMPACT_ROTATION_CAST.length; i++) {
      const p = pickSegmentVoice({ preference: 'auto', lastVoiceId: last, castIndex: idx, compact: true });
      compactSeen.add(p.voice.id);
      last = p.voice.id;
      idx = p.nextIndex;
    }
    expect(compactSeen).toEqual(new Set(COMPACT_ROTATION_CAST));
  });

  test('V22 preference is auto by default, survives pins, and resets after wipe or sign-out', async () => {
    const m = mem();
    nextGeneration();
    expect(currentVoicePreference()).toBe('auto');
    expect(currentVoiceId()).toBe('heart');
    expect(await loadVoicePreference(m.storage)).toBe('auto');
    expect(await loadVoiceChoice(m.storage)).toBe('heart');
    expect(await saveVoiceChoice(m.storage, 'auto')).toBe(true);
    expect(await loadVoicePreference(m.storage)).toBe('auto');
    expect(currentVoiceId()).toBe('heart');
    expect(await saveVoiceChoice(m.storage, 'wren')).toBe(true);
    expect(await loadVoicePreference(m.storage)).toBe('wren');
    expect(await currentVoicePreference()).toBe('wren');
    expect(currentVoiceId()).toBe('wren');
    expect(await ensureVoiceChoice(m.storage)).toBe('wren');
    expect(await saveVoiceChoice(m.storage, 'auto')).toBe(true);
    forgetVoiceChoice();
    expect(await loadVoicePreference(m.storage)).toBe('auto');
    expect(await ensureVoiceChoice(m.storage)).toBe('heart');
    expect(await currentVoicePreference()).toBe('auto');
    await saveVoiceChoice(m.storage, 'hugh');
    await wipeVoiceChoice(m.storage);
    expect(currentVoicePreference()).toBe('auto');
    expect(currentVoiceId()).toBe('heart');
    expect(await loadVoicePreference(m.storage)).toBe('auto');
    await saveVoiceChoice(m.storage, 'maeve');
    nextGeneration();
    expect(currentVoicePreference()).toBe('auto');
    expect(currentVoiceId()).toBe('heart');
  });

  test('V23 the picker returns to Natural rotation with a Heart sample', async () => {
    const m = mem();
    forgetVoiceChoice();
    const plays: string[] = [];
    const previewer = { arm: () => undefined, play: (v: { id: string }) => { plays.push(v.id); }, stop: () => undefined };
    expect(chosen(await voicePickerChoose('maeve', m.storage, previewer))).toEqual(['maeve']);
    const back = await voicePickerChoose(AUTO_VOICE_ID, m.storage, previewer);
    expect(chosen(back)).toEqual(['auto']);
    expect(back.rows[0]).toMatchObject({ id: 'auto', label: 'Natural rotation', selected: true });
    expect(await loadVoicePreference(m.storage)).toBe('auto');
    expect(await loadVoiceChoice(m.storage)).toBe('heart');
    expect(plays).toEqual(['maeve', 'heart']);
    expect(back.message).toBe('');
    expect(voiceSampleLine(resolveVoice('heart'))).toContain('Heart');
  });

  test('V24 the Natural rotation subtitle matches the active device tier', async () => {
    const m = mem();
    const g = globalThis as { navigator?: unknown; choirWeb?: unknown };
    const navDesc = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
    const beforeChoir = g.choirWeb;
    const accent = async (): Promise<string> => (await voicePickerView(m.storage)).rows[0].accent;
    try {
      delete g.choirWeb;
      Object.defineProperty(globalThis, 'navigator', { value: { connection: { effectiveType: '4g', saveData: false } }, configurable: true, writable: true });
      expect(await accent()).toBe('Rotates across all ten voices');
      g.choirWeb = { slow: () => true };
      expect(await accent()).toBe('Rotates across four voices');
      expect(await accent()).not.toContain('ten');
      g.choirWeb = { slow: () => false };
      for (const connection of [{ saveData: true }, { effectiveType: '2g' }, { effectiveType: 'slow-2g' }]) {
        Object.defineProperty(globalThis, 'navigator', { value: { connection }, configurable: true, writable: true });
        const a = await accent();
        expect(a).not.toContain('ten');
        expect(a.toLowerCase()).toContain('one voice');
        expect(a).toContain('Heart');
      }
      Object.defineProperty(globalThis, 'navigator', { value: { connection: { effectiveType: '3g', saveData: false } }, configurable: true, writable: true });
      expect(await accent()).toBe('Rotates across all ten voices');
    } finally {
      if (navDesc) Object.defineProperty(globalThis, 'navigator', navDesc);
      if (beforeChoir === undefined) delete g.choirWeb; else g.choirWeb = beforeChoir;
    }
  });
});
