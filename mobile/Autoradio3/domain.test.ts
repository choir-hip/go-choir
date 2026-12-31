import { expect, test } from 'bun:test';
import { paperChoices, publicationSteps, revisionLink, prepareQueue, presentBlocks, presentSources, readDiagrams } from './app.ts';
import { previousRevision } from './publication-route.ts';
import { resetStoryCacheForTest, setPublicClipsCache } from './story-cache.ts';

const front = (revision: number, route: string, title = 'Front title') => ({
  stories: [{ title, dek: 'Front dek', latest_revision: revision, route: { bare: route, permalink: `${route}/v${revision}` } }],
});
// A structurally valid pair of packed templates. No audio is fetched.
const template = Buffer.from([1, 8, 0, 120, ...new Uint8Array(960)]).toString('base64');
const fingerprint = {version:1, head:template, tail:template, head_at:10, tail_at:28,
  start:10, end:40, bitrate_kbps:128, seekable_by_bitrate:true};
const queueWith = (frontFeed: Parameters<typeof prepareQueue>[0], clipFeed: Parameters<typeof setPublicClipsCache>[0]) =>
  prepareQueue(frontFeed, setPublicClipsCache(clipFeed));
const matchedClips = (frontFeed: Parameters<typeof prepareQueue>[0], clipFeed: Parameters<typeof setPublicClipsCache>[0]) =>
  queueWith(frontFeed, clipFeed).filter(track => track.record !== '');
const clips = (version: number, route: string, id = 'clip-1') => ({
  generated_at: '2026-12-27T20:09:00Z',
  clips: [{
    clip_id: id, fingerprint,
    story: { route, version, title: 'Clip title' },
    show: 'Show',
    episode_title: 'Episode',
    audio_url: 'https://media.example/audio.mp3',
    duration_seconds: 120,
    start: 10,
    end: 40,
    quote: 'A real public clip quote.',
  }],
});

test('clip source version stays separate from the front article revision', () => {
  const queue = matchedClips(front(4, '/pub/texture/caricom') as never, clips(3, '/pub/texture/caricom') as never);
  expect(queue).toHaveLength(1);
  expect(queue[0].clipVersion).toBe(3);
  expect(queue[0].articleRevision).toBe(4);
  expect(queue[0].title).toBe('Front title');
});

test('empty front/clip overlap produces no invented excerpt', () => {
  const route = '/pub/texture/front-only';
  const queue = queueWith(front(1, route), clips(1, '/pub/texture/clip-only'));
  expect(queue).toEqual([expect.objectContaining({route, record:'', id:'summary:' + route})]);
});

test('presentBlocks keeps the source block and span identity while cleaning display text', () => {
  const out = presentBlocks([
    { id: 'block-1', kind: 'heading', text: '# Canonical heading', start: 0, end: 18, span_id: 'obj:choir.retrieval_span:abc', text_hash: 'sha256:def' },
    { id: 'block-2', kind: 'paragraph', text: 'Body [1].', start: 19, end: 28, span_id: 'obj:choir.retrieval_span:abc', text_hash: 'sha256:ghi' },
  ]);
  expect(out[0]).toMatchObject({ id: 'block-1', spanId: 'obj:choir.retrieval_span:abc', textHash: 'sha256:def', start: 0, end: 18, kind: 'heading', text: 'Canonical heading', level: 1 });
  expect(out[1]).toMatchObject({ id: 'block-2', spanId: 'obj:choir.retrieval_span:abc', textHash: 'sha256:ghi', start: 19, end: 28, kind: 'paragraph', text: 'Body [1].' });
});

test('front order survives beyond the sample, with one entry per route and clip', () => {
  const routes = Array.from({ length: 12 }, (_, i) => '/pub/test/' + i);
  const stories = routes.flatMap(r => front(2, r).stories);
  const matches = routes.flatMap(r => clips(1, r, r).clips).reverse();
  const queue = matchedClips({stories: [stories[0], ...stories, ...front(1, '/alias').stories]},
    {generated_at: '', clips: [...matches, ...clips(1, '/alias', routes[0]).clips]});
  expect(queue.map(t => t.route)).toEqual(routes);
  expect(queue.slice(1).length).toBeGreaterThanOrEqual(7);
});

