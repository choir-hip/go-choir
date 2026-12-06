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

## Belief

Both failures have one cause. The proxy under test makes requests to its
stub upstream on its own timer (the placement list poll named in the first
record). A test that assumes the stub is idle until the test's first request
is wrong whenever that timer fires first: one test counted the poll as its
own request, this one changed the handler while the poll was being served.
The race detector slows the test enough to make the window real. The
production code is not implicated by either failure.

The repair belongs in the test environment, not in each test: the helper
takes the upstream handler as an argument and installs it before the server
starts, and a test that counts requests is given only the requests on the
paths it names. Every test in the package that assigns `Config.Handler`
after the helper returns has the same defect.

## Remaining error

How many tests in the package assign the handler late has not been counted.
Whether the poll is the only background request in the test environment has
not been checked. Until the helper changes, any landing can lose its lane run
to this at random.
