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

## Third review: shared completion invariant (2026-12-26)

Found in independent review of `6e7b54978`, before landing. Three defects in the
same day in one subsystem — `clips.ts`'s shared whole-set ask (`ensureAll`,
`startWhole`, `asking`, `asked`) — are one recurring problem, not three patches:
membership kept stale rows (F1–F8), the ask flag stayed set across a failure or
let-go (F9–F12), and now waiters on one completed flight race each other to
replace it (F13–F18).

### Clustering and structural assessment

All three live in the same boundary: one shared request is represented by a
mutable global `asking` plus booleans that each caller re-reads after its own
`await`. Membership and cache lived beside the flight; `asked`/`asking` were
independent of the flight's outcome and era; after a flight settles, every
waiter independently decides whether to retry and re-reads `asking`. That is
how a waiter can see the first waiter's replacement as "someone else's ask",
return empty before it lands, or why a failure clears `asked` into a race. A
fourth local condition would keep moving the race.

Cognitive-transform portfolio:

Current uncertainty or obstacle: no local flag check makes all waiters of one
completed ask observe the same replacement while preserving starter/wait-order,
failure policy and the account boundary.

Selected transforms:

1. Name the real object — the unit is a whole-set flight with one outcome and
   at most one successor; `asking` is only the current slot, not the plan.
2. Find the load-bearing variable — per-flight `successor` and era (account
   generation plus forget epoch), not whether `asking` is nonnull at a waiter's
   resume.
3. Counterfactual/adversarial boundary — deferred replacement, terminal
   refusal/failure, `forget()`/account change, and a late older answer.

Route-changing insights:

- `asking !== null` cannot distinguish a legitimate same-generation successor
  from another era's flight or from a waiter that must not retry; each waiter
  deciding after `await` is the race.
- Deciding the successor once per completed flight and storing its promise on
  the flight makes every waiter of that flight await the same replacement,
  once; the starter keeps its existing return-on-refusal behavior.
- Classifying completion by generation, forget epoch and kept order as
  `dropped` keeps stale completions from merging, setting `asked` or starting a
  replacement.

Changed plan:

- implementation: flights carry outcome and a shared `successor`; `startWhole`
  returns `ok`, `failed`, `refused` or `dropped`; waiters join only a same-era
  flight and share one successor; same-page failure still suppresses retries.
- verifier/evidence: F13–F18 added against `6e7b54978` (F13, F14 and F17
  reproduce the defects), then pass with the existing F1–F12 and focused suites
  in Bun; no native build.
- scope: `mobile/AutoradioLab/clips.ts`, its focused tests, this record and the
  changelog.
- stopping condition: both three-caller deferred replacement cases return the
  new shelf to both waiters with exactly two fetches; terminal refusal/failure
  and forget/account cases settle as listed.

Next high-information action: add F13–F18 to `clips.test.ts` and run them
against `6e7b54978` before editing `clips.ts`.

### Fix

`WholeFlight` carries `outcome` and a single `successor` promise; `startWhole`
records generation, forget epoch and keep order and resolves `ok`, `failed`,
`refused` or `dropped` (a late answer after `forget()`, an account change or a
newer kept whole answer never merges, never retries and never sets `asked`).
On a completed flight, the first eligible waiter computes `successorFor` once:
a refusal or a failure after a return/tick cleared `asked` starts or joins one
same-era replacement, while a same-page failure stays unretried. Every waiter
of that flight awaits the same `successor` once and returns; the starter still
returns on its own outcome, and the entry checks never join another era's
`asking`.

Evidence: on `6e7b54978`, F13 and F14 fail because the second waiter settles
empty before the deferred replacement, and F17 fails because the stale waiter
sets `asked` after `forget()`. After the fix `clips.test.ts` is 66 pass, 0 fail
and the focused six-file suite is 299 pass, 0 fail (1611 expect calls); the
new F15, F16 and F18 also hold as guards for terminal refusal/failure and the
account boundary.

### Failure list

- F13 Three callers share one whole-set answer that Exact lets go: the first
  waiter starts the deferred replacement and the second waiter awaits that same
  replacement (not return empty before it); both read the new shelf; exactly
  two fetches.
- F14 Three callers share a failed whole-set answer whose `asked` was cleared
  by a retry tick: both waiters await one deferred shared replacement and read
  its shelf; exactly two fetches.
- F15 A replacement that is let go is terminal for that shared answer: all
  waiters settle empty after the second fetch, no third request until a new
  ask; a later ask still fetches because a refusal is not an answer.
- F16 A replacement that fails is terminal for that shared answer: waiters
  settle without a loop, `asked` stays set so a same-page redraw makes no
  request, and a retry tick asks again.
- F17 `forget()` during an in-flight answer drops it: waiters resolve without
  starting a replacement, nothing merges, `asked` is not set by the stale
  outcome, and a later ask fetches fresh.
- F18 An account change during an in-flight answer drops the old flight: old
  waiters resolve without joining or waiting on the new generation's flight,
  the old rows never merge, and the new ask fetches its own fresh set.

## Remaining error

Story "Hear it" rows and the programme writer's held set still sort the retained
cache by rank, so retained clips can precede fresh ones there. Not changed here.
A same-page redraw after a server failure still waits for a retry tick or a
return to the page, by design (H4); the dedicated shared Exact Web contract
proof is `mobile/AutoradioLab/shows-latest-clips.test.contract`.
