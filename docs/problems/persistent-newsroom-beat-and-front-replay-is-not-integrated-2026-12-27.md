# Reproduce beat and front decisions outside the live newsroom

The K27 fixture at 9207ae59ae lived on a branch alongside guest history
and migration changes. Main lacked internal/newsroom, internal/editorial,
internal/frontoverlay and internal/isolatedmigration. This made a repeatable
comparison depend on unrelated changes to the running computer.

Test the offline packages together against main's existing world machine,
object graph and front ranker. Require two independent CLI invocations to
emit identical receipts. The working hypothesis is that recorded fixtures
need no production reader change. This comparison cannot establish live
editorial judgment, cold guest recovery, lower cost or a false-merge rate.
Keep the separate guest transaction and history work out of this landing.

### Receipt and restart integrity

The first standalone import asserted a world-machine removal based only
on the local citation difference. It also opened existing projection paths
and trusted archive obligations without checking their digest or replay.
Require local removal evidence without a fabricated world-machine flag,
reject reused files, and refuse both edited archives and a correctly
hashed but incomplete obligation list. The digest is not authentication.

## Refused citations and lessons during offline replay

Review of fe93a8e1c found that the replay still appended support edges
after a missing target and discarded errors from four lesson writes.
Prediction and transclusion refusals could also silently remove intended
evidence from a successful receipt. These paths all translate a failed
world-machine operation into apparent progress. Inject a missing target
at the write boundary and require the batch to return the refusal. Check
the unmodified sealed scenario still produces its pinned receipt. This
does not establish rollback of an in-memory batch or live desk behavior.

The next review identified a second refusal class. Store.Cite and
Store.Learn return nil for an identical body and ErrAlreadyExists on a
different body. Treating that conflict as success fabricated an accepted
write. Check both errors at each exercised boundary. After a batch has
started mutating, refuse retry and withhold sealed receipts and archives
on failure. Preflight validation should leave the engine usable.
