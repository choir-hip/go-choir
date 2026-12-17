// Radio copy without citation markers (citation-text.ts), failure list first:
//  C1  numeric citation marks come out: one, adjacent, space-separated, multi-digit, comma and range lists.
//  C2  punctuation-adjacent marks leave clean punctuation: before a full stop, comma, question mark, colon, semicolon, quote or bracket.
//  C3  mid-sentence marks leave one space (never two); already-stripped text with a space before punctuation is repaired.
//  C4  legitimate bracketed prose stays: [sic], [Editor's note], [Reuters], [...], [a], [2026], [for 2], [1.5], escaped markers; newlines and paragraphs stay.
//  C5  Markdown and HTML citation forms come out; ordinary Markdown links (including a numeric label) stay for the Markdown reader.
//  C6  projected expanded refs ([source 3: ...]) come out.
//  C7  stripping twice is the same as stripping once.
//  C8  storyWords/storyParagraphs read a paper bundle with citation marks as clean paragraphs.
//  C9  a desk segment and a held local story enter the run sheet clean, and their cites metadata is kept.
//  C10 reader Listen words (reader plain text with the mark already gone and its space left) are clean.
//  C11 end to end: the radio runtime hands the deck clean paragraphs, the remembered text is clean, the displayed on-air sentence is clean, and the reader follow still matches the page's spaced text.
import { describe, expect, test } from "bun:test";
import { stripCitations } from "./citation-text";
import { storyParagraphs, storyWords } from "./story-text";
import { entryFrom, type Incoming } from "./programme-model";
import { heldStory, paperStory } from "./runsheet-entries";
import { listenWords } from "./radio-bridge";
import { RadioRuntime, type Resolvers } from "./radio-runtime";
import type { DeckEvent, DeckItem, DeckOp, DeckPort, DeckState } from "./deck";
import { EMPTY_STATE } from "./deck-native";
import { digestOf, followOf, nowOf } from "./radio-follow";
import type { Entry } from "./runsheet-model";

const idle = async () => { for (let i = 0; i < 8; i++) await new Promise((r) => setTimeout(r, 0)); };

class FakeDeck implements DeckPort {
  current?: DeckItem; held: DeckItem[] = []; seq = 0; acked = 0; journal: DeckEvent[] = [];
  async state(): Promise<DeckState> {
    return { why: this.current ? 'playing' : 'empty', item: this.current?.id ?? '', block: 0, seconds: 0, duration: 0,
      place: { entry: '', digest: '', start: 0, length: 0, seconds: 0, total: 0 }, held: this.held.map((h) => h.id), seq: this.seq, acked: this.acked,
      journal: this.journal.filter((l) => l.seq > this.acked) };
  }
  async play(item: DeckItem): Promise<DeckState> {
    this.current = item; this.seq += 1;
    this.journal.push({ seq: this.seq, type: 'started', item: item.id, at: '2026-12-16T00:00:00Z', block: 0, seconds: 0, final: 0, rendered: false, end: '', command: '', reason: '' });
    return this.state();
  }
  async enqueue(item: DeckItem, at?: number): Promise<DeckState> {
    this.held = this.held.filter((h) => h.id !== item.id);
    if (at !== undefined && at >= 0 && at < this.held.length) this.held.splice(at);
    this.held.push(item);
    return this.state();
  }
  async act(_op: DeckOp, _value?: number): Promise<DeckState> { return this.state(); }
  async ack(seq: number): Promise<DeckState> { this.acked = Math.max(this.acked, seq); return this.state(); }
  async wipe(): Promise<DeckState> { this.current = undefined; this.held = []; this.journal = []; this.seq = 0; this.acked = 0; return this.state(); }
}

