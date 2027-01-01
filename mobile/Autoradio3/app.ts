export const grants = "clock\ncrypto.random";

import {sanitized} from '../AutoradioLab/mail-sanitize.ts'
import {withDeadline} from './timeout-host.ts'
import {crumbsOf,sortEntries,sortKey} from '../AutoradioLab/files-model.ts'
import { headlineAndRest, hostKey } from '../AutoradioLab/reader-source-text.ts';
// Pure transforms for the clean Exact 3 Autoradio client: the public front
// and podcast clips are joined by their canonical story route, and the
// resolved canonical render model is reduced to display blocks. No protocol
// or domain model lives here; the source, revision and blocks stay Choir's.

import { storyImage, storyPictures } from '../AutoradioLab/artwork.ts';
import { buildMine, parseList, rankStories, sections } from '../AutoradioLab/paper-model.ts';

type FrontRoute = { bare: string; permalink: string };
type FrontStory = {
  is_lead?: boolean | null;
  image_url?: string | null; image_alt?: string | null; image_provenance?: unknown;
  title: string;
  dek: string;
  section?: string | null;
  sections?: string[] | null;
  entities?: {id:string; label:string}[] | null;
  latest_revision: number;
  route: FrontRoute;
};
type PaperSection = { id: string; label: string };
type FrontFeed = { edition_id?: string | null; stories: FrontStory[]; sections?: PaperSection[] | null };
export function paperSections(feed: FrontFeed): PaperSection[] {
  const seen = new Set<string>();
  return (feed.sections ?? []).filter(({id,label}) => {
    if (!id.trim() || !label.trim() || seen.has(id)) return false;
    seen.add(id);
    return true;
  });
}

export function paperStories(feed: FrontFeed): Track[] {
  return buildQueue(feed, { generated_at: '', clips: [] });
}

function picture(story: FrontStory) {
  const art = storyImage(story.image_url, story.image_alt, story.image_provenance);
  return {imageUrl:art?.url??'',imageAlt:art?.alt??'',imageCredit:art?.credit??''};
}

export function personalFront(feed: FrontFeed, topics: string[]): { state: string; rows: Track[] } {
  const stories = parseList(feed);
  const mine = buildMine(stories, topics, sections(paperSections(feed), stories));
  const newest = stories.reduce((time, story) => Math.max(time, story.updated ?? 0), 0);
  const byRoute = new Map(paperStories(feed).map(row => [row.route, row]));
  const ranked = feed.edition_id?.trim() ? mine.stories : rankStories(mine.stories, newest, mine.priority);
  return { state: mine.state, rows: ranked.flatMap(s => byRoute.get(s.route) ?? []) };
}

type ClipStory = { route: string; version: number; title: string };
type Clip = {
  clip_id: string;
  story: ClipStory;
  show: string;
  episode_title: string;
  audio_url: string;
  feed_url?: string | null;
  episode_guid?: string | null;
  duration_seconds: number;
  start: number;
  end: number;
  quote: string;
};
type ClipFeed = { generated_at: string; clips: Clip[] };

type Track = {
  imageUrl: string; imageAlt: string; imageCredit: string;
  id: string;
  title: string;
  dek: string;
  route: string;
  clipVersion: number;
  articleRevision: number;
  show: string;
  episodeTitle: string;
  quote: string;
  record: string;
  start: number;
  end: number;
  durationSeconds: number;
};

type RenderBlock = {
  id: string;
  kind: string;
  text: string;
  start: number;
  end: number;
  span_id?: string|null;
  text_hash?: string|null;
};
type SourceParagraph = {type?:string|null;text?:string|null;attrs?:{id?:string|null;source_entity_id?:string|null;display_mode?:string|null}|null;content?:SourceParagraph[]|null}
type Evidence = {ref?:{quote?:string|null}|null;anchor_id?:string|null;source_entity_id?:string|null; snapshot_text?:string|null; access_policy?:{route?:string|null;visibility?:string|null}|null}
type StoryRun = {pigmentQuote:string; text:string; sup:string; title:string; route:string; url:string; excerpt:string}
const SUPER_DIGITS = '⁰¹²³⁴⁵⁶⁷⁸⁹';
function superDigits(n: number): string {
  return String(n).replace(/[0-9]/g, d => SUPER_DIGITS.charAt(Number(d)));
}
type DisplayBlock = {
  runs: StoryRun[];
  id: string;
  spanId: string;
  textHash: string;
  start: number;
  end: number;
  kind: string;
  text: string;
  level: number;
};

