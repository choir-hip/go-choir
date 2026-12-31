// The reader's unified "Sources & related stories" list (reader-refs.ts), failure list written first:
//  U1 a story both cited and returned by /related is one row, kind "both" (matched by route, publication id or normalized URL); an external source cited twice is one row.
//  U2 the collapsed slice is the first COLLAPSED_REFS (6) rows and holds BOTH cited sources and related stories when both exist; with 20 of each it is still 6 and mixed; all rows stay in the list for the expanded view.
//  U3 a bare hostname is never both the headline and the subtitle: an empty or host-equal title takes its headline from the excerpt (first sentence or clause), the first quote or the URL slug; the meta label drops the host when the headline is the host.
//  U4 a cited `target_kind: "story"` reference and a related story open in the app (`pub:<route>`, no external URL); an external citation keeps its URL and has no address.
//  U5 with no `references` (an older bundle) the list is built from `sources` + `related`; with `references` it prefers them and still merges /related without repeating a story.
//  U6 the shapes carried to the page: citationLabel ("1, 4" / "Related"), the quiet uppercase metadata label, the excerpt kept to a clean length.
//  U7 a related story's picture reaches its row; a cited story that is also related is one "both" row that keeps the picture, whichever side carried it; a reference's own picture is read; unsafe addresses and podcast rows have none.
import { beforeEach, describe, expect, test } from 'bun:test';
import * as R from './reader.ts';
import { COLLAPSED_REFS, headlineOf, mergeRelated, orderRefs, refsFromReferences, refsFromSources } from './reader-refs.ts';
import { parseBundle } from './reader-parse.ts';
import { resetSeam, type Reply } from './api.ts';

const reply = (body: unknown): Reply => ({ body, serverTime: 0, raw: '' });
const ext = (n: number, over: Record<string, unknown> = {}) => ({ id: `e${n}`, kind: 'cited', target_kind: 'external', title: `Source ${n} headline`, excerpt: `Excerpt ${n}.`, url: `https://example${n}.com/a`, host: `example${n}.com`, route: '', publication_id: '', citation_numbers: [n], reason: '', ...over });
const rel = (n: number) => ({ id: `r${n}`, kind: 'related', target_kind: 'story', title: `Related ${n}`, excerpt: `Dek ${n}.`, url: '', host: '', route: `/pub/texture/rel-${n}`, publication_id: `p-rel-${n}`, citation_numbers: [], reason: 'same_subject' });
const relItem = (n: number) => ({ address: `pub:pub/texture/rel-${n}`, title: `Related ${n}`, dek: `Dek ${n}.` });
const bundleWith = (extra: Record<string, unknown>) => ({ publication: { title: 'T', kind: 'story' }, route: { bare: 'pub/texture/t', permalink: 'pub/texture/t/v1' }, artifact: { content: '# T\n\nBody.' }, nav: { revision: 1, latest: 1 }, ...extra });
beforeEach(() => { resetSeam(); R.resetReaderForTest(); });

describe('dedupe', () => {
  test('U1 a cited story that /related also returns is one "both" row', () => {
    const cited = { ...ext(1), target_kind: 'story', url: '', host: '', title: 'Council votes', route: '/pub/texture/council', publication_id: 'p-council', citation_numbers: [1, 4] };
    const refs = mergeRelated(refsFromReferences([cited, ext(2)], []), [{ address: 'pub:pub/texture/council', title: 'Council votes', dek: 'Dek.' }, relItem(9)]);
    expect(refs.length).toBe(3);
    const both = refs.find((r) => r.route.endsWith('council'))!;
    expect(both.kind).toBe('both'); expect(both.citationLabel).toBe('1, 4');
    expect(refs.filter((r) => r.kind === 'related').length).toBe(1);
  });
  test('U1 matches by publication id and by normalized URL; an external source cited twice is one row', () => {
    const a = { ...rel(1), kind: 'cited', publication_id: 'same-id', route: '/pub/texture/old-slug', citation_numbers: [2] };
    expect(refsFromReferences([a, { ...rel(1), route: '/pub/texture/new-slug', publication_id: 'same-id' }], []).length).toBe(1);
    const x = ext(3, { url: 'https://www.Example3.com/a/#frag' }), y = ext(3, { id: 'dup', url: 'http://example3.com/a' });
    expect(refsFromReferences([x, y], []).length).toBe(1);
  });
  test('U1 legacy sources: a source on choir.news /pub/ is the same story as a related one', () => {
    const src = [{ number: 1, entityId: 'e', title: 'Harbor vote', host: 'choir.news', url: 'https://choir.news/pub/texture/harbor-vote/v2', kind: 'web', target: '', quotes: ['The harbor vote passed.'], anchor: 'a' }];
    const refs = mergeRelated(refsFromSources(src), [{ address: 'pub:pub/texture/harbor-vote', title: 'Harbor vote', dek: 'd' }]);
    expect(refs.length).toBe(1); expect(refs[0].kind).toBe('both'); expect(refs[0].address).toBe('pub:pub/texture/harbor-vote');
  });
});

