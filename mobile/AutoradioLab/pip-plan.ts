// Universal Radio Picture-in-Picture: the shared visual plan (Release 3). Pure functions only: the current deck item,
// its attached artwork (Seam 2) or permitted podcast art, caption and the active Color Field theme resolve to a small
// immutable plan for the native visual track. Nothing here performs network work, paid image generation, reads a
// clock or touches native code: image lookup happens elsewhere, never on play. Private segments emit generic titles
// and a generic Rothko Color Field slide; no body text, transcript or private URL ever enters the plan.

export type PiPPalette = { paper: string; paper2: string; ink: string; accent: string; glow: string };

export type PiPThemeInput = {
  paper?: string; paper2?: string;
  fg?: string; ink?: string;
  accent?: string; accent2?: string;
  underpaintingGlow?: string; glow?: string;
  fieldMode?: string;
} | null | undefined;

export type PiPImageProvenance = {
  attribution?: unknown; creator?: unknown; credit?: unknown;
  rights?: unknown; license?: unknown; source?: unknown;
} | string | null | undefined;

export type PiPEntryInput = {
  id?: unknown; entryId?: unknown; kind?: unknown; segment?: unknown;
  revision?: unknown; generation?: unknown;
  title?: unknown; subtitle?: unknown; show?: unknown;
  privacy?: unknown; published?: unknown;
  document?: unknown; sourceRef?: unknown; sourceUrl?: unknown;
  text?: unknown; caption?: unknown; sentence?: unknown; captions?: unknown;
  artworkUrl?: unknown; artworkAlt?: unknown; artworkCredit?: unknown;
  image_url?: unknown; image_alt?: unknown; image_provenance?: unknown;
  imageUrl?: unknown; imageAlt?: unknown; imageCredit?: unknown;
  seconds?: unknown; duration?: unknown; playing?: unknown;
  attached?: { image_url?: unknown; image_alt?: unknown; image_provenance?: unknown; url?: unknown; alt?: unknown; credit?: unknown } | null;
};

export type PiPPlanInput = {
  entry?: PiPEntryInput | null;
  entryId?: unknown; generation?: unknown; revision?: unknown;
  kind?: unknown; title?: unknown; subtitle?: unknown; show?: unknown;
  privacy?: unknown; published?: unknown; sourceRef?: unknown;
  caption?: unknown; captionText?: unknown; sentence?: unknown;
  artworkUrl?: unknown; artworkAlt?: unknown; artworkCredit?: unknown;
  image_url?: unknown; image_alt?: unknown; image_provenance?: unknown;
  seconds?: unknown; duration?: unknown; playing?: unknown;
  theme?: PiPThemeInput;
};

export type PiPPlan = {
  entryId: string;
  generation: number;
  revision: number;
  title: string;
  subtitle: string;
  kind: string;
  artworkUrl: string;
  artworkAlt: string;
  artworkCredit: string;
  caption: string;
  lines: string[];
  privacy: 'public' | 'private';
  paper: string; paper2: string; ink: string; accent: string; glow: string;
  playing: boolean;
  seconds: number;
  duration: number;
};

export const DEFAULT_PIP_PALETTE: PiPPalette = {
  paper: '#3A070B', paper2: '#560D13', ink: '#F4ECE2', accent: '#27B2AA', glow: '#DFAC54',
};

const PRIVATE_KINDS = new Set(['mail', 'notebook', 'imported', 'document', 'result', 'answer']);
const PRIVATE_SEGMENTS = new Set(['mail', 'notebook', 'imported', 'document', 'result', 'answer']);
const PRIVATE_REF_PREFIXES = ['mail:', 'notebook:', 'imported:', 'file:', 'doc:', 'texture:', 'take:'];
// Public content references only: notebook:, imported:, file:, doc:, mail:, texture:, take: and unknown refs fail closed.
const PUBLIC_REF_PREFIXES = ['pub:', 'url:', 'clip:', 'episode:', 'podcast:', 'youtube:'];
const CONTINUITY_KINDS = new Set(['opening', 'transition']);
const GENERIC_TITLE: Record<string, string> = {
  mail: 'Mail', notebook: 'Notebook', imported: 'Document', document: 'Document', file: 'Document', take: 'Take',
  clip: 'Podcast', episode: 'Podcast', video: 'YouTube', story: 'Story', page: 'Story', opening: 'Autoradio', transition: 'Autoradio',
  answer: 'Answer', result: 'Result', texture: 'Document',
};

