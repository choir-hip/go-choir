// The paper page's data source. `paperFront` answers one view of the front (Front page, My edition or a category) as the
// placed bands the page draws. It asks the public front list (`GET /api/platform/publications/front`), keeps the last good list
// on the phone for an offline start, and composes with paper-layout.ts. It replaces the Swift PaperSource, PaperComposer and
// LayoutEngine; the radio's own reads of the front stay in Swift (RadioProgramme).
//
// Ways this can fail, and what the page then says (the page already has these states; "Loading" is never one of them):
//  - no network, a timeout, a status outside 200 to 299, a body that is not the front list: the saved list with status "offline",
//    or with no saved list status "error" and no stories. A category that cannot be asked falls back to the front list filtered.
//  - an empty front: status "empty" with the view's own line.
//  - a story with no title or route is dropped; an unknown view id is a category of that name.
//  - the paper is not on top (`focus` "away": the radio's page at launch, another app's page): the list the phone holds answers, with no request. The root resource is
//    asked at every launch whatever page is on top; a request for a page nobody sees took the network and a turn from the radio's start. When the paper comes on top
//    the focus changes, the resource is asked again, and the server is asked then, the held list showing meanwhile.
// Time: the server's `Date` header is "now" (ranking, "Updated 2 h ago"); with none, the newest story's time.

import type { Storage } from './app.contract.d.ts';
import { composition, compose, stack, type Band } from './paper-layout.ts';
import {
  FRONT, FRONT_LIMIT, LIST_LIMIT, MINE, buildMine, belongs, dateLine, display, isCategory, parseList, parseLiveSections, relative, resolveView, sections,
  type LiveSection, type Section, type Story,
} from './paper-model.ts';
import { getJSON, writeCurrent, accountGeneration, type Reply } from './api.ts';
import { clock } from './clock.ts';
import { refusedHere } from './refused.ts';

export const FRONT_PATH = '/api/platform/publications/front';
/** How long a fetched front-page reply is reused across paper, radio and content sync (ms of device clock; 0 in tests without a clock only coalesces concurrent in-flight requests). */
export const FRONT_FRESH_MS = 30_000;

let frontInflight: { gen: number; limit: number; p: Promise<Reply> } | null = null;
let frontCache: { gen: number; limit: number; at: number; reply: Reply } | null = null;
let frontEpoch = 0;

/** Shared GET /api/platform/publications/front with in-flight coalescing (let-go safe) and short-TTL reuse across paper, radio and content sync.
 *  When `opts.timeoutMs` is given (e.g. launch `frontWithin`), pass it directly as `exactTimeout` and skip coalescing onto a slower full-timeout in-flight request (worker-placed timers do not preempt an awaited fetch). */
export async function fetchFrontReply(limit = LIST_LIMIT, opts?: { force?: boolean; timeoutMs?: number }): Promise<Reply> {
  const gen = accountGeneration();
  const want = Math.max(limit, LIST_LIMIT);
  const now = clock.ms;
  if (!opts?.force) {
    if (frontCache && frontCache.gen === gen && frontCache.limit >= want && now > 0 && frontCache.at > 0 && now >= frontCache.at && now - frontCache.at < FRONT_FRESH_MS) {
      return frontCache.reply;
    }
    if (!opts?.timeoutMs && frontInflight && frontInflight.gen === gen && frontInflight.limit >= want) {
      try { return await frontInflight.p; }
      catch (e) { if (!refusedHere(e)) throw e; /* the starter answer was let go: fall through and fetch in this answer */ }
    }
  }
  const ep = frontEpoch;
  let mine!: Promise<Reply>;
  mine = getJSON(FRONT_PATH, { limit: want }, opts?.timeoutMs)
    .then((reply) => {
      if (gen === accountGeneration() && ep === frontEpoch) frontCache = { gen, limit: want, at: clock.ms, reply };
      return reply;
    })
    .finally(() => { if (frontInflight?.p === mine) frontInflight = null; });
  if (!opts?.timeoutMs) frontInflight = { gen, limit: want, p: mine };
  return mine;
}
/** The last good front list, kept for an offline start. */
export const CACHE_FILE = 'app:/data/paper-front.json';

export type PaperArgs = { view: string; width: number; tick: number; focus: string; picks: string };

export type PaperFront = {
  status: string; message: string; layout: string; composition: string; dateLine: string; updated: string; sectionId: string;
  sectionLabel: string; viewId: string; viewLabel: string; mineState: string; mineFrom: string; note: string; count: number;
  sections: Section[]; bands: Band[]; routes: string[]; titles: string[];
};

type Listing = { stories: Story[]; status: string; message: string; sections: LiveSection[]; serverTime: number | null };

