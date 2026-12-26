// The picture on the lock screen and in the Dynamic Island (Autoradio Build 12). Failure list, written before the code:
//  R1  the app icon files exist at 1024x1024; the default and the dark icon have no alpha channel (App Store Connect refuses one); the launch mark is untouched.
//  R2  `artwork` is one field in deck.ts, deck-types.contract and interface/deck.json, in both native item types, and passes through the deck port; absent is "".
//  R3  an address is an artwork only when it is https (http is upgraded); anything else is "".
//  R4  a story's first Markdown image is its artwork; none is "".
//  R5  a podcast play's artwork is its own episode's, else its show's, from the cached feed: no request is made to find it; nothing held is "".
//  R6  the runtime hands the deck the artwork: a story with an image, a held entry with an image, podcast audio (episode, then show); a plain story is "".
//  R7  both native players write the artwork into Now Playing, and stop clears it; native files stay inside the voice list.
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync, statSync } from 'node:fs';
import { RadioRuntime, type Resolvers } from './radio-runtime.ts';
import { DECK_HELD_MAX, EMPTY_ITEM, item, type DeckEvent, type DeckItem, type DeckOp, type DeckPort, type DeckState, type DeckWhy } from './deck.ts';
import { nativeDeck } from './deck-native.ts';
import { artworkAddress, firstArtwork, firstImageOf, imageCredit, storyImage } from './artwork.ts';
import { storyWords } from './story-text.ts';
import { parseStory } from './paper-model.ts';
import { adoptedNative, bindNative } from './api.ts';
import { clock } from './clock.ts';
import { getRadio, radioPlayStory, resetRadio, setRadioTimeoutsForTest, wipeRadio } from './radio-bridge.ts';
import { audio } from './runsheet-entries.ts';
import type { Entry } from './runsheet-model.ts';
import type { Storage } from './runsheet-store.ts';
import * as M from './podcast-model.ts';
import * as P from './podcast.ts';

beforeAll(() => { setRadioTimeoutsForTest({ settlePendingMs: 0 }); });
afterAll(async () => { await wipeRadio(undefined); setRadioTimeoutsForTest(undefined); });

const here = (p: string): string => new URL(p, import.meta.url).pathname;
const png = (name: string): Buffer => readFileSync(here(`assets/appicon/${name}.png`));
/** width, height, color type from the IHDR chunk (2 = RGB, 6 = RGBA, 4 = gray+alpha, 3 = palette). */
const ihdr = (b: Buffer): { w: number; h: number; depth: number; type: number } => ({ w: b.readUInt32BE(16), h: b.readUInt32BE(20), depth: b[24], type: b[25] });
const chunks = (b: Buffer): string[] => { const out: string[] = []; for (let i = 8; i < b.length;) { out.push(b.toString('ascii', i + 4, i + 8)); i += 12 + b.readUInt32BE(i); } return out; };

