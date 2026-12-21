// The Simplex mark as a static SVG for the store panels and films.
//
// Geometry: the six bowed strokes of frontend/src/lib/simplex.ts `simplexRestStrokes()` (the deterministic rest pose, viewBox 0 0 512 512): three
// chords meeting at the centre node and three outer arms. They are copied here, not imported, because that file is TypeScript for the web build and
// these scripts run on plain Node. If the mark's rest pose changes, regenerate with:
//   node --experimental-strip-types -e "import('./frontend/src/lib/simplex.ts').then(m=>console.log(JSON.stringify(m.simplexRestStrokes().map(s=>({k:s.kind,d:s.d,hw:+s.halfWidth.toFixed(1),a:+s.alpha.toFixed(2)})))))"
// test-panels.mjs checks that the count and viewBox still match what the panels expect.
export const SIMPLEX_VIEWBOX = '0 0 512 512';
export const SIMPLEX_STROKES = [
  { k: 'chord', d: 'M 268.19 69.05 C 252.27 146.63 246.82 224.93 251.82 303.97', hw: 21.0, a: 0.90 },
  { k: 'chord', d: 'M 423.12 389.81 C 368.19 356.87 311.08 328.26 251.82 303.97', hw: 21.3, a: 0.91 },
  { k: 'chord', d: 'M 79.55 367.99 C 139.68 353.93 197.10 332.59 251.82 303.97', hw: 21.3, a: 0.91 },
  { k: 'outer', d: 'M 406.82 291.67 C 370.52 211.29 324.31 137.09 268.19 69.05', hw: 23.3, a: 0.95 },
  { k: 'outer', d: 'M 201.14 123.28 C 150.26 199.70 109.73 281.27 79.55 367.99', hw: 23.4, a: 0.96 },
  { k: 'outer', d: 'M 163.95 406.06 C 250.75 407.18 337.14 401.77 423.12 389.81', hw: 23.6, a: 0.96 },
];

const stroke = (s, color, width, opacity) =>
  `<path d="${s.d}" fill="none" stroke="${color}" stroke-opacity="${opacity}" stroke-width="${width.toFixed(1)}" stroke-linecap="round" stroke-linejoin="round"/>`;

// fill: the stroke colour (any CSS colour, default currentColor); halo: soft glow in the same colour; rim: a dark edge, for dark grounds only.
export function simplexSvg({ fill = 'currentColor', halo = true, rim = false, className = 'simplex' } = {}) {
  const g = (cls, body) => `<g class="simplex-${cls}">${body}</g>`;
  const parts = [];
  if (halo) parts.push(g('halo', SIMPLEX_STROKES.map((s) => stroke(s, fill, s.hw * 3.4, 0.16)).join('')));
  if (rim) parts.push(g('rim', SIMPLEX_STROKES.map((s) => stroke(s, '#000', s.hw * 2.45, 0.48)).join('')));
  parts.push(g('body', SIMPLEX_STROKES.map((s) => stroke(s, fill, s.hw * 1.7, 1)).join('')));
  parts.push(`<circle class="simplex-node" cx="256" cy="256" r="14" fill="${fill}" fill-opacity="0.92"/>`);
  return `<svg class="${className}" viewBox="${SIMPLEX_VIEWBOX}" xmlns="http://www.w3.org/2000/svg" aria-hidden="true">${parts.join('')}</svg>`;
}
