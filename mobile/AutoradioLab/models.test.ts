// Settings > Voice and models under bun test (models.ts): the one page that holds every model of every job.
// Invented model names and sizes on purpose: nothing in models.ts may know a model's name.
//
// Failure list (each line has a test below):
//  M1  Building the view calls nothing and fetches nothing.
//  M2  Every job is a section that lists ALL the options the list holds, each with name, size, credit, the recommended tag and its state; streaming recognisers are the "live words" section.
//  M3  A row's state is real: not downloaded, downloading with the native progress, on the phone, in use, failed with its reason.
//  M4  Download records the agreement for THAT model only and starts exactly that model; another model's agreement is never recorded by it.
//  M5  On mobile data the Wi-Fi press starts nothing and records nothing; the mobile press records the mobile agreement; the row says the size and "mobile data" before.
//  M6  A press while a download runs, on a model that is on the phone, or on an id that is not offered starts nothing.
//  M7  Search: the agreement under "search" and the search pass asked to run; the voice-print model starts alone with no stage.
//  M8  Use: only for a model that is on the phone, not in use and offered; it is kept as the pick and handed to native; never for a model that is not on the phone.
//  M9  Remove: only for a removable model; native deletes it.
//  M10 Test: only for a model that is on the phone; native is asked for that model; the result (words, time) is shown on the row; a test never downloads.
//  M11 A press reads the facts as they are now (the network moved since the page was drawn).
//  M12 Nothing starts when the agreement could not be recorded.
//  M13 No word on the page sends the person to another page for a download or for its size.
//  M14 The first run's lines are the recommended option of each job, the total counts each file once; a withheld option is not the first run's.
//  M17 Device facts: the device tier label is plain and empty when unknown; deviceNote says what the phone has; canStartSetup is true without storage facts.
//  M18 Storage headroom is surfaced as a warning and blocks setup only when free storage is explicitly too small; the exact boundary passes; omitted storage is unchanged.
//  M19 A row whose option's own headroom does not fit known free space cannot download, says how much space is needed, and pressing it records no agreement and starts nothing.
//  M20 First-run lines and the signed-out voice offer follow the device-aware selection when memory is known, and stay exactly as before when it is not.
import { beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { modelsAct, modelsPage, modelsView, firstRunLines, forgetModelTests } from './models.ts';
import { onKickSearch, onTestSearch } from './search-kick.ts';
import { consentPicks, forgetConsent, modelsAgreement, CONSENT_FILE, NOT_RECORDED_LINE } from './consent.ts';
import { noVoice, type VoiceFacts } from './onboarding.ts';
import { requiredStorageBytes, sizeLabel, type OfferJob, type Option } from './offers.ts';
import { bindNative, nextGeneration, resetSeam } from './api.ts';

const files = new Map<string, Uint8Array>();
const storage = { fs: {
  readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
  atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); }, rm: async (p: string) => { files.delete(p); },
  stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return {}; },
} } as never;
const opt = (id: string, model: string, bytes: number, extra: Partial<Option> = {}): Option => ({ id, model, bytes, sizeLabel: sizeLabel(bytes), recommended: false, ready: false, ...extra });
const job = (j: string, options: Option[]): OfferJob => ({ job: j, group: j === 'voice' ? 'voice' : j === 'search' ? 'search' : 'voice-rest', host: 'Example Hub', options });
const offers = (): OfferJob[] => [
  job('transcriber', [opt('ear-two', 'Ear two', 600_000_000, { recommended: true, credit: 'Ear two by Example Lab, CC BY 4.0.' }), opt('ear-one', 'Ear one', 481_400_000), opt('ear-live', 'Ear live', 250_000_000, { streams: true })]),
  job('bounds', [opt('gate', 'Gate', 2_000_000, { recommended: true })]),
  job('voice', [opt('zeta', 'Zeta voice', 351_000_000, { recommended: true }), opt('zeta-lite', 'Zeta lite', 300_000_000, { withheld: true })]),
  job('responder', [opt('lm', 'Small LM', 640_000_000, { recommended: true }), opt('lm-big', 'Big LM', 1_850_000_000)]),
  job('decision', [opt('lm', 'Small LM', 640_000_000, { recommended: true }), opt('lm-tiny', 'Tiny LM', 229_000_000)]),
  job('speaker', [opt('print', 'Print', 8_000_000, { recommended: true })]),
  job('search', [opt('embedder', 'Embedder', 309_855_456, { recommended: true })]),
];
let embedPresent = false;
let f: VoiceFacts; let calls: Record<string, unknown>[]; let kicks: number; let live: Record<string, unknown> | null = null;
const begins = () => calls.filter((c) => c.op === 'obSetupBegin');
beforeEach(() => {
  files.clear(); forgetConsent(); forgetModelTests(); resetSeam(); calls = []; kicks = 0; live = null; embedPresent = false; f = { ...noVoice(), offers: offers() };
  bindNative({ later: async (r) => { if (r.op === 'obFacts') return live ?? {}; calls.push(r); if (r.op === 'embedState') return { present: embedPresent }; return {}; } });
  onKickSearch(() => { kicks += 1; });
});
const view = (g: VoiceFacts = f, search: boolean | null = false, picks: Record<string, string> = {}) => modelsView(g, search, 0, picks);
const row = (v: ReturnType<typeof view>, section: string, id: string) => v.jobs.find((j) => j.section === section)!.options.find((o) => o.id === id)!;

describe('host-scoped included voice copy and signed-out larger voices', () => {
  test('Mesm inclusion follows the host capability fact, not every platform', () => {
    const off = view({ ...f, includedVoice: false });
    const on = view({ ...f, includedVoice: true });
    expect(off.includedVoice).toBe(false); expect(on.includedVoice).toBe(true);
    expect(off.statusNote).not.toContain('Mesm'); expect(on.statusNote).toContain('included Mesm voices');
    const withheld = offers().map((j) => (j.job === 'voice' ? { ...j, options: j.options.map((o) => ({ ...o, withheld: true })) } : j));
    expect(view({ ...f, offers: withheld, includedVoice: false }).voiceNote).not.toContain('Mesm');
    expect(view({ ...f, offers: withheld, includedVoice: true }).voiceNote).toContain('Mesm');
  });
  test('signed-out onboarding offers an explicit larger voice download and the Settings voice path', () => {
    const onboarding = readFileSync(join(import.meta.dir, 'onboarding.contract'), 'utf8');
    const start = onboarding.indexOf('if (ob.step == "welcome" or ob.step == "skipped") and au.signedIn == false');
    const end = onboarding.indexOf('if (ob.step == "welcome" or ob.step == "skipped") and au.signedIn', start + 10);
    const signedOut = onboarding.slice(start, end);
    expect(signedOut).toContain('if dl.includedVoice');
    expect(signedOut).toContain('if not dl.includedVoice');
    expect(signedOut).toContain('ModelsVoiceOffer()');
    expect(signedOut).toContain('Nothing downloads unless you press Download.');
    expect(signedOut).toContain('openPage("settings:voice", "Voice and models")');
    expect(signedOut).toContain('testId="ob-voice-settings"');
  });
});

