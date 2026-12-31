// Run against the actual staged roots, including generated themes and sources.
// A shared input filename alone cannot establish host parity.
import {readdirSync,readFileSync} from 'node:fs'
import {join} from 'node:path'
import {strict as assert} from 'node:assert'
const dir=process.argv[2]
const read=(platform,file)=>readFileSync(join(dir,platform,file),'utf8')
const ts=platform=>readdirSync(join(dir,platform)).filter(file=>file.endsWith('.ts')).sort()
const mobile=ts('ios')
assert.deepEqual(ts('android'),mobile,'Android and iOS must stage the same TypeScript modules')
for(const file of mobile) assert.equal(read('ios',file)===read('android',file),true,file+' has separate mobile implementations')
const android=read('android','app.contract')
  .replace(/font "Noto Serif":\n(?:  (?:400|700)(?: italic)? = "assets\/fonts\/NotoSerif-[A-Za-z]+\.ttf"\n){4}\n/,'')
  .replaceAll(String.raw`\"Noto Serif\", `,'')
assert.equal(android===read('ios','app.contract'),true,'iOS and Android differ beyond the bundled serif face')
const web=ts('web')
const delta=[...new Set([...mobile,...web])].sort().filter(f=>!mobile.includes(f)||!web.includes(f)||read('ios',f)!==read('web',f))
console.log(mobile.length+' identical mobile TypeScript files. Web differences: '+delta.join(', '))
const ui=readFileSync(new URL('./app.contract',import.meta.url),'utf8')
for(const [index,line] of ui.split('\n').entries()){
  if(line.includes('page.platform'))console.log((index+1)+' '+line.trim())
}
// Staging may change how URLs are bound and the Settings label face.
// Actions, navigation, data bindings and view controls must stay identical.
const normalize=contract=>contract
  .replace(/source resolveStory\(route: string, tick: number\) -> Resolved:\n  url "https:\/\/choir.news\/api\/platform\/publications\/resolve\?route=\{route\}&retry=\{tick\}"\n  timeout 15000\n\n/,'')
  .replaceAll('  origin serving\n  url "/api/platform/publications/front','  url "https://choir.news/api/platform/publications/front')
  .split('\n').map(line=>line.replace(/class=\(palette_read == .*?Reading0\)\)/g,'').trimEnd()).join('\n')
assert.equal(normalize(read('ios','app.contract'))===normalize(read('web','app.contract')),true,'Web and mobile stage different UI or actions')
