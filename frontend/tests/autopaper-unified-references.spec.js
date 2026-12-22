/**
 * "Sources & related stories" on a published story (texture-references.ts): the story's citations and its related stories in ONE list, collapsed to the first six
 * rows, with the rest behind a button. Failure list, written first (no browser: the module is loaded through Vite's SSR loader):
 *   W1 A story that is both cited and related is one row; a page cited twice is one row (route, publication id or URL).
 *   W2 The collapsed list holds both cited and related rows (at most six) and the button expands to every row and back.
 *   W3 A row never shows a bare host as its headline AND its label: an empty or host-only title takes its headline from the excerpt, a quote or the URL slug.
 *   W4 A cited Autopaper story is an in-app anchor (data-related-link, /pub/texture/<slug>); an external source is an anchor with rel="noopener noreferrer"; markup in
 *      a title or excerpt is escaped and a javascript: URL never becomes a link.
 *   W5 An older bundle (no `references`) falls back to the published sources plus the related stories; nothing at all renders nothing.
 *
 *   cd frontend && npx playwright test tests/autopaper-unified-references.spec.js
 */
import { expect, test } from '@playwright/test';

import { closeSources, loadSource } from './helpers/source-modules.js';

let M;
test.beforeAll(async () => { M = await loadSource('/src/packages/texture/texture-references.ts'); });
test.afterAll(closeSources);

const ext = (n, o = {}) => ({ id: `e${n}`, kind: 'cited', target_kind: 'external', title: `Source ${n} headline`, excerpt: `Excerpt ${n}.`, url: `https://example${n}.com/a`, host: `example${n}.com`, route: '', publication_id: '', citation_numbers: [n], reason: '', ...o });
const rel = (n, o = {}) => ({ id: `r${n}`, kind: 'related', target_kind: 'story', title: `Related ${n}`, excerpt: `Dek ${n}.`, url: '', host: '', route: `/pub/texture/rel-${n}`, publication_id: `p-rel-${n}`, citation_numbers: [], reason: 'same_subject', ...o });
const link = (n, o = {}) => ({ publication_id: `p-rel-${n}`, title: `Related ${n}`, dek: `Dek ${n}.`, route: { bare: `/pub/texture/rel-${n}` }, reason: 'capture', ...o });
const related = (...links) => ({ route: '/pub/texture/a', revision: 1, links });
const rows = (bundle, published = null, rel = null) => M.orderReferences(M.unifyReferences(bundle, published, rel));

