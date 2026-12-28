#!/bin/sh
# LEAD-ONLY. Drive the installed app on a slim simulator and capture everything the panels and the films need into --cap-dir:
#   <cap>/radio-stage.png story-sources.png shows.png chat-voice.png reader-blocks.png pip.png imports.png launcher.png   (stills, 1320 x 2868)
#   <cap>/theme-rothko-triad.png theme-rothko-daylight.png theme-gzhel.png                                              (the radio page in each look)
#   <cap>/clips/<live|reader|shows|chat|imports|launcher>/f00001.jpg ...                                                (30 fps frames of silent scripted scenes)
#   <cap>/audio/live.wav                                                                                                (the app's own voice, real time, for the videos)
#
#   AR_SIM_NAME=<your name> mobile/store/media/capture-sim.sh [--cap-dir D] [--version X.Y] [--only stills,themes,clips,take]
#
# Rules it keeps (AGENTS.md): refuses without AR_SIM_NAME and for the stock name (the simulator is slim: sim-device.sh runs sim-slim.sh on a new one); one
# Mac build at a time is the lead's business, this script builds nothing; it signs in with a DISPOSABLE three-hour key minted from the QA key by
# proof-key.sh and revoked by the exit trap; no key, token or scratch file is left in the repository (scratch is a mktemp directory, captures go to --cap-dir,
# default $HOME/.cache/autoradio-store-media/<version>/cap). Run it from the lead's build tree (where the app is installed and setup-exact.sh has run), not from
# a builder lane. NOT RUN in the change that added it: the step ids below come from the .contract files (launcher, radio, reader, chat, podcasts); when the UI
# moves, adjust them here, in one place (STEPS).
set -u
HERE_S="$(cd "$(dirname "$0")" && pwd)"
HERE="$(cd "$HERE_S/../.." && pwd)/scripts"          # mobile/scripts, the proof helpers' name for it
[ -n "${AR_SIM_NAME:-}" ] || { echo "capture-sim: set AR_SIM_NAME to your own simulator's name (a slim simulator is made for it on first use)" >&2; exit 1; }
[ "$AR_SIM_NAME" != autoradio-lab ] || { echo "capture-sim: autoradio-lab is the stock shared simulator; pick another AR_SIM_NAME" >&2; exit 1; }
CAP=""; VERSION=""; ONLY="stills,themes,clips,take"
while [ $# -gt 0 ]; do
  case "$1" in
    --cap-dir) CAP="$2"; shift 2 ;;
    --version) VERSION="$2"; shift 2 ;;
    --only) ONLY="$2"; shift 2 ;;
    -h|--help) sed -n '2,15p' "$0"; exit 0 ;;
    *) echo "capture-sim: unknown argument $1" >&2; exit 2 ;;
  esac
done
refuse() { echo "capture-sim: $*" >&2; exit 1; }
printf '%s\n' "$ONLY" | grep -Eq '^(stills|themes|clips|take)(,(stills|themes|clips|take))*$' || refuse "invalid selection"
[ -n "$VERSION" ] || VERSION="$("$HERE/app-identity.sh" version)" || exit 1
[ -n "$CAP" ] || CAP="$HOME/.cache/autoradio-store-media/$VERSION/cap"
KEYFILE="${AR_QA_KEYFILE:-$HOME/.config/choir-qa/keys/d-e.key}"
[ -r "$KEYFILE" ] || { echo "capture-sim: the QA key file is not readable (AR_QA_KEYFILE)" >&2; exit 1; }
for t in ffmpeg xcrun; do command -v "$t" >/dev/null 2>&1 || { echo "capture-sim: $t not found" >&2; exit 1; }; done
mkdir -p "$CAP/clips" "$CAP/audio"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/capture-sim.XXXXXX")"; SHOTS="$WORK/shots"; mkdir -p "$SHOTS"

