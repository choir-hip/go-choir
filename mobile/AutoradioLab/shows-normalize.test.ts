// Show normalization (shows-normalize.ts): a YouTube video is matched against the podcast episodes the phone already holds in memory (podcast.ts `cachedCandidates`), so the video can
// fall back to the same show's RSS audio while the phone is locked. Pure shared Exact code: no network, no clock, no file.
// Failure list, written before the code:
//  N1 titles normalize: lowercase, no punctuation, no `Ep. 123:` / `Episode 12 -` / `#123` prefix, no trailing `| Channel` / ` - Channel`; an empty or non-string title is "".
//  N2 an exact match (the same show, the same episode title) answers { url, title, show, episodeId } of the podcast episode, not of the video.
//  N3 a channel that is not the show (neither equal after normalizing nor 0.6 token overlap) never matches, however alike the episode title.
//  N4 the show matches by high token overlap (>= 0.6): "The Daily Show Podcast" is "The Daily Show"; "Daily" alone is not "The Daily Show Weekly Roundup".
//  N5 the episode title matches by token Jaccard >= 0.65 (a YouTube title with the channel suffix and `#12` still matches), never below it.
//  N6 when both sides have a date, they must be within 72 hours; one side with no date is allowed on title+show alone.
//  N7 an unplayable or url-less candidate is never an answer; the best Jaccard wins, ties keep the first candidate.
//  N8 nothing in, nothing out: empty lists, an empty video title and garbage never throw and answer null; a one-word title only matches when it is the whole normalized title (>= 6 characters).
import { describe, expect, test } from 'bun:test';
import { findAudioTwin, normalizeTitle, jaccard, type PodcastCandidate } from './shows-normalize.ts';

const ep = (o: Partial<PodcastCandidate> = {}): PodcastCandidate => ({ show: 'The Daily Show', title: 'Why the budget fight is not over', publishedAt: '2026-12-18T09:00:00Z', url: 'https://cdn.example.com/a.mp3', episodeId: 'pod:feed/ep1', playable: true, ...o });

describe('N1 titles', () => {
  test('lowercase, no punctuation, no episode prefix, no channel suffix', () => {
    expect(normalizeTitle('Ep. 123: The Budget Fight!')).toBe('the budget fight');
    expect(normalizeTitle('Episode 12 - The Budget Fight')).toBe('the budget fight');
    expect(normalizeTitle('#123 The Budget Fight')).toBe('the budget fight');
    expect(normalizeTitle('The Budget Fight | The Daily Show')).toBe('the budget fight');
    expect(normalizeTitle('  The   Budget, Fight?  ')).toBe('the budget fight');
  });
  test('nothing in, nothing out', () => {
    expect(normalizeTitle('')).toBe(''); expect(normalizeTitle(undefined as never)).toBe(''); expect(normalizeTitle(42 as never)).toBe('');
  });
  test('the overlap measures', () => {
    expect(jaccard('a b c', 'a b c')).toBe(1); expect(jaccard('a b', 'c d')).toBe(0); expect(jaccard('', 'a')).toBe(0);
    expect(jaccard('the daily show', 'the daily show podcast')).toBeCloseTo(0.75, 5);     // three of four words
  });
});

describe('N2 the twin', () => {
  test('an exact match answers the podcast episode', () => {
    const t = findAudioTwin({ title: 'Why the budget fight is not over', channel: 'The Daily Show', publishedAt: '2026-12-18T12:00:00Z' }, [ep()]);
    expect(t).toEqual({ url: 'https://cdn.example.com/a.mp3', title: 'Why the budget fight is not over', show: 'The Daily Show', episodeId: 'pod:feed/ep1' });
  });
  test('a video with a channel suffix and an episode number still matches', () => {
    const t = findAudioTwin({ title: 'Ep. 42: Why the budget fight is not over | The Daily Show', channel: 'The Daily Show', publishedAt: '2026-12-18T10:00:00Z' }, [ep()]);
    expect(t?.url).toBe('https://cdn.example.com/a.mp3');
  });
});

describe('N3 N4 the show', () => {
  test('another channel never matches', () => {
    expect(findAudioTwin({ title: 'Why the budget fight is not over', channel: 'Cooking With Joy' }, [ep()])).toBeNull();
  });
  test('high token overlap is the same show; a weak one is not', () => {
    expect(findAudioTwin({ title: 'Why the budget fight is not over', channel: 'The Daily Show Podcast' }, [ep()])).not.toBeNull();
    expect(findAudioTwin({ title: 'Why the budget fight is not over', channel: 'Daily' }, [ep({ show: 'The Daily Show Weekly Roundup' })])).toBeNull();
  });
});

