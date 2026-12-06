---
date: 2026-12-06
title: the agents and runner VMs on Node A are removed
class: black
---
What: Node A no longer declares or holds the two hand-made VMs, "agents" (where builders compiled and landings were verified by hand) and "runner". Their modules left Node A's private configuration, the system was switched at 03:06 UTC on 2026-12-06 with no restart of the site's controller, and both disks were deleted. Node A's free space went from 340 to 587 GiB.
Why: the owner, 2026-12-06: "we should be able to get rid of the agents and runner VMs as they are and all their data, and we'll be able to make new ones just with the Choir platform eventually." The space is for more users' computers and for home's data when Node A becomes home.
Proof: both units inactive and both subvolumes absent after the switch; the five computers on Node A kept running and the two test accounts' computers answered 200 through the public address afterwards.
Replaced: the build VM named in the operating contract as a fallback (`ssh choir-agents`), and `scripts/land`'s default verifier host. Landings verify on GitHub Actions; builders compile on the Mac in their lanes. The builder and the lander return as service VMs the platform places.
Undo: none for the data. The modules are in the private repository's history; a rebuilt VM starts empty.
