# Node B disk: what is growing, why the paper cannot snapshot, and the ways to relieve it

Standing: governing | kind: happened | settled-by: read-only measurements of 2026-12-05 on Node B; corrected below where the lead measured otherwise the same day

**Corrections by the lead, 2026-12-05 07:20 UTC (measured with `compsize`, which reads real on-disk extents; `du` and `filefrag` on btrfs do not show compression or pinned extents):**

- Section 3 and "Ruled out by measurement" say sealed tape segments cannot shrink. They can: 83 GiB of the paper's 110 GiB of segments were stored uncompressed, and they compress to about 78% under the filesystem's own zstd when it is forced. Done the same day, verified by hash: see docs/problems/node-b-stored-its-tape-uncompressed-and-images-pin-dead-extents-2026-12-05.md.
- Section 4's table says the paper's host image "tracks the guest's used space (81 GiB)". On disk it occupies 123 GiB for 80 GiB referenced: overwritten parts of old extents stay pinned. A defragment returns about 43 GiB and was not run on the paper.
- Section 5's answer ("one, small and unproven") is therefore wrong: about 40 GiB was returned without a deploy, a deletion or a weaker guard, and about 43 GiB more is available the same way.
- The options table stands otherwise. Free space after the corrections above was 84 GiB.

Read-only investigation, 2026-12-05, about 06:45 UTC. Tags: [M] measured (command or file named), [C] read from code (path named), [I] inferred (reasoning shown), [?] could not determine.
Repo read: the lane mh-stack-c2 (main plus one unlanded change, f59f9fd86). Host read: node-b, reading commands only.

Disclosure: to compute chunk sharing I piped a SELECT through awk on node-b and, in two early attempts, wrote then deleted small scratch files in /tmp and /dev/shm there (a few MB, removed). Nothing else was written, started, stopped or deleted. I did not call any computer's route (see section 1).

## Summary

1. The paper's store is 80.1 GB (74.6 GiB) [M], a SQLite file kept forever: nothing in it is ever superseded, tombstoned or deleted. It grew from 43.8 GiB (11-13) to 51.6 (11-23) to 74.6 (12-05) [M], and the last four and a half hours of the paper's console show +0.625 GB, which is about 3.1 GiB a day [M, short window]. The growth is the store itself. It is accelerating, not steady at 2 GiB.
2. The paper has not completed a snapshot since 2026-11-26 16:41 UTC [M]. Its newest snapshot is at event 14,492,539; the tape head is 16,143,792 [M], a tail of 1.65 million events against a recovery bound of 720,000 [C]. So a lost-disk rebuild of the paper from tape plus snapshot is refused today [I from C]. The only current off-host protection of the paper is the nightly copy of its data image [C, M].
3. No existing code can snapshot this store. The producer needs the store's size free on the guest volume for a scratch copy, 82 GB against 43.8 GB free [M, C]. Even with a bigger image it would write an 80 GB scratch copy on Node B's host disk, which has 46 GiB free [I]. The one-pass capture (S3) that removes the scratch copy sits unmerged on a branch [M].
4. The nightly backup will probably be refused tomorrow, earlier than three days: its disk guard needs 45 GiB free at start (`nix/node-b.nix` minFreeGiB = 45, `scripts/off-host-backup.sh` disk_guard) [C, M], free is 45.9 GiB now, and 02:40 is about 20 hours away at 6 GiB a day [I].
5. Nothing relieves the disk by a large amount without a deploy, a deletion or a weakened guard. The one exception is a btrfs metadata rebalance, which I estimate returns 4 to 8 GiB and is unproven [I].

## 1. What the paper's 80 GB store is made of

Last measurement by kind: `docs/evidence/store-composition-paper-2026-11-23.md` (read from the repo; the run took 17 minutes on 2026-11-23, 51.6 GiB file). There is no later measurement. I did not call the observability route (`?store_composition=1`, `?data_volume=detail`): the handler in `internal/agentcore/api.go` (about lines 1120 to 1160) reads only, but the same handler also runs the store-tables reading and goroutine counters on a store whose console shows 570 `store_stalled` lines in the retained ~5 hours [M], and I did not want to add load or use host credentials. So the by-kind picture below is 12 days old.

At 11-23 [from the evidence file]:

| Part | GiB | Share of 51.6 |
| --- | ---: | ---: |
| object bodies (og_bodies, 8.18 M rows) | 16.04 | 31% |
| run memory (3.67 M rows, 6.91 of it messages; 2.19 older than a week) | 7.46 | 14% |
| object headers (og_objects) | 5.72 | 11% |
| other tables | about 1.0 | 2% |
| indexes, page overhead, free pages (not divided) | 21.4 | 41% |

By object kind: choir.event 5.51 GiB (2.99 M objects), source_ref 2.60, texture_revision 2.02 (each revision a full copy), commitment_record 1.90, lifecycle_command 1.82, run 1.42, inbox_command 1.06. Superseded 0, tombstoned 0, duplicates 0.26 GiB at most. The record's own conclusion: the store grows because every record of every run is kept forever.

What grows: no per-table growth reading exists after 11-23, so which table takes the daily 2 to 3 GiB is [?]. What I can say:

- The store size (page count times page size, `internal/agentcore/snapshot_producer.go` StoreBytes comment, about line 215) went 79,496,101,888 bytes at 02:10 to 80,121,397,248 at 06:40 on 12-05 [M, paper console lines "snapshot refused"], and the guest volume's free space fell by the same amount (44.50 to 43.85 GB) [M]. So the volume growth is the store, not the 12.6 GiB of other things on the volume.
- The host-side image grew from 75 GiB (12-03 02:00, `docs/problems/node-b-disk-below-the-deploy-floor-2026-12-03.md`) to 81 GiB (`du` of the vm dir today) [M], about 2.7 a day, in line with the 2.8 you measured.
- Growth tracks the event rate: about 196,000 events a day (head 13,976,609 at 11-24 05:18 to 16,143,792 at 12-05 06:44) [M, control DB]. Of the 11-23 composition, event-derived objects and run memory are the biggest kinds [I].
- Whether the free list is large is [?]: no "compact copy: not needed, N of M pages free" line is in the retained console (0 matches). A freelist compaction needs 1.2 times the live size free on the guest volume (`internal/store/compact.go` compactSpaceFactor = 1.2, about line 54), roughly 96 GB against 43.8 GB free, so it cannot run on the paper anyway [C, M]. Deleting rows from the store would not shrink the file or the host image; it would only stop growth until the freed pages are used [I from C].

Mission stations (`docs/definitions/choir-storage-efficiency-2026-11-22.md`, its `closed_note`, 2026-12-01, checked against `git log`):

| Station | Status | Evidence |
| --- | --- | --- |
| S0 store measured by kind | landed, run on the paper | 0f4421aae, `internal/storecomposition`, evidence file above |
| S1 layout trigger deleted | landed | 06c49c1b8 |
| S2 reader for the page-digest record (v2) | landed (reader only; nothing writes v2) | 9e3e2060f; system-map section 3 says no capture writes it |
| S3 capture in one pass, no scratch copy | not landed | branch `origin/lane/snapshot-capture-s3`, 13 commits not on main [M]; the code on main still takes the scratch copy |
| S4 restore inside budgets | not built | doc |
| S5 deploy floor from real growth | not built | doc; the floor was lowered by hand to 50 GiB on 12-03 (4e5c4f625) instead |
| S6 what leaves the store | design only, nothing built | doc |
| S7 host leftovers (receipt table rewrite) | not done | the owner's 11-24 ruling: revisit when free disk is under 100 GiB, which is true now |
| S8 shared snapshot chunks | not built | doc |
| S9 tape payload bytes | design only | doc |
| S10 leftovers report | landed (88448bf70 and the datavolume package); collector not built | git log, doc |
| S11 sweep of removed computers' tape | landed as a command (884df9328, 1fb0bd468, a2a0fc592, aae777bd6); not shown applied | git log; the tape dirs of non-active computers are still on the host [M] |

The route that reports by kind did land, as the background reading behind `?store_composition=start` and `=1` (the `lane/store-land` the 11-22 record names is 0f4421aae). The doc says its raw report is not kept in the repo; whether the paper still holds the 11-23 report in memory is [?] (the guest has restarted since: boot at 12-03 17:45).

## 2. The paper's last snapshot, and the refusal