test('malformed cuts cannot take a route or fall through to full episodes', () => {
  const r = '/pub/test/valid';
  const good = clips(1, r, 'good').clips[0];
  const bad = [{start: -1}, {end: 10}, {end: NaN}, {start: Infinity}, {clip_id: ''}]
    .map(fields => ({...good, clip_id: 'bad', ...fields}));
  expect(queueWith(front(2, r), {generated_at: '', clips: bad}))
    .toEqual([expect.objectContaining({route:r, record:'', id:'summary:' + r})]);
  expect(matchedClips(front(2, r), {generated_at: '', clips: [...bad, good]}).map(t => t.id)).toEqual(['good']);
});

test('fall through to a distinct cut when a previous route used the first ID', () => {
  const stories = ['/a', '/b', '/b'].flatMap(r => front(1, r).stories);
  const cuts = [['/a','x'], ['/b','x'], ['/b','y'], ['/b','z']].flatMap(([r,id]) => clips(1,r,id).clips);
  expect(matchedClips({stories}, {clips: cuts, generated_at: ''}).map(t => t.id)).toEqual(['x','y']);
});

// An external reference must not spoof its host, inject a scheme, repeat
// a destination or carry credentials. Missing evidence is a valid article.
test('reader keeps distinct safe external citations in published order', () => {
  const ref = {target_kind:'external', kind:'cited', title:' Original ', url:'https://NEWS.example/a', host:'wrong.example'};
  expect(presentSources([ref, {...ref,url:'https://news.example/a'}, {...ref,url:'javascript:alert(1)'},
    {...ref,url:'https://name:pass@news.example/a'}, {...ref,target_kind:'story'}, {...ref,kind:'related',url:'https://other.example/'},
    {...ref,url:'https://next.example/b',title:''}])).toEqual([
      {url:'https://news.example/a',host:'news.example',title:'Original',numbers:'',excerpt:''},
      {url:'https://next.example/b',host:'next.example',title:'next.example',numbers:'',excerpt:''},
    ]);
  expect(presentSources([])).toEqual([]);
  expect(presentSources(null)).toEqual([]);
});

test('citation order preserves gaps and joins repeated pages without inventing numbers', () => {
  const ref = {kind:'cited', target_kind:'external', title:'Report', url:'https://news.example/story', citation_numbers:[7,4]};
  const rows = presentSources([
    {...ref,url:'https://other.example/',citation_numbers:null}, ref,
    {...ref,target_kind:'story',citation_numbers:[1]}, {...ref,url:'https://second.example/',citation_numbers:[2]},
    {...ref,url:'https://www.news.example/story/#part',citation_numbers:[4,5]},
  ]);
  expect(rows.map(r => [r.host,r.numbers])).toEqual([['second.example','2'],['news.example','4, 5, 7'],['other.example','']]);
});

test('published source context keeps real titles and uses a host-only excerpt once', () => {
  const source = {kind:'cited', target_kind:'external', url:'https://news.example/report', title:'news.example'};
  const excerpt = 'A test on 640 CPUs.   The measured gain was 175 ms.';
  const [first, second] = presentSources([{...source,excerpt}, {...source,url:source.url+'2',title:'Measurements',excerpt}]);
  expect(first.title).toBe('A test on 640 CPUs.');
  expect(first.excerpt).toBe('The measured gain was 175 ms.');
  expect(second.title).toBe('Measurements');
  expect(second.excerpt).toBe('A test on 640 CPUs. The measured gain was 175 ms.');
});

