# The gateway does not learn provider limits, so breakers probe known walls (2026-12-09)

Mutation class: green (this record). The fix is red (provider calls, gateway
breakers); its design is
[the learned pacer](../definitions/choir-learned-pacer-2026-12-09.md).
Rollback: revert the commit.

## Problem

Models trip their breakers and mail the owner for limits the gateway has
already met. The gateway keeps no knowledge of a provider's limit beyond the
model's breaker hold, which lives in memory and starts over at every restart.
One special case learns a limit, Devin's hourly token ceiling, and it learns
from a signal that is sometimes not a limit.

## Evidence

Gateway journal, 2026-12-09 00:00Z to 14:31Z, one read (56,522 lines; the
read and its parse are in the lead's scratch, report M23). Counts are journal
lines unless marked heuristic.

- 134 breaker trips in 14.5 hours, over 10 gateway restarts. Breakers, parked
  keys, quota holds and the Devin ceiling are memory only, so each restart
  relearns: the OpenRouter daily cap learned at 04:48 was probed again at
  13:58 and flint-latest again at 14:12, each with an alert mail.
- By cause: iceman (OpenCode 429, no stated reset) 42; Devin 403 typed as
  quota 26; nvidia/nemotron free daily cap 26; flint-latest, same cap, 12
  (its first call of the day was refused: the cap is account-wide, not per
  model); subq 18 and beam-free 5 as collateral of the key park (below);
  luna 401 5.
- The key park: OpenCode has one key in service. Any 429 parks it for 60
  seconds for every OpenCode model (`openCodeRateLimitPark`,
  `internal/provider/opencode_keys.go:29`, `park` at :187-209; "every OpenCode
  key is parked", `provider.go:1531-1533`). 23 of 23 subq and beam-free trips
  came within 75 seconds of an iceman 429; subq never received a 429 of its
  own and served 2,229 calls beside iceman's wall.
- No `Retry-After` or `X-RateLimit-*` response header is logged for any provider (`x-synthetic-quotas` is, by `syntheticQuotaSummary`).
  `logRejectedRequest` writes status and the body's reason, and one header,
  `X-Amzn-Errortype` (`internal/provider/rejected_request.go:22-36`). HTTP headers
  are read only for Retry-After (`quota.go:102`) and Synthetic's
  `x-synthetic-quotas` (`quota.go:130`). Whether OpenRouter or OpenCode sent
  `X-RateLimit-*` or `Retry-After` is unknown. OpenRouter's published page
  (vendor text, read 2026-12-09) says a free-model 429 carries them.
- Muse Ember (OpenRouter free) served 1,753 of 1,761 calls with no 429 while
  nemotron and flint were refused in the same minutes. It has its own limit or
  is outside the bucket; unknown until headers are read. Treating every id
  with a `:free` suffix as one bucket would have wrongly held it (the catalogue
  has no free field; the suffix is only in the id).
- The Devin pacer (`internal/gateway/devin_pacing.go`) learns one ceiling per
  provider (not per model) from input tokens per UTC hour, and a quota error
  after a call ran (`circuit_breaker.go:326` calls `trip`, `devin_pacing.go:217`)
  lowers it. Start 40M (:36), floor 10M (:40), cap 60M (:42), 0.95, 5%, a 10%
  reserve and the timings are one person's fit to a few hours of one account
  (the start to hours 10 and 11 of 2026-11-10, the floor to hours 07 and 08,
  `devin_pacing.go:30-40`; commit 8677362df). State is memory only
  (`devin_pacing.go:26`).
- Devin's 403 `permission_denied` is typed `QuotaExhaustedError`
  (`provider/devin.go:374`, "session or plan refused") and so reaches `trip`.
  26 such 403s today; the pacer's guards held (token count 0: "trip not
  learned: count too low"), but a 403 after a busy hour would teach the
  ceiling down. A 403 is a fault, not a limit.

## Belief

The gateway should learn each limit from the provider's own refusal, at the
scope the refusal names, and keep it across restarts. Removing the probes into
known walls, the key-park collateral and the post-restart relearns would have
removed 61 to 102 of the 134 trips and 3 to 5 of 6 alert mails in the window
read (from its own counts: nemotron 26 + flint 12 + subq 18 + beam-free 5 = 61, plus
iceman 0 to 41 depending on whether its wall has a daily window, its first
trip being unavoidable). The Devin special case is deleted and the breaker's own quota holds learn the reset. The
design is in the station file; this record does not repeat it.

## Remaining error

- Whether Muse is outside the OpenRouter free bucket or has its own counter.
- Whether OpenCode's 429 is model-scoped (inferred from subq serving through
  iceman's wall, not shown) and whether iceman's wall resets daily (a success
  near 00:00Z tomorrow would suggest it).
- What reset or limit headers each vendor sends: none are logged.
- My attribution of 429 lines that carry no model to the preceding request
  line is heuristic; trip lines, which carry the model, agree (nemotron 26,
  flint 12).
- One day, from 00:00Z; the window before it and the days since the Devin
  pacer landed were not read.
