// The offers under bun test (offers.ts): device-aware on-device model selection and storage headroom in pure shared code.
// Invented model names and sizes on purpose: nothing in offers.ts may know a model's name.
//
// Failure list (each line has a test below):
//  D1 deviceMemoryTier: compact under 6 GiB, standard 6 to 7.5 GiB, pro at 7.5 GiB and up, unknown when omitted or invalid.
//  D2 fitsDeviceMemory: an option with minMemoryBytes is refused only when the phone's memory is known and smaller.
//  D3 selectForDevice: explicit pick if offered and fitting, else the first recommended option that fits, else the smallest non-withheld fitting option, else chosen(); unknown memory is exactly chosen().
//  D4 storageHeadroom: first-run non-search non-ready chosen files once; 25% margin plus 256 MB floor; unknown or non-positive free space never blocks; exact boundary fits; shortfall and warning say how much space is needed.
//  D5 failedStages: only failed or stalled rows, never ready or actively downloading rows.
//  D6 picksFor and setupBytes follow the device-aware selection when memoryBytes is known and chosen() when it is not.
import { describe, expect, test } from 'bun:test';
import { chosen, deviceMemoryTier, deviceMemoryLabel, failedStages, fitsDeviceMemory, picksFor, requiredStorageBytes, selectForDevice, setupBytes, sizeLabel, storageHeadroom, type OfferJob, type Option } from './offers.ts';
import type { Row } from './onboarding.ts';

const GIB = 1024 * 1024 * 1024;
const opt = (id: string, bytes: number, extra: Partial<Option> = {}): Option => ({ id, model: id, bytes, sizeLabel: sizeLabel(bytes), recommended: false, ready: false, ...extra });
const job = (j: string, group: string, options: Option[]): OfferJob => ({ job: j, group, host: 'Example Hub', options });

describe('device memory tier', () => {
  test('D1 compact below 6 GiB, standard from 6 to under 7.5 GiB, pro from 7.5 GiB, unknown otherwise', () => {
    expect(deviceMemoryTier(4 * GIB)).toBe('compact');
    expect(deviceMemoryTier(6 * GIB - 1)).toBe('compact');
    expect(deviceMemoryTier(6 * GIB)).toBe('standard');
    expect(deviceMemoryTier(7.5 * GIB - 1)).toBe('standard');
    expect(deviceMemoryTier(7.5 * GIB)).toBe('pro');
    expect(deviceMemoryTier(8 * GIB)).toBe('pro');
    for (const bad of [undefined, 0, -1, Number.NaN, Number.POSITIVE_INFINITY]) expect(deviceMemoryTier(bad)).toBe('unknown');
  });
  test('D1 the plain-language label names the memory, and is empty when unknown', () => {
    expect(deviceMemoryLabel(8 * GIB)).toBe('This phone · 8 GB memory');
    expect(deviceMemoryLabel(6 * GIB)).toBe('This phone · 6 GB memory');
    expect(deviceMemoryLabel(7.5 * GIB)).toBe('This phone · 7.5 GB memory');
    expect(deviceMemoryLabel(undefined)).toBe('');
    expect(deviceMemoryLabel(0)).toBe('');
    expect(deviceMemoryLabel(Number.NaN)).toBe('');
  });
});

describe('device memory fit', () => {
  test('D2 minMemoryBytes refuses only when memory is known and smaller; unknown memory always fits', () => {
    const heavy = opt('heavy', 1_000_000_000, { minMemoryBytes: 6 * GIB });
    expect(fitsDeviceMemory(heavy, 4 * GIB)).toBe(false);
    expect(fitsDeviceMemory(heavy, 6 * GIB)).toBe(true);
    expect(fitsDeviceMemory(heavy, 8 * GIB)).toBe(true);
    expect(fitsDeviceMemory(heavy, undefined)).toBe(true);
    expect(fitsDeviceMemory(heavy, 0)).toBe(true);
    expect(fitsDeviceMemory(opt('open', 1_000_000_000), 4 * GIB)).toBe(true);
    expect(fitsDeviceMemory(opt('zero', 1_000_000_000, { minMemoryBytes: 0 }), 4 * GIB)).toBe(true);
  });
});

