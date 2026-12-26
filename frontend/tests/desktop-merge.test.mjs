import assert from 'node:assert/strict';
import test from 'node:test';
import { existsSync, readFileSync } from 'node:fs';
import {
  fromServerState,
  toServerState,
  mergedWindowsToUi,
  saveStatesEqual,
} from '../src/lib/desktop-merge.js';
import {
  acceptedDriverSaveRevision,
  acceptedSaveAdoption,
  canApplyCleanLiveRemote,
  canAutoSave,
  canRetryBoot,
  canSendKeepalive,
  canSendOutgoingDriverSave,
  classifySaveError,
  createLayoutSaveSlot,
  createTrailingSingleFlight,
  decideSwitchCancelReconcile,
  remoteOwnerMatches,
  retryBootAction,
  samePairedBase,
  shouldApplyLiveRemoteBase,
  shouldClearDirtyAfterAck,
  shouldIgnoreBootLayoutSave,
  shouldMarkKeepaliveUnconfirmed,
  shouldMarkCapturedOutgoingFailure,
  shouldWarnBeforeUnload,
  shouldWarnOnDeliberateExit,
  validRevisionToken,
  waitAndDecideDeliberateExit,
  waitForLayoutSaveToSettle,
} from '../src/lib/desktop-layout-sync.js';
import { saveDesktopState } from '../src/lib/desktop.js';
import { performAccountSwitchAction } from '../src/lib/accounts.js';
import { renewDriverLease } from '../src/lib/live-events.js';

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

function base(revision, windows = [win('a')], active = 'a') {
  return { revision, state: state(windows, active) };
}

const R0 = 'sha256:' + '0'.repeat(64);
const R1 = 'sha256:' + '1'.repeat(64);
const R2 = 'sha256:' + '2'.repeat(64);

function source(rel) {
  return readFileSync(new URL(rel, import.meta.url), 'utf8');
}

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

function fakeTimer() {
  let callback = null;
  const timer = {
    calls: 0,
    fired: false,
    setTimeoutFn(fn) { timer.calls += 1; callback = fn; return 1; },
    clearTimeoutFn() { callback = null; },
    fire() { timer.fired = true; const fn = callback; callback = null; if (fn) fn(); },
  };
  return timer;
}

test('pure conversion round-trips server state and keeps UI fields', () => {
  const server = state([win('a', { title: 'A' }), win('b')], 'a');
  const normalized = fromServerState(server);
  assert.deepEqual(normalized.windows.map((w) => w.windowId), ['a', 'b']);
  assert.equal(normalized.activeWindowId, 'a');
  const roundTrip = toServerState(normalized, { owner_id: 'u', desktop_id: 'primary' });
  assert.equal(roundTrip.windows[0].window_id, 'a');
  assert.equal(roundTrip.windows[0].title, 'A');
  assert.equal(roundTrip.active_window_id, 'a');
  const ui = mergedWindowsToUi(normalized, [{ windowId: 'a', restoreSuspended: true }], () => 'icon');
  assert.equal(ui.windows.find((w) => w.windowId === 'a').restoreSuspended, true);
  assert.equal(ui.windows.find((w) => w.windowId === 'a').icon, 'icon');
  assert.equal(saveStatesEqual(state([win('a')], 'a'), state([win('a')], 'a')), true);
  assert.equal(saveStatesEqual(state([win('a')], 'a'), state([win('a')], 'b')), false);
});

test('T1 unchanged token at observation does not prove an in-flight request cannot still land; no fetch/merge while dirty/in-flight', () => {
  const B0 = base(R0);
  const S1 = state([win('a'), win('w')], 'w');
  // Token equality/inequality never maps to acceptance: only a real reply does.
  assert.equal(acceptedSaveAdoption({
    capturedBase: B0,
    currentBase: B0,
    driver: true,
    expectedRevision: R0,
    reply: { revision: R0 },
  }), null);
  assert.equal(acceptedSaveAdoption({
    capturedBase: B0,
    currentBase: base(R1),
    driver: true,
    expectedRevision: R0,
    reply: { revision: R1 },
  }), null);
  assert.equal(acceptedDriverSaveRevision({ driver: true, expectedRevision: R0, reply: { revision: R1 } }), R1);
  // No live fetch/merge while dirty or while a save is in flight.
  const cleanArgs = {
    bootRestoreCompleted: true,
    dirty: false,
    inFlight: false,
    conflict: false,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    ownerMatches: true,
  };
  assert.equal(canApplyCleanLiveRemote(cleanArgs), true);
  assert.equal(canApplyCleanLiveRemote({ ...cleanArgs, dirty: true }), false);
  assert.equal(canApplyCleanLiveRemote({ ...cleanArgs, inFlight: true }), false);
  assert.equal(canApplyCleanLiveRemote({ ...cleanArgs, conflict: true }), false);
  assert.equal(canApplyCleanLiveRemote({ ...cleanArgs, ownerMatches: false }), false);
  // Explicit discard suppresses keepalive (abort/no keepalive).
  assert.equal(canSendKeepalive({
    authenticated: true,
    stateLoaded: true,
    boundOwnerId: 'u',
    currentUserId: 'u',
    driving: true,
    dirty: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    pairedBase: B0,
    writesEnabled: true,
    conflict: false,
    unavailable: false,
    allowUnload: true,
  }), false);
  const layout = source('../src/lib/desktop-layout-sync.js');
  assert.equal(/remoteRevision\s*[!=]==/.test(layout), false, 'no helper infers success from remote revision equality/inequality');
  const shell = source('../src/lib/Desktop.svelte');
  assert.ok(shell.includes('allowUnload'), 'explicit discard/unload suppression exists');
});

test('T2 accepted reply lost with no other writer: no durable pending replay; dirty clears only on actual reply; reload is remote authority', () => {
  assert.equal(existsSync(new URL('../src/lib/desktop-pending.js', import.meta.url)), false, 'legacy pending engine deleted');
  const S1 = state([win('a'), win('w')], 'w');
  const S2 = state([win('a'), win('w', { geometry: { x: 99, y: 20, width: 500, height: 400 } })], 'w');
  assert.equal(shouldClearDirtyAfterAck({ sentState: S1, currentState: S1 }), true);
  assert.equal(shouldClearDirtyAfterAck({ sentState: S1, currentState: S2 }), false);
  const shell = source('../src/lib/Desktop.svelte');
  for (const forbidden of [
    'desktop-pending',
    'choir.desktopPending',
    'writePendingDesktopSave',
    'readPendingDesktopSave',
    'pendingEntryKey',
    'mergePendingDesktopSavesOntoRemote',
    'partitionPendingDesktopSaves',
    'writePendingRecordForRecovery',
    'recoverPendingFromStorage',
    'pendingRecoveryEntries',
    'inflightDesktopState',
    'lastAcceptedRevision',
    'mergeLiveDesktop',
    'mergeDesktopConflict',
    'mergeRemoteStateIntoUi',
    'saveDesktopStateWithConflictRetry',
    'maxRetries',
  ]) {
    assert.equal(shell.includes(forbidden), false, `Desktop.svelte must not contain ${forbidden}`);
  }
  assert.ok(shell.includes('applyDesktopServerState(state)'), 'boot applies remote authority without pending merge');
});

test('T3 accepted reply lost plus unrelated remote write: unconfirmed/conflict notice, no auto merge/overwrite/resurrection', () => {
  assert.equal(classifySaveError({ status: 500 }), 'unknown');
  assert.equal(classifySaveError({ status: 503 }), 'unknown');
  assert.equal(classifySaveError(new Error('network down')), 'unknown');
  assert.equal(classifySaveError({ name: 'AbortError' }), 'unknown');
  const B0 = base(R0);
  const cleanArgs = {
    bootRestoreCompleted: true,
    dirty: false,
    inFlight: false,
    conflict: false,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    ownerMatches: true,
  };
  assert.equal(canApplyCleanLiveRemote({ ...cleanArgs, dirty: true }), false);
  assert.equal(canApplyCleanLiveRemote({ ...cleanArgs, conflict: true }), false);
  assert.equal(canAutoSave({
    authenticated: true,
    stateLoaded: true,
    driving: true,
    dirty: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    pairedBase: B0,
    writesEnabled: true,
    conflict: false,
    unavailable: false,
    unconfirmed: true,
  }), false);
  const shell = source('../src/lib/Desktop.svelte');
  const live = shell.slice(shell.indexOf('function handleRemoteDesktopStateUpdate'), shell.indexOf('function retryBootRestore'));
  assert.ok(live.includes('layoutConflict = true'), 'dirty/conflict live event sets conflict notice');
  assert.ok(live.includes('desktopLocalDirty'), 'dirty guard exists');
  assert.equal(live.includes('mergeRemoteDesktopSharedState();'), true, 'clean live path calls mergeRemoteDesktopSharedState');
  const guardFn = shell.slice(shell.indexOf('function remoteLiveGuard'), shell.indexOf('const remoteLayoutRefresh'));
  assert.ok(guardFn.includes('canApplyCleanLiveRemote('), 'clean live remote apply guard used');
  assert.ok(guardFn.includes('layoutSaveSlot.inFlight()'), 'clean live remote apply checks single-flight slot');
  const liveApply = shell.slice(shell.indexOf('const remoteLayoutRefresh'), shell.indexOf('function mergeRemoteDesktopSharedState'));
  assert.ok(liveApply.includes('remoteLiveGuard()'), 'guard checked before each fetch and apply');
  assert.ok(liveApply.includes('applyRemoteLayoutDirect(state)'), 'clean live remote applies remote directly');
  assert.equal(liveApply.includes('mergeDesktopConflict'), false);
  assert.equal(liveApply.includes('mergeLiveDesktop'), false);
});

test('T4 refused 409 unrelated remote change: conflict notice, dirty visible, no auto refetch/merge/retry, explicit discard confirmation', () => {
  assert.equal(classifySaveError({ status: 409, code: 'desktop_state_conflict' }), 'conflict');
  const B0 = base(R0);
  assert.equal(canAutoSave({
    authenticated: true,
    stateLoaded: true,
    driving: true,
    dirty: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    pairedBase: B0,
    writesEnabled: true,
    conflict: true,
    unavailable: false,
    unconfirmed: false,
  }), false);
  assert.equal(canSendKeepalive({
    authenticated: true,
    stateLoaded: true,
    boundOwnerId: 'u',
    currentUserId: 'u',
    driving: true,
    dirty: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    pairedBase: B0,
    writesEnabled: true,
    conflict: true,
    unavailable: false,
    allowUnload: false,
  }), false);
  assert.equal(shouldWarnBeforeUnload({
    dirty: true,
    writesEnabled: true,
    hasValidPairedToken: true,
    allowUnload: false,
  }), true);
  const shell = source('../src/lib/Desktop.svelte');
  const saveFn = shell.slice(shell.indexOf('async function saveDesktopStateOnce'), shell.indexOf('async function persistDesktopState'));
  assert.ok(saveFn.includes("kindErr === 'conflict'"), '409 conflict branch exists');
  assert.equal(saveFn.includes('fetchDesktopState'), false, 'conflict branch never auto-refetches/merges');
  assert.equal(saveFn.includes('for (let attempt'), false, 'no bounded auto retry loop');
  assert.ok(shell.includes('data-desktop-layout-confirm-discard'), 'explicit discard confirmation marker exists');
  assert.ok(shell.includes('data-desktop-layout-cancel-discard'), 'discard cancel marker exists');
});

