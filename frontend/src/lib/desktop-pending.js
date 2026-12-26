// Pure durable pending-save snapshot, guards, and save-reply decisions for the
// legacy Web desktop. Entries are per owner + desktop + tab/page:
//   choir.desktopPending.v1:<ownerId>:<desktopId>:<pageId>
// Each record: { ownerId, desktopId, pageId, base:{ revision, state }, local, at }.
// Storage is injected so this runs under Node tests; storage failures are no-ops.
// Pending writes happen ONLY for a real unsaved edit while authenticated and
// bound to the current owner, never on signed-out/preview/recovery pages.

import { fromServerState, mergeDesktopConflict, saveStatesEqual, toServerState } from './desktop-merge.js';

export const DESKTOP_PENDING_KEY = 'choir.desktopPending.v1';

function enc(part) {
  return encodeURIComponent(typeof part === 'string' ? part : String(part ?? ''));
}

export function pendingScopePrefix(ownerId, desktopId = 'primary') {
  return `${DESKTOP_PENDING_KEY}:${enc(ownerId)}:${enc(desktopId)}:`;
}

export function pendingEntryKey(ownerId, desktopId = 'primary', pageId = '') {
  return `${pendingScopePrefix(ownerId, desktopId)}${enc(pageId)}`;
}

function validState(value) {
  return !!value && typeof value === 'object' && Array.isArray(value.windows);
}

function validBase(base) {
  return !!base && typeof base === 'object'
    && typeof base.revision === 'string' && base.revision.trim() !== ''
    && validState(base.state);
}

export function isValidPendingDesktopSave(pending) {
  return !!pending
    && typeof pending === 'object'
    && typeof pending.ownerId === 'string' && pending.ownerId !== ''
    && typeof pending.desktopId === 'string' && pending.desktopId !== ''
    && typeof pending.pageId === 'string'
    && validBase(pending.base)
    && validState(pending.local)
    && (pending.sent === undefined || typeof pending.sent === 'boolean')
    && typeof pending.at === 'number' && Number.isFinite(pending.at);
}

export function makePendingDesktopSave({ ownerId, desktopId = 'primary', pageId = '', base, local, at = Date.now(), sent = false }) {
  const pending = { ownerId, desktopId, pageId, base, local, at, sent: sent === true };
  return isValidPendingDesktopSave(pending) ? pending : null;
}

export function readPendingDesktopSave(storage, key = DESKTOP_PENDING_KEY) {
  try {
    if (!storage || typeof storage.getItem !== 'function') return null;
    const raw = storage.getItem(key);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    return isValidPendingDesktopSave(parsed) ? parsed : null;
  } catch (_err) {
    return null;
  }
}

export function writePendingDesktopSave(storage, key, pending) {
  try {
    if (!storage || typeof storage.setItem !== 'function') return false;
    if (!isValidPendingDesktopSave(pending)) return false;
    storage.setItem(key, JSON.stringify(pending));
    return true;
  } catch (_err) {
    return false;
  }
}

function storageKeys(storage) {
  const keys = [];
  try {
    if (!storage) return keys;
    if (typeof storage.length === 'number' && typeof storage.key === 'function') {
      for (let i = 0; i < storage.length; i += 1) {
        const key = storage.key(i);
        if (typeof key === 'string') keys.push(key);
      }
      return keys;
    }
    if (typeof storage.keys === 'function') return [...storage.keys()];
  } catch (_err) { /* ignore */ }
  return keys;
}

/** Pending entries for the bound owner/desktop, ordered by `at`; mismatch/invalid scoped entries are removed. */
export function listPendingDesktopSaves(storage, ownerId, desktopId = 'primary', { removeMismatches = true } = {}) {
  if (!storage || typeof ownerId !== 'string' || ownerId === '') return [];
  const prefix = pendingScopePrefix(ownerId, desktopId);
  const out = [];
  for (const key of storageKeys(storage)) {
    if (typeof key !== 'string' || !key.startsWith(prefix)) continue;
    let raw = null;
    let parsed = null;
    try {
      raw = storage.getItem(key);
      parsed = raw ? JSON.parse(raw) : null;
    } catch (_err) {
      parsed = null;
    }
    if (!isValidPendingDesktopSave(parsed) || parsed.ownerId !== ownerId || parsed.desktopId !== desktopId) {
      if (removeMismatches) {
        try { storage.removeItem(key); } catch (_err) { /* ignore */ }
      }
      continue;
    }
    out.push({ key, raw, pending: parsed });
  }
  out.sort((a, b) => a.pending.at - b.pending.at || a.key.localeCompare(b.key));
  return out;
}

