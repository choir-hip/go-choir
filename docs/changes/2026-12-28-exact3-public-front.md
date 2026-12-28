---
date: 2026-12-28
title: Browse the Autopaper front while listening in Exact 3
class: orange
---
What: Simplex opens the signed-out front at /exact3/paper. The list follows
the latest prepared publication order independently of the listening queue.
A story opens in the existing reader. Back returns to the front and Radio
returns to the programme. Both screens share the player.
Why: Reading a different story previously required changing the selection.
Proof: The offline Chromium fixture opens Report 14 with Report 1 paused,
checks the same audio source and time, restores focus and a 900 pixel
scroll position, reloads the front and returns to radio. The build reports
155 warnings. Live navigation, changing feeds and phone behavior remain
unproved at commit time.
Replaced: Radio-only entry to the reader in the clean client.
Undo: Revert this change and republish the prior isolated preview.
