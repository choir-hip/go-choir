// The interest and intensity survey (K21 O4) under bun test: SV1 to SV8 of onboarding-survey.ts, and the Gzhel contract rendering (no swipe attribute, theme tokens only, no sign-in sheet).
import { beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { clampLevel, stepLevel, parseSurvey, topicsOf, surveyPage, surveyAct, recordTopics, shapeTopics, wipeSurvey, readSurvey, LEVELS, SURVEY_FILE, MAX_PICKS, LABEL_MAX, type Env } from './onboarding-survey.ts';
import { nextGeneration, resetSeam } from './api.ts';
import { onboardingAct, forgetOnboarding, noVoice, SETUP, type Env as ObEnv, type Device, type VoiceFacts } from './onboarding.ts';
import { forgetConsent } from './consent.ts';

const files = new Map<string, Uint8Array>();
const storage = { fs: {
  readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
  atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); },
  rm: async (p: string) => { files.delete(p); },
  stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return {}; },
} } as never;
const kept = (): { v: number; origin: string; picks: { label: string; level: number }[] } => JSON.parse(new TextDecoder().decode(files.get(SURVEY_FILE)!));
const out: Env = { signedOut: async () => true };
const inn: Env = { signedOut: async () => false };
beforeEach(() => { files.clear(); resetSeam(); forgetConsent(); forgetOnboarding(); });

describe('the levels (SV1, SV8)', () => {
  test('SV1 a level is a whole number from 0 to 3; steps stop at the ends; a fraction rounds; anything else is Steady', () => {
    expect([-5, 0, 1, 2, 3, 9, 1.4, 1.6].map(clampLevel)).toEqual([0, 0, 1, 2, 3, 3, 1, 2]);
    for (const bad of [NaN, Infinity, '2', null, undefined, {}]) expect(clampLevel(bad)).toBe(2);
    expect(stepLevel(0, -1)).toBe(0); expect(stepLevel(3, 1)).toBe(3); expect(stepLevel(2, 1)).toBe(3); expect(stepLevel(2, -1)).toBe(1); expect(stepLevel(1, 0)).toBe(1);
  });
  test('SV8 every level has a name and one plain sentence, and no row shows a number', async () => {
    expect(LEVELS.map((l) => l.name)).toEqual(['Skip', 'Light', 'Steady', 'Deep']);
    for (const l of LEVELS) expect(l.detail).toMatch(/^[A-Z][^0-9]*\.$/);
    const page = await surveyPage('Jazz', storage, out);
    for (const r of page.rows) expect(`${r.levelName} ${r.detail} ${r.prevName} ${r.nextName}`).not.toMatch(/[0-9]/);
  });
});

describe('the rows (SV2)', () => {
  test('SV2 every picked topic has a row at Steady, in the picks\' order; a duplicate or an empty line is not a row', async () => {
    const page = await surveyPage('Jazz\n\n  space  \njazz\nJAZZ!\nChess', storage, out);
    expect(page.rows.map((r) => [r.label, r.levelName])).toEqual([['Jazz', 'Steady'], ['space', 'Steady'], ['Chess', 'Steady']]);
    expect(page.rows[0]).toMatchObject({ prevName: 'Light', nextName: 'Deep', hasPrev: true, hasNext: true });
    expect(files.size).toBe(0);                                                                       // a read writes nothing
  });
  test('SV2 at an end the seam has no neighbour on that side', async () => {
    await surveyAct('set', 'Jazz', '3', 'Jazz', storage, out); await surveyAct('set', 'Chess', '0', 'Jazz\nChess', storage, out);
    const rows = (await surveyPage('Jazz\nChess', storage, out)).rows;
    expect(rows[0]).toMatchObject({ levelName: 'Deep', nextName: '', hasNext: false, hasPrev: true });
    expect(rows[1]).toMatchObject({ levelName: 'Skip', prevName: '', hasPrev: false, hasNext: true });
  });
  test('SV2 no more than 40 rows, each label at most 80 characters', async () => {
    const many = Array.from({ length: 60 }, (_, i) => `Topic ${i} ${'x'.repeat(100)}`).join('\n');
    const rows = (await surveyPage(many, storage, out)).rows;
    expect(rows.length).toBeLessThanOrEqual(MAX_PICKS);
    for (const r of rows) expect([...r.label].length).toBeLessThanOrEqual(LABEL_MAX);
    expect(topicsOf(many).length).toBe(MAX_PICKS);
  });
});

