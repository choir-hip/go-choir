#!/bin/bash
# Run under the Mac build lock with the pinned Exact 3 CLI.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
bash "$(dirname "$0")/stage-mobile.sh" "$work/app"
cp "$(dirname "$0")/mobile.test.contract" "$work/app/app.test.contract"
cd "$work/app"
node -e 'const m=require("./app.json");for(const d of ["ipad","iphone"])if(!m.host.ios.deviceFamily.includes(d))throw Error(d)'
# Accessibility still sees covered text. Enforce the foreground stacking
# used by the host reach example, then check actual pixels on devices.
test "$(grep -Ec '(text \(ready|text selected\.|row gap=10).*z-index=1' app.contract)" = 4
grep -q 'navigationKey=.*navigationBar="none"' app.contract
exact check ios
exact check android
# Playback belongs to Exact. The two providers may only render speech.
grep -q 'voice.write(' modules/speech-synthesis/apple/Provider.swift
# A failed writer still needs the live synthesizer to cancel production.
awk '/self.reply = nil/{reply=1} /if success/{success=1}
  /self.voice = nil/ && reply && !success {exit 1}' modules/speech-synthesis/apple/Provider.swift
grep -q 'synthesizeToFile(' modules/speech-synthesis/android/Speech.kt
grep -q 'audio .*ended=finish' app.contract
exact test

# The hostless runner has no media device. In the scratch copy only,
# route taps to the player's actual event handlers to test their effects.
node <<'JS'
const fs = require('node:fs')
const contract = fs.readFileSync('app.contract','utf8')
const audio = contract.split('\n').find(line=>line.trim().startsWith('audio sourceFile '))
const controls = ['play','pause','ended','error'].map(event=>{
  const handler = audio.split(' ').find(s=>s.startsWith(event+'=')).split('=')[1]
  const args = event === 'error' ? '("unavailable")' : ''
  return '        button "'+event+'" press='+handler+args+' testId="report-'+event+'"'
})
fs.writeFileSync('app.contract',contract.replace(audio,audio+'\n'+controls.join('\n')))
JS
cp "$here/transport.test.contract" app.test.contract
node "$here/mobile-reader-tests.mjs" >>app.test.contract
exact test
