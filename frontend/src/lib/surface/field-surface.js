// Production wiring for the Rothko field (`rothko_field`): a content-addressed,
// theme-gamut-fitted surface painted behind an element from ONE shared WebGL2
// context, with a static SVG-mask fallback. Pure ES module (no Svelte, no Node
// built-ins); the DOM and the renderer factory are injected so the whole policy
// is testable under `node --test`.
//
// Rules this module keeps (docs/design/rothko-field-visual-surface-2026-12-21.md):
//   - one shared WebGL2 context for the page, never one per card;
//   - NO requestAnimationFrame anywhere: a field is painted on demand when its
//     content, size bucket or theme changes, so an idle page costs 0 frames;
//   - painting is deferred while the document is hidden or `data-idle` is set,
//     and flushed when the page wakes;
//   - `prefers-reduced-motion` and a missing WebGL2 both take the static SVG tier;
//   - only the Rothko themes carry fields; every other theme is left alone.

import { rothkoFieldParams } from './digest.js';
import {
  ROTHKO_GAMUT_PRESETS,
  contrastRatio,
  hexToRgb01,
  oklchToColor,
  sampleRothkoGamut,
} from './color.js';
import {
  createFieldCache,
  generateRothkoMaskSVG,
  makeFieldCacheKey,
  quantizeFieldDimension,
} from './geometry.js';
import { createRothkoWebGLRenderer } from './webgl.js';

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
 * Conservative worst-case post-coat sRGB channel modulation from `webgl.js`:
 * `srgb * (1 + grain * uGrainStrength * edgeToothBoost)` with |grain| <= 1,
 * default uGrainStrength = 0.085, edgeToothBoost <= 1.65 (~0.14025), plus 8-bit rounding margin.
 */
export const FIELD_MAX_GRAIN_SHIFT = 0.15;

/** Largest backing store for one field (device pixels). Soft pigment needs no more. */
export const FIELD_MAX_PIXELS = 1_000_000;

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

/** 4 px buckets under 96 px (buttons, chips), 8 px above (cards, frames). */
export function fieldBucket(width, height) {
  const step = Math.min(width, height) < 96 ? 2 : 8;
  return {
    step,
    width: quantizeFieldDimension(width, step),
    height: quantizeFieldDimension(height, step),
  };
}

/** Device-pixel ratio that keeps the backing store within FIELD_MAX_PIXELS unconditionally. */
export function fieldDpr(width, height, requestedDpr = 1, maxDpr = 2, maxPixels = FIELD_MAX_PIXELS) {
  const wanted = Math.min(maxDpr, Math.max(0.5, Number.isFinite(requestedDpr) ? requestedDpr : 1));
  const area = Math.max(1, width * height);
  const cap = Math.sqrt(maxPixels / area);
  return Math.min(wanted, cap);
}

function scaleRgb01(rgb, factor) {
  return {
    r: Math.min(1, Math.max(0, rgb.r * factor)),
    g: Math.min(1, Math.max(0, rgb.g * factor)),
    b: Math.min(1, Math.max(0, rgb.b * factor)),
  };
}

/**
 * Worst contrast across every coat AND its worst-case WebGL grain-modulated
 * sRGB endpoints (`1 ± maxGrainShift`) against every ink. Because WCAG contrast
 * is monotonic in luminance, bounding both shaded endpoints guarantees every
 * rendered WebGL pixel clears `minRatio`.
 */