describe('device-aware selection', () => {
  const j = job('voice', 'voice', [
    opt('pick', 900_000_000, { minMemoryBytes: 2 * GIB }),
    opt('rec-big', 800_000_000, { recommended: true, minMemoryBytes: 8 * GIB }),
    opt('rec-fit', 700_000_000, { recommended: true, minMemoryBytes: 4 * GIB }),
    opt('small', 300_000_000, { minMemoryBytes: 2 * GIB }),
    opt('tiny-withheld', 100_000_000, { withheld: true, minMemoryBytes: 2 * GIB }),
  ]);
  test('D3 an explicit pick wins when offered and fitting; an explicit pick too heavy is skipped for a fitting option', () => {
    expect(selectForDevice(j, { voice: 'pick' }, 4 * GIB)?.id).toBe('pick');
    const tooHeavy = opt('too-heavy', 500_000_000, { minMemoryBytes: 8 * GIB });
    const withPick = job('voice', 'voice', [tooHeavy, ...j.options]);
    expect(selectForDevice(withPick, { voice: 'too-heavy' }, 4 * GIB)?.id).toBe('rec-fit');
  });
  test('D3 recommended fitting wins over a smaller option; when none is recommended it is the smallest non-withheld fitting option', () => {
    expect(selectForDevice(j, {}, 4 * GIB)?.id).toBe('rec-fit');
    const noRec = job('voice', 'voice', [opt('a', 600_000_000, { minMemoryBytes: 2 * GIB }), opt('b', 300_000_000, { minMemoryBytes: 2 * GIB }), opt('w', 100_000_000, { withheld: true, minMemoryBytes: 2 * GIB })]);
    expect(selectForDevice(noRec, {}, 4 * GIB)?.id).toBe('b');
    const recTooBig = job('voice', 'voice', [opt('big', 800_000_000, { recommended: true, minMemoryBytes: 8 * GIB }), opt('mid', 600_000_000, { minMemoryBytes: 2 * GIB }), opt('small', 200_000_000, { minMemoryBytes: 2 * GIB })]);
    expect(selectForDevice(recTooBig, {}, 4 * GIB)?.id).toBe('small');
  });
  test('D3 unknown memory is exactly chosen(): pick, else recommended, else none; the smallest fallback is only for a known device', () => {
    expect(selectForDevice(j, { voice: 'pick' })?.id).toBe(chosen(j, { voice: 'pick' })?.id);
    expect(selectForDevice(j, {})?.id).toBe(chosen(j, {})?.id);
    const noRec = job('voice', 'voice', [opt('a', 600_000_000), opt('b', 300_000_000)]);
    expect(selectForDevice(noRec, {}, undefined)).toBeUndefined();
    expect(chosen(noRec, {})).toBeUndefined();
    expect(selectForDevice(noRec, {}, 4 * GIB)?.id).toBe('b');
  });
});

