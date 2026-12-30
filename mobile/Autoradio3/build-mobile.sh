#!/bin/bash
# Lead Mac only. Use the same pinned Exact tree for the module generator,
# standalone simulator host and Android hybrid renderer. No store signing.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
host=${1:?usage: build-mobile.sh simulator|android new-output-directory}
case "$host" in simulator|android) ;; *) echo "expected simulator or android" >&2; exit 2;; esac
out=${2:?supply a new output directory}
case "$out" in /*) ;; *) out="$PWD/$out";; esac
export EXACT3=${EXACT3:?point EXACT3 at the lead Exact 3 checkout}
EXACT3=$(cd "$EXACT3" && pwd)
test "$(git -C "$EXACT3" rev-parse HEAD)" = "$(cat "$here/../exact3-web.pin")" || {
  echo "Wrong Exact 3 checkout" >&2; exit 1
}
export JAVA_HOME=${JAVA_HOME:-/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home}
export ANDROID_HOME=${ANDROID_HOME:-$HOME/Library/Android/sdk}
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
export PATH="$EXACT3/target/release:$HOME/.cargo/bin:$JAVA_HOME/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin:$(dirname "$(command -v node)"):$(dirname "$(command -v bun)")"
unset SDKROOT NIX_CFLAGS_COMPILE NIX_LDFLAGS CC CXX CFLAGS CXXFLAGS LDFLAGS
test -x "$EXACT3/target/release/exact"
mkdir "$out"
/usr/bin/lockf -k -t 7200 "$HOME/.cache/autoradio-mac-build.lock" /bin/bash -s -- "$here" "$host" "$out" <<'BUILD'
set -euo pipefail
here=$1 host=$2 out=$3
# The standalone Contract compiler needs the same native TS driver that
# exact check embeds. Keep the driver and the installed compiler pair
# together without modifying the shared tool cache.
tools=${EXACT_TS_TOOLS_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/exact/ts-tools}
(cd "$EXACT3" && cargo build --locked --profile host-dev --bin exact-ts-build)
export EXACT_TS_TOOLS_DIR="$out/ts-tools"
mkdir -p "$EXACT_TS_TOOLS_DIR/bin"
ln -s "$EXACT3/target/host-dev/exact-ts-build" "$EXACT_TS_TOOLS_DIR/bin/exact-ts-build"
pair=esbuild-0.28.2-tsc-7.0.2
if [ -d "$tools/$pair" ]; then tools="$tools/$pair"; fi
ln -s "$tools" "$EXACT_TS_TOOLS_DIR/$pair"
bash "$here/stage-mobile.sh" "$out/app"
cd "$out/app"
if [ "$host" = simulator ]; then
  exact check ios --json >"$out/check.json"
  cd "$EXACT3"
  # Only the Apple audio host knows whether a mounted programme was
  # playing when the scene entered background. Leave the pin untouched.
  export EXACT_TOOLCHAIN_ROOT="$out/host"
  # Swift modules embed absolute cache paths. Keep skelios private.
  mkdir -p "$EXACT_TOOLCHAIN_ROOT/apple/video" "$EXACT_TOOLCHAIN_ROOT/target"
  for part in * apple/* apple/video/* target/*; do
    case "$part" in target|target/skelios|apple|apple/video|apple/video/AudioPlayer.swift) continue;; esac
    ln -s "$EXACT3/$part" "$EXACT_TOOLCHAIN_ROOT/$part"
  done
  cp apple/video/AudioPlayer.swift "$EXACT_TOOLCHAIN_ROOT/apple/video/"
  patch -F 0 -s "$EXACT_TOOLCHAIN_ROOT/apple/video/AudioPlayer.swift" < "$here/apple-continuation.patch"
  target/host-dev/exact-apple-tool build simulator core --manifest-id --app "$out/app/app.contract" >"$out/build.json"
  bundle=$(node -p 'require(process.argv[1]).result.bundle' "$out/build.json")
  ditto "$bundle" "$out/Autoradio.app"
else
  exact check android --json >"$out/check.json"
  id=$(node -p 'require("./app.json").app.id')
  cd "$EXACT3"
  # Stage only the host that owns Android audio focus outside the pin.
  # Exact fingerprints the actual Kotlin inputs and verifies the APK.
  export CHOIR_AUDIO_HOST="$out/ExactAudioHost.kt"
  cp android/hybrid/app/src/main/java/exact/android/audio/ExactAudioHost.kt "$CHOIR_AUDIO_HOST"
  patch -F 0 -s "$CHOIR_AUDIO_HOST" < "$here/android-continuation.patch"
  python3 - "$out/build.sh" <<'PY'
from pathlib import Path
import sys
s = Path('android/hybrid/build.sh').read_text()
for old, new in [('root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)', 'root="$EXACT3"'),
                 ('"$host_dir/audio/ExactAudioHost.kt"', '"$CHOIR_AUDIO_HOST"')]:
    if s.count(old) != 1:
        raise SystemExit("Exact Android builder changed")
    s = s.replace(old, new)
Path(sys.argv[1]).write_text(s)
PY
  sh "$out/build.sh" "$out/app" --out "$out/Autoradio.apk" --pkg "$id" --name Autoradio --profile release --core --steps
fi
BUILD
