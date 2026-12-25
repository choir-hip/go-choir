// What a signed-out listener built on this phone goes with them when they sign in to a Choir computer (K21 O4): the interests and how much of each (onboarding-survey.ts), what is in
// Up next, and what they heard lately. It travels as READABLE, EDITABLE TEXT in the notebook, never as a hidden record:
//
//   ## Interests & intensity       - Jazz: deep          (a level in plain words: skip, light, steady, deep)
//   ## Listening queue             - Title of a story
//   ## Recently heard              - Title of a story
//
// The path, in three moves:
//   1. CAPTURE (signed out; and signed in while no computer can take the copy). Whenever the signed-out picks change, and once more at the moment a sign-in starts (app.ts `signInRun`, `reviewerRun`, while the key is still absent),
//      the phone writes the pending copy to `app:/data/state-carry.json`: { v: 1, pending: { interests, queue, heard } | null, delivered: <digest of the text last delivered> }. It is a copy of text, with no ids, no keys, no paths,
//      bounded (boundSnapshot) when it is written as well as when it is read. A free-tier listener (signed in, no Choir computer: the computer answers 403, e.g. cloud_computer_not_entitled) keeps listening and shaping: while the copy is
//      pending or parked the account's picks, the CURRENT queue and the CURRENT heard list replace it, so what goes into the notebook when a computer comes is the latest, not the day of sign-up. With a copy delivered and nothing
//      waiting nothing is captured (the notebook is the listener's now). A locked or unreadable key (unknown) captures and delivers nothing. A sign-in that finds a stamp of another account wipes this file with every other store
//      (account.ts), so one account's pending text never reaches another.
//   2. DELIVER (signed in, once). `carrySignedOutStateOnSignIn` finds the listener's notebook (never creates one on a guess: the computer must answer "none"), and ADDS the sections it does not already have.
//      A section the notebook already holds is the listener's and is left exactly as it is; the notebook's other text is never rewritten. A write the editor refuses (unsent text there: busy) or the
//      computer cannot take leaves the pending copy for the next try.
//   3. CLEAR. Only after the notebook holds the text is the pending copy emptied and the digest kept, so the same text is never written twice (a second call, or a launch after a write whose answer was
//      lost, finds the sections there and writes nothing).
//   4. PARK. A 403 from the computer is not an error to retry: the status is `no_computer`, the file stays exactly as it is, and the page stops asking (`CarryView.parked`; no 30 second poll, no repeated refusal in the
//      telemetry) until a sign-in, a launch or an explicit try. A network error, a 5xx or a 429 is `later` and is retried as before.
// Every step checks the account generation (api.ts): a delivery for an account that has since signed out writes no file and no notebook line. Sign-out wipes the file (account.ts WIPES).
//
// Failure list (each line has a test in state-carry.test.ts):
//  SC1 The text is plain markdown headed as above, one bullet per item; a section with nothing in it is not written; nothing at all is the empty text.
//  SC2 The text is bounded: at most 40 interests, 25 queued, 40 heard, 120 characters a title and 6 KB in all, however much was kept.
//  SC3 No secret, key, address or id gets in: a title that is a link (with or without a scheme), an e-mail address, a mailto: link, a token or key as it is written (choir_sk_..., sk-..., token=...) or a long run of characters is dropped or cut; the snapshot carries titles and words only.
//  SC4 The queue and the heard list come from the phone's run sheet by shape: a corrupt or missing sheet is nothing; only listenable entries count; a heard title is named once, newest first.
//  SC5 Capture keeps the signed-out picks, queue and heard text; signed in it works only while a copy is pending or parked (then with the account's picks and the current queue and heard); never when the key is unknown; it keeps what was already delivered.
//  SC6 Delivery adds the three sections to an existing notebook without touching its other text; a section already there is skipped, not rewritten; with no notebook it makes one (only when the computer says none).
//  SC7 Delivery is once: the same pending text twice writes once; a notebook that already holds it writes nothing and still clears the pending copy.
//  SC8 A computer that cannot answer, a busy editor and a refused write leave the pending copy and write no marker; the next call tries again.
//  SC9 An account that moved on during the delivery writes nothing (no notebook line, no file); a second call at once is the first (one at a time).
//  SC10 The wipe removes the file and forgets a delivery in flight; the signed-in survey path writes the same readable section (settleInterests: for the account it began under, checked after every wait) and a signed-out one only captures.
//  SC11 A 403 parks the copy (no_computer): the file is kept, the page's view says parked, nothing asks again by itself; a 5xx or a network error is `later`; an explicit try goes through and a computer that can take it carries and unparks.
//  SC12 The raw pending copy is bounded when it is written (40/25/40 items, 6 KB), not only when it is read.
import type { Storage } from './app.contract.d.ts';
import { accountGeneration, authedJSON, HTTPError, keyState, writeCurrent } from './api.ts';
import { lookupEdition, sectionKey, sha256, TITLE, topicKey } from './notebook.ts';
import { textureSource } from './content.ts';
import { textureWriteAutomatic } from './texture-edit.ts';
import { decodeSheet, ahead as aheadOf, type Entry, type Sheet } from './runsheet-model.ts';
import { levelOf, clampLevel, readSurvey, recordTopics, tidyLabel, type Env as SurveyEnv } from './onboarding-survey.ts';
import { canonicalSectionId, learnedInterestsForCarry, readTaste } from './radio-taste.ts';

