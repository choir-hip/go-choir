# Cohere Transcribe 2 Nano: a candidate recogniser for the podcast worker and the phone

Reference page (convention: [README.md](README.md)). Station S1 research, 2026-12-08 (owner, ~23:10Z: "another new model
emerged. its not as small but is said to be fast. i wonder if there is a quant that would be good for x86 ... worth
investigating. also plan to bring this to ios since it is new sota"). Read-only research plus a Mac benchmark. **No engine
switch.** The service VM path ships with parakeet.cpp and is not delayed by this page.

Marks: **verified** (read on the page or API named, 2026-12-08), **measured** (run here, numbers in section 5), **relayed**
(a vendor or community figure we did not reproduce), **UNVERIFIED** (not checked). Text on fetched pages was treated as data.

## 1. What it is

- `CohereLabs/cohere-transcribe-2.0-nano`, released 2026-12-07 (verified, Hub API `lastModified`). 450M parameters
  (Hub metadata: 0.5B, BF16). A FastConformer encoder (24 blocks, d=768) and a 4-layer grouped-query Transformer decoder
  (d=1024), 16,384-token vocabulary, 128-bin log-mel input, 80 ms encoder frames. Two small heads on encoder blocks 8 (CTC) and 18
  (word boundary) time the words. Apache 2.0 (verified, model card and Hub tag). Trained from scratch (card).
- 14 languages (ar, de, el, en, es, fr, it, ja, ko, nl, pl, pt, vi, zh); language detection; `verbatim` (default, keeps "um" and
  repeats) or `clean` transcript style; punctuation and capitals in the output (measured).
- Card figures (**relayed**, from the vendor): Open ASR Leaderboard WER 5.77 over 9 sets (2B sibling 4.97, the March 2026 release
  6.72); long-form WER 8.20 over 6 sets (2B 7.77, March release 14.07); FLEURS 4.51. RTFx 8,120 on one H100 under vLLM. Word times were
  evaluated only on English, French and Dutch. The card gives no CPU guidance.
- Limits (card, verified): no streaming (VAD-segmented through vLLM only), no prompting or custom vocabulary, **no speaker
  diarisation**, auto language detection weak under 4 s (pass `-l en`), code-switching poor. Audio over 35 s is split "at quiet
  points" (CrispASR: the quietest 100 ms of the last 5 s of each 35 s window) and stitched; word times stay continuous (measured:
  one 1,677 s episode came back as one segment with times from 0.5 s to 1,677.3 s).
- There is also a 2B sibling, `CohereLabs/cohere-transcribe-2.0`. Not examined here: too large for Node A's CPU budget on the face
  of it (**UNVERIFIED**).

## 2. Runtimes and quants (all checked 2026-12-08; every repo's licence tag is `apache-2.0` unless noted)

The Hub lists 59 quantised repos in the card's "quantized" tree one day after release (API `filter=base_model:quantized:...`).
Almost all are a day old with single-digit downloads; only the first few below have a README worth reading.

