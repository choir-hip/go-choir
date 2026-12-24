# Node A follows the commit of home's proxy, not of a finished deploy (2026-12-24)

Standing: governing | kind: happened | settled-by: Node A's follow program reading `platform.deployed_commit` from home's `/health`, shown by a follow run during an unfinished later deploy that takes the earlier commit

## Problem

The follow takes the commit in home's `X-Choir-Build-Commit` header. That is
the build commit of the proxy binary. A deploy switches the binary before its
health checks and before it writes its receipt, so the header can name a commit
whose deploy then fails.

## Why the follow is still a step of the deploy job

As a step of that job it runs after its own deploy succeeded and while the
deploy group keeps any later deploy waiting. Moving it to its own job (built as
fa678b6c2 on an earlier `lane/ci-balance`, taken out in review) lets a follow for
C1 read C2 while C2 is deploying, move Node A to C2 and report green. If C2 then
fails, no follow runs for it and Node A stays on C2.

No rule in the workflow closes this:

- The forced command takes no argument, so the job cannot name the commit.
- Asking home first and then starting the follow leaves a gap in which a later
  deploy can switch the proxy.
- Holding the deploy group around the follow is the same serialization as today
  and saves nothing.

## The rule that would close it

Node A reads `platform.deployed_commit` from `https://choir.news/health` and
takes nothing when it is absent. That value comes from the deploy receipt, which
is written only when a deploy succeeds, so a deploy that is unfinished, failed or
rolled back by the deploy program leaves it at the last successful commit. An
unfinished deploy is followed by its own job.

The change belongs in Node A's private follow program. Node A's configuration
does not import `nix/choir-host.nix` (read on the host, 2026-12-08), so editing
`scripts/choir-follow-home` alone would change nothing on Node A. Once Node A
reads the receipt's commit, the follow can move to its own job.

## Remaining error

- A follow started by hand during a deploy takes the unfinished commit today.
- `scripts/rollback` does not write the receipt. After a rollback by hand the
  receipt's commit would name a release home no longer runs, so the rule needs
  either the rollback to write the receipt or the follow to require that the
  header and the receipt agree.
- Node A's private program was not read for this record.
