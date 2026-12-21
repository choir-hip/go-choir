// The full-screen chat surface's shared state (design 2026-12-20, 4.2/4.3):
// per-target drafts in app:/data/chat-drafts.json (bounded 20),
// attachments uploaded through the existing computer Files client
// (files.ts: fileUpload/fileResolve under /uploads/chat/<turn_id>, at most 8 per
// turn), the thread view from the conversation entries, and the send planner
// for local built-ins, the macro picker and known/unknown macros.
import type { Storage } from './app.contract.d.ts';
import { accountGeneration, writeCurrent } from './api.ts';
import { fileUpload, fileResolve, realNet, say, type Net } from './files.ts';
import * as M from './files-model.ts';
import { activeMacro, groupSkills, parseMacro, type ChatSkill } from './skill-macros.ts';
import type { LiveTranscript } from './composer.ts';

export const DRAFTS_FILE = 'app:/data/chat-drafts.json';
export const DRAFT_LIMIT = 20;
export const MAX_ATTACHMENTS = 8;
export const ATTACHMENT_CAP_NOTE = 'You can attach up to 8 files to a turn.';
export const ATTACHMENT_BLOCK_NOTE = 'Wait for attachments to finish, or remove the ones that failed.';
export const MACRO_OFFLINE_NOTE = 'This macro needs your computer to resolve it.';

const str = (v: unknown): string => (typeof v === 'string' ? v : '');
const obj = (v: unknown): Record<string, unknown> => (typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Record<string, unknown>) : {});

// ---------------------------------------------------------------- drafts

type Draft = { key: string; text: string };
type DraftMem = { gen: number; loaded: boolean; loading: Promise<void> | null; list: Draft[] };
let dr: DraftMem | null = null;
const curDr = (): DraftMem => {
  const gen = accountGeneration();
  if (!dr || dr.gen !== gen) dr = { gen, loaded: false, loading: null, list: [] };
  return dr;
};

/** Drafts are keyed by their addressee target (the Autoradio desk by default); one draft per target, whatever tool is open. */
export function draftKeyFor(target: unknown): string {
  return str(target) || 'desk:autoradio';
}

async function ensureDrafts(storage: Storage | undefined): Promise<void> {
  const m = curDr();
  if (m.loaded) return;
  if (m.loading) return m.loading;
  const gen = m.gen;
  m.loading = (async () => {
    let list: Draft[] = [];
    try {
      if (storage) {
        const raw = JSON.parse(new TextDecoder().decode(await storage.fs.readFile(DRAFTS_FILE)));
        if (Array.isArray(raw)) {
          for (const e of raw) {
            const o = obj(e);
            if (typeof o.key === 'string' && o.key !== '' && typeof o.text === 'string' && o.text !== '') list.push({ key: o.key, text: o.text });
          }
        }
      }
    } catch { /* none kept yet */ }
    if (m.gen !== gen) return;
    m.list = list.slice(-DRAFT_LIMIT);
    m.loaded = true;
  })().finally(() => { if (m.loading) m.loading = null; });
  return m.loading;
}

export async function chatDraftLoad(target: unknown, storage?: Storage): Promise<Draft> {
  const key = draftKeyFor(target);
  await ensureDrafts(storage);
  const hit = curDr().list.find((e) => e.key === key);
  return { key, text: hit ? hit.text : '' };
}

export async function chatDraftSave(target: unknown, text: unknown, storage?: Storage): Promise<Draft> {
  const key = draftKeyFor(target);
  const value = str(text);
  await ensureDrafts(storage);
  const m = curDr();
  const gen = m.gen;
  const list = m.list.filter((e) => e.key !== key);
  if (value !== '') list.push({ key, text: value });
  while (list.length > DRAFT_LIMIT) list.shift();
  m.list = list;
  if (storage && gen === accountGeneration()) {
    try { await writeCurrent(gen, storage, DRAFTS_FILE, new TextEncoder().encode(JSON.stringify(list))); } catch { /* a full disk loses only the draft list */ }
  }
  return { key, text: value };
}

