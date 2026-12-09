# F. The product: what could be sold in February, to whom, at what cost

Appendix to [the post-training research report](README.md). One researcher's page, kept as written on 2026-12-08 apart from path clean-up; the report's synthesis is the lead's. Every vendor fact carries its own status and URL.

Researcher F, post-training research program. Read 2026-12-08. Status words: VERIFIED (read on the primary source today), RELAYED (a secondary source), NOT FOUND. Repository facts come from the lane at origin/main (docs/ files named below). "ASSUMPTION" marks a number I chose, never a fact. Nothing was run, signed up for or downloaded.

## 1. Answer in ten lines

1. The smallest sellable thing is a style adapter, not an organisation brain: (a) "your writing style" LoRA from the user's own documents, delivered to the phone. It is cheap to make (about $0.22 to $2.21 of hosted training for 100k to 1M tokens of text, or about $1 on a rented H100) and costs us almost nothing to serve if inference is on the phone.
2. "Learning an org's knowledge" by tuning is the wrong promise. Two papers say fine-tuning acquires new facts poorly and raises hallucination; retrieval beat it on both old and new knowledge (arXiv 2312.05934, 2405.05904). Sell retrieval plus a style adapter; promise tone, not recall.
3. The owner's edge argument is half right. With LoRA on a shared base the cloud keeps almost all its batching economy: S-LoRA throughput moved only 8.05 to 7.61 req/s from 5 to 2000 adapters on one A100 (-5.5%). What is lost is not throughput but the idle floor of a dedicated GPU and vendor rules: Together discontinued serverless multi-LoRA, Fireworks caps a multi-LoRA deployment at 100 adapters and bills GPU-seconds. At small scale the cloud is a fixed cost of $1,600 to $5,840 a month per GPU. The argument is stronger for full per-user fine-tunes (one model each, no sharing) and weakest for LoRA at scale.
4. On-device serving makes marginal cost to us zero, but the quality ceiling is a 1 to 4B model, the phone must hold it (repo: Qwen3.5-2B Q4 is 1,281 MB; Gemma 4 E2B drops to 18 to 27 tok/s sustained), and nobody has measured our phone.
5. Training on the phone is possible but slow: Apple's MeBP trained Qwen2.5 0.5B to Gemma3 4B on an iPhone 15 Pro Max in under 1 GB, at 3.85 to 28.58 s per 256-token step. 300k trained tokens take 1.25 h (0.5B) to 3 h (1.5B); 3M take 12.5 to 30 h. Fine for a 100k-token corpus overnight; not for a large corpus.
6. Apple's own adapter path is dead for new OS: an Apple reply on its forum says "we're no longer supporting adapters as of OS 27". Apple opened the Foundation Models framework to third-party models (WWDC26 session 339), so Apple is a platform to plug into, and the "Apple ships it free" risk is for generic personalisation, not for a user-owned adapter on our own model.
7. App Review: weights are data, but 2.5.2 forbids downloading "code which introduces or changes features or functionality"; no Apple text says model weights are exempt (NOT FOUND). Our Exact page logic and the model are separate; ship weights as data, keep logic in the bundle or in the existing Exact route (owner decision).
8. Privacy ranking, best first: on-phone or user's own Mac training (nothing leaves) > our cloud with deletion > third-party tuner. Tinker's terms say it will not use Customer Content for training (section 3(c)); Together's terms put zero data retention behind an opt-in.
9. Biggest risks: quality of a 2 GB model; base-model licence (Qwen3.5 and Gemma 4 cards say Apache-2.0, Liquid's LFM licence bars commercial use at $10M annual revenue); consent for cloning another person's style; February.
10. Unknown: any measured quality of a style adapter on our base; our phone's heat and battery under training or sustained inference; the real request profile per user; whether Apple review accepts adapter download in practice.

## 2. Findings by question

### 2.0 What the repository says (context)

- The paid consumer product already planned is "a subscription adds a personal cloud Choir computer and the ability to publish your takes"; listening and local programming are free; the organisation tier is "a self-hosted Choir platform" with a custom Autopaper (docs/roadmap-2026-10-31.md, owner 2026-11-25). The roadmap's item 7 "The economics model. Which services Choir offers, at what prices, initially." is open. No price is set anywhere in the roadmap ("does not ... set subscription prices"). A tuning service is therefore a new line, not in the sequence.
- The phone runs Qwen3-0.6B Q8 (639 MB) through llama.cpp as its first-answer model; the floor device is a 6 GB iPhone 14 Pro Max (docs/current-architecture.md; docs/reference/ON-DEVICE-MODELS.md sections 1, 8.3). File sizes recorded there: Qwen3.5-0.8B Q4_K_M 533 MB, Qwen3.5-2B Q4_K_M 1,281 MB, LFM3-1.7B Q4_K_M 1,100 MB. Phone memory limit: about 6,144 MB with entitlement on 8 GB and 12 GB phones, 2.2 to 2.3 GB on a 4 GB phone (forum, third-party, relayed). On Android the model runtime now generates with Qwen3-0.6B Q4_K_M on a physical phone (current-architecture, Android baseline row).
- The "autoradio desk writing code to script the Autoradio on device" (owner words) has no measurement behind it yet in the repo; ON-DEVICE-MODELS section 8 itself says sections 1 to 7 are relayed-unverified.
- Android has no on-device model measurement for 2B+ models in the repo (UNVERIFIED by me).

### 2.1 Candidate offers

| | (a) Style adapter | (b) Organisation knowledge | (c) The tuned Autoradio desk model |
|---|---|---|---|
| User gives | 100k to 1M tokens of own writing (mail, notes, posts), consent to process | An org's documents (any size), access rules | Nothing; it is our product |
| User gets | A LoRA (about 30 MB, sized from MeBP's 14.9M trainable parameters at fp16: 14.9M x 2 B = 29.8 MB) for the base model on their phone; drafts and rewrites in their voice | A retrieval index plus a style adapter (the recommended form); an answer tool that quotes sources | A small model tuned to write the Exact/Go cell code that scripts the phone's desk, shipped to everyone |
| Training runs | Our cloud tuner or rented GPU (about $0.2 to $2.2, section 4); or the user's Mac (MLX-LM) | Index built in our cloud or in the org's boundary; adapter as (a) | Our own compute/Tinker; once, not per user |
| Inference runs | On the phone (zero marginal cost to us) | Retrieval cloud-side or org-side; generation on the phone for short answers or cloud for long | On the phone |
| Minimum quality bar | A blind test: the user (or a rater) picks the adapter's draft over the base model's as "more like me" in at least 7 of 10 pairs, and no verbatim leak of a held-out sensitive string in a canary test (ASSUMPTION, owner to set) | Retrieval answers cite a source and refuse when none is found; no claim is promised from weights | Cells compile and run on a held-out task set (this is a failure list the owner already works by) |
| NOT promised | Facts, accuracy, authorship attribution, that it sounds like them on topics they never wrote about, that it matches a frontier model | That the model "knows" the corpus; that deleted documents are forgotten if they were trained in | General intelligence, privacy of a model that is publicly distributed |

Why (b) should be retrieval: "RAG consistently outperforms [fine-tuning], both for existing knowledge encountered during training and entirely new knowledge" and "LLMs struggle to learn new factual information through unsupervised fine-tuning" (Ovadia et al., arXiv 2312.05934, VERIFIED abstract, 2026-12-08). And: models "struggle to acquire new factual knowledge through fine-tuning", and once learned, new-knowledge examples "linearly increase the model's tendency to hallucinate" (Gekhman et al., arXiv 2405.05904, VERIFIED abstract, 2026-12-08). Product consequence: any "tuned on your org" promise must be a tone and format promise; knowledge sits in the index and is cited. A tuned org model also cannot honour deletion without retraining. Researcher B owns the method detail.

(c) is the best first thing to train because it has one owner, one training run and no privacy surface; it is also the one the owner's January start date fits.

### 2.2 Who sells this today

See table T1 at the end. Points that matter:
- Nobody found sells a trained-per-user personal LoRA delivered to a phone. A search for per-user on-device LoRA startups found "no verified shipping product" (WebSearch 2026-12-08; the hits were research papers, e.g. Profile-to-PEFT, a hypernetwork that emits LoRA weights from a profile in one pass, arXiv 2510.16282, RELAYED via search summary). NOT FOUND is the honest status of a direct competitor; this is an absence in a search, not proof of absence.
- Writing-style products today are prompt/style-guide products (Jasper "Brand Voice ... analyze your content's tone of voice", $69/seat/month Pro, 2 voices; Grammarly Pro $12/month with 1 style guide and 1 brand tone; Writer by quote; Sudowrite "Match your writing style" from $10/month). None says it trains weights per user (their pages do not say how it works).
- Digital-twin products are priced by the year and by capacity: Delphi Scaler $5k per year with 12M "training words", $10k with 20M.
- The model-tuning vendors have retreated from selling tuned models to small customers: OpenAI's self-serve fine-tuning closes to new users completely on 2026-12-15 (deprecations page, VERIFIED), Together discontinued serverless LoRA inference (VERIFIED, docs).

### 2.3 The edge argument tested with numbers

#### Cloud side: U users each with a unique LoRA on a shared base

Inputs (all with a source in the tables at the end):
- GPU: A100 80 GB at $0.000747 per second on Modal = $2.689 per hour (0.000747 x 3600; the page gives the per-second value; the hourly figure is my arithmetic). Cross-checks: RunPod A100 SXM $2.19 per hour secure, $1.39 community; Together dedicated H100 $5.49 per hour; Fireworks on-demand H100 $8.00 per hour.
- Throughput: S-LoRA on one A100 (80 GB), Llama-7B, Table 3: 8.05 req/s at 5 adapters, 7.99 at 100, 7.64 at 1000, 7.61 at 2000 (arXiv 2311.03285v3, VERIFIED). vLLM packed went out of memory at 100 adapters; PEFT fell to 0.25 req/s. The request sizes of that synthetic workload were not in what I read; the base is 7B not 4B and the system is from 2023 (so a current engine on a 4B model is likely faster; UNVERIFIED). Punica reports "12x higher throughput in serving multiple LoRA models" and "only adding 2ms latency per token" (arXiv 2310.18547, VERIFIED abstract).
- Adapter swap and cold adapters: S-LoRA keeps all adapters in main memory and moves the ones a batch needs to the GPU, with prefetch; "the paper gives no numeric load or swap latency". vLLM: adapters served "with minimal overhead", no numbers; load at runtime is documented but "should not be used in production" outside a trusted environment. LoRAX README: "thousands of fine-tuned models on a single GPU", "latency and throughput nearly constant with the number of concurrent adapters", with no numbers. Fireworks: adapter count "has little effect on per-request performance" but "TTFT often +10-30%" and "lower max throughput under load"; FP8/FP4 shapes do not support addons, so BF16 only. Cold-adapter latency is NOT FOUND as a measured figure. My estimate (ASSUMPTION): a 30 MB adapter from host RAM to GPU is milliseconds; from object storage it is a network fetch of seconds; both are small beside a first-token wait but real for the "first message of the day".
- Request profile (ASSUMPTION): 500 input and 200 output tokens, 700 total per request. Light 20 requests a day (600 a month), medium 100 a day (3,000), heavy 500 a day (15,000). Tokens per month: 0.42M, 2.1M, 10.5M.

Arithmetic, own rented A100 serving all users' adapters on one base, at the S-LoRA rate:
- Requests per hour at 7.6 req/s = 7.6 x 3600 = 27,360. Cost per request = $2.689 / 27,360 = $0.0000983 ($0.098 per 1,000).
- Cost per user per month at 100% utilisation: light 600 x 0.0000983 = $0.059; medium 3,000 x ... = $0.295; heavy 15,000 x ... = $1.47.
- At 25% utilisation (ASSUMPTION: traffic is bursty and geographic; multiply by 4): $0.24, $1.18, $5.90.
- The floor: one A100 kept on all month = $2.689 x 730 = $1,963 per month (Modal); $2.19 x 730 = $1,599 (RunPod secure). Together dedicated H100: $5.49 x 730 = $4,008. Fireworks H100: $8.00 x 730 = $5,840.
- Users one GPU can carry: 27,360 x 730 = 19.97M requests a month. At 3,000 per medium user, 6,657 users at 100%, 1,664 at 25%.
- Cost per medium user per month at 25% utilisation: Modal $1,963 / 1,664 = $1.18; Fireworks $5,840 / 1,664 = $3.51. With only 200 users the same floors are $9.82 and $29.20 each.
- Fireworks' multi-LoRA cap: "up to 100 LoRA models as addons on a single base model deployment" (docs FAQ, VERIFIED). One $5,840 deployment per 100 users is $58.40 per user per month before any use. This is the sharpest number against "a unique model per user in a vendor's cloud".

Hosted per-token as a cross-check: Together serverless Qwen3.5 9B $0.17 per 1M input and $0.25 per 1M output. Per request = 500 x 0.17/1e6 + 200 x 0.25/1e6 = $0.000085 + $0.00005 = $0.000135. Light $0.081, medium $0.405, heavy $2.03 per month. This is the base model, not an adapter: Together says "Serverless LoRA inference (including Serverless Multi-LoRA) has been discontinued" and that LoRA fine-tunes run on dedicated endpoints; Fireworks says a trained LoRA needs a dedicated deployment ("You pay for the deployment by the GPU-second"). So no vendor sells per-token serving of a user's own adapter today in what I read. Together's page gives no LoRA inference price (NOT FOUND).

#### Edge side

- Marginal serving cost to us: zero. Costs to us per user: one training run, adapter delivery, adapter storage. Storage on Cloudflare R2: $0.0185 per GB-month standard, egress free: 30 MB = 0.03 x 0.0185 = $0.00056 per user per month. Tinker checkpoint storage $0.10 per GB-month: 30 MB = $0.003.
- Costs borne by the user (not by us, but by the product): battery, heat, RAM and download. Base model 1.1 to 1.3 GB once. Gemma 4 E2B on iPhone 17 Pro: 39 tok/s llama.cpp, "sustained 600 s run falls to 18 to 27" (repo, third-party, relayed). Memory ceiling about 6 GB on 8 GB phones. The floor phone (6 GB) probably cannot hold more than a 1 to 2B model beside the app (repo says so for LFM3-Audio; UNVERIFIED for text).
- Quality ceiling: a 2B model with a 30 MB adapter. No measurement exists for our base.

#### Conclusion

- For LoRA on a shared base, the owner's premise "personalised models reduces [the cloud's economy-of-scale]" is mostly false on throughput: the base is shared and the engines batch across adapters, so per-request cost barely depends on how many adapters exist (S-LoRA 5.5% lower throughput at 2000 adapters). The remaining economy of scale is the fixed GPU floor and utilisation, not adapters.
- It is true for the commercial layer: the vendors' packaging, not physics. Together has dropped serverless multi-LoRA; Fireworks has a 100-adapter cap and GPU-hour billing. Unless we run our own engine on rented or owned GPUs, per-user cloud serving is expensive at low user counts ($9.82 to $29.20 per medium user at 200 users).
- For full per-user fine-tunes (each user a different full model) the argument is strongly right: no batching across users, one GPU's worth of memory per hot model.
- Edge wins on marginal cost and privacy; cloud wins on quality, battery and phone support. At our likely size (hundreds to a few thousand users in February) the choice is cost-neutral; the real reason for edge is privacy and the product story, not unit cost.

### 2.4 Cost to train one user's adapter

Base: a 4B dense model. Training tokens = corpus tokens x 3 epochs (ASSUMPTION; so 100k, 1M, 10M corpus = 0.3M, 3M, 30M trained tokens).

| Corpus | Trained tokens | Tinker Qwen3.5-4B, 64K, $0.737/M | Together LoRA SFT 4B, $0.34/M, min $4 | Fireworks Qwen3.6-35B-A3B, $2.14/M (no 4B listed) | OpenAI gpt-4.1-mini $5/M (closed to new users) | Rented H100 (RunPod secure $4.39/h) |
|---|---|---|---|---|---|---|
| 100k | 0.3M | $0.221 | $0.102, so $4.00 minimum | $0.642 | $1.50 | $0.75 |
| 1M | 3M | $2.211 | $1.02, so $4.00 | $6.42 | $15.00 | $0.93 |
| 10M | 30M | $22.11 | $10.20 (at the other table's $0.38: $11.40) | $64.20 | $150 | $2.70 |

Notes on each column:
- Tinker: price per 1M tokens, "Train" column, dated October 19, 2026 on the page. Qwen3.5-4B is $0.737 at 64K and $1.34 at 256K context. Inkling 2 Mini is free to train and sample with 64K context and rate limits ("Prepaid accounts must have a positive balance to use the free tier"); paid $0.75 per M at 64K. Mixture-of-experts priced by active parameters. Storage $0.10 per GB-month. Tinker is a tuning API, not a serving one for our models; its serverless inference is only Inkling-family models and "Production use requires joining a waitlist". No per-job minimum appears on the page (NOT FOUND, not the same as none).
- Together: two tables on the pricing page for the same small models at $0.34 and $0.38 SFT, minimum $4.00; the page does not say which table is LoRA and which is full. Epochs billing is not stated (I assume tokens x epochs).
- Rented GPU: arithmetic. NVIDIA lists 1,979 TFLOPS BF16 "with sparsity" for H100 SXM; dense is half by convention = 989.5 (inference from the footnote, not stated on the page). Assume 30% utilisation = 297 TFLOPS (ASSUMPTION). LoRA compute about 4 x parameters x tokens (ASSUMPTION: two forward and two activation-gradient passes, no weight gradients). N = 4e9. 0.3M tokens: 4 x 4e9 x 3e5 = 4.8e15 FLOP / 2.97e14 = 16 s. 3M: 4.8e16 / 2.97e14 = 162 s. 30M: 4.8e17 / 2.97e14 = 1,616 s. Add 600 s for pod start and model load (ASSUMPTION). Cost = seconds / 3600 x $4.39: (16+600)/3600 x 4.39 = $0.75; (162+600)/3600 x 4.39 = $0.93; (1616+600)/3600 x 4.39 = $2.70. Real jobs may run 2 to 5 times slower on short padded sequences (ASSUMPTION), so treat as $1 to $10. On a community H100 PCIe ($1.99) it is about 45% of this.
- On the user's Mac: MLX-LM docs report 250 tokens/s for Mistral 7B, batch size 1, `--num-layers 4`, on an M1 Max with 32 GB (VERIFIED, LORA.md). At that rate 0.3M tokens is 1,200 s, 3M is 12,000 s (3.3 h), 30M is 33 h. It says memory is "decent amount", offers QLoRA and gradient checkpointing, and lists LoRA support for Mistral, Llama, Phi2, Mixtral, Qwen2, Gemma, OLMo, MiniCPM, InternLM2 (the list is old; Qwen3.5 support not read: UNVERIFIED). Fuse and export to GGUF is "limited to Mistral, Mixtral, and Llama style models in fp16". Our Qwen/LFM bases would need the adapter converted for llama.cpp (UNVERIFIED path; one for a builder).

On-device training on the iPhone:
- Apple's own researchers (MeBP, arXiv 2510.03425, EMNLP 2025 industry, VERIFIED abstract and tables): LLMs "from 0.5B to 4B parameters" fine-tuned in "less than 1GB of memory" on an iPhone 15 Pro Max, code at github.com/apple/ml-mebp (Swift, MLX graphs, QLoRA, Qwen3 example app; its licence text not read).
- Per step (batch 1, sequence 256, LoRA): Qwen2.5 0.5B 3.85 s and 320 MB; 1.5B 9.09 s and 460 MB; 3B 17.96 s and 662 MB; Gemma3 4B 28.58 s and 1,029 MB. The paper reports no total training time and no battery or heat. Sequence 1024 on 1.5B: 34.40 s per step.
- Arithmetic (256 tokens per step): 0.3M tokens = 1,172 steps. 0.5B: 1,172 x 3.85 = 4,512 s = 1.25 h. 1.5B: 1,172 x 9.09 = 10,653 s = 2.96 h. 3B: 21,049 s = 5.85 h. At 3M tokens (11,719 steps): 0.5B 12.5 h, 1.5B 29.6 h, 3B 58.5 h. At 30M, ten times that.
- A second paper on phones (MobileFineTuner, arXiv 2512.08211, VERIFIED tables): on Pixels, Qwen2.5-0.5B peaked at 6.1 GB on a 12 GB phone, failed on an 8 GB Pixel 8, and Gemma3-1B failed on every phone tried. So Apple's memory-saving method is what makes iPhone training feasible, and the plain approach is not.
- Verdict: feasible for a small corpus on 0.5 to 1.5B bases, overnight and plugged in; not for 1M+ tokens or a 4B model on a 6 GB phone. Training happens off-device by default in my recommendation; on-device training is a privacy upgrade for small corpora, not the main path. No heat or battery figure exists (NOT FOUND; a measurement to propose, not run).
- MLX-LM's README mentions Apple silicon and macOS, not iOS (VERIFIED).

### 2.5 Privacy options

| Option | What leaves the device | Who can read it | What the privacy policy must say | Notes |
|---|---|---|---|---|
| (i) Our cloud, delete after | The documents (or their tokens) once, to our host | Us; our subprocessors | What is collected, uses, retention and deletion, how to revoke (5.1.1(i)); that training data is deleted after the run (and that the adapter, derived from it, is kept on device and in our storage) | Needs a stated retention time. The adapter is not a safe place for secrets (section 2.6). |
| (ii) Third-party tuner | The same, to the vendor | The vendor, as its terms say | The above plus naming the third party and any "third-party AI" sharing with explicit permission (5.1.2(i)) | Tinker terms: "we will not use your Customer Content for model training or fine-tuning" and retains it "only to the extent necessary" (sections 3(c), VERIFIED); deletion is at the Company's "sole discretion" after wind-down and the customer has 30 days to export (6(d)). Together terms: you "exclusively own" content and output (7.2) but "Zero Data Retention" is opt-in ("choosing 'No'" to storing and training) and "applies only from the moment you enable it" (3.2); no deletion provision. Whether the default stores or trains needs the owner's account to see. |
| (iii) The user's Mac | Nothing | The user | That processing is local; the adapter is uploaded only if the user chooses | Needs a Mac app or CLI; MLX-LM is Python; not a mass-market path. |
| (iv) On the phone | Nothing | The user | Same as (iii) | Small corpus only; no battery or heat data. |

Apple policy, quoted from developer.apple.com/app-store/review/guidelines (VERIFIED 2026-12-08; I read the first 100,000 of 114,387 characters; the last 14,387 are UNREAD):
- 5.1.1(i): the privacy policy "must clearly and explicitly: Identify what data, if any, the app/service collects, how it collects that data, and all uses of that data ... Explain its data retention/deletion policies and describe how a user can revoke consent and/or request deletion".
- 5.1.1(ii): "Apps that collect user or usage data must secure user consent for the collection ... Paid functionality must not be dependent on or require a user to grant access to this data."
- 5.1.1(iii): "Apps should only request access to data relevant to the core functionality".
- 5.1.1(v): "If your app supports account creation, you must also offer account deletion within the app."
- 5.1.1(viii): "Apps that compile personal information from any source that is not directly from the user or without the user's explicit consent, even public databases, are not permitted". This bears on cloning someone else's style from their public writing.
- 5.1.2(i): "You must clearly disclose where personal data will be shared with third parties, including with third-party AI, and obtain explicit permission before doing so."
- 2.5.2: "Apps should be self-contained in their bundles ... nor may they download, install, or execute code which introduces or changes features or functionality of the app". A LoRA or GGUF is data, not code, in the plain reading, but Apple's text does not say so (NOT FOUND). The repo already downloads GGUF models after install (current-architecture, Settings > Voice and models); no review outcome for that is recorded in what I read, since the app is unreleased. Treat acceptance as UNVERIFIED until a TestFlight/review.
- 3.1.1: unlocking "features or functionality ... subscriptions ... access to premium content" must use in-app purchase. Small Business Program: 15% commission "on paid apps and Apple In-App Purchases", under $1 million in proceeds; 10% for subscriptions after the first year (VERIFIED; the standard rate is not stated: NOT FOUND).
- 1.2: "AI content creation apps" must include a way to filter objectionable material, a report mechanism, a way to block abusive users, and published contact information.
- Nutrition label: "Data that is processed only on device is not 'collected' and does not need to be disclosed ... If you derive anything from that data and send it off device, the resulting data should be considered separately." "Collect" means transmitting off device so you can access it "for a period longer than what is necessary to service the transmitted request in real time" (developer.apple.com/app-store/app-privacy-details, VERIFIED). So: on-phone training and serving declares nothing; training in our cloud requires "Other User Content" (free-form text) and, because a style profile links to a person, "linked to the user's identity" (the page says personal information is "considered linked to the user"). Uploading an adapter to our storage is data derived from the text and counts separately.

### 2.6 Risks, ranked

1. Quality. A 0.6 to 2B model is what fits on the 6 GB floor phone; the app's own model today is 0.6B. Only a trial settles whether a 30 MB adapter on such a model reads as "me". Nothing measured: this is the first thing to test, before any sales. Mitigation: offer the style adapter as drafts and rewrites, and let a cloud fallback do long writing.
2. Memorisation and leakage. A tuned adapter can leak its training text. Wang and Li find LoRA "significantly reduces memorization risks compared to full fine-tuning" on a relaxed similarity metric (arXiv 2506.20856, VERIFIED abstract); a 2025 study targets LoRA-tuned Llama-3.2-1B and Qwen-2.5-1.5B on Enron emails with greedy-decoding extraction, but its abstract gives no rates (arXiv 2512.13352, RELAYED through a search summary for the setup; I did not verify results). Carlini et al. show verbatim extraction from a model with black-box access (arXiv 2012.07805, RELAYED via search). A student thesis reports higher LoRA rank leads to more memorisation (arXiv 2507.21009, RELAYED). Product consequence: an adapter is as sensitive as the corpus; it stays on the user's device and our encrypted storage, is not shared between users, and an org adapter is private to the org. A canary test before delivery is a cheap check.
3. Impersonation and consent. Delphi's terms prohibit using "another person's name with the intent to impersonate that person" and prohibit "fraudulent, deceptive ... defamatory" content (Delphi terms, VERIFIED); its creator terms (on consent) were not read. Apple 5.1.1(viii) bars compiling personal information not directly from the user. Rule: the adapter is trained only on the user's own writing; no "write like X" for a third party.
4. Base-model licences. Qwen3.5-4B model card: "License: apache-2.0". Gemma 4 E2B card: "License: apache-2.0", but the link target is named `gemma_4_license`, so the exact terms need reading. LFM3-1.7B: "LFM Open License v1.0" with a $10,000,000 annual-revenue threshold above which "commercial use is not licensed" and derivatives (a tuned adapter counts) require the licence be passed on with notices (VERIFIED licence file). Mistral's pricing page text on open weights was garbled in my fetch (RELAYED only). Base choice therefore favours Apache-2.0 models; the repo's own default Qwen3-0.6B licence I did not re-read.
5. Platform risk. Apple removed adapters ("we're no longer supporting adapters as of OS 27", Apple reply, VERIFIED, forum thread 831314, June 2026) and opened the Foundation Models framework to third-party models through a public LanguageModel protocol (WWDC26 session 339, RELAYED via search; I could not read the session). Apple's free model with tool use may cover generic on-device drafting; our edge is a user-owned adapter and the Exact desk. The Small Business offer gives Private Cloud Compute "at no cloud API cost" to enrolled apps under 2 million downloads (Apple page, VERIFIED): a competing free cloud path for generic tasks.
6. Vendor lock-in. Tinker: weights are exportable ("Available Weights", sections 1(d), 1(f)), though "Company Model weights ... are not considered Available Weights unless we expressly agree"; the docs list "Build a PEFT LoRA Adapter" and "Publish to HuggingFace Hub" in their navigation (not read). Tinker is named in many price lines that changed quarterly (Beam blog relayed a rise from $0.40 to $0.44 for Qwen3-8B; the retiring-Dec-14 flags on the page show models disappear). Keep the adapter format standard (PEFT) and the recipe re-runnable on a rented GPU.
7. Support cost. A style product creates "it does not sound like me" tickets that cannot be answered by a bug fix. Needs an evaluation screen and a revert button, not a person.
8. February. Training to start late December to January (owner). No inference path for the tuned models exists yet (owner: "we dont yet have a good inference solution"). A paid launch needs: a trial of quality (week 1), consent and privacy copy, IAP wiring, the Apple review of downloaded adapters (unknown duration), and an eval harness. Conservative: sell a private beta of (a) and (c) in February; do not sell (b) tuning.

## 3. NOT FOUND list

- A shipping per-user on-device LoRA personalisation product: looked at WebSearch results 2026-12-08 for per-user personalized LoRA on-device startup 2026; found research only.
- Keyboard personalisation (Apple, Gboard) details: not searched in depth; NOT FOUND.
- Together serverless LoRA inference pricing: the docs say it was discontinued; no dedicated-LoRA price found; Fireworks hourly rate for multi-LoRA: only the base GPU rate.
- A measured cold-adapter latency from any vendor or paper read.
- Tinker per-job minimum (not on the pricing page); Tinker's page says nothing about LoRA price differing from full tuning, and Qwen 0.6B and Llama small models are not listed.
- Apple's standard commission percentage (the Small Business page says 15%; standard not stated there).
- Apple text saying downloaded model weights are exempt from 2.5.2 (or not). The adapter toolkit page itself did not render in the fetcher (the page text had no toolkit content); the OS 27 statement is from an Apple reply on the forums (developer.apple.com/forums/thread/831314).
- OpenAI custom-models program, Amazon Bedrock and Mistral custom training prices: Mistral's pricing page has "Contact Sales" only; Bedrock not found.
- Personal.ai prices (page: sales contact only).
- Delphi's creator terms on consent of the person cloned (the linked creator terms were not read).
- Memorisation rates for LoRA at our rank on our base; the actual extraction numbers of 2512.13352.
- Battery, heat and sustained speed for any model on the owner's phone.
- Delphi "digital twin" quality; Sudowrite's explanation of how "Match your writing style" works.
- Any "inkling-2-mini" problem: it exists (Inkling 2 Mini, 26B total and 5.4B active parameters per the Tinker models page), so it is not a small on-device model; it is a mixture-of-experts of 26B. The on-device base must be a different, dense model (for example Qwen3.5-4B or smaller).

## 4. Questions for the owner (each with a conservative default)

1. Is the first paid offer a style adapter (a) for individuals? Default: yes; private beta in February, sold as a one-off or small subscription, with no org tuning.
2. Do you accept "organisation knowledge = retrieval plus style adapter" and never "learns your corpus"? Default: yes, promise tone, cite sources.
3. May training use a third-party tuner on user text (Tinker or Together), or only our own GPU? Default: our own rented GPU for user text; Tinker only for our own data and the desk model (our data, no user privacy).
4. Which base? Default: a dense Apache-2.0 model at 0.8 to 2B (Qwen3.5-0.8B or 2B); no LFM until its licence is read in full.
5. Is a cloud fallback allowed for quality, or must everything be on the phone? Default: on the phone for short drafts; the existing cloud route for long writing, with the user told.
6. Is a one-time price or subscription preferred? Default: a one-time tuning fee (cost is mostly one training run) plus a refresh fee, because per-month serving costs us zero.
7. What happens to adapters if a user leaves? Default: delete the training text at the end of the run; keep the adapter in our storage 30 days after cancellation; on-device copy is the user's.
8. May the on-device-training path ship in February? Default: no; offer it only as an experiment on 0.5B for a 100k-token corpus after a heat and battery test the lead runs.

## 5. Sources fetched (all read 2026-12-08)

Repository (lane at origin/main, read only): docs/choir-vision.md, docs/system-map.md, docs/agent-product-doctrine.md (grep only), docs/current-architecture.md (grep), docs/reference/ON-DEVICE-MODELS.md, docs/roadmap-2026-10-31.md.

Web: https://www.together.ai/pricing ; https://fireworks.ai/pricing ; https://developers.openai.com/api/docs/pricing ; https://developers.openai.com/api/docs/deprecations ; https://thinkingmachines.ai/tinker/pricing/ ; https://tinker-docs.thinkingmachines.ai/tinker/models/ ; https://thinkingmachines.ai/legal/terms/ ; https://www.together.ai/terms-of-service ; https://docs.together.ai/docs/lora-training-and-inference ; https://docs.fireworks.ai/fine-tuning/multi-lora ; https://docs.fireworks.ai/faq-new/billing-pricing/are-there-extra-fees-for-serving-fine-tuned-models.md ; https://docs.vllm.ai/en/latest/features/lora/ ; https://github.com/predibase/lorax ; https://arxiv.org/abs/2311.03285 and https://arxiv.org/html/2311.03285 ; https://arxiv.org/abs/2310.18547 ; https://huggingface.co/blog/multi-lora-serving ; https://www.runpod.io/pricing ; https://modal.com/pricing ; https://www.nvidia.com/en-us/data-center/h100/ ; https://developers.cloudflare.com/r2/pricing/ ; https://developer.apple.com/app-store/review/guidelines/ ; https://developer.apple.com/app-store/app-privacy-details/ ; https://developer.apple.com/app-store/small-business-program/ ; https://developer.apple.com/forums/thread/831314 ; https://developer.apple.com/forums/thread/833627 ; https://developer.apple.com/apple-intelligence/foundation-models-adapter and /apple-intelligence/ (no toolkit text rendered) ; https://github.com/ml-explore/mlx-lm and its mlx_lm/LORA.md ; https://arxiv.org/abs/2510.03425 and https://arxiv.org/html/2510.03425v1 ; https://github.com/apple/ml-mebp ; https://arxiv.org/html/2512.08211v1 ; https://arxiv.org/abs/2312.05934 ; https://arxiv.org/abs/2405.05904 ; https://arxiv.org/abs/2506.20856 ; https://arxiv.org/abs/2512.13352 ; https://huggingface.co/Qwen/Qwen3.5-4B ; https://huggingface.co/LiquidAI/LFM3-1.7B and its LICENSE ; https://huggingface.co/google/gemma-4-E2B ; https://www.sudowrite.com/pricing ; https://www.jasper.ai/pricing ; https://www.grammarly.com/plans ; https://writer.com/pricing/ ; https://www.delphi.co/pricing ; https://www.delphi.co/terms ; https://www.personal.ai/pricing ; https://mistral.ai/pricing. Search-only (RELAYED) items: the Profile-to-PEFT paper (arXiv 2510.16282), Carlini et al. (arXiv 2012.07805), the thesis arXiv 2507.21009, WWDC26 session 339, third-party price posts for My Writing Twin and WriteBros (not used for claims).
Pages that failed: Lambda pricing (redirect, not retried), https://www.together.ai/blog/serverless-multi-lora... (404).

## Tables at the end

### T1. Who sells what

| Product | What it promises | Price | Where it runs | Source |
|---|---|---|---|---|
| Sudowrite | Fiction models; "Match your writing style"; "we do not use your writing to train Sudowrite or OpenAI's AI models" | Hobby $10, Professional $22, Max $75 per month | Cloud | https://www.sudowrite.com/pricing |
| Jasper Brand Voice | "AI analyze your content's tone of voice"; 2 voices on Pro, unlimited on Business | Pro $69 per seat per month ($59 yearly); Business by quote | Cloud | https://www.jasper.ai/pricing |
| Grammarly | Tone adjustment, 1 style guide and 1 brand tone on Pro | Free; Pro $12 per month; Enterprise by quote | Cloud | https://www.grammarly.com/plans |
| Writer | Brand voice profiles; domain-specific models on Enterprise | By quote (no figures on page) | Cloud | https://writer.com/pricing/ |
| Delphi | Digital clone/"Digital Mind"; "Your content and data stay yours" | Scaler $5k per year (12M training words); Scaler+API $10k per year (20M); Immortal by quote | Cloud | https://www.delphi.co/pricing |
| Personal.ai | No price or claims visible | Sales contact only | MODEL-4 "deployed on your own network" | https://www.personal.ai/pricing |
| Mistral Enterprise | "Private deployments powered by custom models" | Contact Sales (Team $24.99 per user per month, Pro $14.99) | Cloud, private cloud or on-premises | https://mistral.ai/pricing |
| OpenAI fine-tuning | Tuned gpt-4.1-mini etc.; closed to new users, no new jobs from 2026-12-15 | Training $5.00 per M tokens (4.1-mini), $3.00 (4o-mini); inference $0.80/$3.20 per M (4.1-mini) | Cloud | https://developers.openai.com/api/docs/pricing ; /deprecations |
| Together fine-tuning | LoRA and full SFT; LoRA served on dedicated endpoints only | SFT $0.34 or $0.38 per M for 0.8 to 9B models, $4 minimum; H100 dedicated $5.49 per hour | Cloud | https://www.together.ai/pricing |
| Fireworks | LoRA training and dedicated deployments; up to 100 LoRAs per deployment | Qwen 3.6 35B A3B $2.14 train per M; H100 $8.00 per hour | Cloud | https://fireworks.ai/pricing |
| Tinker | Tuning API; free tier Inkling 2 Mini | Qwen3.5-4B train $0.737 per M (64K); storage $0.10 per GB-month | Cloud (training); export of weights per terms | https://thinkingmachines.ai/tinker/pricing/ |
| Apple Foundation Models adapters | Custom adapters on the system model | Developer programme; entitlement from the Account Holder (RELAYED); "no longer supporting adapters as of OS 27" | On device | https://developer.apple.com/forums/thread/831314 |
| Direct competitor: per-user on-device LoRA product | NOT FOUND | | | search 2026-12-08 |

### T2. Unit economics sketch (per user per month, to us)

Common inputs: 700 tokens per request; light 600, medium 3,000, heavy 15,000 requests per month; training once a quarter (ASSUMPTION): light on 100k tokens ($0.221 on Tinker Qwen3.5-4B), medium on 1M ($2.211), heavy on 10M ($22.11); quarterly amortisation divides by 3.

| | Light | Medium | Heavy |
|---|---|---|---|
| (a) Cloud, own A100 at Modal $2.689 per hour, 25% utilisation, serving only | $0.24 | $1.18 | $5.90 |
| (a) Training amortised | $0.07 | $0.74 | $7.37 |
| (a) Total to us | $0.31 | $1.92 | $13.27 |
| (a) Break-even price at Apple's 15% (cost / 0.85) | $0.36 | $2.26 | $15.61 |
| (b) On-device, serving cost to us | $0 | $0 | $0 |
| (b) Training amortised (as above) | $0.07 | $0.74 | $7.37 |
| (b) Storage at R2 | $0.0006 | $0.0006 | $0.0006 |
| (b) Total to us | $0.07 | $0.74 | $7.37 |
| (b) Break-even price at 15% | $0.08 | $0.87 | $8.67 |

Fixed floors that dominate at small user numbers (not in the table): one A100 always on, $1,963 a month at Modal rates; a Fireworks H100 deployment $5,840 a month for at most 100 adapters, which is $58.40 per user at 100 users. At 200 users the a-column's serving cost per medium user is $9.82 (Modal) instead of $1.18.

The break-even excludes support, payment fees other than Apple's 15%, free-tier losses, quality evaluation and engineering time, which are larger than any figure above at our size.

Assumptions that move the answer most, in order: (1) utilisation of the GPU floor (a factor of 4 in (a), and the 200-user floor is 8 times worse); (2) corpus size and training frequency (heavy training costs $22 against $0.22 for 100k tokens, a 100x range in (b)); (3) the vendor rules (a 100-adapter cap changes cloud serving from $1 to $58 per user); (4) base-model size and whether it fits the phone; (5) requests per user; (6) epochs (3 assumed). The single most important unknown is not a cost: it is whether a style adapter on a 0.8 to 2B model is good enough to sell.
