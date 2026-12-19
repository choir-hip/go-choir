// Universal Radio Picture-in-Picture: the shared visual plan. Failure list written before the code:
//  P1  a public deck item resolves every field of the plan: entryId, generation, revision, title, subtitle,
//      kind, artworkUrl/Alt/Credit, caption, privacy and the five palette hexes.
//  P2  private segments (mail, notebook, imported/document, an unpublished take, or an explicit private flag)
//      have privacy "private", a generic title (Mail / Notebook / Document / Take), generic Color Field art
//      only, and NEVER leak body text, transcript, private URLs, artwork alt/credit or a caption.
//  P3  a published take is public and may carry its attached artwork and caption.
//  P4  Seam 2 artwork (image_url / image_alt / image_provenance) is consumed only when it is an https URL;
//      javascript:, file:, data:, http:, credentials, localhost, private IPv4/IPv6, .local and .internal hosts
//      are refused and fall back to the typographic Rothko Color Field slide (empty artwork fields).
//  P5  pip-plan.ts is pure: it never calls EnsureImage, fetches, reads a clock or calls native code.
//  P6  captions are clamped to two concise high-contrast lines; control/zero-width/bidi characters are stripped;
//      the plan's caption is those lines joined by a newline.
//  P7  palette hexes resolve from a Color Field theme (paper, paper2, fg/ink, accent, underpaintingGlow/glow);
//      invalid hex or a low-contrast ink/paper pair falls back to the Rothko Triad palette.
//  P8  titles/subtitles clean control characters; a URL-like or id-like title never becomes the plan title.
//  P9  numbers and flags are normalised (finite, non-negative; playing bool), and the input is not mutated.
//  P10 resolving the same input twice is deterministic and uses no wall clock.
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import {
  DEFAULT_PIP_PALETTE, clampCaption, paletteOf, resolvePiPPlan, safeArtworkURL, isPrivateSegment,
} from './pip-plan.ts';
import { takePublished, radioPiPToggle } from './pip-bridge.ts';
import { EMPTY_PIP_STATE, readPiPState, setPiPPortForTest } from './pip-native.ts';
import { readAloud, filesAudio, heldStory, paperStory, webPage, audio as audioEntry } from './runsheet-entries.ts';

const THEME = {
  paper: '#3A070B', paper2: '#560D13', fg: '#F4ECE2', accent: '#27B2AA', underpaintingGlow: '#DFAC54',
};

describe('P1 public deck item plan', () => {
  test('resolves every visual field from the deck item, attachment and theme', () => {
    const plan = resolvePiPPlan({
      entry: {
        id: 'e-1', kind: 'story', segment: 'story', revision: 7, generation: 3,
        sourceRef: 'pub:harbour-1',
        title: 'The harbour barrier', show: 'Harbour Ledger',
        image_url: 'https://img.example.com/harbour.jpg', image_alt: 'Boats at dawn',
        image_provenance: { attribution: 'Harbour Ledger', creator: 'A. Painter' },
        caption: 'The barrier passes at dawn.',
      },
      seconds: 42, duration: 180, playing: true, theme: THEME,
    });
    expect(plan.entryId).toBe('e-1');
    expect(plan.generation).toBe(3);
    expect(plan.revision).toBe(7);
    expect(plan.title).toBe('The harbour barrier');
    expect(plan.subtitle).toBe('Harbour Ledger');
    expect(plan.kind).toBe('story');
    expect(plan.artworkUrl).toBe('https://img.example.com/harbour.jpg');
    expect(plan.artworkAlt).toBe('Boats at dawn');
    expect(plan.artworkCredit).toBe('Harbour Ledger');
    expect(plan.caption).toBe('The barrier passes at dawn.');
    expect(plan.privacy).toBe('public');
    expect(plan.paper).toBe('#3A070B');
    expect(plan.paper2).toBe('#560D13');
    expect(plan.ink).toBe('#F4ECE2');
    expect(plan.accent).toBe('#27B2AA');
    expect(plan.glow).toBe('#DFAC54');
    expect(plan.playing).toBe(true);
    expect(plan.seconds).toBe(42);
    expect(plan.duration).toBe(180);
  });

  test('a plain item with no artwork still has a typographic Color Field plan', () => {
    const plan = resolvePiPPlan({ entry: { id: 's1', kind: 'story', sourceRef: 'pub:harbour-1', title: 'Title', text: 'Words.' }, theme: THEME });
    expect(plan.artworkUrl).toBe('');
    expect(plan.artworkAlt).toBe('');
    expect(plan.artworkCredit).toBe('');
    expect(plan.privacy).toBe('public');
    expect(plan.title).toBe('Title');
    expect(plan.paper).toBe('#3A070B');
  });
});

