# Front cannot page through earlier nominations

Standing: built | kind: happened | settled-by: deployed Front retrieval and editorial review

At 17:41 UTC on December 31 the lead observed three Offbeats pins on
Front v5. The newest was 751 minutes old. The cell sees a bounded window
of assignments. Validation can look up earlier nominations by publication
ID, but the editor cannot enumerate them. This may hide quiet beats.
Retrieval alone cannot establish why the editor chose those pins.

Failure list before implementation

- A cell loses earlier nominations or skips a quiet beat at a page boundary.
- A withdrawal or superseding report leaves a stale reference selectable.
- Later assignments leak through the inbox head, an oversized frame, a
  forged cursor, or a reused worker.
- Another desk or computer reads Front evidence, or private data leaks.
- The real REPL cannot return two references the Front validator accepts.

Recovery requires a live editorial decision. No automatic filling or ranking.

### Unscored local observation, 20261231T1745Z-front-nomination-read

The worker predicted at 17:45 UTC (0.75) that Front could validate references
from two different Beats together and would no longer see a withdrawn pin.
At 17:52 its local TestFrontNominations run returned six Technology pins
and one World pin, accepted both references and returned six pins after
withdrawal. This prediction was never on main before the test ran. Keep
the result here as local evidence, outside the calibration score.

### Stale edition with a quiet Front inbox

At 18:22 UTC version 7's newest story was 90.1 minutes old despite a
World section pin from 18:08. The public observations recorded in
k27-editor-workspace-2026-12-31.md cannot establish nomination eligibility.
On a509758a01 the only normal Front assignment comes from Beat forwarding.
An editor who already consumed that assignment may have newer, eligible
evidence and no wake. A new story without an active nomination is outside
this repair.

Failure list before implementation

- The timer mistakes a recent decision for fresh pins, follows an older
  edition past a pending export, or fires at exactly 90 minutes.
- The refresh invents a nomination, loses the predecessor, or cannot read
  and validate real active nominations through the delivered worker frame.
- A withdrawal, unchanged evidence, duplicate pass or crash closure wakes
  a second run. Another real nomination fails to open a new round.
- A refresh edits or exports a page without a Front report.

## Refresh failure list after review

- One retired pin must not prevent a review when the remaining pins are
  stale or all have retired. Retain the accepted predecessor.
- A system closure after a crash must never count as the editor answering
  a Beat nomination. A refresh cannot reopen that work.
- A refresh fault must not back off forecast settlement or the other desks.
- A genuinely transient pin failure cannot authorize a review.

## Repeated empty review scans

A stale Front with an answered nomination and no newer, eligible evidence
walks the whole inbox on every five-minute pass. This follows directly from
refreshStaleFront returning before it writes a Cast. Live cost is unknown.
No evidence ties this particular scan to an earlier production timeout.

Failure list before the red scheduling change

- The same successful empty search runs twice for an unchanged round.
- A failed search suppresses the retry, or a positive result gets reused.
- A different scope, new nomination, new answer, changed surviving pin age,
  clock reversal or newly due future revision inherits an old miss.
- A cached result creates work or survives a process restart.

## Silent refresh decisions

At 20:06 UTC staging and Paper ran af0efed05465. The health check showed
Front stale by its 90 minute test (194 minutes since the newest story).
Console summaries since 20:00 showed Research cells and no Front cell or
refresh failure. These observations cannot establish whether the sweep
reached the Front check, or which condition stopped it. An independently
observed capture ingestion timeout does not establish causality.

Failure list for diagnostics. Distinguish the cutoff, no eligible evidence,
an interrupted nomination, pending export and a committed request. A read
error must remain an error. Emit fixed categories only, with no identities,
model output, raw error messages or story content. Preserve the original
sweep, inbox, wake and publication outcomes.
