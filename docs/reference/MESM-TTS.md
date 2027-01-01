# mesm-tts for Autoradio speech

Standing: undecided | kind: wanted | settled-by: device measurements and a playback decision

As of 2026-12-23, this is a candidate for immediate browser playback of
[Choir Desk Textures](../design/choir-desk-rlm-api-v0-2026-12-22.md).
The shared code has a voice choice, a browser adapter and a Listen call site,
the proxy serves the pinned assets read-only at `/mesm-tts/`, and
`scripts/deploy-mesm-tts` installs or rolls them back; the `/mesm-tts/` voice
files were installed on 2026-12-23 and the owner confirmed Heart plays on the
Galaxy A13 in Chrome (`docs/current-architecture.md`). Formal device benchmarks
remain unproved. Paper delivery, disk space, story clustering and Exact Web
still take priority over voice-quality tuning; multi-voice rotation is now a
K25 lane (see below).

## What the publisher ships

Primary sources checked December 22 include the [model card](https://huggingface.co/mesmertech/mesm-tts),
[web package](https://huggingface.co/mesmertech/mesm-tts/tree/main/web/v3),
[engine notes](https://huggingface.co/mesmertech/mesm-tts/blob/main/web/v3/README.md)
and [voice settings](https://huggingface.co/mesmertech/mesm-tts/blob/main/voices.json).
The [web demo](https://mesmer.tools/free-tools/tts-generator) is available for listening.

Apache-2.0 covers the models, engine and code. Retain the license and notices.
Local synthesis has no per-call service price. Heart was distilled from
Kokoro-82M. Phonon-31m-en supplied nine more voices. Wren, Everly, Hadley,
Miles and Trevor are American. Bryony, Maeve, Edwin and Hugh are British.
All emit 24 kHz mono float32 audio and share the Misaki phoneme vocabulary
with 178 token positions (the web tokenizer maps 115 symbols up to ID 177).

The nine Phonon voices run on a second engine, `web/pv/`, with 5.75 MB of
weights each (`web/voices/*.pdn`, Edwin 6.9 MB). The publisher's page and CLI
feed them from the older v2 front end, which falls back to eSpeak NG (GPL-3.0)
for words outside its lexicon. The v2 and v3 ONNX files differ in coverage:
`onnx/` holds Heart **v2** (with `_noint8` variants) and one file per Phonon
voice. Heart v3 and v4 ship only as `.pdn`.

The compact US front end in `web/v3/frontend/` needs no GPL eSpeak NG.
It combines a lossless lexicon (`us.plx2`, about 250 KB compressed with
Brotli) with `plx2_nn.wasm` (3.2 KB compressed) for unfamiliar words.
The engine ships in two builds, `pdn.wasm` (SIMD128, 55.4 KB compressed) and
`pdn_r.wasm` (relaxed SIMD, 56.5 KB). `WebAssembly.Module.imports` returned an
empty list for both builds of both engines and for `plx2_nn.wasm` (checked
December 22 at revision `40a3b2aa`), so the imports object is `{}`. The browser package needs neither
cross-origin isolation headers (COOP/COEP) nor `SharedArrayBuffer`.

## Publisher measurements

These figures are verified against the publisher's tables only. Speed is
audio duration divided by synthesis time on one processor thread. The two
speeds use standard and relaxed WebAssembly vector instructions respectively.
Cold app size includes the compressed engine, model and phonemizer. Heap
excludes the rest of the browser process.

| Heart browser model | Cold app | WebAssembly heap | First audio while streaming | Cold start to audio | Speed |
| --- | ---: | ---: | ---: | ---: | ---: |
| v3 | 0.98 MB | 6.2 MB | 1.6 ms | 21.9 ms | 596–990× |
| v4 | 0.74 MB | 4.7 MB | 1.3 ms | 17.6 ms | 865–1,326× |
| v2g+ | 1.62 MB | 10.7 MB | 3.0 ms | 41.6 ms | 326–547× |

Heart v2g is a 2.32 MB ONNX file. The native benchmark reports about
291× (291.5×, rounded to 292× in the summary). The nine Phonon ONNX
files are 5.3–6.5 MB each. The publisher's manual iPhone 13 Pro **Safari**
readings were about 50× for Heart v2 and 33× for Phonon. These do not
establish native iPhone performance or speeds for the newer Heart models.

Choir's [Kobo measurement](../definitions/choir-kobo-thin-client-and-autoradio-2026-12-20.md)
was for **TinyVoca**, at 0.40× real time and about 143 MB resident.
A browser heap and a device's resident memory measure different things.

## What Choir's shared code does

- `mobile/AutoradioLab/voice-choice.ts`: the ten voices with their `gain_db` and
  join settings, and the listener's preference in `app:/data/voice-choice.json`
  (removed at sign-out; absent, corrupt or `'auto'` is natural rotation). The
  default is `'auto'`: DJ segments rotate through `DJ_ROTATION_CAST` (or
  `COMPACT_ROTATION_CAST` on slow/low-memory web hosts), never repeating the
  same voice on adjacent segments. Settings > Reading voice row 0 is "Natural
  rotation" and any of the ten can still be pinned for accessibility (which
  overrides rotation); choosing a voice plays a short sample in it through
  `voice-demo.ts` (and on native through `voicePick`). `NATIVE_VOICE_MAP` maps
  every shared voice to an iOS Kokoro id and Android TTS slot for Phase 2.
- `mobile/AutoradioLab/mesm-tts.ts`: sentence splitting, the publisher's joins and
  level rule, a player whose Stop discards stale audio, a cache-only
  `prefetchMesmVoice(voiceId)` helper (same-origin base check only, never loads
  a second WASM engine), and a loader that fetches
  from `/mesm-tts/` only and checks every file against a pinned size and SHA-256.
  The loader caches verified shared assets, imported modules and the v3
  front-end runtime per loader instance; switching voices fetches only the new
  Phonon `voices/<id>.pdn` weight (Heart fetches no `/pv/` or `/voices/` file),
  and the player aborts a superseded pending load's `AbortSignal`, calls the old
  engine's `release()` (when present) before replacing it, and holds one voice
  engine at a time. Failure list: `mesm-tts.test.ts` (M12/M13). Measured in
  Bun tests: heart -> maeve -> heart on one loader called `loadParadee` once,
  imported `v3/paradee.mjs` once and `pv/engine/pdn.mjs` once, fetched
  `v3/models/v3.pdn` once and `voices/maeve.pdn` once, never fetched a Heart
  `.pdn`, and aborted a superseded pending load immediately. Manifest sizes:
  Heart 15 assets 1,930,373 bytes (1.93 MB), compact cast union 21 assets
  19,496,443 bytes (19.50 MB), full cast union 27 assets 55,177,395 bytes
  (55.18 MB). Live browser RSS and the publisher engines' internal WASM heap
  reclamation are not measured here; the design keeps at most one voice's
  weights referenced after `release()`.
  Playback speed (0.5–3×) is passed to the engine's pitch-preserving `synth` rate,
  and nothing else changes speed: an `AudioBufferSourceNode.playbackRate` stays 1,
  because resampling moves pitch. A change mid-sentence synthesizes the sentence
  again at the new speed, replaces the queued audio from the same fraction of it
  (10 ms fade-in) and synthesizes what follows afresh; the lookahead is 4 s
  (`AHEAD_S = 4`). The place is proportional, not word-aligned. HTML `<audio>`
  (podcasts, takes) uses `playbackRate` with `preservesPitch`. Measured against
  the pinned WASM engine on 2026-12-23: `speed > 1` is faster; Phonon voices
  (e.g. Miles) reach ~2.87× at setting 3×, while Heart tops out near ~2.17×
  effective rate at setting 3× (1.83× at setting 2×, 0.50× at 0.5×).
- `internal/proxy/mesm_tts.go`: the read-only `/mesm-tts/` route. It opens
  `PROXY_MESM_TTS_ROOT` (default `/var/www/go-choir/mesm-tts-current`) with
  `os.OpenRoot` and serves only the 27 paths in `MESM_ASSETS`, with exact media
  types, a SHA-256 `ETag` and `Cache-Control: public, max-age=86400`. Every
  other path is 404 JSON `no-store`; it never reaches a computer.
- `scripts/deploy-mesm-tts`: parses `MESM_REVISION` and `MESM_ASSETS` from
  `mesm-tts.ts`, downloads and verifies the 27 files into a local cache (or
  verifies `--dist`), and atomically deploys or rolls back
  `mesm-tts-current`/`mesm-tts-previous` on the host under `flock`, checking
  counts, sizes, SHA-256 sums and the live `/mesm-tts/` responses.

The deployed tree is the publisher's `web/` folder at `/mesm-tts/` (`v3/`, `pv/`,
`voices/`), with `LICENSE` and `NOTICE` beside them, installed from the
`MESM_ASSETS` list by `scripts/deploy-mesm-tts`. The proxy's allowlist serves
only those 27 paths (fail-closed 404 for everything else), so
`web/espeak.mjs` and `kokoro-phonemize.mjs` are never served.
`voices.json` gives SHA-256 sums for `v3.pdn` and `v4.pdn` that differ from
`web/v3/MANIFEST.json`; the file downloaded December 22 matched the manifest.

All ten voices use the **v3** front end, so no voice needs eSpeak NG. For the
Phonon voices this departs from the publisher's own path. A run on December 22
(Bun on an Apple Silicon Mac, SIMD128) loaded the pinned files for all ten,
synthesized two sentences each, including invented words, and produced joins of
the same length as `web/pv/flow.mjs`. Nobody has listened to that audio: judge
Phonon pronunciation by ear before shipping.

## Building for each target

**Upstream fact** means read in the publisher's files or a toolchain's own
documentation or source on December 22. **To benchmark** means a hypothesis that
nobody here has built or measured.

| Fact that shapes every native port | Source |
| --- | --- |
| Both engines are import-free modules; weights are separate `.pdn` files loaded into linear memory. The text front end is JavaScript (`plx2.mjs`, `misaki_lite.mjs`, the tokenizer), so a port needs a JavaScript engine for it or a rewrite. | binaries and sources |
| `wasm2c` supports SIMD128 (emitting SIMDe calls) and has no relaxed-SIMD support. | wabt `wasm2c.cc` |
| `wamrc` compiles SIMD for x86-64 and aarch64 only. The fast interpreter runs SIMD through SIMDe. | WAMR `wamr-compiler/main.c`, `build_wamr.md` |
| `coremltools` converts PyTorch and TensorFlow models, not ONNX. The repository publishes no PyTorch checkpoint. | coremltools, repository listing |
| ONNX Runtime's XNNPACK provider covers a subset of operators (2D Conv, QLinearConv, 2D MatMul/Gemm, pooling); the rest fall back to the CPU provider. | ONNX Runtime XNNPACK page |

### Browser (Exact Web)

Recipe: serve the folder above; compress `.wasm`, `.mjs`, `.json` and `.plx2`
with Brotli ahead of time (`brotli -q 11`), with `Content-Type:
application/wasm` for wasm; put the publisher revision in the path (the adapter
takes the base as an argument) and cache it `immutable`. A Content Security
Policy must allow `wasm-unsafe-eval`. No COOP/COEP.

- **What counts as sound** (2026-12-24, plain SIMD build on an Apple Silicon Mac, all
  ten voices): full sentences peak at 0.26–0.65, the quietest one-word speech at
  0.011 (Trevor, "Hm."), punctuation or a foreign script mostly under 0.008.
  `mesm-tts.ts` calls a sentence silent below 0.005. The engines add their own noise:
  one build gives different samples each call (Heart: correlation 0.96 between two
  calls). In Chromium on the same Mac, relaxed and plain agree as closely as that
  allows (Miles: within 0.00012; Heart: 10 ms loudness within 2.3%, correlation 0.89).
  No ARM phone has been compared. Playwright's WebKit does not accept the relaxed build.
- **Relaxed or plain SIMD** (upstream fact): the publisher reports 990x against
  596x for Heart v3. The adapter probes with `WebAssembly.validate` and takes
  `pdn.wasm` otherwise. There is no scalar build: without SIMD128 the voice is
  unavailable. Bun 1.3.14 refuses `pdn_r.wasm`; which shipping Safari versions
  accept it is **to check**.
- **AudioWorklet**: the publisher ships `player-worklet.js`. The adapter instead
  schedules one `AudioBuffer` per sentence, on the main thread. **To benchmark**:
  time from tap to audible speech and main-thread stalls; move synthesis to a
  Worker with worklet streaming if either shows. The adapter is unavailable
  where the data module has no `AudioContext` (Exact's worker placement).
- **Loading the served `.mjs` files** (checked 2026-12-22): the adapter makes the
  `import()` at run time through a function's own constructor. Written as syntax,
  the Hermes compiler (iPhone, Android) rejects the whole bundle, and Exact's
  `Function` throws. On Exact Web the data module imported a `data:` module this
  way and had `AudioContext`; importing the publisher's files is not checked (they
  are not deployed).
- **Call site**: Listen on a Choir Desk document preview (`desk-listen.ts`), in
  the voice chosen at Settings, Reading voice. With no files served it answers
  "not available". **To check**: that audio still starts in Safari, where the
  context is opened after the app's storage reads and not inside the tap.

### iOS and Apple Silicon (iPhone and Mac)

Candidates, in the order to try:

1. **ONNX Runtime, CPU provider** (`onnxruntime-c`): load the voice's `.onnx`;
   inputs `input_ids` int64 and `speed` float32, output 24 kHz float32 (upstream
   fact, `voices.json`). Try the Core ML execution provider second and log how
   much of the graph it takes.
2. **`wasm2c`**: `wasm2c pdn.wasm -n pdn -o pdn.c`, then `clang -O3
   -mcpu=apple-a15` with SIMDe and the wabt runtime. Ahead of time, so it needs
   no JIT entitlement.
3. **WAMR AoT**: `wamrc --target=aarch64 -o pdn.aot pdn.wasm`. Executable AoT
   files on iOS need code signing handled; check before investing.
4. **Core ML `.mlpackage`**: only after rebuilding a graph in PyTorch (for
   example from ONNX with a third-party converter). Then
   `coremltools.convert(..., convert_to="mlprogram",
   compute_precision=coremltools.precision.FLOAT16)`, and for size
   `coremltools.optimize.coreml.linear_quantize_weights` (int8 weight-only) or
   `palettize_weights`.

**To benchmark**: NEON `sdot` and `i8mm` help only if compiled int8 code uses
them. Code translated from 128-bit Wasm will not use `i8mm`, and may not use
`sdot`; inspect the disassembly. Whether the Neural Engine runs any of this well
with variable-length audio output is unknown. Measure fp16, int8 and palettized
against the fp32 reference by ear as well as by size.

### 64-bit Android (ARM64)

- **ONNX Runtime with XNNPACK** (`onnxruntime-android`): register the provider,
  set the ORT intra-op pool to 1 and give XNNPACK the thread count, as ONNX
  Runtime's page advises. Compare Heart `v2g_noint8.onnx` (fp32 compute) with
  `v2g.onnx` (int8). Phonon voices have one ONNX file each; its size suggests
  int8 weights (**to check**), and making an fp32 reference would mean
  converting the `.pdn` weights.
- **WAMR AoT**: `wamrc --target=aarch64 -o pdn.aot pdn.wasm` (NEON SIMD,
  upstream fact), embed `iwasm` as a library.
- **`wasm2c`**: build with the NDK, `-O3 -march=armv8.2-a+dotprod` where the
  device list allows it.

**To benchmark**: int8 can lose to fp32 where operators fall back or convert at
each boundary. Count APK size for each, the ONNX Runtime library included.

### 32-bit Android and ARMv7 (Kobo: parked, for reference)

WAMR AoT is out for this engine: `wamrc` does not compile SIMD for 32-bit ARM
(upstream fact). That leaves:

- **`wasm2c` + SIMDe**, cross-compiled with `-O3 -mcpu=<core> -mfpu=neon
  -mfloat-abi=hard` (the Android ABI uses `softfp`). Memory checks are explicit
  bounds checks on 32-bit.
- **WAMR fast interpreter** (SIMDe), likely the slowest. Speed unknown.
- **ONNX Runtime**: has int8 kernels, but the size budget may refuse it. An
  estimate of 30 MB for the library is unverified here.

ARMv7 has no `sdot`, so int8 products are widened and then accumulated; int8 may
be no faster than fp32 while still saving memory. Phonon weights are int8-sized
files; TinyVoca's 0.40x on Kobo says nothing about these models either way.

### Linux host (x86-64 and ARM64, server fallback)

- **ONNX Runtime CPU** (AVX2, AVX-512 or NEON chosen at run time) is the simplest
  path, and needs a server-side copy of the text front end.
- **`node web/say.mjs`** (upstream) runs the browser engine in Node 20+ with no
  packages for Heart v3.
- **`wasm2c` shared library**: `wasm2c pdn.wasm -n pdn -o pdn.c`, then `cc -O3
  -fPIC -shared -march=x86-64-v3` (or `armv8.2-a+dotprod`). One build per CPU
  level. **To benchmark** against ONNX Runtime.

A server copy spends host CPU on every listener. Use it only for a client that
cannot synthesize.

### Voice choice now, natural rotation, several voices later

**Updated 2026-12-25:** natural multi-voice DJ rotation is on by default (Phase 1
lane `t3/autoradio-dj-voice-rotation`, K25, ORANGE `PASS`): the ten Apache-2.0
mesm voices rotate across opening/transition/story/answer/result boundaries from
`DJ_ROTATION_CAST` (compact 4-voice cast on low-memory/fast mode), never
repeating the previous segment's voice, with Settings → Reading voice offering
"Natural rotation" as default row 0 plus pinning any voice; sign-out resets to
auto. Fire-and-forget `.pdn` cache warming avoids loading a second engine in
RAM. A listener can pin one of the ten voices with `loadVoiceChoice`, or leave
the default `'auto'` natural rotation (`pickSegmentVoice` in `voice-choice.ts`,
driven per segment by `deck-web.ts`). `DJ_ROTATION_CAST` starts on Heart and
alternates US/UK timbres; adjacent segments do not repeat a voice during normal
rotation, a session map keeps an item id's assigned voice across replays, and
when an auto-chosen voice (including a replayed item or a `NO_SOUND_MS` loading
timeout) fails before sound, the same item cascades to the last good voice and
then Heart (which may repeat a voice so playback continues; if both fail, the
item fails cleanly). Heart is never removed from the session cast, a failed
non-Heart voice is only marked unavailable once a fallback voice proves the
item speakable (so an unspeakable item never bans voices), and a failure while
paused parks any fallback until explicit resume and never advances aloud to the
next item while paused. Explicit
accessibility pins always take precedence over `saveData`/`2g`. Device tiers
for `'auto'` are explicit: `saveData` or `2g`/`slow-2g` keeps Heart with no
multi-voice downloads or prefetch; other `slow()`/low-memory hosts use the
four-voice `COMPACT_ROTATION_CAST`; others use all ten. The Settings row 0
subtitle names that tier truthfully, and explicitly pinned segments are
excluded from `consecutiveRepeats`. `deck-web.ts` triggers the next held voice
prefetch in both `startSpeech` and `enqueue` (deduplicated per loaded/in-flight
voice), and stamps `switchMs` at the first real sound onset, excluding paused
time before sound and keeping cumulative wait across fallback attempts. `resolveSpeakerVoice(speaker, choice, overrides)` still
gives a scripted speaker a catalog voice (falling back to the listener's pin or
Heart). Joins and level already belong to the voice, not the player. Still to
build when scripts arrive: synthesis per speaker turn and holding more than one
voice loaded (each Phonon voice adds its weights to memory). The native
`DeckItem.voice` path is adopted on iOS v1.2 (shared `voice-choice.ts` chooses
the id in `radio-runtime.ts`; `ChoirApp.voiceSetting` applies it; the local
Mesm engine synthesizes it); Android carries the field in its deck schema but
its TTS engine does not consume it yet.

The default phonemizer uses US English even for British voices. Check the UK
Misaki lexicon's Apache-2.0 terms, coverage and pronunciation before promising
UK-specific readings. Measure cold start, sustained speed, peak resident memory,
battery use and pronunciation on real hardware before changing thin-client
policy. Kobo work remains parked.

### iOS v1.2 implementation outcome (2026-12-27 lane)

The iOS lane took the in-process JavaScriptCore route rather than a native
library or `wasm2c`: the unmodified publisher JS front end and WebAssembly
engines run inside one shared `JSContext` on one dedicated thread (no WebView,
no WebContent process; a serial GCD queue does not pin JavaScriptCore's
thread-affine run-loop timers to one OS thread), fed by app-bundled compact
weights read through a native block. One Heart v3 front end/engine is created
for all voices; only the actively selected voice may keep a Phonon (pv) engine:
`MesmNative.selectVoice` drops the previous PV engine on a voice change and
Swift calls `JSGarbageCollect` before loading the next one, so rotating voices
neither duplicates the Heart engine nor keeps inactive PV engines resident.
PV engines skip the optional dummy warmup synthesis because JavaScriptCore has
no V8-style tier-up to warm (and it halves cold Phonon load in the interpreter).
The compact cast (Heart, Miles, Maeve, Hadley; 21 files, 19,496,443 bytes) is
mapped as `Resources/Mesm` and verified by
`mobile/scripts/check-mesm-assets.py`; the generated glue (`mesm.bundle.js`,
70,306 bytes) is staged outside the checked tree as `Resources/MesmGlue`. The
checker rebuilds the expected glue with `build-mesm-glue.sh` from the verified
publisher tree and this checkout's adapter (isolated from caller `BUN`/`PATH`/
`HOME`), comparing bytes instead of only presence. `MesmResources.availableVoices()`
reports the voices whose required v3/pv/weight assets (including both
`pdn.wasm` and `pdn_r.wasm` modules) are actually present; the native
`radioVoiceFacts` reports exactly that list (including an explicit empty
list), and `includedVoice` requires the Heart assets. Runtime normalization
uses the same installed cast: a saved or direct Mesm pin outside it (for
example `wren` in the compact app) becomes natural rotation `auto`, preserving
other Mesm parameters, and an unavailable per-item request falls back to
`auto`.

Native synthesis mirrors the web adapter's text and audio layer: the publisher
`splitSentences` abbreviation rule, punctuation-only/no-word sentence skipping,
`firstLoud`/three-silent-run handling, 10 ms-frame `edges` trimming, leading
silence and tail-gap scaling, fades, per-voice `gainDb` and soft clipping from
the shared `VOICES` profiles. Cancellation is a real in-flight flag passed to
the worker; a cancelled synthesis resets the JS context and the next request
rebuilds it, so stale work never yields frames. Saved voice choices are
boot-normalized against registered stages (`avspeech` and `tiny-voca`, a bare
`mesm` setting means natural rotation `auto`); direct configurations are
normalized too (`VoiceChoiceStore.normalized`, listener configuration,
`LabRuntime.setConfiguration`, `makeSpeaker` and `resolveVoiceSetting`).
Account switch fences stale voice writes with a generation and session token:
the generation bumps at reset start, a write entering during the reset gets no
token, and the session rotates at reset end so a token from the old session
can never save. It resets the live configuration/pin and unconditionally calls
`ProgrammePlayer.resetForAccountSwitch`: active loop, all ahead/previews
including a `docGen nil` prefetch, completed/in-flight PCM, queue, document and
document voice are cleared/stopped even when no deck item is current; it keeps
downloaded models, and `Deck.wipe` stops the engine unconditionally. Lookahead,
prefetch and playhead installation recheck the reset epoch (and loop epoch/
docGen where applicable) under the same synchronization as reset at commit,
so an old loop cannot install lookahead PCM, a prefetch or a playhead after
reset. Shared
onboarding/models copy only promises Mesm voices on a host that reports
`includedVoice`; the signed-out welcome's explicit opt-in `voiceOffer` lists
every compatible downloadable voice (including withheld library voices) with
its size and an actionable Download button, while automatic setup (`need`/
`firstRunLines`) still excludes withheld models and nothing downloads without
a press. The Settings voice path remains linked.

Shared `radio-runtime.ts` assigns `DeckItem.voice` with `voice-choice.ts`
(pin wins, stable per-item replay, compact rotation, bounded map reset with the
radio runtime on sign-out); native `ChoirApp.voiceSetting` applies that id only
while the saved Mesm voice is on natural rotation, preserving pins and other
parameters. A pin or availability-fact change invalidates the native held
queue (including an explicit empty availability, which means no voice rather
than unknown), so held items are re-enqueued with the new voice. TinyVoca
sources, bundled resources, setup/fallback code and the old archive gate are
removed; `check-store-ipa.py` verifies the Mesm tree and checks the glue sits
outside it. Optional larger voices remain explicit downloads (existing
Kokoro/Phonon/Pocket model offers, no automatic large voice download); the
other six Mesm Phonon weights are not bundled or downloaded by v1.2.

Test-host/simulator proof only: earlier simulator build `15d67a9619` (before
the current shared-context/eviction rewrite) warmed voice in 752 ms and put a
story on air with 424,200 samples at 101 ms first audio. Current targeted
Swift tests against the staged cast pass: MesmVoiceTests 8/8 (asset tree and
outside glue, exact available-voice reporting from present files including
missing `pdn_r`, direct unavailable pin fallback, all four compact voices
synthesize with one shared Heart engine plus only the active PV engine,
web-matching split/joins/gain, punctuation-only handling, cancellation and
recovery); MesmVoiceNativeTests 11/11 (Deck voice handoff, immutable lookahead
config, stale lookahead cancellation, saved pin/params, bare Mesm auto,
account reset clears completed/in-flight prefetch PCM, document and document
voice with no deck current, reset/dropped prefetch/lookahead/playhead commit
interleavings, Deck wipe stops engine with no current item, account switch
keeps downloaded models); VoiceChoiceTests 25/25 (TinyVoca F2/M2 and bare Mesm
boot normalization, direct retired configs/speakers, unavailable `wren` pin
normalized in runtime and resolver, wipe/session-token fences vs stale saves
and during-reset writes, relaunch persistence); affected wider Swift classes
175/175 in the kit (1 skipped; Deck 40, DownloadDoor 34, ModelList 19,
Configurator 27, AccountWipe 4, OnAirSound 4, PlaybackContinuity 7,
NoWaitingWords 1, SetupApply 3 and the kit tests above) plus MesmVoiceTests
8/8.
Physical iPhone signed-device SIMD/JSC cold and warm synthesis for all four
voices, peak memory, locked-screen/background playback and signed archive
verification remain open and are not proved by simulator/test-host results.

### Checking a compact iOS resource directory

Run `python3 mobile/scripts/check-mesm-assets.py <Mesm-directory>` from
the source checkout against the extracted directory containing LICENSE,
NOTICE, v3, pv and voices. The verifier reads COMPACT_ROTATION_CAST and
the same pinned assets as scripts/deploy-mesm-tts. Keep generated engine
glue outside that directory. A successful check establishes file integrity
only. Test actual offline rotation and speech on the signed build separately.

### Clean Exact 3 Web summary experiment, December 28

The isolated browser entry uses the same loader, Heart gain and sentence
joins as Exact 2. Pure voice metadata is in `voice-catalog.ts`, re-exported
through `voice-choice.ts` for existing callers. This avoids bringing account
storage and preview code into the public renderer. For the selected title
and dek only, `briefing.ts` produces a 24 kHz mono WAV for the same object
URL lifecycle as verified excerpts. It buffers the summary and checks abort
between sentences. This is not full-document streaming.

### Exact 3 iOS `WKWebView` JIT engine + `JSContext` fallback (2026-12-31)

Physical iPhone testing on TestFlight `1.3 (520279–520280)` exposed that
in-process `JavaScriptCore` (`JSContext`, which cannot JIT on iOS under W^X)
runs the WASM engines in LLInt interpreter mode. Measured on Apple Silicon
against the pinned compact cast (`mesm.bundle.js`):

| Runtime | Heart cold | Heart warm (~5 s audio) | Miles/Phonon cold | Miles/Phonon warm (~4.5 s audio) |
| --- | ---: | ---: | ---: | ---: |
| In-process `JSContext` (no JIT) | 2,431–7,365 ms | 975–2,071 ms (0.20–0.42×) | 11,029–27,630 ms | 5,121–8,017 ms (1.15–1.80×) |
| Offline `WKWebView` (`WebContent` JIT) | 178 ms | 28 ms (0.006×) | 458–498 ms | 92 ms (0.021×) |

In `JSContext`, Phonon voices (`miles`, `maeve`, `hadley`) ran slower than real
time (especially at 1.6× speed), caused 5–10 s `"Starting playback…"` stalls on
voice rotation, and heated the phone. `mobile/Autoradio3/deck/apple/MesmDeckVoice.swift`
now uses an offline, non-persistent `WKWebView` served strictly via a custom
`WKURLSchemeHandler` (`mesm://local/...`, CSP `default-src 'none'; script-src
'unsafe-inline' 'wasm-unsafe-eval' mesm:; connect-src mesm:;`, navigation policy
blocking all other origins) as primary synthesis engine, matching Android's
offscreen `WebView` architecture in `MesmDeckVoice.kt`. If iOS suspends or
terminates `WebContent` while backgrounded (detected via a 3.5–6.0 s watchdog
or `webViewWebContentProcessDidTerminate`), `MesmDeckSynthesizer` transparently
falls back to the in-process `JSContext` thread and re-enables `WKWebView` on
foreground return. `Provider.swift` scales buffer watermarks (`30s` / `16s`)
and next-story prefetch lead (`22s`) by `max(1.0, rate)` and emits estimated
duration immediately when streaming begins.
