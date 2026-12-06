# The service VM kind

Standing: undecided | kind: wanted | settled-by: nothing yet; one agent's reading of the code at origin/main c10d7da6d on 2026-11-28, revised after a five-member panel (all REVISE, all keep option C, section "Panel reading, 2026-11-28"), and revised again on 2026-12-02 for the owner's rulings of 2026-12-01 and 2026-12-02; the owner has answered three of its four questions and not yet accepted the design

Station I4 of [infrastructure after Exact](../definitions/choir-infrastructure-after-exact-2026-11-28.md),
read with [the start facts](../evidence/infrastructure-start-facts-2026-11-28.md),
[the ontology](../computer-ontology.md) and
[the resource fabric](resource-fabric-2026-10-31.md). Nothing here is built.

**Revised 2026-12-02** for the owner's rulings (recorded in the mission's
`owner_rulings`): the lander does not run on Node B, and landings now verify
on GitHub Actions, so the lander is no longer a tenant; the tenants are the
builder, then Mike; services are for the platform only, with user apps a
later attachment that needs no redesign (section 2, `principal`); network
reach is strict (default accepted 2026-12-01); computers and services will
move between hosts, and desktops will be hosts. Placement, moving a service
and the host contract are in [multi-host](multi-host-2026-12-02.md), which
supersedes this document's old section 9.

The owner (2026-11-27): "we can run arbitrary VMs inside the choir platform,
including builder and lander, or utilities like podcast transcription or
whatever. And this can extend later to users using selfdev to build
freestanding apps (that they pay to deploy and maintain)".

## The frame

**Object: what is it?** The platform already has a computer with no person,
the paper (`internal/vmctl/platform_computer.go:11-16`). It boots only with a
credential envelope when corpusd is configured
(`internal/vmctl/ownership.go:1689-1691`), needs an immutable route
(`internal/vmctl/route_authority.go:325-328`) and runs a guest that writes a
tape. The ontology also allows a computer owned by "a service account"
(`docs/computer-ontology.md:39-40`), but that is still a computer with an
identity and a tape. A service VM has neither. It is not a realization either:
in the ontology a realization is a computer's replaceable machine state
(`docs/computer-ontology.md:414`). And it is not the fabric's leaf, which
has one expiring lease and returns proposed acts to a writer
(`docs/design/resource-fabric-2026-10-31.md:454-460,507-515`). So it is a
**new platform object: platform infrastructure that runs as a VM**.

**Single writer: who may make one?** A create API would make vmctl a second
authority for machines that no tape records. The platform's changes already
have one writer, a commit on main. So services are declared in nix, and vmctl
owns only their lifecycle state.

**Deletion first: what already does the job?** vmmanager boots any image
(`internal/vmmanager/manager.go:1286-1310`), and taps, the jailer, boot claims
and the crash-loop hold exist. But blank fields, reattach, the jailer selector
and reclaim all default to computers. So the design is a **service launch
path in vmmanager and a service registry in vmctl** that reuse that machinery
explicitly and never fall through to a computer default.

