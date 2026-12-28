---
date: 2026-12-28
title: Measure how far back similar front stories appear
class: yellow
---
What: Replay headline and dek BM25 against earlier public rows and save
the ranks and time-order gaps for 34 labelled pairs.
Why: The Linux triplicate raised the question of whether older stories
could reach the editor when recent rows crowd them out.
Proof: The replay output matched the saved JSON byte for byte. Thirteen
repeat pairs beyond 60 positions ranked in the first three. All three
distinct pairs ranked in the first six. See the
[limitations and command](../problems/autopaper-linux-75-triplicate-2026-12-27.md).
Replaced: A manual comparison without candidate ranks. No production
ranking, merge, provider or publication behavior changed.
Undo: Revert the diagnostic and its observation record, retaining the
settled calibration claim.
