# The deploy-refresh plan lists every active computer, so "the plan is empty" never holds while the paper exists (2026-12-09)

Standing: governing | kind: happened | settled-by: the service VM proof and the A4 drill start against a site whose only active computer is the paper, and a test pins the scoped plan check

## Problem

The service VM proof and the A4 drill require the deploy-refresh plan to
be empty before they start. The plan is never empty while the paper
exists, so they could not start.

## Evidence (read-only, 2026-12-09)

- `internal/vmctl/deploy_refresh.go:339-373` (`selectDeployRefresh`)
  lists every active, unheld, interactive computer as a candidate. It
  does not look at health or at whether the computer already has the
  target release.
- `scripts/proofs/service-vm.sh` step 0 (about line 510) and the A4 drill
  require an empty plan. Run 5 failed at 01:49Z. The observe at 05:38Z
  showed `candidates 1`, the paper.

## Belief

The empty-plan check was written when a site had no standing computer. It
should ask whether a refresh is in flight on the site being proved, not
whether any computer could be refreshed. The fix in progress is lane
`proof-plan-scope`, which scopes the check to in-flight refreshes on that
site.

## Remaining error

- Whether other proofs or drills carry the same empty-plan check has not
  been searched.
- The lane's fix has not been seen to pass a proof run.
