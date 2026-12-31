---
date: 2026-12-31
title: Give Front active Beat nominations and fill short desk pages
class: orange
---
What: Front sees the latest applied slate per top-level Beat in the 256 inbox records ending at the wake. Public pages keep ranked pins first and fill open slots from the existing Front or section tail. Nested desks remain pin-only.
Why: The reported staging Front at a0b9631cebe5 showed just two Science stories after a Science wake. Front saw only that wake's nominations and the page stopped at the last pin.
Proof: Staging recovery is unproved. Check the next multi-beat decision, the first 20 Front results and cursor traversal after deployment.
Replaced: Trigger-only Front context and pin-only top-level pages. New versions retain omissions for tail exclusion. Earlier versions have no stored omission list.
Undo: Revert this change. Existing desk versions remain readable.

On a0b9631cebe5 the 16:49 UTC health check failed with Front age 90.1
minutes despite current publishing activity. Backfill uses unranked public
stories and may include items that no editor nominated. The Front brief
presents recent slates, while the validator can accept older unwithdrawn
nominations. Backfill does not prove a new editorial decision.

The initial candidate exposed omission reasons in the public bundle.
TestDeskBackfill reproduced the disclosure through GetPublicationBundleByRoute.
Keep only exclusion IDs in private version metadata. The corrected bundle,
pagination, dropped pin and living desk tests passed locally.