describe('P2 private segments never leak', () => {
  const privateEntries = [
    ['mail', { id: 'm1', kind: 'mail', segment: 'mail', title: 'Re: salary review', show: 'Inbox', text: 'private body', caption: 'private caption', artworkUrl: 'https://secret.example.com/a.jpg', image_url: 'https://secret.example.com/b.jpg' }, 'Mail'],
    ['notebook', { id: 'n1', kind: 'notebook', segment: 'notebook', title: 'My notebook', text: 'what I told the paper', caption: 'private', image_url: 'https://secret.example.com/n.jpg' }, 'Notebook'],
    ['imported', { id: 'i1', kind: 'imported', segment: 'imported', title: 'Passport scan', text: 'id number', image_url: 'https://secret.example.com/i.jpg' }, 'Document'],
    ['document', { id: 'd1', kind: 'document', segment: 'story', title: 'Personal notes', text: 'private', image_url: 'https://secret.example.com/d.jpg' }, 'Document'],
    ['take-unpublished', { id: 't1', kind: 'take', segment: 'story', title: 'A private draft', caption: 'spoken words', image_url: 'https://secret.example.com/t.jpg' }, 'Take'],
  ] as const;
  for (const [name, entry, generic] of privateEntries) {
    test(`${name} is private, generic and empty of content`, () => {
      expect(isPrivateSegment(entry.kind, { segment: (entry as { segment?: string }).segment })).toBe(true);
      const plan = resolvePiPPlan({ entry: entry as never, theme: THEME });
      expect(plan.privacy).toBe('private');
      expect(plan.title).toBe(generic);
      expect(plan.subtitle).toBe('');
      expect(plan.artworkUrl).toBe('');
      expect(plan.artworkAlt).toBe('');
      expect(plan.artworkCredit).toBe('');
      expect(plan.caption).toBe('');
      expect(plan.lines).toEqual([]);
      const json = JSON.stringify(plan);
      expect(json).not.toContain('secret.example.com');
      expect(json).not.toContain('private body');
      expect(json).not.toContain('private caption');
      expect(json).not.toContain('what I told the paper');
      expect(json).not.toContain('Passport scan');
      expect(json).not.toContain('Personal notes');
      expect(json).not.toContain('A private draft');
      expect(json).not.toContain('spoken words');
      expect(json).not.toContain('id number');
    });
  }
  test('an explicit private flag wins even for a public-looking story', () => {
    const plan = resolvePiPPlan({ entry: { id: 'x', kind: 'story', title: 'Secret', text: 'hidden', privacy: 'private', image_url: 'https://img.example.com/x.jpg' }, theme: THEME });
    expect(plan.privacy).toBe('private');
    expect(plan.title).not.toBe('Secret');
    expect(plan.artworkUrl).toBe('');
    expect(JSON.stringify(plan)).not.toContain('hidden');
  });
});

