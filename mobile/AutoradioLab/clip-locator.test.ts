// Failure list for the shared clip locator (docs/reference/PODCAST-CLIP-FINGERPRINT.md section 2; iOS ClipLocator):
//  L1 a clip in a served file with a different lead-in, gain and noise is found within 0.5 s, one ranged request, and the kept bytes are the clip
//  L2 a clip that is not in the served file, or a host answering 200, is refused and nothing is kept
//  L3 an insertion inside the clip is refused: head and tail disagree
//  L4 a repaired clip uses the record's bounds, never the top-level times
//  L5 a short fingerprint is not relocatable; a cancelled locate returns cancelled and keeps nothing
//  L6 a clip longer than the margin is located with the window covering its END
//  L7 a half-hop phase shift from DAI splice is recovered by quarter-hop phase search
//  L8 DAI file growth past file_bytes shifts one retry; within margin succeeds pass one; shrink (416 or 206) shifts back; no retry without a >=64 KiB drift
//  L9 Content-Range parsing accepts only concrete plausible totals
//  L10 the default ranged fetcher refuses 200 before reading a body, retries transient 502 once, and captures totals/landing URL
import { describe, expect, test } from 'bun:test';
import { ClipLocator, contentRangeTotal, createBrowserFetcher, type ClipRangeFetching } from './clip-locator.ts';
import { DriftFile, GatedFetch, LCG, PcmContainer, ServedFile, WavDecoder, clipOf, fpRecord, synth, wavPcm } from './clip-test-support.ts';
import { byteAt, locate, track, unpack } from './clip-fingerprint.ts';

function locator(fetcher: ClipRangeFetching, lines: string[], extra: Partial<ConstructorParameters<typeof ClipLocator>[0]> = {}) {
  return new ClipLocator({ fetcher, decoder: WavDecoder, container: PcmContainer, margin: 40, log: (s) => lines.push(s), ...extra });
}

describe('L1 a shifted synthetic non-musical clip is found and cut', () => {
  test('lead-in, gain and noise: offset within 0.5 s, exact clip bytes kept, one request', async () => {
    const source = synth(200, 7);
    const rec = fpRecord(source);
    const g = new LCG(99);
    const lead = synth(7.3, 1234);
    const served = new Int16Array(lead.length + source.length);
    for (let i = 0; i < served.length; i++) {
      const s = i < lead.length ? lead[i] : source[i - lead.length];
      served[i] = Math.max(-32768, Math.min(32767, Math.trunc(s * 0.7 + g.unit() * 120)));
    }
    const lines: string[] = [];
    const f = new ServedFile(served);
    const r = await locator(f, lines).locate(clipOf(rec));
    expect(r.located).toBeDefined();
    const got = r.located!;
    expect(got.offsetSeconds).toBeCloseTo(7.3, 0);
    expect(Math.abs(got.offsetSeconds - 7.3)).toBeLessThan(0.5);
    expect(f.calls).toBe(1);
    expect(got.seconds).toBeCloseTo(30, 1);
    const kept = wavPcm(got.bytes);
    expect(kept.length / 16_000).toBeCloseTo(30, 1);
    const m = locate(unpack(rec.head)!, track(kept));
    expect(m!.pos).toBeLessThanOrEqual(3);
    expect(m!.peak).toBeGreaterThan(0.9);
    const line = lines.at(-1)!;
    expect(line.startsWith('AUTORADIO clip locate ')).toBe(true);
    for (const key of ['id=', 'bytes=', 'fetch_ms=', 'decode_ms=', 'fp_ms=', 'head_peak=', 'head_margin=', 'tail_peak=', 'offset_s=', 'ok=true', 'why=']) expect(line).toContain(key);
    expect(got.clipEndInEpisode).toBeCloseTo(rec.start + got.offsetSeconds + got.seconds, 5);
  });
});

