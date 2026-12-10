---
date: 2026-12-10
title: Devin is removed as a model provider
class: red
---
What: `devin/swe-2-flash` no longer leads the default model pool, the two Devin models are out of the catalogue, the gateway never registers Devin whatever is in its environment, and the client (`internal/provider/devin.go`) is deleted. `opencode-go/iceman-contributor-free` leads the default pool again and every other member keeps its order. A stored selection or policy that names a Devin model reads as a retired model: a selection is remapped to the default pool, and a pool member is dropped with a diagnostic on read and refused on write.
Why: the paper ran on one person's Devin session through an unofficial client, at about 730 calls an hour, and the vendor blocked the account on 2026-12-08. Two days later the gateway was still trying the blocked account. Owner, 2026-12-10: "yes, please do remove the devin lane from the paper catalogue". Record: [the problem](../problems/the-paper-ran-on-one-persons-devin-session-and-the-vendor-blocked-it-2026-12-08.md).
Proof: not proved when this was written. The deployed proof is the staging gateway's journal after the deploy: "provider: resolved" lines for the other providers, none for devin, and no line naming provider devin in the hour after (claim 20261210T0520Z-the-devin-removal-lands-and-the-gateway-stops-calling-devin).
Not changed: the session credential is still in the staging host's provider credentials and now reaches nothing; removing it is the owner's act. The gateway's Devin pacing code is left in place, unreachable. The zero price rows for past Devin calls stay.
Replaced: the default pool led by Devin since 2026-11-09, with the earlier members as fallbacks.
Undo: revert the commit. The account is blocked, so a revert restores only refused calls.
