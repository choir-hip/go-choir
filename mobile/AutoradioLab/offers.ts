// The model offers, as pure data: what the native side reads from the model list (ModelList.swift, ModelOffer.jobs) for this phone, and what the person has picked. This file writes no model's name or size: an option's name and
// size are the list's own, and which option is "recommended for this phone" is the list's answer for this phone (the first entry that fits it), so a newer model or a different phone is a different offer with no change here.
// Each job (hearing you, knowing when you speak, the voice, the answering model, knowing your voice, search) has its options; the person's pick for a job is kept (consent.ts `picks`); no pick is the recommended one.
export type Option = { id: string; model: string; bytes: number; sizeLabel: string; recommended: boolean; ready: boolean; note?: string; credit?: string; withheld?: boolean; removable?: boolean; inUse?: boolean; streams?: boolean; minMemoryBytes?: number };
export type OfferJob = { job: string; group: string; host: string; options: Option[] };
export type DeviceMemoryTier = 'compact' | 'standard' | 'pro' | 'unknown';
export type StorageHeadroom = { neededBytes: number; requiredBytes: number; freeBytes: number; fits: boolean; shortfallBytes: number; warning: string };

const GIB = 1024 * 1024 * 1024;
const MEMORY_STANDARD_MIN = 6 * GIB;
const MEMORY_PRO_MIN = 7.5 * GIB;
const STORAGE_MARGIN = 1.25;
const STORAGE_FLOOR_BYTES = 256_000_000;

/** A finite positive byte count; anything else is an unknown measurement. */
const knownBytes = (n: number | undefined): n is number => typeof n === 'number' && Number.isFinite(n) && n > 0;

/** The phone's memory class, from the native memory fact when it is known; unknown otherwise (every existing flow then keeps the native recommendation). */
export function deviceMemoryTier(memoryBytes?: number): DeviceMemoryTier {
  if (!knownBytes(memoryBytes)) return 'unknown';
  if (memoryBytes < MEMORY_STANDARD_MIN) return 'compact';
  if (memoryBytes < MEMORY_PRO_MIN) return 'standard';
  return 'pro';
}

/** Plain words for the memory tier label, or empty when memory is not known. */
export function deviceMemoryLabel(memoryBytes?: number): string {
  if (!knownBytes(memoryBytes)) return '';
  const gb = Math.round((memoryBytes / GIB) * 10) / 10;
  return `This phone · ${gb} GB memory`;
}

/** Does an option fit this phone's memory? Unknown memory fits every option (the native recommendation stays in charge). */
export function fitsDeviceMemory(option: Option, memoryBytes?: number): boolean {
  const have = memoryBytes ?? 0;
  const need = option.minMemoryBytes ?? 0;
  return !(have > 0 && need > 0 && need > have);
}

/** The option chosen for a device: the person's fitting pick, else the first recommended option that fits, else the smallest non-withheld fitting one; without memory facts exactly `chosen`. */
export function selectForDevice(j: OfferJob, picks: Record<string, string>, memoryBytes?: number): Option | undefined {
  if (!knownBytes(memoryBytes)) return chosen(j, picks);
  const pick = j.options.find((o) => o.id === picks[j.job]);
  if (pick && fitsDeviceMemory(pick, memoryBytes)) return pick;
  const recommended = j.options.find((o) => o.recommended && fitsDeviceMemory(o, memoryBytes));
  if (recommended) return recommended;
  const fitting = j.options.filter((o) => !o.withheld && fitsDeviceMemory(o, memoryBytes)).sort((a, b) => a.bytes - b.bytes);
  return fitting[0] ?? chosen(j, picks);
}

/** Free space one option needs: its bytes with a 25% working margin and a 256 MB safety floor. */
export function requiredStorageBytes(bytes: number): number {
  return bytes > 0 ? Math.ceil(bytes * STORAGE_MARGIN) + STORAGE_FLOOR_BYTES : 0;
}

/** The device-aware chosen option of a job that still needs a download (none chosen or already on the phone: nothing to fetch). */
export const needsForDevice = (j: OfferJob, picks: Record<string, string>, memoryBytes?: number): Option | undefined => {
  const c = selectForDevice(j, picks, memoryBytes); return c && !c.ready ? c : undefined;
};

