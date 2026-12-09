# B. The post-training landscape as of 2026-12-08 (everything except Tinker itself)

Appendix to [the post-training research report](README.md). One researcher's page, kept as written on 2026-12-08 apart from path clean-up; the report's synthesis is the lead's. Every vendor fact carries its own status and URL.

Lead's correction: this page says "inkling-2-mini" was not found. It exists; appendix A found it on the vendor's own pages (Inkling 2 Mini, Thinking Machines, 26.4B mixture-of-experts, Apache-2.0). Read appendix A for that model and disregard this page's first question for the owner.

Researcher B. All facts read 2026-12-08. Method note: WebFetch passes a page through a small summarising model, so a "quote" below is what that tool returned from the page; where I could read the raw text (GitHub raw files, arXiv API, docs `.md` files, the Fireworks terms PDF through pdftotext) I say "raw". Nothing here is from memory. I signed up nowhere and called no paid API.

## 1. Answer in ten lines

1. The market moved to Tinker-shaped "bring your own training loop, we run the GPUs" services. Fireworks (Serverless Training API, with a "Migrate from Tinker" page) and Baseten (Serverless Loops, "Tinker-compatible API") both have one; Fireworks has a free tier, and Fireworks managed SFT/DPO "no longer accept new jobs". VERIFIED (sections 2.3 and 3).
2. OpenAI self-serve fine-tuning is closing: "no organization can create new self-serve fine-tuning jobs" from 2026-12-15, and never-before customers were blocked 2026-05-07. Not a candidate. Mistral's fine-tuning API is marked deprecated. HF AutoTrain is unmaintained. Predibase's URL now redirects to a Rubrik product page. VERIFIED.
3. Hosted per-token SFT on 0.8B-9B models is cheap: Together lists $0.34 per 1M tokens (SFT) for Qwen3.5 0.8B to 9B, but with a **$4.00 minimum charge per job**. Google Vertex lists Gemma 3 1B at $0.47 and 4B at $1.14 per 1M tokens. The minimum charge, not the token price, sets the cost of one small per-user job.
4. Rented GPUs: H100 80GB is $4.89/h (Lambda 1x), $4.29/h (Modal, per second), $2.89 to $4.39/h (RunPod pods), $8.00/h (Fireworks dedicated), $8.07/h (CoreWeave, derived from an 8-GPU price). Vast.ai prices are live-only (NOT FOUND on the static page).
5. Worked example (section 4): 300k tokens of one user's writing, 3 epochs, a 4B LoRA: about 0.9M training tokens; hosted $0.31 of tokens but a $4.00 floor on Together; rented H100 about 5 to 10 GPU-minutes, which is roughly $0.30 to $0.90. The GPU-time figures are my estimate from an assumed utilisation and are not measured.
6. A rank-16 adapter on a 4B dense model is about 33M parameters, about 66 MB in bf16 (arithmetic below). Rank 8 and 32 are half and double. So per-user adapters are small to ship (including to a phone) and to hold many of in memory.
7. Multi-LoRA serving on one shared base is mature in open software (vLLM, SGLang present; S-LoRA and Punica papers) but **LoRAX and TGI are archived or in maintenance mode** (VERIFIED), so vLLM is the default. Hosted per-user adapter serving is thin: Fireworks serverless LoRA is Preview, on request, 3 adapters per base per account; Together discontinued serverless multi-LoRA and offers multi-LoRA only on dedicated endpoints.
8. Terms for teacher outputs: OpenAI, Anthropic, Google all forbid using the service to build competing models (quoted in 2.2). DeepSeek's platform terms explicitly permit "training other models (such as model distillation)". Open-weight teachers under Apache-2.0 sidestep the question.
9. Evidence: for new facts, retrieval beats fine-tuning (Ovadia et al.), and fine-tuning on unknown facts raises hallucination (Gekhman et al.). For style, LoRA works but needs on the order of tens of thousands of tokens per author (Liu et al.: 5% and 35% of 80k tokens "inadequate"); small models (0.5B to 7B) were enough in one single-author study (InMyStyle, 2026), which also found style gains near zero by stylometric measures.
10. Not found or not verified: "inkling-2-mini" (nearest real name: "Inkling 2 Small"); Vast.ai live prices; OpenPipe, Nebius, Predibase current price pages; Fireworks weight export; Bedrock/Nova fine-tuning prices; vLLM hot-swap latency numbers; any measured training time on this project's own data.

## 2. Findings by question

### 2.1 Methods (one paragraph each; the decision table is in section 7)

**Supervised fine-tuning (SFT).** Train on (prompt, answer) pairs with the usual next-token loss. LIMA trained a 65B model on 1,000 curated examples and concludes "almost all knowledge in large language models is learned during pretraining, and only limited instruction tuning data is necessary" to teach format and style (arXiv 2305.11206, VERIFIED, abstract read via arXiv API 2026-12-08). Right tool: format, tone, tool-call syntax, house conventions.

**LoRA and successors.** LoRA freezes the base weights and trains low-rank matrices (arXiv 2106.09685). Current menu, from PEFT's own docs on `main` (raw `docs/source/developer_guides/lora.md`, `_toctree.yml`, 2026-12-08; PEFT version string in `src/peft/__init__.py` is `1.0.0.dev0`, licence Apache-2.0, all VERIFIED):
- QLoRA: LoRA on a 4-bit quantised frozen base (2305.14314). A training recipe, not a PEFT flag.
- rsLoRA: scale by alpha/sqrt(r) instead of alpha/r so higher ranks help (2312.03732); PEFT flag `use_rslora`.
- DoRA: split weight into magnitude and direction, LoRA on direction (2402.09353); PEFT lists "Variant: DoRA".
- LoRA+: different learning rate for A and B (2402.12354); PEFT has `create_loraplus_optimizer` in `peft.optimizers`.
- PiSSA: initialise from principal singular components, "converge more rapidly" (2404.02948); `init_lora_weights="pissa"`. The same doc also lists CorDA, EVA, Astra, LoftQ and a newer "MiCA" (minor components, arXiv 2604.01694) initialisation.
- VeRA: shared random matrices plus tiny trained scaling vectors, aimed at "deploying numerous per-user or per-task adapted models" (2310.11454). Smaller storage, but the abstract claims parity only on GLUE/E2E/image tasks and 7B-13B instruction tuning, not on style.
- PEFT's method list today also includes LoHa, LoKr, OFT, BOFT, AdaLoRA, X-LoRA, GraLoRA, TinyLoRA and about forty others; I read the list, not their papers. Which one is "most widely adopted" is not stated by PEFT: NOT FOUND. Default I would use: plain LoRA on all linear layers.
- Evidence on the quality gap: "LoRA Learns Less and Forgets Less" (2405.09673): in "standard low-rank settings, LoRA substantially underperforms full finetuning" on code and math, but forgets less and keeps more diverse generations. The Thinking Machines "LoRA Without Regret" post (RELAYED through search summaries and the TRL docs page; the primary page did not open for me) says LoRA matches full fine-tuning on small and medium datasets, if applied to all weight matrices. For a per-user style job (tens of thousands of tokens) we are well inside the small-dataset regime.

