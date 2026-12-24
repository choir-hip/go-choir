# corpusd parses every tiered sidecar on every tape lookup

Recorded 2026-12-24.

**Problem.** Every point lookup in a computer's tape segments lists the
computer's segment directory. Since cold tiering (`aadefbffa`, 2026-12-17) the
listing also opened and parsed the `.tiered.json` sidecar of every tiered
segment, only to learn that the segment is tiered, and threw the result away.

**Evidence.** The Paper's directory holds 3,016 indexes, 2,847 of them tiered.
A CPU profile of corpusd on 2026-12-24 put the sidecar reads at about 48% of a
core, about 55% with the garbage they make. `stageSegmented` does one such
lookup for every new object the Paper writes. On a directory of that size the
listing takes 117 ms and 89,000 allocations on the Mac
(`BenchmarkListTiered`).

**Belief.** The sidecar's name answers the listing's question. Its contents
matter only where the segment is used, and `openSealed` already validates them
there.

**Remaining error.** A lookup that misses still probes every index one by one
(16 to 28% of the same profile). That is a separate change.