describe('stripCitations', () => {
  test('C1 numeric marks: single, adjacent, spaced, multi-digit, comma and range lists', () => {
    expect(stripCitations('Rates rose [1].')).toBe('Rates rose.');
    expect(stripCitations('Rates rose [1][2].')).toBe('Rates rose.');
    expect(stripCitations('Rates rose [1] [2].')).toBe('Rates rose.');
    expect(stripCitations('Sources [12] and [1, 2] and [1-3] and [1, 2-4].')).toBe('Sources and and and.');
    expect(stripCitations('Again [1,2].')).toBe('Again.');
    expect(stripCitations('Range [1–3] here.')).toBe('Range here.');
  });

  test('C2 punctuation-adjacent marks leave clean punctuation', () => {
    expect(stripCitations('signaled two more hikes in 2027 [1] [2].')).toBe('signaled two more hikes in 2027.');
    expect(stripCitations('above the 0.3% economists expected [4], core prices.')).toBe('above the 0.3% economists expected, core prices.');
    expect(stripCitations('force the Fed to raise rates again [5]?')).toBe('force the Fed to raise rates again?');
    expect(stripCitations('text [1]: more')).toBe('text: more');
    expect(stripCitations('done [2]; next [3]!')).toBe('done; next!');
    expect(stripCitations('She said "yes [1]."')).toBe('She said "yes."');
    expect(stripCitations('“word [1] [2].”')).toBe('“word.”');
    expect(stripCitations('(see [1])')).toBe('(see)');
    expect(stripCitations('text.[1]')).toBe('text.');
    expect(stripCitations('text [1].”')).toBe('text.”');
  });

  test('C3 mid-sentence marks leave one space, and text already stripped of its mark is repaired', () => {
    expect(stripCitations('word [1] next')).toBe('word next');
    expect(stripCitations('word [1]  next')).toBe('word next');
    expect(stripCitations('word\t[1]\tnext')).toBe('word next');
    expect(stripCitations('word [1]next')).toBe('word next');
    expect(stripCitations('word[1]next')).toBe('word next');
    expect(stripCitations('claim.[1]Next')).toBe('claim. Next');
    expect(stripCitations('…in 2027 .')).toBe('…in 2027.');
    expect(stripCitations('…above the 0.3% economists expected .')).toBe('…above the 0.3% economists expected.');
    expect(stripCitations('A Reuters post says the increase was unanimous .')).toBe('A Reuters post says the increase was unanimous.');
  });

  test('C4 legitimate bracketed prose and newlines are preserved', () => {
    expect(stripCitations('[sic] [Editor\'s note] [Reuters] [...] [a] [2026] [for 2] [1.5]')).toBe('[sic] [Editor\'s note] [Reuters] [...] [a] [2026] [for 2] [1.5]');
    expect(stripCitations('escaped \\[1] stays')).toBe('escaped \\[1] stays');
    expect(stripCitations('line one [1].\n\nline two [2].\n\nline three.')).toBe('line one.\n\nline two.\n\nline three.');
    expect(stripCitations('  spaced [1] line  \r\n\r\nnext [2] line')).toBe('spaced line\r\n\r\nnext line');
    expect(stripCitations('a [1]\n\n[2]\n\nb')).toBe('a\n\nb');
    // Leading curly apostrophes in contractions/decades must never have their preceding space eaten (B1)
    expect(stripCitations('the ’90s were big')).toBe('the ’90s were big');
    expect(stripCitations('in the ’24 election')).toBe('in the ’24 election');
    expect(stripCitations('rock ’n’ roll')).toBe('rock ’n’ roll');
  });

  test('C4b long whitespace runs stay linear-time (no quadratic backtracking)', () => {
    const spaces = ' '.repeat(50_000);
    const t0 = performance.now();
    const out = stripCitations(`start${spaces}[1]${spaces}end.`);
    const elapsed = performance.now() - t0;
    expect(out).toBe('start end.');
    expect(elapsed).toBeLessThan(200);
  });

  test('C5 Markdown and HTML citation forms come out; normal Markdown links stay', () => {
    expect(stripCitations('Claim.[^1] Next.')).toBe('Claim. Next.');
    expect(stripCitations('Claim [^source_note]. Next.')).toBe('Claim. Next.');
    expect(stripCitations('See [the report](source:https://example.test/x) now.')).toBe('See now.');
    expect(stripCitations('Read [1](cite:a1) now.')).toBe('Read now.');
    expect(stripCitations('Read [the source](cite:a1) now.')).toBe('Read now.');
    expect(stripCitations('x <sup>[1]</sup> y')).toBe('x y');
    expect(stripCitations('x <sup class="fn"><a href="#fn1">[2]</a></sup>.')).toBe('x.');
    expect(stripCitations('x <sup>5</sup> y')).toBe('x y');
    expect(stripCitations('x <sup>th</sup> y')).toBe('x <sup>th</sup> y');
    expect(stripCitations('See [the record](https://example.test/x) and [1](https://example.test/2).')).toBe('See [the record](https://example.test/x) and [1](https://example.test/2).');
  });

  test('C6 projected expanded refs come out', () => {
    expect(stripCitations('Word [source 3: Federal Reserve statement].')).toBe('Word.');
    expect(stripCitations('Word [Source 1: A] and [source: wiki].')).toBe('Word and.');
  });

  test('C7 stripping twice is the same as stripping once', () => {
    const s = '…in 2027 [1] [2]. expected [4], core [1-3] <sup>[5]</sup> [source 1: T].';
    const once = stripCitations(s);
    expect(stripCitations(once)).toBe(once);
  });
});

