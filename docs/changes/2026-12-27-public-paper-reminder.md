---
date: 2026-12-27
title: Dismiss the public listening reminder
class: orange
---
What: A labelled close button hides the signed-out invitation across pages until app restart, observed sign-in or explicit sign-out. Settings keeps Sign in. Lock, refusal and desktop recovery notices remain independent.
Why: Listeners need the space above the player and the corresponding scroll clearance.
Proof: All 241 focused tests passed on rerun after a desktop sync timeout. Lane CI 52161654910 passed. Exact Web artifact 52161654923 at 72a02bdc54 matched the live plan byte for byte. scripts/proofs/exact-public-reminder.mjs passed at 390 and 1440 pixels on choir.news, covering the accessible name, target size, dismissal, launcher return and reload. Paper health passed. Physical devices and implicit session loss remain unproved.
Replaced: The permanent sign-in reminder in shared Exact 2 Web and mobile.
Undo: Revert the change. No stored state changes.
