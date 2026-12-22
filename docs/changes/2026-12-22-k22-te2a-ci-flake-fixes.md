---
date: 2026-12-22
title: two recurring CI flakes, the fuzz end-of-time deadline and a cut answer through the site forward
class: red
---
What: `scripts/fuzz-broker-protocol.sh` passes a target whose whole failure is
the fuzz coordinator's bare `context deadline exceeded`, and self-tests that
rule on every run. The site's forward (`internal/vmctl/site_forward.go`) now
runs full duplex, so a guest's answer can start before its request body ends.

Why: both failed lanes and main on 2026-12-22. The first is Go before 1.27
(go.dev/issue/75804): at the end of `-fuzztime` the coordinator can report its
own deadline as the result. The second was a real defect: the site's HTTP/1
server closed the unread request body on the first byte of the answer, under
the transport still reading it, so home read `unexpected EOF`
(`TestEveryReadOfAComputerOnASiteIsBounded`, the source import POST).

Proof: the new forward test fails without the fix and passes with it; the
bound test failed 2 of about 300 runs before and none of 1,000 after. The
fuzz failure was reproduced on Go 1.26.10 by widening the window with a build
overlay, and the script accepts that output. Not proved on staging.

Replaced: the server's default of closing the body before answering.

Undo: revert the commit. Drop the script's rule when go.mod is on Go 1.27.
