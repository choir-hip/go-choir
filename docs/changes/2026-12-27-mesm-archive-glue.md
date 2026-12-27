---
date: 2026-12-27
title: Verify the generated Mesm runtime in the iOS archive
class: yellow
---
What: Staging and archive verification share one offline Bun bundle builder. The checker compares the extracted sibling glue with an independent rebuild from the verified publisher assets and release adapter.
Why: A nonempty replacement runtime passed the previous check.
Proof: S4 reproduced the failure. The S4b test with MESM_RESOURCE_ROOT pointing to real staged assets passed 14 assertions with fixture signing tools. It accepted the original and rejected single-byte changes to glue and Miles weights. Actual distribution signing and device playback remain open.
Replaced: A presence and length check accepting unrelated locations.
Undo: Revert the checker, staging helper and fixture changes together.
