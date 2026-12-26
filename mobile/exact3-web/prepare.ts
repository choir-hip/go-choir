import {readFileSync,readdirSync,writeFileSync,renameSync,copyFileSync} from 'node:fs';
import {join} from 'node:path';

export function prepare(target:string) {
  const read=(file:string)=>readFileSync(join(target,file),'utf8');
  const write=(file:string,data:string)=>writeFileSync(join(target,file),data);
  const interfaces=join(import.meta.dir,'../exact-package');
  const shapes = new Map<string,Record<string,string>>();
  const defaults = new Map<string,unknown>();
  const native = new Set<string>();
  for (const file of ['exact.json']) {
    const spec=JSON.parse(readFileSync(join(interfaces,file),'utf8'));
    for (const name of Object.keys(spec.shapes)) shapes.set(name,spec.shapes[name]);
    for (const op of spec.names) {
      native.add(op.source ?? op.send);
      if (op.substitute) defaults.set(op.source,op.substitute.default);
    }
  }
  const types=[...shapes].map(([name,fields])=>'shape '+name+'\n'+Object.entries(fields).map(([k,t])=>'  '+k+': '+t).join('\n'));
  write('choir-types.contract',types.join('\n\n')+'\n');
  renameSync(join(target,'app.ts'),join(target,'domain.ts'));
  copyFileSync(join(import.meta.dir,'browser.ts'),join(target,'browser.ts'));
  copyFileSync(join(import.meta.dir,'../android-model-runtime.json'),join(target,'android-model-runtime.json'));
  for (const file of readdirSync(target)) {
    if (file.endsWith('.contract')) {
      write(file,read(file).replace(/^use (.+?) from "@choir\/autoradio".*$/gm,(_,names:string)=>{
        const fields=names.split(/,\s*/).filter(n=>shapes.has(n));
        return fields.length ? 'use '+fields.join(', ')+' from "./choir-types.contract"' : '';
      }).replace(/((?:resource|send) \w+ = \w+\()\w+=(.*)$/gm, (_,start,rest)=>start+rest.replace(/, (aim|id)=/g,', '))
        .replace(/^( +)simplex-view phase=.*$/m,'$1BarMark()')
        .replace(/web-page page=(\S+) message=webMsg/g,'iframe src=$1 sandbox="allow-scripts allow-forms allow-popups"')
        .replace(' atoms="citation" atompress=mdPress','')
        .replaceAll(' -exact-exit-animation=(th.reducedMotion ? "none" : "launchFadeOut 220ms ease-out both")','')
        .replace(', launchFadeOut from', ' from')
        .replace('testId="field-strokes"', 'testId="field-strokes" opacity=0.08')
        .replace('"assets/brush/dark.png")) alt=""','"assets/brush/dark.png")) alt="" opacity=0.08')
        .replaceAll('symbol:skip-next-fill','symbol:forward-chevron')
        .replace(/^( +)(column .*?testId="(?:reader|paper)-content") press=readingToggle(.*(?:\n +animation=.*)?)$/gm,
          '$1$2$3\n$1  button "Reading mode" press=readingToggle appearance="none" align-self="flex-end" padding="6px 14px" color=th.muted')
        .replaceAll('sandbox="allow-scripts allow-same-origin allow-forms allow-popups"', 'sandbox="allow-scripts allow-forms"')
        .replaceAll(' allow-popups"', '"')
        .replace(' testId="doc-frame"',' sandbox="" testId="doc-frame"')
        .replace(/iframe src=(ytVideo.embedUrl|rp.videoEmbedUrl) /g,'iframe src=$1 sandbox="allow-scripts allow-same-origin" ')
        .replace('`pageOut ${th.motionFastMs}ms ease-in both`','"pageOut 120ms ease-in both"')
        .replace('role="dialog"','role="dialog" aria-label="Voice consent"')
        .replace(' -exact-hit-slop="6px"', '')
        .replace('exactPage() as shape HostPage else empty()', 'exactPage() as shape HostPage')
        .replace('exactTime() as shape SettingsTime else empty()', 'exactTime() as shape SettingsTime')
        .replace(' hatch="youtube"',''));
    } else if (file.endsWith('.ts')) {
      const src=read(file).replaceAll("from './app.contract.d.ts'", "from './domain-types.ts'").replaceAll("from './app.ts'","from './domain.ts'")
        .replaceAll("from '@choir/autoradio'","from './platform.ts'")
        .replace("import { credentials } from '@exact/passkeys';","import { webCredentials } from './browser.ts';\nconst credentials = webCredentials();")
        .replace('../android-model-runtime.json','./android-model-runtime.json');
      write(file,src);
    }
  }
  for (const [file,id] of [['reader','reader-web-frame'],['queue','bar-web-frame']]) {
    const lines=read(file+'.contract').split('\n').filter(line=>line.includes('testId="'+id+'"'));
    if (lines.length!==1 || !lines[0].includes('sandbox="allow-scripts allow-forms"')) throw Error('Unsafe frame: '+id);
  }
  for (const file of readdirSync(target).filter(f=>f.endsWith('.contract'))) {
    for (const line of read(file).split('\n')) {
      if (line.includes('allow-same-origin') && !/iframe src=(ytVideo.embedUrl|rp.videoEmbedUrl) /.test(line))
        throw Error('Unexpected same-origin sandbox in '+file);
    }
  }
  if (!read('domain.ts').includes('const credentials = webCredentials();')) throw Error('Missing browser passkeys');
  write('platform.ts',[
    "export async function unavailable(...args: unknown[]):Promise<never> { throw new DOMException('Native operation unavailable on Web','NotSupportedError'); }",
    ...[...native].map(name=>'export const '+name+' = unavailable;'),
  ].join('\n'));
  const sources = read('domain.ts').split('const sources: Sources = {')[1].split('\n};')[0];
  const names = [...sources.matchAll(/^  (\w+):/gm)].map(([,name])=>name);
  write('domain-types.ts',readFileSync(join(import.meta.dir,'domain-types.txt'),'utf8')+
    'type DomainName = '+names.map(name=>JSON.stringify(name)).join(' | ')+';\n');
  const exports = names.map(name =>
    'export const '+name+' = (...args: Args<"'+name+'">) => call("'+name+'",args);');
  for (const [name,value] of defaults) {
    exports.push('export const '+name+' = (...args: unknown[]) => '+(name==='deckState'?'webDeckSnapshot() ?? ':'')+'('+JSON.stringify(value)+');');
  }
  for (const op of native) {
    if (!defaults.has(op) && !names.includes(op)) exports.push('export { '+op+' } from "./platform.ts";');
  }
  write('app.ts',readFileSync(join(import.meta.dir,'entry.txt'),'utf8')+'\n'+exports.join('\n')+'\n');
}