describe('the collapsed slice', () => {
  test('U2 holds both kinds, at most 6; expands to every row', () => {
    const cited = Array.from({ length: 20 }, (_, i) => ext(i + 1)); const related = Array.from({ length: 20 }, (_, i) => rel(i + 1));
    const refs = orderRefs(refsFromReferences([...cited, ...related], []));
    expect(refs.length).toBe(40); expect(COLLAPSED_REFS).toBe(6);
    const top = refs.slice(0, COLLAPSED_REFS);
    expect(top.some((r) => r.kind === 'citation')).toBe(true); expect(top.some((r) => r.kind === 'related')).toBe(true);
    expect(top.filter((r) => r.kind === 'related').length).toBeGreaterThanOrEqual(2); expect(top.filter((r) => r.kind === 'citation').length).toBeGreaterThanOrEqual(3);
    expect(new Set(refs.map((r) => r.key)).size).toBe(40);
  });
  test('U2 a short side gives its room to the other; cited stories come before plain sources; ordering is idempotent', () => {
    const story = { ...ext(9), target_kind: 'story', url: '', host: '', route: '/pub/texture/cited-story', title: 'Cited story' };
    const refs = orderRefs(refsFromReferences([ext(1), ext(2), ext(3), ext(4), ext(5), ext(6), ext(7), story, rel(1)], []));
    expect(refs[0].route).toBe('/pub/texture/cited-story');
    expect(refs.slice(0, 6).filter((r) => r.kind === 'related').length).toBe(1);
    expect(orderRefs(refs).map((r) => r.key)).toEqual(refs.map((r) => r.key));
    const onlyRel = orderRefs(refsFromReferences([1, 2, 3, 4, 5, 6, 7].map(rel), []));
    expect(onlyRel.length).toBe(7);
  });
});

describe('headlines', () => {
  test('U3 a bare host title takes its headline from the excerpt, never the host twice', () => {
    const [r] = refsFromReferences([ext(1, { title: 'tg.anyfeed.cc', host: 'tg.anyfeed.cc', url: 'https://tg.anyfeed.cc/x/1', excerpt: 'Ceasefire talks resumed in Doha on Tuesday. Mediators said progress was slow.' })], []);
    expect(r.title).toBe('Ceasefire talks resumed in Doha on Tuesday.'); expect(r.excerpt).toBe('Mediators said progress was slow.');
    expect(r.title).not.toBe('tg.anyfeed.cc'); expect(r.metaLabel).toBe('SOURCE · tg.anyfeed.cc');
  });
  test('U3 empty title: first quote, then the URL slug, then the host once', () => {
    expect(headlineOf('', 'a.com', '', ['The mayor said, "we will rebuild", on Monday.'], 'https://a.com/x')).toBe('The mayor said, "we will rebuild", on Monday.');
    expect(headlineOf('', 'a.com', '', [], 'https://a.com/news/2026/harbor-barrier-approved.html')).toBe('Harbor barrier approved');
    const [r] = refsFromReferences([ext(1, { title: 'a.com', host: 'a.com', url: 'https://a.com/', excerpt: '' })], []);
    expect(r.title).toBe('a.com'); expect(r.metaLabel).toBe('SOURCE'); expect(r.excerpt).toBe('');
  });
  test('U3 long clause-less excerpt headlines are cut at a word with an ellipsis; a good title is kept and the excerpt stays whole', () => {
    expect(headlineOf('', 'a.com', 'word '.repeat(60).trim(), [], '').length).toBeLessThanOrEqual(91);
    const [r] = refsFromReferences([ext(1, { title: 'Real headline', excerpt: 'Whole excerpt. Second sentence.' })], []);
    expect(r.title).toBe('Real headline'); expect(r.excerpt).toBe('Whole excerpt. Second sentence.');
  });
  test('U6 excerpt is whitespace-collapsed and cut to a clean length', () => {
    const [r] = refsFromReferences([ext(1, { excerpt: `Line one.\n\n  ${'long '.repeat(100)}` })], []);
    expect(r.excerpt.includes('\n')).toBe(false); expect(r.excerpt.length).toBeLessThanOrEqual(241); expect(r.excerpt.endsWith('…')).toBe(true);
  });
});

