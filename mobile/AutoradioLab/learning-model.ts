// Pure notebook scorecard projection for both Exact clients.
export type Op = { opID: string; by: string; outcome: string; endedAt: string; lastBlock: number; version: number; positionSeconds: number };
export type Row = {
  claimID: string; stretchID: string; segmentID: string; entryID: string; kind: string; title: string; causedBy: string; forecastAt: string; deadline: string; status: string;
  outcome: string; settledAt: string; noVerdictReason: string; pHeard: number | null; brier: number | null; heardThrough: boolean | null; op: Op | null;
};
export type Group = { label: string; claims: number; settled: number; resolved: number; rate: number | null };
export type Card = {
  forecasts: number; settled: number; heardThrough: number; open: number; overdue: number; noVerdict: number; heardThroughRate: number | null; brier: number | null;
  noVerdictReasons: Record<string, number>; byKind: Group[]; byCause: Group[];
};
export type Read = { card: Card; rows: Row[]; next: string | null; truncated: boolean };
export type Load = { state: 'ready'; read: Read } | { state: 'notyet' | 'offline' } | { state: 'signedout'; reason: string };

export const isObj = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === 'object' && !Array.isArray(v);
const int = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) ? Math.trunc(v) : 0);
const dbl = (v: unknown): number | null => (typeof v === 'number' && Number.isFinite(v) ? v : null);
export const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const group = (o: Record<string, unknown>, label: string): Group => ({ label, claims: int(o.claims), settled: int(o.settled), resolved: int(o.resolved), rate: dbl(o.base_rate) });
/** Of the resolved forecasts, how many were heard through (the server's base rate is that share). */
export const heardOf = (g: Group): number => (g.rate === null ? 0 : Math.round(g.rate * g.resolved));

export function parseLearning(body: unknown): Read | null {
  if (!isObj(body)) return null;
  const r: Read = { card: { forecasts: 0, settled: 0, heardThrough: 0, open: 0, overdue: 0, noVerdict: 0, heardThroughRate: null, brier: null, noVerdictReasons: {}, byKind: [], byCause: [] }, rows: [], next: null, truncated: false };
  if (isObj(body.scorecard)) {
    const s = body.scorecard;
    r.card = { forecasts: int(s.forecasts), settled: int(s.settled), heardThrough: int(s.heard_through), open: int(s.open), overdue: int(s.overdue), noVerdict: int(s.no_verdict),
      heardThroughRate: dbl(s.heard_through_rate), brier: dbl(s.brier), noVerdictReasons: {}, byKind: [], byCause: [] };
    if (isObj(s.no_verdict_reasons)) r.card.noVerdictReasons = Object.fromEntries(Object.entries(s.no_verdict_reasons).map(([k, v]) => [k, int(v)]));
    r.card.byKind = (Array.isArray(s.by_kind) ? s.by_kind : []).filter(isObj).filter((g) => str(g.project) !== '').map((g) => group(g, str(g.project)));
    r.card.byCause = (Array.isArray(s.by_cause) ? s.by_cause : []).filter(isObj).filter((g) => str(g.cause) !== '').map((g) => group(g, str(g.cause)));
  } else if (body.rows === undefined) return null;
  for (const d of Array.isArray(body.rows) ? body.rows : []) {
    if (!isObj(d) || str(d.claim_id) === '') continue;
    const p = isObj(d.op) ? d.op : null;
    r.rows.push({ claimID: str(d.claim_id), stretchID: str(d.stretch_id), segmentID: str(d.segment_id), entryID: str(d.entry_id), kind: str(d.kind), title: str(d.title), causedBy: str(d.caused_by),
      forecastAt: str(d.forecast_at), deadline: str(d.deadline), status: str(d.status), outcome: str(d.outcome), settledAt: str(d.settled_at), noVerdictReason: str(d.no_verdict_reason),
      pHeard: dbl(d.p_heard), brier: dbl(d.brier), heardThrough: typeof d.heard_through === 'boolean' ? d.heard_through : null,
      op: p ? { opID: str(p.op_id), by: str(p.by), outcome: str(p.outcome), endedAt: str(p.ended_at), lastBlock: int(p.last_block), version: int(p.version), positionSeconds: dbl(p.position_seconds) ?? 0 } : null });
  }
  r.next = str(body.next) === '' ? null : str(body.next); r.truncated = body.truncated === true;
  return r;
}

export function outcomeWords(r: Row): string {
  switch (r.status) {
    case 'open': return 'Not yet heard';
    case 'overdue': return 'Not heard in time';
    case 'settled': return r.heardThrough === true ? 'Heard through' : r.op?.outcome === 'cut' ? 'Cut off' : 'Skipped';
    case 'no_verdict':
      switch (r.noVerdictReason) {
        case 'left': return 'You left';
        case 'failed': return 'The app could not play it';
        case 'late': return 'Settled too late';
        default: return 'No verdict';
      }
    default: return 'Not yet heard';
  }
}