test('T5 definite 400/409/428 and missing revision/old server: fail closed; 5xx/timeouts remain unknown', () => {
  assert.equal(classifySaveError({ status: 400 }), 'refused');
  assert.equal(classifySaveError({ status: 428 }), 'refused');
  assert.equal(classifySaveError({ status: 409 }), 'conflict');
  assert.equal(classifySaveError({ status: 401 }), 'auth');
  assert.equal(classifySaveError({ name: 'AuthRequiredError' }), 'auth');
  assert.equal(classifySaveError({ status: 500 }), 'unknown');
  assert.equal(classifySaveError({ status: 504 }), 'unknown');
  assert.equal(classifySaveError({ code: 'timeout' }), 'unknown');
  assert.equal(classifySaveError({}), 'unknown');
  assert.equal(validRevisionToken(undefined), '');
  assert.equal(validRevisionToken(null), '');
  assert.equal(validRevisionToken(''), '');
  assert.equal(validRevisionToken('   '), '');
  assert.equal(validRevisionToken(' sha256:abc '), 'sha256:abc');
  assert.equal(acceptedDriverSaveRevision({ driver: true, expectedRevision: R0, reply: {} }), null);
  assert.equal(acceptedSaveAdoption({
    capturedBase: base(R0),
    currentBase: base(R0),
    driver: true,
    expectedRevision: R0,
    reply: {},
  }), null);
  const missingBase = { revision: '', state: state([win('a')], 'a') };
  assert.equal(canAutoSave({
    authenticated: true,
    stateLoaded: true,
    driving: true,
    dirty: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    pairedBase: missingBase,
    writesEnabled: true,
    conflict: false,
    unavailable: false,
    unconfirmed: false,
  }), false);
  assert.equal(canSendKeepalive({
    authenticated: true,
    stateLoaded: true,
    boundOwnerId: 'u',
    currentUserId: 'u',
    driving: true,
    dirty: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    pairedBase: missingBase,
    writesEnabled: true,
    conflict: false,
    unavailable: false,
    allowUnload: false,
  }), false);
  assert.equal(shouldWarnBeforeUnload({
    dirty: true,
    writesEnabled: false,
    hasValidPairedToken: false,
    allowUnload: false,
  }), false);
  const shell = source('../src/lib/Desktop.svelte');
  assert.ok(shell.includes("kindErr === 'refused'"), '400/428 refusal branch exists');
  assert.ok(shell.includes("kindErr === 'unknown'"), '5xx/timeout unknown branch exists');
  assert.ok(shell.includes('data-desktop-layout-notice'), 'non-modal notice exists');
  assert.ok(shell.includes('data-desktop-layout-retry'), 'explicit retry control exists');
  assert.ok(shell.includes('data-desktop-layout-reload'), 'explicit reload control exists');
});

test('T6 hide/pagehide keepalive guard and single-flight: no S2 sends one keepalive, S2 coalesces, failure marks unconfirmed without clearing dirty', () => {
  const B0 = base(R0);
  const S1 = state([win('a'), win('w')], 'w');
  const args = {
    authenticated: true,
    stateLoaded: true,
    boundOwnerId: 'u',
    currentUserId: 'u',
    driving: true,
    dirty: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    pairedBase: B0,
    writesEnabled: true,
    conflict: false,
    unavailable: false,
    allowUnload: false,
  };
  assert.equal(canSendKeepalive(args), true);
  assert.equal(canSendKeepalive({ ...args, driving: false }), false);
  assert.equal(canSendKeepalive({ ...args, dirty: false }), false);
  assert.equal(canSendKeepalive({ ...args, boundOwnerId: '', currentUserId: 'u' }), false);
  assert.equal(canSendKeepalive({ ...args, currentUserId: 'other' }), false);
  assert.equal(canSendKeepalive({ ...args, restoreRecovery: { reason: 'many' } }), false);
  assert.equal(canSendKeepalive({ ...args, restoreRecoverySaving: true }), false);
  assert.equal(canSendKeepalive({ ...args, writesEnabled: false }), false);
  assert.equal(canSendKeepalive({ ...args, conflict: true }), false);
  assert.equal(canSendKeepalive({ ...args, unavailable: true }), false);
  assert.equal(canSendKeepalive({ ...args, unconfirmed: true }), false, 'unconfirmed layout requires explicit retry, not auto keepalive');
  assert.equal(canSendKeepalive({ ...args, allowUnload: true }), false);
  const unconfirmedArgs = {
    epochMatches: true,
    allowUnload: false,
    authenticated: true,
    boundOwnerId: 'u',
    currentUserId: 'u',
    dirty: true,
    baseUnchanged: true,
  };
  assert.equal(shouldMarkKeepaliveUnconfirmed(unconfirmedArgs), true);
  assert.equal(shouldMarkKeepaliveUnconfirmed({ ...unconfirmedArgs, epochMatches: false }), false);
  assert.equal(shouldMarkKeepaliveUnconfirmed({ ...unconfirmedArgs, allowUnload: true }), false);
  assert.equal(shouldMarkKeepaliveUnconfirmed({ ...unconfirmedArgs, authenticated: false }), false);
  assert.equal(shouldMarkKeepaliveUnconfirmed({ ...unconfirmedArgs, boundOwnerId: '' }), false);
  assert.equal(shouldMarkKeepaliveUnconfirmed({ ...unconfirmedArgs, currentUserId: 'other' }), false);
  assert.equal(shouldMarkKeepaliveUnconfirmed({ ...unconfirmedArgs, dirty: false }), false);
  assert.equal(shouldMarkKeepaliveUnconfirmed({ ...unconfirmedArgs, baseUnchanged: false }), false);
  // Hidden with no outstanding save starts ONE keepalive-capable request; later edit coalesces.
  const slot = createLayoutSaveSlot();
  const d1 = deferred();
  let sends = 0;
  const first = slot.begin({ kind: 'keepalive', base: B0, state: S1, promise: d1.promise });
  sends += 1;
  assert.ok(first);
  assert.equal(slot.inFlight(), true);
  assert.equal(slot.begin({ kind: 'normal', base: B0, state: S1, promise: deferred().promise }), null, 'second PUT never starts while one is outstanding');
  assert.equal(sends, 1);
  // Unknown/5xx reply: no success adoption, dirty retained, unconfirmed decision true, no second request.
  const unknown = { status: 500 };
  assert.equal(classifySaveError(unknown), 'unknown');
  d1.reject(unknown);
  return d1.promise.catch(() => undefined).then(async () => {
    await Promise.resolve();
    assert.equal(slot.inFlight(), false);
    assert.equal(shouldMarkKeepaliveUnconfirmed({
      epochMatches: true,
      allowUnload: false,
      authenticated: true,
      boundOwnerId: 'u',
      currentUserId: 'u',
      dirty: true,
      baseUnchanged: true,
    }), true);
    assert.equal(shouldClearDirtyAfterAck({ sentState: S1, currentState: S1 }), true, 'dirty only clears on real accepted reply');
  });
});

test('T7 single-flight S1 outstanding + S2 edit + hide/pagehide: one request, S1 200 adopts R1, coalesced next save sends S2 with R1; matching ACK never clears S2', async () => {
  const B0 = base(R0);
  const S1 = state([win('a'), win('w')], 'w');
  const S2 = state([win('a'), win('w', { geometry: { x: 88, y: 20, width: 500, height: 400 } })], 'w');
  const slot = createLayoutSaveSlot();
  const sends = [];
  const d1 = deferred();
  sends.push({ kind: 'normal', base: B0, state: S1 });
  const entry1 = slot.begin({ kind: 'normal', base: B0, state: S1, promise: d1.promise });
  assert.ok(entry1);
  // Later edit S2 and hide/pagehide while S1 outstanding: no second request, no abort, S2 coalesced dirty.
  assert.equal(slot.begin({ kind: 'keepalive', base: B0, state: S2, promise: deferred().promise }), null);
  assert.equal(sends.length, 1);
  assert.equal(slot.inFlight(), true);
  // S1 accepted 200 R1 -> adopt sent S1 + R1; current UI S2 differs => dirty retained.
  d1.resolve({ revision: R1 });
  await d1.promise;
  await Promise.resolve();
  assert.equal(slot.inFlight(), false);
  const adoptedBase = { revision: R1, state: S1 };
  const accepted = acceptedSaveAdoption({
    capturedBase: B0,
    currentBase: B0,
    driver: true,
    expectedRevision: R0,
    reply: { revision: R1 },
  });
  assert.equal(accepted, R1);
  assert.equal(shouldClearDirtyAfterAck({ sentState: S1, currentState: S2 }), false);
  assert.equal(shouldClearDirtyAfterAck({ sentState: S2, currentState: S2 }), true);
  // ONE coalesced next save sends S2 with the new base R1.
  const d2 = deferred();
  sends.push({ kind: 'normal', base: adoptedBase, state: S2 });
  const entry2 = slot.begin({ kind: 'normal', base: adoptedBase, state: S2, promise: d2.promise });
  assert.ok(entry2);
  assert.equal(sends.length, 2);
  assert.equal(sends[1].base.revision, R1);
  assert.equal(sends[1].state, S2);
  d2.resolve({ revision: R2 });
  await d2.promise;
  await Promise.resolve();
  assert.equal(slot.inFlight(), false);
  // Desktop's accepted-reply path schedules the coalesced follow-up save (not a manual second slot start).
  const shell = source('../src/lib/Desktop.svelte');
  const saveFn = shell.slice(shell.indexOf('async function saveDesktopStateOnce'), shell.indexOf('async function persistDesktopState'));
  assert.ok(saveFn.includes('if (shouldClearDirtyAfterAck({ sentState: localState, currentState: readDesktopStateForSave() }))'));
  assert.ok(saveFn.includes('scheduleSave();'), 'later edits schedule one follow-up save against the new base');
});

