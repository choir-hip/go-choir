// One decision for the landing page, the desktop and the Exact app under /exact: is this machine slow? (Owner, 2026-12-24, after an old 32-bit Android
// phone stuttered: "automatically put weak devices on a fast theme / low-resource mode".) A slow machine gets `data-slow` on the root element:
// fields at tier T1 (design system, C12), no strokes, no glass, no large shadows, and motion as under Reduce Motion.
//
// The function stands alone, for the Exact app carries the same text in mobile/AutoradioLab/app.json (slow-host.test.ts keeps the two alike),
// where it runs before the app's own code.
//
//  - What the machine says: 4 GB of memory or less (a browser rounds, so a phone sold with 6 GB says 4), data saving, or a 2G line. No device names.
//  - What the machine does: while the person scrolls, by wheel or finger, it times up to 40 frames, at most five times a visit. When a third of them took over
//    40 ms in three of those, the machine is slow at once, and for a day. A scroll with no hand in the 1.5 seconds before it (a story opening at
//    its place after a click) is not timed: a capable machine is busy at that moment. (Low Power Mode on an iPhone draws every 33 ms and is not slow.) Nothing is timed while nothing moves.
export function slowHost(w) {
  const nav = w.navigator || {}, net = nav.connection || {}, root = w.document.documentElement, key = 'choir.lateFrames';
  const mark = () => root.setAttribute('data-slow', '');
  let told = false;
  try { told = Date.now() - Number(w.localStorage.getItem(key)) < 864e5; } catch { /* no storage: the frames decide again */ }
  if ((nav.deviceMemory || 8) <= 4 || net.saveData === true || /2g/.test(net.effectiveType || '') || told) return mark();
  let runs = 0, late = 0, busy = false, moved = 0, hand = -1e9;
  const byHand = () => { hand = w.performance.now(); };
  const scrolled = () => {
    moved = w.performance.now();
    if (busy || moved - hand > 1500) return;
    busy = true;
    let last = 0;
    const took = [];
    const frame = (now) => {
      if (last) took.push(now - last);
      last = now;
      if (took.length < 40 && w.performance.now() - moved < 200) { w.requestAnimationFrame(frame); return; }
      busy = false;
      if (took.length < 8) return;
      runs += 1;
      if (took.filter((t) => t > 40).length * 3 >= took.length) late += 1;
      if (late === 3) { mark(); try { w.localStorage.setItem(key, String(Date.now())); } catch { /* this visit only */ } }
      if (late === 3 || runs === 5) { w.removeEventListener('scroll', scrolled, true); w.removeEventListener('wheel', byHand, true); w.removeEventListener('touchmove', byHand, true); }
    };
    w.requestAnimationFrame(frame);
  };
  w.addEventListener('wheel', byHand, { capture: true, passive: true });
  w.addEventListener('touchmove', byHand, { capture: true, passive: true });
  w.addEventListener('scroll', scrolled, { capture: true, passive: true });
}

/** Whether the root element says this machine is slow. */
export const isSlowHost = (doc = globalThis.document) => !!doc?.documentElement?.hasAttribute?.('data-slow');
