---
date: 2026-12-23
title: Site guest-release and Nix store retention parity (Node A disk recovery)
class: red
---
What: Moved `guestReleaseRetention` (`go-choir-guest-release-retention` service,
30-minute timer, and wrapper script), `nixRetention`
(`scripts/node-b-nix-retention`), `go-choir-nix-gc` (service, 4-hour timer,
and `go-choir-nix-gc-after-deploy` activation script), and the controller URL
selection from `nix/node-b.nix` into `nix/choir-site.nix`, the module both
Node B and Node A import. `choirSite.vmctlUrl`, `choirSite.guestReleaseRetention`
and `choirSite.nixRetention` are read-only internal options so `node-b.nix`'s
daily disk sweep and deploy preflight keep calling the same derivations. On a
non-home site, `go-choir-vmctl` now creates `/run/go-choir-vmctl` as its own
root-only `0700` `RuntimeDirectory` (rejecting symlinked parents), sets
`VMCTL_LOCAL_SOCKET=/run/go-choir-vmctl/local.sock` and
`CHOIR_INTERNAL_AUTH_MODE=enforce`, and serves `GET /internal/vmctl/guest-releases`
on that host-local unix socket only (never on the tunnel mux, which stays
`/health` plus signed home instructions). The local route fails closed unless
`hostauth.Enforcing()` is true and requires a unix-socket transport,
`X-Internal-Caller: true`, and the host internal token; it reads
`HostController` records, VM state directories, and the manager's own release
usage to answer `in_use` (running releases plus stopped persisted VM releases
marked `pinned_by: "site-persisted"` so past-window retention never deletes
them; `complete:false` monotonically on any unreadable/corrupt VM state) and,
only when `complete:true`, a sorted `known_vms` list of live, recorded, and
state-dir VMs (`vm-*`, `service-*`, `candidate-*`). The site's release-retention
wrapper exports `GO_CHOIR_VMCTL_UNIX_SOCKET=/run/go-choir-vmctl/local.sock`
instead of a tunnel URL, requests `http://localhost/internal/vmctl/guest-releases`
over that socket, and its unit wants/orders after `go-choir-site-secrets.service`
so the internal-token header credential exists. On a site,
`scripts/node-b-guest-release-retention` fails closed on releases, bases,
tools, and jails whenever `complete:false` (and skips jail pruning whenever
`known_vms` is absent, never falling back to `ownerships.json`); on home,
where the answer has no `known_vms`, it keeps the exact `ownerships.json`
behavior. Both the running-Firecracker guard and the
`/proc/mounts` guard remain unconditional. The daily `go-choir-disk-gc` sweep
remains Node B's own.

Why: Node A (`51.81.93.94`) reached 99% root disk (`932G / 953G`, 17 GiB free)
because `go-choir-service-release-retention` lived in `choir-site.nix` while
guest-release retention and Nix GC remained inside `node-b.nix`. The live
audit found 863 GiB (`402` directories) in `/var/lib/go-choir/guest-releases`,
70 GiB of stale jails in `vm-state/.jail`, and 159 NixOS system generations
rooting old guest images. Both hosts import `choir-site.nix`; the units belong
there so a site gets the same 30-minute release/jail sweep, 4-hour Nix store
GC, and 10-minute post-deploy GC as home. A site has no ownership registry and
its controller is not on loopback, so the first site-only wiring (tunnel URL)
could not answer retention (404/403 from the tunnel) and could never prune
stale jails; the host-local unix socket plus `.known_vms` makes site retention
actually reclaim space while never pruning a live or stopped known computer's
jail.

Proof: Not proved on staging yet (not deployed). Local verification in the
lane: `go test -race -count=1 ./internal/vmctl ./cmd/vmctl`, including
`site_guest_releases_test.go` (real site-mode unix socket auth/state test,
tunnel mux 404 check, and an end-to-end run of the real
`scripts/node-b-guest-release-retention` against the live socket proving
running/stopped known releases and jails stay while the old unreferenced
release and orphan jail are removed); guest-release-retention behavioural suite
(home `ownerships.json` path plus new site `.known_vms` cases and wiring
assertions); `scripts/test_node_b_disk_policy.py`;
`scripts/test-home-role-eval.py`; `scripts/test-host-module-eval.py`;
`scripts/test-state-paths-eval.py`; nix evaluation of `go-choir-b`,
`go-choir-autoputer-vm` and a non-home `choir-site.nix` site;
`scripts/check-entries`; `scripts/check-doc-standing`; and
`scripts/check-guest-security-epoch`. Deployed proof of Node A reclaiming
space is still required after landing and applying the site configuration.

Replaced: The duplicate unit, timer and activation definitions that existed only
in `nix/node-b.nix`; the site's earlier tunnel-URL wiring for retention. On
home the unit definitions, `ownerships.json` jail behavior, and vmctl runtime
directory are unchanged; the release-retention script gains only the optional
unix-socket transport and authoritative `.known_vms` branch. `node-b.nix` still
keeps its daily disk sweep and off-host backup.

Undo: Revert this commit (red; rollback: revert). Node B keeps its units and
behavior; a site returns to no guest-release retention, no Nix retention and no
post-deploy GC, and loses the site-mode host-local guest-releases route and
`.known_vms` branch (site retention would again be unable to prune).
