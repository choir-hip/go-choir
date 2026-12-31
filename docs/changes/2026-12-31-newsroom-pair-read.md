---
date: 2026-12-31
title: Read the host and editor conversation by key when assigning a story
class: red
---
What: Preparing a newsroom or Capture Cast reads the one persisted
conversation head for its host and recipient. It checks both parties and
direction before considering a wake or orphan closure. A failed read and
a failed active-run check have distinct error context.

Why: Seven newsroom assignments timed out in header reads while the live
Front was stale. This removes one owner-wide scan. The run lookup can
also scan headers, and the log did not distinguish the two.

Replaced: OpenRoundsAddressedTo plus a caster filter for this known pair.
General round enumeration, commit validation, replay and cursor rules stay
in place. The change cannot recover earlier failed assignments.

Proof: TestOpenRoundBetween compares the directed lookup with the record
fold and checks missing, closed, reverse and foreign pairs and cancellation.
TestNewsroomRoundRecovery covers unread re-wakes, replay and reclaim.
No deployed timing or editorial recovery is established here.

Undo: Revert the change. There is no persisted format change.
