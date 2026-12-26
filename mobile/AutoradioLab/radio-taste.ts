// Local, user-owned listening history and taste model for Autoradio (works logged out and on free tier without any hidden server dossier).
//
// Two jobs in one small, bounded, generation-fenced file (`app:/data/radio-taste.json`, wiped at sign-out via account.ts WIPES):
//   1. Persistent canonical seen-route / clip ledger (`seen`, bounded to MAX_SEEN=2000): stops repeats after `runsheet-model.ts` `trimTail`
//      evicts entries past 50 and across relaunches.
//   2. Four-stroke local ranking model (predict -> observe outcome -> update & record Brier calibration): learns from skips, completions,
//      removals, clears, explicit plays, replays, queues, and "Keep listening", combined with explicit `onboarding-survey.ts` topic picks.
//      With zero taste signals and zero survey picks, `rankStoriesForListening` returns `rankStoriesForRadio` unchanged (cold-start parity).
//
// Failure list (tested in radio-taste.test.ts):
//   T1  parseTaste reads by shape, clamps scores/counts/calibration, bounds seen and maps, and never throws on corrupt/oversized input.
//   T2  recordSignal marks seen for heard/skipped/removed/cleared/failed (NOT queued/played/replayed/kept) and caps seen at MAX_SEEN newest.
//   T3  early skip (<30s, block 0) penalizes harder than late skip; failed playback marks seen with zero topic penalty; plays/replays/queues/keeps boost.
//   T4  calibration updates total/heard/brierSum using the pre-update prediction (p_pred recorded before weights move).
//   T5  cold-start invariant: empty taste + empty survey preserves exact rankStoriesForRadio order; learned preferences reorder unseen stories and respect Skip.
//   T6  diversity damping discourages a 3rd consecutive story from the same section when alternatives exist.
//   T7  persistence uses writeCurrent (generation-fenced), wipeTaste removes the file cleanly, and learnedInterestsForCarry surfaces strong settled sections.
import type { Storage } from './app.contract.d.ts';
import { accountGeneration, writeCurrent } from './api.ts';
import { HOUSE, display, isOpinion, key as topicKey, rankStoriesForRadio, type Story } from './paper-model.ts';
import type { Pick as SurveyPick } from './onboarding-survey.ts';
import { canonicalRoute } from './programme-model.ts';
import { refusedHere } from './refused.ts';

export const TASTE_FILE = 'app:/data/radio-taste.json';
export const MAX_SEEN = 2000;
export const MAX_SECTIONS = 40;
export const MAX_ENTITIES = 200;
export const MAX_KINDS = 10;
export const MAX_SHOWS = 60;
export const SCORE_MIN = -6;
export const SCORE_MAX = 6;
export const HALF_LIFE_MS = 30 * 24 * 60 * 60 * 1000;
const MAX_ENTITY_FEATURES = 5;
const EARLY_SKIP_SECONDS = 30;
const DIVERSITY_PENALTY = 1.4;
const SKIP_SURVEY_PENALTY = 3.5;

export type SeenOutcome = 'heard' | 'skipped' | 'removed' | 'failed';
export type SignalKind = 'heard' | 'skipped' | 'removed' | 'cleared' | 'played' | 'replayed' | 'queued' | 'kept' | 'failed' | 'cut';
export type StoryMeta = {
  key: string;
  section?: string;
  sections?: string[];
  entities?: { id: string; label: string }[];
  kind?: string;
  show?: string;
};
export type FeatureStat = { score: number; pos: number; neg: number; settled?: number; settledScore?: number; updatedAt: number };
export type SeenEntry = { key: string; at: number; outcome: SeenOutcome };
export type TasteState = {
  v: 1;
  seen: SeenEntry[];
  sections: Record<string, FeatureStat>;
  entities: Record<string, FeatureStat>;
  kinds: Record<string, FeatureStat>;
  shows: Record<string, FeatureStat>;
  calibration: { total: number; heard: number; brierSum: number };
};

export type SignalEvent = {
  kind: SignalKind;
  meta: StoryMeta;
  now: number;
  seconds?: number;
  block?: number;
  estSeconds?: number;
  survey?: readonly SurveyPick[];
  /** Engagement probability predicted when playback started (used to settle Brier calibration). */
  predictedProb?: number;
  /** True when the outcome had no pre-start forecast (e.g. recovered without one): update weights, skip calibration. */
  skipCalibration?: boolean;
};

