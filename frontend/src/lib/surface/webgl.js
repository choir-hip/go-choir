// Reusable WebGL2 Rothko field surface: analytic multi-harmonic feathered SDF,
// 3-coat wet-on-wet OKLab pigment blending, world-space medium grain and optional
// image/video texture masking by the exact same field alpha.

import { sampleRothkoGamut, DEFAULT_GAMUT } from './color.js';
import { resolveFieldGeometry } from './geometry.js';

export const ROTHKO_VERTEX_SHADER = `#version 300 es
precision highp float;
in vec2 aPos;
out vec2 vUv;
void main() {
  vUv = aPos * 0.5 + 0.5;
  gl_Position = vec4(aPos, 0.0, 1.0);
}
`;

export const ROTHKO_FRAGMENT_SHADER = `#version 300 es
precision highp float;

in vec2 vUv;
out vec4 fragColor;

uniform vec2 uResolution;
uniform vec2 uInnerHalf;
uniform vec4 uCornerRadii;
uniform vec4 uHarmonics[4];
uniform vec4 uBleed;
uniform float uFeather;
uniform float uShape;
uniform vec3 uCoatLab[4];
uniform vec4 uCoatA;
uniform vec4 uCoatB;
uniform vec4 uCoatC;
uniform vec4 uBand;
uniform float uMedium;
uniform float uGrainStrength;
uniform vec2 uWorldOrigin;
uniform sampler2D uMediaTex;
uniform float uHasMedia;
uniform vec4 uMediaRect;

const float TAU = 6.28318530718;

float hash21(vec2 p) {
  p = fract(p * vec2(123.34, 456.21));
  p += dot(p, p + 45.32);
  return fract(p.x * p.y);
}

float valueNoise(vec2 p) {
  vec2 i = floor(p);
  vec2 f = fract(p);
  vec2 u = f * f * (3.0 - 2.0 * f);
  float a = hash21(i);
  float b = hash21(i + vec2(1.0, 0.0));
  float c = hash21(i + vec2(0.0, 1.0));
  float d = hash21(i + vec2(1.0, 1.0));
  return mix(mix(a, b, u.x), mix(c, d, u.x), u.y);
}

float fbm(vec2 p) {
  float sum = 0.0;
  float amp = 0.55;
  for (int i = 0; i < 4; i++) {
    sum += amp * valueNoise(p);
    p = p * 2.03 + vec2(17.1, 9.2);
    amp *= 0.5;
  }
  return sum;
}

float fieldDisplacement(vec2 uv) {
  float disp = 0.0;
  for (int i = 0; i < 4; i++) {
    vec4 h = uHarmonics[i];
    disp += h.x * sin(TAU * (h.y * uv.x + h.z * uv.y) + h.w);
  }
  return disp;
}

float fieldSDFOffset(vec2 px, vec2 shiftPx) {
  vec2 q = (px - shiftPx) - uResolution * 0.5;
  vec2 uv = q / uInnerHalf;
  float disp = fieldDisplacement(uv);
  if (uShape > 0.5) {
    float k = length(uv);
    return (k - 1.0) * min(uInnerHalf.x, uInnerHalf.y) - disp;
  }
  float r;
  if (q.x < 0.0) r = (q.y < 0.0) ? uCornerRadii.x : uCornerRadii.w;
  else r = (q.y < 0.0) ? uCornerRadii.y : uCornerRadii.z;
  vec2 b = uInnerHalf - vec2(r);
  vec2 d = abs(q) - b;
  return length(max(d, 0.0)) + min(max(d.x, d.y), 0.0) - r - disp;
}

float fieldSDF(vec2 px) {
  return fieldSDFOffset(px, vec2(0.0));
}

// Anisotropic wide-brush bristle drag along the nearest edge direction + micro hair skips.
float bristleEdgeNoise(vec2 px, vec2 uv, float seed) {
  // Top/bottom horizons carry long horizontal brush pulls; left/right stops carry brisk
  // horizontal-pull feathered ends mixed with vertical border strokes.
  float horizWeight = smoothstep(0.32, 0.68, abs(uv.y) / max(abs(uv.x) + abs(uv.y), 0.001));
  vec2 s = vec2(seed * 37.3, seed * 19.7);
  float hCoarse = valueNoise(vec2(px.x * 0.055, px.y * 0.58) + s);
  float hFine = valueNoise(vec2(px.x * 0.16, px.y * 1.45) + s * 1.7);
  float vCoarse = valueNoise(vec2(px.x * 0.48, px.y * 0.085) + s + 11.3);
  float vFine = valueNoise(vec2(px.x * 1.25, px.y * 0.26) + s * 1.3 + 23.1);
  float hDrag = (hCoarse * 0.62 + hFine * 0.38) - 0.5;
  float vDrag = (vCoarse * 0.62 + vFine * 0.38) - 0.5;
  return mix(vDrag, hDrag, horizWeight);
}

float coatAlpha(vec2 px, vec2 shiftPx, float featherScale, float bristleAmp, float tooth, float seed) {
  vec2 q = (px - shiftPx) - uResolution * 0.5;
  vec2 uv = q / uInnerHalf;
  float sdf = fieldSDFOffset(px, shiftPx);
  float bx = uv.x >= 0.0 ? uBleed.y : uBleed.x;
  float by = uv.y >= 0.0 ? uBleed.w : uBleed.z;
  float feather = uFeather * featherScale * max(0.28, 1.0 + 0.55 * bx * abs(uv.x) + 0.55 * by * abs(uv.y));
  float drag = bristleEdgeNoise(px, uv, seed) * feather * bristleAmp;
  // Dry-brush breakup on the raised canvas threads right inside the edge transition.
  float toothBreak = tooth * feather * 0.42;
  float dEff = sdf + drag + toothBreak;
  float t = clamp((dEff + feather) / (2.0 * feather), 0.0, 1.0);
  // Steeper core drop with a lingering misty veil (authentic scumbled glaze, not Gaussian blur).
  float base = 1.0 - t * t * (3.0 - 2.0 * t);
  float veil = pow(max(0.0, 1.0 - t), 2.15) * 0.38;
  return clamp(base * 0.78 + veil * 0.42, 0.0, 1.0);
}

float fieldAlpha(vec2 px) {
  vec2 q = px - uResolution * 0.5;
  vec2 uv = q / uInnerHalf;
  float sdf = fieldSDF(px);
  float bx = uv.x >= 0.0 ? uBleed.y : uBleed.x;
  float by = uv.y >= 0.0 ? uBleed.w : uBleed.z;
  float feather = uFeather * max(0.28, 1.0 + 0.55 * bx * abs(uv.x) + 0.55 * by * abs(uv.y));
  float t = clamp((sdf + feather) / (2.0 * feather), 0.0, 1.0);
  return 1.0 - t * t * (3.0 - 2.0 * t);
}

vec3 oklabToLinearRgb(vec3 lab) {
  float l_ = lab.x + 0.3963377774 * lab.y + 0.2158037573 * lab.z;
  float m_ = lab.x - 0.1055613458 * lab.y - 0.0638541728 * lab.z;
  float s_ = lab.x - 0.0894841775 * lab.y - 1.2914855480 * lab.z;
  float l = l_ * l_ * l_;
  float m = m_ * m_ * m_;
  float s = s_ * s_ * s_;
  return vec3(
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.7076147010 * s
  );
}

vec3 linearToSrgb(vec3 c) {
  c = clamp(c, 0.0, 1.0);
  vec3 lo = c * 12.92;
  vec3 hi = 1.055 * pow(c, vec3(1.0 / 2.4)) - 0.055;
  return mix(lo, hi, step(vec3(0.0031308), c));
}

float mediumGrain(vec2 wp) {
  if (uMedium < 0.5) return 0.0;
  if (uMedium < 1.5) {
    float w1 = sin(wp.y * 0.043 + sin(wp.x * 0.017) * 1.3);
    float w2 = sin(wp.x * 0.038 + sin(wp.y * 0.019) * 1.3);
    float weave = w1 * w2;
    float thread = sin(wp.x * 1.55 + wp.y * 0.12) * sin(wp.y * 1.35 + wp.x * 0.09);
    float fiber = (hash21(floor(wp * 0.5)) - 0.5) * 0.6;
    return weave * 0.55 + thread * 0.25 + fiber * 0.35;
  }
  if (uMedium < 2.5) {
    return (fbm(wp * 0.035) - 0.5) * 1.3 + (hash21(floor(wp * 0.35)) - 0.5) * 0.35;
  }
  if (uMedium < 3.5) {
    return sin(wp.x * 0.055 + sin(wp.y * 0.02) * 2.0) * 0.22 + (hash21(floor(wp * 0.22)) - 0.5) * 0.12;
  }
  return (hash21(floor(wp * 0.75)) - 0.5) * 0.65;
}

void main() {
  // Top-left-origin pixel coordinates matching the JS SDF geometry.
  vec2 px = vec2(vUv.x, 1.0 - vUv.y) * uResolution;
  vec2 worldPx = uWorldOrigin + px;
  float grain = mediumGrain(worldPx);
  float tooth = clamp(grain * 0.85, -1.0, 1.0);

  // Three slightly misregistered coats (undercoat, main body glaze, luminous outer veil)
  // so the undercoat peeks unevenly through wide dry-brushed Rothko edges.
  vec2 shiftScale = vec2(min(uResolution.x, 260.0), min(uResolution.y, 260.0)) * 0.045;
  vec2 shiftUnder = uCoatA.xy * shiftScale;
  vec2 shiftBody = uCoatB.xy * shiftScale * 0.65;
  vec2 shiftHalo = uCoatC.xy * shiftScale * 0.9;

  float aUnder = coatAlpha(px, shiftUnder, 1.18, 0.95, tooth, uCoatA.w + 0.13);
  float aBody  = coatAlpha(px, shiftBody,  0.86, 1.18, tooth * 1.15, uCoatB.w + 0.41);
  float aHalo  = coatAlpha(px, shiftHalo,  1.32, 1.05, tooth * 0.85, uCoatC.w + 0.77);

  float alpha = max(aUnder * 0.92, max(aBody, aHalo * 0.55));
  if (alpha <= 0.002) {
    fragColor = vec4(0.0, 0.0, 0.0, 0.0);
    return;
  }

  // Wide flat-brush horizontal scumble strokes inside the pigment body (anisotropic, not cloudy).
  vec2 aspectP = px / max(uResolution.y, 1.0);
  vec2 brushP = vec2(aspectP.x * 1.35, aspectP.y * 7.2);
  float nUnder = fbm(brushP * 0.75 + vec2(uCoatA.z, uCoatA.w) * 5.0);
  float nBody = fbm(brushP * 1.25 + vec2(uCoatB.z, uCoatB.w) * 5.0 + 13.0);
  float nHalo = fbm(vec2(aspectP.x * 2.2, aspectP.y * 5.4) + vec2(uCoatC.z, uCoatC.w) * 5.0 + 37.0);

  vec3 lab = uCoatLab[0];
  float underW = smoothstep(0.28, 0.78, nUnder + 0.22 * uCoatA.x * sin(aspectP.y * 2.4 + uCoatA.w * TAU));
  float bodyW = clamp((0.32 + 0.56 * nBody) * smoothstep(0.05, 0.78, aBody), 0.0, 1.0);
  lab = mix(lab, uCoatLab[1], bodyW * (0.76 + 0.24 * underW));

  float bandLine = (px.y / max(uResolution.y, 1.0) - uBand.x) + uBand.z * (px.x / max(uResolution.x, 1.0) - 0.5);
  float bandMask = 1.0 - smoothstep(uBand.y * 0.32, uBand.y, abs(bandLine));
  bandMask *= smoothstep(0.14, 0.55, nHalo) * uBand.w * smoothstep(0.1, 0.7, aBody);
  lab = mix(lab, uCoatLab[3], clamp(bandMask, 0.0, 1.0));

  // Luminous scumbled edge halo where outer veil/undercoat extends past the body coat.
  float edgeGlow = clamp(max(aHalo - aBody * 0.82, 0.0) * 1.65 + 2.8 * aBody * (1.0 - aBody), 0.0, 1.0);
  float haloW = clamp(edgeGlow * (0.45 + 0.55 * nHalo), 0.0, 1.0);
  lab = mix(lab, uCoatLab[2], haloW * 0.72);

  vec3 lin = oklabToLinearRgb(lab);
  vec3 srgb = linearToSrgb(lin);

  // World-space canvas weave modulates both interior pigment depth and thin edge glaze.
  float edgeToothBoost = 1.0 + 0.65 * (1.0 - smoothstep(0.25, 0.92, aBody));
  srgb = clamp(srgb * (1.0 + grain * uGrainStrength * edgeToothBoost), 0.0, 1.0);

  vec3 outRgb = srgb;
  if (uHasMedia > 0.5) {
    vec2 mediaUv = (vec2(vUv.x, 1.0 - vUv.y) - uMediaRect.xy) / max(uMediaRect.zw, vec2(0.0001));
    vec3 media = texture(uMediaTex, mediaUv).rgb;
    vec3 tinted = media * (0.76 + 0.24 * srgb);
    outRgb = mix(tinted, media, 0.62);
  }

  fragColor = vec4(clamp(outRgb, 0.0, 1.0), alpha);
}
`;

