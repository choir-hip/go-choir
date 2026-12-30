// Web host timer and fetch-deadline helpers. Cleared in finally so completed
// requests never retain dangling timers.
export function startTimeout(controller: AbortController, ms: number): () => void {
  const timer = setTimeout(() => controller.abort(), ms);
  return () => clearTimeout(timer);
}

export function waitDelay(ms: number): Promise<void> {
  if (ms <= 0) return Promise.resolve();
  return new Promise(resolve => {
    setTimeout(resolve, ms);
  });
}

export function withDeadline(ms: number): { signal?: AbortSignal } {
  return { signal: AbortSignal.timeout(ms) };
}
