// The deck's open pages, in shared code (a port of the Swift OpenPages, Pages.swift): which pages are open, which is current, open / close / focus / pin / reopen, and the file that keeps
// them between launches. It is the one open-page set on every host (the Swift OpenPages is gone): the deck, the launcher (cards.ts) and the voice, which is handed the pages as facts (`mirror`). The set is addresses and
// titles only (never resumed work); the Autoradio page (`radio:`) is always open and cannot be closed; the pile keeps the 30 most recent unpinned pages; an address is open once.
// Sign-out: only the radio stays and the file goes (account.ts wipes it). Logs carry counts only.
import type { Storage } from './app.contract.d.ts';
import { accountGeneration, nativeLater, writeCurrent } from './api.ts';
import { currentDeskWipeEpoch, saveDesktopCache } from './desk-layout.ts';
import { note as noteRecent } from './recent-pages.ts';
import { canonicalShows } from './shows-youtube-model.ts';
import { forgetShownRoute, launchRoute, onWeb, ROUTE_TOPIC, showRoute, takePoppedRoute } from './web-route.ts';
import {
  applyPendingPageDelta,
  cachedRemoteDesktop,
  committedRemotePageState,
  desktopSnapshotRevision,
  desktopSyncEpoch,
  desktopHeldPageEffects,
  desktopSyncRecoveryView,
  desktopLivePagePin,
  discardAmbiguousDesktopDelta,
  flushDesktopDeltaWrites,
  hasPendingDesktopDelta,
  hydratePersistedDelta,
  notePageOp,
  notePagesOpenSet,
  pullDesktopState,
  reapplyAmbiguousDesktopDelta,
  setLocalCacheOwnerDigest,
  syncDesktopPush,
  sessionOwnerDigest,
  verifiedOwnerDigest,
  type PageBaseline,
  type ParsedRemoteDesktop,
} from './desktop-sync.ts';
import { sealingBlocked } from './api.ts';

export const PAGES_FILE = 'app:/data/open-pages-shared.json';
export const RADIO = 'radio:';
export const EDITION = 'onboarding:edit';
export const LIMIT = 30;

export type Page = { address: string; kind: string; title: string; opener: string; pinned: boolean };
export type PageList = { rows: Page[]; top: string; topKind: string; topTitle: string; count: number };

/** One canonical page address for a story: Radio's slashless `pub:pub/...` and Paper's `pub:/pub/...` (and bare `texture/...`)
 *  all open `pub:/pub/texture/...`, matching Paper, the reader route and the web URL codec (zero duplicate windows).
 *  Generic `pub:` addresses (`pub:a`, `pub:/x`) keep their existing form. */
function canonicalPubAddress(address: string): string {
  const rest = address.trim().slice(4).trim();
  if (rest === '') return 'pub:';
  const body = rest.replace(/^\/+/, '');
  if (body === '') return 'pub:';
  if (body.startsWith('pub/')) return `pub:/${body}`;
  if (body.startsWith('texture/')) return `pub:/pub/${body}`;
  return `pub:${rest}`;
}
export function canonical(address: string): string {
  if (address.trim().startsWith('pub:')) return canonicalPubAddress(address);
  const doc = /^doc:(.+)@\d+$/.exec(address);                         // a search hit's block is remembered by the Swift reader; here the document page opens
  if (doc) return `doc:${doc[1]}`;
  if (address.trim().toLowerCase() === 'texture:my-edition') return EDITION;
  return canonicalShows(address);                                     // `podcasts:` (saved links, the voice, old page files) is the Shows home
}
export function kindOf(address: string): string {
  const i = address.indexOf(':');
  switch (i < 0 ? address : address.slice(0, i)) {
    case 'radio': return 'radio'; case 'notebook': return 'notebook'; case 'paper': return 'paper'; case 'pub': case 'texture': return 'reader';
    case 'textures': return 'textures'; case 'file': return 'file'; case 'mail': return 'mail'; case 'mailbox': return 'mailbox'; case 'activity': return 'activity';
    case 'settings': return 'settings'; case 'lab': return 'lab'; case 'imported': return 'imported'; case 'doc': return 'doc'; case 'conversation': return 'conversation';
    case 'choir-desk': return 'choir-desk';
    case 'shows': case 'podcasts': case 'podcast': case 'youtube': return 'podcast';          // one page host for Shows: the home, the podcast pages and a YouTube video
    case 'onboarding': return 'onboarding'; default: return 'unknown';
  }
}
export function defaultTitle(address: string): string {
  const rest = address.includes(':') ? address.slice(address.indexOf(':') + 1) : '';
  switch (address) {
    case 'radio:': return 'Autoradio'; case 'notebook:': return 'My notebook'; case 'paper:front': return 'Paper'; case 'textures:': return 'Textures'; case 'activity:': return 'Activity';
    case 'choir-desk:': return 'Choir Desk';
    case 'settings:': case 'settings:root': return 'Settings'; case 'settings:voiceprint': return 'Your voice'; case 'lab:components': return 'Components'; case 'lab:trace': return 'Trace'; case 'conversation:': return 'Conversation';
    case 'onboarding:setup': return 'Make it yours'; case 'onboarding:edit': return 'My edition'; case 'mailbox:inbox': return 'Mail'; case 'shows:': case 'podcasts:': return 'Shows';
    case 'file:/': case 'file:': return 'Files'; case 'imported:': return 'Imported documents';
  }
  switch (kindOf(address)) {
    case 'paper': return 'Paper · ' + rest.replace('section/', '');
    case 'settings': return 'Settings · ' + rest;
    case 'file': return rest.slice(rest.lastIndexOf('/') + 1);
    case 'mailbox': return 'Mail · ' + rest;
    case 'mail': return 'Message';
    case 'doc': return 'Document';
    case 'podcast': return address.startsWith('youtube:list/') ? 'YouTube list' : address.startsWith('youtube:') ? 'YouTube video' : rest.startsWith('episode/') ? 'Episode' : 'Show';
    case 'reader': return rest === '' ? 'Story' : rest;
    default: return address;
  }
}