function prepareClips(front: FrontFeed, clips: ClipFeed): Track[] {
  const byStory = new Map<string, Clip[]>();
  for (const clip of clips.clips) {
    const route = clip.story?.route || "";
    if (route === "") continue;
    if (!/^https?:\/\//i.test(clip.audio_url || "")) continue;
    if (!clip.clip_id?.trim() || !Number.isFinite(clip.start) || !Number.isFinite(clip.end)
        || clip.start < 0 || clip.end <= clip.start) continue;
    const candidates = byStory.get(route) ?? [];
    candidates.push(clip);
    byStory.set(route, candidates);
  }
  const tracks: Track[] = [];
  const used = new Set<string>();
  for (const story of front.stories) {
    const route = story.route?.bare || "";
    const clip = byStory.get(route)?.find(candidate => !used.has(candidate.clip_id));
    if (!clip) continue;
    byStory.delete(route);
    used.add(clip.clip_id);
    tracks.push({
      ...picture(story),
      id: clip.clip_id,
      title: story.title || clip.story.title,
      dek: story.dek || "",
      route,
      clipVersion: clip.story.version || 0,
      articleRevision: verifiedRevision(route, story.route.permalink, story.latest_revision),
      show: clip.show || "",
      episodeTitle: clip.episode_title || "",
      quote: clip.quote || "",
      record: JSON.stringify(clip),
      start: clip.start || 0,
      end: clip.end || 0,
      durationSeconds: clip.duration_seconds || 0,
    });
  }
  return tracks;
}

export function presentBlocks(blocks: RenderBlock[], title='', refs:ArticleReference[]|null=[], evidence:Evidence[]|null=[], page='', paragraphs:SourceParagraph[]=[]): DisplayBlock[] {
  const marks=new Map<number,StoryRun|null>()
  const ids=new Map<number,string>()
  const snapshots=new Map<string,string>()
  const bySource=new Map<string,string[]>()
  for(const t of evidence??[]){
    if(!t.source_entity_id || t.access_policy?.route!=='public' || t.access_policy.visibility!=='public')continue
    const quote=t.snapshot_text?.trim()||t.ref?.quote?.trim()
    if(!quote)continue
    if(t.anchor_id)snapshots.set(JSON.stringify([t.source_entity_id,t.anchor_id]),quote)
    const quotes=bySource.get(t.source_entity_id)??[]
    quotes.push(quote)
    bySource.set(t.source_entity_id,quotes)
  }
  for(const ref of refs??[]){
    const source=presentSources([ref],page)[0]
    if(!source)continue
    for(const n of ref.citation_numbers??[]){
      if(!Number.isSafeInteger(n)||n<1)continue
      if(marks.has(n)&&marks.get(n)?.url!==source.url){marks.set(n,null);continue}
      ids.set(n,ref.id??'')
      marks.set(n,{text:String(n),sup:superDigits(n),title:source.title,url:source.url,route:ref.target_kind==='story'?ref.route!:'',
        excerpt:source.excerpt,pigmentQuote:""})
    }
  }
  // The projector walks source nodes in order, merging adjacent equal
  // markers separated only by spaces. Display blocks may split any node.
  const groups=new Map<string,string[][]>()
  function visit(nodes:SourceParagraph[]){
    let previous=''
    for(const node of nodes){
      if(node.type==='text' && /^ *$/.test(node.text??''))continue
      const source=node.attrs?.source_entity_id
      if(node.type==='source_ref' && source && node.attrs?.display_mode!=='expanded_ref'){
        const matches=groups.get(source)??[]
        if(previous!==source)matches.push([])
        const quote=snapshots.get(JSON.stringify([source,node.attrs?.id]))
        if(quote)matches[matches.length-1].push(quote)
        groups.set(source,matches)
        previous=source
      }else{
        previous=''
        if(node.content?.length)visit(node.content)
      }
    }
  }
  visit(paragraphs)
  const counts=new Map<string,number>()
  const offsets=new Map<string,number>()
  const markers=/\[([1-9]\d*)\]/g
  for(const block of blocks)for(const hit of (block.text||'').matchAll(markers)){
    const id=ids.get(Number(hit[1]))
    if(id)counts.set(id,(counts.get(id)??0)+1)
  }
  function inline(text:string){
    const runs:StoryRun[]=[]
    let start=0
    const plain=(t:string)=>{if(t)runs.push({text:t,sup:'',pigmentQuote:'',title:'',url:'',route:'',excerpt:''})}
    for(const hit of text.matchAll(markers)){
      const mark=marks.get(Number(hit[1]))
      if(!mark)continue
      let seg=text.slice(start,hit.index)
      const prev=runs.at(-1)
      if(prev?.url && /^[ \t]*$/.test(seg)){
        plain('\u2060\u202F\u2060')
      }else{
        if(prev?.url && /^[,.;:!?)]/.test(seg))seg='\u2060'+seg
        const glued=seg.replace(/[ \t]+$/,'')
        if(glued){
          plain(glued.endsWith('\n')?glued:glued+'\u2060')
        }else if(prev && !prev.url && prev.text){
          prev.text=prev.text.replace(/[ \t]+$/,'')
          if(prev.text && !prev.text.endsWith('\n') && !prev.text.endsWith('\u2060'))prev.text+='\u2060'
        }
      }
      const id=ids.get(Number(hit[1]))
      const matches=id?groups.get(id):undefined
      const offset=offsets.get(id??'')??0
      if(id)offsets.set(id,offset+1)
      const quotes=id && matches && matches.length===counts.get(id)?matches[+offset]:[]
      const unique=id && !matches && bySource.get(id)
      const snapshot=[...new Set(quotes)].join('\n\n')||(unique&&unique.length===1?unique[0]:'')
      runs.push({...mark,excerpt:snapshot||mark.excerpt,pigmentQuote:snapshot||mark.pigmentQuote})
      start=hit.index!+hit[0].length
    }
    let tail=text.slice(start)
    if(runs.at(-1)?.url && /^[,.;:!?)]/.test(tail))tail='\u2060'+tail
    plain(tail)
    return runs
  }
  return blocks.map((block, index) => {
    let kind = block.kind || "paragraph";
    let text = block.text || "";
    let level = 0;
    if (kind === "heading") {
      const match = /^(#{1,6})\s+/.exec(text);
      level = match ? Math.min(3, match[1].length) : 2;
      if (match) text = text.slice(match[0].length);
    } else if (kind === "blockquote" || kind === "quote") {
      kind = "quote";
      text = text.replace(/^>\s?/, "");
    } else if (kind === "list_item" || kind === "bullet") {
      kind = "list_item";
      text = text.replace(/^[-*]\s+/, "");
    }
    return {
      id: block.id || `block-${index}`,
      spanId: block.span_id || "",
      textHash: block.text_hash || "",
      start: block.start || 0,
      end: block.end || 0,
      kind,
      text: text.trim(),
      runs:inline(text.trim()),
      level,
    };
  }).filter((b,i)=>i!==0 || b.kind!=='heading' || b.text!==title.trim());
}

import { samples, readCut, disposeCut, playableClip } from './cut-host.ts';
import { speechFromResolved } from './story-speech.ts';