/** Clear only the exact consumed records (compare stored JSON; never a newer snapshot or another tab's edit). */
export function clearConsumedPendingDesktopSaves(storage, consumed = []) {
  if (!storage || typeof storage.getItem !== 'function' || typeof storage.removeItem !== 'function') return 0;
  let cleared = 0;
  for (const item of consumed) {
    if (!item || typeof item.key !== 'string' || typeof item.raw !== 'string') continue;
    try {
      if (storage.getItem(item.key) === item.raw) {
        storage.removeItem(item.key);
        cleared += 1;
      }
    } catch (_err) { /* ignore */ }
  }
  return cleared;
}

export function shouldWritePendingDesktopSave({
  authenticated,
  stateLoaded,
  boundOwnerId,
  currentUserId,
  base,
  local,
  dirty,
  driving,
  restoreRecovery,
  restoreRecoverySaving,
}) {
  if (authenticated !== true || stateLoaded !== true) return false;
  if (restoreRecovery || restoreRecoverySaving) return false;
  if (dirty !== true || driving !== true) return false;
  if (typeof boundOwnerId !== 'string' || boundOwnerId === '') return false;
  if (typeof currentUserId !== 'string' || currentUserId !== boundOwnerId) return false;
  if (!validBase(base) || !validState(local)) return false;
  return !saveStatesEqual(base.state, local);
}

/** Verify a fetched remote owner_id: require a valid bound/current identity; missing remote owner is only trusted then. */
export function remoteOwnerMatches({ remoteOwnerId, boundOwnerId, currentUserId }) {
  if (typeof boundOwnerId !== 'string' || boundOwnerId === '') return false;
  if (typeof currentUserId !== 'string' || currentUserId !== boundOwnerId) return false;
  const remote = typeof remoteOwnerId === 'string' ? remoteOwnerId.trim() : '';
  if (remote === '') return true;
  return remote === boundOwnerId;
}

/** Sign-out/account-switch direct captured save is allowed only for a real dirty driving edit outside recovery. */
export function canSendOutgoingDriverSave({
  stateLoaded,
  restoreRecovery,
  restoreRecoverySaving,
  driving,
  dirty,
  base,
  local,
}) {
  if (stateLoaded !== true || restoreRecovery || restoreRecoverySaving) return false;
  if (driving !== true || dirty !== true) return false;
  if (!validBase(base) || !validState(local)) return false;
  if (typeof base.revision !== 'string' || base.revision.trim() === '') return false;
  return !saveStatesEqual(base.state, local);
}

/** Mark the own pending record sent when a driver/keepalive request is dispatched.
 * When `base` is supplied, only mark when the pending base state matches the state
 * actually sent (refreshing its revision to the sent base revision); otherwise
 * leave it unsent so recovery applies its base->local intent. Exact raw update. */
export function markPendingDesktopSaveSent(storage, key, { base } = {}) {
  try {
    if (!storage || typeof storage.getItem !== 'function' || typeof storage.setItem !== 'function') return null;
    const raw = storage.getItem(key);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    if (!isValidPendingDesktopSave(parsed)) return null;
    if (base && typeof base === 'object' && validBase(base)) {
      if (!saveStatesEqual(parsed.base.state, base.state)) return null;
      parsed.base = { revision: base.revision, state: parsed.base.state };
    }
    parsed.sent = true;
    const nextRaw = JSON.stringify(parsed);
    storage.setItem(key, nextRaw);
    return { key, raw: nextRaw, pending: parsed };
  } catch (_err) {
    return null;
  }
}

/** Refresh the own pending record's base revision after an accepted save when its
 * base state matches the accepted state (edits made during the save keep their
 * base = in-flight sent state, now paired with the accepted revision). */
export function updatePendingDesktopBaseRevision(storage, key, { state, revision } = {}) {
  try {
    if (!storage || typeof storage.getItem !== 'function' || typeof storage.setItem !== 'function') return null;
    if (!validState(state) || typeof revision !== 'string' || revision.trim() === '') return null;
    const raw = storage.getItem(key);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    if (!isValidPendingDesktopSave(parsed)) return null;
    if (!saveStatesEqual(parsed.base.state, state)) return null;
    parsed.base = { revision: revision.trim(), state: parsed.base.state };
    const nextRaw = JSON.stringify(parsed);
    storage.setItem(key, nextRaw);
    return { key, raw: nextRaw, pending: parsed };
  } catch (_err) {
    return null;
  }
}