export function worstCoatContrast(gamut, inks, maxGrainShift = FIELD_MAX_GRAIN_SHIFT) {
  let worst = Infinity;
  const lo = 1 - maxGrainShift;
  const hi = 1 + maxGrainShift;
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
 * lightness (away from the ink) until every grain-modulated coat clears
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

/**
 * Deterministic field plan: params, gamut and SVG mask for
 * (content, size bucket, theme, inks). Cached in a bounded LRU.
 */
export function createFieldPlanner({ maxEntries = 192 } = {}) {
  const cache = createFieldCache({ maxEntries });
  function plan({ content, width, height, themeId, inks = [], shape = 'rect', featherPx, irregularity = 0.5, needMask = true }) {
    const preset = ROTHKO_FIELD_THEMES[themeId];
    if (!preset) return null;
    const bucket = fieldBucket(width, height);
    const inkKey = inks.map((c) => [c.r, c.g, c.b].map((v) => Math.round(v * 255).toString(16).padStart(2, '0')).join('')).join('.');
    const optKey = `${shape}|${featherPx ?? ''}|${irregularity}|${needMask ? 'm' : 'g'}`;
    const key = `${themeId}|${inkKey}|${optKey}|${makeFieldCacheKey(String(content), bucket.width, bucket.height, preset, bucket.step)}`;
    return cache.getOrCompute(key, () => {
      const spec = rothkoFieldParams(content, {
        width: bucket.width,
        height: bucket.height,
        shape,
        irregularity,
        ...(Number.isFinite(featherPx) ? { featherPx } : {}),
      });
      const fit = fitGamutToInks(spec.digest, preset, inks);
      const mask = needMask ? generateRothkoMaskSVG(spec) : null;
      return { key, bucket, spec, gamut: fit.gamut, fit, mask, themeId };
    });
  }
  return { plan, cache };
}

function coatGradient(gamut) {
  const [under, body, halo, band] = gamut.coats;
  return `linear-gradient(180deg, ${halo.css} 0%, ${body.css} 22%, ${band.css} 52%, ${body.css} 78%, ${under.css} 100%)`;
}

/**
 * The page-wide field surface manager. `env` injects the DOM so tests can run it
 * in Node: { document, window, createRenderer }. `register(node, options)` paints
 * a plate behind `node` and returns { update, destroy }.
 */
export function createFieldSurfaceManager(env = {}) {
  const doc = env.document ?? (typeof document !== 'undefined' ? document : null);
  const win = env.window ?? (typeof window !== 'undefined' ? window : null);
  const createRenderer = env.createRenderer ?? ((canvas) => createRothkoWebGLRenderer(canvas, { maxDpr: 2, preserveDrawingBuffer: true }));
  const schedule = env.schedule ?? ((fn) => setTimeout(fn, 0));
  const now = env.now ?? (() => (typeof performance !== 'undefined' ? performance.now() : Date.now()));
  const planner = createFieldPlanner();

  const entries = new Set();
  const dirty = new Set();
  let renderer = null;
  let rendererTried = false;
  let sharedCanvas = null;
  let flushScheduled = false;
  let started = false;
  const observers = [];
  const stats = {
    contexts: 0,
    paints: 0,
    webglPaints: 0,
    svgPaints: 0,
    maskPaints: 0,
    deferred: 0,
    rafFrames: 0, // by construction: this module never requests an animation frame
    lastSliceMs: 0,
  };

  const root = () => doc?.documentElement ?? null;
  const themeId = () => root()?.getAttribute?.('data-theme-id') ?? root()?.dataset?.themeId ?? '';
  const isIdle = () => !!root()?.hasAttribute?.('data-idle');
  const isHidden = () => !!doc?.hidden;
  const reducedMotion = () => !!win?.matchMedia?.('(prefers-reduced-motion: reduce)')?.matches;

  function sharedRenderer() {
    if (rendererTried) return renderer;
    rendererTried = true;
    try {
      sharedCanvas = doc.createElement('canvas');
      renderer = createRenderer(sharedCanvas) || null;
      if (renderer) stats.contexts = 1;
    } catch (_err) {
      renderer = null;
    }
    return renderer;
  }

  function readInks(node) {
    const cs = win?.getComputedStyle?.(node);
    const read = (name) => parseCssColor(cs?.getPropertyValue?.(name) ?? '');
    return FIELD_INK_TOKENS.map(read).filter(Boolean);
  }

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
      entry.canvas = null;
      entry.svg = null;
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
    const uri = planned.mask.cssMaskImage;
    n.style.setProperty('mask-image', uri);
    n.style.setProperty('-webkit-mask-image', uri);
    n.style.setProperty('mask-size', '100% 100%');
    n.style.setProperty('-webkit-mask-size', '100% 100%');
    n.style.setProperty('mask-repeat', 'no-repeat');
    n.style.setProperty('-webkit-mask-repeat', 'no-repeat');
    n.setAttribute('data-rothko-field', 'mask');
    n.setAttribute('data-rothko-field-digest', planned.spec.digest.slice(0, 12));
    stats.maskPaints += 1;
  }

  function paintSvg(entry, planned) {
    const plate = ensurePlate(entry);
    if (entry.canvas) {
      entry.canvas.remove?.();
      entry.canvas = null;
    }
    if (!entry.svg) {
      entry.svg = doc.createElement('span');
      entry.svg.className = 'rf-svg';
      plate.appendChild(entry.svg);
    }
    const mask = planned.mask.cssMaskImage;
    const s = entry.svg.style;
    s.setProperty('background-image', coatGradient(planned.gamut));
    s.setProperty('mask-image', mask);
    s.setProperty('-webkit-mask-image', mask);
    s.setProperty('mask-size', '100% 100%');
    s.setProperty('-webkit-mask-size', '100% 100%');
    entry.node.setAttribute('data-rothko-field', 'svg');
    stats.svgPaints += 1;
  }

  function paintWebgl(entry, planned, r) {
    const { bucket } = planned;
    const dpr = fieldDpr(bucket.width, bucket.height, win?.devicePixelRatio ?? 1, r.maxDpr ?? 2);
    const result = r.render(planned.spec, planned.gamut, { width: bucket.width, height: bucket.height, dpr });
    if (!result) return false;
    const plate = ensurePlate(entry);
    if (entry.svg) {
      entry.svg.remove?.();
      entry.svg = null;
    }
    if (!entry.canvas) {
      entry.canvas = doc.createElement('canvas');
      entry.canvas.className = 'rf-canvas';
      plate.appendChild(entry.canvas);
    }
    const c = entry.canvas;
    if (c.width !== result.pixelWidth) c.width = result.pixelWidth;
    if (c.height !== result.pixelHeight) c.height = result.pixelHeight;
    const ctx = c.getContext('2d');
    if (!ctx) return false;
    ctx.clearRect(0, 0, c.width, c.height);
    ctx.drawImage(sharedCanvas, 0, 0);
    entry.node.setAttribute('data-rothko-field', 'webgl');
    stats.webglPaints += 1;
    return true;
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
    const inks = options.mode === 'mask' ? [] : readInks(node);
    const planned = planner.plan({
      content: options.content,
      width,
      height,
      themeId: theme,
      inks,
      shape: options.shape,
      featherPx: options.featherPx,
      irregularity: options.irregularity,
      needMask: true,
    });
    if (!planned) return;
    const paintKey = `${planned.key}|${options.mode}`;
    if (entry.paintedKey === paintKey) return;
    if (options.mode === 'mask') {
      paintMask(entry, planned, target);
    } else {
      node.classList?.add('rf-host');
      node.setAttribute('data-rothko-field-digest', planned.spec.digest.slice(0, 12));
      const r = reducedMotion() ? null : sharedRenderer();
      if (!(r && paintWebgl(entry, planned, r))) paintSvg(entry, planned);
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
        if (records.some((r) => r.attributeName === 'data-theme-id')) repaintAll();
        else wake();
      });
      mo.observe(root(), { attributes: true, attributeFilter: ['data-theme-id', 'data-idle'] });
      observers.push(() => mo.disconnect());
    }
    const mql = win?.matchMedia?.('(prefers-reduced-motion: reduce)');
    if (mql?.addEventListener) {
      mql.addEventListener('change', repaintAll);
      observers.push(() => mql.removeEventListener('change', repaintAll));
    }
  }

  function register(node, options = {}) {
    start();
    const entry = {
      node,
      options: { mode: 'plate', shape: 'rect', irregularity: 0.5, ...options },
      plate: null,
      canvas: null,
      svg: null,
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
    renderer?.dispose?.();
    renderer = null;
    sharedCanvas = null;
    rendererTried = false;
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
 * Svelte action: `use:rothkoField={{ content, mode, shape, featherPx }}`.
 * `mode: 'plate'` (default) paints the field behind the element; `mode: 'mask'`
 * masks the element (or, with `target`, its first descendant matching that
 * selector: an image figure inside a card) by the field's alpha.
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