describe('what is kept (SV3, SV4)', () => {
  test('SV3 a corrupt, empty, wrong-typed or oversized file is fresh and never throws; levels clamp, labels are cleaned', () => {
    for (const bad of [undefined, '', '{', 'null', '[]', '"x"', '{"picks":3}', '{"picks":[1,null,"a",{"label":3}]}']) expect(parseSurvey(bad)).toEqual({ origin: 'signedOut', picks: [] });
    const p = parseSurvey(JSON.stringify({ v: 1, origin: 'account', picks: [{ label: ' Jazz\n\t', level: 9 }, { label: 'jazz', level: 1 }, { label: 'Chess', level: 'x' }, { label: '', level: 1 }] }));
    expect(p).toEqual({ origin: 'account', picks: [{ label: 'Jazz', level: 3 }, { label: 'Chess', level: 2 }] });
    expect(parseSurvey(JSON.stringify({ picks: Array.from({ length: 500 }, (_, i) => ({ label: `t${i}`, level: 1 })) })).picks.length).toBe(MAX_PICKS);
  });
  test('SV3 a corrupt file on disk reads as no picks and a step starts over from it', async () => {
    files.set(SURVEY_FILE, new TextEncoder().encode('{not json'));
    expect((await surveyPage('Jazz', storage, out)).rows[0].levelName).toBe('Steady');
    await surveyAct('step', 'Jazz', '1', 'Jazz', storage, out);
    expect(kept().picks).toEqual([{ label: 'Jazz', level: 3 }]);
  });
  test('SV4 a step and a set are kept and read back; a pick taken away is forgotten; a step on a topic that is not picked changes nothing', async () => {
    await surveyAct('step', 'Jazz', '-1', 'Jazz\nChess', storage, out);
    await surveyAct('set', 'Chess', '3', 'Jazz\nChess', storage, out);
    expect(kept().picks).toEqual([{ label: 'Jazz', level: 1 }, { label: 'Chess', level: 3 }]);
    expect((await surveyPage('Jazz\nChess', storage, out)).rows.map((r) => r.levelName)).toEqual(['Light', 'Deep']);
    const before = files.get(SURVEY_FILE);
    await surveyAct('step', 'Nothing', '1', 'Jazz\nChess', storage, out);                              // not a pick
    await surveyAct('rotate', 'Jazz', '1', 'Jazz\nChess', storage, out);                               // not an op
    expect(files.get(SURVEY_FILE)).toBe(before);
    await surveyAct('step', 'Jazz', '1', 'Jazz', storage, out);                                        // Chess was taken away
    expect(kept().picks).toEqual([{ label: 'Jazz', level: 2 }]);
  });
  test('SV4 steps made together are each applied (one write at a time, none lost)', async () => {
    await Promise.all([surveyAct('step', 'Jazz', '1', 'Jazz\nChess', storage, out), surveyAct('step', 'Chess', '-1', 'Jazz\nChess', storage, out), surveyAct('step', 'Jazz', '-1', 'Jazz\nChess', storage, out)]);
    expect(kept().picks).toEqual([{ label: 'Jazz', level: 2 }, { label: 'Chess', level: 1 }]);
  });
});

describe('signed out (SV5)', () => {
  test('SV5 signed out the picks are the signed-out listener\'s, nothing asks for an account, and the page says they stay on the phone', async () => {
    let asked = 0; const env: Env = { signedOut: async () => { asked++; return true; } };
    const page = await surveyAct('step', 'Jazz', '1', 'Jazz', storage, env);
    expect(kept().origin).toBe('signedOut');
    expect(page).toMatchObject({ signedOut: true, loaded: true });
    expect(page.carryLine).toContain('plain text'); expect(page.carryLine).toContain('Choir computer');
    expect(asked).toBeGreaterThan(0);
  });
  test('SV5 signed in the picks are the account\'s and the page does not promise a carry', async () => {
    const page = await surveyAct('step', 'Jazz', '1', 'Jazz', storage, inn);
    expect(kept().origin).toBe('account'); expect(page.signedOut).toBe(false); expect(page.carryLine).toBe('');
  });
  test('SV5 an environment that cannot say is treated as signed out (the copy waits on the phone), and a failed change callback never fails the step', async () => {
    await surveyAct('step', 'Jazz', '1', 'Jazz', storage, { signedOut: async () => { throw new Error('locked'); }, changed: async () => { throw new Error('boom'); } });
    expect(kept()).toMatchObject({ origin: 'signedOut', picks: [{ label: 'Jazz', level: 3 }] });
  });
  test('SV5 the change callback runs after a write, with the storage', async () => {
    let seen = 0; await surveyAct('step', 'Jazz', '1', 'Jazz', storage, { ...out, changed: async (s) => { expect(s).toBe(storage); seen++; } });
    expect(seen).toBe(1);
  });
});

describe('the account moves on (SV6)', () => {
  test('SV6 a write begun for an account that has since signed out is dropped', async () => {
    const slow: Env = { signedOut: async () => { nextGeneration(); return true; } };
    await surveyAct('step', 'Jazz', '1', 'Jazz', storage, slow);
    expect(files.has(SURVEY_FILE)).toBe(false);
  });
  test('SV6 the wipe removes the file; one that cannot go says so, an absent one is fine', async () => {
    await surveyAct('step', 'Jazz', '1', 'Jazz', storage, out);
    await wipeSurvey(storage); expect(files.has(SURVEY_FILE)).toBe(false);
    await wipeSurvey(storage);
    const stuck = { fs: { rm: async () => { throw new Error('EIO'); }, stat: async () => ({}) } } as never;
    await expect(wipeSurvey(stuck)).rejects.toThrow('EIO');
    await wipeSurvey(undefined);
  });
});

