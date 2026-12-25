// Unfolding transclusion (Paper <-> Texture in place) and the G2b learned-reprompt client prep.
// Failure list, written before the code:
//  U1 Paper story buttons (headline, art, brief, follow) call unfoldOpen, not a bare openPage; every paper-story-* testId stays.
//  U2 members-unfold holds an explicit unfoldStack of UnfoldFrame records (address, title, from, scroll, axis, kind), unfoldRoot /
//     unfoldRootTitle, unfoldPush via unfoldOpen, fold-back via unfoldBack/unfoldToIndex, reconcile after the async page lands,
//     reset on navigation outside the trail, and openRef unfolds a Texture cite directly (other cites toggle the card).
//  U3 pages.contract keeps a Paper root mounted underneath an unfolded frame (keyed frames, hidden/inert), so fold-back returns
//     to the exact scroll/axis; reader.contract renders UnfoldBar only on the active frame, unfolds CiteCard/RefRow/inline ref,
//     and keeps every reader-* testId.
//  U4 unfold.contract draws the breadcrumb with unfold-bar/unfold-back/unfold-crumb-root/unfold-crumb-<i>/unfold-current, no pills.
//  U5 bar.contract has no hard-coded reprompt sentence; placeholder is barPlaceholder and aria-label is a stable desk message;
//     members-chat derives barPlaceholder from the cached/server reprompt resource and allows empty text; account wipes the cache.
//  R1 repromptView asks the signed-in computer for the context, caches the accepted line, and returns it (profile).
//  R2 repromptView deliberately allows an empty line (text == ""), never inventing a fallback sentence.
//  R3 offline/route failure falls back to the cached line for that exact context, else "" (source none); another context is "".
//  R4 signed out makes no request and returns ""; clipReprompt bounds 80 UTF-8 bytes and strips control characters.
//  R5 cache is bounded to 64 entries and wiped with the account (wipeReprompt + WIPES/wipedPaths + app grants).
import { beforeEach, describe, expect, test } from 'bun:test';
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import {
  REPROMPT_CACHE_FILE, REPROMPT_CACHE_LIMIT, REPROMPT_TEXT_MAX, clipReprompt, forgetReprompt,
  repromptContextKey, repromptView, wipeReprompt, type RepromptNet,
} from './reprompt.ts';
import { WIPES, wipedPaths } from './account.ts';
import { resetSeam, nextGeneration } from './api.ts';

const lab = import.meta.dir;
const read = (f: string): string => readFileSync(join(lab, f), 'utf8');

describe('U1 Paper unfolds its stories', () => {
  const paper = read('paper.contract');
  test('Story, StoryArt, BriefRow and FollowRow call unfoldOpen and keep their testIds', () => {
    const story = paper.slice(paper.indexOf('component Story\n'), paper.indexOf('component BriefRow'));
    const brief = paper.slice(paper.indexOf('component BriefRow'), paper.indexOf('component FollowRow'));
    const follow = paper.slice(paper.indexOf('component FollowRow'), paper.indexOf('component Band'));
    for (const block of [story, brief, follow]) {
      expect(block).toContain('unfoldOpen: action');
      expect(block).toContain('press=unfoldOpen(');
      expect(block).not.toContain('openPage: action');
    }
    expect(paper).toContain('testId=`paper-story-${s.route}`');
    expect(paper).toContain('testId=`paper-art-${s.route}`');
    expect(paper).toContain('press=unfoldOpen(`pub:${s.route}`, s.title)');
    // PaperPage still uses openPage for the edition editor / choose topics, which are ordinary pages.
    expect(paper).toContain('press=openPage("onboarding:edit", "My edition")');
  });
});