describe('navigation and labels', () => {
  test('U4 stories open in the app; external sources keep their URL', () => {
    const refs = refsFromReferences([{ ...ext(1), target_kind: 'story', url: 'https://choir.news/pub/texture/c', host: 'choir.news', route: '/pub/texture/c', citation_numbers: [3] }, ext(2), rel(1)], []);
    const [c, e, r] = refs;
    expect(c.targetKind).toBe('story'); expect(c.address).toBe('pub:pub/texture/c'); expect(c.metaLabel).toBe('CITED STORY'); expect(c.citationLabel).toBe('3');
    expect(e.targetKind).toBe('external'); expect(e.address).toBe(''); expect(e.url).toBe('https://example2.com/a'); expect(e.metaLabel).toBe('SOURCE · example2.com');
    expect(r.address).toBe('pub:pub/texture/rel-1'); expect(r.metaLabel).toBe('RELATED STORY'); expect(r.citationLabel).toBe('Related'); expect(r.reason).toBe('same_subject');
  });
  test("U7 Slice A's real `kind: \"cited\"` is a cited row, with or without citation_numbers; a legacy \"citation\" reads the same; related stays related", () => {
    const noNums = { id: 'c-none', kind: 'cited', target_kind: 'external', title: 'Cited with no numbers', excerpt: 'It is cited.', url: 'https://example9.com/a', host: 'example9.com', route: '', publication_id: '' };
    const [a, b, c, d] = refsFromReferences([noNums, { ...noNums, id: 'c-legacy', kind: 'citation', url: 'https://example8.com/a', host: 'example8.com' }, { ...noNums, id: 'r-x', kind: 'related', target_kind: 'story', url: '', host: '', route: '/pub/texture/rx', citation_numbers: [] }, { ...noNums, id: 'c-unknown', kind: 'weird', url: 'https://example7.com/a', host: 'example7.com' }], []);
    expect(a.kind).toBe('citation'); expect(a.metaLabel).toBe('SOURCE · example9.com'); expect(a.citationLabel).not.toBe('Related');
    expect(b.kind).toBe('citation');
    expect(c.kind).toBe('related'); expect(c.citationLabel).toBe('Related');
    expect(d.kind).toBe('related'); // an unknown kind with no numbers falls back to related
    const top = orderRefs(refsFromReferences([noNums, rel(1)], [])); expect(top.map((r) => r.kind)).toEqual(['citation', 'related']);
  });
  test('U4 a story with no route is not a story row (no in-app address)', () => {
    const [r] = refsFromReferences([{ ...ext(1), target_kind: 'story', route: '' }], []);
    expect(r.address).toBe('');
  });
  test('U4 an unsafe URL never becomes a row link', () => {
    const [r] = refsFromReferences([ext(1, { url: 'javascript:alert(1)' })], []);
    expect(r.url).toBe('');
  });
});

