// Local seen ledger and four-stroke listening taste model (radio-taste.ts). Failure list T1-T7:
//  T1 parseTaste reads by shape, clamps scores/counts/calibration, bounds seen and maps, and never throws on corrupt/oversized input.
//  T2 recordSignal marks seen for heard/skipped/removed/cleared/failed (NOT queued/played/replayed/kept) and caps seen at MAX_SEEN newest.
//  T3 early skip (<30s, block 0) penalizes harder than late skip; failed playback marks seen with zero topic penalty; plays/replays/queues/keeps boost.
//  T4 calibration updates total/heard/brierSum using the pre-update prediction (p_pred recorded before weights move).
//  T5 cold-start invariant: empty taste + empty survey preserves exact rankStoriesForRadio order; learned preferences reorder unseen stories and respect Skip.
//  T6 diversity damping discourages a 3rd consecutive story from the same section when alternatives exist.
//  T7 persistence uses writeCurrent (generation-fenced), wipeTaste removes the file cleanly, and learnedInterestsForCarry surfaces strong settled sections.
import { describe, expect, test } from 'bun:test';
import {
  MAX_SEEN,
  SCORE_MAX,
  SCORE_MIN,
  TASTE_FILE,
  canonicalSectionId,
  freshTaste,
  hasTasteSignals,
  learnedInterestsForCarry,
  markSeenOnly,
  parseTaste,
  predictEngageProb,
  predictMetaEngagement,
  rankStoriesForListening,
  readTaste,
  readTasteStrict,
  recordSignal,
  sectionDisplayLabel,
  seenRouteSet,
  storyMetaOf,
  wipeTaste,
  writeTaste,
} from './radio-taste.ts';
import { nextGeneration, resetSeam } from './api.ts';
import { rankStoriesForRadio, type Story } from './paper-model.ts';

const NOW = Date.parse('2026-12-25T12:00:00Z');
const mkStory = (route: string, section: string, o: Partial<Story> = {}): Story => ({
  route,
  title: `Story ${route}`,
  dek: `Dek for ${route}.`,
  section,
  words: 400,
  importance: 5,
  sources: 3,
  versions: 1,
  updated: NOW - 3600_000,
  kind: '',
  author: '',
  respondsTo: '',
  entities: [],
  sections: [],
  prominence: 0.6,
  promo: false,
  ...o,
});

function memStorage() {
  const files = new Map<string, Uint8Array>();
  return {
    files,
    storage: {
      fs: {
        readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
        atomicWriteFile: async (p: string, b: Uint8Array) => { files.set(p, b); },
        rm: async (p: string) => { files.delete(p); },
        stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
      },
    } as never,
  };
}

describe('parseTaste (T1)', () => {
  test('T1 handles corrupt, wrong-typed, and oversized payloads safely and clamps bounds', () => {
    for (const bad of [undefined, '', '{not json', '[]', 'null', '42']) {
      expect(parseTaste(bad)).toEqual(freshTaste());
    }
    const hugeSeen = Array.from({ length: MAX_SEEN + 250 }, (_, i) => ({
      key: `pub/s-${i}`,
      at: NOW - i * 1000,
      outcome: i % 2 === 0 ? 'heard' : 'bogus',
    }));
    const raw = JSON.stringify({
      v: 1,
      seen: [...hugeSeen, { key: 'pub/s-0', at: NOW + 5000, outcome: 'skipped' }, { key: '', at: NOW, outcome: 'heard' }],
      sections: {
        world: { score: 999, pos: -5, neg: 2.9, updatedAt: NOW },
        tech_ai: { score: -999, pos: 3, neg: 0, updatedAt: NOW },
        bad: 'not-an-obj',
      },
      calibration: { total: 5, heard: 99, brierSum: 999 },
    });
    const parsed = parseTaste(raw);
    expect(parsed.seen.length).toBe(MAX_SEEN);
    expect(parsed.seen[0]).toEqual({ key: 'pub/s-0', at: NOW + 5000, outcome: 'skipped' });
    expect(parsed.sections.world).toEqual({ score: SCORE_MAX, pos: 0, neg: 2, updatedAt: NOW });
    expect(parsed.sections.tech_ai).toEqual({ score: SCORE_MIN, pos: 3, neg: 0, updatedAt: NOW });
    expect(parsed.sections.bad).toBeUndefined();
    expect(parsed.calibration).toEqual({ total: 5, heard: 5, brierSum: 5 });
  });
});