describe('All models', () => {
  test('M15 one list, the jobs as headings, no tabs; a job with nothing on offer is not drawn', () => {
    const v = view();
    expect('tabs' in v).toBe(false);
    expect(v.jobs.map((s) => s.section)).toEqual(['transcriber', 'live', 'bounds', 'voice', 'responder', 'decision', 'speaker', 'search']);
    expect(v.jobs.some((s) => 'tab' in s)).toBe(false);
    expect(view({ ...f, offers: [] }).jobs).toEqual([]);
  });
  test('M16 every row is the same row, and a failed download shows its last reason on its own row', () => {
    const g: VoiceFacts = { ...f, modelRuns: [{ id: 'zeta', state: 'failed', progress: 0, line: 'The download failed (offline).' }] };
    const keys = (r: object) => Object.keys(r).sort().join(',');
    const rows = view(g).jobs.flatMap((s) => s.options);
    expect(new Set(rows.map(keys)).size).toBe(1);
    expect(rows.find((r) => r.id === 'zeta' && r.section === 'voice')).toMatchObject({ state: 'failed', line: 'The download failed (offline).', canDownload: true });
  });
});

describe('what is listed', () => {
  test('M1 building the view calls nothing', () => { view(); expect(calls.length).toBe(0); expect(files.size).toBe(0); });
  test('M2 every job is a section with all its options; streaming recognisers are the live-words section', () => {
    const v = view();
    expect(v.jobs.map((j) => j.section)).toEqual(['transcriber', 'live', 'bounds', 'voice', 'responder', 'decision', 'speaker', 'search']);
    expect(v.jobs.find((j) => j.section === 'transcriber')!.options.map((o) => o.name)).toEqual(['Ear two', 'Ear one']);
    expect(v.jobs.find((j) => j.section === 'live')!.options.map((o) => o.name)).toEqual(['Ear live']);
    expect(v.jobs.find((j) => j.section === 'voice')!.options.map((o) => o.name)).toEqual(['Zeta voice', 'Zeta lite']);
    const r = row(v, 'transcriber', 'ear-two');
    expect(r.size).toBe('600 MB'); expect(r.tag).toContain('Recommended for this phone'); expect(r.credit).toBe('Ear two by Example Lab, CC BY 4.0.'); expect(r.source).toBe('Example Hub');
    expect(row(v, 'transcriber', 'ear-one').tag).not.toContain('Recommended');
    expect(row(v, 'decision', 'lm').job).toBe('decision'); expect(row(v, 'responder', 'lm').job).toBe('responder');   // one file, two jobs: each section has its own row
    expect(view({ ...f, offers: [] }).jobs).toEqual([]);                                                              // a job the list does not offer is not drawn
  });
  test('M3 a row says the truth: not downloaded, downloading with the native progress, on the phone, in use, failed', () => {
    expect(row(view(), 'bounds', 'gate')).toMatchObject({ state: 'none', line: 'Not downloaded', canDownload: true, canUse: false, canTest: false });
    const g: VoiceFacts = { ...f, modelRuns: [{ id: 'gate', state: 'downloading', progress: 0.42, line: '' }], setupStarted: true };
    expect(row(view(g), 'bounds', 'gate')).toMatchObject({ state: 'downloading', line: 'Downloading, 42%', progress: 0.42, canDownload: false });
    const on = (id: string, extra: Partial<Option>): VoiceFacts => ({ ...f, offers: offers().map((j) => ({ ...j, options: j.options.map((o) => (o.id === id ? { ...o, ...extra } : o)) })) });
    expect(row(view(on('gate', { ready: true })), 'bounds', 'gate')).toMatchObject({ state: 'ready', line: 'On this phone', canUse: true, canTest: true, canDownload: false });
    expect(row(view(on('gate', { ready: true, inUse: true })), 'bounds', 'gate')).toMatchObject({ state: 'inuse', line: 'In use', canUse: false, canTest: true });
    const failed: VoiceFacts = { ...f, modelRuns: [{ id: 'gate', state: 'failed', progress: 0, line: 'The download did not finish.' }] };
    expect(row(view(failed), 'bounds', 'gate')).toMatchObject({ state: 'failed', line: 'The download did not finish.', canDownload: true });
  });
  test('M3 another model\'s download makes this row wait, honestly (the phone fetches one at a time)', () => {
    const g: VoiceFacts = { ...f, setupStarted: true, setupFinished: false, modelRuns: [{ id: 'gate', state: 'downloading', progress: 0.1, line: '' }] };
    expect(row(view(g), 'voice', 'zeta')).toMatchObject({ canDownload: false, line: 'Waiting for the download in progress' });
  });
  test('M3 the on-the-phone state of search is the native state of the file', () => { expect(row(view(f, true), 'search', 'embedder').state).toBe('ready'); expect(row(view(f, false), 'search', 'embedder').state).toBe('none'); });
  test('M3 an optional (withheld) option is listed and downloadable, and says it is optional', () => {
    const r = row(view(), 'voice', 'zeta-lite'); expect(r.tag).toContain('Optional'); expect(r.canDownload).toBe(true);
  });
  test('M10 a test result is on its row: running, then the words and the time', () => {
    const on: VoiceFacts = { ...f, offers: offers().map((j) => ({ ...j, options: j.options.map((o) => (o.id === 'ear-two' ? { ...o, ready: true } : o)) })), modelTests: [{ key: 'transcriber:ear-two', state: 'recording', line: 'Say something now.', ms: 0 }] };
    expect(row(view(on), 'transcriber', 'ear-two')).toMatchObject({ testing: true, testLine: 'Say something now.', canTest: false });
    const done: VoiceFacts = { ...on, modelTests: [{ key: 'transcriber:ear-two', state: 'done', line: 'Heard: "hello there"', ms: 1200 }] };
    expect(row(view(done), 'transcriber', 'ear-two')).toMatchObject({ testing: false, testLine: 'Heard: "hello there" (1.2 s)', canTest: true });
  });
  test('M13 no word on the page sends the person to another page', () => {
    const all = JSON.stringify(view({ ...f, modelRuns: [{ id: 'gate', state: 'failed', progress: 0, line: 'Did not finish.' }] }));
    expect(/Downloads|Settings >/.test(all)).toBe(false);
  });
});

