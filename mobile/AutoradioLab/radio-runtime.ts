// The radio runtime: the store, the director and the deck driver, in shared code. It is what RunSheetPlayer.swift was: nothing else decides what is heard. The sound is the deck
// (Deck.swift on iPhone, Kotlin on Android: docs/reference/exact/deck.md); this module hands it items and reads its journal.
//
// The loop. Shared code may be frozen while audio plays on a locked iPhone, so the deck HOLDS the next entries (every ready entry, up to the sheet bound of 100, only those whose sound needs no fetch) and plays on by
// itself. Whenever shared code runs it `pump`s: it reads the deck's state, reads the journal lines it has not read (numbered, never reused), makes the director's calls for each in
// order (an end is the entry's end; a `started` for an entry the deck played alone airs that entry on the sheet), starts what the director commands (resolving the words first: a
// story to fetch, a page, a book, a take, a file), acknowledges the lines it read, and keeps the deck's held list equal to the sheet's next entries.
//
// What stays native, and why: the sound and the facts only the audio code knows (`NativeFacts`: a turn is open, what is left of the spoken entry, the audio being played and where).
// Nothing here is stored but the sheet's own file (the store's `Storage`), which is the store's, under app:/data, and the listener's place beside it (`place`, listen-place.ts): what was on air,
// where in it, and whether the listener had paused it, so a relaunch takes the radio up where the listener left it.
import { lap, resetLapClock } from './lap.ts';
import { Director, previousRestartsCurrent, plan as planEntry, type Command, type Words } from './radio-director.ts';
import { RunSheetStore, NO_REPORT, type AirReport, type Poster, type Storage } from './runsheet-store.ts';
import { audioSpec, displayTitle, estimateSeconds, kindWord, videoOf, videoPublishedOf, videoTwinOf } from './runsheet-entries.ts';
import type { AudioTwin } from './shows-normalize.ts';
import { clockLabel } from './radio-model.ts';
import { clock, now as clockNow } from './clock.ts';
import { item as deckItem, deckRunning, DECK_HELD_MAX, type DeckEvent, type DeckItem, type DeckPort, type DeckState } from './deck.ts';
import { syncHeld } from './deck-ops.ts';
import { stripCitations } from './citation-text.ts';
import { parseEpisodeKey } from './podcast-model.ts';
import { firstArtwork, firstImageOf } from './artwork.ts';
import { refusedHere } from './refused.ts';
import type { Entry } from './runsheet-model.ts';
import { decodePlace, encodePlace, paragraphAt, placeDue, resumeText, shouldAutoplayOnLaunch, type ListenPlace } from './listen-place.ts';
import { digestOf } from './radio-follow.ts';
import { recordPlayback, type PlaybackAction } from './telemetry.ts';
import { currentVoicePreference, pickSegmentVoice, VOICES } from './voice-choice.ts';

/** A reason code only: never a raw message, URL or body. Known internal messages map to short codes; anything else is 'failed'. */
function reasonCodeOf(s: string): string {
  const t = s.toLowerCase();
  // A clip failure first: the deck's own words ("clip locate failed: ...", "clip fingerprint unusable") and ours ("the clip could not be relocated") say which step failed.
  if (/clip.*(relocat|record|missing)/.test(t)) return 'clip_record_missing';
  if (/clip.*unusable|fingerprint/.test(t)) return 'clip_fingerprint_unusable';
  if (/clip.*fetch/.test(t)) return 'clip_fetch_failed';
  if (/clip.*disagree/.test(t)) return 'clip_disagree';
  if (/clip.*locate|clip.*window|\bclip\b/.test(t)) return 'clip_locate_failed';
  if (/engine/.test(t)) return 'engine_failed';
  if (/story|words/.test(t)) return 'story_load_failed';
  if (/page/.test(t)) return 'page_load_failed';
  if (/book/.test(t)) return 'book_load_failed';
  if (/take/.test(t)) return 'take_unavailable';
  if (/file/.test(t)) return 'file_unavailable';
  if (/interrupt/.test(t)) return 'interruption';
  if (/route/.test(t)) return 'route_lost';
  return 'failed';
}

/** How many next entries the deck is kept holding: a dozen is minutes of speech, and building (and handing over) a hundred in one turn went over Exact's 100 ms of CPU (`radioHold` took 145-169 ms in the proof). */
const HOLD_AHEAD = Math.min(12, DECK_HELD_MAX);

export type NativeFacts = {
  /** The listener's turn is open: the end of an entry waits for it. */
  turnOpen: boolean;
  /** What of the spoken entry is still to be said, from the start of its sentence; "" when unknown. */
  remainder: string;
  /** The audio being played now (not spoken) and where it is, for keeping the place while an answer speaks. */
  audio?: { url: string; title: string; show: string; start: number; end?: number; episode_id?: string; elapsed: number };
  position: { block: number; seconds: number };
  remote?: { elapsed: number; duration: number };
  wants: boolean;
  /** The app is in front (not backgrounded, the phone not locked): native's own fact, the one the voice already uses to give the microphone up. A host that does not say is in front (the page's visibility still gates). */
  foreground: boolean;
  /** Live playback speed (0.5..3, default 1.0) from native `BarTracker.shared.speed`. */
  speed?: number;
  /** Native voice cards' preference for Mesm: 'auto' or a pinned Mesm id; absent uses shared voice-choice.ts's own preference. */
  voicePreference?: string;
  /** Mesm voices installed in the app the native speaker can synthesize, when the host reports them. */
  voiceAvailable?: readonly string[];
  /** True when the host bundles only the four-voice compact Mesm cast (iOS 1.2). */
  voiceCompact?: boolean;
};
export const NO_FACTS: NativeFacts = { turnOpen: false, remainder: '', position: { block: 0, seconds: 0 }, wants: false, foreground: true, speed: 1 };

/** What the phone fetches before the deck is told: the sound of these is not in the entry. Each answers undefined when it cannot be had. */
export type Resolvers = {
  story(route: string): Promise<Words | undefined>;
  webPage(url: string, title: string): Promise<Words | undefined>;
  book(id: string, at: number): Promise<Words | undefined>;
  /** The phone's copy of a take's audio (an address the deck can play). */
  take(id: string): Promise<{ url: string } | undefined>;
  /** The phone's copy of an audio file in Files. */
  file(address: string): Promise<{ url: string } | undefined>;
  /** The picture for a podcast episode or clip, from what the phone already holds (the cached feed's episode and show artwork): synchronous, never a request. "" when none. */
  artwork(episodeId: string | undefined, show: string): string;
  /** A podcast clip's server row as JSON (fingerprint included) when this phone holds a usable fingerprint for it, else "" (clips.ts `clipRecordFor`). Synchronous, never a request. */
  clipRecordSync?(clipId: string): string;
  /** A podcast clip's server row as JSON, fetching the clip set on a cache miss (clips.ts `ensureClipRecord`). */
  clipRecord?(clipId: string, route?: string): Promise<string>;
  /** The podcast episode that is this YouTube video (shows-normalize.ts, from the episodes the phone already holds): synchronous, never a request. Undefined when there is none. */
  twin(v: { entryId: string; videoId: string; title: string; channel: string; publishedAt?: string }): AudioTwin | undefined;
};

export type DeskState = { notice: string; writing: boolean; dry: boolean };

/** What the screens read of the queue (queue.contract's `QueueInfo`), and what the bar's overlay and the Autoradio page read besides. */
export type QueueView = {
  onAir: boolean; current: string; currentKind: string; audio: boolean; playing: boolean; starting: boolean; paused: boolean; waiting: boolean; clip: boolean;
  keepTitle: string; canOpenEpisode: boolean; elapsed: number; spokenElapsed: number; duration: number; elapsedLabel: string; remainingLabel: string; fraction: number;
  message: string; notice: string; writing: boolean; dry: boolean;
};

export type RuntimeDeps = {
  deck: DeckPort;
  storage?: Storage; poster?: Poster; now?: () => Date; backoffNow?: () => number; generation?: () => number;
  resolvers?: Partial<Resolvers>;
  native?: { facts(): Promise<NativeFacts> };
  /** Told after anything the screens read changed. */
  onChange?: () => void;
  /** What plays when nothing is ahead (the director's `fill`): the paper's front stories the phone holds and the sheet does not. */
  fill?: (removed: ReadonlySet<string>) => Entry[];
  /** Whether a story's words are already held (the writer's prefetch), and the fetch that holds them.
   *  A pump must not fetch: an answer that waits on the network is let go, and its deck call with it. */
  hasWords?: (route: string) => boolean;
  prefetchWords?: (route: string) => Promise<void>;
  /** Where the listener's place is kept (listen-place.ts): read once at the restore, written by `savePlace` (a mutation). None: the relaunch starts entries from their beginning and never as paused. */
  place?: Storage;
  /** Listener and playback outcome signals forwarded to the local taste model (radio-taste.ts). */
  onListenerSignal?: (ev: { kind: 'heard' | 'skipped' | 'failed' | 'removed' | 'cleared' | 'kept'; entry: Entry; report?: AirReport }) => void;
  /** An entry just went on air: record its pre-outcome engagement forecast. */
  onEntryStarted?: (entry: Entry) => void;
};

const SPEAKS = new Set<Entry['kind']>(['opening', 'transition', 'story', 'answer', 'result']);
/** What the voice names a spoken entry (its segment): the entry's kind for the ones it distinguishes, a story for the rest. */
const segmentOf = (k: Entry['kind']): string => (k === 'opening' || k === 'transition' || k === 'answer' || k === 'result' || k === 'mail' ? k : 'story');

/** A title as the voice may say it: one line, no trailing punctuation, not too long, and never an address, a route or an id (those come out as ''). */
function crisp(t: string): string {
  let s = t.replace(/\s+/g, ' ').trim().replace(/[\s.!?:;,\u2014-]+$/u, '');
  if (/^(?:https?:|pub:|rs:|clip:|episode:|file:|take:|\/)/i.test(s) || /^[a-z]{1,2}-[0-9a-f]{8,}/i.test(s) || /^[0-9a-f-]{24,}$/i.test(s)) return '';
  if (s.length > 80) { s = s.slice(0, 80); const sp = s.lastIndexOf(' '); if (sp > 40) s = s.slice(0, sp); s = s.replace(/[\s.!?:;,\u2014-]+$/u, ''); }
  return s;
}
/** What the voice calls an entry in a signpost: a podcast by its show (else its title), anything else by its title. */
function nameOf(e: Entry): string {
  if (e.kind === 'clip' || e.kind === 'episode') return crisp(e.source?.label ?? '') || crisp(e.title);
  return crisp(displayTitle(e));
}

/** The one sentence the radio says when it opens by itself on an entry already under way (owner, 2026-12-18: "I just open the app and it opens straight into the middle of a podcast. Very jarring"):
 *  the time of day, what it is picking up with (a podcast by its show), and up to two stories after it. '' for an opening or a transition, which are introductions already. Pure: the clock is `now`. */
