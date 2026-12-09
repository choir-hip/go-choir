# A: Tinker (Thinking Machines Lab), read 2026-12-08

Appendix to [the post-training research report](README.md). One researcher's page, kept as written on 2026-12-08 apart from path clean-up; the report's synthesis is the lead's. Every vendor fact carries its own status and URL.

Status key: VERIFIED = read on the primary source today; RELAYED = secondary source; NOT FOUND = looked, could not find.
All "pricing" figures are USD per 1M tokens "as of October 19, 2026" (the date the vendor's pricing page prints).

## 1. Answer in ten lines

1. "Inkling 2 Mini" is real. It is made by Thinking Machines Lab itself (the same company as Tinker), released 2026-11-20, 26.4B total / 3.4B active parameters (5.4B counting loop passes), a looped MoE transformer, text+image input, Apache-2.0 open weights on Hugging Face (about 20 GB, NVFP4+MXFP8), 1M-token context. It is not a phone-sized model.
2. There is a FREE Tinker tier, and it is for exactly this model: model id `thinkingmachines/Inkling-2-Mini:peft:65536:free`, $0.00 for training, sampling and prefill, 64K context limit, "subject to rate limits", and "Prepaid accounts must have a positive balance to use the free tier." So it needs an account with a balance (a deposit or card), not a waitlist. The rate-limit numbers are not published; the credit/balance size needed is behind the console (needs the owner's account).
3. Paid Inkling 2 Mini: train $0.75 (64K) or $1.50 (256K); sample $0.50; prefill $0.15 ($0.015 cached). Checkpoint storage: free to 100 GB or 100 checkpoints, then $0.10/GB/month.
4. Tinker is LoRA only (the docs say "supports supervised fine-tuning and reinforcement learning using Low-Rank Adaptation (LoRA)"; default rank 32). Primitives: forward_backward, optim_step, sample, save_state, save_weights_for_sampler, save_weights_external. Losses include cross-entropy, importance sampling, PPO, CISPO, DRO, GSPO.
5. Terms (Service Terms of Use, last updated Jan 10, 2026): the customer owns datasets and the incremental changes in fine-tuned models; Thinking Machines "will not use your Customer Content ... for model training or fine-tuning"; fine-tuned models may be downloaded for commercial use. Section 1(f): weights of Company Models (Inkling is theirs) are not "Available Weights" unless they agree in writing. This sits oddly beside the Apache-2.0 model licence and the documented export path; ask them in writing.
6. Terms risks for our plan: AUP bars "resell ... or purport to sublicense" the Services, bars use "in competition with us", and bars uploading health, financial or other sensitive information or data about under-13s. Selling a per-user tuning service on Tinker needs a written yes from them (enterprise agreement), not a reading of the clause.
7. Export works: `save_weights_external` gives a PEFT-style `adapter_model.safetensors` (F32) plus a merge tool (`tinker_cookbook.weights`). The cookbook's documented support matrix does not list Inkling at all; the deployment page says merging "is supported for every model family Tinker trains". Unproven for Inkling 2 Mini.
8. Tinker's own inference: OpenAI- and Anthropic-compatible, beta; production use "Tinker Serving" is a waitlist, available for Inkling and Inkling-Small only, not Inkling 2 Mini. No SLA found.
9. Third-party hosts: several serve the Inkling 2 Mini base model; none of the host docs I read says they serve a LoRA adapter on it. Fireworks says its page for Inkling 2 Mini supports "fine-tuning and LoRA" and that LoRAs trained outside can be uploaded; base-model coverage for imported adapters not confirmed.
10. On-device: Inkling 2 Mini needs 32 GB Apple Silicon / DGX Spark (vendor) with quantised GGUF/MLX builds of the BASE model; no 2 GB phone path exists with it. Tinker's smallest model is Qwen3.5-4B. Tinker docs say nothing about GGUF/MLX export of an adapter (not found).

## 2. Findings

### Q1. What the API is

| Claim | Status | URL | Read |
|---|---|---|---|
| "A cloud training API ... you write training loops on your own machine, and Tinker runs the GPU work remotely"; "Model-agnostic LoRA training from 1B to 1T+ parameters", SFT, RL (GRPO, PPO), DPO, distillation | VERIFIED (docs index, summarised by fetch tool) | https://tinker-docs.thinkingmachines.ai/ | 12-08 |
| "Tinker supports supervised fine-tuning and reinforcement learning using Low-Rank Adaptation (LoRA)". No full fine-tuning is documented anywhere I read. | VERIFIED | .../tinker/quickstart/ | 12-08 |
| Default LoRA rank is 32; "if you're doing SL on a large dataset, you should use a larger rank"; LoraConfig fields: rank, seed, train_unembed, train_mlp, train_attn. A maximum rank is not stated on pages I read. | VERIFIED (max rank NOT FOUND) | .../tinker/lora-primer/, .../api-reference/types/loraconfig/ | 12-08 |
| Primitives: `forward_backward` + `optim_step` (train), `sample`, `compute_logprobs`, `save_state` (resume, includes Adam state), `save_weights_for_sampler` (sampling), `save_weights_external` (download), `create_lora_training_client`, `save_weights_and_get_sampling_client` | VERIFIED | .../tinker/sdk-cheatsheet/, .../tinker/howto/checkpoints/ | 12-08 |
| Loss functions pages: Cross-Entropy, Importance Sampling, PPO, CISPO, DRO, GSPO, StableReinforce (alpha), Custom | VERIFIED (nav list) | docs index | 12-08 |
| "Tinker receives only what you pass to the TrainingClient and the SamplingClient: tokens and loss inputs for training, and prompt tokens for sampling. Your data preparation and reward functions run on your machine." | VERIFIED | .../tinker/quickstart/ | 12-08 |
| Hosted sampling of the tuned model: yes. "OpenAI-compatible inference lets you sample from any Tinker base model or checkpoint through two endpoints ... /chat/completions and /completions. It is designed for testing your models, and you can also use it for production traffic." Anthropic-compatible API also exists. Labelled Beta. | VERIFIED | .../inference/openai/overview/ | 12-08 |
| Checkpoints can be used as `model` as `tinker://<run>/sampler_weights/<name>`; "runs on the base model it was trained on". | VERIFIED | same | 12-08 |
| Latency / throughput claims: NOT FOUND on pages read ("a more fully featured offering with higher throughput and interactivity" is future work per the one-year post). | NOT FOUND | .../news/one-year-of-tinker/ | 12-08 |
| Source repos: tinker and tinker-cookbook are Apache-2.0 (GitHub API licence field). | VERIFIED | github.com/thinking-machines-lab/tinker, .../tinker-cookbook | 12-08 |

### Q2. Base models; "inkling-2-mini"

FOUND under the spelling "Inkling 2 Mini". Sources and facts:

| Claim | Status | URL |
|---|---|---|
| Maker: Thinking Machines Lab, Inc. ("Model provider: Thinking Machines Lab, Inc."), released "November 20, 2026" | VERIFIED | https://huggingface.co/thinkingmachines/Inkling-2-Mini (README) |
| "Inkling 2 Mini is a Mixture-of-Experts model with 26.4B total parameters, 3.4B active, and 5.4B weight activations per token to account for looping." Looped transformer: "running the middle layers of the model three times for every token". Docs table shows 26B total / 5.4B active. | VERIFIED | https://thinkingmachines.ai/news/inkling-2-mini/ ; docs models page |
| Modality: text and image in, text out ("Hybrid + Vision"). Audio is NOT supported on 2 Mini (Inkling and Inkling-Small have audio). | VERIFIED | HF README; .../cookbook/inkling/ |
| Licence: Apache-2.0 (HF README front matter, HF API `license:apache-2.0`, not gated). Plus a separate "Model Acceptable Use Policy" (last updated July 15, 2026) which applies to the weights and "controls" over the Terms for model use. | VERIFIED | HF README; https://thinkingmachines.ai/model-acceptable-use-policy/ |
| Context: HF says "up to 1M tokens" (config `model_max_length` 1048576). Tinker: train 64K or 256K, sample up to 1M. | VERIFIED | HF README; models page |
| Weights downloadable: yes, single checkpoint 19.5 GB safetensors (+0.64 GB mtp). "about 20GB, in mixed NVFP4 and MXFP8"; vendor-supported local hardware "Apple silicon devices with 32GB or more memory" or one DGX Spark; "32GB or more of VRAM recommended". | VERIFIED | HF README, HF API file sizes |
| Quantised local builds of the base: GGUF (ggml-org/Inkling-2-Mini-GGUF, Unsloth), MLX via mlx-lm, Ollama; "IQ4_NL ... fits in 32 GB". | VERIFIED (HF README, HF blog) | https://huggingface.co/blog/inkling2mini |
| Tinker ids and prices: see section 6 table. | VERIFIED | https://tinker-docs.thinkingmachines.ai/tinker/models/models_and_pricing/ ; https://thinkingmachines.ai/tinker/pricing/ |

Full Tinker lineup (41 rows incl. context variants; same page). Relevant small or cheap ones, with ids:

| Model | Total / active | Type | Tinker id | Train $ (64K or base) |
|---|---|---|---|---|
| Inkling 2 Mini | 26B / 5.4B (loops) | Hybrid+Vision, MoE | thinkingmachines/Inkling-2-Mini | 0.75 (free id: 0.00) |
| Qwen3.5-4B | 4B / 4B | Hybrid+Vision, dense | Qwen/Qwen3.5-4B | 0.737 |
| Qwen3.5-9B | 9B | Hybrid+Vision, dense | Qwen/Qwen3.5-9B | 1.463 |
| Qwen4-35B-A3B | 35B / 3B | Hybrid+Vision, MoE | Qwen/Qwen4-35B-A3B | 0.65 |
| Nemotron-3.5-Lightning-30B-A3B | 30B / 3B | Hybrid, MoE | nvidia/NVIDIA-Nemotron-3.5-Lightning-30B-A3B-BF16 | 0.44 (50% off, limited-time) |
| GPT-OSS-20B | 21B / 3.6B | Reasoning | openai/gpt-oss-20b | 0.396 (retiring Dec 14, 2026) |
| Qwen3-8B | 8B | Hybrid | Qwen/Qwen3-8B | 0.44 (retiring Dec 14, 2026) |

Per-model licences: only Inkling's is read (Apache-2.0). Other models' licences are NOT FOUND on Tinker's pages; the Terms put them on the customer: Section 1(g) "Your right to use Third-Party Models is governed under their own terms ... We are not party to any Third-Party Model Terms." Dec 14, 2026 retirements: Inkling, Nemotron-3-Ultra, GPT-OSS-20B, Qwen3-8B, Qwen3.5-*-Base (model list page).

Searched for other spellings ("inkling-2-mini", "Inkling-2-Mini", "Inkling 2 Mini"): all resolve to the one model above. No other candidate needed.

### Q3. Free tier

| Claim | Status | URL |
|---|---|---|
| Row "Inkling 2 Mini (free)", context 64K, prefill/cached/sample/train all $0.00 | VERIFIED | https://thinkingmachines.ai/tinker/pricing/ |
| Footnote: "To use the free tier, select the model ID thinkingmachines/Inkling-2-Mini:peft:65536:free. Free training and sampling have a 64K context limit and are subject to rate limits. Requests may be throttled when those limits are reached. To exceed the free-tier rate limits, use a paid model ID ... Prepaid accounts must have a positive balance to use the free tier." | VERIFIED | same; also docs models page footnote 1 |
| Rate-limit numbers (requests, tokens, concurrent): NOT FOUND (not published on pages read; the console may show them) | NOT FOUND | pricing, docs, support |
| Time limit or end date of the free tier: NOT FOUND | NOT FOUND | same |
| No waitlist for the training product: "The waitlist is over! Everybody can use Tinker now" (Dec 12, 2025). Waitlist remains only for Tinker Serving. | VERIFIED | https://thinkingmachines.ai/news/tinker-general-availability/ |
| Billing precondition: "training and sampling requests are rejected until the organization has a balance (see Billing) or an enterprise agreement". Quickstart: "Set up payment info in Billing". So a payment method/prepaid balance is required even for the free model id. Minimum top-up amount and whether a card is mandatory: needs the owner's account (console at tinker-console.thinkingmachines.ai). | VERIFIED (amounts NOT FOUND) | .../tinker/data-model/ ; .../tinker/quickstart/ |
| Who qualifies: any organisation (a personal org is auto-created at first sign-in). Region/age eligibility: see Q5. | VERIFIED | data-model page |
| Free storage: "free checkpoint storage up to 100 GB or 100 checkpoints per organization"; when reached "your session saves one last checkpoint and stops". | VERIFIED | https://tinker-docs.thinkingmachines.ai/administration/checkpoint-storage-pricing/ |
| Credits/grants: Teaching grants "$250 in free credits per student"; research grants "starting at $5,000" (Oct 29, 2025 post; later "Safety Research Grants" and "Interactivity Research Grants" posts exist, not read). Startup grant: NOT FOUND. Terms 2: free Prepaid Credits may be offered "as a promotional offer" or "grant"; credits "expire one year after the date of purchase or issuance". | VERIFIED (startup NOT FOUND) | https://thinkingmachines.ai/news/tinker-research-and-teaching-grants/ ; Terms s.2 |

### Q4. Prices beyond the free tier (as of October 19, 2026, per 1M tokens)

Source: https://thinkingmachines.ai/tinker/pricing/ and docs models page, VERIFIED. Columns: prefill / cached prefill / sample / train. "Mixture-of-experts models are priced by active parameters." Forward-only passes from a training client are billed at the train rate. Extended (256K) context raises the train price only.

| Model | Prefill | Cached | Sample | Train 64K | Train 256K |
|---|---|---|---|---|---|
| Inkling 2 Mini | 0.15 | 0.015 | 0.50 | 0.75 | 1.50 |
| Inkling 2 Small | 0.30 | 0.03 | 1.00 | 1.50 | 3.00 |
| Inkling-Small | 0.58 | 0.116 | 1.44 | 1.73 | 3.47 |
| Inkling (retiring Dec 14) | 1.87 | 0.374 | 4.68 | 5.61 | 11.23 |
| Qwen3.5-4B | 0.10 | 0.02 | 0.50 | 0.737 | 1.34 |
| Qwen3.5-9B | 0.30 | 0.06 | 0.807 | 1.463 | n/a |
| Qwen4-35B-A3B | 0.12 | 0.012 | 0.96 | 0.65 | 0.92 |
| Nemotron-3.5-Lightning-30B-A3B (50% off) | 0.184 | 0.0368 | 0.495 | 0.44 | 0.80 |

Storage: "$0.10 / GB / month" for all checkpoint storage once on the paid plan, "including the first 100 GB". Serverless inference (Beta, Tinker Serving, Inkling 2 Small / Inkling / Inkling-Small only): Inkling 2 Small $0.30 in / $0.03 cached / $1.00 out. Example arithmetic (mine): training on 20M tokens on Inkling 2 Mini at 64K = 20 x $0.75 = $15; 100M sampled output tokens = 100 x $0.50 = $50.

### Q5. The Terms (https://thinkingmachines.ai/legal/terms/, "Service Terms of Use", "Last updated January 10, 2026"; VERIFIED 12-08)

Caution: the Terms date predates Inkling (July 2026); a newer version may exist behind the console sign-up. Enterprise Agreement overrides these terms.

| Topic | Clause (quoted) |
|---|---|
| Ownership of tuned weights/adapters | s.3(b): "Customer retains all right, title and interest in and to any Customer Models and Customer Datasets, and any improvements thereto." And: "To the extent you use any Company Models ... Company retains ownership of ... the base Company Model ..., but Company does not claim ownership in any incremental changes you create to the base Company Model to create Fine-Tuned Models." Third-party base models "are owned by the applicable third-party provider." |
| Download and run elsewhere | s.1(d): you may use "Fine-Tuned Models that you download for use within your own environment for your lawful purposes, including lawful commercial or production purposes". s.1(f): "Available Weights" are open Models "that exist as of the Last Updated Date" which "we specify as available for access, storage and download", "as well as any modifications thereof"; "the weights and parameters for any Company Models made available now or in the future are not considered Available Weights hereunder unless we expressly agree otherwise in writing". Inkling is a Company Model. This conflicts in reading with the Apache-2.0 licence and the docs' export path; unresolved. The Model AUP (July 15, 2026) says it controls on conflict for use of Model Materials. |
| Training on our data, retention | s.3(c): "we will not use, copy or share any of your Customer Content (including your Customer Datasets) to develop or improve our technologies. For instance, we will not use your Customer Content for model training or fine-tuning." "We retain the Customer Content only to the extent necessary in connection with the Purpose, and we have the right (but not the obligation) to remove any Customer Content". s.1(c): limited licence to "access, use, host, copy and reproduce your Customer Datasets as needed to provide the Services". Product page: "Your data is your own. We do not train on your content." Usage Data (excl. content) is theirs for any lawful purpose (s.3(d)). |
| Monitoring | s.1(e): "Company has the right (but not the obligation) to monitor, including through automated or manual review, your use of the Services and any Customer Content". DPA Annex 2 lists "OpenAI, Moderation API, Global" as a subcontractor. |
| Deletion | DPA s.11: "At Customer's written direction, Company shall delete or return all Personal Data ... at the end of the provision of the Services". Docs: data deletion requests by email (support page); checkpoints have TTLs and "kept until you delete it". |
| Resale, sublicensing, serving to third parties, competing | s.1(a): licence is "non-sublicensable ... solely for your internal business purposes, including commercial or production purposes, such as in connection with your products or services". AUP (Exhibit A): no "Copy, rent, lease, sell, loan, transfer, assign, license or purport to sublicense, resell, distribute ... any part of the Services"; no "Buy, sell or transfer API keys"; no use "in competition with us, to develop competing products or services, for benchmarking or competitive analysis of the Service"; no "commercial solicitation". s.3(c): "you shall not ... represent that Output was human-generated". Docs OpenAI page says Tinker Serving can "Serve your models to your own users". Reading (mine, not the vendor's): selling a tuned model or hosting our end users' outputs is plausible, reselling Tinker access or training-as-a-service on their API is the risky part. Needs a written answer. |
| Base-model licence pass-through | s.1(g) (quoted in Q2). |
| Sensitive data | AUP: no uploading "information that you know or reasonably should know is from or about children under the age of 13 ... or that includes health information, financial information, or other categories of sensitive information". DPA Annex 1: "No sensitive data is intended to be transferred." |
| Rate limits, quotas | s.1(i): Company may "throttle, limit, suspend or terminate your access to the Services at any time without notice". Beta services "may not be sufficiently available or suitable for commercial use" (s.1(a)). No SLA clause found. |
| Data residency, regions | DPA Annex 2 subprocessors: "Google Cloud ... Global; Cloudflare ... Global; WorkOS ... USA; OpenAI Moderation API ... Global". Privacy notice: "We are based in the United States"; data may be "transferred to, stored and processed in the United States". No regional choice or EU residency commitment found. SCCs apply for GDPR transfers (DPA s.12). Home page mentions customer-managed encryption, audit logs, project permissions for organisations. |
| Confidentiality | s.4: 5 years after termination (perpetual for trade secrets); "Your confidential Customer Datasets will be considered your Confidential Information". The Services and the Terms are "our Confidential Information". |
| Indemnity | s.8(a): customer indemnifies Thinking Machines for breach, use of Services incl. "fine-tuning, development, access, or use of any Models", "Customer Datasets or Customer Content", Outputs. One-way: no vendor indemnity found. |
| Liability | s.9(b): cap "the greater of ... $100 or ... the fees paid ... in the twelve (12) months preceding". Warranties disclaimed "AS IS". |
| Termination and weights | s.6(b): "Either party may terminate ... at any time for any reason upon written notice". s.6(d): "commercially reasonable efforts to make ... Customer Content ... (and any Available Weights stored by Customer ...) available for export or download ... for a period of thirty (30) days" (not if terminated for our breach); after that they "may ... delete or overwrite". s.6(c): suspension without liability for data loss. |
| Eligibility (age, region) | No age minimum or regional list in the Terms. Trade controls s.10(h): not sanctioned, not "located, organized or resident in a country ... subject to comprehensive Trade Controls". Privacy notice s.8: "not intended for or directed at children under the age of 13". |
| Governing law | California; JAMS confidential arbitration in San Francisco, no class actions (s.10(c)). Price changes "effective immediately upon publishing" (s.2). Terms may be changed by updating the date (s.10(i)). Assignment on change of control to a competitor lets them terminate (s.10(a)). |

### Q6. "We don't yet have a good inference solution": concretely

| Claim | Status | URL |
|---|---|---|
| Export: `save_weights_external` then `get_external_weights_urls`; `tinker checkpoint download tinker://<run>/external_weights/<name>`. "Upload a plaintext PEFT LoRA adapter named adapter_model.safetensors, with the tensor names, shapes, and F32 dtype that Tinker exports". | VERIFIED | .../tinker/howto/checkpoints/ |
| Deployment guide: "Tinker trains LoRA adapters ... To serve a checkpoint outside Tinker, download it and use tinker_cookbook.weights". Two outputs: merged HF model ("loadable by transformers, vLLM, SGLang, or TGI") or PEFT LoRA adapter "to hot-swap adapters in vLLM or SGLang". "Merging is supported for every model family Tinker trains. PEFT adapter export depends on the serving framework supporting LoRA for that architecture". | VERIFIED | https://tinker-docs.thinkingmachines.ai/cookbook/deployment/ |
| The cookbook weights README support matrix (main branch, read today) lists Qwen3, Qwen3.5/3.6/3.8, GPT-OSS, Kimi-K2.6, DeepSeek V3.1, Nemotron. It does not mention Inkling; grep for "inkling" in the weights module files read returned 0. So Inkling 2 Mini adapter export is UNPROVEN (docs say "every family", code/matrix do not name it). A test needs the owner's account. | VERIFIED (absence) | github.com/thinking-machines-lab/tinker-cookbook, tinker_cookbook/weights/README.md |
| Inkling 2 Mini on Tinker: "LoRA trains one adapter per layer, shared by all three passes" (looped layers share a single adapter). Consequence (inference by me): a PEFT adapter must be served by a runtime that implements the looped architecture with LoRA; vLLM blog (day-0 support) does not mention LoRA. | VERIFIED quote; inference mine | github.com/thinking-machines-lab/tinker-cookbook/skills/inkling/SKILL.md ; https://vllm.ai/blog/2026-11-20-inkling2-mini |
| GGUF/MLX of a tuned adapter: Tinker docs do not describe it (NOT FOUND in docs index; deployment outputs are HF/PEFT only). Base-model GGUF/MLX exist (HF blog). A web search suggested llama.cpp's own LoRA converter; I did not confirm it for Inkling. | NOT FOUND | docs index; HF blog |
| Fireworks: Inkling 2 Mini serverless $0.15 in / $0.015 cached / $0.50 out, context 1040k; page says "Fine-tuning and LoRA: Supported" (fetch-tool paraphrase); docs "You can also upload and deploy LoRA models trained outside of Fireworks"; PEFT upload needs adapter_config.json + adapter_model.safetensors; "FP8 and FP4 quantized shapes do not support --enable-addons" (multi-LoRA); which bases accept imported adapters: NOT FOUND. Managed SFT/DPO "no longer accept new jobs". | VERIFIED (paraphrased by fetch tool) | https://fireworks.ai/models/fireworks/inkling-2-mini.md ; https://docs.fireworks.ai/fine-tuning/deploying-loras.md |
| Together: "Serverless LoRA inference (including Serverless Multi-LoRA) has been discontinued"; LoRA served on dedicated endpoints; Inkling not mentioned on that page. Together serves Inkling base (launch post 7/15/2026, per search). | VERIFIED (first); RELAYED (second) | https://docs.together.ai/docs/lora-training-and-inference |
| Baseten library page for Inkling 2 Mini: three hosted options, "Not mentioned" for LoRA. Modal: Inkling "available today as an OpenAI compatible shared endpoint" (search snippet, base only). OpenRouter: lists Inkling 2 Mini base (cheapest $0.0241/$0.0965 in/out per 1M, provider Chutes; fetch-tool summary). HF Inference Endpoints: not checked. None of these host a customer's adapter per their pages read. | VERIFIED (absence) / RELAYED | https://www.baseten.co/library/inkling-2-mini/ ; https://openrouter.ai/thinkingmachines/inkling-2-mini |
| Tinker's own production inference: Tinker Serving, "Beta ... available for Inkling and Inkling-Small only. If you're interested in production use, email us ... to join the waitlist." Endpoint `serving.thinkingmachines.dev/prod/oai/api/v1`, model `...:serving`, with your checkpoint `<serving id>;<path>`. Price table: Inkling-Small $0.30 in / $0.06 cached / $1.20 out; Inkling $1.00/$0.17/$4.05. SLA: NOT FOUND. Hosted sampling for Inkling 2 Mini checkpoints exists via the standard (non-Serving) OpenAI endpoint at sample prices. | VERIFIED | docs models page; .../inference/openai/overview/ |

### Q7. Distillation, tool/code RL, evaluation, small models

| Claim | Status | URL |
|---|---|---|
| Recipes: Model distillation ("on-policy distillation or SFT to transfer capability from a teacher model"), SDFT (self-distillation), Prompt distillation ("Internalizes long, complex instructions ... no longer need to be included in the prompt"), Tool use (Search-R1), Code RL (sandboxed execution, DeepCoder replication), Harbor RL (Terminal-Bench style tasks, sandbox), Multi-Agent RL, Verifiers RL, DPO/RLHF, Decision Models, True-Thinking Score, Forecasting | VERIFIED | https://tinker-docs.thinkingmachines.ai/cookbook/recipes/ |
| Evaluation: cookbook `run_benchmark`, `run_benchmarks` over built-in benchmarks (e.g. gsm8k), "Benchmarks Guide" and "Customizing Benchmarks". The word "inspect" (Inspect AI) was not found on the recipes page; `eval` doc has its own framework. | VERIFIED / "inspect" NOT FOUND | .../cookbook/eval/ |
| Small models for phones: Tinker's smallest are Qwen3.5-4B (dense) and, in the free tier, Inkling 2 Mini (~20 GB, not phone class). No docs on phone deployment. Anything below 4B (Llama 3.2 1B/3B) was retired June 12, 2026. | VERIFIED | models page "Retired Models" |
| Inkling 2 Mini's own pitch: "runs on a laptop"; local floor 32 GB RAM | VERIFIED | HF README |

## 3. NOT FOUND list

- Free-tier rate-limit numbers, minimum balance/top-up, whether a card is mandatory (console only; needs the owner's account).
- Any startup grant. Any Tinker latency numbers or SLA. Maximum LoRA rank.
- Tinker docs on GGUF or MLX export of an adapter. Any Inkling row in the cookbook weights support matrix.
- Per-model licences for non-Thinking-Machines models on Tinker (only the Terms' pass-through clause).
- A host whose own docs say it serves a LoRA adapter on Inkling 2 Mini (Fireworks closest). Hugging Face Inference Endpoints, Modal LoRA docs: not checked.
- Newer terms than "Last updated January 10, 2026"; Enterprise Agreement text; the "Security" page body (JS-rendered, empty to my fetch).

## 4. Questions for the owner (conservative defaults)

1. Is the "inkling-2-mini" you meant Thinking Machines' Inkling 2 Mini? Default: yes, and plan around its 26B / ~20 GB size, i.e. a laptop/server model, not a 2 GB phone model.
2. May the lead have the Tinker console read (sign-up, deposit size, free-tier rate limits)? Default: no account action until the owner does it; the free id still needs a positive prepaid balance.
3. Do we ask Thinking Machines in writing before February: (a) may we serve many users' tuned adapters, (b) are Inkling 2 Mini adapters downloadable given Terms s.1(f), (c) enterprise terms for a tuning service? Default: yes, ask; until answered, train only on data we own and treat paying-customer tuning on Tinker as not cleared.
4. Customer corpora will often be personal or sensitive (AUP excludes health/financial/sensitive data and under-13 data). Default: do not upload customer corpora to Tinker until cleared; use our own data for the Dec-Jan trials.
5. Style/on-device target (2 GB): Tinker's smallest tunable is Qwen3.5-4B, whose licence is not read here (a separate page's job). Default: plan the 2 GB path as a different research item; use Tinker for the harness/graph-learning tuning first.

## 5. Sources (all read 2026-12-08)

- https://thinkingmachines.ai/tinker/ ; https://thinkingmachines.ai/tinker/pricing/ ; https://thinkingmachines.ai/inkling/
- https://thinkingmachines.ai/legal/terms/ ; https://thinkingmachines.ai/legal/privacy/ ; https://thinkingmachines.ai/model-acceptable-use-policy/ ; https://thinkingmachines.ai/security/ (empty)
- https://thinkingmachines.ai/news/ ; /news/inkling-2-mini/ ; /news/one-year-of-tinker/ ; /news/tinker-general-availability/ ; /news/tinker-research-and-teaching-grants/
- https://tinker-docs.thinkingmachines.ai/ ; /tinker/models/models_and_pricing/ ; /tinker/model-deprecations/ ; /tinker/quickstart/ ; /tinker/sdk-cheatsheet/ ; /tinker/lora-primer/ ; /tinker/data-model/ ; /tinker/howto/checkpoints/ ; /tinker/howto/concurrency_async/ ; /tinker/cli/ ; /tinker/api-reference/types/loraconfig/ ; /changelog/sdk/ ; /administration/checkpoint-storage-pricing/ ; /inference/openai/overview/ ; /cookbook/deployment/ ; /cookbook/inkling/ ; /cookbook/recipes/ ; /cookbook/eval/ ; /support/
- https://huggingface.co/thinkingmachines/Inkling-2-Mini (page, README, config.json, API) ; https://huggingface.co/blog/inkling2mini ; https://vllm.ai/blog/2026-11-20-inkling2-mini
- https://github.com/thinking-machines-lab/tinker-cookbook (weights/README.md, skills/inkling/SKILL.md, file tree) ; GitHub API for both repos (licence)
- https://fireworks.ai/models/fireworks/inkling-2-mini.md ; https://docs.fireworks.ai/fine-tuning/deploying-loras.md ; https://docs.fireworks.ai/fine-tuning/fine-tuning-models ; https://docs.together.ai/docs/lora-training-and-inference ; https://docs.together.ai/docs/fine-tuning-faqs ; https://www.baseten.co/library/inkling-2-mini/ ; https://openrouter.ai/thinkingmachines/inkling-2-mini
- Web searches about Inkling 2 Mini adapters, hosts, GGUF export (results used only as pointers).
- Note: WebFetch pages are summarised by a small model; quoted lines for the vendor pages were also checked against raw HTML I fetched with curl, except where marked "paraphrase by fetch tool" (Fireworks, Together, Baseten, OpenRouter, docs index).