EXACT_SIM="$("$HERE/sim-device.sh")" || refuse "simulator setup failed"
[ -n "$EXACT_SIM" ] || refuse "missing simulator"
export EXACT_SIM
unset DEVELOPER_DIR SDKROOT
. "$HERE/proof-common.sh"          # fail, SIM, step, wait_, place, run_drive (sets its own EXIT trap, replaced below)
. "$HERE/proof-key.sh"             # proof_mint, proof_seed, proof_unseed, proof_key_cleanup
cleanup() {
  rc=$?
  for pid in "${RPID:-}" "${APID:-}"; do
    [ -n "$pid" ] || continue
    kill -TERM "$pid" 2>/dev/null
    wait "$pid" 2>/dev/null
  done
  if [ -n "${CONT:-}" ]; then rm -f "$CONT/Documents/proof-key"; fi
  proof_key_cleanup || rc=1
  SIM shutdown "$EXACT_SIM" >/dev/null 2>&1 || rc=1
  rm -rf "$SCRATCH" "$WORK"
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 143' TERM INT HUP
PROOF_KEEP_GOING=1
SEED_NATIVE=1
SIM status_bar "$EXACT_SIM" override --time "9:41" --dataNetwork wifi --wifiMode active --wifiBars 3 --cellularMode active --cellularBars 4 --batteryState charged --batteryLevel 100 >/dev/null 2>&1
SIM privacy "$EXACT_SIM" grant all "$APP" >/dev/null 2>&1

want() { case ",$ONLY," in *",$1,"*) return 0 ;; *) return 1 ;; esac; }

# ---- STEPS: every test id the drives press, with where it is defined ----
S_OPEN_STORY="radio-onair-open"       # radio.contract: the story on air, opens it in the reader
S_LISTEN="reader-listen"              # reader.contract: hear this story
S_READER_BODY="reader-content"        # reader.contract: a tap on the content toggles full-screen reading (line ~540)
S_READER_SCROLL="reader-scroll"
S_BAR_FIELD="bar-field"               # members-bar.contract: barFocus expands the compact bar upward with tools strip
S_BAR_SEND="bar-send"
S_PIP="radio-pip-toggle"              # radio.contract: Show/Close Picture in Picture
S_SHOWS="podcasts"                    # launcher.contract: place-podcasts is Shows (same slot, glyph and id)
S_IMPORTED="imported"                 # launcher.contract: place-imported is Imported documents
S_IMPORT_URL_INPUT="reader-url-input" # imported-docs.contract
S_IMPORT_URL_ADD="reader-url-add"
S_PASTE_TOGGLE="reader-paste-toggle"
STORY_URL="${AR_IMPORT_URL:-https://choir.news}"   # a public page to import; override for a stabler one

reset_state() {
  SIM terminate "$EXACT_SIM" "$APP" >/dev/null 2>&1; sleep 2
  CONT=$(SIM get_app_container "$EXACT_SIM" "$APP" data 2>/dev/null)
  [ -n "$CONT" ] || fail "reset" "no app container (is the app installed?)"
  S="$CONT/Library/Application Support/Autoradio"
  rm -f "$S/open-pages.json" "$S/onboarding.json" "$S/voice-setup.json" "$S/signals.jsonl" "$S/recent-files.json"
  rm -rf "$S/themes" "$CONT"/Library/Application\ Support/exact/*/data/theme-choice.json "$CONT"/Library/Caches/exact/*/agent/*/data/theme-choice.json
  # the native side (voice, the bar's questions) reads its key from the Keychain; a simulator build imports Documents/proof-key at launch
  proof_mint; mkdir -p "$CONT/Documents" && ( umask 077; cp "$SCRATCH/minted.key" "$CONT/Documents/proof-key" ) || refuse "native proof seed failed"
  proof_seed "$CONT"
  for d in "$CONT"/Library/Caches/exact/*/agent/*/data "$CONT"/Library/Application\ Support/exact/*/data; do
    [ -d "$d" ] || continue
    rm -f "$d/open-pages-shared.json" || refuse "cannot reset simulator page selection"
    printf '{"theme":%s,"mode":"%s"}' "$SEED_THEME" "$SEED_MODE" > "$d/theme-choice.json" || refuse "theme seed failed"
    [ -d "$d" ] && printf '%s' '{"offered":true,"editionDone":true}' > "$d/onboarding.json"
  done
}
shot() { step "screenshot $SHOTS/$1.png display"; }
view() { wait_ "${2:-800}"; step tree; shot "$1"; }
drive() { run_drive "$1" "$SEED_MODE" "" --touch platform --scale 3 || refuse "drive $1 failed"; [ -z "$DRIVES_FAILED" ] || refuse "failed drives $DRIVES_FAILED"; }
real() { step "clock +$1 real"; step "clock data"; }
keep() { [ -s "$SHOTS/$1.png" ] && cp "$SHOTS/$1.png" "$CAP/$2.png" && echo "captured $2" || refuse "MISSING: $2 (the drive did not produce $1)"; }
open_front() { step "clock data"; wait_ 6000; real 2000; place radio 2000; step "tap radio-next"; wait_ 1500; step "tap $S_OPEN_STORY"; wait_ 3500; }
set_look() { SEED_THEME="\"$1\""; SEED_MODE="$2"; }