describe('Download', () => {
  test('M4 on Wi-Fi it records the agreement for that model only and starts exactly that model', async () => {
    await modelsAct('download', 'voice', 'zeta', f, storage);
    expect(begins()).toEqual([{ op: 'obSetupBegin', only: true, stages: ['voice'], picks: { voice: 'zeta' }, speaker: false, row: true }]);
    expect(await modelsAgreement(storage, 'zeta')).toEqual({ ok: true, mobile: false });
    expect((await modelsAgreement(storage, 'zeta-lite')).ok).toBe(false); expect((await modelsAgreement(storage, 'voice')).ok).toBe(false); expect((await modelsAgreement(storage, 'search')).ok).toBe(false);
  });
  test('M4 a press is one download: a second model needs its own press and its own agreement', async () => {
    await modelsAct('download', 'transcriber', 'ear-one', f, storage);
    expect(begins()[0]).toMatchObject({ stages: ['transcriber'], picks: { transcriber: 'ear-one' } });
    expect((await modelsAgreement(storage, 'ear-two')).ok).toBe(false); expect((await modelsAgreement(storage, 'ear-live')).ok).toBe(false);
  });
  test('M5 mobile data: the Wi-Fi press starts nothing; the mobile press records the mobile agreement and starts', async () => {
    const m = { ...f, onWiFi: false };
    const r = row(view(m), 'voice', 'zeta'); expect(r.mobileLine).toBe('You are on mobile data. This will use about 351 MB of your plan.'); expect(r.downloadLabel).toBe('Download on mobile data'); expect(row(view(), 'voice', 'zeta').mobileLine).toBe('');
    await modelsAct('download', 'voice', 'zeta', m, storage); expect(begins().length).toBe(0); expect((await modelsAgreement(storage, 'zeta')).ok).toBe(false);
    await modelsAct('downloadMobile', 'voice', 'zeta', m, storage); expect(begins().length).toBe(1); expect(await modelsAgreement(storage, 'zeta')).toEqual({ ok: true, mobile: true });
  });
  test('M5 a Wi-Fi press never lowers a mobile agreement', async () => {
    await modelsAct('downloadMobile', 'voice', 'zeta', { ...f, onWiFi: false }, storage); await modelsAct('download', 'voice', 'zeta', f, storage);
    expect(await modelsAgreement(storage, 'zeta')).toEqual({ ok: true, mobile: true });
  });
  test('M6 a press while a download runs, on a model on the phone, or on an id that is not offered starts nothing', async () => {
    const busy: VoiceFacts = { ...f, setupStarted: true, setupFinished: false, modelRuns: [{ id: 'gate', state: 'downloading', progress: 0.4, line: '' }] };
    await modelsAct('download', 'voice', 'zeta', busy, storage); expect(begins().length).toBe(0);
    const done: VoiceFacts = { ...f, offers: offers().map((j) => ({ ...j, options: j.options.map((o) => ({ ...o, ready: true })) })) };
    await modelsAct('download', 'voice', 'zeta', done, storage); expect(begins().length).toBe(0);
    await modelsAct('download', 'voice', 'nope', f, storage); await modelsAct('download', 'nonsense', 'zeta', f, storage); expect(begins().length).toBe(0); expect(files.size).toBe(0);
  });
  test('M7 search: the agreement under "search" and the search pass asked; no stage starts', async () => {
    await modelsAct('download', 'search', 'embedder', f, storage);
    expect(kicks).toBe(1); expect(begins().length).toBe(0); expect(await modelsAgreement(storage, 'search')).toEqual({ ok: true, mobile: false }); expect(files.has(CONSENT_FILE)).toBe(true);
  });
  test('M7 the voice-print model starts alone: no stage, the speaker flag', async () => {
    await modelsAct('download', 'speaker', 'print', f, storage);
    expect(begins()).toEqual([{ op: 'obSetupBegin', only: true, stages: [], picks: {}, speaker: true, row: true }]); expect(await modelsAgreement(storage, 'print')).toEqual({ ok: true, mobile: false });
  });
  test('M11 a press reads the live facts: the phone is on mobile data now, so the Wi-Fi press starts nothing', async () => {
    live = { ...f, onWiFi: false };
    await modelsAct('download', 'voice', 'zeta', f, storage); expect(begins().length).toBe(0); expect(files.size).toBe(0);
    await modelsAct('downloadMobile', 'voice', 'zeta', f, storage); expect(begins().length).toBe(1); expect((await modelsAgreement(storage, 'zeta')).mobile).toBe(true);
  });
  test('M12 nothing starts when the agreement could not be recorded', async () => {
    files.set(CONSENT_FILE, new TextEncoder().encode('{}')); const bad = { fs: { ...(storage as { fs: Record<string, unknown> }).fs, readFile: async () => { throw new Error('EIO'); } } } as never;
    await modelsAct('download', 'voice', 'zeta', f, bad); expect(begins().length).toBe(0);
  });
});

describe('a row that failed', () => {
  test('M3c a failed row keeps its reason and can be pressed again, and it does not hold the other rows (the run is over)', () => {
    const g: VoiceFacts = { ...f, setupStarted: true, setupFinished: true, modelRuns: [{ id: 'gate', state: 'failed', progress: 0, line: 'The download failed (offline).' }] };
    const v = view(g);
    expect(row(v, 'bounds', 'gate')).toMatchObject({ state: 'failed', line: 'The download failed (offline).', canDownload: true });
    expect(row(v, 'voice', 'zeta')).toMatchObject({ canDownload: true, line: 'Not downloaded' });
  });
  test('M13b a sign-out forgets the test lines (they belong to the account that ran them)', async () => {
    embedPresent = true; const was = onTestSearch(async () => 'It found 1 story or document on this phone for: x');
    const g: VoiceFacts = { ...f, offers: offers().map((j) => ({ ...j, options: j.options.map((o) => (o.id === 'embedder' ? { ...o, ready: true } : o)) })) };
    try { await modelsAct('test', 'search', 'embedder', g, storage); expect(row(view(g, true), 'search', 'embedder').testLine).toContain('It found 1 story'); forgetModelTests(); expect(row(view(g, true), 'search', 'embedder').testLine).toBe(''); }
    finally { if (was) onTestSearch(was); }
  });
});

