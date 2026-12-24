---
date: 2026-12-24
title: a tape lookup skips the indexes that cannot hold the digest
class: red
---
What: `Standing: built`. When the tape reader first opens a sealed index it keeps
a small filter of the digests in it. A lookup reads only the indexes whose filter
says maybe: the one that holds the digest, and about one in a hundred others. The
filter is built from the entries `openSealed` has just validated, is never written
to disk, and costs about 1.25 bytes an entry, near 93 MB for the Paper and about
100 MB for all computers in corpusd. The loop also stops building a path for every
segment it passes.

Why: `docs/problems/a-tape-lookup-opens-every-index-that-cannot-hold-the-digest-2026-12-24.md`.

What changes for a damaged index: once a reader has opened an index, a digest that
index did not hold is answered from memory, so damage to the file after that is no
longer reported by such a lookup. The answer is still right, because it comes from
the validated entries. A digest it does hold still reads the file, and a damaged
file is still `ErrCorrupt`, for the entries the lookup reads. As before, a reader assumes
that a sealed index never changes: compaction, tiering and rehydration rewrite only
the segment. Breaking that assumption used to fail loudly most of the time and now
gives silent "not found" answers: after putting other files in a computer's segment
directory under a running corpusd, restart corpusd. The filters of a purged computer
stay in memory until the next restart.

Proof: `internal/tapestore/digest_filter_test.go`; the lookup test fails without
the filter. `BenchmarkLookupAbsent`, 300 segments of 5,000 entries: 7.2 ms and
8,597 allocations before, 0.7 ms and 1,606 after. On Node B at 12:36Z on
2026-12-24, 22 minutes after a restart, reading indexes took 0.6% of a core (49%
before) and corpusd 6.2% in all (129% before, under more load): claim
`20261224T0950Z-corpusd-cpu-after-tape-digest-filter`. RSS was 889 MB (634 MB
before the change).

Conjecture delta: corpusd's tape cost is proving absence, not reading records.

Protected surfaces: tape reads and the pin's duplicate check. Nothing on disk
changes. Evidence class: local tests and one live profile. Heresy delta: none.

Replaced: opening every sealed index for every lookup.

Undo: revert.
