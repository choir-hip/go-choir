# K27 N1a — reading across requests

At f6e1343788, commitRecordsRoute advances one cursor through a shown
window. closeRoundsOfEndedRun can then close unrelated Research conversations
and the orphan check treats a read host Cast as abandoned. stepConversation
groups consecutive Capture measurements under one host round, so one final
can discharge both. These are code paths, not a diagnosis of a live omission.

Failure list before implementation

- Answer host first or peer first. The other Cast disappears, is reclaimed,
  or loses its original labels when the next turn reads behind the cursor.
- Answer the second Capture measurement first. The first disappears, a
  duplicate closes it, or the cached head disagrees with a tape rebuild.
- A rejected reply consumes work, a closed request returns after restart,
  or a turn making no progress schedules itself again.

Belief — open obligations must be reconstructed separately from read progress.
Remaining error — isolated fixtures cannot establish deployed wake delivery.

## Evidence and red change

Unscored local observation (not precommitted to main). On the unchanged runtime,
`nix develop -c go test ./internal/agentcore -run '^TestAccountableInbox' -count=1`
returned `pending=[]` for host first, peer first and Capture second first.
The crash fixture returned `closed work wakes`. The first Capture fixture
omitted a required proposal and was corrected before counting outcomes.

Conjecture delta — a conversation head can carry outstanding Cast IDs and
original sequences as an atomic projection. The read mark alone cannot.
Protected surfaces are inbox records, conversation head folding, cursor
checks, reply binding and wake eligibility. Evidence is local reducer,
store and host integration, with no deployed acceptance claim.
Heresy delta — one Capture final settles its pinned measurement. The round
may remain open. A successful reply preserves unanswered siblings. An empty mailbox
alone cannot dispose of requests. No authority, restart marker or publication rule changes.
Rollback after draining open groups by reverting this change. A prior binary
cannot interpret partial Capture settlement. An ended subbeat turn without progress owes a system disposition
unless a peer or restart continuation still holds the work. Only new arrivals rearm a no-progress turn.

The expanded focused rerun passed 54 top-level tests across all three packages.
The fixture checks a read cursor of two, one retained Cast, original labels,
one follow-up dispatch, no restart-park dispatch, rejection of duplicate answers,
and agreement with VerifyInboxHeads before and after the remaining reply.

```sh
nix develop -c go test ./internal/agentcore ./internal/store ./internal/types -run 'Test(AccountableInbox|AssignSubbeat|Subbeat|CaptureLearning|Inbox|OpenRounds|CrashBootClosesOpenRoundsOnce|RecordsRecheckAfterTurn|RecipientRunEnd|FinalReportRacing|RunReadingCast|OrdinaryRunEnd|CellMarksRead|CommitInboxRecordsBatch)' -count=1 -v
```

## Review failure list

A no-progress failure, completion or ordinary park can leave the host blocked
after the cursor moves or before the desk reads. A blanket fix could close
a host waiting for a peer, discard a sibling after progress, or close a
planned restart. One legacy head with no recoverable Cast can prevent both
crash enumeration and the closure write. A partial Capture round can look
closed to an older reader. Check these separately before rollback.

On the cherry-picked code, TestAccountableInboxNonreply found no host
report or wake for failed, completed and passivated turns. The host in
TestAccountableInboxPeerWait stayed open after the peer finished and the
next turn ended. TestInboxLegacyCrashMixedHeads returned zero heads and
a pending recovery error for science instead of enumerating four rounds.
These are unscored local observations. No live incident is inferred.

The repair uses the existing run-end system Report and caster dispatch.
Only an actual ended turn can make this disposition. Progress preserves
siblings, and a peer request holds its own parent assignment. Crash boot
needs only the head to terminate a round. Pending recovery remains scoped
to readers and writes that need the index. A missing original Cast still
fails a scoped read and remains a data integrity problem after closure.

The rollback SQL in the change entry returned 1, 0, 1, 1, 1 on synthetic
SQLite rows for partial, drained, legacy open, closed with pending IDs and
missing body respectively. No guest was queried.

## Integration with newsroom recovery

On e444690436 plus 0980d82786, TestNewsroomRoundRecovery/capture:capture
observed zero unread nudges instead of two. The fifth assignment correctly
joined round one, contradicting the old test's expectation of round two.
Both source revisions bypassed preparation entirely for Capture. Keep the
unread nudge, skip only orphan reclamation, and require all five distinct
measurements to remain pending across cursor movement and replay. Local
dispatch observations cannot prove deployed delivery.

## N1a review failure list

The reducer skips replay receipts and checks the live round before replay.
After a lost acknowledgement, an empty answer map can therefore turn an
answer into a run closure or lose the sibling wake. A different run must
never inherit that answer. A restart park with a recorded answer can
dispatch early. Skipping the closed-round scan for subbeats also strands
legacy unread Casts. Test each case and check mixed heads through crash
boot and both accountable desks through marker consumption, park and resume.
These local checks cannot establish deployed delivery.