describe('Use, Remove, Test', () => {
  const ready = (ids: string[], extra: Partial<Option> = {}): VoiceFacts => ({ ...f, offers: offers().map((j) => ({ ...j, options: j.options.map((o) => (ids.includes(o.id) ? { ...o, ready: true, ...extra } : o)) })) });
  test('M8 Use is for a model on the phone that is not in use: it is kept and handed to native; nothing is downloaded', async () => {
    await modelsAct('use', 'transcriber', 'ear-one', ready(['ear-one']), storage);
    expect(calls.filter((c) => c.op === 'obUseModel')).toEqual([{ op: 'obUseModel', job: 'transcriber', id: 'ear-one', live: false }]); expect(begins().length).toBe(0);
    expect(await consentPicks(storage)).toEqual({ transcriber: 'ear-one' });
  });
  test('M8 Use on a live-words model says so, and a model that is not on the phone, one in use or one not offered is refused', async () => {
    await modelsAct('use', 'live', 'ear-live', ready(['ear-live']), storage);
    expect(calls.filter((c) => c.op === 'obUseModel')).toEqual([{ op: 'obUseModel', job: 'transcriber', id: 'ear-live', live: true }]);
    calls = [];
    await modelsAct('use', 'voice', 'zeta', f, storage); await modelsAct('use', 'voice', 'zeta', ready(['zeta'], { inUse: true }), storage); await modelsAct('use', 'voice', 'nope', ready(['zeta']), storage);
    expect(calls.filter((c) => c.op === 'obUseModel').length).toBe(0);
  });
  test('M9 Remove only for a removable model', async () => {
    await modelsAct('remove', 'bounds', 'gate', ready(['gate'], { removable: true }), storage);
    expect(calls.filter((c) => c.op === 'obRemoveModel')).toEqual([{ op: 'obRemoveModel', id: 'gate' }]); calls = [];
    await modelsAct('remove', 'bounds', 'gate', ready(['gate']), storage); await modelsAct('remove', 'bounds', 'gate', f, storage); expect(calls.filter((c) => c.op === 'obRemoveModel').length).toBe(0);
    expect(row(view(ready(['gate'], { removable: true })), 'bounds', 'gate').canRemove).toBe(true); expect(row(view(ready(['gate'])), 'bounds', 'gate').canRemove).toBe(false);
  });
  test('M10 Test asks native for exactly that model, only when it is on the phone, and never downloads', async () => {
    await modelsAct('test', 'responder', 'lm-big', ready(['lm-big']), storage);
    expect(calls.filter((c) => c.op === 'obModelTest')).toEqual([{ op: 'obModelTest', job: 'responder', id: 'lm-big' }]); expect(begins().length).toBe(0); expect(files.size).toBe(0);
    calls = []; await modelsAct('test', 'responder', 'lm-big', f, storage); await modelsAct('test', 'responder', 'nope', ready(['lm-big']), storage);
    expect(calls.filter((c) => c.op === 'obModelTest').length).toBe(0);
  });
  test('M10 a live-words test is the recogniser\'s test (native job transcriber)', async () => {
    await modelsAct('test', 'live', 'ear-live', ready(['ear-live']), storage);
    expect(calls.filter((c) => c.op === 'obModelTest')).toEqual([{ op: 'obModelTest', job: 'transcriber', id: 'ear-live' }]);
  });
});

describe('the search test (shared code runs it)', () => {
  test('M10 Test on the search model runs the fixed query in Exact, not native, and shows what it found', async () => {
    embedPresent = true;
    const realNow = Date.now; Date.now = () => { throw new Error('a data source may not read the clock'); };          // the bake refuses Date.now(): the test fails if the page reads it
    const asked: string[] = []; const was = onTestSearch(async (q) => { asked.push(q); return 'It found 3 stories and documents on this phone for: ' + q; });
    const g: VoiceFacts = { ...f, offers: offers().map((j) => ({ ...j, options: j.options.map((o) => (o.id === 'embedder' ? { ...o, ready: true } : o)) })) };
    let v: Awaited<ReturnType<typeof modelsAct>>; try { v = await modelsAct('test', 'search', 'embedder', g, storage); } finally { Date.now = realNow; if (was) onTestSearch(was); }
    expect(asked.length).toBe(1); expect(calls.filter((c) => c.op === 'obModelTest').length).toBe(0);
    expect(row(v, 'search', 'embedder')).toMatchObject({ testing: false }); expect(row(v, 'search', 'embedder').testLine).toContain('It found 3 stories and documents');
  });
});

describe('the search test across a sign-out', () => {
  test('M13c a search test that finishes after the account left writes nothing', async () => {
    embedPresent = true;
    const was = onTestSearch(async () => { nextGeneration(); return 'It found 3 stories and documents on this phone for: x'; });     // the account leaves while the query runs
    const g: VoiceFacts = { ...f, offers: offers().map((j) => ({ ...j, options: j.options.map((o) => (o.id === 'embedder' ? { ...o, ready: true } : o)) })) };
    try { await modelsAct('test', 'search', 'embedder', g, storage); expect(row(view(g, true), 'search', 'embedder').testLine).toBe(''); }
    finally { if (was) onTestSearch(was); }
  });
});

describe('the first run', () => {
  test('M14 the lines are the recommended option of each job, the total counts a file once; a withheld option is not shown', () => {
    const l = firstRunLines({ ...f }, {});
    expect(l.lines.map((x) => x.text)).toEqual(['Ear two, 600 MB', 'Gate, 2 MB', 'Zeta voice, 351 MB', 'Small LM, 640 MB', 'Print, 8 MB']);   // not search; the decision shares the responder's file
    expect(l.total).toBe('1.6 GB');
    expect(firstRunLines({ ...f, offers: offers().map((j) => ({ ...j, options: j.options.map((o) => ({ ...o, recommended: o.id === 'zeta-lite' })) })) }, {}).lines.some((x) => x.text.startsWith('Zeta lite'))).toBe(false);
  });
  test('M14 a pick the person made in Voice and models is the first run\'s line', () => {
    expect(firstRunLines(f, { transcriber: 'ear-one' }).lines[0].text).toBe('Ear one, 481 MB');
  });
});