- Snapshot records live in the control database table computer_snapshot_roots (`internal/platform/snapshot_roots.go`), not in the file-cas-roots directory. The files in `platform-artifacts/sha256/file-cas-roots/computer-1355…/` are the paper's workspace file roots (paths such as `Source/platform/.git/...`), one every 15 minutes, 682 files, 1.1 GB; their newest is 12-05 06:32 [M]. They are not snapshots and say nothing about the store snapshot. This is what your brief suggested I read; the right evidence is the database.
- Paper's roots [M, `sudo -u postgres psql -d control`, select of id, head, time only]:

| Created (UTC) | Store head | Unique chunks on disk (GiB) | Shared with other roots |
| --- | ---: | ---: | --- |
| 11-21 12:00 | 13,454,127 | 7.79 | none |
| 11-24 05:18 | 13,976,609 | 4.63 | |
| 11-25 10:16 | 14,235,820 | 4.60 | |
| 11-26 02:09 | 14,328,351 | 4.79 | |
| 11-26 16:41 | 14,492,539 | 5.61 | |

Shared between two roots 0.41 GiB, three 0.58, four 2.36; total 30.8 GiB of the 31.2 GiB in `file-cas-chunks/computer-1355…` (61,018 files) [M]. Sizes are the real on-disk size of each chunk file.
- Last completed snapshot: 2026-11-26 16:41:17 UTC [M]. Nothing since, nine days.
- Since when refused: the retained console logs start at 02:10 on 12-05 (the guest booted 12-03 17:45; five rotating files of about 1 MB each cover 02:10 to 06:40) and every 10 minutes in them is the refusal. 27 lines from 02:10 on [M]. The host journal holds no snapshot lines [M, journalctl grep returned nothing]. When it began is not in any retained log [?]. My estimate [I]: with other data on the volume of about 13.5 GB (volume 137.4 GB, used 93.6 GB, store 80.1 GB), the refusal starts when the store passes about 61 GB, which at 11-23's 55.4 GB and about 2 GB a day happens on 11-26 to 11-28. That fits the last root on 11-26 16:41, the next due capture being the first refused.
- The code that refuses: `internal/agentcore/snapshot_producer.go`, in the attempt function, about lines 566 to 583: `need := uint64(storeBytes) + snapshotFreeFloor` with a 2 GiB floor, and "One rule for every kind of capture: every capture copies." The scratch copy is in `internal/snapshot/snapshot.go`. The guest checks its own data volume (128 GiB image, 43.8 GB free), not the host.
- Can any existing path snapshot a store larger than half its volume? No [C]. Every capture copies; the only switch is `CHOIR_SNAPSHOT_DISABLE=1`, an emergency off (it stops snapshots, it does not make one). The S3 branch (`origin/lane/snapshot-capture-s3`) is the code that would, by streaming inside one read transaction; it is not on main.
- Arithmetic [I]: the paper's volume V=137.4 GB, other data O about 13.5 GB. A capture needs 2S + 2.1 <= V - O, so S <= about 60.9 GB. A 128 GiB image holds a snapshot-able store only up to about 61 GB. To snapshot today's 80.1 GB with the current code the image would have to be at least 176 GB, plus 4 GB more for each day of growth, and the 80 GB scratch file would then be written on Node B's host disk, which has 46 GiB free. So enlarging the image does not work on Node B.

What a missing snapshot costs [C, M, I]:

- A retained, intact store resumes from its own head (`internal/recoveryplan/recovery_plan.go` PlanRecovery: local at or above watermark, then resume), so normal boots, refreshes and deploys are not affected.
- A lost disk, an in-place rematerialize or a restore to an earlier head needs a snapshot base with a tail under 720,000 events (`MaxRecoveryTailEvents`). The newest base is 1,651,253 events behind; the bound was passed after about 3.7 days at 196,000 a day, so about 11-30 [I]. Since then, rebuilding the paper onto an empty disk is refused ("publish a fresher base"), with no fallback to replay from genesis [C].
- The paper has no rows in control.computer_checkpoints [M], so no checkpoint restore depends on a base for it; the roots matter only to rebuild and rematerialize.
- What does protect it today: the nightly off-host backup includes the paper's data image by name (`nix/node-b.nix` imageComputers) via a reflink clone [C]; the last run was 12-05 02:43, result ok, verified subset 10/10 on 12-03 [M, status.json]. That copy is the real recovery path now, and it is exactly what stops working if the backup is refused for disk.

## 3. The paper's tape