import { resolveVoice, voiceSampleLine, VOICES } from '../AutoradioLab/voice-catalog.ts';
export function narrators(platform?: string): {id:string; label:string}[] {
  if (platform && platform !== 'web') {
    return [
      { id: 'auto', label: 'Auto (rotate cast)' },
      ...['heart', 'miles', 'maeve', 'hadley'].map(id => {
        const v = resolveVoice(id);
        return { id: v.id, label: v.label };
      }),
    ];
  }
  return VOICES.map(({id,label}) => ({id,label}));
}

export async function voicePreview(id:string, key:string):Promise<{key:string;url:string;seconds:number;reason:string;chunkIndex:number;chunkCount:number;baseSeconds:number;totalSeconds:number;chunkStarts:number[]}> {
  if(!key){
    samples.dispose()
    return {key,url:'',seconds:0,reason:'',chunkIndex:0,chunkCount:1,baseSeconds:0,totalSeconds:0,chunkStarts:[0]}
  }
  return samples.read('',key,voiceSampleLine(resolveVoice(id)),id)
}

export async function verifiedCut(
  record: string,
  key: string,
  words: string,
  voice: string,
  route = '',
  articleRevision = 0,
  chunkIndex = 0,
  title = '',
  dek = '',
): Promise<{key:string; url:string; seconds:number; reason:string; chunkIndex:number; chunkCount:number; baseSeconds:number; totalSeconds:number; chunkStarts:number[]}> {
  return readCut(record, key, words, voice, route, articleRevision, chunkIndex, title, dek);
}

type NarrationView = {
  route:{bare:string;permalink:string;state:string}; publication:{title:string;state:string};
  version:{revision:number}; artifact:{content:string;render_model:RenderBlock[]};
}
export function narrationTexts(rows: Track[], views: NarrationView[]): string[] {
  return rows.map(row => {
    if (row.record || !(row.articleRevision > 0)) return '';
    const view = views.find(v => v?.route?.bare === row.route &&
      v.route.permalink === row.route + '/v' + row.articleRevision &&
      v.version.revision === row.articleRevision && v.publication.state === 'published' && v.route.state === 'active');
    return view ? speechFromResolved(view, row.title, row.dek).text : '';
  });
}

function buildQueue(front: FrontFeed, clips: ClipFeed): Track[] {
  const usable = clips.clips.filter(row => playableClip(JSON.stringify(row)) !== null);
  const matched = new Map(prepareClips(front, { ...clips, clips: usable }).map(t => [t.route, t]));
  const seen = new Set<string>();
  const rows: Track[] = [];
  for (const story of front.stories) {
    const route = story.route?.bare;
    if (!route || seen.has(route) || !story.title?.trim()) continue;
    seen.add(route);
    const clip = matched.get(route);
    if (clip) {
      rows.push(clip);
      continue;
    }
    rows.push({...picture(story),id:'summary:' + route, title:story.title, dek:story.dek || '', route,
      clipVersion:0, articleRevision:verifiedRevision(route, story.route.permalink, story.latest_revision), show:'Autopaper',
      episodeTitle:story.dek ? 'Story summary' : 'Headline', quote:story.dek || '',
      record:'', start:0, end:0, durationSeconds:0});
  }
  return rows;
}

export function prepareQueue(front: FrontFeed, clipsGen: number): Track[] {
  return buildQueue(front, getPublicClipsFeed(clipsGen));
}

type ArticleReference = { id?: string|null; route?: string | null; excerpt?: string | null; citation_numbers?: number[] | null; kind?: string | null; target_kind?: string | null; url?: string | null; title?: string | null };
type ReaderSource = { excerpt: string; numbers: string; url: string; host: string; title: string };

import {publicationRoute,verifiedRevision,previousRevision,revisionLink} from './publication-route.ts'
export {revisionLink} from './publication-route.ts'
import {relatedStories as pureRelatedStories,storyHearIt as pureStoryHearIt,storyNavigation as pureStoryNavigation,paperFreshness as purePaperFreshness} from './reader-nav.ts'
export {storyRefs,storyVersions} from './reader-nav.ts'
export function storyNavigation(
  currentPage: string,
  listings: Track[],
  tracks: Track[],
  front?: FrontFeed | null,
  category?: FrontFeed | null,
  publishedAt = '',
  _freshTick = 0,
) {
  return pureStoryNavigation(currentPage, listings, tracks, front, category, publishedAt, Date.now());
}
export function paperTimestamps(
  feed: FrontFeed | null | undefined,
  rows: Track[],
  sectionId: string,
  sectionLabel: string,
  mineOpen: boolean,
  _freshTick = 0,
) {
  return purePaperFreshness(feed, rows, sectionId, sectionLabel, mineOpen, Date.now());
}
import {fetchPublicClips,getCachedStoryView,getPublicClipsFeed,getPublicClipsForRoute,prefetchAdjacent,resolveStoryCached,type ClipFeedSummary,type ResolvedStoryData} from './story-cache.ts'

export async function loadPublicClips(tick: number): Promise<ClipFeedSummary> {
  return fetchPublicClips(browserOrigin(), tick);
}

export async function resolveStory(route: string, reloadTick: number): Promise<ResolvedStoryData> {
  return resolveStoryCached(browserOrigin(), route, reloadTick);
}

export async function prefetchAdjacentStories(prevPage: string, nextPage: string, currentPermalink: string): Promise<number> {
  return prefetchAdjacent(browserOrigin(), prevPage, nextPage, currentPermalink);
}

export function relatedStories(
  currentRoute: string,
  currentTitle: string,
  refs: ArticleReference[] | null,
  front: FrontFeed | null,
  category: FrontFeed | null,
  clipsGen: number,
  limit: number,
) {
  return pureRelatedStories(currentRoute, currentTitle, refs, front, category, getPublicClipsFeed(clipsGen), limit);
}

