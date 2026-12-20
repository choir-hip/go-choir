import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { parseInlineSegments, parseLegalMarkdown } from '../src/lib/legal-markdown.js';

const here = dirname(fileURLToPath(import.meta.url));
const legalDir = resolve(here, '../public/legal');

function allLinks(markdown) {
  return parseLegalMarkdown(markdown)
    .flatMap((block) => block.segments)
    .filter((seg) => seg.kind === 'link')
    .map((seg) => seg.href);
}

test('parseInlineSegments renders bare and markdown http(s) links and rejects unsafe schemes', () => {
  const segs = parseInlineSegments(
    'See [YouTube Terms](https://www.youtube.com/t/terms) and (https://policies.google.com/privacy). Ignore [bad](javascript:alert(1)).'
  );
  const links = segs.filter((s) => s.kind === 'link');
  assert.deepEqual(links, [
    { kind: 'link', label: 'YouTube Terms', href: 'https://www.youtube.com/t/terms' },
    { kind: 'link', label: 'https://policies.google.com/privacy', href: 'https://policies.google.com/privacy' },
  ]);
  const text = segs.map((s) => (s.kind === 'link' ? s.label : s.text)).join('');
  assert.equal(text, 'See YouTube Terms and (https://policies.google.com/privacy). Ignore bad.');
});

test('privacy-policy.md emits clickable links for YouTube ToS, Google Privacy Policy, and permissions', () => {
  const md = readFileSync(resolve(legalDir, 'privacy-policy.md'), 'utf8');
  const hrefs = new Set(allLinks(md));
  assert.ok(hrefs.has('https://www.youtube.com/t/terms'), 'missing clickable YouTube ToS link');
  assert.ok(hrefs.has('https://policies.google.com/privacy'), 'missing clickable Google Privacy Policy link');
  assert.ok(hrefs.has('https://myaccount.google.com/permissions'), 'missing clickable Google permissions link');
});

test('terms-of-service.md binds YouTube users to YouTube ToS and emits clickable required links', () => {
  const md = readFileSync(resolve(legalDir, 'terms-of-service.md'), 'utf8');
  const joined = parseLegalMarkdown(md)
    .map((block) => block.text)
    .join('\n');
  assert.match(joined, /YouTube API Services/i);
  assert.match(joined, /agree to be bound by the YouTube Terms of Service/i);
  const hrefs = new Set(allLinks(md));
  assert.ok(hrefs.has('https://www.youtube.com/t/terms'), 'missing clickable YouTube ToS link in Terms');
  assert.ok(hrefs.has('https://policies.google.com/privacy'), 'missing clickable Google Privacy Policy link in Terms');
  assert.ok(hrefs.has('https://myaccount.google.com/permissions'), 'missing clickable Google permissions link in Terms');
});
