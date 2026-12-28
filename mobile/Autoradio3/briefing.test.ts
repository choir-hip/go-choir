import { test, expect } from 'bun:test';
import { prepareQueue } from './app.ts';
import { renderBriefing } from './briefing.ts';

test('a clip-free front still has seven distinct stories after the first', () => {
  const stories = Array.from({length:8}, (_,i) => ({
    title:'Headline ' + i, dek:'Summary ' + i, latest_revision:1,
    route:{bare:'/pub/item-' + i, permalink:'/pub/item-' + i + '/v1'},
  }));
  const rows = prepareQueue({stories:[...stories, stories[0]]}, {clips:[],generated_at:''});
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
  const [item]=prepareQueue({stories:[row]}, {generated_at:'',clips:[clip]});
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
