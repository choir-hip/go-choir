// Universal Radio Picture-in-Picture: shared planning and the native visual-track calls. The plan is pure (pip-plan.ts)
// and consumes only what the phone already holds: Seam 2 artwork on the entry, permitted podcast episode art or a
// Rothko Color Field typographic slide. Private segments (mail, notebook, imported/document, unpublished take) are
// generic and never expose text or URLs. Starting/updating/stopping the visual track never touches audio.
import { getRadio } from './radio-bridge.ts';
import { readState } from './deck-native.ts';
import { nowOf } from './radio-follow.ts';
import { onAirEntry, type Entry } from './runsheet-model.ts';
import { resolvePiPPlan, type PiPPlan, type PiPThemeInput } from './pip-plan.ts';
import { piPPort, pipLocal, resetPiPLocal } from './pip-native.ts';

export type Ack = { ok: boolean; message: string };
const ACK: Ack = { ok: true, message: '' };

/** Fail closed: a take is public only with an explicit `published: true` or a verified server record carrying a publication time. */
export function takePublished(raw: { published?: unknown }, take: { publishedAt?: number | null } | undefined): boolean {
  if (raw.published === true) return true;
  if (raw.published === false) return false;
  return take?.publishedAt != null;
}

const str = (v: unknown): string => (typeof v === 'string' ? v : '');

function planKey(plan: PiPPlan): string {
  return JSON.stringify([
    plan.entryId, plan.generation, plan.revision, plan.title, plan.subtitle, plan.kind,
    plan.artworkUrl, plan.artworkAlt, plan.artworkCredit, plan.caption, plan.privacy,
    plan.paper, plan.paper2, plan.ink, plan.accent, plan.glow, plan.playing, plan.duration,
  ]);
}

/** The current on-air plan, computed from shared code's runtime, the deck state the contract read and the active palette. */
async function planForRadio(storage: never, native: never, deckRaw: unknown, airRaw: unknown, theme: PiPThemeInput): Promise<PiPPlan | undefined> {
  const r = await getRadio(storage as never, native as never, false);
  const ds = readState(deckRaw);
  const sheet = r.rt.store.sheet;
  const air = onAirEntry(sheet);
  const itemId = ds.item || air?.id || '';
  if (itemId === '') return undefined;
  const entry: Entry | undefined = sheet.entries.find((e) => e.id === itemId) ?? (air && air.id === itemId ? air : undefined);
  const item = r.rt.deckItemFor(itemId);
  if (!entry && !item) return undefined;
  const raw = (entry ?? {}) as unknown as Record<string, unknown>;
  const source = (entry?.source ?? {}) as unknown as Record<string, unknown>;
  const kind = entry?.kind ?? (item?.kind === 'audio' ? 'audio' : 'speech');
  const sourceRef = str(source.ref);
  const takeId = kind === 'take' && sourceRef.startsWith('take:') ? sourceRef.slice(5) : '';
  const take = takeId !== '' ? r.takeList.find((t) => t.takeID === takeId) : undefined;
  // Fail closed: a `take:` reference alone never makes a take public. Only an explicit published flag or a verified
  // server record with a publication time counts; an unlisted or unpublished take resolves as private/generic.
  const published = kind === 'take' ? takePublished(raw, take) : undefined;
  const now = nowOf(deckRaw, airRaw);
  const sentence = now.sentence;
  const captionText = sentence !== '' ? sentence : (kind === 'take' && published ? (take?.transcript ?? '') : '');
  const seconds = Number.isFinite(ds.seconds) ? Math.max(0, ds.seconds) : 0;
  const duration = Number.isFinite(ds.duration) ? Math.max(0, ds.duration) : 0;
  return resolvePiPPlan({
    entry: {
      id: itemId, kind, segment: item?.segment ?? (kind === 'take' ? 'story' : kind),
      revision: entry?.revision ?? 0, generation: ds.seq,
      title: entry?.title || item?.title || '',
      show: item?.show || str(source.label) || '',
      subtitle: item?.show || str(source.label) || '',
      privacy: raw.privacy, published, sourceRef, sourceUrl: sourceRef,
      image_url: raw.image_url, image_alt: raw.image_alt, image_provenance: raw.image_provenance,
      caption: captionText,
      artworkUrl: item?.artwork || '',
      artworkAlt: str(raw.image_alt),
      seconds, duration, playing: ds.why === 'playing',
    },
    entryId: itemId, generation: ds.seq, revision: entry?.revision ?? 0,
    captionText, seconds, duration, playing: ds.why === 'playing', theme,
  });
}