const VALID_OUTCOMES = new Set<SeenOutcome>(['heard', 'skipped', 'removed', 'failed']);
const HOUSE_ID_BY_KEY = new Map<string, string>();
const HOUSE_LABEL_BY_KEY = new Map<string, string>();
for (const h of HOUSE) {
  HOUSE_ID_BY_KEY.set(topicKey(h.id), h.id);
  HOUSE_ID_BY_KEY.set(topicKey(h.label), h.id);
  HOUSE_LABEL_BY_KEY.set(topicKey(h.id), h.label);
  HOUSE_LABEL_BY_KEY.set(topicKey(h.label), h.label);
  HOUSE_LABEL_BY_KEY.set(h.id, h.label);
}
export function canonicalSectionId(raw: string): string {
  const k = topicKey(raw);
  if (k === '') return '';
  return HOUSE_ID_BY_KEY.get(k) ?? k;
}
export function sectionDisplayLabel(raw: string): string {
  const k = topicKey(raw);
  if (k === '') return '';
  return HOUSE_LABEL_BY_KEY.get(k) ?? display(raw);
}
const sectionNorm = canonicalSectionId;
const SURVEY_BIAS: Record<number, number> = { 0: -4.0, 1: -0.35, 2: 0.35, 3: 1.1 };

const isObj = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === 'object' && !Array.isArray(v);
const clamp = (n: number, lo: number, hi: number): number => (Number.isFinite(n) ? Math.min(hi, Math.max(lo, n)) : 0);
const nonNegInt = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) && v > 0 ? Math.min(1_000_000, Math.floor(v)) : 0);
const timeVal = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) && v > 0 ? Math.floor(v) : 0);
const safeKey = (raw: string): string => {
  const k = raw.trim().slice(0, 260);
  return k;
};

export const freshTaste = (): TasteState => ({
  v: 1,
  seen: [],
  sections: {},
  entities: {},
  kinds: {},
  shows: {},
  calibration: { total: 0, heard: 0, brierSum: 0 },
});

const FORBIDDEN_MAP_KEYS = new Set(['__proto__', 'prototype']);
const hasOwn = <T>(m: Record<string, T>, k: string): boolean => Object.prototype.hasOwnProperty.call(m, k);
const ownStat = (m: Record<string, FeatureStat>, k: string): FeatureStat | undefined =>
  k !== '' && !FORBIDDEN_MAP_KEYS.has(k) && hasOwn(m, k) ? m[k] : undefined;
const setOwnStat = (m: Record<string, FeatureStat>, k: string, v: FeatureStat): void => {
  if (k === '' || FORBIDDEN_MAP_KEYS.has(k)) return;
  Object.defineProperty(m, k, { value: v, writable: true, enumerable: true, configurable: true });
};
const cloneStatMap = (m: Record<string, FeatureStat>): Record<string, FeatureStat> => {
  const out: Record<string, FeatureStat> = {};
  for (const [k, v] of Object.entries(m)) setOwnStat(out, k, v);
  return out;
};

function parseStatMap(raw: unknown, max: number): Record<string, FeatureStat> {
  if (!isObj(raw)) return {};
  const entries: [string, FeatureStat][] = [];
  for (const [k, v] of Object.entries(raw)) {
    const clean = safeKey(k);
    if (clean === '' || FORBIDDEN_MAP_KEYS.has(clean) || !isObj(v)) continue;
    const score = clamp(typeof v.score === 'number' ? v.score : 0, SCORE_MIN, SCORE_MAX);
    const pos = nonNegInt(v.pos);
    const neg = nonNegInt(v.neg);
    const settled = nonNegInt(v.settled);
    const settledScore = typeof v.settledScore === 'number' && Number.isFinite(v.settledScore) ? clamp(v.settledScore, SCORE_MIN, SCORE_MAX) : undefined;
    const updatedAt = timeVal(v.updatedAt);
    entries.push([clean, { score, pos, neg, ...(settled > 0 ? { settled } : {}), ...(settledScore !== undefined ? { settledScore } : {}), updatedAt }]);
  }
  if (entries.length > max) {
    entries.sort((a, b) => b[1].updatedAt - a[1].updatedAt || (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0));
    entries.length = max;
  }
  const out: Record<string, FeatureStat> = {};
  for (const [k, v] of entries) setOwnStat(out, k, v);
  return out;
}

