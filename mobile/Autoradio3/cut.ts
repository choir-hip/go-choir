import {episodeMedia} from './shows.ts'
import { parsePodcastClip, usableFingerprint, type PodcastClip } from '../AutoradioLab/clip-fingerprint.ts';
import { createClipLocator, type ClipLocation } from '../AutoradioLab/clip-locator.ts';

import { briefings, renderSample } from './briefing.ts';
type Locate = (clip: PodcastClip, signal: AbortSignal) => Promise<ClipLocation>;
type Brief = typeof briefings.render;
type Cut = { key: string; url: string; seconds: number; reason: string };

export function playableClip(record: string) {
  const clip = parsePodcastClip(record);
  if (!clip || !clip.fingerprint || !usableFingerprint(clip.fingerprint) ||
      clip.fingerprint.start < 0 || clip.fingerprint.end - clip.fingerprint.start > 900 ||
      new URL(clip.audioURL).protocol !== 'https:') return null;
  return clip;
}

// The selected row owns the only cut. The queue itself holds no media bytes.
export function createCutSource(locate: Locate, brief: Brief = briefings.render) {
  let active: AbortController | undefined;
  let url = '';
  function dispose() {
    active?.abort();
    active = undefined;
    if (url) URL.revokeObjectURL(url);
    url = '';
  }
  async function read(record: string, key: string, words = '', voice = 'heart'): Promise<Cut> {
    dispose();
    const refused = (reason: string) => ({ key, url: '', seconds: 0, reason });
    const enclosure=episodeMedia(record)
    if(enclosure) return {key,url:enclosure,seconds:0,reason:""}
    if (!record && words.trim()) {
      const owner = active = new AbortController();
      try {
        const bytes = await brief(words, owner.signal, voice);
        if (owner !== active) return refused('Selection changed.');
        url = URL.createObjectURL(new Blob([bytes], {type:'audio/wav'}));
        return { key, url, seconds:(bytes.length-44)/48000, reason:'' };
      } catch {
        return refused(owner !== active ? 'Selection changed.' : 'Could not read this summary.');
      }
    }
    const clip = playableClip(record);
    if (!clip) return refused('No verifiable excerpt.');
    const owner = active = new AbortController();
    try {
      const result = await locate(clip, owner.signal);
      if (owner !== active) return refused('Selection changed.');
      if ('refused' in result) return refused('Could not verify this excerpt.');
      const cut = result.located;
      url = URL.createObjectURL(new Blob([new Uint8Array(cut.bytes)], { type: cut.mime }));
      return { key, url, seconds: cut.seconds, reason: '' };
    } catch {
      return refused(owner !== active ? 'Selection changed.' : 'Could not load this excerpt.');
    }
  }
  return { read, dispose };
}

const locator = createClipLocator();
// Sample playback has a separate URL lease. Pausing a story must retain its exact position.
export const samples = createCutSource((clip, signal) => locator.locate(clip, signal), renderSample);
const selected = createCutSource((clip, signal) => locator.locate(clip, signal));
if (typeof window !== 'undefined') window.addEventListener('pagehide', event => {
  if (!event.persisted) { samples.dispose(); selected.dispose(); briefings.dispose(); }
});
export const readCut = selected.read;
