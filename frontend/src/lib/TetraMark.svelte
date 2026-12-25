<!--
  TetraMark — the Choir mark, now the living Simplex.

  Renders the continuous n-simplex from simplex.ts as a crisp layered SVG:
  a soft Chardonnay ambient underglow, a broad dark Pine-Teal feathered rim,
  a rich Verdigris body and a luminous Verdigris-mint inner spine whose
  travelling bound-quantum pulses modulate the stroke.

  `size` is a prop rather than something a caller reaches in and overrides
  with CSS. Svelte compiles a component's own class selector with the
  scoping class attached twice — `.tetra-mark.svelte-x.svelte-x` — so it
  outranks any `.wrapper :global(svg)` a parent can write. A caller trying
  to size this from outside therefore loses the specificity fight silently:
  the rule lands, the mark stays 1.35rem, and the failure looks like a
  layout bug rather than a cascade bug. (It did. The landing hero mark was
  rendering at 22px, left-aligned inside a 116px box.)
-->
<script lang="ts">
  import { isSlowHost } from './slow-host.js';
  import { onDestroy, onMount } from 'svelte';
  import { onIdleChange } from './idle';
  import {
    SIMPLEX_VIEWBOX,
    simplexDimensionTarget,
    simplexFrame,
    simplexRestStrokes,
    type SimplexMode,
    type SimplexStroke,
  } from './simplex';

  export let label = 'Desk';
  /** Any CSS length. Inline so it always wins, which is the point. */
  export let size = '1.35rem';
  export let mode: SimplexMode = 'idle';

  let strokes: SimplexStroke[] = simplexRestStrokes();
  let raf = 0;
  let lastNow = 0;
  let elapsed = 0;
  let dimension = 2.8;
  let energy = 0.62;
  let reducedMotion = false;
  let pageIdle = false;
  let pageHidden = false;
  let offScreen = false;
  let svg: SVGSVGElement | null = null;
  let seen: IntersectionObserver | null = null;
  let media: MediaQueryList | null = null;
  let onMediaChange: (() => void) | null = null;
  let onVisibilityChange: (() => void) | null = null;
  let unsubscribeIdle: (() => void) | null = null;

  function targetEnergy(nextMode: SimplexMode): number {
    if (nextMode === 'thinking') return 1.55;
    if (nextMode === 'listening') return 1.0;
    return 0.62;
  }

  function stopLoop() {
    if (raf) {
      cancelAnimationFrame(raf);
      raf = 0;
    }
    lastNow = 0;
  }

  function tick(now: number) {
    if (!reducedMotion && isSlowHost()) {
      reducedMotion = true; // found slow while the page was open (slow-host.js)
      syncLoop();
      return;
    }
    if (reducedMotion || pageIdle || pageHidden || offScreen) {
      stopLoop();
      return;
    }
    const dt = lastNow > 0 ? Math.min(0.05, Math.max(0, (now - lastNow) / 1000)) : 0;
    lastNow = now;
    elapsed += dt;
    const targetD = simplexDimensionTarget(mode, elapsed);
    const targetE = targetEnergy(mode);
    const k = dt > 0 ? 1 - Math.exp(-dt / 0.16) : 0;
    dimension += (targetD - dimension) * k;
    energy += (targetE - energy) * k;
    strokes = simplexFrame(elapsed, { mode, dimension, energy }).strokes;
    raf = requestAnimationFrame(tick);
  }

  function syncLoop() {
    if (reducedMotion) {
      stopLoop();
      strokes = simplexRestStrokes();
      return;
    }
    if (pageIdle || pageHidden || offScreen) {
      stopLoop();
      return;
    }
    if (!raf) {
      lastNow = 0;
      raf = requestAnimationFrame(tick);
    }
  }

  onMount(() => {
    media = window.matchMedia?.('(prefers-reduced-motion: reduce)') || null;
    reducedMotion = Boolean(media?.matches) || isSlowHost();
    pageHidden = typeof document !== 'undefined' && document.visibilityState === 'hidden';
    const applyMedia = () => {
      reducedMotion = Boolean(media?.matches) || isSlowHost();
      syncLoop();
    };
    const applyVisibility = () => {
      pageHidden = document.visibilityState === 'hidden';
      syncLoop();
    };
    onMediaChange = applyMedia;
    onVisibilityChange = applyVisibility;
    media?.addEventListener?.('change', applyMedia);
    document.addEventListener('visibilitychange', applyVisibility);
    unsubscribeIdle = onIdleChange((idle) => {
      pageIdle = idle;
      syncLoop();
    });
    // Scrolled away, it draws nothing: on the landing page it cost most of what a scroll did.
    if (svg && typeof IntersectionObserver === 'function') {
      seen = new IntersectionObserver((entries) => {
        offScreen = !entries[entries.length - 1].isIntersecting;
        syncLoop();
      });
      seen.observe(svg);
    }
    syncLoop();
  });

  onDestroy(() => {
    stopLoop();
    seen?.disconnect();
    if (media && onMediaChange) media.removeEventListener?.('change', onMediaChange);
    if (onVisibilityChange) document.removeEventListener('visibilitychange', onVisibilityChange);
    unsubscribeIdle?.();
  });
</script>

<svg
  bind:this={svg}
  class="tetra-mark simplex-mark"
  viewBox={SIMPLEX_VIEWBOX}
  role="img"
  aria-label={label}
  aria-hidden={label ? undefined : 'true'}
  focusable="false"
  style:width={size}
  style:height={size}
>
  {#each strokes as stroke, index (index)}
    <g
      class="simplex-arm simplex-arm-{stroke.kind}"
      data-simplex-arm={stroke.kind}
      data-simplex-vertex={stroke.vertex}
    >
      <path
        class="simplex-glow"
        d={stroke.d}
        stroke-width={(stroke.halfWidth * 3.4).toFixed(2)}
        opacity={(0.2 * stroke.alpha).toFixed(3)}
      />
      <path
        class="simplex-rim"
        d={stroke.d}
        stroke-width={(stroke.halfWidth * 2.45).toFixed(2)}
        opacity={(0.72 * stroke.alpha).toFixed(3)}
      />
      <path
        class="simplex-body"
        d={stroke.d}
        stroke-width={(stroke.halfWidth * 1.7).toFixed(2)}
        opacity={stroke.alpha.toFixed(3)}
      />
      {#each stroke.spine as segment}
        {@const lift = Math.min(1, Math.max(0, segment.energy / 4.2))}
        <path
          class="simplex-spine"
          d={segment.d}
          stroke-width={(stroke.halfWidth * (0.38 + 0.3 * lift)).toFixed(2)}
          opacity={((0.28 + 0.68 * lift) * stroke.alpha).toFixed(3)}
        />
      {/each}
    </g>
  {/each}
</svg>

<style>
  .tetra-mark {
    display: block;
    flex-shrink: 0;
    color: var(--choir-tetramark-color, var(--choir-accent));
    overflow: visible;
  }
  .simplex-mark path {
    fill: none;
    stroke-linecap: round;
    stroke-linejoin: round;
  }
  .simplex-glow {
    stroke: var(--choir-accent-2, var(--choir-accent));
  }
  .simplex-rim {
    stroke: color-mix(in srgb, var(--choir-tetramark-color, var(--choir-accent)) 32%, black);
  }
  .simplex-body {
    stroke: var(--choir-tetramark-color, var(--choir-accent));
  }
  .simplex-spine {
    stroke: color-mix(in srgb, var(--choir-tetramark-color, var(--choir-accent)) 46%, white);
  }
</style>
