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

let latestRevision = '';
let latestRemoteState = null;

function revisionToken(raw) {
  return typeof raw === 'string' && raw.trim() !== '' ? raw.trim() : '';
}

function recordDesktopState(state, revision) {
  latestRevision = revision;
  latestRemoteState = state && typeof state === 'object' ? state : null;
}

/** The opaque revision token paired with the last fetched/successfully saved server desktop state. */
export function desktopStateRevision() {
  return latestRevision;
}

/** The last fetched/successfully saved server state together with its revision token. */
export function desktopStateSnapshot() {
  return latestRemoteState ? { revision: latestRevision, state: latestRemoteState } : null;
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

  const state = await res.json();
  recordDesktopState(state, revisionToken(state?.revision));
  return state;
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
  const expectedRevision = typeof options.expectedRevision === 'string'
    ? options.expectedRevision
    : latestRevision;
  const windows = state.windows;
  const activeWindowId = state.active_window_id || '';
  const body = JSON.stringify({
    windows,
    active_window_id: activeWindowId,
    driver: isDrivingSession(),
    expected_revision: expectedRevision,
  });
  const res = await fetchWithRenewal('/api/desktop/state', {
    method: 'PUT',
    headers: {
      'Content-Type': 'application/json',
      'X-Choir-Device': currentDeviceId(),
      'X-Choir-Session': currentSessionId(),
      'X-Choir-Viewport': currentViewportProfile(),
      'X-Choir-Driver': isDrivingSession() ? 'true' : 'false',
    },
    keepalive: options.keepalive === true && body.length < 60_000,
    body,
  });

  if (!res.ok) {
    const err = await res.json().catch(() => ({}));
    const error = new Error(err.error || `Desktop state save failed (${res.status})`);
    error.status = res.status;
    error.code = res.status === 409 ? 'desktop_state_conflict' : 'desktop_state_save_failed';
    throw error;
  }

  const result = await res.json().catch(() => ({}));
  const returnedRevision = revisionToken(result?.revision);
  recordDesktopState(
    { windows, active_window_id: activeWindowId },
    returnedRevision || expectedRevision,
  );
  return result;
}
