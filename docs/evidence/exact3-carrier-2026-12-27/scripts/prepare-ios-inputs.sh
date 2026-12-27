#!/usr/bin/env bash
set -euo pipefail
# Build the exact_sdui_host static library and ExactVectors from the pinned Exact source.
# Env: EXACT_SRC (required), CARRIER_WORK (required)
EXACT_SRC="${EXACT_SRC:?set EXACT_SRC to the pinned Exact 3 checkout}"
WORK="${CARRIER_WORK:?set CARRIER_WORK to a build dir on the same volume}"
OUT="${1:-$WORK/ios-inputs}"
mkdir -p "$OUT"
RUSTUP_TOOLCHAIN="${RUSTUP_TOOLCHAIN:-1.100.1}" cargo rustc --locked \
  --manifest-path "$EXACT_SRC/Cargo.toml" \
  -p exact-sdui-host --release --lib --crate-type staticlib \
  --target aarch64-apple-ios --target-dir "$OUT/rust-target" >/dev/null
SDK="$(xcrun --sdk iphoneos --show-sdk-path)"
xcrun --sdk iphoneos swiftc \
  -parse-as-library -Osize -whole-module-optimization -swift-version 5 \
  -module-name ExactVectors -sdk "$SDK" -target arm64-apple-ios17.0 \
  -emit-library -static -emit-module -emit-module-path "$OUT/ExactVectors.swiftmodule" \
  "$EXACT_SRC/apple/vectors/swift/VectorRecord.swift" \
  "$EXACT_SRC/apple/vectors/swift/VectorView.swift" \
  -o "$OUT/libExactVectors.a"
test -f "$OUT/rust-target/aarch64-apple-ios/release/libexact_sdui_host.a"
echo "iOS static inputs ready in $OUT"