test('public revision links require an exact route and positive revision', () => {
  const bare = '/pub/texture/story-1';
  expect(revisionLink(bare, bare+'/v4', 4)).toBe('https://choir.news'+bare+'/v4');
  const unicode = '/pub/texture/東京-٢٠٢٦-été';
  expect(revisionLink(unicode, unicode+'/v4', 4)).toBe('https://choir.news'+unicode+'/v4');
  for (const route of [bare+'\n',bare+'\r',bare+'\\x','//elsewhere', '/pub/texture/..', '/pub/texture/a?b', '/pub/texture/%2e%2e', '/pub/texture/a/b']) {
    expect(revisionLink(route, route+'/v4', 4)).toBe('');
  }
  for (const rev of [0,-1,1.5,Infinity]) expect(revisionLink(bare,bare+'/v'+rev,rev)).toBe('');
  for (const path of [bare+'/v3',bare+'/v04',bare+'/v4#x','/pub/texture/other/v4']) expect(revisionLink(bare,path,4)).toBe('');
});

test('previous publication comes from the server, skipping missing revisions', () => {
  const bare = '/pub/texture/sports';
  const previous = (nav: {prev:number,revision:number}|null) => previousRevision(bare,bare+'/v4',4,nav);
  expect(previous({prev:2,revision:4})).toBe('https://choir.news'+bare+'/v2');
  for (const prev of [-1,0,2.5,4,5]) expect(previous({prev,revision:4})).toBe('');
  expect(previous(null)).toBe('');
  expect(previous({prev:2,revision:3})).toBe('');
  expect(previousRevision(bare,bare+'/v3',4,{prev:2,revision:4})).toBe('');
});

test('cited publications require matching canonical routes and retain shared numbering', () => {
  const route = '/pub/texture/東京';
  const story = {kind:'cited', target_kind:'story', route, url:'https://choir.news'+route, title:'Report', citation_numbers:[3]};
  const here = '/pub/texture/current';
  const rows = presentSources([
    {kind:'cited', target_kind:'external', url:'https://example.org/report', citation_numbers:[2]},
    story, {...story,url:encodeURI(story.url),citation_numbers:[1]},
    {...story, route:here,url:'https://choir.news'+here},
    ...['/pub/texture/../x','/pub/texture/a/v1','/pub/texture/a?b','/pub/texture/a#b'].map(route => ({...story,route,url:'https://choir.news'+route})),
    ...['https://other.example'+route,story.url+'/v2',story.url+'?a','https://choir.news/pub/texture/b'].map(url => ({...story,url})),
    {...story,route:null,citation_numbers:[9]}, {...story,kind:'related',citation_numbers:[8]},
  ],here);
  expect(rows.map(r => [r.numbers,r.url])).toEqual([['1, 3', encodeURI(story.url)],['2','https://example.org/report']]);
});

test('Paper joins queue roles once, using the actual queued rendition', () => {
  const rows = Array.from({length:100}, (_,i) => ({
    route:'/pub/texture/'+i, dek:i===5 || i===6 ? '' : 'dek', record:'',
  }));
  let reads=0;
  const queue=rows.slice(0,6).map((row,i)=>({
    get route(){ reads++; return row.route },
    record:i===2?'verified':'', dek:i===3?'':row.dek,
  }));
  const choices=paperChoices(rows,queue,1);
  expect(reads).toBe(queue.length);
  expect(choices).toHaveLength(rows.length);
  expect(choices.slice(0,8).map(c=>[c.play,c.next])).toEqual([
    ['',''],['','Selected'],['Play excerpt now','Up next'],
    ['Play headline now','Play next'],['Play summary now','Play next'],
    ['Play headline now','Play next'],['Play headline now','Play headline next'],
    ['Play summary now','Play summary next'],
  ]);
  expect(choices.map(c=>c.route)).toEqual(rows.map(r=>r.route));
});

test('the Contract entry exposes only the full queue operation for matching', async () => {
  expect(await import('./app.ts')).not.toHaveProperty('prepareClips');
  const route = '/pub/texture/missing-template';
  const feed = clips(1, route);
  const row = {...feed.clips[0], fingerprint:undefined};
  const queue = queueWith(front(2, route), {...feed, clips:[row]});
  expect(queue).toHaveLength(1);
  expect(queue[0]).toMatchObject({route, record:'', clipVersion:0});
});

