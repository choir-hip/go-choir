// The web Autoradio playback speed (0.5 to 3.0): the choice kept on the page in app:/data/web-speed.json,
// clamped and snapped to 0.05 steps when a control sets it, and a synchronous in-memory copy keyed by the
// account generation so the browser deck and the radio's facts can read it without a wait.
// An unknown, corrupt or unreadable file is 1; sign-out removes it (account.ts WIPES). Failure list: web-speed.test.ts.
import type { Storage } from './app.contract.d.ts';
import { accountGeneration, writeCurrent } from './api.ts';

export const WEB_SPEED_FILE = 'app:/data/web-speed.json';
export const DEFAULT_WEB_SPEED = 1;
export const MIN_WEB_SPEED = 0.5;
export const MAX_WEB_SPEED = 3;

const finiteSpeed = (speed: unknown): number | undefined => {
  const n = typeof speed === 'number' ? speed : Number(speed);
  return Number.isFinite(n) ? n : undefined;
};
/** [0.5, 3.0]; anything not a finite number is the default 1. */
export function clampWebSpeed(speed: unknown): number {
  const n = finiteSpeed(speed);
  return n === undefined ? DEFAULT_WEB_SPEED : Math.min(MAX_WEB_SPEED, Math.max(MIN_WEB_SPEED, n));
}
/** The speed a UI control sets: clamped to [0.5, 3.0] and rounded to the nearest 0.05. */
export function snapWebSpeed(speed: unknown): number {
  return Math.round(clampWebSpeed(speed) * 20) / 20;
}

let speedVersion = 0;
let cachedSpeed: { gen: number; speed: number; version: number; loaded: boolean } = { gen: -1, speed: DEFAULT_WEB_SPEED, version: 0, loaded: false };
/** The web speed now, synchronously: 1 until a choice was loaded or saved under this account. */
export function currentWebSpeed(): number {
  const gen = accountGeneration();
  return cachedSpeed.gen === gen ? cachedSpeed.speed : DEFAULT_WEB_SPEED;
}
function rememberSpeed(speed: number, gen = accountGeneration()): void {
  speedVersion += 1;
  cachedSpeed = { gen, speed: snapWebSpeed(speed), version: speedVersion, loaded: true };
}
/** Sign-out: forget the in-memory speed, back to 1 (the file wipe is wipeWebSpeed). */
export function forgetWebSpeed(): void {
  speedVersion += 1;
  cachedSpeed = { gen: accountGeneration(), speed: DEFAULT_WEB_SPEED, version: speedVersion, loaded: false };
}

export async function loadWebSpeed(storage: Storage | undefined): Promise<number> {
  const gen = accountGeneration(), version = speedVersion;
  const remember = (speed: number): number => {
    if (gen === accountGeneration()) {
      if (version === speedVersion) { cachedSpeed = { gen, speed, version, loaded: true }; return speed; }
      return currentWebSpeed();
    }
    return DEFAULT_WEB_SPEED;
  };
  if (!storage) return remember(DEFAULT_WEB_SPEED);
  try {
    const kept = JSON.parse(new TextDecoder().decode(await storage.fs.readFile(WEB_SPEED_FILE))) as { v?: unknown; speed?: unknown } | null;
    if (gen !== accountGeneration() || kept?.v !== 1) return remember(DEFAULT_WEB_SPEED);
    const raw = typeof kept.speed === 'number' && Number.isFinite(kept.speed) && kept.speed > 0 ? kept.speed : 0;
    return remember(raw > 0 ? snapWebSpeed(raw) : DEFAULT_WEB_SPEED);
  } catch { return remember(DEFAULT_WEB_SPEED); }
}

/** The speed kept for this account, reading the file first when this account has not loaded or saved one yet (a page reload). */
export async function ensureWebSpeed(storage: Storage | undefined): Promise<number> {
  const gen = accountGeneration();
  if (cachedSpeed.gen === gen && cachedSpeed.loaded) return cachedSpeed.speed;
  return loadWebSpeed(storage);
}

let saving: Promise<unknown> = Promise.resolve();
/** False when storage is missing, the write failed, or a sign-out came since `gen`. Writes run in the order they were asked. */
export function saveWebSpeed(storage: Storage | undefined, speed: number, gen: number = accountGeneration()): Promise<boolean> {
  const next = snapWebSpeed(speed);
  const run = saving.then(() => writeCurrent(gen, storage, WEB_SPEED_FILE, new TextEncoder().encode(JSON.stringify({ v: 1, speed: next }))));
  saving = run.catch(() => undefined);
  return run.then((ok) => { if (ok && gen === accountGeneration()) rememberSpeed(next, gen); return ok; });
}

export async function wipeWebSpeed(storage: Storage | undefined): Promise<void> {
  forgetWebSpeed();
  if (!storage) return;
  try { await storage.fs.rm(WEB_SPEED_FILE); } catch (e) { try { await storage.fs.stat(WEB_SPEED_FILE); } catch { return; } throw e; }
}