/** T1: Read TasteState strictly by shape; corrupt, wrong-typed or oversized files fall back safely without throwing. */
export function parseTaste(text: string | undefined): TasteState {
  const out = freshTaste();
  if (!text) return out;
  try {
    const o = JSON.parse(text);
    if (!isObj(o)) return out;
    if (Array.isArray(o.seen)) {
      const latest = new Map<string, SeenEntry>();
      for (const item of o.seen) {
        if (!isObj(item) || typeof item.key !== 'string') continue;
        const k = safeKey(item.key);
        const outcome = typeof item.outcome === 'string' && VALID_OUTCOMES.has(item.outcome as SeenOutcome) ? (item.outcome as SeenOutcome) : 'heard';
        if (k === '') continue;
        const at = timeVal(item.at);
        const prev = latest.get(k);
        if (!prev || at >= prev.at) latest.set(k, { key: k, at, outcome });
      }
      const list = [...latest.values()];
      list.sort((a, b) => b.at - a.at || (a.key < b.key ? -1 : a.key > b.key ? 1 : 0));
      out.seen = list.slice(0, MAX_SEEN);
    }
    const rawSections = parseStatMap(o.sections, MAX_SECTIONS * 2);
    const mergedSections: Record<string, FeatureStat> = {};
    for (const [k, st] of Object.entries(rawSections)) {
      const ck = canonicalSectionId(k) || k;
      if (FORBIDDEN_MAP_KEYS.has(ck)) continue;
      const prev = ownStat(mergedSections, ck);
      if (!prev) setOwnStat(mergedSections, ck, st);
      else {
        const settled = (prev.settled ?? 0) + (st.settled ?? 0);
        const newest = st.updatedAt >= prev.updatedAt ? st : prev;
        const settledScore = newest.settledScore !== undefined ? newest.settledScore : (prev.settledScore ?? st.settledScore);
        setOwnStat(mergedSections, ck, {
          score: clamp(newest.score, SCORE_MIN, SCORE_MAX),
          pos: prev.pos + st.pos,
          neg: prev.neg + st.neg,
          ...(settled > 0 ? { settled } : {}),
          ...(settledScore !== undefined ? { settledScore: clamp(settledScore, SCORE_MIN, SCORE_MAX) } : {}),
          updatedAt: Math.max(prev.updatedAt, st.updatedAt),
        });
      }
    }
    out.sections = pruneMap(mergedSections, MAX_SECTIONS);
    out.entities = parseStatMap(o.entities, MAX_ENTITIES);
    out.kinds = parseStatMap(o.kinds, MAX_KINDS);
    out.shows = parseStatMap(o.shows, MAX_SHOWS);
    if (isObj(o.calibration)) {
      const total = nonNegInt(o.calibration.total);
      const heard = Math.min(total, nonNegInt(o.calibration.heard));
      const brierSum = typeof o.calibration.brierSum === 'number' && Number.isFinite(o.calibration.brierSum) && o.calibration.brierSum >= 0
        ? Math.min(total, o.calibration.brierSum)
        : 0;
      out.calibration = { total, heard, brierSum };
    }
  } catch {
    return freshTaste();
  }
  return out;
}

export function seenRouteSet(t: TasteState): Set<string> {
  const out = new Set<string>();
  for (const s of t.seen) if (s.key !== '') out.add(s.key);
  return out;
}

function mapHasSignals(m: Record<string, FeatureStat>): boolean {
  for (const v of Object.values(m)) if (v.pos + v.neg > 0) return true;
  return false;
}

export function hasTasteSignals(t: TasteState): boolean {
  return mapHasSignals(t.sections) || mapHasSignals(t.entities) || mapHasSignals(t.kinds) || mapHasSignals(t.shows);
}

/** Extract pure ranking metadata from an Autopaper Story. */
export function storyMetaOf(s: Story): StoryMeta {
  return {
    key: canonicalRoute(s.route),
    ...(s.section !== '' ? { section: s.section } : {}),
    ...(s.sections.length > 0 ? { sections: s.sections } : {}),
    ...(s.entities.length > 0 ? { entities: s.entities } : {}),
    kind: isOpinion(s) ? 'opinion' : 'news',
  };
}