const OFFLINE = 'Offline. Showing the last front page.';
const UNREACHABLE = 'Could not reach choir.news. Pull to try again.';

// The newest answer of each list is kept until the next pull to refresh (`tick` changes), so switching views and coming back from a
// story ask nothing: one ask per list, never one per view change.
const kept = new Map<string, Promise<Listing>>();
let lastTick = 0;
let memoGen = -1;
let heldMemoEpoch = 0;
/** The parsed held list reused while the paper is away within one pull-to-refresh tick (no repeated disk read + parse per ask). */
let heldMemo: Listing | null = null;
/** The last composed front reused while its listing and arguments are the same object/value (focus and account ticks recompose nothing). */
let composeMemo: { listing: Listing; category: Story[] | null; view: string; picks: string; width: number; result: PaperFront } | null = null;
function syncAccountGen(): void {
  const g = accountGeneration();
  if (g === memoGen) return;
  memoGen = g;
  kept.clear();
  heldMemo = null;
  heldMemoEpoch += 1;
  composeMemo = null;
  frontInflight = null;
  frontCache = null;
}
function composeCached(listing: Listing, category: Story[] | null, view: string, picks: string[], width: number): PaperFront {
  const picksKey = picks.join('\n');
  const m = composeMemo;
  if (m && m.listing === listing && m.category === category && m.view === view && m.picks === picksKey && m.width === width) return m.result;
  const result = composeFront(listing.stories, { view, picks, category, live: listing.sections, width, now: listing.serverTime, status: listing.status, message: listing.message });
  composeMemo = { listing, category, view, picks: picksKey, width, result };
  return result;
}

async function readCache(storage: Storage | undefined): Promise<unknown | null> {
  if (!storage) return null;
  try { return JSON.parse(new TextDecoder().decode(await storage.fs.readFile(CACHE_FILE))); } catch { return null; }
}

async function writeCache(storage: Storage | undefined, raw: string, gen: number): Promise<void> {
  heldMemo = null;
  heldMemoEpoch += 1;
  await writeCurrent(gen, storage, CACHE_FILE, new TextEncoder().encode(raw));       // a full disk or no storage loses only the offline copy; a sign-out in flight writes nothing
}

/** The front list the phone holds (the last good one), with no request: [] when there is none or it cannot be read. The radio starts from it (radio-bridge.ts). */
export async function heldFront(storage: Storage | undefined): Promise<Story[]> {
  const body = await readCache(storage);
  if (body === null) return [];
  try { return parseList(body); } catch { return []; }
}
async function heldListing(storage: Storage | undefined): Promise<Listing> {
  const body = await readCache(storage);
  if (body !== null) { try { return { stories: parseList(body), status: 'ready', message: '', sections: parseLiveSections(body), serverTime: null }; } catch { /* a corrupt file is no list */ } }
  return { stories: [], status: 'ready', message: '', sections: [], serverTime: null };
}

/** The front list (`section` empty) or one category's list. Only the front list is written to the phone. */
export function listing(section: string, storage: Storage | undefined): Promise<Listing> {
  syncAccountGen();
  const hit = kept.get(section);
  if (hit) return hit;
  // The promise is kept until the next pull to refresh (`tick`) or account-generation change, including an error or an empty answer: switching views asks nothing.
  const p = load(section, storage);
  kept.set(section, p);
  return p;
}

async function load(section: string, storage: Storage | undefined): Promise<Listing> {
  const gen = accountGeneration();
  try {
    const r = section === '' ? await fetchFrontReply(LIST_LIMIT) : await getJSON(FRONT_PATH, { limit: LIST_LIMIT, section });
    const stories = parseList(r.body);
    if (section === '' && stories.length > 0) await writeCache(storage, r.raw, gen);
    const res: Listing = { stories, status: 'ready', message: '', sections: parseLiveSections(r.body), serverTime: r.serverTime };
    console.log(`paper: list ${section === '' ? 'front' : 'section ' + section} stories=${stories.length}`);
    return res;
  } catch (e) {
    console.log(`paper: list ${section === '' ? 'front' : 'section ' + section} failed`);
    if (section === '') {
      const body = await readCache(storage);
      if (body !== null) {
        try {
          const stories = parseList(body);
          if (stories.length > 0) return { stories, status: 'offline', message: OFFLINE, sections: parseLiveSections(body), serverTime: null };
        } catch { /* a corrupt file is ignored */ }
      }
    }
    return { stories: [], status: 'error', message: UNREACHABLE, sections: [], serverTime: null };
  }
}

export function pickList(joined: string): string[] { return joined.split('\n').map((s) => s.trim()).filter((s) => s !== ''); }

