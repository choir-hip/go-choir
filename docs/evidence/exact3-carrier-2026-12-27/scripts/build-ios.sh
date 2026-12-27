#!/usr/bin/env bash
set -euo pipefail
# Build the unsigned iOS release payload from the bundle's sources.
# Env: EXACT_SRC (required pin), CARRIER_WORK (required), PLATFORM_HASH (optional override),
#      IOS_INPUTS (optional prebuilt inputs from prepare-ios-inputs.sh)
BUNDLE_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
EXACT_SRC="${EXACT_SRC:?set EXACT_SRC to the pinned Exact 3 checkout}"
WORK="${CARRIER_WORK:?set CARRIER_WORK to a build dir on the same volume}"
export TMPDIR="${TMPDIR:-$WORK}"
test "$(git -C "$EXACT_SRC" rev-parse HEAD)" = f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8
IOS_INPUTS="${IOS_INPUTS:-$WORK/ios-inputs}"
if [ ! -f "$IOS_INPUTS/libExactVectors.a" ] || [ ! -f "$IOS_INPUTS/rust-target/aarch64-apple-ios/release/libexact_sdui_host.a" ]; then
  CARRIER_WORK="$WORK" "$BUNDLE_ROOT/scripts/prepare-ios-inputs.sh" "$IOS_INPUTS"
fi
APP="$WORK/carrier-ios-app"
PATCHED="$WORK/carrier-ios-patched"
OUT="$WORK/carrier-ios-out"
rm -rf "$APP" "$PATCHED" "$OUT"
cp -R "$BUNDLE_ROOT/source/app" "$APP"
mkdir -p "$PATCHED/sdui/apple" "$PATCHED/sdui/android"
cp "$EXACT_SRC/sdui/apple/ExactSduiTreeView.swift" "$PATCHED/sdui/apple/ExactSduiTreeView.swift"
patch -p1 -d "$PATCHED" < "$BUNDLE_ROOT/source/renderer/apple-ExactSduiTreeView.patch"
f="$APP/modules/item-entry/ios/Frameworks/iphoneos/PortRenderer.framework"
mkdir -p "$f/Headers" "$f/Modules"
xcrun --sdk iphoneos swiftc -parse-as-library -O -whole-module-optimization -swift-version 5 \
  -module-name PortRenderer -sdk "$(xcrun --sdk iphoneos --show-sdk-path)" \
  -target arm64-apple-ios17.0 -import-objc-header "$EXACT_SRC/sdui/include/exact_sdui.h" \
  -I "$IOS_INPUTS" \
  "$EXACT_SRC/sdui/apple/SduiBridge.swift" \
  "$PATCHED/sdui/apple/ExactSduiTreeView.swift" \
  "$BUNDLE_ROOT/source/app/modules/item-entry/ios/Carrier.swift" \
  "$IOS_INPUTS/libExactVectors.a" \
  "$IOS_INPUTS/rust-target/aarch64-apple-ios/release/libexact_sdui_host.a" \
  -framework UIKit -framework Foundation -framework CoreGraphics -framework QuartzCore -framework WebKit \
  -liconv -emit-library -Xlinker -install_name -Xlinker @rpath/PortRenderer.framework/PortRenderer \
  -o "$f/PortRenderer"
cp "$BUNDLE_ROOT/source/app/modules/item-entry/ios/CarrierRenderer.h" "$f/Headers/PortRenderer.h"
echo 'framework module PortRenderer { umbrella header "PortRenderer.h" export * }' >"$f/Modules/module.modulemap"
python3 - "$f" <<'PY'
import plistlib,sys
plistlib.dump(dict(CFBundleIdentifier="news.choir.k26renderer",CFBundleExecutable="PortRenderer",CFBundleName="PortRenderer",CFBundlePackageType="FMWK",CFBundleVersion="1",CFBundleShortVersionString="1.0",CFBundleSupportedPlatforms=["iPhoneOS"],MinimumOSVersion="17.0"),open(sys.argv[1]+"/Info.plist","wb"))
PY
test -x "$EXACT_SRC/target/release/exact" || { echo "missing $EXACT_SRC/target/release/exact; build the pinned exact-cli first" >&2; exit 2; }
( cd "$EXACT_SRC" && PATH="$EXACT_SRC/target/release:$PATH" \
  /usr/bin/lockf -k -t 900 "${MAC_BUILD_LOCK:-$HOME/.cache/autoradio-mac-build.lock}" \
  python3 -B toolchain/mobile_worker.py ios-payload "$APP" --rehearsal \
  --version 1.0.3 --build-number 26 --out "$OUT" )
echo "framework $(shasum -a 256 "$f/PortRenderer" | awk '{print $1}')"
echo "ipa $(shasum -a 256 "$OUT/unsigned.ipa" | awk '{print $1}')"
echo "expected framework 3eeabdde17756e153db1c2d98947e5157c06fdc42300c731d02e4c24c48f973f"
echo "expected ipa e270c6912dea261594a3e06adc328873e708cebc07e89155577e127c749d4218"
