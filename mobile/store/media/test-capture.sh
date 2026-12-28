#!/bin/sh
# Failure list: missing still, failed frame extraction, failed audio recorder,
# or a previous run's take incorrectly produces a successful capture.
# Failure: a retry restores the reader from Exact rather than opening radio.
set -eu
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/mobile/store/media" "$tmp/mobile/scripts" "$tmp/bin"
sed "s|/usr/bin/xcrun|xcrun|g" "$(dirname "$0")/capture-sim.sh" > "$tmp/mobile/store/media/capture-sim.sh"
cd "$tmp"
export PATH="$tmp/bin:$PATH" AR_SIM_NAME=fixture AR_QA_KEYFILE="$tmp/key" TMPDIR="$tmp"
touch key
printf '#!/bin/sh\necho fake\n' > mobile/scripts/sim-device.sh
printf '#!/bin/sh\nexit 0\n' > bin/sleep
printf '#!/bin/sh\n[ "$1" != --sdk ]\n' > bin/xcrun
printf '#!/bin/sh\nexit 1\n' > bin/ffmpeg
cp bin/ffmpeg bin/swiftc
chmod +x bin/* mobile/scripts/sim-device.sh
cat > mobile/scripts/proof-common.sh <<'END'
SCRATCH="$TMPDIR/work"; mkdir -p "$SCRATCH"
DRIVES_FAILED=""; APP=fake; DD=fake
SIM() { echo "$TMPDIR/container"; }
step() {
  case "$1" in
    "tap radio-"*) [ "${GOOD:-}" = yes ] || return 0; [ "${placed:-}" = radio ] || { echo "radio control before navigation"; exit 1; } ;;
  esac
}
wait_() { :; }
place() { placed="$1"; }
run_drive() {
  if [ "${GOOD:-}" = yes ]; then
    [ "${placed:-}" = radio ] || { echo "theme assumes an initial radio page"; exit 1; }
    placed=""
    reset_state
    for dir in "$TMPDIR/container/Library/Caches/exact/fake/agent/default/data" "$TMPDIR/container/Library/Application Support/exact/fake/data"; do
      [ ! -e "$dir/open-pages-shared.json" ] && [ -e "$dir/unrelated" ] || exit 1
    done
    printf image > "$SHOTS/t-$1.png"; fi
  return 0
}
END
printf 'proof_mint() { touch "$SCRATCH/minted.key"; }\nproof_seed() { :; }\nproof_key_cleanup() { :; }\n' > mobile/scripts/proof-key.sh
mkdir -p take/audio; echo previous > take/audio/live.wav
for group in stills themes clips take invalid; do
  if sh mobile/store/media/capture-sim.sh --version 1.2 --cap-dir "$tmp/$group" --only "$group" >"$tmp/log" 2>&1; then
    echo "accepted failed $group"; exit 1
  fi
  grep -q 'capture-sim:' "$tmp/log" || { cat "$tmp/log"; exit 1; }
done
echo "missing stills, themes, clips, audio and invalid selection refused"
grep -qx previous take/audio/live.wav
for d in "$tmp/container/Library/Caches/exact/fake/agent/default/data" "$tmp/container/Library/Application Support/exact/fake/data"; do
  mkdir -p "$d"
  touch "$d/open-pages-shared.json" "$d/unrelated"
done
GOOD=yes sh mobile/store/media/capture-sim.sh --version 1.2 --cap-dir "$tmp/good" --only themes
test "$(ls good/*.png | wc -l)" -eq 3
