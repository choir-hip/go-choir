---
date: 2026-12-07
title: resume and abandon answer 202 and run detached from the request (F1)
class: red
---
What: `POST .../move/resume` and `.../move/abandon` (internal/vmctl/cold_move_http.go) take the computer's lock and do everything that can refuse them on the request (`Mover.PrepareResume`, `PrepareAbandon`: epoch, state, target, preflight and the grant of the hold, the gateway's acknowledgement of a moving row's fence, the claim of an abandon), refuse synchronously with the typed status they always had, then answer 202 and run the rest on their own context; `GET .../move` reads the receipt and `in_flight` as for a move. `?wait=1` still answers at the end, and its act no longer depends on the connection either. `Mover.Resume` and `Mover.Abandon` are the two halves on one context, unchanged for every Go caller. restart and refresh still run on the request.
Why: on 2026-12-07 a resume called with a 60-second client timeout ran its preflight and the hold, the client timed out, and the act stopped at its next step with the paper stopped on the site and nothing copying it (docs/problems/the-paper-published-nothing-for-twenty-hours-on-a-site-2026-12-07.md).
Proof: not proved on staging. Local, focused: internal/vmctl/cold_move_act_detached_test.go (the client's context cancelled right after the 202, and mid-act under `?wait=1`: the act completes; a second resume, abandon or move while it runs is 409; wrong epoch and a row no act applies to are synchronous 409s that change nothing; an abandon detached; a crash mid-act leaves the moving row counted as stuck), and the existing mover, warm-copy, resume and abandon tests unchanged.
Replaced: an act that ran to the end on the request's context. No caller in the repository (scripts, deploy, site watcher) called the two routes; the runbook is updated.
Undo: revert; the two acts run on the request again.