const obj = (v: unknown): Record<string, unknown> => (typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Record<string, unknown>) : {});
const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const num = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) ? v : 0);
const count = (v: unknown): number => Math.max(0, Math.trunc(num(v)));

const ZERO_WIDTH = new Set<number>([0x061c, 0x200b, 0x200c, 0x200d, 0x200e, 0x200f, 0x202a, 0x202b, 0x202c, 0x202d, 0x202e, 0x2060, 0x2061, 0x2062, 0x2063, 0x2064, 0x2066, 0x2067, 0x2068, 0x2069, 0xfeff]);

/** Strip controls, bidi and zero-width marks; whitespace collapses to single spaces; bounded characters. */
function cleanText(raw: unknown, max = 120): string {
  const s = str(raw);
  if (s === '') return '';
  let out = '';
  for (const ch of s) {
    const c = ch.codePointAt(0)!;
    if (ZERO_WIDTH.has(c)) continue;
    if (c < 0x20 || (c >= 0x7f && c < 0xa0)) { out += ' '; continue; }
    out += ch;
  }
  out = out.replace(/\s+/g, ' ').trim();
  if (out === '') return '';
  const chars = Array.from(out);
  if (chars.length <= max) return out;
  const cut = chars.slice(0, max).join('');
  const sp = cut.lastIndexOf(' ');
  return (sp >= Math.floor(max / 2) ? cut.slice(0, sp) : cut).trim();
}

/** A title or line that is an address, route or raw record id is never shown as a visual title. */
function looksLikeAddressOrId(s: string): boolean {
  if (s === '') return true;
  if (/^(?:https?:|mailto:|javascript:|file:|data:|ftp:|pub:|rs:|clip:|episode:|take:|doc:|url:|mail:|notebook:|imported:|\/)/i.test(s)) return true;
  if (/^[a-z]{1,2}-[0-9a-f]{8,}/i.test(s)) return true;
  if (/^[0-9a-f-]{24,}$/i.test(s)) return true;
  return false;
}

function genericTitle(kind: string): string {
  return GENERIC_TITLE[kind] ?? 'Autoradio';
}

/** True for the segments whose words/artwork must never reach PiP: mail, notebook, imported/document, result/answer, an unpublished take, an explicit private flag, or any non-public source reference (fail closed). */
export function isPrivateSegment(kind: unknown, o: { segment?: unknown; published?: unknown; privacy?: unknown; sourceRef?: unknown } = {}): boolean {
  const k = str(kind).trim().toLowerCase();
  const seg = str(o.segment).trim().toLowerCase();
  const ref = str(o.sourceRef).trim().toLowerCase();
  if (o.privacy === 'private') return true;
  if (PRIVATE_KINDS.has(k) || PRIVATE_SEGMENTS.has(seg)) return true;
  if (k === 'take' || seg === 'take') return o.published !== true;
  if (CONTINUITY_KINDS.has(k) || CONTINUITY_KINDS.has(seg)) {
    return PRIVATE_REF_PREFIXES.some((p) => ref.startsWith(p));
  }
  if (ref === '') return true;
  if (PRIVATE_REF_PREFIXES.some((p) => ref.startsWith(p))) return true;
  return !PUBLIC_REF_PREFIXES.some((p) => ref.startsWith(p));
}

