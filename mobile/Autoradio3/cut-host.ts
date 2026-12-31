// A publisher enclosure is already playable. Only the native Deck can
// verify an excerpt or render speech. Never substitute unverified audio.
import { episodeMedia } from './shows.ts';
export { playableClip } from './playable-clip.ts';

export async function readCut(
  record: string,
  key: string,
  _words = '',
  _voice = 'heart',
  _route = '',
  _articleRevision = 0,
  _chunkIndex = 0,
  _title = '',
  _dek = '',
) {
  const url = episodeMedia(record);
  return {
    key,
    url,
    seconds: 0,
    reason: url ? '' : 'Native audio unavailable.',
    chunkIndex: 0,
    chunkCount: 1,
    baseSeconds: 0,
    totalSeconds: 0,
    chunkStarts: [0],
  };
}

export function disposeCut() {}

export const samples = { read: readCut, dispose() {} };