**Distillation.** Train a small student on a large teacher's outputs (Hinton et al. 1503.02531); on-policy variants train the student on its own samples scored by the teacher (GKD, 2306.13649); rationale distillation (2305.02301) shows a 770M T5 beating a few-shot 540B PaLM on one benchmark. DeepSeek-R1's abstract says reasoning patterns "can be systematically harnessed to guide and enhance the reasoning capabilities of smaller models" (2501.12948). Right tool: when a capability exists in a big model and must run in a small one (for us: a code-writing capability into an on-device model). Terms are in 2.2.

**Preference optimisation.** DPO (2305.18290) trains on chosen/rejected pairs without a separate reward model. Successors: SimPO (2405.14734, reference-free, length-normalised reward), ORPO (2403.07691, folds preference into SFT), KTO (2402.01306, needs only good/bad labels, not pairs). Tulu 3 (2411.15124) is the open recipe combining SFT, DPO and RL with verifiable rewards. Right tool: after SFT, when you can say which of two outputs is better (for style: the user's real text versus the model's draft). I did not read benchmarks comparing DPO successors; do not treat any as dominant.

**RL fine-tuning with verifiers (tool use, code).** GRPO (introduced in DeepSeekMath, 2402.03300) needs no value model; RLVR (Tulu 3) uses programmatic checks as the reward. Open tooling alive today (GitHub API, 2026-12-08, all pushed within 2026-11-27 to 2026-12-08; licences VERIFIED): TRL (`GRPOTrainer`, `AsyncGRPOTrainer` "graduates to the stable API", Apache-2.0); verl (Apache-2.0, multi-turn tool calling noted in READMEs found by search, RELAYED); OpenRLHF (Apache-2.0); Prime Intellect `verifiers` (environments, MIT) and `prime-rl` (async RL, LoRA, Apache-2.0); OpenPipe ART (Apache-2.0; GRPO for multi-step agents); NVIDIA NeMo RL (Apache-2.0); Axolotl (async GRPO). Baseten's docs show an RL example training Qwen3.5-4B to use shell and file tools in a sandbox "graded by a check the agent never sees" (docs `llms.txt`, raw). This is the closest public precedent for "write code that scripts the app, graded by a test".

**Continued pretraining (CPT).** Keep training with the plain language-modelling loss on a corpus. "Don't Stop Pretraining" (2004.10964) shows domain-adaptive pretraining helps in-domain tasks; "Simple and Scalable Strategies to Continually Pre-train" (2403.08763) says learning-rate re-warming, re-decaying and replay of old data match full retraining at 405M and 10B scale. LoRA on CPT: 2405.09673 compared LoRA with full training on 20B tokens and found LoRA worse. Right tool: very large private corpora (billions of tokens) in a specialised language; not a 300k-token user corpus.

**Retrieval versus tuning for an organisation's knowledge.** Ovadia et al. (2312.05934): "RAG consistently outperforms" unsupervised fine-tuning "both for existing knowledge encountered during training and entirely new knowledge", and models "struggle to learn new factual information through unsupervised fine-tuning". Gekhman et al. (2405.05904): new-knowledge examples "are learned significantly slower", and once learned they "linearly increase the model's tendency to hallucinate"; "fine-tuning teaches [models] to use [knowledge] more efficiently". Allen-Zhu and Li (2309.14316): knowledge is extractable only if augmented (paraphrase, shuffling) during pretraining; memorised but unaugmented knowledge can give "0% accuracy". Soudani et al. (2404.00213) test SFT for injecting recent facts using fact-based scaling; I read only the abstract. RAFT (2403.10131) trains the model to use retrieved documents and ignore distractors, a hybrid. Conclusion I draw (inference): sell "learn the org's knowledge" as retrieval over the corpus plus a small tuned model for tone and tool use; do not promise that tuning stores facts.

**Style transfer in small models.** Evidence read:
- Liu, Diddee, Ippolito, "StyleTunedLM" (2409.04574, full text raw via pdftotext): LoRA on Llama-2-7b for ten authors; "Our focus is on writers who already have some 1k-50k tokens of prior work"; training-size ablation on 80k tokens, three epochs: "Training with just 5% or 35% of the data leads to significantly low cosine similarity and accuracy", i.e. 4k and 28k tokens were inadequate in that setup; result "struggles with content memorization".
- InMyStyle (2607.29238, July 2026): LoRA rank 8, 3 epochs, Qwen2.5 0.5B to 7B, one author, 73 paragraphs; scores "plateau across model sizes (Q=0.689-0.695)"; but "authorship probabilities staying near the classifier's decision boundary (0.51-0.53) and stylometric improvement being near zero". So "small is enough" was shown for rewriting quality, not for style recovery. One author; weak evidence.
- Wang et al. (2509.14543): in-context imitation from a few samples works for news and email but "struggle[s] with nuanced, informal writing"; 400+ authors. So prompting alone is not enough for informal personal voice.
- 2610.03163 (Oct 2026): "fine-tuning buys most of the available style signal but forfeits fluency"; a hypernetwork predicting LoRA weights from a few examples gave the best trade-off. Interesting for zero-training per-user adapters; I read only the abstract.
- StyleAdaptedLM (2507.18294): train style LoRA on raw text with a base model, merge into an instruct model, so no paired data is needed.
- Not found: a study giving a minimum example count for a 1-4B model on informal personal writing. Treat 30k to 100k tokens as the plausible floor (inference from StyleTunedLM at 7B), to be measured.

### 2.2 Teacher terms of service (training on outputs)

