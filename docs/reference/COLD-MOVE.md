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
the site answer, then the resolver (every minute) finishes it, or restart home's vmctl to run it at once. A request to move again is refused while the row says stuck.

On a site, a vmctl restart does not lose what it started: it keeps a record
(computer, VM id, placement epoch, boot epoch, host URL) in its state file,
re-adopts a surviving VM it recorded, kills and confirms one it cannot adopt,
and leaves one it has no record of alone; every operation on a VM it cannot
prove down answers 409. A site is `site` mode unless `VMCTL_ROLE=home`, or its
site id is `node-b`, or it has no site id and holds the control database (Node B
today: `choirSite.siteId = null` and `CHOIR_PG_CONTROL_DSN` set), so Node B stays
home with no host change and an unset or mistyped id on a site is a site.

## Stuck is a column of the placement row

A move that cannot finish or undo itself says so in the row (`stuck`), in the
write that claims the rollback where it can. The resolver (every minute, every
computer at once), vmctl's `/health` (`cold_move_stuck`, a count) and the error
priority log lines (`<3>COLD-MOVE-STUCK computer=... kind=...`) read the rows
and nothing else; a receipt file is a report and losing it loses nothing. The
host alert sweep (`scripts/node-b-host-alerts`) reads failed units, payments and
the drive copy, not vmctl's health: it does NOT see a stuck move yet (a
follow-up: a oneshot that fails while `/health` reports `cold_move_stuck` above
zero).

| `stuck` | The row | It means | The resolver | You, if it does not clear |
| --- | --- | --- | --- | --- |
| `target_unproven` | `moving` | the target cannot be read, cannot say, or is booting; or the fence is not ready for the claim | asks again; forward if it runs healthily at the epoch, rollback if proven down | make the site answer (its vmctl, the tunnel); never edit the row |
| `complete_pending` | `moving` | the target runs the computer and the completion cannot be written | retries the completion (the target is never stopped for this) | fix the control database or the gateway |
| `tape_ahead` | `moving`, or `placed` after the claim | the tape head moved since the quiesce: the target appended, so the source must not run | none: it needs a person | decide which copy is the computer: finish forward (the target is the copy) or, knowing the target's appends are to be discarded, clear by hand |
| `rollback_pending` | `placed` on the source | the claim is written; the target is not yet proven down, or the gateway has not acknowledged, or the image is not back, or the source is not yet running | does each remaining step again (target stopped and proven down, acknowledgement, image restored, source started) | find what blocks the step the log names (a process the host cannot account for, the gateway); the source starts by itself |
| `no_target` | `moving` | a row from before targets were recorded (none exists today: every placement is `placed` at epoch 1) | none | resolve by hand |
| `aside_pending` | `placed` | the move's intent to put the source image aside is recorded, and no move wrote its row (a crash in the preparation, on any site) | puts the image back and restarts the source | none needed |
| `supersede_pending` | `placed` on the target | the move completed and the image it left on the source is not yet marked superseded (its name is `data.img.moved-<epoch>` until then) | marks it superseded, from the row (the source is named in its reason) | make the source's host answer |

A new move is refused over any row that says stuck (`ErrMoveStuck`): the resolver
finishes the old one first, and no one repeats a request to resume it.

The order of a rollback is fixed: the guarded row write first (placed on the
source at the next epoch: it fences the target and makes a completion
impossible), then the target is stopped and proven down, then the gateway
acknowledges, then the source's image goes back under the name every start
opens, then the source starts. While a move holds the image it is not at
`data.img`: it is `data.img.moved-<move epoch>` and `data.img` is an empty
directory (vmmanager creates a fresh image when the file is simply absent), so
a start, however late, boots nothing.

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
   site's vmctl in site mode (its journal says `SITE MODE`), the N2 relay
   requirements met (below), the same guest release on both hosts.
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
| `502` `stuck: true` | the rollback could not be written (fence, database) | fix it; the resolver retries, or restart home's vmctl |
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

## What home must accept from a relayed guest (requirement for station N2)

