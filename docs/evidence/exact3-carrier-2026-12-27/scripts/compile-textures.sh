#!/usr/bin/env bash
set -euo pipefail
# Compile the three shared Texture sources to X3WD frames at the pinned Exact 3 source.
# Env: EXACT_SRC (required), CARRIER_WORK (required), RUSTUP_TOOLCHAIN (default 1.100.1)
BUNDLE_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
EXACT_SRC="${EXACT_SRC:?set EXACT_SRC to the pinned Exact 3 checkout}"
WORK="${CARRIER_WORK:?set CARRIER_WORK to a build dir on the same volume}"
OUT="${1:-$BUNDLE_ROOT/textures/frames}"
mkdir -p "$WORK/texture-crate/src" "$OUT"
cp "$BUNDLE_ROOT/scripts/frame_compiler.rs" "$WORK/texture-crate/src/main.rs"
cp "$EXACT_SRC/Cargo.lock" "$WORK/texture-crate/Cargo.lock"
cat >"$WORK/texture-crate/Cargo.toml" <<EOF
[package]
name = "carrier-frame-compiler"
version = "0.1.0"
edition = "2021"
[dependencies]
exact-sdui-server = { path = "$EXACT_SRC/sdui/server" }
EOF
( cd "$WORK/texture-crate" && RUSTUP_TOOLCHAIN="${RUSTUP_TOOLCHAIN:-1.100.1}" \
  CARGO_TARGET_DIR="$WORK/texture-target" cargo run --offline -- "$BUNDLE_ROOT/textures" "$OUT" )
