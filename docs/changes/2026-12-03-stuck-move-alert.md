---
date: 2026-12-03
title: A stuck cold move pages the owner through the host alert sweep
class: orange
---
What: a oneshot `go-choir-cold-move-stuck.service` on a one-minute timer (`nix/node-b.nix`, script `scripts/node-b-cold-move-stuck`) reads vmctl's `/health` `cold_move_stuck` (the cached count of placement rows that need an operator) and FAILS while it is above zero. Its log lines (priority err, `COLD-MOVE-STUCK`) name every such computer with its state, site, target, epoch and stuck kind, read from vmctl's authenticated placements route; if that route cannot be read the count stands and the line says the names cannot be read. At zero it exits 0, which resets the unit. The existing host alert sweep (`go-choir-host-alerts`, every 5 minutes) mails any failed unit, reminds every 24 h and mails recovered; no mail code was added.
Why: a stuck move is silent otherwise: only `/health` and the log say so, and the health route is read by nobody on a schedule. The mover leaves a computer stopped on a stuck move by design (nothing is undone automatically), so it must page.
Proof: not proved on a host. `scripts/test-node-b-cold-move-stuck.sh` (also in `scripts/gates`) drives the real script with a fake curl: a stuck count fails and names the rows (held, recovering, a moving row with no mark) and not a healthy one; zero succeeds again; an unreadable health exits 0 and says so; the nix unit is a oneshot on a timer with a credential, a timeout and idle priority. Both nixosConfigurations evaluate. Not proved: the sweep actually mailing this unit on Node B, which needs the deploy.
Stack B review: an unreachable vmctl keeps the previous result (a state file under the unit's StateDirectory) instead of exiting 0, and says that vmctl's own unit is what the sweep then reports; a 200 health body that cannot be parsed fails the unit; the names come from a new vmctl route, `/internal/vmctl/cold-moves/stuck`, which lists only rows that need an operator (not a healthy move in flight).
Replaced: nothing. Accepted gap: a stuck move on a host whose vmctl stays unreadable is the vmctl unit's alert, not this one's.
Undo: remove the unit, the timer and the script.