describe('N5 N6 the episode and the date', () => {
  test('the Jaccard bar is 0.65', () => {
    const near = ep({ title: 'one two three four five six' });
    expect(findAudioTwin({ title: 'one two three four five six seven', channel: 'The Daily Show' }, [near])).not.toBeNull();       // 6/7 = 0.857
    expect(findAudioTwin({ title: 'one two three four seven eight nine', channel: 'The Daily Show' }, [near])).toBeNull();         // 4/9 = 0.44
  });
  test('both dated: within 72 hours; beyond that, no', () => {
    const v = { title: 'Why the budget fight is not over', channel: 'The Daily Show' };
    expect(findAudioTwin({ ...v, publishedAt: '2026-12-20T08:00:00Z' }, [ep()])).not.toBeNull();       // 47 h
    expect(findAudioTwin({ ...v, publishedAt: '2026-12-23T10:00:00Z' }, [ep()])).toBeNull();           // 121 h
  });
  test('one side with no date is allowed on title and show alone', () => {
    expect(findAudioTwin({ title: 'Why the budget fight is not over', channel: 'The Daily Show' }, [ep()])).not.toBeNull();
    expect(findAudioTwin({ title: 'Why the budget fight is not over', channel: 'The Daily Show', publishedAt: '2026-12-18T10:00:00Z' }, [ep({ publishedAt: undefined })])).not.toBeNull();
    expect(findAudioTwin({ title: 'Why the budget fight is not over', channel: 'The Daily Show', publishedAt: 'not a date' }, [ep()])).not.toBeNull();
  });
  test('a numeric (ms) publish time on the podcast side is read', () => {
    expect(findAudioTwin({ title: 'Why the budget fight is not over', channel: 'The Daily Show', publishedAt: '2026-12-18T10:00:00Z' }, [ep({ publishedAt: Date.parse('2026-12-18T09:00:00Z') })])).not.toBeNull();
    expect(findAudioTwin({ title: 'Why the budget fight is not over', channel: 'The Daily Show', publishedAt: '2026-12-28T10:00:00Z' }, [ep({ publishedAt: Date.parse('2026-12-18T09:00:00Z') })])).toBeNull();
  });
});

describe('N7 N8 the choice and the refusals', () => {
  test('a candidate with no audio is never the answer; the best wins; a tie keeps the first', () => {
    const v = { title: 'one two three four five six', channel: 'The Daily Show' };
    const a = ep({ title: 'one two three four five six', url: '', episodeId: 'x' });
    const b = ep({ title: 'one two three four five', url: 'https://cdn.example.com/b.mp3', episodeId: 'b' });         // 5/6
    const c = ep({ title: 'one two three four five six', url: 'https://cdn.example.com/c.mp3', episodeId: 'c' });
    const d = ep({ title: 'one two three four five six', url: 'https://cdn.example.com/d.mp3', episodeId: 'd' });
    expect(findAudioTwin(v, [a, b, c, d])?.episodeId).toBe('c');
    expect(findAudioTwin(v, [ep({ playable: false })])).toBeNull();
    expect(findAudioTwin(v, [ep({ url: 'http://cdn.example.com/plain.mp3', title: 'one two three four five six' })])).toBeNull();      // audio is https only
  });
  test('nothing in, nothing out', () => {
    expect(findAudioTwin({ title: 'x', channel: 'y' }, [])).toBeNull();
    expect(findAudioTwin({ title: '', channel: 'The Daily Show' }, [ep()])).toBeNull();
    expect(findAudioTwin({ title: 'Why the budget fight is not over', channel: '' }, [ep()])).toBeNull();
    expect(findAudioTwin(null as never, [ep()])).toBeNull();
    expect(findAudioTwin({ title: 'a', channel: 'b' }, null as never)).toBeNull();
    expect(findAudioTwin({ title: 'x'.repeat(100000), channel: 'y' }, [ep()])).toBeNull();
  });
  test('a one-word title matches only when it is the whole title and long enough', () => {
    expect(findAudioTwin({ title: 'Intro', channel: 'The Daily Show' }, [ep({ title: 'Intro' })])).toBeNull();                 // too short to be a name
    expect(findAudioTwin({ title: 'Retrospective', channel: 'The Daily Show' }, [ep({ title: 'Retrospective' })])).not.toBeNull();
    expect(findAudioTwin({ title: 'Retrospective', channel: 'The Daily Show' }, [ep({ title: 'Retrospective of the year' })])).toBeNull();
  });
});
