export const STALE_AFTER_MS = 10 * 60 * 1000;
/** A reading timestamp slightly ahead of the chosen clock is skew, not a future-dated reading. */
export const FUTURE_SKEW_MS = 60 * 1000;
const parseTimestamp = (value: unknown): number | null => {
  if (typeof value !== 'string') return null;
  const text = value.trim();
  if (text === '' || !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})$/.test(text)) return null;
  const ms = Date.parse(text);
  return Number.isFinite(ms) ? ms : null;
};

/** Fail-closed: missing or unparseable time, no usable nowMs, anything more than FUTURE_SKEW_MS ahead or older than STALE_AFTER_MS is stale. */
export function isStaleTimestamp(measuredAt: string, nowMs: number): boolean {
  const at = parseTimestamp(measuredAt);
  if (at === null || !Number.isFinite(nowMs) || nowMs <= 0) return true;
  if (at - nowMs > FUTURE_SKEW_MS) return true;
  return nowMs - at > STALE_AFTER_MS;
}
