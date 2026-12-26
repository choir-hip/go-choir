import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import {
  mergeDesktopConflict,
  mergeLiveDesktop,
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
  canSendOutgoingDriverSave,
  clearConsumedPendingDesktopSaves,
  effectivePendingBaseState,
  isValidPendingDesktopSave,
  listPendingDesktopSaves,
  makePendingDesktopSave,
  markPendingDesktopSaveSent,
  mergePendingDesktopSavesOntoRemote,
  partitionPendingDesktopSaves,
  pendingEntryKey,
  pendingRecoveryDiffersFromRemote,
  pendingScopePrefix,
  readPendingDesktopSave,
  remoteOwnerMatches,
  shouldRetryPendingOnVisible,
  shouldWritePendingDesktopSave,
  updatePendingDesktopBaseRevision,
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
    dirty: true,
    driving: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
  };
  assert.equal(shouldWritePendingDesktopSave(ok), true);
  assert.equal(shouldWritePendingDesktopSave({ ...ok, dirty: false }), false);
  assert.equal(shouldWritePendingDesktopSave({ ...ok, driving: false }), false);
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
    dirty: true, driving: true, restoreRecovery: null, restoreRecoverySaving: false,
  }), false);
  assert.equal(pendingEntryKey('user-a', 'primary', 'tab-1').includes(encodeURIComponent('user-b')), false);
  // Account change keeps old-owner records isolated by owner+desktop key; another owner's entry is untouched.
  const entryB = pending('user-b', 'primary', 'tab-b', base.revision, base.state, local, 20);
  writePendingDesktopSave(storage, pendingEntryKey('user-b', 'primary', 'tab-b'), entryB);
  assert.equal(storage.getItem(keyA) !== null, true);
  assert.equal(listPendingDesktopSaves(storage, 'user-b', 'primary').length, 1);
  assert.equal(listPendingDesktopSaves(storage, 'user-a', 'primary')[0].pending.ownerId, 'user-a');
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
  assert.ok(shell.includes('applyDesktopServerState(state, applicable)'), 'loadDesktopState must use shared pending/remote application');
  assert.ok(shell.includes('shouldWritePendingDesktopSave({'), 'pending writes must use guard');
  assert.ok(shell.includes('pendingEntryKey('), 'pending keys must be owner/desktop/page scoped');
  assert.equal(shell.includes('clearPendingDesktopSavesForScope('), false, 'account change must not clear pending scope before send');
  assert.ok(shell.includes('clearConsumedPendingEntries('), 'accepted driver saves clear exact consumed pending records');
  assert.ok(shell.includes('forgetDesktopState()'), 'sign-out clears paired state');
  assert.ok(shell.includes('flushOutgoingDesktopForSignOut()'), 'sign-out capture before preview');
  assert.ok(shell.includes('abortActive: false') && shell.includes('recoverPendingFromStorage()'), 'hidden keepalive does not abort and visible retries pending');
  assert.ok(shell.includes('acceptedSaveAdoption('), 'late replies use paired-base adoption guard');

  // C1: live merge/conflict path is UI-preserving and never boot restore path.
  const liveMerge = shell.slice(shell.indexOf('function mergeRemoteStateIntoUi'), shell.indexOf('function mergeRemoteDesktopSharedState'));
  assert.ok(liveMerge.includes('mergeLiveDesktop('), 'live merge uses three-way merge fallback helper');
  assert.ok(liveMerge.includes('applyMergedLive('), 'live merge preserves UI via applyMergedLive');
  for (const forbidden of ['applyDesktopServerState', 'shouldEnterRestoreRecovery', 'takeCrashReport', 'setWindows([], \'\')', 'recoveryTriggered']) {
    assert.equal(liveMerge.includes(forbidden), false, `live merge must not include ${forbidden}`);
  }
  assert.equal(shell.includes('allowMergeDuringRecovery'), false, 'unused boot merge option removed');
  const liveHandler = shell.slice(shell.indexOf('function handleRemoteDesktopStateUpdate'), shell.indexOf('function retryBootRestore'));
  assert.ok(liveHandler.includes('if (restoreRecovery || restoreRecoverySaving) return;'));
  assert.ok(liveHandler.includes('if (!bootRestoreCompleted) {'));
  assert.ok(liveHandler.includes('void retryBootRestore();'));
  assert.equal(liveHandler.includes('loadDesktopState('), false, 'live events never re-enter boot loadDesktopState');
  assert.ok(liveHandler.includes('void mergeRemoteDesktopSharedState();'));
  assert.ok(shell.includes('function retryBootRestore()'));
  assert.ok(shell.includes('bootRestoreInFlight'));
  assert.ok(shell.includes('const baseState = desktopLocalDirty ? (paired ? paired.state : null) : local;'));
  assert.ok(shell.includes('bootRestoreCompleted = true;'));
  assert.ok(shell.includes('desktopLocalDirty ? (paired ? paired.state : null) : local'));
  const liveMergeFn = shell.slice(shell.indexOf('function mergeRemoteDesktopSharedState'), shell.indexOf('function windowUiFromServer'));
  assert.ok(liveMergeFn.includes('enqueueDesktopSave(async () =>'), 'live merge serialized through desktopSaveQueue');
  assert.ok(liveMergeFn.includes('const paired = desktopStateSnapshot();'), 'live merge reads paired base after queue');
  const recoverFn = shell.slice(shell.indexOf('async function recoverPendingFromStorage'), shell.indexOf('function flushOutgoingDesktopForSignOut'));
  assert.ok(recoverFn.includes('!bootRestoreCompleted'), 'visible pending recovery requires completed boot restore');
  assert.ok(recoverFn.includes('partitionPendingDesktopSaves('));
  const visibility = shell.slice(shell.indexOf('function handleVisibilityChange'), shell.indexOf('function handlePageShow'));
  assert.ok(visibility.includes('if (!bootRestoreCompleted) {'));
  assert.ok(visibility.includes('void retryBootRestore();'));
  assert.ok(visibility.includes('void recoverPendingFromStorage();'));
  assert.ok(shell.includes('inflightDesktopState = localState;'), 'in-flight sent state tracked around save request');
  assert.ok(shell.includes('effectivePendingBaseState('), 'effective pending base uses in-flight sent state');
  assert.ok(shell.includes('markPendingDesktopSaveSent('), 'pending record marked sent on dispatch');
  assert.ok(shell.includes('partitionPendingDesktopSaves('), 'pending recovery partitions sent/stale entries');
  assert.ok(shell.includes('pendingRecoveryEntries'), 'recovery entries stored at boot');
  assert.ok(shell.includes('clearConsumedPendingEntries(pendingRecoveryEntries);'), 'recovery entries cleared after accepted recovery save');
  assert.ok(shell.includes('restoreRecovery || restoreRecoverySaving'), 'recovery guards exist');
  assert.ok(shell.includes('desktop save refused during restore recovery'), 'save helper refuses during restore recovery');
  assert.ok(shell.includes('desktopLocalDirty'), 'explicit local dirty flag exists');
  assert.ok(shell.includes('dirty: desktopLocalDirty') && shell.includes('driving: isDrivingSession()'), 'pending/keepalive guards require dirty and driving');
  assert.ok(shell.includes('canSendOutgoingDriverSave('), 'sign-out capture uses explicit driving/dirty/recovery guard');
  assert.ok(shell.includes('acceptedDriverSaveRevision('), 'sign-out direct send clears only after accepted driver reply');
  assert.ok(shell.includes('remoteOwnerMatches('), 'remote owner verification helper used');
  assert.ok(shell.includes('!fetchedRemoteOwnerMatches('), 'introduced remote owner mismatch branches');
  assert.ok(shell.includes('allowDuringRecoveryAction: allowRecoverySaving'), 'explicit recovery action conflict merge only');
  const outgoing = shell.slice(shell.indexOf('function flushOutgoingDesktopForSignOut'), shell.indexOf('function handleRemoteDesktopStateUpdate'));
  assert.equal(outgoing.includes('clearPendingDesktopSavesForScope'), false, 'sign-out must not clear pending scope before send');
  assert.ok(outgoing.includes('clearOwnPendingIfUnchanged(ownRaw)'), 'sign-out clears only exact consumed own record after accepted reply');

  // C2: expect_requests matcher must be async for until(fn.catch).
  const contracts = readFileSync(new URL('../scripts/package-contracts.mjs', import.meta.url), 'utf8');
  assert.ok(contracts.includes('const matched = async () => apiHits.some('));
  assert.ok(contracts.includes('await until(matched, STEP_MS)'));
});