| Provider | Clause (short quote) | Status | URL | Date |
|---|---|---|---|---|
| OpenAI Terms of Use | "What You Cannot Do": "Use Output to develop models that compete with OpenAI." Ownership: "you (a) retain your ownership rights in Input and (b) own the Output." No separate distillation clause found. | VERIFIED | https://openai.com/policies/terms-of-use/ | 2026-12-08 |
| Anthropic Commercial Terms | Section D.4: customer may not "access the Services to build a competing product or service, including to train competing AI models or resell the Services except as expressly approved by Anthropic". Section B: customer "owns its Outputs"; "Anthropic may not train models on Customer Content from Services." | VERIFIED | https://www.anthropic.com/legal/commercial-terms | 2026-12-08 |
| Google Gemini API terms (redirects to aistudio.google.com/docs/terms) | Use restriction: "You may not use the Services to develop models that compete with the Services". Tuning: "Google only uses content that you import or upload to our model tuning feature for that express purpose." Paid services: "Google doesn't use your prompts ... or responses to improve our products". | VERIFIED | https://aistudio.google.com/docs/terms | 2026-12-08 |
| DeepSeek Open Platform ToS | Section 4.2(3): inputs and outputs may be used for "training other models (such as model distillation)", "subject to your compliance to applicable law and our Terms"; 4.2(2): "We assign any rights, title, and interests ... in the Outputs of the Services to you." | VERIFIED | https://cdn.deepseek.com/policies/en-US/deepseek-open-platform-terms-of-service.html | 2026-12-08 |
| Open-weight teachers (Qwen3.5, Gemma 4) | Hugging Face metadata shows `license:apache-2.0` for Qwen3.5 0.8B/2B/4B and Gemma 4 E2B/E4B/31B. I did not read the LICENSE files or model-specific use policies. | RELAYED (HF API tags) | https://huggingface.co/api/models/Qwen/Qwen3.5-4B ; https://huggingface.co/api/models/google/gemma-4-E4B-it | 2026-12-08 |

Not read: OpenAI Services Agreement and Business Terms (enterprise API customers may be under different terms than the consumer Terms of Use), Google Cloud/Vertex terms, DeepSeek model licence. Conservative reading (inference, not legal advice): distilling from OpenAI, Anthropic or Google outputs into a model we sell is risky under these clauses; use an open-weight Apache-2.0 teacher or DeepSeek, or human-written data.

### 2.3 Hosted tuning services

Comparison table is in section 8. Key facts by vendor, each with status:

