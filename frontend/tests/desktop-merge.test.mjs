import assert from 'node:assert/strict';
import test from 'node:test';
import {
  mergeDesktopConflict,
  fromServerState,
  toServerState,
  saveStatesEqual,
  mergedWindowsToUi,
} from '../src/lib/desktop-merge.js';
import {
  DESKTOP_PENDING_KEY,
  readPendingDesktopSave,
  writePendingDesktopSave,
  clearPendingDesktopSave,
  makePendingDesktopSave,
} from '../src/lib/desktop-pending.js';

function win(id, extra = {}) {
  return {
    window_id: id,
    app_id: extra.app_id || 'texture',
    title: extra.title || id,
    geometry: extra.geometry || { x: 10, y: 20, width: 500, height: 400 },
    mode: extra.mode || 'normal',
    z_index: extra.z_index || 1,
    app_context: extra.app_context || {},
  };
}

function state(windows, active) {
  return { windows, active_window_id: active ?? (windows[0]?.window_id || '') };
}

function fakeStorage() {
  const map = new Map();
  return {
    map,
    getItem(key) { return map.has(key) ? map.get(key) : null; },
    setItem(key, value) { map.set(key, String(value)); },
    removeItem(key) { map.delete(key); },
  };
}

test('three-way conflict merge preserves locally opened and remote-added windows', () => {
  const base = state([win('a')], 'a');
  const local = state([win('a'), win('new')], 'new');
  const remote = state([win('a'), win('remote')], 'remote');
  const merged = mergeDesktopConflict(fromServerState(base), fromServerState(local), fromServerState(remote));
  assert.deepEqual(merged.windows.map((w) => w.windowId).sort(), ['a', 'new', 'remote']);
  assert.equal(merged.activeWindowId, 'new');
});

test('three-way conflict merge closes base windows locally closed without touching remote-added', () => {
  const base = state([win('a'), win('b')], 'a');
  const local = state([win('b')], 'b');
  const remote = state([win('a'), win('b'), win('remote')], 'remote');
  const merged = mergeDesktopConflict(fromServerState(base), fromServerState(local), fromServerState(remote));
  assert.deepEqual(merged.windows.map((w) => w.windowId).sort(), ['b', 'remote']);
  assert.equal(merged.activeWindowId, 'b');
});

test('clear recovery closes old base windows but preserves remote-added windows and does not resurrect cleared ones', () => {
  const base = state([win('a'), win('b')], 'a');
  const local = state([], '');
  const remote = state([win('a'), win('b'), win('remote')], 'remote');
  const merged = mergeDesktopConflict(fromServerState(base), fromServerState(local), fromServerState(remote));
  assert.deepEqual(merged.windows.map((w) => w.windowId), ['remote']);
  assert.equal(merged.activeWindowId, 'remote');
});

test('three-way conflict merge overlays modified fields and appContext keys on remote modifications', () => {
  const base = state([win('a', { geometry: { x: 10, y: 20, width: 500, height: 400 }, app_context: { a: 1 } })], 'a');
  const local = state([win('a', { geometry: { x: 50, y: 20, width: 500, height: 400 }, app_context: { a: 2, b: 3 } })], 'a');
  const remote = state([
    win('a', { geometry: { x: 10, y: 20, width: 500, height: 400 }, app_context: { a: 1, c: 4 } }),
    win('remote', { geometry: { x: 80, y: 90, width: 300, height: 200 }, z_index: 5 }),
  ], 'a');
  const merged = mergeDesktopConflict(fromServerState(base), fromServerState(local), fromServerState(remote));
  const a = merged.windows.find((w) => w.windowId === 'a');
  assert.equal(a.x, 50);
  assert.equal(a.y, 20);
  assert.deepEqual(a.appContext, { a: 2, b: 3, c: 4 });
  assert.ok(merged.windows.find((w) => w.windowId === 'remote'));
});

