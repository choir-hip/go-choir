# C. Small language models on the phone (about 2 GB), adapters, runtimes

Appendix to [the post-training research report](README.md). One researcher's page, kept as written on 2026-12-08 apart from path clean-up; the report's synthesis is the lead's. Every vendor fact carries its own status and URL.

Researcher C, post-training research program. Read 2026-12-08. Reading only: nothing was run on this Mac, nothing downloaded, no account used.
Status words: VERIFIED (read on the primary source today), RELAYED (a secondary source says so), NOT FOUND (looked, did not find). "3P" marks a third-party measurement that is itself the primary record of that measurement. "est" marks my own arithmetic, shown. Repo paths are in the lane `posttraining-research`.

## 1. Answer in ten lines

1. The phone app already ships one LLM runtime on each platform: llama.cpp (iOS static xcframework of pin b12259, Android source build of pin b12497 through Kotlin and JNI). It has no MLX, no Core AI, no LiteRT, no ExecuTorch. Its wrapper does not yet call the adapter or grammar functions, but both exist in the pinned header (VERIFIED, section 2).
2. A per-user LoRA adapter can be loaded at run time, beside a shared 4-bit base, today in two runtimes the app could carry: llama.cpp (GGUF adapter, `llama_adapter_lora_init` plus `llama_set_adapters_lora`, applied as an unmerged side path next to the quantised matmul) and MLX Swift (PEFT adapter read directly, `model.load(adapter:)`, works on quantised models). LiteRT-LM also has a `loraPath` per conversation but needs a model exported with fixed-rank LoRA slots.
3. Apple's own route is closed: an Apple staff reply (June 2026) says "we're no longer supporting adapters as of OS 27". Core AI (iOS 27) documents no adapter API that I could find. So Apple Foundation Models is not a base for a per-user model.
4. The only phone-sized base that is also on Tinker's lineup is Qwen3.5-4B (Apache-2.0). Tinker dropped Llama-3.2-1B/3B on 2026-06-12 and lists no 0.8B or 2B. Qwen3.5-4B at 4-bit is 2.48 to 2.74 GB on disk, over the 2 GB target; Qwen3.5-2B (1.28 GB Q4_K_M) fits but is not on Tinker.
5. Tinker's adapter export is the PEFT format (`adapter_config.json` + `adapter_model.safetensors`), which is exactly what MLX Swift's `LoRAContainer.fromPEFT` and llama.cpp's `convert_lora_to_gguf.py` read. The chain Tinker, then PEFT, then phone, is documented at each end.
6. Measured speed on the newest iPhone I found data for (iPhone 17 Pro, A19 Pro, 3P): Qwen3.5-2B Q4 decodes 38.7 tok/s on llama.cpp and 61.2 on MLX; Gemma 4 E2B 38.9 (llama.cpp), 47.8 (MLX), 50.7 (LiteRT-LM). Nothing newer than 2023 exists for A16 and A17 Pro with current models, and nothing at all for Qwen3.5-4B or MiniCPM5-2B on an iPhone.
7. Memory: Apple documents no per-device limit. Forum measurements (RELAYED, one thread, no Apple reply): about 6,144 MB on 8 GB and 12 GB iPhones with the increased-memory-limit entitlement. The owner's 6 GB iPhone 14 Pro Max is unknown. A 2B model plus the existing voice stack is about 3.1 GB (est), tight on 6 GB, comfortable on 8 GB and up.
8. Quality of a bf16-trained adapter on a 4-bit base: no direct measurement found. QLoRA and LoftQ papers support training the adapter against the same 4-bit base that will ship; Meta and Google ship QAT bases for this reason. The conservative recipe is to train and evaluate on the exact quantised base, or QAT base, that the phone runs.
9. Constrained decoding exists on every candidate runtime: llama.cpp GBNF (and lazy grammar), MLX Swift `MLXGuidedGeneration` (JSON Schema, EBNF, XGrammar), LiteRT-LM (llguidance, Lark grammars, tool-call constraint).
10. Unknown: any sustained-heat figure for a 2B model plus voice stack on the owner's phones; whether llama.cpp's GGUF LoRA converter handles Qwen3.5's gated-delta-net layers (UNVERIFIED); the real jetsam limit on 6 GB phones; whether any 2B model writes valid Exact after tuning. Section 8 proposes the benchmark.

## 2. What the phone already ships (repo, VERIFIED by reading files)

