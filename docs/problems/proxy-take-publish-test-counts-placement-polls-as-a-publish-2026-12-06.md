# A proxy test counts background placement polls as a publish that got through (2026-12-06)

Standing: governing | kind: happened | settled-by: the test's stub telling a publish from a poll, and thirty green runs of the race shard after it

## Problem

`TestTakePublishNamesPublisherFromCredentialOnly` in `internal/proxy` failed
once in CI on a change that does not touch the proxy, and passed on the next
two runs of the same commit.

## Evidence

- Run 47644525314 (the lane run of `fdfb0e78e`, the service VM contract,
  which nothing calls), job "Go Test (race, non-runtime shard 7)":
  `takes_test.go:174: a refused publish reached corpusd:` followed by a list
  whose entries are `GET /internal/vmctl/placements` with empty bodies.
- The same commit passed the landing's verify run 47646779453 and the run on
  main 47649241330.
- Cost: the landing could not use the lane's green run in place of its local
  gates and waited eleven minutes for a second full run.

## What the code showed (2026-12-06)

The belief was half right. The proxy under test makes no background
request: `placementView.touch` starts the reader only when `enabled` is set,
and only `Handler.StartPlacementView` (called by cmd/proxy, by no test) or a
test sets it (`internal/proxy/placement_view.go:143`, `placement_route.go:625`).
The reader the stub saw is one a **finished test left running**.
`newRouterEnv` (`placement_route_test.go`, and the router rebuild in
`site_forward_route_test.go`) enables a view with a 10 ms interval against its
own vmctl stub. The reader's loop (`placement_view.go:153-171`) keeps reading
while the view was touched within `idleExit` (30 s, line 40), so it outlives the
test, reads the closed stub's address `GET /internal/vmctl/placements`, and a
later test's `httptest` server that is given the same port answers it. Measured
on the old code with a throwaway test: 6 reads when the test ended, 31 reads
300 ms later, all at a closed port. The race detector and the CI runner make
port reuse and slow tests likely; on this Mac, ports are not reused soon, and
`-race -count=300` of the two tests did not fail (119 s), so the failure was
not reproduced here, only its cause.

The corpusd stub of `takesHarnessKeys` recorded every request, so the stray
read counted as the refused publish. The `-race` failure text named the path
and the empty body; that matched.

## Repair

- `newRouterEnv` readers stop when the test ends (`routerEnv.startView`: the
  reader's clock between reads gives up when the test's cleanup closes
  `e.stopped`, which runs before the stub closes). After the repair the same
  throwaway test saw 6 reads at the end and 6 reads 300 ms later.
- The takes corpusd stub answers `/internal/vmctl/` paths with 404 and does not
  record them: corpusd serves none of them and no test here asks for one.

## Remaining error

About fifty other tests in the package assert that a stub saw no request at
all (`reached`, `hits`, `calls` counters, for example `podcast_clips_test.go`,
`oped_search_test.go`, `platform_operator_computers_test.go`). They have the
exposure this one had, from any reader that outlives its test; the one known
source is stopped. None was changed. A reader of the production view has no
stop, by design (it parks when idle).

## Proof run (2026-12-06, on the Mac, in the lane)

- `go test -race -count=30 -timeout 40m ./internal/proxy`: `ok`, 720.465 s (12
  minutes; the default 10 minute timeout is too short for 30 runs, a first try
  with it timed out at 600 s with no test failing). No `DATA RACE` or `FAIL` in the output.
- `go test -race -count=300 -run 'TestPrecommitRoutesRequireThePrecommitScopes|TestTakePublishNamesPublisherFromCredentialOnly' ./internal/proxy`:
  `ok`, 76.788 s. Before the change, the same command was `ok` too (119.240 s,
  count 300): the failure was not reproduced locally, so this proves no
  regression, not that the failure is gone.
- The cause's own measure (old code 31 reads of a closed port 300 ms after the
  test ended, new code 6 and 6) is a throwaway test that was not kept.
- `go vet ./internal/proxy`, `go build ./...`, `scripts/check-entries`,
  `check-doc-standing`: clean.

The record's `Standing:` is not changed: its settled-by clause asks for thirty
green runs of the CI race shard, and the runs above are the whole package on
one machine, not that shard.