export async function wipeChatDrafts(storage?: Storage): Promise<void> {
  dr = null;
  att = null;
  if (!storage) return;
  try { await storage.fs.rm(DRAFTS_FILE); } catch { /* absent */ }
}

// ---------------------------------------------------------------- attachments

export type ChatAttachment = { kind: string; path: string; docId: string; title: string; status: string; note: string };
export type ChatAttachmentsView = { items: ChatAttachment[]; note: string };
type AttMem = { gen: number; items: ChatAttachment[]; note: string };
let att: AttMem | null = null;
const curAtt = (): AttMem => {
  const gen = accountGeneration();
  if (!att || att.gen !== gen) att = { gen, items: [], note: '' };
  return att;
};

const viewAtt = (m: AttMem): ChatAttachmentsView => ({ items: m.items.map((a) => ({ ...a })), note: m.note });

export function chatAttachmentView(): ChatAttachmentsView { return viewAtt(curAtt()); }

export function chatAttachmentRemove(index: unknown): ChatAttachmentsView {
  const m = curAtt();
  const i = typeof index === 'number' && Number.isFinite(index) ? Math.trunc(index) : -1;
  if (i >= 0 && i < m.items.length) m.items = m.items.filter((_, n) => n !== i);
  m.note = '';
  return viewAtt(m);
}

export function chatAttachmentClear(): ChatAttachmentsView {
  const m = curAtt();
  m.items = [];
  m.note = '';
  return viewAtt(m);
}

const safeTurnId = (turnId: unknown): string => {
  const s = str(turnId).replace(/[^A-Za-z0-9_.-]/g, '-').slice(0, 64);
  return s === '' ? 'chat' : s;
};

/**
 * Upload picked files through the computer Files client under
 * /uploads/chat/<turn_id>, open documents as Texture when the computer
 * resolves them, and return the updated attachment view. At most 8 per turn;
 * failed uploads/resolves stay as error attachments and are never sent.
 */
export async function chatPickFiles(ps: unknown, turnId: unknown, storage?: Storage, net: Net = realNet): Promise<ChatAttachmentsView> {
  const m = curAtt();
  m.note = '';
  const dir = `/uploads/chat/${safeTurnId(turnId)}`;
  const list = Array.isArray(ps) ? ps : [];
  for (const raw of list) {
    const p = obj(raw);
    const name = str(p.name), from = str(p.path);
    if (name === '' || from === '') continue;
    if (m.items.length >= MAX_ATTACHMENTS) { m.note = ATTACHMENT_CAP_NOTE; break; }
    if (!M.validName(name)) {
      m.items.push({ kind: 'file', path: '', docId: '', title: name, status: 'error', note: 'That name cannot be used. Avoid slashes and empty names.' });
      continue;
    }
    try {
      const listing = await fileUpload({ from, name, dir }, storage, net);
      const ok = listing.status !== 'error' && listing.message.startsWith('Added ');
      if (!ok) {
        m.items.push({ kind: 'file', path: '', docId: '', title: name, status: 'error', note: listing.message || 'Could not upload that file.' });
        continue;
      }
      const path = `${dir}/${name}`;
      const kind = M.kindOf(name, false);
      if (M.opensElsewhere(kind)) {
        const res = await fileResolve({ address: 'file:' + path, title: name }, storage, net);
        if (res.status === 'ready' && res.target.startsWith('texture:')) {
          m.items.push({ kind: 'texture', path, docId: res.target.slice('texture:'.length), title: name, status: 'ready', note: '' });
        } else if (res.status === 'ready') {
          m.items.push({ kind: 'file', path, docId: '', title: name, status: 'ready', note: '' });
        } else {
          m.items.push({ kind: 'file', path, docId: '', title: name, status: 'error', note: res.message || 'Could not open that file.' });
        }
      } else {
        m.items.push({ kind: 'file', path, docId: '', title: name, status: 'ready', note: '' });
      }
    } catch (e) {
      m.items.push({ kind: 'file', path: '', docId: '', title: name, status: 'error', note: say(e) });
    }
  }
  return viewAtt(m);
}