export function storyHearIt(bareRoute: string, clipsGen: number, limit: number) {
  return pureStoryHearIt(bareRoute, getPublicClipsForRoute(bareRoute, clipsGen), limit);
}

export function presentSources(refs: ArticleReference[] | null, readerPage = ""): ReaderSource[] {
  const pages = new Map<string, { url: string; host: string; title: string; excerpt: string; marks: Set<number> }>();
  for (const ref of refs ?? []) {
    if (ref.kind !== 'cited' || !ref.url) continue;
    if (ref.target_kind === 'story') {
      if (!ref.route || ref.route === readerPage || !publicationRoute.test(ref.route)) continue;
      const canonical = 'https://choir.news' + ref.route;
      if (ref.url !== canonical && ref.url !== encodeURI(canonical)) continue;
    } else if (ref.target_kind !== 'external') continue;
    let target: URL;
    try { target = new URL(ref.url); } catch { continue; }
    if (target.protocol !== 'https:' || target.username || target.password) continue;
    const key = target.host.replace(/^www[.]/, '') + target.pathname.replace(/[/]+$/, '') + target.search;
    const page = pages.get(key) ?? {
      url: target.href, host: target.host, ...headlineAndRest(ref.title ?? '', target.hostname, ref.excerpt ?? '', [], target.href), marks: new Set<number>(),
    };
    for (const n of ref.citation_numbers ?? []) {
      if (Number.isSafeInteger(n) && n > 0) page.marks.add(n);
    }
    pages.set(key, page);
  }
  // Stable sort keeps unnumbered sources in response order.
  return [...pages.values()]
    .map(({marks, ...page}) => ({...page, ordered: [...marks].sort((a,b) => a-b)}))
    .sort((a,b) => (a.ordered[0] ?? Infinity) - (b.ordered[0] ?? Infinity))
    .map(({ordered, ...page}) => ({...page, numbers: ordered.join(', ')}));
}

// Only follow published neighbors. A failed publish can leave holes.
export function publicationSteps(bare:string, permalink:string, revision:number,
  nav?:{revision:number,prev:number,next?:number|null,latest?:number|null}|null) {
  const steps:{route:string,label:string,number:number,source:string}[]=[]
  if (!nav || nav.revision!==revision || !revisionLink(bare,permalink,revision)) return steps
  const add=(n:number,label:string)=>{
    const route=bare+'/v'+n
    if (revisionLink(bare,route,n)) steps.push({route,label,number:n,source:permalink})
  }
  const next=nav.next??0, latest=nav.latest??0
  if (previousRevision(bare,permalink,revision,nav)) add(nav.prev,'Earlier')
  if (next>revision && next<latest) add(next,'Next')
  if (latest>revision) add(latest,'Latest')
  return steps
}

// Keep the article rows mounted while queue membership changes. Return one
// small control description per listing, including hidden history positions.
type PaperItem = Pick<Track, 'route' | 'dek' | 'record'>;
export function paperChoices(listings: PaperItem[], tracks: PaperItem[], index: number) {
  const positions = new Map(tracks.map((track, i) => [track.route, i] as const));
  return listings.map(story => {
    const route = story.route;
    const at = positions.get(route);
    const item = at === undefined ? story : tracks.at(at)!;
    const kind = item.record ? 'excerpt' : item.dek ? 'summary' : 'headline';
    if (at !== undefined && at <= index) {
      return {route, play:'', next:at === index ? 'Selected' : '', disabled:true};
    }
    const first = at === index + 1;
    return {route, play:'Play '+kind+' now', disabled:first,
      next:first ? 'Up next' : at === undefined ? 'Play '+kind+' next' : 'Play next'};
  });
}

import { isSlowHost } from './slow-host-host.ts';

import {paintControls} from './surface-host.ts'
export function slowMotionHost(id:string,paper:string,paper2:string,inks:string,reduced:boolean): boolean {
  paintControls(id,paper,paper2,inks,reduced)
  return isSlowHost()
}
import { fieldPaint, groundPaint, groundTones } from '../AutoradioLab/rothko-field.ts';
import { windowDabs } from '../AutoradioLab/rothko-dab.ts';
export function titleDabs(paper:string, muted:string) {
  return windowDabs(paper, muted, isSlowHost() ? 1 : 2).flatMap(({kind,coats,rest}) =>
    coats.map(({id,d,fill,opacity}) => ({kind,id,d,ink:fill,alpha:opacity,quiet:rest.find(c=>c.id===id)?.opacity ?? 0})))
}
import { brushPaint } from '../AutoradioLab/rothko-brush.ts';

export function sourcePaint(target:string,quote:string,width:number,height:number,id:string,body:string,inks:string,reduced:boolean,paper:string){
  const [fg,,accent,accent2]=inks.split(';')
  const identity=target.startsWith('/')?'pub:'+target:hostKey(new URL(target).hostname)
  const paint=fieldPaint(identity,quote,{id,paper,paper2:body,fg,accent,accent2,
    fieldMode:id.startsWith('rothko')?'color-field':''})
  return fieldLayers([paint.seed,paint.body,paint.undercoat,paint.halo].join('|'),width,height,body,inks,reduced,paper)
}

// Normalize a contour path (absolute M, relative l) from measured viewBox
// units into a literal 0..4096 square so Web, iOS and Android share one SVG.
function scaleContour(d: string, width: number, height: number): string {
  const sx = 4096 / Math.max(1, width), sy = 4096 / Math.max(1, height);
  let px = 0, py = 0, ox = 0, oy = 0, axis = 0;
  return d.replace(/-?[0-9]+(?:\.[0-9]+)?/g, token => {
    const val = Number(token);
    if (axis === 0) {
      axis = 1;
      px += val;
      const next = Math.round(px * sx * 1000);
      const delta = next - ox;
      ox = next;
      return String(delta / 1000);
    }
    axis = 0;
    py += val;
    const next = Math.round(py * sy * 1000);
    const delta = next - oy;
    oy = next;
    return String(delta / 1000);
  });
}

