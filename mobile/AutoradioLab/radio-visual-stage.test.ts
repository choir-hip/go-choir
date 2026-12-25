// The Autoradio segment-paced story visual stage: pure derivation in radio-model.ts (radioPage passes rawFront through as the held
// front, no fetch) and the on-air stage in radio.contract. Failure list, written before the code:
//  V1 a single-story on-air segment shows that story's imageUrl/imageAlt/imageCredit from the held front.
//  V2 a multi-story segment (builtOn with three stories) deduplicates and walks slideIndex 0 -> 1 -> 2 as progress moves 0.1 -> 0.5 -> 0.85.
//  V3 only valid https artwork is accepted (http, data, malformed rejected); a YouTube video suppresses the visual stage; no image means no slide.
//  P1 the Picture in Picture button shows on an audio-only segment with no picture, or with nothing on air; it must need a slide, episode art or an already open window.
//  P2 a failed start says nothing: the native or bridge reason must reach the page, only for the segment that asked, and never while the window is open.
//  V4 radio-types.contract carries the slide shape and fields; radio.contract draws the whole photo (never cropped) on a square-cornered plate, with metadata, only when a slide exists.
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { make } from './radio-model.ts';
import { radioPage, EMPTY_FACTS } from './radio-page.ts';
import { emptySheet, type Entry } from './runsheet-model.ts';
import { videoEntry } from './runsheet-entries.ts';

const src = (f: string): string => readFileSync(new URL(f, import.meta.url), 'utf8');
const NOW = 1_700_000_000;

type FrontItem = { route: string; title: string; imageUrl: string; imageAlt: string; imageCredit: string };
const item = (route: string, title: string, o: Partial<FrontItem> = {}): FrontItem => ({ route, title, imageUrl: '', imageAlt: '', imageCredit: '', ...o });
const frontOf = (items: FrontItem[]) => ({
  status: 'ready', message: '', layout: 'Autopaper default', composition: '', dateLine: '', updated: '', sectionId: '', sectionLabel: '',
  viewId: 'front', viewLabel: 'Front page', mineState: '', mineFrom: '', note: '', count: items.length, sections: [],
  bands: [{ id: 'b1', module: 'list', label: '', side: false, rule: false, items }],
  routes: items.map((i) => i.route), titles: items.map((i) => i.title),
});
const entry = (id: string, o: Partial<Entry> = {}): Entry => ({
  id, kind: 'story', placed_by: 'desk', state: 'ahead', title: `Title ${id}`, text: 'Words.', est_seconds: 60, revision: 0, ...o,
} as Entry);
const sheetOf = (entries: Entry[]) => ({ ...emptySheet(), version: 1, on_air: entries.find((e) => e.state === 'on_air')?.id, entries });