/** The paper's front for one view. `stories` is the front list (newest first, as the server sends it). */
export function composeFront(stories: Story[], o: {
  view: string; picks: string[]; category: Story[] | null; live: LiveSection[]; width: number; now: number | null; status: string; message: string;
}): PaperFront {
  const newest = (xs: Story[]): number | null => xs.reduce<number | null>((m, s) => (s.updated !== null && (m === null || s.updated > m) ? s.updated : m), null);
  const at = o.now ?? newest(stories) ?? 0;
  const secs = sections(o.live, stories);
  let viewId = FRONT, viewLabel = 'Front page', sectionId = '', sectionLabel = '';
  let shown: Story[] = stories.slice(0, FRONT_LIMIT);
  let priority: Record<string, number> = {};
  let mineState = '', mineFrom = '', note = '', empty = 'Nothing on the front page yet.';
  if (o.view === MINE) {
    viewId = MINE; viewLabel = 'My edition';
    const m = buildMine(stories, o.picks, secs);
    mineState = m.state; mineFrom = m.from;
    if (m.state === 'ready') { shown = m.stories; priority = m.priority; }
    else if (m.state === 'nopicks') note = 'Choose the topics you care about and this page arranges the paper around them. Until then, here is the front page.';
    else note = "Nothing in today's paper matches your topics yet. Here is the front page.";
  } else if (isCategory(o.view)) {
    const sec = resolveView(o.view, secs) ?? { id: o.view, label: display(o.view), count: 0, current: false };
    viewId = sec.id; viewLabel = sec.label; sectionId = sec.id; sectionLabel = sec.label;
    shown = o.category ?? stories.filter((s) => belongs(s, sec));
    empty = `Nothing in ${sec.label} yet.`;
  }
  const bands = compose(shown, o.width, at, priority);
  const st = stack(bands);
  const latest = newest(shown);
  return {
    status: shown.length === 0 && o.status === 'ready' ? 'empty' : o.status, message: shown.length === 0 && o.message === '' ? empty : o.message,
    layout: 'Autopaper default', composition: composition(bands), dateLine: dateLine(at), updated: latest === null ? '' : `Updated ${relative(latest, at)}`,
    sectionId, sectionLabel, viewId, viewLabel, mineState, mineFrom, note, count: shown.length, sections: secs, bands, routes: st.routes, titles: st.titles,
  };
}

export async function paperFront(a: PaperArgs, storage?: Storage): Promise<PaperFront> {
  const view = a.view === '' ? FRONT : a.view;
  const width = a.width >= 200 ? a.width : 393;
  syncAccountGen();
  if (a.tick !== lastTick) { kept.clear(); heldMemo = null; heldMemoEpoch += 1; composeMemo = null; clearFrontCache(); lastTick = a.tick; }
  const picks = view === MINE ? pickList(a.picks) : [];
  if (a.focus === 'away' && !kept.has('')) {
    // Not on top, and nothing asked this pull: the held list, no request (and not kept: the paper coming on top asks the server).
    let h = heldMemo;
    if (!h) {
      const g = accountGeneration(), ep = heldMemoEpoch;
      h = await heldListing(storage);
      if (g === accountGeneration() && ep === heldMemoEpoch) heldMemo = h;
    }
    syncAccountGen();
    if (kept.has('')) return composeCached(await listing('', storage), null, view, picks, width);    // another source (edition picks/cards) started the front list meanwhile: use its answer
    return composeCached(h, null, view, picks, width);
  }
  const frontP = listing('', storage);
  const secP = isCategory(view) ? listing(view, storage) : null;
  const r = await frontP;
  let category: Story[] | null = null;
  if (isCategory(view)) {
    const secs = sections(r.sections, r.stories);
    const id = resolveView(view, secs)?.id ?? view;
    const c = id === view && secP ? await secP : await listing(id, storage);
    if (c.status === 'ready') category = c.stories;
  }
  return composeCached(r, category, view, picks, width);
}

/** Drop only the shared /publications/front in-flight & short-TTL cache (sign-out / radio reset / pull-to-refresh). */
export function clearFrontCache(): void { frontEpoch += 1; frontInflight = null; frontCache = null; }
/** Forget the kept lists (tests). */
export function forget(): void { kept.clear(); heldMemo = null; heldMemoEpoch += 1; composeMemo = null; clearFrontCache(); lastTick = 0; memoGen = -1; }

/** Sign-out (account.ts): the cached front list on disk and what this session holds. Never throws. */
export async function wipePaper(storage: Storage | undefined): Promise<void> {
  kept.clear(); heldMemo = null; heldMemoEpoch += 1; composeMemo = null; clearFrontCache(); lastTick = 0; memoGen = -1;
  if (!storage) return;
  try { await storage.fs.rm(CACHE_FILE); } catch { /* absent */ }
}
