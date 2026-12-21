#!/bin/sh
# Compose the two videos from rendered frames with ffmpeg:
#   <out-dir>/video/autoradio-app-preview-886x1920.mp4   App Store preview: 29.5 s, H.264 High, 30 fps, stereo AAC 256 kbps (Apple: 15 to 30 s)
#   <out-dir>/video/autoradio-film-1080x1920.mp4         usage film for the web, social posts and TestFlight: 40 s, same encode
# Both carry Rothko Triad, Rothko Daylight and Gzhel styling and the Simplex mark (film.html). Needs ffmpeg and ffprobe on PATH.
#
#   compose-video.sh [--cap-dir D] [--out-dir D] [--version X.Y] [--fonts-dir D] [--voice-preview A.wav] [--voice-film A.wav] [--skip-render] [--workers N]
#
# Frames come from render-film.mjs (Chromium through Playwright) unless --skip-render. Sound is the app's own voice recorded by capture-sim.sh
# (<cap-dir>/audio/*.wav); with none given the track is silent stereo, so the file still has the audio stream Apple's checker looks for.
# No music is added. Nothing is written inside the repository: the defaults are under $HOME/.cache/autoradio-store-media/<version>.
set -eu
HERE="$(cd "$(dirname "$0")" && pwd)"
VERSION=""; CAP=""; OUT=""; FONTS=""; VPREV=""; VFILM=""; SKIP=""; WORKERS=4
while [ $# -gt 0 ]; do
  case "$1" in
    --cap-dir) CAP="$2"; shift 2 ;;
    --out-dir) OUT="$2"; shift 2 ;;
    --version) VERSION="$2"; shift 2 ;;
    --fonts-dir) FONTS="$2"; shift 2 ;;
    --voice-preview) VPREV="$2"; shift 2 ;;
    --voice-film) VFILM="$2"; shift 2 ;;
    --workers) WORKERS="$2"; shift 2 ;;
    --skip-render) SKIP=1; shift ;;
    -h|--help) sed -n '2,13p' "$0"; exit 0 ;;
    *) echo "compose-video: unknown argument $1" >&2; exit 2 ;;
  esac
done
command -v ffmpeg >/dev/null 2>&1 && command -v ffprobe >/dev/null 2>&1 || { echo "compose-video: ffmpeg and ffprobe are required" >&2; exit 1; }
[ -n "$VERSION" ] || VERSION="$(/usr/bin/python3 -I -c 'import json,sys;print(json.load(open(sys.argv[1]))["version"])' "$HERE/../../AutoradioLab/app.json")"
[ -n "$OUT" ] || OUT="$HOME/.cache/autoradio-store-media/$VERSION"
[ -n "$CAP" ] || CAP="$OUT/cap"
mkdir -p "$OUT/video"
[ -z "$VPREV" ] || [ -f "$VPREV" ] || { echo "compose-video: --voice-preview file not found" >&2; exit 1; }
[ -z "$VFILM" ] || [ -f "$VFILM" ] || { echo "compose-video: --voice-film file not found" >&2; exit 1; }

# encode <mode> <duration seconds> <voice file or empty> <output>
encode() {
  mode="$1"; dur="$2"; voice="$3"; dest="$4"
  frames="$OUT/frames-$mode"
  [ -f "$frames/f00000.jpg" ] || { echo "compose-video: no frames in $frames (run without --skip-render)" >&2; exit 1; }
  if [ -n "$voice" ]; then
    audio="-i $voice -af apad=whole_dur=$dur"
  else
    audio="-f lavfi -i anullsrc=r=48000:cl=stereo"
  fi
  # shellcheck disable=SC2086
  ffmpeg -y -loglevel error -framerate 30 -i "$frames/f%05d.jpg" $audio -map 0:v -map 1:a \
    -c:v libx264 -profile:v high -level 4.0 -pix_fmt yuv420p -r 30 -b:v 10M -maxrate 12M -bufsize 20M \
    -c:a aac -b:a 256k -ac 2 -ar 48000 -movflags +faststart -t "$dur" "$dest"
  echo "compose-video: $dest"
  ffprobe -v error -select_streams v:0 -show_entries stream=width,height,codec_name,profile,r_frame_rate -show_entries format=duration -of default=nw=1 "$dest"
}

render() {
  [ -z "$SKIP" ] || return 0
  node "$HERE/render-film.mjs" --mode "$1" --cap-dir "$CAP" --out-dir "$OUT" --version "$VERSION" --workers "$WORKERS" ${FONTS:+--fonts-dir "$FONTS"}
}

render preview
encode preview 29.5 "$VPREV" "$OUT/video/autoradio-app-preview-886x1920.mp4"
render film
encode film 40 "$VFILM" "$OUT/video/autoradio-film-1080x1920.mp4"
echo "compose-video: next: python3 mobile/scripts/asc-release.py validate --media-dir $OUT"
