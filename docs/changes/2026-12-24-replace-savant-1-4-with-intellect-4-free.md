---
date: 2026-12-24
title: replace retired opencode-go/subq-savant-1.4-free with openrouter/prime-intellect/intellect-4:free
class: red
---
What: Retired `opencode-go/subq-savant-1.4-free` from `internal/modelcatalog` and `internal/provider` (`openCodeWireShapeForModel` and the Savant-only `openCodeResponsesToolChoice` helper), keeping its historical `$0` row in `internal/llmcost/pricing.go` so past ledger entries still price at zero. Catalogued `openrouter/prime-intellect/intellect-4:free` from OpenRouter's live `/api/v1/models` and `/api/v1/models/prime-intellect/intellect-4-20261218/endpoints` listings (2026-12-24): 1,048,576 context window, 131,072 max completion tokens, text-only (`TextOnlyModels`), `tools` and `tool_choice` supported, mandatory reasoning with `supported_efforts: ["max", "high", "low"]` (`default_effort: "max"`), and `$0/$0` pricing (`intellect-4:free` row; paid `prime-intellect/intellect-4` and `prime-intellect/intellect-4-20261218` do not match it). Added `openRouterIsIntellect4` in `internal/provider/openrouter.go` so Choir's `reasoning_effort` values map onto `[low, high, max]` (`none`/`minimal`/`off` -> `low`, `medium` -> `high`, `xhigh` -> `max`) instead of sending unsupported values or falling back to `max`. Updated `docs/reference/OPENROUTER-FREE-AND-SYNTHETIC.md`. Compiled default pools and default policy text are unchanged; after staging deploy, the live Paper `System/model-policy.toml` replaces `opencode-go/subq-savant-1.4-free` (and drops already-retired `openrouter/meta/muse-ember-1.1:free`) with `openrouter/prime-intellect/intellect-4:free` via `choir paper policy set` and proves it via `choir paper policy verify`.

Why: Live Node B gateway logs on 2026-12-23/24 showed 39 HTTP 410 `ModelDeprecated` rejections on `opencode-go/subq-savant-1.4-free` ("Model subq-savant-1.4-free has been deprecated. Use subq-savant-1.5 instead."). Owner directed (2026-12-24): "Replace savant 1.4 with prime-intellect/intellect-4:free".

Proof: Pending staging deploy and `choir paper policy verify` (not yet proved on staging). Locally verified uncached `-race` suites across `internal/modelcatalog`, `internal/modelpolicy`, `internal/provider`, `internal/llmcost`, and `internal/gateway`, plus repo gates.

Replaced: `opencode-go/subq-savant-1.4-free` in `internal/modelcatalog` and `internal/provider`.

Undo: `git revert` this commit (and `choir paper policy rollback` on the Paper computer if the live policy was updated).
