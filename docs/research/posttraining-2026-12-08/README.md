# Post-training: the landscape, a recommendation and the open questions (research, 2026-12-08)

Read-only research under [the owner's direction of 2026-12-08](../../design/owner-direction-posttraining-2026-12-08.md).
Nothing was built, run, downloaded, signed up for or paid for. Six
researchers each read primary sources on 2026-12-08 and wrote one appendix;
this page is the lead's synthesis. A vendor, price, limit or licence stated
here is **verified** on the vendor's own page that day unless marked
**relayed** (a secondary source), **estimate** (our arithmetic on stated
inputs) or **not found**; the quoted sentence and URL for each are in the
appendix named beside it. The draft goal file is
[choir-posttraining-program-2026-12-08.md](../../definitions/choir-posttraining-program-2026-12-08.md).

## The answer

1. **"inkling-2-mini" is real and it is not a phone model.** Inkling 2 Mini
   is Thinking Machines' own open model (released 2026-11-20, Apache-2.0,
   26.4B parameters of which 3.4B are active per token, about 20 GB). Tinker's
   free tier is exactly this model and nothing else. It suits learning the
   method and tuning a cloud desk model; it cannot be the 2 GB model on an
   iPhone. [A]
2. **Tinker cannot tune the phone model at all.** Its smallest model is
   Qwen3.5-4B, about 2.5 to 2.7 GB at 4-bit, over the target. The model that
   fits (Qwen3.5-2B, 1.28 GB at 4-bit, Apache-2.0) is not on Tinker, so it
   is tuned on a rented GPU with open tools, for cents to dollars a run
   (**estimate**). [A][B][C]
3. **The inference gap has a concrete answer for the phone, already in the
   app.** llama.cpp, the app's language-model runtime on both platforms,
   loads a LoRA adapter at run time beside a shared 4-bit base and has
   grammar-constrained output; the app's wrapper calls neither yet. A
   rank-16 adapter is 12 to 62 MB against a 1.3 GB base. Apple's own adapter
   route ended with OS 27. Nothing has been measured on our phones. [C]
4. **Sell style, not knowledge.** The published evidence is that retrieval
   beats tuning for new facts and that tuning on new facts raises
   hallucination. The smallest sellable thing is a style adapter from a
   person's own writing, run on their phone; an organisation gets retrieval
   plus a style adapter, with tone promised and facts cited. [B][F]
5. **The edge argument is half right.** With LoRA on a shared base the cloud
   keeps its batching (one published system lost 5.5% throughput going from
   5 to 2,000 adapters). What the cloud loses is commercial, not physical:
   an always-on GPU floor and vendors' rules. The argument is strong for
   full per-user models, weak for adapters at scale; the honest case for the
   phone is privacy and zero marginal cost at small numbers. [F]
6. **Our own training data is being deleted as we speak, and most of it is
   not ours to train on.** The program a desk wrote and its result leave the
   working store after 7 days, the model-call row after 14, and the system
   prompt is kept only as a hash. Most cells on the paper were written by a
   vendor model whose terms bar training competing models. Two small logging
   changes should land before training starts. [D]
7. **The first experiment costs under $10 and needs no human judge**: tune
   on about 400 hand-made desk-cell tasks, grade with the Yaegi interpreter
   the repository already has, forecast entered first. [E]

## 1. Tinker

Tinker trains LoRA adapters only, through four calls our own loop makes;
our data preparation and our grader stay on our machine. Supervised and
reinforcement tuning both fit, and the cookbook has recipes for
distillation, code RL and tool-use RL. [A]

