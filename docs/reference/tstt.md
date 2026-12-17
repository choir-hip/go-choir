# tstt: the podcast worker's speech recogniser

What it is: `tstt` (github.com/spelabs-ai/tstt, "SPE Labs"), a small C
speech-to-text engine that runs NVIDIA's Parakeet TDT-CTC 110M, 8-bit, in its own
file format (`accurate.q8.tstt`, 116518407 bytes). It is a CLI of a few hundred kilobytes
with no dependency but libc and libm; the library is `libtstt.a`. It replaced parakeet.cpp
in the podcast worker's decode unit on 2026-12-09 (owner ruling R16: "it sounds
like we should be doing TSTT on one thread, and we can parallelize, we can
transcribe multiple at a time, rather than trying to put multiple threads towards
a single transcription").

Read this page before touching the decode side's engine; do not answer about tstt
from memory.

## What we run

- **Pinned source:** upstream `spelabs-ai/tstt` at commit
  `db11cbe26a9dab8fa2aa15af8bd40fcccc312a0c` (the commit after tag v0.2.0), fetched by
  hash in `nix/podcast-worker-packages.nix` (`tsttRev`, `tstt`).
- **Our patch:** `nix/services/patches/tstt-word-timestamps.patch` is the diff of the fork
  branch `word-timestamps` (github.com/yusefmosiah/tstt, commit `074c78b`, one
  commit over the pinned one). Upstream tstt had no word times; the patch adds
  `tstt_transcribe_words`, the CLI's `--json` (`{"text": ..., "words":
  [{"w","start","end"}]}`, seconds, good to one encoder frame, 80 ms for this
  model), the README lines and a test (`tests/test_words.c`). The owner opens the
  upstream pull request; this repo's file and the fork's commit are one patch.
- **Build:** `make CC=cc VERSION=v0.2.0-word-timestamps build/tstt` (the
  tarball has no `.git`, so the version is given). The Makefile adds no `-march`
  flag; on x86-64 it compiles the kernels three times (baseline, `-mavx2 -mfma`,
  `-mavxvnni`) and `src/dispatch.c` picks one from the CPU's features when the
  program starts. So the same binary is correct on any x86-64 and fast on AVX2:
  an old CPU is slower, never an illegal instruction. Node A's Xeon E-2236 has
  AVX2, FMA, no AVX-512 and no AVX-VNNI, so it runs the AVX2 table.
- **Model:** `accurate.q8.tstt` from the upstream release `v0.2.0`
  (`https://github.com/spelabs-ai/tstt/releases/download/v0.2.0/accurate.q8.tstt`),
  sha256 `2a817b96d9c9e134d413fbab0d6815bc95dd320a9bafb75f8d03434f04bfbc70`.
  **Verified** 2026-12-09: downloaded and hashed, equal to the release's
  `SHA256SUMS` and to the file the benchmark used. The tag `v0.1.0` carries the
  same file. `nix/podcast-worker.nix` fetches it into
  `/var/lib/go-choir-podcast-models` by that hash (unit
  `go-choir-podcast-models`), re-verifies it every 15 minutes, and the decode
  unit does not start until it verifies.
- **Flags** (`internal/podcastworker/transcribe.go`, `runTSTT`): `-m MODEL
  --chunk --json -t 1 WAV`. `-t 1` is the point: one thread per call. `--chunk`
  makes tstt cut the audio itself at the quietest 300 ms near each 20 s and run the
  pieces. The input is the 16 kHz mono 16-bit WAV that ffmpeg wrote.
- **Parallelism:** the decode process runs `--jobs N` episodes at once, each its
  own tstt on one thread (`internal/podcastworker/spool.go`, `SpoolDecoder.Workers`).
  The feeds process keeps N episodes in flight to hand them out
  (`ServeConfig.Concurrency`). N is 5 on the service VM (see below).

## Licences

- The engine is MIT (`LICENSE` of the repository, "Copyright (c) 2026 SPE Labs";
  **verified** 2026-12-09 by reading the file).