test('M2 owner matching and H1 outgoing sign-out save guards', () => {
  assert.equal(remoteOwnerMatches({ remoteOwnerId: 'alice', boundOwnerId: 'alice', currentUserId: 'alice' }), true);
  assert.equal(remoteOwnerMatches({ remoteOwnerId: '', boundOwnerId: 'alice', currentUserId: 'alice' }), true);
  assert.equal(remoteOwnerMatches({ remoteOwnerId: 'bob', boundOwnerId: 'alice', currentUserId: 'bob' }), false);
  assert.equal(remoteOwnerMatches({ remoteOwnerId: 'bob', boundOwnerId: 'alice', currentUserId: '' }), false);
  assert.equal(remoteOwnerMatches({ remoteOwnerId: 'bob', boundOwnerId: '', currentUserId: 'bob' }), false);
  assert.equal(remoteOwnerMatches({ remoteOwnerId: '', boundOwnerId: '', currentUserId: '' }), false);
  assert.equal(remoteOwnerMatches({ remoteOwnerId: 'alice', boundOwnerId: 'alice', currentUserId: 'bob' }), false);
  assert.equal(remoteOwnerMatches({ remoteOwnerId: 'alice', boundOwnerId: 'alice', currentUserId: '' }), false);
  const base = { revision: 'sha256:' + '1'.repeat(64), state: state([win('a')], 'a') };
  const local = state([win('a'), win('new')], 'new');
  const ok = {
    stateLoaded: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    driving: true,
    dirty: true,
    base,
    local,
  };
  assert.equal(canSendOutgoingDriverSave(ok), true);
  assert.equal(canSendOutgoingDriverSave({ ...ok, stateLoaded: false }), false);
  assert.equal(canSendOutgoingDriverSave({ ...ok, restoreRecovery: { reason: 'many' } }), false);
  assert.equal(canSendOutgoingDriverSave({ ...ok, restoreRecoverySaving: true }), false);
  assert.equal(canSendOutgoingDriverSave({ ...ok, driving: false }), false);
  assert.equal(canSendOutgoingDriverSave({ ...ok, dirty: false }), false);
  assert.equal(canSendOutgoingDriverSave({ ...ok, local: base.state }), false);
  assert.equal(canSendOutgoingDriverSave({ ...ok, base: { revision: '', state: base.state } }), false);
});

