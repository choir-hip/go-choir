// Radio copy: remove citation markers from text that is shown on air or handed to the voice, and repair the spacing they leave.
//
// Choir's published story text carries citation marks from the paper's projection (internal/texturedoc/projection.go):
// numbered markers like "[1]" or "[1] [2]", and expanded refs like "[source 3: Title]". Markdown lineage also admits
// "[^label]", "[text](source:...)" and reader citation links "[1](cite:anchor)"; a captured page can carry "<sup>[1]</sup>".
// The reader keeps its own citations as runs/metadata, so this function is for plain radio copy only.
//
// It removes markers (only numeric citation syntax, a footnote, a citation link or an expanded source ref), then cleans
// horizontal spacing and a space left before closing punctuation — including text that had its marks removed elsewhere
// ("2027 ." -> "2027."). Newlines and paragraphs are kept as they are, and ordinary bracketed prose stays:
// "[sic]", "[Editor's note]", "[Reuters]", "[...]", "[a]", "[2026]", "[for 2]". Four-digit bracket numbers and decimals are
// not citation markers (Choir's citation syntax is up to three digits), and "[1](https://...)" is an ordinary Markdown link.
// Horizontal white space is collapsed to single spaces before the marker regexes run, so every regex sees at most one
// space between tokens and runs in linear time even on long whitespace runs.
const H = ' ?';                                               // at most one horizontal space (already collapsed)
const NUM = '\\d{1,3}';                                       // citations are numbered in reading order, up to three digits
const LIST = `${NUM}(?:${H}[,;–—-]${H}${NUM})*`;             // "[1]", "[1, 2]", "[1-3]", "[1, 2-4]"

const RE_CITATION_LINK = new RegExp(`(?<!\\\\)${H}\\[[^\\]\\n]{1,160}\\]\\(${H}(?:cite|source):[^)\\s]{1,160}${H}\\)`, 'gi');
const RE_SOURCE_BRACKET = new RegExp(`(?<!\\\\)${H}\\[${H}source(?:${H}${NUM}(?:${H}:${H}[^\\]\\n]*)?|${H}:${H}[^\\]\\n]*)\\]`, 'gi');
const RE_NUMERIC = new RegExp(`(?<!\\\\)${H}\\[${H}${LIST}${H}\\](?!\\()`, 'g');
const RE_FOOTNOTE = new RegExp(`(?<!\\\\)${H}\\[\\^[A-Za-z0-9_-]{1,40}\\](?!\\()`, 'g');
const RE_SUP = new RegExp(`${H}<\\s*sup\\b[^>]{0,160}>((?:[^<]|<(?!\\/?\\s*sup\\b)){0,200})<\\s*\\/\\s*sup\\s*>`, 'gi');
const RE_SUP_MARK = new RegExp(`^\\[?${H}${LIST}${H}\\]?$`);

// Closing punctuation that never starts a word/contraction (intentionally excludes U+2019 '’', which starts '’90s', '’n’').
export const SPACE_BEFORE_CLOSING_PUNCT = / +([.,;:!?)\]”»])/g;

/** The words of radio copy without citation markers, its spacing normalised. Pure, linear-time, and idempotent. */
export function stripCitations(text: string): string {
  if (text === '') return text;
  let out = text.replace(/[^\S\r\n]+/g, ' ');                 // linear collapse first so marker regexes never backtrack on whitespace
  out = out.replace(RE_SUP, (whole, inner: string) => (RE_SUP_MARK.test(inner.replace(/<[^>]*>/g, '').trim()) ? ' ' : whole));
  out = out
    .replace(RE_CITATION_LINK, ' ')
    .replace(RE_SOURCE_BRACKET, ' ')
    .replace(RE_NUMERIC, ' ')
    .replace(RE_FOOTNOTE, ' ');
  return out
    .replace(/ +/g, ' ')                                      // collapse spaces left by removed markers
    .replace(SPACE_BEFORE_CLOSING_PUNCT, '$1')                // a mark removed here or elsewhere can leave "word ."
    .replace(/^ +| +$/gm, '')                                 // no dangling space at a line edge
    .replace(/(?:\r?\n){3,}/g, (m) => (m.includes('\r') ? '\r\n\r\n' : '\n\n')); // collapse empty paragraphs left by bare-mark lines
}
