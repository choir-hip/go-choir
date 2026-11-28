---
date: 2026-11-28
title: the listening path ends its turn after each placement, and the costly steps are marked
class: orange
---
What: In `mobile/AutoradioLab/radio-writer.ts` the listening-only loop (the paper's own stories, no desk) now ends its turn after each placement with `lapYield('writer: after placing a story')`, as the desk's path already did, and asks `live()` again before the next placement. Lap marks (log lines, no behavior) now stand at the steps whose cost is unknown: `place: before apply` and `place: after apply` (`runsheet-store.ts`), `save: before stringify`, `save: after stringify, <n> chars` and `save: after write` (the length of the saved text, never its content), `hold: ...` at each phase of `holdInner` and of the runtime's pump (`radio-bridge.ts`, `radio-runtime.ts`), and `signout: wipe <name>` / `signout: wiped <name>` around each wipe and around the generation announcement (`account.ts`). A label never carries a title, route, id or key (`lap-labels.test.ts`). The proof's lap reader already prints any two consecutive lap lines 50 ms to 3 s apart with their labels, so it was not changed.

Why: four placements in one turn of the listening path took 149 ms in the app's engine and the turn was dropped at 100 ms; the budgets of 400 and 1,000 ms hide that without explaining it. The hold and sign-out overruns have no located cost yet. Record: docs/problems/turns-run-over-exacts-100-ms-budget-and-are-dropped-2026-11-28.md.

Proof: not proved on a simulator or phone. Under Bun: `radio-writer-listening.test.ts` (the turn is ended once per placement, a sign-out after the k-th yield places no more) and `lap-labels.test.ts`, each seen to fail before the code.

Replaced: nothing. The budgets in `turnBudgets` stay until the marks locate the cost.

Undo: revert the commits. The listening path then places its stories in one turn again, and the marks go.