describe('U2 the unfold stack and actions', () => {
  const m = read('members-unfold.contract');
  const shapes = read('unfold-types.contract');
  test('UnfoldFrame records every frame field, with scroll and axis captured for exact fold-back', () => {
    for (const field of ['address: string', 'title: string', 'from: string', 'scroll: number', 'axis: number', 'kind: string']) expect(shapes).toContain(field);
    expect(m).toContain('state unfoldRoot = ""');
    expect(m).toContain('state unfoldRootTitle = ""');
    expect(m).toContain('state unfoldStack: UnfoldFrame[] = []');
    expect(m).toContain('state unfoldPending = ""');
    expect(m).toContain('derive unfoldTrail = unfoldRoot == "" ? [] : [unfoldRoot].concat(unfoldStack.map(f => f.address))');
  });
  test('unfoldOpen pushes a frame with the current scroll/axis and opens through openPage; existing trail frames fold to instead', () => {
    const open = m.slice(m.indexOf('action unfoldOpen'), m.indexOf('// Fold back one level'));
    expect(open).toContain('let hit = unfoldStack.map(f => f.address).indexOf(target)');
    expect(open).toContain('let sid = pg.top == "paper:front" ? `paper-${paperView}` : "reader-scroll"');
    expect(open).toContain('let y = match scrollMetrics(sid) { case some(m) => m.scrollTop, case none => 0 }');
    expect(open).toContain('let ax = pg.top == "paper:front" ? paperAxis : readerAxis');
    expect(open).toContain('if unfoldRoot == ""\n          unfoldRoot = from\n          unfoldRootTitle = readingTitle');
        expect(open).toContain('let baseStack = unfoldStack.length >= 16 ? unfoldStack.slice(unfoldStack.length - 15) : unfoldStack');
    expect(open).toContain('unfoldStack = baseStack.concat([UnfoldFrame(address=target, title=frameTitle, from=from, scroll=y, axis=ax, kind=kindOf(target))])');
    expect(open).toContain('openPage(target, frameTitle)');
    expect(open).toContain('if atRoot');
    expect(open).toContain('else if hit >= 0');
  });
  test('unfoldBack and unfoldToIndex fold back one level or to a crumb; reconcile pops only after the page lands; reset ends outside navigation', () => {
    const back = m.slice(m.indexOf('action unfoldBack'), m.indexOf('// Tap a breadcrumb'));
    expect(back).toContain('if unfoldStack.length > 1');
    expect(back).toContain('else if unfoldStack.length == 1 and unfoldRoot != ""');
    expect(back).toContain('unfoldPending = unfoldRoot');
    expect(back).toContain('openPage(unfoldRoot, unfoldRootTitle)');
    const to = m.slice(m.indexOf('action unfoldToIndex'), m.indexOf('// Once the fold-back page lands'));
    expect(to).toContain('if index < 0 and unfoldRoot != ""');
    expect(to).toContain('else if index >= 0 and index < unfoldStack.length - 1');
    expect(m).toContain('task unfoldReconcile when unfoldPending != "" and pg.top == unfoldPending');
    expect(m).toContain('if target == unfoldRoot\n        unfoldStack = []');
    expect(m).toContain('unfoldStack = unfoldStack.slice(0, keep)');
    expect(m).toContain('task unfoldPendingTimeout when unfoldPending != "" key=unfoldPending');
    expect(m).toContain('task unfoldSync when unfoldRoot != "" and unfoldPending == "" and pg.top != "" and pg.top != unfoldTip');
    expect(m).toContain('if pg.top == unfoldRoot\n        unfoldStack = []');
    expect(m).toContain('if hit >= 0\n          unfoldStack = unfoldStack.slice(0, hit + 1)');
    // keeping unfoldRoot when back at the root keeps the Paper frame mounted for the next unfold
    const reconciled = m.slice(m.indexOf('action unfoldReconciled'), m.indexOf('// If a pending open'));
    expect(reconciled).not.toContain('unfoldRoot = ""');
    expect(reconciled).not.toContain('unfoldRootTitle = ""');
  });
  test('openRef opens the Rothko transclusion field for inline Texture and source citations', () => {
    const ref = m.slice(m.indexOf('action openRef'));
    expect(ref).toContain('toggleCite(`${address}|${anchor}`)');
  });
});

