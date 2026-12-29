import {test, expect} from 'bun:test';
import {createCutSource} from './cut.ts';
import {fpRecord, synth} from '../AutoradioLab/clip-test-support.ts';

const fp = fpRecord(synth(60, 17), 10, 40);
const record = (id: string) => JSON.stringify({ clip_id:id, audio_url:'https://media.example/audio.mp3',
  start: 2, end: 32, fingerprint: { version: 1, head: Buffer.from(fp.head).toString('base64'),
    tail: Buffer.from(fp.tail).toString('base64'), head_at: fp.headAt, tail_at: fp.tailAt,
    start: 10, end: 40, file_seconds: 60, file_bytes: 960000, bitrate_kbps:128, seekable_by_bitrate:true } });
const cut = {located:{bytes:new Uint8Array([1]), mime:'audio/mpeg', seconds:30, fileExtension:'mp3', offsetSeconds:7, clipEndInEpisode:47}};
test('supersession aborts work and discards late matches, disposal revokes the active URL',async()=>{
  let complete!: (result:typeof cut)=>void;
  const wait=new Promise<typeof cut>(r=>complete=r);
  const signals:AbortSignal[]=[];
  const source=createCutSource(async (_,signal)=>{signals.push(signal);return signals.length===1?wait:cut});
  const a=source.read(record('a'),'a');
  const b=await source.read(record('b'),'b');
  expect(signals[0].aborted).toBe(true);
  expect(b.url.startsWith('blob:')).toBe(true);
  complete(cut);
  expect((await a).url).toBe('');
  expect((await fetch(b.url)).ok).toBe(true);
  const replacement = await source.read(record('c'),'c');
  await expect(fetch(b.url)).rejects.toThrow();
  expect((await fetch(replacement.url)).ok).toBe(true);
  source.dispose();
  await expect(fetch(replacement.url)).rejects.toThrow();
  await expect(fetch(b.url)).rejects.toThrow();
});
test('pending narration supersession aborts, late bytes are dropped and retry starts fresh',async()=>{
  const signals:AbortSignal[]=[];
  const waiting:Array<{resolve:(bytes:Uint8Array)=>void;reject:(error:Error)=>void}>=[];
  const source=createCutSource(
    async()=>({refused:'not a clip'}),
    (_,signal)=>new Promise<Uint8Array>((resolve,reject)=>{
      signals.push(signal);
      waiting.push({resolve,reject});
    }),
  );
  const wav=(seconds:number)=>new Uint8Array(44+48000*seconds);
  const first=source.read('', 'summary|a', 'First story.');
  const second=source.read('', 'summary|b', 'Second story.');
  expect(signals).toHaveLength(2);
  expect(signals[0].aborted).toBe(true);
  waiting[0].resolve(wav(1));
  const late=await first;
  expect(late.key).toBe('summary|a');
  expect(late.url).toBe('');
  expect(late.reason).toBe('Selection changed.');
  waiting[1].resolve(wav(1));
  const current=await second;
  expect(current.key).toBe('summary|b');
  expect(current.url.startsWith('blob:')).toBe(true);
  expect((await fetch(current.url)).ok).toBe(true);
  const failed=source.read('', 'summary|c', 'Third story.');
  waiting[2].reject(new Error('voice unavailable'));
  await expect(fetch(current.url)).rejects.toThrow();
  const refused=await failed;
  expect(refused.key).toBe('summary|c');
  expect(refused.url).toBe('');
  expect(refused.reason).toBe('Could not read this summary.');
  const retried=source.read('', 'summary|c', 'Third story.');
  waiting[3].resolve(wav(2));
  const recovered=await retried;
  expect(recovered.key).toBe('summary|c');
  expect(recovered.url.startsWith('blob:')).toBe(true);
  expect((await fetch(recovered.url)).ok).toBe(true);
  const replacement=source.read('', 'summary|d', 'Fourth story.');
  waiting[4].resolve(wav(1));
  const next=await replacement;
  expect(next.url.startsWith('blob:')).toBe(true);
  await expect(fetch(recovered.url)).rejects.toThrow();
  await expect(fetch(current.url)).rejects.toThrow();
  source.dispose();
  await expect(fetch(next.url)).rejects.toThrow();
});
test('missing or unsafe records and refused windows never hand out an episode',async()=>{
  let calls=0;
  const source=createCutSource(async()=>{calls++;return {refused:'range refused'}});
  for(const r of ['', '{}', JSON.stringify({...JSON.parse(record('a')), fingerprint:undefined}), record('a').replace('https:', 'http:'),record('a')])
    expect((await source.read(r,'a')).url).toBe('');
  expect(calls).toBe(1);
});

test('a superseded sample cannot play or revoke the programme cut', async()=>{
 const synth=async()=>new Uint8Array(48044)
 const programme=createCutSource(async()=>{throw Error()},synth)
 const sample=createCutSource(async()=>{throw Error()},synth)
 const selected=await programme.read('','story','Story')
 const first=sample.read('','one','First')
 const second=await sample.read('','two','Second')
 expect((await first).url).toBe('')
 expect(second.url).toStartWith('blob:')
 sample.dispose()
 await expect(fetch(second.url)).rejects.toThrow()
 expect((await fetch(selected.url)).ok).toBe(true)
 programme.dispose()
})
