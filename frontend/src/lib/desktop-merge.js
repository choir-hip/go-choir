// Pure three-way merge for legacy Web desktop conflict recovery.
// base = server state+revision last adopted by the UI, local = UI state at save
// time, remote = fresh GET after a 409. The merge applies ONLY the local intent
// diff (opened/closed/modified/focus) onto remote, preserving remote-added
// windows and never resurrecting locally cleared/closes base windows.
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

const WINDOW_FIELDS = [
  'appId', 'title', 'x', 'y', 'width', 'height', 'mode', 'zIndex', 'restoredGeometry', 'appContext',
];

function geometryValue(raw, fallback) {
  if (!raw || typeof raw !== 'object') return fallback;
  return {
    x: Number.isFinite(raw.x) ? raw.x : fallback.x,
    y: Number.isFinite(raw.y) ? raw.y : fallback.y,
    width: Number.isFinite(raw.width) ? raw.width : fallback.width,
    height: Number.isFinite(raw.height) ? raw.height : fallback.height,
  };
}

export function normalizeWindowForMerge(raw) {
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

function cloneWindow(window) {
  return {
    windowId: window.windowId,
    appId: window.appId,
    title: window.title,
    x: window.x,
    y: window.y,
    width: window.width,
    height: window.height,
    mode: window.mode,
    zIndex: window.zIndex,
    restoredGeometry: window.restoredGeometry ? { ...window.restoredGeometry } : null,
    appContext: cloneValue(window.appContext || {}),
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

function contextDiff(baseContext, localContext) {
  const base = obj(baseContext);
  const local = obj(localContext);
  const changed = new Map();
  const keys = new Set([...Object.keys(base), ...Object.keys(local)]);
  for (const key of keys) {
    const inBase = Object.prototype.hasOwnProperty.call(base, key);
    const inLocal = Object.prototype.hasOwnProperty.call(local, key);
    if (inBase !== inLocal || !inLocal || stableJson(base[key]) !== stableJson(local[key])) {
      changed.set(key, inLocal ? { present: true, value: cloneValue(local[key]) } : { present: false });
    }
  }
  return changed;
}

function windowDiff(baseWindow, localWindow) {
  const diff = { fields: {}, appContext: null };
  for (const field of WINDOW_FIELDS) {
    if (field === 'appContext') {
      const context = contextDiff(baseWindow.appContext, localWindow.appContext);
      if (context.size > 0) diff.appContext = context;
      continue;
    }
    if (stableJson(baseWindow[field]) !== stableJson(localWindow[field])) {
      diff.fields[field] = cloneValue(localWindow[field]);
    }
  }
  return diff;
}

function applyContextDiff(targetContext, changed) {
  const out = obj(targetContext);
  for (const [key, change] of changed) {
    if (change.present) out[key] = cloneValue(change.value);
    else delete out[key];
  }
  return out;
}

function hasDiff(diff) {
  return Object.keys(diff.fields).length > 0 || (diff.appContext && diff.appContext.size > 0);
}

function applyWindowDiff(target, diff) {
  for (const [field, value] of Object.entries(diff.fields)) target[field] = cloneValue(value);
  if (diff.appContext) target.appContext = applyContextDiff(target.appContext, diff.appContext);
}

function topVisibleWindowId(windows) {
  if (!windows || windows.length === 0) return '';
  const visible = windows.filter((window) => window.mode !== 'minimized' && window.mode !== 'hidden' && window.mode !== 'closed');
  const pool = visible.length > 0 ? visible : windows;
  return pool.reduce((best, window) => ((window.zIndex || 0) >= (best.zIndex || 0) ? window : best), pool[0]).windowId;
}

/**
 * Three-way merge: apply only the intent diff base -> local onto remote.
 * - Local closes a base window: removed from merged even if remote modified it.
 * - Local opens a window: added (or local fields applied if remote also has it).
 * - Local modifies window fields/appContext: changed fields/keys overlaid on remote.
 * - Remote-added windows (not in base) survive unless locally closed (they cannot be in base).
 * - Local focus change wins when it names a surviving window; otherwise top visible; unchanged local focus adopts remote focus.
 */
export function mergeDesktopConflict(baseInput, localInput, remoteInput) {
  const base = asMergeState(baseInput);
  const local = asMergeState(localInput);
  const remote = asMergeState(remoteInput);

  const baseById = new Map(base.windows.map((window) => [window.windowId, window]));
  const localById = new Map(local.windows.map((window) => [window.windowId, window]));
  const closed = new Set();
  for (const id of baseById.keys()) {
    if (!localById.has(id)) closed.add(id);
  }

  const merged = [];
  const mergedById = new Map();
  for (const remoteWindow of remote.windows) {
    if (closed.has(remoteWindow.windowId)) continue;
    const copy = cloneWindow(remoteWindow);
    merged.push(copy);
    mergedById.set(copy.windowId, copy);
  }

  // Local modifications of still-existing base windows.
  for (const [id, baseWindow] of baseById) {
    if (closed.has(id)) continue;
    const localWindow = localById.get(id);
    const target = mergedById.get(id);
    if (!localWindow || !target) continue;
    const diff = windowDiff(baseWindow, localWindow);
    if (hasDiff(diff)) applyWindowDiff(target, diff);
  }

  // Locally opened windows (not in base); apply local fields even if remote created the same id.
  for (const localWindow of local.windows) {
    if (baseById.has(localWindow.windowId)) continue;
    const existing = mergedById.get(localWindow.windowId);
    if (existing) {
      Object.assign(existing, cloneWindow(localWindow));
    } else {
      const copy = cloneWindow(localWindow);
      merged.push(copy);
      mergedById.set(copy.windowId, copy);
    }
  }

  const localFocusChanged = local.activeWindowId !== base.activeWindowId;
  let activeWindowId = '';
  if (localFocusChanged) {
    if (local.activeWindowId && mergedById.has(local.activeWindowId)) activeWindowId = local.activeWindowId;
    else activeWindowId = topVisibleWindowId(merged);
  } else if (remote.activeWindowId && mergedById.has(remote.activeWindowId)) {
    activeWindowId = remote.activeWindowId;
  } else {
    activeWindowId = topVisibleWindowId(merged);
  }

  return { windows: merged, activeWindowId };
}

export function saveStatesEqual(left, right) {
  return stableJson(fromServerState(left)) === stableJson(fromServerState(right));
}

/** Live merge helper: missing base falls back to an EMPTY base (never remote or local), so local-only windows are local intent and remote windows are preserved. */
export function mergeLiveDesktop(baseState, localState, remoteState) {
  const local = localState || { windows: [], active_window_id: '' };
  const base = baseState || { windows: [], active_window_id: '' };
  return mergeDesktopConflict(fromServerState(base), fromServerState(local), fromServerState(remoteState));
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