export function buildWelcomeBackLine(air: Entry, ahead: readonly Entry[], now: Date): string {
  if (air.kind === 'opening' || air.kind === 'transition') return '';
  const h = now.getHours();
  const opener = h < 12 ? 'Good morning' : h < 18 ? 'Good afternoon' : 'Good evening';
  const names: string[] = [];
  for (const e of ahead) {
    if (names.length >= 2) break;
    if (e.kind === 'transition' || e.kind === 'opening') continue;
    const n = nameOf(e);
    if (n !== '' && !names.includes(n)) names.push(n);
  }
  const now_ = nameOf(air);
  return `${opener}, picking up ${now_ === '' ? 'where you left off' : 'with ' + now_}${names.length > 0 ? ' — and after that, ' + names.join(' and ') : ''}.`;
}
/** The id of the transient line spoken before `airId`: never on the sheet, never posted (a deck item only). */
const WELCOME_PREFIX = 'welcome-back-';
const welcomeId = (airId: string): string => WELCOME_PREFIX + airId;
/** Maps a welcome-back item id back to the entry it introduces; other item ids pass through unchanged. */
const targetItemId = (itemId: string): string => (itemId.startsWith(WELCOME_PREFIX) ? itemId.slice(WELCOME_PREFIX.length) : itemId);

export class RadioRuntime {
  readonly store: RunSheetStore;
  readonly director: Director;
  private deck: DeckPort;
  private lastWhy: DeckState['why'] | undefined;
  private lastWhyItem = '';
  private resolvers: Partial<Resolvers>;
  private native?: { facts(): Promise<NativeFacts> };
  private onChange?: () => void;
  private onListenerSignal?: RuntimeDeps['onListenerSignal'];
  private now: () => Date;
  private hasWords: (route: string) => boolean = () => true;                 // a host with no prefetcher (tests, the web) starts from its resolver
  private prefetchWords: (route: string) => Promise<void> = async () => undefined;
  private facts: NativeFacts = NO_FACTS;
  private deckState?: DeckState;
  /** The time the voice has run on the spoken entry on air (milliseconds): counted from the device's clock while the deck says it plays, held when it does not. A spoken entry may carry no estimate (one played from a paper page
   *  before its words are loaded), and the page still shows the time heard; `last` is the clock at the last read while playing, -1 when it was not. */
  private spoken = { id: '', ms: 0, last: -1 };
  /** True when `useFacts` just populated fresh native facts in this turn, so an immediately-following pump skips a redundant `radioFacts` round-trip. */
  private factsFresh = false;
  /** Per-entry measured 1.0x block durations from `DeckState.place` (Empirical-Bayes calibration for spoken seek bar). */
  private blockDurations: { id: string; digest: string; units: Map<number, { length: number; total: number }> } = { id: '', digest: '', units: new Map() };
  /** Shared voice-choice.ts assignment state for native deck items (the same rules as deck-web.ts: bounded item replay map, no adjacent repeat); dies with this runtime on sign-out. */
  private itemVoices = new Map<string, string>();
  private lastAssignedVoice = '';
  private castIndex = 0;
  /** Voice-fact signature last seen; a pin/availability/cast change invalidates the held queue so keepHeld re-sends its items. */
  private voiceSignature: string | undefined;
  private voiceChanged = false;
  /** Cached 1.0x word-count prior for the current entry's handed text so 2 Hz polls never re-split the whole story. */
  private spokenPriorCache: { id: string; text: string; sec: number } = { id: '', text: '', sec: 0 };
  /** One-shot launch milestone markers (device ms) to prove first-sound latency in diagnostic reports. */
  private launchPlayNoted = false;
  private launchSoundNoted = false;
  private desk: DeskState = { notice: '', writing: false, dry: false };
  /** The items handed to the deck (played or held), by entry id: what a journal line is read against. */
  private known = new Map<string, DeckItem>();
  private lastSeq = 0;
  /** Entries the director commanded to start, not yet handed to the deck (the pump decides after reading every line whether the deck already has them). */
  private pendingStarts: Entry[] = [];
  private chain: Promise<unknown> = Promise.resolve();
  /** A sign-out moves it: work that began before it is dropped. */
  private epoch = 0;

  constructor(d: RuntimeDeps) {
    this.now = d.now ?? clockNow;
    this.deck = d.deck; this.resolvers = d.resolvers ?? {}; this.native = d.native; this.onChange = d.onChange;
    this.onListenerSignal = d.onListenerSignal;
    this.hasWords = d.hasWords ?? this.hasWords; this.prefetchWords = d.prefetchWords ?? this.prefetchWords;
    this.placeStore = d.place;
    this.store = new RunSheetStore({ storage: d.storage, poster: d.poster, now: d.now, backoffNow: d.backoffNow, generation: d.generation });
    this.director = new Director(this.store, {
      turnOpen: () => this.facts.turnOpen,
      spokenPaused: () => this.deckState?.why === 'paused_listener',
      spokenRemainder: () => (this.facts.remainder === '' ? undefined : this.facts.remainder),
      audioPlace: () => this.facts.audio,
      canAir: (e) => this.canAir(e),
      aheadChanged: () => { this.chain = this.chain.then(() => this.keepHeld()).then(() => undefined, () => undefined); },       // in the pump's chain: the answer that pumps waits for it (a native call started outside an answer is never run)
      onChange: () => this.onChange?.(),
      onListenerSignal: d.onListenerSignal,
      onEntryStarted: d.onEntryStarted,
      fill: d.fill,
    });
    this.director.onCommand = (c) => this.command(c);
  }

  // ---- the listener's verbs (the queue) ----

  /** One telemetry transition: IDs, kind, segment, clip, track and a reason code only (never titles, text or URLs). */
  private note(action: PlaybackAction, id: string, reason: string, extra: { kind?: string; segment?: string; clip?: string; track?: string; position?: number } = {}): void {
    try {
      const e = id ? this.store.entry(id) : undefined;
      const it = id ? this.known.get(id) : undefined;
      const spec = e ? audioSpec(e) : undefined;
      recordPlayback(action, {
        entry: id, kind: extra.kind ?? e?.kind ?? it?.kind ?? '', segment: extra.segment ?? (e ? segmentOf(e.kind) : it?.segment ?? ''),
        clip: extra.clip ?? e?.source?.clip_id ?? '', track: extra.track ?? spec?.episode_id ?? '', reason, ...(extra.position !== undefined ? { position: extra.position } : {}),
        at: clock.ms,
      });
    } catch { /* telemetry never breaks playback */ }
  }
  /** Play this now. What was on air is cut at where it was; what was ahead stays ahead. */
  play(e: Entry, words?: Words): void { this.parked = undefined; this.dropWelcome(); this.director.playNow(e, words, this.report()); }
  playNext(e: Entry, words?: Words): void { this.director.playNext(e, words); }
  queue(e: Entry, words?: Words): void { this.director.queue(e, words); }
  remove(index: number): void { this.director.remove(index); }
  playUpcoming(index: number): void { this.parked = undefined; this.dropWelcome(); this.director.playUpcoming(index); }
  clear(): void { this.director.clearUpcoming(); }
  /** Skip, next, a swipe on the card, the lock screen's next: one op. A clip the listener explicitly chose "Keep listening" on settles as heard/finished rather than skipped. */
  skip(): void {
    const air = this.store.onAir();
    const rep = this.report();
    this.parked = undefined;
    const lead = this.lead;
    if (air && lead && lead.air === air.id && this.deckState?.item === lead.id) {
      // The welcome-back line is what plays: a skip ends the line and goes on into the entry the line was introducing. The entry itself is not skipped (it was never heard, and is not the listener's to skip yet).
      this.note('advance', air.id, 'skip_welcome');
      this.lead = undefined; this.welcomePending.delete(air.id);
      this.chain = this.chain.then(async () => { const s = await this.deck.play(lead.item); if (s) this.deckState = s; this.deckDirty = true; await this.keepHeld(false); }).then(() => undefined, () => undefined);       // in the pump's chain, as a stop is: the answer that pumps waits for it
      return;
    }
    if (air && air.kind === 'clip' && this.kept.has(air.id)) {
      this.note('advance', air.id, 'keep_end_finish');
      this.director.wants = true;
      this.director.finish(air.id, true, rep);
      // `finish` clears `playingId` before `airedEnded`, so when nothing is ahead to start next, `reconcile` does not emit `stop`; stop the deck explicitly so the episode stops sounding.
      if (!this.store.onAir()) this.command({ kind: 'stop', gen: this.director.generation });
      return;
    }
    if (air) { this.welcomePending.delete(air.id); this.note('advance', air.id, 'skip'); }
    this.director.next(rep);
  }
  /** Play or pause what is on air; with nothing on air, start what is next (or say the host should open the radio). */
  async toggle(): Promise<'paused' | 'resumed' | 'started' | 'nothing'> {
    const st = await this.deck.state(); this.deckState = st;
    const air = this.store.onAir();
    if (air && this.parked === air.id) {
      // The listener had paused it before the relaunch: Play takes it up at its place (the deck has never been handed it in this launch, so a `resume` would play the deck's next held item instead).
      this.note('resume', air.id, 'parked_resume');
      this.parked = undefined; this.pauseStamp = undefined; this.restoredPause = undefined; this.livePauseAt = undefined; this.pauseEpoch += 1; this.listenerPaused = false; this.director.wants = true;
      if (st.item !== air.id && !this.pendingStarts.some((e) => e.id === air.id)) this.pendingStarts.push(air);
      await this.pump();
      return 'resumed';
    }
    if (air) {
      if (deckRunning(st.why)) { this.note('pause', air.id, 'listener'); this.pauseEpoch += 1; this.listenerPaused = true; this.pauseStamp = undefined; this.restoredPause = undefined; this.livePauseAt = undefined; await this.deck.act('pause'); return 'paused'; }
      this.note('resume', air.id, 'listener');
      this.pauseEpoch += 1; this.listenerPaused = false; this.pauseStamp = undefined; this.restoredPause = undefined; this.livePauseAt = undefined;
      await this.deck.act('resume'); return 'resumed';
    }
    this.director.advanceIfIdle();
    return this.store.onAir() ? 'started' : 'nothing';
  }
  /** Pause what is playing and only that: a second call, or nothing on air, changes nothing (never plays, never starts the radio). The Shows page's YouTube player takes the one audible source with it. */
  async pauseIfPlaying(): Promise<boolean> {
    const air = this.store.onAir();
    if (!air || this.parked === air.id) return false;
    const st = await this.deck.state(); this.deckState = st;
    if (!deckRunning(st.why)) return false;
    const nowAir = this.store.onAir();
    if (!nowAir || this.parked === nowAir.id) return false;
    this.note('pause', nowAir.id, 'listener');
    this.pauseEpoch += 1;
    this.listenerPaused = true;
    this.pauseStamp = undefined;
    this.restoredPause = undefined;
    this.livePauseAt = undefined;
    await this.deck.act('pause');
    return true;
  }
  /** The listener's pause or the voice's yield: the deck's transport. */
  async act(op: 'pause' | 'resume' | 'stop' | 'clearEnd'): Promise<void> {
    const air = this.store.onAir();
    if (air && (op === 'pause' || op === 'resume')) this.note(op, air.id, 'transport');
    await this.deck.act(op);
  }
  /** The deck's state as it is now (what the page models read: a podcast's place). */
  deckNow(): Promise<DeckState> { return this.deck.state(); }
  /** Back: the start of this entry when it has gone on a little (or it is audio), else the entry before it. */
  async previous(): Promise<void> {
    const st = await this.deck.state(); this.deckState = st;
    const air = this.store.onAir();
    const how = this.director.previous({ block: st.block, seconds: st.seconds, isRemoteAudio: air !== undefined && audioSpec(air) !== undefined });
    if (how === 'seekStart') { if (air) this.note('seek', air.id, 'previous'); await this.deck.act('seekStart'); }
    else if (how === 'restart' && air) { this.note('recover', air.id, 'previous_restart'); const it = this.known.get(air.id); if (it) await this.deck.play(it); }
  }
  /** "Keep listening": the clip stops being a clip without restarting or rebuffering the stream (`clearEnd`); the episode goes on continuously from where it is. */
  async keepListening(): Promise<void> { await this.keepEnd(); }
  /** "Keep listening" with no restart: the deck stops ending the clip (`clearEnd`), the entry is recorded as kept (the run sheet's view and the episode page read it) and the screens are told. Nothing when no clip is on air. */
  async keepEnd(episodeId = ''): Promise<void> {
    const air = this.store.onAir(), spec = air ? audioSpec(air) : undefined;
    if (!air || !spec || !spec.is_clip || this.kept.has(air.id)) return;
    if (episodeId !== '' && spec.episode_id !== episodeId) return;                          // the page asked about another episode than the one on air
    const st = await this.deck.state(); this.deckState = st;                               // the deck's own word first: the clip may have ended and the deck gone on to the next (its ended line not pumped yet)
    if (st.item !== air.id || st.why === 'stopped' || st.why === 'empty' || this.kept.has(air.id)) return;
    const after = await this.deck.act('clearEnd');
    if (!after || after.why === 'empty') return;                              // the deck did not take it: the clip would still end, so it is not recorded as kept
    this.kept.add(air.id);
    const prev = this.known.get(air.id);
    if (prev) this.known.set(air.id, { ...prev, end: 0, clipRecord: '' });
    this.note('hold', air.id, 'keep_end');
    this.onListenerSignal?.({ kind: 'kept', entry: air });
    this.onChange?.();
  }
  isKept(id: string): boolean { return this.kept.has(id); }
  /** What the deck is speaking now: the programme's headline and, for a paper story, its route (what the Autoradio page names an untitled entry by). */
  programme(): { title: string; route: string } {
    const air = this.store.onAir(), it = air ? this.known.get(air.id) : undefined;
    return { title: it?.title ?? '', route: it?.document.startsWith('pub:') ? it.document.slice(4) : '' };
  }
  async seekBy(seconds: number): Promise<void> { const air = this.store.onAir(); if (air) this.note('seek', air.id, 'seek_by'); await this.deck.act('seekBy', seconds); }
  async seekTo(seconds: number): Promise<void> { const air = this.store.onAir(); if (air) this.note('seek', air.id, 'seek_to', { position: seconds }); await this.deck.act('seekTo', seconds); }
  setDesk(d: DeskState): void { this.desk = d; this.onChange?.(); }
  /** A turn ended: an entry that ended over the listener's words is closed now. */
  async turnEnded(): Promise<void> { await this.refreshFacts(); this.director.turnEnded(this.report()); await this.pump(); }

