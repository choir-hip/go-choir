// Chat surface state: drafts, attachments through computer Files, send planning and sign-out wipe (design 2026-12-20, 4.2/4.3).
// Failure list, written before the code:
//  H1 drafts persist per desk target in app:/data/chat-drafts.json, bounded to 20 entries (oldest dropped), and are never persisted for rooms.
//  H2 attachments: the picker uploads through the existing Files client (fileUpload under /uploads/chat/<turn_id>), documents open as
//     Texture when the computer resolves them, non-documents attach as files; at most 8 per turn; failed uploads keep an error note,
//     are never sent, and can be removed; a failed resolve is an error attachment too.
//  H3 chatSendPlan: /nr and /autocompact are local (not sent); /skill-macros opens the picker; a known macro sends with its target and macro metadata;
//     an unknown slash stays ordinary text; an offline macro is blocked rather than inventing a desk request; rooms are refused with the web-client line;
//     any non-ready attachment blocks the send.
//  H4 chatView maps conversation entries to thread turns, labels mode/target/status, shows the active macro chip only for a known cached skill,
//     groups skills for the picker, and exposes dictation/attachment notes.
//  H5 the contract wiring: layer == "chat" unfolds on signed-in focus and closes explicitly; launcher has the four Mode rows; bar has the
//     attachment chips, macro chip, dictation row/button, bar-send and bar-mic; account.ts wipes drafts and the skills cache on sign-out.
//  H6 a real wipeAll (WIPES) removes both app:/data/chat-drafts.json and app:/data/skills-cache.json and clears their memory.
import { beforeEach, describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { resetSeam, HTTPError } from './api.ts';
import { WIPES, wipeAll } from './account.ts';
import {
  DRAFTS_FILE, DRAFT_LIMIT, MAX_ATTACHMENTS, chatAttachmentClear, chatAttachmentRemove,
  chatAttachmentView, chatDraftLoad, chatDraftSave, chatPickFiles, chatSendPlan, chatView, wipeChatDrafts,
} from './chat.ts';
import { SKILLS_CACHE_FILE, skillsRefresh, wipeSkillsCache, type ChatSkill } from './skill-macros.ts';

const files = new Map<string, Uint8Array>();
const storage = { fs: {
  readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
  atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); },
  rm: async (p: string) => { files.delete(p); },
  stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
} } as never;

const skill = (o: Partial<ChatSkill> = {}): ChatSkill => ({ slug: 'weekly-brief', name: 'Weekly brief', description: 'Summarise the week.', source: 'owner', target: 'desk:autoradio', args: 'optional', ...o });
const skills = [skill(), skill({ slug: 'lease', name: 'Lease summary', description: 'Read a lease.', source: 'owner', target: 'desk:research' })];
const skillsView = { skills: [skill(), skill({ slug: 'lease', name: 'Lease summary', description: 'Read a lease.', source: 'owner', target: 'desk:research' }), skill({ slug: 'nr', name: 'No response', description: 'Add without a reply.', source: 'builtin', group: 'Built in' })], revision: 'r1', loaded: true, offline: false, note: '' };
const emptyAtts = { items: [], note: '' };
const idleDict = { status: 'idle', active: false, confirmed: '', volatile: '', line: '', elapsed: 0, error: '' };
const conv = { rows: [
  { id: 'e2', question: 'What changed?', first: '', firstSource: '', answer: 'The strike ended.', status: 'answered', note: '', canRetry: false },
  { id: 'e1', question: 'Play the news', first: 'From the saved stories.', firstSource: '', answer: '', status: 'failed', note: 'Could not reach the desk.', canRetry: true },
], empty: false };

function fakeNet(opts: { failPut?: boolean; failResolve?: boolean } = {}) {
  const uploaded = new Map<string, Uint8Array>();
  const net = {
    async json(path: string, o: { method?: string; body?: unknown } = {}) {
      if (path === '/api/texture/files/open') {
        if (opts.failResolve) throw new HTTPError(500, 'texture failed');
        return { body: { doc_id: 'doc-1' }, serverTime: null, raw: '' };
      }
      if (o.method === 'PUT') {
        if (opts.failPut) throw new HTTPError(500, 'upload failed');
        const m = path.match(/^\/api\/files\/(.+)$/)!;
        uploaded.set(decodeURIComponent(m[1]), o.body as Uint8Array);
        return { body: {}, serverTime: null, raw: '' };
      }
      if (o.method === 'GET' || o.method === undefined) {
        const m = path.match(/^\/api\/files\/(.*)$/);
        const dir = m ? decodeURIComponent(m[1]).replace(/^\/+|\/+$/g, '') : '';
        const rows = [...uploaded.keys()].filter((p) => p.startsWith(dir + '/')).map((p) => ({ name: p.slice(dir.length + 1), type: 'file', size: uploaded.get(p)!.length, modified: new Date(0).toISOString() }));
        return { body: rows, serverTime: 0, raw: '' };
      }
      throw new Error('unexpected ' + path);
    },
    async bytes(path: string) {
      const m = path.match(/^\/api\/files\/(.+)$/)!;
      return { bytes: uploaded.get(decodeURIComponent(m[1])) ?? new Uint8Array(), contentType: 'text/plain' };
    },
    async toFile() { throw new Error('unused'); },
  };
  return { net, uploaded };
}