# rec <clip>: record the simulator's screen for the length of the drive, then cut it into 30 fps frames under <cap>/clips/<clip>/
rec() {
  mov="$WORK/$1.mov"; rm -f "$mov"
  DEVELOPER_DIR=$DD /usr/bin/xcrun simctl io "$EXACT_SIM" recordVideo --codec h264 --force "$mov" 2>/dev/null &
  RPID=$!
  drive "clip-$1"
  kill -INT "$RPID" 2>/dev/null
  wait "$RPID" 2>/dev/null; RPID=""
  frames="$WORK/frames-$1"
  mkdir "$frames" || refuse "cannot stage frames"
  ffmpeg -nostdin -xerror -loglevel error -i "$mov" -vf "fps=30,scale=1320:-2" -q:v 2 -start_number 1 "$frames/f%05d.jpg" || refuse "frame extraction failed for $1"
  [ -s "$frames/f00001.jpg" ] || refuse "empty clip $1"
  rm -rf "$CAP/clips/$1" && mv "$frames" "$CAP/clips/$1" || refuse "cannot save clip $1"
}

if want stills; then
  set_look rothko dark
  open_front; step "tap $S_LISTEN"; wait_ 5000; place radio 1500; real 21000; view s-radio-stage 500; drive s-radio
  keep s-radio-stage radio-stage
  step "clock data"; wait_ 6500; place radio 2000; step "tap radio-pip-toggle"; wait_ 2500; view s-pip 500; drive s-pip; keep s-pip pip   # on a simulator the OS window may not show: crop the stage by hand then
  set_look rothko-daylight light
  open_front; real 2500
  for i in 1 2 3; do step "tap $S_READER_SCROLL drag 0 -480"; real 1500; done; view s-story-sources 500; drive s-sources
  keep s-story-sources story-sources
  set_look gzhel light
  open_front; real 2500; step "tap $S_READER_BODY"; wait_ 1200
  for i in 1 2 3 4 5 6; do step "tap $S_READER_SCROLL drag 0 -520"; real 1400; done; view s-reader-blocks 500; drive s-reader   # a story that carries tables, charts or timelines (v2 blocks)
  keep s-reader-blocks reader-blocks
  set_look rothko dark
  step "clock data"; wait_ 6000; place "$S_SHOWS" 3000; view s-shows 800; drive s-shows; keep s-shows shows
  set_look rothko-daylight light
  step "clock data"; wait_ 6000; step "tap $S_BAR_FIELD"; wait_ 1500; step "type $S_BAR_FIELD \"Why is the Fed raising rates?\""; real 1200; step "tap $S_BAR_SEND"; real 18000; view s-chat 500; drive s-chat; keep s-chat chat-voice
  set_look rothko dark
  step "clock data"; wait_ 6000; place "$S_IMPORTED" 3000; real 3000
  step "tap $S_PASTE_TOGGLE"; wait_ 800; view s-imports 800; drive s-imports; keep s-imports imports
  set_look rothko-daylight light
  step "clock data"; wait_ 6000; step "clock settle"; step "tap bar-mark"; wait_ 1500; view s-launcher 800; drive s-launcher; keep s-launcher launcher
