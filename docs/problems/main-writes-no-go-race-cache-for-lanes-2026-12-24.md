# Main rarely writes the Go race build cache that lanes restore from (2026-12-24)

Standing: governing | kind: happened | settled-by: a lane's first CI run after a `go.sum` change restoring a race cache written by main in all 16 race shards

## Problem

A new lane can restore a Go build cache only from its own branch or from main.
Main seldom writes the caches lanes use, so a lane's first run often compiles
everything.

## Evidence (2026-12-24)

- The cache key is per workload lane (`choir-go-v3-...-<lane>-<go.sum hash>-<source hash>`,
  `.github/actions/setup-go-build-cache/action.yml`), and `actions/cache` saves
  it only from a job that runs and succeeds.
- A main push that reuses a run skips `go-vet-build`, `go-test`,
  `go-test-runtime` and `go-test-scale`, so none of `vet-build`,
  `non-runtime-*`, `runtime-*` or `scale-standard` is written by that push.
- Lanes always run under `-race`. A main push that does run the tests uses the
  `standard` lane names unless its change is high-risk or falls in the 5% sample.
- Of the last 25 `ci.yml` runs on main, 2 ran the Go shards.
- At 07:30Z the repository held 22 caches, 12.3 GB, over the 10 GB limit, and
  main held no `non-runtime-race` or `runtime-race` entry.
- Cost, one pair of runs: in run 51510688926, 15 of the 16 race shards found no
  cache (its `go.sum` hash differed from the earlier runs'), and the shard jobs
  summed to 7,859 s against 5,395 s in run 51519253933, which found 15 of 16:
  about 41 runner minutes more. The slowest job was 617 s against 618 s. The two
  runs are of different commits.

## Smallest fix (proposed, not built)

A job on main only, when `plan` reuses a run: for each of the four race cache
lanes (`runtime-race`, `non-runtime-race-split`, `-6`, `-7`) look the primary key
up without restoring; on a miss, restore by prefix, compile that lane's test
binaries without running them (`go test -race -exec /bin/true`), prune and
save. The measured cold setup is 150 to 240 s a job, so a code landing would
cost roughly 10 to 16 runner minutes. Lanes can still evict main's entries while
the repository is over its limit.