test('only Web stages browser audio while both stages validate clips', async () => {
  const {mkdtempSync, readdirSync, readFileSync, rmSync} = await import('node:fs');
  const {tmpdir} = await import('node:os');
  const {join} = await import('node:path');
  const {execFileSync} = await import('node:child_process');
  const temp = mkdtempSync(join(tmpdir(), 'exact3-stage-'));
  try {
    const root = join(temp, 'app');
    execFileSync('bash', [join(import.meta.dir, 'stage-app.sh'), root]);
    expect(readFileSync(join(root,'app.ts'),'utf8')).not.toContain('document.querySelector')
    expect(readFileSync(join(root,'tray-host.ts'),'utf8')).not.toContain('document')
    const web=join(temp,'web')
    execFileSync('bash',[join(import.meta.dir,'stage-app.sh'),web,'web'])
    expect(readFileSync(join(web,'tray-host.ts'),'utf8')).toContain("hasAttribute('inert')")
    // Bun resolves .ts suffixes that the pinned native compiler rejects.
    for (const name of readdirSync(root).filter(file => file.endsWith('.ts'))) {
      expect(readFileSync(join(root, name), 'utf8')).not.toMatch(/['"]\.{1,2}\/[^'"\n]+\.ts['"]/);
    }
    // Native validation must not initialize the browser deck or its FFT tables.
    for (const file of ['cut.ts','briefing.ts','mesm-tts.ts','clip-locator.ts','clip-fingerprint.ts']) {
      expect(readdirSync(root)).not.toContain(file);
      expect(readdirSync(web)).toContain(file);
    }
    const browserDeck = await import(join(web, 'cut-host.ts'));
    const browserImplementation = await import(join(web, 'cut.ts'));
    expect(browserDeck.readCut).toBe(browserImplementation.readCut);
    expect(browserDeck.samples).toBe(browserImplementation.samples);
    const browserTier = await import(join(web, 'slow-host-host.ts'));
    expect(browserTier.isSlowHost).toBe((await import(join(web, 'slow-host.ts'))).isSlowHost);
    const staged = await import(join(root, 'app.ts'));
    expect(staged.grants).toBe('clock\ncrypto.random');
    const slow = await import(join(root, 'slow-host.ts'));
    expect(slow.isSlowHost()).toBe(false);
    expect(slow.fieldTier()).toBe(2);
    const withheld = await staged.verifiedCut('', 'story', 'Read this.', 'heart');
    expect(withheld).toMatchObject({key:'story',url:'',seconds:0});
    expect(withheld.reason).not.toBe('');
    expect((await staged.voicePreview('heart','sample')).url).toBe('');
    expect((await staged.verifiedCut('episode:javascript:bad','bad','','')).url).toBe('');
    expect((await staged.verifiedCut('episode:https://media.example/one.mp3','one','','')).url).toBe('https://media.example/one.mp3');
    for(const key of ['privacy','terms','support','contact']){
      expect(staged.publicPolicy(key)[0].kind).toBe('h1')
    }
    const contactText = staged.publicPolicy('contact').map((line:{runs:{text:string}[]})=>line.runs.map(r=>r.text).join('')).join('\n')
    expect(contactText).toContain('Choir Harmonic Intelligence Platform, Inc.')
    expect(contactText).toContain('Yusef Nathanson')
    expect(contactText).toContain('000@choir.news')
    expect(contactText).toContain('+1 617 710 3740')
    expect(staged.publicPolicy('home')).toEqual([])
    expect(staged.publicPolicy('constructor')).toEqual([])
    const stagedCache = await import(join(root, 'story-cache.ts'));
    const route = '/pub/texture/staging';
    const stagedGen = stagedCache.setPublicClipsCache(clips(1, route));
    expect(staged.prepareQueue(front(2, route), stagedGen))
      .toEqual(queueWith(front(2, route), clips(1, route)));
    stagedCache.resetStoryCacheForTest();
    resetStoryCacheForTest();
    expect(staged.narrators().length).toBeGreaterThan(1);
    expect(staged).not.toHaveProperty('prepareClips');
  } finally {
    rmSync(temp, {recursive:true, force:true});
  }
}, { timeout: 20000 });

