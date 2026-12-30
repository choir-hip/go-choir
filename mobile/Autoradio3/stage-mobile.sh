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
const {app,host,audio_session,userInterfaceStyle,background_color}=require(src+'/app.json')
fs.writeFileSync(dst+'/app.json',JSON.stringify({app,host,audio_session,userInterfaceStyle,background_color},null,2))
const contract=fs.readFileSync(src+'/app.contract','utf8')
function declaration(name){
  const start=contract.indexOf('\n'+name)
  const end=contract.indexOf('\n\n',start+1)
  if(start<0||end<0)throw Error(name)
  return contract.slice(start,end)+'\n'
}
const front=declaration('source publicFront()').replace('  origin serving\n  url "/','  url "https://choir.news/')
const types=['type FrontRoute =','type FrontEntity =','type ImageCredit =','type PaperSection =','type FrontFeed ='].map(declaration).join('').replace(/^type Edition = .*$/m,'')
fs.writeFileSync(dst+'/app.contract',fs.readFileSync(src+'/mobile.contract','utf8').replace('// Public feed declarations',types+front))
JS
(cd "$out" && exact module install speech-synthesis)
# The stock module reports idle for both completion and interruption.
# Keep only platform speech callbacks in the provider. Exact owns the queue.
patch -s -f -p1 -d "$out/modules/speech-synthesis" < "$here/speech.patch"
rm "$out/modules/speech-synthesis/web/index.mjs"
bun "$here/mobile-field.ts" "$out/app.contract"