test.describe('rows', () => {
  test('W1 a cited story that /related returns is one "both" row; a page cited twice is one row', () => {
    const cited = ext(1, { target_kind: 'story', url: '', host: '', title: 'Council votes', route: '/pub/texture/rel-1', publication_id: 'p-rel-1', citation_numbers: [1, 4] });
    const out = M.unifyReferences({ references: [cited, ext(2)] }, null, related(link(1), link(9)));
    expect(out).toHaveLength(3);
    const both = out.find((r) => r.route === '/pub/texture/rel-1');
    expect(both.kind).toBe('both');
    expect(both.numbers).toEqual([1, 4]);
    expect(out.filter((r) => r.kind === 'related')).toHaveLength(1);
    expect(M.unifyReferences({ references: [ext(3, { url: 'https://www.Example3.com/a/#x' }), ext(3, { id: 'dup', url: 'http://example3.com/a' })] }, null, null)).toHaveLength(1);
    expect(M.unifyReferences({ references: [rel(1, { kind: 'cited', publication_id: 'same', route: '/pub/texture/old' }), rel(1, { publication_id: 'same', route: '/pub/texture/new' })] }, null, null)).toHaveLength(1);
  });

  test("W1b Slice A's real kind \"cited\" is a cited row with or without citation_numbers; a legacy \"citation\" reads the same; related stays related", () => {
    const noNums = { id: 'c-none', kind: 'cited', target_kind: 'external', title: 'Cited with no numbers', excerpt: 'It is cited.', url: 'https://example9.com/a', host: 'example9.com', route: '', publication_id: '' };
    const out = M.unifyReferences({ references: [noNums, { ...noNums, id: 'c-legacy', kind: 'citation', url: 'https://example8.com/a' }, rel(1)] }, null, null);
    expect(out.map((r) => r.kind)).toEqual(['citation', 'citation', 'related']);
    expect(M.renderReferencesHTML(out, false)).toContain('data-reference-kind="citation"');
  });

  test('W2 collapsed: six rows holding both kinds; the button expands to all and back', () => {
    const refs = rows({ references: [...Array.from({ length: 20 }, (_, i) => ext(i + 1)), ...Array.from({ length: 20 }, (_, i) => rel(i + 1))] });
    expect(refs).toHaveLength(40);
    const collapsed = M.renderReferencesHTML(refs, false);
    expect(collapsed.match(/class="reference-item"/g)).toHaveLength(6);
    expect(collapsed).toContain('data-reference-kind="citation"');
    expect(collapsed).toContain('data-reference-kind="related"');
    expect(collapsed).toContain('Show all 40 sources &amp; related stories');
    expect(collapsed).toContain('aria-expanded="false"');
    const open = M.renderReferencesHTML(refs, true);
    expect(open.match(/class="reference-item"/g)).toHaveLength(40);
    expect(open).toContain('Show fewer');
    expect(M.renderReferencesHTML(refs.slice(0, 6), false)).not.toContain('data-references-toggle');
    expect(M.orderReferences(refs).map((r) => r.key)).toEqual(refs.map((r) => r.key));
    expect(M.referencesToggleTarget({ target: { closest: (s) => (s === '[data-references-toggle]' ? {} : null) } })).toBe(true);
    expect(M.referencesToggleTarget({ target: { closest: () => null } })).toBe(false);
  });

  test('W3 a bare host never stands as the headline', () => {
    const [r] = M.unifyReferences({ references: [ext(1, { title: 'tg.anyfeed.cc', host: 'tg.anyfeed.cc', url: 'https://tg.anyfeed.cc/x/1', excerpt: 'Ceasefire talks resumed in Doha on Tuesday. Mediators said progress was slow.' })] }, null, null);
    expect(r.title).toBe('Ceasefire talks resumed in Doha on Tuesday.');
    expect(r.excerpt).toBe('Mediators said progress was slow.');
    const html = M.renderReferencesHTML([r], false);
    expect(html.match(/tg\.anyfeed\.cc/g)).toHaveLength(2); // the href and "Source · tg.anyfeed.cc": never a headline
    expect(M.headlineAndExcerpt('', 'a.com', '', ['The mayor said it.'], '').title).toBe('The mayor said it.');
    expect(M.headlineAndExcerpt('', 'a.com', '', [], 'https://a.com/news/2026/harbor-barrier-approved.html').title).toBe('Harbor barrier approved');
    const [h] = M.unifyReferences({ references: [ext(1, { title: 'a.com', host: 'a.com', url: 'https://a.com/', excerpt: '' })] }, null, null);
    expect(M.referenceLabel(h)).toBe('1 · Source');
    expect(M.headlineAndExcerpt('', 'a.com', 'word '.repeat(60).trim(), [], '').title.length).toBeLessThanOrEqual(91);
    expect(M.cleanExcerpt(`A.\n\n  ${'long '.repeat(100)}`).length).toBeLessThanOrEqual(241);
  });

  test('W4 links: stories in the app, sources safely, markup escaped', () => {
    const html = M.renderReferencesHTML(M.unifyReferences({ references: [
      ext(1, { target_kind: 'story', url: '', host: '', route: '/pub/texture/cited', title: 'Cited <b>story</b>', citation_numbers: [3] }),
      ext(2, { title: '<img src=x onerror=alert(1)>', excerpt: '<script>alert(2)</script>' }),
      ext(3, { url: 'javascript:alert(1)', host: '' }),
      rel(1),
    ] }, null, null), false);
    expect(html).toContain('href="/pub/texture/cited"');
    expect(html).toContain('data-related-route="/pub/texture/cited"');
    expect(html).toContain('3 · Cited story');
    expect(html).toContain('Related story');
    expect(html).toContain('rel="noopener noreferrer" target="_blank"');
    expect(html).toContain('href="https://example2.com/a"');
    expect(html).not.toContain('<img');
    expect(html).not.toContain('<script');
    expect(html).not.toContain('<b>');
    expect(html).not.toContain('javascript:');
  });

  test('W5 an older bundle: published sources plus related; nothing renders nothing', () => {
    const published = { sources: [1, 2, 3, 4, 5, 6, 7].map((n) => ({ number: n, title: `Src ${n}`, url: `https://h${n}.com/`, host: `h${n}.com`, citations: [{ quote: `Quote ${n}.` }] })) };
    const refs = rows({}, published, related(link(1), link(2), link(3)));
    expect(refs).toHaveLength(10);
    expect(refs[0].excerpt).toBe('Quote 1.');
    const top = refs.slice(0, 6);
    expect(top.some((r) => r.kind === 'related')).toBe(true);
    expect(top.some((r) => r.kind === 'citation')).toBe(true);
    expect(M.renderReferencesHTML([], false)).toBe('');
    expect(M.unifyReferences(null, null, null)).toEqual([]);
    const choir = rows({}, { sources: [{ number: 1, title: '', url: 'https://choir.news/pub/texture/rel-1/v2', host: 'choir.news', citations: [{ quote: 'Harbor vote passed.' }] }] }, related(link(1)));
    expect(choir).toHaveLength(1);
    expect(choir[0].kind).toBe('both');
    expect(choir[0].route).toBe('/pub/texture/rel-1');
  });
});

test.describe('pictures', () => {
  const picture = (o = {}) => ({ image_url: '/api/platform/images/img-a/web', caption: 'Ada <Lovelace>', label: 'File photo', creator: 'Jane', license: 'CC BY 4.0', source_url: 'https://commons.wikimedia.org/wiki/File:A.jpg', ...o });
  test('the bundle\'s pictures show caption, "File photo", creator and license under Sources, escaped', () => {
    const media = M.mediaOf({ media_candidates: [picture(), picture({ image_url: 'javascript:alert(1)' }), null] });
    expect(media).toHaveLength(1);
    expect(media[0].credit).toBe('File photo: Jane · CC BY 4.0');
    const html = M.renderReferencesHTML([], false, media);
    expect(html).toContain('data-reference-pictures');
    expect(html).toContain('Ada &lt;Lovelace&gt;');
    expect(html).toContain('href="https://commons.wikimedia.org/wiki/File:A.jpg"');
    expect(M.renderReferencesHTML([], false, M.mediaOf({}))).toBe('');
  });
});
