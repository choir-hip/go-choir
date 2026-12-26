// Pure guards and reply decisions for the legacy Web desktop layout sync.
// Option 1: single-writer, server-authoritative window layout only. No durable
// pending engine, no three-way auto-merge, and no inference of acceptance from
// remote revision equality/inequality. Runs under Node tests and the browser.

import { saveStatesEqual, sameWindowLayout } from './desktop-merge.js';

function validState(value) {
  return !!value && typeof value === 'object' && Array.isArray(value.windows);
}

/** A revision token is a nonempty string; missing/blank is not a token. */
export function validRevisionToken(revision) {
  return typeof revision === 'string' && revision.trim() !== '' ? revision.trim() : '';
}

function validPairedBase(base) {
  return !!base
    && typeof base === 'object'
    && validRevisionToken(base.revision) !== ''
    && validState(base.state);
}

/** Verify a fetched remote owner_id: require a valid bound/current identity; missing remote owner is only trusted then. */
export function remoteOwnerMatches({ remoteOwnerId, boundOwnerId, currentUserId }) {
  if (typeof boundOwnerId !== 'string' || boundOwnerId === '') return false;
  if (typeof currentUserId !== 'string' || currentUserId !== boundOwnerId) return false;
  const remote = typeof remoteOwnerId === 'string' ? remoteOwnerId.trim() : '';
  if (remote === '') return true;
  return remote === boundOwnerId;
}

export function samePairedBase(left, right) {
  return validPairedBase(left) && validPairedBase(right)
    && validRevisionToken(left.revision) === validRevisionToken(right.revision)
    && saveStatesEqual(left.state, right.state);
}

/** Accepted driver reply: driver true, nonempty returned revision, and revision advanced past expected. */
export function acceptedDriverSaveRevision({ driver, expectedRevision, reply }) {
  if (driver !== true) return null;
  const rev = validRevisionToken(reply?.revision);
  const expected = validRevisionToken(expectedRevision);
  if (rev === '' || rev === expected) return null;
  return rev;
}

/**
 * Adopt a save reply only when its captured base is still the current paired base
 * (same revision+state) AND the driver request returned a new, nonempty revision.
 * Returns the accepted revision string or null (do not adopt/clear on null).
 */
export function acceptedSaveAdoption({ capturedBase, currentBase, driver, expectedRevision, reply }) {
  if (!samePairedBase(capturedBase, currentBase)) return null;
  return acceptedDriverSaveRevision({ driver, expectedRevision, reply });
}

/** Sign-out/account-switch direct captured save is allowed only for a real dirty driving edit outside recovery,
 * and never when layout is in conflict/unavailable or explicit discard/unload suppression is active. */
export function canSendOutgoingDriverSave({
  stateLoaded,
  restoreRecovery,
  restoreRecoverySaving,
  driving,
  dirty,
  base,
  local,
  conflict,
  unavailable,
  allowUnload = false,
}) {
  if (allowUnload === true) return false;
  if (stateLoaded !== true || restoreRecovery || restoreRecoverySaving) return false;
  if (conflict === true || unavailable === true) return false;
  if (driving !== true || dirty !== true) return false;
  if (!validPairedBase(base) || !validState(local)) return false;
  return !saveStatesEqual(base.state, local);
}

/** Browser beforeunload warning only when a valid paired token/writes are enabled. */
export function shouldWarnBeforeUnload({ dirty, writesEnabled, hasValidPairedToken, allowUnload = false } = {}) {
  if (allowUnload === true) return false;
  if (dirty !== true) return false;
  if (writesEnabled !== true) return false;
  if (hasValidPairedToken !== true) return false;
  return true;
}

/** Best-effort keepalive guard: verified owner, driver, dirty, non-recovery, valid paired token, not conflict/unavailable. */
export function canSendKeepalive({
  authenticated,
  stateLoaded,
  boundOwnerId,
  currentUserId,
  driving,
  dirty,
  restoreRecovery,
  restoreRecoverySaving,
  pairedBase,
  writesEnabled,
  conflict,
  unavailable,
  allowUnload = false,
} = {}) {
  if (authenticated !== true || stateLoaded !== true) return false;
  if (allowUnload === true) return false;
  if (restoreRecovery || restoreRecoverySaving) return false;
  if (driving !== true || dirty !== true) return false;
  if (typeof boundOwnerId !== 'string' || boundOwnerId === '') return false;
  if (typeof currentUserId !== 'string' || currentUserId !== boundOwnerId) return false;
  if (!validPairedBase(pairedBase)) return false;
  if (writesEnabled !== true) return false;
  if (conflict === true || unavailable === true) return false;
  return true;
}

/** Automatic debounced save guard: valid paired state, driver, dirty, non-recovery, no conflict/unavailable/unconfirmed block. */
export function canAutoSave({
  authenticated,
  stateLoaded,
  driving,
  dirty,
  restoreRecovery,
  restoreRecoverySaving,
  pairedBase,
  writesEnabled,
  conflict,
  unavailable,
  unconfirmed,
} = {}) {
  if (authenticated !== true || stateLoaded !== true) return false;
  if (restoreRecovery || restoreRecoverySaving) return false;
  if (driving !== true || dirty !== true) return false;
  if (!validPairedBase(pairedBase)) return false;
  if (writesEnabled !== true) return false;
  if (conflict === true || unavailable === true || unconfirmed === true) return false;
  return true;
}

