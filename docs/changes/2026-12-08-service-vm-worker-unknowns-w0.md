---
date: 2026-12-08
title: the transcription worker's host-free unknowns are settled
class: yellow
---
What: `internal/proxy/worker_unknowns_test.go` (W-U1: an operator key from a guest tap address is served, a forged identity pair is refused; W-U2: the worker's four public reads need no `read:runtime`) and `docs/design/service-vm-worker-unknowns-2026-12-08.md` (W-U3: two `nix eval`s and a `go mod vendor` comparison; the narrow source needs `overrideModAttrs`, and the worker's output path, not its `.drv`, is the stable thing).
Why: station W0 of the service VM worker slice; R7, W1, W3 depend on the answers.
Proof: the three tests pass and the first two fail under a mutation (a 403 for guest-pool peers); the `internal/proxy` suite passes uncached; the nix results are in the notes. No Linux build: UNVERIFIED there.
Replaced: nothing.
Undo: revert the commit.
