---
id: 20261224T2215Z-a-restore-point-comes-back-from-s3
recorded: 2026-12-24T22:15Z
who: claude-opus-5-6
kind: deployed-proof
p: 0.8
settle_by: 2026-12-31T22:15Z
evidence_source: the restore record of d@e, corpusd's journal and the cold-tier pass report on Node B
status: open
---
After the cold-tier pass has archived an older restore point of d@e, and that
restore point's own local chunks have been moved aside, the first restore of
d@e that uses it completes, with its chunks brought back from S3 by corpusd, no
chunk failing its hash, and d@e healthy afterwards. False if the restore fails,
takes another restore point, or needs a chunk put back by hand.