test('T8 failed first load retry with local edits: guarded retry, no writes before paired state, local dirty preserved, crash guard preserved', () => {
  assert.equal(canRetryBoot({
    authenticated: true,
    authenticatedStartupRunning: true,
    bootRestoreInFlight: false,
    bootRestoreCompleted: false,
    restoreRecovery: null,
    restoreRecoverySaving: false,
  }), false);
  assert.equal(canRetryBoot({
    authenticated: true,
    authenticatedStartupRunning: false,
    bootRestoreInFlight: true,
    bootRestoreCompleted: false,
    restoreRecovery: null,
    restoreRecoverySaving: false,
  }), false);
  assert.equal(canRetryBoot({
    authenticated: true,
    authenticatedStartupRunning: false,
    bootRestoreInFlight: false,
    bootRestoreCompleted: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
  }), false);
  assert.equal(canRetryBoot({
    authenticated: true,
    authenticatedStartupRunning: false,
    bootRestoreInFlight: false,
    bootRestoreCompleted: false,
    restoreRecovery: { reason: 'many' },
    restoreRecoverySaving: false,
  }), false);
  assert.equal(canRetryBoot({
    authenticated: false,
    authenticatedStartupRunning: false,
    bootRestoreInFlight: false,
    bootRestoreCompleted: false,
    restoreRecovery: null,
    restoreRecoverySaving: false,
  }), false);
  assert.equal(canRetryBoot({
    authenticated: true,
    authenticatedStartupRunning: false,
    bootRestoreInFlight: false,
    bootRestoreCompleted: false,
    restoreRecovery: null,
    restoreRecoverySaving: false,
  }), true);
  assert.equal(canAutoSave({
    authenticated: true,
    stateLoaded: true,
    driving: true,
    dirty: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    pairedBase: null,
    writesEnabled: false,
    conflict: false,
    unavailable: false,
    unconfirmed: false,
  }), false, 'no layout writes before valid paired state');
  assert.equal(shouldWarnBeforeUnload({
    dirty: true,
    writesEnabled: false,
    hasValidPairedToken: false,
    allowUnload: false,
  }), false, 'no-revision/boot-failed uses in-app notice, not browser beforeunload');
  const shell = source('../src/lib/Desktop.svelte');
  const loadFn = shell.slice(shell.indexOf('async function loadDesktopState'), shell.indexOf('function visibleRestoredWindows'));
  assert.ok(loadFn.includes('bootRestoreInFlight'), 'boot single-flight');
  assert.ok(loadFn.includes('bootRestoreRunId !== runId'), 'stale boot run recheck after awaits');
  assert.ok(loadFn.includes('applyDesktopServerState(state)'), 'clean boot uses crash-guard/restore-recovery path');
  const bootApply = shell.slice(shell.indexOf('function applyDesktopServerState'), shell.indexOf('function visibleRestoredWindows'));
  assert.ok(bootApply.includes('takeCrashReport'), 'crash report preserved');
  assert.ok(bootApply.includes('shouldLazyHydrateRestoredWindows'), 'lazy hydration preserved');
  assert.ok(bootApply.includes('shouldSuspendRestoredWindow'), 'suspend preserved');
  assert.ok(bootApply.includes('shouldEnterRestoreRecovery'), 'restore recovery preserved');
  assert.ok(loadFn.includes('crashGateOpen = true;'), 'failed boot unblocks app bodies');
  assert.ok(loadFn.includes('stateLoaded = true;'));
  assert.ok(loadFn.includes('desktopReady = bootstrapStable && stateLoaded;'));
  assert.ok(loadFn.includes('layoutConflict = true'), 'success with local dirty keeps local UI and blocks writes');
  assert.ok(loadFn.includes('adoptDesktopState(state, revision)'), 'success with local dirty adopts remote base/revision');
  const retryFn = shell.slice(shell.indexOf('function retryBootRestore'), shell.indexOf('async function loadDesktopState'));
  assert.ok(retryFn.includes('retryBootAction('), 'retryBootRestore guarded by retryBootAction');
  assert.ok(retryFn.includes('bootLoadReady'), 'retryBootRestore uses bootLoadReady startup gate');
  const visibility = shell.slice(shell.indexOf('function handleVisibilityChange'), shell.indexOf('function handlePageShow'));
  assert.ok(visibility.includes('void retryBootRestore();'), 'visible retries failed boot');
  const input = shell.slice(shell.indexOf('function handleLocalDriverInput'), shell.indexOf('const DRIVER_INPUT_EVENTS'));
  assert.ok(input.includes('retryBootRestore()'), 'driver input retries failed boot through guard');
  assert.ok(shell.includes('data-desktop-layout-retry'), 'notice retry button exists');
  assert.ok(shell.includes('data-desktop-layout-reload'), 'notice reload button exists');
  assert.ok(shell.includes('data-desktop-layout-confirm-discard'), 'explicit discard confirmation exists');
  assert.ok(shell.includes('data-desktop-dirty'), 'dirty attribute exists');
  assert.ok(shell.includes("addEventListener('beforeunload'"), 'beforeunload warning listener exists');
});

test('T9 accepted reply lost plus another device closes W: no durable pending replay/resurrection; reload is remote authority', () => {
  const remoteWithoutW = state([win('a')], 'a');
  const ui = mergedWindowsToUi(fromServerState(remoteWithoutW), [{ windowId: 'w', mode: 'normal' }], () => 'icon');
  assert.deepEqual(ui.windows.map((w) => w.windowId), ['a']);
  const shell = source('../src/lib/Desktop.svelte');
  assert.equal(shell.includes('desktop-pending'), false);
  assert.equal(shell.includes('writePendingDesktopSave'), false);
  assert.equal(shell.includes('mergeDesktopConflict'), false);
  assert.equal(shell.includes('mergeLiveDesktop'), false);
  const liveApply = shell.slice(shell.indexOf('const remoteLayoutRefresh'), shell.indexOf('function mergeRemoteDesktopSharedState'));
  assert.ok(liveApply.includes('applyRemoteLayoutDirect(state)'), 'clean live remote applies remote directly in place');
  assert.equal(liveApply.includes('mergeDesktopConflict'), false);
});

test('T10 no-op/ABA/missing token: compare tokens not content; guards reject missing token/wrong owner/passive/clean/recovery; owner fail-closed', () => {
  const B0 = base(R0);
  // No-op accepted reply still advances paired token; content equality is irrelevant.
  assert.equal(acceptedDriverSaveRevision({ driver: true, expectedRevision: R0, reply: { revision: R1 } }), R1);
  assert.equal(acceptedSaveAdoption({
    capturedBase: B0,
    currentBase: B0,
    driver: true,
    expectedRevision: R0,
    reply: { revision: R1 },
  }), R1);
  assert.equal(acceptedDriverSaveRevision({ driver: false, expectedRevision: R0, reply: { revision: R1 } }), null);
  assert.equal(acceptedDriverSaveRevision({ driver: true, expectedRevision: R0, reply: { revision: R0 } }), null);
  assert.equal(samePairedBase(B0, base(R0)), true);
  assert.equal(samePairedBase(B0, base(R1)), false);
  const validArgs = {
    authenticated: true,
    stateLoaded: true,
    boundOwnerId: 'u',
    currentUserId: 'u',
    driving: true,
    dirty: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    pairedBase: B0,
    writesEnabled: true,
    conflict: false,
    unavailable: false,
    allowUnload: false,
  };
  assert.equal(canSendKeepalive(validArgs), true);
  assert.equal(canSendKeepalive({ ...validArgs, authenticated: false }), false);
  assert.equal(canSendKeepalive({ ...validArgs, stateLoaded: false }), false);
  assert.equal(canSendKeepalive({ ...validArgs, boundOwnerId: '' }), false);
  assert.equal(canSendKeepalive({ ...validArgs, currentUserId: '' }), false);
  assert.equal(canSendKeepalive({ ...validArgs, currentUserId: 'other' }), false);
  assert.equal(canSendKeepalive({ ...validArgs, driving: false }), false);
  assert.equal(canSendKeepalive({ ...validArgs, dirty: false }), false);
  assert.equal(canSendKeepalive({ ...validArgs, restoreRecovery: { reason: 'many' } }), false);
  assert.equal(canSendKeepalive({ ...validArgs, restoreRecoverySaving: true }), false);
  assert.equal(canSendKeepalive({ ...validArgs, pairedBase: { revision: '', state: B0.state } }), false);
  assert.equal(canSendKeepalive({ ...validArgs, pairedBase: null }), false);
  assert.equal(canSendKeepalive({ ...validArgs, writesEnabled: false }), false);
  assert.equal(canSendKeepalive({ ...validArgs, conflict: true }), false);
  assert.equal(canSendKeepalive({ ...validArgs, unavailable: true }), false);
  assert.equal(canSendKeepalive({ ...validArgs, allowUnload: true }), false);
  assert.equal(remoteOwnerMatches({ remoteOwnerId: 'alice', boundOwnerId: 'alice', currentUserId: 'alice' }), true);
  assert.equal(remoteOwnerMatches({ remoteOwnerId: '', boundOwnerId: 'alice', currentUserId: 'alice' }), true);
  assert.equal(remoteOwnerMatches({ remoteOwnerId: 'bob', boundOwnerId: 'alice', currentUserId: 'bob' }), false);
  assert.equal(remoteOwnerMatches({ remoteOwnerId: 'bob', boundOwnerId: 'alice', currentUserId: '' }), false);
  assert.equal(remoteOwnerMatches({ remoteOwnerId: 'bob', boundOwnerId: '', currentUserId: 'bob' }), false);
  assert.equal(remoteOwnerMatches({ remoteOwnerId: '', boundOwnerId: '', currentUserId: '' }), false);
  assert.equal(remoteOwnerMatches({ remoteOwnerId: 'alice', boundOwnerId: 'alice', currentUserId: 'bob' }), false);
  assert.equal(remoteOwnerMatches({ remoteOwnerId: 'alice', boundOwnerId: 'alice', currentUserId: '' }), false);
  assert.equal(canSendOutgoingDriverSave({
    stateLoaded: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    driving: true,
    dirty: true,
    base: B0,
    local: state([win('a'), win('new')], 'new'),
  }), true);
  assert.equal(canSendOutgoingDriverSave({
    stateLoaded: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    driving: true,
    dirty: true,
    base: B0,
    local: state([win('a')], 'a'),
  }), false);
  const outgoingArgs = {
    stateLoaded: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    driving: true,
    dirty: true,
    base: B0,
    local: state([win('a'), win('new')], 'new'),
  };
  assert.equal(canSendOutgoingDriverSave({ ...outgoingArgs, conflict: true }), false);
  assert.equal(canSendOutgoingDriverSave({ ...outgoingArgs, unavailable: true }), false);
  assert.equal(canSendOutgoingDriverSave({ ...outgoingArgs, allowUnload: true }), false);
  const shell = source('../src/lib/Desktop.svelte');
  assert.ok(shell.includes('validRevisionToken('), 'paired revision token validated');
  assert.ok(shell.includes('remoteOwnerMatches('), 'owner verification helper used');
  assert.ok(shell.includes('!fetchedRemoteOwnerMatches('), 'owner mismatch branches exist');
  assert.ok(shell.includes('canSendOutgoingDriverSave('), 'sign-out outgoing guard used');
});

