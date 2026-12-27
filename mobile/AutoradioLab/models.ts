// Settings > Voice and models: the ONE page for voice (design: docs/design/voice-and-models-one-page-2026-12-23.md). The top says in one sentence whether voice works, one button fetches everything missing,
// then the voice, the storage, and, closed at first, "All models": one list by job with every option the model list holds (owner, 2026-11-24: "all the models should be accessible and testable in the voices and models page"),
// each with Download, Use, Test, Remove and its licence line. This file writes no model's name, size or credit (offers.ts: the native side reads the list).
//   Download    the person's press on a row is the agreement to THAT model's files (consent.ts, keyed by the model id; search keeps the key "search"); "Download everything" is the agreement to exactly the files listed beside it.
//   Use/Test/Remove  as before; native does them.
// Nothing downloads without a press, and each agreement is on disk before anything starts.
//
// READY, per job (from the native code, AutoradioKit): the jobs are the ones voice setup fetches (every offered job but search, withheld-only jobs aside). A job is done when ANY of its models is `ready`, which native writes only
// after the model passed its check on this phone (a file that is only on disk is not ready; the voice print, which has no check, is its files). Hearing you and knowing when you speak are what the bar's microphone needs
// (`hearingReady`, spine.contract); until then the radio reads with its included Mesm voices (which need no download) and cannot be talked to. The voice job is done by a neural voice; until then the included Mesm voices speak.
import type { Storage } from './app.contract.d.ts';
import { agreementKey, consentAgree, consentPick, consentPicks, consentView, NOT_RECORDED_LINE } from './consent.ts';
import { accountGeneration, nativeLater } from './api.ts';
import { kickSearch, testSearch } from './search-kick.ts';
import { clock } from './clock.ts';   // the time a data source may know: the device's own, handed in as a fact
import { noVoice, type ModelTest, type VoiceFacts } from './onboarding.ts';
import { deviceMemoryLabel, fitsDeviceMemory, forFirstRun, needsForDevice, requiredStorageBytes, selectForDevice, setupBytes, sizeLabel, storageHeadroom, STAGE_JOBS, type OfferJob, type Option } from './offers.ts';

export { sizeLabel };
export type ModelRow = {
  id: string; job: string; section: string; name: string; size: string; tag: string; source: string; credit: string; note: string; state: string; line: string; progress: number;
  canDownload: boolean; canUse: boolean; canRemove: boolean; canTest: boolean; downloadLabel: string; mobileLine: string; storageLine: string; testing: boolean; testLine: string;
};
export type ModelSection = { section: string; job: string; title: string; why: string; options: ModelRow[] };
export type FirstLine = { id: string; text: string; credit: string };
export type ModelsView = {
  jobs: ModelSection[]; rev: number; voiceReady: boolean; includedVoice: boolean; hearingReady: boolean; setupTotal: string; voiceNote: string; deviceNote: string; storageWarning: string; lines: FirstLine[]; voiceOffer: ModelRow[];
  /** The top of the page. `state`: ready | missing | downloading | failed | none (nothing can be fetched here). */
  state: string; status: string; statusNote: string;
  /** The one button: what it fetches (one line per file), its total, and the ids its press agrees to (empty: no button). */
  need: FirstLine[]; needIds: string; needLabel: string; needSource: string; needMobile: string; needBlocked: string;
  storageLine: string; unused: FirstLine[]; unusedIds: string; unusedLabel: string;
};

