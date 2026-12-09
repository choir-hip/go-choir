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
  artifact: 'slice 1 (headers logged), then the breaker''s own quota holds given a scope and a state file, the key park narrowed, the Devin 403 held, hourPacer deleted.'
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
  belief: 'revision 2 after both seats blocked revision 1 (receipts pacer-r1-seat1 and -seat2): no count ceiling, no second hold store; the open questions decide slice 2, not slice 1'
  next_action: 'two seats read this and the problem record against internal/gateway and internal/provider; slice 1 may be built without waiting (no behaviour change)'
---

# The learned backoff (design, revision 2, 2026-12-09)

Standing: undecided | kind: wanted | settled-by: nothing

**The rule.** The gateway holds a scope only after that scope's own provider
refusal, until the provider's stated reset (else the breaker's existing
escalating estimate), then lets one probe through; it never refuses a call on
a count, share, window or margin we chose. So this is a learned backoff, not a
limit on our own calls (CLAUDE.md "No limits on our own model calls"). What
is learned is the reset time and which models share a scope, from refusals and
headers. Revision 1 learned a count ceiling and fitted a window; both seats
blocked it as an own-call cap and an invented window, and both are deleted.

Candidate station; adding it to [the campaign](choir-campaign-2026-11-27.md) is
the lead's act. Evidence: [the record](../problems/gateway-does-not-learn-provider-limits-2026-12-09.md).
Code at 65726526c.

## 1. Build on what exists

The breaker already does the backoff for a model: on a quota refusal
`observeModelOutcome` opens the model's breaker until the stated reset
(`TripUntil`, bounded by `quotaCooldownMax`), else the doubling quota
cooldown (5 min to 1 h, `circuit_breaker.go:138-139`), and records a
`quotaHold` (`:100`, `:451-521`); `quotaRefusal` (`:410`) answers calls
meanwhile with a typed `QuotaExhaustedError{CircuitOpen}` and the guest
ledger marks it (`toolloop.go:1222` skips the mark only when `Shed`). There is
**no second hold store**: the pacer is this store plus three additions. The
Devin `hourPacer` (`devin_pacing.go`, count, share, 40M, floor, cap, 0.95,
5%) is deleted whole. This reads owner ruling R18 as "one mechanism for every
model"; open question 1.

1. **Scope.** A hold's key is `model:<provider>/<model>` or
   `bucket:<provider>/<code>`; `quotaRefusal(model)` answers from the model's
   own hold or the hold of any bucket the model has joined. The model's
   breaker is tripped to the bucket's reset when the bucket is held, so
   breaker and hold stay one state.
2. **Headers.** The reset is read from `Retry-After` (`quota.go:102`),
   `X-RateLimit-Reset`, `x-synthetic-quotas` (`quota.go:130`) and the body,
   as today plus the `X-RateLimit-*` header, which no code reads now. A
   reset more than `quotaRetryAtHorizon` (8 days, `quota.go:98`) away, or not
   in the future, or unparseable, is unreadable and the estimate is used.
3. **Persistence.** See section 5.

## 2. Classing a refusal

| Refusal | Class | Held by |
| --- | --- | --- |
| 429/402 naming a bucket code (OpenRouter `free-models-per-day`, `-high-balance` as a separate code, Synthetic or ChatGPT named limit) | limit, bucket scope; the model joins on its own refusal | reset from headers, else estimate |
| 429 `usage_limit`, quota markers, Devin `resource_exhausted`, no bucket code | limit, model scope | stated reset, else estimate |
| OpenRouter `free-models-per-min` | not quota, as `openrouter.go:222-231`; a short hold only when a header gives its reset | header |
| Synthetic concurrency 429 ("too many concurrent", `synthetic_gate.go`) | fault, short backoff, never learned | the existing streak (`ErrUpstreamConcurrencyLimit`) |
| 5xx, timeout, transport, content-filter 400, 401 | fault | breaker as today; 401 on the hard ladder (`upstream_hold.go:30-31`) |
| Devin `permission_denied` (403) | fault, never a limit | see below |
| 404/410 model gone | fault (slice 3 retires it) | breaker as today |
| a 429 with no scope or reset | model scope, estimate | breaker ladder |