test('C1/H2 large or recovery-looking remote states merge live without blanking or arming recovery', () => {
  const many = [win('a'), ...Array.from({ length: 16 }, (_, i) => win(`heavy-${i}`, { app_id: 'pdf' }))];
  const base = state([win('a')], 'a');
  const local = state([win('a'), win('local-new')], 'local-new');
  const remote = state(many, 'a');
  const merged = mergeDesktopConflict(fromServerState(base), fromServerState(local), fromServerState(remote));
  assert.ok(merged.windows.length > 12);
  assert.ok(merged.windows.some((w) => w.windowId === 'local-new'));
  assert.ok(merged.windows.some((w) => w.windowId === 'heavy-0'));
  // Normalized/clamped-looking passive load without dirty flag: guard rejects pending/keepalive.
  assert.equal(shouldWritePendingDesktopSave({
    authenticated: true,
    stateLoaded: true,
    boundOwnerId: 'alice',
    currentUserId: 'alice',
    base,
    local: state([win('a', { geometry: { x: 0, y: 0, width: 100, height: 100 } })], 'a'),
    dirty: false,
    driving: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
  }), false);
  assert.equal(shouldWritePendingDesktopSave({
    authenticated: true,
    stateLoaded: true,
    boundOwnerId: 'alice',
    currentUserId: 'alice',
    base,
    local,
    dirty: true,
    driving: false,
    restoreRecovery: null,
    restoreRecoverySaving: false,
  }), false);
});

