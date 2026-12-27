#!/usr/bin/env bash
set -euo pipefail
# Build the Moto release hybrid APK from the bundle's sources.
# Env: EXACT_SRC (required pin), CARRIER_WORK (required), ANDROID_HOME, JAVA_HOME
BUNDLE_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
EXACT_SRC="${EXACT_SRC:?set EXACT_SRC to the pinned Exact 3 checkout}"
WORK="${CARRIER_WORK:?set CARRIER_WORK to a build dir on the same volume}"
test "$(git -C "$EXACT_SRC" rev-parse HEAD)" = f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8
SDK="${ANDROID_HOME:-$HOME/Library/Android/sdk}"
PLATFORM_JAR="$(ls -d "$SDK/platforms"/android-* | sort -V | tail -1)/android.jar"
NDK="$(ls -d "$SDK/ndk"/* | sort -V | tail -1)"
HOST_TAG="$(uname -s | tr '[:upper:]' '[:lower:]')-x86_64"
LINKER="$NDK/toolchains/llvm/prebuilt/$HOST_TAG/bin/aarch64-linux-android35-clang"
APP="$WORK/carrier-android-app"
AAR="$WORK/carrier-android-aar"
PATCHED="$WORK/carrier-android-patched"
OUT="$WORK/carrier-android-out"
rm -rf "$APP" "$AAR" "$PATCHED" "$OUT"
cp -R "$BUNDLE_ROOT/source/app" "$APP"
cp "$BUNDLE_ROOT/source/app/app-android.json" "$APP/app.json"
mkdir -p "$PATCHED/sdui/android" "$AAR/classes" "$AAR/patch-classes" "$AAR/aar/jni/arm64-v8a"
cp "$EXACT_SRC/sdui/android/ExactSduiTreeView.java" "$PATCHED/sdui/android/ExactSduiTreeView.java"
patch -p1 -d "$PATCHED" < "$BUNDLE_ROOT/source/renderer/android-ExactSduiTreeView.patch"
# Build the upstream demo classes, then replace the tree class with the isolated label diff.
javac --release 11 -classpath "$PLATFORM_JAR" -d "$AAR/classes" \
  "$EXACT_SRC/apps/sdui-demo/android/ExactSduiBridge.java" \
  "$EXACT_SRC/sdui/android/ExactSduiTreeView.java" \
  "$EXACT_SRC/apps/sdui-demo/android/VectorChartView.java"
( cd "$AAR/classes" && jar cf "$AAR/classes.jar" dev/exact/sdui dev/exact/suidemo/VectorChartView*.class )
javac -source 17 -target 17 -classpath "$PLATFORM_JAR:$AAR/classes.jar" \
  -d "$AAR/patch-classes" "$PATCHED/sdui/android/ExactSduiTreeView.java"
( cd "$AAR/patch-classes" && jar uf "$AAR/classes.jar" -C . dev )
( cd "$EXACT_SRC" && CARGO_TARGET_AARCH64_LINUX_ANDROID_LINKER="$LINKER" \
  CARGO_TARGET_DIR="$AAR/rust-target" \
  cargo rustc --locked -p exact-sdui-host --release --example sdui_android \
  --target aarch64-linux-android --target-dir "$AAR/rust-target" \
  -- -C link-arg=-Wl,-z,max-page-size=16384 -C link-arg=-Wl,-soname,libsdui_android.so >/dev/null )
cp "$AAR/rust-target/aarch64-linux-android/release/examples/libsdui_android.so" "$AAR/aar/jni/arm64-v8a/"
cp "$AAR/classes.jar" "$AAR/aar/classes.jar"
cat > "$AAR/aar/AndroidManifest.xml" <<'XML'
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="dev.exact.sdui"><uses-sdk android:minSdkVersion="26"/></manifest>
XML
( cd "$AAR/aar" && zip -qr "$AAR/widget.aar" AndroidManifest.xml classes.jar jni )
cp "$AAR/widget.aar" "$APP/modules/item-entry/android/widget.aar"
( cd "$EXACT_SRC" && sh android/hybrid/build.sh "$APP" --out "$OUT/app.apk" --profile release --core --steps )
echo "apk $(shasum -a 256 "$OUT/app.apk" | awk '{print $1}')"
echo "expected apk d9740492414612a3e79886e0c696b6a39132ea934b33bd8e1f5661d7d52868a5"