describe('L2 refusals', () => {
  test('a clip not in the file and a 200 host are refused; nothing is kept', async () => {
    const source = synth(200, 7), rec = fpRecord(source);
    const other = synth(200, 31337);
    const lines: string[] = [];
    const r = await locator(new ServedFile(other), lines).locate(clipOf(rec));
    expect(r.refused).toContain('not in the window');
    expect(lines.at(-1)).toContain('ok=false why=');
    const r200 = await locator(new ServedFile(source, 200), lines).locate(clipOf(rec));
    expect(r200.refused).toContain('fetch failed');
    const c = new ClipLocator({ fetcher: new ServedFile(source), decoder: WavDecoder, container: PcmContainer, margin: 40 });
    expect(await c.locate(clipOf(null))).toEqual({ refused: 'the clip has no usable fingerprint' });
  });
});

describe('L3 mid-clip insertion', () => {
  test('head and tail disagree and the clip is refused', async () => {
    const source = synth(200, 7), rec = fpRecord(source);
    const ad = synth(8, 555);
    const cut = 115 * 16_000;
    const served = new Int16Array(source.length + ad.length);
    served.set(source.subarray(0, cut), 0);
    served.set(ad, cut);
    served.set(source.subarray(cut), cut + ad.length);
    const r = await locator(new ServedFile(served), []).locate(clipOf(rec));
    expect(r.refused).toContain('disagree');
  });
});

describe('L4 repaired clip', () => {
  test('centres on and cuts the record bounds, not the stale top-level times', async () => {
    const source = synth(400, 11);
    const rec = fpRecord(source, 300, 330);
    const served = new Int16Array(synth(1.5, 4).length + source.length);
    served.set(synth(1.5, 4), 0); served.set(source, Math.round(1.5 * 16_000));
    const c = locator(new ServedFile(served), [], { margin: 60 });
    const r = await c.locate(clipOf(rec, 'clip-0000000000c1', 100, 130));
    const got = r.located!;
    expect(got.offsetSeconds).toBeCloseTo(1.5, 0);
    expect(Math.abs(got.offsetSeconds - 1.5)).toBeLessThan(0.5);
    expect(got.seconds).toBeCloseTo(30, 1);
    const kept = wavPcm(got.bytes);
    const m = locate(unpack(rec.head)!, track(kept));
    expect(m!.pos).toBeLessThanOrEqual(3);
    expect(m!.peak).toBeGreaterThan(0.9);
    const f = new ServedFile(served);
    await locator(f, [], { margin: 60 }).locate(clipOf(rec, 'clip-0000000000c1', 100, 130));
    expect(f.lastRange?.lo).toBe(44 + (300 - 60) * 32_000);
  });
});

describe('L5 short and cancelled', () => {
  test('short fingerprint is not relocatable; cancel refuses and writes nothing', async () => {
    const short = fpRecord(synth(40, 3), 5, 15);
    expect((await locator(new ServedFile(synth(40, 3)), []).locate(clipOf(short))).refused).toContain('usable fingerprint');
    const source = synth(200, 7), rec = fpRecord(source);
    const fetch = new GatedFetch(source);
    const c = locator(fetch, []);
    const ac = new AbortController();
    const p = c.locate(clipOf(rec), ac.signal);
    while (!fetch.entered) await new Promise((r) => setTimeout(r, 1));
    ac.abort();
    fetch.releaseGate();
    const r = await p;
    expect(r).toEqual({ refused: 'cancelled' });
    expect(fetch.aborted).toBe(true);
  });
});

describe('L6 clip longer than the margin', () => {
  test('window covers the clip end and locates', async () => {
    const source = synth(260, 21), rec = fpRecord(source, 60, 160);
    const lead = synth(2.8, 77);
    const served = new Int16Array(lead.length + source.length);
    served.set(lead, 0); served.set(source, lead.length);
    const f = new ServedFile(served);
    const l = locator(f, []);
    expect(l.margin).toBeLessThan(rec.end - rec.start);
    const r = await l.locate(clipOf(rec));
    const got = r.located!;
    expect(Math.abs(got.offsetSeconds - 2.8)).toBeLessThan(0.5);
    expect(got.seconds).toBeCloseTo(100, 1);
    expect(f.calls).toBe(1);
    expect(f.lastRange?.lo).toBe(Math.round(44 + (rec.start - 40) * 32_000));
    expect(f.lastRange?.hi).toBe(Math.round(44 + (rec.end + 40) * 32_000));
  });
});

