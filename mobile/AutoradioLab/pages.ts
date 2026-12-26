// The deck's open pages, in shared code (a port of the Swift OpenPages, Pages.swift): which pages are open, which is current, open / close / focus / pin / reopen, and the file that keeps
// them between launches. It is the one open-page set on every host (the Swift OpenPages is gone): the deck, the launcher (cards.ts) and the voice, which is handed the pages as facts (`mirror`). The set is addresses and
// titles only (never resumed work); the Autoradio page (`radio:`) is always open and cannot be closed; the pile keeps the 30 most recent unpinned pages; an address is open once.
// Sign-out: only the radio stays and the file goes (account.ts wipes it). Logs carry counts only.
import type { Storage } from './app.contract.d.ts';
import { accountGeneration, nativeLater, writeCurrent } from './api.ts';
import { note as noteRecent } from './recent-pages.ts';
import { canonicalShows } from './shows-youtube-model.ts';
import { forgetShownRoute, launchRoute, onWeb, ROUTE_TOPIC, showRoute, takePoppedRoute } from './web-route.ts';
import {
  applyPendingPageDelta,
  cachedRemoteDesktop,
  desktopSnapshotRevision,
  desktopSyncEpoch,
  flushDesktopDeltaWrites,
  hasPendingDesktopDelta,
  notePageOp,
  notePagesOpenSet,
  pullDesktopState,
  setLocalCacheOwnerDigest,
  syncDesktopPush,
  verifiedOwnerDigest,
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
let launchDeepLinkRead = false;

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
    pages = remote.pages.map((p) => ({ ...p }));
    recency = remote.recency.slice();
    if (!pages.some((p) => p.address === RADIO)) {
      pages.push(radioPage());
      recency.push(RADIO);
    }
  } else {
    pages = [radioPage()];
    recency = [RADIO];
  }
  pagesOwner = ownerDigest;
  notePagesOpenSet(pagesOwner, pages.map((p) => p.address));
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
        localOwnerDigest = v.ownerDigest;
        pagesOwner = v.ownerDigest;
        setLocalCacheOwnerDigest(v.ownerDigest);
        openLocked(radioPage());                                           // every launch lands on the radio
        if (!launchDeepLinkRead) {
          launchDeepLinkRead = true;
          launchDeepLink = launchRoute();                                  // on the web, unless the address names a page (web-route.ts)
        }
        if (launchDeepLink !== null) {
          const { trimmed } = openRoute(launchDeepLink);
          launchDeepLinkTrimmed = trimmed;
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
  const named = loaded ? takePoppedRoute() : null;
  if (named !== null && gen === accountGeneration()) {
    const addr = canonical(named);
    if (launchDeepLink !== null && canonical(launchDeepLink) !== addr) { launchDeepLink = null; launchDeepLinkTrimmed = []; }
    const { page, trimmed } = openRoute(addr);
    for (const gone of trimmed) notePageOp('close', { address: gone }, pages, recency, gen, storage, pagesOwner);
    notePageOp('open', { page }, pages, recency, gen, storage, pagesOwner);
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
    return { ok: false, epoch: desktopSyncEpoch(), pages: view() };
  }
  if (res.remote.hasExact) {
    applyRemotePages(res.remote, res.digest);
    if (launchDeepLink !== null) {
      const deep = launchDeepLink;
      launchDeepLink = null;
      launchDeepLinkTrimmed = [];
      const { page, trimmed } = openRoute(deep);
      for (const gone of trimmed) notePageOp('close', { address: gone }, pages, recency, gen, storage, pagesOwner);
      notePageOp('open', { page }, pages, recency, gen, storage, pagesOwner);
    }
    notePagesOpenSet(pagesOwner, pages.map((p) => p.address));
    localOwnerDigest = res.digest;
    setLocalCacheOwnerDigest(res.digest);
    await Promise.all([save(storage, gen), mirror(gen)]);
  } else if (preOwner !== '' && preOwner === res.digest) {
    // Same-account tagged local desktop preserved when remote has no Exact windows yet (B3).
    const applied = applyPendingPageDelta(pages, recency);
    pages = applied.pages;
    recency = applied.recency;
    pagesOwner = res.digest;
    let changed = false;
    if (launchDeepLink !== null) {
      const deep = launchDeepLink;
      const loadTrimmed = launchDeepLinkTrimmed;
      launchDeepLink = null;
      launchDeepLinkTrimmed = [];
      for (const gone of loadTrimmed) notePageOp('close', { address: gone }, pages, recency, gen, storage, pagesOwner);
      const { page, trimmed } = openRoute(deep);
      for (const gone of trimmed) notePageOp('close', { address: gone }, pages, recency, gen, storage, pagesOwner);
      notePageOp('open', { page }, pages, recency, gen, storage, pagesOwner);
      changed = true;
    }
    notePagesOpenSet(pagesOwner, pages.map((p) => p.address));
    setLocalCacheOwnerDigest(res.digest);
    if (changed) await Promise.all([save(storage, gen), mirror(gen)]);
  } else {
    // Untagged legacy or foreign signed-out cache: discard cleanly without uploading (B2/N3).
    if (storage) { try { await storage.fs.rm(PAGES_FILE); } catch { /* absent */ } }
    if (mine !== epoch || gen !== accountGeneration() || sealingBlocked()) {
      return { ok: false, epoch: desktopSyncEpoch(), pages: view() };
    }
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
      launchDeepLink = null;
      launchDeepLinkTrimmed = [];
      const { page, trimmed } = openRoute(deep);
      for (const gone of trimmed) notePageOp('close', { address: gone }, pages, recency, gen, storage, pagesOwner);
      notePageOp('open', { page }, pages, recency, gen, storage, pagesOwner);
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
    // Ambiguous unconfirmed ACK commits fresh remote authority with held delta and returns ok=false;
    // still reflect the committed fresh remote pages (e.g. W closed elsewhere) and keep held durable.
    if (updated && updated.remote.hasExact && (ok || committed)) {
      applyRemotePages(updated.remote, updated.digest);
      localOwnerDigest = updated.digest;
      setLocalCacheOwnerDigest(updated.digest);
      await save(storage, gen);
    }
  }
  return { ok, message: ok ? String(desktopSyncEpoch()) : '' };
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
  if (launchDeepLink !== null && canonical(launchDeepLink) !== address) { launchDeepLink = null; launchDeepLinkTrimmed = []; }
  const { page: opened, trimmed } = openLocked({ address, kind: kindOf(address), title: title !== '' ? title : defaultTitle(address), opener: recency[0] ?? '', pinned: false });
  for (const gone of trimmed) notePageOp('close', { address: gone }, pages, recency, gen, storage, pagesOwner);
  notePageOp('open', { page: opened }, pages, recency, gen, storage, pagesOwner);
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
  if (launchDeepLink !== null && canonical(launchDeepLink) !== address) { launchDeepLink = null; launchDeepLinkTrimmed = []; }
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
  if (launchDeepLink !== null && canonical(launchDeepLink) === address) { launchDeepLink = null; launchDeepLinkTrimmed = []; }
  const p = pages.find((x) => x.address === address);
  if (address !== RADIO && p) {
    const wasFront = recency[0] === address;
    pages = pages.filter((x) => x.address !== address); recency = recency.filter((a) => a !== address);
    lastClosed = p;
    if (wasFront && p.opener !== '' && pages.some((x) => x.address === p.opener)) focusLocked(p.opener);
    notePageOp('close', { address, openerFocus: recency[0] ?? '' }, pages, recency, gen, storage, pagesOwner);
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
  if (launchDeepLink !== null && canonical(launchDeepLink) !== canonical(p.address)) { launchDeepLink = null; launchDeepLinkTrimmed = []; }
  const { page: reopened, trimmed } = openLocked({ ...p });                // the opener it had is kept (the Swift reopen does the same)
  for (const gone of trimmed) notePageOp('close', { address: gone }, pages, recency, gen, storage, pagesOwner);
  notePageOp('reopen', { page: reopened }, pages, recency, gen, storage, pagesOwner);
  await Promise.all([save(storage, gen), mirror(gen), flushDesktopDeltaWrites()]);
  return view();
}
export async function pagesPin(storage: Storage | undefined, rawAddress: string): Promise<PageList> {
  const gen = accountGeneration(); await load(storage);
  if (gen !== accountGeneration()) return view();
  const address = canonical(rawAddress);
  const p = pages.find((x) => x.address === address);
  if (p) {
    p.pinned = !p.pinned;
    notePageOp('pin', { address, pinned: p.pinned }, pages, recency, gen, storage, pagesOwner);
  }
  await Promise.all([save(storage, gen), mirror(gen), flushDesktopDeltaWrites()]); return view();
}

/** Sign-out and tests: only the radio stays; the file is removed by the account wipe. */
export function forget(): void { pages = []; recency = []; lastClosed = null; loaded = false; loading = null; localOwnerDigest = ''; pagesOwner = ''; setLocalCacheOwnerDigest(''); launchDeepLink = null; launchDeepLinkTrimmed = []; launchDeepLinkRead = false; epoch += 1; mirrored = false; lastRequest = 0; saveQueued = null; forgetShownRoute(); }
export async function wipePages(storage: Storage | undefined): Promise<void> { forget(); await flushPages(); if (!storage) return; try { await storage.fs.rm(PAGES_FILE); } catch { /* absent */ } }