test('a compositor stuck running at time zero returns to shared cleanup',async()=>{
  const {paintedVisit}=await import('./tray-web.ts')
  const transition={playState:'running',transitionProperty:'opacity',currentTime:0,effect:{getComputedTiming:()=>({endTime:200})}}
  let tick=0
  const sheet={isConnected:true,hasAttribute:(name:string)=>name==='inert',getAnimations:()=>[transition]}
  const host={document:{querySelector:()=>sheet},requestAnimationFrame:(fn:(n:number)=>void)=>{tick+=50;if(tick>1000)throw Error('wedged');fn(tick)},getComputedStyle:()=>({opacity:'1'})}
  const prior=Object.getOwnPropertyDescriptors(globalThis)
  try{
    Object.assign(globalThis,host)
    expect(await paintedVisit(7)).toBe(-1)
    expect(tick).toBeGreaterThanOrEqual(250)
  }finally{
    for(const key of Object.keys(host)){
      if(prior[key])Object.defineProperty(globalThis,key,prior[key])
      else Reflect.deleteProperty(globalThis,key)
    }
  }
})

test('story citations use only unambiguous public evidence, render bracketless non-wrapping superscripts, retain unresolved brackets and omit a repeated first heading',()=>{
  const refs=[{id:'a',kind:'cited',target_kind:'external',url:'https://source.example/story',title:'Report',excerpt:'Short',citation_numbers:[1]},
    {id:'b',kind:'cited',target_kind:'story',route:'/pub/texture/other',url:'https://choir.news/pub/texture/other',citation_numbers:[2]},
    {id:'c',kind:'cited',target_kind:'external',url:'https://third.example/note',title:'Third',excerpt:'Note',citation_numbers:[12]}]
  const block={id:'body',span_id:'span',text_hash:'hash',kind:'paragraph',text:'Before [1] and [2] [12], after [3].',start:0,end:4}
  const proof={source_entity_id:'a',snapshot_text:'Full evidence',access_policy:{visibility:'public',route:'public'}}
  const read=(r=refs,t=proof)=>presentBlocks([{...block,kind:'heading',text:'# Title'},block],'Title',r,[t],'/pub/texture/here')
  expect(read()).toHaveLength(1)
  const runs=read()[0].runs
  expect(runs.map(x=>x.text).join('')).toBe('Before\u20601 and\u20602\u2060\u202F\u206012\u2060, after [3].')
  expect(runs.filter(x=>x.url).map(x=>[x.text,x.sup,x.route])).toEqual([
    ['1','¹',''],
    ['2','²','/pub/texture/other'],
    ['12','¹²',''],
  ])
  expect(runs[1].excerpt).toBe('Full evidence')
  const long='First   paragraph. '+ 'more '.repeat(100)
  expect(read([{...refs[0],excerpt:long}],{...proof,snapshot_text:''})[0].runs[1].pigmentQuote).toBe('')
  const fallback={...proof,snapshot_text:'',ref:{quote:long}}
  expect(read(refs,fallback)[0].runs[1].pigmentQuote).toBe(long.trim())
  expect(read(refs,{...fallback,access_policy:{visibility:'private',route:'owner'}})[0].runs[1].pigmentQuote).toBe('')
  expect(read(refs,{...proof,access_policy:{visibility:'private',route:'owner'}})[0].runs[1].excerpt).not.toBe('Full evidence')
  expect(read([...refs,{...refs[0],url:'https://different.example/'}])[0].runs.some(x=>x.text==='1'&&x.url)).toBe(false)
  const edgeBlock={id:'edge',span_id:'s',text_hash:'h',kind:'paragraph',text:'[1] Start\n[2]   gap [12] [3] [1].',start:0,end:10}
  const edgeRuns=presentBlocks([edgeBlock],'Title',refs,[proof],'/pub/texture/here')[0].runs
  expect(edgeRuns.map(x=>x.text).join('')).toBe('1 Start\n2   gap\u206012 [3]\u20601\u2060.')
})