function decayFactor(updatedAt: number, now: number): number {
  if (!(now > 0 && updatedAt > 0 && now > updatedAt)) return 1;
  return Math.pow(0.5, (now - updatedAt) / HALF_LIFE_MS);
}

function metaSectionKeys(meta: StoryMeta): { primary: string; extras: string[] } {
  const primary = meta.section ? sectionNorm(meta.section) : '';
  const extras: string[] = [];
  const seen = new Set<string>();
  if (primary !== '') seen.add(primary);
  for (const sec of meta.sections ?? []) {
    const k = sectionNorm(sec);
    if (k !== '' && !seen.has(k)) { seen.add(k); extras.push(k); }
  }
  return { primary, extras };
}

function metaEntityKeys(meta: StoryMeta): string[] {
  const out: string[] = [];
  const seen = new Set<string>();
  for (const e of meta.entities ?? []) {
    const k = topicKey(e.id !== '' ? e.id : e.label);
    if (k !== '' && !seen.has(k)) {
      seen.add(k);
      out.push(k);
      if (out.length >= MAX_ENTITY_FEATURES) break;
    }
  }
  return out;
}

function surveyMatchForMeta(meta: StoryMeta, survey: readonly SurveyPick[]): { bias: number; skipped: boolean } {
  if (survey.length === 0) return { bias: 0, skipped: false };
  const { primary, extras } = metaSectionKeys(meta);
  const secKeys = new Set<string>([primary, ...extras].filter((x) => x !== ''));
  if (meta.section) secKeys.add(sectionNorm(display(meta.section)));
  const entKeys = new Set<string>();
  for (const e of meta.entities ?? []) {
    const lk = topicKey(e.label);
    if (lk !== '') entKeys.add(lk);
    const ik = topicKey(e.id);
    if (ik !== '') entKeys.add(ik);
  }
  let bias = 0;
  let skipped = false;
  let hits = 0;
  for (const p of survey) {
    const pk = sectionNorm(p.label);
    const rawKey = topicKey(p.label);
    const matched = (pk !== '' && secKeys.has(pk)) || (rawKey !== '' && (secKeys.has(rawKey) || entKeys.has(rawKey)));
    if (!matched) continue;
    const lvl = Math.min(3, Math.max(0, Math.round(p.level)));
    if (lvl === 0) skipped = true;
    bias += SURVEY_BIAS[lvl] ?? 0;
    hits += 1;
    if (hits >= 3) break;
  }
  return { bias: clamp(bias, -4.5, 2.5), skipped };
}

function predictMetaProb(meta: StoryMeta, taste: TasteState, survey: readonly SurveyPick[], now: number): { prob: number; skippedBySurvey: boolean } {
  let logit = 0;
  const { primary, extras } = metaSectionKeys(meta);
  if (primary !== '') {
    const st = ownStat(taste.sections, primary);
    if (st) logit += st.score * decayFactor(st.updatedAt, now);
  }
  if (extras.length > 0) {
    let extraSum = 0;
    for (const k of extras) {
      const st = ownStat(taste.sections, k);
      if (st) extraSum += st.score * decayFactor(st.updatedAt, now) * 0.4;
    }
    logit += clamp(extraSum, -1.5, 1.5);
  }
  const entKeys = metaEntityKeys(meta);
  if (entKeys.length > 0) {
    let entSum = 0;
    for (const k of entKeys) {
      const st = ownStat(taste.entities, k);
      if (st) entSum += st.score * decayFactor(st.updatedAt, now) * 0.35;
    }
    logit += clamp(entSum, -1.5, 1.5);
  }
  if (meta.kind) {
    const k = topicKey(meta.kind);
    const st = ownStat(taste.kinds, k);
    if (st) logit += st.score * decayFactor(st.updatedAt, now) * 0.5;
  }
  if (meta.show) {
    const k = topicKey(meta.show);
    const st = ownStat(taste.shows, k);
    if (st) logit += st.score * decayFactor(st.updatedAt, now) * 0.6;
  }
  const sv = surveyMatchForMeta(meta, survey);
  logit += sv.bias;
  const p = 1 / (1 + Math.exp(-clamp(logit, -8, 8)));
  return { prob: clamp(p, 0.05, 0.95), skippedBySurvey: sv.skipped };
}

