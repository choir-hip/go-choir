// The picture the lock screen and the Dynamic Island show for what is playing (the deck's `artwork`). Shared code decides it, eagerly and from what the phone
// already holds (a cached podcast feed, the story's own text): no request is made to find it. Native only fetches the address and falls back to the app icon.
// An address is accepted only as https (http is upgraded, as podcast-model's `https` does), else "" and the app icon shows.
import { https, webURL } from './podcast-model.ts';

export type StoryImage = { url: string; alt: string };

/** The optional image attachment supplied by the publication and front-list APIs. */
export function storyImage(url: unknown, alt: unknown): StoryImage | undefined {
  const address = typeof url === 'string' ? artworkAddress(url) : '';
  return address === '' ? undefined : { url: address, alt: typeof alt === 'string' ? alt : '' };
}

/** The artwork address as https, or "" when it is empty, not a web address, or carries a space. */
export function artworkAddress(s: string | undefined | null): string {
  const t = (s ?? '').trim();
  if (t === '' || /\s/.test(t) || t.length > 2048) return '';
  const w = webURL(t);
  return w === '' ? '' : https(w);
}

/** The first Markdown image `![alt](https://…)` (or an `http://` one, upgraded) in a story's text, as an address; "" when it holds none. */
export function firstImageOf(text: string | undefined | null): string {
  if (!text) return '';
  const re = /!\[[^\]]*\]\(\s*<?([^\s)>]+)>?(?:\s+"[^"]*")?\s*\)/g;
  for (let m = re.exec(text); m !== null; m = re.exec(text)) {
    const a = artworkAddress(m[1]);
    if (a !== '') return a;
  }
  return '';
}

/** The first of these that is an artwork address: the episode's own, then the show's, then the story's image. */
export function firstArtwork(...candidates: (string | undefined | null)[]): string {
  for (const c of candidates) { const a = artworkAddress(c); if (a !== '') return a; }
  return '';
}
