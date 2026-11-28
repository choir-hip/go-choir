---
date: 2026-11-28
title: The imported documents source lists its folder only when it can have changed
class: orange
---
What: the search's imported documents source (`imported-source.ts`) no longer lists `/Imported documents` on every read. It lists the folder on the first read after a launch or sign-in (the account generation moved), after `invalidate()`, and otherwise no sooner than five minutes after the last list (another device may have changed the folder, and nothing here hears of it). `invalidate()` is called when a write through the Files client succeeds (an import, or a Files-page upload, new folder, delete or rename: `onFolderChange` in `files.ts`) and when the Imported documents page is read (`importedList`). A read between those returns what is held with no request; a folder that answered 404 is held as empty the same way. A list that fails (`importedDocs` no longer swallows a failed list; a missing folder is still an empty list) keeps what was held and is tried at the next read, no sooner than 15 s after the failure. An invalidation that arrives while a list is running is kept. An ask is still never blocked on the network. The clock is `clock.ms`, the native clock fact.

Why: in the 2026-11-28 proof run the app asked for the folder 113 times in 75 minutes (111 of them 404), about every 8 to 10 s in an idle signed-in app, because every index pass and every ask read the source and each read started a list. What starts the passes was read in `retrieval-run.ts` and `retrieval-live.ts`: nothing re-kicks a pass by itself (a pass is kicked by a warm-up once per launch, a source that found a change, a change in the index seen by an ask, the Models page and onboarding pressing search), so the fix is in the source, not in the kicks. The cadence in the run is not explained by the code and was not measured.

Proof: `imported-source.test.ts` X4 to X9 and the changed X2 failed on the old code and pass now: ten reads in a row make one load (an empty folder too); an invalidation makes the next read load once; 4:59 later no load, 5:00 later one; a generation change loads and shows nothing of the old account; a load that throws is retried on the next read but not within 15 s, and keeps what was held; an invalidation during a load is not lost. `imported.test.ts` I21 failed first and passes: the Imported page read, an import and a Files-page delete announce a change, a failed delete does not, and a failed list reaches the source. Not run on a simulator: the lead runs the proof.

After review: the 15 s wait applies only to the automatic retry: an invalidation (import, removal, page opened) always loads at the next read, and one that arrives while a list runs makes the runtime read again at once (`changed`). No wait is armed for a sign-out failure (the next account's first read loads), nor when the clock reads 0 (`clock.ms` is 0 until native reports it), nor when the clock moved back.

Replaced: the source's "start one list on every read when none is running"; the `.catch(() => [])` in `importedDocs`.

Undo: revert the commit. The folder is listed on every pass and ask again.
