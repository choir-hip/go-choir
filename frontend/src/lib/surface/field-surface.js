// The Rothko field on the landing page: a content-addressed field painted behind an element, or masking a
// picture (docs/design/rothko-field-visual-surface-2026-12-21.md). The coats are plain SVG paths, the same ones
// the Exact app draws: no GPU context, no filter, no canvas. Pure ES module; the DOM is injected so the whole
// policy is testable under `node --test`.
//
// Rules this module keeps:
//   - NO requestAnimationFrame anywhere: a field is painted when its content, size or theme changes, so an idle page costs 0 frames;
//   - painting is deferred while the document is hidden or `data-idle` is set, and flushed when the page wakes;
//   - nothing moves, so reduced motion needs no other tier;
//   - only the Rothko themes carry fields; every other theme is left alone.

import { sha256Hex } from './digest.js';
import { isSlowHost } from '../slow-host.js';
import { BRUSH } from './brush-pictures.js';
import { brushClip, brushTiles, brushTones } from './brush.js';
import {
  ROTHKO_GAMUT_PRESETS,
  contrastRatio,
  hexToRgb01,
  oklchToColor,
  rgb01ToHex,
  sampleRothkoGamut,
} from './color.js';
import {
  createFieldCache,
  fieldBrush,
  makeFieldCacheKey,
  quantizeFieldDimension,
  rothkoGround,
  rothkoMask,
} from './geometry.js';

/** A field with a shorter side than this takes the coats of tier 1 (SMALL in the app's rothko-field.ts). */
const SMALL = 60;

/** Theme id -> gamut preset. Only these themes carry Rothko fields. */
export const ROTHKO_FIELD_THEMES = Object.freeze({
  rothko: 'rothko-triad-cinnabar',
  'rothko-daylight': 'rothko-daylight-ochre',
});

/** Text tokens that sit on a plate: body ink, muted ink, subtle/placeholder ink, and accent labels. */
export const FIELD_INK_TOKENS = Object.freeze(['--choir-fg', '--choir-muted', '--choir-subtle', '--choir-accent']);

/** WCAG AA for body text; the fit keeps every rendered pixel at least this far from every ink. */
export const FIELD_MIN_CONTRAST = 4.5;

/**
 * How far a coat may be from the pixel it paints, as a share of each sRGB channel: two coats of one family
 * laid over each other, and rounding. The contrast fit keeps this margin on both sides.
 */
export const FIELD_MAX_SHIFT = 0.15;

/** Paint at most this long before yielding to the event loop (milliseconds). */
export const FIELD_SLICE_MS = 8;

export function isRothkoFieldTheme(themeId) {
  return Object.prototype.hasOwnProperty.call(ROTHKO_FIELD_THEMES, themeId);
}