export const ROTHKO_UNIFORM_NAMES = Object.freeze([
  'uResolution',
  'uInnerHalf',
  'uCornerRadii',
  'uHarmonics',
  'uBleed',
  'uFeather',
  'uShape',
  'uCoatLab',
  'uCoatA',
  'uCoatB',
  'uCoatC',
  'uBand',
  'uMedium',
  'uGrainStrength',
  'uWorldOrigin',
  'uMediaTex',
  'uHasMedia',
  'uMediaRect',
]);

export const ROTHKO_ATTRIBUTE_NAMES = Object.freeze(['aPos']);

export const MEDIUM_IDS = Object.freeze({
  none: 0,
  linen: 1,
  rag_paper: 2,
  porcelain: 3,
  eink: 4,
});

function now() {
  return typeof performance !== 'undefined' && typeof performance.now === 'function'
    ? performance.now()
    : Date.now();
}

function compileShader(gl, type, source) {
  const shader = gl.createShader(type);
  if (!shader) throw new Error('rothko webgl: createShader failed');
  gl.shaderSource(shader, source);
  gl.compileShader(shader);
  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
    const log = gl.getShaderInfoLog(shader) || 'unknown shader compile error';
    gl.deleteShader(shader);
    throw new Error(`rothko webgl: shader compile failed: ${log}`);
  }
  return shader;
}