export const CARRY_FILE = 'app:/data/state-carry.json';
/** The run sheet's file (radio-bridge.ts SHEET_FILE; state-carry.test.ts keeps the two equal). Only read here. */
export const SHEET_PATH = 'app:/data/runsheet.json';
export const LIMITS = { interests: 40, queue: 25, heard: 40, title: 120, bytes: 6 * 1024 };
export const HEADINGS = { interests: 'Interests & intensity', queue: 'Listening queue', heard: 'Recently heard' } as const;

export type Interest = { label: string; level: number };
export type Snapshot = { interests: Interest[]; queue: string[]; heard: string[] };
export const emptySnapshot = (): Snapshot => ({ interests: [], queue: [], heard: [] });
type Kept = { pending: Snapshot | null; delivered: string };

// ---- the text

const TLDS = 'com|org|net|io|co|news|app|dev|ai|edu|gov|info|me|tv|us|uk|ly|xyz|fm|cc|sh|ca|de|fr';
/** SC3: a title as plain words: no control characters, no address, link, token or key as it is written, no long run of characters, one space between words, at most 120 characters. Empty when nothing readable is left. */
export function cleanTitle(s: unknown): string {
  if (typeof s !== 'string') return '';
  let t = s.replace(/[\u0000-\u001F\u007F]+/g, ' ');
  t = t.replace(/\bmailto:\S*/gi, ' ').replace(/\S+@\S+/g, ' ');                                                            // an e-mail address, with or without mailto:
  t = t.replace(/\b(?:https?|ftp|file):\/\/\S*/gi, ' ').replace(/\bwww\.\S+/gi, ' ');                                      // an address, with its query and its token
  t = t.replace(/\b[a-z0-9-]+(?:\.[a-z0-9-]+)*\.[a-z]{2,}(?::\d+)?[/?#]\S*/gi, ' ');                                         // an address with no scheme: host.tld/path?query
  t = t.replace(new RegExp(`\\b[a-z0-9-]+(?:\\.[a-z0-9-]+)*\\.(?:${TLDS})\\b(?::\\d+)?`, 'gi'), ' ');                          // a bare host on a common top-level domain
  t = t.replace(/\b(?:localhost|\d{1,3}(?:\.\d{1,3}){3})(?::\d+)?(?:[/?#]\S*)?/gi, ' ');                                          // localhost and a bare IP address
  t = t.replace(/\b(?:token|key|secret|password|passwd|pwd|auth|sig|signature|api[_-]?key|access[_-]?token)=\S*/gi, ' ');    // a secret as a query pair
  t = t.replace(/\bBearer\s+\S+/gi, ' ');
  t = t.replace(/(^|[^A-Za-z0-9])(?:choir_[A-Za-z0-9_-]*|(?:ck|sk|pk|tok|token|key)[_-][A-Za-z0-9_-]{6,})/gi, '$1 ');       // a key as it is written (choir_sk_..., sk-..., ck_live_...)
  t = t.replace(/\b[A-Fa-f0-9]{20,}\b/g, ' ').replace(/\b[A-Za-z0-9+/_=-]{28,}\b/g, ' ');                                    // a long unbroken run: a key, a hash, an id
  t = t.replace(/\s+/g, ' ').trim();
  return [...t].slice(0, LIMITS.title).join('').trim();
}

const bullets = (items: string[]): string => items.map((x) => `- ${x}`).join('\n');

const levelWord = (n: number): string => levelOf(clampLevel(n)).name.toLowerCase();
const render = (b: Snapshot): string => {
  const sections = [{ heading: HEADINGS.interests, lines: b.interests.map((i) => `${i.label}: ${levelWord(i.level)}`) }, { heading: HEADINGS.queue, lines: b.queue }, { heading: HEADINGS.heard, lines: b.heard }];
  return sections.filter((x) => x.lines.length > 0).map((x) => `## ${x.heading}\n${bullets(x.lines)}\n`).join('\n');
};

/** SC2, SC3: the snapshot as it may be kept and carried: every title clean, each named once, at most 40 interests, 25 queued, 40 heard and 6 KB of text in all (the oldest heard go first, then the queue's tail, then the interests' tail). */
export function boundSnapshot(s: Snapshot): Snapshot {
  const seen = new Set<string>();
  const interests: Interest[] = [];
  for (const i of s.interests) {
    const label = cleanTitle(tidyLabel(i.label)); const k = canonicalSectionId(label) || topicKey(label);
    if (k === '' || seen.has(k)) continue;
    seen.add(k); interests.push({ label, level: clampLevel(i.level) });
    if (interests.length >= LIMITS.interests) break;
  }
  const titles = (list: string[], max: number): string[] => {
    const out: string[] = [], once = new Set<string>();
    for (const t of list) { const c = cleanTitle(t); const k = topicKey(c); if (k === '' || once.has(k)) continue; once.add(k); out.push(c); if (out.length >= max) break; }
    return out;
  };
  const b: Snapshot = { interests, queue: titles(s.queue, LIMITS.queue), heard: titles(s.heard, LIMITS.heard) };
  const enc = new TextEncoder();
  for (const list of [b.heard, b.queue, b.interests] as unknown[][]) while (list.length > 0 && enc.encode(render(b)).length > LIMITS.bytes) list.pop();
  return b;
}

/** SC1, SC2: the carried text, or '' when there is nothing to carry. */
export const buildStateCarryText = (s: Snapshot): string => render(boundSnapshot(s));

/** A name for the text (the notebook's SHA-256 as hex, cut to 24 characters): what "delivered" remembers. Not a secret, and not the text. */
const digestOf = (text: string): string => [...sha256(new TextEncoder().encode(text))].map((b) => b.toString(16).padStart(2, '0')).join('').slice(0, 24);

/** SC6: the notebook with the carried sections added. A section the notebook already holds is left as it is; the text before is never rewritten. The same text when nothing is missing. */
export function mergeCarryText(current: string | null, text: string): string {
  const parts = text.replace(/\r\n/g, '\n').split(/^(?=## )/m).filter((p) => p.startsWith('## '));
  if (current === null || current.trim() === '') return `# ${TITLE}\n\n${parts.join('\n').replace(/\n*$/, '\n')}`;
  const have = new Set(current.replace(/\r\n/g, '\n').split('\n').filter((l) => l.startsWith('## ')).map((l) => sectionKey(l.slice(3).trim())));
  const add = parts.filter((p) => !have.has(sectionKey(p.split('\n')[0].slice(3).trim())));
  if (add.length === 0) return current;
  return `${current.replace(/\s+$/, '')}\n\n${add.join('\n').replace(/\n*$/, '\n')}`;
}

// ---- the phone's own copy of what is queued and heard

const LISTENABLE = new Set(['story', 'clip', 'take', 'episode', 'page', 'document', 'video']);
/** SC4: titles of what is queued and what was heard, from the run sheet's file text. Nothing for a file that is missing, corrupt or not a sheet. */
export function sheetTitles(text: string | undefined): { queue: string[]; heard: string[] } {
  const none = { queue: [] as string[], heard: [] as string[] };
  if (!text) return none;
  let sheet: Sheet;
  try { sheet = decodeSheet((JSON.parse(text) as { sheet?: unknown }).sheet); } catch { return none; }
  const title = (e: Entry): string => (LISTENABLE.has(e.kind) ? cleanTitle(e.title) : '');
  const queue = aheadOf(sheet).map(title).filter((t) => t !== '');
  const heard = sheet.entries.filter((e) => e.state === 'heard').reverse().map(title).filter((t) => t !== '');
  return { queue, heard };
}

async function readText(storage: Storage | undefined, path: string): Promise<string | undefined> {
  if (!storage) return undefined;
  try { return new TextDecoder().decode(await storage.fs.readFile(path)); } catch { return undefined; }
}

/** The snapshot as the phone holds it now: the survey's picks (signed out: only the signed-out listener's; `signedIn`: the account's too, for a listener whose computer cannot take the copy yet), and the run sheet's queue and heard. */
export async function readSnapshot(storage: Storage | undefined, signedIn = false): Promise<Snapshot> {
  const survey = await readSurvey(storage);
  const sheet = sheetTitles(await readText(storage, SHEET_PATH));
  const explicit = survey.origin === 'signedOut' || signedIn ? survey.picks.map((p) => ({ label: p.label, level: p.level })) : [];
  const explicitIds = new Set(explicit.map((p) => canonicalSectionId(p.label)).filter((x) => x !== ''));
  const learned = learnedInterestsForCarry(await readTaste(storage)).filter((p) => !explicitIds.has(canonicalSectionId(p.label)));
  return { interests: [...explicit, ...learned], queue: sheet.queue, heard: sheet.heard };
}

// ---- the kept file

function parseKept(text: string | undefined): Kept {
  const none: Kept = { pending: null, delivered: '' };
  if (!text) return none;
  try {
    const o = JSON.parse(text) as Record<string, unknown>;
    if (!o || typeof o !== 'object' || Array.isArray(o)) return none;
    const delivered = typeof o.delivered === 'string' && o.delivered.length <= 64 ? o.delivered : '';
    const p = o.pending as Record<string, unknown> | null | undefined;
    if (!p || typeof p !== 'object') return { pending: null, delivered };
    const strs = (v: unknown, max: number): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string').map(cleanTitle).filter((x) => x !== '').slice(0, max) : []);
    const interests = (Array.isArray(p.interests) ? p.interests : []).flatMap((x): Interest[] => {
      const r = x as Record<string, unknown> | null;
      return r && typeof r === 'object' && typeof r.label === 'string' ? [{ label: tidyLabel(r.label), level: clampLevel(r.level) }] : [];
    }).slice(0, LIMITS.interests);
    return { pending: boundSnapshot({ interests, queue: strs(p.queue, LIMITS.queue), heard: strs(p.heard, LIMITS.heard) }), delivered };
  } catch { return none; }
}
const readKept = async (storage: Storage | undefined): Promise<Kept> => parseKept(await readText(storage, CARRY_FILE));
const writeKept = (gen: number, storage: Storage | undefined, k: Kept): Promise<boolean> => writeCurrent(gen, storage, CARRY_FILE, new TextEncoder().encode(JSON.stringify({ v: 1, pending: k.pending ? boundSnapshot(k.pending) : null, delivered: k.delivered })));   // bounded on the way out as on the way in

/** Sign-out: the file goes (account.ts WIPES) and a delivery in flight is forgotten (its steps find the generation moved). */
export function forgetCarry(): void { delivering = null; lastStatus = ''; parkedGen = null; }
export async function wipeCarry(storage: Storage | undefined): Promise<void> {
  forgetCarry();
  if (!storage) return;
  try { await storage.fs.rm(CARRY_FILE); } catch (e) { try { await storage.fs.stat(CARRY_FILE); } catch { return; } throw e; }
}

// ---- what the real phone supplies, and what a test replaces

export type Net = { json(path: string, opts?: { method?: 'GET' | 'POST'; body?: unknown }): Promise<{ body: unknown }> };
export type Deps = {
  net: Net;
  writeAutomatic: (address: string, text: string, from: string | null) => Promise<'saved' | 'busy' | 'failed'>;
  /** The account state: 'signedOut' (the key is absent), 'signedIn' (a key is there) or 'unknown' (a locked or unreadable key: nothing is captured, nothing is delivered). */
  account: () => Promise<'signedOut' | 'signedIn' | 'unknown'>;
};
export const realDeps = (storage: Storage | undefined): Deps => ({
  net: { json: (path, opts) => authedJSON(path, opts) },
  writeAutomatic: (address, text, from) => textureWriteAutomatic(address, text, from, storage),
  account: async () => { try { const k = (await keyState()).state; return k === 'absent' ? 'signedOut' : k === 'present' ? 'signedIn' : 'unknown'; } catch { return 'unknown'; } },
});
/** The survey's environment: whether there is an account, and the capture after a change. */
export const surveyEnv = (storage: Storage | undefined, d: Deps = realDeps(storage)): SurveyEnv => ({
  signedOut: async () => (await d.account()) === 'signedOut',
  changed: async () => { await captureSignedOutState(storage, d); },
});

// ---- capture

/** SC5: keep the snapshot as the pending copy.
 *  - Signed out: always (the picks, the queue and what was heard, as the phone holds them now).
 *  - Signed in: only while the copy cannot reach a computer yet (a copy is pending, or the computer said it has none: `parkedGen`), and then with the account's picks too and the CURRENT queue and heard, so a free-tier
 *    listener who keeps listening and adjusting carries today's text, not the text of the day they signed up, when a computer comes. An account with a delivered copy and nothing waiting is the notebook's now: nothing is captured.
 *  - Unknown (a locked or unreadable key): nothing.
 *  When there is nothing to carry it clears the pending copy. Never throws past a refusal: false. */
export async function captureSignedOutState(storage: Storage | undefined, d: Deps = realDeps(storage), snapshot?: Snapshot): Promise<boolean> {
  if (!storage) return false;
  const gen = accountGeneration();
  const account = await d.account();
  if (gen !== accountGeneration() || (account !== 'signedOut' && account !== 'signedIn')) return false;
  const inn = account === 'signedIn';
  if (inn && (await readKept(storage)).pending === null && parkedGen !== gen) return false;
  const snap = snapshot ?? (await readSnapshot(storage, inn));
  if (gen !== accountGeneration()) return false;
  const kept = await readKept(storage);                                                                   // as late as possible: a delivery that landed meanwhile is not undone
  const text = buildStateCarryText(snap);
  const pending = text === '' || digestOf(text) === kept.delivered ? null : boundSnapshot(snap);
  return writeKept(gen, storage, { pending, delivered: kept.delivered });
}

// ---- delivery

/** `no_computer`: the account has no Choir computer that can take the copy (the server said 403, e.g. cloud_computer_not_entitled). The copy stays on the phone, nothing polls, and the next sign-in, launch or explicit try asks again. */
export type CarryStatus = 'nothing' | 'carried' | 'already' | 'later' | 'no_computer';
let delivering: Promise<CarryStatus> | null = null;
/** The account generation for which the computer said it cannot take the copy (a 403). Memory only: a launch asks once more, a sign-out or another account forgets it. */
let parkedGen: number | null = null;
const isParked = (): boolean => parkedGen !== null && parkedGen === accountGeneration();
/** A refusal that waiting does not change: the server answered 403 (not entitled to a computer, or a key without the scope). A network error, a 5xx and a 429 are the computer being slow: they are tried again. */
const isNotEntitled = (e: unknown): boolean => e instanceof HTTPError ? e.status === 403 : (e as { status?: unknown } | null)?.status === 403;

/** The pending copy, for the page's retry (a pure read). */
export async function carryPending(storage: Storage | undefined): Promise<boolean> {
  const k = await readKept(storage);
  return k.pending !== null && buildStateCarryText(k.pending) !== '';
}

/** SC6 to SC9: add the pending text to the notebook, once, and clear it after. One at a time. */
export function carrySignedOutStateOnSignIn(storage: Storage | undefined, d: Deps = realDeps(storage)): Promise<CarryStatus> {
  if (delivering) return delivering;
  const p = deliverNow(storage, d).catch((): CarryStatus => 'later').finally(() => { if (delivering === p) delivering = null; });
  delivering = p;
  return p;
}

/** One try. A 403 from the computer (not an error to retry) parks the copy for this account generation: `no_computer`, the file untouched, and the page stops asking until something changes. */
async function deliverNow(storage: Storage | undefined, d: Deps): Promise<CarryStatus> {
  if (!storage) return 'nothing';
  const gen = accountGeneration();
  const seen = { refused: false };
  const watched: Deps = { ...d, net: { json: async (path, opts) => { try { return await d.net.json(path, opts); } catch (e) { if (isNotEntitled(e)) seen.refused = true; throw e; } } } };
  let status: CarryStatus;
  try { status = await tryDeliver(storage, watched, gen); } catch (e) { if (!seen.refused) throw e; status = 'later'; }
  if (gen !== accountGeneration()) return 'later';
  if (seen.refused && status === 'later') { parkedGen = gen; return 'no_computer'; }
  if ((status === 'carried' || status === 'already') && parkedGen === gen) parkedGen = null;
  return status;
}

async function tryDeliver(storage: Storage, d: Deps, gen: number): Promise<CarryStatus> {
  if ((await d.account()) !== 'signedIn' || gen !== accountGeneration()) return 'later';              // an account first: signed out the text waits on the phone
  const kept = await readKept(storage);
  if (!kept.pending) return 'nothing';
  const text = buildStateCarryText(kept.pending);
  if (text === '') { await writeKept(gen, storage, { pending: null, delivered: kept.delivered }); return 'nothing'; }
  const digest = digestOf(text);
  const done = async (status: CarryStatus): Promise<CarryStatus> => {
    if (gen !== accountGeneration()) return 'later';
    return (await writeKept(gen, storage, { pending: null, delivered: digest })) ? status : 'later';
  };
  if (digest === kept.delivered) return done('already');
  const get = async (path: string): Promise<unknown> => (await d.net.json(path)).body;
  const ed = await lookupEdition(get);
  if (ed === null || gen !== accountGeneration()) return 'later';                                       // the computer cannot say: never create on a guess
  let address = '', current: string | null = null;
  if (ed.found) {
    address = `texture:${ed.docID}`;
    try { current = await textureSource(ed.docID, get); } catch { return 'later'; }
  } else {
    const r = await d.net.json('/api/texture/documents', { method: 'POST', body: { title: TITLE } });
    const id = typeof (r.body as { doc_id?: unknown } | null)?.doc_id === 'string' ? (r.body as { doc_id: string }).doc_id : '';
    if (id === '' || gen !== accountGeneration()) return 'later';
    address = `texture:${id}`;
  }
  if (gen !== accountGeneration()) return 'later';
  const merged = mergeCarryText(current, text);
  if (merged === current) return done('already');                                                        // every section is the listener's already
  const r = await d.writeAutomatic(address, merged, current);                                            // one call inside the editor's queue: unsent text there is 'busy', ours to leave alone
  if (r !== 'saved' || gen !== accountGeneration()) return 'later';
  return done('carried');
}

/** SC10: the interests of a finished topics step. Signed in: the snapshot (the account's picks at their levels, the CURRENT queue and heard) is kept as the pending copy and the readable sections go to the notebook now (once; a
 *  section already there is the listener's); with no computer to take it the copy waits (parked) and nothing is asked again. Signed out: the picks are kept (each at its level) and captured for the sign-in. Never throws. */
export async function settleInterests(storage: Storage | undefined, topics: string[], d: Deps = realDeps(storage)): Promise<void> {
  try {
    if (!storage) return;
    const gen = accountGeneration();                                                                    // before any wait: every step below is for THIS account
    const env = surveyEnv(storage, d);
    await recordTopics(storage, topics, { signedOut: env.signedOut });                                  // every pick is kept at its level; a signed-out listener's copy is captured just below
    if (gen !== accountGeneration()) return;
    const account = await d.account();
    if (gen !== accountGeneration()) return;
    if (account === 'signedOut') { await captureSignedOutState(storage, d); return; }
    if (account !== 'signedIn') return;
    const snap = await readSnapshot(storage, true);
    if (gen !== accountGeneration()) return;
    const text = buildStateCarryText(snap);
    if (text === '') return;
    const kept = await readKept(storage);
    if (gen !== accountGeneration()) return;
    if (digestOf(text) === kept.delivered) return;                                                      // the notebook has this text already
    if (!(await writeKept(gen, storage, { pending: snap, delivered: kept.delivered }))) return;
    if (!isParked()) await carrySignedOutStateOnSignIn(storage, d);                                    // a computer that said it has none is not asked again by this step
  } catch { /* the survey is never a reason for the first run to stop */ }
}

// ---- the page's two calls

/** `pending`: a copy waits. `parked`: the computer said it cannot take it (no_computer), so the page does not ask again by itself; `status`: what the last try said. */
export type CarryView = { pending: boolean; parked: boolean; status: string };
let lastStatus = '';
/** The Contract's read: is a pending copy waiting, is it parked, and what the last try said. A pure read. */
export async function carryView(storage: Storage | undefined): Promise<CarryView> { return { pending: await carryPending(storage), parked: isParked(), status: lastStatus }; }
/** The Contract's try (a mutation): deliver once if signed in, even when parked (an explicit try is the way back); answers the same view. */
export async function carryAct(storage: Storage | undefined, d: Deps = realDeps(storage)): Promise<CarryView> {
  lastStatus = await carrySignedOutStateOnSignIn(storage, d);
  return carryView(storage);
}