  // ---- the screens' view ----

  view(): QueueView {
    const air = this.store.onAir(), st = this.deckState;
    const spec = air ? audioSpec(air) : undefined;
    const why = st?.why ?? 'empty';
    const onLead = this.leadOn(st), duration = onLead ? 0 : st?.duration ?? 0, raw = air && spec ? (onLead ? this.lead?.item.seconds ?? 0 : st?.seconds ?? 0) : 0;      // while the welcome-back line speaks, the entry shows the place it will take up at
    const elapsed = duration > 0 ? Math.min(raw, duration) : raw;       // the audio's place can run a moment past its length before the deck ends it: never shown past the end
    return {
      onAir: air !== undefined, current: air ? displayTitle(air) : '', currentKind: air ? kindWord(air) : '', audio: spec !== undefined,
      playing: air !== undefined && why === 'playing', starting: air !== undefined && why === 'starting', paused: air !== undefined && (why === 'paused_listener' || why === 'paused_system' || this.parked === air.id), waiting: why === 'held_session',
      clip: (spec?.is_clip ?? false) && !(air && this.kept.has(air.id)), keepTitle: air && spec ? (spec.show === '' ? spec.title : `${spec.title} (${spec.show})`) : '', canOpenEpisode: spec?.episode_id !== undefined && parseEpisodeKey(spec.episode_id) !== null,
      elapsed, spokenElapsed: air && !spec && this.spoken.id === air.id ? Math.floor(this.spoken.ms / 1000) : 0, duration, elapsedLabel: air && spec ? clockLabel(elapsed) : '',
      remainingLabel: air && spec && duration > 0 ? '-' + clockLabel(Math.max(0, duration - elapsed)) : '', fraction: spec && duration > 0 ? Math.min(1, Math.max(0, elapsed / duration)) : 0,
      message: this.pageMessage(air !== undefined && (why === 'paused_listener' || why === 'paused_system')), notice: this.desk.notice, writing: this.desk.writing, dry: this.desk.dry && !this.desk.writing,
    };
  }

  // ---- the loop ----

  /** Read the deck and act on what it says. One at a time; safe to call as often as shared code runs. */
  pump(opts?: { freshFacts?: boolean }): Promise<void> {
    const fresh = opts?.freshFacts === true;
    const run = this.chain.then(async () => { await this.pumpOnce(fresh); if (this.pendingStarts.length > 0 && !this.inPump) await this.pumpOnce(false); });
    this.chain = run.catch(() => undefined);
    // what was appended to the chain meanwhile (a stop, the held list) is waited for too
    return run.then(async () => { let c: Promise<unknown>; do { c = this.chain; await c; } while (c !== this.chain); });
  }

  private async refreshFacts(): Promise<void> { if (this.native) { try { this.noteFacts(await this.native.facts()); } catch { /* keep the last */ } } }

  /** Current playback position for the entry on air (used when voice turnOps skip an entry outside director.next). */
  airReport(): AirReport { return this.report(); }

  private report(): AirReport {
    const st = this.deckState;
    const air = this.store.onAir();
    return st && st.item !== '' && (!air || st.item === air.id) ? { block: st.block, seconds: st.seconds } : NO_REPORT;
  }

  private async pumpOnce(freshFacts = false): Promise<void> {
    this.pumpCount += 1;
    const epoch = this.epoch;
    await RadioRuntime.turnEnd();
    lap('hold: pump: begin');
    const skipFacts = freshFacts || this.factsFresh;
    this.factsFresh = false;
    if (!skipFacts) {
      await this.refreshFacts();
      // Async native bridge wait updates clock.ms across an await boundary; reset turn baseline so prior elapsed time is never misreported as a synchronous JS turn overrun.
      resetLapClock();
    }
    lap('hold: pump: facts refreshed');
    let st: DeckState;
    try { st = await this.deck.state(); } catch { return; }              // the deck could not be read: it is not an empty deck. Nothing is decided from nothing; the next pump reads again
    lap('hold: pump: deck state read');
    if (epoch !== this.epoch) return;
    this.deckState = st;
    this.observePlace(st.place);
    this.deckDirty = false;
    // State transitions the deck reports without a journal line (held session/engine, pause, resume after hold).
    if (st.why !== this.lastWhy || st.item !== this.lastWhyItem) {
      const prev = this.lastWhy;
      if (st.why === 'held_session' || st.why === 'held_engine') this.note('hold', st.item || this.store.onAir()?.id || '', st.why);
      else if (st.why === 'paused_listener' && prev !== undefined && deckRunning(prev)) this.note('pause', st.item || this.store.onAir()?.id || '', 'deck_paused');
      else if (st.why === 'playing' && (prev === 'held_session' || prev === 'held_engine')) this.note('recover', st.item || this.store.onAir()?.id || '', 'hold_ended');
      this.lastWhy = st.why; this.lastWhyItem = st.item;
    }
    this.inPump = true;
    const lines = st.journal.filter((l) => l.seq > this.lastSeq).sort((a, b) => a.seq - b.seq);
    // the last `started` line of each item: a line is "followed by a start of X" when that is later than it (one pass, no slicing per line)
    const lastStart = new Map<string, number>();
    lines.forEach((l, i) => { if (l.type === 'started') lastStart.set(l.item, i); });
    for (let i = 0; i < lines.length; i++) this.read(lines[i], (id) => (lastStart.get(id) ?? -1) > i);
    lap('hold: pump: journal read');
    if (this.lead && st.item !== this.lead.id && this.pumpCount > this.lead.pump) this.lead = undefined;      // the line is over (heard, skipped or replaced; its journal lines are read above): the entry plays
    if (lines.length > 0) {
      this.lastSeq = lines[lines.length - 1].seq;
      await this.deck.ack(this.lastSeq);
    }
    if (epoch !== this.epoch) return;
    await RadioRuntime.turnEnd();
    const starts = this.pendingStarts; this.pendingStarts = [];
    this.inPump = false;
    if (starts.length > 0) console.log(`radio: pump starts ${starts.map((e) => e.id + (this.director.playingId === e.id ? '' : ' (not playing id ' + (this.director.playingId ?? 'none') + ')')).join(', ')}; deck item ${st.item || 'none'}`);
    for (const e of starts) if (this.director.playingId === e.id) await this.startEntry(e, st);
    lap('hold: pump: starts done');
    if (epoch !== this.epoch) return;
    await RadioRuntime.turnEnd();
    await this.keepHeld(!this.deckDirty);
    lap('hold: pump: held list synced');
    this.onChange?.();
  }