describe('story and sheet boundaries', () => {
  test('C8 storyWords/storyParagraphs read a paper bundle with citation marks as clean paragraphs', () => {
    const raw = JSON.stringify({
      publication: { id: 'p', title: 'Rates' },
      payload: { revision: 1, text: '# Rates\n\nThe Fed signaled two more hikes in 2027 [1] [2]. Economists expected [4], core prices [5].\n\nA second paragraph [6].' },
    });
    expect(storyWords(raw)).toEqual({ title: 'Rates', paragraphs: ['Rates', 'The Fed signaled two more hikes in 2027. Economists expected, core prices.', 'A second paragraph.'] });
    expect(storyParagraphs('See [the record](https://example.test/x) and [1].')).toEqual(['See the record and.']);
  });

  test('C9 a desk segment and a held local story enter the run sheet clean, and their cites metadata is kept', () => {
    const seg: Incoming = { stretch_id: 'st', segment_id: 'st/1', kind: 'story', title: 'Rates', text: 'Rates rose [1] [2]. Expected [4], more [5].', cites: [{ ref: 'pub:a@v2', role: 'subject', label: 'A' }] };
    const e = entryFrom(seg, { clip: () => undefined, take: () => undefined });
    expect(e?.text).toBe('Rates rose. Expected, more.');
    expect(e?.cites).toEqual([{ ref: 'pub:a@v2', role: 'subject', label: 'A' }]);
    const h = heldStory('s-1', 'Rates', 'In 2027 [1].\n\nNext [2].', 'pub:/a');
    expect(h.text).toBe('In 2027.\n\nNext.');
    expect(h.est_seconds).toBeGreaterThan(0);
  });

  test('C10 reader Listen words are clean, including the space left before punctuation', () => {
    expect(listenWords('', 'The Fed signaled two more hikes in 2027 .\n\nEconomists expected, core prices [1] [2].')).toEqual({
      title: '', paragraphs: ['The Fed signaled two more hikes in 2027.', 'Economists expected, core prices.'],
    });
    expect(listenWords('Rates', 'The Fed signaled two more hikes in 2027 [1] [2].')).toEqual({
      title: 'Rates', paragraphs: ['Rates', 'The Fed signaled two more hikes in 2027.'],
    });
  });
});

