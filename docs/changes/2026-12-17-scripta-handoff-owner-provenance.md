---
date: 2026-12-17
title: Scripta corpus handoff accepts distinct Scripta provenance and linked Choir owner
class: red
---
What: The consent-gated Scripta corpus receiver validates `consent.granted_by` against the authenticated Choir owner and accepts the Scripta document owner in `metadata.provenance.user_id` as its own non-empty identifier rather than requiring both ids to be the same.
Why: Scripta links a Scripta account to a Choir account; the Scripta account id and Choir owner id are different. Requiring equality rejected every real linked-account handoff with 400 even when consent, content hash and provenance were valid.
Proof: Local `go test ./internal/platform -run TestScriptaCorpusHandoffPublishesAndIndexesForRetrieval -count=1` passes with distinct owner/scripta provenance plus invalid provenance refusal cases; live staging probe will verify the linked handoff after deploy.
Replaced: The equality check `metadata.provenance.user_id == ownerID`.
Undo: Revert; this restores the cross-account rejection.
