# The paper changed models silently for 21 hours (2026-12-08)

Standing: governing | kind: happened | settled-by: an alert that reaches the owner within 20 minutes of a pool's lead model refusing every call, a second when a provider breaker trips, and a third when paid spend crosses its hourly line, each proved on the drill account's pool

## Problem

At 05:26 UTC on 2026-12-08 the lead model of the paper's default pool
(devin/swe-2-flash) began refusing every call with a 403. It has not
succeeded since (last success 05:26:45). The gateway's circuit breaker for it
tripped again and again, and traffic fell, silently, down the pool's
fallbacks: first the free members, which were themselves refusing in part,
then the paid tail (Bedrock Haiku, with River and Synthetic beside it) and,
since about 00:00 UTC on 2026-12-09, mostly a free opencode-go model. The
paper kept publishing, so nothing looked wrong. Nobody was told for about
21 hours: no alert fired on a refusal, a breaker trip or spend.

This is the same class as
[the paper published nothing for twenty hours](the-paper-published-nothing-for-twenty-hours-on-a-site-2026-12-07.md):
a probe that watches activity (the paper is calling models) cannot see a
change in what is doing the work.

## Evidence

Read on the staging gateway's journal, counts only, by two read-only
investigations (2026-12-08 about 23:50 UTC and 2026-12-09 02:17 UTC).

- 05:26:27 UTC: "devin: quota exhausted: status 403 permission_denied
  (session or plan refused)". Breaker for devin/swe-2-flash tripped (trip 1,
  5 minutes) and re-tripped with doubling cooldowns (trip 6 about 15:46, trip
  9 about 18:47). 244 "quota exhausted" refusals from 05:00 to the first
  reading. In the 3 hours to 02:17 UTC on 12-09: 0 successes, 6 raw 403
  lines, 38 circuit-open, 12 quota-exhausted lines.
- It is not pacing: the pacing budget was 36M, nothing shed, no trips from
  pacing, and the trip was logged as "not learned" (the count was 8.2M of
  40M).