  /** One journal line, in order. `startsLater` says whether a later line of the same read started an item: an entry the director is about to start that the deck already started is not started twice. */
  private read(l: DeckEvent, startsLater: (id: string) => boolean): void {
    const known = this.known.get(l.item);
    const air = this.store.onAir();
    switch (l.type) {
      case 'started': {
        // The deck played this entry by itself (it held it): the sheet airs it now, in order.
        if (known && !air && this.director.playingId === undefined && this.director.firstAirable()?.id === l.item) this.store.airedOnAir(l.item);
        this.note('play', l.item, 'deck_started');
        break;
      }
      case 'sounding':
        if (!this.launchSoundNoted) { this.launchSoundNoted = true; this.note('recover', l.item, 'launch_first_sound'); }
        if (known && this.director.playingId === l.item) this.director.started(l.item, known.document || undefined);
        break;
      case 'ended': {
        const endCode = l.end || 'ended';
        this.note('end', l.item, endCode);
        if (l.end === 'failed' || (l.end === 'finished' && !l.rendered)) this.note('error', l.item, reasonCodeOf(l.reason));
        if (!known || this.director.playingId !== l.item) break;
        const report: AirReport = { block: l.block, seconds: l.seconds, at: l.at };      // the deck's own time: after a freeze the end is not posted as heard at the pump's hour
        if (l.end === 'finished' && l.rendered) {
          if (this.director.playingDocument === undefined) this.director.started(l.item, known.document || undefined);
          if (known.kind === 'audio') this.director.remoteEnded(this.director.generation, report); else this.director.documentEnded(known.document, true, report);
        } else if (l.end === 'failed' && known.kind === 'speech' && this.deck.saysWhy) this.director.failedToSpeak(l.item, l.reason);
        else if (l.end === 'failed' || (l.end === 'finished' && !l.rendered)) this.director.failedToStart(l.item, l.reason);
        // skipped, replaced, stopped: the director caused them; nothing to report
        break;
      }
      case 'remote': {
        const air = this.store.onAir();
        if (air) {
          if (l.command === 'next' && air.kind === 'clip' && this.kept.has(air.id)) this.note('advance', air.id, 'keep_end_finish');
          else if (l.command === 'next' || l.command === 'previous') this.note('advance', air.id, `remote_${l.command}`);
          else if (l.command === 'seek') this.note('seek', air.id, 'remote_seek', { position: l.seconds });
          else if (l.command === 'pause') this.note('pause', air.id, 'remote_pause');
          else if (l.command === 'play') this.note('resume', air.id, 'remote_play');
          else if (l.command === 'toggle' && this.deckState?.why === 'playing') this.note('pause', air.id, 'remote_toggle');
        }
        if (l.command === 'pause') {
          const ms = Date.parse(l.at);
          if (Number.isFinite(ms) && ms > 0) {
            this.livePauseAt = { id: targetItemId(l.item), at: ms };
            this.pauseStamp = undefined; this.restoredPause = undefined;
          }
        } else if (l.command === 'play') {
          this.pauseStamp = undefined; this.livePauseAt = undefined; this.restoredPause = undefined;
        }
        this.remote(l);
        break;
      }
      case 'system': {
        const cmd = l.command;
        if (cmd === 'held-dry') this.note('ran_dry', l.item || this.store.onAir()?.id || '', 'held_dry');
        else if (cmd === 'engine-lost') this.note('error', l.item || this.store.onAir()?.id || '', 'engine_lost');
        else if (cmd === 'resume-session-refused') this.note('hold', l.item || this.store.onAir()?.id || '', 'resume_session_refused');
        else if (cmd === 'session-held') this.note('hold', l.item || this.store.onAir()?.id || '', 'session_held');
        else if (cmd === 'session-back') this.note('recover', l.item || this.store.onAir()?.id || '', 'session_back');
        else if (cmd === 'interruption-began') this.note('pause', l.item || this.store.onAir()?.id || '', 'interruption');
        else if (cmd === 'interruption-ended') this.note('resume', l.item || this.store.onAir()?.id || '', 'interruption_end');
        else if (cmd === 'route-lost') this.note('pause', l.item || this.store.onAir()?.id || '', 'route_lost');
        else if (cmd === 'dropped') this.note('error', l.item || this.store.onAir()?.id || '', 'deck_dropped');
        break;
      }
      default: break;
    }
    // an entry the director just commanded to start that the deck has already started (a later line says so) is not started again
    this.pendingStarts = this.pendingStarts.filter((e) => !startsLater(e.id));
  }

  /** A lock-screen or headset command. The deck acted on it at once (Deck.swift `remoteNext`, `remotePrevious`): the line says where the item was when it came, and this makes the sheet agree. */
  private remote(l: DeckEvent): void {
    if (this.lead && l.item === this.lead.id) return;       // a command on the welcome-back line is the line's, not the entry's: the deck skipped or restarted the line, and the entry it introduces plays on from the deck's held list
    const where: AirReport = { block: l.block, seconds: l.seconds, at: l.at };
    if (l.command === 'next') {
      const air = this.store.onAir();
      if (air && air.kind === 'clip' && this.kept.has(air.id)) {
        this.director.wants = true;
        this.director.finish(air.id, true, where);
      } else {
        this.director.next(where);                      // one skip, cut where it was; the next entry the deck played on to is found already playing
      }
    }
    else if (l.command === 'previous') {
      const air = this.store.onAir();
      if (!air) { this.director.previous({ block: 0, seconds: 0, isRemoteAudio: false }); return; }
      const remoteAudio = audioSpec(air) !== undefined;
      // Audio and a spoken entry that has gone on were started again by the deck itself; only "the entry before this one" is left to do.
      if (remoteAudio || previousRestartsCurrent(l.block, l.seconds)) { this.director.previous({ block: l.block, seconds: l.seconds, isRemoteAudio: remoteAudio }); return; }
      const how = this.director.previous({ block: l.block, seconds: l.seconds, isRemoteAudio: false });
      if (how === 'restart') this.deckDirty = true;
      if (how === 'restart') { const it = this.known.get(air.id); if (it) void this.deck.play(it); }
    }
  }

  // ---- commands from the director ----

  private command(c: Command): void {
    // A stop is for what was on air when it was issued. A start that came after it (the skip's replacement, which the deck's `play` puts in the place of what sounds) makes it stale: run late, behind a pump that was
    // fetching words, it would stop the very entry that had just been started (review B1-1). It runs only while the director is still at the generation it was issued in.
    if (c.kind === 'stop') { const gen = c.gen; this.chain = this.chain.then(async () => { if (this.director.generation === gen) await this.deck.act('stop'); }).then(() => undefined, () => undefined); return; }       // in the pump's chain: the answer that pumps waits for it (a native call outside an answer is never run)
    if (this.parked === c.entry.id) return;                    // the listener had paused it before the relaunch: it waits on air, at its place, for Play (`toggle`)
    this.pendingStarts.push(c.entry);
    // Outside a pump (a verb from the screen) nothing reads the journal: pump now, which starts it.
    if (!this.inPump) void this.pump();
  }
  private inPump = false;
  /** True after a fire-and-forget `deck.play` whose native return is `undefined`, until the next real `deck.state()` read. */
  private deckDirty = false;
  /** The listener's own Pause and Play (`toggle`): counted, so a start whose words were being fetched when it was pressed can tell it was paused meanwhile and does not play over it. */
  private pauseEpoch = 0; private listenerPaused = false;
  /** The entry the listener had paused before the relaunch: on air, at its place, not handed to the deck until Play. */
  parked?: string;
  /** The entry the restore found on air and took up (playing or parked): the launch's start is that (radio-bridge.ts `holdInner`). */
  tookUp?: string;
  /** The welcome-back line to speak before an entry the launch took up (by the entry's id): used once, by that entry's first start. */
  private welcomePending = new Map<string, string>();
  /** The welcome-back line the deck is speaking, with the entry it introduces (held right behind it) and the pump that handed it over. */
  private lead?: { id: string; air: string; item: DeckItem; pump: number };
  private leadOn(st: DeckState | undefined): boolean { return this.lead !== undefined && st?.item === this.lead.id; }
  private dropWelcome(): void { this.welcomePending.clear(); this.lead = undefined; }
  /** Where the relaunch takes an entry up (its id): used once, by its first start. */
  private resumeAt = new Map<string, ListenPlace>();
  /** An entry taken up mid-way: the paragraph it was taken up at, the whole text's digest, and the text handed (so the place counts paragraphs of the whole text). */
  private resumeBase = new Map<string, { para: number; digest: string; text: string }>();
  private placeStore?: Storage;
  private savedPlace?: ListenPlace; private savedPlaceAt = 0;
  /** What was last handed the deck for each held id (deck-ops.ts `heldPlan`): a held entry the desk has rewritten since is handed over again. */
  private heldSent = new Map<string, string>();
  /** Clips the listener kept listening to: the episode went on past the clip's end. */
  private kept = new Set<string>();
  /** Story routes and the pulse the writer last tried their words: a failed fetch waits five pulses. */
  private wordsTriedAt = new Map<string, number>();
  /** Failed fetches since the words were last held: at the bound the entry fails and the station goes on. */
  private wordsTries = new Map<string, number>();
  /** Pulse number of the last dispatched start per entry, so a start that is in flight is not sent twice. */
  private startedAt = new Map<string, number>();
  /** Entries a start is running for right now (past its first await). */
  private starting = new Set<string>();
  private pumpCount = 0;

  // ---- YouTube videos (kind video)
  //
  // A video is the official YouTube player on the Autoradio stage; the deck takes none of YouTube's media. The rules (owner, Shows slice 2):
  //  - IN FRONT: when it goes on air the deck is stopped (one audible source) and the entry stays on air as a video. It is never switched to audio while it is watched, with or without a podcast twin.
  //  - LOCKED (`facts.foreground === false`): YouTube's player cannot run. A video with a podcast twin plays the twin's audio on the deck under the video's own entry id; a YouTube-only video is passed over (the
  //    director never airs it, and it stays `ahead` for when the phone is open again).
  //  - HELD LIST (why this is native: shared code freezes on a locked phone, so the deck must already hold what plays next): locked, a twin is held as audio in the video's place and a YouTube-only video is left out
  //    so the deck plays on over it; in front, the list stops at the video, which is the next entry and airs from shared code (a video the deck played over would be lost).
  private locked(): boolean { return this.facts.foreground === false; }
  private twinCache = new Map<string, { at: number; twin: AudioTwin | undefined }>();
  /** The podcast twin of a video entry: the one found when it was placed, else a lookup in the episodes the phone holds (kept; a miss is tried again after a few pumps, when feeds may have loaded). */
  private twinOf(e: Entry): AudioTwin | undefined {
    const placed = videoTwinOf(e.id);
    if (placed) return placed;
    const v = videoOf(e);
    if (!v) return undefined;
    const c = this.twinCache.get(e.id);
    if (c && (c.twin !== undefined || this.pumpCount - c.at < 20)) return c.twin;
    let twin: AudioTwin | undefined;
    try { twin = this.resolvers.twin?.({ entryId: e.id, videoId: v.videoId, title: e.title, channel: v.channel, publishedAt: videoPublishedOf(e.id, v.videoId) }); } catch { twin = undefined; }
    this.twinCache.set(e.id, { at: this.pumpCount, twin });
    return twin;
  }
  /** May this entry go on air now: anything but a YouTube-only video on a locked phone. */
  private canAir(e: Entry): boolean { return e.kind !== 'video' || !this.locked() || this.twinOf(e) !== undefined; }
  /** The video on air is the YouTube player's (the deck makes no sound for it): in front always, locked only when it has no twin. */
  private isVideoPlayer(e: Entry | undefined): boolean { return e !== undefined && e.kind === 'video' && !(this.locked() && this.twinOf(e) !== undefined); }
  /** A video took the air: the deck's sound stops (what played was cut by the sheet already), and the held list is dropped with it. */
  private async stopForVideo(e: Entry): Promise<void> {
    this.note('hold', e.id, 'video_on_air');
    this.lead = undefined;
    const st = await this.deck.act('stop');
    if (st) this.deckState = st;
    this.deckDirty = true;
  }

