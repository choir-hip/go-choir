---
date: 2026-12-27
title: Content block sharing and retained dependency controls
class: orange
---
What: Added `internal/contentmanifest`, which writes immutable SHA-256 content blocks once and describes revisions as ordered manifests with verified bounded reads and no delete method, and `internal/retentiondeps`, which refuses logical retirement while any live dependent, unknown node, unresolved dependency or explicit hold remains and deletes no data.
Why: Revisions repeatedly copy the same content and content cannot be reclaimed safely without retained dependency accounting; unknown dependencies must retain.
Proof: Local `go test ./internal/contentmanifest ./internal/retentiondeps` passes shared-block write-once counts, missing/corrupt block and tampered manifest refusal, dependent/unknown/unresolved/hold retirement refusal, and no mutation on refusal. Not wired to Texture writes or existing retire ops and not deployed.
Replaced: Nothing runtime; additive packages; no generic deletion.
Undo: Revert the commit; packages are additive and unwired.