let pages: Page[] = [];
let recency: string[] = [];
let lastClosed: Page | null = null;
let loaded = false;
let loading: Promise<void> | null = null;
let epoch = 0;                       // bumped by a wipe: a read that began before it belongs to the old account and is dropped
let localOwnerDigest = '';           // account digest persisted in PAGES_FILE ('' = untagged/signed-out)
let pagesOwner = '';                 // provenance of the in-memory open-page snapshot (persisted/applied owner, '' untagged fresh)
let launchDeepLink: string | null = null;
let launchDeepLinkTrimmed: string[] = [];
let launchDeepLinkBaseline: PageBaseline | null = null;
let launchDeepLinkRead = false;
let launchPreviewAddress = '';
let launchPreviewPin: boolean | null = null;
let remoteExactPages = false;
let remoteExactAddresses = new Set<string>();
let remoteExactPinned = new Map<string, boolean>();

const radioPage = (): Page => ({ address: RADIO, kind: 'radio', title: 'Autoradio', opener: '', pinned: false });
function focusLocked(address: string): void { recency = [address, ...recency.filter((a) => a !== address)]; }

function openLocked(p: Page): { page: Page; trimmed: string[] } {
  const i = pages.findIndex((x) => x.address === p.address);
  if (i >= 0) {
    if (p.title !== '' && pages[i].title === defaultTitle(p.address)) pages[i].title = p.title;
    focusLocked(p.address); return { page: pages[i], trimmed: [] };
  }
  pages.push(p); focusLocked(p.address);
  const trimmed: string[] = [];
  for (;;) {                                                               // the pile keeps the 30 most recent unpinned pages; the radio is never trimmed
    if (pages.filter((x) => !x.pinned && x.address !== RADIO).length <= LIMIT) break;
    const oldest = [...recency].reverse().find((a) => a !== RADIO && pages.find((x) => x.address === a)?.pinned === false);
    if (oldest === undefined) break;
    pages = pages.filter((x) => x.address !== oldest); recency = recency.filter((a) => a !== oldest);
    trimmed.push(oldest);
  }
  return { page: p, trimmed };
}

/** What a stored file holds, entry by entry: a malformed entry is dropped (or its field takes the default), never half-applied. */
function validated(raw: unknown): { pages: Page[]; recency: string[]; ownerDigest: string } {
  const o = typeof raw === 'object' && raw !== null ? (raw as { pages?: unknown; recency?: unknown; ownerDigest?: unknown }) : {};
  const out: Page[] = []; const seen = new Set<string>();
  for (const q of Array.isArray(o.pages) ? o.pages : []) {
    if (typeof q !== 'object' || q === null || typeof (q as { address?: unknown }).address !== 'string') continue;
    const e = q as { address: string; title?: unknown; opener?: unknown; pinned?: unknown };
    const address = canonical(e.address);
    if (address === '' || seen.has(address)) continue; seen.add(address);
    out.push({ address, kind: kindOf(address), title: typeof e.title === 'string' && e.title !== '' ? e.title : defaultTitle(address), opener: typeof e.opener === 'string' ? e.opener : '', pinned: e.pinned === true });
  }
  const inRec = new Set<string>(); const rec: string[] = [];
  for (const a of Array.isArray(o.recency) ? o.recency : []) {
    if (typeof a !== 'string') continue;
    const c = canonical(a);
    if (out.some((x) => x.address === c) && !inRec.has(c)) { inRec.add(c); rec.push(c); }
  }
  for (const q of out) if (!inRec.has(q.address)) rec.push(q.address);
  return { pages: out, recency: rec, ownerDigest: typeof o.ownerDigest === 'string' ? o.ownerDigest : '' };
}

/** Open (or bring forward) the page an address names. */
function openRoute(rawAddress: string): { page: Page; trimmed: string[] } {
  const address = canonical(rawAddress);
  return openLocked({ address, kind: kindOf(address), title: defaultTitle(address), opener: recency[0] ?? '', pinned: false });
}

function applyRemotePages(remote: ParsedRemoteDesktop, ownerDigest: string): void {
  if (remote.hasExact) {
    remoteExactPages = true;
    const committed = committedRemotePageState(ownerDigest);
    const pins = new Map<string, boolean>();
    if (committed) {
      for (const [addr, pin] of committed) pins.set(canonical(addr), pin);
    } else {
      for (const p of remote.pages) pins.set(canonical(p.address), p.pinned === true);
    }
    remoteExactAddresses = new Set([...pins.keys()].filter((a) => a !== ''));
    remoteExactPinned = pins;
    pages = remote.pages.map((p) => ({ ...p }));
    recency = remote.recency.slice();
    if (!pages.some((p) => p.address === RADIO)) {
      pages.push(radioPage());
      recency.push(RADIO);
    }
  } else {
    remoteExactPages = false;
    remoteExactAddresses = new Set();
    remoteExactPinned = new Map();
    pages = [radioPage()];
    recency = [RADIO];
  }
  pagesOwner = ownerDigest;
  notePagesOpenSet(pagesOwner, pages.map((p) => p.address));
}

