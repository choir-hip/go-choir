// The fluid four-style tetramark (owner, 2026-12-18: "much more fluid ... I like all 4. We should use them all. Alternating or randomly ... a light colored
// sharp pyramid emerges. That shouldn't be there ... rather than crossfading, we should be able to smoothly continuously cycle between them since they all
// start and end at the neutral position"). Failure list, written first:
//  F1 a filled solid (the light pyramid) is drawn behind the blades, in the bar's mark or in the large one.
//  F2 a phrase does not begin and end on the exact brand drawing with no velocity (so a style change would need a cross-fade), in any style, at either scale.
//  F3 the roll of "working" kinks at a phrase's boundary (the glide's value and slope must be 0 and 1 for every amplitude), or does not advance 120 degrees a phrase.
//  F4 the style sequence repeats a style in a row (the wrap included), the root's mkStyle can stay where it was, or a second clock read is added (exact-facts pins them).
//  F5 the 3D amounts are the same at 36 pt and 144 pt (the small mark must be gentler), or the style numbers lose the owner's amplitudes.
//  F6 the bar's mark moves at 5 fps while idle (it must run every frame whenever Reduce Motion is off), or a one-shot (press, tray) has a hard start or end.
//  F7 the large mark still remounts on a state change (the `markpop` flash) or reads its own choreography instead of the shared one.
// The contract's arithmetic cannot be run here, so (as mobile/scripts/check-tetramark-projection.py does) the formulas are PORTED below, the four styles' rows are READ
// from the contract, and the contract text is pinned to the formulas the port assumes.
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';

const here = import.meta.dir;
const read = (f: string): string => readFileSync(join(here, f), 'utf8');
const TM = read('tetramark.contract');
const MARK = read('mark.contract');
const MEMBERS = read('members-mark.contract');
const DATA = /  \/\/ BEGIN tetramark-data[\s\S]*?  \/\/ END tetramark-data\n/;
const TM_CODE = TM.replace(DATA, '');
const noComments = (s: string): string => s.split('\n').map((l) => l.replace(/^\s*\/\/.*$/, '')).join('\n');
const TAU = 6.2831853;
const THIRD = 2.0943951;

// ---- what the contract says, read ----
const rows = (): number[][] => {
  const body = TM.split('fn tCo(): number[][] = [')[1].split('\n\n')[0].split('\nfn ')[0];
  return [...body.matchAll(/\[([-\d., ]+)\]/g)].map((m) => m[1].split(',').map(Number));
};
const CO = rows();
const SEQ = TM.match(/fn tSeq\(\): number\[\] = \[([\d, ]+)\]/)![1].split(',').map(Number);

// ---- the port of tPhrase / tPhBlade / tEdgeTurn / tEdge ----
const env = (u: number): number => 0.5 - 0.5 * Math.cos(TAU * u);
const clamp01 = (x: number): number => Math.min(1, Math.max(0, x));
const quint = (x: number): number => { const c = clamp01(x); return c * c * c * (10 - 15 * c + 6 * c * c); };
const edgeTurn = (u: number): number => quint((u - 0.08) / 0.84);
const edgeAxis = (i: number): number => (i === 0 ? 0.953 : i === 1 ? -1.176 : 3.105);
/** The 24 numbers of tPhrase. kind: 0 idle sway, 1 edge-hinge 120 degree turn, 2 full turn. */
function phrase(style: number, u: number, gain: number, ks: number, slot = 0, kind = 0): number[] {
  const c = CO[style];
  const w = TAU * u;
  const g = env(u) * gain;
  const roll = kind === 1 ? (slot + edgeTurn(u)) * THIRD : kind === 2 ? edgeTurn(u) * TAU : g * c[20] * Math.sin(w);
  const dx = ks < 0.85 ? g * 0.105 * (0.82 * Math.sin(w) - 0.285 * Math.sin(2 * w)) : g * c[22] * Math.sin(w + 1);
  const dy = ks < 0.85 ? g * 0.105 * (0.57 * Math.sin(w) + 0.41 * Math.sin(2 * w)) : g * c[12] * Math.sin(w);
  const out = [
    roll,
    g * ks * c[0] * (1 + c[1] * Math.sin(c[2] * w + c[3])),
    edgeAxis(slot % 3) + c[4] + c[5] * w,
    c[6] + c[7] * Math.sin(w),
    g * ks * c[8] * (0.55 + 0.45 * Math.sin(c[9] * w + c[10])),
    1 + g * c[11],
    1,
    dx,
    dy,
  ];
  for (let i = 0; i < 3; i++) {
    const b = w - i * c[14];
    const bump = 0.5 - 0.5 * Math.cos(b);
    out.push(g * (c[15] * Math.sin(b) + c[21] * Math.sin(2 * b + 1)), g * c[16] * bump, 1 + g * c[17] * bump, 1 - g * c[18] * bump, g * ks * c[19] * (0.5 + 0.5 * Math.sin(b)));
  }
  return out;
}
const NEUTRAL = [0, 0, 0, 0, 0, 1, 1, 0, 0, 0, 0, 1, 1, 0, 0, 0, 1, 1, 0, 0, 0, 1, 1, 0];
const FREE_AXIS = new Set([2, 3]); // the axis (azimuth, elevation) means nothing while the tumble is 0
const GAINS = [1, 0.78, 0.6, 1.0, 0.28];