- `platform-artifacts/tape-seg/computer-1355…`: 111 GiB (`du`, and equal by `--apparent-size`) in 2,502 .seg files plus 2,501 .idx files [M]. All but the newest are sealed (2,501 indexes for 2,502 segments); the open one is seg-00002502. Segments are 64 MiB at rotation (a few smaller ones, e.g. seg 2300 is 1.8 MB); the .idx files total 2.9 GB [M].
- Composition (from the 11-22 record, `docs/definitions/choir-storage-efficiency-2026-11-22.md` S9; not re-measured): at 91 GiB, 69% sealed payloads (ciphertext), 20% receipts, 12% events; 13.81 of 13.9 million events are projection batches; nothing retires tape by time.
- Already compacted? The byte-for-byte rewrite of sealed segments (`internal/tapestore/compact.go`, rule F of docs/design/small-object-storage-2026-10-31.md, run at seal time by `StartSealCompaction`, and `cmd/taperepack compact` as a backfill) removes btrfs extent bookends, not size. Sampled segments 500, 1500, 2400 have allocated equal to size [M], so the rewrite has run; seg 2500 is 69,994,690 bytes. It cannot shrink them: sealed payloads are ciphertext and `filefrag` shows 0 compressed extents in a sampled segment [M]. So compaction is done and there is nothing left to gain from it.
- Sealed: yes, 2,501 of 2,502 [M]. Archivable: no code archives or moves sealed segments. The tape sweep (`internal/platform/tape_sweep.go`, archives to `tape-sweep-archive`, 54,246 entries from 11-13 [M]) archives only orphans and destroyed computers' tape before deleting. `cmd/taperepack` copies legacy per-digest files into segments and deletes the legacy ones; `compact` is above. There is no repack that merges, re-chunks or drops records of a living computer, and nothing offloads to another host [C: grep of tape-seg, tapeseg, taperepack, tape-sweep-archive under internal/ and cmd/].
- Read at runtime: yes, sealed segments are read by the platform's `tapestore.Reader` for: serving event and payload artifacts to guests (`internal/platform/event_artifacts.go`, used by replay and rebuild), event replay (`event_replay.go`), checkpoint verification (`checkpoints.go`), clean rebase (`clean_rebase.go`), the append path's duplicate check (`tape_segments_write.go:223`, `ReadSegment` before writing), bundle export/import, and the ledger witness walk [C]. The Reader keeps every sealed index validated in memory; segment bodies are read by offset on demand.
- The design says the tape stays at the home (Node B): `docs/design/multi-host-2026-12-02.md` line 281, "Tape, receipts, heads, ... sealed snapshots, file store: no move, they are at the home already". Moving a computer moves its disk image only.
- A directory-level network mount of the paper's tape directory is not an offload: the appender fsyncs every append into the open segment in that directory, and the appender refuses a non-plain directory or a symlinked segment (`internal/tapestore/appender.go` requirePlainDir, openRegular at about 558 to 580). Not tested.
- Growth: +1.9 GiB a day (your measure); at 196,000 events a day that is about 10 KB an event [I].

## 4. Relief options

Current state [M]: free 45.89 GiB (btrfs: data chunks 453.01 allocated, 409.41 used, unallocated 2.29; metadata 10.00 allocated, 5.15 used, DUP). A deploy needs about 55 GiB: the 50 GiB floor plus about 5 for the host build that happens before the check [`docs/problems/node-b-disk-below-the-deploy-floor-2026-12-03.md`], so about 9 GiB must come back before a deploy can pass. "Holds" is GiB divided by 6 a day, counted from the time it is applied; it does not buy time on the paper's snapshot.