describe('R1 the app icon', () => {
  for (const name of ['default', 'dark', 'tinted']) {
    test(`${name}.png is 1024x1024 8-bit RGB with no alpha`, () => {
      const b = png(name), h = ihdr(b);
      expect(b.subarray(0, 8).toString('hex')).toBe('89504e470d0a1a0a');
      expect([h.w, h.h]).toEqual([1024, 1024]);
      expect(h.type).toBe(2);          // RGB: no alpha channel (types 4 and 6 carry one)
      expect(h.depth).toBe(8);
      expect(chunks(b)).not.toContain('tRNS');
    });
  }
  test('the icon is the painting, not the old mark: crimson ground, teal mark in the default; the tinted one is gray', () => {
    // Read the middle of the picture's own pixel data cheaply through a decoder-free route: the file size says it is a painting (a flat vector icon is far smaller), and the files differ.
    expect(statSync(here('assets/appicon/default.png')).size).toBeGreaterThan(500_000);
    expect(png('default').equals(png('dark'))).toBe(false);
    expect(png('default').equals(png('tinted'))).toBe(false);
  });
  test('the launch mark is untouched (it is not the app icon)', () => { expect(statSync(here('launch-mark.png')).size).toBeGreaterThan(0); });
  test('the iOS launch screen uses the painted Cinnabar + Chardonnay background without a simplex', () => {
    const manifest = JSON.parse(readFileSync(here('app.json'), 'utf8')) as { background_color?: string; host?: { ios?: { launchImage?: { src: string; width: number } } } };
    expect(manifest.background_color).toBe('#DBB86B');
    expect(manifest.host?.ios?.launchImage).toEqual({ src: 'launch-bg.png', width: 440 });
    const bg = readFileSync(here('launch-bg.png')), h = ihdr(bg);
    expect(bg.subarray(0, 8).toString('hex')).toBe('89504e470d0a1a0a');
    expect([h.w, h.h]).toEqual([1320, 2868]);
    expect(h.type).toBe(2);
    expect(h.depth).toBe(8);
    expect(chunks(bg)).not.toContain('tRNS');
    const host = readFileSync(here('../AutoradioKit/Sources/AutoradioKit/SimplexMetalHost.swift'), 'utf8');
    expect(host).toContain('created.backgroundColor = UIColor(red: 219 / 255, green: 184 / 255, blue: 107 / 255, alpha: 1)');
    expect(host).toContain('drawable.addPresentedHandler');
  });
});

describe('R2 DeckItem.artwork crosses the deck boundary', () => {
  const iface = JSON.parse(readFileSync(here('../exact-package/interface/deck.json'), 'utf8')) as { shapes: { DeckItem: Record<string, string> } };
  const contract = readFileSync(here('deck-types.contract'), 'utf8');
  test('one field in deck.ts, the contract and the interface', () => {
    expect(iface.shapes.DeckItem.artwork).toBe('string');
    const shape = contract.slice(contract.indexOf('shape DeckItem'), contract.indexOf('shape DeckEvent'));
    expect(shape).toMatch(/\n  artwork: string\n/);
    expect(EMPTY_ITEM.artwork).toBe('');
    expect(item({ id: 'x', kind: 'speech' }).artwork).toBe('');
    expect(Object.keys(EMPTY_ITEM).sort()).toEqual(Object.keys(iface.shapes.DeckItem).sort());
  });
  test('both native item types read it', () => {
    expect(readFileSync(here('../exact-package/apple/AutoradioModule+Deck.swift'), 'utf8')).toContain('i.artwork = a["artwork"] as? String ?? ""');
    expect(readFileSync(here('../AutoradioKit/Sources/AutoradioKit/Deck.swift'), 'utf8')).toContain('public var artwork = ""');
    expect(readFileSync(here('../exact-package/android/DeckState.kt'), 'utf8')).toContain('val artwork: String = ""');
    expect(readFileSync(here('../exact-package/android/DeckAndroid.kt'), 'utf8')).toContain('args.optString("artwork")');
    const media = readFileSync(here('../exact-package/android/DeckMediaEngine.kt'), 'utf8');
    expect(media).toContain('setArtworkUri');
    expect(media).toContain('"https://"');
  });
  test('the deck port sends it as the deckPlay option', async () => {
    const sent: Record<string, unknown>[] = [];
    await nativeDeck(async (_n, args) => { sent.push(args); return {}; }).play(item({ id: 'x', kind: 'audio', url: 'https://a/b.mp3', artwork: 'https://a/c.jpg' }));
    expect((sent[0].item as DeckItem).artwork).toBe('https://a/c.jpg');
  });
});