describe('P2b source.ref fail-closed privacy on real runsheet entries', () => {
  const inputOf = (e: { id: string; kind: string; title: string; source?: { ref?: string }; text?: string }, extra: Record<string, unknown> = {}) => ({
    entry: { id: e.id, kind: e.kind, segment: e.kind, title: e.title, sourceRef: e.source?.ref ?? '', caption: e.text ?? '', ...extra },
    theme: THEME,
  });
  test('real readAloud, filesAudio and heldStory private refs resolve private with no content', () => {
    const cases = [
      ['readAloud notebook', readAloud('notebook:abc', 'Secret notebook title'), 'Notebook'],
      ['readAloud imported', readAloud('imported:abc', 'Secret imported title'), 'Document'],
      ['readAloud file', readAloud('file:/secret.pdf', 'Secret file title'), 'Document'],
      ['readAloud doc', readAloud('doc:abc', 'Secret doc title'), 'Document'],
      ['readAloud mail', readAloud('mail:abc', 'Secret mail subject'), 'Mail'],
      ['filesAudio file', filesAudio('file:/secret.m4a', 'Private voice memo'), 'Podcast'],
      ['heldStory notebook', heldStory('s-1', 'Private held story', 'secret body', 'notebook:held'), 'Notebook'],
      ['heldStory unknown ref', heldStory('s-2', 'Private held story 2', 'secret body', 'secret:hidden'), 'Story'],
    ] as const;
    for (const [name, entry, generic] of cases) {
      const plan = resolvePiPPlan(inputOf(entry as never, { text: 'secret body', sentence: 'secret body', image_url: 'https://secret.example.com/x.jpg', image_alt: 'secret alt' }) as never);
      expect(plan.privacy, name).toBe('private');
      expect(plan.title, name).toBe(generic);
      expect(plan.subtitle, name).toBe('');
      expect(plan.artworkUrl, name).toBe('');
      expect(plan.artworkAlt, name).toBe('');
      expect(plan.artworkCredit, name).toBe('');
      expect(plan.caption, name).toBe('');
      expect(plan.lines, name).toEqual([]);
      const json = JSON.stringify(plan);
      for (const secret of ['Secret', 'Private', 'secret', 'notebook:', 'file:', 'doc:', 'mail:', 'secret.example.com'])
        expect(json, `${name}: ${secret}`).not.toContain(secret);
    }
  });
  test('real public paper, web, podcast episode, clip and podcast refs stay public', () => {
    const publicEntries = [
      ['paper', paperStory('harbour-1', 'The harbour barrier')],
      ['web', webPage('https://example.com/story', 'Web story')],
      ['episode', audioEntry({ url: 'https://cdn.example.com/ep.mp3', title: 'Episode title', show: 'Show', episode_id: 'ep1' })],
      ['clip', audioEntry({ url: 'https://cdn.example.com/c.mp3', title: 'Clip title', show: 'Show', start: 1, end: 9 }, 'clip-1')],
    ] as const;
    for (const [name, entry] of publicEntries) {
      const plan = resolvePiPPlan(inputOf(entry as never, { title: entry.title, caption: 'Public sentence.' }) as never);
      expect(plan.privacy, name).toBe('public');
      expect(plan.title, name).toBe(entry.title);
      expect(plan.caption, name).toBe('Public sentence.');
    }
    const pod = resolvePiPPlan({ entry: { id: 'p1', kind: 'episode', sourceRef: 'podcast:feed/guid', title: 'Podcast episode', caption: 'Spoken.' }, theme: THEME });
    expect(pod.privacy).toBe('public');
    expect(pod.title).toBe('Podcast episode');
    expect(pod.caption).toBe('Spoken.');
  });
  test('continuity opening/transition stay public without user sourceRef, but private refs fail closed', () => {
    for (const kind of ['opening', 'transition']) {
      const neutral = resolvePiPPlan({ entry: { id: '', kind, title: '', caption: '' }, theme: THEME });
      expect(neutral.privacy, kind).toBe('public');
      expect(neutral.title, kind).toBe('Autoradio');
      const privateOne = resolvePiPPlan({ entry: { id: '', kind, title: 'Private', sourceRef: 'notebook:abc', caption: 'secret' }, theme: THEME });
      expect(privateOne.privacy, kind).toBe('private');
      expect(privateOne.caption, kind).toBe('');
    }
  });
  test('unknown, empty, private-prefix and unpublished refs fail closed for content kinds', () => {
    for (const kind of ['story', 'page', 'clip', 'episode']) {
      for (const ref of ['', 'notebook:abc', 'imported:abc', 'file:/x', 'doc:abc', 'mail:abc', 'take:abc', 'unknown:abc', 'texture:abc']) {
        const plan = resolvePiPPlan({ entry: { id: 'e', kind, sourceRef: ref, title: 'Visible title', caption: 'Visible caption', image_url: 'https://img.example.com/a.jpg' }, theme: THEME });
        expect(plan.privacy, `${kind}|${ref}`).toBe('private');
        expect(plan.title, `${kind}|${ref}`).not.toContain('Visible');
        expect(plan.caption, `${kind}|${ref}`).toBe('');
        expect(plan.artworkUrl, `${kind}|${ref}`).toBe('');
      }
    }
  });
});

