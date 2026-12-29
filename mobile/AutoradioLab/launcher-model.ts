export type StoryFacts = { route: string; title: string; dek: string; section: string; entities: string[] };
export const addressOf = (f: { route: string }): string => 'pub:' + f.route;
export type Place = { slug: string; name: string; address: string; line: string };
export type Hit = { address: string; title: string; kind: string; detail: string };
/** Search over open pages, places, recent pages and the front list's stories: plain substring on lower-cased text, nothing is interpreted. Best score first, then group, then order. */
export function localHits(query: string, open: { address: string; title: string }[], pl: Place[], recent: { address: string; title: string }[], stories: StoryFacts[], limit = 12): Hit[] {
  const q = query.toLowerCase().split(/\s+/).filter((x) => x !== '').join(' ');
  if (q === '') return [];
  const score = (text: string): number => {
    const t = text.toLowerCase();
    if (t.startsWith(q)) return 3;
    if (t.split(/[^\p{L}\p{N}]+/u).some((w) => w !== '' && w.startsWith(q))) return 2;
    return t.includes(q) ? 1 : 0;
  };
  const out: { s: number; g: number; n: number; h: Hit }[] = [];
  const seen = new Set<string>();
  const add = (g: number, s: number, h: Hit): void => { if (s <= 0 || seen.has(h.address)) return; seen.add(h.address); out.push({ s, g, n: out.length, h }); };
  for (const p of open) add(0, score(p.title), { address: p.address, title: p.title, kind: 'open', detail: 'Open' });
  for (const p of pl) add(1, Math.max(score(p.name), score(p.line) > 0 ? 1 : 0), { address: p.address, title: p.name, kind: 'place', detail: p.line });
  for (const p of recent) add(2, score(p.title), { address: p.address, title: p.title, kind: 'recent', detail: 'Recent' });
  for (const s of stories) {
    const sc = Math.max(score(s.title), score(s.dek) > 0 ? 1 : 0, s.entities.some((e) => score(e) > 0) ? 1 : 0);
    add(3, sc, { address: addressOf(s), title: s.title, kind: 'story', detail: s.section });
  }
  return out.sort((a, b) => (a.s !== b.s ? b.s - a.s : a.g !== b.g ? a.g - b.g : a.n - b.n)).slice(0, limit).map((x) => x.h);
}
