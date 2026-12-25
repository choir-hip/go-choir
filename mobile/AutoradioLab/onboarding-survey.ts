// The interest and intensity survey of the first run (K21 O4), as shared code: for every topic the listener picked, HOW MUCH of it they want, on one scale of four plain words. It sits
// under the topic tree in the topics step (and on the edit page), and it works with no account: a free-tier listener shapes the paper on this phone right after installing.
//
// The scale (a level is a number 0 to 3; the words are the only thing the page shows):
//   0 Skip   leave it out for now        1 Light  a little, now and then        2 Steady  a regular part of my paper (the start)        3 Deep  as much as you can find
// The control is the Gzhel horizontal seam (axis.contract GzhelAxis, K18 G1): the rosette between the two neighbouring words, a 44 pt tap on each side steps one level. It is a pair of
// buttons, never a swipe attribute (exact3-compat X1), and it keeps no state of its own: the level is kept here.
//
// Kept (`app:/data/onboarding-survey.json`, registered with the account wipe list): { v: 1, origin: 'signedOut' | 'account', picks: [{ label, level }] }, at most 40 picks, each label at most 80
// characters. `origin` says whose the picks are: written with no account they are the signed-out listener's and state-carry.ts hands them to the Choir computer at the first sign-in as readable text.
// In memory: nothing (the file is small and read on each ask; a write goes through `writeCurrent` with the generation it began under, one at a time).
//
// Failure list (each line has a test in onboarding-survey.test.ts):
//  SV1 A level is a whole number from 0 to 3: a step past an end stays at the end, a fraction rounds, anything else is Steady.
//  SV2 Every picked topic has a row (Steady until moved); the rows follow the picks' order; a duplicate or an empty line is not a row.
//  SV3 The kept file is read by shape: a corrupt, empty, wrong-typed or oversized file is fresh and never throws; a level out of range is clamped, a label is cleaned and bounded.
//  SV4 A step or a set is kept and read back; a pick the listener took away is forgotten (the file follows the picks); a step on a topic that is not picked changes nothing.
//  SV5 It works signed out: the picks are kept as the signed-out listener's (origin), no account is asked for, and nothing opens the sign-in sheet.
//  SV6 A write for an account that has moved on is dropped (the generation), and a wipe removes the file and forgets a write in flight.
//  SV7 The edition is shaped by the survey: Skip leaves a topic out, Deep goes first, Steady keeps the listener's order; a topic with no kept level stays as it was.
//  SV8 The words are plain and bounded: every level has a name and one sentence; no row says a number.
import type { Storage } from './app.contract.d.ts';
import { accountGeneration, writeCurrent } from './api.ts';
import { topicKey } from './notebook.ts';

export const SURVEY_FILE = 'app:/data/onboarding-survey.json';
export const MAX_PICKS = 40;
export const LABEL_MAX = 80;
export const MIN_LEVEL = 0, MAX_LEVEL = 3, DEFAULT_LEVEL = 2;

export type Level = { level: number; name: string; detail: string };
export const LEVELS: Level[] = [
  { level: 0, name: 'Skip', detail: 'Leave it out for now.' },
  { level: 1, name: 'Light', detail: 'A little, now and then.' },
  { level: 2, name: 'Steady', detail: 'A regular part of my paper.' },
  { level: 3, name: 'Deep', detail: 'As much as you can find.' },
];
/** The words of a level (the nearest level when it is out of range). */
export const levelOf = (n: number): Level => LEVELS[clampLevel(n)];

/** SV1: a level is a whole number from 0 to 3; anything that is not a finite number is Steady. */
export function clampLevel(n: unknown): number {
  if (typeof n !== 'number' || !Number.isFinite(n)) return DEFAULT_LEVEL;
  return Math.min(MAX_LEVEL, Math.max(MIN_LEVEL, Math.round(n)));
}
/** One step toward Skip (-1) or toward Deep (+1), stopping at the ends. */
export const stepLevel = (level: number, dir: number): number => clampLevel(clampLevel(level) + (dir < 0 ? -1 : dir > 0 ? 1 : 0));