| Fact | Value | Mark |
|---|---|---|
| Free tier | one model id, Inkling 2 Mini at 64K context; $0 to train and sample; "subject to rate limits"; "Prepaid accounts must have a positive balance to use the free tier" | verified |
| Free-tier rate limits, minimum balance, card needed | console only | not found: needs the owner's account |
| Paid, per 1M tokens | Inkling 2 Mini train 0.75, sample 0.50; Qwen3.5-4B train 0.737, sample 0.50 | verified |
| Smallest model | Qwen3.5-4B; the 1B and 3B Llama models were retired 2026-06-12 | verified |
| We own | our datasets and the tuned changes (s.3(b)) | verified |
| They train on our data | no (s.3(c)) | verified |
| Download | allowed for commercial use (s.1(d)); but the vendor's own models' weights are excluded "unless we expressly agree otherwise in writing" (s.1(f)), which sits against Inkling's Apache-2.0 licence | verified; unresolved |
| Resale | the use policy bars reselling or sublicensing the service and use "in competition with us" | verified |
| Sensitive data | no health, financial or other sensitive data; nothing about under-13s | verified |
| Region | United States and global subprocessors; no choice | verified |
| Export | PEFT adapter and a merge tool; the support matrix does not list Inkling | verified; unproved for Inkling |
| Production serving | waitlist; not offered for Inkling 2 Mini; no SLA | verified / not found |

So "we dont yet have a good inference solution" means, concretely: a tuned
Inkling 2 Mini adapter can be sampled on Tinker's beta endpoint, but there
is no production serving for it, no host whose documents say it serves an
adapter on that base, and its export is unproved. The reference page is
[docs/reference/TINKER.md](../../reference/TINKER.md).

Tinker is no longer alone: Fireworks has a training API of the same shape
with a "Migrate from Tinker" page and a free tier, and Baseten offers a
"Tinker-compatible API" with weight download. OpenAI's self-serve
fine-tuning takes no new jobs from 2026-12-15; Mistral's is deprecated;
Together tunes Qwen3.5 0.8B to 9B at $0.34 per 1M tokens with a $4 minimum
per job. [B]

## 2. Methods, and which one each of our three jobs needs

| Job | Method | Why | Where |
|---|---|---|---|
| The desk cell (a model writes a Go program for the interpreter) | supervised LoRA on graded examples first; then RL with the grader as the reward | the outcome is checkable by a machine the author cannot flatter | Tinker for a cloud desk model; a rented GPU for the phone model |
| Graph learning (forecasts, scores, dependability) | not yet: the labels do not exist; later, supervised tuning on settled forecasts and distillation from a larger judge | the say-do and attribution records are design only today | first the records, then tuning |
| Writing style | LoRA per person on their own text, neutral-to-voice pairs | works at tens of thousands of tokens per author; small models suffice in one study, with stylometric gains near zero in the same study | rented GPU, or the person's own Mac |
| An organisation's knowledge | retrieval, not tuning | retrieval beats tuning on new facts; tuning raises hallucination and cannot honour deletion | the index we already build |

Distillation into a small model is the likely route to the phone, and the
teacher's terms decide what is allowed: OpenAI, Anthropic and Google bar
building competing models from their output; DeepSeek's platform terms
permit "training other models (such as model distillation)"; an Apache-2.0
open-weight teacher avoids the question. [B]

## 3. The phone

The owner's target is a tuned model writing code that scripts Autoradio, in
about 2 GB, by February. [C]

- **Candidates** (all Apache-2.0): Qwen3.5-2B (1.28 GB at 4-bit; same family
  as the one Tinker model, weak code scores on its card), MiniCPM5-2B
  (1.56 GB; best vendor-reported code and tool scores in its class, plain
  Llama architecture), Qwen3.5-4B (the Tinker-tunable one; about 3.2 GB
  resident, **estimate**; 8 GB phones only), Gemma 4 E2B (Google's
  quantisation-aware build). Liquid's LFM3 licence bars commercial use above
  $10M annual revenue and its own card says it is not for agentic coding.
- **Speed** (third-party, iPhone 17 Pro): Qwen3.5-2B at 4-bit decodes 38.7
  tokens a second on llama.cpp; a comparable model fell from 48 to 18 under
  ten minutes of sustained load. No figure exists for the owner's 6 GB
  phone or for any 2026 model on its chip.
- **Memory:** a 2B model beside the voice stack is about 2.9 GB resident
  (**estimate**): tight on the 6 GB phone, comfortable on 8 GB and up.
- **Per-user adapters:** supported in llama.cpp today, unmerged, swapped by
  a call. Whether its adapter converter handles Qwen3.5's layer type is
  **unverified**; MiniCPM5's architecture is the well-trodden one.