describe('recordSignal (T2-T4)', () => {
  test('T2 marks seen for terminal outcomes only and bounds seen to MAX_SEEN newest', () => {
    let t = freshTaste();
    for (const kind of ['queued', 'played', 'replayed', 'kept'] as const) {
      t = recordSignal(t, { kind, meta: { key: `p/${kind}`, section: 'world' }, now: NOW });
      expect(seenRouteSet(t).has(`p/${kind}`)).toBe(false);
    }
    for (const kind of ['heard', 'skipped', 'removed', 'cleared', 'failed'] as const) {
      t = recordSignal(t, { kind, meta: { key: `p/${kind}`, section: 'world' }, now: NOW });
      expect(seenRouteSet(t).has(`p/${kind}`)).toBe(true);
    }
    for (let i = 0; i < MAX_SEEN + 40; i++) {
      t = recordSignal(t, { kind: 'heard', meta: { key: `bulk/${i}`, section: 'science' }, now: NOW + i });
    }
    expect(t.seen.length).toBe(MAX_SEEN);
    expect(seenRouteSet(t).has(`bulk/${MAX_SEEN + 39}`)).toBe(true);
    expect(seenRouteSet(t).has('bulk/0')).toBe(false);
  });

  test('T3 early skip penalizes harder than late skip; failed marks seen with zero topic penalty; plays/replays/queues/keeps boost', () => {
    const early = recordSignal(freshTaste(), { kind: 'skipped', meta: { key: 'a', section: 'sports' }, now: NOW, seconds: 5, block: 0 });
    const late = recordSignal(freshTaste(), { kind: 'skipped', meta: { key: 'b', section: 'sports' }, now: NOW, seconds: 75, block: 0 });
    expect(early.sections.sports.score).toBeLessThan(late.sections.sports.score);

    const failed = recordSignal(freshTaste(), { kind: 'failed', meta: { key: 'c', section: 'health' }, now: NOW });
    expect(seenRouteSet(failed).has('c')).toBe(true);
    expect(failed.sections.health).toBeUndefined();
    expect(failed.calibration.total).toBe(0);

    let boosted = freshTaste();
    for (const kind of ['queued', 'played', 'replayed', 'kept'] as const) {
      boosted = recordSignal(boosted, { kind, meta: { key: `k/${kind}`, section: 'science', show: 'Science Hour' }, now: NOW });
    }
    expect(boosted.sections.science.score).toBeGreaterThan(4);
    expect(boosted.shows.sciencehour.score).toBeGreaterThan(4);
  });

  test('T4 calibration updates using pre-update forecast probability', () => {
    const story = mkStory('/pub/a', 'science');
    const t0 = freshTaste();
    const pBefore = predictEngageProb(story, t0, [], NOW);
    expect(pBefore).toBeCloseTo(0.5, 5);
    const t1 = recordSignal(t0, { kind: 'heard', meta: storyMetaOf(story), now: NOW });
    expect(t1.calibration.total).toBe(1);
    expect(t1.calibration.heard).toBe(1);
    expect(t1.calibration.brierSum).toBeCloseTo((pBefore - 1) * (pBefore - 1), 6);

    const p2 = predictEngageProb(story, t1, [], NOW);
    expect(p2).toBeGreaterThan(pBefore);
    const t2 = recordSignal(t1, { kind: 'skipped', meta: storyMetaOf(story), now: NOW, seconds: 3, block: 0 });
    expect(t2.calibration.total).toBe(2);
    expect(t2.calibration.heard).toBe(1);
    expect(t2.calibration.brierSum).toBeCloseTo((pBefore - 1) ** 2 + (p2 - 0) ** 2, 6);
  });
});

