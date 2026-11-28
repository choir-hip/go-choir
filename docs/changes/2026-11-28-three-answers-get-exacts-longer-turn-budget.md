---
date: 2026-11-28
title: the radio's hold and write and sign-out get Exact's longer turn budget
class: red
---
What: `mobile/AutoradioLab/app.ts` exports `turnBudgets = { radioHold: 400, radioWrite: 400, accountSignOut: 1000 }`, Exact's setting for a source that needs more than 100 ms of processor time in one turn. `mobile/scripts/proof-real.sh` now fails on any of Exact's three overrun wordings whatever the source's budget (it looked for "over the 100 ms"). The background check's failure now names the last entry's block count, because one long story can fill the window and fail it (run 1128h); it still fails.

Why: Exact fails a mutation on its first turn over the budget and does not retry it. A signed-in run saw the three dropped at 101 to 262 ms; a dropped sign-out left the account's data on the phone until the next launch. Record: docs/problems/turns-run-over-exacts-100-ms-budget-and-are-dropped-2026-11-28.md.

Proof: iOS simulator, signed in, against staging, 2026-11-28. Without the budgets seven answers were dropped (run 1128f) and the sign-out drill left its marker and stamp; with 400 ms for all three, on top of the unlanded yields, none was dropped in 29 drives and the drill printed "the wipe marker and the stamp are gone" (run 1128h; claim 20261128T1354Z-a-400-ms-budget-lets-the-dropped-answers-finish, true). The change as landed (no yields; sign-out at 1,000 ms) was then run by itself: none dropped in 29 drives, the drill left no marker or stamp, and no "held the UI thread" line (run 1128i on b402ce677; claim 20261128T1505Z-budgets-without-yields-drop-no-answer, true). Both runs failed one other check, the background one, on a story longer than its window. Not proved: anything on a phone; why the turns cost what they do.

Replaced: nothing. Ending the turn inside every heavy loop was built and tested first (lane turn-budget) and changed nothing measured (claim 20261128T1309Z-turn-yields-end-the-dropped-answers, false); it is not landed.

Undo: revert the commit. The three answers are then dropped again where they run over 100 ms.
