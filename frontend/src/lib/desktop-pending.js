// Pure durable pending-save snapshot for the legacy Web desktop pagehide path.
// Stored per user (caller scopes the key via scopedKey) in localStorage:
//   { base: { revision, state }, local: <save state>, at: <ms> }
// Storage is injected so this runs under Node tests; any storage failure is a
// no-op and the caller keeps its in-memory queue/recovery behavior.

export const DESKTOP_PENDING_KEY = 'choir.desktopPending.v1';

function validState(value) {
  return !!value && typeof value === 'object' && Array.isArray(value.windows);
}

export function isValidPendingDesktopSave(pending) {
  return !!pending
    && typeof pending === 'object'
    && !!pending.base && typeof pending.base === 'object'
    && typeof pending.base.revision === 'string'
    && validState(pending.base.state)
    && validState(pending.local)
    && typeof pending.at === 'number';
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

export function clearPendingDesktopSave(storage, key = DESKTOP_PENDING_KEY) {
  try {
    if (!storage || typeof storage.removeItem !== 'function') return false;
    storage.removeItem(key);
    return true;
  } catch (_err) {
    return false;
  }
}

export function makePendingDesktopSave(base, local, at = Date.now()) {
  if (!base || typeof base !== 'object' || typeof base.revision !== 'string' || !validState(base.state)) return null;
  if (!validState(local)) return null;
  return { base: { revision: base.revision, state: base.state }, local, at };
}