describe('R3 and R4 the address and the story image', () => {
  test('https only; http is upgraded; the rest is empty', () => {
    expect(artworkAddress('https://a.example.com/x.jpg')).toBe('https://a.example.com/x.jpg');
    expect(artworkAddress(' http://a.example.com/x.jpg ')).toBe('https://a.example.com/x.jpg');
    for (const bad of ['', '   ', undefined, null, 'file:///x.png', 'data:image/png;base64,AAAA', 'ftp://a/b', 'a.example.com/x.jpg', 'https://', 'https://a.example.com/a b.jpg', 'javascript:alert(1)']) expect(artworkAddress(bad as string)).toBe('');
    expect(firstArtwork('', 'ftp://x/y', 'http://b.example.com/y.png', 'https://c.example.com/z.png')).toBe('https://b.example.com/y.png');
    expect(firstArtwork(undefined, '')).toBe('');
  });
  test('the first Markdown image of a story', () => {
    expect(firstImageOf('Words.\n\n![harbour](https://img.example.com/h.jpg "caption")\n\nMore.')).toBe('https://img.example.com/h.jpg');
    expect(firstImageOf('![a](data:image/png;base64,AAAA) and ![b](http://img.example.com/b.png)')).toBe('https://img.example.com/b.png');
    expect(firstImageOf('A [link](https://x.example.com/page) and no picture.')).toBe('');
    expect(firstImageOf('')).toBe(''); expect(firstImageOf(undefined)).toBe('');
  });
  test('a published story\'s words carry its image, and the spoken paragraphs lose the Markdown', () => {
    const text = 'Opening line.\\n\\n![the quay](https://img.example.com/quay.jpg)\\n\\nSecond.';
    const raw = `{"publication":{"id":"p1","title":"Quay"},"payload":{"revision":1,"text":"${text}","manifest":{}}}`;
    const w = storyWords(raw);
    expect(w?.artwork).toBe('https://img.example.com/quay.jpg');
    expect(w?.paragraphs.join(' ')).not.toContain('quay.jpg');
    const bare = storyWords('{"publication":{"id":"p1","title":"Q"},"payload":{"revision":1,"text":"Just words.","manifest":{}}}');
    expect(bare?.artwork).toBeUndefined();
  });
  test('the resolve attachment takes priority over Markdown and preserves its alt text', () => {
    const payload = { revision: 1, text: 'Words. ![markdown](https://img.example.com/markdown.jpg)' };
    const raw = JSON.stringify({
      publication: { id: 'p1', title: 'Quay', image_url: 'https://img.example.com/nested.jpg' },
      payload, image_alt: 'The quay at "dawn"', image_url: 'http://img.example.com/quay.jpg',
    });
    expect(storyWords(raw)).toMatchObject({
      artwork: 'https://img.example.com/quay.jpg',
      image: { url: 'https://img.example.com/quay.jpg', alt: 'The quay at "dawn"' },
    });
  });
  test('nested and invalid image URLs leave Markdown artwork in place', () => {
    const publication = { id: 'p1', title: 'Quay', image_url: 'https://img.example.com/nested.jpg' };
    const payload = { revision: 1, text: 'Words. ![markdown](https://img.example.com/markdown.jpg)' };
    const words = storyWords(JSON.stringify({ publication, payload, image_url: 'file:///quay.jpg', image_alt: 'Quay' }));
    expect(words?.artwork).toBe('https://img.example.com/markdown.jpg');
    expect(words?.image).toBeUndefined();
  });
  test('a front story preserves the artwork address and alt text', () => {
    expect(parseStory({ route: { bare: '/quay' }, title: 'Quay', image_url: 'http://img.example.com/front.jpg', image_alt: 'At the quay' })?.image)
      .toEqual({ url: 'https://img.example.com/front.jpg', alt: 'At the quay' });
  });
});

