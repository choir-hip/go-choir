// Shared full-article speech extraction, sentence-streaming chunking, and
// LRU-backed article resolution for Autoradio 3 (Web, iOS, Android).
import { storyParagraphs } from '../AutoradioLab/story-text.ts';
import { browserOrigin } from './account-host.ts';
import { publicationRoute } from './publication-route.ts';
import { peekCachedStory, prefetchStory, resolveStoryCached, type ResolvedStoryData } from './story-cache.ts';

type SpeechRenderBlock = { kind?: string; text?: string };

const ABBREV =
  /(?:^|[\s"“(])(?:Mr|Mrs|Ms|Dr|St|Jr|Sr|Prof|Rev|Gen|Gov|Sen|Rep|Capt|Lt|Col|Sgt|Adm|Mt|Ft|No|Nos|vs|etc|Inc|Ltd|Co|Corp|Bros|Jan|Feb|Mar|Apr|Jun|Jul|Aug|Sep|Sept|Oct|Nov|Dec|[A-Z]|(?:[A-Za-z]\.)+[A-Za-z])\.$/;

// Same publisher sentence splitter as AutoradioLab/mesm-tts.ts (kept local here
// so native iOS/Android staging does not pull in WebAudio/WASM mesm-tts.ts).
export function splitSentences(text: string): string[] {
  const out: string[] = [];
  for (const p of text.replace(/\s+/g, ' ').trim().split(/(?<=[.!?…]["”’')\]]*)\s+(?=[A-Z"“(\d])/)) {
    if (out.length && ABBREV.test(out[out.length - 1])) out[out.length - 1] += ' ' + p;
    else out.push(p);
  }
  return out.map((s) => s.trim()).filter(Boolean);
}

const FIRST_CHUNK_MAX_SENTENCES = 2;
const FIRST_CHUNK_MAX_CHARS = 180;
const NEXT_CHUNK_MAX_SENTENCES = 3;
const NEXT_CHUNK_MAX_CHARS = 320;
const TERMINAL_PUNCT = /[.!?…]["”’')\]]*$/;

function normalizeTitleKey(value: string): string {
  return value
    .toLowerCase()
    .replace(/[^\p{L}\p{N}]+/gu, ' ')
    .trim();
}

function fallbackSpeech(title: string, dek: string): string {
  return [title.trim(), dek.trim()].filter(Boolean).join('. ');
}

function extractBodyParagraphs(
  title: string,
  content: string,
  renderBlocks?: SpeechRenderBlock[] | null,
): string[] {
  const titleKey = normalizeTitleKey(title);
  const stripLeadingTitle = (paras: string[]): string[] => {
    if (paras.length > 0 && titleKey && normalizeTitleKey(paras[0]) === titleKey) {
      return paras.slice(1);
    }
    return paras;
  };

  const hasContent = (content || '').trim() !== '';
  let paragraphs = stripLeadingTitle(storyParagraphs(content || ''));
  if (!hasContent && Array.isArray(renderBlocks) && renderBlocks.length > 0) {
    const joined = renderBlocks
      .filter((b) => {
        const kind = (b?.kind ?? '').toLowerCase();
        return kind !== 'rule' && kind !== 'horizontal_rule' && kind !== 'hr';
      })
      .map((b) => (b?.text ?? '').trim())
      .filter(Boolean)
      .join('\n\n');
    paragraphs = stripLeadingTitle(storyParagraphs(joined));
  }
  return paragraphs;
}

export function articleSpeechText(
  title: string,
  content: string,
  renderBlocks?: SpeechRenderBlock[] | null,
  dek = '',
): string {
  const cleanTitle = title.trim();
  const paragraphs = extractBodyParagraphs(cleanTitle, content, renderBlocks);
  if (paragraphs.length === 0) {
    return fallbackSpeech(cleanTitle, dek);
  }
  return [cleanTitle, ...paragraphs].filter(Boolean).join('\n\n');
}

function joinChunkSentences(acc: string, next: string): string {
  if (!acc) return next;
  return TERMINAL_PUNCT.test(acc) ? `${acc} ${next}` : `${acc}. ${next}`;
}

export function chunkSpeechSentences(text: string): string[] {
  const trimmed = (text ?? '').trim();
  if (!trimmed) return [];
  // Split on paragraph breaks first so headlines/subheadings without trailing
  // punctuation become their own sentence boundary instead of fusing into body prose.
  const sentences: string[] = [];
  for (const para of trimmed.split(/\n\s*\n+/)) {
    const clean = para.trim();
    if (!clean) continue;
    for (const s of splitSentences(clean)) {
      if (s) sentences.push(s);
    }
  }
  if (sentences.length <= 1) return sentences;

  const chunks: string[] = [];
  let current = '';
  let count = 0;

  for (const sentence of sentences) {
    const isFirstChunk = chunks.length === 0;
    const maxSentences = isFirstChunk ? FIRST_CHUNK_MAX_SENTENCES : NEXT_CHUNK_MAX_SENTENCES;
    const maxChars = isFirstChunk ? FIRST_CHUNK_MAX_CHARS : NEXT_CHUNK_MAX_CHARS;

    if (count === 0) {
      current = sentence;
      count = 1;
      continue;
    }

    const candidate = joinChunkSentences(current, sentence);
    if (count < maxSentences && candidate.length <= maxChars) {
      current = candidate;
      count += 1;
    } else {
      chunks.push(current);
      current = sentence;
      count = 1;
    }
  }
  if (current) chunks.push(current);
  return chunks;
}

export function estimateSpeechSeconds(text: string): number {
  const words = (text ?? '').trim().split(/\s+/).filter(Boolean).length;
  return words > 0 ? Math.max(1, words / 2.5) : 0;
}

function targetRouteFor(route: string, articleRevision: number): string {
  const bare = (route ?? '').trim();
  if (!bare || !publicationRoute.test(bare)) return '';
  return Number.isSafeInteger(articleRevision) && articleRevision > 0
    ? `${bare}/v${articleRevision}`
    : bare;
}

export function speechFromResolved(
  resolved: {publication:{title:string};artifact:{content:string;render_model:SpeechRenderBlock[]}},
  title: string,
  dek: string,
): { text: string; fromArticle: boolean } {
  const cleanTitle = (resolved.publication?.title || title || '').trim();
  const paragraphs = extractBodyParagraphs(
    cleanTitle,
    resolved.artifact?.content ?? '',
    resolved.artifact?.render_model,
  );
  if (paragraphs.length === 0) {
    return { text: fallbackSpeech(cleanTitle, dek), fromArticle: false };
  }
  return {
    text: [cleanTitle, ...paragraphs].filter(Boolean).join('\n\n'),
    fromArticle: true,
  };
}

export function cachedSpokenText(
  route: string,
  articleRevision: number,
  title: string,
  dek: string,
): string {
  const target = targetRouteFor(route, articleRevision);
  if (target) {
    const cached = peekCachedStory(target);
    if (cached) {
      const result = speechFromResolved(cached, title, dek);
      if (result.text) return result.text;
    }
  }
  return fallbackSpeech(title, dek);
}

function raceAbort<T>(promise: Promise<T>, signal?: AbortSignal): Promise<T> {
  if (!signal) return promise;
  if (signal.aborted) return Promise.reject(new Error('Aborted'));
  return new Promise<T>((resolve, reject) => {
    const onAbort = () => reject(new Error('Aborted'));
    signal.addEventListener('abort', onAbort, { once: true });
    promise.then(
      (value) => {
        signal.removeEventListener('abort', onAbort);
        resolve(value);
      },
      (err) => {
        signal.removeEventListener('abort', onAbort);
        reject(err);
      },
    );
  });
}

export async function resolveSpokenArticle(
  route: string,
  articleRevision: number,
  title: string,
  dek: string,
  origin?: string,
  fetchImpl?: typeof fetch,
  signal?: AbortSignal,
): Promise<{ text: string; fromArticle: boolean }> {
  if (signal?.aborted) {
    return { text: fallbackSpeech(title, dek), fromArticle: false };
  }
  const target = targetRouteFor(route, articleRevision);
  if (!target) {
    return { text: fallbackSpeech(title, dek), fromArticle: false };
  }
  const cached = peekCachedStory(target);
  if (cached) {
    return speechFromResolved(cached, title, dek);
  }
  try {
    const resolvedOrigin = origin !== undefined ? origin : browserOrigin();
    // Race caller signal locally without aborting any shared coalesced inFlight fetch in story-cache.ts.
    const resolved = await raceAbort(
      resolveStoryCached(
        resolvedOrigin,
        target,
        0,
        fetchImpl ? { fetcher: fetchImpl } : {},
      ),
      signal,
    );
    return speechFromResolved(resolved, title, dek);
  } catch {
    return { text: fallbackSpeech(title, dek), fromArticle: false };
  }
}

let spokenPrefetchGen = 0;

export async function prefetchSpokenRoutes(
  routes: string[],
  origin?: string,
  fetchImpl?: typeof fetch,
): Promise<number> {
  const resolvedOrigin = origin !== undefined ? origin : browserOrigin();
  const opts = fetchImpl ? { fetcher: fetchImpl } : {};
  let added = 0;
  for (const route of routes.slice(0, 2)) {
    if (!route) continue;
    if (await prefetchStory(resolvedOrigin, route, opts)) added += 1;
  }
  if (added > 0) spokenPrefetchGen += 1;
  return spokenPrefetchGen;
}
