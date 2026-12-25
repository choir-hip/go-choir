// The public landing page's one Exact frame, the Autoradio line and the way the
// two meet the browser's history. Pure helpers: node --test runs them
// (frontend/tests/landing-embed.test.mjs).
//
// One frame of /exact/ serves the desktop section and the Autoradio section.
// It is created lazily: when the desktop section or the Autoradio section nears
// the view, or when Play or Open is pressed. On a slow machine (slow-host.js)
// it waits for a press or for the person to reach the desktop section itself.
// Growing it to the window changes only CSS (position: fixed) and pushes the
// app's own address; the iframe is never moved in the document, so it never
// reloads and sound plays on. A reload at that address opens /exact/ alone.

/** The address the app opens at for the desktop: the logged-out home, Autopaper. */
export const EMBED_FRAME_SRC = '/exact/?page=paper/front';

/** The address the app opens at for Autoradio: the app root under /exact/. */
export const EMBED_AUTORADIO_SRC = '/exact/';

/** What the one line says when /exact/ does not answer. */
export const EMBED_ERROR_TEXT = 'The app could not open here.';

/** What the one line says when Play is pressed against an /exact/ build without the landing hook. */
export const EMBED_NO_HOOK_TEXT = 'Open Autoradio to listen.';

/** Check a loaded frame's choirWeb bridge: an older /exact/ build without `press` still works
 * when opened (only `href` is required); `hasPress` gates the landing Play/Pause hook. */
export function inspectEmbedBridge(bridge) {
  const ok = !!bridge && typeof bridge === 'object' && typeof bridge.href === 'function';
  return { ok, hasPress: ok && typeof bridge.press === 'function' };
}

/** Whether this trigger creates the frame. `trigger` is one of `autoradio-near`, `desktop-near`,
 * `desktop-reached` (the section itself is in view), `play`, `open`. */
export function shouldCreateFrame({ slow = false, trigger = '' } = {}) {
  if (trigger === 'play' || trigger === 'open' || trigger === 'desktop-reached') return true;
  if (trigger === 'desktop-near' || trigger === 'autoradio-near') return !slow;
  return false;
}

/** True for an address under the app's mount, /exact/. The exact string `/exact` is its root too. */
export function isAppAddress(pathname) {
  const path = String(pathname || '');
  return path === '/exact' || path === '/exact/' || path.startsWith('/exact/');
}

/** The path+search+hash pushed for the app's address, or '' when the value is not under /exact/.
 * A bare `/exact` is written `/exact/`; an origin or a path outside /exact/ is refused. */
export function appAddress(pathname, search = '', hash = '') {
  const raw = String(pathname || '');
  if (!isAppAddress(raw)) return '';
  const path = raw === '/exact' ? '/exact/' : raw;
  const s = String(search || '');
  const h = String(hash || '');
  const query = s === '' || s === '?' ? '' : (s.startsWith('?') ? s : `?${s}`);
  const fragment = h === '' || h === '#' ? '' : (h.startsWith('#') ? h : `#${h}`);
  return `${path}${query}${fragment}`;
}

/** What the Autoradio section shows for the frame's state: the true state, its words and
 * the one button's action. Before a frame exists (or before the app answers) it is idle. */
export function embedView(raw) {
  const source = raw && typeof raw === 'object' ? raw : {};
  const state = ['starting', 'playing', 'paused', 'error'].includes(source.state) ? source.state : 'idle';
  const title = typeof source.title === 'string' ? source.title : '';
  const message = typeof source.message === 'string' ? source.message : '';
  const active = state === 'playing' || state === 'starting';
  const status =
    state === 'starting'
      ? 'Starting…'
      : state === 'playing'
        ? (title ? `Playing · ${title}` : 'Playing')
        : state === 'paused'
          ? 'Paused'
          : state === 'error'
            ? (message ? `Could not start: ${message}` : 'Could not start')
            : '';
  return {
    state,
    title,
    message,
    active,
    buttonLabel: active ? 'Pause' : 'Play',
    buttonAction: active ? 'pause' : 'play',
    status,
    prompt: false,
  };
}

/** A Play pressed before the app was ready runs once it is ready; if the browser then refuses
 * the sound because the press is too old, the button says plainly to press once more. */
export function latePlayView(view, late) {
  if (!late || !view && typeof view !== 'object') return view;
  if (view.state === 'idle' || view.state === 'paused') {
    return {
      ...view,
      buttonLabel: 'Press once more to play',
      buttonAction: 'play',
      status: 'Press once more to start sound.',
      prompt: true,
    };
  }
  return view;
}

/** The first story the Autoradio section names: the front list the page already holds,
 * ordered by the page's own ranker, with no new request. Null until a story is held. */
export function autoradioFirstStory(stories, rank) {
  const list = Array.isArray(stories) ? stories : [];
  const ordered = typeof rank === 'function' ? rank(list) : list;
  const first = Array.isArray(ordered) ? ordered[0] : null;
  if (!first || typeof first !== 'object') return null;
  const title = typeof first.title === 'string' ? first.title.trim() : '';
  if (!title) return null;
  return {
    publication_id: typeof first.publication_id === 'string' ? first.publication_id : '',
    title,
    latest_revision: first.latest_revision ?? '',
  };
}