const ORDER = ['transcriber', 'live', 'bounds', 'voice', 'responder', 'decision', 'speaker', 'search'];
const TITLES: Record<string, [string, string]> = {
  transcriber: ['Hearing you', 'Turns what you say into words when you stop speaking. Until one is on this phone the radio uses Apple\'s recogniser.'],
  live: ['Live words as you speak', 'Shows words while you are still talking, so the radio can tell when you are done.'],
  bounds: ['Knowing when you speak', 'Tells your voice from silence, so the radio knows when to listen.'],
  voice: ['The voice', 'What the radio speaks with. Included voices work without a download; optional larger voices can be downloaded here.'],
  responder: ['The answering model', 'Answers while the computer works, on this phone.'],
  decision: ['Quick decisions', 'A small model that decides what to do with what you said.'],
  speaker: ['Knowing your voice', 'Tells your voice from a TV or another person. Your voice print stays on this phone.'],
  search: ['Search on this phone', 'Finds your stories, documents and mail on the phone without sending the question anywhere.'],
};
/** The plain name of a job in the top of the page. */
const PLAIN: Record<string, string> = { transcriber: 'Hearing you', bounds: 'Knowing when you speak', voice: 'The voice', decision: 'Quick decisions', responder: 'Answering', speaker: 'Knowing your voice' };
/** The native job a section runs as (live words are the recogniser job). */
const nativeJob = (section: string): string => (section === 'live' ? 'transcriber' : section);
/** The first run's one line when every voice option is withheld from automatic setup (it uses included voices; explicit opt-in offers are in onboarding and Settings). */
export const VOICE_NOTE = "The radio uses the voices included on this device for now. More voices are in Settings, Voice and models.";
export const MESM_VOICE_NOTE = "The radio uses its included Mesm voices for now. More voices are in Settings, Voice and models.";

/** The tests Exact runs itself (search: the index is shared code); native's are in the facts. */
const local = new Map<string, ModelTest>();
/** Sign-out (account.ts WIPES): the test lines belong to the account that ran them. */
export const forgetModelTests = (): void => { local.clear(); batch = null; notKept = null; };
/** The files the last "Download everything" press asked for, so the status can say how far along it is. */
let batch: { gen: number; ids: string[] } | null = null;
/** The line for a press whose agreement could not be kept: said until the next press. */
let notKept: number | null = null;
/** A press is between its read of the facts and its start: a second one does nothing. */
let starting = false;
const ACTIVE = ['downloading', 'waiting', 'preparing'];
/** A download is running (voice setup, or the voice print, which is fetched beside it). */
const running = (f: VoiceFacts): boolean => (f.setupStarted && !f.setupFinished) || !!f.modelRuns?.some((r) => ACTIVE.includes(r.state));
const seconds = (ms: number): string => `${(ms / 1000).toFixed(1)} s`;

function row(f: VoiceFacts, j: OfferJob, o: Option, section: string, blocked: boolean, listed: string[] = []): ModelRow {
  const run = f.modelRuns?.find((r) => r.id === o.id);
  const test = local.get(`${j.job}:${o.id}`) ?? f.modelTests?.find((t) => t.key === `${j.job}:${o.id}`);
  const stage = STAGE_JOBS.includes(j.job);
  const running = !!run && (run.state === 'downloading' || run.state === 'waiting' || run.state === 'preparing');
  const failed = !o.ready && !running && run?.state === 'failed';
  const state = running ? 'downloading' : o.ready ? (o.inUse ? 'inuse' : 'ready') : failed ? 'failed' : 'none';
  const waits = !o.ready && !running && stage && blocked;
  const freeKnown = typeof f.freeStorageBytes === 'number' && Number.isFinite(f.freeStorageBytes) && f.freeStorageBytes > 0;
  const optionHeadroom = requiredStorageBytes(o.bytes);
  const noSpace = freeKnown && !o.ready && !running && optionHeadroom > f.freeStorageBytes!;
  const storageLine = noSpace ? `This download needs about ${sizeLabel(optionHeadroom)} of free space, and this phone has about ${sizeLabel(f.freeStorageBytes!)} free. Free up about ${sizeLabel(optionHeadroom - f.freeStorageBytes!)} first.` : '';
  const line = state === 'downloading' ? (run!.state === 'downloading' && run!.progress > 0 ? `Downloading, ${Math.round(run!.progress * 100)}%` : 'Getting ready')
    : state === 'inuse' ? 'In use' : state === 'ready' ? 'On this phone' : state === 'failed' ? (run!.line || 'The download did not finish.') : waits ? 'Waiting for the download in progress' : 'Not downloaded';
  const testing = !!test && (test.state === 'recording' || test.state === 'working' || test.state === 'testing');
  const testLine = !test ? '' : testing ? test.line : test.ms > 0 ? `${test.line} (${seconds(test.ms)})` : test.line;
  const tag = [listed.includes(o.id) ? 'In the download above' : '', o.recommended ? 'Recommended for this phone' : '', o.withheld ? 'Optional' : ''].filter(Boolean).join('. ');
  return {
    id: o.id, job: j.job, section, name: o.model, size: o.sizeLabel, tag, source: j.host, credit: o.credit ?? '', note: o.note ?? '', state, line, progress: state === 'downloading' ? (run?.progress ?? 0) : 0,
    canDownload: !o.ready && !running && !waits && !noSpace, canUse: o.ready && !o.inUse && section !== 'speaker' && section !== 'search', canRemove: o.removable === true && o.ready,
    canTest: o.ready && !testing, downloadLabel: f.onWiFi ? 'Download' : 'Download on mobile data',
    mobileLine: f.onWiFi ? '' : `You are on mobile data. This will use about ${sizeLabel(o.bytes)} of your plan.`, storageLine, testing, testLine,
  };
}

