# Node B stored its tape uncompressed and its computer images pin dead extents (2026-12-05)

Standing: governing | kind: happened | settled-by: the host's free space after the recompression (seen, 84 GiB), and a rule that keeps new sealed segments compressed and images defragmented

## Problem

Node B was 46 GiB free and falling 6 GiB a day, under its deploy floor, and
every earlier reading concluded that only deletions, a weaker guard or a
deploy could relieve it. That conclusion rested on `du`, which on btrfs
reports neither compression nor extents that are allocated but no longer
referenced. Measured properly, about 80 GiB of the disk was avoidable:

- Tape segments since about 2026-11-01 were stored uncompressed. They are
  JSON with base64 payloads; the filesystem's heuristic judges that
  incompressible and skips it, and the seal-time rewrite writes each segment
  as one 64 MiB extent. Forced through the filesystem's own zstd they shrink
  by 20 to 60 percent.
- A computer's data image holds extents that were partly overwritten. btrfs
  keeps the whole old extent while any part is referenced. The paper's image
  occupied 123 GiB of disk for 80 GiB referenced; the test account's 21 for
  17; another 11 for 8.6.

## Evidence

Measured with `compsize` on 2026-12-05, about 06:50 UTC:

| What | Disk usage | Uncompressed | Referenced | Stored uncompressed |
| --- | ---: | ---: | ---: | ---: |
| The paper's tape segments | 90 GiB | 110 | 110 | 83 |
| Capture bodies | 15 | 50 | 50 | 4.3 |
| Content store | 44 | 50 | 50 | 41 |
| The paper's data image | 123 | 123 | 80 | 123 |
| PostgreSQL | 37 | 55 | 50 | 28 |

`zstd -3` on five uncompressed segments gave 46% to 73% of their size.

## What was done (host actions by the lead, 07:00 to 07:20 UTC)

- Every sealed segment with uncompressed data, in the eight tape folders
  over 0.5 GiB, was rewritten in place with `btrfs filesystem defragment
  -czstd`. The newest eight segments of each folder were left alone. Each
  file was hashed before, flushed, dropped from the page cache, and hashed
  again from disk; size, modification time and inode were compared. 3,721
  files, every one identical. The script, its logs and the hash lists are on
  Node B in `/root/tape-recompress-20261205/`.
- The paper's tape went from 90 to 72 GiB on disk. All tape now occupies
  83 GiB for 135 GiB of content.
- The hibernated test account's image was defragmented the same way, with a
  whole-file hash before and after (identical) and a clean filesystem state:
  21 to 13 GiB.
- Free space went from 46 to 84 GiB. No file's content changed, nothing was
  deleted, no service was restarted, no guard was changed.

Not done: the paper's image (43 GiB to gain), the two other images (about
3 GiB), the content store (its chunks are probably already compressed
data; not measured), PostgreSQL.

## Belief

The disk shortage of the last six weeks was in large part a measurement
error repeated in every record, including four of the lead's own. The slope
is real (the paper's store grows about 3 GiB a day) but the headroom was
there. Defragmenting the paper's image while it runs is supported by the
filesystem and was not attempted without the owner: it rewrites 80 GiB under
the most important computer.

## Remaining error

- New segments will be sealed uncompressed again (about 1.9 GiB a day
  where 1.5 would do), and images will pin extents again. Nothing repeats
  tonight's work. The repair is small: the seal-time rewrite should force
  compression, and a host job should defragment images.
- The disk reports and the growth meter still read `du`. They overstate
  what compressible data costs and miss pinned extents entirely.
- Whether the deploy's 50 GiB floor should return to 60 is the owner's
  ruling; its stated condition (free above 100 GiB) is not met.
- The lead's script commit of 06:28 UTC touched a self-test, which is not a
  docs-like path. It started two deploy builds on a host under its floor;
  both were refused and cost about 4 GiB until the collector ran. The runs
  were cancelled.