import { withAlpha } from '../AutoradioLab/theme-color.ts';

export function fieldLayers(seed: string, width: number, height: number, body = '', inks = '', reduced = false, paper = '', elevated = '') {
  // A dock tile supplies the paint computed for its address at staging.
  const [identity, tileBody, tileUnder, tileHalo] = seed.split('|');
  const room = identity === 'bar' ? '~14x8' : identity === 'launcher-layer' ? '~20x12' : '';
  const g = groundPaint(`${identity}|${Math.ceil(width / 4) * 4}x${Math.ceil(height / 4) * 4}${reduced ? "" : room}`);
  const [fg, muted, accent, accent2, onAccent, success, danger] = inks.split(';');
  const palette = {paper, paper2: body, fg, muted, accent, accent2, onAccent, success, danger};
  const tones = groundTones(palette);
  const under = tileUnder || (room ? (g.warm ? tones.deepWarm : tones.deep) : g.warm ? tones.glowWarm : tones.glow);
  const surface = tileBody || (room ? paper : body);
  // Repeated non-lead Paper rows omit the 3 oversized 1.5x brush masks while keeping all 9 Rothko contour coats.
  const wantStrokes = identity !== 'paper-row';
  const paint = wantStrokes && !reduced && g.hasTiles && tones.brushed ? brushPaint(`${surface}|${under}|${tileBody ? fg : room ? '' : inks}`, palette) : { pigment: '', light: '', dark: '' };
  return g.coats.map((coat, id) => {
    const alpha = g.veil ? (tones.veil[+id] ?? coat.opacity) : coat.opacity;
    const ink = coat.role === 'body' ? surface : coat.role === 'halo' ? (tileHalo || tones.halo) : under;
    const bloomInk = coat.role === 'body' ? elevated : (coat.role === 'halo' || !g.warm ? accent : accent2);
    return {
      id, d: coat.d, scaled: scaleContour(coat.d, g.fullWidth, g.fullHeight), under, role: coat.role, warm: g.warm, animated: !isSlowHost(), alpha,
      ink,
      fill: withAlpha(ink, alpha),
      bloomFill: elevated ? withAlpha(bloomInk, alpha) : '',
      view: `0 0 ${g.fullWidth} ${g.fullHeight}`,
      offset: -g.bleed, width: width + 2 * g.bleed, height: height + 2 * g.bleed,
      clip: id === 0 ? g.clip : 'none',
      pigment: paint.pigment,
      light: paint.light, dark: paint.dark,
      px: g.bleed + g.px, py: g.bleed + g.py, pw: g.pw, ph: g.ph,
      wx: g.bleed + g.wx, wy: g.bleed + g.wy, ww: g.ww, wh: g.wh,
    };
  });
}

export function pageCoats(paper: string, paper2: string, inks: string, reduced: boolean) {
  const [fg, muted, accent, accent2, onAccent, success, danger] = inks.split(';');
  const palette = {paper, paper2, fg, muted, accent, accent2, onAccent, success, danger};
  if (reduced || !groundTones(palette).brushed) return [];
  return brushPaint(`${paper}|${paper2}|ground`, palette).coats;
}

import {paintedVisit} from './tray-host.ts'
export async function trayPaintedOut(visit:number):Promise<number>{
  return paintedVisit(visit)
}

import {directoryRows,directory,episodes,readTranscript} from './shows.ts'
export function searchResults(results:{feedUrl:string|null,collectionName:string|null,trackName:string|null,artistName:string|null}[]):{title:string,feed:string,author:string}[]{
  return directoryRows({results},'search')
}
export async function findShows():Promise<{title:string,feed:string,author:string}[]>{
  return directory()
}
export async function showEpisodes(feed:string):Promise<{rows:Track[],summary:string,author:string}>{
  const shelf=await episodes(feed)
  return {...shelf, rows:shelf.rows.map(row=>({...row,imageUrl:"",imageAlt:"",imageCredit:""}))}
}

import {authFetch,browserOrigin,webAccount,selectedPassage,nativePasskeyBegin,nativePasskeyFinish,nativeReviewerLogin} from './account-host.ts'
function accountResult(result:{state:string,owner:string,message:string,label?:string}){
  return {...result,label:result.label ?? ''}
}
export async function accountAction(op:string,address:string,owner:string):Promise<{state:string,owner:string,message:string,label:string}>{
  return accountResult(await webAccount(op,address,owner))
}
export async function passkeyBegin(mode:string,code:string,nonce:number):Promise<{ok:boolean,options:string,message:string}>{
  return nativePasskeyBegin(mode,code,nonce)
}
export async function passkeyFinish(mode:string,credential:string):Promise<{state:string,owner:string,message:string,label:string}>{
  return accountResult(await nativePasskeyFinish(mode,credential))
}
export async function reviewerSignIn(username:string,password:string):Promise<{state:string,owner:string,message:string,label:string}>{
  return accountResult(await nativeReviewerLogin(username,password))
}

import {ask,articleContext} from './ask.ts'
export async function submitAsk(owner:string,slug:string,computer:string,thread:string,id:string,words:string,address:string,title:string,text:string,send:boolean):Promise<{state:string,answer:string,computer:string,thread:string,id:string,owner:string}>{
  return ask({owner,slug,computer,thread,id,words,address,title,text},send)
}

