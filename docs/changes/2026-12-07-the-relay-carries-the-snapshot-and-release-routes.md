---
date: 2026-12-07
title: The relay carries snapshot roots, the key escrow upload, chunk probes and the release report
class: red
---
What: stations P4 and P5 of `docs/design/the-paper-on-a-site-2026-12-07.md`, one commit per route, each a row of `internal/siterelay/routes.go` and no handler change. (1) `PUT /internal/computers/files/snapshot-root`: until now no computer on a site could complete a snapshot (`snapshot: register snapshot root: status 403`). The handler (`internal/platform/snapshot_roots.go:604`) takes the computer from the signed capability (`authorizeFileCAS`, `file_cas_http.go:235`, scope `event:append`, which runs the placement epoch and site fence of `event_capability.go:162`) and checks it before any write (`:620`), then records a root only if every named chunk is held (409 otherwise). The body names a computer; a capability for another computer is refused.
Why: the audit of section 1.1 found these routes sent by a guest and refused or mismatched at the door.
Proof: not proved on a site. Tests through a real relay and ingress in front of the real handlers (`internal/platform/relayed_p4_routes_test.go`), failure list per route: relayed for its method (the service answers, not the door); no capability refused by the handler whatever headers the guest forges; a capability issued for site-a presented from site-b refused and the service not reached; a capability for this computer naming another in the body refused; the other methods stay closed at the door. The parity table in `internal/siterelay/routes_parity_test.go` flips the row from closed to relayed. Deployed proof: a computer on the site completes a snapshot.
Replaced: the route being refused at the door.
Undo: revert; the row goes and snapshot registration from a site fails again.
