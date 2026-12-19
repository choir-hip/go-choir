// Shows, the YouTube half: the list of recently opened videos (`app:/data/shows-youtube-recents.json`), the answers the video page and the YouTube tab read, and the paste field's answer.
// Shared Exact code. Slice 1a asks YouTube for nothing and holds no Google credential: a link the person pastes or opens is parsed here (shows-youtube-model.ts) and shown in YouTube's own
// player; what is kept is the video id and its start second, nothing YouTube sent. Connecting a Google account (subscriptions, playlists) is a later, separate step.
//
// Ways this can fail, and what each does:
//  1. The file missing or damaged: an empty list, never a crash; a stranger's field is dropped; a repeat is one row; 50 at most.
//  2. A write that began before a sign-out: refused, and a file that lands after it is removed again (api.ts writeCurrent). The list in memory is the account's: another generation reads the file again.
//  3. Opening the video that is already first, at the same start, writes nothing.
//  4. A bad address or a bad pasted link: a plain sentence, nothing recorded, nothing opened.
import type { Storage } from './app.contract.d.ts';
import { accountGeneration, writeCurrent } from './api.ts';
import {
  isShowsHome, noteRecent, decodeRecents, embedUrl, parseYouTubeAddress, parseYouTubeUrl, startLabel, watchUrl, youtubeAddress, type Recent,
} from './shows-youtube-model.ts';

export const RECENTS_FILE = 'app:/data/shows-youtube-recents.json';

const enc = new TextEncoder(), dec = new TextDecoder();

let recents: Recent[] | null = null;
let recentsGen = -1;                       // the account generation the list in memory was read under
let loading: Promise<Recent[]> | null = null;
let epoch = 0;                             // raised by a wipe: a read that began before it is the old account's and is dropped

export function forget(): void { epoch++; recents = null; recentsGen = -1; loading = null; }

/** Sign-out: the list in memory and the file. Called by the sign-out wipe (account.ts). */
export async function wipe(storage: Storage | undefined): Promise<void> {
  forget();
  if (!storage) return;
  try { await storage.fs.rm(RECENTS_FILE); } catch { /* none */ }
}

function load(storage: Storage | undefined): Promise<Recent[]> {
  const g = accountGeneration();
  if (recents && recentsGen === g) return Promise.resolve(recents);
  if (loading) return loading;
  const mine = epoch;
  const p: Promise<Recent[]> = (async () => {
    let list: Recent[] = [];
    if (storage) { try { list = decodeRecents(JSON.parse(dec.decode(await storage.fs.readFile(RECENTS_FILE)))); } catch { /* none kept yet, or damaged: empty */ } }
    if (mine !== epoch || g !== accountGeneration()) return [];            // signed out while reading: the old account's file is not kept
    recents = list; recentsGen = g;
    return list;
  })().finally(() => { if (loading === p) loading = null; });
  loading = p;
  return p;
}

/** Opening a video: it goes first (once), and the file is written for the account that opened it. */
async function record(videoId: string, start: number, storage: Storage | undefined): Promise<void> {
  const g = accountGeneration(), mine = epoch;
  const list = await load(storage);
  if (g !== accountGeneration() || mine !== epoch) return;
  if (list[0]?.id === videoId && list[0].start === start) return;
  recents = noteRecent(list, { id: videoId, start, at: (list[0]?.at ?? 0) + 1 });
  recentsGen = g;
  await writeCurrent(g, storage, RECENTS_FILE, enc.encode(JSON.stringify({ items: recents })));
}

// ---- what the pages read

export type RecentRow = { videoId: string; startSec: number; address: string; title: string; detail: string; watchUrl: string };
export type RecentsView = { rows: RecentRow[] };
export type RecentsArgs = { address: string; tab: string; tick: number };

/** The recently opened videos, for the Latest and YouTube tabs of the Shows home; nothing is read for any other page or tab. */
export async function youtubeRecents(a: RecentsArgs, storage: Storage | undefined): Promise<RecentsView> {
  if (!isShowsHome(a.address) || (a.tab !== 'latest' && a.tab !== 'youtube')) return { rows: [] };
  const list = await load(storage);
  return {
    rows: list.map((r) => ({
      videoId: r.id, startSec: r.start, address: youtubeAddress(r.id, r.start), title: `youtu.be/${r.id}`,
      detail: r.start > 0 ? `Opened from a link you pasted · from ${startLabel(r.start)}` : 'Opened from a link you pasted',
      watchUrl: watchUrl(r.id, r.start) ?? '',
    })),
  };
}

export type VideoView = { status: string; message: string; videoId: string; startSec: number; startLabel: string; embedUrl: string; watchUrl: string };
const noVideo = (status: string, message = ''): VideoView => ({ status, message, videoId: '', startSec: 0, startLabel: '', embedUrl: '', watchUrl: '' });

/** The page `youtube:video/<id>[@<sec>]`: the official player's address and the link to the same second on YouTube. Opening it is what puts the video in the recent list. */
export async function youtubeVideo(a: { address: string; tick: number }, storage: Storage | undefined): Promise<VideoView> {
  if (typeof a.address !== 'string' || !a.address.startsWith('youtube:')) return noVideo('');
  const p = parseYouTubeAddress(a.address);
  if (!p) return noVideo('invalid', 'This YouTube link is not one the app can open. Paste a youtube.com or youtu.be video link on the Shows page.');
  const embed = embedUrl(p.videoId, p.startSec), watch = watchUrl(p.videoId, p.startSec);
  if (!embed || !watch) return noVideo('invalid', 'This YouTube link is not one the app can open.');
  const v: VideoView = { status: 'ready', message: '', videoId: p.videoId, startSec: p.startSec, startLabel: p.startSec > 0 ? startLabel(p.startSec) : '', embedUrl: embed, watchUrl: watch };
  await record(p.videoId, p.startSec, storage);
  return v;
}

export type LinkAck = { status: string; message: string; open: string; openTitle: string };

/** The paste field's Open: the page to open for a pasted link, or a plain sentence. Nothing is fetched. */
export async function youtubeOpenLink(text: string): Promise<LinkAck> {
  const raw = typeof text === 'string' ? text.trim() : '';
  if (raw === '') return { status: 'error', message: 'Paste a YouTube link to watch it here.', open: '', openTitle: '' };
  const p = parseYouTubeUrl(raw);
  if (!p) return { status: 'error', message: 'That is not a YouTube video link. Paste a youtube.com or youtu.be link to a video, a Short or a live stream.', open: '', openTitle: '' };
  return { status: 'ok', message: '', open: youtubeAddress(p.videoId, p.startSec), openTitle: 'YouTube video' };
}
