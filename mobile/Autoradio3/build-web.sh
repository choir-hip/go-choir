#!/bin/bash
# Exact resolves imports within its app root. Stage the two pure browser
# dependencies from the same checkout without maintaining duplicate sources.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
out=${1:?usage: build-web.sh output-directory}
case "$out" in /*) ;; *) out="$PWD/$out";; esac
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
cp -R "$here"/{app.ts,app.json,app.contract,assets,themes} "$stage/"
cp "$here"/../AutoradioLab/{clip-fingerprint,clip-locator}.ts "$stage/"
sed 's|\.\./AutoradioLab/|./|g' "$here/cut.ts" >"$stage/cut.ts"
"${EXACT3:-exact}" --static-web build "$stage" --out "$out"