  /** The lock-screen picture of podcast audio (an episode or a clip), from what the phone already holds. Never a request: "" shows the app icon. */
  private audioArtwork(spec: { episode_id?: string; show: string } | undefined): string {
    if (!spec) return '';
    try { return firstArtwork(this.resolvers.artwork?.(spec.episode_id, spec.show)); } catch { return ''; }
  }

  private voiceFactsKey(f: NativeFacts): string {
    const avail = f.voiceAvailable === undefined ? '*' : [...f.voiceAvailable].sort().join(',');
    return `${f.voicePreference ?? ''}|${avail}|${f.voiceCompact === true ? 1 : 0}`;
  }
  private noteFacts(f: NativeFacts): void {
    const key = this.voiceFactsKey(f);
    if (this.voiceSignature !== undefined && key !== this.voiceSignature) this.voiceChanged = true;
    this.voiceSignature = key;
    this.facts = f;
  }

  /** Choose the speaking voice id for a speech item with shared voice-choice.ts (pin wins, remembered per item id, else natural rotation through the installed cast). Native only speaks the id. */
  private withVoice(item: DeckItem): DeckItem {
    if (item.kind !== 'speech') return item;
    const available = this.facts.voiceAvailable === undefined ? undefined : new Set(this.facts.voiceAvailable);
    const allowed = (id: string): boolean => available === undefined || available.has(id);
    const rawPreference = this.facts.voicePreference ?? currentVoicePreference();
    const pinned = VOICES.find((v) => v.id === rawPreference && allowed(v.id));
    if (pinned) { this.lastAssignedVoice = pinned.id; return { ...item, voice: pinned.id }; }
    const mapped = item.id ? this.itemVoices.get(item.id) : undefined;
    if (mapped && allowed(mapped) && VOICES.some((v) => v.id === mapped)) { this.lastAssignedVoice = mapped; return { ...item, voice: mapped }; }
    // An unavailable or non-Mesm pin is not passed to pickSegmentVoice (which would return it verbatim): rotation over the allowed cast instead.
    const preference = VOICES.some((v) => v.id === rawPreference && allowed(v.id)) ? rawPreference : 'auto';
    const exclude = available ? VOICES.filter((v) => !available.has(v.id)).map((v) => v.id) : undefined;
    const picked = pickSegmentVoice({
      itemId: item.id, segment: item.segment, preference,
      lastVoiceId: this.lastAssignedVoice, castIndex: this.castIndex,
      compact: this.facts.voiceCompact === true, exclude,
    });
    const voice = picked.voice.id;
    if (!allowed(voice)) return { ...item, voice: '' };
    this.castIndex = picked.nextIndex;
    this.lastAssignedVoice = voice;
    if (item.id) {
      if (this.itemVoices.has(item.id)) this.itemVoices.delete(item.id);
      this.itemVoices.set(item.id, voice);
      while (this.itemVoices.size > 256) {
        const oldest = this.itemVoices.keys().next().value;
        if (oldest === undefined) break;
        this.itemVoices.delete(oldest);
      }
    }
    return { ...item, voice };
  }

  /** One start at a time per entry: a pump and a replay can both see the deck without it. */
  private async startEntry(e: Entry, st: DeckState): Promise<void> {
    if (this.starting.has(e.id)) return;
    this.starting.add(e.id);
    try { await this.startEntryInner(e, st); } finally { this.starting.delete(e.id); }
  }

  private async startEntryInner(e: Entry, st: DeckState): Promise<void> {
    if (st.item === e.id) return;                               // the deck is already playing it
    if (this.lead && this.lead.air === e.id && st.item === this.lead.id) return;      // its welcome-back line is playing, the entry held right behind it
    const gen = this.director.generation, epoch = this.epoch, pe = this.pauseEpoch;
    const p = planEntry(e, this.director.provided.get(e.id), audioSpec(e), e.kind === 'video' && this.locked() ? this.twinOf(e) : undefined);
    let item: DeckItem | undefined, why = '', videoPlayer = false;
    const speech = (id: string, title: string, document: string, paragraphs: string[], artwork = '') => deckItem({ id, kind: 'speech', title, document, paragraphs: stripCitations(paragraphs.join('\n\n')), requiresPreviousHeard: e.kind === 'transition' && !this.isClipLeadIn(e), segment: segmentOf(e.kind), artwork: firstArtwork(artwork, firstImageOf(e.text)) });
    let notedError = false;
    try {
      switch (p.kind) {
        case 'speak': item = speech(e.id, e.title, p.document, p.paragraphs); break;
        case 'story': {
          // The words come from the writer's cache when it has them; a miss fetches here (a pump on a
          // slow network can be let go, and `replayOnAir` sends the start again on the next hold).
          const w = await this.resolvers.story?.(p.route); if (w) item = speech(e.id, w.title || e.title, 'pub:' + p.route, w.paragraphs, w.artwork); else why = 'the story could not be loaded'; break;
        }
        case 'webPage': { const w = await this.resolvers.webPage?.(p.url, p.title); if (w) item = speech(e.id, w.title || e.title, 'rs:' + e.id, w.paragraphs); else why = 'the page could not be read'; break; }
        case 'book': { const w = await this.resolvers.book?.(p.id, p.at); if (w) item = speech(e.id, w.title || e.title, 'rs:' + e.id, w.paragraphs); else why = 'the book could not be read'; break; }
        case 'take': { const t = await this.resolvers.take?.(p.id); if (t) item = deckItem({ id: e.id, kind: 'audio', title: e.title, show: e.source?.label ?? '', url: t.url }); else why = 'the take could not be had'; break; }
        case 'file': { const f = await this.resolvers.file?.(p.address); if (f) item = deckItem({ id: e.id, kind: 'audio', title: p.title, show: 'Files', url: f.url }); else why = 'the file could not be found'; break; }
        case 'audio': {
          const spec = audioSpec(e);
          const clipId = this.clipIdOf(e);
          let clipRecord = '';
          if (spec?.is_clip && clipId !== '') {
            clipRecord = this.resolvers.clipRecordSync?.(clipId) ?? '';
            if (clipRecord === '' && this.resolvers.clipRecord) {
              try { clipRecord = await this.resolvers.clipRecord(clipId, this.clipRouteOf(e)); } catch { clipRecord = ''; }
              // cut, skipped or signed out while the clip's row was being fetched: never played late
              if (epoch !== this.epoch || this.director.generation !== gen || this.director.playingId !== e.id) { this.welcomePending.delete(e.id); return; }
            }
            // A configured clip locator is authoritative: never play unlocated DAI-shifted audio when the clip has no usable record.
            if ((this.resolvers.clipRecord !== undefined || this.resolvers.clipRecordSync !== undefined) && clipRecord === '') { why = 'the clip could not be relocated'; break; }
          }
          item = deckItem({ id: e.id, kind: 'audio', title: p.title, show: p.show, url: p.url, start: p.start ?? 0, end: p.end ?? 0, artwork: this.audioArtwork(spec), clipRecord });
          break;
        }
        case 'video':
          if (p.audioFallback) { const t = p.audioFallback; item = deckItem({ id: e.id, kind: 'audio', title: t.title, show: t.show, url: t.url, artwork: this.audioArtwork({ episode_id: t.episodeId, show: t.show }) }); }
          else videoPlayer = true;
          break;
        case 'cannot': why = p.why; break;
      }
    } catch (err) { if (refusedHere(err)) return; why = 'it could not be loaded'; notedError = true; this.note('error', e.id, reasonCodeOf(why)); }   // an Exact refusal is this answer let go, not a failed story: the next hold starts it again
    // cut, skipped or signed out while the words were being fetched: never played late
    if (epoch !== this.epoch || this.director.generation !== gen || this.director.playingId !== e.id) { this.welcomePending.delete(e.id); return; }
    if (videoPlayer) { this.welcomePending.delete(e.id); await this.stopForVideo(e); return; }
    if (!item) { this.welcomePending.delete(e.id); if (!notedError) this.note('error', e.id, reasonCodeOf(why)); console.log(`radio: ${e.id} did not start: ${why}`); this.director.failedToStart(e.id, why); return; }
    const savedResume = this.resumeAt.get(e.id);
    const line = this.welcomePending.get(e.id);
    this.welcomePending.delete(e.id);
    // Opening the app on an entry under way: the welcome-back line plays first, so it gets the first voice of the rotation and the entry gets the next.
    const leading = line ? this.withVoice(deckItem({ id: welcomeId(e.id), kind: 'speech', title: 'Welcome back', document: 'welcome:' + e.id, paragraphs: line, requiresPreviousHeard: false, segment: 'opening', artwork: item.artwork })) : undefined;
    if (item.kind === 'speech') item = this.withVoice(item);
    item = this.takeUp(e.id, item);
    this.known.set(e.id, item);
    this.startedAt.set(e.id, this.pumpCount);
    if (!this.launchPlayNoted) { this.launchPlayNoted = true; this.note('recover', e.id, 'launch_deck_play'); }
    let played: DeckState | undefined;
    if (leading) {
      this.lead = { id: leading.id, air: e.id, item, pump: this.pumpCount };
      this.known.set(leading.id, leading);
      played = await this.deck.play(leading);
      try { await this.deck.enqueue(item, 0); } catch { if (savedResume) this.resumeAt.set(e.id, savedResume); /* the line plays alone and the entry is started after it (`replayOnAir`) */ }
    } else played = await this.deck.play(item);
    if (played) { this.deckState = played; this.observePlace(played.place); }
    this.deckDirty = true;
    if (this.pauseEpoch !== pe && this.listenerPaused) {
      const paused = await this.deck.act('pause');
      if (paused) this.deckState = paused;
    }
    await this.keepHeld(false);
  }

  /** The item as the relaunch takes it up: audio from the seconds reached, speech from the paragraph the voice was in (when the words are still the same words). Once: a later start of the same entry (Back) is from its beginning. */
  private takeUp(id: string, it: DeckItem): DeckItem {
    const at = this.resumeAt.get(id);
    if (!at) return it;
    this.resumeAt.delete(id);
    if (it.kind === 'audio') return at.seconds > 0 ? { ...it, seconds: at.seconds > 5 ? Math.max(0, at.seconds - 3) : at.seconds } : it;      // a few seconds back, so the audio does not come in mid-word
    const rest = resumeText(it.paragraphs, at.para, at.digest);
    if (rest === undefined) return it;
    this.resumeBase.set(id, { para: at.para, digest: at.digest, text: rest });
    console.log(`radio: ${id} taken up at paragraph ${at.para + 1}`);
    return { ...it, paragraphs: rest };
  }

  // ---- what the deck holds ----