import {programmeClient,selectProgrammeInputs,sheetClient,sheetOpsClient,timeOfDayPhrase,type ProgrammeResult,type SheetResult,type SheetOpsResult} from './programme.ts'
function verifiedExtraClips(clipsGen:number):Track[]{
  const extraClips:Track[]=[]
  for(const clip of getPublicClipsFeed(clipsGen).clips){
    const raw=JSON.stringify(clip)
    if(playableClip(raw)===null)continue
    extraClips.push({
      imageUrl:'',imageAlt:'',imageCredit:'',
      id:clip.clip_id,
      title:clip.story?.title||clip.episode_title||clip.show||'',
      dek:'',
      route:clip.story?.route||'',
      clipVersion:clip.story?.version||0,
      articleRevision:clip.story?.version||0,
      show:clip.show||'',
      episodeTitle:clip.episode_title||'',
      quote:clip.quote||'',
      record:raw,
      start:clip.start||0,
      end:clip.end||0,
      durationSeconds:clip.duration_seconds||0,
    })
  }
  return extraClips
}
export async function fetchProgramme(owner:string,cause:string,tracks:Track[],index:number,heard:Track[],prepared:Track[],removedRoutes:string[],seenKeys:string[],generation:number,clipsGen:number):Promise<ProgrammeResult>{
  const {ahead,candidates}=selectProgrammeInputs(tracks,index,heard,prepared,removedRoutes,seenKeys)
  return programmeClient(authFetch,browserOrigin())(owner,cause,ahead,candidates,generation,verifiedExtraClips(clipsGen))
}
export function timeOfDayGreeting():string{
  return timeOfDayPhrase(new Date())
}
export async function loadRunSheet(owner:string,prepared:Track[],seenKeys:string[],generation:number,clipsGen:number,allowOpen:boolean,includeWelcome:boolean):Promise<SheetResult>{
  return sheetClient(authFetch,browserOrigin())(owner,prepared,generation,verifiedExtraClips(clipsGen),seenKeys,allowOpen,includeWelcome)
}
export async function reportSheetOps(owner:string,event:string,ids:string[],quotes:string[]):Promise<SheetOpsResult>{
  if(event!=='start'&&event!=='finished'&&event!=='skipped'&&event!=='failed'&&event!=='remove'){
    return {state:'noop',owner,version:0,epoch:0}
  }
  return sheetOpsClient(authFetch,browserOrigin())(owner,event,ids,quotes)
}

import {workspace,openCopy} from './workspace.ts'
export async function extractFile(owner:string,computer:string,area:string,key:string):Promise<{id:string}>{
  return openCopy(authFetch,browserOrigin())(owner,computer,area,key)
}
type LibraryRow = {canCopy:boolean,key:string,title:string,detail:string,terms:string,attached:boolean,snippet:string,stamp:string,unread:boolean,bytes:number,modified:number,format:string}
export function folderOrder(rows:LibraryRow[],order:string,descending:boolean,ticket:string):{ticket:string,rows:LibraryRow[]} {
  const entries=rows.map(row=>({name:row.title,path:row.key,isDirectory:row.key.startsWith('folder:'),size:row.bytes,modified:row.modified||null}))
  const items=new Map(rows.map(row=>[row.key,row]))
  return {ticket,rows:sortEntries(entries,sortKey(order),descending).map(entry=>items.get(entry.path)!)}
}
// Recheck both identities on explicit reveal. No message HTML enters Contract state.
export async function originalMail(owner:string,computer:string,key:string,ticket:string):Promise<{ticket:string,slot:string}>{
  if(!owner||!computer||!key.startsWith('message:'))throw Error('No message')
  let slot=''
  await workspace(authFetch,browserOrigin(),undefined,html=>{slot=presentOriginal(sanitized(html))})(owner,computer,'Mail',key)
  if(!slot)throw Error('No formatted message')
  return {ticket,slot}
}
export async function openWorkspace(owner:string,computer:string,area:string,key:string,ticket:string):Promise<{hasOriginal:boolean,crumbs:{name:string,path:string}[],unreadCount:number,structured:boolean,panels:Panel[],slot:string,envelope:string,reply:string,subject:string,approval:string,thread:string,doc:string,base:string,preview:{slot:string,kind:string,text:string,level:number,href:string,runs:{text:string,href:string}[]}[],ticket:string,error:boolean,computer:string,title:string,body:string,more:string,rows:LibraryRow[]}>{
  try{
    const view=await workspace(authFetch,browserOrigin(),presentPlates)(owner,computer,area,key)
    let slot=''
    if((area==='Files'||area==='Imported documents')&&key.startsWith('file:')&&/\.pdf$/i.test(key)&&hasFileViewer && browserOrigin()){
      try{
        const file=await downloadOriginal(authFetch,browserOrigin(),owner,computer,area,key)
        slot=presentPdf(file.name,pdfBytes(file))
        view.body=''
      }catch(error){
        await workspace(authFetch,browserOrigin())(owner,computer,'scope','')
        view.body=error instanceof RangeError?'This PDF exceeds the 32 MB browser limit.':'Could not open this PDF. Try downloading the original.'
      }
    }else if((area==='Files'||area==='Imported documents')&&key.startsWith('file:')&&mediaMime(view.title)&&hasFileViewer && browserOrigin()){
      try{
        const file=await downloadOriginal(authFetch,browserOrigin(),owner,computer,area,key)
        slot=presentMedia(file.name,file.bytes,mediaMime(file.name))
        view.body=''
      }catch(error){
        await workspace(authFetch,browserOrigin())(owner,computer,'scope','')
        view.body=error instanceof RangeError?'This recording exceeds the 32 MB browser limit.':'Could not open this recording. Try downloading the original.'
      }
    }else if((area==='Files'||area==='Imported documents')&&key.startsWith('file:')&&/\.(png|jpe?g|gif|webp)$/i.test(key)&&hasFileViewer && browserOrigin()){
      try{
        const file=await downloadOriginal(authFetch,browserOrigin(),owner,computer,area,key)
        slot=presentImage(file.name,file.bytes,pictureMime(file))
        view.body=''
      }catch{
        await workspace(authFetch,browserOrigin())(owner,computer,'scope','')
        view.body='Could not display this image. Try downloading the original.'
      }
    }
    const crumbs=key.startsWith('folder:')&&(area==='Files'||area==='Imported documents')
      ? crumbsOf(key.slice(7)).slice(area==='Files'?0:1) : []
    return {...view,hasOriginal:view.hasOriginal??false,crumbs,unreadCount:view.unreadCount??0,preview:view.preview.map(part=>({runs:[],slot:"",...part})),envelope:view.envelope||"",rows:view.rows.map(row=>({canCopy:false,bytes:0,modified:0,format:'',terms:'',attached:false,snippet:'',stamp:'',unread:false,...row})),slot,ticket,error:false}
  }
  catch{return {hasOriginal:false,crumbs:[],unreadCount:0,structured:false,panels:[],slot:'',envelope:'',reply:'',subject:'',approval:'',thread:'',doc:'',base:'',preview:[],ticket,error:true,computer:'',title:'',body:'',more:'',rows:[]}}
}