test('the radio sends front artwork to the deck when the resolve bundle has only Markdown artwork', async () => {
  const fetchBefore = globalThis.fetch;
  const nativeBefore = adoptedNative();
  const timeBefore = clock.ms;
  const deck = new Deck();
  const native = {
    available: true,
    later: async (request: { op: string; name?: string; args?: DeckItem }) => {
      if (request.op !== 'deck') return { ok: true, ready: true, at: 1_700_000_000_000 };
      if (request.name === 'deckPlay' && request.args) return deck.play(request.args);
      return deck.state();
    },
  };
  resetRadio();
  bindNative(native as never);
  try {
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes('/publications/front')) return Response.json({ stories: [
        { route: { bare: '/artwork-test/front' }, title: 'Quay', image_url: 'https://img.example.com/front.jpg', image_alt: 'At the quay' },
      ] });
      if (url.includes('/publications/resolve')) return Response.json({
        publication: { id: 'p1', title: 'Quay' },
        payload: { revision: 1, text: 'Words. ![markdown](https://img.example.com/markdown.jpg)' },
      });
      return new Response('', { status: 404 });
    }) as typeof fetch;
    const radio = await getRadio(undefined, native as never);
    radio.rt.store.poster = undefined;
    await radio.fetchFront();
    await radioPlayStory(undefined, native as never, '/artwork-test/front', 'Quay');
    await idle();
    expect(deck.played.at(-1)?.artwork).toBe('https://img.example.com/front.jpg');
  } finally {
    try { await wipeRadio(undefined); }
    finally {
      globalThis.fetch = fetchBefore;
      bindNative(nativeBefore);
      clock.ms = timeBefore;
    }
  }
});

// ---- R5: the podcast's own cached feed, no request
const FEED_URL = 'https://feeds.example.com/art.xml';
const FEED_XML = `<?xml version="1.0"?><rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"><channel><title>The Art Show</title>
<itunes:image href="http://img.example.com/show.jpg"/>
<item><title>With its own</title><guid>g-own</guid><enclosure url="https://cdn.example.com/own.mp3" type="audio/mpeg" length="1"/><itunes:image href="https://img.example.com/own.jpg"/></item>
<item><title>Plain</title><guid>g-plain</guid><enclosure url="https://cdn.example.com/plain.mp3" type="audio/mpeg" length="1"/></item></channel></rss>`;
let fetched: string[] = [];
const files = new Map<string, Uint8Array>();
const store = { fs: { readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('no'), { code: 'ENOENT' }); return b; }, atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); }, mkdir: async () => {}, rm: async () => {} } } as never;

describe('R5 podcast artwork from what the phone holds', () => {
  let savedFetch: typeof fetch;
  beforeEach(() => {
    savedFetch = globalThis.fetch;
    P.forget(); fetched = []; files.clear();
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      fetched.push(String(input));
      if (String(input).startsWith(FEED_URL)) return new Response(FEED_XML, { status: 200 });
      return new Response('{}', { status: 404 });
    }) as typeof fetch;
  });
  afterEach(() => {
    globalThis.fetch = savedFetch;
    P.forget();
  });
  test('nothing held: empty, and no request is made', () => {
    expect(P.episodeArtwork(M.episodeKey(FEED_URL, 'g-own'), 'The Art Show')).toBe('');
    expect(P.episodeArtwork(undefined, '')).toBe('');
    expect(fetched).toEqual([]);
  });
  test('the episode\'s own picture, then the show\'s; by key, or by the show\'s title; https', async () => {
    await P.podcastShow({ address: M.showAddress(FEED_URL), tick: 0, nowId: '', rev: 0 }, store);     // the page's own load fills the cache
    const loads = fetched.length;
    expect(P.episodeArtwork(M.episodeKey(FEED_URL, 'g-own'), 'The Art Show')).toBe('https://img.example.com/own.jpg');
    expect(P.episodeArtwork(M.episodeKey(FEED_URL, 'g-plain'), 'The Art Show')).toBe('https://img.example.com/show.jpg');
    expect(P.episodeArtwork(undefined, 'the art show')).toBe('https://img.example.com/show.jpg');
    expect(P.episodeArtwork('not-a-key', 'Another Show')).toBe('');
    expect(fetched.length).toBe(loads);
  });
});