const picked = (name: string) => ({ path: 'app:/tmp/picked/' + name, name, type: 'text/plain', size: 4, width: null, height: null, duration: null });

beforeEach(() => {
  files.clear(); resetSeam(); chatAttachmentClear(); wipeChatDrafts(undefined);
  for (const n of ['a.txt', 'b.png', 'c.md', 'd.pdf', 'e.txt', 'f.txt', 'g.txt', 'h.txt', 'i.txt', 'j.txt']) files.set('app:/tmp/picked/' + n, new TextEncoder().encode('data'));
});

describe('drafts', () => {
  test('H1 per desk target, bounded 20, rooms never stored, load/save round-trip', async () => {
    expect(await chatDraftLoad('desk:autoradio', 'manual', storage)).toEqual({ key: 'desk:autoradio', text: '' });
    await chatDraftSave('desk:autoradio', 'manual', 'hello', storage);
    expect(await chatDraftLoad('desk:autoradio', 'manual', storage)).toEqual({ key: 'desk:autoradio', text: 'hello' });
    // Same target in voice mode shares the draft (switching mode never loses it).
    expect(await chatDraftLoad('desk:autoradio', 'voice', storage)).toEqual({ key: 'desk:autoradio', text: 'hello' });
    // Rooms are never persisted.
    expect(await chatDraftSave('room:abc', 'rooms', 'secret room draft', storage)).toEqual({ key: '', text: 'secret room draft' });
    expect(await chatDraftLoad('room:abc', 'rooms', storage)).toEqual({ key: '', text: '' });
    expect(new TextDecoder().decode(files.get(DRAFTS_FILE)!)).not.toContain('secret room draft');
    // Bounded 20, oldest dropped.
    for (let i = 0; i < 25; i++) await chatDraftSave('desk:d' + i, 'manual', 'text ' + i, storage);
    const stored = JSON.parse(new TextDecoder().decode(files.get(DRAFTS_FILE)!)) as { key: string; text: string }[];
    expect(stored.length).toBe(DRAFT_LIMIT);
    expect(stored.some((e) => e.key === 'desk:d0')).toBe(false);
    expect(stored.some((e) => e.key === 'desk:d24')).toBe(true);
    // Empty save removes the key.
    await chatDraftSave('desk:autoradio', 'manual', '', storage);
    expect(await chatDraftLoad('desk:autoradio', 'manual', storage)).toEqual({ key: 'desk:autoradio', text: '' });
  });
});