function clearLaunchRoute(): void {
  launchDeepLink = null;
  launchDeepLinkTrimmed = [];
  launchDeepLinkBaseline = null;
  launchPreviewAddress = '';
  launchPreviewPin = null;
}

/** Apply a preview pin that could not be recorded before owner verification once the launch page opens after pull. */
function applyLaunchPreviewPin(rawAddress: string, pinned: boolean, storage: Storage | undefined, gen: number): boolean {
  const addr = canonical(rawAddress);
  const page = pages.find((x) => canonical(x.address) === addr);
  if (!page || page.pinned === pinned) return false;
  page.pinned = pinned;
  notePageOp('pin', { address: page.address, pinned, baseline: { present: true, pinned: !pinned } }, pages, recency, gen, storage, pagesOwner);
  return true;
}

/** A launch URL previews a missing page before any pull records its open. Materialize that open (with the
 *  captured baseline and trimmed closes) the moment the user edits the preview so a later push cannot
 *  send an old inflight close without the newer open/pin. */
function materializeLaunchPreview(address: string, storage: Storage | undefined, gen: number): boolean {
  if (launchPreviewAddress === '' || launchPreviewAddress !== address) return false;
  const addr = launchPreviewAddress;
  const page = pages.find((x) => canonical(x.address) === addr);
  const baseline = launchDeepLinkBaseline ?? { present: false, pinned: false };
  const trimmed = launchDeepLinkTrimmed.slice();
  const previewPin = launchPreviewPin;
  const activeOwner = verifiedOwnerDigest() || sessionOwnerDigest();
  const canRecord = !sealingBlocked() && gen === accountGeneration() && (
    (activeOwner !== '' && (pagesOwner === '' || pagesOwner === activeOwner))
    || (activeOwner === '' && localOwnerDigest !== '' && pagesOwner === localOwnerDigest)
  );
  if (!page || !canRecord) return false;
  clearLaunchRoute();
  for (const gone of trimmed) notePageOp('close', { address: gone }, pages, recency, gen, storage, pagesOwner);
  notePageOp('open', { page, baseline }, pages, recency, gen, storage, pagesOwner);
  if (previewPin !== null) {
    page.pinned = previewPin;
    notePageOp('pin', { address: page.address, pinned: previewPin, baseline }, pages, recency, gen, storage, pagesOwner);
  }
  return true;
}

/** Keep newer same-owner live pending edits visible on top of a committed remote snapshot. Held never overlays. */
function overlayPendingPages(): void {
  if (!hasPendingDesktopDelta()) return;
  const applied = applyPendingPageDelta(pages, recency);
  pages = applied.pages;
  recency = applied.recency;
  notePagesOpenSet(pagesOwner, pages.map((p) => p.address));
}

/** Restore pre-held page state: remove newly held opens, keep preexisting/reopened pages, restore baseline pins. */
function stripHeldFromLocalPages(): boolean {
  const owner = pagesOwner || localOwnerDigest || verifiedOwnerDigest();
  const effects = desktopHeldPageEffects(owner);
  if (!effects || (effects.opened.size === 0 && effects.pinned.size === 0)) return false;
  let changed = false;
  const kept: Page[] = [];
  for (const p of pages) {
    const addr = canonical(p.address);
    const heldOpen = addr !== RADIO && effects.opened.has(addr);
    const heldPin = effects.pinned.has(addr);
    if (!heldOpen && !heldPin) {
      kept.push(p);
      continue;
    }
    // A newer live/inflight pin is user intent on top of any held state and must stay visible.
    const livePin = desktopLivePagePin(addr, owner);
    // A page that came from the last committed remote snapshot is read authority for presence, but a held pin
    // must still restore the committed pinned value (not the stale local pin) here.
    if (remoteExactPages && remoteExactAddresses.has(addr)) {
      const targetPin = livePin !== undefined ? livePin : remoteExactPinned.get(addr);
      if (targetPin !== undefined && p.pinned !== targetPin) {
        kept.push({ ...p, pinned: targetPin });
        changed = true;
      } else {
        kept.push(p);
      }
      continue;
    }
    const base = effects.baseline.get(addr);
    if (heldOpen) {
      if (!base) { changed = true; continue; }
      if (!base.present) { changed = true; continue; }
    }
    let pinned = p.pinned;
    if (livePin !== undefined) pinned = livePin;
    else if (base) pinned = base.pinned;
    else if (heldPin) {
      const target = effects.pinned.get(addr)!;
      if (pinned === target) pinned = !target;
    }
    if (pinned !== p.pinned) {
      kept.push({ ...p, pinned });
      changed = true;
    } else {
      kept.push(p);
    }
  }
  if (!changed) return false;
  pages = kept;
  const present = new Set(pages.map((p) => canonical(p.address)));
  recency = recency.filter((a) => present.has(canonical(a)));
  notePagesOpenSet(pagesOwner, pages.map((p) => p.address));
  return true;
}