function privateGenericKind(kind: string, segment: string, sourceRef: string): string {
  const k = kind.toLowerCase(), seg = segment.toLowerCase(), ref = sourceRef.trim().toLowerCase();
  if (PRIVATE_KINDS.has(k) || PRIVATE_SEGMENTS.has(k)) return k;
  if (PRIVATE_KINDS.has(seg) || PRIVATE_SEGMENTS.has(seg)) return seg;
  if (k === 'take' || seg === 'take') return 'take';
  if (k === 'episode' || k === 'clip') return k;
  if (seg === 'episode' || seg === 'clip') return seg;
  if (ref.startsWith('notebook:')) return 'notebook';
  if (ref.startsWith('mail:')) return 'mail';
  if (ref.startsWith('imported:')) return 'imported';
  if (ref.startsWith('doc:')) return 'document';
  if (ref.startsWith('file:')) return 'file';
  if (ref.startsWith('texture:')) return 'texture';
  return k || seg || 'story';
}

// ---- artwork URL safety: https only, public hosts only (no credentials, no private/loopback/link-local addresses)

function ipv4Bytes(host: string): number[] | null {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(host);
  if (!m) return null;
  const octets = [m[1], m[2], m[3], m[4]].map((x) => (x.length > 1 && x.startsWith('0') ? NaN : +x));
  if (octets.some((n) => !Number.isInteger(n) || n < 0 || n > 255)) return null;
  return octets;
}

function ipv4Blocked(octets: number[]): boolean {
  if (octets.length !== 4) return true;
  const [a, b, c] = octets;
  return a === 0 || a === 10 || a === 127
    || (a === 100 && b >= 64 && b <= 127)
    || (a === 169 && b === 254)
    || (a === 172 && b >= 16 && b <= 31)
    || (a === 192 && b === 168)
    || (a === 192 && b === 0)
    || (a === 198 && (b === 18 || b === 19))
    || (a === 198 && b === 51 && c === 100)
    || (a === 203 && b === 0 && c === 113)
    || a >= 224;
}

function ipv4Private(host: string): boolean {
  const v4 = ipv4Bytes(host);
  if (v4) return ipv4Blocked(v4);
  // Legacy/non-dotted IPv4 literals (single integer, hex, octal, shorthand) fail closed.
  return /^(?:0x[0-9a-f]+|[0-9]+)(?:\.(?:0x[0-9a-f]+|[0-9]+))*$/i.test(host);
}

function ipv6Bytes(raw: string): number[] | null {
  let h = raw.startsWith('[') && raw.endsWith(']') ? raw.slice(1, -1) : raw;
  h = h.toLowerCase();
  if (h === '' || !h.includes(':') || h.includes('%')) return null;
  const halves = h.split('::');
  if (halves.length > 2) return null;
  const parseSide = (side: string): number[] | null => {
    if (side === '') return [];
    const parts = side.split(':');
    const out: number[] = [];
    for (let i = 0; i < parts.length; i++) {
      const part = parts[i];
      if (part === '') return null;
      if (i === parts.length - 1 && part.includes('.')) {
        const v4 = ipv4Bytes(part);
        if (!v4) return null;
        out.push((v4[0] << 8) | v4[1], (v4[2] << 8) | v4[3]);
        continue;
      }
      if (!/^[0-9a-f]{1,4}$/i.test(part)) return null;
      out.push(parseInt(part, 16));
    }
    return out;
  };
  if (halves.length === 1) {
    const words = parseSide(halves[0]);
    if (!words || words.length !== 8) return null;
    return words.flatMap((w) => [(w >> 8) & 0xff, w & 0xff]);
  }
  const left = parseSide(halves[0]);
  const right = parseSide(halves[1]);
  if (!left || !right) return null;
  const missing = 8 - left.length - right.length;
  if (missing < 1) return null;
  const words = [...left, ...new Array<number>(missing).fill(0), ...right];
  return words.flatMap((w) => [(w >> 8) & 0xff, w & 0xff]);
}

