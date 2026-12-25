// The picture the lock screen and the Dynamic Island show for what is playing (the deck's `artwork`). Shared code decides it, eagerly and from what the phone
// already holds (a cached podcast feed, the story's own text): no request is made to find it. Native only fetches the address and falls back to the app icon.
// An address is accepted only as https (http is upgraded, as podcast-model's `https` does), else "" and the app icon shows.
import { https, webURL } from './podcast-model.ts';

export type StoryImage = { url: string; alt: string; credit?: string };

/** The optional image attachment supplied by the publication and front-list APIs. `provenance` is the server's `image_provenance`; its credit rides along when it states one. */
export function storyImage(url: unknown, alt: unknown, provenance?: unknown): StoryImage | undefined {
  const address = typeof url === 'string' ? artworkAddress(url) : '';
  if (address === '') return undefined;
  const credit = imageCredit(provenance);
  return { url: address, alt: typeof alt === 'string' ? alt : '', ...(credit === '' ? {} : { credit }) };
}

const text = (v: unknown): string => (typeof v === 'string' ? v.replace(/\s+/g, ' ').trim() : '');

/**
 * The quiet line under a story's image, from the server's `image_provenance`: "AI illustration" for generated artwork, else
 * "Photo: <creator> · <license>" (a public-domain image with no named creator from a source page reads "Photo: Wikimedia Commons · Public domain"). The server's `label` ("File photo") replaces "Photo".
 * "" when the server states nothing, so no caption is drawn for an image of unknown rights.
 */
export function imageCredit(provenance: unknown): string {
  if (provenance === null || typeof provenance !== 'object' || Array.isArray(provenance)) return '';
  const p = provenance as Record<string, unknown>;
  if (p.ai_generated === true) return 'AI illustration';
  const who = text(p.creator) !== '' ? text(p.creator) : text(p.source_url) !== '' ? 'Wikimedia Commons' : '';
  const parts = [who, text(p.license)].filter((x) => x !== '');
  const label = text(p.label);
  const line = parts.length > 0 ? `${label || 'Photo'}: ${parts.join(' · ')}` : [label, text(p.attribution)].filter((x) => x !== '').join(': ');
  return line.length > 120 ? `${line.slice(0, 119)}…` : line;
}

export type StoryPicture = { key: string; url: string; alt: string; caption: string; credit: string; sourceUrl: string; host: string };

/** The story's collection of real pictures (the bundle's `media_candidates`), for Sources: each with its caption and its "File photo: creator · license" line. An entry with no usable address is dropped. */
export function storyPictures(list: unknown): StoryPicture[] {
  if (!Array.isArray(list)) return [];
  const out: StoryPicture[] = [];
  for (const raw of list) {
    if (raw === null || typeof raw !== 'object') continue;
    const m = raw as Record<string, unknown>;
    const url = typeof m.image_url === 'string' ? artworkAddress(m.image_url) : '';
    if (url === '') continue;
    const sourceUrl = typeof m.source_url === 'string' ? artworkAddress(m.source_url) : '';
    const credit = imageCredit({ ...m, label: text(m.label) || 'File photo' });
    out.push({ key: text(m.corpus_image_id) || url, url, alt: text(m.image_alt) || text(m.caption), caption: text(m.caption), credit, sourceUrl, host: sourceUrl === '' ? '' : sourceUrl.replace(/^https:\/\/(?:www\.)?([^/?#]+).*$/i, '$1') });
  }
  return out;
}

/** The artwork address as https, or "" when it is empty, not a web address, or carries a space or a control character. */
export function artworkAddress(s: string | undefined | null): string {
  const t = (s ?? '').trim();
  if (t === '' || /[\s\u0000-\u001f\u007f]/.test(t) || t.length > 2048) return '';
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
