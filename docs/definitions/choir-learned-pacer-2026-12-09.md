---
definition_version: 7
readiness: drafted
authority: 'the owner, 2026-12-09, rulings R18 and R19: the Devin pacer becomes the pacer for every model, not a Devin special case; limit-aware at two scopes from the start (the model, and a provider bucket, class or key park), the scope read from the refusal (status, body, headers), a call routed around when any scope it falls under is at its limit, no hand-set numbers. R12: "A limit we learned is not a limit we invented" (CLAUDE.md "No limits on our own model calls": backing off after a provider''s real refusal stays).'
review:
  reviewer: 'none (slice 1: one seat before code; slice 2: two seats on its own design)'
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
  deliver: The gateway logs what each provider says of its limits, so the scope and reset of each limit are read, not guessed; a later slice uses them.
  artifact: 'slice 1: a header logger that settles the unknowns by evidence. Slice 2 (the pacer) is designed afresh after a day of that evidence.'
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
  mutation_class: slice 1 yellow; slice 2 red (gateway breakers, provider calls, quota answers), designed later
  must_preserve: 'the breaker for faults; the typed QuotaExhaustedError answer and the guest ledger; no switch; no cap, bucket, spacing or quota on our own calls.'
now:
  status: working
  slice: 'design for review (S0)'
  belief: 'revision 3: two reviews blocked the whole-design scope; slice 1 is specified for review, slice 2 is a list of requirements only'
  next_action: 'one seat reviews the slice-1 spec (yellow); slice 1 is built and deployed; slice 2 is written once a day of evidence is read, then gets two seats'
---

# The learned backoff: slice 1 now, slice 2 after evidence (2026-12-09)

Standing: undecided | kind: wanted | settled-by: nothing

**The rule slice 2 must keep.** The gateway holds a scope only after that
scope's own provider refusal, until the provider's stated reset (else an
estimate of the breaker), then lets one probe through; it never refuses a
call on a count, share, window or margin we chose. That is a learned
backoff, not a limit on our own calls (CLAUDE.md "No limits on our own model
calls"). Two review rounds blocked a whole design because the unknowns that
decide it (a vendor's headers, Muse's scope, OpenCode's 429 scope, iceman's
reset) are not in any log. So this file specifies only the step that makes
them visible. Candidate station; adding it to
[the campaign](choir-campaign-2026-11-27.md) is the lead's act. Evidence:
[the record](../problems/gateway-does-not-learn-provider-limits-2026-12-09.md).
Code at c28cbad4c.

## Slice 1: log the rate-limit headers (yellow, one seat, no behaviour change)

**What.** One line per provider, catalogued model, exact status and distinct
header values, from every model-call response in `internal/provider`, through a
new `logRateLimitHeaders(provider, model string, status int, h map[string][]string)`
beside `logRejectedRequest` (`rejected_request.go`). Line shape, one
`key=value` token per field, only the fields present:
`provider: ratelimit provider=<p> model=<catalogue id> status=<n> retry_after=<s> limit=<n> remaining=<n> reset=<token>`.
`status` is the HTTP status; an end-stream frame (a refusal that rides a 200)
is logged as `status=200 frame=end` so there is one representation. A reset
that is an HTTP date or RFC 3339 time is logged as its RFC 3339 form (no
spaces), so a script can split on spaces.

**Call sites** (model-call responses only; the auth refresh at
`provider.go:3560` has no model and is absent; `devin.go:406` is the
`GetUserJwt` RPC with no model and is dropped). The hook reads the headers and
nothing else; it does not decide anything:
1. `openrouter.go:119`, after `Do` returns.
2. `river.go:113`.
3. `provider.go:1008` (Synthetic), beside `syntheticQuotaSummary` (`:1102-1128`).
4. `provider.go:1515` (OpenCode and its siblings), on every attempt `r`
   including a parked one (the park is at `:1519`; the hook is before it and
   cannot alter it). The key name is not logged.
5. `provider.go:1282` (ChatGPT `doStreamRequest`), on the returned response;
   every ChatGPT response, the 401 retry included, passes it.
6. `provider.go:537` (Bedrock; the catalogue lists bedrock models).
   Fireworks (`:819`, `:852`) is dropped: the catalogue has no fireworks entry,
   so no line could pass the filter.
7. `devin.go:1180` (chat stream), after `Do`, and the Connect end-stream frame
   at `devin.go:1262`, beside `devinTrailerError`, from the frame's `metadata`.
   The model in scope there is `modelUID`, which carries an effort suffix
   (`swe-2-flash-medium`, `devinModelUID` `:770-797`) the catalogue lacks; the
   hook resolves the longest catalogue id of provider `devin` that prefixes
   `modelUID` and logs that entry's id.

**Model.** The hook looks the model up in a catalogue-id set built once at
first use (`modelcatalog.Lookup` rebuilds the model slice per call, so it is
not called per response) and logs the matched entry's `ID`, never the caller's
string, so padding or a guest-chosen name cannot reach the journal or the map.
Not found: no line, no map key.

**Values.** Header names are matched exactly and case-insensitively against
this allow-list, for headers and for Devin's trailer metadata alike (whose map
keys are raw, not canonicalised): `Retry-After`, `X-RateLimit-Limit`,
`X-RateLimit-Remaining`, `X-RateLimit-Reset`, and the `X-RateLimit-Limit-Requests`,
`-Limit-Tokens`, `-Remaining-Requests`, `-Remaining-Tokens`, `-Reset-Requests`,
`-Reset-Tokens` forms. Only the first value of a multi-valued header is read.
Each value must parse as a non-negative integer or decimal of at most 12
characters, a Go duration, an RFC 3339 time or an HTTP date; anything else is
dropped, never logged raw. `x-synthetic-quotas` is read as
`syntheticQuotaSummary` reads it (`provider.go:1102-1128`) and logged only as
numbers: `percentRemaining`, `subscription.requests` and `.limit`, and
`nextRegenAt` only if it parses as RFC 3339 (the raw string is never logged,
unlike the existing summary line). No other header or metadata key is read, so
no key, account id or address can reach the line.

