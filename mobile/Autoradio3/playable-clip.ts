import { parsePodcastClip, usableFingerprint } from '../AutoradioLab/clip-record.ts';

export function playableClip(record: string) {
  const clip = parsePodcastClip(record);
  if (!clip || !clip.fingerprint || !usableFingerprint(clip.fingerprint) ||
      clip.fingerprint.start < 0 || clip.fingerprint.end - clip.fingerprint.start > 900 ||
      new URL(clip.audioURL).protocol !== 'https:') return null;
  return clip;
}
