// Failure list: staging overwrites an existing tree, imports the native release
// manifest, loses member files, or silently accepts an incomplete migration.
import { expect, test } from 'bun:test';
import { mkdtempSync, rmSync, readFileSync, existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { stage } from './stage.ts';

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