**The limit case.** Many users' paid apps need an owner act on a tape and a
payment, not a nix file. The record's `principal` is `platform` only, so that
step later adds a new value, `computer:<ComputerID>`, not a new kind. That
value brings: placement checked against that computer's owner's trust
([multi-host](multi-host-2026-12-02.md), section 5); secrets from the
per-computer vault; network reach granted by the owner's act on that
computer's tape; cost charged to that owner; and declaration by that act
instead of a commit on main. The record, the launch path, the moves and the
accounting stay as they are (owner, 2026-12-01: "just make it correctly
abstracted for such capabilities to come later seamlessly").

**Docs this changes, once the owner accepts it:**
- The ontology gains a "service VM" term beside host and platform computer.
- I5's scope says "a second VMKind". It should say "a second kind of VM, in its
  own registry", because this design adds no `VMKind` value (section 2).

## Options

| | A. A computer with no person | B. A unit of the host's nix config | C. A second kind in vmctl, declared in nix (recommended) |
|---|---|---|---|
| What it is | an ownership row with a pseudo-user, like the paper | a microvm.nix guest run by systemd, as Node A's runner VM is today | a service record in its own file; vmctl launches it through a service path in vmmanager from an image nix built |
| Costs | a tape, a credential envelope, a route, the autoputer guest, ring walk, idle sweep, account deletion; or those checks bypassed, which the mission names as goodharting | on Node B, a Firecracker guest vmctl does not own is reaped on second sight (`internal/vmctl/host_capacity.go:165-170`); no vmctl record, so the acceptance ("ask vmctl to start one") fails; no path to users' apps | a launch policy, a tap policy, a registry, a pressure order and a deploy classification, each new code and each security- or capacity-relevant |
| Restart rule | the computer's marker protocol, which a non-Choir image cannot speak | systemd's | its own (section 3) |

A is the goodhart the mission names. B is how Node A runs today. It is the
fallback if C fails review, and it does not grow into users' apps.

## 1. What a service VM is

A long-running Firecracker VM the platform runs for itself: a name, a
nix-built image, a size, one persistent disk. vmctl starts it, keeps it
running, restarts it after a crash or onto a new image, and reports its
state. It has no ComputerID, owner, tape, state.db, session, route, gateway
token, desks or self-development. The platform never resumes anything inside
it; each tenant closes its own interrupted jobs before it accepts new work.

## 2. The record

The record is a second file, `services.json`, beside `ownerships.json`. It is
not a new `VMKind` in `ownerships.json`. That file's loader drops a row with no
user (`internal/vmctl/ownership.go:851`) and keys rows by user and desktop
(`:884`), and every computer path walks that map.

| Field | Meaning |
|---|---|
| `name` | `[a-z][a-z0-9-]{1,30}`; the VM id and state directory are `service-<name>` (a valid jailer id, `internal/vmmanager/confinement.go:253`) |
| `principal` | `platform`, the only value now; `computer:<ComputerID>` later, for a person's app |
| `site` | where it may run: a site id or a site class; the placer writes its placement in the shared `placements` table ([multi-host](multi-host-2026-12-02.md), section 2) |
| `image` | kernel, initrd, root, store disk and kernel parameters, with their digest; every field required |
| `vcpu`, `mem_mib`, `disk_gib` | from the catalog; disk grows only (`internal/vmmanager/manager.go:3385-3395` only grows), so a shrink is refused |
| `persistence` | `cache` (not backed up; may be dropped) or `kept` (backed up off the host; moved with a file manifest as its continuity proof) |
| `catalog_desired`, `operator_stop` | the catalog says running; an operator stop overrides it and persists across reloads and deploys until an operator start; removing an entry stops the service |
| `state`, `stopped_by`, `epoch`, `boot_claim`, `crashes`, `hold` | the same meanings as on a computer row, in service-owned code |
| `guest_url` | this boot's guest address, as for a computer (`internal/vmmanager/manager.go:1190`); allocation can hand back a different subnet at each boot (`:727-742`) |
| `image_running`, `image_pending`, `image_last_good` | digests, for the move and its rollback |
| `disk_generation` | a removed and re-added name adopts its old disk only if this matches; otherwise it refuses until an operator deletes the disk |

**The catalog.** The shared site module declares `services.<name>` and
writes one read-only file. vmctl reads that file at start from a path set per
host (`VMCTL_SERVICE_CATALOG`). The home's vmctl places each entry on a site
its `site` field allows; a site's vmctl runs only what is placed on it. An
empty catalog is data, not a switch: the kind's code always runs.

**Who may create one:** a commit on main, through CI and the deploy gate.
**Who may start or stop one:** a host caller of `/internal/vmctl/services/...`,
under the rule every control route uses (`internal/vmctl/handlers.go:1383-1388`).
No API key, guest or proxy route reaches these.

**Network identity** is the service's name. A caller asks vmctl for the
address, which changes. The service has no identity toward the gateway,
corpusd or maild.

## 3. Launch, restart and refresh

**Launch.** This is a vmmanager service launch path, refused rather than
defaulted:
- Every image field is required. Today a blank initrd or store disk inherits
  the computer's (`internal/vmmanager/manager.go:1290-1297`), and an empty store
  disk binds the canonical guest release (`internal/vmmanager/guest_release.go:264-286`).
- It runs jailed or not at all. Today a VM that matches no `VMCTL_JAILER_ONLY`
  token launches direct inside vmctl's unit
  (`internal/vmmanager/confinement.go:269-276`, `computer_select.go:33-52`,
  `nix/node-b.nix:1753`). The service path requires the jailer and refuses
  when it is off, unprepared or the VM slice is missing. It does not join a
  computer class to pass the selector.
- It builds its own kernel arguments: console, `ip=`, guest port, VM id and
  epoch. Today's computer arguments add the host service URLs
  (`internal/vmmanager/manager.go:2136-2168`); the service path omits them.
- It never reads a gateway token. The launch must not call the persisted-token
  fallback (`internal/vmmanager/manager.go:861-876,1078,1603`), and no credential
  disk is written.

**Every boot is cold**, with no memory snapshot. **A crash restart never
resumes work**: what ran inside is gone. Each tenant's boot marks every job
it finds unfinished as failed before it accepts new work, so a caller reads a
failure rather than a lost VM.
**A planned restart resumes nothing**, and there is no marker. Today `StopVM`
kills (`internal/vmmanager/manager.go:1323-1340`,
`receipts.go:56`). A graceful stop is new code: a guest shutdown request, a
stated timeout, then the kill.

**A vmctl restart** leaves the VM running (`nix/node-b.nix:1634`). In order:
1. vmctl loads `services.json` before its first reattach and its first sweep
   (`cmd/vmctl/main.go:298-303`). The sweep runs process reconcile at once
   (`internal/vmctl/ownership.go:1317-1326`).
2. Reattach passes the catalog image and service tap policy as overrides
   (`ReattachVMWithConfig`); today's empty config is filled with the
   computer's artifacts and size (`internal/vmmanager/manager.go:1554-1556`,
   `guest_release.go:329-341`) and gets computer tap rules (`manager.go:1622`).