describe('the four styles are read from the contract', () => {
  test('the table is four rows of 23 numbers, and the style numbers keep the owner\'s amplitudes', () => {
    expect(CO.length).toBe(4);
    for (const r of CO) expect(r.length).toBe(23);
    // glide amplitudes 0.32, 0.20, 0.10, 0.25 (Liquid Silk, Kinetic Sculpture, Porcelain Drift, Fluid Classic Wave)
    expect(CO.map((r) => r[13])).toEqual([0.32, 0.2, 0.1, 0.25]);
    // Edge-Fold 120 and Kinetic Edge-Swing 120 keep strong 3D lift and near-in-plane edge hinges
    expect(CO[0][6]).toBe(0);
    expect(CO[1][0] * (1 + CO[1][1])).toBeCloseTo(0.9504, 2);
    expect(CO[1][8]).toBeCloseTo(0.78, 2);
    // the glide never runs backward (slope 1 - 2a >= 0)
    for (const r of CO) expect(r[13]).toBeLessThanOrEqual(0.5);
  });
});

describe('F1 no filled solid: the blades only', () => {
  test('tetramark.contract builds and draws no face, outside its generated data', () => {
    for (const bad of ['tfacePts', 'fcs', 'fill2', 'fb > 0.01', '[0, 1, 2, 3].map(f =>', 'derive fb', 'derive sps', 'th.accent2']) expect(TM_CODE).not.toContain(bad);
    const scene = TM_CODE.split('\n').find((l) => l.startsWith('fn tscene'))!;
    expect(scene).toContain('): TetraPoly[] = ord.map(i => TetraPoly(id=i,'); // one polygon per blade in depth order, nothing concatenated before or after
    expect(scene).not.toContain('.concat(');
    expect(scene).toContain('1 - tat(ws, i) * 0.36 * (1 - tat(tarr(nT, i), 3))'); // the blades keep the subtle directional light
  });
  test('mark.contract has no faces, no face data, no remount flash', () => {
    for (const bad of ['facePts', 'mdFX', 'mdFY', 'mdFZ', 'markpop', 'for k in [state]', 'fn scene(', 'tint2', 'th.accent2']) expect(noComments(MARK)).not.toContain(bad);
    expect(MEMBERS).not.toContain('mdFX');
  });
});

