---
date: 2026-12-30
title: Store B checks capture labels when admitting and serving public events
class: red
---
What: Check every source capture against Store B's strict label parser at
admission and read time. Require public policies for linked stories and
honor any policy attached to a capture.

Why: The publication writer adds has_policy to versions. Ordinary Paper
captures carry provenance in metadata and have no such edge, so the old
join rejected their events.

Proof: TestEventProjection reproduced HTTP 400 before the fix and passed
locally afterward, including public capture admission, read-time revocation,
ambiguous and private labels, missing and replaced evidence, overlapping IDs
and dangling policies. TestPublicEventsReadOnly passed separately for the
proxy relay. End-to-end Paper export and public retrieval remain unproved
on staging.

Replaced: One mandatory policy join for both kinds of evidence.

Undo: Revert this change to restore the mandatory join. Events backed by
ordinary captures will disappear from reads until the verifier is restored.
