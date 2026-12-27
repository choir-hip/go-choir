// "Open episode" on a desk's podcast clip (docs/problems/autoradio-podcast-segment-cannot-open-episode-2026-12-26.md). The failure list, written first:
//  E1 the stream's feed_url and episode_guid are dropped by the decoder, or a feed_url that is not an http(s) address is kept;
//  E2 the entry's ref does not name the episode, so `audioSpec().episode_id` is undefined; a clip with no guid does not fall back to the audio address (the feed's own rule);
//  E3 a long feed or guid makes the ref pass the sheet's 2048-byte bound and the whole clip is refused (`refTooLong`), or an invalid feed costs the clip;
//  E4 a clip the phone supplied (`clipLookup`) does not name its episode;
//  E5 the queue's answer (what the screens read) has no episode address, on a host with no native module (Exact Web);
//  E6 the page still asks the native-only `openEpisode` verb instead of the shared `openPage`, or a clip cut from one story loses that story's link;
//  E7 a malformed web address such as https://?x in a decoded or held clip's feed_url is kept as the episode identity, an invalid audio address is judged by a different rule than shared podcast-model webURL, or an invalid identity costs the clip its playback;
//  E8 a server-placed clip entry adopted from the server sheet (through decodeSheet and RunSheetStore.adopt) loses its playback fields or its episode, or an old server entry with a plain clip:<id> ref loses its playback.
//  E9 the PD1 podcast review citation route (podcast:show:/podcast:ep:) is lost or mangled beside the clip episode identity in the same Exact programme model.
import { afterAll, beforeAll, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { StretchDecoder, entryFrom, toldCanonicalRoutes, type Incoming, type Lookups, type ClipInfo } from './programme-model.ts';
import { audioSpec, refTooLong } from './runsheet-entries.ts';
import { episodeAddress, episodeKey, parseEpisodeKey, parseEpisode } from './podcast-model.ts';
import { decodeSheet, validEntry, Bounds, type Entry } from './runsheet-model.ts';
import { RunSheetStore } from './runsheet-store.ts';
import { utf8Length } from './bytes.ts';
import { clipLookup, clipsByRoute, fromFront } from './radio-writer.ts';
import { parseClip, parseClips } from './clips.ts';
import { getRadio, queueView, wipeRadio } from './radio-bridge.ts';

const FEED = 'https://feeds.example.com/bd.xml?x=1&y=2', GUID = 'tag:bd.example,2026:ep/7 #x', AUDIO = 'https://cdn.example.com/ep.mp3';
const ID = 'clip-0000000000e1';
const none: Lookups = { clip: () => undefined, take: () => undefined };
const details = { clip_id: ID, story_ref: 'pub:a@v2', seconds: 85, audio_url: AUDIO, start: 10, end: 95, show: 'Business Daily', episode_title: 'Trade', story_title: 'Story', route: 'a', version: 2, relocatable: true };

/** The segment as the server streams it, read by the phone's own decoder. */
const decode = (clip: Record<string, unknown>): Incoming => {
  const events = new StretchDecoder().feed('event: segment\ndata: ' + JSON.stringify({ stretch_id: 'st', segment_id: 'st.s1', kind: 'podcast_clip', title: 'EU-India talks', text: 'From Business Daily, the envoy.', cites: [], clip }) + '\n\n');
  const e = events[0];
  if (e?.type !== 'segment') throw new Error('no segment');
  return e.segment;
};
const entry = (over: Record<string, unknown> = {}): Entry => {
  const e = entryFrom(decode({ ...details, feed_url: FEED, episode_guid: GUID, ...over }), none);
  if (!e) throw new Error('no entry');
  return e;
};

describe('a desk clip names its episode', () => {
  test('E1 the decoder keeps the feed and the guid; a feed that is no web address is left out', () => {
    expect(decode({ ...details, feed_url: FEED, episode_guid: GUID }).clip).toMatchObject({ feed_url: FEED, episode_guid: GUID });
    for (const bad of ['file:///tmp/f.xml', 'https:///f.xml', 'feed.xml', '', 7, null]) {
      const c = decode({ ...details, feed_url: bad, episode_guid: GUID }).clip;
      expect(c?.feed_url).toBeUndefined();
      expect(c?.audio_url).toBe(AUDIO);
    }
    for (const bad of ['', 7, null]) expect(decode({ ...details, feed_url: FEED, episode_guid: bad }).clip?.episode_guid).toBeUndefined();
  });

  test('E2 the entry\'s ref carries the episode, and its audio names it', () => {
    const e = entry(), key = episodeKey(FEED, GUID);
    expect(e.source).toEqual({ ref: `clip:${ID}#${key}`, label: 'Business Daily', url: AUDIO, start: 10, end: 95, clip_id: ID });
    expect(audioSpec(e)?.episode_id).toBe(key);
    expect(parseEpisodeKey(audioSpec(e)!.episode_id!)).toEqual({ feed: FEED, id: GUID });
    expect(validEntry(e)).toBe(true);
    expect([...toldCanonicalRoutes([e])]).toContain('clip:' + ID);                   // the ref's suffix does not make it a new clip
    expect([...toldCanonicalRoutes([{ ...e, source: { ref: e.source!.ref, label: '' } }])]).toContain('clip:' + ID);
  });

  test('E2 with no guid the audio address is the episode\'s id', () => {
    expect(audioSpec(entry({ episode_guid: undefined }))?.episode_id).toBe(episodeKey(FEED, AUDIO));
  });

  test('E3 no feed, or one that is no web address, leaves the plain ref and keeps the clip', () => {
    for (const bad of [undefined, 'file:///tmp/f.xml']) {
      const e = entry({ feed_url: bad });
      expect(e.source?.ref).toBe('clip:' + ID);
      expect(e.source?.url).toBe(AUDIO);
      expect(audioSpec(e)?.episode_id).toBeUndefined();
    }
  });

  test('E3 a ref is kept up to the bound exactly, and past it the clip is kept without the episode', () => {
    const feed = 'https://f.example.com/';
    const ref = (guid: string) => `clip:${ID}#${episodeKey(feed, guid)}`;
    const fill = 'g'.repeat(Bounds.maxURLBytes - utf8Length(ref('g')) + 1);
    const at = entry({ feed_url: feed, episode_guid: fill });
    expect(utf8Length(at.source!.ref)).toBe(Bounds.maxURLBytes);
    expect(at.source!.ref).toBe(ref(fill));
    expect(refTooLong(at)).toBe(false);
    for (const over of [{ feed_url: feed, episode_guid: fill + 'g' }, { feed_url: 'https://f.example.com/' + '/'.repeat(1500), episode_guid: 'g' }]) {
      const e = entry(over);
      expect(e.source?.ref).toBe('clip:' + ID);
      expect(refTooLong(e)).toBe(false);
      expect(validEntry(e)).toBe(true);
      expect(audioSpec(e)?.episode_id).toBeUndefined();
    }
  });

  test('E4 a clip the phone supplied names its episode too', () => {
    const fx = JSON.parse(readFileSync(new URL('../fixtures/podcasts/clips.json', import.meta.url), 'utf8')) as { clips: Record<string, unknown>[] };
    const held = parseClips(fx).find((c) => c.route === 'a' && c.fingerprint !== null && c.feedURL !== '')!;
    const items = fromFront({ stories: [{ route: '/a', title: 'A', dek: 'D.', importance: 5, sources: 3, version_count: 2, updated_at: '2023-11-14T20:00:00Z' }] }, Date.parse('2023-11-14T22:00:00Z'));
    const look: Lookups = { clip: clipLookup(items, clipsByRoute(items, [held])), take: () => undefined };
    const info = look.clip(held.clipID);
    expect(info).toMatchObject({ feed_url: held.feedURL, episode_guid: held.episodeGUID });
    const e = entryFrom(decode({ clip_id: held.clipID, story_ref: 'pub:/a@v2', seconds: 60 }), look)!;
    expect(audioSpec(e)?.episode_id).toBe(episodeKey(held.feedURL, held.episodeGUID || held.audioURL));
  });

  test('E7 shared webURL guards decoded and held clips, and playback survives an invalid identity', () => {
    const baseSource = { ref: 'clip:' + ID, label: 'Business Daily', url: AUDIO, start: 10, end: 95, clip_id: ID };
    for (const bad of ['https://?x', 'https://#x', 'https://:80/x', 'https://@x/f.xml', 'file:///tmp/f.xml', 'https:///f.xml']) {
      const incoming = decode({ ...details, feed_url: bad, episode_guid: GUID });
      expect(incoming.clip?.feed_url).toBeUndefined();
      expect(incoming.clip?.audio_url).toBe(AUDIO);
      const e = entryFrom(incoming, none)!;
      expect(e.source).toEqual(baseSource);
      expect(audioSpec(e)).toMatchObject({ url: AUDIO, start: 10, end: 95, is_clip: true });
      expect(audioSpec(e)?.episode_id).toBeUndefined();
    }
    // The same rule for a clip the phone holds (ClipInfo from clipLookup or a held Clip).
    const held: ClipInfo = { clip_id: ID, show: 'Business Daily', audio_url: AUDIO, start: 10, end: 95, seconds: 85, route: 'a', version: 2, story_title: 'Story', episode_title: 'Trade', relocatable: true, feed_url: 'https://?x', episode_guid: GUID };
    const look: Lookups = { clip: (id) => (id === ID ? held : undefined), take: () => undefined };
    const e = entryFrom(decode({ clip_id: ID, story_ref: 'pub:a@v2', seconds: 88 }), look)!;
    expect(e.source).toEqual(baseSource);
    expect(audioSpec(e)?.episode_id).toBeUndefined();
    expect(audioSpec(e)?.url).toBe(AUDIO);
    // Padded addresses are trimmed, as podcast-model's webURL does.
    const padded = entryFrom(decode({ ...details, feed_url: '  ' + FEED + '\n', episode_guid: GUID, audio_url: ' ' + AUDIO + ' ' }), none)!;
    expect(padded.source).toEqual({ ...baseSource, ref: `clip:${ID}#${episodeKey(FEED, GUID)}` });
    // The public clips route's held clip uses the same webURL rules: a bad
    // feed is dropped but the clip stays playable; a bad audio address is not a clip.
    const raw = { clip_id: ID, story: { route: '/a', version: 2, title: 'Story' }, show: 'Business Daily', episode_title: 'Trade', feed_url: 'https://?x', episode_guid: GUID, audio_url: AUDIO, start: 10, end: 95, quote: 'q' };
    const clip = parseClip(raw)!;
    expect(clip.feedURL).toBe('');
    expect(clip.audioURL).toBe(AUDIO);
    expect(parseClip({ ...raw, clip_id: 'clip-0000000000e2', audio_url: 'https://?x' })).toBeNull();
    const goodFeed = parseClip({ ...raw, clip_id: 'clip-0000000000e3', feed_url: '  ' + FEED + ' ', audio_url: ' ' + AUDIO + ' ' })!;
    expect(goodFeed.feedURL).toBe(FEED);
    expect(goodFeed.audioURL).toBe(AUDIO);
  });

  test('E9 PD1 podcast review citations stay intact beside clip episode identity', () => {
    const takeIncoming: Incoming = {
      stretch_id: 'st', segment_id: 'st.take', kind: 'take', title: 'Review', text: 'A review.', cites: [],
      take_id: 'take-pd1', forecast: { caused_by: 'importance', claim_id: 'c1' },
    };
    const takes: Lookups = {
      clip: () => undefined,
      take: (id) => (id === 'take-pd1' ? { take_id: 'take-pd1', publisher: 'Reviewer', duration: 12, title: 'Review', responds_to: { route: 'podcast:ep:ep-1', title: 'Harbour' } } : undefined),
    };
    for (const route of ['podcast:show:feed-1', 'podcast:ep:ep-1']) {
      const takeEntry = entryFrom(takeIncoming, { ...takes, take: (id) => (id === 'take-pd1' ? { take_id: 'take-pd1', publisher: 'Reviewer', duration: 12, title: 'Review', responds_to: { route, title: 'Harbour' } } : undefined) })!;
      expect(takeEntry.cites?.map((c) => c.ref)).toContain(route);
      expect(takeEntry.source).toEqual({ ref: 'take:take-pd1', label: 'Reviewer' });
    }
    const clipEntry = entry();
    expect(clipEntry.source?.ref).toBe(`clip:${ID}#${episodeKey(FEED, GUID)}`);
    expect(clipEntry.cites?.map((c) => c.ref)).toContain('pub:a@v2');
  });
});

describe('what the screens read, on a host with no native module (Exact Web)', () => {
  beforeAll(async () => { await wipeRadio(undefined); });
  afterAll(async () => { await wipeRadio(undefined); });

  test('E5 the queue\'s answer carries the episode page\'s address, with the clip\'s time', async () => {
    const r = await getRadio(undefined, undefined);
    expect((await queueView(undefined, undefined)).episodeAddress).toBe('');
    r.rt.play(entry());
    const q = await queueView(undefined, undefined);
    expect(q).toMatchObject({ audio: true, clip: true, canOpenEpisode: true });
    expect(q.episodeAddress).toBe(episodeAddress(FEED, GUID, { enclosure: AUDIO, start: 10, title: 'EU-India talks', show: 'Business Daily' }));
    expect(parseEpisode(q.episodeAddress)).toEqual({ feed: FEED, id: GUID, hint: { enclosure: AUDIO, start: 10, title: 'EU-India talks', show: 'Business Daily' } });
    r.rt.play({ ...entry({ feed_url: undefined }), id: 'd-plain' });
    expect(await queueView(undefined, undefined)).toMatchObject({ audio: true, canOpenEpisode: false, episodeAddress: '' });
  });
});

describe('the page', () => {
  const page = readFileSync(new URL('./radio.contract', import.meta.url), 'utf8');
  const open = 'openPage(qv.episodeAddress, qv.keepTitle != "" ? qv.keepTitle : "Episode")';

  test('E6 both Open episode controls and the title open the episode with the shared openPage', () => {
    expect(page).not.toContain('queueDo("openEpisode"');
    const action = `StageAction(label="Open episode", press=${open}, testId="queue-open-episode", ariaLabel=\`Open the episode \${qv.keepTitle}\`)`;
    expect(page.split(action).length - 1).toBe(2);
    expect(page).toContain('else if qv.audio and qv.clip == false and qv.episodeAddress != ""\n');
    expect(page).toContain('if qv.audio and qv.clip and qv.episodeAddress != ""\n');
    const title = 'press=openPage(qv.episodeAddress, qv.keepTitle != "" ? qv.keepTitle : rp.title), testId="radio-onair-open", ariaLabel=`Open the episode ${qv.keepTitle}`';
    expect(page).toContain(title);
    expect(page.indexOf('if qv.audio and qv.episodeAddress != ""\n')).toBeGreaterThan(-1);
    expect(page.indexOf(title)).toBeLessThan(page.indexOf('else if rp.openAddress != ""\n'));       // the episode wins over the clip's story
  });

  test('E6 a clip cut from one story still lists that story under the stage', () => {
    expect(page).toContain('if rp.builtOn.length > 1 or (rp.builtOn.length == 1 and qv.audio and qv.episodeAddress != "")\n');
    expect(readFileSync(new URL('./queue-types.contract', import.meta.url), 'utf8')).toContain('  episodeAddress: string\n');
  });
});

describe('the server sheet', () => {
  const serverEntry = (o: Partial<Entry> = {}): Entry => ({
    id: 'd-st.s1', kind: 'clip', placed_by: 'desk', state: 'ahead', title: 'EU-India talks', text: 'From Business Daily, the envoy.',
    source: { ref: `clip:${ID}#pod:https%3A%2F%2Ffeeds.example.com%2Fbd.xml%3Fx%3D1%26y%3D2/tag%3Abd.example%2C2026%3Aep%2F7%20%23x`, label: 'Business Daily', url: AUDIO, start: 10, end: 95, clip_id: ID },
    forecast: { caused_by: 'importance', claim_id: 'c1' }, est_seconds: 95, revision: 0, ...o,
  });

  test('E8 a server-placed clip entry adopted from the sheet keeps playback and the episode', () => {
    const sheet = decodeSheet(JSON.parse(JSON.stringify({ version: 1, position_seconds: 0, entries: [serverEntry()], applied_ops: [], master_version: 0, sheet_epoch: 0 })));
    expect(validEntry(sheet.entries[0])).toBe(true);
    const store = new RunSheetStore();
    store.adopt(sheet, 1);
    const got = store.entry('d-st.s1')!;
    expect(audioSpec(got)).toEqual({ url: AUDIO, title: 'EU-India talks', show: 'Business Daily', is_clip: true, start: 10, end: 95, episode_id: episodeKey(FEED, GUID) });
    expect(parseEpisodeKey(audioSpec(got)!.episode_id!)).toEqual({ feed: FEED, id: GUID });

    // An old server entry with the plain ref still plays, with no episode.
    const old = serverEntry({ id: 'd-st.s2', source: { ref: 'clip:' + ID, label: 'Business Daily', url: AUDIO, start: 10, end: 95, clip_id: ID } });
    const oldSheet = decodeSheet(JSON.parse(JSON.stringify({ version: 1, position_seconds: 0, entries: [old], applied_ops: [], master_version: 0, sheet_epoch: 0 })));
    expect(validEntry(oldSheet.entries[0])).toBe(true);
    const store2 = new RunSheetStore();
    store2.adopt(oldSheet, 1);
    expect(audioSpec(store2.entry('d-st.s2')!)).toEqual({ url: AUDIO, title: 'EU-India talks', show: 'Business Daily', is_clip: true, start: 10, end: 95 });
  });
});