describe('U3 Paper stays mounted, Reader unfolds in place and keeps ids', () => {
  const pages = read('pages.contract');
  const reader = read('reader.contract');
  const app = read('app.contract');
  test('PageStage keeps a Paper root frame mounted under the unfolded frame, with keyed frames hidden and inert', () => {
    const stage = pages.slice(pages.indexOf('component PageStage'));
    expect(stage).toContain('unfoldRoot: string');
    expect(stage).toContain('derive kept = unfoldRoot.startsWith("paper:") ? unfoldRoot : ""');
    expect(stage).toContain('derive frames = kept == "" ? [pg.top] : (pg.top == kept or pg.top == "" ? [kept] : [kept, pg.top])');
    expect(stage).toContain('derive shown = deskOn ? deskAddrs : frames');
    expect(stage).toContain('for g in shown key=g');
    expect(stage).toContain('focused=(g == pg.top)');
    expect(read('desk-stage.contract')).toContain('opacity=(on or focused ? 1 : 0) inert=(on == false and focused == false) aria-hidden=(on == false and focused == false)');
    expect(stage).toContain('PageFrame(address=g, onbd=onbd, paneW=(deskOn ? deskFrameAt(deskShown, g).w : vp.width), inWindow=deskOn)');
  });
  test('reader.contract unfolds citation/ref/transclusion rows and renders the breadcrumb only on the active frame', () => {
    const sourceField = read('source-field.contract');
    expect(reader).toContain('use UnfoldBar from "./unfold.contract"');
    expect(reader).toContain('else if r.kind == "ref"\n        text r.text testId=`reader-ref-${r.anchor}` press=openRef(address, r.anchor)');
    expect(sourceField).toContain('button press=unfoldOpen(c.target, c.title) testId=`reader-card-open-${c.anchor}`');
    expect(reader).toContain('button press=unfoldOpen(r.address, r.title) testId=`reader-reference-${r.key}`');
    // two ReaderBody branches (paper axis / plain reader) plus ReaderMessage (loading or error of an unfolded Texture), all gated to the active frame
    expect((reader.match(/if unfoldRoot != "" and topAddr == address\n\s+UnfoldBar\(\)/g) ?? []).length).toBe(3);
    for (const id of ['reader-scroll', 'reader-content', 'reader-axis', 'reader-axis-view', 'reader-cite-', 'reader-ref-', 'reader-reference-']) expect(reader).toContain(id);
    for (const id of ['reader-card-open-', 'reader-field-preview-', 'reader-field-expanded-', 'reader-field-fold-']) expect(sourceField).toContain(id);
  });
  test('app wires members-unfold and provides every name the components inject', () => {
    expect(app).toContain('members "./members-unfold.contract"');
    for (const n of ['unfoldRoot', 'unfoldRootTitle', 'unfoldStack', 'unfoldPending', 'unfoldTrail', 'unfoldOpen', 'unfoldBack', 'unfoldToIndex', 'openRef', 'barPlaceholder']) expect(app).toContain(`    ${n}\n`);
  });
});

describe('U4 the unfold breadcrumb', () => {
  const c = read('unfold.contract');
  test('draws root and frame crumbs with explicit back and current testIds', () => {
    for (const id of ['unfold-bar', 'unfold-back', 'unfold-crumb-root', 'unfold-current']) expect(c).toContain(id);
    expect(c).toContain('for f, i in unfoldStack key=f.address');
    expect(c).toContain('testId=`unfold-crumb-${i}`');
    expect(c).toContain('press=unfoldBack');
    expect(c).toContain('press=unfoldToIndex(-1)');
    expect(c).not.toContain('border-radius');
    expect(c).not.toContain('border-width');
  });
});

