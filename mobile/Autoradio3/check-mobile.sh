#!/bin/bash
# Run under the Mac build lock with the pinned Exact 3 CLI.
# Verifies that Web, iOS and Android share the single app.contract root and
# stage cleanly with local/autoradio-deck and zero host patches.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
EXACT3_BIN="${EXACT3_BIN:-}"
if [ -z "$EXACT3_BIN" ] && [ -n "${EXACT3:-}" ] && [ -x "$EXACT3/target/release/exact" ]; then
  EXACT3_BIN="$EXACT3/target/release/exact"
fi
EXACT3_BIN="${EXACT3_BIN:-exact}"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Enforce the single-source boundary: no secondary app contract or host patches.
test ! -e "$here/mobile.contract"
test ! -e "$here/stage-mobile.sh"
if [ -n "$(find "$here" -name '*.patch' -print -quit)" ]; then
  echo "Unexpected host patch under mobile/Autoradio3" >&2
  exit 1
fi

for target in web ios android; do
  bash "$here/stage-app.sh" "$work/$target" "$target"
  (cd "$work/$target" && "$EXACT3_BIN" check "$target")
done

node "$here/platform-audit.mjs" "$work" >"$work/platform-audit"
head -1 "$work/platform-audit"
bun -e '
  const m = require(process.argv[1]);
  for (const d of ["ipad", "iphone"]) {
    if (!m.host.ios.deviceFamily.includes(d)) throw Error("missing iOS deviceFamily: " + d);
  }
  if (!m.packages.includes("local/autoradio-deck")) throw Error("missing local/autoradio-deck package");
  if ("audio_session" in m) throw Error("native stage must omit audio_session so local/autoradio-deck owns it");
' "$work/ios/app.json"

grep -q 'MesmDeckSynthesizer' "$work/ios/modules/autoradio-deck/apple/Provider.swift"
grep -q 'ClipLocator' "$work/ios/modules/autoradio-deck/apple/Provider.swift"
grep -q 'MesmDeckSynthesizer' "$work/android/modules/autoradio-deck/android/Deck.kt"
grep -q 'ClipLocator' "$work/android/modules/autoradio-deck/android/Deck.kt"
grep -q 'DeckService' "$work/android/android/AndroidManifest.xml"
test -f "$work/ios/assets/mesm/v3/models/v3.pdn"
test -f "$work/ios/assets/mesm-glue/mesm.bundle.js"
test -f "$work/android/assets/mesm/v3/models/v3.pdn"
test -f "$work/android/assets/mesm-glue/mesm.bundle.js"
grep -q 'Noto Serif' "$work/android/app.contract"
if grep -q 'Noto Serif' "$work/ios/app.contract"; then
  echo "Unexpected Noto Serif reference in iOS app.contract" >&2
  exit 1
fi
if grep -q 'Noto Serif' "$work/web/app.contract"; then
  echo "Unexpected Noto Serif reference in Web app.contract" >&2
  exit 1
fi
EXACT3_BIN="$EXACT3_BIN" bash "$here/check-account-http.sh"
for host in ios android; do
  grep -Fq 'source resolveStory(' "$work/$host/app.contract"
  grep -Fq 'https://choir.news/api/platform/publications/resolve?route={route}' "$work/$host/app.contract"
done
grep -Fq 'export async function resolveStory(' "$work/web/app.ts"