test('storyPanels preserves bracketless citation numbers and aligned superscripts for typed public stories',async ()=>{
  const origFetch=globalThis.fetch
  const bare='/pub/texture/typed'
  const permalink=`${bare}/v2`
  globalThis.fetch=(async ()=>new Response(JSON.stringify({
    route:{bare,permalink},
    version:{id:'ver-2',revision:2,projection_hash:'proj-2'},
    artifact:{body_doc:{schema:'choir.texture_doc.v4',doc:{content:[
      {type:'paragraph',content:[
        {type:'text',text:'Reported '},
        {type:'source_ref',attrs:{source_entity_id:'second'}},
        {type:'text',text:' '},
        {type:'source_ref',attrs:{source_entity_id:'first'}},
        {type:'text',text:'.'},
      ]},
    ]}}},
    references:[
      {id:'second',kind:'cited',target_kind:'external',url:'https://two.example/r',title:'Two',excerpt:'B',citation_numbers:[2,3]},
      {id:'first',kind:'cited',target_kind:'external',url:'https://one.example/r',title:'One',excerpt:'A',citation_numbers:[1]},
    ],
  }),{status:200,headers:{'content-type':'application/json'}})) as typeof fetch
  try{
    const {rows}=await readDiagrams("test",'choir.texture_doc.v4',bare,permalink,2,'ver-2','proj-2')
    expect(rows).toHaveLength(1)
    const cited=rows[0].runs.filter(r=>r.source)
    expect(cited.map(r=>[r.text,r.sup,r.url])).toEqual([
      ['2, 3','²,\u202F³','https://two.example/r'],
      ['1','¹','https://one.example/r'],
    ])
    expect(rows[0].runs.map(r=>r.text).join('')).toBe('Reported\u20602, 3\u2060\u202F\u20601\u2060.')
  }finally{
    globalThis.fetch=origFetch
  }
})
test('multiple quotations from one source stay attached to their paragraph anchors',()=>{
 const refs=[{id:'a',kind:'cited',target_kind:'external',url:'https://example.org/doc',title:'Example',citation_numbers:[1]}]
 const body=['first','last'].map(id=>({content:[{type:'source_ref',attrs:{id,source_entity_id:'a'}}]}))
 const proofs=body.map(({content})=>({source_entity_id:'a',anchor_id:content[0].attrs.id,access_policy:{route:'public',visibility:'public'},snapshot_text:content[0].attrs.id})).reverse()
 const blocks=body.map((_,i)=>({id:String(i),text:'Words [1]',kind:'paragraph',text_hash:'',start:0,end:9,span_id:''}))
 expect(presentBlocks(blocks,'Title',refs,proofs,'',body).map(b=>b.runs[1].excerpt)).toEqual(['first','last'])
})

test('split code and nested repeated citations follow source order, not display block indices',()=>{
 const refs=[{id:'a',kind:'cited',target_kind:'external',url:'https://example.org/doc',title:'Example',citation_numbers:[1]}]
 const anchor=(id:string)=>({type:'source_ref',attrs:{id,source_entity_id:'a'}})
 const proofs=['a1','a2','a3'].map(anchor_id=>({source_entity_id:'a',anchor_id,access_policy:{route:'public',visibility:'public'},snapshot_text:anchor_id})).reverse()
 const body=[{type:'code_block',content:[{type:'text',text:'x\n\ny'}]},
   {type:'blockquote',content:[{type:'bullet_list',content:[{type:'list_item',content:[{type:'paragraph',content:[anchor('a1'),{type:'text',text:' '},anchor('a2')]}]}]}]},
   {type:'paragraph',content:[anchor('a3')]}]
 const render=(words:string[])=>presentBlocks(words.map((text,i)=>({id:String(i),text,kind:'paragraph',text_hash:'',start:0,end:9,span_id:''})),'',refs,proofs,'',body).flatMap(b=>b.runs.filter(r=>r.url).map(r=>r.excerpt))
 expect(render(['x','y','First [1]','Second [1]'])).toEqual(['a1\n\na2','a3'])
 expect(render(['Literal [1]','First [1]','Second [1]'])).toEqual(['','',''])
})