Membership is never hand-listed and never from the catalogue's free flag;
Muse joins nothing it is not refused by. A model not yet refused is dialed
once and joins on its own refusal, so a call in flight from a non-member when
the bucket opens may be refused and join; accepted. Two distinct codes are two
buckets and never merge through a shared member.

**Devin 403.** `devin.go:370-374` stops returning `QuotaExhaustedError` for
`permission_denied` and returns a new sentinel `provider.ErrPermissionDenied`.
Nothing holds a plain 403 today (`providerFailureCounts` ignores 4xx,
`circuit_breaker.go:649-688`; `isHardUpstreamStatus` is 401 only, by a
comment that refuses a bare 403 as request-shaped, `upstream_hold.go:85-97`).
So `observeModelOutcome` gets one arm beside the `isHardUpstreamError` one
(`:538`) for that sentinel: `b.Trip(c.hardCooldown)`, the hard ladder (15 min
doubling to 6 h), per model, no learning of any kind. `isHardUpstreamStatus`
is not widened. This changes what a Devin 403 does to guests (a model hold of
the hard ladder instead of the quota ladder); named, tested.

## 3. Key parks keep key identity

The OpenCode key pool knows which key it parked; the gateway does not. A 401
or 402 parks that key (`opencode_keys.go:187-209`) and calls rotate to a
healthy key; the park is not a scope the gateway holds, so a healthy key's
models are never held. A 429 parks a key only when another key is healthy to
rotate to (the shape of the 401 case, `:197-202`); with one key (today) a 429
is the model's refusal alone, scope model, and 23 collateral trips today go.
When every key is parked the pool's error (`provider.go:1531-1533`) becomes a
typed answer carrying the earliest unpark time, counted against no model's
breaker and no supply watch; it is the pool's state, not a model's. If the
slice-1 headers show OpenCode's 429 is key-wide, its refusal gets a bucket
code `opencode/key` by the rule of section 2, from evidence; slice 2 is gated
on that day's reading.

## 4. What the answer carries; guest, supply watch, NoShed

A held call is answered `QuotaExhaustedError{CircuitOpen: true, Shed: false,
Held: true, RetryAt: reset, RetryAtEstimated: as held}`. `Held` is a new typed
flag, not `Shed`: `Shed=false` so the guest marks its ledger and its fallback
chain moves on (`toolloop.go:1222`); with `Shed=true` it would not, and the
chain would cycle through the hold. The supply watch skips a `Held` answer
whose reset is stated or learned and in the future (`supply_watch.go:202`,
beside `Shed`): a model at a known limit is limited, not down, so no
SUPPLY-MODEL-DOWN and no mail. An estimated hold still counts, as every
`CircuitOpen` answer does today, because an estimate means the cause is not
known. A `NoShed` sole-candidate call (`circuit_breaker.go:385`) under an
estimated hold is admitted as the one in-flight probe, one at a time and at
most one per `quotaProbeWait` (`:121`, existing), because an estimate is ours,
not the provider's; it is not admitted under a stated or learned reset. If
every member of a role is held, behaviour is the guest's existing one (the
paid tail, then the incident wait); a test pins it.

## 5. Persistence

A new gateway setting `GATEWAY_LIMIT_STATE_PATH`, read in `config.go` beside
`IdentityStorePath` (`:44-46`, `:93`) and wired in `cmd/gateway/main.go` beside
`SetPersistencePath` (`:32-37`); the deploy unit sets it to a file in the
gateway's own state directory, mode 0600, written atomically (temp file and
rename) at each hold change, never read by another process. Unset (a test or
dev) means memory only, like the identity store; staging and production set
it, so it is not a switch on behaviour. State: scope key, members, reset,
estimated, written-at. Load drops: a reset in the past or beyond
`quotaRetryAtHorizon`; written-at in the future (the clock went back) or a
reset further than the horizon from written-at; a model not in the
catalogue. Surviving holds re-open the model breaker with `TripUntil`, so the
rule of section 1 holds after a restart. A write failure logs one line and
the pacer continues in memory; a corrupt file is an empty state and one line.
A clock that runs fast or slow shifts a held reset by the skew; named, bounded
by the horizon, not corrected. Only knowledge persists; no work resumes
(CLAUDE.md "Restarts").