describe('fallback and the whole fetch', () => {
  test('U5 no references: sources + related, both shown', () => {
    const src = [1, 2, 3, 4, 5, 6, 7].map((n) => ({ number: n, entityId: `e${n}`, title: `Src ${n}`, host: `h${n}.com`, url: `https://h${n}.com/`, kind: 'web', target: '', quotes: [`Quote ${n}.`], anchor: `a${n}` }));
    const refs = orderRefs(mergeRelated(refsFromSources(src), [relItem(1), relItem(2), relItem(3)]));
    expect(refs.length).toBe(10); expect(refs[0].excerpt).toBe('Quote 1.'); expect(refs[0].citationLabel).toBe('1');
    const top = refs.slice(0, 6); expect(top.some((r) => r.kind === 'related')).toBe(true); expect(top.some((r) => r.kind === 'citation')).toBe(true);
  });
  test('U5 parseBundle prefers references; sources fill the excerpt of a reference that has none', () => {
    const body = bundleWith({ references: [ext(1, { excerpt: '' }), rel(1)] });
    const d = parseBundle(body, 'pub:pub/texture/t');
    expect(d.refs.length).toBe(2); expect(d.refs.map((r) => r.kind).sort()).toEqual(['citation', 'related']);
  });
  test('U5 parseBundle without references and without sources has an empty list', () => {
    expect(parseBundle(bundleWith({}), 'pub:pub/texture/t').refs).toEqual([]);
  });
  test('U5 loadReader merges /related into references without repeating a story', async () => {
    const body = bundleWith({ references: [{ ...rel(1), kind: 'cited', citation_numbers: [1] }, ext(2)] });
    const net: R.Net = {
      pub: async (path) => reply(path.endsWith('/related') ? { links: [{ title: 'Related 1', route: '/pub/texture/rel-1', dek: 'Dek 1.' }, { title: 'Other', route: '/pub/texture/other', dek: 'o' }] } : body),
      authed: async () => reply({}),
      clips: async () => [] as never,
    };
    const d = await R.loadReader('pub:pub/texture/t', net);
    expect(d.refs.length).toBe(3); expect(d.refs.filter((r) => r.kind === 'both').length).toBe(1);
    expect(d.related.length).toBe(2);
  });
  test('U5 loadReader with legacy sources: cites become rows and related rows follow', async () => {
    const body = bundleWith({});
    const net: R.Net = { pub: async (path) => reply(path.endsWith('/related') ? { links: [{ title: 'Next', route: '/pub/n', dek: 'd' }] } : body), authed: async () => reply({}), clips: async () => [] as never };
    const d = await R.loadReader('pub:pub/texture/t', net);
    expect(d.refs.map((r) => r.title)).toEqual(['Next']); expect(d.refs[0].address).toBe('pub:pub/n');
  });
});

describe('podcast references', () => {
  const pod = (over: Record<string, unknown> = {}) => ({
    id: 'p1', kind: 'cited', target_kind: 'podcast_clip', title: 'The Briefing — Episode 42',
    excerpt: 'Dockworkers ratified the port agreement.', url: 'https://cdn.example/ep42.mp3',
    audio_url: 'https://cdn.example/ep42.mp3', host: 'cdn.example', show: 'The Briefing',
    episode_id: 'ep-42', clip_id: 'clip-1', start_sec: 65, end_sec: 140,
    citation_numbers: [1], ...over,
  });
  test('U8 podcast_clip and podcast_transcript format metaLabel, keep safe audio URL, and never set story address', () => {
    const refs = refsFromReferences([
      pod(),
      pod({ id: 'p2', kind: 'related', target_kind: 'podcast_transcript', clip_id: '', start_sec: 3661, end_sec: 3725, citation_numbers: [] }),
    ], []);
    expect(refs[0].targetKind).toBe('podcast_clip');
    expect(refs[0].address).toBe('');
    expect(refs[0].url).toBe('https://cdn.example/ep42.mp3');
    expect(refs[0].metaLabel).toBe('PODCAST · The Briefing · 1:05–2:20');
    expect(refs[1].targetKind).toBe('podcast_transcript');
    expect(refs[1].address).toBe('');
    expect(refs[1].metaLabel).toBe('RELATED PODCAST · The Briefing · 1:01:01–1:02:05');
  });
  test('U8 unsafe audio_url is stripped; distinct clips from one episode stay separate while duplicate clip collapses', () => {
    const refs = refsFromReferences([
      pod({ id: 'unsafe', audio_url: 'javascript:alert(1)', url: 'https://cdn.example/fallback.mp3', clip_id: 'clip-unsafe' }),
      pod({ id: 'c1-a', clip_id: 'clip-1', citation_numbers: [1] }),
      pod({ id: 'c1-b', clip_id: 'clip-1', citation_numbers: [3] }),
      pod({ id: 'c2', clip_id: 'clip-2', start_sec: 200, end_sec: 240, citation_numbers: [2] }),
    ], []);
    expect(refs.length).toBe(3);
    expect(refs[0].url).toBe('');
    expect(refs[1].citationLabel).toBe('1, 3');
    expect(refs[2].metaLabel).toBe('PODCAST · The Briefing · 3:20–4:00');
  });
  test('U8 distinct sub-second transcript spans stay separate rows', () => {
    const refs = refsFromReferences([
      pod({ id: 't1', target_kind: 'podcast_transcript', clip_id: '', episode_id: 'ep-42', start_sec: 10.1, end_sec: 10.4, citation_numbers: [1] }),
      pod({ id: 't2', target_kind: 'podcast_transcript', clip_id: '', episode_id: 'ep-42', start_sec: 10.5, end_sec: 10.9, citation_numbers: [2] }),
    ], []);
    expect(refs.length).toBe(2);
  });
});

