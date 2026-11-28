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
code. For one of the dropped turns it is placed to within a few lines.

The simulator's log stream stamps every line with real time, also where the
app's own clock stands still. In run 1128f, at 08:41:42:

- `.529` shared code logs "writer: after the front list" and the turn of
  `radioWrite` resumes;
- `.678` it logs "writer: listening only: 4 of the paper's stories placed";
- `.686` Exact fails the turn: 141.3 ms.

Between the two log lines `radio-writer.ts` runs `fromFront` over the front
list and then four `store.place` calls in a loop with no end of turn between
them (`radio-writer.ts:232-243`). The desk's path beside it ends its turn
after every placement; the listening path never did, and the yields of lane
`turn-budget` did not add one there. In Bun the same work measures a few
milliseconds; the app's engine has no compiler.

Not measured: how the 149 ms divides between `fromFront`, the four ops (each
applies to the sheet and is journalled) and the whole-sheet save (`save()`
already makes at most one write and one more for a turn's worth of changes).
Not shown: that the hold and sign-out overruns have the same cause. The log
stream's timestamps can settle both, with a log line between the steps.

## Measured with lap marks (run 1128j, main 989af51d5)

The marks landed in fc4772780. One signed-in run, read from the log stream's
real timestamps. No answer was dropped in 29 drives.

- **Applying an op and saving the sheet cost nothing that shows.** Across 21
  ops the gap around `apply` was 0 ms twenty times and 1 ms once. Across 19
  saves the gap around the serialisation was 0 or 1 ms, for sheets of 1,500 to
  73,500 characters; the write after it took about 9 ms of waiting. The claim
  that the clone costs more than the save settled false: neither costs.
- **The listening path placed four stories in 26 ms**, turn ends included,
  where run 1128f took 149 ms for the same four in one turn. The sheet was
  small in this run (the placements came after the sign-out drill), so the two
  are not the same case, and the 149 ms is still not explained by any step
  measured here.
- **Gaps over 50 ms inside a hold**: 60 and 69 ms from "front page fetched" to
  the first op (the opening built from the front page); 61, 204 and 418 ms
  from "journal read" to "starts done" (the deck's starts, which wait on
  native); 98 ms from "facts refreshed" to "deck state read" (one native
  call); 560 ms from "hold: start" to the first op (the restore). Which of
  these is our code working and which is waiting on the host is not told by
  a lap gap: a wait costs wall time and no processor time.
- **Sign-out's wipes**, each one a wait on storage: edition-picks 347 ms,
  podcasts 178, content 129, mail 111, onboarding 58, files 48, the rest
  under 25.

So the costly step is not the op and not the save. What remains unexplained
is why the same code is sometimes many times slower. Not ruled out: a
garbage collection inside the turn, the engine's first run of code it has
not run before, the size of the sheet early in a signed-in launch (not
sampled here), and the processor being busy with the on-device models at
launch (one of nine dropped turns had model-runtime lines beside it, eight
did not).

## A fourth source, once (run 1128m, main 03d285d94)

In seven signed-in runs since the budgets, one overrun: `paperFront`, the
front page's read, took 104.1 ms against 100. It is a resource, not a
mutation, and Exact asked it again by itself 250 ms of drive time later ("a
turn over its budget, asked again"), so nothing was lost; the proof still
fails on the line, as it should. In the trace the lines just before it are the
run sheet's save of a 60,227-character sheet, with its laps, on the same
thread: consistent with a turn being charged for other work on its thread,
and not shown to be that. No budget was raised for it: one more number
raised without knowing where the time goes would be tuning.

## What was changed

`turnBudgets` in `app.ts` gives the radio's hold and write 400 ms and sign-out
1,000 ms, the most Exact allows. Run 1128i is that code. This is Exact's own
setting for work that cannot yield (its `docs/reference.md`, "On Hermes each
turn of an answer"). It stops the drops in the simulator. It does not explain
them. The yields of lane `turn-budget` are not landed: they changed nothing
measured and each one lets other answers run in the middle of a hold or a
sign-out.

## Remaining error

- Why the same code is sometimes many times slower. The marks are in; the
  next dropped or slow turn in any run is located by them. The proof prints
  every gap over 50 ms. Until one is caught, the budgets stay.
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

## Options for a cheaper save

Read from the code on 2026-11-28; nothing here was built or run on a simulator. The lap marks that will say where the time goes in the app's engine (`place:`, `save:`, `hold:`, `signout:` lines, landed with the change `docs/changes/2026-11-28-the-listening-path-ends-its-turn-per-placement.md`) have not been read yet.

### What a placement does (`runsheet-store.ts`, `runsheet-model.ts`)

1. `run()` bounds the op, then `apply()`. `apply()` begins with `structuredClone(sheet)`: the whole sheet is copied for every op, then changed, then `trimTail`, then `applied_ops` gets the new id.
2. A phone's own op (`place` by the listening path, a skip, a report) is pushed to `pending` and `flush()` posts it; the desk's (`applyFromDesk`) is not pending.
3. `void this.save()` writes `JSON.stringify({ sheet, pending, epoch })`: the whole sheet, every time.
4. `onChange` runs the director's `storeChanged` (a `reconcile` over the sheet, then `aheadChanged`, which queues `keepHeld`, which can call the deck).

There is no journal of the sheet's ops and no snapshot-plus-log. `pending` is the nearest thing (ops the server has not answered, bounded at 2,000, each carrying its whole entry) but it is dropped as the server answers and is not a record of the sheet. `DeckJournal` is the Android deck's own audio journal (native, `docs/changes.md`), a different thing. Nothing unwired exists to adopt.

### What is saved, and how big

The file holds `sheet` (every entry, whole), `pending` and the epoch. The sheet keeps: every entry ahead and on air, up to 50 ended entries (`Bounds.maxTail`, `trimTail`), each with its `text` (up to 8 KB, `maxTextBytes`), up to 12 cites, a forecast and the ended record; and `applied_ops`, the last 512 op ids. There are no sentences or per-block data on the sheet: the stories' words are the `text` field, one string. A listening-only entry (`paperStory`) carries no text, so a sheet of those is small; a desk's entries carry their text, and the ended ones keep it too, which is the larger part of what is saved. Sizes of the fixture below: 50 ended and 20 ahead entries with 4 KB text and three cites each, 512 op ids: 305 KB; with 50 ended and 90 ahead: 603 KB; 200 pending place ops without text add 84 KB. The text bodies are about 90 percent of it.

### How often `save()` serialises

`save()` stringifies at once when no write is in flight; a call made while one is in flight only marks it dirty, and ONE more stringify follows when the write resolves (`saveDirty`). So a turn of several placements with no yield between serialises twice (the first, and one for the rest), and each placement that finds its predecessor's write resolved serialises again: with an end of turn after each placement (the desk's path, and now the listening path), about once per placement. `acknowledge()` and the restore also call `save()`.

### Bun ratios of one placement (not Hermes)

Fixture: `RadioRuntime` over the real `RunSheetStore`, a sheet built as above (the way `runsheet-store.test.ts` builds entries, scaled up), 100 to 200 runs of each step on the Mac, in Bun:

| Sheet | clone | `apply` | `JSON.stringify` | `JSON.parse` | `onChange` | place + save + onChange |
| --- | --- | --- | --- | --- | --- | --- |
| 305 KB, 0 pending | 0.19 ms | 0.19 ms | 0.065 ms | 0.126 ms | about 0.002 ms | 0.19 ms |
| 389 KB, 200 pending | 0.23 ms | 0.25 ms | 0.127 ms | 0.31 ms | about 0 ms | 0.22 ms |
| 603 KB, 0 pending | 0.50 ms | 0.36 ms | 0.12 ms | 0.19 ms | about 0.001 ms | 0.35 ms |

In Bun the clone inside `apply` costs about three times the stringify, and the two together are most of a placement; `onChange` over this sheet is close to nothing (an empty director; with a live one it also reaches the deck). The memory write in this fixture is free. **These ratios may not hold in Hermes**: Bun's `structuredClone` and `JSON.stringify` are native code, while Hermes is an interpreter and Exact may provide its own clone, so either could be far more or less than here. The measured 50 to 63 ms per placement in the app is 200 to 300 times the Bun figure, which is only a sign that the engine is the cost, not which step. The marks decide.

### Options (none built)

1. **Trim what is stored.** Keep the text only of entries ahead or on air; an ended entry's text is never read again (check the readers of `Sheet.entries[].text` first). That would cut about 60 percent of the 305 KB sheet (50 of the 70 texts) and does not change the number of saves. Risk: a restore or the "previous" op needs an ended entry's words (`previous` returns the entry before, `runsheet-store.test.ts` 16); the server's sheet carries the same field and the two must stay equal in what the reducer reads.
2. **Save once per answer, not per placement.** A save at the end of the desk's or the listening stretch, and at each other mutation's end, instead of in `run()`. That turns about N serialisations per stretch into one. Risk: an answer dropped or let go before its save loses every placement in it from the file (not from the server for the phone's own ops, which are `pending` in memory only until saved too); a crash restart already drops in-flight work, so the loss is of entries the desk could write again, but a listener's own act in the same turn is lost with it. Needs a save in a `finally` and in sign-out's path.
3. **An append-only op log with a periodic snapshot.** Write each applied op as one small line and a snapshot every N ops or at a launch; restore reads the snapshot and replays the lines through `apply` (the reducer is already pure and replayable, and `applied_ops` makes a replay safe). That turns a placement's write into the size of the op. Risk: it is a new durable format with its own corruption and wipe cases (the sign-out list `wipedPaths` and the stale-file rules), `Storage` is whole-file `write`/`read` now so an append needs a new storage call or a file per op, and the cost of `structuredClone` in `apply` is not touched by it.

Also not in any option and probably the larger part per the Bun ratios: `apply` clones the whole sheet to change one entry. A reducer that copies only the entries array (entries are replaced, not edited in place, if `perform` is checked to keep that) would cut the clone to a shallow copy. That is a change to the reducer and needs its own review.

### What this does not settle

Which of clone, stringify, write or onChange the 50 ms is in Hermes. The options above are ordered by what the code says, not by a measure in the app. They should wait for the marks.