The guest on the site calls the five home services by the same kernel-argument
URLs. N2's ingress (`internal/siterelay/ingress.go`) passes `GET /health` to
vmctl and forwards the other four ports with `X-Choir-Relayed-Site` and
`X-Choir-Relayed-Guest` (`<site>/<address>`); no service reads those headers.
For a cold boot and normal running, a guest on a site calls (host side:
`internal/platform/guest_reach.go`, `internal/gateway/guest_reach.go`,
`internal/vmctl/guest_reach.go`; guest side as named):

| Service (port) | Routes | When | Needs today | Relayed today |
| --- | --- | --- | --- | --- |
| corpusd (8086) | `POST /internal/computers/credentials/exchange`, `.../consume` (guest: `internal/selfdev/credentials.go:109,203`, from `internal/autoputer/run.go:357`) | cold boot | the credential envelope in the body; bearer for consume | accepted (no source check) |
| corpusd | `POST /internal/computers/keys/realization-delivery` (`internal/autoputer/key_delivery.go:48`, `run.go:416`): the disk key | cold boot | bearer issuance token at the admitted epoch; the key release reads the placement | accepted |
| corpusd | `GET /internal/computers/events/head`, `GET .../events/replay`, `GET .../events/payload`, `POST .../events/append`, `POST .../events/pin` (`internal/computerevent/http_client.go:130,153,239,268,341`) | cold boot and running | bearer capability at the epoch | accepted |
| corpusd | `.../keys/escrow*`, `.../files/root*`, `.../files/chunks/*`, `.../checkpoints*`, `.../credentials/renew`, `.../platform-updates/blob/*`, self-development routes | running | bearer | accepted |
| corpusd | `/internal/platform/captures*`, `objects`, `published/*`, `opeds`, `notices` (`internal/researchtools/*`, `internal/agentcore/platform_feed.go:172-187`) | running | tap-bound guest by source address (`internal/platform/authority.go:49-100`) | **refused**: the tunnel address is not a guest |
| gateway (8084) | `POST /provider/v1/inference`, `/judgments`, `/search`, `/source-api`, `/fetch`, `/provider/anthropic/*` (`internal/gatewayruntime/provider.go:361`, `jev.go:89`, `search/search.go:185`) | running | bearer pinned to the peer address (`bearer_binding.go:190`, `guest_reach.go:85-114`) | **refused** |
| vmctl (8083) | `POST /internal/vmctl/computers/capsule-reservations`, `GET /internal/vmctl/computer-version-routes/resolve` (`internal/autoputer/capsule_host_memory.go:74`, `run.go:1101`) | running | tap address bound to a computer (`guest_reach.go:35-48`) | **refused**; ingress passes only `/health` |
| proxy (8082) | `POST /internal/platform/texture/publications` (`internal/agentcore/story_publish.go:515`) | running | `boundProxyGuest` (`guest_authority.go:55`) | **refused** |
| maild (8087) | `GET /api/email/messages/{ref}` (`internal/maildesk/http.go:38`) | running | tap-bound owner (`maild/api.go:126-150`) | **refused** |

What home needs, for N2 (not built by M5): one resolver that reads the pair
(`X-Choir-Relayed-Site`, `X-Choir-Relayed-Guest`) only when the connection comes
from the tunnel address; lookups of a guest by (site, address) in vmctl's
`lookup-guest`, corpusd's `bindTapCaller`, the gateway's bearer pin, the proxy's
`boundProxyGuest` and maild's owner binding (guest pools of two sites collide);
vmctl's ingress allowlist widened to the two guest routes only after that;
the relayed site equal to the placement's site on every relayed call (the
bearer's epoch is already checked); the issuer, fence-push and import routes
left closed to relayed requests (`placement.Relayed`). The move itself needs
only the first two rows' routes for the boot (credential exchange and key
delivery, the head and replay) plus `/health`: with those the guest boots and
reports healthy, which is what the mover waits for. The move to a site fails
safely, by rollback, until they exist.
