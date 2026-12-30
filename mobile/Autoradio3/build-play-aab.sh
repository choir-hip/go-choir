#!/bin/bash
# Lead Mac only. Export a Play-signed Android App Bundle (.aab) for
# Autoradio 1 by Choir (news.choir.autoradio) using the pinned Exact 3
# store pipeline (toolchain/mobile_worker.py + exact release android).
# Signing secrets stay outside the checkout in PLAY_UPLOAD_ENV and are
# loaded inside the subshell (never passed on process argv).
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
out=${1:?usage: build-play-aab.sh new-output-directory}
case "$out" in /*) ;; *) out="$PWD/$out";; esac
export EXACT3=${EXACT3:?point EXACT3 at the lead Exact 3 checkout}
EXACT3=$(cd "$EXACT3" && pwd)
test "$(git -C "$EXACT3" rev-parse HEAD)" = "$(cat "$here/../exact3-web.pin")" || {
  echo "Wrong Exact 3 checkout" >&2; exit 1
}
ver=${AUTORADIO_VERSION:-1.3.0}
build=${AUTORADIO_BUILD_NUMBER:-1}
env_file=${PLAY_UPLOAD_ENV:-$HOME/.config/choir/autoradio-upload.env}
test -f "$env_file" || { echo "Missing Play upload env file: $env_file" >&2; exit 1; }

export JAVA_HOME=${JAVA_HOME:-/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home}
export ANDROID_HOME=${ANDROID_HOME:-$HOME/Library/Android/sdk}
export PATH="$EXACT3/target/release:$HOME/.cargo/bin:$JAVA_HOME/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin:$(dirname "$(command -v node)"):$(dirname "$(command -v bun)")"
unset SDKROOT NIX_CFLAGS_COMPILE NIX_LDFLAGS CC CXX CFLAGS CXXFLAGS LDFLAGS
test -x "$EXACT3/target/release/exact"
mkdir "$out"

/usr/bin/lockf -k -t 7200 "$HOME/.cache/autoradio-mac-build.lock" env -i \
  HOME="$HOME" USER="$USER" TMPDIR="${TMPDIR:-/tmp}" \
  JAVA_HOME="$JAVA_HOME" ANDROID_HOME="$ANDROID_HOME" \
  EXACT3="$EXACT3" PATH="$PATH" \
  PLAY_UPLOAD_ENV="$env_file" \
  AUTORADIO_VERSION="$ver" AUTORADIO_BUILD_NUMBER="$build" \
  ${EXACT_TS_TOOLS_DIR:+EXACT_TS_TOOLS_DIR="$EXACT_TS_TOOLS_DIR"} \
  ${XDG_CACHE_HOME:+XDG_CACHE_HOME="$XDG_CACHE_HOME"} \
  ${CARGO_HOME:+CARGO_HOME="$CARGO_HOME"} \
  ${RUSTUP_HOME:+RUSTUP_HOME="$RUSTUP_HOME"} \
  /bin/bash --noprofile --norc -s -- "$here" "$out" <<'BUILD'
set -euo pipefail
here=$1 out=$2
# Load signing credentials inside the locked subshell so passwords never appear
# on env argv and optional EXACT_KEY_PASSWORD is preserved automatically.
# shellcheck disable=SC1090
set -a; source "$PLAY_UPLOAD_ENV"; set +a
: "${EXACT_BUNDLETOOL:?missing EXACT_BUNDLETOOL}"
: "${EXACT_STORE_KEYSTORE:?missing EXACT_STORE_KEYSTORE}"
: "${EXACT_STORE_ALIAS:?missing EXACT_STORE_ALIAS}"
: "${EXACT_STORE_PASSWORD:?missing EXACT_STORE_PASSWORD}"
: "${EXACT_STORE_CERT_SHA256:?missing EXACT_STORE_CERT_SHA256}"

tools=${EXACT_TS_TOOLS_DIR:-${XDG_CACHE_HOME:-$HOME/.cache}/exact/ts-tools}
(cd "$EXACT3" && cargo build --locked --profile host-dev --bin exact-ts-build)
export EXACT_TS_TOOLS_DIR="$out/ts-tools"
mkdir -p "$EXACT_TS_TOOLS_DIR/bin"
ln -s "$EXACT3/target/host-dev/exact-ts-build" "$EXACT_TS_TOOLS_DIR/bin/exact-ts-build"
pair=esbuild-0.28.2-tsc-7.0.2
if [ -d "$tools/$pair" ]; then tools="$tools/$pair"; fi
ln -s "$tools" "$EXACT_TS_TOOLS_DIR/$pair"

AUTORADIO_RELEASE=1 AUTORADIO_APP_ID=news.choir.autoradio \
  AUTORADIO_VERSION="$AUTORADIO_VERSION" AUTORADIO_BUILD_NUMBER="$AUTORADIO_BUILD_NUMBER" \
  bash "$here/stage-app.sh" "$out/app" android

cd "$out/app"
exact check android --json >"$out/check.json"

python3 -B "$EXACT3/toolchain/mobile_worker.py" android "$out/app" \
  --icon "$out/app/assets/app-icon.png" \
  --version "$AUTORADIO_VERSION" \
  --build-number "$AUTORADIO_BUILD_NUMBER" \
  --out "$out/worker-input" >"$out/worker.json"

expect=$(node -p 'JSON.parse(require("node:fs").readFileSync(process.argv[1],"utf8")).expect' "$out/worker.json")
echo "Worker input expect SHA-256: $expect"

exact build android --release --profile play \
  --store-input "$out/worker-input" --expect "$expect" \
  --version "$AUTORADIO_VERSION" --build-number "$AUTORADIO_BUILD_NUMBER" \
  --out "$out/play" --plan --json >"$out/plan.json"

exact release android \
  --store-input "$out/worker-input" --expect "$expect" \
  --json >"$out/inspect.json"

exact release android \
  --store-input "$out/worker-input" --expect "$expect" \
  --version "$AUTORADIO_VERSION" --build-number "$AUTORADIO_BUILD_NUMBER" \
  --out "$out/play" --json >"$out/release.json"

node -e '
  const fs = require("node:fs");
  const inspect = JSON.parse(fs.readFileSync(process.argv[1], "utf8"));
  const istore = inspect?.result?.store;
  if (!istore || istore.ready !== true || !Array.isArray(istore.blockers) || istore.blockers.length !== 0) {
    console.error("Play release inspect not ready:", JSON.stringify(istore));
    process.exit(1);
  }
  const rel = JSON.parse(fs.readFileSync(process.argv[2], "utf8"));
  if (rel?.verdict !== "pass" || rel?.result?.state !== "exported" || rel?.result?.signed !== true || !Array.isArray(rel?.findings) || rel.findings.length !== 0) {
    console.error("Play release export invalid:", JSON.stringify(rel?.result));
    process.exit(1);
  }
  const receipt = JSON.parse(fs.readFileSync(process.argv[3], "utf8"));
  if (receipt.id !== "news.choir.autoradio" || receipt.rehearsal !== false || !receipt.files?.["app.aab"]?.sha256) {
    console.error("Unexpected release receipt:", JSON.stringify(receipt));
    process.exit(1);
  }
  console.log("Verified Play release receipt:", receipt.id, "v" + receipt.version, "build", receipt.build, "aab sha256:", receipt.files["app.aab"].sha256);
' "$out/inspect.json" "$out/release.json" "$out/play/receipt.json"

echo "Signed Play bundle ready: $out/play/app.aab"
ls -lh "$out/play/app.aab" "$out/play/receipt.json"
BUILD
