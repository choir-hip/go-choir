// Failure list for the shared podcast clip fingerprint (docs/reference/PODCAST-CLIP-FINGERPRINT.md, v1):
//  F1 the frame track is the spec's byte for byte (the conformance fixture), the pack round-trips, and the pack locates itself
//  F2 an MP3 frame boundary is found by header sync in bytes starting mid-frame, frame lengths follow the spec, and cut keeps whole frames
//  F3 the clip record fields parse additively; a bad fingerprint object is dropped; unusable records are not relocatable
//  F4 byte(at:) and seconds(atByte:) are inverses over the constant bitrate
//  F5 the joint head/tail rule refuses disagreement and weak ends (the iOS measured thresholds)
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import {
  AGREE_SECONDS, BAND_BINS, FOUND_MARGIN, FOUND_PEAK, Mp3Container, SECOND_EXCLUSION, WEAK_MARGIN, WEAK_PEAK, SYMMETRIC_MARGIN, SYMMETRIC_PEAK,
  byteAt, isRelocatableClip, jointRefusal, locate, pack, parseClipFingerprintRecord, parsePodcastClip, secondsAtByte, track, unpack, usableFingerprint,
  type ClipFingerprintRecord, type Match,
} from './clip-fingerprint.ts';
import { fpRecord, wav } from './clip-test-support.ts';

const hex = (b: Uint8Array): string => [...b].map((x) => x.toString(16).padStart(2, '0')).join('');

function conformanceSignal(): Int16Array {
  let x = 1;
  const env = [1, 2, 4, 8, 16, 8, 4, 2];
  const pcm = new Int16Array(48_000);
  for (let i = 0; i < pcm.length; i++) {
    x = (Math.imul(x, 1664525) + 1013904223) >>> 0;
    const noise = (x >>> 16) - 32768;
    const v = Math.trunc((noise * env[Math.floor(i / 1600) % 8]) / 64) + ((Math.floor(i / 20) % 2 === 0) ? 3000 : -3000);
    pcm[i] = v;
  }
  return pcm;
}

const fixture = (() => {
  const url = new URL('../fixtures/podcast-clip-fingerprint-v1.json', import.meta.url);
  return JSON.parse(readFileSync(url, 'utf8')) as Record<string, any>;
})();

describe('F1 conformance', () => {
  test('the frame track matches the fixture byte for byte, pack/unpack round-trips, and the pack locates itself', () => {
    const pcm = conformanceSignal();
    expect([...pcm.slice(0, 16)]).toEqual(fixture.first_samples);
    const frames = track(pcm);
    expect(hex(frames)).toBe(fixture.frames_hex);
    expect(frames.length / 8).toBe(30);
    const from = fixture.locate.from as number, to = fixture.locate.to as number;
    const packed = pack(frames.subarray(from * 8, to * 8));
    expect(packed).not.toBeNull();
    expect(hex(packed!)).toBe(fixture.locate.pack_hex);
    expect([...unpack(packed!)!]).toEqual([...frames.subarray(from * 8, to * 8)]);
    const m = locate(unpack(packed!)!, frames);
    expect(m).not.toBeNull();
    expect(m!.pos).toBe(fixture.locate.pos);
    expect(m!.peak).toBeGreaterThanOrEqual(fixture.locate.min_peak);
    expect(m!.found).toBe(true);
    expect(pack(new Uint8Array(0))).toBeNull();
    expect(unpack(new Uint8Array([1, 8, 0, 1, 0]))).toBeNull();
    expect(unpack(new Uint8Array([1, 8, 0, 0]))).toBeNull();
  });
});

describe('F2 MP3 container', () => {
  const frame = (pad = 0): Uint8Array => {
    const d = new Uint8Array(417 + pad);
    d.set([0xFF, 0xFB, pad === 1 ? 0x92 : 0x90, 0x00], 0);
    return d;
  };
  const join = (...parts: Uint8Array[]): Uint8Array => {
    const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
    let at = 0; for (const p of parts) { out.set(p, at); at += p.length; }
    return out;
  };
  test('refuses an excessive decoded window before Web Audio allocation', () => {
    const f = frame(0);
    const window = new Uint8Array(f.length * 70000);
    for (let i=0; i<window.length; i+=f.length) window.set(f, i);
    expect(Mp3Container.align(window.subarray(0, f.length * 58000))?.length).toBe(f.length * 58000);
    expect(Mp3Container.align(window) === null).toBe(true);
  });
  test('header sync finds the first real frame after junk, align drops the cut frame, cut keeps whole frames plus reservoir', () => {
    const frames = Array.from({ length: 10 }, (_, k) => frame(k % 2));
    const file = frames.reduce((a, b) => join(a, b), new Uint8Array(0));
    expect(file.length).toBe(4175);
    const junk = new Uint8Array([0x12, 0xFF, 0x00, 0xFF, 0xFB, 0x00, 0x77]);
    const window = join(junk, file);
    expect(Mp3Container.firstFrame(window)).toBe(junk.length);
    expect(Mp3Container.align(window)).toEqual(file);
    const ft = 1152 / 44_100;
    const cut = Mp3Container.cut(file, 4 * ft + 0.001, 8 * ft);
    expect(cut).not.toBeNull();
    let sum = 0; for (let k = 2; k < 8; k++) sum += 417 + (k % 2);
    expect(cut!.length).toBe(sum);
    expect([...cut!.slice(0, 2)]).toEqual([0xFF, 0xFB]);
    expect(Mp3Container.align(new Uint8Array(5000).fill(0))).toBeNull();
    expect(Mp3Container.firstFrame(new Uint8Array([0xFF, 0xE0, 0x90, 0x00, ...new Array(600).fill(0)]))).toBeNull();
  });
});

