# The paper's model credits ran out, and the callers do not back off

Standing: governing | kind: happened | settled-by: Node B's journal read on 2026-11-28 at 19:30Z (the gateway's `jev call` lines by hour and status); nothing fixed

## Problem

Since 2026-11-28 at 14:23Z the model provider answers the platform's judgment
calls with `402 Payment Required: Insufficient credits`. The last call that
succeeded was at 14:30Z. Every judgment the paper makes through the gateway has
failed since: front-page importance, the event layer, intake labels, the
support judge, the desk cast judge and story analysis.

The callers did not slow down. They sped up.

## Evidence

The gateway's `jev call` lines on Node B, by hour (UTC):

| Hour | Answered 200 | Refused 402 |
| --- | --- | --- |
| 10 | 217 | 0 |
| 11 | 169 | 0 |
| 12 | 260 | 0 |
| 13 | 299 | 0 |
| 14 | 121 | 346 |
| 15 | 0 | 663 |
| 16 | 0 | 752 |
| 17 | 0 | 797 |
| 18 | 0 | 916 |

Refusals by caller from 14:23Z to 19:30Z: front importance 1,460, event layer
1,009, intake labels 894, support judge 292, desk cast judge 55, story analysis
47. About 3,800 in five hours.

In one second (18:46:10Z) the front-importance caller made at least eight
calls of twelve questions each, every one refused in about 20 ms.

In code, the gateway already has the mechanism and a 402 is not in it. A
shared hold (`internal/gateway/upstream_hold.go:44-63`) refuses calls without
calling out, for a wait that doubles with each failure, when the provider
answers 401 ("hard": our key refused, which no guest request can cause,
`upstream_hold.go:90-96`), 5xx or a timeout (`jev.go:193-203`). A 429 gets
the provider's own retry time. A 402 matches none of the cases, so it is
returned and nothing is held.

## Belief

Two separate things.

1. **The credits are spent.** Adding credit is the owner's act: it spends the
   owner's money. Nothing here can or should do it.
2. **A refusal that will not change in a second is retried as if it might.**
   The contract keeps "backing off after a provider's real refusal" as a thing
   our code must do. A payment refusal is as real as a refusal gets. Each
   caller treats its failed score as work still owed and asks again on its
   next pass, and the fast failure makes the passes faster. This is the
   caller's defect and the gateway's: neither holds the fact "the provider is
   refusing payment" for longer than one call.

Also not checked: whether a refused call costs anything, and whether the
provider rate-limits or flags an account that sends thousands of refused
calls.

## What a reader of the paper sees

Not measured. Stories still arrive and are published by the parts that need no
judgment; importance, grouping into events and labels are not being made, so
the front page is ordered by stale or missing scores. To be read from the
paper before this record is closed.

## Remaining error

- No fix is built. The fix wanted is small and in the existing mechanism: a
  402 is hard in the same sense as a 401 (our account refused; no guest
  request can cause it), so it takes the same hold. Then the gateway answers
  its callers at once without calling out, and probes the provider at the
  hold's growing interval. Whether the callers then also need to stop
  counting the held answer as work to redo at once is read after that lands.
  It is not a limit on our own calls: it is the back-off after a real refusal
  that the contract keeps.
- Nothing told anyone for five hours. A refusal of payment should reach the
  owner the hour it starts.
- Seen only because a proof run's Files page failed once and the journal was
  read for that minute.

## Fixed in part (2026-11-28)

A 402 now opens the gateway's short hold
([change](../changes/2026-11-28-a-payment-refusal-holds-the-judgment-provider.md)):
one minute doubling to fifteen, so the provider sees a few probes an hour and
the paper is back within fifteen minutes of credit being added. Still open:
the credit itself (the owner's act), telling the owner the hour it starts, and
whether the callers should treat the held answer differently from a failed
score.

## After the deploy (2026-11-28)

The fix was deployed at 19:50:59Z (39efe12cc). With the provider still
refusing, the gateway made four calls in nine minutes (19:51, 19:52, 19:56,
20:00), each opening a longer hold, against about 130 in the ten minutes
before. The owner added credit at about 20:02Z; the probe at 20:08Z was
answered and 178 calls succeeded in the rest of that hour. Judgment was down
from 14:30Z to 20:08Z, five hours and thirty-eight minutes.

Still open: nothing tells the owner when it starts; what the paper showed a
reader in those hours was not read; and the front-importance caller sends many
twelve-question calls in the same second, which the one-context rule for Jev
calls reads as a defect of its own (not examined here).

## This is the second time

The same account ran out of credit on 2026-10-22 and nobody knew for
thirteen hours
([record](front-importance-silent-provider-outage-2026-10-23.md)). That
record listed four options and chose none: alert when a scorer run scores
nothing, log the provider's status, show the state on the paper, and watch the
provider's balance from the host. Only the second was done since, which is why
today's journal says "402, insufficient credits" in words. Today it was five
hours and thirty-eight minutes, found by accident.

What is the same both times: every caller treats a failed judgment as best
effort, keeps yesterday's answer and logs a line; and the host has no way to
tell a person anything. There is no alert path on Node B at all: no unit has
an `OnFailure`, nothing sends mail or a push, and the two units found failed
on Node A today (Mike's health check, the prune window) had told nobody
either.

So the missing thing is not a check, it is a channel. Which channel reaches
the owner is the owner's to say (a push to the phone app, mail from the
platform's own mail desk, or a status line the owner reads). Until then the
conservative step that needs no channel is the fourth option as a reading: the
provider's remaining credit read from the host and written where the next
session's first look will see it (`docs/system-map.md` names what a session
reads first). Not built.

Also seen while reading the journal, then read in code: front importance made
209 calls in an hour, each of twelve questions about one story, up to 38 in a
second. That is not a new defect. One story per call is a recorded choice
(`internal/frontimportance/scorer.go`, `maxStoriesPerCall = 1`) that waits on
a named measurement of accuracy when stories share a call
(`docs/design/jev-batched-questions-2026-11-10.md`, section 7); the calls are
one after another, never at once; and the hour read was the catch-up after
the outage. An ordinary run scores about three stories (20:59Z: 100 stories,
97 kept, 3 scored). The measurement is still owed.

Update 2026-12-01 (lane `host-alerts`; written, not deployed, not proved): the
owner chose mail ("Emailing me for notifications is something we can do
now"). An alert path now exists in the tree: maild's host-internal route
`/internal/maild/host-alert` and a five-minute sweeper
(`scripts/node-b-host-alerts`) that mails when a host unit ends failed (the
off-host backup units, among others) or the gateway journal shows
"refused payment". It reads the gateway's existing log line and changes no
gateway code. Until the deploy, the recipient is set on the host and a test
mail and a failed-unit drill have passed, the paragraph above ("no alert path
on Node B at all") remains the state of the running system. The disk alarm
still only writes journal lines.