  /** True when a transition introduces an upcoming podcast clip: clip lead-ins must always be spoken even if the previous story was skipped. */
  private isClipLeadIn(e: Entry, ordered?: readonly Entry[], index?: number): boolean {
    if (e.kind !== 'transition') return false;
    const beforeId = e.between?.before;
    if (beforeId) {
      const target = this.store.entry(beforeId);
      if (target?.kind === 'clip') return true;
    }
    if (ordered && index !== undefined) {
      const next = ordered[index + 1];
      if (next?.kind === 'clip') return true;
    } else {
      const list = this.store.ahead();
      const idx = list.findIndex((x) => x.id === e.id);
      if (idx >= 0 && list[idx + 1]?.kind === 'clip') return true;
      if (this.store.onAir()?.id === e.id && list[0]?.kind === 'clip') return true;
    }
    return false;
  }

  /** Kick off the clip row's fetch so the next start finds it warm (`ensureClipRecord` is deduped); `startEntryInner` awaits it before playing. */
  private warmClipRecord(clipId: string, route = ''): void {
    if (clipId === '' || !this.resolvers.clipRecord) return;
    const gen = this.director.generation;
    // A warm fetch that found the clip makes the next pulse hold it ahead (the deck prefetches and locates it in the background).
    this.resolvers.clipRecord(clipId, route).then((rec) => { if (rec !== '' && this.director.generation === gen) this.deckDirty = true; }, () => undefined);
  }

  /** The story route a desk clip entry cites (`cites[].ref` = `pub:/pub/texture/slug@v12`), bare: `/pub/texture/slug`. '' when it cites none. */
  private clipRouteOf(e: Entry): string {
    for (const c of e.cites ?? []) {
      if (!c.ref.startsWith('pub:')) continue;
      let r = c.ref.slice(4).trim().replace(/(@v\d+|\/v\d+)$/, '');
      if (r === '') continue;
      if (!r.startsWith('/')) r = '/' + r;
      return r;
    }
    return '';
  }

  /** The clip id an entry names (`source.clip_id`, or a `clip:<clip-…>` ref whose bare id is a real clip id). Bounded audio's `clip:<episode_id>` / `clip:x` names none. */
  private clipIdOf(e: Entry): string {
    const id = e.source?.clip_id ?? '';
    if (id !== '') return id;
    const ref = e.source?.ref ?? '';
    if (ref.startsWith('clip:')) {
      const bare = ref.slice(5).split('#')[0];
      if (/^clip-[0-9a-f]{12,64}$/.test(bare)) return bare;
    }
    return '';
  }

  /** Entries whose sound is in the entry: speech from its words, audio from its address. The first that is not stops the list (order is kept). */
  private holdable(): DeckItem[] {
    const out: DeckItem[] = [];
    const ahead = this.store.ahead();
    for (let i = 0; i < ahead.length; i++) {
      const e = ahead[i];
      if (out.length >= HOLD_AHEAD) break;
      let it: DeckItem | undefined;
      if (e.kind === 'video') {
        if (!this.locked()) break;                                  // in front the video is next, and airs from shared code
        const t = this.twinOf(e);
        if (!t) continue;                                           // YouTube-only: the deck plays on over it, and it stays ahead
        it = deckItem({ id: e.id, kind: 'audio', title: t.title, show: t.show, url: t.url, artwork: this.audioArtwork({ episode_id: t.episodeId, show: t.show }) });
      }
      else if (SPEAKS.has(e.kind) && e.text) it = this.withVoice(deckItem({ id: e.id, kind: 'speech', title: e.title, document: 'rs:' + e.id, paragraphs: stripCitations(e.text), requiresPreviousHeard: e.kind === 'transition' && !this.isClipLeadIn(e, ahead, i), segment: segmentOf(e.kind), artwork: firstImageOf(e.text) }));
      else if ((e.kind === 'clip' || (e.kind === 'episode' && !e.text)) && !e.source?.ref.startsWith('file:')) {
        const s = audioSpec(e);
        if (s) {
          let clipRecord = '';
          if (e.kind === 'clip' && this.resolvers.clipRecordSync) {
            const clipId = this.clipIdOf(e);
            if (clipId !== '') {
              clipRecord = this.resolvers.clipRecordSync(clipId);
              if (clipRecord === '') {
                // No usable clip row held yet: do not hold it ahead; startEntryInner fetches it before playing. Warm the cache meanwhile.
                this.warmClipRecord(clipId, this.clipRouteOf(e));
                break;
              }
            }
          }
          it = deckItem({ id: e.id, kind: 'audio', title: s.title, show: s.show, url: s.url, start: s.start ?? 0, end: s.end ?? 0, artwork: this.audioArtwork(s), clipRecord });
        }
      }
      if (!it) break;
      out.push(it);
    }
    return out;
  }
  /** Fast id-only counterpart to `holdable()` for `needsWork()`: avoids running `stripCitations` over up to 100 entries (1+ MB) on every radio pulse. */
  private holdableIds(): string[] {
    const out: string[] = [];
    for (const e of this.store.ahead()) {
      if (out.length >= HOLD_AHEAD) break;
      if (e.kind === 'video') { if (!this.locked()) break; if (this.twinOf(e) === undefined) continue; out.push(e.id); continue; }
      const ok = (SPEAKS.has(e.kind) && Boolean(e.text))
        || ((e.kind === 'clip' || (e.kind === 'episode' && !e.text)) && !e.source?.ref.startsWith('file:') && audioSpec(e) !== undefined);
      if (!ok) break;
      if (e.kind === 'clip' && this.resolvers.clipRecordSync) {
        const clipId = this.clipIdOf(e);
        if (clipId !== '') {
          const rec = this.resolvers.clipRecordSync(clipId);
          if (rec === '') {
            this.warmClipRecord(clipId, this.clipRouteOf(e));
            break;
          }
        }
      }
      out.push(e.id);
    }
    return out;
  }
  /** Is there pump work a pulse might be let go in the middle of: an entry to start, or a held list that is not the sheet's next entries? (A mutation then does it and stays until it is done.) */
  /** What the deck last said it holds and plays (for the console). */
  knownCount(): number { return this.known.size; }
  /** What was last handed to the deck for this entry id: its id and `paragraphs` text, "" for both when none (the sentence follow checks its digest against the deck's place, so a rewritten text lights nothing). */
  handed(id: string): { id: string; text: string } {
    const it = this.known.get(id);
    return it && it.kind === 'speech' ? { id, text: it.paragraphs } : { id: '', text: '' };
  }
  /** The deck item last handed to the deck for this entry id (read-only; the visual plan's title, segment and artwork). */
  deckItemFor(id: string): DeckItem | undefined { return this.known.get(id); }
  heldSentCount(): number { return this.heldSent.size; }
  /** This host has no player (deck-native.ts `absent`). */
  noPlayer(): boolean { return this.deck.absent?.() === true; }
  deckLine(): { held: number; item: string } { return { held: this.deckState?.held.length ?? 0, item: this.deckState?.item ?? '' }; }
  deckSeq(): number { return this.deckState?.seq ?? 0; }
  hasUnreadJournal(): boolean { return this.deckState?.journal?.some((l) => l.seq > this.lastSeq) === true; }
  /** The app is in front, as of the last read of the native facts. */
  inFront = (): boolean => this.facts.foreground;
  /** One fresh read of the native facts, then whether the app is in front (a host that does not say is in front). */
  async facing(): Promise<boolean> { await this.refreshFacts(); return this.facts.foreground !== false; }
  /** Active playback speed (0.5..3, default 1.0) from native facts. */
  speed = (): number => { const s = this.facts.speed; return typeof s === 'number' && Number.isFinite(s) && s > 0 ? Math.min(3, Math.max(0.5, s)) : 1; };
  /** Record measured 1.0x audio duration of the current spoken unit from `DeckState.place`. */
  private observePlace(p: DeckState['place'] | undefined): void {
    if (!p || p.entry === '' || !(p.length > 0) || !(p.total > 0) || !Number.isFinite(p.total)) return;
    if (this.blockDurations.id !== p.entry || this.blockDurations.digest !== p.digest) this.blockDurations = { id: p.entry, digest: p.digest, units: new Map() };
    this.blockDurations.units.set(p.start, { length: p.length, total: p.total });
  }
  /** True 1.0x spoken duration estimate (seconds) from actual `handedText`, smoothly calibrated by measured synthesized unit durations. */
  spokenDuration1x(entryId: string, handedText: string): number {
    if (handedText.trim() === '') return 0;
    let priorTotal: number;
    if (this.spokenPriorCache.id === entryId && this.spokenPriorCache.text === handedText) priorTotal = this.spokenPriorCache.sec;
    else { priorTotal = estimateSeconds(handedText); this.spokenPriorCache = { id: entryId, text: handedText, sec: priorTotal }; }
    const totalChars = handedText.length;
    if (this.blockDurations.id !== entryId || this.blockDurations.units.size === 0 || totalChars <= 0) return priorTotal;
    let measuredChars = 0, measuredSec = 0;
    for (const u of this.blockDurations.units.values()) { measuredChars += u.length; measuredSec += u.total; }
    if (measuredChars <= 0 || measuredSec <= 0) return priorTotal;
    // Empirical-Bayes blend: ~1-2 blocks of prior weight prevents jumpy totals on short headlines while converging to the real voice speed.
    const priorWeight = Math.min(400, totalChars * 0.25);
    const priorRate = priorTotal / totalChars;
    const secPerChar = (measuredSec + priorWeight * priorRate) / (measuredChars + priorWeight);
    return Math.max(1, secPerChar * totalChars);
  }
  /** The native facts a caller has just read (the bridge's `getRadio`): kept as `refreshFacts` would keep them. */
  useFacts(f: NativeFacts): void { this.noteFacts(f); this.factsFresh = true; }
  /** One read of the deck and the native facts, no more (a mutation's last look, `radioHold`): the pump is `radioHold`'s. */
  /** The route of the on-air story whose words are not held, if any. The plan (not the entry's kind)
   *  says what is a story: `plan` turns a `page` whose ref is `pub:` into a story. */
  private missingWordsRoute(): string | undefined {
    const air = this.store.onAir();
    if (!air) return undefined;
    const p = planEntry(air, this.director.provided.get(air.id), audioSpec(air));
    if (p.kind !== 'story') return undefined;
    const route = p.route.split('@')[0];
    if (this.hasWords(route)) { this.wordsTriedAt.delete(route); this.wordsTries.delete(route); return undefined; }
    return route;
  }

  /** Is a fetch for the on-air story's words due now? A failed fetch backs off five pulses, never
   *  stops: a story that could not be had once is tried again, so a transient network failure
   *  cannot leave the station silent forever. */
  private wordsDue(route: string): boolean {
    const at = this.wordsTriedAt.get(route);
    return at === undefined || this.pumpCount - at >= 5;
  }
  wantsWords(): boolean { const route = this.missingWordsRoute(); return route !== undefined && this.wordsDue(route); }

  /** Fetch the on-air story's words outside a pump (a pump that waits on the network is let go, and
   *  its deck call with it). The write asks each pulse while it is due; a failure waits five pulses. */
  async prefetchOnAir(): Promise<void> {
    const route = this.missingWordsRoute();
    if (route === undefined || !this.wordsDue(route)) return;
    this.wordsTriedAt.set(route, this.pumpCount);
    try { await this.prefetchWords(route); } catch { /* counted below */ }
    if (!this.hasWords(route)) this.wordsTries.set(route, (this.wordsTries.get(route) ?? 0) + 1);
  }