describe('V1 single-story on-air segment', () => {
  test('picks that story\'s imageUrl, imageAlt and imageCredit from the held front (matching by normalized bare route)', () => {
    const air = entry('a', { kind: 'page', state: 'on_air', title: 'Harbour barrier approved', source: { ref: 'pub:/pub/texture/harbour-barrier@v3', label: 'Harbour barrier approved' } });
    const front = frontOf([item('/pub/texture/harbour-barrier/v4', 'Harbour barrier approved', {
      imageUrl: 'https://cdn.example.com/harbour.jpg', imageAlt: 'A sea wall at dawn', imageCredit: 'Photo: Ana · CC BY',
    })]);
    const p = make({ sheet: sheetOf([air]), now: NOW, front });
    expect(p.slides).toEqual([{
      url: 'https://cdn.example.com/harbour.jpg', alt: 'A sea wall at dawn', credit: 'Photo: Ana · CC BY',
      title: 'Harbour barrier approved', route: '/pub/texture/harbour-barrier/v4',
    }]);
    expect(p.slideCount).toBe(1); expect(p.slideIndex).toBe(0);
    expect(p.slideUrl).toBe('https://cdn.example.com/harbour.jpg');
    expect(p.slideAlt).toBe('A sea wall at dawn'); expect(p.slideCredit).toBe('Photo: Ana · CC BY');
  });
  test('radioPage forwards the held rawFront to the model', () => {
    const air = entry('a', { kind: 'page', state: 'on_air', title: 'Harbour barrier approved', source: { ref: 'pub:/pub/texture/harbour-barrier', label: 'Harbour barrier approved' } });
    const front = frontOf([item('/pub/texture/harbour-barrier', 'Harbour barrier approved', {
      imageUrl: 'https://cdn.example.com/harbour.jpg', imageAlt: 'Sea wall', imageCredit: 'Photo: Ana · CC BY',
    })]);
    const facts = { ...EMPTY_FACTS, at: NOW, sheet: JSON.stringify(sheetOf([air])), playing: true, progress: 0.2 };
    const bar = { phase: 'playing', transcript: '', blockCount: 0, running: false, playing: true, title: '', message: '', onAir: true };
    const p = radioPage(facts, bar, { entries: [] }, 0, undefined, front);
    expect(p.slideCount).toBe(1); expect(p.slideUrl).toBe('https://cdn.example.com/harbour.jpg');
  });
});

describe('V2 multi-story segment pacing and dedupe', () => {
  const air = entry('a', {
    kind: 'story', state: 'on_air', title: 'The morning roundup',
    source: { ref: 'pub:/pub/texture/one', label: 'One' },
    cites: [
      { ref: 'pub:/pub/texture/two', role: 'subject', label: 'Two' },
      { ref: 'pub:/pub/texture/three', role: 'subject', label: 'Three' },
      { ref: 'pub:/pub/texture/one', role: 'mentioned', label: 'One' },        // duplicate story route
      { ref: 'pub:/pub/texture/four', role: 'mentioned', label: 'Four' },      // shares three's image URL
    ],
  });
  const front = frontOf([
    item('/pub/texture/one', 'One', { imageUrl: 'https://cdn.example.com/1.jpg', imageAlt: 'One alt', imageCredit: 'Credit one' }),
    item('/pub/texture/two', 'Two', { imageUrl: 'https://cdn.example.com/2.jpg', imageAlt: 'Two alt', imageCredit: 'Credit two' }),
    item('/pub/texture/three', 'Three', { imageUrl: 'https://cdn.example.com/3.jpg', imageAlt: 'Three alt', imageCredit: 'Credit three' }),
    item('/pub/texture/four', 'Four', { imageUrl: 'https://cdn.example.com/3.jpg', imageAlt: 'Four alt', imageCredit: 'Credit four' }),
  ]);
  test('deduplicates by route and artwork URL, keeping on-air first then builtOn order', () => {
    const p = make({ sheet: sheetOf([air]), now: NOW, front });
    expect(p.slides.map((s) => s.url)).toEqual([
      'https://cdn.example.com/1.jpg', 'https://cdn.example.com/2.jpg', 'https://cdn.example.com/3.jpg',
    ]);
    expect(p.slideCount).toBe(3);
  });
  test('advances slideIndex 0 -> 1 -> 2 as progress moves 0.1 -> 0.5 -> 0.85, clamping at both ends', () => {
    const at = (progress: number) => make({ sheet: sheetOf([air]), now: NOW, front, progress });
    const p1 = at(0.1), p2 = at(0.5), p3 = at(0.85);
    expect([p1.slideIndex, p2.slideIndex, p3.slideIndex]).toEqual([0, 1, 2]);
    expect([p1.slideUrl, p2.slideUrl, p3.slideUrl]).toEqual([
      'https://cdn.example.com/1.jpg', 'https://cdn.example.com/2.jpg', 'https://cdn.example.com/3.jpg',
    ]);
    expect([p1.slideCredit, p2.slideCredit, p3.slideCredit]).toEqual(['Credit one', 'Credit two', 'Credit three']);
    expect(at(0).slideIndex).toBe(0); expect(at(1).slideIndex).toBe(2);
    expect(at(-0.5).slideIndex).toBe(0); expect(at(Number.NaN).slideIndex).toBe(0);
  });
});

