// Related stories & segments (radio-related.ts): the pure derivation under bun test. Failure list, written first:
//  R1 canonical `pub:` addresses: leading slash and `/pub/` vs `pub/` vs bare `texture/` normalize to one key, and a version suffix is stripped.
//  R2 the entry on air and every story it was built on are excluded from related rows (including leading-slash duplicates).
//  R3 up to four deduplicated rows, ranked by same section, shared entities and strong title/dek token overlap; unrelated rows are dropped.
//  R4 a podcast clip held for a related story annotates that row as Podcast with its show and length; an unmatched clip invents no row.
//  R5 every row carries the address to open and the story route/queue kind that adds it to Up next.
import { describe, expect, test } from 'bun:test';
import { canonicalPub, relatedFor } from './radio-related.ts';

const item = (route: string, title: string, o: { dek?: string; section?: string; entityLabels?: string } = {}) => ({
  route, title, dek: o.dek ?? '', section: o.section ?? '', entityLabels: o.entityLabels ?? '', entityIds: '',
});
const front = (items: ReturnType<typeof item>[], sections: { id: string; label: string }[] = []) => ({
  status: 'ready', message: '', layout: 'Autopaper default', composition: '', dateLine: '', updated: '', sectionId: '', sectionLabel: '',
  viewId: 'front', viewLabel: 'Front page', mineState: '', mineFrom: '', note: '', count: items.length, sections, bands: [{ id: 'b1', module: 'list', label: '', side: false, rule: false, items }],
  routes: items.map((i) => i.route), titles: items.map((i) => i.title),
});

describe('R1 canonical pub addresses', () => {
  test('leading slashes, pub/ and bare texture/ meet in one canonical address; version suffixes strip', () => {
    expect(canonicalPub('pub:/pub/texture/slug@v12')).toBe('pub:pub/texture/slug');
    expect(canonicalPub('pub:/pub/texture/slug@draft')).toBe('pub:pub/texture/slug');
    expect(canonicalPub('pub:pub/texture/slug')).toBe('pub:pub/texture/slug');
    expect(canonicalPub('pub:texture/slug')).toBe('pub:pub/texture/slug');
    expect(canonicalPub('pub:/texture/slug/v4')).toBe('pub:pub/texture/slug');
    expect(canonicalPub('pub:harbour-barrier@v2')).toBe('pub:harbour-barrier');
    expect(canonicalPub('texture:abc')).toBe('texture:abc');
    expect(canonicalPub('doc:bk1')).toBe('doc:bk1');
    expect(canonicalPub('pub:/pub/a')).toBe('pub:pub/a');
  });
});

describe('R2 exclusion and R3 ranking', () => {
  const items = [
    item('/pub/texture/harbour-barrier', 'Harbour barrier approved', { dek: 'The council voted to fund the sea wall.', section: 'world', entityLabels: 'Harbour, Council' }),
    item('/pub/texture/harbour-transit', 'Harbour transit strike ends', { dek: 'Dock workers return after nine days.', section: 'world', entityLabels: 'Harbour' }),
    item('/pub/texture/tram-fares', 'Tram fares change', { dek: 'Tickets rise next month.', section: 'business', entityLabels: 'Transit' }),
    item('/pub/texture/council-budget', 'Council budget delayed', { dek: 'A vote on the budget slipped.', section: 'world', entityLabels: 'Council' }),
    item('/pub/texture/sea-walls', 'Sea walls hold back tide', { dek: 'The harbour wall held overnight.', section: 'climate', entityLabels: 'Harbour' }),
    item('/pub/texture/football-final', 'Football final in the rain', { dek: 'A late goal settled it.', section: 'sports' }),
  ];
  test('current story and built-on stories are excluded, duplicates by canonical address are dropped, max four', () => {
    const rows = relatedFor({
      title: 'Harbour barrier approved',
      address: 'pub:/pub/texture/harbour-barrier',
      builtOn: [{ title: 'Tram fares change', address: 'pub:tram-fares' }],
      front: front(items, [{ id: 'world', label: 'World' }, { id: 'business', label: 'Business' }]),
    });
    expect(rows.map((r) => r.title)).not.toContain('Harbour barrier approved');
    expect(rows.map((r) => r.title)).not.toContain('Tram fares change');
    expect(rows.length).toBeLessThanOrEqual(4);
    expect(new Set(rows.map((r) => r.address)).size).toBe(rows.length);
    expect(rows[0].title).toBe('Harbour transit strike ends');     // same section + shared Harbour entity + tokens
    expect(rows.every((r) => r.kind === 'story' && r.kindLabel === 'Story' && r.playable)).toBe(true);
    expect(rows.every((r) => r.queueKind === 'story' && r.route.startsWith('/pub/texture/'))).toBe(true);
  });
  test('section/topic and strong token overlap select related rows; unrelated rows and empty inputs yield none', () => {
    const rows = relatedFor({
      title: 'Council budget delayed', address: 'pub:pub/texture/council-budget',
      front: front(items, [{ id: 'world', label: 'World' }]),
    });
    expect(rows.some((r) => r.title === 'Council budget delayed')).toBe(false);
    expect(rows.some((r) => r.title === 'Football final in the rain')).toBe(false);
    expect(rows.map((r) => r.title)).toContain('Harbour barrier approved');
    expect(relatedFor({ title: '', address: '', front: front(items) })).toEqual([]);
    expect(relatedFor({ title: 'Anything', address: '', front: undefined })).toEqual([]);
    expect(relatedFor({ title: 'Anything', address: '', front: front([item('/pub/x', 'Unrelated snails')]), limit: 0 })).toEqual([]);
  });
});

