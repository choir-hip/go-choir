---
date: 2026-12-05
title: home can start a computer that came back from a site
class: red
---
What: for a start of a computer whose placement says moving, home's controller now sends the gateway and corpusd an admission naming the target (home), and home's start for a move reserves the boot epoch the mover names or above. The placement gate is now asked before a boot epoch is reserved, and a start made by a move never resumes a memory snapshot.
Why: the first move back stopped at its last step with "realization credential unavailable"; both issuers refused an admission that named the site the computer was leaving. Home also picked a boot epoch the site had already used. Record: docs/problems/home-could-not-start-a-computer-that-came-back-2026-12-05.md.
Proof: four new tests; the two that reproduce the failure were red before the fix. Not proved on staging until a move from the site to home reaches `moved`.
Replaced: an admission built from the row's `site_id` whatever its state; a start that took only the registry's own next epoch.
Undo: revert this commit; a computer on a site then cannot come home, and stays where it is.
