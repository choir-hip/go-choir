#!/bin/sh
# Download the pinned compact Mesm cast (Heart, Miles, Maeve, Hadley), verify it
# against mobile/scripts/check-mesm-assets.py, generate mesm.bundle.js outside
# the checked root, and stage both into mobile/AutoradioLab/mesm-resources/.
# The checker root is mesm-resources/Mesm/{v3,pv,voices,LICENSE,NOTICE}; the
# generated glue lives outside it in mesm-resources/glue/mesm.bundle.js.
set -eu
HERE="$(cd "$(dirname "$0")/.." && pwd)"
ROOT="$(cd "$HERE/.." && pwd)"
CACHE="${AUTORADIO_MESM_CACHE:-$HOME/.cache/autoradio-mesm/native-v1}"
CHECK="$HERE/scripts/check-mesm-assets.py"
BUNDLE_SRC="$HERE/scripts/mesm-native"
BUN="${BUN:-$HOME/.bun/bin/bun}"
[ -x "$BUN" ] || BUN="$(command -v bun || true)"
[ -n "$BUN" ] || { echo "prepare-mesm-resources: bun not found" >&2; exit 1; }
BASE="${AUTORADIO_MESM_URL:-https://choir.news/mesm-tts}"

# Inputs and pins are shared with the Web adapter: emit path, bytes, sha256, url.
mkdir -p "$CACHE"
ASSETS="$CACHE.assets"
if [ ! -s "$ASSETS" ]; then
  /usr/bin/python3 -I - "$HERE" "$BASE" > "$ASSETS" <<'PY'
import runpy, sys
here, base = sys.argv[1], sys.argv[2]
mod = runpy.run_path(here + "/scripts/check-mesm-assets.py")
for a in mod["compact_assets"]():
    print(f"{a.path}\t{a.bytes}\t{a.sha256}\t{base}/{a.path}")
PY
fi
DEST="$CACHE/Mesm"
need=0
if ! /usr/bin/python3 -I "$CHECK" "$DEST" >/dev/null 2>&1; then need=1; fi
if [ "$need" = 1 ]; then
  rm -rf "$DEST"
  mkdir -p "$DEST"
  while IFS="$(printf '\t')" read -r path bytes sha url; do
    [ -n "$path" ] || continue
    out="$DEST/$path"
    mkdir -p "$(dirname "$out")"
    /usr/bin/curl --retry 3 -fsSL "$url" -o "$out"
  done < "$ASSETS"
  /usr/bin/python3 -I "$CHECK" "$DEST" >/dev/null || {
    echo "prepare-mesm-resources: downloaded compact Mesm assets failed verification" >&2
    exit 1
  }
fi

# Generate the JS glue from the verified publisher modules plus our shim. The
# work copy keeps the generated bundle outside the checked root.
WORK="$(mktemp -d "${TMPDIR:-/tmp}/mesm-bundle.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT
cp -R "$DEST/." "$WORK/"
cp "$BUNDLE_SRC/polyfills.mjs" "$WORK/polyfills.mjs"
cp "$BUNDLE_SRC/native-entry.mjs" "$WORK/native-entry.mjs"
/usr/bin/python3 -I - "$WORK" <<'PY'
import pathlib, sys
root = pathlib.Path(sys.argv[1])
for rel in ["v3/paradee.mjs", "v3/engine/pdn.mjs", "pv/engine/pdn.mjs"]:
    p = root / rel
    s = p.read_text(encoding="utf-8")
    if "import.meta.url" in s:
        p.write_text(s.replace("import.meta.url", "'https://mesm.local/v3/paradee.mjs'"), encoding="utf-8")
PY
(cd "$WORK" && "$BUN" build native-entry.mjs --format=iife --outfile="$WORK/mesm.bundle.js" >/dev/null)

OUT="$HERE/AutoradioLab/mesm-resources"
mkdir -p "$OUT"
rm -rf "$OUT/Mesm" "$OUT/glue"
rm -f "$OUT/mesm.bundle.js"
cp -R "$DEST" "$OUT/Mesm"
mkdir -p "$OUT/glue"
cp "$WORK/mesm.bundle.js" "$OUT/glue/mesm.bundle.js"
/usr/bin/python3 -I "$CHECK" "$OUT/Mesm" >/dev/null
echo "prepare-mesm-resources: compact Mesm cast ready ($(wc -c < "$OUT/glue/mesm.bundle.js") byte bundle)"
