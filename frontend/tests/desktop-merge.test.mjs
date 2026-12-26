import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import {
  mergeDesktopConflict,
  fromServerState,
  toServerState,
  saveStatesEqual,
  mergedWindowsToUi,
} from '../src/lib/desktop-merge.js';
import {
  DESKTOP_PENDING_KEY,
  acceptedDriverSaveRevision,
  acceptedSaveAdoption,
  canRecoverPendingDesktopSave,
  clearConsumedPendingDesktopSaves,
  clearPendingDesktopSavesForScope,
  isValidPendingDesktopSave,
  listPendingDesktopSaves,
  makePendingDesktopSave,
  mergePendingDesktopSavesOntoRemote,
  pendingEntryKey,
  pendingRecoveryDiffersFromRemote,
  pendingScopePrefix,
  readPendingDesktopSave,
  shouldRetryPendingOnVisible,
  shouldWritePendingDesktopSave,
  writePendingDesktopSave,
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
    get length() { return map.size; },
    key(i) { return [...map.keys()][i] ?? null; },
    getItem(key) { return map.has(key) ? map.get(key) : null; },
    setItem(key, value) { map.set(key, String(value)); },
    removeItem(key) { map.delete(key); },
  };
}

function pending(owner, desktop, pageId, baseRevision, baseState, localState, at) {
  const p = makePendingDesktopSave({
    ownerId: owner,
    desktopId: desktop,
    pageId,
    base: { revision: baseRevision, state: baseState },
    local: localState,
    at,
  });
  assert.ok(p, 'valid pending snapshot');
  return p;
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

test('appContext and object key order does not create a false local diff', () => {
  const base = state([win('a', { app_context: { a: 1, b: 2 } })], 'a');
  const local = state([win('a', { app_context: { b: 2, a: 1 } })], 'a');
  const remote = state([win('a', { app_context: { a: 9, b: 2 } })], 'a');
  const merged = mergeDesktopConflict(fromServerState(base), fromServerState(local), fromServerState(remote));
  assert.deepEqual(merged.windows[0].appContext, { a: 9, b: 2 });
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
  const afterClose = mergeDesktopConflict(fromServerState(closedBase), fromServerState(closedLocal(closing)), fromServerState(closedRemote));
  assert.deepEqual(afterClose.windows.map((w) => w.windowId).sort(), ['b', 'r']);
  assert.ok(afterClose.activeWindowId === 'b' || afterClose.activeWindowId === 'r');
});

function closedLocal(input) { return input; }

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

test('pending write guards reject signed-out, preview, no-op, recovery, unbound and mismatched-owner states', () => {
  const base = { revision: 'sha256:' + '1'.repeat(64), state: state([win('a')], 'a') };
  const local = state([win('a'), win('new')], 'new');
  const ok = {
    authenticated: true,
    stateLoaded: true,
    boundOwnerId: 'user-a',
    currentUserId: 'user-a',
    base,
    local,
    restoreRecovery: null,
    restoreRecoverySaving: false,
  };
  assert.equal(shouldWritePendingDesktopSave(ok), true);
  assert.equal(shouldWritePendingDesktopSave({ ...ok, authenticated: false }), false);
  assert.equal(shouldWritePendingDesktopSave({ ...ok, stateLoaded: false }), false);
  assert.equal(shouldWritePendingDesktopSave({ ...ok, boundOwnerId: '' }), false);
  assert.equal(shouldWritePendingDesktopSave({ ...ok, currentUserId: 'user-b' }), false);
  assert.equal(shouldWritePendingDesktopSave({ ...ok, local: base.state }), false);
  assert.equal(shouldWritePendingDesktopSave({ ...ok, base: { revision: '', state: base.state } }), false);
  assert.equal(shouldWritePendingDesktopSave({ ...ok, restoreRecovery: { reason: 'many' } }), false);
  assert.equal(shouldWritePendingDesktopSave({ ...ok, restoreRecoverySaving: true }), false);
  // No-op with same logical state but different JSON key order is not a real edit.
  const reordered = state([win('a', { app_context: { b: 2, a: 1 } })], 'a');
  assert.equal(shouldWritePendingDesktopSave({ ...ok, base: { revision: base.revision, state: state([win('a', { app_context: { a: 1, b: 2 } })], 'a') }, local: reordered }), false);
});

test('pending entries are owner+desktop scoped, mismatches removed, and old-tab pagehide cannot write B key', () => {
  const storage = fakeStorage();
  const base = { revision: 'sha256:' + '1'.repeat(64), state: state([win('a')], 'a') };
  const local = state([win('a'), win('new')], 'new');
  const entryA = pending('user-a', 'primary', 'tab-1', base.revision, base.state, local, 10);
  const keyA = pendingEntryKey('user-a', 'primary', 'tab-1');
  assert.equal(keyA.startsWith(pendingScopePrefix('user-a', 'primary')), true);
  assert.equal(writePendingDesktopSave(storage, keyA, entryA), true);
  assert.deepEqual(readPendingDesktopSave(storage, keyA), entryA);
  // Another owner load never reads A's entry and does not clear it.
  assert.deepEqual(listPendingDesktopSaves(storage, 'user-b', 'primary'), []);
  assert.equal(storage.getItem(keyA) !== null, true);
  // A mismatched record under A's prefix is ignored/removed.
  const badKey = pendingEntryKey('user-a', 'primary', 'tab-bad');
  storage.setItem(badKey, JSON.stringify({ ...entryA, ownerId: 'user-b' }));
  const listed = listPendingDesktopSaves(storage, 'user-a', 'primary');
  assert.equal(listed.length, 1);
  assert.equal(storage.getItem(badKey), null);
  // Old tab bound to A after account switch sets lastUserId(B): guard rejects writing under B and key remains A-scoped.
  assert.equal(shouldWritePendingDesktopSave({
    authenticated: true, stateLoaded: true, boundOwnerId: 'user-a', currentUserId: 'user-b', base, local,
    restoreRecovery: null, restoreRecoverySaving: false,
  }), false);
  assert.equal(pendingEntryKey('user-a', 'primary', 'tab-1').includes(encodeURIComponent('user-b')), false);
  // Account change clears all matching owner/desktop entries and leaves another owner's entry untouched.
  const entryB = pending('user-b', 'primary', 'tab-b', base.revision, base.state, local, 20);
  writePendingDesktopSave(storage, pendingEntryKey('user-b', 'primary', 'tab-b'), entryB);
  assert.equal(clearPendingDesktopSavesForScope(storage, 'user-a', 'primary'), 1);
  assert.equal(storage.getItem(keyA), null);
  assert.equal(listPendingDesktopSaves(storage, 'user-b', 'primary').length, 1);
  // Invalid pending snapshots are refused at every boundary.
  assert.equal(isValidPendingDesktopSave({ ...entryA, ownerId: '' }), false);
  assert.equal(isValidPendingDesktopSave({ ...entryA, base: { ...entryA.base, revision: '' } }), false);
  assert.equal(writePendingDesktopSave(storage, keyA, { ...entryA, ownerId: '' }), false);
});

test('processed pending records clear only exact consumed JSON and never a newer snapshot or other tab edit', () => {
  const storage = fakeStorage();
  const base = { revision: 'sha256:' + '1'.repeat(64), state: state([win('a')], 'a') };
  const local1 = state([win('a'), win('one')], 'one');
  const local2 = state([win('a'), win('two')], 'two');
  const e1 = pending('user-a', 'primary', 'tab-1', base.revision, base.state, local1, 10);
  const e2 = pending('user-a', 'primary', 'tab-2', base.revision, base.state, local2, 20);
  writePendingDesktopSave(storage, pendingEntryKey('user-a', 'primary', 'tab-1'), e1);
  writePendingDesktopSave(storage, pendingEntryKey('user-a', 'primary', 'tab-2'), e2);
  const listed = listPendingDesktopSaves(storage, 'user-a', 'primary');
  assert.equal(listed.length, 2);
  // Tab 1 writes a NEWER snapshot after list; consumed clear must not delete it.
  const newer = pending('user-a', 'primary', 'tab-1', base.revision, base.state, state([win('a'), win('newer')], 'newer'), 30);
  writePendingDesktopSave(storage, pendingEntryKey('user-a', 'primary', 'tab-1'), newer);
  assert.equal(clearConsumedPendingDesktopSaves(storage, listed), 1);
  const remaining = listPendingDesktopSaves(storage, 'user-a', 'primary');
  assert.equal(remaining.length, 1);
  assert.equal(remaining[0].pending.local.windows.some((w) => w.window_id === 'newer'), true);
});

test('multiple pending entries merge ordered by at; recovery suppressed during restoreRecovery and requires stateLoaded for visibility retry', () => {
  const storage = fakeStorage();
  const base = { revision: 'sha256:' + '1'.repeat(64), state: state([win('a')], 'a') };
  const local1 = state([win('a'), win('n1')], 'n1');
  const local2 = state([win('a'), win('n2')], 'n2');
  writePendingDesktopSave(storage, pendingEntryKey('user-a', 'primary', 'tab-2'), pending('user-a', 'primary', 'tab-2', base.revision, base.state, local2, 20));
  writePendingDesktopSave(storage, pendingEntryKey('user-a', 'primary', 'tab-1'), pending('user-a', 'primary', 'tab-1', base.revision, base.state, local1, 10));
  const entries = listPendingDesktopSaves(storage, 'user-a', 'primary');
  assert.deepEqual(entries.map((e) => e.pending.pageId), ['tab-1', 'tab-2']);
  const remote = state([win('a'), win('remote')], 'a');
  const merged = mergePendingDesktopSavesOntoRemote(entries, remote);
  assert.deepEqual(merged.windows.map((w) => w.windowId).sort(), ['a', 'n1', 'n2', 'remote']);
  assert.equal(pendingRecoveryDiffersFromRemote(entries, remote), true);
  const gate = { authenticated: true, stateLoaded: true, boundOwnerId: 'user-a', currentUserId: 'user-a', restoreRecovery: null, restoreRecoverySaving: false, entries };
  assert.equal(canRecoverPendingDesktopSave(gate), true);
  assert.equal(canRecoverPendingDesktopSave({ ...gate, restoreRecovery: { reason: 'many' } }), false);
  assert.equal(canRecoverPendingDesktopSave({ ...gate, restoreRecoverySaving: true }), false);
  assert.equal(canRecoverPendingDesktopSave({ ...gate, authenticated: false }), false);
  // Visibility retry requires stateLoaded true; hidden recovery suppressed during restoreRecovery.
  assert.equal(shouldRetryPendingOnVisible(gate), true);
  assert.equal(shouldRetryPendingOnVisible({ ...gate, stateLoaded: false }), false);
  assert.equal(shouldRetryPendingOnVisible({ ...gate, restoreRecovery: { reason: 'many' } }), false);
});

test('accepted save reply must be driver with a new nonempty revision, and late replies cannot adopt over a newer base', () => {
  const base = { revision: 'sha256:' + '1'.repeat(64), state: state([win('a')], 'a') };
  const newer = { revision: 'sha256:' + '2'.repeat(64), state: state([win('a'), win('remote')], 'a') };
  assert.equal(acceptedDriverSaveRevision({ driver: false, expectedRevision: base.revision, reply: { revision: newer.revision } }), null);
  assert.equal(acceptedDriverSaveRevision({ driver: true, expectedRevision: base.revision, reply: { revision: base.revision } }), null);
  assert.equal(acceptedDriverSaveRevision({ driver: true, expectedRevision: base.revision, reply: {} }), null);
  assert.equal(acceptedDriverSaveRevision({ driver: true, expectedRevision: base.revision, reply: { revision: newer.revision } }), newer.revision);
  assert.equal(acceptedSaveAdoption({ capturedBase: base, currentBase: newer, driver: true, expectedRevision: base.revision, reply: { revision: newer.revision } }), null);
  assert.equal(acceptedSaveAdoption({ capturedBase: base, currentBase: base, driver: false, expectedRevision: base.revision, reply: { revision: newer.revision } }), null);
  assert.equal(acceptedSaveAdoption({ capturedBase: base, currentBase: base, driver: true, expectedRevision: base.revision, reply: { revision: newer.revision } }), newer.revision);
});

test('source-checks: desktop pairing, pending guards, shared window application, sign-out capture and visibility recovery', () => {
  const desktop = readFileSync(new URL('../src/lib/desktop.js', import.meta.url), 'utf8');
  const fetchBody = desktop.slice(desktop.indexOf('export async function fetchDesktopState'), desktop.indexOf('export async function saveDesktopState'));
  assert.equal(fetchBody.includes('adoptDesktopState'), false, 'fetchDesktopState must not adopt revision before caller applies state');
  assert.ok(desktop.includes('export function forgetDesktopState()'));
  assert.ok(desktop.includes("expectedRevision is required"));
  const shell = readFileSync(new URL('../src/lib/Desktop.svelte', import.meta.url), 'utf8');
  const apply = shell.slice(shell.indexOf('function applyDesktopServerState'), shell.indexOf('async function recoverPendingFromStorage'));
  for (const needle of ['takeCrashReport', 'shouldLazyHydrateRestoredWindows', 'shouldSuspendRestoredWindow', 'shouldEnterRestoreRecovery', 'setWindows([], \'\')', 'adoptDesktopState(state, state.revision)']) {
    assert.ok(apply.includes(needle), `applyDesktopServerState must include ${needle}`);
  }
  assert.ok(shell.includes('applyDesktopServerState(state, recoverable)'), 'loadDesktopState must use shared pending/remote application');
  assert.ok(shell.includes('shouldWritePendingDesktopSave({'), 'pending writes must use guard');
  assert.ok(shell.includes('pendingEntryKey('), 'pending keys must be owner/desktop/page scoped');
  assert.ok(shell.includes('clearPendingDesktopSavesForScope('), 'account change must clear pending scope');
  assert.ok(shell.includes('forgetDesktopState()'), 'sign-out clears paired state');
  assert.ok(shell.includes('flushOutgoingDesktopForSignOut()'), 'sign-out capture before preview');
  assert.ok(shell.includes('abortActive: false') && shell.includes('recoverPendingFromStorage()'), 'hidden keepalive does not abort and visible retries pending');
  assert.ok(shell.includes('acceptedSaveAdoption('), 'late replies use paired-base adoption guard');
});
