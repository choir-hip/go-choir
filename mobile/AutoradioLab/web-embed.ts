// The landing page's small hook into the app, on the app's web bridge
// (`window.choirWeb`, app.json host.web.head). The app's code cannot touch the
// DOM on Exact Web, so the page's head script provides `press(testId)`: it
// clicks the Exact control with that data-testid inside this press, and the
// Exact runtime dispatches the shared code's own action. Here the shared radio
// bridge registers `choirWeb.embed = { state, play, pause }`:
//  - state() answers what is true now (starting, playing with title, paused,
//    error with the message, idle; ready once the radio is restored);
//  - play() and pause() press the bar's own Play/Pause control (test id
//    `bar-play`, wired to the shared `radioPlay` action -> radioPlayPause),
//    only when the state calls for it, so Play never pauses what is playing.
// Neither the landing page nor this hook reads the app's visible words.
// Failure list: web-embed.test.ts (H1 to H6).
export type EmbedStateKind = 'idle' | 'starting' | 'playing' | 'paused' | 'error';
export type EmbedState = { ready: boolean; state: EmbedStateKind; title: string; message: string };
export type EmbedApi = { state: () => EmbedState; play: () => boolean; pause: () => boolean };
export type EmbedBridge = { press?: (testId: string) => boolean; embed?: EmbedApi | null };
export type EmbedView = {
  playing?: unknown; starting?: unknown; paused?: unknown; waiting?: unknown;
  current?: unknown; message?: unknown;
};

/** The one mapping from the radio's view to the landing line. */
export function embedStateOf(view: EmbedView | undefined, restored: boolean): EmbedState {
  if (!view) return { ready: false, state: 'idle', title: '', message: '' };
  const title = typeof view.current === 'string' ? view.current : '';
  const message = typeof view.message === 'string' ? view.message : '';
  let state: EmbedStateKind = 'idle';
  if (view.starting === true) state = 'starting';
  else if (view.playing === true) state = 'playing';
  else if (message !== '') state = 'error';
  else if (view.paused === true || view.waiting === true) state = 'paused';
  return { ready: restored === true, state, title, message };
}

/** Put `state`, `play` and `pause` on the page's choirWeb object. False without the bridge or its
 * `press` helper (native hosts, Bun tests and a page with no head script), never an exception. */
export function installWebEmbed(bridge: EmbedBridge | undefined, current: () => EmbedState, testId = 'bar-play'): boolean {
  if (!bridge || typeof bridge.press !== 'function') return false;
  const press = bridge.press;
  const api: EmbedApi = {
    state: () => current(),
    play: () => {
      const s = current();
      if (s.state === 'playing' || s.state === 'starting') return true;
      return press.call(bridge, testId) === true;
    },
    pause: () => {
      const s = current();
      if (s.state !== 'playing' && s.state !== 'starting') return true;
      return press.call(bridge, testId) === true;
    },
  };
  try { bridge.embed = api; } catch { return false; }
  return true;
}
