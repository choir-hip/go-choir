// Failure list: staging overwrites an existing tree, imports the native release
// manifest, loses member files, or silently accepts an incomplete migration.
import { expect, test } from 'bun:test';
import { createHash } from 'node:crypto';
import { mkdtempSync, rmSync, mkdirSync, writeFileSync, readFileSync, existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { stage } from './stage.ts';

test('staged close paths never resurrect closed frames from desk-frames.json', () => {
  const dir = mkdtempSync(join(tmpdir(), 'choir-close-stage-'));
  try {
    const target = join(dir, 'app');
    stage(target);
    const pages = readFileSync(join(target, 'pages.ts'), 'utf8');
    // Loading saved frames back into the open set restores windows that closed offline.
    expect(pages).not.toContain('if (!pages.some(p=>p.address===frame.address)) openRoute(frame.address)');
    expect(pages).toContain('each frame is restored only when its page is still open');
    const desk = readFileSync(join(target, 'members-deskstage.contract'), 'utf8');
    const close = desk.slice(desk.indexOf('  action deskClose'), desk.indexOf('  action desk', desk.indexOf('  action deskClose') + 20));
    expect(close).toContain('send pcs = pagesClose(address)');
  } finally { rmSync(dir, { recursive: true }); }
});

test('stage only web inputs in a fresh directory', () => {
  const dir = mkdtempSync(join(tmpdir(), 'choir-stage-'));
  const target = join(dir,'app');
  try {
    stage(target);
    const manifest = JSON.parse(readFileSync(join(target,'app.json'),'utf8'));
    // A retained opaque exit can hide an otherwise interactive desktop.
    expect(readFileSync(join(target,'app.contract'),'utf8')).not.toContain('launchFadeOut 220ms');
    expect(readFileSync(join(target,'ground.contract'),'utf8')).toContain('testId="field-strokes" opacity=0.08');
    expect(manifest.modules).toEqual(['app-sources']);
    expect(Object.keys(manifest.host)).toEqual(['web']);
    expect(manifest.host.web.head.some((h:any)=>h.script.text.includes('window.choirWeb='))).toBe(true);
    expect(existsSync(join(target,'members-deskstage.contract'))).toBe(true);
    expect(existsSync(join(target,'modules/apple'))).toBe(false);
    expect(existsSync(join(target,'app.test.contract'))).toBe(false);
    expect(() => stage(target)).toThrow();
  } finally { rmSync(dir,{recursive:true}); }
});

test('one source per dispatcher entry, with browser adapters and real Contract shape imports',()=>{
  const dir = mkdtempSync(join(tmpdir(),'choir-entry-'));
  try {
    const target=join(dir,'app');
    stage(target);
    const read=(name:string)=>readFileSync(join(target,name),'utf8');
    expect(read('app.ts')).toContain('export const radioPageFacts');
    expect(read('app.ts')).toContain('import.meta.storage.fs');
    expect(read('app.ts')).toContain('export async function desktopSave');
    expect(read('app.ts')).toContain('export function playbackVisual');
    // A playback tick must reuse Radio's decoded sheet, potentially a megabyte.
    expect(read('app.ts')).toContain('readSheet(sheet).entries');
    expect(read('radio-page.ts')).toContain('export function readSheet(');
    expect(read('domain.ts')).not.toContain("from '@exact/passkeys'");
    expect(read('pages.contract')).toContain('from "./choir-types.contract"');
    expect(read('members-deskstage.contract')).toContain('desktopSave(deskFrames');
    expect(read('members-deskstage.contract')).toContain('desktopLoad(vp.width');
    expect(read('app.ts')).toContain('desktopSyncRecoveryView');
    expect(read('app.ts')).toContain('desktopSyncDiscardRun');
    expect(read('app.ts')).toContain('desktopSyncReapplyRun');
    expect(read('members-exactsync.contract')).toContain('desktopSyncRecoveryView');
    expect(read('signedout.contract')).toContain('desktop-sync-recovery');
    expect(read('desktop-sync-types.contract')).toContain('shape DesktopSyncNotice');
    expect(read('pages.contract')).toContain('ReaderPage(address=visualAddress');
    expect(read('pages.ts')).toContain('savedDesk.focus');
    expect(read('choir-types.contract')).toContain('shape ReaderDoc');
  } finally { rmSync(dir,{recursive:true}); }
});

test('staged browser entry bundles all reachable shared modules',async()=>{
  const dir=mkdtempSync(join(tmpdir(),'choir-bundle-'));
  try {
    const target=join(dir,'app');
    stage(target);
    const result=await Bun.build({entrypoints:[join(target,'app.ts')],target:'browser'});
    expect(result.success).toBe(true);
    const js=await result.outputs[0].text();
    expect(js).toContain('choirWeb');
    expect(js).toContain('playbackVisual');
  } finally { rmSync(dir,{recursive:true}); }
});

test('browser bundle loads, plays a story, and drops the previous visual on a take', async()=>{
  const dir=mkdtempSync(join(tmpdir(),'choir-playback-'));
  try {
    const target=join(dir,'app');
    stage(target);
    const result=await Bun.build({entrypoints:[join(target,'app.ts')],target:'browser',
      define:{'import.meta.storage.fs':'{}','import.meta.env.API_BASE_URL':'""','import.meta.env.APP_ID':'""'}});
    const path=join(dir,'entry.mjs');
    await Bun.write(path,result.outputs[0]);
    const app=await import(path);
    const sheet=(kind:string)=>JSON.stringify({version:3,on_air:'a',position_seconds:0,master_version:0,sheet_epoch:0,
      entries:[{id:'a',kind,placed_by:'desk',state:'on_air',title:'Title',est_seconds:60,revision:0,text:'Words.'}]});
    const visual=(kind:string)=>app.playbackVisual(sheet(kind),'/pub/texture/a',true,1440,'a',0,0);
    expect(visual('story')).toBe('pub:/pub/texture/a');
    expect(visual('take')).toBe('');
  } finally { rmSync(dir,{recursive:true}); }
});

test('two separately loaded browser bundles share only committed files', async()=>{
  const dir=mkdtempSync(join(tmpdir(),'choir-reload-'));
  const files = new Map<string,ArrayBuffer>();
  const host=globalThis as typeof globalThis & {choirTestFiles?:unknown};
  host.choirTestFiles={
    async readFile(key:string){const value=files.get(key); if (!value) throw Error('absent'); return value;},
    async atomicWriteFile(key:string,bytes:Uint8Array){files.set(key,bytes.slice().buffer);},
    async readdir(){return [];},async rm(key:string){files.delete(key);},
  };
  try {
    const target=join(dir,'app');
    stage(target);
    const result=await Bun.build({entrypoints:[join(target,'app.ts')],target:'browser',
      define:{'import.meta.storage.fs':'globalThis.choirTestFiles','import.meta.env.API_BASE_URL':'""','import.meta.env.APP_ID':'""'}});
    async function load(filename:string) {
      const path=join(dir,filename);
      await Bun.write(path,result.outputs[0]);
      return import(path);
    }
    const first=await load('first.mjs');
    const initial=await first.desktopLoad(1440,900,'signedout');
    const frame={address:'radio:',x:120,y:90,w:540,h:450,z:0};
    expect((await first.desktopSave([frame],frame.address,1440,900,initial.generation)).ok).toBe(true);
    const second=await load('second.mjs');
    const restored=await second.desktopLoad(1440,900,'signedout');
    expect(restored.frames).toEqual([frame]);
    expect(restored.focus).toBe('radio:');
  } finally {delete host.choirTestFiles;rmSync(dir,{recursive:true});}
});

// Failure list: size requests scan all keys per key, or tiling re-ranks
// already dense z values by filtering the frame set for every window.
test('Web size and tile handlers keep list scans out of per-item callbacks',()=>{
  const dir=mkdtempSync(join(tmpdir(),'choir-steps-'));
  try {
    const target=join(dir,'app');
    stage(target);
    const read=(name:string)=>readFileSync(join(target,name+'.contract'),'utf8');
    const ground=read('members-ground');
    expect(ground).toContain('keys.filter(o => groundOf(o, seed)).slice(0 - 5)');
    expect(ground).toContain('keys.filter(k => groundOf(k, seed) == false or keep.includes(k))');
    const tile=read('members-deskstage').match(/fn deskTileOpen[^\n]+\n +(.+)/)?.[1];
    expect(tile).toBe('frames.map((f, i) => DeskFrame(deskTileFrame(f.address, i, frames.length, vw, vh), z=f.z))');
    for (const source of [ground,read('ground'),read('members-deskstage')]) {
      for (const handler of source.matchAll(/^  action (?:sized|groundAsk|deskTile)\b.*(?:\n    .*)*/gm))
        expect(handler[0]).not.toMatch(/\.(?:map|filter)\(.*=>.*\.filter\(/);
    }
  } finally {rmSync(dir,{recursive:true});}
});

// RED review failures: arbitrary frames inherit origin, switching accounts
// keeps a gesture alive, and a retired read authorizes restore or download.
test('untrusted frames are opaque and only YouTube retains origin',()=>{
  const dir=mkdtempSync(join(tmpdir(),'choir-iframe-'));
  try {
    const target=join(dir,'app'); stage(target);
    for (const file of ['reader','queue']) {
      const frame=readFileSync(join(target,file+'.contract'),'utf8').split('\n').find(l=>l.includes('-web-frame"'));
      expect(frame).toContain('sandbox="allow-scripts allow-forms"');
    }
    // Embedded source pages (reader/queue) and local mail originals keep their sandbox in the staged Contract;
    // the doc-frame host also carries sandbox="" here. The relocated /exact3/ preview omits the iframe
    // sandbox only for local app-file PDF blobs because Chromium refuses its PDF viewer in sandboxed frames.
    const docs=readFileSync(join(target,'imported-docs.contract'),'utf8').split('\n').find(l=>l.includes('testId="doc-frame"'));
    expect(docs).toContain('sandbox=""');
    const mail=readFileSync(join(target,'mail.contract'),'utf8').split('\n').find(l=>l.includes('testId="mail-original-frame"'));
    expect(mail).toContain('sandbox=""');
    const app=readFileSync(join(target,'app.ts'),'utf8');
    expect(app).toContain('choirPreviewUrl');
    expect(app).toContain("'application/pdf'");
    expect(app).toContain("throw new DOMException('File is not a PDF','NotSupportedError')");
    expect(app).toContain('head[i] === 0x25');
    expect(app).toContain('onSignOutBegin(clearPreviewUrls)');
    expect(app).toContain("if (gen !== accountGeneration()) throw new DOMException('Account changed','AbortError')");
  } finally {rmSync(dir,{recursive:true});}
});
test('a generation change discards gestures and reseeds focus without resize',()=>{
  const dir=mkdtempSync(join(tmpdir(),'choir-reset-'));
  try {
    const target=join(dir,'app'); stage(target);
    const src=readFileSync(join(target,'members-deskstage.contract'),'utf8');
    expect(src).toContain('desktopGeneration(radioTick, signedOutTick, acs.state, dsyncRev)');
    expect(src).toContain('desktopRemotePush');
    expect(src).toContain('desktopSyncPush(acs.state)');
    expect(src).toContain('deskWriteSeq');
    expect(src).toContain('mutation deskRemoteWrite as shape SettingsAck refreshes pgs, dss');
    expect(src).toContain('match deskRemoteWrite');
    expect(src).toContain('match dsyncPush');
    expect(src).toContain('match dssDiscard');
    expect(src).toContain('match dssReapply');
    expect(readFileSync(join(target,'pages.ts'),'utf8')).toContain('savedDesk.ownerDigest === localOwnerDigest');
    expect(readFileSync(join(target,'app.ts'),'utf8')).toContain('desktopSyncDeltaSeq');
    expect(readFileSync(join(target,'app.ts'),'utf8')).toContain('appliedToken:at');
    expect(readFileSync(join(target,'app.ts'),'utf8')).toContain("String(syncRev || '').split('|')");
    expect(readFileSync(join(target,'app.ts'),'utf8')).toContain('verifiedOwnerDigest()');
    expect(readFileSync(join(target,'app.ts'),'utf8')).toContain('hasPendingDesktopDelta()');
    const reset=src.split('action deskReconcileNow')[1].split('let base =')[0];
    for(const field of ['deskTiled = false','deskMinimized = []','deskMaxAddr = ""','deskMaxSaved = []','deskDragAddr = ""'])
      expect(reset).toContain(field);
    // A named launch (pg.top) must beat the cached desktop's previous focus.
    expect(src).toContain('let want = deskOpenAddrs.includes(pg.top) ? pg.top : (deskOpenAddrs.includes(deskSaved.focus) ? deskSaved.focus : deskTopAddress(base))');
    const restore=src.split('  action deskRestore(address: string)')[1].split('  action deskClose')[0];
    expect(restore).not.toContain('if pg.top != address');
    expect(restore).toContain('focusShownPage(address)');
    expect(src).not.toContain('rair.id, ds.block');
  } finally {rmSync(dir,{recursive:true});}
});
test('picked files support stat and removal, stale restore and download are discarded',async()=>{
  const dir=mkdtempSync(join(tmpdir(),'choir-red-'));
  const host=globalThis as any;
  try {
    const target=join(dir,'app'); stage(target);
    const path=join(target,'app.ts');
    await Bun.write(path,readFileSync(path,'utf8')+"\nexport {storage}; export {nextGeneration,beginSignOut,abortSignOut} from './api.ts';\n");
    const result=await Bun.build({entrypoints:[path],target:'browser',define:{'import.meta.storage.fs':'globalThis.reviewFiles','import.meta.env.API_BASE_URL':'""','import.meta.env.APP_ID':'""'}});
    let change=()=>{};
    host.reviewFiles={async readFile(){change();return new ArrayBuffer(8);}};
    const out=join(dir,'review.mjs');await Bun.write(out,result.outputs[0]);
    const app=await import(out);
    let createdLinks=0;
    const prevDocument=host.document;
    host.document={createElement(){createdLinks++;return {click(){}};}};
    try {
      change=app.nextGeneration;
      const restored=await app.desktopLoad(1440,900,'signedout');
      const saved=await app.saveFile('app:/data/a','a').then(()=>true,()=>false);
      expect({generation:restored.generation,saved,createdLinks}).toEqual({generation:-1,saved:true,createdLinks:0});
    } finally {host.document=prevDocument;}
    change=()=>{};
    const [late]=app.pickFiles([{name:'late',arrayBuffer:async()=>{app.nextGeneration();return new ArrayBuffer(3);}}]);
    await expect(app.storage.fs.readFile(late.path)).rejects.toThrow();
    await app.beginSignOut();
    try {
      const state=await app.desktopLoad(1440,900,'signedout');
      expect(state.generation).toBe(-1);
      expect((await app.desktopSave([],'',1440,900,state.generation)).ok).toBe(false);
    } finally {app.abortSignOut();}
    const [picked]=app.pickFiles([new File(['abc'],'a',{lastModified:123})]);
    expect(await app.storage.fs.stat(picked.path)).toEqual({size:3,modifiedMs:123});
    await app.storage.fs.rm(picked.path);
    await expect(app.storage.fs.readFile(picked.path)).rejects.toThrow();

  } finally {delete host.reviewFiles;rmSync(dir,{recursive:true});}
});

test('a deep-link launch route beats the saved desktop focus while keeping saved windows open',async()=>{
  const dir=mkdtempSync(join(tmpdir(),'choir-deeplink-'));
  const files = new Map<string,ArrayBuffer>();
  const host=globalThis as any;
  const prevWeb=host.choirWeb, prevW=host.innerWidth, prevH=host.innerHeight;
  host.choirDeepFiles={
    async readFile(key:string){const v=files.get(key); if (!v) throw new DOMException('File does not exist','NotFoundError'); return v;},
    async atomicWriteFile(key:string,bytes:Uint8Array){files.set(key,bytes.slice().buffer);},
    async readdir(){return [];}, async rm(key:string){files.delete(key);},
  };
  try {
    const target=join(dir,'app'); stage(target);
    const result=await Bun.build({entrypoints:[join(target,'app.ts')],target:'browser',
      define:{'import.meta.storage.fs':'globalThis.choirDeepFiles','import.meta.env.API_BASE_URL':'""','import.meta.env.APP_ID':'""'}});
    async function load(name:string) { const p=join(dir,name); await Bun.write(p,result.outputs[0]); return import(p); }
    host.innerWidth=1440; host.innerHeight=900;
    host.choirWeb={href:()=>'http://127.0.0.1:4173/',replace:()=>{},push:()=>{},base:()=>'/',onPop:()=>{}};
    const first=await load('a.mjs');
    const init=await first.desktopLoad(1440,900,'signedout');
    const saved=await first.desktopSave([
      {address:'radio:',x:12,y:12,w:500,h:400,z:0},
      {address:'paper:front',x:80,y:60,w:600,h:500,z:1},
    ],'paper:front',1440,900,init.generation);
    expect(saved.ok).toBe(true);
    // Launch a fresh bundle at a deep-linked story URL while saved focus is paper:front.
    host.choirWeb={href:()=>'http://127.0.0.1:4173/pub/texture/deep-story',replace:()=>{},push:()=>{},base:()=>'/',onPop:()=>{}};
    const second=await load('b.mjs');
    const pg=await second.pagesView('','');
    expect(pg.top).toBe('pub:/pub/texture/deep-story');
    expect(pg.rows.map((r:any)=>r.address)).toContain('paper:front');
    expect(pg.rows.map((r:any)=>r.address)).toContain('radio:');
  } finally {
    delete host.choirDeepFiles;
    host.choirWeb=prevWeb; host.innerWidth=prevW; host.innerHeight=prevH;
    rmSync(dir,{recursive:true});
  }
});

test('R9-2B staged runtime: cold 503 tagged cache close+commit is durable, reload does not resurrect, recovery removes window, foreign B files stay identical', () => {
  const dir = mkdtempSync(join(tmpdir(), 'choir-r9-b2-'));
  try {
    const target = join(dir, 'app');
    stage(target);
    const sha = (s: string) => createHash('sha256').update(s).digest('hex');
    const ownerA = `web-cookie:${sha('user:alice')}`;
    const ownerB = `web-cookie:${sha('user:r9-staged-bob')}`;
    const foreignDir = join(dir, 'foreign-b');
    mkdirSync(join(foreignDir, 'fs'), { recursive: true });
    const foreignFiles: Record<string, string> = {
      'app:/data/open-pages-shared.json': JSON.stringify({ ownerDigest: ownerB, pages: [{ address: 'radio:', title: 'Autoradio', opener: '', pinned: false }, { address: 'pub:/pub/texture/b-foreign', title: 'B foreign', opener: 'radio:', pinned: false }], recency: ['radio:', 'pub:/pub/texture/b-foreign'] }),
      'app:/data/desk-frames.json': JSON.stringify({ ownerDigest: ownerB, frames: [{ address: 'radio:', x: 12, y: 12, w: 500, h: 400, z: 0 }, { address: 'pub:/pub/texture/b-foreign', x: 99, y: 88, w: 640, h: 480, z: 1 }], focus: 'radio:' }),
      'app:/data/desk-sync-delta.json': JSON.stringify({ ownerDigest: ownerB, opened: {}, closed: ['pub:/pub/texture/not-ours'], pinned: {}, focused: '', frameOps: {}, stageFocus: null, seq: 7 }),
    };
    const foreignPath = (p: string) => join(foreignDir, 'fs', Buffer.from(p).toString('base64url'));
    for (const [p, v] of Object.entries(foreignFiles)) writeFileSync(foreignPath(p), v);
    const foreignServerFile = join(foreignDir, 'server.json');
    writeFileSync(foreignServerFile, JSON.stringify({ owner_id: 'bob', windows: [{ window_id: 'pub:/pub/texture/b-foreign', app_context: { exact_v: 1, address: 'pub:/pub/texture/b-foreign' } }] }));
    const hashFile = (p: string) => createHash('sha256').update(readFileSync(p)).digest('hex');
    const before = Object.fromEntries([...Object.keys(foreignFiles).map(foreignPath), foreignServerFile].map((p) => [p, hashFile(p)]));

    const phaseScript = join(dir, 'phase.ts');
    const script = [
      "import { createHash } from 'node:crypto';",
      "import { existsSync, mkdirSync, readFileSync, statSync, unlinkSync, writeFileSync } from 'node:fs';",
      "import { dirname, join } from 'node:path';",
      "const [target, phase, scenario, stateDir] = process.argv.slice(2);",
      "const fsDir = join(stateDir, 'fs');",
      "const serverFile = join(stateDir, 'server.json');",
      "mkdirSync(fsDir, { recursive: true });",
      "const enc = new TextEncoder();",
      "const ownerA = 'web-cookie:' + createHash('sha256').update('user:alice').digest('hex');",
      "(globalThis as any).choirWeb = { href: () => 'https://choir.news/exact/', replace: () => {}, push: () => {}, base: () => '/exact/', onPop: () => {} };",
      "(globalThis as any).innerWidth = 1440;",
      "(globalThis as any).innerHeight = 900;",
      "const fp = (p: string) => join(fsDir, Buffer.from(p).toString('base64url'));",
      "const readJson = (p: string) => JSON.parse(readFileSync(p, 'utf8'));",
      "const writeJson = (p: string, v: unknown) => writeFileSync(p, JSON.stringify(v, null, 2));",
      "const readStore = (p: string) => JSON.parse(readFileSync(fp(p), 'utf8'));",
      "const hasStore = (p: string) => existsSync(fp(p));",
      "const storage = { fs: {",
      "  readFile: async (p: string) => { try { const raw = readFileSync(fp(p)); return raw.buffer.slice(raw.byteOffset, raw.byteOffset + raw.byteLength); } catch { throw new DOMException('File does not exist', 'NotFoundError'); } },",
      "  atomicWriteFile: async (p: string, d: Uint8Array) => { const dest = fp(p); mkdirSync(dirname(dest), { recursive: true }); writeFileSync(dest, d); },",
      "  rm: async (p: string) => { try { unlinkSync(fp(p)); } catch {} },",
      "  stat: async (p: string) => { const s = statSync(fp(p)); return { size: s.size, modifiedMs: s.mtimeMs }; },",
      "} };",
      "const exactWin = (address: string, g: any, z: number) => ({ window_id: address, app_id: address.split(':')[0], title: address, geometry: g, mode: 'normal', z_index: z, app_context: { exact_v: 1, address, opener: address === 'radio:' ? '' : 'radio:', pinned: false, has_geometry: true } });",
      "if (phase === 'phase1') {",
      "  writeFileSync(fp('app:/data/open-pages-shared.json'), enc.encode(JSON.stringify({ ownerDigest: ownerA, pages: [{ address: 'radio:', title: 'Autoradio', opener: '', pinned: false }, { address: 'paper:front', title: 'Paper', opener: 'radio:', pinned: false }, { address: 'pub:/pub/texture/background', title: 'Background', opener: 'radio:', pinned: false }], recency: ['radio:', 'pub:/pub/texture/background', 'paper:front'] })));",
      "  writeFileSync(fp('app:/data/desk-frames.json'), enc.encode(JSON.stringify({ ownerDigest: ownerA, frames: [{ address: 'radio:', x: 12, y: 12, w: 500, h: 400, z: 0 }, { address: 'paper:front', x: 100, y: 80, w: 600, h: 460, z: 1 }, { address: 'pub:/pub/texture/background', x: 140, y: 90, w: 520, h: 420, z: 2 }], focus: 'radio:' })));",
      "  writeJson(serverFile, { owner_id: 'alice', desktop_id: 'primary', active_window_id: 'radio:', revision: 'sha256:' + '2'.padStart(64, '0'), windows: [exactWin('radio:', { x: 12, y: 12, width: 500, height: 400 }, 1), exactWin('paper:front', { x: 100, y: 80, width: 600, height: 460 }, 2), exactWin('pub:/pub/texture/background', { x: 140, y: 90, width: 520, height: 420 }, 3)] });",
      "}",
      "let sessionMode = '503'; let online = false;",
      "(globalThis as any).fetch = (async (u: string, init?: any) => {",
      "  const path = new URL(String(u)).pathname;",
      "  if (path === '/auth/session') return sessionMode === '200' ? new Response(JSON.stringify({ authenticated: true, user: { id: 'alice', email: 'alice@example.com' } }), { status: 200 }) : new Response('{\"error\":\"down\"}', { status: 503 });",
      "  if (path === '/api/compute/status') return online ? new Response(JSON.stringify({ computers: [{ computer_id: 'comp-r9', current: true }] }), { status: 200 }) : new Response('{\"error\":\"down\"}', { status: 503 });",
      "  if (path === '/api/desktop/state') {",
      "    if (!online) return new Response('{\"error\":\"down\"}', { status: 503 });",
      "    if (init?.method === 'PUT') {",
      "      const body = JSON.parse(String(init.body));",
      "      const cur = readJson(serverFile);",
      "      if (body.expected_revision !== cur.revision) return new Response('{\"error\":\"desktop state changed; refetch and retry\"}', { status: 409 });",
      "      const next = { ...cur, windows: body.windows, active_window_id: body.active_window_id, revision: 'sha256:' + (parseInt(String(cur.revision).slice(-1), 16) + 1).toString(16).padStart(64, '0') };",
      "      writeJson(serverFile, next);",
      "      return new Response(JSON.stringify({ ok: true, revision: next.revision }), { status: 200 });",
      "    }",
      "    return new Response(JSON.stringify(readJson(serverFile)), { status: 200 });",
      "  }",
      "  return new Response('{}', { status: 404 });",
      "}) as any;",
      "const { DESK_FRAMES_FILE, loadDesktop } = await import(join(target, 'desk-layout.ts'));",
      "const API = await import(join(target, 'api.ts'));",
      "const DS = await import(join(target, 'desktop-sync.ts'));",
      "const { desktopSession } = await import(join(target, 'web-stage.ts'));",
      "const P = await import(join(target, 'pages.ts'));",
      "API.resetSeam(); API.bindNative({ available: false } as any);",
      "const view = { width: 1440, height: 900 };",
      "const snapshot = () => ({ pagesFile: hasStore(P.PAGES_FILE) ? readStore(P.PAGES_FILE) : null, deskFile: hasStore(DESK_FRAMES_FILE) ? readStore(DESK_FRAMES_FILE) : null, deltaFile: hasStore(DS.DESK_SYNC_DELTA_FILE) ? readStore(DS.DESK_SYNC_DELTA_FILE) : null, server: readJson(serverFile) });",
      "let out: any;",
      "if (phase === 'phase1') {",
      "  const session = desktopSession(storage as any);",
      "  const boot = await session.restore(view, true);",
      "  await P.pagesView(storage as any);",
      "  const bootCommit = await session.commit(boot, view, { appliedToken: 1 });",
      "  const keep = boot.frames.filter((f: any) => f.address !== 'pub:/pub/texture/background');",
      "  const stage = { ...boot, frames: keep, floatFrames: keep, focus: 'radio:' };",
      "  const closed = await P.pagesClose(storage as any, 'pub:/pub/texture/background');",
      "  const closedCommit = await session.commit(stage, view, { appliedToken: 1 });",
      "  out = { phase, scenario, bootFrames: boot.frames.map((f: any) => f.address), closeRows: closed.rows.map((r: any) => r.address), closeTop: closed.top, bootCommit, closedCommit, deltaSeq: DS.desktopSyncDeltaSeq(), hasPending: DS.hasPendingDesktopDelta(), snapshot: snapshot() };",
      "} else {",
      "  const offlinePages = await P.pagesView(storage as any);",
      "  const offlineStage = await desktopSession(storage as any).restore(view, true);",
      "  const offline = { rows: offlinePages.rows.map((r: any) => r.address), frames: offlineStage.frames.map((f: any) => f.address), snapshot: snapshot() };",
      "  sessionMode = '200'; online = true;",
      "  const pulled = await P.syncPagesFromServer(storage as any, { allowWebProbe: true, force: true });",
      "  const pushed = await P.syncPagesToServer(storage as any, { allowWebProbe: true });",
      "  const after = { rows: (await P.pagesView(storage as any)).rows.map((r: any) => r.address), deskFrames: (await loadDesktop(storage as any, view)).frames.map((f: any) => f.address), pulled: { ok: pulled.ok }, pushed, snapshot: snapshot() };",
      "  out = { phase, scenario, offline, after };",
      "}",
      "console.log('RESULT ' + JSON.stringify(out));",
    ].join('\n');
    writeFileSync(phaseScript, script);
    const runPhase = (phase: string, scenario: string, stateDir: string) => {
      const r = Bun.spawnSync([process.execPath, phaseScript, target, phase, scenario, stateDir], { stdout: 'pipe', stderr: 'pipe' });
      const stdout = r.stdout.toString();
      const line = stdout.split('\n').find((l) => l.startsWith('RESULT '));
      if (!line) throw new Error(`phase crashed ${phase}/${scenario} exit=${r.exitCode} stdout=${stdout} stderr=${r.stderr.toString()}`);
      return JSON.parse(line.slice('RESULT '.length));
    };
    for (const scenario of ['external', 'desk']) {
      const stateDir = join(dir, 'state-' + scenario);
      const p1 = runPhase('phase1', scenario, stateDir);
      expect(p1.bootFrames).toEqual(expect.arrayContaining(['pub:/pub/texture/background', 'radio:']));
      expect(p1.closeRows).not.toContain('pub:/pub/texture/background');
      expect(p1.closeTop).toBe('radio:');
      expect(p1.closedCommit).toBe(true);
      expect(p1.snapshot.deltaFile).toBeTruthy();
      expect(p1.snapshot.deltaFile.ownerDigest).toBe(ownerA);
      expect(p1.snapshot.deltaFile.closed).toContain('pub:/pub/texture/background');
      expect(p1.snapshot.deskFile.frames.map((f: any) => f.address)).not.toContain('pub:/pub/texture/background');
      expect(p1.snapshot.deskFile.ownerDigest).toBe(ownerA);

      const p2 = runPhase('phase2', scenario, stateDir);
      expect(p2.offline.rows).not.toContain('pub:/pub/texture/background');
      expect(p2.offline.frames).not.toContain('pub:/pub/texture/background');
      expect(p2.after.rows).not.toContain('pub:/pub/texture/background');
      expect(p2.after.deskFrames).not.toContain('pub:/pub/texture/background');
      expect(p2.after.rows).toContain('paper:front');
      expect(p2.after.deskFrames).toContain('paper:front');
      const serverWindows = p2.after.snapshot.server.windows.map((w: any) => w.window_id);
      expect(serverWindows).not.toContain('pub:/pub/texture/background');
      expect(serverWindows).toContain('paper:front');
      expect(p2.after.snapshot.server.revision).not.toBe('sha256:' + '2'.padStart(64, '0'));
    }
    const after = Object.fromEntries([...Object.keys(foreignFiles).map(foreignPath), foreignServerFile].map((p) => [p, hashFile(p)]));
    expect(after).toEqual(before);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test('R9-3B staged overlapping desktopLoad keeps the newest session token so a drag at the newest generation is saved', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'choir-r9-b3-'));
  const files = new Map<string, Uint8Array>();
  const host = globalThis as any;
  const DESK = 'app:/data/choir-desk-frames.json';
  const DELTA = 'app:/data/choir-desk-sync-delta.json';
  const ownerA = 'web-cookie:' + createHash('sha256').update('user:r9-b3').digest('hex');
  const record = (text: string) => {
    const body = new TextEncoder().encode(text);
    const out = new Uint8Array(8 + body.byteLength);
    new DataView(out.buffer).setFloat64(0, Date.now());
    out.set(body, 8);
    return out;
  };
  files.set(DESK, record(JSON.stringify({
    ownerDigest: ownerA,
    frames: [
      { address: 'radio:', x: 12, y: 12, w: 500, h: 400, z: 0 },
      { address: 'paper:front', x: 100, y: 80, w: 600, h: 460, z: 1 },
    ],
    focus: 'radio:',
  })));
  let holdRead = true;
  let releaseRead!: () => void;
  let readStarted!: () => void;
  const readGate = new Promise<void>((r) => { releaseRead = r; });
  const started = new Promise<void>((r) => { readStarted = r; });
  const decode = (b: Uint8Array) => new TextDecoder().decode(b);
  host.choirB3Files = {
    async readFile(key: string) {
      if (key === DESK && holdRead) { holdRead = false; readStarted(); await readGate; }
      const value = files.get(key);
      if (!value) throw new DOMException('File does not exist', 'NotFoundError');
      return value.slice().buffer;
    },
    async atomicWriteFile(key: string, bytes: Uint8Array) { files.set(key, bytes.slice()); },
    async readdir() { return []; },
    async rm(key: string) { files.delete(key); },
  };
  try {
    const target = join(dir, 'app');
    stage(target);
    const result = await Bun.build({ entrypoints: [join(target, 'app.ts')], target: 'browser',
      define: { 'import.meta.storage.fs': 'globalThis.choirB3Files', 'import.meta.env.API_BASE_URL': '""', 'import.meta.env.APP_ID': '""' } });
    expect(result.success).toBe(true);
    const out = join(dir, 'app.mjs');
    await Bun.write(out, result.outputs[0]);
    const app = await import(out);
    const olderP = app.desktopLoad(1440, 900, 'signedout', 0);
    await started;
    const newer = await app.desktopLoad(1440, 900, 'signedout', 2);
    expect(newer.generation).toBe(2);
    expect(newer.frames.map((f: any) => f.address)).toEqual(['radio:', 'paper:front']);
    expect((await app.desktopSave(newer.frames, newer.focus, 1440, 900, newer.generation)).ok).toBe(true);
    releaseRead();
    const older = await olderP;
    // A superseded overlapping load returns the latest applied saved result (not a valid-generation empty desk),
    // so applying the older answer cannot blank the desk or win the session token.
    expect(older.generation).toBe(newer.generation);
    expect(older.frames).toEqual(newer.frames);
    expect(older.focus).toBe(newer.focus);
    expect(older.maximized).toBe('');
    const moved = newer.frames.map((f: any) => f.address === 'radio:' ? { ...f, x: f.x + 40 } : f);
    const drag = await app.desktopSave(moved, newer.focus, 1440, 900, newer.generation);
    expect(drag.ok).toBe(true);
    const rawDelta = files.get(DELTA);
    expect(rawDelta).toBeTruthy();
    const delta = JSON.parse(decode(rawDelta!.subarray(8)));
    expect(delta.ownerDigest).toBe(ownerA);
    const radioOp = delta.frameOps.find(([addr]: [string, any]) => addr === 'radio:');
    expect(radioOp).toBeTruthy();
    expect(radioOp[1].x).toBe(moved.find((f: any) => f.address === 'radio:').x);
  } finally {
    delete host.choirB3Files;
    rmSync(dir, { recursive: true, force: true });
  }
});

test('Web choirPreviewUrl validates PDF bytes before creating a PDF blob', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'choir-preview-url-'));
  const host = globalThis as typeof globalThis & { choirTestFiles?: unknown; choirPreviewUrl?: unknown };
  const files = new Map<string, ArrayBuffer>();
  const record = (bytes: Uint8Array) => { const out = new Uint8Array(8 + bytes.length); out.set(bytes, 8); return out.buffer; };
  host.choirTestFiles = {
    async readFile(key: string) { const v = files.get(key); if (!v) throw new DOMException('absent', 'NotFoundError'); return v; },
    async atomicWriteFile(key: string, bytes: Uint8Array) { files.set(key, record(bytes)); },
    async readdir() { return []; },
    async rm(key: string) { files.delete(key); },
  };
  const created: Blob[] = [];
  let n = 0;
  const origCreate = URL.createObjectURL, origRevoke = URL.revokeObjectURL;
  URL.createObjectURL = (blob: Blob) => { created.push(blob); return `blob:https://choir.news/test-${++n}`; };
  URL.revokeObjectURL = () => {};
  try {
    const target = join(dir, 'app'); stage(target);
    writeFileSync(join(target, 'build-info.gen.ts'), "export const BUILD_INFO = { commit: 'test', dirty: false, committed: '2026-12-27 00:00', buildNumber: '' };\n");
    const result = await Bun.build({ entrypoints: [join(target, 'app.ts')], target: 'browser',
      define: { 'import.meta.storage.fs': 'globalThis.choirTestFiles', 'import.meta.env.API_BASE_URL': '""', 'import.meta.env.APP_ID': '""' } });
    const path = join(dir, 'app.mjs');
    await Bun.write(path, result.outputs[0]);
    await import(path);
    const preview = (src: string) => (host as { choirPreviewUrl: (src: string) => Promise<string> }).choirPreviewUrl(src);
    files.set('app:/cache/choir-good.pdf', record(new TextEncoder().encode('%PDF-1.7\nbody')));
    const good = await preview('app:/cache/good.pdf#page=2');
    expect(good).toBe('blob:https://choir.news/test-1#page=2');
    expect(created[0].type).toBe('application/pdf');
    files.set('app:/cache/choir-bad.pdf', record(new TextEncoder().encode('<html>not a pdf</html>')));
    await expect(preview('app:/cache/bad.pdf')).rejects.toThrow('File is not a PDF');
    expect(created.length).toBe(1);
    files.set('app:/cache/choir-mail.html', record(new TextEncoder().encode('<p>mail</p>')));
    const mail = await preview('app:/cache/mail.html#x');
    expect(mail).toBe('blob:https://choir.news/test-2#x');
    expect(created[1].type.startsWith('text/html')).toBe(true);
  } finally {
    URL.createObjectURL = origCreate; URL.revokeObjectURL = origRevoke;
    delete host.choirTestFiles; delete host.choirPreviewUrl;
    rmSync(dir, { recursive: true });
  }
});
