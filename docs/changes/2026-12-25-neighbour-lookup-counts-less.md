---
date: 2026-12-25
title: a lookup of similar captures no longer counts the whole corpus first
class: orange
---
What: `CaptureNeighbours` chooses between the exact read and the index by a plain count of the scope's rows, bounded at the exact limit, in place of a count that asked the eligibility predicate of every row. Only when the index leaves a list short is the predicate's count asked, once and bounded, before those lists are read again exactly (`rereadShort`). A request whose index lists were all read again exactly now says `exact`. A scope past the exact bound only because of ineligible rows, which the sweep removes within minutes, is now answered by the index and says `approximate`.
Why: that count was 5.9 s of the 8 s a research brief has, so briefs reached the desk without their neighbours, and it was in every event flush (`docs/problems/capture-neighbours-count-the-whole-corpus-2026-12-25.md`).
Proof: not proved live. Read-only on Node B: 5,945 ms with the predicate, 93 ms without. `TestCaptureNeighboursLargeScopeIsNotCountedByEligibility`. Claim `20261225T0317Z-small-neighbour-lookups-answer-in-time`.
Replaced: the count with the eligibility predicate before every lookup.
Undo: `git revert` the landing commit; no stored data changes.