| # | Option | GiB freed on Node B | Code exists today? | Needs a deploy to Node B? | Destroys what? | Who decides | Holds (at 6 GiB/day) |
| --- | --- | ---: | --- | --- | --- | --- | --- |
| 1 | btrfs metadata rebalance (`btrfs balance start -musage=..`) to return slack metadata chunks | 4 to 8, [I] | A host command, no repo code | No | Nothing. Needs at least 2 GiB logical metadata slack kept; it is a heavy IO operation on a 91% full disk | Operator; not a deletion or a guard change | about 1 day |
| 2 | Run the already-approved sweep of removed computers' tape and chunks (S11) | up to about 9 [I]: non-paper tape other than the two big living ones is about 7.7 GiB, their chunk dirs about 1.4 | Yes, landed (884df9328 .. aae777bd6); not shown applied | Only if the deployed build lacks it (staging serves d8370c71f, which contains it) [M] | The removed computers' tape and snapshot chunks, irreversible (black) | Owner said yes 2026-11-24 ("yes, delete tape of deleted computer"); the lead's own constraint is a dry-run list of ids first. I could not tell which dirs are removed computers | about 1.5 days |
| 3 | Remove the paper's oldest snapshot roots (as on 11-22) | 7.8 (11-21 root); 12.4 for the two oldest; 17.0 for three; 22 for four; 30.8 for all five [M] | Hand SQL plus the hourly artifact collector (done once by hand 11-22; rows saved under /root/paper-snapshot-roots-removed-20261122) | No | Restore bases for the paper at the heads they cover; the newest root is already unusable for the current head (tail over the bound) | Owner (deletion of data) | 1.3 days per 7.8 |
| 4 | Move the four small computers to Node A | up to 28 to 30 (the five non-paper vm dirs hold 30.2 GiB: 18, 8.7, 2.1, 0.8, 0.6) [M] | Cold mover in main and in the deployed build (d8370c71f); the lane's f59f9fd86 (home instruction key, enrols sites) is not landed | Yes, the one you named; blocked by the floor | The old images (needs the owner's word), the tape and chunks stay at home | Owner (image removal) | about 5 days |
| 5 | Lower the deploy floor below 50 GiB | 0 (admits a deploy at 46) | The script and its test exist; a change is a commit | A commit that its own deploy must pass | Weakens a guard. The terms (`scripts/node-b-deploy-disk-preflight`): nix min-free 24 (below it nix's auto-GC can delete a build's unrooted inputs mid-deploy, the 2026-09-17 loop), deploy 8, guest store compaction peak 14, margin 4. The 14 may be obsolete: the layout trigger is gone (S1) and a freelist compaction needs 1.2 times the live store free on the guest volume, which the paper lacks [C, M]. A floor of about 36 to 40 keeps 24 + 8 + margin | Owner (weakens a guard) | 1 day per 6 GiB lowered; does not stop growth. Also below the backup's 45 GiB guard |
| 6 | Enlarge the paper's data image | 0 or negative | vmctl resize exists as a concept; not checked | Maybe | Nothing, but it makes the host worse: the scratch copy (80 GB) could be written only if 75 GiB were free on Node B | Owner | Does not hold; not recommended |
| 7 | Rewrite the control database's receipt table (computer_event_append_receipts) | about 4 to 5 for the heap [I]; index bloat is [?] | No operation exists (S7 pending). A copy-and-swap is SQL | No | Nothing deleted, but it rewrites evidence rows (red); a plain rebuild takes an exclusive lock and stalls every computer's appends; needs about 25 GiB transient room | Owner (11-24 ruling: revisit under 100 GiB free, which is true) | about 1 day. Also shrinks the nightly dump by the same amount |
| 8 | Move capture bodies (50 GiB) to Node A | up to 50 | No. Content-addressed in 256 directories, no GC, read on demand through the object-graph handler (`internal/platform/captures.go`); it would need a remote read path or a mount; also +1.0 GiB/day | Yes | Nothing if copied first | Owner | 8 days; code and deploy needed first |
| 9 | Move sealed tape segments (up to 111 GiB for the paper) to Node A | up to about 100 | No (see section 3); the append path and the reader are local-file only | Yes | Nothing if copied first, but the reader then depends on the link for replay, rebuild and every append's duplicate check | Owner | about 17 days; large risk |
| 10 | Move the paper to Node A (cold move, last, per `docs/design/multi-host-2026-12-02.md`) | about 81 (the data image) | Mover exists; the paper is excluded until the owner sees the others | Yes (the lane's f59f9fd86 and whatever the move needs) | Old image after the move (owner); the paper stops growing on Node B: its +2.8 GiB/day goes, leaving about 3.2 a day. Its tape (111) and chunks (31) stay at home | Owner | free would be about 127 GiB; about 40 days at the remaining slope |
| 11 | Land S3 (one-pass snapshot) | 0 now | Branch, unmerged, 13 commits; "stalled" per docs/problems/node-b-deploy-refused-disk-headroom-again-2026-11-27.md | Yes | Nothing. Restarts the paper's snapshots. After that each capture adds about 4.6 to 5.6 GiB of unique chunks to the host (the table above) | Owner, review needed (red, two seats) | Costs about 5 GiB per capture; the chunks that exist today (31 GiB) are what 5 roots hold |
| 12 | Delete the host's rollback nix generation 2166 | at most 4.4 [M: paths only in 2166, nar size] | `nix-env --delete-generations`, the retention script | No | The host rollback target | Owner | under 1 day |
| 13 | Backup staging: stream the pg dumps into restic, or lower the backup disk guard 45 to about 35 | 0 at rest; removes a 26 GiB nightly peak (dumps: control 16.8 GB, graph 11.3 GB [M, journal]) | Streaming: no. Guard: one number in `nix/node-b.nix` | Yes (nix change) | Weakens a guard (the guard number) | Owner | Without it, the backup is refused as soon as free is under 45 |
| 14 | Prune the old run memory or superseded revisions inside the paper's store (S6) | 0 on the host unless the file is compacted, which cannot run (needs about 96 GB free in the guest) | No (design only) | Yes | Old private run memory and revisions | Owner | stops growth only after the freed pages are reused |

Ruled out by measurement:

- Recompressing capture bodies: 91 of 92 sampled files over 4 KiB are already compressed on disk (`filefrag` shows "encoded") [M]; the mount is `compress=zstd:3` [M]. Tape segments are ciphertext, 0 compressed.
- A trim of hibernated images: you already checked with dumpe2fs; the paper's host image tracks the guest's used space (81 GiB image, about 87 GiB used inside) [M].
- Postgres bloat beyond the receipt table: control is 30 GB (receipts 29, tape_sweep_ref_chunks 0.9 for 103 live rows, which I could not explain and did not treat as bloat), graph 20 GB (og_objects 6.0, og_edges 4.6, proj_capture_terms 4.4, search_leads 2.9 with 105k dead of 562k live; these are live data) [M, pg_stat_user_tables]. pg_wal is 96 MB.
- Journal, logs, caches: already taken on 12-03.

Receipt table detail [M]: 17.37 M live rows, 0 dead; heap 20 GB, indexes 9.4 GB (pkey 3.9, sequence unique 2.3, digest unique 3.1); from `pg_stats`, the sum of average column widths is about 860 bytes, so live heap is about 15.6 GB [I], and the 5 million old rows compacted from 1.5 KB to 470 B have left holes the table keeps. Net gain about 4 to 5 GiB.

## 5. Is there an option that needs no deploy, no deletion and no weakened guard?

One, and it is small and unproven: option 1, the btrfs metadata rebalance, 4 to 8 GiB [I, from `btrfs filesystem usage`: the 43.6 GiB free inside data chunks plus 2.29 unallocated is exactly the 45.89 that df shows, and the 4.85 GiB of unused metadata is not counted, so returning chunks raises df by up to twice that]. I have not run it, and I could not show from a source how df treats it on this kernel. Option 7 (receipt rewrite) also needs no deploy and deletes nothing but rewrites evidence rows and needs the owner's revisit; I count it as a decision.

Plainly: nothing large relieves the disk without the owner. Every relief of 8 GiB or more is a deletion of data, a weakened guard, or a deploy that the floor blocks. There is no regenerable large data left.

## What I would take first

Take option 2 (the owner-approved sweep of removed computers' tape and chunks, about 9 GiB if all of it is theirs) together with option 1 (about 6 GiB): together about 15 GiB, which clears the 9 GiB shortfall for a deploy and the backup's 45 GiB guard (46 to about 60). Then deploy the lane's move change and move the four small computers (about 28 GiB, option 4), and put the paper's cold move (option 10, about 81 GiB) next, since the paper is the only thing that can end the slope. Land S3 only after the paper has moved or the disk is clear, because it brings back about 5 GiB of chunks a capture. Without a move or the sweep, the backup will probably be refused tomorrow night and the paper's data image copy (its only current recovery path) will stop being refreshed.

## Not determined

- The by-table growth of the paper's store since 11-23, and its free-list share.
- The exact date the snapshot refusal began (retained console logs start 12-05 02:10).
- Which of the 26 non-active tape directories are removed computers (the host has no record).
- Whether the metadata rebalance returns space the way I computed; not run.
- Index bloat of the receipt table (pgstattuple is not installed: extensions are plpgsql only).
- The 3 GiB a day of host growth not attributed in the 12-03 record: from the pieces measured here (+2.8, +1.9, +1.0 = 5.7), I see no unattributed remainder today.