- **Quantisation:** no one has published a measurement of an adapter
  trained at full precision applied to a 4-bit base. Train and evaluate
  against the exact base that ships.
- **The contract:** a model runtime is native code the contract allows.
  Staying on llama.cpp adds no second runtime; MLX would.

The benchmark that settles this is proposed, not run, in appendix C
section 8: fit and speed, adapter mechanics, four quantisation arms, and a
code-plus-grammar suite, on the owner's phones.

## 4. Our data

What a desk turn records is in appendix D with file and line. In short: the
program, its result and the conversation are all on the sealed tape, but
the working store drops them in 7 to 14 days, nothing joins a cell to its
result by id, the system prompt is a hash, and no route reads the tape for
training. Twelve logging changes are proposed there; the two that are
small and stop the loss are a prompt version on the model-call row and a
call id on the cell event (both orange). The Autoradio desk has no cell
today, so "tune the desk that scripts Autoradio on the device" has no
recorded data at all: its training set is written, not harvested.

Rights, plainly:

- **Vendor outputs.** On 2026-11-22 one vendor's model wrote over 90% of
  the paper's research and Texture calls, through a route our own catalog
  calls unofficial; that vendor's platform terms bar using the service "to
  train competing artificial intelligence models". Anthropic, OpenAI and
  AWS Bedrock carry like clauses. DeepSeek's weights are MIT.
- **Third-party text.** Training on captured articles is the weakest
  ground we have; US guidance is unsettled and the EU requires honouring
  opt-outs we do not record. Keep captures for retrieval.
- **A user's or organisation's text.** An adapter trained on a person's
  writing is presumptively their personal data (EDPB Opinion 28/2024). It
  can be deleted on request only if it is a separate file per person and
  never merged into a shared model. A training export is a new owner act
  that no desk may perform today.
- **The owner's own style.** The repository holds about 1,400 words in the
  owner's own voice; the 4.7 million words of docs are agents' prose. A
  style trial needs the owner's own writing, supplied by the owner.

## 5. How we would know

Appendix E gives the design. The harness grader is a ladder: parses,
passes the import allowlist, compiles under Yaegi, runs clean, stages
exactly the expected intents, and the reducer commits. Only the last two
count. Style is settled only by the owner's blind choice between pairs: 50
pairs, 32 wins. Corpus knowledge is tested against the untuned model with
retrieval, which is the baseline to beat. Each experiment has a claim
entered in the calibration ledger before training, with an outcome the
author cannot write.

**The first experiment (H1):** 400 training tasks and 150 held-out tasks
for desk cells, built from the repository's own fixtures; three arms (the
base with examples in the prompt, the base with retrieved examples, the
tuned model with neither); about 4M training tokens a run, about $10 for
three runs at Qwen3.5-4B prices (**estimate**), or $0 on the free model if
its rate limits allow. It proves the pipeline end to end and whether tuning
beats prompting on this task. It proves nothing about the phone, style or
production frames.

## 6. The product

- **Smallest sellable version:** a style adapter (about 30 MB) trained on a
  person's own writing and run on their phone. Training one costs about
  $0.20 to $2 hosted or about $1 on a rented GPU (**estimate**); serving
  costs us nothing; storage is a fraction of a cent a month.
- **Not sold:** "the model knows your organisation". Sold instead:
  retrieval with citations, in the organisation's tone.
- **First thing to train:** the desk model itself. One owner, one run, no
  privacy surface.
- **Cloud alternative:** our own vLLM on a rented GPU serves thousands of
  adapters on one base, about $1 a month per medium user at scale, but the
  GPU floor is $1,600 to $5,800 a month whether or not anyone is using it
  (**estimate**). No vendor sells per-token serving of a customer's own
  adapter today; one caps a deployment at 100 adapters.
- **Training on the phone** is possible for a small corpus on a 0.5B to
  1.5B model (Apple's published method: one to three hours for 300k
  tokens, **estimate** from its per-step times), not for a large corpus.
