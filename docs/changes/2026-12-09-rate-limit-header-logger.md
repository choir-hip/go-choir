---
date: 2026-12-09
title: the gateway logs each provider's rate-limit headers
class: red
---
What: `internal/provider/ratelimit_log.go` writes one journal line, `provider: ratelimit provider=<p> model=<id> status=<n> [frame=end] <header>=<value>...`, for each provider, catalogued model, exact status and changed tuple of the allow-listed rate-limit headers (`Retry-After`, `X-RateLimit-*`, and Synthetic's quota numbers) on every model-call response of OpenRouter, River, Synthetic, OpenCode (parked attempts included), ChatGPT (the 401 retry included), Bedrock and Devin (the HTTP response and the Connect end-stream frame, read before the refusal is classified). Values are checked by shape and capped; at most two lines a minute per key; only the catalogue id is logged. The Synthetic quota summary line now keeps a valid RFC 3339 regen time and drops anything else. It reads header maps only and changes no call, retry, breaker count, key park or answer.
Why: the gateway relearns provider limits blind (docs/problems/gateway-does-not-learn-provider-limits-2026-12-09.md); no provider's rate-limit header was ever logged, so the scope and reset of Muse, OpenCode and OpenRouter limits are unknown. Slice 2 of the learned pacer is designed from this evidence.
Proof: not proved; the claim `20261209T1700Z-ratelimit-header-day` settles it from the journal after one full UTC day on staging. Unit tests per call site pass locally under -race.
Replaced: nothing; it adds the first log of these headers.
Undo: revert the commit.