/** Forecasted engagement probability in [0.05, 0.95] from local taste stats and onboarding survey picks. */
export function predictMetaEngagement(meta: StoryMeta, taste: TasteState, survey: readonly SurveyPick[] = [], now = 0): number {
  return predictMetaProb(meta, taste, survey, now).prob;
}

export function predictEngageProb(story: Story, taste: TasteState, survey: readonly SurveyPick[] = [], now = 0): number {
  return predictMetaEngagement(storyMetaOf(story), taste, survey, now);
}

function pruneMap(m: Record<string, FeatureStat>, max: number): Record<string, FeatureStat> {
  const keys = Object.keys(m).filter((k) => k !== '' && !FORBIDDEN_MAP_KEYS.has(k) && hasOwn(m, k));
  if (keys.length > max) {
    keys.sort((a, b) => m[b].updatedAt - m[a].updatedAt || (a < b ? -1 : a > b ? 1 : 0));
    keys.length = max;
  }
  const out: Record<string, FeatureStat> = {};
  for (const k of keys) setOwnStat(out, k, m[k]);
  return out;
}

function bumpFeature(m: Record<string, FeatureStat>, k: string, delta: number, positive: boolean, settled: boolean, now: number): void {
  if (k === '' || FORBIDDEN_MAP_KEYS.has(k) || delta === 0) return;
  const prev = ownStat(m, k);
  const factor = prev ? decayFactor(prev.updatedAt, now) : 1;
  const base = prev ? prev.score * factor : 0;
  const prevSettled = prev?.settledScore !== undefined ? prev.settledScore * factor : undefined;
  const settledCount = (prev?.settled ?? 0) + (settled ? 1 : 0);
  const nextSettledScore = settled ? clamp((prevSettled ?? 0) + delta, SCORE_MIN, SCORE_MAX) : prevSettled;
  setOwnStat(m, k, {
    score: clamp(base + delta, SCORE_MIN, SCORE_MAX),
    pos: (prev?.pos ?? 0) + (positive ? 1 : 0),
    neg: (prev?.neg ?? 0) + (positive ? 0 : 1),
    ...(settledCount > 0 ? { settled: settledCount } : {}),
    ...(nextSettledScore !== undefined ? { settledScore: nextSettledScore } : {}),
    updatedAt: Math.max(prev?.updatedAt ?? 0, timeVal(now)),
  });
}

function signalDelta(ev: SignalEvent): { base: number; positive: boolean; seenOutcome: SeenOutcome | null; settled: boolean } {
  switch (ev.kind) {
    case 'heard': return { base: 1.0, positive: true, seenOutcome: 'heard', settled: true };
    case 'kept': return { base: 1.5, positive: true, seenOutcome: null, settled: false };
    case 'replayed': return { base: 1.5, positive: true, seenOutcome: null, settled: false };
    case 'played': return { base: 1.25, positive: true, seenOutcome: null, settled: false };
    case 'queued': return { base: 1.0, positive: true, seenOutcome: null, settled: false };
    case 'skipped': {
      const early = (ev.seconds ?? 0) < EARLY_SKIP_SECONDS && (ev.block ?? 0) === 0;
      return { base: early ? -1.0 : -0.35, positive: false, seenOutcome: 'skipped', settled: true };
    }
    case 'removed': return { base: -0.8, positive: false, seenOutcome: 'removed', settled: false };
    case 'cleared': return { base: -0.2, positive: false, seenOutcome: 'removed', settled: false };
    case 'cut': return { base: 0, positive: false, seenOutcome: 'skipped', settled: false };
    case 'failed': return { base: 0, positive: false, seenOutcome: 'failed', settled: false };
  }
}