test('a source field takes its color from the same host and quotation as Exact 2', async()=>{
 const {sourcePaint}=await import('./app.ts')
 const {fieldPaint}=await import('../AutoradioLab/rothko-field.ts')
 const palette={id:'rothko',paper:'#37070B',paper2:'#560D13',fieldMode:'color-field',fg:'#F7ECE0'}
 const expected=fieldPaint('source.example','Evidence',palette)
 const inks=palette.fg+';#C9B08F;#27B2AA;#E8C67D;#000000;#008800;#880000'
 const story=sourcePaint('/pub/texture/test','Evidence',350,200,palette.id,palette.paper2,inks,false,palette.paper)
 expect(story.at(-1)?.ink).toBe(fieldPaint('pub:/pub/texture/test','Evidence',palette).body)
 const coats=sourcePaint('https://www.source.example/page','Evidence',350,200,palette.id,palette.paper2,palette.fg+';#C9B08F;#27B2AA;#E8C67D;#000000;#008800;#880000',false,palette.paper)
 expect(coats.at(-1)?.ink).toBe(expected.body)
 expect(coats.at(-1)?.width).toBeGreaterThan(350)
})

import { personalFront } from './app.ts';
test('edition uses secondary sections, entities and synonyms without changing the front', () => {
  const rows=['One','Two','Three'].map((t,i)=>front(1,'/pub/texture/r'+i,t).stories[0])
  const feed={sections:[{id:'science',label:'Science'}],stories:[
    {...rows[0],sections:['science']},{...rows[1],entities:[{id:'n',label:'NASA'}]},rows[2]]}
  const mine=personalFront(feed,['Science','Space'])
  expect(mine.rows.map(r=>r.title)).toEqual(['One','Two'])
  expect(mine.state).toBe('ready')
  expect(personalFront(feed,['Science','Space','Two']).rows.map(r=>r.title)).toEqual(['Two','One'])
  expect(personalFront({...feed,edition_id:"desk"},["Science","Space","Two"]).rows.map(r=>r.title)).toEqual(["One","Two"])
  expect(personalFront(feed,[]).state).toBe('nopicks')
  expect(personalFront(feed,['Chess']).state).toBe('nomatch')
  expect(feed.stories.length).toBe(3)
})

import {paperStories} from './app.ts'
test('Paper aligns artwork with the story route, retains provenance and rejects invalid sources',()=>{
 const a=front(4,'/pub/texture/first').stories[0]
 const b=front(5,'/pub/texture/second').stories[0]
 const rows=paperStories({stories:[
  {...a,image_url:'javascript:bad'},
  {...b,image_url:'https://choir.news/picture',image_alt:'Canal',image_provenance:{creator:'Studio',license:'CC BY'}}
 ]})
 expect(rows[0].imageUrl).toBe('')
 expect(rows[1]).toMatchObject({imageUrl:'https://choir.news/picture',imageAlt:'Canal',imageCredit:'Photo: Studio · CC BY'})
})

import {readerArt} from './app.ts'
test('revision artwork excludes unsafe and repeated plates while keeping photo credit',()=>{
 const url='https://choir.news/harbour.png'
 const plate={image_url:url+'?2',caption:'Docks',creator:'Harbour',license:'CC BY'}
 const result=readerArt('/pub/texture/test/v4',url,'Canal',{ai_generated:true},[plate,{image_url:url},plate,{image_url:'javascript:wrong'}])
 expect(result.credit).toBe('AI illustration')
 expect(result.pictures.map(p=>[p.url,p.credit])).toEqual([[plate.image_url,'File photo: Harbour · CC BY']])
 expect(readerArt('v2',null,null,null,null).url).toBe('')
})

test('public version steps skip gaps, suppress duplicates and reject stale nav',()=>{
  const bare='/pub/texture/東京'
  const nav={revision:4,prev:2,next:7,latest:10}
  const steps=(data=nav)=>publicationSteps(bare,bare+'/v4',4,data).map(x=>x.route)
  expect(steps()).toEqual(['/pub/texture/東京/v2','/pub/texture/東京/v7','/pub/texture/東京/v10'])
  expect(steps({...nav,latest:7})).toEqual([bare+'/v2',bare+'/v7'])
  expect(steps({...nav,revision:7})).toEqual([])
  expect(steps({...nav,next:3,latest:4})).toEqual([bare+'/v2'])
  expect(steps({...nav,next:7.2,latest:Infinity,prev:5})).toEqual([])
  expect(publicationSteps(bare,bare+'/v2',4,nav)).toEqual([])
  expect(publicationSteps(bare,bare+'/v4',4,null)).toEqual([])
})