- The model is NVIDIA's Parakeet-TDT-CTC-110M, CC-BY-4.0, converted by the tstt
  project; the release ships NVIDIA's notice as `MODELS-LICENSE.txt` (sha256
  `78de8aa73ade91a4fc273e76c0722905732d4c47fa6f9fb19aae76b316fd2984`, verified
  2026-12-09). Keep the attribution if the file is shared. The transcript record's
  engine label is `tstt accurate.q8` (`DefaultEngineLabel`).

## The limit, from the source

`#define TSTT_MAX_SAMPLES (16000 * 3600)` in `src/tstt.h` (line 48): **one hour
of 16 kHz audio per call**. It is checked in `src/model.c` at three places of the
pinned commit: `tstt_transcribe` (line 1372), the state-based entry (1379), and the
chunked entry `chunked()` (1616). The chunked path is checked too, before it splits:
`--chunk` cuts inside a call into 20 s windows after the check, so it does not
lift the limit. **Measured** on Node A on 2026-12-09: a 106.5 minute episode failed
at once (rc 1, 0.3 s) at every thread count, with and without `--chunk`.

So the decode side never gives tstt more than 30 minutes (`MaxPieceSeconds`):
`internal/podcastworker/split.go`.

### The split

1. The 16 kHz WAV is read once, in blocks, into 20 ms frame energies.
2. For each cut, the quietest 300 ms window (lowest sum of 15 frames; the first on
   a tie) between 25 and about 29.84 minutes (`cutTo`, 1790 s) after the piece's own start is chosen, and the
   cut is about 140 ms into that window (`best + quietFrames/2`); when the quiet run is shorter than the window the cut can fall just outside it, which the overlap and the midpoint ownership cover.
3. Each piece is the audio between its cuts plus one second of overlap past each
   cut, written as its own WAV in the job's work directory, and run by its own tstt
   call, one after the other, on one thread.
4. The words are put back on the episode clock (piece start added) and a piece keeps
   the words whose midpoint lies between its own cuts, so every word comes from
   exactly one piece and nothing is matched by text. A word that both pieces heard
   at a cut, put on different sides of it a frame apart, is dropped from the second
   when it is the same word as the last one kept. "Exactly one piece" holds when
   the two alignments agree on a word's midpoint to within a frame, which a cut at
   the quietest 300 ms makes likely and the code does not enforce: a word whose
   midpoint falls either side of the cut in the two pieces can survive twice when
   a later word was also kept, or be dropped from both, and a word longer than
   about 2 s across a cut can be cut short by the second piece (one second of
   overlap).
5. An episode of 30 minutes or less is one call with no splitting.

**The 90 minute cut** (`--max-minutes`) is not tstt's: it was parakeet's. It is
now 180 (the feeds side's and the decode side's default; the decode side's own `--max-minutes 0` means all, but the feeds side sends no value for 0 and then the decode side's 180 holds, so `0` is all only in the standalone `podcast-worker` path), bounded by the spool, not by tstt: one job holds
the download (at most 600 MiB, `maxDownload`), the decoded WAV (3 hours is 346 MB)
and one piece (58 MB) in the spool, about 1 GiB, and five jobs can need about 5 GiB
of the service VM's dedicated 4 GiB preallocated loop spool. The spool floor is
`DefaultSpoolMinFree = 1 GiB` (`internal/podcastworker/spool.go`), one worst-case
180-minute job: the free-space floor is checked when a job starts (not
mid-flight). When 3 or more simultaneous 180-minute 600 MiB episodes arrive,
the spool can still fill while they run; further spool writes fail with
`ErrLowDisk`, which the feeds side backs off cleanly (the episodes stay pending
and are retried when space returns, including a mid-flight retry with
backoff), never failing an episode and never risking host ENOSPC because the
spool is a preallocated loop image. Raising or removing the cut needs a larger
spool.

## Numbers

