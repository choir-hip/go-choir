import { usable, type Clip } from './clips.ts';
import { audio as audioEntry } from './runsheet-entries.ts';
import { episodeKey } from './podcast-model.ts';
import type { Entry } from './runsheet-model.ts';
/** The entry a clip plays as. The episode id is the podcast key of the feed and the guid (else the audio address); a clip with no feed has none. */
export function clipEntryOf(c: Clip, by: 'listener' | 'phone' = 'listener'): Entry {
  const episode_id = c.feedURL === '' ? undefined : episodeKey(c.feedURL, c.episodeGUID !== '' ? c.episodeGUID : c.audioURL);
  const a = { url: c.audioURL, title: c.episodeTitle === '' ? c.show : c.episodeTitle, show: c.show, ...(episode_id !== undefined ? { episode_id } : {}) };
  // A repaired clip's top-level start/end are the old file's bounds; the fingerprint's bounds are the clip's true range.
  const bound = usable(c.fingerprint) ? c.fingerprint! : null;
  return bound ? audioEntry({ ...a, start: bound.start, end: bound.end }, c.clipID, by) : audioEntry(a, undefined, by);
}
