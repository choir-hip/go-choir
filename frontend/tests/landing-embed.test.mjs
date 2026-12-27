// The landing page's one Exact frame, the Autoradio section and their pure helpers
// (frontend/src/lib/landing-embed.js, PublicLanding.svelte).
//
// Failure list:
//  E1 first load requests nothing under /exact/: the frame is created only when something triggers it.
//  E2 on a slow machine only a press or reaching the desktop section itself creates the frame; a near Autoradio section does not.
//  E3 one frame serves both sections: two triggers never create a second frame.
//  E4 Play calls the app's own hook (choirWeb.embed.play), keeps the wish while the app is not ready and runs it once when ready.
//  E5 Pause calls the same hook; the line says what is true: starting, playing (title), paused, could not start.
//  E6 a Play pressed before the app was ready that cannot start sound says plainly to press once more.
//  E7 growing pushes the app's address (/exact/ or /exact/?page=...), and only an address under /exact/ is used; Back shrinks it.
//  E8 /exact/ missing (404, offline) says so in one line with a link, and the rest of the landing page is unharmed.
//  E9 the app's bridge (app.json window.choirWeb) exposes press for a control, and shared radio code registers embed state/play/pause.
//  E10 the Autoradio section names the first story it would play from the front list the page already holds.
//  E11 the served Svelte landing puts the Autoradio Play at the top, keeps Sign in and the App Store link, and has no three-department explainer.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import {
  EMBED_AUTORADIO_SRC,
  EMBED_FRAME_SRC,
  EMBED_NO_HOOK_TEXT,
  appAddress,
  autoradioFirstStory,
  embedView,
  inspectEmbedBridge,
  isAppAddress,
  latePlayView,
  shouldCreateFrame,
} from '../src/lib/landing-embed.js';

test('E1 E2 E3: when the one frame is created', () => {
  assert.equal(shouldCreateFrame({ slow: false, trigger: 'autoradio-near' }), true);
  assert.equal(shouldCreateFrame({ slow: false, trigger: 'desktop-near' }), true);
  assert.equal(shouldCreateFrame({ slow: false, trigger: 'play' }), true);
  assert.equal(shouldCreateFrame({ slow: false, trigger: 'open' }), true);
  assert.equal(shouldCreateFrame({ slow: true, trigger: 'autoradio-near' }), false);
  assert.equal(shouldCreateFrame({ slow: true, trigger: 'desktop-near' }), false);
  assert.equal(shouldCreateFrame({ slow: true, trigger: 'desktop-reached' }), true);
  assert.equal(shouldCreateFrame({ slow: true, trigger: 'play' }), true);
  assert.equal(shouldCreateFrame({ slow: true, trigger: 'open' }), true);
  assert.equal(shouldCreateFrame({ slow: false, trigger: 'anything-else' }), false);
  assert.equal(shouldCreateFrame(), false);
});

test('E4 E5: the state line is true: starting, playing with title, paused, could not start', () => {
  assert.deepEqual(embedView({ state: 'starting', title: 'Opening' }), {
    state: 'starting', title: 'Opening', message: '', active: true,
    buttonLabel: 'Pause', buttonAction: 'pause', status: 'Starting…', prompt: false,
  });
  const playing = embedView({ state: 'playing', title: 'A lead story' });
  assert.equal(playing.active, true);
  assert.equal(playing.buttonLabel, 'Pause');
  assert.equal(playing.buttonAction, 'pause');
  assert.equal(playing.status, 'Playing · A lead story');
  const paused = embedView({ state: 'paused', title: 'A lead story' });
  assert.equal(paused.active, false);
  assert.equal(paused.buttonLabel, 'Play');
  assert.equal(paused.buttonAction, 'play');
  assert.equal(paused.status, 'Paused');
  const failed = embedView({ state: 'error', message: 'The voice files are not here (voices/heart.pdn).' });
  assert.equal(failed.active, false);
  assert.equal(failed.status, 'Could not start: The voice files are not here (voices/heart.pdn).');
  const unknown = embedView(null);
  assert.equal(unknown.state, 'idle');
  assert.equal(unknown.status, '');
  assert.equal(unknown.buttonAction, 'play');
});