describe('R4 podcast clips annotate a matched related story', () => {
  test('a held clip marks its story row Podcast with show and length; an unmatched clip adds nothing', () => {
    const f = front([
      item('/pub/texture/harbour-transit', 'Harbour transit strike ends', { dek: 'Dock workers return.', section: 'world' }),
      item('/pub/texture/random-story', 'Random story', { dek: 'Something else entirely.', section: 'culture' }),
    ], [{ id: 'world', label: 'World' }]);
    const clips = { rows: [
      { clipID: 'clip-1', show: 'Harbour Hour', episode: 'Ep 7', length: '45 s', quote: 'The strike ends.', story: 'Harbour transit strike ends', episodeOnly: false },
      { clipID: 'clip-2', show: 'Nowhere Show', episode: 'Ep 1', length: '30 s', quote: 'Nothing.', story: 'A story not on the front', episodeOnly: false },
    ] };
    const rows = relatedFor({ title: 'Harbour barrier approved', address: 'pub:pub/texture/harbour-barrier', front: f, clips });
    const hit = rows.find((r) => r.title === 'Harbour transit strike ends')!;
    expect(hit).toMatchObject({ kind: 'clip', kindLabel: 'Podcast', address: 'pub:pub/texture/harbour-transit', route: '/pub/texture/harbour-transit', queueKind: 'story', playable: true });
    expect(hit.meta).toContain('Harbour Hour'); expect(hit.meta).toContain('45 s'); expect(hit.meta).toContain('World');
    expect(rows.some((r) => r.title.includes('not on the front'))).toBe(false);
  });
  test('R6 already-queued stories are excluded and identical inputs return the memoized result', () => {
    const f = front([
      item('/pub/texture/harbour-barrier', 'Harbour barrier approved', { dek: 'Sea wall vote.', section: 'world', entityLabels: 'Harbour' }),
      item('/pub/texture/harbour-transit', 'Harbour transit strike ends', { dek: 'Dock workers return.', section: 'world', entityLabels: 'Harbour' }),
      item('/pub/texture/harbour-ferries', 'Harbour ferries add late boats', { dek: 'Commuters gain evening runs.', section: 'world', entityLabels: 'Harbour' }),
    ], [{ id: 'world', label: 'World' }]);
    const first = relatedFor({ title: 'Harbour barrier approved', address: 'pub:pub/texture/harbour-barrier', excludeAddresses: ['pub:/pub/texture/harbour-transit'], front: f });
    expect(first.map((r) => r.title)).toEqual(['Harbour ferries add late boats']);
    const second = relatedFor({ title: 'Harbour barrier approved', address: 'pub:pub/texture/harbour-barrier', excludeAddresses: ['pub:/pub/texture/harbour-transit'], front: f });
    expect(second).toBe(first);
  });
});
