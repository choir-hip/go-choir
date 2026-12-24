# OpenRouter free models and Synthetic's allowance

Reference page (convention: [README.md](README.md)); also the OpenCode Go free models. Read before naming a `:free` OpenRouter model or Inkling 2 Mini in a policy.

What: the two routes the paper's owner chose its first models from (owner,
2026-12-09: "free models first, then luna, then synthentic"). Observed
2026-12-09. Nothing here is proved by a call from Choir; the mission notes M8
and M9 (raw reads of the vendors' pages and the gateway's journal, 04:25Z and
04:30Z) and a plain unauthenticated fetch of both vendors' public model lists
that day are the sources.

## How we call them

- OpenRouter: one provider, `internal/provider/openrouter.go`; the request's
  model selects the model, and `GATEWAY_OPENROUTER_MODELS` only seeds the
  provider (`internal/provider/provider.go` registers the first entry). The
  gate is the catalogue: the policy validator refuses an id the catalogue does
  not list (`internal/modelpolicy/validate.go`, `pools.go`).
- Synthetic: the same shape (`SyntheticProvider`, model chosen per request).

## OpenRouter free tier (relayed from M9's read of /docs/api/reference/limits)

- Under 10 credits purchased: 20 requests a minute, 50 a day. At 10 credits or
  more: 20 a minute, 1,000 a day (the vendor's published limits). The refusal
  codes name the day cap "free-models-per-day" and the minute cap
  "free-models-per-min", per account and not per model: UNVERIFIED whether a
  second free model adds allowance. The journal also shows the high-balance
  spelling "Rate limit exceeded: free-models-per-day-high-balance."; the
  gateway logs it as a refused payment (429, free-models-per-day-high-balance)
  so the host alert tells it apart from HTTP 402 insufficient credits.
- The paper makes about 22,000 model calls a day (M8). One free model at the
  published 1,000 a day serves under 5% of that.
- Data: providers that log are not routed to unless the account's
  model-training toggle is on. This model's endpoint policy is UNVERIFIED.
  Terms (Aug 31, 2026) 5.1 allow use "to the extent you incorporate the Service
  into your own products"; automated use and resale are not addressed.

## The catalogued owner models (public list, 2026-12-09; Muse Ember free retired 2026-12-17; INTELLECT-4 free added 2026-12-24)

- `meta/muse-ember-1.1:free` was catalogued from 2026-12-09 until 2026-12-17,
  when OpenRouter answered it HTTP 404 "This model is unavailable for free.
  The paid version is available now - use this slug instead:
  meta/muse-ember-1.1" and the free variant hit the daily free-model cap. It was
  removed from the catalogue and from the provider's request rules; the paid
  `meta/muse-ember-1.1` is a different, unpriced id. (Its listing was 1,048,576
  context, 524,288 max output, text/image/video/file/audio in, price 0/0, both
  upstreams accepted tool_choice "auto" only.)
- `~recursive/flint-latest:free`: an alias ("always redirects to the latest
  model in the Flint family"), today `recursive/flint-v1.1`; 262,144 context,
  235,929 max output; text only; tools but no tool_choice and no
  reasoning_effort listed (neither is sent); reasoning mandatory; price 0/0.
  The model behind the id changes without a release; the vendor returns the
  resolved id `recursive/flint-v1.1`, with or without `:free`, and the same
  request rules apply to it. `recursive/flint-v1.0:free` is gone from
  the list and answers 404 on every call (495 of 495 in 7 days).
- `prime-intellect/intellect-4:free` (owner 2026-12-24, replacing retired
  `opencode-go/subq-savant-1.4-free`): OpenRouter public `/api/v1/models` and
  `/api/v1/models/prime-intellect/intellect-4-20261218/endpoints` (fetched
  2026-12-24): canonical slug `prime-intellect/intellect-4-20261218`,
  1,048,576 context, 131,072 max completion tokens, text-only input (opted out
  of image input in `TextOnlyModels`), `tools` and `tool_choice` supported,
  reasoning mandatory with `supported_efforts: ["max", "high", "low"]` and
  `default_effort: "max"` (`openRouterReasoningEffort` maps `none`/`minimal`/
  `off`/`disabled`/`false` to `low`, `medium` to `high`, `xhigh` to `max`),
  price 0/0 (paid `prime-intellect/intellect-4` lists $0.10/M in, $0.01/M cache
  read, $0.40/M out and does not match the `:free` pricing row). Shares the
  OpenRouter account's free-model daily allowance (`free-models-per-day`); a
  429 quota refusal trips the model's circuit breaker immediately and fails
  over to the next pool member (`chatgpt/gpt-6-luna`).
- Synthetic `hf:thinkingmachines/Inkling-2-Mini`: public `GET /openai/v1/models`:
  always on, Beta, context_length 1,024,000 on the endpoint while the models page says "1000k"; we store the lower, 1,000,000, max output
  65,536, text and image in, tools, json_mode, structured_outputs, reasoning;
  efforts low, medium, xhigh only; list price $0.08 in, $0.02 cache read, $0.40
  out per million. Included in every subscription (M8). Cache reporting and
  tool_choice behaviour for this model: UNKNOWN.

## OpenCode Go free models (owner ruling 2026-12-09, accepted risk)

- `opencode-go/subq-savant-1.4-free`: retired on 2026-12-24 after OpenCode Go
  answered HTTP 410 `ModelDeprecated` ("Model subq-savant-1.4-free has been
  deprecated. Use subq-savant-1.5 instead."). Removed from the catalogue and
  the OpenCode wire switch (historical $0 pricing row kept); replaced in the
  paper's free-lead spread by `openrouter/prime-intellect/intellect-4:free`.
- `opencode-go/iceman-contributor-free`: free in exchange for permission to
  use prompts and completions to improve the model; listing 262,144 context,
  131,072 output.
- `opencode-go/beam-free`: 410 ModelDeprecated, "Use beam-contributor"; dead.
- Terms (M5, relayed): Go is "designed for OpenCode and other coding agents";
  the Zen page says free chat models require OpenCode; the terms limit use to
  internal use, ban unattended processes and programmatic extraction, and
  allow suspension and loss of credit. The owner accepted the account risk
  (2026-12-09). Our requests send `User-Agent: choir-gateway/0.1` and
  `x-opencode-session` on every call. Undo: remove the members from the policy.

## Synthetic's allowance

Synthetic's plans are priced and limited on its pricing page; its pricing
page says every plan "allows extra usage at API pricing". The allowance is
shared with the DeepSeek model the paper already uses. Whether a given
account has extra usage on is not recorded here.

## Rules we follow

- A model is unproved until `choir paper policy verify` returns it as the
  serving model for a role.
- An alias id is entered exactly as the vendor lists it, with the tilde.
- Do not add a limit, bucket or spacing to our calls to stay inside a free
  tier (CLAUDE.md, Delivery); a vendor refusal fails the thread over to the
  next pool member.

## Sources (fetched 2026-12-09)

- OpenRouter public model list, `/api/v1/models` (no key): fields above.
- Synthetic public `GET /openai/v1/models` and `/docs/api/models`: fields above.
- Mission notes M8 and M9 (raw reads of Synthetic's models and pricing pages,
  OpenRouter's limits and terms pages, and the gateway journal).

## Editorial image generation

The host gateway serves `POST /provider/v1/host/images/generations` from an
ordered image model pool parsed from `GATEWAY_IMAGE_MODEL` (comma-separated
`provider/model` entries; bare model names default to `openrouter`), with
`GATEWAY_IMAGE_QUALITY` and `GATEWAY_IMAGE_REASONING_EFFORT` defaulting to
`medium`. Supported image providers:

- `chatgpt/<model>` (`ChatGPTImageProvider`, `internal/provider/imagegen_chatgpt.go`):
  uses the shared Codex OAuth token (`CHATGPT_AUTH_PATH`) on
  `https://chatgpt.com/backend-api/codex/responses` with the hosted
  `image_generation` tool (`quality`, `size`) and `reasoning.effort`. Verified
  live on Node B 2026-12-21 with `gpt-6-luna` (`medium`, `1024x1024`, ~3.2 MB
  base64 PNG returned in `response.output_item.done`).
- `openrouter/<model>` (`OpenRouterImageProvider`, `internal/provider/imagegen.go`):
  uses `POST /api/v1/images` with `OPENROUTER_API_KEY`, `n: 1`, and
  `response_format: "b64_json"`.
- `synthetic/<model>`, `river/<model>`, `opencode-go/<model>`,
  `opencode-zen/<model>` (`OpenAICompatImageProvider`): uses each provider's
  existing API key and OpenAI-compatible `POST <baseURL>/images/generations`.

Corpusd reaches the gateway on loopback port 8084 by default
(`CORPUSD_GATEWAY_URL`). Staging (`nix/choir-home.nix`) sets
`GATEWAY_IMAGE_MODEL=chatgpt/gpt-6-luna`, `GATEWAY_IMAGE_QUALITY=medium`, and
`GATEWAY_IMAGE_REASONING_EFFORT=medium`. The gateway checks per-provider
daily budgets before calling each pool member (skipping over-budget members and
returning HTTP 429 if all members are over budget), records spend in
`paid-spend.json` (positive `usage.cost` when reported, else $0.10 unpriced
estimate), and emits a K20 shadow-meter event.

[OpenRouter quickstart](https://openrouter.ai/docs/quickstart)
and [Images API guide](https://openrouter.ai/docs/guides/overview/multimodal/image-generation).
