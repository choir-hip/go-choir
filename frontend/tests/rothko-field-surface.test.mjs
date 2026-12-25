// Production wiring of the Rothko field (frontend/src/lib/surface/field-surface.js):
// content-addressed plans, WCAG-fitted theme gamuts, plain SVG plates with no GPU
// context, and the zero-idle-frame rule. The DOM is a small
// fake so the policy runs under `node --test` with no browser.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import {
  FIELD_INK_TOKENS,
  FIELD_MIN_CONTRAST,
  ROTHKO_FIELD_THEMES,
  contrastRatio,
  createFieldPlanner,
  createFieldSurfaceManager,
  fieldBucket,
  fieldContentKey,
  fitGamutToInks,
  isRothkoFieldTheme,
  parseCssColor,
  worstCoatContrast,
} from '../src/lib/surface/index.js';

// Theme ink tokens, read from theme.ts itself so the test cannot drift from it.
const themeSource = readFileSync(new URL('../src/lib/theme.ts', import.meta.url), 'utf8');
function themeInkMap(exportName) {
  const start = themeSource.indexOf(`export const ${exportName}`);
  const block = themeSource.slice(start, themeSource.indexOf('radii:', start));
  const pick = (key) => block.match(new RegExp(`\\b${key}: '(#[0-9A-Fa-f]{6})'`))[1];
  return {
    '--choir-fg': pick('fg'),
    '--choir-muted': pick('muted'),
    '--choir-subtle': pick('subtle'),
    '--choir-accent': pick('accent'),
  };
}
const THEME_CSS_INKS = {
  rothko: themeInkMap('ROTHKO_TRIAD'),
  'rothko-daylight': themeInkMap('ROTHKO_DAYLIGHT'),
};
const THEMES = {
  rothko: Object.values(THEME_CSS_INKS.rothko).map(parseCssColor),
  'rothko-daylight': Object.values(THEME_CSS_INKS['rothko-daylight']).map(parseCssColor),
};

// ---- fake DOM -------------------------------------------------------------

function fakeNode(tag = 'div') {
  const node = {
    tag,
    children: [],
    attrs: new Map(),
    style: {
      props: new Map(),
      setProperty(k, v) { this.props.set(k, v); },
      removeProperty(k) { this.props.delete(k); },
    },
    classList: { set: new Set(), add(c) { this.set.add(c); }, remove(c) { this.set.delete(c); } },
    parent: null,
    rect: { width: 320, height: 200 },
    className: '',
    width: 0,
    height: 0,
    setAttribute(k, v) { this.attrs.set(k, String(v)); },
    getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; },
    removeAttribute(k) { this.attrs.delete(k); },
    hasAttribute(k) { return this.attrs.has(k); },
    insertBefore(child, ref) {
      child.parent = this;
      const i = ref ? this.children.indexOf(ref) : this.children.length;
      this.children.splice(i < 0 ? 0 : i, 0, child);
    },
    appendChild(child) { child.parent = this; this.children.push(child); },
    remove() { if (this.parent) this.parent.children = this.parent.children.filter((c) => c !== this); this.parent = null; },
    get firstChild() { return this.children[0] ?? null; },
    getBoundingClientRect() { return this.rect; },
    querySelector(sel) { return sel === '.ap-figure-link' ? this.figure ?? null : null; },
    getContext() { throw new Error('a field must not ask for a canvas context'); },
  };
  return node;
}

function fakeEnv({ themeId = 'rothko' } = {}) {
  const queue = [];
  const rafCalls = { n: 0 };
  const root = fakeNode('html');
  root.setAttribute('data-theme-id', themeId);
  const listeners = { docAdd: 0, docRemove: 0, moDisconnect: 0, roObserved: [], roUnobserved: [], roDisconnect: 0 };
  const documentFake = {
    documentElement: root,
    hidden: false,
    createElement: (tag) => fakeNode(tag),
    addEventListener() { listeners.docAdd += 1; },
    removeEventListener() { listeners.docRemove += 1; },
  };
  const inkValues = { ...(THEME_CSS_INKS[themeId] || THEME_CSS_INKS.rothko) };
  let changed = () => {};
  const windowFake = {
    devicePixelRatio: 2,
    MutationObserver: class {
      constructor(fn) { changed = fn; }
      observe(_, { attributeFilter }) { listeners.watched = attributeFilter; }
      disconnect() { listeners.moDisconnect += 1; }
    },
    ResizeObserver: class {
      observe(n) { listeners.roObserved.push(n); }
      unobserve(n) { listeners.roUnobserved.push(n); }
      disconnect() { listeners.roDisconnect += 1; }
    },
    getComputedStyle: () => ({ getPropertyValue: (n) => (THEME_CSS_INKS[root.getAttribute('data-theme-id')] || inkValues)[n] ?? '' }),
    requestAnimationFrame: () => { rafCalls.n += 1; return 0; },
  };
  const env = {
    root,
    queue,
    rafCalls,
    inkValues,
    listeners,
    document: documentFake,
    window: windowFake,
    schedule: (fn) => queue.push(fn),
    drain() {
      while (queue.length) queue.shift()();
    },
    slow() {
      root.setAttribute('data-slow', '');
      if (listeners.watched.includes('data-slow')) changed([{ attributeName: 'data-slow' }]);
    },
  };
  return env;
}

