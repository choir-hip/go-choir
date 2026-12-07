# A data race in the site controller's host ops (2026-12-07)

Standing: governing | kind: happened | settled-by: the race detector's report (CI run 47906744330 and a local reproduction) read against internal/vmctl/host_ops.go, and the failing test passing under `-race -count=1000` after the status read copies the record under the lock

## Problem

`go test -race` on internal/vmctl reported a data race in product code, not in
a test fixture. `TestAStopWaitsForAStartInFlightAndThenStopsIt` failed with
"race detected during execution of test" in a lane that does not touch the
package. The race is between `HostController.statusOf` reading a VM record and
`HostController.markStopped` writing it.

## Evidence

- CI run 47906744330, job 146934277540 ("Go Test (race, non-runtime shard
  7)"): write at `host_ops.go:660` (`rec.Phase = "stopped"` in `markStopped`,
  reached from `Stop` at :748 through the site controller's `stop`,
  `site_mode.go:373`); previous read by a goroutine serving the test's
  httptest server.
- Local reproduction on origin/main: `go test -mod=mod -race -count=200 -run
  TestAStopWaitsForAStartInFlightAndThenStopsIt ./internal/vmctl/`. Five
  batches of 200 runs: two failed with one race report each (about 0.2% of
  runs, one run in 500). Same stacks as CI. The reader:
  `HostController.statusOf` at `host_ops.go:629` (`rec.Phase == "running"`),
  from `StatusFor` (`service_fence.go:150`), from `SiteController.start`
  (`site_mode.go:619`, the status answered after a start), from the start
  handler (`site_mode.go:267`). The writer is the stop handler's goroutine.
- `statusOf` takes `h.mu`, copies the pointer `rec := h.st.VMs[vmID]`, releases
  `h.mu` at line 608, and then reads `rec.Phase`, `rec.GuestRelease`,
  `rec.BootEpoch` and `rec.PlacementEpoch` (lines 610 to 630) with no lock.
  The record is mutated in place elsewhere: `markStopped` (:660), `Start`
  (:1097, `r.Phase`, `r.HostURL`, `r.GuestRelease`), both under `h.mu`.
- The two requests are not serialized: the start holds the per-computer gate
  inside `Start`, releases it, then reads status for its reply. A stop that was
  waiting on the gate takes it at once, so its `markStopped` can run while the
  start's reply is still in `statusOf`. The test is built to produce exactly
  this order.

## Belief

A race in the product, not the fixture. Any start reply that overlaps a stop of
the same computer can do it in production, as can any other caller of `Status`
or `StatusFor` (the cold move, the watch loop and the service supervisor all
call it through the endpoints) while a start or a stop of that VM is
finishing. The cause is a pointer to a locked record read after the lock was
released.

Consequence, stated narrowly: the read is of a string (`Phase`) and an
unrelated string (`GuestRelease`), each two words, so a torn read can in
principle pair an old pointer with a new length; with "running" and "stopped"
the same length the visible result is the old or the new value. The wrong
decision it can feed is a status that reports `RunningRelease` for a VM that
has just stopped, or omits it for one that has just started. It does not
write, and `Running` comes from the process table, not from this field. I did
not find a path where a torn read makes the controller start, stop or move a
VM. Not proved: the readers of `RunningRelease` were not all traced.

Smallest fix: in `statusOf`, copy `BootEpoch`, `PlacementEpoch`, `Phase` and
`GuestRelease` into locals before `h.mu.Unlock()` (the same shape as
`QuiesceAndHold` at :776 to :782), and use the locals afterwards. A test that
fails without it deterministically: call `statusOf` in a loop under `-race`
while another goroutine calls `markStopped` for the same VM, with no HTTP and
no sleeps; the detector flags the unfixed code on the first overlap.

## Remaining error

- The reproduction rate is from one machine under light load; CI's rate is one
  failure seen, the denominator unknown.
- `Stop` (:740) and `Start` (:1029) also read `rec` after unlocking. Both run
  under the per-computer gate that every writer of that record also holds, so
  I believe they are safe, but I read it, I did not prove it; the fix should
  copy there too so the invariant does not depend on the gate.
- `fence_audit.go:94` and `service_host.go:241` read records; their locking was
  not checked.
- No fix is made here: the package is a protected surface and a fix needs a
  failure list, tests first and two reviewers.