function ipv6Blocked(b: number[]): boolean {
  if (b.length !== 16) return true;
  const allZero = (from: number, to: number) => b.slice(from, to).every((x) => x === 0);
  if (allZero(0, 12)) return true;                                    // ::/96: unspecified, loopback, IPv4-compatible
  if (allZero(0, 10) && b[10] === 0xff && b[11] === 0xff) return true; // ::ffff:0:0/96 IPv4-mapped
  if (b[0] === 0x00 && b[1] === 0x64 && b[2] === 0xff && b[3] === 0x9b) {
    if (allZero(4, 12)) return true;                                   // 64:ff9b::/96 NAT64
    if (b[4] === 0x00 && b[5] === 0x01) return true;                   // 64:ff9b:1::/48 local-use NAT64
  }
  if (b[0] === 0x20 && b[1] === 0x02) return true;                     // 2002::/16 6to4
  if (b[0] === 0x20 && b[1] === 0x01 && b[2] === 0x00 && b[3] === 0x00) return true; // 2001:0000::/32 Teredo
  if (b[0] === 0x20 && b[1] === 0x01 && b[2] === 0x0d && b[3] === 0xb8) return true; // 2001:db8::/32 documentation
  if (b[0] === 0x01 && b[1] === 0x00 && allZero(2, 8)) return true;    // 100::/64 discard
  if (b[0] === 0xfe && (b[1] & 0xc0) === 0x80) return true;            // fe80::/10 link-local
  if (b[0] === 0xfe && (b[1] & 0xc0) === 0xc0) return true;            // fec0::/10 site-local
  if ((b[0] & 0xfe) === 0xfc) return true;                             // fc00::/7 ULA
  if (b[0] === 0xff) return true;                                      // ff00::/8 multicast
  return false;
}

function ipv6Private(host: string): boolean {
  const h = host.startsWith('[') && host.endsWith(']') ? host.slice(1, -1) : host;
  if (!h.includes(':')) return false;
  const bytes = ipv6Bytes(host);
  return bytes ? ipv6Blocked(bytes) : true;
}

