// Rothko field visual surface library (`rothko_field`) — pure ES modules.

export {
  toBytes,
  sha256Bytes,
  sha256Hex,
  bytesToHex,
  createPrng,
  digestWord,
  clamp,
  FIELD_SHAPES,
  ROTHKO_FIELD_DEFAULTS,
  rothkoFieldParams,
} from './digest.js';

export {
  clamp01,
  srgbToLinearChannel,
  linearToSrgbChannel,
  srgbToLinearRgb,
  linearRgbToSrgb,
  linearRgbToOklab,
  oklabToLinearRgb,
  oklchToOklab,
  oklabToOklch,
  isInSrgbGamut,
  rgb01ToHex,
  hexToRgb01,
  gamutMapOklch,
  oklchToColor,
  oklchToSrgb,
  toRgb01,
  relativeLuminance,
  contrastRatio,
  pickReadableInk,
  DEFAULT_INK_LIGHT,
  DEFAULT_INK_DARK,
  GAMUT_MODES,
  DEFAULT_GAMUT,
  ROTHKO_GAMUT_PRESETS,
  normalizeGamutSpec,
  sampleRothkoGamut,
} from './color.js';

export {
  FEATHER_FILTER_PREFIX,
  resolveFieldGeometry,
  evalRothkoFieldSDF,
  evalRothkoFieldAlpha,
  sampleRothkoFieldGrid,
  generateRothkoFieldPath,
  generateRothkoMaskSVG,
  quantizeFieldDimension,
  makeFieldCacheKey,
  createFieldCache,
} from './geometry.js';

export {
  ROTHKO_VERTEX_SHADER,
  ROTHKO_FRAGMENT_SHADER,
  ROTHKO_UNIFORM_NAMES,
  ROTHKO_ATTRIBUTE_NAMES,
  MEDIUM_IDS,
  createRothkoWebGLRenderer,
} from './webgl.js';