describe('attachments through computer Files', () => {
  test('H2 cap 8 per turn, upload error keeps note and blocks send, remove works', async () => {
    const { net, uploaded } = fakeNet();
    const many = Array.from({ length: 10 }, (_, i) => picked(['a.txt', 'b.png', 'c.md', 'd.pdf', 'e.txt', 'f.txt', 'g.txt', 'h.txt', 'i.txt', 'j.txt'][i]));
    const res = await chatPickFiles(many, 'chat-1', storage, net as never);
    expect(res.items.length).toBe(MAX_ATTACHMENTS);
    expect(res.note).toContain('8');
    expect(res.items.every((a) => a.status === 'ready')).toBe(true);
    expect(uploaded.has('uploads/chat/chat-1/a.txt')).toBe(true);
    // b.png is an image: attached as a file at its upload path.
    const img = res.items[1];
    expect(img).toMatchObject({ kind: 'file', path: '/uploads/chat/chat-1/b.png', title: 'b.png', status: 'ready' });
    // c.md (text/Markdown) opened as a Texture document.
    const doc = res.items[2];
    expect(doc).toMatchObject({ kind: 'texture', docId: 'doc-1', title: 'c.md', status: 'ready' });
    // A 9th pick is refused by the cap.
    const more = await chatPickFiles([picked('i.txt')], 'chat-1', storage, net as never);
    expect(more.items.length).toBe(MAX_ATTACHMENTS);
    expect(more.note).toContain('8');
    // Remove one and clear.
    const removed = chatAttachmentRemove(1);
    expect(removed.items.length).toBe(MAX_ATTACHMENTS - 1);
    expect(chatAttachmentView().items.length).toBe(MAX_ATTACHMENTS - 1);
    expect(chatAttachmentClear().items).toEqual([]);
    // Failed upload: error attachment, note shown, send plan blocked, remove allows send.
    chatAttachmentClear();
    const bad = fakeNet({ failPut: true });
    const failed = await chatPickFiles([picked('a.txt')], 'chat-2', storage, bad.net as never);
    expect(failed.items.length).toBe(1);
    expect(failed.items[0].status).toBe('error');
    expect(failed.items[0].note.length).toBeGreaterThan(0);
    const blocked = chatSendPlan({ text: 'hello', target: 'desk:autoradio', mode: 'manual', skills: skillsView, attachments: failed, offline: false });
    expect(blocked.kind).toBe('blocked');
    expect(blocked.note.length).toBeGreaterThan(0);
    chatAttachmentRemove(0);
    const ok = chatSendPlan({ text: 'hello', target: 'desk:autoradio', mode: 'manual', skills: skillsView, attachments: chatAttachmentView(), offline: false });
    expect(ok).toMatchObject({ kind: 'send', words: 'hello' });
    // Failed Texture resolve is an error attachment too.
    chatAttachmentClear();
    const badResolve = fakeNet({ failResolve: true });
    const failDoc = await chatPickFiles([picked('c.md')], 'chat-3', storage, badResolve.net as never);
    expect(failDoc.items[0].status).toBe('error');
  });
});

describe('send planning', () => {
  test('H3 local built-ins, picker, known/unknown macros, offline, rooms', () => {
    const base = { target: 'desk:autoradio', mode: 'manual', skills: skillsView, attachments: emptyAtts, offline: false };
    expect(chatSendPlan({ ...base, text: '/nr just noting' })).toMatchObject({ kind: 'local', macroSlug: 'nr' });
    expect(chatSendPlan({ ...base, text: '/autocompact' })).toMatchObject({ kind: 'local', macroSlug: 'autocompact' });
    expect(chatSendPlan({ ...base, text: '/skill-macros' })).toMatchObject({ kind: 'picker' });
    expect(chatSendPlan({ ...base, text: '/weekly-brief topic: weather' })).toMatchObject({ kind: 'send', words: '/weekly-brief topic: weather', macroSlug: 'weekly-brief', macroArgs: 'topic: weather', target: 'desk:autoradio' });
    expect(chatSendPlan({ ...base, text: '/lease rent', target: 'desk:autoradio' })).toMatchObject({ kind: 'send', macroSlug: 'lease', target: 'desk:research' });
    // Unknown slash stays ordinary text (never silently routes).
    expect(chatSendPlan({ ...base, text: '/unknown thing' })).toMatchObject({ kind: 'send', words: '/unknown thing', macroSlug: '' });
    expect(chatSendPlan({ ...base, text: '/usr/bin/ls' })).toMatchObject({ kind: 'send', words: '/usr/bin/ls', macroSlug: '' });
    expect(chatSendPlan({ ...base, text: 'plain question' })).toMatchObject({ kind: 'send', words: 'plain question' });
    expect(chatSendPlan({ ...base, text: '' })).toMatchObject({ kind: 'empty' });
    // Offline macro is blocked, never invents a desk request; ordinary text still sends.
    expect(chatSendPlan({ ...base, text: '/weekly-brief topic: weather', offline: true })).toMatchObject({ kind: 'blocked' });
    expect(chatSendPlan({ ...base, text: 'plain question', offline: true })).toMatchObject({ kind: 'send', words: 'plain question' });
    // Rooms are refused with the truthful web-client line.
    expect(chatSendPlan({ ...base, mode: 'rooms', target: 'room:x', text: 'hello' })).toMatchObject({ kind: 'rooms' });
  });
});

