// Universal Radio Picture-in-Picture: the Exact -> native package binding for the visual track. Generated package names
// (interface/pip.json): pipState reads the native support/active state, pipStart creates the disposable sample-buffer track,
// pipUpdate hands the current plan (item, artwork, caption, palette, playback), pipStop closes it. Sound is never routed
// through these calls: losing, failing or closing PiP never stops, restarts or advances audio on the deck.
// An absent package (web, Android) answers the empty unsupported state; the page simply offers no PiP action.
import { pipStart, pipState, pipStop, pipUpdate } from '@choir/autoradio';
import type { PiPPlan } from './pip-plan.ts';

export type PiPState = {
  supported: boolean;
  active: boolean;
  pending: boolean;
  entry: string;
  generation: number;
  revision: number;
  privacy: string;
  degraded: boolean;
  playing: boolean;
  seconds: number;
  duration: number;
  error: string;
};

export const EMPTY_PIP_STATE: PiPState = {
  supported: false, active: false, pending: false, entry: '', generation: 0, revision: 0, privacy: '',
  degraded: false, playing: false, seconds: 0, duration: 0, error: '',
};

export type PiPPort = {
  state(tick?: number): Promise<PiPState>;
  start(plan: PiPPlan): Promise<PiPState>;
  update(plan: PiPPlan): Promise<PiPState>;
  stop(entry?: string): Promise<PiPState>;
};

type PackageCall = (name: string, args: Record<string, unknown>) => Promise<unknown>;
const obj = (v: unknown): Record<string, unknown> => (typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Record<string, unknown>) : {});
const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const num = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) ? v : 0);

export function readPiPState(raw: unknown): PiPState {
  const o = obj(raw);
  return {
    supported: o.supported === true,
    active: o.active === true,
    pending: o.pending === true,
    entry: str(o.entry),
    generation: Math.max(0, Math.trunc(num(o.generation))),
    revision: Math.max(0, Math.trunc(num(o.revision))),
    privacy: str(o.privacy),
    degraded: o.degraded === true,
    playing: o.playing === true,
    seconds: Math.max(0, num(o.seconds)),
    duration: Math.max(0, num(o.duration)),
    error: str(o.error),
  };
}

const packagePiP: PackageCall = async (name, args) => {
  switch (name) {
    case 'pipState': return pipState({ tick: num(args.tick) });
    case 'pipStart': return pipStart({ plan: args.plan as never });
    case 'pipUpdate': return pipUpdate({ plan: args.plan as never });
    case 'pipStop': return pipStop({ entry: str(args.entry) });
    default: throw new Error(`unknown pip package name ${name}`);
  }
};

/** Local desired state for the active track (reset at sign-out and when native says PiP closed). */
export const pipLocal = { activeDesired: false, lastKey: '', lastSeconds: 0 };
export function resetPiPLocal(): void { pipLocal.activeDesired = false; pipLocal.lastKey = ''; pipLocal.lastSeconds = 0; }

let portForTest: (() => PiPPort) | undefined;
export function setPiPPortForTest(port: (() => PiPPort) | undefined): void { portForTest = port; }
export function piPPort(): PiPPort { return portForTest ? portForTest() : nativePiP(); }

export function nativePiP(call: PackageCall = packagePiP): PiPPort {
  const send = async (name: string, args: Record<string, unknown> = {}): Promise<PiPState> => {
    try { return readPiPState(await call(name, args)); }
    catch (e) {
      const absent = (e as { name?: unknown } | null)?.name === 'NotSupportedError' || (e as { code?: unknown } | null)?.code === 'NotSupportedError';
      if (!absent) console.log(`pip: ${name} failed: ${e instanceof Error ? e.message : String(e)}`);
      return absent ? EMPTY_PIP_STATE : { ...EMPTY_PIP_STATE, error: 'failed' };
    }
  };
  return {
    state: (tick = 0) => send('pipState', { tick }),
    start: (plan) => send('pipStart', { plan }),
    update: (plan) => send('pipUpdate', { plan }),
    stop: (entry = '') => send('pipStop', { entry }),
  };
}
