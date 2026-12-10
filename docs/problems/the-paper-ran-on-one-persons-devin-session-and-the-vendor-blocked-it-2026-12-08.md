# The paper ran on one person's Devin session, and the vendor blocked the account

Date: 2026-12-10 (the block is of 2026-12-08). Status: cause stated by the
owner, not confirmed by the vendor; the fix is in lane `devin-lane-out`, not
landed when this was written.

## What happened

From 2026-11-09 the default model pool, which the paper and every ordinary
computer use, was led by `devin/swe-2-flash`. The gateway reached it with
`internal/provider/devin.go`, an unofficial client of the vendor's private
API, signed in with one person's Devin CLI session. The model was free
during a promotional month that ended on 2026-12-04.

The vendor has refused the session since 2026-12-08 05:26Z. The owner's
account now answers "Permission denied: permission denied. Please contact
support if you believe this is in error." The owner, 2026-12-10: "we used
swe-2-flash free unlimited month for autopaper and then they blocked the
account".

## Evidence

- `internal/modelcatalog/catalog.go` at aa6f5cb8f: the default pool's first
  member is `{Provider: "devin", Model: "swe-2-flash", Weight: 1}`, and its
  comment says Devin "authenticates with one person's Devin CLI session, an
  unofficial client of a private API".
- [system-map.md](../system-map.md), numbers of 2026-11-22: in three hours
  `devin/swe-2-flash` carried 1,130 of 1,173 research calls and 1,072 of
  1,177 Texture calls. That is about 730 calls an hour from a running
  service.
- [current-architecture.md](../current-architecture.md), overnight report of
  2026-11-16: the Devin model carried 81 to 100 percent of the paper's calls.
- The staging gateway's journal, read 2026-12-10 at about 05:20Z: at each start it
  still logs `provider: resolved devin (seed_model=swe-2-flash)`, so the
  session credential is still in the host's environment. In the 24 hours
  before the read it logged 53 inference requests to Devin that failed and
  18 `SUPPLY-BREAKER-TRIP provider=devin` lines. The gateway holds a refused
  member and then tries it again, so the paper was still knocking on the
  blocked account two days after the block.

What the refusal did to the paper at the time is in
[the paper changed models silently for 21 hours](the-paper-changed-models-silently-for-21-hours-2026-12-08.md).

## Belief

The account was blocked for this use: a personal session driven by an
automated service at volume, through a client the vendor did not publish.
The vendor has not said so. This is the second time a vendor has disabled a
personal login that this project drove from its own software; the first was
[the Google product login on 2026-11-17](antigravity-login-suspended-2026-11-17.md).

## What changes

Devin is removed as a model provider: out of the default pool, out of the
catalogue, never registered by the gateway whatever is in its environment,
and the client deleted. The members that followed Devin in the default pool
keep their order. A stored selection that names a Devin model reads as a
retired model and is remapped to the default pool.

Engineering work may still use Devin as a product, by its own clients, signed
in by a person. That is a different use and is not affected.

## Remaining error

- The session credential is still in the staging host's provider
  credentials (`DEVIN_API_KEY`, `DEVIN_BASE_URL`, named in
  `nix/deploy-provider-creds.sh`). After this change it reaches nothing.
  Removing it is the owner's act.
- The gateway's pacing code for Devin's hourly quota
  (`internal/gateway/circuit_breaker.go`) is left in place and unreachable.
- The price rows for the two Devin models stay in `internal/llmcost/pricing.go`
  so that past calls still price at zero.
- The rule this breaks is not written down anywhere as a rule: a personal
  login is never the back end of a service. The review panel's instructions
  say it for Google only.