/** T2-T4: Fold one listener signal into a new bounded TasteState (pure: returns a new state object). */
export function recordSignal(taste: TasteState, ev: SignalEvent): TasteState {
  const key = safeKey(ev.meta.key);
  const { base, positive, seenOutcome, settled } = signalDelta(ev);
  const pPred = settled
    ? (ev.predictedProb !== undefined && Number.isFinite(ev.predictedProb)
      ? clamp(ev.predictedProb, 0.05, 0.95)
      : predictMetaProb(ev.meta, taste, ev.survey ?? [], ev.now).prob)
    : 0.5;
  const sections = cloneStatMap(taste.sections);
  const entities = cloneStatMap(taste.entities);
  const kinds = cloneStatMap(taste.kinds);
  const shows = cloneStatMap(taste.shows);
  let seen = taste.seen.slice();
  const calibration = { ...taste.calibration };

  if (key !== '' && seenOutcome !== null) {
    const at = timeVal(ev.now);
    const idx = seen.findIndex((s) => s.key === key);
    if (idx >= 0) seen[idx] = { key, at: Math.max(seen[idx].at, at), outcome: seenOutcome };
    else seen.push({ key, at, outcome: seenOutcome });
    seen.sort((a, b) => b.at - a.at || (a.key < b.key ? -1 : a.key > b.key ? 1 : 0));
    if (seen.length > MAX_SEEN) seen = seen.slice(0, MAX_SEEN);
  }

  if (settled && !ev.skipCalibration) {
    const y = positive ? 1 : 0;
    calibration.total += 1;
    calibration.heard += y;
    calibration.brierSum += (pPred - y) * (pPred - y);
  }

  const modulation = settled ? (positive ? 1.25 - 0.5 * pPred : 0.75 + 0.5 * pPred) : 1;
  const delta = base * modulation;
  if (delta !== 0) {
    const { primary, extras } = metaSectionKeys(ev.meta);
    if (primary !== '') bumpFeature(sections, primary, delta, positive, settled, ev.now);
    for (const sec of extras) bumpFeature(sections, sec, delta * 0.5, positive, settled, ev.now);
    for (const ent of metaEntityKeys(ev.meta)) bumpFeature(entities, ent, delta * 0.5, positive, settled, ev.now);
    if (ev.meta.kind) bumpFeature(kinds, topicKey(ev.meta.kind), delta * 0.5, positive, settled, ev.now);
    if (ev.meta.show) bumpFeature(shows, topicKey(ev.meta.show), delta, positive, settled, ev.now);
  }

  return {
    v: 1,
    seen,
    sections: pruneMap(sections, MAX_SECTIONS),
    entities: pruneMap(entities, MAX_ENTITIES),
    kinds: pruneMap(kinds, MAX_KINDS),
    shows: pruneMap(shows, MAX_SHOWS),
    calibration,
  };
}

/** Ledger-only seen sync (no scores, no calibration): adds `key` only when absent and returns the exact same `taste` reference when already recorded. */
export function markSeenOnly(taste: TasteState, key: string, outcome: SeenOutcome, now: number): TasteState {
  const k = safeKey(key);
  if (k === '') return taste;
  for (const s of taste.seen) if (s.key === k) return taste;
  let seen = taste.seen.slice();
  seen.push({ key: k, at: timeVal(now), outcome });
  seen.sort((a, b) => b.at - a.at || (a.key < b.key ? -1 : a.key > b.key ? 1 : 0));
  if (seen.length > MAX_SEEN) seen = seen.slice(0, MAX_SEEN);
  return { ...taste, seen };
}

/** T5-T6: Rank unseen stories for listening mode using base rank, local taste, survey picks, and section diversity damping.
 *  Cold-start invariant: zero taste signals and zero survey picks returns `rankStoriesForRadio(stories, now)` directly. */
