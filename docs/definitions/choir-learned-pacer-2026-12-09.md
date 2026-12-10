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
  mutation_class: slice 1 red (a hook on the provider call paths and the Devin stream frame; it changes no outcome); slice 2 red (gateway breakers, provider calls, quota answers), designed later
  must_preserve: 'the breaker for faults; the typed QuotaExhaustedError answer and the guest ledger; no switch; no cap, bucket, spacing or quota on our own calls.'
now:
  status: working
  slice: 'slice 1 built in lane k7-pacer-station, in review; slice 2 not designed'
  belief: 'slice 1 is built (internal/provider/ratelimit_log.go) to this spec and the review notes; slice 2 is a list of requirements only'
  next_action: 'two code seats review slice 1; it lands and deploys; slice 2 is written once a day of evidence is read, then gets two seats'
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

## Slice 1: log the rate-limit headers (red: provider paths and a stream frame; no behaviour change)

**What.** One line per provider, catalogued model, exact status and distinct
header values, from every model-call response in `internal/provider`, through
two new functions beside `logRejectedRequest` (`rejected_request.go`):
`logRateLimitHeaders(provider, model string, status int, h http.Header)` and
`logRateLimitFrame(provider, model string, status int, md map[string][]string)` (an
end-stream frame, which rides a 200). Line shape, one `key=value` token per
field, only the fields present: `provider: ratelimit provider=<p> model=<id>
status=<n> [frame=end] <name>=<value>...`, where each `<name>` is the
allow-listed header name, lowercased with `-` as `_` (`retry_after`,
`x_ratelimit_limit_requests`, `x_ratelimit_reset_tokens`, ...), so request and
token scopes are never merged. Every date-valued header (`Retry-After` or any
reset as an HTTP date or RFC 3339) is logged as RFC 3339 with no spaces; a
`frame=end` line has its own dedupe key, so a plain 200 after an end-stream
refusal still writes.

**Call sites** (model-call responses only; the auth refresh at `provider.go:3560`
has no model and is absent; `devin.go:406` is `devinUnary`, used only for the
`GetUserJwt` call, and is dropped). The hook reads the headers and nothing else;
it does not decide anything:
1. `openrouter.go:119`, after `Do` returns.
2. `river.go:113`.
3. `provider.go:1013` (Synthetic), after the `err != nil` check (a transport
   error has no response) and before the existing `syntheticQuotaSummary`
   call (the helper is at `:1102-1128`).
4. `provider.go` OpenCode and its siblings: after the error check that follows
   `Do` (`:1516-1518`) and before `p.keys.park` (`:1519`), on every attempt `r`
   including a parked one (the hook cannot alter the park). The key name is not logged.
5. `provider.go:1282` (ChatGPT `doStreamRequest`), on the returned response;
   every ChatGPT response, the 401 retry included, passes it.
6. `provider.go:537` (Bedrock; the catalogue lists bedrock models).
   Fireworks (`:819`, `:852`) is dropped: the catalogue has no fireworks entry
   (and the provider is not initialised in production).
7. `devin.go:1180` (chat stream), after `Do`, and the Connect end-stream frame
   at `devin.go:1262`, placed BEFORE `devinTrailerError` (which returns a
   refusal at once), from the frame's `metadata`
   parsed by the hook itself, so a clean frame with no error is read too
   (`devinTrailerError` returns early when `Error` is nil, `:1463-1476`).
   The model in scope is `modelUID`, which carries an effort suffix
   (`swe-2-flash-medium`, `devinModelUID` `:770-797`) the catalogue lacks; the
   hook maps it to the longest catalogue id of provider `devin` that is a
   prefix followed by `-` (or equal), and logs that entry's id; `swe-2x` maps
   to nothing.

**Model.** The hook looks the model up in a set of (provider, catalogue id)
pairs, not ids alone, built once, under
`sync.Once`, on first use (`modelcatalog.Lookup` rebuilds the model slice per
call, so it is not called per response) and logs the matched entry's `ID`,
never the caller's string, so padding or a guest-chosen name cannot reach the
journal or the map. Not found: no line, no map key.