describe('L7 half-hop phase shift', () => {
  test('quarter-hop phase search recovers a 50 ms DAI splice shift', async () => {
    const source = synth(90, 42), rec = fpRecord(source, 20, 50);
    const lead = synth(2.05, 88);
    const served = new Int16Array(lead.length + source.length);
    served.set(lead, 0); served.set(source, lead.length);
    const r = await locator(new ServedFile(served), []).locate(clipOf(rec));
    const got = r.located!;
    expect(Math.abs(got.offsetSeconds - 2.05)).toBeLessThan(0.2);
    expect(got.seconds).toBeCloseTo(30, 1);
  });
});

describe('L8 file-size drift window shift', () => {
  test('growth past file_bytes beyond margin shifts once and locates', async () => {
    const source = synth(120, 31), rec = fpRecord(source, 90, 115);
    const ad = synth(300, 32);
    const served = new Int16Array(ad.length + source.length);
    served.set(ad, 0); served.set(source, ad.length);
    const f = new DriftFile(served);
    const lines: string[] = [];
    const l = locator(f, lines);
    const r = await l.locate(clipOf(rec));
    const got = r.located!;
    expect(f.calls).toBe(2);
    expect(Math.abs(got.offsetSeconds - 300)).toBeLessThan(0.5);
    expect(got.seconds).toBeCloseTo(25, 1);
    expect(got.clipEndInEpisode).toBeCloseTo(rec.start + 300 + 25, 0);
    const servedBytes = served.length * 2 + 44;
    expect(f.ranges[0].lo).toBe(Math.round(byteAt(rec, rec.start - 40)));
    expect(f.ranges[0].hi).toBe(Math.round(byteAt(rec, rec.end + 40)));
    expect(f.ranges[1].lo).toBe(Math.round(byteAt(rec, rec.start - 40)) + (servedBytes - rec.fileBytes));
    expect(f.ranges[1].hi).toBe(servedBytes - 1);
    expect(lines.at(-1)).toContain('shifted_delta_bytes=9600000');
    expect(lines.at(-1)).toContain('ok=true');
    const kept = wavPcm(got.bytes);
    expect(kept.length / 16_000).toBeCloseTo(25, 1);
  });

  test('growth within margin succeeds on pass one without a stale clamp', async () => {
    const source = synth(120, 41), rec = fpRecord(source, 90, 115);
    const lead = synth(5, 42);
    const served = new Int16Array(lead.length + source.length);
    served.set(lead, 0); served.set(source, lead.length);
    const f = new DriftFile(served);
    const lines: string[] = [];
    const r = await locator(f, lines).locate(clipOf(rec));
    const got = r.located!;
    expect(f.calls).toBe(1);
    expect(f.ranges[0].hi).toBeGreaterThan(rec.fileBytes - 1);
    expect(Math.abs(got.offsetSeconds - 5)).toBeLessThan(0.5);
    expect(got.seconds).toBeCloseTo(25, 1);
    expect(lines.at(-1)).not.toContain('shifted_delta_bytes');
  });

  test('shrink with 416 and with 206 shifts backward and locates', async () => {
    const source = synth(120, 61);
    const oldFile = new Int16Array(synth(100, 62).length + source.length);
    oldFile.set(synth(100, 62), 0); oldFile.set(source, synth(100, 62).length);
    const rec = fpRecord(oldFile, 140, 165);
    const lead = synth(20, 63);
    const served = new Int16Array(lead.length + source.length);
    served.set(lead, 0); served.set(source, lead.length);
    const f = new DriftFile(served);
    const r = await locator(f, []).locate(clipOf(rec));
    const got = r.located!;
    expect(f.calls).toBe(2);
    expect(Math.abs(got.offsetSeconds - -80)).toBeLessThan(0.5);
    expect(got.seconds).toBeCloseTo(25, 1);
    expect(got.clipEndInEpisode).toBeCloseTo(rec.start - 80 + 25, 0);

    const rec2 = fpRecord(oldFile, 190, 215);
    const f2 = new DriftFile(served);
    const r2 = await locator(f2, []).locate(clipOf(rec2));
    expect(f2.calls).toBe(2);
    expect(Math.abs(r2.located!.offsetSeconds - -80)).toBeLessThan(0.5);
  });

  test('unchanged, unknown or sub-64 KiB drift issues no shifted retry', async () => {
    const source = synth(120, 71), rec = fpRecord(source, 90, 115);
    const other = synth(120, 31337);
    const same = new DriftFile(other);
    const r1 = await locator(same, []).locate(clipOf(rec));
    expect(r1.refused).toContain('not in the window');
    expect(same.calls).toBe(1);
    const unknown = new DriftFile(other, false);
    await locator(unknown, []).locate(clipOf(rec));
    expect(unknown.calls).toBe(1);
    const small = new DriftFile(synth(121, 31338));
    await locator(small, []).locate(clipOf(rec));
    expect(small.calls).toBe(1);
  });
});

