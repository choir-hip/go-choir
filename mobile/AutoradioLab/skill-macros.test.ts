// Skill macros: slash parsing, local built-ins, picker grouping, cached list and offline fallback (design 2026-12-20, 4.3).
// Failure list, written before the code:
//  M1 parseMacro matches only a leading /slug token (slug ^[a-z][a-z0-9_-]{0,39}$): start of message only;
//     mid-sentence text is not a macro; /usr/bin has a second slash so it is not a macro; uppercase/space slugs are not macros.
//  M2 local built-ins /nr and /autocompact are client commands (not sent to the computer as macro text); /skill-macros opens the picker;
//     unknown slash text stays ordinary text; the active macro chip shows only when the slug is in the cached skill list.
//  M3 insertMacroText inserts /slug with a trailing space, replacing a leading command or turning an existing draft into its args.
//  M4 the picker groups skills "On your computer" (owner) / "Built in" (repo + /nr + /autocompact), searchable by slug/name/description;
//     cached list survives in app:/data/skills-cache.json per account and is wiped on sign-out.
//  M5 GET /api/skills refresh caches {skills, revision}; offline (request failure) falls back to the cached list and marks offline; no throw.
import { beforeEach, describe, expect, test } from 'bun:test';
import { resetSeam } from './api.ts';
import {
  SKILLS_CACHE_FILE, activeMacro, forgetSkills, groupSkills, insertMacroText, parseMacro,
  skillsRefresh, skillsView, wipeSkillsCache, loadSkillsCache, type ChatSkill,
} from './skill-macros.ts';

const files = new Map<string, Uint8Array>();
const storage = { fs: {
  readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
  atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); },
  rm: async (p: string) => { files.delete(p); },
  stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
} } as never;

const skill = (o: Partial<ChatSkill> = {}): ChatSkill => ({ slug: 'weekly-brief', name: 'Weekly brief', description: 'Summarise the week.', source: 'owner', target: 'desk:autoradio', args: 'optional', ...o });
const skills: ChatSkill[] = [
  skill(),
  skill({ slug: 'repo-skill', name: 'Repo skill', description: 'A repo skill.', source: 'repo', target: '' }),
  skill({ slug: 'lease', name: 'Lease summary', description: 'Read a lease.', source: 'owner', target: 'desk:research' }),
];

beforeEach(() => { files.clear(); resetSeam(); forgetSkills(); });

describe('parseMacro', () => {
  test('M1 start-only, slug grammar, /usr/bin and mid-sentence ignored', () => {
    expect(parseMacro('/weekly-brief')).toEqual({ slug: 'weekly-brief', args: '', local: '', picker: false });
    expect(parseMacro('  /weekly-brief topic: weather')).toEqual({ slug: 'weekly-brief', args: 'topic: weather', local: '', picker: false });
    expect(parseMacro('/a1_b-c  two words')).toEqual({ slug: 'a1_b-c', args: 'two words', local: '', picker: false });
    expect(parseMacro('/usr/bin')).toBeNull();
    expect(parseMacro('/usr/bin/ls -la')).toBeNull();
    expect(parseMacro('please run /weekly-brief')).toBeNull();
    expect(parseMacro('hello /nr')).toBeNull();
    expect(parseMacro('/Weekly-Brief')).toBeNull();
    expect(parseMacro('/two words')).toEqual({ slug: 'two', args: 'words', local: '', picker: false });
    expect(parseMacro('/')).toBeNull();
    expect(parseMacro('')).toBeNull();
    expect(parseMacro('/' + 'x'.repeat(41))).toBeNull();
    expect(parseMacro('/' + 'x'.repeat(40))).toEqual({ slug: 'x'.repeat(40), args: '', local: '', picker: false });
    expect(parseMacro('ordinary sentence')).toBeNull();
  });
  test('M2 local built-ins, picker and known-macro chip', () => {
    expect(parseMacro('/nr')).toEqual({ slug: 'nr', args: '', local: 'nr', picker: false });
    expect(parseMacro('/nr just noting')).toEqual({ slug: 'nr', args: 'just noting', local: 'nr', picker: false });
    expect(parseMacro('/autocompact')).toEqual({ slug: 'autocompact', args: '', local: 'autocompact', picker: false });
    expect(parseMacro('/skill-macros')).toEqual({ slug: 'skill-macros', args: '', local: '', picker: true });
    expect(activeMacro('/weekly-brief', skills)).toMatchObject({ slug: 'weekly-brief', target: 'desk:autoradio' });
    expect(activeMacro('/lease topic', skills)).toMatchObject({ slug: 'lease', target: 'desk:research' });
    expect(activeMacro('/unknown', skills)).toBeNull();
    expect(activeMacro('/nr', skills)).toBeNull();
    expect(activeMacro('/usr/bin', skills)).toBeNull();
    expect(activeMacro('say /weekly-brief', skills)).toBeNull();
  });
  test('M3 insertMacroText', () => {
    expect(insertMacroText('', 'weekly-brief', 0)).toEqual({ text: '/weekly-brief ', caret: 14 });
    expect(insertMacroText('/skill-macros', 'weekly-brief', 13)).toEqual({ text: '/weekly-brief ', caret: 14 });
    expect(insertMacroText('/lease topic: rent', 'weekly-brief', 18)).toEqual({ text: '/weekly-brief topic: rent', caret: 25 });
    expect(insertMacroText('Summarise this', 'weekly-brief', 0)).toEqual({ text: '/weekly-brief Summarise this', caret: 28 });
    expect(insertMacroText('keep', 'Bad Slug', 2)).toEqual({ text: 'keep', caret: 2 });
  });
});

