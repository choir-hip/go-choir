// The browser half of the prototype page (docs/design/rothko-design-system-prototype-2026-12-24.html, written by `cli.mjs page`).
// Every shape comes from the repo's generator through solver.mjs; every colour from solveTheme. THEMES is inlined by the builder.
import * as S from './solver.mjs';

const TIERS = [[3, 'T3 Medium'], [2, 'T2 Coats'], [1, 'T1 Glaze'], [0, 'T0 Print']];
const el = (tag, style = '', text) => { const n = document.createElement(tag); n.style.cssText = style; if (text !== undefined) n.textContent = text; return n; };

/** Two screens: a page and a desk. The same words in every theme, so the same contours. Fields are in paint order. */
const page = (say) => [
  { role: 'card', on: 'ground', box: [30, 58, 280, 156], key: say.title, words: [[say.title, 18, 16, 'read', 21, 'serif', 700], ['A card on the ground. Its edge is the edge of these words.', 18, 48, 'quiet', 14, 'sans', 400]] },
  { role: 'well', on: 'card', box: [48, 158, 160, 40], key: 'Search this story', words: [['Search this story', 12, 11, 'quiet', 14, 'sans', 400]] },
  { role: 'act', on: 'card', box: [224, 158, 70, 40], key: 'Read', words: [['Read', 17, 10, 'onAct', 15, 'sans', 600]] },
  { role: 'act', on: 'ground', box: [44, 250, 104, 44], key: 'Sign in', focus: true, words: [['Focused', 23, 12, 'onAct', 15, 'sans', 600]] },
  { role: 'card', on: 'ground', box: [186, 250, 116, 44], key: 'Pressed', state: 'press', words: [['Pressed', 28, 12, 'read', 15, 'sans', 600]] },
];
const desk = () => [
  { role: 'plane', on: 'desk', box: [30, 30, 210, 190], key: 'Letters', words: [['Letters', 16, 14, 'read', 17, 'serif', 700], ['It carries a ground.', 16, 40, 'quiet', 13, 'sans', 400]] },
  { role: 'card', on: 'plane', box: [46, 104, 140, 44], key: 'From the river town', words: [['From the river', 14, 12, 'read', 14, 'serif', 600]] },
  { role: 'plane', on: 'desk', box: [120, 170, 190, 126], key: 'Notes', words: [['Notes', 16, 14, 'read', 17, 'serif', 700], ['Over the first.', 16, 40, 'quiet', 13, 'sans', 400]] },
  { role: 'float', on: 'plane', box: [204, 84, 110, 118], key: 'Add to queue Share Remove', words: [['Queue', 16, 16, 'read', 14, 'sans', 600], ['Share', 16, 48, 'press', 14, 'sans', 600], ['Remove', 16, 80, 'danger', 14, 'sans', 600]] },
];
const W = 340, H = 326;