describe('V3 invalid artwork, video suppression and missing images', () => {
  test('non-https, private/loopback, credentialed, and malformed image URLs are rejected', () => {
    for (const bad of [
      'http://cdn.example.com/a.jpg', 'data:image/png;base64,AAAA', 'javascript:alert(1)', 'file:///etc/passwd',
      'https://bad url/x.jpg', 'https://', 'ftp://x/a.jpg', '//cdn.example.com/a.jpg', '',
      'https://user:pw@cdn.example.com/a.jpg', 'https://localhost/a.jpg', 'https://box.local/a.jpg',
      'https://api.internal/a.jpg', 'https://127.0.0.1/a.jpg', 'https://192.168.1.5/a.jpg',
      'https://10.0.0.1/a.jpg', 'https://[::1]/a.jpg', 'https://cdn.example.com/a\\b.jpg', 'https://cdn.example.com/a\n.jpg',
    ]) {
      const air = entry('a', { kind: 'page', state: 'on_air', title: 'Story', source: { ref: 'pub:/pub/texture/story', label: 'Story' } });
      const p = make({ sheet: sheetOf([air]), now: NOW, front: frontOf([item('/pub/texture/story', 'Story', { imageUrl: bad, imageAlt: 'Alt', imageCredit: 'Credit' })]) });
      expect(p.slides).toEqual([]); expect(p.slideCount).toBe(0); expect(p.slideUrl).toBe('');
    }
  });
  test('a YouTube video on air suppresses the story visual stage', () => {
    const v = { ...(videoEntry({ videoId: 'dQw4w9WgXcQ', title: 'A video', channel: 'A Channel', startSec: 0, estSeconds: 300 }) as Entry), state: 'on_air' as const, cites: [{ ref: 'pub:/pub/texture/one', role: 'subject' as const, label: 'One' }] };
    const front = frontOf([item('/pub/texture/one', 'One', { imageUrl: 'https://cdn.example.com/1.jpg', imageAlt: 'One alt', imageCredit: 'Credit one' })]);
    const p = make({ sheet: sheetOf([v]), now: NOW, front });
    expect(p.videoEmbedUrl).not.toBe('');
    expect(p.slides).toEqual([]); expect(p.slideCount).toBe(0); expect(p.slideUrl).toBe('');
  });
  test('missing images or no held front yield slideCount 0 and slideUrl ""', () => {
    const air = entry('a', { kind: 'page', state: 'on_air', title: 'Story', source: { ref: 'pub:/pub/texture/story', label: 'Story' } });
    const blank = make({ sheet: sheetOf([air]), now: NOW, front: frontOf([item('/pub/texture/story', 'Story')]) });
    expect(blank.slides).toEqual([]); expect(blank.slideCount).toBe(0); expect(blank.slideUrl).toBe('');
    const none = make({ sheet: sheetOf([air]), now: NOW });
    expect(none.slides).toEqual([]); expect(none.slideCount).toBe(0); expect(none.slideUrl).toBe('');
  });
});