const GIB = 1024 * 1024 * 1024;
describe('device-aware models', () => {
  test('M17 deviceNote is empty without memory facts and names the phone with them; no storage facts, no warning', () => {
    const unknown = view({ ...f });
    expect(unknown.deviceNote).toBe(''); expect(unknown.storageWarning).toBe('');
    const pro: VoiceFacts = { ...f, memoryBytes: 8 * GIB, freeStorageBytes: 20_000_000_000 };
    const v = view(pro);
    expect(v.deviceNote).toContain('This phone · 8 GB memory');
    expect(v.deviceNote).toContain('20.0 GB');
    expect(v.storageWarning).toBe('');
  });
  test('M18 tight free storage is a plain warning with the needed and free amounts; exact headroom passes; omitted storage never blocks', () => {
    const needed = requiredStorageBytes(600_000_000 + 2_000_000 + 351_000_000 + 640_000_000 + 8_000_000);
    const exact: VoiceFacts = { ...f, freeStorageBytes: needed };
    expect(view(exact)).toMatchObject({ storageWarning: '' });
    const tight: VoiceFacts = { ...f, freeStorageBytes: needed - 1 };
    const v = view(tight);
    expect(v.storageWarning).toContain('free space');
    expect(v.storageWarning).toContain(sizeLabel(needed));
    expect(v.storageWarning).toContain(sizeLabel(needed - 1));
    expect(view({ ...f, freeStorageBytes: 0 })).toMatchObject({ storageWarning: '' });
  });
  test('M19 a row that does not fit known free storage cannot download, says how much space is needed, and pressing it records nothing and starts nothing', async () => {
    const bigNeeded = requiredStorageBytes(600_000_000);
    const tight: VoiceFacts = { ...f, freeStorageBytes: bigNeeded - 1 };
    const v = view(tight);
    const big = row(v, 'transcriber', 'ear-two');
    expect(big.canDownload).toBe(false);
    expect(big.storageLine).toContain(sizeLabel(bigNeeded));
    expect(big.storageLine).toContain('free space');
    expect(row(v, 'bounds', 'gate').canDownload).toBe(true);     // its small headroom still fits
    await modelsAct('download', 'transcriber', 'ear-two', tight, storage);
    expect(begins().length).toBe(0); expect(files.size).toBe(0);
    expect((await modelsAgreement(storage, 'ear-two')).ok).toBe(false);
    const exact: VoiceFacts = { ...f, freeStorageBytes: bigNeeded };
    expect(row(view(exact), 'transcriber', 'ear-two').canDownload).toBe(true);
  });
  test('M20 first-run lines and the signed-out voice offer choose the fitting model when memory is known, and chosen() when it is not', () => {
    const withMemory = (): OfferJob[] => [
      { job: 'voice', group: 'voice', host: 'Example Hub', options: [opt('voice-big', 'Big voice', 800_000_000, { recommended: true, minMemoryBytes: 8 * GIB }), opt('voice-small', 'Small voice', 200_000_000, { minMemoryBytes: 2 * GIB })] },
      { job: 'transcriber', group: 'voice-rest', host: 'Example Hub', options: [opt('ear', 'Ear', 500_000_000, { recommended: true })] },
    ];
    const compact: VoiceFacts = { ...f, offers: withMemory(), memoryBytes: 4 * GIB };
    const l = firstRunLines(compact, {});
    expect(l.lines.map((x) => x.text)).toEqual(['Small voice, 200 MB', 'Ear, 500 MB']);
    expect(l.total).toBe('700 MB');
    const v = view(compact);
    expect(v.voiceOffer.map((o) => o.id)).toEqual(['voice-small']);
    const unknown = firstRunLines({ ...f, offers: withMemory() }, {});
    expect(unknown.lines.map((x) => x.text)).toEqual(['Big voice, 800 MB', 'Ear, 500 MB']);
    expect(view({ ...f, offers: withMemory() }).voiceOffer.map((o) => o.id)).toEqual(['voice-big', 'voice-small'], 'explicit opt-in lists every compatible downloadable voice');
  });
  test('signed-out fresh install voiceOffer opens withheld larger voices with sizes and no automatic fetch', async () => {
    const withheldVoice: OfferJob = { job: 'voice', group: 'voice', host: 'Hugging Face', options: [
      opt('kokoro-82m-ane', 'Kokoro 82M ANE v3 (Core ML)', 362_000_000, { withheld: true, credit: 'Kokoro credit' }),
      opt('phonon-31m', 'Phonon 31M (Gradium, Core ML)', 173_000_000, { withheld: true }),
      opt('pocket-tts', 'PocketTTS 100M (Kyutai, Core ML)', 300_000_000, { withheld: true }),
    ] };
    const facts: VoiceFacts = { ...f, includedVoice: true, offers: [...offers().filter((j) => j.job !== 'voice'), withheldVoice] };
    const v = view(facts);
    expect(v.voiceOffer.map((o) => [o.id, o.size, o.canDownload, o.state, o.line, o.tag])).toEqual([
      ['kokoro-82m-ane', '362 MB', true, 'none', 'Not downloaded', 'Optional'],
      ['phonon-31m', '173 MB', true, 'none', 'Not downloaded', 'Optional'],
      ['pocket-tts', '300 MB', true, 'none', 'Not downloaded', 'Optional'],
    ]);
    expect(v.needIds.split(',')).not.toContain('kokoro-82m-ane');
    expect(v.needIds.split(',')).not.toContain('phonon-31m');
    expect(v.needIds.split(',')).not.toContain('pocket-tts');
    expect(firstRunLines(facts, {}).lines.map((x) => x.text)).not.toContain('Kokoro 82M ANE v3 (Core ML), 362 MB');
    expect(v.voiceNote).toContain('included Mesm voices');
    expect(calls).toEqual([]); expect(files.size).toBe(0);       // drawing the offer starts nothing
    // An explicit press is the only thing that starts one voice.
    await modelsAct('download', 'voice', 'phonon-31m', facts, storage);
    expect(begins().length).toBe(1);
    expect(begins()[0]).toMatchObject({ op: 'obSetupBegin', only: true, stages: ['voice'], picks: { voice: 'phonon-31m' } });
  });
  test('signed-out voiceOffer only lists compatible, downloadable voices', () => {
    const g: VoiceFacts = { ...f, memoryBytes: 4 * GIB, offers: offers().map((j) => j.job === 'voice' ? { ...j, options: [
      opt('too-big', 'Too big', 800_000_000, { withheld: true, minMemoryBytes: 8 * GIB }),
      opt('fits', 'Fits', 200_000_000, { withheld: true, minMemoryBytes: 2 * GIB }),
      opt('ready-one', 'Already here', 100_000_000, { withheld: false, ready: true }),
    ] } : j) };
    expect(view(g).voiceOffer.map((o) => o.id)).toEqual(['fits']);
    const tight: VoiceFacts = { ...g, memoryBytes: undefined, freeStorageBytes: requiredStorageBytes(200_000_000) - 1 };
    expect(view(tight).voiceOffer.map((o) => o.id)).toEqual([], 'a voice needing more free space than the phone has is not actionable');
  });
  test('M21 a blocked download records no agreement; after sign-out and with fresh facts without device telemetry the page behaves as before', async () => {
    const tight: VoiceFacts = { ...f, freeStorageBytes: requiredStorageBytes(351_000_000) - 1 };
    await modelsAct('download', 'voice', 'zeta', tight, storage);
    expect(files.has(CONSENT_FILE)).toBe(false); expect(begins().length).toBe(0);
    forgetModelTests();
    const fresh = view({ ...f });
    expect(fresh.storageWarning).toBe(''); expect(fresh.deviceNote).toBe('');
  });
  test('M22 native ModelRowFace draws licence credits only when present and gates row actions on state', () => {
    const { readFileSync } = require('node:fs');
    const mc = readFileSync(new URL('./models.contract', import.meta.url), 'utf8');
    const sc = readFileSync(new URL('./settings.contract', import.meta.url), 'utf8');
    expect(mc).toContain('if o.credit != ""\n                text o.credit testId=`md-credit-${s.section}-${o.id}`');
    expect(mc).toContain('if o.canDownload');
    expect(mc).toContain('if o.canTest');
    expect(mc).toContain('if o.canUse');
    expect(mc).toContain('if o.canRemove');
    expect(sc).toMatch(/component VoiceScreen[\s\S]*if inBrowser\n\s+ReadingVoiceSection\(\)\n\s+else\n\s+ModelsHome\(\)/);
    // Data side: a row with credit preserves it verbatim; a row without credit has ""
    const v = view();
    expect(row(v, 'transcriber', 'ear-two').credit).toBe('Ear two by Example Lab, CC BY 4.0.');
    expect(row(v, 'voice', 'zeta').credit).toBe('');
    expect(row(v, 'voice', 'zeta')).toMatchObject({ line: 'Not downloaded', canDownload: true, canUse: false, canTest: false, canRemove: false });
  });
});

