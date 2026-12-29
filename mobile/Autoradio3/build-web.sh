#!/bin/bash
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
out=${1:?usage: build-web.sh output-directory}
case "$out" in /*) ;; *) out="$PWD/$out";; esac
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
bash "$here/stage-app.sh" "$stage/app" web
"${EXACT3:-exact}" --static-web build "$stage/app" --out "$out"
