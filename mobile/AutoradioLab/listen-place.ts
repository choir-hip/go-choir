// The listener's place: what was on air, where in it, and whether the listener had paused it. Kept in a small file of its own beside the sheet
// (`app:/data/listening.json`, radio-bridge.ts), so a relaunch takes the radio up where the listener left it instead of closing the entry as
// interrupted (docs/problems/radio-restore-empty-after-let-go-2026-11-25.md, "Follow-up"). It is the account's: the sign-out wipe removes it with
// the sheet (account.ts `wipedPaths`), and a place that names an entry not on air in the restored sheet is not used.
//
// This restores a listener's place; it resumes no computer work. Nothing here is posted: the sheet's own ops (on air, heard, skipped) are the record.
//
// Where in an entry: audio by its seconds (the deck starts an item at `seconds`); speech by the paragraph the voice was in, counted in the text
// handed to the deck, with that text's digest so a text rewritten since is started from its beginning rather than at a paragraph of other words.
import { digestOf } from './radio-follow.ts';

export type ListenPlace = {
  /** The entry on air ('' when nothing was). */
  id: string;
  /** Audio: the seconds reached. */
  seconds: number;
  /** Speech: the paragraph the voice was in (0 is the first), counted in the whole text whose digest is `digest`. */
  para: number;
  digest: string;
  /** The listener paused it (not the system): a relaunch soon after does not play over that. */
  paused: boolean;
  /** When it was paused (device epoch milliseconds), only while `paused`: a relaunch five minutes or more later plays on (`shouldAutoplayOnLaunch`). Absent in a place written before it existed. */
  pausedAt?: number;
};

export const NO_PLACE: ListenPlace = { id: '', seconds: 0, para: 0, digest: '', paused: false };
/** While it plays, the place is written at most this often (device time); a new entry or a pause is written at once. */
export const PLACE_EVERY_MS = 15_000;

/** Owner, 2026-12-18: "Opening the app should autoplay even if it was last paused if the pause was like 5+ minutes ago". A pause younger than this is kept across a relaunch. */
export const AUTOPLAY_AFTER_PAUSE_MS = 5 * 60 * 1000;

/** `pausedAt` as the file may carry it: a finite positive whole number of milliseconds, else none. */
const stampOf = (v: unknown): number | undefined => (typeof v === 'number' && Number.isInteger(v) && v > 0 ? v : undefined);

export function encodePlace(p: ListenPlace): string {
  const { pausedAt, ...rest } = p;
  const at = p.paused ? stampOf(pausedAt) : undefined;           // an unpaused place carries no stamp
  return JSON.stringify(at === undefined ? rest : { ...rest, pausedAt: at });
}

/** The place from its file's text; anything else is no place (a file the next write replaces). */
export function decodePlace(text: string | undefined): ListenPlace | undefined {
  if (!text) return undefined;
  try {
    const o = JSON.parse(text) as Record<string, unknown>;
    const num = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) && v >= 0 ? v : 0);
    if (typeof o.id !== 'string') return undefined;
    const paused = o.paused === true, at = paused ? stampOf(o.pausedAt) : undefined;
    return { id: o.id, seconds: num(o.seconds), para: Math.floor(num(o.para)), digest: typeof o.digest === 'string' ? o.digest : '', paused, ...(at === undefined ? {} : { pausedAt: at }) };
  } catch { return undefined; }
}

/** Does the radio play on its own at launch? Yes when nothing was paused, or the listener's pause is `AUTOPLAY_AFTER_PAUSE_MS` or more old. No when it is younger, and (the conservative side, never sound over
 *  a listener who may have just paused) when the pause has no known time (a place written before `pausedAt`) or the device time is not known now. */
export function shouldAutoplayOnLaunch(place: ListenPlace | undefined, nowMs: number): boolean {
  if (!place || !place.paused) return true;
  const at = stampOf(place.pausedAt);
  return at !== undefined && Number.isFinite(nowMs) && nowMs > 0 && nowMs - at >= AUTOPLAY_AFTER_PAUSE_MS;
}

/** The paragraph (0-based) that the UTF-16 offset `start` falls in, paragraphs being separated by a blank line as the deck's `paragraphs` are. */
export function paragraphAt(text: string, start: number): number {
  if (start <= 0) return 0;
  let n = 0, i = text.indexOf('\n\n');
  while (i >= 0 && i < start) { n += 1; i = text.indexOf('\n\n', i + 2); }
  return n;
}

/** The text to hand the deck to take speech up at paragraph `para` of `text`: the same text from that paragraph on, when `digest` is still the
 *  text's own (the words were not rewritten since) and the paragraph exists; otherwise undefined (start from the beginning). */
export function resumeText(text: string, para: number, digest: string): string | undefined {
  if (para <= 0 || digest === '' || digestOf(text) !== digest) return undefined;
  const ps = text.split('\n\n');
  if (para >= ps.length) return undefined;
  return ps.slice(para).join('\n\n');
}

/** Is a write of the place due? A new entry, or a pause or play, at once; a place that moved, after PLACE_EVERY_MS of device time. */
export function placeDue(saved: ListenPlace | undefined, now: ListenPlace, nowMs: number, savedAt: number): boolean {
  if (!saved) return now.id !== '';
  if (saved.id !== now.id || saved.paused !== now.paused) return true;
  if (now.paused && stampOf(now.pausedAt) !== undefined && stampOf(saved.pausedAt) !== stampOf(now.pausedAt)) return true;                 // a legacy pause gets stamped once, and a fresh pause replacing an unflushed earlier pause writes its new timestamp at once (a standing pause keeps the same `pausedAt`, so it never churns)
  if (now.id === '') return false;
  const moved = Math.floor(saved.seconds) !== Math.floor(now.seconds) || saved.para !== now.para || saved.digest !== now.digest;
  return moved && nowMs > 0 && (savedAt <= 0 || nowMs - savedAt >= PLACE_EVERY_MS);       // with no device time a move alone is never due (it would be every pulse)
}