test('source-checks: no pending engine, no auto conflict retry/merge, explicit discard UI, beforeunload warning, live-sync and crash-guard contracts', () => {
  const shell = source('../src/lib/Desktop.svelte');
  const merge = source('../src/lib/desktop-merge.js');
  const layout = source('../src/lib/desktop-layout-sync.js');
  assert.equal(existsSync(new URL('../src/lib/desktop-pending.js', import.meta.url)), false);
  for (const forbidden of [
    'desktop-pending',
    'choir.desktopPending',
    'writePendingDesktopSave',
    'readPendingDesktopSave',
    'pendingEntryKey',
    'mergePendingDesktopSavesOntoRemote',
    'partitionPendingDesktopSaves',
    'writePendingRecordForRecovery',
    'recoverPendingFromStorage',
    'pendingRecoveryEntries',
    'inflightDesktopState',
    'lastAcceptedRevision',
    'mergeLiveDesktop',
    'mergeDesktopConflict',
    'mergeRemoteStateIntoUi',
    'saveDesktopStateWithConflictRetry',
    'maxRetries',
    'for (let attempt',
  ]) {
    assert.equal(shell.includes(forbidden), false, `Desktop.svelte must not contain ${forbidden}`);
  }
  for (const forbidden of ['mergeDesktopConflict', 'mergeLiveDesktop', 'windowDiff', 'contextDiff', 'applyWindowDiff']) {
    assert.equal(merge.includes(forbidden), false, `desktop-merge.js must not contain ${forbidden}`);
  }
  assert.ok(merge.includes('export function fromServerState'));
  assert.ok(merge.includes('export function toServerState'));
  assert.ok(merge.includes('export function mergedWindowsToUi'));
  assert.ok(merge.includes('export function saveStatesEqual'));
  for (const forbidden of ['writePendingDesktopSave', 'readPendingDesktopSave', 'pendingEntryKey', 'mergePendingDesktopSavesOntoRemote', 'partitionPendingDesktopSaves', 'sentBase', 'inflightDesktopState']) {
    assert.equal(layout.includes(forbidden), false, `layout sync helper must not contain ${forbidden}`);
  }

  // Existing computer-live-sync.spec.js source strings stay genuine.
  for (const needle of [
    'function handleRemoteDesktopStateUpdate(message = {})',
    "document.visibilityState === 'hidden'",
    '!isDrivingSession()',
    'void loadDesktopState();',
    'mergeRemoteDesktopSharedState();',
    'observeRemoteDriverSession',
    'handleRemoteDesktopStateUpdate(message);',
    'applyingPersistedDesktopState = true',
    'applyPersistedDesktopState(() =>',
    'stateLoaded && !applyingPersistedDesktopState',
    'if (!isDrivingSession()) return;',
  ]) {
    assert.ok(shell.includes(needle), `Desktop.svelte must keep ${needle}`);
  }
  assert.equal(/message\.kind === 'desktop\.state\.updated'[\s\S]{0,120}void loadDesktopState\(\);/.test(shell), false);

  // Crash-guard boot path stays intact.
  const apply = shell.slice(shell.indexOf('function applyDesktopServerState'), shell.indexOf('function visibleRestoredWindows'));
  for (const needle of [
    'takeCrashReport',
    'shouldLazyHydrateRestoredWindows',
    'shouldSuspendRestoredWindow',
    'shouldEnterRestoreRecovery',
    "setWindows([], '')",
    'adoptDesktopState(state, state.revision)',
  ]) {
    assert.ok(apply.includes(needle), `applyDesktopServerState must include ${needle}`);
  }

  // Explicit discard confirmation and beforeunload warning.
  assert.ok(shell.includes('data-desktop-dirty'));
  assert.ok(shell.includes('data-desktop-layout-notice'));
  assert.ok(shell.includes('data-desktop-layout-retry'));
  assert.ok(shell.includes('data-desktop-layout-reload'));
  assert.ok(shell.includes('data-desktop-layout-confirm-discard'));
  assert.ok(shell.includes('data-desktop-layout-cancel-discard'));
  assert.ok(shell.includes('shouldWarnBeforeUnload('));
  assert.ok(shell.includes("addEventListener('beforeunload'"));
  assert.ok(shell.includes("removeEventListener('beforeunload'"));
  const confirm = shell.slice(shell.indexOf('function handleLayoutConfirmDiscard'), shell.indexOf('function handleLocalDriverInput'));
  assert.ok(confirm.includes('allowUnload = true'), 'discard suppresses unload warning/keepalive');
  assert.ok(confirm.includes('void loadDesktopState();'), 'discard reloads saved layout via boot path');
  assert.ok(confirm.includes('activeDesktopSaveAbort?.abort()'), 'discard aborts active save');
  // F2: notice panel renders only for notice kinds (or separate exit choice), never ordinary dirty.
  assert.ok(shell.includes('{#if layoutNoticeKind}'));
  assert.equal(shell.includes('{#if layoutNoticeKind || desktopLocalDirty}'), false, 'ordinary dirty has no unsaved panel');
  assert.ok(shell.includes('data-desktop-dirty'));

  // Recovery actions keep recovery UI/status on failure and never auto-retry/merge.
  const recovered = shell.slice(shell.indexOf('async function persistRecoveredWindows'), shell.indexOf('async function handleClearRestoredWindows'));
  assert.equal(recovered.includes("setWindows([], '')"), false, 'recovery failure keeps recovery UI/status');
  assert.equal(recovered.includes('fetchDesktopState'), false, 'recovery failure never auto-refetches/merges');
});

test('pre-push fixes: sign-out blocks conflict/unavailable/discard, driver-lease is not a layout conflict, owner checked before save, notice CSS non-blocking', () => {
  const shell = source('../src/lib/Desktop.svelte');
  const outgoing = shell.slice(shell.indexOf('function flushOutgoingDesktopForSignOut'), shell.indexOf('function handleRemoteDesktopStateUpdate'));
  assert.ok(outgoing.includes("const owner = boundOwnerId"), 'sign-out captures bound owner');
  assert.ok(outgoing.includes("owner !== ''"), 'sign-out requires nonempty bound owner');
  assert.equal(outgoing.includes('currentUserMatchesBound()'), false, 'sign-out does not require live currentUser (App clears it before authenticated=false)');
  const app = source('../src/App.svelte');
  const logout = app.slice(app.indexOf('async function handleLogout'), app.indexOf('async function handleLogout') + 400);
  assert.ok(logout.includes('currentUser = null'), 'App clears currentUser during logout before Desktop sign-out transition');
  assert.ok(outgoing.includes('conflict: layoutConflict'), 'sign-out blocked on layout conflict');
  assert.ok(outgoing.includes('unavailable: layoutUnavailable'), 'sign-out blocked when layout unavailable');
  assert.ok(outgoing.includes('allowUnload'), 'explicit discard suppresses sign-out send');

  const layoutEvent = shell.slice(shell.indexOf('function desktopLiveEventAffectsLayout'), shell.indexOf('function currentActiveWindowIdSnapshot'));
  assert.ok(layoutEvent.includes('desktop.window_placement.updated'));
  assert.ok(layoutEvent.includes('desktop.app_instances.updated'));
  assert.equal(layoutEvent.includes('desktop.driver_lease.updated'), false, 'driver lease is not a layout event');
  const sharedEvent = shell.slice(shell.indexOf('function desktopLiveEventAffectsSharedState'), shell.indexOf('function desktopLiveEventAffectsLayout'));
  assert.ok(sharedEvent.includes('desktop.driver_lease.updated'), 'driver lease still reaches handleRemote to observe driver session');
  const live = shell.slice(shell.indexOf('function handleRemoteDesktopStateUpdate'), shell.indexOf('function retryBootRestore'));
  assert.ok(live.includes('observeRemoteDriverSession('), 'driver session observed before layout check');
  assert.ok(live.includes('desktopLiveEventAffectsLayout(message)'), 'only layout events mark conflict/fetch');
  assert.equal(live.includes('desktopLiveEventAffectsSharedState(message)'), false);

  const saveFn = shell.slice(shell.indexOf('async function saveDesktopStateOnce'), shell.indexOf('async function persistDesktopState'));
  assert.ok(saveFn.includes("boundOwnerId === '' || !currentUserMatchesBound()"), 'save verifies bound/current owner before sending');

  const style = shell.slice(shell.indexOf('<style>'), shell.indexOf('</style>'));
  assert.ok(style.includes('.desktop-layout-notice'));
  assert.ok(style.includes('pointer-events: none'), 'notice container does not block app interactions');
  assert.ok(style.includes('pointer-events: auto'), 'notice buttons remain clickable');
  assert.ok(style.includes('.desktop-layout-discard-confirm'));
});


test('F3 explicit save result and conflict guard: false result throws/does not dismiss; recovery refuses conflict/unavailable even allowRecoverySaving', () => {
  const shell = source('../src/lib/Desktop.svelte');
  const persistSet = shell.slice(shell.indexOf('async function persistWindowSet'), shell.indexOf('async function persistRecoveredWindows'));
  assert.ok(persistSet.includes('const saved = await saveDesktopStateOnce('), 'persistWindowSet captures save result');
  assert.ok(persistSet.includes('if (saved !== true) throw'), 'persistWindowSet throws unless result === true');
  const saveFn = shell.slice(shell.indexOf('async function saveDesktopStateOnce'), shell.indexOf('async function persistDesktopState'));
  const blockedIdx = saveFn.indexOf('if (layoutConflict || layoutUnavailable)');
  const recoveryIdx = saveFn.indexOf('if ((restoreRecovery || restoreRecoverySaving) && !allowRecoverySaving)');
  assert.ok(blockedIdx >= 0, 'conflict/unavailable guard present');
  assert.ok(recoveryIdx >= 0, 'recovery option present');
  assert.ok(blockedIdx < recoveryIdx, 'conflict/unavailable guard runs before recovery bypass');
  const recovered = shell.slice(shell.indexOf('async function persistRecoveredWindows'), shell.indexOf('async function handleClearRestoredWindows'));
  assert.ok(recovered.includes('restoreRecoveryStatus = err?.message'), 'recovery failure keeps UI/status');
  assert.equal(recovered.includes("setWindows([], '')"), false, 'recovery failure does not overwrite/clear windows');
  assert.equal(recovered.includes('showToast('), false, 'recovery failure does not toast success/clear');
});

test('F4 deliberate exit warning: predicate, logout confirm wiring, deliberate account switch cancel, involuntary expiry unprompted', async () => {
  const baseArgs = { dirty: true, unconfirmed: false, conflict: false, unavailable: false, bootFailed: false, hasValidPairedBase: true };
  assert.equal(shouldWarnOnDeliberateExit(baseArgs), false);
  for (const patch of [{ unconfirmed: true }, { conflict: true }, { unavailable: true }, { bootFailed: true }, { hasValidPairedBase: false }]) {
    assert.equal(shouldWarnOnDeliberateExit({ ...baseArgs, ...patch }), true, `blocked dirty exit needs warning: ${JSON.stringify(patch)}`);
  }
  assert.equal(shouldWarnOnDeliberateExit({ ...baseArgs, dirty: false, conflict: true }), false);
  assert.equal(shouldWarnOnDeliberateExit({ ...baseArgs, inFlight: true }), false, 'in-flight save is awaited, not treated as blocked dirty');
  const shell = source('../src/lib/Desktop.svelte');
  const choiceSource = source('../src/lib/LayoutExitChoice.svelte');
  assert.ok(choiceSource.includes('data-desktop-layout-choice'));
  assert.ok(choiceSource.includes('data-desktop-layout-stay'));
  assert.ok(choiceSource.includes('data-modal-autofocus'));
  assert.ok(choiceSource.includes('data-desktop-layout-confirm-logout'));
  assert.ok(choiceSource.includes('data-desktop-layout-confirm-switch'));
  const logout = shell.slice(shell.indexOf('function handleLogout()'), shell.indexOf('// The prompt bar'));
  assert.ok(logout.includes('waitAndDecideDeliberateExit('), 'logout bounded-waits active save and decides');
  assert.ok(logout.includes('openLayoutExitChoice('), 'logout shows modal layout-only choice');
  const blocked = shell.slice(shell.indexOf('function hasBlockedDirtyLayout'), shell.indexOf('function suppressActiveLayoutSaveForDiscard'));
  assert.ok(blocked.includes('shouldWarnOnDeliberateExit('), 'blocked dirty layout predicate used');
  assert.ok(/if \(decision === 'proceed'\)[\s\S]{0,220}flushOutgoingDesktopForSignOut\(\)/.test(logout), 'ordinary logout performs captured outgoing send');
  assert.ok(/if \(decision === 'discard'\)[\s\S]{0,220}suppressActiveLayoutSaveForDiscard\(\)[\s\S]{0,220}flushOutgoingDesktopForSignOut\(\)/.test(logout), 'discard logout suppresses send then logs out');
  assert.ok(logout.includes('closeLiveChannel()'));
  assert.ok(logout.includes("dispatch('logout')"));
  const settings = shell.slice(shell.indexOf('prepareAccountSwitch: async'), shell.indexOf('submitPrompt: (text, options)'));
  assert.ok(settings.includes('options?.deliberate === true'), 'only deliberate account switch prompts');
  assert.ok(settings.includes('openLayoutExitChoice('), 'deliberate switch uses shell modal choice');
  assert.ok(settings.includes("'account-switch-confirm'"), 'account-switch copy/kind');
  assert.ok(settings.includes('const authAtEntry = authenticated'));
  assert.ok(settings.includes('isCurrent: () => layoutSessionEpoch === sessionEpoch && authenticated === authAtEntry'), 'generation guard passed');
  assert.ok(settings.includes('throw new Error('), 'declined deliberate switch cancels before POST');
  const accounts = source('../src/lib/accounts.js');
  assert.ok(accounts.includes('prepareAccountSwitch({ deliberate: true })'));
  const switchSlice = accounts.slice(accounts.indexOf('export async function switchAccount'), accounts.indexOf('export async function signoutAccount'));
  assert.ok(switchSlice.indexOf('prepareAccountSwitch({ deliberate: true })') < switchSlice.indexOf("postJSON('/auth/accounts/switch'"), 'cancel throws before switch POST');
  const shellServices = source('../src/lib/shell-services.ts');
  assert.ok(shellServices.includes('prepareAccountSwitch(options: { deliberate?: boolean } = {})'));
  assert.ok(shellServices.includes('host().prepareAccountSwitch?.(options)'));
  const app = source('../src/App.svelte');
  const expired = app.slice(app.indexOf('function handleAuthExpired()'), app.indexOf('function isNoChoice'));
  assert.ok(expired.includes("authState = 'signed_out'"));
  assert.equal(expired.includes('prepareAccountSwitch'), false, 'forced expiry does not prompt/delay');
  assert.equal(expired.includes('layout'), false, 'forced expiry has no layout confirmation');
});

