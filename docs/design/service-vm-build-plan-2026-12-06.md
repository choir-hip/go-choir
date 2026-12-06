# Service VMs: the build plan for the general case, on two hosts

Standing: undecided | kind: wanted | settled-by: the two review seats on this plan, then the probe service proved on staging (station S6) | read at origin/main on 2026-12-06 (a scratch export of `origin/main`); nothing here is built.

Re-grounds [the service VM kind](service-vm-kind-2026-11-28.md) (option C, failure list F1 to F19, landings 2 to 7) and section 9.4 of [multi-host](multi-host-2026-12-02.md) against the code as it is today: Node B is home, Node A is a site that runs all six computers on home's signed instructions. The owner's ruling of 2026-12-06: "We just need to accelerate running arbitrary VMs in the Choir platform on Node A and Node B. I don't want a special case. We just need to build the general case."

File:line references are to the export; a line number is a pointer, not a proof. "Not re-read" marks a claim of the old design I did not open again. Nothing was run on a host.

## Summary

1. The old design still holds in its launch discipline (F4 to F7), its nix-declared catalog, its digest exclusion and its no-marker rule. What the two-host system changes is **where the lifecycle lives**. A site has no registry, no reaper, no admission, no pressure machinery and no database (`cmd/vmctl/site_mode.go:70-147`); it has one generic controller keyed by an opaque id and an epoch (`internal/vmctl/host_ops.go`, `HostController`) behind signed instructions. A second registry file (`services.json`) has nowhere to live on a site, and on home it would duplicate state the placement table and the host controller already keep.
2. **Recommendation: the cut, with C's launch discipline** (section "The simpler cut weighed"). One record kind: a placement row (a new `kind` column) plus a launch spec carried inside the signed instruction. Shared: placements and their compare-and-swap, the instruction signer and verifier, the site client, `HostController` (gate, floors, record, re-adoption, image routes), the site routes, the manager's boot mechanics, the release-directory shape. New: a `kind` in the instruction, one start route, a service launch path in vmmanager with its own tap policy, a service release directory and nix builder, a home-side catalog reader and supervisor.
3. Estimated new red code: about 1,900 lines of Go (against about 3,400 for C as written), 8 new security-relevant paths (against 11). These are my estimates from reading the code, not measurements.
4. The smallest end-to-end slice (a probe service VM started on Node A by home, surviving a site vmctl restart, restarted onto a new image by a deploy that refreshes no computer) is stations S0 to S6 below. The transcription worker is S7.
5. One thing the owner's ruling makes urgent: **Node A is about to become home.** On a home host a guest cannot reach the platform's public address (it is a local address and is dropped, `internal/vmmanager/guest_egress.go:94`), and home's reaper kills any VM no ownership names (`internal/vmctl/host_capacity.go:170`). Both must be handled before the worker runs on a Node A that is home (section "Two-host answers", (d), and station S5b).

## Claims checked

Status: **true** (still holds), **changed** (holds in another form or place), **gone**. Lines are today's.

