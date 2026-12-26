/**
 * Desktop state API client for the go-choir desktop shell.
 *
 * Communicates with the desktop state API through the same-origin proxy
 * routes only:
 *   GET  /api/desktop/state  — fetch persisted desktop state
 *   PUT  /api/desktop/state  — save desktop state
 *
 * All requests use cookie-backed auth via fetchWithRenewal so that:
 *   - expired access tokens are silently renewed before retry
 *   - the desktop never falls back to guest auth mid-operation
 *
 * Desktop state is persisted server-side so that restore works across
 * fresh browser contexts for the same user (VAL-DESKTOP-007).
 */

import { fetchWithRenewal, AuthRequiredError } from './auth.js';
import { currentDeviceId, currentSessionId, currentViewportProfile, isDrivingSession } from './live-events.js';

let pairedState = null;

function revisionToken(raw) {
  return typeof raw === 'string' && raw.trim() !== '' ? raw.trim() : '';
}

function cloneServerState(state) {
  if (!state || typeof state !== 'object') return null;
  const windows = Array.isArray(state.windows) ? JSON.parse(JSON.stringify(state.windows)) : [];
  return { ...state, windows };
}

/** Adopt a server state together with its revision token at the moment the UI applies it. */
export function adoptDesktopState(state, revision) {
  const snapshot = cloneServerState(state);
  if (!snapshot) return null;
  const token = typeof revision === 'string' ? revision.trim() : revisionToken(snapshot.revision);
  pairedState = { revision: token, state: snapshot };
  return { revision: token, state: cloneServerState(snapshot) };
}

/** The opaque revision token paired with the currently adopted server state. */
export function desktopStateRevision() {
  return pairedState ? pairedState.revision : '';
}

/** The adopted server state together with its paired revision token. */
export function desktopStateSnapshot() {
  return pairedState ? { revision: pairedState.revision, state: cloneServerState(pairedState.state) } : null;
}

/** Clear the paired base (sign-out / account switch / auth loss). */
export function forgetDesktopState() {
  pairedState = null;
}

// ---------------------------------------------------------------------------
// Desktop state fetch
// ---------------------------------------------------------------------------

/**
 * Fetches the persisted desktop state for the current authenticated user.
 *
 * Returns the full desktop state including open windows, active window,
 * geometry, and app context. If no state exists, the server returns an
 * empty default state.
 *
 * @returns {Promise<{owner_id: string, windows: Array, active_window_id: string, updated_at: string}>}
 * @throws {AuthRequiredError} If auth renewal fails.
 */
export async function fetchDesktopState() {
  const res = await fetchWithRenewal('/api/desktop/state', {
    method: 'GET',
    headers: {
      'X-Choir-Device': currentDeviceId(),
      'X-Choir-Session': currentSessionId(),
      'X-Choir-Viewport': currentViewportProfile(),
    },
  });

  if (!res.ok) {
    const err = await res.json().catch(() => ({}));
    const error = new Error(err.error || `Desktop state fetch failed (${res.status})`);
    error.status = res.status;
    error.code = res.status === 409 ? 'desktop_state_conflict' : 'desktop_state_fetch_failed';
    throw error;
  }

  // Caller adopts this state+revision only when it applies it to the UI (no
  // microtask gap where a save could read a newer token with an older state).
  return res.json();
}

// ---------------------------------------------------------------------------
// Desktop state save
// ---------------------------------------------------------------------------

/**
 * Saves the desktop state for the current authenticated user.
 *
 * The state is persisted server-side and survives fresh browser contexts
 * (VAL-DESKTOP-007). Includes window identities, geometry, mode, active
 * window, and app context.
 *
 * @param {object} state - The desktop state to save.
 * @param {Array} state.windows - Open windows.
 * @param {string} [state.active_window_id] - Currently focused window ID.
 * @param {object} [options] - Fetch behavior options.
 * @param {boolean} [options.keepalive] - Allow browser lifecycle flushes.
 * @returns {Promise<{ok: boolean, updated_at: string}>}
 * @throws {AuthRequiredError} If auth renewal fails.
 */
export async function saveDesktopState(state, options = {}) {
  if (typeof options.expectedRevision !== 'string') {
    throw new Error('expectedRevision is required');
  }
  const expectedRevision = options.expectedRevision;
  const defaults = { driver: isDrivingSession() };
  const driver = options.driver === undefined ? defaults.driver : options.driver === true;
  const windows = state.windows;
  const activeWindowId = state.active_window_id || '';
  const body = JSON.stringify({
    windows,
    active_window_id: activeWindowId,
    driver,
    expected_revision: expectedRevision,
  });
  let bodyBytes = body.length;
  try {
    if (typeof TextEncoder !== 'undefined') bodyBytes = new TextEncoder().encode(body).length;
  } catch (_err) {
    bodyBytes = body.length;
  }
  const res = await fetchWithRenewal('/api/desktop/state', {
    method: 'PUT',
    headers: {
      'Content-Type': 'application/json',
      'X-Choir-Device': currentDeviceId(),
      'X-Choir-Session': currentSessionId(),
      'X-Choir-Viewport': currentViewportProfile(),
      'X-Choir-Driver': driver ? 'true' : 'false',
    },
    keepalive: options.keepalive === true && bodyBytes < 60_000,
    ...(options.signal ? { signal: options.signal } : {}),
    body,
  });

  if (!res.ok) {
    const err = await res.json().catch(() => ({}));
    const error = new Error(err.error || `Desktop state save failed (${res.status})`);
    error.status = res.status;
    error.code = res.status === 409 ? 'desktop_state_conflict' : 'desktop_state_save_failed';
    throw error;
  }

  // The caller adopts the accepted state+returned revision only when its
  // captured base is still current and the driver reply advanced the token.
  return res.json().catch(() => ({}));
}
