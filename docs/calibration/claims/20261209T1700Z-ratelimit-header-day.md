---
id: 20261209T1700Z-ratelimit-header-day
recorded: 2026-12-09T17:00Z
who: k7-pacer design worker
kind: landing
p: 0.7
settle_by: 2026-12-12T00:00Z
evidence_source: the count and content of `provider: ratelimit` lines per provider and class in the gateway journal over the first full UTC day after the deploy that carries slice 1, read with journalctl on the host
status: open
---
In the first full UTC day after slice 1 deploys, OpenRouter free-model 429
lines carry an `X-RateLimit-Reset` (and Limit), and Muse's 2xx lines carry a
Limit or Reset different from the one nemotron and flint share. False if the
OpenRouter 429 lines carry no Reset, or Muse's tuple equals nemotron's. Against:
OpenRouter's page promises these headers on free-model 429s, but the gateway
has never read one, a proxy may strip them, and Muse may be a different
counter that happens to report the same limit.
