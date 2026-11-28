---
id: 20261128T1823Z-the-background-window-is-covered-by-heard-lines
recorded: 2026-11-28T18:23Z
who: lead
kind: experiment
p: 0.6
settle_by: 2026-11-29T06:00Z
evidence_source: the "background" lines of a signed-in run of mobile/scripts/proof-real.sh on main with lane bg-check landed: the verdict line of bg-heard.awk over the simulator's log stream
status: settled
settled: 2026-11-28T19:26Z
outcome: true
evidence: run 1128k of proof-real.sh on main 7dd0bfde3: "ok: background: sound heard through the window (pass lines=29 maxgap=15.0)"; one entry of 31 blocks was on air for the whole 300 s, the case the old rule failed four runs in a row
brier: 0.16
---
On the first proof run after lane `bg-check` lands, the background window (300 s, the Home screen over a plain-launched app) is judged `pass` by the heard lines: shared code writes `radio: heard` lines through the whole window with no gap over 45 s. It fails if the radio's pulse does not reach the line often enough while the app is in the background (not proved: the log shows a 5 s heartbeat, but pulse lines print only when they change), if the deck's position does not move between looks, or if the sound really stops.