export function rankStoriesForListening(
  stories: Story[],
  now: number,
  taste: TasteState,
  survey: readonly SurveyPick[] = [],
  recentSections: readonly string[] = [],
): Story[] {
  const deduped: Story[] = [];
  const seen = new Set<string>();
  for (const s of stories) {
    const k = canonicalRoute(s.route);
    if (k === '' || seen.has(k)) continue;
    seen.add(k);
    deduped.push(s);
  }
  const base = rankStoriesForRadio(deduped, now);
  if (!hasTasteSignals(taste) && survey.length === 0) return base;
  const len = Math.max(1, base.length);
  const scored = base.map((s, idx) => {
    const meta = storyMetaOf(s);
    const { prob, skippedBySurvey } = predictMetaProb(meta, taste, survey, now);
    const baseScore = 1.0 - idx / len;
    const score = baseScore + (prob - 0.5) * 2.2 - (skippedBySurvey ? SKIP_SURVEY_PENALTY : 0);
    return { s, idx, sec: metaSectionKeys(meta).primary, score };
  });
  scored.sort((a, b) => b.score - a.score || a.idx - b.idx);
  const n = scored.length;
  const used = new Uint8Array(n);
  const altCursor = new Map<string, number>();
  const tail = recentSections.slice(-2).map(sectionNorm);
  const out: Story[] = [];
  let head = 0;
  for (let picked = 0; picked < n; picked++) {
    while (head < n && used[head]) head += 1;
    if (head >= n) break;
    const streakSec = tail.length >= 2 && tail[tail.length - 1] !== '' && tail[tail.length - 1] === tail[tail.length - 2] ? tail[tail.length - 1] : '';
    let bestAt = head;
    if (streakSec !== '' && scored[head].sec === streakSec) {
      let j = Math.max(head + 1, altCursor.get(streakSec) ?? 0);
      while (j < n && (used[j] || scored[j].sec === streakSec)) j += 1;
      altCursor.set(streakSec, j);
      if (j < n) {
        const headEff = scored[head].score - DIVERSITY_PENALTY;
        const altEff = scored[j].score;
        if (altEff > headEff || (altEff === headEff && scored[j].idx < scored[head].idx)) bestAt = j;
      }
    }
    used[bestAt] = 1;
    const chosen = scored[bestAt];
    out.push(chosen.s);
    tail.push(chosen.sec);
    if (tail.length > 2) tail.shift();
  }
  return out;
}

/** T7: Readable topic interests inferred from strong settled local signals, for transparent carry into the listener's notebook at sign-in.
 *  Explicit onboarding survey picks always take precedence (state-carry.ts appends these after explicit picks and dedupes by topicKey). */
export function learnedInterestsForCarry(taste: TasteState): { label: string; level: number }[] {
  const out: { label: string; level: number; strength: number; key: string }[] = [];
  for (const [k, st] of Object.entries(taste.sections)) {
    if ((st.settled ?? 0) < 2) continue;
    const carryScore = st.settledScore !== undefined ? st.settledScore : st.score;
    let level = -1;
    if (carryScore <= -1.5) level = 0;
    else if (carryScore >= 1.5) level = 3;
    else if (carryScore >= 0.7) level = 2;
    if (level < 0) continue;
    const label = sectionDisplayLabel(k);
    if (label === '') continue;
    out.push({ label, level, strength: Math.abs(carryScore), key: k });
  }
  out.sort((a, b) => b.strength - a.strength || (a.key < b.key ? -1 : a.key > b.key ? 1 : 0));
  return out.map(({ label, level }) => ({ label, level }));
}

// ---- persistence (generation-fenced, zero fire-and-forget) ----

const absentError = (e: unknown): boolean => (e as { code?: unknown } | null)?.code === 'ENOENT' || /ENOENT|no such file|not found/i.test(String((e as Error)?.message ?? e));

/** Strict read: only ENOENT counts as an empty ledger. Refused/let-go or I/O errors return `ok: false` so callers never overwrite saved history. */
export async function readTasteStrict(storage: Storage | undefined): Promise<{ state: TasteState; ok: boolean; refused?: boolean }> {
  if (!storage) return { state: freshTaste(), ok: true };
  try { return { state: parseTaste(new TextDecoder().decode(await storage.fs.readFile(TASTE_FILE))), ok: true }; }
  catch (e) {
    if (absentError(e)) return { state: freshTaste(), ok: true };
    if (refusedHere(e)) return { state: freshTaste(), ok: false, refused: true };
    return { state: freshTaste(), ok: false };
  }
}

export async function readTaste(storage: Storage | undefined): Promise<TasteState> {
  return (await readTasteStrict(storage)).state;
}

export async function writeTaste(gen: number, storage: Storage | undefined, taste: TasteState): Promise<boolean> {
  if (!storage || gen !== accountGeneration()) return false;
  return writeCurrent(gen, storage, TASTE_FILE, new TextEncoder().encode(JSON.stringify(taste)));
}

export async function wipeTaste(storage: Storage | undefined): Promise<void> {
  if (!storage) return;
  try { await storage.fs.rm(TASTE_FILE); }
  catch (e) { try { await storage.fs.stat(TASTE_FILE); } catch { return; } throw e; }
}
