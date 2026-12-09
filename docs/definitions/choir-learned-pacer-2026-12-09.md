---
definition_version: 7
readiness: drafted
authority: 'the owner, 2026-12-09, rulings R18 and R19: the Devin pacer becomes the pacer for every model, not a Devin special case; limit-aware at two scopes from the start (the model, and a provider bucket, class or key park), the scope read from the refusal (status, body, headers), a call routed around when any scope it falls under is at its limit, no hand-set numbers. R12: "A limit we learned is not a limit we invented" (CLAUDE.md "No limits on our own model calls": backing off after a provider''s real refusal stays).'
review:
  reviewer: none (drafted; two seats review this design before any code)
  frozen_ref: none
  verdict: none
  evidence_ref: docs/problems/gateway-does-not-learn-provider-limits-2026-12-09.md
start:
  captured_at: 2026-12-09T15:00Z
  source:
    canonical_ref: origin/main 65726526c
    deploy_identity: unknown (not read; docs only)
  what_is_true_now:
    - 'The problem record has the evidence: 134 trips in 14.5 hours over 10 restarts, no rate-limit header logged for any provider, Devin''s pacer a provider-wide hourly token ceiling from person-written numbers, in memory.'
    - 'Unknown: Muse''s scope, OpenCode 429 scope and reset, what headers vendors send.'
finish:
  deliver: The gateway keeps what each provider has shown of its limits, per scope, across restarts, and routes a call around a scope at its limit without a probe, a trip or a mail.
  artifact: 'slice 1 (headers logged), then one pacer replacing hourPacer, with the key park narrowed, a persisted state file and the Devin 403 moved to the breaker.'
  acceptance:
    - action: after slice 1 has run a full UTC day on staging, count the logged rate-limit header lines per provider and read them for Muse, nemotron, flint, iceman
      proves: the scope and reset of each unknown above, by evidence
      evidence_class: gateway journal counts
    - action: after slice 2, compare breaker trip lines per day with 134, restarts included, and count trips of models whose only recent refusal was a key park
      proves: probes into a known limit are gone and collateral trips are 0
      evidence_class: deployed proof from the gateway journal, rerunnable script
value:
  better_means: fewer refused calls into limits the gateway has already met, and no owner mail for them, with no number written by a person.
  goodharting_would_be: fewer trips because limits became caps on our own calls; a model held when the provider would have served it (Muse); a limit learned from a 403.
boundaries:
  mutation_class: slice 1 yellow; slice 2 red (gateway breakers, provider calls, quota answers)
  must_preserve: 'the breaker for faults; the typed QuotaExhaustedError answer and the guest ledger; no switch; no cap, bucket, spacing or quota on our own calls.'
now:
  status: working
  slice: 'design for review (S0)'
  belief: 'the design below is enough to review; the open questions decide slice 2, not slice 1'
  next_action: 'two seats read this and the problem record against internal/gateway and internal/provider; slice 1 may be built without waiting (no behaviour change)'
---

# The learned pacer (design, 2026-12-09)

Standing: undecided | kind: wanted | settled-by: nothing

Station of no mission yet: the campaign file lists a mission per file, so
this file is a candidate station; adding it to
[the campaign](choir-campaign-2026-11-27.md) is the lead's act. Problem and
evidence: [the record](../problems/gateway-does-not-learn-provider-limits-2026-12-09.md).
Code named is `internal/gateway` and `internal/provider` at 65726526c.

## 1. What a limit is, and what is not one

A **limit** is a provider's refusal of a valid call because of volume: a 429
or 402 that names or implies an allowance, a Devin `resource_exhausted`, a
ChatGPT `usage_limit`, a Synthetic quota. Everything else is a **fault** and
stays on the breaker: 5xx, timeouts, transport, 401, a 403
`permission_denied`, content-filter 400s (uncounted, as today), a 404/410
(model gone), and a 429 whose scope and window cannot be read. A 403 never
teaches a limit: `devin.go:374` stops returning `QuotaExhaustedError` for
`permission_denied` and `unauthenticated` and returns a fault the breaker
holds (its doubling ladder, `circuit_breaker.go:138-139`, is unchanged).