describe('P3 published take', () => {
  test('is public and may carry its artwork and caption', () => {
    const plan = resolvePiPPlan({
      entry: { id: 't2', kind: 'take', published: true, title: 'A take', show: 'voice-1234', text: 'transcript', caption: 'One line.',
        image_url: 'https://img.example.com/take.jpg', image_alt: 'A painted take' },
      theme: THEME,
    });
    expect(plan.privacy).toBe('public');
    expect(plan.title).toBe('A take');
    expect(plan.artworkUrl).toBe('https://img.example.com/take.jpg');
    expect(plan.artworkAlt).toBe('A painted take');
    expect(plan.caption).toBe('One line.');
  });

  test('P3-fail-closed an unlisted or unpublished take defaults to private with generic title/art and zero transcript text', () => {
    const entry = {
      id: 't-private', kind: 'take', segment: 'story', title: 'Private draft about my salary', show: 'Maya',
      sourceRef: 'take:t-private', caption: 'secret transcript words', image_url: 'https://img.example.com/secret.jpg',
      image_alt: 'secret alt', image_provenance: { attribution: 'Secret credit' }, text: 'secret transcript words',
    };
    const cases = [
      ['unlisted (no take record)', {}, undefined],
      ['unpublished record (publishedAt null)', {}, { publishedAt: null, transcript: 'secret transcript words' }],
      ['explicit published:false even with a record', { published: false }, { publishedAt: 1700000000000, transcript: 'secret transcript words' }],
    ] as const;
    for (const [name, raw, take] of cases) {
      const published = takePublished(raw, take);
      expect(published, name).toBe(false);
      const plan = resolvePiPPlan({ entry: { ...entry, published } as never, theme: THEME });
      expect(plan.privacy, name).toBe('private');
      expect(plan.title, name).toBe('Take');
      expect(plan.subtitle, name).toBe('');
      expect(plan.artworkUrl, name).toBe('');
      expect(plan.artworkAlt, name).toBe('');
      expect(plan.artworkCredit, name).toBe('');
      expect(plan.caption, name).toBe('');
      expect(plan.lines, name).toEqual([]);
      const json = JSON.stringify(plan);
      for (const secret of ['secret transcript words', 'Private draft about my salary', 'Maya', 'img.example.com', 'secret alt', 'Secret credit'])
        expect(json, `${name}: ${secret}`).not.toContain(secret);
    }
    expect(takePublished({}, { publishedAt: 1700000000000 })).toBe(true);
    expect(takePublished({ published: true }, undefined)).toBe(true);
    const publicPlan = resolvePiPPlan({ entry: { ...entry, published: takePublished({}, { publishedAt: 1700000000000 }) } as never, theme: THEME });
    expect(publicPlan.privacy).toBe('public');
    // And the bridge path itself resolves publication through the fail-closed helper, never from the take: ref alone.
    const bridge = readFileSync(new URL('./pip-bridge.ts', import.meta.url), 'utf8');
    expect(bridge).toContain('takePublished(raw, take)');
    expect(bridge).not.toContain('typeof raw.published');
    expect(bridge).not.toContain("? raw.published : sourceRef.startsWith('take:')");
  });
});