import {writeDocument} from './write.ts'
export async function commitDocument(owner:string,computer:string,doc:string,base:string,title:string,words:string):Promise<{state:string,revision:string,id:string,title:string}>{
  return writeDocument(authFetch,browserOrigin())(owner,computer,doc,base,title,words)
}

import {hasFileViewer,chooseFile,offerDownload,presentPdf,presentImage,presentMedia,presentPlates,presentOriginal} from './upload-host.ts'
import {upload,downloadOriginal,pdfBytes,pictureMime,mediaMime} from './upload.ts'
export async function addFile(owner:string,computer:string,area:string,key:string):Promise<{state:string}>{
  const folder=key===''?(area==='Files'?'/':'/Imported documents'):key.startsWith('folder:')?key.slice(7):''
  return upload(authFetch,browserOrigin())(owner,computer,area,folder,await chooseFile())
}

import {mailWrite,type MailFile} from './mail-write.ts'
export async function mailAction(attempt:number,owner:string,computer:string,id:string,version:string,to:string,subject:string,text:string,reply:string,files:MailFile[]):Promise<{attempt:number,owner:string,computer:string,state:string,id:string,version:string}>{
  const result=await mailWrite(authFetch,browserOrigin())(owner,computer,id,version,to,subject,text,reply,files)
  return {attempt,owner,computer,...result}
}

import {computerAction} from './computer.ts'
export async function controlComputer(owner:string,id:string,op:string):Promise<{state:string}>{
  return computerAction(authFetch,browserOrigin(),owner,id,op)
}

import {evaluatePanel,readDesk,liveDesk,documentPanels,superLabel,type Panel} from './desk.ts'
export async function deskReading(generation:number,live:boolean,owner:string):Promise<{rows:Panel[],stale:boolean,measured:string,generation:number}>{
  return {...await (live?liveDesk(authFetch,browserOrigin(),owner):readDesk(requestHTTP)),generation}
}

import {moderate} from './listener.ts'
export async function listenerChoice(owner:string,key:string,op:string):Promise<{state:string}>{
  return {state:await moderate(authFetch,browserOrigin(),owner,key,op)}
}

import {capture} from './record-host.ts'
export async function takeCapture(key:string):Promise<{key:string,state:string,url:string}>{return capture(key)}
import {packageChange} from './package-change.ts'
export async function requestPackage(owner:string,computer:string,key:string,op:string):Promise<{state:string}>{
  return {state:await packageChange(authFetch,browserOrigin(),owner,computer,key,op)}
}

import {members} from './session.ts'
export async function signedMembers(owner:string,tick:number,native:boolean,label:string):Promise<{owner:string,tick:number,rows:{id:string,email:string,active:boolean}[]}>{
  // Native holds one key. The sent mutation already verified its owner and handle.
  if(native)return {owner,tick,rows:owner&&label?[{id:owner,email:label,active:true}]:[]}
  const rows=await members(browserOrigin(),authFetch)
  if(!owner||!rows.some(row=>row.active&&row.id===owner))throw Error('Account changed')
  return {owner,tick,rows}
}

export async function saveOriginal(owner:string,computer:string,area:string,key:string):Promise<{state:string}>{
  try{
    const file=await downloadOriginal(authFetch,browserOrigin(),owner,computer,area,key)
    offerDownload(file.name,file.bytes)
    return {state:'offered'}
  }catch(error){return {state:error instanceof RangeError?'large':'failed'}}
}

export function readerContext(address:string,content:string,visit:number):{text:string,selected:boolean,shortened:boolean,visit:number}{
  return {...articleContext(address,content,selectedPassage()),visit}
}

import {localPages,archive} from './launcher.ts'
type LauncherPage={address:string,title:string}
type LauncherResult={query:string,note:string,hits:{address:string,title:string,kind:string,detail:string}[]}
export function pageMatches(query:string,open:LauncherPage[],recent:LauncherPage[],front:FrontFeed,edition:FrontFeed):LauncherResult{
 return {query,note:'',hits:query?localPages(query,open,recent,[...(edition.stories??[]),...(front.stories??[])]):[]}
}
export async function archiveMatches(query:string):Promise<LauncherResult>{
 return archive(query)
}

export async function showTranscript(feed:string,key:string,owner:string):Promise<{key:string,owner:string,seconds:number,rows:{ordinal:number,start:number,text:string}[]}>{
  return {key,owner,...await readTranscript(feed,key,authFetch)}
}

import {channelSession,videoShelf,videoInput} from './video.ts'
import {embedUrl,watchUrl} from '../AutoradioLab/shows-youtube-model.ts'
import {mountVideo} from './surface-host.ts'
export async function listVideos(owner:string,tab:string,query:string,list:string,cursor:string,tick:number){
 return {...await videoShelf(browserOrigin(),owner,tab,query,list,cursor,authFetch),tick}
}
export function videoChoice(words:string){
 return videoInput(words)
}
export function presentVideo(id:string,start:number,playing:boolean,sequence:number,visible:boolean){
 if (id || visible) disposeCut()
 const src=embedUrl(id,start,true)
 mountVideo(src??'',playing,sequence,visible)
 return watchUrl(id,start)??''
}

