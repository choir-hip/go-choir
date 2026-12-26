// Exact Web emits a finite set of CSS rules. Keep conditionals and numeric
// layout live, but give each paint leaf a literal CSS value.
import {readFileSync,readdirSync,writeFileSync} from 'node:fs';
import {join} from 'node:path';
import gzhel from '../themes/gzhel.json';
import rothko from '../themes/rothko.json';

const font:Record<string,string>={fontHead:'ui-serif',fontText:'ui-serif',fontRead:'ui-serif',fontUi:'system-ui',fontAction:'system-ui',fontLabel:'system-ui',fontMono:'ui-monospace'};
const palette = gzhel.colors as Record<string,{light:string;dark:string}>;
const warm = rothko.colors as Record<string,string>;
function paint(ref:string,theme:string,role:string) {
  const colors=palette[role];
  if (theme==="t") return `(t.id == "rothko" ? "${warm[role]}" : "${colors.light}")`;
  if (!colors) return ref;
  return '('+theme+'.id == "rothko" ? "'+warm[role]+'" : ('+theme+'.scheme == "dark" ? "'+colors.dark+'" : "'+colors.light+'"))';
}
const rank=Array.from({length:15},(_,i)=>'f.z == '+i+' ? '+i+' : ').join('')+'15';
function valueEnd(src:string, start:number) {
  let depth=0,quote='';
  for (let i=start;i<src.length;i++) {
    const c=src[i];
    if (quote) {
      if (c==='\\') i++;
      else if (c===quote) quote='';
    } else if (c==='"'||c==='`') quote=c;
    else if (c==='(') depth++;
    else if (c===')') { if (!depth) return i; depth--; }
    else if (!depth && /[\s:,]/.test(c)) return i;
  }
  return src.length;
}
function project(attr:string,v:string) {
  if (attr==='z-index' && v==='f.z') return '('+rank+')';
  if (attr==='font-family') return v.replace(/th\.(font\w+)/g,(_,key)=>JSON.stringify(font[key] ?? 'system-ui'));
  if (attr==='font-style' && v.includes('r.slant')) return '('+v+' == "italic" ? "italic" : "normal")';
  if (attr==='font-weight' && /r\.weight|s\.weight|tx\.weightHeadline/.test(v)) return '('+v+' >= 600 ? 700 : 400)';
  if (attr==='opacity' || attr==='fill-opacity') {
    if (['c.opacity','p.op','th.behindDim3'].includes(v)||v.includes('veilOf('))
      return '('+v+' <= 0 ? 0 : ('+v+' < 0.25 ? 0.15 : ('+v+' < 0.7 ? 0.5 : 1)))';
  }
  if (attr==='clip-path' && v==='g.clip') return '"none"';
  if (attr==='background-image' && v.includes('th.')) return '"none"';
  if (attr==='transition' && !v.startsWith('"')) return '"none"';
  if (attr==='animation' && v.includes('${')) return v.replace(/\$\{[^}]*\}/g,part=>part.includes('stagger')||part.includes('delay')||part.includes('i *')?'0':'320');
  if (['color','fill','stroke','background-color','border-color'].includes(attr)) {
    if (v.includes('underWarm')) return '(body == "#3A070B" ? "#3A070B" : (body == "#560D13" ? "#560D13" : (body == "#27B2AA" ? "#27B2AA" : (body == "#F9FAFD" ? "#F9FAFD" : (body == "#0A1324" ? "#0A1324" : "transparent")))))';
    if (['tone','tint','accent','accent2','body','p.fill','c.fill'].includes(v))
      return '('+v+' == "#3A070B" ? "#3A070B" : ('+v+' == "#F9FAFD" ? "#F9FAFD" : "#7189A8"))';
    return v.replace(/\b(th|t)\.(fg|muted|accent2?|danger|success|onAccent|paper2?|rule|scrim|onScrim)\b/g,paint);
  }
  return v;
}
export function styles(src:string) {
  let out='',last=0;
  const attr=/(?:^|\s)(font-family|font-style|font-weight|color|fill|fill-opacity|opacity|stroke|background-color|border-color|clip-path|background-image|animation|transition|z-index)=/gm;
  for (const m of src.matchAll(attr)) {
    if (m.index<last) continue;
    const start=m.index+m[0].length,end=valueEnd(src,start);
    out+=src.slice(last,start)+project(m[1],src.slice(start,end));last=end;
  }
  return out+src.slice(last);
}

export function webPaint(target:string) {
  for (const file of readdirSync(target).filter(f=>f.endsWith('.contract'))) {
    const path=join(target,file);
    const src=readFileSync(path,'utf8')
      .replace(/^ +(?:status-bar-style|-exact-tint-color)=.*\n/gm,'')
      .replace('action readingScrolled:', 'action readingScrolled(x: number, y: number):')
      .replaceAll('scrolldragstart=readingScrolled','scroll=readingScrolled')
      .replace(/text ("[^"]+") href=("[^"]+")/g,'link $1 href=$2')
      .replaceAll('symbol:sf/chevron.down','symbol:forward-chevron')
      .replace('image (info.address == address ? "symbol:document" : "symbol:sf/hourglass")','image "symbol:document" alt=""')
      .replaceAll('symbol:sf/mic.slash','symbol:microphone')
      .replaceAll('symbol:sf/text.badge.plus','symbol:plus')
      .replace(/^( +image (?:"symbol:[^"]+"|item\.symbol|icon|src)(?: .*?)?)$/gm,(line:string)=>/\b(alt|aria-label)=/.test(line)?line:line+' alt=""')
      .replace(/^( +)box transformDragFor=transformId\n +transformgeometry=fvGeometry\n +transformrelease=fvRelease\n/gm,'$1box\n');
    writeFileSync(path,styles(src));
  }
}
