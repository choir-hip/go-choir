// The free area windows live in, measured from the desktop's own box.
//
// A desktop is not always the whole viewport: on the public landing page it
// is a framed block (.pl-frame) inside a padded sheet, shorter and narrower
// than window.innerWidth x innerHeight, with the prompt bar docked to the
// frame. Every window clamp therefore reads the desktop container, and falls
// back to the viewport only when the container has not been measured yet.
// Pure, no imports: node --test runs it (frontend/tests/landing-edition.test.mjs).

export const MIN_WINDOW_WIDTH = 200;
export const MIN_WINDOW_HEIGHT = 120;
/** The prompt bar's real height before it publishes a measurement. */
export const DEFAULT_PROMPT_DOCK = 56;
/** Gap kept between a framed public window and the frame / prompt dock. */
export const PUBLIC_WINDOW_MARGIN = 8;
export const COMPACT_BREAKPOINT = 768;

function finitePositive(value) {
  const n = Number(value);
  return Number.isFinite(n) && n > 0 ? n : 0;
}

/**
 * The box the desktop's windows are positioned in: the container's own
 * client size when it has one, else the viewport's.
 * @param {{clientWidth?: number, clientHeight?: number}|null|undefined} container
 * @param {{width?: number, height?: number}} [viewport]
 */
export function measureDesktopBox(container, viewport = {}) {
  const width = finitePositive(container?.clientWidth) || finitePositive(viewport.width) || 1280;
  const height = finitePositive(container?.clientHeight) || finitePositive(viewport.height) || 800;
  return { width, height };
}

/**
 * How much of the container the prompt bar takes at its top and bottom edges.
 * Rects are viewport rects (getBoundingClientRect), so the offset is relative
 * to the container whatever the container's place on the page.
 * @param {{placement?: string, themeTop?: number, themeBottom?: number, promptRect?: {top:number,bottom:number}|null, containerRect?: {top:number,bottom:number}|null, containerHeight?: number}} p
 */
export function promptOffsetsForContainer({
  placement = '',
  themeTop = 0,
  themeBottom = DEFAULT_PROMPT_DOCK,
  promptRect = null,
  containerRect = null,
  containerHeight = 0,
}) {
  if (!promptRect) return { top: themeTop, bottom: themeBottom };
  const containerTop = Number.isFinite(containerRect?.top) ? containerRect.top : 0;
  const containerBottom = Number.isFinite(containerRect?.bottom)
    ? containerRect.bottom
    : containerTop + containerHeight;
  if (placement === 'top') {
    const measured = Math.min(Math.max(0, promptRect.bottom - containerTop), containerHeight || Infinity);
    return { top: Math.max(themeTop, measured), bottom: 0 };
  }
  if (placement === 'bottom') {
    // Never more than the container itself, so a prompt bar outside the box
    // (or a stale rect) cannot squeeze the free area to nothing.
    const measured = Math.min(Math.max(0, containerBottom - promptRect.top), containerHeight || Infinity);
    return { top: 0, bottom: Math.max(themeBottom, measured) };
  }
  return { top: themeTop, bottom: themeBottom };
}

/**
 * The one rectangle every window must stay inside, in container coordinates.
 */
export function freeAreaFor({ width, height, insets = {}, promptOffsets = {} }) {
  const left = insets.left || 0;
  const right = insets.right || 0;
  const top = (insets.top || 0) + (promptOffsets.top || 0);
  const bottom = promptOffsets.bottom || 0;
  return {
    x: left,
    y: top,
    width: Math.max(MIN_WINDOW_WIDTH, width - left - right),
    height: Math.max(MIN_WINDOW_HEIGHT, height - (insets.top || 0) - (promptOffsets.top || 0) - bottom),
  };
}

/**
 * Clamp a window rectangle so it sits wholly inside the area: x >= area.x,
 * y >= area.y, right edge <= area right, bottom edge <= area bottom.
 */
export function fitRectInside(rect, area) {
  const width = Math.round(Math.min(Math.max(rect.width || 0, 0), area.width));
  const height = Math.round(Math.min(Math.max(rect.height || 0, 0), area.height));
  const x = Math.round(Math.min(Math.max(rect.x || 0, area.x), area.x + area.width - width));
  const y = Math.round(Math.min(Math.max(rect.y || 0, area.y), area.y + area.height - height));
  return { x, y, width, height };
}

/**
 * The signed-out home window (Autopaper) inside a desktop box. On a compact
 * box it fills the free area edge to edge above the prompt dock; on a wide
 * box it is a large window with room around it. Always inside the area.
 * @param {{width:number,height:number,promptBottom?:number,promptTop?:number,insets?:object}} box
 */
export function publicWindowGeometry({ width, height, promptBottom = DEFAULT_PROMPT_DOCK, promptTop = 0, insets = {} }) {
  const area = freeAreaFor({ width, height, insets, promptOffsets: { top: promptTop, bottom: promptBottom } });
  const compact = width < COMPACT_BREAKPOINT;
  if (compact) {
    const m = Math.min(PUBLIC_WINDOW_MARGIN, Math.floor(area.width / 4), Math.floor(area.height / 4));
    return fitRectInside(
      { x: area.x + m, y: area.y + m, width: area.width - m * 2, height: area.height - m * 2 },
      area,
    );
  }
  const insetX = Math.max(32, Math.round(width * 0.06));
  const top = Math.min(34, Math.round(area.height * 0.06));
  return fitRectInside(
    {
      x: area.x + insetX,
      y: area.y + top,
      width: Math.min(area.width - insetX * 2, Math.max(820, Math.round(width * 0.84))),
      height: Math.min(area.height - top - PUBLIC_WINDOW_MARGIN, Math.max(620, Math.round(height * 0.86))),
    },
    area,
  );
}