function createProgram(gl) {
  const vs = compileShader(gl, gl.VERTEX_SHADER, ROTHKO_VERTEX_SHADER);
  const fs = compileShader(gl, gl.FRAGMENT_SHADER, ROTHKO_FRAGMENT_SHADER);
  const program = gl.createProgram();
  if (!program) throw new Error('rothko webgl: createProgram failed');
  gl.attachShader(program, vs);
  gl.attachShader(program, fs);
  gl.linkProgram(program);
  gl.deleteShader(vs);
  gl.deleteShader(fs);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
    const log = gl.getProgramInfoLog(program) || 'unknown link error';
    gl.deleteProgram(program);
    throw new Error(`rothko webgl: program link failed: ${log}`);
  }
  return program;
}

function uniformLocations(gl, program) {
  const names = {
    uResolution: 'uResolution',
    uInnerHalf: 'uInnerHalf',
    uCornerRadii: 'uCornerRadii',
    uHarmonics: 'uHarmonics[0]',
    uBleed: 'uBleed',
    uFeather: 'uFeather',
    uShape: 'uShape',
    uCoatLab: 'uCoatLab[0]',
    uCoatA: 'uCoatA',
    uCoatB: 'uCoatB',
    uCoatC: 'uCoatC',
    uBand: 'uBand',
    uMedium: 'uMedium',
    uGrainStrength: 'uGrainStrength',
    uWorldOrigin: 'uWorldOrigin',
    uMediaTex: 'uMediaTex',
    uHasMedia: 'uHasMedia',
    uMediaRect: 'uMediaRect',
  };
  const out = {};
  for (const [key, name] of Object.entries(names)) out[key] = gl.getUniformLocation(program, name);
  return out;
}

