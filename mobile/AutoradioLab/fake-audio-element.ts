// Test helper: a browser <audio> element fed blob WAV URLs, with a clock only the test moves. It keeps what a browser keeps: a new `src` resets the
// element and cancels its queued events; `pause` and the natural end queue events; blob URLs are counted so a leak is seen.
type Listener = () => void;
export type FakeElements = ReturnType<typeof fakeElements>;

export function fakeElements(o: { userAgent?: string; activated?: boolean } = {}) {
  const g = globalThis as Record<string, unknown>;
  const before = { Audio: g.Audio, navigator: Object.getOwnPropertyDescriptor(globalThis, 'navigator'), create: URL.createObjectURL, revoke: URL.revokeObjectURL };
  const blobs = new Map<string, Blob>();
  const made: string[] = [], revoked: string[] = [];
  const all: Fake[] = [];
  const state = { frozen: false, playResult: undefined as undefined | (() => Promise<void>), activated: o.activated !== false };

  class Fake {
    private url = '';
    private generation = 0;
    private listeners = new Map<string, Listener[]>();
    currentTime = 0; duration = 0; playbackRate = 1; preservesPitch = false; paused = true; ended = false; preload = '';
    plays = 0;
    /** Every src given to the element, in order. */
    sources: string[] = [];
    constructor() { all.push(this); }
    get src() { return this.url; }
    set src(v: string) {
      this.url = v; this.generation += 1; this.currentTime = 0; this.ended = false; this.paused = true; this.playbackRate = 1;
      if (v) this.sources.push(v);
      const blob = blobs.get(v);
      this.duration = blob ? (blob.size - 44) / 2 / 24000 : v.startsWith('data:') ? 8 / 8000 : 60;
    }
    removeAttribute(name: string) { if (name === 'src') { this.url = ''; this.generation += 1; this.currentTime = 0; this.paused = true; } }
    load() { /* nothing to fetch */ }
    play(): Promise<void> {
      this.plays += 1;
      const p = state.playResult?.();
      if (p) return p;
      this.paused = false; this.ended = false;
      return Promise.resolve();
    }
    pause() { if (!this.paused) { this.paused = true; this.queue('pause'); } }
    queue(type: string) { const g0 = this.generation; queueMicrotask(() => { if (g0 === this.generation) this.emit(type); }); }
    emit(type: string) { for (const fn of [...(this.listeners.get(type) ?? [])]) fn(); }
    count(type: string) { return this.listeners.get(type)?.length ?? 0; }
    addEventListener(type: string, fn: Listener) { this.listeners.set(type, [...(this.listeners.get(type) ?? []), fn]); }
    removeEventListener(type: string, fn: Listener) { this.listeners.set(type, (this.listeners.get(type) ?? []).filter((f) => f !== fn)); }
    advance(seconds: number) {
      if (this.paused || state.frozen || !this.url) return;
      this.currentTime = Math.min(this.duration, this.currentTime + seconds);
      this.emit('timeupdate');
      if (this.currentTime >= this.duration - 1e-9) { this.paused = true; this.ended = true; this.emit('pause'); this.emit('ended'); }
    }
  }

  g.Audio = Fake;
  Object.defineProperty(globalThis, 'navigator', { configurable: true, value: {
    userAgent: o.userAgent ?? 'Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36',
    userActivation: { get hasBeenActive() { return state.activated; } },
  } });
  URL.createObjectURL = (b: Blob) => { const url = `blob:fake/${made.length}`; made.push(url); blobs.set(url, b); return url; };
  URL.revokeObjectURL = (url: string) => { revoked.push(url); };

  return {
    all, state, made, revoked, blobs,
    /** The element that has been given a WAV (the deck's, or the aside one), in the order constructed. */
    wavElements: () => all.filter((e) => e.sources.some((s) => s.startsWith('blob:'))),
    advance: (seconds: number) => { for (const e of all) e.advance(seconds); },
    leaked: () => made.filter((u) => !revoked.includes(u)),
    async samples(url: string): Promise<Int16Array> { return new Int16Array((await blobs.get(url)!.arrayBuffer()).slice(44)); },
    restore() {
      g.Audio = before.Audio;
      if (before.navigator) Object.defineProperty(globalThis, 'navigator', before.navigator); else delete g.navigator;
      URL.createObjectURL = before.create; URL.revokeObjectURL = before.revoke;
    },
  };
}