fi

if want themes; then
  # the file names the panels expect: theme-rothko-triad, theme-rothko-daylight, theme-gzhel
  for tm in rothko:dark:theme-rothko-triad rothko-daylight:light:theme-rothko-daylight gzhel:light:theme-gzhel; do
    id=${tm%%:*}; rest=${tm#*:}; mode=${rest%%:*}; out=${rest#*:}
    set_look "$id" "$mode"
    step "clock data"; wait_ 6000; place radio 1500; step "tap radio-next"; step "clock +21000 real"; step "clock data"; view "t-$out" 500; drive "$out"
    keep "t-$out" "$out"
  done
fi

if want clips; then
  set_look rothko dark
  step "clock data"; wait_ 6000; place radio 2500; real 2500; rec live
  open_front; real 2500; for i in 1 2 3; do step "tap $S_READER_SCROLL drag 0 -480"; real 1500; done; rec reader
  step "clock data"; wait_ 6000; place "$S_SHOWS" 1200; real 2500; step "tap shows-axis-item-podcasts"; real 3500; rec shows
  step "clock data"; wait_ 6000; step "tap $S_BAR_FIELD"; real 1500; step "type $S_BAR_FIELD \"Why is the Fed raising rates again?\""; real 1800; step "tap $S_BAR_SEND"; real 30000; rec chat
  step "clock data"; wait_ 6000; place "$S_IMPORTED" 2000; real 3000; step "tap $S_PASTE_TOGGLE"; real 1500; step "type reader-paste-body \"Autoradio reads this aloud.\""; real 2000; rec imports
  step "clock data"; wait_ 6000; step "tap bar-mark"; real 3000; rec launcher
fi

# One real-time take with sound (the app's own voice, from the front of the run sheet the drives left): only the launched app's audio by ScreenCaptureKit
# (tools/sysaudio.swift, compiled here into the scratch directory) beside the simulator's screen. The preview and the film lay this voice under the silent scenes.
if want take; then
  DEVELOPER_DIR=$DD /usr/bin/xcrun --sdk macosx swiftc -O -o "$WORK/sysaudio" "$HERE_S/tools/sysaudio.swift" 2>/dev/null || { echo "capture-sim: could not compile sysaudio.swift: no voice take"; exit 1; }
  SECS="${AR_TAKE_SECONDS:-60}"
  set_look rothko dark; reset_state
  SIM status_bar "$EXACT_SIM" override --time "9:41" >/dev/null 2>&1
  launch=$(SIM launch "$EXACT_SIM" "$APP") || refuse "app launch failed"
  app_pid=${launch##* }
  case "$app_pid" in ""|*[!0-9]*) refuse "missing app PID";; esac
  "$WORK/sysaudio" "$WORK/live.wav" "$SECS" "$app_pid" 2>"$WORK/audio.log" &
  APID=$!
  wait "$APID"; result=$?; APID=""
  SIM terminate "$EXACT_SIM" "$APP" >/dev/null 2>&1
  [ "$result" -eq 0 ] && [ -s "$WORK/live.wav" ] || refuse "app audio capture failed"
  ffmpeg -nostdin -xerror -hide_banner -i "$WORK/live.wav" -af astats -f null - 2>"$WORK/stats" || refuse "voice decode failed"
  grep -Eq 'Peak level dB: -?[0-9]' "$WORK/stats" || refuse "silent voice take"
  mv "$WORK/live.wav" "$CAP/audio/live.wav" || refuse "cannot save voice take"
  echo "voice take: $CAP/audio/live.wav (listen to it once before it goes under a video)"
fi

echo "capture-sim: done; captures in $CAP"
[ -z "$DRIVES_FAILED" ] || { echo "capture-sim: drives failed:$DRIVES_FAILED"; exit 1; }