describe('F2 a phrase begins and ends on the brand drawing with no velocity, so no style needs a cross-fade', () => {
  for (const style of [0, 1, 2, 3]) {
    test(`style ${style}: u = 0 and u = 1 are the exact drawing (every number), and nothing is moving there, at both scales and every gain`, () => {
      const h = 1e-6;
      for (const ks of [0.68, 1]) {
        for (const gain of GAINS) {
          for (const [u, side] of [[0, 1], [1, -1]] as const) {
            const p = phrase(style, u, gain, ks, 0, 0);
            const q = phrase(style, u + side * h, gain, ks, 0, 0);
            p.forEach((v, k) => {
              if (FREE_AXIS.has(k)) return;
              expect(Math.abs(v - NEUTRAL[k])).toBeLessThan(1e-9);
              expect(Math.abs(q[k] - v) / h).toBeLessThan(1e-4);
            });
          }
        }
      }
    });
  }
  test('every departure from the drawing is multiplied by the envelope, which is 0 with slope 0 at both ends', () => {
    expect(env(0)).toBe(0);
    expect(env(1)).toBeCloseTo(0, 12);
    const h = 1e-6;
    expect(Math.abs(env(h) - env(0)) / h).toBeLessThan(1e-5);
    expect(Math.abs(env(1 - h) - env(1)) / h).toBeLessThan(1e-5);
    // the contract multiplies by it: g = tbump(u) x gain is the one factor every term reads
    expect(TM).toContain('[6.2831853 * tat(ph, 1), tbump(tat(ph, 1)) * tat(ph, 4), tat(ph, 3), tat(ph, 1), tat(ph, 0)]');
    expect(TM).toContain('fn tbump(x: number): number = 0.5 - 0.5 * cos(6.2831853 * x)');
  });
  test('no cross-fade: a phrase is one style\'s row, chosen once, never two blended', () => {
    expect(TM).toContain('fn tPhHead(h: number[]): number[] = tarr([h].map(g => g.concat(tarr(tCo(), tat(g, 2)))), 0)');
    const tphrase = TM_CODE.split('\n').find((l) => l.startsWith('fn tPhrase'))!;
    expect(tphrase).toContain('fn tPhrase(ph: number[]): number[]'); // one list in, one pose out
    expect(tphrase).not.toMatch(/tmix|tl\(/); // nothing is mixed between styles
    expect(TM_CODE).not.toMatch(/crossfade|cross-fade between styles/i);
  });
  test('the pose at a style change is the same whichever styles meet: every number and slope is equal across the boundary (roll excepted: it continues)', () => {
    // phrase n in style a ends where phrase n+1 in style b begins: compare the end of a with the start of b
    for (const a of [0, 1, 2, 3]) {
      for (const b of [0, 1, 2, 3]) {
        const end = phrase(a, 1, 1, 1, 0, 1);
        const start = phrase(b, 0, 1, 1, 1, 1);
        end.forEach((v, k) => { if (!FREE_AXIS.has(k)) expect(Math.abs(v - start[k])).toBeLessThan(1e-9); });
      }
    }
  });
});

describe('F3 edge-hinge 3D rotation flattening into 120 degrees a phrase', () => {
  test('tEdgeTurn holds flat at 0 while the mark first hinges off an edge, sweeps smoothly to 1 while lifted, and flattens with zero slope at both ends', () => {
    expect(edgeTurn(0)).toBe(0);
    expect(edgeTurn(0.08)).toBe(0);
    expect(edgeTurn(0.5)).toBeCloseTo(0.5, 9);
    expect(edgeTurn(0.92)).toBe(1);
    expect(edgeTurn(1)).toBe(1);
    let prev = 0;
    for (let n = 1; n <= 1000; n++) { const g = edgeTurn(n / 1000); expect(g).toBeGreaterThanOrEqual(prev - 1e-12); prev = g; }
    expect(TM).toContain('fn tEdgeTurn(u: number): number = tquint(tclamp((u - 0.08) / 0.84))');
    expect(TM).toContain('fn tEdge(i: number): number = i == 0 ? 0.953 : (i == 1 ? -1.176 : 3.105)');
  });
  test('roll at the start of phrase n is n thirds of a turn, in every style, and settles flat with zero slope across every boundary', () => {
    for (const style of [0, 1, 2, 3]) {
      for (let slot = 0; slot < 6; slot++) {
        expect(phrase(style, 0, 1, 1, slot, 1)[0]).toBeCloseTo(slot * THIRD, 6);
        expect(phrase(style, 1, 1, 1, slot, 1)[0]).toBeCloseTo((slot + 1) * THIRD, 6);
      }
    }
    const h = 1e-6;
    for (const a of [0, 1, 2, 3]) for (const b of [0, 1, 2, 3]) {
      const before = (phrase(a, 1, 1, 1, 0, 1)[0] - phrase(a, 1 - h, 1, 1, 0, 1)[0]) / h;
      const after = (phrase(b, h, 1, 1, 1, 1)[0] - phrase(b, 0, 1, 1, 1, 1)[0]) / h;
      expect(Math.abs(before)).toBeLessThan(1e-4);
      expect(Math.abs(after)).toBeLessThan(1e-4);
    }
  });
  test('the contract rotates active motions along an edge into 120 degrees and keeps idle as a calm sway', () => {
    expect(TM).toContain('tat(ph, 5) == 1 ? (tat(z, 4) + tEdgeTurn(tat(z, 3))) * 2.0943951');
    expect(TM).toContain('(m == "working" or m == "playing" or m == "listening") ? 1 : 0');
  });
  test('a handoff keeps the picture and takes the short way round: roll is wrapped by whole turns (the drawing is not three-fold symmetric, so thirds would swap the blades)', () => {
    const cap = TM_CODE.split('\n').find((l) => l.startsWith('fn tCapture'))!;
    expect(cap).toContain('(k < 3 or k == 9 or k == 14 or k == 19) ? twrap(v) : v');
    expect(TM).toContain('fn twrap(a: number): number = a - 6.2831853 * floor((a + 3.1415927) / 6.2831853)');
    // the pose after a handoff at roll 100 degrees is the same picture, within a half turn
    const wrap = (a: number): number => a - TAU * Math.floor((a + Math.PI) / TAU);
    expect(wrap(5.5)).toBeCloseTo(5.5 - TAU, 9);
    expect(Math.abs(wrap(37 * THIRD))).toBeLessThanOrEqual(Math.PI);
  });
});

describe('F4 the style sequence', () => {
  test('12 steps, no style twice in a row (the wrap included), each of the four three times', () => {
    expect(SEQ.length).toBe(12);
    for (let i = 0; i < 12; i++) expect(SEQ[i]).not.toBe(SEQ[(i + 1) % 12]);
    for (const s of [0, 1, 2, 3]) expect(SEQ.filter((x) => x === s).length).toBe(3);
    expect(TM).toContain('tat(tSeq(), (sty * 3 + floor(ee / T)) % 12)');
  });
  test('from any start, every run of phrases uses all four styles and never repeats one in a row', () => {
    for (let sty = 0; sty < 4; sty++) {
      const run = Array.from({ length: 36 }, (_, slot) => SEQ[(sty * 3 + slot) % 12]);
      for (let i = 1; i < run.length; i++) expect(run[i]).not.toBe(run[i - 1]);
      expect(new Set(run)).toEqual(new Set([0, 1, 2, 3]));
    }
  });
  test('mkStyle moves on at every change of motion by one to three places (never zero), after the capture, with the clock read already there', () => {
    const next = (s: number, now: number): number => (s + 1 + (Math.floor(now / 137) % 3)) % 4;
    for (let s = 0; s < 4; s++) for (let now = 0; now < 5000; now += 13) expect(next(s, now)).not.toBe(s);
    const entered = MEMBERS.split('  action mkEntered\n')[1].split('\n  task ')[0];
    const lines = entered.split('\n').map((l) => l.trim()).filter(Boolean);
    expect(lines).toEqual([
      'let now = performanceNow()',
      'mkFrom = tCapture(mkCur, now - mkSince, mkFrom, ri.micLevel, mkStyle)', // the pose on screen is the old style's: captured first
      'mkStyle = (mkStyle + 1 + floor(now / 137) % 3) % 4',
      'mkPrev = mkCur',
      'mkCur = mkMotion',
      'mkSince = now',
    ]);
    expect(MEMBERS.match(/performanceNow\(\)/g)!.length).toBe(2); // exact-facts pins exactly mkEntered's and mkStep's
    expect(MEMBERS).toContain('state mkStyle = 0');
    expect(read('app.contract')).toMatch(/\n {4}mkFrom\n {4}mkStyle\n/);
  });
});

describe('F5 scale-aware: the small mark is gentler than the large', () => {
  test('3D amounts (tumble, beta, each blade\'s beta) scale by 0.68 below 52 pt and 1 above; the flat motion does not', () => {
    for (const style of [0, 1, 2, 3]) {
      for (let n = 1; n < 100; n++) {
        const u = n / 100;
        const small = phrase(style, u, 1, 0.68, 0, 0);
        const large = phrase(style, u, 1, 1, 0, 0);
        expect(small[1]).toBeCloseTo(0.68 * large[1], 12);
        expect(small[4]).toBeCloseTo(0.68 * large[4], 12);
        for (const k of [13, 18, 23]) expect(small[k]).toBeCloseTo(0.68 * large[k], 12);
        for (const k of [0, 5, 9, 10, 11, 12]) expect(small[k]).toBeCloseTo(large[k], 12);
      }
    }
    // Small mark traces a diagonal figure-8 inside its bounding box (non-zero mid-phrase, neutral at ends).
    const smallMid = phrase(0, 0.25, 0.78, 0.68, 0, 0);
    expect(Math.hypot(smallMid[7], smallMid[8])).toBeGreaterThan(0.04);
    expect(TM).toContain('derive ph = tPh(motion, ms / 1000, mkStyle, size < 52 ? 0.68 : 1, level)');
    expect(MARK).toContain('size < 52 ? 0.68 : 1');
    expect(TM).toContain('tPh(m, max(0, ms) / 1000, sty, 0.68, lv)'); // the capture is of the bar's 36 pt mark
  });
  test('Edge-Fold 120 and Kinetic Edge-Swing 120 reach rich 3D lift at the large scale, and the small is 0.68 of that', () => {
    let tum0 = 0; let tum1 = 0; let bet1 = 0;
    for (let n = 0; n <= 1000; n++) {
      const p0 = phrase(0, n / 1000, 1, 1, 0, 1);
      const p1 = phrase(1, n / 1000, 1, 1, 1, 1);
      tum0 = Math.max(tum0, p0[1]); tum1 = Math.max(tum1, p1[1]); bet1 = Math.max(bet1, p1[4]);
    }
    expect(tum0).toBeGreaterThan(0.82); expect(tum0).toBeLessThanOrEqual(1.05);
    expect(tum1).toBeGreaterThan(0.75); expect(tum1).toBeLessThanOrEqual(0.96);
    expect(bet1).toBeGreaterThan(0.68); expect(bet1).toBeLessThanOrEqual(0.80);
  });
});

describe('F6 the bar\'s mark runs every frame, and its one-shots are tactile', () => {
  test('markFrame runs whenever Reduce Motion is off (paused during launchLoading so Owner.shared hydrates without contention); no 200 ms idle trickle remains; Reduce Motion keeps only the cross-fade', () => {
    const c = noComments(MEMBERS);
    expect(c).toContain('derive mkHot = (launchLoading == false or layer == "menu") and (th.reducedMotion == false or mkT - mkSince < 400)');
    expect(c).toContain('task markFrame when mkHot\n    every(frame, mkStep)');
    for (const bad of ['every(200', 'markIdle', 'mkIdle', 'au.signedIn', 'bi.state != "idle"']) expect(c).not.toContain(bad);
  });
  test('press and tray ease with a quintic and a damped cosine: 0 to 1 (a little over) and 1 to 0, with zero slope where they settle', () => {
    const quint = (x: number): number => { const c = Math.min(1, Math.max(0, x)); return c * c * c * (10 - 15 * c + 6 * c * c); };
    const settle = (x: number): number => { const c = Math.min(1, Math.max(0, x)); return 1 - (1 - c) ** 3 * Math.cos(4.712389 * c); };
    const spring = (x: number): number => { const c = Math.min(1, Math.max(0, x)); return (1 - c) ** 3 * Math.cos(7.853982 * c); };
    expect(quint(0)).toBe(0); expect(quint(1)).toBe(1);
    expect(settle(0)).toBe(0); expect(settle(1)).toBeCloseTo(1, 12); expect(spring(0)).toBe(1); expect(spring(1)).toBeCloseTo(0, 12);
    const h = 1e-6;
    expect(Math.abs(settle(1) - settle(1 - h)) / h).toBeLessThan(1e-5); expect(Math.abs(spring(1) - spring(1 - h)) / h).toBeLessThan(1e-5);
    let top = 0; for (let n = 0; n <= 1000; n++) top = Math.max(top, settle(n / 1000));
    expect(top).toBeGreaterThan(1.02); expect(top).toBeLessThan(1.12);
    // the press's blades are a beat apart, and the tray's roll is a snappy, centroid-compensated cascade that starts immediately when the launcher opens
    expect(TM).toContain('tDown(ee - 0.03 * i)');
    expect(TM).toContain('fn tTrayS(ee: number, i: number): number = tSettle((ee - 0.025 * i) / 0.32)');
    expect(TM).toContain('2.0943951 * (open ? si - s0 : s0 - si)');
    expect(TM).toContain('0.12 * sin(r), 0.12 * (1 - cos(r))');
    expect(TM).toContain('"trayOpen" or m == "trayClose" ? 0.06');
    expect(noComments(MEMBERS)).toContain('derive mkMotion = (layer == "menu" or mkT - mkCloseAt < 380) ? mkBase : (mkPressed ? "pressed" : mkBase)');
    expect(TM).not.toContain('tback((ee');
  });
  test('launch screen scraps DVD motion and renders a centered, larger-than-screen zoom-out Tetramark on Core Animation (backboardd) from frame 0 with zero mkT contention', () => {
    const radio = read('radio.contract');
    const app = read('app.contract');
    const mradio = read('members-radio.contract');
    // DVD bouncer is completely removed
    for (const bad of ['RadioLoadingBouncer', 'dvdTri', 'dvdHash', 'dvdSeed', 'radio-loading-bouncer']) {
      expect(radio).not.toContain(bad);
      expect(app).not.toContain(bad);
    }
    // RadioPage and TransportDeck must NOT inject mkT so loaded pages never re-evaluate 60x/sec
    const transport = radio.split('component TransportDeck')[1].split('component RadioPage')[0];
    const page = radio.split('component RadioPage')[1];
    expect(transport).not.toContain('mkT: number');
    expect(page).not.toContain('mkT: number');
    // Root mounts the launch hero continuously from frame 0 (pg.top == "") through pg.top == "radio:" hydration
    expect(mradio).toContain('derive launchLoading = (pg.top == "" or pg.top == "radio:") and radioLoading and onbd == false and authOpen == false');
    expect(app).toContain('if launchLoading');
    expect(app).toContain('testId="radio-loading"');
    expect(app).toContain('TetraMarkLaunchHero(testId="radio-loading-mark")');
    expect(app).toContain('-exact-exit-animation=(th.reducedMotion ? "none" : "launchFadeOut 220ms ease-out both")');
    // TetraMarkLaunchHero starts larger than any phone screen (360 x 3.5 = 1260 pt -> 223 pt), injects no mkT, and keeps every keyframe Core Animation box_eligible
    const hero = TM.split('component TetraMarkLaunchHero')[1];
    expect(hero).not.toContain('mkT');
    expect(hero).toContain('width=360 height=360 scale=0.62');
    expect(hero).toContain('launchZoom 1700ms cubic-bezier(0.16, 1, 0.3, 1) both');
    expect(hero).toContain('TetraMarkFace(pose=rest, size=360, step=-2');
    for (const kf of ['keyframes launchZoom', 'keyframes launchSpin', 'keyframes launchBreathe', 'keyframes launchBlade0', 'keyframes launchBlade1', 'keyframes launchBlade2', 'keyframes launchFadeOut']) {
      expect(TM).toContain(kf);
    }
    const kfBlock = TM.split('keyframes launchZoom')[1].split('\nfn ')[0];
    expect(kfBlock).toContain('from scale=3.5 opacity=0.4');
    expect(kfBlock).toContain('to scale=0.62 opacity=1');
    // Core Animation box_eligible invariants: no transform=, no % translate, no color keyframes
    expect(kfBlock).not.toMatch(/transform=|translate="[^"]*%[^"]*"|background-color|light-dark/);
    // Starting span 360 * 3.5 = 1260 pt overflows even an iPhone Pro Max (440 x 956 pt), settling at 223.2 pt centered
    expect(360 * 3.5).toBeGreaterThan(1000);
    expect(360 * 0.62).toBeCloseTo(223.2, 1);
  });
  test('app.json keeps Hermes on main placement while cross-answer shared promises exist, and bounded HTTP callers forward exactTimeout', () => {
    const appJson = JSON.parse(read('app.json')) as { typescript?: { placement?: string; platforms?: Record<string, { placement?: string }> } };
    expect(appJson.typescript?.placement).toBeUndefined();
    expect(appJson.typescript?.platforms).toBeUndefined();
    expect(read('api.ts')).toContain('exactTimeout: timeoutMs ?? TIMEOUT_MS');
    expect(read('paper.ts')).toContain('if (!opts?.timeoutMs && frontInflight');
    expect(read('paper.ts')).toContain('getJSON(FRONT_PATH, { limit: want }, opts?.timeoutMs)');
    expect(read('radio-bridge.ts')).toContain('r.fetchFront(ms)');
    expect(read('texture-edit.ts')).toContain('this.net.json(path, { ...opts, timeoutMs: this.timeoutMs })');
  });
});

describe('F7 the large mark is the same design', () => {
  test('MarkAt runs the shared phrase engine and draws through TetraMarkFace, with the owner\'s tints, steps and still pose, and keeps its test ids', () => {
    const m = noComments(MARK);
    expect(m).toContain('use TetraMarkFace, tRest, tPoseN, tPh, tPhOnce, tPhrase, tError from "./tetramark.contract"');
    expect(m).toContain('derive ph = tPh(markMotion(st), ee, mkStyle, size < 52 ? 0.68 : 1, level)');
    expect(m).toContain('derive tint = st == "success" ? th.success : (st == "error" ? th.danger : th.accent)');
    expect(m).toContain('TetraMarkFace(pose=pose, size=size, step=step, tint=tint, label=`TetraMark, ${st}`, pulse=calm, testId=testId)');
    expect(m).toContain('derive calm = still or th.reducedMotion');
    expect(m).toContain('st == "pose" ? tPoseN(pb)');
    for (const id of ['testId="mark"', 'testId="mark-glyph"', 'testId="mark-hero"']) expect(m).toContain(id);
    expect(m).toContain('component MarkHero');
    expect(m).not.toContain('for k in [state]'); // no remount, so no flash
    // the large mark's own states reach the engine: thinking is working (the 120 degree roll), speaking is playing
    expect(m).toContain('fn markMotion(st: string): string = st == "thinking" ? "working" : (st == "speaking" ? "playing" : (st == "listening" ? "listening" : "idle"))');
  });
  test('TetraMarkFace carries step lighting and a tint, and the Reduce Motion pulse only when asked', () => {
    expect(TM).toContain('    step: number\n    tint: string\n    label: string\n    pulse: bool\n');
    expect(TM).toContain('op=tat(pose, 6) * (step >= 0 ? (i < step ? 1 : 0.3) :');
    expect(TM).toContain('animation=(pulse ? `markfade ${th.motionEnterMs * 10}ms ease-in-out infinite` : "none")');
  });
  test('the bar\'s mark keeps its ids and the generated data is only in tetramark.contract', () => {
    expect(TM).toContain('testId="mark"');
    expect(TM).toContain('testId="mark-glyph"');
    expect(TM.match(/\/\/ BEGIN tetramark-data/g)!.length).toBe(1);
    expect(MEMBERS).not.toContain('tetramark-data');
  });
});

// Track 1c (K13) — continuous persistent off-main-thread Metal GPU Simplex. Failure list, written first:
//  T1 bar.contract does not mount `simplex-view` inside bar-mark on iOS only, or drops the TetraMark fallback.
//  T2 radio.contract loses `radio-loading` semantics or testId while signalling the launch phase.
//  T3 interface/simplex.json, generated exact.json or sync-exact-package.sh does not declare/bind both views.
//  T4 the new native files lack the platform-only reason beside them, or the four-pass MSL / Section 15 palette is gone.
describe('T1-T4 Simplex contract hook and native seams', () => {
  test('T1 bar.contract mounts simplex-view inside bar-mark only on iOS and keeps the TetraMark fallback', () => {
    const bar = read('bar.contract');
    expect(bar).toContain('    simplexOn: bool\n    launchLoading: bool\n    authOpen: bool\n    gate: string\n    pg: PageList');
    expect(bar).toContain('derive simplexPhase = launchLoading ? "loading" : "docked"');
    expect(bar).toContain('derive simplexMode = st == "heard" or st == "holding" or st == "revised" ? "thinking"');
    expect(bar).toContain('derive simplexImpulse = 0');
    expect(bar).not.toContain('simplexMode = layer');
    expect(bar).not.toContain('"menu" :');
    expect(bar).toContain('if layer == "menu"');
    expect(bar).toContain('derive simplexHidden = authOpen or gate != "" or readingFullOn');
    expect(bar).toContain('simplex-view phase=simplexPhase mode=simplexMode impulse=simplexImpulse reduceMotion=still hidden=simplexHidden width=36 height=36 pointer-events="none" testId="mark-glyph"');
    const mark = bar.slice(bar.indexOf('button testId="bar-mark"'), bar.indexOf('input appearance="none"'));
    expect(mark).toContain('if simplexOn');
    expect(mark).toContain('box testId="mark" width=44 height=44 position="relative" pointer-events="none"');
    expect(mark).toContain('else\n                BarMark()');
    expect(bar).not.toMatch(/platform ==|"android"/);
  });
  test('T2 radio.contract preserves the loading derive, testId and order for existing tests', () => {
    const radio = read('radio.contract');
    const app = read('app.contract');
    const mradio = read('members-radio.contract');
    expect(radio).toContain('derive loading = hydrated == false and rp.onAir == false and rp.ahead.length == 0 and rp.state != "error" and publicPaper == false');
    expect(radio).toContain('background-color=(simplexOn or deskOn ? "transparent" : th.paper) testId="radio-loading-slot"');
    expect(radio.indexOf('if loading')).toBeGreaterThan(-1);
    expect(radio.indexOf('if loading')).toBeLessThan(radio.indexOf('text "Nothing is on air."'));
    // B1: launchLoading drives the real Simplex phase; on iOS the launch stage keeps its testId but paints no
    // porcelain background or duplicate TetraMarkLaunchHero beneath the native Cinnabar+Simplex overlay.
    expect(mradio).toContain('derive simplexOn = match hpg.platform { case "ios" => true, else => false }');
    expect(app).toContain('launchLoading\n    simplexOn');
    expect(app).toContain('if launchLoading\n          if simplexOn');
    expect(app).toContain('background-color="transparent" z-index=10 pointer-events="none" testId="radio-loading"');
    expect(app).not.toContain('if simplexOn\n            fake');
  });
  test('T3 interface, generated exact.json and sync script declare and bind both views', () => {
    const simplex = JSON.parse(read('../exact-package/interface/simplex.json')) as { views: Record<string, { props: Record<string, string> }> };
    expect(Object.keys(simplex.views)).toEqual(['simplex-view']);
    expect(simplex.views['simplex-view'].props).toEqual({ phase: 'string', mode: 'string', impulse: 'number', reduceMotion: 'bool', hidden: 'bool' });
    const iface = JSON.parse(read('../exact-package/exact.json')) as { views: Record<string, unknown> };
    expect(Object.keys(iface.views).sort()).toEqual(['simplex-view', 'web-page']);
    expect(read('../scripts/sync-exact-package.sh')).toContain('"views": ["web-page", "simplex-view"]');
    expect(read('../exact-package/apple/AutoradioModule+Reader.swift')).toContain('if tag == "simplex-view" { let v = SimplexAnchorView(id: id); try v.setProps(props); return v }');
    expect(read('../exact-package/apple/AutoradioModule+Simplex.swift')).toContain('final class SimplexAnchorView: NSObject, ExactPackageView');
  });
  test('T4 native files carry their platform-only reason; MSL has four passes and Section 15 palette', () => {
    for (const f of ['SimplexState.swift', 'SimplexPhysics.swift', 'SimplexMetalShaders.swift', 'SimplexMetalHost.swift']) {
      const src = read(`../AutoradioKit/Sources/AutoradioKit/${f}`);
      expect(src).toContain('NATIVE CODE — platform-only reason');
    }
    expect(read('../exact-package/apple/AutoradioModule+Simplex.swift')).toContain('NATIVE CODE — platform-only reason');
    const shaders = read('../AutoradioKit/Sources/AutoradioKit/SimplexMetalShaders.swift');
    for (const fn of ['simplexWashVertex', 'simplexWashFragment', 'simplexStrokeVertex', 'simplexStrokeFragment', 'simplexQuantumVertex', 'simplexQuantumFragment', 'simplexBridgeVertex', 'simplexBridgeFragment']) {
      expect(shaders).toMatch(new RegExp(`\\b(vertex|fragment)\\s+\\w+\\s+${fn}\\b`));
    }
    for (const token of ['CINNABAR_CENTER', 'CHARDONNAY_CORE', 'CHARDONNAY_LIGHT', 'VERDIGRIS_MINT', 'PINE_ABYSS', 'PRUSSIAN_SHADOW']) expect(shaders).toContain(token);
    const state = read('../AutoradioKit/Sources/AutoradioKit/SimplexState.swift');
    expect(state).toContain('public static let byteCount = 128');
    expect(state).toContain('simplex.bin');
    expect(state).toContain('fsync(fd)');
    expect(state).toContain('rename(tmpPath, finalPath)');
    const host = read('../AutoradioKit/Sources/AutoradioKit/SimplexMetalHost.swift');
    for (const token of ['presentsWithTransaction = false', 'isUserInteractionEnabled = false', 'CADisplayLink', 'CADisplayLink(target: self', 'maximumDrawableCount = 3', 'bgra8Unorm', 'didEnterBackgroundNotification', 'willResignActiveNotification', 'didBecomeActiveNotification', 'isReduceMotionEnabled']) expect(host).toContain(token);
    const physics = read('../AutoradioKit/Sources/AutoradioKit/SimplexPhysics.swift');
    expect(physics).toContain('public static func color(radius r: Float, energy: Float, along s: Float) -> SimplexColor');
    expect(physics).toContain('SimplexTrajectorySolver');
    expect(physics).toContain('smootherstep');
  });
});