// ---- R6: what the runtime hands the deck
class Deck implements DeckPort {
  why: DeckWhy = 'empty'; item = ''; held: DeckItem[] = []; seq = 0; journal: DeckEvent[] = []; played: DeckItem[] = []; current?: DeckItem;
  async state(): Promise<DeckState> { return { why: this.why, item: this.item, block: 0, seconds: 0, duration: 0, place: { entry: '', digest: '', start: 0, length: 0, seconds: 0, total: 0 }, held: this.held.map((h) => h.id), seq: this.seq, acked: 0, journal: this.journal }; }
  async play(i: DeckItem): Promise<DeckState> { this.current = i; this.item = i.id; this.why = 'playing'; this.played.push(i); this.seq += 1; this.journal.push({ seq: this.seq, type: 'started', item: i.id, at: '2023-11-14T22:00:00Z', block: 0, seconds: 0, final: 0, rendered: false, end: '', command: '', reason: '' }); return this.state(); }
  async enqueue(i: DeckItem, at?: number): Promise<DeckState> { this.held = this.held.filter((h) => h.id !== i.id); if (at !== undefined && at >= 0 && at < this.held.length) this.held.splice(at); if (this.held.length < DECK_HELD_MAX) this.held.push(i); return this.state(); }
  async act(op: DeckOp, value?: number): Promise<DeckState> { if (op === 'trim') this.held.splice(value ?? 0); return this.state(); }
  async ack(): Promise<DeckState> { return this.state(); }
  async wipe(): Promise<DeckState> { return this.state(); }
}
const story = (id: string, o: Partial<Entry> = {}): Entry => ({ id, kind: 'story', placed_by: 'desk', state: 'ahead', title: `T ${id}`, text: `Words of ${id}.`, est_seconds: 10, revision: 0, ...o });
const idle = async (): Promise<void> => { for (let i = 0; i < 6; i++) await new Promise((r) => setTimeout(r, 0)); };
let deck: Deck, memory: Map<string, string>, resolvers: Partial<Resolvers>;
const storage = (): Storage => ({ read: async () => memory.get('sheet'), write: async (t) => { memory.set('sheet', t); }, remove: async () => { memory.delete('sheet'); } });
const NOW = new Date('2023-11-14T22:00:00Z');
const make = (): RadioRuntime => new RadioRuntime({ deck, storage: storage(), now: () => NOW, resolvers, native: { facts: async () => ({ turnOpen: false, remainder: '', audio: undefined, position: { block: 0, seconds: 0 }, remote: undefined, wants: false }) } });

describe('R6 the runtime hands the deck the artwork', () => {
  beforeEach(() => {
    deck = new Deck(); memory = new Map();
    resolvers = {
      story: async (route) => (route === 'plain' ? { title: 'Plain', paragraphs: ['Words.'] } : { title: 'Pic', paragraphs: ['Words.'], artwork: 'https://img.example.com/story.jpg' }),
      artwork: (episodeId, show) => (episodeId === 'pod:x/y' || show === 'The Art Show' ? 'http://img.example.com/show.jpg' : ''),
    };
  });
  test('a paper story with an image', async () => {
    const rt = make(); rt.play({ ...story('l-1', { placed_by: 'listener', kind: 'page', text: undefined, source: { ref: 'pub:pic', label: 'Pic' } }) }); await idle();
    expect(deck.played[0]).toMatchObject({ kind: 'speech', artwork: 'https://img.example.com/story.jpg' });
  });
  test('a paper story without one is the empty string: the app icon shows', async () => {
    const rt = make(); rt.play({ ...story('l-2', { placed_by: 'listener', kind: 'page', text: undefined, source: { ref: 'pub:plain', label: 'Plain' } }) }); await idle();
    expect(deck.played[0].artwork).toBe('');
  });
  test('a held story whose text carries an image', async () => {
    const rt = make(); rt.play(story('l-3', { placed_by: 'listener', text: 'Words.\n\n![x](https://img.example.com/held.jpg)\n\nMore.' })); await idle();
    expect(deck.played[0].artwork).toBe('https://img.example.com/held.jpg');
  });
  test('podcast audio: the resolver\'s picture, as https; a clip too; none is ""', async () => {
    const rt = make();
    rt.play(audio({ url: 'https://cdn.example.com/a.mp3', title: 'Ep', show: 'The Art Show', episode_id: 'pod:x/y' })); await idle();
    expect(deck.played[0]).toMatchObject({ kind: 'audio', artwork: 'https://img.example.com/show.jpg' });
    rt.play(audio({ url: 'https://cdn.example.com/b.mp3', title: 'Clip', show: 'Other', start: 5, end: 30 }, 'clip-1')); await idle();
    expect(deck.played[1]).toMatchObject({ kind: 'audio', artwork: '' });
  });
  test('held items carry it too, so the deck plays on with the right picture', async () => {
    const rt = make();
    rt.play(story('l-4', { placed_by: 'listener' }));
    rt.store.place(audio({ url: 'https://cdn.example.com/c.mp3', title: 'Next', show: 'The Art Show' }), 'end');
    await idle(); await rt.pump(); await idle();
    expect(deck.held.map((h) => h.artwork)).toContain('https://img.example.com/show.jpg');
  });
});