// ---- one GL context for the page; each scene is drawn and copied out (browsers lose the oldest of many contexts)
let gl, prog, glCanvas;
const VS = 'attribute vec2 p;attribute vec4 c;uniform vec2 r;varying vec4 v;varying vec2 w;void main(){v=c;w=p;gl_Position=vec4(p.x/r.x*2.-1.,1.-p.y/r.y*2.,0,1);}';
const FS = `precision highp float;varying vec4 v;varying vec2 w;
float h(vec2 q){return fract(sin(dot(floor(q),vec2(127.1,311.7)))*43758.5453);}
float n(vec2 q){vec2 i=floor(q),f=fract(q);f=f*f*(3.-2.*f);return mix(mix(h(i),h(i+vec2(1,0)),f.x),mix(h(i+vec2(0,1)),h(i+1.),f.x),f.y);}
void main(){float warp=n(w*vec2(1.6,.07)),weft=n(w*vec2(.07,1.6)+9.),wash=n(w*.035+3.);float g=(warp+weft)*.32+wash*.36-.5;
float a=v.a<.995?clamp(v.a*(1.+g*.9),0.,1.):1.;vec3 c=clamp(v.rgb*(1.+g*.03),0.,1.);gl_FragColor=vec4(c*a,a);}`;
function glInit() {
  glCanvas = document.createElement('canvas');
  gl = glCanvas.getContext('webgl', { antialias: true, premultipliedAlpha: true, preserveDrawingBuffer: true });
  if (!gl) return false;
  prog = gl.createProgram();
  for (const [type, src] of [[gl.VERTEX_SHADER, VS], [gl.FRAGMENT_SHADER, FS]]) { const s = gl.createShader(type); gl.shaderSource(s, src); gl.compileShader(s); if (!gl.getShaderParameter(s, gl.COMPILE_STATUS)) throw new Error(gl.getShaderInfoLog(s)); gl.attachShader(prog, s); }
  gl.linkProgram(prog); gl.useProgram(prog);
  return true;
}
const rgb = (hex) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255);
/** A coat as triangles: a flat middle and a rim that thins to nothing over `feather` points, which paths cannot do. */
function coatMesh(out, points, x0, y0, hex, alpha, feather) {
  const c = rgb(hex), xs = points.map((p) => p[0]), ys = points.map((p) => p[1]);
  const bx = [Math.min(...xs), Math.min(...ys), Math.max(...xs), Math.max(...ys)], m = Math.min(24, (bx[2] - bx[0]) * 0.35, (bx[3] - bx[1]) * 0.35);
  const inner = ([x, y]) => [Math.min(bx[2] - m, Math.max(bx[0] + m, x)), Math.min(bx[3] - m, Math.max(bx[1] + m, y))];
  const v = (p, a) => out.push(p[0] + x0, p[1] + y0, ...c, a);
  // At a corner the end of one side can reach past the start of the next; a point that turns back is left out, so no triangle folds over another.
  let corner = '', turned = 0;
  const ahead = points.filter((p) => {
    const q = inner(p), key = q.join();
    if (!((q[0] === bx[0] + m || q[0] === bx[2] - m) && (q[1] === bx[1] + m || q[1] === bx[3] - m))) { corner = ''; return true; }
    let t = Math.atan2(p[1] - q[1], p[0] - q[0]);
    if (key !== corner) { corner = key; turned = t; return true; }
    while (t < turned - Math.PI) t += 2 * Math.PI;
    if (t < turned) return false;
    turned = t; return true;
  });
  const ring = ahead.map((p) => { const q = inner(p), d = Math.hypot(p[0] - q[0], p[1] - q[1]) || 1, t = Math.min(1, feather / d); return [q, [p[0] + (q[0] - p[0]) * t, p[1] + (q[1] - p[1]) * t], p]; });
  ring.forEach((a, i) => {
    const b = ring[(i + 1) % ring.length];
    v(a[0], alpha); v(a[1], alpha); v(b[1], alpha); v(a[0], alpha); v(b[1], alpha); v(b[0], alpha);
    if (feather > 0) { v(a[1], alpha); v(a[2], 0); v(b[2], 0); v(a[1], alpha); v(b[2], 0); v(b[1], alpha); }
  });
  const q = [[bx[0] + m, bx[1] + m], [bx[2] - m, bx[1] + m], [bx[2] - m, bx[3] - m], [bx[0] + m, bx[3] - m]];
  for (const i of [0, 1, 2, 0, 2, 3]) v(q[i], alpha);
}
function glDraw(ground, verts, target) {
  const k = 2;
  if (glCanvas.width !== W * k) { glCanvas.width = W * k; glCanvas.height = H * k; }
  gl.viewport(0, 0, W * k, H * k); gl.clearColor(...rgb(ground), 1); gl.clear(gl.COLOR_BUFFER_BIT);
  gl.enable(gl.BLEND); gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
  gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer()); gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(verts), gl.STREAM_DRAW);
  for (const [name, size, at] of [['p', 2, 0], ['c', 4, 8]]) { const l = gl.getAttribLocation(prog, name); gl.enableVertexAttribArray(l); gl.vertexAttribPointer(l, size, gl.FLOAT, false, 24, at); }
  gl.uniform2f(gl.getUniformLocation(prog, 'r'), W, H);
  gl.drawArrays(gl.TRIANGLES, 0, verts.length / 6);
  target.getContext('2d').drawImage(glCanvas, 0, 0);
}

