# Snapshot age alone cannot establish replay risk

At 12:45 UTC status-storage flagged a 32.7-hour root and 7.2 GiB of host
free space lost in six hours. Host free space was 177898 MiB. The producer
normally uses event distance with a weekly fallback. At 12:46 the control
database showed head 19217532 and root sequence 19006823, a 210709-event
tail. The production due point is 540000 and the recovery limit 720000.
Corpus health reported zero overdue, unrecoverable and ahead snapshots.

Belief: preserve the independent age alarm but include the signed head
difference so a reader can distinguish age from distance. A missing head
is unknown. Never turn an ahead root into a zero tail. Disk drain still
requires observation. This sample cannot establish restore success.
