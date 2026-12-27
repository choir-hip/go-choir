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

OUT="$HERE/AutoradioLab/mesm-resources"
mkdir -p "$OUT"
rm -rf "$OUT/Mesm" "$OUT/glue"
rm -f "$OUT/mesm.bundle.js"
cp -R "$DEST" "$OUT/Mesm"
mkdir -p "$OUT/glue"
/bin/sh "$HERE/scripts/build-mesm-glue.sh" "$OUT/Mesm" "$OUT/glue/mesm.bundle.js"
/usr/bin/python3 -I "$CHECK" "$OUT/Mesm" >/dev/null
echo "prepare-mesm-resources: compact Mesm cast ready ($(wc -c < "$OUT/glue/mesm.bundle.js") byte bundle)"