/** A topic's words as the survey keeps them: no control characters, one space between words, at most 80 characters. */
export function tidyLabel(s: unknown): string {
  if (typeof s !== 'string') return '';
  const t = s.replace(/[\u0000-\u001F\u007F]+/g, ' ').replace(/\s+/g, ' ').trim();
  return [...t].slice(0, LABEL_MAX).join('').trim();
}

export type Pick = { label: string; level: number };
export type Origin = 'signedOut' | 'account';
export type Saved = { origin: Origin; picks: Pick[] };
export const freshSaved = (): Saved => ({ origin: 'signedOut', picks: [] });

/** SV3: the kept file, by shape. Anything else is fresh. */
export function parseSurvey(text: string | undefined): Saved {
  const out = freshSaved();
  if (!text) return out;
  try {
    const o = JSON.parse(text) as Record<string, unknown>;
    if (!o || typeof o !== 'object' || Array.isArray(o)) return out;
    if (o.origin === 'account') out.origin = 'account';
    if (!Array.isArray(o.picks)) return out;
    const seen = new Set<string>();
    for (const p of o.picks) {
      if (!p || typeof p !== 'object') continue;
      const label = tidyLabel((p as Record<string, unknown>).label);
      const k = topicKey(label);
      if (k === '' || seen.has(k)) continue;
      seen.add(k);
      out.picks.push({ label, level: clampLevel((p as Record<string, unknown>).level) });
      if (out.picks.length >= MAX_PICKS) break;
    }
  } catch { /* fresh */ }
  return out;
}

/** The picks of the topics step as a list: one per line, in the listener's order, each topic once. */
export function topicsOf(picksText: string): string[] {
  const out: string[] = [], seen = new Set<string>();
  for (const line of picksText.split('\n')) {
    const label = tidyLabel(line); const k = topicKey(label);
    if (k === '' || seen.has(k)) continue;
    seen.add(k); out.push(label);
    if (out.length >= MAX_PICKS) break;
  }
  return out;
}

/** The environment: whether this phone has an account now, and what to do after a change (state-carry.ts keeps the signed-out copy). Both are optional. */
export type Env = { signedOut?: () => Promise<boolean>; changed?: (storage: Storage | undefined) => Promise<void> };

export async function readSurvey(storage: Storage | undefined): Promise<Saved> {
  if (!storage) return freshSaved();
  try { return parseSurvey(new TextDecoder().decode(await storage.fs.readFile(SURVEY_FILE))); } catch { return freshSaved(); }
}

let tail: Promise<unknown> = Promise.resolve();
let writeSeq = 0;
/** Monotonic sequence incremented whenever SURVEY_FILE is written or wiped in this process, so readers like radio-bridge reload survey picks in the same session. */
export const surveyWriteSeq = (): number => writeSeq;
/** Sign-out: forget the writes queued behind the one in flight (their generation has moved, so they would write nothing anyway) and the file. */
export function forgetSurvey(): void { tail = Promise.resolve(); }
export async function wipeSurvey(storage: Storage | undefined): Promise<void> {
  forgetSurvey();
  writeSeq += 1;
  if (!storage) return;
  try { await storage.fs.rm(SURVEY_FILE); }
  catch (e) { try { await storage.fs.stat(SURVEY_FILE); } catch { return; } throw e; }
  finally { writeSeq += 1; }
}

async function isOut(env: Env): Promise<boolean> { try { return env.signedOut ? await env.signedOut() : true; } catch { return true; } }

/** One write at a time, each applied to the file as it is at write time; skipped when the account has moved on. */
function mutate(storage: Storage | undefined, env: Env, change: (s: Saved) => Saved): Promise<boolean> {
  const gen = accountGeneration();
  const run = async (): Promise<boolean> => {
    if (!storage || gen !== accountGeneration()) return false;
    const was = await readSurvey(storage);
    const next = change(was);
    next.origin = (await isOut(env)) ? 'signedOut' : 'account';
    if (gen !== accountGeneration()) return false;
    const ok = await writeCurrent(gen, storage, SURVEY_FILE, new TextEncoder().encode(JSON.stringify({ v: 1, origin: next.origin, picks: next.picks })));
    if (ok) {
      writeSeq += 1;
      try { await env.changed?.(storage); } catch { /* the signed-out copy is made again at the next change and at sign-in */ }
    }
    return ok;
  };
  const p = tail.then(run, run);
  tail = p.catch(() => false);
  return p;
}

