import type { Answer, Sources, Storage, Store } from './app.contract.d.ts';
import { paperFront } from './paper.ts';
import { podcastEpisode, podcastHome, podcastLatest, podcastPlay, podcastPlayhead, podcastQueue, podcastShow, podcastSubscribe, podcastUnsubscribe } from './podcast.ts';
import { clipAct, latestClips, showClips, storyClips } from './clips.ts';
import { fileList, fileOpen, fileWindowInfo, fileResolve, fileMkdir, fileDelete, fileRename, fileUpload } from './files.ts';
import { accountGeneration, adoptNative, apiOrigin, authedJSON, bindStore, cleanUnwantedWebSignIn, HTTPError, keyState, nativeLater, segment, signedOutStatus, isSignedOut, webSignInCleaning } from './api.ts';
import { settingsAccount, aboutPage } from './settings.ts';
import { settingsComputer, computerAct } from './computer.ts';
import { activityPage } from './activity.ts';
import { onboardingPage, onboardingAct, liveEnv as onboardingEnv } from './onboarding.ts';
import * as cards from './cards.ts';
import { aboutBuild } from './about.ts';
import { bindTelemetryStorage, ensureTelemetryLoaded, flushTelemetryIfDue, telemetryEpoch } from './telemetry.ts';
import { diagnosticsStatus, sendDiagnosticReport } from './telemetry-report.ts';
import { resetLapClock } from './lap.ts';
import { accountNative, accountSettled, accountSignOut, adoptKey, settleAccount } from './account.ts';
import { webSignInEnv as browserSignIn } from './web-signin.ts';
import { dockPaintFor } from './app-dock.ts';
import { clearDemoLeftovers, demoLeftoversSettled } from './demo-leftovers.ts';
import * as pages from './pages.ts';
import { desktopSyncEpoch, desktopSyncRecoveryView } from './desktop-sync.ts';
import { hostMode } from './host.ts';
import { nativeOps } from './native-answers.ts';
import { accountState, choirAuthState } from './account-state.ts';
import { APP_ID } from './app-id.ts';
import { readerDocShared, readerWindowDoc, readerPrefetch, readerReload, readerRestore, readerStop, readerTypedShared, scenarioViewShared, v4ViewShared } from './reader.ts';
import { info as conversationInfo } from './conversation.ts';
import { texturesListShared, createTexture } from './textures.ts';
import * as themes from './themes.ts';
import { notebookShared } from './notebook-run.ts';
import { syncContent } from './content-run.ts';
import * as mail from './mail.ts';
import { barInfo, dismissAnswer } from './bar.ts';
import { aimView, setAim } from './reader-aim.ts';
import { heartbeat } from './heartbeat.ts';
import * as radioBridge from './radio-bridge.ts';
import { radioPage } from './radio-page.ts';
import * as pipBridge from './pip-bridge.ts';
import { followOf } from './radio-follow.ts';
import { effectiveDeckState } from './deck-native.ts';
import { retrievalServe, paperSearch } from './retrieval-live.ts';
import * as imported from './imported.ts';
import { act as takesAct, report as takesReport, pageFor as takesPageFor, newOverlay as newTakes, liveEnv as takesEnv } from './take-session.ts';
import * as picks from './edition-picks.ts';
import { consentView } from './consent.ts';
import { micPermission } from './micask.ts';
import { modelsPage, modelsAct } from './models.ts';
import { learnPage, learnAct } from './voicelearn.ts';
import { credentials } from '@exact/passkeys';
import { deleteReset, deleteRun, deleteView, keyAnswer, type DeleteEnv } from './account-delete.ts';
import { reviewerRun, signInCancel, signInCancelDeletion, signInReset, signInRun, signInView, type SignInEnv } from './app-signin.ts';
import { radioPlayClip } from './clip-play.ts';
import { textureEditInfo, textureEditOpen, textureEdit, textureFlush, textureDiscard, textureOverwrite } from './texture-edit.ts';
import { podcastNow } from './podcast-now.ts';
import {
  youtubeCancel, youtubeConfirm, youtubeConnect, youtubeDisconnect, youtubeHandle, youtubeLatest, youtubePlaylistItems, youtubePlaylists, youtubeRecents, youtubeRecommended, youtubeSearch, youtubeStatus, youtubeSubmit, youtubeSubscriptions, youtubeVideo,
} from './shows-youtube.ts';
import * as chat from './chat.ts';
import * as composer from './composer.ts';
import * as skillMacros from './skill-macros.ts';
import * as reprompt from './reprompt.ts';
import * as survey from './onboarding-survey.ts';
import * as carry from './state-carry.ts';
import { choirDesk, choirFront } from './choir-desk.ts';
import { choirDeskV4 } from './choir-desk-v4.ts';
import { choirTelemetry } from './choir-desk-telemetry.ts';
import { brushPaint } from './rothko-brush.ts';
import { fieldPaintForCite as fieldPaintForCiteOf, groundPaint, groundTones } from './rothko-field.ts';
import { deskHush, deskListen } from './desk-listen.ts';
import { voicePickerChoose, voicePickerView } from './voice-choice.ts';
import { currentWebSpeed, loadWebSpeed, saveWebSpeed, snapWebSpeed } from './web-speed.ts';
import { isWebDeckHost, webDeck } from './deck-web.ts';

