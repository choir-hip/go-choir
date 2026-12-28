#!/bin/sh
# Use only the verified publisher tree and the checkout's adapter, both at
# staging and when checking the extracted archive. No downloads or signing.
set -eu
# Direct archive checks have no trusted caller environment. Use the release
# user's installed Bun and macOS system tools even outside archive-store.
PATH=/usr/bin:/bin
export PATH
unset CDPATH
HOME="$(/usr/bin/python3 -I -c 'import os,pwd; print(pwd.getpwuid(os.getuid()).pw_dir)')"
export HOME
HERE="$(cd "$(dirname "$0")/.." && pwd)"
DEST=$1
BUNDLE_SRC="$HERE/scripts/mesm-native"
BUN="$HOME/.bun/bin/bun"
[ -x "$BUN" ] || { echo "Mesm rebuild needs Bun in the release user's .bun/bin" >&2; exit 1; }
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
(cd "$WORK" && /usr/bin/env -i HOME="$HOME" PATH="$PATH" "$BUN" build native-entry.mjs --format=iife --outfile="$WORK/mesm.bundle.js" >/dev/null)

cp "$WORK/mesm.bundle.js" "$2"
