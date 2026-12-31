import { test, expect } from 'bun:test';
import { prepareQueue } from './app.ts';
import { renderBriefing } from './briefing.ts';
import { setPublicClipsCache } from './story-cache.ts';

test('a clip-free front still has seven distinct stories after the first', () => {
  const stories = Array.from({length:8}, (_,i) => ({
    title:'Headline ' + i, dek:'Summary ' + i, latest_revision:1,
    route:{bare:'/pub/item-' + i, permalink:'/pub/item-' + i + '/v1'},
  }));
  const rows = prepareQueue({stories:[...stories, stories[0]]}, setPublicClipsCache({clips:[],generated_at:''}));
  expect(rows.map(r=>r.route)).toEqual(stories.map(s=>s.route.bare));
  expect(rows.every(r=>r.clipVersion === 0 && r.record === '')).toBeTrue();
});
test('produce 24 kHz mono WAV and stop before a cancelled second sentence', async () => {
  const signal = new AbortController();
  const load = async () => ({synth:async()=>new Float32Array(24000).fill(0.2)});
  const bytes = await renderBriefing('An update.', signal.signal, load);
  const data = new DataView(bytes.buffer);
  expect(data.getUint32(24,true)).toBe(24000);
  expect(data.getUint16(22,true)).toBe(1);
  expect(data.getUint32(40,true)).toBe(bytes.length-44);
  let calls=0;
  await expect(renderBriefing('First sentence. Next sentence.',signal.signal,async()=>({synth:async()=>{
    calls++; signal.abort(); return new Float32Array(24000).fill(0.2);
  }}))).rejects.toThrow();
  expect(calls).toBe(1);
});

test('an unlocatable story still has a summary instead of an unusable Play control',()=>{
  const route = '/pub/sample';
  const row = {title:'Local update', dek:'The bridge reopened.', latest_revision:1, route:{bare:route,permalink:route+'/v1'}};
  const clip={clip_id:'bad',story:{route,version:1,title:row.title},show:'Program',episode_title:'Tuesday',audio_url:'https://media.example/audio.mp3',duration_seconds:120,start:10,end:40,quote:'A quote.'};
  const [item]=prepareQueue({stories:[row]}, setPublicClipsCache({generated_at:'',clips:[clip]}));
  expect(item.record).toBe('');
  expect(item.episodeTitle).toBe('Story summary');
});

test('the shared catalogue selects each narrator and rejects foreign IDs', async () => {
  const { VOICES } = await import('../AutoradioLab/voice-catalog.ts');
  const seen: string[] = [];
  for (const id of [...VOICES.map(v => v.id), 'obsolete']) {
    await renderBriefing('Listen.', new AbortController().signal, async voice => {
      seen.push(voice.id);
      return { synth: async () => new Float32Array(2400).fill(0.2) };
    }, id);
  }
  expect(seen).toEqual([...VOICES.map(v => v.id), 'heart']);
});

test('reuse only the ready narrator and release on change or disposal', async () => {
  const { createBriefingRenderer } = await import('./briefing.ts');
  const events: string[] = [];
  const renderer = createBriefingRenderer(async voice => {
    events.push('load '+voice.id);
    return { synth:async()=>new Float32Array(2400).fill(.2), release:()=>events.push('release '+voice.id) };
  });
  for(const id of ['hadley','hadley','maeve']) await renderer.render('Story.',new AbortController().signal,id);
  renderer.dispose();
  expect(events).toEqual(['load hadley','release hadley','load maeve','release maeve']);
});

test('a superseded load cannot replace the ready voice and a broken engine can retry', async () => {
  const { createBriefingRenderer } = await import('./briefing.ts');
  let finish!:()=>void;
  const delayed=new Promise<void>(r=>finish=r);
  const released:string[]=[];
  let calls=0;
  const renderer=createBriefingRenderer(async voice=>{
    if(voice.id==='hadley') await delayed;
    return {synth:async()=>{if(++calls===2)throw Error('broken');return new Float32Array(2400).fill(.2)},release:()=>released.push(voice.id)};
  });
  const say=(id:string)=>renderer.render('Story.',new AbortController().signal,id);
  const old=say('hadley');
  await say('maeve');
  finish();
  await expect(old).rejects.toThrow();
  await expect(say('maeve')).rejects.toThrow('broken');
  await say('maeve');
  renderer.dispose();
  expect(released).toEqual(['hadley','maeve','maeve']);
});

test('a sample finishes and releases its engine while programme weights are pending',async()=>{
 const {createNarrationSources}=await import('./briefing.ts')
 let finish!:()=>void
 const wait=new Promise<void>(r=>finish=r)
 const released:string[]=[]
 const {programme,sample}=createNarrationSources(async voice=>{
   if(voice.id==='heart')await wait
   return {synth:async()=>new Float32Array(2400).fill(.2),release:()=>released.push(voice.id)}
 })
 const story=programme.render('Story.',new AbortController().signal,'heart')
 expect((await sample('Example.',new AbortController().signal,'hadley')).length).toBeGreaterThan(44)
 expect(released).toEqual(['hadley'])
 finish()
 expect((await story).length).toBeGreaterThan(44)
 programme.dispose()
 expect(released).toEqual(['hadley','heart'])
})