describe('L9 Content-Range parser', () => {
  test('accepts only concrete positive totals in valid range forms', () => {
    expect(contentRangeTotal('bytes 0-99/12345')).toBe(12345);
    expect(contentRangeTotal('bytes */9876')).toBe(9876);
    expect(contentRangeTotal(' bytes 0-99/12345 ')).toBe(12345);
    expect(contentRangeTotal('bytes 0-99/*')).toBeNull();
    expect(contentRangeTotal('bytes */*')).toBeNull();
    expect(contentRangeTotal('bytes 0-99/0')).toBeNull();
    expect(contentRangeTotal('bytes 99-0/12345')).toBeNull();
    expect(contentRangeTotal('bytes 0-99')).toBeNull();
    expect(contentRangeTotal('bytes /12345')).toBeNull();
    expect(contentRangeTotal('bytes 0-99/12345 extra')).toBeNull();
    expect(contentRangeTotal('items 0-99/12345')).toBeNull();
    expect(contentRangeTotal('')).toBeNull();
    expect(contentRangeTotal(null)).toBeNull();
    expect(contentRangeTotal('bytes 0-99/9223372036854775807')).toBeNull();
    expect(contentRangeTotal('bytes */' + ((2 ** 40) + 1))).toBeNull();
    expect(contentRangeTotal('bytes 0-99/' + (2 ** 40))).toBe(2 ** 40);
  });
});

describe('L10 the browser ranged fetcher', () => {
  const body = (n: number): Uint8Array => Uint8Array.from({ length: n }, (_, i) => i % 251);
  function response(init: { status: number; bytes?: Uint8Array; headers?: Record<string, string>; url?: string; chunk?: number }): typeof fetch {
    return (async () => {
      const bytes = init.bytes ?? new Uint8Array();
      let sent = 0;
      const stream = new ReadableStream({
        pull(ctrl) {
          if (sent >= bytes.length) { ctrl.close(); return; }
          const next = bytes.subarray(sent, Math.min(bytes.length, sent + (init.chunk ?? 1000)));
          sent += next.length; ctrl.enqueue(next);
        },
      });
      return {
        status: init.status, ok: init.status >= 200 && init.status < 300, url: init.url ?? 'https://example.test/ep.mp3',
        headers: new Headers(init.headers ?? {}), body: stream,
        arrayBuffer: async () => bytes.byteOffset === 0 && bytes.byteLength === bytes.buffer.byteLength ? bytes.buffer : bytes.slice().buffer,
      } as unknown as Response;
    }) as unknown as typeof fetch;
  }
  test('206 truncated to range length, landing URL and total kept', async () => {
    const b = body(4000);
    const f = createBrowserFetcher({ fetch: response({ status: 206, bytes: b, headers: { 'Content-Range': 'bytes 0-999/12345' }, url: 'https://cdn.example/landed.mp3', chunk: 500 }), retryBackoff: 0 });
    const got = await f.fetch('https://example.test/ep.mp3', { lo: 0, hi: 999 }, 10);
    expect([...got.bytes]).toEqual([...b.subarray(0, 1000)]);
    expect(got.resolvedURL).toBe('https://cdn.example/landed.mp3');
    expect(got.totalBytes).toBe(12345);
  });
  test('200 is refused before reading the body', async () => {
    const b = body(2_000_000);
    const f = createBrowserFetcher({ fetch: response({ status: 200, bytes: b, chunk: 1000 }), retryBackoff: 0 });
    await expect(f.fetch('https://example.test/ep.mp3', { lo: 0, hi: 999 }, 10)).rejects.toMatchObject({ status: 200 });
  });
  test('transient 502 retries once before succeeding; 404 never retries', async () => {
    let calls = 0;
    const f = createBrowserFetcher({ fetch: (async () => {
      calls++;
      if (calls === 1) return response({ status: 502 })();
      return response({ status: 206, bytes: body(1000), headers: { 'Content-Range': 'bytes 0-999/1000' } })();
    }) as unknown as typeof fetch, retryBackoff: 0 });
    const got = await f.fetch('https://example.test/ep.mp3', { lo: 0, hi: 999 }, 10);
    expect(got.bytes.length).toBe(1000);
    expect(calls).toBe(2);
    let c404 = 0;
    const f2 = createBrowserFetcher({ fetch: (async () => { c404++; return response({ status: 404 })(); }) as unknown as typeof fetch, retryBackoff: 0 });
    await expect(f2.fetch('https://example.test/ep.mp3', { lo: 0, hi: 9 }, 10)).rejects.toMatchObject({ status: 404 });
    expect(c404).toBe(1);
  });
});