/** The offers with the search model's state taken from its file (the native offer does not say it). */
const offersOf = (f: VoiceFacts, searchPresent: boolean | null): OfferJob[] => f.offers.map((j) => (j.job === 'search' && searchPresent !== null ? { ...j, options: j.options.map((o) => ({ ...o, ready: searchPresent })) } : j));
const freeBytes = (f: VoiceFacts): number => (typeof f.freeStorageBytes === 'number' && Number.isFinite(f.freeStorageBytes) && f.freeStorageBytes > 0 ? f.freeStorageBytes : 0);

/** What voice still needs, from the facts alone: the jobs voice setup fetches that have no checked model, the file each would fetch (offers.ts chooses it, as the first run does), one line per file. */
function missingVoice(f: VoiceFacts, picks: Record<string, string>): { jobs: OfferJob[]; unmet: OfferJob[]; files: { id: string; titles: string[]; bytes: number; host: string }[] } {
  const jobs = forFirstRun(f.offers).filter((j) => j.group !== 'search');
  const unmet = jobs.filter((j) => !j.options.some((o) => o.ready));
  const files: { id: string; titles: string[]; bytes: number; host: string }[] = [];
  for (const j of unmet) {
    const o = needsForDevice(j, picks, f.memoryBytes);
    if (!o) continue;
    const same = files.find((x) => x.id === o.id);
    if (same) same.titles.push(PLAIN[j.job] ?? j.job); else files.push({ id: o.id, titles: [PLAIN[j.job] ?? j.job], bytes: o.bytes, host: j.host });
  }
  return { jobs, unmet, files };
}
const joined = (titles: string[]): string => titles.map((t, i) => (i === 0 ? t : t.charAt(0).toLowerCase() + t.slice(1))).join(' and ');

/** What a job's download said when it failed: the row's own reason, or, for a run that fell back to the built-in model, the setup row's. */
function failureOf(f: VoiceFacts, j: OfferJob, id: string): string | undefined {
  const run = f.modelRuns?.find((r) => r.id === id);
  if (run?.state === 'failed') return run.line || 'The download did not finish.';
  if (running(f) || !f.setupFinished) return undefined;
  const r = f.rows.find((x) => x.stage === j.job && x.isFallback);
  return r ? r.statusLine.replace(/^Using [^.]*(?:\.[^ .][^.]*)*\.\s*/, '') || 'The download did not finish.' : undefined;
}

