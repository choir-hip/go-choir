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
  remoteOwnerMatches,
  samePairedBase,
  shouldClearDirtyAfterAck,
  shouldMarkKeepaliveUnconfirmed,
  shouldWarnBeforeUnload,
  validRevisionToken,
} from '../src/lib/desktop-layout-sync.js';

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
    unavailable: false,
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
    inFlight: true,
    localState: S1,
    sentState: S1,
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
    unavailable: false,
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
  const mergeFn = shell.slice(shell.indexOf('function mergeRemoteDesktopSharedState'), shell.indexOf('function windowUiFromServer'));
  assert.ok(mergeFn.includes('canApplyCleanLiveRemote('), 'clean live remote apply guard used');
  assert.ok(mergeFn.includes('enqueueDesktopSave(async () =>'), 'live remote apply serialized through queue');
  assert.equal(mergeFn.includes('mergeDesktopConflict'), false);
  assert.equal(mergeFn.includes('mergeLiveDesktop'), false);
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
  assert.ok(saveFn.includes("kind === 'conflict'"), '409 conflict branch exists');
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
  assert.ok(shell.includes("kind === 'refused'"), '400/428 refusal branch exists');
  assert.ok(shell.includes("kind === 'unknown'"), '5xx/timeout unknown branch exists');
  assert.ok(shell.includes('data-desktop-layout-notice'), 'non-modal notice exists');
  assert.ok(shell.includes('data-desktop-layout-retry'), 'explicit retry control exists');
  assert.ok(shell.includes('data-desktop-layout-reload'), 'explicit reload control exists');
});

test('T6 hide/pagehide while S1 pending with no S2: keepalive allowed and sends latest state with paired token', () => {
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
    inFlight: true,
    localState: S1,
    sentState: S1,
  };
  assert.equal(canSendKeepalive(args), true, 'keepalive not skipped because local equals in-flight sent state');
  assert.equal(canSendKeepalive({ ...args, driving: false }), false);
  assert.equal(canSendKeepalive({ ...args, dirty: false }), false);
  assert.equal(canSendKeepalive({ ...args, boundOwnerId: '', currentUserId: 'u' }), false);
  assert.equal(canSendKeepalive({ ...args, currentUserId: 'other' }), false);
  assert.equal(canSendKeepalive({ ...args, restoreRecovery: { reason: 'many' } }), false);
  assert.equal(canSendKeepalive({ ...args, restoreRecoverySaving: true }), false);
  assert.equal(canSendKeepalive({ ...args, writesEnabled: false }), false);
  assert.equal(canSendKeepalive({ ...args, unavailable: true }), false);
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
  const shell = source('../src/lib/Desktop.svelte');
  const keepalive = shell.slice(shell.indexOf('function flushPendingKeepaliveNow'), shell.indexOf('function handlePageHide'));
  assert.ok(keepalive.includes('canSendKeepalive('), 'keepalive uses pure guard');
  assert.ok(keepalive.includes('readDesktopStateForSave()'), 'keepalive sends latest full local state');
  assert.ok(keepalive.includes('expectedRevision: revision'), 'keepalive sends paired revision token');
  assert.ok(keepalive.includes('acceptedSaveAdoption('), 'keepalive reply adopts only with unchanged captured base');
  assert.ok(keepalive.includes('shouldClearDirtyAfterAck('), 'keepalive clears dirty only when UI equals sent state');
  assert.ok(keepalive.includes('markKeepaliveUnconfirmed(epoch, base)'), 'keepalive failure/unknown marks unconfirmed');
  assert.equal((keepalive.match(/markKeepaliveUnconfirmed\(epoch, base\)/g) || []).length >= 2, true, 'both accepted-null and catch paths mark unconfirmed');
  const markFn = shell.slice(shell.indexOf('function markKeepaliveUnconfirmed'), shell.indexOf('function flushPendingKeepaliveNow'));
  assert.ok(markFn.includes('shouldMarkKeepaliveUnconfirmed('));
  assert.ok(markFn.includes('layoutUnconfirmed = true'));
  assert.ok(markFn.includes("setLayoutNotice('unconfirmed'"));
  assert.equal(markFn.includes('desktopLocalDirty = false'), false, 'unconfirmed keepalive failure keeps dirty');
  assert.ok(shell.includes('flushPendingKeepaliveNow({ abortActive: true })'), 'pagehide aborts active save');
  assert.ok(shell.includes('flushPendingKeepaliveNow({ abortActive: false })'), 'hidden does not abort active save');
});

test('T7 hide/pagehide while S1 pending and S2 edit: keepalive sends S2; matching S1 ACK never clears S2 dirty', () => {
  const B0 = base(R0);
  const S1 = state([win('a'), win('w')], 'w');
  const S2 = state([win('a'), win('w', { geometry: { x: 88, y: 20, width: 500, height: 400 } })], 'w');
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
    inFlight: true,
    localState: S2,
    sentState: S1,
  }), true);
  assert.equal(shouldClearDirtyAfterAck({ sentState: S1, currentState: S2 }), false);
  assert.equal(shouldClearDirtyAfterAck({ sentState: S2, currentState: S2 }), true);
  // A matching ACK for S1 adopts S1+R1 as paired base but leaves S2 dirty.
  const accepted = acceptedSaveAdoption({
    capturedBase: B0,
    currentBase: B0,
    driver: true,
    expectedRevision: R0,
    reply: { revision: R1 },
  });
  assert.equal(accepted, R1);
  assert.equal(shouldClearDirtyAfterAck({ sentState: S1, currentState: S2 }), false);
  const shell = source('../src/lib/Desktop.svelte');
  const saveFn = shell.slice(shell.indexOf('async function saveDesktopStateOnce'), shell.indexOf('async function persistDesktopState'));
  assert.ok(saveFn.includes('adoptDesktopState(localState, acceptedRevision)'), 'accepted reply pairs SENT state with new revision');
  assert.ok(saveFn.includes('shouldClearDirtyAfterAck({ sentState: localState, currentState:'), 'dirty clears only when current UI equals sent state');
  assert.ok(saveFn.includes('scheduleSave();'), 'later edits schedule next save against new base');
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
  assert.ok(retryFn.includes('canRetryBoot('), 'retryBootRestore guarded by canRetryBoot');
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
  const mergeFn = shell.slice(shell.indexOf('function mergeRemoteDesktopSharedState'), shell.indexOf('function windowUiFromServer'));
  assert.ok(mergeFn.includes('applyRemoteLayoutDirect('), 'clean live remote applies remote directly in place');
  assert.equal(mergeFn.includes('mergeDesktopConflict'), false);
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
