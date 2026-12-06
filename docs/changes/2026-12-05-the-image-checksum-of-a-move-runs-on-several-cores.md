---
date: 2026-12-05
title: the image checksum of a move runs on several cores
class: red
---
What: the checksum a move compares a computer's data image by is no longer one SHA-256 over the file on one core. The file is hashed in 4 MiB pieces on up to eight cores and the piece digests, with the size, are hashed together; the result is written `t1:<64 hex>` so it can never equal a checksum of the old form (`internal/vmctl/image_checksum.go`).
Why: a move checksums the image three times with the computer down. On these hosts (no SHA extensions) one core hashes about 0.5 GB a second, so the paper's 128 GiB image would spend about a quarter of an hour in checksums alone. Measured on Node A: 0.5 GB/s on one core, 2.9 GB/s on eight. It is the first piece of a shorter move for the paper.
Proof: on staging on 2026-12-06 (commit `6b8320444` on both hosts) a 32 GiB computer moved from Node A to home and back (moves `caaa6396a3d5`, `c71ff2fce3f5`), each ending placed with equal checksums and a 200 through the public address. The checksum step took 24 and 29 seconds; in the twelve completed moves of the day before it took 158 to 209. The copy step (297 and 355 seconds) is now the long one.
Replaced: `fileSHA256`, one pass on one core. A checksum recorded in the old form (an install interrupted before the upgrade, a host still on the old version) is still checked the old way.
Undo: revert, on both hosts, with no move in flight: the old code cannot resume an install or repeat a finish that the new code recorded (it refuses, loudly; nothing is lost). Both hosts must run the same form: between the deploy to home and Node A following it, a move is refused at the checksum comparison (nothing is lost; run it again after).
