#!/bin/bash
# Exact resolves within one app root. Both native admission and Web release
# use this same source tree, including the real locator and voice engine.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
stage=${1:?usage: stage-app.sh new-directory}
mkdir "$stage"
cp -R "$here"/{app.json,app.contract,themes} "$stage/"
mkdir "$stage/assets"
cp -R "$here/../AutoradioLab/assets/brush" "$stage/assets/"
bun "$here/theme-data.mjs" "$stage/app.contract"
for source in "$here/surface-${2:-host}.ts" "$here"/{app,desktop,video,launcher,document,library,package-change,listener,desk,computer,publication-route,cut,briefing,shows,session,ask,workspace,write,upload,mail-write}.ts \
              "$here"/../AutoradioLab/{learning-model,skill-model,shows-youtube-model,archive-search,launcher-model,epub,takes-model,choir-desk-v4-model,telemetry-time,telemetry-model,texture-v2,texture-v4-state,texture-scenario,activity-model,paper-model,artwork,texture-body,reader-markdown,imported-model,files-model,mail-model,mail-sanitize,words,passkey-ceremony,xml,podcast-model,podcast-feed,rothko-field,rothko-brush,rothko-dab,slow-host,theme-color,reader-source-text,clip-fingerprint,clip-locator,voice-catalog,mesm-tts}.ts; do
  # Native TypeScript rejects explicit .ts suffixes (TS5097). Limit the
  # rewrite to relative module specifiers, including type re-exports.
  sed -E "s#(from ['\"])(\\.\\./AutoradioLab/|\\./)([a-z0-9-]+)\\.ts(['\"])#\\1./\\3\\4#g" \
    "$source" >"$stage/${source##*/}"
done
cp "$here/tray-${2:-host}.ts" "$stage/tray-host.ts"
cp "$here/account-${2:-host}.ts" "$stage/account-host.ts"
if [[ ${2:-host} == web ]]; then mv "$stage/surface-web.ts" "$stage/surface-host.ts"; fi
cp "$here/upload-${2:-host}.ts" "$stage/upload-host.ts"
sed -E "s#(from ['\"])\\.\\./AutoradioLab/([a-z-]+)\\.ts(['\"])#\\1./\\2\\3#g" "$here/record-${2:-host}.ts" >"$stage/record-host.ts"
bun "$here/policy-data.mjs" "$stage/app.ts"
if [[ ${2:-host} == host ]]; then
  # Native App exports only declared operations. The test helper is
  # called internally by publicationSteps and has no host binding.
  sed 's/^export function previousRevision(/function previousRevision(/' "$stage/app.ts" >"$stage/internal.ts"
  mv "$stage/internal.ts" "$stage/app.ts"
  cp "$here/field-host.ts" "$stage/"
  node "$here/stage-fields.mjs" "$stage"
fi