| # | Claim of the old design | Status | Today |
|---|---|---|---|
| C1 | The ownerships loader drops a row with no user (was `ownership.go:851`) | true | `internal/vmctl/ownership.go:872` (`TrimSpace(loaded.UserID) == ""`). |
| C2 | Rows are keyed by user and desktop (was `:884`) | true | `ownership.go:905` (`ownershipKey(own.UserID, own.DesktopID)`). |
| C3 | Reconcile reaps a live process no ownership names, on second sight (was `host_capacity.go:165-170`) | true on **home**; **gone on a site** | Home: `internal/vmctl/host_capacity.go:92-170`: a process in `LiveFirecrackerVMs` that the manager does not track, with no ownership row (`own == nil`) and not an interrupted start, is noted on first sight (`:163-166`) and reaped by `reapOrphan` on the second (`:170`, `:229`). A process an ownership names is never reaped by this rule (`:172-210`). Site: `HostController.Reconcile` "starts nothing and KILLS NOTHING" (`host_ops.go:1037-1074`); a site's only kill is a signed stop (`stopVM`, `host_ops.go:498`). `runSiteMode` builds no reconcile loop, no wedge watchdog, no idle sweep (`cmd/vmctl/site_mode.go:57-69`). |
| C4 | OOM score 500 / -400 by class (was `host_capacity.go:123-140`) | changed (moved) | `host_capacity.go:38-39`, `:133-139`; set only by home's reconcile. A site never sets an OOM score: a service on a site has the default. |
| C5 | A boot needs an envelope when corpusd is configured (was `ownership.go:1689-1691`) | true (moved) | `ownership.go:1729-1732` (computer path only). The site start requires both credentials from home for a computer: `site_mode.go:545`. |
| C6 | Blank launch fields inherit the computer's image (was `manager.go:1290-1297`) | true (moved) | `internal/vmmanager/manager.go:1318-1341` (`applyLaunchDefaults`). |
| C7 | Reattach fills computer artifacts and computer tap rules | true | `guest_release.go:359-377` (`reattachConfig` starts from `m.cfg` computer paths; takes a release only from the launch record and only with release retention on); `manager.go:1654` (`reconcileTapIsolation`, computer rules) and `:1655` (`ensureGuestEgressPolicy`). A service reattached by today's code gets computer artifacts and computer tap rules. |
| C8 | Unselected VMs launch direct, outside the jailer (was `confinement.go:269-276`, `nix/node-b.nix:1753`) | true; selector's home changed | `internal/vmmanager/confinement.go:269-276`; the selector value (`VMCTL_JAILER_ONLY`) is now set by `nix/choir-site.nix:167,484` from `choirSite.jailerOnly` (a site names its own; Node A's value is in Node A's own configuration: not read). |
| C9 | Kernel arguments carry host service URLs (was `manager.go:2136-2168`) | true (moved) | `manager.go:2181-2186` (`choir.gateway_url`, `choir.vmctl_url`, `choir.maild_url`, `choir.platform_url`, `choir.proxy_url`), and `:2188-2204` (identity, capsule, checkpoint, DNS arguments). |
| C10 | A token falls back to `persist/gateway-token`; a credential disk exists when an envelope or token is present | true | `manager.go:1100-1110` (`resolveGatewayToken`), `:1179-1222` (credential disk only `if envelope != "" || token != ""`). `createCredentialDisk` (`:3334`) refuses to build with neither, but carries `extraFiles` (mode 0400, root-owned, label `CHOIR_CRED`). |
| C11 | A new data image is created at 32 GiB and seeded with a source checkout | true | `manager.go:78` (`dataImageSizeMB = 32768`), `:1125-1145`, `createDataImage` (`:3423`) calls `sourceSeedStagingRoot`. A service needs its own blank, sized image path. |
| C12 | Health is `GET /health` on the guest port, 200 | true | `manager.go:3066-3092` (probe), `:3128` (wait; a typed 503 "refused" body fails the boot at once). A guest must serve `/health` on `guest_port` (default 8085, `site_mode.go:565` passes 8085). The podcast worker serves no HTTP at all (`cmd/podcast-worker/main.go`, `internal/podcastworker/serve.go`: a poll loop), so the service guest base needs a health responder. |
| C13 | Subnets are allocated per boot from a pool | true | `manager.go:729-745` (`allocateHostPortLocked`); the guest address is derived from the host port (`:675`). |
| C14 | State directory layout `<state>/<vm>/data.img`, `persist/`, `credential.img` | true | `manager.go:1125-1145`, `:3334`; the image store the move routes use takes any single-element VM id (`move_image_store.go:81-89`), so a `service-<name>` directory moves like a computer's. |
| C15 | Admission, make-room, floors: measured admission, reclaim and make-room walk computer rows | true on home; **gone on a site** | Home: `host_admission.go:469-679`, `host_admission_make_room.go:142`, `pressure_reclaim.go:576-711`: all over the registry. Site: only `preflight` (free disk and `MemAvailable` against the need, `site_mode.go:269-300`); no reclaim, no make-room, no idle hibernation exists on a site. |
| C16 | Deploy refresh selection is computers only | true; **a second refresh path exists** | `deploy_refresh.go:339-347` (registry, `Kind == interactive`). New since the old design: `SiteWatcher` (`site_watch.go`) walks **every placement row** placed on another site (`:149`), looks each up in the registry (`:159`, an error is logged and skipped), restarts a computer found down twice, and **refreshes** one whose running release differs from `LaunchRelease` (`:285-330`). A service row in `placements` would be walked by it. |
| C17 | The guest content digest counts every `nix/` path except a named host-only list; flake.nix and flake.lock are in it | true, **and wider than the old design said** | `scripts/guest-content-digest:58` (fixed paths: `flake.nix flake.lock nix ...`), `:63` (excluded: `node-b.nix`, `choir-home*.nix`, `hardware.nix`, `disks.nix`, ...). **`nix/choir-site.nix`, `choir-site-seam.nix`, `choir-site-pins.nix` and `site-tunnel-rules.sh` are not excluded**: editing them today moves the digest and refreshes every computer. Also `flake.nix` is on the **guest floor** (`nix/guest-floor-paths.txt`, `flake.nix:768-805`): any edit to it changes `floor_digest` in every guest's `release.json`, so the next wake of a hibernated computer cold boots (`release_floor_moved`) as well as the deploy refresh. |
| C18 | The classifier sends an unknown `nix/*` path to host OS plus guest | true (moved) | `.github/scripts/deploy-impact-classify:421-427`; `mark_guest_boot_contract` (`:117`) returns early when the digest is unchanged, so the digest exclusion (not the classifier line) is what decides F17. `mark_host_os`/`mark_host_os_only` both set `deploy_vmctl_restart` (`:107-142`): a services-only change restarts home's vmctl (guests keep running). |
| C19 | Backup selection takes every `*/data.img` when no computers are named | true; **not the case where it runs** | `scripts/off-host-backup.sh:283`. Node B names its computers (`OFFHOST_IMAGE_COMPUTERS`, `nix/node-b.nix:183`), so a `service-*` image is not selected there. Whether Node A runs a backup, and what it names: not read (Node A's configuration is outside this repository). |
| C20 | Retention prune touches only `vm-*` and `candidate-*` state directories | true | `internal/vmctl/retention_prune.go:479-486`. A `service-<name>` directory is not pruned. |
| C21 | Host control routes are for internal callers only | true (moved) | `internal/vmctl/handlers.go:1430-1437`: `internalTransport(r) && !placement.Relayed(r) && hostauth.Authorize(r)`. A relayed (site) caller is never internal. Routes are registered in `internal/vmctl/guest_reach.go` (`RegisterRoutes`; the file is on the guest-security surface list). |
| C22 | The vmctl package and the tap firewall files are guest-security surfaces | true | `nix/guest-security-surfaces.txt:102` (`host:internal/vmctl/`), `:118-120` (`hostfirewall.go`, `guest_egress.go`, `guest_reach.go`). Every red landing below that touches them needs the `Security-Effect` trailers. |
| C23 | A crash restart never resumes work; a planned stop is a marker the guest writes | true for computers; **not usable for services** | The marker is an HTTP call to the computer guest (`host_ops.go:607-620`, `:690-725`). `crash_loop.go`, `boot_claim.go`, `wedge.go` read and write `VMOwnership`. The site-side equivalents are the host controller's `siteVMRecord` phases (`host_ops.go:75-91`) and the watcher's restart bound (`site_watch.go:225-240`). |
| C24 | `StopVM` kills (no graceful stop) | not re-read | `manager.go:1355`. |
| C25 | Reattach requires the route guard (was `ownership.go:1001-1006`); a failed ownership load exits vmctl (`cmd/vmctl/main.go:39-46`); `host_stop_hibernate.go:92` | not re-read | none of the three is on a path a site or a service uses. |
| C26 | Release directories are the unit a guest boots from, named by the image's store hash and checked on a site | true (new detail) | A release is `<releases>/<id>/` with `vmlinux initrd rootfs.ext4 storedisk.erofs kernel-params build.json guest-image-manifest release.json installed.json`, made by `scripts/node-b-guest-release-materialize` from the image's store path, id = first 32 characters of the basename (`guest_release.go:1-20`, `:43`, `:128-190`). On a site "has the release" is `current == id` only for the current computer release (`cmd/vmctl/site_mode.go:94-97`); `releaseByID` loads any id in the directory. |
| C27 | Both hosts build the same image from the same commit | true by evidence, not by proof here | `nix/choir-site.nix` takes `guestImage` from the host's specialArgs and materializes it in activation (`:539-560`); Node A's system lives in a separate repository that imports this module (`docs/changes/2026-12-06-homes-services-are-a-shared-module.md`) and follows each deploy (`docs/changes/2026-12-06-node-a-follows-each-deploy-from-github-actions.md`). The mover already refuses a start when the site lacks home's release (`ErrSiteLacksRelease`, `cold_move.go:115`). |

## Two-host answers

### (a) The site's instruction set, and the smallest addition

Today: a site serves `/health` and sixteen instructed routes (`internal/vmctl/site_mode.go:170-196`): `status`, `preflight`, `quiesce`, `checksum`, `image/read`, `image/read-live`, `image/digests`, `image/write-blocks`, `image/received`, `image/write`, `image/finish`, `start`, `stop`, `stop-for-restart`, `supersede`, `restore`; plus the signed browser forward (not an instruction). Every one goes through `handle` (`:200-228`): method, signature, window, body hash, site, operation, nonce, the "stale epoch" refusal; the principal is `SiteInstruction.ComputerID`, an opaque string, and the epoch is `PlacementEpoch` (`site_instruction.go:52-65`, `:139-215`).

Can a service reuse the computer instructions with a different principal? **Yes for twelve of the sixteen; no for four.**

- Generic over (vm id, id, epoch), safe to reuse unchanged: `checksum`, all seven `image/*` routes, `stop`, `supersede`, `restore`, and (with a refusal that the guest has no marker) the stop part of `quiesce`. These are `HostController` methods that never look at what the id names (`host_ops.go:589-896`). The first VM id to use a name binds it to its id (`bind`, `host_ops.go:366-380`), so a computer and a service cannot share a VM directory.
- Computer-specific, need a service variant: `start` demands both credentials from home and boots with computer fields (`site_mode.go:535-584`); `quiesce` and `stop-for-restart` call the computer guest's marker (`host_ops.go:607-620`, `:690-725`); `status` reports `LaunchRelease(in.ComputerID)` (the computer ring's choice, `site_mode.go:251-267`), which for a service name is wrong; `preflight` checks the *computer* release (`site_mode.go:292`).

The smallest addition:

1. A signed `kind` in `SiteInstruction` (`"computer"` when empty, or `"service"`). `handle` takes a policy per route: computer routes accept only computer instructions, the new start accepts only service. A cross-kind instruction is a typed 403 before any operation.
2. One new route, `POST /internal/site/service/start` (op `service_start`), whose body is a `ServiceStartSpec` (below). It reuses the verifier, the nonce, the epoch rule and `HostController`'s gate, floor, record and re-adoption through a new `HostController.StartService` (not a change to `Start`: `Start` demands an existing verified data image, `host_ops.go:310-313,950`, and a first boot of a service has none).
3. Kind-aware branches in `quiesce`, `stop-for-restart` (skip the marker; a service guest has none) and `status` (report `RunningImage`, omit `LaunchRelease`).
4. A guard in `bind`: a VM id `service-*` binds only an id `service:*`, and no computer id may start with `service:` (closes id confusion in both directions).