describe('picker, cache and offline', () => {
  test('M4 grouping and search', () => {
    const all = groupSkills(skills, '');
    expect(all.map((s) => s.slug)).toEqual(['lease', 'weekly-brief', 'repo-skill', 'nr', 'autocompact']);
    expect(all.map((s) => s.group)).toEqual(['On your computer', 'On your computer', 'Built in', 'Built in', 'Built in']);
    expect(groupSkills(skills, 'lease').map((s) => s.slug)).toEqual(['lease']);
    expect(groupSkills(skills, '/weekly').map((s) => s.slug)).toEqual(['weekly-brief']);
    expect(groupSkills(skills, 'summarise').map((s) => s.slug)).toEqual(['weekly-brief']);
    expect(groupSkills(skills, 'nothing matches').length).toBe(0);
  });
  test('M4/M5 refresh caches the server list, survives reload, offline falls back, wipe clears', async () => {
    const net = { json: async () => ({ body: { skills, revision: 'rev-1' }, serverTime: null, raw: '' }) };
    const v = await skillsRefresh('', storage, net as never);
    expect(v.revision).toBe('rev-1');
    expect(v.offline).toBe(false);
    expect(v.skills.map((s) => s.slug)).toContain('weekly-brief');
    expect(files.has(SKILLS_CACHE_FILE)).toBe(true);
    // A fresh memory (sign-out-less reload) reads the cache from storage.
    resetSeam(); forgetSkills();
    const cached = await skillsView('', storage);
    expect(cached.skills.map((s) => s.slug)).toContain('weekly-brief');
    expect(cached.revision).toBe('rev-1');
    // Offline: the network fails; the cached list is returned and marked offline, no throw.
    resetSeam(); forgetSkills();
    const offline = await skillsRefresh('', storage, { json: async () => { throw new Error('network: down'); } } as never);
    expect(offline.offline).toBe(true);
    expect(offline.skills.map((s) => s.slug)).toContain('lease');
    expect(offline.note.length).toBeGreaterThan(0);
    // Malformed cache is ignored.
    files.set(SKILLS_CACHE_FILE, new TextEncoder().encode('{"skills":[{"slug":"Bad Slug"},{"slug":"ok-skill","name":"Ok","description":"d","source":"owner"}],"revision":7}'));
    resetSeam(); forgetSkills();
    const sanitized = await skillsView('', storage);
    expect(sanitized.skills.filter((s) => s.slug === 'ok-skill').length).toBe(1);
    expect(sanitized.skills.some((s) => s.slug === 'Bad Slug')).toBe(false);
    // Wipe removes memory and file.
    await wipeSkillsCache(storage);
    expect(files.has(SKILLS_CACHE_FILE)).toBe(false);
    resetSeam(); forgetSkills();
    const empty = await skillsView('', storage);
    expect(empty.skills.map((s) => s.slug)).toEqual(['nr', 'autocompact']);
    expect((await loadSkillsCache(storage)).skills.length).toBe(0);
  });
});