// ---- the one page (docs/design/voice-and-models-one-page-2026-12-23.md, "What could go wrong"). Each line has a test below. ----
//  P1 The status says ready only when every job voice setup fetches has a model on the phone that passed its check: missing, failed, only downloaded and not offered are never "ready".
//  P2 The one button lists exactly what it fetches; its press agrees to those files and no others, before it starts, with the same stages and picks the first run sends.
//  P3 A press whose list no longer covers what is needed starts nothing and records nothing.
//  P4 One file that serves two jobs is one line, counted once, and never removed as unused while either job uses it.
//  P5 A Wi-Fi press starts nothing after the phone moved to mobile data.
//  P6 A second press while the first is starting, or while a download runs, starts nothing.
//  P7 Unknown memory or free space blocks nothing and shows no number.
//  P8 A withheld model is in no list, total or agreement.
//  P9 Removing unused models never takes the model in use or the only copy a job falls back on, and only what was listed.
//  P10 A failed agreement write starts nothing.
//  P11 A failure says what failed; "Try again" fetches only what is missing.
//  P12 The top of the page names no model and no internal job.
//  P13 The microphone check is reached from this page.
//  P14 The page has one entry in Settings, and All models is closed at first.
const withReady = (ids: string[], extra: Partial<Option> = {}, base: VoiceFacts = f): VoiceFacts => ({ ...base, offers: base.offers.map((j) => ({ ...j, options: j.options.map((o) => (ids.includes(o.id) ? { ...o, ready: true, ...extra } : o)) })) });
const NEEDED = ['ear-two', 'gate', 'zeta', 'lm', 'print'];
const press = async (g: VoiceFacts, ids: string = view(g).needIds, op = 'downloadAll') => modelsAct(op, '', ids, g, storage);

describe('P1 the status', () => {
  test('a new phone needs five downloads; every job on the phone (any of its models) is ready', () => {
    const v = view();
    expect(v.state).toBe('missing'); expect(v.status).toBe('Voice needs 5 more downloads.');
    expect(view(withReady(['ear-two', 'gate', 'zeta', 'lm'])).status).toBe('Voice needs 1 more download.');
    expect(view(withReady(NEEDED))).toMatchObject({ state: 'ready', status: 'Voice is ready on this phone.', need: [], needIds: '' });
    expect(view(withReady(['ear-live', 'gate', 'zeta', 'lm-big', 'lm-tiny', 'print'])).state).toBe('ready');
  });
  test('search is not part of voice', () => { expect(view(withReady(NEEDED), false).state).toBe('ready'); });
  test('never ready: one job missing, only downloaded (not checked), failed, running, or nothing listed', () => {
    expect(view(withReady(['ear-two', 'zeta', 'lm', 'print'])).state).toBe('missing');
    expect(view(withReady(NEEDED.filter((x) => x !== 'gate'), {}, withReady(['gate'], { ready: false, removable: true }))).state).toBe('missing');
    expect(view(withReady(['ear-two', 'zeta', 'lm', 'print'], {}, { ...f, modelRuns: [{ id: 'gate', state: 'failed', progress: 0, line: 'offline' }] })).state).toBe('failed');
    expect(view({ ...withReady(NEEDED.filter((x) => x !== 'gate')), setupStarted: true, setupFinished: false, modelRuns: [{ id: 'gate', state: 'preparing', progress: 1, line: '' }] }).state).toBe('downloading');
    expect(view({ ...f, offers: [] })).toMatchObject({ state: 'none', need: [], needIds: '' });
    expect(view({ ...f, offers: [] }).status).not.toContain('ready');
  });
  test('a job no model of which fits this phone is not "ready"', () => {
    const none = view({ ...withReady(['ear-two', 'zeta', 'lm', 'print']), offers: withReady(['ear-two', 'zeta', 'lm', 'print']).offers.map((j) => (j.job === 'bounds' ? { ...j, options: j.options.map((o) => ({ ...o, recommended: false })) } : j)) });
    expect(none.state).not.toBe('ready'); expect(none.needIds).toBe('');
  });
  test('it says what works meanwhile', () => {
    expect(view().statusNote).toContain('reads to you'); expect(view().statusNote).toContain('cannot talk');
    expect(view(withReady(['ear-two', 'gate'])).statusNote).toContain('You can talk to the radio');
  });
});