// ---------------------------------------------------------------- send planning

export type ChatSendPlan = { kind: string; words: string; macroSlug: string; macroArgs: string; target: string; note: string };

export type ChatDesk = { slug: string; label: string; target: string };

/** Real addressees only: the Autoradio desk is wired today; Research, Texture and Management join when K18 G3 /api/chat/turns lands. */
export const CHAT_DESKS: ChatDesk[] = [
  { slug: 'autoradio', label: 'Autoradio', target: 'desk:autoradio' },
];

/** A leading `@slug` naming a wired desk (`@autoradio summarize this`): the target switches and the rest is the words; unwired/unknown slugs stay plain text. */
export function parseDeskAddress(text: unknown, desks: ChatDesk[] = CHAT_DESKS): { target: string; words: string; slug: string } | null {
  if (typeof text !== 'string') return null;
  const m = /^\s*@([a-z][a-z0-9_-]{0,39})(?:\s+([\s\S]*))?$/.exec(text);
  if (!m) return null;
  const hit = desks.find((d) => d.slug === m[1]);
  if (!hit) return null;
  return { target: hit.target, words: (m[2] ?? '').trim(), slug: hit.slug };
}

const skillsList = (v: unknown): ChatSkill[] => (Array.isArray(v) ? (v as ChatSkill[]) : (Array.isArray(obj(v).skills) ? (obj(v).skills as ChatSkill[]) : []));
const attsList = (v: unknown): ChatAttachment[] => (Array.isArray(v) ? (v as ChatAttachment[]) : (Array.isArray(obj(v).items) ? (obj(v).items as ChatAttachment[]) : []));

/**
 * What Send does in the chat surface: local built-ins (/nr, /autocompact) are
 * not sent; /skill-macros opens the picker; a known macro sends with its
 * target and macro metadata; an unknown slash stays ordinary text; an offline
 * macro is blocked; non-ready attachments block the send.
 */
export function chatSendPlan(input: { text?: unknown; target?: unknown; skills?: unknown; attachments?: unknown; offline?: unknown }): ChatSendPlan {
  const text = str(input.text);
  const address = parseDeskAddress(text);
  const target = address ? address.target : (str(input.target) || 'desk:autoradio');
  const words = address ? address.words : text;
  const empty: ChatSendPlan = { kind: 'empty', words: '', macroSlug: '', macroArgs: '', target, note: '' };
  if (words.trim() === '') return empty;
  const macro = parseMacro(words);
  if (macro?.local) return { ...empty, kind: 'local', macroSlug: macro.local };
  if (macro?.picker) return { ...empty, kind: 'picker' };
  const known = macro ? skillsList(input.skills).find((s) => s.slug === macro.slug && s.source !== 'builtin') : undefined;
  if (attsList(input.attachments).some((a) => a.status !== 'ready')) return { ...empty, kind: 'blocked', note: ATTACHMENT_BLOCK_NOTE };
  if (known && input.offline === true) return { ...empty, kind: 'blocked', macroSlug: known.slug, note: MACRO_OFFLINE_NOTE };
  if (known && macro) {
    return { kind: 'send', words, macroSlug: known.slug, macroArgs: macro.args, target: known.target || target, note: '' };
  }
  return { kind: 'send', words, macroSlug: '', macroArgs: '', target, note: '' };
}

// ---------------------------------------------------------------- the view

