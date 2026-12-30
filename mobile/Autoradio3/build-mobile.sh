#!/bin/bash
# Lead Mac only. Build the single shared Exact 3 client (stage-app.sh +
# local/autoradio-deck) against the pinned Exact 3 tree with zero host patches.
# No store signing; use `exact release` for store packages.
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
/usr/bin/lockf -k -t 7200 "$HOME/.cache/autoradio-mac-build.lock" env -i \
  HOME="$HOME" USER="$USER" TMPDIR="${TMPDIR:-/tmp}" \
  JAVA_HOME="$JAVA_HOME" ANDROID_HOME="$ANDROID_HOME" DEVELOPER_DIR="$DEVELOPER_DIR" \
  EXACT3="$EXACT3" PATH="$PATH" \
  ${EXACT_TS_TOOLS_DIR:+EXACT_TS_TOOLS_DIR="$EXACT_TS_TOOLS_DIR"} \
  ${XDG_CACHE_HOME:+XDG_CACHE_HOME="$XDG_CACHE_HOME"} \
  ${CARGO_HOME:+CARGO_HOME="$CARGO_HOME"} \
  ${RUSTUP_HOME:+RUSTUP_HOME="$RUSTUP_HOME"} \
  /bin/bash --noprofile --norc -s -- "$here" "$host" "$out" <<'BUILD'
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
if [ "$host" = simulator ]; then
  bash "$here/stage-app.sh" "$out/app" ios
  cd "$out/app"
  exact check ios --json >"$out/check.json"
  cd "$EXACT3"
  target/host-dev/exact-apple-tool build simulator core --manifest-id --app "$out/app/app.contract" >"$out/build.json"
  bundle=$(node -p 'require(process.argv[1]).result.bundle' "$out/build.json")
  ditto "$bundle" "$out/Autoradio.app"
else
  bash "$here/stage-app.sh" "$out/app" android
  cd "$out/app"
  exact check android --json >"$out/check.json"
  id=$(node -p 'require("./app.json").app.id')
  cd "$EXACT3"
  sh android/hybrid/build.sh "$out/app" --out "$out/Autoradio.apk" --pkg "$id" --name Autoradio --profile release --core --steps
fi
BUILD