/** Classify a save failure: auth, conflict (409), refused (400/428/other 4xx), or unknown (5xx/timeout/network/missing status). */
export function classifySaveError(err) {
  if (err?.name === 'AuthRequiredError') return 'auth';
  const status = Number(err?.status);
  if (Number.isFinite(status) && status > 0) {
    if (status === 401) return 'auth';
    if (status === 409) return 'conflict';
    if (status >= 400 && status < 500) return 'refused';
    if (status >= 500) return 'unknown';
  }
  return 'unknown';
}

/** Boot retry guard: never fetch before startup stabilization or while a boot/retry is already active. */
export function canRetryBoot({
  authenticated,
  authenticatedStartupRunning,
  bootRestoreInFlight,
  bootRestoreCompleted,
  restoreRecovery,
  restoreRecoverySaving,
} = {}) {
  if (authenticated !== true) return false;
  if (authenticatedStartupRunning === true) return false;
  if (bootRestoreInFlight === true) return false;
  if (bootRestoreCompleted === true) return false;
  if (restoreRecovery || restoreRecoverySaving) return false;
  return true;
}

/** Clean live remote apply guard: never fetch/merge while dirty/in-flight/conflict/unavailable/recovery. */
export function canApplyCleanLiveRemote({
  bootRestoreCompleted,
  dirty,
  inFlight,
  conflict,
  restoreRecovery,
  restoreRecoverySaving,
  ownerMatches,
} = {}) {
  if (bootRestoreCompleted !== true) return false;
  if (dirty === true || inFlight === true) return false;
  if (conflict === true) return false;
  if (restoreRecovery || restoreRecoverySaving) return false;
  if (ownerMatches !== true) return false;
  return true;
}

/** Hidden/pagehide keepalive failure marks unconfirmed only when the tab still owns
 * the same dirty layout and paired base, is authenticated/bound, and not discarding. */
export function shouldMarkKeepaliveUnconfirmed({
  epochMatches,
  allowUnload = false,
  authenticated,
  boundOwnerId,
  currentUserId,
  dirty,
  baseUnchanged,
} = {}) {
  if (epochMatches !== true) return false;
  if (allowUnload === true) return false;
  if (authenticated !== true) return false;
  if (typeof boundOwnerId !== 'string' || boundOwnerId === '') return false;
  if (typeof currentUserId !== 'string' || currentUserId !== boundOwnerId) return false;
  if (dirty !== true) return false;
  if (baseUnchanged !== true) return false;
  return true;
}

/** Clear dirty after an ACK only when the current UI still equals the sent state. */
export function shouldClearDirtyAfterAck({ sentState, currentState } = {}) {
  if (!validState(sentState) || !validState(currentState)) return false;
  return saveStatesEqual(sentState, currentState);
}


/** One single-flight layout save slot shared by normal/explicit/keepalive/recovery saves.
 * Never starts a second request while one is outstanding; callers coalesce later edits in memory. */
export function createLayoutSaveSlot() {
  let active = null;
  return {
    inFlight() { return active !== null; },
    active() { return active; },
    begin({ kind, base, state, promise } = {}) {
      if (active !== null) return null;
      const entry = { kind: kind || 'normal', base, state, promise, settled: false };
      active = entry;
      Promise.resolve(promise).then(
        () => { entry.settled = true; if (active === entry) active = null; },
        () => { entry.settled = true; if (active === entry) active = null; },
      );
      return entry;
    },
    clear() { active = null; },
  };
}

/** Bootstrap-failure retry action: rerun startup/handoff until bootLoadReady, then retry boot load. */
export function retryBootAction({
  authenticated,
  authenticatedStartupRunning,
  bootRestoreInFlight,
  bootRestoreCompleted,
  bootLoadReady,
  restoreRecovery,
  restoreRecoverySaving,
} = {}) {
  if (!canRetryBoot({
    authenticated,
    authenticatedStartupRunning,
    bootRestoreInFlight,
    bootRestoreCompleted,
    restoreRecovery,
    restoreRecoverySaving,
  })) return 'ignore';
  return bootLoadReady === true ? 'load' : 'start';
}

/** While a first boot fetch has failed, focus-only changes (same windows) must not mark dirty/save. */
export function shouldIgnoreBootLayoutSave({
  layoutBootFailed,
  bootRestoreCompleted,
  baseline,
  current,
} = {}) {
  if (layoutBootFailed !== true || bootRestoreCompleted === true) return false;
  if (!baseline || !current) return false;
  return sameWindowLayout(baseline, current);
}

/** Deliberate logout/account-switch warning only for dirty layout that cannot be saved/confirmed. */
export function shouldWarnOnDeliberateExit({
  dirty,
  unconfirmed,
  conflict,
  unavailable,
  bootFailed,
  inFlight,
  hasValidPairedBase,
} = {}) {
  if (dirty !== true) return false;
  if (unconfirmed === true || conflict === true || unavailable === true) return true;
  if (bootFailed === true || inFlight === true || hasValidPairedBase !== true) return true;
  return false;
}
