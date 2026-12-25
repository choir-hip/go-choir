#!/bin/sh
# The signed Google Play .aab of the production app (news.choir.autoradio, arm64-v8a and armeabi-v7a): archive-store.sh's counterpart. The lead runs this in the build tree
# through the build lock, with the Play upload key:
#   EXACT_KEYSTORE=<keystore> EXACT_KEYSTORE_PASSWORD=... EXACT_KEY_ALIAS=<alias> EXACT_KEY_PASSWORD=... \
#     /usr/bin/lockf -k -t 7200 ~/.cache/autoradio-mac-build.lock mobile/scripts/archive-android-store.sh
# The four variables are never printed. It refuses (plain message, nothing built) unless: no AR_VARIANT/AR_APP_ID/AR_APP_NAME/AR_APP_JSON is set, this is the build tree,
# all four signing variables are set, the keystore is a readable file (Gradle would otherwise sign with the debug key), and ALLOW_NO_MODELS is unset.
#
# MODELS: libautoradio_models.so (llama.cpp) is built for arm64-v8a only, and the arm64 runtime is required and verified here. armeabi-v7a carries no model runtime: on a
# 32-bit device the native-model calls answer NATIVE_MODEL_UNAVAILABLE and the rest of the app runs.
#
# 32-BIT HERMES: the pinned Exact publishes no armv7-linux-androideabi Hermes bundle, and Exact refuses a TypeScript app's armv7 build without one. Name a validated bundle
# directory in HERMES_LEAN_SYS_DIR_armv7_linux_androideabi (exact-env.sh passes it on); the Rust target is also needed (rustup target add armv7-linux-androideabi).
#
# Then, as archive-store.sh: the store staging (stage-app.sh android store), the versionCode (whole minutes since 2026-01-01 00:00 UTC, or one more than
# $OUTDIR/last-build if that is higher; AR_BUILD_NUMBER=<n>, 1 to 999999999, is used as given; every number is CLAIMED by mkdir $OUTDIR/claims/<n> and never given twice),
# and Exact's own bundle command through exact-env.sh:
#   bun exact.mjs android --bundle --abis arm64-v8a,armeabi-v7a --json
# with EXACT_VERSION (app.json "version") and EXACT_BUILD_NUMBER. Last, the produced app-release.aab is copied to $OUTDIR and read back (check-store-aab.py).
# OUTDIR is $AR_ANDROID_STORE_OUT_DIR (default ~/.cache/autoradio-store-android), outside the repo.
set -eu
PATH="/usr/bin:/bin:/usr/sbin:/sbin"
HERE="$(cd "$(dirname "$0")/.." && pwd)"
ABIS=arm64-v8a,armeabi-v7a
no() { echo "archive-android-store: $1" >&2; exit 1; }
[ -z "${AR_VARIANT:-}${AR_APP_ID:-}${AR_APP_NAME:-}" ] || no "the store build is the production app: unset AR_VARIANT, AR_APP_ID and AR_APP_NAME (a development app is never uploaded)"
[ -z "${AR_APP_JSON:-}" ] || no "AR_APP_JSON is set: the store build reads the app's own app.json only; unset it"
"$HERE/scripts/build-tree.sh" is || no "this is not the build tree ($("$HERE/scripts/build-tree.sh" path 2>/dev/null || echo none named)). Push your lane; the lead archives it there."
[ -z "${ALLOW_NO_MODELS:-}" ] || no "ALLOW_NO_MODELS is set: a store bundle without the arm64 voice models is a defect (armeabi-v7a has none by design); unset it"
NL='
'
for V in EXACT_KEYSTORE EXACT_KEYSTORE_PASSWORD EXACT_KEY_ALIAS EXACT_KEY_PASSWORD; do
  eval "VAL=\${$V:-}"
  [ -n "$VAL" ] || no "$V is not set: a store bundle is signed with the Play upload key (all four EXACT_KEY* variables)."
  case "$VAL" in *"$NL"*) no "$V holds a line break." ;; esac
done
unset VAL
[ -f "$EXACT_KEYSTORE" ] && [ -r "$EXACT_KEYSTORE" ] || no "EXACT_KEYSTORE is not a readable file."
_KS="$(cd "$(dirname "$EXACT_KEYSTORE")" && pwd -P)/$(basename "$EXACT_KEYSTORE")"      # Exact resolves it from AutoradioLab/
_KSP="$EXACT_KEYSTORE_PASSWORD"
_KA="$EXACT_KEY_ALIAS"
_KP="$EXACT_KEY_PASSWORD"
unset EXACT_KEYSTORE EXACT_KEYSTORE_PASSWORD EXACT_KEY_ALIAS EXACT_KEY_PASSWORD
ID="$("$HERE/scripts/app-identity.sh" id)" || exit 1
NAME="$("$HERE/scripts/app-identity.sh" name)" || exit 1
VERSION="$("$HERE/scripts/app-identity.sh" version)" || exit 1
# Everything that can fail without compiling fails before a number is claimed.
/usr/bin/python3 -I "$HERE/scripts/check-android-model-runtime.py" || no "the arm64 model runtime is not verified (see above); nothing was built"
OUTDIR="${AR_ANDROID_STORE_OUT_DIR:-$HOME/.cache/autoradio-store-android}"
mkdir -p "$OUTDIR"
OUTDIR="$(cd "$OUTDIR" && pwd -P)"
"$HERE/scripts/stage-app.sh" android store || no "staging the store kind failed (see above); nothing was built"
# The build number: see archive-store.sh, whose rules these are.
LASTF="$OUTDIR/last-build"; LAST=0
if [ -e "$LASTF" ]; then
  LAST="$(cat "$LASTF")"
  case "$LAST" in ''|0?*|*[!0-9]*) no "$LASTF holds no whole number (the last build number given): fix or delete it." ;; esac
  [ "${#LAST}" -le 9 ] || no "$LASTF holds no whole number (the last build number given): fix or delete it."
