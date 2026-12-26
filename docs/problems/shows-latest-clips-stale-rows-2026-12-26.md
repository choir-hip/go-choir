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

## Second review: the ask flag held across a failure or let-go

Found in review of `dec39933e`, before landing. `ensureAll` set `asked = true`
before the request and never cleared it when the request failed or when Exact
let the answer go (`refusedHere`). `latestClips` had no return-to-page reset
like `storyClips`' `lastStory`, so coming back to Shows → Latest on the same
tick returned an empty shelf with no request. A waiting answer that shared an
in-flight request also received the let-go outcome as if it were an answer.
Separately, a whitespace-only story title stayed non-empty in the row and in
`clipAct('story')` even though Read story was hidden.

Evidence: reading `ensureAll`, `latestClips` and `parseClip` at `dec39933e`;
F9–F12 fail against that code and pass after the fix.

### Failure list

- F9 Returning to Shows Latest on the same tick reloads after a failed first ask;
  a repeated draw on the same page still makes no duplicate request.
- F10 An Exact let-go refusal is not an answer: the next ask on the same tick fetches again.
- F11 A shared ask whose starter answer was let go is retried once in the waiting answer.
- F12 A whitespace-only story title normalizes to empty, surrounding whitespace is trimmed, and the row falls back to episode metadata.

### Fix

`startWhole` returns `ok`, `failed` or `refused`; a refusal clears `asked` and
leaves the next answer to ask again, while a server failure still stays once per
page or tick (so H4's same-page redraw makes no duplicate call). A waiting answer
shares `asking`, and retries once in its own answer when the shared outcome was
refused or when its return/tick cleared `asked` and the shared ask failed. No
timer or loop is armed. `latestClips` tracks whether Shows → Latest was the page
last asked and clears `asked` on return, like a story page; `parseClip` trims
story titles.

## Remaining error

Story "Hear it" rows and the programme writer's held set still sort the retained
cache by rank, so retained clips can precede fresh ones there. Not changed here.
A same-page redraw after a server failure still waits for a retry tick or a
return to the page, by design (H4); the dedicated shared Exact Web contract
proof is `mobile/AutoradioLab/shows-latest-clips.test.contract`.