// The app's data module: one line per source it answers, each in a module of its own (paper.ts, api.ts).
// A source this file does not name is the Swift package's (the voice, and the pages not yet moved); a name is
// answered here or there, never both.
// The build reads `grants` without running the module, and an imported constant does not count: the server's origin is
// this one constant (api.ts imports it), and the offline copy's path is the literal in the grant (paper.ts CACHE_FILE
// must equal it; paper.test.ts checks).
export const ORIGIN = 'https://choir.news';
// Sign-in and account creation use the platform's passkey screen (`@exact/passkeys`, app-signin.ts): `auth.passkey choir.news` names the relying party, the same one the web site uses (the build derives
// the Associated Domains entitlement `webcredentials:choir.news` from it; choir.news serves the apple-app-site-association file for the app ids). The app's own id is what the server's finish route is told
// (one of its fixed list); each install has its own (app.json: the production app's literal in app-id.ts, each variant's `env.APP_ID`).
// The key is kept as three Exact secrets (the Keychain on Apple); the voice code in Swift reads the same items. Names: app-signin.ts KEY_NAME, KEY_ID_NAME, COMPUTER_ID_NAME (the literals here are what the build reads).
export const grants = `auth.passkey choir.news
auth.session https://accounts.google.com
auth.callback https://choir.news/app/shows
secret.keep choir.key
secret.keep choir.key-id
secret.keep choir.computer-id
device.microphone purpose.microphone
device.speech-recognition purpose.speech
fs.read app:/data/exports
fs.write app:/data/exports
fs.read app:/data/paper-front.json
fs.write app:/data/paper-front.json
net.fetch ${ORIGIN}
fs.read app:/data/podcasts-library.json
fs.write app:/data/podcasts-library.json
fs.read app:/data/podcast-feeds
fs.write app:/data/podcast-feeds
fs.read app:/data/shows-youtube-recents.json
fs.write app:/data/shows-youtube-recents.json
net.fetch https:
fs.read app:/data/recent-files.json
fs.write app:/data/recent-files.json
fs.read app:/cache/files
fs.write app:/cache/files
fs.read app:/tmp/picked
fs.read app:/data/mail
fs.write app:/data/mail
fs.read app:/cache
fs.write app:/cache
fs.read app:/data/signout-pending
fs.write app:/data/signout-pending
fs.read app:/data/account-stamp
fs.write app:/data/account-stamp
fs.read app:/data/pending-revoke
fs.write app:/data/pending-revoke
fs.read app:/data/what-i-told-the-paper.json
fs.write app:/data/what-i-told-the-paper.json
fs.read app:/data/recent-pages.json
fs.write app:/data/recent-pages.json
fs.read app:/data/steer-queue.json
fs.write app:/data/steer-queue.json
fs.read app:/data/open-pages-shared.json
fs.write app:/data/open-pages-shared.json
fs.read app:/data/desk-frames.json
fs.write app:/data/desk-frames.json
fs.read app:/data/desk-sync-delta.json
fs.write app:/data/desk-sync-delta.json
fs.read app:/data/desk-sync-recovery.json
fs.write app:/data/desk-sync-recovery.json
fs.read app:/data/desk-sync-held.json
fs.write app:/data/desk-sync-held.json
fs.read app:/data/demo-leftovers-cleared
fs.write app:/data/demo-leftovers-cleared
fs.read app:/data/notebook-cache.md
fs.write app:/data/notebook-cache.md
fs.read app:/data/takes.json
fs.write app:/data/takes.json
fs.read app:/data/runsheet.json
fs.write app:/data/runsheet.json
fs.read app:/data/runsheet.bad.json
fs.write app:/data/runsheet.bad.json
fs.read app:/data/listening.json
fs.write app:/data/listening.json
fs.read app:/data/vectors
fs.write app:/data/vectors
fs.read app:/data/imported-places.json
fs.write app:/data/imported-places.json
fs.read app:/data/theme-choice.json
fs.write app:/data/theme-choice.json
fs.read app:/data/themes
fs.write app:/data/themes
fs.read app:/data/texture-pending
fs.write app:/data/texture-pending
fs.read app:/data/notebook-topics-written
fs.write app:/data/notebook-topics-written
fs.read app:/data/edition-topics.json
fs.write app:/data/edition-topics.json
fs.read app:/data/onboarding.json
fs.write app:/data/onboarding.json
fs.read app:/data/onboarding-survey.json
fs.write app:/data/onboarding-survey.json
fs.read app:/data/state-carry.json
fs.write app:/data/state-carry.json
fs.read app:/data/consent.json
fs.write app:/data/consent.json
fs.read app:/data/telemetry.json
fs.write app:/data/telemetry.json
fs.read app:/data/chat-drafts.json
fs.write app:/data/chat-drafts.json
fs.read app:/data/skills-cache.json
fs.write app:/data/skills-cache.json
fs.read app:/data/reprompt-cache.json
fs.write app:/data/reprompt-cache.json
fs.read app:/data/voice-choice.json
fs.write app:/data/voice-choice.json
fs.read app:/data/web-speed.json
fs.write app:/data/web-speed.json
fs.read app:/data/radio-taste.json
fs.write app:/data/radio-taste.json
sqlite.open app:/data/content.db`;

