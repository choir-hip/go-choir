// Pure server/UI layout conversion helpers for the legacy Web desktop.
// Option 1: server-authoritative layout only; no three-way merge engine here.
// Runs under Node tests and the browser (no DOM or fetch here).

function cloneValue(value) {
  if (value === null || typeof value !== 'object') return value;
  if (Array.isArray(value)) return value.map(cloneValue);
  const out = {};
  for (const key of Object.keys(value)) out[key] = cloneValue(value[key]);
  return out;
}

function obj(value) {
  return value && typeof value === 'object' && !Array.isArray(value) ? cloneValue(value) : {};
}

function stableJson(value) {
  if (value === null || typeof value !== 'object') return JSON.stringify(value);
  if (Array.isArray(value)) return '[' + value.map(stableJson).join(',') + ']';
  const keys = Object.keys(value).filter((key) => value[key] !== undefined).sort();
  return '{' + keys.map((key) => JSON.stringify(key) + ':' + stableJson(value[key])).join(',') + '}';
}

function geometryValue(raw, fallback) {
  if (!raw || typeof raw !== 'object') return fallback;
  return {
    x: Number.isFinite(raw.x) ? raw.x : fallback.x,
    y: Number.isFinite(raw.y) ? raw.y : fallback.y,
    width: Number.isFinite(raw.width) ? raw.width : fallback.width,
    height: Number.isFinite(raw.height) ? raw.height : fallback.height,
  };
}

function normalizeWindowForMerge(raw) {
  if (!raw || typeof raw !== 'object') return null;
  if (Object.prototype.hasOwnProperty.call(raw, 'window_id') || raw.geometry) {
    const geom = raw.geometry && typeof raw.geometry === 'object' ? raw.geometry : {};
    const windowId = typeof raw.window_id === 'string' ? raw.window_id : '';
    if (windowId === '') return null;
    const restored = raw.restored_geometry && typeof raw.restored_geometry === 'object'
      ? geometryValue(raw.restored_geometry, { x: 0, y: 0, width: 0, height: 0 })
      : null;
    return {
      windowId,
      appId: typeof raw.app_id === 'string' ? raw.app_id : '',
      title: typeof raw.title === 'string' ? raw.title : '',
      x: Number.isFinite(geom.x) ? geom.x : 100,
      y: Number.isFinite(geom.y) ? geom.y : 100,
      width: Number.isFinite(geom.width) ? geom.width : 600,
      height: Number.isFinite(geom.height) ? geom.height : 400,
      mode: typeof raw.mode === 'string' ? raw.mode : 'normal',
      zIndex: Number.isFinite(raw.z_index) ? raw.z_index : 1,
      restoredGeometry: restored,
      appContext: obj(raw.app_context),
    };
  }
  const windowId = typeof raw.windowId === 'string' ? raw.windowId : '';
  if (windowId === '') return null;
  const restoredRaw = raw.restoredGeometry && typeof raw.restoredGeometry === 'object'
    ? raw.restoredGeometry
    : null;
  return {
    windowId,
    appId: typeof raw.appId === 'string' ? raw.appId : '',
    title: typeof raw.title === 'string' ? raw.title : '',
    x: Number.isFinite(raw.x) ? raw.x : 100,
    y: Number.isFinite(raw.y) ? raw.y : 100,
    width: Number.isFinite(raw.width) ? raw.width : 600,
    height: Number.isFinite(raw.height) ? raw.height : 400,
    mode: typeof raw.mode === 'string' ? raw.mode : 'normal',
    zIndex: Number.isFinite(raw.zIndex) ? raw.zIndex : 1,
    restoredGeometry: restoredRaw ? geometryValue(restoredRaw, { x: 0, y: 0, width: 0, height: 0 }) : null,
    appContext: obj(raw.appContext),
  };
}

export function fromServerState(state) {
  const rawWindows = state && Array.isArray(state.windows) ? state.windows : [];
  const windows = [];
  const seen = new Set();
  for (const raw of rawWindows) {
    const window = normalizeWindowForMerge(raw);
    if (!window || seen.has(window.windowId)) continue;
    seen.add(window.windowId);
    windows.push(window);
  }
  const active = state && typeof state.active_window_id === 'string' ? state.active_window_id
    : state && typeof state.activeWindowId === 'string' ? state.activeWindowId : '';
  return { windows, activeWindowId: active };
}

export function toServerState(merged, extra = {}) {
  return {
    ...extra,
    windows: (merged?.windows || []).map((window) => ({
      window_id: window.windowId,
      app_id: window.appId,
      title: window.title,
      geometry: { x: window.x, y: window.y, width: window.width, height: window.height },
      restored_geometry: window.restoredGeometry ? { ...window.restoredGeometry } : null,
      mode: window.mode,
      z_index: window.zIndex,
      app_context: cloneValue(window.appContext || {}),
    })),
    active_window_id: merged?.activeWindowId || '',
  };
}

function asMergeState(value) {
  if (!value || typeof value !== 'object') return { windows: [], activeWindowId: '' };
  if (Array.isArray(value.windows) && value.windows.some((w) => w && (Object.prototype.hasOwnProperty.call(w, 'window_id') || w.geometry))) {
    return fromServerState(value);
  }
  if (typeof value.active_window_id === 'string' && value.activeWindowId === undefined) {
    return fromServerState(value);
  }
  const windows = [];
  const seen = new Set();
  for (const raw of Array.isArray(value.windows) ? value.windows : []) {
    const window = normalizeWindowForMerge(raw);
    if (!window || seen.has(window.windowId)) continue;
    seen.add(window.windowId);
    windows.push(window);
  }
  const activeWindowId = typeof value.activeWindowId === 'string'
    ? value.activeWindowId
    : typeof value.active_window_id === 'string' ? value.active_window_id : '';
  return { windows, activeWindowId };
}

export function saveStatesEqual(left, right) {
  return stableJson(fromServerState(left)) === stableJson(fromServerState(right));
}

/** Window/icon layout equality ignoring active focus; used to ignore focus-only changes during failed boot. */
export function sameWindowLayout(left, right) {
  const layout = (value) => stableJson({
    windows: fromServerState(value).windows,
    icon_positions: (value && value.icon_positions) || {},
  });
  return layout(left) === layout(right);
}

export function mergedWindowsToUi(merged, previousUiWindows = [], getIcon = () => undefined) {
  const previous = new Map((previousUiWindows || []).map((win) => [win.windowId, win]));
  const mergeState = asMergeState(merged);
  return {
    windows: mergeState.windows.map((window) => {
      const prior = previous.get(window.windowId);
      return {
        ...(prior || {}),
        windowId: window.windowId,
        appId: window.appId,
        title: window.title,
        icon: getIcon(window.appId),
        x: window.x,
        y: window.y,
        width: window.width,
        height: window.height,
        mode: window.mode,
        zIndex: window.zIndex,
        restoredGeometry: window.restoredGeometry ? { ...window.restoredGeometry } : null,
        appContext: cloneValue(window.appContext || {}),
      };
    }),
    activeWindowId: mergeState.activeWindowId,
  };
}