test('F6 desktop.js behavior: default driver is isDrivingSession, explicit true/false honored, keepalive threshold below/above 60k', async () => {
  const originalFetch = globalThis.fetch;
  const calls = [];
  globalThis.fetch = async (url, options) => {
    calls.push({ url, options });
    return { ok: true, status: 200, json: async () => ({ revision: R1 }) };
  };
  try {
    const small = state([win('a')], 'a');
    // Non-driving (no lease yet): default driver false; explicit true honored.
    await saveDesktopState(small, { expectedRevision: R0, keepalive: true });
    let body = JSON.parse(calls.at(-1).options.body);
    assert.equal(body.driver, false);
    assert.equal(calls.at(-1).options.headers['X-Choir-Driver'], 'false');
    assert.equal(body.expected_revision, R0);
    assert.equal(calls.at(-1).options.keepalive, true, 'small payload keepalive true');
    await saveDesktopState(small, { expectedRevision: R0, driver: true });
    body = JSON.parse(calls.at(-1).options.body);
    assert.equal(body.driver, true);
    assert.equal(calls.at(-1).options.headers['X-Choir-Driver'], 'true');
    // Driving lease: default driver true; explicit false honored.
    renewDriverLease();
    await saveDesktopState(small, { expectedRevision: R0 });
    body = JSON.parse(calls.at(-1).options.body);
    assert.equal(body.driver, true);
    assert.equal(calls.at(-1).options.headers['X-Choir-Driver'], 'true');
    await saveDesktopState(small, { expectedRevision: R0, driver: false });
    body = JSON.parse(calls.at(-1).options.body);
    assert.equal(body.driver, false);
    assert.equal(calls.at(-1).options.headers['X-Choir-Driver'], 'false');
    // Payload threshold: keepalive true only when body.length < 60_000.
    const big = state([win('a', { title: 'x'.repeat(61000) })], 'a');
    await saveDesktopState(big, { expectedRevision: R0, keepalive: true });
    assert.equal(calls.at(-1).options.keepalive, false, 'oversized payload falls back to non-keepalive');
    const multibyte = state([win('a', { title: '漢'.repeat(22000) })], 'a');
    await saveDesktopState(multibyte, { expectedRevision: R0, keepalive: true });
    const multiBody = calls.at(-1).options.body;
    assert.ok(multiBody.length < 60000, 'char length under 60k');
    assert.ok(new TextEncoder().encode(multiBody).length > 60000, 'UTF-8 byte length over 60k');
    assert.equal(calls.at(-1).options.keepalive, false, 'multibyte payload over 64KiB quota falls back non-keepalive');
    await saveDesktopState(small, { expectedRevision: R0, keepalive: false });
    assert.equal(calls.at(-1).options.keepalive, false);
  } finally {
    globalThis.fetch = originalFetch;
  }
  const desktopSource = source('../src/lib/desktop.js');
  assert.ok(desktopSource.includes('driver: isDrivingSession()'), 'computer-live-sync source contract kept');
  assert.ok(desktopSource.includes('const defaults = { driver: isDrivingSession() };'));
  assert.ok(desktopSource.includes('options.driver === undefined ? defaults.driver : options.driver === true'));
});

test('low fixes: bootstrap-failure retry reruns startup/handoff when bootLoadReady false; focus-only failed-boot save ignored', () => {
  const args = {
    authenticated: true,
    authenticatedStartupRunning: false,
    bootRestoreInFlight: false,
    bootRestoreCompleted: false,
    bootLoadReady: false,
    restoreRecovery: null,
    restoreRecoverySaving: false,
  };
  assert.equal(retryBootAction(args), 'start');
  assert.equal(retryBootAction({ ...args, bootLoadReady: true }), 'load');
  assert.equal(retryBootAction({ ...args, authenticatedStartupRunning: true }), 'ignore');
  assert.equal(retryBootAction({ ...args, bootRestoreInFlight: true }), 'ignore');
  assert.equal(retryBootAction({ ...args, bootRestoreCompleted: true }), 'ignore');
  assert.equal(retryBootAction({ ...args, authenticated: false }), 'ignore');
  assert.equal(retryBootAction({ ...args, restoreRecovery: { reason: 'many' } }), 'ignore');
  const baseline = state([win('a')], 'a');
  const focusOnly = state([win('a')], 'b');
  const moved = state([win('a', { geometry: { x: 99, y: 20, width: 500, height: 400 } })], 'a');
  const opened = state([win('a'), win('b')], 'b');
  assert.equal(shouldIgnoreBootLayoutSave({ layoutBootFailed: true, bootRestoreCompleted: false, baseline, current: focusOnly }), true);
  assert.equal(shouldIgnoreBootLayoutSave({ layoutBootFailed: true, bootRestoreCompleted: false, baseline, current: moved }), false);
  assert.equal(shouldIgnoreBootLayoutSave({ layoutBootFailed: true, bootRestoreCompleted: false, baseline, current: opened }), false);
  const iconMoved = { ...baseline, icon_positions: { settings: { x: 99, y: 99 } } };
  assert.equal(shouldIgnoreBootLayoutSave({ layoutBootFailed: true, bootRestoreCompleted: false, baseline, current: iconMoved }), false);
  assert.equal(shouldIgnoreBootLayoutSave({ layoutBootFailed: false, bootRestoreCompleted: false, baseline, current: focusOnly }), false);
  assert.equal(shouldIgnoreBootLayoutSave({ layoutBootFailed: true, bootRestoreCompleted: true, baseline, current: focusOnly }), false);
  const shell = source('../src/lib/Desktop.svelte');
  assert.ok(shell.includes('bootLoadReady'));
  assert.ok(shell.includes('shouldIgnoreBootLayoutSave('));
  const docs = source('../../docs/changes/2026-12-25-exact3-web-stage.md');
  assert.ok(docs.includes('lazy hydration') || docs.includes('lazy-hydration'));
  assert.ok(docs.includes('auth expiry') || docs.includes('session loss'));
});

test('source integration: single-flight slot shared by normal/keepalive/recovery, no abort on pagehide/hidden, keepalive-capable saves, panel only for notices', () => {
  const shell = source('../src/lib/Desktop.svelte');
  const saveFn = shell.slice(shell.indexOf('async function saveDesktopStateOnce'), shell.indexOf('async function persistDesktopState'));
  assert.ok(saveFn.includes('layoutSaveSlot.inFlight()'), 'single-flight slot guard in save');
  assert.ok(saveFn.includes('layoutSaveSlot.begin('), 'single-flight slot begins request');
  assert.ok(saveFn.includes('keepalive: true'), 'all layout saves keepalive-capable (desktop.js enforces threshold)');
  const keepalive = shell.slice(shell.indexOf('function flushPendingKeepaliveNow'), shell.indexOf('function handlePageHide'));
  assert.ok(keepalive.includes('canSendKeepalive('));
  assert.ok(keepalive.includes('layoutSaveSlot.inFlight()'), 'keepalive joins single-flight (skips second PUT)');
  assert.ok(keepalive.includes("saveDesktopStateOnce({ kind: 'keepalive'"), 'keepalive uses shared single-flight save path');
  assert.equal(keepalive.includes('abort('), false, 'keepalive does not abort outstanding save');
  assert.ok(shell.includes('flushPendingKeepaliveNow();'), 'pagehide/hidden/destroy call keepalive');
  assert.equal(shell.includes('abortActive: true'), false, 'pagehide no longer aborts active save');
  assert.equal(shell.includes('enqueueDesktopSave'), false, 'save queue replaced by single-flight slot');
  assert.ok(shell.includes('{#if layoutNoticeKind}'));
  assert.equal(shell.includes('{#if layoutNoticeKind || desktopLocalDirty}'), false);
  const guardFn = shell.slice(shell.indexOf('function remoteLiveGuard'), shell.indexOf('const remoteLayoutRefresh'));
  assert.ok(guardFn.includes('canApplyCleanLiveRemote('));
  assert.ok(guardFn.includes('layoutSaveSlot.inFlight()'));
  assert.equal(shell.includes('enqueueDesktopSave'), false);
});


test('pre-push confirm-discard suppresses put/aborts active save; ordinary saveable logout still sends; accepted reply clears stale notice even with later edits', () => {
  const shell = source('../src/lib/Desktop.svelte');
  const suppress = shell.slice(shell.indexOf('function suppressActiveLayoutSaveForDiscard'), shell.indexOf('function handleLocalDriverInput'));
  assert.ok(suppress.includes('allowUnload = true'), 'discard suppresses outgoing send');
  assert.ok(suppress.includes('layoutSaveEpoch += 1'), 'discard supersedes in-flight epoch');
  assert.ok(suppress.includes('activeDesktopSaveAbort?.abort()'), 'discard aborts active save');
  assert.ok(suppress.includes('layoutSaveSlot.clear()'), 'discard clears single-flight slot');
  const ordinaryLogout = shell.slice(shell.indexOf('function handleLogout()'), shell.indexOf('// The prompt bar'));
  assert.ok(ordinaryLogout.includes('flushOutgoingDesktopForSignOut();'), 'ordinary saveable logout still sends captured outgoing');
  assert.ok(/if \(decision === 'proceed'\)[\s\S]{0,220}flushOutgoingDesktopForSignOut\(\)/.test(ordinaryLogout));
  assert.ok(/if \(decision === 'discard'\)[\s\S]{0,220}suppressActiveLayoutSaveForDiscard\(\)/.test(ordinaryLogout));
  const switchFn = shell.slice(shell.indexOf('prepareAccountSwitch: async'), shell.indexOf('submitPrompt: (text, options)'));
  assert.ok(switchFn.includes('beginLayoutSwitchPrepare()'), 'switch sets reversible write fence');
  assert.ok(switchFn.includes('return { cancel:'), 'switch returns reversible cancel handle');
  assert.ok(switchFn.includes('if (!discard) {'), 'confirmed discard skips captured send/wait');
  assert.ok(switchFn.includes('sendCapturedOutgoingLayoutBestEffort();'), 'ordinary captured send kept');
  assert.ok(switchFn.includes('await waitForLayoutSaveToSettle(layoutSaveSlot, { timeoutMs: 750 })'), 'ordinary captured send bounded wait');
  assert.equal(switchFn.includes('forgetDesktopState()'), false, 'prepare switch keeps paired/owner until success/cancel');
  assert.equal(switchFn.includes('closeLiveChannel()'), false, 'prepare switch keeps live channel until success reload');
  assert.equal(switchFn.includes('desktopLocalDirty = false'), false, 'prepare switch does not discard dirty state');
  // Confirm-discard guard itself blocks outgoing send (allowUnload true) and active slot prevents send.
  assert.equal(canSendOutgoingDriverSave({
    stateLoaded: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    driving: true,
    dirty: true,
    base: base(R0),
    local: state([win('a'), win('new')], 'new'),
    allowUnload: true,
  }), false);
  // Accepted reply clears notice on any accepted driver reply, before dirty check (S2 later edits keep dirty/reschedule).
  const saveFn = shell.slice(shell.indexOf('async function saveDesktopStateOnce'), shell.indexOf('async function persistDesktopState'));
  const acceptedIdx = saveFn.indexOf('const acceptedRevision = acceptedSaveAdoption(');
  assert.ok(acceptedIdx >= 0);
  const acceptedBody = saveFn.slice(acceptedIdx);
  const clearIdx = acceptedBody.indexOf('if (!layoutUnavailable) clearLayoutNotice();');
  const dirtyIdx = acceptedBody.indexOf('shouldClearDirtyAfterAck(');
  assert.ok(clearIdx >= 0, 'accepted reply clears stale notice');
  assert.ok(dirtyIdx >= 0);
  assert.ok(clearIdx < dirtyIdx, 'notice clears before dirty/S2 reschedule branch');
});


