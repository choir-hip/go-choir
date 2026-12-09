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
Code at 3271aea62.

## Slice 1: log the rate-limit headers (yellow, one seat, no behaviour change)

**What.** One line per provider, catalogued model, status class and distinct
header values, from every provider response, in `internal/provider`, through a
new `logRateLimitHeaders(provider, model string, status int, h http.Header)`
beside `logRejectedRequest` (`rejected_request.go`). Line shape:
`provider: ratelimit <provider> model=<id> class=<2xx|4xx|5xx> retry_after=<s> limit=<n> remaining=<n> reset=<time or s>`
with only the fields present.

**Call sites** (each after the status is in hand and before the body is
parsed; the hook reads `resp.Header` only):
1. `openrouter.go:119`, after `Do` returns and before the status branch at `:125`.
2. `river.go:113`, same place.
3. `provider.go:1008` (Synthetic), beside the existing `syntheticQuotaSummary` at `:1010`.
4. `provider.go:1515` (OpenCode and its siblings): on every attempt `r`,
   before `park` (`:1519`), so a parked 429 is logged too; the key name is not
   logged.
5. `provider.go:1282` (ChatGPT `doStreamRequest`), on the returned `resp`
   before it is handed to its callers, and `quota.go:244` is covered because
   that path reads the same response.
6. `provider.go:819` and `:852` (Fireworks, unary and stream) and `:537`
   (Bedrock): added so a header any of them sends is seen; each logs nothing
   when no allow-listed header is present.
7. `devin.go:406` (unary) and `:1180` (chat stream), before `devinHTTPError` or
   `consumeChatStream`; and the Connect end-stream frame, where a refusal rides
   a 200 and its `retry-after` is in the trailer metadata: at `devin.go:1262`,
   beside `devinTrailerError`, from `payload`'s `metadata`, with status class
   `end-stream`.

**Model.** The logged model is the catalogue's own id: the hook calls
`modelcatalog.Lookup(provider, id)` and drops the line when it is not found,
so a guest-chosen name never reaches the journal or the dedupe map. An id with
a `:free` suffix is just an id.

**Values.** Allow-listed exact header names, no prefix match: `Retry-After`,
`X-RateLimit-Limit`, `X-RateLimit-Remaining`, `X-RateLimit-Reset`, and the
`X-RateLimit-Limit-Requests`, `-Limit-Tokens`, `-Remaining-Requests`,
`-Remaining-Tokens`, `-Reset-Requests`, `-Reset-Tokens` forms.
Each value must parse as a non-negative integer, a decimal, a Go duration
(`1m30s`), an RFC 3339 time or an HTTP date; anything else is dropped, never
logged raw. `x-synthetic-quotas` is never logged raw: the hook logs the
numbers `quota.go:137-140` already parses (the remaining and limit figures and
the reset times) and nothing else. No other header is read, so no key,
account id or address can appear.

**Change key and volume.** The dedupe map is keyed by provider, model and
status class and holds the last tuple of header names and their Limit and Reset
values (Remaining is excluded: it changes every call). A line is written when
the tuple for that key changes, when a key is new, and always for the first 2xx
after a 4xx or 5xx of the same model (so the day shows a wall clearing); a
429 line also carries Remaining. By construction the map holds at most
catalogued models times three classes, and each key writes only on a change;
a vendor that varies Limit or Reset on every call is the one way to a line per
call, so each key writes at most one line per minute (a log-volume bound, not
a limit on calls; the lines it skips are the same tuple moving). The map is
guarded by one mutex; nothing else is shared.

**No behaviour change.** The hook runs after the call's outcome has been
decided at each site, reads only `resp.Header` (or a parsed trailer's
metadata), never the body, returns nothing, and recovers and drops its own
panic, so it cannot alter an error, a retry, a breaker count, a key park or a
response. It adds one map lookup and one log line on change; no network, no
file, no setting.

**Tests first** (each fails before the hook exists): a 429 and a later 200
with identical empty headers write a 4xx line and a 2xx line; the same tuple
twice writes once; a changed Limit writes again; an uncatalogued model writes
nothing and adds no map key; a value `abc` or a 300-byte value is dropped; a
non-allow-listed header (`Authorization`, `Set-Cookie`) never appears;
`X-RateLimit-Limit-Requests` is logged and `X-RateLimit-Limit-Foo` is not;
`x-synthetic-quotas` with an extra account field logs only its numbers; a
panicking formatter does not fail the call; a Devin end-stream frame with
`retry-after` metadata logs it; an OpenCode 429 that parks the key is still
parked and still returns the same error.

**Claim.** `docs/calibration/claims/20261209T1700Z-ratelimit-header-day.md`
(C-s1): p 0.7, settle by two UTC days after the deploy; written with this
commit. **Rollback:** revert the commit.

**Proof on staging.** After one UTC day: lines per provider and class; Muse's
2xx against nemotron's and flint's 429 (equal Limit and Reset is one bucket);
iceman's 429 headers and its first 2xx line after 00:00Z; whether OpenCode's
429 carries any header at all.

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
