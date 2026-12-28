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
