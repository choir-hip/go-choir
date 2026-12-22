# mesm-tts for Autoradio speech

Standing: undecided | kind: wanted | settled-by: device measurements and a playback decision

As of 2026-12-22, this is a candidate for immediate browser playback of
[Choir Desk Textures](../design/choir-desk-rlm-api-v0-2026-12-22.md).
Choir has no call site, device benchmark or integration yet. Paper delivery,
disk space, story clustering and Exact Web take priority over voice quality
and multi-voice scripting.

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

The compact US front end in `web/v3/frontend/` needs no GPL eSpeak NG.
It combines a lossless lexicon (`us.plx2`, about 250 KB compressed with
Brotli) with `plx2_nn.wasm` (3.2 KB compressed) for unfamiliar words.
The 56.5 KB compressed `engine/pdn.wasm` has zero host imports. Inspection
of the published binary with `WebAssembly.Module.imports` returned an empty
list, so the imports object is `{}`. The browser package needs neither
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

## Portability options to test

| Target | Candidate implementation |
| --- | --- |
| Browser | Serve static `web/v3/` files, load with `paradee.mjs` and stream through an AudioWorklet. Measure time from Play to audible speech. |
| iOS | Convert `*_noint8.onnx` to a Core ML `.mlpackage`, or use ONNX Runtime. Compare with ahead-of-time compilation of `pdn.wasm` using WebAssembly Micro Runtime (WAMR) or translation to C with `wasm2c`. |
| 64-bit Android | Compare ONNX Runtime with XNNPACK using quantized 8-bit integers and 32-bit floats against WAMR ahead-of-time compilation. |
| 32-bit Android and Kobo ARMv7 | Try WAMR or `wasm2c` with `v3.pdn` or `v4.pdn`. Verify vector support first. ARMv7 lacks the `sdot` instruction. Avoiding an estimated 30 MB ONNX Runtime binary could help, but that size is unverified here. |
| Linux host | Benchmark ONNX Runtime as a fallback for clients that need server speech. |

Zero imports simplify embedding. Each port still needs the text front end,
audio output and compatible vector instructions. Measure cold start, sustained
speed, peak resident memory, battery use and pronunciation on real hardware
before changing thin-client policy. Kobo work remains parked.

Let listeners choose a voice first. Later an Autoradio desk script could
assign voices to speakers. Apply each voice's `gain_db` and sentence joins
from `voices.json`, retaining the specified leading silence and scaling the
trailing gap. The default phonemizer uses US English even for British voices.
Check the UK Misaki lexicon's Apache-2.0 terms, coverage and pronunciation
before promising UK-specific readings.
