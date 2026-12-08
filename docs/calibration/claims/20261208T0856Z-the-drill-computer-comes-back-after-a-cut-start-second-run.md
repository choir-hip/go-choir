---
id: 20261208T0856Z-the-drill-computer-comes-back-after-a-cut-start-second-run
recorded: 2026-12-08T08:56Z
who: lead
kind: deployed-proof
p: 0.55
settle_by: 2026-12-09T12:00Z
evidence_source: the output of the lead's drill script (second run) on staging after the deploy has settled: the drill computer's process on the site is killed, the lead's restart act from home starts it, and the site's controller is restarted once a new Firecracker of the drill VM appears; placements, bound addresses (site_guests) and Firecracker processes of every computer on the site are read at 30, 60, 120 and 300 seconds after the cut, with no act in between
status: settled
settled: 2026-12-08T11:17Z
outcome: false
evidence: drill run 11:12Z on 58c082c53 (lead's notes, drill-a1v2.out). The drill computer healed with no act: the cut at 11:12:15 ended its unfinished start (site journal 11:12:26), home's site watch restarted it in place at 11:13:20, bound 11:13:38 (83 s after the cut). But a deploy refresh retry was in flight on the site: computer-648295f0's refresh in place, started 11:12:10, was cut by the same controller restart and its address stayed unbound at +300 s (running since 11:12:20, no site_guests row); the lead bound it by the restart in place at 11:17:40 ('already running'). The second clause (every other computer bound at 300 s) is false
brier: 0.3025
---

With the self-healing change deployed, the drill computer whose start on the
site is cut by a restart of the site's controller is running on the site and
bound to its address within two minutes of the cut, with no act after the
cut; and every other computer on the site is running and bound at 300
seconds.

False if the drill computer is not running and bound at 120 seconds, or
another computer on the site is not running and bound at 300 seconds (it is
then bound by hand at once and named), or any act was needed after the cut.
Lapsed if the cutter sees no new Firecracker of the drill VM (no start of
it was in flight to cut).