3. Adoption is by process identity, unready if need be (`manager.go:1565-1583`),
   after vmctl answers health, so the deploy's 180-second wait
   (`.github/scripts/node-b-ci-deploy:560`) is not spent on it.
4. A failed `services.json` load does not exit vmctl (a failed ownership load
   does, `cmd/vmctl/main.go:39-46`): no service starts and reconcile reaps no
   `service-` process until it loads. Computer reaping is unchanged.
5. An open boot claim is closed and cold-booted once; a second in a row is
   failed and held.

**A deploy** does not refresh services: they never reach its selection
(`internal/vmctl/deploy_refresh.go:339-347`). A new catalog image moves the
service only after a drain:
the tenant refuses new work and answers when idle (a health answer is not a
fence); vmctl stops it gracefully and boots the new image; a boot that fails
health returns to `image_last_good`. A busy service is never killed for an
image; an operator can force it.

The probe has no work and needs no drain; the drain arrives with the builder.
**It is never reaped as idle**; pressure is the one exception (section 7).

**A wedge** is the computers' evidence, the port refusing connections for the
window (`internal/vmctl/wedge.go:44-78`), counted as a crash. **A planned host
stop** stops services gracefully after it snapshots computers
(`internal/vmctl/host_stop_hibernate.go:92`); they cold-boot after.

## 4. Images and the deploy

- **Where the modules live and how they classify.** In `nix/services/`.
  Every `nix/` path moves the guest digest (`scripts/guest-content-digest:58,63`)
  and an unknown `nix/*` path refreshes every active computer
  (`.github/scripts/deploy-impact-classify:117-127,421-427`). So the landing
  that adds the directory excludes it from the digest, classifies it host OS
  only, and checks no guest closure imports it. Wiring through `flake.nix`
  moves the digest once. The builder is new: the guest's always includes
  `nix/autoputer-vm.nix` (`flake.nix:554`).
- **What roots the image.** A running service boots from raw store paths,
  which are not GC roots. Retention keeps two system generations
  (`scripts/node-b-nix-retention:9-16,44-45`). Release tracking counts only
  computers with a `GuestRelease` (`internal/vmmanager/guest_release.go:471-476`).
  vmctl therefore holds a GC root for each of `image_running`,
  `image_pending` and `image_last_good`, and drops each root only after a
  verified move.
- **Rollback.** Every catalog change is a host deploy whose explicit vmctl
  restart (`.github/scripts/node-b-ci-deploy:553`; `nix/node-b.nix:1571`)
  loads the catalog. Host services have no automatic rollback (system map,
  section 2). A vmctl without the kind reaps services as orphans, so the
  order is: stop the services, then revert. Disks stay.

## 5. Checks that assume a VM is a computer

