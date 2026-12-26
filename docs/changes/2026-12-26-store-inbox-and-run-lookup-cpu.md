---
date: 2026-12-26
title: open conversation head index and early-stop resident run lookup
class: orange
---
What: `openConversationHeads` (the run-end check's `OpenRoundsAddressedTo`, `OpenRoundsCastBy` and the crash boot's `OpenConversationHeads`) is answered from an in-memory index of open heads (`internal/store/conversation_head_index.go`) instead of scanning every `choir.conversation_head` of the owner. An owner's heads are loaded once; each committed or attempted write of a head notes its id (`objectgraph.KindWatch`: `PutObject`, `PutBatch*`, `DeleteObject`; `finalizeBatch` for the tape's projector; the vocabulary migration notes all); the next read reads the noted heads again by id, so the database says what they are. `Close` and `Reopen` drop the index. `latestLifecycleRunByAgent` walks the primary store's run headers newest first and stops at the first run of the agent (`SQLStore.FindObjectByKindOwnerWhere`), and decodes only `agent_id` from each header's metadata. No schema or tape change; `ListObjectsByKindOwnerWhere` is unchanged.

Why: in the live Paper VM's `boot46-78e4cb744-cpu.pb.gz` the two reads were 0.98 s (21.78%) and 0.28 s (6.22%) of 4.50 s of CPU samples, 28% together.

Proof: Go benchmarks, old read (the test oracle, a copy of the old code) and new read in one run, Apple M1, medians of 5 at load average about 75:

| read | store | before | after |
| --- | --- | --- | --- |
| open heads | 5,000 closed + 5 open | 121 ms, 19.1 MB, 290,000 allocs | 55 µs, 4.8 KB, 60 allocs |
| resident run, newest matches | 5,000 other agents + 1 | 85 ms, 13.3 MB, 349,894 allocs | 175 µs, 6.7 KB, 141 allocs |
| resident run, none | same | 75 ms, 13.3 MB, 349,856 allocs | 73 ms, 14.3 MB, 344,856 allocs |

`-race` tests compare both reads with the old code over direct, tape-bound, projected, tombstone, delete, refused, reopened and migrated writes and concurrent readers. Not proved on staging: claim 20261226T0510Z-wave-p5b-store-cuts-inbox-and-run-cpu. Not improved: a lookup that finds no run still reads every header up to the 8,192 cap (about 1 MB more allocation per 5,000 headers than before).

Replaced: a full header scan of the owner's conversation heads on every ended run, and a full run-header decode plus every matching body per resident lookup. One behavior difference: the lookup no longer reads rows older than the run it returns, so bad metadata or a missing body on an older run no longer fails it.

Undo: `git revert`; nothing persisted changes.