describe('P2 the one button', () => {
  test('lists plain names and sizes, one line per file, and the total', () => {
    const v = view();
    expect(v.need.map((l) => [l.id, l.text])).toEqual([['ear-two', 'Hearing you, 600 MB'], ['gate', 'Knowing when you speak, 2 MB'], ['zeta', 'The voice, 351 MB'], ['lm', 'Answering and quick decisions, 640 MB'], ['print', 'Knowing your voice, 8 MB']]);
    expect(v.needIds).toBe(NEEDED.join(','));
    expect(v.needLabel).toBe('Download everything, 1.6 GB');
    expect(v.needSource).toContain('Example Hub');
  });
  test('a press records an agreement for exactly the listed files and then starts them with the first run\'s picks', async () => {
    await press(f);
    for (const id of NEEDED) expect((await modelsAgreement(storage, id)).ok).toBe(true);
    for (const id of ['ear-one', 'ear-live', 'lm-big', 'lm-tiny', 'zeta-lite', 'embedder', 'search', 'voice']) expect((await modelsAgreement(storage, id)).ok).toBe(false);
    expect(begins()).toEqual([{ op: 'obSetupBegin', only: true, stages: ['voice', 'transcriber', 'bounds', 'decision', 'responder'], picks: { voice: 'zeta', transcriber: 'ear-two', bounds: 'gate', decision: 'lm', responder: 'lm' }, speaker: true }]);
    const at = calls.findIndex((c) => c.op === 'obSetupBegin'), agreed = calls.slice(0, at).filter((c) => c.op === 'obConsent').pop() as { agreed: Record<string, string> };
    expect(Object.keys(agreed.agreed).sort()).toEqual([...NEEDED].sort());                  // on disk and at the door before anything starts
  });
  test('only what is missing is listed and fetched', async () => {
    const g = withReady(['ear-one', 'gate', 'lm']);
    expect(view(g).need.map((l) => l.id)).toEqual(['zeta', 'print']);
    await press(g);
    expect(begins()).toEqual([{ op: 'obSetupBegin', only: true, stages: ['voice'], picks: { voice: 'zeta' }, speaker: true }]);
    expect((await modelsAgreement(storage, 'ear-two')).ok).toBe(false);
  });
});

describe('P3, P5, P6, P7, P8, P10 the press is careful', () => {
  test('P3 a list that no longer covers what is needed starts nothing', async () => {
    await press(f, 'ear-two,gate');
    expect(begins().length).toBe(0); expect(files.size).toBe(0);
    await press(f, '');
    expect(begins().length).toBe(0);
  });
  test('P3 the facts are read at the press: fewer needed than listed still starts, and only the needed', async () => {
    live = withReady(['zeta']) as never;
    await press(f, view(f).needIds);
    expect(begins()[0]).toMatchObject({ picks: { transcriber: 'ear-two' } }); expect((begins()[0] as { picks: Record<string, string> }).picks.voice).toBeUndefined();
    expect((await modelsAgreement(storage, 'zeta')).ok).toBe(false);
  });
  test('P5 on mobile data the button says so; the Wi-Fi press starts nothing; the mobile press records the mobile agreement', async () => {
    const m = { ...f, onWiFi: false };
    expect(view(m).needLabel).toBe('Download everything on mobile data, 1.6 GB'); expect(view(m).needMobile).toContain('mobile data'); expect(view().needMobile).toBe('');
    live = m as never;
    await press(f, view(f).needIds);                                                       // drawn on Wi-Fi, pressed on mobile data
    expect(begins().length).toBe(0); expect(files.size).toBe(0);
    await press(m, view(m).needIds, 'downloadAllMobile');
    expect(begins().length).toBe(1); expect((await modelsAgreement(storage, 'gate')).mobile).toBe(true);
  });
  test('P6 two presses at once start once', async () => {
    await Promise.all([press(f), press(f)]);
    expect(begins().length).toBe(1);
  });
  test('P6 no button and no start while a download runs', async () => {
    const busy: VoiceFacts = { ...f, setupStarted: true, setupFinished: false, modelRuns: [{ id: 'gate', state: 'downloading', progress: 0.4, line: '' }] };
    expect(view(busy).state).toBe('downloading'); expect(view(busy).needIds).toBe('');
    await press(busy, NEEDED.join(',')); expect(begins().length).toBe(0); expect(files.size).toBe(0);
    const voiceprintOnly: VoiceFacts = { ...f, modelRuns: [{ id: 'print', state: 'downloading', progress: 0, line: '' }] };
    await press(voiceprintOnly, NEEDED.join(',')); expect(begins().length).toBe(0);
  });
  test('P7 unknown memory and free space: the button is there and no free number is shown', async () => {
    const v = view(withReady(['gate']));
    expect(v.needBlocked).toBe(''); expect(v.needIds).not.toBe(''); expect(v.storageLine).toBe('Models use about 2 MB.');
    expect(view().storageLine).toBe('No models are downloaded yet.');
    expect(view({ ...withReady(['gate']), freeStorageBytes: 45_000_000_000 }).storageLine).toBe('Models use about 2 MB. 45.0 GB free.');
  });
  test('P7 known short space: the words, no button, nothing recorded', async () => {
    const tight: VoiceFacts = { ...f, freeStorageBytes: 500_000_000 };
    expect(view(tight).needBlocked).toContain('free space');
    await press(tight, NEEDED.join(','));
    expect(begins().length).toBe(0); expect(files.size).toBe(0);
  });
  test('P8 a withheld model is in no list, total or agreement', async () => {
    const only: VoiceFacts = { ...f, offers: offers().map((j) => (j.job === 'voice' ? { ...j, options: j.options.map((o) => ({ ...o, recommended: o.id === 'zeta-lite' })) } : j)) };
    expect(view(only).needIds).not.toContain('zeta-lite');
    await press(only); expect((await modelsAgreement(storage, 'zeta-lite')).ok).toBe(false);
  });
  test('P10 a failed agreement write starts nothing', async () => {
    const bad = { fs: { ...(storage as { fs: Record<string, unknown> }).fs, atomicWriteFile: async () => { throw new Error('ENOSPC'); }, writeFile: async () => { throw new Error('ENOSPC'); } } } as never;
    const after = await modelsAct('downloadAll', '', NEEDED.join(','), f, bad);
    expect(begins().length).toBe(0);
    expect(after.statusNote).toBe(NOT_RECORDED_LINE);                                            // a press that did nothing says so
    await press(f); expect((await modelsPage(f, storage)).statusNote).not.toBe(NOT_RECORDED_LINE);   // until the next press
  });
});