export type ChatTurn = { id: string; role: string; text: string; status: string; note: string; canRetry: boolean };
export type ChatInfo = {
  target: string; targetLabel: string; desks: ChatDesk[]; status: string; statusLine: string;
  modeLabel: string; liveVoice: boolean;
  turns: ChatTurn[]; empty: boolean; branchLabel: string;
  attachments: ChatAttachment[]; attachmentNote: string;
  macroSlug: string; macroLabel: string; macroTarget: string;
  pickerOpen: boolean; pickerQuery: string; skills: ChatSkill[];
  dictStatus: string; dictLine: string; dictActive: boolean; dictError: string;
  targetMenuOpen: boolean; sendNote: string;
};

const labelOf = (target: string): string => {
  if (target.startsWith('desk:')) {
    const slug = target.slice(5);
    return slug === '' ? 'Autoradio' : slug[0].toUpperCase() + slug.slice(1);
  }
  return target === '' ? 'Autoradio' : target;
};

export function chatView(input: {
  layer?: unknown; ask?: unknown; target?: unknown; pickerQuery?: unknown; pickerOn?: unknown;
  targetMenuOn?: unknown; skills?: unknown; atts?: unknown; dict?: unknown; cv?: unknown; liveVoice?: unknown;
}): ChatInfo {
  const layer = str(input.layer);
  const ask = str(input.ask);
  const target = str(input.target) || 'desk:autoradio';
  const skillsShape = obj(input.skills);
  const skills = skillsList(skillsShape);
  const atts = attsList(input.atts);
  const attNote = str(obj(input.atts).note);
  const dict = obj(input.dict);
  const cv = obj(input.cv);
  const rows = Array.isArray(cv.rows) ? cv.rows : [];
  const turns: ChatTurn[] = [];
  // conversationInfo lists newest first; the chat thread reads oldest first (newest at the bottom).
  for (let i = rows.length - 1; i >= 0; i--) {
    const r = obj(rows[i]);
    const id = str(r.id) || `row-${i}`;
    const question = str(r.question);
    if (question !== '') turns.push({ id: `${id}-q`, role: 'listener', text: question, status: 'done', note: '', canRetry: false });
    const status = str(r.status);
    const answer = str(r.answer), first = str(r.first), note = str(r.note);
    const text = answer !== '' ? answer : (first !== '' ? first : (status === 'failed' ? note : (status === 'asking' || status === 'answering' ? 'Working…' : '')));
    const turnStatus = status === 'failed' ? 'error' : (status === 'asking' || status === 'answering' ? 'streaming' : 'done');
    turns.push({ id: `${id}-a`, role: 'desk', text, status: turnStatus, note, canRetry: r.canRetry === true || status === 'failed' });
  }
  const macro = parseMacro(ask);
  const active = activeMacro(ask, skills);
  const pickerQuery = str(input.pickerQuery);
  const pickerOpen = input.pickerOn === true || (layer === 'chat' && macro?.picker === true);
  const streaming = turns.some((t) => t.status === 'streaming');
  const offline = skillsShape.offline === true;
  const status = streaming ? 'working' : (offline ? 'offline' : 'online');
  const statusLine = streaming ? 'Working' : (offline ? 'Offline' : 'Online');
  const liveVoice = input.liveVoice === true;
  const dictActive = dict.active === true;
  const modeLabel = liveVoice ? 'Live voice' : (dictActive ? 'Dictation' : 'Manual');
  return {
    target, targetLabel: labelOf(target), desks: CHAT_DESKS.map((d) => ({ ...d })), status, statusLine,
    modeLabel, liveVoice,
    turns, empty: turns.length === 0, branchLabel: turns.length === 0 ? '' : '1/1',
    attachments: atts, attachmentNote: attNote,
    macroSlug: active ? active.slug : '', macroLabel: active ? `/${active.slug}` : '',
    macroTarget: active && active.target !== '' && active.target !== target ? active.target : '',
    pickerOpen, pickerQuery, skills: groupSkills(skills, pickerQuery),
    dictStatus: str(dict.status) || 'idle', dictLine: str(dict.line), dictActive, dictError: str(dict.error),
    targetMenuOpen: input.targetMenuOn === true, sendNote: '',
  };
}

export type { LiveTranscript };
