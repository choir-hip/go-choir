---
id: 20261209T0122Z-mls-pq-ciphersuites-approved-by-the-iesg
recorded: 2026-12-09T01:22Z
who: lead
kind: diagnosis
p: 0.55
settle_by: 2027-03-31T23:59Z
evidence_source: the IETF datatracker page for draft-ietf-mls-pq-ciphersuites (its IESG state and history) and the IANA MLS cipher suite registry, read by whoever settles this
status: open
---
By the settle-by time the IETF draft "ML-KEM and Hybrid Cipher Suites for Messaging Layer Security" (draft-ietf-mls-pq-ciphersuites, at revision 08 in IESG evaluation with a DISCUSS open and the IANA review marked not OK on 2026-12-09) is approved by the IESG: its datatracker state is "Approved-announcement to be sent", "Approved-announcement sent", "RFC Ed Queue" or a published RFC. The room protocol sketch (docs/design/room-protocol-sketch-2026-12-09.md) rests on a hybrid post-quantum MLS suite, and this decides whether a build tracks registered code points or carries its own. Test: read the datatracker page and the registry. True if any of those states holds; false if the draft is still in IESG evaluation, back with the working group, or dead.