/** Strictly local-first read (never blocks on network GET). One read at a time (single flight). */
async function load(storage: Storage | undefined): Promise<void> {
  for (let tries = 0; !loaded && tries < 3; tries++) {
    if (!loading) {
      const mine = epoch;
      const p: Promise<void> = (async () => {
        let stored: unknown = null;
        if (storage) { try { stored = JSON.parse(new TextDecoder().decode(await storage.fs.readFile(PAGES_FILE))); } catch { /* none kept yet, or damaged: the radio alone */ } }
        if (mine !== epoch) return;                                        // wiped while reading: this is the old account's file
        const v = validated(stored);
        pages = v.pages; recency = v.recency;
        const storedObj = stored && typeof stored === 'object' ? stored as { exactRemote?: unknown; remoteExactAddresses?: unknown; remoteExactPins?: unknown } : {};
        remoteExactPages = storedObj.exactRemote === true;
        const rawAddresses = Array.isArray(storedObj.remoteExactAddresses)
          ? storedObj.remoteExactAddresses.filter((a): a is string => typeof a === 'string').map(canonical)
          : (remoteExactPages ? v.pages.map((p) => canonical(p.address)) : []);
        remoteExactAddresses = new Set(rawAddresses.filter((a) => a !== ''));
        const pins = new Map<string, boolean>();
        if (Array.isArray(storedObj.remoteExactPins)) {
          for (const pair of storedObj.remoteExactPins) {
            if (!Array.isArray(pair) || pair.length !== 2 || typeof pair[0] !== 'string') continue;
            const a = canonical(pair[0]);
            if (a !== '') pins.set(a, pair[1] === true);
          }
        } else if (remoteExactPages) {
          // Legacy marker without pinned state: preserve current page pins rather than guessing.
          for (const p of v.pages) pins.set(canonical(p.address), p.pinned === true);
        }
        remoteExactPinned = pins;
        for (const a of remoteExactAddresses) if (!pins.has(a)) {
          const p = v.pages.find((x) => canonical(x.address) === a);
          pins.set(a, p?.pinned === true);
        }
        localOwnerDigest = v.ownerDigest;
        pagesOwner = v.ownerDigest;
        setLocalCacheOwnerDigest(v.ownerDigest);
        openLocked(radioPage());                                           // every launch lands on the radio
        if (storage && localOwnerDigest !== '' && !sealingBlocked()) {
          await hydratePersistedDelta(storage, localOwnerDigest, accountGeneration(), { removeMismatch: false });
          if (mine !== epoch) return;
        }
        if (!launchDeepLinkRead) {
          launchDeepLinkRead = true;
          launchDeepLink = launchRoute();                                  // on the web, unless the address names a page (web-route.ts)
        }
        if (launchDeepLink !== null) {
          const addr = canonical(launchDeepLink);
          const heldOpen = addr !== RADIO && desktopHeldPageEffects(localOwnerDigest)?.opened.has(addr) === true;
          if (heldOpen) {
            // Reload/launch navigation must not supersede a held open or push it; keep the notice choice.
            clearLaunchRoute();
          } else {
            const existing = pages.find((x) => canonical(x.address) === addr);
            launchDeepLinkBaseline = { present: !!existing, pinned: existing?.pinned === true };
            const { trimmed } = openRoute(launchDeepLink);
            launchDeepLinkTrimmed = trimmed;
            launchPreviewAddress = existing ? '' : addr;
            launchPreviewPin = null;
          }
        }
        notePagesOpenSet(pagesOwner, pages.map((p) => p.address));
        loaded = true;
      })().finally(() => { if (loading === p) loading = null; });
      loading = p;
    }
    await loading;
  }
}

let saving: Promise<unknown> = Promise.resolve();
let saveBusy = false;
let saveQueued: { storage: Storage | undefined; gen: number } | null = null;
let bgStorage: Promise<void> = Promise.resolve();
function encodePagesFile(): Uint8Array {
  const body: Record<string, unknown> = { pages, recency };
  if (localOwnerDigest !== '') body.ownerDigest = localOwnerDigest;
  if (remoteExactPages) {
    body.exactRemote = true;
    body.remoteExactAddresses = [...remoteExactAddresses];
    body.remoteExactPins = [...remoteExactPinned.entries()];
  }
  return new TextEncoder().encode(JSON.stringify(body));
}
/** Saves run one after another, starting synchronously inside the active answer when idle and coalescing rapid taps so the last state always wins the file.
 *  Exact's main-thread runtime (LLP 1097, storage.js:128-132) moves un-awaited storage writes started in an answer to its `background` queue and runs chained continuations there. */
function save(storage: Storage | undefined, gen: number): Promise<void> {
  if (saveBusy) {
    saveQueued = { storage, gen };
    return saving.then(() => undefined);
  }
  saveBusy = true;
  const run = (async () => {
    try {
      await writeCurrent(gen, storage, PAGES_FILE, encodePagesFile());
      while (saveQueued) {
        const next = saveQueued; saveQueued = null;
        await writeCurrent(next.gen, next.storage, PAGES_FILE, encodePagesFile());
      }
    } catch { /* best effort: in-memory view stands */ }
    finally { saveBusy = false; }
  })();
  saving = run;
  return run;
}
/** Wait for any background storage writes started by `pagesOpen` (used by `wipePages` and tests). Never waits on native `pagesMirror` so a wedged bridge call cannot stall sign-out. */
export async function flushPages(): Promise<void> {
  let prev: Promise<void>;
  do { prev = bgStorage; await prev; } while (prev !== bgStorage);
  await saving;
}

