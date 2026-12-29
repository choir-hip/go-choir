// Pure composer rules shared by the two Exact clients.
export const SLUG_RE = /^[a-z][a-z0-9_-]{0,39}$/;

export type Macro = { slug: string; args: string; local: string; picker: boolean };

export type ChatSkill = {
  slug: string;
  name: string;
  description: string;
  source: string;
  target: string;
  args: string;
  group: string;
};

/** The client-local built-ins the picker lists under Built in (never sent as macro text). */
export const BUILTIN_SKILLS: ChatSkill[] = [
  { slug: 'nr', name: 'No response', description: 'Add without a reply.', source: 'builtin', target: '', args: 'optional', group: 'Built in' },
  { slug: 'autocompact', name: 'Autocompact', description: 'Tidy the conversation on this phone.', source: 'builtin', target: '', args: 'optional', group: 'Built in' },
];

const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const obj = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);

/**
 * A leading slash command: `/slug` optionally followed by whitespace and args.
 * Only at the start of the message; `/usr/bin` has a second slash and is not a
 * macro; an unknown slug stays ordinary text at send time. `/nr` and
 * `/autocompact` are local built-ins; `/skill-macros` opens the picker.
 */
export function parseMacro(text: unknown): Macro | null {
  if (typeof text !== 'string') return null;
  const s = text.trimStart();
  const m = /^\/([a-z][a-z0-9_-]{0,39})(?:\s+([\s\S]*))?$/.exec(s);
  if (!m) return null;
  const slug = m[1];
  const args = m[2] ?? '';
  const local = slug === 'nr' || slug === 'autocompact' ? slug : '';
  return { slug, args, local, picker: slug === 'skill-macros' };
}

/** The cached skill a draft names, only when the leading slash slug is in the cached list. */
export function activeMacro(text: unknown, skills: unknown): ChatSkill | null {
  const m = parseMacro(text);
  if (!m || m.local || m.picker) return null;
  const list = Array.isArray(skills) ? skills : [];
  for (const raw of list) {
    if (!obj(raw)) continue;
    const slug = str(raw.slug), source = str(raw.source);
    if (slug !== m.slug || source === 'builtin') continue;
    return { slug, name: str(raw.name), description: str(raw.description), source, target: str(raw.target), args: str(raw.args), group: '' };
  }
  return null;
}

/** Insert `/slug ` into the composer: replace a leading command, or make an existing draft the macro's args. */
export function insertMacroText(text: unknown, slug: unknown, caret: unknown): { text: string; caret: number } {
  const current = typeof text === 'string' ? text : '';
  const at = Math.min(Math.max(Math.trunc(typeof caret === 'number' && Number.isFinite(caret) ? caret : 0), 0), current.length);
  const s = typeof slug === 'string' ? slug : '';
  if (!SLUG_RE.test(s)) return { text: current, caret: at };
  const m = parseMacro(current);
  let next: string;
  if (m) next = m.args !== '' ? `/${s} ${m.args}` : `/${s} `;
  else if (current.trim() === '') next = `/${s} `;
  else next = `/${s} ${current}`;
  return { text: next, caret: next.length };
}

/** Group skills for the picker: owner skills "On your computer", repo skills and built-ins "Built in", filtered by query. */
export function groupSkills(skills: unknown, query: unknown): ChatSkill[] {
  const list = Array.isArray(skills) ? skills.filter(obj) : [];
  const q = (typeof query === 'string' ? query : '').trim().toLowerCase().replace(/^\//, '');
  const match = (s: ChatSkill): boolean => q === '' || s.slug.toLowerCase().includes(q) || s.name.toLowerCase().includes(q) || s.description.toLowerCase().includes(q);
  const clean = (raw: Record<string, unknown>, group: string): ChatSkill => ({
    slug: str(raw.slug), name: str(raw.name), description: str(raw.description), source: str(raw.source),
    target: str(raw.target), args: str(raw.args) || 'optional', group,
  });
  const owner = list.filter((s) => str(s.source) === 'owner').map((s) => clean(s, 'On your computer')).filter(match).sort((a, b) => a.slug.localeCompare(b.slug));
  const repo = list.filter((s) => str(s.source) !== 'owner' && str(s.source) !== 'builtin').map((s) => clean(s, 'Built in')).filter(match);
  const built = BUILTIN_SKILLS.filter(match).map((s) => ({ ...s, group: 'Built in' }));
  return [...owner, ...repo, ...built];
}