| Fact | Where |
|---|---|
| Rule: only voice and on-device models are native; everything else is Exact. | `CLAUDE.md` (Product section) |
| iOS LLM runtime: llama.cpp release xcframework tag b12259 for the Mac command; the Exact app links a static build of the same tag. | `mobile/AutoradioKit/Package.swift` lines 23 to 27; `mobile/scripts/build-llama-xcframework.sh` |
| iOS wrapper uses model load, context, tokenize, decode, greedy/top-k/temp/dist samplers, KV tail removal. No adapter and no grammar call. | `mobile/AutoradioKit/Sources/AutoradioModels/LlamaSystem1.swift` (410 lines, calls at lines 123 to 274) |
| iOS also carries FluidAudio 0.18.3 (Core ML: ASR, TTS, VAD) and a Core ML WeSpeaker. | `Package.swift` line 18; `docs/reference/ON-DEVICE-MODELS.md` section 8 |
| No MLX, no Core AI runtime in the app. MLX Swift is a candidate only. (A grep for "mlx" in `mobile/` matches only fixture files.) | `docs/reference/ON-DEVICE-MODELS.md` section 3 |
| Android runtime: llama.cpp b12497 compiled from pinned source, NDK r27d, 16 KiB page aligned, one CPU backend `armv8.2-a+dotprod+fp16`, libraries `libllama.so`, `libggml*.so`, JNI `libautoradio_models.so`. The required-symbol list has no adapter or grammar symbol. ONNX Runtime 1.32.0 for Silero. | `mobile/android-model-runtime.json`; `mobile/exact-package/android/NativeModels.kt` (180 lines); `mobile/exact-package/android/native/native_models.cpp`; `docs/reference/ON-DEVICE-MODELS.md` section 14 |
| Android measured on the Motorola SM6450 test phone, generic llama.cpp b12497: Qwen3-0.6B Q4_K_M 204.8 prefill / 36.0 decode tok/s, 872 MiB peak RSS; Q8_0 248.5 / 19.4 tok/s, 1,332 MiB. Through the APK's own JNI: Q4_K_M 22.6 tok/s, 1,092 MiB peak (one short prompt). | `docs/reference/ON-DEVICE-MODELS.md` section 14; `docs/evidence/android-a6-model-runtime-2026-11-26/` |
| Today's on-device LLM roles: Qwen3-0.6B Q8_0 (639 MB) as the first spoken answer and a one-token decision scorer; ladder Qwen3-0.6B, Qwen3.5-0.8B, Qwen3-1.7B, LFM3-1.7B. Download state on the owner's phone: unknown. | `docs/current-architecture.md` lines 178 to 187; `docs/reference/ON-DEVICE-MODELS.md` "How the app uses them" |
| Models are downloaded on demand, none ship in the app; one download door with consent; SHA-256 pinned GGUFs; a configurator picks by measured memory and speed. | `docs/reference/ON-DEVICE-MODELS.md` "The configurator" and section 12 |
| Voice stack sizes (payload): Parakeet EOU 120M about 250 MB (149 MB resident, first load 34 s, on the owner's A16, ours); Fluid Speech Mini 253 MB; Kokoro about 350 MB Core ML (676 MB peak on an iPhone 16 Pro, 3P prior); Phonon pack 173 MB; Silero about 2 MB; WeSpeaker 8 MB; EmbeddingGemma 2 Q8_0 310 MB. | `docs/reference/ON-DEVICE-MODELS.md`, `docs/reference/VOICE-MODEL-CATALOG.md`, `docs/reference/EMBEDDINGGEMMA.md` |
| Owner's floor phone: iPhone 14 Pro Max (A16, 6 GB). Apple Foundation Models is unavailable on it. | `docs/reference/ON-DEVICE-MODELS.md` sections 1 and 8.1 |
| The repo's planning inputs for memory: app base 300 MB (unmeasured), headroom after load 500 MB, available memory assumed 60% of physical where the device cannot say. | same, "Thresholds" table |

## 3. Findings by question

### 3.1 Candidate base models (about 0.5B to 4B)

Full table in section 9.1. Reading it:

- Google. Gemma 4 is the current generation (HF repos created 2026-03-02; QAT mobile variants 2026-06). Sizes E2B (2.3B effective, 5.1B with embeddings) and E4B (4.5B effective, 8B with embeddings), context 128K, licence Apache 2.0. | VERIFIED | https://huggingface.co/google/gemma-4-E2B-it-qat-mobile-ct (README: "License: Apache 2.0", table "2.3B effective (5.1B with embeddings)") | 2026-12-08. Vendor benchmarks (instruction-tuned): LiveCodeBench v6 44.0% E2B and 52.0% E4B; Tau2 24.5% and 42.2% | VERIFIED | https://huggingface.co/google/gemma-4-E2B-it | 2026-12-08. Google's QAT launch blog says the mobile format reduces E2B memory to about 1 GB | VERIFIED via summarising fetcher, exact sentence not seen | https://blog.google/innovation-and-ai/technology/developers-tools/quantization-aware-training-gemma-4/ | 2026-12-08. The older Gemma 3 270M/1B and FunctionGemma 270M are under the "gemma" licence tag and gated on HF (VERIFIED by HF API, licence text not read).
- NVIDIA Nemotron-3.5-Bolt-E2B: post-trained from Gemma-4-E2B-it by on-policy distillation, aimed at "fast local voice/device assistants" and multi-turn tool use. Licence OpenMDW-1.1 (permissive: "permission is hereby granted, free of charge, to deal in the Model Materials without restriction"; keep a copy of the licence and notices when distributing; rights end if you sue over patents). Q4_K_M GGUF is 4,094 MB on disk (the "2GB" in its name is not the file size; the card gives no memory figure). Card BFCL-v3 62.26 at Q4_K_M versus 59.74 for Gemma4-E2B at Q4_K_M; release 2026-12-04. | VERIFIED | https://huggingface.co/nvidia/NVIDIA-Nemotron-3.5-Bolt-E2B-2GB ; https://github.com/OpenMDW/OpenMDW/blob/main/1.1/LICENSE.OpenMDW-1.1 (summarising fetcher) | 2026-12-08.
- Alibaba Qwen3.5 small series (HF created 2026-02-28 to 2026-03-02): 0.8B, 2B, 4B, 9B, Apache-2.0, native context 262,144, hybrid gated-delta-net plus gated attention (only 6 of 24 layers, or 8 of 32 for 4B, are full attention, so the KV cache is small). Card: Qwen3.5-4B LiveCodeBench v6 55.8, BFCL-V4 50.3; Qwen3.5-2B BFCL-V4 43.6, Qwen3.5-0.8B 25.3. The 2B card says "the intended use cases are prototyping, task-specific fine-tuning". The 0.8B and 2B cards warn the model "is more prone to entering thinking loops". No newer small Qwen exists: the newest Qwen repos are Qwen4-35B-A3B (2026-12-03), Qwen3.8-27B and larger | VERIFIED | https://huggingface.co/Qwen/Qwen3.5-4B ; https://huggingface.co/Qwen/Qwen3.5-2B ; HF API listing of author Qwen | 2026-12-08.
- OpenBMB MiniCPM5-2B (2026-09-06): 2,516,756,480 parameters (1.98B non-embedding), Apache-2.0, context 131,072, Llama architecture (`LlamaForCausalLM`). Vendor table (thinking, against 2B and 4B peers): LiveCodeBench v6 69.1, BFCL v4 66.6, SWE-bench Verified 46.4; Qwen3.5-2B scores 20.2 and Qwen3.5-4B 56.4 on that LiveCodeBench row. Self-reported, vendor-chosen comparison set. Also MiniCPM5-1B (1.08B, 2026-05-21, Apache-2.0, Q4_K_M 688 MB). | VERIFIED | https://huggingface.co/openbmb/MiniCPM5-2B | 2026-12-08.
- IBM Granite 4.2 (2026-08-07): granite-4.2-3b, 3.66B parameters, Apache-2.0, context 128K natively, "Reasoning, Code Generation, Tool Calling"; vendor LiveCodeBench v6 69.71, BFCL v4 52.41. Q4_K_M GGUF 2,244 MB. Slightly over 2 GB | VERIFIED | https://huggingface.co/ibm-granite/granite-4.2-3b | 2026-12-08.
- Liquid AI LFM3-1.7B (2026-10-23, 1.73B, context 256K per card). Its own card: "It is not recommended for agentic coding or complex multi-step reasoning due to its small size." Licence LFM Open License v1.0, read in full today: grant covers "prepare Derivative Works of, publicly display, ... sublicense, and distribute" (section 2) but "The rights granted under this License for Commercial Use are conditioned upon You or Your Legal Entity not exceeding the Threshold" (5(a)), Threshold "annual revenue of 10 million United States dollars ($10,000,000) or more" (section 1), and "Any Commercial Use of the Work or a Derivative Work by a Legal Entity that exceeds the Threshold is not licensed" (5(b)). Redistribution must carry the licence and change notices (section 4). So a fine-tuned LFM derivative may be redistributed and sold below the threshold; above it needs a separate licence | VERIFIED | https://huggingface.co/LiquidAI/LFM3-1.7B and its LICENSE file | 2026-12-08. Also LFM2.5-2.6B (2026-07-28), LFM2.5-1.2B, LFM2.5-350M, d1 decision models (same licence tag).
- Microsoft: no new Phi on HF since Phi-4 reasoning-vision-15B (2026-01-23) and the small Phi-4-mini family of 2025. The newest small Microsoft text model is Aion-1.0-Instruct-2.3B (2026-11-18), MIT, 2.29B, context 32,768, `custom_code` (needs trust_remote_code), tags summarisation/rewriting/chat, published benchmarks have no code or tool-calling row; "Library names: PyTorch, ONNX, GGUF" but no GGUF file in the repo | VERIFIED | https://huggingface.co/microsoft/Aion-1.0-Instruct-2.3B | 2026-12-08.
- Meta: no small Llama newer than 3.2 (2024-09) in the `meta-llama` author listing. Llama 3.2 1B/3B licence read: "Additional Commercial Terms": a licence from Meta is needed above 700 million monthly active users | VERIFIED | https://dev.meta.ai/llama/llama3_2/license | 2026-12-08 (the 'Built with Llama' naming clause was not read). Meta's MobileLLM-R2-2.5B (2026-11-22) carries the HF licence tag `fair-noncommercial-research-license` and is gated | VERIFIED (tag only, card not readable without login) | HF API | 2026-12-08.
- Hugging Face SmolLM3-3B (2025-07-08, 3.08B, Apache-2.0) is still the newest SmolLM text model in the HuggingFaceTB listing. Ai2 Olmicro (2026-11-15) is a research base-model suite from 275M to 2.7B, Apache-2.0, "intended for research and educational use", context 65,536. Mistral: Ministral-3-3B (2025-10-31, 3.85B with vision, Apache-2.0); the rest of the 2026 Mistral listing is large or speech. Apple: no new open small LLM since OpenELM (2024); Apple's own on-device model is reachable only through Foundation Models. DeepSeek: no small model in its newest ten repos (V4 family is large). NVIDIA Dory1.0-4B (looped, OpenMDW-1.1, 2026-10-16): llama.cpp support is an unreleased PR at read time | VERIFIED by HF listings and cards | 2026-12-08.
- Formats: GGUF exists for Qwen3.5 (unsloth community repos; official `Qwen/Qwen3.5-4B-GGUF` returned an auth error to the API), Gemma 4 (official QAT Q4_0 GGUF, 3,350 MB), MiniCPM5 (official GGUF), Granite 4.2 (official GGUF), LFM3 (official GGUF, MLX, ONNX), Nemotron Bolt (official GGUF). MLX: mlx-community Qwen3.5 4-bit repos (2026-03-02), LFM3 MLX 4-bit (973 MB), mlx-swift-lm model files for Qwen35, Gemma4, LFM3, Granite, MiniCPM, SmolLM3, Olmo3, Phi3. Core AI: Apple's `coreai-models` registry has `qwen3_5`, `gemma4`, `smollm3`, `phi`, `olmo2`, `mistral`. LiteRT-LM: `litert-community/gemma-4-E2B-it-litert-lm`, MiniCPM5-1B. | VERIFIED | HF APIs; https://github.com/ml-explore/mlx-swift-lm ; https://github.com/apple/coreai-models | 2026-12-08.

Tinker (what is tunable in the cloud). The models page lists 41 training entries. Dense models at or under 9B: Qwen3.5-4B (64K and 256K context, $0.737 and $1.34 per Mtok train), Qwen3.5-9B, Qwen3.5-9B-Base (retiring 2026-12-14), Qwen3-8B (retiring 2026-12-14). Nothing below 4B. Free tier: only "Inkling 2 Mini (free)", a 26B MoE, "Free training and sampling have a 64K context limit and are subject to rate limits". The deprecations page records Llama-3.2-1B/3B (base) replaced by Qwen3.5-9B-Base on 2026-06-12 and Qwen3-4B-Instruct-2507 replaced by Qwen3.5-4B. | VERIFIED | https://tinker-docs.thinkingmachines.ai/tinker/models/models_and_pricing/ ; https://tinker-docs.thinkingmachines.ai/tinker/model-deprecations/ | 2026-12-08.
Other hosted tuner checked: Together's supported-models page lists one model at or under 4B, Qwen3.5 4B (LoRA and full, context 131,072 SFT), and no Gemma 4 E2B, Qwen3.5 0.8B/2B, LFM, SmolLM, Granite or MiniCPM | VERIFIED (summarising fetcher) | https://docs.together.ai/docs/fine-tuning/supported-models.md | 2026-12-08. A search snippet of a Together blog dated 2026-09-11 says Qwen3.5 0.8B, 2B and 4B were added: RELAYED, conflicts with the docs page; settle by asking Together or reading the live model list with an account.

"inkling-2-mini": Researcher A owns this. What I ran into: the Tinker models page lists "Inkling 2 Mini", MoE, 26B total, Hybrid + Vision, 64K, with a free tier row. It is a cloud model, not a phone model (26B). | VERIFIED | same Tinker URL | 2026-12-08.

So "tunable on Tinker AND runnable on the phone" has exactly one member: Qwen3.5-4B. At 4-bit it is 2,477 MB (IQ4_XS), 2,583 MB (Q4_0), 2,741 MB (Q4_K_M) as GGUF files (unsloth repo listing, VERIFIED, 2026-12-08), so it misses a 2 GB budget by 0.5 to 0.7 GB before the KV cache and buffers. Qwen3.5-2B (1,281 MB Q4_K_M, 1,173 MB IQ4_XS) fits but is not on Tinker.

### 3.2 Measured speed and memory on iPhones

The only recent iPhone data I found are a single maintainer's records (3P, MIT licensed, raw logs in repo) for the iPhone 17 Pro (A19 Pro), and llama.cpp's community discussion for older chips. Prompt length of the `short-chat` task and the context size are not in the table rows (task budget 128 new tokens); treat TTFT as for a short prompt.

| Model | Runtime, quant | Device | Warm decode tok/s | Prefill tok/s | TTFT ms | Memory MB | Date | Status |
|---|---|---|---|---|---|---|---|---|
| Qwen3.5-2B | MLX Swift, Q4 | iPhone 17 Pro | 61.2 (cold) | 249.3 | 103 | not recorded | 2026-05-27 | 3P, VERIFIED |
| Qwen3.5-2B | llama.cpp, Q4_K_M | iPhone 17 Pro | 38.7 (cold) | 2,503.9 | 96 | not recorded | 2026-05-27 | 3P, VERIFIED |
| Gemma 4 E2B | LiteRT-LM, wNa8o8 QAT | iPhone 17 Pro | 50.7 (spread 19%) | 382.1 | 81 | 477 | 2026-08-19 | 3P, VERIFIED |
| Gemma 4 E2B | MLX Swift, Q4 | iPhone 17 Pro | 47.8 | 183.6 | 218.5 | 2,999.8 | 2026-07-30 | 3P, VERIFIED |
| Gemma 4 E2B | llama.cpp, Q4_K_M | iPhone 17 Pro | 38.9 | 1,710.5 | 108 | 198.6 (mmap) | 2026-07-30 | 3P, VERIFIED |
| Qwen3-1.7B | Core AI INT4 / MLX Q4 | iPhone 17 Pro | 67.6 / 65.1 | 457.6 / 248.6 | 45 / 77.5 | not recorded | 2026-07-13 | 3P, VERIFIED |
| Qwen3-4B | MLX Q4 / Core AI INT4 / LiteRT-LM INT4 | iPhone 17 Pro | 28.0 / 26.4 / 18.5 | not recorded | not recorded | not recorded | 2026-07-13 / 07-13 / 08-19 | 3P, VERIFIED |
| SmolLM3-3B | MLX Q4 | iPhone 17 Pro | 34.3 | 657.9 | 400.5 | not recorded | 2026-07-13 | 3P, VERIFIED |
| Qwen3-0.6B | MLX Q4 | iPhone 17 Pro | 178.8 | 533.6 | 37 | 488.2 | 2026-08-26 | 3P, VERIFIED |
| TinyLlama-class 1B | llama.cpp Q4_0, pp512/tg128 | iPhone Air (A19 Pro) | tg 87.3 | pp512 1,811 | n/a | n/a | 2025-11-11 | 3P, VERIFIED |
| same 1B | llama.cpp Q4_0 | iPhone 16 Pro (A18 Pro) | tg 69.8 | pp512 647.5 | n/a | n/a | 2025-02-02 | 3P, VERIFIED |
| same 1B | llama.cpp Q4_0 | iPhone 15 Pro (A17 Pro) | tg 56.9 | pp512 646.1 | n/a | n/a | 2023-12-17 | 3P, VERIFIED |
| same 1B | llama.cpp Q4_0 | iPhone 14 Pro (A16) | tg 54.2 | pp512 505.5 | n/a | n/a | 2023-12-20 | 3P, VERIFIED |
| phi-2 2.7B ("phi2 3B") | llama.cpp Q4_0 | A19 Pro / A18 Pro (Q8_0 only) / A17 Pro / A16 | tg 36.0 / n/a / 24.7 / 23.3 | pp512 690 / n/a / 157 / 122 | n/a | n/a | as above | 3P, VERIFIED |

Sources: https://github.com/john-rocky/apple-silicon-llm-bench (LEADERBOARD.md, iPhone 17 Pro section) ; https://github.com/ggml-org/llama.cpp/discussions/4508 (read through a summarising fetcher) | 2026-12-08.

Sustained load (same repo, `docs/results-sustained.md`, Gemma 4 E2B, iPhone 17 Pro, 10 minutes continuous, unplugged): burst to sustained tok/s was MLX 48 to 18, LiteRT-LM 56 to 27, Core ML/ANE 33 to 22. The 2023 to 2025 llama.cpp rows are TinyLlama-class and phi-2, not 2026 models. Our own measurement on an A16: Parakeet EOU only (section 2). Not found: any iPhone figure for Qwen3.5-4B, MiniCPM5-2B, Granite 4.2, Nemotron Bolt, A18 non-Pro, A19 non-Pro, or peak RSS for a 2B llama.cpp model on iOS. | NOT FOUND | searched the two sources above plus our repo | 2026-12-08.

Peak RSS caution from our own Android measurement: Qwen3-0.6B Q4_K_M is a 397 MB file and peaked at 872 MiB under llama.cpp b12497 (section 2), so context and compute buffers added about 475 MiB at that run's context (est, the context size is in the evidence directory, not read). Scale: a 1.28 GB Qwen3.5-2B file should land near 1.7 to 1.8 GB RSS (est, a hypothesis to test).

iOS memory limits. Apple documents the entitlement but no per-device number: "An increased memory limit is only available on some device models. Call the [os_proc_available_memory] function to determine the amount of memory available." | VERIFIED | https://developer.apple.com/documentation/bundleresources/entitlements/com.apple.developer.kernel.increased-memory-limit (Apple's JSON data API) | 2026-12-08. Measured (one developer forum thread, June 2026, no Apple reply, ~6144 MB on an iPhone 16 Pro Max with 8 GB and an iPhone 17 Pro Max with 12 GB with `increased-memory-limit`; ~6656 MB when `increased-debugging-memory-limit` is added; Gemma 4 loaded at about 4.4 GB resident left about 1.7 GB for prefill; trimming a GPU buffer cache from 512 MB to 64 MB avoided jetsam) | RELAYED | https://developer.apple.com/forums/thread/834805 | 2026-12-08. Another reported cut of per-app memory on 8 GB iPads in 26.4 | RELAYED (search snippet only) | https://developer.apple.com/forums/thread/826325. Our repo's older forum note: 2.2 to 2.3 GB on a 4 GB iPhone 13 (RELAYED, `ON-DEVICE-MODELS.md` 8.5). A 6 GB iPhone: NOT FOUND. Android 17 adds per-app memory limits (zRAM swap, then kill) from Pixel, "4GB to 16GB+" devices, post dated 2026-08-19; it does not mention LLM apps | VERIFIED | https://android-developers.googleblog.com/2026/08/app-broader-memory-limits.html | 2026-12-08.

### 3.3 Runtimes that load a per-user LoRA adapter at run time

Rank-16 adapter size, arithmetic. For a linear layer with input width i and output width o, LoRA adds A (r by i) and B (o by r): r(i+o) parameters. Adapting q, k, v, o and gate, up, down in every layer, fp16 (2 bytes). Dimensions from each model's `config.json` read 2026-12-08.

| Base | Shape used | Parameters at r=16 | fp16 file (est) |
|---|---|---|---|
| MiniCPM5-2B (Llama arch) | 42 layers, hidden 2048, MLP 6144, 16 q heads, 2 kv heads, head 128 | 42 x (2x65,536 + 2x36,864 + 3x131,072) = 25,116,672 | 50.2 MB |
| Granite-4.2-3B | 40 layers, hidden 2560, MLP 8192, 40 q, 8 kv, head 64 | 31,129,600 | 62.3 MB |
| Gemma 4 E2B (nominal, all layers) | 35 layers, hidden 1536, MLP 6144, 8 q, 1 kv, head 256 | 18,923,520 | 37.8 MB |
| LFM3-1.7B, lower bound (MLP all 24 layers, attention only on 11 attention layers, conv layers not counted) | hidden 2048, MLP 7680 | 13,549,568 | 27.1 MB |
| Qwen3.5-4B, lower bound (MLP all 32 layers, attention only on 8 full-attention layers; the 24 gated-delta-net layers' projections are not counted) | hidden 2560, MLP 9216 | 20,709,376 | 41.4 MB |
| Qwen3.5-2B, lower bound (same rule, 6 full-attention layers) | hidden 2048, MLP 6144 | 10,715,136 | 21.4 MB |
| Qwen3.5-0.8B, lower bound | hidden 1024, MLP 3584 | 6,193,152 | 12.4 MB |

Tinker's default rank is 32 ("The default rank used by Tinker is 32"), which doubles these. Against a merged per-user model of 1.3 to 1.6 GB (Q4_K_M) the adapter is 1.5 to 4% of the size. The adapter files stay fp16 or bf16 in every recipe I read (Meta: "the LoRA adaptors' weights and activations are maintained in BF16").

| Runtime | iOS | Android | Adapter format and how it is applied | Status and source |
|---|---|---|---|---|
| llama.cpp | Yes. `llama_adapter_lora_init`, `llama_set_adapters_lora(ctx, adapters, n, scales)`, `llama_adapter_lora_free` are in the b12259 header the app pins and in b12497. App wrapper does not call them yet. | Yes, same libraries; `required symbols` list in `android-model-runtime.json` omits them, JNI must expose them. | GGUF adapter from a PEFT directory with `convert_lora_to_gguf.py` (`--outtype f32/f16/bf16/q8_0/auto`, `--base` takes only the config). Applied unmerged: for each weight `res = W x + scale * B(A x)` next to the (possibly quantised) matmul. Per-context scale; set again to swap. `llama-export-lora` merges if wanted. | VERIFIED: https://raw.githubusercontent.com/ggml-org/llama.cpp/b12259/include/llama.h ; .../master/include/llama.h ; `src/llama-graph.cpp` `build_lora_mm` ; `convert_lora_to_gguf.py` ; `tools/export-lora/README.md` | 2026-12-08. UNVERIFIED: that the converter and runtime handle Qwen3.5 gated-delta-net layers and Gemma 4 per-layer embeddings. |
| MLX Swift (`mlx-swift-lm`, MIT, pushed 2026-12-08) | Yes: `LoRAContainer.fromPEFT(directory:)` reads `adapter_config.json` + `adapter_model.safetensors` (rank, alpha, target modules) and returns a container; `model.load(adapter:)`, `unload(adapter:)`, `fuse(with:)`, `perform(with:)`. Quantised bases handled (`QLoRALinear`). PEFT loader refuses DoRA. Models conforming to `LoRAModel` include Qwen35, Gemma4Text, LFM3, Granite, MiniCPM, Qwen3, SmolLM3, Olmo3. | Not applicable (Apple-only framework; my inference, not checked) | scale = lora_alpha / r; one container per user; unload restores base. | VERIFIED (source read): https://github.com/ml-explore/mlx-swift-lm `Libraries/MLXLMCommon/Adapters/` and `Libraries/MLXLLM/Models/*.swift` | 2026-12-08. Memory on iPhone is high for MLX (Gemma 4 E2B 3.0 GB, section 3.2). |
| LiteRT-LM (Google) | Swift API "Early Preview" has `loraRank`, `loraPath` | Kotlin API has `LoraConfig(loraPath)` per conversation or session | Base exported with fixed-rank LoRA input slots (Colab: rank 32, FunctionGemma 270M, `.litertlm`), adapter packed as a 64KB-aligned memory-mapped `.tflite` built from PEFT safetensors; one base, many adapters, "zero adapter" for the base. Backend limits (CPU or GPU) not stated. | VERIFIED (source): https://github.com/google-ai-edge/LiteRT-LM `swift/Config.swift`, `kotlin/.../Config.kt`, `runtime/components/lora_manager.h`, `colabs/FunctionGemma_270M_2_LoRA_on_LiteRT_LM.ipynb` | 2026-12-08. NOT FOUND: an export recipe for Gemma 4 or Qwen3.5 with LoRA slots. The MediaPipe LLM Inference page (developers.google.com/edge/mediapipe/solutions/genai/llm_inference) no longer mentions LoRA. |
| Apple Foundation Models adapters | OS 26 only, iPhone 15 Pro and later; rank-32 fixed by the toolkit, one toolkit version per system-model version (so one adapter per OS version), special entitlement for deployment, asset packs built with the Foundation Models packaging tool. | No | RELAYED (third-party reference and a forum thread). Apple staff, June 2026: "Sorry, we're no longer supporting adapters as of OS 27." The OS 27 `SystemLanguageModel` documentation has no adapter topic. | VERIFIED (staff quote): https://developer.apple.com/forums/thread/831314 ; VERIFIED (no adapter symbol): https://developer.apple.com/documentation/foundationmodels/systemlanguagemodel (JSON data API) ; RELAYED: https://charleswiltgen.github.io/Axiom/reference/foundation-models-adapters-ref | 2026-12-08. Toolkit terms and adapter size limits: NOT FOUND (Apple pages did not render for the fetcher). |
| Apple Core AI (iOS 27) | Loads a bundled `.aimodel` resource folder into a `LanguageModelSession` via `CoreAILanguageModel`; "Choose a model around 0.6B parameters as a good first choice". Functions per model, specialisation caches. No adapter or LoRA topic in the Core AI documentation index or in `coreai-models`. A per-user model would be a per-user compiled bundle. | No | NOT FOUND (adapter API) | https://developer.apple.com/documentation/foundationmodels/running-a-core-ai-model-in-a-foundation-models-session ; https://developer.apple.com/documentation/coreai ; https://github.com/apple/coreai-models | 2026-12-08 |
| ExecuTorch | Supported runtime (Llama 3.x verified on iPhone 15 Pro in its README, 2024 models). LoRA by export: separate programs sharing a foundation-weights file; example configs exist for Qwen3 0.6B (XNNPACK, `lora_config`). Not a tensor hot-swap. | Yes (Llama 3.2 benchmarked on OnePlus 12) | The ExecuTorch paper: "program-data separation, where a PTE program references external PTD weight files that can be shared across models (e.g., LoRA adapters sharing foundation weights)". | VERIFIED: https://arxiv.org/pdf/2605.08195 section 4.6 ; https://raw.githubusercontent.com/pytorch/executorch/main/examples/models/llama/README.md ; `examples/models/qwen3/config/qwen3_xnnpack_lora.yaml` | 2026-12-08. NOT FOUND: Qwen3.5 or Gemma 4 LoRA export. |
| ONNX Runtime GenAI | iOS/Android support for GenAI adapters: NOT FOUND | NOT FOUND | Tutorial "Run with LoRA adapters": "Multi LoRA uses multiple adapters at runtime ... per-user"; Olive generates model and adapters in ONNX; an "Adapter file spec" exists. | VERIFIED (desktop-era tutorial): https://onnxruntime.ai/docs/genai/tutorials/finetune.html | 2026-12-08 |
| MLC LLM | The iOS deploy page does not mention LoRA | n/a | NOT FOUND | https://llm.mlc.ai/docs/deploy/ios.html | 2026-12-08 |

Conclusion on hot-swap: llama.cpp (already in the app on both platforms) and MLX Swift (iOS only, would be a new native dependency, contrary to "No new feature adds logic to ... outside voice" unless justified as an on-device model call) are the two routes with run-time adapters and verified source. The owner's rule keeps native code to voice and on-device models, so a model runtime is permitted native code; adding MLX would be a second LLM runtime, and the repo already says "the shipped app should carry one or two".

Tinker's end of the chain: `weights.download(...)` then `weights.build_lora_adapter(base_model=..., adapter_path=..., output_path=...)` writes `adapter_config.json` (rank, alpha, target_modules) and `adapter_model.safetensors`, "remaps Tinker's internal adapter keys to the HuggingFace parameter names"; its example base is `Qwen/Qwen3.5-4B`; `weights.build_hf_model` merges into a full HF model instead | VERIFIED (summarising fetcher) | https://tinker-docs.thinkingmachines.ai/cookbook/deployment/lora-adapter/ ; .../export-hf/ | 2026-12-08. Tinker's LoRA primer: "LoRA performs better when applied to all weight matrices, especially MLP and MoE layers"; it does not say what precision its base weights are in, nor whether an adapter transfers to a quantised base.

### 3.4 Quantisation after tuning

| Question | What the primary sources say | Status |
|---|---|---|
| Is there a measurement of a bf16-trained adapter applied to a 4-bit base? | None found. Searches returned only the reverse (an adapter trained on an NF4 base, moved to a bf16 base of another version: gap "at most 0.054" on 20 tasks, EMNLP 2026) and the generic merge-then-quantise forum advice. | NOT FOUND (direct measurement); the EMNLP paper VERIFIED (read pages 1 to 3 of https://aclanthology.org/2026.emnlp-main.1332.pdf) |
| QLoRA | "backpropagates gradients through a frozen, 4-bit quantized pretrained language model into Low Rank Adapters" and preserves "full 16-bit finetuning task performance" (their setting). So the adapter is trained against the quantised base. | VERIFIED https://arxiv.org/abs/2305.14314 |
| LoftQ | Reports "a consistent gap in the performance on downstream tasks between full fine-tuning and quantization plus LoRA", fixes it with a quantisation-aware LoRA initialisation; biggest gains at 2-bit and mixed 2/4-bit. | VERIFIED (summarising fetcher) https://arxiv.org/abs/2310.08659 |
| QA-LoRA | Merging a LoRA into quantised weights is hard because of "imbalanced degrees of freedom of quantization and adaptation"; its group-wise operators let the merged model stay quantised "without loss of accuracy". | VERIFIED (summarising fetcher) https://arxiv.org/abs/2309.14717 |
| Vendor QAT recipes | Meta (ExecuTorch Llama 3.2 1B/3B): QAT, then freeze the backbone and train LoRA on all layers of the transformer block with BF16 adapters; the plain post-training quantisation of 1B/3B models "are sensitive to accuracy loss". Google Gemma 4: QAT checkpoints (Q4_0) "preserving similar quality to bfloat16"; unquantised QAT checkpoints are offered "for custom downstream compilation and research". | VERIFIED https://raw.githubusercontent.com/pytorch/executorch/main/examples/models/llama/README.md ; https://huggingface.co/google/gemma-4-E2B-it-qat-mobile-ct |
| Merge-then-quantise versus unmerged adapter | Documented practice is merge in 16-bit then quantise (llama.cpp `llama-export-lora`, Tinker `build_hf_model`, forum reports of quality drops after GGUF conversion, RELAYED https://discuss.huggingface.co/t/finetuned-llm-model-conversion-to-gguf-performance-drop/93179). For per-user personalisation the merged route means one full model per user (1.3 to 1.6 GB), which is exactly what the owner wants to avoid. | VERIFIED (tools) / RELAYED (forum) |

Practical recipe (my inference from the above, not a vendor statement): (a) pick the shipped base and quantisation first; (b) tune the adapter on Tinker or our GPU in bf16 (Tinker offers no quantised base); (c) evaluate the adapter on the shipped quantised base on the task metric; (d) if the 4-bit gap is material, continue the adapter training against the quantised base (QLoRA style, MLX supports training on quantised models) or start from a QAT base (Gemma 4 QAT, or Meta-style). The test in section 8 settles it for our task.

### 3.5 Constrained decoding

| Runtime | Support | Status and source |
|---|---|---|
| llama.cpp | GBNF grammars, `llama_sampler_init_grammar(vocab, grammar_str, root)` and a lazy variant `llama_sampler_init_grammar_lazy_patterns` that starts constraining on trigger text or tokens (so free text can precede a code block). In the C header the app wraps; the wrapper builds a sampler chain already (`LlamaSystem1.swift` lines 256 to 262), so adding a grammar sampler is a small change. | VERIFIED https://raw.githubusercontent.com/ggml-org/llama.cpp/master/include/llama.h ; https://raw.githubusercontent.com/ggml-org/llama.cpp/master/grammars/README.md | 2026-12-08 |
| MLX Swift | `MLXGuidedGeneration`: "forces a language model's output to conform to a JSON Schema, an EBNF grammar, or an XGrammar structural tag by masking the token logits at every decoding step"; works on any MLX model, iOS 17 and later. | VERIFIED https://raw.githubusercontent.com/ml-explore/mlx-swift-lm/main/Libraries/MLXGuidedGeneration/README.md | 2026-12-08 |
| LiteRT-LM | Constrained decoding for tool calls, or LLGuidance, Lark context-free grammars, or a custom `Constraint`; iOS prebuilt `libGemmaModelConstraintProvider.dylib` is in the repo. | VERIFIED https://raw.githubusercontent.com/google-ai-edge/LiteRT-LM/main/docs/api/cpp/constrained-decoding.md | 2026-12-08 |
| Apple Foundation Models / Core AI sessions | Guided generation for Swift `@Generable` types (a Swift type, not an arbitrary language grammar). | VERIFIED (topic list) https://developer.apple.com/documentation/foundationmodels | 2026-12-08 |
| ExecuTorch, ORT GenAI, MLC | Not checked. | NOT FOUND (not looked at) |

A grammar guarantees syntax, not that the script does the right thing; the task needs a grammar for the target language (Exact, or the Yaegi-interpreted Go subset the owner named for the harness) and a held-out task suite (section 8).

### 3.6 How this sits with the app

- Runtime: llama.cpp is already the one LLM runtime on iPhone and Android (section 2). Adapter and grammar calls are two thin additions to a wrapper that exists; MLX would be a second runtime and iOS only.
- Memory beside voice (est, from marked inputs, not measured on a phone): resident voice pieces 300 (app base, repo guess) + 149 (Parakeet EOU, ours on A16) + 253 (Fluid Speech Mini) + 350 (Kokoro Core ML) + 2 (Silero) + 8 (WeSpeaker) = 1,062 MB. Add a 2B LLM at about 1.8 GB (file 1.28 GB plus context, est above) = 2.9 GB, plus the repo's 500 MB headroom = 3.4 GB. The repo's own assumption of 60% of physical RAM gives 3.6 GB on the owner's 6 GB phone (an unverified guess) and 4.8 GB on 8 GB; the forum figure is about 6.1 GB on 8 GB and 12 GB phones with the entitlement. So: tight on the 6 GB floor, comfortable on 8 GB and up. A 4B model (2.5 to 2.7 GB file, about 3.2 GB resident, est) plus voice is about 4.3 GB: 8 GB phones only. Loading one heavy model at a time (the Android plan in `ON-DEVICE-MODELS.md` section 14) would remove about 400 MB.
- KV cache cost per token, fp16, arithmetic from `config.json`: Qwen3.5-2B 2 (K,V) x 6 attention layers x 2 kv heads x 256 x 2 bytes = 12,288 B (4,096 tokens: 50 MB); Qwen3.5-4B 2 x 8 x 4 x 256 x 2 = 32,768 B (134 MB at 4,096); MiniCPM5-2B 2 x 42 x 2 x 128 x 2 = 43,008 B (176 MB at 4,096). The gated-delta-net layers add a fixed recurrent state. The app's KV reuse code already notes recurrent memories "cannot drop a tail" and restarts (`LlamaSystem1.swift` lines 196 to 197), which matters for Qwen3.5 prefix caching.
- Download size and store limits. App Store: maximum uncompressed app size 4 GB on iOS, executable 500 MB of `__TEXT` | VERIFIED | https://developer.apple.com/help/app-store-connect/reference/app-uploads/maximum-build-file-sizes/. Apple-hosted Background Assets: 200 GB total and 200 asset packs per app record ("Apple-Hosted Background Assets hosts up to 200GB of compressed assets and is available ... on all platforms except watchOS"; the pages name machine learning models as an example asset) | VERIFIED | https://developer.apple.com/help/app-store-connect/reference/app-uploads/apple-hosted-asset-pack-size-limits/ ; https://developer.apple.com/documentation/backgroundassets/downloading-apple-hosted-asset-packs | 2026-12-08. A per-pack limit and the cellular download limit: NOT FOUND on those pages. Apple-hosted packs are per app version, not per user; per-user adapters (13 to 62 MB at rank 16, section 3.3) would come from our own server through the existing consented download door, as the app already does for models. (Whether an App Review rule applies to downloaded adapter files: not checked.)
- Per-user economics: an adapter per user is a 12 to 62 MB file against a shared 1.3 to 2.7 GB base per device, so the shared base is downloaded once per phone and each style costs megabytes. On a phone the base is device-local anyway; the saving is on the server side of "unique model per user" and on update size.
- Android: llama.cpp via JNI is there; adapters need the symbols added to the JNI wrapper and `android-model-runtime.json`. LiteRT-LM is an alternative with `LoraConfig` but a second runtime. Memory limits on Android 17 are a new risk (3.2).

## 4. NOT FOUND list

| Item | Where I looked |
|---|---|
| A model named "inkling-2-mini" as a phone model | Tinker models page lists "Inkling 2 Mini" (26B MoE, cloud). No small on-device variant found. Researcher A owns this. |
| Per-device jetsam limits in Apple documentation; any figure for a 6 GB iPhone | Apple's entitlement page and `os_proc_available_memory` description; forum search |
| Apple adapter toolkit licence terms, adapter size limits | developer.apple.com/apple-intelligence/foundation-models-adapter (marketing page only); forum |
| Any adapter or LoRA API in Core AI | Core AI documentation index and `apple/coreai-models` file tree |
| MediaPipe LLM Inference LoRA page; LiteRT-LM LoRA backend support (CPU or GPU) | developers.google.com page and repo; export recipe for Gemma 4 or Qwen3.5 with LoRA slots |
| ONNX Runtime GenAI adapters on iOS or Android; MLC LoRA | ORT how-to and tutorial pages; MLC iOS deploy page |
| ExecuTorch LoRA export for Qwen3.5 or Gemma 4; 2026 iPhone numbers | ExecuTorch Llama README, examples tree |
| A direct measurement of a bf16-trained adapter on a 4-bit base | web searches; papers read |
| iPhone figures for Qwen3.5-4B, MiniCPM5-2B, Granite 4.2, Nemotron Bolt, A18 (non-Pro), A19 (non-Pro); any 2026 model on A16 or A17 Pro | john-rocky benches, llama.cpp discussion 4508 |
| Newer small Llama, Phi or DeepSeek | HF author listings (meta-llama, microsoft, deepseek-ai) |
| Apple's per-pack Background Assets limit; cellular download limit | Apple App Store Connect help pages |
| Official `Qwen/Qwen3.5-4B-GGUF` | HF API returned an auth error |
| Tinker or Together list entries for Qwen3.5-0.8B and 2B | Tinker page lacks them; Together docs page lacks them; one Together blog snippet says they exist (RELAYED) |
| Whether llama.cpp's LoRA converter and runtime work with Qwen3.5 (gated-delta-net) and Gemma 4 | not tested; UNVERIFIED |
| Gemma 4 licence text and Llama 3.2 "Built with" clause | HF card says Apache 2.0 and links the licence page; I read the card, not the linked page |

## 5. Questions for the owner (each with a conservative default)

1. Is "2 GB" the limit for the language model alone (weights, KV cache, buffers), or for the whole app with voice? Default: the language model alone, at most 2.0 GB resident on an 8 GB phone, and the 6 GB iPhone 14 Pro Max is a stretch test, not a requirement.
2. Which phones must carry it? Default: 8 GB and up (iPhone 15 Pro and newer) first; the 14 Pro Max best effort.
3. Is the LFM Open License ($10M annual revenue ceiling for commercial use, section 5) acceptable for a service sold per user? Default: no; build the sold path on Apache-2.0 or MIT bases (Qwen3.5, MiniCPM5, Gemma 4, Granite) and keep LFM3 as the app's existing optional model only.
4. Should the on-device model think (long reasoning traces cost tokens and battery on a phone; Qwen3.5-0.8B and 2B warn of thinking loops)? Default: non-thinking plus a grammar, tuned for direct output.
5. Which language does the on-device model write: Exact, or the Yaegi-interpreted Go subset? Default: Exact, with its grammar written as GBNF first, because the phone app is Exact.
6. Qwen3.5-4B is the only Tinker model that runs on a phone but misses 2 GB. Default: tune Qwen3.5-4B on Tinker as the quality ceiling and as a teacher, and evaluate a distilled or separately tuned 2B (Qwen3.5-2B, MiniCPM5-2B) as the 2 GB product; do not assume an adapter moves between sizes (it does not).
7. Do you accept a second native LLM runtime (MLX Swift) on iOS for adapters, or keep llama.cpp only? Default: llama.cpp only; MLX only as a benchmark comparison.

## 6. Ranked candidates (model x runtime)

Ranking is for "a model the owner can tune and a phone can run in about 2 GB, with a per-user adapter and valid-code output". Evidence strength is stated; none has been run by us on a phone for this task.

| Rank | Model x runtime | Why | Main risk |
|---|---|---|---|
| 1 | Qwen3.5-2B x llama.cpp (Q4_K_M 1.28 GB; adapter via GGUF LoRA; GBNF) | Fits 2 GB; Apache-2.0; same architecture family and tokenizer as the Tinker model; the runtime is already in both apps; tiny KV; 38.7 tok/s on A19 Pro (3P) | Not on Tinker; LoRA conversion for gated-delta-net layers UNVERIFIED; weak code scores (20.2 LiveCodeBench in MiniCPM's table, 2B card BFCL 43.6); thinking loops |
| 2 | Qwen3.5-4B x llama.cpp (IQ4_XS 2.48 GB) or MLX Swift (PEFT adapter direct) | The only Tinker-tunable phone model; LiveCodeBench 55.8, BFCL 50.3 (card); Tinker output loads into both runtimes by documented steps | Over 2 GB (about 3.2 GB resident, est); 8 GB phones only; no iPhone speed figure (Qwen3-4B is 18 to 28 tok/s, 3P) |
| 3 | MiniCPM5-2B x llama.cpp (Q4_K_M 1.56 GB) | Best vendor code and tool numbers in the 2B class (LCB 69.1, BFCL 66.6, SWE-V 46.4, self-reported); plain Llama architecture, the most trodden LoRA to GGUF path; Apache-2.0; 1B sibling (688 MB) for the floor phone | Not on Tinker or Together; train on our own GPU; vendor-chosen comparisons; 43 KB/token KV; no iPhone figure |
| 4 | Gemma 4 E2B (QAT) x LiteRT-LM or llama.cpp; Nemotron-3.5-Bolt-E2B if tool use matters | Google's QAT recipe built for this; 477 MB reported on LiteRT-LM, 50.7 tok/s (3P); Bolt adds multi-turn tool use under OpenMDW | 3.3 to 4.1 GB download; LiteRT-LM LoRA needs a fixed-rank export with no documented Gemma 4 recipe; MLX uses 3 GB; not on Tinker |
| 5 | LFM3-1.7B x llama.cpp or MLX | Already in the app; 1.05 GB QAD-Q4_0; fast | Licence cap; its card says not for agentic coding |
| Not a path | Apple Foundation Models adapters; Core AI per-user | Adapters unsupported from OS 27; no adapter API found | n/a |

## 7. What I would not conclude from this page

- That any listed model can write valid Exact after tuning. No source speaks to that; only the benchmark below can.
- That vendor code scores (thinking mode, self-chosen peers) transfer to a phone running without thinking and under a grammar.
- That the forum memory figures hold for the owner's phone or for iOS 27.2.

## 8. Proposed benchmark (NOT run; needs the owner's phones, downloads and builds)

Goal: choose one row of section 6 with measurements on the owner's own devices, and settle the adapter-on-quantised-base question. Devices: the iPhone 14 Pro Max (A16, 6 GB), one 8 GB or larger iPhone, and the Motorola Android phone. Each cell three runs, record device, OS, runtime tag, file SHA-256, quantisation, context length, `os_proc_available_memory()` before and after load, `phys_footprint`, thermal state, battery.

A. Fit and speed (one afternoon per phone). Models: Qwen3.5-0.8B Q4_K_M, Qwen3.5-2B Q4_K_M and IQ4_XS, Qwen3.5-4B IQ4_XS, MiniCPM5-1B and 2B Q4_K_M, Gemma 4 E2B (llama.cpp Q4_0 QAT GGUF and, on iOS, LiteRT-LM), LFM3-1.7B QAD-Q4_0, all through the app's own llama.cpp wrapper (`autoradio-models --bench-responder` already does one model per process under `/usr/bin/time -l`). Contexts 512, 2,048, 4,096. Measure cold and warm load, time to first token at 2K, prefill and decode tok/s, peak RSS, then 10 minutes of continuous decode for throttling. Run each twice: alone, and with the voice stack resident (Silero, Parakeet EOU, Fluid Speech Mini, Kokoro or Phonon). Pass bar proposed: peak resident at most 2.0 GB alone, no jetsam with the voice stack on the 8 GB phone, decode at least 15 tok/s sustained.

B. Adapter mechanics (one day, needs a GPU or Tinker credit). For each of Qwen3.5-2B and MiniCPM5-2B: train a rank-16 LoRA on all linear layers on a small synthetic task (about 2,000 examples, for example a style rewrite and a short Exact script task). Export PEFT; convert with `convert_lora_to_gguf.py`. Add `llama_adapter_lora_init` and `llama_set_adapters_lora` to the iOS and Android wrappers. Measure: adapter file size, load time, swap time between two adapters, tok/s with and without, RSS delta. On Qwen3.5-4B do the same from a real Tinker run (`weights.download`, `build_lora_adapter`) and also load the PEFT directory with MLX Swift `fromPEFT` for a comparison. Record whether the Qwen3.5 gated-delta-net layers convert (settles the UNVERIFIED).

C. Quantisation arms (same adapters). Task score on a held-out set for: (1) adapter on bf16 base, (2) adapter on the Q4_K_M base unmerged, (3) adapter merged into bf16 then quantised to Q4_K_M, (4) adapter trained against the quantised base. Settles the section 3.4 gap for our task; report the delta in points, not a verdict.

D. Code and grammar. A held-out suite of 200 Autoradio scripting tasks with an interpreter that runs the output. Metrics: parses, runs, passes the task check, with and without a GBNF grammar for the language; base versus tuned; model sizes 0.8B, 2B, 4B; tokens per script; grammar overhead in tok/s on the phone.

Decision rule to write before running: take the smallest model whose tuned, grammar-constrained pass rate on D reaches the bar the owner sets (default: within 10 points of the 4B on the same suite) and that meets the A bar on the 8 GB phone; otherwise ship 4B on 8 GB phones only.

## 9. Bulk tables

### 9.1 Candidate base models, read 2026-12-08

All parameter counts from Hugging Face `safetensors.total` or the card. "Tinker" means listed on the Tinker models page read today. Sizes in MB are GGUF file sizes from the HF file listing.

| Model | Params | Licence (tag, as read) | Context | Released (HF created) | Code / tool score on its card | Q4 file | Formats seen | On Tinker |
|---|---|---|---|---|---|---|---|---|
| Qwen3.5-0.8B | 0.8B | Apache-2.0 | 262,144 | 2026-02/03 | BFCL-V4 25.3 | Q4_K_M 533 MB | GGUF, MLX 4-bit, Core AI recipe | no |
| Qwen3.5-2B | 2.27B | Apache-2.0 | 262,144 | 2026-02-28 | BFCL-V4 43.6 | Q4_K_M 1,281 MB | GGUF, MLX 4-bit | no |
| Qwen3.5-4B | 4B (5B incl. vision) | Apache-2.0 | 262,144 | 2026-02/03 | LCB v6 55.8, BFCL-V4 50.3, TAU2 79.9 | IQ4_XS 2,477 / Q4_K_M 2,741 MB | GGUF, MLX 4-bit | yes (64K, 256K) |
| Gemma 4 E2B | 2.3B eff / 5.1B total | Apache-2.0 | 128K | 2026-03-02 (QAT 2026-05/06) | LCB v6 44.0, Tau2 24.5 | official QAT Q4_0 3,350 MB | GGUF, LiteRT-LM, MLX, Core AI recipe | no |
| Gemma 4 E4B | 4.5B eff / 8B total | Apache-2.0 | 128K | 2026-03-02 | LCB v6 52.0, Tau2 42.2 | not read | same | no |
| Nemotron-3.5-Bolt-E2B | 5B (2B eff) | OpenMDW-1.1 | 64K in/out | 2026-12-04 (card) | BFCL-v3 62.26 (Q4_K_M) | 4,094 MB | GGUF, BF16 | no |
| MiniCPM5-2B | 2.52B | Apache-2.0 | 131,072 | 2026-09-06 | LCB v6 69.1, BFCL v4 66.6, SWE-V 46.4 (vendor, thinking) | Q4_K_M 1,561 MB | GGUF, GPTQ, MLX (15B sibling); Core AI 1B export seen in 3P bench | no |
| MiniCPM5-1B | 1.08B | Apache-2.0 | not read | 2026-05-21 | not read | Q4_K_M 688 MB | GGUF, LiteRT | no |
| Granite 4.2 3B | 3.66B | Apache-2.0 | 128K (512K ext.) | 2026-08-07 | LCB v6 69.71, BFCL v4 52.41 (vendor) | Q4_K_M 2,244 MB | GGUF, FP8/NVFP4/MXFP4 | no |
| LFM3-1.7B | 1.73B | LFM Open License v1.0 ($10M cap) | 256K | 2026-10-23 | card: not for agentic coding | QAD-Q4_0 1,050 / Q4_K_M 1,100 MB | GGUF, MLX 4-bit 973 MB, ONNX, NVFP4 | no |
| LFM2.5-2.6B | 2.70B | LFM Open License | not read | 2026-07-28 | not read | not read | GGUF, MLX | no |
| LFM2.5-350M | 0.35B | LFM Open License | not read | 2026-03-31 | not read | Q4_K_M 229 MB (repo, prior) | GGUF | no |
| Aion-1.0-Instruct-2.3B | 2.29B | MIT | 32,768 | 2026-11-18 | none published for code | no GGUF file | PyTorch (custom code), ONNX WebGPU | no |
| SmolLM3-3B | 3.08B | Apache-2.0 | not read | 2025-07-08 | not read | Q4_K_M 1,915 MB (repo, prior) | GGUF, ONNX, MLX | no |
| Ministral-3-3B | 3.85B (with vision) | Apache-2.0 | not read | 2025-10-31 | not read | not read | ONNX, Core AI recipe | no |
| Llama 3.2 1B / 3B | 1.2B / 3.2B | Llama 3.2 Community (700M MAU clause) | not read | 2024-09-18 | not read | Q4_K_M 808 / 2,019 MB (repo, prior) | many | retired 2026-06-12 |
| Gemma 3 270M / 1B, FunctionGemma 270M | 0.27B / 1B | "gemma" tag, gated | not read | 2025 | FunctionGemma is tool-call tuned | 253 / 806 MB (repo, prior) | GGUF, LiteRT, Core ML | no |
| Olmicro 2.7B | 2.69B (base only) | Apache-2.0, research and education intent | 65,536 | 2026-11-15 | none (base) | not read | HF | no |
| MobileLLM-R2-2.5B | 2.49B | non-commercial research (HF tag) | not read | 2026-11-22 | not read | GGUF exists | gated | no |
| NVIDIA Dory1.0-4B | 3.98B | OpenMDW-1.1 | 256K | 2026-10-16 | reports SWE-bench Verified | GGUF exists, llama.cpp PR unreleased | | no |

### 9.2 Licence terms read

| Licence | Commercial use | Redistribution of a fine-tuned derivative | Key clause as read |
|---|---|---|---|
| Apache-2.0 (Qwen3.5, Gemma 4, MiniCPM5, Granite 4.2, SmolLM3, Ministral) | allowed | allowed with licence and notices | stated on each card; licence text not re-read |
| MIT (Aion) | allowed | allowed | LICENSE file head read |
| OpenMDW-1.1 (Nemotron Bolt, Dory) | allowed ("permission is hereby granted, free of charge, to deal in the Model Materials without restriction") | allowed if the licence and notices are kept | patent-suit termination; no output restrictions |
| LFM Open License v1.0 | only while the legal entity's annual revenue is under US$10,000,000 (5(a), 5(b)) | allowed with licence copy, change notices (section 4) | "Legal Entity" counts controlled and controlling entities |
| Llama 3.2 Community | allowed; separate Meta licence above 700 million monthly active users | not fully read | "Additional Commercial Terms" |

### 9.3 Mobile runtime versus need

| Need | llama.cpp | MLX Swift | LiteRT-LM | Apple FM / Core AI | ExecuTorch |
|---|---|---|---|---|---|
| In the app today | iOS and Android | no | no | no | no |
| Run-time adapter | yes | yes | yes (fixed-rank export) | adapters ended at OS 27; none for Core AI | export-time, shared weights |
| PEFT adapter input | after conversion to GGUF | direct | after packing to .tflite | n/a | export |
| Grammar | GBNF, lazy | JSON Schema, EBNF, XGrammar | llguidance, Lark | `@Generable` only | not checked |
| Seen on an iPhone in 2026 | 38.7 to 38.9 tok/s (2B-class, A19 Pro) | 47.8 to 65 tok/s | 50.7 tok/s (E2B) | 47 to 68 tok/s (Core AI) | 2024 models only |
| Memory (Gemma 4 E2B, 3P) | 198.6 MB (mmap) | 2,999.8 MB | 477 MB | 455 MB | not found |

## 10. Sources (every URL fetched or read, 2026-12-08)

Repo files read (lane `posttraining-research`): `CLAUDE.md`, `docs/reference/ON-DEVICE-MODELS.md`, `docs/reference/VOICE-MODEL-CATALOG.md` (headline rows), `docs/reference/EMBEDDINGGEMMA.md` (section 0), `docs/current-architecture.md` (model rows), `docs/system-map.md` (grep), `mobile/AutoradioKit/Package.swift`, `mobile/AutoradioKit/Sources/AutoradioModels/LlamaSystem1.swift`, `mobile/android-model-runtime.json`, `mobile/exact-package/android/NativeModels.kt`, `git log`.

Web (all read via WebFetch, curl of public raw files or APIs, or WebSearch; no login):
- https://thinkingmachines.ai/tinker/ ; https://tinker-docs.thinkingmachines.ai/ ; .../tinker/models/models_and_pricing/ ; .../tinker/model-deprecations/ ; .../tinker/lora-primer/ ; .../cookbook/deployment/lora-adapter/ ; .../cookbook/deployment/export-hf/
- https://docs.together.ai/docs/fine-tuning/supported-models.md (and a search result list for the Together blog)
- https://huggingface.co/api/models (author listings for Qwen, google, microsoft, meta-llama, facebook, HuggingFaceTB, LiquidAI, ibm-granite, mistralai, apple, openbmb, nvidia, allenai, deepseek-ai) and per-model API and README/config/LICENSE for: Qwen/Qwen3.5-0.8B, -2B, -4B; google/gemma-4-E2B-it, gemma-4-E2B-it-qat-mobile-ct, -mobile-transformers, -qat-q4_0-gguf; nvidia/NVIDIA-Nemotron-3.5-Bolt-E2B-2GB and -BF16, Dory1.0-4B-BF16; openbmb/MiniCPM5-2B, -1B and GGUF repos; ibm-granite/granite-4.2-3b and -GGUF; LiquidAI/LFM3-1.7B (README, LICENSE, GGUF, MLX), LFM2.5 repos; microsoft/Aion-1.0-Instruct-2.3B (README, LICENSE); allenai/olmicro-2.7b-base; facebook/MobileLLM-R2-2.5B (API only); mistralai/Ministral-3-3B; meta-llama/Llama-3.2-3B-Instruct; HuggingFaceTB/SmolLM3-3B; unsloth/Qwen3.5-*-GGUF; mlx-community Qwen3.5 and gemma-4 repos
- https://blog.google/innovation-and-ai/technology/developers-tools/quantization-aware-training-gemma-4/ ; https://ai.google.dev/gemma/docs/core/model_card_4.md (redirected to a mirror) ; https://gemma.ai/models/gemma-4/model-card/
- https://dev.meta.ai/llama/llama3_2/license ; https://github.com/OpenMDW/OpenMDW/blob/main/1.1/LICENSE.OpenMDW-1.1
- https://github.com/ml-explore/mlx-swift-lm (README; `Libraries/MLXLMCommon/Adapters/*`; `Libraries/MLXGuidedGeneration/README.md`; `Libraries/MLXLLM/Models/*.swift`; repo trees via the GitHub API)
- https://github.com/ggml-org/llama.cpp (`include/llama.h` at master, b12259 and b12497; `src/llama-graph.cpp`; `convert_lora_to_gguf.py`; `tools/export-lora/README.md`; `tools/server/README.md`; `grammars/README.md`; discussion 4508)
- https://github.com/google-ai-edge/LiteRT-LM (README; `docs/api/cpp/constrained-decoding.md`; `runtime/components/lora_manager.h`; `swift/Config.swift`; `kotlin/.../Config.kt`; the FunctionGemma LoRA Colab) ; https://ai.google.dev/edge/mediapipe/solutions/genai/llm_inference (redirected to developers.google.com; no LoRA text)
- https://github.com/pytorch/executorch (Llama README; Qwen3 LoRA config; phi-3-mini-lora README) ; https://arxiv.org/pdf/2605.08195 ; https://docs.pytorch.org/executorch/main/llm/llama.html
- https://onnxruntime.ai/docs/genai/howto/ ; https://onnxruntime.ai/docs/genai/tutorials/finetune.html ; https://llm.mlc.ai/docs/deploy/ios.html
- Apple: https://developer.apple.com/documentation/foundationmodels (and `systemlanguagemodel`, `running-a-core-ai-model-in-a-foundation-models-session`) ; https://developer.apple.com/documentation/coreai (and `aimodel`, `aimodelasset`, `inferencefunction`, `managing-model-specialization-and-caching`, `integrating-on-device-ai-models-in-your-app-with-core-ai`) ; entitlement pages `com.apple.developer.kernel.increased-memory-limit` and `...extended-virtual-addressing` ; https://developer.apple.com/documentation/backgroundassets (and `creating-managed-asset-packs`, `downloading-apple-hosted-asset-packs`) ; https://developer.apple.com/help/app-store-connect/reference/app-uploads/maximum-build-file-sizes/ ; .../apple-hosted-asset-pack-size-limits/ ; https://developer.apple.com/apple-intelligence/foundation-models-adapter ; forum threads 831314, 834805, 823148, 826325 (search result)
- https://github.com/apple/coreai-models (README, tree)
- https://github.com/john-rocky/apple-silicon-llm-bench (README, LEADERBOARD.md, RESULTS.md, docs/results-sustained.md, docs/measuring.md) ; https://github.com/john-rocky/edge-llm-bench (README)
- https://android-developers.googleblog.com/2026/08/app-broader-memory-limits.html
- https://charleswiltgen.github.io/Axiom/reference/foundation-models-adapters-ref (third party)
- Papers: https://arxiv.org/abs/2305.14314 ; https://arxiv.org/abs/2310.08659 ; https://arxiv.org/abs/2309.14717 ; https://aclanthology.org/2026.emnlp-main.1332.pdf ; https://discuss.huggingface.co/t/finetuned-llm-model-conversion-to-gguf-performance-drop/93179 (search result only)