**Values.** (Built: a value of over 64 bytes is not looked at; a plain number
is checked with a digit-and-dot pattern of at most 16 characters, never
`strconv.ParseFloat`, which accepts `Inf`, `NaN` and hex floats.) Header names are matched exactly and case-insensitively against
this allow-list, for headers and for Devin's trailer metadata alike (whose map
keys are raw, not canonicalised): `Retry-After`, `X-RateLimit-Limit`,
`X-RateLimit-Remaining`, `X-RateLimit-Reset`, and the `X-RateLimit-Limit-Requests`,
`-Limit-Tokens`, `-Remaining-Requests`, `-Remaining-Tokens`, `-Reset-Requests`,
`-Reset-Tokens` forms. Only the first value of a multi-valued header is read;
when trailer metadata has two spellings of one name, the lexicographically
first key wins (deterministic). Each value must parse as a non-negative
integer or decimal of at most 16 characters, a Go duration, an RFC 3339 time or
an HTTP date; anything else is dropped, never logged raw. The 16 digits admit
a millisecond Unix time (13 digits), which is how OpenRouter's reset is
believed to be given; that form is unverified and the first journal read
checks it. `x-synthetic-quotas` is read as `syntheticQuotaSummary` reads it
and logged only as numbers: `percentRemaining`, `subscription.requests` and
`.limit`, and `nextRegenAt` only if it parses as RFC 3339. In the same change
`syntheticQuotaSummary`'s existing `weekly_next_regen=%s` (`:1123`) is
normalised the same way (log text only): a valid RFC 3339 value is kept byte
for byte, anything else is dropped. No other header or metadata key is
read, so no key, account id or address can reach the line. The allow-list does
not cover `anthropic-ratelimit-*` (OpenCode's Messages wire, Bedrock); a vendor
that sends only those reads as "no allow-listed header", which the claim says.

**Change key and volume.** (Built: the state also names the last status per
(provider, model, frame), which the transition rule needs, and the transition
timer is per that scope, not per status key.) The dedupe map is keyed by provider, catalogue
model, exact status and frame marker, and holds the last tuple of allow-listed
names with their Limit and Reset values (Remaining is excluded: it changes
every call; a 429 line also carries it). It is guarded by one mutex taken
with `defer` around the whole read-and-update (a plain map write races and
`recover` cannot catch that). Two floors per key, separate timers: a steady
line (a new key or a changed tuple) at most one per minute; a transition line
(the first 2xx after a 4xx or 5xx, which shows a wall clearing, and any status
change) at most one per minute of its own. The most a key writes is two lines
a minute. Worst case, said honestly: catalogued models times the statuses a
model sees times 2 times 1,440 lines a day, plus one line per key at every
gateway restart (the map is memory only; 10 restarts today). That is a log
bound, not a limit on calls; calls are never delayed or refused. A skipped
line may be a different tuple (a countdown Reset); the journal's own line time
carries the rest.

**The invariant.** The hook cannot change an outcome: it runs after `Do`
returned (and, at the trailer, after the frame was read), reads only header or
metadata maps, returns nothing, and recovers and drops its own panic with the
mutex released, so no error, retry, breaker count, key park or response differs
with it removed. It adds one set lookup, one map access and, on change, one
log line; no network, no file, no setting.

**Tests first** (each asserts the missing behaviour with the hook stubbed to
log nothing, so it fails on the absent line, not on compilation; the test clock
is injected):
- one `httptest` test per named site (OpenRouter, River, Synthetic, OpenCode,
  ChatGPT, Devin stream and end-stream including a clean frame with metadata
  and no error, Bedrock), each serving `X-RateLimit-Reset: 30` and
  `X-RateLimit-Limit: 100` and asserting the line with model, status, reset and
  limit;
- `X-RateLimit-Reset: 60`, a 13-digit millisecond Reset, an RFC 3339 Reset, an
  HTTP-date Reset, `Retry-After: 30`, an HTTP-date `Retry-After` and a Go
  duration each map to their field (dates as RFC 3339, no spaces); a value
  `abc`, a 300-byte value and a 17-digit number are dropped; a 429 line carries
  `remaining`;
- both `x-ratelimit-reset-requests: 1s` and `-reset-tokens: 30s` log as two
  fields;
- 2xx(empty), then 429(empty) 10 s later, then 2xx(empty) 10 s later: the first
  writes (new key), the 429 writes (new key), the third writes (transition floor
  is its own); a fourth transition within the same minute does not; stepping
  the clock past a minute allows it; a 402 then a 429 with the same empty tuple
  writes both; 5xx then 2xx writes; the same tuple twice in a minute writes
  once; alternating 200/429 per call for ten minutes writes at most 2 lines
  per key per minute; two models with the same tuple write separately; a
  Devin end-stream refusal then a plain 200 writes the 200;
- an uncatalogued model and a padded id write nothing and add no map key, and
  the padded id never appears; Devin `swe-2-flash-medium` logs `swe-2-flash`,
  `swe-2-high` logs `swe-2` and `swe-2x` logs nothing;
- a non-allow-listed header (`Authorization`, `Set-Cookie`) never appears;
  `X-RateLimit-Limit-Foo` is not logged; the Devin trailer with `Retry-After`
  and `retry-after` (different values) logs one deterministic value, and with
  `authorization` and `x-account-id` logs neither;
- `x-synthetic-quotas` with an extra account field logs only its numbers, and a
  token-shaped `nextRegenAt` is dropped, in the new line and in the summary line;
- an OpenCode 200 attempt after a parked 429 attempt writes both lines, and the
  429 is still parked and returns the same error; a panicking formatter does not
  fail the call or leave the mutex held; many concurrent calls pass under
  `-race`.

**Claim.** `docs/calibration/claims/20261209T1700Z-ratelimit-header-day.md`
(C-s1), written with this commit; settle by two UTC days after the deploy,
the date set at landing. **Rollback:** revert the commit.

**Proof on staging.** After one UTC day: lines per provider and status; each
model's tuple (nemotron, flint, Muse), compared across models; iceman's 429
tuple and its first 2xx line after 00:00Z (the journal's line time); whether
OpenCode's 429 carries any allow-listed header at all.

## Slice 2: requirements the design must meet

**2026-12-10: there is no pacer in the tree.** Devin was removed as a model
provider that day, and the owner then ordered its pacing code removed
("Remove pacing code"). `internal/gateway/devin_pacing.go`, its branch in the
circuit breaker and the shed refusal are deleted. Slice 2 is therefore not a
generalisation of running code: it is designed from the header evidence, as
the finish above already says ("designed afresh"). The deleted learner, which
took a ceiling from its own trips, is in git at ce9b2b026. The owner's later
statement on what the pacer is for (2026-12-10): "the rule is not that we
can't have a limit, it's that we can't have an arbitrary limit ... learn
whatever the limits are and utilize them smoothly across whatever time period
that they exist for."

Slice 2 is designed afresh, with two seats, after slice 1's day is read. Its
design must satisfy every blocking finding of both review rounds, each a
requirement here (receipts: `pacer-r1-seat1`, `-seat2`, `pacer-r2-seat1`,
`-seat2`):

- **Rule.** No count, share, window fit or margin of ours (r1 seat 1 B1-B3, B5).
- **R18.** Honour "the Devin pacer becomes the pacer for every model" in
  wording and substance, or get the owner's reading: deleting `hourPacer`
  needs the owner's say (r2 seat 2). The say was given on 2026-12-10
  ("Remove pacing code"), after Devin itself was removed; the pacer for
  every model is still wanted, and is now built without that code under it.
- **Stated reset beyond the cap.** The breaker bounds any reset to
  `quotaCooldownMax` (1 h, `circuit_breaker.go:480-483`, `:138-139`), so a
  day-long wall is probed hourly; a stated window reset is honoured to
  `quotaRetryAtHorizon` (`quota.go:98`), a funds 402 and an estimate keep the
  cap, and the load of persisted holds applies the same cap
  (`health/circuit_breaker.go:263-284` is `TripUntil`; no load of persisted holds exists yet, so this is a forward requirement) (r2 seat 1 B-A; seat 2).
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
  RetryAt answer). (Removed on 2026-12-10 with the Devin pacer: the shed
  refusal and its `no_shed` and `shed` wire fields no longer exist.)
- **Supply watch.** What `Held` answers count, what mails remain (the first
  refusal still writes `SUPPLY-BREAKER-TRIP`), and whether a Devin 403 is request-shaped (not held, as
  `upstream_hold.go:85-89` argues for a bare 403) or a cross-computer hold. (A note here about `Shed`
  described a field removed on 2026-12-10.)
- **Honest numbers.** The estimates 5 min/1 h, 15 min/6 h and 8 d are backoff
  after a refusal, named as such, not "no number".
- **Proof.** Baseline per 1,000 requests and per restart from the saved pull;
  C-s2 claims need a nonzero OpenCode-429 denominator; collateral trips from
  key parks 0.