// ---- pure policy ----------------------------------------------------------

test('only the two Rothko themes carry fields', () => {
  assert.deepEqual(Object.keys(ROTHKO_FIELD_THEMES).sort(), ['rothko', 'rothko-daylight']);
  assert.equal(isRothkoFieldTheme('rothko'), true);
  assert.equal(isRothkoFieldTheme('rothko-daylight'), true);
  assert.equal(isRothkoFieldTheme('london-salmon'), false);
  assert.equal(isRothkoFieldTheme('constructor'), false);
});

test('content keys are deterministic and distinguish story, revision and prompt', () => {
  const a = fieldContentKey({ kind: 'story', id: 'pub_1', revision: 3 });
  assert.equal(a, fieldContentKey({ kind: 'story', id: 'pub_1', revision: 3 }));
  assert.notEqual(a, fieldContentKey({ kind: 'story', id: 'pub_1', revision: 4 }));
  assert.notEqual(a, fieldContentKey({ kind: 'story', id: 'pub_2', revision: 3 }));
  assert.notEqual(a, fieldContentKey({ kind: 'edition', prompt: 'iran' }));
});

test('a box is rounded up to 4px at every size, so the body never falls short of it', () => {
  assert.deepEqual(fieldBucket(101, 37), { width: 104, height: 40 });
  assert.deepEqual(fieldBucket(393, 200), { width: 396, height: 200 });
});

test('parseCssColor reads hex and rgb()', () => {
  assert.deepEqual(parseCssColor('#ffffff'), { r: 1, g: 1, b: 1 });
  assert.deepEqual(parseCssColor('#000'), { r: 0, g: 0, b: 0 });
  const c = parseCssColor('rgb(255, 0, 51)');
  assert.ok(Math.abs(c.r - 1) < 1e-9 && c.g === 0 && Math.abs(c.b - 0.2) < 1e-9);
  assert.equal(parseCssColor('transparent'), null);
  assert.equal(FIELD_INK_TOKENS.length, 4);
});

test('every coat, shifted as far as overlap and rounding can take it, clears WCAG AA against fg, muted, subtle and accent in both Rothko themes', () => {
  for (const [themeId, inks] of Object.entries(THEMES)) {
    for (let i = 0; i < 400; i += 1) {
      const fit = fitGamutToInks(`probe-${themeId}-${i}`, ROTHKO_FIELD_THEMES[themeId], inks);
      const worst = worstCoatContrast(fit.gamut, inks);
      assert.ok(worst >= FIELD_MIN_CONTRAST, `${themeId} #${i}: worst shaded ${worst.toFixed(3)} after ${fit.steps} steps`);
      assert.ok(fit.gamut.coats.every((c) => Object.values(c.rgb01).every((v) => v >= 0 && v <= 1)));
      // and as 8-bit pixels at the ends of the shift
      for (const coat of fit.gamut.coats) {
        for (const mult of [1 - 0.14025, 1, 1 + 0.14025]) {
          const shaded = {
            r: Math.round(Math.min(1, Math.max(0, coat.rgb01.r * mult)) * 255) / 255,
            g: Math.round(Math.min(1, Math.max(0, coat.rgb01.g * mult)) * 255) / 255,
            b: Math.round(Math.min(1, Math.max(0, coat.rgb01.b * mult)) * 255) / 255,
          };
          for (const ink of inks) {
            const ratio = contrastRatio(shaded, ink);
            assert.ok(ratio >= FIELD_MIN_CONTRAST, `${themeId} #${i} mult=${mult}: 8-bit shaded ${ratio.toFixed(3)} < 4.5`);
          }
        }
      }
    }
  }
});