## 2. Signals per provider today

| Provider | Signal now | Reset now |
| --- | --- | --- |
| generic quota 429 | body markers `quota.go:187` (usage_limit, insufficient_quota, ...) | Retry-After (`quota.go:102`) |
| OpenRouter | `per-day` in the body is quota, `per-min` is not (`openrouter.go:222-231`) | none; the breaker's estimate |
| OpenCode | any 429 or 402 or 401 parks the key (`opencode_keys.go:187-209`); 429 60 s | the park |
| Synthetic | quota body, weekly percent in `x-synthetic-quotas` (`quota.go:130,204`); concurrency 429 has no Retry-After (`synthetic_gate.go`) | `nextRegenAt` / `renewsAt` |
| Devin | `resource_exhausted` is quota, 403 also typed quota (`devin.go:357,374`) | `devinResetAt` from header, metadata or body |
| ChatGPT | `usage_limit_reached` in the body | Retry-After |

Learned from: the status and body code (already read); the headers
`Retry-After`, `X-RateLimit-Limit`, `-Remaining`, `-Reset` where sent (read
for none of OpenRouter and OpenCode today); and, when a provider states
nothing, the pacer's own count of calls and tokens served per window up to the
first refusal (nemotron: 1,006 served, then refused, against a documented
1,000). The count is an observation of the provider, not a quota we set.

## 3. Two scopes, and classing a refusal

A **scope id** is `model:<provider>/<model>` or `bucket:<provider>/<code>`.
A refusal is classed by what it names:

1. a bucket code in the body or a header names the bucket (OpenRouter
   `free-models-per-day[-high-balance]`, `free-models-per-min`; a Synthetic
   or ChatGPT named limit): scope `bucket`, and the model **joins** the bucket
   because its own call was refused with the code;
2. no code (OpenCode `rate_limit_error`, Devin `resource_exhausted`): scope
   `model`;
3. unreadable: `model`, the narrowest, and the reset falls to the breaker.

Membership is never listed by hand and never taken from the catalogue's free
flag (that would hold Muse for 1,753 good calls). A model not yet seen refused
is dialed once, and joins on its own refusal; that one call is the price of
not guessing, and the first-call refusal of flint-latest today is its size.
A key park is a **bucket scope** only for 401 and 402 (key facts); a 429 no
longer parks the key. If slice 1 shows OpenCode's 429 is key-wide, its code
becomes `bucket:opencode/key` by the same rule, from evidence, not a guess.

## 4. Routing around, with the fallback chain and the breaker

The pacer's `admit` sits where `hourPacer.admit` does (`circuit_breaker.go:297`),
before the model breaker, for every call. A call is refused locally when any
scope it falls under is limited until a time in the future: its model's, or any
bucket it is a member of. The answer is the existing typed
`QuotaExhaustedError` with that reset and `RetryAtEstimated` false when stated
or learned; the guest ledger marks it (`toolloop.go:1212-1223`) and the pool's
fallback chain moves on as for any held model. The supply watch treats it like
`Shed` (`supply_watch.go:202`): not a refusal, not a success, no
SUPPLY-MODEL-DOWN line and no mail while the reset is in the future. A pacer
hold never touches the breaker, so a limit cannot accumulate trips; when the
reset passes, one probe is dialed. If it is refused again the scope's reset is
extended by what was learned, or, with none stated, by the breaker's existing
ladder, labelled estimated. Faults feed the breaker as today.

## 5. What replaces the person-written numbers

No start, floor, cap, factor, reserve or timing survives. The Devin hour
becomes the `tokens` meter over the window the evidence gives.

- **Window and reset:** stated by a header or the body, else the shortest of
  hour, UTC day, seven days that fits the served count and the refusal.
  Hour and day are the calendar's units, not tuned values; the fit rule is the
  one assumption (open question 3).
- **Ceiling:** the count served in the window at the latest refusal, with no
  margin: crossing a limit costs one refused call, which routes, so a margin
  buys nothing. A later clean window with a higher count raises it to that
  count (the limit is at least that). No ceiling exists before a first
  refusal, so nothing is shed on a guess, which today's 40M start does.
