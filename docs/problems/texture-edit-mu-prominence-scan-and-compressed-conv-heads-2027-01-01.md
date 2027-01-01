# Paper workers wait for historical reads during live turns

## Evidence and clustering assessment

On d48e5ca5215c, the supplied Paper profiles and console from 2027-01-01
08:25–08:32 UTC show three ways a foreground cell pays for unrelated history.

- Goroutines 324014 and 324013 showed a four-minute Texture edit lock convoy.
  The committed revision still held the lock while prominence read forecasts
  by author. The shared desk:texture author covers 3,694 stories and 30,222
  forecasts among 752,870 event headers. Fifteen goroutines waited in
  gvisorPool.admit. Cells taking 127–173 ms saw desk_go_eval waits of 56–80 s.
- Goroutine 344216 waited over four minutes for the cold world-machine
  snapshot inside captureAssignmentView while occupying a worker.
  The earlier textureCaptureTrustBudget wait had disappeared.
- The conversation_head.open.v1 validator re-derived 4,661 of 4,661 checked
  heads at 14 rows/s. SQLite treats zstd frames as invalid JSON, so every
  such head qualified. At that rate checking 182,592 heads takes over 3.5 h
  and leaves closed compressed heads on the read path.

## Belief and remaining error

The lock only needs to serialize through durable revision emission. The
forecast key already names a story, revision and horizon. Concept context
can wait for a later turn. A single decoded scan can initialize a projection
of open heads maintained at the commit boundary. The first scan still costs
a full scope read. The deployed minute-eight profile and fifteen-minute
publication count must establish whether these changes restore throughput.

## Failure list before implementation

- A refusal leaks the edit lock, a write releases before emission, or either
  post-commit callback retains it.
- Cold v1 or v2 scans all forecasts or loads a snapshot. Wrong-horizon,
  private, settled or already superseded forecasts become targets. A
  superseder outside the candidate set escapes validation. Atomic settlement
  and supersession guards disappear.
- A cold Capture view stalls or loses its assignment. Warm concepts or their
  truncation count disappear.
- Concurrent readers duplicate scans or one cancellation breaks all waiters.
  Updates race publication, rollback leaks writes, or a tombstone, retirement,
  close or workspace swap leaves stale heads.
- A compressed head vanishes, a corrupt body yields a partial result, a hit
  skips the reader gate, mutable fields alias, scopes leak, or filtering and
  order disagree with the inbox fold.
