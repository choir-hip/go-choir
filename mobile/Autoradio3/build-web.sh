#!/bin/bash
# Exact resolves imports within its app root. Stage the two pure browser
# dependencies from the same checkout without maintaining duplicate sources.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
out=${1:?usage: build-web.sh output-directory}
case "$out" in /*) ;; *) out="$PWD/$out";; esac
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
cp -R "$here"/{app.json,app.contract,assets,themes} "$stage/"
node "$here/theme-data.mjs" "$stage/app.contract"
cp "$here"/../AutoradioLab/{reader-source-text,clip-fingerprint,clip-locator,voice-catalog,mesm-tts}.ts "$stage/"
for file in app cut briefing; do
  sed 's|\.\./AutoradioLab/|./|g' "$here/$file.ts" >"$stage/$file.ts"
done
"${EXACT3:-exact}" --static-web build "$stage" --out "$out"