| File:line | What it assumes | For a service VM |
|---|---|---|
| `internal/vmctl/ownership.go:851`, `:884` | a row has a user; keyed by user and desktop | not reached: separate file |
| `internal/vmctl/ownership.go:1689-1691` | a boot needs an envelope (when corpusd is configured) | not reached: the service launch path |
| `internal/vmmanager/manager.go:1290-1297`; `guest_release.go:264-286` | blank artifacts default to the computer image | **refuse** on the service path |
| `internal/vmmanager/confinement.go:269-276`; `nix/node-b.nix:1753` | unselected VMs launch direct | **refuse**: a service runs jailed or not at all |
| `internal/vmmanager/manager.go:2136-2168` | kernel arguments carry host service URLs | not reached: its own arguments |
| `internal/vmmanager/manager.go:861-876`, `:1147` | a token falls back to `persist/gateway-token`; then a credential disk | not reached: never read |
| `internal/vmmanager/manager.go:1554-1556`; `guest_release.go:329-341` | reattach fills in computer artifacts | changes on the service path only: catalog overrides |
| `internal/vmctl/ownership.go:1001-1006` | reattach requires the route guard | allow on the service path |
| `internal/vmctl/host_capacity.go:165-170` | a live process with no ownership is reaped | **changes**: a process named by a service row is owned; while the registry is unloaded, `service-*` is not reaped |
| `internal/vmctl/host_capacity.go:123-140` | managed VMs get OOM score 500 or -400 | **changes**: a service gets a score above every computer |
| `internal/vmctl/host_admission.go:476-527`, `:601-606`, `:659-679` | need is measured or the default; make-room follows; an unknown sample admits; disk growth needs an existing image | not reached: service admission (section 7) |
| `internal/vmctl/pressure_reclaim.go:576-607`; `host_admission_make_room.go:163` | candidates are computer rows | **changes**: services are stopped first (section 7) |
| `internal/vmctl/warmness_policy.go:118-136`; `ownership.go:3891-3945` | class from the account; idle candidates | not reached |
| `internal/vmctl/retention_prune.go:482-486` | state directories `vm-*`/`candidate-*` | not reached: `service-*` |
| `scripts/off-host-backup.sh:282-283` | with no named computers, every `*/data.img` is backed up | **changes**: excludes `service-*` |
| `internal/vmctl/deploy_refresh.go:339-347`; `ring_walk_handler.go:138` | computers only | not reached |
| `internal/vmctl/guest_reach.go:35-47`, `:76-83`; `ownership.go:2873-2905` | a tap address binds to a computer | refuse: a service address binds to none |
| `internal/vmmanager/hostfirewall.go:182-205`, `:578-594`; `guest_reach.go:8-24` | every tap gets host service accepts, DNATs and DNS | **changes**: the service tap policy (section 6) |
| `internal/vmctl/host_stop_hibernate.go:92` | a host stop snapshots computers | changes: services are stopped gracefully |
| `internal/proxy/api_key_computer_authority.go:80`, `:133`, `:443`; `tape_follow.go:110` | an interactive computer | refuse (already) |
| `internal/proxy/compute_status.go:351`; `execution_identity.go:78-125` | computers; one host's receipt | not reached |

## 6. Network, secrets and storage

**The tap policy** has three parts. It is applied by its own constructor
whenever the tap is set up: at boot, at reattach and at a firewall rebuild.
The computers' constructor stays byte for byte as it is.
- Keep the anti-spoof drop (`internal/vmmanager/hostfirewall.go:583`), or a
  VM running lane code could take a computer's address and bind as it.
- Omit the host service accepts (`:584-586`) and their PREROUTING DNATs
  (`:196-199`); keep the host-to-guest DNAT for health and ssh.
- DNS and egress, per service. The probe has neither: no DNS rules (`:587-591`,
  `:200-204`) and no per-tap accept in `CHOIR-GUEST-TAPS` (`:171-174`), so it
  has no route out. The builder's reach is decided from its real
  dependencies (the Nix binary cache, perhaps nothing else), inside the
  existing egress floor (`internal/vmmanager/guest_egress.go:11-29`).

This changes a guest security surface (`nix/guest-security-surfaces.txt:120`).
Node B enforces the epoch gate (`nix/node-b.nix:142,3303`).

**Secrets, the gap.** A tenant's secret handed in on a read-only disk at
each boot has no rotation or audit. The probe and the builder need none.

