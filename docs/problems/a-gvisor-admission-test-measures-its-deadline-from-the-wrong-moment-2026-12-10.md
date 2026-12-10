# A gVisor admission test measures its deadline from the wrong moment

Date: 2026-12-10. Status: cause read from the code and one failure; not fixed.

## What happened

`TestGvisorAdmissionDeadlineRefusesByName`
(`internal/yaegikernel/desk_gvisor_admission_linux_test.go:147`) failed once
under the race detector, in CI run 48618826759 on lane `pacing-out`
(Go Test, race, non-runtime shard 6). The lane's change does not touch
that package. The same commit passed on the lander's candidate run
48622662156 and on main's run 48626478602.

## Evidence

The failure line:

```
desk_gvisor_admission_linux_test.go:161: after 79.907294ms: desks memory
committed: a research_web worker waited 80ms for 300 MiB beside 396 MiB
claimed of the desks cgroup's 500 MiB
```

The refusal is the one the test wants. It fails on its second condition,
`time.Since(start) < 80*time.Millisecond`.

## Belief

The test creates its context with an 80 ms timeout and only then reads
`start := time.Now()` (lines 156 to 158). The deadline is 80 ms after the
context was made, which is a little before 80 ms after `start`. When the
refusal arrives exactly at the deadline, the measured wait is short by the
time between those two lines: 93 microseconds here. It is a fault in the
test's clock, not in admission.

## What would fix it

Read `start` before creating the context, or compare against the context's
own deadline. One line, in a test (yellow).

## Remaining error

One failure seen. How often it fails is not measured. It is the second
cause, with [the runner image without pgvector](ci-apt-install-on-hosted-runners-blocks-deploy-2026-11-11.md),
that failed that lane's first CI run and so settled claim
20261210T1803Z-the-pacing-and-dead-model-removal-lands-and-calls-keep-flowing
false.