test('Option A shell modal exit choice replaces custom overlay; ModalHost owns z-index/focus/Esc/backdrop/teardown', () => {
  const shell = source('../src/lib/Desktop.svelte');
  const choiceSource = source('../src/lib/LayoutExitChoice.svelte');
  const modalSource = source('../src/lib/modal.ts');
  const hostSource = source('../src/lib/ModalHost.svelte');
  assert.ok(shell.includes("import LayoutExitChoice from './LayoutExitChoice.svelte'"));
  assert.ok(shell.includes("import { closeModalFor, openModal } from './modal'"));
  assert.ok(shell.includes('openModal(LayoutExitChoice'));
  assert.ok(shell.includes('closeModalFor(LayoutExitChoice, undefined)'));
  // No custom overlay/state/z-index/focus code left in Desktop or layout-sync.
  for (const forbidden of ['layoutExitChoice', 'layoutChoiceState', 'createLayoutChoiceState', 'handleLayoutStay', 'handleLayoutConfirmSwitch', 'handleLayoutConfirmLogout', 'data-desktop-layout-choice', 'desktop-layout-choice']) {
    assert.equal(shell.includes(forbidden), false, `Desktop must not keep custom choice ${forbidden}`);
  }
  const layoutSync = source('../src/lib/desktop-layout-sync.js');
  assert.equal(layoutSync.includes('createLayoutChoiceState'), false, 'layout-sync has no custom choice state');
  assert.equal(shell.includes('{#if layoutExitChoice}'), false);
  assert.ok(shell.includes('{#if layoutNoticeKind}'), 'notices stay non-modal banner');
  // LayoutExitChoice modal ABI.
  assert.ok(choiceSource.includes('data-desktop-layout-choice'));
  assert.ok(choiceSource.includes('data-desktop-layout-choice-kind={kind}'));
  assert.ok(choiceSource.includes('data-desktop-layout-stay'));
  assert.ok(choiceSource.includes('data-modal-autofocus'));
  assert.ok(choiceSource.includes("close(undefined)"));
  assert.ok(choiceSource.includes("close('discard')"));
  assert.ok(choiceSource.includes('data-desktop-layout-confirm-logout'));
  assert.ok(choiceSource.includes('data-desktop-layout-confirm-switch'));
  assert.equal(choiceSource.includes('role="dialog"'), false, 'ModalHost owns dialog role');
  // Existing shell modal boundary: z-index above launcher/windows, focus trap/autofocus/Esc/backdrop/focus return/unmount close.
  assert.ok(modalSource.includes('export function closeModalFor(component: ComponentType, result?: unknown)'));
  assert.ok(modalSource.includes('if (!current || current.component !== component) return false;'));
  assert.ok(modalSource.includes('registerModalHost'));
  assert.ok(hostSource.includes('z-index: 2147482000'));
  assert.ok(hostSource.includes('data-modal-autofocus'));
  assert.ok(hostSource.includes("event.key === 'Escape'"));
  assert.ok(hostSource.includes('onBackdropPointerDown'));
  assert.ok(hostSource.includes('aria-modal="true"'));
  assert.ok(hostSource.includes('closeModal(undefined)'));
  // Generation/teardown closes our modal only, and increments session epoch.
  const clearBound = shell.slice(shell.indexOf('function clearBoundPendingAndPairedState'), shell.indexOf('function enterPublicDesktop'));
  assert.ok(clearBound.includes('closeLayoutExitChoice()'));
  assert.ok(clearBound.includes('layoutSessionEpoch += 1'));
  const startFn = shell.slice(shell.indexOf('async function startAuthenticatedDesktop'), shell.indexOf('let boundOwnerId'));
  assert.ok(startFn.includes('closeLayoutExitChoice()'));
  assert.ok(startFn.includes('layoutSessionEpoch += 1'));
  const destroy = shell.slice(shell.indexOf('onDestroy(() =>'), shell.indexOf('</script>'));
  assert.ok(destroy.includes('closeLayoutExitChoice()'));
  assert.ok(destroy.includes('layoutSessionEpoch += 1'));
});

test('B1 bounded wait, generation abort, timeout reason, and neutral copy', async () => {
  // Clean settle before timeout -> proceed without showing choice.
  {
    const slot = createLayoutSaveSlot();
    const d = deferred();
    slot.begin({ kind: 'normal', base: base(R0), state: state([win('a')]), promise: d.promise });
    let opened = 0;
    const timer = fakeTimer();
    const decision = waitAndDecideDeliberateExit({
      slot,
      isBlocked: () => false,
      openChoice: () => { opened += 1; return Promise.resolve(false); },
      waitOptions: { timeoutMs: 750, setTimeoutFn: timer.setTimeoutFn, clearTimeoutFn: timer.clearTimeoutFn },
    });
    await Promise.resolve();
    assert.equal(slot.inFlight(), true);
    d.resolve({ revision: R1 });
    await d.promise;
    assert.equal(await decision, 'proceed');
    assert.equal(opened, 0);
    assert.equal(timer.calls, 1);
  }
  // Generation changed before wait -> aborted, openChoice never called.
  {
    const slot = createLayoutSaveSlot();
    let opened = 0;
    const decision = await waitAndDecideDeliberateExit({
      slot,
      isBlocked: () => true,
      isCurrent: () => false,
      openChoice: () => { opened += 1; return Promise.resolve(false); },
    });
    assert.equal(decision, 'aborted');
    assert.equal(opened, 0);
  }
  // Generation changed while waiting -> aborted after wait, openChoice never called.
  {
    const slot = createLayoutSaveSlot();
    const d = deferred();
    slot.begin({ kind: 'normal', base: base(R0), state: state([win('a')]), promise: d.promise });
    let alive = true;
    let opened = 0;
    const timer = fakeTimer();
    const decision = waitAndDecideDeliberateExit({
      slot,
      isBlocked: () => true,
      isCurrent: () => alive,
      openChoice: () => { opened += 1; return Promise.resolve(true); },
      waitOptions: { timeoutMs: 750, setTimeoutFn: timer.setTimeoutFn, clearTimeoutFn: timer.clearTimeoutFn },
    });
    alive = false;
    d.resolve({ revision: R1 });
    assert.equal(await decision, 'aborted');
    assert.equal(opened, 0);
  }
  // Blocked dirty -> choice opens; Stay -> stay; Confirm -> discard.
  for (const expected of ['stay', 'discard']) {
    const slot = createLayoutSaveSlot();
    const d = deferred();
    slot.begin({ kind: 'normal', base: base(R0), state: state([win('a')]), promise: d.promise });
    let reasonSeen = '';
    const timer = fakeTimer();
    const decision = waitAndDecideDeliberateExit({
      slot,
      isBlocked: () => true,
      isCurrent: () => true,
      openChoice: (reason) => { reasonSeen = reason; return Promise.resolve(expected === 'discard'); },
      waitOptions: { timeoutMs: 750, setTimeoutFn: timer.setTimeoutFn, clearTimeoutFn: timer.clearTimeoutFn },
    });
    d.reject({ status: 500 });
    await d.promise.catch(() => undefined);
    await new Promise((r) => setTimeout(r, 0));
    assert.equal(await decision, expected);
    assert.equal(reasonSeen, 'blocked');
  }
  // Hung network timeout -> neutral reason 'timeout' while save stays active; Stay keeps save; late generation abort wins.
  {
    const slot = createLayoutSaveSlot();
    const hung = deferred();
    slot.begin({ kind: 'normal', base: base(R0), state: state([win('a')]), promise: hung.promise });
    let reasonSeen = '';
    const timer = fakeTimer();
    const decision = waitAndDecideDeliberateExit({
      slot,
      isBlocked: () => false,
      isCurrent: () => true,
      openChoice: (reason) => { reasonSeen = reason; return Promise.resolve(false); },
      waitOptions: { timeoutMs: 750, setTimeoutFn: timer.setTimeoutFn, clearTimeoutFn: timer.clearTimeoutFn },
    });
    await Promise.resolve();
    assert.equal(timer.fired, false);
    timer.fire();
    await new Promise((r) => setTimeout(r, 0));
    assert.equal(reasonSeen, 'timeout');
    assert.equal(await decision, 'stay');
    assert.equal(slot.inFlight(), true, 'Stay keeps the active save');
  }
  {
    const slot = createLayoutSaveSlot();
    const hung = deferred();
    slot.begin({ kind: 'normal', base: base(R0), state: state([win('a')]), promise: hung.promise });
    let alive = true;
    let opened = 0;
    const timer = fakeTimer();
    const decision = waitAndDecideDeliberateExit({
      slot,
      isBlocked: () => true,
      isCurrent: () => alive,
      openChoice: () => { opened += 1; return Promise.resolve(true); },
      waitOptions: { timeoutMs: 750, setTimeoutFn: timer.setTimeoutFn, clearTimeoutFn: timer.clearTimeoutFn },
    });
    alive = false;
    timer.fire();
    assert.equal(await decision, 'aborted');
    assert.equal(opened, 0);
  }
  const shell = source('../src/lib/Desktop.svelte');
  assert.ok(shell.includes('isCurrent: () => layoutSessionEpoch === sessionEpoch && authenticated === authAtEntry'), 'switch passes entry-auth generation guard');
  assert.ok(shell.includes('isCurrent: () => layoutSessionEpoch === sessionEpoch && authenticated'), 'logout passes generation guard');
  assert.ok(shell.includes("reason === 'timeout'"), 'timeout copy selected separately');
  assert.ok(shell.includes('A desktop layout save is still in progress and your latest layout may not be saved'), 'neutral timeout copy');
  assert.ok(shell.includes('layoutSessionEpoch += 1'), 'session generation increments on teardown/reset');
  const loadFinally = shell.slice(shell.indexOf('if (bootRestoreRunId === runId) {'), shell.indexOf('function visibleRestoredWindows'));
  // check all matching finally blocks include fence guard
  assert.ok(shell.includes('if (!layoutFenceBlocked()) allowUnload = false;'), 'loadDesktopState finally preserves fence allowUnload');
  assert.ok(shell.includes('function retryBootRestore() {'));
  assert.ok(shell.includes('if (layoutFenceBlocked()) return Promise.resolve(false);'));
  assert.ok(shell.includes('if (layoutFenceBlocked()) return;'), 'driver input retry guarded by fence');
});