test('E6: a Play pressed before the app was ready says plainly to press once more when sound did not start', () => {
  const paused = latePlayView(embedView({ state: 'paused', title: 'Opening' }), true);
  assert.equal(paused.prompt, true);
  assert.equal(paused.buttonAction, 'play');
  assert.equal(paused.buttonLabel, 'Press once more to play');
  assert.equal(paused.status, 'Press once more to start sound.');
  // Sound that did start is never told to press again, and a fresh press is not late.
  assert.equal(latePlayView(embedView({ state: 'playing', title: 'Opening' }), true).prompt, false);
  assert.equal(latePlayView(embedView({ state: 'starting', title: 'Opening' }), true).status, 'Starting…');
  assert.equal(latePlayView(embedView({ state: 'paused' }), false).prompt, false);
  assert.equal(latePlayView(embedView({ state: 'error', message: 'No sound came out.' }), true).state, 'error');
});

test('E7: only an address under /exact/ is pushed, and reloading it opens the app alone', () => {
  assert.equal(isAppAddress('/exact/'), true);
  assert.equal(isAppAddress('/exact'), true);
  assert.equal(isAppAddress('/exact/p/paper'), true);
  assert.equal(isAppAddress('/exact/?page=paper'), true);
  for (const path of ['/', '/exactness', '/exact-other/', '/pub/texture/a', '']) assert.equal(isAppAddress(path), false, path);
  assert.equal(appAddress('/exact', '?page=paper/front', ''), '/exact/?page=paper/front');
  assert.equal(appAddress('/exact/', '', ''), '/exact/');
  assert.equal(appAddress('/exact/p/paper', '?agent=1', '#x'), '/exact/p/paper?agent=1#x');
  assert.equal(appAddress('/', '?page=paper', ''), '');
  assert.equal(appAddress('https://evil.test/exact/', '', ''), '');
  assert.equal(EMBED_FRAME_SRC.startsWith('/exact/?page='), true);
  assert.equal(EMBED_AUTORADIO_SRC, '/exact/');
  assert.equal(EMBED_NO_HOOK_TEXT, 'Open Autoradio to listen.');
});

test('E8 E9: an older /exact/ without press still loads and only lacks the Play/Pause hook', () => {
  assert.deepEqual(inspectEmbedBridge(null), { ok: false, hasPress: false });
  assert.deepEqual(inspectEmbedBridge({}), { ok: false, hasPress: false });
  assert.deepEqual(inspectEmbedBridge({ href: () => 'https://choir.news/exact/' }), { ok: true, hasPress: false });
  assert.deepEqual(inspectEmbedBridge({ href: () => 'https://choir.news/exact/', press: () => true }), { ok: true, hasPress: true });
});

test('E10: the first story the Autoradio section names is the first ranked front story the page holds, with no request', () => {
  const rows = [
    { publication_id: 'a', title: 'First', latest_revision: 2 },
    { publication_id: 'b', title: 'Second', latest_revision: 4 },
  ];
  assert.deepEqual(autoradioFirstStory(rows, (list) => [list[1], list[0]]), { publication_id: 'b', title: 'Second', latest_revision: 4 });
  assert.deepEqual(autoradioFirstStory(rows), { publication_id: 'a', title: 'First', latest_revision: 2 });
  assert.equal(autoradioFirstStory([], (list) => list), null);
  assert.equal(autoradioFirstStory(null), null);
  assert.equal(autoradioFirstStory([{ publication_id: 'x', title: '  ' }]), null);
});

test('E11 the landing puts the Autoradio Play at the top and removes the department explainer', () => {
  const src = readFileSync(new URL('../src/lib/PublicLanding.svelte', import.meta.url), 'utf8');
  assert.doesNotMatch(src, /data-landing-autoradio>\s*<div class="pl-sheet">/);
  assert.equal(src.includes('data-landing-hero'), false);
  assert.equal(src.includes('What Choir is'), false);
  assert.equal(src.includes('Autoputer'), false);
  assert.equal(src.includes('pl-departments'), false);
  assert.ok(src.includes('data-landing-autoradio-play'));
  assert.ok(src.includes('data-landing-autoradio'));
  assert.ok(src.includes('data-landing-appstore'));
  assert.ok(src.includes('data-landing-signin'));
  assert.ok(src.indexOf('data-landing-masthead') < src.indexOf('data-landing-autoradio'));
  assert.ok(src.indexOf('data-landing-autoradio-play') < src.indexOf('data-landing-ask'));
  assert.ok(src.indexOf('data-landing-autoradio') < src.indexOf('data-landing-edition'));
});
