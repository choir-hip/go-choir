---
date: 2026-12-05
title: a call in which a site hashes an image has time to finish
class: red
---
What: the mover's calls to a site each carry their own time bound: 90 minutes for the two in which the site hashes a whole image (the checksum, and the finish of a copy), two minutes for every other call as before.
Why: one two-minute bound covered every call, and a 128 GiB image takes about six minutes to hash on these hosts, so the paper could not have been moved. Record: docs/problems/the-mover-defects-of-the-first-real-moves-cluster-2026-12-05.md.
Proof: unit tests of both bounds. Not proved on staging for a large image; the drill computer's move there and back proves the 32 GiB path still works.
Replaced: a client-wide two-minute timeout.
Undo: revert.