function view(): PageList {
  const rows = recency.flatMap((a) => pages.filter((x) => x.address === a));
  const top = rows[0];
  if (loaded) showRoute(top?.address ?? '');                                 // the web address follows the page in front
  return { rows, top: top?.address ?? '', topKind: top?.kind ?? '', topTitle: top?.title ?? '', count: pages.length };
}

/** Navigation (popstate/deep-link) opens a new page with its pre-navigation baseline, focuses an existing
 *  page, or does nothing to a held-open address so navigation never supersedes held intent or pushes it. */
function openNavigationPage(
  rawAddress: string,
  baselineOverride: PageBaseline | null,
  forceBaselineOpen: boolean,
  storage: Storage | undefined,
  gen: number,
): void {
  const addr = canonical(rawAddress);
  const owner = pagesOwner || localOwnerDigest || verifiedOwnerDigest();
  const effects = desktopHeldPageEffects(owner);
  if (addr !== RADIO && effects?.opened.has(addr)) {
    if (pages.some((p) => canonical(p.address) === addr)) focusLocked(addr);
    return;
  }
  const existing = pages.find((p) => canonical(p.address) === addr);
  if (existing && !(forceBaselineOpen && baselineOverride?.present === false)) {
    openLocked(existing);
    notePageOp('focus', { address: existing.address }, pages, recency, gen, storage, pagesOwner);
    return;
  }
  const baseline = baselineOverride ?? { present: false, pinned: false };
  const { page, trimmed } = openRoute(addr);
  for (const gone of trimmed) notePageOp('close', { address: gone }, pages, recency, gen, storage, pagesOwner);
  notePageOp('open', { page, baseline }, pages, recency, gen, storage, pagesOwner);
}

/** The voice's copy: native keeps no set, only the pages as FACTS (OpenPageFacts, LocalAck.swift): which page is in front (the acknowledgement names it, the local model warms on it, a page left
 * posts what was typed on it) and the list the retrieval ask carries. Pushed through the one narrow app-module op `pagesMirror` after every change, with the account generation the change began under:
 * native refuses a push older than one it has seen. Best effort: no module (Android, the web) or a failed call loses nothing, the set is this file's. */
async function mirror(gen: number): Promise<void> {
  const raw = nativeLater();
  if (!raw) return;
  const later = raw as unknown as (r: Record<string, unknown>) => Promise<unknown>;
  const v = view();
  try { await later({ op: 'pagesMirror', gen, pages: v.rows.map((r) => ({ address: r.address, title: r.title, kind: r.kind })) }); } catch { /* the voice keeps the last facts */ }
}
let mirrored = false;

/** Read the set (strictly local-first; remote sync runs in Contract-awaited `syncPagesFromServer` / `syncPagesToServer`). */
export async function pagesView(storage: Storage | undefined): Promise<PageList> {
  const gen = accountGeneration();
  // On the web the file is read on every ask, so the runtime watches it and a `popstate` can ask again (web-route.ts ROUTE_TOPIC).
  if (onWeb() && storage) { try { await storage.fs.readFile(ROUTE_TOPIC); } catch { /* none kept yet */ } }
  await load(storage);
  if (gen === accountGeneration() && !sealingBlocked() && stripHeldFromLocalPages()) await save(storage, gen);
  const named = loaded ? takePoppedRoute() : null;
  if (named !== null && gen === accountGeneration()) {
    const addr = canonical(named);
    if (launchPreviewAddress === addr) materializeLaunchPreview(addr, storage, gen);
    else if (launchDeepLink !== null && canonical(launchDeepLink) !== addr) clearLaunchRoute();
    openNavigationPage(addr, null, false, storage, gen);
    await Promise.all([save(storage, gen), mirror(gen), flushDesktopDeltaWrites()]);
  }
  if (!mirrored && gen === accountGeneration()) { mirrored = true; await mirror(gen); }
  return view();
}