import {feedKey} from '../AutoradioLab/podcast-model.ts'
type PodcastChoice={feed:string,title:string,author:string}
export async function computerPodcasts(owner:string,computer:string,ticket:string):Promise<{ticket:string,rows:PodcastChoice[]}>{
 const view=await workspace(authFetch,browserOrigin())(owner,computer,'Podcasts','')
 return {ticket,rows:view.rows.map(item=>({feed:item.key,title:item.title,author:item.detail}))}
}
export function remainingPodcasts(available:PodcastChoice[],local:PodcastChoice[]):PodcastChoice[]{
 const known=new Set(local.map(show=>feedKey(show.feed)))
 const rows:PodcastChoice[]=[]
 for(const item of available){
   const key=feedKey(item.feed)
   if(known.has(key))continue
   known.add(key)
   rows.push(item)
 }
 return rows
}
import {latestEpisodes} from './shows.ts'
export async function followedEpisodes(following:{feed:string,title:string,author:string}[],active:boolean){
 return latestEpisodes(active?following:[])
}

import {accountHTTP as requestHTTP} from './account-http.ts'
import {savedRaw} from './edition-store.ts'
export async function readDiagrams(key:string,schema:string,bare:string,permalink:string,revision:number,version:string,projection:string,offline=false){
  return {key,rows:await storyPanels(schema,bare,permalink,revision,version,projection,offline)}
}

// Exact projects v1 paragraph fields only. Read the immutable public revision
// for open-ended Texture nodes and reject any different projection.
async function storyPanels(schema:string,bare:string,permalink:string,revision:number,version:string,projection:string,offline:boolean):Promise<Panel[]>{
  if(!publicationRoute.test(bare)||!Number.isSafeInteger(revision)||revision<1||permalink!==bare+'/v'+revision||!version||!projection)throw Error('Invalid revision')
  let view:any=offline?await savedRaw(permalink):getCachedStoryView(permalink,bare,version,revision,projection,schema)
  if(!view){
    const origin=browserOrigin().replace(/\/+$/,'')
    const url=(origin?origin:'')+'/api/platform/publications/resolve?route='+encodeURIComponent(permalink)
    const response=await requestHTTP(url,{credentials:'omit',redirect:'error',...withDeadline(15000)})
    if(response.status!==200)throw Error('Unavailable revision')
    view=await response.json()
  }
  if(view?.route?.bare!==bare||view.route.permalink!==permalink||view.version?.id!==version||view.version.revision!==revision||view.version.projection_hash!==projection||view.artifact?.body_doc?.schema!==schema)throw Error('Revision changed')
  const rows=documentPanels(schema,view.artifact.body_doc.doc?.content,true)
  const refs:ArticleReference[]=Array.isArray(view.references)?view.references:[]
  for(const row of rows)for(const run of row.runs){
    if(!run.source)continue
    const ref=refs.find(r=>r?.id===run.source)
    const source=ref&&presentSources([ref],bare)[0]
    if(!source)continue
    run.title=source.title
    run.url=source.url
    run.excerpt=source.excerpt
    if(source.numbers){
      run.text=source.numbers
      run.sup=superLabel(source.numbers)
    }
  }
  return rows
}

export function projection(models:string[],values:{key:string,value:number}[]):{rows:{model:string,params:{key:string,name:string,text:string,unit:string,down:number,up:number,atMin:boolean,atMax:boolean,moved:boolean,assumption:boolean,sourced:boolean,entity:string}[],outs:{name:string,text:string,unit:string,ok:boolean,error:string}[]}[]}{
  return {rows:models.map(model=>({model,...evaluatePanel(model,values)}))}
}

const channelAction=channelSession(authFetch)
export function changeChannel(owner:string,op:string,text:string,tick:number){
 return channelAction(browserOrigin(),owner,op,text,tick)
}

export function readerArt(revision:string,url:string|null,alt:string|null,credit:unknown,plates:unknown){
  const hero=storyImage(url,alt,credit)
  const seen=new Set([hero?.url])
  const pictures=storyPictures(plates).filter(item=>{
    if(seen.has(item.url))return false
    seen.add(item.url)
    return true
  })
  return {revision,url:hero?.url??'',alt:hero?.alt??'',credit:hero?.credit??'',pictures}
}

import {takeDesktop,storeDesktop} from './surface-host.ts'
import {packDesktop,unpackDesktop,emptyDesktop,type Visit,type Desktop} from './desktop.ts'
export async function reopenDesktop(owner:string):Promise<Desktop>{
  const saved=unpackDesktop(takeDesktop(),owner)
  if(!saved.visits.length)return saved
  try{
    const read=workspace(authFetch,browserOrigin())
    // Resolve document titles from the scoped index, never the saved layout.
    const docs=saved.visits.some(v=>v.slot>0)
    const list=await read(owner,saved.computer,docs?'Textures':'scope','')
    for(const v of saved.visits)if(v.slot)v.label=list.rows.find(r=>r.key===v.trail[0])?.title||'Texture'
    return saved
  }catch{return emptyDesktop()}
}
export function rememberDesktop(owner:string,computer:string,visits:Visit[],order:string[],minimized:string[],desk:boolean,maximized:string[]):boolean{
  storeDesktop(packDesktop(owner,computer,visits,order,minimized,desk,maximized))
  return true
}

import {composeLandingEdition as composeEdition,landingInfo as getLandingInfo,type LandingEditionResult,type LandingMeta} from './landing.ts'
export function landingInfo():LandingMeta{return getLandingInfo()}
export async function composeLandingEdition(query:string,tick:number):Promise<LandingEditionResult>{
  return composeEdition(query,tick,{origin:browserOrigin()})
}