**Change key and volume.** The dedupe map is keyed by provider, catalogue
model and exact status, and holds the last tuple of allow-listed names with
their Limit and Reset values (Remaining is excluded: it changes every call; a
429 line also carries it). A line is written when the key is new or its tuple
changes, at most one line per key per minute. Two exceptions, each also at
most one per key per minute: a status the model has not just had (the first
2xx after a 4xx or 5xx, which shows a wall clearing, and any status change)
writes at once. Worst case, said honestly: catalogued models times the
distinct statuses a model sees times 1,440 lines a day, if a vendor varies
Limit or Reset on every call or a model alternates 200 and 429 every call
(then about one line per minute per status). That is a log bound, not a limit
on calls; the calls are never delayed or refused. A skipped line may be a
different tuple (a countdown Reset); the line's own time carries the rest.

**The invariant.** The hook cannot change an outcome: it runs after `Do`
returned (and, at the trailer, after the frame was parsed), reads only header
or metadata maps, returns nothing, and recovers and drops its own panic, so no
error, retry, breaker count, key park or response differs with it removed. It
adds one set lookup, one map access and, on change, one log line; no network,
no file, no setting.

**Tests first** (each asserts the missing behaviour, with the hook stubbed to
log nothing; they fail on the absent line, not on compilation):
- one `httptest` test per named site (OpenRouter, River, Synthetic, OpenCode,
  ChatGPT, Devin stream and end-stream, Bedrock), each serving
  `X-RateLimit-Reset: 30` and `X-RateLimit-Limit: 100` and asserting the line
  with model, status, reset and limit;
- `X-RateLimit-Reset: 60`, an RFC 3339 Reset and `Retry-After: 30` each map to
  their field; a value `abc`, a 300-byte value and a 13-digit number are dropped;
- 2xx(empty) -> 429(empty) -> 2xx(empty) writes all three; 402 then 429 with the
  same empty tuple writes both (exact status); 5xx -> 2xx writes; the same
  tuple twice in a minute writes once; alternating 200/429 per call writes at
  most one line per key per minute; two models with the same tuple write
  separately;
- an uncatalogued model and a padded id write nothing and add no map key, and
  the padded id never appears; a Devin `swe-2-flash-medium` logs `swe-2-flash`;
- a non-allow-listed header (`Authorization`, `Set-Cookie`) never appears;
  `X-RateLimit-Limit-Foo` is not logged; the Devin trailer with `Retry-After`
  and `retry-after` logs it, and with `authorization` and `x-account-id` logs
  neither;
- `x-synthetic-quotas` with an extra account field logs only its numbers, and
  a token-shaped `nextRegenAt` is dropped;
- an OpenCode 200 attempt after a parked 429 attempt writes both lines, and the
  429 is still parked and returns the same error; a panicking formatter does not
  fail the call.

**Claim.** `docs/calibration/claims/20261209T1700Z-ratelimit-header-day.md`
(C-s1), written with this commit; settle by two UTC days after the deploy,
the date set at landing. **Rollback:** revert the commit.