describe('chat view', () => {
  test('H4 turns, labels, macro chip, picker groups, notes', () => {
    const v = chatView({ layer: 'chat', ask: '/weekly-brief topic', target: 'desk:autoradio', mode: 'manual', pickerQuery: '', pickerOn: false, targetMenuOn: false, skills: skillsView, atts: emptyAtts, dict: idleDict, cv: conv });
    expect(v.modeLabel).toBe('Manual');
    expect(v.targetLabel).toBe('Autoradio');
    expect(v.turns.map((t) => `${t.role}:${t.id}`)).toEqual(['listener:e1-q', 'desk:e1-a', 'listener:e2-q', 'desk:e2-a']);
    expect(v.turns[1]).toMatchObject({ role: 'desk', status: 'error', canRetry: true });
    expect(v.turns[3]).toMatchObject({ role: 'desk', status: 'done', text: 'The strike ended.' });
    expect(v.empty).toBe(false);
    expect(v.macroSlug).toBe('weekly-brief');
    expect(v.macroLabel).toBe('/weekly-brief');
    expect(v.branchLabel).toBe('1/1');
    expect(v.pickerOpen).toBe(false);
    const picker = chatView({ layer: 'chat', ask: '/skill-macros', target: 'desk:autoradio', mode: 'manual', pickerQuery: 'lease', pickerOn: true, targetMenuOn: false, skills: skillsView, atts: emptyAtts, dict: idleDict, cv: { rows: [], empty: true } });
    expect(picker.empty).toBe(true);
    expect(picker.pickerOpen).toBe(true);
    expect(picker.skills.map((s) => s.slug)).toEqual(['lease']);
    const voice = chatView({ layer: 'chat', ask: '', target: 'desk:autoradio', mode: 'voice', pickerQuery: '', pickerOn: false, targetMenuOn: false, skills: skillsView, atts: emptyAtts, dict: { ...idleDict, status: 'dictating', active: true, line: 'hello' }, cv: { rows: [], empty: true } });
    expect(voice.modeLabel).toBe('Live voice');
    expect(voice.dictLine).toBe('hello');
    expect(voice.dictActive).toBe(true);
    const rooms = chatView({ layer: 'chat', ask: '', target: 'room:x', mode: 'rooms', pickerQuery: '', pickerOn: false, targetMenuOn: false, skills: skillsView, atts: emptyAtts, dict: idleDict, cv: { rows: [], empty: true } });
    expect(rooms.modeLabel).toBe('Rooms');
    expect(rooms.statusLine).toContain('web client');
  });
});

describe('contract wiring and sign-out wipe', () => {
  const read = (f: string): string => readFileSync(new URL('./' + f, import.meta.url), 'utf8');
  test('H5 contracts wire layer chat, menu modes, composer controls and the wipe list', () => {
    const spine = read('spine.contract');
    const membersChat = read('members-chat.contract');
    const membersBar = read('members-bar.contract');
    const bar = read('bar.contract');
    const launcher = read('launcher.contract');
    const app = read('app.contract');
    const account = read('account.ts');
    expect(membersChat).toContain('action chatOpen');
    expect(membersChat).toContain('layer = "chat"');
    expect(membersChat).toContain('action chatClose');
    expect(membersBar).toMatch(/action barFocus\n\s+barFocused = true\n\s+if au\.signedIn and layer == ""\n\s+chatOpen/);
    expect(spine).toContain('chatSend');
    expect(app).toContain('members "./members-chat.contract"');
    expect(app).toContain('ChatSurface()');
    expect(app).toContain('if layer == "chat"');
    for (const id of ['menu-mode-manual', 'menu-mode-voice', 'menu-mode-radio', 'menu-mode-rooms']) expect(launcher).toContain(id);
    for (const id of ['chat-dictate', 'chat-attachment-', 'chat-macro', 'chat-dictation', 'chat-pick-input', 'bar-send', 'bar-mic']) expect(bar + read('chat.contract')).toContain(id);
    expect(read('chat.contract')).toContain('ChatSurface');
    expect(account).toContain('wipeChatDrafts');
    expect(account).toContain('wipeSkillsCache');
    expect(account).toContain('DRAFTS_FILE');
    expect(account).toContain('SKILLS_CACHE_FILE');
  });
  test('H6 wipeAll removes drafts and skills cache and clears their memory', async () => {
    await chatDraftSave('desk:autoradio', 'manual', 'old account draft', storage);
    const net = { json: async () => ({ body: { skills: [skill()], revision: 'r1' }, serverTime: null, raw: '' }) };
    await skillsRefresh('', storage, net as never);
    expect(files.has(DRAFTS_FILE)).toBe(true);
    expect(files.has(SKILLS_CACHE_FILE)).toBe(true);
    const failed = await wipeAll(storage, undefined, WIPES);
    expect(failed).toEqual([]);
    expect(files.has(DRAFTS_FILE)).toBe(false);
    expect(files.has(SKILLS_CACHE_FILE)).toBe(false);
    expect(await chatDraftLoad('desk:autoradio', 'manual', storage)).toEqual({ key: 'desk:autoradio', text: '' });
    const after = await skillsViewForTest(storage);
    expect(after).toEqual(['nr', 'autocompact']);
  });
});

async function skillsViewForTest(s: never): Promise<string[]> {
  const { skillsView: view } = await import('./skill-macros.ts');
  const v = await view('', s);
  return v.skills.map((x) => x.slug);
}
