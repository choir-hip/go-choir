# Cold move: runbook and requirements

Station M5 of [the multi-host design](../design/multi-host-2026-12-02.md).
What is built and what is not: [the change entry](../changes/2026-12-03-cold-move.md).
**Only the drill computer is moved with this** (owner, 2026-12-02: the drill
account, never the paper or the owner's computers). That is the rule of this
page, not an allowlist in code. The route that moves a computer is operator-only:
`isInternalCaller` (`internal/vmctl/handlers.go`) needs a loopback or unix-socket
transport and the host-internal credential, `placement.Relayed` refuses a request
that came through a relay, and the proxy does not forward `/internal/vmctl/`.

Run everything from a shell on home (Node B). `$TOKEN` is the host-internal
credential read from its file on the host; never paste it into a file or a log.

## What a stuck move is, and what the mover will not do

"Not known to be running" is never "stopped", and the credential fence does not
stop a VM from writing its local image. So the mover restarts the source only
after the target site CONFIRMS the computer is not running (the site's stop
answers 200 only when the manager does not track it and no Firecracker process
of that VM id exists, and it records that nothing at that placement epoch or
below will start there again), after the rollback's guarded write
(`placement.Store.Rollback`: state moving, this epoch, this target) and after
the gateway acknowledges the new epoch. If the target cannot be reached, a
start is still in flight (the site's stop waits for it), or a process cannot
be accounted for, the receipt says `stuck`, the row still reads `moving`, the
proxy answers its typed 503 and **the source stays down**. Boot recovery does
the same: a target it cannot read, that says it cannot tell, or that is still
booting is waited on until `RecoverDeadline` (5 minutes) and then left stuck;
only a target proven not running is rolled back. If the gateway does not
acknowledge the rollback's epoch the row is already `placed` on the source
(there is no hold any more), the target is proven down, and the source is still
not restarted by the mover: the receipt says so. To finish a stuck move: make
the site answer, then restart home's vmctl or repeat the move request.

On a site, a vmctl restart does not lose what it started: it keeps a record
(computer, VM id, placement epoch, boot epoch, host URL) in its state file,
re-adopts a surviving VM it recorded, kills and confirms one it cannot adopt,
and leaves one it has no record of alone; every operation on a VM it cannot
prove down answers 409. A site is `site` mode unless `VMCTL_ROLE=home`, or its
site id is `node-b`, or it has no site id and holds the control database (Node B
today: `choirSite.siteId = null` and `CHOIR_PG_CONTROL_DSN` set), so Node B stays
home with no host change and an unset or mistyped id on a site is a site.

## Stuck, by kind: what shows, what retries it, what you do

A stuck move is loud: a log line at error priority (`<3>COLD-MOVE-STUCK
computer=... kind=...`), `cold_move_stuck` (a count) in vmctl's `/health`, and
the receipt (`GET .../move`: `outcome: stuck`, `stuck_kind`). It is retried: a
resolver runs every minute, for every computer at once, and a stuck kind clears
with no restart of vmctl as soon as its cause does. The host alert sweep
(`scripts/node-b-host-alerts`) reads failed units, payments and the drive copy,
not vmctl's journal or health: it does NOT see this yet (a follow-up: a
oneshot that fails while `/health` reports `cold_move_stuck` above zero).

| `stuck_kind` | The row | What it means | The resolver | You, if it does not clear |
| --- | --- | --- | --- | --- |
| `target_unproven` | `moving` | the target cannot be read, cannot say, or is booting | asks again; forward if it runs healthily at the epoch, rollback if proven down | make the site answer (its vmctl, the tunnel); if its process table is unreadable, fix that; never edit the row |
| `complete_pending` | `moving` | the target runs the computer and the completion cannot be written | retries the completion (the target is never stopped for this) | fix the control database or the gateway |
| `ack_pending` | `placed` on the source | the rollback is written, the target is down, the gateway has not acknowledged the epoch | pushes the epoch again, then restarts the source | start the gateway; the source restarts by itself |
| `source_down` | `placed` on the source | the source could not be restarted, or could not be proven not running | restarts it once the endpoint says it is not running | find the process the host cannot account for (`LiveFirecrackerVMs` unreadable, an untracked Firecracker): stop it by a signed stop instruction (site) or `/internal/vmctl/stop` (home), then it restarts |

## Before the first move (the lead, once)

1. A site key pair. On home: `openssl genpkey -algorithm ed25519 -out home-instruction.key`
   and `openssl pkey -in home-instruction.key -pubout -out home-instruction.pub`.
   The private key goes in a root-only file named by `VMCTL_INSTRUCTION_KEY_FILE`
   in home's vmctl environment; the public key goes to the site as
   `/etc/choir/home-instruction.pub` (or `VMCTL_HOME_INSTRUCTION_PUBKEY_FILE`).
   Never in this repository.
2. `VMCTL_SITE_ENDPOINTS=<site id>=<URL of the site's vmctl over the tunnel>` in
   home's vmctl environment. The site's vmctl port must accept the tunnel from
   home's address only.
3. The site's row in `sites`, state `active` (it starts `joining`):
   `POST /internal/vmctl/sites/<site>/state {"state":"active","expected_epoch":N}`.
4. The site is ready: the checklist "What a site host must provide" below, the
   site's vmctl in site mode (its journal says `SITE MODE`), the N2 relay and
   R1 relayed-guest identity in place (below), the same guest release on both hosts.
5. Home reports every fence active: `GET /health` of the gateway and of corpusd
   show `placement_fence.active: true` (the move refuses otherwise, typed).
6. Not between 02:30 and 03:00 UTC.

## Find the drill computer and look before moving

```
curl -s -H "X-Choir-Internal-Token: $TOKEN" http://127.0.0.1:8083/internal/vmctl/placements
```

Pick the drill account's computer id (`$C`). It must read `state: placed`,
`site_id: node-b`. Record the epoch.

## There: Node B to the site

```
curl -s -X POST -H "X-Choir-Internal-Token: $TOKEN" \
  -d '{"target_site":"<site>"}' \
  http://127.0.0.1:8083/internal/vmctl/computers/$C/move
```

The answer is 202; the move runs in the background. Watch it:

```
curl -s -H "X-Choir-Internal-Token: $TOKEN" http://127.0.0.1:8083/internal/vmctl/computers/$C/move
```

`in_flight` is true while it runs; `receipt.outcome` is `in_progress`, then
`moved`, `rolled_back` or `stuck`. A busy computer answers `409` busy: wait for
it, or add `"allow_busy":true` only as the owner's explicit act.

Check (all of them):

- the placement reads `placed`, `site_id: <site>`, `epoch` = the moving epoch
  (one above the epoch you recorded; the swap does not bump it again);
- the receipt: `tape_head_before` and `tape_head_after`, `image_sha256_source`
  equal to `image_sha256_target`, `epoch_before`, `epoch_moving`, `epoch_final`,
  `steps` with a timing each, `paused_millis`;
- through choir.news, as the drill account: a page loads, a turn runs, a model
  call answers, the head advances with the new epoch in its receipt, no
  obligation closed as "interrupted by a restart";
- on the site the VM is running and on Node B it is not; Node B still holds the
  image as `data.img.superseded.json` with the epoch (never deleted here).

**Rollback of this step.** The move rolls itself back on any failure before it
completes: the row is written back to `placed` on Node B at a higher epoch and
the computer is restarted there. If the receipt says `stuck` the row still
reads `moving` (the proxy answers the typed 503 after its hold): restart home's
vmctl (boot recovery resolves it from the row: forward if the site already runs
the computer, otherwise back to Node B) or call the same `move` request again.
After the move completed, "rollback" is the move back (next).

## Back: the site to Node B

```
curl -s -X POST -H "X-Choir-Internal-Token: $TOKEN" \
  -d '{"target_site":"node-b"}' \
  http://127.0.0.1:8083/internal/vmctl/computers/$C/move
```

Same checks. Both receipts are kept on home beside the ownership state, in
`cold-moves/<computer>.<move id>.json`; compare them: the image checksum of the
move back equals the one of the move there (nothing changed the image while the
computer slept), and each move's `tape_head_before` is the previous move's
`tape_head_after` or later. Only then, by an explicit later act, remove the
superseded images (not done by this station).

## What can go wrong, and what you see

| You see | It means | You do |
| --- | --- | --- |
| `409` busy | the guest refused its planned-restart marker | wait, or the owner's `allow_busy` |
| `409` the target cannot take the computer | preflight: site not active, no disk or memory, release missing | fix the site; nothing changed |
| `409` the placement fence is not active | a home service reports no fence | wait for the gateway to load; nothing changed |
| `502` `rolled_back: true` | a step failed and the computer is back on the source at a higher epoch | read `receipt.error`; move again |
| `502` `stuck: true` | the rollback could not be written (fence, database) | fix it; restart home's vmctl or repeat the request |
| the proxy answers a typed 503 for the computer | the row reads `moving` longer than the hold | same as `stuck` |

## What a site host must provide (checked by the lead before the first VM starts there, read only)

From `internal/vmmanager` and `nix/choir-site.nix`. vmctl is iptables-only: it
never calls `nft`, `tc`, `mount` or `cp`.

- Binaries on vmctl's PATH or in `/run/current-system/sw/bin`: `ip`, `iptables`,
  `ip6tables` (the nft shim is fine; none at all means no VM starts: a failure
  of any rule in `ensureGuestEgress`, `ensureTap` or `ensureNAT`,
  `internal/vmmanager/hostfirewall.go`, `guest_egress.go`, `manager.go:3862-3877`),
  `mkfs.ext4`, `resize2fs`, `git`, `debugfs`, `firecracker` (a static build) and
  `jailer`. `nix/choir-site.nix` does not add `iptables`, `ip6tables`,
  `iproute2`, `git` or `debugfs` to the unit's PATH: confirm them.
- Commands vmctl runs: `ip link show`, `ip tuntap add dev T mode tap user U group U`,
  `ip link set T up`, `ip addr add <host>/30 dev T`, `ip link del T`;
  `iptables` (`-S -N -X -F -C -A -I -D`) in filter, nat and mangle; `ip6tables
  -t mangle` (a guest IPv6 drop; failure blocks the start); `jailer --id
  --exec-file --uid --gid --chroot-base-dir --new-pid-ns --cgroup-version 2
  [--parent-cgroup --cgroup ... --resource-limit no-file]`.
- Kernel: `/dev/kvm` (0660 root:kvm), `/dev/net/tun`, modules or built-ins for
  `ip_tables`, `xt_conntrack`, `xt_connlimit`, `xt_addrtype`, `xt_multiport`,
  `xt_comment`, `xt_owner`, DNAT, MASQUERADE, `nf_conntrack`; cgroup v2 with the
  cpu, io, memory and pids controllers; `/proc/sys` writable
  (`ip_forward=1`, per tap `route_localnet=1` and `accept_local=1`: without
  `route_localnet` the DNAT to loopback is dropped silently).
- Paths: `VM_STATE_DIR` (`/var/lib/go-choir/vm-state`, root 0750) with
  `<vm>/data.img` and `.jail`, on one reflink filesystem (btrfs or XFS) for
  `.jail`, the state and the template directory; guest images under
  `/var/lib/go-choir/guest*` read-only; the unit's `system-choirvms.slice` active
  and empty, `.../vms` made by vmctl at 0755 and outside vmctl's own cgroup;
  jailer uids 900000 to 904095 free.
- Capabilities of the unit: `NET_ADMIN SYS_ADMIN MKNOD CHOWN SETUID SETGID
  DAC_OVERRIDE FOWNER KILL SETPCAP`, `ProtectKernelTunables=false`,
  `PrivateDevices=false`.
- Firewall. vmctl installs per tap, in INPUT at position 1, an accept for
  guest to `127.0.0.1` on **seven** ports (8082, 8083, 8084, 8086, 8087, 8088,
  8089; `internal/vmctl/guest_reach.go` and `internal/vmmanager/hostfirewall.go`),
  DNATed from the tap's host address. The design says five. A native nftables
  ruleset that drops tap traffic to host services applies on top of vmctl's
  rules, so it must allow `iifname "vm-*" ip daddr 127.0.0.1` to the relay's
  ports, or no guest reaches its relay. On a site nothing but the relay listens
  on them.
- Environment (`nix/choir-site.nix`): `VM_KERNEL_IMAGE`, `VM_STATE_DIR` (required by
  `Validate()`), `VM_FIRECRACKER_BIN`, `VM_JAILER_BIN`, `VM_JAILER_FIRECRACKER_BIN`,
  `VMCTL_JAILER=on`, `VMCTL_JAILER_ONLY`, `VMCTL_JAILER_CGROUP_PARENT`,
  `VMCTL_SITE_ID` (a site id that is not `node-b`: this is what puts vmctl in
  site mode), plus `VMCTL_HOME_INSTRUCTION_PUBKEY_FILE`. If the jail slice is
  missing VMs launch direct and unconfined and the log says `JAILER UNAVAILABLE`.
- Data image: an image arriving by the move is written in place, not by reflink;
  a site on a filesystem without reflink only loses the speed of the template
  clone and of `capture-data-image`.

## What home accepts from a relayed guest (built by station R1)

The guest on the site calls the five home services by the same kernel-argument
URLs. N2's ingress (`internal/siterelay/ingress.go`) verifies the site's
signature and forwards the listed routes (`internal/siterelay/routes.go`, default
deny) with `X-Choir-Relayed-Site` and `X-Choir-Relayed-Guest` (`<site>/<address>`).
Every service resolves a request to a guest identity through one rule
(`internal/guestident`, wrapped around each service by `server.NewServer`):

- **Trust.** The pair is read only from a connection whose source is the
  ingress's address, home's tunnel address (`guestident.DefaultIngressIP`,
  `10.66.0.1`; `nix/choir-site-seam.nix` `homeAddress`, pinned equal by a test;
  never loopback). Nothing can present that source but a process on home: a
  guest on home is dropped at its tap unless its source is its own address, a
  guest or host on a site arrives over the tunnel from the peer's address and
  reaches only the ingress ports. The same headers from any other guest are a
  typed 403 before any route runs; from a loopback or socket peer they are
  ignored. The ingress strips every `X-Choir-Relay*` header from what it
  forwards before it sets the two (`ingress.go:89-91`, `proto.go:112`).
- **Key.** A guest is (site, address). vmctl keeps `placement.site_guests`, filled
  by the mover from the target's reported guest address, and binds a relayed
  guest only while the computer's placement is at the epoch it was bound at and
  serves that site (`placement.ServesRelayed`). The same address on home and on
  two sites binds three computers, or none.
- **Site equals placement.** corpusd (the signed capability on every bearer
  route, the envelope exchange, the tape head swap, key delivery, renewal) and
  the gateway (every bearer route) refuse a relayed call unless the relayed site
  is the placement's: `placed` there, or `moving` with that site as the target
  (the booting guest). Typed 403 `placement_site_mismatch`; a computer with no
  row is refused. The bearer's epoch check is unchanged.

| Service (port) | Routes relayed | How the guest is known |
| --- | --- | --- |
| corpusd (8086) | `credentials/exchange`, `consume`, `renew`; `keys/realization-delivery`; `events/head`, `replay`, `payload`, `append`, `pin`; `keys/escrow`, `escrow/status`, `escrow-public-key`; `files/root`, `roots`, `chunks/*`; `checkpoints`, `checkpoints/list`; `verifier-key/preflight`; `route-projection-certificates`; `platform-updates/blob/*`; `self-development/mode`, `consensus`, `package-publish` | the envelope or signed capability (epoch-bound), plus the site check |
| corpusd | `/internal/platform/captures*`, `objects`, `published/*`, `opeds`, `notices`, `oped-verdicts`, `publications/versions/*` | (site, address) bound by vmctl, as for a home guest; the owner and computer a write names must be the binding's |
| gateway (8084) | `inference`, `judgments`, `search`, `source-api`, `fetch`, `provider/anthropic/*` | the bearer, pinned to `site/address` at first use, plus the site check |
| vmctl (8083) | `computers/capsule-reservations`, `computer-version-routes/resolve`, `GET /health` | (site, address) |
| proxy (8082) | `POST /internal/platform/texture/publications` | (site, address); see below |
| maild (8087) | `GET /api/email/messages/*` | (site, address) bound to the asserted owner |

Left closed at the ingress (and refused again inside the service for any request
that carries a relay header, `placement.Relayed`): the issuer
(`credentials/issue`), the gateway's issue, ensure (import) and forget, the
mover's epoch push, `platform-updates/offer`, lifecycle control, key unwrap
requests and transparency head, `verifier-key/repin`, `checkpoints/verdict`,
tape bundle, host builds, packages, listings, account purge, artifact gc, vector
import, every vmctl route but the two above, every other proxy and maild route,
the gateway's models, spend, breakers and host judgments, and `search-leads`
(the research desk calls it; not in the table, so degraded rather than opened).

What a compromised site can do: see the change entry
`docs/changes/2026-12-03-relayed-guest-identity.md`.

Known gaps. The proxy's publication route passes the door, but a relayed guest
cannot publish through it: the publish path reads the document and revision from
the guest's own URL, which home cannot dial on another site; it answers 403.
The Anthropic relay serves only an identity already pinned, and a relayed
identity is pinned at its first use on another route (the host cannot attest an
address it does not know). The mover binds the guest's address from the site's
status; a site that reports none leaves the address-only routes closed (the boot
and the bearer routes do not need it).