describe('storage headroom', () => {
  const o = (id: string, bytes: number, extra: Partial<Option> = {}): Option => opt(id, bytes, extra);
  const offers = (): OfferJob[] => [
    job('voice', 'voice', [o('v', 400_000_000, { recommended: true })]),
    job('bounds', 'voice-rest', [o('gate', 2_000_000, { recommended: true })]),
    job('responder', 'voice-rest', [o('lm', 600_000_000, { recommended: true })]),
    job('decision', 'voice-rest', [o('lm', 600_000_000, { recommended: true })]),            // shares the responder file
    job('speaker', 'voice-rest', [o('print', 8_000_000, { recommended: true })]),
    job('search', 'search', [o('embed', 900_000_000, { recommended: true })]),              // not part of the setup
    job('foreign', 'voice-rest', [o('withheld', 5_000_000_000, { recommended: true, withheld: true })]),
  ];
  test('D4 neededBytes counts first-run non-search chosen files once, skips ready options, and adds 25% plus 256 MB', () => {
    const h = storageHeadroom(offers(), {}, undefined);
    expect(h.neededBytes).toBe(400_000_000 + 2_000_000 + 600_000_000 + 8_000_000);
    expect(h.requiredBytes).toBe(Math.ceil(h.neededBytes * 1.25) + 256_000_000);
    expect(h.fits).toBe(true);
    expect(h.warning).toBe('');
    const withReady = offers().map((x) => ({ ...x, options: x.options.map((y) => (y.id === 'v' ? { ...y, ready: true } : y)) }));
    const h2 = storageHeadroom(withReady, {}, undefined);
    expect(h2.neededBytes).toBe(2_000_000 + 600_000_000 + 8_000_000);
    expect(storageHeadroom(offers().map((x) => ({ ...x, options: x.options.map((y) => ({ ...y, ready: true })) })), {}, 1).requiredBytes).toBe(0);
  });
  test('D4 omitted or non-positive free storage never blocks; exact headroom passes and one byte short blocks with a clear shortfall message', () => {
    for (const unknown of [undefined, 0, -5, Number.NaN]) {
      const h = storageHeadroom(offers(), {}, unknown);
      expect(h).toMatchObject({ fits: true, shortfallBytes: 0, warning: '', freeBytes: 0 });
    }
    const base = storageHeadroom(offers(), {});
    const exact = storageHeadroom(offers(), {}, base.requiredBytes);
    expect(exact.fits).toBe(true); expect(exact.shortfallBytes).toBe(0); expect(exact.warning).toBe('');
    const short = storageHeadroom(offers(), {}, base.requiredBytes - 1);
    expect(short.fits).toBe(false); expect(short.shortfallBytes).toBe(1); expect(short.freeBytes).toBe(base.requiredBytes - 1);
    expect(short.warning).toContain('free space');
    expect(short.warning).toContain(sizeLabel(base.requiredBytes));
    expect(short.warning).toContain(sizeLabel(base.requiredBytes - 1));
    expect(short.warning).toContain(sizeLabel(1));
  });
  test('D4 the headroom follows the device-aware selection: a compact phone needing a smaller model needs less space', () => {
    const deviceOffers = (): OfferJob[] => [
      job('voice', 'voice', [o('big', 900_000_000, { recommended: true, minMemoryBytes: 8 * GIB }), o('small', 200_000_000, { minMemoryBytes: 2 * GIB })]),
    ];
    const big = storageHeadroom(deviceOffers(), {}, undefined, undefined);
    const small = storageHeadroom(deviceOffers(), {}, undefined, 4 * GIB);
    expect(big.neededBytes).toBe(900_000_000);
    expect(small.neededBytes).toBe(200_000_000);
    expect(small.requiredBytes).toBe(Math.ceil(200_000_000 * 1.25) + 256_000_000);
  });
  test('D4 per-option headroom is the same 25% plus 256 MB formula', () => {
    expect(requiredStorageBytes(0)).toBe(0);
    expect(requiredStorageBytes(351_000_000)).toBe(Math.ceil(351_000_000 * 1.25) + 256_000_000);
  });
});

describe('resumable failed stages', () => {
  const row = (stage: string, state: string): Row => ({ stage, name: stage, model: stage, sizeLabel: '1 MB', state, statusLine: '', numbers: '', progress: 0, isFallback: false, canRetry: false, canFallback: false });
  test('D5 only failed or stalled rows are returned, once each, in row order; ready and active rows are not', () => {
    expect(failedStages([row('voice', 'ready'), row('transcriber', 'failed'), row('bounds', 'downloading'), row('decision', 'stalled'), row('responder', 'waiting'), row('speaker', 'failed'), row('transcriber', 'failed')]))
      .toEqual(['transcriber', 'decision', 'speaker']);
    expect(failedStages([])).toEqual([]);
    expect(failedStages([row('voice', 'ready'), row('bounds', 'downloading')])).toEqual([]);
  });
});

describe('device-aware picks and setup size', () => {
  test('D6 picksFor and setupBytes change with memoryBytes and stay exactly chosen() without it', () => {
    const offers = (): OfferJob[] => [
      job('voice', 'voice', [opt('big', 800_000_000, { recommended: true, minMemoryBytes: 8 * GIB }), opt('small', 200_000_000, { minMemoryBytes: 2 * GIB })]),
      job('transcriber', 'voice-rest', [opt('ear', 500_000_000, { recommended: true })]),
    ];
    expect(picksFor(offers(), ['voice', 'voice-rest'], {})).toEqual({ voice: 'big', transcriber: 'ear' });
    expect(picksFor(offers(), ['voice', 'voice-rest'], {}, 4 * GIB)).toEqual({ voice: 'small', transcriber: 'ear' });
    expect(setupBytes(offers(), {})).toBe(1_300_000_000);
    expect(setupBytes(offers(), {}, 4 * GIB)).toBe(700_000_000);
  });
});
