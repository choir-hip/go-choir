---
id: 20261207T0127Z-service-start-lands-on-a-quieter-mac
recorded: 2026-12-07T01:27Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-07T04:00Z
evidence_source: the lander's log for lane svc-start run with a 5400 s stall limit after the builders stopped their local heavy runs; main's CI run and deploy; Node B's five home services active; Node A re-adopts its six computers (six taps, six VMs) after the follow
status: settled
settled: 2026-12-07T03:23Z
outcome: true
brier: 0.16
evidence: one lander attempt (attempt-1 only), which pushed b81949781 at 03:05 UTC after its candidate CI run 47735555047 passed; main CI run 47739546541 success; staging serves b819497816; Node B vmctl, proxy, gateway, auth and corpusd active at 03:23 UTC; Node A followed at 03:22 UTC and its controller reattached six VMs (four computers and two candidates). The local nix evaluation check stalled again inside that attempt and the lander fell back to a candidate run, so the belief that a longer stall limit and less load would get the local gates through was wrong; the landing succeeded by the other route
---

Service start (station S2b, lane `svc-start`) lands on the lander's first
attempt of this run, main's CI is green, staging serves the new commit, and
Node A still runs its six computers after it follows. The three earlier
set-asides were the local nix evaluation checks stalling on a swapping Mac,
not the change; this run differs only in a longer stall limit and less load.
False if the lander sets it aside again for any reason, or any of the
readings fails.