describe('V4 contract shapes and stage', () => {
  const radio = src('radio.contract');
  const types = src('radio-types.contract');
  test('RadioSlide carries url, alt, credit, title and route; RadioPageInfo carries the slide fields', () => {
    expect(types).toMatch(/shape RadioSlide\n\s+url: string\n\s+alt: string\n\s+credit: string\n\s+title: string\n\s+route: string/);
    for (const f of ['slides: RadioSlide[]', 'slideIndex: number', 'slideUrl: string', 'slideAlt: string', 'slideCredit: string', 'slideCount: number']) {
      expect(types).toMatch(new RegExp(`shape RadioPageInfo[\\s\\S]*\\n  ${f.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}`));
    }
  });
  test('the on-air stage draws the whole uncropped photo and quiet metadata only when a story image exists', () => {
    expect(radio).toContain('if rp.onAir and rp.videoEmbedUrl == "" and rp.slideUrl != ""');
    expect(radio).toContain('testId="radio-visual-stage"');
    expect(radio).toContain('testId="radio-visual-meta"');
    expect(radio).toContain('testId="radio-visual-count"');
    // the story photo is shown whole (never cropped, never forced to 16:9) in a controlled-height box on a paper ground
    const stage = radio.split('\n').filter((l) => l.includes('testId="radio-visual-stage"'));
    expect(stage).toHaveLength(1);
    expect(stage[0]).toContain('image rp.slideUrl width="100%" height=240 max-height=320 object-fit="contain" aria-label=rp.slideAlt border-radius=0 animation=tIn(th.reducedMotion, 0) -exact-exit-animation=tOut(th.reducedMotion, 0)');
    expect(stage[0]).not.toContain('object-fit="cover"');
    expect(stage[0]).not.toContain('aspect-ratio=16/9');
    expect(radio).toMatch(/box width="100%" height=240 max-height=320 position="relative" z-index=0\n\s+Ground\(seed=rp\.slideUrl, tone="paper"\)\n\s+for visualKey in \[rp\.slideUrl\] key=visualKey/);
    expect(radio).toContain('use FieldGround, Ground from "./ground.contract"');
    expect(radio).toContain('text rp.slideCredit');
    expect(radio).toContain('`${rp.slideIndex + 1} / ${rp.slideCount}`');
    expect(radio).toContain('key=visualKey');
  });
});

describe('P1 P2 the Picture in Picture button and its note', () => {
  const radio = src('radio.contract');
  const members = src('members-radio.contract');
  test('P1 the button needs a picture on the stage or held for the player, or an open window', () => {
    expect(radio).toContain('if pips.supported and rp.videoEmbedUrl == "" and (pipOn or (rp.onAir and (rp.slideUrl != "" or rp.pipArt)))');
  });
  test('P1 pipArt is the player-held picture: true only when the facts say so, never for a video or an empty air', () => {
    const air = entry('a', { kind: 'episode', state: 'on_air', title: 'Episode' });
    expect(make({ sheet: sheetOf([air]), now: NOW }).pipArt).toBe(false);
    expect(make({ sheet: sheetOf([air]), now: NOW, pipArt: true }).pipArt).toBe(true);
    expect(make({ sheet: sheetOf([]), now: NOW, pipArt: true }).pipArt).toBe(false);
    const v = { ...(videoEntry({ videoId: 'dQw4w9WgXcQ', title: 'A video', channel: 'C', startSec: 0, estSeconds: 0 }) as Entry), state: 'on_air' as const };
    expect(make({ sheet: sheetOf([v]), now: NOW, pipArt: true }).pipArt).toBe(false);
    expect(radioPage({ ...EMPTY_FACTS, ready: true, onAir: true, sheet: JSON.stringify(sheetOf([air])), pipArt: true, at: NOW }).pipArt).toBe(true);
    expect(src('radio-types.contract')).toMatch(/\n  pipArt: bool\n/);
  });
  test('P2 the reason reaches the page, for the segment that asked, while the window is closed', () => {
    expect(members).toContain('derive pipAckNote = match pipm { case some(a) => a.message, case none => "" }');
    expect(members).toContain('derive pipNote = pipNoteFor == rp.title and pipLive == false ? (pipAckNote != "" ? pipAckNote : (pips.error != "" and pips.error != "failed" ? pips.error : "")) : ""');
    expect(members).toMatch(/action radioPipToggle\n\s+pipNoteFor = rp\.title\n\s+send pipm/);
    expect(radio).toContain('testId="radio-pip-notice"');
    expect(src('app.contract')).toMatch(/\n\s+pipNote\n/);
  });
});