/** The PiP button: start the visual track with the current plan, or close it when already active or pending. Never changes audio. */
export async function radioPiPToggle(storage: never, native: never, theme: PiPThemeInput, deckRaw: unknown, airRaw: unknown): Promise<Ack> {
  const port = piPPort();
  const state = await port.state(0);
  if (!state.supported) return { ok: false, message: state.error || 'Picture in Picture is not available on this device.' };
  // Native truth only: a second tap while start is pending cancels deterministically, and a tap right after a
  // system-X close reads active=false/pending=false and starts fresh instead of trusting stale local desired state.
  if (state.active || state.pending) {
    await port.stop('');
    resetPiPLocal();
    return ACK;
  }
  const plan = await planForRadio(storage, native, deckRaw, airRaw, theme);
  if (!plan) return { ok: false, message: 'Nothing is on air to show.' };
  resetPiPLocal();
  const started = await port.start(plan);
  // AVKit confirms presentation asynchronously (`state.active` turns true from `surfaceDidStart`): acceptance is
  // `supported` with no start error, not an optimistic `active` from the bridge call.
  if (!started.supported || started.error !== '') { resetPiPLocal(); return { ok: false, message: started.error && started.error !== 'failed' ? started.error : 'Picture in Picture could not start.' }; }
  pipLocal.activeDesired = true;
  pipLocal.lastKey = planKey(plan);
  pipLocal.lastSeconds = plan.seconds;
  return ACK;
}

/** Neutral continuity slide kept in PiP while the deck is momentarily between segments. */
function neutralPlan(theme: PiPThemeInput): PiPPlan {
  return resolvePiPPlan({ entry: { id: '', kind: 'opening', segment: 'opening', title: '', caption: '' }, theme });
}

/** While PiP is active/pending, push plan changes (item, private clearing, caption, palette, playback) only when something changed. A momentary missing plan between deck items keeps PiP on a neutral slide; native's empty-deck grace window performs any auto-stop. */
export async function radioPiPSync(storage: never, native: never, theme: PiPThemeInput, deckRaw: unknown, airRaw: unknown, active: boolean): Promise<Ack> {
  if (active !== true) { resetPiPLocal(); return ACK; }
  pipLocal.activeDesired = true;
  const plan = await planForRadio(storage, native, deckRaw, airRaw, theme);
  const real = !!plan && plan.entryId !== '';
  const next = real ? plan! : neutralPlan(theme);
  const key = planKey(next);
  const jump = real && Math.abs(next.seconds - pipLocal.lastSeconds) > 1.5 && Math.floor(next.seconds) !== Math.floor(pipLocal.lastSeconds);
  const full = jump ? `${key}|${Math.floor(next.seconds)}` : key;
  if (full === pipLocal.lastKey) return ACK;
  const state = await piPPort().update(next);
  if (!state.active && !state.pending) { resetPiPLocal(); return ACK; }
  pipLocal.lastKey = full;
  pipLocal.lastSeconds = next.seconds;
  return ACK;
}

/** Close Radio PiP cleanly (a transition to another audible/visual source such as the YouTube player, or sign-out). */
export async function radioPiPStop(_storage: never, _native: never, entry = ''): Promise<Ack> {
  await piPPort().stop(entry);
  if (entry === '') resetPiPLocal();
  return ACK;
}

/** Used by the runtime's wipe: close any native PiP surface before the deck is wiped. */
export async function stopPiPForWipe(): Promise<void> {
  resetPiPLocal();
  await piPPort().stop('');
}