/** Free-space headroom for the first-run setup: what is chosen, each file once, ready ones excluded; unknown free space never blocks. */
export function storageHeadroom(offers: OfferJob[], picks: Record<string, string>, freeStorageBytes?: number, memoryBytes?: number): StorageHeadroom {
  const neededBytes = setupBytes(offers, picks, memoryBytes);
  const requiredBytes = neededBytes === 0 ? 0 : requiredStorageBytes(neededBytes);
  const knownFree = knownBytes(freeStorageBytes);
  const freeBytes = knownFree ? freeStorageBytes : 0;
  if (!knownFree) return { neededBytes, requiredBytes, freeBytes, fits: true, shortfallBytes: 0, warning: '' };
  const fits = requiredBytes <= freeBytes;
  const shortfallBytes = fits ? 0 : requiredBytes - freeBytes;
  const warning = fits ? '' : `Not enough free space: this setup needs about ${sizeLabel(requiredBytes)}, and this phone has about ${sizeLabel(freeBytes)} free. Free up about ${sizeLabel(shortfallBytes)} and try again.`;
  return { neededBytes, requiredBytes, freeBytes, fits, shortfallBytes, warning };
}

/** The stage names of rows that failed or stalled (not ready or still running), in row order, once each, for a resumable retry. */
export function failedStages(rows: { stage: string; state: string }[]): string[] {
  const out: string[] = []; const seen = new Set<string>();
  for (const r of rows) {
    if ((r.state !== 'failed' && r.state !== 'stalled') || seen.has(r.stage)) continue;
    seen.add(r.stage); out.push(r.stage);
  }
  return out;
}

/** The size words, as the native side writes them (SetupCatalog.sizeLabel). */
export function sizeLabel(bytes: number): string {
  if (!(bytes > 0)) return 'Built in';
  if (bytes >= 1_000_000_000) return `${(bytes / 1e9).toFixed(1)} GB`;
  return `${Math.max(1, Math.round(bytes / 1e6))} MB`;
}

/** The option the person has chosen for a job: their pick when it is still on offer, else the recommended one, else none (the job stays on what is built in). */
export function chosen(j: OfferJob, picks: Record<string, string>): Option | undefined {
  return j.options.find((o) => o.id === picks[j.job]) ?? j.options.find((o) => o.recommended);
}
/** Does this job still need a download for what is chosen? None chosen: nothing to fetch. */
export const needs = (j: OfferJob, picks: Record<string, string>): Option | undefined => { const c = chosen(j, picks); return c && !c.ready ? c : undefined; };

/** The jobs voice setup runs as stages (the voice-print and search files are fetched beside it, not as stages). */
export const STAGE_JOBS = ['voice', 'transcriber', 'bounds', 'decision', 'responder'];
/** job -> chosen model id, for the stage jobs of these groups (what is handed to the native setup); device-aware when memoryBytes is known. */
export function picksFor(offers: OfferJob[], groups: string[], picks: Record<string, string>, memoryBytes?: number): Record<string, string> {
  const out: Record<string, string> = {};
  for (const j of offers) if (groups.includes(j.group) && STAGE_JOBS.includes(j.job)) { const c = selectForDevice(j, picks, memoryBytes); if (c) out[j.job] = c.id; }
  return out;
}

/** The offers as the AUTOMATIC FIRST RUN sees them: a withheld option (a library model with no local-only load and no manifest yet) is never part of automatic setup. It stays on offer for explicit opt-in (signed-out welcome voiceOffer and Settings > Voice and models). A job with nothing left is gone. */
export const forFirstRun = (offers: OfferJob[]): OfferJob[] => offers.map((j) => ({ ...j, options: j.options.filter((o) => !o.withheld) })).filter((j) => j.options.length > 0);

/** What the first-run press fetches, in bytes: the chosen option of every job of the two voice groups, each file once (the decision and the responder may be one file), the voice-print model among them. The welcome and the setup page show this one number. */
export function setupBytes(offers: OfferJob[], picks: Record<string, string>, memoryBytes?: number): number {
  const seen = new Set<string>(); let total = 0;
  for (const j of forFirstRun(offers)) if (j.group !== 'search') { const o = selectForDevice(j, picks, memoryBytes); if (o && !o.ready && !seen.has(o.id)) { seen.add(o.id); total += o.bytes; } }
  return total;
}
/** The setup page's total line, in the words the native side writes (SetupCatalog.totalLabel), for this number. */
export function totalWords(bytes: number, onWiFi: boolean): string {
  if (!(bytes > 0)) return 'Nothing to download. The radio will use what is already on this phone.';
  const size = bytes >= 1_000_000_000 ? `About ${(bytes / 1e9).toFixed(1)} GB.` : `About ${Math.max(1, Math.round(bytes / 1e7)) * 10} MB.`;
  return onWiFi ? `${size} On Wi-Fi this takes a few minutes.` : `${size} You are on mobile data, so I will ask before I start.`;
}