describe('P4 artwork URL validation', () => {
  test('https with a public host is accepted', () => {
    expect(safeArtworkURL('https://img.example.com/a.jpg')).toBe('https://img.example.com/a.jpg');
    expect(safeArtworkURL(' https://img.example.com/a.jpg ')).toBe('https://img.example.com/a.jpg');
    expect(safeArtworkURL('HTTPS://IMG.EXAMPLE.COM/A.JPG')).toBe('https://img.example.com/A.JPG');
    expect(safeArtworkURL('https://93.184.216.34/a.jpg')).toBe('https://93.184.216.34/a.jpg');
    expect(safeArtworkURL('https://[2606:4700:4700::1111]/a.jpg')).toBe('https://[2606:4700:4700::1111]/a.jpg');
  });
  test('bad schemes, credentials, whitespace and private hosts are refused', () => {
    const bad = [
      '', 'javascript:alert(1)', 'file:///etc/passwd', 'data:image/png;base64,AAAA', 'http://img.example.com/a.jpg',
      'ftp://img.example.com/a.jpg', '//img.example.com/a.jpg', 'img.example.com/a.jpg',
      'https://user:pass@img.example.com/a.jpg', 'https://img.example.com/a b.jpg',
      'https://localhost/a.jpg', 'https://foo.localhost/a.jpg', 'https://printer.local/a.jpg', 'https://api.internal/a.jpg',
      'https://127.0.0.1/a.jpg', 'https://10.0.0.1/a.jpg', 'https://192.168.1.5/a.jpg', 'https://172.16.0.1/a.jpg',
      'https://172.31.255.255/a.jpg', 'https://169.254.1.1/a.jpg', 'https://0.0.0.0/a.jpg',
      'https://[::1]/a.jpg', 'https://[fe80::1]/a.jpg', 'https://[fc00::1]/a.jpg', 'https://[fd12::1]/a.jpg',
      'https://[::ffff:127.0.0.1]/a', 'https://[::ffff:7f00:1]/a', 'https://[::ffff:a9fe:a9fe]/a', 'https://[::ffff:c0a8:1]/a',
      'https://[::7f00:1]/a', 'https://[64:ff9b::7f00:1]/a', 'https://[64:ff9b:1::1]/a', 'https://[fec0::1]/a',
      'https://[2002:7f00:1::]/a', 'https://[2001:0:4136:e378:8000:63bf:3fff:fdd2]/a', 'https://[2001:db8::1]/a',
      'https://[100::1]/a', 'https://[::]/a', 'https://[ff02::1]/a',
      'https://2130706433/a', 'https://0x7f000001/a', 'https://0177.0.0.1/a', 'https://127.1/a', 'https://100.64.0.1/a',
      'https://198.51.100.1/a', 'https://203.0.113.1/a', 'https://240.0.0.1/a',
      'https:///a.jpg', 'https://img.example.com/' + 'a'.repeat(2050),
    ];
    for (const url of bad) expect(safeArtworkURL(url)).toBe('');
  });
  test('an unsafe attachment leaves the plan without artwork', () => {
    const plan = resolvePiPPlan({ entry: { id: 'e', kind: 'story', sourceRef: 'pub:x', title: 'T', image_url: 'file:///secret.jpg', image_alt: 'alt' }, theme: THEME });
    expect(plan.artworkUrl).toBe('');
    expect(plan.artworkAlt).toBe('');
    expect(plan.artworkCredit).toBe('');
    expect(plan.privacy).toBe('public');
    expect(plan.title).toBe('T');
  });
  test('a valid Seam 2 attachment is used for the publication, segment or take', () => {
    for (const kind of ['page', 'story', 'take']) {
      const plan = resolvePiPPlan({ entry: { id: 'e', kind, published: true, sourceRef: kind === 'take' ? 'take:t' : 'pub:p', title: 'T', image_url: 'https://img.example.com/p.jpg', image_alt: 'Quay' }, theme: THEME });
      expect(plan.artworkUrl).toBe('https://img.example.com/p.jpg');
      expect(plan.artworkAlt).toBe('Quay');
    }
  });
});

describe('P5 pure planning module', () => {
  test('pip-plan.ts never calls EnsureImage, fetch, native or a clock', () => {
    const src = readFileSync(new URL('./pip-plan.ts', import.meta.url), 'utf8');
    for (const banned of ['EnsureImage', 'ensureImage', 'fetch(', 'URLSession', 'nativeLater', '@choir/autoradio', 'Date.now', 'performanceNow', 'setTimeout']) {
      expect(src.includes(banned)).toBe(false);
    }
  });
});

