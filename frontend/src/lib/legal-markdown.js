const TOKEN_RE = /\[([^\]]+)\]\(((?:[^()\s]|\([^()\s]*\))+)\)|(https?:\/\/[^\s<>()]+)/g;
const TRAILING_PUNCT_RE = /[.,;:!?]+$/;

function isSafeHttpUrl(url) {
  return /^https?:\/\//i.test(url);
}

function cleanBareUrl(raw) {
  let url = raw;
  let trailing = '';
  const match = url.match(TRAILING_PUNCT_RE);
  if (match) {
    trailing = match[0];
    url = url.slice(0, -trailing.length);
  }
  return { url, trailing };
}

/**
 * Parse inline markdown links `[label](https://...)` and bare http(s) URLs into
 * safe text/link segments (strips `**` bold markers; never emits unsafe schemes).
 * @param {string} value
 * @returns {Array<{ kind: 'text', text: string } | { kind: 'link', label: string, href: string }>}
 */
export function parseInlineSegments(value) {
  const cleaned = value.replace(/\*\*/g, '');
  const segments = [];
  let cursor = 0;

  function pushText(text) {
    if (!text) return;
    const prev = segments[segments.length - 1];
    if (prev && prev.kind === 'text') {
      prev.text += text;
    } else {
      segments.push({ kind: 'text', text });
    }
  }

  for (const match of cleaned.matchAll(TOKEN_RE)) {
    const start = match.index ?? 0;
    if (start > cursor) {
      pushText(cleaned.slice(cursor, start));
    }

    if (match[1] !== undefined && match[2] !== undefined) {
      const label = match[1];
      const href = match[2];
      if (isSafeHttpUrl(href)) {
        segments.push({ kind: 'link', label, href });
      } else {
        pushText(label);
      }
    } else if (match[3] !== undefined) {
      const { url, trailing } = cleanBareUrl(match[3]);
      if (isSafeHttpUrl(url)) {
        segments.push({ kind: 'link', label: url, href: url });
        if (trailing) pushText(trailing);
      } else {
        pushText(match[3]);
      }
    }

    cursor = start + match[0].length;
  }

  if (cursor < cleaned.length) {
    pushText(cleaned.slice(cursor));
  }

  return segments;
}

/**
 * Parse legal markdown documents into typed blocks with inline link segments.
 * @param {string} markdown
 * @returns {Array<{ type: 'h1' | 'h2' | 'h3' | 'p' | 'li', text: string, segments: Array<{ kind: 'text', text: string } | { kind: 'link', label: string, href: string }> }>}
 */
export function parseLegalMarkdown(markdown) {
  const rawBlocks = [];
  let paragraph = [];

  function flushParagraph() {
    if (paragraph.length === 0) return;
    rawBlocks.push({ type: 'p', raw: paragraph.join(' ') });
    paragraph = [];
  }

  for (const rawLine of markdown.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line) {
      flushParagraph();
      continue;
    }
    if (line.startsWith('**')) {
      flushParagraph();
      rawBlocks.push({ type: 'p', raw: line });
      continue;
    }
    if (line.startsWith('# ')) {
      flushParagraph();
      rawBlocks.push({ type: 'h1', raw: line.slice(2).trim() });
      continue;
    }
    if (line.startsWith('## ')) {
      flushParagraph();
      rawBlocks.push({ type: 'h2', raw: line.slice(3).trim() });
      continue;
    }
    if (line.startsWith('### ')) {
      flushParagraph();
      rawBlocks.push({ type: 'h3', raw: line.slice(4).trim() });
      continue;
    }
    if (line.startsWith('- ')) {
      flushParagraph();
      rawBlocks.push({ type: 'li', raw: line.slice(2).trim() });
      continue;
    }
    const lastBlock = rawBlocks[rawBlocks.length - 1];
    if (lastBlock?.type === 'li' && paragraph.length === 0) {
      lastBlock.raw = `${lastBlock.raw} ${line}`;
      continue;
    }
    paragraph.push(line);
  }
  flushParagraph();

  return rawBlocks.map(({ type, raw }) => {
    const segments = parseInlineSegments(raw);
    const text = segments.map((s) => (s.kind === 'link' ? s.label : s.text)).join('');
    return { type, text, segments };
  });
}