describe('rankStoriesForListening (T5-T6)', () => {
  test('T5 cold start preserves exact rankStoriesForRadio order; learned taste and survey Skip reorder unseen stories', () => {
    const stories = [
      mkStory('/pub/w1', 'world', { prominence: 0.9 }),
      mkStory('/pub/s1', 'science', { prominence: 0.6 }),
      mkStory('/pub/t1', 'tech_ai', { prominence: 0.7 }),
    ];
    expect(rankStoriesForListening(stories, NOW, freshTaste(), []).map((s) => s.route))
      .toEqual(rankStoriesForRadio(stories, NOW).map((s) => s.route));

    let taste = freshTaste();
    for (let i = 0; i < 3; i++) {
      taste = recordSignal(taste, { kind: 'heard', meta: { key: `s-${i}`, section: 'science' }, now: NOW });
      taste = recordSignal(taste, { kind: 'skipped', meta: { key: `w-${i}`, section: 'world' }, now: NOW, seconds: 4, block: 0 });
    }
    const ranked = rankStoriesForListening(stories, NOW, taste, []);
    expect(ranked[0].route).toBe('/pub/s1');
    expect(ranked[ranked.length - 1].route).toBe('/pub/w1');

    // Survey Skip pushes Technology below other sections even without prior skips
    const withSkip = rankStoriesForListening(stories, NOW, freshTaste(), [{ label: 'Technology', level: 0 }]);
    expect(withSkip[withSkip.length - 1].route).toBe('/pub/t1');
  });

  test('T6 diversity damping avoids 3 consecutive stories from one section when alternatives exist', () => {
    const stories = [
      mkStory('/pub/s1', 'science', { prominence: 0.8 }),
      mkStory('/pub/s2', 'science', { prominence: 0.79 }),
      mkStory('/pub/s3', 'science', { prominence: 0.78 }),
      mkStory('/pub/w1', 'world', { prominence: 0.75 }),
    ];
    let taste = freshTaste();
    taste = recordSignal(taste, { kind: 'heard', meta: { key: 'x', section: 'science' }, now: NOW });
    const ranked = rankStoriesForListening(stories, NOW, taste, [], ['science', 'science']);
    expect(ranked[0].section).toBe('world');
  });
});