A service with its own set of routes would copy twelve handlers; the kind field is eight lines. Principal: id `service:<name>`, epoch the placement epoch.

### (b) The catalog: a file per host, or home's database?

**Recommendation: the catalog is a read-only JSON file written by nix on home only; the placement row is the database's; a site holds no catalog.**

- Source of the declaration: a commit on main, through CI and the deploy gate (the old design's rule; a create API would be a second authority, and home's database is writable by home's vmctl only). Home's host module renders `services.<name>` into a file at a path home's vmctl reads at start (`VMCTL_SERVICE_CATALOG`). Sites carry no copy: a site "holds no authority" and starts only on home's instruction (`site_mode.go:21-45`), so the launch spec travels in the signed body (the body hash is signed, `site_instruction.go:84-87`).
- Who writes a service's placement: home's vmctl, the one writer of `placements` (`internal/placement/store.go:1-8`), from the catalog's `site` field, at start and on a catalog reload, with `Ensure(kind=service)`. An unplaced or unplaceable entry runs nowhere and says why.
- Operator stop beats catalog: the stop floor a site records (`host_ops.go:570-587`) is what the supervisor reads, as the computer watcher reads it (`site_watch.go:~190`): a service stopped by instruction at or above its placement epoch is left alone until an operator start bumps the epoch.
- How a site learns the image, and whether it can check it: the catalog names the image by its release id (the first 32 characters of the image's store path, the same name a computer release has). The site's own system, built from the same commit, materializes the image under the same id in its own **service release directory** during activation; the instruction names the id and the site refuses with a typed 409 unless `releaseByID`-style loading of that id succeeds (all files regular, `release.json` valid; `guest_release.go:128-190`). That is the same check a computer release gets (`HasRelease`, `site_mode.go:94-97`, `:549-552`), keyed on the directory, not on "current". Home waits and retries while the site is behind its deploy (as `ErrSiteLacksRelease` does for computers). The id is not a content hash of the bytes; it is the nix input hash, which both hosts compute from the same commit. Hashing the 1 to 3 GiB store disk on every start is not proposed.
- Why not home's database as the catalog: it would need a write API (an authority a commit does not have), would hold launch specs that must change atomically with the image id the same commit builds, and has no review trail.

### (c) The image

Today's guest image is `mkGuestImage` over `nixosConfigurations.go-choir-autoputer-vm` (`flake.nix:816-847`, `:974`), which is built by `mkGuestVmWith` (`:542-559`) from `microvm.nixosModules.microvm`, `nix/autoputer-vm.nix` and the Choir kernel module. `mkGuestImage` is generic over any `vmConfig` that has a kernel, `microvm.bootDisk`, an initrd, `microvm.storeDisk`, `microvm.kernelParams` and the manifest `environment.etc."choir-guest-image-manifest"`.

Smallest way to build another image with the same shape:

- `nix/service-guest.nix`: a small base module (microvm settings copied from `autoputer-vm.nix:340-393`: `hypervisor = "firecracker"`, `interfaces = []`, `volumes` = the data image at `/mnt/persistent`, `storeOnDisk`, `erofs`, `shares = []`), the ip-from-kernel-cmdline unit (`autoputer-vm.nix:407-480`: copy it, or better extract it into a shared file), a health responder on `guest_port` (a systemd socket unit answering 200 while a named unit is active), the manifest file, and **no** credential-disk mount, no signers, no updater. `nix/services/<name>.nix` is a module a tenant writes.
- `nix/services/default.nix`: reads `builtins.readDir ./.` and returns one `nixosSystem` per `<name>.nix`, so adding a tenant edits no file outside `nix/services/` and the catalog. A flake output `packages.x86_64-linux.service-image-<name>` is `mkGuestImage` over each (generalised to take the manifest and a fixed `release.json`; `guestReleaseJsonFor` needs `floor_digest`, `flake.nix:~795`).
- Where it lives so that changing it never refreshes computers (F17): `nix/services/` plus the new base, excluded in `scripts/guest-content-digest:63` and classified host-only. **Prerequisite in the same station:** add `nix/choir-site.nix`, `nix/choir-site-seam.nix`, `nix/choir-site-pins.nix`, `nix/site-tunnel-rules.sh` to the same exclusion, after checking that no guest closure reads them (`grep` shows only the host modules import them, and `choir-site-pins.nix` only *repeats* flake lines in an assertion). Without that, the host-module edits this plan needs would refresh every computer.
- The one unavoidable guest-visible change: **`flake.nix` is on the guest floor.** Adding a flake output edits it, which moves `floor_digest` in every computer's release (a refresh at the deploy, and a cold boot at the next wake of a hibernated computer). Options: (A) accept it once, name it as an expedite (`Ring-Expedite`), and bundle it with any other planned flake edit (the worker's module is written separately and needs no flake edit); (B) avoid it: build the service images inside `nix/choir-site.nix` from `pkgs` and `builtins.fetchTree` of the microvm pin repeated with an assertion, the way `choir-site-pins.nix` repeats the kernel and Firecracker pins (`choir-site-pins.nix:89,103`). B is not proved to evaluate purely; A is. **Decision D1; default A.**
- Release directory and retention: a service image is materialized with the same script into its own directory (`/var/lib/go-choir/service-releases`, beside `guest-releases`, **same filesystem**: the script copies by reflink, `node-b-guest-release-materialize:~10-20`, and the jailer links the store disk into its chroot). Not into `guest-releases`: `scripts/node-b-guest-release-retention` keeps "the newest other release" as `previous` and the rollback target (`:12-20`), so a service image there would displace a computer rollback target. The script gets one parameter (the directory); retention for the service directory keeps every id a running service names plus each catalog id (a vmctl answer, as `in_use` is for computers; `guest_release.go:455-542`). The jail hard-links the store disk and pins old bytes (`node-b-guest-release-retention` header): a stopped service's jail is pruned only by `--prune-jails`, which already skips a VM with a live process.

Does a non-Choir guest boot under today's launch code? What `bootVM` requires of a guest (all of it checked in the code, none of it run):

| Requirement | Where | A plain guest |
|---|---|---|
| Kernel, initrd, store disk (erofs), kernel params from a release | `manager.go:1005-1318`, `guest_release.go:128-190` | the same files `mkGuestImage` writes |
| A data disk as the second virtio-blk, mounted at the persistent path | `buildFirecrackerConfig` drives (`manager.go:2098-2160`), `autoputer-vm.nix:365-368` | `microvm.volumes` as above |
| Static address from `ip=` on the kernel command line | `manager.go:2188` (`ip=%s::%s:255.255.255.252::eth0:off`) | the unit in `autoputer-vm.nix:407-480` |
| `GET /health` = 200 on `guest_port` within `BootReadyTimeout` | `manager.go:3066-3200` | health responder (new) |
| A credential disk | only when an envelope or token is present (`manager.go:1179`) | none needed |
| An agent inside | none; no call from vmctl into the guest except `/health` (and the computer marker, which a service never gets) | none |
| Jailer | `decideConfinement` (`confinement.go:269`); today only for selected computers | **service path must require it** (S3a) |

Whether this boots on Node A's kernel and jailer is the first unknown (U1).

### (d) Network: what reach a service gets

What a computer's tap allows today:

- Forward: the base chains drop guest-to-guest and allow only replies back (`hostfirewall.go:~100-140`); each live tap gets one egress ACCEPT bound to its source address (`:150-160`, `ensureTap` `:565`); anti-spoof INPUT drop (`:150`).
- Mangle PREROUTING chain `CHOIR-GUEST-EGRESS`, global for every `vm-*` tap (`guest_egress.go:87-109`): replies; to the tap's own host address, TCP on `tapReachableHostServicePorts` (`vmmanager/guest_reach.go:8-24`: 8082 proxy, 8083 vmctl, 8084 gateway, 8086 corpusd, 8087 maild, 8088, 8089) and DNS 53; **any other local address: DROP** (`:94`); the private, CGNAT, link-local, metadata, multicast and reserved ranges: DROP (`:95-97`, list at `:60-75`); TCP 25/465/587: DROP; **all other TCP: RETURN** (`:101`); UDP 53 and 123; ICMP; everything else DROP.
- Why the host's own front door is not a guest destination: SEC-03 (`guest_egress.go:46-49`; the rule at `:94`): a guest that reached 80/443 on a host address could reach the edge with the host's credentials-by-address assumptions. The consequence for services: on a host that **is home**, the platform's public address is a local address, so a service there cannot reach it by that name (a hairpin, dropped by design). On a host that is **not home** it is an ordinary public TCP destination and already allowed by `:101`.

So the worker's two needs split by host:

| Need | On a site (Node A today) | On home (Node B today; Node A after the switch) |
|---|---|---|
| Public feeds and enclosures, 80/443 | allowed by the global chain today (any public TCP) | same |
| The platform's operator API | by the public address, https (`internal/podcastworker/client.go:39-42` allows https anywhere): works with **no change** | public address is dropped. Reach the proxy on the tap host address, port 8082 (`guest_reach.go:10`; DNAT to loopback, `hostfirewall.go:182-200`). **But** the worker refuses `http` to anything that is not loopback (`client.go:39-41`, `netguard.go:194-200`), and a tap host address is not loopback. Either the guest runs a loopback forwarder (a systemd socket-proxy unit, `127.0.0.1:<p>` to the tap host address `:8082`; the worker is pointed at `http://127.0.0.1:<p>`, no change to the worker), or the worker's rule is extended (not recommended: it is a deliberate key guard). |
| The site's relay on 8082 | the relay forwards **no** proxy routes (`siterelay/routes.go:62`, `8082: {}`), so a service on a site cannot use the tap port to reach home; it must use the public address | n/a |

Whether the home proxy accepts a bearer operator key arriving from a tap source address (it reads `guestident` identities, `internal/proxy/guest_authority.go`) is not read here (U5).

**Least-privilege as data.** Today the egress policy is one global chain; the default for a computer is "any public TCP" because research reads any URL (`guest_egress.go:36-40`). For a service the default must be nothing. The catalog entry carries `reach` (below): destination classes, validated by a pure function, applied by a per-tap constructor:

- `dns` (bool): the resolver on the tap host address :53 (`guest_egress.go:92-93`, `hostfirewall.go:~190-199`); off by default, the probe has none.
- `public_tcp` (ports): TCP to public unicast addresses on those ports; the blocked ranges stay blocked and ports 25, 465, 587 are refused at validation.
- `public_udp` (ports): e.g. 123.
- `host_ports` (ports): a subset of `tapReachableHostServicePorts`; each gets its per-tap INPUT ACCEPT and PREROUTING DNAT (`hostfirewall.go:182-200`, `:565-620`); none by default.
- No wildcard, no CIDR, no "any". A macro `needs: ["platform_api"]` is resolved by the placer per site (public 443 on a non-home site; `host_ports: [8082]` on home), not by code in the guest. **Decision D3**; default: explicit reach in the entry, and the macro added with the worker (S7).

Implementation: a service tap gets its own mangle chain (`CHOIR-SVC-<tap>`), inserted **before** the global jump (`guest_egress.go:109`, `:156-185` re-inserts only the global one), ending in DROP; its RETURNs are exactly the classes above, after which the global chain narrows further. The service tap gets no `tapForwardAcceptSpec` unless `public_*` is set, no host-service INPUT accepts or DNATs unless `host_ports` is set, and no DNS rules unless `dns`. It keeps the anti-spoof drop (`hostfirewall.go:150`) so a service cannot take a computer's address.

Two places widen a tap behind your back and must be made service-aware (new failure cases N6, N7): `hostNet.reconcileAtStart` seeds an egress ACCEPT for **every** live `vm-*` tap at vmctl start (`hostfirewall.go:667-690`), and reattach reinstalls computer rules (`manager.go:1654-1655`). The persistent truth for both is the launch record (`<state>/<vm>/guest-release.json`, `guest_launch_record.go`): it gains the service's reach, and the tap name is derived from the VM id (`tapNameForVMID`, `manager.go:4044`), so `reconcileAtStart` can skip `service-*` directories' taps.

### (e) Secrets: a host-placed read-only file into a guest

Exists for computers: the credential disk, an 8 MiB ext4 image labelled `CHOIR_CRED`, built by `createCredentialDisk` (`manager.go:3334-3415`) from files staged mode 0400, root-owned, checked by `Lstat`, attached as a drive (`manager.go:2116`) and mounted by the guest read-only (`autoputer-vm.nix:398-404`). `extraFiles` already carries named files (the claude grant, `:3360-3372`). Virtiofs is not available under Firecracker.

Reusable: the whole mechanism. Needed: a variant that builds the disk from `extraFiles` alone (the current function refuses with neither envelope nor token, `:3335-3337`), reads the named host files from a root-only directory (`/var/lib/go-choir/service-secrets/<name>/<file>`, placed by the owner, not in the repo, never in the instruction body), and attaches the drive read-only. The catalog names `{guest_name, host_file}` pairs; the file's bytes never pass through home, the catalog or a log. A start whose file is missing or unreadable on that host is refused with a typed error naming the file, not its contents. On a move to another site the file must already be there (the vault is not designed; the old design said the same).

### (f) Health, restart, crash loop, hold: what is reusable as is

| Machinery | Reusable? |
|---|---|
| Health probe and boot-ready wait (`manager.go:3066-3200`), the manager's health loop (`:4077`) | yes, unchanged |
| Process identity, PID file, adoption by cmdline (`manager.go:1590-1665`, `:2851-2945`) | yes (the reattach config and tap policy change, C7) |
| Gate, floors, record, re-adoption after a controller restart (`host_ops.go:186-244`, `:915-1074`) | yes, through `StartService` |
| Operator stop with a floor, and "down by instruction is not dead" | yes (`host_ops.go:644-680`, `site_watch.go:~190`) |
| Restart-in-place without a floor | yes with the marker skipped (`host_ops.go:680-740`) |
| Crash loop hold, boot claim, wedge watchdog, idle sweep, ring walk, deploy refresh, pressure | no: all keyed on `VMOwnership` (`crash_loop.go:112`, `boot_claim.go`, `wedge.go:56`). Replace by the watcher's rule: down on two looks in a row, at most 3 restarts an hour, then stop and alarm (`site_watch.go:225-250`). That is about 120 lines in a new `ServiceSupervisor` that mirrors the watcher; **it is not the watcher** (the watcher needs a registry computer for every row, `:159`). |
| Planned-restart marker | no (computer guest only); a planned restart of a service is a graceful guest stop request then the stop, with no marker (new, small; the old design's F-rule: a crash restart and a planned restart both resume nothing) |

### (g) Moves between sites

The image routes on a site take a VM id, an opaque id and an epoch, and verify by checksum on arrival (`site_mode.go:170-196`, `host_ops.go:753-896`, `move_image_store.go`). A service's `data.img` therefore moves **byte for byte unchanged** under a service placement id, by the same routes: hold (`quiesce`, no marker), checksum, copy, finish, start on the target, supersede. The driver is the problem: `Mover` (`cold_move.go:234`, about 2,000 lines) needs `Tape.Head` (`:1256`, `:1419`, `:1683`), `Fence` (`:642`, `:1137`, `:1292`), `Minter` (`:1582-1595`, `:1891-1906`), a registry `Computer` (`:533`) and a guest bind (`:1927`); all four are absent for a service. The fences a computer has (corpusd head CAS, key escrow, gateway token) have no counterpart because a service has no tape, key or token; the **host controller's floors and the placement epoch are the whole fence** (a site refuses an instruction at an epoch at or below its floor or behind what it obeyed, `host_ops.go:424-434`, `site_mode.go:218-224`). So: yes for the routes and the fences that matter, no for the driver. A `ServiceMover` of about 300 lines reusing `copyImage`/warm copy by extracting them from `moveRun` (`cold_move.go:1436-1545`, `cold_move_warm.go`) is station S8, off the critical path. Interim: a `cache` service moves by re-placement (stop, placement CAS, start; its disk is rebuilt).

## The simpler cut weighed

**The cut:** "a service is a computer-shaped placement with a different launch profile". One kind of record, the placement row (with `kind`), plus a launch spec.

**What is shared by construction** (nothing to build): the placement table, its epochs and compare-and-swap; the instruction signer and verifier with nonces, validity window, site binding and `NotBefore`; the site client's transport; `HostController` (gate, floors, per-VM record, re-adoption, proven-down, image hold and verify); the sixteen site routes; the manager's boot mechanics (state directory, tap, jailer, Firecracker config, health wait, PID); the release-directory shape and the materialize script; the nightly image routes for moves.

**What is absent for a service** (nothing to add, and the old design's argument against option A does not apply): ownership row, tape, envelope, route authority, autoputer guest, ring walk, idle sweep, deploy refresh, account deletion, crash-loop and boot-claim records, `services.json`, its loader and its state machine. The old design rejected "a computer with no person" because the **computer path** drags those along. The cut does not use the computer path: it uses the layer beneath it (the host controller and the site routes), which the multi-host work built to be keyed by an opaque id.

**Functions that take a "what to launch" parameter** (the new seam, all small):

| Function | Change |
|---|---|
| `SiteInstruction` / `InstructionVerifier.Verify` (`site_instruction.go:52,139`) | `Kind` field; verify returns it; `handle` enforces the route's kind. |
| `SiteController.handle` (`site_mode.go:200`) | per-route kind policy. |
| `HostController.StartService` (new beside `Start`, `host_ops.go:915`) | takes a `ServiceStartSpec`; first boot needs no image; reuses gate, floor, raise, record. |
| `HostController.QuiesceAndHold`, `StopForRestart` (`:589`, `:680`) | a `noMarker` branch for kind service. |
| `HostController.bind` (`:366`) | prefix guard. |
| `HostController.Status`, `EndpointStatus` (`:518`, `host_types.go`) | `RunningImage`. |
| `vmmanager.VMConfig` / `bootVM` / `buildFirecrackerConfig` / `applyLaunchDefaults` (`manager.go:1005,2068,1318`) | a `Service *ServiceConfig` branch: required fields, no defaults, no token, no credential disk, own kernel arguments, blank sized data image, secrets disk, jailer required, OOM score, launch record with policy. |
| `ReattachVMWithConfig` / `reattachConfig` / `reconcileTapIsolation` (`manager.go:1590`, `guest_release.go:359`, `manager.go:4023`) | read the service policy from the launch record. |
| `hostNet.reconcileAtStart` (`hostfirewall.go:667`) | skip service taps. |
| `Store.List` and `Ensure` (`placement/store.go:883,908`) | `kind` column; `List` returns computers only; `ListServices`. |
| `ReconcileVMProcesses` (`host_capacity.go:92`) | on home: skip VM ids a service controller owns. |

**F1 to F19 against the cut**

| F | Satisfied by construction | Needs new code |
|---|---|---|
| F1 service in computer list, deploy plan, ring walk, idle or retention | deploy plan, ring walk, idle sweep and retention read the registry (`deploy_refresh.go:339`, `retention_prune.go:479`) and a service has no row | `SiteWatcher` and the proxy's placement snapshot read every placement row: S1 (`kind`, `List` filter) |
| F2 reconcile reaps a live service | on a site: reconcile kills nothing (`host_ops.go:1037`); "registry unloaded" cannot occur (no registry file) | on home: a skip set (S5b) |
| F3 reconcile stops reaping others | the guard is set membership, not a pattern | a test |
| F4 no token, credential disk, host URLs, computer artifacts in a service boot | no | S3a (refuse blanks; own arguments; no resolve-token call) |
| F5 launches direct | no | S3a (`decideConfinement` requires the jailer for a service) |
| F6 tap reach (after boot, reattach, rebuild; spoof) | anti-spoof and base chains are shared as is | S3b (own constructor, launch-record policy, `reconcileAtStart` skip) |
| F7 reattach config differs | no | S3a (launch record) |
| F8 open boot claim adopted; second interrupted start boots again | the record's `starting` phase is left unproven and killed only by a signed stop (`host_ops.go:1054-1067`) | supervisor rule: stop, then start at a higher boot epoch (S5a) |
| F9 crash loop not held | no | S5a (the watcher's bound) |
| F10 pressure hibernates a computer while a service runs | there is no reclaim on a site | home only: S10 (when services and computers share home) |
| F11 start passes on unknown sample, under floors; disk | partly: site `preflight` reads disk and memory (`site_mode.go:269-300`) and refuses on error | S2: `service/start` runs the same checks and reserves the disk size; home's registry admission is S10 |
| F12 store path collected under a running or pending image | no (release copies are by reflink, not roots) | S4 (service retention keeps running and catalog ids) |
| F13 bad `services.json` stops computers | there is no `services.json` | S5a: a bad catalog row is skipped and reported, never fatal |
| F14 operator stop undone; removed entry deletes disk | the floor is durable in the host controller (`host_ops.go:570`) | S5a: removal stops, never deletes |
| F15 subnet or disk exhaustion refused | `allocateHostPortLocked` errors (`manager.go:729`) fail the boot cleanly | typed mapping in S3a |
| F16 backup selects `service-*` | Node B names computers (`node-b.nix:183`) | script guard for an unnamed host (S5b); Node A unknown (U10) |
| F17 `nix/services/` moves a computer | no | S0 (digest exclusion plus the host-module files) |
| F18 disk shrink applied | no | S3a (grow only) |
| F19 non-host caller reaches a service route | site routes need home's signature; home routes use `isInternalCaller` (`handlers.go:1430`) | S5a (use it) |

**Honest cost comparison**

| | C as written | The cut with C's launch discipline |
|---|---|---|
| New Go (estimate) | registry, loader, state machine ~900; boot, stop, crash, image move, routes ~1,200; admission and pressure order ~400; vmmanager path ~500; tap policy ~300; GC, backup ~150: **~3,400** | instruction kind and start ~250; vmmanager path ~600; tap policy and launch record ~350; placement kind ~120; catalog, placer, supervisor, routes ~550; home skip set ~40: **~1,900** |
| New nix and scripts | ~600 | ~600 (same) |
| Security-relevant new paths | 11: registry loader, launch path, tap policy, admission, pressure stop order, host route family, reconcile ownership, reattach policy, secrets disk, GC roots, move driver | 8: service start route with kind check, vmmanager launch path, tap policy with reattach and start-up seeding, secrets disk, catalog-to-placement writer, home reconcile skip, service release directory and its retention, operator route family |
| Lines of existing red code *modified* | low: separate paths | **higher**: `site_instruction.go`, `site_mode.go`, `host_ops.go` (kind branches), `placement/store.go` (kind). About 150 lines of edits in code that guards computers. |

The cut's real risk is the last row: it edits the shared guards. The mitigation is structural, not procedural: `StartService` is a new function; the kind check is a refusal added in front of every route; computers' paths gain a test that proves a service instruction cannot reach them and the reverse. The old design's concern ("blank fields default to computers") is met by S3a's refusals either way.

## Recommendation

**The cut, with C's launch discipline** (a hybrid): one record kind (placement with `kind`), the site instruction set and host controller reused with a signed `kind`, the old design's launch refusals (F4 to F7) and nix-declared catalog kept, no `services.json`, no second registry, no service admission or pressure order until services share a home with computers. Reasons, in the terms asked for:

- about 1,500 fewer lines of new red code and 3 fewer new security-relevant paths (estimates above);
- the three machines the old design had to rebuild for a second host (moves, floors and fences, re-adoption) already exist generically and are proven on real hosts (`docs/current-architecture.md` rows for the cold move, the restart in place, the watcher);
- the launch path that is new, and the tap policy, are the same size either way: they are where the risk is, and they get two review seats and the security trailers;
- it satisfies "no special case": a service is placed, instructed, restarted and moved by the machinery computers use, with less attached, not by a parallel machine.

What would change my mind: if the review of S2 finds that the kind check cannot be made total (some route that computes on `ComputerID` before `handle` can refuse it), fall back to a distinct `/internal/site/service/*` route family and a distinct `HostController` instance with its own state file; that costs about 400 more lines and removes the shared-guard edits. The interfaces below do not change.

## Interfaces

Freeze these first (station I0, a green landing of a Go file with types only and the JSON examples as tests). Names are proposals.

```go
// internal/vmctl/service_types.go

// ServiceLaunch is what home asks a host to run. It is the catalog entry as
// home resolved it for one placement, and the body of a service start.
type ServiceLaunch struct {
    Name        string         `json:"name"`         // ^[a-z][a-z0-9-]{1,30}$
    VMID        string         `json:"vm_id"`        // "service-" + Name
    ImageID     string         `json:"image_id"`     // 32-char release id; the host must hold it
    VCPU        int            `json:"vcpu"`
    MemMiB      int            `json:"mem_mib"`
    DiskGiB     int            `json:"disk_gib"`     // grows only
    GuestPort   int            `json:"guest_port"`   // /health; default 8085
    Persistence string         `json:"persistence"`  // "cache" | "kept"
    Reach       ServiceReach   `json:"reach"`
    Secrets     []ServiceSecret `json:"secrets,omitempty"`
}

type ServiceReach struct {
    DNS       bool  `json:"dns,omitempty"`
    PublicTCP []int `json:"public_tcp,omitempty"` // never 25, 465, 587
    PublicUDP []int `json:"public_udp,omitempty"`
    HostPorts []int `json:"host_ports,omitempty"` // subset of tapReachableHostServicePorts
}

type ServiceSecret struct {
    GuestName string `json:"guest_name"` // file name on the secrets disk
    HostFile  string `json:"host_file"`  // under /var/lib/go-choir/service-secrets/<name>/
}

// ServiceStartSpec is the body of POST /internal/site/service/start.
// The instruction's ComputerID is "service:" + Launch.Name and its
// PlacementEpoch is PlacementEpoch; start refuses any other combination.
type ServiceStartSpec struct {
    Launch         ServiceLaunch `json:"launch"`
    Site           string        `json:"site"`
    PlacementEpoch int64         `json:"placement_epoch"`
    BootEpoch      int64         `json:"boot_epoch"`
    Restart        bool          `json:"restart,omitempty"` // the same placement epoch again, after a planned stop
}
```

```go
// internal/vmctl/site_instruction.go: the one added field (signed with the rest)
type SiteInstruction struct {
    // ... existing fields ...
    Kind string `json:"kind,omitempty"` // "" or "computer": a computer; "service": a service
}
// EndpointStatus (host_types.go) gains:
//   RunningImage string `json:"running_image,omitempty"` // release id the running VM was launched from
//   Kind         string `json:"kind,omitempty"`
```

```go
// internal/vmmanager: the launch seam (manager side of ServiceLaunch)
type ServiceConfig struct {
    Name       string
    ImageDir   string   // <service-releases>/<id>, resolved by the manager, never by the caller
    ReachClass string   // the validated ServiceReach, persisted in the launch record
    // every field below is required; there are no defaults on this path
    VCPU, MemMiB, DiskGiB, GuestPort int
    SecretFiles map[string][]byte // name -> bytes, read by the manager as root; never logged
}
// VMConfig gains `Service *ServiceConfig`. A nil Service is the computer path, byte for byte.
```

```json
// The catalog file (written by nix on home; VMCTL_SERVICE_CATALOG)
{ "schema": 1,
  "services": [
    { "name": "probe", "image": "<32-char release id>", "site": "node-a",
      "vcpu": 1, "mem_mib": 256, "disk_gib": 1, "persistence": "cache", "guest_port": 8085,
      "reach": {}, "secrets": [], "desired": "running" },
    { "name": "podcast-worker", "image": "<32-char release id>", "site": "node-a",
      "vcpu": 4, "mem_mib": 2048, "disk_gib": 8, "persistence": "cache", "guest_port": 8085,
      "reach": { "dns": true, "public_tcp": [80, 443] },
      "needs": ["platform_api"],
      "secrets": [ { "guest_name": "api-key", "host_file": "api-key" } ],
      "desired": "running" } ] }
```

```text
// placements (internal/placement/store.go:107): one column added, default 'computer'
//   kind VARCHAR(16) NOT NULL DEFAULT 'computer'   -- 'computer' | 'service'
//   computer_id holds "service:<name>" for a service
// Store.List(ctx) returns kind='computer' rows only. Store.ListServices(ctx) returns the rest.
```

```text
// Service release directory (same files as a computer release; own directory, same filesystem)
// /var/lib/go-choir/service-releases/<id>/{vmlinux,initrd,rootfs.ext4,storedisk.erofs,
//   kernel-params,build.json,guest-image-manifest,release.json,installed.json}
```

The reach rule set as the iptables it produces (illustrative, per service tap `T` with guest address `G`, host address `H`):

```text
mangle CHOIR-SVC-T  (jumped to from PREROUTING position 1, before CHOIR-GUEST-EGRESS)
  -m conntrack --ctstate ESTABLISHED,RELATED            RETURN
  [dns]       udp/tcp  -d H --dport 53                   RETURN
  [host_ports] tcp     -d H --dport p                    RETURN     (and filter INPUT accept + nat DNAT, as for a computer, only these ports)
  [public_tcp] tcp     --dport p   (not any blocked CIDR) RETURN
  [public_udp] udp     --dport p                          RETURN
  -j DROP
filter CHOIR-GUEST-TAPS: -s G -i T ACCEPT   only if public_* is set
filter INPUT: anti-spoof DROP for T always
```

## Stations

Hours are builder-hours of focused work including tests, not review or CI waiting. Class by the CLAUDE.md table. "Sec" means the change is on the guest-security surface list and carries the `Security-Effect` trailers. Every landing is expedited (`Ring-Expedite:`) as CLAUDE.md requires.

| ID | Scope | Class | Depends | Hours |
|---|---|---|---|---|
| **I0** | The types and JSON above, with round-trip and validation tests (`ServiceLaunch.Validate`, `ServiceReach.Validate`, catalog schema); no behavior. | green + yellow | none | 4 |
| **S0** | `scripts/guest-content-digest` exclusions (`nix/services/`, `nix/service-guest.nix`, `nix/choir-site.nix`, `choir-site-seam.nix`, `choir-site-pins.nix`, `site-tunnel-rules.sh`); classifier cases; the classifier's and digest's tests; a check that no guest closure imports them. F17. | yellow | none | 5 |
| **S1** | Placement `kind`: column (idempotent `ALTER ... IF NOT EXISTS` in `EnsureSchema`), `Ensure(kind)`, `List` filter, `ListServices`, id validation (`service:` prefix reserved), proxy and fence readers unchanged. | red | I0 | 8 |
| **S2** | Site side: `Kind` in the instruction, per-route kind policy in `handle`, `POST /internal/site/service/start`, `HostController.StartService`, no-marker branches, `bind` prefix guard, `Status.RunningImage`, preflight reuse, typed `release_missing`. Tests with the fake `SiteHost` pattern (`host_site_test.go`, `site_mode_test.go`). | red, Sec | I0 | 24 |
| **S3a** | vmmanager launch path: `VMConfig.Service`, refusals, own kernel arguments, blank sized data image (grow only), secrets disk (`createCredentialDisk` variant), jailer required, OOM score, launch record with policy, reattach from record, release directory resolution (`releaseByID` over a directory parameter). Tests with the manager's fake runners. | red, Sec | I0 | 28 |
| **S3b** | Tap policy: `ServiceReach` to per-tap constructor, `CHOIR-SVC-<tap>` chain, `reconcileAtStart` skip, reattach and firewall rebuild use the record, tests on the rendered rule lists (the existing hostfirewall test style). | red, Sec | I0 | 24 |
| **S4** | Nix: `nix/service-guest.nix` (shared network-from-cmdline unit, health responder), `nix/services/default.nix` (readDir), `nix/services/probe.nix`, flake output and `mkGuestImage` generalisation (**the one `flake.nix` edit, D1**), materialize script parameter, activation snippet and service release directory in `nix/choir-site.nix`, retention for the directory, `nix eval` of both systems unchanged except the new outputs. | red (nix; host and image), Sec for the floor move | S0, I0 | 26 |
| **S5a** | Home: catalog reader (`VMCTL_SERVICE_CATALOG`, bad rows skipped and reported), placer (`Ensure(kind=service)`), `ServiceSupervisor` (two looks then start; restart bound; image change = planned stop + start; floor respected; removal stops, never deletes), `SiteClient.StartService`, operator routes `/internal/vmctl/services` (list, start, stop; `isInternalCaller`), health line. Tests with fake endpoints. | red, Sec | S1; S2's route shape (I0) | 28 |
| **S5b** | Home-local services: a service controller on home (a second `HostController` over the manager through the existing adapter, its own state file), `ReconcileVMProcesses` skip set, backup script guard, so a service runs on home exactly as on a site. Needed before Node A is home and for any service on Node B. | red, Sec | S2, S3a | 14 |
| **S6** | `scripts/proofs/service-vm.sh` and the staging proof (below). | yellow | S0 to S5a, deployed | 10 |
| **S7** | Tenant 2: `nix/services/podcast-worker.nix` (the module written separately, plus the health responder unit and, for home, the loopback forwarder), catalog entry with `reach` and the `platform_api` macro in the placer, the key file placed on the host by the owner, model files on the disk. | red (catalog, reach, macro), yellow (module) | S6, U5, U6 | 18 |
| **S8** | `ServiceMover`: extract `copyImage` and warm copy from `moveRun`, quiesce without marker, checksum, copy, start on target, supersede; operator route. | red, Sec | S2, S5a | 28 |
| **S9** | Tenant 3, the builder: reach (inbound from home's nix daemon, outbound to the cache), store disk, signing key (vault gap). Out of this plan's scope beyond its listing. | red | S7 | not estimated |
| **S10** | Service admission and the pressure order on a home that holds computers and services (own entry point, `mem_mib` reserved while running, services stopped first, OOM score above every computer). | red | S5b | 20 |

Sums: slice 1 (I0, S0 to S6, S5b excluded) about 157 builder-hours; with S5b and S7, about 190; with S8 and S10, about 240.

### Failure cases per station (written first, land with the code that passes them)

Old F-numbers are from the 2026-11-28 design; N-numbers are new for two hosts.

- **I0:** a service name that is not `[a-z][a-z0-9-]{1,30}`; `public_tcp` with 25, 465 or 587; `host_ports` outside `tapReachableHostServicePorts`; an unknown field (`DisallowUnknownFields`, as `decodeBody`, `site_mode.go:~159`); an image id not matching `releaseIDPattern`.
- **S0:** F17: a change only under `nix/services/` or to `nix/choir-site*.nix` changes the digest; a change to `flake.nix` still does (the classifier's test cases).
- **S1:** F1 (watcher, proxy snapshot, stuck-row report read no service row); N4 (a computer id beginning `service:` is refused; a service id cannot be a computer id); a computer row's epoch behaviour unchanged (existing store tests pass untouched).
- **S2:** N1 a site starts a service home did not place (wrong site; a computer-kind instruction on the service route; a service-kind instruction on a computer route; a name that does not match the instruction's id; a start whose epoch is behind or at a stop floor; a replay; a start in the 30 s after the site's start, `NotBefore`); N2 the image named is not held (typed 409, nothing booted, no record written, `site_mode.go:549` shape); N4 `bind` prefix guard both ways; F11 start under the disk or memory preflight refuses; F18 a smaller `disk_gib` than the image refuses; a service instruction cannot start a computer's VM id and the reverse; an idempotent second start at the same epoch answers success (`host_ops.go:943` shape).
- **S3a:** F4 (no token, no credential disk unless secrets, no `choir.*_url`, no computer artifact; each blank field is an error, not a default); F5 (refuses when the jailer is off, unprepared or the slice is missing); F7 (reattach config equals the launch record's); F15; N6 (reattach installs the service policy); a secret file that is missing or has the wrong mode fails typed without echoing content; a data image of an existing service is never recreated or seeded.
- **S3b:** F6 (after boot, reattach, firewall rebuild and vmctl start-up, a service tap reaches exactly its `reach` and nothing else: no host service port, no DNS, no public address without the class; a spoofed source from it does not pass); N7 (`reconcileAtStart` does not seed a service tap's egress ACCEPT); the computer constructor's output is byte for byte unchanged (golden test).
- **S4:** F12 (a service image id a running or catalog entry names is never pruned; `guest-releases` retention output unchanged with a service directory present); the service image's `nix eval` drv path stable across a trivial docs change; `nix eval` of `go-choir-b` and `go-choir-autoputer-vm` changes only as D1 says (the floor digest moves once).
- **S5a:** F8, F9, F13, F14, F19; N9 (home restarts mid-start: no second start at the same epoch); N10 (site restarts: the supervisor sees the record and does nothing); N12 (the site is behind the deploy: wait, no crash counted, no start); N15 (a stopped-by-instruction service is not revived); N3 (a service is not counted as a computer by the watcher, the ring walk or the deploy plan: read from the placement `kind`).
- **S5b:** F2, F3, N8 (home's reconcile does not reap a service it hosts, still reaps an orphan that is not `service-*` and not named by the controller); F16 (the backup script does not select `service-*` when it names no computers).
- **S6:** the five steps below.
- **S7:** the key file is never in a log, the instruction, the catalog or the image; the worker reaches feeds (80/443) and the platform API and nothing else (negative probes from inside the guest: a private address, a host service port other than 8082 if home, port 25); the worker's disk survives a restart; a host without the key file refuses the start typed.
- **S8:** N5 (a service move fences: the source refuses an instruction at or below the move epoch; the target refuses an old epoch; a failed copy leaves the source startable, `Restore`); the receipt's before and after checksum are equal.
- **S10:** F10, F11 (home).

### Deployed proof

S6 `scripts/proofs/service-vm.sh`, run on staging with the lead's access to Node A and home, reading `/internal/vmctl/services` (S5a) and each site's `status` after each step:

1. Declare the probe in the catalog and deploy: home places it on Node A, instructs the start; the probe answers `/health`; its guest cannot reach a host service port, DNS or a public address (probes from inside, by a diagnostic unit in the probe image that tries and reports through the health body).
2. Restart Node A's controller: same Firecracker pid, same boot epoch, status healthy, no restart.
3. Deploy with no image change: same boot epoch.
4. Deploy a change only under `nix/services/probe.nix`: a new boot epoch for the probe; **no computer's boot epoch moves** (read for all six before and after); the deploy's refresh plan lists no computer; `guest-content-digest` equal.
5. Kill the probe's Firecracker process: the supervisor restarts it after two looks; one crash counted.

S7 adds: the worker transcribes one pending episode end to end (a transcript stored through the platform), survives a restart of the guest and of the site controller, and the negative reach probes above.

### Parallel lanes and frozen interfaces

Freeze I0 first (one lane, 4 hours, review one seat). Then:

- **Lane N (nix, one builder):** S0 (5 h, lands first and alone: it must precede any other edit under `nix/`), then S4. Gated by U1 (a plain guest boot) as early as the build VM can give a probe image.
- **Lane H (site-side Go, one builder):** S1 (8 h) then S2 (24 h). S1 and S2 touch different files except `placement` types in tests; they can be one lane or two.
- **Lane M (vmmanager, two builders):** S3a and S3b in parallel. They share `VMConfig` and the launch record: freeze `ServiceConfig` and the record field (`reach`) in I0 and merge S3a first; S3b rebases on it.
- **Lane O (home orchestration, one builder):** S5a against fake endpoints from I0 (the fake `ServiceEndpoint` interface mirrors `MoveEndpoint`'s subset: Status, StartService, Stop, StopForRestart); integrates with S2 when it lands.
- **Lane P (proof, lead):** S6's script is written in parallel with the others; it runs only after deploys.

Cannot be parallelised: the one `flake.nix` edit (a single landing, D1); every deploy to staging and Node A's follow of it (the deploy takes the lock; each is its own cycle); the two review seats on every red landing in `internal/vmctl` and the tap files (all are guest-security surfaces, C22): at six red landings in the slice, review is the real throughput limit, roughly one landing per seat-day; S5b and S10 wait for the first service on home.

**Critical path to the end of slice 1:** I0 (4) then S2 (24, lane H) in parallel with S3a (28, lane M) and S4 (26, lane N, after S0), then S5a (28) after S2, then S6 (10) after a deploy of everything: about 4 + 28 + 28 + 10 = **70 hours of builder time, plus about five CI-and-deploy cycles and review.** With S5b, S7 and one review round trip each, the worker runs in roughly two to three weeks of calendar time, not days; the number that can shrink it is the count of red landings, which is why S2 and S3a are each one landing and S3b is a separate one only because its review is different.

## Unknowns, and how to find out cheaply

| # | Unknown | Cheapest test and where |
|---|---|---|
| U1 | Does a plain NixOS guest (no autoputer module) boot under the jailer with today's launch code, on Node A's kernel and Firecracker? | Build the probe image on the build VM (`nix build` of the S4 output; no host involved); then a one-shot launch of it with a throwaway VM id by hand on a host with KVM, jailer and the slice. The first honest run is S6 step 1 on Node A; to learn earlier, ask the lead to run the hand launch on Node A under `scripts/vmm_confinement_verify.py`. Do not touch a host from a lane. |
| U2 | Is the jailer on for Node A, and what is its `jailerOnly`? | The site's own startup log line "jailer ready" and `choirSite.jailerOnly` in Node A's configuration (outside this repository): ask the lead; read-only. S3a makes the question moot (a service requires the jailer), but a Node A without a prepared jailer would refuse every service. |
| U3 | How does Node A's own configuration pass `guestImage` to `nix/choir-site.nix`, and can it pass service images the same way? | Read Node A's configuration (outside this repository). Under D1 option A the module needs `serviceImages` in specialArgs: a one-line edit there; under B, none. |
| U4 | Does the erofs store disk of a small guest closure boot with the same `kernel-params` shape? | Part of U1; `nix build` shows `kernel-params` content. |
| U5 | Does home's proxy (8082) accept an operator bearer key from a tap source address, and does its guest-identity layer interfere? | Read `internal/proxy/guest_authority.go` and the operator route's auth; then one call from the probe on a home host. Needed before S7 chooses the loopback forwarder. |
| U6 | The worker's model and VAD files: where from, how big, on the persistent disk? | `cmd/podcast-worker/main.go` flags `--model`, `--vad-model` (`serve` requires both, `:148`); size them for `disk_gib`. The "few GiB" is the owner's estimate, not measured here. |
| U7 | The cost of the one flake edit on Node A's six computers (floor digest move). | Run `scripts/guest-content-digest` and the classifier on a scratch branch with the edit (both scripts are local, with tests); count active computers and hibernated ones. Node A's computers do not hibernate (no idle sweeper on a site), so the cost is one planned refresh each. |
| U8 | Can a service image be built inside `choir-site.nix` with `builtins.fetchTree` pinned (D1 option B)? | `nix eval` on the build VM; two lines. Only if the owner wants no floor move. |
| U9 | Do free-page reporting and the balloon apply to a service VM, so an idle worker gives memory back? | `firecrackerBalloonConfig(cfg)` is called for every VM in `buildFirecrackerConfig` (`manager.go:2263`); whether the guest kernel returns pages is measured, not read. Measure on the probe after S6. |
| U10 | Does Node A back up anything, and does a `kept` disk need it? | Node A's configuration; the old design's persistence classes stay `cache` until this is known. The worker is `cache` (its queue is the platform's episode list, `serve.go:15-25`). |
| U11 | Does the jailer's chroot link need the service release directory on the same filesystem as the jail base on Node A? | Node A's mount layout; `scripts/node-b-guest-release-materialize` already requires reflink on the releases directory's filesystem, so the same directory tree is the safe choice. |
| U12 | Does the home hairpin really drop (the rule is read, not run)? | One probe from a guest on a home host to the public name; expect a timeout. Cheap and decisive for S7. |
| U13 | How many seconds Node A's controller takes to restart and whether the 30 s `NotBefore` window delays the supervisor | already bounded in code (`site_instruction.go:~96`, `site_client.go:~95-115` retries); confirm in S6 step 2. |

## Decisions for the owner or the lead

- **D1** The one `flake.nix` edit moves the guest floor once (a refresh of every computer and a cold boot on the next wake). Default: accept it once and name it as an expedite; option B (no flake edit) is available if U8 passes.
- **D2** Service images live in their own release directory (not `guest-releases`). Default: yes. Reason in (c).
- **D3** Reach is explicit data per entry, with a `platform_api` macro resolved by the placer per site. Default: explicit now, the macro with the worker.
- **D4** Node A's own configuration must import the service module and pass service images; that is an edit outside this repository, by the lead.
- **D5** Persistence: every service `cache` until U10 is answered.