describe('P1b pipSync is driven by a reading task', () => {
  test('members-radio.contract reads pipSync in a keyed task and ticks it while active', () => {
    const contract = readFileSync(new URL('./members-radio.contract', import.meta.url), 'utf8');
    expect(contract).toMatch(/derive pipLive = pips\.active or pips\.pending/);
    expect(contract).toMatch(/resource pipSync = radioPiPSync\([^\n]*pipLive, pipTick\) as shape SettingsAck/);
    expect(contract).toMatch(/action pipSyncTick\n\s+pipTick = pipTick \+ 1/);
    expect(contract).toMatch(/task pipSyncDrive when pipSync\.ok and pipLive key=pipLive\n\s+every\(500, pipSyncTick\)/);
  });
});

describe('P11 pending track state, deterministic toggle and neutral continuity sync', () => {
  test('PiPState carries pending and defaults false', () => {
    expect(EMPTY_PIP_STATE.pending).toBe(false);
    expect(readPiPState({ supported: true, pending: true }).pending).toBe(true);
    expect(readPiPState({ supported: true }).pending).toBe(false);
  });
  test('a second tap while pending cancels through pipStop without needing an on-air plan', async () => {
    const calls: string[] = [];
    const state = { ...EMPTY_PIP_STATE, supported: true, active: false, pending: true };
    setPiPPortForTest(() => ({
      state: async () => state,
      start: async () => { calls.push('start'); return state; },
      update: async () => { calls.push('update'); return state; },
      stop: async () => { calls.push('stop'); return { ...state, pending: false }; },
    }));
    try {
      const ack = await radioPiPToggle(undefined as never, undefined as never, {}, undefined, undefined);
      expect(ack).toEqual({ ok: true, message: '' });
      expect(calls).toEqual(['stop']);
    } finally { setPiPPortForTest(undefined); }
  });
  test('toggle uses native active/pending only and sync keeps a neutral slide instead of stopping between tracks', () => {
    const src = readFileSync(new URL('./pip-bridge.ts', import.meta.url), 'utf8');
    const toggle = src.slice(src.indexOf('export async function radioPiPToggle'), src.indexOf('function neutralPlan'));
    expect(toggle).toContain('if (state.active || state.pending)');
    expect(toggle).not.toContain('state.active || pipLocal.activeDesired');
    const sync = src.slice(src.indexOf('export async function radioPiPSync'), src.indexOf('export async function radioPiPStop'));
    expect(sync).toContain('neutralPlan(theme)');
    expect(sync).not.toContain('.stop(');
    expect(sync).toContain('!state.active && !state.pending');
  });
});

describe('P6 captions', () => {
  test('clamped to two lines, each concise, stripping controls and zero-width marks', () => {
    const long = 'First line with plenty of words that keeps going and going beyond the column width so it must be cut cleanly at a word boundary. \u200B\u202E\nSecond line that is also far too long to fit inside one concise caption line at all, so it too is clamped. Third line is dropped.';
    const lines = clampCaption(long, 2, 40);
    expect(lines.length).toBe(2);
    for (const l of lines) { expect(l.length).toBeLessThanOrEqual(41); expect(l).not.toContain('\u200B'); expect(l).not.toContain('\u202E'); }
    expect(lines[0].endsWith('…')).toBe(true);
    expect(lines[1].endsWith('…')).toBe(true);
    expect(clampCaption('One short sentence.')).toEqual(['One short sentence.']);
    expect(clampCaption('   ')).toEqual([]);
    expect(clampCaption('a\u0000\u0001 b')).toEqual(['a b']);
  });
  test('public plan caption joins the two clamped lines', () => {
    const plan = resolvePiPPlan({ entry: { id: 'e', kind: 'story', sourceRef: 'pub:x', title: 'T', caption: 'Alpha.\n\nBeta.\n\nGamma.' }, theme: THEME });
    expect(plan.lines).toEqual(['Alpha.', 'Beta.']);
    expect(plan.caption).toBe('Alpha.\nBeta.');
  });
});