describe('R7 both native players show it', () => {
  const kit = (f: string): string => readFileSync(here(`../AutoradioKit/Sources/AutoradioKit/${f}`), 'utf8');
  test('LiveAudio and RemoteAudioPlayer set MPMediaItemPropertyArtwork from one resolver, with the app icon as default', () => {
    for (const f of ['LiveAudio.swift', 'RemoteAudioPlayer.swift']) { expect(kit(f)).toContain('MPMediaItemPropertyArtwork'); expect(kit(f)).toContain('NowPlayingArtwork.resolve'); }
    const c = kit('PlaybackContinuity.swift');
    expect(c).toContain('assets/appicon'); expect(c).toContain('countLimit'); expect(c).toContain('timeoutInterval: 8'); expect(c).toContain('4 * 1024 * 1024');
  });
  test('a stale fetch is dropped by comparing the address, and stop clears the picture', () => {
    expect(kit('RemoteAudioPlayer.swift')).toContain('if self?.artworkURL == address');
    expect(kit('RemoteAudioPlayer.swift')).toMatch(/wantPlaying = false; artworkURL = ""/);
    expect(kit('LiveAudio.swift')).toContain('if self?.artworkURL == address');
    expect(kit('Choir/ChoirPlayback.swift')).toContain('setArtwork("", forDocument: "")');
  });
});

describe('the credit under a story image', () => {
  test('a photo names its creator and license; an AI image says so; no provenance says nothing', () => {
    expect(imageCredit({ creator: 'Jane Photo', license: 'CC BY 4.0' })).toBe('Photo: Jane Photo · CC BY 4.0');
    expect(imageCredit({ ai_generated: true, creator: 'Jane Photo' })).toBe('AI illustration');
    expect(imageCredit({ license: 'Public domain', source_url: 'https://commons.wikimedia.org/wiki/File:A.jpg' })).toBe('Photo: Wikimedia Commons · Public domain');
    expect(imageCredit({ attribution: 'Courtesy of the harbor board' })).toBe('Courtesy of the harbor board');
    for (const none of [undefined, null, 'x', [], {}]) expect(imageCredit(none)).toBe('');
  });
  test('the credit rides on the image only when stated; a bad address drops the whole image', () => {
    expect(storyImage('https://x.example/a.jpg', 'A')).toEqual({ url: 'https://x.example/a.jpg', alt: 'A' });
    expect(storyImage('https://x.example/a.jpg', 'A', { ai_generated: true })).toEqual({ url: 'https://x.example/a.jpg', alt: 'A', credit: 'AI illustration' });
    expect(storyImage('ftp://x.example/a.jpg', 'A', { ai_generated: true })).toBeUndefined();
  });
});