fi
okbuild() { case "$1" in ''|0*|*[!0-9]*) return 1 ;; esac; [ "${#1}" -le 9 ]; }
CLAIMS="$OUTDIR/claims"; mkdir -p "$CLAIMS"
if [ -n "${AR_BUILD_NUMBER:-}" ]; then
  BUILD="$AR_BUILD_NUMBER"
  okbuild "$BUILD" || no "the build number must be a whole number from 1 to 999999999 (AR_BUILD_NUMBER)."
  mkdir "$CLAIMS/$BUILD" 2>/dev/null || { [ -d "$CLAIMS/$BUILD" ] || no "cannot claim a build number in $CLAIMS (is it writable?)"; no "build number $BUILD was already given by this script (its claim is in $CLAIMS): Google Play takes a versionCode once; give another."; }
else
  BUILD=$(( ($(date -u +%s) - 1767225600) / 60 )); [ "$BUILD" -gt "$LAST" ] || BUILD=$((LAST + 1))
  while :; do
    okbuild "$BUILD" || no "the build number must be a whole number from 1 to 999999999 (the record in $LASTF)."
    mkdir "$CLAIMS/$BUILD" 2>/dev/null && break
    [ -d "$CLAIMS/$BUILD" ] || no "cannot claim a build number in $CLAIMS (is it writable?)"
    BUILD=$((BUILD + 1))
  done
fi
# The record only goes up, under a short lock.
RLOCK="$OUTDIR/last-build.lock"; _w=0
until mkdir "$RLOCK" 2>/dev/null; do _w=$((_w + 1)); [ "$_w" -lt 100 ] || no "$RLOCK is held (another run is recording a number; if none is running, remove that directory)"; sleep 0.1; done
trap 'rmdir "$RLOCK" 2>/dev/null' EXIT INT TERM
CUR=0; [ -e "$LASTF" ] && CUR="$(cat "$LASTF")"
case "$CUR" in ''|*[!0-9]*) CUR=0 ;; esac
if [ "$BUILD" -gt "$CUR" ]; then printf '%s\n' "$BUILD" > "$LASTF.$$" && mv -f "$LASTF.$$" "$LASTF"; fi
rmdir "$RLOCK"; trap - EXIT INT TERM
AAB="$OUTDIR/$(printf '%s' "$NAME" | tr -c 'A-Za-z0-9.\n' '-')-$VERSION-$BUILD.aab"
rm -f "$AAB"
LOG="$OUTDIR/archive-$BUILD.stdout"
echo "archive-android-store: $NAME $ID version $VERSION build $BUILD ($ABIS)"
export EXACT_VERSION="$VERSION" EXACT_BUILD_NUMBER="$BUILD" \
  EXACT_KEYSTORE="$_KS" EXACT_KEYSTORE_PASSWORD="$_KSP" EXACT_KEY_ALIAS="$_KA" EXACT_KEY_PASSWORD="$_KP"
. "$HERE/scripts/exact-env.sh"
set +e
exact_run android --bundle --abis "$ABIS" --json > "$LOG"
RC=$?
set -e
unset EXACT_KEYSTORE EXACT_KEYSTORE_PASSWORD EXACT_KEY_ALIAS EXACT_KEY_PASSWORD _KS _KSP _KA _KP
[ "$RC" -eq 0 ] || { tail -5 "$LOG" >&2; no "Exact's bundle build failed (exit $RC); its log is above on stderr, its JSON line is in $LOG"; }
# Exact's last stdout line names the bundle it wrote and the trust it baked.
BUILT="$(/usr/bin/python3 -I - "$LOG" <<'PY'
import json, sys
def no(m): sys.stderr.write("archive-android-store: " + m + "\n"); sys.exit(1)
try:
    j = json.loads([l for l in open(sys.argv[1]).read().splitlines() if l.strip()][-1])
    path, trust = j["path"], j["trust"]
except (OSError, IndexError, ValueError, KeyError, TypeError): no("Exact printed no JSON result line naming the bundle")
if trust != "production": no("Exact baked %r trust, not production" % (trust,))
if not path.endswith("/app-release.aab"): no("Exact named %r, not app-release.aab" % (path,))
print(path)
PY
)" || exit 1
[ -f "$BUILT" ] || no "Exact reported success but wrote no .aab at the path it named"
cp "$BUILT" "$AAB"
/usr/bin/python3 -I "$HERE/scripts/check-store-aab.py" "$AAB" || { mv -f "$AAB" "$AAB.refused"; no "the bundle failed the check; it was set aside as $AAB.refused"; }
echo "archive-android-store: $AAB  id $ID version $VERSION build $BUILD"
