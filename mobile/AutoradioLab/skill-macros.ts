// Skill macros on the phone: slash parsing, local built-ins, the picker's
// grouped search, the per-account cached list and offline fallback (design
// 2026-12-20, 4.3). The computer is the one authority for the skills
// themselves (internal/skillmacro, GET /api/skills); the phone caches the list
// for the picker and offline use and never invents a desk request.
import { accountGeneration, authedJSON, writeCurrent } from './api.ts';

export const SKILLS_CACHE_FILE = 'app:/data/skills-cache.json';
export const SKILLS_CACHE_LIMIT = 100;

export * from './skill-model.ts';
import { SLUG_RE, BUILTIN_SKILLS, groupSkills, type ChatSkill } from './skill-model.ts';

const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const obj = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);

function sanitizeSkill(raw: unknown): ChatSkill | null {
  if (!obj(raw)) return null;
  const slug = str(raw.slug);
  if (!SLUG_RE.test(slug)) return null;
  const source = str(raw.source) === 'repo' ? 'repo' : 'owner';
  const target = str(raw.target);
  const args = str(raw.args) === 'required' ? 'required' : 'optional';
  return { slug, name: str(raw.name).slice(0, 80), description: str(raw.description).slice(0, 200), source, target, args, group: '' };
}

function sanitizeSkills(raw: unknown): ChatSkill[] {
  const list = Array.isArray(raw) ? raw : [];
  const out: ChatSkill[] = [];
  const seen = new Set<string>();
  for (const r of list) {
    const s = sanitizeSkill(r);
    if (!s || seen.has(s.slug)) continue;
    seen.add(s.slug);
    out.push(s);
    if (out.length >= SKILLS_CACHE_LIMIT) break;
  }
  return out;
}

type Mem = { gen: number; loaded: boolean; loading: Promise<void> | null; skills: ChatSkill[]; revision: string; offline: boolean };
let mem: Mem | null = null;
const fresh = (gen: number): Mem => ({ gen, loaded: false, loading: null, skills: [], revision: '', offline: false });
const cur = (): Mem => { const gen = accountGeneration(); if (!mem || mem.gen !== gen) mem = fresh(gen); return mem; };

/** Forget the in-memory cache (tests, sign-out). */
export function forgetSkills(): void { mem = null; }

async function ensureLoaded(storage: unknown): Promise<void> {
  const m = cur();
  if (m.loaded) return;
  if (m.loading) return m.loading;
  const gen = m.gen;
  m.loading = (async () => {
    let skills: ChatSkill[] = [];
    let revision = '';
    try {
      const fs = (storage as { fs?: { readFile(p: string): Promise<Uint8Array> } } | undefined)?.fs;
      if (fs) {
        const raw = JSON.parse(new TextDecoder().decode(await fs.readFile(SKILLS_CACHE_FILE)));
        if (obj(raw)) {
          skills = sanitizeSkills(raw.skills);
          revision = str(raw.revision);
        }
      }
    } catch { /* no cache yet */ }
    if (m.gen !== gen) return;
    m.skills = skills;
    m.revision = revision;
    m.loaded = true;
  })().finally(() => { if (m.loading) m.loading = null; });
  return m.loading;
}

function viewOf(m: Mem, query: unknown, note = ''): { skills: ChatSkill[]; revision: string; loaded: boolean; offline: boolean; note: string } {
  const all = [...m.skills, ...BUILTIN_SKILLS];
  return { skills: groupSkills(all, query), revision: m.revision, loaded: m.loaded, offline: m.offline, note };
}

/** The picker's view from the cached list (no network): loaded once per account from storage. */
export async function skillsView(query: unknown, storage?: unknown): Promise<{ skills: ChatSkill[]; revision: string; loaded: boolean; offline: boolean; note: string }> {
  const m = cur();
  await ensureLoaded(storage);
  return viewOf(m, query);
}

/** The cached list only (no built-ins), for tests and offline local use. */
export async function loadSkillsCache(storage?: unknown): Promise<{ skills: ChatSkill[]; revision: string }> {
  const m = cur();
  await ensureLoaded(storage);
  return { skills: m.skills, revision: m.revision };
}

export async function saveSkillsCache(storage: unknown, skills: ChatSkill[], revision: string): Promise<void> {
  const fs = (storage as { fs?: { atomicWriteFile(p: string, b: Uint8Array): Promise<void> } } | undefined)?.fs;
  if (!fs) return;
  const gen = accountGeneration();
  const body = JSON.stringify({ skills: sanitizeSkills(skills), revision: str(revision) });
  await writeCurrent(gen, storage as never, SKILLS_CACHE_FILE, new TextEncoder().encode(body));
}

export type SkillsNet = { json: typeof authedJSON };

/** GET /api/skills, cache it per account, and answer the picker view; on any failure keep the cache and say offline. */
export async function skillsRefresh(query: unknown, storage?: unknown, net?: SkillsNet): Promise<{ skills: ChatSkill[]; revision: string; loaded: boolean; offline: boolean; note: string }> {
  const m = cur();
  const call = net ?? { json: authedJSON };
  try {
    const r = await call.json('/api/skills');
    const body = obj(r?.body) ? r.body : {};
    const skills = sanitizeSkills(body.skills);
    const revision = str(body.revision);
    if (m.gen !== accountGeneration()) return viewOf(cur(), query);
    m.skills = skills;
    m.revision = revision;
    m.loaded = true;
    m.offline = false;
    await saveSkillsCache(storage, skills, revision);
    return viewOf(m, query);
  } catch {
    await ensureLoaded(storage);
    if (m.gen !== accountGeneration()) return viewOf(cur(), query);
    m.offline = true;
    return viewOf(m, query, 'Showing saved skills. Your computer could not be reached.');
  }
}

/** Sign-out: forget the memory and remove the cached list. Never throws. */
export async function wipeSkillsCache(storage?: unknown): Promise<void> {
  mem = null;
  const fs = (storage as { fs?: { rm(p: string): Promise<void> } } | undefined)?.fs;
  if (!fs) return;
  try { await fs.rm(SKILLS_CACHE_FILE); } catch { /* absent */ }
}
