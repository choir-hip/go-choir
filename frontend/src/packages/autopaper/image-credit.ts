// The quiet caption under a story image on the front page. The server's
// image_provenance says whether the artwork is a rights-permitted photo or a
// disclosed AI illustration; the caption states which, briefly.

export type StoryImageProvenance = {
  attribution?: string;
  license?: string;
  source_url?: string;
  creator?: string;
  ai_generated?: boolean;
} | null | undefined;

/**
 * Only safe https:// URLs or root-relative /api/... paths are rendered as
 * story artwork. Rejects http:, protocol-relative //..., javascript:, data:, etc.
 */
export function safeImageURL(value: unknown): string {
  const raw = typeof value === 'string' ? value.trim() : '';
  if (!raw || /[\u0000-\u001f\\]/.test(raw)) return '';
  if (raw.startsWith('/api/')) return raw;
  if (!raw.startsWith('https://')) return '';
  try {
    const u = new URL(raw);
    return u.protocol === 'https:' && u.hostname ? raw : '';
  } catch {
    return '';
  }
}

/**
 * "AI illustration" for generated artwork, otherwise "Photo: <creator> ·
 * <license>" (a public-domain image with no named creator reads
 * "Photo: Wikimedia Commons · Public domain"). Empty when nothing is known.
 */
export function imageCredit(p: StoryImageProvenance): string {
  if (!p) return '';
  if (p.ai_generated) return 'AI illustration';
  const who = String(p.creator || '').trim() || (p.source_url ? 'Wikimedia Commons' : '');
  const parts = [who, String(p.license || '').trim()].filter(Boolean);
  if (parts.length) return `Photo: ${parts.join(' · ')}`;
  return String(p.attribution || '').trim();
}