/** Effective pending base while a save is in flight: the in-flight sent state with
 * the paired base revision (or last accepted revision); otherwise the paired base. */
export function effectivePendingBaseState({ pairedBase, inflightSentState, lastAcceptedRevision = '' } = {}) {
  if (inflightSentState && validState(inflightSentState)) {
    const revision = (pairedBase && typeof pairedBase.revision === 'string' && pairedBase.revision.trim() !== '')
      ? pairedBase.revision
      : (typeof lastAcceptedRevision === 'string' ? lastAcceptedRevision.trim() : '');
    if (revision === '') return null;
    return { revision, state: inflightSentState };
  }
  return pairedBase || null;
}

/** Partition pending entries against the fetched remote state.
 * - remote already equals pending.local: consumed (clear, no apply).
 * - pending.sent && remote.revision !== pending.base.revision: remote advanced
 *   during the sent request; drop stale local intent (consumed, no apply).
 * - pending.sent && remote.revision === pending.base.revision: request did not
 *   accept; apply local intent.
 * - !pending.sent: apply local intent normally. */
export function partitionPendingDesktopSaves(entries = [], remoteState) {
  const apply = [];
  const consumed = [];
  const dropped = [];
  const remoteRevision = typeof remoteState?.revision === 'string' ? remoteState.revision.trim() : '';
  for (const entry of Array.isArray(entries) ? entries : []) {
    const pending = entry && entry.pending ? entry.pending : entry;
    if (!isValidPendingDesktopSave(pending)) continue;
    if (saveStatesEqual(remoteState, pending.local)) {
      consumed.push(entry);
      continue;
    }
    if (pending.sent === true && remoteRevision !== pending.base.revision) {
      consumed.push(entry);
      dropped.push(entry);
      continue;
    }
    apply.push(entry);
  }
  return { apply, consumed, dropped };
}

export function mergePendingDesktopSavesOntoRemote(entries = [], remoteState) {
  const { apply } = partitionPendingDesktopSaves(entries, remoteState);
  let merged = fromServerState(remoteState);
  for (const entry of apply) {
    const pending = entry && entry.pending ? entry.pending : entry;
    if (!isValidPendingDesktopSave(pending)) continue;
    merged = mergeDesktopConflict(fromServerState(pending.base.state), fromServerState(pending.local), merged);
  }
  return merged;
}

/** Pure pending recovery gate: disabled on signed-out pages and during restore recovery. */
export function canRecoverPendingDesktopSave({
  authenticated,
  stateLoaded,
  boundOwnerId,
  currentUserId,
  restoreRecovery,
  restoreRecoverySaving,
  entries = [],
}) {
  if (authenticated !== true) return false;
  if (restoreRecovery || restoreRecoverySaving) return false;
  if (typeof boundOwnerId !== 'string' || boundOwnerId === '') return false;
  if (typeof currentUserId !== 'string' || currentUserId !== boundOwnerId) return false;
  return Array.isArray(entries) && entries.length > 0;
}

/** Accepted driver reply: driver true, nonempty returned revision, and revision advanced past expected. */
export function acceptedDriverSaveRevision({ driver, expectedRevision, reply }) {
  if (driver !== true) return null;
  const rev = typeof reply?.revision === 'string' ? reply.revision.trim() : '';
  if (rev === '' || rev === expectedRevision) return null;
  return rev;
}

export function samePairedBase(left, right) {
  return !!left && !!right
    && left.revision === right.revision
    && saveStatesEqual(left.state, right.state);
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

/** On visibility visible, retry when pending records remain and guards allow recovery. */
export function shouldRetryPendingOnVisible({
  authenticated,
  stateLoaded,
  boundOwnerId,
  currentUserId,
  restoreRecovery,
  restoreRecoverySaving,
  entries = [],
}) {
  if (stateLoaded !== true) return false;
  return canRecoverPendingDesktopSave({
    authenticated,
    stateLoaded,
    boundOwnerId,
    currentUserId,
    restoreRecovery,
    restoreRecoverySaving,
    entries,
  });
}

export function pendingRecoveryDiffersFromRemote(entries, remoteState) {
  const merged = mergePendingDesktopSavesOntoRemote(entries, remoteState);
  return !saveStatesEqual(toServerState(merged), remoteState);
}