/** Fold the picks of the topics step into the kept list: a pick keeps its level, a new one is Steady, a pick taken away is forgotten. */
function follow(saved: Saved, topics: string[]): Pick[] {
  const had = new Map(saved.picks.map((p) => [topicKey(p.label), p.level] as const));
  return topics.map((label) => ({ label, level: had.get(topicKey(label)) ?? DEFAULT_LEVEL }));
}

export type SurveyRow = { key: string; label: string; level: number; levelName: string; detail: string; prevName: string; nextName: string; hasPrev: boolean; hasNext: boolean };
export type SurveyPage = { loaded: boolean; signedOut: boolean; rows: SurveyRow[]; explainer: string; carryLine: string; message: string };
export const EXPLAINER = 'Say how much of each topic you want. Step left for less, right for more.';
export const CARRY_LINE = 'Your choices stay on this phone as plain text, and go with you if you sign in to a Choir computer.';

const rowOf = (p: Pick): SurveyRow => {
  const l = levelOf(p.level);
  return { key: topicKey(p.label), label: p.label, level: l.level, levelName: l.name, detail: l.detail,
    prevName: l.level > MIN_LEVEL ? LEVELS[l.level - 1].name : '', nextName: l.level < MAX_LEVEL ? LEVELS[l.level + 1].name : '', hasPrev: l.level > MIN_LEVEL, hasNext: l.level < MAX_LEVEL };
};

/** The page: a row for each picked topic, at its kept level (Steady until moved). Reads only; nothing is written until the listener steps. */
export async function surveyPage(picksText: string, storage: Storage | undefined, env: Env = {}): Promise<SurveyPage> {
  const topics = topicsOf(picksText);
  const out = await isOut(env);
  const saved = await readSurvey(storage);
  return { loaded: true, signedOut: out, rows: follow(saved, topics).map(rowOf), explainer: EXPLAINER, carryLine: out ? CARRY_LINE : '', message: '' };
}

/** One press: `op` is "step" (arg "-1" or "1") or "set" (arg 0 to 3), on the topic `label`, among the picks the page sent. Answers the page after it. */
export async function surveyAct(op: string, label: string, arg: string, picksText: string, storage: Storage | undefined, env: Env = {}): Promise<SurveyPage> {
  const topics = topicsOf(picksText);
  const key = topicKey(tidyLabel(label));
  if (key !== '' && topics.some((t) => topicKey(t) === key) && (op === 'step' || op === 'set')) {
    await mutate(storage, env, (saved) => {
      const picks = follow(saved, topics);
      const at = picks.find((p) => topicKey(p.label) === key)!;
      at.level = op === 'step' ? stepLevel(at.level, Number(arg)) : clampLevel(Number(arg));
      return { origin: saved.origin, picks };
    });
  }
  return surveyPage(picksText, storage, env);
}

/** Keep the listener's picks (every one at its level, a new one Steady), as the topics step is finished. Used before the edition is written. */
export function recordTopics(storage: Storage | undefined, topics: string[], env: Env = {}): Promise<boolean> {
  const list = topicsOf(topics.join('\n'));
  return mutate(storage, env, (saved) => ({ origin: saved.origin, picks: follow(saved, list) }));
}

/** SV7: the edition's topics as the survey shapes them: Skip leaves one out, Deep goes first, then Steady, then Light; the listener's order within a level. A topic with no kept level is Steady. */
export async function shapeTopics(storage: Storage | undefined, topics: string[]): Promise<string[]> {
  const saved = await readSurvey(storage);
  const level = new Map(saved.picks.map((p) => [topicKey(p.label), p.level] as const));
  return topics
    .map((t, i) => ({ t, i, level: level.get(topicKey(t)) ?? DEFAULT_LEVEL }))
    .filter((x) => x.level > MIN_LEVEL)
    .sort((a, b) => b.level - a.level || a.i - b.i)
    .map((x) => x.t);
}