- **OpenAI.** Prices (https://developers.openai.com/api/docs/pricing, VERIFIED 2026-12-08): "Training" per 1M tokens, standard: gpt-4.1 $25.00, gpt-4.1-mini $5.00, gpt-4o $25.00, gpt-4o-mini $3.00; fine-tuned inference e.g. gpt-4.1-mini $0.80 in / $3.20 out. Page says "Fine-tuning is closed to new users. Existing users can continue training for the coming months." Methods on the guide page: SFT, vision fine-tuning, DPO (https://developers.openai.com/api/docs/guides/model-optimization, VERIFIED): "Eligible existing customers can create new training jobs until December 15, 2026". Deprecations page (https://developers.openai.com/api/docs/deprecations, VERIFIED): "Starting on this date, no organization can create new self-serve fine-tuning jobs"; 2026-05-07 "Organizations that have never run a fine-tuning job can no longer create one." RFT per-hour price and weight download: NOT FOUND on those pages. LoRA vs full: not stated. Ownership of tuned weights: not stated; weights are not downloadable as far as the pages show (absence, not proof).
- **Google Vertex / Gemini.** https://cloud.google.com/vertex-ai/generative-ai/pricing (VERIFIED, first 100k of 176k characters only): Gemini 3.5 Flash SFT $0.01 per 1,000 training tokens (= $10 per 1M), Gemini 3.1 Flash Lite $0.003 per 1,000; open models SFT per 1M tokens: Gemma 3 1B $0.47, 4B $1.14, 12B $1.82, 27B $6.83, Llama 3.2 1B $0.28, 3B $0.61, Qwen 3 4B $1.35. "training tokens ... dataset ... multiplied by your number of epochs." Tuned Gemini endpoint price: 1.5 times the base in non-global regions for Gemini 3.1 Flash Lite, 3.5 Flash and 3.5 Flash Lite. Tuning doc (https://docs.cloud.google.com/vertex-ai/generative-ai/docs/models/gemini-use-supervised-tuning, VERIFIED): "an adapter size" setting; "at least 100 to 500 examples"; JSONL in Cloud Storage; weight export not mentioned (NOT FOUND). Gemma 4 is not in the open-model tuning price rows I read.
- **Together AI.** Pricing page (https://www.together.ai/pricing, VERIFIED): per 1M training tokens, SFT / DPO, with minimum charge per job: Qwen3.5 0.8B, 2B, 4B, 9B $0.34 / $0.84 and **$4.00 minimum**; Qwen3.5 27B $1.05 / $2.62; Gemma 4 31B $1.05; Llama 3.1 8B $0.34; gpt-oss-20B $0.40; a second table on the same page lists the same small models at $0.38 / $0.94 (the page does not label which table is LoRA and which full; unresolved). Dedicated inference on-demand per GPU-hour: H100 $5.49, H200 $5.99, B200 $9.29. Docs (https://docs.together.ai/docs/fine-tuning/overview.md, raw/fetched): LoRA is default, full also offered; SFT and DPO managed, GRPO only through "post-training" on GPUs you provision "billed per GPU-minute" (rate not found). Weights: `tg fine-tuning download` gives `merged`, `adapter` or `model_output_path` (VERIFIED, https://docs.together.ai/docs/fine-tuning/deployment.md, raw). Serverless multi-LoRA: "Serverless LoRA inference (including Serverless Multi-LoRA) has been discontinued" (https://docs.together.ai/docs/lora-training-and-inference, VERIFIED). Multi-LoRA deployment on a dedicated endpoint: "Attaching an adapter adds nothing to the deployment's cost"; first request per adapter per replica waits while weights load; least-recently-used eviction; "usually takes under a minute" to attach (https://docs.together.ai/docs/post-training/multi-lora-deployment.md, raw). No numeric adapter cap found. Terms (https://www.together.ai/terms-of-service, VERIFIED): 7.2 "you exclusively own all right, title, and interest in Your Content and Output"; fine-tuned model ownership not expressly addressed; 3.2 ZDR: "the Company will not use your data and outputs to train models" if you enable ZDR; 4.3(c) no use "to develop a product or service that is competitive with the Company's products or services"; 4.3(d) no "resell ... the Services".
- **Fireworks AI.** Pricing (https://fireworks.ai/pricing, VERIFIED): Serverless Training API per 1M tokens (prefill / cached / sample / train): Qwen 3.6 35B A3B $0.45 / $0.09 / $1.335 / $2.14; Qwen 3.8 27B train $4.103; GLM 5.3 Flash train $8.89; no sub-10B models in the serverless pool. Dedicated Training "From $8.00 / GPU-hour"; on-demand H100 $8.00, H200 $8.00, B200 $13.00 per GPU-hour. Docs (raw): managed SFT/DPO "no longer accept new jobs"; free serverless tier for "Inkling 2 Small" and "GLM 5.3 Flash" ("Trainer tokens: Free", one active free run per model, "waits behind paid work") (https://docs.fireworks.ai/fine-tuning/training-api/free-training.md); serverless supports LoRA only; dedicated models include Qwen 3 0.6B, 4B, 8B, Qwen 3.5 9B, Ministral 3 3B, Gemma 4 E-series not listed (https://docs.fireworks.ai/fine-tuning/models.md). **Multi-LoRA / Specialized Model Inference** (https://docs.fireworks.ai/serverless/specialized-model-inference/overview.md, raw): "Preview and available on request"; pay "per token at the base model's price"; max LoRA rank 64; "Each account can load up to 3 LoRA adapters per base model at a time"; load under 5 minutes, first request under 1 minute; supported bases GLM 5.3 Flash, Kimi K3, Muse Glimmer 30B. Dedicated multi-LoRA (https://docs.fireworks.ai/fine-tuning/deploying-loras.md): "The number of adapters registered on a deployment has little effect on per-request performance"; TTFT "often +10-30%" versus live merge; BF16 shapes only. Terms (PDF "Terms of Service (7.10.26)" read raw): 3.2 "you own all right, title and interest in and to your Content"; 3.6 "We will not use your Content to train our own models or to improve the Service" but the ZDR commitment "does not apply to ... any training, fine-tuning, or agent features" (so retention for training jobs is different; see their Secure Training page, not read); 7 Fireworks owns "the Service, the Feedback, the Usage Data, and any Deliverables"; restrictions list: no use "in competition with us, to develop competing products or services" and no "resell". Weight export: NOT FOUND on pages read.
- **Baseten.** https://www.baseten.co/pricing/ (VERIFIED): Serverless Loops per 1M tokens (20% limited-time discount applied): Qwen3.6 35B-A3B train $1.71; GPU training per minute: H100 $0.10833 ($6.50/h), B200 $0.16633 ($9.98/h), A100 $0.06667 ($4.00/h), L4 $0.01414. Announcement (https://www.baseten.co/blog/introducing-serverless-loops/, VERIFIED): SFT and RL, "Tinker-compatible API", billing per token, "full access to download your weights in the standard Hugging Face Safetensors format", one-click deploy of the adapter, announced 2026-11-06. Multi-LoRA serving price: NOT FOUND ("adapter loaded alongside its base model" only). Terms not read.
- **CoreWeave Forge / W&B Serverless RL / OpenPipe.** CoreWeave pages (https://coreweave.com/forge-pricing/post-training, VERIFIED via fetch): serverless SFT and RL "$2.70/hr", "prorated by active training time"; inference, evaluation and storage billed separately; model distillation "Free during Private Preview". W&B docs redirect to docs.coreweave.com (not read). OpenPipe was acquired by CoreWeave on 2025-09-03 (RELAYED: usagepricing.com, latent.space search snippets); OpenPipe's own docs host did not resolve (NOT FOUND). ART (the open-source trainer) is live (GitHub API).
- **Predibase.** https://predibase.com/pricing redirects (301) to https://www.rubrik.com/products/rubrik-agent-cloud (VERIFIED redirect, page not read). Rubrik announced the acquisition 2025-06-24/25 (RELAYED, TechCrunch/SEC 8-K through search). Fine-tuning price: NOT FOUND. LoRAX (their multi-LoRA server) is "archived" on GitHub, last push 2026-05-28 (VERIFIED, GitHub API).
- **Mistral.** https://docs.mistral.ai/resources/deprecated/finetuning (VERIFIED): "This feature is deprecated and is no longer actively supported." Old terms: "minimum fee of $4" per job and "$2" per month storage per model. Per-token rates: NOT FOUND. Enterprise "custom models" only via sales (https://mistral.ai/pricing, VERIFIED).
- **AWS Bedrock.** https://aws.amazon.com/bedrock/pricing/ (VERIFIED, first 100k of 119k characters): customization of gpt-oss-20b and Qwen3 32B at "$80.00 per training hour", storage $1.95 per model per month; custom Qwen3 32B inference $0.20 / $0.78 per 1M in/out; Llama 2 13B $1.49 per 1M training tokens; custom model inference "per model unit per hour" $23.50 (Llama 2). RFT billed hourly (rate not in the part read). Nova rows: NOT FOUND in text read. SageMaker: not checked.
- **Nebius.** https://nebius.com/prices (VERIFIED): H100 $4.50, H200 $5.40, B200 $8.50 per GPU-hour on-demand; preemptible from $0.79 (H100/H200) and $0.99 (B200). Token Factory fine-tuning prices: the page returned HTTP 403, so NOT FOUND (needs the owner's browser or account).
- **Hugging Face AutoTrain.** Docs page says "This project is no longer maintained" and recommends Axolotl, TRL, or transformers.Trainer (https://huggingface.co/docs/autotrain/index, VERIFIED). Spaces GPU hourly (https://huggingface.co/pricing, VERIFIED): T4 $0.40, L4 $0.80, A10G small $1.00, L40S $1.80, A100 large $2.50; no H100 listed.
- **Modal (compute only).** https://modal.com/pricing (VERIFIED): per second, H100 $0.001192 (= $4.29/h), H200 $4.99/h, B200 $7.49/h, A100 80GB $2.69/h, L40S $1.99/h, A10 $0.99/h, T4 $0.54/h; Starter plan "$0 + compute / month" with $30 monthly free credits. Hourly figures are my multiplication by 3,600.

### 2.4 Open tooling (all VERIFIED from GitHub API and READMEs, 2026-12-08)

| Tool | Licence | Last push | What it does (README) |
|---|---|---|---|
| Hugging Face PEFT | Apache-2.0 | 2026-12-08 | LoRA and about 50 adapter methods; hotswap docs section exists |
| Hugging Face TRL | Apache-2.0 | 2026-12-08 | SFT, DPO, GRPO, AsyncGRPO trainers, PEFT integration |
| Unsloth | Apache-2.0 core; AGPL-3.0 for optional components such as the Studio UI (README "License") | 2026-12-08 | LoRA, QLoRA, full fine-tune, pretraining, GRPO, DPO, FP8; "2x faster with 70% less VRAM" is the vendor's claim, not verified; macOS app and CLI install listed |
| Axolotl | Apache-2.0 | 2026-12-08 | config-driven LoRA, QLoRA, full, async GRPO, NVFP4 LoRA, FSDP2 |
| LLaMA-Factory | Apache-2.0 (repo now `hiyouga/LlamaFactory`) | 2026-12-08 | CPT, SFT, reward modelling, PPO, DPO, KTO, ORPO, LoRA/QLoRA, rsLoRA, LoRA+, vLLM/SGLang inference |
| MLX-LM | MIT | 2026-12-04 | Apple silicon: `mlx_lm.lora` types `lora` (default), `dora`, `full`; QLoRA when the model is quantised; `mlx_lm.fuse` merges adapters, GGUF export limited to some families (https://github.com/ml-explore/mlx-lm/blob/main/mlx_lm/LORA.md, raw) |
| torchtune | BSD-3-Clause | 2026-11-19 | README: "Torchtune is no longer actively maintained" (wound down 2025). Do not adopt |
| HF AutoTrain Advanced | Apache-2.0 | 2026-11-20 | unmaintained (above) |
| verl | Apache-2.0 | 2026-12-08 | RL (PPO, GRPO, DAPO, etc.); moved to `verl-project/verl` |
| prime-rl, verifiers | Apache-2.0, MIT | 2026-12-08 | async RL; RL environments |
| OpenPipe ART | Apache-2.0 | 2026-12-08 | GRPO for multi-step agents |
| vLLM | Apache-2.0 | 2026-12-08 | serving with multi-LoRA (section 5) |
| SGLang | Apache-2.0 | 2026-12-08 | serving; its LoRA features not read |
| LoRAX | Apache-2.0, **archived** | 2026-05-28 | multi-LoRA server |
| TGI | Apache-2.0, **archived**, README: "now in maintenance mode" and recommends vLLM and SGLang | 2026-03-21 | |

Local-Mac training of a small LoRA is supported by MLX-LM; I ran nothing (rules). Whether MLX-LM trains Qwen3.5 (linear-attention layers) is NOT FOUND in the part of the doc I read; propose a one-hour check by the lead.

GPU rental prices (per GPU-hour, on-demand, USD, read 2026-12-08):

| Vendor | H100 80GB | H200 | B200 | A100 80GB | Cheap cards | URL |
|---|---|---|---|---|---|---|
| Lambda | $4.89 (1x SXM), $4.59 (8x), $3.79 (1x PCIe) | not listed | $7.99 (1x), $7.69 (8x) | $3.19 (8x) | A10 24GB $1.29; A6000 $1.09 | https://lambda.com/pricing |
| RunPod pods | $4.39 SXM secure, $2.69 community | $5.29 / $3.59 | $8.99 / $5.98 | $2.19 / $1.39 | RTX 4090 $0.89 / $0.34; L40S $1.09 / $0.79 | https://www.runpod.io/pricing |
| Modal (per second) | $4.29 | $4.99 | $7.49 | $2.69 | L40S $1.99; A10 $0.99; L4 $0.74 | https://modal.com/pricing |
| CoreWeave | $8.07 (derived: $64.56 / 8) | $8.14 (derived) | $14.38 (derived) | $4.24 (derived) | L40S $3.30 (derived) | https://www.coreweave.com/pricing |
| Nebius | $4.50 (preemptible from $0.79) | $5.40 | $8.50 | not read | | https://nebius.com/prices |
| Baseten training | $6.50 | not read | $9.98 | $4.00 | L4 $0.85, T4 $0.63 | https://www.baseten.co/pricing/ |
| Fireworks | $8.00 | $8.00 | $13.00 | | | https://fireworks.ai/pricing |
| Together dedicated | $5.49 | $5.99 | $9.29 | | | https://www.together.ai/pricing |
| Hugging Face Spaces | not listed | (Endpoints $5.00) | | $2.50 | L40S $1.80; A10G $1.00 | https://huggingface.co/pricing |
| Vast.ai | NOT FOUND (marketplace, "Prices set by supply and demand across 40+ data centers"; live cards did not load) | | | | | https://vast.ai/pricing |

## 3. The "Tinker-shaped" competitors, in one place

Because the other researcher covers Tinker, only what I could verify about alternatives: Fireworks "Migrate from Tinker" page exists and its cost-estimator page offers "compare Fireworks Dedicated with Tinker" (docs `llms.txt`, raw); Baseten Loops advertises a "Tinker-compatible API" and weight download; CoreWeave serverless SFT/RL is $2.70/h. None of the three lists a sub-10B base in its serverless token table that I read, except that Together's managed (non-Tinker-style) LoRA job covers Qwen3.5 0.8B to 9B. Fireworks's Inkling 2 Small is a 594B-parameter mixture-of-experts per press (RELAYED: letsdatascience.com, techenclave.com via search; I did not open the primary Thinking Machines page), far from a 2 GB on-device target.

## 4. Per-user cost to train (worked example; every input is labelled)

Inputs:
- A = 300,000 tokens of one user's writing (assumed: roughly 1,000 emails or posts of 300 tokens; StyleTunedLM used 80k and says 1k-50k tokens is the target population).
- E = 3 epochs (InMyStyle and StyleTunedLM both used 3).
- T = A x E = 900,000 training tokens. (Together and Vertex both bill dataset tokens x epochs: VERIFIED above.)
- Model: Qwen3-4B (4.0B parameters; its config read raw from Hugging Face: hidden 2560, 36 layers). LoRA rank 16 on all linear layers.

Hosted:
- Together, Qwen3.5 4B, SFT $0.34 per 1M: 0.9 x 0.34 = $0.306; the second table $0.38 gives $0.342. Both are below the **$4.00 minimum charge**, so the job costs $4.00.
- Vertex, Gemma 3 4B $1.14 per 1M: 0.9 x 1.14 = $1.03. Gemma 3 1B $0.47: $0.42. (No minimum seen; that does not prove none exists.)
- Fireworks serverless: only 27B+ models (Qwen 3.8 27B train $4.103 per 1M: 0.9 x 4.103 = $3.69, plus any prefill/sample meters for SFT that the page doesn't separate); free tier for GLM 5.3 Flash and Inkling 2 Small is capacity-limited.
- OpenAI: closed.

Rented GPU, my estimate (not measured):
- LoRA training FLOPs ~ 4 x N x T (forward 2N, backward through activations 2N; no weight-gradient pass for frozen weights), times about 1.33 if activation checkpointing recomputes the forward pass. This rule of thumb is mine, not a vendor figure.
- 4 x 4.0e9 x 9.0e5 = 1.44e16 FLOPs; x 1.33 = 1.9e16.
- H100 SXM peak bf16: NVIDIA lists "1,979 teraFLOPS" with the footnote "With sparsity" (https://www.nvidia.com/en-us/data-center/h100/, VERIFIED); dense is half by NVIDIA convention, about 990 TFLOPs (my inference; the page does not state it).
- At 10% to 30% utilisation (assumed; small-batch LoRA is usually in the lower part): 99 to 297 TFLOPs effective, so 1.9e16 / 2.97e14 = 64 s to 1.9e16 / 9.9e13 = 192 s.
- Add model load, tokenisation, adapter save: assume 3 to 7 minutes (assumed). Total 5 to 10 GPU-minutes.
- Cost = minutes x (price per hour / 60): Lambda 1x H100 $4.89/h = $0.0815 per minute, so 5 to 10 min = $0.41 to $0.82; Modal H100 $4.29/h = $0.0715/min, so $0.36 to $0.72; RunPod community H100 PCIe/SXM $2.69/h = $0.045/min, so $0.22 to $0.45 (community cards may not be suitable for customer data: policy question).
- Result: about $0.3 to $0.9 per user per job on rented GPUs, versus $4.00 floor on Together. At a thousand users the hosted floor is $4,000 versus roughly $300 to $900 of GPU time, if jobs are batched back to back so load time dominates less. Treat as an order of magnitude until a benchmark runs (proposed: one rented H100 hour, 20 synthetic users, measure wall time per job; not run).
- Mac option: MLX-LM can fine-tune on Apple silicon (VERIFIED it supports lora/dora/full). Time for a 4B model on this Mac: NOT MEASURED.

Adapter size on disk (LoRA adds r x (in + out) parameters per linear layer; my arithmetic, using configs read raw from Hugging Face):
- Per layer, Qwen3-4B (h=2560, q out 4096, kv out 1024, MLP 9728): q 2560+4096=6,656; k 2560+1024=3,584; v 3,584; o 4096+2560=6,656; gate 2560+9728=12,288; up 12,288; down 12,288. Sum 57,344 per unit rank; x 36 layers = 2,064,384 per unit rank.
- Qwen3-1.7B (h=2048, 28 layers, q 2048, kv 1024, MLP 6144): 38,912 x 28 = 1,089,536 per unit rank.

| Model | rank | trainable parameters | bf16 file | fp32 file |
|---|---|---|---|---|
| Qwen3-1.7B | 8 / 16 / 32 | 8.7M / 17.4M / 34.9M | 17 / 35 / 70 MB | 35 / 70 / 140 MB |
| Qwen3-4B | 8 / 16 / 32 | 16.5M / 33.0M / 66.1M | 33 / 66 / 132 MB | 66 / 132 / 264 MB |
| Llama-3.2-3B (config via unsloth mirror) | 8 / 16 / 32 | 12.2M / 24.3M / 48.6M | 24 / 49 / 97 MB | 49 / 97 / 195 MB |

Caveats: Qwen3.5 (the family Together and Fireworks list) uses a hybrid of linear-attention and full-attention layers (config `layer_types`), so its projection shapes differ and this arithmetic does not transfer exactly; embeddings are not adapted here. PEFT writes fp32 by default unless cast; the file may carry small extras. For a 2 GB-RAM phone the adapter is not the constraint; the base model is.

## 5. Per-user cost to serve in the cloud

Open software (VERIFIED, vLLM docs raw, `docs/features/lora.md`, and `vllm/config/lora.py` raw):
- `--enable-lora`, `--lora-modules name=path`; per-request `model` field selects the adapter. Config defaults: `max_loras = 1` ("Max number of LoRAs in a single batch"), `max_lora_rank = 16`, `max_cpu_loras = None`. Docs: set `--max-lora-rank` to the largest rank you serve, since "using a value much larger than needed wastes memory".
- Runtime load and unload endpoints `/v1/load_lora_adapter` and `/v1/unload_lora_adapter` require `VLLM_ALLOW_RUNTIME_LORA_UPDATING=True`; a `LoRAResolver` plugin loads an adapter on first request from a local directory or S3-style source; `load_inplace` replaces a same-named adapter. The docs say the HF Hub resolver is "insecure and not intended for use in production environments".
- Hot-swap latency numbers: NOT FOUND in vLLM docs. Fireworks states under 5 minutes to load onto serverless and under 1 minute for the first request; Together states under a minute to attach, with a first-request wait.
- Papers: S-LoRA (2311.03285) "serve thousands of LoRA adapters on a single GPU or across multiple GPUs with a small overhead", adapters in main memory, fetched to GPU on demand; Punica (2310.18547) "12x higher throughput" with "only adding 2ms latency per token" (2023 numbers on 2023 hardware).
- Memory per adapter: equals the file size at the served dtype, 66 MB for rank 16 on Qwen3-4B in bf16 (section 4). A 4B bf16 base is about 8 GB (4.0e9 x 2 bytes; my arithmetic). So a 1,000-user fleet's adapters, 66 GB, fit in host RAM of one server; only the adapters in the current batch need GPU slots.
- Cost model (mine): monthly GPU cost = price per hour x 730 hours; per user = that divided by users per GPU. One Lambda H100 at $4.89/h = $3,570/month; at an assumed 1,000 active-enough users per GPU, about $3.57 per user per month; at 100 per GPU, $35.70. Users per GPU depends on request rate and is the unknown; no vendor figure was found for it. The cheap fix is that on-device inference makes this term zero, which is the owner's stated reason for small on-device models.

Hosted per-user adapter serving, as of 2026-12-08:

| Service | Multi-LoRA on shared base | Price | Limit |
|---|---|---|---|
| Fireworks serverless (Specialized Model Inference) | yes, Preview, on request | "per token at the base model's price" | 3 adapters per base per account (more by contacting support); rank 4-64; 3 supported bases |
| Fireworks dedicated | yes | GPU-hour (H100 $8.00) | no numeric cap in the page read; throughput and TTFT penalty |
| Together dedicated | yes | dedicated GPU-hour (H100 $5.49); adapter attach "adds nothing to the deployment's cost" | cap not stated; LRU eviction per replica |
| Together serverless | discontinued | | |
| Baseten | adapter "loaded alongside its base model"; price and limits NOT FOUND | | |
| Vertex, Bedrock, Mistral, Nebius | NOT FOUND in pages read | | |

A per-user service of thousands of adapters is therefore best self-run on vLLM today (or by negotiation with Fireworks), not bought per token off the shelf.

## 6. NOT FOUND list

- "inkling-2-mini": not on Fireworks's model list (`docs.fireworks.ai/fine-tuning/models.md`, raw), not in press search results. Nearest real names: "Inkling 2 Small" (Fireworks model id `inkling-2-small`, free serverless training tier) and the earlier "Inkling Small". See owner question 1.
- OpenAI RFT hourly price and model list; OpenAI tuned-weights ownership and download.
- Vertex tuned-weight export; Vertex multi-adapter serving.
- Fireworks weight download; Fireworks managed-terms on training-data retention (Secure Training page not read).
- Together GRPO per-GPU-minute rate; Together multi-LoRA numeric cap.
- Baseten multi-LoRA price and terms.
- Nebius Token Factory prices (HTTP 403); OpenPipe pricing and docs (host did not resolve); Predibase pricing (redirect).
- Bedrock Nova customisation prices; SageMaker.
- Vast.ai live prices; Lambda H200 (not listed).
- vLLM adapter hot-swap latency and memory-per-adapter measurements; any measured training time.
- A study with a minimum example count for style in a 1-4B model on informal writing.
- Which PEFT variant is "most widely adopted" in 2026.
- Primary page of "LoRA Without Regret" (search tool could not open it; secondary sources only).

## 7. Decision table: when each method is the right tool

| Need | Use | Why (source) | Do not use when |
|---|---|---|---|
| Output format, tool-call syntax, house tone | SFT with LoRA (rank 8-32, all linear layers) | LIMA: format learned from ~1,000 examples; LoRA ~ full on small data | you need new facts |
| A user's personal voice | LoRA SFT on 30k+ tokens of their text, plus retrieval for facts | StyleTunedLM: 4k and 28k tokens inadequate at 7B; InMyStyle: style gain near zero on stylometry | the user has under ~10k tokens: use prompting with samples, or a predicted-adapter method (2610.03163, unproven) |
| Org knowledge | Retrieval (RAG); optionally RAFT-style tuning to use retrieved text | Ovadia; Gekhman; Allen-Zhu | promising that tuning "memorised" the corpus |
| Big-model skill into small model | Distillation from a teacher whose terms allow it (open-weight Apache-2.0, DeepSeek) | GKD; DeepSeek-R1; terms table 2.2 | teacher is OpenAI, Anthropic or Google and the student is sold |
| Which of two outputs is better | DPO or SimPO/KTO after SFT | DPO paper; Tulu 3 | no preference signal |
| Code/tool task with a checkable result | RL with verifiable reward (GRPO) via TRL, verifiers + prime-rl, ART, or a hosted loop | DeepSeekMath; Tulu 3 RLVR; Baseten rl-tool-agent example | no reliable verifier |
| Huge private corpus (billions of tokens) | Continued pretraining (full, with replay) | 2403.08763; LoRA underperforms for CPT (2405.09673) | corpus is a few hundred thousand tokens |
| Thousands of per-user adapters | LoRA (or VeRA for storage) served multi-LoRA on shared base | S-LoRA, Punica, vLLM | adapters of different bases |

## 8. Hosted services comparison table (all prices USD; date read 2026-12-08)

| Service | Unit price (small model) | Tuned | Base models relevant to us | Weights download | Ownership / data / resale terms | Multi-LoRA serving | Source status |
|---|---|---|---|---|---|---|---|
| OpenAI | $3.00 to $25.00 per 1M training tokens (4o-mini to 4.1) | not stated | gpt-4.1(-mini), 4o | not stated | 3 Output owned by user; competing-model ban | no | VERIFIED; closing 2026-12-15 |
| Vertex/Gemini | Gemma 3 1B $0.47, 4B $1.14, Llama 3.2 1B $0.28 per 1M; Gemini Flash $10 per 1M | adapter size setting | Gemma 3, Llama 3.2, Qwen 3 4B-32B, Gemini | not found | no training on tuning data beyond tuning; competing-model ban | not found | VERIFIED (pricing partial read) |
| Together | $0.34 SFT per 1M (0.8B-9B) with $4.00 minimum | LoRA default, full | Qwen3.5 0.8B-9B, Gemma 4 31B, Llama 3.1 8B | yes (merged/adapter) | user owns Content and Output; ZDR option; resale and competing-product bans | dedicated only; serverless discontinued | VERIFIED |
| Fireworks | serverless train $2.14 to $8.89 per 1M (27B+); dedicated $8/GPU-h | LoRA (serverless), LoRA/full (dedicated) | Qwen 3.x, GLM 5.3 Flash, Inkling 2 Small, Qwen 3 0.6B-8B (dedicated) | not found | user owns Content; Fireworks owns Deliverables and Usage Data; competing and resale bans | serverless Preview, 3 per base; dedicated | VERIFIED |
| Baseten | Loops $1.71 per 1M (35B-A3B); GPU $6.50/h H100 | LoRA | open-weight models, 256k ctx | yes (safetensors) | not read | not found | VERIFIED |
| CoreWeave Forge (OpenPipe, W&B) | $2.70/GPU-h serverless SFT/RL | not stated | not listed | not stated | not read | not stated | VERIFIED (thin) |
| Mistral | $4 min, $2/month storage (old) | not stated | | not stated | | | fine-tuning deprecated |
| Bedrock | $80/training hour (gpt-oss-20b, Qwen3 32B); $1.95/month storage | not stated | | not stated | not read | Provisioned Throughput | VERIFIED (partial) |
| Nebius | GPU $4.50/h H100 | | | | | | token prices NOT FOUND |
| Predibase | | | | | | LoRAX archived | NOT FOUND, redirects to Rubrik |
| HF AutoTrain | free software, Spaces GPU $0.40 to $2.50/h | | | local | | | unmaintained |
| Modal | $4.29/h H100 per second; $30/month free credits | compute only | | n/a | not read | n/a | VERIFIED |

## 9. Questions for the owner (each with a conservative default)

1. "inkling-2-mini" could not be found anywhere I looked. Did you mean "Inkling 2 Small" (the Fireworks free-tier model, 594B MoE by press) or a smaller model not yet listed? Default: assume Inkling 2 Small for the cloud-side learning and a separate 1-4B open model for on-device.
2. Do we accept a policy of never distilling from OpenAI, Anthropic or Google outputs into a model we sell? Default: yes; use open-weight Apache-2.0 teachers, DeepSeek (its terms permit it) or human-written data, and ask counsel before changing.
3. For the per-user adapter service, may we plan to self-run vLLM on rented GPUs (not hosted per-token multi-LoRA)? Default: yes, since hosted per-user serving is limited to 3 adapters per base on Fireworks serverless and dedicated-only elsewhere.
4. Is community-cloud hardware (RunPod community, Vast) acceptable for customers' writing? Default: no; secure-cloud or Lambda/Modal only.
5. Is it acceptable to price the first version as "style plus retrieval" and not promise factual memory from tuning? Default: yes (section 2.1 evidence).
6. May the lead spend about one rented H100 hour (about $5) on a benchmark to replace my estimated training time? Default: not until the owner approves; the benchmark is proposed only.

## 10. Sources (all fetched 2026-12-08; "raw" = read directly, otherwise through WebFetch)

Vendor and terms pages: https://developers.openai.com/api/docs/pricing ; https://developers.openai.com/api/docs/guides/model-optimization ; https://developers.openai.com/api/docs/guides/reinforcement-fine-tuning (no RFT facts found) ; https://developers.openai.com/api/docs/deprecations ; https://openai.com/api/pricing/ (no fine-tuning content) ; https://openai.com/policies/terms-of-use/ ; https://www.anthropic.com/legal/commercial-terms ; https://policies.google.com/terms/generative-ai/use-policy (nothing on competing models) ; https://aistudio.google.com/docs/terms ; https://cdn.deepseek.com/policies/en-US/deepseek-open-platform-terms-of-service.html ; https://cloud.google.com/vertex-ai/generative-ai/pricing ; https://docs.cloud.google.com/vertex-ai/generative-ai/docs/models/gemini-use-supervised-tuning ; https://www.together.ai/pricing ; https://www.together.ai/terms-of-service ; https://docs.together.ai/docs/fine-tuning-overview ; https://docs.together.ai/docs/lora-training-and-inference ; https://docs.together.ai/llms.txt (raw) ; https://docs.together.ai/docs/fine-tuning/deployment.md (raw) ; https://docs.together.ai/docs/post-training/multi-lora-deployment.md (raw) ; https://fireworks.ai/pricing ; https://fireworks.ai/terms-of-service (redirect to a Sanity-hosted PDF, read raw with pdftotext) ; https://docs.fireworks.ai/fine-tuning/fine-tuning-models ; https://docs.fireworks.ai/fine-tuning/deploying-loras ; https://docs.fireworks.ai/llms.txt (raw) ; https://docs.fireworks.ai/serverless/specialized-model-inference/overview.md (raw) ; https://docs.fireworks.ai/fine-tuning/training-api/free-training.md (raw) ; https://docs.fireworks.ai/fine-tuning/training-api/serverless.md (raw) ; https://docs.fireworks.ai/fine-tuning/models.md (raw) ; https://docs.fireworks.ai/fine-tuning/cost-estimator.md (raw) ; https://www.baseten.co/pricing/ ; https://www.baseten.co/blog/introducing-serverless-loops/ ; https://docs.baseten.co/llms.txt (raw) ; https://coreweave.com/forge-pricing/post-training ; https://www.coreweave.com/pricing ; https://docs.mistral.ai/resources/deprecated/finetuning ; https://mistral.ai/pricing ; https://aws.amazon.com/bedrock/pricing/ ; https://nebius.com/prices ; https://tokenfactory.nebius.com/organization/prices (403) ; https://predibase.com/pricing (redirect) ; https://huggingface.co/docs/autotrain/index ; https://huggingface.co/pricing ; https://modal.com/pricing ; https://lambda.com/pricing (via lambda.ai redirect) ; https://www.runpod.io/pricing ; https://vast.ai/pricing ; https://www.nvidia.com/en-us/data-center/h100/ ; https://docs.openpipe.ai/pricing/pricing (did not resolve).

Software (raw): https://raw.githubusercontent.com/huggingface/peft/main/docs/source/developer_guides/lora.md ; .../peft/main/docs/source/_toctree.yml ; .../peft/main/src/peft/__init__.py ; https://raw.githubusercontent.com/vllm-project/vllm/main/docs/features/lora.md ; .../vllm/main/vllm/config/lora.py ; https://raw.githubusercontent.com/predibase/lorax/main/README.md ; .../huggingface/text-generation-inference/main/README.md ; .../meta-pytorch/torchtune/main/README.md ; .../unslothai/unsloth/main/README.md ; .../axolotl-ai-cloud/axolotl/main/README.md ; .../hiyouga/LlamaFactory/main/README.md ; .../huggingface/trl/main/README.md ; .../PrimeIntellect-ai/prime-rl/main/README.md ; .../ml-explore/mlx-lm/main/README.md and mlx_lm/LORA.md ; GitHub API repository metadata (licence, archived, pushed_at) for unslothai/unsloth, axolotl-ai-cloud/axolotl, ml-explore/mlx-lm, hiyouga/LlamaFactory, meta-pytorch/torchtune, huggingface/trl, huggingface/peft, predibase/lorax, huggingface/text-generation-inference, vllm-project/vllm, sgl-project/sglang, S-LoRA/S-LoRA, verl-project/verl, OpenRLHF/OpenRLHF, PrimeIntellect-ai/verifiers, PrimeIntellect-ai/prime-rl, NVIDIA-NeMo/RL, huggingface/autotrain-advanced, OpenPipe/ART ; Hugging Face model API and config.json for Qwen/Qwen3-1.7B, Qwen3-4B, Qwen3.5-0.8B/2B/4B, google/gemma-4-E2B-it, E4B-it, unsloth/Llama-3.2-3B.

Papers (arXiv API abstracts, raw): 2106.09685, 2305.14314, 2402.09353, 2312.03732, 2402.12354, 2404.02948, 2310.11454, 2405.09673, 2305.18290, 2405.14734, 2403.07691, 2402.01306, 2402.03300, 2312.05934, 2405.05904, 2404.00213, 2305.11206, 2409.04574 (full text), 2607.29238, 2610.03163, 2507.18294, 2509.14543, 2311.03285, 2310.18547, 2306.13649, 1503.02531, 2501.12948, 2305.02301, 2403.10131, 2309.14316, 2004.10964, 2403.08763, 2411.15124.

Secondary (RELAYED only, via WebSearch snippets): Thinking Machines "LoRA Without Regret" (thinkingmachines.ai/blog/lora/, HF TRL docs page), Rubrik-Predibase and CoreWeave-OpenPipe acquisition coverage, Inkling 2 Small press coverage (letsdatascience.com, techenclave.com, the-decoder.com).
