// The artwork at the head of a published Autopaper story: a rights-permitted
// photo with its credit, or a disclosed AI illustration. The server's record
// (the resolved bundle's image_url and image_provenance) decides; the page
// text never does. Returns '' when the story has no artwork.

type Provenance = {
  attribution?: unknown;
  license?: unknown;
  license_url?: unknown;
  source_url?: unknown;
  creator?: unknown;
  ai_generated?: unknown;
  label?: unknown;
} | null | undefined;

type BundleLike = {
  image_url?: unknown;
  image_alt?: unknown;
  image_provenance?: Provenance;
  publication?: { title?: unknown } | null;
} | null | undefined;

function escapeHTML(text: string): string {
  return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

function text(value: unknown): string {
  return typeof value === 'string' ? value.trim() : '';
}

/** A picture address the reader may load: the platform's own `/api/…` path or an https URL with a host; '' otherwise. */
export function safeImageURL(value: unknown): string {
  const raw = text(value);
  if (!raw || /[\u0000-\u001f\u007f\s\\]/.test(raw)) return '';
  if (raw.startsWith('/api/')) return raw;
  if (!raw.startsWith('https://')) return '';
  try {
    const u = new URL(raw);
    return u.protocol === 'https:' && u.hostname ? raw : '';
  } catch {
    return '';
  }
}

function safeHttpsURL(value: unknown): string {
  const raw = text(value);
  if (!raw || /[\u0000-\u001f\\]/.test(raw) || !raw.startsWith('https://')) return '';
  try {
    const u = new URL(raw);
    return u.protocol === 'https:' && u.hostname ? raw : '';
  } catch {
    return '';
  }
}

/** "AI illustration", or "Photo: <creator> · <license>" ("File photo: …" when labelled); empty when nothing is known. */
export function publishedImageCredit(p: Provenance): string {
  if (!p) return '';
  if (p.ai_generated === true) return 'AI illustration';
  const who = text(p.creator) || (text(p.source_url) ? 'Wikimedia Commons' : '');
  const parts = [who, text(p.license)].filter(Boolean);
  const label = text(p.label);
  return parts.length ? `${label || 'Photo'}: ${parts.join(' · ')}` : [label, text(p.attribution)].filter(Boolean).join(': ');
}

export function publishedImageHTML(bundle: BundleLike): string {
  const src = safeImageURL(bundle?.image_url);
  if (!src) return '';
  const alt = text(bundle?.image_alt) || text(bundle?.publication?.title);
  const credit = publishedImageCredit(bundle?.image_provenance);
  const source = safeHttpsURL(bundle?.image_provenance?.source_url);
  const caption = credit
    ? `<figcaption class="texture-published-credit" data-texture-image-credit>${
        source ? `<a href="${escapeHTML(source)}" target="_blank" rel="noopener noreferrer">${escapeHTML(credit)}</a>` : escapeHTML(credit)
      }</figcaption>`
    : '';
  return `<figure class="texture-published-figure" data-texture-published-image><img src="${escapeHTML(src)}" alt="${escapeHTML(alt)}" loading="lazy" decoding="async">${caption}</figure>`;
}

/**
 * The figure goes under the headline when the rendered body opens with one,
 * otherwise at the very top.
 */
export function withPublishedImage(renderedHTML: string, figureHTML: string): string {
  if (!figureHTML) return renderedHTML;
  const head = /^\s*<h1[\s>][\s\S]*?<\/h1>/i.exec(renderedHTML);
  if (!head) return figureHTML + renderedHTML;
  return head[0] + figureHTML + renderedHTML.slice(head[0].length);
}
