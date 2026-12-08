---
id: 20261208T1119Z-the-operator-tools-land-and-node-a-builds-them
recorded: 2026-12-08T11:19Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-09T12:00Z
evidence_source: the lane CI run of lane/host-tools-alike on its rebased HEAD; the lander's log (land8.sh, one attempt); main's CI run and staging deploy; Node A's site-follows-commit file and, on Node A, jq, python3, sqlite3 and restic on the system path; the deploy log's refresh plan
status: open
---

The shared operator tools (lane `host-tools-alike`, station B0) have a
green lane run, land on one lander attempt, deploy green, and Node A's
follow unit builds its private configuration with them: within 30 minutes
of the deploy Node A follows the landed commit and has jq, python3, sqlite3
and restic on its system path; the deploy refreshes no computer.

False if the lane run is not green, the lander sets the lane aside, the
deploy is not green, Node A does not follow the commit within 30 minutes or
lacks one of the four tools, or the deploy refreshes a computer.
