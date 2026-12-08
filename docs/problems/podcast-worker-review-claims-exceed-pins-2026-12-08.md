# The podcast worker's reviews: prose claims more than the code or a test pins

Date: 2026-12-08. Lane `podcast-service`, rounds 1 to 7 (structural assessment under the three-round rule).

## Findings by class

Read from the test file's failure list (rounds 1 to 4), the round-4 review summaries and the rounds 5 to 7 messages; rounds 1 to 3 were not re-read for this record.

1. **A boundary that is a check, not a property** (rounds 1 to 4): the decoders shared a process with the operator key; the fence and the spool were verified once at start; a spool that could be sparse or unbounded; a fence whose cgroup match goes stale; a start step that could fail a deploy; shared `/dev/shm` and swap. Fixed by the split into two units and by systemd or filesystem properties. This class ended: each fix is a unit property the evaluation test compares whole.
2. **Proof without a control** (rounds 3 and 4): host-proof refusals with no same-uid control, a script that leaked state on a signal and changed the mode of a caller's file. Fixed by `pair` and `pair_fast` and by traps; the test pins them (P12).
3. **Prose that claims more than the code or a test pins** (rounds 5, 6, 7, and half of round 4): "host-only (Node B)" left in four texts after the module became a service VM's; "not by CI" against a gate that CI's nix job runs; "No AF_UNIX unless systemd-resolved is here" over code that never permits it; "the deny list names every family" over a list that omits AF_TIPC, AF_XDP, AF_CAN and AF_NFC; "never talks to resolved"; "--selftest never reaches cleanup" next to a `trap cleanup EXIT`; an `rm` flag only GNU has, in a script whose selftest runs on a Mac. Each was a sentence that nothing checked, and each fix left a neighbouring sentence of the same kind.
4. **Gaps in what a test can fail on** (rounds 4 and 5): P11 one-way, P7's vacuous clause, a skip that passed a nix check. Fixed by tightening the tests.

## The class that recurs, and what ends it

Class 3. It recurs because a comment or record can say anything and the next reviewer reads the next sentence. The shape that ends it: a comment says what a line does, never what is true of the world; a fact that matters is an assertion in `scripts/test-podcast-worker-eval.py` (or the proof script's selftest); and test I2 searches every text of the module for the sentence shapes that were wrong. In this change: the feeds families are an allowlist pinned by Q1; decode's deny list and its PrivateNetwork are pinned by Q2, and the comment says only that the list is what it is and that PrivateNetwork is the boundary; the proof script's cleanup is portable, defined before the selftest, run by the selftest against fakes (a spool that stays mounted keeps its tree) and pinned by Q3; the comments about resolved, "every family" and the selftest are deleted, and their wording is on I2's list.

## Remaining error

Prose elsewhere in the module header (the fence's reach, "Caddy only", the key's scope) is still prose; it is the next place a reviewer will find a sentence nothing pins. Not run: the host proof on Linux; a Linux build of the worker; an importing service VM.
