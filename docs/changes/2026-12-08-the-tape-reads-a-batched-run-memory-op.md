---
date: 2026-12-08
title: the tape reads a batched run-memory op before anything writes one
class: red
---
What: a new tape op kind, `run_memory_entries_recorded` (`computerevent.ProjectionOpRunMemoryEntries`, body `{"entries":[...]}`, 1 to 32 entries of one run), is read by every part that reads a tape: `Validate` accepts it and bounds it (`DecodeRunMemoryEntries`), the projector applies each entry exactly as the single-entry op does (`projectRunMemoryEntryRow`, same create-or-equal-or-mismatch rule, all entries of the op in the batch's one transaction), group commit treats it like the single-entry kind, and the counters count it as one op in the `run_memory` family and each entry by kind (`run_memory_ops_by_kind` still counts entries). Nothing writes it yet: the store's writer still emits one single-entry op per entry. This is the reader-first landing the batch version fence needs (`ProjectionBatchV3`'s precedent in `projection_batch.go`: the reader ships first).
Why: a binary that does not know a kind refuses the batch at `Validate`, replay turns that into a fatal error, and the guest dies at boot (snapshot restore, `RecoverPrepared`, fork or candidate replay, rematerialize). So the writer (next landing, station W1 of the Autopaper-at-scale mission) must not deploy until this reader is on every build that can replay the tape.
Proof: store and computerevent tests: a rebuild from the tape across both forms equals the live store; a batch whose entry k mismatches leaves no earlier entry of it; retire removes a run written in the batched form; counters; group commit. Not proved on a deployed computer.
Replaced: nothing; adds a reader.
Undo: revert the commit. Safe while nothing has written the new kind. Once the writer landing has run on any computer, reverting only this commit leaves that computer's tape unreadable: revert the writer first and wait until no tape holds the kind, or keep this reader.