/** The models on the phone that nothing needs: removable, not in use for any job, and never the only checked model a section falls back on. */
function unusedModels(sections: { section: string; job: OfferJob; options: Option[] }[], picks: Record<string, string>, memoryBytes: number | undefined): { id: string; section: string; bytes: number }[] {
  const all = sections.flatMap((s) => s.options);
  const used = new Set(all.filter((o) => o.inUse).map((o) => o.id));
  const kept = new Set<string>();
  for (const s of sections) {
    const ready = s.options.filter((o) => o.ready);
    if (ready.length === 0 || ready.some((o) => used.has(o.id))) continue;
    const keep = selectForDevice({ ...s.job, options: ready }, picks, memoryBytes) ?? ready[0];
    kept.add(keep.id);
  }
  const out: { id: string; section: string; bytes: number }[] = [];
  for (const s of sections) for (const o of s.options) if (o.removable === true && !used.has(o.id) && !kept.has(o.id) && !out.some((x) => x.id === o.id)) out.push({ id: o.id, section: s.section, bytes: o.bytes });
  return out;
}

/** The view, from the facts alone (M1: it calls nothing). `searchPresent`: the native state of the search file, when known. */
export function modelsView(f: VoiceFacts, searchPresent: boolean | null, rev: number, picks: Record<string, string> = {}): ModelsView {
  const offers = offersOf(f, searchPresent);
  const blocked = f.setupStarted && !f.setupFinished;
  const busy = running(f);
  const need = missingVoice({ ...f, offers }, picks);
  const needed = need.files.map((x) => x.id);
  const sections: { section: string; job: OfferJob; options: Option[] }[] = [];
  for (const section of ORDER) {
    const j = offers.find((x) => x.job === nativeJob(section));
    if (!j) continue;
    const mine = j.job === 'transcriber' ? j.options.filter((o) => (o.streams === true) === (section === 'live')) : j.options;
    if (mine.length > 0) sections.push({ section, job: j, options: mine });
  }
  const jobs: ModelSection[] = sections.map(({ section, job: j, options }) => {
    const [title, why] = TITLES[section] ?? [section, ''];
    return { section, job: j.job, title, why, options: options.map((o) => row(f, j, o, section, blocked, busy ? [] : needed)) };
  });

  const bytes = need.files.reduce((n, x) => n + x.bytes, 0);
  const headroom = storageHeadroom(need.unmet, picks, f.freeStorageBytes, f.memoryBytes);
  const failures = need.unmet.flatMap((j) => { const o = needsForDevice(j, picks, f.memoryBytes); const why = o ? failureOf(f, j, o.id) : undefined; return why ? [{ title: PLAIN[j.job] ?? j.job, why }] : []; });
  const hears = !need.unmet.some((j) => j.job === 'transcriber' || j.job === 'bounds');

  let state = 'ready', status = 'Voice is ready on this phone.', statusNote = '';
  if (offers.length === 0) { state = 'none'; status = 'The voice downloads are not available just now.'; }
  else if (busy) {
    state = 'downloading';
    const ids = batch && batch.gen === accountGeneration() ? batch.ids : [];
    const onPhone = new Set(offers.flatMap((j) => j.options.filter((o) => o.ready).map((o) => o.id)));
    const active = f.modelRuns?.filter((r) => ACTIVE.includes(r.state)) ?? [];
    status = ids.length > 0 && active.some((r) => ids.includes(r.id)) ? `Downloading ${Math.min(ids.filter((x) => onPhone.has(x)).length + 1, ids.length)} of ${ids.length}.` : 'Downloading.';
    statusNote = 'You can leave this page. The download carries on.';
  } else if (failures.length > 0) {
    state = 'failed'; status = `${joined(failures.map((x) => x.title))} did not download.`; statusNote = failures[0].why;
  } else if (need.unmet.length > 0) {
    state = need.files.length > 0 ? 'missing' : 'none';
    status = need.files.length === 0 ? 'Some of voice is not available on this phone.' : need.files.length === 1 ? 'Voice needs 1 more download.' : `Voice needs ${need.files.length} more downloads.`;
    statusNote = !hears ? (f.includedVoice === true ? 'Until then the radio reads with its included Mesm voices, and you cannot talk to it.' : 'Until then the radio reads to you, and you cannot talk to it.') : 'You can talk to the radio now.';
  }

  const offering = !busy && need.files.length > 0;
  const needLabel = !offering ? '' : `${state === 'failed' ? 'Try again' : 'Download everything'}${f.onWiFi ? '' : ' on mobile data'}, ${sizeLabel(bytes)}`;

  const unique = new Map<string, number>();
  for (const s of sections) for (const o of s.options) if (o.ready || o.removable === true) unique.set(o.id, o.bytes);
  const used = [...unique.values()].reduce((n, x) => n + x, 0);
  const free = freeBytes(f);
  const storageLine = offers.length === 0 ? '' : `${used > 0 ? `Models use about ${sizeLabel(used)}.` : 'No models are downloaded yet.'}${free > 0 ? ` ${sizeLabel(free)} free.` : ''}`;
  const unused = busy ? [] : unusedModels(sections, picks, f.memoryBytes);
  const unusedBytes = unused.reduce((n, x) => n + x.bytes, 0);
  const nameOf = (id: string): string => sections.flatMap((s) => s.options).find((o) => o.id === id)?.model ?? id;

  const first = firstRunLines(f, picks);
  const deviceTierLabel = deviceMemoryLabel(f.memoryBytes);
  const deviceParts = [deviceTierLabel, free > 0 ? `About ${sizeLabel(free)} of storage is free` : ''].filter((x) => x !== '');
  const deviceNote = deviceParts.length > 0 ? `${deviceParts.join(' · ')}.` : '';
  const voiceJob = offers.find((j) => j.job === 'voice');
  // The signed-out welcome's larger-voice offer is an explicit opt-in list, not the automatic first run: it includes withheld
  // library voices (which forFirstRun keeps out of setup) when they fit this phone and can be pressed now, each with its size.
  const voiceOffer: ModelRow[] = voiceJob
    ? voiceJob.options
      .filter((o) => !o.ready && fitsDeviceMemory(o, f.memoryBytes))
      .map((o) => row(f, voiceJob, o, 'voice', blocked))
      .filter((r) => r.canDownload)
    : [];
  return {
    jobs, rev, voiceReady: f.voiceReady, includedVoice: f.includedVoice === true, hearingReady: f.hearingReady, setupTotal: first.total, lines: first.lines,
    deviceNote, storageWarning: storageHeadroom(offers, picks, f.freeStorageBytes, f.memoryBytes).warning,
    voiceNote: offers.some((j) => j.job === 'voice') && !forFirstRun(offers).some((j) => j.job === 'voice') ? (f.includedVoice === true ? MESM_VOICE_NOTE : VOICE_NOTE) : '',
    voiceOffer,
    state, status, statusNote,
    need: offering ? need.files.map((x) => ({ id: x.id, text: `${joined(x.titles)}, ${sizeLabel(x.bytes)}`, credit: '' })) : [],
    needIds: offering && headroom.fits ? needed.join(',') : '',
    needLabel: offering && headroom.fits ? needLabel : '',
    needSource: offering ? `From ${[...new Set(need.files.map((x) => x.host))].join(' and ')}. These are data files, not apps. Their names and licences are under All models.` : '',
    needMobile: offering && !f.onWiFi ? `You are on mobile data. This will use about ${sizeLabel(bytes)} of your plan.` : '',
    needBlocked: offering ? headroom.warning : '',
    storageLine,
    unused: unused.map((x) => ({ id: x.id, text: `${nameOf(x.id)}, ${sizeLabel(x.bytes)}`, credit: '' })),
    unusedIds: unused.map((x) => x.id).join(','),
    unusedLabel: unused.length > 0 ? `Remove unused models, ${sizeLabel(unusedBytes)}` : '',
  };
}