/** Contract-awaited pull from `/api/desktop/state`: merges pending same-owner delta, re-applies any launch deep link on top, and auto-pushes dirty deltas on reconnect. */
export async function syncPagesFromServer(
  storage: Storage | undefined,
  opts: { allowWebProbe?: boolean; force?: boolean } = {},
): Promise<{ ok: boolean; epoch: number; pages: PageList }> {
  await load(storage);
  const mine = epoch;
  const gen = accountGeneration();
  const preOwner = localOwnerDigest;
  const res = await pullDesktopState(storage, opts);
  if (!res || mine !== epoch || gen !== accountGeneration() || sealingBlocked() || res.rev !== desktopSnapshotRevision()) {
    if (mine === epoch && gen === accountGeneration() && !sealingBlocked() && stripHeldFromLocalPages()) {
      await Promise.all([save(storage, gen), mirror(gen)]);
    }
    return { ok: false, epoch: desktopSyncEpoch(), pages: view() };
  }
  if (res.remote.hasExact) {
    applyRemotePages(res.remote, res.digest);
    // Cached/fresh snapshots can predate newer live or staged pending edits; never hide them from
    // pages or persist a PAGES_FILE without them.
    overlayPendingPages();
    if (launchDeepLink !== null) {
      const deep = launchDeepLink;
      const baseline = launchDeepLinkBaseline;
      const previewPin = launchPreviewPin;
      clearLaunchRoute();
      openNavigationPage(deep, baseline, false, storage, gen);
      if (previewPin !== null) applyLaunchPreviewPin(deep, previewPin, storage, gen);
    }
    notePagesOpenSet(pagesOwner, pages.map((p) => p.address));
    localOwnerDigest = res.digest;
    setLocalCacheOwnerDigest(res.digest);
    await Promise.all([save(storage, gen), mirror(gen)]);
  } else if (preOwner !== '' && preOwner === res.digest) {
    // Same-account tagged local desktop preserved when remote has no Exact windows yet (B3).
    remoteExactPages = false;
    remoteExactAddresses = new Set();
    remoteExactPinned = new Map();
    const applied = applyPendingPageDelta(pages, recency);
    pages = applied.pages;
    recency = applied.recency;
    pagesOwner = res.digest;
    let changed = false;
    if (launchDeepLink !== null) {
      const deep = launchDeepLink;
      const loadTrimmed = launchDeepLinkTrimmed;
      const baseline = launchDeepLinkBaseline;
      const previewPin = launchPreviewPin;
      clearLaunchRoute();
      for (const gone of loadTrimmed) notePageOp('close', { address: gone }, pages, recency, gen, storage, pagesOwner);
      openNavigationPage(deep, baseline, true, storage, gen);
      if (previewPin !== null) applyLaunchPreviewPin(deep, previewPin, storage, gen);
      changed = true;
    }
    if (stripHeldFromLocalPages()) changed = true;
    notePagesOpenSet(pagesOwner, pages.map((p) => p.address));
    setLocalCacheOwnerDigest(res.digest);
    if (changed) await Promise.all([save(storage, gen), mirror(gen)]);
  } else {
    // Untagged legacy or foreign signed-out cache: discard cleanly without uploading (B2/N3).
    if (storage) { try { await storage.fs.rm(PAGES_FILE); } catch { /* absent */ } }
    if (mine !== epoch || gen !== accountGeneration() || sealingBlocked()) {
      return { ok: false, epoch: desktopSyncEpoch(), pages: view() };
    }
    remoteExactPages = false;
    remoteExactAddresses = new Set();
    remoteExactPinned = new Map();
    const clean = applyPendingPageDelta([radioPage()], [RADIO]);
    pages = clean.pages;
    recency = clean.recency;
    pagesOwner = res.digest;
    if (!pages.some((p) => p.address === RADIO)) {
      pages.push(radioPage());
      recency.push(RADIO);
    }
    if (launchDeepLink !== null) {
      const deep = launchDeepLink;
      const baseline = launchDeepLinkBaseline;
      const previewPin = launchPreviewPin;
      clearLaunchRoute();
      openNavigationPage(deep, baseline, false, storage, gen);
      if (previewPin !== null) applyLaunchPreviewPin(deep, previewPin, storage, gen);
    }
    notePagesOpenSet(pagesOwner, pages.map((p) => p.address));
    localOwnerDigest = res.digest;
    setLocalCacheOwnerDigest(res.digest);
    if (pages.length > 1) await save(storage, gen);
    await mirror(gen);
  }
  if (hasPendingDesktopDelta() && mine === epoch && gen === accountGeneration() && !sealingBlocked()) {
    await syncPagesToServer(storage, { allowWebProbe: opts.allowWebProbe });
  }
  return { ok: true, epoch: desktopSyncEpoch(), pages: view() };
}

/** Contract-awaited push to `/api/desktop/state`: GET-before-PUT delta merge, then reflect merged remote pages locally. */
export async function syncPagesToServer(
  storage: Storage | undefined,
  opts: { allowWebProbe?: boolean } = {},
): Promise<{ ok: boolean; message: string }> {
  await load(storage);
  const mine = epoch;
  const gen = accountGeneration();
  const snapshotBefore = desktopSnapshotRevision();
  const ok = await syncDesktopPush(storage, {
    allowWebProbe: opts.allowWebProbe !== false,
    localPages: {
      pages: pages.slice(),
      recency: recency.slice(),
      ownerDigest: localOwnerDigest,
      verified: localOwnerDigest !== '' && localOwnerDigest === verifiedOwnerDigest(),
    },
  });
  if (mine === epoch && gen === accountGeneration() && !sealingBlocked()) {
    const updated = cachedRemoteDesktop();
    const committed = desktopSnapshotRevision() !== snapshotBefore;
    let pagesChanged = false;
    // Ambiguous unconfirmed ACK commits fresh remote authority with held delta and returns ok=false;
    // still reflect the committed fresh remote pages (e.g. W closed elsewhere) and keep held durable.
    if (updated && updated.remote.hasExact && (ok || committed)) {
      applyRemotePages(updated.remote, updated.digest);
      overlayPendingPages();
      localOwnerDigest = updated.digest;
      setLocalCacheOwnerDigest(updated.digest);
      pagesChanged = true;
    }
    // Strip held effects not backed by the committed remote snapshot (works for Exact and Svelte-only pages).
    if (stripHeldFromLocalPages()) pagesChanged = true;
    if (pagesChanged) await Promise.all([save(storage, gen), mirror(gen)]);
  }
  return { ok, message: ok ? String(desktopSyncEpoch()) : '' };
}