**Proof on staging.** After one UTC day: lines per provider and status; each
model's tuple (nemotron, flint, Muse), compared across models; iceman's 429
tuple and its first 2xx line after 00:00Z; whether OpenCode's 429 carries any
header at all.

## Slice 2: requirements the design must meet

Slice 2 is designed afresh, with two seats, after slice 1's day is read. Its
design must satisfy every blocking finding of both review rounds, each a
requirement here (receipts: `pacer-r1-seat1`, `-seat2`, `pacer-r2-seat1`,
`-seat2`):

- **Rule.** No count, share, window fit or margin of ours (r1 seat 1 B1-B3, B5).
- **R18.** Honour "the Devin pacer becomes the pacer for every model" in
  wording and substance, or get the owner's reading: deleting `hourPacer`
  needs the owner's say (r2 seat 2).
- **Stated reset beyond the cap.** The breaker bounds any reset to
  `quotaCooldownMax` (1 h, `circuit_breaker.go:480-483`, `:138-139`), so a
  day-long wall is probed hourly; a stated window reset is honoured to
  `quotaRetryAtHorizon` (`quota.go:98`), a funds 402 and an estimate keep the
  cap, and the load of persisted holds applies the same cap
  (`health/circuit_breaker.go:263-284`) (r2 seat 1 B-A; seat 2).
- **OpenCode 429.** Today untyped, no reset carried (`provider.go:1487-1557`),
  and `park` parks on every 429 (`opencode_keys.go:187-209`; only 401 checks
  `otherKeyHealthyLocked`, `:201-206`). It needs typing and a conditional park.
- **Scope.** `QuotaExhaustedError` has no scope or code field
  (`quota.go:27-47`, `newQuotaError` `:174-177`); every adapter must set it.
  Classification must not call a bare proxy 429, a 402 with no code, or one
  provider-wide wall (ChatGPT `usage_limit`, Devin `resource_exhausted`) the
  wrong scope, and must check the header signature before trusting a
  bucket code.
- **Faults must not teach.** Devin `unauthenticated` is typed quota with
  `permission_denied` (`devin.go:370-374`); a 403 is held by nothing
  (`providerFailureCounts`, `circuit_breaker.go:649-688`; `isHardUpstreamStatus`
  is 401 only, `upstream_hold.go:91-97`), and its sentinel must not be counted
  by the ordinary breaker or `logOrdinaryNarrowing`. 404/410 is held by
  nothing either (slice 3). Synthetic's concurrency 429 stays a short fault.
- **All-keys-parked.** Needs a typed answer handled at `providerFailureCounts`,
  `observeModelOutcome`, `logOrdinaryNarrowing`, `supplyRefusal`
  (`supply_watch.go:176`) and `handlers.go:546-550`, not a 502 and not a model
  hold (`provider.go:1531-1533`).
- **Bucket lifecycle.** Escalation with no reset, join and leave (a model that
  succeeds leaves), the latest of overlapping resets with its own
  `RetryAtEstimated` (`quotaRefusal`, `:410-425`), the success path
  (`:463-467`), one trip line and one mail per bucket not per member
  (`:516,545,589`), and an admin reset beside `BreakerRegistry.Reset`
  (`:790-810`).
- **Persistence.** One store with one writer (one `CircuitBreakingProvider`
  per provider today); a compiled default path with an env override and no
  unset state, wired in `nix/choir-home.nix` beside `GATEWAY_IDENTITY_STORE_PATH`
  (`:2114`, `:2228`), `docs/reference/HOME-STATE-LAYOUT.md` row 6 and the
  off-host backup; state carrying trips, estimates and membership; a load cap
  and a stale-after-top-up rule; a write failure that alerts.
- **NoShed.** `circuit_breaker.go:385` callers need a probe cadence derived
  from the breaker's ladder, or removed; not `quotaProbeWait` (`:121`, a
  RetryAt answer).
- **Supply watch.** What `Held` answers count, what mails remain (the first
  refusal still writes `SUPPLY-BREAKER-TRIP`), and a Devin 403 request-shaped
  hold across computers (`upstream_hold.go:85-89`). Note `Shed` does not make
  the chain cycle (`toolloop.go:1222-1225`; it only skips the ledger mark).
- **Honest numbers.** The estimates 5 min/1 h, 15 min/6 h and 8 d are backoff
  after a refusal, named as such, not "no number".
- **Proof.** Baseline per 1,000 requests and per restart from the saved pull;
  C-s2 claims need a nonzero OpenCode-429 denominator; collateral trips from
  key parks 0.