/**
 * Create a reusable single-context WebGL2 Rothko field renderer. It never runs a
 * requestAnimationFrame loop: each render() call draws one field on demand.
 * Returns null when WebGL2 is unavailable.
 */
export function createRothkoWebGLRenderer(canvas, options = {}) {
  if (!canvas || typeof canvas.getContext !== 'function') {
    throw new TypeError('rothko webgl: a canvas element is required');
  }
  const contextAttrs = {
    alpha: true,
    premultipliedAlpha: false,
    antialias: false,
    depth: false,
    stencil: false,
    preserveDrawingBuffer: options.preserveDrawingBuffer !== false,
    powerPreference: options.powerPreference || 'default',
  };
  const gl = canvas.getContext('webgl2', contextAttrs);
  if (!gl) return null;

  const maxDpr = Math.max(0.5, Number.isFinite(options.maxDpr) ? options.maxDpr : 2);
  const state = {
    lost: false,
    program: null,
    vao: null,
    vbo: null,
    loc: null,
    mediaTexture: null,
    lastMediaSource: null,
    compileMs: 0,
    drawCalls: 0,
    lastDrawMs: 0,
    totalDrawMs: 0,
  };

  function initGL() {
    const t0 = now();
    const program = createProgram(gl);
    const vao = gl.createVertexArray();
    const vbo = gl.createBuffer();
    gl.bindVertexArray(vao);
    gl.bindBuffer(gl.ARRAY_BUFFER, vbo);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 1, -1, -1, 1, 1, 1]), gl.STATIC_DRAW);
    const attrib = gl.getAttribLocation(program, 'aPos');
    gl.enableVertexAttribArray(attrib);
    gl.vertexAttribPointer(attrib, 2, gl.FLOAT, false, 0, 0);
    gl.bindVertexArray(null);
    state.program = program;
    state.vao = vao;
    state.vbo = vbo;
    state.loc = uniformLocations(gl, program);
    state.compileMs = now() - t0;
    state.mediaTexture = null;
    state.lastMediaSource = null;
    gl.disable(gl.DEPTH_TEST);
    gl.disable(gl.BLEND);
    gl.disable(gl.CULL_FACE);
  }

  initGL();

  const handleLost = (event) => {
    state.lost = true;
    if (event && typeof event.preventDefault === 'function') event.preventDefault();
  };
  const handleRestored = () => {
    state.lost = false;
    try {
      initGL();
    } catch (err) {
      state.lost = true;
      if (typeof options.onError === 'function') options.onError(err);
    }
  };
  canvas.addEventListener('webglcontextlost', handleLost, false);
  canvas.addEventListener('webglcontextrestored', handleRestored, false);

  function uploadMedia(source) {
    if (!source) return;
    if (state.mediaTexture && state.lastMediaSource === source) return;
    if (!state.mediaTexture) {
      state.mediaTexture = gl.createTexture();
      gl.bindTexture(gl.TEXTURE_2D, state.mediaTexture);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
      gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    } else {
      gl.bindTexture(gl.TEXTURE_2D, state.mediaTexture);
    }
    gl.pixelStorei(gl.UNPACK_FLIP_Y_WEBGL, false);
    gl.pixelStorei(gl.UNPACK_PREMULTIPLY_ALPHA_WEBGL, false);
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, source);
    state.lastMediaSource = source;
  }

  /**
   * Render one Rothko field into the canvas on demand.
   * Options: width, height, dpr, worldOrigin [x,y], medium, grainStrength,
   *          media (TexImageSource), mediaRect [x,y,w,h].
   */
  function render(fieldSpec, gamut, renderOptions = {}) {
    if (state.lost || !gl || gl.isContextLost()) return null;
    const g = resolveFieldGeometry(fieldSpec);
    const colors = gamut && gamut.undercoat ? gamut : sampleRothkoGamut(g.digest || '', DEFAULT_GAMUT);

    const width = Number.isFinite(renderOptions.width) && renderOptions.width > 0 ? renderOptions.width : g.width;
    const height = Number.isFinite(renderOptions.height) && renderOptions.height > 0 ? renderOptions.height : g.height;
    const requestedDpr = Number.isFinite(renderOptions.dpr)
      ? renderOptions.dpr
      : (typeof globalThis !== 'undefined' && globalThis.devicePixelRatio) || 1;
    const dpr = Math.min(maxDpr, Math.max(0.5, requestedDpr));
    const pixelWidth = Math.max(1, Math.round(width * dpr));
    const pixelHeight = Math.max(1, Math.round(height * dpr));
    if (canvas.width !== pixelWidth) canvas.width = pixelWidth;
    if (canvas.height !== pixelHeight) canvas.height = pixelHeight;

    const t0 = now();
    gl.viewport(0, 0, pixelWidth, pixelHeight);
    gl.clearColor(0, 0, 0, 0);
    gl.clear(gl.COLOR_BUFFER_BIT);
    gl.useProgram(state.program);
    gl.bindVertexArray(state.vao);

    const loc = state.loc;
    gl.uniform2f(loc.uResolution, width, height);
    gl.uniform2f(loc.uInnerHalf, g.innerHalfW, g.innerHalfH);
    gl.uniform4f(loc.uCornerRadii, g.cornerRadiiPx[0], g.cornerRadiiPx[1], g.cornerRadiiPx[2], g.cornerRadiiPx[3]);

    const harm = new Float32Array(16);
    for (let i = 0; i < 4; i += 1) {
      const h = g.harmonics[i];
      if (!h) continue;
      harm[i * 4] = h.amp;
      harm[i * 4 + 1] = h.fx;
      harm[i * 4 + 2] = h.fy;
      harm[i * 4 + 3] = h.phase;
    }
    gl.uniform4fv(loc.uHarmonics, harm);

    const bleed = g.bleed || {};
    gl.uniform4f(loc.uBleed, bleed.left || 0, bleed.right || 0, bleed.top || 0, bleed.bottom || 0);
    gl.uniform1f(loc.uFeather, g.featherPx);
    gl.uniform1f(loc.uShape, g.shape === 'seal' ? 1 : 0);

    const coatLab = new Float32Array(12);
    const coatOrder = [colors.undercoat, colors.body, colors.halo, colors.band];
    for (let i = 0; i < 4; i += 1) {
      const lab = coatOrder[i].oklab || { l: 0.5, a: 0, b: 0 };
      coatLab[i * 3] = lab.l;
      coatLab[i * 3 + 1] = lab.a;
      coatLab[i * 3 + 2] = lab.b;
    }
    gl.uniform3fv(loc.uCoatLab, coatLab);

    const offsets = Array.isArray(g.coatOffsets) ? g.coatOffsets : [];
    const setOffset = (uniformLoc, index) => {
      const o = offsets[index];
      if (o) gl.uniform4f(uniformLoc, o.dx || 0, o.dy || 0, o.twist || 0, o.seed || 0);
      else gl.uniform4f(uniformLoc, 0, 0, 0, 0);
    };
    setOffset(loc.uCoatA, 0);
    setOffset(loc.uCoatB, 1);
    setOffset(loc.uCoatC, 2);

    const band = g.band || { center: 0.5, height: 0.1, tilt: 0, strength: 0 };
    gl.uniform4f(loc.uBand, band.center, band.height, band.tilt, band.strength);

    const mediumName = renderOptions.medium ?? colors.substrate ?? 'linen';
    const mediumId = typeof mediumName === 'number'
      ? mediumName
      : (MEDIUM_IDS[mediumName] ?? MEDIUM_IDS.linen);
    gl.uniform1f(loc.uMedium, mediumId);
    const grainDefault = mediumId === MEDIUM_IDS.eink ? 0.06 : mediumId === 0 ? 0 : 0.085;
    gl.uniform1f(loc.uGrainStrength, Number.isFinite(renderOptions.grainStrength) ? renderOptions.grainStrength : grainDefault);

    const origin = renderOptions.worldOrigin;
    const ox = Array.isArray(origin) ? origin[0] : origin && Number.isFinite(origin.x) ? origin.x : 0;
    const oy = Array.isArray(origin) ? origin[1] : origin && Number.isFinite(origin.y) ? origin.y : 0;
    gl.uniform2f(loc.uWorldOrigin, ox || 0, oy || 0);

    const media = renderOptions.media || null;
    if (media) {
      uploadMedia(media);
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, state.mediaTexture);
      gl.uniform1i(loc.uMediaTex, 0);
      gl.uniform1f(loc.uHasMedia, 1);
      const rect = Array.isArray(renderOptions.mediaRect) ? renderOptions.mediaRect : [0, 0, 1, 1];
      gl.uniform4f(loc.uMediaRect, rect[0] ?? 0, rect[1] ?? 0, rect[2] ?? 1, rect[3] ?? 1);
    } else {
      gl.uniform1i(loc.uMediaTex, 0);
      gl.uniform1f(loc.uHasMedia, 0);
      gl.uniform4f(loc.uMediaRect, 0, 0, 1, 1);
    }

    gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
    gl.bindVertexArray(null);

    const drawMs = now() - t0;
    state.drawCalls += 1;
    state.lastDrawMs = drawMs;
    state.totalDrawMs += drawMs;

    return {
      width,
      height,
      dpr,
      pixelWidth,
      pixelHeight,
      drawMs,
      drawCalls: state.drawCalls,
    };
  }

  function dispose() {
    canvas.removeEventListener('webglcontextlost', handleLost, false);
    canvas.removeEventListener('webglcontextrestored', handleRestored, false);
    if (gl && !gl.isContextLost()) {
      if (state.mediaTexture) gl.deleteTexture(state.mediaTexture);
      if (state.vbo) gl.deleteBuffer(state.vbo);
      if (state.vao) gl.deleteVertexArray(state.vao);
      if (state.program) gl.deleteProgram(state.program);
    }
    state.mediaTexture = null;
    state.vbo = null;
    state.vao = null;
    state.program = null;
  }

  return {
    canvas,
    gl,
    maxDpr,
    render,
    dispose,
    isContextLost: () => state.lost || !gl || gl.isContextLost(),
    get stats() {
      return {
        compileMs: state.compileMs,
        drawCalls: state.drawCalls,
        lastDrawMs: state.lastDrawMs,
        totalDrawMs: state.totalDrawMs,
        contextLost: state.lost,
      };
    },
  };
}
