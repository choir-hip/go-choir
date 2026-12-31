#!/bin/bash
set -euo pipefail
F="$(cd "$(dirname "$0")/.." && pwd)"
X="${EXACT3:?Set EXACT3 to the pinned Exact source tree}"
test "$(git -C "$X" rev-parse HEAD)" = "$(cat "$F/../../../mobile/exact3-web.pin")"
export F X
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
mkdir src
cp "$F/headless/main.rs" src/
sed "s|@EXACT@|$X|g" "$F/headless/Cargo.toml.in" > Cargo.toml
export CARGO_TARGET_DIR="$X/target/choir-rank"
cargo build --quiet --offline
python3 "$F/headless/replay.py"
