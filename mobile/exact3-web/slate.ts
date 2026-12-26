import {readFileSync,writeFileSync} from 'node:fs';
import {join} from 'node:path';

// The single-file rewriter cannot resolve DeskFrame imported by a members file.
// Scan balanced arguments, preserving commas in nested calls and comparisons.
export function copies(source:string) {
  let out='', start=0;
  for (const hit of source.matchAll(/DeskFrame\((?!address=)/g)) {
    if (hit.index < start) continue;
    let depth=0, arg=hit.index+hit[0].length;
    const args:string[]=[];
    for (let i=arg;i<source.length;i++) {
      const ch=source[i];
      if (ch==='(') depth++;
      if (ch===')' || ch===',') {
        if (!depth) {
          args.push(source.slice(arg,i).trim());
          arg=i+1;
          if (ch===')') {out+=source.slice(start,hit.index); start=arg;break;}
        } else if (ch===')') depth--;
      }
    }
    const base=args.shift();
    if (!base || !args.length || args.some(a=>!/^\w+=/.test(a))) throw Error('Unexpected DeskFrame copy '+args.join(','));
    out+='('+base+' with { '+args.map(a=>a.replace('=',': ')).join(', ')+' })';
  }
  return out+source.slice(start);
}
export function slate(target:string) {
  for (const name of ['members-deskstage','app','source-field','launcher']) {
    const path=join(target,name+'.contract');
    let s=readFileSync(path,'utf8');
    if (name==='members-deskstage') s=copies(s);
    s=s.replace(/^ +navigation-bar-style=.*\n/m,'').replace(/^( +)key=fieldKey/gm,'$1keydown=fieldKey')
      .replace('gap="clamp(8px, 2.2vh, 18px)"','gap=16');
    writeFileSync(path,s);
  }
}
