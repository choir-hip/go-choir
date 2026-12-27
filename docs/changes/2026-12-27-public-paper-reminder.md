---
date: 2026-12-27
title: Dismiss the public listening reminder
class: orange
---
What: A labelled close button hides the signed-out invitation across pages until app restart, observed sign-in or explicit sign-out. Settings keeps Sign in. Lock, refusal and desktop recovery notices remain independent.
Why: Listeners need the space above the player and the corresponding scroll clearance.
Proof: Local tests check the shared contract wiring only. scripts/proofs/exact-public-reminder.mjs has not run. The contract host lacked the signed-out browser session. Browser and physical device acceptance remain unproved.
Replaced: The permanent sign-in reminder in shared Exact 2 Web and mobile.
Undo: Revert the change. No stored state changes.
