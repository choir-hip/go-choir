# Turns run over Exact's 100 ms budget and the answer is dropped

Standing: governing | kind: happened | settled-by: five signed-in iOS simulator runs of mobile/scripts/proof-real.sh on 2026-11-28 (the host console's overrun lines; claims 20261128T1309Z-turn-yields-end-the-dropped-answers, false, 20261128T1354Z-a-400-ms-budget-lets-the-dropped-answers-finish, true, and 20261128T1505Z-budgets-without-yields-drop-no-answer, true) | note: where the time goes is not known, and nothing here was seen on a phone

## Problem

Exact gives each turn of an answer 100 ms of processor time. A mutation that
runs over is failed and not retried. In a signed-in run of the real-data proof
three of ours were dropped: `radioHold`, `radioWrite` and `accountSignOut`.

## Evidence

| Run | Code | Dropped |
| --- | --- | --- |
| 1128e | main 954102fc7 plus the proof's sign-in | radioHold 9 times in 8 drives (101.5 to 261.5 ms), radioWrite 199.6, accountSignOut 115.0 |
| 1128f | the same plus a yield inside every heavy loop (lane turn-budget, 17394bd58) | radioHold 5 times (101.6 to 192.0), radioWrite 186.1, accountSignOut 116.3 |
| 1128h | 1128f's code (yields included) plus `turnBudgets` of 400 ms for the three | none in 29 drives |
| 1128i | the change as landed: budgets of 400, 400 and 1,000 ms, no yields (b402ce677) | none in 29 drives; sign-out left no marker or stamp |

Processor time and wall time agree in each line (121.7 and 121.9 ms), so the
turn was working, not waiting.

## Consequences seen

- A dropped hold loses its work midway. The radio recovers after
  `HOLD_RUNNING_STALE_MS` (8 s). A message it took from the inbox is not put
  back.
- The dropped sign-out left its marker and stamp with the wipes skipped
  (`rm app:/data/content.db: denied`, `account: wipe radio failed`). The next
  launch finishes the wipe. Until then the account's data is on the phone.

## What is known

- The yields are real. Exact's source parks a yielded answer and asks it again
  with a new budget (`prelude.js` `yieldTurn`, `lib.rs`), and the sign-out trace
  shows a continuation after each one.
- The yields did not help. So the time is not in one unbroken stretch of the
  loops they were put in.
- Exact charges a turn with everything on its thread from the call or the
  resumption to the next await of the host: our code, the engine's own work
  and garbage collection, the microtasks that follow, and the decoding of the
  reply that resumed it (`js/src/turn.rs:107-150`, `lib.rs:1095-1143`).
- In Bun on the same Mac our longest stretch over realistic data is 1 to 3 ms.
  Bun is not the app's engine (Hermes), and the ratio between them is not
  measured.
- **The app's clocks do not move inside a turn in an agent drive.** A loop of
  two million steps moved `performance.now` by 0.00 ms and `Date.now` by 0 ms
  (run 1128g). Exact drives the clock there. A meter written in shared code
  reads zero whatever the code does, so the lane's "no long stretch" log line
  could never fire and its silence was not evidence.
- The overrun sign-out turn carried 17 failed `stat` results in one resumption
  with no continuation between them (`drive-drill.txt` of run 1128f, lines
  1301 to 1334).

## Belief

Corrected the same day, after the budgets landed. The time is in our own
code, in one place: **a placement on the run sheet saves the whole sheet, and
several placements run in one turn.**

The simulator's log stream stamps every line with real time, also where the
app's own clock stands still. In run 1128f, at 08:41:42:

- `.529` shared code logs "writer: after the front list" and the turn of
  `radioWrite` resumes;
- `.678` it logs "writer: listening only: 4 of the paper's stories placed";
- `.686` Exact fails the turn: 141.3 ms.

Between the two log lines `radio-writer.ts` runs `fromFront` and then four
`store.place` calls in a loop with no end of turn between them
(`radio-writer.ts:238-243`). The desk's path beside it ends its turn after
every placement, with the comment "each placement saves the whole sheet".
The listening path never did, and the yields of lane `turn-budget` did not
add one there. That is about 35 ms a placement in the app's engine, where
Bun measured 1 to 3 ms for a whole phase: the engine has no compiler, and
the save is one serialisation of a sheet of several hundred kilobytes.

Not yet shown: that the hold and sign-out overruns are the same save. The
hold's lines sit about 100 ms apart, which fits one or two saves of a larger
sheet, and if one save can cost that much no yield helps.

## What was changed

`turnBudgets` in `app.ts` gives the radio's hold and write 400 ms and sign-out
1,000 ms, the most Exact allows. Run 1128i is that code. This is Exact's own
setting for work that cannot yield (its `docs/reference.md`, "On Hermes each
turn of an answer"). It stops the drops in the simulator. It does not explain
them. The yields of lane `turn-budget` are not landed: they changed nothing
measured and each one lets other answers run in the middle of a hold or a
sign-out.

## Remaining error

- The cost of one save, and the saves per turn, are not counted. The fix is
  in the substrate: fewer and cheaper saves (one per turn, or not the whole
  sheet), with a test that counts saves between ends of turn; a count needs
  no clock. Then the budgets can come down again.
- For the radio, 400 ms is 1.5 times the largest overrun seen on one Mac;
  sign-out's 1,000 ms is eight times its own. A phone, and Android
  most of all, may need more or may not need it at all; Exact's reference says
  a simulator can overrun budgets a device keeps.
- These turns run on the main thread (the default placement; the manifest
  sets none). A turn allowed 400 ms can hold the interface for 400 ms where it
  was cut at 100, and sign-out's for up to 1,000. A turn that waits
  instead of working is cut at ten budgets of wall time: 4 s and 10 s now,
  1 s before. Sound is native and is not held. Exact reports "a data turn
  held the UI thread"; runs 1128h and 1128i show no such line, and the app was not
  driven under load.
- A mutation dropped for any other reason still loses its work the same way.
  Sign-out finishing only at the next launch is the part that matters.
- Sign-out still waits five seconds in native code (`op=signOut ms=5046`) for
  shared code to say the radio is signed out. Native resets that flag when it
  sends the stop, so shared code cannot answer early.
- Other sources may overrun on paths the proof does not drive.
- The proof's background check failed in runs 1128h and 1128i: the story on
  air was 311 and then 306 seconds long and the window is 300, so one entry
  began where the check wants three. The native console has no line for
  speech heard, so the check cannot tell this from silence.
