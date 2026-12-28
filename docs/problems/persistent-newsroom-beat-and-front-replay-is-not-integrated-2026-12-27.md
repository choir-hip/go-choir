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

### Offline identity and reproducibility, December 28

CI 52322553635 refused nine literal desk-name matches in fixture keys,
obligations and the scenario JSON tag. Its race job also emitted a different
receipt hash (8aa565ff… vs 92e4faf7… locally). Repeating the race test under
UTC on arm64 retained the local digest. Separate fixture actor identity from
privilege lookup, keep existing record IDs, and compare architectures before
changing any expectation. Failure cases include drift between obligation
creation and closure, a changed fixture digest on one host, and silent
acceptance of a changed receipt. No production desk or gate change.

The amd64 binary on the same Mac reproduced the CI hash exactly. The only
non-digest diff was Geography trust low, 0.9434455345683107 against
0.9434455345683108. SourceTrust uses math.Exp for the estimate and bounds.
Fourteen significant digits in the offline receipt yielded byte-identical
results for this fixture. Other values near rounding boundaries remain
unproved. Other world-machine writes (Call, Arrive, OpenOutcomeEvent and
PutEntity) still need conflict review before any activation.

Review of 0c5a18b6a1 identified two identity defects. The fixture actor
still matched the registered desk, and omitting empty lists changed the
meaning of v1 digests. Treat these as one format boundary. Require distinct
fixture evidence, an independent immutable obligation kind, an explicit
fixture list even when empty and refusal of old archives. Regenerate from
the source scenario rather than rewriting a sealed archive.

The v2 review exposed one remaining input ambiguity. Omitted or null
inquiries and an empty array mean the same thing to the executor but the
first two encoded as null. Require identical normalized scenario bytes for
all three forms at the loader boundary, including programmatic normalization.

### Stored evidence conflicts beyond citations

The same error handling pattern affects desk registration, capture arrival,
outcome creation, backing attachment and both event calls. The store accepts
identical entities, sources and events without error. A conflict means their
bodies disagree. Attach refuses every occupied slot. The engine has already
handled duplicate deliveries before reaching that operation. Treat these as
one boundary. Expect seeded conflicting bodies or an occupied backing to
prevent any receipt, archive or subsequent batch. Require clean identical
source and event writes to remain usable. This covers the disposable replay
engine only, without a claim about transactional rollback or live desks.

### Shared helper reuse is a separate receipt risk

The five seeded cases above cover direct calls only. RecordStoryProminenceForecasts
can return the requested events after a conflicting Call. RegisterNewsroomStory
and RecordFrontTeachingScore can return an existing entity or score. Publication
then projects the requested forecasts and edition scoring records the requested
value. A prior record can differ. Check the stored forecast, the stable story
identity across revisions and the actual score against the intended evidence
before sealing. A later revision legitimately reuses the original story creation
time, so a blanket byte comparison of proposed story entities would be wrong.
These shared helpers also serve other callers. Keep offline enforcement in
the replay until their independent contracts have been examined.

Preloading a story under the wrong parent, an altered prominence event
and a teaching score with different notes reproduced three silent successes.
The disposable single-writer replay can refuse occupied first-write IDs
before invoking the helpers. Later revisions reuse the story it registered.
This reasoning does not extend to concurrent stores.
