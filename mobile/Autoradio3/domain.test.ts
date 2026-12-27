import { expect, test } from 'bun:test';
import { prepareQueue, presentBlocks } from './app.ts';

const front = (revision: number, route: string, title = 'Front title') => ({
  stories: [{ title, dek: 'Front dek', latest_revision: revision, route: { bare: route, permalink: `${route}/v${revision}` } }],
});
const clips = (version: number, route: string, id = 'clip-1') => ({
  generated_at: '2026-12-27T20:09:00Z',
  clips: [{
    clip_id: id,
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
  const queue = prepareQueue(front(4, '/pub/texture/caricom') as never, clips(3, '/pub/texture/caricom') as never);
  expect(queue).toHaveLength(1);
  expect(queue[0].clipVersion).toBe(3);
  expect(queue[0].articleRevision).toBe(4);
  expect(queue[0].title).toBe('Front title');
});

test('empty front/clip overlap produces no queue and no invented track', () => {
  const queue = prepareQueue(front(1, '/pub/texture/front-only') as never, clips(1, '/pub/texture/clip-only') as never);
  expect(queue).toEqual([]);
});

test('presentBlocks keeps the source block and span identity while cleaning display text', () => {
  const out = presentBlocks([
    { id: 'block-1', kind: 'heading', text: '# Canonical heading', start: 0, end: 18, span_id: 'obj:choir.retrieval_span:abc', text_hash: 'sha256:def' },
    { id: 'block-2', kind: 'paragraph', text: 'Body [1].', start: 19, end: 28, span_id: 'obj:choir.retrieval_span:abc', text_hash: 'sha256:ghi' },
  ]);
  expect(out[0]).toMatchObject({ id: 'block-1', spanId: 'obj:choir.retrieval_span:abc', textHash: 'sha256:def', start: 0, end: 18, kind: 'heading', text: 'Canonical heading', level: 1 });
  expect(out[1]).toMatchObject({ id: 'block-2', spanId: 'obj:choir.retrieval_span:abc', textHash: 'sha256:ghi', start: 19, end: 28, kind: 'paragraph', text: 'Body [1].' });
});