describe('F3 record parsing and usability', () => {
  const rec = fpRecord(new Int16Array(16_000 * 60), 5, 35);
  const b64 = (b: Uint8Array): string => Buffer.from(b).toString('base64');
  const fpObj = {
    version: 1, head: b64(rec.head), tail: b64(rec.tail), head_at: rec.headAt, tail_at: rec.tailAt, start: 5, end: 35,
    file_bytes: 1000, file_seconds: 20, first_frame_offset: 44, bitrate_kbps: 256, seekable_by_bitrate: true,
  };
  const base = {
    clip_id: 'clip-0000000000a1', story: { route: '/a', version: 1, title: 'S' }, show: 'Show', audio_url: 'https://example.test/x.mp3',
    duration_seconds: 900, start: 5, end: 35, quote: 'q', support: 0.9,
  };
  const row = (fp: unknown = fpObj) => ({ ...base, fingerprint: fp });

  test('additive optional decoding, bad objects dropped, and usability rules', () => {
    expect(parsePodcastClip(base)?.fingerprint).toBeNull();
    expect(isRelocatableClip(parsePodcastClip(base))).toBe(false);
    const c = parsePodcastClip(row())!;
    expect(c.fingerprint?.bitrateKbps).toBe(256);
    expect([...c.fingerprint!.head]).toEqual([...rec.head]);
    expect(isRelocatableClip(c)).toBe(true);
    expect(parseClipFingerprintRecord({ ...fpObj, seekable_by_bitrate: false })!.seekableByBitrate).toBe(false);
    expect(isRelocatableClip(parsePodcastClip(row({ ...fpObj, seekable_by_bitrate: false })))).toBe(false);
    const bad = parsePodcastClip(row({ version: 1, head: '!!', tail: 'x' }));
    expect(bad).not.toBeNull();
    expect(bad?.fingerprint).toBeNull();
    expect(parsePodcastClip('not json')).toBeNull();
    expect(parsePodcastClip({ ...row(), clip_id: '' })).toBeNull();
    expect(parsePodcastClip({ ...row(), audio_url: 'ftp://x/y.mp3' })).toBeNull();
    // Finite number outside safe integer range drops the object instead of trapping.
    expect(parseClipFingerprintRecord({ ...fpObj, first_frame_offset: 1e30 })).toBeNull();
    expect(parseClipFingerprintRecord({ ...fpObj, start: 'x' })).toBeNull();
  });

  test('short fingerprints are not usable, and byte time mappings invert', () => {
    const short = fpRecord(new Int16Array(16_000 * 40), 5, 15);
    expect(usableFingerprint(short)).toBe(false);
    expect(byteAt(rec, 2)).toBe(44 + 64_000);
    expect(secondsAtByte(rec, 44 + 64_000)).toBe(2);
    expect(secondsAtByte({ ...rec, bitrateKbps: 0 }, 1000)).toBe(0);
    expect(byteAt(rec, -10)).toBe(44);
  });

  test('audio bytes appended to a valid record are not confused with the JSON row', () => {
    const data = wav(new Int16Array(100));
    expect(parsePodcastClip(JSON.stringify(row()) + Buffer.from(data).toString('utf8'))).toBeNull();
    expect(parsePodcastClip(JSON.stringify(row()))).not.toBeNull();
  });
});

describe('F5 joint rule', () => {
  const m = (peak: number, margin: number): Match => ({ pos: 0, peak, second: peak - margin, margin, found: peak >= FOUND_PEAK && margin >= FOUND_MARGIN, seconds: 0 });
  test('thresholds and disagreement behave as measured on iOS', () => {
    expect([FOUND_PEAK, FOUND_MARGIN, SECOND_EXCLUSION, WEAK_PEAK, WEAK_MARGIN, SYMMETRIC_PEAK, SYMMETRIC_MARGIN, AGREE_SECONDS]).toEqual([0.80, 0.19, 15, 0.68, 0.15, 0.72, 0.18, 0.3]);
    expect(BAND_BINS).toEqual([6, 10, 16, 25, 39, 62, 98, 154, 243]);
    expect(jointRefusal(m(0.81, 0.44), m(0.75, 0.25), 16.14, 16.30)).toBeNull();
    expect(jointRefusal(m(0.78, 0.29), m(0.81, 0.30), 33.81, 33.60)).toBeNull();
    expect(jointRefusal(m(0.85, 0.40), m(0.85, 0.40), 5, 5.1)).toBeNull();
    expect(jointRefusal(m(0.81, 0.44), m(0.75, 0.25), 16.0, 16.5)).toContain('disagree');
    expect(jointRefusal(m(0.95, 0.60), m(0.95, 0.60), 5, 12)).toContain('disagree');
    expect(jointRefusal(m(0.75, 0.23), m(0.75, 0.23), -0.70, -0.70)).toBeNull();
    expect(jointRefusal(m(0.75, 0.23), m(0.75, 0.23), 10, 11)).toContain('disagree');
    expect(jointRefusal(m(0.69, 0.30), m(0.70, 0.30), 10, 10)).toContain('not in the window');
    expect(jointRefusal(m(0.75, 0.14), m(0.75, 0.25), 10, 10)).toContain('not in the window');
    expect(jointRefusal(m(0.90, 0.50), m(0.60, 0.30), 10, 10)).toContain('tail');
    expect(jointRefusal(m(0.90, 0.50), m(0.75, 0.10), 10, 10)).toContain('tail');
    expect(jointRefusal(m(0.60, 0.30), m(0.90, 0.50), 10, 10)).toContain('head');
    expect(m(0.80, 0.19 + 0.001).found).toBe(true);
    expect(m(0.79, 0.50).found).toBe(false);
    expect(m(0.90, 0.18).found).toBe(false);
  });
});