/** The first run's lines: the chosen (the person's pick, else the recommended) option of each job that is not on the phone, each file once, and their total. A withheld option is not the first run's. Search is not part of it. */
export function firstRunLines(f: VoiceFacts, picks: Record<string, string>): { lines: FirstLine[]; total: string } {
  const shown = forFirstRun(f.offers).filter((j) => j.group !== 'search');
  const seen = new Set<string>(); const lines: FirstLine[] = [];
  for (const j of shown) {
    const o = needsForDevice(j, picks, f.memoryBytes);
    if (o && !seen.has(o.id)) { seen.add(o.id); lines.push({ id: o.id, text: `${o.model}, ${o.sizeLabel}`, credit: o.credit ?? '' }); }
  }
  const bytes = setupBytes(f.offers, picks, f.memoryBytes);
  return { lines, total: bytes === 0 ? '' : sizeLabel(bytes) };
}

const present = async (): Promise<boolean | null> => {
  const later = nativeLater();
  if (!later) return null;
  try { const r = (await later({ op: 'embedState' })) as { present?: unknown } | null; return r && typeof r === 'object' ? r.present === true : null; } catch { return null; }
};
/** Source: the page. */
export async function modelsPage(facts: VoiceFacts | null | undefined, storage: Storage | undefined): Promise<ModelsView> {
  const c = await consentView(storage);
  const v = modelsView({ ...noVoice(), ...(facts ?? {}) }, await present(), c.rev, await consentPicks(storage));
  return notKept === accountGeneration() ? { ...v, statusNote: NOT_RECORDED_LINE } : v;
}