describe('persistence and carry (T7)', () => {
  test('T7 writeTaste is generation-fenced, wipeTaste removes the file, learnedInterestsForCarry surfaces strong settled sections', async () => {
    resetSeam();
    const { files, storage } = memStorage();
    let t = freshTaste();
    for (let i = 0; i < 3; i++) {
      t = recordSignal(t, { kind: 'heard', meta: { key: `sc-${i}`, section: 'science' }, now: NOW });
      t = recordSignal(t, { kind: 'skipped', meta: { key: `sp-${i}`, section: 'sports' }, now: NOW, seconds: 2, block: 0 });
    }
    expect(learnedInterestsForCarry(t)).toEqual([
      { label: 'Science', level: 3 },
      { label: 'Sports', level: 0 },
    ]);

    expect(await writeTaste(0, storage, t)).toBe(true);
    expect(files.has(TASTE_FILE)).toBe(true);
    expect((await readTaste(storage)).sections.science.score).toBeGreaterThan(1.5);

    nextGeneration();
    expect(await writeTaste(0, storage, freshTaste())).toBe(false);
    expect((await readTaste(storage)).sections.science.score).toBeGreaterThan(1.5);

    await wipeTaste(storage);
    expect(files.has(TASTE_FILE)).toBe(false);
  });

  test('T8 readTasteStrict distinguishes ENOENT from refused/I/O errors, and cut marks seen with zero topic penalty', async () => {
    const { storage } = memStorage();
    expect(await readTasteStrict(storage)).toEqual({ state: freshTaste(), ok: true });
    expect(await readTasteStrict(undefined)).toEqual({ state: freshTaste(), ok: true });
    const refusedStorage = {
      fs: {
        readFile: async () => { throw new Error('the answer was let go before this fetch'); },
        atomicWriteFile: async () => undefined,
        rm: async () => undefined,
        stat: async () => ({ size: 0 }),
      },
    } as never;
    expect(await readTasteStrict(refusedStorage)).toEqual({ state: freshTaste(), ok: false, refused: true });
    const ioStorage = {
      fs: {
        readFile: async () => { throw Object.assign(new Error('EIO'), { code: 'EIO' }); },
        atomicWriteFile: async () => undefined,
        rm: async () => undefined,
        stat: async () => ({ size: 0 }),
      },
    } as never;
    expect(await readTasteStrict(ioStorage)).toEqual({ state: freshTaste(), ok: false });

    const cut = recordSignal(freshTaste(), { kind: 'cut', meta: { key: 'pub/cut-1', section: 'world' }, now: NOW });
    expect(seenRouteSet(cut).has('pub/cut-1')).toBe(true);
    expect(cut.seen[0].outcome).toBe('skipped');
    expect(cut.sections.world).toBeUndefined();
    expect(cut.calibration.total).toBe(0);
  });

  test('T9 markSeenOnly is ledger-only and reference-idempotent; O(n log n) diversity ranking handles 2500 stories quickly', () => {
    const base = freshTaste();
    const first = markSeenOnly(base, 'pub/only-1', 'heard', NOW);
    expect(first).not.toBe(base);
    expect(seenRouteSet(first).has('pub/only-1')).toBe(true);
    expect(first.sections).toEqual({});
    expect(first.entities).toEqual({});
    expect(first.kinds).toEqual({});
    expect(first.shows).toEqual({});
    expect(first.calibration).toEqual({ total: 0, heard: 0, brierSum: 0 });
    expect(markSeenOnly(first, 'pub/only-1', 'skipped', NOW + 1000)).toBe(first);

    const sections = ['world', 'tech', 'science', 'sports', 'business'];
    const big: Story[] = Array.from({ length: 2500 }, (_, i) => mkStory(`/p/s-${i}`, sections[i % 5 === 0 ? 0 : i % sections.length], { updated: NOW - i * 1000 }));
    let learned = freshTaste();
    learned = recordSignal(learned, { kind: 'heard', meta: { key: 'pub/w1', section: 'world', kind: 'news' }, now: NOW });
    learned = recordSignal(learned, { kind: 'heard', meta: { key: 'pub/w2', section: 'world', kind: 'news' }, now: NOW });
    const t0 = performance.now();
    const ranked = rankStoriesForListening(big, NOW, learned, [], ['world', 'world']);
    const elapsed = performance.now() - t0;
    expect(ranked.length).toBe(2500);
    expect(new Set(ranked.map((s) => s.route)).size).toBe(2500);
    expect(ranked[0].section).not.toBe('world');
    expect(elapsed).toBeLessThan(500);
  });

  test('T10 canonicalSectionId/settled gating prevent contradictory carry; predictedProb and skipCalibration govern Brier settlement', async () => {
    const { boundSnapshot, buildStateCarryText } = await import('./state-carry.ts');
    expect(canonicalSectionId('tech_ai')).toBe('tech_ai');
    expect(canonicalSectionId('Technology')).toBe('tech_ai');
    expect(sectionDisplayLabel('tech_ai')).toBe('Technology');
    expect(sectionDisplayLabel('techai')).toBe('Technology');

    // Two unsettled queues on tech_ai must NOT emit any learned notebook preference.
    let queued = freshTaste();
    queued = recordSignal(queued, { kind: 'queued', meta: { key: 'p/t1', section: 'tech_ai' }, now: NOW });
    queued = recordSignal(queued, { kind: 'queued', meta: { key: 'p/t2', section: 'tech_ai' }, now: NOW });
    expect(queued.calibration.total).toBe(0);
    expect(learnedInterestsForCarry(queued)).toEqual([]);

    // Legacy 'techai' key normalizes to 'tech_ai' on parseTaste.
    const legacyParsed = parseTaste(JSON.stringify({
      v: 1, seen: [], entities: {}, kinds: {}, shows: {},
      sections: { techai: { score: 2.2, pos: 2, neg: 0, settled: 2, updatedAt: NOW } },
      calibration: { total: 2, heard: 2, brierSum: 0.5 },
    }));
    expect(legacyParsed.sections.tech_ai).toBeDefined();
    expect(legacyParsed.sections.techai).toBeUndefined();
    expect(learnedInterestsForCarry(legacyParsed)).toEqual([{ label: 'Technology', level: 3 }]);

    // Explicit Technology: skip wins over learned Technology (no Techai: deep contradiction).
    const snap = boundSnapshot({
      interests: [{ label: 'Technology', level: 0 }, ...learnedInterestsForCarry(legacyParsed)],
      queue: [],
      heard: [],
    });
    expect(buildStateCarryText(snap)).toBe('## Interests & intensity\n- Technology: skip\n');

    // predictedProb settles the original pre-start forecast (0.5 -> Brier 0.25), not the drifted score.
    let drifted = freshTaste();
    drifted = recordSignal(drifted, { kind: 'queued', meta: { key: 'p/w2', section: 'world' }, now: NOW });
    expect(predictMetaEngagement({ key: 'p/w1', section: 'world' }, drifted, [], NOW)).toBeGreaterThan(0.7);
    const settled = recordSignal(drifted, { kind: 'heard', meta: { key: 'p/w1', section: 'world' }, now: NOW, predictedProb: 0.5 });
    expect(settled.calibration.total).toBe(1);
    expect(settled.calibration.brierSum).toBeCloseTo(0.25, 6);

    // skipCalibration keeps calibration untouched while still recording weight & seen.
    const noCal = recordSignal(freshTaste(), { kind: 'heard', meta: { key: 'p/w3', section: 'world' }, now: NOW, skipCalibration: true });
    expect(noCal.calibration.total).toBe(0);
    expect(seenRouteSet(noCal).has('p/w3')).toBe(true);
    expect(noCal.sections.world.settled).toBe(1);

    // Settled-only carry: 2 late skips + 4 unsettled queues on science must NOT flip carry to Science: deep.
    let mixed = freshTaste();
    mixed = recordSignal(mixed, { kind: 'skipped', meta: { key: 'p/sc1', section: 'science' }, now: NOW, seconds: 40, block: 0 });
    mixed = recordSignal(mixed, { kind: 'skipped', meta: { key: 'p/sc2', section: 'science' }, now: NOW, seconds: 40, block: 0 });
    for (let i = 0; i < 4; i++) {
      mixed = recordSignal(mixed, { kind: 'queued', meta: { key: `p/scq${i}`, section: 'science' }, now: NOW });
    }
    expect(mixed.sections.science.score).toBeGreaterThan(1.5);
    expect(mixed.sections.science.settledScore).toBeLessThan(0);
    expect(learnedInterestsForCarry(mixed)).toEqual([]);
  });

  test('T11 Object.prototype keys (constructor, toString, __proto__) never poison predictions, updates, or parseTaste', () => {
    let t = freshTaste();
    for (let i = 0; i < 3; i++) {
      t = recordSignal(t, { kind: 'skipped', meta: { key: `p/w-${i}`, section: 'world' }, now: NOW, seconds: 5, block: 0 });
    }
    const skipSurvey = [{ label: 'World', level: 0 }];
    expect(predictMetaEngagement({ key: 'p/b', section: 'world', show: 'Constructor' }, t, skipSurvey, NOW)).toBeCloseTo(0.05, 6);
    expect(predictMetaEngagement({ key: 'p/c', section: 'constructor' }, t, [], NOW)).toBeCloseTo(0.5, 6);
    expect(predictMetaEngagement({ key: 'p/d', section: 'world', entities: [{ id: 'constructor', label: 'Constructor' }] }, t, skipSurvey, NOW)).toBeCloseTo(0.05, 6);

    const rec = recordSignal(freshTaste(), {
      kind: 'heard',
      meta: { key: 'p/x', section: 'world', show: 'Constructor', entities: [{ id: 'constructor', label: 'Constructor' }] },
      now: NOW,
    });
    expect(rec.entities.constructor.score).toBeGreaterThan(0);
    expect(Number.isFinite(rec.entities.constructor.score)).toBe(true);
    expect(rec.shows.constructor.score).toBeGreaterThan(0);
    expect(Number.isFinite(rec.shows.constructor.score)).toBe(true);
    expect(predictMetaEngagement({ key: 'p/x2', show: 'Constructor' }, rec, [], NOW)).toBeGreaterThan(0.5);

    const parsed = parseTaste('{"v":1,"seen":[],"sections":{"constructor":{"score":2,"pos":3,"neg":0,"settled":3,"settledScore":2,"updatedAt":1700000000000},"toString":{"score":1,"pos":1,"neg":0,"updatedAt":1700000000000},"__proto__":{"score":5,"pos":9,"neg":0,"updatedAt":1700000000000}},"entities":{},"kinds":{},"shows":{},"calibration":{"total":0,"heard":0,"brierSum":0}}');
    expect(Object.prototype.hasOwnProperty.call(parsed.sections, 'constructor')).toBe(true);
    expect(parsed.sections.constructor).toMatchObject({ score: 2, pos: 3, neg: 0, settled: 3, settledScore: 2, updatedAt: 1_700_000_000_000 });
    expect(Object.prototype.hasOwnProperty.call(parsed.sections, 'tostring')).toBe(true);
    expect(parsed.sections.tostring).toMatchObject({ score: 1, pos: 1, neg: 0 });
    expect(Object.prototype.hasOwnProperty.call(parsed.sections, '__proto__')).toBe(false);
    expect(Object.prototype.hasOwnProperty.call(Object.prototype, 'score')).toBe(false);
    expect(hasTasteSignals(parsed)).toBe(true);
  });
});
