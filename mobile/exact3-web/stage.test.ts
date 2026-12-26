// Failure list: staging overwrites an existing tree, imports the native release
// manifest, loses member files, or silently accepts an incomplete migration.
import { expect, test } from 'bun:test';
import { mkdtempSync, rmSync, readFileSync, existsSync } from 'node:fs';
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
    expect(src).toContain('mutation deskRemoteWrite as shape SettingsAck refreshes pgs');
    expect(src).toContain('match deskRemoteWrite');
    expect(src).toContain('match dsyncPush');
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