/** The voice side's facts now (the network path, the offers), or the page's own when native answers nothing (a web build). */
async function liveFacts(later: ReturnType<typeof nativeLater>, page: VoiceFacts): Promise<VoiceFacts> {
  try { const r = (await later?.({ op: 'obFacts' })) as Partial<VoiceFacts> | null | undefined; if (r && typeof r === 'object' && Array.isArray(r.offers)) return { ...noVoice(), ...(r as VoiceFacts) }; } catch { /* the page's */ }
  return page;
}

/** The press on the one button: agree to exactly the files listed (and still needed), then start them with the picks the first run sends (onboarding.ts). */
async function downloadAll(mobile: boolean, listed: string[], f: VoiceFacts, present_: boolean | null, storage: Storage | undefined): Promise<void> {
  if (starting || running(f)) return;                                                             // P6
  starting = true;
  try {
    const picks = await consentPicks(storage);
    const offers = offersOf(f, present_);
    const need = missingVoice({ ...f, offers }, picks);
    const ids = need.files.map((x) => x.id);
    if (ids.length === 0 || ids.some((id) => !listed.includes(id))) return;                        // P3: what is fetched is what was listed
    if (!mobile && !f.onWiFi) return;                                                             // P5
    if (!storageHeadroom(need.unmet, picks, f.freeStorageBytes, f.memoryBytes).fits) return;
    for (const id of ids) if (!(await consentAgree(id, mobile && !f.onWiFi, storage))) { notKept = accountGeneration(); return; }    // P10: on disk before anything is fetched, and the page says so
    const chosen: Record<string, string> = {};
    for (const j of need.unmet) { const o = needsForDevice(j, picks, f.memoryBytes); if (o && STAGE_JOBS.includes(j.job)) chosen[j.job] = o.id; }
    const speaker = need.unmet.some((j) => j.job === 'speaker');
    batch = { gen: accountGeneration(), ids };
    try { await nativeLater()?.({ op: 'obSetupBegin', only: true, stages: STAGE_JOBS.filter((j) => j in chosen), picks: chosen, speaker }); }
    catch { /* the facts say it did not start */ }
  } finally { starting = false; }
}