test('B2 reversible prepare-switch fence and cancel handle restore saving/live on failed switch without destroying state', () => {
  const accounts = source('../src/lib/accounts.js');
  const switchSlice = accounts.slice(accounts.indexOf('export async function switchAccount'), accounts.indexOf('export async function signoutAccount'));
  assert.ok(switchSlice.includes('performAccountSwitchAction({'));
  assert.ok(switchSlice.includes('prepare: () => prepareAccountSwitch({ deliberate: true })'));
  assert.ok(switchSlice.indexOf('prepareAccountSwitch({ deliberate: true })') < switchSlice.indexOf("postJSON('/auth/accounts/switch'"));
  const signoutSlice = accounts.slice(accounts.indexOf('export async function signoutAccount'), accounts.indexOf('export async function logoutAllAccounts'));
  assert.ok(signoutSlice.includes('performAccountSwitchAction({'));
  assert.ok(signoutSlice.includes('prepare: () => prepareAccountSwitch({ deliberate: true })'));
  assert.ok(signoutSlice.includes("postJSON('/auth/accounts/switch'"), 'next-account switch failure stays inside helper');
  const logoutAllSlice = accounts.slice(accounts.indexOf('export async function logoutAllAccounts'), accounts.indexOf('export async function logoutOne') > 0 ? accounts.indexOf('export async function logoutOne') : accounts.length);
  assert.ok(logoutAllSlice.includes('performAccountSwitchAction({'));
  assert.ok(logoutAllSlice.includes('prepare: () => prepareAccountSwitch({ deliberate: true })'));
  const helper = accounts.slice(accounts.indexOf('export async function performAccountSwitchAction'), accounts.indexOf('export async function switchAccount'));
  assert.ok(helper.includes('if (cancelCalled) return;'), 'cancel guarded once');
  assert.ok(helper.includes('prepared?.cancel?.()'));
  assert.ok(helper.includes('throw err;'), 'original AccountError rethrown');
  assert.equal(accounts.includes('accountSwitchFailed'), false, 'no new failure hook added');
  const shellServices = source('../src/lib/shell-services.ts');
  assert.ok(shellServices.includes('prepareAccountSwitch?(options?: { deliberate?: boolean }): Promise<{ cancel?: () => void } | void> | { cancel?: () => void } | void;'));
  assert.ok(shellServices.includes('export async function prepareAccountSwitch(options: { deliberate?: boolean } = {}): Promise<{ cancel?: () => void } | void>'));
  assert.ok(shellServices.includes('return host().prepareAccountSwitch?.(options);'));
  assert.equal(shellServices.includes('accountSwitchFailed'), false);
  const shell = source('../src/lib/Desktop.svelte');
  assert.ok(shell.includes('layoutSwitchPreparing'), 'write fence exists');
  const prepare = shell.slice(shell.indexOf('prepareAccountSwitch: async'), shell.indexOf('submitPrompt: (text, options)'));
  assert.ok(prepare.includes('beginLayoutSwitchPrepare()'), 'prepare sets fence');
  assert.ok(prepare.includes('return { cancel:'), 'prepare returns cancel handle');
  assert.equal(prepare.includes('forgetDesktopState()'), false, 'prepare keeps paired base/owner');
  assert.equal(prepare.includes('closeLiveChannel()'), false, 'prepare keeps live channel');
  assert.equal(prepare.includes('desktopLocalDirty = false'), false, 'prepare does not discard dirty state');
  const sendCaptured = shell.slice(shell.indexOf('function sendCapturedOutgoingLayoutBestEffort'), shell.indexOf('function handleRemoteDesktopStateUpdate'));
  assert.ok(sendCaptured.includes('saveDesktopState('), 'captured outgoing direct save');
  assert.ok(sendCaptured.includes('adoptDesktopState(local, accepted)'), 'accepted captured send adopts sent state+revision');
  assert.ok(sendCaptured.includes('shouldClearDirtyAfterAck('), 'clears dirty only when UI equals sent');
  assert.equal(sendCaptured.includes('forgetDesktopState'), false);
  assert.equal(sendCaptured.includes('closeLiveChannel'), false);
  const cancel = shell.slice(shell.indexOf('function cancelLayoutSwitchPrepare'), shell.indexOf('function handleRemoteDesktopStateUpdate'));
  assert.ok(cancel.includes('layoutSwitchPreparing = false'));
  const guard = shell.slice(shell.indexOf('function layoutFenceBlocked'), shell.indexOf('function handleRemoteDesktopStateUpdate'));
  assert.ok(guard.includes('layoutSwitchPreparing'));
  const liveFn = shell.slice(shell.indexOf('function handleRemoteDesktopStateUpdate'), shell.indexOf('function retryBootRestore'));
  assert.ok(liveFn.includes('if (layoutFenceBlocked()) {'), 'live events observed/ignored while switch fence');
  // Fence blocks save scheduling/persist/save/live guard.
  const schedule = shell.slice(shell.indexOf('function scheduleSave()'), shell.indexOf('let activeDesktopSaveAbort'));
  assert.ok(schedule.includes('if (layoutFenceBlocked()) return;'));
  assert.ok(schedule.indexOf('desktopLocalDirty = true;') < schedule.indexOf('if (layoutFenceBlocked()) return;'), 'dirty marked before fence return');
  const persist = shell.slice(shell.indexOf('async function persistDesktopState'), shell.indexOf('// ---- Auto-save on store changes'));
  assert.ok(persist.includes('if (layoutFenceBlocked()) return;'));
  const saveFn = shell.slice(shell.indexOf('async function saveDesktopStateOnce'), shell.indexOf('async function persistDesktopState'));
  assert.ok(saveFn.includes('if (layoutFenceBlocked())'), 'saveDesktopStateOnce blocked by fence');
  const mergeFn = shell.slice(shell.indexOf('function mergeRemoteDesktopSharedState'), shell.indexOf('function windowUiFromServer'));
  assert.ok(mergeFn.includes('remoteLayoutRefresh.trigger()'));
  const liveGuard = shell.slice(shell.indexOf('function remoteLiveGuard'), shell.indexOf('const remoteLayoutRefresh'));
  assert.ok(liveGuard.includes('layoutFenceBlocked()'), 'clean live apply blocked by fence');
});

test('M2 trailing single-flight GET: serial order, one trailing refetch coalesces bursts, older response never applied after newer', async () => {
  const calls = [];
  const d1 = deferred();
  const d2 = deferred();
  const applied = [];
  const runner = createTrailingSingleFlight({
    run: () => {
      const call = calls.length + 1;
      calls.push(call);
      return call === 1 ? d1.promise : d2.promise;
    },
    apply: (value, seq) => { applied.push({ value, seq }); },
  });
  const p1 = runner.trigger();
  const p2 = runner.trigger();
  const p3 = runner.trigger();
  assert.equal(calls.length, 1, 'only one GET in flight');
  assert.equal(runner.trailing(), true, 'burst coalesced into one trailing refetch');
  d1.resolve('older');
  await Promise.resolve();
  assert.equal(calls.length, 2, 'trailing refetch starts after first completes');
  assert.deepEqual(applied, [{ value: 'older', seq: 1 }]);
  d2.resolve('newer');
  await Promise.all([p1, p2, p3]);
  assert.deepEqual(applied, [{ value: 'older', seq: 1 }, { value: 'newer', seq: 2 }]);
  assert.equal(calls.length, 2);
  assert.equal(runner.inFlight(), false);
  const shell = source('../src/lib/Desktop.svelte');
  assert.ok(shell.includes('createTrailingSingleFlight('), 'Desktop live refresh uses trailing single-flight');
  const mergeFn = shell.slice(shell.indexOf('function mergeRemoteDesktopSharedState'), shell.indexOf('function windowUiFromServer'));
  assert.ok(mergeFn.includes('remoteLayoutRefresh.trigger()'));
});

test('low fixes: unconfirmed keepalive guard, persistWindowSet refuses in-flight before mutating, pointerdown-only failed-boot retry, remote event during save flag', () => {
  const B0 = base(R0);
  assert.equal(canSendKeepalive({
    authenticated: true,
    stateLoaded: true,
    boundOwnerId: 'u',
    currentUserId: 'u',
    driving: true,
    dirty: true,
    restoreRecovery: null,
    restoreRecoverySaving: false,
    pairedBase: B0,
    writesEnabled: true,
    conflict: false,
    unavailable: false,
    allowUnload: false,
    unconfirmed: true,
  }), false);
  const shell = source('../src/lib/Desktop.svelte');
  const persistSet = shell.slice(shell.indexOf('async function persistWindowSet'), shell.indexOf('async function persistRecoveredWindows'));
  const inFlightIdx = persistSet.indexOf('layoutSaveSlot.inFlight()');
  const setWindowsIdx = persistSet.indexOf('setWindows(nextWindows');
  assert.ok(inFlightIdx >= 0 && setWindowsIdx >= 0 && inFlightIdx < setWindowsIdx, 'persistWindowSet refuses before mutating windows');
  const input = shell.slice(shell.indexOf('function handleLocalDriverInput'), shell.indexOf('const DRIVER_INPUT_EVENTS'));
  assert.ok(input.includes("event?.type === 'pointerdown'"), 'failed-boot input retry only on pointerdown');
  assert.ok(input.includes('event.repeat !== true'), 'failed-boot input retry ignores key repeat');
  assert.ok(shell.includes('remoteLayoutEventDuringSave'), 'remote layout event during own save tracked');
  const live = shell.slice(shell.indexOf('function handleRemoteDesktopStateUpdate'), shell.indexOf('function retryBootRestore'));
  assert.ok(live.includes('layoutSaveSlot.inFlight()'));
  assert.ok(live.includes('remoteLayoutEventDuringSave = true'));
  const saveFn = shell.slice(shell.indexOf('async function saveDesktopStateOnce'), shell.indexOf('async function persistDesktopState'));
  assert.ok(saveFn.includes('remoteLayoutEventDuringSave'), 'accepted reply reconciles remote event after own save');
  assert.ok(saveFn.includes('mergeRemoteDesktopSharedState()'), 'clean accepted save triggers trailing clean refetch');
});