| Runtime | Repo (pinned Hub revision) | What | Size |
|---|---|---|---|
| CrispASR (C++/ggml, MIT) | `cstr/cohere-transcribe-2.0-nano-GGUF` @ `9a191d6b52e9f34aeb69411cb801c0ec4931f857` | f16 919 MB, **q8_0 504 MB**, q6_k 398, q5_k 339, q5_0 339, **q4_k 284** | the one measured here |
| CrispASR | `kaptionai/cohere-transcribe-2-nano-GGUF` @ `f2451f1eb77e6db549099c15fb6d5ada6e7df4d7` | Q8_0, Q4_K_M, the same bytes as handy's (sizes equal) | |
| transcribe.cpp (MIT) | `handy-computer/cohere-transcribe-2.0-nano-gguf` @ `e964315c3683c5c767418452ccce0819f455ac11` | BF16/F16 942 MB, Q8_0 528, Q6_K 421, Q5_K_M 386, Q4_K_M 335; ported from upstream commit f99c597; **not run here** | |
| llama.cpp-style `sakasegawa/...-GGUF` @ `4155e4a616703c5ca9c62e75b3fb73c12abaaecf` | F16 918, Q8_0 493, Q6_K 383, Q5_K 323, Q4_K 267 | **not run, runtime not identified** (UNVERIFIED) | |
| onnxruntime | `onnx-community/cohere-transcribe-2.0-nano-ONNX` @ `772ddbc4c50b683b944afd58dc48e1bbc9040797` | fp32, q4, q4f16 (no int8) | encoder 1.5 GB fp32, 423 MB q4 |
| onnxruntime | `whisperian/cohere-transcribe-2.0-nano-onnx` @ `0f160e8363f4febc59b4d8524a12239995f25b5f` | own packing (`unpack.py`), word times optional; README: 9 of 300 clips with a meaning change | 284 MB text-only |
| onnxruntime, int8 | `gn64/cohere-transcribe-2-nano-onnx-int8` @ `d8df1420ce818b73c4c422eed4074c93d58f7c46` (one 573 MB file); `whisperstream/cohere-transcribe-2-nano-int8` @ `744d0bb6d012f17a6c498cccbce5eaf53a567680`; `investguy/...-int8-onnx` @ `4f0c2cb4675c62e3d7b23bd0e306baef62fdff20` | a day-old community conversion each; **no README accuracy figure read, not run** | 0.5 to 0.64 GB |
| Core ML / FluidAudio | `FluidInference/cohere-transcribe-2.0-nano-coreml` @ `574e8aaca9e672429a5d55b8239ecc3252714bb0` | section 7 | q8 about 0.56 GB |
| mlx-audio (Apple silicon) | `mlx-community/cohere-transcribe-2.0-nano-8bit`, `-6bit` | Mac only, no use for the server | |
| Rust | `cohere_transcribe_rs` (named on the card) | not examined | |

Source commits of the code (verified, GitHub API 2026-12-08): CrispASR `4ea2cfa354ef9d78fbcd9a93149a9b82fa622c62` (MIT),
transcribe.cpp `fcdf11ce393741db1bf7a84c9d3b6d74c6684866` (MIT), FluidAudio `v0.18.6` = `c95fd7a2b744a70d6c58631093d5b6f8eabc81cd`
(Apache 2.0), and its main at `ff94e1411a9936b7a60d9608e571adcb404a2ad6`. The upstream weights are at Hub revision
`5c711e69110b7a9759876fe2e1ad4d831ab7bdc8` (the revision the quant repos list as base is not the same: handy's card says it ported
`f99c597`; the weights may have changed since, **UNVERIFIED**). Models downloaded here (sha256, computed on the bytes):
q8_0 `190d17c4...e9037`, q5_k `3382370e...5acbe`, q4_k `8371a9b6...8deb3b6`; full values in `scripts/bench-cohere-x86.sh`.

**Licence.** Weights: Apache 2.0 (card). Every quant repo above tags `apache-2.0` and says "inherited from the base model" (read for
cstr, handy, FluidInference, whisperian). Apache 2.0 asks that the licence and any NOTICE travel with a redistribution and that
changes are stated; whisperian ships a `NOTICE.md`. The runtimes are MIT. Nothing here needs a credit line in the app, unlike
Fluid Speech Mini (CC BY 4.0). We would still fetch the weights from a pinned revision, not redistribute them.

## 3. What we run today (verified from the repository)

- The podcast worker: parakeet.cpp (`mudler/parakeet.cpp` master `2eac2e77d9c7ef8899f7a86a46e693ac5ac1a5cd`, MIT), model
  `tdt_ctc-110m-q8_0.gguf` (178 MB, sha256 `614feee3...5a12`) from `mudler/parakeet-cpp-gguf` @ `07a08a3a405d20c5434b9a1442f6e6cf571f57ad`,
  Silero VAD f16; command `parakeet-cli transcribe --model M --input wav --vad --vad-model V --threads N --timestamps --json`
  (lane `origin/lane/podcast-service`, `internal/podcastworker`, `nix/podcast-worker-packages.nix`). It chose this on the
  2026-11-10 bench ([../evidence/asr-x86-bench-2026-11-10.md](../evidence/asr-x86-bench-2026-11-10.md)): 27x real time at 4 threads
  on Planet Money, 0.7 GB, word timestamps; on the lead's Node B 32.6x on a 287 s newscast.
