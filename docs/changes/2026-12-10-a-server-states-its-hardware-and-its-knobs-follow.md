---
date: 2026-12-10
title: a server states its hardware and its build, admission and disk knobs follow
class: orange
---
What: nix/choir-site-profile.nix, imported by nix/choir-site.nix, adds `choirHostProfile.hardware` (system, cores, threads, memory, storage tier and size, uplink) and computes from it nix's max-jobs and cores, nix-daemon's memory bounds, vmctl's free-memory and free-state-disk floors on a site, a site's service VM budget, a per-guest write bound and the BFQ block scheduler on a spinning disk (mq-deadline, a SATA disk's default, ignores every io.weight), and the rate cake shapes the uplink at. Node B states its hardware in nix/node-b.nix and its literals for those knobs are gone. The computer's shape (VM_CPU_COUNT and the rest) is deliberately not derived: a computer is the same on every server.
Why: owner ruling R13 (2026-12-09), "we should be converging towards Node A and Node B are identical", and the owner's direction of 2026-12-10 that a new server (Node C, an OVHcloud KS-1-B with 4 cores, 32 GB and two 4 TB SATA disks; later a larger Node D) take minimal declarative configuration. Design: docs/design/heterogeneous-hosts-and-edge-2026-12-10.md.
Proof: Node B's toplevel drvPath is identical before and after each of the two commits (p5k60f4rpx55cqw7j673ddf2jf916n6v on aa6f5cb8f-dirty; f5bd6is3jgnkcm24xm21v04mi817vfhg on 5611e87e6-dirty); scripts/test-site-profile-eval.py passes 26 checks: Node B's values equal its old literals, a site with no hardware is unchanged, stand-in Node C and Node D evaluate from their hardware lines alone. Not deployed: Node B's system does not change, and Node A changes only when its private configuration states its hardware.
Replaced: the literals max-jobs 2, cores 6, nix-daemon MemoryHigh 6G and MemoryMax 7G, the pressure floors 4096 and 32768 MiB and cake's 900mbit in nix/node-b.nix.
Undo: revert the commit.