test('oversized 206 stops reading at the requested byte count', async () => {
  let cancelled = false;
  const fetcher = createBrowserFetcher({ fetch: (async () => ({
    status: 206, headers: new Headers(), body: new ReadableStream({
      pull(c) { c.enqueue(new Uint8Array(32)); },
      cancel() { cancelled = true; },
    }),
    arrayBuffer() { throw new Error('unbounded response read'); },
  })) as unknown as typeof fetch });
  const got = await fetcher.fetch('https://example.test/audio', {lo: 4, hi: 11}, 3);
  expect(got.bytes.length).toBe(8);
  expect(cancelled).toBe(true);
});

test('retry cannot begin after the original deadline', async () => {
  let now = 0, calls = 0;
  const f = createBrowserFetcher({ now: () => now, sleep: async () => { now = 2000; },
    fetch: (async () => { calls++; throw new Error('transport'); }) as unknown as typeof fetch });
  await expect(f.fetch('https://example.test/audio', {lo: 0, hi: 3}, 1)).rejects.toThrow('deadline');
  expect(calls).toBe(1);
});

import { createBrowserDecoder } from './clip-locator.ts';
test('browser decode uses bounded batches, rejects unsafe formats and honors cancellation', async () => {
  const g = globalThis as any, old = g.OfflineAudioContext;
  const frames = new Uint8Array(417 * 2000);
  for (let i=0; i<frames.length; i+=417) frames.set([255,251,144,0],i);
  let calls=0, channels=2, rate=16000, largest=0;
  const cancel = new AbortController();
  try {
    g.OfflineAudioContext = class {
      async decodeAudioData(data: ArrayBuffer) {
        calls++;
        const length=Math.round(data.byteLength/417*1152/44100*rate);
        largest=Math.max(largest,length);
        return { numberOfChannels: channels, length, sampleRate: rate, getChannelData: () => new Float32Array(length).fill(.25) };
      }
    };
    const decode = createBrowserDecoder();
    const pcm=await decode(frames,'mp3');
    expect(calls).toBe(3);
    expect(largest).toBeLessThan(22*16000);
    expect(pcm.length).toBe(Math.round(2000*1152/44100*16000));
    expect(pcm[500000]).toBe(8192);
    channels=3;
    await expect(decode(frames,'mp3')).rejects.toThrow('format');
    channels=1; rate=192000;
    await expect(decode(frames,'mp3')).rejects.toThrow('format');
    cancel.abort();
    await expect(decode(frames,'mp3',cancel.signal)).rejects.toThrow('cancelled');
  } finally { if (old === undefined) delete g.OfflineAudioContext; else g.OfflineAudioContext=old; }
});
