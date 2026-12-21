// The learned reprompt on the phone (design 2026-12-20 §4.5, G2b client prep):
// the prompt bar's placeholder is a per-user learned line resolved by the computer
// from the listener's notebook (`## How I ask`). The phone asks
// GET /api/autoradio/reprompt for the context and caches the last accepted line per
// context; offline, or before the route answers, the cached line stands in. When no
// learned line applies the answer is deliberately empty (`text == ""`): the client
// never invents or hard-codes a sentence.
import type { Storage } from './app.contract.d.ts';
import { accountGeneration, authedJSON, writeCurrent, type Authed, type Reply } from './api.ts';

export const REPROMPT_CACHE_FILE = 'app:/data/reprompt-cache.json';
export const REPROMPT_CACHE_LIMIT = 64;
export const REPROMPT_TEXT_MAX = 80;

export type RepromptInfo = {
  text: string;
  lineId: string;
  revision: string;
  source: string;
  contextKey: string;
};

export type RepromptNet = { authed(path: string, opts?: Authed): Promise<Reply> };
const realNet: RepromptNet = { authed: (p, o) => authedJSON(p, o) };

const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const obj = (v: unknown): Record<string, unknown> => (typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Record<string, unknown>) : {});

/** Clamp a candidate to 80 UTF-8 bytes (code points never split), keeping an empty line empty. */
export function clipReprompt(raw: unknown): string {
  const s = str(raw).replace(/[\u0000-\u001F\u007F]+/g, ' ').replace(/\s+/g, ' ').trim();
  if (s === '') return '';
  const enc = new TextEncoder();
  let out = '';
  for (const ch of s) {
    if (enc.encode(out + ch).length > REPROMPT_TEXT_MAX) break;
    out += ch;
  }
  return out.trim();
}

/** The bounded context key: mode, target, page kind and daypart, in one deterministic string. */
export function repromptContextKey(input: { mode?: unknown; target?: unknown; pageKind?: unknown; daypart?: unknown }): string {
  const clean = (v: unknown, fallback: string): string => (str(v) || fallback).replace(/[|\r\n]/g, '-').slice(0, 60);
  return `${clean(input.mode, 'manual')}|${clean(input.target, 'desk:autoradio')}|${clean(input.pageKind, 'any')}|${clean(input.daypart, 'any')}`;
}

const emptyInfo = (contextKey: string, source = 'none'): RepromptInfo => ({ text: '', lineId: '', revision: '', source, contextKey });

type CacheEntry = { key: string; text: string; lineId: string; revision: string };
type Mem = { gen: number; loaded: boolean; loading: Promise<void> | null; entries: CacheEntry[] };
let mem: Mem | null = null;
const cur = (): Mem => {
  const gen = accountGeneration();
  if (!mem || mem.gen !== gen) mem = { gen, loaded: false, loading: null, entries: [] };
  return mem;
};

async function ensureLoaded(storage: Storage | undefined): Promise<void> {
  const m = cur();
  if (m.loaded) return;
  if (m.loading) return m.loading;
  const gen = m.gen;
  m.loading = (async () => {
    let list: CacheEntry[] = [];
    try {
      if (storage) {
        const raw = JSON.parse(new TextDecoder().decode(await storage.fs.readFile(REPROMPT_CACHE_FILE)));
        if (Array.isArray(raw)) {
          for (const e of raw) {
            const o = obj(e);
            if (typeof o.key === 'string' && o.key !== '') list.push({ key: o.key, text: str(o.text), lineId: str(o.lineId), revision: str(o.revision) });
          }
        }
      }
    } catch { /* no cached line yet */ }
    if (m.gen !== gen) return;
    m.entries = list.slice(-REPROMPT_CACHE_LIMIT);
    m.loaded = true;
  })().finally(() => { if (m.loading) m.loading = null; });
  return m.loading;
}

async function cachePut(gen: number, key: string, info: RepromptInfo, storage: Storage | undefined): Promise<void> {
  if (gen !== accountGeneration()) return;
  const m = cur();
  if (m.gen !== gen) return;
  const list = m.entries.filter((e) => e.key !== key);
  list.push({ key, text: info.text, lineId: info.lineId, revision: info.revision });
  while (list.length > REPROMPT_CACHE_LIMIT) list.shift();
  m.entries = list;
  if (storage && gen === accountGeneration()) {
    try { await writeCurrent(gen, storage, REPROMPT_CACHE_FILE, new TextEncoder().encode(JSON.stringify(list))); } catch { /* a full disk loses only the cached placeholder */ }
  }
}

/** Forget the cached reprompts (tests, sign-out). */
export function forgetReprompt(): void { mem = null; }
export async function wipeReprompt(storage?: Storage): Promise<void> {
  mem = null;
  if (!storage) return;
  try { await storage.fs.rm(REPROMPT_CACHE_FILE); } catch { /* absent */ }
}

/**
 * Resolve the reprompt for one context: ask the computer when signed in, validate and
 * cache the line, and fall back to the cached line for that context when the route
 * fails or is absent. `text` may be `""` (deliberately empty).
 */
export async function repromptView(input: {
  signedIn?: unknown; mode?: unknown; target?: unknown; pageKind?: unknown; daypart?: unknown; title?: unknown;
}, storage?: Storage, net: RepromptNet = realNet): Promise<RepromptInfo> {
  const mode = str(input.mode) || 'manual';
  const target = str(input.target) || 'desk:autoradio';
  const pageKind = str(input.pageKind) || 'any';
  const daypart = str(input.daypart) || 'any';
  const key = repromptContextKey({ mode, target, pageKind, daypart });
  if (input.signedIn !== true) return emptyInfo(key);
  const gen = accountGeneration();
  await ensureLoaded(storage);
  if (gen !== accountGeneration()) return emptyInfo(key);
  const title = str(input.title).slice(0, 120);
  try {
    const query: Record<string, string | number> = { mode, target, page_kind: pageKind, daypart };
    if (title !== '') query.title = title;
    const reply = await net.authed('/api/autoradio/reprompt', { query });
    if (gen !== accountGeneration()) return emptyInfo(key);
    const body = obj(reply.body);
    if (typeof body.text === 'string') {
      const info: RepromptInfo = {
        text: clipReprompt(body.text),
        lineId: str(body.lineId) || str(body.line_id),
        revision: str(body.revision),
        source: 'profile',
        contextKey: key,
      };
      await cachePut(gen, key, info, storage);
      return info;
    }
  } catch { /* offline, or the route is not deployed yet: use the cache */ }
  if (gen !== accountGeneration()) return emptyInfo(key);
  const hit = cur().entries.find((e) => e.key === key);
  if (hit) return { text: hit.text, lineId: hit.lineId, revision: hit.revision, source: 'cache', contextKey: key };
  return emptyInfo(key);
}
