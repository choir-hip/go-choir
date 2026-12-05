---
date: 2026-12-05
title: the reserved boot epoch read is part of the VM manager interface
class: red
---
What: `StoredBootEpoch` is now a method of vmctl's VM manager interface and the adapter home's controller uses forwards it.
Why: the boot epoch fix made home's status an error when its manager could not report reserved boot epochs, and in production the manager sits behind an adapter that did not forward the new method, so every move was refused at its first step. Record: docs/problems/the-owners-computer-could-not-start-on-the-site-2026-12-05.md.
Proof: the build fails for a manager without the method. Not proved on staging until a move passes its first step.
Replaced: an optional interface checked at run time.
Undo: revert this commit together with the boot epoch fix it completes.