test('the planner is deterministic, content-addressed and cached', () => {
  const planner = createFieldPlanner();
  const args = { content: fieldContentKey({ kind: 'story', id: 'p', revision: 1 }), width: 300, height: 180, themeId: 'rothko', inks: THEMES.rothko };
  const a = planner.plan(args);
  const b = planner.plan({ ...args });
  assert.equal(a, b, 'second plan is a cache hit');
  assert.equal(planner.cache.stats.hits, 1);
  const c = planner.plan({ ...args, content: fieldContentKey({ kind: 'story', id: 'p', revision: 2 }) });
  assert.notEqual(a.digest, c.digest);
  assert.equal(a.bucket.width, 300);
  assert.match(a.svg, /^<svg [^>]*viewBox/);
  assert.equal((a.svg.match(/<path /g) ?? []).length, a.ground.coats.length);
  assert.match(planner.plan({ ...args, mode: 'mask' }).mask, /^url\("data:image\/svg\+xml/);
  assert.equal(planner.plan({ ...args, themeId: 'london-salmon' }), null);
  // The same content in the other theme is a different, still-fitted field.
  const day = planner.plan({ ...args, themeId: 'rothko-daylight', inks: THEMES['rothko-daylight'] });
  assert.equal(day.digest, a.digest);
  assert.notEqual(day.gamut.body.hex, a.gamut.body.hex);
});

// Failure list for the strokes (written before the code): B1 a field is a flat fill; B2 its strokes leave the body's edge; B3 text on a stroke falls below AA;
// B6 little memory, or a wish for less transparency, still gets them.
test('a field is brushed inside its own edge, in tones that keep every ink, and flat where there is no room', () => {
  for (const themeId of Object.keys(ROTHKO_FIELD_THEMES)) {
    const args = { content: 'pub_1|3', width: 340, height: 180, themeId, inks: THEMES[themeId] };
    const flat = createFieldPlanner().plan(args), brushed = createFieldPlanner().plan({ ...args, brushed: true });
    assert.equal(flat.strokes, ''); assert.equal((flat.svg.match(/<path /g) ?? []).length, 13);
    // the same coats up to the body; the two scumbled bands give way to the washes
    assert.equal((brushed.svg.match(/<path /g) ?? []).length, 9); assert.ok(flat.svg.startsWith(brushed.svg.replace(/<\/svg>$/, '')));
    assert.equal((brushed.strokes.match(/<i /g) ?? []).length, 3);
    assert.match(brushed.strokes, /clip-path:polygon\(/);
    for (const [, tone] of brushed.strokes.matchAll(/background:(#[0-9a-f]{6})/g)) for (const ink of args.inks) assert.ok(contrastRatio(parseCssColor(tone), ink) >= 4.5, `${themeId} ${tone}`);
    assert.equal(createFieldPlanner().plan({ ...args, height: 36, brushed: true }).strokes, '');
  }
  for (const [win, count] of [[{}, 1], [{ matchMedia: () => ({ matches: true }) }, 0]]) {
    const env = fakeEnv();
    Object.assign(env.window, win);
    const mgr = createFieldSurfaceManager(env), node = fakeNode('li');
    mgr.register(node, { content: 'pub_1|3' });
    env.drain();
    assert.equal((node.children[0].innerHTML.match(/rf-strokes/g) ?? []).length, count);
    // every picture a wash is cut from stands on the root, or the wash would be a plain rectangle
    const html = node.children[0].innerHTML, asked = new Set([...html.matchAll(/var\((--rf-wash-\w+)\)/g)].map((m) => m[1]));
    assert.equal(asked.size, count * 3);
    for (const name of asked) assert.match(env.document.documentElement.style.props.get(name) ?? '', /^url\("data:image\/png;base64,/);
  }
  // Fields painted before the root can hold the pictures do not stop the next paint from setting them.
  {
    const env = fakeEnv(), mgr = createFieldSurfaceManager(env), root = env.document.documentElement, style = root.style;
    root.style = undefined;
    mgr.register(fakeNode('li'), { content: 'pub_1|3' });
    env.drain();
    root.style = style;
    mgr.register(fakeNode('li'), { content: 'pub_2|1' });
    env.drain();
    assert.ok(style.props.has('--rf-wash-pigment'));
  }
  // A small field takes the light coats: 4 under 60 points, washes from 40.
  for (const [height, paths, washes] of [[36, 4, 0], [48, 4, 3], [64, 9, 3]]) {
    const p = createFieldPlanner().plan({ content: 'a', width: 320, height, themeId: 'rothko', inks: THEMES.rothko, brushed: true });
    assert.deepEqual([height, (p.svg.match(/<path /g) ?? []).length, (p.strokes.match(/<i /g) ?? []).length], [height, paths, washes]);
  }
  // A machine found slow while the page is open: the same body on four coats, no strokes, at once.
  {
    const env = fakeEnv(), mgr = createFieldSurfaceManager(env), node = fakeNode('li');
    mgr.register(node, { content: 'pub_1|3' });
    env.drain();
    const body = (html) => html.match(/opacity="1" d="([^"]+)"/)[1], full = node.children[0].innerHTML;
    env.slow();
    env.drain();
    const few = node.children[0].innerHTML;
    assert.equal((full.match(/<path /g) ?? []).length, 9); assert.equal((few.match(/<path /g) ?? []).length, 4);
    assert.equal(body(few), body(full)); assert.doesNotMatch(few, /rf-strokes/);
  }
  // Toggling prefers-reduced-transparency live removes and restores strokes, and detaches on dispose.
  const env = fakeEnv();
  const mq = {
    matches: false,
    listeners: new Set(),
    addEventListener(type, fn) { if (type === 'change') this.listeners.add(fn); },
    removeEventListener(type, fn) { if (type === 'change') this.listeners.delete(fn); },
    flip(next) { this.matches = next; for (const fn of [...this.listeners]) fn({ matches: next }); },
  };
  env.window.matchMedia = () => mq;
  const mgr = createFieldSurfaceManager(env), node = fakeNode('li');
  mgr.register(node, { content: 'pub_1|3' });
  env.drain();
  assert.equal((node.children[0].innerHTML.match(/rf-strokes/g) ?? []).length, 1);
  assert.equal(mq.listeners.size, 1);
  mq.flip(true);
  env.drain();
  assert.equal((node.children[0].innerHTML.match(/<path /g) ?? []).length, 13, 'without washes the scumble is back');
  assert.equal((node.children[0].innerHTML.match(/rf-strokes/g) ?? []).length, 0);
  mq.flip(false);
  env.drain();
  assert.equal((node.children[0].innerHTML.match(/rf-strokes/g) ?? []).length, 1);
  mgr.dispose();
  assert.equal(mq.listeners.size, 0);

  // B7: switching themes repaints .rf-strokes with the new theme's brush tones and clears them on non-Rothko themes.
  const tEnv = fakeEnv({ themeId: 'rothko' });
  const tMgr = createFieldSurfaceManager(tEnv), tNode = fakeNode('li');
  tMgr.register(tNode, { content: 'pub_1|3' });
  tEnv.drain();
  const tonesOf = () => [...tNode.children[0].innerHTML.matchAll(/background:(#[0-9a-f]{6})/g)].map((m) => m[1]);
  const darkTones = tonesOf();
  assert.equal(darkTones.length, 3);
  tEnv.root.setAttribute('data-theme-id', 'rothko-daylight');
  tMgr.repaintAll();
  tEnv.drain();
  const lightTones = tonesOf();
  assert.equal(lightTones.length, 3);
  assert.notDeepEqual(lightTones, darkTones);
  tEnv.root.setAttribute('data-theme-id', 'london-salmon');
  tMgr.repaintAll();
  tEnv.drain();
  assert.equal(tNode.children.length, 0);
  tMgr.dispose();
});

// ---- manager --------------------------------------------------------------

test('many fields paint once each, as SVG, with no canvas and no animation frame', () => {
  const env = fakeEnv();
  const mgr = createFieldSurfaceManager(env);
  const handles = [];
  for (let i = 0; i < 30; i += 1) {
    const node = fakeNode('li');
    handles.push({ node, h: mgr.register(node, { content: fieldContentKey({ kind: 'card', id: String(i) }) }) });
  }
  env.drain();
  assert.equal(mgr.stats.platePaints, 30);
  assert.equal(mgr.stats.rafFrames, 0);
  assert.equal(env.rafCalls.n, 0, 'requestAnimationFrame never called');
  for (const { node } of handles) {
    assert.equal(node.getAttribute('data-rothko-field'), 'plate');
    assert.ok(node.classList.set.has('rf-host'));
    assert.equal(node.firstChild.className, 'rf-plate');
    assert.match(node.firstChild.innerHTML, /^<svg /);
    assert.match(node.firstChild.style.props.get('inset'), /^-\d+px$/, 'the rim lies outside the box');
  }
  // Painting again with nothing changed costs nothing.
  const before = mgr.stats.platePaints;
  mgr.repaintAll();
  env.drain();
  assert.equal(mgr.stats.platePaints, before + 30, 'a theme change repaints once');
  env.drain();
  assert.equal(mgr.stats.platePaints, before + 30, 'and then stays still');
  assert.equal(env.queue.length, 0);
  mgr.dispose();
});

test('an unchanged update does not repaint; a changed one does', () => {
  const env = fakeEnv();
  const mgr = createFieldSurfaceManager(env);
  const node = fakeNode();
  const h = mgr.register(node, { content: 'a' });
  env.drain();
  h.update({ content: 'a' });
  env.drain();
  assert.equal(mgr.stats.platePaints, 1);
  h.update({ content: 'b' });
  env.drain();
  assert.equal(mgr.stats.platePaints, 2);
  h.destroy();
  assert.equal(node.firstChild, null, 'plate removed on destroy');
  assert.equal(node.getAttribute('data-rothko-field'), null);
});

test('hidden or idle documents paint nothing until they wake (0 frames while idle)', () => {
  const env = fakeEnv();
  const mgr = createFieldSurfaceManager(env);
  const node = fakeNode();
  env.document.hidden = true;
  mgr.register(node, { content: 'x' });
  env.drain();
  assert.equal(mgr.stats.platePaints, 0);
  env.document.hidden = false;
  env.root.setAttribute('data-idle', '');
  mgr.repaintAll();
  env.drain();
  assert.equal(mgr.stats.platePaints, 0, 'data-idle defers painting');
  env.root.removeAttribute('data-idle');
  mgr.repaintAll();
  env.drain();
  assert.equal(mgr.stats.platePaints, 1);
  assert.equal(env.rafCalls.n, 0);
});

test('mask mode masks the element by the field and adds no plate', () => {
  const env = fakeEnv();
  const mgr = createFieldSurfaceManager(env);
  const node = fakeNode('a');
  node.rect = { width: 300, height: 169 };
  mgr.register(node, { content: fieldContentKey({ kind: 'figure', id: 'p', revision: 2 }), mode: 'mask' });
  env.drain();
  assert.equal(node.getAttribute('data-rothko-field'), 'mask');
  assert.match(node.style.props.get('mask-image'), /^url\("data:image\/svg\+xml/);
  assert.equal(node.firstChild, null, 'no plate for a mask');
});

test('mask mode with a target masks the artwork inside a card, and a story without artwork is left alone', () => {
  const env = fakeEnv();
  const mgr = createFieldSurfaceManager(env);
  const card = fakeNode('div');
  const link = fakeNode('a');
  link.rect = { width: 280, height: 158 };
  card.figure = link;
  const opts = { content: fieldContentKey({ kind: 'figure', id: 'p', revision: 1 }), mode: 'mask', target: '.ap-figure-link' };
  mgr.register(card, opts);
  env.drain();
  assert.equal(link.getAttribute('data-rothko-field'), 'mask');
  assert.match(link.style.props.get('mask-image'), /^url\("data:image\/svg\+xml/);
  assert.equal(card.getAttribute('data-rothko-field'), null, 'the card itself is not masked');
  const bare = fakeNode('div');
  mgr.register(bare, opts);
  env.drain();
  assert.equal(bare.getAttribute('data-rothko-field'), null);
});

test('other themes are left alone and a theme switch clears the plates', () => {
  const env = fakeEnv({ themeId: 'london-salmon' });
  const mgr = createFieldSurfaceManager(env);
  const node = fakeNode();
  mgr.register(node, { content: 'x' });
  env.drain();
  assert.equal(node.getAttribute('data-rothko-field'), null);
  env.root.setAttribute('data-theme-id', 'rothko');
  mgr.repaintAll();
  env.drain();
  assert.equal(node.getAttribute('data-rothko-field'), 'plate');
  env.root.setAttribute('data-theme-id', 'london-salmon');
  mgr.repaintAll();
  env.drain();
  assert.equal(node.getAttribute('data-rothko-field'), null);
  assert.equal(node.firstChild, null);
});

test('un-laid-out nodes wait for a size instead of painting a degenerate field', () => {
  const env = fakeEnv();
  const mgr = createFieldSurfaceManager(env);
  const node = fakeNode();
  node.rect = { width: 0, height: 0 };
  mgr.register(node, { content: 'x' });
  env.drain();
  assert.equal(mgr.stats.platePaints, 0);
});

test('destroying the last field auto-disposes global listeners and observers', () => {
  const env = fakeEnv();
  const mgr = createFieldSurfaceManager(env);
  const n1 = fakeNode();
  const n2 = fakeNode();
  const h1 = mgr.register(n1, { content: 'a' });
  const h2 = mgr.register(n2, { content: 'b' });
  env.drain();
  assert.equal(env.listeners.docAdd, 1);
  h1.destroy();
  assert.equal(env.listeners.docRemove, 0, 'still active while one entry remains');
  h2.destroy();
  assert.equal(env.listeners.docRemove, 1, 'visibilitychange removed when last entry unmounts');
  assert.equal(env.listeners.moDisconnect, 1, 'MutationObserver disconnected');
});

test('mask mode clear does not strip co-located plate host attributes and mode switch cleans mask CSS', () => {
  const env = fakeEnv();
  const mgr = createFieldSurfaceManager(env);
  const card = fakeNode('div');
  const plateHandle = mgr.register(card, { content: 'plate-card', mode: 'plate' });
  const emptyMaskHandle = mgr.register(card, { content: 'fig-card', mode: 'mask', target: '.ap-figure-link' });
  env.drain();
  assert.equal(card.getAttribute('data-rothko-field'), 'plate');
  // Destroying the unmasked artwork action must leave the co-located plate intact.
  emptyMaskHandle.destroy();
  assert.equal(card.getAttribute('data-rothko-field'), 'plate');
  assert.ok(card.classList.set.has('rf-host'));
  plateHandle.destroy();

  // Mode switch from mask -> plate strips mask-image from the previously masked node.
  const imgBox = fakeNode('div');
  const h = mgr.register(imgBox, { content: 'swap', mode: 'mask' });
  env.drain();
  assert.match(imgBox.style.props.get('mask-image'), /^url\("data:image\/svg\+xml/);
  h.update({ mode: 'plate' });
  env.drain();
  assert.equal(imgBox.style.props.get('mask-image'), undefined);
  assert.equal(imgBox.getAttribute('data-rothko-field'), 'plate');
  h.destroy();

  // Replacing a mask target, or losing an un-laid-out target before paint, unobserves the old target.
  const card2 = fakeNode('div');
  const fig1 = fakeNode('a');
  fig1.rect = { width: 280, height: 160 };
  const fig2 = fakeNode('a');
  fig2.rect = { width: 280, height: 160 };
  card2.figure = fig1;
  const h2 = mgr.register(card2, { content: 'fig-swap', mode: 'mask', target: '.ap-figure-link' });
  env.drain();
  assert.ok(env.listeners.roObserved.includes(fig1));
  card2.figure = fig2;
  h2.update({ content: 'fig-swap-2' });
  env.drain();
  assert.ok(env.listeners.roUnobserved.includes(fig1), 'replaced mask target is unobserved');
  assert.ok(env.listeners.roObserved.includes(fig2));
  // Pre-layout (<8px) target that disappears still gets unobserved.
  const figTiny = fakeNode('a');
  figTiny.rect = { width: 0, height: 0 };
  card2.figure = figTiny;
  h2.update({ content: 'fig-tiny' });
  env.drain();
  assert.ok(env.listeners.roObserved.includes(figTiny));
  card2.figure = null;
  h2.update({ content: 'fig-gone' });
  env.drain();
  assert.ok(env.listeners.roUnobserved.includes(figTiny), 'pre-layout disappeared target is unobserved');
  // Pre-layout target followed by mask -> plate switch also unobserves it.
  const figTiny2 = fakeNode('a');
  figTiny2.rect = { width: 0, height: 0 };
  card2.figure = figTiny2;
  h2.update({ content: 'fig-tiny-2', mode: 'mask' });
  env.drain();
  assert.ok(env.listeners.roObserved.includes(figTiny2));
  h2.update({ content: 'fig-to-plate', mode: 'plate' });
  env.drain();
  assert.ok(env.listeners.roUnobserved.includes(figTiny2), 'mode switch unobserves pre-layout target');
  h2.destroy();
});