describe('P7 palette', () => {
  test('resolves canonical and Theme-like fields', () => {
    expect(paletteOf(THEME)).toEqual({ paper: '#3A070B', paper2: '#560D13', ink: '#F4ECE2', accent: '#27B2AA', glow: '#DFAC54' });
    expect(paletteOf({ paper: '#112233', paper2: '#223344', ink: '#FFFFFF', accent: '#00AA88', glow: '#DDCC44' })).toEqual({
      paper: '#112233', paper2: '#223344', ink: '#FFFFFF', accent: '#00AA88', glow: '#DDCC44',
    });
    expect(paletteOf({ paper: '#abc', paper2: '#def', fg: '#111', accent: '#246', underpaintingGlow: '#975' })).toEqual({
      paper: '#AABBCC', paper2: '#DDEEFF', ink: '#111111', accent: '#224466', glow: '#997755',
    });
  });
  test('invalid hex or a low-contrast ink/paper pair falls back to the Rothko Triad palette', () => {
    expect(paletteOf(null)).toEqual(DEFAULT_PIP_PALETTE);
    expect(paletteOf({ paper: 'url(javascript:1)', paper2: '#560D13', fg: '#F4ECE2', accent: '#27B2AA', glow: '#DFAC54' }).paper).toBe(DEFAULT_PIP_PALETTE.paper);
    // dark ink on dark paper would be unreadable: fall back to the high-contrast default pair
    const low = paletteOf({ paper: '#101010', paper2: '#202020', fg: '#151515', accent: '#27B2AA', glow: '#DFAC54' });
    expect(low.paper).toBe(DEFAULT_PIP_PALETTE.paper);
    expect(low.paper2).toBe(DEFAULT_PIP_PALETTE.paper2);
    expect(low.ink).toBe(DEFAULT_PIP_PALETTE.ink);
    expect(low.accent).toBe('#27B2AA');
    expect(low.glow).toBe('#DFAC54');
    expect(DEFAULT_PIP_PALETTE).toEqual({ paper: '#3A070B', paper2: '#560D13', ink: '#F4ECE2', accent: '#27B2AA', glow: '#DFAC54' });
  });
});

describe('P8 titles', () => {
  test('a URL-like or id-like title never becomes the visual title', () => {
    for (const bad of ['https://example.com/story', 'pub:/pub/x', '/pub/texture/a', 'mail:abc', 'take:abc', 'l-abcdef0123456789abcdef01']) {
      const plan = resolvePiPPlan({ entry: { id: 'e', kind: 'story', sourceRef: 'pub:x', title: bad }, theme: THEME });
      expect(plan.title).not.toBe(bad);
      expect(plan.title).not.toContain('http');
      expect(plan.title).not.toContain('pub:');
    }
  });
  test('control characters are stripped from title, subtitle and alt', () => {
    const plan = resolvePiPPlan({ entry: { id: 'e', kind: 'story', sourceRef: 'pub:x', title: 'A\u0000 B\nC', show: 'Show\u202E', image_url: 'https://img.example.com/a.jpg', image_alt: 'alt\u0007' }, theme: THEME });
    expect(plan.title).toBe('A B C');
    expect(plan.subtitle).toBe('Show');
    expect(plan.artworkAlt).toBe('alt');
  });
});

describe('P9 normalisation and purity', () => {
  test('numbers normalise and the input object is not mutated', () => {
    const entry = { id: 'e', kind: 'story', sourceRef: 'pub:x', title: 'T', caption: 'Cap.' };
    const input = { entry, seconds: -5, duration: Number.NaN, generation: -2, revision: 3.7, playing: 1 as unknown as boolean, theme: THEME };
    const copy = JSON.stringify(input);
    const plan = resolvePiPPlan(input as never);
    expect(plan.seconds).toBe(0);
    expect(plan.duration).toBe(0);
    expect(plan.generation).toBe(0);
    expect(plan.revision).toBe(3);
    expect(plan.playing).toBe(false);
    expect(JSON.stringify(input)).toBe(copy);
  });
  test('same input gives the same plan and uses no wall clock', () => {
    const input = { entry: { id: 'e', kind: 'story', sourceRef: 'pub:x', title: 'T', caption: 'One.\nTwo.' }, seconds: 12, theme: THEME };
    expect(resolvePiPPlan(input)).toEqual(resolvePiPPlan(input));
  });
});
