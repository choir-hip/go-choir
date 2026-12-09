# Tinker (Thinking Machines Lab): a hosted LoRA training API

Read 2026-12-08 for the post-training research program
([owner's direction](../design/owner-direction-posttraining-2026-12-08.md),
[report](../research/posttraining-2026-12-08/README.md)). Nothing here was
run: no account exists, no key, no call. Every row of evidence, with its
quoted sentence and URL, is in
[appendix A](../research/posttraining-2026-12-08/appendix-a-tinker.md); this
page is the short form an agent reads before touching Tinker. Marks:
**verified** = read on the vendor's own page on 2026-12-08;
**relayed-unverified** = a secondary source; **not found** = looked for and
absent.

## What it is

A cloud training API: the training loop runs on our machine and calls
Tinker, which runs the GPU work. It trains **LoRA adapters only**; no full
fine-tuning is documented (**verified**, docs quickstart). Default rank 32;
a maximum rank is **not found**. Calls: `forward_backward` and `optim_step`
to train, `sample`, `compute_logprobs`, `save_state` (resume),
`save_weights_for_sampler` (sample on Tinker), `save_weights_external`
(download). Losses include cross-entropy, importance sampling and PPO, so
both supervised and reinforcement tuning fit. The cookbook has recipes for
distillation, prompt distillation, code RL in a sandbox, tool-use RL and
DPO, and its own benchmark runner (**verified**, cookbook recipes and eval
pages). The `tinker` and `tinker-cookbook` repositories are Apache-2.0.

Tinker sees only what is passed to it: "tokens and loss inputs for
training, and prompt tokens for sampling. Your data preparation and reward
functions run on your machine" (**verified**, quickstart). So a grader of
ours (the Yaegi cell grader, [appendix E](../research/posttraining-2026-12-08/appendix-e-evaluation.md))
never leaves our machine; the tokens it grades do.

## How we call it

We do not. No code in this repository calls Tinker on 2026-12-08. The first
planned use is experiment H1 of the program's goal file
(`docs/definitions/choir-posttraining-program-2026-12-08.md`), on fixtures we
wrote ourselves, after the owner opens the account.

## Models, limits and prices

Prices are USD per 1M tokens, "as of October 19, 2026" as the pricing page
prints (**verified**, `thinkingmachines.ai/tinker/pricing/`). Mixture-of-
experts models are priced by active parameters. Forward-only passes from a
training client bill at the train rate.

| Model | Size | Train (64K) | Sample | Prefill | Note |
|---|---|---|---|---|---|
| Inkling 2 Mini, free id `thinkingmachines/Inkling-2-Mini:peft:65536:free` | 26.4B total, 3.4B active (5.4B counting its three loop passes) | 0.00 | 0.00 | 0.00 | 64K context, "subject to rate limits"; "Prepaid accounts must have a positive balance to use the free tier" |
| Inkling 2 Mini, paid | same | 0.75 (1.50 at 256K) | 0.50 | 0.15 | |
| Qwen3.5-4B | 4B dense | 0.737 (1.34 at 256K) | 0.50 | 0.10 | the smallest model Tinker trains; the only one a phone could hold |
| Qwen3.5-9B | 9B dense | 1.463 | 0.807 | 0.30 | |

- **The free tier is one model.** Its rate-limit numbers, the minimum
  balance and whether a card is required are **not found** on any public
  page: they need the owner's account.
- **Nothing under 4B.** Llama 3.2 1B and 3B were retired on 2026-06-12
  (**verified**, deprecations page). Models retire on notice: several leave
  on 2026-12-14.
- **Checkpoint storage:** free to 100 GB or 100 checkpoints per
  organisation, then $0.10 per GB per month (**verified**).
- **Inkling 2 Mini is not a phone model.** Apache-2.0 open weights, about
  20 GB, text and image in; the vendor's floor for local use is a 32 GB
  Apple Silicon machine (**verified**, the Hugging Face model card).
- **Serving.** Tuned checkpoints can be sampled through an OpenAI-compatible
  and an Anthropic-compatible endpoint, both beta, at the sample price.
  "Tinker Serving" for production is a waitlist and covers Inkling 2 Small,
  Inkling and Inkling-Small, not 2 Mini. An SLA is **not found**.
- **Export.** `save_weights_external` gives a PEFT adapter
  (`adapter_config.json`, `adapter_model.safetensors`, F32); the cookbook's
  `weights` tools build the adapter or merge it into a full model. The
  cookbook's support matrix does not list Inkling, so export of an Inkling 2
  Mini adapter is **unproved**. No doc describes GGUF or MLX export.

## The terms we would be under

Service Terms of Use, "Last updated January 10, 2026"
(`thinkingmachines.ai/legal/terms/`, **verified**; a newer text may sit
behind sign-up, and an enterprise agreement overrides it).

- **Ours:** "Customer retains all right, title and interest in and to any
  Customer Models and Customer Datasets"; the vendor "does not claim
  ownership in any incremental changes you create" to its base models
  (s.3(b)).
- **No training on our content:** "we will not use your Customer Content for
  model training or fine-tuning" (s.3(c)). They may monitor content
  (s.1(e)); OpenAI's Moderation API is a listed subprocessor.
- **Download:** fine-tuned models may be downloaded "for use within your own
  environment for your lawful purposes, including lawful commercial or
  production purposes" (s.1(d)). But the vendor's own models' weights "are
  not considered Available Weights hereunder unless we expressly agree
  otherwise in writing" (s.1(f)). Inkling is the vendor's own model, so this
  sits against its Apache-2.0 licence and the documented export. Unresolved.
- **No resale:** the licence is "non-sublicensable ... solely for your
  internal business purposes"; the use policy bars "resell, distribute" of
  any part of the service, use "in competition with us", and uploading
  "health information, financial information, or other categories of
  sensitive information" or data about children under 13.
- **Risk is ours:** we indemnify them (s.8(a)); their liability is capped at
  the greater of $100 or twelve months' fees (s.9(b)); they may "throttle,
  limit, suspend or terminate" without notice (s.1(i)).
- **Where:** United States and "Global" subprocessors; no choice of region.
- **Leaving:** 30 days to export after termination (s.6(d)).

## Rules we follow

1. No account, key, upload or spend until the owner opens the account. The
   free tier still needs a positive prepaid balance.
2. Only data we wrote ourselves goes to Tinker (fixtures, our own prompts).
   No user's text, no organisation's corpus, no captured third-party text,
   and no recorded outputs of a vendor whose terms bar training on them
   ([appendix D](../research/posttraining-2026-12-08/appendix-d-our-data.md)),
   until the owner rules otherwise.
3. A per-user tuning service is not built on Tinker's API without the
   vendor's written yes: the resale and competing-use clauses are not ours
   to read generously.
4. Keep the adapter format standard (PEFT) and the recipe able to run on a
   rented GPU, so a retired model or a price change is not a stop.
5. Prove export on the model in use before depending on it: an adapter that
   cannot leave Tinker is a result, not a product.
6. Re-read the pricing and terms pages before any spend; prices change
   "effective immediately upon publishing" (s.2).

## Mistakes already made

None yet. One near miss on the day of reading: a second researcher reported
"inkling-2-mini" as not found because the hosted-services pages it read
list only Inkling 2 Small. The vendor's own pricing page and model card are
the source.

## Sources

Fetched 2026-12-08: `thinkingmachines.ai/tinker/pricing/`,
`thinkingmachines.ai/legal/terms/`, the Tinker docs site
(`tinker-docs.thinkingmachines.ai`: models and pricing, deprecations,
quickstart, LoRA primer, checkpoints, deployment, OpenAI-compatible
inference, cookbook recipes and eval), the `tinker-cookbook` repository,
and `huggingface.co/thinkingmachines/Inkling-2-Mini`. The lead re-read the
free-tier footnote, s.1(f), s.3(c), the two use-policy clauses and the model
card's parameter and licence lines directly; the full list and the quoted
rows are in appendix A.
