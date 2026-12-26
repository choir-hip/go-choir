# Latest Clips keeps clips a newer answer dropped (2026-12-26)

Standing: governing | kind: happened | settled-by: the Latest Clips cases in `mobile/AutoradioLab/clips.test.ts` passing, then the lead's deployed or device check

## Problem

Found in review of `b7d14c378`, before landing. Latest Clips is built from the
whole in-memory clip cache (`byID`) sorted by rank. The cache deliberately keeps
clips a newer answer omits, and clips from show and story-route fetches, so that
rows already shown can still play. A kept row also keeps its old, lower rank, so
it sorts ahead of every clip in the newer answer. Once the front rotates, the
twelve-row shelf can stay full of clips the server no longer lists.

A second finding: Read story was offered on any row with a story title, including
one whose route is missing or is not a public `/pub/` route, where the tap does
nothing.

## Evidence

By reading `latestClips`, `merge` and `clips.contract` at `b7d14c378`; the new
cases fail against that code.

## Failure list

- F1 A clip omitted by a newer successful whole answer stays on the shelf.
- F2 Rotation past twelve rows: old rows crowd out new ones, or the server's order is lost.
- F3 A show or story-route fetch (a partial answer) adds a clip to the shelf or reorders it.
- F4 A successful empty answer leaves the old rows.
- F5 A failed or malformed answer empties or changes the shelf.
- F6 Sign-out or account change keeps the old membership, or a late answer (even one sent before `forget()` in the same account generation) restores it.
- F7 An older whole request that lands after a newer one overwrites the newer membership, order or cached rows.
- F8 Read story is offered without both a public story route and a title.

## Fix

Latest Clips holds its own ordered id list, replaced only by a successful whole
answer sent after the last kept one and after `forget()`. A whole answer older
than that is ignored whole, so it neither reorders the shelf nor overwrites
fresher cache rows; show, route and remembered clips still fill the `byID`
cache without joining or reordering the shelf. A row carries `readStory`, and
the contract gates the button on it.

## Remaining error

Story "Hear it" rows and the programme writer's held set still sort the retained
cache by rank, so retained clips can precede fresh ones there. Not changed here.