test('focus intent survives conflict and falls back to visible top when the focused window was closed', () => {
  const base = state([win('a', { z_index: 1 }), win('b', { z_index: 2 })], 'a');
  const local = state([win('a', { z_index: 1 }), win('b', { z_index: 2 })], 'b');
  const remote = state([win('a', { z_index: 1 }), win('b', { z_index: 2 }), win('r', { z_index: 9 })], 'a');
  const focused = mergeDesktopConflict(fromServerState(base), fromServerState(local), fromServerState(remote));
  assert.equal(focused.activeWindowId, 'b');
  const closing = state([win('b', { z_index: 2 })], '');
  const closedBase = state([win('a', { z_index: 1 }), win('b', { z_index: 2 })], 'a');
  const closedRemote = state([win('a', { z_index: 1 }), win('b', { z_index: 2 }), win('r', { z_index: 9 })], 'a');
  const afterClose = mergeDesktopConflict(fromServerState(closedBase), fromServerState(closing), fromServerState(closedRemote));
  assert.deepEqual(afterClose.windows.map((w) => w.windowId).sort(), ['b', 'r']);
  assert.ok(afterClose.activeWindowId === 'b' || afterClose.activeWindowId === 'r');
});

test('server-state conversion round-trips and merged UI conversion keeps UI fields', () => {
  const merged = mergeDesktopConflict(
    fromServerState(state([win('a')], 'a')),
    fromServerState(state([win('a', { title: 'Local title' })], 'a')),
    fromServerState(state([win('a'), win('b')], 'a')),
  );
  const server = toServerState(merged, { owner_id: 'u', desktop_id: 'primary' });
  assert.equal(server.windows[0].window_id, 'a');
  assert.equal(server.windows[0].title, 'Local title');
  assert.equal(server.active_window_id, 'a');
  const ui = mergedWindowsToUi(merged, [{ windowId: 'a', restoreSuspended: true }], () => 'icon');
  assert.equal(ui.windows.find((w) => w.windowId === 'a').restoreSuspended, true);
  assert.equal(ui.windows.find((w) => w.windowId === 'a').icon, 'icon');
  assert.equal(saveStatesEqual(state([win('a')], 'a'), state([win('a')], 'a')), true);
  assert.equal(saveStatesEqual(state([win('a')], 'a'), state([win('a')], 'b')), false);
});

test('pending desktop save snapshot writes, reads, supports next-load merge, and clears only on accepted match', () => {
  const storage = fakeStorage();
  const base = { revision: 'sha256:' + '1'.repeat(64), state: state([win('a')], 'a') };
  const local = state([win('a'), win('new')], 'new');
  const pending = makePendingDesktopSave(base, local, 1234);
  assert.equal(writePendingDesktopSave(storage, DESKTOP_PENDING_KEY, pending), true);
  const read = readPendingDesktopSave(storage, DESKTOP_PENDING_KEY);
  assert.deepEqual(read, pending);
  const remote = state([win('a'), win('remote')], 'remote');
  const merged = mergeDesktopConflict(fromServerState(read.base.state), fromServerState(read.local), fromServerState(remote));
  assert.deepEqual(merged.windows.map((w) => w.windowId).sort(), ['a', 'new', 'remote']);
  assert.equal(saveStatesEqual(toServerState(merged), read.local), false);
  assert.equal(clearPendingDesktopSave(storage, DESKTOP_PENDING_KEY), true);
  assert.equal(readPendingDesktopSave(storage, DESKTOP_PENDING_KEY), null);
  assert.equal(writePendingDesktopSave(storage, DESKTOP_PENDING_KEY, { base: { revision: 1 }, local: null }), false);
  // A newer local edit must keep the pending snapshot until an accepted save matches it.
  const nextLocal = state([win('a'), win('newer')], 'newer');
  const pending2 = makePendingDesktopSave(base, nextLocal, 2000);
  writePendingDesktopSave(storage, DESKTOP_PENDING_KEY, pending2);
  const stored = readPendingDesktopSave(storage, DESKTOP_PENDING_KEY);
  assert.equal(saveStatesEqual(stored.local, local), false);
  assert.equal(saveStatesEqual(stored.local, nextLocal), true);
});