test('live merge missing base uses empty base and preserves remote and local-only windows; passive clean merge adopts remote geometry', () => {
  const remote = state([win('remote-1', { geometry: { x: 30, y: 40, width: 320, height: 240 } }), win('remote-2')], 'remote-1');
  // No paired base (failed boot fetch): empty/local UI must not treat remote windows as local closes.
  const noBase = mergeLiveDesktop(null, state([], ''), remote);
  assert.deepEqual(noBase.windows.map((w) => w.windowId).sort(), ['remote-1', 'remote-2']);
  assert.equal(noBase.activeWindowId, 'remote-1');
  // Nonempty local UI with missing base: local-only windows are local intent and remote windows survive.
  const localOnly = state([win('local-new')], 'local-new');
  const union = mergeLiveDesktop(null, localOnly, remote);
  assert.deepEqual(union.windows.map((w) => w.windowId).sort(), ['local-new', 'remote-1', 'remote-2']);
  assert.equal(union.activeWindowId, 'local-new');
  // Passive clean tab: base=local=current clamped UI; remote geometry is adopted untouched and no local edit applied.
  const clampedLocal = state([win('remote-1', { geometry: { x: 12, y: 12, width: 320, height: 240 } })], 'remote-1');
  const passive = mergeLiveDesktop(clampedLocal, clampedLocal, remote);
  assert.deepEqual(passive.windows.map((w) => w.windowId).sort(), ['remote-1', 'remote-2']);
  assert.equal(passive.windows.find((w) => w.windowId === 'remote-1').x, 30);
  // Dirty tab: paired base->local intent applies onto remote while remote-added windows survive.
  const base = state([win('a')], 'a');
  const localDirty = state([win('a', { geometry: { x: 55, y: 20, width: 500, height: 400 } }), win('local-new')], 'a');
  const remoteWith = state([win('a'), win('remote-new')], 'a');
  const dirty = mergeLiveDesktop(base, localDirty, remoteWith);
  assert.deepEqual(dirty.windows.map((w) => w.windowId).sort(), ['a', 'local-new', 'remote-new']);
  assert.equal(dirty.windows.find((w) => w.windowId === 'a').x, 55);
});

test('sent pending policy drops stale local intent when remote advanced, applies when unchanged or unsent, clears when remote equals local', () => {
  const base = state([win('a')], 'a');
  const opened = state([win('a'), win('w')], 'w');
  const remoteSame = { ...base, revision: 'sha256:r0' };
  const remoteAdvanced = { ...state([win('a')], 'a'), revision: 'sha256:r1' };
  const remoteApplied = { ...state([win('a'), win('w')], 'w'), revision: 'sha256:r1' };
  const sentPending = makePendingDesktopSave({
    ownerId: 'u', desktopId: 'primary', pageId: 'p',
    base: { revision: 'sha256:r0', state: base }, local: opened, at: 1, sent: true,
  });
  const sentEntry = { key: 'k', raw: 'raw', pending: sentPending };
  const unsentEntry = { key: 'k', raw: 'raw', pending: { ...sentPending, sent: false } };
  // remote equals pending.local -> consumed clear, no apply.
  let p = partitionPendingDesktopSaves([sentEntry], remoteApplied);
  assert.equal(p.apply.length, 0);
  assert.equal(p.consumed.length, 1);
  assert.equal(p.dropped.length, 0);
  // sent + remote advanced + remote != local -> dropped stale (accepted open, other device later closed).
  p = partitionPendingDesktopSaves([sentEntry], remoteAdvanced);
  assert.equal(p.apply.length, 0);
  assert.equal(p.consumed.length, 1);
  assert.equal(p.dropped.length, 1);
  const mergedDrop = mergePendingDesktopSavesOntoRemote([sentEntry], remoteAdvanced);
  assert.deepEqual(mergedDrop.windows.map((w) => w.windowId), ['a']);
  // sent + remote revision same -> request did not accept -> apply local intent.
  p = partitionPendingDesktopSaves([sentEntry], remoteSame);
  assert.equal(p.apply.length, 1);
  assert.equal(p.consumed.length, 0);
  const mergedApply = mergePendingDesktopSavesOntoRemote([sentEntry], remoteSame);
  assert.deepEqual(mergedApply.windows.map((w) => w.windowId).sort(), ['a', 'w']);
  // unsent + remote advanced -> apply local intent normally.
  p = partitionPendingDesktopSaves([unsentEntry], remoteAdvanced);
  assert.equal(p.apply.length, 1);
  const mergedUnsent = mergePendingDesktopSavesOntoRemote([unsentEntry], remoteAdvanced);
  assert.deepEqual(mergedUnsent.windows.map((w) => w.windowId).sort(), ['a', 'w']);
  // Old pending records without a sent field remain valid and apply normally.
  const legacy = { ...sentPending };
  delete legacy.sent;
  assert.equal(isValidPendingDesktopSave(legacy), true);
  assert.equal(partitionPendingDesktopSaves([{ key: 'k', raw: 'raw', pending: legacy }], remoteAdvanced).apply.length, 1);
});

