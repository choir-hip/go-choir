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