/** Reflect the latest committed remote snapshot (plus any still-pending live edits) into the page set. */
async function adoptCachedRemotePages(storage: Storage | undefined): Promise<void> {
  const gen = accountGeneration();
  if (sealingBlocked()) return;
  const updated = cachedRemoteDesktop();
  if (updated && updated.remote.hasExact) {
    applyRemotePages(updated.remote, updated.digest);
    overlayPendingPages();
    localOwnerDigest = updated.digest;
    setLocalCacheOwnerDigest(updated.digest);
  } else {
    // Preserve local pages when remote has no Exact windows, strip held state, then overlay pending live edits (e.g. Reapply).
    stripHeldFromLocalPages();
    const applied = applyPendingPageDelta(pages, recency);
    pages = applied.pages;
    recency = applied.recency;
    notePagesOpenSet(pagesOwner, pages.map((p) => p.address));
  }
  await save(storage, gen);
  await mirror(gen);
}

/** UI Discard: clear held W only; then let unaffected live pending X sync normally and refresh pages. */
export async function discardDesktopRecovery(storage?: Storage, opts: { allowWebProbe?: boolean } = {}): Promise<boolean> {
  await load(storage);
  const mine = epoch;
  const gen = accountGeneration();
  // Hydrate held if needed, then remove held opens/pins not backed by committed remote pages before clearing held.
  await desktopSyncRecoveryView(storage);
  if (mine === epoch && gen === accountGeneration() && !sealingBlocked() && stripHeldFromLocalPages()) {
    await Promise.all([save(storage, gen), mirror(gen)]);
  }
  const ok = await discardAmbiguousDesktopDelta(storage);
  if (ok && mine === epoch && gen === accountGeneration() && !sealingBlocked()) {
    if (hasPendingDesktopDelta()) await syncPagesToServer(storage, { allowWebProbe: opts.allowWebProbe !== false });
    await adoptCachedRemotePages(storage);
    // Rewrite the web desk cache to the raw committed remote so a discarded held geometry cannot survive
    // in desk-frames.json (e.g. 413 during a push, without a subsequent pull, then offline reload).
    const updated = cachedRemoteDesktop();
    if (storage && updated && updated.remote.hasExact) {
      await saveDesktopCache(
        storage,
        gen,
        updated.remote.frames,
        updated.remote.focus,
        updated.remote.minimized,
        updated.remote.maximized,
        updated.remote.maxSaved,
        updated.digest,
        currentDeskWipeEpoch(),
      );
    }
  }
  return ok;
}

/** UI Reapply: merge held W under newer live X, push both conditionally with local pages fallback, and refresh pages. */
export async function reapplyDesktopRecovery(storage?: Storage, opts: { allowWebProbe?: boolean } = {}): Promise<boolean> {
  await load(storage);
  const mine = epoch;
  const gen = accountGeneration();
  const ok = await reapplyAmbiguousDesktopDelta(storage, {
    allowWebProbe: opts.allowWebProbe !== false,
    localPages: {
      pages: pages.slice(),
      recency: recency.slice(),
      ownerDigest: localOwnerDigest,
      verified: localOwnerDigest !== '' && localOwnerDigest === verifiedOwnerDigest(),
    },
  });
  if (mine === epoch && gen === accountGeneration() && !sealingBlocked()) await adoptCachedRemotePages(storage);
  return ok;
}

/** A page a native module asked to open (`pageRequest`: an episode opened from the playing bar): opened once per request id, then the new view. An id of 0 asks nothing. */
let lastRequest = 0;
export async function pageRequested(storage: Storage | undefined, id: number, address: string, title: string): Promise<PageList> {
  if (id > 0 && id !== lastRequest && address !== '') { lastRequest = id; return pagesOpen(storage, address, title); }
  return pagesView(storage);
}