- **Shedding threads before the wall** (the share controller) is deleted in
  slice 2. It is a spacing of our own calls fitted to one account. If the
  learned ceiling is shown to buy fewer refusals, it returns as its own
  station with a derivation; this design does not carry it.
- Learned ceilings are gateway-wide: a provider account's limit is shared
  across computers.

## 6. Persistence

State (scope id, members, stated or learned reset, window, ceiling,
learned-at) is written to a small file in the gateway's state directory at
each change, replaced atomically. The guest `QuotaLedger` already persists
(`quota_ledger_state.go:114-150`); the Devin ceiling does not (`devin_pacing.go:26`).
Load drops an entry whose reset has passed, a scope whose model is not in the
catalogue, and a window older than its length. Only knowledge persists; no work
resumes, so "a crash restart never resumes work" holds. A missing or corrupt
file is an empty pacer and one log line. No switch.

## 7. Slices

**Slice 1 (yellow, one seat, no behaviour change).** Beside the
`rejected request` line (`rejected_request.go:22-36`), log, for every
provider and for 2xx as well as 429, `Retry-After`, `X-RateLimit-Limit`,
`-Remaining`, `-Reset` (and `x-synthetic-quotas`, already read, only when
present), value-only, never an Authorization or key; sampled for 2xx so volume
is not the story (log volume stays visible). Proof: after one UTC day, per
provider counts of header lines; Muse's 200 against nemotron's and flint's
429 (equal Limit/Reset and falling Remaining is one bucket); iceman's 429
headers; the first iceman success after 00:00Z. Claim: C-s1.

**Slice 2 (red, two seats).** The pacer with both scopes, persisted state,
`devin.go` 403 as a fault, the key park off for 429, the shed controller
deleted. Failure list first (each fails on main): a second model refused with
the bucket code joins and both are then answered locally with the reset and no
breaker trip; a model never refused (Muse) is dialed while the bucket is
exhausted; a refusal with no code scopes to the model; a 429 on one OpenCode
model does not park the key for another; a Devin 403 does not reach the
learning path and `resource_exhausted` does; a pacer answer is not counted by
the supply watch and writes no DOWN line; a restart loads state and drops a
stale entry; headers set the reset, with no key in the log. Proof on staging
from the journal: trips per day against 134 (expected removal 59 to 100 in
the day read); trips caused by a key park 0; mails for a scope within its
learned reset 0; refused calls into nemotron/flint after the first 0 in a
restart-spanning day; Muse still served. Claim: C-s2. Ring-Expedite: owner
mailed for probes into a known limit.

**Slice 3 (later, own station).** 404/410 "model gone" as a retired class, so
stale chains stop being walked (89 flint-v1.0 and 79 beam-free calls today).

## 8. Rollback and calibration

Slice 1: revert the commit. Slice 2: revert; the state file is then ignored,
and deleting it loses only knowledge. The old `hourPacer` returns with the
revert, including its numbers; that is the cost of rollback, named.
Calibration claims to enter before each slice (not written yet): C-s1, the
header day will show `X-RateLimit-*` on the OpenRouter 429s and show Muse in
a different bucket (probabilities and settle-by at entry); C-s2, trips per
restart-spanning day fall by at least 59 with the key-park collateral 0.

## 9. Residuals and open questions

1. Is OpenCode's 429 per model or per key? Evidence: subq served 2,229 beside
   iceman's wall. Slice 1 header or a second day settles it; until then slice
   2 treats it as model-scoped on that evidence and says so.
2. Is Muse outside the free bucket or on its own counter? Slice 1.
3. The window-fit rule (hour, day, seven days) is the one assumption; with a
   header it is not needed. Does the owner accept it as derived from the
   calendar, or wait for headers?
4. Iceman's 42 trips (0 to 41 removed) depend on a daily window; unknown.
5. Is the shed controller worth keeping once the ceiling is learned? Default:
   delete, as above.
6. State is gateway-wide and one file: a second gateway host would need it
   shared; not designed here (K6 owns hosts).
7. Not read: Devin's ceiling history 11-10 to 12-08, the days before today.
