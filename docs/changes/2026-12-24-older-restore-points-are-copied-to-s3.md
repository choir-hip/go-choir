---
date: 2026-12-24
title: older restore points are copied to S3 and restored from there
class: red
---
What: a computer's newest two restore points (snapshot roots the tape names)
stay on Node B. Each older one the restore window keeps is copied to S3, by a
new last step of the four-hourly cold-tier pass, once it is a day old: packs of
about 64 MiB under `choir-cold/snapshot-roots/<computer>/<root>/`, each a tar of
the sealed chunks as they are on disk, checked on S3 by size and SHA-256. When a
restore asks for a chunk the host does not hold, corpusd downloads its pack,
checks it and puts its chunks back on disk. A restore's question "which chunks
do you hold" now counts those on S3; a snapshot upload's question does not, so
no new restore point rests on an object that expires. When a restore point
leaves the window or its account is deleted, the next pass hides its objects
(see Limits).
This change deletes no local chunk. Removing the local copies is a second
change, made only after a restore from S3 has passed on d@e.

Why: the owner's policy (2026-12-24: "send old restore points to s3 i think?
that should be policy?", then "yes, i approve"). The Paper's four older restore
points hold about 54 GiB nothing else names.

Proof: not proved live yet; claim
`20261224T2215Z-a-restore-point-comes-back-from-s3`. Tests in
`internal/platform/snapshot_root_cold_test.go`.

Replaced: nothing. This is the first cold tier that removes its objects; the
others keep theirs for ever.

Undo: revert the commit; no local file was removed, and the two new tables are
ignored. The objects then stay in S3 until deleted by hand.

Limits: the bucket keeps old versions and the host's key may hide an object but
not erase it (tested 2026-12-24), so the bytes go only when the bucket has a
lifecycle rule for the prefix. A guest from before this change treats a restore
point that is only on S3 as pruned and takes another.