## 6. Slices

**Slice 1 (yellow, one seat; no behaviour change).** A response-path header
logger, new, not `logRejectedRequest` (which returns before logging for 2xx and
carries no model, `rejected_request.go:25`). It runs at each provider's HTTP
response point, 2xx and 4xx alike, with provider, model and status. No
single funnel is known; the builder names the call sites from the code. Allow
list of names only: `Retry-After`, `X-RateLimit-Limit`, `X-RateLimit-Reset`,
`X-RateLimit-Remaining` (and its `-Requests`/`-Tokens` forms),
`x-synthetic-quotas`; values truncated and passed through `LogText`; never a
key, account id, address or any other header. Volume is bounded by design: one
line per provider and model when the tuple of header names and their Limit and
Reset values changes (not Remaining, which changes every call); Remaining is
added only on a 429 line. State is a map the size of the model list. No
behaviour change because it reads headers after the call's outcome is decided,
never the body, returns nothing, and cannot fail a call (a panic is recovered
and dropped). Proof: after one UTC day, per provider lines; Muse's 200 against
nemotron's and flint's 429 (equal Limit and Reset is one bucket); iceman's 429
headers and its first success after 00:00Z.

**Slice 2 (red, two seats; after slice 1's day).** Section 1 to 5. Failure
list first, each failing on main: a second model refused with a bucket code
joins and both are answered `Held` with the reset and no further dial; a model
never refused (Muse) is dialed during the hold; a refusal with no code is
model scope; one OpenCode model's 429 does not hold another and a 402 on one
of two keys does not hold the healthy key's models; a Devin 403 is held on the
hard ladder and learns nothing; a Synthetic concurrency 429 is never held as a
limit; a `Held` answer with a stated reset writes no DOWN line and marks the
guest ledger, an estimated one counts; a `NoShed` call under an estimate
probes and under a stated reset does not; a reset a year away, year 9999,
a past one and a future written-at are dropped on load; a restart keeps a
live hold; an all-members-held role behaves as before. Ring-Expedite: owner
mailed for probes into a known limit.

**Slice 3 (later).** 404/410 as a retired class.

## 7. Proof, claims and rollback

Baseline for slice 2 is normalised: trips and mails per 1,000 inference
requests and per gateway restart, recomputed from the saved 2026-12-09 pull
(134 trips, 10 restarts) by the script that will read the next day, not
compared as a raw count. Claims to enter before each slice (not written yet):
- **C-s1** (probability 0.7): the slice-1 day shows `X-RateLimit-Reset` on
  OpenRouter free-model 429s; Muse reports a different Limit or Reset from
  nemotron's. Test: the header lines. Settle by the second UTC day after the
  deploy.
- **C-s2a** (0.85): trips whose only cause was a key park are 0. Test: trip
  lines within 75 s of another model's OpenCode 429, none. Settle by two UTC
  days after the deploy.
- **C-s2b** (0.6): trips per 1,000 requests fall at least 40% against the
  baseline. Test: the journal script. Settle by two UTC days after the deploy.
  Today's range of 59 to 100 removed of 134 rests on iceman's unknown wall.

Rollback: slice 1, revert. Slice 2, revert: the old breaker holds and
`hourPacer` return with their numbers; the state file is then ignored and may
be deleted, losing only knowledge.

## 8. Open questions

1. R18 asks that the Devin pacer become the pacer for every model. This
   deletes it and extends the breaker's holds. Owner: confirm.
2. OpenCode's 429, per model or per key; Muse's scope; iceman's reset: slice 1.
3. Where in each provider the header logger hooks: named at build.
4. The deploy unit that sets `GATEWAY_LIMIT_STATE_PATH` is not yet located.
5. A second gateway host would need shared state (K6).
6. Not read: Devin's history 11-10 to 12-08.