describe('the edition is shaped by the survey (SV7)', () => {
  test('SV7 Skip leaves a topic out, Deep goes first, Steady keeps the listener\'s order, an unkept topic stays as it was', async () => {
    await recordTopics(storage, ['A', 'B', 'C', 'D'], out);
    await surveyAct('set', 'B', '0', 'A\nB\nC\nD', storage, out); await surveyAct('set', 'D', '3', 'A\nB\nC\nD', storage, out); await surveyAct('set', 'C', '1', 'A\nB\nC\nD', storage, out);
    expect(await shapeTopics(storage, ['A', 'B', 'C', 'D', 'New'])).toEqual(['D', 'A', 'New', 'C']);
    expect(await shapeTopics(undefined, ['A', 'B'])).toEqual(['A', 'B']);
    expect(await shapeTopics(storage, [])).toEqual([]);
  });
  test('SV7 recordTopics keeps each pick at its level and forgets the others', async () => {
    await surveyAct('set', 'A', '1', 'A\nB', storage, out);
    await recordTopics(storage, ['A', 'C'], out);
    expect((await readSurvey(storage)).picks).toEqual([{ label: 'A', level: 1 }, { label: 'C', level: 2 }]);
  });
});

describe('the first run uses it', () => {
  const v: VoiceFacts = { ...noVoice() };
  const device: Device = { facts: async () => ({ ...v }), op: async () => undefined };
  test('the done send writes the edition from the shaped topics and settles the picks with the full list', async () => {
    await surveyAct('set', 'Space', '0', 'Space\nChess\nJazz', storage, out); await surveyAct('set', 'Jazz', '3', 'Space\nChess\nJazz', storage, out);
    let wrote: string[] = [], settled: string[] = [], composed: string[] = [];
    const env: ObEnv = { storage, device, get: async () => ({ found: false }), notebook: async (t) => { wrote = t; return true; }, closePage: async () => undefined, openPage: async () => undefined,
      writer: async (topics) => { composed = topics; return { title: 'T', intro: '', writingLines: [], sections: [{ heading: 'H', lines: topics }] }; },
      survey: { shape: (t) => shapeTopics(storage, t), settle: async (t) => { settled = t; } } };
    await onboardingAct('topics', '', '', SETUP, env);
    await onboardingAct('topicsDone', '', 'Space\nChess\nJazz', SETUP, env);
    expect(wrote).toEqual(['Jazz', 'Chess']); expect(settled).toEqual(['Space', 'Chess', 'Jazz']);
    expect(composed).toEqual(['Jazz', 'Chess']);                                                        // the writer is given the shaped list too
  });
  test('without the survey in the environment the first run is as it was', async () => {
    let wrote: string[] = [];
    const env: ObEnv = { storage, device, get: async () => ({ found: false }), notebook: async (t) => { wrote = t; return true; }, closePage: async () => undefined, openPage: async () => undefined };
    await onboardingAct('topics', '', '', SETUP, env);
    await onboardingAct('topicsDone', '', 'Space\nChess', SETUP, env);
    expect(wrote).toEqual(['Space', 'Chess']);
  });
});

describe('the Gzhel control in the contract', () => {
  const src = readFileSync(new URL('./onboarding-survey.contract', import.meta.url), 'utf8');
  const code = src.split('\n').filter((l) => !/^\s*\/\//.test(l));
  test('it is the Gzhel seam with a step down and a step up, over four levels', () => {
    const t = code.join('\n');
    expect(t).toContain('GzhelAxis(testId=`ob-sv-axis-${label}`, index=level, count=4');
    expect(t).toContain('prevPress=svStep(label, "-1")'); expect(t).toContain('nextPress=svStep(label, "1")');
    expect(readFileSync(new URL('./onboarding.contract', import.meta.url), 'utf8')).toContain('SurveyPicker()');
  });
  test('no swipe attribute, no literal colour, face or radius: only the theme\'s tokens', () => {
    const t = code.join('\n');
    expect(t).not.toMatch(/\s(swipe|swipeleft|swiperight|swipe-follow|swipe-flick)=/);
    expect(t).not.toMatch(/#[0-9a-fA-F]{3,8}\b/); expect(t).not.toMatch(/\brgba?\(/); expect(t).not.toMatch(/font-family="/);
    for (const m of t.matchAll(/(?:color|background-color)=([^\s)]+)/g)) expect(m[1]).toMatch(/^th\./);
    for (const m of t.matchAll(/font-family=([^\s)]+)/g)) expect(m[1]).toMatch(/^th\.font/);
    expect(t).not.toMatch(/border-radius=\d/);
  });
  test('the members file asks for the survey with the picks and never opens a sheet', () => {
    const m = readFileSync(new URL('./members-onboarding.contract', import.meta.url), 'utf8');
    expect(m).toContain('resource sv = onboardingSurvey(ep.picks, svTick, signedOutTick) as shape SurveyPage');
    expect(m).toContain('send svm = surveyAct("step", label, dir, ep.picks)');
    expect(m).not.toMatch(/gate = (askGate|"signin"|"keyread")/);
    expect(src).not.toMatch(/askGate|au\.signedIn|"signin"/);
  });
});
