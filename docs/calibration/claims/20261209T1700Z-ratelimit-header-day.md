---
id: 20261209T1700Z-ratelimit-header-day
recorded: 2026-12-09T17:00Z
who: k7-pacer design worker
kind: landing
p: 0.7
settle_by: 2026-12-13T00:00Z
evidence_source: the `provider: ratelimit` lines per provider, model and status in the gateway journal over the first full UTC day after the deploy that carries slice 1, read with journalctl on the host
status: open
---
In the first full UTC day after slice 1 deploys: (1) OpenRouter free-model
429 lines (nemotron, flint) carry `reset` or `retry_after`; (2) Muse's lines carry a Limit or Reset tuple different from nemotron's and
flint's, or all three share one tuple (the third outcome, no allow-listed 2xx
tuple, leaves (2) unknown); (3) iceman's 429 lines carry at least one allow-listed header,
and its first 2xx line after 00:00Z falls within 30 minutes of 00:00Z (a daily
reset). The claim is true if (1) holds and at least one of (2) and (3) holds; false
if (1) fails or neither (2) nor (3) holds. If OpenRouter sends no tuple on 2xx
lines at all, (2) is unknown (Muse's scope stays unknown, not "same bucket"):
the claim is then judged on (1) and (3) alone and the settlement says so. A logger
bug also makes it false, which is why the slice's tests name every call site.
Against: OpenRouter's page promises the headers on free-model 429s, but the
gateway has never logged one (it reads `Retry-After` for `RetryAt`), a proxy may strip them, and OpenCode may send none. The
allow-list does not cover `anthropic-ratelimit-*`: a vendor that sends only those reads as
"no allow-listed header", and the settlement says so rather than "no header".
The settle_by date is two UTC days after the deploy day: 2026-12-13T00:00Z
if the deploy lands on 2026-12-10 UTC (the date set here), 2026-12-12T00:00Z
if it lands on 2026-12-09; the settlement names the deploy time it used.
