// Non-musical speech-shaped noise. Shift only the served file by 7.3 seconds.
import { synth, wav, fpRecord } from '../AutoradioLab/clip-test-support.ts';
import { execFileSync } from 'node:child_process';
const original = synth(65, 124);
const lead = synth(7.3, 854);
const shifted = new Int16Array(original.length + lead.length);
shifted.set(lead);
shifted.set(original, lead.length);
const f = fpRecord(original, 15, 45);
const mp3 = execFileSync('ffmpeg', ['-loglevel','error','-i','pipe:0','-ar','44100','-b:a','128k','-threads','1','-f','mp3','pipe:1'],
  {input: wav(shifted), maxBuffer: 2 << 20});
console.log(JSON.stringify({ mp3: mp3.toString('base64'), fingerprint: {
  version: 1, head: Buffer.from(f.head).toString('base64'), tail: Buffer.from(f.tail).toString('base64'),
  head_at: f.headAt, tail_at: f.tailAt, start: 15, end: 45, file_seconds: 65,
  file_bytes: 1040000, bitrate_kbps: 128, seekable_by_bitrate: true, first_frame_offset: 0,
}}));