// The sign-in's environment: the platform's passkey screen, the secret store of this answer, and a revoke for a key that is minted and not kept. The key passes through this data layer only.
const signInEnv = (store: Store, platform = platformSeen): SignInEnv => ({
  ceremony: { origin: ORIGIN, passkeys: credentials as never },
  appId: APP_ID,
  // A new key may be another account's (the old one was refused): the next answer reconciles again, so another account's stored data is wiped before any source answers (account.ts decide: 'account-change').
  keep: (key, keyId) => adoptKey(store, key, keyId),
  web: browserSignIn(platform),
  revoke: async (key, keyId) => { await fetch(`${apiOrigin()}/auth/api-keys/${segment(keyId)}`, { method: 'DELETE', headers: { authorization: `Bearer ${key}` }, redirect: 'manual', exactTimeout: 8000 } as RequestInit); },
  newId: () => Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join(''),
  log: (l) => console.log(l),
});
// Delete account (account-delete.ts): the same passkey screen, a POST with the app's key (api.ts), and the Account page's own sign-out once the server has accepted. A request that fails answers its
// status (0 for no answer), never a body or a key.
const deleteEnv = (store: Store, storage: Storage | undefined, native: unknown, platform = ''): DeleteEnv => ({
  web: platform === 'web',
  passkeys: credentials as never,
  post: async (path, body) => {
    try { const r = await authedJSON(path, { method: 'POST', ...(body === undefined ? {} : { body }) }); return { status: 200, body: r.body }; }
    catch (e) {
      if (isSignedOut(e)) return { status: signedOutStatus(e), body: null };      // 503 for a key that could not be read: "try again", never "not signed in"
      if (e instanceof HTTPError) return { status: e.status, body: null };
      return { status: 0, body: null };
    }
  },
  hasKey: async () => keyAnswer(await keyState()),
  signOut: () => accountSignOut(storage, store as never, native as never, { platform }),
  log: (l) => console.log(l),
});
let takesOverlay: ReturnType<typeof newTakes> | undefined;
/** The Latest list is asked with `refresh=1` only on the listener's own Refresh: the tick that Refresh raised, seen once. The list is kept for the sum of the two ticks (either one moving asks again). */
let latestSeen = 0;
function youtubeLatestFor(address: unknown, tab: unknown, connected: boolean, authTick: unknown, latestTick: unknown) {
  const a = typeof authTick === 'number' ? authTick : 0, l = typeof latestTick === 'number' ? latestTick : 0;
  const refresh = l > 0 && l !== latestSeen;
  latestSeen = l;
  return youtubeLatest({ address: String(address ?? ''), tab: String(tab ?? ''), connected, tick: a + l, refresh });
}
/** The Takes env, with the radio's side of a report or a block (radio-bridge `hideTakes`) wired in. */
const hidingEnv = (storage: unknown, native: unknown): ReturnType<typeof takesEnv> => ({ ...takesEnv(storage as never), hide: (h) => radioBridge.hideTakes(storage as never, native as never, h) });
const takes = (): ReturnType<typeof newTakes> => (takesOverlay ??= newTakes());      // lazily: app.ts and take-session.ts import each other through api.ts, and a module-level call would run before take-session.ts is evaluated
const sources: Sources = {
  settingsAccount: ([signedIn, tick]) => settingsAccount({ signedIn, tick }),
  // The About page's build rows (about.ts): the app's baked-in commit and the server's, from /health.
  aboutBuild: ([tick]) => aboutBuild({ tick }),
  // The Choir Desk (choir-desk.ts): the shipped or served snapshot, and the public front page.
  choirDesk: ([filter, tick]) => choirDesk(filter, tick),
  choirDeskV4: ([signedIn, tick, v4State]) => choirDeskV4({ signedIn: signedIn === true, tick: typeof tick === 'number' ? tick : 0, v4State: String(v4State ?? '') }),
  choirFront: ([tick]) => choirFront(tick),
  // The Choir Desk Live tab (choir-desk-telemetry.ts): the owner-only live route when signed in, the shipped public snapshot otherwise.
  choirTelemetry: ([signedIn, tick]) => choirTelemetry({ signedIn: signedIn === true, tick: typeof tick === 'number' ? tick : 0 }),
  // Listen on a doc preview (desk-listen.ts): the answer stays open while it speaks; Stop is its own answer.
  choirDeskListen: ([ref, words], _s, storage) => deskListen(String(ref ?? ''), String(words ?? ''), storage as never),
  choirDeskHush: () => deskHush(),
  // The reading voice (voice-choice.ts), chosen in Settings; choosing it speaks a sample in that voice.
  voicePicker: ([_signedOut], _s, storage) => voicePickerView(storage as never),
  voicePickerSet: ([id], _s, storage) => voicePickerChoose(String(id ?? ''), storage as never),
  // The web Autoradio playback speed (web-speed.ts): kept under app:/data, wiped at sign-out, and applied to the browser deck at once.
  webSpeed: async ([_signedOut], _s, storage) => {
    const speed = await loadWebSpeed(storage as never);
    if (isWebDeckHost()) { try { webDeck().setSpeed(speed); } catch { /* no deck */ } }
    return { speed };
  },
  webSpeedSet: async ([speed], _s, storage) => {
    const before = currentWebSpeed();
    const next = snapWebSpeed(Number(speed));
    if (isWebDeckHost()) { try { webDeck().setSpeed(next); } catch { /* no deck */ } }
    const saved = await saveWebSpeed(storage as never, next);
    if (!saved) {
      if (isWebDeckHost()) { try { webDeck().setSpeed(before); } catch { /* no deck */ } }
      return { speed: before };
    }
    return { speed: next };
  },
  // Send Diagnostic Report (telemetry-report.ts): the shared ring buffer + native strict MetricKit/AVAudioSession bridge,
  // uploaded to the signed-in listener's own computer at Reports/autoradio-diag-<stamp>.json; the status row reads the result.
  diagnosticSend: ([signedIn, appVersion, platform], _s, storage) => sendDiagnosticReport({ signedIn: signedIn === true, appVersion: String(appVersion ?? ''), platform: String(platform ?? '') }, storage as never),
  diagnosticsStatus: ([_tick]) => diagnosticsStatus(),
  // Settings: the Computer page (computer.ts), Activity (activity.ts) and About's app rows over the native facts (`settingsFacts`).
  settingsComputer: ([signedIn, tick]) => settingsComputer({ signedIn, tick }),
  computerAct: ([op, signedIn]) => computerAct(op, signedIn),
  activityPage: ([facts, signedIn, tick, state, updateAvailable, checked]) => activityPage(facts, signedIn, tick, state, updateAvailable, checked),
  aboutPage: ([facts, signedIn]) => aboutPage(facts, signedIn),
  // First run (onboarding.ts): the step machine over the voice side's facts (`voiceSetupFacts`); one send per button.
  onboardingPage: ([voice, tick, top], _s, storage) => onboardingPage(voice, tick, top, onboardingEnv(storage)),
  onboardingAct: ([op, arg, topics, top], _s, storage) => onboardingAct(op, arg, topics, top, onboardingEnv(storage)),
  // The interest and intensity survey under the topic tree (onboarding-survey.ts) and the signed-out copy that goes with a sign-in (state-carry.ts). Neither needs an account; the carry is tried when signed in.
  onboardingSurvey: ([picks, _tick, _signedOut], _s, storage) => survey.surveyPage(String(picks ?? ''), storage as never, carry.surveyEnv(storage as never)),
  surveyAct: ([op, label, arg, picks], _s, storage) => survey.surveyAct(String(op ?? ''), String(label ?? ''), String(arg ?? ''), String(picks ?? ''), storage as never, carry.surveyEnv(storage as never)),
  stateCarryView: ([_tick, _account], _s, storage) => carry.carryView(storage as never),
  stateCarryAct: ([_tick], _s, storage) => carry.carryAct(storage as never),
  // Sign-out: shared code leads (account.ts). Apple uses the app module's `{op: 'signOut'}` for its native voice stores; an explicitly unavailable module uses the shared-only path.
  // The former native choirAuth source: Exact secrets, shared by iOS and Android.
  choirAuth: ([_tick, platform]) => { const p = String(platform ?? ''); if (p !== '') platformSeen = p; return choirAuthState(); },
  // The deck's open pages (pages.ts): the shared set, read when the native package has none (Android).
  conversationInfo: ([raw]) => conversationInfo(raw),
  // The bar (bar.ts): the native facts and the conversation's entries in, the bar's state out; the tick (a timed state's end, a sign-out) asks again.
  barInfo: ([facts, run, entries, _tick]) => barInfo({ ...(facts as object), ...(run as object) }, entries),
  // The radio (radio-bridge.ts over radio-runtime.ts): the run sheet, its writer and the deck's journal are shared code; the deck is native (the one `deck` op).
  heartbeat: ([_tick]) => heartbeat(),
  radioPulse: ([deck, _note, tick], _s, storage, native) => radioBridge.radioPulse(storage as never, native as never, deck, typeof tick === 'number' ? tick : 0),
  // Universal Radio Picture-in-Picture: toggle/stop the disposable visual track and sync plan changes while it is active.
  radioPiPToggle: ([deck, air, paper, paper2, ink, accent, glow], _s, storage, native) => pipBridge.radioPiPToggle(storage as never, native as never, { paper, paper2, ink, accent, glow } as never, deck, air),
  radioPiPSync: ([deck, air, paper, paper2, ink, accent, glow, active, _tick], _s, storage, native) => pipBridge.radioPiPSync(storage as never, native as never, { paper, paper2, ink, accent, glow } as never, deck, air, active === true),
  radioPiPStop: ([entry], _s, storage, native) => pipBridge.radioPiPStop(storage as never, native as never, typeof entry === 'string' ? entry : ''),
  radioWrite: ([_tick], _s, storage, native) => radioBridge.radioWrite(storage as never, native as never),
  radioHold: ([_tick], _s, storage, native) => radioBridge.radioHold(storage as never, native as never),
  queueView: ([_t, _pos], _s, storage, native) => radioBridge.queueView(storage as never, native as never),
  queueAdd: ([mode, kind, ref, title, local], _s, storage, native) => radioBridge.queueAdd(storage as never, native as never, mode, kind, ref, title, local),
  queueAct: ([op, arg], _s, storage, native) => radioBridge.queueAct(storage as never, native as never, op, arg),
  barRun: ([_t, _pos, deck, air, _out, _acct], _s, storage, native) => radioBridge.barRun(storage as never, native as never, deck, air) as never,
  radioAir: ([_t, _pos, _item, _out, _acct], _s, storage, native) => radioBridge.radioAir(storage as never, native as never) as never,
  radioPageFacts: ([_t, _pos, deck, air], _s, storage, native) => radioBridge.radioPageFacts(storage as never, native as never, deck, air) as never,
  radioPageAct: ([op, arg, to], _s, storage, native) => radioBridge.radioPageAct(storage as never, native as never, op, arg, to),
  radioPlayPause: (_a, _s, storage, native) => radioBridge.radioPlayPause(storage as never, native as never),
  radioStart: (_a, _s, storage, native) => radioBridge.radioStart(storage as never, native as never),
  radioPlayStory: ([route, title], _s, storage, native) => radioBridge.radioPlayStory(storage as never, native as never, route, title),
  radioPlayVideo: ([mode, id, title, channel, start, published], _s, storage, native) => radioBridge.radioPlayVideo(storage as never, native as never, mode, id, title, channel, start, published),
  radioQueueVideos: ([ids, titles, channels, publisheds], _s, storage, native) => radioBridge.radioQueueVideos(storage as never, native as never, ids, titles, channels, publisheds),
  radioPlayAudio: ([op, id, url, title, show, start], _s, storage, native) => radioBridge.radioPlayAudio(storage as never, native as never, op, id, url, title, show, start),
  radioHandWords: ([op, id, title, at, text], _s, storage, native) => radioBridge.radioHandWords(storage as never, native as never, op, id, title, at, text),
  radioListen: ([address, title, text], _s, storage, native) => radioBridge.radioListen(storage as never, native as never, address, title, text),
  radioMove: ([move], _s, storage, native) => radioBridge.radioMove(storage as never, native as never, move),
  // The Autoradio page (radio-page.ts): the native facts, the bar's facts, the entries, active speed, and the held front/clips in; the page out.
  radioPage: ([facts, bar, entries, speed, front, clips, heardOpen]) => radioPage(facts, bar, entries, undefined, speed, front, clips, heardOpen),
  texturesList: ([at]) => texturesListShared(at),
  textureCreate: () => createTexture(),
  // Editing your own Texture document (texture-edit.ts): one editor per signed-in account; what it says, the opening, the typed text, the save, and the listener's choice after the head moved. The waits are the contract's.
  textureEditInfo: ([address, _account], _s, storage) => textureEditInfo(address, storage),
  textureEditOpen: ([address], _s, storage) => textureEditOpen(address, storage),
  textureEdit: ([address, markdown, from], _s, storage) => textureEdit(address, markdown, from, storage),
  textureFlush: ([address], _s, storage) => textureFlush(address, storage),
  textureDiscard: ([address], _s, storage) => textureDiscard(address, storage),
  textureOverwrite: ([address], _s, storage) => textureOverwrite(address, storage),
  // The themes (themes.ts): the system's scheme and Reduce Motion come from `exactViewport()` (the first two arguments); the choice and the user's themes are kept under app:/data.
  theme: ([scheme, reduce], _s, storage) => themes.themeShared(scheme, reduce, storage),
  themeList: ([scheme, reduce], _s, storage) => themes.themeListShared(scheme, reduce, storage),
  themeExtras: ([scheme, reduce], _s, storage) => themes.themeExtrasShared(scheme, reduce, storage),
  themeCards: ([scheme, reduce], _s, storage) => themes.themeCardsShared(scheme, reduce, storage),
  themeSet: ([id], _s, storage) => themes.themeSet(id, storage),
  schemeSet: ([mode], _s, storage) => themes.schemeSet(mode, storage),
  themeFromTexture: ([doc], _s, storage) => themes.themeFromTexture(doc, storage),
  themeRemove: ([id], _s, storage) => themes.themeRemove(id, storage),
  // The Takes section (take-session.ts): the recorder's snapshot (the native source takesRecorder: the voice) in, the page out; a press is takesAct. One overlay (the shared half of the session) per process.
  takesPage: ([rec, _tick], _s, storage) => takesPageFor(takesEnv(storage), takes(), rec),
  // Recording a take releases the disposable visual track first (one audio owner at a time); audio pauses through the existing take flow.
  takesAct: ([op, arg], _s, storage, native) => {
    if (op === 'record') pipBridge.radioPiPStop(storage as never, native as never, '').catch(() => undefined);
    return takesAct(hidingEnv(storage, native), takes(), op, arg);
  },
  // Report a take (Apple Guideline 1.2): the id, one of the six reasons, an optional note. The take leaves the held list and the run sheet at once, and the radio goes on if it was on air.
  takesReport: ([id, reason, note], _s, storage, native) => takesReport(hidingEnv(storage, native), takes(), typeof id === 'string' ? id : '', typeof reason === 'string' ? reason : '', typeof note === 'string' ? note : ''),
  // The reader (reader.ts): the story or document in front, and what its page does to it.
  readerDocShared: ([address, acc, saved, _tick]) => readerDocShared(address, acc, saved),
  readerWindowDoc: ([address, acc]) => readerWindowDoc(String(address ?? ''), String(acc ?? '')),
  // The paint of an expanding Rothko transclusion field (rothko-field.ts).
  fieldPaintForCite: ([key, docs, theme]) => fieldPaintForCiteOf(String(key ?? ''), Array.isArray(docs) ? docs as never : [], theme as never),
  // The contour of one mounted surface at its own size, and the tones of the theme's ordinary surfaces (ground.contract).
  groundPaint: ([key]) => groundPaint(String(key ?? '')),
  brushPaint: ([key, theme]) => brushPaint(String(key ?? ''), theme as object),
  groundTones: ([theme]) => groundTones(theme as never),
  // The paint of one App Dock button (app-dock.ts).
  dockPaintFor: ([address, title, theme]) => dockPaintFor(String(address ?? ''), String(title ?? ''), theme as never),
  // The typed blocks of a v2/v4 revision and its scenarios/visualizations for the chosen values (texture-v2.ts: shared code, both platforms).
  readerTypedShared: ([address, revision, ids]) => readerTypedShared(String(address), Number(revision), String(ids)),
  scenarioViewShared: ([address, revision, ids, chosen, v4State]) => scenarioViewShared(String(address), Number(revision), String(ids), String(chosen), String(v4State ?? '')),
  v4ViewShared: ([address, revision, ids, v4State]) => v4ViewShared(String(address), Number(revision), String(ids), String(v4State ?? '')),
  // What the bar's prompt is aimed at (reader-aim.ts): shared code, so Android has it. The open pages and the document in front are arguments, so an aim at a page that closed or a block that went is dropped.
  readerFollowShared: ([deck, air, address, ids, texts]) => followOf(effectiveDeckState(deck) ?? deck, air, String(address), String(ids), String(texts)),
  readerAimShared: ([_tick, open, docAddress, docStatus, blocks]) => aimView(open, docAddress, docStatus, blocks),
  readerAimSetShared: ([address, blockId, label]) => setAim(address, blockId, label),
  readerStopShared: ([address]) => readerStop(address),
  readerRestoreShared: ([address, version]) => readerRestore(address, version),
  readerReloadShared: ([address]) => readerReload(address),
  readerPrefetchShared: ([prev, next]) => readerPrefetch(prev, next),
  // My notebook (notebook-run.ts): the selected line, the Refresh count, whether the page is on top and the sign-out tick in; the page out. The content store's sync (content-run.ts) is started by a task.
  notebookPageShared: ([selected, tick, active, signedOutTick, _signedIn], _store, storage) => notebookShared({ selected, tick, active, signedOutTick }, storage),
  contentSync: ([key], _store, storage) => syncContent(key, storage),
  accountState: ([tick, top, host, platform]) => accountState(tick, top, host, platform),
  nativeOps: ([platform]) => nativeOps(String(platform ?? '')),
  hostCaps: async ([nativeSeen, _again]) => ({ mode: await hostMode(1500, 800, nativeSeen) }),
  // The story cards and the launcher (cards.ts): the places, recent pages and local hits; "more of this" and the steering tap; what the paper has learned.
  launcherData: ([q, _pages, now], _s, storage) => cards.launcherData({ q, now }, storage),
  storyMore: ([address, surface, sheet, now], _s, storage) => cards.storyMore({ address, surface, sheet, now }, storage),
  learnedInfo: ([_tick], _s, storage) => cards.learnedInfo(storage),
  learnedReset: (_a, _s, storage) => cards.learnedReset(storage),
  // The answer card's Close (bar.ts): the entry the card shows stays closed, whatever turns come after.
  answerDismissShared: ([id]) => { dismissAnswer(id); return { ok: true, message: '' }; },
  pagesView: ([_tick, _requested], _store, storage) => pages.pagesView(storage),
  desktopSyncPull: async ([acct], _s, storage) => {
    const r = await pages.syncPagesFromServer(storage, { allowWebProbe: String(acct ?? '') === 'signedIn', force: true });
    return { ok: r.ok, message: String(r.epoch) };
  },
  desktopSyncPush: async ([acct], _s, storage) => pages.syncPagesToServer(storage, { allowWebProbe: String(acct ?? '') === 'signedIn' }),
  desktopSyncRecoveryView: async ([_tick], _s, storage) => desktopSyncRecoveryView(storage),
  desktopSyncDiscardRun: async ([acct], _s, storage) => {
    const ok = await pages.discardDesktopRecovery(storage, { allowWebProbe: String(acct ?? '') === 'signedIn' });
    return { ok, message: String(desktopSyncEpoch()) };
  },
  desktopSyncReapplyRun: async ([acct], _s, storage) => {
    const ok = await pages.reapplyDesktopRecovery(storage, { allowWebProbe: String(acct ?? '') === 'signedIn' });
    return { ok, message: String(desktopSyncEpoch()) };
  },
  pageRequested: ([id, address, title], _store, storage) => pages.pageRequested(storage, id, address, title),
  pagesOpen: ([address, title], _store, storage) => pages.pagesOpen(storage, address, title),
  pagesClose: ([address], _store, storage) => pages.pagesClose(storage, address),
  pagesPin: ([address], _store, storage) => pages.pagesPin(storage, address),
  pagesReopen: (_a, _store, storage) => pages.pagesReopen(storage),
  // What the person agreed to (consent.ts): the sign-in prompt's words and the revision of the per-model download agreements (a row's press is `modelsAct`).
  consentView: ([_tick], _s, storage) => consentView(storage),
  // The system's microphone permission (micask.ts): the plain line before the prompt for the bar's voice and for a take.
  micPermission: ([tick]) => micPermission(String(tick)),
  // Settings > Voice and models (models.ts): the view of every model of every job, and one row's press.
  modelsPage: ([facts, _rev], _s, storage) => modelsPage(facts as never, storage),
  modelsAct: ([op, section, id, facts], _s, storage) => modelsAct(op, section, id, facts as never, storage),
  // Learning the person's voice (voicelearn.ts): the page from the voice side's facts, and one press.
  learnPage: ([facts]) => learnPage(facts as never),
  learnAct: ([op, facts]) => learnAct(op, facts as never, nativeLater() as never),
  // Sign-in and account creation (app-signin.ts): one attempt, one state machine with an id, owned there. The passkey screen is the platform's; the key is kept as Exact secrets. No native code is involved.
  // A sign-in attempt first keeps the signed-out listener's picks, queue and heard text as the pending copy (state-carry.ts): once a key is kept the phone is no longer "signed out" and nothing is captured.
  signInRun: async ([mode, email, code, platform], store, storage) => { const p = String(platform ?? ''); if (p !== '') platformSeen = p; await carry.captureSignedOutState(storage as never).catch(() => false); return signInRun(signInEnv(store, platformSeen), (mode === 'create' ? 'create' : 'signin') as 'create' | 'signin', String(email ?? ''), String(code ?? '')); },
  reviewerRun: async ([username, password, platform], store, storage) => { const p = String(platform ?? ''); if (p !== '') platformSeen = p; await carry.captureSignedOutState(storage as never).catch(() => false); return reviewerRun(signInEnv(store, platformSeen), String(username ?? ''), String(password ?? '')); },
  signInCancel: ([platform], store) => { const p = String(platform ?? ''); if (p !== '') platformSeen = p; return signInCancel(signInEnv(store, platformSeen)); },
  signInCancelDeletion: ([platform], store) => { const p = String(platform ?? ''); if (p !== '') platformSeen = p; return signInCancelDeletion(signInEnv(store, platformSeen)); },
  signInOpen: ([platform], store) => { const p = String(platform ?? ''); if (p !== '') platformSeen = p; return signInReset(signInEnv(store, platformSeen)); },
  signInClean: async () => { await cleanUnwantedWebSignIn(); const v = signInView(); return { phase: v.phase, rev: v.rev }; },
  signInView: ([_tick]) => ({ ...signInView(), cleaning: webSignInCleaning() }),
  accountSignOut: ([platform], store, storage, native) => { const p = String(platform ?? ''); if (p !== '') platformSeen = p; return accountSignOut(storage, store, native as never, { platform: platformSeen }); },
  // Delete account (account-delete.ts): one run; the view is read again while it is working.
  accountDeleteRun: async ([platform], store, storage, native) => { const p = String(platform ?? ''); if (p !== '') platformSeen = p; const v = await deleteRun(deleteEnv(store, storage, native, platformSeen)); return { phase: v.phase, rev: v.rev }; },
  accountDeleteOpen: () => { const v = deleteReset(); return { phase: v.phase, rev: v.rev }; },
  accountDeleteView: ([_key]) => deleteView(),
  podcastHome: ([q, address, tick, tab], _store, storage) => podcastHome({ q, address, tick, suggest: tab === undefined || tab === '' || tab === 'podcasts' }, storage),
  podcastLatest: ([address, tick, tab, rev], _store, storage) => podcastLatest({ address, tick, tab, rev }, storage),
  youtubeRecents: ([address, tab, tick], _store, storage) => youtubeRecents({ address, tab, tick }, storage),
  youtubeVideo: ([address, tick], _store, storage) => youtubeVideo({ address, tick }, storage),
  youtubeSubmit: ([text]) => youtubeSubmit(text),
  youtubeStatus: ([address, tab, tick]) => youtubeStatus({ address, tab, tick }),
  youtubeSubscriptions: ([address, tab, connected, tick, pages, filter]) => youtubeSubscriptions({ address, tab, connected: connected === true, tick, pages, filter: typeof filter === 'string' ? filter : '' }),
  youtubePlaylists: ([address, tab, connected, tick, pages]) => youtubePlaylists({ address, tab, connected: connected === true, tick, pages }),
  youtubeLatest: ([address, tab, connected, tick, latestTick]) => youtubeLatestFor(address, tab, connected === true, tick, latestTick),
  youtubeSearch: ([address, tab, connected, query, pages, tick]) => youtubeSearch({ address, tab, connected: connected === true, query, pages, tick }),
  youtubeRecommended: ([latest, topics]) => youtubeRecommended(latest as never, topics),
  youtubePlaylistItems: ([address, tab, connected, tick, pages, playlist]) => youtubePlaylistItems({ address, tab, connected: connected === true, tick, pages, playlist }),
  youtubeConnect: () => youtubeConnect(),
  youtubeHandle: ([text]) => youtubeHandle(text),
  youtubeConfirm: () => youtubeConfirm(),
  youtubeCancel: () => youtubeCancel(),
  youtubeDisconnect: () => youtubeDisconnect(),
  podcastShow: ([address, tick, nowId, rev], _store, storage) => podcastShow({ address, tick, nowId, rev }, storage),
  podcastEpisode: ([address, find, tick, nowId, nowClip, nowStart, nowElapsed, nowDuration, rev], _store, storage) =>
    podcastEpisode({ address, find, tick, nowId, nowClip, nowStart, nowElapsed, nowDuration, rev }, storage),
  podcastSubscribe: ([feed], _store, storage) => podcastSubscribe(feed, storage),
  podcastUnsubscribe: ([feed], _store, storage) => podcastUnsubscribe(feed, storage),
  podcastPlay: ([address, mode, id, clip, elapsed, duration], _store, storage) => podcastPlay(address, mode, { id, clip, start: 0, elapsed, duration }, storage),
  podcastQueue: ([address], _store, storage) => podcastQueue(address, storage),
  podcastPlayhead: ([id, clip, elapsed, duration], _store, storage) => podcastPlayhead({ id, clip, elapsed, duration }, storage),
  // showsTab is a string id. Only Latest maps to index zero.
  latestClips: ([address, tab, tick]) => latestClips(address, tab === 'latest' ? 0 : -1, tick),
  showClips: ([address, tick]) => showClips(address, tick),
  storyClips: ([address, tick]) => storyClips(address, tick),
  clipAct: ([op, id]) => clipAct(op, id),
  radioPlayClip: ([op, id, record], _s, storage, native) => radioPlayClip(storage, native as never, op, id, record),
  podcastNow: ([_tick, _pos], _s, storage, native) => podcastNow(storage, native as never),
  // Files (files.ts): the listener's computer's files. Positional arguments.
  fileList: ([path, mode, sort, desc, query, _acct], _s, storage) => fileList({ path, mode, sort, desc, query }, storage),
  fileOpen: ([address, _acct, _tick], _s, storage) => fileOpen({ address, accState: String(_acct ?? ''), reload: Number(_tick ?? 0) }, storage),
  fileWindowInfo: ([address, _acct, _tick], _s, storage) => fileWindowInfo({ address: String(address ?? ''), accState: String(_acct ?? ''), reload: Number(_tick ?? 0) }, storage),
  fileResolve: ([address, title], _s, storage) => fileResolve({ address, title }, storage),
  fileMkdir: ([dir, name], _s, storage) => fileMkdir({ dir, name }, storage),
  fileDelete: ([path], _s, storage) => fileDelete({ path }, storage),
  fileRename: ([path, name], _s, storage) => fileRename({ path, name }, storage),
  fileUpload: ([from, name, dir], _s, storage) => fileUpload({ from, name, dir }, storage),
  // The edition picks (edition-picks.ts): the one reader and writer of app:/data/edition-topics.json. The last argument of each source is the signed-out tick (the page is asked again when the account changes).
  editionPicks: ([_focus, _signedOut], _s, storage) => picks.picksText(storage),
  editionTopics: ([_tick, talking, _signedOut], _s, storage) => picks.picksPage(storage, { talking }),
  editionToggle: ([label], _s, storage) => picks.toggle(storage, label),
  editionExpand: ([label], _s, storage) => picks.expand(storage, label),
  editionAdd: ([text], _s, storage) => picks.addTyped(storage, text),
  // Imported documents (imported.ts): documents, slides, web pages, Markdown and plain text in the listener's computer's Imported documents folder, read directly or through the Files client; web pages and pasted text are saved there as Markdown.
  importedList: ([at, _acct], _s, storage) => imported.importedList(at, storage),
  importedDoc: ([address, _acct, _tick], _s, storage) => imported.importedDoc(address, storage),
  importedSection: ([address, index, _acct, _tick], _s, storage) => imported.importedSection(address, index, storage),
  importedFind: ([address, query, _tick], _s, storage) => imported.importedFind(address, query, storage),
  importedPlace: ([address, section, block], _s, storage) => imported.importedPlace({ address, section, block }, storage),
  importedReadAloud: ([address, section, block], _s, storage) => imported.importedReadAloud({ address, section, block }, storage),
  importedQueue: ([address, section, block], _s, storage) => imported.importedQueue({ address, section, block }, storage),
  importedAdd: ([from, name], _s, storage) => imported.importedAdd({ from, name }, storage),
  importedAddUrl: ([url], _s, storage) => imported.importedAddUrl(url, storage),
  importedAddText: ([title, body], _s, storage) => imported.importedAddText(title, body, storage),
  paperFront: ([view, width, tick, focus, picks], _store, storage) => paperFront({ view, width, tick, focus, picks }, storage),
  // Mail (mail.ts): the phone's copy is sealed under app:/data/mail by the platform cipher (the native pair mailSeal/mailOpen, mail-seal.ts); "Show original" is written under app:/cache/mail-*.html.
  mailBox: ([address, _acct], _store, storage) => mail.mailBox(address, { storage }),
  mailFrame: ([address], _store, storage) => mail.mailFrame(address, { storage }),
  mailSync: ([address], _store, storage) => mail.mailSync(address, { storage }),
  mailMessage: ([address, original, _acct], _store, storage) => mail.mailMessage(address, original, { storage }, String(_acct ?? '')),
  mailWindowMessage: ([address, _acct], _store, storage) => mail.mailWindowMessage(String(address ?? ''), String(_acct ?? ''), { storage }),
  mailCompose: ([address], _store, storage) => mail.mailCompose(address, { storage }),
  mailSaveDraft: ([address, to, subject, body]) => mail.mailSaveDraft(address, to, subject, body),
  mailApprovalEmail: ([address, draft]) => mail.mailApprovalEmail(address, draft),
  // The approval page opens in the radio's shared web layer (the one the bar reads), only on the paper's origin (mail.ts reviewLink).
  mailReviewOpen: ([url], _s, storage, native) => mail.mailReviewOpen(url, (u) => radioBridge.queueAct(storage as never, native as never, 'openWeb', u)),
  mailMarkUnread: ([address]) => mail.mailMarkUnread(address),
  mailNoteSelect: ([last, unreadMsg, askMsg, spoken, reviewMsg]) => ({ text: mail.noteOf(last, unreadMsg, askMsg, spoken, reviewMsg) }),
  // Retrieval (retrieval-live.ts): the voice turn's ask (native raises it, the answer goes back through one native op) and the launcher's paper-wide search.
  retrievalServe: ([id, words, pageTitle, pageAddress, now, facts], _s, storage) => retrievalServe({ id, words, pageTitle, pageAddress, now, facts }, storage),
  paperSearch: ([q, local]) => paperSearch(q, local),
  mailAsk: ([address, question]) => mail.mailAsk(address, question),
  // The full-screen chat surface (chat.ts), its dictation composer (composer.ts) and skill macros (skill-macros.ts).
  chatView: ([layer, ask, target, pickerQuery, pickerOn, targetMenuOn, skills, atts, dict, cv, liveVoice, _signedOut]) => chat.chatView({ layer, ask, target, pickerQuery, pickerOn, targetMenuOn, skills, atts, dict, cv, liveVoice }),
  chatDraftLoad: ([target, _signedOut], _s, storage) => chat.chatDraftLoad(target, storage as never),
  chatDraftSave: ([target, text, _signedOut], _s, storage) => chat.chatDraftSave(target, text, storage as never),
  chatAttachmentsView: ([_signedOut]) => chat.chatAttachmentView(),
  chatPickFiles: ([ps, turnId, _signedOut], _s, storage) => chat.chatPickFiles(ps, turnId, storage as never),
  chatAttachmentRemove: ([index]) => chat.chatAttachmentRemove(index),
  chatAttachmentClear: ([_signedOut]) => chat.chatAttachmentClear(),
  chatSendPlan: ([text, target, skills, atts]) => chat.chatSendPlan({ text, target, skills, attachments: atts, offline: (skills as { offline?: unknown } | null)?.offline === true }),
  skillsView: ([query, _signedOut], _s, storage) => skillMacros.skillsView(query, storage),
  skillsRefresh: ([query, _signedOut], _s, storage) => skillMacros.skillsRefresh(query, storage),
  skillMacroInsert: ([text, slug, caret]) => skillMacros.insertMacroText(text, slug, caret),
  dictationView: async () => composer.dictationSnapshot(),
  dictationAct: ([op, text, caret, _signedOut]) => composer.dictationAct(String(op ?? ''), String(text ?? ''), Number(caret) || 0),
  // The learned reprompt (reprompt.ts): the context in, the cached/accepted placeholder out (text may be "").
  repromptView: ([signedIn, mode, target, pageKind, daypart, title, _signedOut], _s, storage) => reprompt.repromptView({ signedIn, mode, target, pageKind, daypart, title }, storage as never),
};
// `bindStore` hands the signed-in seam (api.ts) the secret store of this answer, where the key is kept; it reads nothing here.
let platformSeen = '';
/** Tests that share a process: forget the platform an earlier answer saw. */
export function resetPlatformSeen(): void { platformSeen = ''; }
// Exact gives each turn of an answer 100 ms of processor time and FAILS a mutation on its first overrun, with no retry. A signed-in simulator run saw these three dropped at 101 to 262 ms (the hold fourteen times over two
// runs, the write twice, sign-out twice: sign-out then left its marker, its stamp and the account's data). Ending the turn inside every loop did not stop it: the time is not in one stretch of our code, and where it goes
// is not known (docs/problems/turns-run-over-exacts-100-ms-budget-and-are-dropped-2026-11-28.md). `turnBudgets` is Exact's own setting for this (its reference, "On Hermes each turn of an answer"); with 400 ms a
// whole run dropped none. Exact reads it at build time, so it stays a literal map; turn-budgets.test.ts reads this line, so it stays on one.
// Sign-out gets the most Exact allows: a dropped sign-out leaves data behind, nothing else happens on the page while it runs, and no phone has been measured. The radio's two run every second with the interface in use,
// so they get what was measured to be enough and no more.
export const turnBudgets = { radioHold: 400, radioWrite: 400, accountSignOut: 1000 };
export const answer: Answer = async (source, args, store, storage, native) => {
  adoptNative(native as never, source);
  bindStore(store as never);
  // The platform is the Contract's fact, passed to the sources that can change the account. Before one
  // has answered, the native handle is probed; on Android that probe is NotSupported (native), so an
  // unfinished sign-out waits for an account source rather than skipping Apple's native wipe.
  if (source === 'accountState') { const p = String((args as unknown[])[3] ?? ''); if (p !== '') platformSeen = p; }
  if (source === 'choirAuth') { const p = String((args as unknown[])[1] ?? ''); if (p !== '') platformSeen = p; }
  // The first answer after a launch finishes a sign-out that was cut short, or wipes another account's data (account.ts settleAccount).
  // Once held (accountSettled), no later answer probes the native accountStores capability again: that was one native round-trip per answer.
  if (source !== 'accountSignOut' && !accountSettled()) await settleAccount(storage, store, await accountNative(native as never, platformSeen), { platformKnown: platformSeen !== '' });
  if (source === 'accountSignOut') return sources[source](args, store, storage, native);
  // Playback/loading telemetry: load the bounded ring buffer once, mark the start of a turn for lap timing, and
  // coalesce writes at the answer boundary (urgent errors/loop detections flush at once; a write never blocks recording).
  bindTelemetryStorage(storage as never);
  const tEpoch = telemetryEpoch();
  const entryGen = accountGeneration();
  // Run demo leftover cleanup and telemetry load concurrently on first boot so they never serialize on cold launch.
  await Promise.all([
    !demoLeftoversSettled() ? clearDemoLeftovers(storage) : Promise.resolve(),
    ensureTelemetryLoaded(storage as never).catch(() => undefined),
  ]);
  resetLapClock();
  // If sign-out wiped telemetry while ensureTelemetryLoaded was awaiting disk, do not start a stale diagnosticSend under the new epoch.
  if (source === 'diagnosticSend' && (tEpoch !== telemetryEpoch() || entryGen !== accountGeneration())) return diagnosticsStatus();
  try {
    return await sources[source](args, store, storage, native);
  } finally {
    if (tEpoch === telemetryEpoch()) {
      try { await flushTelemetryIfDue(storage as never); } catch { /* telemetry never breaks an answer */ }
    }
  }
};
