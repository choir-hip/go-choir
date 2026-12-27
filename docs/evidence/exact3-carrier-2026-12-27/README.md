# Exact 3 carrier bundle (2026-12-27)

Sanitized, reproducible source/build/verification bundle for the K26 Port
Carrier experiment reported in [exact3-port-texture.md](../../exact3-port-texture.md#port-carrier--one-integrated-release-journey-on-both-phones).
It preserves the shared contract, module providers, isolated renderer diffs,
Texture sources and frames, expected payload hashes, receipts and negative
controls for independent review. No device UDID, private network address,
signing identity/profile or production credential is included.

## Contents

- `source/app/`: shared `app.contract`, module contract, iOS/macOS config
  (`app.json`), Moto config (`app-android.json`), iOS `ItemEntry.swift` /
  `Carrier.swift` / `CarrierRenderer.h`, Android `ItemEntry.kt`, and the
  small macOS/Web/Linux provider stubs needed by Exact check/build.
- `source/m2/`: the disposable M2 Studio article-authoring mock fixture
  only (shared contract, per-platform providers, local mock server). Its
  flat article document, client-string owner and fixture header/endpoints
  are mocks and deviations, not a product Texture model, fork protocol or
  Autoradio design. See [its README](source/m2/README.md).
- `source/inbox-probe/`: a separate disposable M2 inbox layout fixture
  (layout string, draft input, real short-tone playback), built in
  independent scratch projects to ask only whether an incoming layout change
  preserves draft, focus and playback. Not an inbox design or persistence
  model; see [its README](source/inbox-probe/README.md).
- `source/renderer/`: isolated upstream diffs only — Apple slider
  `accessibilityLabel` from shared X3WD `label` and Android slider
  `contentDescription` from label/ariaLabel (plus decode of ariaLabel).
- `textures/`: three shared JSONL sources, compiled X3WD frames and the
  36-byte truncated negative-control frame. `port-article-b.jsonl` keeps
  `Original days`; `port-comparison.jsonl` keeps `Correction days`.
- `scripts/`: frame compiler source and script, iOS static-input preparer,
  iOS and Android release bundle builders, fixture server, sanitizer/pin/
  negative-control verifier, and the M2 browser journey runner.
- `receipts/`: payload and capture hashes, measured observations and raw
  text logs (no secrets or device identifiers); `receipts/m2/` holds the
  M2 Web/iPhone/Moto journeys and payload/capture hashes; `receipts/inbox-probe/`
  holds the separate M2 inbox layout fixture results. Raw PNG captures stay
  out of git; hashes are recorded.

## Pin and prerequisites

- Pin: Exact 3 `f120c7b3c7502ea9fa2b8c393cb53da3f5bc50c8` at `EXACT_SRC`.
- `EXACT_SRC/target/release/exact` (for `mobile_worker.py ios-payload`).
- Rust toolchain `1.100.1`; Xcode iOS SDK; Android SDK/NDK, JDK 17+ and
  kotlinc as Exact's own build script expects.
- `CARRIER_WORK`: writable build directory on the same volume as the
  checkout for iOS payload packaging. `TMPDIR` is set to it by the script.
- Signing/installation is intentionally outside this bundle; use your own
  test profile/identity and device after verifying the unsigned payload.

## Reproduce

```sh
export EXACT_SRC=/path/to/exact3-pin
export CARRIER_WORK=/path/to/same-volume-work
export TMPDIR="$CARRIER_WORK"
export ANDROID_HOME="$HOME/Library/Android/sdk"
export JAVA_HOME=/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home
B=docs/evidence/exact3-carrier-2026-12-27

# 1. shared Texture frames (expected hashes below)
CARRIER_WORK="$CARRIER_WORK" "$B/scripts/compile-textures.sh" "$CARRIER_WORK/frames"

# 2. unsigned iOS release payload (framework + IPA)
CARRIER_WORK="$CARRIER_WORK" "$B/scripts/build-ios.sh"

# 3. Moto release hybrid APK
CARRIER_WORK="$CARRIER_WORK" "$B/scripts/build-android.sh"

# 4. verification and negative controls
"$B/scripts/verify.py"
"$B/scripts/negative-controls.sh"
```

Recorded payload hashes (see `receipts/payload-hashes.txt`):

- framework `3eeabdde17756e153db1c2d98947e5157c06fdc42300c731d02e4c24c48f973f`
- unsigned IPA `e270c6912dea261594a3e06adc328873e708cebc07e89155577e127c749d4218`
- Moto APK `d9740492414612a3e79886e0c696b6a39132ea934b33bd8e1f5661d7d52868a5`

Exact byte equality of rebuilt iOS/Android payloads depends on the same
toolchain versions; the bundle fixes source, pin, build flags and expected
hashes so differences are reviewable. `verify.py` checks the source,
manifest, sanitation, isolated patches against the pin when `EXACT_SRC` is
set, and all recorded negative controls.

## Run the fixture (for a reviewer's own device journey)

```sh
mkdir -p "$CARRIER_WORK/serve"
cp "$B/textures/frames/article-a.bin" "$CARRIER_WORK/serve/article.bin"
cp "$B/textures/frames/comparison.bin" "$CARRIER_WORK/serve/comparison.bin"
CARRIER_DIR="$CARRIER_WORK/serve" python3 "$B/scripts/serve-fixture.py" 18950
# Moto: adb reverse tcp:18950 tcp:18950
# iPhone: launch with env CARRIER_URL=http://<your-lan-host>:18950 CARRIER_CONTROL=1 CARRIER_RESET=1
```

Swap `serve/article.bin` to `article-b.bin` or `bad-36.bin` between shared
Refresh actions. Stop the server / remove reverse for offline steps.
