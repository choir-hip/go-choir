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
test('missing or unsafe records and refused windows never hand out an episode',async()=>{
  let calls=0;
  const source=createCutSource(async()=>{calls++;return {refused:'range refused'}});
  for(const r of ['', '{}', JSON.stringify({...JSON.parse(record('a')), fingerprint:undefined}), record('a').replace('https:', 'http:'),record('a')])
    expect((await source.read(r,'a')).url).toBe('');
  expect(calls).toBe(1);
});