test('in-flight save pending base uses sent state; close after open and restore after minimize recover without resurrection', () => {
  const storage = fakeStorage();
  const base0 = state([win('a')], 'a');
  const opened = state([win('a'), win('w')], 'w');
  const closed = state([win('a')], 'a');
  // Paired base R0; in-flight sent opened; user closes W during save.
  const effective = effectivePendingBaseState({
    pairedBase: { revision: 'sha256:r0', state: base0 },
    inflightSentState: opened,
    lastAcceptedRevision: 'sha256:r0',
  });
  assert.deepEqual(effective, { revision: 'sha256:r0', state: opened });
  assert.equal(shouldWritePendingDesktopSave({
    authenticated: true, stateLoaded: true, boundOwnerId: 'u', currentUserId: 'u',
    base: effective, local: closed, dirty: true, driving: true,
    restoreRecovery: null, restoreRecoverySaving: false,
  }), true);
  const p = makePendingDesktopSave({
    ownerId: 'u', desktopId: 'primary', pageId: 'p',
    base: effective, local: closed, at: 1,
  });
  const key = pendingEntryKey('u', 'primary', 'p');
  writePendingDesktopSave(storage, key, p);
  // A accepted (remote R1 opened); pending unsent base opened -> recovery closes W, no resurrection.
  const remoteOpen = { ...opened, revision: 'sha256:r1' };
  const merged = mergePendingDesktopSavesOntoRemote([{ key, raw: JSON.stringify(p), pending: p }], remoteOpen);
  assert.deepEqual(merged.windows.map((w) => w.windowId), ['a']);
  // Minimize then restore during in-flight save: base sent minimized, local normal -> recovery restores normal.
  const minimized = state([win('a', { mode: 'minimized' })], 'a');
  const restored = state([win('a', { mode: 'normal' })], 'a');
  const p2 = makePendingDesktopSave({
    ownerId: 'u', desktopId: 'primary', pageId: 'p',
    base: { revision: 'sha256:r1', state: minimized }, local: restored, at: 2,
  });
  const merged2 = mergePendingDesktopSavesOntoRemote([{ key, raw: 'x', pending: p2 }], { ...minimized, revision: 'sha256:r1' });
  assert.equal(merged2.windows[0].mode, 'normal');
  // Mark sent: matching base state refreshes revision and sets sent; mismatched base state leaves unsent.
  const p3 = makePendingDesktopSave({
    ownerId: 'u', desktopId: 'primary', pageId: 'p',
    base: { revision: 'sha256:r0', state: opened }, local: closed, at: 3,
  });
  writePendingDesktopSave(storage, key, p3);
  const marked = markPendingDesktopSaveSent(storage, key, { base: { revision: 'sha256:r1', state: opened } });
  assert.ok(marked);
  assert.equal(marked.pending.sent, true);
  assert.equal(marked.pending.base.revision, 'sha256:r1');
  const p4 = makePendingDesktopSave({
    ownerId: 'u', desktopId: 'primary', pageId: 'p',
    base: { revision: 'sha256:r0', state: opened }, local: closed, at: 4,
  });
  writePendingDesktopSave(storage, key, p4);
  assert.equal(markPendingDesktopSaveSent(storage, key, { base: { revision: 'sha256:r0', state: base0 } }), null);
  assert.equal(readPendingDesktopSave(storage, key).sent, false);
  // Accepted save refreshes pending base revision when its base state matches the accepted state.
  const updated = updatePendingDesktopBaseRevision(storage, key, { state: opened, revision: 'sha256:r1' });
  assert.ok(updated);
  assert.equal(updated.pending.base.revision, 'sha256:r1');
  assert.equal(updated.pending.sent, false);
  // No paired base but last accepted revision still yields a valid effective base.
  const eff2 = effectivePendingBaseState({ pairedBase: null, inflightSentState: opened, lastAcceptedRevision: 'sha256:r9' });
  assert.equal(eff2.revision, 'sha256:r9');
  assert.equal(effectivePendingBaseState({ pairedBase: null, inflightSentState: null, lastAcceptedRevision: 'sha256:r9' }), null);
});