describe('radio runtime and display end to end', () => {
  test('C11 the deck, the remembered text and the on-air sentence are clean; cites stay; the reader follow still matches', async () => {
    const deck = new FakeDeck();
    const resolvers: Partial<Resolvers> = {
      story: async () => storyWords(JSON.stringify({ publication: { id: 'p', title: 'Rates' }, payload: { revision: 1, text: 'The Fed signaled two more hikes in 2027 [1] [2]. Economists expected [4], core prices [5].' } })),
    };
    const rt = new RadioRuntime({ deck, resolvers });
    // one desk entry whose text still carried marks (a sheet written before the fix)
    const entry: Entry = { id: 'e1', kind: 'story', placed_by: 'desk', state: 'ahead', title: 'Rates', text: 'Signaled two more hikes in 2027 [1] [2]. Expected [4], core prices [5].', est_seconds: 10, revision: 0, cites: [{ ref: 'pub:rates@v2', role: 'subject', label: 'Rates' }] };
    rt.play(entry);
    await idle();
    expect(deck.current).toMatchObject({ id: 'e1', kind: 'speech', paragraphs: 'Signaled two more hikes in 2027. Expected, core prices.' });
    expect(rt.handed('e1')).toEqual({ id: 'e1', text: 'Signaled two more hikes in 2027. Expected, core prices.' });
    expect(rt.store.entry('e1')?.cites).toEqual([{ ref: 'pub:rates@v2', role: 'subject', label: 'Rates' }]);

    const text = rt.handed('e1').text;
    const ds = { ...EMPTY_STATE, why: 'playing', item: 'e1', place: { entry: 'e1', digest: digestOf(text), start: 0, length: text.length, seconds: 0, total: 0 } };
    const air = { id: 'e1', address: '', handedId: 'e1', handedText: text, title: 'Rates', audio: false };
    expect(nowOf(ds, air).sentence).toBe('Signaled two more hikes in 2027.');
    const secondAt = text.indexOf('Expected');
    const ds2 = { ...EMPTY_STATE, why: 'playing', item: 'e1', place: { entry: 'e1', digest: digestOf(text), start: secondAt, length: text.length - secondAt, seconds: 0, total: 0 } };
    expect(nowOf(ds2, air).sentence).toBe('Expected, core prices.');

    // a paper story resolved through the story bundle path is clean at the deck too
    deck.current = undefined;
    rt.play(paperStory('rates', 'Rates'));
    await idle();
    expect(deck.current?.paragraphs).toBe('The Fed signaled two more hikes in 2027. Economists expected, core prices.');

    // the reader follow still matches a page block whose citation removal left the space before '.'
    const entryText = 'Signaled two more hikes in 2027. Expected, core.';
    const fds = { ...EMPTY_STATE, why: 'playing', item: 'e1', place: { entry: 'e1', digest: digestOf(entryText), start: 0, length: entryText.length, seconds: 0, total: 0 } };
    const fair = { id: 'e1', address: 'pub:/rates', handedId: 'e1', handedText: entryText };
    expect(followOf(fds, fair, 'pub:/rates', 'b1', 'Signaled two more hikes in 2027 . Expected, core.')).toEqual({ address: 'pub:/rates', blockId: 'b1', sentence: 0 });
    // and reader follow still matches contractions with leading curly apostrophe and closing curly quotes
    const nineties = 'The ’90s were big “indeed.”';
    const nds = { ...EMPTY_STATE, why: 'playing', item: 'e1', place: { entry: 'e1', digest: digestOf(nineties), start: 0, length: nineties.length, seconds: 0, total: 0 } };
    const nair = { id: 'e1', address: 'pub:/rates', handedId: 'e1', handedText: nineties };
    expect(followOf(nds, nair, 'pub:/rates', 'b2', 'The ’90s were big “indeed .”')).toEqual({ address: 'pub:/rates', blockId: 'b2', sentence: 0 });
  });
});