**Measured** on Node A (Xeon E-2236, AVX2), six podcast episodes, 259 audio
minutes, 2026-12-09 (raw results are in the owner's bench folder, not in the repo):

| Engine | 1 thread | 2 threads | 4 threads | Peak memory |
| --- | --- | --- | --- | --- |
| parakeet.cpp as deployed (110M q8_0 plus VAD) | 11.5x | 21.3x | 33.5x | 1.35 GB |
| tstt with the word-timestamps patch | 34.6x | 66.4x | 110.8x | 0.33 to 0.37 GB |

Real time multiples. tstt on one thread already equals parakeet.cpp on four, in a
quarter of the memory; and its scaling is 1.9x for 2 threads and 3.2x for 4, so the
efficient use of N CPUs is N episodes on one thread each (3.2x for 4 CPUs on one
episode, 4x on four). The deployed worker measured 18x on 2026-12-09; the new one is
claimed in `docs/calibration/claims/` and not yet measured on the VM.

Accuracy: the owner ruled "Don't worry about the accuracy floor testing" (R16); we
did not test it. The model is the same Parakeet 110M family as before, decoded
greedily with 8-bit weights; tstt's README states greedy only, English only.

## Sizing the VM

Each job peaks near 0.35 GB (a 30 minute piece is 3.8 MB a minute as float32 on top
of the model's 0.12 GB), plus an ffmpeg decode of the episode before it. Two service
VMs share transcription across Node A and Node B (`nix/choir-site.nix`, 2026-12-17
Phase 2 scaling, coordinated via short-TTL server-side episode leases):

- **Node A (`podcast-worker`, `nix/services/podcast-worker.nix`):** **8 vCPU and
  6144 MiB** (`maxVcpu = 8`, `maxMemMiB = 6656`, default site `serviceBudget.memMiB
  = 8192`), with **`jobs = 7`**: seven CPU-bound tstt threads leave one vCPU for
  ffmpeg, the feeds process (which owns 500-feed RSS intake and fingerprint repair)
  and the system. The decode unit's `MemoryHigh` is `300 + 450 * 7 = 3450 MiB`
  (`MemoryMax = 3800 MiB`); the feeds unit's `MemoryMax` is `1024 MiB` — 4824 MiB
  charged inside 6144 MiB, leaving **1320 MiB** for the kernel, systemd and WAV page
  cache. Charges against Node A's 8192 MiB budget: `probe` (320) + `matrix-tuwunel`
  (576) + `podcast-worker` (6208) = **7104 MiB**, 13 of 64 GiB disk.
- **Node B (`podcast-worker-b`, `nix/services/podcast-worker-b.nix`):** **6 vCPU and
  4608 MiB** (`maxVcpu = 6`, `maxMemMiB = 5120`, Node B `choirSite.serviceBudget.memMiB
  = 6144`), with **`jobs = 5`**: decode `MemoryHigh = 2550 MiB` (`MemoryMax = 2900 MiB`),
  feeds `MemoryMax = 1024 MiB`, 3924 MiB inside 4608 MiB (**684 MiB** headroom).
  Runs with `--worker-id podcast-worker-b --no-intake --local-tracks-only --no-repair`
  so it divides transcription without duplicating Node A's RSS polling. Charges against
  Node B's 6144 MiB budget: `matrix-synapse` (1088) + `podcast-worker-b` (4672) =
  **5760 MiB**, 16 of 64 GiB disk.

Both VMs keep a dedicated **4 GiB** preallocated loop spool (`spoolGiB = 4`,
`spoolFloorGiB = 1`) with `DefaultSpoolMinFree = 1 GiB` checked at job start;
worst-case simultaneous 180-minute episodes back off cleanly on `ErrLowDisk`.
180-minute 600 MiB episodes can still fill the spool mid-flight and hit a
retry with backoff through `ErrLowDisk` rather than failing or filling the host.
**Not measured on the VM:** the figures come from the Node A benchmark and the
arithmetic above.

## Rules and mistakes

- No threads above one per call, no `--chunk` for a reason of limits (it is not one).
- No call over 3600 s; the code cuts at 1800 s.
- Silence is not an error for a piece (a piece may have no words); an episode with no
  words at all is.
- Mistake to avoid: assuming `--chunk` lifts the one-hour limit. It does not; the
  benchmark's 106.5 minute episode failed with it at every thread count.

## Sources

- github.com/spelabs-ai/tstt at db11cbe: `src/tstt.h`, `src/model.c`, `Makefile`,
  `README.md`, `LICENSE`, `web/install.sh`; read 2026-12-09.
- Release v0.2.0 assets and `SHA256SUMS`, fetched 2026-12-09.
- The Node A benchmark of 2026-12-09 (the lead's scratch folder).