function paint(host, solved, tier, say, { panel = false, bare = false, settle = 0, on = 'ground' } = {}) {
  const P = S.INK_PANEL, ground = (panel ? P : solved.bodies)[on];
  host.replaceChildren(); host.style.cssText = `position:relative;width:${W}px;height:${H}px;overflow:hidden;background:${ground}`;
  const verts = [], fields = on === 'desk' ? desk() : page(say);
  // T3's ground carries the medium too: one cloth under everything.
  if (tier === 3) for (const [x, y] of [[0, 0], [W, 0], [W, H], [0, 0], [W, H], [0, H]]) verts.push(x, y, ...rgb(ground), 1);
  let svg = '';
  for (const f of fields) {
    const [x, y, w, h] = f.box, g = S.fieldCoats(f.key, w, h, { role: f.role, tier: Math.min(2, tier), focus: !!f.focus });
    const parent = S.bodyOf(solved, f.on), pig = S.warmOf(g.seed) ? 'warm' : 'cool';
    let body = panel ? (f.role === 'well' ? (f.on === 'card' ? P.ground : P.card) : f.role === 'plane' ? P.ground : P[f.role]) : S.bodyOf(solved, f.role, f.on);
    if (f.state && !panel) body = S.over(solved.ink.read.hex, body, solved.wash[f.state]);
    const kind = f.role === 'plane' ? 'ground' : f.role === 'well' ? (f.on === 'card' ? 'ground' : 'card') : f.role;
    const scum = solved.scumble[kind][pig];
    const colour = { body, focus: panel ? (f.role === 'act' ? P.focusOnAct : P.focus) : f.role === 'act' ? solved.ink.read.hex : solved.focus.hex, scumble: scum.hex, under: panel ? P.under : f.role === 'well' ? body : S.underOf(solved, g.seed, f.role === 'plane' || f.role === 'float' ? solved.bodies.ground : parent, tier) };
    const coats = g.coats.filter((c) => c.role !== 'scumble' || scum.alpha > 0);
    if (tier === 3) coats.forEach((c, i) => {
      const loose = settle && c.role === 'under' ? c.points.map(([px, py], k) => { const s = settle * 5 * Math.sin(k * 0.21 + i * 1.7); return [px + (px < 0 ? -s : px > g.w ? s : 0), py + (py < 0 ? -s : py > g.h ? s : 0)]; }) : c.points;
      coatMesh(verts, loose, x, y, colour[c.role], c.role === 'scumble' ? scum.alpha : c.opacity, c.role === 'under' ? g.reach * 0.35 : c.role === 'scumble' ? 6 : c.opacity < 1 ? g.amp * 0.8 : 0.6);
    });
    else for (const c of coats) svg += `<path transform="translate(${x} ${y})" fill="${colour[c.role]}" fill-opacity="${c.role === 'scumble' ? scum.alpha : c.opacity}" d="${S.pathOf(c.points)}"/>`;
  }
  if (tier === 3) { const c = el('canvas', `position:absolute;inset:0;width:${W}px;height:${H}px`); c.width = W * 2; c.height = H * 2; host.append(c); glDraw(ground, verts, c); }
  else { const d = el('div', 'position:absolute;inset:0'); d.innerHTML = `<svg width="${W}" height="${H}" viewBox="0 0 ${W} ${H}" aria-hidden="true">${svg}</svg>`; host.append(d); }
  if (bare) return;
  const ink = (k) => (panel ? P[k] ?? P.read : solved.ink[k].hex);
  if (on === 'ground') host.append(el('div', `position:absolute;left:30px;top:16px;font:400 13px system-ui;color:${ink('quiet')}`, 'The ground: the page itself'));
  for (const f of fields) for (const [text, dx, dy, k, size, face, weight] of f.words) {
    host.append(el('div', `position:absolute;left:${f.box[0] + dx}px;top:${f.box[1] + dy}px;width:${f.box[2] - dx * 2 + 8}px;font:${weight} ${size}px/1.35 ${face === 'serif' ? 'ui-serif,Georgia,serif' : 'system-ui'};color:${ink(k)}`, text));
  }
}

