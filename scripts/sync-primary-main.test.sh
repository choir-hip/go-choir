#!/usr/bin/env bash
# Selftest for scripts/sync-primary-main: verifies clean ff-only sync, dirty
# preservation, off-main preservation, and diverged-main safety.
set -euo pipefail

SCRIPT="$(cd "$(dirname "$0")" && pwd)/sync-primary-main"
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

git init -q --bare "$TMP/origin.git"
git init -q -b main "$TMP/primary"
git -C "$TMP/primary" config user.email test@example.com
git -C "$TMP/primary" config user.name Test
echo "v1" > "$TMP/primary/f.txt"
git -C "$TMP/primary" add f.txt
git -C "$TMP/primary" commit -q -m "c1"
git -C "$TMP/primary" remote add origin "$TMP/origin.git"
git -C "$TMP/primary" push -q -u origin main

# Advance origin/main from a separate lane clone.
git clone -q "$TMP/origin.git" "$TMP/lane"
git -C "$TMP/lane" config user.email test@example.com
git -C "$TMP/lane" config user.name Test
echo "v2" > "$TMP/lane/f.txt"
git -C "$TMP/lane" commit -q -am "c2"
git -C "$TMP/lane" push -q origin main
C2=$(git -C "$TMP/lane" rev-parse HEAD)

# 1. Clean primary on main fast-forwards to origin/main.
OUT=$("$SCRIPT" "$TMP/primary")
[ "$(git -C "$TMP/primary" rev-parse HEAD)" = "$C2" ] || { echo "FAIL case 1: did not ff ($OUT)"; exit 1; }
grep -q "fast-forwarded" <<<"$OUT" || { echo "FAIL case 1 output: $OUT"; exit 1; }

# Advance origin/main again.
echo "v3" > "$TMP/lane/f.txt"
git -C "$TMP/lane" commit -q -am "c3"
git -C "$TMP/lane" push -q origin main
C3=$(git -C "$TMP/lane" rev-parse HEAD)

# 2. Dirty primary on main is left untouched.
echo "local-wip" > "$TMP/primary/f.txt"
OUT=$("$SCRIPT" "$TMP/primary")
[ "$(git -C "$TMP/primary" rev-parse HEAD)" = "$C2" ] || { echo "FAIL case 2: moved dirty primary"; exit 1; }
[ "$(cat "$TMP/primary/f.txt")" = "local-wip" ] || { echo "FAIL case 2: clobbered dirty file"; exit 1; }
grep -q "uncommitted changes" <<<"$OUT" || { echo "FAIL case 2 output: $OUT"; exit 1; }
git -C "$TMP/primary" checkout -q -- f.txt

# 3. Off-main branch is left untouched.
git -C "$TMP/primary" checkout -q -b topic
OUT=$("$SCRIPT" "$TMP/primary")
[ "$(git -C "$TMP/primary" branch --show-current)" = "topic" ] || { echo "FAIL case 3: switched branch"; exit 1; }
grep -q "not main" <<<"$OUT" || { echo "FAIL case 3 output: $OUT"; exit 1; }
git -C "$TMP/primary" checkout -q main

# 4. Diverged local main is never reset or merged.
echo "local-commit" > "$TMP/primary/local.txt"
git -C "$TMP/primary" add local.txt
git -C "$TMP/primary" commit -q -m "local"
LOCAL_SHA=$(git -C "$TMP/primary" rev-parse HEAD)
OUT=$("$SCRIPT" "$TMP/primary")
[ "$(git -C "$TMP/primary" rev-parse HEAD)" = "$LOCAL_SHA" ] || { echo "FAIL case 4: altered diverged main"; exit 1; }
grep -q "diverged" <<<"$OUT" || { echo "FAIL case 4 output: $OUT"; exit 1; }

# Clean reset to C2 and confirm --no-fetch works after origin/main was already fetched.
git -C "$TMP/primary" reset -q --hard "$C2"
OUT=$("$SCRIPT" "$TMP/primary" --no-fetch)
[ "$(git -C "$TMP/primary" rev-parse HEAD)" = "$C3" ] || { echo "FAIL case 5: --no-fetch did not ff ($OUT)"; exit 1; }

echo "sync-primary-main.test.sh: all 5 cases passed"