- Code: `internal/provider/devin.go:370-373` maps `permission_denied` and
  `unauthenticated` to a quota-exhausted error with no reset time (the
  "resets at ... (estimated)" in the line is the breaker's guess).
  `internal/modelcatalog/catalog.go:499-512`: after the lead, the
  fallback-only members (iceman, beam, flint, nemotron, gpt-6-luna), then the
  paid-tail spread group (Haiku weight 8, Synthetic 1, River 1, set by the
  owner on 2026-11-10 to "spread the load during Devin's downtime"). That
  was working as designed.
- Free tier also refusing: circuit-open counts of 68 (beam-free), 152
  (gpt-6-luna) and 10 (iceman) by the first reading.
- Paid calls: first Bedrock call 07:05:54 UTC; from 10:00 UTC Haiku ran 450
  to 850 calls an hour. Platform-wide for 12-08: Haiku 7,498 calls, 333.3M
  input tokens (245.1M cached), 6.6M output, **$21.44** by
  `internal/gateway/pricing.go:123`; the gateway's own hourly line read
  Bedrock $21.14 of $40 and River $3.18 of $10 at 23:00 UTC (about $1.25 and
  $0.27 an hour at 22:00 to 23:00). Earlier Bedrock days: 12-03 $0.53, 12-04
  $1.83, 12-06 $0.04.
- Calls in 23:17 to 02:17 UTC: opencode-go iceman 2,042, Bedrock Haiku 320
  (317 before 00:00), Synthetic DeepSeek 144, River DeepSeek 67 (all before
  00:00), OpenRouter nemotron 1.
- The daily caps (`internal/gateway/paid_budget.go`: Bedrock $40, River $10,
  per UTC day, platform-wide) were never reached; no "paid budget spent"
  line was ever logged. The budget map holds only Bedrock and River
  (`paid_budget.go:154`), so Synthetic has no cap.
- Alerts that existed: none on a refusal, a breaker or spend. The gateway
  logs an hourly "spend today" line that nothing reads;
  `scripts/status-paper-usage` prints a Bedrock projection over $20 a day
  only when someone runs it; the paper-liveness probe (`nix/node-b.nix`)
  measures model calls, and the paper made them throughout.

## What is not known (UNVERIFIED)

- Why the provider refuses: a lapsed plan, a revoked session, or a plan that
  no longer includes the model. The error text cannot tell them apart.
  Under investigation.
- Whether Synthetic's $21.35 for 12-08 is real. It equals Bedrock's figure
  almost to the dollar and may be a reporting error; it is the gateway's
  per-token estimate (`pricing.go:117`), not a bill, and whether Synthetic is
  prepaid or billed per use is not known. The 12-09 estimate to 02:03 UTC was
  $0.13 on 51 calls.
- Whether the free model now carrying most of the paper's calls is permitted
  by its vendor for this use. Under investigation.
- Why the free providers refused in part.
- Whether the chain walk, when a paid cap is spent, falls through the paid
  tail as read (the code was not traced). Bedrock days 12-02, 12-05 and
  12-07 have no lines; they may be journal gaps.
- The paper's output quality on the fallback models: not measured here.

## Belief

- The fall to the tail is the designed behaviour and the money was within
  the owner's caps; the defect is that nothing said it happened. A pool's
  lead model refusing for hours, a breaker re-tripping nine times, and paid
  spend of about $25 in a day are each facts an operator wants within the
  hour.
- A detector of the paper's model calls cannot find this; the one signal
  that does is the gateway's own refusals and spend, read as events.
- The fix is alerts through the host alert sweep and no change to routing,
  caps or schedules: an alert must never refuse, slow or reroute a call.

## Rules taken from it

- A pool whose lead model has refused every call for 15 minutes while the
  pool is being called raises an alert naming the pool, model, provider and
  since when.
- A provider breaker trip raises one alert per provider and model per trip
  sequence.
- Paid spend per hour over a line, per paid provider, and any spend at all on
  a provider with no cap, raise an alert.

## Remaining error

- The cause of the refusal is unknown, so it may recur or may not clear.
- The cost of the 21 hours is known only by the gateway's estimates.
- Nothing yet proves the replacement alerts on a deployed host.

## Deployed proof failed 2026-12-09

The first deployed proof of the alerts failed on two counts.

- Flood: 8 mails reached the owner in the 35 minutes after the deploy. A breaker
  trip opened its own incident (`supply:trip:<provider>/<model>`) and mailed; the
  next `SUPPLY-MODEL-UP` closed it with a "recovered" mail; the next trip was a new
  incident. A healthy free model that rate-limits and recovers every few minutes
  mailed without end (subq-savant tripped 18 times that day, 16 recoveries between,
  the longest 50.5 minutes).
- Redaction: `opencode-go/iceman-contributor-free` (35 characters) was replaced by
  "[redacted]" in subject and body by the last rule of `redact` (a run of 32 or more
  id characters), so the alert could not name its model.

Fix (docs/changes/2026-12-09-supply-alerts-one-incident-per-model.md): one incident
per model, opened only by the model-down line; a trip is counted inside it and never
mails; the incident closes only after a success held for 55 minutes (the longest flap
seen, 50.5 minutes, rounded up to whole 5-minute sweeps); the model id is kept whole
through `redact`; a trip of a model the catalogue does not hold is one "retired model
still being called, by an old run" mail; the old trip state files are dropped in
silence. A replay of the day's real lines through the sweep gives 2 mails, not 8.
Remaining error: which computer calls a retired model (not on the gateway line); a
catalogued model that a policy retired (beam-free, 410) still reads as a model down;
nothing yet re-proves this on the host.

Review round 1 of that fix found three more defects, fixed in the next commit: only the
last trip, DOWN or UP line of a model in a read counted (a trip then an UP in one read
neither cleared nor restarted the hold, which is the real order of 2026-12-09's subq
lines); a gap between sweeps longer than the 10-minute window let a hold run out over a
trip and a DOWN nobody read (the gateway lines are now read from the last complete
sweep, and an unknown gap is "not held"); and an old state's stored "[redacted]" title
was mailed on a reminder or recovery (the title is rebuilt from the name). Open question
for the owner, unchanged: every incident kind reminds every 24 hours.

Review round 2 found, in the same code, that the close was still not tied to proven
coverage: the post-gap read was unfiltered and unbounded, the journal's retention was
not checked against the stamp, temp-directory write failures did not stop the stamp,
and the evidence the deployed version stored (`model=[redacted]`) was still mailed.
The sweep now closes only on proven coverage (a valid stamp, a journal that reaches
back to it, and a filtered read that succeeded); otherwise the gap is unknown and
nothing is closed. Residuals are listed in the change entry.

