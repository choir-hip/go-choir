// Shared owner changelog projection. No network access or seen-cursor changes.
import { parseDate } from './paper-model.ts';

export type Item = { id: string; kind: string; label: string; detail: string; group: string; stamp: string; target: string; title: string; at: number; unseen: boolean };
export type View = { status: string; message: string; live: Item[]; computer: Item[]; desk: Item[]; paper: Item[]; radio: Item[]; unseen: number; blank: boolean };

const LABELS: Record<string, string> = {
  parent_used: 'Your work was used', oped_verdict: 'Op-ed verdict', update_started: 'Update started', update_progress: 'Update progress', update_finished: 'Update finished',
  update_interrupted: 'Update interrupted', revision_committed: 'Revision saved', wake_decision: 'Desk decision', oped_arrival: 'Op-ed arrived', gate_unavailable: 'Gate unavailable',
};
export const group = (kind: string): string => (kind.startsWith('update_') || kind === 'gate_unavailable' ? 'computer' : kind === 'parent_used' || kind.startsWith('oped_') ? 'paper' : 'desk');
export const label = (kind: string): string => LABELS[kind] ?? kind.replace(/_/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase());
export function target(docID: string, route: string): string {
  if (docID !== '') return `texture:${docID}`;
  if (route.startsWith('/') && !route.includes(':') && route.length > 1) return 'pub:' + route.slice(1);
  return '';
}
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
/** The row's date and time, in UTC, from its own time only ("2 Jan, 03:04"); '' for a bad date. How long ago it was ("5 minutes ago") is the contract's (`agoText`, activity.contract), measured from Exact's date at render, so the source is not asked again as time passes. */
export function stamp(atMs: number): string {
  if (!(atMs > 86400000)) return '';
  const d = new Date(atMs); const p = (n: number): string => String(n).padStart(2, '0');
  return `${d.getUTCDate()} ${MONTHS[d.getUTCMonth()]}, ${p(d.getUTCHours())}:${p(d.getUTCMinutes())}`;
}

const isObj = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === 'object' && !Array.isArray(v);
const s = (o: Record<string, unknown>, k: string): string => (typeof o[k] === 'string' ? (o[k] as string) : '');

/** The changelog route's answer as rows, newest first. Throws when the body is not an object. */
export function items(body: unknown): Item[] {
  if (!isObj(body)) throw new Error('changelog: not an object');
  const seen = typeof body.seen_seq === 'number' ? body.seen_seq : 0;
  const out: Item[] = [];
  for (const e of Array.isArray(body.events) ? body.events : []) {
    if (!isObj(e) || !isObj(e.changelog)) continue;
    const c = e.changelog, seq = typeof e.inbox_seq === 'number' ? e.inbox_seq : 0;
    const kind = s(c, 'kind') || 'event';
    const subject = isObj(c.subject) ? c.subject : {}, tape = isObj(c.tape_ref) ? c.tape_ref : {};
    const at = parseDate(s(c, 'occurred_at')) ?? 0;
    out.push({
      id: s(c, 'event_id') || `seq-${seq}`, kind, label: label(kind), group: group(kind), detail: [...s(c, 'summary')].slice(0, 240).join(''), title: s(c, 'actor_label'), at, stamp: stamp(at),
      target: target(s(subject, 'doc_id') || s(tape, 'doc_id'), s(subject, 'route_path')), unseen: seq > seen && (s(e, 'level') || 'major') === 'major',
    });
  }
  return out.sort((a, b) => b.at - a.at);
}