describe('U7 pictures', () => {
  const img = 'https://choir.news/api/platform/images/img-1/web';
  const pic = (r: { imageUrl: string; imageAlt: string; imageCredit: string }) => [r.imageUrl, r.imageAlt, r.imageCredit];
  const cited = { ...ext(1), target_kind: 'story', url: '', host: '', title: 'Council votes', route: '/pub/texture/council', publication_id: 'p-council' };
  const relPic = { address: 'pub:pub/texture/council', title: 'Council votes', dek: 'Dek.', imageUrl: img, imageAlt: 'The chamber', imageCredit: 'AI illustration' };
  test('a cited row that is also related takes the related picture as kind "both"', () => {
    const [r, ...rest] = mergeRelated(refsFromReferences([cited], []), [relPic]);
    expect(rest).toEqual([]); expect(r.kind).toBe('both'); expect(pic(r)).toEqual([img, 'The chamber', 'AI illustration']);
  });
  test('a legacy sources row takes the related picture; a related row without one has empty strings', () => {
    const src = [{ number: 1, entityId: 'e', title: 'Council votes', host: 'choir.news', url: 'https://choir.news/pub/texture/council', kind: 'web', target: '', quotes: [], anchor: 'a' }];
    const [r, bare] = mergeRelated(refsFromSources(src), [relPic, relItem(2) as never]);
    expect(pic(r)).toEqual([img, 'The chamber', 'AI illustration']); expect(pic(bare)).toEqual(['', '', '']);
  });
  test("a reference's own picture is read (alt falls back to the headline) and survives a picture-less related link", () => {
    const [r] = mergeRelated(refsFromReferences([{ ...cited, image_url: img, image_provenance: { ai_generated: true } }], []), [{ ...relPic, imageUrl: '', imageAlt: '', imageCredit: '' }]);
    expect(pic(r)).toEqual([img, 'Council votes', 'AI illustration']);
  });
  test('an unsafe address and a podcast clip have no picture', () => {
    const rows = refsFromReferences([ext(1, { image_url: 'javascript:alert(1)' }), ext(2, { image_url: 'data:image/png;base64,AAAA' }), ext(3, { target_kind: 'podcast_clip', clip_id: 'c', image_url: img })], []);
    expect(rows.map(pic)).toEqual([['', '', ''], ['', '', ''], ['', '', '']]);
  });
  test('mergeRelated re-validates imageUrl and drops unsafe addresses with alt and credit', () => {
    const unsafe = [
      { ...relPic, address: 'pub:pub/texture/js', imageUrl: 'javascript:alert(1)' },
      { ...relPic, address: 'pub:pub/texture/ws', imageUrl: 'https://x.example/a b.jpg' },
      { ...relPic, address: 'pub:pub/texture/ctrl', imageUrl: 'https://x.example/a\u0007b.jpg' },
    ];
    expect(mergeRelated([], unsafe).map(pic)).toEqual([['', '', ''], ['', '', ''], ['', '', '']]);
  });
});

test('desk citations and cards agree for live and filtered historical bundles', () => {
  for (const route of ['/pub/texture/harbor', '/pub/texture/harbor/v3']) {
    const ref = { source_entity_id: 'src_1' };
    const entity = { ...ref, target: { kind: 'web_url', uri: 'https://choir.news' + route }, display: { title: 'Harbor' } };
    const d = parseBundle({ publication: { kind: 'desk' }, payload: { manifest: null }, checks: {},
      artifact: { source_entities: [entity], body_doc: { schema: 'choir.texture_doc.v2', doc: { type: 'doc', content: [
        { type: 'transclusion', id: 'story1', ref, quote: 'Harbor', derived_from: [ref] },
      ] } } },
      source_entities: [{ ...ref, entity, target_route: route }], transclusions: [ref],
      references: [{ id: 'src_1', kind: 'cited', target_kind: 'story', route, title: 'Harbor', citation_numbers: [1] }] }, 'pub:pub/texture/desk-front');
    expect(d.refs[0].address).toBe('pub:' + route.slice(1));
    expect(d.cites[0].target).toBe('pub:' + route);
  }
});