  /** On air but not in the deck (a send let go, or words that were not held): start it from the held words. */
  async replayOnAir(opts?: { freshDeck?: boolean }): Promise<void> {
    const air = this.store.onAir();
    if (!air || this.director.playingId !== air.id || this.parked === air.id) return;
    if (this.isVideoPlayer(air)) { if (this.deckState && deckRunning(this.deckState.why) && !this.starting.has(air.id)) await this.stopForVideo(air); return; }      // the deck has nothing of a video: only a sound that is still going stops
    if (this.facts.turnOpen) return;                       // the listener is speaking: an entry that ended waits for the turn, and so does its replay
    if (this.inPump || this.starting.has(air.id) || this.pendingStarts.some((e) => e.id === air.id)) return;   // a pump is already starting it (a screen verb's own pump)
    if (opts?.freshDeck && !this.deckDirty && (this.deckState?.item === air.id || this.leadOn(this.deckState))) return;
    const epoch = this.epoch;
    // The deck's state NOW (not the pump's read before it started anything): if the start landed,
    // its item is this entry; only a start that never reached the deck is sent again.
    let st: DeckState;
    try { st = await this.deck.state(); } catch { return; }
    if (epoch !== this.epoch || this.director.playingId !== air.id || this.store.onAir()?.id !== air.id) return;
    if (this.inPump || this.starting.has(air.id) || this.pendingStarts.some((e) => e.id === air.id)) return;   // the pump that was just asked has it
    if (st.item === air.id || this.leadOn(st)) return;
    // The deck's own last word wins: an entry it stopped, the listener paused, or that ended or
    // failed since the pump read its journal is not played again.
    if (st.why === 'stopped') return;
    if (st.journal.some((l) => l.item === air.id && l.seq > this.lastSeq && (l.type === 'ended' || l.type === 'system'))) return;   // ended, failed, stopped or replaced: the deck's own word stands
    // Words that are not held are fetched here (the hold), not left to the write: the write backs
    // off after a failure, and this is the only path that starts an entry the pump let go.
    if (this.missingWordsRoute() !== undefined) {
      await this.prefetchOnAir();
      if (epoch !== this.epoch) return;
      const route = this.missingWordsRoute();
      if (route !== undefined) {
        // Twelve failed fetches (about a minute with the five-pulse backoff): the story cannot be
        // had, so it is failed and the station goes on rather than staying silent forever.
        if ((this.wordsTries.get(route) ?? 0) >= 12) { this.wordsTries.delete(route); this.wordsTriedAt.delete(route); this.director.failedToStart(air.id, 'the story could not be loaded'); }
        return;
      }
    }
    // A start this process dispatched a moment ago is in flight (deckPlay is not waited for): the
    // deck's next state will show it, and sending it twice would restart the spoken item.
    if (this.pumpCount - (this.startedAt.get(air.id) ?? -1_000) < 3) return;
    await this.startEntry(air, st);
  }

  async peek(opts?: { skipFacts?: boolean; skipDeck?: boolean }): Promise<void> {
    if (!opts?.skipFacts) await this.refreshFacts();
    if (!opts?.skipDeck || this.deckDirty) { try { this.deckState = await this.deck.state(); this.deckDirty = false; } catch { /* the next pulse reads again */ } }
    this.countSpoken();
  }
  /** The deck's state as the contract read it (the package source `deckState`, handed to the pulse): the pulse makes no deck call of its own. */
  seeDeck(st: DeckState): void {
    this.deckState = st;
    this.observePlace(st.place);
    if (!this.launchSoundNoted && st.why === 'playing' && st.item !== '' && ((Number.isFinite(st.seconds) && st.seconds > 0) || ((st.place?.seconds ?? 0) > 0))) {
      this.launchSoundNoted = true;
      this.note('recover', st.item, 'launch_first_sound');
    }
    this.deckDirty = false;
    this.countSpoken();
  }
  /** What the background proof reads as sound heard: a heartbeat that sound moved. A line is written when the deck says `playing` for the entry on air, at least 10 s of the device clock have passed since the last line (the first at once),
   *  and the deck's position (block, whole seconds) differs from the one at the last line, in either direction: seconds can fall at a block boundary (the earlier blocks are an estimate: Deck.snapshot, ChoirPlayback.spokenReport),
   *  and a new entry always differs. A deck that says playing while the position stands still writes nothing: that is the silence the check exists to catch. Numbers only. */
  private heard: { id: string; block: number; sec: number; at: number } | undefined;
  private noteHeard(): void {
    const air = this.store.onAir(), st = this.deckState, now = clock.ms;
    if (!air || !st || st.item !== air.id || st.why !== 'playing') return;      // paused, held, stopped or another item: nothing is heard
    if (!Number.isFinite(st.seconds) || !Number.isFinite(st.block) || !Number.isFinite(now) || st.seconds < 0 || st.block < 0) return;
    const h = this.heard, sec = Math.floor(st.seconds);
    if (h && h.id === air.id && h.block === st.block && h.sec === sec) return;  // the position stands still
    if (h && now >= h.at && now - h.at < 10_000) return;
    this.heard = { id: air.id, block: st.block, sec, at: now };
    console.log(`radio: heard ${sec} s of the entry on air, block ${st.block}`);
  }
  private countSpoken(): void {
    this.noteHeard();
    const air = this.store.onAir(), st = this.deckState, now = clock.ms;
    if (!air || audioSpec(air)) { this.spoken = { id: '', ms: 0, last: -1 }; return; }
    if (this.spoken.id !== air.id) this.spoken = { id: air.id, ms: 0, last: -1 };
    const playing = st?.item === air.id && st.why === 'playing';
    if (playing && this.spoken.last >= 0 && now > this.spoken.last) this.spoken.ms += now - this.spoken.last;
    this.spoken.last = playing ? now : -1;
  }
  needsWork(): boolean {
    if (this.pendingStarts.length > 0) return true;
    const air = this.store.onAir();
    const parked = Boolean(air && this.parked === air.id);
    const why = this.deckState?.why;
    if (this.isVideoPlayer(air)) { if (why !== undefined && deckRunning(why) && !this.starting.has(air!.id)) return true; }       // a video on air: the deck is silent; a sound still going is stopped (`replayOnAir`)
    else if (air && !parked && this.deckState && this.deckState.item !== air.id && !this.leadOn(this.deckState) && why !== 'stopped' && !this.facts.turnOpen) return true;   // on air, not in the deck: the start must be sent again (an open turn is the turn's own business)
    if (this.deckState?.journal.some((l) => l.seq > this.lastSeq)) return true;               // lines the deck wrote that the pump has not read
    if (this.leadOn(this.deckState)) return false;      // the welcome-back line speaks with the entry held right behind it: the held list is not the sheet's next entries until the entry plays
    if (this.voiceChanged && this.deckState && !parked && (!air || this.deckState.item === air.id)) return true;      // a pin or installed-cast change makes the held items' voices stale
    // While a relaunched entry is parked paused, the native deck has current == nil and why == empty: enqueueing ahead entries would immediately trigger Deck.playOn() out loud.
    const wanted = !parked && (this.director.wants || air) ? this.holdableIds() : [];
    const held = this.deckState?.held ?? [];
    return wanted.length !== held.length || wanted.some((id, i) => id !== held[i]);
  }
  // Why the held list is native (a reason only native code can meet): on iOS shared code runs in the background only while audio is SOUNDING with the audio background mode, and may freeze in a gap, while a
  // block is synthesised or after a pause (docs/reference/exact/native-modules.md "Open questions", Exact docs/contract-for-agents.md:4929); on Android it freezes when the activity stops. The deck must
  // therefore hold the next entries itself (up to Deck.heldMax, only those whose sound needs no fetch) and play on alone; this keeps that list full while shared code runs. Unrun on a locked phone.
  private async keepHeld(freshDeck = false): Promise<void> {
    const epoch = this.epoch;
    while (epoch === this.epoch) {
      const air = this.store.onAir();
      const parked = Boolean(air && this.parked === air.id);
      // Never enqueue ahead items before the on-air entry is on the deck (or while parked paused): Deck.enqueue immediately calls playOn() when current == nil and why != stopped.
      if (parked || (air && this.deckState?.item !== air.id)) return;
      const heldVoiceSignature = this.voiceSignature;
      const wanted = this.director.wants || air ? this.holdable() : [];
      if (epoch !== this.epoch) return;
      for (const w of wanted) this.known.set(w.id, w);
      for (const id of [...this.known.keys()]) if (!this.store.entry(id)) this.known.delete(id);        // what left the sheet is forgotten (each held up to 8 KB of words)
      for (const id of [...this.twinCache.keys()]) if (!this.store.entry(id)) this.twinCache.delete(id);
      for (const id of [...this.heldSent.keys()]) if (!this.store.entry(id)) this.heldSent.delete(id);   // and so is what was handed to the deck for it (whole items as JSON)
      // A voice-fact change (pin, available cast, compactness) invalidates every item the deck already holds: force heldPlan to stop at the first id and re-enqueue all wanted items.
      if (this.voiceChanged && this.deckState) for (const id of this.deckState.held) this.heldSent.set(id, '\u0000voice-changed');
      try {
        const current = () => epoch === this.epoch && heldVoiceSignature === this.voiceSignature;
        const snapshot = this.deckState;
        const updated = await syncHeld(this.deck, wanted, this.heldSent, freshDeck ? this.deckState?.held : undefined, current);
        if (epoch !== this.epoch) return;
        if (current()) {
          if (updated && snapshot === this.deckState) this.deckState = updated;
          this.voiceChanged = false;
          return;
        }
        // A bridge call already in flight may have committed. Read back before
        // replacing its item, even if shared code will freeze after this pump.
        const latest = await this.deck.state();
        if (epoch !== this.epoch) return;
        this.deckState = latest;
        freshDeck = true;
      } catch { return; /* the next pump holds again */ }
    }
  }

  // ---- restart and sign-out ----

  /** The sheet has been read from its file (or there was none): kept as a value, never as a promise another answer awaits (docs/problems/radio-restore-empty-after-let-go-2026-11-25.md). */
  get restored(): boolean { return this.isRestored; }
  private isRestored = false;
  /** Restored with nothing read (the bridge removed a sheet file a sign-out left behind). */
  markRestored(): void { this.isRestored = true; }
  /** The sheet from the runtime's own file. Nothing plays. A read Exact refused THROWS and leaves it not restored (the caller restores again later): it is never taken as an empty sheet.
   *  Two restores may overlap (two mutations): each reads, and only the first to finish takes what it read. A sign-out while it read (`epoch` moved) drops what it read: the old account's sheet is
   *  never taken, nor written back after the wipe removed its file. */
  /** Ends the turn before the sheet is parsed: the parse of a large sheet is over Exact's 100 ms turn
   *  budget on the phone (the first restore was refused at 108 ms), and the mutation must complete. */
  private static async turnEnd(): Promise<void> {
    const sc = (globalThis as { scheduler?: { yield?: () => Promise<void> } }).scheduler;
    if (sc?.yield) { await sc.yield(); resetLapClock(); }
  }