/** The press. `op`: download | downloadMobile | use | remove | test (a row: `section`, `id`); downloadAll | downloadAllMobile | removeUnused (`id`: the ids listed beside the button, by commas); mic | micStop. Returns the page after it. */
export async function modelsAct(op: string, section: string, id: string, facts: VoiceFacts | null | undefined, storage: Storage | undefined): Promise<ModelsView> {
  notKept = null;
  const later = nativeLater();
  const f = await liveFacts(later, { ...noVoice(), ...(facts ?? {}) });                       // M11: the facts as they are at the press, not as the page was drawn
  if (op === 'mic' || op === 'micStop') {                                                     // native: only it has the microphone (askMicrophone); the facts carry what it heard
    try { await later?.({ op: op === 'mic' ? 'obMicStart' : 'obMicStop' }); } catch { /* the facts say it did not start */ }
    return modelsPage(f, storage);
  }
  if (op === 'downloadAll' || op === 'downloadAllMobile') {
    await downloadAll(op === 'downloadAllMobile', id.split(','), f, await present(), storage);
    return modelsPage(f, storage);
  }
  const v = modelsView(f, await present(), 0, await consentPicks(storage));
  if (op === 'removeUnused') {
    const listed = id.split(',');
    for (const x of v.unused) if (listed.includes(x.id)) { try { await later?.({ op: 'obRemoveModel', id: x.id }); } catch { /* the facts say it is still there */ } }
    return modelsPage(f, storage);
  }
  const r = v.jobs.find((s) => s.section === section)?.options.find((o) => o.id === id);
  if (!r) return modelsPage(f, storage);                                                        // M6: an id that is not offered
  const job = r.job;
  if (op === 'download' || op === 'downloadMobile') {
    const mobile = op === 'downloadMobile';
    if (r.canDownload && (mobile || f.onWiFi)) {                                                // M5: on mobile data only the mobile press starts anything
      if (!(await consentAgree(agreementKey(job, id), mobile && !f.onWiFi, storage))) { notKept = accountGeneration(); return modelsPage(f, storage); }   // M12: not recorded, nothing starts, and the page says so
      batch = null;                                                                                // one row is not the whole batch: its progress is its own
      if (job === 'search') kickSearch(storage);
      else if (later) {
        const speaker = job === 'speaker';
        const stages = STAGE_JOBS.includes(job) ? [job] : [];
        const picks: Record<string, string> = STAGE_JOBS.includes(job) ? { [job]: id } : {};
        try { await later({ op: 'obSetupBegin', only: true, stages, picks, speaker, row: true }); }       // row: this press fails as itself (no wait, no fallback in its place)
         catch { /* the facts say it did not start */ }
      }
    }
  } else if (op === 'use') {
    if (r.canUse) {
      await consentPick(section === 'live' ? 'live' : job, id, storage);
      try { await later?.({ op: 'obUseModel', job, id, live: section === 'live' }); } catch { /* the facts say what is in use */ }
    }
  } else if (op === 'remove') {
    if (r.canRemove) { try { await later?.({ op: 'obRemoveModel', id }); } catch { /* the facts say it is still there */ } }
  } else if (op === 'test') {
    // The run needs the model itself (it loads it, listens, speaks, answers): native does it and reports through the facts (modelTests).
    if (r.canTest && job === 'search') {                                                       // search is shared code: Exact runs it (retrieval-live.ts)
      const key = `${job}:${id}`; const t0 = clock.ms; const gen = accountGeneration();
      local.set(key, { key, state: 'working', line: 'Searching your stories on this phone.', ms: 0 });
      let line: string | undefined; try { line = await testSearch('what is in my stories today'); } catch { line = undefined; }
      if (gen !== accountGeneration()) { local.delete(key); return modelsPage(f, storage); }                         // the account left while it ran: its line is not the next account's
      local.set(key, line === undefined ? { key, state: 'failed', line: 'It did not work on this phone: the search index is not available.', ms: 0 } : { key, state: 'done', line, ms: Math.max(0, clock.ms - t0) });
    } else if (r.canTest) { try { await later?.({ op: 'obModelTest', job, id }); } catch { /* the facts say it did not run */ } }
  }
  return modelsPage(f, storage);
}