describe('P11 failure and progress', () => {
  test('the status says what failed, and the button is Try again for only what is missing', () => {
    const g: VoiceFacts = { ...withReady(['ear-two', 'zeta', 'lm', 'print']), modelRuns: [{ id: 'gate', state: 'failed', progress: 0, line: 'The download failed (offline).' }] };
    const v = view(g);
    expect(v).toMatchObject({ state: 'failed', status: 'Knowing when you speak did not download.', statusNote: 'The download failed (offline).', needLabel: 'Try again, 2 MB', needIds: 'gate' });
  });
  test('a first-run-style run that fell back to the built-in model is a failure too', () => {
    const rows = [{ stage: 'bounds', name: 'x', model: 'Level', sizeLabel: 'Built in', state: 'ready', statusLine: 'Using Level detector built in. The download failed (offline)', numbers: '', progress: 1, isFallback: true, canRetry: true, canFallback: false }];
    const v = view({ ...withReady(['ear-two', 'zeta', 'lm', 'print']), setupStarted: true, setupFinished: true, rows });
    expect(v).toMatchObject({ state: 'failed', status: 'Knowing when you speak did not download.', statusNote: 'The download failed (offline)' });
  });
  test('P13 downloading says how far along it is', async () => {
    await press(f);
    const running = (done: string[]): VoiceFacts => ({ ...withReady(done), setupStarted: true, setupFinished: false, modelRuns: NEEDED.filter((x) => !done.includes(x)).map((id) => ({ id, state: 'downloading', progress: 0.2, line: '' })) });
    expect(view(running(['ear-two'])).status).toBe('Downloading 2 of 5.');
    expect(view(running([])).status).toBe('Downloading 1 of 5.');
  });
  test('one row downloaded after the whole batch is not counted as part of it', async () => {
    await press(f); await modelsAct('download', 'voice', 'zeta', f, storage);
    expect(view({ ...f, setupStarted: true, setupFinished: false, modelRuns: [{ id: 'zeta', state: 'downloading', progress: 0.1, line: '' }] }).status).toBe('Downloading.');
  });
  test('a run this page did not press says only that it is downloading', () => {
    expect(view({ ...f, setupStarted: true, setupFinished: false, modelRuns: [{ id: 'gate', state: 'downloading', progress: 0.1, line: '' }] }).status).toBe('Downloading.');
  });
});

describe('P4, P9 storage and removal', () => {
  const all = ['ear-two', 'ear-one', 'ear-live', 'gate', 'zeta', 'lm', 'lm-tiny', 'print', 'embedder'];
  const phone = (inUse: string[]): VoiceFacts => withReady(inUse, { inUse: true, removable: false }, withReady(all.filter((x) => !inUse.includes(x)), { removable: true }));
  test('P4 a shared file is counted once', () => {
    expect(view(withReady(['lm'], { removable: true })).storageLine).toBe('Models use about 640 MB.');
  });
  test('P4, P9 unused excludes what is in use for either job, and keeps the only copy of a job', async () => {
    const g = phone(['ear-two', 'ear-live', 'zeta', 'lm']);
    const v = view(g, true);
    expect(v.unused.map((u) => u.id)).toEqual(['ear-one', 'lm-tiny']);
    expect(v.unusedLabel).toBe(`Remove unused models, ${sizeLabel(481_400_000 + 229_000_000)}`);
    embedPresent = true;
    await modelsAct('removeUnused', '', v.unusedIds, g, storage);
    expect(calls.filter((c) => c.op === 'obRemoveModel')).toEqual([{ op: 'obRemoveModel', id: 'ear-one' }, { op: 'obRemoveModel', id: 'lm-tiny' }]);
  });
  test('P9 with nothing in use yet (only downloaded) one model of every job stays', () => {
    const g = withReady(all, { removable: true });
    const ids = view(g, true).unused.map((u) => u.id);
    for (const keep of ['ear-two', 'ear-live', 'gate', 'zeta', 'lm', 'print', 'embedder']) expect(ids).not.toContain(keep);
    expect(ids).toEqual(['ear-one', 'lm-tiny']);
  });
  test('P9 only what was listed is removed, and nothing while a download runs', async () => {
    const g = phone(['ear-two', 'ear-live', 'zeta', 'lm']);
    await modelsAct('removeUnused', '', 'ear-one', g, storage);
    expect(calls.filter((c) => c.op === 'obRemoveModel')).toEqual([{ op: 'obRemoveModel', id: 'ear-one' }]); calls = [];
    await modelsAct('removeUnused', '', 'ear-two,gate,zeta', g, storage);
    expect(calls.filter((c) => c.op === 'obRemoveModel').length).toBe(0);
    const busy = { ...g, setupStarted: true, setupFinished: false };
    expect(view(busy, true).unused).toEqual([]);
    await modelsAct('removeUnused', '', 'ear-one', busy, storage);
    expect(calls.filter((c) => c.op === 'obRemoveModel').length).toBe(0);
  });
});

describe('P12, P13, P14 the page', () => {
  test('P12 the top of the page names no model and no internal job', () => {
    const v = view({ ...f, modelRuns: [{ id: 'gate', state: 'failed', progress: 0, line: 'offline' }] });
    const top = [v.status, v.statusNote, v.needLabel, v.needSource, v.needBlocked, v.needMobile, v.storageLine, v.unusedLabel, ...v.need.map((l) => l.text)].join(' ');
    for (const name of ['Ear', 'Zeta', 'Small LM', 'Print,', 'transcriber', 'bounds', 'responder', 'speaker']) expect(top).not.toContain(name);
  });
  test('P13 the microphone check asks native to start and to stop it', async () => {
    await modelsAct('mic', '', '', f, storage); await modelsAct('micStop', '', '', f, storage);
    expect(calls.filter((c) => String(c.op).startsWith('obMic'))).toEqual([{ op: 'obMicStart' }, { op: 'obMicStop' }]); expect(begins().length).toBe(0);
  });
  test('P14 one entry in Settings, All models closed at first, no tabs', () => {
    const { readFileSync } = require('node:fs');
    const read = (n: string): string => readFileSync(new URL(n, import.meta.url), 'utf8');
    const sc = read('./settings.contract'), mc = read('./models.contract'), members = read('./members-consent.contract');
    expect(sc).not.toContain('settings-setup-voice');
    expect(sc.match(/NavRow\(address="settings:voice"/g)!.length).toBe(1);
    expect(members).toContain('state mdOpen = false');
    expect(mc).toContain('if mdOpen');
    expect(mc + members).not.toMatch(/mdTab|ModelsTab|mv-tab/);
  });
  test('the page source reads facts, never fetches (the page is drawn, nothing starts)', async () => {
    await modelsPage(f, storage);
    expect(begins().length).toBe(0); expect(calls.filter((c) => c.op === 'obRemoveModel' || c.op === 'obMicStart').length).toBe(0);
  });
});
