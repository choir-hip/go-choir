---
date: 2026-12-25
title: the Paper writes 32 stories at once, and a flush no longer pays for neighbours it does not read
class: orange
---
What: the Texture lane is 32 wide, was 16 (`textureLane`). The event flush asks
corpusd's ready list for the captures alone (`ready_bare`), without the nearest
neighbours and entity candidates of each.

Why: 129 opened stories waited for a writer while a turn is nine tenths model
time and 16 writers used 0.3 of a core. The neighbours of up to 100 captures took
corpusd 4 to 14 s a flush and were discarded. Record:
[the problem](../problems/paper-corroboration-reads-the-wrong-page-2026-12-24.md).

Proof: not proved live. `TestABareReadyListIsTheSameCapturesWithoutTheirNeighbours`.
Read `scripts/status-paper-throughput --boot`: `waits` and `load_ms`.

Replaced: 16 slots, a number with no measurement behind it; the full ready list
in the flush (other readers still get it).

Undo: revert the commit. An old corpusd ignores `ready_bare` and answers in full.
