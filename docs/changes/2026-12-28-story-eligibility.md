---
date: 2026-12-28
title: Fill story slots after checking opening eligibility
class: orange
---
What: The router now visits live documents in recency order until 60 eligible
opening casts are found or the existing scan ends. It keeps the verified
prefix on a later read failure. The store retains the original list API.
Why: An excluded opening displaced a directly matchable story even though
there was room in the request. See the Linux triplicate problem record.
Proof: TestStoryEligibilityWindow failed before the change at 60 newer
openings. Afterward it retained the original at 59 and 60 and displaced it at
61, with the mail-labelled opening absent throughout. Twelve focused tests
passed across story clustering, eligibility and request packing. No live
publication, model call, or reduction in duplicate frequency is proved.
Replaced: The live-story cutoff before opening checks. Replacement candidates
come from the already listed page. Further trajectory and opening lookups
may cost time within the existing deadline. No paging expansion for rejects.
Undo: Revert this change. No migration, write schema or historical merge.