export async function pagesOpen(storage: Storage | undefined, rawAddress: string, title: string): Promise<PageList> {
  const gen = accountGeneration();
  await load(storage);
  if (gen !== accountGeneration()) return view();                          // a sign-out began while the set loaded: nothing of this open is kept
  const address = canonical(rawAddress);
  if (launchPreviewAddress === address) materializeLaunchPreview(address, storage, gen);
  else if (launchDeepLink !== null && canonical(launchDeepLink) !== address) clearLaunchRoute();
  const existing = pages.find((x) => canonical(x.address) === address);
  const baseline = { present: !!existing, pinned: existing?.pinned === true };
  const { page: opened, trimmed } = openLocked({ address, kind: kindOf(address), title: title !== '' ? title : defaultTitle(address), opener: recency[0] ?? '', pinned: false });
  for (const gone of trimmed) notePageOp('close', { address: gone }, pages, recency, gen, storage, pagesOwner);
  notePageOp('open', { page: opened, baseline }, pages, recency, gen, storage, pagesOwner);
  // Start storage persistence (moved to Exact's background storage queue on reply, LLP 1097) and the best-effort native voice mirror synchronously inside this answer,
  // returning the new PageList without awaiting disk I/O. Only storage writes join `bgStorage` so `wipePages` can never hang on a wedged native mirror.
  const storageWork = Promise.all([save(storage, gen), noteRecent(storage, 'open', address), flushDesktopDeltaWrites()]).then(() => undefined, () => undefined);
  bgStorage = bgStorage.then(() => storageWork, () => storageWork);
  mirror(gen).catch(() => undefined);
  return view();
}
export async function pagesFocus(storage: Storage | undefined, rawAddress: string): Promise<PageList> {
  const gen = accountGeneration(); await load(storage);
  if (gen !== accountGeneration()) return view();
  const address = canonical(rawAddress);
  if (launchPreviewAddress === address) materializeLaunchPreview(address, storage, gen);
  else if (launchDeepLink !== null && canonical(launchDeepLink) !== address) clearLaunchRoute();
  if (pages.some((x) => x.address === address)) {
    focusLocked(address);
    notePageOp('focus', { address }, pages, recency, gen, storage, pagesOwner);
  }
  await Promise.all([save(storage, gen), mirror(gen), flushDesktopDeltaWrites()]); return view();
}
/** Close a page. When it was in front, its opener (if still open) comes forward, else the next most recent. */
export async function pagesClose(storage: Storage | undefined, rawAddress: string): Promise<PageList> {
  const gen = accountGeneration(); await load(storage);
  if (gen !== accountGeneration()) return view();
  const address = canonical(rawAddress);
  if (launchPreviewAddress === address) {
    if (!materializeLaunchPreview(address, storage, gen)) clearLaunchRoute();
  } else if (launchDeepLink !== null && canonical(launchDeepLink) === address) clearLaunchRoute();
  const p = pages.find((x) => x.address === address);
  if (address !== RADIO && p) {
    const wasFront = recency[0] === address;
    const baseline = { present: true, pinned: p.pinned === true };
    pages = pages.filter((x) => x.address !== address); recency = recency.filter((a) => a !== address);
    lastClosed = p;
    if (wasFront && p.opener !== '' && pages.some((x) => x.address === p.opener)) focusLocked(p.opener);
    notePageOp('close', { address, openerFocus: recency[0] ?? '', baseline }, pages, recency, gen, storage, pagesOwner);
    await Promise.all([noteRecent(storage, 'close', address), save(storage, gen), mirror(gen), flushDesktopDeltaWrites()]);
    return view();
  }
  await Promise.all([save(storage, gen), mirror(gen), flushDesktopDeltaWrites()]); return view();
}
export async function pagesReopen(storage: Storage | undefined): Promise<PageList> {
  const gen = accountGeneration();
  await load(storage);
  if (gen !== accountGeneration()) return view();
  const p = lastClosed; lastClosed = null;
  if (!p) return view();
  if (launchPreviewAddress === canonical(p.address)) materializeLaunchPreview(canonical(p.address), storage, gen);
  else if (launchDeepLink !== null && canonical(launchDeepLink) !== canonical(p.address)) clearLaunchRoute();
  const existing = pages.find((x) => canonical(x.address) === canonical(p.address));
  const baseline = { present: !!existing, pinned: existing?.pinned === true };
  const { page: reopened, trimmed } = openLocked({ ...p });                // the opener it had is kept (the Swift reopen does the same)
  for (const gone of trimmed) notePageOp('close', { address: gone }, pages, recency, gen, storage, pagesOwner);
  notePageOp('reopen', { page: reopened, baseline }, pages, recency, gen, storage, pagesOwner);
  await Promise.all([save(storage, gen), mirror(gen), flushDesktopDeltaWrites()]);
  return view();
}
export async function pagesPin(storage: Storage | undefined, rawAddress: string): Promise<PageList> {
  const gen = accountGeneration(); await load(storage);
  if (gen !== accountGeneration()) return view();
  const address = canonical(rawAddress);
  const preview = launchPreviewAddress === address;
  if (preview) materializeLaunchPreview(address, storage, gen);
  const p = pages.find((x) => x.address === address);
  if (p) {
    const baseline = { present: true, pinned: p.pinned === true };
    p.pinned = !p.pinned;
    if (preview && launchPreviewAddress === address) launchPreviewPin = p.pinned;
    notePageOp('pin', { address, pinned: p.pinned, baseline }, pages, recency, gen, storage, pagesOwner);
  }
  await Promise.all([save(storage, gen), mirror(gen), flushDesktopDeltaWrites()]); return view();
}

/** Sign-out and tests: only the radio stays; the file is removed by the account wipe. */
export function forget(): void { pages = []; recency = []; lastClosed = null; loaded = false; loading = null; localOwnerDigest = ''; pagesOwner = ''; setLocalCacheOwnerDigest(''); launchDeepLink = null; launchDeepLinkTrimmed = []; launchDeepLinkBaseline = null; launchPreviewAddress = ''; launchPreviewPin = null; launchDeepLinkRead = false; remoteExactPages = false; remoteExactAddresses = new Set(); remoteExactPinned = new Map(); epoch += 1; mirrored = false; lastRequest = 0; saveQueued = null; forgetShownRoute(); }
export async function wipePages(storage: Storage | undefined): Promise<void> { forget(); await flushPages(); if (!storage) return; try { await storage.fs.rm(PAGES_FILE); } catch { /* absent */ } }