/** Parse `#rgb`, `#rrggbb`, `rgb()` or `rgba()` into [0..1] channels; null when unknown. */
export function parseCssColor(value) {
  if (typeof value !== 'string') return null;
  const s = value.trim().toLowerCase();
  if (/^#[0-9a-f]{3}$/.test(s)) return hexToRgb01(`#${s[1]}${s[1]}${s[2]}${s[2]}${s[3]}${s[3]}`);
  if (/^#[0-9a-f]{6}$/.test(s)) return hexToRgb01(s);
  const m = s.match(/^rgba?\(\s*([\d.]+)[\s,]+([\d.]+)[\s,]+([\d.]+)/);
  if (m) return { r: Number(m[1]) / 255, g: Number(m[2]) / 255, b: Number(m[3]) / 255 };
  return null;
}

/**
 * The content string a field is addressed by. Same inputs, same field, on every
 * device and every render: story id + revision, or an edition/prompt hash.
 */
export function fieldContentKey({ kind = 'surface', id = '', revision = '', prompt = '' } = {}) {
  return `rothko_field|${kind}|${id}|${revision}|${prompt}`;
}

export function fieldBucket(width, height) {
  return { width: quantizeFieldDimension(width), height: quantizeFieldDimension(height) };
}

function scaleRgb01(rgb, factor) {
  return {
    r: Math.min(1, Math.max(0, rgb.r * factor)),
    g: Math.min(1, Math.max(0, rgb.g * factor)),
    b: Math.min(1, Math.max(0, rgb.b * factor)),
  };
}

/**
 * Worst contrast of every coat, and of every coat shifted by `maxShift` either way, against every ink. WCAG
 * contrast is monotonic in luminance, so bounding both ends bounds every pixel between them.
 */
export function worstCoatContrast(gamut, inks, maxShift = FIELD_MAX_SHIFT) {
  let worst = Infinity;
  const lo = 1 - maxShift;
  const hi = 1 + maxShift;
  for (const ink of inks) {
    for (const coat of gamut.coats) {
      worst = Math.min(
        worst,
        contrastRatio(coat.rgb01, ink),
        contrastRatio(scaleRgb01(coat.rgb01, lo), ink),
        contrastRatio(scaleRgb01(coat.rgb01, hi), ink),
      );
    }
  }
  return worst;
}

/**
 * Deterministic gamut for (content, theme): the theme preset, shifted in
 * lightness (away from the ink) until every coat clears
 * `minRatio` against every ink the surface carries. Returns the gamut plus the fit it needed.
 */
export function fitGamutToInks(contentDigest, presetName, inks, minRatio = FIELD_MIN_CONTRAST) {
  const preset = ROTHKO_GAMUT_PRESETS[presetName] || ROTHKO_GAMUT_PRESETS['rothko-triad-cinnabar'];
  let spec = { ...preset, base: { ...preset.base }, range: { ...preset.range } };
  let gamut = sampleRothkoGamut(contentDigest, spec);
  if (!inks.length) return { gamut, spec, steps: 0, worst: Infinity };
  const meanInkL = inks.reduce((s, c) => s + (0.2126 * c.r + 0.7152 * c.g + 0.0722 * c.b), 0) / inks.length;
  const direction = meanInkL > 0.5 ? -1 : 1; // light ink -> darken the field; dark ink -> lighten it
  let steps = 0;
  let worst = worstCoatContrast(gamut, inks);
  while (worst < minRatio && steps < 64) {
    steps += 1;
    spec = {
      ...spec,
      base: { ...spec.base, l: Math.min(0.99, Math.max(0.01, spec.base.l + direction * 0.015)) },
      range: { ...spec.range, l: spec.range.l * 0.92, c: spec.range.c * 0.96 },
    };
    gamut = sampleRothkoGamut(contentDigest, spec);
    worst = worstCoatContrast(gamut, inks);
  }
  if (gamut.body.oklch.l >= 0.62) {
    // Light/daylight fields: the edge veil is a warm, luminous tint close in lightness to
    // the body coat, never a murky grey drop shadow peeking under the paint.
    const body = gamut.body;
    const undercoat = oklchToColor({
      l: Math.min(0.96, Math.max(0.03, body.oklch.l + 0.02)),
      c: Math.min(0.22, Math.max(0, body.oklch.c * 1.08 + 0.01)),
      h: body.oklch.h,
    });
    const coats = [undercoat, body, gamut.halo, gamut.band];
    const next = {
      ...gamut,
      undercoat,
      coats,
      contrast: {
        ...gamut.contrast,
        bodyUndercoat: contrastRatio(body.rgb01, undercoat.rgb01),
      },
    };
    if (worstCoatContrast(next, inks) >= minRatio) {
      gamut = next;
      worst = worstCoatContrast(gamut, inks);
    }
  }
  return { gamut, spec, steps, worst };
}

/** One field as SVG: `colors` maps a coat's role to a CSS colour. It is `ground.bleed` larger than its box on every side. */
export function fieldSvg(ground, colors) {
  const paths = ground.coats
    .map((c) => `<path style="fill:${colors[c.role]}" opacity="${c.opacity}" d="${c.d}"/>`)
    .join('');
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${ground.fullWidth} ${ground.fullHeight}" preserveAspectRatio="none" aria-hidden="true">${paths}</svg>`;
}

/** The brushwork inside a field, over its body and cut along the body's edge (design system, C14); '' where the field is too small for it. */
export function fieldStrokes(ground, body, under, inks) {
  const margin = Math.ceil(2.9 * fieldBrush(ground.width, ground.height).amp);
  const tiles = brushTiles(ground.seed, ground.width, ground.height, margin);
  if (!tiles.length) return '';
  const tones = brushTones(body, under, inks);
  const clip = brushClip(ground.coats.filter((c) => c.opacity === 1).at(-1).d, ground.fullWidth, ground.fullHeight);
  const coats = tiles.map((t) => {
    const n = ['pigment', 'light', 'dark'][t.id];
    const mask = `var(--rf-wash-${n}) 0 0/100% 100% no-repeat`;
    return `<i style="left:${ground.bleed + t.x}px;top:${ground.bleed + t.y}px;width:${t.w}px;height:${t.h}px;background:${tones[n]};-webkit-mask:${mask};mask:${mask}"></i>`;
  });
  return `<span class="rf-strokes" style="clip-path:${clip}">${coats.join('')}</span>`;
}

/** The one action of the page: its body is the theme's accent, which its label is made for. */
const ACCENT_COLORS = Object.freeze({
  body: 'var(--rf-accent, var(--choir-accent))',
  halo: 'var(--rf-accent, var(--choir-accent))',
  undercoat: 'color-mix(in srgb, var(--choir-accent) 60%, var(--choir-bg))',
});

/**
 * Deterministic field plan for (content, size bucket, theme, inks, tone, mode). Cached in a bounded LRU.
 */
export function createFieldPlanner({ maxEntries = 192 } = {}) {
  const cache = createFieldCache({ maxEntries });
  function plan({ content, width, height, themeId, inks = [], tone = 'field', mode = 'plate', act = null, brushed = false, tier = 2 }) {
    const preset = ROTHKO_FIELD_THEMES[themeId];
    if (!preset) return null;
    const bucket = fieldBucket(width, height);
    const inkKey = [...inks, ...(act ?? [])].map((c) => [c.r, c.g, c.b].map((v) => Math.round(v * 255).toString(16).padStart(2, '0')).join('')).join('.');
    const key = `${themeId}|${inkKey}|${tone}|${mode}|${brushed ? 'strokes' : 'flat'}|${tier}|${makeFieldCacheKey(String(content), bucket.width, bucket.height, preset)}`;
    return cache.getOrCompute(key, () => {
      const digest = sha256Hex(String(content));
      if (mode === 'mask') return { key, bucket, digest, mask: rothkoMask(String(content), bucket.width, bucket.height) };
      const ground = rothkoGround(String(content), bucket.width, bucket.height, { tier: Math.min(bucket.width, bucket.height) < SMALL ? Math.min(tier, 1) : tier });
      const strokes = (body, under, over) => (brushed ? fieldStrokes(ground, body, under, over.map(rgb01ToHex)) : '');
      // where the washes lie, the two scumbled bands above the body are left out, as in the app (C14)
      const painted = (colors, washes) => ({ svg: fieldSvg(washes ? { ...ground, coats: ground.coats.slice(0, ground.coats.findIndex((c) => c.opacity === 1) + 1) } : ground, colors), strokes: washes });
      if (tone === 'accent') return { key, bucket, digest, ground, ...painted(ACCENT_COLORS, act ? strokes(rgb01ToHex(act[0]), rgb01ToHex(act[1]), act.slice(2)) : '') };
      const fit = fitGamutToInks(digest, preset, inks);
      const { undercoat, halo, body } = fit.gamut;
      return { key, bucket, digest, ground, gamut: fit.gamut, fit, ...painted({ undercoat: undercoat.hex, halo: halo.hex, body: body.hex }, strokes(body.hex, undercoat.hex, inks)) };
    });
  }
  return { plan, cache };
}

/**
 * The page-wide field surface manager. `env` injects the DOM so tests can run it
 * in Node: { document, window }. `register(node, options)` paints
 * a plate behind `node` and returns { update, destroy }.
 */
export function createFieldSurfaceManager(env = {}) {
  const doc = env.document ?? (typeof document !== 'undefined' ? document : null);
  const win = env.window ?? (typeof window !== 'undefined' ? window : null);
  const schedule = env.schedule ?? ((fn) => setTimeout(fn, 0));
  const now = env.now ?? (() => (typeof performance !== 'undefined' ? performance.now() : Date.now()));
  const planner = createFieldPlanner();

  const entries = new Set();
  const dirty = new Set();
  let flushScheduled = false;
  let started = false;
  const observers = [];
  const stats = {
    paints: 0,
    platePaints: 0,
    maskPaints: 0,
    deferred: 0,
    rafFrames: 0, // by construction: this module never requests an animation frame
    lastSliceMs: 0,
  };

  const root = () => doc?.documentElement ?? null;
  const themeId = () => root()?.getAttribute?.('data-theme-id') ?? root()?.dataset?.themeId ?? '';
  const isIdle = () => !!root()?.hasAttribute?.('data-idle');
  const isHidden = () => !!doc?.hidden;

  function readInks(node) {
    const cs = win?.getComputedStyle?.(node);
    const read = (name) => parseCssColor(cs?.getPropertyValue?.(name) ?? '');
    return FIELD_INK_TOKENS.map(read).filter(Boolean);
  }

  /** The action's body, the page and the label, from which its strokes are mixed; null when a token is missing. */
  function readAct(node) {
    const cs = win?.getComputedStyle?.(node);
    const act = ['--choir-accent', '--choir-bg', '--choir-on-accent'].map((name) => parseCssColor(cs?.getPropertyValue?.(name) ?? ''));
    return act.every(Boolean) ? act : null;
  }

  // Asked at each paint: fewer coats and a flat body on a slow machine (slow-host.js); the flat body also when the person asked for less transparency.
  const tier = () => (isSlowHost(doc) ? 1 : 2);
  const brushed = () => tier() === 2 && !win?.matchMedia?.('(prefers-reduced-transparency: reduce)')?.matches;

  function ensurePlate(entry) {
    if (entry.plate) return entry.plate;
    const plate = doc.createElement('span');
    plate.setAttribute('aria-hidden', 'true');
    plate.setAttribute('data-rothko-field-plate', '');
    plate.className = 'rf-plate';
    entry.node.insertBefore(plate, entry.node.firstChild);
    entry.plate = plate;
    return plate;
  }

  function clearPlate(entry) {
    if (entry.plate) {
      entry.plate.remove?.();
      entry.plate = null;
      entry.node.removeAttribute?.('data-rothko-field');
      entry.node.removeAttribute?.('data-rothko-field-digest');
      entry.node.classList?.remove('rf-host');
    }
    if (entry.masked) {
      const m = entry.masked;
      m.removeAttribute?.('data-rothko-field');
      m.removeAttribute?.('data-rothko-field-digest');
      m.classList?.remove('rf-host');
      if (m.style) {
        for (const prop of ['mask-image', '-webkit-mask-image', 'mask-size', '-webkit-mask-size', 'mask-repeat', '-webkit-mask-repeat']) {
          m.style.removeProperty(prop);
        }
      }
      entry.masked = null;
    }
    if (entry.observed && entry.observed !== entry.node) {
      entry.ro?.unobserve?.(entry.observed);
      entry.observed = null;
    }
  }

  /** The element a field paints: the host itself, or (mask mode) a descendant picked by `target`. */
  function paintTarget(entry) {
    const { node, options } = entry;
    if (options.mode !== 'mask' || !options.target) return node;
    return node.querySelector?.(options.target) ?? null;
  }

  function paintMask(entry, planned, n) {
    entry.masked = n;
    const uri = planned.mask;
    n.style.setProperty('mask-image', uri);
    n.style.setProperty('-webkit-mask-image', uri);
    n.style.setProperty('mask-size', '100% 100%');
    n.style.setProperty('-webkit-mask-size', '100% 100%');
    n.style.setProperty('mask-repeat', 'no-repeat');
    n.style.setProperty('-webkit-mask-repeat', 'no-repeat');
    n.setAttribute('data-rothko-field', 'mask');
    n.setAttribute('data-rothko-field-digest', planned.digest.slice(0, 12));
    stats.maskPaints += 1;
  }

  /** The pictures stand once on the page, as properties of its root, whatever the number of fields. */
  let carried = false;
  function carryWashes() {
    const style = root()?.style;
    if (carried || !style?.setProperty) return;
    carried = true;
    for (const n of ['pigment', 'light', 'dark']) style.setProperty(`--rf-wash-${n}`, `url("${BRUSH[n]}")`);
  }

  function paintPlate(entry, planned) {
    const plate = ensurePlate(entry);
    const { bleed } = planned.ground;
    plate.style.setProperty('inset', `${-bleed}px`);
    if (planned.strokes) carryWashes();
    plate.innerHTML = planned.svg + planned.strokes;
    entry.node.setAttribute('data-rothko-field', 'plate');
    entry.node.setAttribute('data-rothko-field-digest', planned.digest.slice(0, 12));
    stats.platePaints += 1;
  }

  function paintEntry(entry) {
    const { node, options } = entry;
    const theme = themeId();
    if (!isRothkoFieldTheme(theme)) {
      clearPlate(entry);
      entry.paintedKey = '';
      return;
    }
    const target = paintTarget(entry);
    if (!target) {
      if (entry.masked) clearPlate(entry);
      else if (entry.observed && entry.observed !== node) {
        entry.ro?.unobserve?.(entry.observed);
        entry.observed = null;
      }
      entry.paintedKey = '';
      return; // e.g. a story without artwork: nothing to mask
    }
    if (options.mode === 'mask') {
      if (entry.plate) clearPlate(entry);
      if (entry.masked && entry.masked !== target) clearPlate(entry);
    } else {
      if (entry.masked) clearPlate(entry);
      if (entry.observed && entry.observed !== node) {
        entry.ro?.unobserve?.(entry.observed);
        entry.observed = null;
      }
    }
    if (target !== node && entry.observed !== target && entry.ro) {
      if (entry.observed && entry.observed !== node) entry.ro.unobserve?.(entry.observed);
      entry.ro.observe(target);
      entry.observed = target;
    }
    const rect = target.getBoundingClientRect?.();
    const width = Math.round(rect?.width ?? 0);
    const height = Math.round(rect?.height ?? 0);
    if (width < 8 || height < 8) return; // not laid out yet; the ResizeObserver will ask again
    const inks = options.mode === 'mask' || options.tone === 'accent' ? [] : readInks(node);
    const planned = planner.plan({
      content: options.content,
      width,
      height,
      themeId: theme,
      inks,
      tone: options.tone,
      mode: options.mode,
      act: options.tone === 'accent' ? readAct(node) : null,
      brushed: options.mode !== 'mask' && brushed(),
      tier: tier(),
    });
    if (!planned) return;
    const paintKey = `${planned.key}|${options.mode}`;
    if (entry.paintedKey === paintKey) return;
    if (options.mode === 'mask') {
      paintMask(entry, planned, target);
    } else {
      node.classList?.add('rf-host');
      paintPlate(entry, planned);
    }
    entry.paintedKey = paintKey;
    stats.paints += 1;
  }

  function flush() {
    flushScheduled = false;
    if (isHidden() || isIdle()) {
      stats.deferred += dirty.size;
      return; // wake() reschedules
    }
    const t0 = now();
    for (const entry of [...dirty]) {
      dirty.delete(entry);
      if (!entries.has(entry)) continue;
      paintEntry(entry);
      if (now() - t0 >= FIELD_SLICE_MS && dirty.size) break;
    }
    stats.lastSliceMs = now() - t0;
    if (dirty.size) queueFlush();
  }

  function queueFlush() {
    if (flushScheduled || !dirty.size) return;
    flushScheduled = true;
    schedule(flush);
  }

  function markDirty(entry) {
    dirty.add(entry);
    queueFlush();
  }

  function repaintAll() {
    for (const entry of entries) {
      entry.paintedKey = '';
      dirty.add(entry);
    }
    queueFlush();
  }

  function start() {
    if (started || !doc) return;
    started = true;
    const wake = () => {
      if (!isHidden() && !isIdle()) queueFlush();
    };
    doc.addEventListener?.('visibilitychange', wake);
    observers.push(() => doc.removeEventListener?.('visibilitychange', wake));
    if (typeof win?.MutationObserver === 'function' || typeof MutationObserver === 'function') {
      const MO = win?.MutationObserver ?? MutationObserver;
      const mo = new MO((records) => {
        if (records.some((r) => r.attributeName !== 'data-idle')) repaintAll();
        else wake();
      });
      mo.observe(root(), { attributes: true, attributeFilter: ['data-theme-id', 'data-idle', 'data-slow'] });
      observers.push(() => mo.disconnect());
    }
    const mq = win?.matchMedia?.('(prefers-reduced-transparency: reduce)');
    if (mq?.addEventListener) {
      mq.addEventListener('change', repaintAll);
      observers.push(() => mq.removeEventListener?.('change', repaintAll));
    }
  }

  function register(node, options = {}) {
    start();
    const entry = {
      node,
      options: { mode: 'plate', tone: 'field', ...options },
      plate: null,
      paintedKey: '',
      masked: null,
      observed: null,
      ro: null,
    };
    entries.add(entry);
    const RO = win?.ResizeObserver ?? (typeof ResizeObserver !== 'undefined' ? ResizeObserver : null);
    if (RO) {
      entry.ro = new RO(() => markDirty(entry));
      entry.ro.observe(node);
    }
    markDirty(entry);
    return {
      update(next = {}) {
        entry.options = { ...entry.options, ...next };
        markDirty(entry);
      },
      destroy() {
        entry.ro?.disconnect();
        entries.delete(entry);
        dirty.delete(entry);
        clearPlate(entry);
        if (entries.size === 0) dispose();
      },
    };
  }

  function dispose() {
    for (const off of observers.splice(0)) off();
    for (const entry of [...entries]) {
      entry.ro?.disconnect();
      clearPlate(entry);
    }
    entries.clear();
    dirty.clear();
    flushScheduled = false;
    started = false;
  }

  return {
    register,
    repaintAll,
    dispose,
    planner,
    get stats() {
      return { ...stats, entries: entries.size, pending: dirty.size, planner: planner.cache.stats };
    },
  };
}

let shared = null;

/** The page's one manager (created on first use in a browser). */
export function getFieldSurfaceManager() {
  if (!shared) shared = createFieldSurfaceManager();
  return shared;
}

/**
 * Svelte action: `use:rothkoField={{ content, mode, tone }}`.
 * `mode: 'plate'` (default) paints the field behind the element (`tone: 'accent'` for the one action); `mode: 'mask'`
 * masks the element (or, with `target`, its first descendant matching that
 * selector: an image figure inside a card) by the field's contour.
 */
export function rothkoField(node, options) {
  if (typeof document === 'undefined') return {};
  const handle = getFieldSurfaceManager().register(node, options || {});
  return {
    update(next) {
      handle.update(next || {});
    },
    destroy() {
      handle.destroy();
    },
  };
}
