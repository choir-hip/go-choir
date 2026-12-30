// Native ibex3 provides AbortController and AbortSignal.abort without timers
// or AbortSignal.timeout/any. Feature-detect so native never throws TypeError
// while Bun unit tests continue exercising deadline and debounce paths.
type TimedAbortSignal = typeof AbortSignal & { timeout?: (ms: number) => AbortSignal };

function timedSignal(ms: number): AbortSignal | undefined {
  const ctor = typeof AbortSignal === 'undefined' ? undefined : (AbortSignal as TimedAbortSignal);
  return ctor && typeof ctor.timeout === 'function' ? ctor.timeout(ms) : undefined;
}

export function startTimeout(controller: AbortController, ms: number): () => void {
  const sig = timedSignal(ms);
  if (!sig) return () => {};
  const onAbort = () => controller.abort();
  sig.addEventListener('abort', onAbort, { once: true });
  return () => sig.removeEventListener('abort', onAbort);
}

export function waitDelay(ms: number): Promise<void> {
  if (ms <= 0) return Promise.resolve();
  const sig = timedSignal(ms);
  if (!sig) return Promise.resolve();
  return new Promise(resolve => {
    sig.addEventListener('abort', () => resolve(), { once: true });
  });
}

export function withDeadline(ms: number): { signal?: AbortSignal } {
  const signal = timedSignal(ms);
  return signal ? { signal } : {};
}