  async restore(preloadedText?: string): Promise<void> {
    if (this.isRestored) return;
    const epoch = this.epoch;
    let st: DeckState | undefined;
    try { st = await this.deck.state(); } catch (e) { if (refusedHere(e)) throw e; /* no deck: the entry on air is closed as interrupted */ }
    const text = preloadedText !== undefined ? preloadedText : await this.store.readSaved();
    let place: ListenPlace | undefined;
    if (text && this.placeStore) { try { place = decodePlace(await this.placeStore.read()); } catch (e) { if (refusedHere(e)) throw e; /* no place: the entry on air starts from its beginning */ } }
    if (this.isRestored || epoch !== this.epoch) return;
    this.isRestored = true;
    if (text !== '') await RadioRuntime.turnEnd();
    this.savedPlace = place; this.savedPlaceAt = clock.ms;
    this.store.restoreFrom(text, (store) => this.recover(store, st, place));
    if (st && this.lastSeq > st.acked) { try { await this.deck.ack(this.lastSeq); } catch { /* acknowledged at the next pump */ } }
    await RadioRuntime.turnEnd();
  }

  /** At launch: the deck's journal outlived the process, and it says what happened while shared code was not running. An entry the deck began and finished is aired and ended on the sheet
   *  with the deck's own verdict and time first; so a finished entry does not play again, and a verdict heard is kept. Then the entry left on air is taken up where the listener was
   *  (`place`, when it names that entry), paused if the listener had paused it (the place, or a lock-screen pause or play the deck journalled since), and otherwise the radio is on. */
  private recover(store: RunSheetStore, st: DeckState | undefined, place: ListenPlace | undefined): void {
    const lines = (st?.journal ?? []).filter((l) => l.seq > this.lastSeq).sort((a, b) => a.seq - b.seq);
    const pausedBy = new Map<string, boolean>();
    const pausedAtBy = new Map<string, number>();        // when the deck says a lock-screen pause was made (its own clock), for the pauses that were
    for (const l of lines) {
      if (l.type === 'remote' && (l.command === 'pause' || l.command === 'play')) {
        // A pause/play made while the welcome-back line was speaking belongs to the entry it introduces.
        const key = targetItemId(l.item);
        pausedBy.set(key, l.command === 'pause');
        const ms = Date.parse(l.at);
        if (l.command === 'pause' && Number.isFinite(ms) && ms > 0) pausedAtBy.set(key, ms); else pausedAtBy.delete(key);
      }
      if (l.type === 'started') {
        if (!store.onAir() && store.ahead(1)[0]?.id === l.item) store.airedOnAir(l.item);
      } else if (l.type === 'ended') {
        const air = store.onAir();
        if (!air || air.id !== l.item) continue;
        const report: AirReport = { block: l.block, seconds: l.seconds, at: l.at };
        if (l.end === 'finished' && l.rendered) store.airedEnded(l.item, 'heard', 'finished', report);
        else if (l.end === 'skipped') store.airedEnded(l.item, 'skipped', 'skipped', report);
        else if (l.end === 'failed' && l.reason !== 'interrupted by a restart') store.airedEnded(l.item, 'skipped', 'failed', NO_REPORT, l.reason);
      }
    }
    if (lines.length > 0) this.lastSeq = lines[lines.length - 1].seq;
    const air = store.onAir();
    if (!air) return;
    const at = place && place.id === air.id ? place : undefined;
    const wasPaused = pausedBy.get(air.id) ?? at?.paused ?? false;
    // A pause of five minutes or more is let go of: opening the app plays on (owner, 2026-12-18). The pause's time is the deck's own for a lock-screen pause, else the place's; none known (a place from before `pausedAt`) stays paused.
    const pausedAt = pausedBy.get(air.id) === true ? pausedAtBy.get(air.id) : pausedBy.has(air.id) ? undefined : at?.paused ? at.pausedAt : undefined;
    const stalePause = wasPaused && shouldAutoplayOnLaunch({ id: air.id, seconds: 0, para: 0, digest: '', paused: true, ...(pausedAt === undefined ? {} : { pausedAt }) }, this.now().getTime());
    const paused = wasPaused && !stalePause;
    if (at && (at.seconds > 0 || at.para > 0)) this.resumeAt.set(air.id, at);
    this.tookUp = air.id;
    this.note('recover', air.id, paused ? 'restore_paused' : stalePause ? 'restore_stale_pause' : 'restore');
    if (paused) { this.parked = air.id; this.restoredPause = { id: air.id, at: pausedAt }; } else { this.restoredPause = undefined; this.director.wants = true; }          // the radio was playing: what follows the entry plays after it, with no press
    // Opening on an entry under way is jarring with no word of where we are: the radio says it first. Not over a deck that is already on this entry (its audio outlived the process), and not before an opening or a transition (they are introductions already).
    if (!paused && st?.item !== air.id) {
      const line = buildWelcomeBackLine(air, store.ahead(), this.now());
      if (line !== '') this.welcomePending.set(air.id, line);
    }
    console.log(`radio: restore: ${air.id} was on air: ${paused ? 'paused by the listener, it waits for Play' : stalePause ? 'paused long ago, it plays on' : 'taken up'}${at ? ' at its place' : ' from its beginning'}`);
  }

  // ---- the listener's place ----

  /** The entry on air and the listener's place in it, as the deck last said (the place last known when the deck is between items). */
  listenPlace(): ListenPlace {
    const air = this.store.onAir(), st = this.deckState;
    if (!air) return { id: '', seconds: 0, para: 0, digest: '', paused: false };
    const paused = this.parked === air.id || (st?.item === air.id && st.why === 'paused_listener') || (this.leadOn(st) && st?.why === 'paused_listener');
    // When it was paused: the same time for as long as the same pause stands (so a standing pause is not rewritten), taken from the restored pause only while that restored pause stands, else from the deck journal's pause time, else the device's time now
    // (none while the device's time is not known). Play clears it, so a later pause is stamped afresh even before `savePlace` flushes.
    if (!paused) { this.pauseStamp = undefined; this.restoredPause = undefined; this.livePauseAt = undefined; }
    else if (this.pauseStamp?.id !== air.id) {
      if (this.restoredPause?.id === air.id) this.pauseStamp = { id: air.id, at: this.restoredPause.at };
      else if (this.livePauseAt?.id === air.id) this.pauseStamp = { id: air.id, at: this.livePauseAt.at };
      else {
        const ms = this.now().getTime();
        this.pauseStamp = { id: air.id, at: Number.isFinite(ms) && ms > 0 ? ms : undefined };
      }
    }
    const stamp = paused ? this.pauseStamp?.at : undefined;
    const at = (p: ListenPlace): ListenPlace => { const { pausedAt: _drop, ...rest } = p; return stamp === undefined ? rest : { ...rest, pausedAt: stamp }; };
    const it = this.known.get(air.id);
    if (!st || st.item !== air.id || !it) {
      const last = this.savedPlace && this.savedPlace.id === air.id ? this.savedPlace : undefined;
      const pending = this.resumeAt.get(air.id);
      return at({ ...(pending ?? last ?? { id: air.id, seconds: 0, para: 0, digest: '' }), id: air.id, paused });
    }
    if (it.kind === 'audio') return at({ id: air.id, seconds: Math.max(0, st.seconds || 0), para: 0, digest: '', paused });
    const base = this.resumeBase.get(air.id), text = base?.text === it.paragraphs ? base : undefined;
    const local = st.place?.entry === air.id ? paragraphAt(it.paragraphs, st.place.start) : 0;
    return at({ id: air.id, seconds: 0, para: (text?.para ?? 0) + local, digest: text?.digest ?? this.digestFor(air.id, it.paragraphs), paused });
  }
  private pauseStamp?: { id: string; at: number | undefined };
  private restoredPause?: { id: string; at: number | undefined };
  private livePauseAt?: { id: string; at: number };
  private digestSeen = { id: '', length: -1, digest: '' };
  private digestFor(id: string, text: string): string {
    const d = this.digestSeen;
    if (d.id === id && d.length === text.length) return d.digest;
    this.digestSeen = { id, length: text.length, digest: digestOf(text) };
    return this.digestSeen.digest;
  }
  /** A write of the place is due (the pulse asks; a hold writes it). */
  placeDue(): boolean { return this.placeStore !== undefined && this.isRestored && placeDue(this.savedPlace, this.listenPlace(), clock.ms, this.savedPlaceAt); }
  /** Write the place when it is due. In a mutation (a write is storage work). A failed write is tried again when next due. */
  async savePlace(): Promise<void> {
    const store = this.placeStore;
    if (!store || !this.placeDue()) return;
    const epoch = this.epoch, p = this.listenPlace();
    try { await store.write(encodePlace(p)); } catch { return; }
    if (epoch !== this.epoch) { try { await store.remove(); } catch { /* the wipe removes it */ } return; }     // signed out while it was written: the old account's place is not left behind
    this.savedPlace = p; this.savedPlaceAt = clock.ms;
  }

  /** A message that does not go by itself is why an earlier entry failed: it is not the state of the entry now paused. */
  private pageMessage(paused: boolean): string {
    const said = this.director.visibleMessage();
    return paused && this.director.messageAt === 0 ? '' : said;
  }

  /** Sign-out: what was on air stops, the deck forgets, the sheet and its file go. A line for the old account that arrives later does nothing. */
  async signOut(): Promise<void> {
    this.epoch += 1;
    this.director.stopAll(this.report());
    this.director.message = ''; this.director.messageAt = 0;
    this.pendingStarts = []; this.known.clear(); this.kept.clear(); this.dropWelcome();
    this.parked = undefined; this.pauseStamp = undefined; this.restoredPause = undefined; this.livePauseAt = undefined; this.tookUp = undefined; this.resumeAt.clear(); this.resumeBase.clear(); this.savedPlace = undefined; this.savedPlaceAt = 0;
    this.itemVoices.clear(); this.lastAssignedVoice = ''; this.castIndex = 0;
    this.voiceSignature = undefined; this.voiceChanged = false;
    this.facts = NO_FACTS; this.factsFresh = false;
    try { await this.deck.act('stop'); } catch { /* the deck is gone */ }
    if (this.store.poster) await this.store.settlePending(3000);          // the `left` report reaches the computer while the old key is still held; what is not answered by then is dropped, never sent under a later account
    await this.store.wipe();
    if (this.placeStore) { try { await this.placeStore.remove(); } catch { /* the bridge's wipe removes the file too */ } }
    this.deckState = undefined; this.blockDurations = { id: '', digest: '', units: new Map() }; this.spokenPriorCache = { id: '', text: '', sec: 0 }; this.heldSent.clear(); this.spoken = { id: '', ms: 0, last: -1 };
    this.onChange?.();
  }
}