test('pre-push fixes: discard switch aborts before fence, captured failure/cancel restore, logout idempotent, account action cancel once', async () => {
  // Captured failure predicate ignores allowUnload fence and requires same epoch/auth/bound/dirty/base.
  const failureArgs = { epochMatches: true, authenticated: true, boundOwnerId: 'u', currentUserId: 'u', dirty: true, baseUnchanged: true };
  assert.equal(shouldMarkCapturedOutgoingFailure(failureArgs), true);
  assert.equal(shouldMarkCapturedOutgoingFailure({ ...failureArgs, epochMatches: false }), false);
  assert.equal(shouldMarkCapturedOutgoingFailure({ ...failureArgs, authenticated: false }), false);
  assert.equal(shouldMarkCapturedOutgoingFailure({ ...failureArgs, boundOwnerId: '' }), false);
  assert.equal(shouldMarkCapturedOutgoingFailure({ ...failureArgs, currentUserId: 'other' }), false);
  assert.equal(shouldMarkCapturedOutgoingFailure({ ...failureArgs, dirty: false }), false);
  assert.equal(shouldMarkCapturedOutgoingFailure({ ...failureArgs, baseUnchanged: false }), false);
  // Cancel reconciliation after fence: remote event + dirty -> conflict; clean event -> refetch; dirty idle -> schedule.
  assert.equal(decideSwitchCancelReconcile({ dirty: true, remoteEvent: true }), 'conflict');
  assert.equal(decideSwitchCancelReconcile({ dirty: false, remoteEvent: true }), 'refetch');
  assert.equal(decideSwitchCancelReconcile({ dirty: true, inFlight: false }), 'schedule');
  assert.equal(decideSwitchCancelReconcile({ dirty: true, inFlight: true }), 'none');
  assert.equal(decideSwitchCancelReconcile({ dirty: true, unconfirmed: true }), 'none');
  assert.equal(decideSwitchCancelReconcile({ dirty: true, conflict: true }), 'none');
  assert.equal(decideSwitchCancelReconcile({ dirty: false }), 'none');
  const shell = source('../src/lib/Desktop.svelte');
  // 1) confirmed discard suppresses active save before fence/prepare return.
  const prepare = shell.slice(shell.indexOf('prepareAccountSwitch: async'), shell.indexOf('submitPrompt: (text, options)'));
  assert.ok(/if \(decision === 'discard'\) \{[\s\S]{0,120}suppressActiveLayoutSaveForDiscard\(\);/.test(prepare), 'discard aborts/epoch/clears slot');
  assert.ok(prepare.indexOf("if (decision === 'discard')") < prepare.indexOf('beginLayoutSwitchPrepare()'), 'discard suppression before prepare fence');
  // 2) captured failure marks unconfirmed (even with fence allowUnload) and cancel reconciles.
  const captured = shell.slice(shell.indexOf('function sendCapturedOutgoingLayoutBestEffort'), shell.indexOf('function handleRemoteDesktopStateUpdate'));
  assert.ok(captured.includes('markCapturedOutgoingFailure(epoch, base)'), 'captured reply failure marks unconfirmed');
  assert.ok(captured.includes('handleCapturedOutgoingError(epoch, base, err)'), 'captured catch classifies error');
  assert.ok(captured.includes('else if (!layoutSwitchPreparing && !layoutConflict && !layoutUnavailable)'), 'accepted captured send with S2 dirty schedules after fence clears');
  assert.ok(captured.includes('scheduleSave();'));
  const markCaptured = shell.slice(shell.indexOf('function markCapturedOutgoingFailure'), shell.indexOf('function sendCapturedOutgoingLayoutBestEffort'));
  assert.ok(markCaptured.includes('shouldMarkCapturedOutgoingFailure('));
  assert.ok(markCaptured.includes('layoutUnconfirmed = true'));
  assert.ok(markCaptured.includes("setLayoutNotice('unconfirmed'"));
  assert.ok(markCaptured.includes('handleCapturedOutgoingError('), 'captured errors classify like normal saves');
  for (const needle of ["dispatch('authexpired')", "kindErr === 'conflict'", "kindErr === 'refused'", 'setLayoutNotice(\'conflict\'', 'setLayoutNotice(\'unavailable\'']) {
    assert.ok(markCaptured.includes(needle), `captured classification includes ${needle}`);
  }
  const cancel = shell.slice(shell.indexOf('function cancelLayoutSwitchPrepare'), shell.indexOf('function sendCapturedOutgoingLayoutBestEffort'));
  assert.ok(cancel.includes('layoutSwitchActivePrepareId !== id) return;'), 'cancel idempotent once per prepare id');
  assert.ok(cancel.includes('layoutSwitchActivePrepareId = 0;'));
  assert.ok(cancel.includes('decideSwitchCancelReconcile('));
  assert.ok(cancel.includes("action === 'conflict'"));
  assert.ok(cancel.includes("action === 'refetch'"));
  assert.ok(cancel.includes("action === 'schedule'"));
  assert.ok(cancel.includes('discardRequested'), 'cancel receives discardRequested flag');
  assert.ok(cancel.includes('Account switch failed after discard'), 'discardRequested failed switch shows unconfirmed notice');
  assert.equal(cancel.slice(cancel.indexOf('if (discardRequested && desktopLocalDirty)'), cancel.indexOf('const action = decideSwitchCancelReconcile')).includes('scheduleSave'), false, 'discardRequested failed switch does not auto-save');
  const prepareWait = shell.slice(shell.indexOf('prepareAccountSwitch: async'), shell.indexOf('submitPrompt: (text, options)'));
  assert.ok(prepareWait.includes('await waitForLayoutSaveToSettle(layoutSaveSlot, { timeoutMs: 750 })'), 'captured send bounded wait before return/POST');
  assert.ok(prepareWait.includes('if (!discard) {'), 'discard skips captured send/wait');
  assert.ok(prepareWait.includes('cancelLayoutSwitchPrepare(prepareId);'), 'generation change during wait cancels fence');
  const live = shell.slice(shell.indexOf('function handleRemoteDesktopStateUpdate'), shell.indexOf('function retryBootRestore'));
  assert.ok(live.includes('remoteLayoutEventDuringFence = true'), 'remote layout event during fence tracked');
  // 3) duplicate deliberate logout guarded by in-flight promise.
  const logout = shell.slice(shell.indexOf('function handleLogout()'), shell.indexOf('// The prompt bar'));
  assert.ok(logout.includes('if (logoutRunPromise) return;'), 'duplicate logout ignored while pending');
  assert.ok(logout.includes('runLogout().finally('));
  assert.ok(logout.includes('logoutRunPromise = run;'));
  assert.ok(logout.includes('if (logoutRunPromise === run) logoutRunPromise = null;'));
  // 4) actual account action helper behavior with deferred post rejection: cancel called exactly once before rethrow.
  const postDeferred = deferred();
  const original = new Error('member_signed_out');
  let cancelCount = 0;
  const run = performAccountSwitchAction({
    prepare: async () => ({ cancel: () => { cancelCount += 1; } }),
    post: () => postDeferred.promise,
  });
  await Promise.resolve();
  assert.equal(cancelCount, 0);
  postDeferred.reject(original);
  await assert.rejects(() => run, (err) => err === original);
  assert.equal(cancelCount, 1, 'prepared cancel called once on POST failure');
  let successCancel = 0;
  const value = await performAccountSwitchAction({
    prepare: async () => ({ cancel: () => { successCancel += 1; } }),
    post: async () => 'data',
    after: (data) => `${data}!`,
  });
  assert.equal(value, 'data!');
  assert.equal(successCancel, 0);
  let afterCancel = 0;
  const afterError = new Error('next switch failed');
  await assert.rejects(() => performAccountSwitchAction({
    prepare: async () => ({ cancel: () => { afterCancel += 1; } }),
    post: async () => ({ next_user_id: 'b' }),
    after: async () => { throw afterError; },
  }), (err) => err === afterError);
  assert.equal(afterCancel, 1, 'after-step failure also cancels once');
  const accounts = source('../src/lib/accounts.js');
  assert.ok(accounts.includes('export async function performAccountSwitchAction'));
  assert.ok(accounts.includes('if (cancelCalled) return;'));
});


test('stale live GET base check: exact token compare; missing token never matches; change drops and refetches', () => {
  assert.equal(shouldApplyLiveRemoteBase({ startedRevision: R0, currentRevision: R0 }), true);
  assert.equal(shouldApplyLiveRemoteBase({ startedRevision: R0, currentRevision: R1 }), false);
  assert.equal(shouldApplyLiveRemoteBase({ startedRevision: R0, currentRevision: '' }), false);
  assert.equal(shouldApplyLiveRemoteBase({ startedRevision: '', currentRevision: R0 }), false);
  assert.equal(shouldApplyLiveRemoteBase({ startedRevision: '', currentRevision: '' }), true, 'both missing revision (old server read-only) still applies live updates');
  assert.equal(shouldApplyLiveRemoteBase({ startedRevision: '  ' + R0 + ' ', currentRevision: R0 }), true);
  const shell = source('../src/lib/Desktop.svelte');
  const live = shell.slice(shell.indexOf('const remoteLayoutRefresh = createTrailingSingleFlight'), shell.indexOf('function mergeRemoteDesktopSharedState'));
  assert.ok(live.includes('const startedRevision = validRevisionToken(desktopStateSnapshot()?.revision)'));
  assert.ok(live.includes('shouldApplyLiveRemoteBase({ startedRevision: result.startedRevision, currentRevision })'));
  assert.ok(live.includes('void remoteLayoutRefresh.trigger();'), 'base change requests trailing refetch');
  assert.ok(live.includes('if (!remoteLiveGuard()) return;'), 'guard checked before fetch and apply');
});

test('pre-push Option A guards: schedule dirty before fence; load finally fence allowUnload; boot retry fence; neutral timeout; discardRequested cancel', () => {
  const shell = source('../src/lib/Desktop.svelte');
  const schedule = shell.slice(shell.indexOf('function scheduleSave()'), shell.indexOf('let activeDesktopSaveAbort'));
  assert.ok(schedule.indexOf('if (!isDrivingSession()) return;') < schedule.indexOf('desktopLocalDirty = true;'));
  assert.ok(schedule.indexOf('desktopLocalDirty = true;') < schedule.indexOf('if (layoutFenceBlocked()) return;'));
  assert.ok(schedule.includes('shouldIgnoreBootLayoutSave('), 'focus-only failed-boot guard preserved before dirty');
  assert.ok(shell.includes('if (!layoutFenceBlocked()) allowUnload = false;'), 'load finally does not clear fence allowUnload');
  assert.ok(shell.includes('function retryBootRestore() {'));
  assert.ok(shell.includes('if (layoutFenceBlocked()) return Promise.resolve(false);'));
  assert.ok(shell.includes('if (layoutFenceBlocked()) return;'), 'driver input fence guard');
  assert.ok(shell.includes("reason === 'timeout'"), 'timeout copy branch');
  assert.ok(shell.includes('A desktop layout save is still in progress and your latest layout may not be saved'));
  const cancel = shell.slice(shell.indexOf('function cancelLayoutSwitchPrepare'), shell.indexOf('function markCapturedOutgoingFailure'));
  assert.ok(cancel.includes('{ discardRequested = false } = {}'));
  assert.ok(cancel.includes('if (discardRequested && desktopLocalDirty)'));
  assert.ok(cancel.includes("setLayoutNotice('unconfirmed'"));
  assert.ok(cancel.includes('return;'));
  assert.equal(cancel.slice(cancel.indexOf('if (discardRequested'), cancel.indexOf('const action =')).includes('scheduleSave'), false, 'no automatic PUT after discard failed switch');
  const prepare = shell.slice(shell.indexOf('prepareAccountSwitch: async'), shell.indexOf('submitPrompt: (text, options)'));
  assert.ok(prepare.includes('await waitForLayoutSaveToSettle(layoutSaveSlot, { timeoutMs: 750 })'));
  assert.ok(prepare.includes("if (decision === 'aborted') throw new Error('Account switch cancelled: session changed')"));
  assert.ok(prepare.includes('cancelLayoutSwitchPrepare(prepareId);\n          throw new Error'), 'generation change during captured wait cancels fence');
  assert.ok(prepare.includes('const authAtEntry = authenticated'), 'entry auth captured for handover');
  assert.ok(prepare.includes('layoutSessionEpoch !== sessionEpoch || authenticated !== authAtEntry'), 'post-wait checks entry auth (handover safe)');
  const cancelFn = shell.slice(shell.indexOf('function cancelLayoutSwitchPrepare'), shell.indexOf('function markCapturedOutgoingFailure'));
  assert.ok(cancelFn.includes('if (layoutConflict || layoutUnavailable) return;'), 'discardRequested keeps real conflict/unavailable notice');
  assert.ok(prepare.includes('cancel: () => cancelLayoutSwitchPrepare(prepareId, { discardRequested: discard })'));
  const logout = shell.slice(shell.indexOf('async function runLogout'), shell.indexOf('// The prompt bar'));
  assert.ok(logout.includes("if (decision === 'proceed')"));
  assert.ok(logout.includes("if (decision === 'discard')"));
  assert.ok(logout.includes('suppressActiveLayoutSaveForDiscard()'));
  assert.ok(logout.includes('isCurrent: () => layoutSessionEpoch === sessionEpoch && authenticated'));
  const app = source('../src/App.svelte');
  const expired = app.slice(app.indexOf('function handleAuthExpired()'), app.indexOf('function isNoChoice'));
  assert.equal(expired.includes('openModal'), false);
  assert.equal(expired.includes('prepareAccountSwitch'), false);
});