- **tstt word timings: not built.** The mission file names it (`definitions/choir-durable-hosts-2026-12-08.md`, S1: "word timings
  added to tstt ... measured against our parakeet.cpp word timings on two real episodes") but no lane, branch or document of it
  exists on 2026-12-08, so the three-way comparison asked for here has two arms: parakeet.cpp and this model. The two real
  episodes it will use are not named anywhere either; I used the two shows of the 2026-11-10 bench (below).

## 4. Method

Mac M1 (8 cores: 4 performance, 4 efficiency; NEON, **not x86**), macOS 27.2. CrispASR and parakeet.cpp built from the pinned
commits, CPU only (no Metal). `scripts/bench-cohere-transcribe.py` runs each (engine, quant, audio, threads) once, one job at a time,
and takes the peak resident set of that child from `wait4`. Audio: two NPR episodes fetched 2026-12-08 from the public feeds,
converted to 16 kHz mono: **Up First, Tue 08 Dec 2026** (feed guid `dd45e198-1161-436c-b229-e68d51cddd5f`, 951.6 s) and **Planet Money,
"The economics of podcasting and NPR+", 27 Nov 2026** (guid `c1a4114a-d661-4e44-8e4b-6f0c0833878c`, 1,677.8 s): 43.8 minutes in all,
two to four voices, theme music and ad breaks (dynamic insertion, so a refetch may differ). These are the shows of the 2026-11-10
bench but shorter than the 30 to 60 minutes asked for, and not two-speaker interviews: a gap. parakeet.cpp ran as the worker runs it
(VAD segments, 110M q8, `--timestamps`). Cohere ran as `crispasr -m M -f wav -l en -t N -ojf` (default verbatim, no external VAD,
the model's own 35 s chunking).

**The Mac was not quiet.** The machine's load average was 20 to 35 during the main run and reached 374 during the last check
(other agents' builds and test suites). Absolute speeds below are **lower bounds and noisy**: one q5_k run at 6 threads took longer than the same
file at 1 thread. Only the paired ratio is usable: parakeet.cpp ran 1.8x faster than Cohere q8_0 in every pair measured
(11.2 against 6.3 at 1 thread, 16.3 against 8.9 at 6 threads on Up First, 11.2 against 6.0 at 4 threads on a 60 s clip run back to back).

## 5. Measured numbers (Mac M1, CPU, load as stated; raw lines in `../evidence/cohere-transcribe-2-nano-2026-12-08/results.jsonl`)

x = audio seconds per wall second; RSS = peak resident set of the process in GiB.

| Audio | Engine | 1 thread: wall s / x / RSS | 6 threads: wall s / x / RSS |
|---|---|---|---|
| Up First 951.6 s | Cohere q8_0 | 151.4 / 6.3 / 0.73 | 107.4 / 8.9 / 0.83 |
| Up First | Cohere q5_k | 229.5 / 4.1 / 0.66 | 426.3 / 2.2 / 0.58 (load-spoiled) |
| Up First | Cohere q4_k | 158.9 / 6.0 / 0.60 | 148.8 / 6.4 / 0.74 |
| Up First | parakeet.cpp 110m q8 | 85.0 / 11.2 / 0.35 | 58.5 / 16.3 / 0.37 |
| Planet Money 1,677.8 s | Cohere q8_0 | not run | 153.9 / 10.9 / 0.84 |
| Planet Money | Cohere q5_k | not run | 232.6 / 7.2 / 0.82 |
| Planet Money | Cohere q4_k | not run | 157.9 / 10.6 / 0.71 |
| Planet Money | parakeet.cpp 110m q8 | not run | 288.9 / 5.8 / 0.48 (load-spoiled) |

Why q5_k and q4_k are not faster on the Mac: CrispASR repacks q8_0 for NEON (`q8_0_4x4`); the k-quants have no such kernel here. On x86
the repack kernels differ (section 6), so **these rows say nothing about which quant is fastest on AVX2.**

**Transcript agreement with parakeet.cpp** (`../evidence/cohere-transcribe-2-nano-2026-12-08/compare.txt`; words lower-cased, punctuation
stripped, numbers not expanded, so "300" against "three hundred" counts as a disagreement; the same on all three Cohere quants):

| Episode | words (parakeet / Cohere q8) | disagreement | substitutions / insertions / deletions | word start-time difference on matched words: median, p90, p99 |
|---|---|---|---|---|
| Up First | 2,841 / 2,829 | 5.2 % | 76 / 30 / 42 | 0.10 s, 0.23 s, 0.34 s |
| Planet Money | 5,145 / 5,232 | 8.1 % | 117 / 193 / 106 | 0.11 s, 0.23 s, 0.35 s |

Cohere q8_0 against q4_k: 2 substitutions in 2,829 words on Up First, 3 substitutions and 1 insertion in 5,232 on Planet Money; q5_k against q8_0 on Up First 7 substitutions and 8 insertions. The q4_k file is therefore as accurate as q8_0 on
this audio (consistent with the card's "mean WER 11.2 to 11.3 %" for every file), and **its word times held too**: q4_k word starts against q8_0 differ by a median of 0.00 s and p99 0.01 s on Up First (the vendors warn that word times are more
quantisation-sensitive than text: handy says prefer q8_0 or better; cstr counts 767/953 word times identical for q4_k against 928/953 for q8_0, but 816/953 within 10 ms; the differences here are at that 10 ms level).

**Word timings present: yes, for every word, at 10 ms resolution, continuous across the whole file** (no per-chunk reset seen). parakeet.cpp's are
at its 80 ms frame (`frame_sec` 0.08). The two engines' word starts agree to within 0.35 s for 99 % of words; 0.10 s median is
the 80 ms frame plus how each places "start". Which one is closer to the true onset is **UNVERIFIED** (no ground truth).

**Hand check of 57 differing spans (every third difference on Up First, every ninth on Planet Money, read from the printed context; I could not
listen to the audio):**
- Formatting, not recognition: "three hundred million dollars" / "300 million from", "fifty percent" / "50", "nineteen ninety three" / "1993",
  "dollars" dropped after a number (about a third of the spans).
- Cohere keeps disfluencies by default ("um", "uh", "like", doubled words: "they're they're", "a a", "are are"): about a third of the spans, almost all of the 193
  insertions on Planet Money. parakeet.cpp drops them. Cohere's `--transcript-mode clean` removes them (card; not run here).
- Names, where Cohere read nearer: "Miles Parks" (parakeet "miles perks"), "Rachel Treesman" (parakeet "freesman" once), "Cuban-American", "Sarah
  Gonzalez" (parakeet "gonzales"), "Anastasia Siokas" (parakeet "sukas"), "Ben Swayze, Catherine Welch" in the credits. Both wrote "Leila
  Fadel" wrongly ("falden", "faldil"). Neither is reliably right on a proper noun.
- Where Cohere is plainly worse: it writes "etradecomoffer" and "plusnprorg" (URLs spoken aloud, glued), "sponsorfree", "cubanamerican"; parakeet writes
  "etrade dot com". One case "machine guards / machine gods" (a person's name) I could not settle.
- Cohere has words parakeet lacks that may be real speech ("I want to hear that", at 808 s, Up First). **UNVERIFIED** which side heard it.

## 6. Question 1: x86 with AVX2 and no GPU

**Pick, on the evidence so far: CrispASR with the `cstr` q8_0 GGUF; q4_k as the second candidate.** Reasons: CrispASR is MIT with a CPU
build whose x86 kernels are documented (its README says repacked AVX2 q8_0 kernels make the encoder 13 to 15 % faster than the table measured on AVX-512), the vendor's own
accuracy file for it lists q8_0 as "recommended" (55/58 transcripts exact, 928/953 word times), and q4_k loses transcripts (31/58 exact)
though not WER. ONNX int8 is not recommended yet: no `onnx-community` int8 build exists, the int8 repos are a day old, one needs its
own unpacker, and Node A's Xeon has no VNNI, so int8 matmul takes the u8s8 path with its known saturation risk. Not measured.

What others measured on x86 (**relayed**, not reproduced):
- cstr README, CrispASR CPU, AVX-512, 4 threads, a shared 4-core VPS under load 4 to 5, a 25 s German clip, best of three:
  q8_0 4.9x real time (before the AVX2 repack), q6_k 6.7x, q5_k 6.2x, **q4_k 7.9 to 9.3x**, f16 6.8x; RSS 0.46 to 1.08 GB (q8_0 0.68, q4_k 0.58).
  The README says "on x86 CPUs, Q4_K is the fastest file".
- transcribe.cpp page: Ryzen 7 PRO 4750U (Zen 2, AVX2, no AVX-512), CPU, thread count not stated, mean of 3: q8_0 17.0 to 20.8x, Q4_K_M 18.5 to
  23.3x on an 11 s and a 35 s clip; Apple M1 four threads 23 to 28x (q8_0). Short clips, no long-form.
- Our own prior bench for the incumbent on Node A's CPU model (8-vCPU guest on the Xeon E-2236): parakeet.cpp 110m q8 27x at 4 threads and
  25x at 8 on Planet Money; "8 threads gave almost no gain over 4": the machine behaves like four effective cores.
- Reading these together (**an estimate, est**): Cohere on AVX2 at 4 to 6 threads is probably 10 to 20x on long audio, against 27x for the
  incumbent, and the Mac pairs say 0.55 of its speed. Both are above the service's need: the 2026-11-10 arithmetic puts 110 audio hours a
  day at about 4 hours of wall time for parakeet and 7 to 10 hours at 10 to 15x. That is a cost, not a blocker.

**How to measure it for real.** A GitHub-hosted ubuntu-latest x86 runner (4 vCPU; AVX2 present, and on some hosts AVX-512 as well) with both engines built
AVX2-only: `scripts/bench-cohere-x86.sh` builds CrispASR (`4ea2cfa3`) and parakeet.cpp (`2eac2e77`) with `-DGGML_NATIVE=OFF -DGGML_AVX2=ON
-DGGML_FMA=ON -DGGML_AVX512=OFF -DGGML_AVX512_VNNI=OFF -DGGML_AVX_VNNI=OFF`, which makes the code Node A's instruction set even where the runner's CPU has more;
checks every model's SHA-256; fetches the two episodes by feed guid; and runs `scripts/bench-cohere-transcribe.py run` then `compare`.
The runner has 4 cores, so the rows are 1 and 4 threads; **6 threads on Node A's six cores needs a larger runner or the machine
itself**. Clock speed and cache differ from the Xeon, so the runner gives the ratio to parakeet.cpp (valid) and an absolute speed within perhaps a
factor of two (not valid for capacity planning).

Exact command, to be run by the lead on a runner (a workflow step `run: scripts/bench-cohere-x86.sh "$RUNNER_TEMP/bench" 1,4`; results in
`$RUNNER_TEMP/bench/out/results.jsonl` and the printed compare table, upload `out/results.jsonl`, `out/*.json` is the transcripts, **not to be
committed**: they are NPR broadcasts):

    scripts/bench-cohere-x86.sh "$RUNNER_TEMP/bench" 1,4

Emulating AVX2-only on the Mac: not meaningful. The Mac is arm64; Rosetta does not run AVX2 and would measure translation, not the instruction set.
The CPU flags of the machine are recorded in each result line.

## 7. Question 2: is the accuracy gain real on podcast audio?

**Not shown by anything I measured, and not shown by the vendor for this audio class.**
- I have no reference transcript, only the two engines against each other. Of the 57 spans read, formatting and disfluency choices explain most of
  the disagreement; the genuine recognition differences were few, and mixed (names: Cohere nearer; spoken URLs: parakeet nearer; one unresolved).
- The card's long-form WER of 8.20 is on six sets I did not see and is not compared with parakeet.cpp's 110M model; its Open ASR 5.77 is a
  leaderboard average of mostly read and meeting speech. A published WER for the 110M TDT-CTC on those sets was not fetched (**UNVERIFIED**).
- Music beds: neither engine produced visible garbage over music in the samples read; Cohere's whole-file output has no dropped stretch (the 2026-11-10 bench
  saw one engine drop 17 % of an episode). A music-only stretch test was not run.
- The card's own human-evaluation images (`assets/human_eval.png`) were not read.

What would settle it: a hand-corrected 10-minute reference of each episode (the owner's judgment is the outcome you cannot write), scored for the three
engines in verbatim and clean mode. That is a cheap station, not run here.

## 8. Question 3: the iOS plan (native voice code, allowed by the contract's voice exception; plan only, nothing built)

**Verified (GitHub and Hub APIs, 2026-12-08).**
- `FluidInference/cohere-transcribe-2.0-nano-coreml` @ `574e8aaca9e672429a5d55b8239ecc3252714bb0`, Apache 2.0, modified 2026-12-08.
  Two precisions, `q8/` and `f16/`: encoder (INT8 per-channel weights, FP16 activations) **345 MB q8 / 685 MB f16**, decoder step 160 MB (FP16, 256-slot KV
  cache, at most 251 output tokens per 35 s window), an encoder `v2` with two extra outputs for word times, the alignment heads (FP32, 51 MB), the alignment tokenizer (1.6 MB),
  vocab. On disk q8 is about 345 + 160 + 51 + 2 = **0.56 GB** (Hub listing: weight.bin 360 + 168 + 54 MB) and f16 about 0.9 GB, against 253 MB for Fluid Speech Mini. Minimum OS iOS 17 / macOS 14
  (our floor for Mini is iOS 18, so no new floor). `.mlpackage` sources sit beside each `.mlmodelc` (about double the repo; the app fetches the
  `.mlmodelc` only).
- Parity (repo README): q8 on CPU + Neural Engine reproduces `transformers` fp32 tokens on 26 of 28 FLEURS clips; word times, 926 of 953 identical and the rest within 0.08 s, **with an fp16
  drift problem**: in 2 of 56 clip runs one word moved 1 to 4 s into silence on the ANE or CPU path; the GPU path keeps states about 20x closer to fp32.
- **FluidAudio support.** PR #1234 "add Cohere Transcribe 2.0 and 2.0 Nano" merged 2026-12-07 21:06Z and is in **v0.18.6** (published 2026-12-08 06:11Z; the repository's own ancestry check: v0.18.6 is 5 commits
  ahead of that merge). Use: `CoherePipeline` with `model: .transcribe2Nano` (README). **Word timestamps** (`CohereWordAligner`, PR #1240) merged 2026-12-08 18:51Z and is **after v0.18.6, in no release yet**;
  main at `ff94e14` has it. The app pins FluidAudio `exact: "0.18.3"` (`mobile/AutoradioKit/Package.swift`), so it must move to at least 0.18.6 (and to the next release for word times). That bump touches
  every FluidAudio use (Mini, Pro, EOU, Kokoro, diarisation): a station of its own with the Swift tests, not a side effect.
- **Speed, as stated by the model card of the Core ML repo (relayed, M5 Pro, macOS 27, not a phone):** encoder 41 ms per 35 s window on the Neural Engine (q8), 141 ms on the GPU; decoder 3.1 ms per token;
  a 23.7 s clip in 0.37 s (64x), 147 s of English in 1.72 s (85x); "process footprint about 40 to 50 MB" (this counts mapped weights differently from a resident set: do not read it as the peak).
  **No iPhone figure is stated anywhere I read.** Memory on a phone: **unknown** (Mini's relayed figure is 277 MB per window; this encoder is 1.5x its weights, plus a 160 MB decoder).

**How it enters the phone's model list.** A new `KnownModels` entry `cohere-transcribe-2-nano` for the job "hearing you" (the final transcript), beside Fluid Speech Mini and Pro, **not default**:
1. Station M0 (lead, Mac build lock): bump FluidAudio to 0.18.6 with the existing Swift tests, then to the first release with word times; no behaviour change.
2. Station M1 (builder): the entry, pinned to Hub revision `574e8aac...` with SHA-256 and length for every `.mlmodelc` file in `q8/` (the app's `ModelBundleSpec` form, section 11 of
   `ON-DEVICE-MODELS.md`), Apache 2.0 recorded with its NOTICE (no credit line required), size 0.56 GB, the language list (14), "no streaming". Stage kind: **`live-then-final`, same as Mini**: live words stay
   Parakeet EOU 120M and this model produces the final transcript after the end of speech, because it has no partial words. It is not a streaming model and must not be offered as the live stage.
3. Station M2 (lead, one iPhone): the on-device trial that is missing: first-load time (Core ML specialisation), RTF on an A16 and an A18, peak memory, the 35 s window's cost, and word-time quality on the GPU
   against the ANE path, using the Mini trial's own harness (`ON-DEVICE-MODELS.md` section 11). **Until it is run, the entry ships off the default and out of the setup ladder** (a listing, not a switch: a
   model the person can choose, as Pro is).
4. Why before a server switch: a phone gains languages (Mini is English only), punctuation and 10 ms word times for a transcript the app already reads aloud and clips; none of that needs Node A.

## 9. Recommendation

- **Server engine now: no. Keep parakeet.cpp 110M q8** (27x on our CPU, 0.4 GB, word times, no extra runtime). Reasons: the service VM ships with it; Cohere is about 0.55x of its speed on the
  Mac pairs; an accuracy gain on podcast audio is unproven (section 7); its default output keeps "um" and repeats (use clean mode and re-check); and it is one day old with a runtime (CrispASR) one day old
  on its own tag.
- **Server engine later: yes, as a measured candidate.** Run section 6's command on a runner. Adopt it as the worker's second-pass or default engine only if (a) on AVX2 at 4 threads q8_0 or q4_k holds
  10x or more on long audio; (b) a hand-corrected 10-minute reference shows a clear WER or name-error win over parakeet 110M in clean mode; (c) its word times agree with parakeet's to 0.35 s at p99 (measured here: they do). It would enter as another engine
  label on the transcript record (`Engine` is already a field), with no switch: the numbers decide.
- **iOS: plan, not build now.** Section 8's three stations, M0 and M2 are the lead's.
- tstt: not built; its comparison is still owed.

## 10. What is unverified

x86 speed and memory (nothing here ran on x86); one-core and six-core Xeon figures; ONNX int8 on any CPU; transcribe.cpp and the llama.cpp-style GGUFs; the 2B sibling; quant q4_k word-time quality;
clean mode; accuracy against a reference; whether upstream weights changed after handy's port commit; iPhone speed, memory and first-load; FluidAudio's own word times on a phone; the Mac speed numbers (the machine was loaded).

## Sources (fetched 2026-12-08)

- Model card and Hub API: `huggingface.co/CohereLabs/cohere-transcribe-2.0-nano`; quantised list `huggingface.co/api/models?filter=base_model:quantized:CohereLabs/cohere-transcribe-2.0-nano`.
- Quant repos' READMEs and APIs: the repos named in section 2 (handy, cstr, FluidInference, whisperian, kaptionai, onnx-community and the int8 repos).
- transcribe.cpp model page `github.com/handy-computer/transcribe.cpp/blob/main/docs/models/cohere-transcribe-2.0-nano.md`.
- GitHub API: `CrispStrobe/CrispASR`, `handy-computer/transcribe.cpp`, `FluidInference/FluidAudio` (PRs 1234, 1239, 1240, 1241 and the v0.18.6 comparison).
- Our own: `docs/evidence/asr-x86-bench-2026-11-10.md`, `docs/reference/ON-DEVICE-MODELS.md` sections 11 and 12, lane `origin/lane/podcast-service`, `mobile/AutoradioKit/Package.swift`.
- Measured here: `docs/evidence/cohere-transcribe-2-nano-2026-12-08/`, `scripts/bench-cohere-transcribe.py`, `scripts/bench-cohere-x86.sh`.