const words = ['Wind over the grid', 'A quiet market', 'The river town votes'];
export function start(themes) {
  const ok = glInit(), q = new URLSearchParams(location.search), main = document.querySelector('main');
  const only = q.get('theme'), bare = q.has('bare');
  const hero = themes.find((t) => t.name === (only ?? 'rothko/dark')), hs = S.solveTheme(hero.colors);
  const root = document.documentElement.style;
  root.setProperty('--ground', hs.bodies.ground); root.setProperty('--read', hs.ink.read.hex); root.setProperty('--quiet', hs.ink.quiet.hex); root.setProperty('--press', hs.ink.press.hex);
  const live = document.querySelector('#live'), say = document.querySelector('#say');
  let i = 0, frame = 0;
  const top = ok ? 3 : 2;
  const draw = (settle) => paint(live, hs, top, { title: words[i] }, { settle });
  draw(0);
  say.onclick = () => {
    i = (i + 1) % words.length; cancelAnimationFrame(frame);
    if (matchMedia('(prefers-reduced-motion: reduce)').matches || top < 3) { draw(0); return; }
    const t0 = performance.now(), tick = (now) => { const t = Math.min(1, (now - t0) / 1600); draw((1 - t) ** 3); if (t < 1) frame = requestAnimationFrame(tick); };
    frame = requestAnimationFrame(tick);
  };
  const panel = document.querySelector('#panel'); paint(panel, hs, 0, { title: words[0] }, { panel: true });
  const panelDesk = document.querySelector('#panel-desk'); paint(panelDesk, hs, 0, {}, { panel: true, on: 'desk' });
  const rows = only ? [hero] : themes;
  const seen = new IntersectionObserver((es) => { for (const e of es) if (e.isIntersecting) { seen.unobserve(e.target); e.target.paint(); } }, { rootMargin: '600px' });
  for (const t of rows) {
    const s = S.solveTheme(t.colors), sec = el('section');
    sec.append(el('h2', '', `${t.label}, ${t.name.split('/')[1]}`));
    const least = Math.min(s.ink.quiet.worst, s.ink.press.worst, s.ink.danger.worst, s.ink.success.worst, s.ink.onAct.worst);
    sec.append(el('p', '', `Reading ink at worst ${s.ink.read.worst.toFixed(2)}:1, every other ink ${least.toFixed(2)}:1. Ground ${s.bodies.ground}, desk ${s.bodies.desk}, card ${s.bodies.card}, float ${s.bodies.float}, act ${s.bodies.act}.`));
    const row = el('div', 'display:flex;flex-wrap:wrap;gap:12px');
    for (const [tier, name] of TIERS) {
      const cell = el('figure', 'margin:0'); cell.append(el('figcaption', '', tier === 3 && !ok ? `${name} (no WebGL here: T2 shown)` : name));
      for (const on of ['ground', 'desk']) {
        const box = el('div', `width:${W}px;height:${H}px;background:${s.bodies[on]}`);
        box.dataset.scene = `${t.name}|${tier}|${on}`;
        box.paint = () => { paint(box, s, tier === 3 && !ok ? 2 : tier, { title: words[0] }, { bare, on }); box.dataset.done = '1'; };
        cell.append(box); seen.observe(box);
      }
      row.append(cell);
    }
    sec.append(row); main.append(sec);
  }
}