describe('U5 & R1-R4 the learned reprompt placeholder', () => {
  const bar = read('bar.contract');
  const chatC = read('chat.contract');
  const membersChat = read('members-chat.contract');
  const repromptTypes = read('reprompt-types.contract');
  const appTs = read('app.ts');
  const accountTs = read('account.ts');
  const files = new Map<string, Uint8Array>();
  const storage = { fs: {
    readFile: async (p: string) => { const b = files.get(p); if (!b) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return b; },
    atomicWriteFile: async (p: string, d: Uint8Array) => { files.set(p, d); },
    rm: async (p: string) => { files.delete(p); },
    stat: async (p: string) => { if (!files.has(p)) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' }); return { size: files.get(p)!.length }; },
  } } as never;
  const reply = (body: unknown) => ({ body, serverTime: null, raw: '' });
  const netOf = (fn: (path: string, opts?: unknown) => unknown): RepromptNet => ({ authed: async (p, o) => reply(fn(p, o)) });

  beforeEach(() => { files.clear(); forgetReprompt(); resetSeam(); });

  test('the hard-coded prompt-bar sentence is gone; placeholder is barPlaceholder and the aria-label stays stable', () => {
    const all = [bar, chatC].join('\n');
    expect(all).not.toContain('Ask about ' + 'this page');
    // No contract or shared source anywhere in the lab hard-codes the retired prompt sentence.
    const labFiles = readdirSync(lab).filter((f) => f.endsWith('.contract') || f.endsWith('.ts'));
    const offenders = labFiles.filter((f) => readFileSync(join(lab, f), 'utf8').includes('Ask about ' + 'this page'));
    expect(offenders).toEqual([]);
    expect(all).not.toContain('Open a web address');
    expect(all).not.toContain('Web address…');
    expect(all).not.toContain('Ask…');
    expect(bar).toContain('barPlaceholder: string');
    expect(bar).toContain('placeholder=barPlaceholder');
    expect(bar).toContain('derive fieldLabel = chat.targetLabel == "" ? "Message" : `${chat.targetLabel} desk message`');
    expect(bar).toContain('aria-label=fieldLabel');
    expect(membersChat).toContain('derive barPlaceholder = reprompt.text');
    expect(membersChat).toContain('derive pageKind = repromptPageKind(topAddr)');
    expect(membersChat).toContain('derive repromptMode = micOn ? "voice" : "manual"');
    expect(membersChat).toContain('resource reprompt = repromptView(au.signedIn, repromptMode, chatTarget, pageKind, "any", readingTitle, signedOutTick)');
    expect(repromptTypes).toContain('shape RepromptInfo');
    for (const f of ['text: string', 'lineId: string', 'revision: string', 'source: string', 'contextKey: string']) expect(repromptTypes).toContain(f);
    expect(repromptTypes).toContain('fn repromptPageKind(a: string): string =');
    expect(appTs).toContain('repromptView:');
    expect(appTs).toContain('fs.read app:/data/reprompt-cache.json');
    expect(appTs).toContain('fs.write app:/data/reprompt-cache.json');
    expect(accountTs).toContain('wipeReprompt');
    expect(accountTs).toContain('REPROMPT_CACHE_FILE');
    expect(wipedPaths()).toContain(REPROMPT_CACHE_FILE);
    expect(WIPES.some((w) => w.name === 'reprompt-cache')).toBe(true);
  });

  test('R1 asks the signed-in computer for the context, caches and returns the accepted line', async () => {
    const seen: { path: string; opts?: unknown }[] = [];
    const net = netOf((path, opts) => { seen.push({ path, opts }); return { text: 'Summarize the harbour', lineId: 'R1', revision: 'rev-1', contextKey: 'manual|desk:autoradio|paper|any' }; });
    const v = await repromptView({ signedIn: true, mode: 'manual', target: 'desk:autoradio', pageKind: 'paper', daypart: 'any', title: 'Autopaper' }, storage, net);
    expect(seen.length).toBe(1);
    expect(seen[0].path).toBe('/api/autoradio/reprompt');
    expect((seen[0].opts as { query: Record<string, unknown> }).query).toEqual({ mode: 'manual', target: 'desk:autoradio', page_kind: 'paper', daypart: 'any', title: 'Autopaper' });
    expect(v).toEqual({ text: 'Summarize the harbour', lineId: 'R1', revision: 'rev-1', source: 'profile', contextKey: 'manual|desk:autoradio|paper|any' });
    expect(files.has(REPROMPT_CACHE_FILE)).toBe(true);
  });

  test('R2 an empty candidate is deliberately empty, never replaced by a hard-coded sentence', async () => {
    const net = netOf(() => ({ text: '', lineId: 'R2', revision: 'rev-2', contextKey: 'manual|desk:autoradio|paper|any' }));
    const v = await repromptView({ signedIn: true, mode: 'manual', target: 'desk:autoradio', pageKind: 'paper', daypart: 'any' }, storage, net);
    expect(v).toMatchObject({ text: '', lineId: 'R2', source: 'profile' });
    expect(v.text).toBe('');
  });

  test('R3 offline falls back to the cached line for that exact context, else empty; other contexts are empty', async () => {
    const online = netOf(() => ({ text: 'What changed on this page?', lineId: 'R1', revision: 'rev-1' }));
    await repromptView({ signedIn: true, mode: 'manual', target: 'desk:autoradio', pageKind: 'paper', daypart: 'any' }, storage, online);
    const offline: RepromptNet = { authed: async () => { throw new Error('offline'); } };
    const hit = await repromptView({ signedIn: true, mode: 'manual', target: 'desk:autoradio', pageKind: 'paper', daypart: 'any' }, storage, offline);
    expect(hit).toMatchObject({ text: 'What changed on this page?', lineId: 'R1', revision: 'rev-1', source: 'cache', contextKey: 'manual|desk:autoradio|paper|any' });
    const other = await repromptView({ signedIn: true, mode: 'manual', target: 'desk:research', pageKind: 'story', daypart: 'any' }, storage, offline);
    expect(other).toMatchObject({ text: '', source: 'none', contextKey: 'manual|desk:research|story|any' });
    // A fresh memory (cold launch) reads the file back.
    forgetReprompt();
    const cold = await repromptView({ signedIn: true, mode: 'manual', target: 'desk:autoradio', pageKind: 'paper', daypart: 'any' }, storage, offline);
    expect(cold).toMatchObject({ text: 'What changed on this page?', source: 'cache' });
  });

  test('R4 signed out asks nothing and returns empty; text is bounded to 80 UTF-8 bytes with controls stripped', async () => {
    let called = 0;
    const net = netOf(() => { called += 1; return { text: 'x' }; });
    const out = await repromptView({ signedIn: false, mode: 'manual', target: 'desk:autoradio', pageKind: 'paper', daypart: 'any' }, storage, net);
    expect(out).toEqual({ text: '', lineId: '', revision: '', source: 'none', contextKey: 'manual|desk:autoradio|paper|any' });
    expect(called).toBe(0);
    expect(clipReprompt('line one\nline\t two')).toBe('line one line two');
    expect(clipReprompt('')).toBe('');
    const long = clipReprompt('é'.repeat(60));
    expect(new TextEncoder().encode(long).length).toBeLessThanOrEqual(REPROMPT_TEXT_MAX);
    expect(long.length).toBe(40); // é is 2 bytes
    expect(repromptContextKey({ mode: 'voice', target: 'desk:texture', pageKind: 'texture', daypart: 'morning' })).toBe('voice|desk:texture|texture|morning');
  });

  test('R5 cache is bounded to 64 entries and sign-out wipes the file', async () => {
    for (let i = 0; i < REPROMPT_CACHE_LIMIT + 4; i++) {
      const net = netOf(() => ({ text: `line ${i}`, lineId: `R${i}`, revision: 'r' }));
      await repromptView({ signedIn: true, mode: 'manual', target: `desk:d${i}`, pageKind: 'paper', daypart: 'any', title: `T${i}` }, storage, net);
    }
    const stored = JSON.parse(new TextDecoder().decode(files.get(REPROMPT_CACHE_FILE)!)) as unknown[];
    expect(stored.length).toBe(REPROMPT_CACHE_LIMIT);
    await wipeReprompt(storage);
    expect(files.has(REPROMPT_CACHE_FILE)).toBe(false);
    // a new account generation starts empty
    nextGeneration();
    const offline: RepromptNet = { authed: async () => { throw new Error('offline'); } };
    expect((await repromptView({ signedIn: true, mode: 'manual', target: 'desk:autoradio', pageKind: 'paper', daypart: 'any' }, undefined, offline)).text).toBe('');
  });
});