**Persistence.** `service-<name>/data.img` survives restarts and deploys
and is wiped only by an operator act. A `cache` disk is not backed up. A
`kept` disk (Mike's database) is backed up off the host and moves with a
manifest of every file's path, size and SHA-256, equal before and after.

**Secrets.** Both vaults are missions to author now (owner, 2026-12-01: "The
vault is key infra. Choir needs that too anyway. Both vaults."). Until the
platform's vault exists, a tenant's secret comes only from a host file the
owner places.

## 7. Resource accounting

Admission bounds starts, not growth (`internal/vmctl/host_admission.go:33-39`).
So "people's computers win" holds only with these rules:
- **Service admission** has its own entry point. Its need is the full
  `mem_mib` plus VMM overhead, reserved for as long as it runs (a computer's
  lapses after its settle window). A missing sample refuses. Disk need is the floor (32 GiB and
  10%, `nix/node-b.nix:1977-1978`) plus the whole new sparse disk. A service
  start never makes room.
- **The pressure order.** Pressure reclaim and make-room stop running
  services before they hibernate any person's computer, and do not restart
  them while pressure lasts.
- **Limits.** `cpu.max` comes from its vCPUs (`internal/vmmanager/confinement.go:418-424`).
  `memory.high` is size plus headroom (`:414-416`), which throttles rather
  than caps. CPU and I/O weights are manager-wide (`:408-413`), so a per-VM
  weight is new code. Free-page reporting is on (`nix/node-b.nix:1838`);
  whether a service image gives memory back is unproved.
- **Shared pools.** The same subnets (`internal/vmmanager/manager.go:727-742`)
  and disk floor as people's computers.

Each tenant's budget is measured, not assumed: available memory less the floor,
the nightly backup (up to 12 GiB, `nix/node-b.nix:447`) and the computers'
use.

## 8. The tenants

The lander is no longer a tenant. Landings verify on GitHub Actions by
default (`docs/changes/2026-12-01-land-verify-on-actions.md`), and the owner
does not want it on Node B (2026-12-01: "I don't think we should run the
lander on node b. Not if we don't have to"). The agents guest on Node A or
the Mac is the fallback, at the lead's judgment.

**The Nix builder (first tenant)** adds a signing key (the vault gap made
real), inbound ssh from Node B's nix daemon and a store disk that is `cache`;
it runs on Node A, and Node B must still build alone (I8).

**Mike (second tenant)** adds a database of real data, so a `kept` disk;
secrets; an inbound route from the edge for its own hostname; and an unknown
memory need (I9). Mike's three workstations are kept and migrated with
continuity shown (owner, 2026-12-01); where they run meanwhile is decision D5
of [multi-host](multi-host-2026-12-02.md). Long term Mike is an app agent
inside a person's Choir computer (owner, 2026-12-01), so nothing in its
service form has to survive.

## 9. A second host

Cut on 2026-12-02. Placement, moving a service between hosts, the host
contract and desktop hosts are in [multi-host](multi-host-2026-12-02.md),
sections 2, 3 and 9.3. A service moves by the same steps as a computer, with
no marker.

## 10. The smallest build that proves it

I5 is the health probe only; the drain, disk sizing and the builder's
reach come with the builder (I8). Failure cases are written first and land with the code that passes them.
No computer contract is weakened; new behavior gets new cases.

| # | The test fails if |
|---|---|
| F1 | a service appears in the computer list, the deploy plan, the ring walk, or the idle or retention candidates |
| F2 | reconcile reaps a live service VM after a vmctl restart, or reaps one while the registry is unloaded |
| F3 | reconcile stops reaping a process that neither registry names and that is not `service-*` |
| F4 | a service boot carries a token, a credential disk, host service URLs, or any computer artifact |
| F5 | a service launches direct |
| F6 | after a boot, a reattach or a firewall rebuild, a service tap reaches a host service port, DNS (probe), the internet (probe) or another VM; or a spoofed source from it binds to a computer |
| F7 | the config after reattach differs from the catalog's |
| F8 | an open boot claim is adopted, or a second interrupted start in a row boots again |
| F9 | a crash loop is not held |
| F10 | pressure reclaim or make-room hibernates a computer while a service runs |
| F11 | a service start passes on an unknown sample, under the floors, or without reserving its whole disk; or it hibernates a computer |
| F12 | a store path is collected while it backs a running, pending or last-good image |
| F13 | a missing or corrupt `services.json`, or a bad row, stops computers from serving or exits vmctl |
| F14 | an operator stop is undone by a catalog reload or a deploy; or a removed entry deletes the disk |
| F15 | host subnet or disk exhaustion is not refused cleanly for a service start |
| F16 | the backup selects a `service-*` image |
| F17 | a change only to `nix/services/` marks any computer for refresh |
| F18 | a disk shrink in the catalog is applied |
| F19 | a non-host caller reaches a service route |

Landings, in order:

1. green: this design; the owner reads it.
2. red: the registry with no boot path: load order, non-fatal failure,
   reconcile ownership, OOM score, backup guard (F2, F3, F13, F16). Rollback:
   revert; nothing to reap yet.
3. red, with security trailers: the vmmanager service launch path and tap
   policy (F4 to F7). Rollback: revert.
4. yellow: the digest exclusion and the classifier for `nix/services/` (F17).
5. red: boot, stop, crash, image move, host routes, service admission and the
   pressure order (F8 to F11, F14, F15, F18, F19). Rollback: stop services,
   then revert.
6. red: the probe image, its GC roots (F12) and its catalog entry. Rollback:
   remove the entry, then revert.
7. yellow: `scripts/proofs/service-vm.sh` on staging, reading state after
   each step: start the probe; restart vmctl (same pid and epoch); deploy
   with the image unchanged (same); deploy a probe-only image change (new
   epoch, no computer refreshed); force a crash (cold boot, one crash).

## 11. Panel reading, 2026-11-28

**Members:** claude, omp-gpt61-sol, omp-deepseek-v41-flash, omp-muse-spark
and codex. All five said REVISE, and all five kept option C. I checked every
lead against the code before using it.

**Confirmed in the code and adopted:** the direct launch; admission bounds
starts only, and reclaim and make-room walk computer rows; reattach's
computer artifacts and tap rules; the three tap rule parts; the digest and
classifier refresh; store paths not rooted; `StopVM` kills; the TCP wedge
check; host URLs in kernel arguments; the token fallback; the backup glob;
grow-only disks; the fatal ownership load; the framing; I5's wording; the
conservative owner defaults.

**Rejected after reading the code:**
- *`guest_url` is the host-side address* (deepseek). It is not: the URL is
  built from the guest IP (`internal/vmmanager/manager.go:1190`).
- *The epoch gate is off on Node B* (deepseek). The script defaults to off,
  but Node B writes `enforce` (`nix/node-b.nix:142,3303`).
- *Citation drift at `ownership.go:1001-1006` and `deploy_refresh.go:342`*
  (deepseek). The lines match.
- *A service would clone the computer data template* (claude). Only if
  `NewComputer` were set (`internal/vmmanager/data_image_template.go:228`);
  the service path never sets it, and F4 keeps it so.

**Could not check:** whether the jailer links store paths into its chroot;
live memory and disk; the suites' peak memory; whether a service image gives
memory back.

## 12. Not known, and the owner's questions

**Not known:** whether a non-guest image boots under the jailer; the
builder's real memory, disk and egress needs.

**Engineering defaults, not owner questions:** only a commit on main declares
a service; service disks are `cache` unless the catalog says `kept`, and are
wiped only by an operator act; the probe has no egress.

**The owner's questions,** with the answers of 2026-12-01:
1. May the lander run on Node B? **Answered: no.** Landings verify on GitHub
   Actions; the lander is not a tenant.
2. Is anything built now for users' paid apps? **Answered: no, but
   abstracted** so they attach later ("The frame", "The limit case").
3. May any service get wider egress than its stated dependencies?
   **Answered: no** (the default, accepted 2026-12-01: strict reach).
4. Is the design accepted (station I4's owner reading)? **Answered
   2026-12-06:** "We just need to accelerate running arbitrary VMs in the
   Choir platform on Node A and Node B. I don't want a special case. We
   just need to build the general case." Said when the lead proposed
   running the transcription worker as a host service on Node B; read as
   the go for this kind, on both hosts, with transcription as a tenant and
   no one-off for it. The design is being re-grounded in the two-host code
   before builders start: [the build plan](service-vm-build-plan-2026-12-06.md),
   which recommends one record kind (a placement with a kind and a launch
   spec) over the second registry of section 2. It is at its third
   revision after two review rounds; its first unknown is settled: a plain
   NixOS guest on the computers' kernel booted under the real jailer on
   Node A on 2026-12-06 and passed every confinement check
   (`scripts/u1/` in lane svc-u1; console: `U1-OK 6.18.57`).