- **Nobody found sells a per-user adapter delivered to a phone.** Existing
  style products are cloud and prompt-based, $12 to $69 a seat a month.
- **Risks, in order:** whether a 2B model with a 30 MB adapter reads as
  "me" (unmeasured); leakage of training text from an adapter; consent
  (only the user's own writing, never "write like someone else"); App
  Review of downloaded adapters (no Apple text settles it); the date.

## Recommendation

1. Take the free tier for what it is: a place to learn the method on the
   desk cell with our own fixtures (H1), from late December. Do not plan
   the phone or the paid service on Inkling 2 Mini or on Tinker's terms.
2. Land the two small logging changes now, and write the cell grader as a
   Go test, so January has data and a referee.
3. Choose the phone model by measurement in January: the proposed
   benchmark on the owner's phones, Qwen3.5-2B and MiniCPM5-2B first, on
   llama.cpp with adapters and a grammar. Tune it on a rented GPU.
4. Offer in February a private beta of two things: the tuned desk model on
   the phone, and a style adapter from the user's own writing. Organisation
   knowledge is retrieval plus style.
5. Before any customer's text touches a third party, get Thinking
   Machines' written answer on per-user serving and on downloading Inkling
   adapters; until then customer text trains only on compute we rent.

## Open questions for the owner

Each has a conservative default the program follows until the owner rules;
they are `decisions_for_the_owner` in the goal file.

| # | Question | Default |
|---|---|---|
| D1 | Is "inkling-2-mini" Thinking Machines' Inkling 2 Mini (our catalog names Inkling 2 Small as the intended default)? | yes, Mini, the free one; a cloud model only |
| D2 | Will the owner open the Tinker account and read the free-tier limits? | no account action by any agent |
| D3 | Ask Thinking Machines in writing about per-user serving, Inkling adapter download (s.1(f)) and service terms? | ask; meanwhile only our own data on Tinker |
| D4 | May recorded desk turns train a model, and whose outputs? | our own fixtures and prompts only; no vendor outputs barred by terms; no user's data |
| D5 | Land the two logging changes now? | yes, both orange, one seat each |
| D6 | Is 2 GB the model alone or the whole app, and on which phones? | the model alone, on 8 GB phones; the 6 GB phone best effort |
| D7 | Which language does the phone model write? | the Go cell for H1; decide for the phone after the benchmark |
| D8 | Is the first paid offer the style adapter, with organisation knowledge as retrieval? | yes |
| D9 | May user text go to a third-party tuner? | no; rented compute only |
| D10 | Will the owner supply about 150k words of their own writing and judge 50 blind pairs in January? | style trial waits until both |
| D11 | Approve small rented-GPU spend for the phone model's tuning and benchmark? | nothing spent until approved |
| D12 | A second runtime (MLX) on iPhone? | no; llama.cpp only |

## What this report does not establish

- Any measurement on our phones, our data or our tasks. Every speed and
  memory figure is someone else's or an estimate.
- Any legal conclusion. The rights section says what the texts say; a
  lawyer reads them before a customer's data is used.
- Several vendor pages were read through a summarising fetch tool; the
  appendices mark those. The clauses the recommendation rests on (Tinker's
  free-tier footnote, s.1(f), s.3(c), the resale and sensitive-data
  clauses, the Inkling model card) were re-read directly by the lead.
- Not found: Tinker's free-tier rate limits; any SLA; a host that documents
  serving an adapter on Inkling 2 Mini; Apple's per-device memory limits;
  a measurement of a full-precision adapter on a 4-bit base; a shipping
  per-user on-device adapter product; counts of our recorded cells (they
  need a read-only query on the server, written in appendix D).

## Appendices

- [A. Tinker](appendix-a-tinker.md)
- [B. The landscape: methods, hosted services, open tooling, costs](appendix-b-landscape.md)
- [C. Small models on the phone, runtimes, adapters](appendix-c-on-device.md)
- [D. Our own data, and whose it is](appendix-d-our-data.md)
- [E. Evaluation and the first experiment](appendix-e-evaluation.md)
- [F. The product and the edge argument](appendix-f-product.md)