test('Paper keeps the first displayed row but cannot open a missing or inconsistent revision',()=>{
  const bare='/pub/texture/score'
  const good=front(2,bare).stories[0]
  for(const row of [
    {...good,latest_revision:0},
    {...good,latest_revision:1.5,route:{bare,permalink:bare+'/v1.5'}},
    ...['',bare+'/v1',bare+'/v02','/pub/texture/another/v2'].map(permalink=>({...good,route:{bare,permalink}}))
  ]){
    expect(queueWith({stories:[row]},clips(1,bare))[0].articleRevision).toBe(0)
    expect(queueWith({stories:[row]},clips(1,'/other'))[0].articleRevision).toBe(0)
    expect(paperStories({stories:[row,good]}).map(s=>[s.route,s.articleRevision])).toEqual([[bare,0]])
  }
  expect(paperStories({stories:[good]})[0]).toMatchObject({route:bare,articleRevision:2,clipVersion:0})
})

import { fieldLayers } from './app.ts'
import { withAlpha } from '../AutoradioLab/theme-color.ts'
test('withAlpha handles #rrggbb, #rgb, clamping, NaN, and 4-decimal rounding', () => {
  expect(withAlpha('#560D13', 1)).toBe('#560D13')
  expect(withAlpha('#560D13', 1.5)).toBe('#560D13')
  expect(withAlpha('#560D13', Number.NaN)).toBe('#560D13')
  expect(withAlpha('#560D13', 0.17199999999999993)).toBe('rgba(86, 13, 19, 0.172)')
  expect(withAlpha('#560D13', -0.2)).toBe('rgba(86, 13, 19, 0)')
  expect(withAlpha('#f0a', 0.5)).toBe('rgba(255, 0, 170, 0.5)')
  expect(withAlpha('#f0a', 0.99999)).toBe('#f0a')
  expect(withAlpha('', 0.5)).toBe('')
  expect(withAlpha('transparent', 0.5)).toBe('transparent')
})

test('fieldLayers pre-bakes rgba fill/bloomFill and omits brush strokes only on paper-row', () => {
  const inks = '#F7ECE0;#C9B08F;#27B2AA;#E8C67D;#000000;#008800;#880000'
  const stage = fieldLayers('radio-onair-stage', 360, 420, '#560D13', inks, false, '#37070B', '#6A121A')
  expect(stage).toHaveLength(9)
  expect(stage[0].pigment).not.toBe('')
  expect(stage[0].light).not.toBe('')
  expect(stage[0].dark).not.toBe('')
  expect(stage[0].alpha).toBeLessThan(1)
  expect(stage[0].fill).toMatch(/^rgba\(\d+, \d+, \d+, /)
  expect(stage[0].bloomFill).toMatch(/^rgba\(\d+, \d+, \d+, /)
  expect(stage.at(-1)?.alpha).toBe(1)
  expect(stage.at(-1)?.fill).toBe('#560D13')
  expect(stage.at(-1)?.bloomFill).toBe('#6A121A')

  const lead = fieldLayers('front-page', 360, 260, '#560D13', inks, false, '#37070B')
  expect(lead).toHaveLength(9)
  expect(lead[0].pigment).not.toBe('')
  expect(lead[0].bloomFill).toBe('')

  const row = fieldLayers('paper-row', 360, 188, '#560D13', inks, false, '#37070B')
  expect(row).toHaveLength(9)
  expect(row[0].pigment).toBe('')
  expect(row[0].light).toBe('')
  expect(row[0].dark).toBe('')
  expect(row[0].fill).toMatch(/^rgba\(\d+, \d+, \d+, /)
  expect(row.at(-1)?.fill).toBe('#560D13')
})
