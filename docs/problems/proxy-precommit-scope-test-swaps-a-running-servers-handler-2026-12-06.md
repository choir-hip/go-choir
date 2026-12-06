# A proxy test swaps the handler of a server that is already serving (2026-12-06)

Standing: governing | kind: happened | settled-by: the proxy test environment giving a test its upstream handler before the server starts, and thirty green runs of the race shard after it

## Problem

`TestPrecommitRoutesRequireThePrecommitScopes` in `internal/proxy` failed in
CI under the race detector on a change that does not touch the proxy. It is
the second proxy test to fail a landing's lane run on 2026-12-06; the first
is in
[proxy-take-publish-test-counts-placement-polls-as-a-publish-2026-12-06.md](proxy-take-publish-test-counts-placement-polls-as-a-publish-2026-12-06.md).

## Evidence

- Run 47667645878 (the lane run of `41908edde`, the site fence), job "Go
  Test (race, non-runtime shard 7)": `WARNING: DATA RACE`, a write at
  `precommit_scope_test.go:26` by the test's goroutine and a previous read in
  `net/http.serverHandler.ServeHTTP` by a server goroutine.
- Line 26 is `autoputer.Config.Handler = mux`: the test replaces the handler
  of the stub upstream that `testProxyEnvWithAuthStore` has already started.
- The same commit passed the landing's verify run 47669748233 and the run on
  main 47671487255. The builder's uncached run of the package on the Mac
  passed.
- Cost: the landing waited for a second full CI run, and the claim that it
  would land without one settled false.

## What the code showed (2026-12-06)

The assignment itself is a defect: ten tests assigned `Config.Handler` on a
server `testProxyEnv`, `testVMctlProxyEnv` or `testProxyEnvWithAuthStore` had
started (`precommit_scope_test.go`, `isolation_selftest_legs_test.go`,
`super_console_removed_test.go`, `auth_boundary_test.go`, three in
`api_key_computer_authority_test.go`, three in `handlers_test.go`). It is only
a data race if something requests the port before the swap. Nothing in the
helper does: the proxy under test starts no reader (the belief was wrong on
that), and the test makes no request before line 26. The request came from
outside the test: a reader that a finished test left running (see
[the takes record](proxy-take-publish-test-counts-placement-polls-as-a-publish-2026-12-06.md),
section "What the code showed") read a closed address, a later server was
given the port, and the read landed in this server's `ServeHTTP`. That request
has no ordering with the test's write. It was not reproduced here (see the
takes record for the count).

## Repair

- The two helpers start their stub through `newSwappableServer`, which serves
  through an atomic-pointer handler; tests replace the handler with
  `setUpstream(srv, h)`, which is safe while serving. All ten assignments use
  it. A stray request can no longer race a swap.
- The stopped readers are the repair of the cause, as in the takes record.

## Remaining error

A request that reaches a server that is not its own can still be counted by
a test that counts (see the takes record). Whether any other background
goroutine from a finished test hits a reused port was not checked beyond the
placement reader: `startFirstComputerForOwnerKey`, the key wake and the
activity touch each start one short goroutine per call and were read, not
measured.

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