/** The artwork address when it is a usable public https URL, else "". Refuses javascript:, file:, data:, http:, private IPs, localhost and credentials. */
export function safeArtworkURL(raw: unknown): string {
  if (typeof raw !== 'string') return '';
  const t = raw.trim();
  if (t === '' || t.length > 2048) return '';
  if (!/^https:\/\//i.test(t)) return '';
  if (/^\s*https:\/\/[/?#]/i.test(t) || /[\s\\]/.test(t)) return '';
  for (let i = 0; i < t.length; i++) { const c = t.charCodeAt(i); if (c < 0x20 || c === 0x7f) return ''; }
  let u: URL;
  try { u = new URL(t); } catch { return ''; }
  if (u.protocol !== 'https:') return '';
  if (u.username !== '' || u.password !== '') return '';
  const rawHost = u.hostname.toLowerCase();
  if (rawHost === '') return '';
  const host = rawHost.replace(/\.+$/, '');
  if (host === '' || host === 'localhost' || host.endsWith('.localhost') || host.endsWith('.local') || host.endsWith('.internal')
    || host.endsWith('.lan') || host.endsWith('.home') || host.endsWith('.arpa') || host === 'ip6-localhost') return '';
  const bareHost = rawHost.startsWith('[') && rawHost.endsWith(']') ? rawHost.slice(1, -1) : rawHost;
  if (bareHost.includes(':')) {
    if (ipv6Private(rawHost)) return '';
  } else {
    if (ipv4Private(host)) return '';
    const labels = host.split('.');
    const last = labels[labels.length - 1] ?? '';
    if (/^(?:\d+|0x[0-9a-f]+)$/i.test(last)) {
      const v4 = ipv4Bytes(host);
      if (!v4 || ipv4Blocked(v4)) return '';
    }
  }
  if (u.pathname.length === 0) return '';
  return u.toString();
}

// ---- theme palette

function hex(raw: unknown): string {
  const s = str(raw).trim();
  const m = /^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/.exec(s);
  if (!m) return '';
  const h = m[1];
  return '#' + (h.length === 3 ? h.split('').map((c) => c + c).join('') : h).toUpperCase();
}

function luminance(hexColor: string): number {
  const c = hexColor.slice(1);
  const ch = (i: number) => {
    const v = parseInt(c.slice(i, i + 2), 16) / 255;
    return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * ch(0) + 0.7152 * ch(2) + 0.0722 * ch(4);
}
function contrast(a: string, b: string): number {
  const la = luminance(a), lb = luminance(b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

/** Resolve the active Color Field theme's palette; invalid hex falls back role by role, and unreadable ink/paper pairs fall back to Rothko Triad. */
export function paletteOf(theme?: PiPThemeInput): PiPPalette {
  const t = obj(theme);
  const d = DEFAULT_PIP_PALETTE;
  let paper = hex(t.paper) || d.paper;
  let paper2 = hex(t.paper2) || d.paper2;
  let ink = hex(t.ink) || hex(t.fg) || d.ink;
  const accent = hex(t.accent) || d.accent;
  const glow = hex(t.glow) || hex(t.underpaintingGlow) || hex(t.accent2) || d.glow;
  if (contrast(ink, paper) < 4.5 || contrast(ink, paper2) < 4.5) { paper = d.paper; paper2 = d.paper2; ink = d.ink; }
  return { paper, paper2, ink, accent, glow };
}

// ---- captions

function cleanCaption(s: string): string {
  let out = '';
  for (const ch of s) {
    const c = ch.codePointAt(0)!;
    if (ZERO_WIDTH.has(c)) continue;
    if (c === 10 || c === 13) { out += '\n'; continue; }
    if (c < 0x20 || (c >= 0x7f && c < 0xa0)) { out += ' '; continue; }
    out += ch;
  }
  return out.replace(/[ \t\f\v]+/g, ' ').split('\n').map((l) => l.trim()).filter((l, i, a) => l !== '' || i < a.length - 1).join('\n');
}

function truncLine(s: string, max: number): string {
  const chars = Array.from(s);
  if (chars.length <= max) return s;
  const budget = Math.max(1, max - 1);
  const cut = chars.slice(0, budget).join('');
  const sp = cut.lastIndexOf(' ');
  return (sp >= Math.floor(budget / 2) ? cut.slice(0, sp) : cut).trimEnd() + '…';
}

function wrapLine(s: string, max: number, lines: string[]): void {
  let rest = Array.from(s);
  while (rest.length > 0 && lines.length < 2) {
    if (rest.length <= max) { lines.push(rest.join('').trimEnd()); return; }
    let cut = rest.slice(0, max).join('');
    const sp = cut.lastIndexOf(' ');
    if (sp >= Math.floor(max / 2)) cut = cut.slice(0, sp);
    lines.push(cut.trimEnd());
    rest = Array.from(rest.slice(Array.from(cut).length).join('').trimStart());
  }
}

/** At most two concise lines, each bounded; controls removed; overflow ends with an ellipsis. */
export function clampCaption(input: unknown, maxLines = 2, maxChars = 64): string[] {
  const raw = Array.isArray(input) ? input.filter((x): x is string => typeof x === 'string').join('\n') : str(input);
  if (raw.trim() === '' || maxLines <= 0) return [];
  const cleaned = cleanCaption(raw);
  const parts = cleaned.split('\n').map((l) => l.trim()).filter((l) => l !== '');
  if (parts.length === 0) return [];
  if (parts.length > 1) {
    return parts.slice(0, maxLines).map((l) => truncLine(l, maxChars));
  }
  const lines: string[] = [];
  wrapLine(parts[0], maxChars, lines);
  if (lines.length === 0) return [];
  const consumed = lines.join(' ');
  if (lines.length < maxLines && consumed.length < parts[0].length) {
    // a second line remains
    const restRaw = parts[0].slice(consumed.length).trim();
    if (restRaw !== '') lines.push(truncLine(restRaw, maxChars));
  }
  return lines.slice(0, maxLines).map((l) => truncLine(l, maxChars));
}

function provenanceCredit(p: unknown): string {
  if (typeof p === 'string') return cleanText(p, 80);
  const o = obj(p);
  for (const k of ['attribution', 'credit', 'creator']) {
    const v = cleanText(o[k], 80);
    if (v !== '' && !looksLikeAddressOrId(v)) return v;
  }
  return '';
}

/** Resolve the currently playing deck item to the immutable visual plan. Pure; never throws. */
export function resolvePiPPlan(input: PiPPlanInput): PiPPlan {
  const i = obj(input) as PiPPlanInput;
  const e = obj(i.entry) as PiPEntryInput;
  const attached = obj(e.attached);
  const kind = (str(e.kind) || str(i.kind)).trim().toLowerCase();
  const segment = str(e.segment).trim().toLowerCase();
  const publishedRaw = e.published !== undefined ? e.published : i.published;
  const published = publishedRaw === true;
  const privacyRaw = e.privacy !== undefined ? e.privacy : i.privacy;
  const sourceRef = str(e.sourceRef !== undefined ? e.sourceRef : i.sourceRef);
  const privacy: 'public' | 'private' = isPrivateSegment(kind, { segment, published, privacy: privacyRaw, sourceRef }) ? 'private' : 'public';
  const pal = paletteOf(i.theme ?? (e as { theme?: PiPThemeInput }).theme);
  const entryId = str(i.entryId) || str(e.entryId) || str(e.id);
  const generation = count(i.generation !== undefined ? i.generation : e.generation);
  const revision = count(i.revision !== undefined ? i.revision : e.revision);
  const seconds = Math.max(0, num(i.seconds !== undefined ? i.seconds : e.seconds));
  const duration = Math.max(0, num(i.duration !== undefined ? i.duration : e.duration));
  const playing = i.playing === true || e.playing === true;

  if (privacy === 'private') {
    const privKind = privateGenericKind(kind, segment, sourceRef);
    const title = genericTitle(privKind);
    return {
      entryId, generation, revision, title, subtitle: '', kind: privKind || 'private',
      artworkUrl: '', artworkAlt: '', artworkCredit: '', caption: '', lines: [], privacy,
      ...pal, playing, seconds, duration,
    };
  }

  let title = cleanText(i.title !== undefined ? i.title : e.title, 120);
  if (title === '' || looksLikeAddressOrId(title)) title = genericTitle(kind);
  let subtitle = cleanText(i.subtitle !== undefined ? i.subtitle : (e.subtitle !== undefined ? e.subtitle : (e.show !== undefined ? e.show : i.show)), 100);
  if (looksLikeAddressOrId(subtitle)) subtitle = '';

  const directCredit = cleanText(i.artworkCredit !== undefined ? i.artworkCredit : e.artworkCredit, 80);
  const provCredit = provenanceCredit(e.image_provenance !== undefined ? e.image_provenance : i.image_provenance);
  const attachmentCredit = cleanText(attached.credit, 80);
  const candidates: { url: unknown; alt: unknown }[] = [
    { url: i.artworkUrl, alt: i.artworkAlt !== undefined ? i.artworkAlt : e.artworkAlt },
    { url: e.artworkUrl, alt: e.artworkAlt },
    { url: e.image_url, alt: e.image_alt },
    { url: e.imageUrl, alt: e.imageAlt },
    { url: attached.url, alt: attached.alt },
    { url: attached.image_url, alt: attached.image_alt },
    { url: i.image_url, alt: i.image_alt },
  ];
  let artworkUrl = '', artworkAlt = '';
  for (const c of candidates) {
    const u = safeArtworkURL(c.url);
    if (u !== '') { artworkUrl = u; artworkAlt = cleanText(c.alt, 140); break; }
  }
  let artworkCredit = '';
  if (artworkUrl !== '') {
    for (const c of [directCredit, cleanText(e.imageCredit, 80), provCredit, attachmentCredit]) {
      if (c !== '' && !looksLikeAddressOrId(c)) { artworkCredit = c; break; }
    }
  }
  const captionInput = i.captionText !== undefined ? i.captionText : (i.caption !== undefined ? i.caption : (e.caption !== undefined ? e.caption : (i.sentence !== undefined ? i.sentence : (e.sentence !== undefined ? e.sentence : (e.captions !== undefined ? e.captions : e.text)))));
  // `text` is only a last captions fallback for public items; it is clamped to two lines and never sent for private items.
  const lines = clampCaption(captionInput, 2, 64);
  return {
    entryId, generation, revision, title, subtitle, kind,
    artworkUrl, artworkAlt, artworkCredit,
    caption: lines.join('\n'), lines, privacy,
    ...pal, playing, seconds, duration,
  };
}
