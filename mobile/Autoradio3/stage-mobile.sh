#!/bin/bash
# Keep the native source shape, device families and edition size in sync
# with Autoradio3. A standalone app has no serving origin.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
out=${1:?supply a new staging directory}
mkdir "$out"
node - "$here" "$out" <<'JS'
const fs=require('node:fs')
const [src,dst]=process.argv.slice(2)
const {app,modules,host,audio_session,userInterfaceStyle,background_color}=require(src+'/app.json')
fs.writeFileSync(dst+'/app.json',JSON.stringify({app,modules,host,audio_session,userInterfaceStyle,background_color},null,2))
const contract=fs.readFileSync(src+'/app.contract','utf8')
function declaration(name){
  const start=contract.indexOf('\n'+name)
  const end=contract.indexOf('\n\n',start+1)
  if(start<0||end<0)throw Error(name)
  return contract.slice(start,end)+'\n'
}
const source=name=>declaration('source '+name).replace('  origin serving\n  url "/','  url "https://choir.news/')
const types=['type FrontRoute =','type FrontEntity =','type ImageCredit =','type PaperSection =','type FrontFeed =','type ResolvedRoute =','type ResolvedPublication =','type ResolvedVersion =','type RenderBlock =','type ArticleReference ='].map(declaration).join('').replace(/^type Edition = .*$/m,'')
fs.writeFileSync(dst+'/app.contract',fs.readFileSync(src+'/mobile.contract','utf8').replace('// Public feed declarations',types+source('publicFront()')+source('resolveStory(')))
fs.copyFileSync(src+'/publication-route.ts',dst+'/publication-route.ts')
fs.copyFileSync(src+'/mobile-front.ts',dst+'/mobile-front.ts')
fs.writeFileSync(dst+'/app.ts','export {readableRows} from "./mobile-front"\n')
JS
(cd "$out" && exact module install speech-synthesis)
# Register the pinned module as usual, then use file synthesis on both hosts.
cp -R "$here/narration/." "$out/modules/speech-synthesis/"
rm "$out/modules/speech-synthesis/web/index.mjs"
bun "$here/mobile-field.ts" "$out/app.contract"
