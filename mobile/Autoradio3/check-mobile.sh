#!/bin/bash
# Run under the Mac build lock with the pinned Exact 3 CLI.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
bash "$(dirname "$0")/stage-mobile.sh" "$work/app"
cp "$(dirname "$0")/mobile.test.contract" "$work/app/app.test.contract"
cd "$work/app"
node -e 'const m=require("./app.json");for(const d of ["ipad","iphone"])if(!m.host.ios.deviceFamily.includes(d))throw Error(d)'
exact check ios
exact check android
# A cancel/error must never enter the successful completion branch.
grep -q 'onError(id: String) = end(id, false)' modules/speech-synthesis/android/Speech.kt
grep -q 'onDone(id: String) = end(id, true)' modules/speech-synthesis/android/Speech.kt
grep -q 'deliver(utterance, completed: false)' modules/speech-synthesis/apple/Provider.swift
grep -q 'deliver(utterance, completed: true)' modules/speech-synthesis/apple/Provider.swift
if grep -Eq 'onRangeStart|willSpeakRange' modules/speech-synthesis/{apple/Provider.swift,android/Speech.kt}; then exit 1; fi
exact test
